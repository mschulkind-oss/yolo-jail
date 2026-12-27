---
title: "Live config apply — approving config changes once on the host"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: 0d001ad35
covers:
  - internal/brokerscope/file.go
  - internal/brokerscope/live.go
  - internal/changetiming/changetiming.go
  - internal/cli/config.go
  - internal/cli/internal.go
  - internal/cli/internalctxattach.go
  - internal/cli/run/assemble.go
  - internal/cli/run/contracttags.go
  - internal/cli/run/ctxinjectdrive.go
  - internal/cli/run/ctxmountrecord.go
  - internal/cli/run/liveapply.go
  - internal/cli/run/liveapplyforwards.go
  - internal/cli/run/liveapplygrants.go
  - internal/cli/run/liveapplyplan.go
  - internal/cli/run/liveapplyresources.go
  - internal/cli/run/preflight.go
  - internal/cli/run/run.go
  - internal/cli/run/sessioninputs.go
  - internal/config/drift.go
  - internal/ctxinject/ctxinject.go
  - internal/ctxinject/ctxinject_linux.go
  - internal/entrypoint/misereprovision.go
  - internal/ghbroker/daemon.go
  - internal/ghbroker/scope.go
  - integration/livectxmount_test.go
  - integration/sessioninputs_test.go
tags: [config, approval, attach, mounts, github, broker, live-apply, podman, macos-user, apple-container]
summary: "How `yolo config apply` and interactive attaches run the launch's config-change gate against a running jail, capture trust in the host approval record, apply the approved changes that can reach a running jail or its next session in place (Podman `/ctx` mounts via the new mount API, GitHub broker scope rewrites, session inputs, `podman update` resources, and in-jail socat port forwards), and report per-change outcomes."
---

# Live config apply — approving config changes once on the host

