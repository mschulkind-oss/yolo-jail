---
title: "Flapboard auth-injecting loophole and setup-scoped environment variables"
date: 2026-12-11
status: draft
stage: DESIGN
next: "Rule OQ-SSE1 (TOML shape and target granularity for setup-scoped [env]) and OQ-SSE2 (whether pack [[env]] also needs a container-only gate), then compact rulings and cut build items"
tags: [design, loopholes, http-proxy, env, setups, config]
summary: "Record why core's shipped declarative [http_proxy] loophole and pack-free [http_proxy] design already cover Flapboard bearer-token injection without a core Flapboard pack, and design setup-scoped [env] blocks so container-only transport variables never leak into host-self."
vantage:
  status-chip: true
design-audit:
  content-sha256: "49ad2bc6e813d33c93acd75fbb3d750197038f3f640fd2f4cab9223b2dda0c80"
  open-oqs:
    - OQ-SSE1
    - OQ-SSE2
---

# Flapboard auth-injecting loophole and setup-scoped environment variables

**Status:** 2026-12-11. Nothing built. Evidence verified at `0062d68`.

> **In short.** Core's shipped declarative `[http_proxy]` loophole (and the in-flight pack-free `[http_proxy]` design) already keeps Flapboard's bearer token strictly on the host without adding Flapboard to core; the genuinely missing capability is setup-scoped `[env]` blocks in config so container-only transport variables (`host.containers.internal`, `/ctx/...`) never leak into `host-self` or non-container setups.

**Why it matters.** Today, `[env]` entries in user or workspace config apply to every setup unconditionally, so pointing a container jail at `http://host.containers.internal:8080` or `/ctx/flapboard-token` breaks `yolo host` (`host-self`) and `seatbelt-self` launches that share the same config.

