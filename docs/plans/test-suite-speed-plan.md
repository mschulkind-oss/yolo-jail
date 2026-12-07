---
title: "Implementation plan: test suite speed"
date: 2026-12-07
status: accepted
stage: BUILT
planning-actions: none
next: "Operator-run idle-host whole-suite target retakes for recipes 1, 3, and 4 per AS-D5; Tasks ts1–ts4 are built and verified"
depends-on:
  - test-suite-speed.md
tags: [testing, ci, performance, plan]
summary: "Tree-grounded implementation plan for the remaining owed work in docs/plans/test-suite-speed.md: the opt-in local integration-sharding Justfile recipe (TS-D3), event-driven cuts to remaining real-clock waits in internal/entrypoint, internal/packsrc, and internal/cli/run, and doc graduation while keeping idle-host whole-suite retakes operator-run per AS-D5."
---

# Implementation plan: test suite speed

**Status:** 2026-12-07. **BUILT** and verified (`ts1`: `d488b1501`, `ts2`: `a2e119741`, `ts3`: `c000aff50`, `ts4`: combined targeted verification and doc graduation against `75e06b329f3b`). Prior items [`TS-D1`](test-suite-speed.md#TS-D1), [`OQ-TS1`](test-suite-speed.md#OQ-TS1)–[`OQ-TS3`](test-suite-speed.md#OQ-TS3), and [`TS-D2`](test-suite-speed.md#TS-D2) had already landed; see [test-suite-speed.md](test-suite-speed.md#decision-ledger). Idle-host whole-suite target retakes for recipes 1, 3, and 4 remain operator-run measurement checks per [`AS-D5`](../design/anti-slop-and-test-overhaul.md#AS-D5). **Plan:** [test-suite-speed.md](test-suite-speed.md).

**Precedence:** The plan ([test-suite-speed.md](test-suite-speed.md)) wins on behavior and rulings, the tree wins on cosmetic facts, and this companion plan is advice and first to be wrong. Do not reopen settled decisions [`TS-D1`](test-suite-speed.md#TS-D1) through [`TS-D3`](test-suite-speed.md#TS-D3), [`OQ-TS1`](test-suite-speed.md#OQ-TS1) through [`OQ-TS3`](test-suite-speed.md#OQ-TS3), or [`AS-D5`](../design/anti-slop-and-test-overhaul.md#AS-D5). Stop and report without committing if a named seam disappears, a proposed red test is not red for the stated reason, a sibling file is dirty, a fix crosses a task fence, or an out-of-scope gate fails.

## Existing foundations — reuse, do not rebuild

| Area | Verified tree paths | What it provides |
| :--- | :--- | :--- |
| Duration-balanced shard partitioner | `scripts/nightly-shard.py`, `scripts/test_nightly_shard.py` | Longest-processing-time-first `partition()` / `read_table()` / `select` CLI over `<TestName> <seconds>` tables; guarantees every listed test lands in exactly one shard regardless of table staleness |
| Committed duration tables | `.github/linux-integration-durations.txt`, `.github/nightly-macos-durations.txt` | Per-test duration tables already used by `.github/workflows/ci.yml` (Linux) and `.github/workflows/nightly-macos.yml` (macOS) |
| Cross-run integration lock | `integration/machinelock_test.go`, `integration/runstore_test.go` | Readers-writer lock (`requireJail` shared, `requireJailExclusive` exclusive) and per-process state dirs so separate `go test ./integration` processes overlap safely without `t.Parallel()` |
| Justfile test & lint-ci recipes | `Justfile` (`test`, `test-fast`, `lint`, `lint-ci`, `check-ci`), `scripts/go_packages.py`, `scripts/tmp-leak-gate.py` | Existing `just test` (serial integration with `YOLO_TEST_REAL_PACK_INSTALLS=1`), `just test-fast` (with `SHORT_TEST_TIMEOUT=3h` and TMPDIR leak gate), and `lint-ci` Python script self-test hookup |
| Remaining real-clock test waits | `internal/entrypoint/packbootchecks_test.go`, `internal/entrypoint/prelaunchrefresh_test.go`, `internal/packsrc/refresh_fix_test.go`, `internal/packsrc/store.go`, `internal/cli/run/*_test.go` | Verified remaining fixed `time.Sleep` calls, long `ServiceReadyTimeout` refusal waits, and `Store.Timeout` timer tests |

## Map and fences

| Task | Seat | Primary paths | Fence |
| :--- | :--- | :--- | :--- |
| `ts1` | `build` | `scripts/run-integration-shards.py`, `scripts/test_run_integration_shards.py`, `Justfile` | Opt-in local integration-sharding runner, offline regression tests, and `Justfile` (`test-integration-sharded` + `lint-ci` hookup) only; keep `just test` serial and never add `t.Parallel()` to `integration/` |
| `ts2` | `build` | `internal/entrypoint/packbootchecks_test.go`, `internal/entrypoint/prelaunchrefresh_test.go`, `internal/packsrc/refresh_fix_test.go`, `internal/packsrc/store.go` (minimal test seam only if needed) | Event-driven cuts to remaining real-clock waits in `internal/entrypoint` and `internal/packsrc` only; no production context-policy changes on cached-commit ref lookup and no edits to `internal/cli/run` |
| `ts3` | `build` | `internal/cli/run/*_test.go` (and minimal test-only seams in `internal/cli/run/` if needed) | Bounded audit and event-driven cuts to remaining fixed sleeps and long `ServiceReadyTimeout` refusal waits in `internal/cli/run` only; no edits outside `internal/cli/run/` |
| `ts4` | `verify` | `docs/plans/test-suite-speed.md`, `docs/plans/test-suite-speed-plan.md`, `docs/plans/README.md` | Targeted verification of `ts1`–`ts3` and doc graduation (`TS-D3` `Built: yes`, `stage: BUILT`) without running whole-suite `go test` on a loaded shared host (`AS-D5`) |

## Reuse and traps

- **Keep `integration/` strictly serial and `just test` unchanged.** [`TS-D3`](test-suite-speed.md#TS-D3) explicitly keeps `integration/` free of `t.Parallel()` and leaves `just test` as the conservative serial default. The new recipe (`just test-integration-sharded`) is opt-in and runs separate `go test` processes.
- **Reuse `scripts/nightly-shard.py`, never duplicate the partitioner.** Import or invoke `scripts/nightly-shard.py` so local sharding shares the exact longest-processing-time-first algorithm and table parser that CI uses. Default `--durations` to `.github/linux-integration-durations.txt` on Linux and `.github/nightly-macos-durations.txt` on darwin.
- **Never run a vacuous shard or lose a test.** Follow `.github/workflows/ci.yml`'s invariants: refuse `--shards < 1`, cap effective shard count to `len(tests)` when `--shards` exceeds the listed test count so no shard runs `0` tests, and verify that the union of tests executed across shards equals the `go test -list` listing with zero duplicates.
- **Event-driven tests, never elapsed-time pass budgets.** Per `AGENTS.md#testing`, wait on the event itself (atomic PID publication, channels, closed listeners, readiness lines, injected clocks). Never use a sleep or an elapsed-time ceiling as the pass condition; a timeout may only be a generous failure guard that turns a hang into a red test.
- **Preserve the `internal/packsrc` cached-commit lookup contract.** As recorded in [test-suite-speed.md](test-suite-speed.md#retaken-2026-10-01-and-which-targets-hold) (2026-10-08 slice), canceling `Store.Ctx` on the exact-ref-lookup timeout path would also cancel the subsequent cached ref resolution; do not change production context policy there.
- **No whole-suite `go test` on unattended shared lane hosts.** Under [`AS-D5`](../design/anti-slop-and-test-overhaul.md#AS-D5), idle-host whole-suite target retakes (recipes 1, 3, and 4) remain operator-run checks when host-wide idleness is verifiable. Tasks in this plan verify only their own targeted packages and scripts.
- **TMPDIR leak gate and darwin symlink safety.** Every test added or modified must leave nothing in `TMPDIR` (reusing `t.TempDir()` / `tempfile.TemporaryDirectory()`).

## Tasks

### Task ts1: Opt-in local integration-sharding runner and `Justfile` recipe (`TS-D3`)

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Creates:** `scripts/run-integration-shards.py`, `scripts/test_run_integration_shards.py`
- **Verify:** `python3 scripts/test_run_integration_shards.py && python3 scripts/test_nightly_shard.py`
- **Criteria:**
  - **c1:** `scripts/run-integration-shards.py` lists integration tests via `go test -list '.*' ./integration` (filtering `^Test`), partitions them by reusing `scripts/nightly-shard.py` against `.github/linux-integration-durations.txt` on Linux or `.github/nightly-macos-durations.txt` on darwin (overridable via `--durations`), refuses `--shards < 1`, caps effective shards to `len(tests)` so no shard runs vacuously, and launches separate `go test -count=1 -timeout 0 -run '^(...)$' ./integration` processes concurrently (defaulting `YOLO_TEST_REAL_PACK_INSTALLS=1` unless already set in the caller's environment) with each shard writing to its own log buffer/file rather than interleaving raw output.
  - **c2:** `scripts/run-integration-shards.py` verifies after all shards exit that every listed test was assigned to exactly one shard, prints a concise per-shard summary (exit status, duration, and failing test names on failure), and exits non-zero whenever any shard fails.
  - **c3:** `Justfile` adds an opt-in `test-integration-sharded shards="4" *args:` recipe calling `scripts/run-integration-shards.py` (keeping `just test` serial as the default and adding zero `t.Parallel()` calls to `integration/`, per [`TS-D3`](test-suite-speed.md#TS-D3)), and wires `python3 scripts/test_run_integration_shards.py` into `lint-ci`.
  - **c4:** `scripts/test_run_integration_shards.py` exercises the runner offline with a fake `go` binary (no containers) covering exhaustive disjoint sharding, OS default duration-table selection + `--durations` override, `--shards < 1` refusal, `--shards > len(tests)` capping, non-zero exit propagation when a shard fails, and a call-site pin verifying `Justfile` wires `test-integration-sharded` to `scripts/run-integration-shards.py` and `lint-ci` runs `scripts/test_run_integration_shards.py`.

### Task ts2: Event-driven cuts to remaining real-clock waits in `internal/entrypoint` and `internal/packsrc`

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Creates:** none
- **Verify:** `go test -short -count=1 -timeout 10m ./internal/entrypoint ./internal/packsrc`
- **Criteria:**
  - **c1:** `TestATimedOutBootCheckLeavesNoGrandchild` in `internal/entrypoint/packbootchecks_test.go` no longer sleeps 1.5 s (`time.Sleep(1500 * time.Millisecond)`); instead, the grandchild atomically publishes its PID before blocking and the test verifies post-timeout process-group termination directly via liveness check (`ESRCH`), keeping the grandchild-kill invariant at least as strong.
  - **c2:** `internal/entrypoint/prelaunchrefresh_test.go` (`TestADeadLaunchersLockStillAges` and its `probeBeat` sleeps) is audited and shortened where an injectable clock or smaller test `probeBeat` preserves the heartbeat-absence proof (or documents the minimum safe floor if a real-clock beat remains necessary).
  - **c3:** `internal/packsrc/refresh_fix_test.go` replaces the 2.5 s + 4.5 s real sleeps in `TestRefreshSharesOneBudgetAcrossCloneAndCheckout` with an event-driven or clock-controlled budget seam (immune to host load) and removes the elapsed-time pass ceiling (`took > store.Timeout+gitWaitDelay/2`) from `TestRefreshTimeoutEndsAStalledHTTPRemote` while preserving the real stalled-HTTP timeout assertion and leaving the exact-ref-lookup production context policy intact.
  - **c4:** `go test -short -count=1 -timeout 10m ./internal/entrypoint ./internal/packsrc` passes with zero assertions weakened and zero TMPDIR leaks.

### Task ts3: Bounded audit and event-driven cuts to remaining fixed sleeps and refusal timeouts in `internal/cli/run`

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Creates:** none
- **Verify:** `go test -short -count=1 -timeout 15m ./internal/cli/run`
- **Criteria:**
  - **c1:** Targeted profiling of `internal/cli/run` (`go test -short -count=1 -json ./internal/cli/run`) identifies the slowest remaining tests that spend wall time in fixed `time.Sleep` calls or multi-second `o.ServiceReadyTimeout` waits on refusal/timeout paths.
  - **c2:** The dominant sleep-bound and refusal-timeout-bound tests in `internal/cli/run/*_test.go` are converted to event-driven synchronization (channels, readiness signals, closed listeners, or injected clocks) or shorter test-only timeout bounds where safe, with zero assertions weakened and zero elapsed-time pass budgets introduced.
  - **c3:** `go test -short -count=1 -timeout 15m ./internal/cli/run` (and `-race` on every modified concurrent keeper/daemon test) passes cleanly with zero TMPDIR leaks.

### Task ts4: Verify combined suite-speed changes and graduate the plan

- **Seat:** verify
- **After:** ts1, ts2, ts3
- **Waits on questions:** none
- **Creates:** none
- **Verify:** `python3 scripts/test_run_integration_shards.py && python3 scripts/test_nightly_shard.py && scripts/vantage-check.sh docs/plans/test-suite-speed.md docs/plans/test-suite-speed-plan.md docs/plans/README.md`
- **Criteria:**
  - **c1:** Targeted unit and script regressions pass on the combined tree (`scripts/test_run_integration_shards.py`, `scripts/test_nightly_shard.py`, and targeted `go test -short` runs for `internal/entrypoint`, `internal/packsrc`, and `internal/cli/run`), without running whole-suite `go test` on a loaded shared lane host ([`AS-D5`](../design/anti-slop-and-test-overhaul.md#AS-D5)).
  - **c2:** `docs/plans/test-suite-speed.md` is updated with `TS-D3` `Built` set to `yes`, a dated summary of the landed `just test-integration-sharded` recipe and the targeted timer-wait cuts from `ts2` and `ts3` (noting that idle-host whole-suite target retakes for recipes 1, 3, and 4 remain operator-run measurement checks per [`AS-D5`](../design/anti-slop-and-test-overhaul.md#AS-D5)), and both `docs/plans/test-suite-speed.md` and `docs/plans/test-suite-speed-plan.md` are advanced to `stage: BUILT`.
  - **c3:** [`docs/plans/README.md`](README.md)'s row for [test-suite-speed.md](test-suite-speed.md) reflects the updated `BUILT` status, and `scripts/vantage-check.sh docs/plans/test-suite-speed.md docs/plans/test-suite-speed-plan.md docs/plans/README.md` exits 0 with no broken links or anchors.
