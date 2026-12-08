---
title: "Host Pi OpenAI Codex auth (OQ-3 Option A): build hand-off"
date: 2026-12-08
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Task s1 (marker dispatch in refreshToken/refresh for OQ-3 Option A), then Task s2 (one-time own-login notice and host-witness brokerFailure disclosure)"
depends-on:
  - pi-host-openai-auth.md
tags: [plan, pi, host, openai-auth, credentials]
summary: "Tree-grounded hand-off for the remaining unbuilt work in pi-host-openai-auth.md: OQ-3 Option A marker dispatch in yolo-openai-auth.js refreshToken/refresh, one-time own-login notice at session_start, and YOLO_USE_PROFILES host-witness handling in brokerFailure."
---

# Host Pi OpenAI Codex auth (OQ-3 Option A): build hand-off

**Design stamped at:** `f5febb8b326f81f1ce82ebcc83ad06b914bc132b`

**Written against:** `f5febb8b326f81f1ce82ebcc83ad06b914bc132b`, 2026-12-08. Planning only; no
runtime changed by this document. **Design:**
[`pi-host-openai-auth.md`](pi-host-openai-auth.md). Precedence: the design wins on behavior; the
tree wins on cosmetic facts; this plan is advice and is first to be wrong. Never twist code to
match an overtaken plan. Stop and report without committing if a named seam disappears, a proposed
red test is not red for the stated reason, someone else's file is dirty, a fix crosses a task's
fence, or an out-of-scope gate fails.

## Already built (do not redo)

