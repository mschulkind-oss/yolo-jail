---
title: "Managed MCP sign-in — the agent's own sign-in first, then capture, delivery, status and recovery"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: d6e0b8df6
covers:
  - internal/mcpsignin/
  - internal/packdecl/mcpsigninbundle.go
  - internal/packload/mcpsigninbundle.go
  - internal/packload/mcpsigninadvice.go
  - internal/hostskills/mcpsignin.go
  - internal/hostskills/plugin.go
  - internal/mcpauth/outcome.go
  - internal/mcpauth/outcomesource.go
  - internal/mcpauth/sourcestatus.go
  - internal/mcpauth/once.go
  - internal/mcpauthdaemon/managedstatus.go
  - internal/mcpauthdaemon/header.go
  - internal/mcpauthdaemon/once.go
  - internal/cli/mcpauth.go
  - internal/cli/mcpauthstatus.go
  - internal/cli/run/managedmcpsignin.go
  - internal/cli/run/mcpcallback.go
  - internal/cli/run/mcpcallbacklease.go
  - internal/cli/run/mcpcallbackfallback.go
  - internal/cli/run/mcpcallbackpartial.go
  - internal/cli/run/mcpsigninadvice.go
  - internal/entrypoint/managedmcpsignin.go
  - internal/agentcfg/luahook/derive.go
  - packs/claude/pack.toml
  - packs/claude/derive.lua
  - packs/mcp-auth/README.md
tags: [mcp, oauth, credentials, broker, packs, status, recovery]
summary: "How a one-sign-in MCP server gets its first credential from an ordinary sign-in inside a yolo-managed agent at a pack-delivered sign-in point, how the host broker captures, refreshes and delivers it (replacing a source agent's duplicate plain entry with a header route), how optional per-port loopback callbacks are leased, and how token-free, zero-effect `yolo mcp-auth status` and recovery lines report each layer."
---

# Managed MCP sign-in — the agent's own sign-in first, then capture, delivery, status and recovery

