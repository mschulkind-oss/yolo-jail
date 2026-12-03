---
title: "yolo as a toolbox — standalone Unix utilities that compose into the whole"
date: 2026-12-03
status: draft
stage: DESIGN
next: "Rule OQ-TB1..OQ-TB4, then pick the first subsystem to expose behind a clean standalone boundary"
tags: [architecture, composability, unix, brokers, agentcfg, skills, capture, approvals, toolbox]
summary: "Rather than keeping environment composition, credential brokers, skills/briefings maintenance, agent config capture, approval queues, and patched-tool builds fused inside one jail launcher, yolo can expose each as a focused, single-responsibility Unix utility with explicit file/protocol boundaries — while continuing to orchestrate all of them into the integrated `yolo` experience. Users can adopt any subset alongside SandVault, Safehouse, devcontainers, or bare host workflows, and yolo's own internal architecture becomes cleaner and easier to test."
---

# yolo as a toolbox — standalone Unix utilities that compose into the whole

**Status:** 2026-12-03. Initial design draft exploring the second half of the composable-ecosystem
direction: turning yolo's own subsystems into standalone Unix-style utilities that yolo still
orchestrates. Nothing built.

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
[`composable-sandbox-interface.md`](composable-sandbox-interface.md)).

**Cost.** Every boundary that becomes public requires versioning discipline, documentation, and
testing outside the full `yolo` launch path; premature repo splitting would add release and
dependency churn.

