---
title: "Host launches behave as if yolo host apply does not exist"
date: 2026-12-09
status: in-review
stage: DESIGN
tags: [host, apply, jit, host-floor, host-trees, gc, design]
summary: "Under host_management = \"own\", yolo host -- <cmd> converges non-blocked host surfaces inline, retires dropped-pack outputs directly, and decouples deselected host_floor pruning and old host-build GC into lease-gated prune and automatic store-GC passes instead of yolo host apply --assert. One open question (OQ-JHL1) resolves the contradiction between HNR-D1 and JIT program readiness."
next: "Rule OQ-JHL1 (JIT program readiness vs HNR-D1), then settle and cut docs/design/jit-host-launches.md into build items"
design-audit:
  content-sha256: "904ee8d884b0924bc4e8fc4245511a33132371dd162b38ab9ac215ceeb0137d5"
  open-oqs:
    - OQ-JHL1
---

# Host launches behave as if yolo host apply does not exist

**Status:** 2026-12-09. Nothing built. Audited against `d4170e8d1`.

> **In short.** Under `host_management = "own"`, every `yolo host -- <cmd>` launch converges host configuration just-in-time without skipping the whole render on an unrelated prompt, retires dropped-pack outputs directly, and leaves old-build and deselected-floor cleanup to lease-gated `yolo prune` and automatic store GC rather than `yolo host apply --assert`.

**Why it matters.** Today a single pending dependency prompt or adoption question makes every host launch skip rendering all surfaces, stale outputs from removed packs linger forever behind `deferRetire`, and reclaiming old host builds tells users to run `yolo host apply --revert --assert`, which refuses under `own`.

**The shape.** Per-kind decision handling in the host launch gate (inline TTY prompts, non-TTY isolation, direct dropped-pack retirement) paired with per-version `flock` leases on `host-floor` and `host-trees` so `yolo prune`, automatic store GC, and quiet housekeeping reclaim obsolete versions without `yolo host apply`.

**Cost.** Per-version `.lease` files in `host-floor` and `host-trees`, and slightly more nuanced host-launch output when one kind is isolated off-TTY while the rest converges.

