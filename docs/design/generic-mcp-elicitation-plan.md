---
title: "Implementation plan: generic MCP form and URL elicitation"
date: 2026-12-25
status: accepted
stage: DECIDED
planning-actions: none
next: "Finish Task s1's remaining foundation fixes, then build Task s4: add the opt-in host elicitation doorway"
depends-on:
  - generic-mcp-elicitation.md
tags: [plan, mcp, approvals, broker, elicitation, browser, proxy]
summary: "Tree-grounded hand-off for GME-D1 through GME-D11. The initial broker, read-only browser projection, and host MCP proxy slices are landed; Task s1 closes remaining broker/CLI/notifier defects and test gaps, and Task s4 adds the opt-in in-jail elicitation doorway."
---

# Implementation plan: generic MCP form and URL elicitation

**Design:** [`generic-mcp-elicitation.md`](generic-mcp-elicitation.md), including [GME-D1](generic-mcp-elicitation.md#GME-D1) through [GME-D11](generic-mcp-elicitation.md#GME-D11).

**Written against:** `a48f818c19ace00a83266a37e7d55318e413215d`, 2026-12-25. This is a companion plan, not another design. The design wins on behavior; the checked-out tree wins on facts; stop and report rather than bending either one to fit this plan.

## Tree state

| Task | Area | State at this base |
| :--- | :--- | :--- |
| `s1` | Broker, CLI and notifications | Initial foundation landed in `764f7d0fb`, `90f22cd9c`, and `735a3b790` (validators, elicitation lifecycle, distinct toasts, and `yolo approve` flows). Remaining foundation fixes: preserve empty `{}` `ElicitResult.Content` maps across JSON round-trip, skip elicitations in `printTimedOffers`, assert losing `ErrAlreadyDecided` errors in the concurrency test, add `KindElicitationURL` notification fixtures, and align the 15-name vendor guard across all five elicitation source files. |
| `s2` | Read-only browser projection | Landed in `41cbb992a`: elicitation model projection and safe disabled previews are present, with no elicitation POST or host-open route. At that commit, the browser mutation slice (`POST /api/decision`, `view_digest`, nonces, and T14–T21) was still unbuilt, so s2 correctly did **not** claim or depend on reusing code that did not exist. That shared layer subsequently landed in `baea8185d` and `2f941a20e`; neither changes s2's zero-new-mutation-route contract. Interactive `/api/elicit` and `/api/elicit-open` remain a later, separate follow-up behind the [browser trust boundary](approval-experience/browser-trust-boundary.md#6-the-mutation-slice-per-action-binding), not work in this plan. |
| `s3` | Host MCP proxy | Landed in `48e0c9c96`: `internal/mcpproxy` has pure protocol parsing plus an effectful Streamable HTTP/SSE mediator over `brokerstore`. `internal/elicitbroker` does not exist. |
| `s4` | Opt-in client doorway | Remaining: no `internal/elicitbroker`, `allow_jail_client_url` user-scope key, or elicitation doorway pack is present. |

The table is a checkpoint, not permission to overwrite landed behavior. A builder begins the remaining work by checking the cited call sites and tests against the current tree.

## Map

| Path | Task | Purpose |
| :--- | :--- | :--- |
| `internal/brokerstore/`, `internal/cli/`, `internal/approvalnotify/` | `s1` | Schema, URL and answer validation; elicitation state/result lifecycle; CLI and notification surfaces. |
| `internal/approvalqueue/` | `s2` | Read-only elicitation projection and trust-boundary rendering. |
| `internal/mcpproxy/` | `s3` | Host mediation of server-initiated MCP elicitation. |
| `internal/elicitbroker/`, `internal/cli/`, `internal/launchservice/`, `internal/config/`, `packs/` | `s4` | Opt-in cert-pinned doorway, launch wiring, default-off URL policy and pack. |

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
  - **c1:** `internal/approvalqueue/model` projects and sanitizes all elicitation fields through `RequestView`, `Reduce`, and `Published` without changing existing `host_grant` cards or history.
  - **c2:** The web UI renders distinct grant, external-MCP and in-jail cards, disabled typed controls, a persistent non-secret warning, and terminal `yolo approve <id>` guidance using `textContent`-only code with zero password inputs.
  - **c3:** URL cards show the parsed HTTPS origin and full URL as selectable text, provide only client-side Copy URL behavior, and introduce no request-derived anchor or host `systemOpen` call.
  - **c4:** The server stays read-only for elicitation: no `POST /api/elicit` or `POST /api/elicit-open`, and `TestNoMutationRouteExistsAndNoCookieIsEverSet` has no elicitation exemption.
  - **c5:** The Verify command passes, including hostile-fixture, static-rendering, and server-boundary checks.

**State:** landed in `41cbb992a`. At that point, the mutation slice in `browser-trust-boundary.md` [§6](approval-experience/browser-trust-boundary.md#6-the-mutation-slice-per-action-binding) and [§7](approval-experience/browser-trust-boundary.md#7-test-plan) — `POST /api/decision`, `view_digest`, nonces and T14–T21 — was unbuilt, so this read-only task did not depend on or copy it. The later `baea8185d` and `2f941a20e` commits now provide that shared layer. Any future elicitation mutation work must name that layer in `After` and reuse it under BT-D1/BT-D3; it is not part of this task.

**Tests first.** Keep the hostile-fixture and static-sink tests ahead of renderer changes; preserve the existing route-presence assertion as the red fence.

**Change.** Project once into the queue model, then render inert previews with literal classes and `textContent`; never make a request-derived URL navigable.

**Fence.** Stop if browser interaction appears to require an elicitation mutation route, shell dispatch, or weakening token/Origin/Host checks. Split that into a post-mutation-gate item.

**Commit.** A future fix uses a conventional `feat(approvalqueue)` or `fix(approvalqueue)` message and includes the required `TCB-Audit:` trailer.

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
- **Scope:** `internal/elicitbroker/`, `internal/cli/`, `internal/launchservice/`, `internal/config/`, `packs/`
- **Verify:** `go test -short -timeout 120s ./internal/elicitbroker/... ./internal/cli/... ./internal/launchservice/... ./internal/config/... ./internal/packload/...`
- **Criteria:**
  - **c1:** `yolo internal daemon elicitation-broker` serves `POST /v1/elicit` and `DELETE /v1/elicit/<id>` through `internal/svcendpoint` cert-pinned loopback TLS, a 256-bit per-launch token, and `internal/launchservice`; it is inactive unless the generic doorway pack/capability is selected.
  - **c2:** Every filed request derives `provenance: "jail_client"` and `origin_label: "in-jail client"` from host `ConnectionIdentity`, enforces four concurrent pending requests and ten per minute with burst four per jail, and returns `429` for excess.
  - **c3:** Form requests reuse broker validation and reject secret fields with `400`; `jail_client` URL requests return `403` unless the user-scope `allow_jail_client_url = true` opt-in is enabled. No workspace-only input may enable it.
  - **c4:** `DELETE /v1/elicit/<id>` cancels only a pending elicitation owned by the caller's host-asserted jail identity, and timeout/disconnect/caller cancellation resolves the waiting caller without leaving stale UI state.
  - **c5:** The opt-in pack is valid, selected-by-default behavior is absent, the shipped-pack manifest tests pass, and an automated repository check pins zero vendor or service names across the core elicitation packages.

**Tests first.** Add doorway handler tests before wiring the daemon: accept/decline/cancel/timeout, identity-scoped DELETE, concurrency/rate limits, URL default-off and user-scope opt-in, and missing/invalid tokens. Add launchservice and pack-resolution tests that fail if the doorway activates without explicit selection. Add the config and packload test targets named in Verify in the same red pass.

**Change.** Build a small host handler around the existing `brokerstore` filing/decision APIs, derive all identity from `svcendpoint` and never request text, and reuse `internal/launchservice`'s host-notch lifecycle. Add one generic user-selected pack and the user-scope-only config key; keep both absent from effective behavior by default.

**Fence.** Stop if the service can be reached without the launch token, a workspace declaration can enable jail-client URL mode, cancellation can target another jail, or satisfying the feature requires naming a vendor/service in core. Do not add an unconditional shipped activation entry.

**Commit.** Use `feat(elicitbroker): add opt-in in-jail elicitation doorway`. Include a `TCB-Audit:` trailer if a task change enters an owned path.

## Order

1. **s1 (finish remaining foundation fixes) → s2 and s3 (landed):** the initial broker foundation landed in `764f7d0fb`, `90f22cd9c`, and `735a3b790`; finish `s1`'s remaining empty-form result round-trip, `printTimedOffers` exclusion, and regression-test fixes before starting `s4`.
2. **s2 remains read-only:** its original build deliberately did not reuse absent `POST /api/decision` code. The shared mutation layer has since landed, but enabling elicitation submission/opening is outside this plan and must be a separate task with that layer in `After`.
3. **s4 follows s1:** once `s1`'s remaining foundation fixes land, `s4` is the remaining new-feature build task. It waits on `s1`, not `s2` or `s3`: the doorway files through the broker and can be implemented independently of browser rendering and remote-MCP transport.
4. Run each task's targeted Verify command and the plan checker before considering its hand-off complete.

## Ships with

- No new vendor dependency. No changelog edit; this repository writes the changelog at release time.
- Existing broker, approval UI and proxy tests remain the regression floor for the landed slices.
- The doorway task ships daemon help/wiring, config-schema coverage, and a generic opt-in pack together; none is useful or safe alone.
