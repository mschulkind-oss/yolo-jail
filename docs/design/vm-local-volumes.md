---
title: "Where a VM jail keeps the folders only it uses, and why they should stop crossing to the Mac"
date: 2026-10-08
status: accepted
stage: DECIDED
next: "Run the Mac probe (.github/workflows/ac-volume-probe.yml on container 1.5.0) to verify premise P3 (a named volume mounted after the workspace share, at a path inside it), what a fresh volume's root holds (lost+found), and how many volumes one Apple Container VM takes; then complete vm-local-volumes-plan.md against the tree and build VL-D1 through VL-D12"
tags: [design, macos, apple-container, podman-machine, virtiofs, performance, per-side, volumes]
summary: "On a Mac, an Apple Container or Podman Machine jail keeps its own copy of .venv, node_modules and every other per_side_paths entry in a Mac folder shared into the VM over virtiofs, where each small-file operation the guest cannot serve from its cache is a round trip to the Mac. The host never reads those copies; they exist because the two sides need different binaries. Audited against the 2026-12-02 tree and settled as four designer decisions (VL-D9 to VL-D12, reversible by the owner): each per-side path is backed by a labelled named volume per workspace+setup by default on both Apple Container and Podman Machine (no new opt-in key), ~/.cache stays host-managed rather than moving to a VM-local volume, database data folders opt in through per_side_paths, and each newly created side disk starts empty while naming any non-empty old venv-shadows folder once for removal."
vantage:
  status-chip: true
---

# Where a VM jail keeps the folders only it uses, and why they should stop crossing to the Mac