**Start at [§2](#2-the-toolbox-map-five-utilities-and-their-boundaries)** — the five boundaries and
what each owns.

**Needs your ruling:** [OQ-TB1](#OQ-TB1), [OQ-TB2](#OQ-TB2), [OQ-TB3](#OQ-TB3), [OQ-TB4](#OQ-TB4).

**Reads with:** [`composable-sandbox-interface.md`](composable-sandbox-interface.md) (the
companion design for delegating the confinement wall to an external sandbox like SandVault `sv2`),
[`what-yolo-is.md`](../reference/what-yolo-is.md) (charter and the existing leaf proof for
`internal/agentcfg`), and
[`loophole-transport.md`](../reference/loophole-transport.md) (the loopback-TLS + `.endpoint`
protocol that already decouples brokers from containers).

---

## 1. Verdict and principles

- **Decompose by contract first, by packaging second.** The hardest part of turning a monolith
  into a Unix toolbox is not splitting git repositories — it is defining the narrow data/protocol
  boundary between subsystems so each can run without the rest of the launcher. Start with clean
  standalone entry points (subcommands or companion binaries built from this repo) before deciding
  whether any tool deserves its own repository.
- **Keep `yolo` as the zero-friction orchestrator.** Users who want "one command, full batteries,
  jailed by default" keep `yolo -- claude` unchanged. The toolbox is *how* `yolo` is built
  underneath, not a manual assembly tax forced on ordinary users.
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
yolo-jail today:

| Utility | Single responsibility | Inputs | Outputs / Boundary | Already decoupled? |
| :--- | :--- | :--- | :--- | :--- |
| **1. Brokers + Approvals** (`loopholes`) | Run host-side credential brokers (`git`, `gh`, OAuth, AWS, MCP auth) and the one-off approval queue so untrusted processes never hold raw credentials. | Broker policy (scope, grants, approval mode), listen bind (`127.0.0.1:0`). | Read-only `.endpoint` dir + env vars + loopback port list; approval CLI/toast queue. | **Very close.** Transport is already cert-pinned loopback-TLS + `.endpoint` files (`loophole-transport.md`); needs a standalone host runner without `run.Run`. |
| **2. Agent Config & Capture** (`agentcfg`) | Compose layered agent config files (defaults, managed, host read-in, Lua hooks) and capture/diff/promote mid-session edits back into config. | Surface definitions, layer inputs, target home dir, capture store dir. | Rendered config files + capture overlay diffs. | **Leaf package today.** `internal/agentcfg` already has zero jail dependencies (`what-yolo-is.md`). Capture still leans on workspace/pack plumbing. |
| **3. Skills & Briefings** | Merge, budget-check, and distribute skills (`SKILL.md` trees) and agent briefings (`AGENTS.md`, `CLAUDE.md`, `copilot-instructions.md`) across multiple coding agents. | Skill sources (local dirs, git repos, built-ins), briefing fragments, target agent homes. | Merged skill directories + rendered briefing files per agent. | **Mostly decoupled.** Confined workspace-tree reader (`internal/jailcontent/workspaceskills.go`) is already isolated; target mapping currently lives in pack manifests. |
| **4. Patched-Tool Builder** | Fetch an upstream tool or extension, apply a personal patch branch/set, build/cache it reproducibly, and expose the resulting binary/dir. | Upstream ref + patch branch/repo spec + build recipe + cache dir. | Immutable content-addressed build output path + provenance disclosure. | **Clean seam.** Currently hosted in `yolo` only for convenience (e.g. `pi-fork`, patched pi extensions); has zero semantic dependency on jails or agents. |
| **5. Confinement Runner** | Enforce the OS boundary (container, Seatbelt, separate user, or delegated `sv2` / `safehouse`). | Workspace, home, ro/rw paths, env, loopback ports, argv. | Isolated child process + exit code. | Covered by [`composable-sandbox-interface.md`](composable-sandbox-interface.md). |

---

## 3. How the pieces compose (three concrete setups)

1. **Full `yolo` (unchanged default):** `yolo` orchestrates all five — builds patched tools,
   composes configs + skills/briefings, starts brokers + approvals, and enters its built-in
   container or Seatbelt wall.
2. **SandVault wall + yolo brokers + yolo skills ("3 from yolo, 2 from SandVault"):** A macOS user
   runs `sv2` for the Seatbelt + separate-user wall and `sv2`'s browser/agent setup, points yolo's
   standalone skills tool at their repos to sync `SKILL.md` trees, and wraps `sv2` with yolo's
   standalone broker runner so `git push` and `gh pr create` stay credential-free with approval
   prompts.
3. **Host-only config & skills ("zero sandbox"):** An engineer on a trusted machine uses just the
   skills/briefings distributor and agent-config capture (`diff` / `promote`) to keep Claude, Pi,
   Codex, and Copilot aligned across machines — without installing Podman, Nix, or SandVault.

---

## 4. Recommended extraction order

1. **First — Brokers + Approvals (highest standalone pull, lowest protocol risk).** Nothing else in
   the ecosystem offers credential-free loopback-TLS `git`/`gh` brokers with a one-off approval
   queue. Exposing a standalone runner directly unlocks Seam 2 of
   [`composable-sandbox-interface.md`](composable-sandbox-interface.md) and immediately benefits
   SandVault/Safehouse/devcontainer users.
2. **Second — Patched-Tool Builder (cleanest internal decoupling).** Moving fork/extension
   patching out of the launch pipeline removes non-confinement complexity from `internal/cli/run`
   and gives a clean standalone build-cache tool usable anywhere.
3. **Third — Skills & Briefings / Agent Config & Capture.** `internal/agentcfg` is already a leaf;
   exposing a pack-free CLI for distributing skills/briefings and capturing edits across agents
   turns yolo's host-management half into a standalone *chezmoi for coding agents*.

---

## 5. Risks and non-goals

| Risk | Mitigation |
| :--- | :--- |
| **Premature repo explosion:** splitting into 5 git repos multiplies CI, release, and vendor maintenance before the interfaces stabilize. | Keep all tools in this repository initially (either as top-level `yolo <tool>` surfaces or separate `cmd/` binaries in the same module) until a boundary is proven stable by external users. |
| **Two code paths drifting apart:** standalone CLI diverges from what `yolo -- <cmd>` actually executes. | [P1](#p1-orchestrator-eats-its-own-boundaries): `yolo`'s own launch path calls the exact same boundary/library or binary contract. |
| **Config fragmentation:** every standalone tool invents its own config file. | Standalone tools accept explicit flags/JSON or a single focused config section; `yolo` continues to own the unified `yolo-jail.toml` / pack resolution and passes resolved inputs down. |

### Non-goals

- Breaking up the repository into multiple GitHub repositories before standalone contracts are
  exercised in real use.
- Removing or weakening the integrated `yolo -- claude` single-command experience.
- Designing a universal plugin manager or cross-project orchestrator ahead of real adoption.

---

## 6. Open Questions

1. 💬 **OQ-TB1: Should standalone toolbox utilities ship as subcommands of `yolo`, separate binaries from this repo, or separate repositories?**

   A SandVault user wants to adopt yolo's credential-free `git`/`gh` brokers or its skills
   distributor without feeling like they installed a rival container jail. Shipping as `yolo
   brokers` / `yolo skills` reuses one binary and one release pipeline; shipping separate binaries
   from this repo (e.g. `yolo-broker`, `yolo-skills`) feels more Unix-native while keeping one
   codebase; separate repositories give true independence at the cost of multi-repo versioning.

   - **A — Subcommands of `yolo` first, with clean internal package boundaries.** Zero extra
     release/install surface; easiest to prove the contracts while keeping `yolo` orchestrating
     them directly.
   - **B — Separate binaries built from this repo (like `yolo-ps` / `yolo-cglimit`).** Clear Unix
     tool identity and independent CLI ergonomics, with single-repo CI and shared internal packages.
   - **C — Extract into separate repositories immediately.** Maximum independence for external
     contributors, but high CI/version-skew overhead before the interfaces settle.

   <!-- vantage: question id=OQ-TB1 leaning="A first (prove the contracts with zero release overhead), graduating specific tools to B or C once external users adopt them." -->

   _Leaning:_ A first (prove the contracts with zero release overhead), graduating specific tools to B or C once external users adopt them.

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 **OQ-TB2: Which subsystem should be the first standalone toolbox utility?**

   All four non-confinement subsystems (Brokers + Approvals, Skills & Briefings, Agent Config &
   Capture, Patched-Tool Builder) are plausible first cuts. Picking one focuses the prototype and
   avoids abstracting five interfaces before validating one.

   - **A — Brokers + Approvals.** Highest unique value for SandVault/Safehouse users (nobody else
     ships credential-free `git`/`gh` brokers with one-off approvals), and the `.endpoint`
     loopback-TLS transport already exists.
   - **B — Skills & Briefings.** Useful even with no sandbox at all (bare host users juggling
     Claude, Pi, Codex, and Copilot), and easy to demo in 30 seconds.
   - **C — Patched-Tool Builder.** Cleanest internal cut for decluttering `yolo`'s launch path,
     though narrower external audience than A or B.

   <!-- vantage: question id=OQ-TB2 leaning="A (Brokers + Approvals) — highest synergy with SandVault sv2 and directly proves the loopback-TLS boundary." -->

   _Leaning:_ A (Brokers + Approvals) — highest synergy with SandVault sv2 and directly proves the loopback-TLS boundary.

   **Answer:**
   > _(empty — fill in when decided)_

3. 💬 **OQ-TB3: Must every standalone utility work without a `yolo-jail.toml` or pack manifest?**

   Today, yolo's brokers, skills, briefings, and agent config surfaces are declared inside packs
   and selected via `yolo-jail.toml`. A standalone user coming from SandVault or a bare host may
   not want to learn yolo's pack format just to run a `git` broker or sync a folder of skills.

   - **A — Yes: every standalone utility accepts direct CLI flags / a minimal standalone config
     with no pack required.** Makes each tool genuinely self-contained and Unix-composable; `yolo`
     translates pack declarations into those same inputs.
   - **B — No: standalone utilities still read `yolo-jail.toml` and packs, just executing one
     subsystem.** Smaller implementation lift, but keeps packs as a mandatory entry barrier for
     external users.

   <!-- vantage: question id=OQ-TB3 leaning="A — if a standalone tool requires yolo's pack system, external users will treat it as yolo-only." -->

   _Leaning:_ A — if a standalone tool requires yolo's pack system, external users will treat it as yolo-only.

   **Answer:**
   > _(empty — fill in when decided)_

4. 💬 **OQ-TB4: Should the Patched-Tool Builder remain part of yolo's long-term scope, or be explicitly earmarked for extraction?**

   Building custom patched forks of `pi` and its extensions is valuable in day-to-day use, but as
   noted in the SandVault discussion, it lives in yolo mostly because yolo was a convenient home
   for it rather than because it is a confinement or agent-config concern.

   - **A — Earmark for extraction into a standalone build/patch utility that yolo invokes.** Keeps
     yolo's charter crisp (environment + confinement) while preserving the workflow.
   - **B — Keep as a first-class yolo pack capability.** Avoids splitting a workflow that tightly
     tracks agent packs and their mounted prefixes.

   <!-- vantage: question id=OQ-TB4 leaning="A — decoupling it cleans up yolo's launch pipeline even if it stays in this repo initially." -->

   _Leaning:_ A — decoupling it cleans up yolo's launch pipeline even if it stays in this repo initially.

   **Answer:**
   > _(empty — fill in when decided)_
