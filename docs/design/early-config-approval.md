---
title: "Prompting for config approval early in `yolo` launch"
date: 2026-12-18
status: draft
stage: DESIGN
next: "Owner ruling on OQ-ECA1"
tags: [design, config, approval, startup, packs, attach]
summary: "Moves the fresh-launch config-change approval gate ahead of pack refresh, staging, pin preparation, channel composition and keeper probes. One owner question remains: what the early gate does when a remote Git pack's refresh can change the loophole declarations the gate reads."
vantage:
  status-chip: true
design-audit:
  content-sha256: "e42d30192ac7d7d05acbd5f6157b5e5ae1acb9156beb17713b43f40c9805f6e6"
  open-oqs:
    - OQ-ECA1
---

# Prompting for config approval early in `yolo` launch

**Status:** 2026-12-18. Draft from an operator request; nothing built. Tree facts verified at
`3a1a59f92`.

> **In short.** The config-change gate can move ahead of `refreshPacks()`, `launch.stage_packs`,
> `launch.prepare_pack_pins`, `launch.channel`, `launch.jail_grant`, `launch.jail_daemons` and
> `launch.probe_keeper` on fresh launches. On container backends it stays behind the orphan
> sweep and the running-container probe, which move up with it, because standing attach rulings
> need that answer first ([ECA-D1](#ECA-D1)). The one thing that needs the owner: part of the gate reads
> pack loophole declarations, and a remote Git pack that follows a branch is fetched again on
> every fresh launch, so a refresh can change what the gate showed ([OQ-ECA1](#OQ-ECA1)).

**Why it matters.** Today a fresh launch with a changed workspace config makes the user wait
through remote pack probes, staging, pin resolution, channel and daemon composition and the
keeper probe, then answer `y/N`, then wait again.

**Start at:** [§2 The pack-derived half of the gate](#2-the-pack-derived-half-of-the-gate).

**Needs your ruling:** [OQ-ECA1](#OQ-ECA1).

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
- **`macos-user`.** Context-mount planning (`planMacosUserCtxMounts`), cache relocation and host
  CAS, then `checkConfigChanges`. The comment at that call site states this backend has no
  attach: every invocation is a fresh sandbox.

Three tree facts narrow the work:

1. **Builds and captures already follow the gate.** `launch.prepare_pack_pins` notes fork pins
   (`noteForkPins`), patched trees and cached-good selection; the fork and extension builds
   themselves (`runForkBuildSlotAndRefusals`) and the installer captures
   (`autoCaptureInstallerPrograms`, `autoCaptureMacosUser`) already run after
   `checkConfigChanges` on both paths.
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
For these two pack kinds an early prompt can show a scope or grant set that the refreshed pack
then changes. How to handle that trades an always-early prompt against a single prompt, which is
a product call ([OQ-ECA1](#OQ-ECA1)). The request's constraint 3 anticipates exactly this choice.

Refreshing a pack before asking does not widen trust: remote packs come only from the user's own
config, never from the workspace ([`WP-D1`](../reference/workspace-packs.md#WP-D1)). The question
is only latency against prompt count.

---

## 3. The settled shape

These are designer's decisions from the operator request; the owner may overturn any of them.

### 3.1 Container backends probe the runtime first ([ECA-D1](#ECA-D1))

A container launch cannot tell a fresh launch from an attach without asking the runtime. With a
changed workspace config, the two differ by standing owner ruling: a fresh launch refuses a
non-interactive run and aborts on `N`, while an attach runs the same gate with live-apply outcomes,
starts its session on `N` ([`LA-D14`](../reference/live-config-apply.md#LA-D14)) and only prints
a notice when non-interactive ([`LA-D9`](../reference/live-config-apply.md#LA-D9),
[`OQ-LA4`](../reference/live-config-apply.md#OQ-LA4),
[`LA-P3`](../reference/live-config-apply.md#LA-P3)). Prompting before the probe would overturn
those rulings, so the request's "before … image/keeper probes" is read as: before
`launch.probe_keeper` and every slow phase, after the running-container probe. The build hoists
`launch.reap_orphaned_jails` and `launch.probe_running_container` (`probeRunningContainer`) ahead
of `refreshPacks()`, keeping the sweep ahead of the probe as today; `tryFastWarmAttachPacks`
already consults the running jail at that point, so this adds no new kind of pre-refresh work. An
unknown runtime answer refuses before prompting, as it does today. The hoisted probe runs before
the launch lock is taken, so `freshLaunchAfterPrompt` re-probes under the lock
([`LA-D3`](../reference/live-config-apply.md#LA-D3)).

### 3.2 The early gate and its post-stage re-check ([ECA-D2](#ECA-D2))

- **Placement.** On a fresh launch, `checkConfigChanges` runs after the hard refusals and the
  running-container answer and before `refreshPacks()`, except where
  [OQ-ECA1](#OQ-ECA1)'s ruling defers it. On `macos-user`, `refuseUnsupportedMiseStore` and the
  missing-backend refusal move ahead of it, since neither reads pack state. `--dry-run` and sealed
  builds stay exempt.
- **Offline pack resolution.** Before staging, the gate's loophole set comes from the effective
  pack list (user scope plus workspace-selected embedded packs), resolved with no network I/O.
- **One writer for the record.** `runConfigGate` still owns the prompt and the in-memory approval
  (`approvedScopes`, approved grants, call-broker cells, HTTP bindings, workspace mounts). The host
  approval files under `paths.ApprovalsDir()` are written once, after every part has passed; an
  `N`, a Ctrl-C or a refusal records nothing.
- **Re-check after staging.** Under `locks/<cname>.lock`, before config artifacts are written,
  a container is created or `macos-user` mounts are applied, the launch checks:
  `gateReadIsLoaded` (the workspace config is the one the gate read), `sameWorkspaceMounts`
  (planned mounts match approved mounts), a digest of the staged packs' gate-relevant loophole
  fields against the digest the early gate evaluated, and `freshLaunchAfterPrompt`
  ([`LA-D3`](../reference/live-config-apply.md#LA-D3)) on container backends when a prompt was
  shown. A digest mismatch from a local pack edited mid-launch refuses with relaunch advice; a
  mismatch from a remote refresh follows [OQ-ECA1](#OQ-ECA1).
- **Grants reach composition directly.** Because the gate precedes `launch.channel` and
  `launch.jail_daemons`, those phases read the approved grants, and `recomposeForApprovedGrants`
  is no longer needed on the common path.
- **Startup DAG.** [`DAG-D2`](concurrent-startup-dag.md#DAG-D2)'s serial gate moves ahead of
  `refresh_configured_packs` and `stage_packs` when that wiring is built;
  [`DAG-D3`](concurrent-startup-dag.md#DAG-D3) (no prompt inside a concurrent node) is unchanged.

### 3.3 Failure cases

| Case | Behavior |
| :--- | :--- |
| Runtime answer unknown (container) | Refuse before prompting, as today |
| Empty workspace config, no record | Silent pass and record write, as today |
| Workspace config edited between gate and lock | Refuse before any artifact or container, naming relaunch |
| Local pack edited between gate and staging | Digest mismatch refuses, naming relaunch |
| Another launch starts the jail during the prompt | `freshLaunchAfterPrompt` refuses the fresh start and names relaunch-to-attach |
| Ctrl-C at the prompt | Exits before any refresh, pack tree or lock; nothing recorded |

### 3.4 What done looks like

- On a fresh container launch and on every `macos-user` launch, `checkConfigChanges` runs before
  `refreshPacks()`, `launch.stage_packs`, `launch.prepare_pack_pins`, `launch.channel`,
  `launch.jail_grant`, `launch.jail_daemons` and `launch.probe_keeper`, except where [OQ-ECA1](#OQ-ECA1) defers it.
- Call-site order tests on both paths fail if the gate moves back behind any of those phases, and
  TOCTOU tests cover a mid-launch config edit, a local-pack metadata change, and attaches with
  changed and unchanged config.

---

## 4. Open questions

1. 💬 <a id="OQ-ECA1"></a>**OQ-ECA1: When a remote Git pack is due a refresh, does the early gate wait for it, or prompt first and re-ask only if the refresh changed what it showed?**

   Sam's user config selects a remote Git pack that follows its `main` branch. With a zero
   refresh cooldown ([`OQ-PF1`](../reference/pack-system.md#oq-pf1)), every fresh launch fetches
   it before staging, and a new commit can add a brokered loophole or change a grant, which
   changes the scope or grant part of the gate.

   - **A. Wait for the refresh only when one is due.** Launches whose packs are all embedded,
     local or pinned-and-cached prompt early; a launch with a never-fetched or branch-following
     pack prompts after `refreshPacks()` but still before staging finishes. Always one prompt.
   - **B. Prompt early from cached metadata; re-ask only on change.** Every fresh launch prompts
     before `refreshPacks()`. If the refreshed pack changed a gate-relevant loophole field, the
     launch asks once more about that delta before anything is recorded. Usually one prompt,
     occasionally two.
   - **C. Prompt early; refuse on change.** As B, but a changed field refuses the launch and names
     relaunch, which then prompts with the new metadata. Always one prompt per launch, but an
     upstream change costs a relaunch.

   <!-- vantage: question id=OQ-ECA1 leaning="B (Prompt early from cached metadata; re-ask only on change) — every fresh launch answers at once, the record stays atomic, and the second prompt appears only when an upstream pack changed a loophole the gate shows." -->

   _Leaning:_ B — every fresh launch answers at once, the record stays atomic, and the second
   prompt appears only when an upstream pack changed a loophole the gate shows. A never-fetched
   pack has no cached metadata, so under B its first launch behaves as A.

   **Answer:**
   > _(empty — fill in when decided)_

---

## 5. Decision ledger

The `ECA-D*` rows are designer's decisions from the operator request; none is an owner ruling,
and the owner may overturn any of them.

| ID | Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="ECA-D1"></a>`ECA-D1` | **Designer's decision (reversible by owner):** On container backends the orphan sweep and `probeRunningContainer` move ahead of `refreshPacks()` and the early gate follows their answer, so attaches keep [`OQ-LA4`](../reference/live-config-apply.md#OQ-LA4), [`LA-P3`](../reference/live-config-apply.md#LA-P3), [`LA-D9`](../reference/live-config-apply.md#LA-D9) and [`LA-D14`](../reference/live-config-apply.md#LA-D14); it precedes `launch.probe_keeper` and every slow phase. | 2026-12-18 | [§3.1](#31-container-backends-probe-the-runtime-first-eca-d1) | No |
| <a id="ECA-D2"></a>`ECA-D2` | **Designer's decision (reversible by owner):** One early gate fed by offline effective-pack resolution, a single atomic record write, and a post-stage re-check under the launch lock (config read, workspace mounts, pack-gate digest, `freshLaunchAfterPrompt`). | 2026-12-18 | [§3.2](#32-the-early-gate-and-its-post-stage-re-check-eca-d2) | No |
