---
title: "The render target model — one renderer across jail, guest, preview, and host"
status: accepted
stage: CURRENT
verified: 2026-12-08
verified_commit: d4170e8d1
covers:
  - internal/render/target.go
  - internal/render/surface.go
  - internal/render/confinement.go
  - internal/render/fieldset.go
  - internal/render/configkeys.go
  - internal/render/modes.go
  - internal/render/session.go
  - internal/render/leafrecord.go
  - internal/entrypoint/hostrender.go
  - internal/entrypoint/surfacecodec.go
  - internal/entrypoint/yamltrivia.go
  - internal/entrypoint/hostcomputed.go
  - internal/cli/config.go
  - internal/cli/configdiff.go
  - internal/cli/configls.go
  - internal/cli/configtarget.go
  - internal/cli/surfaces.go
  - internal/cli/hostapplyremedy.go
  - internal/config/hostfiles.go
  - internal/config/hostmanagement.go
tags: [render, host, confinement, packs, surfaces, reference]
summary: "As-built reference for yolo-jail's shared render-target architecture: one `render.Target`-parameterized surface renderer serving jail, guest, preview, and host targets; the confinement `Profile` (`AgentAutonomy`) and `FieldSet` census; why extraction into a separate tool was rejected; how the four core couplings sit under a `Target`; the reduced host target posture (`host_management: none | own`, user-scoped provenance, no `${workspace}`); and the settled 9.1–9.8 Decision Ledger."
---

# The render target model — one renderer across jail, guest, preview, and host

