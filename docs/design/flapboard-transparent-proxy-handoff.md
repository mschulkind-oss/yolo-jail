---
title: "Transparent Flapboard proxy: measured support and remaining integration"
status: in-review
stage: DESIGN
next: "Settle approved project and role bindings with the owner and Flapboard; keep Git grants independent"
summary: "Local authenticated client delivery is implemented; service-neutral project representation is being designed, replacing the earlier jail-attribution target."
---

# Transparent Flapboard proxy

**Design scope correction:** The owner reopened upstream identity design after the local
transport proof. Flapboard should understand approved project/role identities, not jail
machinery. Repository discovery may suggest names, but Git and Flapboard grants remain
independent; Git privileges are not exported in the first version. The earlier jail-metadata
contract below is retained as a transport test model, not the approved project-authority
design. Project/role scope, naming and approval bindings remain under discussion. This does
not reopen ordinary URL/token delivery or authorize policy-engine implementation here.

**Status:** Offline CLI compatibility measured against disposable local endpoints. No
operator configuration, deployment, real hub integration probe, or credential migration
was performed. Generic ordinary-shell projection is implemented and exercised through
the private channel and a real shell; external pack adoption is not complete. The fake
hub checks the agreed upstream contract; it does not establish Flapboard server support.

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
supported shortcut for this adapter. The separate [pack-free proxy design](pack-free-http-proxy.md) proposes URL `env`
publication but no equivalent ordinary client token-name projection; it is not implemented
in this lane's base tree.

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

Flapboard maintainers own implementation of the named-token assertion flag, metadata
parsing and audit/API/UI projection, plus external pack adoption. Those changes are
agreed but not established as implemented. The inspected installed source previously
had `TrustActorHeader` and project-bound tokens, without this per-token jail attribution
contract; that global flag or bearer replacement alone does not establish jail identity.

The test-only receiver model covers canonical and legacy aliases, disagreement,
duplicates, jail-ID bounds, optional-label bounds/controls, partial/absent metadata,
ordinary-token ignore behavior and missing/wrong bearer. The actual installed ordinary
CLI is exercised offline through the authenticated adapter/front/host proxy against
that model with both accepted jail-ID spellings. It needs no new proxy-aware mode.
Yolo's generic ordinary-shell projection is implemented; upstream implementation and
external pack adoption remain separate dependencies. No deployed end-to-end claim.