**Status:** Verified 2026-12-03 against `0d001ad35`. v1 (`yolo config apply`, the attach-time gate,
live GitHub broker scope, and Linux Podman `/ctx` mount injection) landed in `6f7c72a25` with its
inspected-mount-record repair in `388ea8a1b`. Later slices built since:
[LA-S4a](#LA-S4a) (next-session inputs: MCP, LSP, blocked tools, mise tools, 2026-11-06;
[LA-D18](#LA-D18)–[LA-D22](#LA-D22)), [LA-S4b](#LA-S4b) (Apple Container briefing re-copy on
attach, `089fd0111`, 2026-12-03), [LA-S4c](#LA-S4c) (resources through `podman update`,
2026-11-12; [LA-D23](#LA-D23)–[LA-D25](#LA-D25)), and [LA-S4d](#LA-S4d) (host-port forwards
through an in-jail `socat`, 2026-11-12; [LA-D26](#LA-D26)–[LA-D28](#LA-D28)). Grant-declaring
loopholes joined `yolo config apply` via [`liveapplygrants.go`](../../internal/cli/run/liveapplygrants.go)
([`loophole-grants.md`](loophole-grants.md#LG-D7), `LG-D7`). Unbuilt: briefing re-render
from the effective config rather than the current one ([LA-D7](#LA-D7)), the macOS Podman Machine
mount injector (M3), and the 2026-12-17 prompt-lock-release revision to [LA-D3](#LA-D3) and
[LA-D9](#LA-D9) (designer revision from an operator request, reversible by the owner; trunk still
holds `locks/<cname>.lock` across interactive prompts until that build lands). Iced: [LA-S5](#LA-S5) (an in-jail agent requesting an apply through the
boundary broker). One open question — whether an attach that does not approve a change still
delivers session inputs from the current config — stays in the retired design stub
[`../design/live-config-apply.md`](../design/live-config-apply.md#OQ-LA7-question) (the current build follows
option A).

**MEASURED:** nested rootful Podman (`--userns host`): `yolo config apply` and interactive attach
added, removed, and moved read-only mounts in a running jail, refused writes inside the injected
mount, kept `/ctx` read-only, and left `yolo config drift` at exit 0. A nested rootful Linux/amd64
probe (`09178659b`) also observed effective `CAP_SYS_ADMIN` in the jail: remounting both a
launch-time and an injected read-only bind writable succeeded, and writes reached both disposable
host sentinels (parity, not read-only resistance against a jail with that capability). Native
macOS `-short` unit tests (`go test -short -count=1 ./internal/cli/run/` on darwin/arm64,
2026-10-20 at `94989f129`) pass with an unresolved `TMPDIR`.

**UNMEASURED:** rootless Podman on both required architectures ([M1](#LA-M1)), a real GitHub
broker request after scope widening, rootless `podman update` cgroup delegation ([M6](#LA-M6)), a
live host-port forward carrying traffic on a real rootless host ([LA-S4d](#LA-S4d)), Podman
Machine live mount injection (M3, unbuilt), and native-Mac execution of the separate `macos-user`
suite.

**Reads with:** [`../design/live-config-apply.md`](../design/live-config-apply.md) (the retired design stub
holding open question [`OQ-LA7`](../design/live-config-apply.md#OQ-LA7)), [`config-safety.md`](config-safety.md) (the approval gate
reused here), [`context-mounts.md`](context-mounts.md) (mount semantics),
[`attach-skew.md`](attach-skew.md) (contract tags),
[`loophole-grants.md`](loophole-grants.md) (live apply for grant-declaring loopholes),
[`workspace-widening.md`](workspace-widening.md) (GitHub scope entry and approval),
[`attach-daemon-activation.md`](../design/attach-daemon-activation.md) (sibling adding daemons to
a running jail).

---

## Principles and terms

1. <a id="LA-P1"></a>**P1. One gate.** `yolo config apply` calls the gate a fresh launch calls
   (`config.ApproveConfigAndScope`). Same diff, same scope block, same y/N, same approval record.
   It never forks a second approval path.
2. <a id="LA-P2"></a>**P2. Approval is about the config, application is about the jail.** A `y`
   records the approval first. Applying is a separate step that can fail without un-approving
   anything.
3. <a id="LA-P3"></a>**P3. Every change gets exactly one outcome**, printed before the question
   and again after it runs ([Outcomes and what each party sees](#outcomes-and-what-each-party-sees)).
4. <a id="LA-P4"></a>**P4. Live is never wider than a launch.** A change applied live passes the
   same validation, scope refusals, and disclosures that the next launch would apply to it.
5. <a id="LA-P5"></a>**P5. Nothing read from inside the jail is trusted.** The jail's mount
   namespace and files are agent-controlled. A host path is resolved on the host before the jail's
   namespace is entered.

### Terms

- **Live apply** *(coined in the design this reference graduated from)*: changing what a running
  jail has without ending its sessions. It is not a restart, and not the attach's per-entry channel
  rewrite alone.
- **Effective config**: the workspace config a running jail actually has — the config it booted
  with, plus every change live-applied since. It is not the approval record, which can be ahead of
  it.
- **Pending change**: approved, but not in the effective config (either restart-only or a live
  step that failed).
- **Live-apply step**: the per-key mechanism that moves one change from pending to effective. A
  key with no step is restart-only.
- **Session**, **keeper**: as in
  [`jail-keeper.md`](jail-keeper.md#terms).

---

## The command

### Surface

```console
$ yolo config apply                           # in the workspace, on the host
$ yolo config apply --accept-config-changes   # no terminal: the launch's own opt-in
$ yolo config apply --record-only             # approve; touch no running jail
```

- **The verb is `yolo config apply`** ([LA-D1](#LA-D1), `internal/cli/config.go`). It sits beside
  `drift`: `drift` says what a restart would change, and `apply` changes what it can without one.
  `yolo apply` and `yolo host apply` keep their existing meanings.
- The workspace is the current directory's, resolved the way `yolo` resolves it. There is no
  `--workspace` flag.
- **In a jail it refuses for the jail's own workspace**, naming the host command
  ([OQ-S2](config-safety.md#oq-s2): recording an approval must not be reachable from the side
  being approved). A workspace a launch inside the jail would open is a nested jail's, whose own
  launch already runs its gate there, so its apply is no wider ([LA-D17](#LA-D17)).
- **The in-jail agent cannot request an apply** ([OQ-LA6](#OQ-LA6)). It edits the config and asks
  the human in its own words to run the command; there is no new channel. A request through the
  boundary broker's request store and doorbell is iced ([LA-S5](#LA-S5)).
- `yolo check --accept-config-changes` keeps its meaning: record, never touch a running jail
  ([LA-D2](#LA-D2)).
- `--record-only` is the explicit "accept now, apply at next restart" choice: it runs the gate,
  records the approval, and applies nothing.
- **An interactive attach runs the same sequence** before its session starts
  ([The attach-time gate](#the-attach-time-gate), [OQ-LA4](#OQ-LA4)).

### The sequence

Implemented in [`internal/cli/run/liveapply.go`](../../internal/cli/run/liveapply.go).

```mermaid
sequenceDiagram
    participant H as Human (host)
    participant C as yolo config apply
    participant J as Running jail
    C->>J: probe (unlocked): running? which contract tags? effective config?
    C->>C: preview plan = the gate's proposal minus effective, one outcome per change
    C->>H: the gate's diff and scope block, then the outcome block (unlocked)
    H->>C: y
    C->>C: record approval (all parts, as a launch does)
    C->>C: take the launch lock (waits behind a launch or attach)
    C->>J: re-probe and TOCTOU re-check under lock, then run the approved plan's live steps
    loop each live-apply step, in plan order
        C->>J: apply one change
        C->>C: fold it into the effective-config record
    end
    C->>C: release the lock
    C->>H: per-change result, exit 0 or 3
```

1. **Probe (unlocked).** Probe the jail with the tri-state probe a launch uses, without holding
   `locks/<cname>.lock` ([LA-D3](#LA-D3), revised 2026-12-17, designer decision from an operator
   request, reversible by the owner; pending build on trunk). *Could not ask* is not *not running*:
   - Not running: the command behaves as `--record-only` and says the next `yolo` launches with
     the changes, without asking.
   - Could not ask: record only, and name the runtime error.
2. **Preview plan** ([`internal/cli/run/liveapplyplan.go`](../../internal/cli/run/liveapplyplan.go),
   [`internal/changetiming/changetiming.go`](../../internal/changetiming/changetiming.go)). The
   change set is the config after this gate minus the effective config, so an approval recorded
   earlier by `yolo check --accept-config-changes` or `--record-only` is applied without a second
   prompt. Each change gets its outcome from
   [Which changes can reach a running jail](#which-changes-can-reach-a-running-jail), narrowed by
   this jail's contract tags, backend, and broker capability ([Old jails and contract tags](#old-jails-and-contract-tags),
   [GitHub scope live](#github-scope-live)).
3. **Gate (unlocked).** When the workspace part or the scope differs from the record, call the
   launch's gate unchanged (`internal/cli/run/preflight.go`) without holding `locks/<cname>.lock`,
   so an unattended interactive `y/N` prompt never blocks concurrent launches or attaches in the
   workspace ([LA-D3](#LA-D3)). The outcome block prints after the gate's own diff and before its
   question ([LA-P3](#LA-P3)). Changes coming only from user config are disclosed, not asked about
   ([OQ-S1](config-safety.md#oq-s1)), with the launch's own disclosure lines.
4. **Record** on `y`, exactly as a launch does (unlocked last-writer-wins on the approval record,
   as `yolo check --accept-config-changes` already does). An `N` records nothing, applies nothing,
   and exits 1 with the gate's decline lines without taking the launch lock. `--record-only`, or an
   initial probe that could not ask the runtime, stops here so no live step runs without having
   been shown in the preview plan ([LA-P3](#LA-P3)). An initial probe that saw no running jail does
   not stop here: step 5 takes the lock and re-probes before anything runs.
5. **Lock, re-probe, and apply.** Acquire `locks/<cname>.lock` (`holdLaunchLock`, released on
   return; [LA-D3](#LA-D3)) so a concurrent launch, attach, or apply never interleaves with live
   mutations. Under the lock, re-probe the running jail and re-verify TOCTOU on the workspace
   config (`gateReadIsLoaded`): if the jail stopped during the prompt, report `"jail stopped;
   applies at next launch"` and keep the approval; if the runtime cannot be asked, degrade to
   record-only naming the error; if the workspace config changed after approval, apply nothing live
   and advise re-running `yolo config apply`. Otherwise run the plan the person approved, each
   idempotent, independent live step in order ([Failure, concurrency and recovery](#failure-concurrency-and-recovery)).
   The plan is not built again under the lock, because the outcome a person was shown is the outcome
   that runs ([LA-P3](#LA-P3)).
   **When the initial probe saw no running jail** (and did not fail to ask), the lock is taken the
   same way after the `y`, with the holder phase set to `applying config changes`, and the probe
   under it decides what happens next, because a jail or keeper may have started during the
   question ([LA-D3](#LA-D3)):
   - A jail or keeper for this workspace is up: nothing runs live (the preview was for no jail,
     [LA-P3](#LA-P3)). The approval is kept ([LA-P2](#LA-P2)), the command does not say the
     changes apply "at your next `yolo` launch", and it names the running jail and the next step,
     `yolo config apply` again to preview against it. Exit 3.
   - The runtime cannot be asked: record only, keeping the approval, naming the runtime error and
     the runtime's list command. Exit 3.
   - Still no jail: the workspace config is re-read under the lock (`gateReadIsLoaded`), and a
     change since the approval applies nothing and exits 1. Otherwise the result is the not-running
     result as before, with its exit.
   A decline, `--record-only`, and an initial probe that could not ask take no lock at all.
6. **No briefing re-render here** ([LA-D7](#LA-D7)). A running agent read its briefing when it
   started, so rewriting it mid-session tells that agent nothing; every later session's attach
   re-renders briefings and skills right after its own apply. (Settled effective live applies do
   refresh the on-demand mechanics index and host map per
   [`jail-mechanics-skill.md`](jail-mechanics-skill.md#live-config-apply), `JM-D4`.)
7. **Report and exit.** Release `locks/<cname>.lock`. Exit 0 means nothing is pending. Exit 3 means
   approved with restart still owed, matching `yolo config drift`'s exit 3. Exit 1 means declined,
   refused, or failed before the record was written.

**The command never offers to restart the jail** ([OQ-LA5](#OQ-LA5)); it prints `yolo stop`, then
`yolo`. A restart ends every session of the jail.

An apply is **not a session**: it is not counted, and it neither keeps a jail alive nor delays the
keeper's teardown. If the jail ends mid-apply, the remaining steps report `"jail stopped; applies
at next launch"`, and the approval stands.

### The attach-time gate

When a human is at the terminal, an attach runs the same gate and apply before its session starts
([OQ-LA4](#OQ-LA4), `internal/cli/run/run.go`):

- **"A human is there" is the launch gate's own predicate: stdin is a terminal**
  (`Options.IsTTYStdin`, [LA-D13](#LA-D13)). Stdout is deliberately not consulted:
  `claude --print foo > out.txt` has a redirected stdout and a person at stdin.
- **An interactive attach** runs the apply sequence after the contract gate and session count
  (`holdSessionLock`), and before briefing refresh (`refreshJailBriefings`) and the session's exec
  ([LA-D9](#LA-D9), revised 2026-12-17, designer decision from an operator request, reversible by
  the owner; pending build on trunk). When interactive approval is required, the attach releases
  `locks/<cname>.lock` while blocked on `y/N` input (updating holder `phase` cleanly whenever a
  lock is held) and re-acquires `locks/<cname>.lock` afterward to re-probe the running jail,
  re-check TOCTOU on the workspace config, apply live steps, and refresh briefings under the lock.
  - An approval already recorded (by `yolo config apply --record-only` or
    `yolo check --accept-config-changes`) is applied without a second question.
  - **An `N` does not stop the attach** ([LA-D14](#LA-D14)). Nothing is recorded or applied, and
    the session starts in the jail as it is. The decline lines say so instead of "Exiting", and
    name `yolo config apply` as the way to approve later.
- **A non-interactive attach** asks nothing, records nothing, applies nothing, and prints one
  pending-changes line naming `yolo config apply` and `yolo config drift` ([LA-D9](#LA-D9)).
  `--accept-config-changes` on such an attach is the launch's own opt-in and means the same thing
  there: record and apply without a question.
- **`macos-user` has no attach**: every invocation is a fresh launch that already runs the gate.
  Apple Container's attach runs the gate like Podman's, with outcomes per backend.
- A failed live step at attach never fails the attach: it reports, the change stays pending, and
  the session starts ([LA-D14](#LA-D14)).

---

## Which changes can reach a running jail

Classes:

- **A**: live now, or already reaching the next session through the per-entry channel.
- **B**: live with dedicated mechanism work (built unless noted otherwise).
- **C**: restart-only, for the reason given.
- **next**: reaches the next session but not processes already running. `macos-user` has no
  attach, so every key behaves this way there: each invocation is a fresh sandbox
  ([`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md)).

| Key or kind | podman (Linux) | podman (macOS machine) | Apple Container | macos-user | Why |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `mounts` read-only, landing under `/ctx` | **B** | **B** (M3 unbuilt) | **C** | next; gate and record still apply | Injection with the new mount API ([Mount injection per backend](#mount-injection-per-backend)). Apple Container shares are fixed when its VM boots. A `macos-user` session's Seatbelt profile is fixed at exec. |
| `mounts` read-only, with `at` outside `/ctx` | C | C | C | refused | The parent directory is in the read-only image rootfs. Making a mountpoint there would write the container layer ([Non-goals](#non-goals)). |
| `mounts` read-write (user scope only) | **B** ([OQ-LA2](#OQ-LA2)) | **B** (M3 unbuilt) | C | next | Same mechanism without `MOUNT_ATTR_RDONLY`. Validation remains user-scope-only ([RC-D24](config/rulings.md#RC-D24)). |
| `mounts` removed | **B** ([OQ-LA3](#OQ-LA3)) | **B** (M3 unbuilt) | C | next | Lazy detach in the jail's namespace; open files remain readable until closed (M5). |
| `brokered.github.repos`, and remotes changing scope | **B** | **B** | n/a (broker never starts) | **B**, for every live session's broker | Rewrite the scope file. The broker classifies against its re-read ([GitHub scope live](#github-scope-live)). |
| Grant-declaring loopholes (`requests`) | **B** (mediated) / C (unmediated) | **B** (mediated) / C (unmediated) | C | **B** (mediated) / next (unmediated) | Mediated loophole daemons re-read their grant file ([`liveapplygrants.go`](../../internal/cli/run/liveapplygrants.go), [`loophole-grants.md`](loophole-grants.md#LG-D7)). |
| `env_sources`, `providers`, `profiles`, `profile`, `model_facts`, `adapters`; pack `env`, `profile`, `provider`, `models`, `adapter` | A, next | A, next | A, next | next | An attach recomposes the per-entry channel. Running processes keep their environment. |
| `agents_md_extra`, `briefing_provenance`; built-in, user and workspace skills | A | A | A ([LA-S4b](#LA-S4b); attach re-copies into `.yolo/home`) | next | Bind-mounted staging on Podman, re-copied into `.yolo/home` on Apple Container (`materializeAppleContainerBriefings`), re-rendered on every attach ([LA-D7](#LA-D7)). |
| `mcp_servers`, `mcp_presets`, `lsp_servers` | **B**, next ([LA-S4a](#LA-S4a)) | **B**, next | **B**, next | next | Boot regenerates them every session from the per-entry channel (`internal/cli/run/sessioninputs.go`, [LA-D18](#LA-D18)). Pack `mcp` changes the pack tree, which stays restart-only. |
| `security.blocked_tools` | **B**, next ([LA-S4a](#LA-S4a)) | **B**, next | **B**, next | next | `YOLO_BLOCK_CONFIG` rides the per-entry channel ([LA-D18](#LA-D18)); shims regenerate per session. Pack `blocked-tool` / `intercept` change the pack tree, which stays restart-only. |
| `mise_tools` (`install.mise`) | **B**, next ([LA-S4a](#LA-S4a)) | **B**, next | **B**, next | next | Channel input plus per-session `mise install` when the session's tools differ from `/run/yolo/main/mise-tools` (`internal/entrypoint/misereprovision.go`, [LA-D20](#LA-D20)). |
| `resources.cpus`, `.memory`, `.pids_limit` | **B** ([LA-S4c](#LA-S4c)) | **B**, within the VM | C | next | `podman update` changes cgroup limits live (`internal/cli/run/liveapplyresources.go`); reported *applied now* only once the jail's cgroup v2 file shows the value ([LA-D24](#LA-D24)). A dropped `cpus` or `memory` limit waits for restart ([LA-D25](#LA-D25)). Rootless needs cgroup v2 delegation (unmeasured, [M6](#LA-M6)). |
| `resources.io` | C | C | C | next | Frozen on purpose: an attach reads the launched value. |
| `network.forward_host_ports` (`machine.forward`) | **B** ([LA-S4d](#LA-S4d)), when the jail reaches host loopback | **B** | C | n/a | An in-jail `socat`, started with `podman exec -d`, dials `host.containers.internal` (`internal/cli/run/liveapplyforwards.go`, [LA-D26](#LA-D26)–[LA-D28](#LA-D28)). A jail without that hop waits for restart. Apple Container refuses forwards at launch. |
| `network.mode`, `network.ports` | C | C | C | n/a | Podman cannot re-network or add a publish to a running container. |
| `devices`, `gpu`, `kvm` | C | C | C | C | Device nodes and cgroup device rules are set at create. |
| `host_files` list, `writable_home_dirs`, `cache_relocations`, `per_side_paths`, `workspace_readonly`, `ephemeral_storage` | C | C | C | next | Each shadows a path an agent may hold open ([Non-goals](#non-goals)). Bytes behind an existing `host_files` bind are already live. |
| `packages` (`install.nix`) | C | C | C | next | The image or store farm is chosen per launch. |
| `packs`, and every pack-tree kind (`program`, `requires`, `files`, `config*`, `hook`, `state`, `mount`, `reads-host`, `loophole`, `service`) | C | C | C | next | **By ruling:** a running jail keeps its booted pack tree ([OQ-PK2](pack-system.md#oq-pk2)) and is never re-rendered. |
| `loopholes`, enable or disable | C | C | C (inert) | next | Needs `--add-host`, the CA, and `YOLO_JAIL_DAEMONS` in argv. [Attach-daemon activation](../design/attach-daemon-activation.md#1-recommendation-and-unchanged-authority) keeps enabled loopholes as the ceiling. |
| `agent_updates`, `programs`, `confinement`, `runtime`, `required_capabilities` | C | C | C | next | Launch-time selections. |
| Host-only keys (`host_*`, `provisioners`, `prune`, `update_check`, `perf_logging`, `promotion_target`, `include_if_found`) | n/a | n/a | n/a | n/a | No running jail reads them; they act at their next host use. |

Every **A** row (and built **B, next** row) reports *next session*. Every **C** row, and every
unbuilt **B** row, reports *at next restart*; the command still reports them and captures trust for
them ([LA-D4](#LA-D4)). A read-write mount carries the launch's disclosure line in the outcome
block, covered by the command's single `y`. A removal narrows now and says that a file an agent
already holds open stays readable until it is closed.

---

## Mount injection per backend

### The mechanism

Implemented in [`internal/ctxinject/ctxinject_linux.go`](../../internal/ctxinject/ctxinject_linux.go),
invoked via `yolo internal ctx-attach` (`internal/cli/internalctxattach.go`) and driven from the
host by [`internal/cli/run/ctxinjectdrive.go`](../../internal/cli/run/ctxinjectdrive.go).

From a namespace that sees the host source, the injector performs five steps in order:

1. `open_tree(source, OPEN_TREE_CLONE | AT_RECURSIVE)` makes a detached copy of the source mount.
2. `mount_setattr(AT_RECURSIVE, MOUNT_ATTR_RDONLY)` marks the copy read-only recursively (omitted
   for user-scope read-write mounts, [OQ-LA2](#OQ-LA2)), before the jail can see it.
3. `setns` moves the injector into the jail's mount namespace.
4. The mountpoint is created **through a private writable clone of `/ctx`**:
   `open_tree(/ctx, OPEN_TREE_CLONE)`, clear `RDONLY` on that clone only, then `mkdirat`. The
   jail's own view of `/ctx` is never writable.
5. `move_mount` attaches the copy at the new mountpoint.

Removals lazily detach the destination in the jail's mount namespace (`umount2` with `MNT_DETACH`).

**Launches mount `/ctx` as a jail-read-only tmpfs** (`internal/cli/run/assemble.go`,
[LA-D5](#LA-D5)), because step 4 needs a filesystem the host can add directories to without writing
to the read-only container image rootfs. Podman still creates launch-time mountpoints under the
tmpfs and copies up baked `/ctx` directories.

### The probe, 2026-10-18

Run in a nested jail (kernel 7.2.9, podman 5.8.8) against `localhost/yolo-jail:latest` with
`--read-only --mount type=tmpfs,destination=/ctx,ro=true` and an existing `:ro` bind under `/ctx`:

| Check | Result |
| :--- | :--- |
| Jail process: `mkdir /ctx/agenttry` | `Read-only file system` |
| Steps 1–5 above | Each `ok` |
| Jail process: `cat /ctx/live-probe/file.txt` | Host's bytes |
| Jail process: write inside the injected mount | `Read-only file system` |
| Jail process: `mkdir /ctx/agenttry2` after injection | `Read-only file system` (private clone never exposed `/ctx`) |
| Jail's mountinfo | `/ctx ro`, `/ctx/existing ro`, `/ctx/live-probe ro` |

> [!WARNING]
> **What this probe is not.** It ran in nested Podman under `--userns host`, where the injector
> and container share one user namespace. A rootless **host** jail gets a child user namespace
> through `--uidmap`, which a nested jail cannot observe ([AGENTS.md, Testing](../../AGENTS.md)).
> Rootless verification remains owed ([M1](#LA-M1)).

### Verdict per backend

| Backend | Verdict | Where the injector runs |
| :--- | :--- | :--- |
| **podman, rootless (Linux)** | **Built, pending [M1](#LA-M1).** The jail's user namespace is a child of Podman's rootless namespace. | Host `yolo`, re-executed under `podman unshare` so it runs in Podman's rootless user and mount namespaces where the host source is visible. Rootless vs. rootful is read from `podman info` beforehand, never by retrying a failure. If `podman info` cannot prove rootless status, mounts degrade to *at next restart*. |
| **podman, rootful (Linux)** | Built when `yolo` already runs as root (M2). Otherwise *at next restart*: the command never asks for `sudo` ([LA-D16](#LA-D16)). | Host `yolo`, as the user driving Podman. |
| **podman, macOS machine** | **Unbuilt (M3).** Intended inside the VM with a shared source. | Linux `yolo` from the mounted bundle via `podman machine ssh` (planned). |
| **Apple Container** | **Restart-only.** Each jail is a VM whose virtiofs shares are fixed at boot (M4). | none |
| **`macos-user`** | **Next session.** Links and Seatbelt rules are fixed at `sandbox_init`; each invocation is a fresh launch. `yolo config apply` records trust and updates broker scope ([GitHub scope live](#github-scope-live)). | none for mounts |

### Old jails and contract tags

Two contract tags in [`internal/cli/run/contracttags.go`](../../internal/cli/run/contracttags.go)
gate live capabilities on older jails (the mechanism in
[`attach-skew.md`](attach-skew.md#contract-tags)):

- **`live-ctx-mounts`** ([LA-D6](#LA-D6)): frozen into launches that mount `/ctx` as a tmpfs and
  record config mounts in `paths.AgentsDir()/<cname>/ctx-mounts/` tied to a per-launch env token
  ([`internal/cli/run/ctxmountrecord.go`](../../internal/cli/run/ctxmountrecord.go),
  [LA-D15](#LA-D15)). Without the tag, every mount change is *at next restart* saying *"this jail
  started before live mounts existed"*. There is no bootstrap shim.
- **`session-inputs`** ([LA-D19](#LA-D19)): frozen into launches whose entrypoint reads
  `YOLO_BLOCK_CONFIG`, `YOLO_MISE_TOOLS`, `MISE_DISABLE_TOOLS`, `YOLO_LSP_SERVERS`, and
  `YOLO_MCP_SERVERS` from the per-entry channel and runs per-session `mise` reprovisioning
  (`internal/entrypoint/misereprovision.go`). Without the tag (or when tags are unreadable), those
  keys report *at next restart*.

### Safety of the injector

- **Target process pinned before mutation.** The host captures the runtime PID's `/proc/<pid>/stat`
  start time and mount-namespace device/inode, then confirms the runtime still reports that PID.
  The injector opens a pidfd and namespace fd, verifies the captured identity against both, and
  calls `setns` through that pinned fd; the post-step PID check is supplementary.
- **Host paths are resolved before `setns`, never after** ([LA-P5](#LA-P5)), using the launch's
  own path (`~` expansion, symlink resolution, scope refusals, and the read-write breach
  predicate).
- **Jail-side resolution is destination-only**, opened with no symlink following. The injector
  refuses when `/ctx` is not the tmpfs the launch made.
- **Short-lived and secret-free.** The injector runs per apply, never as a daemon.

---

## Outcomes, and what each party sees

| Outcome | Meaning | Example line |
| :--- | :--- | :--- |
| applied now | effective in every session, running processes included | `+ /ctx/datasets (read-only): applied now` |
| next session | effective for every later `yolo` entry; running processes keep what they have | `~ providers: from your next yolo session` |
| at next restart | approved, recorded, not applied | `= network.ports: at next restart (yolo stop, then yolo)` |
| refused | fails validation or a scope refusal; nothing recorded | the launch's own refusal text |

- **The human** sees the outcome block twice: before the `y/N` as the plan, and after it as the
  result. Every *at next restart* line names the next step (`yolo stop`, then `yolo`) per the
  [happy-path principle](happy-path-principle.md).
- **The in-jail agent** sees ([LA-D7](#LA-D7)):
  - injected mounts appear immediately;
  - at its next session, briefings and skills re-rendered after that attach's apply (still from
    the current config, so a restart-only key can be described before the jail has it);
  - `yolo config drift` answering against the effective config (exit 0 once nothing is pending).
  Nothing is pushed into a running agent's conversation.
- **The effective-config record** is `.yolo/config-boot.json`, rewritten in place
  ([`internal/config/drift.go`](../../internal/config/drift.go), [LA-D8](#LA-D8)). It stays a
  convenience for `drift` inside the workspace; trust lives only in the host-side approval record.
  - A key is folded in only once **every** element of its change applies. `install` and `machine`
    roots are planned per child (`install.mise.*`, `install.nix`, `machine.ports`,
    `machine.forward`, and each child of `machine.resources`, [LA-D21](#LA-D21),
    [LA-D23](#LA-D23)), so one applied child folds while a restart-only sibling waits.
  - Read-write mounts are user scope and absent from `.yolo/config-boot.json`; their live state
    lives in the host-side token-bound mount record ([LA-D15](#LA-D15)).
  - On `macos-user`, `.yolo/config-boot.json` is not written; each session's digest already says
    what that session has.
- **The GitHub briefing and out-of-scope refusal** (`internal/ghbroker/scope.go`,
  [WW-D5](workspace-widening.md#WW-D5), [WW-D6](workspace-widening.md#WW-D6))
  advise *"ask the user to run `yolo config apply` on the host"* where the running broker accepts
  live scope, and keep *"restart"* where it cannot.
- **An attach finding pending changes** runs the gate and applies when stdin is a terminal, and
  prints one line naming `yolo config apply` and `yolo config drift` otherwise ([LA-D9](#LA-D9)).

---

## GitHub scope live

Implemented in [`internal/brokerscope/live.go`](../../internal/brokerscope/live.go),
[`internal/brokerscope/file.go`](../../internal/brokerscope/file.go), and
[`internal/ghbroker/daemon.go`](../../internal/ghbroker/daemon.go).

- **The broker classifies every request against the scope file it already re-reads**, not its
  start-time copy ([LA-D10](#LA-D10)), so widening and narrowing both take effect at the next
  request.
- **The apply rewrites `Repos` only**, inside the broker source's existing lock transaction,
  preserving all identity fields (`launch_id`, `container`, `workspace`, `pid`, `broker_start`,
  `broker_pid`). Discovery and replacement honor the apply step's context deadline; a lock
  timeout or discovery error stays pending and never proves that live scope already matches. A
  match is reported only after reading every live scope file for the jail and comparing its
  repositories with the approved scope.
- **Capability advertisement** ([LA-D11](#LA-D11)): a broker that supports live scope writes a
  `live_scope` capability field into its scope file at bind. Without it, a scope change reports
  *at next restart*.
- **`macos-user`**: every live session of the workspace has its own launch-id scope file, and the
  apply rewrites each one.
- **Relation to prior broker rulings:**
  [OQ-BB7](../design/boundary-broker.md#15-decision-ledger)'s approval half holds (scope changes
  only through the gate); its fresh-launch half was superseded by the maintainer's 2026-10-18
  request. [BB-D32](../design/boundary-broker.md#BB-D32) and
  [WW-P2](workspace-widening.md#WW-P2) are amended: nothing *but a
  host-side approval* changes a running daemon's scope, and the scope file is still written only
  from a gate's in-memory result, never from re-reading the config.

---

## Failure, concurrency and recovery

- **Order fixes the semantics** ([LA-P2](#LA-P2), [LA-D12](#LA-D12)): approval is recorded before
  any live step runs. A failed or interrupted apply leaves trust captured and the change pending
  for the next restart.
- **No cross-step rollback.** Each step is self-contained (one mount, one scope file, one resource
  limit, one port forward). A step that succeeded stays.
- **Best-effort self-cleanup.** A step cleans up only its own partial state (for example, an empty
  mountpoint after a failed `move_mount`) and reports it.
- **Incremental effective-record updates.** `.yolo/config-boot.json` is updated after each
  successful step so Ctrl-C or a dead jail mid-apply leaves it accurate.
- **Protected host mount record.** Before each live mount add or removal, the host invalidates the
  existing record to an empty-token tombstone; if invalidation fails, the injector does not run.
  After a successful mutation, the host restores the token-bound record using the launch token
  validated from the inspected jail env, and only while the tombstone remains (a competing launch
  token is rejected rather than adopted). If the post-mutation write fails, the step stays
  pending, the record stays invalidated, and subsequent mount steps stop.
- **Context-bounded broker transactions.** Scope discovery and replacement share the live step's
  deadline; failing to acquire the source lock or read live files keeps the change pending.
- **Concurrency: one lock, one writer (never held across interactive prompts).**
  - The launch lock (`locks/<cname>.lock`) serializes live-apply mutations (post-approval re-probe,
    TOCTOU re-check, live steps, effective-config fold, and attach briefing refresh) against
    launches, attaches, and other applies, without holding the exclusive lock while blocked on an
    interactive `y/N` approval prompt ([LA-D3](#LA-D3), [LA-D9](#LA-D9), revised 2026-12-17;
    pending build on trunk).
  - `yolo check --accept-config-changes` (and the unlocked approval-record write before post-prompt
    lock acquisition in `yolo config apply` and interactive attach) keeps unlocked last-writer-wins
    on the approval record (harmless because it writes only a newer approval).
  - Scope-file writers (keeper at launch, `yolo config apply` under the launch lock and broker
    transaction) cannot overlap.
  - On `macos-user`, the lock is held only for staging; a session starting during an apply runs
    its own gate against either the old or new record.
- **Probe failures** ("could not ask the runtime") record and apply nothing live; they never guess.
- **Deadlines and idempotency** ([LA-D12](#LA-D12)): 10 seconds per live step, 60 seconds total
  after `y`. A step past its deadline becomes *at next restart* with the reason. A mount add whose
  destination already holds the same source in the same mode succeeds.
- **TOCTOU guard on the gate.** If the workspace config changes between the initial load and the
  gate's read — or between approval and post-prompt lock acquisition (revised [LA-D3](#LA-D3),
  [LA-D9](#LA-D9)) — nothing is applied and the command advises re-running `yolo config apply` (an
  attach still starts its session).
- **Removals run before additions.** A destination is a mount's identity in the jail, so a source
  or mode change at the same destination is a removal followed by an addition.
- **Live port-forward replacement** ([LA-D28](#LA-D28)): stops this jail's `socat` for the port,
  waits (bounded) until nothing listens there (another process holding the port fails the step),
  then starts the new `socat` and waits until `/proc/net/tcp` or `tcp6` in the jail shows the port
  listening.

---

## Non-goals

- **No re-render of a running jail's packs**, and no pack added or removed live
  ([OQ-PK2](pack-system.md#oq-pk2)).
- **No live mount with `at` outside `/ctx`** (would write into the read-only rootfs layer).
- **No live `host_files`, `writable_home_dirs`, or `workspace_readonly`** (each shadows a path an
  agent may hold open).
- **No new consent store.** The host approval record is the only one.
- **No automatic restart**, and no change to what a fresh launch does.
- **No daemon additions.** That is [`attach-daemon-activation.md`](../design/attach-daemon-activation.md).

---

## Owed measurements and remaining slices

### Measurements owed

- <a id="LA-M1"></a>**M1 — rootless Podman on a real host and in CI on both architectures
  (`linux/amd64`, `linux/arm64`).** Canonical instrument:
  [`integration/livectxmount_test.go`](../../integration/livectxmount_test.go). Must show:
  1. steps 1–5 from `podman unshare` into a jail started with `--uidmap 0:0:1 --uidmap 1:1:65536`;
  2. that the injected mount is read-only inside;
  3. parity with launch-time `:ro` binds under the jail's `CAP_SYS_ADMIN` ([LA-P4](#LA-P4)).
  In the nested rootful run (`09178659b`, `Rootless=false`, `GOARCH=amd64`),
  `TestLiveCtxMountReadOnlyRemountParity` passed with both `launch-REMOUNT` and `injected-REMOUNT`
  succeeding under effective `CAP_SYS_ADMIN`; that is parity only, not remount resistance and not
  rootless evidence. Report `podman info --format '{{.Host.Security.Rootless}}'` with the result.
- **M2** (rootful Podman as root), **M3** (macOS Podman Machine, unbuilt), **M4** (Apple Container
  confirmation that `container` cannot add a share to a running VM), **M5** (lazy detach while an
  agent's cwd is inside the mount), and a **real GitHub broker request** after live scope widening.
- <a id="LA-M6"></a>**M6 — `podman update` on a rootless host** ([LA-S4c](#LA-S4c)). Built ahead
  of M6 ([LA-D23](#LA-D23)): any host that cannot change the limit or whose cgroup does not reflect
  it degrades to *at next restart* with the reason. Report
  `podman info --format '{{.Host.Security.Rootless}} {{.Host.CgroupsVersion}}'` with the result.
- **Live forward traffic on a real rootless host** ([LA-S4d](#LA-S4d)): reachability-shaped, so a
  nested jail cannot observe it. Report
  `podman info --format '{{.Host.RootlessNetworkCmd}}'` and `$YOLO_HOST_LOOPBACK` with the result.

### Slices and iced work

- <a id="LA-S4"></a>**Later slices:**
  - <a id="LA-S4a"></a>**Next-session moves** (`mcp_servers`, `lsp_servers`,
    `security.blocked_tools`, `mise_tools` via the per-entry channel): **built 2026-11-06**
    ([LA-D18](#LA-D18)–[LA-D22](#LA-D22)). Open question [`OQ-LA7`](../design/live-config-apply.md#OQ-LA7) stays in the retired stub
    [`../design/live-config-apply.md`](../design/live-config-apply.md#OQ-LA7-question).
  - <a id="LA-S4b"></a>**Apple Container briefing re-copy on attach:** **built 2026-12-03**
    (`089fd0111`): `attachExisting` re-copies the refreshed briefing into the workspace's
    `.yolo/home` via `materializeAppleContainerBriefings`, and `changetiming.Classify` reports
    `agents_md_extra` and `briefing_provenance` as `NextSession` on Apple Container too.
  - <a id="LA-S4c"></a>**Resources live** (`resources.cpus`, `.memory`, `.pids_limit` via
    `podman update` + cgroup v2 witness): **built 2026-11-12**
    ([LA-D23](#LA-D23)–[LA-D25](#LA-D25)); [M6](#LA-M6) owed.
  - <a id="LA-S4d"></a>**`network.forward_host_ports` live** (in-jail `socat` dialing
    `host.containers.internal`): **built 2026-11-12** ([LA-D26](#LA-D26)–[LA-D28](#LA-D28));
    real rootless traffic check owed.
- <a id="LA-S5"></a>**Iced: an in-jail agent's apply request** riding the boundary broker's request
  store and doorbell ([`boundary-broker.md`](../design/boundary-broker.md#6-the-doorbell-a-persistent-desktop-notification);
  stopgap: [`host-run-mailbox.md`](host-run-mailbox.md)). Waits for that mechanism per
  [OQ-LA6](#OQ-LA6).

---

## Why it's this way

### Alternatives considered

| Alternative | Verdict |
| :--- | :--- |
| A host propagation point bound `rslave` at launch, with later mounts made under it from `podman unshare` | Rejected. Depends on Podman's rootless mount namespace propagating `shared` (unmeasured), still needs `/ctx` provisioning, and adds a host-side mount to clean up. The new mount API needs neither. |
| A notice only at attach, never a prompt | Rejected by [OQ-LA4](#OQ-LA4): an interactive attach is a moment a human is known to be present. Answering `N` still starts the session ([LA-D14](#LA-D14)). |
| Copy the source into the jail | Rejected for size, as [DP-D15](declaration-parity.md#ruled-divergences) was. |
| Restart the GitHub broker with a new scope file | Rejected. Supervised restarts reuse argv and file ([BB-D32](../design/boundary-broker.md#BB-D32)), a restart drops in-flight `gh` calls, and the re-read already exists. |
| A separate `yolo trust` verb that records only | Rejected. `--record-only` on `yolo config apply` covers it, and [OQ-WT5](config/rulings.md#OQ-WT5) was ruled for the existing prompt. |

### Risks and mitigations

| Risk | Mitigation |
| :--- | :--- |
| Rootless capability over the jail's child user namespace differs from the nested probe | [M1](#LA-M1) runs in CI's rootless jobs. If it fails there, Podman mount rows degrade to *at next restart* and the command remains a trust recorder. |
| Agent remounts an injected `:ro` mount writable using `CAP_SYS_ADMIN` | No weaker than a launch-time `:ro` bind ([LA-P4](#LA-P4)); host DAC still applies. |
| A lazy-detached mount stays alive under an open file | Stated in the outcome line for removals ([OQ-LA3](#OQ-LA3)). |
| An attach stops on a diff the user opening a tab did not expect | One `y/N`, and `N` starts the session anyway ([LA-D14](#LA-D14)). Non-interactive attaches never prompt. |
| `drift` disagrees with the jail after a partial apply | Per-key/per-child fold-in into `.yolo/config-boot.json` ([LA-D8](#LA-D8), [LA-D21](#LA-D21), [LA-D23](#LA-D23)). |

### <a id="decision-ledger"></a>Decision Ledger

The [OQ-LA1](#OQ-LA1)–[OQ-LA6](#OQ-LA6) rows are the maintainer's rulings of 2026-10-18. The `LA-D` rows are
implementation decisions, reversible by the owner.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-LA1"></a>[OQ-LA1](#OQ-LA1) | v1 applies live: read-only mounts and GitHub scope (option A), plus read-write mounts and removal. Next-session moves and resources stay as later slices | 2026-10-18 | [Which changes can reach a running jail](#which-changes-can-reach-a-running-jail), [Slices and iced work](#slices-and-iced-work) | ✅ |
| <a id="OQ-LA2"></a>[OQ-LA2](#OQ-LA2) | A read-write mount may be added live, with the launch's disclosure line and the command's one `y` | 2026-10-18 | [Which changes can reach a running jail](#which-changes-can-reach-a-running-jail) | ✅ |
| <a id="OQ-LA3"></a>[OQ-LA3](#OQ-LA3) | An apply removes what the config no longer lists: removed mounts are lazily detached, removed repositories leave the scope now | 2026-10-18 | [Which changes can reach a running jail](#which-changes-can-reach-a-running-jail) | ✅ |
| <a id="OQ-LA4"></a>[OQ-LA4](#OQ-LA4) | An attach runs the same gate and applies before its session starts whenever a human is there; notice-only was rejected | 2026-10-18 | [The attach-time gate](#the-attach-time-gate) | ✅ |
| <a id="OQ-LA5"></a>[OQ-LA5](#OQ-LA5) | The command never offers a restart; it prints `yolo stop`, then `yolo` | 2026-10-18 | [The sequence](#the-sequence) | ✅ |
| <a id="OQ-LA6"></a>[OQ-LA6](#OQ-LA6) | The agent cannot request an apply: it asks the human in its own words, and no channel is added. A broker-store request is iced | 2026-10-18 | [Surface](#surface), [Slices and iced work](#slices-and-iced-work) | ✅ |
| <a id="LA-D1"></a>LA-D1 | The verb is `yolo config apply`, host-only, cwd-scoped | 2026-10-18 | [Surface](#surface) | ✅ |
| <a id="LA-D2"></a>LA-D2 | `--record-only` is the explicit accept-without-applying. `check --accept-config-changes` never touches a running jail | 2026-10-18 | [Surface](#surface) | ✅ |
| <a id="LA-D3"></a>LA-D3 | *(Revised 2026-12-17, designer decision from operator request; reversible by the owner.)* `yolo config apply` does not hold `locks/<cname>.lock` across its interactive `y/N` approval prompt: initial probe, preview plan, and gate run unlocked, and `locks/<cname>.lock` is taken only after approval to serialize re-probe, TOCTOU re-check, live-apply steps, and effective-config fold. This holds when the initial probe saw no running jail too: after an approval the lock is taken and the jail is probed again under it, so a jail that started during the question is detected before any live step (a decline, `--record-only`, and an initial "could not ask" take no lock). An apply is not a session | 2026-12-17 *(orig. 2026-10-18)* | [The sequence](#the-sequence), [Failure, concurrency and recovery](#failure-concurrency-and-recovery) | partial: apply built; prompt lock release pending build |
| <a id="LA-D4"></a>LA-D4 | Every change has one of four outcomes. Restart-only changes are recorded and reported | 2026-10-18 | [Which changes can reach a running jail](#which-changes-can-reach-a-running-jail) | ✅ |
| <a id="LA-D5"></a>LA-D5 | Launches mount `/ctx` as a jail-read-only tmpfs. Mountpoints are made through a private writable clone | 2026-10-18 | [The mechanism](#the-mechanism) | ✅ |
| <a id="LA-D6"></a>LA-D6 | A `live-ctx-mounts` contract tag. Without it, a mount change waits for restart, and there is no shim | 2026-10-18 | [Old jails and contract tags](#old-jails-and-contract-tags) | ✅ |
| <a id="LA-D7"></a>LA-D7 | An attach re-renders briefings and skills after its apply; the command does not, since a running agent read its briefing at start. Rendering from the effective config, rather than the current one, is not built | 2026-10-18 | [Outcomes, and what each party sees](#outcomes-and-what-each-party-sees) | partial: attach re-renders; effective-config render not built |
| <a id="LA-D8"></a>LA-D8 | `.yolo/config-boot.json` becomes the effective config, folded per key, and written after each step | 2026-10-18 | [Outcomes, and what each party sees](#outcomes-and-what-each-party-sees) | ✅ |
| <a id="LA-D9"></a>LA-D9 | *(Revised 2026-12-17, designer decision from operator request; reversible by the owner.)* An interactive attach runs the gate and apply after the contract gate and session count and before briefing refresh and exec, releasing `locks/<cname>.lock` while blocked on interactive `y/N` input and re-acquiring with a race-safe container re-probe and TOCTOU re-check before live steps and briefing refresh; a non-interactive attach asks nothing and prints one line naming `apply` and `drift`, unless given `--accept-config-changes` | 2026-12-17 *(orig. 2026-10-18)* | [The attach-time gate](#the-attach-time-gate) | partial: attach gate built; prompt lock release pending build |
| <a id="LA-D10"></a>LA-D10 | The github-broker classifies against the re-read scope file. The apply rewrites `Repos` only, under the broker transaction | 2026-10-18 | [GitHub scope live](#github-scope-live) | ✅ |
| <a id="LA-D11"></a>LA-D11 | The broker advertises live scope by a capability field in its scope file | 2026-10-18 | [GitHub scope live](#github-scope-live) | ✅ |
| <a id="LA-D12"></a>LA-D12 | Approve first, then apply. No cross-step rollback. 10 s per step, 60 s per apply | 2026-10-18 | [Failure, concurrency and recovery](#failure-concurrency-and-recovery) | ✅ |
| <a id="LA-D13"></a>LA-D13 | "A human is there" is the launch gate's predicate, stdin is a terminal (`Options.IsTTYStdin`); stdout is not consulted | 2026-10-18 | [The attach-time gate](#the-attach-time-gate) | ✅ |
| <a id="LA-D14"></a>LA-D14 | An `N` at an attach records and applies nothing and still starts the session; a failed live step never fails an attach | 2026-10-18 | [The attach-time gate](#the-attach-time-gate) | ✅ |
| <a id="LA-D15"></a>LA-D15 | What config mounts a jail has comes from a host-side record (`paths.AgentsDir()/<cname>/ctx-mounts/`), tied to the jail by a token frozen in its env; read-write mounts are user scope and absent from `.yolo/config-boot.json` | 2026-10-18 | [Old jails and contract tags](#old-jails-and-contract-tags) | ✅ |
| <a id="LA-D16"></a>LA-D16 | A rootful podman reached by a yolo that is not root reports mounts *at next restart*; the injector never asks for `sudo` | 2026-10-18 | [Verdict per backend](#verdict-per-backend) | ✅ |
| <a id="LA-D17"></a>LA-D17 | In a jail, the command refuses only the jail's own workspace; a nested workspace's apply runs, as its launch's gate does | 2026-10-18 | [Surface](#surface) | ✅ |
| <a id="LA-D18"></a>LA-D18 | The session inputs (`YOLO_BLOCK_CONFIG`, `YOLO_MISE_TOOLS`, `MISE_DISABLE_TOOLS`, `YOLO_LSP_SERVERS`, `YOLO_MCP_SERVERS`) leave the argv and ride the per-entry channel alone, written after the wire tables and before the shared pack env, so a pack env of the same name still wins as it did over `-e`. One source, not two, and an MCP server's literal `env` is no longer in `podman inspect` | 2026-11-06 | [Which changes can reach a running jail](#which-changes-can-reach-a-running-jail) | ✅ |
| <a id="LA-D19"></a>LA-D19 | A `session-inputs` contract tag. A jail without it, or whose tags cannot be read as proving anything else, reports these keys *at next restart*: its entrypoint reads the channel's plain lines, but its first session's stage is the only mise install it runs | 2026-11-06 | [Old jails and contract tags](#old-jails-and-contract-tags) | ✅ |
| <a id="LA-D20"></a>LA-D20 | Every session of a hold-main jail that did not provision compares its mise inputs with the record provisioning (or the last session install) left in `/run/yolo/main/mise-tools`, and on a difference runs `mise install` on its own terminal, under a lock, before its command. A failure is said, names the next step, and never ends the session | 2026-11-06 | [Which changes can reach a running jail](#which-changes-can-reach-a-running-jail) | ✅ |
| <a id="LA-D21"></a>LA-D21 | The `install` and `machine` roots of the effective-config record are planned per child: `install.mise.*` classifies as `mise_tools`, `install.nix` as `packages`, `machine.ports` and `machine.forward` as `network`, so a mise change folds while a package change in the same root waits | 2026-11-06 | [Outcomes, and what each party sees](#outcomes-and-what-each-party-sees) | ✅ |
| <a id="LA-D22"></a>LA-D22 | Parity: podman and Apple Container share the mechanism (the channel file and the hold main). `macos-user` already composes every invocation afresh, so its rows were *next* and its code is unchanged. The host branch is unchanged: `mcp`/`lsp` apply now, `security` and `mise_tools` do not apply | 2026-11-06 | [Which changes can reach a running jail](#which-changes-can-reach-a-running-jail) | ✅ |
| <a id="LA-D23"></a>LA-D23 | The resources slice is built before M6, because every outcome a rootless host can give degrades to *at next restart* with the reason: a failed `podman update` carries podman's words, and an update the cgroup does not show carries its reading ([LA-D24](#LA-D24)). Each changed child of `machine.resources` is its own change, folded alone, so `io` (frozen on purpose) does not hold `cpus` back. A podman jail started from inside a container plans no update: it runs with cgroups disabled | 2026-11-12 | [Which changes can reach a running jail](#which-changes-can-reach-a-running-jail) | ✅ |
| <a id="LA-D24"></a>LA-D24 | The witness of a limit change is the jail's own cgroup v2 file (`cpu.max`, `memory.max`, `pids.max`, read with `podman exec`), not `podman update`'s exit: a nested measurement saw the update fail to write `memory.max` while the recorded limit moved ([`setup-support-gaps.md`](../plans/setup-support-gaps.md)). A value it cannot read or parse is not shown, and the change waits | 2026-11-12 | [Which changes can reach a running jail](#which-changes-can-reach-a-running-jail) | ✅ |
| <a id="LA-D25"></a>LA-D25 | The value passed is the composed config's (`appliedResourceLimits`), the one a launch would pass now. A dropped `cpus` or `memory` limit waits for restart, since the launch passes no flag for it and no unlimited spelling is trusted across podman versions; a dropped `pids_limit` goes back to the launch's 32768 live | 2026-11-12 | [Which changes can reach a running jail](#which-changes-can-reach-a-running-jail) | ✅ |
| <a id="LA-D26"></a>LA-D26 | A live forward starts no host process. It is the entrypoint's own in-jail `socat` argv, started with `podman exec -d` and dialing `host.containers.internal`, as macOS podman's gateway mode already does. It is offered only to a jail whose env says it has that hop: `YOLO_FWD_HOST_GATEWAY`, or `YOLO_HOST_LOOPBACK` of `requested` or `shared`. Such a jail can already dial any host loopback port, so the forward is no wider than the jail ([LA-P4](#LA-P4)), and the `socat` is the container's, so it ends with the jail and the keeper needs no new channel. Any other jail waits for restart, whose keeper starts the host-side `socat` | 2026-11-12 | [Which changes can reach a running jail](#which-changes-can-reach-a-running-jail) | ✅ |
| <a id="LA-D27"></a>LA-D27 | One change per jail port whose forward differs between the effective-config record and the workspace config. A port the launch forwarded for something other than the workspace's `machine.forward` (the user scope or a localhost provider, read from the jail's `YOLO_FORWARD_HOST_PORTS`), or that the composed config forwards from the user scope, waits for restart, which composes them. A removal stops the jail's `socat` and says that the jail still reaches the host port at `host.containers.internal` | 2026-11-12 | [Which changes can reach a running jail](#which-changes-can-reach-a-running-jail) | ✅ |
| <a id="LA-D28"></a>LA-D28 | The step first stops this jail's `socat` for the port and waits until nothing listens there (a bounded wait; another process holding the port fails the step). It then starts the new `socat` and waits until the port listens, reading `/proc/net/tcp` and `tcp6` in the jail. Running it again is harmless | 2026-11-12 | [Failure, concurrency and recovery](#failure-concurrency-and-recovery) | ✅ |

## Scoped broker policy and apply

Scoped asks and cells count as live only when a running broker proves snapshot consumption via `brokerscope.SnapshotConsumer` ([Scoped broker policy: live policy snapshots](scoped-broker-policy/lifecycle-and-routing.md#live-policy-snapshots-and-config-apply)). A fresh call-broker launch writes `yolo.call-broker-launch/3` and commits the first policy snapshot, so for such a broker an approved workspace ask or roots change reaches its next call after `yolo config apply`. Without a verified consumer proof for that source, the apply reports the change `at next restart`. A jail launched by an older yolo keeps `yolo.call-broker-launch/2`: its roots still change live, and a workspace ask change takes effect at its next launch. Scoped user ceiling edits take effect at next call.
