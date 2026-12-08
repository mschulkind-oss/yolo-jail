---
title: "Yielding the CPU (background CPU priority): build hand-off"
date: 2026-12-08
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Tasks bcp1..bcp6 (all unblocked; OQ-BCP1 ruled Option A) and record real-host witness outcomes on a rootless Linux host"
depends-on:
  - background-cpu-priority.md
tags: [plan, resources, cpu, cgroups, systemd, podman]
summary: "Six-task build hand-off for default-on idle CPU priority (yolo-jails.slice) on Linux rootless Podman, user-only opt-out (machine.resources.cpu_priority), read-only yolo check status, mapped resource_groups Option A composition, and reference doc updates."
---

# Yielding the CPU (background CPU priority): build hand-off

**Written against:** `d4170e8d1853a797c598607c68adf503154836ab`, 2026-12-08. Planning only; no runtime changed by this document. **Design:** [background-cpu-priority.md](background-cpu-priority.md).
Precedence: the design wins on behavior; the tree wins on cosmetic facts; this plan is advice and is first to be wrong. Never twist code to match an overtaken plan.

All design questions are settled ([`OQ-BCP1`](background-cpu-priority.md#OQ-BCP1) ruled **Option A — Owner-managed slice governs** on 2026-12-08); all six tasks (`bcp1`–`bcp6`) are unblocked.

## Map

| Path | Change |
| :--- | :--- |
| `internal/config/config.go`, `schema.go`, `validate.go`, `load.go`, `inherit.go` | `machine.resources.cpu_priority` / `resources.cpu_priority` schema (`Scope: user`), `"idle"`/`"normal"` validation, pre-merge JSONC workspace refusal, and nested-inherit exclusion. |
| `internal/config/cpupriority.go` (new), `internal/config/cpupriority_test.go` (new) | Helper to read and validate `cpu_priority` (`"idle"` default when unset) plus unit tests; updates to `inherit_test.go`, `readableconfig_test.go`, `schema_test.go`. |
| `internal/changetiming/changetiming.go`, `internal/setupcensus/configkeys.go`, `internal/render/configkeys.go` | Classify `resources.cpu_priority` as `AtNextRestart`, `PodmanLinux: honored` / others `warned`, and `yolo host` out of scope; update `census_test.go` and `hostconfigkeys_test.go`. |
| `internal/resourcegroups/idleslice.go` (new), `internal/resourcegroups/idleslice_test.go` (new) | Pure idle-slice planner, `yolo-jails.slice` realization (`systemctl --user set-property --runtime` + `start` + `show` + `cpu.idle == 1` read-back), warm fast path, and read-only `InspectIdleSlice` probe. |
| `internal/cli/run/cpupriority.go` (new), `internal/cli/run/cpupriority_test.go` (new) | Launch-side `prepareCPUPriority` wiring, degradation disclosures, and Option A `resource_groups` disclosure. |
| `internal/cli/run/run.go`, `runcmd.go`, `assemble.go`, `liveapplyresources.go`, `backendcaps.go`, `resourcegroupplace.go` | Call `prepareCPUPriority` on fresh launches, emit `--cgroup-parent=yolo-jails.slice` on verified `cpu.idle == 1`, keep `cpu_priority` `AtNextRestart` in `liveapplyresources.go`, omit from `briefedResourceLimits`, and keep single `--cgroup-parent` on mapped launches. |
| `internal/macosuser/orchestrator.go`, `internal/macosuser/cpupriority_test.go` (new) | Exclude `cpu_priority` from `unenforcedResourceKeys` and emit `setupcensus.Warning(setupcensus.MacosUser, "resources.cpu_priority")` only when explicitly configured. |
| `internal/cli/check/section_cpupriority.go` (new), `internal/cli/check/section_cpupriority_test.go` (new), `check.go`, `checkcmd.go` | Read-only CPU priority status section in `yolo check`, reusing `o.podmanGate().Info` with zero probes inside a jail. |
| `internal/cli/config_ref.txt`, `userguide/reference/configuration.md`, `userguide/reference/settings-per-setup.md`, `docs/design/background-cpu-priority.md` | Document `machine.resources.cpu_priority`, verify symbols against HEAD, record real-host witness checklist, and stamp `stage: BUILT`. |

## Reuse and traps

- **Reuse `internal/resourcegroups` cgroup v2 helpers:** `cgroup2MountFor`, `mapControlGroup`, `validControlGroup`, `pathWithin`, and `ManagerQuery` in `internal/resourcegroups/resolve.go`, `IOReadFile` in `internal/resourcegroups/iomax.go`, and `ObserveMemberDir` in `internal/resourcegroups/member.go`, rather than duplicating `/proc/self/mountinfo` or `/proc/self/cgroup` parsing.
- **`internal/config/inherit.go`:** Both `resources` (legacy top-level) and `machine.resources` (readable TOML projected via `filterReadableInheritRoot`) are inherited into `InheritNested`. `cpu_priority` must be stripped from both in preflight and nested snapshots, dropping the `resources` table if `cpu_priority` was its only key.
- **`internal/config/load.go`:** TOML readable scope rules catch `machine.resources.cpu_priority` via `ReadableSchemaKeys` (`Scope: SchemaScopeUserOnly`), while legacy JSONC workspace files reach `load.go` without TOML scope rules and must be rejected before merge alongside `resourceGroupsKey` (around line 307).
- **`internal/cli/run/liveapplyresources.go`:** Do not add `cpu_priority` to `liveResourceKeys`; it takes effect at next restart (`AtNextRestart`), with an explicit reason alongside `io`.
- **`internal/macosuser/orchestrator.go`:** `unenforcedResourceKeys` feeds the `resources.pids_limit` (`kern.maxprocperuid`) warning; exclude `cpu_priority` from `unenforcedResourceKeys` and emit `setupcensus.Warning(setupcensus.MacosUser, "resources.cpu_priority")` in `printResourceDispositions` only when explicitly configured.
- **`internal/cli/check/podmanready.go`:** `o.podmanGate().Info` already holds `podman info --format json`; `sectionCPUPriority` must reuse it with zero extra `podman info` calls and make zero host probes when `o.inJail()` is true.
- **`internal/cli/run/run.go`:** Reuse `o.podmanFacts` captured by `resolveRuntime` (zero extra `podman` calls); run `prepareCPUPriority` only on fresh launches (never on attach) after `resolveRuntime` and `placeOrRefuseResourceGroup`, and before `assembleRunCmd`.
- **Nested-jail blindness:** Podman-in-Podman forces `--cgroups=disabled` and has no host systemd user manager; unit tests pin all logic and call sites, while the 7 real-host acceptance outcomes in [§6](background-cpu-priority.md#6-acceptance-outcomes) require a real rootless Linux host (`systemd >= 252`, `kernel >= 5.15`, `podman info` reporting `rootless=true`, `cgroupManager=systemd`).

## Tasks

### Task bcp1: Add machine.resources.cpu_priority schema, user-only scope, nested-inherit exclusion, and censuses

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/config/config.go`, `internal/config/schema.go`, `internal/config/validate.go`, `internal/config/load.go`, `internal/config/cpupriority.go` (new), `internal/config/inherit.go`, `internal/changetiming/changetiming.go`, `internal/setupcensus/configkeys.go`, `internal/render/configkeys.go`, `internal/config/cpupriority_test.go` (new), `internal/config/inherit_test.go`, `internal/config/readableconfig_test.go`, `internal/config/schema_test.go`, `internal/setupcensus/census_test.go`, `internal/cli/hostconfigkeys_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/config ./internal/changetiming ./internal/setupcensus ./internal/render ./internal/cli`
- **Criteria:**
  - **c1:** `knownResourcesKeys`, `SchemaKeys`, and `ReadableSchemaKeys` (`machine.resources.cpu_priority`, `Scope: SchemaScopeUserOnly`, `Type: SchemaTypeString`) register the key.
  - **c2:** Validation accepts only `"idle"` and `"normal"` (defaulting to `"idle"` when unset) and refuses any other value (including empty string, booleans, or numbers) naming both `"idle"` and `"normal"`.
  - **c3:** Workspace configs (TOML, legacy JSONC, and included workspace fragments) setting `cpu_priority` are refused before merge, naming the workspace file to edit and `yolo config set machine.resources.cpu_priority normal --user`.
  - **c4:** `inherit.go` strips `cpu_priority` from both legacy `resources` and readable `machine.resources` in preflight and nested snapshots, dropping an otherwise-empty `resources` table.
  - **c5:** `setupcensus` (`PodmanLinux`: honored; `PodmanMac`/`AppleContainer`/`MacosUser`: warned), `render/configkeys.go` (`yolo host`: out of scope), and `changetiming` (`AtNextRestart`) classify `resources.cpu_priority` and pass all census drift tests.

### Task bcp2: Implement pure idle-slice planner, yolo-jails.slice realization, warm fast path, and read-only probe

- **After:** bcp1
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/resourcegroups/idleslice.go` (new), `internal/resourcegroups/idleslice_test.go` (new)
- **Verify:** `go test -short -timeout 120s ./internal/resourcegroups`
- **Criteria:**
  - **c1:** `IdleSliceUnit = "yolo-jails.slice"`; pure planner separates `Skip` (nested/`inContainer`, opted-out `"normal"`, mapped resource group), `Degrade` (rootful, non-systemd cgroup manager, unreadable `podmanFacts`), and `Apply`.
  - **c2:** Warm-launch fast path reads `/proc/self/cgroup` and `/proc/self/mountinfo` (reusing `internal/resourcegroups` helpers) and checks `<cgroup_root><user_service_path>/yolo-jails.slice/cpu.idle == "1"` with zero `systemctl` calls.
  - **c3:** Cold path runs `systemctl --user set-property --runtime yolo-jails.slice CPUWeight=idle`, `systemctl --user start yolo-jails.slice`, and `systemctl --user show --property=ControlGroup --value yolo-jails.slice` (10 s per-call timeout, no retry loop), and verifies `<cgroup_root><ControlGroup>/cpu.idle == "1"`.
  - **c4:** Never writes `/sys/fs/cgroup/.../cpu.idle` directly and never stops or removes `yolo-jails.slice`.
  - **c5:** Read-only `InspectIdleSlice` helper for `yolo check` checks `yolo-jails.slice/cpu.idle` (or `user@<uid>.service/cpu.idle` if not yet started) without mutating systemd units; unit tests cover fake `systemctl` and fake cgroupfs.

### Task bcp3: Wire unmapped Linux Podman placement, degradation disclosures, live-apply next-restart, and macOS parity warnings

- **After:** bcp2
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/cli/run/cpupriority.go` (new), `internal/cli/run/cpupriority_test.go` (new), `internal/cli/run/run.go`, `internal/cli/run/runcmd.go`, `internal/cli/run/assemble.go`, `internal/cli/run/liveapplyresources.go`, `internal/cli/run/backendcaps.go`, `internal/macosuser/orchestrator.go`, `internal/macosuser/cpupriority_test.go` (new)
- **Verify:** `go test -short -timeout 120s ./internal/cli/run ./internal/macosuser`
- **Criteria:**
  - **c1:** `prepareCPUPriority` runs once per fresh launch after `resolveRuntime` (reusing `o.podmanFacts`) and `placeOrRefuseResourceGroup`, and before `assembleRunCmd`, and never on attach.
  - **c2:** `--cgroup-parent=yolo-jails.slice` is emitted in `assembleRunCmd` only on verified `cpu.idle == 1` for unmapped launches; nested launches (`o.inContainer()`) skip silently with zero host probes.
  - **c3:** Every Linux failure mode in [§2.3](background-cpu-priority.md#23-failure-modes-rootful-podman-and-nested-jails) degrades to omitting `--cgroup-parent` with a one-line non-suppressible disclosure naming the cause and `yolo config set machine.resources.cpu_priority normal --user`.
  - **c4:** macOS VM backends (`container`, `podman` on macOS) and `macos-user` are silent when unset and print a one-line warning when explicitly configured (with `cpu_priority` excluded from `unenforcedResourceKeys`).
  - **c5:** `liveapplyresources.go` keeps `cpu_priority` as `AtNextRestart`, `briefedResourceLimits` omits `cpu_priority`, and caller-driven tests fail if production call sites are deleted.

### Task bcp4: Add read-only CPU priority status to yolo check

- **After:** bcp2
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/cli/check/section_cpupriority.go` (new), `internal/cli/check/section_cpupriority_test.go` (new), `internal/cli/check/check.go`, `internal/cli/check/checkcmd.go`, `internal/cli/check/golden_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/cli/check`
- **Criteria:**
  - **c1:** Linux host `yolo check` reports effective `machine.resources.cpu_priority` (`idle (default)` or `normal (opted out)`), rootless + `cgroupManager = "systemd"` status from `o.podmanGate().Info` (zero extra `podman info` calls), and read-only `yolo-jails.slice` `cpu.idle=1` (or `user@<uid>.service/cpu.idle` readiness if not started).
  - **c2:** Zero systemd unit mutations and zero host probes when `o.inJail()` is true.
  - **c3:** Unit tests cover host active, host not-yet-started, host degraded, opted-out, and in-jail cases.

### Task bcp5: Implement mapped resource_groups composition (Option A)

- **After:** bcp3
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/cli/run/cpupriority.go`, `internal/cli/run/resourcegroupplace.go`, `internal/cli/run/cpupriority_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/resourcegroups ./internal/cli/run`
- **Criteria:**
  - **c1:** Per [`OQ-BCP1`](background-cpu-priority.md#OQ-BCP1) Option A, mapped `resource_groups` launches leave CPU scheduling to the owner's `<stem>.slice` hierarchy, never write `CPUWeight=idle` to `<stem>.slice` or its yolo-owned child slices, and never emit duplicate `--cgroup-parent` flags.
  - **c2:** Mapped launches disclose that CPU priority is governed by `<stem>.slice` and note how setting `CPUWeight=idle` on `<stem>.slice` applies idle CPU priority to the whole group.
  - **c3:** Unit tests pin both `cpu_priority = "idle"` (default) and `"normal"` on mapped launches.

### Task bcp6: Update config reference, user guide, and graduate background-cpu-priority.md

- **After:** bcp4, bcp5
- **Seat:** docs
- **Waits on questions:** none
- **Scope:** `internal/cli/config_ref.txt`, `userguide/reference/configuration.md`, `userguide/reference/settings-per-setup.md`, `docs/design/background-cpu-priority.md`
- **Verify:** `go test -short -timeout 120s ./internal/cli ./internal/setupcensus`
- **Criteria:**
  - **c1:** `config_ref.txt`, `configuration.md`, and `settings-per-setup.md` document `machine.resources.cpu_priority` (default `"idle"`, opt-out `"normal"`, user-scope only, per-setup dispositions, and `resource_groups` Option A interaction).
  - **c2:** `docs/design/background-cpu-priority.md` claims and symbols are verified against HEAD, the real-host witness checklist ([§6](background-cpu-priority.md#6-acceptance-outcomes)) is recorded honestly, and `stage: BUILT` is stamped.

## Real-host witness (owed outside nested jail)

Because Podman-in-Podman forces `--cgroups=disabled` and lacks a host systemd user manager, the 7 acceptance outcomes in [§6](background-cpu-priority.md#6-acceptance-outcomes) must be witnessed on a real rootless Linux host (`systemd >= 252`, `kernel >= 5.15`, `podman info --format '{{.Host.Security.Rootless}} {{.Host.CgroupManager}}'` = `true systemd`):

1. Default-on placement (`yolo-jails.slice` realized via `--runtime`, `cpu.idle == 1`, `libpod-*.scope` inside `yolo-jails.slice`) and warm fast path (0 `systemctl --user` calls on second launch).
2. Opt-out (`machine.resources.cpu_priority = "normal"` omits `--cgroup-parent=yolo-jails.slice` and makes 0 `systemctl --user` calls; running jails untouched until recreated).
3. Scope refusal (workspace `.yolo/config.toml` or `.yolo/config.local.toml` refused before merge naming user-scope host command).
4. Graceful degradation (non-systemd user manager, rootful Podman, or `cgroupfs` succeeds without `--cgroup-parent` and prints one non-suppressible disclosure).
5. `resource_groups` Option A precedence (mapped launch leaves CPU priority to `<stem>.slice`, emits one `--cgroup-parent`, discloses `CPUWeight=idle` on `<stem>.slice`).
6. `yolo check` read-only CPU priority status on host and zero host probes inside a jail.
7. Desktop responsiveness under multi-jail CPU saturation while jails still saturate idle cores when the desktop is quiet.
