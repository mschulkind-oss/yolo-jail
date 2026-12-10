---
title: "Mac at d7066a180: a seatbelt-self workspace inside your home gets no fork builds, because the host's build gate asks the yolo account's preconditions, whose workspace-location rule a home workspace fails"
date: 2026-12-09
tags: [lab-report, macos, seatbelt, macos-user, fork-builds, capture]
summary: "The owner's ~/code/forms launch, with yolo installed at d7066a180, was refused at provisioning. All 15 fork-built programs (pi, pi-profiler, tillr and its siblings, statemap, flapboard) said 'the launch that started this jail built no <bin> (a launcher older than the fork route, or a jail with no capture store)', and the host log has no launch.fork_builds span. The same installed yolo in a config-free workspace under /Users/Shared built pi and ran it. The macos-user arm of run.go runs the fork-build slot only when macosUserPreflight() holds, and skips it silently otherwise, expecting the backend's own refusal to follow. macosUserPreflight calls macosuser.PreflightLaunch, which walks unmetLaunchPrecondition, the yolo account's whole list, not selfModePreconditionIDs. For /Users/matt/code/forms the first unmet one is 'workspace-location' (PreconditionNeutralGround), a rule run-as-you mode does not ask, so no refusal follows and the launch goes on with no builds. autoCaptureMacosUser shares the gate. The design says a run-as-you workspace may be anywhere, including your home."
---

# Mac at `d7066a180`: a `seatbelt-self` workspace in your home gets no fork builds

**Checked 2026-12-09 on the owner's Mac** (macOS 26.5, darwin/arm64), with `yolo` installed at
`d7066a180` by `just install` (`just-install.txt`). The owner asked why their `~/code/forms`
launch failed. Nothing in yolo was changed.

