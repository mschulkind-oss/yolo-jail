---
title: "Credential reload in long-lived `--access-only` Claude and Copilot auth brokers"
date: 2026-12-23
status: draft
stage: DESIGN
next: "Owner ruling on OQ-ACR1"
tags: [auth, oauth, claude, copilot, credentials, design]
summary: "Audits live credential reload in `claude-oauth-broker --access-only` and `copilot-auth-broker --access-only` against the request's in-memory-staleness premise, identifies three real staleness boundaries in the tree, and asks the owner which behavior to build."
design-audit:
  content-sha256: "780c202a4c2c0cd055dce6b68cbadc9aa023f482a41499e1b75ea7e7cc64037b"
  open-oqs:
    - OQ-ACR1
---

# Credential reload in long-lived `--access-only` Claude and Copilot auth brokers

**Status:** 2026-12-23. Draft design prompted by a filed request asking to reload host credentials in `claude-oauth-broker --access-only` (and check `internal/copilotauth/`). Verified against `648a4ff13`; no production or test change landed yet.

> **In short.** Neither `claude-oauth-broker --access-only` nor `copilot-auth-broker --access-only` caches credentials in memory — both re-read their on-disk stores under `refresh.lock` on every request — so the request's stated mechanism does not exist in the tree. Three real staleness boundaries do exist (native host credential isolation, opt-in credential-view enrollment under `--no-background-refresh`, and the wire bridge's short-lived Copilot token cache), and choosing among them or closing with reload-pinning tests requires an owner call.

