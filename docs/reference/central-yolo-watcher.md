---
title: "What a central yolo watcher would buy, and why the answer is mostly a scheduler"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: 6840131b9
covers:
  - internal/cli/run/keeper.go
  - internal/cli/run/keeper_linux.go
  - internal/cli/run/keeper_other.go
  - internal/cli/run/housekeeping.go
  - internal/cli/run/autoreapimages.go
  - internal/cli/run/loopholesruntime.go
  - internal/cli/run/network.go
  - internal/launchservice/launchservice.go
  - internal/logcap/logcap.go
  - internal/broker/brokerlifecycle.go
  - internal/selfupdate/state.go
tags: [host, daemons, lifecycle, housekeeping, credentials, cleanup, architecture]
summary: "Architectural reference for recurring host duties in yolo: why no central per-user watcher is built, how per-launch floors, lifelines, per-jail keepers, writer-bounded logs and scheduled one-shot ticks partition the duty space, and the thaw conditions and rulings (OQ-YW1, YW-P1..YW-P5, YW-D1..YW-D8) any future resident watcher or timer must meet."
---

# What a central yolo watcher would buy, and why the answer is mostly a scheduler

**Status:** Verified 2026-12-03 against `6840131b9`. **No central watcher is built**, and no ruling
is owed: [OQ-YW1](#OQ-YW1) was ruled 2026-09-29 (no scheduled reclaim; [A6](disk-footprint.md#why-its-this-way)
stands for current software), and [YW-D7](#YW-D7) records why [HD-R1](host-daemon-ownership.md#HD-R1)
already covers any resident host process. Since the original exploration (`51620f7e`, 2026-09-29),
the major architectural shifts it anticipated have landed: [HD-R1](host-daemon-ownership.md#HD-R1)
is built (`caac84a16`, 2026-10-16), retiring `host_daemon.scope: "host"` and its singletons along
with [OQ-HD9](host-daemon-ownership.md#OQ-HD9)'s at-launch catch-up refresh (with no
timer); per-jail **keepers** are built for the container backends and `macos-user`
([`jail-keeper.md`](jail-keeper.md), `2dc0617fc`,
2026-12-02); and `internal/logcap` bounds host-service, socat and launch-service logs at open/reuse
(2026-10-01). Separately, the unbuilt [`automatic-store-gc.md`](../design/automatic-store-gc.md)
design records designer decision [GC-D2](../design/automatic-store-gc.md#GC-D2) (reversible by the
owner) proposing an hourly user-level timer for store maintenance; until that design is built and
graduated, [A6](disk-footprint.md#why-its-this-way) and [OQ-YW1](#OQ-YW1) remain the authority for
current software.

> **In short.** A central watcher would fix three different kinds of gap, and only one of them
> needs a resident process. Crash leftovers want a lifeline on each launch's or keeper's children,
> work harmless until read is bounded by its writer at use, and work that is due while nobody runs
> yolo wants a timer that starts one-shot runs. A process that holds a live listener across
> launches is the only thing that needs a resident watcher, and no ruled duty is that shape today.

**The shape.** Four tiers, cheapest first: the **per-launch floor**, **lifelines** (and per-jail
keepers), **scheduled ticks**, and a resident watcher held back behind stated preconditions
([What would have to be true before building one](#what-would-have-to-be-true-before-building-one)).

**Cost of the watcher itself.** It walks back into [HD-R1](host-daemon-ownership.md#HD-R1)
and [OQ-HS3](host-notch-services.md#11-decision-ledger). It also brings back the version
seam [`host-daemon-ownership.md`](host-daemon-ownership.md#where-version-skew-still-applies)
calls "no free answer", and it concentrates every jail's crossings in one long-lived process.

**Reads with:** [`jail-keeper.md`](jail-keeper.md)
(per-jail keepers keeping a jail up until its last session leaves;
[Where this touches the last-session-wins keeper](#where-this-touches-the-last-session-wins-keeper)
says where the two meet), [`host-daemon-ownership.md`](host-daemon-ownership.md) (HD-R1,
the ruling retiring host singletons, and [OQ-HD9](host-daemon-ownership.md#OQ-HD9)),
[`disk-footprint.md`](disk-footprint.md#why-its-this-way) (A6 and the housekeeping slot), and
[`automatic-store-gc.md`](../design/automatic-store-gc.md) (unbuilt proposal for user-level store
maintenance scheduling).

**Graduation record.** This page is the graduated reference, and the graduation is complete.
Commit `7e73824af` (2026-12-03) moved the 2026-09-29 exploration from
`docs/research/central-yolo-watcher.md` to this file and deleted the research copy. It also
pointed every inbound link here: the documents, the `internal/logcap` comment and
`scripts/completion-readers.json`. There was never a `docs/design/central-yolo-watcher.md` to
retire. The roadmap entry that points here is in [`docs/plans/roadmap.md`](../plans/roadmap.md),
which is this repository's roadmap; there is no `docs/tillr/roadmap.md`. Any later work on this
page is re-verification against the tree (a new `verified` date, and the
[`automatic-store-gc.md`](../design/automatic-store-gc.md) status lines above if that design
lands). Graduating it again is not needed.

---

## The verdict, and the words it uses

**Do not build a central watcher, and do not close the direction either.** A central watcher is the
wrong unit for yolo's recurring host duties. Almost every duty it would take on is reachable by a
cheaper mechanism that is already in the tree or already leaned toward, and the cheaper mechanism
keeps the rulings intact. What remains after the cheaper tiers is a short list of duties that need
a live listener outliving every launch. That list is empty among ruled designs today. It is the
thaw condition, not a build item.

### Terms

- **Central watcher** — one long-lived host process per user, serving every workspace and jail, and
  outliving any single launch. It is **not** a per-jail keeper, and **not** the retired
  `scope: "host"` singletons, though those were its nearest relatives
  ([Retired host singletons and their risk ledger](#retired-host-singletons-and-their-risk-ledger)).
- **Duty** *(coined here)* — one piece of recurring work yolo must get done: reap a scratch volume,
  refresh a credential, rotate a log. A duty is not a process; several shapes can carry one.
- **Per-launch floor** *(coined here)* — a duty's implementation on the launch path, which runs
  whether or not anything else is installed or alive. The housekeeping slot is one
  ([`housekeeping.go`](../../internal/cli/run/housekeeping.go)).
- **Lifeline** — the pipe [`launchservice.Lifeline`](../../internal/launchservice/launchservice.go)
  gives a launch-owned child: the launch holds the write end, and the child sees EOF the moment the
  launch dies, however it dies ([HS-D11](host-notch-services.md#HS-D11)).
- **Tick** *(coined here)* — one short-lived yolo process an OS scheduler (a systemd user timer, a
  launchd agent) starts to do bounded duties and exit. `yolo internal tick` is **hypothetical**; no
  such subcommand exists today.
- **Keeper** — a per-jail host process that outlives the launch that started it but not the jail.
  It is **not** a central watcher: it serves one jail (or one workspace at `macos-user`) and holds
  nothing machine-wide.

### Principles

- <a id="YW-P1"></a>**YW-P1. The floor is the one implementation.** Anything a watcher or tick
  does, it does by calling the function the launch path already calls. Its absence changes latency,
  never correctness. That is host parity applied to time: one code path per concern.
- <a id="YW-P2"></a>**YW-P2. "Could not ask the watcher" is never "nothing is live".** A missing,
  wedged or wrong-build watcher degrades to today's behavior. It never licenses a reap, a teardown
  or "no other sessions" (the tri-state rule).
- <a id="YW-P3"></a>**YW-P3. Nothing jail-reachable lives longer than its jail.** Every jail-facing
  listener, credential and grant stays owned by something whose life is bounded by a jail: a launch
  or a keeper. This is [HD-R1](host-daemon-ownership.md#HD-R1) and the security shim's
  "no orphaned privileged processes" ([`security-shim.md`](security-shim.md#design-principles)).
- <a id="YW-P4"></a>**YW-P4. Work done with no launch discloses somewhere.** A launch has no quiet
  mode, and a tick or watcher has no terminal. So anything it does lands in a log that `yolo check`
  or `yolo stores` reports. It never gets a `YOLO_NO_*` hatch: turning it on or off is
  configuration.
- <a id="YW-P5"></a>**YW-P5. A floor's opt-out must reach every caller of the floor.** Today's
  reclaim opt-out, `YOLO_NO_AUTO_IMAGE_REAP`, is read from the environment by the floor functions
  themselves (`autoReapOptOutEnv` in `internal/cli/run/autoreapimages.go`, read in
  `scratchremoval.go` among others), and it is a ruled hatch
  ([`disk-footprint.md` OQ-DF3](disk-footprint.md#why-its-this-way)). A process that systemd or
  launchd starts does not inherit the user's shell environment, so the same function called from a
  tick would silently ignore a standing opt-out: one code path, a different effective policy.
  Before any tick calls a floor, its opt-outs move to configuration or to a persisted place the
  tick reads.

---

## Recurring host duties today

### Done by the launch or per-jail keeper

| Duty | What a crash leaves | Where it lives |
| :--- | :--- | :--- |
| Container lifetime (container backends). The fresh launch spawns the jail's **keeper**, one background host process per running container jail, which starts the container. Its main process is a hold that keeps the container running until SIGTERM, and every session, the first included, enters by `exec`. The keeper ends the jail when it can take the jail's session lock exclusively (last session gone), or when the container ends. Closing a session's window ends only that session's processes | a SIGKILLed launcher leaves nothing: the keeper owns the jail. A SIGKILLed keeper leaves an **unkept** jail, whose sessions run on without host services; its last session reaps it as it quits ([JL-D30](jail-keeper.md#JL-D30)), and the next launch's reaper does once no session is left | `KeeperMain` (`internal/cli/run/keeper.go`), `HoldMainArg` (`internal/entrypoint/jailmain.go`), `sessionlock.go`, `sessionhangup.go`, `reapOrphanedJails` (`lifecycle.go`); [JL-D13](jail-keeper.md#JL-D13) |
| Attach, a session like the first: `<runtime> exec`, holding the session lock shared. An arrival at a jail whose keeper is dead is refused, naming `yolo stop`, rather than attached-and-repaired | nothing; it owns nothing | `refuseUnkeptJail` (`internal/cli/run/lifecycle.go`) |
| Loophole host daemons, fronts, cgroup delegate, socat forwarders: started by the jail's keeper (including the three credential daemons since [HD-R1](host-daemon-ownership.md#HD-R1)) and torn down by its teardown chain (`teardownAfterExit`, which calls `stopLoopholes`; credential daemons detach so an in-flight refresh finishes) | see [Reaped at the next launch, or by `yolo prune`](#reaped-at-the-next-launch-or-by-yolo-prune) | `keeper.go`, `teardownAfterExit` (`run.go`), `stopLoopholes` (`loopholesruntime.go`) |
| Tracking file, home skeleton and pack tree removed once the runtime says the container is **known gone** | left for a later reaper | `internal/cli/run/trackingcleanup.go` |
| The housekeeping slot: old images, superseded store outputs, build-state links, cache measure and purge, orphan agent staging, retired loophole state, image tars, flake-bundle generations, embedded pack trees, scratch volumes. Fresh launches only, after the container is visible, under a machine-wide skip-if-held flock. Every class except scratch volumes is debounced 24 hours; scratch volumes are reaped on every fresh launch, past a grace age | a pass cut mid-delete by the terminate arm's exit | `internal/cli/run/housekeeping.go`, `scratchremoval.go`, `internal/prune/autoreap.go` |
| The slot runs on the proxy's goroutine, so it never delays **its own** launch. The image load of **another** launch **blocks** on that same lock; the slot was recorded at **62 s and 116 s** on the maintainer's host | — | `internal/cli/run/run.go`, `housekeeping.go` (citing `host-perf.log`) |
| Git-pack refresh, on the critical path: fetch if never fetched, re-fetch a branch at most hourly | — | `internal/cli/run/packrefresh.go` |
| `yolo host` services (the wire-bridge host half and doorways): children of one launch, SIGTERM then SIGKILL after 2 s, a lifeline so a dead launch's service exits within 5 s | nothing; the lifeline closes it | [`host-notch-services.md` §4.4](host-notch-services.md#44-lifetime), `internal/launchservice/launchservice.go` |
| `macos-user` host services: per-session dirs guarded by an exclusive flock, collected by the next session when free; workspace keeper built ([JL-D86](jail-keeper.md#JL-D86), macOS CI verification owed) | dirs and endpoint files are collected by the next session; off Linux, SIGKILLed `Setsid` daemons have no kernel parent-death signal ([JL-D60](jail-keeper.md#JL-D60)) | `internal/cli/run/servicessession.go`, `loopholesruntime.go`, `keeper_other.go` |
| Claude OAuth at-launch catch-up refresh ([OQ-HD9](host-daemon-ownership.md#OQ-HD9), [HD-D29](host-daemon-ownership.md#HD-D29)): refreshes the canonical login on launch with no background timer | nothing | [`host-daemon-ownership.md`](host-daemon-ownership.md#HD-R1) |
| Host log capping (`host-service-<name>.log`, `<cname>-socat.log`, `launch-service-<service>.log`): bounded at open/reuse to 4 MiB plus one `.1` archive by copy-and-truncate | nothing; bounded at next open/reuse | `internal/logcap/logcap.go`, `loopholesruntime.go`, `network.go`, `launchservice.go` |

### Detached one-shots

| Duty | Where it lives |
| :--- | :--- |
| Scratch-volume removal: `yolo internal scratch-rm`, `Setsid`, waits up to one minute for podman to let go; never creates `.yolo` | `internal/cli/run/scratchremoval.go` |
| Update check: an ordinary host command whose cached answer is 24 hours old starts `yolo internal update-check` detached, under a 10-minute lock. Never in a jail, under `CI`, or for a source install | [`self-update.md`](self-update.md#automatic-checks), `internal/selfupdate/state.go` |

### Reaped at the next launch, or by `yolo prune`

| Duty | Who gets to it | Where it lives |
| :--- | :--- | :--- |
| Orphaned jails: running, owner-PID file naming a dead process, keeper's liveness lock free, and no session holding the session lock | the next launch on the machine, Apple Container's keeper-era jails included | `reapOrphanedJails` (`internal/cli/run/lifecycle.go`) |
| **The per-jail loophole host daemons of a SIGKILLed keeper.** Spawned `Setsid`; on Linux each also gets the kernel's parent-death signal (`Pdeathsig`, SIGTERM), so they end with the keeper ([JL-D32](jail-keeper.md#JL-D32)). **Still holds off Linux**, where `setChildDeathSignal` is a no-op ([JL-D60](jail-keeper.md#JL-D60)): the orphan reap passes `nil` handles and kills no process | on Linux, the kernel; off Linux, **nobody** | `setChildDeathSignal` (`keeper_linux.go`, no-op in `keeper_other.go`), `loopholesruntime.go`, `reapOrphanedJails` (`lifecycle.go`) |
| **socat forwarders of a SIGKILLed keeper**: on Linux the same parent-death signal ends them with the keeper. The keeper's next start also removes the whole forward socket dir first, so a socat left behind is unreachable from the next jail ([JL-D32](jail-keeper.md#JL-D32)). **Still holds off Linux**: a leftover socat runs on until something ends it | on Linux, the kernel; off Linux, **nobody** | `startPortForwards` (`internal/cli/run/network.go`), `keeper_linux.go`, `keeper_other.go` |
| Owner-PID files of a launcher killed while its container also died | overwritten by the next fresh launch of that workspace; harmless in between (orphan reap walks live containers only) | `internal/cli/run/lifecycle.go`, `run.go` |
| Embedded-pack fallback trees (`$TMPDIR/yolo-embedded-lease-*`) of a process that died without release | the next fallback's sweep or `yolo prune`, past an age floor | [`AGENTS.md`](../../AGENTS.md), `internal/packload/embeddedcache.go` |
| Image GC roots (one-week horizon, liveness held for running images), stopped containers, shadowed home seeds, the host-render archive, superseded captures | **`yolo prune --apply` only** (until automatic store GC lands) | `internal/prune/prunecmd.go`, [`image-retention.md`](image-retention.md#gc-root-retention--age-except-under-a-running-image) |

### Retired host singletons and their risk ledger

Before [HD-R1](host-daemon-ownership.md#HD-R1) shipped (2026-10-16), `claude-oauth-broker`,
`openai-auth-broker` and `aws-auth` declared `host_daemon.scope: "host"`, spawned detached via
`broker.EnsureSingleton`, outlived every launch, and met callers at `/tmp/yolo-<loophole>.{sock,pid,lock}`.
They were yolo's only always-on machine-wide workers.

**Today:** `host_daemon.scope: "host"` is refused by the authoring decoder (read as per-jail with a
warning across the version boundary, [HD-D17](host-daemon-ownership.md#HD-D17)),
`EnsureSingleton` is deleted, and all three credential daemons run per jail under the launch or
keeper. `internal/broker/brokerlifecycle.go` retains only the read-and-stop helpers for a legacy
machine-wide daemon left behind by an older yolo build.

Their operational history remains the risk ledger for any proposed central watcher:

- stale-build daemons a liveness check reports green, and two yolo versions standing off
  ([modes 3 and 4](host-daemon-ownership.md#failure-modes));
- idle forever ([mode 5](host-daemon-ownership.md#failure-modes));
- stale settings, hit live with `aws-auth`
  ([mode 7](host-daemon-ownership.md#failure-modes));
- a stale PID file after every clean exit, which `yolo check` graded FAIL until `30d775de` made it
  a WARN;
- `/tmp` rendezvous paths with no user component, so another local user could take the lock first.

With HD-R1 built, [CL-D16](../design/claude-login-without-interception.md#CL-D16)'s user-visible
promise ("starts on a live token") survives through registration-time view writes
(`RegisterView`, `internal/oauthbroker/views.go`) plus [OQ-HD9](host-daemon-ownership.md#OQ-HD9)'s
at-launch catch-up refresh ([HD-D29](host-daemon-ownership.md#HD-D29)), with no background timer.

### Designed, not built

| Design | Lifecycle as written | Source |
| :--- | :--- | :--- |
| Event-watcher sidecars and the ping box | host-side sidecars and the ping box are owned by a per-workspace keeper ([EW-D10](../design/agent-event-watchers.md#EW-D10)) | [`agent-event-watchers.md` §3.2](../design/agent-event-watchers.md#32-lifecycle-per-side-and-per-notch) |
| The GitHub boundary broker | per-jail host daemon ([BB-D1](../design/boundary-broker.md#BB-D1)); a jail stopping ends its grants; expiry checked at use; decided records kept 7 days in a single-flock store ([BB-D10](../design/boundary-broker.md#BB-D10)). On Linux the keeper's parent-death signal ends it on keeper SIGKILL; off Linux it depends on [S1](#the-shapes-compared) | [`boundary-broker.md` §7](../design/boundary-broker.md#7-grants-and-the-request-store) |
| Automatic store maintenance | designer decision [GC-D2](../design/automatic-store-gc.md#GC-D2) (reversible by the owner) proposes an hourly user-level timer (`launchd` / `systemd --user`, S3-shaped) alongside producer events and the launch slot; unbuilt | [`automatic-store-gc.md`](../design/automatic-store-gc.md) |
| The podman reboot readiness gate | host-wide advisory flock with a shared deadline, owned by whichever launch arrives first; starts no host service | [`podman-readiness.md`](podman-readiness.md) |
| In-jail nix roots | a raw host-auto observer cannot identify a producing jail or recover pruned payloads; does not license a central service | [`in-jail-nix-roots.md`](in-jail-nix-roots.md#what-this-does-not-license) |

### What remains undone by any background process

1. **Killing a SIGKILLed keeper's loophole daemons and socat off Linux** (`keeper_other.go` is a
   no-op; on Linux `Pdeathsig` ends them).
2. **Expiring Claude view registrations by age** (`views.go` drops only when a workspace's overlay
   directory is gone). If wanted, the broker walks the registry on every refresh and can expire
   there.
3. **Reclaim on a machine that never launches** (and the prune-only classes). Currently
   launch-only per [A6](disk-footprint.md#why-its-this-way) and [OQ-YW1](#OQ-YW1); addressed by the
   unbuilt [`automatic-store-gc.md`](../design/automatic-store-gc.md) design if it lands.
4. **Boot-time scratch cleanup** before or alongside podman's own boot pass
   ([`podman-readiness.md`](podman-readiness.md#the-2026-09-29-reboot)).
5. **Deleting the boundary broker's 7-day records** — can be done at use by the store's writer.
6. **Prefetch or prebuild between launches** (pack fetches, image rebuilds after `just install`).

---

## Three kinds of gap, and only one needs a watcher

Sorting recurring host duties by *why* nobody does them gives four categories. This taxonomy is the
core finding this document preserves.

```mermaid
flowchart LR
    G[A gap] --> K1{Is it left by a<br/>process that died?}
    K1 -- yes --> A[Crash leftover:<br/>lifeline or flock liveness,<br/>per launch]
    K1 -- no --> K2{Does it need a<br/>live listener across<br/>launches?}
    K2 -- no --> K3{Harmless until<br/>something reads it?}
    K3 -- yes --> D[Done at use:<br/>the one writer bounds it]
    K3 -- no --> B[Due with nobody running:<br/>scheduled tick calling<br/>the floor]
    K2 -- yes --> C[Resident process:<br/>the only watcher duty]
```

| Kind | Examples | What reaches it | Needs a watcher? |
| :--- | :--- | :--- | :--- |
| **Crash leftover**: a process died without its teardown | SIGKILLed loophole daemons and socat off Linux, scratch volumes the remover never reached, skeletons and pack trees, fallback embedded trees, `/tmp/yolo-host-services-*` dirs | a lifeline on every launch/keeper child (built for `yolo host` services), the parent-death signal (built on Linux for every child a keeper starts), and the next launch's reapers. A held-flock marker (built for `macos-user` sessions) is liveness evidence a reaper can act on. On podman, the runtime's own per-container process ([S8](#the-shapes-compared)) is a further route | **No.** A watcher reaps these sooner, and that is all it adds |
| **Done at use by the one writer** | log rotation (built in `internal/logcap`), registration expiry, the broker's 7-day deletion | the process that writes the file or store bounds it when it opens or reads it, as `crossaudit` does for `crossings.log` and `logcap` does for host-service/socat/launch-service logs | **No**, and no tick either |
| **Due while nobody runs yolo** | idle credential refresh, reclaim on an idle machine and prune-only classes, boot-time scratch cleanup, prefetch | a **tick**: an OS timer starting a short yolo process that calls the floor's function and exits | **No.** A scheduler reaches all of these. A tick holds no resident state, but it has two build seams ([Versions](#versions)) |
| **A live listener across launches** | a boundary-broker request that survives its jail; a ping that reaches every session; jail lifetime owned by nothing that is a launch | a resident process | **Yes**, and no ruled design asks for one: jail lifetime is owned by per-jail keepers, the broker and event-watcher designs chose per-jail/per-keeper lifetimes, and [OQ-HS3](host-notch-services.md#11-decision-ledger) ruled host services per launch |

---

## The shapes, compared

| Shape | What it reaches | Cost | What it breaks | Verdict |
| :--- | :--- | :--- | :--- | :--- |
| **S0. Nothing new** | today's rows | none | nothing | the baseline |
| **S1. Lifelines everywhere** | every crash leftover | small: `Lifeline` and flock liveness are in the tree, and on Linux every keeper child carries `Pdeathsig` (socat included). Off Linux socat still takes a yolo wrapper | nothing. HD-R1 mode 6's detached stragglers (a refresh finishing after its jail ends) must be deliberately exempt | **take it** whenever the crash class is worked (and off Linux before the boundary broker relies on per-jail grant lifetime there); needs no watcher and no ruling beyond HD-R1's |
| **S2. Opportunistic one-shots**, the self-update pattern generalized: any host yolo command whose per-duty stamp is stale starts a detached, lock-guarded run | reclaim on a machine that runs yolo but rarely launches | more detached writers, each owning the hazard the scratch remover already hit | nothing ruled; does nothing when nobody types yolo | useful, and a weaker S3 |
| **S3. Scheduled ticks**: a systemd user timer or a launchd agent runs a tick periodically and at login | every "due while nobody runs" row | an install and uninstall step per OS; a status probe reading "could not ask `systemctl`" as unknown; linger on Linux; `Background` session type in `user/<uid>` on macOS if it must run with no GUI login ([Platform](#platform)); keeping the unit's binary path in step with installs ([Versions](#versions)) | [disk-footprint A6](disk-footprint.md#why-its-this-way) and [OQ-YW1](#OQ-YW1) rejected a timer for reclaim (P7: it runs at moments no user bounds); [`automatic-store-gc.md`](../design/automatic-store-gc.md) proposes superseding A6/[OQ-YW1](#OQ-YW1) via [GC-D2](../design/automatic-store-gc.md#GC-D2) | **the shape to reach for first** when a ruled duty is genuinely due while nobody runs yolo |
| **S4. A socket-activated resident watcher that exits when idle** | the live-listener rows, plus everything S3 reaches | a new IPC protocol and version handshake; two activation mechanisms; peer checks | HD-R1's spirit and [OQ-HS3](host-notch-services.md#11-decision-ledger); a busy old-build watcher is modes 3 and 4 again | **held back** behind [What would have to be true before building one](#what-would-have-to-be-true-before-building-one) |
| **S5. A privilege-separated monitor**: holds only liveness and refcounts, parses no jail bytes, and spawns per-launch children for every jail-facing job | jail lifetime and reaping, with a jail-facing surface no larger than today's | two protocols, and a start and stop story | little that is ruled, as long as the monitor never holds a credential; "the monitor did not answer" must never read as "no other sessions" | the only resident shape to draw if a watcher is ever wanted ([YW-D5](#YW-D5)) |
| **S6. The full supervisor**: the launcher becomes a thin client, and the watcher owns fronts, the cgroup delegate, sidecars, grants, notifications and container lifetime | every row | a rewrite of the security shim's lifecycle story; the delegate's `SO_PEERCRED` check attests the wrong PID through a proxy | HD-R1, [OQ-HS3](host-notch-services.md#11-decision-ledger), the shim's principle 6, and the disclosure boundary: pack-declared host code would run while no launch is present to print a banner | **rejected** ([YW-D5](#YW-D5)) |
| **S7. A yolo-spawned watcher with no init system** (flock, `Setsid`, a PID file) | whatever S4 reaches, on hosts without systemd or launchd | cheapest to write | it is exactly the singleton HD-R1 retired, stale PID files included | **rejected**, even as a fallback: it doubles the paths per duty ([YW-D5](#YW-D5)) |
| **S8. The runtime's own per-container process.** Podman's `conmon` already outlives a SIGKILLed launcher and drives container cleanup; an OCI `poststop` hook (`podman --hooks-dir`, [oci-hooks(5)](https://man.archlinux.org/man/oci-hooks.5.en)) runs host code when the container stops | per-jail crash cleanup on podman | hook-dir management; hook code runs with no terminal, so it must disclose through a log ([YW-P4](#YW-P4)) | nothing ruled. **Podman only**: Apple Container and `macos-user` have no equivalent | a candidate for the crash class on podman, beside S1 |
| **S9. Transient systemd user units.** `systemd-run --user` with `--on-active=` for a one-shot tick, or a `--scope` / `BindsTo=` wrapping each launch's host daemons | some of S3's reach with no installed unit file and no uninstall step, but a transient timer survives neither logout nor reboot; the init system as reaper for a launch's children | needs a running user manager, so linger on Linux as in S3 | nothing ruled. **Linux with systemd only** | a lighter S3 on Linux |

---

## What a watcher would fix, duty by duty

Each group names the gap, what a resident watcher buys, and the cheapest shape that reaches the
same outcome. Where the cheaper shape reaches it, the watcher is not the reason to build anything.

### Jail lifetime and sessions

- **Gap (closed).** The first launch originally owned the container, so closing it ended every
  session.
- **A watcher buys** a refcount outside every launch: sessions register, and the last one out stops
  the container.
- **What was built instead is the cheaper shape.** A per-jail **keeper**, spawned by the fresh
  launch, owns the host services and the container and ends the jail when the session lock's last
  shared holder is gone. The container's main process is a hold, every agent runs as an exec
  session, and a closed window ends only its own session. It stays per jail and inside
  [YW-P3](#YW-P3). The `macos-user` keeper is built too ([JL-D86](jail-keeper.md#JL-D86));
  the `yolo host` keeper waits only on `agent-event-watchers.md`'s host-side sidecars or ping box.

### Host services a launch owns

- **Gap (narrowed).** A SIGKILLed keeper's loophole daemons and socat keep running off Linux
  (`keeper_other.go` is a no-op). On Linux the kernel's parent-death signal ends them with the
  keeper.
- **A watcher buys** a reaper that sees the dead keeper or session within seconds.
- **Cheaper.** The lifeline (`launchservice.Lifeline`, already carried by `yolo host` services) or
  the parent-death signal where the kernel has one. This is defect-shaped and needs no watcher.

### Credentials

- **Gap.** With [HD-R1](host-daemon-ownership.md#HD-R1) built, nothing refreshes with no
  jail running. The first launch after an idle stretch runs [OQ-HD9](host-daemon-ownership.md#OQ-HD9)'s
  at-launch catch-up refresh ([HD-D29](host-daemon-ownership.md#HD-D29)), and a long-idle
  refresh token may expire.
- **A watcher buys** the retired singleton behavior, under a supervisor.
- **Cheaper.** The built at-launch catch-up refresh, plus (if ever wanted) an optional S3 timer that
  refreshes a credential and never supervises a process.
- **What a credential watcher costs** is the heaviest in this doc: three vendors' refresh state in
  one address space, reachable through fronts by jail-originated bytes, down for everyone at once.
  Under the same-user threat model it adds **blast radius and time-at-risk**.

### Cleanup and reclaim

- **Gap.** Reclaim waits for a fresh launch. GC roots and several other classes wait for a human to
  run `yolo prune`. Separately, a long pass stalls **another** launch's image load for up to 116 s:
  the slot runs off its own launch's critical path, but the load of a concurrent launch blocks on
  the same machine-wide lock.
- **A watcher buys** reclaim between launches.
- **Cheaper.** A scheduled tick (S3) running the slot's body and prune-only classes under the same
  locks, debounce stamps and liveness gates. Every reclaimer must already be safe at any moment
  (P7); a tick makes that true by requirement rather than by luck.
- **What neither fixes: the image-load stall.** A tick running under the same lock holds it for the
  same 62–116 s, and a launch that lands in that window waits the same way, at a moment no user
  chose. Ending the stall needs a finer lock (the reap-and-inspect window rather than the whole
  pass) or a shorter pass — a launch-path fix independent of any scheduler.
- **And opt-outs.** A tick calling these floors would ignore `YOLO_NO_AUTO_IMAGE_REAP`
  ([YW-P5](#YW-P5)).

### Logs and registrations

- **Gap (partially closed).** Host logs (`host-service-<name>.log`, `<cname>-socat.log`,
  `launch-service-<service>.log`) grew without bound until 2026-10-01, when `internal/logcap`
  bounded each at open/reuse to 4 MiB plus one archived `.1` generation (copy-and-truncate,
  because child writers hold their own descriptors). View registrations still never expire by age.
- **Cheaper.** Rotation in the process that opens or writes the log needs neither a watcher nor a
  tick (`crossaudit` rotates `crossings.log` at 4 MiB, `launchlog.go` trims to `perf.MaxRuns`, the
  in-jail supervisor rotates at 5 MB, and `logcap` bounds the child-written host logs). Registration
  expiry by age belongs to [`claude-login-without-interception.md`](../design/claude-login-without-interception.md);
  if wanted, the broker walks the registry on every refresh and can expire there. The boundary
  broker's 7-day deletion has the same shape: its store's one writer can delete at use.

### Approvals and notifications

- **Gap.** A boundary-broker request dies with its jail, and a notification's buttons die with the
  process that sent it (KDE strips a notification's actions once its sender leaves the bus,
  [`boundary-broker.md` §6.1](../design/boundary-broker.md#61-linux)).
- **A watcher buys** a request that outlives its jail and one owner for the desktop notifier.
- **Cheaper, as designed.** Per-jail brokers, grants that end with the jail, silence as a deny, and
  `yolo approve` from any terminal. **This is the one duty where only a resident process would do
  more, and the design deliberately does not want more.** "Grants end with the jail" holds for a
  SIGKILLed keeper on Linux via `Pdeathsig`, and off Linux once S1 covers loophole daemons.

### Boot and updates

- **Gap.** Nothing cleans up leftover scratch volumes before podman's own boot pass, and an update
  check needs a detached child.
- **Cheaper.** A tick at login covers boot. The update check is already a detached one-shot, and a
  watcher polling for updates would make yolo a standing host-side network actor.
- **Not the reboot gate's tool.** [`podman-readiness.md`](podman-readiness.md) deliberately starts
  no host service.

### Observation

- **A watcher buys** one place `yolo ps`, `yolo check` and `yolo stores` could read state from,
  instead of each re-probing the runtime.
- **Cheaper.** Nothing needs to. Re-probing is what makes every answer tri-state and current. A
  cached answer from a watcher is one more thing that can be stale.

### Out of reach for any host watcher

- **In-jail nix roots.** A host watcher cannot attribute an entry to a jail. That is why
  [`in-jail-nix-roots.md`](in-jail-nix-roots.md) puts its watcher inside the jail.
- **Pack-declared host code between launches.** The launch banner is the trust boundary today
  ("the boundary today is DISCLOSURE, not consent", `packhostgrants.go`). A watcher running a
  pack's host code with no launch present would never print one.

---

## What it would cost

### Security

- **The uid does not separate a jail from its user on rootless podman.** A jail's processes run as
  the user's uid, so `SO_PEERCRED` reports the same uid for both
  ([`loophole-transport.md`](loophole-transport.md)). The kernel-attested host **pid** can separate
  them, which the cgroup delegate relies on (`internal/cgd/cgd.go`), but only on a socket the
  caller reaches directly, never through a front. A watcher's socket is therefore never mounted,
  granted or published into any jail ([YW-D4](#YW-D4)): every jail-facing duty stays on per-jail
  loopback-TLS fronts, whose jail id the host asserts.
- **On `macos-user` the reverse holds.** The sandbox is another account, so peer credentials do
  separate it. `/tmp` is shared across accounts there, so a watcher socket under `/tmp` would need
  owner-only permissions and a peer-uid check.
- **Concentration.** A watcher with no credentials and no jail-facing surface (S5) concentrates
  liveness, not secrets. One that holds credentials or fronts (S6) becomes the host-side trusted
  computing base in one long-lived process, and a crash there drops every jail's crossings at once.
- **The unattended config gate.** The config-change gate refuses when nobody is there to ask (the
  shim's component 4). A watcher acting on changed workspace config with nobody present must refuse
  too, or it bypasses the gate.

### Versions

The only version boundary yolo enforces, `version.SourceSkew`, works because neither half has
started yet. A resident watcher is a seam where the older half is a **running process holding
state**, the case [`host-daemon-ownership.md`](host-daemon-ownership.md#where-version-skew-still-applies)
calls "no free answer". Exit-on-idle narrows it. A busy old-build watcher is still the
warn-don't-kill standoff of modes 3 and 4 under a new name.

A tick holds no resident state, so it has no seam of **that** kind. It has two build seams:

- **The installed unit against the installed binary.** A systemd or launchd object fixes an
  executable path and an argv, written by the build that installed it. After `just install`, a
  Homebrew upgrade or an uninstall, that path can name a different build than the `yolo` on `PATH`,
  or nothing. The rule has to be one of two: the unit names only a stable path and a verb every
  build accepts, or each launch re-renders the unit. Either way `yolo check` reports a unit whose
  target is missing.
- **A tick of one build against running launches of another.** A tick of build N+1 can reap under
  the same locks that a running launch of build N holds. Concurrent launches of different builds
  share this seam already, so it is not new, but every reclaimer must tolerate it.

### Platform

| Constraint | Linux | macOS |
| :--- | :--- | :--- |
| Init-system object | a systemd user unit; the user manager dies at logout unless lingering is on, and polkit can deny linger ([Arch wiki, systemd/User](https://wiki.archlinux.org/title/Systemd/User)) | a default (`Aqua`) LaunchAgent from `~/Library/LaunchAgents` loads into `gui/<uid>` at GUI login ([Apple, creating launchd jobs](https://developer.apple.com/library/archive/documentation/MacOSX/Conceptual/BPSystemStartup/Chapters/CreatingLaunchdJobs.html)). A job with `LimitLoadToSessionType` set to `Background`, bootstrapped into `user/<uid>`, runs with no GUI login ([launchctl(1)](https://ss64.com/mac/launchctl.html)) |
| Socket activation | the `LISTEN_FDS` protocol is a few lines of pure Go ([`sd_listen_fds`](https://www.freedesktop.org/software/systemd/man/latest/sd_listen_fds.html)) | `launch_activate_socket` is a libSystem C call, reachable from `CGO_ENABLED=0` Go through dynamic-import trampolines (as `golang.org/x/sys/unix` does), costing per-arch stubs; kickstart-on-demand or a timer is simpler |
| Socket path | `$XDG_RUNTIME_DIR` | `sun_path` is 104 bytes, the reason legacy singletons sat in `/tmp` (`internal/paths/paths.go`) |
| Hosts with neither | WSL without systemd, OpenRC or runit hosts, containers, a nested in-jail yolo | none; an SSH-only Mac still has the `user/<uid>` domain |

yolo installs **no** persistent init-system service or timer today (in `internal/resourcegroups/`,
`systemctl --user` is used only for transient runtime child slices, `--runtime`, and
`section_nix_probe.go` prints remediation hints for the Nix daemon). The project previously deleted
one resident launchd service, the macOS Linux-builder VM, in favor of an ephemeral one
([`image-staging-vs-baking.md`](image-staging-vs-baking.md#the-macos-linux-builder-for-a-linux-reader)).

### Rulings it collides with

- **HD-R1**: every host daemon has a launch owner and ends with its jail.
- **[OQ-HS3](host-notch-services.md#11-decision-ledger)**: host services live for one
  launch, and an agent launched outside yolo may lack features.
- **The security shim's principle 6**: the shim dies with the container.
- **[`disk-footprint.md`](disk-footprint.md#why-its-this-way) A6** and **[OQ-YW1](#OQ-YW1)**: no
  daemon, timer or cron for reclaim (proposed to be superseded for store maintenance by unbuilt
  [GC-D2](../design/automatic-store-gc.md#GC-D2)).
- **[`image-retention.md`](image-retention.md#what-this-does-not-license)**: does not license "a new persistence format, database or daemon".

A tick collides only with A6 and `disk-footprint`'s P7 posture.

### Drift

Once a watcher exists, the next duty gets written watcher-only, and every host without one quietly
loses it. The guard is [YW-P1](#YW-P1) plus the [`AGENTS.md`](../../AGENTS.md) rule that a test
must fail if the production call site is deleted: for each duty, a test pins that the launch path
still calls it ([YW-D2](#YW-D2)).

---

## What would have to be true before building one

These are the thaw conditions for a resident watcher (S4 or S5), and [YW-D7](#YW-D7) makes them
the checklist a future proposal meets. A tick (S3) needs only 2, 3 and 6, plus the opt-out rule
[YW-P5](#YW-P5) and the unit-path rule in [Versions](#versions).

1. **A ruled duty needs a live listener across launches.** A design, ruled by the maintainer, whose
   behavior cannot be met by a launch, a keeper or a tick. None exists today.
2. **Every duty it would carry already has a per-launch floor**, pinned by a call-site test
   ([YW-P1](#YW-P1)).
3. **It degrades to today when absent, wedged or wrong-build**, and a test drives each of those
   three ([YW-P2](#YW-P2)).
4. **The version seam has an answer**: a handshake carrying the build stamp, and a rule for a busy
   old-build watcher that is not "warn and keep serving".
5. **It holds no jail-reachable credential and parses no jail bytes**, or a ruling says why this
   one may ([YW-P3](#YW-P3)).
6. **It discloses outside a launch** ([YW-P4](#YW-P4)): an install-time notice, `yolo check` rows,
   and a log that `yolo stores` knows about.
7. **The maintainer rules it past HD-R1's spirit** for the named duties. That ruling is a revision
   of a standing ruling, so it happens in `host-daemon-ownership.md`'s ledger, not only here.

> [!WARNING]
> **A tick does not take the 62–116 s reclaim pass off the launch path.** The pass already runs off
> its own launch's path, and a tick under the same housekeeping lock stalls a concurrent launch the
> same way. **The trap:** once a timer exists, the next duty gets added to it because it is there.
> Every addition meets items 2, 3 and 6 above first, and a call-site test pins its launch-path
> floor.

---

## Where this touches the last-session-wins keeper

[`docs/reference/jail-keeper.md`](jail-keeper.md)
asked whether closing the first agent can stop taking the other sessions down, with no central
watcher, and built the answer:

- **The container was not the only thing the first launch owned.** Its process also held every
  per-jail front, loophole daemon, cgroup delegate goroutine and socat forwarder, and an attach
  cannot rebuild them. So last-session-wins meant **every launch-owned host service must outlive
  launch #1**, not only the container. That was the strongest pull toward a watcher in the whole
  inventory, and a per-jail keeper answered it.
- **The keeper stays per jail and inside [YW-P3](#YW-P3).** The container's main process is a hold
  that waits for sessions, every agent (launch #1's included) runs as an exec session, and a closed
  terminal ends only its own session. The keeper owns the host services from the jail's first
  moment and stays resident until the session lock's last shared holder is gone.
- **Podman's `conmon`** is a per-container host process that outlives the launcher ([S8](#the-shapes-compared)),
  covering the container half but not yolo's host services — which is why yolo runs its own keeper.

---

## Why it's this way

The maintainer ruling and exploration conclusions from the 2026-09-29 analysis, preserved so a
later design does not re-derive them.

| ID | Ruling / Decision | Date | Settled in | Status |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-YW1"></a>[`OQ-YW1`](#OQ-YW1) | **No scheduled reclaim: [A6](disk-footprint.md#why-its-this-way) stands.** Disk reclaim stays at launch, and any timer [OQ-HD9](host-daemon-ownership.md#OQ-HD9) brings stays credential-only. The maintainer: *"no. YOLO has no way of doing this, so... And I don't see why it's beneficial anyway. So, no."* | 2026-09-29 | [What would have to be true before building one](#what-would-have-to-be-true-before-building-one) | Current authority (unbuilt [`automatic-store-gc.md`](../design/automatic-store-gc.md) proposes [GC-D2](../design/automatic-store-gc.md#GC-D2) as a reversible designer decision) |
| <a id="YW-D1"></a>[`YW-D1`](#YW-D1) | *Exploration conclusion.* Crash leftovers are never a reason for a watcher. The lifeline already in the tree (with `Pdeathsig` or a wrapper for socat) closes them per launch/keeper, the held-flock marker is liveness evidence a reaper can act on, podman's per-container process is a further route (S8), and the next launch's reapers are the backstop | 2026-09-29 | [Three kinds of gap, and only one needs a watcher](#three-kinds-of-gap-and-only-one-needs-a-watcher) | Standing |
| <a id="YW-D2"></a>[`YW-D2`](#YW-D2) | *Exploration conclusion.* Any tick or watcher calls the function the launch path calls, and a test pins each launch-path call site ([YW-P1](#YW-P1)) | 2026-09-29 | [Drift](#drift) | Standing |
| <a id="YW-D3"></a>[`YW-D3`](#YW-D3) | *Exploration conclusion.* In-jail nix roots and pack-declared host code are out of reach for any host watcher: the first for attribution, the second for disclosure | 2026-09-29 | [Out of reach for any host watcher](#out-of-reach-for-any-host-watcher) | Standing |
| <a id="YW-D4"></a>[`YW-D4`](#YW-D4) | *Exploration conclusion.* A watcher's socket is never mounted, granted or published into a jail. Rootless podman's uid mapping defeats a uid check; a host-pid check works only on a socket reached directly, which is exactly the exposure this avoids. Jail-facing duties stay on per-jail fronts | 2026-09-29 | [Security](#security) | Standing |
| <a id="YW-D5"></a>[`YW-D5`](#YW-D5) | *Exploration conclusion.* S6 (the full supervisor) and S7 (a yolo-spawned watcher with no init system) are rejected outright. Only S5's shape is drawn if a resident process is ever wanted | 2026-09-29 | [The shapes, compared](#the-shapes-compared) | Standing |
| <a id="YW-D6"></a>[`YW-D6`](#YW-D6) | *Exploration conclusion.* No `YOLO_NO_WATCHER` or `YOLO_NO_TICK` hatch. Turning either on or off is configuration, because hatches are for broken user config ([YW-P4](#YW-P4)). An existing env-var opt-out on a floor a tick would call moves to configuration first ([YW-P5](#YW-P5)) | 2026-09-29 | [Principles](#principles) | Standing |
| <a id="YW-D7"></a>[`YW-D7`](#YW-D7) | *Exploration conclusion.* [HD-R1](host-daemon-ownership.md#HD-R1) already covers any resident host process, a central watcher included, so no separate direction ruling is needed. A future proposal for one revises HD-R1 in `host-daemon-ownership.md`'s ledger and meets every item of [What would have to be true before building one](#what-would-have-to-be-true-before-building-one) | 2026-09-29 | [What would have to be true before building one](#what-would-have-to-be-true-before-building-one) | Standing |
| <a id="YW-D8"></a>[`YW-D8`](#YW-D8) | *Implementation decision.* If yolo ever installs timed duties, they share one installed timer that starts one-shot ticks, never one timer per duty, and the tick supervises no process | 2026-09-29 | [What would have to be true before building one](#what-would-have-to-be-true-before-building-one) | Standing |
