---
title: "Transparent Flapboard proxy: measured support and remaining integration"
date: 2026-12-16
status: draft
stage: DESIGN
next: "Rule OQ-FBP1 (binding scope), OQ-FBP2 (grant and header representation), and OQ-FBP3 (canonical project identifier) with the owner and Flapboard; keep Git grants independent"
tags: [design, loopholes, http-proxy, identity, flapboard]
summary: "Local authenticated client delivery is implemented; service-neutral project/role binding design awaits owner rulings on OQ-FBP1 through OQ-FBP3, replacing the reopened jail-attribution prototype."
vantage:
  status-chip: true
design-audit:
  content-sha256: "54af4002fd519ad2635425d95520daed68d1d47565aa1bd17af8acab0b303cd0"
  open-oqs:
    - OQ-FBP1
    - OQ-FBP2
    - OQ-FBP3
---

# Transparent Flapboard proxy

**Status:** 2026-12-16. Offline CLI compatibility measured against disposable local endpoints
(`TestFlapboardOrdinaryBearerThroughAuthenticatedAdapter`); generic ordinary-shell projection
(`[http_proxy.client_env]`) is implemented and exercised through the private channel and a real
shell (`TestHTTPProxyClientEnvReachesOrdinaryShellAndAttach`). No operator configuration,
deployment, real hub integration probe, credential migration, native Mac run, or rootless-network
witness was performed. External pack adoption and upstream identity support remain unbuilt.

> **In short.** Local authenticated client delivery (`[http_proxy.client_env]`,
> `caller_token = true`, host-fenced bearer injection) is built and settled; upstream identity
> must replace the reopened jail-attribution prototype with service-neutral approved
> `(project, role)` bindings that keep Git and Flapboard grants independent.

