---
title: "Composable sandbox boundaries — delegating the wall without unifying the config"
date: 2026-12-03
status: draft
stage: DESIGN
next: "Rule OQ-SI1..OQ-SI4, then run a thin prototype delegating macOS confinement from yolo to SandVault sv2"
tags: [architecture, sandvault, confinement, composability, brokers, setups, interface]
summary: "Rather than standardizing a cross-project sandbox configuration format, yolo-jail and neighboring tools like SandVault sv2 can compose through two thin runtime seams: a pluggable confinement-provider interface (so yolo can delegate the wall to sv2 while keeping packs, config composition, brokers, and approvals) and a standalone broker-endpoint contract (so sv2 users can adopt yolo's credential brokers and approval queue without yolo's environment layer). Standardizing policy DSLs or agent manifest formats is explicitly deferred."
---

# Composable sandbox boundaries — delegating the wall without unifying the config

**Status:** 2026-12-03. Initial design draft following correspondence with SandVault's maintainer (Patrick Wyatt) and inspection of SandVault `sv2` (`sv2/crates/common/src/policy.rs`, `sv2/agents/claude/agent.toml`, `sv2/browsers/`). Nothing built.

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

**Needs your ruling:** [OQ-SI1](#OQ-SI1), [OQ-SI2](#OQ-SI2), [OQ-SI3](#OQ-SI3), [OQ-SI4](#OQ-SI4).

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
| **3. Host-side credential brokers (loopholes)** | `git-broker`, `gh-broker`, `claude-oauth-broker`, `aws-auth`, `mcp-auth` over loopback-TLS + `.endpoint` files | Not built | **Seam 2:** Standalone broker bundle + `.endpoint` dir |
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
such as `sv2`) that a yolo `setup` invokes to run a prepared command inside an OS sandbox. It is
*not* a pack, and it is *not* a config translator (unlike
[`sandvault-safehouse-compat.md`](sandvault-safehouse-compat.md), which reads an existing SandVault
setup once and translates it into a yolo container config).

### 3.1 Lifecycle of a delegated launch

1. **Orchestrator prepares (host-side, unchanged).** `yolo` resolves config and packs, stages the
   pack tree, composes agent configs/skills/briefings into the workspace's staged home, starts any
   selected host-side brokers (writing `.endpoint` files to a run-scoped read-only dir), and
   builds the final agent argv + environment map.