**Start at [§3 Convergent host launches without all-or-nothing skips](#3-convergent-host-launches-without-all-or-nothing-skips).**

**Needs your ruling:** [OQ-JHL1](#OQ-JHL1).

**Reads with:** [`host-apply-staleness.md`](../reference/host-apply-staleness.md) (the host launch gate this amends), [`host-agent-environment.md`](../reference/host-agent-environment.md) (`host_floor` and `HNR-D1`), [`automatic-store-gc.md`](automatic-store-gc.md) (family safety authority and retirement fences), [`host-floor-update-cadence.md`](host-floor-update-cadence.md) (start-scoped floor checks), [`item-idea-dcfe7951e6.txt`](../intake/item-idea-dcfe7951e6.txt) (verbatim intake).

---

## 1. Principle and boundaries

**Owner principle (2026-12-09):**

> "I want all host launches to appear like `yolo host apply` was already run, JIT type of thing, and collection of old stuff shouldn't depend on it being run. Imagine `yolo host apply` doesn't exist."

Three boundaries hold throughout this design:

- **Host-only `$HOME` rendering under `own`.** `yolo` jail launches never mutate the host's `$HOME` (`hostApplyGate` remains a hard no-op when `config.InJail()` is true). Under `host_management = "none"`, host launches still never render into `$HOME`.
- **Genuine JIT work.** A host launch must not perform unrelated work merely because `yolo host apply` would have done it. Whether JIT scoping also narrows `hostReadinessAct` (which today eagerly installs all selected packs' floor programs under [`HNR-D1`](../reference/host-agent-environment.md#HNR-D1)) is filed in [OQ-JHL1](#OQ-JHL1).
- **`yolo host apply` remains optional.** `yolo host apply` (dry-run observe, `--assert`, `--format json`) stays available as an explicit inspection and power-user verb, and `yolo host apply --revert` stays under `host_management = "none"` to withdraw yolo from `$HOME`. Nothing in routine host launches or disk reclamation may depend on running it.

## 2. What exists today

Audited at `d4170e8d1`:

| Gap | Current behavior | Evidence |
| :--- | :--- | :--- |
| All-or-nothing render skip | `hostApplyGate` checks `survey.BlockingDecisions()` and skips rendering *every* surface, file, skill, briefing, and wrapper if any pending `gateHostDeps`, briefing adoption, skills adoption, or local-pack `AGENTS.md` move exists, printing `→ yolo host apply --assert`. | `internal/cli/hostapplygate.go:296`, `internal/cli/hostapplysurvey.go:725-761` |
| Lingering dropped-pack outputs | `hostApplyGateApply` passes `deferRetire: true`, so dropped-pack skills and managed config keys are never retired on host launch and instead print `yolo host apply --assert asks before retiring them` on every launch. Convergent pack `files` retirement ([`OQ-R25`](../reference/pack-system.md#OQ-R25)) already retires directly on host launch. | `internal/cli/hostapplygate.go:485,522-531`, `internal/cli/applyhostprune.go:159-165` |
| Floor deselection tied to apply | `floor.Reconcile(progs, write)` only runs inside `applyHostFloor`, which is gated on `survey.floorStage` (`true` only in `yolo host apply`, never in `hostApplyGate`, `yolo prune`, or automatic store GC). | `internal/cli/apply.go:367,401,1110`, `internal/cli/hostfloor.go:1033`, `internal/hostfloor/reconcile.go:63` |
| Broken old-build GC hint | `host-floor` older program versions and `host-trees` older patched-extension builds have no host-session liveness lease; both print `stop all host agent sessions, then 'yolo host apply --revert --assert' deletes them`, even though `--revert` refuses under `host_management = "own"`. | `internal/cli/hostfloor.go:1044`, `internal/cli/hosttrees.go:931`, `internal/cli/hostrevert.go:55-64`, `internal/cli/stores/inventory.go:369,397` |
| Eager floor install on launch | `hostReadinessAct` installs/checks every selected pack's `host_floor` and Homebrew tap program on every `yolo host -- <cmd>` launch regardless of `cmd0`. | `internal/cli/hostreadiness.go:220-310`, [`HNR-D1`](../reference/host-agent-environment.md#HNR-D1) |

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

## 6. Open questions

- <a id="OQ-JHL1"></a>💬 **OQ-JHL1: Should `yolo host -- <cmd>` narrow `hostReadinessAct` to JIT (installing only `cmd0`, its patched extensions, and its MCP/pack dependencies), superseding [`HNR-D1`](../reference/host-agent-environment.md#HNR-D1)?**

  **Contradiction between standing rulings:** Standing owner ruling [`HNR-D1`](../reference/host-agent-environment.md#HNR-D1) (2026-10-07, *"host should act just like a jail"*) built `hostReadinessAct` (`internal/cli/hostreadiness.go:220`) to install and check **every** program declared by **every** user-scope selected pack (plus Homebrew tap programs) on every `yolo host -- <cmd>` launch, regardless of `cmd0`. The 2026-12-09 intake principle asks to *"keep genuinely JIT behavior (do NOT do work that isn't needed for this launch — e.g., `yolo host -- pi` only installs/advances `pi`'s binary & extensions, not unrelated `host_floor` tools)"*.

  - **Option A — Narrow `hostReadinessAct` to JIT, superseding `HNR-D1`:** `yolo host -- <cmd>` installs and checks only `cmd0` (via target resolution), `cmd0`'s patched extensions (`advanceHostTrees`), and any programs required by `cmd0`'s MCP servers or pack dependencies. Other selected packs' `host_floor` programs are not installed or checked until launched (via their `hostwrap` wrapper or `yolo host -- <other>`). *Trade-off:* faster, truly JIT host launches that never fail `yolo host -- pi` because an unrelated pack's installer broke; a subprocess that invokes another pack's CLI directly from `host_floor/bin` without going through its `hostwrap` wrapper will not find it until that agent has been launched once (wrappers on PATH always work because they exec `yolo host -- <other>`).
  - **Option B — Keep `HNR-D1` eager floor readiness:** Every `yolo host -- <cmd>` continues installing/checking all selected packs' floor programs before exec, and JIT applies only to host-render convergence, dropped-pack retirement, and GC. *Trade-off:* preserves `HNR-D1` ("host should act just like a jail") and guarantees every `host_floor/bin/<other>` binary is pre-populated for any child process, at the cost of unrelated install/update latency and failures when launching a single agent.

  <!-- vantage: question id=OQ-JHL1 leaning="Option A — narrow hostReadinessAct to JIT for cmd0, its patched extensions, and its MCP/pack dependencies, superseding HNR-D1" -->

  _Leaning:_ Option A — narrow `hostReadinessAct` to JIT for `cmd0`, its patched extensions, and its MCP/pack dependencies, superseding `HNR-D1`.

## 7. Decision ledger

| ID | Decision | Provenance |
| :--- | :--- | :--- |
| <a id="JHL-D1"></a>**JHL-D1** | Replace `hostApplyGate`'s all-or-nothing `BlockingDecisions()` skip with per-kind handling: skip `gateHostDeps` (disclose via `reportGateMisses`), prompt inline on TTY for one-way doors (first-apply MCP loss, briefing/skills adoption), and isolate only the blocked kind off-TTY (or on adoption decline) while rendering every other kind. | Designer decision (2026-12-09, reversible by the owner) |
| <a id="JHL-D2"></a>**JHL-D2** | Retire dropped-pack outputs (skills and managed config keys) directly on `yolo host -- <cmd>` under `host_management = "own"`, archiving paths non-destructively to `archive/retired` with non-suppressible disclosure, matching convergent pack `files` retirement ([`OQ-R25`](../reference/pack-system.md#OQ-R25)). | Designer decision (2026-12-09, reversible by the owner) |
| <a id="JHL-D3"></a>**JHL-D3** | Decouple `hostfloor.Floor.Reconcile` from `yolo host apply --assert` (`floorStage: true`) and run it in `yolo prune`, automatic store GC, and quiet host-launch housekeeping whenever user-scope packs resolve completely, under both `own` and `none`. | Designer decision (2026-12-09, reversible by the owner) |
| <a id="JHL-D4"></a>**JHL-D4** | Add per-version `.lease` `flock` leases inherited across `exec` for `host-floor` and `host-trees` version directories; reap unreferenced unleased versions in `PruneHostFloor`, `PruneHostTrees`, automatic store GC, and quiet housekeeping under a retirement fence (retaining legacy pre-lease directories conservatively in auto-GC); delete the broken `--revert --assert` hint under `own`. | Designer decision (2026-12-09, reversible by the owner) |
| <a id="JHL-D5"></a>**JHL-D5** | Keep `yolo host apply` as an explicit optional/power-user verb (and `--revert` under `host_management = "none"`), never a mandatory chore for host launches or garbage collection. | Owner principle (2026-12-09) |

## 8. Next step — settle and cut into build items

### Route JIT host launches into build items

Host launches under owned host management currently depend on `yolo host apply --assert` whenever a pending decision blocks rendering, a dropped pack leaves files behind, or old host-floor and patched-extension builds accumulate. This design settles the per-kind render gate, direct dropped-pack retirement, and lease-gated garbage collection, but one contradiction with an earlier standing ruling remains open for the owner to decide: whether host launches should also narrow program installation to only the launched command and its dependencies. Once the owner answers that question, this design item folds the ruling into the document, marks the design decided, and cuts the concrete build items so implementation can begin.

<!-- tillr: item id="item-jit-host-launches-settle" paths="docs/design/jit-host-launches.md,docs/plans/roadmap.md" seat="design" from="item-idea-dcfe7951e6" prose="2" -->

- **c1:** `docs/design/jit-host-launches.md` folds the settled [`OQ-JHL1`](#OQ-JHL1) decision into the normative body and Decision Ledger, removes the open question directive, and sets `status: accepted` and `stage: DECIDED`.
- **c2:** `docs/design/jit-host-launches.md` declares build item blocks (each written to the prose guide with `prose="2"`, path fences, and verification criteria) covering per-kind host-launch render convergence and direct dropped-pack retirement, lease-gated `host-floor`/`host-trees` GC and deselection reconciliation, and the ruled `hostReadinessAct` scope.
- **c3:** `uvx vantage-check docs/design/jit-host-launches.md` passes with zero errors and `docs/plans/roadmap.md` routes the settled document.
