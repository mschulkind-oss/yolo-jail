---
title: "Flapboard auth-injecting loophole and setup-scoped environment variables"
date: 2026-12-11
status: accepted
stage: DECIDED
next: "Complete external Flapboard pack adoption, upstream Flapboard receiver support, fetched-pack acceptance (BACKLOG.md#fetched-pack-acceptance), and real rootless Linux and macOS witnesses"
tags: [design, loopholes, http-proxy, env, setups, config]
summary: "Record the settled service-agnostic HTTP-proxy boundary for Flapboard and the landed setup-scoped [env] contract that keeps container-only transport variables out of host-self."
vantage:
  status-chip: true

---

# Flapboard auth-injecting loophole and setup-scoped environment variables

**Status:** 2026-12-22. Design settled (`status: accepted`, `stage: DECIDED`, zero open questions across this document and [`flapboard-transparent-proxy-handoff.md`](flapboard-transparent-proxy-handoff.md)). Setup-scoped `[env]` hydration (`internal/config/envsets.go` `ResolveEnvForSetup`, `internal/config/envlayers.go` `mergeEnvironmentLayers`, `internal/config/validationprojection.go` `validateReadableEnvironment`, `internal/config/inherit.go` `FilterInherit`, `internal/config/envprivateredact.go` `RedactPrivateEnvValues`; graduated to [`setup-scoped-env.md#implementation-anchors-and-limits`](../reference/setup-scoped-env.md#implementation-anchors-and-limits)), generic ordinary-shell capability projection (`internal/cli/run/httpproxyclientenv.go` `composeHTTPProxyClientEnv`, verified by `TestHTTPProxyClientEnvReachesOrdinaryShellAndAttach`), and core `value_format = "pair"` valued-grant validation (`FBP-D5`; `fbp1`–`fbp3`: `48e4de7fd`, `e032b3122`, `8be5d8f08`) are landed on `main`. Ordinary authenticated Flapboard CLI compatibility is verified offline (`internal/httpauthproxy/flapboard_test.go` `TestFlapboardOrdinaryBearerThroughAuthenticatedAdapter`). Upstream project/role identity rulings ([`OQ-FBP1`](flapboard-transparent-proxy-handoff.md#OQ-FBP1)–[`OQ-FBP3`](flapboard-transparent-proxy-handoff.md#OQ-FBP3)) are settled in [`flapboard-transparent-proxy-handoff.md`](flapboard-transparent-proxy-handoff.md) (`559487d01`); remaining work is strictly external pack/receiver adoption, [fetched-pack acceptance](../plans/BACKLOG.md#fetched-pack-acceptance), and real rootless Linux / macOS witness verification.

**Decision attribution:** The repair supervisor selected Option A for [`OQ-SSE1`](#OQ-SSE1) and [`OQ-SSE2`](#OQ-SSE2) (and the ordered `env.layers` representation in [§3.3](#33-ordered-serialized-env-layers)) under the owner's direct implementation request. These are delegated implementation decisions reversible by the owner, not historical explicit owner rulings.

> **In short.** Core's shipped declarative `[http_proxy]` loophole and implemented pack-free `[http_proxy.<name>]` path already keep Flapboard's bearer token strictly on the host without adding Flapboard to core; landed setup-scoped `[env]` blocks keep container-only transport variables (`host.containers.internal`, `/ctx/...`) out of `host-self` and non-container setups.

**Why it matters.** Unscoped `[env]` entries in user or workspace config apply to every setup, so pointing a container jail at `http://host.containers.internal:8080` or `/ctx/flapboard-token` breaks `yolo host` (`host-self`) and `seatbelt-self` launches that share the same config.

**The shape.** Part 1 stays deliberately outside yolo-jail core by reusing declarative `[http_proxy]` ([`SSE-D1`](#SSE-D1)); setup-aware `[env]` hydration is backed by `internal/setup` ([`SSE-D2`](#SSE-D2), [`SSE-D3`](#SSE-D3)), preserves [`SE-D16`](../reference/providers.md#SE-D16) nested-jail secret isolation ([`SSE-D4`](#SSE-D4)), and uses the settled scoped tables ([`OQ-SSE1`](#OQ-SSE1)) with the unchanged pack gate ([`OQ-SSE2`](#OQ-SSE2)).

**Cost.** The shipped implementation extends `[env]` schema validation, hydration, nested-config projection, private-env redaction, and `yolo config why` / `yolo check` diagnostics with setup-scoped tables.

**Start at [§3](#3-settled-contract-for-setup-scoped-env)** for the resolution rules and TOML shape. Delegated implementation choices and designer decisions are recorded in the [Decision Ledger](#5-decision-ledger).

**Needs your ruling:** None — setup-scoped env and generic transport choices are settled in the [Decision Ledger](#5-decision-ledger), and upstream project/role representation rulings ([`OQ-FBP1`](flapboard-transparent-proxy-handoff.md#OQ-FBP1)–[`OQ-FBP3`](flapboard-transparent-proxy-handoff.md#OQ-FBP3)) are settled in the [companion handoff](flapboard-transparent-proxy-handoff.md) on workspace-scoped paired `<project>:<role>` valued grants naming Flapboard project slugs (keeping Git grants independent). The earlier jail-attribution proposal is not the approved authorization design.

**Reads with:** [`flapboard-auth-loophole-and-setup-scoped-env-plan.md`](flapboard-auth-loophole-and-setup-scoped-env-plan.md) (setup-scoped env & witness plan), [`flapboard-transparent-proxy-handoff.md`](flapboard-transparent-proxy-handoff.md) (settled project/role binding handoff) and [`flapboard-transparent-proxy-handoff-plan.md`](flapboard-transparent-proxy-handoff-plan.md) (paired-grant validation & adoption plan), [`loophole-system.md`](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack) (shipped declarative `[http_proxy]` contract), [`pack-free-http-proxy.md`](pack-free-http-proxy.md) (pack-free `[http_proxy.<name>]` user-config design), [`named-setups.md`](../reference/named-setups.md) (setup model and `confinement` values), [`providers.md`](../reference/providers.md#the-two-env-sets-public-and-private) (public/private `[env]` sets and [`SE-D1`](../reference/providers.md#SE-D1)–[`SE-D16`](../reference/providers.md#SE-D16)), and [`item-idea-7ec1b8bf06.txt`](../intake/item-idea-7ec1b8bf06.txt) (saved request).

---

The implemented env behavior is documented in the [shipped setup-scoped env reference](../reference/setup-scoped-env.md#implementation-anchors-and-limits).
This two-part document remains active for external pack adoption, [fetched-pack acceptance](../plans/BACKLOG.md#fetched-pack-acceptance), and real rootless/macOS verification; it is not replaced by the env reference.

## 1. Part 1: Flapboard auth-injecting loophole (deliberately not duplicated)

Part 1 of the saved request asks for a forwarding/auth-injecting loophole so the host injects the Flapboard bearer token on the host side and `/ctx/flapboard-token` never enters the jail.

**No new core loophole mechanism and no `packs/flapboard` pack will be built in yolo-jail ([`SSE-D1`](#SSE-D1))**, for three reasons:

1. **Core already ships declarative `[http_proxy]` loopholes.** Graduated into [`loophole-system.md`](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack) under [`OQ-HP1`](../reference/loophole-system.md#oq-hp1)–[`OQ-HP4`](../reference/loophole-system.md#oq-hp4), core runs `yolo internal daemon http-auth-proxy` (`internal/httpauthproxy/`) behind `svcendpoint`'s authenticated loopback-TLS front and `yolo-jaild http-auth-proxy` inside the jail. On the host, [`fencedfile.go`](../../internal/httpauthproxy/fencedfile.go) reads `token_file` (`O_NOFOLLOW`, host UID, regular file, mode `0600`, `<= 8 KiB`), strips any jail-supplied `Authorization` / `Proxy-*` / `Yolo-*` headers, injects `Authorization: Bearer <token>`, blocks redirects, and flushes SSE streams. Neither the token path nor its bytes ever enter the jail.
2. **Pack-based and pack-free adoption paths already exist.** Any external or user-maintained Flapboard pack can declare `[http_proxy]` in its `loophole.toml` today (indeed, [`loophole-system.md`](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack) already uses `[allow.flapboard]` as its canonical example). For users who do not want to author a pack, [`pack-free-http-proxy.md`](pack-free-http-proxy.md) already covers workspace-scoped `[http_proxy.<name>]` entries directly in `~/.config/yolo-jail/config.toml`.
3. **Core stays service-agnostic.** Flapboard is a user-level external tool, not a yolo-jail core dependency. Hardcoding Flapboard or shipping `packs/flapboard` inside yolo-jail would violate core's generic loophole boundary. Wiring Flapboard's CLI to talk to the local `[http_proxy]` loopback listener instead of `/ctx/flapboard-token` belongs in the Flapboard pack or user config.

### Ordinary client compatibility is verified; automatic adoption remains unfinished

The adapter's `caller_token = true` authenticates a local Yolo capability, not the
upstream hub bearer. Keep that gate on. The installed Flapboard CLI already sends
`FLAPBOARD_TOKEN` as an ordinary bearer in default/`token` mode. Offline verification in
`TestFlapboardOrdinaryBearerThroughAuthenticatedAdapter`
([`flapboard-transparent-proxy-handoff.md#what-already-works`](flapboard-transparent-proxy-handoff.md#what-already-works))
exercises the real adapter, authenticated `svcendpoint` front, and host proxy with that
local capability and confirms wrong or missing capabilities fail 401. `FLAPBOARD_AUTH=proxy`
omits Authorization and is therefore the wrong mode, not evidence of a missing client feature.

The generic optional `[http_proxy.client_env]` declaration (`composeHTTPProxyClientEnv`,
`userEnvFileBody`, and `launchEnv`, exercised by
`TestHTTPProxyClientEnvReachesOrdinaryShellAndAttach`; see
[`flapboard-transparent-proxy-handoff.md#yolo-local-ordinary-shell-delivery-implemented`](flapboard-transparent-proxy-handoff.md#yolo-local-ordinary-shell-delivery-implemented))
projects the local URL/capability pair into confined shells through the private per-entry
channel. Existing gated pack env remains unchanged. Upstream project/role identity rulings
([`OQ-FBP1`](flapboard-transparent-proxy-handoff.md#OQ-FBP1)–[`OQ-FBP3`](flapboard-transparent-proxy-handoff.md#OQ-FBP3))
are settled in [`flapboard-transparent-proxy-handoff.md`](flapboard-transparent-proxy-handoff.md),
and core pair-grammar validation ([`FBP-D5`](flapboard-transparent-proxy-handoff.md#FBP-D5);
`fbp1`–`fbp3`: `48e4de7fd`, `e032b3122`, `8be5d8f08`) is landed on `main`; external pack
adoption, upstream receiver support,
[fetched-pack acceptance](../plans/BACKLOG.md#fetched-pack-acceptance), and real-host
witnesses remain open.
No new proxy-aware client mode or per-jail upstream credential lifecycle is required.

## 2. Part 2: Problem and current state for setup-scoped env

Part 2 of the saved idea asks to scope container-only transport environment variables (`host.containers.internal`, `/ctx/...`) to container setups so they do not leak into `host-self`.

The original behavior had two channels:

- **Config env was unscoped.** Config hydration now routes host, launch, and check consumers through `config.ResolveEnvForSetup`, retains ordered `env.layers` in `mergeEnvironmentLayers`, and validates inactive scopes in `validateReadableEnvironment` without reading their files. Use `[env.container]` for container-only hostnames or mounted paths; ordinary `[env]` remains unconditional.
- **Pack `[[env]]` only distinguishes host vs non-host.** [`envFold`](../../internal/packload/packload.go) in `internal/packload/packload.go` honors `jail_only = true` by skipping those entries when `atHost` is `true` (unconfined `yolo host` launches). However, `jail_only = true` still fires on `seatbelt-self` and `seatbelt-yolo-account` (`setup.KindGuest`), where container-only hostnames (`host.containers.internal`) and container bind mounts (`/ctx/...`) do not exist.

## 3. Settled contract for setup-scoped `[env]`

### 3.1 Setup-aware resolution and merge order (`SSE-D2`, `SSE-D3`)

Setup-scoped environment variables are evaluated using the single stdlib-only setup model in [`internal/setup`](../../internal/setup/setup.go) (`setup.Setup`, `setup.Confinement`, and `setup.Kind`):

- **Container scope definition (`SSE-D3`).** A container-scoped block matches when the active setup's `Confinement` is `podman` or `apple-container` (`setup.KindJail`). It never matches `host` (`host-self`) or non-container setups (`seatbelt`, `landlock`, `external`).
- **One setup-aware resolver everywhere (`SSE-D3`).** [`composeHostVarsWith`](../../internal/cli/host.go) in `internal/cli/host.go`, container and non-VM launch hydration in [`profilechannel.go`](../../internal/cli/run/profilechannel.go), and diagnostic commands in [`internal/cli/check/`](../../internal/cli/check/packs.go) all pass the active `setup.Setup` into the same setup-aware resolver (`config.ResolveEnvForSetup`), so `yolo`, `yolo host`, `yolo host env`, and `yolo check` never disagree on which variables are active.
- **Deterministic precedence within the existing two-set contract (`SSE-D2`).** Setup-scoped blocks preserve the public/private split ([`SE-D1`](../reference/providers.md#SE-D1)–[`SE-D15`](../reference/providers.md#SE-D15)) and per-layer walk order ([`RC-D50`](../reference/config/rulings.md#RC-D50)). Within each config layer (user, then workspace), unscoped `[env]` is applied first, followed by matching scoped blocks from broadest to narrowest specificity (confinement class such as `container`, then confinement technology such as `podman`, then exact setup name such as `podman-self`). Within any block, `sources`, `files`, `set`, and `unset` follow the existing `[env]` order, and `unset` removes a name from both public and private sets ([`SE-D4`](../reference/providers.md#SE-D4)).
- **Inactive blocks stay validated but dormant.** A scoped block whose target does not match the active setup contributes no variables, no removals, and no dotenv reads at runtime, but its syntax, keys, and target names are still validated by `yolo config check`, `yolo check`, and launch.

### 3.2 Scoped tables

Use `[env.container]`, `[env.guest]`, and `[env.host]` for confinement classes, and
`[env.for.<target>]` for a confinement identifier or a resolved built-in/custom setup name.
Each block has the same public and private fields as unscoped `[env]`. Matching order is
unscoped → class → confinement → exact setup, within each layer. If confinement and setup
names coincide, apply that target table once. Do not read files in inactive blocks.

```toml
[env.container.set]
CONTAINER_SERVICE_URL = "http://host.containers.internal:8080"

[env.for.podman-self.set]
EXAMPLE_MODE = "podman"
```

This does **not** make a mounted bearer file safe. Flapboard should use the proxy's local
listener with its local caller capability in ordinary `FLAPBOARD_TOKEN`, not a hub token-file mount (see [§1](#1-part-1-flapboard-auth-injecting-loophole-deliberately-not-duplicated)).

Packs retain `jail_only`; no `container_only` field is added. Service access belongs in the
existing generic proxy transport, which also works in native guests.

### 3.3 Ordered serialized env layers

The existing generic map merge loses env-block ownership. For example, these two layer
sequences produce identical merged tables but require different container values:

| User layer | Workspace layer | Required container `X` |
| :--- | :--- | :--- |
| `env.container.set.X = "scoped"` | `env.set.X = "unscoped"` | `unscoped` |
| `env.set.X = "unscoped"` | `env.container.set.X = "scoped"` | `scoped` |

Symbolic projection into ordinary scoped tables alone cannot generally recover the order.
A later unscoped dotenv file may or may not contain `X`; inspecting that file to compile
inactive targets violates dormancy, while replaying it after a scope can read it twice.
Enumerating today's exact setup names does not preserve behavior for new nested custom setups.

**Delegated implementation-architecture decision:** carry a single canonical ordered
`env.layers` array through merge and serialization. Each element is one env block, with the
same public/private/scoped fields as authored `[env]`; an element cannot contain `layers`.
Ordinary authored scoped tables remain the preferred input. The explicit layer form is also
supported input, not a secretly privileged generated syntax. Reject mixed `layers` and native
env fields, malformed elements and recursive layers with an exact config-edit remedy.

Merge concatenates layer sequences without generic list-union deduplication: A,B,A can be
meaningful. Preserve original source paths through lowering so diagnostics point to authored
tables rather than inventing origins. File operations stay symbolic until the selected setup
is hydrated; serialization must not read any dotenv file. Clones and nested serialization
preserve operation order. Existing list-reset and removal contracts require regression tests
before the representation is enabled.

This decision was approved by the repair supervisor under delegated implementation
authority after a representation spike reproduced the identical-merge counterexample
(pinned by `TestEnvLayersMergeSerializationCounterexample`). It is reversible by the owner
and is not a historical explicit owner ruling.

### 3.4 Inherited config and private env redaction (`SSE-D4`)

Setup-scoped `[env]` blocks must strictly obey settled owner ruling [`SE-D16`](../reference/providers.md#SE-D16) (*"nested jails get no special privs that the outer jail does not have"*) and its enforcement in [`internal/config/inherit.go`](../../internal/config/inherit.go):

- **`InheritPreflight` continues to exclude `env` whole.** `readableInheritCensus["env"]` remains `nested: true` only (`preflight: false`), so in-jail read-only preflight snapshots never receive `[env]` or any scoped `[env]` subtable.
- **`InheritNested` preserves only public fields and drops every `.secrets` subtable whole.** When `filterReadableInheritRoot` projects `"env"` for `InheritNested`, it copies only the public fields (`sources`, `files`, `set`, `unset`) of unscoped `[env]` and of any scoped `[env]` blocks in every ordered layer, and drops both `[env.secrets]` and any private `.secrets` subtable inside scoped `[env]` blocks whole so a nested jail never inherits private env entries.
- **Redaction covers scoped secrets identically.** [`internal/config/envprivateredact.go`](../../internal/config/envprivateredact.go) extends its path matching to redact `.secrets.set` inside scoped `[env]` subtables just as it redacts `env.secrets.set`.

Custom setup selectors do not cross the nested boundary: `[setups.*]` definitions are not
inherited, so nested projection also drops their `env.for.<custom-name>` blocks. Generic
class, confinement and built-in setup blocks remain available. This avoids invalid inherited
selectors without granting the nested launcher new setup capabilities. Tests serialize,
reload and validate the projected config, not merely resolve its variables.

### 3.5 Failure paths, degenerate inputs, and observability (`SSE-D5`)

- **Empty scoped `[env]` block:** Valid no-op.
- **Unknown scope target:** Refused by `yolo config check`, `yolo check`, and launch, naming the invalid target, the valid targets, and the `yolo config unset` command to remove it.
- **Unknown key inside a scoped `[env]` block:** Refused by config validation (no silent ignore).
- **Both-sets collision ([`SE-D2`](../reference/providers.md#SE-D2)):** A variable declared in both public and private sets across unscoped and active scoped blocks for the selected setup (for example, public in `[env]` and private in `[env.container.secrets]`, or vice versa) is a fatal error before anything is written, naming both places and the `--drop` remedy.
- **Workspace file boundary ([`SE-D5`](../reference/providers.md#SE-D5)):** Dotenv paths listed in a workspace-scoped `[env]` block must stay inside the workspace, and `hostScopedEnvSources` in [`internal/cli/host.go`](../../internal/cli/host.go) continues to refuse unanchored relative entries on `yolo host`.
- **Observability:** `yolo config check` validates every scoped block regardless of the current setup; `yolo host env` uses the host launch selector, including `--setup` and a host-valued `YOLO_SETUP`, and `yolo check` reports only the variables active for its selected setup; `yolo config why` attributes scoped variables to their exact TOML table path.

## 4. Risks and mitigations

| Risk | Mitigation |
| :--- | :--- |
| **Leaking private secrets into nested jails** if scoped `[env]` tables are copied verbatim in `InheritNested`. | Explicitly strip `.secrets` from every scoped `[env]` block in `filterReadableInheritRoot` and pin with unit tests obeying [`SE-D16`](../reference/providers.md#SE-D16) ([`SSE-D4`](#SSE-D4)). |
| **Silent drift between container, guest, and host resolution** if `yolo host` and `yolo` evaluate scoped `[env]` differently. | Route [`composeHostVarsWith`](../../internal/cli/host.go), [`profilechannel.go`](../../internal/cli/run/profilechannel.go), and `yolo check` through one shared setup-aware resolver in `internal/config` ([`SSE-D3`](#SSE-D3)). |
| **Conflating setup-scoped env with setup definitions** so `[setups.*]` becomes a kitchen-sink preset bag. | Keep setup-scoped env under `[env]` ([OQ-SSE1](#OQ-SSE1) Option A), leaving `[setups.*]` strictly `confinement` + `run_as` per [`named-setups.md`](../reference/named-setups.md#the-fields) and [`what-yolo-is.md`](../reference/what-yolo-is.md#the-confinement-dial). |
| **Container-only pack vars still reaching `seatbelt-self`** when a pack uses `jail_only = true`. | Keep pack gating unchanged; use `[http_proxy]` / `svcendpoint` for service transport. |

---

## 5. Decision Ledger

`SSE-D1`–`SSE-D5` are **designer's decisions** grounded in standing rulings ([`OQ-HP1`](../reference/loophole-system.md#oq-hp1)–[`OQ-HP4`](../reference/loophole-system.md#oq-hp4), [`SE-D1`](../reference/providers.md#SE-D1)–[`SE-D16`](../reference/providers.md#SE-D16), [`RC-D50`](../reference/config/rulings.md#RC-D50)). [`OQ-SSE1`](#OQ-SSE1) and [`OQ-SSE2`](#OQ-SSE2) (together with the `env.layers` representation in [§3.3](#33-ordered-serialized-env-layers)) are **delegated implementation decisions** selected by the repair supervisor under the owner's direct implementation request. None is a historical explicit owner ruling, and the owner may overturn any of them.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="SSE-D1"></a>`SSE-D1` | **Designer's decision (reversible by owner):** Do not add a Flapboard-specific loophole or `packs/flapboard` pack to yolo-jail core. Core's shipped declarative `[http_proxy]` loophole ([`loophole-system.md`](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack)) and the pack-free `[http_proxy.<name>]` design ([`pack-free-http-proxy.md`](pack-free-http-proxy.md)) already keep Flapboard's bearer token strictly on the host so `/ctx/flapboard-token` never enters the jail. | 2026-12-11 | [§1](#1-part-1-flapboard-auth-injecting-loophole-deliberately-not-duplicated) | N/A (already shipped) |
| <a id="SSE-D2"></a>`SSE-D2` | **Designer's decision (reversible by owner):** Setup-scoped `[env]` blocks follow the existing two-set public/private split ([`SE-D1`](../reference/providers.md#SE-D1)–[`SE-D15`](../reference/providers.md#SE-D15)) and per-layer walk order ([`RC-D50`](../reference/config/rulings.md#RC-D50)): within each layer (user, then workspace), unscoped `[env]` runs before matching scoped blocks in broadest-to-narrowest specificity order, `unset` removes from both sets ([`SE-D4`](../reference/providers.md#SE-D4)), and inactive scoped blocks remain validated but dormant. | 2026-12-11 | [§3.1](#31-setup-aware-resolution-and-merge-order-sse-d2-sse-d3) | Yes (`ResolveEnvForSetup`, `mergeEnvironmentLayers`) |
| <a id="SSE-D3"></a>`SSE-D3` | **Designer's decision (reversible by owner):** Evaluate setup-scoped `[env]` against `internal/setup` (`setup.Setup`, `setup.Confinement`, `setup.Kind`) through one shared setup-aware resolver called by [`composeHostVarsWith`](../../internal/cli/host.go), [`profilechannel.go`](../../internal/cli/run/profilechannel.go), and `yolo check`; container scope matches `podman` and `apple-container` (`setup.KindJail`) and never `host` or non-container setups. Obeys [`SE-D16`](../reference/providers.md#SE-D16) on nested inheritance via [`SSE-D4`](#SSE-D4). | 2026-12-11 | [§3.1](#31-setup-aware-resolution-and-merge-order-sse-d2-sse-d3) | Yes (`ResolveEnvForSetup`, `composeHostVarsWith`, `composePackChannel`) |
| <a id="SSE-D4"></a>`SSE-D4` | **Designer's decision (reversible by owner):** Obey settled owner ruling [`SE-D16`](../reference/providers.md#SE-D16) in [`internal/config/inherit.go`](../../internal/config/inherit.go): `InheritPreflight` continues to exclude `env` whole (`readableInheritCensus["env"]` stays `nested: true` only), `InheritNested` preserves only public fields (`sources`, `files`, `set`, `unset`) of unscoped and scoped `[env]` blocks while dropping every `.secrets` subtable whole, and [`envprivateredact.go`](../../internal/config/envprivateredact.go) redacts scoped `.secrets.set` identically to `env.secrets.set`. | 2026-12-11 | [§3.4](#34-inherited-config-and-private-env-redaction-sse-d4) | Yes (`FilterInherit`, `filterReadableInheritRoot`, `RedactPrivateEnvValues`) |
| <a id="SSE-D5"></a>`SSE-D5` | **Designer's decision (reversible by owner):** Refuse unknown scope targets, unknown keys inside scoped `[env]` blocks, workspace dotenv paths outside the workspace ([`SE-D5`](../reference/providers.md#SE-D5)), and public/private collisions across unscoped and active scoped blocks ([`SE-D2`](../reference/providers.md#SE-D2)); treat empty scoped blocks as valid no-ops; surface active scoped entries in `yolo host env`, `yolo check`, and `yolo config why`. | 2026-12-11 | [§3.5](#35-failure-paths-degenerate-inputs-and-observability-sse-d5) | Yes (`validateReadableEnvironment`, `configWhy`, `runConfigSecret`) |
| <a id="OQ-SSE1"></a>[`OQ-SSE1`](#OQ-SSE1) | **Delegated implementation decision (repair supervisor under owner's direct implementation request; reversible by owner, not a historical explicit owner ruling):** Select Option A — scoped subtables under `[env]` (`[env.container]`, `[env.guest]`, `[env.host]`, and `[env.for.<target>]`) carried through merge and serialization as canonical ordered `env.layers`, keeping `[setups.*]` strictly `confinement` + `run_as`. | 2026-12-14 | [§3.2](#32-scoped-tables), [§3.3](#33-ordered-serialized-env-layers) | Yes ([`setup-scoped-env.md#implementation-anchors-and-limits`](../reference/setup-scoped-env.md#implementation-anchors-and-limits)) |
| <a id="OQ-SSE2"></a>[`OQ-SSE2`](#OQ-SSE2) | **Delegated implementation decision (repair supervisor under owner's direct implementation request; reversible by owner, not a historical explicit owner ruling):** Select Option A — keep pack `[[env]]` at `jail_only = true` with no new pack `container_only` gate; host-service transport uses generic `[http_proxy]` / `svcendpoint` (and optional `[http_proxy.client_env]`), which works in both containers and native guests. | 2026-12-14 | [§3.2](#32-scoped-tables) | Yes (`envFold`, `composeHTTPProxyClientEnv`) |

---

## 6. Implementation hand-off

Follow [`flapboard-auth-loophole-and-setup-scoped-env-plan.md`](flapboard-auth-loophole-and-setup-scoped-env-plan.md) for the already-landed setup-scoped env file map, verification gates, fetched-pack acceptance (Task 5), and real-host witness (Task 6) tasks, and follow [`flapboard-transparent-proxy-handoff-plan.md`](flapboard-transparent-proxy-handoff-plan.md) for the landed core paired `<project>:<role>` valued-grant validation record (`fbp1`–`fbp4`) and remaining external Flapboard pack adoption and witness handoff.

- **Design closure:** All design decisions owned by this document (`SSE-D1`–`SSE-D5`, [`OQ-SSE1`](#OQ-SSE1), [`OQ-SSE2`](#OQ-SSE2), and ordered `env.layers`) and by [`flapboard-transparent-proxy-handoff.md`](flapboard-transparent-proxy-handoff.md) ([`OQ-FBP1`](flapboard-transparent-proxy-handoff.md#OQ-FBP1)–[`OQ-FBP3`](flapboard-transparent-proxy-handoff.md#OQ-FBP3), `FBP-D1`–`FBP-D5`) are settled at `status: accepted`, `stage: DECIDED` with zero open questions. No further owner decision or design-stage hold remains; remaining work is external build/adoption, acceptance, and real-host witness work in the named companion plans. Workers must not reopen the settled transport, pair-validation, or setup-scoped-env contracts while completing those tasks.
- **Companion Task 7 core landed (external handoff open):** [`flapboard-auth-loophole-and-setup-scoped-env-plan.md`](flapboard-auth-loophole-and-setup-scoped-env-plan.md) Task 7 treats [`OQ-FBP1`](flapboard-transparent-proxy-handoff.md#OQ-FBP1)–[`OQ-FBP3`](flapboard-transparent-proxy-handoff.md#OQ-FBP3) as settled and tracks the completed core sequence in [`flapboard-transparent-proxy-handoff-plan.md`](flapboard-transparent-proxy-handoff-plan.md): `fbp1` (`48e4de7fd`), `fbp2` (`e032b3122`), and `fbp3` (`8be5d8f08`), followed by post-landing `fbp4` recording landed status across the handoff documents. External Flapboard pack adoption and upstream receiver support remain open external handoffs.
- **Landed env, local-proxy delivery, and core pair validation:** Launch, host, and check call sites route through `config.ResolveEnvForSetup` (`internal/config/envsets.go`, paired with `internal/config/envlayers.go` `mergeEnvironmentLayers` and `internal/config/validationprojection.go` `validateReadableEnvironment`; wired at `composeHostVarsWith`, `composePackChannel`, `internal/cli/check/packs.go`, `internal/cli/check/entrypoint.go`, and `internal/cli/check/envoverrides.go`; covered by `TestHostLaunchResolvesSelectedSetupEnv`, `TestRunProfileChannelResolvesSelectedSetupEnv`, `TestPacksSectionResolvesSelectedSetupEnv`, and `TestEntrypointPreflightResolvesSelectedSetupEnv`). Nested inheritance strips every scoped secret and non-inherited custom setup target (`internal/config/inherit.go` `FilterInherit` / `filterReadableInheritRoot`, `internal/config/envprivateredact.go` `RedactPrivateEnvValues`; covered by `TestEnvLayersMergeSerializationCounterexample`, `TestEnvLayersRawGrammarRoundTripAndCustomTarget`, `TestNestedEnvProjectionReloadValidatesWithoutCustomSetups`, `TestEnvLayersAnchorAndFenceEveryInactiveScope`, and `TestAssembledConfigRedactsEveryScopedPrivateEnvValue`). Generic shell delivery is implemented in `internal/cli/run/httpproxyclientenv.go` (`composeHTTPProxyClientEnv`) and covered by `TestHTTPProxyClientEnvReachesOrdinaryShellAndAttach`; offline Flapboard bearer proxy-chain compatibility is covered by `internal/httpauthproxy/flapboard_test.go` (`TestFlapboardOrdinaryBearerThroughAuthenticatedAdapter`). Core `value_format = "pair"` valued-grant validation (`FBP-D5`) is landed across `internal/loopholedecl/grants.go` (`Grant.ValueFormat`, `ValidateGrantValues`), `internal/config/loopholegrants.go` (`loopholeRequestsOf`, `userSourcedRequestError`), `internal/cli/request.go` (`requestLoopholeKind`), and offline concurrent multi-project `{grant.<kind>}` header-isolation tests (`internal/httpauthproxy/proxy_pair_test.go`).
- **Recorded runtime observation and gaps:** As recorded 2026-12-14 in [`setup-scoped-env.md#setup-scoped-environment-variables`](../reference/setup-scoped-env.md#setup-scoped-environment-variables), a rootful Podman nested-to-nested launch exercised class and cross-layer precedence; that observation does not establish real rootless networking or macOS execution.
- **Remaining open work (external build, acceptance, and witnesses — not design):**
  1. External Flapboard pack adoption (`valued = true`, `value_format = "pair"`, and `{grant.<kind>}` assertion header injection while keeping `caller_token = true` and `[http_proxy.client_env]`) and upstream Flapboard receiver support (ceiling-narrowing `(project, role)` assertion verification).
  2. [Fetched-pack acceptance](../plans/BACKLOG.md#fetched-pack-acceptance) against a published, pinned external pack without a local clone, host CLI, legacy overrides, or real credentials (independent of upstream identity rollout and without automatic operator config migration).
  3. Real-host witness runs on rootless Linux Podman (reporting `podman info --format '{{.Host.Security.Rootless}}'` and `'{{.Host.RootlessNetworkCmd}}'`) and native macOS `seatbelt-self`, which cannot be synthesized inside a nested rootful container jail.