- **Step 1 ([`PH-D5`](pi-host-openai-auth.md#PH-D5), catalog refresh noise):** dissolved on
  2026-10-05 by [`providers.md` OQ-3](../reference/providers.md#bi-oq-3). `packs/pi/derive.lua`
  skips emitting `models.json` rows for pi's built-in providers (`TestNoAgentCataloguesAProviderItHasBuiltIn`).
- **Step 3 ([`PH-D1`](pi-host-openai-auth.md#PH-D1)–[`PH-D4`](pi-host-openai-auth.md#PH-D4),
  native provider host route):** built 2026-10-04 in
  `packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js` and pinned by
  `internal/entrypoint/pi_openai_auth_extension_test.go`,
  `internal/entrypoint/pi_openai_auth_refusal_test.go`,
  `internal/entrypoint/pi_openai_auth_native_test.go`, and
  `internal/openaiauthhost/host_test.go` (`TestPreparePiUsesHostSocketWithoutStartingAdapter`).

What remains unbuilt is **Step 2** (marker dispatch, [`OQ-3`](pi-host-openai-auth.md#decision-ledger)
Option A) and **Step 4** (the two disclosures: one-time own-login notice at `session_start`, and
host-witness handling in `brokerFailure`).

## Map

| Path | Change | Task |
| :--- | :--- | :--- |
| `packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js` | Add `BROKER_REFRESH_MARKER` (`/^yolo-broker:[1-9][0-9]*$/`) and route `oauth.refresh` (native route) and `oauth.refreshToken` (`ProviderConfig` route) to `brokerToken` only for broker-marked credentials and to pi's built-in `openai-codex` refresh otherwise; refuse with a clear error if pi's built-in refresh is unavailable rather than falling back to the broker. | s1 |
| `internal/entrypoint/pi_openai_auth_extension_test.go` | Add marker-dispatch tests across both routes (`piJailRoute`, `piHostRoute`): broker-marked credential hits the client and never pi's built-in refresh; non-broker own credential hits pi's stubbed built-in refresh and never the client; missing built-in refresh errors without calling the broker. | s1 |
| `internal/entrypoint/pi_openai_auth_hostlaunch_test.go` | Pass a broker-marked credential (`{ refresh: "yolo-broker:1" }`) to `view.refresh` in `runPiAuthFailure` so the `brokerFailure` suite continues exercising the broker refresh path after marker dispatch lands. | s1 |
| `internal/entrypoint/pi_openai_auth_native_test.go` | Extend pi-runtime coverage (when `@earendil-works/pi-coding-agent` is installed) to pin near-expiry refresh of a stored own login against `https://auth.openai.com/oauth/token` with zero `yolo` calls, while leaving `auth.json` untouched on failure. | s1 |
| `packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js` | Extract `piAgentDir(env)` from `codexListFile(env)` so `auth.json` follows `PI_CODING_AGENT_DIR`; emit a one-time `session_start` notice when `HOST_SOCKET_ENV` is set and `auth.json` holds a stored non-broker `openai-codex` OAuth login; recognize `YOLO_USE_PROFILES` as the host-launch witness in `brokerFailure` so `yolo host -p <non-codex> -- pi` stops claiming pi was not started through `yolo host`. | s2 |
| `internal/entrypoint/pi_openai_auth_extension_test.go` | Add `session_start` tests for the one-time own-login notice: fires once (UI notify and non-UI `console.warn`) when `HOST_SOCKET_ENV` is set and `auth.json` (including under `PI_CODING_AGENT_DIR`) holds a personal OAuth login; silent for broker-marked entries, missing/empty/malformed `auth.json`, and when `HOST_SOCKET_ENV` is unset. | s2 |
| `internal/entrypoint/pi_openai_auth_hostlaunch_test.go` | Add a `yolo host` without-socket case (`YOLO_USE_PROFILES` set, no `YOLO_OPENAI_AUTH_HOST_SOCKET`, no jail witness) asserting `brokerFailure` does not claim pi was not started through `yolo host` and advises launching with a profile that selects `openai-codex`; pin `YOLO_USE_PROFILES` in `TestPiOpenAIAuthExtensionSpellsTheClientsRouteVariables` against `WireTables()`. | s2 |
| `internal/cli/hostopenaiauth_test.go` | Add a caller-driven test verifying `composeHostVars` for `pi` on a non-codex profile (`zai`) emits `YOLO_USE_PROFILES` and withholds `YOLO_OPENAI_AUTH_HOST_SOCKET`, pinning the Go producer side of the witness. | s2 |
| `docs/design/pi-host-openai-auth.md` | Update the `OQ-3` row's `Built` column and `next:` frontmatter once both tasks are green; keep the manual live host-pi check honestly marked pending. | s2 |

## Reuse and engineering choices

- **Exact marker spelling (`internal/openauthclient/codex.go:13`):** `brokerRefreshMarker` is
  `^yolo-broker:[1-9][0-9]*$`, matching what `brokerToken` emits (`yolo-broker:${view.generation}`
  where `view.generation` is a positive safe integer). Use the identical regex
  `/^yolo-broker:[1-9][0-9]*$/` in `yolo-openai-auth.js` so malformed, zero-generation, or empty
  `refresh` values are never misclassified as broker credentials.
- **Both registrations share one dispatch helper:** `yolo-openai-auth.js` registers `openai-codex`
  in two places — `nativeCodexProvider` (`auth.oauth.refresh(credential, signal)`, lines 381–388)
  and the `ProviderConfig` fallback (`oauth.refreshToken(credentials, signal)`, lines 468–475).
  Both must run the same marker check:
  - On a broker-marked credential: call `brokerToken(signal)` (with `type: "oauth"` added on the
    native route, matching existing behavior).
  - On any non-broker credential: call pi's built-in `openai-codex` refresh
    (`base.auth.oauth.refresh(credential, signal)`). On the native route `base` is already in hand;
    on the `ProviderConfig` route call `await builtinCodexProvider()` lazily so startup pays no
    extra cost when not refreshing an own login. Pass `{ type: "oauth", ...credential }` if
    `credential?.type` is absent so pi's built-in refresh always sees the OAuth credential shape it
    expects.
  - **Fail closed when built-in refresh is absent:** if `typeof base?.auth?.oauth?.refresh !== "function"`,
    throw an explicit error stating that pi's built-in `openai-codex` refresh is unavailable to
    refresh the stored personal login, rather than falling back to `brokerToken(signal)` (which
    would silently overwrite the user's personal login).
- **Reuse `piAgentDir(env)` for `auth.json`:** `codexListFile(env)` (`yolo-openai-auth.js`, lines 111–126)
  already implements pi's `PI_CODING_AGENT_DIR` resolution (`~`, `~/...`, explicit path, else
  `~/.pi/agent`). Extract `piAgentDir(env = process.env)` and read `join(piAgentDir(), "auth.json")`
  in a read-only helper (`hasStoredOwnCodexLogin`) that catches missing/unreadable/malformed JSON
  and never writes or locks `auth.json`.
- **Reuse `YOLO_USE_PROFILES` as the host-launch witness — no new `YOLO_*` env var:**
  `composeHostVarsWith` (`internal/cli/host.go`, lines 3417–3438) unconditionally emits all three
  `entrypoint.WireTables()` (`YOLO_PROVIDERS`, `YOLO_PROFILES`, `YOLO_USE_PROFILES`) on every
  `yolo host --` launch, even as `"{}"`, *after* composition removals so no `env_sources` null can
  unset them. Outside a jail (`!inJail()`), `YOLO_USE_PROFILES` is set if and only if the process
  was launched through `yolo host`. Reusing it avoids inventing a new `YOLO_*` variable (and avoids
  touching `internal/cli/run/unknownlaunchenv_census_test.go` or `yolo host env` goldens) while
  remaining pinned across the Go/JS boundary by both `WireTables()` and a `composeHostVars` test.
- **No Go production code change expected:** `openaiauthhost.Prepare` (`internal/openaiauthhost/host.go`)
  already withholds `auth.json` writes at the host ([`NC-D37`](../plans/notch-convergence.md#NC-D37))
  and `internal/cli/host.go` already emits `YOLO_USE_PROFILES`.

## Traps and gates common to every implementation task

- **`runPiAuthFailure` passes `{}` to `view.refresh` (`internal/entrypoint/pi_openai_auth_hostlaunch_test.go:95`).**
  Today `view.refresh({}, signal)` reaches `brokerToken` only because `refreshToken`/`refresh`
  ignores its credential argument. Once marker dispatch lands, `{}` is not broker-marked and will
  route to pi's built-in refresh instead of `brokerFailure`. Update `runPiAuthFailure` to pass
  `{ refresh: "yolo-broker:1" }` so `brokerFailure` is actually exercised on `refresh`.
- **Existing `piBuiltinProvidersStubJS` throws on `refresh` (`internal/entrypoint/pi_openai_auth_extension_test.go:276`).**
  The existing stub has `refresh: async () => { throw new Error("pi's own refresh ran"); }`, which
  is a great built-in sentinel for broker-marked tests (it guarantees a broker-marked refresh never
  touches the built-in). For own-login refresh tests, provide a stub whose `auth.oauth.refresh`
  records the credential it received and returns a refreshed own-login object (e.g.,
  `{ type: "oauth", access: "own-refreshed", refresh: "own-refresh-2", expires: ... }`).
- **Every stop names the next step** (repo invariant). Both the own-login `session_start` notice
  and the host-without-socket `brokerFailure` message must give the user the concrete next step
  (`/login` → `OpenAI Codex (yolo shared login)` to switch; relaunch with a profile selecting
  `openai-codex`, e.g. `yolo host -p codex -- pi`, to expose yolo's shared login).
- **Never touch `auth.json`:** `yolo-openai-auth.js` must only *read* `auth.json` for the own-login
  notice, never write, create, chmod, or lock it (`NC-D37`, pinned by
  `TestPiOpenAIAuthUnderPisOwnRuntimeIsConfiguredByTheHostSocketAlone`).
- **No agent tests:** do not run interactive `pi` or make network requests; all verification is
  offline through the Node harnesses and (where installed) `createAgentSessionServices` with
  `PI_OFFLINE=1` and a throwing `globalThis.fetch`.
- **Standard build gates:** caller-driven red test first; targeted
  `go test -short -timeout 120s ./internal/entrypoint -run 'TestPiOpenAIAuth|TestShippedPiPackDeliversOpenAIAuthExtension'`
  (and `./internal/cli -run 'TestHost.*OpenAI|TestHostExecUsesManagedOpenAIAuthLaunch'` in s2);
  `just format`; leave full-repo `just check-ci` and integration suite to landing.

## Tasks

### Task s1: Add marker dispatch in `yolo-openai-auth.js` refresh paths (`OQ-3` Option A)

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 120s ./internal/entrypoint -run 'TestPiOpenAIAuth'`
- **Criteria:**
  - **c1:** On both the native host route (`auth.oauth.refresh`) and the `ProviderConfig` jail/fallback route (`oauth.refreshToken`), a credential whose `refresh` matches `^yolo-broker:[1-9][0-9]*$` refreshes via `yolo internal openai-auth-client token` and never calls pi's built-in `openai-codex` refresh.
  - **c2:** On both routes, a credential whose `refresh` does not match `^yolo-broker:[1-9][0-9]*$` (a stored personal OpenAI login) delegates to pi's built-in `openai-codex` `auth.oauth.refresh(credential, signal)`, returns its refreshed credential, and never invokes `yolo`.
  - **c3:** When refreshing a non-broker credential and pi's built-in `openai-codex` refresh is unavailable, the extension rejects with an explicit error and never falls back to `brokerToken` (never silently overwrites a personal login).
  - **c4:** Node-harness tests in `internal/entrypoint/pi_openai_auth_extension_test.go` pin c1–c3 across both `piJailRoute` and `piHostRoute` (failing if marker dispatch is removed from either registration), `internal/entrypoint/pi_openai_auth_hostlaunch_test.go` passes `{ refresh: "yolo-broker:1" }` in `runPiAuthFailure`, and `internal/entrypoint/pi_openai_auth_native_test.go` pins near-expiry own-login refresh under pi's own runtime when installed.
  - **c5:** `go test -short -timeout 120s ./internal/entrypoint -run 'TestPiOpenAIAuth'` passes.

- **Settled, do not re-open:** [`OQ-3`](pi-host-openai-auth.md#decision-ledger) Option A — keep a
  stored personal login via marker dispatch in `refreshToken`/`refresh`; `/login` stays yolo's
  shared login while the extension is loaded; do not write `auth.json` and do not introduce a
  managed `pi` home.
- **Tests first:** Add `TestPiOpenAIAuthExtensionDispatchesRefreshByBrokerMarker` in
  `internal/entrypoint/pi_openai_auth_extension_test.go` running both `piJailRoute` and
  `piHostRoute` with: (a) `{ type: "oauth", access: "old", refresh: "yolo-broker:4", expires: 1 }`
  calling `yolo` and not built-in refresh; (b) `{ type: "oauth", access: "own", refresh: "rt-personal", expires: 1 }`
  calling the stubbed built-in refresh with the credential and `signal` and making zero `yolo`
  calls; (c) non-broker credentials with edge markers (`""`, `"yolo-broker:0"`, `"yolo-broker:abc"`)
  not matching the broker regex; and (d) missing built-in refresh rejecting with zero `yolo` calls.
  Confirm red before editing `yolo-openai-auth.js`.
- **Change:** In `packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js`, add
  `BROKER_REFRESH_MARKER = /^yolo-broker:[1-9][0-9]*$/`, `isBrokerCredential(credential)`, and
  `refreshCodexCredential(credential, signal, builtinBase)`. Wire `nativeCodexProvider`'s
  `auth.oauth.refresh` and the `ProviderConfig` registration's `oauth.refreshToken` through it.
  Update `runPiAuthFailure` in `internal/entrypoint/pi_openai_auth_hostlaunch_test.go` to pass
  `{ refresh: "yolo-broker:1" }` to `view.refresh`. Add a near-expiry own-login refresh case to
  `internal/entrypoint/pi_openai_auth_native_test.go` verifying `getAuth` attempts
  `https://auth.openai.com/oauth/token` with zero `yolo` calls and leaves `auth.json` unchanged.
- **Gates:** red above, then `go test -short -timeout 120s ./internal/entrypoint -run 'TestPiOpenAIAuth'`,
  `just format`.
- **Fence:** `packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js`,
  `internal/entrypoint/pi_openai_auth_extension_test.go`,
  `internal/entrypoint/pi_openai_auth_hostlaunch_test.go`, and
  `internal/entrypoint/pi_openai_auth_native_test.go` only; do not alter `openaiauthhost` or `auth.json`
  writing (`NC-D37`). **Commit:** `feat(pi): dispatch openai-codex refresh by broker marker`.

### Task s2: Add one-time own-login notice and host-witness `brokerFailure` disclosure

- **Seat:** build
- **After:** s1
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 120s ./internal/entrypoint -run 'TestPiOpenAIAuth' && go test -short -timeout 120s ./internal/cli -run 'TestHost.*OpenAI|TestHostExecUsesManagedOpenAIAuthLaunch'`
- **Criteria:**
  - **c1:** At `session_start`, when `YOLO_OPENAI_AUTH_HOST_SOCKET` is set and `auth.json` (under `PI_CODING_AGENT_DIR`, else `~/.pi/agent`) contains a stored non-broker `openai-codex` OAuth entry, the extension emits a one-time notice (via `ctx.ui.notify(..., "info")` when `ctx?.hasUI`, else `console.warn`) stating that pi is using the user's own stored ChatGPT login rather than yolo's shared login and naming `/login` → `OpenAI Codex (yolo shared login)` as the next step; repeated `session_start` events in the same load do not repeat it.
  - **c2:** The own-login notice does not fire when `YOLO_OPENAI_AUTH_HOST_SOCKET` is unset, when `auth.json` is absent/empty/malformed, or when `auth.json`'s `openai-codex` entry is broker-marked (`yolo-broker:<gen>`).
  - **c3:** When neither `YOLO_SERVICE_OPENAI_AUTH_BROKER_ENDPOINT` nor `YOLO_OPENAI_AUTH_HOST_SOCKET` is set and `!inJail()`: if `YOLO_USE_PROFILES` is set (the host-launch witness emitted by `yolo host --`), `brokerFailure` does not claim pi was not started through `yolo host` — it states that this `yolo host` launch did not expose yolo's shared OpenAI login, names launching with a profile that selects `openai-codex` (e.g. `yolo host -p codex -- pi`), and retains the client's own detail in parentheses; if `YOLO_USE_PROFILES` is unset, `brokerFailure` keeps today's direct-launch message.
  - **c4:** Caller-driven tests pin both halves of the witness and both disclosures: `internal/entrypoint/pi_openai_auth_extension_test.go` (own-login `session_start` notice positive, once-only, `PI_CODING_AGENT_DIR`, UI vs non-UI, and all negative cases), `internal/entrypoint/pi_openai_auth_hostlaunch_test.go` (`YOLO_USE_PROFILES` host-without-socket case + spelling pin against `WireTables()`), and `internal/cli/hostopenaiauth_test.go` (`composeHostVars` for `pi` on `-p zai` sets `YOLO_USE_PROFILES` and withholds `YOLO_OPENAI_AUTH_HOST_SOCKET`).
  - **c5:** `docs/design/pi-host-openai-auth.md` records `OQ-3` Option A as built (keeping the manual live host-pi check honestly marked pending), and the verify command passes.

- **Settled, do not re-open:** [`pi-host-openai-auth.md`](pi-host-openai-auth.md#5-build-order-and-the-tests-that-pin-each-step)
  §5 step 4 and [`OQ-3`](pi-host-openai-auth.md#decision-ledger) Option A. Reuse
  `YOLO_USE_PROFILES` (already emitted unconditionally by `internal/cli/host.go`, lines 3433–3438) rather
  than adding a new `YOLO_*` environment variable.
- **Tests first:** Add the own-login `session_start` test in
  `internal/entrypoint/pi_openai_auth_extension_test.go` and the host-without-socket test in
  `internal/entrypoint/pi_openai_auth_hostlaunch_test.go`; confirm both fail before editing
  `yolo-openai-auth.js`.
- **Change:** In `packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js`:
  1. Extract `piAgentDir(env = process.env)` from `codexListFile(env)` and add a read-only
     `storedOwnCodexLoginPath(env = process.env)` helper that inspects
     `join(piAgentDir(env), "auth.json")` for an `openai-codex` OAuth entry failing
     `isBrokerCredential`.
  2. When `process.env[HOST_SOCKET_ENV]` is set and `storedOwnCodexLoginPath()` returns a path,
     emit the one-time notice in `session_start` (`ctx?.hasUI ? ctx.ui.notify(msg, "info") : console.warn(msg)`),
     independent of whether `warnings` is empty (and firing at most once per extension load).
  3. Add `HOST_LAUNCH_WITNESS_ENV = "YOLO_USE_PROFILES"` and branch in `brokerFailure(detail)` when
     `!process.env[BROKER_ENDPOINT_ENV] && !process.env[HOST_SOCKET_ENV] && !inJail()` on
     `Boolean(process.env[HOST_LAUNCH_WITNESS_ENV])`.
  Update `TestPiOpenAIAuthExtensionSpellsTheClientsRouteVariables` in
  `internal/entrypoint/pi_openai_auth_hostlaunch_test.go` to pin `YOLO_USE_PROFILES` against
  `WireTables()`, add the `composeHostVars` witness test in `internal/cli/hostopenaiauth_test.go`,
  and update the `OQ-3` status row and `next:` frontmatter in `docs/design/pi-host-openai-auth.md`.
- **Gates:** red above, then `go test -short -timeout 120s ./internal/entrypoint -run 'TestPiOpenAIAuth'`
  and `go test -short -timeout 120s ./internal/cli -run 'TestHost.*OpenAI|TestHostExecUsesManagedOpenAIAuthLaunch'`,
  `just format`.
- **Fence:** `packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js`,
  `internal/entrypoint/pi_openai_auth_extension_test.go`,
  `internal/entrypoint/pi_openai_auth_hostlaunch_test.go`, `internal/cli/hostopenaiauth_test.go`,
  and `docs/design/pi-host-openai-auth.md` only; no Go production changes unless a test proves
  `YOLO_USE_PROFILES` is absent on a `yolo host -- pi` path; no new `YOLO_*` env vars.
  **Commit:** `feat(pi): disclose own openai-codex login and host-launch witness`.
