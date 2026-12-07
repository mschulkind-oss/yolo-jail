---
title: "Test suite speed"
date: 2026-09-27
status: accepted
stage: BUILT
next: "Operator-run idle-host whole-suite target retakes for recipes 1, 3, and 4 per AS-D5; all planned code work (TS-D1–TS-D3 and companion plan tasks ts1–ts4) is built"
tags: [testing, ci, performance, plan]
summary: "The suite-speed investigation, changes built so far, measurement recipes and retakes, and the settled decisions on the landing gate, darwin lint, and local integration sharding (TS-D1–TS-D3)."
---

# The suite got slower because tests were added, and the suite got run more often

**Status:** 2026-12-07 (verified against `75e06b329f3b`) — **BUILT**; all open questions are
settled ([Decision Ledger](#decision-ledger)) and every planned code item has landed. Five original
work items landed by 2026-09-30 (see below); [OQ-TS1](#OQ-TS1) and [OQ-TS3](#OQ-TS3) were answered
2026-09-29, [OQ-TS2](#OQ-TS2) was ruled by the owner on 2026-11-03 and built in `101f766b8`, and
[OQ-TS4](#OQ-TS4) and [OQ-TS5](#OQ-TS5) were settled 2026-12-03 as designer decisions
[TS-D2](#TS-D2) and [TS-D3](#TS-D3) (reversible by the owner). On 2026-12-07, the opt-in local
integration-sharding recipe ([TS-D3](#TS-D3), `d488b1501`) and the remaining targeted timer-wait
cuts in `internal/entrypoint`, `internal/packsrc` (`a2e119741`), and `internal/cli/run`
(`c000aff50`) landed and passed targeted regressions
([the 2026-12-07 summary](#landed-2026-12-07-local-integration-sharding-ts-d3-and-remaining-timer-wait-cuts)).
The 2026-10-08 recipe-1 and recipe-3 retake passed all five commands, but the warm unit time and the
three-run integration median both exceeded their targets and host-wide idleness was not verified, so
it is not a valid target-acceptance check. Idle-host whole-suite target retakes for recipes 1, 3,
and 4 remain operator-run measurement checks per
[AS-D5](../design/anti-slop-and-test-overhaul.md#AS-D5). The v0.25 test overhaul's test counts,
`internal/cli` `git` starts and predicted shard balance are recorded at
[the 2026-12-05 entry](#the-v025-test-overhaul-recorded-2026-12-05).

**History of baselines and cuts.** Evidence was first measured 2026-09-27 against `71114ecc` and
its parents. The five original work items landed by 2026-09-30: the **integration** partition's
two isolations (`bef9fc90`, `2a50babc`), `startExternalServiceHarness` taking a readiness deadline,
the bounded-wait test faking its clock, bootstrap tests carrying a fake `fc-cache`,
`TestASocketPathThatExistsAccepts` running 500 rounds, `check-ci` marked `[parallel]`, and
`perf.SlowSpanThreshold` turned into a `var` (`internal/perf/perf.go:156`). Retaken 2026-10-01 at
`d4e435a3` on a busy machine ([the retake](#retaken-2026-10-01-and-which-targets-hold)): warm
`check-ci` held on a test-cache hit (6.4 s), while unit (69.0 s) and integration (498.0 s, one run)
missed because of tests added since. Follow-on cuts landed 2026-10-08, 2026-11-03 (`internal/cli`
git-spawn levers A and B), and 2026-11-12 (event-driven waits; integration sharding absorbed into
this plan).

> **In short (the 09-27 baseline).** No existing test got slower. The time went into tests added since mid-August,
> several of which wait on real clocks, and into running the full suite 28 to 34 times a day.
> Cutting about 18 s of waits, isolating two integration tests from a concurrent run's state, and
> running the full suite once per landing brings the warm gate back under 30 s.

**Why it matters.** On 09-27, 5 h 45 m of a 21 h 36 m working day was spent stalled on usage limits,
and about 5 h went to the integration suite. Measured the same day.

**Start at [Where the time goes](#where-the-time-goes).** Each work item fixes one row there.

**Needs your ruling:** None. Every question is settled ([Decision Ledger](#decision-ledger));
[TS-D2](#TS-D2) and [TS-D3](#TS-D3) are designer decisions (settling [OQ-TS4](#OQ-TS4) and
[OQ-TS5](#OQ-TS5) on 2026-12-03) that the owner may overturn.

**Reads with:** [Integration sharding](#integration-sharding-separate-processes-not-tparallel)
(why the integration suite is serial, the measured four-shard run, and the parked in-process
`t.Parallel` plan, which this plan does not reopen),
[AGENTS.md Workflow step 4](../../AGENTS.md#workflow) (the rule that committing and landing are
separate, which this plan's orchestration rules build on).

---

## Baselines

All figures are wall-clock seconds, measured on the maintainer's machine unless the row says CI.
[The measurement recipe](#measurement-recipe) retakes every row.

| What | Then | Now (09-27) | Source |
| :--- | :--- | :--- | :--- |
| Unit `go test -short ./...` | 19.0 s (the 09-03 tree), 30.1 s (09-19) | 41.2 s (`71114ecc`) | local, recipe 1 |
| `just check-ci`, local median | 17–20 s (09-03 to 09-10) | 54 s | local, recipe 2 |
| `just check-ci`, CI `check-go` quality step | 16 s (late July) | 126–160 s | GitHub Actions, recipe 4 |
| Integration suite, local | 315–374 s (09-03 to 09-17) | 518–553 s | local, recipe 3 |
| Integration suite, CI x64 | 646 s | 1085 s | GitHub Actions, recipe 4 |
| Full integration runs per day | 0–2 (09-10 to 09-25) | 7–8 (09-26), 28–34 (09-27) | session transcripts, recipe 5 |

The 28–34 range comes from where the UTC day boundary falls. Transcript timestamps are in UTC, so the
maintainer's evening of 09-27 is logged as 09-28.

### Retaken 2026-10-01, and which targets hold

**MEASURED** at `d4e435a3`, in a jail on the maintainer's machine, with recipes 1 to 3 below and
the four in-jail variables unset (`YOLO_VERSION`, `YOLO_HOST_LAYERS`, `AWS_CONTAINER_*`,
`YOLO_SERVICE_AWS_AUTH_ENDPOINT`). The machine was **not idle**: other agents' workflows ran
beside these, and the one-minute load average is given with each row, so read every figure as an
upper bound rather than a target check.

| What | 09-27 | 10-01 | Load | Target | Holds |
| :--- | :--- | :--- | :--- | :--- | :--- |
| Unit `go test -short -count=1 ./...`, second warm run | 41.2 s | **69.0 s** (the first run took 76 s) | 2–3 | ≤ 25 s | **No** |
| `internal/cli/run`, the package that sets that time | 40.8 s, 1064 tests | 67.5 s, 1471 tests | 2–3 | — | — |
| `just check-ci`, the second of two runs | 54 s | **6.4 s**: 110 of 112 packages were `(cached)` | 8 | ≤ 30 s | **Yes**, on a test-cache hit |
| `just check-ci`, compile caches warm and every test run | — | 76.5 s | 1–8 | — | — |
| `just check-ci`, fresh `GOCACHE` and `STATICCHECK_CACHE` | — | 91.0 s | 7–14 | — | — |
| Integration suite, `go test -count=1 -timeout 0 -json ./integration` | 518–553 s | **498.0 s**, one run: 246 passed, 45 skipped | 9–28 | ≤ 450 s | **No**, and not a valid check: one run, not the median of three on an idle machine |

The 54 s of 09-27 re-ran every test, because the in-tree `housekeeping.log` invalidated the cache
on every run. That log is gone (no `internal/cli/run/.yolo` existed after the runs above), so the
second run of an unchanged tree now replays the cache, and the warm target holds on that reading.
A change that touches `internal/cli/run` re-runs it, and then the gate costs what the 76.5 s row
says, since `internal/cli/run` alone took 70.7 s of it.

**What is left of the five work items**, read in the tree and in the timings above:

- **cli-run.** Done: `TestExternalServiceWaitsForCompleteEndpoint` takes 1.0 s and
  `TestExternalServiceRemovesStaleEndpoint` 0.3 s, against 5.01 s each, and
  `TestWaitForRunningContainerGivesUpBounded` 0.4 s. The slow-span tests no longer wait,
  recording a span past the threshold directly (`slowSpanEnd`,
  [`timingspans_test.go:314`](../../internal/cli/run/timingspans_test.go#L314)), and
  `perf.SlowSpanThreshold` is now a `var` ([`perf.go:156`](../../internal/perf/perf.go#L156)). **What doubled the package instead:**
  six tests added from 09-26 to 09-29 (`git log -S` on each name) take 31.4 s together.
  `TestATreeTheTeardownCannotProveGoneOutlivesRun` takes 15.0 s;
  `TestASpawnWithNoApprovedScopeFailsClosed` and
  `TestAFreshLaunchHandsTheApprovedScopeToTheBroker` take 5.0 s each, the length of
  `serviceReadyTimeoutDefault` (INFERRED from the match, not traced); then
  `TestAConcurrentSweepNeverTakesASessionThatIsStartingUp` 2.7 s,
  `TestStartDetachedDoesNotWaitAndDetaches` 2.1 s and
  `TestWaitForScratchRemoversWaitsForTheSpawnedChild` 1.5 s. The other 1463 tests that ran take
  about 35 s.
- **entrypoint.** Done: the package takes 22.0 s, against 28.6 s, and no bootstrap test is among
  its slowest; the longest is `TestADeadLaunchersLockStillAges`, 2.0 s.
- **misc-unit.** `TestASocketPathThatExistsAccepts` takes 1.4 s. **New:** `internal/packsrc`
  takes 26.5 s, almost all of it six refresh-timeout tests (6.0, 6.0, 3.1, 3.0, 3.0 and 2.0 s), and
  `internal/svcendpoint`'s `TestReadAckTimeoutIsNotARejection` 5.0 s.
- **integration.** Landed (`bef9fc90`, `2a50babc`).
- **gate-ci.** Landed: `check-ci` is `[parallel]` in the [`Justfile`](../../Justfile).

So the unit target now waits on a new round of the cli-run and misc-unit items, over the tests
named above; nothing in the five items as written is left to build.

**Cut 2026-10-08:** the 15 s and both 5 s `internal/cli/run` tests, and
`TestReadAckTimeoutIsNotARejection`, each now take under half a second, with no assertion changed.
The 15 s was the keeper's `confirmGone` polling its whole bound (`keeperGoneAttempts`, 75 polls
200 ms apart) against a fixture runtime that always lists the container; the two 5 s tests were
`serviceReadyTimeoutDefault`, as inferred above; the svcendpoint test waited out
`handshakeTimeout`, now a variable. The six `internal/packsrc` refresh-timeout tests remain.

**Bounded refresh-wait first slice, 2026-10-08 (source/test work, not a measurement):** three existing
fetch/helper cases now cancel an existing `Store.Ctx` only after the wrapper or its pipe-inheriting
helper acknowledges the real fetch invocation. Each publishes the complete PID through a sibling
temporary file followed by an atomic rename; the tests include a controlled publication-gap
regression. Their 3 s store timeout remains a local-git safety
budget; cancellation is not described as a deadline. The non-detached case still waits for the
production 3 s `WaitDelay` backstop to actually fire. The other three deliberate timer proofs remain:
the exact-ref-lookup timeout (3 s), the real stalled-HTTP deadline (2 s), and the shared clone/fetch
budget (6 s). The lookup was not converted: canceling the store parent also cancels the later cached
ref resolution, so that path cannot preserve the existing cached-commit/Warning contract without a
production context-policy change, which is out of scope. The HTTP and shared-budget cases likewise
remain unchanged.

**Event-driven, 2026-11-12 (source/test work, not a measurement):** three more waits now end on an
event, with no assertion dropped that a regression could pass.

- `TestRefreshCancellationIsBoundedWithoutDetach`, the non-detached case above, shortens
  `gitWaitDelay` (a variable now, assigned only by the test) to 300 ms. Its helper holds git's
  output pipe for the whole test, so Refresh returning while the helper still runs is what proves
  `WaitDelay` bounded the wait. The old one-second ceiling on the return is gone. That was an
  elapsed-time pass condition, and the helper check covers the same regression. The lower
  bound stays, since load only makes a return later.
- `TestStartDetachedDoesNotWaitAndDetaches` and `TestWaitForScratchRemoversWaitsForTheSpawnedChild`
  in `internal/cli/run` no longer give their child a `sleep 2` or `sleep 1.5`. The child blocks on
  a named pipe the test releases. A starter that waited on its child would never return, and a
  readiness-budget guard turns that into a red test. The remover's lock is certain to be held
  until the release, and the child writes its facts to a second named pipe instead of a file the
  test polled.

Left as they are, because they are not clock waits a seam can remove:
`TestAConcurrentSweepNeverTakesASessionThatIsStartingUp` and `hostservice`'s
`TestASocketPathThatExistsAccepts` catch a race by repetition. `TestADeadLaunchersLockStillAges`
proves an absence: no heartbeat touches the lock for five beats. The three timer proofs above
are unchanged.

### Retaken 2026-10-08 on the clean source tree

**MEASURED** against `b2eeffc12b631d5cda108238e77a6c4cb5bb777c`, with the source tree clean before and after each command. The two recipe-1 runs were sequential; recipe 3 was run three times sequentially. Every command exited 0. The measurement ran in a Linux rootful jail with 32 CPUs visible. No other heavy command or suite was visible from the jail during the runs, but host-wide idleness could not be verified. The process umask was `022`. The sampled one-minute load averages were 12.05 and 14.17 at the two unit starts, then 11.57, 10.34 and 4.52 at the three integration starts.

| Measurement | Run 1 | Warm run / runs 2–3 | Median or warm result | Target | Result |
| :--- | ---: | ---: | ---: | ---: | :--- |
| Unit `go test -count=1 -json -short ./...` wall time | 124.156 s | 123.287 s | 123.287 s (warm) | ≤ 25 s | Not met |
| Full integration `go test -count=1 -json -timeout 0 ./integration` wall time | 676.432 s | 631.301 s; 606.978 s | 631.301 s (median of three) | ≤ 450 s | Not met |

The package `Elapsed` values in Go's JSON output are not command wall times; the table uses the external wall measurements. The Linux integration runs did not exercise native macOS coverage: 0 `macos-user` tests executed and 91 were skipped. This limits what the green integration result establishes.

The warm unit run's largest package `Elapsed` values provide an audit order, not an attribution to a single test and not a sum of wall time:

| Package | Elapsed in warm unit run |
| :--- | ---: |
| `internal/cli/run` | 121.213 s |
| `internal/cli` | 96.053 s |
| `internal/entrypoint` | 72.050 s |
| `internal/packsrc` | 31.145 s |
| `integration` under `-short` | 30.989 s |

Neither numeric target was reached, and the run cannot establish an idle-target check because host-wide idleness was not observable. These timings make no claim of improvement or causality relative to earlier source trees or different machine loads. The next source step is to audit the dominant package test setup and the remaining deliberate timer waits described above, then select the smallest safe follow-on; do not introduce a new timing framework or a global parallelism limit based on this data.

> [!NOTE]
> An earlier attempt is excluded from these measurements: two capture tests failed because the runner's restrictive inherited umask made copied test fixtures mode `0700` instead of the intended `0755`. The runner was corrected to set the test process umask to `022`, and both focused capture tests passed before this completed retake. This was a fixture-permission measurement-harness defect, not evidence of a product regression.

### The v0.25 test overhaul, recorded 2026-12-05

**Recorded at `9ca3b3d82`**, which contains the three v0.25 overhaul commits: `b95317dba`
(`internal/cli`), `a940d7a49` (`internal/cli/run` and `internal/entrypoint`) and `fc1491bdc` (the
Linux integration shards). The overhaul is planned in
[the anti-slop plan](../design/anti-slop-and-test-overhaul-plan.md#task-t16-record-the-v025-speedup).
Under [AS-D5](../design/anti-slop-and-test-overhaul.md#AS-D5), this entry records only facts that
need no whole-suite run. No whole-suite `go test` and no `gh` API call was made for it.

**Deferred to the standing idle-host retake:** the unit wall time (recipe 1), the integration
median of three (recipe 3) and the CI shard spread after a push (recipe 4). Retake them the way
[the 2026-10-08 retake](#retaken-2026-10-08-on-the-clean-source-tree) was taken, on a host whose
idleness can be checked, and record them beside the rows above. Until then, the 2026-10-08 figures
(123.3 s warm unit, 631.3 s integration median) are the latest whole-suite times.

**Top-level test functions**, counted as lines matching `^func Test` in each directory's own
`*_test.go` files (`git grep -h '^func Test' <sha> -- ':(glob)<dir>/*_test.go' | wc -l`; the count
includes `TestMain`). The design's baseline is `bdf365a3c`. `83a5a0eb9` is the parent of
`b95317dba`.

| Directory | `bdf365a3c` (design baseline) | `83a5a0eb9` (before the `internal/cli` overhaul) | `b95317dba` (after it) | `9ca3b3d82` (recorded) |
| :--- | ---: | ---: | ---: | ---: |
| `internal/cli` | 3,422 | 3,435 | 3,413 | 3,418 |
| `internal/cli/run` | 3,206 | 3,221 | 3,221 | 3,222 |
| `internal/entrypoint` | 2,018 | 2,016 | 2,016 | 2,016 |
| `integration` | 739 | 740 | 740 | 740 |

The `internal/cli` overhaul removed or merged 22 tests net; later work added 5 back. Other work
added tests between the baseline and the overhaul, so the drop against `bdf365a3c` is only 4. The
`internal/cli/run` and `internal/entrypoint` overhaul (`a940d7a49`) rewrote assertions and left
both counts unchanged. `fc1491bdc` left the `integration` count unchanged too: it merged one test
into `TestBlockedTools` and added a symlink-escape boundary test.

**`internal/cli` `git` starts and wall time**, quoted from `b95317dba`'s commit message, not
re-measured. The test binary was built with `go test -short -c`, run from `internal/cli` with
`-test.short`, and a `PATH` shim counted every `git` start. The machine was shared and heavily
loaded (one-minute load average about 100 to 300), so these wall times are noisy readings, not an
idle-host target check:

| What | Before (`83a5a0eb9`) | After (`b95317dba`) | Change |
| :--- | ---: | ---: | ---: |
| The 570 patched-fork fixture tests, back to back: wall time | 1,439 s | 332 s | −1,107 s (−77%) |
| The same 570 tests: `git` starts | 11,152 | 10,564 | −588 (−5.3%) |
| The whole package: wall time | about 2,184 s | 2,092 s, under a higher load | about −92 s |
| The whole package: `git` starts | 13,213 | 12,565 | −648 (−4.9%) |

Most of the wall-time drop comes from the fixture tests now running in parallel, each in a child
process of the test binary. Before `b95317dba`, no test in the package ran in parallel. The
`git`-start drop comes from writing upstream tags as loose ref files instead of running `git tag`,
and from children reusing the parent's `git version` answer. The earlier rows were measured with a
different command (`go test -json` with a counting wrapper): 48,536 starts on 2026-10-16, then
23,852 and 20,017 on 2026-11-03 ([below](#internalcli-on-the-maintainers-mac-is-git-spawn-bound-2026-10-16)).
They describe different trees and are not a series with the rows here.

**Predicted Linux integration shard balance.** CI runs the Linux integration suite in 2 shards
(`INTEGRATION_SHARDS: 2` in [`ci.yml`](../../.github/workflows/ci.yml)). Before `fc1491bdc`, each
shard took every other name from the sorted listing (round-robin). Now `scripts/nightly-shard.py
select` balances the names by the durations in
[`.github/linux-integration-durations.txt`](../../.github/linux-integration-durations.txt). The
prediction below runs both splits offline over the same listing, the 730 unique top-level `Test*`
names in `integration/*_test.go` at `9ca3b3d82`, and weighs each split with that table:

```console
$ git grep -h -E '^func Test[A-Za-z0-9_]*\(t \*testing\.T\)' 9ca3b3d82 -- ':(glob)integration/*_test.go' \
    | sed -E 's/^func (Test[A-Za-z0-9_]*).*/\1/' | sort -u | rg -vx 'TestX' > all
$ python3 scripts/nightly-shard.py select --durations .github/linux-integration-durations.txt --total 2 --index 1 < all > bal1
$ python3 scripts/nightly-shard.py select --durations .github/linux-integration-durations.txt --total 2 --index 2 < all > bal2
$ awk 'NR % 2 == 1' all > rr1; awk 'NR % 2 == 0' all > rr2
```

`TestX` is dropped because it appears only inside a string literal in `barehome_test.go`. The
`go test -list` that CI runs would not list it.

| Split | Shard 1 | Shard 2 | Spread |
| :--- | ---: | ---: | ---: |
| Round-robin (before `fc1491bdc`) | 365 tests, 15,783 s | 365 tests, 13,841 s | 1,943 s (12% of the longer shard) |
| `nightly-shard.py select` (after) | 165 tests, 14,812 s | 565 tests, 14,812 s | 0.1 s |

The two balanced shards together hold the whole listing exactly once. 121 of the 730 names are not
in the table, and the script weighs each at the table's mean, 40.1 s. ⚠ **These seconds are not
Linux times.** The Linux table is still seeded from
[`.github/nightly-macos-durations.txt`](../../.github/nightly-macos-durations.txt), the macOS
nightly's measured durations, until it is regenerated from Linux shard logs with
`python3 scripts/nightly-shard.py durations <logs>`. So the table shows that the partition is even
by the table's own weights. Only the deferred recipe 4 can show the spread on CI's Linux runners.
Two more limits: on Linux, CI's `go test -list` leaves out the tests in build-constrained files,
which this listing counts; and a stale table costs balance, never coverage.

### Landed 2026-12-07: local integration sharding (TS-D3) and remaining timer-wait cuts

All code tasks in [the companion implementation plan](test-suite-speed-plan.md) (`ts1`–`ts3`)
landed on 2026-12-07 and were verified with targeted unit and script regressions on the combined
tree (`75e06b329f3b`):

- **Opt-in local integration sharding (`ts1`, [TS-D3](#TS-D3), `d488b1501`):** added
  [`scripts/run-integration-shards.py`](../../scripts/run-integration-shards.py), its offline
  regression suite
  [`scripts/test_run_integration_shards.py`](../../scripts/test_run_integration_shards.py) (wired
  into `lint-ci`), and the opt-in `just test-integration-sharded shards="4" *args:` recipe in
  [`Justfile`](../../Justfile). The runner lists tests via `go test -list '.*' ./integration`,
  partitions them through [`scripts/nightly-shard.py`](../../scripts/nightly-shard.py) against
  [`.github/linux-integration-durations.txt`](../../.github/linux-integration-durations.txt) on
  Linux or [`.github/nightly-macos-durations.txt`](../../.github/nightly-macos-durations.txt) on
  darwin (overridable via `--durations`), refuses `--shards < 1`, caps effective shards to
  `len(tests)`, runs separate `go test -count=1 -timeout 0` processes concurrently with per-shard
  logs and `YOLO_TEST_REAL_PACK_INSTALLS=1` by default, and verifies disjoint exhaustive coverage.
  `just test` remains serial and `integration/` remains free of `t.Parallel()`.
- **Event-driven cuts in `internal/entrypoint` and `internal/packsrc` (`ts2`, `a2e119741`):**
  - `internal/entrypoint/packbootchecks_test.go`: `TestATimedOutBootCheckLeavesNoGrandchild`
    replaced its 1.5 s `time.Sleep` with atomic PID publication and direct post-timeout liveness
    verification (`ESRCH` or unreaped zombie `'Z'`).
  - `internal/entrypoint/prelaunchrefresh_test.go`: shortened `probeBeat` from 200 ms to 50 ms
    (the minimum safe floor for the detached bash heartbeat subshell).
  - `internal/packsrc/refresh_fix_test.go` and `internal/packsrc/store.go`:
    `TestRefreshSharesOneBudgetAcrossCloneAndCheckout` replaced its 2.5 s + 4.5 s sleeps with a
    `newBudgetHook` (`manualDeadlineCtx`) and PID readiness publication;
    `TestRefreshTimeoutEndsAStalledHTTPRemote` removed its elapsed-time pass ceiling
    (`took > store.Timeout+gitWaitDelay/2`) while keeping the real stalled-HTTP timeout assertion
    and leaving the exact-ref-lookup production context policy intact.
- **Event-driven cuts in `internal/cli/run` (`ts3`, `c000aff50`):**
  - `internal/cli/run/hostdaemonsupervise_test.go`: removed five post-end fixed sleeps
    (100–200 ms) and reduced `ServiceReadyTimeout` in
    `TestARestartThatNeverBecomesReadyCountsAsADeath` from 5 s to 500 ms.
  - `internal/cli/run/hostservicelifecycle_test.go`: lowered grandchild timeouts in
    `TestPerJailRecordlessStartupReasonCleanup` from 1500 ms to 400 ms and exited its cleanup poll
    as soon as the result file appears.
  - `internal/cli/run/keeper_test.go` and `internal/cli/run/keeperbounded_test.go`: replaced a 1 s
    sleep in `TestAQuittingSessionFindsWhatItLeft` with channel synchronization, and removed the
    500 ms goroutine sleep and elapsed-time pass ceiling from
    `TestABoundedStopReturnsAtTheBoundAndNamesForce`.
  - `internal/cli/run/macosuserportrelay.go` and `internal/cli/run/macosuserportrelay_test.go`:
    changed `relayRetryInterval` to a `var` and set it to 20 ms in the three port-relay
    takeover/stop tests.

**Deferred whole-suite measurement checks (`AS-D5`):** idle-host whole-suite target retakes for
recipes 1 (unit wall time), 3 (three-run integration median), and 4 (CI shard spread) remain
operator-run measurement checks per [AS-D5](../design/anti-slop-and-test-overhaul.md#AS-D5) and
were not run on a shared lane host.

### `internal/cli` on the maintainer's Mac is git-spawn-bound (2026-10-16)

The maintainer's Mac (Apple Git 2.50.1, no Homebrew git) timed `internal/cli` out at the 20-minute
package limit (a lab report written on the Mac, filed in `4c7ecd1db`), while CI's macOS runner passes under it.

**MEASURED on Linux, 2026-10-16**: `go test -short -count=1 ./internal/cli` takes 170 s for 2347
tests. No test takes more than 4.1 s, and only 22 take 1 s or more (39 s together). With `git` on
`PATH` replaced by a logging wrapper, the package started **48,536 `git` processes**, spread across
572 tests: the 100 heaviest hold 45% of them, so no handful of tests is the cost. Most are the
product's own patched-fork replay (`rev-parse`, `rev-list`, `am`, `merge-tree`, `commit-tree`), not
fixture setup.

**MEASURED on that Mac, 2026-10-19 at `8d8e73653`, and it is 41 seconds:** `go test -short
-count=1 -timeout 60m ./...` reports `ok … /internal/cli 1241.180s`. The package **passes** — it
is not hanging, and no test in it fails — but 1241 s is 41 s past the gate's own
`-timeout=20m` of the time (the Justfile's `test-fast`), so `just check-ci` and `just done` could not go
green on that host while every other package passed. ⚠ **This supersedes the ~25-minute estimate
below as the number to plan against.** It also changes what the fix has to be worth: the levers
in this section are each a ruling and a build, and the gap they must close is 3.4% of one
package's wall time. `internal/entrypoint` is second at 722.8 s, so nothing else is near the
ceiling. A per-package timeout, or the first lever that saves a minute, settles it.

**MEASURED on that Mac, 2026-10-23 at `83ac7bb41`: the `/usr/bin/git` shim is a quarter of the
package.** 100 runs of `/usr/bin/git --version` take 20.0–21.1 ms each, against 10.1–11.2 ms for
the Command Line Tools binary it forwards to (`xcrun --find git`,
`/Library/Developer/CommandLineTools/usr/bin/git`), three interleaved rounds. `go test -short
-count=1 -timeout 0 ./internal/cli` then took **1127 s** with the shim (load average 2.3 at start)
and **872 s** with the CLT directory first on `PATH` (load average 5.2 at start), every test
passing both times. That is 255 s saved, 23%, under more load. The two heaviest tests went from
30.4 s to 21.6 s and from 22.2 s to 16.4 s. So the cheaper `git` on darwin, the second lever
below, is now measured; how yolo or its tests would pick that binary is still a ruling.
`internal/entrypoint` took 655 s the same day, so it does not approach the gate.

**The gate's bound, 2026-11-03 (raised to `3h` on 2026-11-24):** the per-package timeout settles
it. On 2026-11-03 the Mac timed `internal/cli` out again under `just done` (1359 s alone with
`-timeout 25m` while the macos-user and integration suites ran, the lab report
`2026-11-03-mac-slice-12a-witness-w1.md`),
and check-macos's three `internal/cli` shards summed to about 9 minutes on an idle runner, so the
work is legitimately that long. `SHORT_TEST_TIMEOUT` in
[`scripts/go_packages.py`](../../scripts/go_packages.py) is now the one bound (set to `45m` on
2026-11-03, and raised to `3h` on 2026-11-24 after `internal/cli` reached 15 min idle on Linux and
passed 45 min under host load), and both `just test-fast` and `just done`'s changed-package
`go test` take it; the latter took go test's default of 10 minutes before. The three levers below
were ruled 2026-11-03 (all three, fewer starts first); the bound only stops the gate from failing
on time when no test hung.

**INFERRED from the lab report's two timings, superseded by the measurement above:** the two tests it names take 45.9 s and 29.8 s on
the Mac, and start 1468 and 837 `git` processes on Linux, so each start costs about 31 to 36 ms
there. 48,536 starts at that cost is about 25 minutes, past the limit. Unmeasured: whether the cost
is the `/usr/bin/git` xcrun shim, which CI's Homebrew git skips, or per-exec scanning. To tell them
apart on the Mac, time 100 runs of `/usr/bin/git --version` against 100 of
`"$(xcrun --find git)" --version`.

So shortening real waits cannot fix this: the background-advance tests are not waiting, they are
starting `git`. The levers are fewer `git` starts per replay (a launch on the Mac pays the same
cost), a cheaper `git` on darwin, or running `git`-heavy tests in parallel. **Ruled 2026-11-03:**
all three, in that priority. Owner: *"A, and C if possible. B if it's easy."* Fewer starts per replay
comes first, because a real launch on the Mac pays the same cost; parallel tests second, where tests
can be made independent; the cheaper darwin `git` only if it is a small change.
The one wait cut made: `TestAppleListingQueryIsBounded` sets the `container ls` bound
(`appleListingBound`) to 100 ms instead of waiting out 2 s.

**Levers A and B built 2026-11-03; C not built.** A *replay* here is one run of a patched fork's
series onto a candidate commit (`WalkSeries` in [`replay.go`](../../internal/packsrc/replay.go));
a launch that builds pays two, the walk's and the build's copy into its source directory.

- **A, fewer starts per replay.** Three starts are gone, each with identical answers. The commits
  one `git am` made are read from the scratch repository's own `.git/HEAD` and loose commit
  objects, which replaces a `rev-list --reverse` (and the `rev-parse HEAD` after each member's
  `git am`). Any shape those files do not answer for falls back to git
  ([`scratchread.go`](../../internal/packsrc/scratchread.go)). With git 2.45 or later, whose
  `merge-tree` merges trees as well as commits, no pick is committed (`commit-tree`): the next
  pick merges onto the previous pick's tree. The base's and the first entry's object listing is
  one `rev-list` when both are complete (`probeComplete`). When anything is missing, the old
  one-at-a-time probe and fetch run unchanged. A filled-mirror replay of a two-member series onto
  a moved upstream now starts 7 gits, where it started 10, and
  `TestAFilledWalkStartsSevenGits` pins that count by subcommand.
- **B, the darwin `git`.** When `PATH` resolves `git` to Apple's `/usr/bin/git` shim, a store
  with no `Git` of its own runs `xcrun --find git`'s answer directly, asked once per process
  and developer directory ([`gitbin.go`](../../internal/packsrc/gitbin.go)). This reaches the
  product's patched-fork git only; test fixtures still call `git` from `PATH`. It has not been
  timed on the Mac.
- **C, parallel tests, is not built.** The `git`-heavy `internal/cli` tests are whole launches:
  their fixture (`newPatchedFixture`) calls `t.Setenv` for `HOME` and `XDG_CONFIG_HOME`, which
  the product reads through `paths`, and it swaps package-level functions
  (`programRefresh`, `hostApplyFromPackUpdate`). `t.Setenv` panics under `t.Parallel`, so
  making these tests independent means threading a home directory through the launch path.
  That is not a small change.
- **Not built: the build reusing the walk's replay.** A launch that builds replays the series
  twice, and handing the build the walk's finished tree would save the second replay. It would also
  skip what the second replay checks: that the walk's answer is not stale, the mirror refetch, and
  the lock that keeps the tree from changing between the two. Keeping those checks costs more than
  the replay it saves, so both replays stay.

**MEASURED on Linux, 2026-11-03** (this jail, 32 cores, other agents' load on the machine).
`internal/cli` started **23,852** `git` processes at `b2f9a0811`. Earlier work had already cut
that from 48,536, and the cut is not part of this change. After A it starts **20,017** (−16%):
`rev-list` went from 4,892 to 2,375 and `commit-tree` from 1,347 to 36. Wall time, with interleaved
runs of the two test binaries and no counting wrapper: before 415.5 s and 402.2 s, after 221.9 s and
354.6 s, every run passing. Load averages at the runs' starts were 12 to 37, from other agents. That
spread is the machine's load, not this change: on Linux a `git` start costs a few milliseconds, so
3,835 starts are seconds. These runs show no regression and measure no speedup. On the Mac, at 20–36 ms a start,
3,835 fewer starts are about 1.3 to 2.3 minutes (INFERRED from the per-start costs above, not
measured there).

```console
# A counting git first on PATH (each run's arguments, one line a run), then per-subcommand counts.
$ D=$YOLO_DURABLE_DIR/scratch/spawnlog; mkdir -p "$D/bin"
$ printf '#!/bin/bash\nprintf "%%s\\t%%s\\n" "$EPOCHREALTIME" "$*" >> "$GITCOUNT_LOG"\nexec /bin/git "$@"\n' > "$D/bin/git"; chmod +x "$D/bin/git"
$ GITCOUNT_LOG=$D/after.runs env -u YOLO_ALLOW_MISSING_PROGRAMS PATH="$D/bin:$PATH" \
    go test -short -count=1 -timeout 0 -json ./internal/cli > "$D/after.json"
$ wc -l < "$D/after.runs"
# Wall time: build both trees' test binaries (go test -c ./internal/cli) and run them alternately,
# each from its own internal/cli directory, with -test.short -test.count=1 -test.timeout=0.
```

**A flake seen once in four unit runs**, the second:
`TestEnvOverrideRefusesTheMacosUserLaunch` failed with `Refusing the macos-user launch: the
"openai-auth-broker" service (pack "openai-auth") did not start: listen tcp 127.0.0.1:44791:
bind: address already in use`, after the claude broker's front had logged `listening on
127.0.0.1:44791`. READ FROM CODE, the cause is production's: a served address is chosen by
listening on port 0 and closing the listener (`servedaddresses.go`), and a later listener in the
same launch can be handed that port before the daemon binds it. UNMEASURED: how often a real
launch is refused this way. **Fixed 2026-10-01:** a picked port is now held until the process that
serves it has it ([NC-D69](notch-convergence.md#NC-D69),
[HS-D26](../design/host-notch-services.md#HS-D26)), and
`TestAMacosUserDoorwaysPickedPortIsStillItsOwnWhenAnotherListenerAsksFirst` reproduces this flake
deterministically, by asking for the doorway's exact port before it opens.

## Where the time goes

### Unit tests: one package sets the wall time, and five of its tests are waiting on clocks

`go test` runs packages in parallel, so `internal/cli/run` sets the wall time. That package grew from
14.3 s and 457 tests on 09-03 to 40.8 s and 1064 tests now. Its tests run one at a time, and no test in
it calls `t.Parallel()`. The 15 slowest unit tests in the tree were all added between 08-13 and 09-25.

| Test(s) | Cost | Why | Evidence |
| :--- | :--- | :--- | :--- |
| `TestExternalServiceWaitsForCompleteEndpoint`, `TestExternalServiceRemovesStaleEndpoint` | 5.01 s each | `startExternalServiceHarness` never sets `o.ServiceReadyTimeout`, so these two tests wait for the production default. Other tests in the file set it to 300 ms. | [`hostservices_test.go:168`](../../internal/cli/run/hostservices_test.go#L168), [`:186`](../../internal/cli/run/hostservices_test.go#L186) |
| `TestWaitForRunningContainerGivesUpBounded` | 5.0 s | The loop checks its deadline with `o.Now()`, which the test can fake, but it sleeps with `time.Sleep`, which the test cannot. A faked clock therefore saves nothing. | [`lifecycle.go:513`](../../internal/cli/run/lifecycle.go#L513), [`stalecollision_test.go:106`](../../internal/cli/run/stalecollision_test.go#L106) |
| Two slow-span tests | ~3.1 s | The slow-span threshold was a fixed 1 s constant (now `var SlowSpanThreshold`), so each test had to wait past it for real. | [`perf.go:156`](../../internal/perf/perf.go#L156) |
| Four bootstrap tests in `internal/entrypoint` | ~8 s | The fake tool directory had no `fc-cache`, so these tests ran the real `fc-cache -f` (since changed to unforced `fc-cache`). | [`shell.go:392`](../../internal/entrypoint/shell.go#L392) |
| Four refresh-lock tests in `internal/entrypoint` (added 09-25) | 11.2 s | They sleep. | measured, recipe 1 |

Together that is about 18.2 s of `internal/cli/run`'s 40.8 s, and about 19 s of
`internal/entrypoint`'s 28.6 s.

### The gate: slower tests, a second lint pass, and a cache that kept getting invalidated

- **Lint gained 43 s on 09-13**, when the darwin `go vet` and `staticcheck` pass was added
  (the `lint` recipe in the [`Justfile`](../../Justfile)). The Justfile comment gives the reason and puts the cost
  at "roughly doubles a COLD `just lint`".
- **`lint-ci` and `test-fast` run one after the other.** Running them concurrently with `just`'s
  `[parallel]` attribute saved about 7.5 s in a local trial (54.0 s to 46.5 s).
- **The Go test cache was rarely reused, for two reasons.**
  1. Git puts `libexec/git-core` first on `PATH` when it runs a hook, and many tests read `PATH`, so a
     hook run never reused the cache from a hand run. That hook was retired in `eb0af5ee`.
  2. Tests in `internal/cli/run` append to `internal/cli/run/.yolo/housekeeping.log`, a file inside
     the source tree. Its size was 269 kB on 09-27. Any change to it invalidates that package's cached
     results.
- **A fresh worktree pays the cold cost**: about 65 s for its first gate, against about 10 s warm.
- **`-trimpath` saves 13–14 s cold on `vet` and `staticcheck`, and is not used.** It cannot be used
  with `go test`, where 42 tests fail under it; and on the lint passes a cached finding replays the
  file path of whichever checkout produced it, so it can name a sibling worktree (found in review,
  2026-09-28). The gate's measured gain comes from `[parallel]` instead.

### Integration: the tests that already existed did not slow down

The 44 integration tests added since 09-24 cost 228 s. Six of them account for 209 s:

| Test | Cost |
| :--- | :--- |
| `TestImageCopyLockSerializesConcurrentLaunches` | 97.9 s |
| `TestAnAttachKeepsThePackTreeTheJailBootedWith` | 33.5 s |
| `TestArchiveDeltaRetryRecoversAnOverClaim` | 29.2 s |
| `TestAttachRefusesAJailThatCannotReceiveTheSelection` | 20.3 s |
| `TestPodmanHomeIsAPerJailReadOnlySkeleton` | 19.3 s |
| `TestAttachRestartsAnOlderJailAtATerminal` | 8.6 s |

On CI, the tests that build nix image variants take 104–147 s each, against 2–29 s locally. The likely
cause is a cold nix store on the CI runner, but that is inferred and has not been measured.

### Concurrency: overlapping runs fail, and the failures cost more than the runs

On 09-27, 6 of 16 full runs that overlapped another full run failed. Of 21 runs with nothing
overlapping, 1 failed. The failed runs cost about 3,173 s, and re-running them cost another 26 min.
Two tests failed:

- **`TestYoloCheckValidConfig`** ([`cli_test.go:149`](../../integration/cli_test.go#L149)).
  `yolo check` probes every running jail on the machine
  ([`sections_loopholes.go:553`](../../internal/cli/check/sections_loopholes.go#L553)), so this test
  also sees the jails a concurrent run started.
- **`TestImageCopyLockSerializesConcurrentLaunches`**
  ([`concurrentlaunch_test.go:717`](../../integration/concurrentlaunch_test.go#L717)). It holds the
  machine-wide image-copy lock and removes the jail image's names from the shared podman store, so a
  concurrent run both waits on that lock and loses the image it expected.

Both are isolated, and no suite-wide lock serializes runs ([OQ-TS1](#decision-ledger)):

- `bef9fc90` makes `TestYoloCheckValidConfig` set aside a failure row that names another run's
  jail. Any other failure still fails the test.
- `2a50babc` isolates `TestImageCopyLockSerializesConcurrentLaunches` with a cross-run lock of its
  own, which is not a suite-wide lock. Every integration test holds it shared, so two runs'
  ordinary tests still interleave. Only the tests that take machine-wide state over hold it
  exclusively and run alone: the image-copy lock test, and the openai-auth and aws-auth broker
  tests, which own a host daemon whose socket and port are fixed per machine.

### Frequency: the rule that raised it has been replaced

A memory rule written on 09-26 told every builder to run the integration suite. After that, each code
workflow ran it 4–6 times. [AGENTS.md](../../AGENTS.md#testing) now says to run the full suite once per
landing (`eb0af5ee`).

The pre-commit hook was in place from 09-20 to 09-27. It raised the cost of a commit from 0.1 s to
34–52 s. Across 558 commits that ran it, that came to 4.05 agent-hours, and 136 of those runs were on
a tree that had not changed since the previous run. The hook is now retired.

### Usage-limit stalls: larger turns, not slower ones

On 09-27, 5 h 45 m of 21 h 36 m was spent waiting on usage limits. The median model turn latency did
not change (5.0–5.3 s). What changed is the size of each turn: context grew from about 160k tokens to
about 255k, and effort went from high to xhigh. Spending less of the quota each hour is what reduces
these stalls, and the [orchestration rules](#orchestration-rules) are how.

## Targets

| Measure | Target | How it is reached |
| :--- | :--- | :--- |
| Unit `-short` wall time | ≤ 25 s | Removing 18.2 s of waits brings `internal/cli/run` to about 22.6 s, which then sets the wall time. |
| `just check-ci`, warm | ≤ 30 s | 54 s, minus about 18 s of faster tests, minus 7.5 s from `[parallel]`, is about 28.5 s. |
| Integration suite, local | ≤ 450 s | The concurrency fixes do not speed up a run that has nothing overlapping it. Getting here requires cutting the six new tests, and the 97.9 s test first. |
| Full integration runs | One per landing | Already the rule ([AGENTS.md](../../AGENTS.md#workflow) step 4). This plan makes that one run reliable when another is running. |

A target is met when [the measurement recipe](#measurement-recipe) reproduces it on a warm cache.
For the integration suite, that means the median of three runs with nothing else running.

## Work items being built now

Each item is owned by one partition, meaning one agent's set of files, so no two agents edit the same
file. The fixes are to tests and harnesses. None of them changes production behavior.

| Partition | Files it owns | What it fixes |
| :--- | :--- | :--- |
| **cli-run** | `internal/cli/run` | Sets a short `ServiceReadyTimeout` in `startExternalServiceHarness`. Makes `waitForRunningContainer`'s sleep go through the same seam as its clock, or gives the test a short deadline. Lets the slow-span tests use a lower threshold. Stops the package's tests writing `housekeeping.log` into the source tree. |
| **entrypoint** | `internal/entrypoint` | Adds a fake `fc-cache` to the bootstrap tests' tool directory. Shortens the four refresh-lock tests' sleeps, using the seams the code already has or a fake clock. |
| **misc-unit** | slow tests outside the two packages above | Points tests that list `/tmp` or `/dev/shm` directly (in `paths`, `loopholes` and `capture`) at a `t.TempDir()` root, where the code already has a way to pass one in. Reduces `hostservice`'s `TestASocketPathThatExistsAccepts`, which runs 2000 rounds with a tight `os.Stat` loop ([`bindready_test.go:26`](../../internal/hostservice/bindready_test.go#L26)). |
| **integration** | `integration/` | Makes `TestYoloCheckValidConfig` check only its own workspace's jail. Isolates the image-copy lock test from state a concurrent run shares. Cuts the six new tests where their own setup allows. |
| **gate-ci** | `Justfile`, `.github/workflows/ci.yml` | Puts `[parallel]` on `check-ci`, after confirming that the `just` CI installs supports the attribute (CI downloads the latest `casey/just` release, [`ci.yml:129`](../../.github/workflows/ci.yml#L129)) and that a failure still ends the recipe with a non-zero exit. Optionally runs the four lint passes in parallel. Tried `-trimpath` for `vet` and `staticcheck`, then dropped it (above). |

These items must not do three things:

- Add `t.Parallel()` inside `integration/`. That package is serial by rule
  ([AGENTS.md](../../AGENTS.md#testing)), and
  [Why the suite is serial](#why-the-suite-is-serial-and-why-it-cannot-just-flip) explains why.
- Drop the darwin lint pass. Settled in [TS-D2](#TS-D2): the darwin pass stays in `just lint` / `just check-ci`.
- Weaken what any sped-up test asserts. Shortening a wait is allowed. Removing the check that followed
  the wait is not.

## Orchestration rules

These rules come from the frequency, hook and usage-limit findings above. They change how agents are
run, not how the code is written.

1. **Run the full integration suite once per landing**, on the combined tree. It is not run once per
   builder or once per reviewer ([AGENTS.md](../../AGENTS.md#workflow) step 4).
2. **Land from one long-lived landing worktree that stays warm.** A fresh worktree's first gate costs
   about 65 s, against about 10 s warm.
3. **Do not poll.** Wait on the process, or use a background task that reports when it exits. Do not
   run a loop that re-checks status.
4. **Give each agent its own scratch log.** Concurrent agents must never tee into the same file.
5. **Run review agents at high effort, not xhigh.** Turn latency did not change on 09-27, but the
   quota each turn used did.
6. **Run mutation testing only on the packages the diff touches**, not on the whole tree.

## Out of scope

- Running tests in parallel inside `integration/`.
  [The in-process alternative](#the-in-process-alternative-bounded-tparallel-parked) covers that,
  and it stays retired in favor of separate shard processes ([TS-D3](#TS-D3)).
- The CI runners' cold nix store. Its cause is inferred, not measured, so there is nothing to fix yet.
- Model turn latency. It did not change.
- A variable that skips the store-changing integration tests outside a landing
  ([OQ-TS3](#decision-ledger)). A run that is not a landing already runs only the integration
  tests its change reaches, so the switch would save nothing and add a way to land with those
  tests skipped.

## Measurement recipe

Run these from a clean checkout of the commit being measured. For a past tree, use
`git worktree add "$S/tree" "$(git rev-list -1 --before=2026-09-03T23:59 main)"`. Set
`S=<scratch dir>` first. **Measurement recipe:** The recorded 2026-10-08 runner removed five environment variables before each command: `YOLO_VERSION`, `YOLO_HOST_LAYERS`, `YOLO_SERVICE_AWS_AUTH_ENDPOINT`, `AWS_CONTAINER_AUTHORIZATION_TOKEN` and `AWS_CONTAINER_CREDENTIALS_FULL_URI`. Recipe commands below spell out the same isolation rather than implying that only the two previously listed flags were unset.


```console
# 1. Unit wall time, per-package time, and the slowest tests. Run twice and keep the second (warm) run.
$ time env -u YOLO_VERSION -u YOLO_HOST_LAYERS \
    -u YOLO_SERVICE_AWS_AUTH_ENDPOINT \
    -u AWS_CONTAINER_AUTHORIZATION_TOKEN \
    -u AWS_CONTAINER_CREDENTIALS_FULL_URI \
    go test -short -count=1 -json ./... > "$S/unit.json"
$ jq -r 'select(.Action=="pass" and .Test==null) | "\(.Elapsed)\t\(.Package)"' "$S/unit.json" | sort -rn | head
$ jq -r 'select(.Action=="pass" and .Test!=null) | "\(.Elapsed)\t\(.Package)\t\(.Test)"' "$S/unit.json" | sort -rn | head -20
$ go test -short -list . ./internal/cli/run | rg -c '^Test'

# 2. The gate: warm (second of two runs) and cold (fresh caches).
$ time just check-ci
$ time env GOCACHE="$(mktemp -d)" STATICCHECK_CACHE="$(mktemp -d)" just check-ci

# 3. The integration suite, and its slowest tests (median of three runs, with no other suite running).
$ time env -u YOLO_VERSION -u YOLO_HOST_LAYERS \
    -u YOLO_SERVICE_AWS_AUTH_ENDPOINT \
    -u AWS_CONTAINER_AUTHORIZATION_TOKEN \
    -u AWS_CONTAINER_CREDENTIALS_FULL_URI \
    go test -count=1 -timeout 0 -json ./integration > "$S/integ.json"
$ jq -r 'select(.Action=="pass" or .Action=="fail") | select(.Test!=null) | "\(.Elapsed)\t\(.Action)\t\(.Test)"' "$S/integ.json" | sort -rn | head -20

# 4. CI step and job durations (needs a token that can read the repository).
$ gh run list --workflow ci.yml --branch main --limit 20 --json databaseId,createdAt,conclusion
$ gh run view <id> --json jobs --jq '.jobs[] | .name as $j | .steps[] | [$j, .name, .startedAt, .completedAt] | @tsv'

# 5. Full integration runs per day, counted from session transcripts (UTC dates).
$ fd -e jsonl . ~/.claude/projects/-workspace | xargs -d '\n' jq -r '
    select(.type=="assistant") | .timestamp as $t | .message.content[]?
    | select(.type=="tool_use" and .name=="Bash") | .input.command
    | select(test("(go test[^|;&]*\\./integration|just test( |$))") and (test(" -(run|list|short|c) ")|not))
    | $t[0:10]' 2>/dev/null | sort | uniq -c
```

The hook's cost, the usage-limit stalls, and the concurrency failure counts were each worked out once
from 09-27's session transcripts. They have no recipe here: the hook has been retired, and the other
two depend on how a particular day's agents were scheduled.

## Mac witness: the darwin `just done` fixes (2026-11-03)

The W1 lab report's short-suite failures
were fixed on Linux (merged as `b208e4f51`): the symlinked-root bug in `scripts/completion-check.py`'s
`go_graph`, the GC-closed lease in `TestHostPiLaunchGetsItsOwnSessionHome`, the sleep in the bounded
command test's helper, the brokerhook start-up allowance, and one `SHORT_TEST_TIMEOUT` (45m) for
`test-fast` and `just done`, which had used Go's default 10m. The owner's Mac agent re-runs, on `main`,
and appends the results to that lab report:

1. `python3 scripts/test-go-packages.py` with the default `TMPDIR` (under `/var/folders`): all pass.
2. `go test -short -count=3 -run '^TestHostPiLaunchGetsItsOwnSessionHome$' ./internal/cli`: passes; it
   exercises the new `/dev/fd` close-on-exec check on darwin.
3. `go test -short -count=5 -run '^TestBoundedCommand' ./internal/hostservice`, then
   `pgrep -f hostservice.test`: passes, and no leaf process is left.
4. `go test -short -count=1 -run '^TestAHook' ./internal/brokerhook`: passes.
5. `python3 scripts/test-completion-check.py`: passes.
6. `just done` (the full `just check-ci`), under the same load as the report's section 9 if practical: the
   only expected failures are none (the four `kern.procargs2` tests were fixed in `f25911eb3`); report
   the `internal/cli` package's time.

*Run 2026-11-03 at `fd702e9fb`* (lab report section 10):
items 1–5 pass. `just done` failed on one load flake,
`TestSharedDemandPublicHostProcessesProducerInterruptSecondRemains` (a TempDir cleanup race; it
passes `-count=10` alone). `internal/cli` took 1574 s.

## Integration sharding: separate processes, not `t.Parallel`

Absorbed 2026-11-12 from the integration-parallelism plan, which was parked on 2026-07-20 and
re-checked 2026-08-23 and 2026-09-30. It was deferred deliberately: CI runners are free, so
integration wall time is a convenience rather than a cost, and the fast local loop
(`just test-fast`) never runs the container tests, which `requireJail` skips under
`testing.Short()`. It pays off only when someone runs the full container suite locally and wants
it faster than serial. Settled in [TS-D3](#TS-D3) (designer decision, 2026-12-03) and built on 2026-12-07
(`just test-integration-sharded`, `d488b1501`): an opt-in local sharding recipe.

### Why the suite is serial, and why it cannot just flip

`integration/` runs strictly serially, and `integration/harness_test.go` carries the rule that
nothing in it may call `t.Parallel()`. Loading the image once in `TestMain` is necessary but not
sufficient for parallelism, because **every** `yolo run` re-enters the shared load path: the
image-load sentinel `last-load-<runtime>` lives at one global path under `paths.BuildDir()`
(`image.LoadSentinelPath`, written from `AutoLoadImage` in `internal/image/autoload.go`), and
tests with `packages:` configs (`packages_test.go`) trigger extra `--impure` image rebuilds and
`podman load`s on that sentinel and the shared nix build root. Two tests in parallel would race on
both.

### What changed under it by 2026-09-30

- **The shared state is now locked, not isolated.** `requireJail` calls `isolateHome`, which
  points `HOME` at a per-test temp dir, and each `go test` process gets a yolo state dir of its own
  (`integration/runstore_test.go`). But `build`, the load sentinel and the GC roots, is linked back
  to the machine's on purpose, because the image reaper must see every jail's images. The sentinel
  is written under a lock in `internal/image/autoload.go`, and image copies take the machine-wide
  lock in `internal/image/copylock.go`.
- **Separate test processes may overlap safely.** `integration/machinelock_test.go` is a cross-run
  readers-writer lock: every container test holds it shared, and the tests that take machine state
  over (`requireJailExclusive`) hold it exclusive. It was added after the overlapping-run failures
  of 2026-09-27 ([Concurrency](#concurrency-overlapping-runs-fail-and-the-failures-cost-more-than-the-runs)).
- **In-process parallelism would hit a Go rule.** `isolateHome` sets `HOME` with `t.Setenv`, and
  Go's `testing` package refuses `t.Setenv` in a test that calls `t.Parallel()`, so in-process
  parallelism needs `HOME` passed per command instead. The machine lock's bookkeeping is also one
  package variable (`heldMachineLock`) because the tests run serially.
- **CI already shards the macOS suite across jobs.** `.github/workflows/nightly-macos.yml` runs
  separate shard jobs. Their number was doubled on 2026-09-13 after shards hit the 50-minute cap and
  raised with a 75-minute cap on 2026-09-15 (`7b59711f`); since 2026-11-02 the partition is balanced
  on measured per-test durations by [`scripts/nightly-shard.py`](../../scripts/nightly-shard.py),
  not round-robin. That is sharding across runners, not `t.Parallel()`, and it is the one place
  where integration wall time has cost evidence rather than convenience.
- **The cheaper win landed first.** The launch merges from the timing analysis cut container count
  with no parallelism risk (`c4ae68a`: the zbar trio, the cli blocked-tool trio, six isolation
  probes and the gated cgroup pair, merged into `packages_test.go`, `cli_test.go`,
  `isolation_test.go` and `cgroup_test.go`).

### Four shards against one serial run, 2026-10-01

**MEASURED** in a jail at `d4e435a3` (nested podman), with the four in-jail variables unset and
`YOLO_TEST_REAL_PACK_INSTALLS` unset. The machine was not idle: other agents' workflows ran beside
both runs, so both walls are upper bounds. The shards were cut round-robin from
`go test -list . ./integration` order (291 tests), and each shard was its own
`go test -count=1 -timeout 0 -json -run '^(<its names>)$' ./integration` process, all four started
together:

| Run | Wall | Per process | Outcome | Load average (1 min) |
| :--- | :--- | :--- | :--- | :--- |
| Serial, one process | **498.0 s** | — | 246 passed, 45 skipped | 9 at start, 26 at end |
| Four shards | **240.0 s** | 240.0, 140.9, 134.6 and 158.2 s | 245 passed, 45 skipped, 1 failed | 18 at start, 43 at end |

The one failure was `TestCaptureRecordsAnInstallerIntoTheStore`, which read the capture manifest's
exclusion list while that session had a change to the list uncommitted; it passed alone once its
assertion was updated, so it is not a sharding fault. No test failed for sharing the machine.

- **The wall halved, and the shards were not balanced.** The four processes spent 674 s between
  them, 35% more than the serial run's 498 s, which is what four jail launches at once cost on a
  shared machine. Shard 0 set the wall: it drew `TestTheSlotReapsLeftoverScratchVolumes` (78.4 s)
  and `TestPackRendersConfigAndLauncher` (54.2 s here, against 9.5 s serial), while the other three
  finished 82 to 105 s earlier. Round-robin by name is not balance by time.
- **The cross-run lock serialized what it should.** The exclusive tests' waits
  (`waited <n>s for another integration run's exclusive test`) summed to 59.7, 23.7, 13.7 and
  15.0 s per shard. Some may have been waits on other agents' runs, which take the same lock.

So separate shard processes already work, without any in-process `t.Parallel`, and nothing had to
change for it.

### The in-process alternative: bounded `t.Parallel`, parked

The original plan, rejected by [TS-D3](#TS-D3) in favor of separate shard processes:

1. **Give each test its own global-storage root** (point `HOME` at a per-test `t.TempDir()` in the
   harness's `runCommand`), so the sentinel, nix build root and image cache stop being shared.
   Container names already cannot collide: they derive from the per-test workspace through
   `naming.FromWorkspace`. The crux is cost: a per-test global storage could reload the image per
   test, so the isolation must be surgical (keep the loaded image shared, isolate the sentinel and
   build-root writes), or accept the reload only for the `packages:` tests. Measure before
   committing.
2. **Bounded `t.Parallel()`**, capped with `go test -p N` or a semaphore in the harness. **N is
   bound by memory, not cores**: each jail is a real container or VM (Apple Container runs a VM per
   container), so 32 cores do not mean 32 jails. Start at N=4 and tune against runner memory.
3. **Update AGENTS.md** from "no `t.Parallel()`" to "bounded `t.Parallel()` with per-test global
   storage, capped by `-p N` sized to memory", keeping the real invariant: no unbounded fan-out,
   and shared-state isolation as a precondition.
4. **Verify** in a nested jail at N>1: no sentinel or build-root races, no container-name
   collisions, no out-of-memory kill. Re-run several times, since races are probabilistic.

### Its risks

- A naive per-test global storage could *increase* total work through repeated image loads.
- Apple Container's per-VM memory footprint is the real cap; an over-eager N runs the runner out of
  memory, the class of failure CI's "Free disk space" purge guards against (`9cf52bc`).
- Failure attribution stays clear: each test still stands alone.

## Open Questions

None. Every filed question is settled in the [Decision Ledger](#decision-ledger)
([OQ-TS1](#OQ-TS1), [OQ-TS2](#OQ-TS2), and [OQ-TS3](#OQ-TS3) are owner/standing rulings;
[OQ-TS4](#OQ-TS4) / [TS-D2](#TS-D2) and [OQ-TS5](#OQ-TS5) / [TS-D3](#TS-D3) are designer
decisions from 2026-12-03 that the owner may overturn).

## Decision Ledger

*Entries marked "Designer decision" below are reversible by the owner; entries marked "Owner
ruling" or "Maintainer ruling" record the owner's own calls.*

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="TS-D1"></a>**TS-D1** | **Maintainer ruling, a standing preference.** Slow agent work is answered by cutting duplicated work and slow tests, never by limiting how much runs at once. Given when a workflow that took hours drew the offer to run one workflow at a time: *"I don't want you to limit parallelism, I just want you to optimize things."* | 2026-09-27 | [Concurrency](#concurrency-overlapping-runs-fail-and-the-failures-cost-more-than-the-runs) | standing |
| <a id="OQ-TS1"></a>**[OQ-TS1](#OQ-TS1)** | **Answered by [TS-D1](#TS-D1), as leaned.** No machine-wide lock lets only one full integration suite run at a time: a lock that makes every other landing wait limits how much runs at once. Isolating the two tests that share state is the fix instead, the **integration** partition's work item, landed in `bef9fc90` and `2a50babc` | 2026-09-29 | [Concurrency](#concurrency-overlapping-runs-fail-and-the-failures-cost-more-than-the-runs), [Work items](#work-items-being-built-now) | yes |
| <a id="OQ-TS3"></a>**[OQ-TS3](#OQ-TS3)** | **Answered by the once-per-landing rule ([AGENTS.md Testing](../../AGENTS.md#testing)), as leaned: moot.** No variable skips the store-changing integration tests. A run that is not a landing already runs only the tests its change reaches, so the switch's one new effect would be a way to land with those tests skipped | 2026-09-29 | [Out of scope](#out-of-scope) | n/a |
| <a id="OQ-TS2"></a>**[OQ-TS2](#OQ-TS2)** | **Owner ruling (2026-11-03), not as leaned.** `ci.yml` sets `concurrency: cancel-in-progress: true` keyed on `${{ github.workflow }}-${{ github.ref }}` for every ref, `main` included, so a newer push cancels an older queued or running workflow. Built in `101f766b8`; the comment above `ci.yml`'s `concurrency` block records the ruling | 2026-11-03 | [`.github/workflows/ci.yml`](../../.github/workflows/ci.yml) | yes |
| <a id="TS-D2"></a><a id="OQ-TS4"></a>**TS-D2 ([OQ-TS4](#OQ-TS4))** | *Designer decision (2026-12-03, reversible by the owner).* **Keep the `GOOS=darwin` lint pass (`go vet` + `staticcheck`) in local `just lint` / `just check-ci`.** `just check-ci` is the single landing gate shared by local contributors and CI's `check-go` job; dropping darwin lint locally would reopen the CI-vs-local drift that caused issue #42 (darwin-only build-tag files going unchecked until push). On a warm cache the darwin pass is near-free, and `just check-ci` already runs `lint-ci` in parallel with `test-fast`; parallelizing the four `lint` passes themselves remains the clean optimization lever if cold lint ever becomes the long pole ([TS-D1](#TS-D1)). Rejected alternative: running darwin lint in CI only (saves cold local lint time only by blinding the local landing gate) | 2026-12-03 | [Work items](#work-items-being-built-now), [`Justfile`](../../Justfile) | yes |
| <a id="TS-D3"></a><a id="OQ-TS5"></a>**TS-D3 ([OQ-TS5](#OQ-TS5))** | *Designer decision (2026-12-03, reversible by the owner).* **Add an opt-in local integration-sharding `Justfile` recipe** (e.g., `just test-integration-sharded shards="4"`) that runs separate `go test` shard processes partitioned by [`scripts/nightly-shard.py`](../../scripts/nightly-shard.py) `select` against [`.github/nightly-macos-durations.txt`](../../.github/nightly-macos-durations.txt), keeping `integration/` strictly serial (`no t.Parallel()`) and keeping `just test` serial as the conservative default. Separate shard processes already overlap safely via `integration/machinelock_test.go` and halved Linux wall time (498.0 s → 240.0 s on 2026-10-01), aligning with [TS-D1](#TS-D1); reusing `nightly-shard.py` avoids round-robin imbalance without a second partitioner and still runs every test in `go test -list` regardless of table staleness. Rejected alternatives: no local sharding recipe (leaves a proven 2× speedup ad-hoc), in-process bounded `t.Parallel()` (requires dismantling `t.Setenv` in `isolateHome`, surgical sentinel/build-root isolation, and rewriting `heldMachineLock` for no gain over separate processes), and sharding `just test` by default (risks memory pressure on macOS Apple Container VMs or shared hosts) | 2026-12-03 | [Integration sharding](#integration-sharding-separate-processes-not-tparallel) | yes |
