---
title: "Composable sandbox boundaries — delegating the wall without unifying the config"
date: 2026-12-03
status: accepted
stage: DECIDED
next: "Run the thin Seam 1 prototype delegating macOS confinement from yolo to SandVault sv2 (measuring §3.2's four friction points), then write the implementation plan before building the provider-neutral setup adapter"
tags: [architecture, sandvault, confinement, composability, brokers, setups, interface]
summary: "Rather than standardizing a cross-project sandbox configuration format, yolo-jail and neighboring tools like SandVault sv2 compose through two thin runtime seams: a pluggable confinement-provider interface plugged into yolo as a named `setup` (so yolo delegates the wall to sv2 via CLI flags while owning the per-workspace `$HOME`, packs, config composition, brokers, and approvals) and a Phase 2 standalone broker-endpoint contract (so sv2 users can adopt yolo's credential brokers and approval queue without yolo's environment layer). Standardizing policy DSLs or agent manifest formats is explicitly deferred. Designer decisions SI-D1–SI-D4 (2026-12-03, reversible by the owner) settle OQ-SI1–OQ-SI4."
---

# Composable sandbox boundaries — delegating the wall without unifying the config

**Status:** 2026-12-03 (audited at `887115a21`). Initial design draft following correspondence with
SandVault's maintainer (Patrick Wyatt) and inspection of SandVault `sv2`
(`sv2/crates/common/src/policy.rs`, `sv2/agents/claude/agent.toml`, `sv2/browsers/`). Nothing
built. [OQ-SI1](#OQ-SI1)–[OQ-SI4](#OQ-SI4) are settled 2026-12-03 as designer decisions
[SI-D1](#SI-D1)–[SI-D4](#SI-D4) (reversible by the owner).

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
[Decision ledger](#8-decision-ledger) as designer decisions [SI-D1](#SI-D1)–[SI-D4](#SI-D4)
(2026-12-03, reversible by the owner).

**Reads with:** [`yolo-as-a-toolbox.md`](yolo-as-a-toolbox.md) (the companion design for
decomposing yolo's own subsystems into standalone Unix utilities that yolo still orchestrates),
[`what-yolo-is.md`](../reference/what-yolo-is.md) (charter, named setups, and the
separability of `internal/agentcfg`),
[`sandvault-safehouse-compat.md`](sandvault-safehouse-compat.md) (one-time config import/try —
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
[`sandvault-safehouse-compat.md`](sandvault-safehouse-compat.md), which reads an existing SandVault
setup once and translates it into a yolo container config).

### 3.1 Lifecycle of a delegated launch

1. **Orchestrator prepares (host-side, unchanged).** `yolo` resolves config and packs, stages the
   pack tree, composes agent configs/skills/briefings into `<workspace>/.yolo/home/`
   ([SI-D3](#SI-D3)), starts any selected host-side brokers (writing mode-`0600` `.endpoint` files
   to a run-scoped read-only dir, with per-user `chmod +a` ACLs on macOS separate-user setups
   reusing `internal/macosuser.EndpointGrantCommands`), and builds the final agent argv +
   environment map.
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
   - `home`: `<workspace>/.yolo/home/`, owned and rendered by `yolo` so per-workspace isolation and
     cross-setup session portability remain intact ([SI-D3](#SI-D3)).
   - `ro_paths`: read-only directories the sandbox must allow reading (staged packs, `.endpoint`
     files, yolo client binaries like `yolo-ps` / `yolo-log` / `yolo`).
   - `rw_paths`: any explicitly granted writable directories (caches, shared state).
   - `env`: explicit key=value pairs (broker endpoint pointers, `TERM`, `NO_COLOR`, non-secret
     static env) — never inheriting the host's ambient environment or credentials.
   - `loopback_ports` (optional): specific `127.0.0.1:<port>` listeners the sandbox may connect to
     for host-side brokers.
   - `argv`: the exact command to exec, with no double-injection of agent flags (see below).
4. **Signals, exit code, and teardown.** The provider forwards TTY/signals cleanly and returns the
   child's exit code. On exit, `yolo` tears down its host-side brokers and records receipts as on
   any other setup.

### 3.2 Friction points to verify in the `sv2` prototype

Inspecting `sv2/agents/claude/agent.toml` and `sv2/crates/common/src/policy.rs` already reveals
four concrete seams the prototype must check against `sv2`:

| Friction point | What `sv2` does today | What the prototype must resolve |
| :--- | :--- | :--- |
| **No double flag injection** | `sv2/agents/claude/agent.toml` injects `bypass_flag` (`--dangerously-skip-permissions`) and `--append-system-prompt` when launching `claude` via its agent wrapper. | When `yolo` drives `sv2`, `yolo` already composes briefings and autonomy flags. `yolo` needs `sv2`'s raw command execution mode (no agent-wrapper flag injection). |
| **Loopback broker reachability** | `sv2` policies support `(remote tcp "127.0.0.1:<port>")` and `local_port_rule` in `policy.rs`. | Confirm whether `sv2` allows dynamic per-launch loopback port grants (or an ephemeral policy component) for yolo's randomized broker ports without mutating the user's persistent `sv2` policy. |
| **Read-only mounts & `$HOME`** | `sv2` substitutes `$HOME` and `$WORKSPACE` in policies (`PATH_VARIABLES` in `policy.rs`) and runs under a dedicated sandbox user account. | Confirm how `yolo`'s staged home, read-only pack tree, and `.endpoint` directory cross the user-account permission boundary cleanly without leaking host `$HOME`. |
| **Ephemeral vs. persistent policy** | `sv2` loads named policies from `~/.config/sandvault2/policies/` (capped at `MAX_POLICY_BYTES = 64 KiB`). | Decide whether `yolo` passes extra paths/ports via CLI flags on `sv2` (preferred) or generates a temporary `sv2` component. |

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
broker loopback + `.endpoint` path crossing ([SI-D4](#SI-D4)). Keeping Phase 1's broker/endpoint
wiring free of container- or `sv2`-specific shortcuts ensures Seam 2 follows directly from what
Seam 1 proves.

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
| **Account/UID friction on macOS:** `sv2` runs as a separate user while yolo's brokers run as the host user. | Verify per-user `chmod +a` ACL grants (reusing the pattern in `internal/macosuser.EndpointGrantCommands`, never group-widening `chmod`) and `<workspace>/.yolo/home/` access explicitly in the prototype before designing any permanent schema. |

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

Designer decisions (`SI-D1`–`SI-D4`), made here and reversible by the owner.

| ID | Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="SI-D1"></a><a id="OQ-SI1"></a>**SI-D1 ([OQ-SI1](#OQ-SI1))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — Named `setup` (`--setup sandvault` / `[setups.<name>]` with an external confinement provider).** Plugs into `internal/setup` as a `KindGuest` setup so `yolo check`, `yolo describe`, `yolo setup list`, `setup.LaunchDisclosure`, broker startup/teardown, exit-code forwarding, and `render.Profile.AgentAutonomy` gating all work through the existing `DESCRIPTION × SETUP` charter ([P3](#p3-no-privilege-blur), [P4](#p4-zero-vendor-lock)). Rejected alternative: **B** (external wrapper / `yolo export-env \| sv2 ...` — breaks integrated broker lifecycle and `yolo describe` / `AgentAutonomy` truthfulness). | 2026-12-03 | [§3](#3-seam-1-pluggable-confinement-provider) | — |
| <a id="SI-D2"></a><a id="OQ-SI2"></a>**SI-D2 ([OQ-SI2](#OQ-SI2))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — CLI flags (plus an ephemeral env file where needed) for the v1 prototype, evolving to a JSON launch-spec file only if argv/quoting limits prove awkward.** Matches [P5](#p5-unilateral-prototype-first) by exercising `sv2` as it exists today with zero upfront schema ceremony, then proposing only measured missing flags upstream. Secrets and bearer tokens never appear on argv; they remain inside mode-`0600` (ACL-granted) `.endpoint` files on disk. Rejected alternative: **B** (standard JSON launch-spec file up front — blocks even a minimal prototype until upstream `sv2` implements a new parser). | 2026-12-03 | [§3.1](#31-lifecycle-of-a-delegated-launch), [§3.2](#32-friction-points-to-verify-in-the-sv2-prototype) | — |
| <a id="SI-D3"></a><a id="OQ-SI3"></a>**SI-D3 ([OQ-SI3](#OQ-SI3))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — `yolo` owns and renders the per-workspace home (`<workspace>/.yolo/home/`) and passes it to `sv2` as the sandbox `$HOME`.** Preserves per-workspace isolation and cross-setup session portability (`podman-self` ↔ `apple-container-self` ↔ `sandvault`). The prototype verifies macOS separate-user ACL access (reusing the `chmod +a` pattern in `internal/macosuser.EndpointGrantCommands`); if `sv2` cannot yet accept an external `$HOME`, that becomes the first concrete upstream request ([P5](#p5-unilateral-prototype-first)), never a silent fallback to a shared global `$HOME` ([P2](#p2-fail-closed-capabilities)). Rejected alternative: **B** (`sv2` owns `$HOME` and `yolo` applies into it — shares one `$HOME` across workspaces and collides sessions). | 2026-12-03 | [§3.1](#31-lifecycle-of-a-delegated-launch), [§3.2](#32-friction-points-to-verify-in-the-sv2-prototype) | — |
| <a id="SI-D4"></a><a id="OQ-SI4"></a>**SI-D4 ([OQ-SI4](#OQ-SI4))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — Seam 2 (standalone `yolo brokers` for non-yolo SandVault/Safehouse users) is in scope as Phase 2, sequenced strictly after Seam 1's prototype proves the `sv2` ↔ broker loopback + `.endpoint` path crossing.** Delivers two-way Unix composability aligned with [`yolo-as-a-toolbox.md`](yolo-as-a-toolbox.md) while keeping Phase 1 focused and ensuring Seam 1's broker wiring stays decoupled from container/pack assumptions. Rejected alternative: **B** (defer indefinitely — leaves composition one-way and strands yolo's highest-leverage standalone capability). | 2026-12-03 | [§4](#4-seam-2-standalone-brokers-and-endpoint-contract) | — |
