---
title: "Automatic store GC: build hand-off"
date: 2026-12-02
tags: [plan, storage, retention]
summary: "Tree-grounded implementation hand-off for automatic store maintenance: cooperative capture retirement fence, resumable cleanup, pure policy coordinator, multi-family authority wiring, user-level host scheduling, durable pins, and inspection."
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Tasks t1–t7 in order (safety fence and resumable capture retirement first, then pure coordinator/policy, multi-family wiring, user-level host scheduler, inspection/pins, and acceptance/docs)"
depends-on:
  - automatic-store-gc.md
---

# Automatic store GC: build hand-off

**Design stamped at:** `eda34c709ef10e944532e62c936772f54471c384` (2026-12-02)

**Written against:** `eda34c709ef10e944532e62c936772f54471c384`, 2026-12-02 (amended 2026-12-21 for `GC-D5`–`GC-D6` and `GC-D3` 24/18 GiB alignment). Planning only; no runtime changed by this document. **Design:** [automatic-store-gc.md](automatic-store-gc.md) (`GC-D1`–`GC-D6` settled; `GC-D2`–`GC-D6` are designer decisions reversible by the owner). Precedence: the design wins on behavior; the tree wins on cosmetic facts; this plan is advice and is first to be wrong. Never twist code to match an overtaken plan. Stop and report without committing if a named seam disappears, a proposed red test is not red for the stated reason, someone else's file is dirty, a fix crosses a task's fence, or an out-of-scope gate fails.

## Map

| Path | Change |
| :--- | :--- |
| `internal/capturerecords/` (new) or shared receipt-reader leaf, `internal/entrypoint/capturereceipt.go`, `internal/cli/capturematerialize.go` | Give `captureRecords` one dependency-clean reader home reachable from `internal/cli`, `internal/cli/run`, `internal/prune`, and `internal/storegc` without pulling `internal/config` into `internal/capture` or `internal/prune`. |
| `internal/capture/store.go`, `gc.go`, `select.go`, `fence.go` (new), `retire.go` (new), `pins.go` (new), `backfill.go` (new) | Automatic-GC namespace/protocol exclusion; stable flock-based retirement fence (`pidlock` / fixed lock infrastructure, never unlinking acquirable lock files); durable publication and reader obligations; durable pins (`GC-D4`); coalesced verified-use tracking; resumable retirement state machine (`protected publication → available → durably retiring → payload removed → completed bookkeeping`); independent bounded fair cursors; conservative legacy backfill; unified guarded deletion (`P5`). |
| `internal/cli/programcapture.go`, `capturematerialize.go`, `patchedadvance.go`, `forkbuild.go`, `autocapture.go`, `shareddemand.go`, `internal/cli/run/forkhanded.go` | Wire ordinary admission, keyed/exact materialization, `resolveForkBuild`/`resolvePatchedBuild`/`recoverGoodBuild`, `reapOthers`/`reapOne`, and `HandedForkKeys` onto the shared retirement fence, durable publication/reader obligations, and protected-overage admission control. |
| `internal/storegc/` (new: `coordinator.go`, `policy.go`, `accounting.go`, `families.go`, `scheduler.go`, `scheduler_darwin.go`, `scheduler_linux.go`, `scheduler_other.go`, `health.go`) | Pure planning + pacing coordinator; capture policy and accounting (`GC-D3`); disposable metadata compaction (64 MiB target); effectful family authority adapters (captures, runtime images, image GC roots, flake generations/pack trees, embedded pack trees); user-level host scheduler lifecycle (`launchd` user agent on macOS, `systemd` user timer/service on Linux; `GC-D2`); rate-limited health state. |
| `internal/prune/prunecmd.go`, `internal/cli/commands.go`, `internal/cli/run/housekeeping.go` | Route manual `yolo prune`, launch housekeeping (`runHousekeeping`, `runMacosUserHousekeeping`), and 1-minute coalesced producer triggers through the coordinator and unified nonblocking pass lock (`HousekeepingPassLockPath`) + family retirement fences. |
| `internal/config/storemaintenance.go` (new), `config.go`, `validate.go`, `workspacescope.go`, `workspacescopefacts.go`, `writtendefaults.go`, `inherit.go`, `internal/changetiming/changetiming.go`, `internal/cli/config_ref.txt` | User-scope-only `store_maintenance` opt-out boolean (default `true`, refused in workspace scope), matching `update_check`'s exact registration points. |
| `internal/cli/internal.go`, `internal/cli/capture.go`, `internal/cli/update.go`, `Justfile`, `scripts/` | Hidden `yolo internal store-gc` maintenance entrypoint; durable pin CLI (`yolo capture pin|unpin|pins`); managed host lifecycle scheduler install/repair/upgrade/opt-out/uninstall hooks. |
| `internal/cli/stores/stores.go`, `inventory.go`, `walk.go`, `internal/cli/check/checkcmd.go`, `section_storegc.go` (new) | Inspection distinguishing candidate, protected, unknown, and deferred logical bytes, backlog age, scheduler health (including degraded event/launch-only mode), last/next attempt, root releases, and observed free-space changes; rate-limited health notices on changing pressure/admission/recovery failures while routine success stays quiet. |
| `integration/storegc_test.go` (new), `docs/reference/disk-footprint.md`, `docs/reference/program-delivery/README.md`, `docs/reference/image-retention.md`, `userguide/` | Offline/nested acceptance suite covering observable acceptance criteria; reference and userguide updates once built (no `CHANGELOG.md` edit). |

