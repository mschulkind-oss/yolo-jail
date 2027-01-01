---
title: "Jail lifetime and the keeper — last session wins"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: d6e0b8df6
covers:
  - internal/cli/run/keeper.go
  - internal/cli/run/keeperspawn.go
  - internal/cli/run/keeperstate.go
  - internal/cli/run/keeperplan.go
  - internal/cli/run/keeperframe.go
  - internal/cli/run/keeperwatch.go
  - internal/cli/run/jailmain.go
  - internal/cli/run/sessionlock.go
  - internal/cli/run/sessionhangup.go
  - internal/cli/run/stopreason.go
  - internal/cli/run/launchguard.go
  - internal/cli/run/armstack.go
  - internal/cli/run/macosuserarm.go
  - internal/entrypoint/jailmain.go
  - internal/entrypoint/sessionhangup.go
  - internal/runtime/detachkeys.go
  - internal/cli/stop.go
  - internal/macosuser/sessionfiles.go
tags: [lifecycle, attach, sessions, host-services, teardown, keeper, podman, apple-container, macos-user]
summary: "How a shared jail outlives its first session and ends with its last: a hold process as pid 1, every session entering by exec, a host-side kernel session lock, and one background keeper (yolo internal daemon jail-keeper) per running container jail or per workspace at macos-user and yolo host."
---

# Jail lifetime and the keeper — last session wins

