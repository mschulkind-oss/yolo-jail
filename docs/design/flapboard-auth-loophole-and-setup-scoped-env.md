---
title: "Flapboard auth-injecting loophole and setup-scoped environment variables"
date: 2026-12-11
status: in-review
stage: DESIGN
next: "Complete combined verification; continue the separate project-representation brainstorming"
tags: [design, loopholes, http-proxy, env, setups, config]
summary: "Record why core's shipped declarative [http_proxy] loophole and pack-free [http_proxy] design already cover Flapboard bearer-token injection without a core Flapboard pack, and design setup-scoped [env] blocks so container-only transport variables never leak into host-self."
vantage:
  status-chip: true

---

# Flapboard auth-injecting loophole and setup-scoped environment variables

**Status:** Env implementation independently reviewed in the repair branch; combined landing gates remain. Ordinary authenticated Flapboard CLI behavior is verified offline; generic shell capability delivery is implemented; external pack adoption and upstream trusted identity remain unfinished.

**Decision attribution:** The repair supervisor selected both Option A choices under the owner’s direct implementation request. These are delegated implementation decisions, not historical explicit owner rulings.

> **In short.** Core's shipped declarative `[http_proxy]` loophole (and the in-flight pack-free `[http_proxy]` design) already keeps Flapboard's bearer token strictly on the host without adding Flapboard to core; the companion implementation adds setup-scoped `[env]` blocks in config so container-only transport variables (`host.containers.internal`, `/ctx/...`) never leak into `host-self` or non-container setups.

**Why it matters.** Unscoped `[env]` entries in user or workspace config apply to every setup, so pointing a container jail at `http://host.containers.internal:8080` or `/ctx/flapboard-token` breaks `yolo host` (`host-self`) and `seatbelt-self` launches that share the same config.

