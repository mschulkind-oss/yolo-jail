---
title: "Host-wrapped launches and unrelated host-floor installs and rebuilds"
date: 2026-12-18
status: draft
stage: DESIGN
next: "Owner ruling on OQ-FW1 (superseding or narrowing HNR-D1; overlaps OQ-JHL1)"
tags: [host, host-floor, readiness, jit, wrappers, design]
summary: "Evaluates stopping unrelated `yolo host -- <cmd>` (and host-wrapped) launches from waiting on other selected packs' host-floor installs, rebuilds, or advances against standing owner ruling `HNR-D1` and open question `OQ-JHL1`."
design-audit:
  content-sha256: "aca4adbe4e9c549a3c7e4e16930a047ebe920249cb992d5e5cc83d4df9260d2f"
  open-oqs:
    - OQ-FW1
---

# Host-wrapped launches and unrelated host-floor installs and rebuilds

**Status:** 2026-12-18. Draft proposal prompted by a consumer bug report; nothing built beyond the existing patched-fork no-advance path. Verified against `757bd6765`.

> **In short.** Today a host-wrapped call to an unrelated tool still runs `hostReadinessAct` across every other selected pack's non-fork floor programs before exec, waiting on their installs, captures, or refreshes. Stopping that wait collides directly with standing owner ruling [`HNR-D1`](../reference/host-agent-environment.md#HNR-D1) (*"host should act just like a jail"*) and overlaps the open question [`OQ-JHL1`](jit-host-launches.md#OQ-JHL1).

**Why it matters.** Invoking a fast host-wrapped utility (such as `flapboard`) should not stall behind a slow install, capture, or rebuild of an unrelated agent (such as `pi`) that this launch is not running.

