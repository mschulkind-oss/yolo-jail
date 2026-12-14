---
title: "Transparent Flapboard proxy: measured support and remaining integration"
status: accepted
stage: DECIDED
next: "Review ordinary-shell projection; agree upstream metadata authority and external pack adoption"
summary: "Ordinary bearer clients already work through the authenticated Yolo adapter; ordinary-shell projection is implemented; upstream trusted metadata and external pack adoption remain unfinished."
---

# Transparent Flapboard proxy

**Status:** Offline CLI compatibility measured against disposable local endpoints. No
operator configuration, deployment, real hub integration probe, or credential migration
was performed. Generic ordinary-shell projection is implemented and exercised through the private channel and a real shell; external pack adoption is not complete. The fake hub
checks the proposed upstream contract; it does not establish Flapboard server support.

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
the hub; valid bearer succeeds; spoofed identity is overwritten; reserved `Yolo-*` and
`Proxy-*` headers are stripped; and a direct client without designated proxy authority
cannot assert metadata to the fake hub. Its optional installed-CLI subtest uses a fresh
HOME and explicit local URL/token, never inherited login state. Default and explicit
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

## Proposed upstream trusted metadata contract

These are configured header names, not hardcoded core behavior:

| Header | Yolo value | Source and meaning |
| :--- | :--- | :--- |
| `X-Yolo-Jail-ID` | `{jail_id}` | Host front's authenticated connection identity; publication-directory-derived identifier, not a client body/header claim. |
| `X-Yolo-Workspace` | `{workspace}` | Host proxy policy/grants workspace; host path, potentially sensitive. |
| `X-Yolo-Workspace-Name` | `{workspace_name}` | Basename of the host policy workspace; display label, not unique identity. |
| `X-Actor` | `{actor}` | Host policy actor, falling back to the host daemon user; not the jailed client's `--as`, and never proof of a human session. |

An external loophole can declare them without a Flapboard core special case:

```toml
[http_proxy.inject_headers]
X-Yolo-Jail-ID = "{jail_id}"
X-Yolo-Workspace = "{workspace}"
X-Yolo-Workspace-Name = "{workspace_name}"
X-Actor = "{actor}"
```

The host proxy strips incoming Authorization, `Proxy-*`, `Yolo-*`, configured strip
headers and **every configured injection target** before injecting host values. Thus
these `X-Yolo-*` names are protected by their configured injection entries; do not assume
all arbitrary `X-Yolo-*` headers are automatically removed. Empty expansions remove the
incoming claim without inventing an identity. Header control characters are removed.
The receiving hub should require the needed fields for its trusted-metadata path, reject
duplicate/malformed claims and never promote a partial claim to trusted identity.

**Required receiver boundary:** authenticate the bearer first, identify it as an allowed
host/proxy assertion authority, then accept these fields as trusted metadata only for
that authority. Requests using ordinary non-authority credentials must not gain trusted
jail identity by supplying the same headers (reject or ignore them). Use the configured
host authority plus jail ID as the identity key if multiple hosts can reuse jail IDs.
An optional future stronger identity must not be inferred from a basename or IP address.

Grounded options for Flapboard's existing named-token model:

1. Mark the existing host integration token entry as allowed to assert these metadata
   fields. One credential, no per-jail token issuance, no extra secret merely for a label.
2. If every holder of an existing broad/admin token is already authorized to assert the
   same identity, designate that existing authority explicitly and document the broader
   trust set. Do not claim resistance to its host-owner/admin holders.

Which existing named token/authority receives that permission is a hub policy choice.
The requirement is meaningful when other ordinary/project-scoped tokens remain usable
by untrusted clients; those must not inherit assertion permission from a global flag.
No additional credential is needed solely to distinguish already-equivalent admins.
Host compromise or disclosure of the integration credential defeats this assertion
boundary and is not prevented by metadata headers.

Workspace and actor labels are attribution, not automatic authorization grants. Existing
project-bound token restrictions, human-gated actions and explicit hub policy remain in
force. Do not set `X-Scope-Project = "{workspace_name}"` as an implicit authorization rule.
A user who needs a workspace-to-project permission map must configure/approve it explicitly.

## External handoff and acceptance

The inspected Flapboard source has `TrustActorHeader`, `X-Actor`, `X-Scope-Project` and
project-bound token matching. Its auth middleware does not carry a designated proxy
assertion authority into request context, and no consumption of the proposed jail
metadata was found. The global trust flag alone does not prove the contract above;
loopback or a replaced bearer alone does not identify the jail. These observations
refer to the installed source snapshot, not a claim about uninspected upstream HEAD.

Flapboard maintainers own server identity parsing, authority policy, audit/API projection
and their external pack. Requested acceptance tests: authorized host proxy records its
host+jail identity; ordinary token with identical headers cannot forge it; wrong/missing
bearer fails; conflicting actor/project claims preserve existing token bounds; missing
metadata never silently becomes a trusted jail; human-only actions stay human-gated.
The client already works with an ordinary local bearer and needs no new proxy mode.
The header names in this handoff remain proposals pending upstream agreement. In
particular, whether any full host workspace path is needed and whether attribution keys
represent a jail or a launch remain receiver-policy questions; claimed CLI actor text
must remain separate from verified host/jail identity.
Yolo's generic ordinary-shell projection is implemented as described above; external pack
adoption and upstream identity agreement remain pending. No deployment completion is claimed.
