---
title: "Disk I/O priority — kernel levers, schedulers, and per-backend behavior"
status: accepted
stage: CURRENT
verified: 2026-12-08
verified_commit: d4170e8d1
covers:
  - internal/ioprio/ioprio.go
  - internal/ioprio/disk.go
  - internal/ioprio/sys_linux.go
  - internal/ioprio/sys_other.go
  - internal/ioprio/diskpolicy_darwin.go
  - internal/entrypoint/iopriority.go
  - internal/cli/run/iopriority.go
  - internal/cli/run/backendcaps.go
  - internal/cli/run/assemble.go
  - internal/cli/run/prepare.go
  - internal/cli/run/run.go
  - internal/cli/check/section_iopriority.go
  - internal/config/config.go
  - internal/config/validate.go
  - internal/jailcontent/briefing.go
  - internal/jailcontent/briefingtopics.go
  - internal/macosuser/orchestrator.go
  - internal/macosuser/runplan.go
  - internal/render/configkeys.go
tags: [resources, io, cgroups, bfq, storage, latency, podman, performance, reference]
summary: "As-built reference for yolo-jail's disk I/O priority (`machine.resources.io.priority` / `resources.io.priority`): what each Linux kernel lever reaches by scheduler, entrypoint pinned-thread re-exec on Linux podman, macOS `setiopolicy_np` disk policy on macos-user, per-backend dispositions and launch/briefing/`yolo check` disclosures, non-goals, and settled decisions (`OQ-IO1`–`OQ-IO7`, `IO-D1`–`IO-D17`)."
---

# Disk I/O priority — kernel levers, schedulers, and per-backend behavior

