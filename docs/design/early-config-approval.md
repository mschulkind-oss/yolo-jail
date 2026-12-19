---
title: "Prompting for config approval early in `yolo` launch"
date: 2026-12-18
status: accepted
stage: DECIDED
next: "Review the early fresh-launch config approval implementation and its call-site tests"
tags: [design, config, approval, startup, packs, attach]
summary: "Moves the fresh-launch config-change approval gate ahead of pack refresh, staging, pin preparation, channel composition and keeper probes. Prompts early from cached pack metadata and re-asks only if a refreshed remote Git pack changes a gate-relevant loophole field (OQ-ECA1: B)."
vantage:
  status-chip: true
---

# Prompting for config approval early in `yolo` launch

**Status:** 2026-12-19. Implemented; independent review pending. The owner ruled
[OQ-ECA1](#OQ-ECA1) at `2a6e4c1c0528`. Original tree facts were verified at `3a1a59f92`;
implementation is in `internal/cli/run/earlyconfigapproval.go`, with deferred-record tests in
`internal/config/earlyapproval_test.go` and launch-order tests in
`internal/cli/run/earlyconfigapproval_test.go`.

> **In short.** The config-change gate moves ahead of `refreshPacks()`, `launch.stage_packs`,
> `launch.prepare_pack_pins`, `launch.channel`, `launch.jail_grant`, `launch.jail_daemons` and
> `launch.probe_keeper` on fresh launches. On container backends it stays behind an early orphan
> sweep and running-container probe, which move up with it under the launch lock, because standing
> attach rulings need that answer first ([ECA-D1](#ECA-D1)). For branch-following remote Git
> packs, the gate prompts early from cached metadata and re-asks once only if the refresh changed
> a gate-relevant loophole field before anything is recorded ([OQ-ECA1](#OQ-ECA1)); a never-fetched
> remote Git pack has no cached metadata on disk and waits for its first fetch ([ECA-D4](#ECA-D4)).

**Why it matters.** Today a fresh launch with a changed workspace config makes the user wait
through remote pack probes, staging, pin resolution, channel and daemon composition and the
keeper probe, then answer `y/N`, then wait again.

**Start at:** [§2 The pack-derived half of the gate](#2-the-pack-derived-half-of-the-gate).

**Reads with:** [`config-safety.md`](../reference/config-safety.md) (the gate and its record),
[`docs/reference/live-config-apply.md`](../reference/live-config-apply.md) ([`LA-P1`](../reference/live-config-apply.md#LA-P1),
[`LA-D3`](../reference/live-config-apply.md#LA-D3), [`OQ-LA4`](../reference/live-config-apply.md#OQ-LA4)),
[`pack-system.md`](../reference/pack-system.md) (refresh cadence, [`OQ-PF1`](../reference/pack-system.md#oq-pf1)),
[`concurrent-startup-dag.md`](concurrent-startup-dag.md) ([`DAG-D2`](concurrent-startup-dag.md#DAG-D2),
[`DAG-D3`](concurrent-startup-dag.md#DAG-D3)).

---

## 1. Where the gate sits today

In [`internal/cli/run/run.go`](../../internal/cli/run/run.go), the hard pre-launch refusals
(`refuseWorkspaceScope`, config load and validation, setup, network-mode and runtime resolution,
source locks, source skew, helper pin, legacy jail, home selection) all finish before the pack
work begins. Then the shared pipeline runs `tryFastWarmAttachPacks` (which already reads the
running jail's pack tree, if there is one, before any refresh), else `refreshPacks()` and
`launch.stage_packs`, then `launch.prepare_pack_pins`, `launch.channel`, `launch.jail_grant` and
`launch.jail_daemons`, and only then dispatches by backend:

- **Container backends.** `launch.reap_orphaned_jails`, `launch.probe_running_container`, the
  attach branch or `launch.probe_keeper`, and only then `launch.check_config_changes`, which
  calls `checkConfigChanges`.
- **`macos-user`.** Context-mount planning (`planMacosUserCtxMounts`), cache relocation
  (`planMacosUserCacheRelocations`) and host CAS (`planMacosUserHostCAS`), then
  `checkConfigChanges`. The comment at that call site states this backend has no attach: every
  invocation is a fresh sandbox.

Three tree facts narrow the work:

1. **Builds and captures already follow the gate.** `launch.prepare_pack_pins` runs
   `applyRepoInstructions`, `noteForkPins`, `refuseNonPackTreeOverrides`, `notePatchedTrees`,
   `selectCachedGood` and `arriveMacosUser`; the fork and extension builds themselves
   (`runForkBuildSlotAndRefusals`) and the installer captures (`autoCaptureInstallerPrograms`,
   `autoCaptureMacosUser`) already run after `checkConfigChanges` on both paths.
2. **Most of the gate needs no pack.** The config diff, the workspace-pack disclosure
   (`config.WorkspacePacksApprovalBlock`, which reads only the embedded packs) and the workspace
   mounts need no staged tree. Fetched-pack host-exec approval no longer exists
   ([`OQ-TP9`](../reference/trust-paths.md#OQ-TP9)).
3. **Four inputs read pack loophole declarations.** Inside `runConfigGate`
   ([`preflight.go`](../../internal/cli/run/preflight.go)), these read
   `loopholes.NewHostSet`, which reads `loopholes.PackModules()`:
   - the brokered repository scope (`CollectScopeCheck`,
     [`brokeredscope.go`](../../internal/cli/run/brokeredscope.go);
     [`WW-D1`](../reference/workspace-widening.md#WW-D1)),
   - call-broker cells and HTTP bindings (`freezeCallBrokerCells`),
   - loophole grant ceilings and requests ([`LG-D12`](../reference/loophole-grants.md#LG-D12),
     [`LG-D14`](../reference/loophole-grants.md#LG-D14),
     [`LG-D16`](../reference/loophole-grants.md#LG-D16)),
   - broker mount fences (`brokerMountFences`,
     [`mountsrequestbind.go`](../../internal/config/mountsrequestbind.go)).

---

## 2. The pack-derived half of the gate

Before `launch.stage_packs` records the staged modules (`loopholes.SetPackModules`),
`PackModules()` falls back to `resolveConfiguredPacks()`
([`packs.go`](../../internal/cli/run/packs.go)), which reads the user-scope pack list only
(`config.LoadPacks`). Workspace-selected packs are embedded shipped packs only
([`WP-D1`](../reference/workspace-packs.md#WP-D1)), so an offline resolver over the effective
list (`config.LoadEffectivePacksWithTrial`) can supply them with no network I/O. That covers
every pack that is embedded, local, or a remote Git pack pinned to a tag or commit already in the
store: for those, an early gate reads exactly the declarations the launch will stage.

Two kinds of remote Git pack break that:

- **Never fetched.** No bytes on disk before `refreshPacks()`, so its loopholes are unknown.
- **Following a branch.** `packsrc.LaunchCheckPolicy()` has a zero cooldown
  (`LaunchCheckThrottle = 0`, [`OQ-PF1`](../reference/pack-system.md#oq-pf1)), so every fresh
  launch probes upstream and can pull a commit whose `brokered`, call-broker, grant or mount-fence
  declarations changed.

The gate is one decision that records every part at once
([`LA-P1`](../reference/live-config-apply.md#LA-P1),
[`WW-P1`](../reference/workspace-widening.md#WW-P1),
[`PD-4`](../reference/loophole-grants.md#PD-4),
[`WP-D2`](../reference/workspace-packs.md#WP-D2), and
[`config-safety.md`](../reference/config-safety.md#the-repository-scope-the-records-second-part)).
The owner chose option B of [OQ-ECA1](#OQ-ECA1): the early gate prompts from cached pack
metadata before `refreshPacks()` and re-asks only if a refreshed remote Git pack changed a
gate-relevant loophole field. A never-fetched pack has no cached metadata on disk, so its first
launch waits for `refreshPacks()` before asking; that fallback is a designer's decision
([ECA-D4](#ECA-D4)), carried from the draft's leaning rather than the owner's quoted words.

Refreshing a pack before asking does not widen trust: remote packs come only from the user's own
config, never from the workspace ([`WP-D1`](../reference/workspace-packs.md#WP-D1)).

---

## 3. The settled shape

The `ECA-D*` choices below are designer's decisions from the operator request; the owner may
overturn any of them. [OQ-ECA1](#OQ-ECA1) is the owner's ruling.

### 3.1 Container backends probe the runtime first ([ECA-D1](#ECA-D1))

A container launch cannot tell a fresh launch from an attach without asking the runtime. With a
changed workspace config, the two differ by standing owner ruling: a fresh launch refuses a
non-interactive run and aborts on `N`, while an attach runs the same gate with live-apply outcomes,
starts its session on `N` ([`LA-D14`](../reference/live-config-apply.md#LA-D14)) and only prints
a notice when non-interactive ([`LA-D9`](../reference/live-config-apply.md#LA-D9),
[`OQ-LA4`](../reference/live-config-apply.md#OQ-LA4),
[`LA-P3`](../reference/live-config-apply.md#LA-P3)). Prompting before probing whether a container
is already running would overturn those rulings. Accordingly, the saved request's constraint 5
(`"(and before container/keeper probes)"`) is amended under F7: `launch.probe_keeper` remains after
the early gate (matching the owner's [OQ-ECA1](#OQ-ECA1) answer naming `keeper probes`), while
on container backends an early orphan sweep and running-container probe precede the unlocked
prompt (unless `o.NeverAttach` is set, in which case `runContainer` skips the running-container
probe as today).

**The lock discipline of the early probe.** Today `runContainer` takes `locks/<cname>.lock`
(`holdLaunchLock`) *before* `launch.reap_orphaned_jails`. The code comment there explains that it
does this so a reaped orphan of this workspace leaves its host-services directory to this
relaunch (`stopLoopholes`' guard). The early probe preserves that guard and leaves the existing
sequence untouched:

1. The early probe runs only when the gate has something to ask (and `!o.NeverAttach`). Whether
   it does is computed offline from the workspace config, the record and the cached pack set. When
   nothing changed, no early probe runs and the launch follows today's sequence (keeping
   attach-without-prompt behavior unchanged).
2. When the gate has something to ask, the launch takes `locks/<cname>.lock`, runs the orphan
   sweep (`reapOrphanedJailsSnapshot`) and then `probeRunningContainer` (using the sweep's cached
   live set when known, as `runContainer` does today) under the lock, and **releases the lock
   before prompting**. This preserves both the sweep's host-services guard and the unlocked-prompt
   rule of [`LA-D3`](../reference/live-config-apply.md#LA-D3) and
   [`LA-D9`](../reference/live-config-apply.md#LA-D9). An unknown runtime answer refuses here,
   before prompting, as it does today. A running jail sends the launch down today's attach path
   unchanged, where attach-only refusals (`TrialLayer`, `--update`, `refuseUnkeptJail`) and the
   attach gate run per [`LA-D9`](../reference/live-config-apply.md#LA-D9).
3. On a fresh launch the prompt runs unlocked. After `refreshPacks()`, staging, pin preparation,
   channel, grant and daemon composition, `runContainer`'s existing lock loop runs as today: it
   takes `locks/<cname>.lock` again, sweeps again, probes again and checks `launch.probe_keeper`.
   After a prompt, `freshLaunchAfterPrompt` ([`LA-D3`](../reference/live-config-apply.md#LA-D3))
   refuses a fresh start if another launch started the jail meanwhile.

The cost is one extra sweep and container probe, paid only on launches that prompt. Removing the
later pair is out of scope, because it would move the sweep's guard out from under the lock again.

### 3.2 The early gate and its post-stage re-check ([ECA-D2](#ECA-D2))

- **Placement.** On a fresh launch, `checkConfigChanges` runs after the hard refusals (and, on
  container backends, after the early running-container answer) and before `refreshPacks()`,
  except when a selected remote Git pack has never been fetched yet (no cached metadata on disk),
  in which case its first launch waits for `refreshPacks()` before prompting ([ECA-D4](#ECA-D4)).
  `--dry-run` and sealed builds (`o.Sealed`) stay exempt. Every config, setup and declaration
  refusal that runs before the gate today still runs before it
  ([§3.3](#33-refusals-that-run-before-the-gate-eca-d3)).
- **Offline pack resolution.** Before staging, the gate's loophole set comes from the effective
  pack list (user scope plus workspace-selected embedded packs), resolved with no network I/O.
- **One writer for the record.** `runConfigGate` still owns the prompt and the in-memory approval
  (`approvedScopes`, approved grants, call-broker cells, HTTP bindings, workspace mounts). The host
  approval files under `paths.ApprovalsDir()` are written once, after every part has passed (and
  after any post-refresh delta re-ask under [OQ-ECA1](#OQ-ECA1)); an `N`, a Ctrl-C or a refusal
  records nothing.
- **Re-check after staging.** Under `locks/<cname>.lock` (on container backends) and before config
  artifacts are written, a container is created or `macos-user` mounts are applied, the launch
  checks: `gateReadIsLoaded` (the workspace config is the one the gate read),
  `sameWorkspaceMounts` (planned mounts match approved mounts), a digest of the staged packs'
  gate-relevant loophole fields against the digest the early gate evaluated, and
  `freshLaunchAfterPrompt` ([`LA-D3`](../reference/live-config-apply.md#LA-D3)) on container
  backends when a prompt was shown. A digest mismatch from a local pack edited mid-launch refuses
  with relaunch advice; a digest mismatch from a remote Git pack refresh re-asks once about the
  changed loophole delta before recording the approval ([OQ-ECA1](#OQ-ECA1)).
- **Grants reach composition directly.** Because the gate precedes `launch.channel` and
  `launch.jail_daemons`, those phases read the approved grants, and `recomposeForApprovedGrants`
  is no longer needed on the common path.
- **Startup DAG.** [`DAG-D2`](concurrent-startup-dag.md#DAG-D2)'s serial gate moves ahead of
  `refresh_configured_packs` and `stage_packs` when that wiring is built;
  [`DAG-D3`](concurrent-startup-dag.md#DAG-D3) (no prompt inside a concurrent node) is unchanged.

### 3.3 Refusals that run before the gate ([ECA-D3](#ECA-D3))

Request constraint 1 requires hard refusals, including invalid config and unsupported settings,
to stop the launch before it asks anything. Several refusals between `refreshPacks()` and today's
gate are such refusals, and some of them read pack declarations or have side effects. Moving the
gate up must not move them behind it. The rule (designer's decision): every config, setup and
declaration refusal that runs before the gate today runs before the early gate, against the same
inputs the gate reads and without host-mutating side effects before approval.

- **Refusals that read only config, workspace, env, flags or setup** are hoisted ahead of the early
  gate unchanged. On `macos-user` these are the missing-backend refusal (`MacosUserRun == nil`),
  `refuseUnsupportedMiseStore`, and `pendingWorkspaceMounts` (which reads the workspace config
  through the gate's own seam so workspace mounts are sited before asking). On both paths, this
  covers `repoinstr.Resolve` (the refusal half of `applyRepoInstructions`, which reads only `cfg`
  and `o.Workspace`) and the env/flag/runtime refusal guards of `selectCachedGood` (`--update`,
  in-jail, missing capture store, or read-only-bind-unsupported runtime when `CachedGoodEnv` is
  set; its pack-matching half only warns and never refuses). Sealed launches (`o.Sealed`, including
  `commitHome`) and `--dry-run` stay exempt from the gate.
- **Refusals that read pack declarations** run in read-only form before the gate against the
  offline-resolved effective pack set, and run again against the staged set after
  `launch.stage_packs`.
  - On `macos-user`, `planMacosUserCtxMounts(cfg, packs)` is the
    [`DP-D15`](../reference/declaration-parity.md#DP-D15) refusal that the call-site comment places
    "before the approval prompt, a host service or any staging", covering both config/workspace
    mounts and pack-contributed mounts.
  - Beside it, `planMacosUserCacheRelocations(ctxLinks)` is **pack-dependent and side-effecting**,
    even though `config.LoadCacheRelocations` reads user config alone: `macosuser.SiteCacheRelocations`
    checks each relocation target for overlap with `ctxLinks` from `planMacosUserCtxMounts(cfg, packs)`
    (which includes pack-contributed context sources), and on non-dry-run launches the real planner
    then creates missing target directories (`ensureMacosRelocationTargets`) and grants sandbox
    ACLs (`grantRelocationTarget`). Therefore, before the early gate, the launch runs only the
    read-only validation/siting half (`config.LoadCacheRelocations`, `resolveRelocationTarget`, and
    `macosuser.SiteCacheRelocations` against the offline `ctxLinks`) without creating directories
    or granting ACLs; after `launch.stage_packs`, it re-checks `SiteCacheRelocations` against the
    staged `ctxLinks` before any delta re-ask, and creates missing targets and grants ACLs only
    after the gate and any delta re-ask have passed.
  - On both paths, this group also covers `refuseNonPackTreeOverrides(packs)`, `launchChannel(cfg, packs)`
    provider composition refusals, and `resolveJailGrant(channel)` grant resolution refusals.
- **Runtime, attach, staging and keeper checks.**
  - Early container probe refusals (unknown runtime answer) run before prompting as part of
    [§3.1](#31-container-backends-probe-the-runtime-first-eca-d1). Attach-only refusals
    (`TrialLayer != nil`, `--update`, `refuseUnkeptJail`) stay on today's attach path, which the
    early probe enters whenever a running jail is found without prompting early.
  - Staging failures (`stageRunPacks` / `resolveRunPacks`) remain at `launch.stage_packs` after
    the early prompt (or after `refreshPacks()` on a never-fetched remote pack under
    [ECA-D4](#ECA-D4)) and abort before anything is recorded.
  - Keeper probes and waits — `arriveMacosUser` (the `macos-user` keeper arrival at
    `launch.prepare_pack_pins`, which probes live keeper state via `probeKeeper`, takes the arrival
    lock, and joins an active keeper's roster) and container `launch.probe_keeper` /
    `awaitPreviousKeeper` — are runtime keeper operations rather than unsupported-setting or
    declaration refusals. They stay after the early gate, so neither backend probes a keeper or
    mutates keeper/session state before approval.
- **After staging.** Two things can cause a pack-reading refusal to pass before the prompt and
  fail against the staged pack set: a remote Git pack whose `refreshPacks()` pulled changed
  declarations, or a local pack edited on disk between the offline pre-gate check and
  `launch.stage_packs` (the same mid-launch edit race
  [§3.2](#32-the-early-gate-and-its-post-stage-re-check-eca-d2)'s digest check catches for
  gate-relevant loophole fields). In either case, the post-stage refusal lands before any delta
  re-ask ([OQ-ECA1](#OQ-ECA1)), any cache-relocation target creation or ACL grant, any host service
  and any build, and nothing is recorded. A never-fetched remote Git pack's first launch waits for
  `refreshPacks()` before prompting ([ECA-D4](#ECA-D4)), so all of its refusals precede the
  prompt.
- **Build item.** The build enumerates every `return 1` between `refreshPacks()` and today's gate
  on each path, verifies each fits the classification above, and pins with call-site tests that
  every refusal in the first two groups still precedes the early gate.

### 3.4 Failure cases

| Case | Behavior |
| :--- | :--- |
| Runtime answer unknown (container) | Refuse before prompting, as today |
| Empty workspace config, no record | Silent pass and record write, as today |
| Workspace config edited between gate and lock | Refuse before any artifact or container, naming relaunch |
| Local pack edited between gate and staging | Digest mismatch refuses, naming relaunch; a newly invalid declaration (e.g. a `macos-user` context mount or cache relocation overlap) refuses at post-stage validation before any delta re-ask, target creation or host service, recording nothing |
| Another launch starts the jail during the prompt | `freshLaunchAfterPrompt` refuses the fresh start and names relaunch-to-attach |
| Ctrl-C at the prompt | Exits before any refresh, pack tree, relocation directory creation or keeper arrival; the early probe's lock was already released; nothing recorded |
| A refreshed remote pack adds an undeliverable `macos-user` mount or relocation overlap | The post-stage context-mount / relocation siting check refuses before any delta re-ask, target creation or host service; nothing recorded |

### 3.5 What done looks like

- On a fresh container launch and on every `macos-user` launch, `checkConfigChanges` runs before
  `refreshPacks()`, `launch.stage_packs`, `launch.prepare_pack_pins`, `launch.channel`,
  `launch.jail_grant`, `launch.jail_daemons` and `launch.probe_keeper` (and `arriveMacosUser` on
  `macos-user`), except on a never-fetched remote Git pack's first launch where cached metadata
  does not yet exist ([ECA-D4](#ECA-D4)).
- Call-site order tests on both paths enforce the amended constraint 5 ordering:
  - On container backends, when the gate has something to ask (and `!o.NeverAttach`),
    `holdLaunchLock` → `reapOrphanedJailsSnapshot` → `probeRunningContainer` → lock release runs
    before the unlocked `checkConfigChanges` prompt, and `checkConfigChanges` runs before
    `refreshPacks()`, `launch.stage_packs`, `launch.prepare_pack_pins`, `launch.channel`,
    `launch.jail_grant`, `launch.jail_daemons` and `launch.probe_keeper`.
  - On `macos-user`, `checkConfigChanges` runs before `refreshPacks()`, `launch.stage_packs`,
    `launch.prepare_pack_pins` (including `arriveMacosUser`), `launch.channel`, `launch.jail_grant`
    and `launch.jail_daemons`, while every pre-gate refusal in
    [§3.3](#33-refusals-that-run-before-the-gate-eca-d3) (including offline `planMacosUserCtxMounts`
    and read-only `SiteCacheRelocations`) still precedes it, and cache-relocation target creation
    and ACL grants follow approval and post-stage siting.
- TOCTOU tests cover a mid-launch config edit, a local-pack metadata change (both loophole digest
  and pack-dependent `macos-user` mount/relocation refusal), a remote-refresh loophole delta
  re-ask, and attaches with changed and unchanged config.

---

## 4. Decision Ledger

The `ECA-D*` rows are designer's decisions from the operator request; the owner may overturn any
of them. [OQ-ECA1](#OQ-ECA1) is the owner's ruling, quoting the recorded `answer_detail` verbatim
with the commit that carries it.

| ID | Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="ECA-D1"></a>`ECA-D1` | **Designer's decision (reversible by owner):** On container backends, when the gate has something to ask (and `!o.NeverAttach`), an early orphan sweep and `probeRunningContainer` run under `locks/<cname>.lock` ahead of `refreshPacks()`. The lock is released before the prompt, and today's locked sweep, probe and `freshLaunchAfterPrompt` still run afterwards. The early gate follows the early probe's answer, so attaches keep [`OQ-LA4`](../reference/live-config-apply.md#OQ-LA4), [`LA-P3`](../reference/live-config-apply.md#LA-P3), [`LA-D9`](../reference/live-config-apply.md#LA-D9) and [`LA-D14`](../reference/live-config-apply.md#LA-D14); it precedes `launch.probe_keeper` and every slow phase, amending saved request constraint 5 under F7. | 2026-12-18 | [§3.1](#31-container-backends-probe-the-runtime-first-eca-d1), [§3.5](#35-what-done-looks-like) | Yes |
| <a id="ECA-D2"></a>`ECA-D2` | **Designer's decision (reversible by owner):** One early gate fed by offline effective-pack resolution, a single atomic record write, and a post-stage re-check under the launch lock (config read, workspace mounts, pack-gate digest, `freshLaunchAfterPrompt`). | 2026-12-18 | [§3.2](#32-the-early-gate-and-its-post-stage-re-check-eca-d2) | Yes |
| <a id="ECA-D3"></a>`ECA-D3` | **Designer's decision (reversible by owner):** Every config, setup and declaration refusal that runs before the gate today runs before the early gate without pre-approval host mutations. Config/setup/env/flag refusals (`MacosUserRun == nil`, `refuseUnsupportedMiseStore`, `pendingWorkspaceMounts`, `repoinstr.Resolve`, `selectCachedGood` guard refusals) are hoisted. Pack-dependent refusals (`planMacosUserCtxMounts`, read-only `SiteCacheRelocations` over offline `ctxLinks`, `refuseNonPackTreeOverrides`, `launchChannel`, `resolveJailGrant`) run against offline-resolved packs before the gate and again against staged packs afterward; cache-relocation target creation and ACL grants wait until after approval and post-stage siting. Keeper probes (`arriveMacosUser`, `launch.probe_keeper`, `awaitPreviousKeeper`) stay after the gate. Any post-stage refusal (whether from a remote refresh or a mid-launch local pack edit) lands before any delta re-ask, target creation or host service. | 2026-12-18 | [§3.3](#33-refusals-that-run-before-the-gate-eca-d3) | Yes |
| <a id="ECA-D4"></a>`ECA-D4` | **Designer's decision (reversible by owner):** A selected remote Git pack that has never been fetched has no cached metadata, so its first launch waits for `refreshPacks()` before prompting. This fallback appeared in the designer's leaning for option B in the draft, not in the owner's answer. | 2026-12-18 | [§2](#2-the-pack-derived-half-of-the-gate), [§3.2](#32-the-early-gate-and-its-post-stage-re-check-eca-d2) | Yes |
| <a id="OQ-ECA1"></a>[`OQ-ECA1`](#OQ-ECA1) | **Owner ruling, 2026-12-18 (`answer_head` `2a6e4c1c05284ffd604be99a208b7254da75d3a7`), option B.** Moves the fresh-launch config-change approval gate ahead of pack refresh, staging, pin preparation, channel composition and keeper probes, prompting early from cached pack metadata and re-asking only if a refreshed remote Git pack changes a gate-relevant loophole field; verbatim `answer_detail` quoted immediately below (the never-fetched-pack fallback is designer's [`ECA-D4`](#ECA-D4)). | 2026-12-18 | [§2](#2-the-pack-derived-half-of-the-gate), [§3.2](#32-the-early-gate-and-its-post-stage-re-check-eca-d2) | Yes |

Verbatim owner ruling (`answer_head` `2a6e4c1c05284ffd604be99a208b7254da75d3a7`):

```text
Moves the fresh-launch config-change approval gate ahead of pack refresh, staging, pin preparation, channel composition and keeper probes. Prompts early from cached pack metadata and re-asks only if a refreshed remote Git pack changes a gate-relevant loophole field (OQ-ECA1: B).
```