**Status:** 2026-12-02. Audited against `8b6d68bd7`; nothing built yet. Every timing is from the
Mac runs in [the file-cost research](../research/apple-container-file-cost.md) and
[the runtime comparison](../research/macos-vm-runtime-comparison.md), none of them through yolo
with this design. All four open questions ([OQ-VL1](#OQ-VL1)–[OQ-VL4](#OQ-VL4)) are settled as
**designer decisions (reversible by the owner)** ([VL-D9](#VL-D9)–[VL-D12](#VL-D12)) in the
[Decision ledger](#decision-ledger).

> **In short.** The per-side set is already the list of folders a VM jail owns alone, so on a
> VM backend each should live on a disk the VM serves itself, not on a Mac folder the jail
> reaches through virtiofs.

**Why it matters.** A Python or Node project's hottest trees are its virtualenv and its
`node_modules`. On a shared folder every install, every cold import and every tree walk pays a
round trip per file: an offline `pip install` took 8.35 s there and 2.01 s on a VM-local disk,
and ripgrep over the virtualenv 1.568 s against 0.019 s
([the runtime comparison, §3.1](../research/macos-vm-runtime-comparison.md#31-on-a-vm-local-disk)).
Warm work the guest has cached runs closer to native.

**The shape.** One labelled named volume per workspace+setup per per-side path, mounted over that
path in place of today's host-folder bind, on the model of
[the tool disk](../research/macos-backend-performance.md#10-decision-ledger).

**Cost.** The host can no longer look inside the jail's copies, a moved workspace loses them, and
the first launch after the change starts each side disk empty so each path is refilled once
([VL-D12](#VL-D12)).

**Start at [§3](#3-the-design)** — the mechanism; [§4](#4-behavior-in-every-case) says what each
case does.

**Needs your ruling:** None. All four questions are settled as designer decisions (reversible by
the owner) in the [Decision ledger](#decision-ledger).

**Reads with:** [apple-container-file-cost.md](../research/apple-container-file-cost.md) (why file
work is slow, the sketch this replaces, and [the Mac-runner probe](../research/apple-container-file-cost.md#5-a-planned-probe-on-the-mac-runner)),
[the state-separation reference](../reference/jail-state-separation-design.md) (what the per-side
set is, and [SS-3](../reference/jail-state-separation-design.md#ss-3), the ruling this partly
supersedes), [the backend benchmark's ledger](../research/macos-backend-performance.md#10-decision-ledger)
(the tool disk), [cache-isolation.md](cache-isolation.md) (why `~/.cache` stays host-managed here
under [VL-D10](#VL-D10)), [vm-local-volumes-plan.md](vm-local-volumes-plan.md) (the companion
implementation-plan seed, ready to complete once the Mac probe confirms P3).

---

## Terms

- **Per-side path** — a workspace-relative path the host and the jail each see their own copy
  of: `.venv`, `node_modules`, the venv path a workspace's `mise.toml` names, and every
  `per_side_paths` entry. Defined in
  [the state-separation reference](../reference/jail-state-separation-design.md); `yolo config-ref`
  has the key.
- **Shared folder** — a Mac folder shown inside a VM through virtiofs, so the Mac's file system
  answers every operation the guest cannot serve from its cache
  ([the file-cost research's terms](../research/apple-container-file-cost.md#terms)).
- **VM-local disk** — a disk the guest's own kernel serves. On Apple Container a named volume is
  an ext4 image attached as a block device; on Podman Machine a named volume is a directory on the
  machine's own disk.
- **Tool disk** — the named volume an Apple Container jail mounts at `/mise`, one per workspace,
  coined in [the backend benchmark](../research/macos-backend-performance.md#terms).
- **Side disk** *(coined here)* — the named volume that backs one per-side path of one workspace
  on a VM backend. Not a tool disk (that holds mise's installs, at `/mise`, outside the
  workspace), and not a scratch volume (per launch, deleted with it).
- **VM backend** — Apple Container, and Podman on a Mac (Podman Machine). Not podman on Linux,
  whose binds are already the host's own file system, and not `macos-user`, which has no VM.

## 1. Goal and non-goals

**Goal.** Every per-side path of a VM-backend jail is served by the VM's own kernel, with no new
config key and no change to what the host sees of the workspace.

**Non-goals:**

- **The workspace itself stays a shared folder.** The source tree is what both sides edit.
  `git status` and ripgrep over it stay about 5 times native
  ([the benchmark's M5 and M6](../research/macos-backend-performance.md#timings-m5-to-m12)); faster
  sharing is a different question
  ([the runtime comparison, §6](../research/macos-vm-runtime-comparison.md#6-is-there-an-open-stack-with-faster-shared-folders)).
- **No change on podman on Linux or on `macos-user`.** Linux binds are native already;
  `macos-user` shadows nothing (the per-side set is not enforced there, `yolo config-ref` says so).
- **No sync between the two copies.** The per-side rule is that the sides never share these
  trees; this design keeps it.
- **No new mount surface.** The `mounts` key keeps its rule that a writable mount lands under
  `/ctx` and only from user scope (`ParseMountElement` and `rwMountTrusted` in
  [`internal/config/mounts.go`](../../internal/config/mounts.go)).
- **No change to the jail's home, `~/.cache`, or `/tmp`.** The home stays the workspace's
  per-setup home dir over virtiofs, scratch stays tmpfs (Apple Container) or scratch volumes
  (Podman), and `~/.cache` stays a host-managed bind ([VL-D10](#VL-D10), designer decision,
  reversible by the owner; cache isolation is governed independently by
  [cache-isolation.md](cache-isolation.md)).

## 2. What exists today

READ at `8b6d68bd7`:

- **The per-side set** is computed in [`internal/perside`](../../internal/perside/perside.go):
  `DefaultRels` gives `.venv`, `node_modules` and the mise venv path when it differs from `.venv`,
  and `UserRels` adds `per_side_paths`. The set is root-relative; a monorepo's nested
  `node_modules` must be listed.
- **Its backing** is a host folder per path, `<workspace>/.yolo/setups/<setup>/home/venv-shadows/<rel>`
  (or the legacy `<workspace>/.yolo/home/venv-shadows/<rel>` before setup-home migration) with
  `/` written as `__`, bound over `/workspace/<rel>` by `venvShadowMountArgs`
  ([`internal/cli/run/mounts.go`](../../internal/cli/run/mounts.go)), after the workspace's own
  mount. `ensureBindSourceDir` replaces any symlink the jail left at the backing path before
  binding. Every container backend takes the same bind, sealed launches included. Placing the
  backing in the workspace state dir is the ruling
  [SS-3](../reference/jail-state-separation-design.md#ss-3), so it moves and is deleted with the
  workspace.
- **On a VM backend that bind is a shared folder.** On Apple Container it is one more virtiofs
  share; on Podman Machine the bind source crosses the machine's share (podman's behavior, not
  yolo's; not verified on a Mac).
- **Apple Container binds the whole setup home (`wsState`) at `/home/agent`**
  (`appleContainerBaseMounts`, [`assemble_parts.go`](../../internal/cli/run/assemble_parts.go)),
  so INFERRED from the two argv builders: the jail also sees its per-side copies under
  `~/venv-shadows/`.
- **The tool disk** is built: a labelled named volume per workspace+setup (keyed by the
  setup-qualified jail name `runtime.JailName`, with `runtime.IsJailOfResolved` matching both
  setup-qualified and legacy names), created before `container run` on a fresh launch, reaped by
  `yolo prune` once its workspace is gone, and listed by `yolo stores`
  ([MB-D1 to MB-D8](../research/macos-backend-performance.md#10-decision-ledger)). It exists on
  Apple Container only; its code is specific to `/mise` and to the `container` command
  (`internal/prune/misevolumes.go`, `internal/cli/run/actooldisk.go`,
  `internal/cli/stores/tooldisks.go`), and its listing drops any volume name it does not parse.
- **The jail runs as root** (no `--user`), so a root-owned fresh volume is writable by the agent.
  On a rootless Podman Machine the container's root maps to the machine's user, which owns the
  volume it creates.
- **One setup of a workspace runs one jail.** A second `yolo` in that setup attaches to the
  running jail (`runContainer` in [`internal/cli/run/run.go`](../../internal/cli/run/run.go));
  only a capture jail skips the attach, and it runs in a scratch workspace of its own.
- **Nothing removes a per-side copy today** but deleting the workspace. No verb deletes
  `venv-shadows`, and `yolo stores` does not list it.

## 3. The design

### 3.1 Principles

- **P1. The per-side set is the whole selection.** A path is VM-local exactly when it is
  per-side. No second list, no new key: the set already means "the host must not see the jail's
  copy", which is the one condition under which a VM-local disk loses nothing the host uses.
- **P2. One side disk per workspace per path.** Never shared between workspaces, so two
  workspaces' jails run at once, as the tool disk made possible for `/mise`.
- **P3. The mount nests.** A side disk is mounted at `/workspace/<rel>` after the workspace share,
  so inside it. That works for binds today; for a named volume on Apple Container it is
  **unverified**, and the build waits on one Mac run that shows it ([§7](#7-risks)).
- **P4. A side disk never refuses a launch.** A failure to create or attach one falls back to
  today's host-folder bind for that path, said with the command that clears it.
- **P5. yolo never deletes a side disk a workspace may still use.** A workspace it cannot prove
  gone keeps its disks.
- **P6. Only the jails a user works in get side disks.** Sealed launches and capture jails keep
  host-folder binds: a sealed build keeps its state in its own workspace by design (`seal.go`),
  and a capture jail's scratch workspace is deleted after one run.

### 3.2 Mechanism

Implementation decisions, recorded in the [ledger](#decision-ledger):

- **Name** ([VL-D1](#VL-D1)): `<container name>.side.<first 12 hex digits of SHA-256 of the
  path>`, the path first normalized (`path.Clean`, so `./x`, `x/` and `x` are one disk). Because
  `<container name>` is the setup-qualified jail name (`runtime.JailName`), two setups of one
  workspace get distinct side disks, and the name parses back to its jail name exactly, as the
  tool disk's does.
- **Labels** ([VL-D2](#VL-D2)): the tool disk's owner and workspace labels, plus
  `org.yolo-jail.per-side=<path>`, the normalized path. The label is how prune and `yolo stores`
  say which folder a disk holds.
- **Creation** ([VL-D3](#VL-D3), [VL-D12](#VL-D12)): on a fresh launch, before the runtime's
  `run`, for each path in the set: inspect, and create empty with the labels if missing. Never on
  an attach (P6 excludes sealed and capture launches). A create that fails because the disk now
  exists is success. A `--dry-run` launch creates nothing and prints the argv with the side-disk
  mounts it would use.
- **Mount** ([VL-D4](#VL-D4)): `-v <side disk>:/workspace/<path>` replaces the host-folder bind
  for that path, in the same argv position, after the workspace mount. Everything keyed on the
  path string (the skills reader's exclusion, the jail's venv precreate) is unchanged; the
  persistence map (`internal/cli/run/persistencemap.go`) keeps `/workspace/<path>` as its
  destination and reports the side disk volume name as its backing source (matching how `/mise`
  reports `prune.MiseVolumeName(cname)` on Apple Container).
- **Reaping** ([VL-D5](#VL-D5)): `yolo prune` removes a side disk only when its workspace label
  names a directory that does not exist **and whose parent directory does exist**, the label
  matches the name (`runtime.IsJailOfResolved`, matching `MiseVolume.State`), and no container
  names the disk; never forced. A workspace under a missing parent (an unmounted share, an
  unplugged disk) reads as *unknown* and keeps its disks (P5).
- **Listing** ([VL-D6](#VL-D6)): `yolo stores` lists each side disk with its workspace, its path
  and prune's verdict. Its size is the allocated size where the runtime exposes the image (Apple
  Container), and *unknown* otherwise.
- **First-launch message** ([VL-D7](#VL-D7)): when a launch created a side disk and the old
  `venv-shadows/<rel>` folder is non-empty, it says so once for that path, with the folder's size
  and the `rm -rf` that frees it. Creating the disk is what makes the message once.
- **Default scope and opt-in** ([VL-D9](#VL-D9)–[VL-D11](#VL-D11), designer decisions, reversible
  by the owner): side disks are the default on both VM backends (Apple Container and Podman
  Machine on macOS) with no new opt-in boolean; `~/.cache` stays host-managed rather than moving
  to a VM-local disk; and database data folders join by being listed in `per_side_paths`.

### 3.3 Where each backend lands

| Backend | Per-side path backed by | Change |
| :--- | :--- | :--- |
| Apple Container (`apple-container-self`) | a side disk (an ext4 image on virtio-blk) ([VL-D9](#VL-D9)) | yes |
| Podman Machine (macOS, `podman-self`) | a side disk (a podman volume on the machine's disk) ([VL-D9](#VL-D9)) | yes |
| podman on Linux (`podman-self`) | the host folder, as today | none |
| `macos-user` (`seatbelt-self`, `seatbelt-yolo-account`) | nothing; the sides share the path, as today | none |
| any backend, sealed or capture launch | the host folder, as today | none |

### 3.4 Podman Machine's lifecycle

Podman has none of the tool disk's machinery, so it is specified here rather than inherited:

- **Create:** `podman volume create --label …` before `podman run`, as on Apple Container. Podman
  would create a missing named volume itself, unlabelled; yolo creates first so the labels exist.
- **List and reap:** `podman volume ls --filter label=org.yolo-jail.owner=yolo`, with the same
  rule as [VL-D5](#VL-D5); `podman volume rm`, never forced.
- **Size:** *unknown* in `yolo stores`; the volume lives inside the machine's disk, which the host
  cannot measure per volume.
- **`podman machine rm`** deletes every side disk with the machine; the next launch creates new,
  empty ones ([VL-D12](#VL-D12)).
- **A full machine disk** surfaces as a write error in the jail; it is the machine's disk filling,
  as it would for any podman volume, and `podman system df` is the next step to name.

## 4. Behavior in every case

| Case | What happens |
| :--- | :--- |
| **Default set** | `.venv` and `node_modules` are always in it, so two side disks; three when a mise venv path other than `.venv` is declared |
| **Database data folder** | Listed in `per_side_paths` ([VL-D11](#VL-D11)); gets a side disk on Mac VM backends, a per-workspace host-folder shadow on Linux podman, and stays shared on `macos-user` |
| **Path absent in the workspace** | The side disk is created empty and mounted; what the runtime leaves in the host tree as a mountpoint is podman's documented behavior and unverified on Apple Container |
| **Path is a file or symlink on the host** | Same as today: skipped with a warning, no side disk made |
| **Duplicate entries** | The set is normalized and deduplicated before this runs; one side disk |
| **Nested entries** (`a` and `a/b` both per-side) | Each gets a disk. Apple Container mounts in argv order, unverified; podman sorts mounts by destination depth. The argv puts a parent before its child either way |
| **First launch after the change** | Each new side disk starts empty ([VL-D12](#VL-D12)). The jail's venv precreate makes a `.venv` only where a mise config declares one and mise resolves `uv` and `python`; elsewhere `.venv` is an empty directory until the user installs. The [VL-D7](#VL-D7) message names any non-empty old `venv-shadows/<rel>` folder once |
| **A fresh disk's root is not empty** (ext4's `lost+found`, if the formatter makes one) | Unverified; the Mac run checks it. If it is there, a tool that refuses a non-empty target (`uv` without `pyvenv.cfg`, `npm`) is the risk, and the design reopens on how to hide it |
| **Old host copy in `venv-shadows`** | Left in place, untouched; still visible at `~/venv-shadows/` on Apple Container |
| **Create fails** (runtime error, disk full) | Warned with the runtime's error and the `volume rm` that removes a half-made disk; that path falls back to the host-folder bind (P4); the launch goes on |
| **The runtime refuses an attachment at `run`** | Only an Apple Container failure carrying `VZErrorDomain` with "The storage device attachment is invalid" counts. yolo removes the half-created container, retries once with every side disk replaced by its host-folder bind, and says that the side disks were refused, that the jail now sees the old host copies, and what the user can send upstream. Nothing is remembered: the next fresh launch tries the disks again. Any other `run` failure is reported as today, with no retry |
| **Attach to a running jail** | No disks are created or checked; the running jail already has its mounts |
| **Two workspaces at once** | Each has its own disks (P2); no conflict |
| **Two jails of one workspace** | Cannot arise: the second launch attaches. Capture jails take no side disks (P6) |
| **Workspace deleted** | Its disks become reclaimable once its parent exists; the next `yolo prune --apply` removes them |
| **Workspace moved or renamed** | The disks stay with the old path and become reclaimable; the moved workspace's next launch makes new ones. A regression against today, where the copies move with `.yolo` ([§6](#6-cost)) |
| **Workspace on an unmounted share** | Its parent is missing, so it reads as unknown and keeps its disks (P5) |
| **Path removed from `per_side_paths`** | Its disk is kept and listed with its path; `yolo stores` does not say whether the path is still per-side, since it does not load each workspace's config. The path is the workspace's own folder again, as today |
| **A jail writes `per_side_paths`** | The workspace config is writable from the jail, so the next launch could create a disk per new entry. The launch's config-change confirmation shows the change first ([config-safety.md](../reference/config-safety.md)) |
| **Older yolo on the same workspace** | Binds the host folder as before and never sees the disks; the two copies diverge, which is the per-side rule's normal state |

**Concurrency.** Creation runs inside the fresh launch, while the launch lock that serializes
launches of one workspace is held, so two creators of one disk cannot race. Two workspaces create
different disks.

**Forbidden behavior:**

- never create, inspect or remove a side disk on an attach;
- never force a removal, never remove a disk a stopped container still names;
- never remove a disk whose workspace yolo cannot prove gone;
- never refuse a launch over a side disk;
- never mount a side disk anywhere but `/workspace/<its path>`.

**Done looks like:**

- In an Apple Container jail, `/proc/mounts` shows `/workspace/.venv` and
  `/workspace/node_modules` as `ext4`, and the workspace itself as `virtiofs`.
- In one session, the same offline `pip install` (interpreter and wheels in the same places)
  takes at most half as long into a side disk as into the host-folder bind.
- No mount in a jail launched after the change targets `.yolo/home/venv-shadows/`.
- `yolo stores` lists each side disk with its path; deleting the workspace and running
  `yolo prune --apply` removes them, and unplugging the disk a workspace lives on does not.
- Two workspaces' Apple Container jails run at once.
- On Podman Machine, `podman volume ls` shows the side disks with their labels, and the jail's
  `/workspace/.venv` is on the machine's own disk.

## 5. Alternatives considered

| Alternative | Verdict |
| :--- | :--- |
| **A new key listing VM-local folders**, as the file-cost sketch proposed | Rejected: the per-side set already names them, and two lists would drift. A folder the jail must own on a VM is per-side by definition |
| **One machine-wide volume holding every workspace's per-side trees** | Rejected on Apple Container: a volume attaches to one VM at a time, so it shuts out the next workspace's jail, the defect [OQ-MB1](../research/macos-backend-performance.md#10-decision-ledger) fixed for `/mise` |
| **A single side disk per workspace, with each path a subdirectory of it** | Rejected: a subdirectory mount of a named volume is not a `container run` option read in the source, and one disk per path keeps reaping per path |
| **Faster shared folders instead** (a cache policy on VZ's virtio-fs, or another stack) | Not a substitute: no open option measured near a VM-local disk ([the runtime comparison, §6](../research/macos-vm-runtime-comparison.md#6-is-there-an-open-stack-with-faster-shared-folders)); pursued separately as an upstream request |
| **`macos-user` for these workloads** | Already the answer for native-speed files; this design is for the jails that run on a VM |

## 6. Cost

- **The host cannot inspect the jail's copies.** Today it can read
  `.yolo/setups/<setup>/home/venv-shadows/` (or legacy `.yolo/home/venv-shadows/`); with a side
  disk only `container exec` (or `podman exec`) reaches it. Nothing in yolo reads those copies
  from the host.
- **[SS-3](../reference/jail-state-separation-design.md#ss-3) no longer holds on a VM backend.**
  The backing leaves the workspace state dir for the runtime's volume store, so a moved or
  renamed workspace loses its jail copies, and `rm -rf <workspace>` no longer frees them until
  `yolo prune --apply`.
- **One refill per path per workspace** on the first launch after the change ([VL-D12](#VL-D12)).
- **Disk.** A side disk is sparse, but whether space a guest frees (deleting a `node_modules`)
  goes back to the image is not verified, so a disk may stay at its high-water mark. Each
  defaults to `container`'s 512 GB sparse ceiling, as the tool disk does.
- **The old host copies stay** until the user deletes them; the launch names each once.

## 7. Risks

| Risk | Mitigation |
| :--- | :--- |
| **P3 is false on Apple Container**: a named volume cannot mount inside a virtiofs mount | Checked on one Mac before the build, on `container` 1.5.0, via [`.github/workflows/ac-volume-probe.yml`](../../.github/workflows/ac-volume-probe.yml) (written 2026-11-12, not yet run) or by hand, in yolo's order: `container run -v <dir>:/workspace -v <vol>:/workspace/.venv …`, then `/proc/mounts`; the reverse order recorded beside it. If yolo's order fails, this design reopens, since no path in the workspace could take a side disk |
| **The VM refuses past some number of block devices** | Not measured; the default set adds two or three to the tool disk. The same Mac run counts how many volumes one VM takes. The attachment-refused row in [§4](#4-behavior-in-every-case) keeps the launch alive |
| **A fresh disk's root holds `lost+found`** | The same Mac run lists a fresh disk's root and runs `uv sync` into it |
| **A refusal names no device** | `VZErrorDomain Code=2` did not say which attachment it refused in [the two-jail check](../research/macos-backend-performance.md#7-found-on-the-way-two-apple-container-jails-may-mount-one-ext4-disk), hence the all-or-nothing retry |
| **A user's per-side path holds data they care about** (a database folder listed in `per_side_paths`, [VL-D11](#VL-D11)) | P5 and [VL-D5](#VL-D5): a disk is removed only when its workspace is provably gone. A moved workspace still strands it |
| **A test harness collects disks** | The integration harness removes a test workspace's side disks by its workspace label, since their names are hashes it cannot derive without the config |

## Open Questions

None. All four filed questions ([OQ-VL1](#OQ-VL1)–[OQ-VL4](#OQ-VL4)) are settled as designer
decisions (reversible by the owner) in the [Decision ledger](#decision-ledger).

## Decision ledger

Implementation decisions `VL-D1`–`VL-D8` sit under the per-side rule and the tool disk's precedent.
Decisions `VL-D9`–`VL-D12` were settled on 2026-12-02 as **designer decisions (reversible by the
owner)** — none is an owner ruling, and the owner may overturn any of them before or after
implementation.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="VL-D1"></a>VL-D1 | *Implementation decision.* A side disk is named `<container name>.side.<12 hex of SHA-256 of the normalized path>` (where `<container name>` is the setup-qualified jail name `runtime.JailName`); the path itself goes in a label, because a path can hold characters a volume name cannot | 2026-10-08 | [§3.2](#32-mechanism) | — |
| <a id="VL-D2"></a>VL-D2 | *Implementation decision.* Labels: the tool disk's owner and workspace labels, plus `org.yolo-jail.per-side=<normalized path>` | 2026-10-08 | [§3.2](#32-mechanism) | — |
| <a id="VL-D3"></a>VL-D3 | *Implementation decision.* Created on a fresh launch only, under the launch lock, never for a sealed or capture launch; inspect then create; a create that fails because the disk exists is success; a dry run creates nothing | 2026-10-08 | [§3.2](#32-mechanism), [§4](#4-behavior-in-every-case) | — |
| <a id="VL-D4"></a>VL-D4 | *Implementation decision.* The side disk replaces the host-folder bind at the same path string and argv position; nothing keyed on the destination path changes, and the persistence map reports the side disk volume name as its backing source | 2026-10-08 | [§3.2](#32-mechanism) | — |
| <a id="VL-D5"></a>VL-D5 | *Implementation decision.* Prune removes a side disk only when its workspace is missing and that workspace's parent exists, the label matches (`runtime.IsJailOfResolved`), and no container names it; never forced. A missing parent reads as unknown | 2026-10-08 | [§3.2](#32-mechanism) | — |
| <a id="VL-D6"></a>VL-D6 | *Implementation decision.* `yolo stores` lists side disks with workspace, path and prune's verdict; sized by allocated blocks on Apple Container, unknown on Podman Machine | 2026-10-08 | [§3.2](#32-mechanism), [§3.4](#34-podman-machines-lifecycle) | — |
| <a id="VL-D7"></a>VL-D7 | *Implementation decision.* The old-folder message fires when a launch created a disk and the old folder is non-empty | 2026-10-08 | [§3.2](#32-mechanism) | — |
| <a id="VL-D8"></a>VL-D8 | *Implementation decision.* Only an Apple Container storage-attachment refusal triggers the one retry with host-folder binds, after removing the half-created container; nothing is remembered between launches | 2026-10-08 | [§4](#4-behavior-in-every-case) | — |
| <a id="VL-D9"></a><a id="OQ-VL1"></a>VL-D9 ([OQ-VL1](#OQ-VL1)) | *Designer decision (reversible by the owner).* **Option A: side disks are the default on both VM backends (Apple Container and Podman Machine on macOS) for every per-side path, with no new opt-in boolean.** The host never reads these copies, Podman Machine on libkrun gains the most (~4× faster than its virtiofs shared folders), and having one path per matrix cell honors the [fill-the-matrix principle](../reference/fill-the-matrix-principle.md). Partly supersedes [SS-3](../reference/jail-state-separation-design.md#ss-3) on VM backends. Rejected alternatives: **B (opt-in boolean)** (creates two co-equal paths per VM backend); **C (Apple Container only)** (leaves the slowest VM backend, Podman Machine on libkrun, unaddressed). | 2026-12-02 | [§3.2](#32-mechanism), [§3.3](#33-where-each-backend-lands) | — (unbuilt) |
| <a id="VL-D10"></a><a id="OQ-VL2"></a>VL-D10 ([OQ-VL2](#OQ-VL2)) | *Designer decision (reversible by the owner).* **Option B: keep `~/.cache` as a host-managed bind rather than moving it to a VM-local disk.** Preserves P1 (no third volume kind beside tool disks and side disks), keeps `~/.cache` reachable by host-side inventory/reclamation (`yolo stores`, and [cache-isolation.md](cache-isolation.md)'s host-owned allowlist and bounded traversal), and avoids spending another Apple Container block-device attachment before `~/.cache` read cost is measured separately from `.venv`/`node_modules` writes. Rejected alternative: **A (a disk per workspace, like `/mise`)** (breaks P1, puts the jail's cache out of reach of host-side cache management, and is unmeasured). | 2026-12-02 | [§1](#1-goal-and-non-goals), [§3.2](#32-mechanism) | — (unbuilt) |
| <a id="VL-D11"></a><a id="OQ-VL3"></a>VL-D11 ([OQ-VL3](#OQ-VL3)) | *Designer decision (reversible by the owner).* **Option A: database data folders opt into a side disk by being listed in `per_side_paths`, with no new config key.** A database data folder written inside the jail is already per-side on every container backend that shadows it (host-folder shadow on Linux podman, side disk on Mac VM backends, shared on `macos-user`), and P5 + [VL-D5](#VL-D5) protect it from reaping when a parent mount is missing. Rejected alternatives: **B (a second key for VM-local-only paths)** (adds a second list that drifts from `per_side_paths`); **C (nothing)** (leaves in-jail database workloads ~9× slower on Mac VM backends when `per_side_paths` already covers them). | 2026-12-02 | [§3.2](#32-mechanism), [§4](#4-behavior-in-every-case), [§7](#7-risks) | — (unbuilt) |
| <a id="VL-D12"></a><a id="OQ-VL4"></a>VL-D12 ([OQ-VL4](#OQ-VL4)) | *Designer decision (reversible by the owner).* **Option A: each newly created side disk starts empty; nothing is copied from `venv-shadows/<rel>`.** Reinstalling from a lockfile (`uv sync`, `npm ci`, etc.) is the per-side rule's normal recovery, and [VL-D7](#VL-D7) names any non-empty old `venv-shadows/<rel>` folder once with its size and `rm -rf` command. Rejected alternative: **B (one-time copy of `venv-shadows/<rel>`)** (pays a slow first-launch copy over virtiofs and adds a one-shot migration code path and extra Podman Machine mount for a single transition). | 2026-12-02 | [§3.2](#32-mechanism), [§3.4](#34-podman-machines-lifecycle), [§4](#4-behavior-in-every-case), [§6](#6-cost) | — (unbuilt) |
