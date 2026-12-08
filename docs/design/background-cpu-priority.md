---
title: "Yielding the CPU: default-on idle CPU priority for Linux Podman jails"
date: 2026-12-08
status: in-review
stage: DESIGN
next: "Rule OQ-BCP1 — decides how background CPU priority composes with mapped resource groups"
tags: [resources, cpu, cgroups, systemd, podman, latency, performance]
summary: "Default-on background CPU priority (CPUWeight=idle / cpu.idle=1) for Linux rootless Podman jails via a dedicated runtime systemd user slice (yolo-jails.slice), with an explicit user-scope opt-out (machine.resources.cpu_priority = \"normal\"), graceful degradation with non-suppressible disclosure when systemd user manager or cpu.idle is unavailable, and explicit composition rules with resource_groups."
vantage:
  status-chip: true
design-audit:
  content-sha256: "c46ff2dcd95c8de4fdc6231abaf0b5fc6d1f3bbc5898197dd7019fefd0690b03"
  open-oqs:
    - OQ-BCP1
---

# Yielding the CPU — default-on idle CPU priority for Linux Podman jails

**Status:** 2026-12-08. Nothing built. Codebase citations verified against `d4170e8d1`; desktop wakeup-latency evidence is from Flapboard ticket `YOLO-JAIL-18` (2026-12-08 measurement on `matt-desktop`).

> **In short.** Placing Linux rootless Podman jails in a dedicated runtime user slice (`yolo-jails.slice`) with `CPUWeight=idle` (`cpu.idle=1`) lets interactive desktop wakeups preempt heavy jail builds without imposing any CPU throughput cap, and works on stock systemd desktops with zero root setup. It should be on by default with an explicit user-scope opt-out (`machine.resources.cpu_priority = "normal"`).

