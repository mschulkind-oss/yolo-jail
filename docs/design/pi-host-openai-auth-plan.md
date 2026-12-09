---
title: "Host Pi OpenAI Codex auth (OQ-3 Option A): build hand-off"
date: 2026-12-09
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Task s2 (one-time own-login notice at session_start and YOLO_USE_PROFILES host-witness disclosure in brokerFailure), then Task s3 (verify pi-host-openai-auth.md against HEAD and advance stage to BUILT)"
depends-on:
  - pi-host-openai-auth.md
tags: [plan, pi, host, openai-auth, credentials]
summary: "Post-8040bc30c hand-off for pi-host-openai-auth.md: OQ-3 Option A marker dispatch is built; remaining work adds the one-time own-login session_start notice and YOLO_USE_PROFILES host-witness handling in brokerFailure, then verifies pi-host-openai-auth.md against HEAD and advances its stage to BUILT."
---

# Host Pi OpenAI Codex auth (OQ-3 Option A): build hand-off

**Design stamped at:** `f5febb8b326f81f1ce82ebcc83ad06b914bc132b`

**Written against:** `8cf41bb4a4faf06b27b873872c8e036bcd20901b`, 2026-12-09. Planning only; no
runtime changed by this document. **Design:**
[`pi-host-openai-auth.md`](pi-host-openai-auth.md). Precedence: the design wins on behavior; the
tree wins on cosmetic facts; this plan is advice and is first to be wrong. Never twist code to
match an overtaken plan. Stop and report without committing if a named seam disappears, a proposed
red test is not red for the stated reason, someone else's file is dirty, a fix crosses a task's
fence, or an out-of-scope gate fails.

## Built foundations — reuse, do not schedule again