**The shape.** Keep Part 1 deliberately out of yolo-jail core by reusing declarative `[http_proxy]` ([`SSE-D1`](#SSE-D1)), add setup-aware `[env]` hydration backed by `internal/setup` ([`SSE-D2`](#SSE-D2), [`SSE-D3`](#SSE-D3)), preserve [`SE-D16`](../reference/providers.md#SE-D16) nested-jail secret isolation ([`SSE-D4`](#SSE-D4)), and settle the TOML shape and pack-level scope via [OQ-SSE1](#OQ-SSE1) and [OQ-SSE2](#OQ-SSE2).

**Cost.** Adds setup-scoped tables to `[env]` schema validation, hydration, nested-config projection, private-env redaction, and `yolo config why` / `yolo check` diagnostics.

**Start at [§3](#3-proposed-shape-for-setup-scoped-env)** — the resolution rules and TOML options. The owner decisions are in [§5](#5-open-questions).

**Needs your ruling:** [OQ-SSE1](#OQ-SSE1), [OQ-SSE2](#OQ-SSE2).

**Reads with:** [`flapboard-auth-loophole-and-setup-scoped-env-plan.md`](flapboard-auth-loophole-and-setup-scoped-env-plan.md) (the implementation plan's seed — incomplete while [OQ-SSE1](#OQ-SSE1) and [OQ-SSE2](#OQ-SSE2) are open), [`loophole-system.md`](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack) (shipped declarative `[http_proxy]` contract), [`pack-free-http-proxy.md`](pack-free-http-proxy.md) (pack-free `[http_proxy.<name>]` user-config design), [`named-setups.md`](../reference/named-setups.md) (setup model and `confinement` values), [`providers.md`](../reference/providers.md#the-two-env-sets-public-and-private) (public/private `[env]` sets and [`SE-D1`](../reference/providers.md#SE-D1)–[`SE-D16`](../reference/providers.md#SE-D16)), and [`item-idea-7ec1b8bf06.txt`](../intake/item-idea-7ec1b8bf06.txt) (verbatim saved idea).

---

## 1. Part 1 — Flapboard auth-injecting loophole (deliberately not duplicated)

Part 1 of the saved idea (`YOLO-JAIL-16`, sibling `FLAPBOARD-16`) asks for a forwarding/auth-injecting loophole so the host injects the Flapboard bearer token on the host side and `/ctx/flapboard-token` never enters the jail.

**No new core loophole mechanism and no `packs/flapboard` pack will be built in yolo-jail ([`SSE-D1`](#SSE-D1))**, for three reasons:

1. **Core already ships declarative `[http_proxy]` loopholes.** Graduated into [`loophole-system.md`](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack) under [`OQ-HP1`](../reference/loophole-system.md#oq-hp1)–[`OQ-HP4`](../reference/loophole-system.md#oq-hp4), core runs `yolo internal daemon http-auth-proxy` (`internal/httpauthproxy/`) behind `svcendpoint`'s authenticated loopback-TLS front and `yolo-jaild http-auth-proxy` inside the jail. On the host, [`fencedfile.go`](../../internal/httpauthproxy/fencedfile.go) reads `token_file` (`O_NOFOLLOW`, host UID, regular file, mode `0600`, `<= 8 KiB`), strips any jail-supplied `Authorization` / `Proxy-*` / `Yolo-*` headers, injects `Authorization: Bearer <token>`, blocks redirects, and flushes SSE streams. Neither the token path nor its bytes ever enter the jail.
2. **Pack-based and pack-free adoption paths already exist.** Any external or user-maintained Flapboard pack can declare `[http_proxy]` in its `loophole.toml` today (indeed, [`loophole-system.md`](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack) already uses `[allow.flapboard]` as its canonical example). For users who do not want to author a pack, [`pack-free-http-proxy.md`](pack-free-http-proxy.md) already covers workspace-scoped `[http_proxy.<name>]` entries directly in `~/.config/yolo-jail/config.toml`.
3. **Core stays service-agnostic.** Flapboard is a user-level external tool, not a yolo-jail core dependency. Hardcoding Flapboard or shipping `packs/flapboard` inside yolo-jail would violate core's generic loophole boundary. Wiring Flapboard's CLI to talk to the local `[http_proxy]` loopback listener instead of `/ctx/flapboard-token` belongs in the Flapboard pack or user config (`FLAPBOARD-16`).

## 2. Part 2 — Problem and current state for setup-scoped env

Part 2 of the saved idea asks to scope container-only transport environment variables (`host.containers.internal`, `/ctx/...`) to container setups so they do not leak into `host-self`.

Today, yolo-jail has two environment channels, and neither solves user- or workspace-level container-only variables:

- **Config `[env]` and `[env.secrets]` have no setup scoping.** User config (`~/.config/yolo-jail/config.toml`) and workspace config (`yolo-jail.toml`) declare flat `[env]` (`files`, `set`, `unset`, `sources`) and `[env.secrets]` (`files`, `set`) tables ([`providers.md`](../reference/providers.md#the-two-env-sets-public-and-private)). Both [`composeHostVarsWith`](../../internal/cli/host.go) in `internal/cli/host.go` and container/guest launch hydration in [`profilechannel.go`](../../internal/cli/run/profilechannel.go) call [`config.ResolveEnv`](../../internal/config/envsets.go) without passing the active setup. Any container-only variable placed in `[env]` — such as `FLAPBOARD_URL = "http://host.containers.internal:8080"` or `FLAPBOARD_TOKEN_FILE = "/ctx/flapboard-token"` — therefore leaks into `host-self` (`yolo host`) and into non-container setups (`seatbelt-self`, `seatbelt-yolo-account`).
- **Pack `[[env]]` only distinguishes host vs non-host.** [`envFold`](../../internal/packload/packload.go) in `internal/packload/packload.go` honors `jail_only = true` by skipping those entries when `atHost` is `true` (unconfined `yolo host` launches). However, `jail_only = true` still fires on `seatbelt-self` and `seatbelt-yolo-account` (`setup.KindGuest`), where container-only hostnames (`host.containers.internal`) and container bind mounts (`/ctx/...`) do not exist.

## 3. Proposed shape for setup-scoped `[env]`

### 3.1 Setup-aware resolution and merge order (`SSE-D2`, `SSE-D3`)

Setup-scoped environment variables are evaluated using the single stdlib-only setup model in [`internal/setup`](../../internal/setup/setup.go) (`setup.Setup`, `setup.Confinement`, and `setup.Kind`):

- **Container scope definition (`SSE-D3`).** A container-scoped block matches when the active setup's `Confinement` is `podman` or `apple-container` (`setup.KindJail`). It never matches `host` (`host-self`) or non-container setups (`seatbelt`, `landlock`, `external`).
- **One setup-aware resolver everywhere (`SSE-D3`).** [`composeHostVarsWith`](../../internal/cli/host.go) in `internal/cli/host.go`, container and non-VM launch hydration in [`profilechannel.go`](../../internal/cli/run/profilechannel.go), and diagnostic commands in [`internal/cli/check/`](../../internal/cli/check/packs.go) all pass the active `setup.Setup` into the same setup-aware resolver (`config.ResolveEnvForSetup` or an extended `config.ResolveEnv`), so `yolo`, `yolo host`, `yolo host env`, and `yolo check` never disagree on which variables are active.
- **Deterministic precedence within the existing two-set contract (`SSE-D2`).** Setup-scoped blocks preserve the public/private split ([`SE-D1`](../reference/providers.md#SE-D1)–[`SE-D15`](../reference/providers.md#SE-D15)) and per-layer walk order ([`RC-D50`](../reference/config/rulings.md#RC-D50)). Within each config layer (user, then workspace), unscoped `[env]` is applied first, followed by matching scoped blocks from broadest to narrowest specificity (confinement class such as `container`, then confinement technology such as `podman`, then exact setup name such as `podman-self`). Within any block, `sources`, `files`, `set`, and `unset` follow the existing `[env]` order, and `unset` removes a name from both public and private sets ([`SE-D4`](../reference/providers.md#SE-D4)).
- **Inactive blocks stay validated but dormant.** A scoped block whose target does not match the active setup contributes no variables, no removals, and no dotenv reads at runtime, but its syntax, keys, and target names are still validated by `yolo config check`, `yolo check`, and launch.

### 3.2 Candidate TOML shapes (pending [OQ-SSE1](#OQ-SSE1))

The exact TOML syntax and target granularity are an owner decision ([OQ-SSE1](#OQ-SSE1)):

| Option | Example syntax | Works in workspace config? | Respects `[setups.*]` boundary? | Nested inheritance ([`SE-D16`](../reference/providers.md#SE-D16)) |
| :--- | :--- | :--- | :--- | :--- |
| **A. Scoped subtables under `[env]`** | `[env.container]` (and optionally `[env.host]`, `[env.guest]`, or `[env.for.<target>]`) with `files`, `set`, `unset`, `sources`, and `.secrets` | Yes — both user and workspace configs own `[env]` | Yes — `[setups.<name>]` stays strictly `confinement` + `run_as` ([`named-setups.md`](../reference/named-setups.md#the-fields)) | Cleanly projected inside `filterReadableInheritRoot("env", ...)` per [`SSE-D4`](#SSE-D4) |
| **B. `[setups.<name>.env]` inside setup tables** | `[setups.podman-self.env]` | No — `[setups.*]` is user-scope only (`validateSetups`) | No — turns a setup from `confinement` + `run_as` into a general preset and collides with refusing redefinition of built-in setups | Requires new inheritance rules outside `env` |
| **C. Predicate array `[[env.scoped]]`** | `[[env.scoped]]` with `when_confinement = ["podman", "apple-container"]` or `when_setup = [...]` | Yes | Yes | Projected inside `env`, but harder to edit with `yolo config set` / `unset` than named subtables |

### 3.3 Inherited config and private env redaction (`SSE-D4`)

Setup-scoped `[env]` blocks must strictly obey settled owner ruling [`SE-D16`](../reference/providers.md#SE-D16) (*"nested jails get no special privs that the outer jail does not have"*) and its enforcement in [`internal/config/inherit.go`](../../internal/config/inherit.go):

- **`InheritPreflight` continues to exclude `env` whole.** `readableInheritCensus["env"]` remains `nested: true` only (`preflight: false`), so in-jail read-only preflight snapshots never receive `[env]` or any scoped `[env]` subtable.
- **`InheritNested` preserves only public fields and drops every `.secrets` subtable whole.** When `filterReadableInheritRoot` projects `"env"` for `InheritNested`, it copies only the public fields (`sources`, `files`, `set`, `unset`) of unscoped `[env]` and of any scoped `[env]` blocks, and drops both `[env.secrets]` and any private `.secrets` subtable inside scoped `[env]` blocks whole so a nested jail never inherits private env entries.
- **Redaction covers scoped secrets identically.** [`internal/config/envprivateredact.go`](../../internal/config/envprivateredact.go) extends its path matching to redact `.secrets.set` inside scoped `[env]` subtables just as it redacts `env.secrets.set`.

### 3.4 Failure paths, degenerate inputs, and observability (`SSE-D5`)

- **Empty scoped `[env]` block:** Valid no-op.
- **Unknown scope target:** Refused by `yolo config check`, `yolo check`, and launch, naming the invalid target, the valid targets, and the `yolo config unset` command to remove it.
- **Unknown key inside a scoped `[env]` block:** Refused by config validation (no silent ignore).
- **Both-sets collision ([`SE-D2`](../reference/providers.md#SE-D2)):** A variable declared in both public and private sets across unscoped and active scoped blocks for the selected setup (for example, public in `[env]` and private in `[env.container.secrets]`, or vice versa) is a fatal error before anything is written, naming both places and the `--drop` remedy.
- **Workspace file boundary ([`SE-D5`](../reference/providers.md#SE-D5)):** Dotenv paths listed in a workspace-scoped `[env]` block must stay inside the workspace, and `hostScopedEnvSources` in [`internal/cli/host.go`](../../internal/cli/host.go) continues to refuse unanchored relative entries on `yolo host`.
- **Observability:** `yolo config check` validates every scoped block regardless of the current setup; `yolo host env` and `yolo check` report only the variables active for the selected setup; `yolo config why` attributes scoped variables to their exact TOML table path.

## 4. Risks and mitigations

| Risk | Mitigation |
| :--- | :--- |
| **Leaking private secrets into nested jails** if scoped `[env]` tables are copied verbatim in `InheritNested`. | Explicitly strip `.secrets` from every scoped `[env]` block in `filterReadableInheritRoot` and pin with unit tests obeying [`SE-D16`](../reference/providers.md#SE-D16) ([`SSE-D4`](#SSE-D4)). |
| **Silent drift between container, guest, and host resolution** if `yolo host` and `yolo` evaluate scoped `[env]` differently. | Route [`composeHostVarsWith`](../../internal/cli/host.go), [`profilechannel.go`](../../internal/cli/run/profilechannel.go), and `yolo check` through one shared setup-aware resolver in `internal/config` ([`SSE-D3`](#SSE-D3)). |
| **Conflating setup-scoped env with setup definitions** so `[setups.*]` becomes a kitchen-sink preset bag. | Keep setup-scoped env under `[env]` ([OQ-SSE1](#OQ-SSE1) Option A leaning), leaving `[setups.*]` strictly `confinement` + `run_as` per [`named-setups.md`](../reference/named-setups.md#the-fields) and [`what-yolo-is.md`](../reference/what-yolo-is.md#the-confinement-dial). |
| **Container-only pack vars still reaching `seatbelt-self`** when a pack uses `jail_only = true`. | Tracked explicitly in [OQ-SSE2](#OQ-SSE2) so the owner decides whether packs should gain a container-only gate or migrate to `[http_proxy]` / `svcendpoint`. |

## 5. Open Questions

1. 💬 **OQ-SSE1: Where should setup-scoped environment variables live in TOML config, and what targets should they accept?**

   Suppose a user puts `FLAPBOARD_URL = "http://host.containers.internal:8080"` in `~/.config/yolo-jail/config.toml` so Podman and Apple Container jails receive it while `host-self` and `seatbelt-self` do not. Under **Option A (scoped subtables under `[env]`)**, config uses subtables such as `[env.container]` (matching `podman` and `apple-container`) and optionally `[env.host]` / `[env.guest]` or `[env.for.<setup-or-confinement>]`, working in both user and workspace configs while obeying [`SE-D16`](../reference/providers.md#SE-D16) in `InheritNested`. Under **Option B (`[setups.<name>.env]`)**, env lives inside user-only setup definitions. Under **Option C (`[[env.scoped]]`)**, a list of predicate tables matches `when_confinement` or `when_setup`. See [§3.2](#32-candidate-toml-shapes-pending-oq-sse1).

   <!-- vantage: question id=OQ-SSE1 leaning="Option A — scoped subtables under [env] (starting with confinement classes [env.container], [env.guest], [env.host], plus optional [env.for.<name>] for exact confinement/setup targeting) so both user and workspace configs work and [setups.*] stays strictly confinement + run_as." -->

   _Leaning:_ Option A — scoped subtables under `[env]` (starting with confinement classes `[env.container]`, `[env.guest]`, `[env.host]`, plus optional `[env.for.<name>]` for exact confinement/setup targeting) so both user and workspace configs work and `[setups.*]` stays strictly `confinement` + `run_as`.

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 **OQ-SSE2: Should pack `[[env]]` contributions also gain a container-only gate alongside `jail_only = true`?**

   Today, pack `[[env]]` supports `jail_only = true` ([`envFold`](../../internal/packload/packload.go)), which withholds variables from `yolo host` (`host-self`) but still delivers them to `seatbelt-self` and `seatbelt-yolo-account` where container-only paths (`/ctx/...`) and hostnames (`host.containers.internal`) do not exist. Under **Option A (user/workspace `[env]` only)**, pack `[[env]]` stays at `jail_only = true` because packs exposing host services should use `[http_proxy]` or `svcendpoint` loopback addresses rather than container-only transport env. Under **Option B (add `container_only = true` on pack `[[env]]`)**, packs can also gate container-specific env cleanly away from `seatbelt-self` and `seatbelt-yolo-account`.

   <!-- vantage: question id=OQ-SSE2 leaning="Option A — keep pack [[env]] at jail_only = true for now and solve setup-scoped env in user/workspace [env], since packs should use [http_proxy] or svcendpoint loopback addresses rather than container-only transport env." -->

   _Leaning:_ Option A — keep pack `[[env]]` at `jail_only = true` for now and solve setup-scoped env in user/workspace `[env]`, since packs should use `[http_proxy]` or `svcendpoint` loopback addresses rather than container-only transport env.

   **Answer:**
   > _(empty — fill in when decided)_

---

## 6. Decision Ledger

All `SSE-D*` rows below are **designer's decisions** grounded in standing rulings ([`OQ-HP1`](../reference/loophole-system.md#oq-hp1)–[`OQ-HP4`](../reference/loophole-system.md#oq-hp4), [`SE-D1`](../reference/providers.md#SE-D1)–[`SE-D16`](../reference/providers.md#SE-D16), [`RC-D50`](../reference/config/rulings.md#RC-D50)); none is an owner ruling, and the owner may overturn any of them.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="SSE-D1"></a>`SSE-D1` | **Designer's decision (reversible by owner):** Do not add a Flapboard-specific loophole or `packs/flapboard` pack to yolo-jail core. Core's shipped declarative `[http_proxy]` loophole ([`loophole-system.md`](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack)) and the pack-free `[http_proxy.<name>]` design ([`pack-free-http-proxy.md`](pack-free-http-proxy.md)) already keep Flapboard's bearer token strictly on the host so `/ctx/flapboard-token` never enters the jail. | 2026-12-11 | [§1](#1-part-1--flapboard-auth-injecting-loophole-deliberately-not-duplicated) | N/A (already shipped) |
| <a id="SSE-D2"></a>`SSE-D2` | **Designer's decision (reversible by owner):** Setup-scoped `[env]` blocks follow the existing two-set public/private split ([`SE-D1`](../reference/providers.md#SE-D1)–[`SE-D15`](../reference/providers.md#SE-D15)) and per-layer walk order ([`RC-D50`](../reference/config/rulings.md#RC-D50)): within each layer (user, then workspace), unscoped `[env]` runs before matching scoped blocks in broadest-to-narrowest specificity order, `unset` removes from both sets ([`SE-D4`](../reference/providers.md#SE-D4)), and inactive scoped blocks remain validated but dormant. | 2026-12-11 | [§3.1](#31-setup-aware-resolution-and-merge-order-sse-d2-sse-d3) | No |
| <a id="SSE-D3"></a>`SSE-D3` | **Designer's decision (reversible by owner):** Evaluate setup-scoped `[env]` against `internal/setup` (`setup.Setup`, `setup.Confinement`, `setup.Kind`) through one shared setup-aware resolver called by [`composeHostVarsWith`](../../internal/cli/host.go), [`profilechannel.go`](../../internal/cli/run/profilechannel.go), and `yolo check`; container scope matches `podman` and `apple-container` (`setup.KindJail`) and never `host` or non-container setups. Obeys [`SE-D16`](../reference/providers.md#SE-D16) on nested inheritance via [`SSE-D4`](#SSE-D4). | 2026-12-11 | [§3.1](#31-setup-aware-resolution-and-merge-order-sse-d2-sse-d3) | No |
| <a id="SSE-D4"></a>`SSE-D4` | **Designer's decision (reversible by owner):** Obey settled owner ruling [`SE-D16`](../reference/providers.md#SE-D16) in [`internal/config/inherit.go`](../../internal/config/inherit.go): `InheritPreflight` continues to exclude `env` whole (`readableInheritCensus["env"]` stays `nested: true` only), `InheritNested` preserves only public fields (`sources`, `files`, `set`, `unset`) of unscoped and scoped `[env]` blocks while dropping every `.secrets` subtable whole, and [`envprivateredact.go`](../../internal/config/envprivateredact.go) redacts scoped `.secrets.set` identically to `env.secrets.set`. | 2026-12-11 | [§3.3](#33-inherited-config-and-private-env-redaction-sse-d4) | No |
| <a id="SSE-D5"></a>`SSE-D5` | **Designer's decision (reversible by owner):** Refuse unknown scope targets, unknown keys inside scoped `[env]` blocks, workspace dotenv paths outside the workspace ([`SE-D5`](../reference/providers.md#SE-D5)), and public/private collisions across unscoped and active scoped blocks ([`SE-D2`](../reference/providers.md#SE-D2)); treat empty scoped blocks as valid no-ops; surface active scoped entries in `yolo host env`, `yolo check`, and `yolo config why`. | 2026-12-11 | [§3.4](#34-failure-paths-degenerate-inputs-and-observability-sse-d5) | No |

---

## 7. Queue hand-off

### Route setup-scoped environment variable design into build items

Container-only transport environment variables such as `host.containers.internal` URLs or `/ctx/...` token paths currently apply across every setup when declared in user or workspace config, leaking broken container addresses into `host-self` and non-container launches. Because the TOML shape and target granularity for setup-scoped `[env]` blocks ([OQ-SSE1](#OQ-SSE1)) and whether pack `[[env]]` contributions also gain a container-only gate ([OQ-SSE2](#OQ-SSE2)) require owner rulings, this design-seat item waits on those two open questions, then folds the answers into this design document, expands the companion implementation plan seed, and cuts the settled build items.

- **Outcomes:**
  - Fold the owner's rulings on setup-scoped `[env]` syntax, target granularity, and pack-level container gating into the normative design and Decision Ledger, marking the design accepted.
  - Expand the companion implementation plan seed against the live tree with exact touchpoints, migration/inheritance checks, and verification gates.
  - Declare the bounded build items for config schema validation, setup-aware env hydration, nested-jail inheritance filtering, private redaction, CLI diagnostics, and tests.
- **Agent Details:**
  - **Ref:** [`docs/design/flapboard-auth-loophole-and-setup-scoped-env.md`](flapboard-auth-loophole-and-setup-scoped-env.md), [`docs/design/flapboard-auth-loophole-and-setup-scoped-env-plan.md`](flapboard-auth-loophole-and-setup-scoped-env-plan.md), [`docs/intake/item-idea-7ec1b8bf06.txt`](../intake/item-idea-7ec1b8bf06.txt).
  - **Where:** `docs/design/flapboard-auth-loophole-and-setup-scoped-env.md`, `docs/design/flapboard-auth-loophole-and-setup-scoped-env-plan.md`, `docs/plans/roadmap.md`.
  - **Verify:** `uvx vantage-check check --strict docs/design/flapboard-auth-loophole-and-setup-scoped-env.md docs/design/flapboard-auth-loophole-and-setup-scoped-env-plan.md docs/plans/roadmap.md` and `uvx vantage-check index` report zero errors and zero open questions on `flapboard-auth-loophole-and-setup-scoped-env.md`.

<!-- tillr: item id="item-design-flapboard-auth-and-setup-scoped-env" seat="design" paths="docs/design/flapboard-auth-loophole-and-setup-scoped-env.md,docs/design/flapboard-auth-loophole-and-setup-scoped-env-plan.md,docs/plans/roadmap.md" from="item-idea-7ec1b8bf06" prose="2" -->

- **c1:** Fold the owner's rulings on [OQ-SSE1](#OQ-SSE1) and [OQ-SSE2](#OQ-SSE2) into the normative body and Decision Ledger of [`docs/design/flapboard-auth-loophole-and-setup-scoped-env.md`](flapboard-auth-loophole-and-setup-scoped-env.md), updating frontmatter to `status: accepted` and `stage: DECIDED`.
- **c2:** Promote [`docs/design/flapboard-auth-loophole-and-setup-scoped-env-plan.md`](flapboard-auth-loophole-and-setup-scoped-env-plan.md) from a design seed to a complete implementation plan with file map, reuse points, verification gates, and bounded build tasks.
- **c3:** Update [`docs/plans/roadmap.md`](../plans/roadmap.md) to reflect the settled design and link the completed plan, with `uvx vantage-check check --strict` passing on all touched docs.
