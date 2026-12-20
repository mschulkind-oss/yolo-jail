---
title: "Host-side daemon ownership: one daemon per jail"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: d6e0b8df6
covers:
  - internal/cli/run/hostdaemonperjail.go
  - internal/cli/run/hostdaemonsupervise.go
  - internal/cli/run/claudelogincatchup.go
  - internal/cli/run/brokercerts.go
  - internal/cli/run/bedrockmodels.go
  - internal/cli/run/launchcheck.go
  - internal/cli/run/servicessession.go
  - internal/cli/run/keeper.go
  - internal/cli/run/loopholesruntime.go
  - internal/cli/hostclaudeview.go
  - internal/broker/brokercmd.go
  - internal/broker/hostdaemons.go
  - internal/broker/brokerlifecycle.go
  - internal/broker/legacyhome.go
  - internal/hostservice/statedir.go
  - internal/hostservice/stopmarker.go
  - internal/hostservice/watchprocess.go
  - internal/loopholedecl/enums.go
  - internal/loopholedecl/loopholedecl.go
  - internal/packdecl/contributes.go
  - internal/oauthbroker/catchup.go
  - internal/oauthbroker/oauthbrokercmd.go
  - internal/openaiauthdaemon/main.go
  - internal/openaiauthhost/privatedaemon.go
  - internal/awsauthdaemon/main.go
  - internal/supervisor/supervisor.go
  - internal/cli/check/sections_loopholes.go
  - packs/claude-auth/loopholes/claude-oauth-broker/loophole.toml
  - packs/codex-auth/loopholes/openai-auth-broker/loophole.toml
  - packs/aws-auth/loopholes/aws-auth/loophole.toml
tags: [loopholes, daemons, lifecycle, ownership, credentials, host]
summary: "Every host-side loophole daemon is spawned by the launch that asked for it, supervised with a bounded restart policy by that yolo process, and stopped or detached when its jail ends; host_daemon.scope 'host' is retired, and concurrent copies serialize on shared state flocks rather than a machine-wide singleton."
---

# Host-side daemon ownership: one daemon per jail

