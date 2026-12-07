---
title: "Declaration parity — one declaration, many mechanisms, and the four inputs"
status: accepted
stage: CURRENT
verified: 2026-12-07
verified_commit: 56f8397db
covers:
  - internal/render/configkeys.go
  - internal/render/fieldset.go
  - internal/cli/describe.go
  - internal/cli/hostapplynotch.go
  - internal/cli/hostcapabilities.go
  - internal/cli/run/macosuserportrelay.go
  - internal/cli/run/macosctxtree.go
  - internal/cli/run/macosuserguestdaemons.go
  - internal/macosuser/sessionguard.go
  - internal/macosuser/orchestrator.go
  - internal/setupcensus/configkeys.go
  - internal/entrypoint/launchwrapper.go
  - internal/jailcontent/briefing.go
tags: [confinement, notches, backends, macos-user, guest, parity, silent-drop]
summary: "How yolo delivers one declaration across notches, mechanisms, platforms, and verbs: principles P1–P4, the four inputs and primitive vector, the host config-key and at-launch census, unified launch-flag injection, macos-user native mechanisms, ruled divergences (DP-D1–DP-D19), unverified Mac witnesses, and the OQ-DP1..OQ-DP10 / DP-I1..DP-I16 decision ledger."
---

# Declaration parity — one declaration, many mechanisms, and the four inputs