## Reuse and engineering choices

- **Constraint (single receipt-reader home):** `captureRecords` currently lives in `internal/cli/capturematerialize.go:562`, which is why `internal/cli/run/housekeeping.go:708` explicitly excludes captures from housekeeping. `internal/capture/select.go` deliberately does not import `internal/entrypoint` (which imports `internal/config` and the validation graph) so `internal/capture` and `internal/prune` stay config-free. Extract the receipt-line reader or a small `internal/capturerecords` leaf (parsing `CaptureReceipt`/`BuildReceipt` lines with zero `internal/config` dependency) and wire every production caller (`internal/cli`, `internal/cli/run`, `internal/prune`, `internal/storegc`) through that one reader.
- **Constraint (stable lock infrastructure and lock ordering):** `internal/pidlock/pidlock.go` already uses `syscall.Flock` and never unlinks its lock file. `internal/capture/store.go` uses `pidlock.Acquire(... "entry-"+key+".lock")` and `internal/cli/programcapture.go` uses `pidlock.Acquire(... "program-"+identity+".lock")`; `internal/cli/run/housekeeping.go` uses `HousekeepingPassLockPath()` (`housekeeping-pass.lock`, nonblocking per pass) and `HousekeepingLockPath()` (`housekeeping.lock`, per-deletion bracket). Never unlink an acquirable lock file while an old inode may still be held (`P5`). Use a fixed, bounded lock hierarchy (store-level pass lock → store-level retirement fence lock / bounded bucket lock → entry CAS lock) documented and pinned by tests so producer concurrency, manual prune, writer retirement, and automatic passes cannot deadlock or race across unlinked inodes.
- **Constraint (protocol exclusion for mixed versions):** A version marker file alone does not make an older yolo binary cooperate (`P6`, Old state and mixed versions). Isolate the automatic-GC-managed capture namespace (e.g. a dedicated managed entries/protocol layout or exclusive store generation) so older binaries cannot read/mutate automatic entries without the cooperative fence, while legacy entries remain readable, counted in accounting, and migrated conservatively by backfill only when proved safe under exclusion.
- **Constraint (family authorities stay separate):** Do not build a universal liveness oracle. Keep existing family authorities intact and adapt them into the coordinator:
  - Captures: new cooperative fence + resumable retirement (`internal/capture/`).
  - Runtime images: `internal/prune/autoreap.go`, `internal/prune/currentimages.go` (workspace pointers + runtime live veto; unknown declines, never force).
  - Image GC roots: `internal/prune/imageroots.go` (existing 7-day fresh-launch floor for nonlive roots; live roots always protected; root release reported distinctly from physical closure reclaim).
  - Flake generations / pack trees: `internal/flakebundle/flakebundle.go` (`ReapGuarded` with `procExes`), `internal/prune/agentstaging.go`.
  - Embedded pack trees: `internal/prune/embeddedtrees.go` (`PruneEmbeddedPackTrees`, exclusive-lease retirement; legacy missing-lease final trees remain conservative).
  - Managed in-jail Nix roots (`internal/nixroots` / `yolo nix-roots`) remain a separate authority; host Nix, non-owned tool caches, credentials, agent state, workspace worktrees, and adoption archives remain excluded.
