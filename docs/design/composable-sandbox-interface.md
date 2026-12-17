---
title: "Composable sandbox boundaries — delegating the wall without unifying the config"
date: 2026-12-07
status: accepted
stage: DECIDED
next: "Owner's Mac agent runs Step P0 (§3.2's six witnesses against real `sv2`), which gates planning and building S1.3–S1.5; S1.1 and S1.2 (Tasks s1–s4, folded into §3.4 when the plan was retired) are built"
tags: [architecture, sandvault, confinement, composability, brokers, setups, interface]
summary: "Rather than standardizing a cross-project sandbox configuration format, yolo-jail and neighboring tools like SandVault sv2 compose through two thin runtime seams: a pluggable confinement-provider interface plugged into yolo as a named `setup` (so yolo delegates the wall to sv2 via CLI flags while owning the per-setup `$HOME`, packs, config composition, brokers, and approvals) and a Phase 2 standalone broker-endpoint contract (so sv2 users can adopt yolo's credential brokers and approval queue without yolo's environment layer). Standardizing policy DSLs or agent manifest formats is explicitly deferred. Designer decisions SI-D1–SI-D4 (2026-12-03, reversible by the owner) settle OQ-SI1–OQ-SI4; a second tree audit adds SI-D5 (the external provider substitutes the wall inside the existing macos-user pipeline rather than adding a new backend string) and SI-D6 (the provider wraps every confined exec, not one agent argv), and re-sequences the Seam 1 plan so S1.1–S1.2 proceed before the Mac-only P0."
---

# Composable sandbox boundaries — delegating the wall without unifying the config

