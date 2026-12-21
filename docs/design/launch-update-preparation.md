---
title: "Prepare between launches; materialize only at a launch"
status: accepted
stage: DECIDED
next: "Real rootless and native Darwin evidence, then the runtime gaps the plan's 2026-11-13 record names"
---

# Prepare between launches; materialize only at a launch

**Status:** 2026-11-13. The combined candidate connects source scheduling, explicit freshness, independent shared demand, HOST delivery, Apple check-only scheduling and supported ordinary npm capture. The independent combined-source review ran on 2026-11-12, and the seven major defects it found are fixed ([the record](launch-update-preparation-plan.md#review-2026-11-12)). A fresh non-agent nested launch on 2026-11-13 exercised timer progress without a launch, `--update`, ordinary npm preparation and materialization, and off behavior; its four status and diagnostic defects are fixed ([the record](launch-update-preparation-plan.md#runtime-2026-11-13)). Real rootless and native Darwin acceptance remain; this is not a shipped claim.

> **In short.** Environment preparation should continue between launches, using the same admitted-build pipeline. A launch chooses a generation; background work never changes the environment already running.

**The shape:** one detached host scheduler registers demand with independent keyed workers running existing check/replay/build/admit acts; launch-time readers copy, install and render their selected generations.

**Cost:** persistent scheduling state and narrowly scoped live host-copy retention, not another builder or an agent registry.

**Start at:** [The policy boundary](#the-policy-boundary).

**Needs your ruling:** None. [OQ-PD23](../reference/program-delivery/rulings.md#decision-ledger) includes ordinary CLI and yolo-installed MCP programs; remaining capture acceptance is agent engineering.

**Reads with:** [ready independent implementation plan](launch-update-preparation-plan.md), [build timing authority](../reference/pi-extension-store-builds.md), [patched-fork safety](../reference/patched-forks.md).

---

## The policy boundary

My recommendation is to extend the existing detached act, not build a second delivery pipeline.
[XB-D28](../reference/pi-extension-store-builds.md#XB-D28) already covers everything yolo builds or captures;
[XB-D21](../reference/pi-extension-store-builds.md#XB-D21) and [XB-D22](../reference/pi-extension-store-builds.md#XB-D22) retain their platform and host scope.
The requested continuation adds ongoing preparation and an explicit update-and-wait launch option.
It includes the settled [machine-level CLI/MCP capture architecture](../reference/program-delivery/README.md#machine-level-program-preparation).

- **P1 — Pack authority:** selected pack declarations define programs, sources, recipes, platforms and ownership. No tool-name switch or agent registry.
- **P2 — Admission before delivery:** checks and candidate builds do not constitute a usable generation. Existing guarded admission, completion receipts and compare-and-swap remain authoritative.
- **P3 — Preparation is not rendering:** timers may update build/capture stores and outcome records, never host agent settings, host floor links, workspace homes or running-jail copies.
- **P4 — Policy survives speed (updated 2026-12-21 owner ruling):** user-scope `agent_updates` is strictly boolean (`true` / `false`, globally or per-pack map keyed by pack name with `"*"` default; absent defaults to `true`). `true` retains synchronous probe/build at launch (with Ctrl-C skip-wait, shared-demand deduplication, and optional background pre-warming); `false` freezes an established revision automatically. String modes (`"launch"`, `"next-launch"`) are retired and rejected as plain invalid configuration values with no legacy migration or deprecation mention. Explicit human update overrides that automatic freeze and stamps/backoff, not explicit source constraints. With no good artifact or recorded initial identity, preserve today's initial cold resolution and mandatory readiness; do not invent held bytes. Plain fork standing branch pins move only through authorized manual resolution, never on a timer.
- **P5 — Failure evidence survives:** known applicable patch failures refuse affected launches under [PF-D81](../reference/patched-forks.md#PF-D81), even with a serving build. Background completion, notice consumption and busy skips cannot clear that evidence.

Under the 2026-12-21 owner ruling (`ff86372d6`, [`LUP-R1`](#LUP-R1); pending build), every fresh launch with `agent_updates = true` probes with `LaunchCheckThrottle = 0` and builds synchronously so launch #1 always delivers the fresh build (upstream releases and `patch_branch` updates alike), never serving stale code on relaunch. When optional proactive background pre-warming (`internal/cli/preparationscheduler.go`) has already admitted the current upstream commit, the live probe hits that admitted build without rebuilding; Ctrl-C skip-wait (`actStopped()` / `interruptedLine()`) lets a user skip an active build wait and launch immediately on the last good build.
A changed recipe/series/platform is not a valid serving build. The existing explicit
[PF-D82](../reference/patched-forks.md#PF-D82) historical cached-good route stays separate: validate the prior receipt and runtime,
disclose its old contents, retain current failure/edits, and never manufacture current success.
Once failure evidence is recorded, the next applicable launch must enforce it until a fresh check clears it.

## Complete outcome inventory

| Outcome | Current source / remaining contract |
| :--- | :--- |
| Built extension trees, patched or empty-series | Keyed pool, copy and Podman launch-triggered detached advance exist. Add ongoing scheduling and shared visibility. |
| Patched fork programs | Advance/admission exists; keep synchronous launch #1 probe/build + optional background pre-warming, retaining fatal patch semantics and explicit historical recovery. |
| Plain source forks | Timer may build a missing artifact at its recorded standing pin, never move that pin. Manual update reuses authorized manual pin resolution; explicit tag/commit constraints still apply. Unchanged admitted inputs reuse their artifact. |
| Captured ordinary programs | Reuse host capture/floor machinery for immutable machine-level artifacts under [OQ-PD23](../reference/program-delivery/rulings.md#decision-ledger); supported warm-update producer and consumers are connected in the candidate, with final real-runtime acceptance outstanding. |
| Declared programs not capturable on a platform | Keep their supported installer/readiness route; say unsupported preparation explicitly. No timer executes an unsealed host installer. |
| MCP server programs | Included in machine preparation for supported yolo-installed declarations; preserve bounded invocation refresh until its tested replacement lands. Raw npx or hand-installed servers are not silently captured. |
| Raw or hand-installed extensions | Existing in-jail prelaunch refresh remains foreground; not a pack-built artifact. Explain this residual wait. |
| Configured pack sources | Existing refresh remains separate; scheduling may reuse its authorized resolution, but must not render refreshed declarations into a running environment. |
| Host tree/program delivery | Linux preparation can run detached; selected launch/apply materializes the admitted generation. Timer never swaps host links or settings. |
| Apple Container | Implement the ruled check-only advance; build pending candidates at a fresh launch only when runtime liveness proves no conflicting jail. |
| macos-user and Darwin host | Preserve current unsupported tree-build scope; native program captures only through already supported sealed routes. No Linux tree relabeled Darwin. |
| Update-now-and-wait | Add shared jail/host launch policy and long/short option, scoped below. |
| Pending/busy/completed/error reporting | Extend per-key outcomes, status inspection and foreground progress; retain required launch disclosures. |
| Timing and acceptance | Matching installed-host samples exist, but cold/warm and complete wall-clock remain unproven. Obtain controlled host and native/rootless evidence. |
| Native loading/migration | Real extension loading and maintainer migration remain external/manual acceptance, not proven by compilation or fake build fixtures. |
| Host environment consistency | Separate worker; shared provider declarations are present. This design neither claims a defect nor owns that change. |

## Selection and persistent ownership

The scheduler is one detached host `yolo` process per user storage root, started idempotently by
an eligible launch or explicit start action. It uses the existing self-exec and detach posture:
closed stdin, log-backed streams and no interactive terminal. Detachment does **not** scrub environment.
Construct a bounded environment explicitly: storage/home, executable/tool lookup, noninteractive transport
and required runtime/source controls only; use existing provider environment declarations to exclude
agent credentials and prevent arbitrary launch variables or hatch inheritance. Credentialed host source
transport retains only its existing authorized helpers/transport inputs; sealed build children receive
no credentials or host-file grants. These are separate boundaries, not a tool-name credential denylist.
No OS login service, root daemon or hidden package installation is introduced.

1. A launch registers only selected eligible artifact keys, owning/contributing pack specs, platform,
   backend and resolved input identities. Empty selection registers nothing and starts no process.
2. The worker resolves declarations through the same **user-authorized** pack resolver as today's detached act.
   Never trust a disposable staged tree, workspace-modified manifest or paths received as executable authority.
   Workspace-only keys the user resolver cannot authorize remain foreground-only with an inspectable unresolved reason.
   Explicit freshness still uses their existing scoped foreground check/build/admission route; it is not
   refused merely because detachment is unauthorized. These keys have no cross-process shared ownership
   or producer-exit survival. Cancellation refuses freshness even when an old good build exists; a
   detached worker never executes their staged or workspace manifests.
3. User-selected packs with `agent_updates = true` (default) seed the optional pre-warming set; a launch can add an authorized key/platform actually needed by that launch.
   Duplicate keys coalesce. No recursive scan of workspaces, all shipped packs or unselected programs.
4. Reread user policy before each dispatch and before admission. Removed/off selections cancel automatic
   work without moving its pointer after revocation. A manual request may override automatic off, but
   cannot survive removal of selection or changed explicit source constraints. A host selection never
   implies jail selection or vice versa.
5. One scheduler lease protects scheduling records. Per-key locks and existing admission writers own build/check records;
   the scheduler does not duplicate these records or declare its own successful build.
6. Keep previously admitted entries and subscriptions across process restart. Records lacking new scheduler metadata
   remain usable under existing receipts; derive due state from their existing attempts, not a synthetic successful check.

Policy/config read failure prevents **new autonomous dispatch** and leaves existing builds intact, with a status reason
and next step to repair config. This is not a change to the launch policy reader's existing default-open behavior.
Cached input identities are invalidation hints, not authority: reread declaration and recipe before an act or a handoff.

Subscriptions are keyed by declaration key/runtime/platform, with a monotonic input generation covering
owner/contributor, source, series and recipe. Duplicate registration preserves that generation; an edit
increments it and cancels old work. Keep inactive removed/off entries inspectable, never dispatch them.
A short atomic metadata transaction owns subscription replacement; the worker lease owns dispatch, and
existing guarded stores alone own admission. While a batch runs, a control watcher checks revocation
on the same 60-second cadence and cancels changed keys; foreground requests wake it immediately.
Before settle revalidate generation and policy, so a racing edit cannot admit stale work. Admission
uses a nonwaiting subscription guard inside the keyed record transaction to exclude concurrent
registration changes at its commit point. Guard contention defers admission with candidate retained;
registration never acquires a record/build lock. No record holder waits for a subscription lock. Corrupt
scheduling state refuses new dispatch and names repair, not a reset of proven build records.

## Cadence, due rules and resources

These are reversible engineering bounds, not new owner defaults:

- Wake every **60 seconds**, and immediately for newly registered work, config-change notification or a foreground request.
  Missed sleeps cause one reevaluation, never a burst of catch-up jobs. No networking when all keys are not due.
- Source checks preserve the existing **one-hour attempt interval** and keyed candidate/build backoff. Captures preserve
  their established release/refresh intervals while the capture adapter is built; the scheduler tick is not a new update interval.
- Recipe/series/source/platform edits invalidate a queued request immediately. A pending candidate becomes runnable when its
  existing backoff permits. A busy skip does not stamp success or extend the upstream attempt throttle.
- Offline/fetch/build failures retain their exact typed outcome and retry time; no retry loop inside one tick.
  Scheduler-start/resolution failures retry no more than hourly; explicit update requests bypass time throttles, not safety gates.
- Existing per-act pools bound checks to **8** and builds to `min(4, max(1, CPUs/2))`; Apple Container
  permits one foreground build and zero background builds. One scheduler dispatch batch runs at a time;
  reuse pools and per-key exclusion with simultaneous foreground acts. Cross-process global permits and
  fairness are optional followup only if measured resource pressure warrants them, not prerequisites.
- Process due subscriptions in stable key order, skip busy keys and retry next tick. Do not hold the
  scheduler lease's metadata transaction while acquiring an artifact/check/build lock; never kill a
  winner to favor a foreground request.
- Existing per-build/wait **20-minute** bound and **60-second** source-check/network bounds remain.
  Build children retain their existing **60-second** cancellation kill grace. No new act-wide deadline that
  would mark an otherwise healthy later key failed. Document total wait can be multiple build bounds.
- Sealed builds retain the existing build-jail CPU/memory limits and filesystem boundary; the scheduler cannot
  borrow credentialed launch limits or grant host files to accelerate a build. Disk-full stops that key with
  its cleanup/retry action, never reaps live generations to make space.
- Metadata is one latest scheduling record per key plus existing build provenance; use existing detach-log rotation
  (one MiB plus previous file). Do not introduce unlimited event history or timer-created artifact duplicates.

The worker sleeps while all keys are held/backed off. It exits when no eligible subscriptions remain;
it otherwise runs between launches until logout/shutdown, explicit stop or binary replacement.
An unsupported/unavailable runtime leaves due keys deferred with a reason, not a rapidly respawned process.

## Joining, cancellation and recovery

| Event | Contract |
| :--- | :--- |
| Two ordinary launches | Snapshot their own generation; coalesce registration. Neither waits for scheduler ownership or mutates the other's staged tree. |
| Two updates for one key | Join the same keyed act, reread guarded admission after the winner; no duplicate download/build for the same release/recipe/platform. |
| Explicit wait meets an older check | Registration snapshots the short per-key ledger epoch and monotonic started-check sequence. Only a greater sequence in that epoch with identical inputs qualifies; concurrent requests before that check share it. A check already running cannot qualify: reread its winner then run one follow-up fresh check. Wall time alone never qualifies work across clock rollback. |
| Inputs move during work | Guarded settle rejects stale admission. Automatic work requeues the newest authorized identity; an explicit request fails with a retry command rather than silently changing its selected vector. Retain detailed outcome. |
| Off/removal during work | Cancel before new check/build/admission; do not undo a generation already admitted before the policy change. |
| Waiter Ctrl-C | Detach that waiter from shared work. For ordinary existing foreground advances retain [PF-D25](../reference/patched-forks.md#PF-D25) and shared act-interrupt behavior. Explicit freshness wait cancels the launch, never silently claims freshness or starts stale. |
| No serving build and interruption | Launch stops; readiness cannot invent a program. Shared work with other demand may finish. |
| Worker SIGINT/SIGTERM/SIGHUP | Stop dispatch; cancel children, existing process-group signal then kill grace, remove only known owned build jails. Preserve pending/failure evidence. |
| Explicit worker stop | Same shutdown, no restart in that invocation; next eligible launch or explicit start can resume. Status names this. |
| Crash/SIGKILL | Lease expires; next launch/status-start checks process identity and runtime liveness. Unknown container liveness preserves staging and pending state. No PID-only kill or age-only deletion. |
| Binary/source skew | Worker records executable identity; incompatible replacement starts no new acts, drains/stops through owned lifecycle, next launch starts the selected binary. Existing source-skew gate still applies to build launchers. |

No scheduler global lock is held during a keyed act. Preserve build → record → mirror ordering;
never wait on an earlier lock while holding a later one. Status reads snapshots without build locks.
Joining uses request/outcome identities, not a consumed one-time notice or a PID alone. For
user-resolved declarations, each requester holds its own kernel-released demand lease; the detached
host worker owns production independently of any requester. A scheduler act attaches demand through
the same route. Requester cancellation or process exit detaches only that lease; positively witnessed
zero demand cancels the child and confirms the original backend's teardown before publication.
Unreadable lease state is not absence and cannot authorize admission. These shared guarantees do not
apply to the foreground-only declaration class above.

## Explicit update and launch materialization

The proposed surface is **`--update`, `-u`**, a boolean before the command separator, for
fresh jail launches and `yolo host -- <command>`. The source audit finds these spellings free in
both parser scopes; the top-level `yolo update` remains self-update, not this option.
Tokens after `--` remain the command's arguments. Help/dry-run performs no preparation.
Reject the option on an attach before any advance, naming a fresh launch as the next step;
never implicitly restart a running jail.

- Resolve the launch's selected eligible keys once; host exec restricts programs/trees to the command's declared owner,
  while a fresh jail prepares every selected declared program/tree needed by its readiness/render, not guessed from argv.
- A `yolo --update` invoked inside a jail cannot use the host's read-only fork lock to move a selected mutable plain-source
  fork's branch pin. Refuse only when that fork is required on this platform, before partial freshness work, and name
  `yolo --update -- <command>` from the host workspace as the next step. Fixed tag/commit inputs, unselected forks and
  unaffected supported routes remain eligible; ordinary non-update launch still uses the recorded pin.
- Request a **fresh check**, meaning a check started after the request's keyed epoch/sequence boundary under
  the same selected input identity; wait for its candidate admission. Bypass automatic `agent_updates: false`,
  stamps and retry/backoff timing because a human asked. Honor explicit tag/commit/source constraints,
  capabilities, selection, strict patch errors and cancellation. A standing branch pin is not an explicit
  immutable constraint: the manual resolver may move it. Timer resolution never does.
- Fresh check is not force-rebuild. Keep capture's existing rebuild mode separate. Wait on the keyed
  winner, reread guarded admission, and reuse a matching admitted artifact when release/recipe/platform
  is unchanged. If an older check predates this request, run one follow-up fresh check, not a rebuild.
- No candidate means a successful fresh check, not a rebuild. A failed check, build or unsupported required freshness route
  fails the explicit request with the repair/ordinary-launch route. Never quietly fall back while advertising freshness.
- Supported ordinary npm programs/MCP use the connected machine-prepared adapter; unsupported,
  customized or unobserved runtime inputs retain the bounded declared installer route.
- Apple Container can check now, but when another jail prevents a required build the flag refuses and names stopping that
  jail or preparing through supported Podman. Below the read-only floor no unsafe build/copy is authorized.
- Completion is a per-request vector of exact selected identities and admitted generations, not a machine-global “up to date” bit.
  Refuse combining explicit freshness with historical cached-good recovery, naming an ordinary recovery launch instead.
  A patch-failure bypass can authorize an ordinary launch of the admitted build, but cannot turn a failed freshness
  request into success. Preserve the concrete error and offer the separate working bypass command.

At handoff, the launch chooses its admitted artifact before copying/installing/rendering. Existing independent
per-launch jail tree copies keep completion-marker checks and one guarded reread if reaped; they need no
universal generation registry. Shared host tree/program delivery must not overwrite live module bytes:
retain host versioned copies that a tracked session uses until liveness is known gone, retaining on unknown
liveness. Untracked preexisting host versions are conservatively retained until explicit cleanup with a
warning. Only launch/apply swaps host links/settings. Program-generation changes belong to their actual
materialization adapter, not the initial tree scheduler. Admission alone never mutates a running environment.

Cold starts still complete mandatory program readiness and existing refusal/hatch behavior.
The flag changes preparation timing, not credential composition, boot PATH, host-apply consent or selected pack disclosures.
Attach uses the running staged tree and generation, never a newly prepared tree.

## Visibility and acceptance

Extend existing outcomes into **pending, checking, busy, building, admitted, unchanged, failed, interrupted,
unresolved and unsupported** states, each bound to key/input/request generation, timestamp, serving generation,
retry time and concrete reason/log path where applicable. “Admitted” says available for a later launch,
not installed or running. Busy is a deferred state, not success or failure.

- Extend `yolo pack status` with preparation snapshots and `yolo pack prepare start|stop|status` for
  worker control. Status never starts work or consumes notices; start reauthorizes recorded selection;
  an empty set exits without spawning. No new lane dashboard.
- Foreground waits print compact progress for shared checks, permit/key waits, builds and final result; piped output
  has bounded lines and no terminal control codes. No detached process writes into an old launch's terminal.
- Every error offers the easiest repair/retry action; patch application gets the existing prominent self-contained block.
  Per-key status persists after a one-time launch notice is consumed. Do not repeat unrelated valid-config warnings.
- Preserve pack read/exec trust banners and launch logs; progress compression is not a quiet mode.
- Timing separates registration, admitted-read, due check, shared wait, sealed build, copy/install, render, readiness,
  program refresh and handover. Measure full wall clock separately; overlapping spans are not additive.

Acceptance requires fixtures proving timer progress **without a second launch**, deduplication under concurrent
launches/waits, no credentials/host-file grants in builds, stale-input rejection, cold readiness, off/held behavior,
strict patch failure and historical recovery, cancellation/crash/liveness recovery, generation retention,
Apple Container check-only and host no-timer-render behavior. No interactive agent or API tests.
Runtime QA requires fresh non-agent nested launches for generic source changes, real rootless hosts for namespace/
loopback classes, and native Darwin for Apple Container/macOS limits. Static compile is not native acceptance.

## Alternatives, costs and limits

| Alternative / risk | Verdict / mitigation |
| :--- | :--- |
| Second generic updater/build cache | Rejected: duplicates provenance, safety gates and locking. Dispatch existing acts. |
| Timer renders host settings | Rejected: no authority for autonomous mutation of the real agent environment. |
| Global newest pointer for running sessions | Rejected: module reads can mix generations. Pin installs/copies and retain by liveness. |
| Launch-only background spawn | Insufficient: no progress between launches after that act exits. Add a scheduler around it. |
| Native/macOS support by relabeling Linux entries | Rejected: platform/recipe receipt must match; retain unsupported routes explicitly. |
| Persistent worker/resource pressure | Existing per-act bounds, keyed exclusion, due attempts and explicit lifecycle/status; consider global permits only after measured pressure. |
| Ordinary CLI/MCP producer support | Architecture is settled by [OQ-PD23](../reference/program-delivery/rulings.md#decision-ledger); validate each producer's sealing, compatibility and launcher/readiness handoff before replacing its existing route. |

This does not optimize agent startup internals, replace raw extension management, widen credentials,
change confinement defaults, auto-install a host agent on a timer or prove shutdown performance.
Research informs this design; the ready plan hands off independent slices now. Capture replacement alone
stays in its source-dependent sketch until the committed install-only/refresh interface is verified. Implementers build fenced
seams; reviewers check contracts and runtime QA establishes platform claims.

---

## 2026-12-21 amendment: retiring `next-launch`

On 2026-12-21, the owner filed and landed (`ff86372d6`) the ruling retiring `agent_updates = "next-launch"` and `"launch"` string modes completely (strictly boolean `true`/`false` globally or per-pack map) while preserving synchronous launch #1 builds (`LaunchCheckThrottle = 0`), Ctrl-C skip-wait, shared-demand deduplication, optional proactive background pre-warming, and cleaning up self-spawned shared-demand wait logging (`internal/cli/shareddemand.go:286`). The verbatim filed owner ruling is:

```text
Owner ruling (2026-12-21) — ship in v0.24.0 (top of queue):

1. Remove `next-launch` completely as if it never existed:
   - `agent_updates` accepts only boolean (`true` / `false`) or a map of pack name -> boolean (keep `"launch"` only if already accepted as a synonym or check schema; if only boolean is cleaner, ensure config validation prints the valid options on any unknown value).
   - Passing `agent_updates = "next-launch"` must be a plain fatal config/syntax error printing the valid options — do NOT mention `next-launch` ever having existed, no migration shim, no deprecation notice.
   - Remove all `next-launch` offline-delivery / stale-`PatchFailure` deadlock paths (including `TestPatchActorNextLaunchConcreteFailureStaysOffline`), detached `backgroundOutcome` / `backgroundResolution` / `backgroundAuthorityUnavailable` reconciliation machinery that only existed for `next-launch`, and all `next-launch` references across `internal/`, `docs/`, `userguide/`, `packs/`, and `internal/cli/config_ref.txt`.

2. Preserve the useful parts:
   - When `agent_updates = true`, every fresh launch probes with `LaunchCheckThrottle = 0` and builds synchronously so launch #1 always delivers the fresh build (upstream releases AND `patch_branch` updates alike).
   - Keep Ctrl-C skip-wait (`actStopped()` / `interruptedLine()`) so a user who doesn't want to wait for a build right now can press Ctrl-C once to launch immediately on the last good build.
   - Keep shared-demand deduplication (`internal/cli/shareddemand.go`) so concurrent launches don't double-build, and keep optional proactive background pre-warming (`internal/cli/preparationscheduler.go`) so builds can be warmed before launch without ever serving stale code on relaunch.

3. Clean up misleading shared-demand log line (`internal/cli/shareddemand.go:286`):
   - When a process spawns its own `--shared-demand` worker (e.g. from the preparation scheduler / background pre-warmer), stop logging `"waiting for a build another yolo started (its worker is starting)"` as if an external process held a lock.

4. Verification:
   - Add/update tests pinning that `"next-launch"` fails config validation with valid options and zero mention of `"next-launch"` as a former mode, that `agent_updates = true` always probes and builds synchronously on launch #1 (including after a prior `PatchFailure` once fixed upstream), that Ctrl-C skip-wait still works, and that `rg 'next-launch' internal/ userguide/ packs/` is empty (except any negative test asserting `"next-launch"` is rejected as an invalid value).
   - Include a `TCB-Audit:` trailer if touching any `.github/CODEOWNERS`-protected paths.
```

The code changes below are **decided, pending build** on trunk.

| ID | Decision | Attribution | Date | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="LUP-R1"></a>`LUP-R1` | **Retire `agent_updates = "next-launch"` and `"launch"` string modes completely (boolean `true`/`false` or pack-name-to-boolean map only); preserve synchronous launch #1 builds, Ctrl-C skip-wait, shared-demand dedup, and optional proactive pre-warming; clean up self-spawned shared-demand wait logging.** Full verbatim owner ruling quoted above and landed in `ff86372d6`. Supersedes [`OQ-PD30`](../reference/program-delivery/rulings.md#OQ-PD30), [`OQ-PD31`](../reference/program-delivery/rulings.md#OQ-PD31), [`OQ-XB1` / `XB-D28`](../reference/pi-extension-store-builds.md#XB-D28), [`DU-D7`](dependency-update-lifecycle.md#DU-D7), P4's prior string-timing clauses, and the `next-launch` clauses of [`XB-D17`](../reference/pi-extension-store-builds.md#XB-D17), [`XB-D19`](../reference/pi-extension-store-builds.md#XB-D19), [`XB-D20`](../reference/pi-extension-store-builds.md#XB-D20), [`XB-D22`](../reference/pi-extension-store-builds.md#XB-D22), [`XB-D27`](../reference/pi-extension-store-builds.md#XB-D27), [`XB-D42`](../reference/pi-extension-store-builds.md#XB-D42), [`XB-D58`](../reference/pi-extension-store-builds.md#XB-D58), and [`PF-D93`](../reference/patched-forks.md#PF-D93). | **Owner ruling** (verbatim above & `ff86372d6`, 2026-12-21) | 2026-12-21 | no |
| <a id="LUP-D1"></a>`LUP-D1` | **Implementation shape for boolean-only `agent_updates`.** Reuse `packBoolPolicyProblem` in `internal/config/agentupdates.go` (matching `host_floor`) so any non-boolean value — including `"next-launch"` and `"launch"` — fails config validation with a plain fatal error listing `true or false, or a table that maps pack names to true or false` and zero mention of `next-launch` as a former mode. Remove `AgentUpdatesAtLaunch`, `AgentUpdatesNextLaunch`, `PackTimingDecision`, `agentUpdatesRefreshTiming`, `updateTiming`, `timingAtLaunch`, `timingNextLaunch`, and the `REFRESH_TIMING=next-launch` detached refresh branch in `internal/entrypoint/prelaunchrefresh.go`. | *Designer decision under [`LUP-R1`](#LUP-R1), reversible by owner.* | 2026-12-21 | no |
| <a id="LUP-D2"></a>`LUP-D2` | **Optional proactive background pre-warming without launch-time offline delivery.** Replace `treeUpdateTiming(f) == timingNextLaunch` and `forkUpdateTiming(f) == timingNextLaunch` eligibility checks in `internal/cli/preparationscheduler.go` (`preparationEligible`, `refreshPreparationSubscriptionsUnder` — called directly by the scheduler loop at line 565 and wrapped by `refreshPreparationSubscriptions` — and `preparationAdmissionGuardUnder`), `internal/cli/preparationforks.go` (`preparationForkEligible`), and `internal/cli/shareddemand.go:540` with `run.PatchedForkHold(f) == ""` (matching `internal/cli/programcapturescheduler.go`'s `entrypoint.PackPolicyAllows(config.AgentUpdatesWire(), in.Owner)`). `registerTreePreparationScoped` and `registerForkPreparation` record eligible subscriptions and wake an already-running scheduler if live, without auto-spawning the persistent scheduler on ordinary tree/fork launches; users opt in and control pre-warming via `yolo pack prepare start`, `stop`, and `status`. Update `internal/cli/preparationstatus.go:214` to `"No eligible background preparations are registered; nothing was started."` and `internal/cli/programcapturedemand.go:108` to name `yolo config set agent_updates true --user`. | *Designer decision under [`LUP-R1`](#LUP-R1), reversible by owner.* | 2026-12-21 | no |
| <a id="LUP-D3"></a>`LUP-D3` | **Removal boundary for detached `next-launch` failure reconciliation.** Remove offline `next-launch` delivery (`servingTreeOf` offline branch in `internal/cli/treedelivery.go`), `TestPatchActorNextLaunchConcreteFailureStaysOffline` (`internal/cli/patchedactorfollowup_test.go`), launch-side `noteBackgroundOutcome` one-time notices, `backgroundResolution`, `backgroundAuthorityUnavailable`, `backgroundPatchFailureFromOutcome`, and `backgroundPatchFailureFromSaid` (`internal/cli/backgroundadvance.go`, `internal/cli/patchedadvance.go`). Retain only minimal scheduler phase/status persistence required by `internal/cli/preparationscheduler.go` and `yolo pack prepare status`, with zero detached failure reconciliation or offline launch authority reads. | *Designer decision under [`LUP-R1`](#LUP-R1), reversible by owner.* | 2026-12-21 | no |
| <a id="LUP-D4"></a>`LUP-D4` | **Self-spawned shared-demand wait logging (`internal/cli/shareddemand.go:286`).** Observe whether an external worker already holds `worker.lock` (`sharedDemandHolder(dir)`) *before* `registerSharedDemand` spawns this process's own `--shared-demand` worker. Emit `"%s: waiting for a build another yolo started (pid %d). Interrupting stops this wait only"` only when joining an already-running external worker (`pid > 0` observed prior to self-spawn); when this process spawned its own `--shared-demand` worker (including from `preparationscheduler.go` or a foreground launch with no preexisting holder), do not log `"waiting for a build another yolo started (its worker is starting)"`. | *Designer decision under [`LUP-R1`](#LUP-R1), reversible by owner.* | 2026-12-21 | no |
| <a id="LUP-D5"></a>`LUP-D5` | **Reference cleanup boundary across `internal/`, `userguide/`, `packs/`, and `docs/`.** Remove all `next-launch` references across `internal/` (including `internal/cli/config_ref.txt`), `userguide/`, and `packs/` so `rg 'next-launch' internal/ userguide/ packs/` returns empty except negative tests asserting `"next-launch"` is rejected as an invalid config value. Under `docs/`, remove `next-launch` as a live mode from active prose and settings tables, while preserving immutable dated historical witness logs (`docs/lab-reports/2026-12-16-mac-v023-witnesses/*.txt`), dated historical audit snapshots (`docs/plans/milestone-reset-audit-2026-12-19.md`), and historical Decision Ledger rows explicitly marked superseded on 2026-12-21 by [`LUP-R1`](#LUP-R1). | *Designer decision under [`LUP-R1`](#LUP-R1), reversible by owner.* | 2026-12-21 | no |