- **Constraint (rootless ownership without privilege expansion):** Reuse `capture.Store.InNamespace` (wired via `captureStagingInNamespace`) for rootless subordinate-UID staging/entry cleanup (`P6`). Never invoke `sudo`, boot a stopped guest, enable `loginctl enable-linger`, or install a `crontab` fallback.
- **Constraint (user-scope opt-out config registration):** Register `store_maintenance` (user-scope boolean, default `true`) in every place `update_check` is registered (`internal/config/config.go`, `validate.go`, `workspacescope.go`, `workspacescopefacts.go`, `writtendefaults.go`, `inherit.go`, `internal/changetiming/changetiming.go`, `internal/cli/config_ref.txt`) so `TestEveryConfigKeyHasAnExplicitTimingRow`, `TestConfigRefTOMLSectionNamesTheVerbsTheCLIHas`, and workspace-scope refusal tests stay green.
- **Constraint (accounting honesty):** `internal/cli/stores/walk.go` measures apparent logical size (`lstat`, symlinks never followed) and carries `Partial` / `Unreadable` / absent-vs-unknown tri-state. Preserve that honesty in capture accounting: count staging, pending admission, deletion backlog, disposable GC metadata, and protected/unknown legacy bytes; never count unknown-size entries as zero; keep logical bytes separate from observed filesystem available space (`statfs`).
- **Advice:** Keep the coordinator's planning and policy engine (`internal/storegc/policy.go`, `coordinator.go`) strictly pure over snapshots and injected clocks so every age window, byte/count pressure override, protected-overage refusal, backoff schedule, and bounded-budget resume is deterministically testable without sleeps or containers.
- **Constraint (staging abandonment, backlog snapshots, and `yolo prune` composition — `GC-D5`, `GC-D6`):**
  - `internal/cli/storegc.go` (`storeGCPass`) already delegates to `run.RunStoreGCPass` ([`BGC-D7`](../reference/bounded-pack-and-snapshot-gc/README.md#BGC-D7), [`bounded-pack-and-snapshot-gc/coordinator-and-triggers.md`](../reference/bounded-pack-and-snapshot-gc/coordinator-and-triggers.md#unified-store-gc-coordinator-bgc-d7)), which invokes `o.capturesAuthority()`. Wiring `capturesAuthority` to execute `storegc.PlanPass` with `storegc.DefaultPolicy()` brings `yolo internal store-gc` onto the `GC-D3` capture pass; keep `capturesAuthority`'s daily `"captures"` debounce active and pin it with a test whose second pass seeds an entry that `PlanPass` would retire if the debounce gate were deleted (writing valid `capturerecords` receipts for both winner and superseded entries).
  - `capture.Store.Usage` and `capturegc.Measure` must measure durable retirement intents (`auto/gc/retiring/*.json`) as `storegc.KindBacklog` (`Authorized: true`) for Phase-0 recovery, keep unreadable `capture.Select` conservative (supersede nothing on error, `P1`), and set `DeadProven: true` on `storegc.KindStaging` entries only under `GC-D5` (acquirable non-unlinked per-staging producer lease lock under `auto/locks/` + durable `auto/gc/staging/<id>.json` intent record, plus launch-lock/keeper/known-absent-container verification for `jail`-backed staging). Unmarked `auto/staging/` and legacy top-level `captures/entries/` and `captures/staging/` remain counted and retained (`P1`, `P2`, `P6`).
  - Manual `yolo prune` (`internal/prune/prunecmd.go`) composes its immediate superseded-capture sweep with `storegc.PlanPass` + `storegc.DefaultPolicy()` under the same guarded retirement path (`P5`, `GC-D6`): deduplicate keys already covered by the superseded sweep, never mutate in dry-run, print `retired` under `--apply` only for fence-authorized retirements (marking fence-declined keys as not removed), and keep human and JSON byte/entry counts consistent.

## Traps and gates common to every implementation task

- **Event-driven tests only:** Never use sleeps or elapsed-time bounds as pass conditions. Inject clocks, fake schedulers, lock-contention hooks (`pidlock.Flock`), and filesystem-op/error fault injectors (including simulated `ENOSPC` / zero-free-block failures and mid-retirement crashes).
- **Temp-dir hygiene:** Every test runs under `scripts/tmp-leak-gate.py`; isolate HOME/TMPDIR with `t.TempDir()` / `testtmp.ChildEnv` and never leave files in `/tmp`. Resolve `EvalSymlinks(t.TempDir())` where code under test resolves symlinks (macOS `/var` → `/private/var`).
- **New packages and `flake.nix`:** Any new package under `internal/` is automatically included in `flake.nix`'s `goSrc` fileset (`cmd/`, `internal/`, `packs/`), but untracked files are invisible to Nix until `git add`. Never add a new `cmd/` binary — `yolo internal store-gc` is a hidden subcommand of `yolo`.
- **Nested-jail blindness:** Podman-in-podman forces `--net=host` and `--userns=host` and has neither native macOS `launchd` nor a host `systemd --user` session. Unit tests cover plist/unit generation, install/repair/upgrade/opt-out/uninstall state transitions, and degraded availability via injected command seams; real rootless subordinate-UID cleanup, real Linux `systemd --user` timers, and native macOS `launchd` agents require real-host or CI verification and must never be claimed from a nested jail alone.
- **No silent launch output:** Routine automatic maintenance stays quiet in the launch terminal (logging to housekeeping/GC logs); changing pressure, admission refusals, and recovery failures emit rate-limited notices with an actionable next step. Never add a quiet flag to `runFlags` (`TestTheLaunchHasNoQuietFlag`).
- **Gates per task:** Write caller-driven red tests first (ask: does it fail if I delete the production call site?); run the task's targeted `go test -short -timeout ...`; run `just format`; run `just build-dev-bundle` and nested smoke from a throwaway workspace for `cmd/`/`internal/` changes; leave full `just check-ci` and full slow integration suite to combined landing.

## Tasks

### Task t1: Shared capture-receipt reader, namespace isolation, and cooperative publication/reader retirement fence

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/capturerecords/` (new), `internal/entrypoint/capturereceipt.go`, `internal/capture/`, `internal/cli/programcapture.go`, `internal/cli/capturematerialize.go`, `internal/cli/patchedadvance.go`, `internal/cli/run/forkhanded.go`, `internal/cli/commands.go`
- **Verify:** `go test -short -timeout 120s ./internal/capturerecords ./internal/capture ./internal/cli ./internal/cli/run`
- **Criteria:**
  - **c1:** One shared capture-receipt reader (`internal/capturerecords` or equivalent config-free leaf) replaces the CLI-private `captureRecords` definition and is wired into `internal/cli`, `internal/cli/run`, and `internal/prune` without importing `internal/config` into `internal/capture` or `internal/prune`.
  - **c2:** Automatic-GC-managed capture entries use protocol/namespace isolation so older non-cooperating binaries cannot enter or mutate the automatic namespace, while legacy entries remain readable and conservatively retained (`P6`).
  - **c3:** A stable flock-based retirement fence (`pidlock` / fixed lock files, never unlinking acquirable lock files) serializes publication obligations (spanning admission through receipt append and consumer-reference establishment; `P2`) and cooperative reader obligations (materialization, lazy handed keys, exact-key `resolveForkBuild`/`resolvePatchedBuild`, `recoverGoodBuild`, and current pointers; `P3`) against retirement checks.
  - **c4:** Durable pin records (`GC-D4`) and coalesced verified-use timestamps (distinct from historical receipt time; malformed/missing use treated as unknown, never ancient) are persisted under the fence without truncating canonical receipts or manifests.
  - **c5:** Caller-driven unit tests prove paused admission before attribution, concurrent materialization, good-build recovery, and lazy handed readers survive concurrent retirement attempts, and targeted tests pass.

- **Settled, do not re-open:** `P1`–`P6`, `GC-D4` (durable pins are explicit; historical receipt time is never relabeled as use; version markers alone do not make old callers cooperate).
- **Tests first:** Add red-first tests in `internal/capture/fence_test.go` and `internal/cli/programcapture_test.go` / `internal/cli/patchedadvance_test.go` exercising paused admission between `.yolo-capture-complete` and receipt append surviving a concurrent retirement check; active materializer, exact-key reader, good-build recovery, and handed-key reader blocking retirement under the fence; durable pin surviving eligibility checks; missing/malformed use timestamp classified as unknown, not ancient; and legacy-namespace entry excluded from automatic mutation.
- **Change:** Extract the shared config-free capture-receipt reader; implement the managed capture namespace, stable retirement fence, durable publication/reader obligations, durable pin store, and coalesced verified-use recorder in `internal/capture/`; wire all production capture producers and readers (`programcapture.go`, `capturematerialize.go`, `patchedadvance.go`, `forkhanded.go`).
- **Fence:** Do not enable periodic scheduling, policy eviction, or change `yolo stores`/`yolo check` output yet.
- **Commit:** `feat(capture): add cooperative retirement fence and shared receipt reader`

### Task t2: Resumable capture retirement protocol, independent bounded cursors, and conservative legacy backfill

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Scope:** `internal/capture/`, `internal/prune/prunecmd.go`, `internal/cli/patchedadvance.go`, `internal/cli/forkbuild.go`
- **Verify:** `go test -short -timeout 120s ./internal/capture ./internal/prune ./internal/cli`
- **Criteria:**
  - **c1:** Capture retirement follows `protected publication → available → durably retiring → payload removed → completed bookkeeping`: recheck all family protections under the fence, record durable resumable retirement intent (preserving immutable key/provenance across restarts and same-key re-admission), then remove payload incrementally.
  - **c2:** Independent bounded fair cursors enumerate complete entries, pending publication, markerless pending/deleting trees, staging (using `Store.InNamespace` for rootless ownership without new privileges), and unexplained legacy trees; oversized trees consume bounded filesystem operations per pass and resume fairly without being permanently skipped.
  - **c3:** Simulated mid-retirement crash, marker loss, and `ENOSPC` / zero-free-block metadata write failure preserve protection, never mark completion on failed progress writes, and resume authorized payload removal on the next pass only when identity and protections remain verifiable.
  - **c4:** Conservative legacy backfill reads named receipts, manifests, delivery, build, and runtime evidence under exclusion and migrates only provably safe objects; unresolved legacy objects remain retained and labeled unknown.
  - **c5:** Manual `yolo prune` (`internal/prune/prunecmd.go`), `PruneSupersededCaptures` (`internal/capture/gc.go`), and patched-fork writer retirement (`internal/cli/patchedadvance.go` `reapOthers`/`reapOne`) all execute through this single guarded retirement protocol (`P5`).

- **Settled, do not re-open:** `P1` (unknown means retain), `P2` (abandoned producer reconciled by durable intent + producer/backend evidence, never age alone), `P5` (one deletion protocol across manual, writer, and automatic callers), `P6` (no privilege expansion; `Store.InNamespace` only).
- **Tests first:** Add red-first tests in `internal/capture/retire_test.go`, `internal/capture/backfill_test.go`, and `internal/prune/captures_test.go` covering: restart after retirement intent or marker loss; same-key re-admission during/after retirement; bounded op-budget fair resume across a large tree; `ENOSPC` failure during intent/progress/reference writes refusing to proceed or mark complete; conservative backfill migrating proved-safe legacy entries while retaining unresolved ones; `reapOthers`/`reapOne` and `yolo prune` calling the unified guarded path.
- **Change:** Implement resumable retirement, independent fair cursors, bounded incremental cleanup, and conservative legacy backfill in `internal/capture/`; migrate `PruneSupersededCaptures`, `yolo prune`, and `patchedadvance.go` (`reapOthers`, `reapOne`) onto the unified protocol.
- **Fence:** Do not wire periodic scheduling or policy thresholds yet; keep existing `yolo prune` dry-run/apply reporting accurate.
- **Commit:** `feat(capture): unify resumable retirement, fair cursors, and legacy backfill`

### Task t3: Pure store-GC coordinator, capture policy/accounting, and admission control

- **Seat:** build
- **After:** t2
- **Waits on questions:** none
- **Scope:** `internal/storegc/` (new), `internal/capture/`, `internal/cli/programcapture.go`, `internal/cli/autocapture.go`, `internal/cli/shareddemand.go`
- **Verify:** `go test -short -timeout 120s ./internal/storegc ./internal/capture ./internal/cli`
- **Criteria:**
  - **c1:** `internal/storegc/` implements a pure planner over immutable family snapshots and an injected clock, enforcing `GC-D3` initial defaults: 24 GiB high / 18 GiB target capture logical bytes, 1,000 high / 750 target global complete keys (shared keys counted once), 30-day unpinned unused / 7-day superseded comfort windows, free-space pressure below `max(2 GiB, min(10 GiB, 5% capacity))` targeting `+2 GiB` best effort, 64 MiB disposable GC metadata target, and 30s / 1,000 fs ops / 16 retirement starts per pass.
  - **c2:** Policy ordering retires already-authorized deletion backlog and proven-dead staging first, then eligible superseded least-used captures, then other unpinned reconstructible captures including old `Compatibility` winners; pressure overrides age windows only, never protection, durable pins, or uncertainty; empty stores are a quiet no-op.
  - **c3:** Capture accounting includes staging, pending admission, deletion backlog, disposable GC metadata, and protected/unknown legacy bytes, preserves partial/unknown labels, never counts unknown-size entries as zero, keeps logical bytes separate from observed available space, and compacts only disposable GC summaries/indices (never canonical receipts/manifests/drift evidence).
  - **c4:** Protected overage retains protected/unknown bytes, stops discretionary prewarming and new cache admissions, allows existing viable launches to continue, and fails required new builds safely with a storage reason and next step when temporary capacity cannot be reserved or required correctness metadata cannot fit.
  - **c5:** Pure unit tests cover thousands of changing ordinary `Compatibility` identities (no perpetual winner pins), pressure overrides, durable-pin immunity, protected-overage admission refusals, and metadata compaction.

- **Settled, do not re-open:** `GC-D3` numeric defaults (unmeasured initial hypotheses, revisable), `GC-D4` durable-pin immunity, `P4` (computed winners are not perpetual pins).
- **Tests first:** Add red-first table-driven tests in `internal/storegc/policy_test.go`, `internal/storegc/accounting_test.go`, and `internal/cli/programcapture_test.go` covering: 1,000+ changing `Compatibility` identities converging under key/byte caps; pressure overriding 30d/7d age windows while never evicting protected, pinned, or unknown entries; protected overage blocking prewarming/new admission while preserving viable launches; required build failing safely with a next step when capacity/metadata cannot fit; disposable metadata compaction preserving canonical receipts/manifests.
- **Change:** Create `internal/storegc/` with pure planning, accounting, disposable metadata compaction, and admission-check hooks; wire admission/prewarming checks into `programcapture.go`, `autocapture.go`, and `shareddemand.go`.
- **Fence:** No host scheduler registration or launch-path wiring yet.
- **Commit:** `feat(storegc): add pure policy coordinator, capture accounting, and admission control`

### Task t4: Multi-family authority adapters and unified maintenance pass

- **Seat:** build
- **After:** t3
- **Waits on questions:** none
- **Scope:** `internal/storegc/`, `internal/cli/run/housekeeping.go`, `internal/cli/run/run.go`, `internal/prune/`, `internal/flakebundle/`
- **Verify:** `go test -short -timeout 120s ./internal/storegc ./internal/cli/run ./internal/prune ./internal/flakebundle`
- **Criteria:**
  - **c1:** Effectful family authority adapters connect captures, runtime images (`internal/prune/autoreap.go`, `currentimages.go`), image GC roots (`internal/prune/imageroots.go`), flake generations / pack trees (`internal/flakebundle/flakebundle.go`, `internal/prune/agentstaging.go`), and embedded pack trees (`internal/prune/embeddedtrees.go`) to the coordinator without creating a universal liveness oracle; failed runtime/process queries block only the affected family (`P1`).
  - **c2:** Managed in-jail Nix roots retain their separate authority, and host Nix, non-owned tool caches, credentials, agent state, workspace worktrees, and adoption archives remain excluded from automatic deletion.
  - **c3:** One nonblocking pass lock per store (`HousekeepingPassLockPath` / store pass lock) serializes maintenance passes with stable lock ordering against per-family retirement fences; busy locks defer cleanly (`P5`).
  - **c4:** The quiet after-attachment launch slot (`runHousekeeping` and `runMacosUserHousekeeping` in `internal/cli/run/housekeeping.go`) and 1-minute coalesced producer events (publication and reference release) invoke the coordinator without blocking launch attachment or writing routine output to the terminal; launch exit triggers an opportunity only with known-gone consumer evidence.
  - **c5:** Caller-driven tests in `internal/cli/run/housekeeping_test.go` and `internal/storegc/families_test.go` verify per-family unknown-veto isolation, pass-lock deferral, quiet launch execution, and producer-event coalescing.

- **Settled, do not re-open:** Family authority table in `automatic-store-gc.md#coordinator-and-family-authority`; no universal liveness oracle; no launch-blocking wait on housekeeping; no terminal output on routine success.
- **Tests first:** Add red-first tests in `internal/storegc/families_test.go` and `internal/cli/run/housekeeping_test.go` verifying: unknown container runtime blocks only image/staging families while captures and embedded trees still proceed; busy pass lock defers without error; producer publication/release coalesces within 1 minute; launch slot delegates through the coordinator quietly.
- **Change:** Implement per-family authority adapters in `internal/storegc/families.go`; wire `runHousekeeping`/`runMacosUserHousekeeping` and producer publication/release hooks to request coalesced coordinator passes under the shared pass lock.
- **Fence:** Do not install OS schedulers (`launchd`/`systemd`) yet.
- **Commit:** `feat(storegc): connect family authorities and launch housekeeping to coordinator`

### Task t5: User-level host scheduler lifecycle, opt-out config, and continuation backoff

- **Seat:** build
- **After:** t4
- **Waits on questions:** none
- **Scope:** `internal/config/`, `internal/changetiming/changetiming.go`, `internal/cli/config_ref.txt`, `internal/storegc/`, `internal/cli/internal.go`, `internal/cli/update.go`, `internal/cli/run/`, `Justfile`, `scripts/`
- **Verify:** `go test -short -timeout 120s ./internal/config ./internal/changetiming ./internal/storegc ./internal/cli`
- **Criteria:**
  - **c1:** User-scope-only config key `store_maintenance` (boolean, default `true`, refused in workspace scope) is registered across `internal/config/`, `internal/changetiming/changetiming.go`, and `internal/cli/config_ref.txt`, keeping `TestEveryConfigKeyHasAnExplicitTimingRow` and `TestConfigRefTOMLSectionNamesTheVerbsTheCLIHas` green.
  - **c2:** Hidden `yolo internal store-gc` entrypoint (`internal/cli/internal.go`) runs bounded coordinator passes, coalesces concurrent requests, schedules 1-minute continuation for reclaimable backlog, backs off transient failures up to 15 minutes, schedules hourly rechecks for persistent unknown/protected conditions, and cooperatively cancels at a safe boundary on opt-out without erasing pending retirement state.
  - **c3:** Platform user-level host scheduler management generates and manages a `launchd` user agent plist on macOS (`~/Library/LaunchAgents/`) and `systemd` user timer/service units on Linux (`~/.config/systemd/user/`) for hourly recurrence with catch-up on startup, login, resume, and upgrade (`GC-D2`), with zero `sudo`, zero lingering, zero `crontab` fallback, and no booting of stopped guests.
  - **c4:** Managed host lifecycle hooks install/enable the user scheduler, detect and repair interrupted setup on the next managed host opportunity, update it on launcher upgrades (`yolo update` / `Justfile` install/deploy), and disable/remove it on opt-out or uninstall (`just undeploy`); unavailable user scheduling services record degraded event/launch-only mode and retry registration on the next managed host opportunity.
  - **c5:** Unit tests with injected OS/command seams verify plist/unit rendering, install/repair/upgrade/opt-out/uninstall transitions, degraded scheduler handling, continuation/backoff timing (with fake clock), and workspace-scope config refusal.

- **Settled, do not re-open:** `GC-D2` (hourly user-level host scheduling enabled by yolo with opt-out; no sudo, lingering, crontab fallback, or booted stopped guest; degraded event/launch-only reporting when unavailable).
- **Tests first:** Add red-first tests in `internal/config/storemaintenance_test.go`, `internal/storegc/scheduler_test.go`, and `internal/cli/storegc_test.go` covering: `store_maintenance` user-only validation and change-timing row; `launchd` plist and `systemd` timer/service generation (hourly + catch-up, no linger/sudo); interrupted-setup auto-repair; opt-out cooperative cancellation preserving pending retirement state; continuation (1m), transient backoff (up to 15m), and persistent-unknown (1h) pacing; degraded reporting when `launchctl`/`systemctl --user` is unavailable.
- **Change:** Add `store_maintenance` config key; add `yolo internal store-gc`; implement `launchd`/`systemd` user scheduler lifecycle manager and wire managed host lifecycle hooks (`update.go`, host launch opportunity, `Justfile` install/undeploy).
- **Fence:** Keep real `launchd`/`systemd` execution behind injectable command seams so unit tests never mutate the host user's real `~/Library/LaunchAgents` or `~/.config/systemd/user`.
- **Commit:** `feat(storegc): add hourly user-level host scheduler and opt-out config`

### Task t6: Durable pin controls, store/check inspection, and rate-limited health notices

- **Seat:** build
- **After:** t5
- **Waits on questions:** none
- **Scope:** `internal/cli/capture.go`, `internal/cli/stores/`, `internal/cli/check/`, `internal/storegc/health.go`, `internal/cli/run/`
- **Verify:** `go test -short -timeout 120s ./internal/cli ./internal/cli/stores ./internal/cli/check ./internal/storegc`
- **Criteria:**
  - **c1:** `yolo capture` exposes explicit durable pin management (`pin`, `unpin`, `pins`) for lasting exact-key retention (`GC-D4`), refusing unknown/invalid keys with a next step, and durable pins appear in accounting and are never evicted by pressure.
  - **c2:** `yolo stores` (human and `--format json`) reports candidate, protected, unknown, and deferred logical bytes, backlog age, scheduler health (active vs. opted-out vs. degraded event/launch-only), last/next attempt, root releases, and observed free-space changes without mutating stores.
  - **c3:** `yolo check` reports store-maintenance health (scheduler registration/degraded state, protected overage, persistent recovery failures) with an actionable next step for every problem finding.
  - **c4:** Changing pressure, admission refusals, and persistent recovery failures emit rate-limited health notices with a safe next step, while routine maintenance success remains quiet in the launch terminal.
  - **c5:** Caller-driven unit tests cover pin/unpin/list CLI flows, `yolo stores` text/JSON fields, `yolo check` findings, and notice rate-limiting / quiet-success invariants.

- **Settled, do not re-open:** `GC-D4` (explicit durable pins), quiet routine launch output ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) / `TestTheLaunchHasNoQuietFlag`), every stop/finding names the next step ([`happy-path-principle.md`](../reference/happy-path-principle.md)).
- **Tests first:** Add red-first tests in `internal/cli/capturepin_test.go`, `internal/cli/stores/storegc_test.go`, `internal/cli/check/section_storegc_test.go`, and `internal/storegc/health_test.go` covering: pin/unpin/pins round-trip and eviction immunity; `yolo stores` text and JSON rendering of candidate/protected/unknown/deferred bytes, backlog age, scheduler health, last/next attempt, root releases, and observed free-space changes; `yolo check` degraded/overage/failure findings with next steps; rate-limited notices firing on state transitions and staying silent on routine success.
- **Change:** Add `yolo capture pin|unpin|pins`; extend `internal/cli/stores/` and `internal/cli/check/` with read-only maintenance state reporting; wire rate-limited health notice display at host command/launch boundaries.
- **Fence:** `yolo stores` must remain strictly read-only (no store mutations or lock waits).
- **Commit:** `feat(storegc): add durable pin controls, inspection reporting, and health notices`

