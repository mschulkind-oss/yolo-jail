---
title: "Automatic store maintenance must outlive the last launch"
date: 2026-10-28
tags: [storage, retention, design]
summary: "Automatic retention of recoverable environment artifacts using family-specific safety authority, hourly user-level host scheduling (GC-D2), bounded capture budgets and pressure-overridable age windows (GC-D3), explicit durable pins (GC-D4), evidence-based staging abandonment (GC-D5), and manual prune composition (GC-D6). Designer decisions GC-D2–GC-D6 are reversible by the owner."
status: accepted
stage: DECIDED
depends-on:
  - ../research/automatic-store-gc-advisory-20261028.md
next: "Complete docs/design/automatic-store-gc-plan.md against the current tree (design accepted 2026-12-02; OQ-GC1–OQ-GC3 settled as designer decisions GC-D2–GC-D4, reversible by the owner); resolve safety contracts before any build"
---

# Automatic store maintenance must outlive the last launch

**Status:** 2026-12-21 (amended for [GC-D5](#GC-D5)–[GC-D6](#GC-D6); prior audit at `9049f7dc3`). [OQ-GC1](#OQ-GC1)–[OQ-GC3](#OQ-GC3) are settled 2026-12-02 as designer decisions [GC-D2](#GC-D2)–[GC-D4](#GC-D4), and [GC-D5](#GC-D5)–[GC-D6](#GC-D6) are settled 2026-12-21 as designer decisions (all reversible by the owner); original evidence packet at `e02bb526bc`.

> **In short.** Yolo automatically retires recoverable environment artifacts, using each family's own safety authority, even when the user stops launching jails. A scheduler supplies opportunities, not permission to delete.

**Why it matters.** Routine manual pruning is unacceptable to the owner ([GC-D1](#GC-D1)); one retained capture per changing identity does not bound disk growth.

**The shape.** Producer events, quiet launch housekeeping and hourly user-level host recurrence feed one coordinator that plans bounded batches purely and delegates guarded retirement to each family's authority.

**Cost.** User-level scheduler lifecycle, cooperative reader protection and migration fencing; some offline cache hits become rebuilds or safe admission refusals.

**Start at [Safety before recurrence](#safety-before-recurrence)** — today's generic capture sweep cannot simply become periodic.

**Needs your ruling:** None. Every question is settled ([Decision Ledger](#decision-ledger)); [GC-D2](#GC-D2)–[GC-D6](#GC-D6) are designer decisions that the owner may overturn.

**Reads with:** [independent advice and audit](../research/automatic-store-gc-advisory-20261028.md), [companion seed](automatic-store-gc-plan.md) (not an implementation hand-off until a planner completes it).

---

## Requirement and boundaries

**The settled owner requirement is automatic maintenance** ([GC-D1](#GC-D1)), not an inspection command or a checklist the owner must repeatedly execute. Yolo manages an agent's environment per workspace; confinement is an attribute of that environment, not the organizing principle for retention ([charter](../reference/what-yolo-is.md#the-one-sentence-answer)).

This design covers yolo-owned recoverable installations, build artifacts and generations. Capture here means an installation or fork build, **not a conversation**. It does not authorize deleting credentials, agent state, workspace worktrees, adoption archives, non-owned tool caches or arbitrary host Nix closures. It promises neither a disk-full impossibility nor a physical-reclaim quantity. No measured 12 GB claim exists.

The scheduling domain ([GC-D2](#GC-D2)), initial numeric capture bounds ([GC-D3](#GC-D3)) and durable-pin rule for historical exact keys ([GC-D4](#GC-D4)) are settled as designer decisions (2026-12-02, reversible by the owner). Numeric defaults are unmeasured initial hypotheses and remain revisable once observed on real hosts.

## Current evidence and promises amended

The original evidence packet and independent advisory opinions are preserved in the [research record](../research/automatic-store-gc-advisory-20261028.md#frozen-source-packet). Audited facts at `9049f7dc3` (2026-12-02):

- `Program` includes `Compatibility` for ordinary captures and `Fork` for patched ones; `Select` ranks by **receipt time**, not use, trusting only host-written receipts whose key names the entry ([selection](../../internal/capture/select.go#L40-L62), [ordering](../../internal/capture/select.go#L248-L261)). One winner per identity bounds neither identities nor bytes.
- `PruneSupersededCaptures` uses the complement of selection ([generic GC](../../internal/capture/gc.go#L163-L198)), while exact recipe/good-build readers and explicit keyed materialization also exist ([exact readers](../../internal/cli/patchedadvance.go#L3668-L3742), [keyed route](../../internal/cli/capturematerialize.go#L153-L171)).
- Admission precedes receipt append ([ordinary admission](../../internal/cli/programcapture.go#L20-L151)); generic deletion does not join that publication fence. Marker-first deletion can strand a tree outside normal candidate enumeration ([deletion](../../internal/capture/gc.go#L232-L246), [enumeration](../../internal/capture/store.go#L475-L501)).
- Captures remain explicitly excluded from the launch slot ([housekeeping](../../internal/cli/run/housekeeping.go#L217-L241)). Logical walks do not measure unique allocation or assured reclaim ([inventory walk](../../internal/cli/stores/walk.go#L44-L119)).

As designer decisions reversible by the owner, [GC-D2](#GC-D2) supersedes [A6](../reference/disk-footprint.md#why-its-this-way) and [OQ-YW1](../reference/central-yolo-watcher.md#OQ-YW1) (which prohibited general periodic reclaim), and [GC-D3](#GC-D3) supersedes [OQ-PD17](../reference/program-delivery/rulings.md#OQ-PD17)'s K=1/no-age/no-reference-index premise (ruled 2026-09-04) because the reader and identity premises changed. [Disk-footprint safety/backfill principles](../reference/disk-footprint.md#principles) and [image retention](../reference/image-retention.md) remain preserved. Existing reference documents remain authorities for current software until this design is built and graduated.

## Safety before recurrence

**P1. Unknown means retain.** Failed runtime queries, unreadable receipts, missing ownership or unresolved readers block only the affected family/dependency set, never become proof of absence.

**P2. Publication is an obligation, not a time grace.** An immutable publication obligation spans admission through attribution and establishment of consumer references. It cannot disappear between a completion marker and receipt append. A crashed producer is reconciled using durable intent plus producer/backend evidence; age alone cannot abandon it.

**P3. Reader protection and retirement share a fence.** A **retirement fence** *(coined here)* is the serialization boundary joining acquisition/release of a reader obligation with the final eligibility check and transition to deletion; it is not a use timestamp or an unrelated GC lock. Materialization, lazy handed keys, exact-key access and good-build recovery are protected until their independent destination or continuing obligation is safely established/released. Current pointers and live references always remain protected.

**P4. Computed winners are not perpetual pins.** An old identity's computed winner becomes eligible once every real obligation disappears. Lasting exact-key access requires a **durable pin** *(coined here)*: an explicit promise to retain a content key, not a historical receipt ([GC-D4](#GC-D4)). Pins count against accounting and are never overridden by pressure.

**P5. One deletion protocol.** Manual prune, writer retirement and automatic passes all join the same guarded path. One maintenance writer per store holds a nonblocking pass lock; family authority performs the final recheck under the retirement fence. Busy locks defer; producer concurrency is allowed only through the cooperative publication/reference protocol. Stable lock ordering is engineering work, not a policy choice.

**P6. No privilege expansion.** Use established rootless namespace cleanup rights where available. Do not request sudo, boot a stopped guest, enable lingering or alter host services to meet a target. Unsafe old callers must be excluded or isolated from the automatic namespace before deletion is enabled.

## Coordinator and family authority

The design separates pure planning from effectful retirement:

- **Coordinator (pure planning + pacing):** coalesces requests, reads each family's snapshot of candidates, obligations and pressure, plans a bounded work batch from policy rules alone, and tracks health/debounce/retry state.
- **Family authority (effectful shell):** proves ownership, regeneration eligibility and reader safety, rechecks protection under the retirement fence, and performs retirement through its established backend. Shared reporting and a receipt adapter do not create a universal liveness oracle.

| Family | Authority and retained policy |
| :--- | :--- |
| Captures | Cooperative publication/reference fence; materializers, exact/lazy/handed keys, good builds, durable pins and current pointers protected. Only unneeded artifacts with demonstrated bounded regeneration are automatic candidates. |
| Runtime images | Current workspace pointers plus runtime live veto; unknown declines, removal never forced; no new global image count or undo buffer. |
| Image GC roots | Existing seven-day fresh-launch floor for nonlive roots; live roots always protected; root release is not closure reclamation. |
| Flake generations / pack trees | Current/mounted sources, running host-helper executables (`procExes`), delivery records and launch/backend known-gone checks; runtime or process-table uncertainty retains. |
| Embedded pack trees | Held/unknown leases retained; exclusive-lease retirement; legacy missing-lease final trees remain conservative. |
| Managed in-jail Nix roots | Separate registry/cap/watcher authority; this design does not resolve the reference's unmeasured registration/GC fence. |
| Host Nix / non-owned / durable state | No automatic authority expansion; explicit opt-in host Nix policy and durable/non-owned exclusions remain. |

Family evidence (audited at `9049f7dc3`): [image rules](../reference/image-retention.md), [root registry limitations](../reference/in-jail-nix-roots.md#the-handoff-fence), [generation reaper](../../internal/flakebundle/flakebundle.go#L188-L263), [embedded leases](../../internal/prune/embeddedtrees.go#L195-L280), [handed keys](../../internal/cli/run/forkhanded.go#L231-L273), [build workspace known-gone checks](../../internal/cli/forkbuild.go#L95-L214).

## Scheduling lifecycle and availability

Yolo uses **hourly user-level host recurrence**, plus producer events and the existing quiet after-attachment launch slot ([GC-D2](#GC-D2), designer decision reversible by the owner).

Lifecycle:

1. Yolo installs and enables its own user scheduling registration as part of the managed host lifecycle, updates it with launcher upgrades, and disables/removes it with opt-out or uninstall. Interrupted setup is detected and repaired automatically on the next managed host opportunity; setup never becomes recurring manual maintenance.
2. Producer publication/reference release coalesces a request within **1 minute**. A launch requests the quiet pass after attachment without waiting for it; launch exit is an additional opportunity only with known-gone consumer evidence, never the sole release witness.
3. A `launchd` user agent on macOS or `systemd` user timer/service where available on Linux requests a pass **hourly**, with catch-up on scheduler startup, login, resume and upgrade. It keeps neither a privileged nor a continuously resident daemon.
4. Reclaimable backlog schedules continuation after **1 minute**; transient failures back off up to **15 minutes**. Persistent unknown/protected conditions get hourly rechecks, never a hot loop. Concurrent requests coalesce; cancellation preserves progress and obligations.
5. Opt-out stops future automatic requests and cooperatively cancels ongoing work at a safe boundary; it does not erase pending retirement state. Re-enable resumes it. Host recurrence uses only existing backend access for guest work; an unavailable guest defers.

**Availability is qualified:** logged-out users or absent user scheduling services have no recurrence. No privileged service, lingering, crontab fallback or manual scheduler setup is implied. A scheduler-unavailable installation reports degraded event/launch-only maintenance and retries registration when the host lifecycle next permits. Continuous logged-out coverage is not promised.

## Policy and accounting

Initial baseline bounds ([GC-D3](#GC-D3), designer decision reversible by the owner) are **unmeasured hypotheses**, revisable once measured on real hosts. GiB means 2³⁰ bytes; MiB means 2²⁰ bytes.

| Control | Initial baseline |
| :--- | :--- |
| Capture logical bytes, high / target | **24 GiB / 18 GiB** per machine capture store |
| Complete capture keys, high / target | **1,000 / 750** globally, not per identity; shared content keys count once |
| Unpinned unused captures | **30 days** since verified use; old superseded entries have a **7-day** comfort window |
| Free-space pressure | Available space below **max(2 GiB, min(10 GiB, 5% of filesystem capacity))**; recovery target trigger + **2 GiB**, best effort |
| GC-specific metadata | **64 MiB** target; coalesced timestamps, active indices and bounded completed summaries, never canonical evidence truncation |
| Pass work | **30 seconds cooperative runtime**, **1,000 filesystem operations**, **16 retirement starts** maximum |

Policy order: recover already-authorized deletion backlog and proven-dead staging; then eligible superseded least-used captures; then other unpinned reconstructible captures, including old winners. Under ordinary conditions apply the age windows; byte, count and free-space pressure override those windows, **never protection, durable pins or uncertainty**. Empty stores are a quiet no-op. A key serving several identities remains protected if any obligation needs it. Malformed or missing use evidence is unknown, not ancient; historical receipt time is never relabeled as use. Unreadable selection in a store snapshot supersedes nothing (`P1`).

**Manual `yolo prune` composition ([GC-D6](#GC-D6), designer decision reversible by the owner).** Manual `yolo prune` executes `storegc.PlanPass` with `storegc.DefaultPolicy()` through the same guarded retirement path as automatic passes (`P5`), honoring durable pins, live/handed keys (`ProtectedCaptureKeys`), and `P1`. Manual `yolo prune` retains its immediate superseded-capture sweep so an explicit operator run can reclaim fresh superseded downloads without waiting out the 7-day automatic comfort window; the `GC-D3` pass deduplicates keys already handled by the superseded sweep, keeps dry-run strictly read-only, reports under `--apply` only keys whose retirement the retirement fence actually authorized (reporting fence-declined keys as retained / not removed), and adds both retired bytes and retired entry counts consistently to human and JSON totals.

Account for **staging, pending admission, deletion backlog, GC metadata and protected/unknown legacy bytes**, not just complete entries. Walks retain partial/unknown labels. Logical accounting includes shared file lengths, so compare it separately from unique/shared allocations and observed available space. Reflinks, hardlinks, image layers and released roots make logical removal an unreliable physical-reclaim promise. Unknown-size entries are never counted as zero or silently admitted as bounded.

If protected/unknown bytes alone exceed limits, retain them, stop discretionary prewarming and new cache admissions, and report protected overage. Existing viable launches continue. A required new build fails safely when no temporary capacity can be reserved, with a storage reason and a next step; neither vendor fallback nor unknown-size production demonstrates bounded regeneration. A fallback rebuild obeys admission policy too. Required correctness metadata that cannot fit blocks new obligations, not protection of existing ones. Recovery-space reservation is best effort, not a hard filesystem quota.

## Retirement, crashes and disk-full recovery

The state sequence is **protected publication → available → durably retiring → payload removed → completed bookkeeping**. An abandoned producer is a separate evidence-based branch, not a timeout transition. Retirement intent preserves immutable key/provenance and obligations across restart, including same-key re-admission.

- **Recheck then record:** under the shared fence verify every family protection, record resumable retirement, then remove payload. Losing a marker or moving a tree is not by itself permission to delete. Do not begin if necessary locks, intent or reference recording fail.
- **Enumerate independently:** complete entries, pending publication, markerless pending/deleting trees, staging and unexplained legacy trees each have bounded fair cursors. A normal completion-marker scan cannot recover all of them.
- **Incremental cleanup:** arbitrary large trees consume bounded operations per pass and resume fairly; a deletion-count limit is not a byte convergence proof. Oversized objects are never permanently skipped. Blocked filesystem calls can exceed the cooperative deadline.
- **Metadata and locks:** compact only disposable GC summaries/index state. Preserve canonical receipts, manifests and drift evidence required by readers. Never unlink an acquirable lock file while an old inode may still be held; require true protocol exclusion or bounded stable lock infrastructure.
- **Full disk:** failure to write progress/debounce does not mark completion. Resume previously authorized deletion only when identity and protections remain verifiable. Rename can fail even on a full filesystem; there is no zero-free-block success guarantee. If use/reference recording fails, do not proceed as though nothing uses the entry.
- **Retry and visibility:** lock, permission, runtime and scheduler failures retain and retry at the stated pace without a new launch where recurrence is available. Routine success stays quiet in the launch terminal; changing pressure, admission and recovery failures get rate-limited health notices with a safe next step.
- **Proven-dead staging and deletion-backlog accounting ([GC-D5](#GC-D5), designer decision reversible by the owner):** under `P2`, age alone never abandons a staging directory (`captures/auto/staging/<id>`). Reclaiming an automatic-namespace staging directory requires two durable pieces of evidence:
  1. A non-unlinked per-staging producer lease lock under `captures/auto/locks/` (held exclusively via `flock` by the host producer from staging creation until admission or cleanup returns, and released automatically by the kernel on process crash), paired with a durable staging intent record under `captures/auto/gc/staging/<id>.json` declaring whether the workspace is `host`-only or `jail`-backed (and recording the resolved backend runtime and jail name once a capture jail is dispatched).
  2. For `host`-only staging, acquiring the producer lease lock nonblocking proves the producer is gone. For `jail`-backed staging, acquiring the producer lease lock nonblocking proves the host producer is gone, and the workspace is proven dead only when its jail launch lock is acquirable, its keeper is not alive, and either no backend runtime was recorded (producer crashed before dispatch) or the recorded backend confirms the jail is absent (`macos-user` requires launch-lock/keeper absence; container runtimes require a known-absent container query). Any unreadable intent or failed runtime query retains the staging tree (`P1`).
  Guarded removal holds the producer lease lock, removes the tree through the store's namespace-aware `clearStaging` path (`Store.InNamespace`, `P6`), and deletes the staging intent record only after the tree is gone. Unmarked `captures/auto/staging/<id>` trees lacking a durable staging intent record, as well as legacy top-level `captures/entries/` and `captures/staging/` outside `captures/auto/`, remain counted in accounting and conservatively retained (`P1`, `P2`, `P6`). Durable retirement intents (`captures/auto/gc/retiring/*.json`) are measured in store snapshots as `KindBacklog` (`Authorized: true`) so `storegc.PlanPass` accounts for backlog bytes and plans Phase-0 recovery ahead of new retirements.

## Old state and mixed versions

Automatic enablement requires actual protocol exclusion or namespace isolation of incompatible readers/mutators; a new version marker does not make old software cooperate. New objects carry durable publication obligations and explicit regeneration classification. Legacy backfill reads named receipts, manifests, delivery, build and runtime evidence and migrates only what it can prove safe under exclusion. Unresolved objects remain retained and counted.

A 24-hour attribution grace or an acquirable lock cannot prove absence of a publisher or legacy reader. Rootless ownership uses established namespace cleanup rights, with no new privileges. Irrecoverable legacy ownership/evidence cases are explicit exceptions with an actor and remedy, **not routine manual maintenance**. Lasting exact-key availability after live obligations release requires an explicit durable pin ([GC-D4](#GC-D4)); conservative legacy migration preserves unresolved entries until proved safe to migrate.

## Alternatives, costs and risks

| Alternative / risk | Disposition or cost |
| :--- | :--- |
| Writer plus launch only | Rejected as complete solution: no idle catch-up after crashes, age eligibility or consumer disappearance. Kept as useful triggers alongside hourly recurrence ([GC-D2](#GC-D2)). |
| Debt-armed one-shot timer | Rejected ([GC-D2](#GC-D2)): smaller dormant lifecycle, but incomplete without proofs that future eligibility, last-consumer release and pre-recording crashes always arm work. |
| Schedule generic prune unchanged | Rejected: exact-reader, publication and markerless safety gaps remain. |
| One liveness oracle / force quotas | Rejected: different family authority and protected overage make it unsafe. |
| Permanent privileged service | Rejected: outside yolo's authority; user-domain gaps remain explicit rather than silently widening privileges. |
| Preserve historical exact keys by default | Rejected ([GC-D4](#GC-D4)): unbounded historical keys recreate unbounded store growth and force earlier admission refusals. |
| Rebuilds and offline misses | Accepted trade-off ([GC-D3](#GC-D3)): bounded automatic eviction reduces offline cache availability; durable pins trade bytes for certainty. |
| Conservative legacy retention | Accepted cost: may prevent immediate recovery of existing disk growth; no numerical reclaim is promised. |
| Scheduler/protection complexity | Accepted cost: adds lifecycle and correctness metadata; rollout begins with classification, then protocol-compliant cleanup, then provable legacy backfill. |

> [!WARNING]
> The independent advisory opinions in the [research record](../research/automatic-store-gc-advisory-20261028.md#synthesis-comparison-and-unresolved-advice) are conceptual advice, not verified software. In particular, K=1 winner protection conflicts with winner eviction, deletion-count limits do not bound byte convergence, 24-hour attribution graces do not prove reader absence, and same-filesystem rename is not guaranteed at zero free blocks. The planner completing [`automatic-store-gc-plan.md`](automatic-store-gc-plan.md) must ground every safety contract against the current tree rather than building from advisory opinions.

## Observable acceptance

Acceptance requires observing all of these after implementation, with platform availability stated:

- With no new launches, eligible idle backlog drains fairly; future age eligibility and crash recovery get another attempt.
- Thousands of changing ordinary `Compatibility` identities do not create perpetual winner pins; byte, count and metadata policies include staging and deletion backlog.
- Paused admission before attribution, exact materialization, good-build recovery and lazy handed readers survive concurrent manual, writer and automatic retirement.
- Restart after retirement or marker loss resumes payload cleanup; unknown runtime/evidence and zero-space metadata failures preserve protection.
- Incompatible old callers cannot enter automatic namespaces; unresolved legacy bytes remain visible and count toward admission constraints.
- Protected overage never forces deletion or fails a viable existing launch; new required builds fail safely when necessary.
- Inspection distinguishes candidate, protected, unknown and deferred logical bytes, backlog age, scheduler health, last/next attempt, root releases and observed free-space changes; routine success is quiet.

Lock/data-structure factoring, stable candidate tie ordering, error wording and cursor encoding are delegated engineering decisions subject to these behaviors. A completed implementation plan and safety validation precede any build permission.

## Open Questions

None. Every filed question is settled in the [Decision Ledger](#decision-ledger) ([OQ-GC1](#OQ-GC1) / [GC-D2](#GC-D2), [OQ-GC2](#OQ-GC2) / [GC-D3](#GC-D3), [OQ-GC3](#OQ-GC3) / [GC-D4](#GC-D4), [GC-D5](#GC-D5), and [GC-D6](#GC-D6) are designer decisions that the owner may overturn).

## Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="GC-D1"></a>**GC-D1** | *Owner ruling (2026-10-28).* Automatic maintenance of stores such as captures; no routine manual pruning to stop disk growth. Owner: *"have our designer pair work out a design for automatic GC of stores like this capture. I don't want to have ot run manual steps to stop my disk from filling up."* (No numeric quota, scheduler or broader deletion authority was ruled in that ask.) | 2026-10-28 | [Requirement and boundaries](#requirement-and-boundaries) | Built (2026-12-05) |
| <a id="GC-D2"></a><a id="OQ-GC1"></a>**GC-D2 ([OQ-GC1](#OQ-GC1))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — hourly user-level host scheduling, enabled by yolo with opt-out**, alongside producer events (1-minute coalesce) and the quiet after-attachment launch slot (`launchd` user agent on macOS, `systemd` user timer/service where available on Linux; no sudo, lingering, crontab fallback or booted stopped guest). Supersedes [`disk-footprint.md`](../reference/disk-footprint.md#why-its-this-way) A6 and [OQ-YW1](../reference/central-yolo-watcher.md#OQ-YW1) for user-level store maintenance. Rejected alternative: **B** (debt-armed one-shot timer only for recorded unfinished work leaves future age eligibility, crash-before-arming and last-consumer release uncovered without extra arming proofs). | 2026-12-02 | [Scheduling lifecycle and availability](#scheduling-lifecycle-and-availability) | Built (2026-12-05) |
| <a id="GC-D3"></a><a id="OQ-GC2"></a>**GC-D3 ([OQ-GC2](#OQ-GC2))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — 24 GiB high / 18 GiB target capture logical bytes, 1,000 high / 750 target global complete keys, 30-day unused / 7-day superseded age windows, free-space pressure below `max(2 GiB, min(10 GiB, 5% capacity))` recovering best-effort to `+2 GiB`, and 64 MiB disposable GC metadata target**, as revisable unmeasured initial defaults. Pressure overrides age windows only, never protection, durable pins or uncertainty; protected overage constrains new admissions while viable launches continue. Supersedes [OQ-PD17](../reference/program-delivery/rulings.md#OQ-PD17)'s K=1/no-age/no-reference-index premise. Rejected alternative: **B** (preserving unused winners longer or raising the budget trades bounded disks for more offline hits and earlier admission failures). | 2026-12-02 | [Policy and accounting](#policy-and-accounting) | Built (2026-12-05) |
| <a id="GC-D4"></a><a id="OQ-GC3"></a>**GC-D4 ([OQ-GC3](#OQ-GC3))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — lasting exact-key availability after all live obligations release requires an explicit durable pin.** Live/lazy/handed/good-build/materializing/current and unresolved legacy obligations remain automatically protected without a pin; unpinned regenerable history becomes eligible under [GC-D3](#GC-D3), while durable pins count against accounting and are never overridden by pressure. Rejected alternative: **B** (preserving historical exact-key availability by default retains released keys indefinitely and constrains new admissions). | 2026-12-02 | [Safety before recurrence](#safety-before-recurrence), [Old state and mixed versions](#old-state-and-mixed-versions) | Built (2026-12-05) |
| <a id="GC-D5"></a>**GC-D5** | *Designer decision (2026-12-21, reversible by the owner).* **Evidence-based staging abandonment and backlog snapshot accounting.** Automatic staging removal (`captures/auto/staging/<id>`) requires a non-unlinked per-staging `flock` producer lease lock under `captures/auto/locks/` plus a durable `captures/auto/gc/staging/<id>.json` intent record (`host` or `jail`), and for `jail`-backed staging also requires acquirable jail launch lock, dead keeper, and known-absent backend container (or pre-dispatch absence of a runtime record); removal runs through `clearStaging` (`Store.InNamespace`, `P6`). Unmarked `auto/staging/` and legacy top-level `captures/entries/` and `captures/staging/` remain counted and conservatively retained (`P1`, `P2`, `P6`). Durable retirement intents (`captures/auto/gc/retiring/*.json`) are measured in snapshots as `KindBacklog` (`Authorized: true`) for Phase-0 recovery, and unreadable selection supersedes nothing (`P1`). Rejected alternatives: age/mtime TTL on staging (violates `P2`); treating `.fork-build-run-returned` alone as dead without a producer lease lock (races with post-jail admission). | 2026-12-21 | [Retirement, crashes and disk-full recovery](#retirement-crashes-and-disk-full-recovery), [Policy and accounting](#policy-and-accounting) | — |
| <a id="GC-D6"></a>**GC-D6** | *Designer decision (2026-12-21, reversible by the owner).* **Manual `yolo prune` joins the `GC-D3` guarded retirement path (`P5`) alongside its immediate superseded-capture sweep.** `yolo prune` deduplicates entries between the superseded sweep and the `GC-D3` `storegc.PlanPass` pass, keeps dry-run read-only, reports under `--apply` only fence-authorized retirements (marking fence-declined keys as retained / not removed), and keeps human and JSON byte/count totals consistent. Rejected alternative: replacing manual `yolo prune`'s immediate superseded sweep with `GC-D3`'s 7-day comfort window (prevents explicit operator reclaim of fresh superseded multi-gigabyte captures). | 2026-12-21 | [Policy and accounting](#policy-and-accounting) | — |
