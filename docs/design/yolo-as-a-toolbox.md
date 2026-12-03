---
title: "yolo as a toolbox — standalone Unix utilities that compose into the whole"
date: 2026-12-03
status: accepted
stage: DECIDED
next: "Implement Slice 1 (S1.1–S1.5: brokercore/brokerscope state-dir & non-live binding, gitbroker/ghbroker PolicySource decoupling, yolo approve --state-dir, and yolo brokers serve|run) and verify end-to-end with an empty HOME and no container"
tags: [architecture, composability, unix, brokers, agentcfg, skills, capture, approvals, toolbox]
summary: "Rather than keeping environment composition, credential brokers, skills/briefings maintenance, agent config capture, approval queues, and patched-tool builds fused inside one jail launcher, yolo exposes each as a focused, single-responsibility Unix utility with explicit file/protocol boundaries — while continuing to orchestrate all of them into the integrated `yolo` experience. Audited against the 2026-12-03 tree and settled as designer decisions (TB-D1..TB-D6, reversible by the owner): standalone utilities ship as `yolo` subcommands first behind clean internal package boundaries, Brokers + Approvals is Slice 1, every standalone utility works without `yolo-jail.toml` or packs, and the Patched-Tool Builder is earmarked for extraction."
vantage:
  status-chip: true
---

# yolo as a toolbox — standalone Unix utilities that compose into the whole