### Task t7: End-to-end acceptance tests and shipped reference documentation

- **Seat:** build
- **After:** t6
- **Waits on questions:** none
- **Scope:** `integration/storegc_test.go` (new), `docs/reference/disk-footprint.md`, `docs/reference/program-delivery/README.md`, `docs/reference/image-retention.md`, `docs/design/automatic-store-gc.md`, `userguide/`
- **Verify:** `go test -count=1 -timeout 300s -run '^TestStoreGC' ./integration`
- **Criteria:**
  - **c1:** `integration/storegc_test.go` exercises every observable acceptance behavior offline/nested: idle backlog drain with no new launches; thousands of changing ordinary `Compatibility` identities without perpetual winner pins; concurrent manual/writer/automatic retirement preserving paused admission, materialization, good-build recovery, and lazy handed readers; restart recovery after retirement/marker loss; mixed-version namespace exclusion; protected overage letting viable launches continue while failing required new builds safely; and `yolo stores` / `yolo check` inspection output.
  - **c2:** Any platform behavior a nested jail cannot verify (native macOS `launchd` user agent firing, real Linux `systemd --user` timer firing, real rootless subordinate-UID cleanup) is explicitly recorded as host/CI-only verification rather than claimed from nested tests.
  - **c3:** Reference docs (`docs/reference/disk-footprint.md`, `docs/reference/program-delivery/README.md`, `docs/reference/image-retention.md`), `userguide/`, and the `Built` column of `docs/design/automatic-store-gc.md` are updated to reflect the shipped behavior (with no `CHANGELOG.md` edit), and `python3 scripts/completion-census.py` is rerun and committed if new tests read outside their package.

