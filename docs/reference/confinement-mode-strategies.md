---
title: "Confinement mode strategies — explicit boundaries and posture-change control"
status: accepted
stage: CURRENT
verified: 2026-12-20
verified_commit: bc6be93e9
covers:
  - internal/setup/builtins.go
  - internal/render/confinement.go
  - internal/render/fieldset.go
  - internal/render/configkeys.go
  - internal/setupcensus/census.go
  - internal/cli/run/assemble.go
  - internal/cli/run/assemble_parts.go
  - internal/cli/run/backendcaps.go
  - internal/cli/run/backendlimits.go
  - internal/cli/run/ctxmounts.go
  - internal/cli/run/posturelock_test.go
  - internal/cli/run/rootfuldisclosure_test.go
  - internal/macosuser/seatbeltdeny.go
  - internal/hostcas/hostcas.go
  - internal/jailcontent/briefing.go
  - internal/cli/host.go
  - userguide/guides/confinement.md
  - userguide/reference/settings-per-setup.md
tags: [confinement, setups, security, seatbelt, podman, apple-container, host, evergreen]
summary: "Each yolo-jail setup enforces a conscious threat boundary with explicit non-goals rather than drifting organically. Defines per-setup strategies across five boundary axes for podman-self, apple-container-self, seatbelt-self, seatbelt-yolo-account, and unconfined yolo host (host-self, host-yolo-account), classifies hard-refused vs degraded vs unsupported invariants, and enforces a four-gate posture-change control rule pinned by internal/cli/run/posturelock_test.go."
---

# Confinement mode strategies — explicit boundaries and posture-change control