**Needs your ruling:** [OQ-FBP1](#OQ-FBP1), [OQ-FBP2](#OQ-FBP2), [OQ-FBP3](#OQ-FBP3).

**Reads with:** [`flapboard-auth-loophole-and-setup-scoped-env.md`](flapboard-auth-loophole-and-setup-scoped-env.md)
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
design. Project/role scope, naming and approval bindings await rulings on
[OQ-FBP1](#OQ-FBP1), [OQ-FBP2](#OQ-FBP2), and [OQ-FBP3](#OQ-FBP3). This does not reopen
ordinary URL/token delivery or authorize policy-engine implementation here.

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

## Proposed service-neutral project and role bindings

This section proposes the design boundary for approved `(project, role)` bindings so the owner
and Flapboard maintainers can settle [OQ-FBP1](#OQ-FBP1), [OQ-FBP2](#OQ-FBP2), and
[OQ-FBP3](#OQ-FBP3) without reopening local transport delivery (`FBP-D1`).

### Invariants and ownership

1. **Service-agnostic core (`FBP-D3`).** `internal/httpauthproxy` and `internal/loopholedecl`
   carry no Flapboard-specific code, no `packs/flapboard`, and no policy engine. Flapboard
   header names and server authorization semantics live in the external pack manifest and
   Flapboard itself.
2. **Concurrent project/role isolation (`FBP-D4`).** A workspace or launch may hold multiple
   approved `(project, role)` bindings simultaneously (for example `payments:writer` and
   `platform:reader`). The representation must bind each role to its own project so roles never
   cross-multiply across projects; separate flat `projects` and `roles` grant lists are rejected.
3. **Git independence and discovery as suggestion only (`FBP-D2`).** Local repository discovery
   may suggest candidate project names during request authoring (`yolo request`), never confer
   authority and never run as a runtime fallback inside `internal/httpauthproxy`. Git grants
   (such as `github-broker`) are not exported to Flapboard in v1, and Flapboard grants never
   widen Git privileges.
4. **Pure decision vs. effectful shell and one-writer ownership (`FBP-D3`).**
   - *Pure decisions:* grant parsing and ceiling intersection in
     [`internal/loopholedecl/grants.go`](../../internal/loopholedecl/grants.go) and header-value
     expansion in `expandInjectHeaderValue`
     ([`internal/httpauthproxy/proxy.go`](../../internal/httpauthproxy/proxy.go)) operate strictly
     on resolved `loopholegrant.Block` state with no filesystem or Git probes.
   - *One writer per state:* user config owns the `[allow.<pack>]` ceiling; workspace config owns
     `[requests.<pack>]`; the host proxy (`internal/httpauthproxy`) is the sole writer of upstream
     assertion headers after stripping `Authorization`, `Proxy-*`, `Yolo-*`, configured
     `strip_headers`, and every `inject_headers` target.
5. **Failure paths, degenerate inputs, and forbidden behavior (`FBP-D4`).**
   - *Zero granted bindings:* `Proxy.ServeHTTP` refuses requests with `403` when declared grants
     have no `loopholegrant.Granted` entry (existing `hasAnyGrant` gate in
     [`internal/httpauthproxy/proxy.go`](../../internal/httpauthproxy/proxy.go)).
   - *Malformed, duplicate, or out-of-ceiling bindings:* refused at `yolo config check` and launch
     naming the invalid entry and the `yolo request` / `yolo allow` remedy; never silently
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
  currently parses boolean and flat string-list (`Valued = true`) grant kinds.
- `expandInjectHeaderValue`
  ([`internal/httpauthproxy/proxy.go`](../../internal/httpauthproxy/proxy.go)) already expands
  `{grant.<kind>}` as comma-joined granted values (and `{grants}` as sorted granted kind names)
  after stripping all incoming auth, reserved, stripped, and injection-target headers.
- Which core change (if any) is needed depends on [OQ-FBP1](#OQ-FBP1) and
  [OQ-FBP2](#OQ-FBP2): Option A of [OQ-FBP2](#OQ-FBP2) reuses valued grants and `{grant.<kind>}`
  with pair grammar validation, whereas Option B adds a first-class map-valued grant kind.

### Open Questions

1. <a id="OQ-FBP1"></a>💬 **OQ-FBP1: At what scope should approved `(project, role)` bindings be granted?**

   You work in `~/code/payments` with an interactive build jail and a triage run. You start both
   confined launches under your `[allow.<pack>]` ceiling. Today, loophole grants apply
   workspace-wide, so every launch there shares one grant set. Choosing a finer scope trades
   approval simplicity against giving concurrent sessions different Flapboard roles.

   - **A: Workspace-scoped grants.** One approved `(project, role)` set per workspace at the
     existing gate; `yolo host` keeps direct host auth.
   - **B: Workspace ceiling with per-session narrowing.** The workspace holds the ceiling; a
     launch narrows to a strict subset without re-prompting.
   - **C: Setup-scoped grants.** Separate `(project, role)` grants approved per setup or
     confinement class.

   <!-- vantage: question id=OQ-FBP1 leaning="A (Workspace-scoped grants): reuses the existing two-layer workspace approval gate without adding session-narrowing flags or a per-setup grant store; session narrowing can layer on later." -->

   _Leaning:_ A (Workspace-scoped grants): reuses the existing two-layer workspace approval gate
   without adding session-narrowing flags or a per-setup grant store; session narrowing can layer
   on later.

   **Answer:**
   > _(empty: fill in when decided)_

2. <a id="OQ-FBP2"></a>💬 **OQ-FBP2: How should Yolo store and forward `(project, role)` bindings?**

   You maintain a workspace needing concurrent `payments:writer` and `platform:reader` access.
   You configure those approvals so the host proxy forwards them upstream. Today,
   `loopholedecl.Grant` stores flat string lists that `httpauthproxy` joins via `{grant.<kind>}`
   into one header. Keeping roles bound to each project leaves a choice of grant schema and
   proxy enforcement.

   - **A: Paired `<project>:<role>` valued grant.** Store pairs in a valued grant and inject
     `{grant.<kind>}` into a pack header; no core policy engine.
   - **B: First-class map-valued grant.** Add a typed `project = role` grant kind to
     `loopholedecl` with structured header output in `httpauthproxy`.
   - **C: Per-request proxy enforcement.** Match each request's target project against host
     bindings in `httpauthproxy` before forwarding one pair.

   <!-- vantage: question id=OQ-FBP2 leaning="A (Paired <project>:<role> valued grant): preserves per-project role isolation using existing valued grants and {grant.<kind>} injection without adding a policy engine or new grant value model in core." -->

   _Leaning:_ A (Paired `<project>:<role>` valued grant): preserves per-project role isolation
   using existing valued grants and `{grant.<kind>}` injection without adding a policy engine or
   new grant value model in core.

   **Answer:**
   > _(empty: fill in when decided)_

3. <a id="OQ-FBP3"></a>💬 **OQ-FBP3: What canonical project identifier should approved bindings name?**

   You have `~/code/yolo-jail` with a matching Flapboard project. You run `yolo request` for
   Flapboard bindings while keeping Git grants independent. Today, repo discovery can suggest a
   name, but no canonical project key is agreed. Choosing the format trades gate readability
   against rename and cross-org safety.

   - **A: Flapboard project slug.** Bindings name Flapboard's slug (e.g., `yolo-jail`); repo
     discovery suggests a name only during request authoring.
   - **B: Repository-qualified `owner/repo` key.** Bindings use normalized `owner/repo` keys so
     multi-org projects never collide on short names.
   - **C: Opaque Flapboard project ID.** Bindings carry Flapboard's immutable UUID/ULID,
     surviving renames but harder to read at the gate.

   <!-- vantage: question id=OQ-FBP3 leaning="A (Flapboard project slug): stays readable at the approval gate, matches Flapboard's existing project tokens, and keeps Flapboard identity independent of Git host/org layout." -->

   _Leaning:_ A (Flapboard project slug): stays readable at the approval gate, matches
   Flapboard's existing project tokens, and keeps Flapboard identity independent of Git host/org
   layout.

   **Answer:**
   > _(empty: fill in when decided)_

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
permission, header parsing, and audit/API/UI projection, plus external pack adoption. Those
changes wait on rulings for [OQ-FBP1](#OQ-FBP1), [OQ-FBP2](#OQ-FBP2), and
[OQ-FBP3](#OQ-FBP3) and are not established as implemented. The inspected installed source
previously had `TrustActorHeader` and project-bound tokens, without a per-token assertion
contract; that global flag or bearer replacement alone does not establish verified identity.

What done looks like once [OQ-FBP1](#OQ-FBP1), [OQ-FBP2](#OQ-FBP2), and [OQ-FBP3](#OQ-FBP3) are ruled:

- This document compacts the rulings into the normative specification and Decision Ledger and
  advances to `status: accepted`, `stage: DECIDED`.
- Any Yolo core work implied by [OQ-FBP1](#OQ-FBP1) or [OQ-FBP2](#OQ-FBP2) lands as a bounded
  build item with offline tests proving concurrent multi-project isolation (no cross-project role
  mixing), spoofed-header stripping, and zero Git-grant coupling.
- External pack adoption and Flapboard server enforcement verify end-to-end against a real or
  contract-matched Flapboard endpoint; fetched-pack delivery checks in
  [`BACKLOG.md`](../plans/BACKLOG.md#fetched-pack-acceptance) remain independent of the identity
  ruling.

The test-only receiver model covers canonical and legacy aliases, disagreement,
duplicates, jail-ID bounds, optional-label bounds/controls, partial/absent metadata,
ordinary-token ignore behavior and missing/wrong bearer. The actual installed ordinary
CLI is exercised offline through the authenticated adapter/front/host proxy against
that model with both accepted jail-ID spellings. It needs no new proxy-aware mode.
Yolo's generic ordinary-shell projection is implemented; upstream implementation and
external pack adoption remain separate dependencies. No deployed end-to-end claim.

## Decision Ledger

All `FBP-D*` rows below record implemented/delegated behavior or **designer's decisions**
(reversible by the owner); none is presented as an unquoted owner ruling.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="FBP-D1"></a>`FBP-D1` | **Delegated implementation decision (reversible by owner):** Keep ordinary local URL and bearer-capability delivery (`caller_token = true`, one host integration credential, optional `[http_proxy.client_env]` projected through the private per-entry channel and native `launchEnv`). Do not mint per-jail upstream tokens or reopen local transport delivery. | 2026-12-14 | [Settled behavior](#settled-behavior), [Yolo-local ordinary-shell delivery (implemented)](#yolo-local-ordinary-shell-delivery-implemented) | Yes |
| <a id="FBP-D2"></a>`FBP-D2` | **Reopened scope boundary (`330287fb0`, reversible by owner):** Replace the jail-attribution target with approved project/role identities while keeping Git and Flapboard grants strictly independent; repository discovery may suggest request names, never confer authority, and Git privileges are not exported in v1. | 2026-12-14 | [Design scope correction](#transparent-flapboard-proxy), [Invariants and ownership](#invariants-and-ownership) | Pending [OQ-FBP1](#OQ-FBP1), [OQ-FBP2](#OQ-FBP2), [OQ-FBP3](#OQ-FBP3) |
| <a id="FBP-D3"></a>`FBP-D3` | **Designer's decision (reversible by owner):** Keep `internal/httpauthproxy` and `internal/loopholedecl` service-agnostic and policy-engine-free; keep grant resolution and header expansion pure over resolved `loopholegrant.Block` state with one writer per config/header surface. | 2026-12-16 | [Invariants and ownership](#invariants-and-ownership) | Partial (generic proxy built; binding seam waits on [OQ-FBP2](#OQ-FBP2)) |
| <a id="FBP-D4"></a>`FBP-D4` | **Designer's decision (reversible by owner):** Require concurrent `(project, role)` bindings to preserve per-project role isolation without cross-project mixing, refuse malformed/duplicate/out-of-ceiling entries at validation, treat upstream assertions as strictly ceiling-narrowing (ignored by ordinary tokens, `400` on malformed asserting-token headers), and never derive project authority from `{workspace_name}`. | 2026-12-16 | [Invariants and ownership](#invariants-and-ownership) | Pending [OQ-FBP1](#OQ-FBP1), [OQ-FBP2](#OQ-FBP2), [OQ-FBP3](#OQ-FBP3) |
