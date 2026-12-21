---
title: "Transparent Flapboard proxy: paired-grant validation and adoption plan"
date: 2026-12-21
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Tasks fbp1..fbp4 (value_format = \"pair\" valued-grant validation in core and companion-plan reconciliation), then complete external Flapboard pack adoption and real rootless Linux and macOS witnesses"
depends-on:
  - flapboard-transparent-proxy-handoff.md
tags: [plan, loopholes, http-proxy, identity, flapboard]
summary: "Accepted build hand-off for the settled OQ-FBP1–OQ-FBP3 project/role binding design: service-agnostic value_format = \"pair\" valued-grant validation in core (fbp1–fbp3), stale companion-plan Task 7 reconciliation (fbp4), and external-pack/real-host witness tracking."
---

# Transparent Flapboard proxy: paired-grant validation and adoption plan

**Status:** 2026-12-21. Accepted implementation plan for [`flapboard-transparent-proxy-handoff.md`](flapboard-transparent-proxy-handoff.md) (`status: accepted`, `stage: DECIDED`, zero open questions). Local authenticated client delivery (`[http_proxy.client_env]`, `composeHTTPProxyClientEnv`, `TestHTTPProxyClientEnvReachesOrdinaryShellAndAttach`) and offline Flapboard ordinary-bearer transport verification (`TestFlapboardOrdinaryBearerThroughAuthenticatedAdapter`) are landed on `main`. Service-neutral project/role binding rulings ([`OQ-FBP1`](flapboard-transparent-proxy-handoff.md#OQ-FBP1)–[`OQ-FBP3`](flapboard-transparent-proxy-handoff.md#OQ-FBP3)) are settled (`559487d01`). Core `value_format = "pair"` valued-grant validation ([`FBP-D5`](flapboard-transparent-proxy-handoff.md#FBP-D5)), external pack adoption, upstream Flapboard receiver support, fetched-pack acceptance, and real rootless Linux / native macOS witnesses remain unbuilt.

The [design handoff](flapboard-transparent-proxy-handoff.md) owns behavior ([`OQ-FBP1`](flapboard-transparent-proxy-handoff.md#OQ-FBP1)–[`OQ-FBP3`](flapboard-transparent-proxy-handoff.md#OQ-FBP3) settled in `559487d01`; `FBP-D1`–`FBP-D5` delegated/designer's decisions reversible by the owner). See [`flapboard-auth-loophole-and-setup-scoped-env-plan.md`](flapboard-auth-loophole-and-setup-scoped-env-plan.md) for the already-landed setup-scoped `[env]` implementation map and witness tracking (note: that plan's front matter, `**Status:**`, and Task 7 still carry stale pre-`559487d01` blocked / *"Do not start"* wording for [`OQ-FBP1`](flapboard-transparent-proxy-handoff.md#OQ-FBP1)–[`OQ-FBP3`](flapboard-transparent-proxy-handoff.md#OQ-FBP3), which this plan supersedes; Task `fbp4` reconciles that stale text).

## Map

| Area | Files | Key verified symbols |
| :--- | :--- | :--- |
| Manifest grant schema | [`internal/loopholedecl/grants.go`](../../internal/loopholedecl/grants.go), [`internal/loopholedecl/grants_test.go`](../../internal/loopholedecl/grants_test.go) | `Grant`, `grantKeys`, `parseGrants`, `parseAccess`, `loopholeGrantKindRE` |
| Two-layer grant resolution & validation | [`internal/config/loopholegrants.go`](../../internal/config/loopholegrants.go) | `ResolveLoopholeGrants`, `loopholeCeilingOf`, `loopholeRequestsOf`, `userSourcedRequestError`, `withUserSourcedRequests`, `ValuedKindUnderAlwaysError`, `validateLoopholeGrantsWithMemo`, `LoopholeRequestAdmitted`, `skippedLoopholeRequestMessage` |
| Approval gate & grant records | [`internal/config/loopholegrantgate.go`](../../internal/config/loopholegrantgate.go) | `WithLoopholeGrants`, `LoopholeGrantSource.rows`, `compareLoopholeGrants`, `readLoopholeGrantsGate`, `loopholeGrantsGate.record`, `writeLoopholeGrantRecord`, `LoopholeGrantStandings` |
| Runtime grant block & refusals | [`internal/loopholegrant/file.go`](../../internal/loopholegrant/file.go), [`internal/loopholegrant/snapshot.go`](../../internal/loopholegrant/snapshot.go), [`internal/loopholegrant/refusal.go`](../../internal/loopholegrant/refusal.go) | `Block`, `Kind`, `Standing` (`Granted`, `Pending`, `Requestable`, `NotAllowed`), `Snapshot`, `Refusal` |
| CLI request & allow writers | [`internal/cli/request.go`](../../internal/cli/request.go), [`internal/cli/allow.go`](../../internal/cli/allow.go) | `requestLoopholeKind`, `requestAppendValues`, `loopholeRequestWritten`, `findGrantDeclaringPack`, `allowLoopholeKindRefusal` |
| Generic HTTP auth proxy & offline Flapboard tests | [`internal/httpauthproxy/proxy.go`](../../internal/httpauthproxy/proxy.go), [`internal/httpauthproxy/flapboard_test.go`](../../internal/httpauthproxy/flapboard_test.go), [`internal/httpauthproxy/flapboardcontract_test.go`](../../internal/httpauthproxy/flapboardcontract_test.go), [`internal/loopholedecl/httpproxy.go`](../../internal/loopholedecl/httpproxy.go) | `Policy`, `Proxy`, `NewProxy`, `(*Proxy).ServeHTTP`, `hasAnyGrant`, `copyAllowedRequestHeaders`, `expandInjectHeaderValue`, `sanitizeHeaderValue`, `ConnectionIdentity`, `TestFlapboardOrdinaryBearerThroughAuthenticatedAdapter`, `fakeFlapboardV1Identity` |

## Reuse points

- **One pure validator in `internal/loopholedecl`:** put `value_format` parsing and pair-grammar validation in `internal/loopholedecl/grants.go` (or a sibling file in `internal/loopholedecl`) so manifest decode, `internal/config/loopholegrants.go`, and `internal/cli/request.go` share one exact grammar and duplicate/conflict rule.
- **Existing valued-grant gate and header expansion:** reuse `Valued = true` in `loopholedecl.Grant`, per-value `kind=value` rows diffed by `compareLoopholeGrants` (`internal/config/loopholegrantgate.go`), and `{grant.<kind>}` comma-joining in `expandInjectHeaderValue` (`internal/httpauthproxy/proxy.go`, which already omits empty expanded headers in `ServeHTTP` and strips every `InjectHeaders` target in `NewProxy`).
- **Existing CLI refusal patterns:** reuse `g.ValueNoun` in refusal messages and name the exact next CLI verb (`yolo request`, `yolo allow`, or `yolo config unset`).

## Traps

- **Core stays service-agnostic (`FBP-D3`):** never name Flapboard, project/role header names, or Git-to-Flapboard mapping in `internal/loopholedecl`, `internal/config`, or `internal/httpauthproxy`. The manifest feature is generic `value_format = "pair"`.
- **Two-layer ceiling semantics:** valued kinds are strictly `on_request`-only (`ValuedKindUnderAlwaysError` refuses `always`). `allow.<pack>.<kind> = [...]` is a user-sourced default request (`withUserSourcedRequests`), not a value-level allowlist ceiling; `compareLoopholeGrants` (invoked by `readLoopholeGrantsGate`) computes the per-value `kind=value` `loopholeGrantOutcome` (`next` record + prompt lines), and the gate persists approved rows via `loopholeGrantsGate.record` / `writeLoopholeGrantRecord`. Validate `value_format = "pair"` on both `[requests.<pack>.<kind>]` (`loopholeRequestsOf`) and `[allow.<pack>.<kind>]` (`userSourcedRequestError`).
- **Keep `caller_token = true` (`FBP-D1`):** never relax `caller_token = true` or enable `FLAPBOARD_AUTH=proxy`; ordinary `FLAPBOARD_TOKEN` bearer mode authenticates against the local adapter.
- **Pin production call sites:** tests must fail if validation calls in `loopholeRequestsOf`, `userSourcedRequestError`, or `requestLoopholeKind` are deleted, not merely test the helper in isolation.
- **Nested-jail blindness:** Podman-in-podman runs rootful (`--net=host`, `--userns=host`). Real-host witnesses must run outside nested jails and record `podman info --format '{{.Host.Security.Rootless}}'`.

## Tasks

### Task fbp1: Add `value_format = "pair"` schema and pure pair validator to `internal/loopholedecl`

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/loopholedecl/grants.go`, `internal/loopholedecl/grants_test.go`
- **Verify:** `go test -race -timeout 120s ./internal/loopholedecl -run 'Test.*Grant'`
- **Criteria:**
  - **c1:** `Grant` adds `ValueFormat string` (`keyValueFormat = "value_format"`, allowlisted in `grantKeys`), refused when `valued = false` (mirroring `value_noun`). Omitting `value_format` leaves `Grant.ValueFormat == ""` (existing unconstrained non-empty string list); when explicitly set in TOML, any value other than `"pair"` (including `""` or unknown format names) is refused fail-closed at manifest decode time.
  - **c2:** A pure validator helper (such as `ValidateGrantValues(g Grant, values []string) error`) enforces single-`:` splitting into two non-empty printable ASCII slug tokens (`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`) with no whitespace, control characters, commas, or extra colons.
  - **c3:** Duplicate exact pairs and duplicate `<left>` keys with conflicting `<right>` values (for example `payments:reader` alongside `payments:writer`) are refused, while concurrent distinct keys (`payments:writer`, `platform:reader`) pass.
  - **c4:** Unit tests in `internal/loopholedecl/grants_test.go` cover valid/invalid manifest decodes and pair-grammar edge cases, with zero Flapboard-specific strings in `internal/loopholedecl`.

### Task fbp2: Wire pair-grammar validation into config resolution and `yolo request`

- **After:** fbp1
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/config/loopholegrants.go`, `internal/cli/request.go`, and their unit tests in `internal/config/` and `internal/cli/`
- **Verify:** `go test -race -timeout 120s ./internal/config ./internal/cli -run 'Test.*LoopholeGrant|Test.*Request|Test.*Allow'`
- **Criteria:**
  - **c1:** `loopholeRequestsOf` (`[requests.<pack>.<kind>]`) and `userSourcedRequestError` (`[allow.<pack>.<kind>]`) in `internal/config/loopholegrants.go` call the pure `loopholedecl` validator and refuse malformed, duplicate, or same-key conflicting pairs naming the offending entry and a `yolo request` / `yolo config unset` remedy.
  - **c2:** `requestLoopholeKind` (`internal/cli/request.go`) validates requested values before mutating workspace config, refusing invalid pairs with a `<ValueNoun>` example.
  - **c3:** Existing kind-level ceiling rules remain unchanged (`ValuedKindUnderAlwaysError` refuses `always`; out-of-ceiling kinds stay `not_allowed` / `Skipped` naming `yolo allow <pack> on_request <kind>`).
  - **c4:** Call-site tests prove `yolo config check`, `yolo check`, launch validation, and `yolo request` reject bad pairs and accept concurrent valid pairs (`payments:writer`, `platform:reader`) into `compareLoopholeGrants` `kind=value` rows (failing if the production validation calls are removed).

### Task fbp3: Pin concurrent multi-project `{grant.<kind>}` header isolation in `internal/httpauthproxy`

- **After:** fbp2
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/httpauthproxy/flapboard_test.go` (or a sibling test file in `internal/httpauthproxy/`)
- **Verify:** `go test -race -timeout 120s ./internal/httpauthproxy -run 'TestFlapboard|TestProxy'`
- **Criteria:**
  - **c1:** Offline proxy-chain test exercises a valued pair grant injected via `inject_headers` (`{grant.<kind>}`), proving concurrent multi-project bindings (`payments:writer,platform:reader`) reach upstream intact without cross-project role mixing.
  - **c2:** Spoofed incoming assertion headers and configured `strip_headers` aliases are stripped before host injection.
  - **c3:** Ungranted or pending pair grants expand to `""` and omit the assertion header, while zero granted kinds return `403` via `hasAnyGrant`.
  - **c4:** Unrelated Git / broker grants neither leak into nor widen the HTTP proxy's injected header.

### Task fbp4: Reconcile stale Task 7 hold in the setup-scoped env companion plan

- **After:** fbp3
- **Seat:** design
- **Waits on questions:** none
- **Scope:** `docs/design/flapboard-auth-loophole-and-setup-scoped-env-plan.md`, `docs/design/flapboard-transparent-proxy-handoff.md`, `docs/design/flapboard-auth-loophole-and-setup-scoped-env.md`
- **Verify:** `./scripts/vantage-check.sh check --strict docs/design/flapboard-auth-loophole-and-setup-scoped-env-plan.md docs/design/flapboard-auth-loophole-and-setup-scoped-env.md docs/design/flapboard-transparent-proxy-handoff.md docs/design/flapboard-transparent-proxy-handoff-plan.md`
- **Criteria:**
  - **c1:** Remove the stale pre-`559487d01` blocked / *"Do not start"* wording for [`OQ-FBP1`](flapboard-transparent-proxy-handoff.md#OQ-FBP1)–[`OQ-FBP3`](flapboard-transparent-proxy-handoff.md#OQ-FBP3) from front matter `next:`, `**Status:**`, and Task 7 of [`flapboard-auth-loophole-and-setup-scoped-env-plan.md`](flapboard-auth-loophole-and-setup-scoped-env-plan.md), pointing to the landed `fbp1`–`fbp3` core build and external handoff below.
  - **c2:** Update [`FBP-D5`](flapboard-transparent-proxy-handoff.md#FBP-D5) and [`OQ-FBP1`](flapboard-transparent-proxy-handoff.md#OQ-FBP1)–[`OQ-FBP3`](flapboard-transparent-proxy-handoff.md#OQ-FBP3) `Built` rows in [`flapboard-transparent-proxy-handoff.md`](flapboard-transparent-proxy-handoff.md#decision-ledger) truthfully to record the landed core validation (`fbp1`–`fbp3`) while keeping external pack adoption, upstream receiver, and real-host witnesses honestly marked open.
  - **c3:** Remove the temporary supersession note in [`flapboard-auth-loophole-and-setup-scoped-env.md` §6](flapboard-auth-loophole-and-setup-scoped-env.md#6-implementation-hand-off) once [`flapboard-auth-loophole-and-setup-scoped-env-plan.md`](flapboard-auth-loophole-and-setup-scoped-env-plan.md) is reconciled, and pass strict Vantage checks on all four documents.

## External handoff and real-host witnesses (outside yolo-jail core)

These items depend on external repositories or real non-nested hosts and are tracked outside `## Tasks`:

1. **External Flapboard pack adoption (`SSE-D1`, `FBP-D3`):** update the external Flapboard pack manifest to declare a valued pair grant (`valued = true`, `value_format = "pair"`) and inject `{grant.<kind>}` into the agreed Flapboard assertion header, keeping `caller_token = true` and `[http_proxy.client_env]`.
2. **Upstream Flapboard receiver:** Flapboard maintainers implement ceiling-narrowing `(project, role)` assertion verification (replacing `assert_jail_metadata`: ignored on ordinary tokens, `400` on malformed/duplicate/conflicting assertion headers on asserting tokens, never granting admin or human-only rights).
3. **Fetched-pack acceptance:** execute [`BACKLOG.md#fetched-pack-acceptance`](../plans/BACKLOG.md#fetched-pack-acceptance) against a published, pinned external pack without a local clone, host CLI, legacy overrides, or real credentials (independent of upstream identity rollout).
4. **Real-host witnesses (owed outside nested jail):** verify `[http_proxy.client_env]` loopback-TLS reachability, `{grant.<kind>}` pair header injection, and setup-scoped `[env]` isolation on a real rootless Linux Podman host (reporting `podman info --format '{{.Host.Security.Rootless}}'` and `'{{.Host.RootlessNetworkCmd}}'`) and on native macOS under `seatbelt-self`.
