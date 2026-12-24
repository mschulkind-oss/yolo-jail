---
title: "Serve live canonical MCP auth tokens back to host agents without breaking cross-jail sharing"
date: 2026-12-24
status: draft
stage: DESIGN
next: "Rule OQ-HMA1 — standalone host header refresh, bare-agent usability on expired records, and wake-from-sleep durability wait on it"
depends-on:
  - mcp-auth-sharing.md
tags: [design, mcp, oauth, credentials, yolo-host, broker, packs]
summary: "Reconciles YOLO-JAIL-159 against HEAD's landed managed MCP sign-in stack and closes the host-side gaps that leave `yolo host -- claude` and `yolo host -- pi` showing `sign_in = \"once\"` servers as signed out after short-lived access tokens expire: missing session refresh for non-source and uncapturable-store host consumers, startup refresh races before `hostApplyGate`, darwin host header-route gating, and stale `yolo host apply` skip prose — while keeping standalone bare-agent refresh and `addManagedRecordUsability` gated on `OQ-HMA1`."
vantage:
  status-chip: true
---

# Serve live canonical MCP auth tokens back to host agents without breaking cross-jail sharing

**Status:** 2026-12-24. Base managed sign-in stack landed (`docs/reference/managed-mcp-sign-in.md`); host delivery gaps unbuilt. Evidence verified at `b6884d01cd`.

> **In short.** Host agents already have Lua header renderers and a direct canonical-store reader, yet `yolo host -- claude` and `yolo host -- pi` still show `sign_in = "once"` servers as signed out once the original access token expires because `yolo host` starts no refresher for header-only or uncapturable-store consumers, races startup before its first refresh, and disables host header routes on macOS.

**Why it matters.** Adopting a refresh token into the canonical store strips it from Claude's native store so jails and host sessions never race on one rotating grant (`MA-D10`); when the host side then fails to keep and serve fresh canonical tokens back, the user loses working host MCP access every time the short-lived access token expires.

