---
title: "Transparent Flapboard proxy: measured support and remaining integration"
status: accepted
stage: DECIDED
next: "Add generic ordinary-shell capability projection; agree upstream metadata authority"
summary: "Ordinary bearer clients already work through the authenticated Yolo adapter; automatic shell delivery and upstream trusted metadata remain unfinished."
---

# Transparent Flapboard proxy

**Status:** Offline CLI compatibility measured against disposable local endpoints. No
operator configuration, deployment, real hub integration probe, or credential migration
was performed. Automatic ordinary-shell configuration is not complete. The fake hub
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

### Yolo-local follow-up: automatic ordinary-shell delivery (not implemented)

This is our missing integration seam, not only an external pack dependency. Existing
production seams are:

- `internal/cli/run`'s `callerTokenVars`, `launchCallerTokens`, `runningCallerTokens` and
  `composePackChannel`: mint/adopt the capability and identify scoped token variables.
- `internal/packload`'s `CredentialScope.servedFold` and `ScopedCallerTokenDaemons`: resolve
  `{listen}`/`{caller_token}` and restrict profile/platform-gated env projection.
- `internal/entrypoint`'s caller-auth and channel writers: export ordinary capabilities
  or preserve scoped capabilities as records, with attach reusing the running token.
- The pack-free proxy design's proposed synthesis and URL publication: if implemented,
  reuse its granted-workspace selection and omit publication when not granted/served.

**Minimal generic proposal for approval:** add an explicit client credential-env-name
projection beside the existing pack `served_by` URL publication (and the proposed pack-free URL env field), bound to the same selected,
granted service. Resolve its value only from that service's minted/adopted local caller
capability, never a static authored value, upstream credential, or inherited shell env.
Publish it through the existing per-entry channel only where shell-wide service access
is explicitly selected. Validate env names, collisions, caller-auth enabled status and
actual service publication together; disclose variable names and scope, never values.
Do not weaken the existing profile/platform gate or make `{caller_token}` universally
legal in pack env. External packs need the equivalent explicit service-client projection
if pack-free configuration is not used. The field spelling and exact schema are not
settled by this proposal.

The follow-up must retain public/private env classification, prevent private aliases
from leaking through snapshots or nested config, and test attach adoption rather than
minting a replacement token for a running adapter. Nested launches must get no upstream
credential or greater service authority: inherited service pointers must preserve their
original local URL/capability together, or be omitted/refused together. A nested launch
must not silently turn an inherited local capability into a new upstream identity.
Revoking a grant must stop new publication; revoking an already-running capability
requires retiring/rotating its adapter/front, since editing config alone does not erase
credentials from live processes. Same-UID jail-readable channel records are an existing
limit, not protected per-program secrecy. No credential-selector `all`/static semantics
are changed here.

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
Yolo owns the unfinished automatic shell projection described above. Keep both gaps
visible until separately accepted; no deployment completion is claimed.
