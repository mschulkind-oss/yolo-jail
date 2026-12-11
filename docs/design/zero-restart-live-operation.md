---
title: "Zero-restart live operation: auditing every broker, config key, permission, and mount"
date: 2026-12-11
status: draft
stage: DESIGN
next: "Rule OQ-ZRL1, OQ-ZRL2, and OQ-ZRL3 on on-demand host broker startup, in-jail live-apply requests, and pack-change boundaries"
tags: [design, live-apply, brokers, changetiming, mounts, loopholes, zero-restart]
summary: "Full-surface audit of every broker, config key, permission grant, and mount lifecycle in yolo-jail so enabling host brokers, updating permissions or config, and exposing new resources work live in-session without restarting the jail, with honest per-setup capability reporting."
vantage:
  status-chip: true
---

# Zero-restart live operation: auditing every broker, config key, permission, and mount

**Status:** 2026-12-11. Nothing built. Evidence verified at `28f12c7fc`.

> **In short.** `yolo config apply` already updates GitHub scopes, mediated grants, Linux `/ctx` mounts, cgroup limits, and next-session tool inputs without a restart, yet enabling a new host broker, activating a late profile daemon, or changing several safe settings still forces a full jail restart. Pre-wiring one zero-authority loopback-TLS doorway at boot, finishing unbuilt live-apply slices, and classifying every config key honestly eliminates unnecessary restarts across every setup.

**Why it matters.** Stopping and recreating a jail destroys active agent sessions, in-memory tool state, and warm background processes whenever the user adds a broker, grants a new capability, or adjusts a setting that does not physically require a new container.

**The shape.** A complete audit of `changetiming.go` into four explicit buckets, one pre-wired zero-authority loopback-TLS doorway for on-demand host brokers, completion of unbuilt live slices ([`attach-daemon-activation.md`](./attach-daemon-activation.md) and `LA-D7`), and truthful per-setup capability reporting in `yolo config drift` and `yolo config apply`.

**Cost.** One lightweight pre-mounted endpoint directory and trust anchor on launches that allow loopback loopholes, one on-demand broker activation step inside `yolo config apply`, and one capability matrix check per setup.

