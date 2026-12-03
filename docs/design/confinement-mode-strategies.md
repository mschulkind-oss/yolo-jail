---
title: "Confinement mode strategies — explicit boundaries and posture-change control"
date: 2026-12-03
status: draft
stage: DESIGN
next: "Rule OQ-CM1..OQ-CM3, then wire the posture-lock test and strategy links for v0.23"
tags: [confinement, setups, security, seatbelt, podman, apple-container, host, v0.23]
summary: "Each yolo-jail setup enforces a conscious threat boundary with explicit non-goals rather than drifting organically. Defines per-setup strategies across five boundary axes for podman-self, apple-container-self, seatbelt-self, seatbelt-yolo-account, and unconfined yolo host (host-self, host-yolo-account), classifies hard-refused vs degraded vs unsupported invariants, and establishes a posture-change control rule gating PRs across this doc, userguide/, and tests."
vantage:
  status-chip: true
---

# Confinement mode strategies

**Status:** 2026-12-03 — Initial draft for `v0.23`; the new posture-lock check is unbuilt. Existing code claims were verified against [`internal/setup/builtins.go`](../../internal/setup/builtins.go), [`internal/render/confinement.go`](../../internal/render/confinement.go), [`internal/setupcensus/census.go`](../../internal/setupcensus/census.go), [`internal/cli/run/`](../../internal/cli/run/assemble.go), [`internal/macosuser/`](../../internal/macosuser/seatbeltdeny.go), and [`internal/cli/host.go`](../../internal/cli/host.go).

> **In short.** Confinement modes must not grow organically or relax silently. Each built-in setup defines an explicit threat boundary across five axes, states what it intentionally does not enforce, and requires any posture change to update code, this strategy specification, `userguide/`, and boundary tests together.

**Why it matters.** yolo-jail runs across Linux namespaces, per-container VMs, macOS Seatbelt, a separate macOS user account, and unconfined host launches. Without an explicit strategy and drift gate, one compatibility tweak—widening an SBPL allow rule, relaxing a `:ro` check, adding a Linux capability, or aliasing another host cache—quietly alters what a mode guarantees.

