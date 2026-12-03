---
title: "Yielding the disk: which kernel lever reaches a jail build's I/O, and on which scheduler"
date: 2026-09-27
status: accepted
stage: BUILT
next: "Dispatch macos-user.yml for TestMacosUserIOPriorityIsApplied, the hardware check of build step 5; graduate into docs/reference/ once confirmed (designer decisions IO-D14–IO-D17 settling OQ-IO3, OQ-IO4, OQ-IO6 and OQ-IO7 remain reversible by the owner)"
tags: [resources, io, cgroups, bfq, storage, latency, podman, performance]
summary: "A jail build can saturate the host disk and stall the desktop. Process I/O priority is free to set and reaches every program the jail runs, but only their reads and synchronous writes, and only on BFQ or mq-deadline disks; buffered writeback answers to the cgroup io controller alone, which a stock rootless host neither delegates nor enables. The design sets a declared resources.io.priority (TOML: machine.resources.io.priority) on every thread of the jail, and on macos-user (seatbelt-self and seatbelt-yolo-account) as the launcher's macOS disk policy, and names, at launch and in yolo check, each place it does nothing. Steps 1 to 5 are built; designer decisions IO-D14–IO-D17 (2026-12-03, reversible by the owner) settle OQ-IO3, OQ-IO4, OQ-IO6 and OQ-IO7 (opt-in default normal, no yolo-cglimit flag, out of scope at yolo host, and no cgroup half in v1)."
vantage:
  status-chip: true
---

# Yielding the disk — which kernel lever reaches a jail build's I/O, and on which scheduler