**Status:** Verified 2026-12-03 against `d6e0b8df6`. Built and unit/integration tested on Linux
(nested jail) and macOS (scheduled `macos-user` CI runs for `HD-D1`/`HD-D4` and a Mac
observation for `HD-D31`). See [Unmeasured](#unmeasured) for the real-host rootless podman,
upgrade-coexistence, and post-`HD-R1` `macos-user` CI checks that remain.

This is the as-built account of host-daemon ownership. The design and its plan sketch it
graduated from were deleted when it graduated, and live in git history:

```console
$ git log --diff-filter=D -- docs/design/host-daemon-ownership.md docs/design/host-daemon-ownership-plan.md
```

Its unfinished work, the real-host checks under [Unmeasured](#unmeasured), is tracked in this
repository's roadmap, [`docs/plans/roadmap.md`](../plans/roadmap.md).

Every host-side loophole daemon belongs to the jail (or host launch) that asked for it
([`HD-R1`](#HD-R1)). `host_daemon.scope: "host"` — the machine-wide singleton model — is retired.
The launch that wants a daemon spawns it, supervises it under a bounded restart policy
([`OQ-HD5`](#OQ-HD5), [`HD-D25`](#HD-D25), [`HD-D28`](#HD-D28)), and stops or detaches it when
the jail ends ([`HD-D6`](#HD-D6)). Daemons that coordinate across jails share **state and a
kernel flock**, never a long-lived process.

**Reads with:** [`loophole-transport.md`](loophole-transport.md) (the `loopback-tls` transport,
fronts, connection preamble, `publishes`, `request_end`),
[`loophole-system.md`](loophole-system.md) (activation, origin gate, state retirement),
[`loophole-protocol.md`](loophole-protocol.md) (wire format, launch check),
[`host-service-startup-diagnostics.md`](host-service-startup-diagnostics.md) (cooperative
startup refusal),
[`pinned-host-helpers.md`](pinned-host-helpers.md) (pinned-executable checks before restarts),
[`claude-oauth-interposition.md`](claude-oauth-interposition.md) (Claude refresh mechanics),
[`agent-credentials.md`](agent-credentials.md) (the three credential daemons).

| Part | Lives in |
| :--- | :--- |
| Manifest `scope` retirement and `detach` key | `internal/loopholedecl` (`enums.go`, `loopholedecl.go`) |
| Per-jail spawn, detach teardown, spawn guard, OpenAI migration | `internal/cli/run` (`hostdaemonperjail.go`, `loopholesruntime.go`) |
| Host-side bounded restart supervisor | `internal/cli/run` (`hostdaemonsupervise.go`, `keeper.go`) |
| Shared backoff constants | `internal/supervisor` (`supervisor.go`) |
| At-launch Claude login catch-up | `internal/cli/run` (`claudelogincatchup.go`), `internal/oauthbroker` (`catchup.go`) |
| Early broker CA/leaf certificate mint | `internal/cli/run` (`brokercerts.go`) |
| Direct Bedrock model-list fetch | `internal/cli/run` (`bedrockmodels.go`) |
| `macos-user` per-session host-services dir | `internal/cli/run` (`servicessession.go`) |
| Older host-wide copy disclosure and attach lines | `internal/cli/run` (`launchcheck.go`), `internal/broker` (`legacyhome.go`) |
| Jail-less private daemons (`--end-with-pid`) | `internal/openaiauthhost` (`privatedaemon.go`), `internal/cli` (`hostclaudeview.go`), `internal/hostservice` (`watchprocess.go`) |
| `yolo host-daemon` and `yolo broker` management verbs | `internal/broker` (`brokercmd.go`, `hostdaemons.go`, `brokerlifecycle.go`), `internal/cli/check` (`sections_loopholes.go`) |
| Stop marker and state-dir retirement exit code (`85`) | `internal/hostservice` (`stopmarker.go`, `statedir.go`) |
| Jail-daemon request-scoped-forwarder requirement | `internal/loopholedecl` (`loopholedecl.go`), `internal/packdecl` (`contributes.go`) |

---

## Defined terms

- **Host-wide daemon** (equivalently **singleton**) — the retired model (`host_daemon.scope: "host"`)
  where one process per host served every jail on it. No launch of this yolo starts one; an older
  yolo may still have left one running on a machine.
- **Front** — the authenticated `loopback-tls` listener yolo runs in front of a daemon's AF_UNIX
  socket, one per jail, publishing an endpoint file carrying that jail's bearer token
  ([`loophole-transport.md`](loophole-transport.md)).
- **Detached straggler** — a host-side daemon declaring `detach = true` that is still finishing
  an upstream request after the jail that spawned it has ended. Bounded by its own upstream
  deadline (30 s), it completes work the next jail wants, and nothing hunts or reaps it.

---

## Core ownership model

```mermaid
flowchart LR
  subgraph jailA["jail A"]
    ca["in-jail client"]
  end
  subgraph jailB["jail B"]
    cb["in-jail client"]
  end
  subgraph hostside["the host"]
    fa["front A"]
    fb["front B"]
    da["daemon A (spawned by jail A's launch)"]
    db["daemon B (spawned by jail B's launch)"]
    state[("shared state: creds file + its flock")]
  end
  ca -->|"loopback TLS + per-jail bearer"| fa
  cb -->|"loopback TLS + per-jail bearer"| fb
  fa -->|"splice"| da
  fb -->|"splice"| db
  da -->|"flock, then read-or-refresh"| state
  db -->|"flock, then read-or-refresh"| state
```

Every host-side daemon is spawned by the launch that wants it, binds a per-jail upstream socket
keyed by the jail's host-services directory (`paths.FrontSocketFile`), is fronted by that
launch's `loopback-tls` listener, and ends with that jail. Because the launching `yolo` process
spawns its own child from the same build, launcher and daemon are **one build by construction**:
there is no rendezvous version skew, no capability stamp to detect a stale protocol, no
changed-settings restart across jails, and no idle daemon outliving every jail that used it.

### Sharing lives in state and kernel flocks, not in a singleton process

The retired `scope: "host"` rested on the premise that a second copy of a credential daemon
would race a single-use refresh token. In code, serialization is a kernel `flock` on an inode
derived from `$HOME` or the state directory, never from the process:

| Daemon | Lock file | Keyed on |
| :--- | :--- | :--- |
| `claude-oauth-broker` | `oauthbroker.RefreshLockPath` (`refresh.lock` under `BrokerDir()`) | `$HOME` (or test-only `YOLO_BROKER_STATE_DIR`) |
| `openai-auth-broker` | `openaiauth.Broker.LockPath` (`refresh.lock` beside the state file) | the state path |
| `aws-auth` | `awsauth.LockFileName` (`mint.lock`) | the state directory |

`oauthbroker.withRefreshLock` treats a failed `Flock` as a hard error and `DoRefresh` re-reads
the credentials file inside the lock, returning a cache hit when another daemon already
refreshed. `openaiauth.Broker.withLock` wraps `Refresh`, `Replace` and `Logout` around the
upstream redemption. To prevent a rotation by jail B's broker from causing a 401 in jail A's
Claude, the memory of recently replaced and refused refresh tokens is also stored beside the
refresh lock (`replaced-refresh-tokens.json`, `refused-enrollments.json`, digests only, bounded
at four each) and read/written under that lock ([`HD-D16`](#HD-D16)).

What genuinely requires host-side placement is not process singularity, but two boundary facts:
1. **A backend-independent lock inode.** Claude Code takes its own refresh lock at
   `<configDir>/.oauth_refresh.lock` with `realpath` disabled, while yolo scopes `.claude` per
   workspace and `.claude-shared-credentials` per machine; VMs (Apple Container) and `macos-user`
   cannot share host inodes across jails anyway. A host-side mediator reached over a socket works
   on every backend.
2. **The hostname pin.** In-jail `/etc/hosts` pins `platform.claude.com` to loopback, so the
   upstream token endpoint must be dialed from the host where that pin does not apply.

### Where version skew still applies

Retiring host-wide daemons removes version skew at the host-daemon process seam, but two seams
remain outside it:
- **Shared credential file formats.** Two yolo builds running simultaneously still read and
  write the same unversioned credentials file under the shared flock.
- **The in-jail supervisor across `just install`.** A running container retains its `yolo-jaild`
  supervisor across host updates.

### Manifest decoding of retired `scope: "host"`

`host_daemon.scope` accepts only `"jail"` (the default). The strict (authoring) decoder used by
`yolo pack lint` refuses `"host"` with a migration hint telling the author to delete `scope` and
declare `detach = true` if work in flight must finish when the jail ends ([`HD-D9`](#HD-D9)).
The tolerant decoder used during discovery reads `"host"` as `"jail"` with a skew note, so an
attach to a jail launched by an older yolo keeps its shipped credential loopholes in the set
([`HD-D17`](#HD-D17)).

---

## Detachment and teardown

`host_daemon.detach` (boolean, default `false`) governs what happens when a jail ends
([`HD-D6`](#HD-D6)):

- **`detach = false`** (the default): teardown closes the jail's front, sends `SIGTERM` to the
  daemon's **process group**, waits the termination grace, then sends `SIGKILL` to the group and
  removes the upstream socket. Even if the group leader has already been reaped, the kill path
  still signals the process group so forked children end with the jail ([`HD-D28`](#HD-D28) (8)).
- **`detach = true`** (declared by `claude-oauth-broker`, `openai-auth-broker`, and `aws-auth`;
  derive with `rg -n '^detach = true' packs/`): teardown closes the jail's front, sends
  `SIGTERM` to the daemon's **PID alone** (not its process group, so `aws-auth`'s `aws` child
  finishes its mint), and **neither waits nor `SIGKILL`s**. If the leader was already reaped,
  detach skips signaling to avoid PID reuse. A daemon that fails its readiness wait is detached
  the same way.

On `SIGTERM`, each detaching daemon closes its listeners and waits for any in-flight request or
background refresh/mint to finish before exiting, bounded by its 30-second upstream HTTP/mint
deadline ([`HD-D7`](#HD-D7)). Completing an in-flight refresh writes the rotated credential that
the next jail wants, rather than burning a single-use refresh token on teardown. Nothing hunts
or reaps a detached straggler ([`HD-R1`](#HD-R1), [`OQ-HD6`](#OQ-HD6)).

### Endpoint variables promised at assembly

At container argv assembly — before host daemons spawn — yolo promises the `_ENDPOINT`
environment variable for any `loopback-tls` daemon declaring `detach = true`
([`HD-D8`](#HD-D8), [`HD-D19`](#HD-D19)). If that daemon fails to start, the jail's reachability
witness sees the promised variable and refuses the launch rather than running without the
credential service. A `detach = true` daemon on `transport = "none"` is promised no endpoint and
keeps its `_SOCKET` variable.

### State-directory retirement

The three shipped credential daemons poll their state directory every two seconds and exit with
`hostservice.ExitStateDirRetired` (**85**) if the directory is removed or moved into
`state/.retired/` when the owning pack is dropped ([`HD-D3`](#HD-D3), [`HD-D27`](#HD-D27)).
Using a dedicated exit code stops a detached straggler from recreating an archived directory and
tells the host-side supervisor not to restart the daemon.

---

## Host-side supervision and bounded restart

Every host daemon spawned through `startExternalService` (container keepers, the `macos-user`
arm/keeper, and `yolo host` doorways) is watched by a `daemonSupervisor` in the spawning `yolo`
process ([`OQ-HD5`](#OQ-HD5), [`HD-D25`](#HD-D25), [`HD-D28`](#HD-D28)):

- **Backoff and bound.** The supervisor reuses the jail supervisor's exponential backoff
  (`supervisor.RestartBackoffInitial` = 1 s to `supervisor.RestartBackoffMax` = 30 s). It
  performs up to **five** consecutive restarts (after 1, 2, 4, 8, and 16 s); a sixth consecutive
  death is a give-up. Staying up longer than 30 s resets the failure count and backoff. A
  restart that fails its readiness wait counts as a death; a restart whose pinned `yolo` binary
  is missing or changed gives up immediately ([`pinned-host-helpers.md`](pinned-host-helpers.md#the-check-before-every-exec)).
- **Restart mechanics.** Each restart reuses the original argv, environment, socket path, and
  log, clears any leftover socket or endpoint file, and waits for readiness. Because each jail's
  front dials the upstream socket fresh on every connection, the jail recovers on its next
  request without relaunching.
- **Reporting.** Every death, restart, and give-up is written as one line to both the daemon's
  host log (`logs/host-service-<name>.log`) and the workspace's `launch.log` (`host-launch.log`
  for `yolo host`), never to the terminal mid-session where the agent UI runs. Inside a keeper,
  lines flow through the keeper's stream so deaths before readiness reach the launching terminal
  and replay on exit. Only a give-up or a state-dir retirement closes the handle and records the
  service down.
- **Non-restarted exits.**
  - Teardown marks the supervisor stopping before signaling, on both kill and detach paths, and
    stops whichever child is current so a restart in flight cannot leak.
  - Exit status `85` (`hostservice.ExitStateDirRetired`) logs
    `stopped: its state directory was retired; not restarted` and ends supervision
    ([`HD-D27`](#HD-D27)).
  - `yolo host-daemon stop` writes an exclusive, owner-verified `<socket>.stopped` marker naming
    the PIDs it is signaling; the supervisor consumes a matching marker, logs that the daemon
    was stopped by the verb, and ends supervision ([`HD-D28`](#HD-D28) (7)).
- **Scope limits.** Port forwards, the cgroup delegate, and jail-less private daemons using
  `--end-with-pid` are not supervised by `daemonSupervisor`. Nothing supervises the `yolo`
  process itself: if the launcher or keeper dies, its daemons are not restarted until the next
  launch.

---

## At-launch catch-up refresh

Because no daemon runs while no jail is running, nothing refreshes credentials on an idle
machine: yolo installs no `systemd` or `launchd` timer ([`OQ-HD9`](#OQ-HD9)). Instead, when a
launch starts `claude-oauth-broker` and no startup refusal stopped the launch, the launching
`yolo` runs `catchUpClaudeLogin` at the end of `startPlannedLoopholes` ([`HD-D29`](#HD-D29)):

- If the shared Claude credentials file has no refresh token, is missing, or is unreadable,
  nothing is done or printed.
- If the remaining headroom is less than `BackgroundRefreshLeadSeconds` (30 minutes) or already
  expired, yolo runs the refresher under the shared refresh lock (serializing with every broker
  on the machine and updating [`HD-D16`](#HD-D16)'s replaced-token record). The call is never
  abandoned mid-flight; it is bounded by the 30-second upstream deadline.
- On success it prints one dim line showing the headroom before and after; on failure it prints
  one yellow line naming the next step (`/login`, broker retry on network error, or
  `yolo claude-auth status`/`refresh`) and continues the launch. Forensic lines tagged
  `at_launch` are appended to `host-service-claude-oauth-broker.log`.

---

## Per-backend behavior and jail-less host actors

| Backend / surface | Host daemons started | Ownership & serialization |
| :--- | :--- | :--- |
| `podman` | all enabled | Per-jail keeper owns the daemons and supervises them |
| `apple-container` | OpenAI broker only (allow filter) | Per-jail keeper owns the daemon and supervises it |
| `macos-user` | all enabled | Per-workspace keeper owns one copy for the workspace's sessions and holds the strict spawn guard (`takeHostDaemonSpawnGuard`); each session gets its own host-services directory (`openServicesSession`) |
| `yolo host` | doorways + private helpers | Doorways take the spawn guard; jail-less helpers (`yolo host -- codex`, `yolo host -- pi`, `yolo openai-auth`, and `yolo host -- claude` with the view switch) spawn a private copy with `--end-with-pid` |

### `macos-user` sessions and the spawn guard

On `macos-user`, container names hash the resolved workspace path, so two concurrent sessions of
one workspace share a container name. Two mechanisms keep them from colliding:

1. **Per-session host-services directories (`openServicesSession`, [`HD-D1`](#HD-D1)).** Each
   session creates `yolo-host-services-<8hex>-<random>` (mode `0700`) and holds an exclusive
   `flock` on `.session.lock` (created under a pending name, locked, then renamed into place so a
   sweep never takes a starting session). Each new session sweeps only dirs whose lock is known
   free. Teardown removes only its own directory.
2. **Per-workspace spawn guard (`takeHostDaemonSpawnGuard`, [`OQ-HD10`](#OQ-HD10),
   [`HD-D4`](#HD-D4), [`HD-D24`](#HD-D24)).** The workspace's `macos-user` keeper (and
   `yolo host` in that workspace) holds a strict `flock` on
   `<GlobalStorage>/locks/<cname>.host-daemons.lock` from before spawns until readiness. A launch
   that waits says so naming the lock; one that cannot take it refuses naming the directory to
   fix.

### Launch-time helpers that no longer ensure a singleton

- **Broker certificates ([`HD-D13`](#HD-D13)).** `mintBrokerCertificates` runs `EnsureCAAndLeaf`
  (under `cert.lock`) before container argv assembly so the CA/leaf mounts exist without
  spawning the broker early.
- **OpenAI legacy-state migration ([`HD-D10`](#HD-D10)).** `migrateLegacyOpenAIAuthState` runs
  under the machine-wide lock `paths.HostSingletonLock("openai-auth-broker")` before spawning
  the per-jail daemon, migrating state once and refusing to start the daemon if migration fails.
- **Bedrock model list ([`HD-D22`](#HD-D22)).** `DefaultFetchModelList` fetches directly with
  the launch's configured profile over the shared cache and lock rather than querying a running
  `aws-auth` socket.
- **Jail-less host actors ([`HD-D11`](#HD-D11), [`HD-D23`](#HD-D23)).** `yolo host -- codex`,
  `yolo host -- pi`, `yolo openai-auth`, and `yolo host -- claude` (with the view switch on)
  each spawn a private daemon at a unique socket in the host-singleton directory with
  `--end-with-pid <pid>` (`hostservice.WatchProcess`) so it exits and unlinks its socket when
  the caller exits.

---

## Management surface

`yolo host-daemon {status,stop,restart,logs} [<name>]` (with `yolo broker <verb>` retained as an
alias for `claude-oauth-broker`) operates over **what the jails on this machine are running**
([`OQ-HD2`](#OQ-HD2), [`HD-D12`](#HD-D12)):

- **Discovery.** Derived from every per-jail front socket (`paths.FrontSocketFile`) plus any
  legacy host-wide copy left by an older yolo (found by its lock and PID file, never by globbing
  `/tmp/yolo-*.pid`, which collides with `/tmp/yolo-jaild.pid`).
- **`status [<name>]`.** Lists each running copy by jail and any older host-wide copy; exits
  non-zero if any jail's copy fails to accept. Nothing running exits `0` and explains why.
- **`stop <name>`.** Writes the `<socket>.stopped` stop marker so supervisors do not restart
  the stopped copies ([`HD-D28`](#HD-D28) (7)), sends `SIGTERM` to every copy and any straggler
  matching `--socket`, waits 35 s (past the 30 s upstream deadline) before `SIGKILL`, removes
  dead sockets, and names the relaunch each affected jail now needs.
- **`stop --host-wide <name>`.** Stops only an older yolo's machine-wide copy and leaves every
  jail's own copy running ([`HD-D18`](#HD-D18)).
- **`restart <name>`.** Restarts nothing and exits `1`, naming the relaunch and `stop`: a daemon
  restarted by hand outside its launch would be an unowned singleton.
- **`logs <name>`.** Prints the daemon's host log.
- **`yolo check`.** Passes when no broker copy is running, warns with a relaunch on a dead
  per-jail socket, and reports an older yolo's host-wide copy as information with the optional
  `stop --host-wide` command ([`HD-D12`](#HD-D12), [`HD-D26`](#HD-D26), [`HD-D31`](#HD-D31)).

---

## Coexistence with older host-wide daemons

During an upgrade, jails launched by an older yolo may still be running alongside a legacy
machine-wide daemon (`paths.HostSingletonLock` / `broker.LegacyDeps`). By the owner's 2026-10-16
call ([`HD-D26`](#HD-D26), superseding [`HD-D21`](#HD-D21)'s refusal):

- **No launch starts, fronts, restarts, stops, or refuses beside an older host-wide copy.** The
  legacy copy and this yolo's per-jail daemons bind different sockets and serialize on the same
  credential lock.
- **Disclosure.** On a fresh launch (container, `macos-user`, or `yolo host` doorways), yolo
  prints one dim line per started loophole that still has a live host-wide copy under this
  `$HOME` (`broker.LegacyCopyServesHome`, reading `/proc/<pid>/environ` on Linux; assumed same
  home where unreadable on macOS). Copies under other homes are ignored.
- **Honest wording ([`HD-D31`](#HD-D31)).** Because yolo cannot detect whether an older jail is
  still using the copy, `launch`, `yolo host-daemon status`, and `yolo check` state only what is
  known: no jail this yolo launches uses it, only a jail an older yolo launched can, and once
  none is running `yolo host-daemon stop --host-wide <name>` (or a reboot) ends it.
- **Accepted trade-off.** An older Claude broker does not share [`HD-D16`](#HD-D16)'s replaced
  and refused token files, so a refresh it performs can cause `caller_unauthenticated` in a new
  jail's Claude; the refresh lock itself still prevents double-redemption.
- **Attaching.** An attach to an older jail never refuses; if an older copy cannot answer the
  launch check, the attach prints the relaunch and optional stop line.

---

## Jail-side daemons and the request-scoped forwarder requirement

Inside a container, `yolo-jaild supervise` owns every declared jail daemon (1 s→30 s backoff,
5 MB log rotation, `SIGTERM` → 5 s → `SIGKILL` teardown, fd 3 readiness pipe). Orphaned jail
daemons left after a dead supervisor refuse the boot naming each orphan and its PID
([`OQ-PC3`](wire-bridge.md#oq-pc3)).

By ruling [`OQ-HD4`](#OQ-HD4), **every jail daemon must be a request-scoped forwarder holding no
unflushed state** (documented on both `loopholedecl.JailDaemon` and
`packdecl.ServiceJailDaemon`). A jail daemon may therefore be killed without draining on
teardown, container stop, or reclaim. That property is the exact discriminator between the two
sides of the boundary: a jail daemon holds no durable in-flight state and is killed; a host-side
credential daemon holds an upstream token redemption in flight and is detached (`detach = true`).

---

## Failure modes

| Mode | Shipped behavior |
| :--- | :--- |
| Host daemon dies mid-session | `daemonSupervisor` logs the death and restarts with 1 s→30 s backoff, up to 5 consecutive restarts (`HD-D25`, `HD-D28`); after give-up the front drops requests as `CrossingUnreachable` until relaunch |
| Daemon needs restarting | Relaunch the jail; `yolo host-daemon restart` refuses and points at relaunch / `stop` (`HD-D12`) |
| Detached straggler after jail exit | Finishes in-flight refresh/mint and exits within its 30 s upstream deadline; not waited on and not reaped (`HD-R1`, `HD-D6`, `HD-D7`) |
| State directory retired (pack dropped) | Credential daemon exits `85` (`ExitStateDirRetired`); supervisor logs and does not restart (`HD-D3`, `HD-D27`) |
| Older yolo's host-wide copy still alive | Fresh launch proceeds with one dim line naming `stop --host-wide`; serialized on shared credential lock (`HD-D26`, `HD-D31`) |
| Two yolo versions sharing credential files | Process skew is eliminated by per-jail ownership; credential file format remains an unversioned compatibility surface |

---

## Unmeasured

The following behaviors are built and unit/nested-jail tested, but have not yet been observed on
their real target hosts (tracked in [`docs/plans/roadmap.md`](../plans/roadmap.md)):

- **Real rootless podman host:** a first launch with the broker CA mounted, a live Claude
  refresh through the jail's own broker, the at-launch catch-up against a real login, and a
  killed credential daemon restarted and reached over forwarded loopback.
- **Upgrade coexistence:** a live upgrade with an older yolo's machine-wide daemons still
  running (`HD-D26` one-line notice and older jails continuing to work).
- **CI `macos-user` job:** the post-`HD-R1` `TestMacosUserTwoConcurrentLaunchesOfOneWorkspace`
  run confirming one keeper-owned broker for the pair, survivor endpoint still working, and no
  daemon left after both sessions end.

---

## Why it's this way

Surviving rulings and implementation decisions from the design that produced this system. IDs
are cited from Go comments, pack manifests, and sibling docs. Owner/maintainer rulings quote or
name the owner's call; implementation decisions are marked as such and reversible by the owner.

| ID | Ruling / Decision | Date | Status |
| :--- | :--- | :--- | :--- |
| <a id="HD-R1"></a>[`HD-R1`](#HD-R1) | **Owner ruling — NO SINGLETON: retire `host_daemon.scope: "host"`.** A host-side daemon is spawned by the launch that wants it and ends with that jail. Each credential daemon already serializes on a path-keyed kernel flock (`refresh.lock` / `mint.lock`), and `DoRefresh` re-reads inside the lock, so singularity bought no concurrency safety and cost every version-skew and ownership failure mode. Disposition: **detach, do not drain** (let a mid-flight refresh finish and write the shared file), **do not reap** (bounded by the 30 s upstream deadline). Dissolves [`OQ-HD1`](#OQ-HD1), [`OQ-HD3`](#OQ-HD3), [`OQ-HD6`](#OQ-HD6), [`OQ-HD7`](#OQ-HD7), and most of [`OQ-HD8`](#OQ-HD8). | 2026-09-20 | Built (`HD-D6`–`HD-D19`) |
| <a id="OQ-HD1"></a>[`OQ-HD1`](#OQ-HD1) | **Dissolved by [`HD-R1`](#HD-R1): no version in a daemon rendezvous.** Per-jail makes launcher and daemon one build by construction; versioning a singleton path would have stranded daemons across upgrades with no reaper. The version-boundary rule still applies wherever a process genuinely outlives its build (such as the in-jail supervisor across `just install`). | 2026-09-20 | Dissolved |
| <a id="OQ-HD2"></a>[`OQ-HD2`](#OQ-HD2) | **Generalize the management surface.** One verb — `yolo host-daemon {status,stop,restart,logs} [<name>]` — derived from discovery rather than a hardcoded list, with `yolo broker` retained as an alias for `claude-oauth-broker`. Bare `status` reports the set; bare mutating verbs refuse naming the members. Reworked by [`HD-R1`](#HD-R1) into [`HD-D12`](#HD-D12). | 2026-09-20 | Built; reworked by `HD-D12` |
| <a id="OQ-HD3"></a>[`OQ-HD3`](#OQ-HD3) | **Dissolved by [`HD-R1`](#HD-R1):** the no-kill rule and `ensureSingleton`'s replace of the OpenAI daemon stop conflicting because no live singleton of another build exists to kill or spare. | 2026-09-20 | Dissolved |
| <a id="OQ-HD4"></a>[`OQ-HD4`](#OQ-HD4) | **Owner ruling (2026-10-15): no graceful stop for a jail daemon; state the request-scoped-forwarder property as a requirement.** Owner's words: *"A: keep the hard reclaim and record why: state the request-scoped-forwarder property as a requirement on jail daemons, so the next one that breaks it is a declaration problem rather than a silent data loss. HD-R1 makes the same property the discriminator for detach-vs-kill, which is a second reason to write it down."* Does not reinstate the orphan `SIGKILL` replaced with a boot refusal by [`OQ-PC3`](wire-bridge.md#oq-pc3). | 2026-10-15 | Built (`JailDaemon`, `ServiceJailDaemon` doc comments) |
| <a id="OQ-HD5"></a>[`OQ-HD5`](#OQ-HD5) | **Owner ruling (2026-10-15): report every mid-session death of a host-side daemon, and recover it.** Owner's words: *"Obviously we can't have infinite levels of Watchers, but given you're asking this question, it seems like we can do something about this. Like, yes, we should report this death somewhere, but also if we can recover by having some supervisor, we should do that. But like, you can't supervise the supervisor."* Rejected: on-demand re-ensure inside the front (puts spawn in a request path) and silent death. | 2026-10-15 | Built (`HD-D25`, `HD-D28`) |
| <a id="OQ-HD6"></a>[`OQ-HD6`](#OQ-HD6) | **Dissolved by [`HD-R1`](#HD-R1):** nothing reaps an idle daemon because ownership is the predicate — a daemon ends with its jail. No straggler reaper replaces it. | 2026-09-20 | Dissolved |
| <a id="OQ-HD7"></a>[`OQ-HD7`](#OQ-HD7) | **Dissolved by [`HD-R1`](#HD-R1):** retiring `scope: "host"` leaves no host-wide population to govern. | 2026-09-20 | Dissolved |
| <a id="OQ-HD8"></a>[`OQ-HD8`](#OQ-HD8) | **Mostly dissolved by [`HD-R1`](#HD-R1):** per-jail paths hash the workspace container name and state dirs live under `$HOME`, so `/tmp` name collisions across workspaces disappear. Two launches on one workspace are covered by [`OQ-HD10`](#OQ-HD10) / [`HD-D4`](#HD-D4). | 2026-09-20 | Dissolved |
| <a id="OQ-HD9"></a>[`OQ-HD9`](#OQ-HD9) | **Owner ruling (2026-10-15): at-launch catch-up refresh, and no timer.** Owner's words: *"At launch, for sure. We're not running a timer or anything like that when we're not running."* Nothing of yolo's runs while no jail runs; the next launch refreshes a near-expiry Claude login on its critical path. | 2026-10-15 | Built (`HD-D29`) |
| <a id="OQ-HD10"></a>[`OQ-HD10`](#OQ-HD10) | **Answered from Mac measurements (2026-10-05) as [`HD-D4`](#HD-D4):** three scheduled `macos-user` CI runs after [`HD-D1`](#HD-D1) each showed overlapping launches with one broker and no collision, proving the spawn flock was load-bearing on `macos-user`; per-jail therefore owes `macos-user` a strict per-workspace spawn guard. | 2026-10-05 | Built (`HD-D4`, `HD-D24`) |
| <a id="OQ-HD11"></a>[`OQ-HD11`](#OQ-HD11) | **Owner ruling (2026-10-05): no launch restarts an older host-wide daemon.** Owner's words: *"209 A. but perhaps the fix it line should be a fatal error? don't want to launch without a feature that is promised."* Built as an interim refusal (`HD-D5`, `HD-D20`, `HD-D21`); once [`HD-R1`](#HD-R1) retired the singleton, coexistence with an older yolo's leftover copy was settled by the owner's 2026-10-16 call ([`HD-D26`](#HD-D26)). | 2026-10-05 | Superseded by `HD-D26` |
| <a id="HD-D1"></a>[`HD-D1`](#HD-D1) | *Implementation decision (reversible).* **One host-services dir per `macos-user` session** (`openServicesSession`, `yolo-host-services-<8hex>-<random>`, mode `0700`, exclusive `.session.lock` created pending-then-renamed, tri-state dead-session sweep). Prevents one session's exit from deleting endpoints of a concurrent session in the same workspace. | 2026-09-27 | Built (`servicessession.go`) |
| <a id="HD-D2"></a>[`HD-D2`](#HD-D2) | *Implementation decision (reversible).* Interim singleton settings-change restart (`<pid>.settings` salted digests, restart inside spawn flock, attach reports without restarting). | 2026-09-28 | Retired by `HD-R1` |
| <a id="HD-D3"></a>[`HD-D3`](#HD-D3) | *Implementation decision (reversible).* The three credential daemons poll their state directory every 2 s and exit rather than recreate it when pack retirement archives it into `state/.retired/`. Kept per launch by [`HD-D27`](#HD-D27). | 2026-09-29 | Built (`statedir.go`, `HD-D27`) |
| <a id="HD-D4"></a>[`HD-D4`](#HD-D4) | *Implementation decision (reversible), answering [`OQ-HD10`](#OQ-HD10).* Strict per-workspace spawn guard (`takeHostDaemonSpawnGuard`, `flock` on `<GlobalStorage>/locks/<cname>.host-daemons.lock`) held from before spawns to readiness; waits loudly, refuses if unacquirable. Moved to the `macos-user` keeper and `yolo host` by [`HD-D24`](#HD-D24). | 2026-10-05 | Built (`hostdaemonperjail.go`) |
| <a id="HD-D5"></a>[`HD-D5`](#HD-D5) | *Implementation decision (reversible), under [`OQ-HD11`](#OQ-HD11).* Scoped the interim older-singleton refusal to fresh launches (attaches warn and enter), with no `YOLO_ALLOW_*` hatch. Fresh-launch refusal superseded by [`HD-D26`](#HD-D26); attach behavior retained. | 2026-10-05 | Attach half built; refusal superseded by `HD-D26` |
| <a id="HD-D6"></a>[`HD-D6`](#HD-D6) | *Implementation decision (reversible).* Manifest key `host_daemon.detach` (bool, default `false`): on `true`, teardown closes the front, `SIGTERM`s the daemon PID alone (not its group), and neither waits nor `SIGKILL`s. | 2026-10-06 | Built (`loopholedecl`, `detachService`) |
| <a id="HD-D7"></a>[`HD-D7`](#HD-D7) | *Implementation decision (reversible).* On `SIGTERM`, each detaching credential daemon closes its listeners and waits for in-flight requests and background refresh/mint work (bounded by its 30 s upstream deadline) before exiting. | 2026-10-06 | Built (three daemon mains) |
| <a id="HD-D8"></a>[`HD-D8`](#HD-D8) | *Implementation decision (reversible).* Container argv assembly promises `_ENDPOINT` variables for daemons declaring `detach = true` (re-keyed from the retired `scope: "host"`), narrowed to `loopback-tls` by [`HD-D19`](#HD-D19). | 2026-10-06 | Built (`promisedEndpoints`) |
| <a id="HD-D9"></a>[`HD-D9`](#HD-D9) | *Implementation decision (reversible).* Strict manifest decoder refuses `scope: "host"` naming the fix (delete `scope`; declare `detach = true` if needed). Narrowed to strict decoder only by [`HD-D17`](#HD-D17). | 2026-10-06 | Built (`loopholedecl`) |
| <a id="HD-D10"></a>[`HD-D10`](#HD-D10) | *Implementation decision (reversible).* OpenAI legacy-state migration keeps `paths.HostSingletonLock("openai-auth-broker")` taken strictly before per-jail spawn, stopping an older daemon only when it writes the legacy literal `{state}` path. | 2026-10-06 | Built (`migrateLegacyOpenAIAuthState`) |
| <a id="HD-D11"></a>[`HD-D11`](#HD-D11) | *Implementation decision (reversible).* Jail-less actors (`yolo host`, `yolo openai-auth`) spawn a private OpenAI daemon at a unique socket with `--end-with-pid <pid>` (`hostservice.WatchProcess`), removing its sockets on exit. | 2026-10-06 | Built (`openaiauthhost.StartPrivate`) |
| <a id="HD-D12"></a>[`HD-D12`](#HD-D12) | *Implementation decision (reversible).* `yolo host-daemon` acts over what the jails run (front sockets + any legacy host-wide copy): `status` reports by jail, `stop` signals copies and stragglers with a 35 s wait, `restart` exits 1 naming relaunch and `stop`; `yolo check` grades broker copies the same way. | 2026-10-06 | Built (`internal/broker`, `internal/cli/check`) |
| <a id="HD-D13"></a>[`HD-D13`](#HD-D13) | *Implementation decision (reversible).* Early broker step before container argv assembly mints CA/leaf certificates (`mintBrokerCertificates` under `cert.lock`) rather than spawning the daemon early. | 2026-10-06 | Built (`brokercerts.go`) |
| <a id="HD-D14"></a>[`HD-D14`](#HD-D14) | *Implementation decision (reversible).* An older yolo's machine-wide daemon is left serving its jails: never started, fronted, restarted, or stopped by a launch; reported and stoppable via `stop --host-wide`. Temporarily narrowed by [`HD-D21`](#HD-D21), restored by [`HD-D26`](#HD-D26). | 2026-10-06 | Built (`LegacyDeps`, `RunningInstances`) |
| <a id="HD-D15"></a>[`HD-D15`](#HD-D15) | *Implementation decision (reversible).* Tests isolate `paths.FrontSocketDir` in `testsupport.IsolateHostSingletons`, and integration cleanup waits for a temp home's detached daemons (`awaitHomeHostDaemons`) before deleting it. | 2026-10-06 | Built |
| <a id="HD-D16"></a>[`HD-D16`](#HD-D16) | *Implementation decision (reversible).* Claude broker's memory of replaced and refused refresh tokens lives in two files beside `refresh.lock` (`replaced-refresh-tokens.json`, `refused-enrollments.json`, digests only, cap 4 each), read/written under that lock so concurrent per-jail brokers do not 401 each other's Claudes. | 2026-10-06 | Built (`oauthbroker.replacedTokens`) |
| <a id="HD-D17"></a>[`HD-D17`](#HD-D17) | *Implementation decision (reversible), narrows [`HD-D9`](#HD-D9).* Tolerant decoder reads retired `scope: "host"` as `"jail"` with a skew note so attaches to older jails keep their shipped credential loopholes; strict decoder still refuses it. | 2026-10-06 | Built (`readRetiredScopeAsJail`) |
| <a id="HD-D18"></a>[`HD-D18`](#HD-D18) | *Implementation decision (reversible).* `yolo host-daemon stop --host-wide <name>` stops only an older yolo's machine-wide copy and leaves every jail's own copy running. | 2026-10-06 | Built (`broker.StopHostWide`) |
| <a id="HD-D19"></a>[`HD-D19`](#HD-D19) | *Implementation decision (reversible), narrows [`HD-D8`](#HD-D8).* Endpoint variable assembly promise applies only to `loopback-tls` daemons declaring `detach = true`; `transport = "none"` daemons keep their `_SOCKET` variable. | 2026-10-06 | Built (`endpointPromisedAtAssembly`) |
| <a id="HD-D20"></a>[`HD-D20`](#HD-D20) | *Implementation decision (reversible).* Interim `.launch-check` stamp distinguishing pre-check singletons from manifests lacking `launch-check`. | 2026-10-05 | Retired by `HD-D21` (`BrokerKill` still cleans stale stamps) |
| <a id="HD-D21"></a>[`HD-D21`](#HD-D21) | *Implementation decision (reversible).* Interim refusal of fresh launches beside an older yolo's machine-wide copy (reconciling [`OQ-HD11`](#OQ-HD11) with [`HD-R1`](#HD-R1)), documenting the replaced-token race against an older Claude broker. | 2026-10-06 | Superseded by `HD-D26` |
| <a id="HD-D22"></a>[`HD-D22`](#HD-D22) | *Implementation decision (reversible).* Launch fetches the Bedrock model list itself (`DefaultFetchModelList`) with its configured profile over the shared cache/lock rather than querying a running `aws-auth` socket. | 2026-10-06 | Built (`bedrockmodels.go`) |
| <a id="HD-D23"></a>[`HD-D23`](#HD-D23) | *Implementation decision (reversible), extends [`HD-D11`](#HD-D11).* `yolo host -- claude` with the view switch on spawns its own Claude broker with `--end-with-pid` so it shares the lock and replaced-token files and ends with the launch. | 2026-10-06 | Built (`hostclaudeview.go`, `oauthbrokercmd.go`) |
| <a id="HD-D24"></a>[`HD-D24`](#HD-D24) | *Implementation decision (reversible), narrows [`HD-D4`](#HD-D4).* On `macos-user`, the workspace's keeper owns one copy of each host daemon for all sessions of that workspace and takes `takeHostDaemonSpawnGuard` (as does `yolo host` in that workspace). | 2026-10-06 | Built (`keeper.go`) |
| <a id="HD-D25"></a>[`HD-D25`](#HD-D25) | *Implementation decision (reversible), under [`OQ-HD5`](#OQ-HD5).* Host-side supervisor borrows the jail supervisor's 1 s→30 s backoff, caps consecutive restarts at 5 (resetting after 30 s uptime), logs to `launch.log` and the daemon log, and never restarts a teardown stop. | 2026-10-15 | Built (`hostdaemonsupervise.go`) |
| <a id="HD-D26"></a>[`HD-D26`](#HD-D26) | **Owner call (2026-10-16); supersedes [`HD-D21`](#HD-D21) and restores [`HD-D14`](#HD-D14)/[`HD-D18`](#HD-D18).** Owner's words: *"on 2, of course bring that up to date and merge it. why wouldn't we?"* Jails an older yolo launched keep using its machine-wide daemon until they end or reboot; fresh launches proceed beside it with one dim line per started loophole under this home, accepting the older Claude broker's unshared replaced-token memory. | 2026-10-16 | Built (`noteOlderHostWideCopies`); wording narrowed by `HD-D31` |
| <a id="HD-D27"></a>[`HD-D27`](#HD-D27) | *Implementation decision (reversible), closes [`HD-D3`](#HD-D3).* Per-launch credential daemons exit with `hostservice.ExitStateDirRetired` (`85`) when their state directory is retired; the supervisor logs and does not restart them. | 2026-10-16 | Built (`statedir.go`, `hostdaemonsupervise.go`) |
| <a id="HD-D28"></a>[`HD-D28`](#HD-D28) | *Implementation decision (reversible), builds [`HD-D25`](#HD-D25).* `daemonSupervisor` in `startExternalService`: logs to daemon log + `launch.log` (not terminal mid-session), immediate give-up if pinned `yolo` is missing/changed, `<socket>.stopped` marker so `yolo host-daemon stop` is not restarted, and reaped-leader process-group kill on non-detach teardown. | 2026-10-16 | Built (`hostdaemonsupervise.go`, `stopmarker.go`) |
| <a id="HD-D29"></a>[`HD-D29`](#HD-D29) | *Implementation decision (reversible), builds [`OQ-HD9`](#OQ-HD9).* `catchUpClaudeLogin` runs at the end of `startPlannedLoopholes` when `claude-oauth-broker` started and no startup refusal fired, refreshing under the shared lock if headroom < 30 min (`BackgroundRefreshLeadSeconds`), never abandoned mid-flight, logged as `at_launch`. | 2026-10-16 | Built (`claudelogincatchup.go`, `catchup.go`) |
| <a id="HD-D30"></a>[`HD-D30`](#HD-D30) | *Implementation decision (reversible).* Interim `loopholedecl.DecodeReleased` for the pre-[`OQ-BP8`](pack-binaries.md#OQ-BP8) release asset census. | 2026-10-16 | Retired 2026-10-18 with asset census |
| <a id="HD-D31"></a>[`HD-D31`](#HD-D31) | *Implementation decision (reversible), narrows [`HD-D26`](#HD-D26) wording.* `status`, `yolo check`, and launch lines state only what is known about an older host-wide copy: no jail this yolo launches uses it, only an older yolo's jail can, and `stop --host-wide` ends it once none is running. | 2026-10-17 | Built (`brokercmd.go`, `sections_loopholes.go`, `launchcheck.go`) |