**Status:** 2026-12-07 (audited at `b1718bd46`, re-audited at `284d24ecf`, S1.1–S1.2 landed at `4ecfa3793`). Design settled against the live tree
following correspondence with SandVault's maintainer (Patrick Wyatt) and inspection of SandVault
`sv2` (`sv2/crates/common/src/policy.rs`, `sv2/agents/claude/agent.toml`, `sv2/browsers/`). Seam 1's
Linux-testable steps S1.1 and S1.2 are built (`6f472daec`, `4ecfa3793`, `e846613a4`, `85e0143b8`;
see [§3.4](#34-seam-1-implementation-plan-and-verification)); Step P0 and
S1.3–S1.5 wait on a Mac with `sv2` installed. [OQ-SI1](#OQ-SI1)–[OQ-SI4](#OQ-SI4) are settled
2026-12-03 as designer decisions [SI-D1](#SI-D1)–[SI-D4](#SI-D4) (reversible by the owner). The
re-audit ([§3.5](#35-second-audit-the-pipeline-branches-on-backend-identity-and-the-wall-wraps-many-execs))
found that the run pipeline cannot take a new backend string cheaply and that a guest launch
issues many confined execs, not one; designer decisions [SI-D5](#SI-D5) and [SI-D6](#SI-D6)
settle both and the [§3.4](#34-seam-1-implementation-plan-and-verification) plan follows them.
Completing the seam's implementation plan (now [§3.4](#34-seam-1-implementation-plan-and-verification)) against
the tree added designer decision [SI-D7](#SI-D7) (the external setup's fields, `run_as`, and
network).

> **In short.** Don't try to standardize a universal sandbox config file across tools; standardize
> two thin runtime boundaries instead — a *confinement-provider* interface so yolo can hand the
> wall to SandVault `sv2`, and a *broker-endpoint* contract so SandVault users can use yolo's
> credential brokers and approval queue without adopting yolo's environment manager.

**Why it matters.** yolo-jail currently bundles five distinct Unix responsibilities — environment
composition, confinement, credential brokers, an approval queue, and custom tool delivery — under
one CLI, while duplicating macOS Seatbelt + separate-user confinement machinery that SandVault
already specializes in.

**The shape.** Two narrow runtime seams: **Seam 1 (Confinement Provider)** lets a `yolo` named
setup exec an external sandbox runner (`sv2`) with a staged home, mount list, env file, and argv;
**Seam 2 (Broker Endpoints)** exposes yolo's loopback-TLS brokers and approval queue as a
standalone host-side bundle consumable by any sandbox that can mount a read-only `.endpoint`
directory and reach host loopback.

**Cost.** Adds a third-party process boundary on launches that opt into an external confinement
provider, and requires explicit capability negotiation so yolo never silently weakens a grant or
enables autonomous agent flags under an unverified wall.

**Start at [§3](#3-seam-1-pluggable-confinement-provider)** — the prototype seam that unlocks
mixing yolo's environment with SandVault's wall.

**Needs your ruling:** None. All former open questions are settled in the
[Decision ledger](#8-decision-ledger) as designer decisions [SI-D1](#SI-D1)–[SI-D6](#SI-D6)
and [SI-D7](#SI-D7) (2026-12-03 and 2026-12-07, reversible by the owner). **Needs your Mac:** Step P0's six witnesses
([§3.2](#32-friction-points-to-verify-in-the-sv2-prototype)) run only on a Mac with `sv2`
installed.

**Reads with:** [`yolo-as-a-toolbox.md`](yolo-as-a-toolbox.md) (the companion design for
decomposing yolo's own subsystems into standalone Unix utilities that yolo still orchestrates),
[`what-yolo-is.md`](../reference/what-yolo-is.md) (charter, named setups, and the
separability of `internal/agentcfg`),
[`sandvault-safehouse-compat.md`](../reference/sandvault-safehouse-compat.md) (one-time config import/try —
orthogonal to delegating the wall at runtime), and
[`loophole-transport.md`](../reference/loophole-transport.md) (the loopback-TLS + `.endpoint`
contract Seam 2 reuses).

---

## 1. Verdict and principles

- **Compose at runtime boundaries, not at config schemas.** Two tools with different charters
  (declarative environment manager vs. minimal macOS sandbox) will never agree on a single config
  format. They *can* agree on a small invocation contract: "run this command inside your wall with
  these mounts, this environment, and this working directory."
- **Start with Seam 1 (delegating confinement to `sv2`), not a five-way repo split.** Breaking
  yolo-jail into five standalone binaries up front is high-churn and premature. Proving one real
  external boundary — `yolo` preparing the environment and calling `sv2` for the macOS wall —
  forces every hidden coupling to the surface cheaply.
- **Let Seam 2 (standalone brokers) follow naturally from what already exists.** Because yolo's
  loopholes already speak loopback-TLS authenticated by cert-pinned `.endpoint` files (with zero
  container-specific socket assumptions), exposing them to a non-yolo sandbox is mostly packaging
  and CLI ergonomics, not a protocol redesign.

### Principles

<a id="p1-thin-contract"></a>**P1. Thin runtime contract over shared config.** Cross-tool
interfaces pass *resolved runtime inputs* (paths, read-only mounts, environment entries, argv,
declared capabilities), never raw user config files or policy DSLs.

<a id="p2-fail-closed-capabilities"></a>**P2. Fail closed on undeclared capabilities.** Before
launching through an external confinement provider, yolo checks what the provider guarantees
(filesystem isolation, credential omission, loopback reachability, read-only mount support). If
the user's environment requests a grant or autonomy posture the provider cannot express, yolo
refuses by name rather than silently dropping the wall or loosening agent prompts.

<a id="p3-no-privilege-blur"></a>**P3. One owner per boundary.** The orchestrator (`yolo`) owns
pack staging, config composition, host-side brokers, and the approval queue. The confinement
provider (`sv2`) owns the OS wall (Seatbelt profile, separate account, process isolation). Neither
re-implements or silently overrides the other's domain.

<a id="p4-zero-vendor-lock"></a>**P4. Provider-neutral interface, `sv2` as first concrete driver.**
The interface is shaped by real `sv2` mechanics so it isn't speculative, but contains no
SandVault-only concepts; Agent Safehouse or a future Linux Landlock runner should fit the same
contract.

<a id="p5-unilateral-prototype-first"></a>**P5. Prototype before asking upstream for changes.**
Exercise `sv2` as it exists today to measure the exact friction points before requesting flags or
interface additions from SandVault's maintainer.

---

## 2. Five responsibilities today, and where yolo and SandVault meet

[`what-yolo-is.md`](../reference/what-yolo-is.md) established that yolo is an environment manager
whose strongest setting is a jail. Viewed through a Unix single-responsibility lens, yolo-jail
currently houses five separable subsystems, while SandVault `sv2` focuses tightly on one of them
plus lightweight externalized agent/browser definitions:

| Responsibility | In yolo-jail today | In SandVault `sv2` today | Natural composition seam |
| :--- | :--- | :--- | :--- |
| **1. Environment & config composition** | `internal/agentcfg` (already a leaf), packs, skills, briefings, MCP/LSP rendering, capture overlays | Deliberately out of scope ("users utilize their own configuration & setup scripts") | Remains yolo's core; usable host-side or in-sandbox |
| **2. Confinement wall** | `podman-self`, `apple-container-self`, `seatbelt-self`, `seatbelt-yolo-account` | Core product: macOS limited user + composable Seatbelt `policies/` & `components/` (`sv2/crates/common/src/policy.rs`) | **Seam 1:** Pluggable confinement provider |
| **3. Host-side credential brokers (loopholes)** | `git-broker`, `github-broker`, `claude-oauth-broker`, `aws-auth`, `mcp-auth-broker` (plus `openai-auth-broker`, `call-broker`) over loopback-TLS + `.endpoint` files | Not built | **Seam 2:** Standalone broker bundle + `.endpoint` dir |
| **4. Approval queue** | `yolo approve` / `herdr` approval front end for one-off broker and host-run requests | Not built | Travels with Seam 2 (brokers emit requests into the queue) |
| **5. Program & toolchain delivery** | Nix image, mise, lazy launchers, custom patched forks/extensions (e.g. `pi-fork`) | Lightweight `sv2/agents/*/agent.toml` (`install.host` brew cask + `install.guest` script) & `sv2/browsers/` | Later/optional: extract patched-tool builder or align agent metadata |

Two observations fall directly out of this table:

1. **The two projects are complements, not duplicates.** SandVault's maintainer explicitly wants
   to stay a focused sandbox that automation wraps; yolo wants to describe environments and
   delegate the wall wherever a better wall exists.
2. **Mac confinement is the highest-leverage swap.** Maintaining `seatbelt-self` and
   `seatbelt-yolo-account` inside yolo duplicates Seatbelt policy engineering (`LAST_DENY_OPERATIONS`
   quirks, macOS version drift, separate-account bootstrap) that `sv2` is dedicated to solving.

---

## 3. Seam 1: Pluggable confinement provider

A **confinement provider** *(coined here)* is an external executable (or thin adapter over one,
such as `sv2`) that a yolo named `setup` invokes to run a prepared command inside an OS sandbox
([SI-D1](#SI-D1)). It plugs into `internal/setup` as a `KindGuest` setup (a rule-based OS wall
over the real machine, alongside Seatbelt and Landlock) so `yolo check`, `yolo describe`,
`yolo setup list`, `setup.LaunchDisclosure`, and `render.Profile.AgentAutonomy` gating stay
truthful and integrated. It is *not* a pack, and it is *not* a config translator (unlike
[`sandvault-safehouse-compat.md`](../reference/sandvault-safehouse-compat.md), which reads an existing SandVault
setup once and translates it into a yolo container config).

### 3.1 Lifecycle of a delegated launch

1. **Orchestrator prepares (host-side, unchanged).** `yolo` resolves config and packs, stages the
   pack tree, composes agent configs/skills/briefings into `<workspace>/.yolo/setups/<name>/home/`
   (`paths.SetupHomeState`, composed with `<workspace>/.yolo/unified-home/` via `unifyHome` for
   cross-setup session portability; [SI-D3](#SI-D3)), starts any selected host-side brokers
   (writing mode-`0600` `.endpoint` files to a run-scoped read-only dir, with per-user `chmod +a`
   ACLs on macOS separate-user setups reusing `internal/macosuser.EndpointGrantCommands`), and
   builds the final agent argv + environment map.
2. **Capability check.** `yolo` reads the provider's declared capability descriptor (static adapter
   metadata for v1, or a `--yolo-capabilities` JSON probe if upstream adopts it) and verifies:
   - Whether the wall enforces filesystem confinement and credential omission (gates
     `render.Profile.AgentAutonomy`, per [`what-yolo-is.md`](../reference/what-yolo-is.md#autonomy-is-a-confinement-policy)).
   - Whether arbitrary read-only mounts/paths, custom `HOME`, custom env vars, and host-loopback
     TCP reachability are supported (gates loopholes and `mounts`).
   - Any unsupported grant or pack kind fails closed with a named refusal ([P2](#p2-fail-closed-capabilities)).
3. **Provider execs the confined command.** In the v1 prototype, `yolo` passes the resolved
   boundary inputs via CLI flags (plus an ephemeral env file where needed; never placing secrets or
   bearer tokens on argv, since broker tokens live in `.endpoint` files on disk), evolving to a
   JSON launch-spec file only if argv/quoting limits prove awkward ([SI-D2](#SI-D2)):
   - `workspace`: the read-write workspace root.
   - `home`: `<workspace>/.yolo/setups/<name>/home/`, owned and rendered by `yolo` so per-workspace
     isolation and cross-setup session portability (via `<workspace>/.yolo/unified-home/`) remain
     intact ([SI-D3](#SI-D3)).
   - `ro_paths`: read-only directories the sandbox must allow reading (staged packs, `.endpoint`
     files, yolo client binaries like `yolo-ps` / `yolo-log` / `yolo`).
   - `rw_paths`: any explicitly granted writable directories (caches, shared state).
   - `env`: explicit key=value pairs (broker endpoint pointers, `TERM`, `NO_COLOR`, non-secret
     static env) — never inheriting the host's ambient environment or credentials.
   - `loopback_ports` (optional): specific `127.0.0.1:<port>` listeners the sandbox may connect to
     for host-side brokers.
   - `argv`: the exact command to exec, with no double-injection of agent flags (see below).
     This is *one* confined exec. A guest launch issues several (bootstrap, provisioning, the
     in-jail daemon supervisor, service and cache probes, the agent itself, and capture or fork
     builds), each wrapped the same way ([SI-D6](#SI-D6)), so the provider receives these inputs
     once per exec, not once per launch.
4. **Signals, exit code, and teardown.** The provider forwards TTY/signals cleanly and returns the
   child's exit code. On exit, `yolo` tears down its host-side brokers and records receipts as on
   any other setup.

### 3.2 Friction points to verify in the `sv2` prototype

Inspecting `sv2/agents/claude/agent.toml` and `sv2/crates/common/src/policy.rs` already reveals
four concrete seams the prototype must check against `sv2`; the second audit
([§3.5](#35-second-audit-the-pipeline-branches-on-backend-identity-and-the-wall-wraps-many-execs))
adds the last two rows:

| Friction point | What `sv2` does today | What the prototype must resolve |
| :--- | :--- | :--- |
| **No double flag injection** | `sv2/agents/claude/agent.toml` injects `bypass_flag` (`--dangerously-skip-permissions`) and `--append-system-prompt` when launching `claude` via its agent wrapper. | When `yolo` drives `sv2`, `yolo` already composes briefings and autonomy flags. `yolo` needs `sv2`'s raw command execution mode (no agent-wrapper flag injection). |
| **Loopback broker reachability** | `sv2` policies support `(remote tcp "127.0.0.1:<port>")` and `local_port_rule` in `policy.rs`. | Confirm whether `sv2` allows dynamic per-launch loopback port grants (or an ephemeral policy component) for yolo's randomized broker ports without mutating the user's persistent `sv2` policy. |
| **Read-only mounts & `$HOME`** | `sv2` substitutes `$HOME` and `$WORKSPACE` in policies (`PATH_VARIABLES` in `policy.rs`) and runs under a dedicated sandbox user account. | Confirm how `yolo`'s staged home, read-only pack tree, and `.endpoint` directory cross the user-account permission boundary cleanly without leaking host `$HOME`. |
| **Ephemeral vs. persistent policy** | `sv2` loads named policies from `~/.config/sandvault2/policies/` (capped at `MAX_POLICY_BYTES = 64 KiB`). | Decide whether `yolo` passes extra paths/ports via CLI flags on `sv2` (preferred) or generates a temporary `sv2` component. |
| **Many execs, one sandbox** ([SI-D6](#SI-D6)) | Not covered by the files inspected so far (`agent.toml` describes launching one agent). | Confirm two concurrent `sv2` invocations for one workspace share one sandbox account and see each other's processes and files (the daemon supervisor and the agent must), and record the per-invocation startup cost. |
| **Which account** ([SI-D5](#SI-D5)) | `sv2` runs under its own dedicated sandbox account. | Record that account's name and home, and whether it is stable per host user, so yolo's `chmod +a` grants (`macosuser.EndpointGrantCommands`) can name it. |

**P0 is Mac-only, so it is run by the owner's Mac agent and its results land in this table.**
Each row is one witness. For each, record the `sv2` version, the exact command run, and its
observed output, in a new "Measured" column; a row whose answer is "`sv2` cannot" becomes an
upstream request ([P5](#p5-unilateral-prototype-first)) and blocks S1.3 for that capability,
never a silent fallback ([P2](#p2-fail-closed-capabilities)).

### 3.3 Live-tree seams and couplings to address (2026-12-03 audit)

Auditing the live Go tree (`b1718bd46`) against [SI-D1](#SI-D1)–[SI-D3](#SI-D3) identifies four
concrete seams where external confinement providers currently meet fixed assumptions:

1. **Two-field setup schema and network/runtime registries (`internal/setup`, `internal/setup/network.go`, `internal/config/setups.go`, `internal/cli/setupcmd.go`, `internal/paths/paths.go`):**
   - `setup.Setup` carries only `Confinement` (`podman`, `apple-container`, `seatbelt`, `landlock`,
     `host`) and `RunAs` (`self`, `yolo-account`), and `setup.Decode` refuses any other field.
     `internal/setup` is stdlib-only by design (imported by both `internal/config` and
     `internal/render`).
   - Adding `ConfinementExternal = "external"` (mapping `Kind()` → `KindGuest` and `Backend()` →
     `"external"`) plus optional `Provider` (e.g. `"sandvault"`) and `ProviderBin` string fields
     keeps `internal/setup` stdlib-only while letting `[setups.<name>]` declare an external
     confinement provider cleanly (`setup.Buildable` checks OS support and binary presence on
     `PATH`). `internal/setup/network.go` (`networkPhrase`, `networkHeadline` /
     `NetworkModeProblem`) also switches on `Confinement` and needs an explicit `ConfinementExternal`
     case; `"external"` stays out of `paths.SupportedRuntimes` (container runtimes).
2. **Unconditional `AgentAutonomy` on `KindGuest` (`internal/render/confinement.go`, `internal/jailcontent/briefing.go`):**
   - `render.ProfileFor(render.KindGuest)` and `jailcontent.ConfinementProfile` / `LaunchProfile`
     (read by both `yolo describe` and the agent briefing header) currently return
     `AgentAutonomy: true` unconditionally for `KindGuest` and `MechanismHasNoContainer`.
   - Under [P2](#p2-fail-closed-capabilities), an external provider must not inherit
     `AgentAutonomy: true` unless its `Capabilities` descriptor explicitly declares both
     filesystem confinement and credential omission; otherwise the launch refuses autonomous
     posture (or fails closed before rendering/launching).
3. **Pre-dispatch container guards, backend dispatch, unified-home gating, and macOS host-side preparation (`internal/cli/run/run.go`, `internal/cli/run/srcskew.go`, `internal/cli/run/setupgate.go`, `internal/cli/run/macosuserarm.go`, `internal/cli/run/unifyhome.go`):**
   - `internal/cli/run/run.go` dispatches on `rt := o.Setup.Backend()` between `"macos-user"` and
     container runtimes (`"podman"` / `"container"`), while `internal/macosuser` couples host-side
     preparation to `sandbox-exec` / `dscl` execution. Several pre-dispatch `rt != "macos-user"`
     guards in `run.go` (`!repoRootOK` flake-root refusal, `--dry-run` refusal, container
     source-skew check in `srcskew.go`, `cname`-keyed `armLaunchGuard`, plus `o.Update` handling)
     treat every non-`"macos-user"` backend as a container runtime and must gate on container
     backends (not `rt != "macos-user"`) so `"external"` reaches its arm cleanly without requiring
     a container flake root.
   - `unifyHome` gates cross-account sharing on `isYoloAccountSetup(o.Setup)` (currently
     `ConfinementSeatbelt && RunAsYoloAccount`). Because `sv2` runs under a separate sandbox user
     account on macOS, an external `KindGuest` setup must either defer `unifyHome` like
     `isYoloAccountSetup` or grant per-user ACLs on `paths.UnifiedHome` as well as
     `paths.SetupHomeState` (verified in P0).
   - ~~An external provider needs its own `"external"` arm (`internal/cli/run/externalarm.go`)
     that reuses the shared host-side pipeline.~~ **Superseded by [SI-D5](#SI-D5)**: the shared
     host-side pipeline is not separable from backend identity
     ([§3.5](#35-second-audit-the-pipeline-branches-on-backend-identity-and-the-wall-wraps-many-execs)),
     so an external setup rides the macos-user arm (`internal/cli/run/macosuserarm.go`) and
     delegates only the wall prefix of each confined exec to the `Provider` interface. The
     pre-dispatch guards above then need no change, because the external setup's backend string
     is `"macos-user"`.
4. **Readiness, loophole routing, and inspection surfaces (`internal/cli/describe.go`, `internal/cli/check/`, `internal/loopholes/`):**
   - `yolo describe` maps setups through `render.KindForSetup(choice.Setup.Kind())`,
     `jailcontent.ConfinementProfile`, and `packagesMaterializeAt` (which keys off
     `jailcontent.MechanismHasNoContainer` — an external provider must not be reported as
     materializing a darwin nix profile unless it actually does).
   - `yolo check` (`probes.go`, `sections_macos.go`, `served.go`) and `internal/loopholes/`
     (`guestrun.go` `JailDaemonsRunIn`/`DoorwaysOutside`/`ServedJailDaemonNames`, `runtime.go`
     `JailBoundNames`) hardcode `rt == "macos-user"` for non-container guests (`MountsNothing()`,
     no container bind mounts). Both need an `"external"` branch (or non-container guest
     predicate) that reports the provider binary/version probe and declared capabilities honestly
     rather than falling through to container or `macos-user` assumptions.

### 3.4 Seam 1 implementation plan and verification

Seam 1 executes in one macOS measurement prototype and five independently testable Go steps.
**S1.1 and S1.2 are built** (`6f472daec`, `4ecfa3793`, `e846613a4`, `85e0143b8`;
[§3.4](#34-seam-1-implementation-plan-and-verification)). S1.3 onward
consumes P0's measurements and waits for them.

| Step | Scope | Key files | Verification |
| :--- | :--- | :--- | :--- |
| **P0** | macOS host prototype against real `sv2` measuring [§3.2](#32-friction-points-to-verify-in-the-sv2-prototype)'s six friction points | Throwaway prototype script + recorded findings in [§3.2](#32-friction-points-to-verify-in-the-sv2-prototype) | The six witnesses in [§3.2](#32-friction-points-to-verify-in-the-sv2-prototype): raw exec mode (no double flag injection), per-launch loopback port grant, `<workspace>/.yolo/setups/<name>/home/` (+ `unified-home` if shared) + `.endpoint` ACL crossing, ephemeral policy/CLI flags, concurrent invocations sharing one sandbox, and the sandbox account's name; record `sv2` minimum version or upstream requests. |
| **S1.1** *(built: `6f472daec`, `4ecfa3793`, `e846613a4`)* | External setup schema and `yolo setup` / `config` support, plus the census column | `internal/setup/{setup,provider,builtins,network}.go`, `internal/config/{schema,setups}.go`, `internal/cli/setupcmd.go`, `internal/setupcensus/census.go`, `docs/reference/named-setups.md` | Unit tests for `setup.Decode` (`confinement = "external"`, `provider`, optional `provider_bin`), `Kind() == KindGuest`, `Backend() == "macos-user"` ([SI-D5](#SI-D5)) with the provider named by its own accessor, `network.go` handling, `setup.Buildable` refusing non-darwin, a missing provider binary, `run_as = "yolo-account"`, and (until S1.4) as not built yet, project-scope refusal of `[setups.*]`, and `yolo setup list`/`show`/`new` carrying the provider. The setupcensus has an `external/macOS` column whose cells inherit Seatbelt unless the capability gate can refuse that key or kind. |
| **S1.2** *(built: `85e0143b8`)* | Provider-neutral confinement contract and fail-closed capability gate | `internal/extconfinement/{provider,capabilities,validate,mock}.go` | Unit tests verifying `ValidateGrants` fails closed when a provider omits `FilesystemConfinement` or `CredentialOmission` (refusing `AgentAutonomy`), or omits `ReadOnlyPaths`, `CustomHome`, `CustomEnv`, or `LoopbackPorts` when requested by config/packs. |
| **S1.3** | Concrete `sv2` driver adapter | `internal/extconfinement/sandvault/adapter.go` | Unit tests with fake `sv2` binary checking `--version` floor refusal, CLI flag + ephemeral env-file assembly (asserting zero secrets/tokens on argv per [SI-D2](#SI-D2)), and exit-code/signal propagation. |
| **S1.4** | Wall-prefix substitution in the macos-user pipeline ([SI-D6](#SI-D6)), autonomy and inspection integration | `internal/macosuser/{mode,macosuser,runplan,provision,jaildaemon,serviceprobe,ctxlinks,capture}.go`, `internal/cli/run/{macosuserarm,unifyhome}.go`, `internal/jailcontent/briefing.go`, `internal/cli/describe.go`, `internal/cli/check/{probes,served,sections_macos}.go` | Unit tests using the mock provider verifying: every confined argv in a macos-user run plan carries the provider's prefix when the setup is external (the runplan.go wall check generalized from the literal `sandbox-exec -f <profile>` to "this setup's wall prefix", and a test that deleting the prefix at any one builder fails it); `sudo`/`dscl` account provisioning is skipped and grants name the provider's reported account; `AgentAutonomy` follows the capability descriptor, not the `macos-user` mechanism; `setup.LaunchDisclosure`, `yolo describe` and `yolo check` name the provider and its version; capability refusals; and clean broker teardown (zero `TMPDIR` leaks under `scripts/tmp-leak-gate.py`). |
| **S1.5** | End-to-end macOS verification with real `sv2` | `internal/extconfinement/sandvault/` + manual/CI macOS run | End-to-end launch on macOS delegating confinement to `sv2`: verifies brokered `git`/`gh` loopback reachability via `.endpoint` ACLs, per-setup home isolation, and truthful briefing/autonomy posture. |

#### Handoff to S1.4

Folded from the retired `composable-sandbox-interface-plan.md`. Found while reading the tree for that
plan; S1.4's own plan re-checks each at its commit.

- Literal-Seatbelt sites that an external setup must also take, or deliberately not:
  `internal/cli/run/unifyhome.go` `isYoloAccountSetup` (`ConfinementSeatbelt && RunAsYoloAccount`),
  `internal/cli/run/legacyhome.go` `readsLegacyHome` and its `ConfinementSeatbelt` check near
  `:407`, `internal/cli/ps.go`'s source table (~`:84`) and its darwin check (~`:262`).
- `setupgate.go` sets `o.MacosUserMode = macosuser.ModeFor(s.RunAs)`; with run_as forced to
  `self`, an external launch arrives in self mode, and the account comes from
  `Provider.Account()` ([SI-D6](#SI-D6)), not from the mode.
- `Buildable`'s "not built yet" branch and its one test case are S1.4's to delete.

### 3.5 Second audit: the pipeline branches on backend identity, and the wall wraps many execs

Re-auditing at `284d24ecf` found two couplings that [§3.3](#33-live-tree-seams-and-couplings-to-address-2026-12-03-audit)
and the original S1.4 understated.

**The run pipeline is not backend-neutral below the dispatch.** `internal/cli/run` branches on
the backend string at hundreds of sites outside `run.go`'s dispatch (recount with
`rg -n 'rt [!=]= "' internal/cli/run --glob '!*_test.go'`): context mounts (`ctxmounts.go`),
pack files (`packfiles.go`), live apply (`liveapply.go`), backend limits (`backendlimits.go`),
credential views (`claudecredentialview.go`), mechanics facts (`mechanicsfacts.go`) and more.
Each carries a `parity:` marker, and `backendparity_test.go` fails an unmarked branch. But that
test states its own limit: it makes an *unclassified* branch impossible, not a *wrong* one. A new
backend string `"external"` would silently take every `rt != "macos-user"` arm, which encodes
container behavior (bind mounts, an image, a flake root), with every marker still green.
Meanwhile the host-side preparation a non-container guest needs (home overlay, context links,
endpoint ACL grants, darwin package materialization) lives in `internal/macosuser`, reached only
through the macos-user arm. A separate `externalarm.go` would have to re-implement it or audit
every site. [SI-D5](#SI-D5) avoids both.

**A guest launch is many confined execs.** `internal/macosuser` builds the wall into each exec
separately: the agent (`LaunchArgv`), the darwin bootstrap (`DarwinBootstrapArgv`), provisioning
(`ProvisionArgv`), the in-jail daemon supervisor (`jaildaemon.go`), the service and cache
relocation probes (`ProbeServicesArgv`, `CacheRelocationWriteProbe`), and capture and fork builds
(`capture.go`). Each is `RunAs.Argv` (the `sudo` hop to the account, in account mode) +
`env -i` pairs + `sandbox-exec -f <profile> --` + the command, and `runplan.go` checks that every
one carries the Seatbelt words, because deleting them once left every test green. The original
[§3.1](#31-lifecycle-of-a-delegated-launch) contract passed one `argv`. [SI-D6](#SI-D6) widens it.

**Consequence for [P4](#p4-zero-vendor-lock).** Provider neutrality holds at the
`internal/extconfinement` contract (S1.2), which names no SandVault concept. The *pipeline* an
external provider rides in v1 is the darwin non-container-guest pipeline, so v1 providers are
macOS providers. A Linux provider (Landlock, or a Linux SandVault) needs a Linux
non-container-guest pipeline, which does not exist yet (`setup.Backend()` returns `""` for
`landlock`); it is future work, not a v1 promise.

---

## 4. Seam 2: Standalone brokers and endpoint contract

Seam 1 lets `yolo` use SandVault's wall. Seam 2 is the mirror image: letting a SandVault (or
Safehouse, or plain container) user adopt **only** yolo's host-side credential brokers and
approval queue — without adopting packs, nix images, or config composition.

Because yolo's loopholes already follow [`loophole-transport.md`](../reference/loophole-transport.md):

- Every host broker listens on `127.0.0.1:<ephemeral-port>` with a pinned throwaway server
  certificate (private key kept in memory) and a per-launch bearer token.
- Its connection coordinates live in a single read-only `.endpoint` file on disk.
- In-jail/in-sandbox clients (`yolo` broker shims, `yolo-ps`, `yolo-log`, `yolo-serial`) need
  only the `.endpoint` directory path and the matching binary on `PATH` — they do not require
  `yolo-entrypoint`, containers, or packs.

A minimal standalone invocation (`yolo brokers run --only git,github -- <sandbox-cmd> ...` or
`yolo brokers serve --dir <endpoint-dir>`) would:

1. Start the requested host brokers and approval queue watcher.
2. Write the `.endpoint` files into `<endpoint-dir>` and emit the minimal env vars + loopback port
   list (JSON on stdout or env-file) that any outer sandbox runner can pass into its wall.
3. Keep running until the wrapped command exits (or SIGTERM), then clean up tokens and sockets.

Seam 2 is in scope as **Phase 2**, sequenced strictly after Seam 1's prototype proves the `sv2` ↔
broker loopback + `.endpoint` path crossing ([SI-D4](#SI-D4)). The standalone `yolo brokers serve`
/ `yolo brokers run` and `yolo approve --state-dir` implementation plan is specified in detail in
[`yolo-as-a-toolbox.md`](yolo-as-a-toolbox.md#44-slice-1-implementation-plan-and-verification)
(Slice 1, `S1.1`–`S1.5`). Keeping Phase 1's broker/endpoint wiring free of container- or
`sv2`-specific shortcuts ensures Seam 2 follows directly from what Seam 1 proves.

---

## 5. What NOT to standardize (yet)

- **Sandbox policy DSLs.** `sv2`'s restricted Seatbelt rule language (`policy.rs`: `allow`/`deny`
  with `LAST_DENY_OPERATIONS` protection) is tightly tailored to macOS `sandbox-exec`. Container
  flags and Linux Landlock do not map to it. Keep policies internal to each confinement provider.
- **Agent definition manifests (`sv2/agents/*/agent.toml` vs. yolo `packs/*/pack.toml`).** Both
  describe how to install an agent binary, its autonomous bypass flag, and its briefing/system-prompt
  hook — an encouraging convergence, but `sv2`'s format is explicitly "young" and yolo's packs
  carry much broader surface composition (MCP/LSP, skills, providers, hooks). Revisit a shared
  agent-metadata subset only if maintaining both becomes painful.
- **Custom patched-tool building (`pi-fork`, patched extensions).** Extracting yolo's source-patch
  builder into a standalone Unix utility is a good long-term hygiene candidate (it has nothing to
  do with confinement), but it is independent of the SandVault interface and belongs in its own
  design once the confinement seam is proven.

---

## 6. Risks and non-goals

| Risk | Mitigation |
| :--- | :--- |
| **Silent security downgrade:** an external provider ignores a mount/env restriction and yolo still enables `--dangerously-skip-permissions`. | [P2](#p2-fail-closed-capabilities): `AgentAutonomy` is granted only when the provider explicitly declares filesystem + credential confinement, and the briefing header names the external provider honestly. |
| **Upstream CLI churn in `sv2`:** `sv2` is evolving rapidly and flags/formats may change. | Keep the `sv2` driver behind a thin version-checked adapter in yolo; probe `sv2 --version` / capability output and fail with a clear upgrade/mismatch message. |
| **Leaky abstraction / lowest-common-denominator UX:** trying to make every yolo feature work through every external provider complicates core launch code. | Reuse yolo's existing per-setup capability matrix (`render.FieldSet` / `settings-per-setup.md`): unsupported features are refused or reported by name, never emulated. |
| **Account/UID friction on macOS:** `sv2` runs as a separate user while yolo's brokers run as the host user. | Verify per-user `chmod +a` ACL grants (reusing the pattern in `internal/macosuser.EndpointGrantCommands`, never group-widening `chmod`) and `<workspace>/.yolo/setups/<name>/home/` access explicitly in the prototype before designing any permanent schema. |

### Non-goals

- Replacing `podman-self` or `apple-container-self` on Linux or macOS.
- Merging yolo-jail and SandVault into one repository or requiring SandVault to depend on Go/Nix.
- Standardizing a cross-tool configuration file format.
- Breaking yolo-jail into multiple repositories before Seam 1 is prototyped and measured.

---

## 7. Open Questions

None. Every filed question is settled in the [Decision ledger](#8-decision-ledger)
([OQ-SI1](#OQ-SI1) / [SI-D1](#SI-D1), [OQ-SI2](#OQ-SI2) / [SI-D2](#SI-D2),
[OQ-SI3](#OQ-SI3) / [SI-D3](#SI-D3), and [OQ-SI4](#OQ-SI4) / [SI-D4](#SI-D4) are designer
decisions from 2026-12-03 that the owner may overturn).

---

## 8. Decision ledger

Designer decisions (`SI-D1`–`SI-D7`), made here and reversible by the owner.

| ID | Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="SI-D1"></a><a id="OQ-SI1"></a>**SI-D1 ([OQ-SI1](#OQ-SI1))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — Named `setup` (`--setup sandvault` / `[setups.<name>]` with an external confinement provider).** Plugs into `internal/setup` as a `KindGuest` setup so `yolo check`, `yolo describe`, `yolo setup list`, `setup.LaunchDisclosure`, broker startup/teardown, exit-code forwarding, and `render.Profile.AgentAutonomy` gating all work through the existing `DESCRIPTION × SETUP` charter ([P3](#p3-no-privilege-blur), [P4](#p4-zero-vendor-lock)). Rejected alternative: **B** (external wrapper / `yolo export-env \| sv2 ...` — breaks integrated broker lifecycle and `yolo describe` / `AgentAutonomy` truthfulness). | 2026-12-03 | [§3](#3-seam-1-pluggable-confinement-provider), [§3.3](#33-live-tree-seams-and-couplings-to-address-2026-12-03-audit), [§3.4](#34-seam-1-implementation-plan-and-verification) | partial (`6f472daec`, `4ecfa3793`, `e846613a4`; S1.3–S1.5 wait on P0) |
| <a id="SI-D2"></a><a id="OQ-SI2"></a>**SI-D2 ([OQ-SI2](#OQ-SI2))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — CLI flags (plus an ephemeral env file where needed) for the v1 prototype, evolving to a JSON launch-spec file only if argv/quoting limits prove awkward.** Matches [P5](#p5-unilateral-prototype-first) by exercising `sv2` as it exists today with zero upfront schema ceremony, then proposing only measured missing flags upstream. Secrets and bearer tokens never appear on argv; they remain inside mode-`0600` (ACL-granted) `.endpoint` files on disk. Rejected alternative: **B** (standard JSON launch-spec file up front — blocks even a minimal prototype until upstream `sv2` implements a new parser). | 2026-12-03 | [§3.1](#31-lifecycle-of-a-delegated-launch), [§3.2](#32-friction-points-to-verify-in-the-sv2-prototype), [§3.4](#34-seam-1-implementation-plan-and-verification) | partial (`85e0143b8` contract; S1.3 waits on P0) |
| <a id="SI-D3"></a><a id="OQ-SI3"></a>**SI-D3 ([OQ-SI3](#OQ-SI3))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — `yolo` owns and renders the per-setup home (`<workspace>/.yolo/setups/<name>/home/`, composed with `<workspace>/.yolo/unified-home/` via `unifyHome`) and passes it to `sv2` as the sandbox `$HOME`.** Preserves per-workspace isolation and cross-setup session portability (`podman-self` ↔ `apple-container-self` ↔ `sandvault`). The prototype verifies macOS separate-user ACL access (reusing the `chmod +a` pattern in `internal/macosuser.EndpointGrantCommands`); if `sv2` cannot yet accept an external `$HOME`, that becomes the first concrete upstream request ([P5](#p5-unilateral-prototype-first)), never a silent fallback to a shared global `$HOME` ([P2](#p2-fail-closed-capabilities)). Rejected alternative: **B** (`sv2` owns `$HOME` and `yolo` applies into it — shares one `$HOME` across workspaces and collides sessions). | 2026-12-03 | [§3.1](#31-lifecycle-of-a-delegated-launch), [§3.2](#32-friction-points-to-verify-in-the-sv2-prototype), [§3.3](#33-live-tree-seams-and-couplings-to-address-2026-12-03-audit) | — (waits on P0 / S1.4) |
| <a id="SI-D4"></a><a id="OQ-SI4"></a>**SI-D4 ([OQ-SI4](#OQ-SI4))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — Seam 2 (standalone `yolo brokers` for non-yolo SandVault/Safehouse users) is in scope as Phase 2, sequenced strictly after Seam 1's prototype proves the `sv2` ↔ broker loopback + `.endpoint` path crossing.** Delivers two-way Unix composability aligned with [`yolo-as-a-toolbox.md`](yolo-as-a-toolbox.md) while keeping Phase 1 focused and ensuring Seam 1's broker wiring stays decoupled from container/pack assumptions. Rejected alternative: **B** (defer indefinitely — leaves composition one-way and strands yolo's highest-leverage standalone capability). | 2026-12-03 | [§4](#4-seam-2-standalone-brokers-and-endpoint-contract) | — (Phase 2) |
| <a id="SI-D5"></a>**SI-D5** | *Designer decision (2026-12-03, reversible by the owner).* **An external confinement setup rides the macos-user pipeline: `setup.Backend()` returns `"macos-user"` for `confinement = "external"`, and the provider replaces only the wall prefix of each confined exec.** The provider is named by its own `Setup` accessor, which disclosure, `yolo describe`, `yolo check` and the autonomy gate read; the run pipeline's backend-identity branches see a non-container guest, which is what the launch is. This inherits every marked macos-user decision instead of re-deciding each one, and keeps a wrongly-inherited container arm impossible rather than merely unclassified. v1 is darwin-only (`setup.Buildable` refuses elsewhere). Rejected alternatives: **B** (a new `"external"` backend string with its own arm: every `rt != "macos-user"` site silently routes it down container paths, and the parity census cannot see that); **C** (an early-returning external arm before the backend branches: pack staging, home selection, context mounts and broker grants are interleaved with those branches, so the arm would re-implement them). | 2026-12-03 | [§3.3](#33-live-tree-seams-and-couplings-to-address-2026-12-03-audit), [§3.4](#34-seam-1-implementation-plan-and-verification), [§3.5](#35-second-audit-the-pipeline-branches-on-backend-identity-and-the-wall-wraps-many-execs) | partial (`6f472daec`, `e846613a4`; S1.4 waits on P0) |
| <a id="SI-D6"></a>**SI-D6** | *Designer decision (2026-12-03, reversible by the owner).* **The provider contract wraps every confined exec: `Provider.WallPrefix(spec) []string` is called once per exec site, where `spec` carries [§3.1](#31-lifecycle-of-a-delegated-launch)'s inputs for that exec, and replaces the `RunAs.Argv` + `sandbox-exec -f <profile>` prefix.** The `env -i` pairs and env-file handling stay yolo's, so no secret reaches argv ([SI-D2](#SI-D2)). `runplan.go`'s wall check generalizes to "every confined argv carries this setup's wall prefix", so a builder that forgets the provider fails the plan check instead of running unconfined. Account-dependent steps (the `sudo` rule, `dscl` provisioning, `chmod +a` grants) take the account the provider reports (P0's "which account" witness) and skip yolo's own account creation. Rejected alternative: **B** (one provider invocation running a yolo supervisor that starts bootstrap, daemons and agent inside a single sandbox: the host issues these as separate steps today, each with its own host-side checks and plan assertions, so this restructures the guest boot and is a larger change than the wall swap it serves). | 2026-12-03 | [§3.1](#31-lifecycle-of-a-delegated-launch), [§3.2](#32-friction-points-to-verify-in-the-sv2-prototype), [§3.4](#34-seam-1-implementation-plan-and-verification), [§3.5](#35-second-audit-the-pipeline-branches-on-backend-identity-and-the-wall-wraps-many-execs) | partial (`85e0143b8` contract; S1.4 waits on P0) |
| <a id="SI-D7"></a>**SI-D7** | *Designer decision (2026-12-07, reversible by the owner), made while completing the implementation plan (folded into [§3.4](#34-seam-1-implementation-plan-and-verification)) against the tree.* **An external setup is `confinement = "external"` plus a required `provider` (one value today, `sandvault`) and an optional `provider_bin` (default: the provider's own binary, `sv2`; an absolute path or a bare name on `PATH`); either provider field on another confinement is refused. `run_as = "yolo-account"` with external is refused, because the provider runs the agent under its own account ([SI-D6](#SI-D6)), and the launch line describes it as "as its own account". An external setup shares the Mac's network, so `network.mode = "bridge"` is refused as for Seatbelt. Until S1.4 substitutes the provider's wall, `setup.Buildable` refuses every external setup as not built yet, naming `seatbelt-self`.** The last rule keeps S1.1 from shipping a setup that `Backend() == "macos-user"` ([SI-D5](#SI-D5)) would launch under yolo's own Seatbelt wall while the launch line names SandVault. Rejected alternatives: **B** (honor `run_as` by layering yolo's `sudo` hop under the provider: two account owners for one boundary, against [P3](#p3-no-privilege-blur)); **C** (let a defined external setup launch on the plain macos-user arm before S1.4: a disclosure that names a wall the launch does not use). | 2026-12-07 | [§3.4](#34-seam-1-implementation-plan-and-verification), plan Task s1 (retired; see [§3.4](#34-seam-1-implementation-plan-and-verification)) | `6f472daec`, `4ecfa3793` |
