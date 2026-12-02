---
title: "An active Pi profile must constrain supported model calls, not saved logins"
date: 2026-10-06
status: accepted
stage: DECIDED
next: "Document the §3.4 limits of a Pi active profile set in userguide/guides/providers-and-models.md (PAS-D8) and graduate to a reference doc; maintainer files the upstream pi-subagents multi-owner registry issue (PAS-D9)"
tags: [pi, profiles, credentials, codex-auth, packs]
summary: "An active Pi profile set is enforced by a Pi extension yolo ships, which puts a blocking provider in place of every provider outside the set; rendered selection, pack closure, broker preparation and Pi's saved logins are separate authorities."
---

# An active Pi profile must constrain supported model calls, not saved logins

**Status:** 2026-12-02. Owner policy is settled ([OQ-PAS1](#decision-ledger)); the enforcement point
is ruled ([OQ-PAS2](#decision-ledger): an extension yolo ships, never a Pi fork) and built as
[`yolo-provider-policy.js`](../../packs/pi/home/.pi/agent/extensions/yolo-provider-policy.js) ([PAS-D1](#decision-ledger), [PAS-D7](#decision-ledger)).
The remaining disposition calls ([PAS-D8](#PAS-D8), [PAS-D9](#PAS-D9)) are settled as designer
decisions (reversible by the owner); user-guide documentation of the [§3.4](#34-what-the-extension-cannot-close) limits is awaiting build.
MEASURED: inside stock npm Pi 1.0.1's own runtime (re-verified 2026-12-02 at `f9d9d839e36a`) and yolo's Pi 1.0.4 build, offline, with no model called.
The [startup flag repair](model-lists-and-pickers.md#1411-pis-provider-flag-travels-only-with-an-explicit-model-built-2026-10-07) remains separate and does not restrict calls.

> **In short.** An active profile set must deny normal supported Pi calls to other providers even
> with saved credentials. With no active profile, preserve Pi's native behavior and login files.

**Why it matters.** Picker selection and absence of a new broker grant cannot deny an already-saved login.

**The shape.** Yolo hands Pi the set's provider IDs in `YOLO_PI_PROVIDER_POLICY`. Yolo's Pi
extension registers a *blocking provider* (this doc's term: a provider object whose every auth
method and stream refuses) in place of each provider outside the set. Pi resolves a provider's
auth before every request, so each one ends with yolo's denial.

**Cost.** No Pi change. What it cannot close is listed in [§3.4](#34-what-the-extension-cannot-close).

**Start at [§3](#3-accepted-provider-use-policy)** — the boundary, how the extension holds it, and its leaks.

**Needs your ruling:** None. ([PAS-D8](#PAS-D8) and [PAS-D9](#PAS-D9) are settled as designer
decisions that the owner may overturn.)

**Reads with:** [`active-provider-sets.md`](active-provider-sets.md) (active-set semantics),
[`providers.md`](../reference/providers.md) (credential delivery),
[`pi-host-openai-auth.md`](pi-host-openai-auth.md) (stored-login behavior).

---

The earlier diagnosis and proposed guarantees were rejected by a read-only source audit. The prior
installed Pi source was version 1.0.4, build `7db4cad252707bfe04180f0068579ba855aa1d148be55345446d1fc671264b43`;
its fork commit/dirty state are unknown. The incident machine's build and authentication state were
not inspected. Neither the original audit nor this design attributes an auth path to that incident.

---

## 1. Four different authorities

### 1.1 Rendered selection is presentation and model policy, not provider denial

Pi's `enabledModels` scopes its initial model view; it is not an access-control list. Pi can show models outside that view, and switching to one checks whether it can authenticate rather than whether yolo selected its provider. The Pi pack's OpenAI extension also registers `openai-codex` when its rendered model data is absent or empty; an empty model list does not disable Pi's built-in provider.

Yolo may render profile-specific default models, lists, and model-level enforcement. Those are not a rule that forbids every call to a provider absent from the active profile. In particular, a provider/model shortlist must not be described as a provider ACL.

### 1.2 Pack closure describes selected contributions, not per-launch authorization

The workspace's configured packs are selected and their declared dependencies are closed. The Pi pack itself declares no `needs` ([`packs/pi/pack.toml`](../../packs/pi/pack.toml)) — neither `bedrock`, `codex-auth` (formerly `openai-auth`), nor `wire-bridge`. `codex-auth` enters the pack closure when selected directly or through [`packs/codex/pack.toml`](../../packs/codex/pack.toml)'s `needs`.

The presence of `codex-auth` in the selected pack closure means its declared contributions participate. It does not by itself establish that this Pi launch received a fresh broker-backed login or made a broker request, and removing `codex-auth` or another agent pack from selection does not disable Pi's saved native logins.

### 1.3 Broker preparation is launch-scoped; a service route is a separate doorway

At the host notch, Pi's derive declares the OpenAI auth prelaunch only when `openai-codex` is the selected provider or an entry in Pi's active set ([`packs/pi/derive.lua`](../../packs/pi/derive.lua)). Host preparation follows those composed declarations rather than treating every Pi launch as a broker grant ([`internal/cli/host.go`](../../internal/cli/host.go), [`internal/openaiauthhost/host.go`](../../internal/openaiauthhost/host.go)). A host launch on DeepSeek alone therefore does not declare that Pi prelaunch.

The broker service and the jail-facing endpoint are distinct from the host prelaunch: selected and enabled loophole contributions can make a route available independently of whether a particular Pi profile declares a new login preparation. The OpenAI broker is a machine-wide refresh owner ([its manifest](../../packs/codex-auth/loopholes/openai-auth-broker/loophole.toml)); route availability alone does not prove that Pi used it or that a new credential was issued.

### 1.4 Pi's saved native login can work without a new broker grant

The installed Pi 1.0.4 source creates persistent credential storage and loads built-in providers. Its credential resolver checks stored credentials before ambient authentication; a usable stored OAuth token can authenticate a request without first asking yolo's broker. Yolo's OpenAI extension also returns a stored access token directly and calls the broker for login or refresh, not for every request ([`packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js`](../../packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js)).

Accordingly, a native Pi login or a broker-seeded credential already in Pi's auth store may remain usable when a later launch does not declare a broker prelaunch. If that stored token needs refresh, its registered refresh path may still involve the broker. Neither possibility was inspected on the incident machine, and neither is evidence of the incident's actual authentication state.

Pi retains built-in providers independently of yolo's provider override. In the inspected Pi source, unregistering an extension provider removes the override and recomposes the provider; it does not remove Pi's built-in definition. Therefore, omitting or removing yolo's registration is not a reliable way to disable native authentication.

## 2. What this design does not claim

- Removing Claude (or removing `codex-auth` from pack selection) is not a fix for Pi's OpenAI authority: Pi's saved native logins remain usable independently of pack closure.
- Joining `codex-auth` does not prove host Pi received a new broker login view. The host prelaunch is gated by Pi's active provider set.
- A profile's picker selection, rendered model list, or model-level enforcement is not a general provider access-control boundary.
- Masking `YOLO_SERVICE_OPENAI_AUTH_BROKER_ENDPOINT` or `YOLO_OPENAI_AUTH_HOST_SOCKET` can affect yolo's broker client route. It does not erase saved credentials, disable Pi's native provider, or confine arbitrary same-UID code. Clearing one route alone also does not establish the other is absent.
- No claim here establishes which path the other machine's Pi used. This is a source/design audit, not an inspection of the incident's environment, Pi settings, auth files, credential store, process state, or network traffic.
- No saved login should be deleted or rewritten to implement a launch policy. Arbitrary host code and same-UID jail processes are outside a Pi profile-selection guarantee.

## 3. Accepted provider-use policy

The policy boundary is **normal Pi model calls made through Pi's supported provider runtime**.
An active Pi profile set must restrict those calls to its selected providers even when Pi has
saved native or broker-seeded credentials. With no active profile, preserve Pi's native behavior.
Do not delete, rewrite, or revoke saved login files to enforce the launch policy.

This is not filesystem confinement against a user who can read the same auth store, nor a claim
that a jail process cannot inspect another readable file. Rendered selection and broker-route
masking alone do not satisfy this policy; the extension in [§3.2](#32-how-the-extension-holds-the-boundary) does.

### 3.1 The request boundary

- **With an active set:** allow only its normalized Pi provider IDs. Duplicate profiles on one
  provider deduplicate; existing per-provider model policy remains additional, not a substitute.
- **Without a profile:** no yolo provider restriction. Do not infer one from selected pack closure,
  saved credentials, rendered catalog rows or a previous invocation's persistent selection.
- **At dispatch:** check the actual physical provider after virtual routing on every request, retry
  and continuation. A previously selected/resumed out-of-set model cannot bypass this check.
- **Supported calls:** Pi's normal runtime dispatch, including assistant/compaction/summary/cache-warm
  calls and extension/SDK/codemode chat, image and classifier calls through its model runtime. Deferred
  fetch/cancel of a model request uses the same provider boundary. A router's classifier is itself a
  model call; allowing the final chat route does not exempt its auxiliary provider.
- **Before request authentication:** deny without running the provider's own credential resolver,
  token refresh or provider network transport. As built, Pi still *reads* the saved credential to
  choose which auth method receives it, and an expired OAuth login takes Pi's credential lock
  ([§3.4](#34-what-the-extension-cannot-close)). Native startup availability discovery is not
  request dispatch; the policy does not suppress all auth activity in the process.
- **Failure:** invalid/empty active-set policy is an error, not no-profile fallback: the extension
  blocks every provider. A Pi too old to take a provider object is warned at session start, not
  refused ([PAS-D5](#decision-ledger)); an extension cannot refuse a launch. Denials are worded to
  be non-retryable, name the provider, the set and the way out, and never tokens or headers.

The policy belongs to the process invocation. Host `-p` overrides write no persistent Pi settings:
the policy travels in the environment. A child `pi` process inherits it and loads the same extension.
A pi-subagents child loads it even with its own extensions off, because the extension registers itself
as a required child extension ([PAS-D6](#decision-ledger)).
Reload re-runs the extension, and a new or resumed session re-checks every block. A launch does not change another process
already running. Explicitly disabling extensions disables the block ([§3.4](#34-what-the-extension-cannot-close)).

### 3.2 How the extension holds the boundary

The enforcement is an extension yolo ships and never a Pi fork, by the maintainer's ruling
([OQ-PAS2](#decision-ledger)): if no extension could hold the boundary, the policy would be
dropped rather than half-enforced.

The extension registers, for each provider ID outside the set, a **native provider** (Pi's
one-argument `registerProvider`). Pi then dispatches that ID to it instead of to its built-in
provider. The candidates are Pi's built-in providers, `models.json` rows, and any provider the
live registry knows at session start.

Every runtime call runs `ModelRuntime.prepareRequest`, which resolves the provider's auth before
it calls any provider method. Pi's preflights (`AgentSession._getRequiredRequestAuth`,
`ModelRegistry.getApiKeyAndHeaders`) resolve the same auth. So the blocking provider refuses from
**auth**:

- Its key method resolves by throwing yolo's denial. Pi reports
  `API key auth failed for provider <id>: yolo: provider "<id>" is outside …`, since pi-ai keeps
  the cause in the message.
- Its OAuth method exists so a saved OAuth login also reaches the denial: pi-ai hands a stored
  OAuth credential only to an OAuth method. `toAuth` and `refresh` both refuse.
- Its key `check` reports unconfigured auth (`undefined`). Pi therefore does not default to a
  blocked provider during startup/clear model selection and `Ctrl+S` in `/model` cannot save it as
  `defaultProvider` in `settings.json` ([PAS-D7](#decision-ledger)).
- `filterModels` returns nothing, so `/model` and the available list hide the provider. The
  catalog stays, so a resumed or `--model` selection meets the denial instead of an unknown model.
- Both login methods refuse, so `/login` stores nothing for a blocked provider.
- It has no `refreshModels`, so no catalog is fetched with the provider's credential.
- Its streams refuse too. When `models.json` overlays a row on it, Pi composes auth through the
  blocking provider's methods, so a composed row is refused the same way.

A provider of virtual models alone is never blocked: a virtual model's request is checked at the
physical model it routes to. The extension re-checks on `session_start`, `model_select`, `input`, `before_agent_start` and
`turn_start`. Another extension that put its own provider in a block's place gets it blocked
again there. `model_select` also warns when the chosen model's provider is outside the set.

**What was rejected.** A `ProviderConfig` override with a refusing `streamSimple` keeps Pi's
built-in auth, so the saved credential is resolved, and refreshed, before the refusal. The
`before_provider_request` hook carries no deny result, and Pi catches handler errors and
continues. `model_select` and `before_agent_start` cannot reach nested calls, so they only warn.
Filtering credentials or environment at launch (option A) cannot reach Pi's saved logins or ambient
cloud credentials, and is not built.

### 3.3 Explicit exclusions

No saved login is deleted, rewritten, revoked, or widened to enforce selection. Ordinary allowed
Pi authentication keeps its native behavior; the policy installs no alternative credential store.
This is not a same-UID filesystem/network boundary. Deliberate standalone `pi-ai` calls,
arbitrary HTTP clients, trusted code bypassing the managed runtime, or a manually unconfigured
process are outside the supported-call guarantee. Menus may aid discovery but their contents are
not acceptance evidence. No incident-machine repair or live provider/account proof is claimed.

### 3.4 What the extension cannot close

Measured in stock Pi 1.0.1 or read in upstream `70759f48`:

- **Credential reads.** Pi reads a blocked provider's saved credential before the refusal, to pick
  the auth method. For an expired OAuth login Pi also takes its credential-store lock, and the
  refusal happens inside it. Nothing is written or sent.
- **`models.json` key commands.** A row's `apiKey` written as a `!command` runs before the block's
  resolve. Yolo writes only `${VAR}` references and literals there.
- **Disabled extensions.** `pi --no-extensions` typed by hand loads no block. pi-subagents children
  are covered: the extension adds itself to pi-subagents' required child extensions for the
  session, which pi-subagents loads into every child after agent defaults and `extensions: []`, and
  a `denyExtensions` ceiling then refuses the child instead of running it unblocked. A native
  child placed on a Herdr machine is refused too, because a remote pane cannot take a required
  extension. Left open:
  - pi-subagents' external runners, local commands it excludes from that registry, one of which may
    run `pi --no-extensions` with the policy in its environment and no block;
  - a pi-subagents without the `v1` registry (older, or one that changed it), which ignores the
    entry silently;
  - another extension that registers required child extensions through pi-subagents' own
    `registerRequiredChildExtensions`: it allows one registration per session, so that extension's
    call fails if yolo wrote first, and its entries outlive its `dispose()` if yolo wrote after.
    No such extension ships with yolo; a pi-subagents API that takes several owners per session
    would close it.
- **Pi's own CLI subcommands** build a model runtime without loading extensions:
  `pi auth print-api-key`, `pi auth print-bearer-token` and `pi auth check --credentials` read (and
  for an expired OAuth login, refresh) a blocked provider's saved credential, and `pi update models`
  refreshes catalogs with each built-in's credential. These are explicit user commands, not model calls.
- **Startup availability.** Pi's first availability pass runs before extensions are applied, so it
  asks each built-in's own read-only auth check once.
- **Another extension's late registration.** It wins until the next re-check event above.
  Trusted extension code is outside the guarantee ([§3.3](#33-explicit-exclusions)).
- **In-process SDK runtimes** created without loading extensions, and direct `pi-ai` calls.
- **An old Pi** without `registerNativeProvider` (before 0.81.0) cannot take the block, and is warned.

### 3.5 Settled limits and upstream follow-up (`PAS-D8`, `PAS-D9`)

Both remaining disposition questions are settled as **designer decisions (2026-12-02, reversible by
the owner)**:

1. **The [§3.4](#34-what-the-extension-cannot-close) leaks stand as documented limits ([PAS-D8](#PAS-D8),
   settling [OQ-PAS3](#OQ-PAS3); user-guide note unbuilt).** Option A: nothing further is built in
   yolo to close them (no launch-side `--no-extensions` refusal or credential-read suppression).
   Each item is a credential read, an explicit user CLI subcommand, an explicit opt-out flag, an
   older Pi, or trusted in-process code rather than a normal supported model call
   ([OQ-PAS1](#decision-ledger)), and closing most of them would require a Pi fork
   ([OQ-PAS2](#decision-ledger)).
   - **Follow-up:** document these limits in
     [`userguide/guides/providers-and-models.md`](../../userguide/guides/providers-and-models.md)
     beside Pi's active profile set behavior (what the extension blocks — normal supported model
     calls without touching saved logins — and the [§3.4](#34-what-the-extension-cannot-close)
     limits), then graduate this design doc to `docs/reference/`.

2. **Ask `pi-subagents` upstream for a multi-owner required-child-extension registry ([PAS-D9](#PAS-D9),
   settling [OQ-PAS4](#OQ-PAS4); maintainer action).** Option A: file a small upstream issue on
   `pi-subagents` requesting a per-owner registration API where each extension's entries are
   removed on its own `dispose()`, so yolo's policy extension and any future extension can both
   require child extensions in the same session without silent conflict. Filing the upstream issue
   is a maintainer action and does not block graduating this doc.

## Open Questions

None. Every filed question is settled in the [Decision Ledger](#decision-ledger)
([OQ-PAS3](#OQ-PAS3) / [PAS-D8](#PAS-D8) and [OQ-PAS4](#OQ-PAS4) / [PAS-D9](#PAS-D9) are settled as
designer decisions that the owner may overturn).

## Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| OQ-PAS1 | Owner: yes, an active profile set constrains normal supported Pi calls despite saved credentials; no-profile launches preserve native behavior and saved login files remain untouched. Vantage comment `e5b4ea51`, round 0 | 2026-10-07 | [§3](#3-accepted-provider-use-policy) | ✅ |
| OQ-PAS2 | Owner: no Pi fork. Enforcement is an extension yolo ships (or yolo-only launch shaping); if neither works the policy is dropped rather than half-enforced, and Pi's own credential store stays outside yolo's management. The maintainer's words: *"if we can ship a Pi extension to do this, great. Shipped with YoloJail. I can't rely on a fork of Pi. That's unworkable. But if this is just not doable with Pi, that's fine. We just won't do it."* | 2026-10-08 | [§3.2](#32-how-the-extension-holds-the-boundary) | ✅ |
| PAS-D1 | Agent: enforce with a native blocking provider per out-of-set ID that refuses from auth, so every runtime call and preflight is refused before the provider's own credential resolver or refresh runs | 2026-10-08 | [§3.2](#32-how-the-extension-holds-the-boundary) | ✅ |
| PAS-D2 | Agent: the policy travels as `YOLO_PI_PROVIDER_POLICY` (allowed IDs plus profile names, for the wording); an unreadable one blocks every provider | 2026-10-08 | [§3.1](#31-the-request-boundary) | ✅ |
| PAS-D3 | Agent: a blocked provider counts configured but lists no available model, so `/model` hides it and a selection meets yolo's denial, not Pi's `/login` advice | 2026-10-08 | [§3.2](#32-how-the-extension-holds-the-boundary) | ✅ |
| PAS-D4 | Agent: `model_select` warns only; launch-time credential filtering (option A) is not built | 2026-10-08 | [§3.2](#32-how-the-extension-holds-the-boundary) | ✅ |
| PAS-D5 | Agent: a Pi too old for provider objects is warned at session start, not refused; an extension cannot refuse a launch | 2026-10-08 | [§3.1](#31-the-request-boundary) | ✅ |
| PAS-D6 | Agent: the extension writes itself into pi-subagents' required child extension registry each session (keeping other hosts' entries, removed at shutdown), so children with extensions off still load the block; it conflicts with a second host using pi-subagents' one-per-session API ([§3.4](#34-what-the-extension-cannot-close)) | 2026-10-08 | [§3.4](#34-what-the-extension-cannot-close) | ✅ |
| PAS-D7 | Agent (supersedes the configured-check half of PAS-D3): a blocked provider's key `check` reports unconfigured (`undefined`) instead of configured, preventing Pi's startup/clear pass from defaulting to a blocked provider and `Ctrl+S` in `/model` from saving it as `defaultProvider` (`5e5c9d2af`) | 2026-10-12 | [§3.2](#32-how-the-extension-holds-the-boundary) | ✅ |
| <a id="PAS-D8"></a><a id="OQ-PAS3"></a>PAS-D8 ([OQ-PAS3](#OQ-PAS3)) | *Designer decision (2026-12-02, reversible by the owner; unbuilt).* **Option A — the [§3.4](#34-what-the-extension-cannot-close) leaks stand as the extension's documented limits; nothing more is built, and [`userguide/guides/providers-and-models.md`](../../userguide/guides/providers-and-models.md) documents them as limits of a Pi active profile set.** Each item is a credential read, an explicit user CLI subcommand, an explicit opt-out flag, an older Pi, or trusted in-process code rather than a normal supported model call ([OQ-PAS1](#decision-ledger)), and closing most of them would require a Pi fork ([OQ-PAS2](#decision-ledger)). Rejected alternative: **B** (refuse a visible `--no-extensions` at launch while letting the rest stand — closes only one explicit user flag while leaving `pi auth print-api-key`, credential reads, and in-process SDK calls open, adding launch-side flag parsing outside the [OQ-PAS1](#decision-ledger) model-call boundary) | 2026-12-02 | [§3.5](#35-settled-limits-and-upstream-follow-up-pas-d8-pas-d9) | unbuilt |
| <a id="PAS-D9"></a><a id="OQ-PAS4"></a>PAS-D9 ([OQ-PAS4](#OQ-PAS4)) | *Designer decision (2026-12-02, reversible by the owner; maintainer action).* **Option A — file a small upstream issue on `pi-subagents` asking for a per-owner required-child-extension registry, each removed on its own `dispose()`.** The conflict between two extensions registering required child extensions is silent when it happens, and the fix is cheap upstream and impossible in yolo without a fork. Rejected alternative: **B** (wait until a second extension ships — leaves a silent conflict trap for any user or third-party extension that adopts `registerRequiredChildExtensions` first) | 2026-12-02 | [§3.5](#35-settled-limits-and-upstream-follow-up-pas-d8-pas-d9) | maintainer action |

## 4. Evidence checked

**2026-12-02, audit at `f9d9d839e36a`.** Re-verified
[`yolo-provider-policy.js`](../../packs/pi/home/.pi/agent/extensions/yolo-provider-policy.js),
[`packs/pi/pack.toml`](../../packs/pi/pack.toml), [`packs/pi/derive.lua`](../../packs/pi/derive.lua),
[`yolo-openai-auth.js`](../../packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js), and
[`loophole.toml`](../../packs/codex-auth/loopholes/openai-auth-broker/loophole.toml).
Ran [`pi_provider_policy_extension_test.go`](../../internal/entrypoint/pi_provider_policy_extension_test.go)
(`TestShippedPiPackDeliversTheProviderPolicyExtension` and `TestPiProviderPolicy*`, including
`TestPiProviderPolicyUnderPisOwnRuntime` under stock npm Pi 1.0.1), all green.

**2026-10-08, the extension.** Upstream Pi `70759f48` was read for `ModelRuntime`
(`composeProvider`, `prepareRequest`, `registerNativeProvider`), pi-ai's `resolveProviderAuth`,
the provider composer and `AgentSession`'s preflights.
[`pi_provider_policy_extension_test.go`](../../internal/entrypoint/pi_provider_policy_extension_test.go)
loads the shipped extension into the installed Pi (stock npm 1.0.1 here; yolo's 1.0.4 build also passes), offline. The home holds saved
logins outside the set and a `models.json` row, and the policy comes from Pi's real env derive.
Every out-of-set call ends with the denial, the set's own key still resolves, the expired login is
not refreshed, `auth.json` is unchanged and nothing is fetched. A session prompt ends with the
denial once, unretried. Run by hand with the policy unset, the same harness reached the network
and refreshed the expired login.

The repository claims above were checked read-only at base `d5bc7a4188badeb56e1a2cb5591916bf69249723` against the Pi pack's declared needs, the Pi derive's prelaunch predicate, host prelaunch composition, Pi's extension registration and broker client, and the broker loophole manifest. The installed Pi source read was limited to provider composition, registration/unregistration, and credential resolution. No credential values, Pi settings, auth files, keychain, broker state, or incident-machine data were read; no agent, provider API, or model was invoked.

The installed source confirms only what that installed 1.0.4 build supports: persistent credential storage, built-in providers surviving removal of an extension override, and stored credentials being considered before ambient auth. The installed fork commit and dirty state are unknown. This cannot establish the other machine's installed build or the incident's actual auth route.

On 2026-10-07, the installed public extension docs/declarations, request-event runner, SDK wiring,
model-registry facade, agent-session auth preflights and model-runtime dispatch were rechecked. Package metadata names the source
repository [earendil-works/pi](https://github.com/earendil-works/pi). The configured `pi-fork` source
pack independently declares that upstream's `main` plus a format-patch series; it is not a distinct
GitHub fork. Its first patch's base is recorded in the retired implementation plan (git history),
not assumed to identify installed bytes. A scout must pin/replay the declared source and series in a
writable candidate before assigning the API writer. No installed Pi file was edited; no auth/settings
file, account endpoint or live model was used.
