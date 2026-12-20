---
title: "Host launches behave as if yolo host apply does not exist"
date: 2026-12-09
status: accepted
stage: DECIDED
tags: [host, apply, jit, host-floor, host-trees, gc, design]
summary: "Under host_management = \"own\", yolo host -- <cmd> converges non-blocked host surfaces inline, retires dropped-pack outputs directly, decouples deselected host_floor pruning and old host-build GC into lease-gated prune and automatic store-GC passes, and keeps hostReadinessAct lazy on first invocation (OQ-JHL1)."
next: "Build the four items in §7 (Tasks t1-t4 in docs/design/jit-host-launches-plan.md)"
design-audit:
  content-sha256: "904ee8d884b0924bc4e8fc4245511a33132371dd162b38ab9ac215ceeb0137d5"
  open-oqs: []
---

# Host launches behave as if yolo host apply does not exist

**Status:** 2026-12-19. Decided (owner ruled [`OQ-JHL1`](#OQ-JHL1)); `JHL-D4` core (`.lease` `flock`, `acquireHostLeases`, `PruneHostFloorLeased`, `PruneHostTreesLeased`, store-GC/housekeeping family wiring, and removal of the `--revert --assert` hint) landed in `9103fa1fd`, `8e495fb55`, and `859ca43a9`; `JHL-D1`, `JHL-D2`, `JHL-D3`, `JHL-D4` inventory/hint polish, `JHL-D5`, and [`OQ-JHL1`](#OQ-JHL1) are planned in [`jit-host-launches-plan.md`](jit-host-launches-plan.md) and routed as the build items in [§7](#7-next-step--settle-and-cut-into-build-items). Audited against `ba3c367ed`.

> **In short.** Under `host_management = "own"`, every `yolo host -- <cmd>` launch converges host configuration just-in-time without skipping the whole render on an unrelated prompt, retires dropped-pack outputs directly, and leaves old-build and deselected-floor cleanup to lease-gated `yolo prune` and automatic store GC rather than `yolo host apply --assert`.

**Why it matters.** Today a single pending dependency prompt or adoption question makes every host launch skip rendering all surfaces, stale outputs from removed packs linger forever behind `deferRetire`, and reclaiming old host builds tells users to run `yolo host apply --revert --assert`, which refuses under `own`.

**The shape.** Per-kind decision handling in the host launch gate (inline TTY prompts, non-TTY isolation, direct dropped-pack retirement) paired with per-version `flock` leases on `host-floor` and `host-trees` so `yolo prune`, automatic store GC, and quiet housekeeping reclaim obsolete versions without `yolo host apply`.

**Cost.** Per-version `.lease` files in `host-floor` and `host-trees`, and slightly more nuanced host-launch output when one kind is isolated off-TTY while the rest converges.

**Start at [§3 Convergent host launches without all-or-nothing skips](#3-convergent-host-launches-without-all-or-nothing-skips).**

**Reads with:** [`jit-host-launches-plan.md`](jit-host-launches-plan.md) (the four-task build hand-off), [`host-apply-staleness.md`](../reference/host-apply-staleness.md) (the host launch gate this amends), [`host-agent-environment.md`](../reference/host-agent-environment.md) (`host_floor` and `HNR-D1`), [`automatic-store-gc.md`](automatic-store-gc.md) (family safety authority and retirement fences), [`host-floor-update-cadence.md`](host-floor-update-cadence.md) (start-scoped floor checks), [`item-idea-dcfe7951e6.txt`](../intake/item-idea-dcfe7951e6.txt) (verbatim intake).

---

## 1. Principle and boundaries

**Owner principle (2026-12-09):**

> "I want all host launches to appear like `yolo host apply` was already run, JIT type of thing, and collection of old stuff shouldn't depend on it being run. Imagine `yolo host apply` doesn't exist."

Three boundaries hold throughout this design:

- **Host-only `$HOME` rendering under `own`.** `yolo` jail launches never mutate the host's `$HOME` (`hostApplyGate` remains a hard no-op when `config.InJail()` is true). Under `host_management = "none"`, host launches still never render into `$HOME`.
- **Genuine JIT (lazy, not eager) work ([`OQ-JHL1`](#OQ-JHL1)).** A host launch does not eagerly install or update unrelated packs merely because `yolo host apply` would have done it. `hostReadinessAct` runs lazily for `cmd0`, its patched extensions (`advanceHostTrees`), and its MCP/pack dependencies; every other selected pack's command stays available via its launcher/wrapper so if a launched agent (such as `pi`) invokes another (such as `claude`), that first invocation installs or updates itself on demand and then keeps moving — preserving command availability ("acts like a jail") without eager startup cost.
- **`yolo host apply` remains optional.** `yolo host apply` (dry-run observe, `--assert`, `--format json`) stays available as an explicit inspection and power-user verb, and `yolo host apply --revert` stays under `host_management = "none"` to withdraw yolo from `$HOME`. Nothing in routine host launches or disk reclamation may depend on running it.

## 2. What exists today

Audited at `ba3c367ed`:

| Gap | Current behavior | Evidence |
| :--- | :--- | :--- |
| All-or-nothing render skip | `hostApplyGate` checks `survey.BlockingDecisions()` and skips rendering *every* surface, file, skill, briefing, and wrapper if any pending `gateHostDeps`, briefing adoption, skills adoption, or local-pack `AGENTS.md` move exists, printing `→ yolo host apply --assert` (the fallback `linkHostLaunchTrees` only links `f.Fallback == ""` trees). | `internal/cli/hostapplygate.go:297`, `internal/cli/hostapplysurvey.go:742-761`, `internal/cli/hosttrees.go:457` |
| Lingering dropped-pack outputs | `hostApplyGateApply` passes `deferRetire: true`, so dropped-pack skills and managed config keys are never retired on host launch (including when `packs = []`) and instead print `yolo host apply --assert asks before retiring them` on every launch. Convergent pack `files` retirement ([`OQ-R25`](../reference/pack-system.md#OQ-R25)) already retires directly on host launch. | `internal/cli/hostapplygate.go:485,522-531`, `internal/cli/apply.go:550-554,1133-1135`, `internal/cli/applyhostprune.go:159-164` |
| Floor deselection tied to apply | `floor.Reconcile(progs, write)` only runs inside `applyHostFloor`, which is gated on `survey.floorStage` (`true` only in `yolo host apply`, never in `hostApplyGate`, `yolo prune`, or automatic store GC), and `Floor.StaleCopyStep` still points to `yolo host apply --assert`. | `internal/cli/apply.go:365-367,570-574,1152-1155`, `internal/cli/hostfloor.go:915-927,1033`, `internal/hostfloor/reconcile.go:34-55,73-110` |
| Old-build GC leases landed; stale hints & inventory copy remain | `9103fa1fd`, `8e495fb55`, and `859ca43a9` landed per-version `.lease` `flock` files, exec-inherited `acquireHostLeases`, lease-gated `PruneHostFloorLeased` / `PruneHostTreesLeased`, `FamilyHostFloor` / `FamilyHostTrees` store-GC + housekeeping wiring, and replaced the broken `--revert --assert` hint with `yolo prune --apply`. Retained-version dim lines still advise stopping all host agent sessions, and `stores/inventory.go` still labels `host-floor` and `host-trees` as `automatic reclaim (not yet scheduled)` with `yolo host apply --assert` cleanup wording. | `internal/hostlease/hostlease.go:24-92`, `internal/cli/host.go:1243-1248,1408-1413,4861-4887`, `internal/prune/hostfloor.go:67-91`, `internal/prune/hosttrees.go:21-89`, `internal/cli/run/housekeeping.go:1098-1138`, `internal/cli/hostfloor.go:1039-1044`, `internal/cli/hosttrees.go:932-934`, `internal/cli/stores/inventory.go:432-437,451-465` |
| Eager floor install on launch | `hostReadinessAct` installs/checks every selected pack's `host_floor` and Homebrew tap program on every `yolo host -- <cmd>` launch regardless of `cmd0` (only unrelated patched forks skip advancing). | `internal/cli/hostreadiness.go:228-415,494-499`, [`HNR-D1`](../reference/host-agent-environment.md#HNR-D1) |

## 3. Convergent host launches without all-or-nothing skips

`JHL-D1` and `JHL-D2` replace the all-or-nothing `BlockingDecisions()` skip with **per-kind decision handling**.

### Pure classification vs. effectful render

The observe pass (`surveyHostApplyWithinBudget`) classifies each pending decision by **kind** rather than collapsing them into one boolean gate. The writing pass (`hostApplyGateApply` / `hostApplyGateApplyInteractive`) receives that classification and applies every non-blocked kind in one pass.

### Disposition of every pending decision on `yolo host -- <cmd>`

| Pending decision | On a TTY | Off a TTY (non-interactive) |
| :--- | :--- | :--- |
| **Missing declared CLI dependencies** (`MissingDeps` / `gateHostDeps`) | Never blocks host-launch rendering. Skip `gateHostDeps` during the launch gate; render all non-blocked kinds and disclose missing deps via `reportGateMisses` with install/PATH remedies. | Same: render all non-blocked kinds and disclose missing deps via `reportGateMisses`. |
| **First-apply MCP entry loss** (`confirmHostLosses`) | Prompt inline on the visible terminal (never buffered). On `y`, proceed with full render; on `n`, write nothing and refuse launch. | Refuse launch without writing, naming `yolo host apply --assert` interactively (unchanged one-way door). |
| **Local pack `AGENTS.md` → `briefing/` move** | Perform the non-destructive structural move directly in the write pass; if moving it surfaces briefing adoptions, handle them by the briefing-adoption row below. | Same: perform the move directly; if briefing adoptions follow, isolate only the briefing kind below. |
| **Briefing adoption** (`confirmBriefingAdoption`) | Prompt inline on the visible terminal. On `y`, migrate prose into the local pack and compose briefings; on `n`, skip **only** the briefing kind and still render every other kind. | Isolate **only** the briefing kind (skip migrating/overwriting un-adopted destinations), emit a non-suppressible disclosure naming the skipped destination(s) and next step (`yolo host -- <bin>` in a terminal or `yolo host apply --assert`), and render every other kind. |
| **Skills adoption** (`confirmSkillAdoption`) | Prompt inline on the visible terminal. On `y`, migrate skill dirs into the local pack and compose skills; on `n`, skip **only** the skills kind and still render every other kind. | Isolate **only** the skills kind, emit a non-suppressible disclosure naming the skipped skill dir(s) and next step, and render every other kind. |
| **Dropped-pack retire** (`applyhostprune.go`, skills & managed config keys) | **Retire directly without prompting (`JHL-D2`)**: archive paths non-destructively to `archive/retired/<stamp>/<pack>/...`, remove dropped-pack managed config keys, and emit a non-suppressible disclosure naming each retired path/key and its archive restore location. | Same (`JHL-D2`): retire directly with non-suppressible disclosure, matching convergent pack `files` retirement ([`OQ-R25`](../reference/pack-system.md#OQ-R25)). |

### Buffering, concurrency, failure, and edge cases

- **No buffered prompts.** Whenever the observe pass reports an inline TTY prompt (first-apply MCP loss, briefing adoption, or skills adoption) and `hostGateCanPrompt()` is true, the write pass writes directly to the terminal (`errw`) and reads `stdin` directly so the user always sees the prompt and never hangs on a buffered stream. When no prompt is needed (routine sync, direct dropped-pack retire, or off-TTY isolation), the write pass stays buffered and emits the single `synchronized host configuration (...)` summary plus any non-suppressible disclosures (retired paths, isolated kinds, missing deps, unrelated failures).
- **One writer per home.** `tryHostApplyLock` continues to serialize host renders per `$HOME`. If another launch holds the lock, existing busy-lock behavior holds (launch proceeds against the current home without corrupting writes).
- **Failure relatedness ([`OQ-HS17`](../reference/host-apply-staleness.md#oq-hs17)).** `splitLaunchFailures` stands unchanged: a write failure in `cmd0`'s own configuration refuses the launch; a failure in another pack's configuration is reported and does not stop `cmd0`.
- **Incomplete or skewed pack sets.** An unresolvable or malformed pack still refuses to render or retire anything (never drops outputs for a pack whose manifest failed to load). A skewed pack set still skips rendering and warns, launching against the previous render.
- **Empty `packs`.** With `packs = []` under `host_management = "own"`, the launch gate still runs the direct dropped-pack retirement pass so emptying `packs` cleans up retired outputs without needing `yolo host apply --assert`.
- **`yolo host apply --assert` unchanged.** The explicit verb keeps `gateHostDeps` and its interactive confirmations for users who invoke it deliberately.

## 4. Independent GC for deselected `host_floor` entries and old host builds

`JHL-D3` and `JHL-D4` move all host-floor and host-tree cleanup into the same guarded store-maintenance path described in [`automatic-store-gc.md`](automatic-store-gc.md) (P1 "Unknown means retain", P3 "Reader protection and retirement share a fence", P5 "One deletion protocol").

### Deselected `host_floor` reconciliation (`JHL-D3`)

`hostfloor.Floor.Reconcile(progs, apply)` is decoupled from `survey.floorStage` and runs in three places:

1. **`yolo prune` / `yolo prune --apply`** (`PruneHostFloor`): dry run reports deselected launchers/records (`would remove`) and unused Node releases; `--apply` removes them.
2. **Automatic store GC coordinator** ([`automatic-store-gc.md`](automatic-store-gc.md), `host-floor` family authority): runs `Reconcile` on scheduled and producer-triggered passes.
3. **Quiet host-launch housekeeping**: after `yolo host -- <cmd>` resolves user-scope packs, reconciles deselected launchers/records in the background housekeeping slot (never blocking exec and never touching `cmd0`).

Safety invariants:

- **Complete pack set required.** `Reconcile` runs only when user-scope `packs` resolves with zero unresolved or malformed entries (`complete == true`). If config cannot be loaded cleanly, `Reconcile` declines and removes nothing ([`automatic-store-gc.md`](automatic-store-gc.md) P1).
- **Unlink-only safety.** `Reconcile` only removes `bin/<bin>`, `records/<bin>.json`, and unreferenced Node releases; open inodes of any running process remain valid, and install bytes are reclaimed separately under the lease fence below.
- **Mode-independent.** Because `<state>/host-floor/` is yolo-owned state (not `$HOME` config), deselected floor reconciliation runs under both `host_management = "own"` and `host_management = "none"`.

### Lease-gated old-build GC for `host-floor` and `host-trees` (`JHL-D4`)

Today `host-floor` older program versions and `host-trees` older patched-extension builds are retained indefinitely because host-session liveness is untracked. We close that gap with the same kernel `flock` lease pattern already proven by `host-session-homes` (`internal/cli/hostsessionhome.go`) and `embedded-packs` (`internal/prune/embeddedtrees.go`):

- **Per-version `.lease` file.** Every newly materialized version directory under `<state>/host-floor/programs/<bin>/<version>/` and `<state>/host-trees/<slug>/<version>/` contains a `.lease` file created before the directory is published as current.
- **Shared lease across `exec`.** Before `yolo host -- <cmd>` execs its target, it opens and acquires a shared `flock` (`LOCK_SH`, file descriptor inherited across `exec`, never `O_CLOEXEC`) on:
  1. the `host-floor` version directory it is about to execute (when executing from the floor), and
  2. every `host-trees` version directory currently linked for `cmd0`.
  When the process (and any descendants that inherited the fd) exits — cleanly or via `SIGKILL` — the kernel drops the shared lock immediately.
- **Guarded retirement fence.** `PruneHostFloor` (for superseded/deselected `host-floor` versions), a new `PruneHostTrees` pass (for unlinked `host-trees` versions), automatic store GC, and quiet post-launch housekeeping share one retirement function per family:
  1. Identify candidate version directories not referenced by the current pointer (`records/<bin>.json` for `host-floor`; `host-skills` manifest symlinks for `host-trees`).
  2. Under the per-program / per-tree retirement fence, re-verify the current pointer (preventing races with a concurrent upgrade or link swap).
  3. Attempt non-blocking exclusive `flock` (`LOCK_EX | LOCK_NB`) on `<version>/.lease`.
     - **Acquired:** no live `yolo host --` session holds this version → remove the version directory cleanly.
     - **`EWOULDBLOCK`:** a live host session holds this version → retain quietly during automatic GC/housekeeping; report as `in use by a live host session` in `yolo prune` dry run.
- **Legacy pre-lease directories.** Existing version directories created before `.lease` existed have no `.lease` file. Under [`automatic-store-gc.md`](automatic-store-gc.md) P1, automatic store GC and quiet housekeeping **retain** legacy unleased directories rather than guessing liveness. Explicit `yolo prune --apply` reaps unreferenced legacy directories when no live host session is holding them (printing a notice for legacy removals), and `yolo host apply --revert --assert` (under `host_management = "none"`) continues to remove all versions.
- **Remove the broken `--revert --assert` hint.** Delete the `stop all host agent sessions, then 'yolo host apply --revert --assert' deletes them` lines in `internal/cli/hostfloor.go:1044` and `internal/cli/hosttrees.go:931` (which refused under `host_management = "own"`). Update `internal/cli/stores/inventory.go` rows for `host-floor` and `host-trees` to name `PruneHostFloor` and `PruneHostTrees` with triggers `automatic store GC, quiet host housekeeping, and yolo prune --apply`.

## 5. Role of `yolo host apply`

Under `JHL-D5`:

- `yolo host apply` remains an explicit optional/power-user verb for dry-run inspection (`yolo host apply`, `--format json`) or forcing a full home sync (`--assert`).
- `yolo host apply --revert` remains the explicit withdrawal verb under `host_management = "none"`.
- Under `host_management = "own"`, no routine host launch notice, deferral message, `yolo stores` row, or `yolo check` finding requires the user to run `yolo host apply --assert` to converge surfaces, retire dropped packs, prune deselected floor entries, or reclaim old host builds.

## 6. Decision Ledger

| ID | Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="JHL-D1"></a>**JHL-D1** | *Designer decision (reversible by the owner):* Replace `hostApplyGate`'s all-or-nothing `BlockingDecisions()` skip with per-kind handling: skip `gateHostDeps` (disclose via `reportGateMisses`), prompt inline on TTY for one-way doors (first-apply MCP loss, briefing/skills adoption), and isolate only the blocked kind off-TTY (or on adoption decline) while rendering every other kind. | 2026-12-09 | [§3](#3-convergent-host-launches-without-all-or-nothing-skips) | No |
| <a id="JHL-D2"></a>**JHL-D2** | *Designer decision (reversible by the owner):* Retire dropped-pack outputs (skills and managed config keys) directly on `yolo host -- <cmd>` under `host_management = "own"`, archiving paths non-destructively to `archive/retired` with non-suppressible disclosure, matching convergent pack `files` retirement ([`OQ-R25`](../reference/pack-system.md#OQ-R25)). | 2026-12-09 | [§3](#3-convergent-host-launches-without-all-or-nothing-skips) | No |
| <a id="JHL-D3"></a>**JHL-D3** | *Designer decision (reversible by the owner):* Decouple `hostfloor.Floor.Reconcile` from `yolo host apply --assert` (`floorStage: true`) and run it in `yolo prune`, automatic store GC, and quiet host-launch housekeeping whenever user-scope packs resolve completely, under both `own` and `none`. | 2026-12-09 | [§4](#4-independent-gc-for-deselected-host_floor-entries-and-old-host-builds) | No |
| <a id="JHL-D4"></a>**JHL-D4** | *Designer decision (reversible by the owner):* Add per-version `.lease` `flock` leases inherited across `exec` for `host-floor` and `host-trees` version directories; reap unreferenced unleased versions in `PruneHostFloor`, `PruneHostTrees`, automatic store GC, and quiet housekeeping under a retirement fence (retaining legacy pre-lease directories conservatively in auto-GC); delete the broken `--revert --assert` hint under `own`. | 2026-12-09 | [§4](#4-independent-gc-for-deselected-host_floor-entries-and-old-host-builds) | Partial (`9103fa1fd`, `8e495fb55`, `859ca43a9`) |
| <a id="JHL-D5"></a>**JHL-D5** | *Owner principle:* Keep `yolo host apply` as an explicit optional/power-user verb (and `--revert` under `host_management = "none"`), never a mandatory chore for host launches or garbage collection. | 2026-12-09 | [§5](#5-role-of-yolo-host-apply) | No |
| <a id="OQ-JHL1"></a>[`OQ-JHL1`](#OQ-JHL1) | **Owner ruling (Lazy vs. eager JIT):** Keep `hostReadinessAct` lazy (JIT for `cmd0`, its patched extensions, and its MCP/pack dependencies) rather than eagerly pre-installing all selected packs on every launch (superseding eager pre-install in [`HNR-D1`](../reference/host-agent-environment.md#HNR-D1)). Selected commands remain available on demand via their launchers/wrappers: if a launched agent (e.g. `pi`) invokes another (e.g. `claude`), that first invocation installs/updates itself on demand and keeps moving. | 2026-12-18 | [§1](#1-principle-and-boundaries) | No |

## 7. Next step — settle and cut into build items

### Route JIT host launches into build items

Host launches under owned host management currently depend on `yolo host apply --assert` whenever a pending decision blocks rendering, a dropped pack leaves files behind, or old host-floor and patched-extension builds accumulate. This design settles the per-kind render gate, direct dropped-pack retirement, and lease-gated garbage collection, but one contradiction with an earlier standing ruling remains open for the owner to decide: whether host launches should also narrow program installation to only the launched command and its dependencies. Once the owner answers that question, this design item folds the ruling into the document, marks the design decided, and cuts the concrete build items so implementation can begin.



### Converge host launches per kind and retire dropped packs directly

Under owned host management, one pending dependency prompt or adoption question anywhere makes every `yolo host -- <cmd>` launch skip rendering every surface, so patched extensions, pack files, and config go stale until someone runs `yolo host apply --assert`. Dropped packs also leave their skills and managed config keys behind indefinitely. Handling each pending decision by its own kind, and retiring dropped-pack outputs with an archive, lets every launch converge whatever is not genuinely blocked.

- **Outcomes:**
  - A launch renders every non-blocked host surface even when a different kind is waiting on a prompt or a missing dependency.
  - One-way prompts appear on the visible terminal, and off a terminal only the blocked kind is skipped, with a disclosure naming the next step.
  - Removing a pack retires its outputs on the next launch, with the archive path disclosed.
- **Agent Details:**
  - **Ref:** [§3](#3-convergent-host-launches-without-all-or-nothing-skips) (`JHL-D1`, `JHL-D2`, `JHL-D5`); [`jit-host-launches-plan.md`](jit-host-launches-plan.md#task-t1-per-kind-convergence-in-hostapplygate-and-direct-dropped-pack-retirement-jhl-d1-jhl-d2) Task `t1`.
  - **Where:** `internal/cli/hostapplysurvey.go`, `internal/cli/hostapplygate.go`, `internal/cli/apply.go`, `internal/cli/applyhostbriefings.go`, `internal/cli/applyhostskills.go`, `internal/cli/applyhostprune.go`, `internal/cli/hosttrees.go`, and their tests.
  - **Verify:** `umask 022 && GOTMPDIR=/var/tmp TMPDIR=/var/tmp go run ./tools/devgate leak-gate go test -short -trimpath -timeout 120s ./internal/cli -run 'TestHostApplyGate|TestHostExecLaunchesOver|TestApplyHostRetires|TestApplyHostMoves|TestAHostLaunchAdvancesOnlyItsOwnersTrees|TestAHostLaunchOfTheOwnerStopsWithoutItsTree|TestAHostLaunchAdvancesItsOwnersTreeBeforeTheGate|TestAHostLaunchLinksTheTreeItBuiltWhenTheRenderCheckOverruns|TestAHostLaunchLinksTheTreeItBuiltWhenTheRenderNeedsADecision|TestAHostLaunchTheCapabilityGateRefusesBuildsNoTree|TestAHostLaunchUnderHostManagementNoneOrUnsetRefusesBeforePreparation|TestAHostLaunchQueuesAndConsumesItsOwnersTrees|TestAHostLaunchHoldsALeaseOnTheLinkedTreeVersionAcrossTheExec|TestTheLaunchGate|TestADryRunVerdict|TestTheNoPacksVerdict|TestAnAssertThatDeclines|TestTheAppliedVerdict'` passes. (*Designer amendment, 2026-12-20, reversible by the owner:* narrowed `TestAHostLaunch` from an unanchored prefix so lane runs do not sweep in four unrelated `git ls-remote` tests — `TestAHostLaunchWithoutApplyOnLaunchStopsOnATreesRecordedPatchFailure`, `TestAHostLaunchStopsOnATreesPatchFailureBeforeTheGate`, `TestAHostLaunchStopsOnAnExtensionsFailedNewerBuild`, and `TestAHostLaunchNamesTheBuildItsLinkNames` — whose `probeBranches` call in `internal/packsrc/refresh.go` passes `-c core.hooksPath=/dev/null` with empty `dir`, which the lane `git` shim refuses. The three `internal/cli` operator-config tests that failed `go-affected` on stale pre-`70a227358` bases — `TestArtifactsDispatchAndHelp`, `TestPackUpgradeDaemonAndClientRoundTrip`, and `TestFrontDoorsWireTheRunAsYouMiseStore` — are already isolated on trunk in `70a227358` and `943b0caf4` and need no fence change.)

<!-- tillr: item id="item-build-jit-host-launch-convergence" seat="build" paths="internal/cli/hostapplysurvey.go,internal/cli/hostapplygate.go,internal/cli/apply.go,internal/cli/applyhostbriefings.go,internal/cli/applyhostskills.go,internal/cli/applyhostprune.go,internal/cli/hosttrees.go,internal/cli/hostapplygate_test.go,internal/cli/hostapplygatedecisions_test.go,internal/cli/hostapplygatedloss_test.go,internal/cli/hostapplyretireverdict_test.go,internal/cli/applyhostprune_test.go,internal/cli/hosttrees_test.go" from="item-idea-dcfe7951e6" prose="2" -->

- **c1:** `hostApplyGate` classifies pending decisions per kind instead of returning early on `survey.BlockingDecisions()`: missing declared CLI dependencies skip `gateHostDeps` and are disclosed through `reportGateMisses`; a legacy local-pack root `AGENTS.md` moves to `briefing/` directly in the write pass; first-apply MCP entry loss prompts on the visible terminal and refuses with zero writes on `n` or off a terminal; briefing and skills adoptions prompt on the visible terminal and, on `n` or off a terminal, isolate only that kind with a non-suppressible disclosure naming the skipped paths and next step (`JHL-D1`).
- **c2:** With another kind blocked, `yolo host -- <cmd>` under `host_management = "own"` still converges every non-blocked surface inline, including patched extensions under `~/.pi/agent/yolo-patched/` (trees with and without a fallback), pack `files`, config surfaces, and wrappers, without `yolo host apply --assert` (`JHL-D1`).
- **c3:** `hostApplyGate` retires dropped-pack skills and managed config keys directly, archiving paths under `<state>/archive/retired/<stamp>/` with a non-suppressible disclosure naming each retired path or key and its restore location, including when `packs = []`, and never retires on an incomplete, malformed, or skewed pack set (`JHL-D2`).
- **c4:** Explicit `yolo host apply --assert` keeps `gateHostDeps`, its interactive confirmations, and its dropped-pack retire prompts unchanged, and no prompt ever runs against a buffered writer or `noPromptStdin` (`JHL-D5`).
- **c5:** Call-site tests pin patched-extension refresh and non-blocked convergence beside a blocking decision in another kind, inline prompt visibility on a terminal, off-terminal kind isolation and its disclosure, direct dropped-pack retirement with its archive disclosure, and empty-`packs` retirement. (*Designer amendment, 2026-12-20, reversible by the owner:* because `hostApplyGate` renders and refreshes patched-extension symlinks through `renderHostTree` → `hostTreeServing` (`internal/cli/hosttrees.go`), which reads the admitted `capture.Store` entry and `packsrc.CheckRecord` via `hostTreeNewAdvance` without running `git`, pin patched-extension refresh for both `Fallback == ""` and fallback-bearing trees beside a blocked kind by seeding a second admitted build in `capture.Store` and advancing the `packsrc.CheckRecord` `Good` entry — or swapping the serving entry through `hostTreeNewAdvance` after an initial cold `newTreeFixture` render — and driving `hostApplyGate` directly, without triggering a foreground `git ls-remote` via `probeBranches`.)

### Reconcile deselected host-floor entries and reclaim old host builds without apply

Removing a program from `host_floor` only cleans up its launcher and record when someone runs `yolo host apply --assert`, and the cleanup hints for old `host-floor` and `host-trees` builds still tell users to stop every host session or name a verb that refuses under owned host management. The per-version leases have landed, so deselection and reclaim can move into `yolo prune`, automatic store GC, and quiet launch housekeeping, with honest wording everywhere a user is told how disk gets reclaimed.

- **Outcomes:**
  - `yolo prune` reports and removes deselected floor launchers, records, and unused Node releases under both `host_management` modes.
  - Automatic store GC and quiet host-launch housekeeping do the same, declining whenever the pack set did not resolve completely.
  - `yolo stores` and every retained-version hint name automatic lease-gated reclaim and `yolo prune --apply`, never `yolo host apply --assert`.
- **Agent Details:**
  - **Ref:** [§4](#4-independent-gc-for-deselected-host_floor-entries-and-old-host-builds) (`JHL-D3`, `JHL-D4`, `JHL-D5`); [`automatic-store-gc.md`](automatic-store-gc.md#safety-before-recurrence) P1; [`jit-host-launches-plan.md`](jit-host-launches-plan.md#task-t2-independent-host_floor-deselection-reconciliation-and-jhl-d4-inventoryhint-polish-jhl-d3-jhl-d4-jhl-d5) Task `t2`.
  - **Where:** `internal/hostfloor/reconcile.go`, `internal/prune/hostfloor.go`, `internal/prune/prunecmd.go`, `internal/cli/run/housekeeping.go`, `internal/cli/run/storefamilies.go`, `internal/cli/host.go`, `internal/cli/hostfloor.go`, `internal/cli/hosttrees.go`, `internal/cli/stores/inventory.go`, and their tests.
  - **Verify:** `umask 022 && GOTMPDIR=/var/tmp TMPDIR=/var/tmp go run ./tools/devgate leak-gate go test -short -trimpath -timeout 120s ./internal/hostfloor ./internal/prune ./internal/cli/stores ./internal/cli/run -run 'TestReconcile|TestTheStaleCopyStep|TestYoloPrune|TestPruneHostFloor|TestPruneHostTrees|TestDryRun|TestApplyOnTempRoot|TestTheSlotRuns|TestEveryClassDeletes|TestStoreOutputReap|TestRunStoreGC|TestEveryNamedReclaimerExists|TestHostTreesRow'` and `umask 022 && GOTMPDIR=/var/tmp TMPDIR=/var/tmp go run ./tools/devgate leak-gate go test -short -trimpath -timeout 120s ./internal/cli -run 'TestHostApplyAssertProvisionsTheFloor|TestTheLaunchGatesApplyNeverTouchesTheFloor|TestAHostLaunchHoldsALease|TestApplyAtHost|TestRetireHost'` both pass.

<!-- tillr: item id="item-build-host-floor-deselection-gc" seat="build" paths="internal/hostfloor/reconcile.go,internal/hostfloor/stalecopystep_test.go,internal/hostfloor/floor_test.go,internal/prune/hostfloor.go,internal/prune/hostfloor_test.go,internal/prune/prunecmd.go,internal/prune/prunecmd_test.go,internal/cli/run/housekeeping.go,internal/cli/run/storefamilies.go,internal/cli/run/housekeeping_test.go,internal/cli/run/storefamilies_test.go,internal/cli/host.go,internal/cli/hostfloor.go,internal/cli/hostfloorapply_test.go,internal/cli/hosttrees.go,internal/cli/hosttrees_test.go,internal/cli/stores/inventory.go,internal/cli/stores/inventory_test.go" from="item-idea-dcfe7951e6" prose="2" -->

- **c1:** `hostfloor.Floor.Reconcile` runs independently of `survey.floorStage`, under both `host_management = "own"` and `"none"`, from `yolo prune` (dry run reports `would remove`; `--apply` removes deselected `bin/<bin>`, `records/<bin>.json`, and unused Node releases), from automatic store GC for the `host-floor` family, and from quiet host-launch housekeeping that never blocks exec or touches `cmd0` (`JHL-D3`).
- **c2:** All three callers decline and remove nothing when any user-scope pack fails to resolve or decode (`JHL-D3`; [`automatic-store-gc.md`](automatic-store-gc.md#safety-before-recurrence) P1).
- **c3:** `Floor.StaleCopyStep`, the `host-floor` and `host-trees` rows in `internal/cli/stores/inventory.go`, and the retained-version hints in `internal/cli/hostfloor.go` and `internal/cli/hosttrees.go` describe automatic lease-gated reclaim and `yolo prune --apply`, with no `not yet scheduled`, `stop all host agent sessions`, or `yolo host apply --assert` cleanup wording left, and `TestEveryNamedReclaimerExists` passes (`JHL-D4`, `JHL-D5`).
- **c4:** Call-site tests pin `yolo prune` dry-run and `--apply` deselection, the decline on an incomplete pack set, store-GC deselection with lease-gated version reclaim, and housekeeping reconciliation.

### Ensure only the launched command at host launch and install the rest on first use

Every `yolo host -- <cmd>` still installs and checks every selected pack's floor programs before exec, so launching one agent waits on, and can fail because of, unrelated installs and rebuilds. The owner ruled in [`OQ-JHL1`](#OQ-JHL1) that readiness stays lazy: the launch ensures only what `cmd0` needs, and every other selected command installs or updates itself the first time something invokes it.

- **Outcomes:**
  - `yolo host -- <cmd>` ensures only `cmd0`, its patched extensions, and its projected MCP server programs.
  - A child process that invokes another selected command, provisioned or not, reaches it through a thin launcher that installs or updates it on demand.
  - An earlier same-named executable on ambient `PATH` or `host_path` still wins and never enters `yolo host`.
- **Agent Details:**
  - **Ref:** [§1](#1-principle-and-boundaries) and [`OQ-JHL1`](#OQ-JHL1) (superseding the eager readiness in [`HNR-D1`](../reference/host-agent-environment.md#HNR-D1)); [`jit-host-launches-plan.md`](jit-host-launches-plan.md#task-t3-lazy-jit-hostreadinessact-and-on-demand-subprocess-install-or-update-routing-oq-jhl1) Task `t3`, which names the launcher directory and helpers as designer choices.
  - **Where:** `internal/cli/hostreadiness.go`, `internal/cli/host.go`, `internal/cli/hostfloor.go`, `internal/paths/paths.go`, and their tests, plus `internal/hostpath/hostpath_test.go`. Land after the per-kind convergence item, which shares `internal/cli/host.go`'s launch path.
  - **Verify:** `umask 022 && GOTMPDIR=/var/tmp TMPDIR=/var/tmp go run ./tools/devgate leak-gate go test -short -trimpath -timeout 120s ./internal/paths ./internal/hostpath` and `umask 022 && GOTMPDIR=/var/tmp TMPDIR=/var/tmp go run ./tools/devgate leak-gate go test -short -trimpath -timeout 120s ./internal/cli -run 'TestHostFresh|TestHostReadiness|TestHostPatchFailure|TestHostUnrelated|TestEveryHostLaunch|TestAnAgentLaunch|TestAHostLaunch|TestHostChildPath|TestHostLaunch|TestHostServices|TestHostPrelaunchRefresh'` both pass.

<!-- tillr: item id="item-build-jit-host-readiness" seat="build" paths="internal/cli/hostreadiness.go,internal/cli/hostreadiness_test.go,internal/cli/hostreadinesspatched_test.go,internal/cli/host.go,internal/cli/hostfloor.go,internal/cli/hostfloor_test.go,internal/cli/hostblockers_test.go,internal/cli/hostservices_test.go,internal/hostpath/hostpath_test.go,internal/paths/paths.go,internal/paths/paths_test.go" from="item-idea-dcfe7951e6" prose="2" -->

- **c1:** `hostReadinessAct` ensures only `cmd0` (through `resolveHostLaunchTarget`, or `InstallHost` when `cmd0` is a Homebrew tap program), `cmd0`'s own fork and patched-extension resources, and `cmd0`'s projected MCP server programs; unrelated selected packs' `npm`, `native`, `source`, and `brew` programs are never installed, rebuilt, refreshed, or lock-waited during the launch ([`OQ-JHL1`](#OQ-JHL1)).
- **c2:** Patch-failure disclosures for unrelated forks stay non-blocking and read-only: no `Floor.Ensure`, no advance, and no lock wait.
- **c3:** Launch syncs a launcher directory under `paths.GeneratedBinDir()` (skipped by `hostpath.ManagedDirs()` and skipped in-jail) holding thin `exec <yolo> host -- <bin> "$@"` launchers for every selected pack's floor-eligible or `brew` command except projected MCP server bins, and `hostChildPath` places it ahead of `<state>/host-floor/bin/` after ambient `PATH` and `host_path`, so a child invoking an unprovisioned or stale selected command installs or updates it through `yolo host -- <bin>` without recursion.
- **c4:** Call-site tests replace the eager `HNR-D1` assertions and prove that launching `cmd0` never ensures unrelated programs; that `cmd0`'s MCP server program is still ensured eagerly (refusing the launch on failure unless `YOLO_ALLOW_MISSING_PROGRAMS=1`) and is absent from the launcher directory; that a child installs an unprovisioned selected command on first use; that a child updates a stale provisioned command on first use; and that a same-named executable earlier on ambient `PATH`, and separately on `host_path`, runs directly without entering `yolo host`.

### Record the shipped JIT host launch behavior in the reference docs

Once the three build items land, the evergreen references still describe the all-or-nothing render skip, deferred dropped-pack retirement, and eager floor readiness, and a sibling design still carries an open question this design already answered. Updating them keeps the reference shelf truthful and closes the duplicate question.

- **Outcomes:**
  - The host-apply and host-environment references describe per-kind convergence, direct retirement, lazy readiness, and the new reclaim paths.
  - This design records its landing commits and moves to `BUILT`.
  - [`host-floor-unrelated-launch-wait.md`](host-floor-unrelated-launch-wait.md) is superseded by [`OQ-JHL1`](#OQ-JHL1), with its open question removed.
- **Agent Details:**
  - **Ref:** [§3](#3-convergent-host-launches-without-all-or-nothing-skips), [§4](#4-independent-gc-for-deselected-host_floor-entries-and-old-host-builds), [§6](#6-decision-ledger); [`jit-host-launches-plan.md`](jit-host-launches-plan.md#task-t4-update-evergreen-reference-docs-and-stamp-jit-host-launchesmd-built) Task `t4`.
  - **Where:** `docs/reference/host-apply-staleness.md`, `docs/reference/host-agent-environment.md`, `docs/design/jit-host-launches.md`, `docs/design/host-floor-unrelated-launch-wait.md`. Land after the three build items above.
  - **Verify:** `scripts/vantage-check.sh check --strict docs/reference/host-apply-staleness.md docs/reference/host-agent-environment.md docs/design/jit-host-launches.md docs/design/host-floor-unrelated-launch-wait.md` passes with zero errors and zero warnings.

<!-- tillr: item id="item-docs-jit-host-launches-reference" seat="docs" paths="docs/reference/host-apply-staleness.md,docs/reference/host-agent-environment.md,docs/design/jit-host-launches.md,docs/design/host-floor-unrelated-launch-wait.md" from="item-idea-dcfe7951e6" prose="2" -->

- **c1:** `docs/reference/host-apply-staleness.md` documents per-kind `hostApplyGate` convergence, inline terminal prompts, off-terminal kind isolation, and direct dropped-pack retirement, and no longer claims that `BlockingDecisions()` skips the whole render or that retirement waits for `yolo host apply --assert` (`JHL-D1`, `JHL-D2`).
- **c2:** `docs/reference/host-agent-environment.md` records [`OQ-JHL1`](#OQ-JHL1) superseding the eager readiness in `HNR-D1`, documents lazy `hostReadinessAct` with on-demand launchers ahead of `host-floor/bin/` and the ambient `PATH` / `host_path` override exception, and describes deselection reconciliation and lease-gated old-build reclaim (`JHL-D3`, `JHL-D4`).
- **c3:** This design's Decision Ledger `Built` column names the landing commits and its frontmatter reads `stage: BUILT`; [`host-floor-unrelated-launch-wait.md`](host-floor-unrelated-launch-wait.md) reads `status: deprecated` and `stage: SUPERSEDED`, points to [`OQ-JHL1`](#OQ-JHL1), and no longer carries an open [`OQ-FW1`](host-floor-unrelated-launch-wait.md#OQ-FW1) directive.
- **c4:** The **Verify** command passes with zero errors and zero warnings.