- **Settled, do not re-open:** Observable acceptance in `automatic-store-gc.md#observable-acceptance`; no `CHANGELOG.md` entry before release; no agent/API calls in tests; no `t.Parallel()` in `integration/`.
- **Tests first:** Write `integration/storegc_test.go` (`TestStoreGCIdleBacklogDrain`, `TestStoreGCCompatibilityIdentityCap`, `TestStoreGCConcurrentReaderAndAdmissionSafety`, `TestStoreGCCrashRestartAndProtectedOverage`, `TestStoreGCMixedVersionIsolationAndInspection`) driving the built `yolo` binary against isolated temp stores/workspaces.
- **Change:** Implement the integration tests, run `python3 scripts/completion-census.py` if needed, and graduate the reference/userguide docs once the implementation passes.
- **Fence:** Do not amend `docs/design/automatic-store-gc.md`'s settled decisions (`GC-D1`–`GC-D6`); update only its `Built` column and status once t1–t6 are landed.
- **Commit:** `test(storegc): add acceptance suite and update storage reference docs`

## Ships with / boundaries

- **In scope:** automatic maintenance of yolo-owned recoverable installations, build artifacts, and generations (captures, runtime images, image GC roots, flake generations/pack trees, embedded pack trees) via family-specific authorities, hourly user-level host scheduling (`launchd`/`systemd --user`) with `store_maintenance` opt-out, `GC-D3` capture bounds and admission control, `GC-D4` explicit durable pins, and `yolo stores` / `yolo check` inspection.
- **Explicitly out of scope:** deleting credentials, agent state/conversations, workspace worktrees, adoption archives, non-owned tool caches, or arbitrary host Nix closures; resolving managed in-jail Nix roots' unmeasured registration/GC fence; privileged daemons, `sudo`, `loginctl enable-linger`, `crontab` fallback, booting stopped guests, or promising a physical-reclaim quantity / disk-full impossibility.
- **Delegated engineering choices:** exact Go struct/field layouts, on-disk JSON/cursor encoding for disposable GC state, stable candidate tie-breaking order within a policy tier, and exact human error wording (provided every stop/finding names an actionable next step and never leaks secrets).
- **Platform verification boundary:** real rootless subordinate-UID cleanup, real Linux `systemd --user` timers, and native macOS `launchd` user agents cannot be proven in a nested podman-in-podman jail and must be verified on a real rootless Linux host and native macOS (or CI) at landing.