**Status:** Verified 2026-12-03 against `d6e0b8df6`. MEASURED by synthetic acceptance tests (A1–A32,
landed in `492dab7fa`, with unauthorized provider-bundle removal in `6372f1d41` and per-share jail
status scoping in `830597afd`; `go test -short ./internal/mcpsignin` green at `d6e0b8df6`).
UNMEASURED: no live agent, real provider/OAuth flow, native plugin load, rootless bridge callback
forward, or macOS native backend witness has run (see
[Native witnesses owed](#native-witnesses-owed)). An independent review of the landed code also
remains owed. Host delivery was amended on 2026-12-25 by
[`host-mcp-auth-delivery.md`](../design/host-mcp-auth-delivery.md): the macOS host header route
(`01fc17ab6`, `29680e520`), truthful `yolo host apply` prose (`3afae6710`, `29680e520`), and the
early canonical-only pre-launch refresh (`5c78730dc`) have landed; passages marked *not built yet*
describe decided behavior that `b06eb0c753` does not have.
**Needs your ruling:** None.

The host `mcp-auth` broker adopts, refreshes, and delivers one-sign-in MCP credentials. This
reference documents the four layers that complete that path without adding a separate host client or
a third `yolo mcp-auth login` ceremony:

- the **sign-in point** ([below](#the-sign-in-point));
- the **callback route** ([below](#the-callback-route));
- the **delivery choice for a source agent** ([below](#delivery-choice-including-the-source-agent));
- the **token-free status and recovery contract** ([below](#token-free-status),
  [Recovery lines](#recovery-lines)).

**Reads with:** [`managed-mcp-sign-in-coverage.md`](managed-mcp-sign-in-coverage.md) (the
per-scenario A1–A32 synthetic caller inventory and repair checkpoints),
[`host-mcp-auth-delivery.md`](../design/host-mcp-auth-delivery.md) (settled host delivery design:
macOS host header-route parity `HMA-D1`, resident `Sources: []` refresh `HMA-D2`, durable pre-launch
renewal `HMA-D3`, wake-socket mechanism `HMA-D5`, and [`OQ-HMA1`](../design/host-mcp-auth-delivery.md#OQ-HMA1)),
[`mcp-auth-sharing.md`](../design/mcp-auth-sharing.md) (the sharing design:
scope, adoption, refresh ownership, canonical store, delivery routes, sign-out and parity),
[`mcp-configuration.md`](mcp-configuration.md) (the canonical MCP/LSP table and per-tool derive),
[`managed-mcp-sign-in-grounding.md`](../research/managed-mcp-sign-in-grounding.md) (baseline
source-read grounding), [`packs/mcp-auth/README.md`](../../packs/mcp-auth/README.md).

| Part | Lives in |
| :--- | :--- |
| `[[mcp_sign_in_bundle]]` and `[native_sign_in]` TOML declarations | `internal/packdecl` (`mcpsigninbundle.go`, `packdecl.go`) |
| Selected bundle validation and embedded-FS provisioning advice | `internal/packload` (`mcpsigninbundle.go`, `mcpsigninadvice.go`) |
| Format-named confined bundle reader, resolution, delivery choice, diagnosis | `internal/mcpsignin` (`inventory.go`, `reader.go`, `resolve.go`, `delivery.go`, `headerroute.go`, `callback.go`, `diagnosis.go`, `advicecontext.go`) |
| Whole-plugin delivery preservation | `internal/hostskills` (`plugin.go`, `mcpsignin.go`) |
| Launch-input freezing, callback lease and publication plan | `internal/cli/run` (`managedmcpsignin.go`, `launchinputmcp.go`, `mcpcallback.go`, `mcpcallbacklease.go`, `mcpcallbackfallback.go`, `mcpcallbackpartial.go`, `mcpsigninadvice.go`) |
| Entrypoint frozen-fact decoding and derive context | `internal/entrypoint` (`managedmcpsignin.go`), `internal/agentcfg/luahook` (`derive.go`) |
| Outcome notes, source classification, strict read-only status | `internal/mcpauth` (`outcome.go`, `outcomesource.go`, `sourcestatus.go`, `once.go`) |
| Daemon bounded header issuance, durable poll wake, `op=status` | `internal/mcpauthdaemon` (`header.go`, `once.go`, `managedstatus.go`, `managed.go`) |
| `yolo mcp-auth status` and `header --format bare\|json` CLI | `internal/cli` (`mcpauth.go`, `mcpauthstatus.go`) |
| Agent pack declarations and Claude JSON helper derive | `packs/claude/pack.toml`, `packs/claude/derive.lua`, `packs/pi/pack.toml` |

---

## Vocabulary

Terms from the sharing design (one-sign-in server, sign-in identity, bundle, pack-delivered bundle,
unknown server, delivery route, canonical record) keep their meaning in
[`mcp-auth-sharing.md`](../design/mcp-auth-sharing.md#2-vocabulary). Terms shared through the
[glossary](../glossary.md):

- **[Sign-in point](../glossary.md#sign-in-point)**: the one native server entry inside one agent
  at which the user's ordinary sign-in for a one-sign-in server can succeed. It is not a yolo
  command or a delivery route.
- **[Managed sign-in point](../glossary.md#managed-sign-in-point)**: a sign-in point yolo
  delivered through a selected pack. An **unmanaged** one is a bundle installed outside yolo whose
  entry the broker adopts by URL and issuer.
- **[Sign-in bundle](../glossary.md#sign-in-bundle)**: a pack-delivered bundle whose pack declares
  it as a place to sign in.
- **[Callback route](../glossary.md#callback-route)**: the path by which the host browser's
  redirect to a fixed loopback port reaches the agent listening for it.
- **[Callback lease](../glossary.md#callback-lease)**: a per-user, per-port record naming the
  launch that owns a host-loopback callback publication.
- **[Source agent](../glossary.md#source-agent)**: an agent whose pack declares an adoptable
  store (Claude only).
- **[Capturable](../glossary.md#capturable)**: a sign-in point in a launch where the agent writes
  sign-ins to a source store the broker adopts from there.
- **[Usable record](../glossary.md#usable-record)**: a canonical record that is `live` with a
  non-empty refresh token (or an unexpired access token) at the moment it is read (amended by
  [`OQ-HMA1`](../design/host-mcp-auth-delivery.md#OQ-HMA1) so host config rendering does not churn
  on access-token expiry; `dead`, missing, and expired-without-refresh-token records remain
  unusable). *Not built yet:* at `b06eb0c753` the launch still requires an unexpired access token
  (and the linked glossary entry is updated in `hma3` alongside `addManagedRecordUsability`).
- **[Outcome note](../glossary.md#outcome-note)**: one host-only, token-free record per approved
  sign-in identity carrying the last observed adoption or refresh outcome code.
- **[Provisioning candidate](../glossary.md#provisioning-candidate)**: an unselected shipped pack
  whose declared bundle original could serve a server with no sign-in point. It is advice, not a
  sign-in point or authority.

---

## The sign-in point

A managed sign-in point is a server inside a sign-in bundle that a user-selected integration pack
delivers ([MS-D1](#MS-D1)). The bundle's own server content is the only carrier of the client id
and callback port. Core reads that content by format name; it never writes a client id into any
agent's config and never starts an OAuth flow (`MA-D18`).

**Provisioning scope ([MS-R6](#MS-R6); [MS-D8](#MS-D8) withdrawn).** Yolo ships no
provider-specific MCP sign-in bundle. Generic pack declarations remain available for content the
user explicitly supplies and selects; existing user-owned integrations are not installed, removed,
or rewritten.

**What delivery may change ([MS-D9](#MS-D9)).**

- Whole-plugin delivery keeps the two shipped ownership marks and the namespaced `name` where the
  configuration namespaces the pack.
- The bundle's server content is never changed: the root `.mcp.json` is byte-identical to the
  pinned upstream file, and a manifest's `mcpServers` value is value-identical.
- A delivery that would alter either is refused, and status reports the bundle as `not delivered`
  with the reason.

**What the delivering pack declares.** One `[[mcp_sign_in_bundle]]` table per bundle (TOML-only):

| Field | Type and default | Meaning |
| :--- | :--- | :--- |
| `bundle` | pack-relative path; required | Root of the bundle tree. |
| `format` | string; required | Names the bundle reader. `claude-plugin` is the only value. An unknown value fails `yolo config check`. |
| `origin` | `https://` URL; required | Upstream repository. Printed by status. |
| `revision` | 40 hex characters; required | Upstream commit the tree was taken from. Printed by status. |
| `license` | pack-relative path; required | The retained licence file. A missing file fails `yolo config check`. |
| `callback_route` | boolean; default `false` | Permits the [callback route](#the-callback-route) for the callback port the bundle's own content names. |

**What the agent pack declares.** An agent pack declares the bundle formats its agent loads through
TOML `[native_sign_in]` with `formats = ["claude-plugin"]` (the table form preserves compatibility
with the v0.18.0 reader, which ignores unknown tables without dropping the agent program; top-level
`mcp_sign_in_formats` and `native_sign_in_formats` are not aliases). It also supplies one pure
function from the delivered manifest name and the server key to the native server name. Core names
no agent and no server.

**The `claude-plugin` reader ([MS-D11](#MS-D11)).** A pure read of the delivered tree:

- **Name:** taken from the delivered `.claude-plugin/plugin.json`, after any namespacing, never
  from the source directory or pack name.
- **Sources:** servers come from the root `.mcp.json` and from the manifest's `mcpServers`, inline
  or as a bundle-relative file.
- **Accepted shape:** a literal `https://` `url`, transport `http` or `sse`, and optionally
  `oauth.clientId` and `oauth.callbackPort` in `1024..65535`.
- **Unsupported shape:** headers, variable interpolation, or any other field bearing on identity is
  reported as `unsupported shape` and is never a sign-in point.
- **Ambiguity:** one server key in two sources is `ambiguous`, and neither is used.
- **Confinement:** a referenced file outside the bundle root or reached through a symlink is
  refused.
- **Command servers** are ignored.
- **Separation:** the result is a sign-in point inventory and nothing else. It never enters
  `mcp_servers` composition, the scope tables, or any render.

**Resolution is a pure decision.**

- Inputs: the launch's one-sign-in servers with each one's expected client id (empty when unset),
  the inventory of every sign-in bundle the user-scope composition delivers, and each agent pack's
  declarations.
- Output, per one-sign-in server and agent: zero or one managed sign-in point carrying the native
  name, delivering pack, provenance, public client id, and callback port.
- Match rule: the bundle server's URL and transport equal the one-sign-in server's.
- Own client: when the user's expected client id is set and the bundle server's differs, that
  server is not a sign-in point, and status says so.
- Tie-break: two matches in one agent resolve to the pack earlier in composition order, and status
  names both.

**Placed is not loaded.** Core knows the bundle was placed; it cannot know whether the agent loaded
it or whether an organization policy blocked in-place plugins. Status says `placed`, never
`loaded`.

**Scope.** A sign-in point exists only for a user-scope one-sign-in server and comes only from a
pack the user's configuration selects. A workspace cannot create, redirect, or remove one for the
user; it can only drop the server from its own launch.

**Unmanaged sign-in points ([MS-D2](#MS-D2)).** An externally installed plugin's entry is adopted
by URL and issuer as in [`mcp-auth-sharing.md` §9.3](../design/mcp-auth-sharing.md#93-adopting-a-sign-in-an-agent-already-has).
Status labels it `unmanaged` once its entry exists. Yolo never installs, modifies, or removes it.

**Self-registering servers and own client ([MS-D7](#MS-D7)).** Where a server offers dynamic
registration or the user sets `oauth.client_id`, the agent's plain rendered entry is the sign-in
point. The launch input carries the expected client id: when set, if a native entry's client id
differs, adoption refuses with `refused-client-mismatch` before any discovery or redemption request
and writes no record.

**No sign-in point anywhere** is a named state, not a launch error. The server stays configured and
each agent keeps its baseline behavior. Status and the launch block name the two ways forward:
select a pack that delivers a sign-in bundle for the server, or set the user's own
`oauth.client_id`.

**Provisioning advice ([MS-D14](#MS-D14)).** Only for a server whose verdict is `no sign-in point`,
core reads the immutable embedded packs filesystem (materializing, staging, and leasing nothing)
with the same `[[mcp_sign_in_bundle]]` parser and format-named reader on the bundle's original tree
(producing URL, transport, and client id only — never a native name). Unselected user or custom
packs on disk, workspace packs, and credential stores are never read.

A shipped pack is a candidate when all of these hold:

- it is not selected in this launch's composition;
- the user's configuration does not map its name to a non-embedded source;
- it declares a sign-in bundle whose `format` at least one selected agent pack loads;
- that bundle has an accepted-shape, non-ambiguous entry whose URL and transport equal the
  one-sign-in server's;
- the user's expected client id is unset or equals that entry's client id.

Unreadable declarations, bundles, or source mappings exclude the pack without error. Candidates are
ordered by pack name: one names `yolo pack add <pack>` then relaunch; several lists every one in
order without choosing; none prints the generic line in [Recovery lines](#recovery-lines). A
selected pack whose bundle is unusable is never a candidate.

---

## The callback route

Two ways a sign-in completes, both using the agent's own sign-in:

- **Paste:** the agent prints its authorization URL; the user opens it in the host browser and
  pastes the full callback URL back into the agent's prompt. Needs no route and works on every
  backend.
- **Callback route:** the browser's redirect reaches the agent's listener without pasting. This is
  an optional convenience on Linux bridge podman only; no sign-in depends on it.

**Authority.** A launch asks for a callback route for port `P` only when:

- a user-selected pack's `[[mcp_sign_in_bundle]]` sets `callback_route = true`;
- that bundle's own content names `P`;
- the bundle server is a managed sign-in point for a user-scope one-sign-in server in this launch.

A workspace cannot request, redirect, or widen one. `network.ports` / `machine.ports` is a separate
setting and is neither read as this authority nor changed by it.

**One owner per port ([MS-D5](#MS-D5)).** A host port has one binder, so the route belongs to at
most one launch at a time:

- **Callback lease:** a per-user, per-port record names the launch owning host loopback port `P`.
  Acquisition is serialized across launches with a cancellation-aware 2-second operation ceiling
  (not lease expiry or an OAuth timeout). Failure yields `unavailable` without changing ownership.
- **Acquire:** a qualifying launch takes the lease before runtime creation and publishes
  `127.0.0.1:P` to port `P`, TCP only — never all interfaces.
- **Second launch:** if the lease is held, the launch starts normally without the route and status
  names the owning launch.
- **Foreign holder and partial create:** a recognized optional bind conflict retries the runtime
  client once without the affected publication in the same keeper. Confirmed absence permits retry
  and release. A known-own partial create first requires lifecycle exclusion, exact
  generation/immutable-ID proof, bounded cleanup, and confirmed absence. Unknown, foreign, or
  replaced identity and failed cleanup never authorize deletion, retry, or release; the failed
  launch retains evidence and names `yolo check`, the owning-jail stop/relaunch, and full callback
  paste. Nothing reruns staging, services, capture, or all of `Run`.
- **User's own publication:** if this launch's `machine.ports` already publishes host port `P`, no
  route is added and no lease is taken. Declared and unaffected publications survive optional retry.
- **Attach:** attaching to a running jail never takes or moves the lease.
- **Release:** release or reclaim requires confirmed runtime absence and matching owner/generation.
  Unknown liveness retains the lease. Generation-less retirement discovers the current receipt only
  under the container lifecycle lock after confirmed absence; explicit-generation teardown never
  discovers a replacement.
- **IPv4 only:** binds `127.0.0.1`. A browser reaching `localhost` over `::1` alone is not served;
  status says `IPv4 only` and paste covers it.

**Per backend:**

| Backend | Callback row in status | What exists |
| :--- | :--- | :--- |
| Linux podman, bridge network | `owner`, `publication pending`, `held by <launch>`, `port busy`, or `unavailable` | Optional leased publish-and-forward path; ancillary observations do not alter sign-in authority or verdict. |
| Linux podman, host network or nested | `not published on this backend` | Paste. |
| Apple Container, podman-on-Mac | `not published on this backend` | Paste. |
| `yolo host`, macos-user | `not needed` | The agent listens on the host stack directly; no lease is taken. |

**What `owner` means.** Matching ownership and controlled post-start readiness confirm publication;
a successful `Start` alone is not proof (drained pre-readiness exit can still refuse the bind).
Until confirmed, the row reads `publication pending`. Neither row asserts a redirect will arrive;
status only reads existing closed receipts and leases, never probing a listener or runtime. If the
jail-side forward fails to install, the boot warning includes the paste next step.

**Next steps status gives:**

- `held by <launch>`: sign in from the owning launch (a bridged Claude store is machine-wide), or
  paste in this one, or relaunch after the owner exits.
- `port busy`: paste, or free the port and relaunch.
- `not published on this backend`, `publication pending`, or `unavailable`: paste the full callback
  URL; for unhealthy publication state, run `yolo check` then relaunch.

---

## Delivery choice, including the source agent

A pure decision per agent and one-sign-in server, taken at launch from:

- the agent pack's declared header-route support and expected helper output form;
- whether this backend's launch can reach the header endpoint (in-jail via
  `YOLO_SERVICE_MCP_AUTH_BROKER_ENDPOINT`, or at the host on both Linux and macOS per
  [`HMA-D1`](../design/host-mcp-auth-delivery.md#HMA-D1), landed in `01fc17ab6`);
- whether the agent has a managed sign-in point for the server;
- whether that sign-in point is **capturable** in this launch ([MS-D12](#MS-D12): bridged launches,
  Linux host `~/.claude`, and unlocked macOS host Claude Keychain per `KH-D1` are capturable;
  Claude credential view, alternate secure storage, locked macOS Keychain, and non-Claude macOS
  host packs have no adoption source, so the bundle is still placed for local use while
  `yolo host --` falls back to `Sources: []` canonical-only refresh per
  [`HMA-D2`](../design/host-mcp-auth-delivery.md#HMA-D2), *not built yet*);
- whether a usable canonical record exists, read through the strict read-only reader.

| Agent kind | Condition | Rendered entry |
| :--- | :--- | :--- |
| Not a source agent, route supported and reachable | matching server/effective-agent decision in valid frozen facts, independent of point/capture/bundle | Header route, own OAuth off. An authoritative empty launch stays plain. Truly absent legacy facts preserve baseline; supplied-invalid facts fail closed. |
| Source agent, route supported and reachable | a capturable managed sign-in point exists in this agent, **or** a usable record exists at launch | Header route, own OAuth off. Every case variant of a configured `Authorization` header is removed. Realizes `MA-D27`: the header route replaces the plain entry ([MS-D3](#MS-D3)). |
| Source agent, route supported and reachable | neither | Plain native entry, as at baseline. It is this agent's sign-in point. |
| Any | route unsupported or unreachable | Baseline plain entry. Status says `delivered plain`. |

**Header output form ([MS-D4](#MS-D4)).** `yolo mcp-auth header SERVER [--format bare|json]` takes
an explicit output form chosen by the pack's derive: `bare` (default, pi) or `json` (Claude's
`headersHelper` JSON string map). Core offers both command strings in the derive context without
switching on the agent. The token is written only to stdout — never in an argument, environment
variable, or rendered file. Non-authorization headers the user configured are preserved.

**Header issuance budget ([MS-D10](#MS-D10)).** Applies to both output forms (Claude gives a
`headersHelper` 10 seconds end to end):

- **Total deadline: 8 seconds**, measured by the header command from start; past the deadline it
  exits non-zero with a token-free diagnosis on stderr.
- **Unexpired token:** returned immediately with no provider request, no refresh-lock wait, and no
  source writeback. Refresh ahead of expiry belongs to the poll alone.
- **Canonical read:** waits at most 2 seconds for the canonical lock, else refuses as `busy`.
- **Expired token on a live record, in a jail:** asks this launch's poll owner for one immediate
  pass on that record and waits at most 5 seconds for a fresh token. The pass runs in the daemon to
  its durable commit even if the requester stops waiting (and poll stop deliberately leaves an
  in-flight pass to commit within its 30-second bound), one pass per record under the record lock.
  A request bypasses transient backoff at most once per 30 seconds and never retries a definitively
  refused token.
- **Expired token on a live record, inside `yolo host -- <agent>`:** (*not built yet*; until then
  it is refused, and only a launch that keeps a session refreshes it on its 30-second poll) wakes
  that launch's resident `OnceSession` poll owner (`oncePoll.request`) over its authenticated
  per-launch wake socket (`YOLO_HOST_MCP_AUTH_WAKE_SOCKET` + `YOLO_HOST_MCP_AUTH_WAKE_TOKEN`,
  [`HMA-D5`](../design/host-mcp-auth-delivery.md#HMA-D5)) for one immediate pass and waits at most
  5 seconds for its 30-second-bounded durable commit, matching the in-jail broker contract including
  once-per-30s transient-backoff bypass and never retrying `dead` records
  ([`OQ-HMA1`](../design/host-mcp-auth-delivery.md#OQ-HMA1)).
- **Expired token on a live record, standalone host CLI outside `yolo host --`:** strictly
  read-only — refused as `record expired` with no redemption and no detached background process
  spawned, directing the caller to launch via `yolo host -- <agent>` (that direction is *not built
  yet*; bare `claude`/`pi` outside `yolo host --` is out of scope per
  [`OQ-HMA1`](../design/host-mcp-auth-delivery.md#OQ-HMA1)).
- **Dead or missing record:** refused. An expired token is never returned.

**Mid-session transitions.** A record adopted mid-session does not re-render anything (the source
keeps working via writeback and header consumers succeed on reconnect). If a record dies while a
source agent is header-rendered with no sign-in point, the helper fails and tells the user to
restart that agent so its next launch renders the plain sign-in point.

**Codex** remains unchanged and blocked on native-origin proof and a measured helper.

**Two gates, kept apart ([MS-D13](#MS-D13)).** Synthetic account-free acceptance precedes landing;
native validation (Claude rerunning the helper on reconnect or 401 and starting no own OAuth for a
helper-rendered server) is owed afterward. If a native measurement fails, the Claude pack withdraws
its header-route declaration so the baseline plain entry returns at the next launch.

---

## Token-free status

`yolo mcp-auth status [SERVER] [--json]` reports every layer without mutating state or exposing
secrets ([MS-D6](#MS-D6)).

**Effect contract.** Status performs none of: provider or network egress, OAuth discovery or
refresh, pack staging/materializing/resolving writes, browser open or agent execution, poll start,
directory/lock/file creation, permission repair, taking an agent's store lock, or issuing a header.
Missing or unsafe state is reported, never fixed. No access token, refresh token, secret, prefix,
or hash of one appears on stdout, in JSON, in logs, or in audit. Public client ids, native server
names, expiries, generations, and store paths may be shown.

**Where it reads:**

- **At the host:** composed user scope; already-staged pack declarations and delivered bundles;
  canonical record via the strict read-only reader (takes yolo's canonical lock only on an existing
  lock file, waiting at most 2 seconds before reporting `busy`, never creating it); an unlocked
  snapshot of each declared source store; plain file reads of the outcome note and callback lease;
  and, for `no sign-in point` only, the immutable embedded packs filesystem for provisioning advice.
  When packs are not staged, sign-in point rows read `not determinable without effect` and advise
  launching once or running status inside a jail.
- **In a jail:** queries this launch's authenticated local loopback endpoint (`op=status`) under the
  same zero-effect contract, listing only this launch's own share servers. Where no endpoint exists
  it says so, names running status at the host, and exits non-zero.

**Status rows** (one block per one-sign-in server):

| Layer | Values |
| :--- | :--- |
| Configuration | scope and deciding layer; identity digest (short); own client set or not |
| Sign-in point, per agent | `managed, placed` (native name, pack, origin, revision, client id); `bundle not usable` (`not delivered`, `unsupported shape`, `ambiguous`, or `client differs from yours`); `unmanaged` (native name); `plain entry`; `none`; `not determinable without effect` |
| Callback | `owner` (IPv4 only); `publication pending`; `held by <launch>`; `port busy`; `unavailable`; `not published on this backend`; `not needed`; `not requested` |
| Source store | `not capturable here` (credential view, alternate storage, locked macOS Keychain, or non-Claude macOS host pack); `no store`; `malformed`; `unsafe` (mode or path); `no entry`; `entry awaiting adoption`; `managed entry` |
| Last adoption outcome | `adopted`; `refused-issuer-mismatch`; `refused-client-mismatch`; `refused-by-server`; `unsupported-token-type`; `rotated-not-saved`; `deferred-network`; `source-malformed`; `source-unsafe`; `none recorded` |
| Record | `none`; `live` (generation, expiry, adopted from which native name); `expired`; `dead` |
| Refresher | this launch's broker; launcher session; launch-boundary only; `not determinable without effect` |
| Delivery, per agent | `header`; `native sign-in point`; `delivered plain` (why); `withheld` (why) |
| Writeback | `current`; `pending`, when the source entry is older than the record |
| Provisioning advice (only under `no sign-in point`) | `candidate` (pack, origin, revision) in pack-name order; `none derivable` |

**Broker outcome note ([MS-D6](#MS-D6)).** One host-only file per approved sign-in identity beside
the canonical store, carrying schema version, server name, identity digest, native entry name, one
closed outcome code, timestamp, and generation — never a token, hash, or provider response text.
Written by atomic replace only by an adopting or refreshing pass while holding the record lock
(write failure is logged and never fails the pass; status never writes it). Survives restarts.
Codes record only what was observed (`refused-by-server` is a definitive refresh refusal;
`rotated-not-saved` is written only when redemption succeeded and canonical persistence failed;
unparsed/unsafe source stores record `source-malformed` or `source-unsafe` with no sign-out and no
rewrite). Header-only launches with no local source still produce full `once` rows.

**Diagnosis.** A pure function of the rows yields one verdict and one next step from a closed set:
`ready`, `not one-sign-in here`, `no sign-in point`, `sign-in needed`, `source unreadable`,
`awaiting adoption`, `adoption refused`, `record dead`, `record expired`, `delivered plain`,
`broker unreachable`, `not capturable here`, `sign-in lost`, `busy`. The callback row never changes
the verdict — only whether the next step mentions redirect or paste. A record that outlives its
configuration is listed as `retained, unused`.

**Exit code:** 0 whenever status could be read (status is not a health gate).

---

## Recovery lines

- **Every line names the resolved native server** from the delivered bundle (never assumed, and
  never the configured name when that entry cannot register):
  `<server>: not signed in. In <agent>, run /mcp and authenticate <resolved native name>`, adding
  `if the browser cannot reach the agent, paste the full callback URL into its prompt` when no
  callback route is owned.
- **`no sign-in point` uses derived provisioning advice ([MS-D14](#MS-D14)):**
  - one candidate: `<server>: no agent here can sign in. Run: yolo pack add <pack>, then relaunch`;
  - several candidates: lists each `yolo pack add <pack>` in pack-name order and says any one
    serves;
  - none: `<server>: no agent here can sign in. Select a pack that delivers a sign-in bundle for <url>, or set your own client: yolo config set mcp_servers.<server>.oauth.client_id <id> --user`.
  Every form names the user's own `oauth.client_id` as the alternative. In a jail, the endpoint
  computes the advice and returns it with the diagnosis.
- **`not capturable here` names the mode**, directing the user to sign in from a bridged managed
  source agent.
- **No line names `yolo mcp-auth login` ([MS-R2](#MS-R2)).**
- **`delivered plain` explains any duplicate entry**, noting which native entry owns the sign-in
  and why the plain entry needs no sign-in.
- **Header refusals, launch blocks, and status share the same diagnosis.** Refusals print to stderr
  only, never a token.
- **Post-rotation persistence failure** reports `sign-in lost` (when the outcome note was written)
  or `refused-by-server` after restart once the server refuses the spent token; both ask for a new
  sign-in.

---

## Identity, concurrency, withdrawal, failure

- **Identity:** shared-server authority stays composition-proven; a sign-in point never widens it.
  Among multiple adoptable entries, latest sign-in wins and status shows which native entry won.
- **Takeover race:** if a source agent still holds a refresh token in memory during adoption and
  redeems it first, its new entry is adopted as a newer sign-in; if that invalidates the broker's
  token, the record goes `dead` and recovery asks for one sign-in. No state leaves two refreshers
  standing (`MA-D10`).
- **Concurrent launches:** resolution and delivery choice are per-launch and pure; two launches
  around an adoption converge at their next launch. The callback lease gives at most one launch the
  route.
- **Withdrawal:** removing `sign_in = "once"`, the server, or the bundle's pack takes effect at the
  next launch (running launches keep their frozen composition). Removing the pack removes the
  managed sign-in point but retains any adopted record as `retained, unused`. A native sign-out at
  the origin store remains sign-out everywhere, from a cleanly parsed store only. Revocation and
  `logout` are not built.
- **Unreadable inputs:** an unreadable bundle manifest yields no sign-in point and a status reason;
  an unparsed source store is never read as signed out.

---

## Compatibility and non-goals

- No config key changes meaning and no existing grant, store, or record is rewritten.
- `yolo mcp-auth header SERVER` with no `--format` prints the bare value as before, under the
  8-second deadline and non-refreshing unexpired-token rules ([MS-D10](#MS-D10)).
- No host loopback port is bound unless a user-selected pack declares `callback_route = true` for a
  matching user-scope one-sign-in server.
- **Non-goals:** a third login command or broker-run authorization; a yolo-published or borrowed
  vendor client id; bundled provider integrations; Codex capture or helper delivery; bare host
  `claude`/`pi` launches outside `yolo host -- <agent>`
  ([`OQ-HMA1`](../design/host-mcp-auth-delivery.md#OQ-HMA1)); confidential-client refresh;
  revocation/logout; account selection; callback routes on Apple Container, podman-on-Mac, nested
  podman, IPv6, or shared across jails; capturing under credential view or alternate secure storage;
  reading bundle servers into `mcp_servers` composition; fetching/updating bundles at launch;
  scanning unselected user/custom packs for advice.

---

## Evidence checked and native witnesses owed

### Synthetic evidence (A1–A32)

The landed synthetic implementation (`492dab7fa`, followed by provider-bundle removal `6372f1d41`
and per-share jail status scoping `830597afd`) covers acceptance scenarios A1–A32 (see
[`managed-mcp-sign-in-coverage.md`](managed-mcp-sign-in-coverage.md) for the per-scenario test
driver inventory) with account-free unit and integration tests across `internal/packdecl`,
`internal/packload`, `internal/mcpsignin`, `internal/hostskills`, `internal/jailcontent`,
`internal/mcpauth`, `internal/mcpauthdaemon`, `internal/entrypoint`, `internal/cli`,
`internal/cli/run`, and `integration/managed_mcp_sign_in_test.go`:

- **Sign-in points & delivery preservation (A1–A3, A24–A26):** user-selected plain and namespaced
  bundles, workspace `-p`/override refusal, expected-client mismatch refusal before any HTTP call,
  `claude-plugin` reader confinement/ambiguity/shape checks, byte-identical `.mcp.json` /
  value-identical `mcpServers` checks, and credential-view non-capturability.
- **Capture, refresh, bounded issuance & Claude route (A4–A9, A14–A16, A27):** atomic native
  adoption, single-use refresh locking, Claude JSON `headersHelper` vs plain entry on source
  capturability/record usability, nonsource frozen-eligibility gating, bare/JSON output purity,
  unexpired zero-transport/zero-lock return, and expired jail wake with cancellation-independent
  durable commit vs host refusal.
- **Token-free status, outcome notes & provisioning advice (A10–A13, A18, A28–A32):** zero-effect
  status over missing/unsafe/unstaged state, header-only status rows, closed verdicts and native
  recovery lines, unparsed/unsafe source non-sign-out, `rotated-not-saved` persistence across
  restart, withdrawal retention, and `no sign-in point`-only embedded-FS provisioning advice with
  read/write counters.
- **Callback lease & publication (A17, A19–A23):** exclusive IPv4 loopback publication on bridge
  podman, pending-launch lifecycle exclusion, foreign bind fallback and known-own partial-create
  cleanup, confirmed-gone release vs unknown-liveness retention, attach non-acquisition, and
  non-publishing backends.
- **Qualified TOML source identity:** `TestManagedMCPQualifiedSourceThroughTOMLShareAdoptionAndHostHeader`
  and `TestOnceQualifiedSameLeafSourcesKeepScriptsAndAdoptionDistinct` verify distinct qualified
  sources sharing a leaf name without migrating canonical digests.

### Native witnesses owed

Synthetic tests do not prove native agent, rootless network, macOS, or real provider behavior.
These checks remain owed outside automated tests:

- Claude loads a placed sign-in bundle and displays the resolved native server name;
- an explicitly user-supplied integration completes first OAuth sign-in from a rootless podman jail
  through the callback route (recording `podman info` rootless/network facts; nested podman cannot
  stand in);
- IPv4/IPv6 `localhost` browser preference against the `127.0.0.1` route, or confirmation of the
  IPv4-only limit with paste fallback;
- Claude continues working after its refresh token is removed (writeback);
- Claude reruns `headersHelper` on reconnect and on a 401/403, and starts no own OAuth flow for a
  helper-rendered server (failure withdraws Claude's header-route declaration per [MS-D13](#MS-D13));
- Claude's paste fallback end to end;
- a user-selected provider accepts its declared refresh method and a second presenter of the token;
- the Mac file-versus-Keychain checks tracked in [`mcp-auth-sharing-plan.md`](../design/mcp-auth-sharing-plan.md);
- an independent review of the landed code.

---

## Why it's this way

`MS-R` rows record the owner's rulings (2026-11-17 brief and 2026-11-19 scope correction). `MS-D`
rows record engineering decisions inside them. Settled sharing rulings carried unchanged: `P3`,
`MA-D10`, `MA-D12`, `MA-D18`, [`OQ-MA1`](../design/mcp-auth-sharing.md#decision-ledger),
[`OQ-MA2`](../design/mcp-auth-sharing.md#decision-ledger),
[`OQ-MA4`](../design/mcp-auth-sharing.md#decision-ledger),
[`OQ-MA7`](../design/mcp-auth-sharing.md#decision-ledger),
[`OQ-MA8`](../design/mcp-auth-sharing.md#decision-ledger), `MA-D27`, and `MA-D28`.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="MS-R1"></a>MS-R1 | **Owner:** the normal sign-in inside a yolo-managed agent is the first credential source; capture and sharing happen behind it | 2026-11-17 | [The sign-in point](#the-sign-in-point) | Synthetic only |
| <a id="MS-R2"></a>MS-R2 | **Owner:** no separately installed host client and no third yolo login ceremony. `yolo mcp-auth login` (`MA-D13`) is withdrawn from the path | 2026-11-17 | [The sign-in point](#the-sign-in-point), [Recovery lines](#recovery-lines) | Synthetic only |
| <a id="MS-R3"></a>MS-R3 | **Owner:** first-login client metadata comes through pack declarations, not a manual install or an invented registration | 2026-11-17 | [The sign-in point](#the-sign-in-point) | Synthetic only |
| <a id="MS-R4"></a>MS-R4 | **Owner:** token-free status and truthful recovery ship with the capture and delivery repair, Claude's duplicate entry included | 2026-11-17 | [Delivery choice](#delivery-choice-including-the-source-agent) to [Recovery lines](#recovery-lines) | Synthetic only |
| <a id="MS-R5"></a>MS-R5 | **Owner:** the own-client preference, user-only credential settings and live stores are unchanged | 2026-11-17 | [Compatibility and non-goals](#compatibility-and-non-goals) | Synthetic only |
| <a id="MS-R6"></a>MS-R6 | **Owner:** *"I absolutely never approved shipping ANYTHING slack related. I said we should be able to share MCP auth LIKE slack."* Generic sharing only; withdraw bundled Slack provisioning without changing user-owned integrations or credentials | 2026-11-19 | [The sign-in point](#the-sign-in-point) | ✅ (`6372f1d41`) |
| <a id="MS-D1"></a>MS-D1 | A managed sign-in point is a server of a sign-in bundle that a user-selected integration pack declares and delivers. The bundle's own server content alone carries the client identity; core reads, never writes (amended by [MS-D8](#MS-D8), [MS-D9](#MS-D9)) | 2026-11-17 | [The sign-in point](#the-sign-in-point) | Synthetic only |
| <a id="MS-D2"></a>MS-D2 | Unmanaged sign-in points are adopted as at baseline and labelled; yolo never installs or edits them | 2026-11-17 | [The sign-in point](#the-sign-in-point) | Synthetic only |
| <a id="MS-D3"></a>MS-D3 | A source agent's plain entry becomes a header route when it has a capturable managed sign-in point or a usable record at launch; otherwise it stays the sign-in point. Amended 2026-12-25 by [`HMA-D1`](../design/host-mcp-auth-delivery.md#HMA-D1) (host header route reachable on both Linux and macOS, landed in `01fc17ab6`, `ID-23` updated in `29680e520`) and [`OQ-HMA1`](../design/host-mcp-auth-delivery.md#OQ-HMA1) (any `live` record with `RefreshToken != ""` or unexpired `AccessToken != ""` counts as usable) | 2026-11-17 (amended 2026-12-25) | [Delivery choice](#delivery-choice-including-the-source-agent) | Synthetic only (`HMA-D1` ✅ `01fc17ab6`, `29680e520`; usability amendment pending build) |
| <a id="MS-D4"></a>MS-D4 | The header output form is an explicit argument (`--format bare\|json`) the pack's derive selects; `bare` remains the default | 2026-11-17 | [Delivery choice](#delivery-choice-including-the-source-agent) | Synthetic only |
| <a id="MS-D5"></a>MS-D5 | The callback route has one owner per host port, by a per-user, per-port lease. It is an IPv4 loopback publication on bridge podman only. A second launch, a foreign holder and every other backend run without it and say so; paste completes the same sign-in. Closes `MS-E1` | 2026-11-17 | [The callback route](#the-callback-route) | Synthetic only |
| <a id="MS-D6"></a>MS-D6 | Status has zero effects and a closed diagnosis set. It makes no provider request and stages nothing; a jail's exchange with its own endpoint is the read. The broker keeps a token-free outcome note per identity | 2026-11-17 | [Token-free status](#token-free-status) | Synthetic only |
| <a id="MS-D7"></a>MS-D7 | The launch input carries the user's expected client id. A native entry or bundle server under another client is refused before any provider request, and is not a sign-in point | 2026-11-17 | [The sign-in point](#the-sign-in-point) | Synthetic only |
| <a id="MS-D8"></a>MS-D8 | Withdrawn by [MS-R6](#MS-R6): the agent's Slack bundling choice was outside the owner's generic MCP-auth-sharing request | 2026-11-19 | [The sign-in point](#the-sign-in-point) | Removed (`6372f1d41`); no replacement shipped integration |
| <a id="MS-D9"></a>MS-D9 | Delivery keeps the shipped ownership marks and namespaced name. Server content is never altered. The native name comes from the delivered manifest. Closes `MS-E3` | 2026-11-17 | [The sign-in point](#the-sign-in-point) | Synthetic only |
| <a id="MS-D10"></a>MS-D10 | Header issuance has an 8-second total deadline. An unexpired token is returned with no refresh. An expired token on a live record triggers one 5-second-waited / 30-second-durable-commit daemon pass in a jail, or wakes the resident `OnceSession` poll owner (`oncePoll.request`) via its authenticated per-launch wake socket inside `yolo host -- <agent>` ([`HMA-D5`](../design/host-mcp-auth-delivery.md#HMA-D5)), and is refused read-only outside `yolo host --` (directing to `yolo host -- <agent>`; [`OQ-HMA1`](../design/host-mcp-auth-delivery.md#OQ-HMA1)). An expired token is never returned | 2026-11-17 (amended 2026-12-25) | [Delivery choice](#delivery-choice-including-the-source-agent) | Synthetic only (wake socket and standalone guidance pending build) |
| <a id="MS-D11"></a>MS-D11 | A sign-in point inventory is read from delivered sign-in bundles by a format-named reader and kept apart from `mcp_servers` composition. Closes `MS-E3` | 2026-11-17 | [The sign-in point](#the-sign-in-point) | Synthetic only |
| <a id="MS-D12"></a>MS-D12 | A sign-in point counts toward replacing the plain entry only when it is capturable. Credential view, alternate storage, locked macOS Keychain, and non-Claude macOS host packs are reported as `not capturable here` and gain no capture support (while `yolo host --` falls back to `Sources: []` canonical refresh per [`HMA-D2`](../design/host-mcp-auth-delivery.md#HMA-D2) and macOS host header routing is enabled per [`HMA-D1`](../design/host-mcp-auth-delivery.md#HMA-D1); unlocked macOS Claude Keychain capture is handled by `KH-D1`) | 2026-11-17 (amended 2026-12-25) | [Delivery choice](#delivery-choice-including-the-source-agent) | Synthetic only (`HMA-D1` ✅ `01fc17ab6`, `29680e520`; `HMA-D2` pending build) |
| <a id="MS-D13"></a>MS-D13 | The synthetic gate precedes landing. Native measurements are validation owed afterward; a failed one withdraws the pack's route declaration. Nothing reports provider success before they pass | 2026-11-17 | [Delivery choice](#delivery-choice-including-the-source-agent) | Synthetic only |
| <a id="MS-D14"></a>MS-D14 | Under `no sign-in point` only, core derives provisioning advice by a pure read of embedded packs' sign-in bundle declarations and originals, matched on URL, transport, loadable format and the user's expected client id. A candidate is advice and nothing else. One is named, several are listed, none gives a generic line. No pack, server or agent name is hardcoded, no field is added, and unselected user packs are never read | 2026-11-17 | [The sign-in point](#the-sign-in-point), [Recovery lines](#recovery-lines) | Synthetic only |

**Rejected alternatives:**

- A pack-authored minimal manifest repeating a vendor's client id, or a generic `client_id` field on
  `[[mcp_auth]]` (violates `MA-D18`: yolo does not assert another product's identity).
- `yolo mcp-auth login` (withdrawn by [MS-R2](#MS-R2)).
- A shared host gateway routing callbacks to whichever jail is signing in (no declared native
  lifecycle event names the flow's owner) or a different port per jail (rewriting the registered
  redirect would alter server content, violating [MS-D9](#MS-D9)).