**The shape.** Keep Part 1 deliberately out of yolo-jail core by reusing declarative `[http_proxy]` ([`SSE-D1`](#SSE-D1)), add setup-aware `[env]` hydration backed by `internal/setup` ([`SSE-D2`](#SSE-D2), [`SSE-D3`](#SSE-D3)), preserve [`SE-D16`](../reference/providers.md#SE-D16) nested-jail secret isolation ([`SSE-D4`](#SSE-D4)), using the scoped tables and unchanged pack gate settled below.

**Cost.** Adds setup-scoped tables to `[env]` schema validation, hydration, nested-config projection, private-env redaction, and `yolo config why` / `yolo check` diagnostics.

**Start at [§3](#3-proposed-shape-for-setup-scoped-env)** for the resolution rules and TOML shape. Delegated implementation choices are in [§5](#5-settled-implementation-choices).

**Needs your ruling:** None for the implemented env and generic transport. Project-role
representation is being discussed in the [companion handoff](flapboard-transparent-proxy-handoff.md);
the earlier jail-attribution proposal is not a settled authorization design.

**Reads with:** [`flapboard-auth-loophole-and-setup-scoped-env-plan.md`](flapboard-auth-loophole-and-setup-scoped-env-plan.md) (implementation plan), [`loophole-system.md`](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack) (shipped declarative `[http_proxy]` contract), [`pack-free-http-proxy.md`](pack-free-http-proxy.md) (pack-free `[http_proxy.<name>]` user-config design), [`named-setups.md`](../reference/named-setups.md) (setup model and `confinement` values), [`providers.md`](../reference/providers.md#the-two-env-sets-public-and-private) (public/private `[env]` sets and [`SE-D1`](../reference/providers.md#SE-D1)–[`SE-D16`](../reference/providers.md#SE-D16)), and [`item-idea-7ec1b8bf06.txt`](../intake/item-idea-7ec1b8bf06.txt) (saved request).

---

The implemented env behavior is documented in the [shipped setup-scoped env reference](../reference/setup-scoped-env.md).
This two-part document remains active for shell-projection review and external identity adoption
and remaining combined verification; it is not replaced by the env reference.

## 1. Part 1: Flapboard auth-injecting loophole (deliberately not duplicated)

Part 1 of the saved request asks for a forwarding/auth-injecting loophole so the host injects the Flapboard bearer token on the host side and `/ctx/flapboard-token` never enters the jail.

**No new core loophole mechanism and no `packs/flapboard` pack will be built in yolo-jail ([`SSE-D1`](#SSE-D1))**, for three reasons:

1. **Core already ships declarative `[http_proxy]` loopholes.** Graduated into [`loophole-system.md`](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack) under [`OQ-HP1`](../reference/loophole-system.md#oq-hp1)–[`OQ-HP4`](../reference/loophole-system.md#oq-hp4), core runs `yolo internal daemon http-auth-proxy` (`internal/httpauthproxy/`) behind `svcendpoint`'s authenticated loopback-TLS front and `yolo-jaild http-auth-proxy` inside the jail. On the host, [`fencedfile.go`](../../internal/httpauthproxy/fencedfile.go) reads `token_file` (`O_NOFOLLOW`, host UID, regular file, mode `0600`, `<= 8 KiB`), strips any jail-supplied `Authorization` / `Proxy-*` / `Yolo-*` headers, injects `Authorization: Bearer <token>`, blocks redirects, and flushes SSE streams. Neither the token path nor its bytes ever enter the jail.
2. **Pack-based and pack-free adoption paths already exist.** Any external or user-maintained Flapboard pack can declare `[http_proxy]` in its `loophole.toml` today (indeed, [`loophole-system.md`](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack) already uses `[allow.flapboard]` as its canonical example). For users who do not want to author a pack, [`pack-free-http-proxy.md`](pack-free-http-proxy.md) already covers workspace-scoped `[http_proxy.<name>]` entries directly in `~/.config/yolo-jail/config.toml`.
3. **Core stays service-agnostic.** Flapboard is a user-level external tool, not a yolo-jail core dependency. Hardcoding Flapboard or shipping `packs/flapboard` inside yolo-jail would violate core's generic loophole boundary. Wiring Flapboard's CLI to talk to the local `[http_proxy]` loopback listener instead of `/ctx/flapboard-token` belongs in the Flapboard pack or user config.

### Ordinary client compatibility is verified; automatic adoption remains unfinished

The adapter's `caller_token = true` authenticates a local Yolo capability, not the
upstream hub bearer. Keep that gate on. The installed Flapboard CLI already sends
`FLAPBOARD_TOKEN` as an ordinary bearer in default/`token` mode. Offline tests through
the real adapter, authenticated `svcendpoint` front and host proxy succeed with that
local capability; wrong/missing capabilities fail 401. `FLAPBOARD_AUTH=proxy` omits
Authorization and is therefore the wrong mode, not evidence of a missing client feature.

The generic optional `[http_proxy.client_env]` declaration now projects the local
URL/capability pair into confined shells through the private per-entry channel. Existing
gated pack env remains unchanged. External pack adoption and the hub's agreed named-token
authority for trusted jail metadata remain unimplemented.
See the [measured support and upstream handoff](flapboard-transparent-proxy-handoff.md)
for evidence, exact configuration hooks, the agreed but unimplemented upstream metadata contract and the
implemented generic shell-delivery contract. No new proxy-aware client mode or per-jail
upstream credential lifecycle is required.

## 2. Part 2: Problem and current state for setup-scoped env

Part 2 of the saved idea asks to scope container-only transport environment variables (`host.containers.internal`, `/ctx/...`) to container setups so they do not leak into `host-self`.

The original behavior had two channels:

- **Config env was unscoped.** The repair now routes host, launch and check hydration through `config.ResolveEnvForSetup`, retains ordered `env.layers` at merge boundaries, and validates inactive scopes without reading their files. Use `[env.container]` for container-only hostnames or mounted paths; ordinary `[env]` remains unconditional.
- **Pack `[[env]]` only distinguishes host vs non-host.** [`envFold`](../../internal/packload/packload.go) in `internal/packload/packload.go` honors `jail_only = true` by skipping those entries when `atHost` is `true` (unconfined `yolo host` launches). However, `jail_only = true` still fires on `seatbelt-self` and `seatbelt-yolo-account` (`setup.KindGuest`), where container-only hostnames (`host.containers.internal`) and container bind mounts (`/ctx/...`) do not exist.

## 3. Proposed shape for setup-scoped `[env]`

### 3.1 Setup-aware resolution and merge order (`SSE-D2`, `SSE-D3`)

Setup-scoped environment variables are evaluated using the single stdlib-only setup model in [`internal/setup`](../../internal/setup/setup.go) (`setup.Setup`, `setup.Confinement`, and `setup.Kind`):

- **Container scope definition (`SSE-D3`).** A container-scoped block matches when the active setup's `Confinement` is `podman` or `apple-container` (`setup.KindJail`). It never matches `host` (`host-self`) or non-container setups (`seatbelt`, `landlock`, `external`).
- **One setup-aware resolver everywhere (`SSE-D3`).** [`composeHostVarsWith`](../../internal/cli/host.go) in `internal/cli/host.go`, container and non-VM launch hydration in [`profilechannel.go`](../../internal/cli/run/profilechannel.go), and diagnostic commands in [`internal/cli/check/`](../../internal/cli/check/packs.go) all pass the active `setup.Setup` into the same setup-aware resolver (`config.ResolveEnvForSetup` or an extended `config.ResolveEnv`), so `yolo`, `yolo host`, `yolo host env`, and `yolo check` never disagree on which variables are active.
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

This decision was approved by the repair supervisor after a representation spike reproduced
the identical-merge counterexample. It is not a historical explicit owner ruling.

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

## 5. Settled implementation choices

<a id="OQ-SSE1"></a>**OQ-SSE1:** Scoped subtables under `[env]`, as specified in [§3.2](#32-scoped-tables).

<a id="OQ-SSE2"></a>**OQ-SSE2:** Keep pack `[[env]]` unchanged. No new pack container gate.

Both choices were selected by the repair supervisor under delegated implementation authority.

---

## 6. Decision Ledger

All `SSE-D*` rows below are **designer's decisions** grounded in standing rulings ([`OQ-HP1`](../reference/loophole-system.md#oq-hp1)–[`OQ-HP4`](../reference/loophole-system.md#oq-hp4), [`SE-D1`](../reference/providers.md#SE-D1)–[`SE-D16`](../reference/providers.md#SE-D16), [`RC-D50`](../reference/config/rulings.md#RC-D50)); none is an owner ruling, and the owner may overturn any of them.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="SSE-D1"></a>`SSE-D1` | **Designer's decision (reversible by owner):** Do not add a Flapboard-specific loophole or `packs/flapboard` pack to yolo-jail core. Core's shipped declarative `[http_proxy]` loophole ([`loophole-system.md`](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack)) and the pack-free `[http_proxy.<name>]` design ([`pack-free-http-proxy.md`](pack-free-http-proxy.md)) already keep Flapboard's bearer token strictly on the host so `/ctx/flapboard-token` never enters the jail. | 2026-12-11 | [§1](#1-part-1-flapboard-auth-injecting-loophole-deliberately-not-duplicated) | N/A (already shipped) |
| <a id="SSE-D2"></a>`SSE-D2` | **Designer's decision (reversible by owner):** Setup-scoped `[env]` blocks follow the existing two-set public/private split ([`SE-D1`](../reference/providers.md#SE-D1)–[`SE-D15`](../reference/providers.md#SE-D15)) and per-layer walk order ([`RC-D50`](../reference/config/rulings.md#RC-D50)): within each layer (user, then workspace), unscoped `[env]` runs before matching scoped blocks in broadest-to-narrowest specificity order, `unset` removes from both sets ([`SE-D4`](../reference/providers.md#SE-D4)), and inactive scoped blocks remain validated but dormant. | 2026-12-11 | [§3.1](#31-setup-aware-resolution-and-merge-order-sse-d2-sse-d3) | Yes (repair branch) |
| <a id="SSE-D3"></a>`SSE-D3` | **Designer's decision (reversible by owner):** Evaluate setup-scoped `[env]` against `internal/setup` (`setup.Setup`, `setup.Confinement`, `setup.Kind`) through one shared setup-aware resolver called by [`composeHostVarsWith`](../../internal/cli/host.go), [`profilechannel.go`](../../internal/cli/run/profilechannel.go), and `yolo check`; container scope matches `podman` and `apple-container` (`setup.KindJail`) and never `host` or non-container setups. Obeys [`SE-D16`](../reference/providers.md#SE-D16) on nested inheritance via [`SSE-D4`](#SSE-D4). | 2026-12-11 | [§3.1](#31-setup-aware-resolution-and-merge-order-sse-d2-sse-d3) | Yes (repair branch) |
| <a id="SSE-D4"></a>`SSE-D4` | **Designer's decision (reversible by owner):** Obey settled owner ruling [`SE-D16`](../reference/providers.md#SE-D16) in [`internal/config/inherit.go`](../../internal/config/inherit.go): `InheritPreflight` continues to exclude `env` whole (`readableInheritCensus["env"]` stays `nested: true` only), `InheritNested` preserves only public fields (`sources`, `files`, `set`, `unset`) of unscoped and scoped `[env]` blocks while dropping every `.secrets` subtable whole, and [`envprivateredact.go`](../../internal/config/envprivateredact.go) redacts scoped `.secrets.set` identically to `env.secrets.set`. | 2026-12-11 | [§3.4](#34-inherited-config-and-private-env-redaction-sse-d4) | Yes (repair branch) |
| <a id="SSE-D5"></a>`SSE-D5` | **Designer's decision (reversible by owner):** Refuse unknown scope targets, unknown keys inside scoped `[env]` blocks, workspace dotenv paths outside the workspace ([`SE-D5`](../reference/providers.md#SE-D5)), and public/private collisions across unscoped and active scoped blocks ([`SE-D2`](../reference/providers.md#SE-D2)); treat empty scoped blocks as valid no-ops; surface active scoped entries in `yolo host env`, `yolo check`, and `yolo config why`. | 2026-12-11 | [§3.5](#35-failure-paths-degenerate-inputs-and-observability-sse-d5) | Yes (repair branch) |

---

## 7. Implementation hand-off

Follow the [companion plan](flapboard-auth-loophole-and-setup-scoped-env-plan.md).
Launch, host and diagnostic call sites now share setup-aware hydration; nested inheritance
strips every scoped secret. Unit tests cover merge/serialization counterexamples, raw layers,
custom-target omission at the nested boundary and inactive path fences. A matched nested Podman launch verified class and
cross-layer precedence. This does not verify macOS or real rootless networking. Real client
adoption still requires [external pack adoption and trusted identity agreement](#ordinary-client-compatibility-is-verified-automatic-adoption-remains-unfinished); no operator config
was migrated.