**Status:** Verified 2026-12-20 against `bc6be93e9`. Graduated from `docs/design/confinement-mode-strategies.md` and `docs/design/confinement-mode-strategies-plan.md` (both deleted per [`CMS-D4`](#CMS-D4); all five build slices landed in `a0334abcb`, `05dfdaf44`, `55e859437`, `24ddd79ea`, and `9e574959e`). MEASURED: event-driven unit tests pin all seven posture surfaces in `internal/cli/run/posturelock_test.go`, the exhaustive `host-yolo-account` key census in `internal/render/configkeys_test.go`, the rootful Linux `podman-self` launch disclosure and briefing line through the production assembly path in `internal/cli/run/rootfuldisclosure_test.go`, and user-guide synchronization in `internal/setupcensus/guide_test.go`. UNMEASURED: live rootful Linux host disclosure observation outside a nested container (`rootfulPodmanHost` intentionally returns false inside a container), and live macOS hardware checks for Apple Container and Seatbelt runtimes.

> **In short.** Confinement modes must not grow organically or relax silently. Each built-in setup defines an explicit threat boundary across five axes, states what it intentionally does not enforce, and requires any posture change to update code, this reference, `userguide/`, and the checked-in posture lock together.

| Component | Lives in |
| :--- | :--- |
| Built-in setup table, buildability, and `yolo host` refusal | `internal/setup` (`builtins.go`: `BuiltIns`, `Buildable`, `HostRefusal`) |
| Confinement profiles, `AgentAutonomy`, and host / `host-yolo-account` key censuses | `internal/render` (`confinement.go`: `ProfileFor`; `fieldset.go`: `HostFields`, `HostYoloAccountFields`; `configkeys.go`: `hostConfigKeys`, `hostYoloAccountConfigKeys`) |
| Four-column confined setup census and user-guide sync gate | `internal/setupcensus` (`census.go`, `census_test.go`, `guide_test.go`, `setupcensusnotices_test.go`) |
| Seven-surface checked-in posture lock | `internal/cli/run` (`posturelock_test.go`) |
| Runtime-branch parity, capability pins, and backend floors | `internal/cli/run` (`backendparity_test.go`, `ptracecap_test.go`, `backendcaps.go`, `assemble_parts.go`, `workspacescopeguard.go`, `networkrefusal.go`, `hostports.go`, `loopholeinert.go`) |
| Rootful Linux `podman-self` launch disclosure and briefing line | `internal/cli/run` (`ctxmounts.go`: `rootfulPodmanHost`; `backendlimits.go`: `rootfulPodmanDisclosure`, `rootfulPodmanLimit`; `assemble.go`; `prepare.go`; `rootfuldisclosure_test.go`) |
| macOS Seatbelt deny-by-default profile and deny-ID test pins | `internal/macosuser` (`seatbeltdeny.go`: `DenyDefaultProfile`; `preconditions.go`; `orchestrator.go`; `runplan.go`; `seatbeltdenies_test.go`; `setupcensus_test.go`) |
| Host cache allowlist and platform aliasing gates | `internal/hostcas` (`hostcas.go`: `Stores`, `Plan`), `internal/cli/run` (`hostcasalias.go`) |
| Agent briefing enforcement headers and host tool shims | `internal/jailcontent` (`briefing.go`: `setupHeader`, `enforcementLines`), `internal/cli` (`host.go`: `hostChildPath`, `hostBlockedChildPath`) |
| User-facing boundary summary and per-setup settings tables | [`userguide/guides/confinement.md`](../../userguide/guides/confinement.md#what-each-setup-protects), [`userguide/reference/settings-per-setup.md`](../../userguide/reference/settings-per-setup.md) |

**Reads with:** [`what-yolo-is.md`](what-yolo-is.md) (charter and [`AgentAutonomy`](what-yolo-is.md#autonomy-is-a-confinement-policy)), [`named-setups.md`](named-setups.md) (setup fields, selection, and [security ceiling](named-setups.md#the-security-ceiling)), [`macos-user-model.md`](../design/macos-user-model.md) (deny-by-default Seatbelt model), [`macos-no-vm-direction.md`](macos-no-vm-direction.md), [`misguided-agent-principle.md`](misguided-agent-principle.md), [`security-audit-and-operating-principles.md`](security-audit-and-operating-principles.md) (TCB and operating principles), [`confinement.md`](../../userguide/guides/confinement.md#what-each-setup-protects), and [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md).

---

## Terms of art

- **Setup**, **Walls**, and **Jail** — defined in [`named-setups.md`](named-setups.md#terms-of-art).
- **Misguided-agent principle** — defined in [`misguided-agent-principle.md`](misguided-agent-principle.md): confine eager agents away from host credentials and personal config without promising full adversarial containment over a writable workspace.
- **Posture surface** *(coined here)* — one of the seven runtime value sets whose change alters what a setup enforces (`setup.Buildable`, `render` profiles, `HostFields`/`HostYoloAccountFields`, `setupcensus` dispositions, `DenyDefaultProfile` `#seatbelt-test-id:` deny IDs, container security/resource flags and `acROBindsFloor`, and `hostcas.Stores`).
- **Posture lock** *(coined here)* — the checked-in Go table in [`internal/cli/run/posturelock_test.go`](../../internal/cli/run/posturelock_test.go) that compares every live posture surface against its locked values and fails `just test-fast` / `just check-ci` on any drift.

---

## Confinement strategies by setup

All confined setups follow the [misguided-agent principle](misguided-agent-principle.md): keep host credentials and user config out of an eager agent's reach rather than attempting full adversarial host containment over a writable workspace. Reserved Linux setups (`landlock-self`, `landlock-yolo-account`), container + `yolo-account`, and Linux `host-yolo-account` remain unbuilt (`setup.Buildable` in [`internal/setup/builtins.go`](../../internal/setup/builtins.go)).

### Threat-boundary matrix

| Setup (`AgentAutonomy`) | Filesystem | Network | Process / IPC | Keychain / Credentials | Host caches (`hostcas`) |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **`podman-self`** (`true`) Linux & macOS VM | `:ro` rootfs + `/opt/yolo-jail:ro`; `:ro` home skeleton (`podmanBaseMounts`); live `/workspace` RW with `:ro` `workspace_readonly` overlays; `refuseWorkspaceScope` blocks `$HOME` and yolo config/state dirs. | Bridge netns by default; optional host-loopback forwarding via `pasta`/`slirp4netns` (`hostloopback.go`). `network.mode = "host"` honored (on macOS, targets VM). | Private PID/IPC/cgroup (`--cgroupns=private`, `--pids-limit 32768`); `--uidmap`/`--gidmap` (`0:0:1`, `1:1:65536`) on non-nested launches (`--userns=host` when nested); `SYS_ADMIN`/`MKNOD`/`NET_ADMIN`/`NET_RAW`/`SYS_PTRACE`/`DAC_READ_SEARCH` (NVIDIA GPU launches use `--runtime runc` and omit `MKNOD`), `label=disable`, `unmask=/proc/sys`. | Host creds omitted unless granted via user `host_files`, `reads-host`, or broker loopholes; `--with-credentials` bound `:ro` (`jailGrantBindArgs`). | Aliases allowlisted cache subdirs only on rootless Linux matching jail platform (`planHostCASAlias`); excludes config/cred paths; degrades to private copy. |
| **`apple-container-self`** (`true`) macOS 26+ Apple silicon | Dedicated VM (`PrimVM`); `/workspace` RW; single writable `/home/agent` bind (no `:ro` home skeleton); `:ro` binds honored at `container >= 1.1.0` (`acROBindsFloor`). | Own bridged VM network only; `network.mode = "host"` and `forward_host_ports` refused (`NetworkRefusal`, `hostports.go`). | Hardware VM boundary (`--tmpfs` `/run`, `/dev/shm`); **no `--pids-limit` emitted** (`appliedResourceLimits`). | Host creds omitted as on `podman-self`, except single `host_files` file copies sit in writable `/home/agent`; container-to-Mac broker dialing fails on `container` 1.1.0. | Declined (`hostcas.Plan` backend gate); `cache_relocations` also absent/warned. |
| **`seatbelt-self`** (`true`) macOS (`ModeSelf`) | `DenyDefaultProfile` (`seatbeltdeny.go`): real `/workspace` RW, `.yolo/home`, `$TMPDIR`, `DARWIN_USER_TEMP_DIR`, `/nix/store`, `/opt/homebrew`, `/usr/local`, `/Applications` (`:ro`), and `closingDenies` on `.ssh`/TCC/taps; `/tmp` closed by default (`TmpPrivate`). | Shares Mac network stack and full loopback ([`OQ-MM7`](../design/macos-user-model.md#OQ-MM7)); `network.mode = "bridge"` refused; remaps relayed over TCP. | SBPL `processBlocks`/`serviceBlocks` deny cross-process `procargs`, signals, `launchservicesd`, `pasteboard`, and `appleevent-send`. Same UID leaves `ipc-posix-sem` open. | SBPL denies `~/.ssh`, Keychains, `securityd`/`secd`, `ssh-agent` & container sockets (optional `PodmanWorkloadsSocket` grants one exact verified socket path when configured); session `TMPDIR` credential view (`claudeCredentialView`). | Aliases allowlisted host caches RW (`planMacosUserHostCAS`) because sandbox owns files as invoking user; config/cred files excluded. |
| **`seatbelt-yolo-account`** (`true`) macOS (`_yolojail`) | Same `DenyDefaultProfile` + OS DAC separation via `sudo -n --user=_yolojail`; workspace outside `/Users/<name>` with ACLs; private per-setup home under `<ws>/.yolo/setups/`. | Same as `seatbelt-self`: shares Mac network stack and loopback (`network.mode = "bridge"` refused). | Same SBPL denies plus separate-UID process isolation (`ModeAccount`); `_yolojail` user is shared across account-mode workspaces. | Separate UID DAC backstop + SBPL denies; declared host keychain items read host-side into `0600` env (`DefaultHostKeychainRead`). | Declined for all stores (`hostcas.Plan` rejects non-self account ownership). |
| **`yolo host`: `host-self` / `host-yolo-account`** (`false`) | `host-self`: zero wall (real `$HOME`). `host-yolo-account` (macOS): `_yolojail` DAC separation with **no Seatbelt** (`Unconfined: true`); workspaces share `_yolojail`. | Real host network stack; `network.mode = "bridge"` refused (`NetworkRefusal`); container loopholes inert. | `host-self`: invoking user's processes/IPC. `host-yolo-account`: `_yolojail` UID separation only, no SBPL denies. | `host-self`: full host keychain and dotfiles. `host-yolo-account`: `_yolojail` cannot read human's home/keychain; host-read env file still passed. | Direct host caches (`host-self`) or `_yolojail` home (`host-yolo-account`); no `hostcas` aliasing. |

### Conscious limits and intentional non-goals

- **`podman-self`:** Intentionally trades strict capability minimization (`SYS_ADMIN`, `MKNOD`, `NET_ADMIN`, `NET_RAW`, `SYS_PTRACE`, `DAC_READ_SEARCH`, no `no-new-privileges`) so FUSE, nested Podman, and `nix` work cleanly inside a user namespace. Does **not** protect against host-root writes on rootful Linux (drops `hostcas`, loopback forwarding degrades, and launch + briefing disclose all three per [`CMS-D3`](#CMS-D3)), does **not** isolate UID/network namespaces in nested Podman-in-Podman (`--userns=host` and `--net=host` forced), shares one VM's memory on macOS, and accepts the intra-project bind-source swap race ([`OQ-SU7`](named-setups.md#OQ-SU7)).
- **`apple-container-self`:** Chosen for VM isolation without host `sudo`, intentionally accepting virtiofs file overhead, VZ retaining touched guest RAM until container exit, absent loophole/host-service reachability on `container` 1.1.0, missing `--pids-limit` and `cache_relocations`, and agent-writable single-file `host_files` copies.
- **`seatbelt-self`:** Built for native macOS disk/memory speed without a VM ([`macos-no-vm-direction.md`](macos-no-vm-direction.md)). Intentionally **does not** provide a separate-UID DAC backstop under SBPL, private loopback (`localhost` is the Mac's), `/workspace` path relocation, read-only mounts for skills/briefings (protected by `homeReadonlyDenies`, overwritten next launch), world-readable `/opt/homebrew`/`/usr/local`/`/Applications` exclusion, isolated `.venv`/`node_modules` for non-`uv` tools, or kernel-enforced memory/CPU/PID caps (memory is sampled every 2 s; `cpus` is build-env parallelism).
- **`seatbelt-yolo-account`:** Adds an unprivileged account backstop against wide SBPL rules or user `0600` files, while intentionally sharing the same Mac network stack, world-readable Mac software, BSD userland, advisory resource limits, and cross-workspace `_yolojail` account identity as `seatbelt-self`.
- **`yolo host` (`host-self`, `host-yolo-account`):** Zero-confinement environment manager (`KindHost`, `AgentAutonomy: false`, permission prompts on, briefing warns `"REAL machine"`). Enforces only host-floor binary resolution (`hostChildPath`), `security.blocked_tools` PATH shims (`hostBlockedChildPath`), and a `yolo ps` session record ([`SU-D12`](named-setups.md#SU-D12)); `host-yolo-account` ([`SU-R6`](named-setups.md#SU-R6)) adds `_yolojail` DAC isolation while intentionally leaving world-readable Mac files and other `_yolojail` workspaces reachable.

> [!WARNING]
> **Forbidden behavior.** Never relax a setup's posture silently or behind an unannotated `rt ==` branch; never add a flag or environment variable that suppresses the rootful Linux `podman-self` disclosure (`TestTheLaunchHasNoQuietFlag`); and never allow project-scope config to choose or define a setup ([The security ceiling](named-setups.md#the-security-ceiling)).

---

## Hard refusals, degraded fallbacks, and unsupported paths

Boundaries fail closed when an enforced promise cannot hold ([P2](../design/composable-sandbox-interface.md#p2-fail-closed-capabilities)); only non-security optimizations and explicitly disclosed platform limits degrade.

| Class | Invariant / Condition | Setups | Authority / Mechanism |
| :--- | :--- | :--- | :--- |
| **Hard-refused** | Workspace covers `$HOME`, `~/.config/yolo-jail`, `~/.local/share/yolo-jail`, or writable `mounts` breach | All confined | `refuseWorkspaceScope` (`workspacescopeguard.go`), `WorkspaceScopeBreach` |
| **Hard-refused** | `setup` / `[setups.*]` in project config, or `host` setup outside `yolo host` | All | [`named-setups.md`](named-setups.md#the-security-ceiling), `HostRefusal` (`builtins.go`) |
| **Hard-refused** | Written `network.mode` / `--network` impossible for setup; `forward_host_ports` on AC | All | `NetworkRefusal` (`networkrefusal.go`), `hostports.go` |
| **Hard-refused** | `:ro` context `mounts` or `host_files` dir when `container` CLI is `< 1.1.0` or unreadable | `apple-container-self` | `roBindsUnsupported` (`backendcaps.go`) — refuses/skips rather than binding RW |
| **Hard-refused** | Missing `_yolojail` / unmet `sudoers` / bad staging owner / peer conflict / `mise_store` | `seatbelt-*`, `host-yolo-account` | `PrivilegeUnmetFor` (`preconditions.go`), `refusePeer`, `runplan.go` |
| **Hard-refused** | Unbuilt setup (`landlock-*`, container+`yolo-account`, Linux `host-yolo-account`) or missing runtime | Unbuilt / missing binary | `setup.Buildable` (`builtins.go`), `MissingTechnologyError` |
| **Hard-refused** | `AgentAutonomy = true` on `KindHost` or `KindUnset` | `yolo host` | `ProfileFor` (`confinement.go`), `TestProfileForEveryKind` |
| **Degraded (disclosed)** | Rootful Linux Podman host (`Rootless == false` outside a nested container): host `root` ownership in `/workspace`, no `hostcas` aliasing, no rootless loopback forwarding | `podman-self` (Linux) | `rootfulPodmanHost` (`ctxmounts.go`), `rootfulPodmanDisclosure` / `rootfulPodmanLimit` (`backendlimits.go`, `assemble.go`, `prepare.go`) — one non-suppressible launch line + briefing limit naming rootless Podman ([`CMS-D3`](#CMS-D3)) |
| **Degraded (disclosed)** | `workspace_readonly` on `container < 1.1.0` stays writable behind bold yellow warning | `apple-container-self` | `workspaceReadonlyMountArgs` (`mounts.go`) |
| **Degraded (disclosed)** | Host-loopback forwarding unavailable (rootful Podman, missing `passt`/`slirp4netns`) | `podman-self` | `hostloopback.go` (in-jail `reachability.go` still refuses enabled services if `requested`/`shared`) |
| **Degraded (disclosed)** | `hostcas` mismatch (rootful, nested, platform mismatch, account mode) falls back to private copy | `podman-self`, `seatbelt-*` | `planHostCASAlias`, `planMacosUserHostCAS` (`hostcasalias.go`) |
| **Degraded (disclosed)** | Missing/locked `hostkeychainenv`; non-`uv` `per_side_paths`; sampled `memory` / advisory `cpus` | `seatbelt-*` | `DefaultHostKeychainRead`, `backendlimits.go`, [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md) |
| **Unsupported (inert)** | Linux loopholes (`journal`, `cgroup-delegate`, `audio`) & `claude-oauth-broker` TLS terminator on Seatbelt; loopholes (except failed `openai-auth-broker`), `pids_limit`, `cache_relocations`, `devices`/`gpu`/`kvm` on AC; jail grants (`mounts`, `network.*`) on `host-self` | Setup-specific | `backendInertReason` (`loopholeinert.go`), `HostFields` (`fieldset.go`), `setupcensus` |

---

## Posture-change control rule

Any PR or commit that **relaxes, widens, or changes** a confinement mode's posture—including adding container `--cap-add` / `--security-opt` / `--userns` relaxations, widening Seatbelt `(allow ...)` or removing a `(deny ...)`, adding a `hostcas` alias or host bind, enabling `AgentAutonomy`, downgrading a hard refusal to `Warned` or `Dropped`, or changing `setup.Buildable`—must clear all four gates in the same change:

1. **Conscious code declaration:** Put the change in the authoritative boundary package (`internal/setup`, `internal/render`, `internal/setupcensus`, `internal/macosuser/seatbeltdeny.go`, or `internal/cli/run/backendcaps.go`) with an explicit `Reason` or `parity:` tag (`backendparity_test.go`), never a silent fallback or unannotated `rt ==` branch.
2. **Strategy table + `userguide/` synced together:** Update [Confinement strategies by setup](#confinement-strategies-by-setup) and [Hard refusals, degraded fallbacks, and unsupported paths](#hard-refusals-degraded-fallbacks-and-unsupported-paths) in this reference alongside [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md) and [`confinement.md`](../../userguide/guides/confinement.md), checked by `internal/setupcensus/guide_test.go`.
3. **Boundary tests + posture lock pass:** Update or add boundary tests (`#seatbelt-test-id:` in `seatbeltdenies_test.go` + `integration/macosuserseatbelt_test.go`, `ProfileFor`/`HostFields`/`HostYoloAccountFields` pins in `internal/render/`, refusal/`seal_test.go` assertions in `internal/cli/run/`), and update the checked-in posture lock in [`internal/cli/run/posturelock_test.go`](../../internal/cli/run/posturelock_test.go) ([`CMS-D1`](#CMS-D1)) with a `// why:` justification comment whenever a locked row changes.
4. **Agent briefing remains truthful:** Whenever a change alters filesystem writability, shared homes, loopback exposure, or loophole reachability, update `setupHeader`/`enforcementLines` (`internal/jailcontent/briefing.go`) and `backendLimits` (`internal/cli/run/backendlimits.go`).

---

## How posture drift is prevented

Six complementary test and runtime controls enforce completeness, monotonicity, and truthful disclosure:

- **Checked-in posture lock ([`internal/cli/run/posturelock_test.go`](../../internal/cli/run/posturelock_test.go), [`CMS-D1`](#CMS-D1)):** Runs under `just test-fast` and `just check-ci` without circular imports because `internal/cli/run` already imports every boundary package and sees unexported assembly helpers. Pins seven posture surfaces against versioned Go literals:
  1. `setup.BuiltIns()` × `{linux, darwin}` `setup.Buildable(s, goos, nil)` built/refused outcomes (`TestPostureLockBuildable`);
  2. `render.ProfileFor(k)` primitives, `AgentAutonomy`, and `SharesHostNetwork()` across every `render.Kind`, plus `JailProfile(true)`, `JailProfile(false)`, `GuestProfileMacOS()`, `GuestProfileLinux()`, and `HostProfile()` (`TestPostureLockProfiles`);
  3. `render.HostFields()` and `render.HostYoloAccountFields()` dispositions over `packdecl.KnownKinds()`, `config.TopLevelConfigKeys()`, and slots (`TestPostureLockFieldSets`);
  4. `setupcensus.Setups()` × (`config.TopLevelConfigKeys()`, `packdecl.KnownKinds()`, and aspects) exact `Disposition` matrix (`TestPostureLockSetupCensus`), catching silent relaxations (`Refused` → `Warned`/`Honored`, `Warned` → `Dropped`);
  5. `macosuser.DenyDefaultProfile` `#seatbelt-test-id:` deny ID set under both `TmpPrivate` and `TmpShared`, each with and without `HostSoftware` (`TestPostureLockSeatbeltDenies`);
  6. `podmanNestingArgs` security flags (`--security-opt`, `--userns`, `--uidmap`, `--gidmap`, `--cap-add`, `--device`, `--runtime`) across standard, NVIDIA GPU, and nested-container branches, `appliedResourceLimits` flag names per backend, and `acROBindsFloor` (`TestPostureLockContainerFlags`);
  7. `hostcas.Stores` allowlisted store names and Linux/Darwin host-relative cache paths (`TestPostureLockHostCAS`).

  Every mismatch names the surface, key/setup, locked value, live value, and points to [Posture-change control rule](#posture-change-control-rule) (`TestPostureLockMismatchNamesEverything` verifies the failure message itself).
- **Per-setup confined schema and guide census ([`internal/setupcensus/census.go`](../../internal/setupcensus/census.go)):** `TestEveryConfigKeyHasACellOnEverySetup` and `TestEveryPackKindHasACellOnEverySetup` force every config key and pack kind into one of six dispositions across the four confined setups (`PodmanLinux`, `PodmanMac`, `AppleContainer`, `MacosUser`). `guide_test.go` locks those cells to [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md), and `setupcensusnotices_test.go` / `internal/macosuser/setupcensus_test.go` pin `Warned` notices to launch printers.
- **Host and `host-yolo-account` key censuses ([`internal/render/configkeys.go`](../../internal/render/configkeys.go), [`CMS-D2`](#CMS-D2)):** `HostFields()` (`hostConfigKeys`) and `HostYoloAccountFields()` (`hostYoloAccountConfigKeys`) exhaustively classify every top-level key in `config.TopLevelConfigKeys()` as `KeyHonored`, `KeyNotApplicable`, or `KeyUnbuilt` with a one-sentence maintainer reason, pinned by `TestHostConfigKeyCensusIsTotal` and `TestHostYoloAccountConfigKeyCensusIsTotal` plus phantom-key and reason checks.
- **Executable runtime-branch census ([`internal/cli/run/backendparity_test.go`](../../internal/cli/run/backendparity_test.go)):** Requires every `rt ==` branch in `internal/cli/run/` to carry a `parity:` marker or sit in `parityBacklog`.
- **Render, capability, and Seatbelt pins:** `TestProfileForEveryKind` (`internal/render/confinement_test.go`) pins `AgentAutonomy` off on `KindHost` and `KindUnset`; `ptracecap_test.go` prevents dropping `--uidmap` or adding `--pid=host` beside `SYS_PTRACE`; `TestEverySeatbeltDenyCarriesATestID` (`internal/macosuser/seatbeltdenies_test.go`) ties every `(deny ...)` line in [`seatbeltdeny.go`](../../internal/macosuser/seatbeltdeny.go) to a live `sandbox-exec` probe in `integration/macosuserseatbelt_test.go`; and `TestLaunchArgvIsConfined` pins `sandbox-exec -f`.
- **Rootful Linux `podman-self` disclosure ([`internal/cli/run/backendlimits.go`](../../internal/cli/run/backendlimits.go), [`CMS-D3`](#CMS-D3)):** `o.rootfulPodmanHost(rt)` (`internal/cli/run/ctxmounts.go`) is true only when `rt == "podman"`, `!o.IsMacOS`, `!o.inContainer()`, and `podman info` parsed `Rootless == false`. When true, `assemble.go` prints one non-suppressible launch line (`rootfulPodmanDisclosure`) naming host `root` ownership in `/workspace`, unaliased host package caches, unavailable host-loopback forwarding, and rootless Podman as the fix, while `prepare.go` appends `rootfulPodmanLimit` to `BriefingInput.BackendLimits`. `rootfuldisclosure_test.go` pins the production call site across rootful, rootless, nested, and unparsed `podman info`.

---

## Current values

Verified at `bc6be93e9`. The prose above explains what each boundary enforces; this table holds the exact live constants and locked surfaces.

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Built-in setups (`setup.BuiltIns`) | 8 total: `podman-self` (Linux/Darwin), `apple-container-self` (Darwin), `seatbelt-self` (Darwin), `seatbelt-yolo-account` (Darwin), `host-self` (Linux/Darwin), `host-yolo-account` (Darwin), plus reserved unbuilt `landlock-self` and `landlock-yolo-account` | `internal/setup/builtins.go` (`builtIns`, `Buildable`) |
| Confined census columns | 4: `PodmanLinux`, `PodmanMac`, `AppleContainer`, `MacosUser` | `internal/setupcensus/census.go` (`Setups`) |
| Podman default PID cap | `--pids-limit 32768` | `internal/cli/run/backendcaps.go` (`appliedResourceLimits`) |
| Podman security flags | Standard: `--security-opt label=disable`, `--device /dev/fuse`, `--uidmap 0:0:1`, `--uidmap 1:1:65536`, `--gidmap 0:0:1`, `--gidmap 1:1:65536`, `--cap-add SYS_ADMIN`, `MKNOD`, `NET_ADMIN`, `NET_RAW`, `SYS_PTRACE`, `DAC_READ_SEARCH`, `--device /dev/net/tun`. NVIDIA GPU: same `--uidmap`/`--gidmap` + `--runtime runc`, omits `MKNOD` and `/dev/{fuse,net/tun}`. Nested: `--userns host` instead of `--uidmap`/`--gidmap` | `internal/cli/run/assemble_parts.go` (`podmanNestingArgs`) |
| Apple Container `:ro` bind floor | `1.1.0` | `internal/cli/run/backendcaps.go` (`acROBindsFloor`) |
| Apple Container resource flags | `--memory`, `--cpus` (no `--pids-limit`) | `internal/cli/run/backendcaps.go` (`appliedResourceLimits`) |
| Seatbelt profile defaults | `TmpPrivate` (`/tmp` closed); host software `[/opt/homebrew, /usr/local, /Applications]` | `internal/macosuser/seatbeltdeny.go` (`DenyDefaultProfile`) |
| Allowlisted `hostcas.Stores` | 11: `cargo-registry`, `go-build-cache`, `go-mod-cache`, `mise-downloads`, `npm-cacache`, `pants-lmdb-store`, `pip-cache`, `pnpm-cache`, `pnpm-store`, `uv-cache`, `yarn-cache` | `internal/hostcas/hostcas.go` (`Stores`) |
| Rootful Linux Podman predicate | `rt == "podman"` && `!o.IsMacOS` && `!o.inContainer()` && parsed `Rootless == false` | `internal/cli/run/ctxmounts.go` (`rootfulPodmanHost`) |
| Posture lock test file | 7 locked surfaces (`TestPostureLock*`) | `internal/cli/run/posturelock_test.go` |

---

## Why it's this way

*All `CMS-D*` entries below are designer decisions (reversible by the owner); none is an owner ruling.*

| ID | Decision and why it holds | Date |
| :--- | :--- | :--- |
| <a id="CMS-D1"></a><a id="OQ-CM1"></a>**CMS-D1 ([`OQ-CM1`](#OQ-CM1))** | *Designer decision (2026-12-04, reversible by the owner).* **Pin all seven posture surfaces in a checked-in Go posture-lock test (`internal/cli/run/posturelock_test.go`, running in `just test-fast` / `just check-ci`).** Any posture relaxation fails locally and in CI until deliberately updated with a `// why:` comment alongside code, this reference, and `userguide/`, satisfying Operating Principles #2 (pin call sites) and #4 (no silent posture drift) with zero PR-label friction. **Rejected:** a GitHub Actions path-diff check — inspects touched file paths rather than live runtime values and does not run locally in `just check-ci`. Built in `55e859437`. | 2026-12-04 |
| <a id="CMS-D2"></a><a id="OQ-CM2"></a>**CMS-D2 ([`OQ-CM2`](#OQ-CM2))** | *Designer decision (2026-12-04, reversible by the owner).* **Keep `internal/setupcensus` scoped to the four confined setups (`PodmanLinux`, `PodmanMac`, `AppleContainer`, `MacosUser`) and extend `internal/render` with `HostYoloAccountFields()` / `hostYoloAccountConfigKeys` (exhaustive over `config.TopLevelConfigKeys()`).** Matches `setupcensus`'s standing sibling split (`setupcensus` owns confined setups, `render` owns `KindHost`), closes the `host-yolo-account` census gap, and keeps `userguide/reference/settings-per-setup.md`'s four-column tables uncluttered while `host-yolo-account` is macOS-only. **Rejected:** adding `HostSelf` and `HostYoloAccount` columns to `setupcensus` — expands every table in `settings-per-setup.md` from four to six columns and duplicates `render.hostConfigKeys`. Built in `a0334abcb`. | 2026-12-04 |
| <a id="CMS-D3"></a><a id="OQ-CM3"></a>**CMS-D3 ([`OQ-CM3`](#OQ-CM3))** | *Designer decision (2026-12-04, reversible by the owner).* **Keep rootful Linux `podman-self` degraded with one non-suppressible launch disclosure and matching agent briefing line via `rootfulPodmanHost(rt)`.** Aligns with existing rootful handling (`CX-D6` RW-mount ownership notice in `ctxmounts.go`, `hostcas` private-copy fallback, `hostloopback.go` degradation with `reachability.go` fail-closed witness, and `storespec.go` rootful copy branch) and `macosuser.SelfModeDisclosure` without breaking CI or intentional rootful hosts. **Rejected:** refusing rootful Podman unless `YOLO_ALLOW_ROOTFUL=1` or user config opts in — breaks existing rootful Linux hosts and CI runners where rootful Podman is already a supported runtime path. Built in `05dfdaf44`, `24ddd79ea`, `9e574959e`. | 2026-12-04 |
| <a id="CMS-D4"></a>**CMS-D4** | *Designer decision (2026-12-17, reversible by the owner).* **Graduate into standalone `docs/reference/confinement-mode-strategies.md` and delete both `docs/design/confinement-mode-strategies.md` and `docs/design/confinement-mode-strategies-plan.md`.** Keeps [`named-setups.md`](named-setups.md) focused on setup schema and selection rules while giving confinement strategies and the four-gate posture-change control rule their own security-boundary authority. **Rejected:** folding into `docs/reference/named-setups.md`. | 2026-12-17 |