One config change was made in the owner's dotfiles first, at their request. On the work
machines `copilot-auth` replaces the `copilot` pack (dotfiles `e1e6c00106`), because Copilot
1.0.93+ is refused in `seatbelt-self`
([2026-12-09](2026-12-09-mac-seatbelt-self-editor-floor-and-agent-env.md#5-930c79f69-the-capture-read-fence-accepts-eperm-confirmed-live)),
and a refused program stopped every launch. After it, `yolo config check` reported 0 failed.

## Observed

### 1. `~/code/forms` gets no fork builds; a workspace under `/Users/Shared` does

| Launch, installed `yolo` at `d7066a180`, stdin closed | Fork builds | Result |
| :--- | :--- | :--- |
| `~/code/forms` (`forms-launch.txt`) | **none run.** No `Waiting for this launch's builds…` line, and no `launch.fork_builds` span in `.yolo/logs/host-perf.log` | 15 lines of `⚠ <bin> is not available in this jail: the launch that started this jail built no <bin> (a launcher older than the fork route, or a jail with no capture store)`, then `program pi (pack pi): its install exited 1` and the provisioning refusal |
| `/Users/Shared/yolo/evidence/2026-12-09c/ws`, no workspace config (`plain-launch.txt`) | **run**: `build fork yolo-packs/pi-fork/pi: v1.9.0 …`, 7 of 7 | rc 0. No "not available" line, and `pi --version` ran |

The `forms` launch was a fresh one: it started its own keeper, and `yolo ps` listed no
`forms` session. So it was not an attach.

### 2. The cause: the build gate asks the account mode's preconditions

The macos-user arm in `internal/cli/run/run.go` (lines 887–896) runs the fork-build slot only
behind a check:

```go
} else if o.macosUserPreflight() {
	o.addPackTreePins(staged.packs, rt)
	if code := o.runForkBuildSlotAndRefusals(cfg, rt, repoRoot); code != 0 {
```

Its comment says the slot is skipped "never for a launch the backend's own first steps are
about to refuse … Skipped silently, the backend's refusal follows."

`macosUserPreflight` (`internal/cli/run/autocapture.go:123`) returns
`macosuser.PreflightLaunch(probes(), o.Workspace)`. That is
`unmetLaunchPrecondition(p, workspace)` (`internal/macosuser/preconditions.go:404`), which walks
**every** entry of `LaunchPreconditions()`. These are the yolo account's preconditions.
Run-as-you mode asks only `selfModePreconditionIDs` (`unmetSelfModePrecondition`, same file):
macOS, not root, Seatbelt, and the staging root's three. Its comment says it asks no
neutral-ground rule, because a workspace may be anywhere, as
[the design's ruled model](../design/macos-user-model.md#7-the-ruled-model-two-modes-one-profile)
says.

**Measured.** A temporary test in `internal/macosuser`, removed afterwards
(`preflight-diag.txt`), asked both workspaces:

| Workspace | `PreflightLaunch` | First unmet precondition |
| :--- | :--- | :--- |
| `/Users/matt/code/forms` | **false** | `workspace-location` (`PreconditionNeutralGround`) |
| `/Users/Shared/yolo/evidence/2026-12-09c/ws` | true | none |

So for a workspace in your home, the host decides that the backend is about to refuse, and
builds nothing. The run-as-you backend then asks its own shorter list, which holds, and does
not refuse. The launch goes on with no fork deliveries, and the sandbox's launchers report the
generic "built no <bin>" reason.

`autoCaptureMacosUser` (`autocapture.go:112`) returns early on the same `macosUserPreflight()`.
So in such a workspace, a program installed with `via: "installer"` is not captured either
(from the code; not measured separately here).

**Why the earlier checks missed it.** Every Mac witness in the
[2026-12-08](2026-12-08-mac-seatbelt-self-read-write-mounts-from-home.md) and
[2026-12-09](2026-12-09-mac-seatbelt-self-editor-floor-and-agent-env.md) reports used a
workspace under `/Users/Shared/yolo/evidence/`, which passes the account's location rule.

### 3. Also seen

- The `forms` launch printed `aws-broker will not start, because you have not approved what it
  may reach. Launch again and approve the config change when yolo asks.` With stdin closed,
  that is expected. The approval is the owner's step.
- `~/code/forms/yolo-jail.toml` names four `mounts` that do not exist on this Mac
  (`~/projects/crawl_slack/`, `~/code/hs-context-library/`, `~/code/hs_docs/`,
  `~/code/custom_flows/`). Each is skipped with a warning. Its comment says the file is for
  "the NVIDIA A10G ORCA dev box".

### 4. `f43c2ae0a` (a mode-aware preflight), confirmed live on 2026-12-10

Checked with a dev bundle at `0b73f4b65` (`/Users/Shared/yolo/evidence/2026-12-10a/`:
`HEAD.txt`, `launcher.txt`), in the owner's `~/code/forms`, stdin closed, with no
`YOLO_ALLOW_MISSING_PROGRAMS`:

- **The first try stopped at pack staging**, on content outside yolo (`forms-launch.txt`):
  `Packs yolo-packs/matt and mschulkind-oss/tillr both put a different file at
  ~/.pi/agent/extensions/tillr-status.ts`. The owner's dotfiles already carried the fix
  upstream (`18d246ea1d`, "drop duplicate tillr-status.ts contribution (TILLR-100)"), and the
  local clone, which is the pack source, had not pulled it. After a pull (`dotfiles-HEAD.txt`),
  it launched.
- **The second launch exited 0** (`forms-launch-2.txt`):
  - the build slot ran ("program builds 13 programs from a pack's own tree…", `build program
    mschulkind-oss/flapboard/flapboard …`, `copied program mschulkind-oss/tillr/tillr …`);
  - and `.yolo/logs/host-perf.log` now holds `launch.fork_builds` spans;
  - no `is not available` line;
  - `pi --version` printed `1.9.0`, and `flapboard --version` printed `flapboard dev`;
  - `launch.macos_user` took `78.400s`.

The Copilot refusal no longer stops this launch either, since the owner's work config now
selects `copilot-auth` rather than `copilot` (dotfiles `4ecb893ded`).

## Fixed and committed

Nothing in yolo. The owner's dotfiles change is above.

## Open

1. **Fixed by `f43c2ae0a`, confirmed live on 2026-12-10** ([section 4](#4-f43c2ae0a-a-mode-aware-preflight-confirmed-live-on-2026-12-10)). Was: **make the macos-user build and capture gate mode-aware.** *Decision needed* on the shape:
   - `macosUserPreflight` asks the launch's mode: `unmetSelfModePrecondition`'s list for
     run-as-you, and the full list only for the account;
   - or `PreflightLaunch` takes the mode.

   **Tests first.** A run-as-you launch with a workspace inside a temporary home runs the
   fork-build slot and the auto-capture, and an account-mode launch with the same workspace
   still skips both. Pin the call site in `run.go`, not only the helper.
2. **The silent skip.** *Decision needed:* when the gate says no and the backend then does not
   refuse, should the launch say why no builds were made, rather than leave each launcher's
   "a launcher older than the fork route" guess?

## Evidence

All of it is under `/Users/Shared/yolo/evidence/2026-12-09c/`:

| File | Contents |
| :--- | :--- |
| `HEAD.txt`, `just-install.txt` | the commit installed, and the install |
| `forms-launch.txt` | the `~/code/forms` launch: no builds, 15 "not available", the provisioning refusal |
| `plain-launch.txt`, `ws/` | the config-free workspace's launch: builds run |
| `preflight-diag.txt` | the temporary test's output for both workspaces |