**Why it matters.** Shipping a speculative fix without knowing which real-world sign-in path stayed stale risks either silently breaking canonical-store isolation rulings ([CL-D2](claude-login-without-interception.md#CL-D2), [CL-D27](claude-login-without-interception.md#CL-D27), [ULS-D1](../reference/agent-credentials.md#ULS-D1), [CWB-D6](../reference/agent-credentials.md#CWB-D6)) or weakening `syncLocked`'s timestamp guard against stale legacy writes ([CL-D9](claude-login-without-interception.md#CL-D9)).

**Needs your ruling:** [OQ-ACR1](#OQ-ACR1).

**Reads with:** [`claude-login-without-interception.md`](claude-login-without-interception.md) ([CL-D2](claude-login-without-interception.md#CL-D2), [CL-D9](claude-login-without-interception.md#CL-D9), [CL-D27](claude-login-without-interception.md#CL-D27)), [`agent-credentials.md`](../reference/agent-credentials.md) ([ULS-D1](../reference/agent-credentials.md#ULS-D1), [CWB-D6](../reference/agent-credentials.md#CWB-D6)), [`claude-oauth-interposition.md`](../reference/claude-oauth-interposition.md) ([OQ-CI1](../reference/claude-oauth-interposition.md#OQ-CI1)), and [`openai-daemon-access.md`](../reference/openai-daemon-access.md) (the host-daemon `--access-only` capability pattern).

---

## 1. What the request claims vs. what the tree does

The filed request reports that when a user signs in to a different Claude account on the host while a jail is running, a long-lived `claude-oauth-broker --access-only` daemon keeps serving the stale account's credentials from memory until restart, and asks to fix `internal/oauthbroker/access.go` (and check `internal/copilotauth/`) and add a regression test.

Inspection of the tree at `648a4ff13` contradicts the stated in-memory-cache premise:

1. **`internal/oauthbroker/access.go` is a stateless client, not the daemon.** It holds `AccessSocketEnv` (`YOLO_CLAUDE_ACCESS_SOCKET`), `PingUnix`, `RequestAccessTokenUnix`, and `RunToken` (`yolo claude-auth token`). It opens a fresh Unix connection per call and reads no credential files.
2. **`claude-oauth-broker --access-only` reads disk on every request.** `oauthbroker.Main` (`internal/oauthbroker/oauthbrokercmd.go`) configures the split store via `ConfigureStore` (`internal/oauthbroker/store.go`) and serves `BuildAccessHandler` (`internal/oauthbroker/handler.go`). Every `token` request calls `DoAccessToken` → `doRefreshLockedOAuth` (`internal/oauthbroker/refresh.go`) under `refresh.lock`, which runs `store.syncLocked()` and then `cachedForRefresh` → `cachedAbove` → `oauthFromCreds` → `readCreds` (`internal/oauthbroker/oauthbroker.go`). "Cached" means a sufficiently fresh token read from disk on that call, not an in-process memory cache.
3. **Jails do not run `--access-only`.** Per-jail launches run `yolo internal daemon claude-oauth-broker --socket {socket}` (`packs/claude-auth/loopholes/claude-oauth-broker/loophole.toml`). Only `startHostClaudeAccessBroker` (`internal/cli/hostclaudeview.go`) spawns `--access-only` (with `--end-with-pid` and `--no-background-refresh`) for `yolo host` launches granted `anthropic` credentials.
4. **`internal/copilotauth/` also reads disk on every request.** `StartAccess` (`internal/copilotauth/privatedaemon.go`) spawns `copilot-auth-broker --access-only`, served by `NewAccessHandler` → `NewHandler` (`internal/copilotauth/handler.go`). `Broker.Token` and `Broker.Current` (`internal/copilotauth/store.go`) open and decode `credentials.json` via `loadState` on every call (both on the fast path and again under `refresh.lock`). `yolo copilot-auth login` and `yolo copilot-auth import` atomically replace `credentials.json` via `Broker.Replace` (`internal/copilotauth/operator.go`).

## 2. Three real staleness boundaries in the current tree

While neither `--access-only` broker caches credentials in memory, a user who switches accounts on the host can still observe the prior account through three distinct mechanisms:

| Boundary | Where it lives | What happens today | Standing ruling or constraint |
| :--- | :--- | :--- | :--- |
| **Native host sign-in outside yolo's stores** | `internal/oauthbroker/store.go`, `internal/claudeview/claudeview.go`, `internal/copilotauth/import.go` | Native host `claude /login` (`~/.claude/.credentials.json` or macOS Keychain) and host editor Copilot logins (`~/.config/github-copilot/apps.json`) are never read into `<BrokerDir>/claude-credentials.json` or `<copilot-auth-broker>/credentials.json`. (`RelaySourcePath` only relays access-token-only views without a `refreshToken` when canonical is empty.) | [CL-D2](claude-login-without-interception.md#CL-D2), [CL-D27](claude-login-without-interception.md#CL-D27), [OQ-CI1](../reference/claude-oauth-interposition.md#OQ-CI1), [ULS-D1](../reference/agent-credentials.md#ULS-D1), and [CWB-D6](../reference/agent-credentials.md#CWB-D6) explicitly separate yolo's canonical stores from native host stores and forbid silent import. |
| **Opt-in credential-view `/login` with `--no-background-refresh`** | `internal/oauthbroker/refresh.go` (`doRefreshLockedOAuth`, `BackgroundRefreshTick`), `internal/oauthbroker/views.go` (`maintainViewsLocked`), `internal/cli/hostclaudeview.go` (`hostClaudeAccessBrokerArgv`) | Under `YOLO_CLAUDE_CREDENTIAL_VIEW=1`, `/login` writes a full login to a registered workspace or managed host view. Only `BackgroundRefreshTick` runs `maintainViewsLocked` to redeem and enroll that login into canonical. `DoAccessToken` runs `syncLocked` (legacy shared file only), and `--access-only` runs with `--no-background-refresh`, so a view login whose own broker exited before its 60-second tick is not enrolled on demand. | `YOLO_CLAUDE_CREDENTIAL_VIEW=1` is still opt-in ([CL-D10](claude-login-without-interception.md#11-decision-ledger)); enrolling synchronously inside `DoAccessToken` would add an upstream redemption HTTP round-trip to token requests when an unenrolled view is present. |
| **Wire-bridge short-lived Copilot token cache** | `internal/wirebridged/copilotroute.go` (`copilotTokenCache`) | Outside `internal/copilotauth/`, the wire bridge caches the minted short-lived Copilot API token in memory until within 5 minutes of expiry (`copilotRefreshMargin`) or an upstream HTTP `401`. Running `yolo copilot-auth login` while a jail's wire bridge is running does not switch accounts immediately until the cached token expires or receives `401`. | Intentional singleflight cache to avoid hitting the broker on every model call; invalidating it immediately would require either comparing `credentials.json` generation or asking the broker for `/v1/status` on requests. |

Note also that `store.syncLocked` (`internal/oauthbroker/store.go`) intentionally requires `lfi.ModTime().After(cfi.ModTime())` before adopting a differing legacy shared file into canonical ([CL-D9](claude-login-without-interception.md#CL-D9)). Removing that timestamp guard would let a stale legacy file overwrite a newer canonical refresh whenever `writeLegacy` failed or lagged.

## 3. Open questions

1. 💬 **OQ-ACR1: Since neither `--access-only` broker caches credentials in memory, what change should close the host credential-reload request?**

   A user switches Claude or Copilot accounts on the host while a jail or `yolo host` capability daemon is running. Today both brokers already re-read their canonical stores from disk on every request, so no in-memory cache exists to remove.

   - **Option A — Pin existing disk reload with tests only:** Keep current store boundaries and wire-bridge caching unchanged; add live-reload regression tests for `internal/oauthbroker/` (`BuildAccessHandler` in single-file, split legacy-adoption, and split canonical-replacement modes) and `internal/copilotauth/` (`NewAccessHandler` after `Broker.Replace`).
   - **Option B — Also enroll opt-in credential views on demand in `DoAccessToken`:** Keep native host stores separate, and have `DoAccessToken` run `maintainViewsLocked` before serving so a view-mode `/login` whose broker exited early is adopted immediately.
   - **Option C — Also invalidate `wirebridged`'s Copilot token cache on canonical generation change:** Keep broker reload as-is, and make `internal/wirebridged/copilotroute.go` notice `credentials.json` generation changes after `yolo copilot-auth login` without waiting for token expiry or `401`.
   - **Option D — Amend store isolation to import native host sign-ins:** Reverse [CL-D2](claude-login-without-interception.md#CL-D2), [CL-D27](claude-login-without-interception.md#CL-D27), [ULS-D1](../reference/agent-credentials.md#ULS-D1), and/or [CWB-D6](../reference/agent-credentials.md#CWB-D6) (supplying the exact host sign-in path and reproduction).

   <!-- vantage: question id=OQ-ACR1 leaning="Option A — pin existing per-request disk reload in both brokers with regression tests and preserve standing store-isolation rulings." -->

   _Leaning:_ Option A — pin existing per-request disk reload in both brokers with regression tests and preserve standing store-isolation rulings.

   **Answer:**
   > _(empty — fill in when decided)_
