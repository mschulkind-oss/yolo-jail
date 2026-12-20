---
title: "Backend parity — the setup census, the six dispositions, and applied-state briefings"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: 731f95930
covers:
  - internal/setupcensus/
  - internal/cli/run/backendparity_test.go
  - internal/cli/run/backendcaps.go
  - internal/cli/run/ctxmounts.go
  - internal/cli/run/hostports.go
  - internal/cli/run/sharednetwork.go
  - internal/cli/run/loopholeinert.go
  - internal/entrypoint/darwinhomelayout.go
  - internal/jailcontent/briefing.go
  - userguide/reference/settings-per-setup.md
tags: [backends, apple-container, macos-user, parity, silent-drop, setup-census]
summary: "How yolo keeps its four jail setups honest: a six-state disposition vocabulary, an exhaustive code-level setup census checked against the user guide and runtime warning printers, a branch-annotation check in the run pipeline, applied-state briefings, and the macOS hardware measurements that govern Apple Container and macos-user."
---

# Backend parity — the setup census, the six dispositions, and applied-state briefings

**Status:** Verified 2026-12-03 against `731f95930`. MEASURED: Linux unit tests for
`internal/setupcensus`, the `// parity:` branch census, applied-state briefings, and `BP-D38` /
`BP-D39`; macOS CI hardware runs for the fourteen parity fixes (`#1`–`#14`), Apple Container's
`:ro` and single-file bind behavior, and the 126-run container-to-host reachability probe on
`container` 1.1.0. UNMEASURED on macOS hardware: `network.mode: "host"` on Podman Machine on a
Mac ([BP-D38](#BP-D38)), top-level `host_files` folder links on `seatbelt-yolo-account`
([BP-D39](#BP-D39)), and Apple's documented `--localhost` DNS route (see
[Unverified on macOS](#unverified-on-macos)).

**Graduation is complete.** This reference replaced the design document `docs/design/backend-parity.md`
on 2026-12-03 (`2a759ca89`, *docs: graduate backend-parity design to reference*), which deleted that
design document and repointed every inbound link to this file. No graduation step remains. The one
open piece of work is hardware observation of the cells under
[Unverified on macOS](#unverified-on-macos), tracked in [`roadmap.md`](../plans/roadmap.md) among
the owner's Mac checks; it is a Mac verification, not a design or graduation step.

yolo runs jails on four setups across three backends: `podman` on Linux, `podman` on macOS,
Apple Container (`container`), and `macos-user` (`seatbelt-self` / `seatbelt-yolo-account`).
Every backend difference is classified in code using a six-state disposition vocabulary where
*achieved by a different mechanism* (`HonoredBy`) is first-class, so a new config key, pack
contribution kind, or runtime branch cannot silently drop behavior on another setup.

**Reads with:** [`macos-user-nix-and-features.md`](macos-user-nix-and-features.md) (that
backend's inert-feature inventory), [`host-render-target.md`](host-render-target.md)
(`render.FieldSet` — the sibling platform-blind notch census),
[`macos.md`](../../userguide/guides/macos.md) and
[`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md) (the user-facing
per-setup guide).

| Part | Lives in |
| :--- | :--- |
| The four-setup census over config keys, aspects, and pack kinds | `internal/setupcensus` (`census.go`, `configkeys.go`, `kinds.go`) |
| Schema exhaustiveness, code-citation, and user-guide checks | `internal/setupcensus` (`census_test.go`, `citations_test.go`, `guide_test.go`) |
| Runtime-branch `// parity:` annotation check | `internal/cli/run/backendparity_test.go` |
| Shared backend predicates (`roBindsUnsupported`, `appliedNetMode`, `appliedResourceLimits`) | `internal/cli/run/backendcaps.go` |
| Applied context-mount, host-port, and shared-network decisions | `internal/cli/run/ctxmounts.go`, `hostports.go`, `sharednetwork.go` |
| Inert loophole and platform-gap launch notices | `internal/cli/run/loopholeinert.go`, `internal/macosuser` |
| Per-workspace `host_files` redirects and folder links on `seatbelt-yolo-account` | `internal/entrypoint/darwinhomelayout.go` |
| Applied-state briefing composition | `internal/jailcontent/briefing.go`, `briefingtopics.go` |
| Hardware parity integration suites | `integration/applecontainerparity_test.go`, `integration/macosuserparity_test.go` |

---

## Two structural splits in the run pipeline

```mermaid
flowchart TD
    Run["Run() — config, runtime resolution, pack staging, launch flags"]
    Run -->|"rt == macos-user"| MU["MacosUserRun — internal/macosuser<br/>SBPL sandbox, dscl, sandbox-exec"]
    Run --> RC["runContainer"]
    RC --> AB{"rt == container?"}
    AB -->|yes| AC["appleContainerBaseMounts<br/>one wsState bind at /home/agent"]
    AB -->|no| PM["podmanBaseMounts<br/>:ro GlobalHome + per-workspace overlays"]
```

Two structural facts shape backend parity:

1. **`macos-user` returns before `runContainer`.** Anything living in `runContainer` is absent
   unless `internal/macosuser` rebuilds it or the logic is hoisted above the dispatch (as pack
   staging, the config-change approval gate, launch flags, and the inert-loophole report are).
2. **Apple Container shares the container pipeline but not the mount model.** It binds all of
   `wsState` at `/home/agent` in one mount (a device-count workaround) instead of podman's `:ro`
   home skeleton plus per-workspace overlays. That single bind satisfies some mechanisms and
   defeats others depending on which side of the podman mount an argv reads from:
   - `wsState` → the Apple Container bind already covers it.
   - `paths.GlobalHome()` → it does not, because that is a different host directory and no bind
     on that backend reaches it unless explicitly added.

> [!IMPORTANT]
> **Apply the same check to every `-e` carrying a container path.** A `-v` puts both sides of a
> mount on one line; an `-e` puts the container path on one line and the host side nowhere.
> `YOLO_PACK_ROOT` once named a tree that podman bind-mounted and Apple Container never
> materialized, causing the entrypoint to resolve into an empty directory silently (issue #44,
> fixed in `d6e7684f`). `TestNoJailEnvVarNamesAnUnreachableHostPath`
> ([`hostpathenv_test.go`](../../internal/cli/run/hostpathenv_test.go)) enforces that every
> container-path env var lands on a destination the backend actually mounts.

---

## The six dispositions

Every mechanism on a setup — and every runtime-identity branch in `internal/cli/run` — is in
exactly one of six states (`setupcensus.Disposition`):

| Disposition | Meaning | Example |
| :--- | :--- | :--- |
| **Honored** | Works by the same mechanism | `network.ports` on Apple Container |
| **HonoredBy** | Works by a *different* mechanism — which must be named | Pack `state` `scope: workspace` on Apple Container: the single `wsState` bind already puts it in the per-workspace tier |
| **Warned** | Absent, and the launch says so | `cache_relocations` on Apple Container |
| **Dropped** | Absent, silently, and deliberately so | `resources.pids_limit` and `ephemeral_storage` on Apple Container |
| **Refused** | **The launch** refuses and names the key | A pack `mount` or `mounts` entry under a home on `macos-user` (`DP-D15`), `network.forward_host_ports` on Apple Container ([BP-D20](#BP-D20)) |
| **NotApplicable** | The capability question does not arise on the other backends | `canNest(rt)` is a fact about podman-in-podman, not a gap in Apple Container |

> [!WARNING]
> **`Refused` is about the launch.** A mechanism that declines a single mount and prints a skip
> line while continuing the launch is `Warned`, not `Refused`. `Refused` is reserved for setups
> that stop the launch rather than proceed without a key they never tolerated.

**Why `HonoredBy` must name the mechanism.** A boolean "supported?" check cries wolf whenever a
backend achieves the same outcome another way, while an unreasoned "covered" label hides partial
coverage (the single `wsState` bind covers per-workspace dirs and *not* machine-wide dirs).
Every `HonoredBy` cell names the code path that delivers it, and `citations_test.go` checks that
the named symbol exists.

---

## The setup census

[`internal/setupcensus`](../../internal/setupcensus/census.go) is a leaf package importable by
both `internal/cli/run` and `internal/macosuser` ([BP-D16](#BP-D16)). It is a sibling to
`render.FieldSet`, not an extension: `FieldSet` is deliberately platform-blind
(`internal/render/confinement.go`), while `setupcensus` classifies jails across the four setups
(`PodmanLinux`, `PodmanMac`, `AppleContainer`, `MacosUser`).

The census maps `(setup, entry)` to a `Cell{Disposition, Reason, Notice, By}` over two closed
vocabularies:

- `config.TopLevelConfigKeys()` (`internal/setupcensus/configkeys.go`)
- `packdecl.KnownKinds()` (`internal/setupcensus/kinds.go`)

Where a sub-mechanism parts from its parent key or kind on at least one setup, it carries its own
four-cell entry called an **aspect** (such as `resources.pids_limit`, `network.ports`, or
`program.patches`, [BP-D17](#BP-D17)).

Five automated checks hold the census true:

- **Schema exhaustiveness** ([`census_test.go`](../../internal/setupcensus/census_test.go)):
  every key in `config.TopLevelConfigKeys()` and every kind in `packdecl.KnownKinds()` has a
  cell on every setup; the census classifies nothing absent from the schema; every cell has a
  reason; every `HonoredBy` or `Warned` reason names code; every aspect differs from its parent
  on at least one setup and is never nested inside another aspect.
- **User-guide parity** ([`guide_test.go`](../../internal/setupcensus/guide_test.go),
  [BP-D18](#BP-D18)): [`userguide/reference/settings-per-setup.md`](../../userguide/reference/settings-per-setup.md)
  is parsed table by table against the census so every row a census entry names gives the
  census's disposition, every silent or refusing cell on a non-Linux-podman setup has a census
  cell of its own, and no page of `userguide/` repeats a claim the census has contradicted.
- **Runtime notice printers** ([BP-D19](#BP-D19)): every `Warned` cell that prints a launch
  warning holds its user-facing text in `Notice` and names its printer in `By`. The printers call
  `setupcensus.Warning(setup, path)` at run time — the macos-user arm in `run.go` /
  `loopholeinert.go`, the orchestrator in `internal/macosuser`, the darwin boot,
  `notePodmanMacHostNetwork` in `sharednetwork.go`, and Apple Container's `cache_relocations`
  skip in `appleContainerBaseMounts`. Tests in `internal/cli/run/setupcensusnotices_test.go` and
  `internal/macosuser/setupcensus_test.go` drive each printer through its call site.
- **Code citations** ([`citations_test.go`](../../internal/setupcensus/citations_test.go)): every
  `symbol (file.go)` cited in a cell's reason is checked against the tree.
- **Shared vocabulary** (`TestParityMarkersSpeakTheCensusVocabulary` in
  [`backendparity_test.go`](../../internal/cli/run/backendparity_test.go)): `// parity:` branch
  markers accept exactly the census's six dispositions.

**Live `Refused` members** in the schema include: a pack `mount` or `mounts` entry under a home
folder on `macos-user` (`DP-D15`), an unbuildable `packages` entry on every setup,
`network.forward_host_ports` on Apple Container ([BP-D20](#BP-D20), refused by
`appleContainerForwardRefusal` in `internal/cli/run/hostports.go` before starting socat; a
localhost provider's implicit forward takes `mergeHostForwards` / `forwardHostPortsArgs` and is
not refused), a written `network.mode` the setup's technology cannot hold
([`SU-R5`](named-setups.md#SU-R5): `host` on Apple Container, `bridge` on
`macos-user`), and `resource_groups` on non-Linux setups
([`OQ-RG1`](../design/resource-groups.md#decision-ledger)).

**Four limits a census cannot cover:**

1. **Correctness of an honored mechanism.** A census prevents *silent* drops; it cannot prove
   that an emitted argv executes cleanly on the backend. Class tests (`hostpathenv_test.go`,
   `hosthometier_test.go`) and hardware tests cover that half.
2. **Unmodeled sub-keys.** Sub-mechanism drops inside an honored parent only become visible once
   modeled as an aspect.
3. **Host-specific runtime behavior.** Anything depending on macOS or Apple Container's VM
   behavior requires hardware measurement.
4. **Affirmative lies in the briefing.** Covered separately by
   [Applied-state briefings](#applied-state-briefings).

### The branch annotation check

[`internal/cli/run/backendparity_test.go`](../../internal/cli/run/backendparity_test.go) scans
`internal/cli/run` for every line that branches on runtime identity and requires a trailing
`// parity: <Disposition> — <reason>` drawn from the six dispositions (or an explicit entry in
`parityBacklog`). A new undeclared branch fails the test.

The annotation check is per *code site*, so it complements rather than replaces `setupcensus`:
it cannot see an absent mount (which has no branch line), it treats a declared-but-wrong branch
as classified, it ignores forks on `o.IsMacOS` / `runtime.GOOS` / capability probes, and its
scope is `internal/cli/run` only.

### Deliberately silent drops

Two sub-mechanisms are intentionally `Dropped` without a launch warning, because warning on
absent defaults trains users to ignore warnings that matter ([OQ-BP-3](#OQ-BP-3)):

| Mechanism | Setup | Why no warning |
| :--- | :--- | :--- |
| `resources.pids_limit` | Apple Container | `memory` and `cpus` are emitted; a per-sub-key warning inside an honored parent is noise |
| `ephemeral_storage` | Apple Container | Scratch is always `--tmpfs` there (recorded in `config_ref.txt`, unverified on hardware) |

### Settled silent-drop fixes

The two remaining unruled silent drops from the initial census were settled and built as
designer decisions reversible by the owner:

1. **`network.mode: "host"` on podman on a Mac ([BP-D38](#BP-D38), settling [OQ-BP6](#OQ-BP6)).**
   - When a non-sealed `podman` launch on macOS (`IsMacOS && rt == "podman"`) resolves
     `network.mode == "host"`, `--net=host` stays emitted to Podman Machine's Linux VM so shared
     Linux/macOS configs keep launching.
   - `notePodmanMacHostNetwork` (`internal/cli/run/sharednetwork.go`) prints one non-suppressible
     launch warning read from `setupcensus` (`network.mode_host` on `PodmanMac` is `Warned`),
     stating that `--net=host` applies to the Podman Machine VM rather than the Mac and naming
     the next steps (`--setup seatbelt-self` or `yolo config unset network.mode`).
   - `sharesLauncherNetns` returns `false` on macOS podman even when `netMode == "host"`, so
     loopback-TLS daemons advertise the host gateway instead of `127.0.0.1`, `YOLO_HOST_LOOPBACK`
     stays `unknown` instead of `shared` (avoiding spurious reachability refusals), and
     `SharedNetworkFact` is not emitted.
   - `networkTopic` (`internal/jailcontent/briefingtopics.go`) states that host networking shares
     the Podman Machine VM's network stack rather than the Mac's.
   - Pinned by `TestPodmanMacHostModeDoesNotShareMacNetns` (`internal/cli/run/sharednetwork_test.go`).

2. **New top-level `host_files` folders on `seatbelt-yolo-account` ([BP-D39](#BP-D39), settling [OQ-BP7](#OQ-BP7)).**
   - When `DarwinHomeLayout` (`internal/entrypoint/darwinhomelayout.go`) has a workspace sidecar
     (`Sidecar != ""`, i.e., `seatbelt-yolo-account`), every resolved `host_files` entry with
     `StagingFor(packs) == config.HostFileStagingWritableDir` has its first home-relative
     segment `<top>` deduplicated, sorted, and linked per workspace:
     `/Users/_yolojail/<top>` → `<sidecar>/writable-home/<top>` (creating
     `<sidecar>/writable-home/<top>` in `Dirs` under the `linkedSidecarPaths` guard).
   - No silent migration or deletion ([`OQ-HT2`](macos-user-home-tiers.md#oq-ht2)): if
     `/Users/_yolojail/<top>` already exists as a real directory from an earlier launch, the
     launch refuses naming the path and giving the narrow `sudo rm -rf` command
     (`occupiedLayoutError`).
   - Pinned by `TestWithHostFileDirLinksPerWorkspace` (`internal/entrypoint/darwinhomelayout_test.go`).

---

## Applied-state briefings

Briefings are composed from what the launch **actually emitted**, not from raw config, so a jail
is never told a capability is active when the backend did not apply it:

- `appliedNetMode` and `appliedResourceLimits` (`internal/cli/run/backendcaps.go`) are shared
  between argv assembly (`assemble.go`, `assemble_parts.go`) and briefing preparation
  (`prepare.go`).
- Context mounts are decided per entry by `internal/cli/run/ctxmounts.go` on container backends
  and by macos-user's own decider ([`context-mounts.md` CX-D20](context-mounts.md#CX-D20)), so
  the briefing lists only `/ctx` paths the backend actually bound or delivered.
- Loopholes advertised in the briefing are gated by the backend's actual started daemons.

Pinned by `internal/cli/run/briefingapplied_test.go` and
`internal/jailcontent/briefingapplied_test.go`.

---

## Hardware measurements and backend constraints

### Apple Container read-only and single-file binds

- **`:ro` binds are version-gated at `acROBindsFloor = "1.1.0"`** (`roBindsUnsupported` in
  `internal/cli/run/backendcaps.go`). Measured on 2026-09-14 (macOS 26.5 arm64, `container`
  1.1.0, `TestAppleContainerHonorsReadOnlyBinds`): `container` 1.1.0 honors `-v src:dest:ro`,
  inverting the earlier upstream bug ([apple/container#889](https://github.com/apple/container/issues/889)
  on 0.12.3). Below `1.1.0` — and **fail-closed whenever the version cannot be read** — `:ro`
  host-home binds are refused with a reason rather than downgraded to writable binds.
- **Single-file binds work on `container` 1.1.0**, refuting
  [apple/container#1089](https://github.com/apple/container/issues/1089) (measured 2026-09-14,
  `TestAppleContainerBindsASingleFile` in
  [`applecontainer_test.go`](../../integration/applecontainer_test.go)). `run.acMaterialize`
  keeps copying `reads-host` and single-file `host_files` sources into `.yolo-ctx` by choice so
  they require no version floor. The `/dev/null` shadow skip stands because a `/dev/null` bind
  arrives but reads `ENXIO`.
- **Class invariant:** `TestNoHostHomeBindSurvivesOnAppleContainer`
  ([`hosthometier_test.go`](../../internal/cli/run/hosthometier_test.go)) enforces that below
  the `:ro` floor no Apple Container bind has its source under the user's real host home; a
  mechanism must either materialize a copy or refuse with a reason.

### Container-to-host reachability on Apple Container

`TestAppleContainerReachesHostLoopback`
([`applecontainer_test.go`](../../integration/applecontainer_test.go)) measures whether an Apple
Container container can exchange bytes with a listener on the Mac (`127.0.0.1`, `0.0.0.0`, or
the vmnet gateway `192.168.64.1`).

**Measured across all 126 runs from 2026-09-15 through 2026-10-03** (`container` 1.1.0, macOS
26.5, latest run 37133569003 at `5ca9b7485`):

| The container dials | `127.0.0.1` listener | `0.0.0.0` listener | `192.168.64.1` listener |
| :--- | :--- | :--- | :--- |
| `host.containers.internal`, `host.docker.internal`, `gateway.docker.internal` | name does not resolve | name does not resolve | name does not resolve |
| `127.0.0.1` (container loopback) | refused | refused | refused |
| `192.168.64.1` | refused | connects, carries nothing (116× `ENOTCONN` after accept, 10× no accept) | connects, carries nothing (`ENOTCONN` after accept) |

Local Network privacy ([TN3179](https://developer.apple.com/documentation/technotes/tn3179-understanding-local-network-privacy))
is not the cause on this evidence: TN3179 exempts listening/accepting, the peer address
`192.168.64.x` is the container's own vmnet IP, and when the test binary's own outgoing vmnet
dials stopped returning `EHOSTUNREACH` on 2026-10-03 this probe's verdict did not change.

**Consequence for loopholes on Apple Container:**

- Only `openai-auth-broker` (and Claude's broker when delivering the file-based credential view)
  starts under `loopholeAllow`; all other pack loopholes are reported inert by
  `backendInertReason`.
- The OpenAI service is unreachable there (`127.0.0.1` bind + `host.containers.internal`
  advertisement), and no launch is refused for it because Apple Container's host-loopback
  disposition is `unknown`, which the in-jail witness
  [never escalates](loopback-tls-reachability.md#what-may-escalate).
- Apple's documented `sudo container system dns create <domain> --localhost <IPv4>` route
  (redirecting via `pf` in `com.apple.container`; fixed for internet-drop side effects in
  `container` 1.5.0, [apple/container#2256](https://github.com/apple/container/pull/2256)) has
  not been measured. Adopting it would require an Apple Container arm in `advertiseHostFor` and
  a user-run `sudo` step.

### Hardware parity test matrix

Fourteen backend-parity defects shipped on 2026-08-24 (`3e2cde0c`..`4402e33a`); every row has a
named hardware test in
[`applecontainerparity_test.go`](../../integration/applecontainerparity_test.go) or
[`macosuserparity_test.go`](../../integration/macosuserparity_test.go), or an argv-level Linux
pin:

| # | Mechanism fixed | Backend | Hardware test | Verified run |
| :--- | :--- | :--- | :--- | :--- |
| 1 | Pack machine-wide `state` dirs mounted from `GlobalHome` | AC | `TestAppleContainerMachineWideTierArrives` | `apple-container.yml` (green since 2026-09-14) |
| 2 | Copy-if-missing rescue for stranded machine-wide copy | AC | `TestAppleContainerRescuesAStrandedSharedDir` | `apple-container.yml` (HOLDS, 2026-09-25 & 2026-10-03) |
| 3 | `reads-host` grants materialized via `YOLO_CTX_ROOT` | AC | `TestAppleContainerReadsHostGrantArrives` | `apple-container.yml` (HOLDS, 2026-09-25 & 2026-10-03) |
| 4 | `host_files` file sources unmasked via `acMaterialize` | AC | `TestAppleContainerHostFilesSourceArrivesUnmasked` | `apple-container.yml` (HOLDS, 2026-09-25 & 2026-10-03) |
| 5 | Pack `launch` flags hoisted above `macos-user` dispatch | `macos-user` | Argv-pinned on Linux | Linux unit suite |
| 6 | Inert loopholes reported on `macos-user` | `macos-user` | `TestMacosUserReportsOnlyPlatformInertLoopholes` | `macos-user.yml` run 36719581090 (`8f7468dd`, 2026-09-30) |
| 7 | Config-declared loopholes reported on both backends | AC + `macos-user` | `TestMacosUserStartsAConfigDeclaredLoophole` (AC half is a launch line) | `macos-user.yml` run 36719581090 (2026-09-30) |
| 8 | Briefing advertises no unstarted loopholes | AC + `macos-user` | `TestAppleContainerBriefingAdvertisesNoLoopholes` | `apple-container.yml` (HOLDS, 2026-09-25 & 2026-10-03) |
| 9 | `resources` and `cache_relocations` notices (`cache_relocations` delivered by link + Seatbelt rules since 2026-10-05, [`cache-relocation.md`](cache-relocation.md#macos-user-a-link-plus-seatbelt-rules)) | `macos-user` | `TestMacosUserSaysResourcesAndRelocationsAreIgnored` | `macos-user.yml` run 36719581090 (2026-09-30) |
| 10 | Explicit `network.mode: host` keeps published ports (now refused on AC by `SU-R5`) | AC | `TestAppleContainerExplicitHostModeKeepsPublishedPorts` | `apple-container.yml` run 37133569003 (`5ca9b7485`, 2026-10-03, HOLDS) |
| 11, 13 | `:ro` host-home binds (pack `mount` + nvim config) gated at `acROBindsFloor` | AC | `TestAppleContainerHonorsReadOnlyBinds` | `apple-container.yml` (pass, 2026-09-14 & 2026-10-03) |
| 12 | Single-file pack `mount` (premise refuted on `container` 1.1.0) | AC | `TestAppleContainerBindsASingleFile` | `apple-container.yml` (pass, 2026-09-14 & 2026-10-03) |
| 14 | `reads-host` and `host_files` byte delivery on `macos-user` | `macos-user` | `TestMacosUserDeliversHostBytesByCopy` | `macos-user.yml` run 36719581090 (2026-09-30) |

**Local Network privacy note for `#10`:** on 2026-09-25, non-Apple binaries (ad-hoc-signed Go
dialers, Homebrew/pyenv `python3`, and Homebrew `container` helpers) received `EHOSTUNREACH` on
direct vmnet dials (`192.168.64.x`) while `/usr/bin/nc` and `/usr/bin/python3` connected.
`acLocalNetworkFinding` in `applecontainerparity_test.go` diagnoses that pattern when it recurs;
by 2026-10-03 both direct dials and `127.0.0.1` published ports succeeded on the runner Mac
([`mac-actions-runner.md`](mac-actions-runner.md)).

---

## Unverified on macOS

These behaviors are unit-tested on Linux and have not yet been observed on Mac hardware:

- **`BP-D38` on Podman Machine on a Mac:** observing `network.mode: "host"` printing the
  census-backed VM warning, keeping `YOLO_HOST_LOOPBACK=unknown`, and rendering the VM-loopback
  briefing on a real macOS Podman Machine launch.
- **`BP-D39` on `seatbelt-yolo-account`:** observing `DarwinHomeLayout` linking a new top-level
  `host_files` folder (`/Users/_yolojail/<top>` → `<sidecar>/writable-home/<top>`) and refusing
  an occupied real directory with `sudo rm -rf` on a real Mac.
- **Apple's `--localhost` DNS route** for container-to-host traffic on `container` 1.5.0+ (manual
  Terminal probe in [Container-to-host reachability on Apple Container](#container-to-host-reachability-on-apple-container)).
- **Implicit localhost-provider forwards on Apple Container** (`mergeHostForwards` /
  `forwardHostPortsArgs`), read from code and unmeasured.

---

## Non-goals

- **No refusal of previously tolerated keys.** A shared config is legitimately used on Linux and
  macOS; `Refused` applies only to setups that never honored the key.
- **No per-workspace homes on `seatbelt-yolo-account`.** `HOME` stays `/Users/_yolojail`, with
  per-workspace dirs arriving as symlinks into `<workspace>/.yolo/home`
  ([`macos-user-home-tiers.md`](macos-user-home-tiers.md),
  [`OQ-HT4`](macos-user-home-tiers.md#oq-ht4)).
- **No `rlimit` emulation of container `resources` on `macos-user`.** `RLIMIT_AS` is not
  `--memory` and `RLIMIT_NPROC` collides across concurrent sessions. `io`, `cpus`, and `memory`
  use their own disclosed mechanisms
  ([`io-priority.md` IO-D13](io-priority.md#IO-D13),
  [`declaration-parity.md` DP-I8, DP-I9](declaration-parity.md#decision-ledger));
  `pids_limit` stays `Warned`, naming macOS's per-UID `kern.maxprocperuid` cap and `podman-self`
  for a kernel-enforced per-jail PID cap ([`DP-I16`](declaration-parity.md#DP-I16)).
- **No reimplementing volumes, cgroups, or mount namespaces** on backends that lack them. The
  goal is that no setting lies, not that every backend grows every feature.

---

## Why it's this way

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="BP-D39"></a><a id="OQ-BP7"></a>BP-D39 ([OQ-BP7](#OQ-BP7)) | *Designer decision (2026-12-02, reversible by the owner).* **Option B — link each new top-level `host_files` folder per workspace on `seatbelt-yolo-account` (`/Users/_yolojail/<top>` → `<sidecar>/writable-home/<top>`).** For every resolved `host_files` entry with `StagingFor(packs) == HostFileStagingWritableDir`, `DarwinHomeLayout` links its first home-relative segment into `<sidecar>/writable-home/<top>` (creating the sidecar dir first under `linkedSidecarPaths`, deduplicated and sorted); an occupied real directory at `/Users/_yolojail/<top>` from an earlier launch refuses with the narrow `sudo rm -rf` remedy rather than migrating or overwriting ([`OQ-HT2`](macos-user-home-tiers.md#oq-ht2)). Also updates `setupcensus`'s `host_files` `MacosUser` cell (covering both `HT-D9` home-root files and top-level folders). Rejected alternatives: **A** (warn at launch while still overwriting across workspaces) and **C** (keep silent). Numbered after [`pack-binaries.md`](pack-binaries.md) (`BP-D21`–`BP-D32`) and [Scoped broker policy](scoped-broker-policy/README.md) (`SBP-D1`–`SBP-D37`, originally numbered `BP-D1`–`BP-D37`) so `BP-D` IDs stay unique across `docs/` | 2026-12-02 | [Settled silent-drop fixes](#settled-silent-drop-fixes) | ✅ |
| <a id="BP-D38"></a><a id="OQ-BP6"></a>BP-D38 ([OQ-BP6](#OQ-BP6)) | *Designer decision (2026-12-02, reversible by the owner).* **Option A — warn at launch, stop treating `network.mode: "host"` on podman on a Mac as sharing the Mac's network namespace, and correct the briefing.** `--net=host` stays emitted to the Podman Machine Linux VM so shared Linux/macOS configs keep launching; a census-backed `Warned` notice names `network.mode`, states it applies to the VM rather than the Mac, and gives the next steps (`--setup seatbelt-self`, `yolo config unset network.mode`); `sharesLauncherNetns` returns `false` on macOS podman so daemons advertise the host gateway, `YOLO_HOST_LOOPBACK` stays `unknown` (preventing spurious reachability refusals), and `SharedNetworkFact` is not printed; `networkTopic` states that `localhost` is the VM's loopback rather than the Mac's. Rejected alternatives: **B** (refuse the launch — breaks Linux/macOS portability for shared project configs) and **C** (keep silent — leaves the agent briefing false and the witness prone to spurious refusals) | 2026-12-02 | [Settled silent-drop fixes](#settled-silent-drop-fixes) | ✅ |
| <a id="BP-D20"></a>BP-D20 | *Implementation decision.* **`network.forward_host_ports` on Apple Container refuses the launch, naming the key, before anything starts.** `appleContainerForwardRefusal` (`internal/cli/run/hostports.go`) refuses after argv assembly and before the keeper starts socat, naming the key, each entry, and `--setup podman-self`, because `container run` 1.1.0 previously failed naming the socket and the backend carries no container-to-Mac traffic. A localhost provider's implicit forward is not this key and is not refused | 2026-10-05 | [The setup census](#the-setup-census) | ✅ |
| <a id="BP-D19"></a>BP-D19 | *Implementation decision.* **The macos-user notice block (and Apple Container's `cache_relocations` skip) reads the census at run time.** A `Warned` cell's user-facing words live in `Notice` with `By` naming the printer; each printer calls `setupcensus.Warning(setup, path)` so no printer keeps a private copy of the words. `program.patches` and `files.patches` name per-pack items and are routed to their printers by test instead | 2026-10-05 | [The setup census](#the-setup-census) | ✅ |
| <a id="BP-D18"></a>BP-D18 | *Implementation decision.* **The user guide's per-setup page is checked against the census, not generated from it.** [`guide_test.go`](../../internal/setupcensus/guide_test.go) verifies every setup table in [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md) against the census and bans contradicted claims across all of `userguide/`, while keeping user prose in Markdown rather than Go | 2026-10-05 | [The setup census](#the-setup-census) | ✅ |
| <a id="BP-D17"></a>BP-D17 | *Implementation decision.* **Aspects: a sub-mechanism gets cells of its own only where it parts from its key.** An aspect (`resources.pids_limit`, `network.ports`, `program.patches`) carries four cells of its own; tests refuse any aspect that matches its parent on every setup or nests inside another aspect | 2026-10-05 | [The setup census](#the-setup-census) | ✅ |
| <a id="BP-D16"></a>BP-D16 | *Implementation decision.* **The census is a leaf package (`internal/setupcensus`) in render's census shape.** Copies `render.hostConfigKeys` (total over the schema by test, with phantom and reason tests) rather than extending platform-blind `render.FieldSet`. `BP-D1`–`BP-D15` belong to [`pack-binaries.md`](pack-binaries.md#why-its-this-way), so this doc's decisions start at `BP-D16` | 2026-10-05 | [The setup census](#the-setup-census) | ✅ |
| <a id="OQ-BP-1"></a>OQ-BP-1 | **Owner ruling (option A): build the census table in code** (the owner's answer: *"A"*). Every config key and pack contribution kind gets a disposition and reason for each of the four setups; a test fails on a missing entry; [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md) is checked against the table; and the macos-user notice block reads it. The branch annotation check stays | 2026-10-05 | [The setup census](#the-setup-census) | ✅ |
| <a id="OQ-BP-3"></a>OQ-BP-3 | **No: a `Warned` line is never suppressible.** Answered by standing ruling [`OQ-RO3`](report-tiers.md#why-its-this-way) (2026-09-11): *"No quiet flag for the launch, ever"* (`TestTheLaunchHasNoQuietFlag`). Density control is compression, never per-key suppression | 2026-09-11, recorded 2026-09-30 | [Deliberately silent drops](#deliberately-silent-drops) | ✅ |
| <a id="OQ-BP-5"></a>OQ-BP-5 | **An ACE grants `_yolojail` read access to 0600 endpoint files without widening the mode.** `macosuser.BuildRunPlan` stages `macosuser.EndpointGrantCommands` (`chmod +a` `user:` entries granting `read,readattr,readextattr,readsecurity` on the file and `search` on its 0700 directory), keeping the file 0600 and owned by the publisher | 2026-09-15 | `internal/macosuser/runplan.go`, `internal/macosuser/macosuser.go` | ✅ |
| <a id="OQ-BP-4"></a>OQ-BP-4 | **Goal: loopholes as fully as possible on every backend, bounded per loophole and by measured reachability.** The old *"no socket bind-mount"* reason was stale (loopback-TLS loopholes use the network and a 0600 endpoint file). On Apple Container, hardware measurement (`TestAppleContainerReachesHostLoopback`, 2026-09-15 through 2026-10-03) showed container-to-Mac TCP connections carry no bytes, confirming the skip for a narrower, testable reason. On `macos-user`, `startLoopholesDisclosed` starts every admitted host daemon with ACL-granted endpoints ([OQ-BP-5](#OQ-BP-5)), and jail daemons run in the sandbox ([`macos-user-nix-and-features.md`](macos-user-nix-and-features.md#the-jail-daemons-run-in-the-sandbox)) | 2026-09-14 | [Container-to-host reachability on Apple Container](#container-to-host-reachability-on-apple-container) | ✅ |
| <a id="OQ-BP-2"></a>OQ-BP-2 | **Deliver briefings and skills on `macos-user`.** `buildMacosHomeOverlay` (`internal/cli/run/macoshomeoverlay.go`) composes skills and briefings into `YOLO_DARWIN_HOME_OVERLAY`, `InstallHomeOverlay` (`internal/entrypoint/darwin.go`) installs them, and the Seatbelt profile write-protects the copied paths in the workspace sidecar ([`macos-user-home-tiers.md`](macos-user-home-tiers.md#the-staged-skills-and-briefings-are-write-protected-at-the-path-the-kernel-sees)) | 2026-09-03 (`ef0282ab`) | `internal/cli/run/macoshomeoverlay.go`, `internal/entrypoint/darwin.go` | ✅ |