2. **Capability check.** `yolo` reads the provider's declared capability descriptor (static adapter
   metadata for v1, or a `--yolo-capabilities` JSON probe if upstream adopts it) and verifies:
   - Whether the wall enforces filesystem confinement and credential omission (gates
     `render.Profile.AgentAutonomy`, per [`what-yolo-is.md`](../reference/what-yolo-is.md#autonomy-is-a-confinement-policy)).
   - Whether arbitrary read-only mounts/paths, custom `HOME`, custom env vars, and host-loopback
     TCP reachability are supported (gates loopholes and `mounts`).
   - Any unsupported grant or pack kind fails closed with a named refusal ([P2](#p2-fail-closed-capabilities)).
3. **Provider execs the confined command.** `yolo` invokes the provider with the resolved boundary
   inputs:
   - `workspace`: the read-write workspace root.
   - `home`: the staged home directory (or provider-owned home into which yolo renders).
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

- Every host broker listens on `127.0.0.1:<ephemeral-port>` with mutual cert-pinning and a
  per-launch bearer token.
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

This seam is intentionally sequenced **after** Seam 1's prototype: Seam 1 proves the `sv2` ↔
broker loopback + `.endpoint` path crossing in one direction first, giving exact requirements for
Seam 2.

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
| **Account/UID friction on macOS:** `sv2` runs as a separate user while yolo's brokers run as the host user. | Verify `.endpoint` file permissions (0640/ACL or broker-owned group) and `$HOME` staging explicitly in the prototype before designing any permanent schema. |

### Non-goals

- Replacing `podman-self` or `apple-container-self` on Linux or macOS.
- Merging yolo-jail and SandVault into one repository or requiring SandVault to depend on Go/Nix.
- Standardizing a cross-tool configuration file format.
- Breaking yolo-jail into multiple repositories before Seam 1 is prototyped and measured.

---

## 7. Open Questions

1. 💬 **OQ-SI1: Should an external confinement provider like `sv2` plug in as a named `setup` (e.g. `--setup sandvault`), or as a separate outer wrapper?**

   A Mac user already has SandVault `sv2` installed and wants yolo's packs, skills, and git/gh
   brokers inside `sv2`'s Seatbelt + separate-user wall. Today yolo only runs its four built-in
   setups (`podman-self`, `apple-container-self`, `seatbelt-self`, `seatbelt-yolo-account`).
   Putting `sv2` behind yolo's existing `setup` abstraction makes `yolo --setup sandvault -- claude`
   work with every existing yolo verb and capability matrix; keeping it outside means users invoke
   a wrapper script that calls `yolo` and `sv2` separately.

   - **A — Named `setup` (`--setup sandvault` / `[setups.<name>]` with external provider).** Fits
     yolo's existing `DESCRIPTION × SETUP` charter, reuses `yolo check` / `yolo describe` /
     `AgentAutonomy` gating, and requires no wrapper scripts. Costs adding an external-provider
     confinement kind to `internal/setup`.
   - **B — External wrapper / subcommand (`yolo export-env | sv2 ...`).** Keeps `internal/setup`
     untouched and treats yolo purely as an environment preparer, but loses integrated lifecycle
     management (broker startup/teardown, exit-code forwarding, and `yolo describe` truthfulness).

   <!-- vantage: question id=OQ-SI1 leaning="A (Named setup) — matches yolo's charter directly and keeps broker lifecycle and autonomy gating truthful." -->

   _Leaning:_ A (Named setup) — matches yolo's charter directly and keeps broker lifecycle and autonomy gating truthful.

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 **OQ-SI2: How should the prototype pass yolo's dynamic runtime inputs (extra read-only paths, loopback broker ports, env vars) to `sv2`?**

   During a launch, yolo starts host brokers on ephemeral `127.0.0.1:<port>` ports and stages a
   run-scoped pack tree and `.endpoint` directory. `sv2` currently loads named policies from
   `~/.config/sandvault2/policies/` and expands `$HOME` / `$WORKSPACE`. To avoid mutating the
   user's persistent `sv2` config on every launch, yolo needs a clean way to hand `sv2` these
   per-launch grants.

   - **A — CLI flags on `sv2` (prototype with what exists, propose missing flags to Pat).** Clean,
     stateless, no temp files in `~/.config/sandvault2/`; easy to document as a small generic CLI
     contract any runner can adopt. Depends on `sv2` accepting per-run ro-paths, env, and loopback
     port flags.
   - **B — Standard JSON launch-spec file (`--spec <path>` or stdin).** Scales cleanly to many
     mounts, env vars, and ports without long argv lines, and avoids shell-quoting hazards, but
     requires upstream `sv2` to parse a new spec schema before even a minimal prototype runs.

   <!-- vantage: question id=OQ-SI2 leaning="A for the first prototype (zero schema ceremony), evolving to B only if argv/env passing proves awkward." -->

   _Leaning:_ A for the first prototype (zero schema ceremony), evolving to B only if argv/env passing proves awkward.

   **Answer:**
   > _(empty — fill in when decided)_

3. 💬 **OQ-SI3: When `yolo` delegates to `sv2`, who owns the sandbox's `$HOME` layout?**

   `sv2` creates and manages a dedicated macOS user account with its own `$HOME`, while yolo's
   unified workspace home renders composed agent configs, skills, and session symlinks into a
   workspace-scoped home directory. If both tools manage `$HOME` independently, agent configs and
   sessions either split across two directories or collide.

   - **A — `yolo` renders into the workspace home and points `sv2` at it (or mounts/overlays it as
     the sandbox `$HOME`).** Preserves yolo's per-workspace isolation and unified session history
     across setups (`podman-self` ↔ `sandvault`), at the cost of checking how `sv2`'s separate user
     account accesses a workspace-owned directory.
   - **B — `sv2` owns `$HOME` and `yolo` applies composed files into it (like `yolo host apply`).**
     Matches `sv2`'s native account model with fewer permission hurdles, but shares one `$HOME`
     across workspaces unless `sv2` isolates profiles per workspace.

   <!-- vantage: question id=OQ-SI3 leaning="A — per-workspace home isolation is core to yolo; verify the macOS separate-user permission mechanics in the prototype." -->

   _Leaning:_ A — per-workspace home isolation is core to yolo; verify the macOS separate-user permission mechanics in the prototype.

   **Answer:**
   > _(empty — fill in when decided)_

4. 💬 **OQ-SI4: Is Seam 2 (standalone `yolo brokers` for non-yolo SandVault users) in scope after the Seam 1 prototype, or out of scope for now?**

   The conversation with Pat started from wanting Unix-style composability in *both* directions:
   using SandVault's wall from yolo, and using yolo's credential brokers + approval queue from
   SandVault without adopting yolo's pack/config engine. Seam 2 reuses the existing loopback-TLS
   `.endpoint` protocol, so the engineering lift is modest, but it creates a new public CLI
   contract to maintain and document.

   - **A — In scope as Phase 2 (after Seam 1 proves the `sv2` ↔ broker crossing).** Delivers true
     two-way composability ("3 features from yolo, 2 from sandvault") and validates that yolo's
     brokers are genuinely decoupled from the container/pack runtime.
   - **B — Defer indefinitely; focus only on Seam 1 (`yolo` wrapping `sv2`).** Keeps yolo's public
     CLI surface smaller and solves macOS confinement parity faster, at the cost of one-way
     composition only.

   <!-- vantage: question id=OQ-SI4 leaning="A (Phase 2) — it is the cleanest proof of Unix composability and reuses the existing loopback-TLS contract." -->

   _Leaning:_ A (Phase 2) — it is the cleanest proof of Unix composability and reuses the existing loopback-TLS contract.

   **Answer:**
   > _(empty — fill in when decided)_