**Needs your ruling:** [OQ-CM1](#OQ-CM1), [OQ-CM2](#OQ-CM2), [OQ-CM3](#OQ-CM3).

**Reads with:** [`what-yolo-is.md`](../reference/what-yolo-is.md) (charter and [`AgentAutonomy`](../reference/what-yolo-is.md#autonomy-is-a-confinement-policy)), [`named-setups.md`](../reference/named-setups.md) (setup fields and [security ceiling](../reference/named-setups.md#the-security-ceiling)), [`macos-user-model.md`](macos-user-model.md) (deny-by-default Seatbelt model), [`macos-no-vm-direction.md`](../reference/macos-no-vm-direction.md), [`misguided-agent-principle.md`](../reference/misguided-agent-principle.md), and [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md).

---

## 1. What already exists and why it is not enough

Four controls already constrain setup divergence in the tree:

- **Per-setup schema and guide census ([`internal/setupcensus/`](../../internal/setupcensus/census.go)):** `TestEveryConfigKeyHasACellOnEverySetup` and `TestEveryPackKindHasACellOnEverySetup` (`census_test.go`) force every config key and pack kind into one of six dispositions across `PodmanLinux`, `PodmanMac`, `AppleContainer`, and `MacosUser`. `guide_test.go` locks those cells to [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md), and `setupcensusnotices_test.go` / `internal/macosuser/setupcensus_test.go` pin `Warned` notices to launch printers.
- **Executable runtime-branch census ([`backendparity_test.go`](../../internal/cli/run/backendparity_test.go)):** Requires every `rt ==` branch in `internal/cli/run/` to carry a `parity:` marker or sit in `parityBacklog`.
- **Render and capability pins:** `TestProfileForEveryKind` (`internal/render/confinement_test.go`) pins `AgentAutonomy` off on `KindHost` and `KindUnset`; `HostFields` (`internal/render/fieldset.go`) and `hostConfigKeys` (`internal/render/configkeys.go`) classify host keys; `ptracecap_test.go` prevents dropping `--uidmap` or adding `--pid=host` beside `SYS_PTRACE`.
- **Seatbelt rule pins:** `TestEverySeatbeltDenyCarriesATestID` (`internal/macosuser/seatbeltdenies_test.go`) ties every `(deny ...)` line in [`seatbeltdeny.go`](../../internal/macosuser/seatbeltdeny.go) to a live `sandbox-exec` probe in `integration/macosuserseatbelt_test.go`, and `TestLaunchArgvIsConfined` pins `sandbox-exec -f`.

**Why that is insufficient.** First, those gates enforce *completeness and sync*, not *monotonicity*: a PR that moves a `setupcensus` cell from `Refused` to `Warned` or `Honored` (and updates `settings-per-setup.md` beside it), widens an SBPL `(allow ...)` rule, removes a `(deny ...)` + `#seatbelt-test-id:` pair, or adds a `--cap-add` in `podmanNestingArgs` passes green. Second, posture authority is split: `setupcensus` omits `host-self` (`render.hostConfigKeys`) and `host-yolo-account` (`Unconfined: true` on `macos-user`), and no single specification states each mode's intentional boundaries and non-goals.

## 2. Confinement strategies by setup

All confined setups follow the [misguided-agent principle](../reference/misguided-agent-principle.md): keep host credentials and user config out of an eager agent's reach rather than attempting full adversarial host containment over a writable workspace. Reserved Linux setups (`landlock-self`, `landlock-yolo-account`) and container+`yolo-account` remain unbuilt (`setup.Buildable` in [`builtins.go`](../../internal/setup/builtins.go)).

### 2.1 Threat-boundary matrix

| Setup (`AgentAutonomy`) | Filesystem | Network | Process / IPC | Keychain / Credentials | Host caches (`hostcas`) |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **`podman-self`** (`true`) Linux & macOS VM | `:ro` rootfs + `/opt/yolo-jail:ro`; `:ro` home skeleton (`podmanBaseMounts`); live `/workspace` RW with `:ro` `workspace_readonly` overlays; `refuseWorkspaceScope` blocks `$HOME` and yolo config/state dirs. | Bridge netns by default; optional host-loopback forwarding via `pasta`/`slirp4netns` (`hostloopback.go`). `network.mode = "host"` honored (on macOS, targets VM). | Private PID/IPC/cgroup (`--cgroupns=private`, `--pids-limit 32768`); rootless `--uidmap` (`0:0:1`, `1:1:65536`); `SYS_ADMIN`/`MKNOD`/`NET_ADMIN`/`NET_RAW`/`SYS_PTRACE`, `label=disable`, `unmask=/proc/sys`. | Host creds omitted unless granted via user `host_files`, `reads-host`, or broker loopholes; `--with-credentials` bound `:ro` (`jailGrantBindArgs`). | Aliases allowlisted cache subdirs only on rootless Linux matching jail platform (`planHostCASAlias`); excludes config/cred paths; degrades to private copy. |
| **`apple-container-self`** (`true`) macOS 26+ Apple silicon | Dedicated VM (`PrimVM`); `/workspace` RW; single writable `/home/agent` bind (no `:ro` home skeleton); `:ro` binds honored at `container >= 1.1.0` (`acROBindsFloor`). | Own bridged VM network only; `network.mode = "host"` and `forward_host_ports` refused (`NetworkRefusal`, `hostports.go`). | Hardware VM boundary (`--tmpfs` `/run`, `/dev/shm`); **no `--pids-limit` emitted** (`appliedResourceLimits`). | Host creds omitted as on `podman-self`, except single `host_files` file copies sit in writable `/home/agent`; container-to-Mac broker dialing fails on `container` 1.1.0. | Declined (`hostcas.Plan` backend gate); `cache_relocations` also absent/warned. |
| **`seatbelt-self`** (`true`) macOS (`ModeSelf`) | `DenyDefaultProfile` (`seatbeltdeny.go`): real `/workspace` RW, `.yolo/home`, `$TMPDIR`, `DARWIN_USER_TEMP_DIR`, `/nix/store`, `/opt/homebrew`, `/usr/local`, `/Applications` (`:ro`), and `closingDenies` on `.ssh`/TCC/taps; `/tmp` closed by default (`TmpPrivate`). | Shares Mac network stack and full loopback ([`OQ-MM7`](macos-user-model.md#OQ-MM7)); `network.mode = "bridge"` refused; remaps relayed over TCP. | SBPL `processBlocks`/`serviceBlocks` deny cross-process `procargs`, signals, `launchservicesd`, `pasteboard`, and `appleevent-send`. Same UID leaves `ipc-posix-sem` open. | SBPL denies `~/.ssh`, Keychains, `securityd`/`secd`, `ssh-agent` & container sockets; session `TMPDIR` credential view (`claudeCredentialView`). | Aliases allowlisted host caches RW (`planMacosUserHostCAS`) because sandbox owns files as invoking user; config/cred files excluded. |
| **`seatbelt-yolo-account`** (`true`) macOS (`_yolojail`) | Same `DenyDefaultProfile` + OS DAC separation via `sudo -n --user=_yolojail`; workspace outside `/Users/<name>` with ACLs; private per-setup home under `<ws>/.yolo/setups/`. | Same as `seatbelt-self`: shares Mac network stack and loopback (`network.mode = "bridge"` refused). | Same SBPL denies plus separate-UID process isolation (`ModeAccount`); `_yolojail` user is shared across account-mode workspaces. | Separate UID DAC backstop + SBPL denies; declared host keychain items read host-side into `0600` env (`DefaultHostKeychainRead`). | Declined for all stores (`hostcas.Plan` rejects non-self account ownership). |
| **`yolo host`: `host-self` / `host-yolo-account`** (`false`) | `host-self`: zero wall (real `$HOME`). `host-yolo-account` (macOS): `_yolojail` DAC separation with **no Seatbelt** (`Unconfined: true`); workspaces share `_yolojail`. | Real host network stack; `network.mode = "bridge"` refused (`NetworkRefusal`); container loopholes inert. | `host-self`: invoking user's processes/IPC. `host-yolo-account`: `_yolojail` UID separation only, no SBPL denies. | `host-self`: full host keychain and dotfiles. `host-yolo-account`: `_yolojail` cannot read human's home/keychain; host-read env file still passed. | Direct host caches (`host-self`) or `_yolojail` home (`host-yolo-account`); no `hostcas` aliasing. |

### 2.2 Conscious limits and intentional non-goals

- **`podman-self`:** Intentionally trades strict capability minimization (`SYS_ADMIN`, `MKNOD`, `NET_ADMIN`, `NET_RAW`, `SYS_PTRACE`, no `no-new-privileges`) so FUSE, nested Podman, and `nix` work cleanly inside a user namespace. Does **not** protect against host-root writes on rootful Linux (drops `hostcas`, loopback forwarding degrades), does **not** isolate UID/network namespaces in nested Podman-in-Podman (`--userns=host` and `--net=host` forced), shares one VM's memory on macOS, and accepts the intra-project bind-source swap race ([`OQ-SU7`](../reference/named-setups.md#OQ-SU7)).
- **`apple-container-self`:** Chosen for VM isolation without host `sudo`, intentionally accepting virtiofs file overhead, VZ retaining touched guest RAM until container exit, absent loophole/host-service reachability on `container` 1.1.0, missing `--pids-limit` and `cache_relocations`, and agent-writable single-file `host_files` copies.
- **`seatbelt-self`:** Built for native macOS disk/memory speed without a VM ([`macos-no-vm-direction.md`](../reference/macos-no-vm-direction.md)). Intentionally **does not** provide a separate-UID DAC backstop under SBPL, private loopback (`localhost` is the Mac's), `/workspace` path relocation, read-only mounts for skills/briefings (protected by `homeReadonlyDenies`, overwritten next launch), world-readable `/opt/homebrew`/`/usr/local`/`/Applications` exclusion, isolated `.venv`/`node_modules` for non-`uv` tools, or kernel-enforced memory/CPU/PID caps (memory is sampled every 2 s; `cpus` is build-env parallelism).
- **`seatbelt-yolo-account`:** Adds an unprivileged account backstop against wide SBPL rules or user `0600` files, while intentionally sharing the same Mac network stack, world-readable Mac software, BSD userland, advisory resource limits, and cross-workspace `_yolojail` account identity as `seatbelt-self`.
- **`yolo host` (`host-self`, `host-yolo-account`):** Zero-confinement environment manager (`KindHost`, `AgentAutonomy: false`, permission prompts on, briefing warns `"REAL machine"`). Enforces only host-floor binary resolution (`hostChildPath`), `security.blocked_tools` PATH shims (`hostBlockedChildPath`), and a `yolo ps` session record ([`SU-D12`](../reference/named-setups.md#SU-D12)); `host-yolo-account` ([`SU-R6`](../reference/named-setups.md#SU-R6)) adds `_yolojail` DAC isolation while intentionally leaving world-readable Mac files and other `_yolojail` workspaces reachable.

## 3. Hard refusals, degraded fallbacks, and unsupported paths

Boundaries fail closed when an enforced promise cannot hold ([P2](composable-sandbox-interface.md#p2-fail-closed-capabilities)); only non-security optimizations and explicitly disclosed platform limits degrade.

| Class | Invariant / Condition | Setups | Authority / Mechanism |
| :--- | :--- | :--- | :--- |
| **Hard-refused** | Workspace covers `$HOME`, `~/.config/yolo-jail`, `~/.local/share/yolo-jail`, or writable `mounts` breach | All confined | `refuseWorkspaceScope` (`workspacescopeguard.go`), `WorkspaceScopeBreach` |
| **Hard-refused** | `setup` / `[setups.*]` in project config, or `host` setup outside `yolo host` | All | [`named-setups.md`](../reference/named-setups.md#the-security-ceiling), `HostRefusal` (`builtins.go`) |
| **Hard-refused** | Written `network.mode` / `--network` impossible for setup; `forward_host_ports` on AC | All | `NetworkRefusal` (`networkrefusal.go`), `hostports.go` |
| **Hard-refused** | `:ro` context `mounts` or `host_files` dir when `container` CLI is `< 1.1.0` or unreadable | `apple-container-self` | `roBindsUnsupported` (`backendcaps.go`) — refuses/skips rather than binding RW |
| **Hard-refused** | Missing `_yolojail` / unmet `sudoers` / bad staging owner / peer conflict / `mise_store` | `seatbelt-*`, `host-yolo-account` | `PrivilegeUnmetFor` (`preconditions.go`), `refusePeer`, `runplan.go` |
| **Hard-refused** | Unbuilt setup (`landlock-*`, container+`yolo-account`, Linux `host-yolo-account`) or missing runtime | Unbuilt / missing binary | `setup.Buildable` (`builtins.go`), `MissingTechnologyError` |
| **Hard-refused** | `AgentAutonomy = true` on `KindHost` or `KindUnset` | `yolo host` | `ProfileFor` (`confinement.go`), `TestProfileForEveryKind` |
| **Degraded (disclosed)** | `workspace_readonly` on `container < 1.1.0` stays writable behind bold yellow warning | `apple-container-self` | `workspaceReadonlyMountArgs` (`mounts.go`) |
| **Degraded (disclosed)** | Host-loopback forwarding unavailable (rootful Podman, missing `passt`/`slirp4netns`) | `podman-self` | `hostloopback.go` (in-jail `reachability.go` still refuses enabled services if `requested`/`shared`) |
| **Degraded (disclosed)** | `hostcas` mismatch (rootful, nested, platform mismatch, account mode) falls back to private copy | `podman-self`, `seatbelt-*` | `planHostCASAlias`, `planMacosUserHostCAS` (`hostcasalias.go`) |
| **Degraded (disclosed)** | Missing/locked `hostkeychainenv`; non-`uv` `per_side_paths`; sampled `memory` / advisory `cpus` | `seatbelt-*` | `DefaultHostKeychainRead`, `backendlimits.go`, [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md) |
| **Unsupported (inert)** | Linux loopholes (`journal`, `cgroup-delegate`, `audio`) & `claude-oauth-broker` TLS terminator on Seatbelt; loopholes (except failed `openai-auth-broker`), `pids_limit`, `cache_relocations`, `devices`/`gpu`/`kvm` on AC; jail grants (`mounts`, `network.*`) on `host-self` | Setup-specific | `backendInertReason` (`loopholeinert.go`), `HostFields` (`fieldset.go`), `setupcensus` |

## 4. Posture-change control rule

Any PR or commit that **relaxes, widens, or changes** a confinement mode's posture—including adding container `--cap-add` / `--security-opt` / `--userns` relaxations, widening Seatbelt `(allow ...)` or removing a `(deny ...)`, adding a `hostcas` alias or host bind, enabling `AgentAutonomy`, downgrading a hard refusal to `Warned` or `Dropped`, or changing `setup.Buildable`—must clear all four gates in the same change:

1. **Conscious code declaration:** Put the change in the authoritative boundary package (`internal/setup`, `internal/render`, `internal/setupcensus`, `internal/macosuser/seatbeltdeny.go`, or `internal/cli/run/backendcaps.go`) with an explicit `Reason` or `parity:` tag (`backendparity_test.go`), never a silent fallback or unannotated `rt ==` branch.
2. **Strategy table + `userguide/` synced together:** Update [Section 2](#2-confinement-strategies-by-setup) and [Section 3](#3-hard-refusals-degraded-fallbacks-and-unsupported-paths) of this specification (or its graduated `docs/reference/` authority) alongside [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md) and [`confinement.md`](../../userguide/guides/confinement.md), checked by `internal/setupcensus/guide_test.go`.
3. **Boundary tests + posture lock pass:** Update or add boundary tests (`#seatbelt-test-id:` in `seatbeltdenies_test.go` + `integration/macosuserseatbelt_test.go`, `ProfileFor`/`HostFields` pins in `internal/render/`, refusal/`seal_test.go` assertions in `internal/cli/run/`), and update the checked-in posture lock ([OQ-CM1](#OQ-CM1)) with a justification whenever a posture changes.
4. **Agent briefing remains truthful:** Whenever a change alters filesystem writability, shared homes, loopback exposure, or loophole reachability, update `setupHeader`/`enforcementLines` (`internal/jailcontent/briefing.go`) and `backendLimits` (`internal/cli/run/backendlimits.go`).

## 5. Open questions

1. 💬 <a id="OQ-CM1"></a>**[OQ-CM1](#OQ-CM1): How should `just check-ci` gate posture relaxation against silent drift?**

   Existing tests (`setupcensus/guide_test.go`, `backendparity_test.go`, `seatbeltdenies_test.go`) verify completeness and sync, so a PR that weakens a boundary in code and docs simultaneously still passes green. We need a deterministic monotonicity check before `v0.23` lands.

   - **A — Checked-in posture-lock test in Go (`just test-fast`):** Snapshot each setup's boundary dispositions (`Refused` / `Warned` / `Honored`), `ProfileFor` vectors, `HostFields`, `#seatbelt-test-id:` set, and container security flags (`--cap-add`, `--security-opt`, `--userns`, `--pids-limit`) in a versioned Go lock table; any posture delta fails `just test-fast` until deliberately updated with a justification string.
   - **B — GitHub Actions path-diff check:** Require a PR label or simultaneous `docs/` + `userguide/` diff whenever a PR modifies `seatbeltdeny.go`, `assemble*.go`, `hostcas/`, or `render/confinement.go`.

   <!-- vantage: question id=OQ-CM1 leaning="A — runs locally inside `just check-ci` with zero workflow-label friction and pins exact runtime flags directly." -->

   _Leaning:_ A — runs locally inside `just check-ci` with zero workflow-label friction and pins exact runtime flags directly.

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 <a id="OQ-CM2"></a>**[OQ-CM2](#OQ-CM2): Should `internal/setupcensus` add `host-self` and `host-yolo-account`, or keep host coverage in `internal/render`?**

   `internal/setupcensus` covers the four jail/guest setups (`PodmanLinux`, `PodmanMac`, `AppleContainer`, `MacosUser`), while `host-self` lives in `render.hostConfigKeys` (`internal/render/configkeys.go`) and `host-yolo-account` (`Unconfined: true` on `macos-user`) currently spans both without its own census column.

   - **A — Add `HostSelf` and `HostYoloAccount` to `setupcensus`:** Unifies all six built setups in one exhaustive code-to-`userguide/` table, requiring host columns or scoped column rules in `settings-per-setup.md`.
   - **B — Keep `setupcensus` for confined setups (`KindJail` / `KindGuest`) and extend `render.hostConfigKeys` for `host-yolo-account`:** Smaller diff that keeps `HostFields` separation and avoids churning `settings-per-setup.md`'s four-column tables until `host-yolo-account` expands beyond macOS.

   <!-- vantage: question id=OQ-CM2 leaning="B for v0.23 — closes the `host-yolo-account` gap in `render.hostConfigKeys` without churning `settings-per-setup.md`'s four-column layout." -->

   _Leaning:_ B for `v0.23` — closes the `host-yolo-account` gap in `render.hostConfigKeys` without churning `settings-per-setup.md`'s four-column layout.

   **Answer:**
   > _(empty — fill in when decided)_

3. 💬 <a id="OQ-CM3"></a>**[OQ-CM3](#OQ-CM3): Should rootful Linux `podman-self` remain a degraded warning or require explicit opt-in?**

   Rootful Podman (`podman info` `Rootless=false`) maps container UID 0 to host root, writing root-owned workspace files, disabling `hostcas`, and dropping rootless loopback forwarding—today without a launch notice about root file ownership. Nested Podman-in-Podman separately forces `--userns=host` and `--net=host`.

   - **A — Keep rootful degraded with an explicit launch disclosure:** Print one non-suppressible line when `Rootless=false` outside a nested jail (matching `SelfModeDisclosure`), disclosing host-root file ownership and absent `hostcas`.
   - **B — Refuse rootful Podman unless `YOLO_ALLOW_ROOTFUL=1` or user config opts in:** Treats rootful file ownership and weakened isolation as an explicit posture downgrade while leaving nested Podman automatic inside a jail.

   <!-- vantage: question id=OQ-CM3 leaning="A — surfaces the root-ownership trap clearly without breaking CI or intentional rootful hosts." -->

   _Leaning:_ A — surfaces the root-ownership trap clearly without breaking CI or intentional rootful hosts.

   **Answer:**
   > _(empty — fill in when decided)_