**Status:** DECIDED, 2026-12-03. Audited against the 2026-12-03 tree; nothing built yet. All four
open questions ([OQ-TB1](#OQ-TB1)–[OQ-TB4](#OQ-TB4)) are settled as **designer decisions
(reversible by the owner)** ([TB-D1](#TB-D1)–[TB-D4](#TB-D4)) in the
[Decision ledger](#8-decision-ledger), alongside the Slice 1 contract decisions
([TB-D5](#TB-D5)–[TB-D6](#TB-D6)).

> **In short.** Everything inside yolo that isn't the confinement wall is a useful Unix tool on
> its own — credential brokers, skills and briefing distribution, agent config composition and
> capture, the approval queue, and patched-tool builds. Separating them behind explicit file and
> protocol boundaries lets users adopt any subset alongside SandVault or a bare host, while making
> yolo's own internals modular instead of monolithic.

**Why it matters.** Today, someone who wants yolo's credential-free `git`/`gh` brokers, or its
cross-agent skills and briefing distribution, or its config capture, has to adopt the entire
launcher, pack system, and container runtime — and inside the codebase, features that have nothing
to do with containers accumulate in `internal/cli/run` simply because it is the convenient host.

**The shape.** Five single-responsibility capabilities behind explicit CLI and filesystem/protocol
contracts, all still orchestrated by `yolo` as the integrated default experience: **Brokers +
Approvals**, **Agent Config & Capture**, **Skills & Briefings**, **Patched-Tool Builder**, and
**Confinement** (built-in or delegated per
[`composable-sandbox-interface.md`](composable-sandbox-interface.md)). Standalone tools ship as
`yolo` subcommands first ([TB-D1](#TB-D1)), starting with **Brokers + Approvals** ([TB-D2](#TB-D2)),
with zero requirement for `yolo-jail.toml` or packs ([TB-D3](#TB-D3)).

**Cost.** Every boundary that becomes public requires versioning discipline, documentation, and
testing outside the full `yolo` launch path; deferring separate binaries and repositories until
external adoption proves each contract avoids premature release and dependency churn ([TB-D1](#TB-D1)).

**Start at [§2](#2-the-toolbox-map-five-utilities-and-their-boundaries)** — the five boundaries
grounded in the current package graph, and [§4](#4-slice-1-standalone-brokers--approvals) for the
first concrete contract.

**Needs your ruling:** None. All four questions are settled as designer decisions (reversible by
the owner) in the [Decision ledger](#8-decision-ledger).

**Reads with:** [`composable-sandbox-interface.md`](composable-sandbox-interface.md) (the
companion design for delegating the confinement wall to an external sandbox like SandVault `sv2`),
[`what-yolo-is.md`](../reference/what-yolo-is.md) (charter and the existing leaf proof for
`internal/agentcfg`), [`loophole-transport.md`](../reference/loophole-transport.md) (the
loopback-TLS + `.endpoint` protocol that already decouples brokers from containers),
[`git-broker.md`](../reference/git-broker.md) (the `git-broker` protocol and scope file), and
[`patched-forks.md`](../reference/patched-forks.md) (the patch-series and patch-branch machinery
in `internal/packsrc`).

---

## 1. Verdict and principles

- **Decompose by contract first, by packaging second ([TB-D1](#TB-D1)).** The hardest part of
  turning a monolith into a Unix toolbox is not splitting git repositories — it is defining the
  narrow data/protocol boundary between subsystems so each can run without the rest of the
  launcher. Ship standalone entry points as `yolo` subcommands backed by decoupled internal
  packages first; graduate a tool to its own `cmd/` binary or repository only once external
  adoption justifies the release and version-skew cost.
- **Keep `yolo` as the zero-friction orchestrator.** Users who want "one command, full batteries,
  jailed by default" keep `yolo -- claude` unchanged. The toolbox is *how* `yolo` is built
  underneath, not a manual assembly tax forced on ordinary users.
- **No pack or `yolo-jail.toml` tax on standalone callers ([TB-D3](#TB-D3)).** Every standalone
  utility accepts direct CLI flags or a minimal self-contained spec file. `yolo`'s orchestrator
  translates resolved packs and `yolo-jail.toml` into those same inputs.
- **Pair naturally with external sandboxes.** Together with
  [`composable-sandbox-interface.md`](composable-sandbox-interface.md), a user can combine
  SandVault `sv2` for the macOS wall with just yolo's brokers + approval queue, or use yolo's
  skills/briefings tool on a bare host with no sandbox at all.

### Principles

<a id="p1-orchestrator-eats-its-own-boundaries"></a>**P1. The orchestrator uses the same
boundaries.** `yolo` itself invokes each subsystem through the same contract external callers use
(no secret internal fast-path that lets the public boundary rot).

<a id="p2-no-hidden-global-state"></a>**P2. Explicit state paths, zero ambient coupling.** Every
standalone tool takes its inputs and state directory explicitly (with sensible defaults) and never
requires a `.yolo/` workspace tree, a pack tree, or a running container unless its own job needs
one.

<a id="p3-composable-by-files-and-stdio"></a>**P3. Compose through files, directories, and
stdio.** Tools communicate via durable artifacts that any shell script or outer sandbox can
inspect and wire together: `.endpoint` directories, rendered config trees, skill target dirs,
built binary prefixes, and JSON status on stdout.

<a id="p4-extract-by-demand-not-symmetry"></a>**P4. Extract in order of real standalone value.**
Do not extract all five at once. Sequence by where standalone demand and internal architectural
payoff are highest, starting with the subsystems that are already closest to leaf packages.

---

## 2. The toolbox map: five utilities and their boundaries

Each row below is a coherent single-responsibility tool that already exists *implicitly* inside
yolo-jail today. The coupling notes reflect the 2026-12-03 Go import graph (`go list` over
`internal/`):

| Utility | Single responsibility | Inputs | Outputs / Boundary | Measured decoupling (2026-12-03 tree) |
| :--- | :--- | :--- | :--- | :--- |
| **1. Brokers + Approvals** (`yolo brokers`, `yolo approve`) | Run host-side credential brokers (`git-broker`, `github-broker`, and later OAuth/AWS/MCP) and the one-off approval queue so untrusted processes never hold raw credentials. | Self-contained scope file (`internal/brokerscope` schema) or CLI flags, listen bind (`127.0.0.1:0`), state dir. | Read-only `.endpoint` dir + `YOLO_SERVICE_*_ENDPOINT` env vars + loopback port list (JSON on stdout); approval CLI/web queue. | **Very close.** `internal/svcendpoint` is a stdlib-only leaf; `internal/approvalqueue` is self-contained (zero `internal/config`, `internal/paths`, or `internal/pack*` imports); `gitbroker`/`ghbroker` already run as self-exec daemons via `--socket` + `--scope-file` and their clients (`yolo git-remote`, `yolo gh`) dial purely from env. Remaining `internal/config` and hardcoded `paths.BrokerDir()` coupling is concentrated in `brokercore`/`brokerscope` binding, `gitbroker`/`ghbroker` live-scope reads and refusal strings, and `internal/cli/approvesources.go` pack-selection gating ([TB-D6](#TB-D6)). |
| **2. Agent Config & Capture** (`agentcfg`, `capture`) | Compose layered agent config files (defaults, managed, host read-in, Lua hooks) and capture/diff/promote mid-session edits back into config. | Surface definitions, layer inputs, target home dir, capture store dir. | Rendered config files + capture overlay diffs. | **Leaf packages today.** `internal/agentcfg` imports only its own subpackages + `arraymerge`/`jsonptr`/`jsonx` (`what-yolo-is.md`); `internal/capture` imports zero `internal/config` or `internal/pack*` packages (only `paths`, `pidlock`, `treedigest`, `updatehint`). |
| **3. Skills & Briefings** | Merge, budget-check, and distribute skills (`SKILL.md` trees) and agent briefings (`AGENTS.md`, `CLAUDE.md`, `copilot-instructions.md`) across multiple coding agents. | Skill sources (local dirs, git repos, built-ins), briefing fragments, target agent homes. | Merged skill directories + rendered briefing files per agent. | **Coupled to packs today.** The confined workspace-tree reader (`internal/jailcontent/workspaceskills.go`) is isolated in its read mechanics, but `internal/hostskills` and `internal/jailcontent` currently import `internal/config`, `internal/packdecl`, `internal/packload`, `internal/render`, and `internal/setup`. |
| **4. Patched-Tool Builder** | Fetch an upstream tool or extension, apply a patch series or patch branch (`git merge-tree --write-tree`), build/cache it reproducibly, and expose the resulting binary/dir. | Upstream ref + patch series/branch spec + build recipe + cache dir. | Immutable content-addressed build output path + provenance disclosure. | **Clean seam, earmarked for extraction ([TB-D4](#TB-D4)).** `internal/packsrc` imports zero `internal/config` or `internal/cli/run`; `internal/pluginpack` is a stdlib-only leaf; `internal/tapprograms` imports only `internal/packdecl` and `internal/paths`. |
| **5. Confinement Runner** | Enforce the OS boundary (container, Seatbelt, separate user, or delegated `sv2` / `safehouse`). | Workspace, home, ro/rw paths, env, loopback ports, argv. | Isolated child process + exit code. | Covered by [`composable-sandbox-interface.md`](composable-sandbox-interface.md). |

---

## 3. How the pieces compose (three concrete setups)

1. **Full `yolo` (unchanged default):** `yolo` orchestrates all five — builds patched tools,
   composes configs + skills/briefings, starts brokers + approvals, and enters its built-in
   container or Seatbelt wall.
2. **SandVault wall + yolo brokers + yolo skills ("3 from yolo, 2 from SandVault"):** A macOS user
   runs `sv2` for the Seatbelt + separate-user wall and `sv2`'s browser/agent setup, points yolo's
   standalone skills tool at their repos to sync `SKILL.md` trees, and wraps `sv2` with
   `yolo brokers run` / `yolo brokers serve` so `git push` and `gh pr create` stay credential-free
   with approval prompts.
3. **Host-only config & skills ("zero sandbox"):** An engineer on a trusted machine uses just the
   skills/briefings distributor and agent-config capture (`diff` / `promote`) to keep Claude, Pi,
   Codex, and Copilot aligned across machines — without installing Podman, Nix, or SandVault.

---

## 4. Slice 1: Standalone Brokers + Approvals

Brokers + Approvals is Slice 1 ([TB-D2](#TB-D2)). It ships under `yolo brokers` ([TB-D1](#TB-D1))
with no `yolo-jail.toml` or pack manifest required ([TB-D3](#TB-D3)), starting with `git-broker`
and `github-broker` — the two brokers that pair with `yolo approve` and carry the highest unique
value for external sandboxes.

### 4.1 CLI and artifact contract ([TB-D5](#TB-D5))

Two subcommands cover both long-lived orchestrators (SandVault, devcontainers, scripts) and
single-command wrappers:

- **`yolo brokers serve --dir <endpoint-dir> [--only git,github] [--workspace <dir>] [--scope <file>] [--remote <url>...] [--repo <owner/name>...] [--grant <spec>...] [--state-dir <dir>] [--advertise-host <host>] [--json]`**
  1. Validates inputs and builds a self-contained scope file (`internal/brokerscope` format,
     `LiveScope: false`) when `--scope` is not supplied directly.
  2. Starts each requested broker daemon (`yolo internal daemon git-broker|github-broker --socket
     <unix-sock> --scope-file <scope-file> --state-dir <state-dir>`) behind
     `svcendpoint.ServeFrontWithOptions`, writing each cert-pinned `.endpoint` file atomically
     (`0600`) into `<endpoint-dir>`.
  3. Emits one readiness record on stdout (JSON when `--json` is set; key=value summary otherwise)
     naming each broker's `.endpoint` path, its client env var (`YOLO_SERVICE_GIT_BROKER_ENDPOINT`,
     `YOLO_SERVICE_GITHUB_BROKER_ENDPOINT`), its bound `127.0.0.1:<port>`, and the `--state-dir`
     for `yolo approve`.
  4. Blocks until SIGINT/SIGTERM, then tears down fronts, broker daemons, sockets, and `.endpoint`
     files cleanly.

- **`yolo brokers run [serve flags] -- <cmd> [args...]`**
  Convenience wrapper over `serve`: creates a private temporary endpoint dir, injects the
  `YOLO_SERVICE_*_ENDPOINT` env vars into `<cmd>` (without copying host credentials or requiring a
  container), forwards stdio and signals, returns `<cmd>`'s exit code, and tears down on exit.

### 4.2 Client side and approvals

- **In-sandbox clients require zero changes.** `yolo git-remote` (`internal/cli/gitremote.go`,
  reading `gitremote.EndpointEnv`) and `yolo gh` (`internal/cli/gh.go`, reading
  `ghbroker.EndpointEnv`) already bypass yolo's front-door banner/flag parsing (`internal/cli/cli.go`)
  and dial over `svcendpoint.Dial`. Any external sandbox needs only:
  1. Read-only access to `<endpoint-dir>` (and cross-UID readability when running under a separate
     sandbox account, matching `macosuser.EndpointGrantCommands`).
  2. `YOLO_SERVICE_GIT_BROKER_ENDPOINT` / `YOLO_SERVICE_GITHUB_BROKER_ENDPOINT` in the child env
     (plus git's `url.yolo::.insteadOf` rewrite for `git-broker`, emitted by `yolo brokers serve --json`).
  3. Loopback TCP reachability to the advertised `127.0.0.1:<port>` listeners.
  4. `yolo` on `PATH` (or thin `gh` / `git-remote-yolo` shims pointing at it).
- **Approvals travel intact once `--state-dir` is wired.** `internal/approvalqueue` already has
  zero dependency on `internal/config` or containers, and `internal/brokerstore` has zero
  dependency on `internal/config` or `internal/paths`. Today, however, `yolo approve`
  (`internal/cli/approve.go`, `internal/cli/approvesources.go`) has no `--state-dir` flag and
  `approvalStores()` calls `config.UserScopeSelectedPacksWithNotes()`, treating `git`/`github`
  stores as deny-only unless the user's `yolo-jail.toml` selects the shipped `git`/`github` packs.
  Slice 1 adds `--state-dir <dir>` to `yolo approve` (opening standalone `git`/`github` stores
  under `<dir>` with direct core authority and no pack-selection lookup, while keeping the default
  jailed path unchanged).

### 4.3 Required decoupling in `brokercore`, `brokerscope`, `gitbroker`, `ghbroker`, and `approve` ([TB-D6](#TB-D6))

Auditing the 2026-12-03 tree shows both brokers already execute from `--scope-file` (`brokerscope`)
and `brokerstore`, with four concrete remaining couplings to `internal/config` and `paths.BrokerDir()`:

1. **`internal/brokercore` and `internal/brokerscope`:**
   - `brokercore.Daemon.Main` (`internal/brokercore/daemon.go`) currently accepts only `--socket`,
     `--scope-file`, and `--self-check`, hardcodes `paths.BrokerSourceDir(d.Source)` as its `Chdir`
     target, and unconditionally calls `config.EnableMissingPackFetch(os.Stderr)` and
     `config.OnRequest()` (reading ambient `yolo-jail.toml`).
   - `brokercore.BindLease` (`internal/brokercore/authority.go`) hardcodes
     `path == paths.BrokerScopeFile(source, sf.LaunchID)` and writes `.lifetime-<start>` under
     `paths.BrokerSourceDir(source)`; `brokercore.RunRoot` (`internal/brokercore/rundir.go`)
     likewise hardcodes `paths.BrokerSourceDir(source)`.
   - `brokerscope.Write`, `brokerscope.ReadFile`, `brokerscope.BindBroker`, `brokerscope.Sweep`,
     and `brokerscope.ValidateCurrent` / `ValidateCurrentWithMatcher` (`internal/brokerscope/file.go`,
     along with `policy.go`, `live.go`, `consumer.go`, and `delivered.go`) all hardcode
     `paths.BrokerDir()`, `paths.BrokerSourceDir(...)`, and `paths.BrokerScopeFile(...)` (rejecting
     any scope path outside `paths.BrokerDir()`), and `brokerscope.BindBroker` unconditionally sets
     `f.LiveScope = true`, which would force standalone brokers onto the live-config path.
   - `gitbroker.newBroker` and `ghbroker.newBroker` hardcode `paths.BrokerSourceDir(Source)` and
     `paths.BrokerAuditLog()` instead of taking an injected store/audit root; `gitbroker` also
     hardcodes `paths.BrokerSourceDir(Source)` as the `credential-*` temp-dir parent for HTTPS
     operations (`internal/gitbroker/https.go`) and as the host `ssh` working directory
     (`internal/gitbroker/broker.go`, `internal/gitbroker/access_push.go`).
2. **Live policy reads in `internal/gitbroker` and `internal/ghbroker`:**
   - `config.UserScopeConfigWithSources`, `config.BrokeredGrantKindsWithNotes`,
     `config.BrokeredGrantKindsForRepo`, `config.CurrentBrokeredSets`,
     `config.NativeFetchPolicyRules`, `config.PolicyModelApproved`, and `config.UserConfigFile`
     are needed only when a jailed launch's `LiveScope` is enabled so user-config edits take effect
     without relaunching.
3. **Refusal advice strings in `internal/gitbroker`, `internal/ghbroker`, and `internal/cli/approve.go`:**
   - `config.BrokerNoReadRefusal`, `ghbroker`'s `[repos.<alias>]` / `yolo check --no-build` refusal
     (`internal/ghbroker/scope.go`), and `approveFailure`'s `paths.BrokerDir()` /
     `paths.UserConfigDisplayPath()` hints name `yolo allow` / `yolo config` / `yolo-jail.toml`
     verbs or the default host store path that do not apply to standalone runs.
4. **Pack-selection authority gate and hardcoded approval-store paths (`internal/cli/approve.go`, `internal/cli/approvesources.go`, `internal/brokercore/timed.go`, `internal/gitbroker/approvalauthority.go`, `internal/ghbroker/approvalstore.go`):**
   - `approvalStores()` requires `config.UserScopeSelectedPacksWithNotes()` to select the shipped
     `git`/`github` packs before granting approval authority.
   - `storeConfigBranches` (`internal/cli/approve.go`) compares `s.Dir` against
     `paths.BrokerSourceDir(gitbroker.Source)` and calls `brokerscope.EveryLiveFile(ctx, source)`,
     which hardcodes `paths.BrokerSourceDir(source)`.
   - `gitbroker.ApprovalStore()` and `ghbroker.ApprovalStore()` hardcode
     `paths.BrokerSourceDir(Source)`, `paths.BrokerAuditLog()`, `ApprovalAuthority` (which
     hardcodes `paths.BrokerScopeFile(Source, q.LaunchID)` and live-config revalidation), and
     `approvalTimedLimit` → `brokercore.SelectedTimedLimit` (`internal/brokercore/timed.go`), which
     also calls `config.UserScopeSelectedPacksWithNotes()` and rejects `--for` approvals when no
     `yolo-jail.toml` selects the pack.

Before Slice 1 ships, extract a narrow `PolicySource` / `RefusalFormatter` + state-dir seam injected
at daemon startup:

- **Jailed launches (`LiveScope: true`, default state dir):** inject the existing
  `internal/config`-backed adapter and `paths.BrokerDir()` paths (behavior unchanged).
- **Standalone runs (`LiveScope: false`, explicit `--state-dir`):** skip
  `config.EnableMissingPackFetch` and ambient `config.OnRequest()`, resolve scope/lease/run/store/audit
  paths under `--state-dir`, preserve `LiveScope: false` in `brokerscope.BindBroker`, inject a
  static scope-file-only `PolicySource` and standalone refusal formatter naming `--grant` /
  `--scope`, and open `yolo approve --state-dir <dir>` via state-dir-scoped `ApprovalStoreIn(dir)`
  constructors with direct core authority for `git`/`github` and `brokerstore.RoleTimedLimit` /
  `q.Policy.MaxWindow` bounds instead of `brokercore.SelectedTimedLimit`.
- **`internal/cli/run/loopholesruntime.go` and `yolo brokers`** share the same host-daemon +
  `svcendpoint.ServeFrontWithOptions` lifecycle helper ([P1](#p1-orchestrator-eats-its-own-boundaries)),
  guaranteeing that the standalone runner and the full jail launcher cannot drift apart.

### 4.4 Slice 1 implementation plan and verification

Slice 1 lands in five small, independently testable steps:

| Step | Scope | Key files | Verification |
| :--- | :--- | :--- | :--- |
| **S1.1** | Configurable `--state-dir` and static-scope binding in `brokerscope` / `brokercore` | `internal/brokerscope/{file,live,policy,consumer,delivered}.go`, `internal/brokercore/{daemon,authority,rundir}.go` | Unit tests verifying scope write/read/validate and `BindLease` under a temp `--state-dir`, `LiveScope: false` preserved across `BindBroker`, and zero `config.OnRequest()` / pack-fetch side effects in standalone mode. |
| **S1.2** | `PolicySource` / `RefusalFormatter` and store-dir injection in `gitbroker` / `ghbroker` | `internal/gitbroker/{broker,https,policy,fetchpolicy,menu,approvalauthority,access_push}.go`, `internal/ghbroker/{daemon,authority,factpolicy,workingset,scope}.go` | Unit tests running both brokers with `LiveScope: false`, an explicit `--state-dir`, and an empty `HOME` (no `yolo-jail.toml`), asserting static grants apply, HTTPS/SSH helpers stay under `--state-dir`, and refusals name `--grant`/`--scope` instead of `yolo-jail.toml`. |
| **S1.3** | `yolo approve --state-dir <dir>` standalone store mode and state-dir `ApprovalStoreIn` | `internal/cli/approve.go`, `internal/cli/approvesources.go`, `internal/brokercore/timed.go`, `internal/gitbroker/approvalauthority.go`, `internal/ghbroker/approvalstore.go` | Unit tests filing a `git` push request and a `github` write request into a temp `--state-dir` with an empty `HOME` (no selected packs), then listing, approving (`Allow once` and `--for`), denying, and revoking via `yolo approve --state-dir <dir>`. |
| **S1.4** | Shared front-lifecycle helper + `yolo brokers serve` / `yolo brokers run` | `internal/cli/run/loopholesruntime.go`, `internal/cli/brokers.go`, `internal/cli/dispatch.go`, `internal/cli/help.go` | Unit tests covering JSON readiness output, `YOLO_SERVICE_*_ENDPOINT` injection, `url.yolo::.insteadOf` output, signal handling, and clean teardown (endpoints, sockets, temp dir removed; no `TMPDIR` leaks under `scripts/tmp-leak-gate.py`). |
| **S1.5** | End-to-end brokered `git` / `gh` run without `yolo-jail.toml` or a container | `internal/cli/brokers_test.go` | In-process E2E test with empty `HOME` and temp `--state-dir`: `yolo brokers run --only git,github --state-dir <dir> -- <cmd>` executes a brokered git fetch, files a pending push request, approves it via `yolo approve --state-dir <dir> <id>`, completes the push, and verifies clean exit and teardown. |

---

## 5. Extraction sequence and graduation criteria

1. **Slice 1 — Brokers + Approvals (`yolo brokers`, [TB-D2](#TB-D2)).** Highest unique ecosystem
   value, lowest protocol risk, directly unlocks Seam 2 of
   [`composable-sandbox-interface.md`](composable-sandbox-interface.md).
2. **Slice 2 — Patched-Tool Builder (`yolo patch-build` or equivalent, [TB-D4](#TB-D4)).**
   `internal/packsrc` and `internal/pluginpack` are already free of `internal/config` and
   `internal/cli/run`. Exposing a standalone build-cache subcommand removes non-confinement
   complexity from the launch pipeline and prepares it for eventual extraction into its own binary
   or repository.
3. **Slice 3 — Skills & Briefings and Agent Config & Capture.** `internal/agentcfg` and
   `internal/capture` are already leaf-level; decoupling `internal/hostskills` and
   `internal/jailcontent` from `internal/packdecl`/`internal/config` via a plain target-mapping
   struct turns yolo's host-management half into a standalone *chezmoi for coding agents*.

**Graduation criteria ([TB-D1](#TB-D1)).** A `yolo <tool>` subcommand graduates to a separate
`cmd/yolo-<tool>` binary (added to `flake.nix`'s `shippedBinaries` and
`scripts/stage-source-bundle.sh`'s `SHIPPED_BINARIES`) only when external users request installing
it without the full `yolo` CLI, and to a separate repository only after its CLI/file contract has
survived real external consumers without breaking changes.

---

## 6. Risks and non-goals

| Risk | Mitigation |
| :--- | :--- |
| **Premature repo explosion:** splitting into 5 git repos multiplies CI, release, and vendor maintenance before interfaces stabilize. | [TB-D1](#TB-D1): ship as `yolo` subcommands first behind clean internal package boundaries; graduate only on proven external demand. |
| **Two code paths drifting apart:** standalone `yolo brokers` diverges from what `yolo -- <cmd>` executes. | [P1](#p1-orchestrator-eats-its-own-boundaries): `internal/cli/run/loopholesruntime.go` and `yolo brokers` share the same broker-fronting lifecycle helper. |
| **Hidden `internal/config` assumptions in brokers:** a standalone broker silently reads `~/.config/yolo-jail/config.toml` or prints `yolo config` advice that makes no sense to a non-yolo caller. | [TB-D6](#TB-D6): inject a static scope-file-only `PolicySource` and standalone refusal formatter when `LiveScope` is false, and pin with a unit test running `gitbroker`/`ghbroker` with an empty `HOME`. |
| **Config fragmentation:** every standalone tool invents its own config file. | [TB-D3](#TB-D3): standalone tools accept explicit flags or a single focused JSON/TOML spec; `yolo` continues to own unified `yolo-jail.toml` / pack resolution and passes resolved inputs down. |

### Non-goals

- Breaking up the repository into multiple GitHub repositories before standalone contracts are
  exercised in real use.
- Removing or weakening the integrated `yolo -- claude` single-command experience.
- Designing a universal plugin manager or cross-project orchestrator ahead of real adoption.
- Rewriting `svcendpoint`'s loopback-TLS wire protocol or adding an unauthenticated TCP mode.

---

## 7. Open Questions

None. All four filed questions ([OQ-TB1](#OQ-TB1)–[OQ-TB4](#OQ-TB4)) are settled as designer
decisions (reversible by the owner) in the [Decision ledger](#8-decision-ledger).

---

## 8. Decision ledger

Decisions `TB-D1`–`TB-D6` were settled on 2026-12-03 as **designer decisions (reversible by the
owner)** — none is an owner ruling, and the owner may overturn any of them before or after
implementation.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="TB-D1"></a><a id="OQ-TB1"></a>TB-D1 ([OQ-TB1](#OQ-TB1)) | *Designer decision (reversible by the owner).* **Option A: ship standalone toolbox utilities as `yolo` subcommands first behind clean internal package boundaries, graduating specific tools to separate `cmd/` binaries or repositories only after external adoption stabilizes their contracts.** Adding top-level binaries up front multiplies `flake.nix` (`shippedBinaries`), `scripts/stage-source-bundle.sh` (`SHIPPED_BINARIES`), and release-pipeline surface before the boundary is proven, whereas `yolo` already exposes standalone host/client subcommands (`yolo approve`, `yolo capture`, `yolo git-remote`, `yolo gh`). Rejected alternatives: **B (separate `cmd/` binaries immediately)** (adds packaging/release churn before contracts settle); **C (separate repositories immediately)** (adds multi-repo CI and version-skew overhead before external consumers exist). | 2026-12-03 | [§1](#1-verdict-and-principles), [§5](#5-extraction-sequence-and-graduation-criteria) | — (unbuilt) |
| <a id="TB-D2"></a><a id="OQ-TB2"></a>TB-D2 ([OQ-TB2](#OQ-TB2)) | *Designer decision (reversible by the owner).* **Option A: Brokers + Approvals (`yolo brokers`, starting with `git-broker` and `github-broker`) is Slice 1.** `internal/svcendpoint` (stdlib-only) and `internal/approvalqueue` (self-contained) are already decoupled, `gitbroker`/`ghbroker` already run via `--socket` + `--scope-file`, their clients (`yolo git-remote`, `yolo gh`) already dial purely from env, and this slice directly unlocks Seam 2 of [`composable-sandbox-interface.md`](composable-sandbox-interface.md) with the highest unique ecosystem pull. Rejected alternatives: **B (Skills & Briefings first)** (`internal/hostskills` and `internal/jailcontent` currently have deeper coupling to `internal/config`, `internal/packdecl`, `internal/packload`, `internal/render`, and `internal/setup`); **C (Patched-Tool Builder first)** (clean seam, but narrower external audience than credential-free git/GitHub brokers; sequenced as Slice 2). | 2026-12-03 | [§2](#2-the-toolbox-map-five-utilities-and-their-boundaries), [§4](#4-slice-1-standalone-brokers--approvals), [§5](#5-extraction-sequence-and-graduation-criteria) | — (unbuilt) |
| <a id="TB-D3"></a><a id="OQ-TB3"></a>TB-D3 ([OQ-TB3](#OQ-TB3)) | *Designer decision (reversible by the owner).* **Option A: every standalone toolbox utility must work without a `yolo-jail.toml` or pack manifest, accepting direct CLI flags or a minimal self-contained spec file.** Requiring yolo's pack system violates [P2](#p2-no-hidden-global-state) and keeps external SandVault/Safehouse/bare-host users from adopting individual tools; `yolo`'s orchestrator translates resolved pack + config declarations into those same inputs ([P1](#p1-orchestrator-eats-its-own-boundaries)). Rejected alternative: **B (require `yolo-jail.toml` and packs)** (smaller initial lift, but preserves packs as an adoption barrier that makes the tools yolo-only in practice). | 2026-12-03 | [§1](#1-verdict-and-principles), [§4.1](#41-cli-and-artifact-contract-tb-d5) | — (unbuilt) |
| <a id="TB-D4"></a><a id="OQ-TB4"></a>TB-D4 ([OQ-TB4](#OQ-TB4)) | *Designer decision (reversible by the owner).* **Option A: earmark the Patched-Tool Builder (`internal/packsrc`, `internal/pluginpack`, `internal/tapprograms`) for extraction behind a standalone build-cache boundary that `yolo` invokes (Slice 2).** Its Go packages already have zero dependency on `internal/cli/run` or `internal/config`, and decoupling it keeps yolo's charter focused on environment description and confinement while preserving the patched-fork workflow. Rejected alternative: **B (keep permanently fused as a pack-only capability)** (leaves non-confinement build/patch orchestration entangled with the launch pipeline). | 2026-12-03 | [§2](#2-the-toolbox-map-five-utilities-and-their-boundaries), [§5](#5-extraction-sequence-and-graduation-criteria) | — (unbuilt) |
| <a id="TB-D5"></a>TB-D5 | *Designer decision (reversible by the owner).* Slice 1 exposes `yolo brokers serve` (writes `.endpoint` files into `--dir`, prints a JSON readiness record with env vars and loopback ports, exits cleanly on signal) and `yolo brokers run -- <cmd>` (temp endpoint dir + env injection + teardown), reusing `svcendpoint.ServeFrontWithOptions` and `brokerscope` unchanged on the wire while adding `--state-dir` to `brokercore.Daemon` and `yolo approve`. | 2026-12-03 | [§4.1](#41-cli-and-artifact-contract-tb-d5), [§4.2](#42-client-side-and-approvals), [§4.4](#44-slice-1-implementation-plan-and-verification) | — (unbuilt) |
| <a id="TB-D6"></a>TB-D6 | *Designer decision (reversible by the owner).* Extract a `PolicySource` / `RefusalFormatter` and `--state-dir` seam across `internal/brokercore`, `internal/brokerscope`, `internal/gitbroker`, `internal/ghbroker`, and `internal/cli/approvesources.go` so `internal/config` and `paths.BrokerDir()` are consulted only on jailed (`LiveScope: true`) launches; standalone runs (`LiveScope: false`, explicit `--state-dir`) evaluate strictly from the passed scope file and never read ambient `yolo-jail.toml` or pack selection. | 2026-12-03 | [§4.3](#43-required-decoupling-in-brokercore-brokerscope-gitbroker-ghbroker-and-approve-tb-d6), [§4.4](#44-slice-1-implementation-plan-and-verification), [§6](#6-risks-and-non-goals) | — (unbuilt) |
