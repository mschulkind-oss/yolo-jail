---
title: "Host launches converge just in time, without yolo host apply"
status: current
verified: 2026-12-24
verified_commit: 2cff2367579
covers:
  - internal/cli/hostapplygate.go
  - internal/cli/hostapplysurvey.go
  - internal/cli/hostreadiness.go
  - internal/cli/hostlazy.go
  - internal/cli/hostfloor.go
  - internal/cli/hosttrees.go
  - internal/cli/host.go
  - internal/hostfloor/reconcile.go
  - internal/hostlease/hostlease.go
  - internal/prune/hostfloor.go
  - internal/prune/hosttrees.go
  - internal/storegc/families.go
  - internal/cli/run/housekeeping.go
  - internal/cli/stores/inventory.go
  - internal/paths/paths.go
tags: [host, apply, jit, host-floor, host-trees, gc, reference]
---

# Host launches converge just in time, without `yolo host apply`

**Status:** CURRENT as of 2026-12-24, verified against `2cff2367579`. This page describes the shipped
behavior under `host_management = "own"`. The rulings behind it are in [Why it's this way](#why-its-this-way).

> **In short.** Under `host_management = "own"`, every `yolo host -- <cmd>` launch converges host
> configuration just in time. An unrelated prompt no longer skips the whole render. Dropped-pack outputs
> retire directly. Old host builds and deselected floor entries are reclaimed by lease-gated
> `yolo prune` and automatic store GC. Nothing in a routine launch or in disk reclamation requires
> `yolo host apply --assert`.

**Why it matters.** One pending dependency prompt or adoption question used to make every host launch
skip rendering all surfaces, so patched extensions, pack files, and config stayed stale until someone
ran `yolo host apply --assert`. Outputs from removed packs stayed behind, and old host builds were
never reclaimed.

**The shape.** Per-kind decision handling in the host launch gate, lazy readiness that ensures only the
launched command, and per-version `flock` leases on `host-floor` and `host-trees` that let `yolo prune`,
automatic store GC, and quiet launch housekeeping reclaim superseded versions.

**Reads with:** [`host-apply-staleness.md`](host-apply-staleness.md) (the host launch gate),
[`host-agent-environment.md`](host-agent-environment.md) (`host_floor` and
[`HNR-D1`](host-agent-environment.md#HNR-D1)), [`bounded-pack-and-snapshot-gc/README.md`](bounded-pack-and-snapshot-gc/README.md)
(the retention rules these passes follow), and [`host-floor-update-cadence.md`](host-floor-update-cadence.md).

---

## 1. Principle and boundaries

**Owner principle (2026-12-09):**

> "I want all host launches to appear like `yolo host apply` was already run, JIT type of thing, and
> collection of old stuff shouldn't depend on it being run. Imagine `yolo host apply` doesn't exist."

Three boundaries hold throughout:

- **Host-only `$HOME` rendering under `own`.** Jail launches never mutate the host's `$HOME`.
  `hostApplyGate` is a hard no-op when `config.InJail()` is true. Under `host_management = "none"`, host
  launches still never render into `$HOME`.
- **Lazy, not eager, readiness ([`OQ-JHL1`](#OQ-JHL1)).** A host launch does not install or update
  unrelated packs merely because `yolo host apply` would have. It ensures the launched command and what
  it needs. Every other selected command stays available through a launcher that installs or updates it
  on first use.
- **`yolo host apply` is optional.** Its dry run, `--assert`, and `--format json` stay as inspection and
  power-user verbs, and `--revert` stays under `host_management = "none"`. Nothing in a routine launch or
  in disk reclamation depends on it.

## Converge host launches per kind and retire dropped packs directly

`hostApplyGate` classifies each pending decision by **kind** instead of returning early on one boolean.
The write pass applies every kind that is not blocked. A decision in one kind does not stop the render of
another ([`JHL-D1`](#JHL-D1)).

| Pending decision | On a TTY | Off a TTY |
| :--- | :--- | :--- |
| Missing declared CLI dependencies | Not a block. `reportGateMisses` discloses each one with its install or PATH remedy; the rest renders. | Same. |
| First-apply MCP entry loss (`confirmHostLosses`) | Prompt inline on the visible terminal. `y` proceeds; `n` writes nothing and refuses the launch. | Refuse without writing, and name `yolo host apply --assert` as the one-way door. |
| Local pack `AGENTS.md` to `briefing/` move | Performed directly in the write pass. | Same. |
| Briefing adoption (`confirmBriefingAdoption`) | Prompt inline. `y` migrates and composes; `n` skips only the briefing kind. | Isolate only the briefing kind, with a non-suppressible disclosure naming the skipped destinations and the next step. |
| Skills adoption (`confirmSkillAdoption`) | Prompt inline. `y` migrates and composes; `n` skips only the skills kind. | Isolate only the skills kind, with the same disclosure. |
| Dropped-pack retire (skills and managed config keys) | Retired directly and archived non-destructively, with a non-suppressible disclosure naming each path or key and where it went ([`JHL-D2`](#JHL-D2)). | Same. |

- **Prompts are never buffered.** When a prompt is needed and `hostGateCanPrompt()` is true, the write pass
  writes to the terminal and reads stdin directly. Otherwise it stays buffered and prints one
  `synchronized host configuration` summary plus any non-suppressible disclosures.
- **One writer per home.** `tryHostApplyLock` serializes renders per `$HOME`. A launch that finds the lock
  held proceeds against the current home without corrupting writes.
- **Failure relatedness ([`OQ-HS17`](host-apply-staleness.md#oq-hs17)).** A write failure in the launched
  command's own configuration refuses the launch. A failure in another pack's configuration is reported
  and does not stop the launch.
- **Incomplete or skewed pack sets.** An unresolvable or malformed pack refuses to render or retire
  anything. A skewed set skips rendering and warns, and the launch runs against the previous render.
- **Empty `packs`.** Under `own`, `packs = []` still runs the direct dropped-pack retirement pass.
- **`yolo host apply --assert` is unchanged.** It keeps the dependency gate and its interactive
  confirmations for users who invoke it on purpose.

## Reconcile deselected host-floor entries and reclaim old host builds without apply

The reclaim work is in three places. Each uses the same complete-pack-set rule and the same retirement
fence, so none of them depends on `yolo host apply`.

1. **`yolo prune`.** Dry run reports deselected launchers and records (`PruneHostFloorDeselected`, which
   calls `Floor.Reconcile(progs, false)`). `--apply` removes them, and removes unused Node releases through
   `dropUnusedNode` when no newer record or retained install blocks it. This runs under both
   `host_management` modes.
2. **Automatic store GC.** The `host-floor` and `host-trees` families (`FamilyHostFloor` and
   `FamilyHostTrees` in `internal/storegc/families.go`) reclaim superseded versions and deselected entries
   on their passes. A pass that cannot prove the pack set complete removes nothing
   ([`bounded-pack-and-snapshot-gc/README.md`](bounded-pack-and-snapshot-gc/README.md)).
3. **Quiet launch housekeeping.** After `yolo host -- <cmd>` resolves user-scope packs, a quiet, debounced
   reconcile runs. It never blocks exec and never touches `cmd0`.

**Complete pack set required.** `Reconcile` runs only when `config.UserScopeSelectedPackResolution()`
returns no error, no problems, and a complete selection. The variants that drop malformed entries or skip
vanished paths are not used, because they compute `Complete()` over the survivors. An absent or empty
floor directory short-circuits to nothing without resolving packs.

**Unlink-only safety.** `Reconcile` removes `bin/<bin>`, `records/<bin>.json`, and unreferenced Node
releases. A running process keeps its open inodes. Install bytes are reclaimed separately, under the lease
fence below.

**Mode-independent.** `<state>/host-floor/` is yolo-owned state, not `$HOME` configuration, so this runs
under both `host_management` modes.

### Per-version leases

Each version directory under `<state>/host-floor/programs/<bin>/<version>/` and
`<state>/host-trees/<slug>/<version>/` holds a `.lease` file (`internal/hostlease`). A host launch takes a
shared `flock` on the floor version it execs from and on each `host-trees` version linked for `cmd0`. The
lock is inherited across `exec` (`acquireHostLeases` in `internal/cli/host.go`), and the kernel drops it
when the process or any descendant exits, including on `SIGKILL`.

The retirement fence is shared by `PruneHostFloorLeased`, `PruneHostFloorRetained`, `PruneHostTreesLeased`,
`PruneHostTrees`, automatic store GC, and housekeeping:

1. Identify candidate version directories that the current pointer does not reference.
2. Re-verify the pointer under the per-program or per-tree fence.
3. Probe the version's `.lease` with `hostlease.Busy`. If no session holds it, remove the version. If a live
   host session holds it, keep it.

**Legacy pre-lease directories.** A version with no `.lease` file predates leases, so its liveness is
unknown. Automatic GC and housekeeping keep it. `yolo prune --apply` reclaims an unreferenced legacy
directory when no live session holds it.

**Honest hints.** Retained-version hints and inventory rows name lease-gated automatic reclaim and
`yolo prune --apply`, and they disclose that a running host session may still read these bytes.

## Ensure only the launched command at host launch and install the rest on first use

`hostReadinessAct` (`internal/cli/hostreadiness.go`) ensures only the launched command's own programs. For
the `cmd0` the user launched, it ensures:

- `cmd0`'s own program, or its Homebrew tap program through `brew install` when `cmd0` is a tap program;
- `cmd0`'s own fork and patched-extension resources;
- `cmd0`'s projected MCP server programs. These are still ensured eagerly, and the launch is refused on
  failure unless `YOLO_ALLOW_MISSING_PROGRAMS=1` is set. That bypass never applies to `cmd0` itself.

Unrelated selected packs' `npm`, `native`, `source`, and `brew` programs are never installed, rebuilt,
refreshed, or lock-waited during a launch. A patch failure in an unrelated fork is disclosed read-only, with
no `Floor.Ensure`, no advance, and no lock wait.

**First-use launchers (`internal/cli/hostlazy.go`).** The launch writes a directory of thin launchers at
`paths.HostLazyBinDir()`, which is `lazy/` under `GeneratedBinDir()`. Each launcher is
`exec <yolo> host -- <bin> "$@"` for one floor-eligible or Homebrew command of the selected packs. MCP server
binaries get none, because the eager MCP ensure installs them.

- `hostChildPath` puts the launcher directory after the caller's `PATH` and `host_path`, and before the
  floor's `bin/`. A same-named executable the user already has still wins and never enters `yolo host`.
- `hostpath.ManagedDirs()` skips the directory in `PATH` lookups, so `yolo host -- <bin>` never resolves to
  its own launcher. This prevents recursion.
- A child that invokes a selected command, provisioned or not, installs or updates it through the launcher
  on first use.

## 5. Role of `yolo host apply`

- `yolo host apply` is the explicit verb for dry-run inspection (`--format json`) and for forcing a full home
  sync (`--assert`).
- `yolo host apply --revert` is the withdrawal verb under `host_management = "none"`.
- Under `host_management = "own"`, no routine launch notice, deferral message, `yolo stores` row, or
  `yolo check` finding asks the user to run `yolo host apply --assert` to converge surfaces, retire dropped
  packs, prune deselected floor entries, or reclaim old host builds.

## Current values

| Quantity | Value | Where |
| :--- | :--- | :--- |
| Superseded `host-floor` and `host-trees` versions kept by automatic reclaim, besides the served one | the `HostSnapshotKeep-1` newest unlinked versions (`HostSnapshotKeep` = 3) | `internal/prune/hosttrees.go`, `internal/prune/hostfloor.go` |
| Lock on an executing version | shared `flock`, inherited across `exec` | `internal/hostlease`, `acquireHostLeases` |
| Launcher directory | `lazy/` under `GeneratedBinDir()` | `paths.HostLazyBinDirUnder` |

## 6. Decision ledger

| ID | Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="JHL-D1"></a>**JHL-D1** | Per-kind handling replaces the all-or-nothing `BlockingDecisions()` skip. Missing dependencies are disclosed and skipped. One-way prompts run inline on a TTY. Off a TTY, only the blocked kind is isolated, and every other kind renders. | 2026-12-09 | [§2](#converge-host-launches-per-kind-and-retire-dropped-packs-directly) | `6338e166e`, `32d9ce4d2`, `aa1cab1f8` |
| <a id="JHL-D2"></a>**JHL-D2** | Dropped-pack outputs (skills and managed config keys) retire directly on launch under `own`. They are archived non-destructively, with a non-suppressible disclosure, matching convergent pack `files` retirement ([`OQ-R25`](pack-system.md#OQ-R25)). | 2026-12-09 | [§2](#converge-host-launches-per-kind-and-retire-dropped-packs-directly) | `6338e166e`, `32d9ce4d2`, `aa1cab1f8` |
| <a id="JHL-D3"></a>**JHL-D3** | Deselected floor reconciliation (`Floor.Reconcile`) runs in `yolo prune`, automatic store GC, and quiet housekeeping whenever user-scope packs resolve completely, under both `own` and `none`. It no longer depends on `yolo host apply --assert`. | 2026-12-09 | [§3](#reconcile-deselected-host-floor-entries-and-reclaim-old-host-builds-without-apply) | `885913a65` |
| <a id="JHL-D4"></a>**JHL-D4** | Per-version `.lease` `flock` files, inherited across `exec`, gate reclaim of `host-floor` and `host-trees` versions under a retirement fence. Automatic GC keeps legacy pre-lease directories. The hints name lease-gated reclaim and `yolo prune --apply`. | 2026-12-09 | [§3](#reconcile-deselected-host-floor-entries-and-reclaim-old-host-builds-without-apply) | `9103fa1fd`, `8e495fb55`, `859ca43a9`, `885913a65` |
| <a id="JHL-D5"></a>**JHL-D5** | `yolo host apply` stays an explicit, optional verb, and `--revert` stays under `host_management = "none"`. It is never a mandatory step for host launches or garbage collection. | 2026-12-09 | [§5](#5-role-of-yolo-host-apply) | `6338e166e`, `885913a65`, `97b93e570` |
| <a id="OQ-JHL1"></a>[**OQ-JHL1**](#OQ-JHL1) | *Owner ruling (lazy vs. eager JIT):* keep readiness lazy. A launch ensures `cmd0`, its patched extensions, and its MCP programs. Every other selected command installs or updates on its first use through a launcher. This supersedes the eager pre-install in [`HNR-D1`](host-agent-environment.md#HNR-D1). | 2026-12-18 | [§4](#ensure-only-the-launched-command-at-host-launch-and-install-the-rest-on-first-use) | `97b93e570`, `a50a62557`, `76e68fbe7` |

## Why it's this way

The reasons behind the shape above. Each ruling keeps its original ID.

| ID | Ruling | Why |
| :--- | :--- | :--- |
| `JHL-D1` | Decide per kind, not for the whole gate. | One pending prompt used to stop every host surface from converging, so a patched extension or repo instruction could stay stale for weeks. |
| `JHL-D2` | Retire dropped-pack outputs at launch. | Leaving them behind until a verb ran kept stale skills and keys live indefinitely. Archiving keeps this non-destructive. |
| `JHL-D3` | Reconcile the floor outside `yolo host apply`. | Deselection was tied to a verb the user did not have to run, so removed programs kept their launchers. |
| `JHL-D4` | Gate reclaim on per-version leases. | Inferring liveness was not possible, so old builds were never reclaimed. A kernel `flock` drops with its holder, so no dead pid can keep a version alive. |
| `JHL-D5` | Keep `yolo host apply` optional. | Routine work must not depend on a verb the user has to remember. |
| `OQ-JHL1` | Keep readiness lazy. | Eager readiness made every launch wait on, and fail because of, unrelated installs and rebuilds. A first-use launcher gives the same availability, and its cost is paid only when a command is used. |