**Status:** 2026-12-03 (audited against `d6e0b8df6ca2`). Build steps 1 to 5 are built; step 6 (a
cgroup half) is closed as not shipped in v1 under designer decision [IO-D17](#IO-D17) (settling
[OQ-IO7](#OQ-IO7)), and [OQ-IO3](#OQ-IO3), [OQ-IO4](#OQ-IO4) and [OQ-IO6](#OQ-IO6) are settled as
designer decisions [IO-D14](#IO-D14)–[IO-D16](#IO-D16) (all reversible by the owner).
MEASURED: in a jail nested in a rootless podman jail on Linux 7.1.8, every thread but PID 1 read
`be/7` after a launch and after an attach, and both named the Kyber NVMe under LUKS. MEASURED on a
Mac (GitHub Actions run 37121866798, 2026-10-03): a process-scope `IOPOL_THROTTLE` set on the
launcher reached the sandboxed shell through `sudo`, `env -i` and `sandbox-exec`, which is what
step 5 is built on. UNMEASURED: a BFQ disk's latency under load, both macOS VM backends, and step
5's own set on hardware (`TestMacosUserIOPriorityIsApplied`, not yet run). Kernel source read at
v7.1.

> **In short.** Process I/O priority is free to set and reaches every program a jail runs, but only
> their reads and synchronous writes on BFQ or mq-deadline disks; buffered writes answer to a cgroup
> controller a stock rootless host never hands over. So yolo sets a declared priority on every
> thread of the jail and names, at launch and in `yolo check`, each place it does nothing.

**Why it matters.** A Rust build in a jail drove a host SSD to 95–99% utilization and stalled the
desktop, while the CPU weight set on the host did nothing for the disk ([§1](#1-what-happened)).

**The shape.** One key, `resources.io.priority`. `yolo-entrypoint` sets it on one pinned thread and
re-executes itself, so every thread and child descends from one that holds it; the launcher decides
per backend whether to pass it, and it shares one grading of the disk under the workspace with
`yolo check`. On macos-user the launcher sets it on itself as a macOS disk policy instead, and the
session inherits it ([§5.5](#55-macos-user-the-second-step)).

**Cost.** Builds slow down whenever the disk is contended, and every boot or attach that declares a
priority pays one extra exec of the entrypoint. On a Kyber or `none` disk, the usual NVMe default
and the maintainer's own jail storage, nothing here acts without a root-only host change, and the
launch says so.

**Start at [§3](#3-what-each-kernel-lever-reaches)**, the table of which lever reaches which I/O on
which scheduler. The rest follows from it.

**Needs your ruling:** None. Every question is settled ([Decision Ledger](#11-decision-ledger));
[IO-D14](#IO-D14)–[IO-D17](#IO-D17) are designer decisions (settling [OQ-IO3](#OQ-IO3),
[OQ-IO4](#OQ-IO4), [OQ-IO6](#OQ-IO6) and [OQ-IO7](#OQ-IO7) on 2026-12-03) that the owner may
overturn.

**Reads with:** [`backend-parity.md`](backend-parity.md) (the disposition words
[§5.2](#52-the-launcher-one-decision-per-backend-and-the-disk-it-lands-on) uses),
[`declaration-parity.md`](declaration-parity.md) (P1, which decides the failure paths, and P4,
which bounds who may declare it at the host notch).

---

## Words this doc uses

- **Class.** The kernel's I/O priority class: `RT` (real time), `BE` (best effort, levels 0–7, 0
  highest), `IDLE`, or `NONE` (never set). A scheduler resolves `NONE` from the thread's CPU nice
  value: `BE` at level (nice + 20) / 5, so `BE4` at nice 0, and `IDLE` under `SCHED_IDLE`.
- **Priority.** A class and level set with `ioprio_set(2)`. It belongs to one **thread**, not to a
  process ([§3.1](#31-process-priority)).
- **Writeback.** The kernel writing dirty page-cache pages to disk from its own flusher threads,
  after a buffered `write(2)` has already returned.
- **The cgroup half** *(coined here)*. Any setting written into the container's cgroup `io.*`
  files: `io.bfq.weight`, `io.weight` or `io.prio.class`. It is not process priority, and no yolo
  key sets one today.
- **Parent disk** *(coined here)*. The physical disk a path's I/O lands on, found by following a
  mount's source through device-mapper slaves and partitions. Only a parent disk has a scheduler:
  a LUKS or LVM device has no `queue/scheduler` file (measured).
- **Honored, HonoredBy, Warned, Dropped, Refused** are the dispositions of
  [`backend-parity.md` §3](backend-parity.md#3-the-dispositions--the-most-important-section).

## 1. What happened

On 2026-09-27 a Rust build in the `juce-projects` jail ran beside the desktop. The report says the
host SSD `sdb` sat at 95–99% utilization and interactive programs stalled. The report observed four
things:

1. **The CPU weight did not help the disk.** `CPUWeight=20` throttled the CPU under contention,
   and disk I/O stayed unrestricted. That weight was a host systemd property. yolo has no
   CPU-weight key: `resources.cpus` maps to `--cpus`, a CFS quota.
2. **The disks ran different schedulers.** `sdb` ran BFQ, which honors process priority. The NVMe
   drive ran Kyber, which ignores it.
3. **The io controller was not delegated.** The user slice's `cgroup.controllers` held
   `cpu memory pids`, not `io`. That is systemd's stock `Delegate=pids memory cpu` for
   `user@.service`, and the jail this doc was verified in shows the same three.
4. **Wrapping commands by hand did not work for agents.** The build fanned out into `rustc`,
   build scripts and test harnesses, and prefixing commands with `ionice` was unreliable.
   `ionice` is not in the jail image either (measured).

The machine this doc was verified on has no `sdb`. Its jail storage sits on a Kyber NVMe under
LUKS ([§3.3](#33-what-that-means-on-real-hosts)), so the incident was not reproduced there.

## 2. Non-Goals

1. **No bandwidth caps.** Nothing sets `io.max`. When the disk is otherwise idle the jail should
   use all of it; the goal is to yield under contention, not to throttle.
2. **No host reconfiguration.** yolo never runs `sudo`, never writes `/etc/systemd`, and never
   changes a systemd unit's properties. Where a host change would help, yolo names it and a human
   makes it.
3. **No enforcement claim.** Process priority is advisory: any thread can raise its own class
   back to `BE0` without a capability (measured). yolo sets it and never tells anyone the agent
   cannot undo it.
4. **No per-job weight through the cgroup delegate.** With `io` delegated, the delegate
   ([`security-shim.md`](../reference/security-shim.md)) could one day write a per-job weight.
   That widens a protocol fixed at three operations and three controllers, so it is a
   security-shim change, not this doc's.
5. **Host-side watchers** (an indexer or IDE descending into a jail's build directory) are those
   tools' configuration.
6. **No priority for work a host process does for the jail.** That work keeps its own priority:
   - **`nix build`.** Wherever the host nix daemon is mounted, the jail runs with
     `NIX_REMOTE=daemon` ([`assemble.go`](../../internal/cli/run/assemble.go)), so a build's
     builders and store writes run in the daemon's processes on the host, which descend from the
     daemon, not from the entrypoint. Only the client, which evaluates and asks the daemon to
     build, runs in the jail.
   - **The host loophole daemons**, which descend from the host `yolo` that started them.

   Changing their priority is the act [§5.1](#51-the-entrypoint-one-pinned-thread-then-a-re-exec)
   forbids, and the nix daemon belongs to another user (root, on a standard install), so it would
   need `CAP_SYS_NICE` as well ([§3.1](#31-process-priority)). The lever for nix builds is a host
   change a human makes, and it covers every build on the host, not only a jail's: on NixOS,
   `nix.daemonIOSchedClass` and `nix.daemonIOSchedPriority` set the daemon unit's
   `IOSchedulingClass=` and `IOSchedulingPriority=`, which its builds inherit. They default to
   best effort, level 4 (read from the pinned nixpkgs source).

## 3. What each kernel lever reaches

This is the load-bearing section. Four levers exist, and they differ on the two things that
matter: whether they reach **writeback**, which is most of a build's `target/` output, and which
**scheduler** honors them.

| Lever | Who can set it | Reaches writeback | Honored by | Agent can undo it |
| :--- | :--- | :--- | :--- | :--- |
| **Process priority** (`ioprio_set`) | any thread, on itself; `BE` and `IDLE` need no capability | **no** | BFQ (class and level); mq-deadline (class only) | yes |
| `io.bfq.weight` (1–1000, default 100) | the container's cgroup, once `io` is delegated | yes | BFQ | no |
| `io.weight` (1–10000, default 100) | the same | yes | any disk for which root enabled iocost in the root cgroup's `io.cost.qos`; off by default | no |
| `io.prio.class` | the same | yes | mq-deadline; BFQ ignores it | no |

Kyber and `none` honor no process priority at all. The only lever that reaches them is `io.weight`
on a disk where root switched iocost on.

### 3.1 Process priority

- **It is per thread.** `ioprio_set(IOPRIO_WHO_PROCESS, 0, …)` sets the calling thread. A new
  thread or child copies the priority of the thread that created it
  ([`block/ioprio.c`, `blk-ioc.c`](https://github.com/torvalds/linux/tree/master/block)). In a Go
  program that thread is whichever OS thread the goroutine happened to run on. Measured with
  Go 1.26: after an unlocked set, 1 of 10 threads held `BE7`, and 13 of 16 `exec.Command`
  children came up unset. Pinned with `runtime.LockOSThread`, the one thread is deterministic: a
  set followed by an exec arrived with `BE7` in 30 of 30 runs, against 3 of 30 unlocked (measured).
  **"Set it once and children inherit" holds only once every thread holds it**, which
  [§5.1](#51-the-entrypoint-one-pinned-thread-then-a-re-exec) builds from that one pinned thread.
- **It needs no privilege, in either direction.** `BE` and `IDLE` on oneself need no capability,
  and podman's default seccomp profile allows both calls. Measured as uid 65534 with no
  capabilities: `IDLE` and `BE7` succeeded, and so did raising `IDLE` back to `BE0`. Setting
  *another* process needs the same uid or `CAP_SYS_NICE`. An LSM hook can still deny any of it.
- **`RT` is out of reach.** It needs `CAP_SYS_ADMIN` or `CAP_SYS_NICE` in the initial user
  namespace, so a rootless jail's root gets `EPERM` (measured).
- **Schedulers read it differently.**
  - BFQ weighs `BE` levels as (8 − level) × 10, so `BE7` gets a quarter of `BE4`'s share. It
    serves `IDLE` behind every other class, with one guarantee: once the idle class has gone
    200 ms without service (`BFQ_CL_IDLE_TIMEOUT`, `HZ/5`) it gets a turn, and an idle queue is
    expired after one request while other queues wait. So under contention `IDLE` gets about one
    request per 200 ms.
  - mq-deadline, since Linux 5.14, keeps one queue per class and ignores the level. So `BE7` is
    `BE4` there, and only `IDLE` yields. It dispatches a lower class's request once that request
    has waited 10 s, so `IDLE` is a lower class there, not strict idleness.
  - Kyber and `none` ignore priority.
- **It does not reach writeback.** A block request carries the priority of the task that
  *submits* it, and BFQ reads the submitting task's own priority. A buffered write is submitted
  later by a flusher thread, so process priority covers reads and synchronous writes only.
- **Under dm-crypt, BFQ sees it on reads only.** dm-crypt submits reads from the caller's context
  but, by default, writes from its own worker threads (a mapping opened with `no_write_workqueue`
  submits them from the caller). It copies the priority onto each write, so mq-deadline, which
  reads the request, still sees it there, while BFQ, which reads the submitting thread's I/O
  context (`bfq_check_ioprio_change`), does not.
- **An unset thread reads `none/0`.** `ioprio_get` returns the raw value, so a thread with no class
  still reads `none/0` after `nice(19)`, though BFQ serves it as `BE7`.

### 3.2 The cgroup io controller

- **It must be delegated, and it is not by default.** systemd's `user@.service` delegates
  `pids memory cpu`. A controller the user manager lacks is absent from every cgroup below it.
  Measured in the verification jail: `cgroup.controllers` is `cpu memory pids`; `io.pressure` exists, but
  `io.weight`, `io.max`, `io.stat`, `io.bfq.weight` and `io.prio.class` do not.
- **Delegation alone does not make a weight act.** `io.weight` acts only on a disk for which root
  enabled iocost, and that is off by default. BFQ obeys its own `io.bfq.weight`. `io.cost.qos`
  exists only on the root cgroup, so a jail cannot read whether iocost is on.
- **A weight is relative to siblings only.** Rootless podman's default cgroup parent is
  `user.slice` inside the user's systemd manager (libpod's `SystemdDefaultRootlessCgroupParent`).
  The jail's siblings are other containers, not the desktop's `app.slice`, so a weight on the
  container changes nothing against desktop apps while this jail is the only container running.
  The share between the jail and the desktop is set one level up, on units yolo never touches
  ([Non-Goal 2](#2-non-goals)). Unmeasured on a delegated host.
- **`io.prio.class` rewrites every request the cgroup issues** (kernel
  `Documentation/admin-guide/cgroup-v2.rst`): `idle` makes them all `IDLE`, and `restrict-to-be`
  turns an unset or `RT` class into `BE0`. Writeback is attributed to the cgroup that owns the
  inode (ext2, ext4, btrfs, f2fs and xfs implement this), so the policy reaches writeback and the
  agent cannot undo it. mq-deadline honors it and BFQ does not. Unmeasured.
- ⚠ **dm-crypt keeps the cgroup association on writes.** It allocates each write clone in its
  own worker, and allocation associates a bio with the allocating thread's cgroup, so a LUKS
  disk's writes look as if they escape every weight. They do not: every dm-crypt submission goes
  through `dm_submit_bio_remap`, which copies the original bio's association back first
  ([`drivers/md/dm.c`](https://github.com/torvalds/linux/blob/master/drivers/md/dm.c)). So all three
  cgroup files reach LUKS writes, writeback included. Read at v7.1; unmeasured.
- **The podman spellings.** `--blkio-weight` takes 10–1000; crun writes `io.bfq.weight`, or
  `io.weight` rescaled to 1–10000 when `io.bfq.weight` is absent. `--cgroup-conf KEY=VALUE` writes
  one file as given. **There is no `--io-weight` flag.**
- **An undelegated flag is fatal.** Asked to write an io file the cgroup lacks, crun fails
  container creation with ``controller `io` is not available under <path>`` (crun source; not run
  on a rootless host). So a cgroup-half flag may be emitted only on proof that `io` is there.

### 3.3 What that means on real hosts

| Disk under the workspace | `"idle"` | `"low"` | cgroup half, `io` delegated |
| :--- | :--- | :--- | :--- |
| BFQ | acts on reads and sync writes | acts on reads and sync writes | `io.bfq.weight` acts, among siblings |
| BFQ under LUKS | acts on reads | acts on reads | as above, writes included ([§3.2](#32-the-cgroup-io-controller)) |
| mq-deadline | acts on reads and sync writes | **no effect** | `io.prio.class` acts, writeback included |
| Kyber or `none` | **no effect** | **no effect** | only `io.weight`, with iocost on |

LUKS changes nothing on mq-deadline, which reads each request's own priority.

On the machine this doc was verified on, `/workspace`, the jail's home and `/nix/store` all sit
on one btrfs filesystem on `dm-0`, a LUKS2 device over a partition of an NVMe disk running Kyber.
Neither half of this design acts there. The incident's machine, a BFQ SSD, is the case it helps
most.

## 4. The configuration surface

`machine.resources` (legacy JSONC and internal canonical key: `resources`) gains an `io` key:

```toml
[machine.resources]
memory = "8g"

[machine.resources.io]
priority = "low"
```

A string is shorthand for the priority alone: `io = "low"` under `[machine.resources]` (legacy
JSONC: `"resources": { "io": "low" }`) means `{ priority = "low" }` and nothing else. It never
implies a cgroup setting the user did not write.

| `priority` | Linux | macos-user ([§5.5](#55-macos-user-the-second-step)) |
| :--- | :--- | :--- |
| `"idle"` | class `IDLE` | `IOPOL_THROTTLE` |
| `"low"` | class `BE`, level 7 | `IOPOL_UTILITY` |
| `"normal"` | no call: the jail keeps whatever class its launcher's process tree holds, `NONE` on a stock host | no call |

- **Default:** unset means `"normal"` ([IO-D14](#IO-D14), settling [OQ-IO3](#OQ-IO3)).
- **Nesting.** A nested jail that declares nothing, or `"normal"`, inherits the outer jail's
  class: the nested podman, its runtime and the inner entrypoint all descend from outer-jail
  threads that hold it, and nothing in that chain resets it. A nested jail that declares a value
  sets its own.
- **Validation** (host and in-jail alike, like every `resources` key):
  - `io` is a string or an object. Anything else is an error.
  - The object admits `priority` only; an unknown key is an error, as `resources` reports one
    today. No `weight` key ships in v1 ([IO-D17](#IO-D17)).
  - `priority` is exactly one of the three lowercase strings. `""`, `"Low"`, a number or any
    other string is an error naming the three.
  - `null`, and an empty object, mean unset, as `null` already does for every `resources` key.
- **Scope:** both user and workspace config may declare it. It grants nothing, so the workspace
  refusals do not apply. An inner launcher inherits it with the rest of `resources`
  ([`inherit.go`](../../internal/config/inherit.go)).
- **State that exists:** no config written before the key existed carries it, because it was an
  unknown-key error until then, so nothing migrates.

## 5. Behavior, layer by layer

### 5.1 The entrypoint: one pinned thread, then a re-exec

- **Mechanism** ([IO-D1](#11-decision-ledger)). The entrypoint pins its goroutine to its OS
  thread, sets the class on that thread alone, and re-executes itself with the same argv and
  environment plus a marker. The new image starts with one thread, the one holding the class, and
  the kernel copies a set class into every thread and child a holder creates (`blk-ioc.c`), so
  every thread and child of the re-executed image holds it by construction.
- **Coverage.** Everything `Main` starts inherits the class: `ldconfig` (the first child, in
  `generateLdCache`), the `node --version` probes of launcher generation when a pack declares a
  Node floor, `mise uninstall` of retired tools, `iptables`, the `socat` port forwarders, the
  `yolo-jaild` supervisor and its daemons, the shell, and all their descendants
  ([OQ-IO1](#11-decision-ledger)). Work a host process does for the jail is not covered: a
  `nix build` through the host daemon, and the host loophole daemons, keep the host's priority
  ([Non-Goal 6](#2-non-goals)).
- **Trigger.** Once per entrypoint run, at the top of `Main`, before the boot log is attached
  ([`boot.go`](../../internal/entrypoint/boot.go)). Nothing before that point starts a process.
  Every attach runs the entrypoint again (`podman exec <container>
  /opt/yolo-jail/bin/yolo-entrypoint`, [`run.go`](../../internal/cli/run/run.go)), so an attach
  covers its own shell the same way.
  - ⚠ **Before the boot log, never after.** Attaching the log rotates `boot.log` into the
    previous-boot slot ([`bootlog.go`](../../internal/entrypoint/bootlog.go)), so a re-exec after
    it would rotate twice and lose the previous boot's log.
- **Value.** The launcher's decision reaches the entrypoint through the container environment
  ([§5.2](#52-the-launcher-one-decision-per-backend-and-the-disk-it-lands-on)); the entrypoint
  never reads the config for it. So an attach applies the value the jail was launched with, the
  way an attach reuses the running jail's other state instead of re-staging it. A config edit takes
  effect at the next fresh launch.
- **Report.** The outcome is reported right after the boot log is attached, so it lands in
  `<workspace>/.yolo/logs/boot.log`: a success as a log-only note, a failure as one warning on the
  boot stream naming `resources.io.priority`. The re-executed image reads its own thread's priority
  back, so the note names the value it read, and a value other than the declared one is the
  warning ([IO-D9](#11-decision-ledger)).
- **Forbidden.**
  - Never change the priority of any thread or process but the entrypoint's own pinned thread.
  - Never re-execute more than once per run. The re-executed image finds the marker, removes it
    from its environment so no child sees it, and does not re-execute.
- **Failure.** Never fatal.
  - The set fails (an LSM denial, or the kernel reports the call unknown): no re-exec. Only one
    thread was touched and it holds nothing, so nothing needs resetting, and the boot warns.
  - The re-exec fails: the pinned thread is reset to unset, the boot continues in the first image
    with every thread unset, and the warning says so. If the reset fails too, the warning says
    that as well, because that thread's later children would inherit the class.
  - An unrecognized value (only a launcher/entrypoint skew could produce one) is warned about
    and not applied.
  - The briefing was written from the launcher's decision, so on these paths it overstates. I
    accept that: none of them has been observed, and the boot line tells the human.

### 5.2 The launcher: one decision per backend, and the disk it lands on

The launcher decides once per launch whether to pass the priority, from the backend and the host
OS. Where it passes one, it also grades the parent disks of the workspace with the resolver
`yolo check` uses ([IO-D5](#11-decision-ledger)). A declared priority the disk ignores is a
declaration doing nothing, and
[P1](declaration-parity.md#1-the-principle-and-what-it-does-not-say) says *"the one state that is
never legal is accepting a declaration and doing nothing"*.
[OQ-DP5](declaration-parity.md#decision-ledger) (a) gives the shape: one disclosure line that can never
refuse a launch. The argv and the briefing read the backend decision, as they read
`appliedResourceLimits` ([`backend-parity.md` §6](backend-parity.md#6-the-second-shared-fix-compose-the-briefing-from-what-was-applied)).

| Backend | Priority | Disposition | What the launch says |
| :--- | :--- | :--- | :--- |
| podman on a Linux host | passed to the entrypoint | **Honored** where the workspace's disk honors the value ([§3.3](#33-what-that-means-on-real-hosts)); **Warned** where it has no effect | one line when the value has no effect on a parent disk of the workspace, naming the key, each such disk and its scheduler; nothing otherwise |
| podman nested in a jail | passed | the same, graded from inside the outer jail, whose `/sys/block` and mount table are readable (measured) | the same line |
| podman on a macOS host | not passed | **Warned** | one line: the jail runs in a VM, and its workspace reaches the Mac over VirtioFS, which carries no I/O priority |
| Apple Container | not passed | **Warned** | the same line |
| macos-user (`seatbelt-self` and `seatbelt-yolo-account`) | set by the launcher on itself as its macOS disk policy, before the bootstrap ([§5.5](#55-macos-user-the-second-step)) | **HonoredBy** `setiopolicy_np` | nothing when the set holds; one warning naming `resources.io` when it fails or reads back otherwise, and the launch goes on ([IO-D13](#11-decision-ledger)) |
| the host notch (`yolo host`) | not applied | **Out of scope** ([IO-D16](#IO-D16), settling [OQ-IO6](#OQ-IO6)): `resources` is `KeyNotApplicable` in `render.HostFields()` ([`configkeys.go`](../../internal/render/configkeys.go)) | nothing; users demoting a host command run `ionice` on the host |

Every line in the table names the priority only when a priority other than `"normal"` is declared.
`"normal"`, `null` and `{}` declare nothing to deliver, and an unset key is not a declaration.

- **"No effect" means [§5.4](#54-yolo-check-the-disk-under-the-workspace)'s `[WARN]` cells**:
  `"low"` on mq-deadline, and either value on Kyber or `none`. One grading function serves the
  launch and the check, so the two cannot disagree. A value that acts on reads only, as on BFQ
  under LUKS, has an effect and gets no launch line.
- **An unresolvable disk prints nothing at launch.** A workspace on ZFS, NFS, tmpfs or an overlay
  has no scheduler to read, neither has a bio-based disk such as zram, and an unreadable sysfs
  proves nothing. yolo cannot tell whether the
  value acts there, and `yolo check` says which case it is.
- **An attach repeats the line**, graded against the value the jail was launched with, since that
  is the value its shell receives. A notice only the fresh launch prints is one a user of a
  long-lived jail may never see, which is why `warnIfNoPacks` runs on the attach path too
  ([`run.go`](../../internal/cli/run/run.go)). On podman on Linux the attach reads that value
  from the container's frozen environment, which `inspect` already returns for the attach's
  contract gate. On the two VM backends no value is ever passed, so the attach prints the Warned
  line for the current declaration, which is true of whatever the jail was launched with
  ([IO-D10](#11-decision-ledger)).
- **Warned is final for the workspace on the macOS VM backends.** Workspace I/O crosses VirtioFS,
  and the FUSE protocol it speaks has no priority field
  ([`include/uapi/linux/fuse.h`](https://github.com/torvalds/linux/blob/master/include/uapi/linux/fuse.h)),
  so no priority set inside the VM reaches the Mac's disk for build output. The VM's own disk is
  virtio-blk, whose request header does carry the priority Linux fills (`virtio_blk.c`), and Apple
  does not document honoring it. That covers the VM's root and scratch space, never the workspace.

The **briefing** states the class wherever it was passed, beside the other applied limits:
[`backend-parity.md` §6](backend-parity.md#6-the-second-shared-fix-compose-the-briefing-from-what-was-applied)'s
ruling is *report what is emitted*, and
[DP-D16](declaration-parity.md#7-ruled-divergent-and-the-ones-i-would-re-open) is one instance of
it. Where it was not passed, the briefing says nothing about it.

- **An attach states the launched value.** An attach re-renders the briefing, and the class it
  states is the one in the jail's frozen environment, never the current config's. On podman on
  Linux that is the value the attach's line grades ([IO-D10](#11-decision-ledger)); the VM
  backends never pass one, so their briefing states none. A config edit reaches the jail's
  processes only at its next fresh launch
  ([§5.1](#51-the-entrypoint-one-pinned-thread-then-a-re-exec)), so reading the config would name
  a class no process holds, or leave out one they all hold ([IO-D12](#11-decision-ledger)).
- **It claims neither enforcement nor effect.** It never calls the class kernel-enforced or
  effective, because the agent can raise it ([§3.1](#31-process-priority)) and the disk may ignore
  it.
- **It names what ignores the value from the one grading.** The schedulers it names come from the
  grading the launch line and `yolo check` use, so `"low"` names mq-deadline and `"idle"` does not.
- **It is scoped to the jail.** It says that work a host process does for the jail, a `nix build`
  through the host daemon, keeps the host's priority ([Non-Goal 6](#2-non-goals)).

The rest of the wording is the implementer's.

### 5.3 The cgroup half (not shipped in v1)

[IO-D17](#IO-D17) (settling [OQ-IO7](#OQ-IO7), reversible by the owner) ships **neither** cgroup
half in v1; aggregate host cgroup v2 ceilings are covered separately by
[`resource-groups.md`](resource-groups.md). The contract below is retained for the record if the
owner overturns [IO-D17](#IO-D17) or revisits option (b) (`io.prio.class=idle`) after measuring a
delegated mq-deadline host; existing rulings already decide how it would behave
([OQ-IO2](#11-decision-ledger), [IO-D6](#11-decision-ledger)):

1. **Probe.** Read `host.cgroupControllers` from the `podman info` the launch already runs
   ([`hostloopback.go`](../../internal/cli/run/hostloopback.go), whose `podmanInfo` does not
   model the field yet). That is podman's own answer for the process that will create the
   container.
   - ⚠ **Not `/sys/fs/cgroup/user.slice/user-<uid>.slice/cgroup.controllers`.** That node lists
     what the *system* manager enabled for the user slice. It can include `io` while
     `user@<uid>.service` does not, and that false positive fails the launch
     ([§3.2](#32-the-cgroup-io-controller)).
   - The launch asks podman only for podman on Linux, not nested. So a nested launch and podman
     on macOS have no answer and never emit the flag.
2. **Emit only on a positive answer**: `io` present in that list. Any other answer (absent, no
   answer, podman not asked) drops the flag.
3. **A dropped flag degrades and says so**, when it carries a key the user declared. One launch
   line names the key, says it was not applied, and gives the host change. The launch never
   refuses, and the briefing omits the setting. Option (b) of [OQ-IO7](#OQ-IO7) adds no key: the
   process half already honors the declared priority, so a host without `io` loses only the
   writeback arm, which `yolo check` reports rather than every launch.
4. **The host change the line names** is the `user@.service` drop-in, never a
   `podman.service` override. That unit is podman's REST API service, which a `podman run` from a
   shell never goes through, and no user unit can be handed a controller its user manager lacks.

   ```console
   $ sudo mkdir -p /etc/systemd/system/user@.service.d
   $ printf '[Service]\nDelegate=cpu cpuset io memory pids\n' | sudo tee /etc/systemd/system/user@.service.d/delegate.conf
   $ sudo systemctl daemon-reload
   ```

   Then the user logs out and back in. The line also says what delegation does not change:
   which disks honor the setting ([§3.3](#33-what-that-means-on-real-hosts)).

**Where it would land**, should one ship ([§9](#9-what-i-would-build-in-order) step 6):

| Where | What changes |
| :--- | :--- |
| [`internal/cli/run/hostloopback.go`](../../internal/cli/run/hostloopback.go) | `podmanInfo.Host` gains `CgroupControllers []string` (`json:"cgroupControllers"`), the gate [IO-D6](#11-decision-ledger) names |
| [`internal/cli/run/backendcaps.go`](../../internal/cli/run/backendcaps.go) | the flag decision beside `appliedIOPriority`, so the argv and the briefing read one answer |
| `internal/ioprio.Parse` | admits `weight` only if option (a) ships; today it is an unknown key, and `TestParseRefusesEverythingElse` pins that |
| [`cmd/yolo-cglimit`](../../cmd/yolo-cglimit) | untouched in v1 ([IO-D15](#IO-D15), settling [OQ-IO4](#OQ-IO4)) |

- ⚠ crun fails container creation on an io file the cgroup lacks, which is why the flag is emitted
  only on the positive answer above.
- ⚠ An attach briefs what the jail was launched with, never the current config
  ([IO-D12](#11-decision-ledger)). `refreshJailBriefings` takes the priority from its caller for
  that reason, and a cgroup half's briefing line needs the same treatment: on an attach, what the
  container was created with, from its `inspect`.
- Reuse: `noteIOPriority` (`internal/cli/run/iopriority.go`) is where a dropped flag's one launch
  line goes, and `sectionIOPriority` is where the delegation row goes, as a `hostFact` `[SKIP]` in
  a jail.

### 5.4 `yolo check`: the disk under the workspace

- **A row only when a priority is declared** other than `"normal"`. An undeclared key prints
  nothing ([OQ-DP5](declaration-parity.md#decision-ledger)).
- **Resolve the parent disks** of the workspace's mount and, at the host, of podman's storage
  root: follow the mount's source through device-mapper slaves and partitions, then read each
  disk's active scheduler. One row per parent disk, so an LVM volume spanning two disks gets two.
  - ⚠ **Find the mount by the longest mount-point prefix of the path, then follow its source
    name. Never match a device number.** On btrfs the mount table and `stat` disagree: here
    `/proc/self/mountinfo` gives `0:28` for `/workspace`, `/home/agent` and `/nix/store`, while
    `st_dev` is `0:61` for the first two and `0:62` for `/nix/store` (measured), because each
    subvolume gets an anonymous device of its own. And `/dev/mapper/root` does not exist inside a
    jail, while `/sys/block/dm-0/dm/name` reads `root`.
- **Grade:**

  | Parent disk's scheduler | `"idle"` | `"low"` |
  | :--- | :--- | :--- |
  | `bfq` | `[PASS]` | `[PASS]` |
  | `mq-deadline` | `[PASS]` | `[WARN]` |
  | `kyber`, `none` | `[WARN]` | `[WARN]` |

  When the path crosses dm-crypt onto a BFQ disk, the `[PASS]` row adds that writes lose the
  priority there ([§3.1](#31-process-priority)).
- **A `[WARN]` names** the disk, its scheduler, the path it backs and the declared value, and
  gives the root-only host change (switch that disk's scheduler, persisted with a udev rule). It
  never changes the exit code: `Check()` returns 1 on failures alone
  ([`reporter.go`](../../internal/cli/check/reporter.go)).
- **Where it runs.** The row depends on what the reader finds under the path:

  | What the reader finds | Row |
  | :--- | :--- |
  | a block-backed mount with readable sysfs: a Linux host, or a podman jail (measured readable) | graded by the table above |
  | a `virtiofs` mount (an Apple Container or podman-machine jail), or a macOS host with a VM backend | `[WARN]`: the priority is Warned there, because workspace I/O reaches the Mac over VirtioFS, which carries none ([§5.2](#52-the-launcher-one-decision-per-backend-and-the-disk-it-lands-on)) |
  | a macOS host with macos-user | `[PASS]` naming the policy the launch sets, `IOPOL_UTILITY` or `IOPOL_THROTTLE` ([§5.5](#55-macos-user-the-second-step)): macOS has no per-disk scheduler to grade |
  | a mount with no block device behind it (a ZFS dataset, NFS, tmpfs, an overlay) | `[SKIP]` naming the filesystem type: there is no scheduler to grade |
  | a parent disk with no `queue/scheduler` file (a bio-based device such as zram), or a scheduler name outside the grading table | `[SKIP]` naming the disk and the missing file or the scheduler; the launch prints nothing for it ([IO-D11](#11-decision-ledger)) |
  | a block-backed mount whose sysfs entries cannot be read, in a podman jail | `hostFact`'s `[SKIP]`, saying to run `cat /sys/block/<disk>/queue/scheduler` on the host |
  | the same at a host | `[SKIP]` naming the path that could not be read |

  `hostFact` appends *"a host fact, not visible from inside a jail"*, which is true of one reader
  only: a podman jail reading a Linux host's disk. Delegation of a cgroup half, should one ship,
  is always a host-fact `[SKIP]` in-jail.

Example output:

```text
[WARN] resources.io.priority "low" does nothing on nvme0n1 (scheduler kyber), the disk under /workspace
       kyber and none ignore I/O priority; bfq honors "low" and "idle", mq-deadline only "idle".
       Host change (root): switch nvme0n1's scheduler to bfq, and persist it with a udev rule.
```

### 5.5 macos-user, the second step

Built 2026-10-04 ([IO-D7](#11-decision-ledger), [IO-D13](#11-decision-ledger)).

- **Mechanism.** `setiopolicy_np(IOPOL_TYPE_DISK, IOPOL_SCOPE_PROCESS, <policy>)`: `"low"` becomes
  `IOPOL_UTILITY` and `"idle"` becomes `IOPOL_THROTTLE` ([`getiopolicy_np(3)`](https://keith.github.io/xcode-man-pages/getiopolicy_np.3.html):
  UTILITY I/O is *"throttled to prevent a significant impact on the latency of IMPORTANT and
  STANDARD I/Os"*; THROTTLE is *"for long-running I/O intensive background work"*). The
  macos-user launcher applies it to itself. That backend runs no `yolo-entrypoint` binary: its
  boot is `yolo internal darwin-bootstrap`, which runs the entrypoint package's generators and not
  `Main` ([`darwin.go`](../../internal/entrypoint/darwin.go)).
- **Why the launcher.** The man page says *"the I/O policy of a newly created process is inherited
  from its parent process"*, and the agent is launched under `sandbox-exec -f <profile> -- …`
  directly as the invoking user (`seatbelt-self`) or through `sudo -u <sandbox account>
  /usr/bin/env -i … /usr/bin/sandbox-exec -f <profile> -- <agent>` (`seatbelt-yolo-account`;
  `LaunchArgvWithGuard`, [`macosuser.go`](../../internal/macosuser/macosuser.go)). Whether the
  policy survives a setuid `sudo` and `sandbox-exec` was measured on a Mac:
  `TestMacosUserIOPolicyAcrossTheLaunchArgv`
  ([`macosuseriopolicy_test.go`](../../integration/macosuseriopolicy_test.go)) set
  `IOPOL_THROTTLE` on a wrapper around `yolo` and read it back inside the sandbox, and the
  scheduled run of 2026-10-03 (GitHub Actions run 37121866798) logged `IOPOL VERDICT: SURVIVES`.
  That test stays as the inheritance regression.
- **When.** Once per launch, after the run plan passes its invariants and before anything that does
  the session's I/O starts: the stage copies, the bootstrap, the provisioning stage, the jail
  daemons and the agent all descend from the launcher, so all of them inherit it. The host's own
  nix build of the floor runs before it, at the launcher's original policy, and a `nix build` the
  agent runs goes through the host nix daemon and keeps the host's policy
  ([Non-Goal 6](#2-non-goals)).
- **How it is reached.** Every shipped binary is built with `CGO_ENABLED=0`, so the two libSystem
  functions are reached the way `golang.org/x/sys/unix` reaches every libSystem call on darwin: a
  `//go:cgo_import_dynamic` for each symbol, one assembly `JMP` stub per function, and the runtime's
  libc call path ([`diskpolicy_darwin.go`](../../internal/ioprio/diskpolicy_darwin.go)).
- **Failure.** Never fatal. A failed set, or a read-back that names another policy, prints one
  warning naming `resources.io` and the launch goes on at the default policy; a read-back that
  itself fails is one dim line, since the set before it succeeded ([IO-D13](#11-decision-ledger),
  the launcher's form of [IO-D4](#11-decision-ledger) and [IO-D9](#11-decision-ledger)).
- **What it says.** Nothing at launch when the set holds. The briefing names the policy, calls it
  advisory and says the host nix daemon's builds are outside it, with none of the Linux sentence's
  scheduler and writeback clauses, which describe a mechanism this backend does not use. `yolo
  check` prints a `[PASS]` naming the policy ([§5.4](#54-yolo-check-the-disk-under-the-workspace)).
  The "resources are NOT enforced on macos-user" line no longer names `io` at all.
- **Where it landed.** [`internal/ioprio`](../../internal/ioprio) (`Priority.DarwinPolicy`, the
  darwin calls and a refusing stub off darwin);
  [`orchestrator.go`](../../internal/macosuser/orchestrator.go) (the set and read-back through the
  `SetDiskIOPolicy` and `DiskIOPolicy` seams, `unenforcedResourceKeys`, the dry-run plan);
  [`backendcaps.go`](../../internal/cli/run/backendcaps.go) (`appliedIOPriority`);
  [`briefing.go`](../../internal/jailcontent/briefing.go) (the briefing line); and
  [`section_iopriority.go`](../../internal/cli/check/section_iopriority.go) (the `[PASS]` row).
- [DP-D1](declaration-parity.md#7-ruled-divergent-and-the-ones-i-would-re-open) does not rule this
  out. It rejected `RLIMIT_AS` and `RLIMIT_NPROC` as stand-ins for `memory` and `pids_limit`, not a
  disk policy.

## 6. Alternatives considered

| Alternative | Verdict |
| :--- | :--- |
| Set the priority at `execBash`, or for the shell alone | **Rejected.** Everything `Main` started before it keeps class `NONE`. (Not for raciness: pinned with `LockOSThread`, a set-then-exec is deterministic, 30 of 30 runs against 3 of 30 unlocked, measured.) |
| A process-group call: `setpgid(0, 0)`, then `IOPRIO_WHO_PGRP` | **Rejected for [IO-D1](#11-decision-ledger)'s re-exec.** It reaches every thread alive at the call (all 10 threads and 16 of 16 children, measured), but it reaches every other process in the group too. So the entrypoint must lead a group of its own, must never leave its terminal's foreground group (an interactive bash in a background group stops itself with `SIGTTIN`), and where it cannot lead one, as an attach's `podman exec` process might, it could only apply nothing and warn. The re-exec needs none of that. |
| Walk `/proc/self/task`, setting each thread | **Rejected.** It races thread creation. |
| `runtime.LockOSThread` and a set, with no re-exec | **Rejected.** It covers one thread: 0 of 16 children started from other goroutines inherited it (measured). |
| CPU `nice 19` in the entrypoint (BFQ derives `BE7` from nice for an unset class) | **Rejected.** It also lowers CPU priority, which `cpus` and the host already govern. mq-deadline treats an unset class as `BE` whatever the nice value, and once a class is set, nice no longer moves I/O at all. |
| `SCHED_IDLE` (BFQ derives `IDLE`) | **Rejected** for the same reasons, and it starves the CPU side outright. |
| OCI `process.ioPriority`, set by the runtime before the container's first process | **Unavailable.** It would cover every thread by construction, but podman exposes no flag for it. |
| `--cgroup-conf io.weight=<n>` | **Rejected.** It acts only where root enabled iocost, which is off by default. |
| `--cgroup-conf io.bfq.weight=<n>` | **Subsumed.** `--blkio-weight` writes it, and falls back to `io.weight`. |
| `io.bfq.weight` or `io.prio.class` as v1's cgroup half | **Not shipped in v1** ([IO-D17](#IO-D17), settling [OQ-IO7](#OQ-IO7)): `io.bfq.weight` does nothing against desktop apps in the one-jail case, and `io.prio.class=idle` helps only mq-deadline disks on hosts that delegated `io`. Revisit `io.prio.class=idle` first after a delegated mq-deadline measurement. |
| Reach `io` through the existing cgroup delegate (`yolo-cglimit`, `internal/cgd`) | **Impossible without host delegation.** The delegate writes inside the container's own cgroup and enables only what the parent offers, and it enables `cpu`, `memory` and `pids` alone ([`ops.go`](../../internal/cgd/ops.go)). |
| A per-command flag on `yolo-cglimit` | **Rejected** ([IO-D15](#IO-D15), settling [OQ-IO4](#OQ-IO4)): `yolo-cglimit` stays the cgroup-delegate client, and `util-linux`'s `ionice` is available via `packages`. |

## 7. Risks

| Risk | Mitigation |
| :--- | :--- |
| `"idle"` makes a build crawl under sustained desktop I/O: under contention BFQ gives the idle class about one request per 200 ms | Document `"low"` as the recommendation. Both schedulers bound `IDLE`'s starvation, BFQ at about 200 ms and mq-deadline by aging a request after 10 s. |
| The agent raises its own priority back | Not mitigated. It is advisory ([Non-Goal 3](#2-non-goals)); only a cgroup half is enforceable. |
| Users expect it to help on NVMe | The launch and `yolo check` say by name when the disk ignores it. |
| The briefing states a class the entrypoint failed to apply | The boot stream names the failure ([§5.1](#51-the-entrypoint-one-pinned-thread-then-a-re-exec)). |
| The re-exec costs one more start of the entrypoint on every boot and attach | Paid only when a priority other than `"normal"` is declared. |
| A cgroup-half flag emitted on a host without `io` fails the launch | Emit only on podman's own positive answer ([§5.3](#53-the-cgroup-half-not-shipped-in-v1)). |

## 8. Completeness

- **Degenerate inputs.** [§4](#4-the-configuration-surface) says what each shape means. An empty
  object and `null` are unset.
- **Failure paths.**
  - The entrypoint's set fails: no re-exec, warn, boot. The re-exec fails: reset the one thread,
    warn, boot ([§5.1](#51-the-entrypoint-one-pinned-thread-then-a-re-exec)).
  - A backend cannot act: not passed, Warned
    ([§5.2](#52-the-launcher-one-decision-per-backend-and-the-disk-it-lands-on)).
  - The disk ignores the value: passed, and the launch discloses it (the same section).
  - The disk cannot be resolved: nothing at launch, and `[SKIP]` in the check
    ([§5.4](#54-yolo-check-the-disk-under-the-workspace)).
- **Concurrency.** Each entrypoint run touches only its own pinned thread before re-executing. A
  concurrent attach runs its own entrypoint, so two runs never touch each other's processes.
- **Defaults.** `"normal"`: no call is made, and the launcher's class stands. Levels are the
  kernel's own numbers and have no unit.
- **Trigger.** The top of `Main`, before the boot log is attached, on every fresh launch and every
  attach. The launch's disk grading runs once per launch invocation, fresh or attach.
- **State that exists.** A running jail keeps its class until it is relaunched. An attach into
  a jail launched before this ships applies nothing, because its environment and its entrypoint
  predate it.
- **One writer per piece of state.**
  - The launcher decides.
  - The entrypoint is the only yolo writer of the jail's thread priorities.
  - The macos-user launcher is the only writer on that backend, and it writes only its own
    process's policy, which its children inherit.
  - The agent can rewrite its own threads, and that is allowed.
- **Forbidden.**
  - Never refuse a launch over the priority or its absence.
  - Never run `sudo` or change host systemd.
  - Never touch a thread or process other than the entrypoint's own pinned thread.
  - Never re-execute more than once per run, and never after the boot log is attached.
  - Never emit a cgroup io flag without podman's positive answer.
- **Done looks like:**
  1. In a podman jail with `"low"`, every thread of every process except `podman-init` (PID 1),
     daemons and an attached shell included, reads `be/7`. The launcher starts nothing in the
     container except through the entrypoint (its one `podman exec` is the attach). Check it per
     thread under `/proc/<pid>/task` with `ioprio_get`, not `ionice -p`: that reads one thread,
     and it is not in the image.
  2. Unset or `"normal"`, under a launcher with no class set: every thread reads `none/0`, as today.
  3. On a Kyber disk with `"low"`, the fresh launch and every attach print the disclosure line, and
     `yolo check` prints the `[WARN]`. On a BFQ disk neither says anything about it.
  4. On Apple Container and podman under macOS, the launch and every attach print the Warned line
     naming VirtioFS, and the briefing does not mention the class.
  5. On a BFQ disk, under an `fio` random-read load from a jail at `"idle"`, a desktop process's
     read latency stays near its unloaded value. Nothing like it is expected on Kyber or `none`.
  6. On macos-user with `"idle"`, `getiopolicy_np` at process scope reads `IOPOL_THROTTLE` (3)
     inside the sandbox, and `IOPOL_UTILITY` (4) with `"low"`; with `{}` it reads what the
     launcher's own process reads (`TestMacosUserIOPriorityIsApplied`).

## 9. What I would build, in order

1. **The key**: validation, `knownResourcesKeys`, `config-ref`, the inheritance census reason, and
   the per-setup reference.
2. **The entrypoint**: the pinned set and the re-exec at the top of `Main`, with its reset and its
   report after the boot log is attached.
3. **The launcher**: the per-backend decision, the environment value, the disk disclosure line on
   the resolver step 4 shares, the Warned line, the briefing line, and leaving a `"normal"` `io`
   out of macos-user's resources line.
4. **`yolo check`**: the scheduler row, on the same resolver and grading.
5. **macos-user**, after a Mac shows the policy survives `sudo` and `sandbox-exec`. Built
   2026-10-04, on run 37121866798's measurement.
6. **A cgroup half** — **closed as not shipped in v1** ([IO-D17](#IO-D17), settling
   [OQ-IO7](#OQ-IO7)).

Steps 1 to 5 are built, and no unbuilt step remains under the settled decisions
([IO-D14](#IO-D14)–[IO-D17](#IO-D17)).

## 10. Open Questions

None. All seven questions are settled in the [Decision Ledger](#11-decision-ledger):
[OQ-IO1](#11-decision-ledger) as an implementation decision, [OQ-IO2](#11-decision-ledger) and
[OQ-IO5](#11-decision-ledger) from existing rulings, and [OQ-IO3](#OQ-IO3), [OQ-IO4](#OQ-IO4),
[OQ-IO6](#OQ-IO6) and [OQ-IO7](#OQ-IO7) as designer decisions [IO-D14](#IO-D14)–[IO-D17](#IO-D17)
(2026-12-03, reversible by the owner).

## 11. Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| OQ-IO1 | *Implementation decision.* The whole jail or only the shell? The priority covers the whole jail: every thread and child of `yolo-entrypoint` holds it, so `ldconfig`, `mise`, `iptables`, the `socat` forwarders, the jail-daemon supervisor and its daemons, the shell and all descendants inherit it, and each attach does the same for its own entrypoint. With every thread covered no trade-off remains: daemon I/O is small and the setting is invisible to users. Its limits are the lever's, not the scope's: the agent can raise itself back, and writeback is not reached | 2026-09-27 | [§5.1](#51-the-entrypoint-one-pinned-thread-then-a-re-exec) | ✅ |
| OQ-IO2 | *Answered by existing rulings, not ruled.* Refuse or warn when `io` is not delegated? A declared cgroup setting the host does not delegate is dropped, and the launch goes ahead with one line naming the key and the host change; the briefing omits it. [OQ-R3](../reference/loopback-tls-reachability.md#oq-r3): *"a host yolo cannot fix degrades and launches"*. [OQ-DP5](declaration-parity.md#decision-ledger) (a): a coded decline with one disclosure line that can never refuse a launch. [P1](declaration-parity.md#1-the-principle-and-what-it-does-not-say): never silence. The GPU precedent in [`assemble.go`](../../internal/cli/run/assemble.go) prints *"starting without GPU passthrough"*. [`backend-parity.md` §6](backend-parity.md#6-the-second-shared-fix-compose-the-briefing-from-what-was-applied): the briefing reports what was emitted. [OQ-R4](../reference/loopback-tls-reachability.md#oq-r4)'s refusal covers an enabled jail-facing service and does not apply | 2026-09-27 | [§5.3](#53-the-cgroup-half-not-shipped-in-v1) | — |
| OQ-IO5 | *Answered by existing rulings, not ruled.* `[INFO]` or `[WARN]` for a disk that ignores the priority? `yolo check` has four levels, and [`reporter.go`](../../internal/cli/check/reporter.go) rules out another: *"a fifth level would be a vocabulary nobody could keep straight"*. `[WARN]` is *"the badge that means act on this"*, and a declared priority the disk ignores is a declaration doing nothing ([P1](declaration-parity.md#1-the-principle-and-what-it-does-not-say)). No row for an undeclared key ([OQ-DP5](declaration-parity.md#decision-ledger)). A host fact a podman jail cannot see is `hostFact`'s `[SKIP]`. A `[WARN]` never changes the exit code | 2026-09-27 | [§5.4](#54-yolo-check-the-disk-under-the-workspace) | ✅ |
| IO-D1 | *Implementation decision.* [OQ-IO1](#11-decision-ledger)'s mechanism: the entrypoint pins its goroutine with `runtime.LockOSThread`, sets the class on that thread with `IOPRIO_WHO_PROCESS`, and re-executes itself with the same argv and environment plus a marker, which the new image removes and which stops a second re-exec. The new image starts with that one thread, and every later thread and child copies its class. Measured with Go 1.26 on a busy process: after the re-exec, every thread and 16 of 16 children started from other goroutines read `BE7`, in 5 of 5 runs. Chosen over a process-group call (`setpgid`, then `IOPRIO_WHO_PGRP`), which reaches other processes in a shared group and so needs a group of its own, a foreground-group guard, and an apply-nothing arm on an attach that cannot lead one; over walking `/proc/self/task`, which races thread creation; and over `LockOSThread` without the re-exec, which covers one thread | 2026-09-27 | [§5.1](#51-the-entrypoint-one-pinned-thread-then-a-re-exec) | ✅ |
| IO-D2 | *Implementation decision.* The launcher decides per backend and passes the value in the container environment; the entrypoint never reads the config for it. The same decision feeds the briefing, as `appliedResourceLimits` does. Apple Container and podman on a macOS host get no value and a Warned line. Where it passes a value, the launch grades the workspace's parent disks with [IO-D5](#11-decision-ledger)'s resolver and grading and prints one line naming the key, each disk and its scheduler wherever the value has no effect ([P1](declaration-parity.md#1-the-principle-and-what-it-does-not-say); [OQ-DP5](declaration-parity.md#decision-ledger) (a)); an unresolvable disk prints nothing. An attach applies the value the jail was launched with and repeats the line for it | 2026-09-27 | [§5.2](#52-the-launcher-one-decision-per-backend-and-the-disk-it-lands-on) | ✅ |
| IO-D3 | *Implementation decision.* `"io": "<value>"` is shorthand for `{"priority": "<value>"}` alone. A shorthand that implied a weight would print a line on every undelegated host for a value the user never wrote, where [OQ-DP5](declaration-parity.md#decision-ledger) wants no disclosure for what was not declared. `"normal"` makes no call, leaving whatever class the launcher's process tree holds | 2026-09-27 | [§4](#4-the-configuration-surface) | ✅ |
| IO-D4 | *Implementation decision.* A failed set skips the re-exec; a failed re-exec resets the pinned thread to unset. Either way the boot continues with every thread unset and prints one boot-stream warning, never fatal. Only one thread is ever touched, so no partial state can outlive a failure except a failed reset, which the warning names | 2026-09-27 | [§5.1](#51-the-entrypoint-one-pinned-thread-then-a-re-exec) | ✅ |
| IO-D5 | *Implementation decision.* One resolver and one grading serve the launch and the check. The resolver finds a path's mount by the longest mount-point prefix, never by device number, and follows its source name through device-mapper slaves and partitions to its parent disks; the grading is [§5.4](#54-yolo-check-the-disk-under-the-workspace)'s table. The check resolves the workspace and, at the host, podman's storage root; the launch resolves the workspace | 2026-09-27 | [§5.4](#54-yolo-check-the-disk-under-the-workspace) | ✅ |
| IO-D6 | *Implementation decision.* A cgroup half, should [OQ-IO7](#OQ-IO7) ship one, is gated on `io` in `podman info`'s `host.cgroupControllers`, from the launch's existing call. It is never gated on a slice path, which can report `io` the user manager lacks. It is emitted as `--blkio-weight` for a weight or `--cgroup-conf io.prio.class=idle` for a class, never as the nonexistent `--io-weight` | 2026-09-27 | [§5.3](#53-the-cgroup-half-not-shipped-in-v1) | — |
| IO-D7 | *Implementation decision.* On macos-user, `"low"` is `IOPOL_UTILITY` and `"idle"` is `IOPOL_THROTTLE`, applied by the macos-user launcher. It ships only after a Mac shows the policy survives `sudo` and `sandbox-exec`. Until then the existing resources line keeps it Warned. **Gate cleared 2026-10-03:** the scheduled `macos-user.yml` run (GitHub Actions run 37121866798, at 0e34798c6) logged `IOPOL VERDICT: SURVIVES`, a process-scope `IOPOL_THROTTLE` set on the launcher reaching the sandboxed shell through `sudo`, `env -i` and `sandbox-exec`; built 2026-10-04 ([IO-D13](#11-decision-ledger)) | 2026-09-27 | [§5.5](#55-macos-user-the-second-step) | ✅ |
| IO-D8 | *Implementation decision.* macos-user's existing resources line names every present `resources` key whatever its value ([`orchestrator.go`](../../internal/macosuser/orchestrator.go)). It leaves out an `io` that resolves to `"normal"` (that string, `null` or `{}`), which makes no call on every backend and so is honored there already. Any other value is named until [§5.5](#55-macos-user-the-second-step) ships. **Superseded 2026-10-04 by [IO-D13](#11-decision-ledger):** [§5.5](#55-macos-user-the-second-step) shipped, so the line names no `io` at all | 2026-09-27 | [§5.2](#52-the-launcher-one-decision-per-backend-and-the-disk-it-lands-on) | ✅ |
| IO-D9 | *Implementation decision.* The re-executed image reads its own thread's priority back with `ioprio_get`. The boot.log note names the value it read; a value other than the declared one is the boot-stream warning; a failed read is a note that says so, since the set before the exec succeeded | 2026-09-27 | [§5.1](#51-the-entrypoint-one-pinned-thread-then-a-re-exec) | ✅ |
| IO-D10 | *Implementation decision.* An attach on podman on Linux grades the value in the container's frozen environment, read from the `inspect` the attach already runs, and a jail whose environment has none applies nothing and prints nothing. On Apple Container and podman on macOS, where no value is ever passed, the attach prints the Warned line for the current declaration | 2026-09-27 | [§5.2](#52-the-launcher-one-decision-per-backend-and-the-disk-it-lands-on) | ✅ |
| IO-D11 | *Implementation decision.* A parent disk with no `queue/scheduler` file (a bio-based device such as zram) or a scheduler outside the grading table is ungraded: the launch prints nothing for it and `yolo check` prints a `[SKIP]` naming the disk and what is missing | 2026-09-27 | [§5.4](#54-yolo-check-the-disk-under-the-workspace) | ✅ |
| IO-D12 | *Implementation decision.* The briefing is handed the value the jail's environment carries and never derives one from the config: on a fresh launch the value the argv passes, and on an attach the one in the container's frozen environment on podman on Linux, or none on the VM backends, which never pass one. Its list of schedulers that ignore the value comes from [IO-D5](#11-decision-ledger)'s grading, and it says that work a host process does for the jail keeps the host's priority ([Non-Goal 6](#2-non-goals)) | 2026-09-27 | [§5.2](#52-the-launcher-one-decision-per-backend-and-the-disk-it-lands-on) | ✅ |
| IO-D13 | *Implementation decision, taken under the maintainer's 2026-10-04 delegation ("make them and build it … adjust later"); reversible.* Step 5's shape: the macos-user launcher calls `setiopolicy_np` on its own process once the run plan passes its invariants and before the stage copies, the bootstrap, the provisioning stage, the jail daemons and the agent, which all inherit it; it reads the policy back with `getiopolicy_np`. A failed set, a read-back naming another policy, or a build with no call wired prints ONE warning naming `resources.io` and the launch goes on; a failed read-back after a good set is one dim line (IO-D4 and IO-D9 in launcher form). Silent on success. The calls go through a libSystem trampoline, since every shipped binary is built with `CGO_ENABLED=0`. `appliedIOPriority` answers the declaration on macos-user, so the briefing names the policy (`IOPOL_UTILITY` or `IOPOL_THROTTLE`), advisory, with no Linux class or scheduler words; `yolo check` prints a `[PASS]`; the "resources are NOT enforced" line stops naming `io`; the dry-run plan names the policy | 2026-10-04 | [§5.5](#55-macos-user-the-second-step) | ✅ |
| <a id="IO-D14"></a><a id="OQ-IO3"></a>**IO-D14 ([OQ-IO3](#OQ-IO3))** | *Designer decision (2026-12-03, reversible by the owner).* **Keep `resources.io.priority` opt-in; unset means `"normal"`.** Matches the standing posture that nothing is active by default, and avoids slowing contended builds on BFQ disks without the user asking (on mq-deadline, Kyber or `none`, a default `"low"` does nothing at all). Rejected alternative: default `"low"` for every jail — imposes an unasked slowdown on BFQ hosts while remaining a no-op elsewhere | 2026-12-03 | [§4](#4-the-configuration-surface) | ✅ |
| <a id="IO-D15"></a><a id="OQ-IO4"></a>**IO-D15 ([OQ-IO4](#OQ-IO4))** | *Designer decision (2026-12-03, reversible by the owner).* **No `--io-priority` flag on `yolo-cglimit`.** `yolo-cglimit` stays the cgroup-delegate client and does not grow a second job that talks to no delegate; users wanting a per-command lever can add `util-linux` to `packages` for `ionice`. Rejected alternative: add `--io-priority` to `yolo-cglimit` — blurs the delegate client's scope when `ionice` already exists | 2026-12-03 | [§5.3](#53-the-cgroup-half-not-shipped-in-v1), [§6](#6-alternatives-considered) | — |
| <a id="IO-D16"></a><a id="OQ-IO6"></a>**IO-D16 ([OQ-IO6](#OQ-IO6))** | *Designer decision (2026-12-03, reversible by the owner).* **Out of scope for `yolo host -- <cmd>`.** The host notch confines nothing: `resources` is `KeyNotApplicable` in `render.HostFields()` ([`configkeys.go`](../../internal/render/configkeys.go): *"yolo bounds no process it does not contain"*), and [P4](declaration-parity.md#1-the-principle-and-what-it-does-not-say) restricts `yolo host` to user-scope config only. A user who wants a host command demoted can run `ionice` directly on the host. Rejected alternative: set I/O priority on `yolo host` — would break `render.HostFields()`'s confinement boundary for a key that could never apply from workspace scope | 2026-12-03 | [§5.2](#52-the-launcher-one-decision-per-backend-and-the-disk-it-lands-on) | — |
| <a id="IO-D17"></a><a id="OQ-IO7"></a>**IO-D17 ([OQ-IO7](#OQ-IO7))** | *Designer decision (2026-12-03, reversible by the owner).* **Option (c) — neither cgroup half in v1; ship process I/O priority alone.** No `resources.io.weight` key and no container cgroup `io.*` flag ship in v1 (step 6 closed). Rejected alternatives: **(a) `resources.io.weight` as `--blkio-weight`** — relative to siblings under the jail's parent slice, so it does nothing against desktop apps in `app.slice` while this jail is the only container running; **(b) `"idle"` also written as `io.prio.class=idle`** — reaches writeback and resists agent undo, but helps only mq-deadline disks on hosts where root delegated `io` (unmeasured). Revisit (b) first after a measurement on a delegated mq-deadline host; aggregate host cgroup v2 ceilings are addressed separately by [`resource-groups.md`](resource-groups.md) | 2026-12-03 | [§4](#4-the-configuration-surface), [§5.3](#53-the-cgroup-half-not-shipped-in-v1), [§9](#9-what-i-would-build-in-order) | — |