**Status:** Verified 2026-12-08 against `d4170e8d1`. Graduated from `docs/design/io-priority.md`.
BUILT: `resources.io` config validation and shorthand ([`IO-D3`](#IO-D3), [`IO-D14`](#IO-D14));
Linux entrypoint pinned-thread `ioprio_set` + single re-exec with `ioprio_get` read-back
([`OQ-IO1`](#OQ-IO1), [`IO-D1`](#IO-D1), [`IO-D4`](#IO-D4), [`IO-D9`](#IO-D9)); per-backend
launcher decision, disk disclosure line, attach frozen-env handling, and applied-state briefing
([`IO-D2`](#IO-D2), [`IO-D10`](#IO-D10), [`IO-D12`](#IO-D12)); `yolo check` parent-disk resolver
and scheduler grading ([`OQ-IO5`](#OQ-IO5), [`IO-D5`](#IO-D5), [`IO-D11`](#IO-D11)); and
`macos-user` launcher `setiopolicy_np` disk policy ([`IO-D7`](#IO-D7), [`IO-D13`](#IO-D13)). No
cgroup `io.*` half ships in v1 ([`IO-D17`](#IO-D17)), `yolo-cglimit` has no `--io-priority` flag
([`IO-D15`](#IO-D15)), and `yolo host` is out of scope ([`IO-D16`](#IO-D16)).
MEASURED: in a jail nested in a rootless podman jail on Linux 7.1.8, every thread except PID 1
read `be/7` after a launch and after an attach, and both named the Kyber NVMe under LUKS; on a
Mac (GitHub Actions run 37121866798, 2026-10-03), a process-scope `IOPOL_THROTTLE` set on the
launcher reached the sandboxed shell through `sudo`, `env -i` and `sandbox-exec`.
UNMEASURED: a BFQ disk's latency under load, both macOS VM backends, and macos-user's own set on
hardware (`TestMacosUserIOPriorityIsApplied`). Kernel source audited at v7.1.

> **In short.** Process I/O priority is free to set and reaches every program a jail runs, but only
> their reads and synchronous writes on BFQ or mq-deadline disks; buffered writeback answers to a
> cgroup controller a stock rootless host does not delegate. yolo sets a declared priority on every
> thread of a Linux podman jail (and as the launcher's macOS disk policy on macos-user) and names,
> at launch and in `yolo check`, each place it does nothing.

**Reads with:**
- [`backend-parity.md`](backend-parity.md) — the six disposition words (`Honored`, `HonoredBy`,
  `Warned`, `Dropped`, `Refused`) and applied-state briefings.
- [`declaration-parity.md`](declaration-parity.md) — `P1` (never accept a declaration and do
  nothing silently) and `P4` (host-notch scope boundary).
- [`security-shim.md`](security-shim.md) — the cgroup delegate (`yolo-cglimit`), which remains
  scoped to `cpu`, `memory` and `pids`.
- [`../design/resource-groups.md`](../design/resource-groups.md) — owner-managed host cgroup v2
  slices and aggregate I/O ceilings across jails.

---

## Terminology

- **Class.** The Linux kernel's I/O priority class: `RT` (real time), `BE` (best effort, levels
  0–7, 0 highest), `IDLE`, or `NONE` (never set). A scheduler resolves `NONE` from the thread's
  CPU nice value: `BE` at level `(nice + 20) / 5` (`BE4` at nice 0), and `IDLE` under
  `SCHED_IDLE`.
- **Priority.** A class and level set with `ioprio_set(2)`. It belongs to one **thread**, not to a
  process.
- **Writeback.** The kernel writing dirty page-cache pages to disk from its own flusher threads,
  after a buffered `write(2)` has already returned.
- **The cgroup half.** Any setting written into a container's cgroup `io.*` files
  (`io.bfq.weight`, `io.weight`, or `io.prio.class`). Distinct from process priority; not shipped
  in v1 ([`IO-D17`](#IO-D17)).
- **Parent disk.** The physical disk a path's I/O lands on, found by following a mount's source
  through device-mapper slaves and partitions. Only a parent disk has a `queue/scheduler` file; a
  LUKS or LVM device does not.
- **Honored, HonoredBy, Warned, Dropped, Refused.** Dispositions defined in
  [`backend-parity.md`](backend-parity.md#the-six-dispositions).

---

## <a id="non-goals"></a>Scope and non-goals

1. **No bandwidth caps.** Nothing sets `io.max`. When the disk is otherwise idle the jail uses all
   of it; the goal is yielding under contention, not throttling.
2. **No host reconfiguration.** yolo never runs `sudo`, never writes `/etc/systemd`, and never
   changes a systemd unit's properties. Where a host change would help, yolo names it and a human
   makes it.
3. **No enforcement claim.** Process priority is advisory: any thread can raise its own class
   back to `BE0` without a capability. yolo sets it and never tells anyone the agent cannot undo
   it.
4. **No per-job weight through the cgroup delegate.** `yolo-cglimit` (`internal/cgd`) stays fixed
   at three operations and three controllers (`cpu`, `memory`, `pids`) and gains no `--io-priority`
   flag ([`IO-D15`](#IO-D15)).
5. **Host-side watchers** (an indexer or IDE descending into a jail's build directory) are those
   tools' configuration.
6. **No priority for work a host process does for the jail.** That work keeps its own priority:
   - **`nix build`.** Wherever the host nix daemon is mounted, the jail runs with
     `NIX_REMOTE=daemon` ([`assemble.go`](../../internal/cli/run/assemble.go)), so a build's
     builders and store writes run in the daemon's processes on the host, outside the jail's
     process tree. Only the client runs in the jail. On NixOS, `nix.daemonIOSchedClass` and
     `nix.daemonIOSchedPriority` configure the daemon unit's `IOSchedulingClass=` and
     `IOSchedulingPriority=` host-wide (default: best effort, level 4).
   - **Host loophole daemons**, which descend from the host `yolo` that started them.

---

## Kernel levers and schedulers

Four Linux levers exist; they differ on whether they reach **writeback** (most of a build's
`target/` output) and which **scheduler** honors them:

| Lever | Who can set it | Reaches writeback | Honored by | Agent can undo it |
| :--- | :--- | :--- | :--- | :--- |
| **Process priority** (`ioprio_set`) | any thread, on itself; `BE` and `IDLE` need no capability | **no** | BFQ (class and level); mq-deadline (class only) | yes |
| `io.bfq.weight` (1–1000, default 100) | the container's cgroup, once `io` is delegated | yes | BFQ | no |
| `io.weight` (1–10000, default 100) | the same | yes | any disk where root enabled iocost in root `io.cost.qos`; off by default | no |
| `io.prio.class` | the same | yes | mq-deadline; BFQ ignores it | no |

Kyber and `none` honor no process priority at all. The only lever that reaches them is `io.weight`
on a disk where root switched iocost on — and on encrypted Btrfs, live host measurement (see [below](#why-no-cgroup-half-ships-in-v1)) showed that even `io.weight` + `io.cost.qos`
cannot isolate desktop responsiveness from shared Btrfs log/transaction commits.

### Process priority

- **Per thread.** `ioprio_set(IOPRIO_WHO_PROCESS, 0, …)` sets the calling thread. A new thread or
  child copies the priority of the thread that created it (`block/ioprio.c`, `blk-ioc.c`). In Go,
  an unlocked call lands on whichever OS thread the goroutine happens to run on (measured with Go
  1.26: 1 of 10 threads held `BE7`, 13 of 16 `exec.Command` children came up unset). Pinned with
  `runtime.LockOSThread`, a set followed by exec arrived with `BE7` in 30 of 30 runs. Every thread
  inherits only once the process re-executes from that pinned thread ([`IO-D1`](#IO-D1)).
- **No privilege required for `BE` and `IDLE`.** Both succeed on oneself without capabilities
  (measured as uid 65534 with no caps, including raising `IDLE` back to `BE0`), and podman's
  default seccomp profile allows `ioprio_set`/`ioprio_get`. `RT` requires `CAP_SYS_ADMIN` or
  `CAP_SYS_NICE` in the initial user namespace, so rootless jails get `EPERM`. LSM hooks may still
  deny the call.
- **Scheduler behavior.**
  - **BFQ** weighs `BE` levels as `(8 - level) * 10`, so `BE7` gets a quarter of `BE4`'s share.
    `IDLE` yields to every other class, with a 200 ms starvation bound (`BFQ_CL_IDLE_TIMEOUT`,
    `HZ/5`) expiring after one request under contention.
  - **mq-deadline** (since Linux 5.14) keeps one queue per class and ignores levels, so `BE7`
    equals `BE4` and only `IDLE` yields (dispatched once a request has waited 10 s).
  - **Kyber and `none`** ignore process priority.
- **No writeback coverage.** A block request carries the submitting task's priority. Buffered
  writes are submitted later by kernel flusher threads, so process priority covers reads and
  synchronous writes only.
- **dm-crypt (LUKS).** dm-crypt submits reads from the caller's context and, by default, writes
  from worker threads (unless opened with `no_write_workqueue`). It copies the priority onto each
  write, so mq-deadline (which reads the request) still sees it, while BFQ (which reads the
  submitting thread's I/O context via `bfq_check_ioprio_change`) sees it on reads only.
- **Unset reads `none/0`.** `ioprio_get` returns the raw value; `nice(19)` leaves it `none/0`
  even though BFQ serves it as `BE7`.

### Why no cgroup half ships in v1

- systemd's stock `user@.service` delegates `pids memory cpu`, not `io`, so `io.weight`,
  `io.bfq.weight`, `io.prio.class` and `io.max` are absent in stock rootless containers.
- `io.bfq.weight` (`--blkio-weight`) is relative to siblings under rootless podman's `user.slice`
  parent, so it does nothing against desktop apps in `app.slice` when one container is running.
- `io.weight` requires root-enabled iocost (`io.cost.qos`, off by default and unreadable from a
  jail), and on encrypted Btrfs it still cannot isolate desktop responsiveness. In the second live
  `iocost` A/B run on `matt-desktop` by `project:sysadmin/agent` after enabling dm-crypt
  `no-read-workqueue no-write-workqueue` (sysadmin commit `73fec07`):
  - **No inversion:** zero desktop or stall-capture stacks waited in `ioc_rqos_throttle` (the
    dm-crypt prerequisite worked).
  - **No responsiveness benefit on Btrfs:** even at `IOWeight=10` (vs desktop `1000`), jails still
    wrote up to 350 MB/s, and every desktop wait >1s was in Btrfs `wait_log_commit` under
    `fdatasync` (up to 10.7s during `iocost`, up to 7.5s after `iocost` off) — filesystem-wide
    Btrfs log/transaction commits shared by every writer regardless of cgroup.
  - **Honest non-claim:** `yolo-jail` does not claim I/O isolation or desktop responsiveness from
    `io.weight` + `io.cost.qos` on Btrfs hosts; point users instead to fewer fsyncs on the shared
    filesystem (`ephemeral_storage = "tmpfs"`) or a separate filesystem for jail work (see
    [`OQ-RG5`](../design/resource-groups.md#OQ-RG5)).
- `io.prio.class=idle` reaches writeback (including through dm-crypt via `dm_submit_bio_remap`)
  and resists agent undo, but helps only mq-deadline disks on hosts where root delegated `io`
  (unmeasured).
- Asking crun to write an `io.*` file when `io` is not delegated fails container creation.

Accordingly, [`IO-D17`](#IO-D17) ships process I/O priority alone in v1; aggregate host cgroup v2
ceilings are addressed separately by [`../design/resource-groups.md`](../design/resource-groups.md).

### Real-host scheduler matrix

| Disk under the workspace | `"idle"` | `"low"` | cgroup half (if `io` delegated) |
| :--- | :--- | :--- | :--- |
| BFQ | acts on reads and sync writes | acts on reads and sync writes | `io.bfq.weight` acts, among siblings |
| BFQ under LUKS | acts on reads | acts on reads | as above, writes included |
| mq-deadline | acts on reads and sync writes | **no effect** | `io.prio.class` acts, writeback included |
| Kyber or `none` | **no effect** | **no effect** | only `io.weight`, with iocost on |

LUKS changes nothing on mq-deadline, which reads each request's own priority. On encrypted Btrfs,
`io.weight` with `io.cost.qos` does not deliver desktop responsiveness (host I/O-controller measurements: shared
Btrfs `wait_log_commit` under `fdatasync`); do not claim I/O isolation from `io.weight` on Btrfs
hosts, and point users to `ephemeral_storage = "tmpfs"` or a separate filesystem for jail work.

### Recommended host-wide default: RAM-backed scratch on high-RAM workstations

On a high-RAM workstation (at least 64 GiB), especially a Linux host whose storage is btrfs, the
recommended host-wide default is RAM-backed scratch: run `yolo config set ephemeral_storage tmpfs
--user`. A `"volume"` backing puts `/tmp`, `/var/tmp` and `/var/lib/containers` on the host's
filesystem, where a busy jail's writes and fsyncs go through btrfs's shared log and transaction
commits; `"tmpfs"` keeps them in RAM, which cuts that traffic. This is a recommendation, not a
change of default: `"auto"` already selects tmpfs on hosts with 64 GiB or more, and a host that
pins `"volume"` keeps it until the user changes the setting. The cost is RAM, bounded per mount
by `ephemeral_storage_size` (see `yolo config-ref`).

`yolo check` gives this as a non-blocking advisory line, not a warning (it does not change the
exit code), on Linux Podman hosts when `ephemeral_storage` is `"volume"`, the podman graph root or
global storage is on btrfs, and host RAM is at least 64 GiB. It prints nothing for `"tmpfs"`, a
non-btrfs filesystem, lower RAM, or any other backend. Implemented in
[`internal/cli/check/section_tmpfshint.go`](../../internal/cli/check/section_tmpfshint.go).

---

## Configuration surface

`machine.resources` (legacy JSONC and internal canonical key: `resources`) takes an `io` key:

```toml
[machine.resources]
memory = "8g"

[machine.resources.io]
priority = "low"
```

A string is shorthand for priority alone: `io = "low"` under `[machine.resources]` (legacy JSONC:
`"resources": { "io": "low" }`) means `{ priority = "low" }` and never implies any cgroup setting
([`IO-D3`](#IO-D3)).

| `priority` | Linux | macos-user ([below](#macos-user)) |
| :--- | :--- | :--- |
| `"idle"` | class `IDLE` | `IOPOL_THROTTLE` |
| `"low"` | class `BE`, level 7 | `IOPOL_UTILITY` |
| `"normal"` | no call: keeps the launcher process tree's class (`NONE` on a stock host) | no call |

- **Default:** unset means `"normal"` ([`IO-D14`](#IO-D14)).
- **Nesting:** a nested jail that declares nothing or `"normal"` inherits the outer jail's class;
  a nested jail that declares `"low"` or `"idle"` sets its own.
- **Validation** (host and in-jail alike, [`internal/config/validate.go`](../../internal/config/validate.go)):
  - `io` must be a string or an object; anything else is an error.
  - The object admits `priority` only (no `weight` key in v1, [`IO-D17`](#IO-D17)); unknown keys
    are errors.
  - `priority` must be one of `"idle"`, `"low"`, `"normal"` (lowercase).
  - `null` and `{}` mean unset.
- **Scope:** both user and workspace config may declare it (it grants no host access, so workspace
  refusals do not apply). An inner launcher inherits it with the rest of `resources`
  ([`internal/config/inherit.go`](../../internal/config/inherit.go)).

---

## Behavior by layer

### Entrypoint (Linux podman)

Implemented in [`internal/entrypoint/iopriority.go`](../../internal/entrypoint/iopriority.go) and
wired at the top of `Main` in [`internal/entrypoint/boot.go`](../../internal/entrypoint/boot.go).

- **Mechanism ([`IO-D1`](#IO-D1)).** At the top of `Main` — **before** the boot log is attached —
  when the container environment carries a declared priority (`"low"` or `"idle"`), the entrypoint
  pins its goroutine (`runtime.LockOSThread`), calls `ioprio_set(IOPRIO_WHO_PROCESS, 0, …)` on that
  thread, and re-executes itself with the same argv and environment plus a one-shot marker. The
  re-executed image starts with one thread holding the class, strips the marker from its
  environment so no child sees it, and every subsequent thread and child inherits the class
  (`ldconfig`, `node --version` probes, `mise`, `iptables`, `socat`, `yolo-jaild` and its daemons,
  the shell, and all descendants — [`OQ-IO1`](#OQ-IO1)).
- **Why before the boot log.** Attaching `boot.log` rotates the log into the previous-boot slot
  ([`internal/entrypoint/bootlog.go`](../../internal/entrypoint/bootlog.go)); re-executing after
  that would rotate twice and lose the previous boot's log.
- **Attach.** Every attach runs `podman exec <container> /opt/yolo-jail/bin/yolo-entrypoint`
  ([`internal/cli/run/run.go`](../../internal/cli/run/run.go)), reading the value frozen in the
  container's environment from launch (never re-reading config), so attached shells receive the
  same class. A config edit takes effect at the next fresh launch.
- **Read-back and reporting ([`IO-D9`](#IO-D9)).** Immediately after attaching
  `<workspace>/.yolo/logs/boot.log`, the re-executed image reads its own thread's priority back
  with `ioprio_get`: a matching value writes a log-only note naming the value read; a mismatch
  prints one boot-stream warning naming `resources.io.priority`; a failed read-back after a
  successful set logs a note saying so.
- **Failure handling ([`IO-D4`](#IO-D4)).** Never fatal:
  - Failed `ioprio_set` (LSM denial, unsupported syscall): skip re-exec, print one boot warning,
    continue.
  - Failed re-exec: reset the pinned thread to unset, print one boot warning (and note if the
    reset itself failed), continue.
  - Unrecognized env value: print one boot warning and do not apply.
- **Invariants.** Never touch any thread or process other than the entrypoint's own pinned thread;
  never re-execute more than once per invocation; never refuse a launch over I/O priority.

### Launcher and briefings

Implemented in [`internal/cli/run/backendcaps.go`](../../internal/cli/run/backendcaps.go)
(`appliedIOPriority`), [`internal/cli/run/iopriority.go`](../../internal/cli/run/iopriority.go)
(`noteIOPriority`), [`internal/cli/run/assemble.go`](../../internal/cli/run/assemble.go),
[`internal/cli/run/prepare.go`](../../internal/cli/run/prepare.go),
[`internal/cli/run/run.go`](../../internal/cli/run/run.go), and
[`internal/jailcontent/briefing.go`](../../internal/jailcontent/briefing.go).

| Backend | Priority delivery | Disposition | Launch disclosure (when `!= "normal"`) |
| :--- | :--- | :--- | :--- |
| podman on Linux | passed in container env to entrypoint | **Honored** where workspace's parent disk honors the value; **Warned** where it has no effect | one line naming the key, each non-honoring disk and its scheduler; silent otherwise |
| podman nested in a jail | passed | same, graded from inside the outer jail (sysfs and mountinfo readable) | same line |
| podman on macOS | not passed | **Warned** | one line: jail runs in a VM and workspace I/O crosses VirtioFS (no FUSE priority field) |
| Apple Container | not passed | **Warned** | same line |
| macos-user (`seatbelt-self` and `seatbelt-yolo-account`) | set by launcher on itself via `setiopolicy_np` ([below](#macos-user)) | **HonoredBy** `setiopolicy_np` | silent when set holds; one warning naming `resources.io` on set failure or read-back mismatch ([`IO-D13`](#IO-D13)) |
| host notch (`yolo host`) | not applied | **Out of scope** ([`IO-D16`](#IO-D16)): `resources` is `KeyNotApplicable` in `render.HostFields()` ([`configkeys.go`](../../internal/render/configkeys.go)) | none; run `ionice` directly on the host |

- **"No effect"** is the exact `[WARN]` set from `yolo check`'s grading table (`"low"` on
  `mq-deadline`; either value on `kyber` or `none`), computed by the shared function in
  [`internal/ioprio/disk.go`](../../internal/ioprio/disk.go) ([`IO-D5`](#IO-D5)). BFQ under LUKS
  still acts on reads, so it gets no launch warning.
- **Unresolvable or ungraded disks** (ZFS, NFS, tmpfs, overlay, bio-based devices such as zram,
  unreadable sysfs, or unknown scheduler names) print nothing at launch; `yolo check` reports
  `[SKIP]` ([`IO-D11`](#IO-D11)).
- **Attach ([`IO-D10`](#IO-D10)).** On Linux podman, an attach grades the value from the
  container's frozen environment (already read by `inspect`) and repeats the disclosure line if
  applicable. On macOS VM backends, an attach prints the VirtioFS Warned line for the current
  declaration.
- **Briefing ([`IO-D12`](#IO-D12)).** States the applied class only when passed/applied, derived
  from the launch value (on attach: the container's frozen environment on Linux podman, never the
  edited config). It never claims enforcement or disk effect, lists non-honoring schedulers from
  the shared grading table (so `"low"` names `mq-deadline` and `"idle"` does not), and states that
  host-process work (`nix build` via host daemon) keeps the host's priority.

### `yolo check`

Implemented in [`internal/cli/check/section_iopriority.go`](../../internal/cli/check/section_iopriority.go)
and [`internal/ioprio/disk.go`](../../internal/ioprio/disk.go).

- **No row unless declared** (`"low"` or `"idle"`). Unset or `"normal"` prints nothing
  ([`OQ-IO5`](#OQ-IO5)).
- **Parent-disk resolution ([`IO-D5`](#IO-D5)).** Resolves the workspace mount (and, on the host,
  podman's storage root) by **longest mount-point prefix** in `/proc/self/mountinfo` — never by
  `st_dev`, which disagrees on btrfs subvolumes — then follows device-mapper slaves (matching
  `/sys/block/dm-*/dm/name` when `/dev/mapper/*` is absent in-jail) and partitions to each
  physical parent disk's `queue/scheduler`.
- **Grading table:**

  | Parent disk's scheduler | `"idle"` | `"low"` |
  | :--- | :--- | :--- |
  | `bfq` | `[PASS]` | `[PASS]` |
  | `mq-deadline` | `[PASS]` | `[WARN]` |
  | `kyber`, `none` | `[WARN]` | `[WARN]` |

  For BFQ behind dm-crypt, `[PASS]` notes that writes lose the priority there. A `[WARN]` names
  the disk, scheduler, path, declared value, and the root-only host change (switch scheduler and
  persist with a udev rule), and never changes `Check()`'s exit code.
- **Per-reader behavior:**
  - Block-backed mount with readable sysfs (Linux host or podman jail): graded by the table above.
  - `virtiofs` mount or macOS host with a VM backend: `[WARN]` naming VirtioFS.
  - macOS host with `macos-user`: `[PASS]` naming `IOPOL_UTILITY` or `IOPOL_THROTTLE`.
  - Non-block mount (ZFS, NFS, tmpfs, overlay): `[SKIP]` naming the filesystem type.
  - Parent disk without `queue/scheduler` (e.g., zram) or unknown scheduler: `[SKIP]` naming the
    disk and what is missing ([`IO-D11`](#IO-D11)).
  - Unreadable sysfs in a podman jail: `hostFact` `[SKIP]` telling the user to inspect
    `/sys/block/<disk>/queue/scheduler` on the host; at a host, `[SKIP]` naming the unreadable path.

### <a id="macos-user"></a>`macos-user` (`seatbelt-self` and `seatbelt-yolo-account`)

Implemented in [`internal/ioprio/diskpolicy_darwin.go`](../../internal/ioprio/diskpolicy_darwin.go),
[`internal/macosuser/orchestrator.go`](../../internal/macosuser/orchestrator.go),
[`internal/macosuser/runplan.go`](../../internal/macosuser/runplan.go),
[`internal/cli/run/backendcaps.go`](../../internal/cli/run/backendcaps.go),
[`internal/jailcontent/briefing.go`](../../internal/jailcontent/briefing.go), and
[`internal/cli/check/section_iopriority.go`](../../internal/cli/check/section_iopriority.go)
([`IO-D7`](#IO-D7), [`IO-D13`](#IO-D13)).

- **Mechanism.** `setiopolicy_np(IOPOL_TYPE_DISK, IOPOL_SCOPE_PROCESS, <policy>)`: `"low"` maps
  to `IOPOL_UTILITY`, `"idle"` maps to `IOPOL_THROTTLE`. Applied by the launcher on itself once
  the run plan passes its invariants and before stage copies, bootstrap (`yolo internal
  darwin-bootstrap`), provisioning, jail daemons, and the agent start — so all of them inherit it.
  The host's own nix floor build runs beforehand at the launcher's original policy, and agent
  `nix build`s run in the host nix daemon at the host's policy.
- **Inheritance across `sudo` and `sandbox-exec`.** `seatbelt-self` runs `sandbox-exec` directly
  as the invoking user and `seatbelt-yolo-account` runs through `sudo -u <sandbox account>
  /usr/bin/env -i … /usr/bin/sandbox-exec` (`LaunchArgvWithGuard`,
  [`internal/macosuser/macosuser.go`](../../internal/macosuser/macosuser.go)). Hardware regression
  `TestMacosUserIOPolicyAcrossTheLaunchArgv`
  ([`integration/macosuseriopolicy_test.go`](../../integration/macosuseriopolicy_test.go)) measured
  `IOPOL VERDICT: SURVIVES` on GitHub Actions run 37121866798 (2026-10-03).
- **`CGO_ENABLED=0` trampoline.** Because shipped binaries are built with `CGO_ENABLED=0`,
  `diskpolicy_darwin.go` reaches `setiopolicy_np` and `getiopolicy_np` in libSystem via
  `//go:cgo_import_dynamic` and assembly `JMP` stubs (matching `golang.org/x/sys/unix`).
- **Read-back and reporting.** Silent on success. A failed set, a read-back naming another policy,
  or an unwired build prints one warning naming `resources.io` and continues at the default
  policy; a failed read-back after a good set prints one dim line. The briefing names the policy
  as advisory (with no Linux scheduler/writeback clauses) and notes host nix daemon builds are
  outside it; `yolo check` prints `[PASS]`; `unenforcedResourceKeys` omits `io`; dry-run plans
  name the policy.

### Retained cgroup-half contract (not shipped in v1)

[`IO-D17`](#IO-D17) closes step 6 (no cgroup half in v1). If the owner overturns [`IO-D17`](#IO-D17)
or revisits `io.prio.class=idle` after measuring a delegated `mq-deadline` host, existing rulings
([`OQ-IO2`](#OQ-IO2), [`IO-D6`](#IO-D6)) fix its contract:

1. Gate emission strictly on `"io"` in `podman info`'s `host.cgroupControllers` (added to
   `podmanInfo.Host` in [`internal/cli/run/hostloopback.go`](../../internal/cli/run/hostloopback.go))
   — never on `/sys/fs/cgroup/user.slice/user-<uid>.slice/cgroup.controllers`, which can false-positive
   when `user@<uid>.service` lacks `io` and cause crun to fail container creation.
2. Emit `--blkio-weight` (for weight) or `--cgroup-conf io.prio.class=idle` (for class), never the
   nonexistent `--io-weight`; drop the flag on any non-positive answer (absent, nested, macOS).
3. A dropped declared key prints one launch disclosure line naming the key, the `user@.service`
   drop-in (`Delegate=cpu cpuset io memory pids` + `systemctl daemon-reload` + re-login, never
   `podman.service`), and which schedulers honor it; never refuses; omitted from briefing.

---

## Rejected alternatives and known limits

| Alternative / Limit | Status / Handling |
| :--- | :--- |
| Set priority only at `execBash` | **Rejected.** Everything `Main` starts beforehand stays `NONE`. |
| `setpgid(0, 0)` + `IOPRIO_WHO_PGRP` | **Rejected ([`IO-D1`](#IO-D1)).** Touches other processes in a shared group and breaks foreground terminal group handling on attach. |
| Walk `/proc/self/task` setting each thread | **Rejected.** Races thread creation. |
| `runtime.LockOSThread` without re-exec | **Rejected.** Covers one thread only (0 of 16 children from other goroutines inherited it, measured). |
| `nice 19` or `SCHED_IDLE` | **Rejected.** Also throttles/starves CPU; `mq-deadline` ignores nice for I/O; ineffective once an I/O class is set. |
| OCI `process.ioPriority` | **Unavailable.** Podman exposes no CLI flag for it. |
| `--cgroup-conf io.weight=<n>` / `io.bfq.weight=<n>` | **Not shipped in v1 ([`IO-D17`](#IO-D17)).** `io.weight` needs root iocost and, on encrypted Btrfs (host I/O-controller measurements), delivered no desktop responsiveness benefit (shared Btrfs `wait_log_commit` under `fdatasync`); `io.bfq.weight` is sibling-relative under `user.slice`. Do not claim I/O isolation from `io.weight` on Btrfs hosts. |
| `--io-priority` on `yolo-cglimit` | **Rejected ([`IO-D15`](#IO-D15)).** Keeps `yolo-cglimit` scoped to cgroup delegation; `util-linux` (`ionice`) is available via `packages`. |
| `"idle"` starvation under sustained desktop I/O | **Known limit.** BFQ bounds `IDLE` at ~200 ms/request, `mq-deadline` at 10 s; recommend `"low"` for normal builds. |
| Agent raising its own class back | **Accepted ([Non-Goal 3](#non-goals)).** Process priority is advisory; only a cgroup controller is enforceable. |

---

## <a id="decision-ledger"></a>Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-IO1"></a>[**OQ-IO1**](#OQ-IO1) | *Implementation decision.* The priority covers the whole jail: every thread and child of `yolo-entrypoint` holds it (`ldconfig`, `mise`, `iptables`, `socat`, `yolo-jaild` and its daemons, the shell and all descendants), and each attach does the same for its own entrypoint. | 2026-09-27 | [Entrypoint](#entrypoint-linux-podman) | ✅ |
| <a id="OQ-IO2"></a>[**OQ-IO2**](#OQ-IO2) | *Answered by existing rulings ([`OQ-R3`](loopback-tls-reachability.md#oq-r3), [`OQ-DP5`](declaration-parity.md#decision-ledger) (a), `P1`).* A declared cgroup setting the host does not delegate is dropped; the launch proceeds with one disclosure line naming the key and host change, and the briefing omits it. | 2026-09-27 | [Retained cgroup-half contract](#retained-cgroup-half-contract-not-shipped-in-v1) | — |
| <a id="OQ-IO5"></a>[**OQ-IO5**](#OQ-IO5) | *Answered by existing rulings (`reporter.go`, `P1`, [`OQ-DP5`](declaration-parity.md#decision-ledger)).* `yolo check` uses `[WARN]` (no new badge level, exit code unchanged) for a disk that ignores a declared priority, prints nothing for an undeclared key, and uses `hostFact` `[SKIP]` when sysfs is unreadable in-jail. | 2026-09-27 | [`yolo check`](#yolo-check) | ✅ |
| <a id="IO-D1"></a>**IO-D1** | *Implementation decision.* Entrypoint pins its goroutine (`runtime.LockOSThread`), sets the class on that thread (`IOPRIO_WHO_PROCESS`), and re-executes itself once with a stripped marker so every thread and child inherits the class (measured Go 1.26: 16/16 children across 5/5 runs). | 2026-09-27 | [Entrypoint](#entrypoint-linux-podman) | ✅ |
| <a id="IO-D2"></a>**IO-D2** | *Implementation decision.* The launcher decides per backend and passes the value in the container env (entrypoint never reads config for it); the same decision feeds the briefing. Linux podman grades the workspace's parent disks via [`IO-D5`](#IO-D5) and discloses non-honoring disks; macOS VM backends pass nothing and emit a Warned line; attaches repeat the line for the launched value. | 2026-09-27 | [Launcher and briefings](#launcher-and-briefings) | ✅ |
| <a id="IO-D3"></a>**IO-D3** | *Implementation decision.* `io = "<value>"` is shorthand for `{ priority = "<value>" }` alone and never implies a cgroup setting. `"normal"` makes no syscall. | 2026-09-27 | [Configuration surface](#configuration-surface) | ✅ |
| <a id="IO-D4"></a>**IO-D4** | *Implementation decision.* A failed `ioprio_set` skips re-exec; a failed re-exec resets the pinned thread to unset. Both continue booting with one boot-stream warning, never fatal. | 2026-09-27 | [Entrypoint](#entrypoint-linux-podman) | ✅ |
| <a id="IO-D5"></a>**IO-D5** | *Implementation decision.* One resolver (longest mount-point prefix, never `st_dev`, following device-mapper slaves and partitions) and one grading table serve both launch disclosure (workspace) and `yolo check` (workspace + host podman storage root). | 2026-09-27 | [`yolo check`](#yolo-check) | ✅ |
| <a id="IO-D6"></a>**IO-D6** | *Implementation decision.* Any future cgroup half is gated on `"io"` in `podman info`'s `host.cgroupControllers`, never on a slice path, and emits `--blkio-weight` or `--cgroup-conf io.prio.class=idle` (never `--io-weight`). | 2026-09-27 | [Retained cgroup-half contract](#retained-cgroup-half-contract-not-shipped-in-v1) | — |
| <a id="IO-D7"></a>**IO-D7** | *Implementation decision.* On `macos-user`, `"low"` maps to `IOPOL_UTILITY` and `"idle"` to `IOPOL_THROTTLE`, applied by the launcher after Mac hardware proved survival across `sudo` and `sandbox-exec` (GitHub Actions run 37121866798, 2026-10-03; built 2026-10-04 under [`IO-D13`](#IO-D13)). | 2026-09-27 | [`macos-user`](#macos-user) | ✅ |
| <a id="IO-D8"></a>**IO-D8** | *Implementation decision (superseded 2026-10-04 by [`IO-D13`](#IO-D13)).* Excluded `"normal"` `io` from `macos-user`'s unenforced-resources warning; once [`IO-D13`](#IO-D13) shipped, `unenforcedResourceKeys` omits `io` altogether. | 2026-09-27 | [Launcher and briefings](#launcher-and-briefings) | ✅ |
| <a id="IO-D9"></a>**IO-D9** | *Implementation decision.* The re-executed entrypoint reads its own thread's priority back via `ioprio_get`: log-only note on match, boot-stream warning on mismatch, log note on read failure. | 2026-09-27 | [Entrypoint](#entrypoint-linux-podman) | ✅ |
| <a id="IO-D10"></a>**IO-D10** | *Implementation decision.* Linux podman attaches grade the value frozen in the container's env (`inspect`); macOS VM attaches print the VirtioFS Warned line for the current declaration. | 2026-09-27 | [Launcher and briefings](#launcher-and-briefings) | ✅ |
| <a id="IO-D11"></a>**IO-D11** | *Implementation decision.* A parent disk with no `queue/scheduler` file (e.g., zram) or an unknown scheduler name is ungraded: silent at launch, `[SKIP]` in `yolo check`. | 2026-09-27 | [`yolo check`](#yolo-check) | ✅ |
| <a id="IO-D12"></a>**IO-D12** | *Implementation decision.* The briefing receives the jail's actual launch value (on attach: frozen container env on Linux podman, none on VM backends), derives non-honoring schedulers from [`IO-D5`](#IO-D5), and notes host-process work (`nix build`) keeps the host's priority. | 2026-09-27 | [Launcher and briefings](#launcher-and-briefings) | ✅ |
| <a id="IO-D13"></a>**IO-D13** | *Implementation decision under the maintainer's 2026-10-04 delegation; reversible.* `macos-user` launcher calls `setiopolicy_np` via a `CGO_ENABLED=0` libSystem trampoline after plan invariants and before stage copies/bootstrap/daemons/agent, reads back with `getiopolicy_np`, stays silent on success and warns once on failure/mismatch, updates `appliedIOPriority`, briefing, `yolo check` (`[PASS]`), `unenforcedResourceKeys`, and dry-run plan. | 2026-10-04 | [`macos-user`](#macos-user) | ✅ |
| <a id="IO-D14"></a><a id="OQ-IO3"></a>**IO-D14 ([OQ-IO3](#OQ-IO3))** | *Designer decision (2026-12-03, reversible by the owner).* **Keep `resources.io.priority` opt-in; unset means `"normal"`.** Matches the standing posture that nothing is active by default and avoids imposing unasked contention slowdowns on BFQ disks while doing nothing on `mq-deadline`, Kyber, or `none`. | 2026-12-03 | [Configuration surface](#configuration-surface) | ✅ |
| <a id="IO-D15"></a><a id="OQ-IO4"></a>**IO-D15 ([OQ-IO4](#OQ-IO4))** | *Designer decision (2026-12-03, reversible by the owner).* **No `--io-priority` flag on `yolo-cglimit`.** Keeps `yolo-cglimit` scoped to cgroup delegation; users wanting a per-command lever can add `util-linux` (`ionice`) via `packages`. | 2026-12-03 | [Rejected alternatives and known limits](#rejected-alternatives-and-known-limits) | — |
| <a id="IO-D16"></a><a id="OQ-IO6"></a>**IO-D16 ([OQ-IO6](#OQ-IO6))** | *Designer decision (2026-12-03, reversible by the owner).* **Out of scope for `yolo host -- <cmd>`.** The host notch confines nothing (`resources` is `KeyNotApplicable` in `render.HostFields()`), and `P4` restricts `yolo host` to user-scope config; users demoting a host command run `ionice` directly on the host. | 2026-12-03 | [Launcher and briefings](#launcher-and-briefings) | — |
| <a id="IO-D17"></a><a id="OQ-IO7"></a>**IO-D17 ([OQ-IO7](#OQ-IO7))** | *Designer decision (2026-12-03, reversible by the owner).* **Option (c) — neither cgroup half in v1; ship process I/O priority alone.** No `resources.io.weight` key and no container cgroup `io.*` flag ship in v1. Revisit `io.prio.class=idle` first after a measurement on a delegated `mq-deadline` host; aggregate host cgroup v2 ceilings are addressed separately by [`../design/resource-groups.md`](../design/resource-groups.md). Empirical follow-up (host I/O-controller measurements, sysadmin commit `73fec07`): on encrypted Btrfs with dm-crypt `no-read-workqueue no-write-workqueue`, `io.weight` + `io.cost.qos` eliminated `ioc_rqos_throttle` inversion but gave no desktop responsiveness benefit (every desktop wait >1s was in shared Btrfs `wait_log_commit` under `fdatasync`); `yolo-jail` states this honest non-claim and directs Btrfs users to `ephemeral_storage = "tmpfs"` or a separate filesystem for jail work ([`OQ-RG5`](../design/resource-groups.md#OQ-RG5)). | 2026-12-03 | [Configuration surface](#configuration-surface), [Retained cgroup-half contract](#retained-cgroup-half-contract-not-shipped-in-v1) | — |