**Status:** Verified 2026-12-08 against `d4170e8d1`. Graduated from
`docs/design/host-render-target.md` (all six implementation steps shipped; renderer collapse onto
`render.Target` completed 2026-09-17; `host_management: "assert"` retired in code 2026-10-05 under
[`OQ-CO14`](config-ownership.md#oq-co14); `confinement` / `--at` replaced by
[named setups](named-setups.md); `9.2` and `9.6` settled 2026-12-03 as designer decisions,
reversible by the owner).

**Reads with:**
- [`what-yolo-is.md`](what-yolo-is.md) — the charter (environment-first, confinement as an
  attribute) and why `AgentAutonomy` is a confinement policy.
- [`host-agent-environment.md`](host-agent-environment.md) — the two host delivery channels
  (native config surfaces via `yolo host apply` and process env via `yolo host -- <cmd>`), the
  host computed layer ([`OQ-HC1`](host-agent-environment.md#oq-hc1)), and host readiness.
- [`config-ownership.md`](config-ownership.md) — `host_management: none | own`, host capture
  store, deletion and adoption, and the retirement of `assert` ([`OQ-CO14`](config-ownership.md#oq-co14)).
- [`config-target-resolution.md`](config-target-resolution.md) — the read-side resolution of
  which target `yolo config` verbs inspect.
- [`host-apply-staleness.md`](host-apply-staleness.md) — staleness detection for host-rendered
  surfaces.
- [`pack-system.md`](pack-system.md) — the pack manifest schema, contribution kinds, and
  selection rules.

---

## One renderer, four targets

The pure composition engine (`internal/agentcfg`) and the pack packages (`internal/packdecl`,
`internal/packload`, `internal/packsrc`) have **zero dependency edges** to `config`, `paths`,
`cli`, `cli/run`, `entrypoint`, `storage`, `image`, or `loopholes`. That boundary is what makes a
single parameterized renderer possible across every confinement level.

Previously, `internal/entrypoint` (the in-jail boot render) and `internal/cli` (`yolo config
render`, `reset`, `capture`) held two hand-copied implementations of "render a surface", which
drifted: `reset` truncated `~/.config/mise/config.toml` by composing with no computed layer,
`capture` copied real host files into `<workspace>/.yolo/prism/`, and host-side helpers resolved
`~` against the process `$HOME` implicitly.

`internal/render` collapses both paths into one renderer parameterized by an explicit
`render.Target` (`internal/render/target.go`, `internal/render/surface.go`).
`internal/render/onerenderer_test.go` enforces that `agentcfg.Compose` and
`agentcfg.ComposeStateful` have no non-test callers outside `internal/render` and
`internal/agentcfg`, and `internal/entrypoint/renderfingerprint_test.go` pins byte-identical jail
renders across every shipped pack.

### Target constructors and boundaries

Every `render.Target` is constructed by a notch-stating constructor (`Kind` and `ownership` are
unexported so callers cannot fabricate a notch with a bare struct literal):

| Target | Constructor | Home | `host` layer | Output | Blast radius |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **jail** | `render.Jail` | `$JAIL_HOME` (`/home/agent`) | `:ro` `/ctx` mount | jail home | disposable container |
| **guest** | `render.Guest` | guest user's home (e.g. `/Users/_yolojail`) | host read (no mount) | real user home | Seatbelt / OS-confined user |
| **preview** | `render.Preview` | temp directory | real host file, read-only | stdout / temp | none |
| **host** | `render.Host` | invoking user's real `$HOME` | the output file itself (under `own`, composed via host capture store) | real dotfiles | live host environment |

**Dependency direction:** `internal/render` sits above `internal/agentcfg` and below both
`internal/entrypoint` and `internal/cli`. `entrypoint` never imports `cli`.

**What deliberately stays outside `internal/render`:**
- `liveTables` (lowering MCP/LSP/provider config into derive tables) — stays in the caller that
  owns the environment.
- Host-source resolution (`/ctx` mounts) — jail-shaped; callers pass resolved `HostBytes`.
- Boot failure policy (`genStep`'s fatal-collecting behavior) — the renderer returns errors; the
  caller decides whether a failure halts a jail boot or prints a host-side message.

**Column-producer retirement:** `yolo config ls`'s `host` and `computed` columns read directly
from the surface producers rather than hand-maintained CLI maps: `manifest.Surface.HasHostLayer()`
(`internal/agentcfg/manifest/manifest.go`) for `host`, and `packload.DerivedSurfaces`
(`internal/agentcfg/luahook/derive.go`) unioned with `agentcfg.CoreComputedSurfaces`
(`internal/agentcfg/builtin.go`) for `computed`.

---

## The confinement axis and `FieldSet`

Extraction of packs into a standalone tool outside yolo was **settled: no** (2026-07-27). Most
pack contribution kinds describe *provisioning* an environment (`program`, `mount`, `reads-host`,
`state`, `files`, `hook`), not just config files; only the composed-config kinds are
target-independent. Splitting the pack format across two repos would split a single manifest down
the middle.

Instead, yolo models environments along a **confinement axis** (`internal/render/confinement.go`),
selected via [named setups](named-setups.md) (which replaced the retired `confinement` config key
and `--at` flag):

- **`render.Profile`** carries the enforcement primitives for a setup plus one policy bit,
  `AgentAutonomy`: `true` in confined setups (`jail`, `guest`), `false` on `host` (where agent
  permission prompts stay on; [`what-yolo-is.md`](what-yolo-is.md#autonomy-is-a-confinement-policy)).
- **`render.FieldSet`** (`internal/render/fieldset.go`, `internal/render/configkeys.go`) makes the
  per-target capability census executable for both the twelve `packdecl.Kind` contribution kinds
  (plus `exposes` slots) and every top-level config key. An inapplicable kind or key produces a
  **refusal naming the kind/key and why**, never a silent skip.

### Contribution-kind census on the host

| Kind | On the host | Rule |
| :--- | :--- | :--- |
| `config`, `config-overlay` | Honored | Target-independent composed config surfaces |
| `skills`, `briefing` | Honored (as composed artifacts) | Merged composition outputs written to disk, not bind mounts |
| `env` | Honored | Delivered to process environment via `yolo host -- <cmd>` |
| `program` | Confirm-gated ([`9.4`](#9.4)) | Missing declared dependencies print the exact install command behind a confirm prompt; decline is fatal with nothing written (`internal/cli/applyhostdepgate.go`) |
| `launch` | Degraded / guarded | Jail-only autonomy flags stay off (`AgentAutonomy: false`) |
| `mount`, `reads-host`, `state`, `files`, `hook` | Refused by name | Jail-only provisioning concepts with no mount namespace or per-jail home (`render.HostUnimplemented`); all surviving hooks (`shared_credentials`, `per_jail_history`) are jail-only |

**A copy is not a silent substitute for a live mount.** Config `mounts` and a pack's directory
`mount` require a live bind or link, or they are refused by name — never silently copied and left
to go stale. (A `host_files` entry is a launch-time snapshot on every backend, and a pack's
single-file `mount` copied on `macos-user` discloses its snapshot semantics in the agent's
briefing; [`context-mounts.md` CX-D25](context-mounts.md#CX-D25). `skills` copies into a staging
directory because it performs a multi-source precedence merge, not a mount substitute.)

---

## How the four couplings sit under a `Target`

1. **Reservation lists** (`internal/config/writablehome.go`, `internal/config/hostfiles.go`,
   `internal/config/packs.go`, `internal/storage/ensure.go`): untouched by `Target`. Under
   [`OQ-BH14`](jail-home.md#reserving-a-name-is-not-creating-a-directory) and
   [`OQ-BH15`](jail-home.md#oq-bh15), both writable-dir reservations (`hostFileWritableRoots`) and
   surface-path reservations (`selectedSurfacePaths`) read the **selected** packs (embedded and
   configured) via `resolveSelectedPacks`. Only `packload.EmbeddedNames` (name suggestions) and
   `packload.EmbeddedSharedDirs` (machine-store pre-creation) read the shipped set.
2. **Surface rendering** (`internal/entrypoint/packsurfaces.go`, `internal/entrypoint/hostrender.go`):
   parameterized by `render.Target`; `entrypoint` supplies `render.Jail(e)` on boot and keeps
   `liveTables` and `genStep`'s fatal-collection policy.
3. **Staging and mount assembly** (`internal/cli/run/packs.go`, `packtree.go`): deliberately
   **jail-only** and not generalized onto `Target`. The mount remains the filter for container
   launches.
4. **Storage and provenance paths** (`internal/render/target.go`): `Target.ProvenanceDir()` keeps
   host provenance at `<home>/.local/share/yolo-jail/host-provenance/`, separate from every
   workspace's `.yolo/prism/` sidecar tree so host and jail renders never share state.

---

## The host as a reduced target

### Ownership contract (`host_management`)

Originally, the host target treated every surface as `rmw` (read-modify-write, regenerating only
yolo's managed keys while preserving the agent's own keys). That design was superseded by an
explicit user-scope ownership declaration, `host_management`
(`internal/config/hostmanagement.go`, [`config-ownership.md`](config-ownership.md#the-host_management-key)):

- **`none`** (the unset default): `yolo host apply` writes nothing to host agent configs.
- **`own`**: yolo owns the declared host surfaces, composing them with a `0600` host capture store
  at `<home>/.local/share/yolo-jail/host-capture/` and provenance at
  `<home>/.local/share/yolo-jail/host-provenance/`.
- **`assert` (retired 2026-10-05, [`OQ-CO14`](config-ownership.md#oq-co14))**: refused by name
  (`retiredHostManagementAssert`); `yolo host apply --revert` still runs under `none` on a home
  that `assert` previously wrote into.

### User-scoped, never workspace-scoped

What `yolo host apply` renders into `$HOME` is a function of the **user** configuration and the
user's selected packs — never of the repository `cwd` it was invoked from ([`9.5`](#9.5)).

- Two workspaces cannot collide on a host config file because neither workspace is an input.
- Surfaces keyed on `${workspace}` (e.g. Claude's `projects["${workspace}"]`) have no referent on
  the host and are refused/pruned (`internal/entrypoint/hostoverlayprune.go`).
- Host-side `yolo config capture` and `yolo config reset` are refused outside `host_management =
  "own"` (unless `--force` where permitted; `refuseHostSideWrite` in `internal/cli/configdiff.go`)
  so host-side verbs never copy host secrets into a workspace `.yolo/` or truncate host configs
  ([`9.3`](#9.3)).

### Host computed layer and lossless YAML/attribution rules

Under [`OQ-HC1`](host-agent-environment.md#oq-hc1), `yolo host apply` runs the same `derive` Lua
hooks over user-scope tables (with no jail MCP presets) and refuses any output that names a jail
path. When reading/writing user-owned YAML surfaces (e.g. oh-omp), `decodeYAMLObject` /
`encodeYAMLObject` (`internal/entrypoint/yamltrivia.go`) preserve node order, quoting, and
comments rather than round-tripping through a lossy map, refusing unrepresentable YAML byte-untouched.
Computed leaves that overwrite user values are attributed to their user-scope input
(`internal/entrypoint/hostcomputed.go`, `internal/cli/hostapplyremedy.go`).

---

## Decision Ledger

All eight questions from the original design (`9.1`–`9.8`) and the 2026-10-04 implementation
decisions are settled. Anchors `#9.1` through `#9.8` are preserved here as the stable reference API.

| ID | Ruling / Outcome | Date | Settled in / Evidence |
| :--- | :--- | :--- | :--- |
| <a id="9.1"></a>**9.1** | **The second sense** — yolo is an interface for describing environments agents run in; the host target is one notch of a confinement axis (named setups), not a special case. | 2026-07-27 | [`what-yolo-is.md`](what-yolo-is.md); `internal/render/confinement.go`, `internal/setup` |
| <a id="9.2"></a>**9.2** | *Designer decision (2026-12-03, reversible by the owner).* **First-class no-confinement setup, bounded by explicit opt-in and host guards — already answered by `9.1` and the charter.** Under [`what-yolo-is.md`](what-yolo-is.md#the-one-sentence-answer), yolo manages the environment first and confinement is one attribute of that description; `yolo host` / `yolo host apply` is the explicit no-confinement setup rather than a hidden side convenience. Ordinary launches still default to a container setup (`podman-self` / `apple-container-self`), `host` is never inferred or fallen back to, and three shipped guards replace the retired `program` refusal: (1) `host_management` defaults to `none` when unset (`assert` retired, [`OQ-CO14`](config-ownership.md#oq-co14)), so `yolo host apply` writes nothing until the user explicitly sets `host_management = "own"` in user scope; (2) `program` installs at the host are confirm-gated ([`9.4`](#9.4)); and (3) `render.Profile.AgentAutonomy` is `false` on `host`, keeping agent permission prompts on. Rejected alternative: declaring `yolo host apply` a narrow side feature while the charter and shipped surface already treat `yolo host` as the no-confinement setup. | 2026-12-03 | [`what-yolo-is.md`](what-yolo-is.md#the-one-sentence-answer), `internal/config/hostmanagement.go` (`HostManagementNone`), `internal/cli/applyhostdepgate.go`, `internal/render/confinement.go` (`AgentAutonomy`) |
| <a id="9.3"></a>**9.3** | **`capture` does not redact — it REFUSES.** Host-side `capture`/`reset` abort unless `--force`, removing the leak path wholesale with no invented "sensitive key" list. **Amended 2026-09-12:** `reset` is exempt under `host_management: own` (the files are yolo's derived output). **Amended 2026-10-04:** `capture` is exempt under `own` too ([`OQ-CO3`](config-ownership.md#why-its-this-way)), writing the host's own `0600` capture store from `entrypoint.HostRenderResult.Capture`; under `none` (and formerly `assert`) there is no store, so `capture` refuses even with `--force` and names `own`. | 2026-08-23; amended 2026-09-12, 2026-10-04 | `refuseHostSideWrite` and `hostOwned()`, `internal/cli/configdiff.go` |
| <a id="9.4"></a>**9.4** | **`program` at a host target is OFFERED behind a confirm prompt, not refused.** `HostFields` honors `program` behind caller confirmation; a missing declared dependency prints the exact install command, one prompt covers the set, a decline is fatal with nothing written, and an install that leaves the binary missing counts as a decline. | 2026-09-12 | `render.HostFields`, `internal/cli/applyhostdepgate.go`; [`what-yolo-is.md`](what-yolo-is.md#why-its-this-way) |
| <a id="9.5"></a>**9.5** | **User/machine-scoped, never workspace-scoped.** Host rendering takes no workspace input, prunes `${workspace}` keys, and stores provenance at a user-scoped path (`<home>/.local/share/yolo-jail/host-provenance/`), dissolving the "two workspaces collide" framing. | 2026-08-01 | `Target.ProvenanceDir()` (`internal/render/target.go`), `internal/entrypoint/hostoverlayprune.go` |
| <a id="9.6"></a>**9.6** | *Built by [`OQ-BH15`](jail-home.md#oq-bh15) (2026-09-25) + designer decision (2026-12-03, reversible by the owner).* **`selectedSurfacePaths` reserves every selected pack's composed surfaces (embedded and configured) at config-validation time, and no further reservation list change is owed here.** `builtinSurfacePaths` was deleted; `ValidateConfig` (called by `yolo check`, `yolo config check`, and the launch preflight) resolves selected packs via `resolveSelectedPacks` and refuses a `host_files` collision with a selected configured pack's surface (`TestHostFilesReservesASelectedConfiguredPacksSurface`). Any configured pack that cannot be resolved at validation time (e.g. an unfetched git pack) stays fatally refused once loaded by `config.SurfaceCollisions` at launch (`internal/cli/run/run.go`) and `hostUserFileCollisions` at host apply (`internal/cli/applyhostuserfiles.go`). Pack `skills` trees keep their own `reserved` children fencing ([`pack-system.md#skills`](pack-system.md#skills)). Rejected alternative: forcing network fetches during `yolo check` / `yolo config check`. | 2026-09-25; closed 2026-12-03 | `selectedSurfacePaths` (`internal/config/hostfiles.go`), `TestHostFilesReservesASelectedConfiguredPacksSurface` (`internal/config/hostfilesselected_test.go`), `config.SurfaceCollisions` (`internal/cli/run/run.go`), `hostUserFileCollisions` (`internal/cli/applyhostuserfiles.go`) |
| <a id="9.7"></a>**9.7** | **Fixed** — `macos-user` is the `guest` notch and receives packs; measured on a Mac 2026-09-10 and 2026-09-12 ([runbook item 4](../plans/runbooks/macos-user-manual-checks.md#4-content-actually-reached-the-agent)). | 2026-08-23 (verified) | `YOLO_PACK_ROOT` in `buildBootstrapEnv` (`internal/macosuser/runplan.go`), `render.GuestProfileMacOS` (`internal/render/confinement.go`) |
| <a id="9.8"></a>**9.8** | **Linux guest row fits the vocabulary with no new concept.** Declared in `render.GuestProfileLinux()` (namespaces + Landlock); no backend fills it yet. | 2026-08-23 (verified) | `render.GuestProfileLinux()` (`internal/render/confinement.go`) |
| — | **Implementation decisions (2026-10-04 delegation, reversible by the owner).** (1) Host YAML `rmw` reads/writes via `yaml.v3` node trees (`decodeYAMLObject` / `encodeYAMLObject`), preserving untouched value quoting, flow style, and comments (via `rmwTriviaKeeper`) and refusing multi-doc/anchor/alias/merge/duplicate-key/non-JSON-tag YAML byte-untouched. (2) Computed leaves overwriting user values are attributed to their user-scope input by re-running `derive` with each input removed (`hostLeafAttribution`); profile selection keys are grouped separately (`selectedValueGroup`) so only selection keys carry [`HC-D17`](host-agent-environment.md#HC-D17)'s "a later pick stands" note. | 2026-10-04 | `internal/entrypoint/yamltrivia.go`, `internal/entrypoint/hostcomputed.go`, `internal/cli/hostapplyremedy.go` |