**Why it matters.** Under heavy multi-jail load (load ~105 across 12 Podman jails on 32 CPUs), equal scheduling weight stalled interactive browser renderers at 1.68 ms average wakeup wait; setting `CPUWeight=idle` cut that by 33× to 0.051 ms at load 116 ([§1](#1-evidence-and-kernel-mechanism)).

**The shape.** One dedicated runtime systemd user slice (`yolo-jails.slice`), realized via `systemctl --user set-property --runtime` and passed to rootless Podman via `--cgroup-parent=yolo-jails.slice`, paired with one user-scope-only config key (`machine.resources.cpu_priority = "idle" | "normal"`).

**Cost.** Fresh unmapped Linux rootless Podman launches perform one cgroup read (and, on the first launch per login session, `systemctl --user` slice setup). Hosts without a systemd user manager, cgroup v2 `cpu.idle`, or rootless systemd-managed Podman degrade to normal CPU priority with a launch warning until opted out.

**Start at [§2](#2-slice-ownership-and-placement)** — the slice model, fast path, and failure degradation.

**Needs your ruling:** [OQ-BCP1](#OQ-BCP1).

**Reads with:** [`resource-groups.md`](resource-groups.md) (opt-in owner-managed slices that also pass `--cgroup-parent`), [`io-priority.md`](io-priority.md) (sibling responsiveness design for disk I/O), [`backend-parity.md`](../reference/backend-parity.md) (the six setup dispositions), [`declaration-parity.md`](../reference/declaration-parity.md) (P1 disclosure rule), [`Linux cgroup v2`](https://docs.kernel.org/admin-guide/cgroup-v2.html#cpu-interface-files), and [`systemd.resource-control(5)`](https://www.freedesktop.org/software/systemd/man/latest/systemd.resource-control.html).

---

## Terms this doc uses

- **Background CPU priority** *(coined here)* — marking a jail's cgroup subtree with Linux cgroup v2 `cpu.idle=1` (via systemd `CPUWeight=idle`) so its runnable threads yield to any non-idle task on the host while still consuming 100% of otherwise-idle CPUs.
- **Idle slice** *(coined here)* — `yolo-jails.slice`, the dedicated runtime systemd user slice yolo configures with `CPUWeight=idle` and passes to rootless Podman via `--cgroup-parent=yolo-jails.slice`.
- **Unmapped launch** — a launch for which `resource_groups` selects no owner slice (the default).
- **Mapped launch** — a launch for which `resource_groups` selects an owner-managed slice `<stem>.slice` and places the container under `<stem>-agent.slice` ([`resource-groups.md`](resource-groups.md#RG-R6)).
- **Honored, Warned, Refused** — the backend dispositions of [`backend-parity.md`](../reference/backend-parity.md#the-six-dispositions).

## 1. Evidence and kernel mechanism

### 1.1 Measured desktop impact (`YOLO-JAIL-18`)

On 2026-12-08, Flapboard ticket `YOLO-JAIL-18` (`project:sysadmin/agent`) measured interactive wakeup latency on `matt-desktop` (Linux, 32 CPUs, 12 active Podman jails):

| Condition | Host load / runnable tasks | Brave avg wakeup wait (10 s window) | Sway avg wakeup wait |
| :--- | :--- | :--- | :--- |
| Baseline (`nice=0`, `cpu.weight=100` for jails and desktop) | load ~105 (~94 runnable) | **1.68 ms** (33.69 s total wait) | 0.06 ms |
| `CPUWeight=idle` (`cpu.idle=1`) on `user@1000.service/user.slice` | load ~116 | **0.051 ms** | 0.050 ms |

Two findings from that measurement drive this design:

1. **Idle preemption crosses cgroup subtrees.** Brave renderers remained in `session-1.scope` while `cpu.idle=1` was set on `user@1000.service/user.slice`. Because an idle cgroup contributes negligible scheduling weight (`SCHED_IDLE`) to its parent, non-idle tasks anywhere in the hierarchy preempt idle cgroups on wakeup. Moving desktop GUI applications into `app.slice` is unnecessary.
2. **Stock rootless Linux desktops already delegate `cpu`.** Unlike the `io` controller required by [`resource-groups.md`](resource-groups.md#1-boundary-and-evidence) and [`io-priority.md`](io-priority.md#32-the-cgroup-io-controller), systemd's default `user@.service` ships with `Delegate=pids memory cpu`. Setting `CPUWeight=idle` on a user slice requires no root privileges, no `/etc/systemd` drop-in, and no kernel boot parameters on Linux ≥ 5.15 with systemd ≥ 252.

### 1.2 Why `cpu.idle=1` on a host slice rather than in-jail knobs

- **No throughput cap.** Unlike `machine.resources.cpus` (`--cpus` / `cpu.max`), `cpu.idle=1` never leaves CPUs idle when only jails are runnable.
- **Unforgeable from inside the jail.** Unlike `nice(19)` or `sched_setscheduler(SCHED_IDLE)` inside the container, `cpu.idle=1` lives on the host-side ancestor slice outside the container's cgroup namespace, so jail processes cannot raise their own priority back to normal.
- **Composes cleanly with `--cpus` and `yolo-cglimit`.** A container with both `--cpus` (`cpu.max`) and an idle parent slice stays below its CPU quota when idle and yields to desktop tasks under contention. Inside the container, `yolo-cglimit` ([`internal/cgd/ops.go`](../../internal/cgd/ops.go)) writes `cpu.weight` (1–10000) on child job cgroups; those weights continue to divide idle CPU cycles among sibling jobs inside the jail while the entire jail remains idle relative to the host desktop.

### 1.3 Non-goals

- **No host reconfiguration or `sudo`.** Yolo never edits `/etc/systemd`, never writes persistent unit files to `~/.config/systemd/user/`, and never touches `user.slice`, `app.slice`, or `session-*.scope` (matching [`io-priority.md`](io-priority.md#2-non-goals) Non-Goal 2).
- **No `yolo host` placement.** `yolo host -- <agent>` runs directly in the user's host terminal session and stays out of scope (matching [`io-priority.md`](io-priority.md#11-decision-ledger) `IO-D16`).
- **No host `nix-daemon` or keeper throttling.** Host Nix builders run under the shared `nix-daemon` outside the jail's cgroup tree; yolo never reconfigures `nix-daemon`. Likewise, yolo does not move the host launcher or the lightweight jail keeper scope ([`keeper_linux.go`](../../internal/cli/run/keeper_linux.go)) into `yolo-jails.slice`, so launch, attach, teardown, and broker replies stay responsive even when jails saturate every core.
- **No macOS CPU QoS mechanism in v1.** macOS setups (`podman` on macOS, Apple Container, `seatbelt-self`, `seatbelt-yolo-account`) have no Linux cgroup v2 hierarchy on the host; see [§4](#4-backend-and-platform-parity).

## 2. Slice ownership and placement

### 2.1 Dedicated runtime slice: `yolo-jails.slice`

The 2026-12-08 measurement mutated `user@1000.service/user.slice` directly as a quick experiment. Yolo **must not** do that in production: `user.slice` and `app.slice` own unrelated user services (compositors, audio daemons, portals, desktop apps) that must never be demoted to idle.

Instead, yolo owns a dedicated runtime slice under the user systemd manager: **`yolo-jails.slice`**.

```mermaid
flowchart TD
    root["/sys/fs/cgroup (cgroup v2)"]
    root --> sess["session-1.scope<br/>(desktop GUI: normal weight)"]
    root --> usvc["user@1000.service"]
    usvc --> app["app.slice<br/>(user apps, yolo keeper: normal weight)"]
    usvc --> yjs["yolo-jails.slice<br/>CPUWeight=idle (cpu.idle=1)"]
    yjs --> c1["libpod-jail1.scope<br/>(--cgroup-parent=yolo-jails.slice)"]
    yjs --> c2["libpod-jail2.scope<br/>(--cgroup-parent=yolo-jails.slice)"]
```

- **Creation and ownership (one writer).** Only the host `yolo` launcher configures `yolo-jails.slice`, and only through `systemctl --user set-property --runtime yolo-jails.slice CPUWeight=idle` followed by `systemctl --user start yolo-jails.slice`. Systemd slices are implicitly loadable without a static unit file, and `--runtime` writes only `/run/user/$UID/systemd/user.control/yolo-jails.slice.d/50-CPUWeight.conf`, which vanishes cleanly on logout/reboot without leaving persistent dotfiles. Yolo never writes `/sys/fs/cgroup/.../cpu.idle` directly.
- **Read-back verification.** Asking `systemctl --user` is not proof by itself (an older kernel or undelegated `cpu` controller can leave `cpu.idle` absent or `0`). After `start`, yolo resolves `ControlGroup` via `systemctl --user show --property=ControlGroup --value yolo-jails.slice`, locates the cgroup v2 mount from `/proc/self/mountinfo`, and verifies `<cgroup_root><ControlGroup>/cpu.idle` reads `1`. Only on verified `cpu.idle == 1` does yolo pass `--cgroup-parent=yolo-jails.slice` to `podman run`.
- **Warm-launch fast path.** Before invoking `systemctl --user`, if the launcher's own `/proc/self/cgroup` sits inside `user@<uid>.service`, yolo checks `<cgroup_root><user_service_path>/yolo-jails.slice/cpu.idle` directly with one read. If that file exists and reads `1`, the slice is already realized and idle, so the launcher skips `systemctl --user` altogether and emits `--cgroup-parent=yolo-jails.slice` (0 subprocesses on warm launches; unmeasured on a real host until built).
- **Concurrency and idempotency.** Multiple simultaneous `yolo` launches racing on cold start issue identical constant `set-property --runtime` and `start` requests serialized by `systemd --user` over D-Bus. No client-side lock file or resident coordinator is required.
- **Cleanup.** Yolo never stops or removes `yolo-jails.slice` on jail exit because sibling jails may share it, and `--runtime` state is automatically reclaimed by systemd when the user session ends.
- **Pre-existing user customizations on `yolo-jails.slice`.** Because `set-property --runtime` writes only the `CPUWeight` drop-in, any other persistent property a user placed on `yolo-jails.slice` is preserved. When the user opts out (`cpu_priority = "normal"`), yolo neither touches `yolo-jails.slice` nor passes `--cgroup-parent=yolo-jails.slice`.

### 2.2 Pipeline ordering and trigger

The pure planner (choosing whether idle CPU priority is requested, disabled, or superseded by a mapped resource group) is separated from the effectful shell (probing cgroupfs / calling `systemctl --user` and printing any disclosure).

- **Trigger:** Once per fresh Linux Podman container launch, **after** `resolveRuntime` (reusing the already-captured `o.podmanFacts` from `podman info --format json` with zero extra `podman` calls) and **after** `placeOrRefuseResourceGroup` ([`run.go`](../../internal/cli/run/run.go#L263)), and **before** `assembleRunCmd` emits container flags ([`assemble.go`](../../internal/cli/run/assemble.go#L796)).
- **Attach (`podman exec`):** An attach joins the running container's existing cgroup. It never creates or modifies `yolo-jails.slice` and never migrates a running container. Changing `machine.resources.cpu_priority` applies to **future fresh launches only** (matching [`OQ-RG4`](resource-groups.md#decision-ledger) and [`io-priority.md`](io-priority.md#52-the-launcher-one-decision-per-backend-and-the-disk-it-lands-on)).
- **Subprocess bound:** Each `systemctl --user` call uses a 10 s timeout (matching [`keeperspawn.go`](../../internal/cli/run/keeperspawn.go#L786)) and is never retried in a loop on the same launch.

### 2.3 Failure modes, rootful Podman, and nested jails

Because background CPU priority is **default-on** and is an advisory responsiveness lever rather than an isolation boundary, unavailability **degrades to normal CPU priority** (omitting `--cgroup-parent=yolo-jails.slice`) rather than refusing the launch. Per [`declaration-parity.md`](../reference/declaration-parity.md#the-principle-p1p4) P1 and [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way), degradation on a Linux host is **always disclosed** with a non-suppressible warning that names the cause and the opt-out command (`yolo config set machine.resources.cpu_priority normal --user`).

| Condition on Linux Podman | `systemctl` called? | Container `--cgroup-parent` | Launch behavior |
| :--- | :--- | :--- | :--- |
| Rootless Podman, `cgroupManager == "systemd"`, `cpu.idle == 1` verified | Fast path: no; cold path: yes | `--cgroup-parent=yolo-jails.slice` | Proceeds quietly (normal default) |
| Nested jail (`inContainer()` / `inJail()`) | **No** (zero host probes) | Omitted | Silent skip — no host user manager inside a container |
| Rootful Podman (`rootless == false`) | **No** | Omitted | Degrade + one-line disclosure (containers are outside user manager) naming opt-out |
| Non-systemd cgroup manager (`cgroupManager != "systemd"`, e.g. `cgroupfs`) or unreadable `podmanFacts` | **No** | Omitted | Degrade + one-line disclosure naming `cgroup_manager = "systemd"` and opt-out |
| No `systemctl`, no user bus (`XDG_RUNTIME_DIR` / `DBUS_SESSION_BUS_ADDRESS`), or non-systemd host | Attempted once or skipped on missing binary | Omitted | Degrade + one-line disclosure naming cause and opt-out |
| `set-property --runtime` or `start` fails (e.g. systemd < 252 rejects `CPUWeight=idle`) | Yes (once, 10 s bound) | Omitted | Degrade + one-line disclosure carrying `systemctl` stderr and opt-out |
| `cpu.idle` missing (kernel < 5.15, cgroup v1, or `cpu` undelegated) or reads `!= 1` | Yes (once) | Omitted | Degrade + one-line disclosure naming missing `cpu.idle` / delegation and opt-out |

> [!NOTE]
> Podman (`crun`) also accepts `--cgroup-conf cpu.idle=1` directly on a container without a systemd slice, which could in principle cover rootful or `cgroupfs` Podman on cgroup v2. Because `crun` hard-fails container creation if `cpu.idle` is absent on the kernel, v1 deliberately scopes placement to the verified `yolo-jails.slice` route and leaves `--cgroup-conf` unbuilt unless measured on a real host.

## 3. Configuration surface and opt-out

### 3.1 Key spelling, default, and scope

Designer choice (reversible by the owner): add **`machine.resources.cpu_priority`** (legacy JSONC canonical path: `resources.cpu_priority`) under `[machine.resources]`, symmetric with `machine.resources.io.priority` ([`io-priority.md`](io-priority.md#4-the-configuration-surface)):

```toml
# ~/.config/yolo-jail/config.toml (user scope only)
[machine.resources]
cpu_priority = "normal"   # default: "idle"
```

- **Allowed values:** `"idle"` (default) and `"normal"` (opt-out). Any other value (including empty string, booleans, or numbers) is refused by config validation (`yolo config check` and launch) naming `"idle"` and `"normal"`.
- **CLI editing verb:** `yolo config set machine.resources.cpu_priority normal --user` to opt out; `yolo config unset machine.resources.cpu_priority --user` (or setting `"idle"`) to restore the default.
- **User-scope only (`Scope: user`):** Workspace configs (`.yolo/config.toml`, `.yolo/config.local.toml`, legacy JSONC equivalents, and included workspace fragments) **must not** set `machine.resources.cpu_priority`. A repository must not promote its own jail to normal CPU priority and starve the host user's desktop. Config load/validation refuses it before merge (matching `resource_groups` in [`internal/config/load.go`](../../internal/config/load.go#L316)), naming the workspace file to edit and the host user-scope command.
- **Not inherited into nested jails:** `internal/config/inherit.go` excludes `cpu_priority` from both preflight and nested inherited config snapshots (matching `resource_groups` in [`inherit.go`](../../internal/config/inherit.go#L415)): host CPU scheduling priority has no authority inside a nested jail.
- **Existing configs:** Configs that omit `machine.resources.cpu_priority` require no migration and automatically receive `"idle"` on their next fresh Linux rootless Podman launch.

## 4. Backend and platform parity

Every new config key is classified across all four setups in [`internal/setupcensus/configkeys.go`](../../internal/setupcensus/configkeys.go) and the host notch in [`internal/render/configkeys.go`](../../internal/render/configkeys.go):

| Setup / notch | When unset (default) | When explicitly configured (`"idle"` or `"normal"`) | Census disposition |
| :--- | :--- | :--- | :--- |
| `podman-self` (Linux host, rootless systemd) | Applies `yolo-jails.slice` (`cpu.idle=1`) | Applies `"idle"` or opts out (`"normal"`) | `Honored` |
| `podman-self` (macOS VM) | Silent / not applicable | One-line warning: runs in a Linux VM; host macOS CPU scheduling is unaffected | `Warned` |
| `apple-container-self` (macOS VM) | Silent / not applicable | One-line warning: runs in a Linux VM; host macOS CPU scheduling is unaffected | `Warned` |
| `seatbelt-self` / `seatbelt-yolo-account` (`macos-user`) | Silent / not applicable | One-line warning: Linux cgroup v2 only in v1 | `Warned` |
| `yolo host` (host notch) | Silent / not applicable | Out of scope (disclosed in host config-key census; matches `IO-D16`) | Out of scope |

- **Agent briefing:** Deliberately **omitted** from the generated jail briefing (`briefedResourceLimits` in [`backendcaps.go`](../../internal/cli/run/backendcaps.go#L377)). Like podman's uniform `--pids-limit 32768`, background CPU priority imposes no throughput cap and is not actionable by the agent.
- **Observable status (`yolo check`):** On a Linux host, `yolo check` adds a read-only line reporting the effective `machine.resources.cpu_priority` setting (`idle (default)` or `normal (opted out)`), whether Podman is rootless with `cgroupManager = "systemd"`, and whether `yolo-jails.slice` currently reads `cpu.idle=1` (or, if not yet started in this session, whether `cpu.idle` exists on `user@<uid>.service` so the next launch can create it). `yolo check` never mutates systemd units and makes zero host probes when run inside a jail.

## 5. Composition with `resource_groups`

[`resource-groups.md`](resource-groups.md) defines opt-in owner-managed systemd slices (`resource_groups.default`, `workspaces`, `projects`). Two standing rules govern the interaction:

1. **Unconfigured `resource_groups` launches ([`OQ-RG3`](resource-groups.md#decision-ledger)).** Absent a `resource_groups` mapping, yolo never resolves owner groups, never probes `io.max` / block devices / `io` delegation, never creates `<stem>-agent.slice`/`<stem>-batch.slice`, and never moves the launcher process. Background CPU priority operates on a separate, non-throttling `cpu` controller slice (`yolo-jails.slice`) that needs no owner slice setup and does not move the launcher; it does not violate [`OQ-RG3`](resource-groups.md#decision-ledger)'s owner-group or I/O-cap boundary.
2. **Owner-managed parent slices are never rewritten ([`resource-groups.md` §2](resource-groups.md#2-ownership-and-placement-architecture)).** For a mapped launch (`<stem>.slice`), [`RG-R6`](resource-groups.md#RG-R6) already requires `--cgroup-parent=<stem>-agent.slice` on Podman (`resourceGroupContainerArgs` in [`resourcegroupplace.go`](../../internal/cli/run/resourcegroupplace.go#L222)). Because Podman accepts only one `--cgroup-parent`, a mapped launch **cannot** also pass `--cgroup-parent=yolo-jails.slice`, and yolo **must never** write `CPUWeight=idle` onto the owner-managed parent `<stem>.slice`.

That leaves one genuine policy choice for **mapped launches** when `machine.resources.cpu_priority` is `"idle"` (default):

- **Option A — Owner-managed slice governs (unmapped launches only use `yolo-jails.slice`).** When `resource_groups` places a launch in `<stem>-agent.slice`, yolo sets only the resource-group properties on the child slices and leaves CPU scheduling entirely to the owner's `<stem>.slice` hierarchy. The launch discloses that CPU priority is governed by `<stem>.slice` (and notes that setting `CPUWeight=idle` on `<stem>.slice` applies idle CPU priority to the whole group).
- **Option B — Compose onto yolo-owned child slices.** Yolo still never touches `<stem>.slice`, but when `cpu_priority == "idle"`, yolo also sets `CPUWeight=idle` on the yolo-managed child slices (`<stem>-agent.slice` and `<stem>-batch.slice`) alongside their resource-group properties, respecting `cpu_priority = "normal"` to omit it. This preserves default desktop CPU protection for mapped launches, at the cost of overriding any non-idle `CPUWeight` the owner configured on `<stem>.slice` for yolo's children.

This choice is left to the owner in [OQ-BCP1](#OQ-BCP1).

## 6. Acceptance outcomes

Because a nested Podman-in-Podman jail forces `--cgroups=disabled` and has no host systemd user manager, **a nested jail is structurally blind to rootless slice placement and CPU wakeup preemption**. Unit tests pin the pure planner, config validation/scope refusal, `inherit.go` exclusion, `setupcensus`, fake `systemctl`/cgroupfs read-back, degradation disclosures, and `--cgroup-parent` emission. A **real rootless Linux host** (systemd ≥ 252, kernel ≥ 5.15, `podman info --format '{{.Host.Security.Rootless}} {{.Host.CgroupManager}}'` = `true systemd`) is required to witness:

1. **Default-on placement:** A fresh unmapped launch realizes `yolo-jails.slice` via `--runtime`, verifies `cpu.idle == 1`, and lands the container's `libpod-*.scope` inside `yolo-jails.slice`; a second launch takes the warm fast path without calling `systemctl --user`.
2. **Opt-out:** After `yolo config set machine.resources.cpu_priority normal --user`, a fresh launch omits `--cgroup-parent=yolo-jails.slice` and makes no `systemctl --user` calls; already-running jails are untouched until recreated.
3. **Scope refusal:** Setting `machine.resources.cpu_priority` in `.yolo/config.toml` or `.yolo/config.local.toml` is refused before merge naming the user-scope host command.
4. **Graceful degradation:** On a host without user systemd, on rootful Podman, or with `cgroup_manager = "cgroupfs"`, the launch succeeds without `--cgroup-parent=yolo-jails.slice` and prints one non-suppressible disclosure naming the cause and opt-out.
5. **Resource-group precedence:** A mapped launch obeys the ruled option of [OQ-BCP1](#OQ-BCP1) without rewriting `<stem>.slice` or emitting duplicate `--cgroup-parent` flags.
6. **Observability:** `yolo check` reports the read-only CPU priority status on the host and makes zero host probes inside a jail.
7. **Desktop responsiveness:** Under multi-jail CPU saturation, interactive desktop wakeups preempt jail threads with latency comparable to the 2026-12-08 `YOLO-JAIL-18` measurement while jails still saturate idle cores when the desktop is quiet.

## 7. Open questions

1. 💬 **OQ-BCP1: When a workspace is mapped to an owner-managed `resource_groups` slice, should the owner's slice govern CPU priority or should yolo also set `CPUWeight=idle` on its child slices?**

   A mapped launch must pass `--cgroup-parent=<stem>-agent.slice` ([`RG-R6`](resource-groups.md#RG-R6)), so it cannot join `yolo-jails.slice`, and yolo never writes to the owner's `<stem>.slice`.

   - **A (Owner slice governs):** `yolo-jails.slice` applies to unmapped launches only. Mapped launches inherit whatever CPU policy the owner set on `<stem>.slice`, and the launch discloses that fact.
   - **B (Compose on child slices):** Unless opted out (`cpu_priority = "normal"`), yolo also sets `CPUWeight=idle` on the yolo-managed child slices `<stem>-agent.slice` and `<stem>-batch.slice`, keeping desktop protection on by default for mapped launches.

   <!-- vantage: question id=OQ-BCP1 leaning="A (owner-managed slice governs) — keeps resource_groups.md's single-owner policy boundary clean while disclosing at launch how to set CPUWeight=idle on the owner's slice." -->

   _Leaning:_ A (owner-managed slice governs) — keeps `resource_groups.md`'s single-owner policy boundary clean while disclosing at launch how to set `CPUWeight=idle` on the owner's slice.

   **Answer:**
   > _(empty — fill in when decided)_