**Cost.** Narrowing `hostReadinessAct` supersedes [`HNR-D1`](../reference/host-agent-environment.md#HNR-D1) and means another pack's CLI is not pre-installed into `host-floor/bin` until that program (or an agent whose MCP server needs it) is launched.

**Needs your ruling:** [OQ-FW1](#OQ-FW1) (overlaps [OQ-JHL1](jit-host-launches.md#OQ-JHL1)).

**Reads with:** [`host-agent-environment.md`](../reference/host-agent-environment.md) (standing rulings [`HNR-D1`](../reference/host-agent-environment.md#HNR-D1)–[`HNR-D7`](../reference/host-agent-environment.md#HNR-D7) and [`HE-D14`](../reference/host-agent-environment.md#he-d14)), [`jit-host-launches.md`](jit-host-launches.md) (open question [`OQ-JHL1`](jit-host-launches.md#OQ-JHL1)), [`host-floor-update-cadence.md`](../reference/host-floor-update-cadence.md) (per-start floor checks), [`private-tap-programs.md`](../reference/private-tap-programs.md) (host-notch Homebrew tap programs, `PT-D14`).

---

## 1. The problem and the collision with `HNR-D1`

Every host wrapper written by `internal/hostwrap` is a three-line `exec` into `yolo host -- <program> "$@"` ([`HE-D14`](../reference/host-agent-environment.md#he-d14)). In `hostExec` (`internal/cli/host.go`), `hostReadinessAct` (`internal/cli/hostreadiness.go`) runs before `resolveHostLaunchTarget` resolves and execs `cmd0`.

Audited against `757bd6765`, `hostReadinessAct` skips `cmd0` itself ([`HNR-D5`](../reference/host-agent-environment.md#HNR-D5)) and programs outside the floor (`Floor.OutsideTheFloor`, [`HNR-D4`](../reference/host-agent-environment.md#HNR-D4)), then handles every remaining program declared by any user-scope selected pack in three groups:

| Group in `hostReadinessAct` | Current behavior for an unrelated `cmd0` | Blocking impact |
| :--- | :--- | :--- |
| `packdecl.InstallKindBrew` (`brewTap`) | Checks `hostBrewTapLookPath` and runs `InstallHost` serially when absent (`PT-D14`). | Blocks unrelated launches when a missing tap formula is installed. |
| `packdecl.InstallKindSource` (`patched`) | When `!hostProvidedByLaunchedFork(progs, cmd0, p)`, runs `quiet.Ensure` with `Floor.NoAdvance` set (`TestHostUnrelatedLaunchDoesNotAdvanceAnotherForksFloor`), converting a standing patch failure into one warning line (`hostUnrelatedPatchWarning`). | Does not rebuild or advance another fork, though it still inspects the fork's standing state. |
| `"npm"` and `"native"` (`todo`) | Calls `Floor.Ensure` (`internal/hostfloor/ensure.go`) synchronously when one program is active, or in a joined `sync.WaitGroup` bounded by `hostReadinessConcurrency = 3` when multiple are active. | Blocks the unrelated launch until every other program's first install, capture, lock wait, or evergreen refresh completes (or refuses the launch). |

The consumer request asks to make a host-wrapped tool call ensure only its own program's floor and stop starting or joining any other program's install, rebuild, or advance, whether or not that program comes from a fork.

That request collides with two standing facts in the repository:

1. **Standing owner ruling [`HNR-D1`](../reference/host-agent-environment.md#HNR-D1) (2026-10-07, maintainer verbatim: *"host should act just like a jail."*):** Every `yolo host -- <cmd>` launch must install every program a user-scope selected pack declares before resolving the target, refusing the launch on failure unless `YOLO_ALLOW_MISSING_PROGRAMS` is set. Call-site tests in `internal/cli/hostreadiness_test.go` pin this behavior (`TestEveryHostLaunchInstallsEveryDeclaredProgramBeforeTheCommand`, `TestAnAgentLaunchInstallsTheOtherDeclaredProgramsAndItselfOnce`, `TestAHostLaunchRefusesWhenADeclaredProgramCannotBeInstalled`).
2. **Existing open owner question [`OQ-JHL1`](jit-host-launches.md#OQ-JHL1) in [`jit-host-launches.md`](jit-host-launches.md):** Already asks whether to narrow `hostReadinessAct` to JIT and supersede `HNR-D1` (Option A) or retain eager floor readiness (Option B), and remains unanswered.

Note also that the symptom reported (*waiting on another program's floor rebuild*) is narrower than the request's full phrasing (*stop starting or joining any other program's install, rebuild, or advance*). That creates a third option between full JIT and unchanged `HNR-D1`.

## 2. Candidate behaviors if ruled

The designer outlines three self-contained behaviors for owner selection (each reversible by the owner; none supersedes [`HNR-D1`](../reference/host-agent-environment.md#HNR-D1) until ruled):

### Option A — Narrow host launches to JIT (supersedes `HNR-D1`, aligns with [`OQ-JHL1`](jit-host-launches.md#OQ-JHL1) Option A)

- `yolo host -- <cmd>` ensures only:
  1. `cmd0` itself (in `resolveHostLaunchTarget`, or `InstallHost` when `cmd0` is a `brew` tap program),
  2. any fork/patched-extension resources required by `cmd0`'s own pack, and
  3. the declared programs backing `cmd0`'s actually projected MCP servers (`ensureMCPPrograms` / `hostFreshProgramSet`, preserving [`HNR-D6`](../reference/host-agent-environment.md#HNR-D6) for `cmd0`'s own servers).
- `hostReadinessAct` stops calling `Floor.Ensure` or `InstallHost` for any unrelated selected pack's `npm`, `native`, `source`, or `brew` program. (Standing broken-fork warning disclosure for unrelated launches stays non-blocking or moves to a read-only check without calling `Ensure`.)
- `yolo host apply --assert` continues to pre-stage the whole floor on demand ([`HP-D8`](../reference/host-agent-environment.md#HP-D8)).
- **Trade-off:** Eliminates all cross-program install, rebuild, lock-wait, and failure coupling on host launches. A subprocess spawned by `cmd0` that invokes another pack's binary directly from `host-floor/bin` (bypassing its `hostwrap` wrapper) will not find it until that other program has been launched once or `yolo host apply --assert` has run. Updates `HNR-D1` and its three eager-install tests in `internal/cli/hostreadiness_test.go`.

### Option B — Keep `HNR-D1` for missing programs, skip refreshes and rebuilds of unrelated provisioned programs

- For any unrelated program `p` (`p.Bin() != cmd0` and not a projected MCP dependency of `cmd0`):
  - If `p` already has a provisioned floor entry (`Floor.Status(p).Disposition == hostfloor.Provisioned`), `hostReadinessAct` sets `Floor.HoldRefresh` (and `Floor.NoAdvance` for patched forks) and does not acquire `p`'s install lock or wait on a concurrent rebuild/update of `p`.
  - If `p` is missing (`hostfloor.Missing` or `hostfloor.NoEntry`), `hostReadinessAct` still installs or refuses it per [`HNR-D1`](../reference/host-agent-environment.md#HNR-D1).
- **Trade-off:** Preserves `HNR-D1`'s guarantee that `host-floor/bin` holds every selected pack's binary after a first launch while eliminating waits on ongoing rebuilds or evergreen refreshes of already-installed tools. A fresh machine's first launch of an unrelated wrapped tool still blocks installing missing unrelated programs, so this narrows the request from *install, rebuild, or advance* to *rebuild, refresh, or advance*.

### Option C — Keep `HNR-D1` eager floor readiness (aligns with [`OQ-JHL1`](jit-host-launches.md#OQ-JHL1) Option B)

- Leave `hostReadinessAct` ensuring all non-fork `todo` and `brewTap` programs as [`HNR-D1`](../reference/host-agent-environment.md#HNR-D1) specifies, retaining only the existing patched-fork `Floor.NoAdvance` path for unrelated launches.
- **Trade-off:** Preserves strict jail/host parity under `HNR-D1`, at the cost of unrelated wrapped tool calls continuing to wait on non-fork installs, captures, and refreshes.

## 3. Open questions

1. 💬 **OQ-FW1: How should an unrelated `yolo host -- <cmd>` (or host-wrapped) launch treat other selected packs' host-floor programs?**

   Running `flapboard` through its host wrapper today runs `hostReadinessAct` for every other selected pack's `npm`, `native`, and `brew` programs, stalling behind unrelated installs or rebuilds because [`HNR-D1`](../reference/host-agent-environment.md#HNR-D1) mandates jail-like eager readiness (contested in [`OQ-JHL1`](jit-host-launches.md#OQ-JHL1)).

   - **Option A — Full JIT (supersede `HNR-D1`):** Ensure only `cmd0`, its own fork/extensions, and its projected MCP server programs; never install, rebuild, or refresh unrelated programs on launch.
   - **Option B — Install missing only:** Keep `HNR-D1` for missing programs, but skip refreshes, rebuilds, and lock waits for unrelated programs that already have a floor copy.
   - **Option C — Keep `HNR-D1` eager readiness:** Decline expanding beyond the patched-fork `NoAdvance` exception.

   <!-- vantage: question id=OQ-FW1 leaning="Option A — full JIT (ensure only cmd0, its own fork/extensions, and its projected MCP server programs, superseding HNR-D1 and aligning with OQ-JHL1 Option A)." -->

   _Leaning:_ Option A — full JIT (ensure only `cmd0`, its own fork/extensions, and its projected MCP server programs, superseding `HNR-D1` and aligning with [`OQ-JHL1`](jit-host-launches.md#OQ-JHL1) Option A).

   **Answer:**
   > _(empty — fill in when decided)_