**The shape.** Keep the single canonical store and per-record refresh lock (`MA-D10`); immediately fix macOS host header routing (`HMA-D1`), truthful `yolo host apply` reporting (`HMA-D4`), resident `Sources: []` host `OnceSession` refresh for non-source consumers and uncapturable-store source launches (`HMA-D2`), and an early `Sources: []` pre-launch refresh pass before `hostApplyGate` with an 8-second launch wait and a 30-second cancellation-independent durable commit (`HMA-D3`); and hold standalone host `yolo mcp-auth header` refresh plus expired-record usability for bare launches on [`OQ-HMA1`](#OQ-HMA1).

**Cost.** `yolo host -- pi` (and any other host header-consumer agent, or credential-view / locked-Keychain `yolo host -- claude`, with configured `sign_in = "once"` servers) stays resident instead of `exec`'ing so its session poll owns durable refresh, and launching with an expired live record incurs up to an 8-second pre-launch wait (failing open while the refresh finishes under its 30-second durable-commit bound).

**Start at [§2](#2-five-concrete-gaps-leaving-host-agents-signed-out)** — the exact causal chain verified on HEAD.

**Needs your ruling:** [OQ-HMA1](#OQ-HMA1).

**Reads with:** [`mcp-auth-sharing.md`](mcp-auth-sharing.md) (broker design and `MA-D10`–`MA-D28`), [`mcp-auth-sharing-plan.md`](mcp-auth-sharing-plan.md) (Phase D slice 1, `ID-21`, `ID-23`, and remaining Tasks `m1`–`m7`), [`../reference/managed-mcp-sign-in.md`](../reference/managed-mcp-sign-in.md) (graduated managed sign-in reference, `MS-D3`, `MS-D10`, and `MS-D12`), [`claude-keychain-at-host.md`](claude-keychain-at-host.md) (`KH-D1` macOS Keychain adapter), and [`item-idea-2dba2a39fa.txt`](../intake/item-idea-2dba2a39fa.txt) (the saved `YOLO-JAIL-159` intake words).

---

## 1. What is already built on HEAD — and deliberately kept

Before changing host delivery, [`item-idea-2dba2a39fa.txt`](../intake/item-idea-2dba2a39fa.txt) (`YOLO-JAIL-159`) must be reconciled against what already landed in Phase D slice 1 and the graduated [`managed-mcp-sign-in.md`](../reference/managed-mcp-sign-in.md) reference:

- **Agent header renderers already exist for both Claude and Pi:**
  - [`packs/claude/derive.lua`](../../packs/claude/derive.lua#L763-L785) renders `headersHelper = "yolo mcp-auth header <name> --format json"`, removes static `Authorization` headers, and omits native `oauth` whenever `ctx.mcp_one_sign_in[name].header_json_command` is present.
  - [`packs/pi/derive.lua`](../../packs/pi/derive.lua#L2005-L2012) renders `headers.Authorization = "!yolo mcp-auth header <name>"` and omits native `oauth` whenever `ctx.mcp_one_sign_in[name]` is present.
- **Host rendering already wires managed sign-in facts and can auto-re-render on launch:** [`composeHostInputs`](../../internal/cli/hostinputs.go#L232-L235) and [`applyHostSurveyed`](../../internal/cli/apply.go#L1027) call `refreshHostMCPSignIn` → `run.HostManagedMCPSignIn`, and [`hostApplyGate`](../../internal/cli/hostapplygate.go) auto-re-renders stale host configs before `yolo host -- <agent>` launches **when `host_apply_on_launch` is enabled** (opt-in, defaulting to the value of `host_wrappers` in [`internal/config/hostapplyonlaunch.go`](../../internal/config/hostapplyonlaunch.go#L58)).
- **Host `yolo mcp-auth header` already reads the canonical store directly:** [`mcpAuthMain`](../../internal/cli/mcpauth.go#L119-L155) only requires `YOLO_SERVICE_MCP_AUTH_BROKER_ENDPOINT` inside a jail (`config.InJail()`); on the host it calls `mcpAuthHostHeader` → `run.HostHeader` → `mcpauthdaemon.HostHeader`, reading `<stateDir>/once/records.json` directly under `records.lock`.
- **Single-refresher canonical lock discipline (`MA-D10`) is already cross-process safe:** [`CanonicalStore.LockRefresh`](../../internal/mcpauth/store.go#L98-L124) serializes adoption and token refresh per record across concurrent jail daemons and `yolo host` sessions via `records.<identity>.refresh.lock` and rereads canonical state under the lock so two refreshers never redeem the same rotating refresh token twice.
- **Cancellation-independent durable commit is already the daemon's invariant:** [`internal/mcpauthdaemon/once.go`](../../internal/mcpauthdaemon/once.go#L140-L150) (`runOnce`) runs every refresh pass under its own `context.WithTimeout(context.Background(), 30*time.Second)` so a refresh that began always commits within 30 seconds even if a caller stops waiting (`managed-mcp-sign-in.md` `MS-D10`).
- **`yolo host -- claude` already runs a resident `OnceSession` on Linux and macOS (when unlocked):** [`hostOnceSignIn`](../../internal/cli/hostmcponce.go#L45-L100) and [`HostOnceSession`](../../internal/cli/run/mcpauthboundary.go#L349-L400) run `ServeOnce` (30-second poll) and a final `BoundaryPass` on exit against `~/.claude/.credentials.json` (Linux) or Claude's login Keychain item (macOS, `KH-D1`).

**Deliberately not done:** This design does not re-introduce a second refresh authority inside any agent's native store (agents never keep adopted refresh tokens, preserving `MA-D10`), does not add a separate host login ceremony (`yolo mcp-auth login` stays withdrawn per `MS-R2`), does not duplicate Phase B/D Codex native-origin or adapter tasks (`m1`–`m7` in [`mcp-auth-sharing-plan.md`](mcp-auth-sharing-plan.md)), and does not change `addManagedRecordUsability` to treat expired live records as usable during standalone `yolo host apply` before [`OQ-HMA1`](#OQ-HMA1) settles bare-agent refresh behavior (so bare `claude` is not stranded on a failing `headersHelper`).

---

## 2. Five concrete gaps leaving host agents signed out

Even with the pieces in [§1](#1-what-is-already-built-on-head--and-deliberately-kept) landed, five verified gaps in HEAD cause `yolo host -- claude` and `yolo host -- pi` to show an adopted `sign_in = "once"` server as signed out once the original short-lived access token expires:

1. **No session refresher for non-source host header consumers or uncapturable-store launches:** [`hostOnceSignIn`](../../internal/cli/hostmcponce.go#L49-L89) returns `nil` whenever `pack.Decl.MCPAuth == nil` (affecting `yolo host -- pi`, whose pack declares `mcp_header_form = "bare"` and no `[[mcp_auth]]`, per [`ID-21`](mcp-auth-sharing-plan.md#id-21)), and also returns `nil` when `CLAUDE_SECURESTORAGE_CONFIG_DIR` is set (credential view), when macOS Keychain is locked/unavailable (`HostKeychainUnavailableError`), or for non-Claude source packs on macOS. Because [`mcpauthdaemon.HostHeader`](../../internal/mcpauthdaemon/header.go#L166-L179) refuses expired tokens (`MS-D10`), any launch with no resident `OnceSession` never refreshes the canonical store.
2. **Asynchronous `OnceSession.Start()` races agent startup and runs after `hostApplyGate`:** [`host.go`](../../internal/cli/host.go#L1005) runs `hostApplyGate` before `composeHostLaunchWith` (line 1030), `hostClaudeView` (line 1196), `prepareHostCredViews` (line 1201), `hostOnceSignIn` (line 1207), and `hostOnceStart` (lines 1372–1391). When the canonical access token is expired at launch time:
   - `hostApplyGate` calls [`addManagedRecordUsability`](../../internal/cli/run/managedmcpsignin.go#L268), sees `record.ExpiresAtMS <= now`, marks `UsableRecord = false`, and re-renders `~/.claude.json` as a plain entry without `headersHelper` — pointing Claude at a native store whose refresh token yolo already stripped on adoption.
   - Even when `hostApplyGate` is off, `OnceSession.Start()` spawns `ServeOnce` asynchronously right before `RunAgent`, so the agent starts and invokes `yolo mcp-auth header` before the first refresh commits.
3. **macOS host renders unconditionally disable the header route:** [`mcpHeaderRoute`](../../internal/entrypoint/packsurfaces.go#L633-L637) returns `runtime.GOOS == "linux"` for `e.hostTarget` (recording [`ID-23`](mcp-auth-sharing-plan.md#id-23)), even though `HostHeaderShare` and `HostHeader` already read the plain canonical file `<stateDir>/once/records.json` on macOS (`KH-D1`). Neither `yolo host -- claude` nor `yolo host -- pi` on macOS ever receives a header route.
4. **Stale `yolo host apply` skip prose claims `mcp-auth` is unimplemented:** [`render.HostFields()`](../../internal/render/fieldset.go#L103) carries the outdated skip reason `"mcp-auth is declaration metadata for a broker consumer that is not implemented; no host command reads or delivers its store adapter"` (echoed by [`KindMCPAuth.Claims`](../../internal/packdecl/kinds.go#L670)), so `yolo host apply` tells operators that `mcp-auth` is skipped and unimplemented.
5. **Standalone host `yolo mcp-auth header` calls (bare `claude`/`pi` and laptop wake-from-sleep) have no on-demand refresher:** [`MS-D10`](../reference/managed-mcp-sign-in.md#MS-D10) keeps host `yolo mcp-auth header` strictly read-only, which leaves bare launches outside `yolo host --` (and the 0–29 s window right after laptop wake-from-sleep) dependent on [`OQ-HMA1`](#OQ-HMA1).

---

## 3. Architecture: pure planning, effectful shell, and one-writer boundaries

Every change preserves cross-jail sharing, single-refresher discipline (`MA-D10`), cancellation-independent durable commits (`runOnce`), and a strict split between pure classification and effectful refresh/rendering.

### 3.1 Pure decisions

- **Host header-route reachability (`mcpHeaderRoute`, [`HMA-D1`](#HMA-D1)):** For `e.hostTarget == true`, the host canonical-store reader (`yolo mcp-auth header` → `HostHeader`) is reachable on every supported host OS (`linux` and `darwin`), returning `true`. In-jail behavior (`e.Getenv(mcpAuthBrokerEndpointEnv) != ""`) is unchanged. This supersedes the Mac-host exclusion recorded in [`ID-23`](mcp-auth-sharing-plan.md#id-23).
- **Host `OnceSession` eligibility and `Sources: []` fallback (`hostOnceSignIn` / `HostOnceSession`, [`HMA-D2`](#HMA-D2)):** Given the launched agent pack `agent`, selected packs `packs`, and user-scope config `cfg`:
  - Resolve `(form, _) := packload.MCPConsumerFor(packs, agent.Name)` and check `agent.Decl.MCPAuth != nil`.
  - If `cfg` has no user-level `sign_in = "once"` servers, return `nil`.
  - If `agent.Decl.MCPAuth != nil` (source agent, e.g. `claude`):
    - When native source capture is available (normal Linux `~/.claude`, or unlocked macOS Claude Keychain): populate `share.Sources` for `agent` only and `share.Once` for all user-level `once` servers — unchanged from today.
    - When native source capture is **not** available for this launch (`CLAUDE_SECURESTORAGE_CONFIG_DIR` credential view, `HostKeychainUnavailableError` locked/unavailable macOS Keychain, or non-Claude source pack on macOS) **and** `form != ""`: fall back to a **header-only `OnceSession` with `share.Sources = []`** and `share.Once` populated, instead of returning `nil`. Print a truthful launch notice stating that native-store capture is off for this launch (new sign-ins are not adopted from that store, preserving `MS-D12` and `ID-16`), while the resident session still refreshes existing shared canonical records for the header route.
  - If `agent.Decl.MCPAuth == nil` and `form != ""` (non-source header consumer, e.g. `pi`): populate `share.Sources = []` (never opening, locking, or writing Claude's native store) and `share.Once` for all user-level `once` servers. This amends [`ID-21`](mcp-auth-sharing-plan.md#id-21) so non-source host header consumers keep a resident canonical-only session while strictly preserving `ID-21`'s store-isolation invariant.
  - Otherwise (an agent with neither `[[mcp_auth]]` nor `mcp_header_form`): return `nil`.
- **Early canonical-only pre-launch refresh necessity and inputs ([`HMA-D3`](#HMA-D3)):**
  - **Inputs (all available before `hostApplyGate` at [`host.go:1005`](../../internal/cli/host.go#L1005)):** user-scope config (`config.UserScopeConfigOrEmpty()`), user-scope selected packs (`selectConfiguredHostPacks().packs`), `paths.Home()`, `loopholes.StateDirFor(selectedMCPHostService)`, and the launched command's pack (`hostInstallingPack(packs, filepath.Base(cmd[0]))`).
  - **Always `Sources: []`:** The early pass builds a canonical-only `mcpauth.Share` with `Sources: []` (using the same user-scope `once` composition as `run.HostHeaderShare`) whenever the launched pack is a host MCP consumer (`pack.Decl.MCPAuth != nil` or `mcp_header_form != ""`) and `len(once) > 0`. Because `Sources` is always empty, the early pass **never** reads, locks, or writes `~/.claude/.credentials.json`, any credential-view directory (`CLAUDE_SECURESTORAGE_CONFIG_DIR`), or the macOS Keychain — eliminating any ordering dependency on `composeHostLaunchWith`, `hostClaudeView`, or `prepareHostCredViews`.
  - **Pure necessity check:** Inspect `<stateDir>/once/records.json` via `ReadStatus`. Start the pass if and only if at least one server in `share.Once` has `State == "live"`, `RefreshToken != ""`, and `ExpiresAtMS <= now`. If all live records are already unexpired (warm fast path) or no live record exists yet (first sign-in), skip the pass with zero network I/O.
  - **Bounded wait, unbounded-by-wait durable commit:** Start the pass in a goroutine inside `yolo host` under its own **30-second cancellation-independent context (`context.WithTimeout(context.Background(), 30*time.Second)`)**, matching `runOnce`'s durable-commit bound in [`internal/mcpauthdaemon/once.go`](../../internal/mcpauthdaemon/once.go#L140-L150). The launch waits on the goroutine's `done` channel for at most **8 seconds** (`oncePreLaunchWait = 8 * time.Second`). When the pass finishes within 8 seconds, `hostApplyGate` immediately observes the committed fresh token (so `addManagedRecordUsability` sees `ExpiresAtMS > now` and keeps `headersHelper`) or a newly `dead` record. Once `onceSession` later starts for a capturable source launch, `ServeOnce`'s own first pass has `Sources: [agent]` and writes the already-fresh canonical token back to the native store without a duplicate provider request.
- **Canonical record usability (`addManagedRecordUsability`):** Deliberately **unchanged** (`State == "live" && AccessToken != "" && ExpiresAtMS > now`) in the unblocked build items. Because the early pre-launch pass (`HMA-D3`) commits a fresh unexpired token before `hostApplyGate` runs, online `yolo host -- claude` launches keep `headersHelper` without altering standalone `yolo host apply` behavior for bare `claude` launches before [`OQ-HMA1`](#OQ-HMA1) is ruled.
- **Host `KindMCPAuth` classification (`HostFields`, [`HMA-D4`](#HMA-D4)):** Report `KindMCPAuth` in `render.HostFields()` (`refusalReasons`) and `packdecl.KindMCPAuth.Claims` truthfully as a launch-time host surface delivered by `yolo host -- <agent>` (never written as a static file by `yolo host apply`), removing the false "not implemented" wording.

### 3.2 Effectful shell and one-writer boundaries

| State | Single writer | Locking and invariant |
| :--- | :--- | :--- |
| `<stateDir>/once/records.json` | `mcpauth.OnceBroker` (invoked by jail `mcp-auth-broker`, `BoundaryPass`, early pre-launch goroutine, or `OnceSession` / `ServeOnce`) | Serialized by `records.lock` (`flock`, `0600`) for commits and `records.<identity>.refresh.lock` for adoption/refresh. Cross-jail and host sessions share this one store without race conditions (`MA-D10`). |
| Claude native store (`~/.claude/.credentials.json` or macOS Keychain) | Only a `OnceSession` / broker whose `share.Sources` names Claude (`pack == agent` at host with capturable store, or bridged jail store) | Under Claude's `.storage-write.lock` (`proper-lockfile`). The early pre-launch pass, `yolo host -- pi`, credential-view launches, and locked-Keychain launches all have `Sources: []` and **never** open or write Claude's store (`ID-21`, `MS-D12`). |
| Rendered host agent configs (`~/.claude.json`, `~/.pi/agent/mcp.json`) | `yolo host apply --assert` and `hostApplyGate` (`RenderHostPack`, when `host_apply_on_launch` is enabled) | Pure render from frozen `HostManagedMCPSignIn` facts; never embeds tokens, only `yolo mcp-auth header <server>` commands (`MS-D4`). |

---

## 4. Failure paths, concurrency, bounds, and forbidden behavior

- **Slow provider exceeding the 8-second launch wait ([`HMA-D3`](#HMA-D3)):** The 8-second timer (`oncePreLaunchWait`) bounds **only how long `yolo host` waits before continuing** — it **never** cancels the refresh pass's 30-second `context.Background()` context. If a slow provider replies at second 9 after rotating a refresh token, the in-flight goroutine finishes reading the response and commits the new refresh token durably to `<stateDir>/once/records.json` under `records.<identity>.refresh.lock`, preventing rotated-grant loss across all jails. Ownership of the in-flight goroutine stays with the `yolo host` process via its `done` channel:
  - `yolo host` prints one token-free stderr line naming the affected server(s) and `yolo mcp-auth status`, proceeds to `hostApplyGate` and `RunAgent`, and **stays resident** (never `syscall.Exec`s) whenever `onceSession != nil` **or** the pre-launch goroutine is still in flight.
  - Before `yolo host` returns (both after the agent exits and on any early launch refusal after the goroutine started), it waits on `<-preLaunchDone` (bounded by the goroutine's 30-second context) so a started refresh is never abandoned mid-commit by process exit or `exec`.
- **Transient offline / network error ([`HMA-D3`](#HMA-D3)):** If the provider is unreachable or returns a transient error within 8 seconds, `yolo host` fails open into launching the agent (never blocking offline local work), prints one token-free stderr line naming the affected server(s) and `yolo mcp-auth status`, and lets `ServeOnce` retry on its existing backoff schedule (30 s, 1 min, 2 min, 5 min).
- **Definitive provider refusal (`state == "dead"`), with `host_apply_on_launch` enabled vs. disabled:** When `OnceBroker` receives a definitive OAuth refusal during the early pre-launch pass, it transitions the canonical record to `dead` (writing the `refused-by-server` outcome note):
  - **When `host_apply_on_launch` is enabled** (opt-in, defaulting to `host_wrappers`, [`internal/config/hostapplyonlaunch.go`](../../internal/config/hostapplyonlaunch.go#L58)): `hostApplyGate` runs immediately after the pre-launch pass, observes `UsableRecord = false`, and re-renders `~/.claude.json` with its plain native sign-in point so Claude can sign in again (`MS-D3`).
  - **When `host_apply_on_launch` is disabled:** `hostApplyGate` does not rewrite `~/.claude.json`, leaving Claude on its previously rendered `headersHelper` (which will refuse the `dead` record). `yolo host` therefore prints a token-free stderr notice naming the dead server(s) and directing the user to run `yolo host apply --assert` (or enable `yolo config set host_apply_on_launch true --user`) to restore the plain native sign-in point before signing in again.
- **Concurrent jail broker, early pre-launch pass, and `ServeOnce`:** `CanonicalStore.LockRefresh` (`records.<identity>.refresh.lock`) serializes all three. If a jail broker or the in-flight pre-launch goroutine is already refreshing `(server, identity)`, the second acquires the lock, rereads `records.json`, sees the freshly committed unexpired token, and returns without a duplicate provider call.
- **Degenerate inputs:**
  - Zero `sign_in = "once"` servers configured: early check and `hostOnceSignIn` both return immediately; `yolo host -- pi` keeps its fast `exec` path with zero overhead.
  - Missing `<stateDir>/once/records.json` (first launch before any sign-in): early check sees no live expired record, performs zero network I/O, and launches immediately; `OnceSession` still starts for source agents to adopt the upcoming sign-in and for header consumers if any `once` server is configured.
  - Credential-view / alternate storage (`CLAUDE_SECURESTORAGE_CONFIG_DIR` set) and locked macOS Keychain (`HostKeychainUnavailableError`): native source capture stays disabled (`Capturable = false`, `Sources = []`), preserving `MS-D12`, while both the early pre-launch pass and the fallback `Sources: []` `OnceSession` refresh existing live canonical records so `headersHelper` keeps working.
  - Bare `claude` or bare `pi` launched directly on the host outside `yolo host --`: unchanged until [`OQ-HMA1`](#OQ-HMA1) is ruled (`addManagedRecordUsability` keeps its `ExpiresAtMS > now` check so `yolo host apply` does not strip bare `claude`'s fallback to a plain entry).
- **Existing state on upgrade:** No schema change to `records.json` or `packs/*/pack.toml`. Existing adopted `records.json` entries (including live records whose access tokens are currently expired) immediately work on the next `yolo host -- claude` or `yolo host -- pi` launch.
- **Forbidden behavior:**
  - Never cancel an in-flight OAuth token refresh POST before its 30-second durable-commit bound (`runOnce`, `MS-D10`).
  - Never write a refresh token back into any agent's native store (`MA-D10`).
  - Never let the early pre-launch pass, `yolo host -- pi`, or any `Sources: []` session read, lock, or modify `~/.claude/.credentials.json`, any credential-view directory, or Claude's Keychain item (`ID-21`, `MS-D12`).
  - Never emit an expired access token from `yolo mcp-auth header` (`MS-D10`).
  - Never print tokens, refresh tokens, or token hashes in stderr notices, logs, or audit events.

---

## 5. What done looks like

1. **Host Claude after access-token expiry (Linux and macOS, including credential view and locked Keychain):** After a jail adopts a `sign_in = "once"` server from Claude and the original access token expires with all jails stopped, running `yolo host -- claude` runs the early `Sources: []` pre-launch pass before `hostApplyGate`, commits the fresh canonical token, keeps `headersHelper` rendered in `~/.claude.json`, serves the fresh token through `yolo mcp-auth header <server> --format json`, and keeps it refreshed via `ServeOnce` (`Sources: [claude]` when capturable, `Sources: []` under a credential view or locked Keychain with a truthful notice).
2. **Host Pi after access-token expiry (Linux and macOS):** Under the same expired canonical record with all jails stopped, running `yolo host -- pi` refreshes the canonical record before `pi` starts via the early `Sources: []` pass, renders `Authorization: "!yolo mcp-auth header <server>"` in `~/.pi/agent/mcp.json` on both Linux and macOS, and keeps the token fresh via a `Sources: []` `OnceSession` without touching Claude's native store.
3. **Slow-provider durability and `dead` record recovery:** A provider that takes 9–15 seconds to reply after rotating a refresh token still commits its new refresh token durably in the resident `yolo host` process after the 8-second launch wait expires. A definitively refused (`dead`) record triggers a plain-entry re-render via `hostApplyGate` when `host_apply_on_launch` is enabled, or prints an explicit `yolo host apply --assert` remedy when `host_apply_on_launch` is disabled.
4. **`yolo host apply` truthfulness and bare-launch safety:** `yolo host apply` no longer reports `mcp-auth` as "not implemented", and bare `claude` launches outside `yolo host --` are not regressed before [`OQ-HMA1`](#OQ-HMA1) is ruled.
5. **Cross-jail sharing intact:** A jail launched before, during, or after `yolo host -- claude` / `yolo host -- pi` continues sharing the same canonical record under `records.<identity>.refresh.lock` with zero double-redemptions.

---

## 6. Open questions

1. 💬 **OQ-HMA1: How should expired live canonical tokens behave for standalone host `yolo mcp-auth header` calls (bare `claude`/`pi` outside `yolo host --`, laptop wake-from-sleep, and `yolo host apply` usability)?**

   With [`HMA-D1`](#HMA-D1)–[`HMA-D3`](#HMA-D3), every agent launched through `yolo host -- <agent>` refreshes expired live canonical tokens before `hostApplyGate` and keeps them refreshed every 30 seconds. Three coupled edge cases remain that depend on one policy choice:
   1. **Bare `claude` or bare `pi` outside `yolo host --`:** A developer ran `yolo host apply --assert` (rendering `headersHelper` / `!yolo mcp-auth header`) and later launches bare `claude` or `pi` directly while no jail is running, after the 1-hour access token expired.
   2. **Laptop wake-from-sleep inside `yolo host --`:** A developer closes their laptop lid for two hours with `yolo host -- claude` or `yolo host -- pi` open, wakes the laptop, and immediately sends a prompt during the 0–29 second window before `ServeOnce`'s next tick.
   3. **`addManagedRecordUsability` during standalone `yolo host apply` (or offline `yolo host --`):** Today `addManagedRecordUsability` requires `ExpiresAtMS > now`, so `yolo host apply --assert` run while a live record is expired reverts `~/.claude.json` to a plain entry (preserving bare `claude`'s ability to sign in on its own, at the cost of config churn if the user actually runs `yolo host -- claude`). Treating any live record with `RefreshToken != ""` as `UsableRecord = true` eliminates that churn, **but** removes bare `claude`'s native `oauth` sign-in fallback unless standalone `yolo mcp-auth header` can refresh expired tokens or bare launches are explicitly directed to `yolo host -- claude`.

   Today [`MS-D10`](../reference/managed-mcp-sign-in.md#MS-D10) explicitly forbids host `yolo mcp-auth header` from redeeming an expired token because Claude kills a `headersHelper` subprocess after 10 seconds, which could lose a rotated refresh token mid-commit.

   - **A — Keep `MS-D10` read-only for standalone host CLI, add a per-launch wake socket inside `yolo host -- <agent>`, and keep `addManagedRecordUsability` requiring `ExpiresAtMS > now` (or accept directing bare `claude` to `yolo host -- claude`).** Inside `yolo host -- claude` and `yolo host -- pi`, the resident `OnceSession` exposes a per-launch Unix/loopback wake endpoint (carrying a per-launch caller token) so an expired `yolo mcp-auth header` call after laptop sleep wakes `ServeOnce` immediately and waits up to 5 seconds for its 30-second-bounded durable commit (matching the jail broker). Outside `yolo host --`, `yolo mcp-auth header` refuses expired tokens without spawning background processes, names `yolo host -- <agent>` as the next step, and `addManagedRecordUsability` stays on `ExpiresAtMS > now` so standalone `yolo host apply` does not strand bare `claude` (if you prefer `addManagedRecordUsability` to treat live+refresh-token records as usable under Option A anyway, state that in your answer).
   - **B — Amend `MS-D10` so standalone host `yolo mcp-auth header` spawns a detached one-shot durable refresher, and update `addManagedRecordUsability` to treat live records with `RefreshToken != ""` as usable.** When `HostHeader` sees a live-but-expired record on the host, it spawns a detached `yolo internal daemon mcp-auth-refresh` process (detached from the caller's process group, 30-second commit budget, serialized by `records.<identity>.refresh.lock`) and waits up to 5 seconds for the canonical commit. Both `yolo host -- <agent>` (including instant wake-from-sleep) and bare `claude`/`pi` launched directly on the host work seamlessly after expiry, making `addManagedRecordUsability` safe for live-but-expired records — at the cost of amending `MS-D10` and allowing a `headersHelper` invocation to spawn a detached host child process.

   <!-- vantage: question id=OQ-HMA1 leaning="A (Keep MS-D10 read-only for standalone host CLI; add a per-launch wake socket on yolo host; keep addManagedRecordUsability on ExpiresAtMS > now) — keeps durable OAuth refresh strictly inside long-lived yolo processes without spawning detached background children from a headersHelper call or stranding bare claude." -->

   _Leaning:_ A (Keep `MS-D10` read-only for standalone host CLI; add a per-launch wake socket on `yolo host`; keep `addManagedRecordUsability` on `ExpiresAtMS > now`) — keeps durable OAuth refresh strictly inside long-lived yolo processes without spawning detached background children from a `headersHelper` call or stranding bare `claude`.

   **Answer:**
   > _(empty — fill in when decided)_

---

## 7. Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="HMA-D1"></a>`HMA-D1` | *Designer decision (reversible by the owner).* Return `true` from `mcpHeaderRoute` for `e.hostTarget` on both Linux and macOS (`darwin`), because `HostHeaderShare` and `HostHeader` already read `<stateDir>/once/records.json` on macOS (`KH-D1`). Supersedes the Mac-host exclusion in [`ID-23`](mcp-auth-sharing-plan.md#id-23). | 2026-12-24 | [§2](#2-five-concrete-gaps-leaving-host-agents-signed-out), [§3.1](#31-pure-decisions) | No |
| <a id="HMA-D2"></a>`HMA-D2` | *Designer decision (reversible by the owner).* Start a resident `OnceSession` (`ServeOnce`) in `yolo host` for any agent whose pack declares `mcp_header_form` (including non-source header consumers such as `pi`) whenever user-level `sign_in = "once"` servers are configured, and fall back to a `share.Sources = []` header-only `OnceSession` (with a truthful capture-off / canonical-refresh-on notice) when a source agent's native store is uncapturable (`CLAUDE_SECURESTORAGE_CONFIG_DIR` credential view, `HostKeychainUnavailableError` locked macOS Keychain, or non-Claude macOS pack with `mcp_header_form`). Amends [`ID-21`](mcp-auth-sharing-plan.md#id-21) while preserving its rule that `Sources: []` sessions never touch Claude's native store. | 2026-12-24 | [§2](#2-five-concrete-gaps-leaving-host-agents-signed-out), [§3.1](#31-pure-decisions), [§4](#4-failure-paths-concurrency-bounds-and-forbidden-behavior) | No |
| <a id="HMA-D3"></a>`HMA-D3` | *Designer decision (reversible by the owner).* Before `hostApplyGate` in `internal/cli/host.go`, run an early canonical-only (`Sources: []`) pre-launch refresh pass using only user-scope inputs (`UserScopeConfigOrEmpty`, `selectConfiguredHostPacks`, `paths.Home`, `StateDirFor`, and the launched pack) whenever any configured `once` server has a live-but-expired canonical record. The pass runs in a goroutine under its own 30-second cancellation-independent context (`context.Background()`, matching `runOnce`) owned by the resident `yolo host` process; the launch waits at most 8 seconds (`oncePreLaunchWait`) and fails open without canceling the in-flight commit, keeping warm unexpired launches free of network I/O and avoiding any dependency on `hostClaudeView` or `prepareHostCredViews`. | 2026-12-24 | [§3.1](#31-pure-decisions), [§4](#4-failure-paths-concurrency-bounds-and-forbidden-behavior) | No |
| <a id="HMA-D4"></a>`HMA-D4` | *Designer decision (reversible by the owner).* Update `render.HostFields()` and `packdecl.KindMCPAuth.Claims` to report `mcp-auth` truthfully as a launch-time host surface delivered by `yolo host -- <agent>` instead of claiming it is unimplemented. | 2026-12-24 | [§2](#2-five-concrete-gaps-leaving-host-agents-signed-out), [§3.1](#31-pure-decisions) | No |

---

## 8. Next work

### Route macOS host MCP headers and fix host apply prose

On macOS, the host header reader already reads the plain canonical sign-in store directly without touching the Keychain, yet host config rendering still disables the MCP header route on every operating system except Linux. As a result, neither Claude nor Pi launched on a Mac host ever receives a header command pointing at the shared canonical store. At the same time, running host apply reports the MCP auth store declaration as unimplemented even though host launches already consume it at runtime. Enabling the host header route on macOS as well as Linux, replacing the stale unimplemented message with truthful launch-time delivery text, and recording the superseded Mac-host exclusion in the sharing plan brings macOS host rendering into parity with Linux and stops misleading operators.

**Outcomes:**
- Enable the host MCP header route on both Linux and macOS host renders.
- Replace the stale unimplemented skip message for MCP auth store declarations with truthful launch-time host delivery text.
- Record in the MCP auth sharing plan that the Mac-host header-route exclusion is superseded.

**Agent Details:**
- **Ref:** [`host-mcp-auth-delivery.md` §3.1](host-mcp-auth-delivery.md#31-pure-decisions) (`HMA-D1`, `HMA-D4`).
- **Where:** `internal/entrypoint/packsurfaces.go` (`mcpHeaderRoute`), `internal/entrypoint/pi_mcp_remote_test.go`, `internal/render/fieldset.go` (`refusalReasons` / `KindMCPAuth`), `internal/render/fieldset_test.go`, `internal/packdecl/kinds.go` (`KindMCPAuth.Claims`), `docs/design/mcp-auth-sharing-plan.md` (`ID-23`).
- **Verify:** `go run -mod=vendor ./tools/devgate packages run --leak-gate go test -mod=vendor -short -timeout 120s -- ./internal/entrypoint ./internal/render ./internal/packdecl`

<!-- tillr: item id="item-build-host-mcp-auth-render-and-apply" seat="build" paths="internal/entrypoint/packsurfaces.go,internal/entrypoint/pi_mcp_remote_test.go,internal/render/fieldset.go,internal/render/fieldset_test.go,internal/packdecl/kinds.go,docs/design/mcp-auth-sharing-plan.md" from="item-idea-2dba2a39fa" prose="2" -->

- **c1:** `mcpHeaderRoute` in `internal/entrypoint/packsurfaces.go` returns `true` whenever `e.hostTarget` is true (both Linux and macOS), leaving the in-jail `YOLO_SERVICE_MCP_AUTH_BROKER_ENDPOINT` check unchanged.
- **c2:** `internal/render/fieldset.go` (`refusalReasons[packdecl.KindMCPAuth]`) and `internal/packdecl/kinds.go` (`KindMCPAuth.Claims`) replace the stale "not implemented" description with truthful prose stating that `yolo host -- <agent>` consumes the declaration at launch time rather than `yolo host apply` rendering a static file.
- **c3:** `docs/design/mcp-auth-sharing-plan.md` (`ID-23`) records that its Mac-host exclusion is superseded by `HMA-D1` in `docs/design/host-mcp-auth-delivery.md`.
- **c4:** Regression tests in `internal/entrypoint/pi_mcp_remote_test.go` and `internal/render/fieldset_test.go` pin host header-route enablement and truthful `KindMCPAuth` classification; the targeted `go test -short` command passes cleanly.

### Add host MCP session refresh and durable pre-launch renewal

When a user launches a host agent through the host wrapper, the agent fetches shared remote OAuth tokens through the host header command, which reads the canonical store without redeeming expired tokens on its own. Right now the host wrapper starts no refresh session at all for non-source header consumers such as Pi, and also drops the refresh session for Claude whenever native-store capture is unavailable (such as under the credential view or a locked macOS Keychain). Even when a refresh session does start, it launches asynchronously after the host apply gate and beside the agent process, so an expired canonical access token causes the apply gate to strip Claude's header helper and races agent startup. Starting a canonical-only refresh session whenever native capture is absent or the agent is a header consumer, and running an early canonical-only pre-launch refresh pass before the apply gate — where the launch waits at most 8 seconds while the resident host process lets the refresh finish under its own 30-second durable-commit bound — ensures both Claude and Pi start with fresh tokens without risking lost rotated refresh tokens or touching the wrong credential store.

**Outcomes:**
- Start a resident canonical-only host refresh session (with no native sources) for non-source header consumers such as Pi and as a fallback when Claude's native store is uncapturable under a credential view or locked macOS Keychain.
- Run an early canonical-only pre-launch refresh pass before host config gating whenever a live canonical record is expired, limiting only the launch wait to 8 seconds while letting the resident host process complete the refresh under its 30-second durable-commit bound.
- Handle newly dead records cleanly whether auto-apply on launch is enabled or disabled, and update the sharing plan's host-session record.

**Agent Details:**
- **Ref:** [`host-mcp-auth-delivery.md` §3.1](host-mcp-auth-delivery.md#31-pure-decisions), [§4](host-mcp-auth-delivery.md#4-failure-paths-concurrency-bounds-and-forbidden-behavior) (`HMA-D2`, `HMA-D3`).
- **Where:** `internal/cli/hostmcponce.go` (`hostOnceSignIn`), `internal/cli/hostmcponce_test.go`, `internal/cli/host.go` (early pre-launch refresh before `hostApplyGate`, resident ownership of in-flight goroutine), `internal/cli/run/mcpauthboundary.go` (`HostOnceSession`, canonical-only pre-launch refresh helper), `internal/cli/run/mcpauthhost_test.go`, `docs/design/mcp-auth-sharing-plan.md` (`ID-21`).
- **Verify:** `go run -mod=vendor ./tools/devgate packages run --leak-gate go test -mod=vendor -short -timeout 120s -run 'TestHostOnce|TestOnceSession' -- ./internal/cli ./internal/cli/run`

<!-- tillr: item id="item-build-host-mcp-auth-session-refresh" seat="build" paths="internal/cli/hostmcponce.go,internal/cli/hostmcponce_test.go,internal/cli/host.go,internal/cli/run/mcpauthboundary.go,internal/cli/run/mcpauthhost_test.go,docs/design/mcp-auth-sharing-plan.md" from="item-idea-2dba2a39fa" prose="2" -->

- **c1:** `hostOnceSignIn` (`internal/cli/hostmcponce.go`) and `HostOnceSession` (`internal/cli/run/mcpauthboundary.go`) start a resident `OnceSession` for any host agent whose pack declares `mcp_header_form` (via `packload.MCPConsumerFor`) when user-level `sign_in = "once"` servers exist, with `share.Sources` empty for non-source agents (`pi`), and fall back to a `share.Sources = []` header-only `OnceSession` (with a truthful launch notice that native-store capture is off while existing canonical records are still refreshed) when a source agent's native store is uncapturable (`CLAUDE_SECURESTORAGE_CONFIG_DIR` credential view, `HostKeychainUnavailableError` locked macOS Keychain, or non-Claude macOS pack with `mcp_header_form`).
- **c2:** Before `hostApplyGate` in `internal/cli/host.go`, using only user-scope inputs (`config.UserScopeConfigOrEmpty()`, `selectConfiguredHostPacks().packs`, `paths.Home()`, `loopholes.StateDirFor(selectedMCPHostService)`, and `hostInstallingPack(packs, filepath.Base(cmd[0]))`) with `Sources: []` (never opening `~/.claude`, credential-view dirs, or Keychain), if any configured `once` server has a `state == "live"` canonical record with `RefreshToken != ""` and `ExpiresAtMS <= now`, `yolo host` starts one canonical-only refresh goroutine under its own 30-second cancellation-independent context (`context.Background()`) and waits at most 8 seconds (`oncePreLaunchWait`); warm unexpired or absent records perform zero network I/O.
- **c3:** When the 8-second launch wait expires before a slow provider replies, `yolo host` does not cancel the 30-second refresh context, prints a token-free stderr notice naming the server(s) and `yolo mcp-auth status`, proceeds to `hostApplyGate` and `RunAgent`, stays resident (never `syscall.Exec`s) while the goroutine is in flight, and waits for the goroutine to finish before exiting so a rotated refresh token always commits durably.
- **c4:** When the pre-launch pass hits a definitive provider refusal and marks a record `dead`, `hostApplyGate` observes the `dead` state and renders the plain native sign-in point if `host_apply_on_launch` is enabled; if `host_apply_on_launch` is disabled, `yolo host` prints a token-free stderr notice directing the user to run `yolo host apply --assert` (or enable `host_apply_on_launch`) to restore the plain sign-in point.
- **c5:** `docs/design/mcp-auth-sharing-plan.md` (`ID-21`) records that non-source host header consumers (`yolo host -- pi`) and uncapturable-store source launches now keep a `Sources: []` canonical-only `OnceSession` per `HMA-D2` in `docs/design/host-mcp-auth-delivery.md`.
- **c6:** Regression tests in `internal/cli/hostmcponce_test.go` and `internal/cli/run/mcpauthhost_test.go` cover: `yolo host -- pi` refreshing an expired live canonical record with `Sources: []` without touching `~/.claude/.credentials.json`; `yolo host -- claude` under credential view (`CLAUDE_SECURESTORAGE_CONFIG_DIR`) and locked macOS Keychain (`HostKeychainUnavailableError`) falling back to `Sources: []` refresh with truthful notices; a slow provider replying after the 8-second wait completing its durable commit under the 30-second context in the resident process without losing the rotated refresh token; warm unexpired launches skipping pre-launch I/O; and `dead` record handling with `host_apply_on_launch` both enabled and disabled. The targeted `go test -short` command passes cleanly.

### Route host MCP header refresh ruling into build items

The unblocked host rendering and session-refresh items above ensure that agents launched through the host wrapper start with fresh canonical tokens and stay signed in while running, without regressing bare host launches. One policy call still waits on the owner: whether standalone host header invocations (bare Claude or Pi launched outside the host wrapper, or an immediate request right after laptop sleep) should stay strictly read-only with a per-launch wake socket inside the host wrapper and keep expired-record plain fallback in host apply, or amend the existing header-issuance contract to spawn a detached durable refresher and treat live-but-expired records as usable during host apply. Once the owner rules on that question, a follow-up design pass must compact the ruling, reconcile the graduated managed sign-in reference, and cut any remaining follow-up work into concrete build items.

**Outcomes:**
- Compact the owner's ruling on standalone host header refresh, wake-from-sleep durability, and `addManagedRecordUsability` into the normative design and Decision Ledger.
- Reconcile the graduated managed MCP sign-in reference with the settled host header-issuance and macOS host parity behavior.
- Author a companion implementation plan and any follow-up build item required by the owner's ruling.

**Agent Details:**
- **Ref:** [`host-mcp-auth-delivery.md`](host-mcp-auth-delivery.md) ([OQ-HMA1](#OQ-HMA1), [`HMA-D1`](#HMA-D1)–[`HMA-D4`](#HMA-D4)), [`../reference/managed-mcp-sign-in.md`](../reference/managed-mcp-sign-in.md) (`MS-D3`, `MS-D10`), and [`item-idea-2dba2a39fa.txt`](../intake/item-idea-2dba2a39fa.txt).
- **Where:** `docs/design/host-mcp-auth-delivery.md`, `docs/design/host-mcp-auth-delivery-plan.md`, `docs/reference/managed-mcp-sign-in.md`, `docs/plans/roadmap.md`.
- **Verify:** `uvx vantage-check check --strict docs/design/host-mcp-auth-delivery.md docs/design/host-mcp-auth-delivery-plan.md docs/reference/managed-mcp-sign-in.md docs/plans/roadmap.md && uvx vantage-check index`

<!-- tillr: item id="item-design-host-mcp-auth-delivery" seat="design" paths="docs/design/host-mcp-auth-delivery.md,docs/design/host-mcp-auth-delivery-plan.md,docs/reference/managed-mcp-sign-in.md,docs/plans/roadmap.md" from="item-idea-2dba2a39fa" prose="2" -->

- **c1:** [OQ-HMA1](#OQ-HMA1) is compacted into the normative body and Decision Ledger of `docs/design/host-mcp-auth-delivery.md`, and its frontmatter is updated to `status: accepted` and `stage: DECIDED`.
- **c2:** `docs/reference/managed-mcp-sign-in.md` is updated so `MS-D3`, `MS-D10`, and the host delivery/parity rows match the settled host refresh, usability, and macOS header-route behavior.
- **c3:** A companion implementation plan (`docs/design/host-mcp-auth-delivery-plan.md`) is authored with any follow-up build item required by the ruling (per-launch wake socket on `yolo host` under Option A, or detached host refresher and `addManagedRecordUsability` update under Option B).
- **c4:** `uvx vantage-check check --strict` passes on the design, companion plan, reference doc, and `docs/plans/roadmap.md` with zero unanswered questions remaining.
