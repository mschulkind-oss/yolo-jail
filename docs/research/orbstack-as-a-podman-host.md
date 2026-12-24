---
title: "Running yolo on OrbStack without a Docker backend: podman inside an OrbStack Linux machine"
date: 2026-10-06
status: accepted
stage: CURRENT
next: "Promote docs/research/orbstack-as-a-podman-host-plan.md to status: accepted, stage: DECIDED with planning-actions: none, depends-on: [orbstack-as-a-podman-host.md], and ## Tasks re-mapped against the current tree for component A under ORB-D9; independently, the maintainer dispatches .github/workflows/orbstack.yml on the self-hosted Mac for the native proof of B0, C and D (ORB-D8)"
tags: [research, macos, orbstack, podman, backend]
summary: "Checked post-release build handoff for yolo's environment on OrbStack: keep Podman, split setup, jail I/O, daemon reachability and native CI, and require an OrbStack-specific Mac proof."
vantage:
  status-chip: true
---

# Running yolo on OrbStack without a Docker backend

**Status:** 2026-12-21 (research 2026-10-06). Support is queued after 0.12.0 (`ORB-D1`–`ORB-D3`).
Components B0 (`d0feeb3b8`, 2026-10-08), C ([ORB-D4](#ORB-D4)–[ORB-D7](#ORB-D7), 2026-11-12),
and D ([ORB-D8](#ORB-D8), `a55dad89d`, 2026-11-12:
[`orbstack.yml`](../../.github/workflows/orbstack.yml) and
[`integration/orbstack_test.go`](../../integration/orbstack_test.go)) are built in the tree.
**UNMEASURED on OrbStack:** the dispatch-only workflow has not been run on the self-hosted Mac yet,
so the measurements below remain the original 2026-10-06 trial, not verification of the changes.
[OQ-ORB1](#OQ-ORB1) is settled as designer decision [ORB-D9](#ORB-D9) (2026-12-21, reversible by
the owner), unblocking component A (first-party setup and read-only `yolo check` endpoint diagnosis).
- **MEASURED** on one Mac (M4, macOS 26.5) with the OrbStack trial install from
  [the runtime comparison](macos-vm-runtime-comparison.md), one run each.
- **SOURCED** from this repository's code, with the file named.
- **INFERRED:** every recommendation, and every reading a measurement does not show directly.

**Needs your ruling:** None. *([ORB-D9](#ORB-D9) / [OQ-ORB1](#OQ-ORB1) is a 2026-12-21 designer
decision grounded in [ORB-D1](#decision-ledger) and the
[happy-path principle](../reference/happy-path-principle.md), reversible by the owner; native CI
dispatch of [`.github/workflows/orbstack.yml`](../../.github/workflows/orbstack.yml) remains an
independent owner verification step under [ORB-D8](#ORB-D8).)*

**The question,** in the maintainer's words (2026-10-06): *"what would it take to support orbstack
in yolo officially?"*

> **In short.**
>
> - **No Docker backend is needed.** Podman inside an OrbStack Linux machine runs at OrbStack's
>   speed and gives memory back as OrbStack does ([§2](#2-podman-in-an-orbstack-machine-is-as-fast-as-orbstack)).
> - **A real yolo jail already runs on it**, through yolo's existing podman path, with all three
>   host services reachable ([§3](#3-a-yolo-jail-on-it-today)). It needed a manual machine setup
>   and two workarounds.
> - **Official support is several bounded changes plus a native CI proof** ([checked build handoff](orbstack-as-a-podman-host-plan.md)); it does not require restoring Docker as a backend.
> - **Unchanged:** OrbStack is closed source and paid for commercial use.

## Terms

- **OrbStack machine** — a full Linux distribution OrbStack runs in its one VM beside its Docker
  engine (`orb create fedora <name>`). It sees the Mac's `/Users` at the same paths, through
  OrbStack's shared-folder code, the one the comparison measured.
- **Podman connection** — a named remote endpoint the Mac's `podman` client drives over SSH
  (`podman system connection add`). Every Mac podman is remote: Podman Machine is a connection too.
  yolo honours one through `CONTAINER_CONNECTION`.
- **Host services** — the daemons yolo runs on the Mac for a jail (the OAuth brokers, AWS
  credentials). They bind the Mac's loopback, and the jail dials the host name yolo advertises,
  `host.containers.internal` by default
  ([`svcendpoint/listen.go`](../../internal/svcendpoint/listen.go)).
- **`host.orb.internal`** — the name OrbStack gives, inside its VM, to the Mac's loopback.

## 1. The setup

A Fedora 44 machine, `orb create fedora benchpod`. Inside it:
- podman, rootless, with pasta networking. Fedora 44's is 5.8.7; the [jail run](#3-a-yolo-jail-on-it-today) used 6.1.2
  from Fedora rawhide, installed while chasing the [SSH proxy fault](#31-orbstacks-ssh-proxy-drops-output-after-stdin-closes), which it turned out not to be.
- `matt:100000:1000000` in `/etc/subuid` and `/etc/subgid`;
- `systemctl --user enable --now podman.socket`.

On the Mac, `podman system connection add orb-benchpod --identity ~/.orbstack/ssh/id_ed25519
'ssh://benchpod@127.0.0.1:32222/run/user/501/podman/podman.sock'`, through OrbStack's own SSH
endpoint on port 32222.

## 2. Podman in an OrbStack machine is as fast as OrbStack

The comparison's workload, run with `podman -c orb-benchpod` (MEASURED, one run):

| On a shared Mac folder | Apple Container | OrbStack's Docker | Podman in the machine |
| :--- | ---: | ---: | ---: |
| pip install | 8.35 s | 5.34 s | 4.96 s |
| `stat` 20k files | 2,171 ms | 241 ms | 236 ms |
| open and read 20k files | 6,070 ms | 2,204 ms | 1,772 ms |
| Postgres rw tps | 4,103 | 7,101 | 6,578 |
| Postgres ro tps | 55k | 108k | 110k |

On the VM's own disk it matches OrbStack's Docker, including the weak Postgres write rate: 2,924
read-write tps against 2,940.

**Memory:** the comparison's 2 GiB test ([its §4](macos-vm-runtime-comparison.md#4-memory-does-a-vm-give-a-freed-2-gib-back)),
reading the resident size of OrbStack's VM process, went from 1,338 MiB idle to 3,347 MiB holding
the load, and back to 1,195 MiB 60 s after it was freed. A deleted 2 GiB file's cache was back
within 120 s. That is the return OrbStack's Docker showed, a little slower (10 s there), and
neither open VM measured returns anything.

## 3. A yolo jail on it today

`yolo -- bash -c …` from a workspace under `/Users/Shared`, with the installed host yolo
(0.11.1+15) and no code change (MEASURED):
- **The image** built on the Mac and was copied into the machine's podman as a 3.3 GB archive, the
  way Podman Machine gets it: 62 s the first time, nothing on later launches.
- **The workspace** mounted at the same path, and a file the jail wrote appeared on the Mac owned
  by the Mac user.
- **The boot completed**, and two faults remained.

### 3.1 OrbStack's SSH proxy drops output after stdin closes

The launch hung after the boot finished. yolo starts the jail's main process with
`podman run -i` and stdin at `/dev/null`, and waits for its "boot done" line on stderr
([`run/jailmain.go`](../../internal/cli/run/jailmain.go), `startJailMain`). Through OrbStack's
port 32222 that line never arrives. The same `podman run -i … </dev/null` printing to stderr
(MEASURED):

| Path | Output arrives |
| :--- | :--- |
| Mac → OrbStack's SSH proxy (port 32222), podman 5.8.7 or 6.1.2 | no |
| Same, through an OpenSSH socket forward over port 32222 | no |
| Same, stdin a pipe that stays open | yes |
| Same, without `-i` | yes |
| `podman --remote` inside the machine, no SSH | yes |
| Mac → the machine's own OpenSSH `sshd` | yes |
| Mac → a Podman Machine (podman 6.0.2) | yes |

INFERRED: OrbStack's SSH server ends a forwarded channel when the client half-closes it, where
OpenSSH keeps the other direction open. A plain `ssh … 'cat; echo after'` through port 32222 does
print `after`, so only forwarded channels show it. Not yet reported to OrbStack.

**Workaround used:** OpenSSH in the machine (`dnf install openssh-server`, the OrbStack key in
`authorized_keys`) and the connection pointed at it through a tunnel, `ssh -N -p 32222
-L 127.0.0.1:2222:127.0.0.1:22 benchpod@127.0.0.1`. Two simpler routes failed: podman's dial
to the machine's IPv4 address, `benchpod.orb.local`, got "no route to host" while the `ssh`
command reached it (INFERRED: macOS's local-network permission, which Homebrew's podman lacks), and
podman 6.0.2 rejects the IPv6 address in a connection URL, bracketing it twice.

### 3.2 Host services need `host.orb.internal`

The jail could reach none of its three host services: `host.containers.internal` is the
machine's own gateway, and pasta's `--map-host-loopback` reaches the machine's loopback, not the
Mac's. The launcher had set `YOLO_HOST_LOOPBACK=unknown` and added no network option, so the
in-jail check warned rather than refusing. With `YOLO_SVC_ADVERTISE_HOST=host.orb.internal` it
reported `3/3 enabled service(s) reachable` (MEASURED).

So the working trial launch on 0.11.1+15, after the [machine setup](#1-the-setup) and
[SSH workaround](#31-orbstacks-ssh-proxy-drops-output-after-stdin-closes), was (on current `main`,
`YOLO_RUNTIME` is removed in favor of `YOLO_SETUP=podman-self`, and component C supplies
`host.orb.internal` automatically):

```console
$ CONTAINER_CONNECTION=orb-sshd YOLO_RUNTIME=podman YOLO_SVC_ADVERTISE_HOST=host.orb.internal yolo
```

## 4. What official support would take

**Delivery requirement, ruled 2026-10-06:** the maintainer's "we NEED a happy path" requires a
normal setup that works without a user-maintained SSH tunnel or a manually supplied host name.
Follow the [happy-path principle](../reference/happy-path-principle.md). Prefer Podman, but not
at the expense of a reliable setup. Docker is allowed as a fallback if the Podman route cannot
deliver that result; the ruling does not restore the removed runtime or change the default.

The implementation is split into four independently testable components in the
[checked build handoff](orbstack-as-a-podman-host-plan.md). Current-tree state per component:

1. **Setup, runtime selection and image delivery (component A — settled by designer decision
   [ORB-D9](#ORB-D9), reversible by the owner; unbuilt).**
   `YOLO_SETUP=podman-self` selects yolo's existing Podman path, and `CONTAINER_CONNECTION`
   targets a named remote endpoint. On macOS that path uses
   [`deliverViaArchive`](../../internal/image/autoload.go) and `podman load -i`, because
   `containers-storage:` belongs inside the Podman VM; retain it unless a native OrbStack test
   fails. [`ReadMachineShares`](../../internal/runtime/machineshares.go) returns unknown without
   probing when `CONTAINER_CONNECTION` or `CONTAINER_HOST` is set so it never issues a false
   refusal. Today [`sectionMacOSPlatform`](../../internal/cli/check/sections_macos_platform.go)
   probes only `podman machine info` and warns `Podman Machine: not configured` even when the user
   selected an OrbStack connection.

   **Component A contract ([ORB-D9](#ORB-D9), designer decision, reversible by the owner):**
   - **Machine and connection ownership (Option A):** A first-party setup command creates a
     separate, dedicated yolo-owned OrbStack Linux machine and matching named Mac Podman
     connection over OrbStack's port-32222 SSH proxy, only after explicit user consent (or an
     explicit apply flag). Re-runs are idempotent: if the yolo-owned machine or connection already
     exists, setup verifies and repairs only missing guest/connection steps (rootless `podman`,
     `/etc/subuid` and `/etc/subgid`, `systemctl --user enable --now podman.socket`, and the Mac
     connection) without recreating or clobbering it.
   - **Pure vs. effectful split and one writer:** Endpoint classification (distinguishing an
     OrbStack remote endpoint from Podman Machine or unconfigured Podman) and setup planning
     (computing missing guest or connection steps) are pure decisions. `yolo check` stays strictly
     read-only and never mutates machines or connections; when a working OrbStack endpoint is
     selected it reports that endpoint instead of warning that Podman Machine is unconfigured, and
     when `orb` is installed without a working Podman endpoint it names the first-party setup
     command as the next step. Only the explicit first-party setup command writes OrbStack or
     Podman connection state.
   - **Forbidden behavior and re-check:** Setup never silently creates, alters, claims, or deletes
     an unrelated user OrbStack machine or Podman connection; an existing user-managed
     `CONTAINER_CONNECTION` pointing at a working rootless OrbStack endpoint is honored as-is.
     Declining consent leaves host and OrbStack state untouched and prints the next-step command.
     After applying setup, the command re-probes `podman info` through the named connection
     (confirming `rootless: true` and `-orbstack` kernel) before reporting success; a failed probe
     reports the failing step and remediation instead of reporting OK.
2. **Mounts and jail I/O (component B0 — built `d0feeb3b8`, UNMEASURED on OrbStack).**
   [`startJailMain`](../../internal/cli/run/jailmain.go) holds an open, unwritten pipe on the
   jail-main `run -i` client's stdin for the client's lifetime (closing the write end only after
   the runtime client exits), so OrbStack's SSH proxy does not half-close the forwarded channel
   while boot output is relayed. First-session (`firstSessionExecCmd`) and attach `exec -i` paths
   in [`jailmain.go`](../../internal/cli/run/jailmain.go),
   [`assemble.go`](../../internal/cli/run/assemble.go), [`run.go`](../../internal/cli/run/run.go)
   and [`proxy_other.go`](../../internal/cli/run/proxy_other.go) retain invoking stdin/EOF
   behavior. Native proof must still verify fresh-launch output over port 32222, closed-stdin EOF
   on first-session and attach, and an actual workspace bind and write.
3. **Host daemon reachability (component C — built 2026-11-12, [ORB-D4](#ORB-D4)–[ORB-D7](#ORB-D7),
   UNMEASURED on OrbStack).** [`podmanready.go`](../../internal/cli/run/podmanready.go) passes the
   macOS `podman info` one-shot answer to [`acceptMachineFacts`](../../internal/cli/run/orbstackroute.go),
   which identifies OrbStack only when `isOrbStackPodman` sees both `rootless: true` and
   `-orbstack` in the guest kernel release ([ORB-D4](#ORB-D4)). One predicate,
   [`orbStackRoutes`](../../internal/cli/run/orbstackroute.go), drives both
   [`hostloopback.go`](../../internal/cli/run/hostloopback.go) (setting
   `YOLO_HOST_LOOPBACK=requested` on default `bridge` mode unless `YOLO_NO_HOST_LOOPBACK=1` is set)
   and [`advertiseHostFor`](../../internal/cli/run/loopholesruntime.go) (passing
   `YOLO_SVC_ADVERTISE_HOST=host.orb.internal` through `startLoopholesMatching` to
   [`svcendpoint/listen.go`](../../internal/svcendpoint/listen.go)) ([ORB-D5](#ORB-D5),
   [ORB-D6](#ORB-D6)). The fact crosses into the keeper's fresh `Options` via
   [`keeperPlan.OrbStack`](../../internal/cli/run/keeperplan.go) ([ORB-D7](#ORB-D7)).
   Caller-level regressions in [`orbstackroute_test.go`](../../internal/cli/run/orbstackroute_test.go)
   prove the assembled disposition and daemon advertisement agree; the actual Mac-to-jail hop
   remains unmeasured until component D is dispatched.
4. **Native CI (component D — built `a55dad89d`, [ORB-D8](#ORB-D8), not yet dispatched).**
   [`.github/workflows/orbstack.yml`](../../.github/workflows/orbstack.yml) (`workflow_dispatch`
   only, `permissions: contents: read`, repository guard, `[self-hosted, apple-container]`) and
   [`integration/orbstack_test.go`](../../integration/orbstack_test.go) (`TestOrbStack…`, gated by
   `YOLO_TEST_ORBSTACK=1` and `requireOrbStack`) are in the tree. The workflow verifies the named
   `CONTAINER_CONNECTION` targets a rootless `-orbstack` kernel over port 32222, realizes
   `.#ociImage`, loads it via `just load` (`YOLO_LOAD_RUNTIME=podman`), and runs the suite under
   `YOLO_SETUP=podman-self`.

**Native verification is required, not claimed.** The existing self-hosted Mac already used by
[`apple-container.yml`](../../.github/workflows/apple-container.yml) has OrbStack per the maintainer;
this Linux checkout has not run OrbStack, inspected the Mac's account, license, machine, connection
or credentials, or dispatched a workflow. The [handoff](orbstack-as-a-podman-host-plan.md) specifies
the dispatch boundary, exact runner command, explicit Podman-connection/kernel assertion and the
jail outcomes required. No Linux/nested Podman run stands in for native proof of the SSH proxy,
shared-folder behavior or host loopback. Functional success does not establish commercial-license
compliance; the maintainer remains responsible for that prerequisite.

**What remains.** Components B0, C and D are built in the tree, and the two remaining tracks are
independent: (1) component A (first-party setup command and read-only `yolo check` endpoint
diagnosis) is unblocked under designer decision [ORB-D9](#ORB-D9) (reversible by the owner),
without waiting for CI dispatch; and (2) native verification of B0, C and D ([ORB-D8](#ORB-D8))
waits on the maintainer dispatching
[`.github/workflows/orbstack.yml`](../../.github/workflows/orbstack.yml) on the self-hosted Mac
against a manually prepared OrbStack connection, without waiting on component A. A Docker-API
backend remains an alternative only if native Podman support cannot meet ORB-D1; it needs its own
bounded design and complete coverage rather than an automatic reversion to the retired backend.

**Companion-plan hand-off.** Promoting [the companion plan](orbstack-as-a-podman-host-plan.md)
from `stage: SKETCH` to an executable build plan for component A requires YAML frontmatter
carrying `status: accepted`, `stage: DECIDED`, `planning-actions: none`, and `depends-on` listing
`orbstack-as-a-podman-host.md`, plus a `## Tasks` section re-mapped against the current tree for
unbuilt component A (`ORB-D9`) whose headings use `### Task <local_id>: <Title>` with:

- `- **After:**` (`none` or comma-separated prior task IDs),
- `- **Seat:**` (for example `build`),
- `- **Waits on questions:** none` — literally `none` with no trailing prose, because every
  question in this document is settled ([ORB-D9](#ORB-D9)) and any non-`none` value must name a
  backticked `` `<doc>#<id>` `` question reference; keep notes such as independent Mac CI dispatch
  of `.github/workflows/orbstack.yml` in prose or criteria rather than on the `Waits on questions`
  line, and
- `- **Criteria:**` followed by 1 to 8 indented bullets labeled `- **c1:** <text>`,
  `- **c2:** <text>`, … (never unlabeled bullets).

Do not create build tasks for already-built components B0, C, or D or for the manual maintainer
dispatch of `.github/workflows/orbstack.yml`. Verify the promoted plan passes
`tillr-item sync --check-plan docs/research/orbstack-as-a-podman-host-plan.md` with zero findings
before committing.

## Open questions

None. [OQ-ORB1](#OQ-ORB1) is settled as designer decision [ORB-D9](#ORB-D9) in the
[Decision Ledger](#decision-ledger) (2026-12-21, reversible by the owner).

## Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| ORB-D1 | Support is post-release work; the normal setup must work, not merely document workarounds. | 2026-10-06 | [Support requirements](#4-what-official-support-would-take) | — |
| ORB-D2 | Podman is preferred; Docker is permitted if needed for reliable support, not restored by this ruling alone. | 2026-10-06 | [Support requirements](#4-what-official-support-would-take) | — |
| ORB-D3 | Use the existing Mac runner, which the maintainer says already has OrbStack, for native verification. | 2026-10-06 | [Verification](#4-what-official-support-would-take) | — |
| <a id="ORB-D4"></a>ORB-D4 | *Implementation decision.* An endpoint is OrbStack only when the macOS readiness answer (`podman info` through the selected connection) says rootless **and** its kernel release contains `-orbstack`. Either fact alone is no identification, and nothing is probed a second time. | 2026-11-12 | [Host daemon reachability](#4-what-official-support-would-take) | ✅ `TestIsOrbStackPodmanNeedsBothPositiveFacts`, `TestTheMacosReadinessAnswerIdentifiesAnOrbStackEndpoint` |
| <a id="ORB-D5"></a>ORB-D5 | *Implementation decision.* On an identified OrbStack endpoint in bridge mode, the disposition is `requested` (the launch arranged the route, so the witness escalates an unreachable service) and every loopback-TLS daemon advertises `host.orb.internal`. Any other network mode gets neither. | 2026-11-12 | [Host daemon reachability](#4-what-official-support-would-take) | ✅ `TestAssembleRunCmdOrbStackDispositionMatchesWhatTheDaemonsPublish` |
| <a id="ORB-D6"></a>ORB-D6 | *Implementation decision.* `YOLO_NO_HOST_LOOPBACK=1`, the existing hatch, also turns the OrbStack route off: no disposition, no advertised host, and a warning naming what that costs. No new dial. | 2026-11-12 | [Host daemon reachability](#4-what-official-support-would-take) | ✅ `TestAssembleRunCmdOrbStackDispositionMatchesWhatTheDaemonsPublish` |
| <a id="ORB-D7"></a>ORB-D7 | *Implementation decision.* The identification crosses to the keeper's fresh `Options` as the keeper plan's `orbstack` field, already false when the hatch is set, so the daemons and the jail decide from one fact. | 2026-11-12 | [Host daemon reachability](#4-what-official-support-would-take) | ✅ `TestTheKeeperAdvertisesTheOrbStackRouteItsLaunchTookAndNoOther`, `TestAnOrbStackKeepersDaemonPublishesTheOrbStackHost` |
| <a id="ORB-D8"></a>ORB-D8 | *Implementation decision.* The native workflow loads the image with `just load` (`YOLO_LOAD_RUNTIME=podman`), the launch's own archive branch, as `apple-container.yml` does, rather than the plan's hand-written skopeo sequence, and passes no `YOLO_REPO_ROOT` (retired and refused); the setup is `YOLO_SETUP=podman-self`, since `YOLO_RUNTIME` is removed. | 2026-11-12 | [Native CI](#4-what-official-support-would-take) | ⏳ written, not dispatched |
| <a id="ORB-D9"></a><a id="OQ-ORB1"></a>ORB-D9 | *Designer decision (2026-12-21, reversible by the owner), settling [OQ-ORB1](#OQ-ORB1) under [ORB-D1](#decision-ledger) and the [happy-path principle](../reference/happy-path-principle.md).* **Option A — Create a separate yolo-owned OrbStack Linux machine and matching named Mac Podman connection after explicit user consent.** `yolo check` stays strictly read-only, distinguishes a selected OrbStack endpoint from an unconfigured Podman Machine, and names the first-party setup command when `orb` is installed without a working Podman endpoint. Setup is idempotent, re-probes `podman info` (`rootless: true` and `-orbstack` kernel) after applying, and never silently creates, alters, claims, or deletes unrelated user OrbStack machines or connections (honoring an explicit user-managed `CONTAINER_CONNECTION` as-is). **Rejected:** **Option B** (configure only an explicitly user-selected existing machine) leaves a manual `orb create` prerequisite off the happy path (`ORB-D1`) and shares mutable guest state with a machine the user may independently alter or delete. | 2026-12-21 | [Setup, runtime selection and image delivery](#4-what-official-support-would-take) | — |

## 5. What to clean up after the trial

On the Mac: the `orb-benchpod` and `orb-sshd` connections, the tunnel, and OrbStack itself with its
`benchpod` machine. Nothing in this repository depends on them.
