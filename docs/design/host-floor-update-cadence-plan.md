---
title: "Plan: The host floor checks for updates once per host start, not once an hour"
date: 2026-12-08
status: accepted
stage: BUILT
planning-actions: none
next: "None. Tasks hf1–hf4 are built: hf1 3db2bc261, hf2 3de7b39e6, hf3 a50a62557 (+ d1c50edfe), hf4 7e64b6f85."
depends-on:
  - host-floor-update-cadence.md
tags: [plan, host-floor, updates, program-delivery, host, evergreen]
summary: "Tree-grounded implementation plan for host-floor-update-cadence.md after the owner's 2026-12-07 rulings on OQ-HF1 (Option B: process-tree start token suppresses checks in nested host launches) and OQ-HF2 (Option B: probe upstream under the 8 s bound before running expensive pre-launch refresh or stale capture acts). Splits the work into four slices: clock-free floor and concurrent check phase, probe-first offline guard and clock-free pre-launch refresh, process-tree start token and CLI wiring, and integration cleanup plus verification."
---

# Plan: The host floor checks for updates once per host start, not once an hour

**Status:** 2026-12-21. Originally written against `355a81b9b` / `1fe82cf53` (where the owner's 2026-12-07 rulings on
[`OQ-HF1`](host-floor-update-cadence.md#OQ-HF1) Option B and
[`OQ-HF2`](host-floor-update-cadence.md#OQ-HF2) Option B are recorded); amended against `3de7b39e6` (`hf1` landed in `3db2bc261`, `hf2` landed in `3de7b39e6`; `hf3` (`a50a62557`) and `hf4` (`7e64b6f85`) are now built) to settle [HF-D12](host-floor-update-cadence.md#decision-ledger) (`CheckPhase` + `PrepareNPM`) and [`OQ-JHL1`](jit-host-launches.md#OQ-JHL1) (lazy launch scope).

**Design:** [`host-floor-update-cadence.md`](host-floor-update-cadence.md) (ruled
[`OQ-HF1`](host-floor-update-cadence.md#OQ-HF1) Option B,
[`OQ-HF2`](host-floor-update-cadence.md#OQ-HF2) Option B,
[`OQ-JHL1`](jit-host-launches.md#OQ-JHL1), and designer decisions
[HF-D1](host-floor-update-cadence.md#decision-ledger)–[HF-D12](host-floor-update-cadence.md#decision-ledger)).

**Precedence.** The design wins on behavior. The tree wins on cosmetic facts. This file is advice
and is the first thing to be wrong. Do not reopen
[`OQ-HF1`](host-floor-update-cadence.md#OQ-HF1) Option B or
[`OQ-HF2`](host-floor-update-cadence.md#OQ-HF2) Option B. **Stop and report, do not commit**, when:
a red test does not fail as the task predicts; a named file is dirty with someone else's work; a
named symbol is gone; the fix needs a file outside the task's fence; or a gate fails outside the
task's scope.

## Existing foundations — reuse, do not rebuild

| Area | Verified tree paths | What it provides |
| :--- | :--- | :--- |
| Host floor & constants | `internal/hostfloor/floor.go` (`Floor`, `DefaultPollTimeout`, `DefaultUpdateInterval`, `DefaultCaptureRefreshAge`, `Floor.UpdateInterval`, `Floor.HoldRefresh`) | Floor state, policy hooks (`UpdatesAllowed`, `HoldRefresh`, `ManualUpdate`), and timeout/age defaults |
| Evergreen poll & capture | `internal/hostfloor/ensure.go` (`Floor.refresh`, `Floor.failedUpdate`, `Floor.newerThan`, `Floor.recaptureWhenOld`, `Floor.newestCaptureTime`) | Evergreen refresh path, npm `npm view` poll, native capture comparison (`newerCapture`), and 24 h capture age check |
| Pre-launch refresh | `internal/hostfloor/prelaunch.go` (`Floor.PrelaunchRefresh`, `Floor.PrelaunchRefreshManual`, `refreshDue`, `contentUnseen`, `refreshStampPath`, `touchRefreshStamp`, `recordSeen`) | Declared owner-program refresh (`pi update --extensions`), watched-content `.seen/` tracking, and non-blocking/bounded `pidlock` |
| Upstream probe | `internal/hostfloor/nofallback.go` (`UpstreamProbeTimeout`, `ProbeUpstreamDefault`, `probeUpstreamHEAD`, `upstreamUnreachable`, `firstUnreachable`, `refreshUpstream`) | Injectable 8 s HEAD probe for npm registry and native installer URLs |
| Process start times | `internal/prune/procstart_linux.go`, `internal/prune/procstart_darwin.go` | Platform readers for live PID + start time on Linux (`/proc/<pid>/stat` + `btime`) and macOS (`kern.proc.uid` + `P_starttime`) |
| Host launch & apply wiring | `internal/cli/host.go` (`hostExec`, `hostLaunch`, `hostLaunchCredentialsOnly`), `internal/cli/hostreadiness.go` (`hostReadinessAct`), `internal/cli/hostfloor.go` (`newHostFloor`, `applyHostFloor`, `resolveHostLaunchTarget`, `ensureMCPPrograms`, `floorPrograms`, `floorProgram`, `hostPrelaunchRefresh`, `hostPrelaunchRefreshFresh`, `hostComposition.childEnviron`), `internal/cli/hostinputs.go` (`hostMCPPacks`), `internal/cli/programcapturehost.go` (`wireFloorOrdinaryCapture`) | Lazy readiness act ([`OQ-JHL1`](jit-host-launches.md#OQ-JHL1), `cmd0`'s patched/fork resources first with `Floor.HoldRefresh`), target resolution, MCP program ensure, ordinary-capture `PrepareNPM` wiring, pre-launch refresh, `yolo host apply --assert`, and child environment assembly |

## Load-bearing constraints

- **Keep `Record.Checked` in schema 1.** Delete the gate that reads `rec.Checked`, the stamp-first write, and both stamp take-backs, but keep the `Checked` field written on install so record schema 1 does not bump ([HF-D2](host-floor-update-cadence.md#decision-ledger)).
- **Do not touch independent throttles or guards.** `Floor.refresh` skipping flake-pinned Nix closures (`st.Record.Via == NixProvisioner`) and `InstallKindSource`, `DefaultCaptureRefreshAge` (24 h, [HF-D6](host-floor-update-cadence.md#decision-ledger)), `internal/tapprograms/fetch.go`'s `DefaultUpdateInterval` (PT-D15), and `refreshHostPacks` (`local-pack-clones.md`, [HF-D10](host-floor-update-cadence.md#decision-ledger)) stay untouched.
- **Preserve refuse-early (`Floor.HoldRefresh`).** Source/patched checks run before the concurrent check phase starts so a known patch refusal starts no network phase, and a failed update of an earlier program still suppresses optional updates of later programs even when they already hold a newer verdict ([HF-D11](host-floor-update-cadence.md#decision-ledger)).
- **`CheckPhase` never calls `PrepareNPM` ([HF-D12](host-floor-update-cadence.md#decision-ledger)).** `newHostFloor` always wires `wireFloorOrdinaryCapture` (`Floor.PrepareNPM != nil`) on both Linux and macOS. `Floor.CheckPhase` must skip capture-backed npm records (`f.PrepareNPM != nil && st.Record.Capture != ""`), keep native-installed npm records (`st.Record.Capture == ""`) in both `npmBins` and `eligible` even when `f.PrepareNPM != nil` (so the [HF-D9](host-floor-update-cadence.md#decision-ledger) progress line prints in production), and never call `f.PrepareNPM` inside `checkVersion` when `announce == false`. `Floor.refresh`'s initial `selectPreparedNPM(..., f.installTimeout())` makes the sole underlying `Floor.PrepareNPM` call per `Ensure` (later `selectPreparedNPM` calls in `newerThan`/`checkVersion` and `installNpm` reuse its cached `preparedNPM` decision), so `PD-NF8`/`PD-NF1` retries, `UpdateRefusal`/disclosure rendering, and invalidated-capture replacement run once under the install timeout.
- **Respect lazy host launch scope ([`OQ-JHL1`](jit-host-launches.md#OQ-JHL1)).** Because `hostReadinessAct` is lazy ([`jit-host-launches.md`](jit-host-launches.md)), `hostLaunch` passes only `cmd0`'s own floor program (when bare and not already settled) plus `cmd0`'s projected MCP server programs (`hostMCPPacks` → `packload.HeldMCPServers`) to `Floor.CheckPhase`, never all `floorPrograms(launch.packs)`. `applyHostFloor` (`yolo host apply --assert`) still passes all `floorPrograms(packs)`.
- **Start token goes into the child environment only.** Never call `os.Setenv` in the launching process: repeated in-process `hostExec` calls in CLI tests must each remain a fresh start. Both the `syscall.Exec` path (same PID/start time survives exec) and the resident path (parent stays alive for the child's lifetime) keep `(os.Getpid(), procStartTime)` live for the exact duration of the launched session, and a dead, reused-PID, malformed, or absent token fails open to a start ([`OQ-HF1`](host-floor-update-cadence.md#OQ-HF1) Option B).
- **Probe before expensive acts.** Under [`OQ-HF2`](host-floor-update-cadence.md#OQ-HF2) Option B, probe upstream under `UpstreamProbeTimeout` (8 s) *before* running `pi update --extensions` or booting a capture jail for a stale native capture; this reverses `TestASucceedingPrelaunchRefreshIsNeverProbed` in `internal/hostfloor/nofallback_test.go`. Do not modify the jail's launchers here (that is a separate doc).
- **Ignore legacy `refresh/<bin>.stamp` files.** Never delete a stamp left by an older yolo; stop reading and writing it ([HF-D8](host-floor-update-cadence.md#decision-ledger)).
- **Event-driven tests only.** Inject contexts/deadlines and fake `npm`/probe runners; never sleep or assert elapsed wall-clock budgets.

## Tasks

### Task hf1: Delete the hourly throttle, unlock polls, and add the concurrent check phase in `internal/hostfloor`

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Creates:** none
- **Verify:** `go test -short -timeout 60s ./internal/hostfloor`
- **Criteria:**
  - **c1:** `internal/hostfloor/floor.go` adds `FloorCheckDeadline = 8 * time.Second` and adds `Nested bool` plus launch-scoped check-phase verdict storage on `Floor` (while keeping `DefaultPollTimeout = 60 * time.Second`, `DefaultCaptureRefreshAge = 24 * time.Hour`, and `HoldRefresh`). Keep `DefaultUpdateInterval`, `Floor.UpdateInterval`, and `Floor.updateInterval()` temporarily in `internal/hostfloor/floor.go` (unused by `Floor.refresh`) until `hf4` deletes them after `hf2`, `hf3`, and `hf4` remove their remaining callers in `internal/hostfloor/prelaunch.go`, `internal/hostfloor/prelaunch_test.go`, `internal/cli/*_test.go`, and `integration/hostfloor_test.go`.
  - **c2:** `internal/hostfloor/ensure.go` adds a concurrent `Floor.CheckPhase(ctx context.Context, programs []Program)` method that filters eligible installed programs (not `InstallKindSource`, not `NixProvisioner`, not pinned, allowed by `UpdatesAllowed`, not outside the floor, skipped when `Nested` or `HoldRefresh()` is true), prints one progress line (`checking <bins> for newer versions (at most 8 s)`) only when at least one npm registry poll is in the phase, runs all eligible checks concurrently without holding any program lock under one `FloorCheckDeadline`-bounded context (respecting an already-tighter caller deadline), and stores each program's verdict (`current`, `newer`, or `could not check` with error) for later `Ensure` calls on the same `Floor`.
  - **c3:** `Floor.refresh` in `internal/hostfloor/ensure.go` removes the `rec.Checked` age gate, removes the stamp-first write and both `rec.Checked = checked` take-backs in `refresh` and `failedUpdate`, consumes a precomputed check-phase verdict when present (never polling twice for the same program), skips automatic checks when `Nested && !ManualUpdate`, takes the program lock without waiting only when acting on a newer verdict (or manual/native recapture), re-reads the record under the lock before installing (skipping install if another launch already installed that version), honors `HoldRefresh()` even when a newer verdict was recorded, and formats the could-not-check line with the next step (`It asks again at the next start, or now with: yolo host --update -- <bin>`).
  - **c4:** `internal/hostfloor/floor_test.go` replaces `TestTheEvergreenRefreshIsThrottledAndFollowsAgentUpdates` and adds unit tests proving: two `Ensure`s make two `npm view` calls with no clock movement; pinned, frozen (`UpdatesAllowed` false), and `Nested` launches make none; `ManualUpdate` bypasses `Nested` and `UpdatesAllowed`; `CheckPhase` runs polls concurrently under one deadline without holding the lock, prints one phase line only when an npm poll runs, and feeds verdicts to subsequent `Ensure` calls; a lock re-read skips a duplicate install; and `HoldRefresh` suppresses optional updates even with a newer verdict. Also update the `internal/hostfloor` tests that assert `Floor.refresh`'s removed hourly `rec.Checked` gate so the package stays green: `internal/hostfloor/evergreen_test.go` drops the hourly-stamp sub-check in `TestNoRecaptureRunsInsideTheAgeOrTheIntervalOrUnderAHold` (keeping the 24 h age and `UpdatesAllowed` hold checks) and drops the `rec.Checked` stamp / 1 h wait assertions from `TestARecaptureFailingOfflineKeepsTheInstalledCopyAndWaitsOutTheInterval` (keeping the offline could-not-check check until `hf2` switches it to probe-first); and `internal/hostfloor/refreshnotice_test.go` updates `TestTheRefreshSaysItIsPollingBeforeItPolls` so it no longer expects an hourly-interval skip at +30m (verifying no notice on first install or `Nested`, and that the notice prints before `npm view` polls).

### Task hf2: Implement probe-first offline guard and clock-free pre-launch refresh in `internal/hostfloor`

- **Seat:** build
- **After:** hf1
- **Waits on questions:** none
- **Creates:** none
- **Verify:** `go test -short -timeout 60s ./internal/hostfloor`
- **Criteria:**
  - **c1:** `internal/hostfloor/prelaunch.go` removes `refreshStampPath`, `touchRefreshStamp`, and `refreshDue`'s stamp/age check, leaves any pre-existing `refresh/<bin>.stamp` untouched, keeps `<bin>.seen/` and `<bin>.lock`, and gates `PrelaunchRefresh` on `!f.Nested` (so a host start refreshes and retries unseen watched content at the next start only, a nested launch never refreshes, and `PrelaunchRefreshManual` still runs regardless of `Nested` or `UpdatesAllowed`).
  - **c2:** Under [`OQ-HF2`](host-floor-update-cadence.md#OQ-HF2) Option B, `prelaunchRefresh` (when `!manual`) probes `refreshUpstream(env)` under `UpstreamProbeTimeout` (8 s) *before* executing `exe argv`; when unreachable, it prints the could-not-check line, skips running the command, and returns `RefreshUnchecked`.
  - **c3:** Under [`OQ-HF2`](host-floor-update-cadence.md#OQ-HF2) Option B, `recaptureWhenOld` / `Floor.refresh`'s native arm (when `!manual` and the newest capture is at least `captureRefreshAge()` old) probes `p.Install.UpdateProbeURL` and `p.Install.InstallerURL` via `firstUnreachable` under `UpstreamProbeTimeout` (8 s) *before* calling `f.recapture`; when unreachable, it prints the could-not-check line, skips the capture, and runs the installed version.
  - **c4:** `internal/hostfloor/prelaunch_test.go` replaces `TestPrelaunchRefreshRunsOnceAnIntervalOnItsOwnStamp` (proving a start refreshes, a nested launch does not, changed content refreshes at a start and fails closed until the next start, and no `refresh/<bin>.stamp` is written); `internal/hostfloor/evergreen_test.go` updates the offline recapture test (`TestARecaptureFailingOffline…`) to pin probe-first before capture; and `internal/hostfloor/nofallback_test.go` replaces `TestASucceedingPrelaunchRefreshIsNeverProbed` with tests pinning probe-first for both online and offline pre-launch refresh and updates `TestAFailedPrelaunchRefreshOfflineCouldNotCheck` to drop the removed pre-launch stamp throttling assertion.

### Task hf3: Implement the process-tree start token and wire check phase and nesting through `internal/cli`

- **Seat:** build
- **After:** hf1, hf2
- **Waits on questions:** none
- **Creates:** `internal/cli/hoststarttoken.go`, `internal/cli/hoststarttoken_test.go`
- **Verify:** `go test -short -timeout 90s ./internal/cli ./internal/hostfloor`
- **Criteria:**
  - **c1:** `internal/cli/hoststarttoken.go` implements the process-tree start token ([`OQ-HF1`](host-floor-update-cadence.md#OQ-HF1) Option B) using live PID + process start time (reusing or sharing the Linux `/proc/<pid>/stat`+`btime` and darwin `kern.proc.uid`/`P_starttime` readers): detects whether an incoming environment carries a token whose minting process is still alive with the same start time (failing open to a start on missing, malformed, dead, or reused-PID tokens), mints a token for `os.Getpid()` on a host start, and injects/forwards it into the child environment slice only (never mutating the launching process's own environment via `os.Setenv`).
  - **c2:** `internal/cli/host.go`, `internal/cli/hostreadiness.go`, and `internal/cli/hostfloor.go` wire one shared `Floor` / check phase per host start across `hostLaunch`, `hostReadinessAct`, `resolveHostLaunchTarget`, `ensureMCPPrograms`, and `hostPrelaunchRefresh`/`hostPrelaunchRefreshFresh` (running `hostReadinessAct`'s source/patched checks first with `Floor.HoldRefresh`, then `Floor.CheckPhase` once for only the launch's JIT program set — `cmd0`'s bare floor program when not already settled plus `cmd0`'s projected MCP server programs from `hostMCPPacks`/`packload.HeldMCPServers`, never unrelated selected packs' programs per [`OQ-JHL1`](jit-host-launches.md#OQ-JHL1)), pass `Nested = true` on nested launches (skipping `CheckPhase` and `hostPrelaunchRefresh`, while `--update` bypasses nesting), inject the start token into `hostComposition.childEnviron` (covering both `hostLaunch` and `hostLaunchCredentialsOnly`), and run `Floor.CheckPhase` over all `floorPrograms(packs)` in `applyHostFloor` when `write` is true for `yolo host apply --assert` ([HF-D10](host-floor-update-cadence.md#decision-ledger)).
  - **c3:** `internal/cli/hostfloorwiring_test.go` and `internal/cli/hostnofallback_test.go` drop all `f.UpdateInterval = time.Nanosecond` assignments (keeping `CaptureRefreshAge` lines); `internal/cli/hostreadinessrefuseearly_test.go` is extended to prove a known source/patched refusal starts no check phase and a known update refusal starts no optional update for later programs even with a newer verdict.
  - **c4:** `internal/cli/hoststarttoken_test.go` adds call-site tests through `hostExec` proving: a host start sets the start token in the child's environment and leaves `os.Environ()` untouched; a launch started with a live token runs zero npm polls and zero pre-launch refreshes; and a launch started with a dead helper process's token (waited on to exit), a malformed token, or no token runs the check phase and pre-launch refresh.
  - **c5:** Fix `hf1`'s `PrepareNPM` handling in `internal/hostfloor/ensure.go` and `internal/hostfloor/floor_test.go` per [HF-D12](host-floor-update-cadence.md#decision-ledger) (both `internal/hostfloor/` files are in scope for this task alongside `internal/cli/`):
    - In `Floor.CheckPhase` (`internal/hostfloor/ensure.go`): for `p.Install.Kind == "npm"`, skip capture-backed records (`f.PrepareNPM != nil && st.Record.Capture != ""`), and for remaining eligible npm records (`st.Record.Capture == ""`) append `bin` to `npmBins` regardless of whether `f.PrepareNPM` is set (restoring the [HF-D9](host-floor-update-cadence.md#decision-ledger) progress line in production).
    - In `Floor.checkVersion` (`internal/hostfloor/ensure.go`): remove the `!announce` `else if f.PrepareNPM != nil` branch so `CheckPhase` never calls `f.PrepareNPM` and polls `npm view` directly under `timeout` (`FloorCheckDeadline`); `Floor.refresh`'s initial `selectPreparedNPM(..., f.installTimeout())` then makes the sole underlying `f.PrepareNPM` call per `Ensure`, with any subsequent `selectPreparedNPM` calls in `newerThan`/`checkVersion` or `installNpm` reusing the cached `preparedNPM` decision.
    - In `internal/hostfloor/floor_test.go`: update `TestCheckPhaseRunsEligibleChecksConcurrently` so its channel rendezvous does not depend on `CheckPhase` calling `PrepareNPM` (e.g., two `native` programs synchronizing via `ResolveCapture`), and add unit tests pinning that `CheckPhase` skips capture-backed npm records (`Record.Capture != ""` with `PrepareNPM != nil`) with zero `PrepareNPM`/`npm view` calls and that `CheckPhase` polls `npm view` and prints the single phase progress line for native-installed npm records (`Record.Capture == ""`) even when `PrepareNPM != nil`.
    - Keep `internal/cli/programcapturehostnofallback_test.go` (`TestHostFloorRefusesThePreparedGenerationPastAFailedNewerPreparation`, `TestHostFloorUseInstalledServesThePreparedGenerationAndSaysSo`, `TestHostFloorRetryThatCouldNotCheckServesThePreparedGeneration`, `TestHostFloorAgentUpdatesHoldServesThePreparedGenerationUnchecked`) and `internal/cli/programcapturehost_test.go` (`TestSelectedNPMHostPublicCompatibleReuseFreshAndMismatchFallback`, `TestSelectedNPMHostPublicNonemptyNodeOptionsFallsBack`, `TestSelectedNPMHostPublicInvalidatedCaptureReinstallsSameVersion`) passing with exact retry counts and single refusal/disclosure output.

### Task hf4: Remove obsolete integration stamp aging, verify combined packages, and advance docs to `stage: BUILT`

- **Seat:** verify
- **After:** hf1, hf2, hf3
- **Waits on questions:** none
- **Creates:** none
- **Verify:** `go test -short -timeout 120s ./internal/hostfloor ./internal/cli ./internal/prune ./integration`
- **Criteria:**
  - **c1:** `integration/hostfloor_test.go` deletes `ageFloorRecordCheck` and its call site (pinned-program checks no longer need to age `Record.Checked`), `internal/cli/hostfloor_test.go` (`writeTestFloorFixture`) and `internal/cli/hostlazy_test.go` (`TestHostLaunchStaleProvisionedCommandIsUpdatedOnItsUse`) drop their now-obsolete `UpdateInterval` fixture wiring, and `internal/hostfloor/floor.go` deletes the now-unused `DefaultUpdateInterval`, `Floor.UpdateInterval`, and `Floor.updateInterval()` ([HF-D2](host-floor-update-cadence.md#decision-ledger)).
  - **c2:** `go test -short -timeout 120s ./internal/hostfloor ./internal/cli ./internal/prune ./integration` passes cleanly with `hf1`, `hf2`, and `hf3` combined, and `rg 'DefaultUpdateInterval|UpdateInterval' internal/hostfloor internal/cli integration` returns no hits.
  - **c3:** Both [`host-floor-update-cadence.md`](host-floor-update-cadence.md) and this plan are updated to `stage: BUILT` with commit and test evidence, and the Decision Ledger `Built` column is updated.
