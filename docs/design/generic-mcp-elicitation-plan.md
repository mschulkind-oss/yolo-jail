---
title: "Implementation plan: generic MCP form and URL elicitation"
date: 2026-12-27
status: accepted
stage: DECIDED
planning-actions: none
next: "Finish Task s2's remaining read-only browser elicitation boundary and history fixes, then build Task s4: add the opt-in host elicitation doorway"
depends-on:
  - generic-mcp-elicitation.md
tags: [plan, mcp, approvals, broker, elicitation, browser, proxy]
summary: "Tree-grounded hand-off for GME-D1 through GME-D11. Task s1's broker/CLI/notifier foundation and fixes plus Task s3's host MCP proxy are landed; Task s2 closes remaining read-only browser elicitation boundary, history, and test gaps exposed after POST /api/decision landed, and Task s4 adds the opt-in in-jail elicitation doorway."
---

# Implementation plan: generic MCP form and URL elicitation

**Design:** [`generic-mcp-elicitation.md`](generic-mcp-elicitation.md), including [GME-D1](generic-mcp-elicitation.md#GME-D1) through [GME-D11](generic-mcp-elicitation.md#GME-D11).

**Written against:** `7c8dd34d09428e1070f49cb85d9d971d0125940b`, 2026-12-27. This is a companion plan, not another design. The design wins on behavior; the checked-out tree wins on facts; stop and report rather than bending either one to fit this plan.

## Tree state

| Task | Area | State at this base |
| :--- | :--- | :--- |
| `s1` | Broker, CLI and notifications | Landed in `764f7d0fb`, `90f22cd9c`, `735a3b790`, and `7c8dd34d0` (validators, elicitation lifecycle, empty-form JSON round-trip, timed-offer isolation, distinct toasts, `yolo approve` flows, and aligned 15-name vendor guards). |
| `s2` | Read-only browser projection | Initial read-only projection landed in `41cbb992a` (elicitation model projection and safe disabled previews, with no `/api/elicit` or `/api/elicit-open` route). After `41cbb992a`, the shared browser mutation slice (`POST /api/decision`, `view_digest`, nonces, and T14–T21) landed in `baea8185d` and `2f941a20e`, exposing concrete read-only boundary, history, and test gaps on the current tree: `Server.stamp` still issues decision nonces for pending elicitations and `Server.runDecision` does not reject elicitation kinds before calling `Decider.Decide`; `splitEnded` and `recordEvent` map ended elicitation states (`answered`, `declined`, `canceled`) to `StAllowed` (`"allowed"`) in history; `copyRequest` does not deep-copy `FormSchema` or `ElicitResult`; `web_test.go`'s `"password"` static guard is always bypassed by the non-secret warning text; and `browser_test.go` has no headless-browser DOM check for elicitation cards. Interactive `/api/elicit` and `/api/elicit-open` remain a later, separate follow-up behind the [browser trust boundary](approval-experience/browser-trust-boundary.md#6-the-mutation-slice-per-action-binding), not work in this plan. |
| `s3` | Host MCP proxy | Landed in `48e0c9c96`: `internal/mcpproxy` has pure protocol parsing plus an effectful Streamable HTTP/SSE mediator over `brokerstore`. `internal/elicitbroker` does not exist. |
| `s4` | Opt-in client doorway | Remaining: no `internal/elicitbroker`, `allow_jail_client_url` user-scope key, or elicitation doorway pack is present. |

The table is a checkpoint, not permission to overwrite landed behavior. A builder begins the remaining work by checking the cited call sites and tests against the current tree.

## Map

| Path | Task | Purpose |
| :--- | :--- | :--- |
| `internal/brokerstore/`, `internal/cli/`, `internal/approvalnotify/` | `s1` | Schema, URL and answer validation; elicitation state/result lifecycle; CLI and notification surfaces. |
| `internal/approvalqueue/` | `s2` | Read-only elicitation projection and trust-boundary rendering. |
| `internal/mcpproxy/` | `s3` | Host mediation of server-initiated MCP elicitation. |
| `internal/elicitbroker/` (new package to create), `internal/internaldaemon/`, `internal/cli/`, `internal/launchservice/`, `internal/config/`, `packs/` | `s4` | Opt-in cert-pinned doorway (new `elicitation-doorway` pack / `elicitation-broker` loophole), daemon dispatch, launch wiring, default-off URL policy. |

## Constraints

- A prompt is an elicitation, never a host capability grant. Keep `Kind` and `Provenance` host-asserted, never mint `Grant`, and preserve schema-1 `host_grant` decoding.
- Treat all prompt text, schema metadata, URLs and submitted values as untrusted. Reuse the validators and `Visible` sanitization; never add a password field, request-derived link, or inline event handler.
- Preserve the browser read-only boundary: this plan does not add `POST /api/elicit` or `POST /api/elicit-open`. A future interactive-elicitation task must reuse the tested per-action binding, `view_digest`, nonce, and T14–T21 infrastructure now present in `internal/approvalqueue` rather than inventing a second mutation contract.
- Keep core generic. Vendor and service names belong only in pack-local declarations or tests that deliberately prove the boundary.
- Use direct argv, host-asserted identity, and `internal/shquote` wherever shell text is unavoidable. Never trust jail headers for server name, workspace, jail, or launch identity.
- Keep event-driven tests. Pin production call sites; do not add timing sleeps or parser tests that pass when their caller is removed.
- `internal/approvalqueue/` is in [`.github/CODEOWNERS`](../../.github/CODEOWNERS). Any future commit touching the browser slice must carry a `TCB-Audit:` trailer for the trust-boundary check it exercises.

## Tasks

### Task s1: Preserve the typed-form and URL broker foundation

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/brokerstore/`, `internal/cli/`, `internal/approvalnotify/`
- **Verify:** `go test -short -timeout 120s ./internal/brokerstore/... ./internal/cli/... ./internal/approvalnotify/...`
- **Criteria:**
  - **c1:** `internal/brokerstore` validates constrained flat `form_schema` (`ValidateFormSchema`, `ParseFormSchema`, `ValidateFormContent`) and `https://` URLs (`ValidateElicitationURL`), rejecting nested objects, `$ref`, oversized input, and secret-bearing fields fail closed, with boundary tests in `internal/brokerstore/elicitschema_test.go` covering positive `items.anyOf` multi-select enums, accepted string formats (`email`, `uri`, `date-time`), and aggregate `MaxFormContentBytes` overflow.
  - **c2:** `brokerstore.Request` carries the host-asserted elicitation fields and `ElicitResult` (`DecideElicitation`, `ElicitationOutcome`, `CancelElicitation`), defaults to `ElicitationLife` (5 minutes), preserves legacy `host_grant` records, and never creates a `Grant`. `ElicitResult` JSON marshaling preserves a non-nil empty `Content` map (`"content":{}`) across disk round-trip for accepted all-optional `KindElicitationForm` requests (while omitting `"content"` when `Content == nil` for `KindElicitationURL`, `ActionDecline`, and `ActionCancel`), and `TestElicitationConcurrentDecisionsHaveOneWinner` asserts every losing error is `ErrAlreadyDecided`.
  - **c3:** `yolo approve` visibly separates elicitations from host capability grants, renders the non-secret warning, supports typed interaction plus `--accept-json`, `--decline`, and `--cancel`, exposes elicitation fields (including `elicit_id` and decided `elicit_result` with `"content":{}` on accepted all-optional forms) through `--json` / `--json --ended`, and skips elicitations (`q.IsElicitation()`) in `printTimedOffers` (`internal/cli/approve.go`) so stores with `TimedLimit != nil` never print host-grant `--for` / `Allow once` timed-offer lines for pending elicitations.
  - **c4:** `internal/approvalnotify` labels both `KindElicitationForm` and `KindElicitationURL` notifications distinctly on Linux (`Run`) and macOS (`RunDarwin`) and never offers one-click acceptance, pinned by `KindElicitationURL` fixtures in `internal/approvalnotify/elicit_test.go`.
  - **c5:** The Verify command passes and the automated source-name checks pin zero vendor or service names across all five elicitation core source files (`internal/brokerstore/elicitschema.go`, `internal/brokerstore/elicit.go`, `internal/cli/approveelicit.go`, `internal/approvalnotify/notifier.go`, and `internal/approvalnotify/terminalnotifier.go`) using the shared 15-name vocabulary (`vendorNames` in `internal/brokerstore/elicitschema_test.go`).

**State:** Initial foundation landed in `764f7d0fb`, `90f22cd9c`, and `735a3b790`. Preserve those seams without duplicating them, and close the remaining foundation defects and test gaps below (this task requires a real code-and-test commit; it is **not** a no-op).

**Tests first.** Write failing tests before editing production code:
- `internal/brokerstore/elicit_test.go`: accept an all-optional `KindElicitationForm` with an empty non-nil `map[string]any{}` via `DecideElicitation` and assert `"content":{}` on disk and non-nil empty `Content` from `ElicitationOutcome` and `RequestView`; also drain `losses` in `TestElicitationConcurrentDecisionsHaveOneWinner` and assert `len(losses) == 7` with `errors.Is(err, ErrAlreadyDecided)` on every loss.
- `internal/brokerstore/elicitschema_test.go`: add positive `items.anyOf` multi-select enum, accepted `email`/`uri`/`date-time` string format, and aggregate `MaxFormContentBytes` overflow cases.
- `internal/cli/approveelicit_test.go`: exercise `printTimedOffers` (through `yolo approve`) on a store with `TimedLimit != nil` and `NativeTimedPolicy: false` holding both a pending elicitation and a pending host grant, asserting zero timed-offer output for the elicitation while the host grant still prints its offer; accept an all-optional `KindElicitationForm` with a non-empty `ElicitID` via `yolo approve <id> --accept-json '{}'` and assert `yolo approve --json --ended` emits both `elicit_id` and `elicit_result` containing `"content":{}`; extend `TestApproveElicitationSourceNamesNoVendor` to the full 15-name `vendorNames` list (`stripe`, `salesforce`, `figma`, `sentry`).
- `internal/approvalnotify/elicit_test.go`: add `KindElicitationURL` fixtures for both `Run` and `RunDarwin` verifying distinct summaries, `Not a yolo permission` body, and `Open in approval UI` / `Decline` actions only, plus a vendor-name source guard scanning `notifier.go` and `terminalnotifier.go` with the same 15-name list.

**Change.** Keep additive schema-1 compatibility and leave existing landed seams intact outside these targeted fixes:
1. In `internal/brokerstore/elicit.go`, replace `ElicitResult`'s default `json:"content,omitempty"` encoding (which drops empty maps `{}`) with custom `MarshalJSON` (or equivalent marshaling) so `Content != nil` always emits `"content"` (preserving `"content":{}` on accepted all-optional forms) while `Content == nil` omits `"content"` (for `KindElicitationURL`, `ActionDecline`, and `ActionCancel`).
2. In `internal/cli/approve.go`, add `q.IsElicitation()` to the `continue` guard in `printTimedOffers`, matching `printApproveList`.
3. Add the regression and source-name tests above across `internal/brokerstore/`, `internal/cli/`, and `internal/approvalnotify/`.

**Fence.** Stop if the work requires a schema-version migration, grants elicitation authority to a host capability, renders secret input in any surface, or rewrites unrelated non-elicitation host-grant files (`internal/brokerstore/workingresource.go`, `internal/brokerstore/store.go` comments).

**Commit.** Use `fix(brokerstore): harden elicitation empty-form results, timed-offer isolation, and tests` (or a matching conventional message) touching only the paths in Scope.

### Task s2: Preserve the read-only browser elicitation projection

- **Seat:** build
- **After:** s1
- **Waits on questions:** none
- **Scope:** `internal/approvalqueue/`
- **Verify:** `go test -short -timeout 120s ./internal/approvalqueue/...`
- **Criteria:**
  - **c1:** `internal/approvalqueue/model` projects and sanitizes all elicitation fields through `RequestView`, `Reduce`, and `Published` without changing existing `host_grant` cards or history; `splitEnded` and `recordEvent` (`internal/approvalqueue/model/reduce.go`) map ended elicitation states (`answered`, `declined`, `canceled`) to distinct history statuses (`StAnswered`, `StDeclined`, `StCanceled`) rather than falling through to `StAllowed` (`"allowed"`), and `copyRequest` deep-copies `FormSchema` and `ElicitResult`.
  - **c2:** The web UI renders distinct grant, external-MCP, and in-jail cards, disabled typed controls, a persistent non-secret warning, and terminal `yolo approve <id>` guidance using `textContent`-only code with zero password inputs and zero host-grant decision controls on elicitation cards; `TestElicitationCardIsReadOnlyAndMakesNoLinkOrPasswordField` (`internal/approvalqueue/web/web_test.go`) strips only the exact `"passwords, tokens, or secrets"` warning literal before asserting zero `"password"` occurrences in `app.js` (so adding a password input anywhere in `app.js` turns the test red).
  - **c3:** URL cards show the parsed HTTPS origin and full URL as selectable text, provide only client-side Copy URL behavior, and introduce no request-derived anchor or host `systemOpen` call.
  - **c4:** The server stays read-only for elicitation: no `POST /api/elicit` or `POST /api/elicit-open`, `TestNoMutationRouteExistsAndNoCookieIsEverSet` has no elicitation exemption, `Server.stamp` (`internal/approvalqueue/server/decision.go`) leaves `Nonce` empty (`""`) for pending elicitation requests (`Elicitation != nil`), and `Server.runDecision` refuses any elicitation request (`model.IsElicitationKind(found.Kind)`) with HTTP `409` and zero `Decider.Decide` calls.
  - **c5:** The Verify command passes, including hostile-fixture projection, history outcome and copy-isolation tests, hardened static-rendering checks, server `POST /api/decision` elicitation-refusal tests, and headless-Chromium DOM checks in `internal/approvalqueue/browser_test.go` (skipping cleanly only when no Chromium binary is available).

**State:** Initial read-only projection landed in `41cbb992a`, before the shared mutation slice (`POST /api/decision`, `view_digest`, nonces, and T14–T21) landed in `baea8185d` and `2f941a20e`. Preserve those landed seams without duplicating them, and close the remaining read-only boundary, history, and test gaps below (this task requires a real code-and-test commit; it is **not** a no-op). Interactive `POST /api/elicit` and `POST /api/elicit-open` remain out of scope for this task and belong in a separate follow-up reusing the shared mutation layer under BT-D1/BT-D3.

**Tests first.** Write failing tests before editing production code:
- `internal/approvalqueue/model/elicit_test.go`:
  - Reduce ended elicitation requests in states `"answered"`, `"declined"`, and `"canceled"` through both `SnapshotOK` (`splitEnded`) and `EvDecided` watch events (`recordEvent`), asserting `HistoryOut.Outcome` is `"answered"`, `"declined"`, and `"canceled"` respectively and never `"allowed"` or `"allowed (state ...)"`, while existing `host_grant` history outcomes remain unchanged.
  - Mutate the input `RequestView`'s `FormSchema` slice bytes and `ElicitResult.Action` after `Reduce` records a history entry, asserting the history entry's stored `FormSchema` and `ElicitResult` are unaffected (pinning `copyRequest` deep-copy isolation).
- `internal/approvalqueue/server/elicit_test.go` (or `internal/approvalqueue/server/decision_test.go`):
  - Assert `GET /api/state` publishes `Nonce == ""` for pending `elicitation_form` and `elicitation_url` requests while still stamping non-empty nonces on pending `host_grant` requests.
  - Assert `POST /api/decision` targeting a pending elicitation ID invokes `Decider.Decide` zero times in every case: an omitted or empty `nonce` (`""`) fails `validDecision` with HTTP `400`; a non-empty unissued/forged `nonce` fails nonce lookup with HTTP `409` and a fresh `view`; and a live issued `nonce` (borrowed from another pending request or bound to that ID/digest when `runDecision` revalidates a request whose `Kind` is `elicitation_form` or `elicitation_url`) is refused by `runDecision` with HTTP `409` and a fresh `view`.
- `internal/approvalqueue/web/web_test.go`:
  - Fix `TestElicitationCardIsReadOnlyAndMakesNoLinkOrPasswordField` so it strips only `"passwords, tokens, or secrets"` (`strings.ReplaceAll(js, "passwords, tokens, or secrets", "")`) and fails on any other case-insensitive `"password"` occurrence in `app.js`.
- `internal/approvalqueue/browser_test.go`:
  - Add a headless-Chromium test (using `startHeadlessBrowser` and `startQueueForBrowser`, matching `TestBrowserDecisionControlsAndForgedAllow_T16`) with a pending `core` `host_grant`, a hostile pending `elicitation_form` (`mcp_proxy`), and a hostile pending `elicitation_url` (`jail_client`), asserting distinct `section.card.elicitation` vs. `section.card.host-grant` badges, disabled preview controls, zero `<input type="password">`, zero `<a>` links, persistent non-secret warning banner, `yolo approve <id>` guidance, zero `.decide-allow`/`.decide-deny` buttons on elicitation cards (while the `host_grant` card retains them), and a `409` refusal when the page posts a forged `POST /api/decision` for an elicitation ID with a non-empty forged or borrowed nonce.

**Change.** Preserve existing landed projection, rendering, and `host_grant` mutation behavior outside these targeted fixes:
1. In `internal/approvalqueue/model/elicit.go`, export `IsElicitationKind(kind string) bool` (replacing or forwarding from `isElicitationKind`).
2. In `internal/approvalqueue/model/reduce.go`:
   - Add `StAnswered = "answered"`, `StDeclined = "declined"`, and `StCanceled = "canceled"` history status constants and include them in the state switches in both `splitEnded` and `recordEvent` so ended elicitations record their true outcome rather than `StAllowed`.
   - Deep-copy `FormSchema` (`append(json.RawMessage(nil), r.FormSchema...)` when non-nil) and `*r.ElicitResult` (when non-nil) in `copyRequest`.
3. In `internal/approvalqueue/server/decision.go`:
   - In `Server.stamp`, skip stamping a nonce when `p.Pending[i].Elicitation != nil` (leaving `p.Pending[i].Nonce = ""`).
   - In `Server.runDecision`, refuse `model.IsElicitationKind(found.Kind)` before invoking `s.cfg.Decider.Decide`, returning HTTP `409` (`outcome: "stale"`, message naming `yolo approve <id>`, fresh `view`).
4. Add the hardened static guard in `internal/approvalqueue/web/web_test.go` and the model, server, and browser regression tests above.

**Fence.** Stop if browser interaction appears to require an elicitation mutation route (`POST /api/elicit`, `POST /api/elicit-open`), expanding `model.ViewDigest` for elicitation submission, shell dispatch, or weakening token/Origin/Host checks. Split interactive elicitation into a post-mutation-gate item and leave `host_grant` `POST /api/decision` behavior unchanged.

**Commit.** Use `fix(approvalqueue): enforce read-only elicitation boundary on /api/decision and fix history states` (or a matching conventional message) touching only `internal/approvalqueue/` and include the required `TCB-Audit:` trailer (`.github/CODEOWNERS` owns `internal/approvalqueue/`).

### Task s3: Preserve host MCP proxy elicitation mediation

- **Seat:** build
- **After:** s1
- **Waits on questions:** none
- **Scope:** `internal/mcpproxy/`, `internal/httpauthproxy/`, `internal/config/`
- **Verify:** `go test -short -timeout 120s ./internal/mcpproxy/... ./internal/httpauthproxy/... ./internal/config/...`
- **Criteria:**
  - **c1:** A pure JSON-RPC layer injects host elicitation capabilities on initialize, extracts server `elicitation/create` and cancellation, rejects malformed or secret-bearing input, and blocks jail responses matching intercepted IDs.
  - **c2:** The proxy never forwards an intercepted prompt to the jail; it files it with host-derived `mcp_proxy` identity, waits for a result, and sends the validated answer directly upstream with the session and host-auth context intact.
  - **c3:** Upstream cancellation or disconnect cancels the pending broker request, retries follow the bounded policy, and each session is capped at eight in-flight elicitations.
  - **c4:** A synthetic Streamable HTTP/SSE server proves accept, decline, cancel, spoof blocking, cancellation, and concurrent elicitations without leaking a request frame into the client stream.
  - **c5:** The Verify command passes and a repository-scoped check finds no vendor/service names in core proxy code.

**State:** landed in `48e0c9c96`; `internal/mcpproxy` is now an existing package to compose or extend, not a directory to create twice.

**Tests first.** Pure protocol tests should turn invalid schemas, capability injection, and spoofed IDs red before proxy-shell changes; event-driven local HTTP/SSE fixtures own transport coverage.

**Change.** Keep protocol parsing pure and effectful proxying in the shell. Server names, auth, and jail/workspace/launch identity must come from host configuration and host connection identity, never request headers supplied by the jail.

**Fence.** Stop if mediation requires forwarding the elicitation frame into the jail, exposing a new host identity input from jail text, or branching core on a vendor/service name.

**Commit.** Use a conventional `feat(mcpproxy)` or `fix(mcpproxy)` message scoped to the protocol/proxy integration actually changed.

### Task s4: Add the opt-in host elicitation doorway for in-jail clients

- **Seat:** build
- **After:** s1
- **Waits on questions:** none
- **Scope:** `internal/elicitbroker/` (new package to create), `internal/internaldaemon/`, `internal/cli/`, `internal/launchservice/`, `internal/config/`, `packs/`
- **Verify:** `go test -short -timeout 120s ./internal/elicitbroker/... ./internal/internaldaemon/... ./internal/cli/... ./internal/launchservice/... ./internal/config/... ./internal/packload/... ./packs/...`
- **Criteria:**
  - **c1:** `yolo internal daemon elicitation-broker` (dispatched in `internal/internaldaemon/internaldaemon.go` to the new package to create at `internal/elicitbroker`) serves `POST /v1/elicit` and `DELETE /v1/elicit/<id>` over its `{socket}` behind `internal/svcendpoint` cert-pinned loopback-TLS (`/run/yolo-services/elicitation-broker.endpoint`, `$YOLO_SERVICE_ELICITATION_BROKER_ENDPOINT`, `preamble = true`) and yolo's generic loopback HTTP doorway adapter (`yolo-jaild http-auth-proxy --listen {listen} --loophole elicitation-broker --caller-token` in containers; `yolo internal daemon http-auth-proxy-adapter --listen {listen} --loophole elicitation-broker --caller-token` on `macos-user` and `yolo host --` via `launchservice.AdmitDoorway` in `internal/launchservice`, `listen = "127.0.0.1:1462"`, `caller_token = true`) delivering `$YOLO_ELICITATION_URL` (`http://{listen}`) via `[[env]]` (`served_by = "elicitation-broker"`, no `{caller_token}`) and the unscoped 256-bit per-launch caller token `$YOLO_SERVICE_ELICITATION_BROKER_TOKEN` (`paths.ServiceCallerTokenEnv("elicitation-broker")`); it is inactive unless the new shipped opt-in pack to create, `elicitation-doorway` (new manifest `packs/elicitation-doorway/pack.toml`, loophole `elicitation-broker`), is selected.
  - **c2:** Every filed request derives `Jail` exclusively from `svcendpoint.ReadPreamble` (`ConnectionIdentity.JailID`, refusing connections without a preamble `JailID`), `Workspace` from host-supplied `--workspace`, `Start` from a fresh per-daemon-lifetime ID minted at startup, and hardcoded `provenance: "jail_client"` and `origin_label: "in-jail client"`; enforces four concurrent pending requests and ten per minute with burst four per jail, and returns `429` for excess.
  - **c3:** Form requests reuse broker validation and reject secret fields with `400`; `jail_client` URL requests return `403` unless the user-scope-only `allow_jail_client_url = true` key (`WorkspaceUserScopeOnlyKey` in `internal/config/workspacescope.go`, registered in `internal/config/config.go` and `internal/config/schema.go`, documented in `internal/cli/config_ref.txt`) is enabled. No workspace-only input may enable it.
  - **c4:** `DELETE /v1/elicit/<id>` cancels only a pending elicitation owned by the caller's host-asserted `JailID` (matching by brokerstore request ID or caller-supplied `elicitation_id`), and timeout/disconnect/caller cancellation resolves the waiting caller without leaving stale UI state.
  - **c5:** The new shipped opt-in pack to create at `packs/elicitation-doorway/` (embedded in `packs/embed.go`, `selected_by_default` omitted, contributing `loopholes/elicitation-broker`) is valid, selected-by-default behavior is absent (`packload.EmbeddedSelectedByDefault()` excludes `elicitation-doorway`), the shipped-pack manifest and embed-drift tests pass, and an automated repository check pins zero vendor or service names across the core elicitation packages.

**Tests first.** Add doorway handler tests in the new package to create at `internal/elicitbroker/` before wiring the daemon: accept/decline/cancel/timeout, missing-preamble refusal, identity-scoped DELETE (by request ID and `elicitation_id`), concurrency/rate limits (`429`), URL default-off (`403`) and user-scope opt-in, and missing/invalid caller tokens through the HTTP adapter. Add `internal/launchservice/`, `internal/cli/run/`, `internal/config/`, `internal/packload/`, and `packs/` tests that fail if `elicitation-doorway` is selected by default, if `launchservice.AdmitDoorway` admits `elicitation-broker` without `elicitation-doorway` selected, if workspace config can set `allow_jail_client_url`, or if `packs/embed.go` / `internal/cli/config_ref.txt` drifts.

**Change.**
1. Create the new package `internal/elicitbroker/` around `brokerstore.Store` (`FileElicitation`, `ElicitationOutcome`, `CancelElicitation`), reading host-asserted `JailID`/`Service` from `svcendpoint.ReadPreamble` (matching `internal/httpauthproxy/daemon.go`'s `preambleListener`/`preambleConn`), accepting host-supplied `--socket` and `--workspace`, minting a fresh per-daemon `Start` ID, and checking user-scope `allow_jail_client_url` on URL-mode requests.
2. Register `case "elicitation-broker":` in `internal/internaldaemon/internaldaemon.go` and pass `--workspace <o.Workspace>` from `internal/cli/run/loopholesruntime.go` (matching `http-auth-proxy`). Wire `PlanHostDoorwaysFor` (`internal/cli/run/hostdoorways.go`) to admit and open `elicitation-broker` via `launchservice.AdmitDoorway` + `launchservice.PlanAt` + `startLoopholesMatching` when `elicitation-doorway` is selected and `opens` is true, and export unscoped opened doorway tokens from `HostDoorways.CallerTokens()` (tokens not in `packload.ScopedCallerTokenDaemons(packs)`) to the launched host agent's environment on `yolo host --` (leaving `openai-auth-broker` excluded and keeping `yolo host env` / `yolo host apply` withholding `YOLO_ELICITATION_URL` and minting no `YOLO_SERVICE_ELICITATION_BROKER_TOKEN`).
3. Create the new pack files `packs/elicitation-doorway/pack.toml` (`name = "elicitation-doorway"`, no `selected_by_default`, `[[loophole]] from = "loopholes/elicitation-broker"`, `[[env]]` with `served_by = "elicitation-broker"` and `vars.YOLO_ELICITATION_URL = "http://{listen}"` — omitting `{caller_token}` so manifest validation in `internal/packdecl/contributes.go` passes and `$YOLO_SERVICE_ELICITATION_BROKER_TOKEN` is exported as an unscoped caller token) and `packs/elicitation-doorway/loopholes/elicitation-broker/loophole.toml` (`name = "elicitation-broker"`, `transport = "loopback-tls"`, `lifecycle = "spawned"`, `[host_daemon]` with `publishes = "socket"`, `[jail_daemon]` using `yolo-jaild http-auth-proxy` / `host_cmd` `yolo internal daemon http-auth-proxy-adapter`, `listen = "127.0.0.1:1462"`, `caller_token = true`), and add `all:elicitation-doorway` to `packs/embed.go`.
4. Add user-scope-only `allow_jail_client_url` (boolean, default `false`) to `internal/config/config.go`, `internal/config/workspacescope.go`, `internal/config/schema.go`, `internal/config/workspacescope_test.go`, and `internal/cli/config_ref.txt`.

**Fence.** Stop if the service can be reached without the launch token or `svcendpoint` preamble, a workspace declaration can enable jail-client URL mode, cancellation can target another jail, or satisfying the feature requires naming a vendor/service in core. Do not add `selected_by_default = true` or any unconditional shipped activation entry.

**Commit.** Use `feat(elicitbroker): add opt-in in-jail elicitation doorway`. Because `internal/config/workspacescope.go` is in `.github/CODEOWNERS`, include a `TCB-Audit:` trailer naming the workspace-scope / doorway trust-boundary checks run.

## Order

1. **s1 and s3 (landed):** `s1`'s broker foundation and hardening fixes landed in `764f7d0fb`, `90f22cd9c`, `735a3b790`, and `7c8dd34d0`; `s3`'s host MCP proxy landed in `48e0c9c96`.
2. **s2 (finish read-only browser boundary and history fixes):** its initial read-only projection landed in `41cbb992a`, before the shared `POST /api/decision` layer landed in `baea8185d` and `2f941a20e`. Close `s2`'s remaining `POST /api/decision` elicitation-refusal, history-status, deep-copy, static-guard, and headless-browser test gaps; enabling interactive `/api/elicit` and `/api/elicit-open` remains outside this plan as a separate task with that shared mutation layer in `After`.
3. **s4 follows s1:** `s4` is the remaining new-feature build task. It waits on `s1`, not `s2` or `s3`: the doorway files through the broker and can be implemented independently of browser rendering and remote-MCP transport.
4. Run each task's targeted Verify command and the plan checker before considering its hand-off complete.

## Ships with

- No new vendor dependency. No changelog edit; this repository writes the changelog at release time.
- Existing broker, approval UI and proxy tests remain the regression floor for the landed slices.
- The doorway task ships daemon help/wiring, config-schema coverage, and a generic opt-in pack together; none is useful or safe alone.