**Status:** Verified 2026-12-03 against `d6e0b8df6`. MEASURED in nested rootful Linux podman for
the container keeper lifecycle, session hangup, detach-keys disable, stop-reason reporting,
service-down watching, early-signal unwind, launch guard, ready-window races, and starting-tab
Ctrl-C ([JL-D90](#JL-D90)); and partially MEASURED on Apple Container (runs 37133569003 and
37832291377). UNMEASURED: real rootless systemd host runs (cgroup scope move, logout, `--rm`
with a headless exec, pane close), Apple Container reruns for the post-37133569003 fixes
([JL-D83](#JL-D83) and `yolo stop` remedy), the macos-user Mac dispatch
(`TestMacosUserTwoConcurrentLaunchesOfOneWorkspace`), off-Linux keeper child death signals
([JL-D60](#JL-D60)), and the `yolo host` keeper half (which waits on
[`agent-event-watchers.md`](../design/agent-event-watchers.md)'s host-side sidecars or ping
box). See [Unverified and unbuilt](#unverified-and-unbuilt).

A shared container jail lives as long as any session in it does, and ends when its last session
leaves. One small background host process per running container jail — the **keeper**,
`yolo internal daemon jail-keeper` — owns the jail's host services, the container, and its
teardown from the jail's first moment, so no terminal is ever the owner. The container's pid 1
is a hold process; every session, the first included, enters by `exec` and holds a shared
host-side kernel lock; the first terminal gets its prompt back when its agent quits; re-entering
from it is an ordinary attach; and the keeper ends itself when the kernel lock says zero
sessions remain or the runtime says the container is gone.

At `macos-user` and `yolo host`, the same keeper runs per workspace per notch whenever a launch
holds something sessions share ([OQ-JL5](#OQ-JL5)): at `macos-user`, everything the launch
starts outside the sandbox (built 2026-10-05, [JL-D86](#JL-D86)); at `yolo host`, only
host-side sidecars and the ping box once those land ([OQ-JL9](#OQ-JL9)). Nothing new exists
while no jail or kept key runs, and there is no central machine-wide watcher.

**Reads with:** [`jail-home.md`](jail-home.md) (scratch volumes, home skeleton, pack trees),
[`attach-skew.md`](attach-skew.md) (contract tags, `jailSessionCount`, attach-skew restart),
[`perf-logging.md`](perf-logging.md) (Window A, linger probe),
[`report-tiers.md`](report-tiers.md) (why a launch has no quiet mode and disclosures precede
spawn), [`macos-user-provisioning.md`](macos-user-provisioning.md#the-session-key) (per-session
file isolation), [`central-yolo-watcher.md`](central-yolo-watcher.md) (why there is
no machine-wide watcher), and
[`herdr-integration.md`](herdr-integration.md#pane-close-restart-and-worktrees)
(what closing a pane does).

| Part | Lives in |
| :--- | :--- |
| Keeper daemon (`jail-keeper`), container & macos-user loops, scope move, child death signal | `internal/cli/run/keeper.go`, `keeper_linux.go`, `keeper_other.go` |
| Fresh launch spawn, relay, `endSession`, macos-user arrival/join/stop | `internal/cli/run/keeperspawn.go` |
| Liveness lock, start record / roster, arrival lock, per-session records | `internal/cli/run/keeperstate.go` |
| One-shot `0600` keeper plan, build stamp, notch-mode plan | `internal/cli/run/keeperplan.go` |
| Framed progress pipe, switchable writer, ready-frame log offset | `internal/cli/run/keeperframe.go` |
| Service-down watcher and start-record `down` list | `internal/cli/run/keeperwatch.go` |
| Host-side session lock and holder probe | `internal/cli/run/sessionlock.go`, `sessionholders.go` |
| Container pid-1 hold, boot readiness, provisioning outcome gate | `internal/entrypoint/jailmain.go`, `internal/cli/run/jailmain.go` |
| Per-session hangup, hangup mark, signal teardown | `internal/entrypoint/sessionhangup.go`, `internal/cli/run/sessionhangup.go` |
| Host-only stop-reason record and Apple Container listing lag poll | `internal/cli/run/stopreason.go` |
| Pre-keeper launch guard and innermost-arm signal stack | `internal/cli/run/launchguard.go`, `armstack.go` |
| Podman `--detach-keys=""` helper | `internal/runtime/detachkeys.go` |
| `yolo stop` runtime discovery, Apple Container `container ls`, macos-user stop | `internal/cli/stop.go` |
| Three-phase macos-user launcher signal arm and per-session file isolation | `internal/cli/run/macosuserarm.go`, `internal/macosuser/sessionfiles.go` |

---

## Terms

- **Session.** One `yolo` invocation that runs a command in a container jail: its launcher
  process on the host, plus the process tree it started inside the jail. At `macos-user` and
  `yolo host`, one invocation at that notch whose `yolo` process stays up for its command's
  life.
- **Owner.** The one host process that holds a running jail's host services (credential fronts,
  fronted daemons, cgroup delegate, port forwards) and runs its teardown. The owner-PID file
  (`writeOwnerPID`, [`lifecycle.go`](../../internal/cli/run/lifecycle.go)) names it; for kept
  jails it is the keeper.
- **Keeper.** `yolo internal daemon jail-keeper`, a hidden self-exec subcommand of `yolo` (as
  every host daemon is). One host process per running container jail, spawned once by the fresh
  launch before any host service or the container exists, that owns the jail for its whole life
  and exits once the jail is known gone. At `macos-user` and `yolo host`, one per workspace per
  notch whenever a launch holds something sessions share. It is **not** a supervisor (it restarts
  nothing except supervised `macos-user` doorways/services per [HS-D28](host-notch-services.md#HS-D28),
  and nothing restarts it), **not** a central watcher (it serves one key), and **not** a
  housekeeper (it cleans up only what its own jail made, [JL-D23](#JL-D23)).
- **Hold process.** The container's main process (`YOLO_JAIL_MAIN=hold`), which runs boot and
  then blocks to keep the container running.
- **Draining.** The interval between the last session ending and the container (or kept key)
  being known gone.
- **Liveness lock.** An exclusive kernel flock (`locks/<key>.keeper`) the keeper holds for its
  whole life, in host state no jail mounts, never unlinked or renamed over ([JL-D28](#JL-D28)).
  A free one means the keeper is gone, however it died. Distinct from the session lock.
- **E3 config capture.** The teardown step (`captureConfigOnTerminate`,
  [`runcmd.go`](../../internal/cli/run/runcmd.go)) that records edits made to composed config
  files so `yolo config diff` shows them.
- **Window A.** The stretch of a shutdown after the container's pid 1 dies and before the
  `podman run` client exits ([`perf-logging.md`](perf-logging.md#window-a-attribution)).
- **Unkept jail (or unkept key).** A running container (or live `macos-user`/`yolo host`
  sessions) whose keeper is known dead. Its sessions run on without host services, each told
  when it ends, and a new arrival is refused ([OQ-JL7](#OQ-JL7), [JL-D13](#JL-D13)).
- **Key.** The name one keeper's locks, roster and log are keyed on: the container name at a
  container backend, and `<cname>.macos-user`, `<cname>.guest`, or `<cname>.host` at
  `macos-user` and `yolo host` ([JL-D37](#JL-D37), [JL-D86](#JL-D86)).
- **Roster.** The `0600` file (`owners/<key>.keeper.json`) a keeper at `macos-user` or
  `yolo host` writes in host state no jail mounts once its services are up, naming what it runs,
  where, and behind which caller tokens, so a joining launch can compose against them
  ([JL-D38](#JL-D38), [JL-D45](#JL-D45)).
- **Joining launch.** At `macos-user` or `yolo host`, a launch of a key whose keeper is live:
  it counts itself, reads the roster, and starts nothing the keeper holds.
- **Notch.** The confinement level a launch runs at: container jail, Seatbelt/`macos-user`
  guest, or `yolo host` ([`what-yolo-is.md`](what-yolo-is.md#the-confinement-dial)).
- **Pane close.** A terminal multiplexer closing one terminal. `herdr` signals every process in
  that pane's session: SIGHUP, SIGTERM ~250 ms later, and SIGKILL ~250 ms after that.
- **Lifeline.** A pipe whose write end only the launch holds, so the child reading it sees EOF
  the moment the launch dies, however it dies (`launchservice.Lifeline`).

---

## Principles

- <a id="JL-P1"></a>**JL-P1. A shared jail lives while any session does.** No session's exit
  ends another session's jail; the jail ends when its last session leaves ([OQ-JL1](#OQ-JL1),
  [OQ-JL6](#OQ-JL6)).
- <a id="JL-P2"></a>**JL-P2. The count is the host's, and the kernel keeps it.** Nothing inside
  the jail can hold the jail open. A jail-visible counter would let an in-jail process keep host
  credential services alive after every human has left.
- <a id="JL-P3"></a>**JL-P3. "Could not count" is never zero.** If the keeper cannot open the
  session lock or prove zero sessions remain, it leaves the jail running and says so (matching
  `pidAlive`'s polarity in [`lifecycle.go`](../../internal/cli/run/lifecycle.go)).
- <a id="JL-P4"></a>**JL-P4. One owner per jail, for the jail's whole life.** No handoff between
  processes. This satisfies [HD-R1](host-daemon-ownership.md#HD-R1) literally: a
  keeper started with the jail owns it from start to finish ([JL-D14](#JL-D14)).

---

## Container architecture: pid 1 hold and session execs

- **pid 1 is the entrypoint's boot followed by a hold** ([JL-D1](#JL-D1)). It runs boot,
  starts the in-jail daemon supervisor (which stays in pid 1's process group so no session's
  hangup can kill it), and blocks. It never runs an agent.
- **Boot readiness** ([JL-D47](#JL-D47)). pid 1 prints a ready line (`entrypoint.BootReadyLine`)
  on stderr and records `/run/yolo/main/boot`. The keeper relays pid 1's output until that line
  (which is swallowed, not printed); sessions exec'd meanwhile wait on the file. `boot.log`
  stays pid 1's boot; every session's own boot pass goes to `boot.session.log` (rotated to
  `boot.session.log.prev`).
- **The keeper keeps an attached, non-tty client with `--sig-proxy=false`** ([JL-D15](#JL-D15)).
  Because podman runs pass `--log-driver none`, a detached `-d` start would drop pid 1's boot
  and refusal output. The keeper strips `-t` from the container argv and reads pid 1's stdout
  and stderr from the attached client.
- **Hold signal rules** ([JL-D15](#JL-D15)). The hold ignores SIGHUP and SIGINT via
  `signal.Notify` handlers that do nothing (never `signal.Ignore`, which children would inherit
  as `SIG_IGN`) and exits 143 on SIGTERM (`podman stop`). The refused-boot hold (`hold.go`)
  keeps ending on SIGINT or SIGTERM, matching its notice.
- **Provisioning runs in the first session's exec, with a recorded outcome** ([JL-D33](#JL-D33),
  [JL-D80](#JL-D80)). Because `provisionScript` prompts on failure only when `[ -t 0 ]` and pid
  1 has no tty, provisioning runs in the first session's exec under an in-jail flock and records
  *done* (including a failure the user chose to continue past) or *refused*. A free flock with
  no outcome is *abandoned*. Other sessions wait (bounded, without holding the launch lock):
  *refused* refuses them; *abandoned* lets a waiter with a tty rerun provisioning and refuses
  one without a tty. If the first session is hung up before naming itself ([JL-D80](#JL-D80)),
  or the starting tab is Ctrl-C'd before ready while another tab waits ([JL-D90](#JL-D90)),
  provisioning is marked abandoned immediately so waiting tabs do not wait out `claimWaitLimit`
  (2 minutes).
- **Every session enters by `exec`.** Both the first session and attaches run
  `<rt> exec -i [-t] <cname> /opt/yolo-jail/bin/yolo-entrypoint <target>`.
- **Exit status and macOS OOM hint** ([JL-D50](#JL-D50), [JL-D59](#JL-D59)). A session returns
  its exec's exit code, except the fresh launch's first session returns 143 when the jail ended
  under it and a stop record explains the stop (`yolo stop`, attach-skew restart, keeper signal).
  A recorded stop skips the macOS OOM hint on exit 137.

---

## Session counting and lock ordering

- **Host-side session lock** ([JL-D2](#JL-D2)). Each session's launcher holds `LOCK_SH` on one
  host-only file per container name (`locks/<cname>.sessions`, in host state no jail mounts).
  The kernel drops the lock however the launcher dies, SIGKILL included.
- **Counted before the keeper exists** ([JL-D16](#JL-D16)). The fresh launch takes `LOCK_SH`
  under the workspace launch lock before spawning the keeper, then hands the workspace launch
  lock descriptor to the keeper (`ExtraFiles`, closing its own copy without `LOCK_UN` because
  unlocking any duplicate releases the flock, [JL-D31](#JL-D31)). The keeper releases the launch
  lock once the container is seen running (or after stopping the container on a pre-ready
  unwind, [JL-D73](#JL-D73)).
- **Draining** ([JL-D28](#JL-D28)). The keeper blocks on `LOCK_EX` on the session lock.
  Acquiring it means zero sessions; the keeper holds `LOCK_EX` until it exits so any arriving
  `LOCK_SH|LOCK_NB` fails and routes to the drain wait. On an external container stop or keeper
  SIGTERM, the keeper takes `LOCK_EX` after its teardown chain (bounded at 30 s, [JL-D63](#JL-D63)).
  Neither the session-lock nor the liveness-lock file is ever unlinked or renamed over.
- **Lock ordering (deadlock-free):**
  1. An arrival takes the launch lock, probes the liveness lock, and then takes `LOCK_SH` on the
     session lock.
  2. If a keeper holds the liveness lock while no container runs, or `LOCK_SH|LOCK_NB` fails
     during a drain, the arrival **releases the launch lock**, prints that the previous jail is
     still shutting down, waits for the liveness lock (bounded at 2 min, [JL-D34](#JL-D34),
     [JL-D63](#JL-D63)), and starts over ([JL-D12](#JL-D12), [JL-D28](#JL-D28)). Waiting while
     holding the launch lock would cause `stopLoopholes` and `forgetGoneContainer` (which take
     it non-blocking) to back off and leak state.
  3. Only `restartJailForAttach` (attach-skew restart) waits for the old keeper while holding
     the launch lock ([JL-D26](#JL-D26)); the keeper never blocks on the launch lock.
- **Uncounted sessions** ([JL-D3](#JL-D3), [JL-D69](#JL-D69)). If the fresh launch cannot open
  the session lock, it sets `keeperPlan.Uncounted`, so the keeper never drains on the count and
  ends the jail only when the container does (`yolo stop`).
- **`ExecIDs` is display-only.** `jailSessionCount` shows the human-facing count and drops the
  old `+1` for the main process whenever the container environment carries `YOLO_JAIL_MAIN=hold`.

---

## The container keeper

### Lifecycle

```mermaid
sequenceDiagram
    participant T1 as Terminal 1 (fresh launch)
    participant K as Keeper
    participant C as Container (pid 1 = hold)
    participant T2 as Terminal 2 (attach)

    T1->>T1: pre-flights, build, staging, disclosures (keeper named)
    T1->>T1: launch lock, no old keeper alive, take session lock SHARED
    T1->>K: spawn (Setsid) with plan, progress pipe, lifeline, launch lock, reserved ports
    K->>K: transient scope, close-on-exec, liveness lock, owner-PID & start record
    K->>K: host services, socat, cgroup delegate, release reserved ports
    K->>C: start container (attached non-tty client, --sig-proxy=false)
    K->>K: container running: release launch lock
    C-->>K: boot output, then BootReadyLine
    K-->>T1: framed boot lines, then ready frame (with log offset)
    T1->>C: exec agent 1 (provisioning runs on this tty)
    T2->>T2: launch lock, container running, take session lock SHARED
    T2->>C: exec agent 2 (waits for provisioning outcome)
    T1-->>T1: agent 1 quits: drop lock, one line, prompt back
    T2-->>T2: agent 2 quits: drop lock, stream teardown
    K->>K: session lock EXCLUSIVE acquired = zero sessions (draining)
    K->>C: stop + confirm gone (force-rm stopped leftover if needed)
    K->>K: teardown chain (loopholes, forwards, E3, tracking, scratch)
    K-->>T2: teardown lines via keeper log
    K->>K: release liveness lock, exit
```

```mermaid
stateDiagram-v2
    [*] --> Booting: fresh launch spawns keeper
    Booting --> Running: boot + provisioning done
    Booting --> Gone: lifeline EOF (no waiting tab) / boot refused (no hold) / start failed
    Running --> Running: session arrives (LOCK_SH) / leaves (lock dropped)
    Running --> Draining: keeper takes LOCK_EX (zero sessions)
    Running --> Draining: container ended (yolo stop, OOM, crash) or keeper SIGTERM/SIGINT
    Running --> Unkept: keeper SIGKILLed / OOM-killed, sessions remain
    Draining --> Gone: stop, teardown chain, keeper exits
    Unkept --> Gone: last session reaps on quit, yolo stop, or orphan reaper
```

### What starts it

- **Spawned once by the fresh launch** after all terminal-facing work (pre-flights, approvals,
  build, staging, disclosures) and after taking the first session's `LOCK_SH`. An attach never
  spawns a keeper. Every fresh launch waits for any draining keeper first ([JL-D28](#JL-D28)).
- **Detached session and systemd scope** ([JL-D5](#JL-D5), [JL-D61](#JL-D61)). Spawned with
  `Setsid` so no pane close or terminal hangup reaches it. On Linux, the keeper moves itself
  into a transient systemd scope via `busctl --user` `StartTransientUnit` (5 s bound) before
  starting services, falling back to `Setsid` alone when no user bus is present.
- **Running binary inode and build stamp** ([JL-D5](#JL-D5), [JL-D20](#JL-D20)). On Linux,
  spawned from `/proc/self/exe` (the launch's pinned yolo inode,
  [PH-D5](pinned-host-helpers.md#why-its-this-way)), and its own later self-execs (such as
  `scratch-rm`) also use `/proc/self/exe`. Off Linux, the plan's build stamp refuses a keeper of
  another build.
- **Five inputs handed across spawn:**
  1. One `0600` **plan** file in a `0700` temp dir (`--plan`), read once and removed
     ([JL-D20](#JL-D20), [JL-D55](#JL-D55)). It carries the build stamp, staged pack-tree path,
     disclosed host services, and container argv. The keeper checks the plan both ways and
     refuses any mismatch ([JL-D68](#JL-D68)).
  2. A **progress pipe** back to the launch (`ExtraFiles`).
  3. A **lifeline** pipe (`ExtraFiles`), whose EOF before ready signals that the launch died.
  4. The workspace **launch lock** (`ExtraFiles`, [JL-D31](#JL-D31)).
  5. **Reserved ports** (`--reserved-fd`), held until host services are up and released just
     before starting the container ([NC-D70](../plans/notch-convergence.md#NC-D70)).
- **Descriptors** ([JL-D29](#JL-D29)). `stdin`/`stdout`/`stderr` are `/dev/null`; every
  `ExtraFiles` descriptor is marked `CloseOnExec` first thing so no child inherits it. No
  session-lock or liveness-lock fd is ever passed to a child.
- **Liveness lock and host state** ([JL-D55](#JL-D55), [JL-D66](#JL-D66)). The keeper waits up
  to 2 s for `locks/<cname>.keeper` (to ride out a brief probe hold), then opens and truncates
  `logs/jail-keeper-<cname>.log` (`0600`), writes the owner-PID file naming itself (so older
  PID-only reapers see a live owner, [JL-D18](#JL-D18)), and writes its start record
  `owners/<cname>.keeper.json` (`0600`).

### What it owns

**The keeper owns:**

- port forwards (socat processes; `startPortForwards` clears `/tmp/yolo-fwd-<cname>` first,
  [JL-D32](#JL-D32));
- the cgroup delegate;
- loophole fronts, fronted per-jail daemons, and credential daemons (`startLoopholesDisclosed`);
- the credential-view registration (`registerClaudeCredentialView`);
- the container and its attached non-tty runtime client ([JL-D15](#JL-D15));
- the tracking, owner-PID, home-skeleton, pack-tree, and scratch-volume records;
- E3 config capture and Window A / linger-probe instrumentation ([JL-D62](#JL-D62));
- its own embedded pack-tree lease and pack resolution from the staged pack tree
  ([JL-D35](#JL-D35)) — never a `Pack.Root` inside the fresh launch's per-process trees.

**Each session's launcher keeps:** its shared session lock, its TTY proxy and signal arm, its
terminal jail indicator, its own lines of `launch.log`, its own embedded pack-tree lease, and
(for the fresh launch only) the housekeeping slot ([JL-D10](#JL-D10)).

### Prompt return, re-entry, and changing agents

- **Non-last quit** ([JL-D16](#JL-D16), [JL-D57](#JL-D57), [JL-D70](#JL-D70)). When a session's
  agent exits, the launcher drops its `LOCK_SH` and probes the session lock (settling a failed
  `LOCK_EX|LOCK_NB` with a second `LOCK_SH|LOCK_NB` so a keeper drain that overtakes the probe
  is not misread as another session, [JL-D70](#JL-D70)). If other sessions remain, it prints
  one line naming the jail, session count, re-entry command, and `yolo stop`, and returns the
  prompt immediately with the agent's exit code. Window A stays off the terminal
  ([JL-D62](#JL-D62)).
- **Last quit** ([JL-D11](#JL-D11)). When the probe sees the keeper's exclusive hold (draining),
  the launcher streams teardown lines from the keeper's log until the liveness lock frees
  (bounded at 2 min, [JL-D63](#JL-D63)), ensuring E3 config capture finishes before the prompt
  returns.
- **Re-entering and changing agents** ([JL-D22](#JL-D22)). Re-entering from the first terminal
  is an ordinary attach (`attachExisting`). Attach-skew rules for packs or profile daemons the
  jail lacks are unchanged.
- **Lone tab** ([OQ-JL6](#OQ-JL6), [JL-D12](#JL-D12)). There is no linger timer: quitting the
  sole session ends the jail, so the next `yolo -- <agent>` launches fresh. Opening a bare
  `yolo` shell lets a user switch agents inside one session without teardown.

### How it ends itself

The keeper ends on exactly three observations and never on a timer ([JL-D17](#JL-D17)):

1. **Before ready: launch died or start failed.** If the launch died before the launch lock was
   released, or no other session holds the session lock, the keeper unwinds: if the container
   was not yet started it starts none; if it was, it waits up to 30 s for the start to settle,
   stops the container while keeping the launch lock, releases the launch lock, runs teardown,
   and exits ([JL-D67](#JL-D67), [JL-D73](#JL-D73)). If the launch lock was already released and
   another tab holds the session lock (or the lock cannot be opened), the keeper finishes boot
   for the waiting tab(s) instead ([JL-D90](#JL-D90)).
2. **Zero sessions.** The keeper's blocking `LOCK_EX` on the session lock succeeds. It records
   the stop reason, stops the container, confirms it gone through the bounded tri-state `ps -a`
   probe (force-removing a stopped leftover immediately if `--rm` failed, [JL-D9](#JL-D9),
   [JL-D82](#JL-D82)), runs the teardown chain (never waiting on its own runtime client once the
   container is gone, killing a lingering client and recording `shutdown.window_a_cut.keeper`,
   [JL-D62](#JL-D62)), removes its records only where they still name it ([JL-D28](#JL-D28)),
   releases the liveness lock, and exits.
3. **Container ended externally (`yolo stop`, OOM, crash, manual stop).** Detected via
   `podman wait` or the attached client's exit — confirmed by the bounded probe so a killed
   client never tears down a still-running container ([JL-D64](#JL-D64); if still running, the
   keeper polls every 5 s). If the keeper's own stop cannot confirm the container gone, it
   leaves the jail **unkept** with owner-PID and start record intact ([JL-D65](#JL-D65)).

A **SIGTERM or SIGINT** sent to the keeper ends the jail in order through observation 3's path
([JL-D24](#JL-D24)). A keeper path always returns through its teardown chain and never calls
`os.Exit`.

**Killed keeper (unkept jail, [OQ-JL7](#OQ-JL7)):**

- **Keeper children end with it on Linux** ([JL-D32](#JL-D32), [JL-D60](#JL-D60)): socat
  forwards and fronted daemons receive `Pdeathsig = SIGTERM`. Off Linux, no death signal is
  built yet.
- **Sessions run on** without host services and print that the keeper died when they quit.
- **New arrivals are refused**, naming the jail, live session count, and `yolo stop`
  ([JL-D13](#JL-D13)).
- **Last session or `yolo stop` reaps it** ([JL-D30](#JL-D30)): taking both `locks/<cname>.keeper`
  and `locks/<cname>.sessions` with `LOCK_EX|LOCK_NB` while the start record / owner-PID proves
  the keeper is dead, it runs the teardown chain in-process using the paths recorded in
  `owners/<cname>.keeper.json` (and stops the keeper's recorded systemd scope). The orphan
  reaper (`reapOrphanedJails`) stays as a backstop and covers keeper-era Apple Container jails
  ([JL-D7](#JL-D7)), sparing any jail whose session lock is held.

### Disclosures and output routing

- **Pre-spawn disclosure** ([JL-D6](#JL-D6), [JL-D21](#JL-D21)). Every host-execution
  disclosure and the keeper line (`keeper: yolo internal daemon jail-keeper will hold ...; log: ...`)
  are printed in the terminal from the plan **before** spawning the keeper. Once started, the
  relayed `keeper: started, pid N` line prints.
- **Framed progress pipe and switchable writer** ([JL-D19](#JL-D19), [JL-D29](#JL-D29),
  [JL-D56](#JL-D56)). Until ready, keeper stdout/stderr, pid-1 stdout/stderr, and lifecycle
  moments travel as tagged length-prefixed frames over the progress pipe; one switchable writer
  (`keeperSink`) feeds both the pipe (until ready) and the host-only log (always), then mirrors
  keeper lines into `launch.log` through `paths.OpenWorkspaceStateFile`. The keeper calls
  `signal.Notify` for `SIGPIPE` so a closed pipe never kills it.
- **Ready-frame log offset** ([JL-D78](#JL-D78)). The ready frame carries the keeper log's byte
  length taken under the output lock, and the first session's quit replays the log from that
  offset so every line lands on exactly one side (relay or quit) and once in `launch.log`.
- **Service-down watching** ([JL-D71](#JL-D71)). The keeper watches every host service it runs
  (spawned daemons, fronts, cgroup delegate accept loop, socat forwards; not host-wide daemons
  or daemonizing wrappers that exit 0 while reachable). Any unexpected end before teardown logs
  one line and updates the start record's `down` list, which every quitting session and every
  subsequent arrival prints.

### Signal handling, detach keys, and pane closes

| Process | Where it sits | Pane or window close (SIGHUP) | SIGTERM / SIGINT | SIGKILL |
| :--- | :--- | :--- | :--- | :--- |
| Session launcher (first included) | in the pane, under TTY proxy | hangs up only its own in-jail session ([JL-D4](#JL-D4), [JL-D51](#JL-D51), [JL-D52](#JL-D52), [JL-D77](#JL-D77)), restores terminal, drops lock, exits; silent | same, and prints stays-up line (without count) when other sessions remain ([JL-D76](#JL-D76), [JL-D81](#JL-D81)) | lock drops; agent may run headless until jail ends |
| Session `podman exec -it` client | in the pane | dies with pane; arm's hangup ends its in-jail process | — | — |
| Keeper | own session + systemd scope | not reached (ignores SIGHUP via `signal.Notify`) | ends jail in order ([JL-D24](#JL-D24)) | unkept jail ([OQ-JL7](#OQ-JL7)) |
| pid-1 runtime client (attached, non-tty) | keeper's child, no pane | not reached | exits without forwarding (`--sig-proxy=false`, [JL-D15](#JL-D15)); keeper probes container ([JL-D64](#JL-D64)) | same |
| pid-1 hold (under catatonit) | container | receives nothing; ignores SIGHUP/SIGINT via `signal.Notify` | exits 143 on SIGTERM (`podman stop`) | container ends |

Key mechanisms:

- **No detach sequence on podman** ([JL-D27](#JL-D27), [JL-D54](#JL-D54)). Every podman `run`
  and `exec` into a jail passes `--detach-keys=""` via `runtime.DetachKeysArgs`, pinned by a
  source-sweep test. Apple Container was measured to pass `ctrl-p, ctrl-q` through without
  detaching.
- **Session hangup and hangup mark** ([OQ-JL8](#OQ-JL8), [JL-D51](#JL-D51), [JL-D52](#JL-D52),
  [JL-D77](#JL-D77)). Each session passes a 16-byte `YOLO_SESSION_ID` (when contract tag
  `session-hangup` is present). Its signal arm runs `yolo-entrypoint --yolo-hangup-session <id>`
  (2 s bound), which writes a `.hungup` mark before reading `/run/yolo/sessions/<id>` and sends
  SIGHUP then SIGCONT to the session's process tree (no SIGKILL). A session that registers after
  the mark sees it and exits 129 immediately (and, if first session, marks provisioning
  abandoned, [JL-D80](#JL-D80)).
- **Launch guard and innermost arm** ([JL-D75](#JL-D75)). From pack staging until the keeper's
  or attach's arm takes over, a launch guard removes staged pack trees, skeletons, and records
  on SIGINT/SIGHUP/SIGTERM. A process-wide arm stack (`armstack.go`) routes signals only to the
  innermost arm (covering nested capture/fork-build jails).
- **Retargeted fresh-launch arm and starting-tab Ctrl-C** ([JL-D58](#JL-D58), [JL-D74](#JL-D74),
  [JL-D90](#JL-D90)). One `launchSignalArm` covers the fresh launch and retargets from pre-ready
  teardown to session hangup at ready. In pre-ready teardown, `releaseSessionLock()` runs before
  `closeLifeline()`. If the launch lock was already released and another tab holds the session
  lock, the keeper continues booting, starts `watchSessions()` once during `beforeReady`, and
  runs `yolo-entrypoint --yolo-abandon-provisioning` (5 s bound) at ready; the interrupted
  starting tab sees `othersInJail`, prints the stays-up line (unless SIGHUP), and returns
  promptly.
- **Ctrl-C inside an agent** stays a forwarded `0x03` byte through `ttyproxy.go`.

### Failure paths

| Event | Behavior | Who finds out |
| :--- | :--- | :--- |
| Session launcher receives SIGHUP/SIGTERM/SIGINT | Ends only that session via hangup / hangup mark; lock drops | Other sessions unaffected; SIGINT/SIGTERM prints stays-up line |
| Last session launcher dies (including SIGKILL) | Kernel drops lock; keeper drains within one scheduling tick | Keeper log, `launch.log`; live last session streams teardown |
| Fresh launch dies before launch-lock release (or alone before ready) | Keeper sees lifeline EOF, stops what it started (waiting up to 30 s for start to settle), releases launch lock, unwinds | Keeper log; interrupted launch relays unwind up to 20 s |
| Fresh launch interrupted after launch-lock release with waiting tab | Keeper finishes boot for waiting tab, abandons unbegun provisioning at ready ([JL-D90](#JL-D90)) | Starting tab prints stays-up line (except SIGHUP) and returns |
| Host service dies while jail is up | Not restarted; logged and added to start record `down` list ([JL-D71](#JL-D71)) | Quitting sessions, every subsequent arrival, `launch.log` |
| Keeper cannot open session lock | Never drains on count; waits for container end ([JL-P3](#JL-P3), [JL-D69](#JL-D69)) | Launch and arrivals say `yolo stop` ends the jail |
| Runtime unresponsive | Bounded probes; keeper retries rather than assuming gone; waiters time out after bound ([JL-D34](#JL-D34)) | Waiter prints keeper pid, log, and state |
| Keeper SIGTERM/SIGINT | Records stop reason, stops container, runs teardown chain, exits ([JL-D24](#JL-D24)) | Every session prints recorded stop reason |
| Keeper SIGKILL / OOM | Unkept jail; children die on Linux ([JL-D60](#JL-D60)); sessions run on; arrivals refused; last session or `yolo stop` reaps ([JL-D30](#JL-D30)) | Quitting sessions and refused arrivals |
| `--rm` fails on stopped container | Keeper immediately tries one `rm --force` and re-probes ([JL-D82](#JL-D82)) | Keeper log |
| Refused boot under hold opt-in | Keeper does not drain on count; waits for hold release or `yolo stop` | Launching terminal |

### What the user sees

- **Fresh launch:** today's disclosures plus the pre-spawn `keeper:` line and `keeper: started, pid N`.
- **Non-last quit:** one line (`jail <cname> stays up for N other sessions; yolo -- <agent> re-enters it, yolo stop ends them all`) and prompt back immediately.
- **Last quit:** streamed teardown lines from the keeper log before the prompt returns.
- **Jail ended under a session:** recorded stop reason (`yolo stop`, attach-skew restart, keeper signal), or a note that nothing recorded why (`podman stop` / OOM) ([JL-D53](#JL-D53)). On Apple Container, `jailGoneAfterItsEnd` polls `container ls` every 100 ms up to 5 s to absorb listing lag ([JL-D83](#JL-D83)).
- **`ps`:** one `yolo internal daemon jail-keeper` per running container jail (and per kept `macos-user` / `yolo host` key).
- **`yolo stop`:** discovers the runtime from the keeper's start record ahead of config/`YOLO_RUNTIME`, probes Apple Container via `container ls` ([JL-D79](#JL-D79)), stops the container, and streams the keeper's teardown (or reaps an unkept jail itself, [JL-D25](#JL-D25), [JL-D30](#JL-D30)).

---

## Per-setup behavior

| Setup | Keeper? | Notes |
| :--- | :--- | :--- |
| `podman-self` (Linux) | Yes (every launch) | Full design: `/proc/self/exe` spawn, systemd transient scope (`busctl --user`), `Pdeathsig` on children, `--detach-keys=""`, `--sig-proxy=false`. |
| `podman-self` (macOS) | Yes (every launch) | Host-side flocks work with remote Podman client; build-stamp plan check; `Setsid` only (no systemd); `proxy_other.go` armed session; no `Pdeathsig` ([JL-D60](#JL-D60)). |
| `apple-container-self` | Yes (every launch) | Same keeper via `container run`/`exec`; `yolo stop` and reaper use `container ls` and keeper start records ([JL-D7](#JL-D7), [JL-D79](#JL-D79)); 5 s listing-lag poll ([JL-D83](#JL-D83)); no `--detach-keys` needed (measured). |
| `seatbelt-yolo-account` / `seatbelt-self` (`macos-user`) | Yes, per workspace when any host-side service is planned | Built ([JL-D86](#JL-D86)–[JL-D89](#JL-D89)): owns host-services dir, fronts, fronted daemons, doorways, launch-owned services; sandbox-account `sudo` steps stay per-session; per-session files isolated by id ([JL-D84](#JL-D84)); three-phase launcher signal arm ([JL-D85](#JL-D85)). |
| `yolo host` | Only when host-side sidecars or ping box are planned ([OQ-JL9](#OQ-JL9)) | Designed, not yet built (waits on [`agent-event-watchers.md`](../design/agent-event-watchers.md)). Bridge, AWS doorway, and Codex adapter stay launch-owned. |

---

## The keeper at macos-user and yolo host

### Keys, locks, and resident host sessions

- **One keeper per key** ([JL-D37](#JL-D37), [JL-D86](#JL-D86)): `<cname>.macos-user`,
  `<cname>.guest`, or `<cname>.host`, each with its own liveness lock, session lock, arrival
  lock (`locks/<key>.arrival`), roster (`owners/<key>.keeper.json`), and log. A key never spans
  two notches so confinement boundaries (such as a ping box, [EW-D8](../design/agent-event-watchers.md#EW-D8))
  are never crossed.
- **Lock ordering at `macos-user`.** The arrival lock and the workspace launch lock are never
  held together across a drain wait; the keeper holds only the arrival lock handed to it until
  ready, and its teardown takes neither. Across any interactive startup `y/N` config-diff approval
  prompt — whether in the early approval path (`beginEarlyConfigApproval`,
  `recheckEarlyConfigApproval` in `earlyconfigapproval.go`), the late fallback in
  `recordEarlyConfigApproval` (`o.earlyApproval == nil`), or sealed `runSealedMacosUser`
  (`checkConfigChanges`) — a launch releases every held workspace lock (`homeLock`, `launchLock`,
  and `locks/<key>.arrival`) without touching `sessionLock`, and re-acquires only the locks held
  before the prompt in launch order (`homeLock` → `launchLock` → `arrival`; [JL-D91](#JL-D91),
  designer decision from an operator request, reversible by the owner; pending build on trunk).
- **Why `yolo host` stays resident when it has a keeper** ([JL-D36](#JL-D36)). Measurements on
  Linux showed that inheriting a `LOCK_SH` fd across `syscall.Exec` miscounts both ways:
  backgrounded children of `sh` or Go programs keep the lock held after the command exits, while
  programs that close inherited descriptors (`ssh`) drop the lock while still running (violating
  [JL-P3](#JL-P3)). Therefore a `yolo host` launch with a keeper stays resident as its agent's
  parent (in `launchservice.RunAgent`'s shape), while one with no keeper keeps `exec`'ing.
- **Home-directory `yolo host` launches** refused by `paths.WorkspaceScopeBreach` get no key
  and no keeper.

### What it owns there and the roster

- **At `macos-user`** ([JL-D38](#JL-D38), [JL-D86](#JL-D86), [JL-D88](#JL-D88)): the keeper
  owns everything outside the sandbox — one host-services dir per key, fronts, fronted daemons,
  credential-view registration, doorways, launch-owned services (adopting their reserved sockets
  via `--reserved-fd` so restarts under [HS-D28](host-notch-services.md#HS-D28) keep
  their addresses), and (once built) host-side sidecars and the ping box. All sessions share the
  keeper's listeners and caller tokens, fixing workspace env-file and `.codex/auth.json`
  clobbering between concurrent sandboxes.
- **What stays per-session at `macos-user`:** everything that needs `sudo` or runs as the
  sandbox account (Seatbelt profile, session env files, bootstrap, provisioning, endpoint file
  ACE grants, guest supervisor, sandboxed command). A keeper has no terminal for `sudo` and
  `sudo` closes fds ≥ 3. Each session records granted endpoint paths in
  `owners/<key>.granted` so joiners skip redundant `chmod +a` calls ([JL-D88](#JL-D88)).
- **At `yolo host`** ([OQ-JL9](#OQ-JL9)): the keeper owns only what a workspace's sessions share
  (sidecars and ping box). The bridge's host half, the AWS doorway
  ([HS-D21](host-notch-services.md#HS-D21)), and the Codex refresh adapter (whose
  machine-wide home keeps [NC-D18](../plans/notch-convergence.md#NC-D18)'s shared token and
  lock) stay each launch's own.
- **The roster and contract version** ([JL-D38](#JL-D38), [JL-D45](#JL-D45)). `owners/<key>.keeper.json`
  (`0600`, `keeperRosterContract = 1`) records the keeper's pid, build stamp, endpoints, doorway
  addresses and caller tokens, and service-down list. A joiner of another build that knows the
  contract version joins and notes the build difference; one that does not is refused naming the
  keeper, live sessions, and `yolo stop`.

### Joining, disclosure, and keeperless launches

- **Arrival before composition** ([JL-D44](#JL-D44), [JL-D86](#JL-D86), [JL-D89](#JL-D89)).
  Under the arrival lock, an arrival probes the liveness lock and session lock:
  - Live keeper → take `LOCK_SH|LOCK_NB` first, then read the roster (so an arrival during a
    drain or reap waits instead of joining dying services, [JL-D89](#JL-D89)), adopt its tokens
    and addresses, and start nothing the keeper holds.
  - Free liveness lock + held session lock → **unkept key**: refused naming live sessions and
    `yolo stop`, never spawning a replacement keeper.
  - Both free → fresh launch (removing any stale dead-keeper records first).
- **Arrival lock across startup config-diff prompts** ([JL-D91](#JL-D91), designer decision from
  an operator request, reversible by the owner; pending build on trunk). Startup prompts run in two
  phases after early config approval ([`early-config-approval.md`](../design/early-config-approval.md#32-the-early-gate-and-its-post-stage-re-check-eca-d2)):
  - *Early approval path (`o.earlyApproval != nil`).* `beginEarlyConfigApproval` (before/after
    `refreshPacks`) and any remote-delta re-ask in `recheckEarlyConfigApproval` (after staging) run
    **before** `arriveMacosUser`, so `locks/<key>.arrival` is not yet held; only `homeLock` (from
    `selectHome`) and/or `launchLock` (from `selectFreshHome` on `--fresh-home`, or legacy-named
    `selectHome`) may be held. Across `y/N`, the prompt guard releases held workspace locks and
    re-acquires only those held before the prompt in launch order (`homeLock` → `launchLock`),
    never prematurely taking `launchLock`. Afterward, `arriveMacosUser` runs normally (observing
    any keeper that started meanwhile), `recheckEarlyConfigApproval` and
    `recordEarlyConfigApproval` enforce workspace config TOCTOU (`gateReadIsLoaded`),
    `sameWorkspaceMounts`, and pack gate signatures before recording, and `--fresh-home` re-checks
    `jailRuns` under the re-acquired `launchLock` before recording or launching.
  - *Late fallback (`o.earlyApproval == nil` in `recordEarlyConfigApproval`) and sealed launches
    (`runSealedMacosUser`).* Only a fresh `macos-user` launch (`m.joined == nil`) holds
    `locks/<key>.arrival` at `recordEarlyConfigApproval`: a joiner (`m.joined != nil`) already
    released `locks/<key>.arrival` (and `homeLock` via `recordKeyedSession`) inside
    `arriveMacosUser`, with any held `sessionLock` preserved untouched (a degraded join with
    `o.sessionLock == nil` warns and still joins), and a sealed `macos-user` launch
    (`runSealedMacosUser`) already called `releaseArrivalLock` before `checkConfigChanges`.
    When an interactive `y/N` prompt runs (`approvalAsked`), the launch releases every held
    workspace lock and re-acquires only those held before the prompt in launch order (`homeLock` →
    `launchLock` → `arrival`), never prematurely taking `launchLock`. Because `Run` already
    composed `launchChannel`, `jailDaemonsFor`, and native mounts before
    `recordEarlyConfigApproval` ([JL-D44](#JL-D44)), post-prompt re-acquisition does **not**
    re-run `arriveMacosUser`, convert the fresh launch into a join, or re-seed a roster. Instead,
    under the re-acquired locks, it re-checks workspace config TOCTOU (`readWorkspaceForGateSeam` +
    `gateReadIsLoaded`), re-probes `probeKeeper` and `tryExclusiveSessionLock` when `arrival` was
    released — refusing cleanly while keeping the recorded approval if a concurrent keeper started,
    or refusing via `refuseUnaskableKey` / `refuseUnkeptKey`, and when still `keeperGone` with the
    exclusive session probe lock held, reaping any stale dead-keeper record (`readKeeperRecord`)
    via `reapKeyRecords` only after `holdLivenessLock` succeeds (releasing it via `releaseLock`
    afterward, matching `arriveMacosUser`) before releasing the session probe lock — and re-checks
    `jailRuns` when `--fresh-home` is set.
- **Missing service on join** ([JL-D39](#JL-D39)). A joiner needing a front, doorway, or service
  the keeper does not run is refused (or continues degraded under `YOLO_ALLOW_ATTACH_SKEW=1`),
  never offered an automatic restart.
- **Disclosures and dry runs** ([JL-D41](#JL-D41), [JL-D89](#JL-D89)). A fresh launch prints
  the pre-spawn keeper line naming the setup (`this workspace's Seatbelt host services`); a
  joiner prints `keeper: joined ...` followed by disclosures marked as held by that keeper. Dry
  runs peek without locking or counting (`peekMacosUserKey`).

#### Launches with nothing long-lived

No keeper is spawned when a launch's plan holds nothing a keeper at its notch owns
([JL-D42](#JL-D42)): at `macos-user`, no front, fronted daemon, doorway, launch-owned service,
sidecar, or ping box; at `yolo host`, no sidecar or ping box. Such a launch takes no session
lock and runs as before (`yolo host` execs or stays resident only for its own services). At
`macos-user`, a keeperless launch still writes a per-session record (`kept: false`) so
`yolo stop` ends every session of the workspace ([JL-D89](#JL-D89)).

### Teardown, signals, and yolo stop

- **Last session streams teardown** ([JL-D40](#JL-D40), [JL-D89](#JL-D89)). Non-last quits print
  one line and return; the last session streams the keeper's teardown (re-checking the liveness
  lock when the session lock looks unheld, because a `macos-user` keeper with no container to
  stop can finish before the last session's first probe).
- **Two observations end the keeper:** lifeline EOF / failed start before ready, or `LOCK_EX` on
  the session lock after ready (plus SIGTERM/SIGINT for orderly shutdown). Before ending or
  reaping, the roster is marked ending ([JL-D89](#JL-D89)).
- **`yolo stop` and per-session records** ([JL-D44](#JL-D44), [JL-D87](#JL-D87),
  [JL-D89](#JL-D89)). Each `macos-user` session holds a flock on
  `locks/<key>.session-records/<pid>.<random>.json` (naming and signalling only — never
  counting). `yolo stop` signals the keeper and every live session's launcher (which forwards
  SIGTERM to its `sudo` child), waits for records to clear, and streams teardown (or reaps an
  unkept key). `--at host` selects the `yolo host` key once built.
- **Three-phase `macos-user` signal arm** ([JL-D85](#JL-D85)). Covers SETUP (ends at next step
  boundary through defers, stops nix, forwards SIGTERM/SIGHUP to foreground child, closes
  pre-ready keeper lifeline), SESSION (`RunAgent` shape: absorbs SIGINT/SIGQUIT, forwards
  SIGTERM/SIGHUP to `sudo`), and TEARDOWN (absorbs signals; uses `sudo -n`).
- **Per-session file isolation** ([JL-D84](#JL-D84)). Every `macos-user` launch mints a 16-hex
  session id for `<cname>.<id>` env files, CA files, and Seatbelt profile, holds an exclusive
  flock in `locks/macos-user-sessions/`, removes all five files on exit, and sweeps dead
  sessions' files on the next launch.

### Named limits and feasibility findings

1. **Inherited flock on `yolo host` exec:** miscounts both ways (background children hold it;
   `ssh` closes it) → resolved by staying resident when a keeper exists ([JL-D36](#JL-D36)).
2. **Keeper cannot run `sudo` at `macos-user`:** no terminal for sudoers timestamp, `sudo`
   closes fds ≥ 3, no `NOPASSWD` rule installed → sandbox-account steps stay per-session;
   joiners are never offered a restart ([JL-D39](#JL-D39), [JL-D44](#JL-D44)).
3. **Workspace env files and `.codex/auth.json` at `macos-user`:** fixed by sharing the keeper's
   listeners and tokens ([JL-D86](#JL-D86)); guest jail daemons remain per-session.
4. **Two-account ping box at `macos-user`:** uses setup's `2770` group-`_yolojail` inheriting-ACE
   shape outside every workspace (unbuilt and unmeasured on a Mac).
5. **No `/proc/self/exe` or systemd on macOS:** build-stamp plan check ([JL-D20](#JL-D20)) and
   `Setsid` alone.
6. **Per-workspace `macos-user` session files race:** fixed by per-session `<cname>.<id>` naming
   and liveness-record sweep ([JL-D84](#JL-D84)).
7. **Home-directory `yolo host` launch:** outside workspace scope → no key, no keeper.
8. **Machine-wide managed Codex home at `yolo host`:** shared across workspaces via
   [NC-D18](../plans/notch-convergence.md#NC-D18) → stays launch-owned ([OQ-JL9](#OQ-JL9)).
9. **Agent-side sidecars at `macos-user`:** would run per-session under the guest supervisor
   where only keepers take [EW-D25](../design/agent-event-watchers.md#EW-D25)'s lock → not
   started there; host-side sidecars run under the keeper.

### Host-service lifetime under the keeper

Under [JL-D43](#JL-D43), [OQ-HS3](host-notch-services.md#11-decision-ledger)'s *"a
host service lives for the launch that starts it"* reads as the **key's life** for everything a
keeper holds (the jail at container backends; one workspace's sessions at `macos-user` or
`yolo host`), and literally as the launch for what a session keeps (sandbox-account processes at
`macos-user`; the bridge, AWS doorway, and Codex adapter at `yolo host`). Nothing outlives the
key's last session, `yolo host apply` still renders no per-launch address, and `yolo host env`
still refuses bridged profiles. [HS-D15](host-notch-services.md#HS-D15)'s doorway
placement is unchanged; at `macos-user` its owner is the keeper.

---

## Unverified and unbuilt

1. **Apple Container reruns (`apple-container.yml`):** Run 37133569003 (2026-10-03, `container`
   1.1.0) confirmed first-session quit, attach/first-session hangup, killed main-process client,
   `container exec` process survival across all 4 signals, and `ctrl-p, ctrl-q` passthrough. Run
   37832291377 (2026-10-08) confirmed the cross-workspace orphan sweep ([JL-D7](#JL-D7), now
   strict). Still owed on the next dispatch: re-checking the killed-keeper arrival refusal
   (`yolo stop` remedy), both stop-says-why runs with [JL-D83](#JL-D83)'s 5 s listing-lag poll
   and its lag measurement, and whether `container run`'s attached client forwards signals.
2. **`macos-user` Mac dispatch (`macos-user.yml`):** `TestMacosUserTwoConcurrentLaunchesOfOneWorkspace`,
   `TestMacosUserSweepsAKilledSessionsFiles`, `TestMacosUserTerminateEndsTheSessionThroughItsTeardown`,
   and a live agent turn from a surviving first sandbox after a second quits.
3. **Real rootless systemd Linux host:** `--rm` removal with a headless exec live at stop,
   keeper transient scope move surviving terminal-app close and ending cleanly at logout
   ([JL-D61](#JL-D61)), and a real pane close under systemd scopes.
4. **Off-Linux keeper child death signal ([JL-D60](#JL-D60)):** on macOS, a `SIGKILL`ed
   keeper's socat forwards and fronted daemons do not receive `Pdeathsig` and need a lifeline or
   equivalent.
5. **`yolo host` keeper half:** [OQ-JL9](#OQ-JL9) is ruled A, so the `yolo host` keeper and
   resident host session ([JL-D36](#JL-D36)) wait only on
   [`agent-event-watchers.md`](../design/agent-event-watchers.md)'s host-side sidecars or ping
   box.
6. **Optional Linux death pipe ([JL-D4](#JL-D4)):** not built; a `SIGKILL`ed session launcher
   drops its lock (so the count is right) while its in-jail agent runs until the jail ends.

---

## Why it's this way

### The container and host couplings that forced the keeper

Before the keeper, six couplings tied a shared jail to its first terminal:

- the first agent was pid 1's child;
- pid-namespace init exit SIGKILLs every exec session;
- the first launcher hosted all loophole fronts, fronted daemons, cgroup delegate, and socat forwards;
- attaches never heal a dead owner;
- `reapOrphanedJails` stopped any container whose owner PID was dead;
- teardown values lived only in the first launcher.

Options O0 (legibility only), O1 (first terminal holds the door — rejected by [OQ-JL1](#OQ-JL1)),
O2 (successor spawned at quit — rejected as a handoff by [JL-P4](#JL-P4) and [JL-D14](#JL-D14)),
O4 (migrate among live launchers), O5 (per-session host services only), O6 (`podman pod`), and
O7 (in-container count — violates [JL-P2](#JL-P2)) were weighed and rejected in favor of **O3:
keeper from the start**.

### Pane-close measurements

Measured 2026-09-29 in nested rootful podman 5.8.7 under a Python pty sending herdr's pane-close
sequence (SIGHUP, SIGTERM +250 ms, SIGKILL +250 ms):

- A `Setsid` child survived every pane close; a plain child died.
- An attached `podman run -it` in the pane forwarded signals into pid 1 and stopped the
  container; `--sig-proxy=false` or running pid 1 outside the pane left the container untouched.
- Killing a `podman exec` client left its in-jail process running headless under conmon; one
  exec round trip (`/bin/true`) measured 56–71 ms, fitting inside herdr's ~500 ms SIGKILL
  budget for the session-hangup exec.

### Decision ledger

The first six rows and [OQ-JL10](#OQ-JL10) record maintainer rulings (quoting him verbatim); the
rest are implementation decisions under those principles (and [JL-D90](#JL-D90)'s starting-tab
half is a designer decision reversible by the owner).

| ID | Decision | Date | Built |
| :--- | :--- | :--- | :--- |
| <a id="OQ-JL1"></a>[OQ-JL1](#OQ-JL1) | **Directed by the maintainer: a small background process owns a shared jail, and the first terminal never waits for the others.** *"I don't want a solution where the first terminal waits. The idea is to get my terminal back and reuse it. … I think it is going to have to be some sort of small background process. But then it needs to know how to end itself as well."* Rejects holding the first terminal open and migrating ownership. | 2026-09-29 | ✅ container keeper |
| <a id="OQ-JL5"></a>[OQ-JL5](#OQ-JL5) | **Maintainer ruling:** A, if supportable: a keeper at every notch that starts a long-lived host service or sidecar, `yolo host` and `macos-user` included, with no backend carved out and any feasibility problem named rather than turned into an exception. *"I think they have to get a keeper if that's something that we can support because otherwise we're just going to be right back at the same issue … if you can re-enter … you're just gonna have all the same problems."* Replaces [EW-D19](../design/agent-event-watchers.md#EW-D19) with [EW-D25](../design/agent-event-watchers.md#EW-D25). | 2026-09-29 | ✅ at `macos-user` ([JL-D86](#JL-D86)); designed, waiting on sidecars at `yolo host` |
| <a id="OQ-JL6"></a>[OQ-JL6](#OQ-JL6) | **Maintainer ruling:** A; no linger. *"As soon as the last one exits, the jail shuts down. So no, with one tab there is no way to re-enter the same jail."* A lone tab's agent switch is a fresh launch; a bare `yolo` shell switches agents with no teardown ([JL-D11](#JL-D11), [JL-D12](#JL-D12)). | 2026-09-29 | ✅ as ledgered |
| <a id="OQ-JL7"></a>[OQ-JL7](#OQ-JL7) | **Maintainer ruling:** A (*"93A."*). A killed keeper leaves its sessions running without host services, each told when it ends; a new arrival is refused naming the live sessions and `yolo stop`; the container (or key) is reaped once they leave. | 2026-09-29 | ✅ `refuseUnkeptJail`, `endSession` unkept reap, `FinishStop` |
| <a id="OQ-JL8"></a>[OQ-JL8](#OQ-JL8) | **Maintainer ruling:** A (*"94A."*). A session's agent ends with its pane (its launcher hangs up its own in-jail processes before exiting); the other sessions and the jail carry on. | 2026-09-29 | ✅ attach ([JL-D51](#JL-D51), [JL-D52](#JL-D52)) and first session ([JL-D58](#JL-D58)) |
| <a id="OQ-JL9"></a>[OQ-JL9](#OQ-JL9) | **Maintainer ruling:** A. *"The keeper holds what a workspace's sessions share, at the scope they share it; the bridge is shared by no one, and the Codex home is shared by the whole machine, where NC-D18 already counts it."* At `yolo host`, the bridge's host half, AWS doorway ([HS-D21](host-notch-services.md#HS-D21)), and Codex refresh adapter stay each launch's own, keeping [NC-D18](../plans/notch-convergence.md#NC-D18)'s machine-wide token and lock. | 2026-10-10 | ✅ as today: launch-owned |
| <a id="JL-D1"></a>JL-D1 | *Implementation decision.* **pid 1 is a hold process, and every session enters by exec.** | 2026-09-29 | ✅ `entrypoint.holdJail`, `run.startJailMain`, `run.firstSessionExecCmd` |
| <a id="JL-D2"></a>JL-D2 | *Implementation decision.* **The count is a host-only kernel lock**, one shared file per container name taken under the launch lock; `ExecIDs` is display-only ([JL-P2](#JL-P2)). | 2026-09-29 | ✅ `internal/cli/run/sessionlock.go` |
| <a id="JL-D3"></a>JL-D3 | *Implementation decision.* **An unopenable lock means "sessions remain"**; the keeper waits only for the container's own end ([JL-P3](#JL-P3)). | 2026-09-29 | ✅ `keeper.watchSessions` |
| <a id="JL-D4"></a>JL-D4 | *Implementation decision.* **A session's signal arm ends only its own session** (never `stopJail`) and sends SIGHUP to its in-jail process tree ([OQ-JL8](#OQ-JL8)); optional Linux death pipe not built. | 2026-09-29 | ✅ [JL-D52](#JL-D52), [JL-D58](#JL-D58) |
| <a id="JL-D5"></a>JL-D5 | *Implementation decision.* **The keeper is started at the fresh launch from `/proc/self/exe` on Linux** (the pinned yolo inode, [PH-D5](pinned-host-helpers.md#why-its-this-way)), detached, moving itself into a transient systemd scope via D-Bus; its own later self-execs also use `/proc/self/exe`. Off Linux, [JL-D20](#JL-D20)'s build stamp closes the skew window. | 2026-09-29 | partial ✅ `realSpawnKeeper`, `selfExecArgv`, `moveKeeperIntoScope` (unmeasured on systemd host) |
| <a id="JL-D6"></a>JL-D6 | *Implementation decision.* **Disclosures stay in the fresh launch, in the terminal, before any spawn** ([OQ-RO3](report-tiers.md#why-its-this-way)). | 2026-09-29 | ✅ `discloseLoopholes` before `startKeeper` |
| <a id="JL-D7"></a>JL-D7 | *Implementation decision.* **The orphan reaper reaps a jail only when its owner is dead and it holds both liveness and session locks `LOCK_EX\|LOCK_NB`**, covering Apple Container's keeper-era jails too; pre-feature jails fall back to owner-PID. | 2026-09-29 | ✅ `reapOrphanedJails` (AC sweep HOLDS, strict) |
| <a id="JL-D8"></a>JL-D8 | *Withdrawn* — escalated to [OQ-JL5](#OQ-JL5). | 2026-09-29 | — |
| <a id="JL-D9"></a>JL-D9 | *Implementation decision.* **After its stop, the keeper confirms the container is gone and removes a stopped leftover** (never a running one); refined by [JL-D82](#JL-D82). | 2026-09-29 | ✅ `keeper.confirmGone` |
| <a id="JL-D10"></a>JL-D10 | *Implementation decision.* **The housekeeping slot stays in the foreground launch** ([OQ-BF5](disk-footprint.md#why-its-this-way)). | 2026-09-29 | ✅ `runHousekeeping` at keeper running event |
| <a id="JL-D11"></a>JL-D11 | *Implementation decision.* **The last session waits for the keeper's teardown and streams it** from the keeper log until the liveness lock frees (bounded, [JL-D34](#JL-D34)), preserving E3 ordering and [OQ-RO3](report-tiers.md#why-its-this-way). | 2026-09-29 | ✅ `endSession`, `streamKeeperTeardown` |
| <a id="JL-D12"></a>JL-D12 | *Implementation decision.* **An arrival during a drain releases the launch lock, waits for the drain, then launches fresh. No grace window.** | 2026-09-29 | ✅ `awaitPreviousKeeper` |
| <a id="JL-D13"></a>JL-D13 | *Implementation decision* ([OQ-JL7](#OQ-JL7) A). **An arrival at an unkept jail (or unkept key) is refused**, naming the live session count and `yolo stop`. Replaced [JL-D48](#JL-D48). | 2026-09-29 | ✅ `refuseUnkeptJail` |
| <a id="JL-D14"></a>JL-D14 | *Implementation decision* ([OQ-JL1](#OQ-JL1)). **Keeper started with the jail (O3), not a successor spawned at quit (O2)** ([JL-P4](#JL-P4)). | 2026-09-29 | ✅ container keeper |
| <a id="JL-D15"></a>JL-D15 | *Implementation decision.* **No runtime client sits in a pane; keeper runs an attached non-tty client with `--sig-proxy=false`**; hold ignores SIGHUP/SIGINT via `signal.Notify` and exits on SIGTERM; refused-boot hold unchanged. | 2026-09-29 | ✅ `entrypoint.holdUntil`, `startJailMain` |
| <a id="JL-D16"></a>JL-D16 | *Implementation decision.* **The first session is an exec, counted before the keeper exists.** | 2026-09-29 | ✅ `holdSessionLock` before `startKeeper` |
| <a id="JL-D17"></a>JL-D17 | *Implementation decision.* **The keeper ends on three observations only** (pre-ready failure/lifeline EOF, `LOCK_EX` on session lock, or confirmed container end); never on a timer; never waits on its runtime client once container is gone. | 2026-09-29 | ✅ `keeper.run`, `beforeReady`, `watchContainer`, `finish` |
| <a id="JL-D18"></a>JL-D18 | *Implementation decision.* **A free liveness lock is the evidence a keeper is dead, and a dead keeper is never restarted or replaced** ([OQ-JL7](#OQ-JL7)); owner-PID file still names the keeper for older reapers. | 2026-09-29 | ✅ `holdLivenessLock`, `probeKeeper` |
| <a id="JL-D19"></a>JL-D19 | *Implementation decision.* **The keeper's output is never only in a file:** piped until ready, logged in host-only state and mirrored into `launch.log` via `paths.OpenWorkspaceStateFile` after, printed on session quits and arrivals ([JL-D71](#JL-D71)). | 2026-09-29 | ✅ `keeperSink`, `printKeeperRecords`, `keeperwatch.go` |
| <a id="JL-D20"></a>JL-D20 | *Implementation decision.* **One `0600` plan file read once and removed; keeper runs exactly that plan** and refuses build-stamp or daemon mismatches. | 2026-09-29 | ✅ `keeperplan.go`, `checkPlan` |
| <a id="JL-D21"></a>JL-D21 | *Implementation decision.* **The keeper is disclosed at every fresh launch before spawn**, naming what it holds, lifetime, and log, followed by its pid once started. | 2026-09-29 | ✅ `keeperLine`, relayed `keeper: started, pid N` |
| <a id="JL-D22"></a>JL-D22 | *Implementation decision.* **Re-entering and changing agents is an ordinary attach, with no new verb.** | 2026-09-29 | ✅ `attachExisting` |
| <a id="JL-D23"></a>JL-D23 | *Implementation decision.* **The keeper cleans up only what its own jail made**; it never sweeps other jails. | 2026-09-29 | ✅ guarded teardown chain |
| <a id="JL-D24"></a>JL-D24 | *Implementation decision.* **The keeper ignores SIGHUP and ends the jail in order on SIGTERM or SIGINT.** | 2026-09-29 | ✅ `keeper.run` signal branch |
| <a id="JL-D25"></a>JL-D25 | *Implementation decision.* **`yolo stop` waits for and streams the keeper's teardown** (or reaps an unkept jail itself, [JL-D30](#JL-D30)), bounded by [JL-D34](#JL-D34). | 2026-09-29 | ✅ `FinishStop` |
| <a id="JL-D26"></a>JL-D26 | *Implementation decision.* **An attach-skew restart waits for the old keeper's liveness lock while holding the launch lock** before spawning a new keeper. | 2026-09-29 | ✅ `restartJailForAttach` |
| <a id="JL-D27"></a>JL-D27 | *Implementation decision.* **Every podman `run` and `exec` into a jail passes `--detach-keys=""`**; Apple Container gets no flag unless a detach sequence exists (measured: none). | 2026-09-29 | ✅ `runtime.DetachKeysArgs` ([JL-D54](#JL-D54)) |
| <a id="JL-D28"></a>JL-D28 | *Implementation decision.* **One keeper per container name at every instant:** (1) fresh launches probe liveness lock and wait without launch lock if draining, (2) keeper holds `LOCK_EX` from drain to exit, (3) lock files are never unlinked/renamed over, (4) path-keyed records are removed only while naming this keeper. | 2026-09-29 | ✅ arrival loop, `keeper.finish`, `clearOwnerPIDIf`, `removeKeeperRecord` |
| <a id="JL-D29"></a>JL-D29 | *Implementation decision.* **Keeper descriptors and writers are explicit:** stdio `/dev/null`, `CloseOnExec` on all `ExtraFiles`, `signal.Notify` for `SIGPIPE`/`SIGHUP`, one switchable writer, child death detected via `cmd.Wait`. | 2026-09-29 | ✅ `KeeperMain`, `keeperSink` |
| <a id="JL-D30"></a>JL-D30 | *Implementation decision* ([OQ-JL7](#OQ-JL7) A). **An unkept jail (or unkept key) is reaped by its last session on quit and by `yolo stop`**, using the keeper's start record / roster, on every backend. | 2026-09-29 | ✅ `reapUnkeptJail`, `FinishStop`, `reapStoppedKey` |
| <a id="JL-D31"></a>JL-D31 | *Implementation decision.* **The fresh launch hands its workspace launch lock fd to the keeper** (closing its own copy without `LOCK_UN`); the keeper unlocks once running or before unwind. | 2026-09-29 | ✅ `startKeeper`, `workspaceLock.handOff`, `releaseLaunchLock` |
| <a id="JL-D32"></a>JL-D32 | *Implementation decision.* **Every child the keeper starts ends without it**; `/tmp/yolo-fwd-<cname>` is cleared before starting forwards; systemd scope recorded for unkept reap. | 2026-09-29 | partial ✅ Linux `Pdeathsig` ([JL-D60](#JL-D60)); not built off Linux |
| <a id="JL-D33"></a>JL-D33 | *Implementation decision.* **Provisioning records its outcome (*done*/*refused*; free lock = *abandoned*)**; waiting sessions act on the outcome, never a done marker, bounded without holding the launch lock. | 2026-09-29 | ✅ `entrypoint.sessionGate` |
| <a id="JL-D34"></a>JL-D34 | *Implementation decision.* **Every wait on a keeper and every runtime call in the keeper is bounded**; timeouts print keeper pid, log, and state. | 2026-09-29 | ✅ bounds set in [JL-D63](#JL-D63) |
| <a id="JL-D35"></a>JL-D35 | *Implementation decision.* **The keeper takes its own embedded pack-tree lease and resolves packs from the staged pack tree**, never from the fresh launch's per-process trees. | 2026-09-29 | ✅ `checkPlan`, `loadPackTree`, `adoptPackRecords`, `keeperPackTree.verified` (a matching tree digest answers only when the keeper's own declarations give the plan's modules and declare no supersession; otherwise the full read) |
| <a id="JL-D36"></a>JL-D36 | *Implementation decision* ([OQ-JL5](#OQ-JL5)). **A `yolo host` launch with a keeper stays resident as its session** (`launchservice.RunAgent` shape) because inherited flocks miscount both ways; one with no keeper keeps `exec`'ing. | 2026-09-29 | — waits on `agent-event-watchers.md` |
| <a id="JL-D37"></a>JL-D37 | *Implementation decision.* **One keeper per key, one key per workspace per notch** (`<cname>` for containers; `<cname>.macos-user`, `<cname>.guest`, `<cname>.host`); keys never span notches; `WorkspaceScopeBreach` dirs get no key. | 2026-09-29 | ✅ at `macos-user` ([JL-D86](#JL-D86)) |
| <a id="JL-D38"></a>JL-D38 | *Implementation decision.* **At `macos-user` the keeper holds everything outside the sandbox** (one host-services dir, fronts, fronted daemons, credential view, doorways, launch-owned services with [HS-D28](host-notch-services.md#HS-D28) supervision, sidecars/box); sandbox-account `sudo` steps stay per-session; keeper writes `0600` roster. | 2026-09-29 | ✅ at `macos-user` less sidecars/box ([JL-D86](#JL-D86), [JL-D88](#JL-D88)) |
| <a id="JL-D39"></a>JL-D39 | *Implementation decision.* **A joining launch counts itself, reads the roster, and starts nothing the keeper holds**; missing services take refusal or `YOLO_ALLOW_ATTACH_SKEW=1`, never automatic restart. | 2026-09-29 | ✅ `arriveMacosUser`, `seedFromRoster`, `joinMacosUserKeeper` |
| <a id="JL-D40"></a>JL-D40 | *Implementation decision.* **At every notch the last session streams the keeper's teardown**; keeper ends on lifeline/start failure before ready or `LOCK_EX` after; `macos-user` session launcher gets `RunAgent` signal handling. | 2026-09-29 | ✅ `macosuserarm.go` ([JL-D85](#JL-D85)), `endMacosUserSession` ([JL-D86](#JL-D86)) |
| <a id="JL-D41"></a>JL-D41 | *Implementation decision.* **Fresh `macos-user`/`yolo host` launches disclose the keeper naming the setup; joiners print `keeper: joined ...` plus held disclosures.** | 2026-09-29 | ✅ `macosUserKeeperLine`, `joinedKeeperLine` ([JL-D86](#JL-D86), [JL-D89](#JL-D89)) |
| <a id="JL-D42"></a>JL-D42 | *Implementation decision.* **No keeper is spawned when a launch's plan holds nothing a keeper at its notch owns**; runs as before without session lock. | 2026-09-29 | ✅ `macosUserKeeps` ([JL-D86](#JL-D86)) |
| <a id="JL-D43"></a>JL-D43 | *Implementation decision.* **[OQ-HS3](host-notch-services.md#11-decision-ledger)'s "launch" is the key's life for what a keeper holds, and the launch itself for what a session keeps**; [HS-D15](host-notch-services.md#HS-D15) reads the same way. | 2026-09-29 | ✅ as ledgered |
| <a id="JL-D44"></a>JL-D44 | *Implementation decision* ([OQ-JL7](#OQ-JL7) at `macos-user`/`yolo host`). **Unkept keys refuse arrivals naming live sessions and `yolo stop`; `yolo stop` ends keeper and live sessions via per-session records** (`--at host` for host notch). | 2026-09-29 | ✅ at `macos-user` (`StopMacosUser`, [JL-D86](#JL-D86), [JL-D87](#JL-D87), [JL-D89](#JL-D89)) |
| <a id="JL-D45"></a>JL-D45 | *Implementation decision.* **Roster carries a contract version** (`keeperRosterContract = 1`); joiners refuse unknown versions naming `yolo stop`. | 2026-09-29 | ✅ `keeperstate.go` ([JL-D86](#JL-D86)) |
| <a id="JL-D46"></a>JL-D46 | *Retired step-2 transition decision* (hold followed first session until keeper landed). | 2026-09-29 | retired at step 3 |
| <a id="JL-D47"></a>JL-D47 | *Implementation decision.* **pid 1 reports boot done via `BootReadyLine` on stderr and `/run/yolo/main/boot`; `boot.log` stays pid 1's and session passes write `boot.session.log`.** | 2026-09-29 | ✅ `entrypoint.BootReadyLine`, `run.readyRelay`, `entrypoint.attachPassLog` |
| <a id="JL-D48"></a>JL-D48 | *Retired step-2 transition decision* (`noteGoneOwner` replaced by [JL-D13](#JL-D13)'s refusal). | 2026-09-29 | retired at step 3 |
| <a id="JL-D49"></a>JL-D49 | *Superseded step-2 decision* (single fresh-launch signal arm; replaced by [JL-D58](#JL-D58)'s retargeted arm). | 2026-09-29 | superseded by [JL-D58](#JL-D58) |
| <a id="JL-D50"></a>JL-D50 | *Implementation decision.* **Hold exits 143 on SIGTERM**; first session returns 143 on recorded stop (carried into step 3 by [JL-D59](#JL-D59)). | 2026-09-29 | ✅ `holdExitStatus`, [JL-D59](#JL-D59) |
| <a id="JL-D51"></a>JL-D51 | *Implementation decision* ([OQ-JL8](#OQ-JL8)). **Session hangup sends SIGHUP then SIGCONT to the session's own process tree and session members, never pid 1, with no SIGKILL.** | 2026-09-30 | ✅ `entrypoint.hangupTargets`, `entrypoint.hangUpSession` |
| <a id="JL-D52"></a>JL-D52 | *Implementation decision* ([JL-D4](#JL-D4)). **Attach names its session via `YOLO_SESSION_ID` (gated on `session-hangup` contract tag) and runs `--yolo-hangup-session <id>` (2 s bound) on its signal arm.** | 2026-09-30 | ✅ `attachSessionID`, `attachSignalArm`, `entrypoint.registerSession` |
| <a id="JL-D53"></a>JL-D53 | *Implementation decision.* **Every yolo stop writes a host-only stop record (`owners/<cname>.stopped`) before stopping, and sessions whose jail ended print it** (or note nothing recorded why); skips macOS OOM hint on recorded stops. | 2026-09-30 | ✅ `recordJailStop`, `whyTheJailEnded`, `reportJailEnded` |
| <a id="JL-D54"></a>JL-D54 | *Implementation decision* ([JL-D27](#JL-D27)). **Every podman `run`/`exec` argv for a jail calls `runtime.DetachKeysArgs`**, enforced by a source-sweep test. | 2026-09-30 | ✅ `TestEveryRunAndExecIntoAJailTurnsOffTheDetachSequence` |
| <a id="JL-D55"></a>JL-D55 | *Implementation decision.* **Keeper host state layout:** `locks/<cname>.keeper`, `owners/<cname>.keeper.json` (`0600`), `logs/jail-keeper-<cname>.log` (`0600`), and one-shot `0600` `--plan` in `0700` temp dir. | 2026-09-30 | ✅ `keeperstate.go`, `keeperplan.go` |
| <a id="JL-D56"></a>JL-D56 | *Implementation decision.* **Progress pipe uses tagged length-prefixed frames** (keeper stdio, pid-1 stdio, 4 lifecycle moments); ready ends the pipe. | 2026-09-30 | ✅ `keeperframe.go` |
| <a id="JL-D57"></a>JL-D57 | *Implementation decision.* **Quitting session probes the session lock after releasing its own** (up to 2 s; refined by [JL-D70](#JL-D70) and [JL-D89](#JL-D89)). | 2026-09-30 | ✅ `probeAfterQuit`, `endSession` |
| <a id="JL-D58"></a>JL-D58 | *Implementation decision* (replaces [JL-D49](#JL-D49)). **Fresh launch uses one `launchSignalArm` retargeted at ready** from pre-ready teardown to session hangup. | 2026-09-30 | ✅ `launchSignalArm.retarget`, `keeperPreReadyTeardown` |
| <a id="JL-D59"></a>JL-D59 | *Implementation decision* (carries [JL-D50](#JL-D50)). **Fresh launch's first session returns 143 when a stop record explains the jail's end, and its exec's code otherwise.** | 2026-09-30 | ✅ `endSession` |
| <a id="JL-D60"></a>JL-D60 | *Implementation decision* ([JL-D32](#JL-D32)). **On Linux, keeper children (socat, fronted daemons) get `Pdeathsig = SIGTERM`**; socat stays; off-Linux death signal owed. | 2026-09-30 | ✅ Linux (`setChildDeathSignal`); owed off Linux |
| <a id="JL-D61"></a>JL-D61 | *Implementation decision* ([JL-D5](#JL-D5)). **Scope move calls `busctl --user` `StartTransientUnit` (5 s bound)** with no vendored D-Bus library; falls back to `Setsid` alone. | 2026-09-30 | ✅ `moveKeeperIntoScope` (unmeasured on systemd host) |
| <a id="JL-D62"></a>JL-D62 | *Implementation decision.* **Window A and linger probe move to the keeper**; chain never waits on runtime client after container is gone (`shutdown.window_a_cut.keeper`). | 2026-09-30 | ✅ `keeper.awaitRunning`, `keeper.finish` |
| <a id="JL-D63"></a>JL-D63 | *Implementation decision* ([JL-D34](#JL-D34)). **Keeper wait bounds:** 2 min on keeper end, 2 s quit probe, 30 s sessions drain after external stop, 20 s pre-ready unwind relay, 30 s running wait; `stopLoopholes` probe uses `trackingProbeTimeout`. | 2026-09-30 | ✅ `keeperstate.go`, `keeper.go`, `keeperspawn.go` |
| <a id="JL-D64"></a>JL-D64 | *Implementation decision.* **Main-process client exit ends the jail only after a bounded probe confirms the container is not running**; otherwise keeper stays up and polls every 5 s. | 2026-09-30 | ✅ `keeper.watchContainer`, `keeper.awaitNotRunning` |
| <a id="JL-D65"></a>JL-D65 | *Implementation decision.* **A container the keeper cannot confirm gone after stop is left UNKEPT** (owner-PID and start record preserved), never unowned. | 2026-09-30 | ✅ `keeper.endJail`, `keeper.confirmGone`, `keeper.finish` |
| <a id="JL-D66"></a>JL-D66 | *Implementation decision.* **New keeper waits up to 2 s for its liveness lock and truncates its log only after holding it.** | 2026-09-30 | ✅ `awaitLivenessLock`, `keeper.run` |
| <a id="JL-D67"></a>JL-D67 | *Implementation decision.* **Pre-ready client exit probes the runtime and stops a still-running container before teardown.** | 2026-09-30 | ✅ `keeper.beforeReady` |
| <a id="JL-D68"></a>JL-D68 | *Implementation decision.* **Keeper checks the disclosed plan both ways** (refuses services it would not start and services the plan omitted). | 2026-09-30 | ✅ `keeper.checkPlan` |
| <a id="JL-D69"></a>JL-D69 | *Implementation decision* ([JL-P3](#JL-P3)). **An uncounted fresh launch sets `keeperPlan.Uncounted` so the keeper never drains on count**; uncounted attaches are warned. | 2026-09-30 | ✅ `keeperPlan.Uncounted`, `keeper.watchSessions` |
| <a id="JL-D70"></a>JL-D70 | *Implementation decision* (corrects [JL-D57](#JL-D57)). **A failed `LOCK_EX\|LOCK_NB` after a succeeded `LOCK_SH\|LOCK_NB` is settled by a second `LOCK_SH\|LOCK_NB`** to distinguish another session from an overtaking keeper drain. | 2026-09-30 | ✅ `readSessionLockHolder` |
| <a id="JL-D71"></a>JL-D71 | *Implementation decision* ([JL-D19](#JL-D19)). **Keeper watches every host service it runs** (excluding host-wide daemons and clean-exiting daemonizing wrappers) and records unexpected ends in its log and start record `down` list. | 2026-10-01 | ✅ `keeperwatch.go`, `noteServicesDown` |
| <a id="JL-D72"></a>JL-D72 | *Implementation decision.* **Apple Container keeper lifecycle and measurements run as experiments in `apple-container.yml`**, promoted to strict once a run records `HOLDS`. | 2026-10-01 | ✅ `integration/applecontainerkeeper_test.go` (sweep strict since run 37832291377) |
| <a id="JL-D73"></a>JL-D73 | *Implementation decision.* **Pre-ready launch death starts no container if not yet started, or waits up to 30 s for start to settle and keeps the launch lock through the stop.** | 2026-10-01 | ✅ `endedBeforeTheContainer`, `awaitStartSettled`, `keepLaunchLockThroughTheStop` |
| <a id="JL-D74"></a>JL-D74 | *Implementation decision* (corrects [JL-D58](#JL-D58)). **Pre-ready teardown releases the session lock so a signal in the ready window drains promptly or leaves the jail up for other sessions without waiting 20 s.** | 2026-10-01 | ✅ `keeperPreReadyTeardown`, `awaitKeeperUnwind` |
| <a id="JL-D75"></a>JL-D75 | *Implementation decision.* **Launch guard cleans up staged pack tree/skeleton/records on signals before the keeper exists; only the innermost signal arm acts** (`armstack.go`). | 2026-10-01 | ✅ `launchguard.go`, `armstack.go` |
| <a id="JL-D76"></a>JL-D76 | *Implementation decision.* **A session ended by SIGINT or SIGTERM prints the stays-up line (without a count) when other sessions remain** (between terminal mode restore and jail indicator restore); SIGHUP stays silent. | 2026-10-02 | ✅ `noteJailStaysUpOnSignal`, `endingOnAHangup` |
| <a id="JL-D77"></a>JL-D77 | *Implementation decision.* **Hangup writes a `.hungup` mark before reading the session record, and a session seeing the mark exits 129 without beginning.** | 2026-10-02 | ✅ `hangupMark`, `registerSession`, `enterSession` |
| <a id="JL-D78"></a>JL-D78 | *Implementation decision* (corrects [JL-D19](#JL-D19)). **Ready frame carries the keeper log's byte offset under the output lock, and the first session's quit replays from there.** | 2026-10-02 | ✅ `keeperSink.sayReady`, `sessionLogFrom` |
| <a id="JL-D79"></a>JL-D79 | *Implementation decision* ([JL-D25](#JL-D25)). **`yolo stop` queries the runtime recorded in the keeper's start record first and probes Apple Container with `container ls`.** | 2026-10-02 | ✅ `stop.go`, `run.LaunchedRuntime` |
| <a id="JL-D80"></a>JL-D80 | *Implementation decision* ([JL-D33](#JL-D33), [JL-D77](#JL-D77)). **A first session hung up before naming itself records provisioning abandoned at once** so waiters do not wait out `claimWaitLimit` (2 min). | 2026-10-03 | ✅ `abandonUnbegunProvisioning` |
| <a id="JL-D81"></a>JL-D81 | *Implementation decision* (corrects [JL-D76](#JL-D76)). **Signal teardown probes the session lock once** (no 2 s `quitProbeWait`). | 2026-10-03 | ✅ `probeAfterQuitWithin` |
| <a id="JL-D82"></a>JL-D82 | *Implementation decision* (corrects [JL-D9](#JL-D9)). **Keeper immediately force-removes a stopped container left behind by `--rm`** (once, judged by the existence probe). | 2026-10-03 | ✅ `forceRemoveStoppedContainer` |
| <a id="JL-D83"></a>JL-D83 | *Implementation decision* (corrects [JL-D53](#JL-D53) on Apple Container). **On Apple Container, `jailGoneAfterItsEnd` re-polls `container ls` every 100 ms for up to 5 s** to absorb listing lag after a stop. | 2026-10-03 | ✅ `stopreason.go` (unmeasured on Mac) |
| <a id="JL-D84"></a>JL-D84 | *Implementation decision.* **Each `macos-user` session isolates its root-owned files by a 16-hex id (`<cname>.<id>`) with a host-side flock record, swept by the next launch on crash.** | 2026-10-04 | ✅ `internal/macosuser/sessionfiles.go` (unmeasured on Mac) |
| <a id="JL-D85"></a>JL-D85 | *Implementation decision.* **Three-phase `macos-user` launcher signal arm** (SETUP, SESSION, TEARDOWN) with `sudo -n` cleanup on signal. | 2026-10-05 | ✅ `macosuserarm.go` (unmeasured on Mac) |
| <a id="JL-D86"></a>JL-D86 | *Implementation decision.* **One keeper per `macos-user` key (`<cname>.macos-user` / `<cname>.guest`)** arrived before channel composition, holding all host-side services, doorways, and fronts for every session of the workspace. | 2026-10-05 | ✅ `holdKey`, `arriveMacosUser`, `StopMacosUser` (unmeasured on Mac) |
| <a id="JL-D87"></a>JL-D87 | *Implementation decision* (amends [JL-D44](#JL-D44)). **Per-session `macos-user` records use a held flock (`locks/<key>.session-records/<pid>.<random>.json`)** for liveness rather than pid start time. | 2026-10-05 | ✅ `openKeyedSessionRecord`, `liveKeyedSessions` |
| <a id="JL-D88"></a>JL-D88 | *Implementation decision.* **Doorway and launch-owned service reserved sockets cross to the keeper via `--reserved-fd` and `launchservice.AdoptReserved`; sessions record granted endpoint paths in `owners/<key>.granted` so joiners skip redundant `chmod +a`.** | 2026-10-05 | ✅ `adoptReservedFor`, `macosUserGrants`, `internal/launchservice/reserve.go` |
| <a id="JL-D89"></a>JL-D89 | *Implementation decision.* **Six `macos-user` keeper corrections:** (1) re-check liveness lock on empty session probe, (2) mark roster ending on reap and count arrival before reading roster, (3) record keeperless sessions for `yolo stop`, (4) lockless dry-run peek, (5) `Seatbelt` keeper line wording (`b1daae49e`), (6) next-step refusal on unreadable roster. | 2026-10-05 | ✅ `keeperstate.go`, `keeperspawn.go`, `macosuserkeeperedges_test.go` |
| <a id="JL-D90"></a><a id="OQ-JL10"></a>**JL-D90 ([OQ-JL10](#OQ-JL10))** | **Maintainer ruling (2026-10-10) for a later session:** *"if you have a jail running and you start starting up another agent in that jail and then control C it, just that new agent should be gone. The original should be untouched."* **Designer decision (2026-12-02, reversible by the owner) for the starting-tab case: Option (a) — finish starting the jail for the waiting tab(s).** After launch-lock release at `awaitRunning`, `lifelineGone` probes `LOCK_EX\|LOCK_NB`: if another tab holds the session lock (or unopenable per [JL-P3](#JL-P3)), the keeper continues booting, watches sessions once during `beforeReady`, and runs `yolo-entrypoint --yolo-abandon-provisioning` (5 s bound) at ready; `keeperPreReadyTeardown` drops the session lock before closing the lifeline and returns promptly with the stays-up line (except on SIGHUP). | 2026-10-10 · 2026-12-02 | ✅ `keeper.go`, `keeperspawn.go`, `internal/entrypoint/jailmain.go`, `keeperstartingtab_test.go`, `integration/keeperstartingtab_test.go` |
| <a id="JL-D91"></a>JL-D91 | *Designer decision from an operator request (reversible by the owner).* **Startup `macos-user` launches release held workspace locks (`homeLock`, `launchLock`, `locks/<key>.arrival`) across every interactive `y/N` config-diff prompt (`beginEarlyConfigApproval`, `recheckEarlyConfigApproval`, late-fallback `recordEarlyConfigApproval` when `o.earlyApproval == nil`, and sealed `runSealedMacosUser`) and restore only previously held locks in launch order (`homeLock` → `launchLock` → `arrival`), never prematurely taking `launchLock`.** On the early approval path (`o.earlyApproval != nil`), prompts precede `arriveMacosUser` (so `arrival` is not yet held), `recheckEarlyConfigApproval` / `recordEarlyConfigApproval` enforce TOCTOU (`gateReadIsLoaded`), `sameWorkspaceMounts`, and pack gate signatures before recording, and `--fresh-home` re-checks `jailRuns` under the re-acquired `launchLock`. On the late fallback path (`o.earlyApproval == nil` at `recordEarlyConfigApproval`), post-prompt re-acquisition re-verifies fresh-launch state rather than re-running `arriveMacosUser` or re-seeding a roster: joiners (`m.joined != nil`) already released `arrival` and `homeLock` in `arriveMacosUser` and preserve any held `sessionLock` (if non-nil); sealed `macos-user` launches release `arrival` before `checkConfigChanges`. When `approvalAsked` is true on the late fallback or sealed path, post-prompt re-checks verify workspace config TOCTOU (`readWorkspaceForGateSeam` + `gateReadIsLoaded`), re-probe `probeKeeper` + `tryExclusiveSessionLock` when `arrival` was released (refusing cleanly while keeping the recorded approval on a concurrent keeper, or via `refuseUnaskableKey` / `refuseUnkeptKey`, and reaping any stale dead-keeper record via `reapKeyRecords` only under `holdLivenessLock` + `releaseLock` before releasing the session probe lock when still `keeperGone`), and re-check `jailRuns` on `--fresh-home`. | 2026-12-19 · 2026-12-20 | pending build (`earlyconfigapproval.go`, `liveapply.go`, `run.go`, `seal.go`) |