**Status:** Verified 2026-12-07 against `56f8397db`. MEASURED: Linux unit tests across
`internal/render`, `internal/setupcensus`, `internal/macosuser`, `internal/cli`,
`internal/cli/run`, `internal/entrypoint`, and `internal/jailcontent`; scheduled macOS CI
`macos-user.yml` runs (`TestMacosUserBriefingAndLaunchLinesDescribeThisBackend`,
`TestMacosUserRefusesADeclaredContextMount`, `TestMacosUserFooterSaysJail`). UNMEASURED on
macOS hardware: `TestMacosUserMemoryGuard` ([DP-I9](#DP-I9)), `TestMacosUserRelaysPortRemaps`
([DP-I14](#DP-I14)), Apple Container single-file bind behavior (`DP-L15`), and a real `~/.aws`
directory copy ([DP-I15](#DP-I15)) — see [Unverified on macOS](#unverified-on-macos).

yolo honors one declarative config and pack vocabulary across confinement notches, mechanisms,
platforms, and verbs. Where a site cannot honor a declaration natively, it discloses or refuses
by name — never accepting a declaration and doing nothing silently.

**Reads with:** [`backend-parity.md`](backend-parity.md) (the setup census, six dispositions,
and Apple Container / macOS hardware parity),
[`macos-user-nix-and-features.md`](macos-user-nix-and-features.md) (the `macos-user` feature
inventory and guest daemon rules),
[`macos-user-home-tiers.md`](macos-user-home-tiers.md) (Seatbelt home tiers and read-only
delivery), [`context-mounts.md`](context-mounts.md) (directory-shaped `mounts` delivery and
refusal on `macos-user`), [`host-agent-environment.md`](host-agent-environment.md) (host notch
rendering and `HP-DIR3`), and [`report-tiers.md`](report-tiers.md) (the *at launch only* and
notch-facts report vocabulary).

| Part | Lives in |
| :--- | :--- |
| Mechanism-first confinement profile resolution | `internal/jailcontent/briefing.go` (`ConfinementProfile`), `internal/cli/describe.go` |
| Host-notch config-key and contribution-kind census | `internal/render/configkeys.go`, `internal/render/fieldset.go` |
| Host notch reporting and in-jail apply refusal | `internal/cli/hostapplynotch.go`, `internal/cli/hostcapabilities.go` |
| Unbuilt `guest` notch refusal on the run path | `internal/cli/run/run.go`, `internal/cli/apply.go` |
| Unified launch-flag injection and disclosure | `internal/entrypoint/launchflags.go`, `internal/entrypoint/launchwrapper.go`, `internal/cli/run/launchflagdisclosure.go` |
| `macos-user` context copy, port relays, guest daemons, and notices | `internal/cli/run/macosctxtree.go`, `macosuserportrelay.go`, `macosuserguestdaemons.go` |
| `macos-user` cooperative CPUs, sampled memory guard, and `/dev` ioctls | `internal/macosuser/orchestrator.go`, `sessionguard.go`, `proctable_darwin.go` |
| `macos-user` `resources.pids_limit` census notice | `internal/setupcensus/configkeys.go` (`DP-I16`) |
| `macos-user` parity integration tests | `integration/macosuserdeclparity_test.go`, `macosuserportrelay_test.go`, `macosuserjaildaemon_test.go`, `macosuserresources_test.go` |

---

## The principle (P1–P4)

> *"the implementations may vary, but the declaration should be the same, and they should
> apply equally across all the containment methods, even if they use different mechanisms."*

- **P1 — One declaration; honored or refused by name, everywhere.** A declaration's *effect* is
  delivered by whatever primitives the site can compose. Where nothing can deliver it, the site
  refuses or discloses, naming the declaration. Accepting a declaration and doing nothing silently
  is never legal.
- **P2 — The implementation is free; the vocabulary is not.** `packages:` means the same thing on
  three backends and is delivered three ways — a baked OCI image, a boot-written symlink farm over
  the mounted nix store, or a native darwin `buildEnv`.
- **P3 — Silence is the defect the principle exists to name.** *"Absent and silent is the defect;
  absent and loud is an honest backend."* Enforcement belongs in code-level tables and drift tests
  (`internal/setupcensus`, `internal/render/configkeys.go`), not ad-hoc sweeps.
- **P4 — "Equally" is bounded by who may author the declaration.** `yolo host -- <cmd>` reads the
  user-scope config and nothing else (`config.UserScopeConfigOrEmpty`, `cli.composeHostLaunch`).
  Composing a host process's environment from an agent-editable workspace config would be
  arbitrary code execution on the host reached by cloning a repository; workspace scope there is
  **inexpressible**, not merely refused.

### What the principle does not say

- **Not that every site grows every feature.** [`backend-parity.md`](backend-parity.md#non-goals)
  rules that the goal is for a setting to stop lying, not for every backend to grow every feature.
- **Not that a divergence is a bug.** The rows in [Ruled divergences](#ruled-divergences) hold by
  design.
- **Not that silence is always wrong.** Where the declared outcome is already true (for example,
  `writable_home_dirs` on a backend whose home is already writable in one bind), silence is
  correct.
- **Not "add a warning everywhere."** Per [`OQ-BP-3`](backend-parity.md#OQ-BP-3) (*"a warning
  people learn to skip is worse than none"*) and [`OQ-DP5`](#OQ-DP5), yolo uses three stronger
  shapes: a coded decline with one banner line (`internal/hostcas`), a user-declarable expected
  absence (`platforms: ["linux"]`), or a data-backed census disposition (`render.FieldSet`,
  `setupcensus`).

### Defined terms

| Term | Status | Meaning |
| :--- | :--- | :--- |
| **notch** | existing | `jail` / `guest` / `host` — the confinement dial (`render.Kind`, `config.Confinement`). Not a runtime. |
| **mechanism** | existing, promoted ([`OQ-DP1`](#OQ-DP1)) | `podman` / `container` (Apple Container) / `macos-user`. The parameter name in `jailcontent.ConfinementProfile`. Not a container: `macos-user` runs no container runtime. |
| **primitive vector** | existing | The composed output set (`PrimNamespaces`, `PrimVM`, `PrimSeatbelt`, `PrimLandlock`, `PrimSeparateUser`, `PrimBakedImage`) ordered by `render.PrimitiveOrder`. What P1 quantifies over; never a name for the `(notch, mechanism)` input pair. |
| **which verb is running** | plain words ([`OQ-DP1`](#OQ-DP1)) | Deliberately unnamed fourth input: `yolo -- cmd`, `yolo apply`, `yolo host -- cmd`, `yolo host apply`, `yolo config diff`. |

---

## Four inputs and the primitive vector

The primitive vector is determined by four inputs — **notch**, **mechanism**, **platform**, and
**which verb is running** — with **mechanism first** ([OQ-DP2](#OQ-DP2)):

1. `notch == render.KindHost` → `render.HostProfile()`
2. `mechanism` in `paths.NativeRuntimes` (`macos-user`) → `render.GuestProfileMacOS()`
3. `notch == render.KindGuest` → `render.GuestProfileMacOS()` on darwin, `render.GuestProfileLinux()` on Linux
4. Otherwise → `render.JailProfile(mechanism == "container")`

Both `jailcontent.ConfinementProfile` (briefings) and `cli.describeMain` read this precedence so
launch headers, briefings, and `yolo describe` never disagree about what primitives are active.
`notch` and `mechanism` are kept as two separate words with no umbrella name ([OQ-DP1](#OQ-DP1)).

---

## Host notch census and reporting

Per [OQ-DP5](#OQ-DP5) and [DP-I1](#DP-I1)–[DP-I3](#DP-I3), `render.HostFields()` classifies both
pack contribution kinds and every live top-level config key (`config.TopLevelConfigKeys`, pinned
total by test in `internal/render/configkeys_test.go`):

- **Unit is the notch, not one verb** ([DP-I1](#DP-I1)). A key is `KeyHonored` if any host-notch
  verb honors it (`yolo host apply`, `yolo host --`, `yolo host env`, the host floor, or host-side
  commands like `yolo check`). Keys that declare nothing (null, `false`, empty) are not named
  ([DP-I2](#DP-I2)).
- **Three outcomes on `yolo host apply`'s notch line** ([DP-I10](#DP-I10)): honored on disk,
  *at launch only (`yolo host --`)* (`render.hostAtLaunch`: env, blocked-tool, adapter, service,
  loophole; `at_launch_kinds` in `--format json`), and *does not apply at the host*. Per-entry
  reporters stay alongside the key table for source-bearing `host_files`, `packages:` detail, and
  inline loopholes ([DP-I3](#DP-I3)).
- **Host capability gate** ([DP-I4](#DP-I4)–[DP-I6](#DP-I6)): `yolo host --` runs
  `config.UnmetCapabilities` over the user-scope selection after pack refresh and before any
  `host_apply_on_launch` render, so a refused host launch writes nothing.
- **Host `after: "host:<path>"` briefings** ([DP-I13](#DP-I13)): prepends the user's file only
  when it is not a composed destination or `HostBriefingOwner` file (checked by path and
  `os.SameFile`).
- **In-jail host apply refusal** ([DP-I7](#DP-I7)): `yolo host apply` (including `--assert` and
  `--revert`) and `yolo apply` at the host notch refuse inside any jail with exit 1 and nothing
  written (`cli.refuseHostApplyInJail`).

---

## Unified launch-flag injection

Pack-declared autonomy/launch flags reach an agent through three spellings — the host argv
rewrite, the in-jail shell alias, and the generated `~/.yolo/bin/launch/<bin>` wrapper (for
non-interactive in-jail calls like `bash -c claude`). Per [OQ-DP7](#OQ-DP7):

- **One injector and one record feed all three spellings**, rather than collapsing them to a
  single injection point. The host argv rewrite remains necessary because it reaches every backend
  and discloses while the user can still Ctrl-C; the shell alias cannot serve `macos-user` (whose
  account shell is zsh); and `~/.yolo/bin/launch/` covers non-interactive invocations once
  separated from the installer role.
- At the host notch, agents take their default posture (`render.HostProfile().AgentAutonomy ==
  false`) and the retired `launch` contribution kind was removed ([OQ-DP6](#OQ-DP6)).

---

## macos-user native mechanisms

Where `macos-user` has no container image or mount namespace, each declaration is delivered by a
native mechanism or refused/disclosed by name:

- **File-shaped context and `host_files` delivery ([OQ-DP4](#OQ-DP4), [DP-I15](#DP-I15)).**
  The host CLI copies file-shaped inputs (`host_files` files and directories, single-file pack
  `mount` grants per [`CX-D25`](context-mounts.md#CX-D25)) into the root-owned context tree under
  `/var/yolo-jail`; Seatbelt enforces read-only (`EPERM`) natively. Directory `host_files` copies
  use `os.Root` (`run.copyCtxTreeConfined`) capped at 32 MiB / 4096 entries per entry and
  64 MiB / 8192 entries per launch, failing closed on overflow. Directory-shaped `mounts` and pack
  `mount` grants are delivered by link plus Seatbelt where reachable and refused fatally otherwise
  ([DP-D15](#DP-D15), [`context-mounts.md`](context-mounts.md#delivery-on-macos-user)).
- **Resources ([DP-D1](#DP-D1), [DP-I8](#DP-I8), [DP-I9](#DP-I9), [DP-I16](#DP-I16)).**
  - `resources.io` sets the macOS process disk policy (`IO-D13`).
  - `resources.cpus` sets `GOMAXPROCS`, `CARGO_BUILD_JOBS`, `RAYON_NUM_THREADS`, and
    `OMP_NUM_THREADS` to `ceil(cpus)` capped at `runtime.NumCPU()` (never `MAKEFLAGS` or
    `CMAKE_BUILD_PARALLEL_LEVEL`, whose unset default is 1).
  - `resources.memory` wraps the command in `yolo internal session-guard --memory <bytes>` inside
    the sandbox, sampling `kern.proc.all` + `proc_pidinfo` every 2 s and SIGTERM/SIGKILLing the
    largest descendant over budget (disclosed as sampled, not kernel-enforced).
  - `resources.pids_limit` stays `Warned` in `internal/setupcensus/configkeys.go`
    ([DP-I16](#DP-I16), settling [OQ-DP10](#OQ-DP10)): the notice names `kern.maxprocperuid`
    (distinguishing `seatbelt-yolo-account`, where `_yolojail` has its own UID slots, from
    `seatbelt-self`, which shares the invoking user's UID cap) and names `podman-self` for a
    kernel-enforced per-jail PID cap.
- **Port remaps ([DP-I14](#DP-I14)).** `network.ports` and `network.forward_host_ports` entries
  whose host and jail port numbers differ open Go TCP relays outside the sandbox for the session's
  lifetime (`run.planMacosUserPortRelays`), gated on resolved network mode and disclosed in the
  launch notice and agent briefing. UDP remaps warn and name a container runtime.
- **Raw `/dev` device paths ([DP-I12](#DP-I12)).** `devices` raw paths under `/dev/` (refusing
  `r?disk` and `bpf`) re-allow `file-ioctl` in the Seatbelt profile and are disclosed at launch;
  `usb:` and `cgroup_rule` forms keep their warning.
- **`per_side_paths` and uv ([DP-D2](#DP-D2), [DP-I11](#DP-I11)).** Seatbelt cannot fork a path,
  so `macos-user` sets `UV_PROJECT_ENVIRONMENT=.venv-macos-user` (below user env layers) and warns
  only for declared `per_side_paths` and active workspace defaults.
- **Jail daemons and doorways ([OQ-DP8](#OQ-DP8), [OQ-DP9](#OQ-DP9), `HS-D15`, `JD-9`, `JD-10`).**
  Credential doorways declaring `jail_daemon.host_cmd` open as launch-owned listeners on the
  shared loopback (`HS-D15`/`HS-D16`). Any jail daemon that must run inside runs as its declared
  argv from the staged darwin guest prefix (`bin/darwin-<arch>`), confined inside the Seatbelt
  sandbox as the sandbox account ([`macos-user-nix-and-features.md`](macos-user-nix-and-features.md#the-jail-daemons-run-in-the-sandbox)).
- **Environment briefing block.** Native launches render the real workspace path, sandbox home,
  and macOS host line with an explicit note that `/workspace` does not exist on this backend,
  keeping `/workspace` canonical in static built-in skills.

---

## The guest notch is not a backend

The `guest` notch (`confinement: guest` / `--at guest`) is unbuilt Phase 7 work, distinct from
the shipped `macos-user` backend:

- `render.modeCensus` marks `guest` with `UndecidedModes(...)` pinned by a drift test, and
  `render.KindGuest` has no constructor.
- Per [OQ-DP3](#OQ-DP3), `run.Run` refuses `confinement: guest` and `--at guest` using
  `cli.applyMain`'s Phase 7 refusal sentence verbatim, and `cli.parseRunArgs` consumes `--at` so
  it is never swallowed into the agent command.
- The shipped `macos-user` backend runs at `confinement: jail` and receives
  `render.GuestProfileMacOS()` because mechanism outranks notch ([OQ-DP2](#OQ-DP2)).

---

## Ruled divergences

These divergences are settled and survive by design:

| ID | Declaration and site | Reason |
| :--- | :--- | :--- |
| <a id="DP-D1"></a>**DP-D1** | `resources` via rlimits — `macos-user` | `RLIMIT_AS` (address space, breaks Go/JITs) and `RLIMIT_NPROC` (per-UID, collides across sessions on `_yolojail` or with the user under `seatbelt-self`) are rejected by name (*"a cap a user believes in but that does not hold is worse than a documented absence"*). `io`, `cpus`, and `memory` ship via separate disclosed mechanisms (`IO-D13`, [DP-I8](#DP-I8), [DP-I9](#DP-I9)); `pids_limit` stays warned per [DP-I16](#DP-I16). |
| <a id="DP-D2"></a>**DP-D2** | `per_side_paths` — `macos-user` | Seatbelt filters permissions and cannot fork a path. `uv` is redirected via `UV_PROJECT_ENVIRONMENT` ([DP-I11](#DP-I11)); `node_modules` stays shared and warned when present. |
| <a id="DP-D3"></a>**DP-D3** | `cache_relocations` — `macos-user` | A user-created host symlink is NOT a workaround (Seatbelt judges the resolved target). yolo's own link-plus-Seatbelt delivery (`CR-D1` in [`cache-relocation.md`](../plans/cache-relocation.md#macos-user-a-link-plus-seatbelt-rules)) handles user-scope entries natively. |
| <a id="DP-D4"></a>**DP-D4** | `:ro` binds — Apple Container | Consent rule: a read-only grant is never downgraded to writable (`run.roBindsUnsupported` in `backendcaps.go`). |
| <a id="DP-D5"></a>**DP-D5** | `workspace_readonly` — Apple Container | Paths sit inside the writable `/workspace` bind, so warn-and-emit applies below `acROBindsFloor`; honored on `container` 1.1.0+. |
| <a id="DP-D6"></a>**DP-D6** | pack `loophole` — host notch | Counterparty and trust boundary: selecting a pack runs a daemon only at a launch command, not at `yolo host apply` ([DP-I10](#DP-I10)). |
| <a id="DP-D7"></a>**DP-D7** | pack `hook` — host notch | Refused deliberately: shipped hooks mutate real user state. |
| <a id="DP-D8"></a>**DP-D8** | workspace-scope config — `yolo host --` | Host RCE boundary ([P4](#the-principle-p1p4)): workspace scope is inexpressible at the host notch. |
| <a id="DP-D9"></a>**DP-D9** | `mcp_presets` — `macos-user` | Skipped and withheld (`Env.SkipMCPPresets`) rather than writing broken wrappers to an unprovisioned browser/fontconfig stack. |
| <a id="DP-D10"></a>**DP-D10** | GNU userland on darwin floor — `macos-user` | *"Your Mac, confined"* ([`OQ-P2`](macos-user-provisioning.md#why-it-is-this-way)); pinned by `darwinpkg.FloorExcludedPolicy`. |
| <a id="DP-D11"></a>**DP-D11** | unbuildable darwin `packages:` — `macos-user` | Fatal, naming unbuildable packages, system double, typo hypothesis, and `platforms: ["linux"]`. |
| <a id="DP-D12"></a>**DP-D12** | off-container file-shaped `reads-host`/`state` | Overturned for file-shaped cells by [OQ-DP4](#OQ-DP4) (copy plus Seatbelt); staleness survives only as a stated delta for live mounts. |
| <a id="DP-D13"></a>**DP-D13** | `--dry-run` — container backends | Inverted carve-out: supported on `macos-user`, refused by name on container runtimes. |
| <a id="DP-D14"></a>**DP-D14** | nested `macos-user` jail | Seatbelt's `sandbox_apply` equality constraint prevents nesting; macOS verification requires real Mac hardware/CI. |
| <a id="DP-D15"></a>**DP-D15** | directory `mounts` / pack `mount` grants, and per-workspace `HOME` — `macos-user` | Directory mounts are delivered by link plus Seatbelt where reachable and refused fatally otherwise ([`OQ-CX5`](context-mounts.md#oq-cx5), [`CX-D25`](context-mounts.md#CX-D25)); single-file grants and directory `host_files` are copied ([DP-I15](#DP-I15)). A per-workspace account `HOME` is refused on parity ([`OQ-HT4`](macos-user-home-tiers.md#oq-ht4)). |
| <a id="DP-D16"></a>**DP-D16** | unset `resources.memory`/`.cpus` — Apple Container | Inverse carve-out: Apple Container applies host-derived defaults (half host CPUs, min 2; host-derived RAM), aligned by disclosing them in the briefing and `config_ref.txt` (`50faa6330`). |
| <a id="DP-D17"></a>**DP-D17** | `gpu`, `kvm` — macOS hosts | Warn and continue: the declaration promises graceful degradation across GPU and non-GPU machines. |
| <a id="DP-D18"></a>**DP-D18** | `network.mode: "host"` with `network.ports` — podman | Flagged as a candidate for a validate-time conflict error rather than silent voiding. |
| <a id="DP-D19"></a>**DP-D19** | `resources.pids_limit` — Apple Container | Dropped in the briefing per [`backend-parity.md`](backend-parity.md#deliberately-silent-drops); documented in `config_ref.txt`. |

---

## Unverified on macOS

These witnesses are built and unit-tested on Linux, and remain unrun on macOS hardware / CI:

- `TestMacosUserMemoryGuard` (`integration/macosuserresources_test.go`) — live Seatbelt `kern.proc.all` + `proc_pidinfo` sampling, SIGTERM/SIGKILL eviction, and `kern.maxproc` / `kern.maxprocperuid` / `ulimit -u` logging ([DP-I9](#DP-I9), [DP-I16](#DP-I16)).
- `TestMacosUserRelaysPortRemaps` (`integration/macosuserportrelay_test.go`) — live TCP port relay forwarding and retry across concurrent sessions ([DP-I14](#DP-I14)).
- `TestMacosUserFooterSaysJail` (`integration/macosuserdeclparity_test.go`) — end-to-end confirmation of `DP-I7` (`cli.refuseHostApplyInJail`) inside a `macos-user` sandbox.
- Apple Container single-file bind behavior (`DP-L15`, whether `container` drops or errors on `<workspace>/yolo-jail.jsonc` `:ro` single-file bind).
- Real `~/.aws` directory copy under `DP-I15` with `aws-auth -p bedrock`.

---

## Decision Ledger

| ID | Ruling / Decision | Date | Scope |
| :--- | :--- | :--- | :--- |
| <a id="OQ-DP1"></a>[`OQ-DP1`](#OQ-DP1) | **Name nothing new.** `notch` and `mechanism` are the two words; no umbrella for the pair, and the fourth input stays "which verb is running". *"We don't have a name for architecture and operating system combined."* `primitive vector` already existed in `render/confinement.go`, `cli/describe.go`, and `jailcontent/briefing.go` and names the composition's output, never the input pair. | 2026-09-12 | [Defined terms](#defined-terms) |
| <a id="OQ-DP2"></a>[`OQ-DP2`](#OQ-DP2) | **Mechanism first**, as `jailcontent.ConfinementProfile` already rules — and thread the mechanism into the briefing so both printing surfaces read one function. `run.prepare` computes it to set `NoContainer`. | 2026-09-12 | [Four inputs and the primitive vector](#four-inputs-and-the-primitive-vector) |
| <a id="OQ-DP3"></a>[`OQ-DP3`](#OQ-DP3) | **Refuse**, reusing `cli.applyMain`'s existing Phase 7 sentence verbatim, and consume `--at` in `cli.parseRunArgs`. The alternative (honor the notch) is Phase 7. | 2026-09-12 | [The guest notch is not a backend](#the-guest-notch-is-not-a-backend) |
| <a id="OQ-DP4"></a>[`OQ-DP4`](#OQ-DP4) | **Build the delivery** — *"yes, build, however we can make it work … let's make it work."* Mechanism is the implementer's; [`macos-user-home-tiers.md`'s Seatbelt section](macos-user-home-tiers.md#seatbelt-does-the-read-only-half-of-a-bind-and-the-launcher-does-the-other) wins over `render.refusalReasons`' *"a copy goes silently stale"*, which survives only for a live `mount` as a stated delta. The copy must run in the host CLI, never in the pure plan builder. | 2026-09-12 | [macos-user native mechanisms](#macos-user-native-mechanisms), [DP-D12](#DP-D12) |
| <a id="OQ-DP5"></a>[`OQ-DP5`](#OQ-DP5) | **No warning — adopt the three shapes that already ship, and extend the census vocabulary to config keys.** (a) a coded decline with one banner line (`hostcas`), (b) a user-declarable expected absence (`platforms: ["linux"]`), (c) a third disposition held as data (`render.hostUnimplemented`). Extends past `packdecl.Kind` to every top-level config key with a drift test. Built 2026-10-01 ([DP-I1](#DP-I1)–[DP-I3](#DP-I3)). | 2026-09-13 | [Host notch census and reporting](#host-notch-census-and-reporting) |
| <a id="OQ-DP6"></a>[`OQ-DP6`](#OQ-DP6) | **Dissolved.** Two rulings on 2026-09-12 removed it from both ends: *"all agents take their default at the host notch by default"* (`render.HostProfile().AgentAutonomy == false`), and *"let's get rid of the launch kind then, it's messy and no longer needed."* Copilot's `--yolo` moved under `autonomy`, and `--no-auto-update` was dropped (*"let agents be agents"*). | 2026-09-12 | [Unified launch-flag injection](#unified-launch-flag-injection) |
| <a id="OQ-DP7"></a>[`OQ-DP7`](#OQ-DP7) | **Unify all paths** — *"yes, unify all paths."* Close the third spelling (`~/.yolo/bin/launch`) and pay for the installer/wrapper split it requires. Unify the injector and the record, not the three spellings: host argv rewrite stays for pre-launch disclosure, shell alias stays for interactive bash, and `~/.yolo/bin/launch` covers non-interactive invocations once split from the installer role. | 2026-09-13 | [Unified launch-flag injection](#unified-launch-flag-injection) |
| <a id="OQ-DP8"></a>[`OQ-DP8`](#OQ-DP8) | **Run it in the right place.** In-jail binaries are built for darwin into the bundle as `bin/darwin-<arch>` and staged into the guest beside the staged `yolo`; the host ship set stays `{yolo}`, and a declared `cmd` runs as declared with no `argv[0]` rewrite or generated shim. *"If you would have run it on the host before, it runs on the host. If you would have run it in the jail container, you run it on the guest."* Built `7b1c1d48`, `068f8fe2`. | 2026-09-28 | [macos-user native mechanisms](#macos-user-native-mechanisms) |
| <a id="OQ-DP9"></a>[`OQ-DP9`](#OQ-DP9) | **Confined.** A jail daemon runs in the guest, and the guest is the Seatbelt sandbox as the sandbox account. Callers authenticate via per-launch caller tokens readable only by the sandbox account. Built `068f8fe2`. | 2026-09-28 | [macos-user native mechanisms](#macos-user-native-mechanisms) |
| HS-D15 note | [`HS-D15`](host-notch-services.md#HS-D15)'s doorway rule puts the two shipped credential doorways on `macos-user` outside the guest as launch-owned listeners (`jail_daemon.host_cmd`, `HS-D16`, built `fea3b6c7`). [OQ-DP8](#OQ-DP8) and [OQ-DP9](#OQ-DP9) stand for any pack process that must run inside. | 2026-09-29 | [macos-user native mechanisms](#macos-user-native-mechanisms) |
| JD-9 / JD-10 note | *Implementation decisions under the maintainer's 2026-10-04 delegation; reversible.* Applies [OQ-DP8](#OQ-DP8) to pack service jail daemons (run in the guest unless an admitted host half serves its adaptation or it publishes a container `/run/yolo-services` endpoint file; [`JD-9`](macos-user-provisioning.md#JD-9)) and resolves `{jail_loophole_dir}` to the guest's module directory copy ([`JD-10`](macos-user-provisioning.md#JD-10)). Built 2026-10-04 (`loopholes.JailDaemonsRunIn`, `run.placeModuleDirsInGuest`). | 2026-10-04 | [macos-user native mechanisms](#macos-user-native-mechanisms) |
| <a id="DP-I1"></a>DP-I1 | *Implementation decision.* **The config-key table's unit is the notch, not one command.** A key is honored at the host when any host-notch verb honors it (`yolo host apply`, `yolo host --`, `yolo host env`, host floor, or host-side commands). Commands that only inspect a jail setting (`yolo stores` reading `cache_relocations`) do not mark it honored. Built 2026-10-01. | 2026-10-01 | [Host notch census and reporting](#host-notch-census-and-reporting) |
| <a id="DP-I2"></a>DP-I2 | *Implementation decision.* **Table coverage and declaration emptiness.** Classifies live `config.TopLevelConfigKeys`; `render.JailFields()` returns `KeyUnclassified`; `guest`, `preview`, and unset targets inherit host answers through `Target.Fields()`. Null, `false`, and empty values are not named. Built 2026-10-01. | 2026-10-01 | [Host notch census and reporting](#host-notch-census-and-reporting) |
| <a id="DP-I3"></a>DP-I3 | *Implementation decision.* **Replaces hand-written naming, keeps per-entry reporters.** Deletes `mise_tools` from `cli.hostUserFiles.inertNames`; keeps per-entry reporters for source-bearing `host_files`, `cli.reportHostPackages`, and `mcp_presets`. Built 2026-10-01. | 2026-10-01 | [Host notch census and reporting](#host-notch-census-and-reporting) |
| <a id="DP-I4"></a>DP-I4 | *Implementation decision (2026-10-04 delegation; reversible).* **Host capability gate ordering:** runs after pack refresh and before `host_apply_on_launch` so a refused launch writes nothing. Built 2026-10-04. | 2026-10-04 | [Host notch census and reporting](#host-notch-census-and-reporting) |
| <a id="DP-I5"></a>DP-I5 | *Implementation decision (2026-10-04 delegation; reversible).* **Host capability census matches the jail's:** `config.UnmetCapabilities` over `cli.loadedHostPacks` and `hostProfileFold`. Built 2026-10-04. | 2026-10-04 | [Host notch census and reporting](#host-notch-census-and-reporting) |
| <a id="DP-I6"></a>DP-I6 | *Implementation decision (2026-10-04 delegation; reversible).* **Host capability gate reads user scope alone** (`config.UserScopeConfig`, `config.UserScopeSources()`). Built 2026-10-04. | 2026-10-04 | [Host notch census and reporting](#host-notch-census-and-reporting) |
| <a id="DP-I7"></a>DP-I7 | *Implementation decision (2026-10-04 delegation; reversible).* **Host apply refuses inside a jail** (`cli.refuseHostApplyInJail`, exit 1, nothing written, no hatch; covers `yolo host apply`, `--assert`, `--revert`, and `yolo apply` at the host notch). Built 2026-10-04 (`TestAHostApplyRefusesInsideAJail`). | 2026-10-04 | [Host notch census and reporting](#host-notch-census-and-reporting) |
| <a id="DP-I8"></a>DP-I8 | *Implementation decision (2026-10-04 delegation; reversible).* **`resources.cpus` on `macos-user` is cooperative:** sets `GOMAXPROCS`, `CARGO_BUILD_JOBS`, `RAYON_NUM_THREADS`, `OMP_NUM_THREADS` to `ceil(cpus)` (min 1, capped at `runtime.NumCPU()`) below user env layers; never sets `MAKEFLAGS` or `CMAKE_BUILD_PARALLEL_LEVEL`. Built 2026-10-04 (`internal/macosuser/orchestrator.go`). | 2026-10-04 | [macos-user native mechanisms](#macos-user-native-mechanisms), [DP-D1](#DP-D1) |
| <a id="DP-I9"></a>DP-I9 | *Implementation decision (2026-10-04 delegation; reversible).* **`resources.memory` on `macos-user` is a sampled in-sandbox guard:** `yolo internal session-guard --memory <bytes>` (`internal/macosuser/sessionguard.go`, `proctable_darwin.go`) polls `kern.proc.all` + `proc_pidinfo` every 2 s in the session's process group (preserving `^Z`/`fg`), SIGTERMs then SIGKILLs (5 s grace) the largest descendant over budget, and discloses its sampling holes at launch. Built 2026-10-04; unrun on a Mac (`TestMacosUserMemoryGuard`). | 2026-10-04 | [macos-user native mechanisms](#macos-user-native-mechanisms), [DP-D1](#DP-D1) |
| <a id="DP-I10"></a>DP-I10 | *Implementation decision (2026-10-04 delegation; reversible).* **`yolo host apply`'s notch line adds *at launch only* (`yolo host --`)**, decided per contribution (`render.hostAtLaunch`: env, blocked-tool, adapter, service, loophole; `at_launch_kinds` in JSON) using the launch's own admission checks, plus per-entry naming of enabled user-scope inline loopholes. Built 2026-10-04. | 2026-10-04 | [Host notch census and reporting](#host-notch-census-and-reporting) |
| <a id="DP-I11"></a>DP-I11 | *Implementation decision (2026-10-04 delegation; reversible).* **On `macos-user`, `uv` keeps its own venv (`UV_PROJECT_ENVIRONMENT=.venv-macos-user`)** layered below user env, and the `per_side_paths` warning names only user entries plus defaults active in the workspace. Built 2026-10-04. | 2026-10-04 | [macos-user native mechanisms](#macos-user-native-mechanisms), [DP-D2](#DP-D2) |
| <a id="DP-I12"></a>DP-I12 | *Implementation decision (2026-10-04 delegation; reversible).* **`devices` raw paths on `macos-user` re-allow `file-ioctl` only** via `macosuser.DeviceIoctlPaths` (under `/dev/`, refusing `r?disk` and `bpf`), disclosed unsuppressibly at launch. Built 2026-10-04. | 2026-10-04 | [macos-user native mechanisms](#macos-user-native-mechanisms) |
| <a id="DP-I13"></a>DP-I13 | *Implementation decision (2026-10-04 delegation; reversible).* **Host `after: "host:<path>"` prepends user files with S3's skip rule** (skipping composed destinations, `HostBriefingOwner` files by path and `os.SameFile`, and unreadable/non-regular files) with three-tier reporting. Built 2026-10-04. | 2026-10-04 | [Host notch census and reporting](#host-notch-census-and-reporting) |
| <a id="DP-I14"></a>DP-I14 | *Implementation decision (2026-10-04 delegation; reversible).* **`macos-user` relays TCP port remaps** (`network.ports` and `network.forward_host_ports` where host and jail ports differ) via Go listeners outside the sandbox (`run.planMacosUserPortRelays`, `macosuser.JailDaemons.OnLaunch`), retrying occupied ports every second for concurrent sessions, warning on `/udp` remaps, gated on resolved network mode, and disclosed in launch notices and briefings. Built 2026-10-05; unrun on a Mac (`TestMacosUserRelaysPortRemaps`). | 2026-10-05 | [macos-user native mechanisms](#macos-user-native-mechanisms) |
| <a id="DP-I15"></a>DP-I15 | *Implementation decision (2026-10-04 delegation; reversible).* **Directory `host_files` sources cross on `macos-user` by confined, capped copy** (`run.copyCtxTreeConfined` via `os.Root`, merged by `entrypoint.copyTreeBeneath`; 32 MiB / 4096 entries per entry, 64 MiB / 8192 per launch, failing closed on overflow). Built 2026-10-05; real `~/.aws` check unrun on a Mac. | 2026-10-05 | [macos-user native mechanisms](#macos-user-native-mechanisms), [DP-D15](#DP-D15) |
| <a id="DP-I16"></a><a id="OQ-DP10"></a>DP-I16 ([OQ-DP10](#OQ-DP10)) | *Designer decision (2026-12-07, reversible by the owner).* **Option (a) — leave `resources.pids_limit` warned on `macos-user`, and update its `setupcensus` notice (`internal/setupcensus/configkeys.go`, printed by `macosuser.printResourceDispositions`) to name `kern.maxprocperuid` and `podman-self`.** Distinguishes `seatbelt-yolo-account` (`_yolojail`'s per-UID slots) from `seatbelt-self` (the invoking user's per-UID cap), and names `podman-self` for a kernel-enforced per-jail PID cap. Rejected **(b)** sampled count on `session-guard` (cannot stop a fork bomb between 2 s samples, violating [DP-D1](#DP-D1)) and **(c)** root-owned `launchd` watchdog (unneeded standing privileged daemon, incompatible with unprivileged `seatbelt-self`). Built 2026-12-07 (`ea7330c69`, `50faa6330`). | 2026-12-07 | [macos-user native mechanisms](#macos-user-native-mechanisms), [DP-D1](#DP-D1) |
