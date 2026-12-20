---
title: "Named setups — one name chooses every wall"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: d6e0b8df6
covers:
  - internal/setup/
  - internal/config/setups.go
  - internal/config/setupselect.go
  - internal/config/setupsretired.go
  - internal/cli/setupcmd.go
  - internal/cli/atremoved.go
  - internal/cli/ps.go
  - internal/cli/stores/
  - internal/cli/run/setupgate.go
  - internal/cli/run/networkrefusal.go
  - internal/cli/run/legacyhome.go
  - internal/runtime/tracking.go
  - internal/runtime/macosusersessions.go
  - internal/paths/setupstate.go
tags: [setups, confinement, macos-user, seatbelt, podman, apple-container, ps, stores]
summary: "How named setups select where an agent runs: two independent fields (confinement and run_as) with per-field defaults plus provider fields for an external setup, eight built-in names (<confinement>-<run_as>), user-scope-only definitions and selection, per-OS defaults without probing, network.mode refusal, per-setup slices under .yolo/setups/<name>/, retired legacy spellings, and unified machine-wide yolo ps and yolo stores."
---

# Named setups — one name chooses every wall

**Status:** Verified 2026-12-03 against `d6e0b8df6`. All 11 build slices are on `main` (including
slice 8 `host-yolo-account` on macOS, built 2026-12-02). MEASURED on Linux via unit and integration
tests, and on macOS via witnesses W-SU1, W-SU4, W-SU12, W-SU13 (`04f300a9e`, 2026-11-09) and W-SU11,
W-SU14 (`042a00ab2`, 2026-11-24). UNMEASURED: post-landing Mac witness W-SU3 for `host-yolo-account`
([Unverified on macOS](#unverified-on-macos)). The Mac default is `seatbelt-self` since `2be2834f6`
(owner ruling [OQ-SU4](#OQ-SU4), 2026-12-16).

**Graduation: the documents are done; one citation sweep remains.** This page is the reference
target. The design doc `docs/design/named-setups.md` graduated here on 2026-12-03 (`0688a1c15`), and
its build plan `docs/design/named-setups-plan.md` graduated here on 2026-12-08 (`5ccc60c72`). Both
are deleted, and their rulings and decisions are kept under [Why it's this way](#why-its-this-way).
Every link under `docs/` and every path-qualified Go citation (`docs/reference/named-setups.md…`)
points here. Some citations outside `docs/` still name the deleted files: Go comments and three Go
test strings, the `about` text of six legacy-compat test cases, and one Markdown link in a skill.
Repointing them is the [graduation's remaining work](#remaining-graduation-work-stale-citations).
The repository roadmap is [`docs/plans/roadmap.md`](../plans/roadmap.md), which links here. There is
no `docs/tillr/roadmap.md`. The Mac work under [Unverified on macOS](#unverified-on-macos) and the
[known minor follow-ups](#known-minor-follow-ups) are open too, but they are product work, not
graduation work.

Where an agent runs has one answer: the name of a **setup** — a named set of technology- and
account-named values in which no field's value depends on another's, and no setup name changes
meaning by OS.

**Reads with:** [`what-yolo-is.md`](what-yolo-is.md#the-confinement-dial) (product charter),
[`jail-home.md`](jail-home.md) (mount stack and home layout),
[`unified-workspace-home.md`](../design/unified-workspace-home.md) (amends per-setup homes to a
unified workspace home plus per-setup slices),
[`loophole-grants.md`](loophole-grants.md) (grants stay per project across every setup),
[`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md) (user-facing per-setup
matrix), [`confinement-mode-strategies.md`](confinement-mode-strategies.md) (per-setup threat
boundaries, intentional non-goals, and the posture-change control rule),
[`macos-user-model.md`](../design/macos-user-model.md) (the two ways of running Seatbelt).

| Part | Lives in |
| :--- | :--- |
| Stdlib-only setup model, built-ins, selection, buildability, network check | `internal/setup/` |
| Config schema, user-scope enforcement, retired-key refusals | `internal/config/` (`setups.go`, `setupselect.go`, `setupsretired.go`) |
| `yolo setup list \| show \| new`, `yolo yolo-account`, `--at` refusal | `internal/cli/` (`setupcmd.go`, `commands.go`, `atremoved.go`, `dispatch.go`) |
| Launch setup gate, network refusal, legacy-home adoption | `internal/cli/run/` (`setupgate.go`, `networkrefusal.go`, `legacyhome.go`) |
| `yolo check` setup and network sections | `internal/cli/check/` (`probes.go`, `section_network.go`) |
| Per-setup state paths | `internal/paths/` (`setupstate.go`) |
| Setup-qualified jail names, launch records, session records | `internal/runtime/` (`naming.go`, `tracking.go`, `macosusersessions.go`) |
| Unified machine-wide `yolo ps` and `yolo stores` | `internal/cli/ps.go`, `internal/cli/stores/` |

---

## Terms of art

- **Setup** — a named set of values for two independent fields, `confinement` and `run_as`. It is
  not an override of another setup, a preset layered over other keys, or a provider choice.
- **Walls** — whatever stops the agent reaching the rest of the machine: a container, a kernel rule
  list, a separate account, or nothing.
- **Podman** — container runtime (native rootless/rootful containers on Linux; inside a Linux VM on
  macOS).
- **Apple Container** — Apple's container runtime for macOS 26 on Apple silicon (one small Linux VM
  per container; CLI `container`).
- **Seatbelt** — macOS's built-in confinement (`sandbox-exec`), run under yolo's deny-by-default
  rule list (`DenyDefaultProfile` in [`seatbeltdeny.go`](../../internal/macosuser/seatbeltdeny.go)).
- **Landlock** — planned Linux kernel rule list applied through Bubblewrap (`bwrap`); reserved, not
  built.
- **The yolo account** — the separate OS user yolo creates once with an admin step (`_yolojail` on
  macOS, [OQ-MT4](#OQ-MT4)). It holds none of the invoking user's files.
- **Jail** — names the product; where prose refers to container walls, it says "a container"
  ([OQ-MT8](#OQ-MT8)).

---

## Selection order and per-OS defaults

A setup selection resolves in this order, first match wins (`setup.Select` in
[`select.go`](../../internal/setup/select.go)):

1. `--setup <name>` on the command line;
2. `YOLO_SETUP=<name>` in the environment;
3. `setup = "<name>"` in user config (never in a project file: [The security ceiling](#the-security-ceiling));
4. **The default setup for this OS**, one named setup per OS with no probing ([SU-D2](#SU-D2)):
   - Linux: `podman-self`
   - macOS: `seatbelt-self` ([OQ-SU4](#OQ-SU4)). A host launch that takes this implicit default on a
     Mac with earlier Podman state, before the user has acknowledged the change, and that will not
     attach to a running jail, prints a notice that the default changed. Only when the launch is
     not `--dry-run` and both stdin and stderr are terminals does it also ask: keep `seatbelt-self`
     (recording the acknowledgement), or write `setup = "podman-self"` to user config; declining
     both runs `podman-self` for this launch only. Otherwise (a `--dry-run`, or a launch without
     both terminals) it prints the `yolo config set setup podman-self --user` step and keeps
     `seatbelt-self` selected: a real launch then runs it, and a `--dry-run` stops before launching
     (`offerMacOSDefaultSetup` in `internal/cli/run/macosdefaultoffer.go`).

A default whose technology is not installed refuses, naming the install URL and the built-ins
installed on this machine.

**No setup name resolves per OS.** `podman-self` means Podman on both Linux and macOS;
`seatbelt-self` exists only on macOS. A user sharing one user config across Linux and macOS leaves
`setup` unset or selects per machine in a `config.d` fragment.

**`YOLO_SETUP` inside a launched session.** Every launch exports `YOLO_SETUP=<name>` into the
session it starts as the session marker ([SUP-D4](#SUP-D4)). Inside a
launched session (`YOLO_VERSION` set, no `--setup` flag), an inherited `YOLO_SETUP` naming a setup
this machine cannot run is ignored with one disclosure line, and selection falls through to user
config and the OS default (so a nested launch inside an `apple-container-self` container selects
`podman-self`). Outside a session it remains a refusal.

Every launch line, the agent's footer and its briefing name the setup and its fields:

```text
yolo: setup seatbelt-self (Seatbelt, deny-by-default, as you; shares the Mac's network) - from --setup
```

---

## The fields

A setup has two fields, `confinement` and `run_as`, for every technology. Every value names a
technology or an account, never a strength. No code path reads one setup field to decide another's
meaning or default.

| Field | Values | On macOS | On Linux | Refused where |
| :--- | :--- | :--- | :--- | :--- |
| `confinement` | `podman` | Podman Machine: Linux containers in one VM | Rootless Podman containers | Where `podman` is not installed |
| | `apple-container` | One small Linux VM per container | Does not exist | Linux; Intel Mac; macOS before 26; where `container` is not installed |
| | `seatbelt` | Real Mac under yolo's deny-by-default Seatbelt rule list; no image, no VM | Does not exist | Linux |
| | `landlock` | Does not exist | Reserved (planned bwrap + Landlock, not built) | macOS; Linux until built, naming `podman-self` |
| | `host` | No walls: your machine and credentials | The same | Every selection except `yolo host` |
| | `external` | Delegates confinement to an external provider (`provider`; not built yet) | Does not exist | Linux; macOS until the provider adapter lands |
| `run_as` | `self` | The agent runs as you | The same | Nowhere |
| | `yolo-account` | As `_yolojail`, crossed to by a sudo rule `yolo yolo-account create` installs | Reserved (Linux yolo account not built, [MT-R2](#MT-R2)) | With `podman`, `apple-container`, or `external` ([OQ-MT7](#OQ-MT7), [SI-D7](../design/composable-sandbox-interface.md#SI-D7)); on Linux until built |
| `provider` | `sandvault` | External confinement provider for `confinement = "external"` (required there) | — | Any confinement other than `external`; unknown provider names |
| `provider_bin` | `<name>` or `<abs-path>` | Optional override for the provider binary (defaults to `sv2`) | — | Any confinement other than `external`; relative paths with `/` |

### Independent per-field defaults

Each field has one default of its own, regardless of any other field ([OQ-SU1](#OQ-SU1)):

| Field | Default | Why |
| :--- | :--- | :--- |
| `confinement` | `podman` | The one technology on both systems |
| `run_as` | `self` | Needs no admin step |

A field added in a future release receives a default that preserves existing setups' behavior.

### Seatbelt rule list

Seatbelt offers one rule list, deny-by-default ([SU-R4](#SU-R4)). There is no `policy` field; an
unknown `policy` field in `[setups.<name>]` is refused naming `yolo config unset` and
`yolo host --setup host-yolo-account`.

### External confinement (not built yet)

`confinement = "external"` delegates the confinement wall on macOS to an external provider instead of
yolo's own Seatbelt rule list ([composable sandbox interface](../design/composable-sandbox-interface.md),
[SI-D7](../design/composable-sandbox-interface.md#SI-D7)). `provider` is required (`sandvault` is
the only value today) and `provider_bin` optionally overrides the provider's binary (`sv2` by
default, as a bare name on `PATH` or an absolute path). `run_as = "yolo-account"` is refused because
the provider runs the agent under its own account, and `network.mode = "bridge"` is refused because
the setup shares the Mac's network.

Until the provider adapter lands, a launch selecting an external setup refuses as not built yet and
names `seatbelt-self`.

### Network is outside the setup

The network is not a setup field ([SU-R3](#SU-R3)). `network.mode` (and `--network`) stays a
project-level key:

| `confinement` | Network | `network.mode` behavior |
| :--- | :--- | :--- |
| `podman` | Bridged by default, or host | Honored: `bridge` or `host` (Podman inside a container still uses host) |
| `apple-container` | Always bridged (own VM and loopback) | `bridge` passes; `host` is refused |
| `seatbelt` | Always the Mac's network stack | `host` passes; `bridge` is refused |
| `host` | Always the host's network stack | `host` passes; `bridge` is refused |
| `landlock` | Reserved | Owned by the future Linux design |

A written `network.mode` or typed `--network` that the selected setup's technology cannot hold is
refused at launch and in `yolo check` ([SU-R5](#SU-R5), [SU-D8](#SU-D8); `run.NetworkRefusal` in
[`networkrefusal.go`](../../internal/cli/run/networkrefusal.go)), naming a setup that can hold it
and the `yolo config unset network.mode` command for the file's scope. An unwritten mode takes the
technology's network without error.

### What stays out of a setup

A field joins a setup only if it is a property of the walls (either the technology constrains it or
choosing it changes what the agent can reach). Everything else stays outside `[setups.*]`:
`network.mode` / `--network`, `macos_user_shared_tmp`, `YOLO_NO_HOST_LOOPBACK`, `workspace_readonly`,
`per_side_paths`, `mounts`, `host_files`, `devices`, `gpu`, `kvm`, `machine.ports`, `resources`,
`[allow.*]`, `[requests.*]`, `active_provider`, `packs`, `share_host_fonts`, and home/state
directory paths.

---

## Built-in setups

Built-in setup names follow one rule: `<confinement>-<run_as>` (`setup.BuiltIns` in
[`builtins.go`](../../internal/setup/builtins.go)).

| Name | `confinement` | `run_as` | Platform / status | Role |
| :--- | :--- | :--- | :--- | :--- |
| `podman-self` | `podman` | `self` | Linux, macOS | Linux default; full-feature container setup on macOS |
| `apple-container-self` | `apple-container` | `self` | macOS 26, Apple silicon | Apple's container runtime, as you |
| `seatbelt-self` | `seatbelt` | `self` | macOS | macOS default; native Mac, as you, deny-by-default Seatbelt, no VM |
| `seatbelt-yolo-account` | `seatbelt` | `yolo-account` | macOS | Native Mac, as `_yolojail`, deny-by-default Seatbelt |
| `landlock-self` | `landlock` | `self` | Linux: reserved, not built | Reserved Linux equivalent of `seatbelt-self` |
| `landlock-yolo-account` | `landlock` | `yolo-account` | Linux: reserved, not built | Reserved ([MT-R2](#MT-R2)) |
| `host-self` | `host` | `self` | Linux, macOS | Default setup for `yolo host` |
| `host-yolo-account` | `host` | `yolo-account` | macOS: built ([SU-R6](#SU-R6)); Linux: not built | `yolo host` as `_yolojail` with no Seatbelt rule list |

A reserved built-in is still a valid setup name; selecting it refuses, naming the nearest built
setup on the current OS.

---

## User setups and CLI surface

User setups are `[setups.<name>]` tables in `~/.config/yolo-jail/config.toml`. Setup names match
`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$` (lowercase letters, digits, inner hyphens, at most 32
characters; `setup.ValidName`).

```toml
# ~/.config/yolo-jail/config.toml
setup = "seatbelt-yolo-account"

[setups.mac-as-me]
confinement = "seatbelt"
# run_as defaults to "self"
```

CLI commands:

- `yolo --setup <name> -- <cmd>` / `YOLO_SETUP=<name> yolo -- <cmd>` — launch with a setup
- `yolo host -- <cmd>` — launch `host-self`
- `yolo host --setup host-yolo-account -- <cmd>` — launch as the yolo account without Seatbelt
- `yolo describe --setup <name>` — inspect what a setup resolves to without writing state
- `yolo setup list` — list built-in and user setups, which are running in this workspace, and which
  selection wins and why
- `yolo setup show <name>` — print the setup as its `[setups.<name>]` table
- `yolo setup new <name> --from <setup>` — copy a setup's fields into a new user-config table
- `yolo stop` / `yolo stop --setup <name>` — stop all setups for the workspace, or one named setup
- `yolo yolo-account create | remove | share | unshare` — manage the yolo account on both systems
  ([OQ-MT8](#OQ-MT8))

Every refusal names its next step ([the Happy Path Principle](happy-path-principle.md#the-rules)):
an OS-incompatible setup names a built setup for this OS; redefining a built-in names
`yolo setup new`; a project-scope `setup` or `[setups.*]` names `--setup`, `--user`, and
`yolo config unset ... --project`; a `host` setup outside `yolo host` names `yolo host`; a missing
technology names its install URL and an installed alternative; an unbuilt setup names the nearest
built one; an unknown setup lists the defined names.

---

## The security ceiling

1. **Setups are user scope only, defined and chosen ([OQ-MT5](#OQ-MT5)).** A `setup` key or
   `[setups.*]` table in a project file (`yolo-jail.toml` or `yolo-jail.local.toml`) is an error in
   `yolo check` and refuses launches — never silently ignored. The workspace is agent-writable, so a
   project file may never choose its own walls.
2. **Built-in names cannot be redefined.** `podman-self` means the same on every machine.
3. **`host` confinement is never selected by config ([SU-D5](#SU-D5)).** A `setup` line naming a
   `host` setup, or `--setup` naming one outside `yolo host`, is refused naming `yolo host`. Host is
   never inferred and never a fallback.
4. **CLI and environment need no approval.** `--setup` and `YOLO_SETUP` are the invoking user's
   explicit choice.
5. **Grants do not move.** One approval record and one grant record per project serve every setup
   in that project.

---

## State per setup

> **Amended by [one home per workspace](../design/unified-workspace-home.md)** (slices 1 and 2
> built): container setups (`podman-self`, `apple-container-self`) and `seatbelt-self` now share one
> unified agent home (`.yolo/unified-home`) while keeping their per-setup slice under
> `.yolo/setups/<name>/`. The slice layout, setup-qualified jail names, and accepted bind-source
> swap risk below stand; see `unified-workspace-home.md` for how agent state is shared across setups.

- **Per-setup state** lives under `<project>/.yolo/setups/<name>/` (`paths.SetupStateDir` in
  [`setupstate.go`](../../internal/paths/setupstate.go)): the setup's slice (installs, rendered
  files, `per_side_paths` copies, prism capture store, boot-time config baseline, and staged pack
  tree).
- **Setup-qualified jail names.** Running jails and per-run host state are keyed by
  `runtime.JailName(ws, setup)` = `runtime.FromWorkspace(ws) + "-" + setup`
  ([SUP-D2](#SUP-D2)), while `runtime.FromWorkspace(ws)` remains the
  project key for approvals and grants.
- **Per-project state** stays at the workspace level: config-change approvals, loophole grants,
  `.yolo/durable`, `.yolo/handover.md`, and `.yolo/logs/launch.log` (every line names its setup).
- **Machine-wide state** (shared login dirs and caches) remains keyed by technology and account.
- **Legacy `.yolo/home` adoption ([OQ-SU5](#OQ-SU5)).** When no jail of the project is running and
  `<project>/.yolo/home` is an identifiable real directory owned by the invoking user (or by the
  yolo account for `seatbelt-yolo-account`), a launch moves it automatically without prompting and
  prints one informational line naming both paths. While a jail runs, or if the source is not a
  valid real directory or cannot be attributed, nothing is deleted and one line names the next step.
  A symbolic link at `.yolo/home` or `.yolo` is refused up front by the launch's linked-state guard
  (`linkedWorkspaceState` in `internal/cli/run/wsstatebeneath.go`).
- **Bind-source swaps are an accepted risk ([OQ-SU7](#OQ-SU7)).** Per-setup homes and slices are
  bound by pathname after the no-link check, with no held `/proc` file-descriptor custody, no
  project-wide refusal of side-by-side setups, and no mask over `.yolo/setups`. A malicious watcher
  in a concurrent jail of the same project could race a bind-source pathname between yolo's check
  and the container engine's start, and every jail of a project can read other setups' slices under
  the read-write workspace bind. This risk is accepted under the
  [misguided-agent principle](misguided-agent-principle.md). Masking `.yolo/setups` alone does not
  close the race (a jail can rename the parent `.yolo` aside); if the threat model ever changes,
  binding `.yolo` onto itself plus an empty read-only bind over `.yolo/setups` closes it on Podman
  (verified locally, not adopted).

---

## Removed spellings

Every retired spelling is refused naming its replacement — never aliased ([MT-R3](#MT-R3)). On the
host, retired keys and `YOLO_RUNTIME` are hard errors; inside a launched session they warn so a
nested launch under an older outer launcher is not blocked. `yolo config migrate` converts
user-scope values that map to exactly one setup (`runtime = "podman"` → `setup = "podman-self"`,
`runtime = "container"` → `setup = "apple-container-self"`, `confinement = "jail"` dropped) and
refuses ambiguous or project-scope values naming their next steps.

| Removed | Refused with |
| :--- | :--- |
| `confinement = "jail"` | `yolo config set setup podman-self --user` (or `apple-container-self` on macOS), or unset for the default; in project files also `yolo config unset confinement --project` |
| `confinement = "guest"` | `yolo config set setup seatbelt-yolo-account --user` or `seatbelt-self` |
| `confinement = "host"` | `yolo host -- <cmd>` |
| `runtime = "podman"`, `"container"`, `"macos-user"` | `yolo config set setup podman-self --user`, `apple-container-self`, or the Seatbelt setups |
| `YOLO_RUNTIME` | `YOLO_SETUP=<name>`, naming the setup the old value meant |
| `macos_user_mode` | Choose by setup: `seatbelt-self` or `seatbelt-yolo-account` |
| `--at <notch>` | `--setup <name>` (`--at host` names `yolo host`) |
| `yolo macos-setup`, `macos-teardown`, `macos-fix-permissions`, `macos-unshare` | `yolo yolo-account create`, `remove`, `share`, `unshare` |

---

## Listing what runs: `yolo ps` and `yolo stores`

`yolo ps` and `yolo stores` show **one machine-wide view across every technology on the OS**, each
row naming its setup, confinement, and workspace ([OQ-SU6](#OQ-SU6)).

### Concurrent discovery and per-source state

- **Sources.** Every technology built for this OS: on Linux, Podman and host; on macOS, Podman,
  Apple Container, Seatbelt, and host. Technologies of other OSes are never asked or mentioned.
- **Concurrency and budgets ([SU-D9](#SU-D9)).** Every source is queried concurrently with a 10 s
  listing budget (`internal/cli/ps.go`); per-row runtime calls (`inspect`, `top`) are bounded at
  5 s each. Output is assembled after all sources finish or time out so ordering is deterministic.
- **Per-source state:** `listed` (answered), `not-installed` (binary absent, not asked),
  `unreachable` (asked and failed — unknown, never "none"), or `timed-out` (10 s expired — unknown,
  never "none").
- **`YOLO_SETUP` does not narrow `yolo ps`.** Every launch exports `YOLO_SETUP` into its session;
  only an explicit `--setup <name>` narrows the output.

> [!WARNING]
> **Launch records are pruned only on their own technology's answer ([SU-D10](#SU-D10)).** A record
> naming its technology is deleted only when that source is `listed` and did not list it. A legacy
> record naming no technology is deleted only when every container source is `listed` and none
> listed it (`not-installed` never authorizes pruning a legacy record).

### Launch records and `yolo host` sessions

Before starting a jail, the host launcher writes one JSON **launch record** under yolo's state
directory (`internal/runtime/tracking.go` for containers; `SessionRecord` in
`internal/runtime/macosusersessions.go` for Seatbelt and host sessions) carrying jail name, setup
name, `confinement`, `run_as`, workspace, start time, selected packs, and `yolo_version`
([SU-D11](#SU-D11)).

Field resolution falls back in order: launch record → runtime inspection (`YOLO_SETUP`,
`YOLO_HOST_DIR`, Podman `StartedAt`, Apple Container `status.startedDate`) → unknown (`?` in table,
`null` in JSON). Jails launched by an older yolo with no setup recorded are listed with `?` / `null`
and a footnote, never dropped.

Every `yolo host -- <command>` opens a session record for its lifetime so the `host` source is
complete ([SU-D12](#SU-D12)); `yolo host apply` and `yolo host env` leave no row.

### `yolo ps` table and `yolo.ps/1` JSON

- **Sort order:** workspace, then setup name, then jail name (byte order).
- **Columns:** `WORKSPACE`, `SETUP`, `STATUS`, `AGE`, `PACKS`. Unreachable or timed-out sources
  print a line beneath the table with their next step (`container system start`,
  `podman machine start`, `podman info`); `not-installed` sources print nothing.
- **Problems:** `workspace-gone` (workspace path missing) and `stuck-provisioning` (Podman `top`),
  each with a `next_step`. Consumers must ignore unknown problem kinds.
- **JSON (`yolo ps --format json`, [SU-D13](#SU-D13)):** schema `"yolo.ps/1"`, `frame` (`"host"` or
  `"jail"`), `complete` (true iff every source is `listed` or `not-installed`), `sources` array in
  fixed OS order, and `jails` array using setup field values (`confinement`, `run_as`) and `null`
  for unknown. Exit code is `0` regardless of source reachability; bad flags exit `2`.

### Unified `yolo stores` and `yolo.stores/1` JSON

`yolo stores` consumes the same multi-source discovery ([SU-D14](#SU-D14)):

- Technology-bound sections (image stores, scratch volumes, Apple Container tool disks) are
  collected once per `listed` container source, tagged with `confinement`, with technology-specific
  reclaim commands (`YOLO_SETUP=<setup> yolo prune --apply`).
- Machine-wide rows (state dir, shared cache, aliased host caches, yolo-account rows, and merged
  per-project durable rows) appear once with no `confinement`.
- Liveness-dependent judgments (unused tool versions, durable rows, Copilot version keep) read the
  union of all sources' running jails and decline when any container source is not `listed`.
- JSON carries `"schema": "yolo.stores/1"`, `sources`, `complete`, and per-store `confinement`
  (omitted on machine-wide rows), with no root `runtime` key.

### Narrowing with `--setup`

`yolo ps --setup <name>` and `yolo stores --setup <name>` validate `<name>` via `setup.Lookup`,
query only that setup's technology, filter rows to that setup (counting unrecorded legacy rows in a
footnote), keep machine-wide store rows beside that technology's sections, and never prune launch
records. `yolo setup list`'s running column reads the same discovery narrowed to the current
workspace.

---

## Unverified on macOS

- **W-SU3 (`host-yolo-account`, slice 8):** run `yolo host --setup host-yolo-account -- bash` in a
  workspace under `/Users/Shared/yolo/b` on a real Mac and confirm:
  - the first yolo line names `host-yolo-account (no walls, as the yolo account; shares the Mac's network)`;
  - `id -un` prints `_yolojail`;
  - `ps -o command= -p $$` and `ps -ef | grep sandbox-exec` show no `sandbox-exec` wrapper for the session;
  - `echo $HOME` prints `…/b/.yolo/setups/host-yolo-account/home`;
  - `touch ~/Desktop/x` in the invoking user's real home fails;
  - `log show --last 2m --predicate 'sender == "Sandbox"'` shows no denial from this session's processes;
  - `yolo ps` lists the session as `host-yolo-account`;
  - on a Mac without the account, the launch refuses naming `yolo yolo-account create`.

The roadmap lists this page under
[Additional source packets and external witnesses](../plans/roadmap.md#additional-source-packets-and-external-witnesses).

### Known minor follow-ups

Recorded from the slice 6a-iii/6b review (carried from the retired build plan):

- **Project lock after `awaitPreviousKeeper`:** a launch that waits for a previous keeper releases
  its launch lock (closing the companion project lock) and retakes only the launch lock, briefly
  reopening the [SUP-D36](#SUP-D36) window.
- **Unconditional legacy-jail probe:** `refuseLegacyJail` runs `podman ps -a` / `container ls --all`
  even when no local legacy keeper record, tracking file, or `.yolo/home` exists.

### Remaining graduation work: stale citations

The documents are fully graduated. The one piece left is citations outside `docs/` that still name
the retired documents **by bare filename**, as `named-setups-plan.md SUP-D10`,
`named-setups-plan.md slice 4a`, or `named-setups.md` followed by a retired section number. Path
citations (`docs/…`) in Go files are checked by `TestEveryDocCitationFromGoResolves`
(`internal/paths/doccitations_test.go`), but bare filenames are not. So these citations pass the
gate while pointing at section and slice numbers that exist only in history. They fall into four
groups:

- **Go comments** under `internal/` and `integration/`.
- **Three Go string literals** in `internal/cli/run/legacycompat_test.go`: the `Reason` labels of
  three `ruledLegacyRefusals` entries, each citing `named-setups.md` and retired section 8 (the
  security ceiling). `Reason` is only printed in
  a failure message, so rewriting it changes failure text and nothing else.
- **The `about` text** of the six `internal/cli/run/testdata/legacycompat/realistic/v0161-toml-*/case.json`
  cases, each ending `(named-setups-plan.md SUP-D17)`. The test reads `about` into
  `legacyCase.About` as a description only.
- **One Markdown link** in `.pi/skills/mac-handoff/SKILL.md`. It gives
  `docs/design/named-setups-plan.md#mac-checks` as an example of a `## Mac checks` section. This
  page has no such section (its remaining Mac witness is under
  [Unverified on macOS](#unverified-on-macos)). So replace that example with
  `docs/design/claude-keychain-at-host.md#mac-checks`, a design doc that has a `## Mac checks`
  heading, and keep the `mcp-auth-sharing.md` example next to it.

List every stale citation with this command. Links that already resolve to this page contain
`reference/named-setups.md`, and the `docs/reference/` pages link it by relative path, so both are
excluded:

```bash
git grep -n -E 'named-setups(-plan)?\.md' -- ':!docs/reference/' | rg -v 'reference/named-setups\.md'
```

The sweep changes no behavior. It is done when that command prints nothing, and
`TestEveryDocCitationFromGoResolves` then checks every repointed Go citation and its anchor. Rewrite
each citation to the path-qualified spelling `docs/reference/named-setups.md` (from the skill, the
relative link `../../../docs/design/claude-keychain-at-host.md#mac-checks` as above), using these
rules (the designer's decision, which the owner may overturn):

- **A preserved ID with an anchor here** (`SU-R*`, `SU-D*`, `SUP-D*`, `OQ-SU*`, `OQ-MT*`, `MT-R*`,
  each an `<a id>` under [Why it's this way](#why-its-this-way)): keep the ID and repoint the
  filename, for example `named-setups-plan.md SUP-D10` becomes
  `docs/reference/named-setups.md#SUP-D10`.
- **A Mac witness ID** (`W-SU*`): this page names witnesses in prose but gives them no anchor, so
  never write one as a fragment (`#W-SU1` fails `TestEveryDocCitationFromGoResolves`). Keep the ID
  as plain text beside the repointed citation. For example, the comment at
  `internal/cli/setupcmd_test.go:269` cites `named-setups.md` section 12.6 and `W-SU1`; it becomes
  `(docs/reference/named-setups.md#narrowing-with---setup, W-SU1)`.
- **An ID another document owns** (any ID with no anchor on this page, such as `MMP-D25` or
  `EMP-D1`): leave it as written; only the named-setups filename changes.
- **A retired section number**: use the section of this page that now holds it.

  | Retired design section (number and title) | This page |
  | :--- | :--- |
  | 4 The fields | [The fields](#the-fields) |
  | 5 The built-in setups | [Built-in setups](#built-in-setups) |
  | 6 Config, by example | [User setups and CLI surface](#user-setups-and-cli-surface) |
  | 8 The security ceiling | [The security ceiling](#the-security-ceiling) |
  | 9 State per setup | [State per setup](#state-per-setup) |
  | 10 What is removed | [Removed spellings](#removed-spellings) |
  | 12 Listing what runs | [Listing what runs](#listing-what-runs-yolo-ps-and-yolo-stores) |
  | 12.1 Discovery | [Concurrent discovery and per-source state](#concurrent-discovery-and-per-source-state) |
  | 12.2 What a row knows | [Launch records and `yolo host` sessions](#launch-records-and-yolo-host-sessions) |
  | 12.3 Sort order and the table, 12.4 The JSON document | [`yolo ps` table and `yolo.ps/1` JSON](#yolo-ps-table-and-yolops1-json) |
  | 12.5 `yolo stores` | [Unified `yolo stores` and `yolo.stores/1` JSON](#unified-yolo-stores-and-yolostores1-json) |
  | 12.6 Narrowing with `--setup` | [Narrowing with `--setup`](#narrowing-with---setup) |

- **A retired plan slice** (`slice 4a`, `Slice 6a-ii`, `slices 11d and 11f`): name the `SUP-D*` ID
  or the section of this page that holds the behavior. The slice text is at
  `git show 5ccc60c72^:docs/design/named-setups-plan.md`. If neither holds it, drop the slice
  number and keep the path.
- **A bare `named-setups.md` with nothing after it**: repoint it to the path alone.

---

## Why it's this way

Rulings and design decisions from `docs/design/named-setups.md`, preserved with their original IDs
for code comments and cross-document references.

| ID | Ruling / Decision | Date |
| :--- | :--- | :--- |
| <a id="SU-R1"></a>SU-R1 | **Owner.** Where an agent runs is a named set of values selectable on the command line (*"containment profiles, where you specify all of these things"*; *"we don't want to be shuffling config files. We need configurations that can be named on the command line."*). No field's value is derived from another's (*"there's no complex dependencies"*); yolo ships built-in sets under a consistent naming policy; users may define their own. Not called "profile"; "sandbox" avoided; values name technologies; `self` names running as you. | 2026-11-03 |
| <a id="OQ-SU1"></a>[OQ-SU1](#OQ-SU1) | **Owner.** Every field has its own default independent of every other field; a user setup may omit any field and gets that default; a field added later gets a default preserving existing setups' behavior. No `from =` inheritance and no fill command. (*"I meant there aren't dependent fields, like filling in one field doesn't fill in the other, but we can have defaults for fields. So if we add a fourth and a fifth, those are going to be some defaults, and you can update your config if you need them differently. And we'll be careful, obviously, to not change behavior with the defaults if we add a new field."*) Its network part is superseded by [SU-R3](#SU-R3). | 2026-11-03 |
| <a id="SU-R2"></a>SU-R2 | **Owner.** An unset setup selects one default setup per OS without probing (*"leaving the setup unset auto-detects means we just have a default setup by OS I guess"*). Its allow-by-default Seatbelt part is superseded by [SU-R4](#SU-R4). | 2026-11-03 |
| <a id="SU-R3"></a>SU-R3 | **Owner.** The network is not a setup field (*"yes I like that solution for network"*). Only Podman has a real choice, which stays `network.mode` / `--network` outside the setup. | 2026-11-03 |
| <a id="SU-R4"></a>SU-R4 | **Owner.** Seatbelt runs only yolo's deny-by-default rule list; allow-by-default and the `policy` field are dropped (*"ok, so drop default allow, and if someone wants they can just turn seatbelt off totally and use the yolo-account"*). | 2026-11-03 |
| <a id="OQ-SU3"></a>[OQ-SU3](#OQ-SU3) | **Owner.** Moot: allow-default dropped by [SU-R4](#SU-R4) (*"drop default allow"*). | 2026-11-03 |
| <a id="SU-R5"></a>SU-R5 | **Owner.** A written `network.mode` the setup's technology cannot hold is refused (*"correct on refusing wrong network mode"*), confirming [SU-D8](#SU-D8). | 2026-11-03 |
| <a id="SU-R6"></a>SU-R6 | **Owner.** `host-yolo-account` is built on macOS under that name: no Seatbelt, run as `_yolojail`, through `yolo host` only (*"yes, let's include it, and host-yolo-account is the right name for it"*). | 2026-11-03 |
| <a id="OQ-SU4"></a>[OQ-SU4](#OQ-SU4) | **Owner.** Flipped the Mac default setup from `apple-container-self` to `seatbelt-self` (*"I want to make macOS Self the default"*). Built in `2be2834f6`, including a notice for Macs with earlier Podman state, which can offer to write `setup = "podman-self"` to user config; when it shows and when it asks are under [Selection order and per-OS defaults](#selection-order-and-per-os-defaults). | 2026-12-16 |
| <a id="OQ-MT5"></a>[OQ-MT5](#OQ-MT5) | **Owner.** `setup` and `[setups.*]` are user scope only; in a project file they are an error, never ignored (*"This should be user config only. Not only is that whatever ignored in a workspace and config, it's an error because it's an invalid thing to set."*). | 2026-11-03 |
| <a id="OQ-SU2"></a>[OQ-SU2](#OQ-SU2) | Moot under [OQ-MT5](#OQ-MT5): a project cannot choose a setup, so it cannot choose one per OS. | 2026-11-03 |
| <a id="OQ-MT7"></a>[OQ-MT7](#OQ-MT7) | **Owner.** A container run as the yolo account is refused for now, naming `podman-self`, recorded as future work with no built-in name (*"Refuse it for now: it is a real, stronger pairing, but nobody has asked for it."*). | 2026-11-03 |
| <a id="OQ-MT8"></a>[OQ-MT8](#OQ-MT8) | **Owner.** Verbs renamed to `yolo yolo-account create \| remove \| share \| unshare` on both systems; the four `macos-*` verbs are refused naming them; "jail" names the product and "a container" names container walls (*"Rename both: each word then means one thing, and the verbs name what they make."*). | 2026-11-03 |
| <a id="OQ-MT2"></a>[OQ-MT2](#OQ-MT2) | **Owner.** No value is a bare `account` (*"I hate 'account' here because 'self' is also an account"*); the separate user's value is `yolo-account`. | 2026-11-03 |
| <a id="OQ-MT4"></a>[OQ-MT4](#OQ-MT4) | **Owner.** `_yolojail` is "the yolo account" in messages and docs (*"I like the YOLO account here … instead of account, just use YOLO account."*). | 2026-11-03 |
| <a id="MT-R1"></a>MT-R1 | Superseded by [SU-R1](#SU-R1). | 2026-11-03 |
| <a id="MT-R2"></a>MT-R2 | **Owner.** Every spelling is tested against a future Linux yolo-account mode (*"what if we add a Linux guest user mode?"*): `landlock-yolo-account` and `run_as = "yolo-account"` on Linux stay reserved. | 2026-11-03 |
| <a id="MT-R3"></a>MT-R3 | **Owner.** Breaking existing setup spellings is accepted (*"are these costs migration from current? I don't care. we can break current."*). Removed spellings are refused naming their replacements; no aliases. | 2026-11-03 |
| <a id="OQ-MT1"></a>[OQ-MT1](#OQ-MT1) | Superseded by [SU-R1](#SU-R1): backend is a `confinement` value in a named setup. | 2026-11-03 |
| <a id="OQ-MT3"></a>[OQ-MT3](#OQ-MT3) | Superseded by [SU-R1](#SU-R1): `macos-user` is retired; the technology is `seatbelt`. | 2026-11-03 |
| <a id="OQ-MT9"></a>[OQ-MT9](#OQ-MT9) | Superseded by [SU-R1](#SU-R1): technologies are named directly, and running as you is `self` (*"self spells better in a hyphenated thing"*). | 2026-11-03 |
| <a id="OQ-SU5"></a>[OQ-SU5](#OQ-SU5) | **Owner.** An existing `.yolo/home` moves to its setup's home silently once no jail of the project runs, printing one informational line; anything else is left in place with a next step (*"It kind of seems to me like we shouldn't be bothering users about this. Like it's already an internal path. … we just wait for like all the jails in that workspace to be stopped and then we move it without saying anything like we can print out a informational logline."*). | 2026-11-06 |
| <a id="OQ-SU6"></a>[OQ-SU6](#OQ-SU6) | **Owner.** `yolo ps` and `yolo stores` show one machine-wide list across every technology with no compatibility constraint to the legacy per-backend format (*"I'm not worried about the existing format, existing scripts. We don't have to preserve anything here. … It seems like we should just list these all with their runtimes and configs and whatever unified list that we can."*). | 2026-11-06 |
| <a id="OQ-SU7"></a>[OQ-SU7](#OQ-SU7) | **Owner.** Bind-source custody is not required on any backend; per-setup homes are bound by pathname after the no-link check, and the concurrent-jail swap race stays a documented accepted risk under the [misguided-agent principle](misguided-agent-principle.md) (*"I think this is probably going to be an acceptable risk. … It's a risk, we can document it, but it's just such a small risk compared to the 7,000 other holes that we have."*). | 2026-11-06 |
| <a id="SU-D1"></a>SU-D1 | *Designer decision.* The noun is `setup` (matching `settings-per-setup.md`; avoids `profile`, `confinement`, `containment`, `sandbox`). | 2026-11-03 |
| <a id="SU-D2"></a>SU-D2 | *Designer decision.* No setup name resolves per OS; each OS has one named default setup with no probing chain. | 2026-11-03 |
| <a id="SU-D3"></a>SU-D3 | *Designer decision.* Fields are properties of the walls only; `network` and `policy` were later removed by [SU-R3](#SU-R3) and [SU-R4](#SU-R4), leaving `confinement` and `run_as`. | 2026-11-03 |
| <a id="SU-D4"></a>SU-D4 | *Designer decision.* Built-in names are `<confinement>-<run_as>` (policy segment dropped by [SU-R4](#SU-R4)); built-ins cannot be redefined. | 2026-11-03 |
| <a id="SU-D5"></a>SU-D5 | *Designer decision.* Definitions are user scope only; `host` setups run only through `yolo host`; CLI flags need no approval. | 2026-11-03 |
| <a id="SU-D6"></a>SU-D6 | *Designer decision.* One home and run state per setup under `<project>/.yolo/setups/<name>/`; approvals, grants, and durable state stay per project. Amended for container setups and `seatbelt-self` by [unified workspace home](../design/unified-workspace-home.md) (`UH-D1`). | 2026-11-03 |
| <a id="SU-D7"></a>SU-D7 | *Designer decision.* Superseded by [SU-R4](#SU-R4): there is no `policy` field. | 2026-11-03 |
| <a id="SU-D8"></a>SU-D8 | *Designer decision, confirmed as [SU-R5](#SU-R5).* A written `network.mode` incompatible with the setup's technology is refused naming a compatible setup and `yolo config unset network.mode`. | 2026-11-03 |
| <a id="SU-D9"></a>SU-D9 | *Designer decision.* `yolo ps` queries every source of the OS concurrently (10 s budget), keeps per-source tri-state + `complete`, ignores `YOLO_SETUP`, and narrows only on `--setup`. | 2026-11-06 |
| <a id="SU-D10"></a>SU-D10 | *Designer decision.* A launch record is pruned only on its own technology's `listed` answer; a legacy record naming no technology only when every container source is `listed`. | 2026-11-06 |
| <a id="SU-D11"></a>SU-D11 | *Designer decision.* One host-side JSON launch record shape for containers and sessions, with runtime fallbacks and `?` / `null` for older launches. | 2026-11-06 |
| <a id="SU-D12"></a>SU-D12 | *Designer decision.* Every `yolo host -- <command>` opens a session record for its lifetime so `yolo ps` lists `host-self` and `host-yolo-account` launches completely. | 2026-11-06 |
| <a id="SU-D13"></a>SU-D13 | *Designer decision.* `yolo ps` table columns, sort order, `yolo.ps/1` JSON schema, setup-vocabulary values, `null` for unknown, and exit code `0`. | 2026-11-06 |
| <a id="SU-D14"></a>SU-D14 | *Designer decision.* Unified `yolo stores` inventory (`yolo.stores/1`), per-source technology sections tagged with `confinement`, single machine-wide rows, and multi-source liveness judgments. | 2026-11-06 |

### Implementation decisions (`SUP-D1`–`SUP-D58`)

Mechanism decisions from the retired build plan (`docs/design/named-setups-plan.md`, deleted once all
11 slices landed), preserved with their original IDs for code comments and cross-document references.
Entries are implementation decisions unless marked **Owner**.

| ID | Decision |
| :--- | :--- |
| <a id="SUP-D1"></a>SUP-D1 | Stdlib-only `internal/setup` package holds field types, `Setup`, built-ins, per-OS default, name validation, selection, buildability, network check, and bridges (`Backend()`, `Kind()`, `RunAs`) so both `internal/config` and `internal/render` can use it without circular imports. |
| <a id="SUP-D2"></a>SUP-D2 | Setup-qualified jail name: `runtime.JailName(ws, setup)` = `runtime.FromWorkspace(ws) + "-" + setup` for every per-run key (container name, short hash, keeper key, pack tree, skeleton, tracking, session key); `runtime.FromWorkspace` stays the project key for approvals and grants. |
| <a id="SUP-D3"></a>SUP-D3 | Setup names match `^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$` (lowercase, digits, inner hyphens, max 32 chars) so they compose safely into container names, keeper keys, and session keys. |
| <a id="SUP-D4"></a>SUP-D4 | `YOLO_SETUP=<name>` is also the session marker exported into every launched session, replacing `YOLO_CONFINEMENT`; in-jail readers (footer, `yolo config drift`, macos-user advice) read the setup from it. |
| <a id="SUP-D5"></a>SUP-D5 | `host-yolo-account` runs the macos-user orchestrator's account plan with `Unconfined: true` (full sudo crossing, grant stage, bootstrap, workspace home, minus `sandbox-exec`) rather than `hostLaunch`. |
| <a id="SUP-D6"></a>SUP-D6 | `YOLO_RUNTIME` and removed config keys refuse on the host naming their replacements, and warn (ignored) inside a launched session so nested launches under an older outer launcher are not blocked. |
| <a id="SUP-D7"></a>SUP-D7 | `just load` uses `YOLO_LOAD_RUNTIME`; integration harness and CI workflows use `YOLO_SETUP` instead of `YOLO_RUNTIME`. |
| <a id="SUP-D8"></a>SUP-D8 | `internal/setupcensus` keeps four columns renamed to built-in setups: `podman-self / Linux`, `podman-self / macOS`, `apple-container-self`, and `seatbelt-*` (with `run_as` differences as aspects). |
| <a id="SUP-D9"></a>SUP-D9 | Silent automatic `.yolo/home` move gated on no running jail of the project, real directory (`Lstat`), and invoking-user ownership ([OQ-SU5](#OQ-SU5)); prints one informational line, no prompt. *Superseded for container setups and `seatbelt-self` by [unified workspace home](../design/unified-workspace-home.md).* |
| <a id="SUP-D10"></a>SUP-D10 | A running container under the legacy `runtime.FromWorkspace(ws)` name refuses the launch before home adoption, naming `yolo stop` and the runtime's stop command. |
| <a id="SUP-D11"></a>SUP-D11 | Without `--setup`, `yolo stop` and `yolo ps` act on all setups; `yolo config drift` and `yolo describe` use the selected setup and name it. |
| <a id="SUP-D12"></a>SUP-D12 | Inside a launched session (`YOLO_VERSION` set, no `--setup`), an inherited `YOLO_SETUP` naming a setup this machine cannot run is ignored with one disclosure line, falling through to user config and OS default. |
| <a id="SUP-D13"></a>SUP-D13 | `run.NetworkRefusal` judges only written `network.mode` or typed `--network` (never the resolved default), serving launch and `yolo check`, naming the flag or `yolo config unset network.mode` with the source file's scope. |
| <a id="SUP-D14"></a>SUP-D14 | Host acts (capture jail, fork build jail, host floor) run as the selected setup when its backend matches the act's runtime, else that backend's built-in (`actSetup`, `actMacosUserMode`). |
| <a id="SUP-D15"></a>SUP-D15 | `yolo config migrate` converts only user-scope retired values naming one setup (`runtime = "podman"` / `"container"`, `confinement = "jail"` dropped); project-scope and ambiguous values stay refused naming their next step. |
| <a id="SUP-D16"></a>SUP-D16 | Removed keys (`confinement`, `runtime`, `macos_user_mode`) select nothing; `yolo check` derives package-profile notch and macos-user account mode from the selected setup. |
| <a id="SUP-D17"></a>SUP-D17 | TOML files holding retired setup keys get the same value-aware refusal, `yolo config unset`, and user-scope `yolo config migrate` in-place rewrite as JSONC files. |
| <a id="SUP-D18"></a>SUP-D18 | Launch disclosures use compact source labels (`--setup`, `YOLO_SETUP`, `user config`, `default`) via one shared `setup.LaunchDisclosure` helper. |
| <a id="SUP-D19"></a>SUP-D19 | Historical landing split of slice 6a into 6a-i (path helpers + `adoptLegacyHome`) and 6a-ii (home bind switch); wait on custody proof later superseded by [SUP-D30](#SUP-D30). |
| <a id="SUP-D20"></a>SUP-D20 | Legacy-home attribution and case matrix: checks type, owner, layout attribution (guarding Apple Container vs. Podman layouts), then liveness; uses destination-exclusive rename (`renameat2`/`renameatx_np`) and names one clearing step on any non-movable case. *Amended by [unified workspace home](../design/unified-workspace-home.md) (attribution covers only the non-shared remainder).* |
| <a id="SUP-D21"></a>SUP-D21 | While an attributed legacy `.yolo/home` remains in place (deferred or left), that setup bound `.yolo/home` instead of creating an empty setup home. *Superseded for container setups by [unified workspace home](../design/unified-workspace-home.md) (`UHP-D7`): a launch always binds its own slice.* |
| <a id="SUP-D22"></a>SUP-D22 | `runtime.SourceAnswer{Confinement, State, Names}` is the uniform source answer; container source availability comes from `setup.Buildable` of each technology's built-in. |
| <a id="SUP-D23"></a>SUP-D23 | Container launch records stay at `paths.ContainerDir()/<name>` as JSON (non-`{` files read as legacy one-line workspace records); `SessionRecord` keeps `notch` beside the launch-record fields. |
| <a id="SUP-D24"></a>SUP-D24 | Each `yolo ps` source runs under its own `context.WithTimeout` (10 s per source, 5 s per row, injectable via `psDeps`); context expiry yields `timed-out`. |
| <a id="SUP-D25"></a>SUP-D25 | Podman start time comes from `{{.StartedAt}}` in `podman ps --format`; Apple Container start time was later wired to `startedDate` in [SUP-D54](#SUP-D54). |
| <a id="SUP-D26"></a>SUP-D26 | Historical interim rule before slice 11d: single-runtime `yolo ps` pruned no tracking file when both Mac runtimes were installed. |
| <a id="SUP-D27"></a>SUP-D27 | `yolo ps --setup` and `yolo stores --setup` resolve `<name>` via `setup.Lookup`, reusing the launch's refusal text. |
| <a id="SUP-D28"></a>SUP-D28 | The `host` listing source is `runtime.ListSessions` filtered to `notch: host`, and the `seatbelt` source is the remainder. |
| <a id="SUP-D29"></a>SUP-D29 | `yolo host` hands its session lock across `exec` (`KeepAcrossExec`), recording its PID; liveness requires both held lock and live PID, and a failed open warns without refusing the agent. |
| <a id="SUP-D30"></a>SUP-D30 | No bind-source descriptor custody on any backend, implementing [OQ-SU7](#OQ-SU7): homes and pack bind sources bind by pathname after the no-link check, with the concurrent swap race accepted under the [misguided-agent principle](misguided-agent-principle.md). |
| <a id="SUP-D31"></a>SUP-D31 | **Owner** (*"yes, A"*, 2026-11-06). Legacy-home move also accepts a directory owned by the yolo account when the selected setup is `seatbelt-yolo-account`. |
| <a id="SUP-D32"></a>SUP-D32 | Historical landing split of slice 6a-ii (home switch + prism store) and 6a-iii (setup-qualified `cname`, per-setup boot baseline, staged pack tree, legacy-jail refusal). |
| <a id="SUP-D33"></a>SUP-D33 | `pack-files-mountpoints.json` lives beside each home and moves with a legacy home under the same directory descriptors. *Moot for slices under [unified workspace home](../design/unified-workspace-home.md); still applies to the legacy remainder.* |
| <a id="SUP-D34"></a>SUP-D34 | Every reader of a home (launch, keeper, in-jail capture via `YOLO_HOME_STATE`, MCP-auth share, Claude credential view, prune/log sweeps, `yolo config`, macos-user) reads the bound home rather than guessing. *Amended by [unified workspace home](../design/unified-workspace-home.md): agent-state readers follow the unified home while install state and credential views stay in the slice.* |
| <a id="SUP-D35"></a>SUP-D35 | The prism capture store lives beside each home (`paths.PrismStateRel`, signaled via `YOLO_HOME_STATE`) and moves with the legacy home so one setup never diffs against another's render. *Moot for slices under [unified workspace home](../design/unified-workspace-home.md); still applies to the legacy remainder.* |
| <a id="SUP-D36"></a>SUP-D36 | The legacy-home decision runs under the project lock (the legacy jail name's launch lock), which rides on the setup's launch lock and is taken first. *Extended to fresh launches by [unified workspace home](../design/unified-workspace-home.md).* |
| <a id="SUP-D37"></a>SUP-D37 | Launch config records (`config-boot.json`, `config-assembled.json`, `config-assembled-origins.json`) live in `.yolo/setups/<setup>/` (`internal/config/setupstate.go`); empty setup reads `YOLO_SETUP` or returns `config.ErrNoSessionSetup`. |
| <a id="SUP-D38"></a>SUP-D38 | Fork-build staging records carry the jail name on a second line (`stagingJailName`) so retries do not re-derive a changed setup's name. |
| <a id="SUP-D39"></a>SUP-D39 | Per-project records (approvals, scope, grants, host `launch.log` `jail=` label) keep `runtime.FromWorkspace`; per-jail state (container, keeper, locks, host-services hash, pack tree, tracking, tool disk, timing log) takes `runtime.JailName`. |
| <a id="SUP-D40"></a>SUP-D40 | `yolo stop` stops the selected setup's jail and any legacy-named jail (`run.JailKnown`). |
| <a id="SUP-D41"></a>SUP-D41 | Host-side config writes (`refuseWhileJailRuns`) refuse when either the selected setup's jail or a legacy-named jail is live. |
| <a id="SUP-D42"></a>SUP-D42 | Orphan and tool-disk reapers parse optional setup suffixes (`runtime.IsJailOfResolved`) and `miseuse` records carry `Setup`; unanswered probes stay unknown and are never reaped. |
| <a id="SUP-D43"></a>SUP-D43 | The [SUP-D10](#SUP-D10) refusal probes via `jailRuns` (keepers, live sessions, container runtimes on `PATH`); an unanswered probe does not refuse the launch, and the subsequent move treats unknown as running. |
| <a id="SUP-D44"></a>SUP-D44 | The host-daemon spawn guard stays keyed by `runtime.FromWorkspace`; a keeper's `Options` answers `jailName` from its plan's `Cname` so teardown cleans up custom setups' files. |
| <a id="SUP-D45"></a>SUP-D45 | `yolo --fresh-home` checks only its own setup-qualified jail (plus any legacy jail); `yolo check`'s moved-`.yolo` check scans all workspace keeper records (legacy or setup-qualified). |
| <a id="SUP-D46"></a>SUP-D46 | `yolo stop` stops the selected setup, every other setup with state under `.yolo/setups` on its own technology, and any legacy jail, printing `stopped <setup>` for each; `--setup <name>` stops one. |
| <a id="SUP-D47"></a>SUP-D47 | Historical interim rule before slice 11d: `yolo setup list`'s running column read `run.JailRunState` (later replaced by `psDiscover` in [SUP-D56](#SUP-D56)). |
| <a id="SUP-D48"></a>SUP-D48 | Historical interim rule before slice 11d: `yolo ps` gained a `SETUP` column and `yolo stores`' Seatbelt rows were labeled per jail (table layout later replaced by slice 11d). |
| <a id="SUP-D49"></a>SUP-D49 | **Owner** (2026-11-09). Witness W-SU4 revised to match [SUP-D9](#SUP-D9)'s silent move rather than a `[y/N]` prompt (the plan follows the design). |
| <a id="SUP-D50"></a>SUP-D50 | **Owner** (2026-11-09). Mac checks run on `main` after landing and gate no slice off `main`; findings are fixed forward (*"we don't use branches for this"*). |
| <a id="SUP-D51"></a>SUP-D51 | Linked `.yolo` or `.yolo/home` is refused up front by the linked-state guard (`linkedWorkspaceState`) before the launch log or legacy-home move; the move's link handling covers only links under `.yolo/setups`. |
| <a id="SUP-D52"></a>SUP-D52 | **Owner** (2026-11-09). A Seatbelt relaunch with no delivery record under its setup-qualified jail name falls back to the legacy-named record with the same seal/owner/digest proof, then writes its own new-name record. |
| <a id="SUP-D53"></a>SUP-D53 | `runtime.PruneStaleTrackingFiles` prunes a legacy (technology-less) record only when every container source is `listed`; `not-installed` (a `PATH` miss) never authorizes pruning one. |
| <a id="SUP-D54"></a>SUP-D54 | `runtime.ParseContainerLsRows` reads Apple Container's start time from `status.startedDate` (RFC 3339) in `container ls --format json`, amending [SUP-D25](#SUP-D25). |
| <a id="SUP-D55"></a>SUP-D55 | Slices 11d and 11e landed together; `runtime.SessionRecord` carries `setup`, `started`, and `yolo_version` for every `yolo host` and Seatbelt launch. |
| <a id="SUP-D56"></a>SUP-D56 | `yolo setup list`'s running column reads `psDiscover` narrowed to the current workspace, unifying it with `yolo ps`; `run.JailRunState` was deleted. |
| <a id="SUP-D57"></a>SUP-D57 | `yolo stores` consumes `yolo ps`'s multi-source discovery via `stores.Options.Sources`, collects technology-bound sections once per listed container source tagged with `confinement`, and declines liveness judgments when any container source is not `listed`. |
| <a id="SUP-D58"></a>SUP-D58 | The `/nix/store` section stays one machine-wide section; Podman ledger keys stay unsuffixed to preserve growth history, while other technologies suffix `@<confinement>`. |