| Unit | Present in this tree (`8cf41bb4a`) | Limit of the claim |
| :--- | :--- | :--- |
| Step 1 ([`PH-D5`](pi-host-openai-auth.md#PH-D5), catalog refresh noise) | Dissolved on 2026-10-05 by [`providers.md` OQ-3](../reference/providers.md#bi-oq-3). `packs/pi/derive.lua` skips emitting `models.json` rows for pi's built-in providers (`TestNoAgentCataloguesAProviderItHasBuiltIn`). | No build needed. |
| Step 3 ([`PH-D1`](pi-host-openai-auth.md#PH-D1)–[`PH-D4`](pi-host-openai-auth.md#PH-D4), native provider host route) | Built 2026-10-04 in `packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js` (`nativeCodexProvider`, `nativeModel`, `piTakesNativeProviders`); pinned by `internal/entrypoint/pi_openai_auth_extension_test.go`, `internal/entrypoint/pi_openai_auth_refusal_test.go`, `internal/entrypoint/pi_openai_auth_native_test.go`, and `internal/openaiauthhost/host_test.go` (`TestPreparePiUsesHostSocketWithoutStartingAdapter`). | Live interactive host-pi session remains a manual host check. |
| s1 — Step 2 ([`OQ-3`](pi-host-openai-auth.md#decision-ledger) Option A, marker dispatch) | Built in `8040bc30c` in `packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js` (`BROKER_REFRESH_MARKER`, `isBrokerRefreshCredential`, `builtinCodexOAuthRefresh`, `delegateBuiltinRefresh` wired into both `nativeCodexProvider`'s `auth.oauth.refresh` and the `ProviderConfig` route's `oauth.refreshToken`); pinned by `TestPiOpenAIAuthExtensionMarkerDispatchOnRefresh` (`internal/entrypoint/pi_openai_auth_extension_test.go`), `TestPiOpenAIAuthUnderPisOwnRuntimeNearExpiryOwnLoginRefreshesThroughOpenAI` (`internal/entrypoint/pi_openai_auth_native_test.go`), and `runPiAuthFailure` passing `{ refresh: "yolo-broker:1" }` (`internal/entrypoint/pi_openai_auth_hostlaunch_test.go`). | Step 4 disclosures (one-time own-login notice at `session_start` and host-witness handling in `brokerFailure`) are not yet built; `docs/design/pi-host-openai-auth.md` is still `stage: DECIDED` (`OQ-3` `Built: Not built`). |

## Map

| Path | Change | Task |
| :--- | :--- | :--- |
| `packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js` | Extract `piAgentDir(env)` from `codexListFile(env)` so `auth.json` follows `PI_CODING_AGENT_DIR`; add a read-only helper reusing `isBrokerRefreshCredential` to detect a stored personal `openai-codex` OAuth login in `auth.json`; emit a one-time `session_start` notice when `HOST_SOCKET_ENV` is set and a stored personal login is present; recognize `YOLO_USE_PROFILES` as the host-launch witness in `brokerFailure` so `yolo host -p <non-codex> -- pi` stops claiming pi was not started through `yolo host`. | s2 |
| `internal/entrypoint/pi_openai_auth_extension_test.go` | Add `session_start` tests for the one-time own-login notice: fires once (both `ctx?.hasUI` notify and non-UI `console.warn`) when `HOST_SOCKET_ENV` is set and `auth.json` (including under `PI_CODING_AGENT_DIR`) holds a personal OAuth login; silent for broker-marked entries, missing/empty/malformed `auth.json`, and when `HOST_SOCKET_ENV` is unset. | s2 |
| `internal/entrypoint/pi_openai_auth_hostlaunch_test.go` | Add a `yolo host` without-socket case (`YOLO_USE_PROFILES` set, no `YOLO_OPENAI_AUTH_HOST_SOCKET`, no jail witness) asserting `brokerFailure` does not claim pi was not started through `yolo host` and advises launching with a profile that selects `openai-codex`; pin `YOLO_USE_PROFILES` in `TestPiOpenAIAuthExtensionSpellsTheClientsRouteVariables` against `WireTables()`. | s2 |
| `internal/cli/hostopenaiauth_test.go` | Add a caller-driven test verifying `composeHostVars` for `pi` on a non-codex profile (`zai`) emits `YOLO_USE_PROFILES` and withholds `YOLO_OPENAI_AUTH_HOST_SOCKET`, pinning the Go producer side of the witness. | s2 |
| `docs/design/pi-host-openai-auth.md` | Verify every claim, symbol, file path, and test name against HEAD; advance frontmatter to `stage: BUILT`; update `next`, `**Status:**`, `§5`, and the `## Decision Ledger` `Built` column for `OQ-3`, keeping the manual live host-pi check honestly marked pending. | s3 |

## Reuse and traps

- **Reuse `isBrokerRefreshCredential` (`packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js:169`)**
  from `8040bc30c` rather than duplicating `BROKER_REFRESH_MARKER` when classifying `auth.json`'s
  `"openai-codex"` entry (`entry?.type === "oauth" && !isBrokerRefreshCredential(entry)`).
- **Reuse `piAgentDir(env)` for `auth.json`:** `codexListFile(env)` (`yolo-openai-auth.js:111–126`)
  already implements pi's `PI_CODING_AGENT_DIR` resolution (`~`, `~/...`, `~\...`, explicit path,
  else `~/.pi/agent`). Extract `piAgentDir(env = process.env)` and read `join(piAgentDir(env), "auth.json")`
  in a read-only helper that catches missing, unreadable, or malformed JSON and never writes,
  creates, chmods, or locks `auth.json` (`NC-D37`).
- **Reuse `YOLO_USE_PROFILES` as the host-launch witness — no new `YOLO_*` env var:**
  `composeHostVarsWith` (`internal/cli/host.go:3417–3438`) unconditionally emits all three
  `entrypoint.WireTables()` (`YOLO_PROVIDERS`, `YOLO_PROFILES`, `YOLO_USE_PROFILES`) on every
  `yolo host --` launch, even as `"{}"`, *after* composition removals so no `env_sources` null can
  unset them (`internal/footer/footer.go:46–54` already uses `!config.InJail() && YOLO_USE_PROFILES`
  as the same witness). Reusing it avoids inventing a new `YOLO_*` variable and avoids touching
  `internal/cli/run/unknownlaunchenv_census_test.go` or `yolo host env` goldens, while remaining
  pinned across the Go/JS boundary by both `WireTables()` and a `composeHostVars` test.
- **No Go production code change expected:** `openaiauthhost.Prepare` (`internal/openaiauthhost/host.go`)
  already withholds `auth.json` writes at the host ([`NC-D37`](../plans/notch-convergence.md#NC-D37))
  and `internal/cli/host.go` already emits `YOLO_USE_PROFILES`.
- **Every stop names the next step** (repo invariant). Both the own-login `session_start` notice
  and the host-without-socket `brokerFailure` message must give the user the concrete next step
  (`/login` → `OpenAI Codex (yolo shared login)` to switch; relaunch with a profile selecting
  `openai-codex`, e.g. `yolo host -p codex -- pi`, to expose yolo's shared login).
- **No agent tests:** do not run interactive `pi` or make network requests; all verification is
  offline through the Node harnesses and (where installed) `createAgentSessionServices` with
  `PI_OFFLINE=1` and a throwing `globalThis.fetch`.

## Tasks

### Task s2: Add one-time own-login notice and host-witness `brokerFailure` disclosure

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 120s ./internal/entrypoint -run 'TestPiOpenAIAuth' && go test -short -timeout 120s ./internal/cli -run 'TestHost.*OpenAI|TestHostExecUsesManagedOpenAIAuthLaunch'`
- **Criteria:**
  - **c1:** At `session_start`, when `YOLO_OPENAI_AUTH_HOST_SOCKET` is set and `auth.json` (under `PI_CODING_AGENT_DIR`, else `~/.pi/agent`) contains a stored non-broker `openai-codex` OAuth entry, the extension emits a one-time notice (via `ctx.ui.notify(..., "info")` when `ctx?.hasUI`, else `console.warn`) stating that pi is using the user's own stored ChatGPT login rather than yolo's shared login and naming `/login` → `OpenAI Codex (yolo shared login)` as the next step; repeated `session_start` events in the same load do not repeat it.
  - **c2:** The own-login notice does not fire when `YOLO_OPENAI_AUTH_HOST_SOCKET` is unset, when `auth.json` is absent/empty/malformed, or when `auth.json`'s `openai-codex` entry is broker-marked (`yolo-broker:<gen>`).
  - **c3:** When neither `YOLO_SERVICE_OPENAI_AUTH_BROKER_ENDPOINT` nor `YOLO_OPENAI_AUTH_HOST_SOCKET` is set and `!inJail()`: if `YOLO_USE_PROFILES` is set (the host-launch witness emitted by `yolo host --`), `brokerFailure` does not claim pi was not started through `yolo host` — it states that this `yolo host` launch did not expose yolo's shared OpenAI login, names launching with a profile that selects `openai-codex` (e.g. `yolo host -p codex -- pi`), and retains the client's own detail in parentheses; if `YOLO_USE_PROFILES` is unset, `brokerFailure` keeps today's direct-launch message.
  - **c4:** Caller-driven tests pin both halves of the witness and both disclosures: `internal/entrypoint/pi_openai_auth_extension_test.go` (own-login `session_start` notice positive, once-only, `PI_CODING_AGENT_DIR`, UI vs non-UI, and all negative cases), `internal/entrypoint/pi_openai_auth_hostlaunch_test.go` (`YOLO_USE_PROFILES` host-without-socket case + spelling pin against `WireTables()`), and `internal/cli/hostopenaiauth_test.go` (`composeHostVars` for `pi` on `-p zai` sets `YOLO_USE_PROFILES` and withholds `YOLO_OPENAI_AUTH_HOST_SOCKET`).
  - **c5:** `go test -short -timeout 120s ./internal/entrypoint -run 'TestPiOpenAIAuth'` and `go test -short -timeout 120s ./internal/cli -run 'TestHost.*OpenAI|TestHostExecUsesManagedOpenAIAuthLaunch'` pass.

- **Settled, do not re-open:** [`pi-host-openai-auth.md`](pi-host-openai-auth.md#5-build-order-and-the-tests-that-pin-each-step)
  §5 step 4 and [`OQ-3`](pi-host-openai-auth.md#decision-ledger) Option A. Reuse
  `YOLO_USE_PROFILES` (already emitted unconditionally by `internal/cli/host.go:3433–3438`) rather
  than adding a new `YOLO_*` environment variable.
- **Tests first:** Add the own-login `session_start` test in
  `internal/entrypoint/pi_openai_auth_extension_test.go` and the host-without-socket test in
  `internal/entrypoint/pi_openai_auth_hostlaunch_test.go`; confirm both fail before editing
  `yolo-openai-auth.js`.
- **Change:** In `packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js`:
  1. Extract `piAgentDir(env = process.env)` from `codexListFile(env)` and add a read-only
     `storedOwnCodexLoginPath(env = process.env)` helper that inspects
     `join(piAgentDir(env), "auth.json")` for an `openai-codex` OAuth entry where
     `!isBrokerRefreshCredential(entry)`.
  2. When `process.env[HOST_SOCKET_ENV]` is set and `storedOwnCodexLoginPath()` returns a path,
     emit the one-time notice in `session_start` (`ctx?.hasUI ? ctx.ui.notify(msg, "info") : console.warn(msg)`),
     independent of whether `warnings` is empty (and firing at most once per extension load).
  3. Add `HOST_LAUNCH_WITNESS_ENV = "YOLO_USE_PROFILES"` and branch in `brokerFailure(detail)` when
     `!process.env[BROKER_ENDPOINT_ENV] && !process.env[HOST_SOCKET_ENV] && !inJail()` on
     `Boolean(process.env[HOST_LAUNCH_WITNESS_ENV])`.
  Update `TestPiOpenAIAuthExtensionSpellsTheClientsRouteVariables` in
  `internal/entrypoint/pi_openai_auth_hostlaunch_test.go` to pin `YOLO_USE_PROFILES` against
  `WireTables()`, and add the `composeHostVars` witness test in
  `internal/cli/hostopenaiauth_test.go`.
- **Gates:** red above, then `go test -short -timeout 120s ./internal/entrypoint -run 'TestPiOpenAIAuth'`
  and `go test -short -timeout 120s ./internal/cli -run 'TestHost.*OpenAI|TestHostExecUsesManagedOpenAIAuthLaunch'`,
  `just format`.
- **Fence:** `packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js`,
  `internal/entrypoint/pi_openai_auth_extension_test.go`,
  `internal/entrypoint/pi_openai_auth_hostlaunch_test.go`, and
  `internal/cli/hostopenaiauth_test.go` only; no Go production changes unless a test proves
  `YOLO_USE_PROFILES` is absent on a `yolo host -- pi` path; no new `YOLO_*` env vars.

### Task s3: Verify `docs/design/pi-host-openai-auth.md` against HEAD and advance stage to `BUILT`

- **After:** s2
- **Seat:** docs
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 120s ./internal/entrypoint -run 'TestPiOpenAIAuth' && go test -short -timeout 120s ./internal/cli -run 'TestHost.*OpenAI|TestHostExecUsesManagedOpenAIAuthLaunch'`
- **Criteria:**
  - **c1:** Every claim, symbol (`BROKER_REFRESH_MARKER`, `isBrokerRefreshCredential`, `builtinCodexOAuthRefresh`, `delegateBuiltinRefresh`, `nativeCodexProvider`, `piTakesNativeProviders`, `brokerFailure`, `YOLO_USE_PROFILES`), file path, and test name in `docs/design/pi-host-openai-auth.md` is verified against HEAD.
  - **c2:** `docs/design/pi-host-openai-auth.md` frontmatter is updated to `stage: BUILT`, with `next`, `**Status:**`, `§5`, and the `## Decision Ledger` `Built` column for `OQ-3` accurately reflecting the landed commits (`8040bc30c` and Task `s2`) and noting honestly that offline Node-harness and pi-runtime tests verify the implementation while a live interactive host-pi session check remains a manual host verification.