**Start at [§2](#2-architecture-closing-the-restart-walls)** for the doorway and audit matrix. The three owner rulings are in [§3](#3-open-questions).

**Needs your ruling:** [OQ-ZRL1](#OQ-ZRL1), [OQ-ZRL2](#OQ-ZRL2), [OQ-ZRL3](#OQ-ZRL3).

**Reads with:** [`zero-restart-live-operation-plan.md`](zero-restart-live-operation-plan.md) (the implementation plan seed, incomplete while [OQ-ZRL1](#OQ-ZRL1)–[OQ-ZRL3](#OQ-ZRL3) are open), [the live-config-apply reference](../reference/live-config-apply.md) (existing live-apply mechanism), [`attach-daemon-activation.md`](attach-daemon-activation.md) (accepted design for live in-jail profile daemons), and [`shared-data-artifacts.md`](shared-data-artifacts.md) (consumes live broker activation and live artifact exposure).

---

## 1. Why restarts still happen today (audit of current gaps)

`yolo config apply` and interactive attach already update several classes of state without restarting a running jail (verified against [the live-config-apply reference](../reference/live-config-apply.md) and [`internal/changetiming/changetiming.go`](../../internal/changetiming/changetiming.go) at `28f12c7fc`):

- **Already live today:** `brokered`, `call_roots`, `scopes`, and `contexts` scope rewrites (for already-running brokers), mediated loophole grants (`requests`), Linux Podman `/ctx` mounts, `podman update` cgroup limits (`cpus`, `memory`, `pids_limit`), host-port forwards (`socat`), and next-session inputs (`mcp_servers`, `lsp_servers`, `security`, `mise_tools`, `env_sources`, `providers`, `profiles`, `profile`, `model_facts`, `adapters`).

Five concrete walls still force unnecessary restarts today:

1. **Host brokers cannot start after launch.** Enabling a loophole (`github-broker`, `git-broker`, `http_proxy`, or future `artifacts`) on a running jail is classified `at next restart` because `--add-host`, the loopback-TLS CA, endpoint files, and host broker startup only run at fresh container launch.
2. **In-jail daemon activation is designed but unbuilt.** [`attach-daemon-activation.md`](attach-daemon-activation.md) (`AD-D1`..`AD-D7`) is accepted, yet late profile-served in-jail daemons still prompt for a restart because the supervisor `add` protocol has not shipped.
3. **Live-apply gaps on non-Linux-Podman setups.** macOS Podman Machine live mount injection (`M3`) is unbuilt, and Apple Container / Seatbelt setups cannot hot-inject new bind mounts into a running sandbox, yet `drift` and `apply` lack one uniform per-setup capability breakdown.
4. **Effective-config briefing drift and unpromoted safe keys.** Briefing re-render (`LA-D7`) still reads current config rather than effective config, and safe keys such as `agents_md_extra`, `repo_instructions`, `briefing_provenance`, and `perf_logging` still sit at `AtNextRestart` in `changetiming.go` even though they need no container recreation.
5. **No in-jail trigger for live apply (`LA-S5`).** An in-jail agent that edits workspace config or needs a live grant cannot ring the existing host approval doorbell and must ask the user to switch terminals to run `yolo config apply`.

## 2. Architecture: closing the restart walls

Eight settled design decisions govern the audit and the live-operation upgrades:

- **One explicit audit classification ([`ZRL-D1`](#ZRL-D1)).** Every key in `internal/changetiming/changetiming.go` belongs to exactly one of four explicit buckets: `applied now`, `next session`, `physically restart-only` (kernel, image, device, or network namespace invariants), or `pending live-apply slice` (scheduled for live upgrade). No key remains `at next restart` by inertia.
- **Pre-wired zero-authority broker doorway ([`ZRL-D2`](#ZRL-D2)).** Every jail launch whose setup supports loopback loopholes provisions one minimal loopback-TLS trust anchor (CA certificate, `--add-host`, and a read-only mounted endpoint directory) at boot with zero active grants or running optional brokers. When `yolo config apply` (or an approved grant) enables a broker later, the host starts that broker on demand and publishes its endpoint atomically into the mounted endpoint directory. In-jail clients pick up the new endpoint on their next call with zero restart.
- **Zero-authority default ([`ZRL-D3`](#ZRL-D3)).** Pre-wiring the doorway grants zero host authority. Unselected brokers are not running (or refuse all requests fail-closed); only an approved config or grant starts and authorizes a broker.
- **Single approval gate preserved ([`ZRL-D4`](#ZRL-D4)).** Every live broker enablement, config change, or grant widening passes through `config.ApproveConfigAndScope` (or the boundary broker's approval store). Live apply is never wider than a fresh launch.
- **Honest per-setup capability reporting ([`ZRL-D5`](#ZRL-D5)).** `yolo config drift --json` and `yolo config apply` report per-setup and per-key outcomes truthfully (`applied now`, `next session`, or `requires restart on <setup>: <reason>`), covering `podman-self` (Linux), `podman-self` (macOS), `apple-container-self`, `seatbelt-self`, `seatbelt-yolo-account`, and `host-self`.
- **Concurrency, idempotency, and failure isolation ([`ZRL-D6`](#ZRL-D6)).** Live broker activation and config apply serialize under the workspace launch lock with a 30-second monotonic deadline. Starting an already-running broker is an idempotent no-op. If a live step fails, the transaction leaves existing running brokers and sessions intact, records the failure in `pending` state, and prints the exact recovery command.
- **Sequencing with accepted work ([`ZRL-D7`](#ZRL-D7)).** Ship the unbuilt [`attach-daemon-activation.md`](./attach-daemon-activation.md) (`AD-D1`..`AD-D7`), effective-config briefing (`LA-D7`), and low-hanging `changetiming.go` promotions (`agents_md_extra`, `repo_instructions`, `briefing_provenance`, `perf_logging`) alongside the pre-wired broker doorway.
- **Observable done-state ([`ZRL-D8`](#ZRL-D8)).** `yolo config drift --json` shows zero unexamined `at next restart` keys, `yolo config apply` activates newly enabled host brokers against a running jail without restarting it, and `yolo check` verifies doorway readiness.

```mermaid
sequenceDiagram
  participant User as "Host / Approval Gate"
  participant Apply as "yolo config apply"
  participant Broker as "Host Broker Daemon"
  participant Dir as "Mounted Endpoint Dir"
  participant Agent as "In-Jail Client"

  Note over Dir,Agent: Boot provisioned loopback CA + empty endpoint dir
  User->>Apply: Approve newly enabled broker / loophole
  Apply->>Broker: Start broker on demand (under launch lock, 30s deadline)
  Broker-->>Apply: Listening on loopback TLS port
  Apply->>Dir: Atomic write endpoint + scope metadata
  Agent->>Dir: Read endpoint on next invocation
  Agent->>Broker: Loopback TLS call succeeds with zero jail restart
```

### Audit matrix of `changetiming.go` keys

| Category | Keys | Target timing | Notes / physical constraint |
| :--- | :--- | :--- | :--- |
| Already live | `brokered`, `call_roots`, `scopes`, `contexts`, mediated `requests` | `applied now` | Live broker scope and grant file rewrite |
| Already live (Podman Linux) | `mounts` (`/ctx`), `resources` (`cpus`, `memory`, `pids_limit`), `ports` | `applied now` | Requires Linux Podman mount API / `podman update` / `socat`; reported honestly on other setups |
| Already next-session | `mcp_servers`, `lsp_servers`, `security`, `mise_tools`, `env_sources`, `providers`, `profiles`, `profile`, `model_facts`, `adapters` | `next session` | Read via per-entry session channel |
| Pending live promotion (safe) | `agents_md_extra`, `repo_instructions`, `briefing_provenance`, `perf_logging`, `artifacts`, `artifact_catalogs` | `applied now` / `next session` | Briefing re-render (`LA-D7`), env flag, or live artifact broker |
| Pending live promotion (doorway + daemon) | `loopholes`, `on_request`, profile-served daemons | `applied now` / `next session` | Pre-wired loopback doorway (`ZRL-D2`) + [`attach-daemon-activation.md`](./attach-daemon-activation.md) |
| Physically restart-only | `devices`, `gpu`, `kvm`, `network`, `setup`, `setups`, `workspace_readonly`, `per_side_paths`, `writable_home_dirs`, `packages`, `packs` (full tree), `ephemeral_storage`, `resources.io`, `resources.cpu_priority` | `at next restart` | Kernel namespace, container argv, cgroup creation, or immutable pack tree |
| User-scope / host-only | `cache_relocations`, `mise_store`, `host_*`, `agent_updates`, `store_maintenance`, `update_check`, `promotion_target` | `user scope only` / `host switch` | Handled outside workspace jail state |

## 3. Open Questions

1. 💬 **OQ-ZRL1: How should host brokers become available to an already-running jail without a restart?**

   Suppose you start a jail with minimal capabilities and an hour later decide you want the GitHub broker or shared artifact broker enabled for that workspace. Today yolo forces a restart because the container was launched without the broker's host routing, trust certificate, or running daemon.

   - **Option A: Pre-wire a zero-authority loopback doorway at launch and start host brokers on demand during apply.** Every launch sets up one lightweight loopback trust certificate and read-only endpoint directory with zero active grants, and host brokers spawn on demand when approved.
   - **Option B: Keep all host brokers running in standby for every jail even when disabled.** Avoids on-demand process startup at apply time, but spends idle host memory and sockets per jail for unused brokers.
   - **Option C: Keep enabling a new host broker as restart-only.** Avoids pre-wiring the doorway, but keeps forcing full jail restarts whenever a new broker is enabled.

   <!-- vantage: question id=OQ-ZRL1 leaning="Option A: pre-wire one zero-authority loopback-TLS doorway and mounted endpoint directory at launch, and spawn host brokers on demand when approved via yolo config apply." -->

   _Leaning:_ Option A: pre-wire one zero-authority loopback-TLS doorway and mounted endpoint directory at launch, and spawn host brokers on demand when approved via `yolo config apply`.

   **Answer:**
   > _(empty: fill in when decided)_

2. 💬 **OQ-ZRL2: Should an in-jail agent be able to request a live config apply through the host approval doorbell?**

   Suppose an agent edits a workspace config setting or needs a newly added mount or broker while working inside the jail. Today the agent has to pause and ask you to switch to a host terminal and run `yolo config apply`, instead of popping up the same approval prompt you already use for GitHub and git writes.

   - **Option A: Let an in-jail agent trigger the host approval prompt showing the exact config diff.** Add a request command that rings the existing approval doorbell with the exact pending config diff, applying live only after you click or run approve on the host.
   - **Option B: Keep live apply strictly host-initiated.** Require the user to switch to a host terminal and run `yolo config apply` manually every time.

   <!-- vantage: question id=OQ-ZRL2 leaning="Option A: allow an in-jail agent to trigger the existing host approval doorbell with the exact pending config diff, applying live only after explicit host approval." -->

   _Leaning:_ Option A: allow an in-jail agent to trigger the existing host approval doorbell with the exact pending config diff, applying live only after explicit host approval.

   **Answer:**
   > _(empty: fill in when decided)_

3. 💬 **OQ-ZRL3: Should adding a whole new pack to a running jail stay restart-only once brokers, mounts, and tool inputs are live?**

   Suppose an agent needs a new host broker, mount, or MCP tool while a session is already running. Making host brokers, mounts, grants, and tool inputs work live covers almost every mid-session need, while swapping an entire pack tree inside a running container risks breaking binaries and hooks that booted earlier.

   - **Option A: Keep full pack-tree swaps restart-only, and make brokers, loopholes, mounts, grants, and session inputs live.** Preserve the running jail's immutable pack tree while allowing every runtime capability, mount, and broker to activate live.
   - **Option B: Support hot-staging and mounting a second pack tree into a running jail.** Allow `yolo pack add` to mutate a running jail's pack set without restart, at the cost of mixed pack versions inside one container.

   <!-- vantage: question id=OQ-ZRL3 leaning="Option A: keep full pack-tree swaps restart-only while making host brokers, loopholes, mounts, grants, and next-session tool inputs work live without a pack swap." -->

   _Leaning:_ Option A: keep full pack-tree swaps restart-only while making host brokers, loopholes, mounts, grants, and next-session tool inputs work live without a pack swap.

   **Answer:**
   > _(empty: fill in when decided)_

---

## 4. Decision Ledger

All `ZRL-D*` rows below are **designer's decisions** grounded in [the live-config-apply reference](../reference/live-config-apply.md) and [`attach-daemon-activation.md`](attach-daemon-activation.md); none is an owner ruling, and the owner may overturn any of them.

| ID | Decision | Rationale |
| :--- | :--- | :--- |
| <a id="ZRL-D1"></a>`ZRL-D1` | **Four-bucket `changetiming.go` audit** | Prevents keys from remaining `at next restart` by accident. |
| <a id="ZRL-D2"></a>`ZRL-D2` | **Pre-wired loopback-TLS doorway** | Enables on-demand host broker startup and endpoint publication without container restart. |
| <a id="ZRL-D3"></a>`ZRL-D3` | **Zero-authority doorway default** | Pre-wiring grants no host access; brokers stay off or deny-all until approved. |
| <a id="ZRL-D4"></a>`ZRL-D4` | **Single approval gate** | Live apply passes the same `ApproveConfigAndScope` check as fresh launch. |
| <a id="ZRL-D5"></a>`ZRL-D5` | **Honest per-setup capability reporting** | Every setup reports exact live vs. restart-only reasons in `drift` and `apply`. |
| <a id="ZRL-D6"></a>`ZRL-D6` | **Lock serialization and 30s deadline** | Prevents concurrent apply races and isolates failed live steps from active sessions. |
| <a id="ZRL-D7"></a>`ZRL-D7` | **Ship existing accepted live slices** | Integrates [`attach-daemon-activation.md`](./attach-daemon-activation.md), `LA-D7` effective briefing, and safe key promotions. |
| <a id="ZRL-D8"></a>`ZRL-D8` | **Observable done-state** | `yolo config drift --json`, `yolo config apply`, and `yolo check` verify doorway and live status. |
