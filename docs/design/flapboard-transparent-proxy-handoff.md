---
title: "Transparent Flapboard proxy: measured support and remaining integration"
date: 2026-12-21
status: accepted
stage: DECIDED
next: "Complete external Flapboard pack adoption, upstream Flapboard receiver support, fetched-pack acceptance (BACKLOG.md#fetched-pack-acceptance), and real rootless Linux and macOS witnesses"
tags: [design, loopholes, http-proxy, identity, flapboard]
summary: "Local authenticated client delivery and core value_format = \"pair\" valued-grant validation (FBP-D5) are landed; service-neutral project/role binding rulings (OQ-FBP1 through OQ-FBP3) are settled, with external Flapboard pack adoption, upstream receiver support, fetched-pack acceptance, and real-host witnesses remaining open."
vantage:
  status-chip: true
---

# Transparent Flapboard proxy

**Status:** 2026-12-22. Settled (`status: accepted`, `stage: DECIDED`, zero open questions).
Offline CLI compatibility is measured against disposable local endpoints
(`TestFlapboardOrdinaryBearerThroughAuthenticatedAdapter`); generic ordinary-shell projection
(`[http_proxy.client_env]`) is implemented and exercised through the private channel and a real
shell (`TestHTTPProxyClientEnvReachesOrdinaryShellAndAttach`). Service-neutral project/role
binding rulings ([`OQ-FBP1`](#OQ-FBP1)–[`OQ-FBP3`](#OQ-FBP3)) are settled (`559487d01`), and
core `value_format = "pair"` valued-grant validation ([`FBP-D5`](#FBP-D5)) plus offline
concurrent multi-project `{grant.<kind>}` header-isolation tests are landed on `main`
(`fbp1`–`fbp3`: `48e4de7fd`, `e032b3122`, `8be5d8f08`; `Grant.ValueFormat`,
`ValidateGrantValues`, `loopholeRequestsOf`, `userSourcedRequestError`, `requestLoopholeKind`,
`internal/httpauthproxy/proxy_pair_test.go`). External pack adoption, upstream Flapboard
receiver support, fetched-pack acceptance, and real rootless Linux / native macOS witnesses
remain open (tracked in
[`flapboard-transparent-proxy-handoff-plan.md`](flapboard-transparent-proxy-handoff-plan.md)).

> **In short.** Local authenticated client delivery (`[http_proxy.client_env]`,
> `caller_token = true`, host-fenced bearer injection) is built and settled; upstream identity
> replaces the reopened jail-attribution prototype with service-neutral approved
> `(project, role)` bindings that keep Git and Flapboard grants independent.

**Needs your ruling:** None — [OQ-FBP1](#OQ-FBP1), [OQ-FBP2](#OQ-FBP2), and [OQ-FBP3](#OQ-FBP3) are settled in the [Decision Ledger](#decision-ledger).

**Reads with:** [`flapboard-transparent-proxy-handoff-plan.md`](flapboard-transparent-proxy-handoff-plan.md)
(companion build, acceptance, and witness plan),
[`flapboard-auth-loophole-and-setup-scoped-env.md`](flapboard-auth-loophole-and-setup-scoped-env.md)
(Part 1 service-agnostic proxy boundary and Part 2 setup-scoped `[env]`),
[`pack-free-http-proxy.md`](pack-free-http-proxy.md) (user-config `[http_proxy.<name>]` design),
[`loophole-system.md`](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack)
(shipped declarative `[http_proxy]` contract),
[`loophole-grants.md`](../reference/loophole-grants.md) (two-layer grant approval),
[`setup-scoped-env.md`](../reference/setup-scoped-env.md) (shipped setup-scoped env reference),
and [`BACKLOG.md`](../plans/BACKLOG.md#fetched-pack-acceptance) (fetched-pack acceptance follow-up).

---

**Design scope correction:** The owner reopened upstream identity design after the local
transport proof (`330287fb0`). Flapboard should understand approved project/role identities,
not jail machinery. Repository discovery may suggest names, but Git and Flapboard grants remain
independent; Git privileges are not exported in the first version. The earlier jail-metadata
contract below is retained as a transport test model, not the approved project-authority
design. Project/role scope, naming and approval bindings are now settled by
[OQ-FBP1](#OQ-FBP1), [OQ-FBP2](#OQ-FBP2), and [OQ-FBP3](#OQ-FBP3): workspace-scoped grants
carrying paired `<project>:<role>` valued-grant entries named by Flapboard project slug. This
does not reopen ordinary URL/token delivery or authorize policy-engine implementation here.

## Settled behavior

The client uses the same ordinary URL and bearer-token discovery on the host and in a
jail. Host configuration selects the real hub and normal host credential. Jail
configuration selects the local adapter and the local Yolo caller capability. Neither
the upstream credential nor its host path enters the jail. Keep `caller_token = true`.
The client needs no proxy awareness or special token type. Leave `FLAPBOARD_AUTH` unset
(or use `token`); `proxy` intentionally omits Authorization and fails this adapter's gate.

One host integration credential authenticates Yolo to the hub. Existing per-jail local
Yolo capabilities remain; do not provision upstream credentials dynamically per jail.
Replacing Authorization alone conveys no jail identity to the hub.

## What already works

`internal/httpauthproxy` accepts ordinary bearer caller authentication, consumes it at
the local adapter, crosses the authenticated `svcendpoint` front, reads the upstream
token through the host-only fenced-file reader, and injects host-authored metadata.
`ConnectionIdentity` comes from the front's connection preamble, not HTTP headers.

The offline test `TestFlapboardOrdinaryBearerThroughAuthenticatedAdapter` exercises that
whole local chain. It verifies missing/wrong caller capabilities get 401 without reaching
the hub; valid bearer succeeds; spoofed canonical/legacy jail identity is overwritten
and conflicting aliases are stripped; reserved `Yolo-*` and `Proxy-*` headers are stripped; and metadata from an
ordinary authorized client is ignored without rejecting its normal request. Claimed
CLI actor text remains separate from verified host/jail attribution. Its optional
installed-CLI subtest uses a fresh HOME and explicit local URL/token, never inherited
login state. Default and explicit
`token` modes succeed; a wrong token and `proxy` mode fail 401. The installed executable
reported `flapboard dev`; its SHA-256 was
`a626e5ae5e4cd7a92564fd3720da64e845e26d8deb04c39a08aa7677c2320ed8`.

Reproduce with an already installed executable, not an installing launcher:

```sh
YOLO_TEST_FLAPBOARD_BINARY=/absolute/path/to/flapboard \
  go test -race ./internal/httpauthproxy -run TestFlapboardOrdinaryBearer -count=1 -v
```

Without that test-only variable, the synthetic HTTP cases still run and only the external
CLI subtest skips. This proves HTTP/auth composition, not container reachability,
rootless networking, macOS behavior, or universal automatic client configuration.

## Existing configuration hooks and their limit

A user-maintained external pack can enable the generic `[http_proxy]` declaration and
publish `FLAPBOARD_URL = "http://{listen}"` in an env contribution `served_by` its loophole.
For a selected agent's child processes, an ordinary **profile/platform-gated** contribution
can also publish `FLAPBOARD_TOKEN = "{caller_token}"`. For example, with an existing
profile named `chosen-profile`:

```toml
# External pack's pack.toml; illustrative, not an operator migration.
[[env]]
profile = "chosen-profile"
served_by = "flapboard"
jail_only = true
[env.vars]
FLAPBOARD_URL = "http://{listen}"
FLAPBOARD_TOKEN = "{caller_token}"
```

Its loophole must declare `[http_proxy]` with `caller_token = true`, an explicit loopback
`listen`, host-only upstream URL/token-file settings and the normal grants. `{listen}`
resolves the actual launch address, including shared-network port allocation. The
credential fold resolves `{caller_token}` from the launcher-minted capability only when
the named daemon is served and the agent's selection matches. This recipe is limited
to those selected agent environments and their children; it is not a shell-wide export.
Host direct discovery must remain separate. Neither this recipe nor setup-scoped env
should mount or copy a hub credential into a jail.

The inspected installed external pack instead exports only URL and sets
`caller_token = false`. That is not the approved adoption shape and was not changed.
Private `env.bin` belongs to the separate protected HTTP-broker work; it is not a
supported shortcut for this adapter. The separate [pack-free proxy design](pack-free-http-proxy.md)
is implemented for user-scope `[http_proxy.<name>]` URL `env` publication
([`internal/config/httpproxy.go`](../../internal/config/httpproxy.go),
[`internal/cli/run/httpproxyclientenv.go`](../../internal/cli/run/httpproxyclientenv.go)),
but provides no equivalent ordinary client token-name projection.

### Yolo-local ordinary-shell delivery (implemented)

**Implementation decision:** an optional service-owned table in the external loophole's
manifest explicitly names the ordinary client variables. This syntax is delegated
implementation representation, not an owner-quoted schema:

```toml
[http_proxy]
listen = "127.0.0.1:8311"
caller_token = true
[http_proxy.client_env]
url = "FLAPBOARD_URL"
token = "FLAPBOARD_TOKEN"
```

Both names must be valid, distinct environment variable names outside the reserved
`YOLO_` namespace; shell startup/path/identity names such as `PATH`, `BASH_ENV` and
`HOME` are reserved. A listener, caller authentication and at least one declared grant are
required. The launch publishes the pair only when the selected service holds a grant
and actually serves an adapter in a confined runtime. An unselected, ungranted, unserved
or inherited service publishes neither variable. Ordinary direct `yolo host` discovery
is unchanged. This table replaces the corresponding pack env pointer; do not combine
it with duplicate ordinary, private or gated assignments. A service whose caller
capability is profile/platform-scoped cannot opt into shell publication without removing
that conflicting pointer; the existing gates are not widened.

The pair uses the actual allocated loopback address and that adapter's minted/adopted
local capability. Attach recomposition adopts both from the running jail's channel,
never a newly minted token or a newly selected port. No daemon, transport protocol or
credential store was added. The service-owned hydration marks the token private and
keeps it out of public config/session inputs and nested config serialization. Only the
existing private per-entry channel and private entry snapshots carry its resolved value
as an unconditional export on containers. On macos-user, `launchEnv` passes the same
pair through the existing private native session-env delivery. This is explicitly shell-wide local service access, not
protected per-program secrecy; same-UID readable channel records remain an existing
limit. The upstream token and its host path are never used for this projection.

Nested launches do not copy a projected capability through public configuration or
borrow it from the launching shell as a fresh service identity. Inherited service
pointers are omitted from this new projection. A newly served nested adapter must use
its own minted capability and authenticated host front; this mechanism does not make
an outer credential or unavailable host token file available to it.

Revoking a grant stops new publication. Existing processes and private entry snapshots
retain their values, so immediate revocation of a running capability requires retiring
or rotating its serving adapter/front. Editing config alone does not do that. No
credential-selector `all`/static semantics changed.

The production seams are `composePackChannel`, its service-owned
`composeHTTPProxyClientEnv` projection, `userEnvFileBody`'s private channel writer and
`launchEnv`'s private native session environment.
`TestHTTPProxyClientEnvReachesOrdinaryShellAndAttach` drives composition, actual channel
publication, a real bash consumer and running-jail address/token adoption; deleting the
writer call makes it fail. Other source-named tests cover inactive/ungranted/host cases,
public/private/nested leakage, scoped-capability refusal and collision/error cases.
The native regression also drives `Run` into its injected macos-user backend on Linux
and checks the allocated URL/capability pair, with inactive/ungranted controls. This is
source-callsite evidence, not a native Mac or real rootless-network observation.

## Settled service-neutral project and role bindings

This section specifies the settled design boundary for approved `(project, role)` bindings
([OQ-FBP1](#OQ-FBP1), [OQ-FBP2](#OQ-FBP2), [OQ-FBP3](#OQ-FBP3)) without reopening local
transport delivery (`FBP-D1`):

- **Workspace-scoped grants ([OQ-FBP1](#OQ-FBP1)).** One approved `(project, role)` set per
  workspace at the existing two-layer approval gate (`[allow.<pack>]` kind-level `on_request`
  ceiling combined with workspace `[requests.<pack>]` values and per-value `kind=value` gate
  approval rows); `yolo host` keeps direct host auth. Session narrowing can layer on later
  without changing this schema.
- **Paired `<project>:<role>` valued grant ([OQ-FBP2](#OQ-FBP2)).** Bindings are stored as
  paired `<project>:<role>` strings in an existing valued grant (`Valued = true`) and forwarded
  via `{grant.<kind>}` into a pack-configured assertion header — preserving per-project role
  isolation with pair grammar validation (`FBP-D5`) and no core policy engine or map-valued
  grant model.
- **Flapboard project slug ([OQ-FBP3](#OQ-FBP3)).** The `<project>` half names Flapboard's
  project slug (for example `yolo-jail`), keeping approval prompts readable and independent of
  Git host/org layout; local repo discovery may suggest a slug only during request authoring.

### Service-agnostic pair-grammar validation (`FBP-D5`, designer's decision)

To enforce [OQ-FBP2](#OQ-FBP2) without putting Flapboard-specific code in Yolo core
(`FBP-D3`), `[[grants]]` gains one optional generic field (`FBP-D5`, designer's decision,
reversible by the owner):

- **Manifest field (`internal/loopholedecl/grants.go`).** Add `value_format` (`Grant.ValueFormat`,
  allowlisted in `grantKeys`), valid only when `valued = true` (refused on unvalued kinds,
  mirroring `value_noun`). Omitting `value_format` leaves `Grant.ValueFormat == ""` (existing
  unconstrained non-empty string list). When explicitly set in TOML, only `"pair"` (`<left>:<right>`
  entries) is accepted in v1; any other explicit value (including `""` or unknown format names) is
  refused at manifest decode time (fail-closed, matching `parseGrants`'s non-empty string check
  for `value_noun`).
- **Pair grammar and key uniqueness.** Under `value_format = "pair"`, every entry must split
  on a single `:` into two non-empty printable ASCII slug tokens (`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`),
  forbidding whitespace, control characters, commas `,`, extra colons `:`, and header
  separators so `{grant.<kind>}` comma-joining in `expandInjectHeaderValue` is unambiguous and
  injection-free. Duplicate exact pairs and duplicate `<left>` keys with conflicting `<right>`
  values (for example `payments:reader` alongside `payments:writer` in one grant list) are
  refused, giving each granted project slug one deterministic role.
- **Enforcement seams.** Call the pure validator from `loopholedecl` at three boundaries:
  `loopholeRequestsOf` and `userSourcedRequestError` (`internal/config/loopholegrants.go`) so
  `yolo config check`, `yolo check`, and launch reject malformed or conflicting pairs with a
  `yolo request` / `yolo config unset` remedy, and `requestLoopholeKind` (`internal/cli/request.go`)
  so `yolo request` refuses invalid pairs before mutating workspace config. Existing kind-level
  ceiling rules stay unchanged: valued kinds remain `on_request`-only
  (`ValuedKindUnderAlwaysError` refuses `always`), and each concrete `kind=value` row passes
  through `compareLoopholeGrants` (`internal/config/loopholegrantgate.go`) at the approval gate.

### Invariants and ownership

1. **Service-agnostic core (`FBP-D3`).** `internal/httpauthproxy`, `internal/loopholedecl`, and
   `internal/config` carry no Flapboard-specific code, no `packs/flapboard`, and no policy
   engine. Flapboard header names and server authorization semantics live in the external pack
   manifest and Flapboard itself.
2. **Concurrent project/role isolation (`FBP-D4`).** A workspace or launch may hold multiple
   approved `(project, role)` bindings simultaneously (for example `payments:writer` and
   `platform:reader`). The representation binds each role to its own project so roles never
   cross-multiply across projects; separate flat `projects` and `roles` grant lists are rejected.
3. **Git independence and discovery as suggestion only (`FBP-D2`).** Local repository discovery
   may suggest candidate project names during request authoring (`yolo request`), never confer
   authority and never run as a runtime fallback inside `internal/httpauthproxy`. Git grants
   (such as `github-broker`) are not exported to Flapboard in v1, and Flapboard grants never
   widen Git privileges.
4. **Pure decision vs. effectful shell and one-writer ownership (`FBP-D3`).**
   - *Pure decisions:* manifest grant parsing and pair-grammar validation in
     [`internal/loopholedecl/grants.go`](../../internal/loopholedecl/grants.go), two-layer
     ceiling/request resolution in
     [`internal/config/loopholegrants.go`](../../internal/config/loopholegrants.go)
     (`ResolveLoopholeGrants`), approval-row diffing in
     [`internal/config/loopholegrantgate.go`](../../internal/config/loopholegrantgate.go)
     (`compareLoopholeGrants`), and header-value expansion in `expandInjectHeaderValue`
     ([`internal/httpauthproxy/proxy.go`](../../internal/httpauthproxy/proxy.go)) operate strictly
     on declared/resolved grant state with no filesystem or Git probes.
   - *One writer per state:* user config owns the `[allow.<pack>]` ceiling; workspace config owns
     `[requests.<pack>]`; the host proxy (`internal/httpauthproxy`) is the sole writer of upstream
     assertion headers after stripping `Authorization`, `Proxy-*`, `Yolo-*`, configured
     `strip_headers`, and every `inject_headers` target.
5. **Failure paths, degenerate inputs, and forbidden behavior (`FBP-D4`).**
   - *Zero granted bindings:* `Proxy.ServeHTTP` refuses requests with `403` when declared grants
     have no `loopholegrant.Granted` entry (existing `hasAnyGrant` gate in
     [`internal/httpauthproxy/proxy.go`](../../internal/httpauthproxy/proxy.go)); an ungranted or
     pending kind expands `{grant.<kind>}` to `""` and `ServeHTTP` omits the empty header.
   - *Malformed, duplicate, or out-of-ceiling bindings:* malformed, duplicate, or same-key
     conflicting pairs are refused at `yolo request`, `yolo config check`, and launch naming the
     invalid entry and the `yolo request` / `yolo config unset` remedy; out-of-ceiling kinds
     stay `not_allowed` / `Skipped` naming `yolo allow <pack> on_request <kind>`; never silently
     dropped or widened.
   - *Upstream ceiling narrowing (Flapboard-owned):* asserted `(project, role)` bindings ride on
     the named host integration token under an explicit assertion permission (replacing the
     prototype `assert_jail_metadata` flag). Assertions may only narrow that token's own ceiling
     and never grant admin or human-only rights. Ordinary tokens without assertion permission
     ignore the assertion header; malformed, duplicate, or conflicting assertion headers on an
     asserting token return `400`.
   - *Forbidden behavior:* never promote `{workspace_name}` or any directory basename to project
     authority, never read Git state inside `internal/httpauthproxy`, and never forward raw
     jail-supplied `Authorization` or spoofed identity headers upstream.

### Current code seams verified at base

- `loopholedecl.Grant` ([`internal/loopholedecl/grants.go`](../../internal/loopholedecl/grants.go))
  parses boolean, flat string-list (`Valued = true`), and opt-in paired-value
  (`value_format = "pair"`, `Grant.ValueFormat` via `keyValueFormat` in `grantKeys` and
  `parseGrants`) grant kinds, with pure pair-grammar and key-uniqueness validation in
  `ValidateGrantValues` (`pairTokenRE`, landed in `48e4de7fd`).
- `ResolveLoopholeGrants` ([`internal/config/loopholegrants.go`](../../internal/config/loopholegrants.go))
  enforces kind-level `on_request` ceilings (refusing valued kinds under `always` with
  `ValuedKindUnderAlwaysError`) and calls `loopholedecl.ValidateGrantValues` in both
  `loopholeRequestsOf` (`[requests.<pack>.<kind>]`) and `userSourcedRequestError`
  (`[allow.<pack>.<kind>]`); `requestLoopholeKind`
  ([`internal/cli/request.go`](../../internal/cli/request.go)) calls `ValidateGrantValues`
  before mutating workspace config (landed in `e032b3122`, pinned across `yolo request`,
  `yolo config check`, `yolo check`, and the launch gate).
- `compareLoopholeGrants` ([`internal/config/loopholegrantgate.go`](../../internal/config/loopholegrantgate.go))
  is a pure diff function called by `readLoopholeGrantsGate`: it computes and returns a
  `loopholeGrantOutcome` containing the proposed `next` `loopholeGrantRecord` of per-value
  `kind=value` rows and display lines (`block`, `otherSkipped`, `counts`); the approval gate
  prompts with those lines and persists approved records via `loopholeGrantsGate.record` /
  `recordSilently` (`writeLoopholeGrantRecord`) to `<approvals>/<container>.loophole-grants.json`.
- `expandInjectHeaderValue` and `(*Proxy).ServeHTTP`
  ([`internal/httpauthproxy/proxy.go`](../../internal/httpauthproxy/proxy.go)) strip incoming
  auth, reserved, stripped, and injection-target headers, expand `{grant.<kind>}` as
  comma-joined granted values (and `{grants}` as sorted granted kind names), and omit headers
  whose expanded value is empty. Concurrent multi-project `{grant.<kind>}` header isolation,
  spoofed-header/alias stripping, ungranted/pending omission, and unrelated Git/broker grant
  independence are pinned offline in
  [`internal/httpauthproxy/proxy_pair_test.go`](../../internal/httpauthproxy/proxy_pair_test.go)
  (landed in `8be5d8f08`).
- Under [OQ-FBP1](#OQ-FBP1), [OQ-FBP2](#OQ-FBP2), and [`FBP-D5`](#FBP-D5), core reuses existing
  valued grants and `{grant.<kind>}` expansion with opt-in `value_format = "pair"` grammar
  validation; no map-valued grant kind or per-request policy engine was added to core.

<a id="agreed-upstream-metadata-v1-not-implemented-upstream"></a>

## Earlier attribution prototype (reopened)

Flapboard accepted this narrower attribution contract. These are external configuration
and receiver semantics, not Flapboard-specific behavior in Yolo core. The offline fake
hub models the agreement; a passing test does not establish a shipped server feature.

| Field | Contract |
| :--- | :--- |
| `X-Flapboard-Jail-ID` | Canonical jail identity header, required when any jail metadata is used; 1–128 characters from `[A-Za-z0-9._:-]`. Yolo injects `{jail_id}` from the authenticated host front's connection preamble. |
| `X-Flapboard-Workspace-Name` | Optional display-only, untrusted label; at most 128 printable characters, no controls. It grants no authority. The first recipe omits it so arbitrary workspace basenames cannot violate the receiver limit. |
| `X-Yolo-Jail-ID`, `X-Yolo-Workspace-Name` | Accepted legacy aliases. Canonical/alias disagreement or duplicate metadata headers is a 400 for an assertion-authorized token. |
| `host_id` | The authenticated named token's name, not a supplied header, actor, IP address or workspace label. |

Recommended external loophole recipe, alongside `caller_token = true` and the ordinary
local URL/caller-capability client projection:

```toml
[http_proxy]
listen = "127.0.0.1:8311"
caller_token = true
strip_headers = ["X-Yolo-Jail-ID", "X-Yolo-Workspace-Name", "X-Yolo-Workspace", "X-Flapboard-Workspace-Name"]

[http_proxy.inject_headers]
X-Flapboard-Jail-ID = "{jail_id}"
```

The canonical injection target is always stripped before host injection. Explicit alias
stripping prevents a jail-supplied alias from conflicting with the trusted canonical
value. The optional canonical label is also stripped in this minimal recipe. Do not
send `X-Yolo-Workspace` or any full host workspace path. Do not inject `X-Actor` as a
verified host identity: actor remains a claimed CLI actor, separately subject to the
hub's existing actor/project restrictions.

The host proxy strips incoming Authorization, `Proxy-*`, `Yolo-*`, configured strip
headers and every configured injection target before injecting its host bearer and
jail identity. Arbitrary `X-Yolo-*` headers are not automatically removed; the explicit
list matters. Tests exercise both canonical and legacy jail-ID injection with conflicting
incoming aliases, and assert that full paths/optional label claims do not reach the hub.

### Receiver authority and errors

The existing named host integration token gains an explicit `assert_jail_metadata` flag.
It authenticates one host authority; there is no per-jail upstream token lifecycle and
no additional credential merely to carry metadata. Recommend the existing named
integration token rather than a broad admin token. The deployment credential choice
remains the owner's; no config edit or deployment is authorized by this agreement.
Host compromise or disclosure of that token defeats its assertion authority.

- Missing/wrong bearer: 401 under ordinary authentication.
- Ordinary/project token without assertion permission: ignore jail metadata, including
  malformed claims, and process the normally authorized request without verified jail
  identity. Metadata alone is not a reason to reject that caller.
- Assertion-authorized token with no metadata at all: accept with no jail identity.
- Assertion-authorized token with partial, malformed, duplicate or conflicting metadata:
  400. A label without a jail ID is partial metadata. Never promote it to trusted identity.
- Valid assertion-authorized metadata: attribute the authenticated token name plus jail ID.
  No launch/session ID is needed in v1; this is jail attribution.

Host+jail attribution is for audit, API and UI presentation only. It grants no project
permission or human rights. The optional workspace label and claimed actor remain
separate from that verified attribution. Preserve existing project-bound token limits
and human-only gates; do not derive `X-Scope-Project` authorization from a basename.

## External handoff and acceptance

Flapboard maintainers own upstream implementation of the settled project/role assertion
permission, header parsing, and audit/API/UI projection, plus external pack adoption.
[OQ-FBP1](#OQ-FBP1), [OQ-FBP2](#OQ-FBP2), and [OQ-FBP3](#OQ-FBP3) are settled (`559487d01`);
upstream receiver support and external pack adoption are not yet established as implemented.
The inspected installed source previously had `TrustActorHeader` and project-bound tokens,
without a per-token assertion contract; that global flag or bearer replacement alone does not
establish verified identity.

Follow [`flapboard-transparent-proxy-handoff-plan.md`](flapboard-transparent-proxy-handoff-plan.md)
for the bounded build, adoption, and verification hand-off:

- **Yolo core build (`FBP-D5`, landed):** `value_format = "pair"` schema and
  `ValidateGrantValues` in `internal/loopholedecl` (`fbp1`, `48e4de7fd`), config/launch/CLI
  validation in `internal/config` and `internal/cli` (`fbp2`, `e032b3122`), and offline tests
  in `internal/httpauthproxy/proxy_pair_test.go` proving concurrent multi-project isolation
  (`payments:writer,platform:reader` with no cross-project role mixing), spoofed-header/alias
  stripping, ungranted/pending omission, and zero Git/broker grant coupling (`fbp3`,
  `8be5d8f08`) are landed on `main`.
- **External pack and upstream receiver (open):** update the external Flapboard pack manifest to
  declare a valued pair grant and inject `{grant.<kind>}`, implement ceiling-narrowing assertion
  checks in Flapboard, and verify end-to-end against a real or contract-matched Flapboard
  endpoint. Fetched-pack delivery checks in
  [`BACKLOG.md`](../plans/BACKLOG.md#fetched-pack-acceptance) remain independent of upstream
  identity rollout.
- **Real-host witnesses (open):** run rootless Linux Podman
  (`podman info --format '{{.Host.Security.Rootless}}'`) and native macOS `seatbelt-self`
  witnesses outside nested containers.

The test-only receiver model covers canonical and legacy aliases, disagreement,
duplicates, jail-ID bounds, optional-label bounds/controls, partial/absent metadata,
ordinary-token ignore behavior and missing/wrong bearer. The actual installed ordinary
CLI is exercised offline through the authenticated adapter/front/host proxy against
that model with both accepted jail-ID spellings. It needs no new proxy-aware mode.
Yolo's generic ordinary-shell projection and core pair-grammar validation (`FBP-D5`) are
implemented; upstream Flapboard implementation, external pack adoption, fetched-pack
acceptance, and real-host witnesses remain open. No deployed end-to-end claim.

## Decision Ledger

[`OQ-FBP1`](#OQ-FBP1)–[`OQ-FBP3`](#OQ-FBP3) record the settled rulings recorded in `559487d01`. All `FBP-D*` rows below
record implemented/delegated behavior or **designer's decisions** (reversible by the owner);
none is presented as an unquoted owner ruling.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-FBP1"></a>[`OQ-FBP1`](#OQ-FBP1) | **A — Workspace-scoped grants.** One approved `(project, role)` set per workspace at the existing two-layer workspace approval gate (`[allow.<pack>]` + `[requests.<pack>]`); `yolo host` keeps direct host auth; session narrowing can layer on later. | 2026-12-17 | [Settled service-neutral project and role bindings](#settled-service-neutral-project-and-role-bindings) | Partial — core pair validation & two-layer workspace gate checks landed (`fbp1`–`fbp3`: `48e4de7fd`, `e032b3122`, `8be5d8f08`); external pack adoption, upstream receiver & real-host witnesses open |
| <a id="OQ-FBP2"></a>[`OQ-FBP2`](#OQ-FBP2) | **A — Paired `<project>:<role>` valued grant.** Store `<project>:<role>` pairs in a valued grant and inject `{grant.<kind>}` into a pack header, preserving per-project role isolation without adding a policy engine or map-valued grant model in core. | 2026-12-17 | [Settled service-neutral project and role bindings](#settled-service-neutral-project-and-role-bindings) | Partial — core `value_format = "pair"` validation & offline `{grant.<kind>}` header-isolation tests landed (`fbp1`–`fbp3`: `48e4de7fd`, `e032b3122`, `8be5d8f08`); external pack adoption & upstream receiver open |
| <a id="OQ-FBP3"></a>[`OQ-FBP3`](#OQ-FBP3) | **A — Flapboard project slug.** Bindings name Flapboard's project slug (e.g. `yolo-jail`); repo discovery suggests a name only during request authoring, keeping Flapboard identity independent of Git host/org layout. | 2026-12-17 | [Settled service-neutral project and role bindings](#settled-service-neutral-project-and-role-bindings) | Partial — core slug-pair grammar validation (`pairTokenRE`, `ValidateGrantValues`) landed (`fbp1`–`fbp2`: `48e4de7fd`, `e032b3122`); external pack adoption, upstream receiver & real-host witnesses open |
| <a id="FBP-D1"></a>`FBP-D1` | **Delegated implementation decision (reversible by owner):** Keep ordinary local URL and bearer-capability delivery (`caller_token = true`, one host integration credential, optional `[http_proxy.client_env]` projected through the private per-entry channel and native `launchEnv`). Do not mint per-jail upstream tokens or reopen local transport delivery. | 2026-12-14 | [Settled behavior](#settled-behavior), [Yolo-local ordinary-shell delivery (implemented)](#yolo-local-ordinary-shell-delivery-implemented) | Yes |
| <a id="FBP-D2"></a>`FBP-D2` | **Reopened scope boundary (`330287fb0`, reversible by owner):** Replace the jail-attribution target with approved project/role identities while keeping Git and Flapboard grants strictly independent; repository discovery may suggest request names, never confer authority, and Git privileges are not exported in v1. | 2026-12-14 | [Design scope correction](#transparent-flapboard-proxy), [Invariants and ownership](#invariants-and-ownership) | Partial — core Git/broker grant independence pinned offline (`TestProxyPairGrantIgnoresUnrelatedGrants`, `8be5d8f08`); external pack adoption & upstream receiver open |
| <a id="FBP-D3"></a>`FBP-D3` | **Designer's decision (reversible by owner):** Keep `internal/httpauthproxy`, `internal/loopholedecl`, and `internal/config` service-agnostic and policy-engine-free; keep grant parsing, resolution, gate diffing, and header expansion pure over resolved state with one writer per config/header surface. | 2026-12-16 | [Invariants and ownership](#invariants-and-ownership) | Yes — generic proxy & service-agnostic `value_format = "pair"` validation landed (`fbp1`–`fbp3`: `48e4de7fd`, `e032b3122`, `8be5d8f08`) |
| <a id="FBP-D4"></a>`FBP-D4` | **Designer's decision (reversible by owner):** Require concurrent `(project, role)` bindings to preserve per-project role isolation without cross-project mixing, refuse malformed/duplicate/conflicting entries at validation, treat upstream assertions as strictly ceiling-narrowing (ignored by ordinary tokens, `400` on malformed asserting-token headers), and never derive project authority from `{workspace_name}`. | 2026-12-16 | [Invariants and ownership](#invariants-and-ownership) | Partial — core pair refusal & offline concurrent multi-project isolation landed (`fbp1`–`fbp3`: `48e4de7fd`, `e032b3122`, `8be5d8f08`); upstream ceiling-narrowing receiver & real-host witnesses open |
| <a id="FBP-D5"></a>`FBP-D5` | **Designer's decision (reversible by owner):** Add optional `value_format = "pair"` on valued `[[grants]]` (`Grant.ValueFormat` in `internal/loopholedecl/grants.go`, refused on unvalued kinds and fail-closed on unknown format names), enforcing single-`:` printable ASCII slug tokens (`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`) and rejecting duplicate or same-key conflicting pairs in `loopholeRequestsOf`, `userSourcedRequestError`, and `requestLoopholeKind`. | 2026-12-21 | [Service-agnostic pair-grammar validation](#service-agnostic-pair-grammar-validation-fbp-d5-designers-decision) | Yes — landed (`fbp1`–`fbp3`: `48e4de7fd`, `e032b3122`, `8be5d8f08`; `Grant.ValueFormat`, `ValidateGrantValues`, `loopholeRequestsOf`, `userSourcedRequestError`, `requestLoopholeKind`, `proxy_pair_test.go`) |
