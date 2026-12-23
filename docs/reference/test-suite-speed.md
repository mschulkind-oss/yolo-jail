---
title: "Test suite speed — budgets, sharding, measurement recipes, and settled rulings"
status: accepted
stage: CURRENT
verified: 2026-12-07
verified_commit: e846613a4
covers:
  - Justfile
  - .github/workflows/ci.yml
  - .github/workflows/nightly-macos.yml
  - .github/linux-integration-durations.txt
  - .github/nightly-macos-durations.txt
  - tools/devgate/packages.go
  - tools/devgate/shard.go
  - tools/devgate/leakgate.go
  - tools/devgate/done.go
  - tools/gate/checks/go-build.json
  - tools/gate/checks/go-affected.json
  - tools/devgate/affected.go
  - tools/devgate/devgate_test.go
  - integration/machinelock_test.go
  - internal/packsrc/gitbin.go
  - internal/packsrc/scratchread.go
tags: [testing, ci, performance, reference]
summary: "As-built reference for yolo-jail's test-suite speed architecture: landing-gate parallelism and GOOS=darwin lint retention (TS-D2), fast-tier go-build cross-worktree -trimpath caching (GBT-D1–GBT-D2), CI concurrency cancellation (OQ-TS2), cross-run integration locking (OQ-TS1), opt-in local integration sharding via scripts/run-integration-shards.py and scripts/nightly-shard.py (TS-D3), SHORT_TEST_TIMEOUT, darwin git-spawn reductions, measurement recipes, orchestration rules, recorded baselines/retakes, and the TS-D1–TS-D3 / GBT-D1–GBT-D2 decision ledger."
---

# Test suite speed — budgets, sharding, measurement recipes, and settled rulings

**Status:** Verified 2026-12-07 against `e846613a4`. Graduated from `docs/plans/test-suite-speed.md`
and `docs/plans/test-suite-speed-plan.md`.
BUILT: all settled code items and rulings ([TS-D1](#TS-D1)–[TS-D3](#TS-D3),
[OQ-TS1](#OQ-TS1)–[OQ-TS3](#OQ-TS3)), including `[parallel]` on `just check-ci`, `GOOS=darwin` lint
retention, `ci.yml` concurrency cancellation (`101f766b8`), `integration/machinelock_test.go`
(`bef9fc90`, `2a50babc`), `just test-integration-sharded` (`d488b1501`), `internal/packsrc`
git-spawn levers A and B, and event-driven wait cuts across `internal/cli/run`,
`internal/entrypoint`, `internal/packsrc`, `internal/svcendpoint`, and `internal/hostservice`
(`a2e119741`, `c000aff50`).
UNVERIFIED / DEFERRED: idle-host whole-suite target retakes for recipes 1 (unit wall time), 3
(three-run integration median), and 4 (post-push CI shard spread) remain operator-run measurement
checks per [`AS-D5`](../design/anti-slop-and-test-overhaul.md#AS-D5).
Decisions [TS-D2](#TS-D2) and [TS-D3](#TS-D3) are **designer decisions (2026-12-03, reversible by
the owner)**; [TS-D1](#TS-D1), [OQ-TS2](#OQ-TS2), and the 2026-11-03 `internal/cli` lever priority
are **owner/maintainer rulings**.
[Fast-tier `go-build` cross-worktree `-trimpath` caching](#fast-tier-go-build-gate-check--trimpath)
and decisions [`GBT-D1`](#GBT-D1)–[`GBT-D2`](#GBT-D2) (designer decisions from an operator request,
2026-12-11, reversible by the owner) were folded in on 2026-12-12 from the graduated
`go-build-trimpath` design (built in `796665556`, pinned by `scripts/test-go-build-check.py` in
`Justfile` `lint-ci`).

> [!NOTE]
> The Python gate tools this page once named were rewritten as the Go command `tools/devgate`
> (`f221c4213`, 2026-12-19). The `go-affected` section below was checked against that code on
> 2026-12-23; the rest of the page keeps its 2026-12-07 verification. A `scripts/*.py` name that is
> not a link, in the text or the ledger, is the retired tool as it was when that entry was written.

**Reads with:** [`change-aware-completion.md`](change-aware-completion.md) (change-aware `just done`
selection), [`macos-user-suite-on-a-developer-mac.md`](macos-user-suite-on-a-developer-mac.md)
(developer-Mac timings and witnesses), [`anti-slop-and-test-overhaul.md`](../design/anti-slop-and-test-overhaul.md#AS-D5)
(`AS-D5` idle-host measurement deferral), and [`AGENTS.md`](../../AGENTS.md#testing--workflow) (the
once-per-landing rule and event-driven test discipline).

---

## Architecture and gates

- **Landing gate (`just check-ci`).** `Justfile` marks `check-ci` with `[parallel]` over `lint-ci`
  and `test-fast`. `just lint` keeps all four passes (`GOOS=linux` and `GOOS=darwin`, each running
  `go vet` and `staticcheck`) so the local landing gate never misses darwin-only build-tag files
  ([TS-D2](#TS-D2)). `just test-fast` (`f5f0da1dd`), `scripts/go-affected-test.py`, and
  `tools/gate/checks/go-build.json` (`796665556`, [`GBT-D1`](#GBT-D1)) pass `-trimpath` so
  isolated lane worktrees share `GOCACHE`; `just lint` intentionally omits `-trimpath` on
  `go vet`/`staticcheck` (`21eb4dbba`) because a cached analyzer finding can otherwise replay a
  sibling worktree's file path.
- **Short-suite timeout (`shortTestTimeout`).** [`tools/devgate/packages.go`](../../tools/devgate/packages.go)
  defines `shortTestTimeout = "3h"` (raised from `45m` on 2026-11-24 after `internal/cli` reached
  15 min idle on Linux and >45 min under host load). Both `just test-fast` and `just done`'s
  changed-package `go test` inherit this bound as a hang guard, never a tight timing budget.
- **CI concurrency cancellation.** [`.github/workflows/ci.yml`](../../.github/workflows/ci.yml) sets
  `concurrency: cancel-in-progress: true` keyed on `${{ github.workflow }}-${{ github.ref }}` for
  every ref, `main` included (`101f766b8`, [OQ-TS2](#OQ-TS2)).
- **Cross-run integration isolation.** No machine-wide lock serializes full integration runs
  ([TS-D1](#TS-D1), [OQ-TS1](#OQ-TS1)). Instead:
  - `TestYoloCheckValidConfig` (`integration/cli_test.go`) ignores failure rows belonging to another
    run's jail (`bef9fc90`).
  - [`integration/machinelock_test.go`](../../integration/machinelock_test.go) (`2a50babc`) is a
    cross-run readers-writer lock: ordinary container tests (`requireJail`) hold it shared and
    interleave freely across concurrent processes, while machine-wide tests
    (`requireJailExclusive`, such as `TestImageCopyLockSerializesConcurrentLaunches` and the fixed-port
    `openai-auth`/`aws-auth` broker tests) hold it exclusively.
- **Event-driven test waits.** Tests wait on events (channels, named pipes, atomic PID publication,
  faked clocks, or injected readiness/retry variables) rather than real-clock sleeps or tight
  elapsed-time pass ceilings (`AGENTS.md` Testing).
- **Patched-fork git-spawn reductions (darwin-motivated, benefits all hosts).**
  - [`internal/packsrc/scratchread.go`](../../internal/packsrc/scratchread.go) reads `.git/HEAD` and
    loose commit objects directly after `git am`, uses `merge-tree` without intermediate
    `commit-tree` on git ≥ 2.45, and combines base + first-entry `rev-list` probing when complete
    (`probeComplete`), cutting a filled two-member series walk from 10 git spawns to 7
    (`TestAFilledWalkStartsSevenGits`).
  - [`internal/packsrc/gitbin.go`](../../internal/packsrc/gitbin.go) resolves Apple's `/usr/bin/git`
    xcrun shim to `xcrun --find git` once per process and developer directory, saving ~10 ms per
    start on macOS.

### Fast-tier `go-build` gate check (`-trimpath`)

Built in `796665556` ([`GBT-D1`](#GBT-D1)–[`GBT-D2`](#GBT-D2)).

- **Declaration (`tools/gate/checks/go-build.json`).** Runs
  `["go", "build", "-trimpath", "./cmd/..."]` (`id: "go-build"`, `scope: "tree"`, `tier: "fast"`,
  `budget_ms: 80000`, `reads: ["cmd/", "internal/", "packs/", "go.mod", "go.sum", "vendor/"]`).
  Without `-trimpath`, Go embeds the absolute checkout path in compile action keys, causing each
  pooled `slot-*` worktree to miss `GOCACHE` entries compiled in sibling worktrees (Dec 11
  `gate.timing.jsonl` sample, `n=27` code-touching runs: `p50=85.8s`, `p90=236.5s`, `max=278.5s`
  versus `8.6s` warm). Keeping `scope: "tree"` guarantees every binary under `./cmd/...` compiles
  without wrapper indirection; `just lint` (`go vet` / `staticcheck`) deliberately stays without
  `-trimpath` (`21eb4dbba`).
- **Regression pin (`scripts/test-go-build-check.py`).** Wired into `Justfile`'s `lint-ci` recipe
  beside `scripts/test-gofmt-check.py` and `scripts/test-go-affected-test.py`. It asserts the full
  `tools/gate/checks/go-build.json` schema and `command`, then builds an identical minimal module
  (`go.mod` + `cmd/app/main.go`) in two distinct temporary worktrees (`slot-a`, `slot-b`) sharing an
  isolated temporary `GOCACHE`, verifying via `go build -x` that `slot-b` does not re-invoke the Go
  compiler on `main.go` and leaves zero `TMPDIR` leftovers.

---

### Fast-tier `go-affected` gate check (change-scoped Go tests)

First built in `4690c505b` and `1655553dd` ([`GAT-D1`](#GAT-D1)–[`GAT-D4`](#GAT-D4)); rewritten in Go
in `f221c4213`; its present cost limits are [`GAT-D6`](#GAT-D6). GAT-D5 was the 2026-12-17 decision
to fold the retired `go-affected-test.md` design into this page.

- **Declaration ([`tools/gate/checks/go-affected.json`](../../tools/gate/checks/go-affected.json)).**
  Runs `go run -mod=vendor ./tools/devgate affected`, with `scope: "change"` (the gate appends `base`
  and `head`), `tier: "fast"` and `budget_ms: 600000`. The gate runner enforces the budget; the
  command does not.
- **Diff and non-Go fast path.** Changed paths come from `git diff --name-only --no-renames -z`, so
  deleted and moved `.go` files still count. Standalone, the base is the merge-base with
  `origin/main` or `main`, else `<head>~1`, and a failed `git diff` fails closed. When nothing
  relevant changed, it prints a `skipping` line and exits `0` without running a test. A Go file whose
  only change is in comments is not relevant, unless it holds a compiler directive.
- **Ordinary selection, capped.** A production change selects its package and every package that
  reaches it through `Deps`, `TestImports` or `XTestImports`. A `_test.go` change selects only its own
  package. If that comes to more than 25 packages (`affectedMaxPackages`), the selection becomes every
  directly changed package, then packages that import a changed production package directly, in name
  order, until there are 25. Directly changed packages are never dropped. The run prints
  `hub fanout capped`; the heavy-tier `test-fast` check covers the rest.
- **Whole-module selection, not capped.** A change to `go.mod`, `go.sum`, `vendor/` or
  `tools/devgate/`, or a module graph that cannot be built (`goGraph` returns `nil` on a Git
  enumeration or `go list` error), selects every package (and `runAffectedCmd` exits non-zero if
  `packagePatterns` errors). By contrast, a valid graph in which no active package owns the changed
  paths — for example, a `GOOS`-excluded package edited on another OS, or zero Git-visible Go files
  — returns `skip` rather than expanding to a full-module run ([`GAT-D7`](#GAT-D7)). A 230-package
  run took 785 s with the retired runner, so the whole-module path can exceed the budget. It is
  [a separate filed request](../plans/milestone-reset-audit-2026-12-19.md#item-request-28e3199e26).
- **Execution.** Packages run in batches of 40 (`affectedBatchSize`), one after another. Each batch is
  a `go test -mod=vendor -short -trimpath -timeout=20m` under the leak gate
  ([`tools/devgate/leakgate.go`](../../tools/devgate/leakgate.go)) with its own private `TMPDIR`,
  removed before the next batch starts. The timeout is a hang guard, not a budget.
- **Tests.** [`tools/devgate/devgate_test.go`](../../tools/devgate/devgate_test.go) covers selection,
  the cap and comment-only edits. Selection fixture tests must establish a fixture-local Git
  repository and unset ambient `GIT_DIR`, `GIT_WORK_TREE`, `GIT_COMMON_DIR`, and `GIT_INDEX_FILE`
  from the environment (via `os.Unsetenv` with `t.Cleanup` restoration — never `t.Setenv(k, "")`,
  which leaves an exported empty value and makes `git ls-files` fail with
  `fatal: not a git repository: ''`) so `hasGitMetadata` / `gitGoFiles` do not read an enclosing
  checkout when `TMPDIR` or `GOTMPDIR` lies under a Git-ignored directory ([`GAT-D7`](#GAT-D7); not
  yet applied to `TestSelectAffectedTestOnlyAndProduction` and
  `TestSelectAffectedHubFanoutFromGoGraph`). No test pins the JSON declaration since
  `scripts/test-go-affected-test.py` was retired.
- **UNMEASURED.** No timing of a capped selection under `tillr-gate` is recorded here. The recorded
  overruns of 861–951 s came from the retired runner, whose selection had no cap.

## Integration sharding: separate processes, not `t.Parallel`

`integration/` stays strictly serial inside each `go test` process (`no t.Parallel()`), and
`just test` stays serial as the conservative default. Parallelism is achieved by running separate
`go test` shard processes — both in CI and via the opt-in local recipe ([TS-D3](#TS-D3)).

### Why the suite is serial in-process

- **Shared image-load sentinel and build root.** Every `yolo run` enters `AutoLoadImage`
  (`internal/image/autoload.go`), writing the global `last-load-<runtime>` sentinel under
  `paths.BuildDir()`, and `packages:` tests trigger `--impure` rebuilds on the shared nix build
  root. `integration/runstore_test.go` gives each `go test` process its own state dir while linking
  `build` back to the machine's so the image reaper sees every jail's images; sentinel writes and
  image copies are locked (`internal/image/autoload.go`, `internal/image/copylock.go`).
- **Cross-run readers-writer lock.** Separate `go test` processes interleave safely via
  [`integration/machinelock_test.go`](../../integration/machinelock_test.go), whereas in-process
  `t.Parallel()` would collide on the package-level `heldMachineLock` variable and on
  `isolateHome`'s `t.Setenv("HOME", ...)` (Go's `testing` package panics if `t.Setenv` is combined
  with `t.Parallel()`).

### Local and CI sharding mechanics

- **Partitioner (`devgate shard`).** [`tools/devgate/shard.go`](../../tools/devgate/shard.go)
  `select` partitions `go test -list '.*' ./integration` across `N` shards balanced by recorded
  per-test durations (assigning unlisted tests the table's mean duration). Every test runs in
  exactly one shard even when a duration table is stale: staleness affects balance, never coverage.
  - `.github/workflows/ci.yml` runs 2 Linux integration shards (`INTEGRATION_SHARDS: 2`) using
    [`.github/linux-integration-durations.txt`](../../.github/linux-integration-durations.txt)
    (seeded from macOS durations until regenerated from Linux shard logs via
    `python3 scripts/nightly-shard.py durations <logs>`).
  - [`.github/workflows/nightly-macos.yml`](../../.github/workflows/nightly-macos.yml) shards macOS
    integration across jobs using
    [`.github/nightly-macos-durations.txt`](../../.github/nightly-macos-durations.txt).
- **Opt-in local recipe (`just test-integration-sharded`).** Built in `d488b1501` ([TS-D3](#TS-D3)):
  `just test-integration-sharded shards="4" *args:` invokes `devgate integration-shards`
  ([`tools/devgate/shard.go`](../../tools/devgate/shard.go)). It lists tests via
  `go test -list '.*' ./integration`, partitions them with the same partitioner against
  `.github/linux-integration-durations.txt` on Linux or
  `.github/nightly-macos-durations.txt` on darwin (overridable via `--durations`), refuses
  `--shards < 1`, caps effective shards to `len(tests)`, runs separate `go test -count=1 -timeout 0`
  processes concurrently with per-shard logs and `YOLO_TEST_REAL_PACK_INSTALLS=1` by default, and
  asserts disjoint exhaustive coverage.

### Four shards against one serial run (2026-10-01)

**MEASURED** in a nested-podman jail at `d4e435a3` (busy machine, four in-jail variables and
`YOLO_TEST_REAL_PACK_INSTALLS` unset, 291 tests cut round-robin):

| Run | Wall | Per process | Outcome | Load average (1 min) |
| :--- | :--- | :--- | :--- | :--- |
| Serial, one process | **498.0 s** | — | 246 passed, 45 skipped | 9 at start, 26 at end |
| Four shards | **240.0 s** | 240.0, 140.9, 134.6 and 158.2 s | 245 passed, 45 skipped, 1 failed (unrelated uncommitted manifest edit) | 18 at start, 43 at end |

No test failed for sharing the machine. Round-robin imbalance left shard 0 taking 240 s while the
other three finished 82–105 s earlier, motivating duration-balanced partitioning via
`scripts/nightly-shard.py` ([TS-D3](#TS-D3)).

### The in-process alternative: bounded `t.Parallel`, parked

Rejected by [TS-D3](#TS-D3) in favor of separate shard processes. Running `t.Parallel()` inside
`integration/` would have required:

1. Passing a per-test `HOME` per command instead of `t.Setenv`, and surgically isolating sentinel
   and build-root writes without forcing per-test image reloads.
2. Refactoring `heldMachineLock` from a package global to per-test state and capping fan-out with
   `go test -p N` or a harness semaphore (**N is bound by memory, not cores**: each jail is a real
   container or VM).
3. Replacing `AGENTS.md`'s serial rule with a memory-bounded parallel rule and stress-verifying for
   probabilistic sentinel/build-root races.

### Its risks

- A naive per-test global storage could *increase* total work through repeated image loads.
- Apple Container's per-VM memory footprint is the real cap; an over-eager `N` runs the runner out
  of memory (the failure class CI's "Free disk space" purge guards against, `9cf52bc`).
- Separate shard processes achieve the same wall-time win with zero harness surgery and clear
  per-shard failure attribution.

---

## Targets and measurement recipes

### Standing targets

| Measure | Target | Notes |
| :--- | :--- | :--- |
| Unit `-short` wall time | ≤ 25 s | Recipe 1, second (warm) run on an idle host |
| `just check-ci`, warm | ≤ 30 s | Recipe 2, second of two runs on a warm cache |
| Integration suite, local | ≤ 450 s | Recipe 3, median of three serial runs on an idle host |
| Full integration runs | One per landing | Enforced by [`AGENTS.md`](../../AGENTS.md#testing--workflow) step 4 |

A target check is valid only when reproduced on a clean checkout with host-wide idleness verified.
Unattended lane workers on shared hosts must not run whole-suite `go test` retakes; recipes 1, 3,
and 4 are operator-run measurement checks per [`AS-D5`](../design/anti-slop-and-test-overhaul.md#AS-D5).

### Measurement recipe

Run from a clean checkout with `S=<scratch dir>` set. Unset the five in-jail environment variables
(`YOLO_VERSION`, `YOLO_HOST_LAYERS`, `YOLO_SERVICE_AWS_AUTH_ENDPOINT`,
`AWS_CONTAINER_AUTHORIZATION_TOKEN`, `AWS_CONTAINER_CREDENTIALS_FULL_URI`) before each `go test`
command:

```console
# 1. Unit wall time, per-package time, and slowest tests. Run twice; keep the second (warm) run.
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

# 3. The integration suite and its slowest tests (median of three runs, idle host).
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

---

## Orchestration rules

1. **Run the full integration suite once per landing**, on the combined tree — never once per
   builder or reviewer ([`AGENTS.md`](../../AGENTS.md#testing--workflow) step 4).
2. **Land from one long-lived landing worktree that stays warm** (~10 s warm gate vs. ~65 s cold).
3. **Do not poll.** Wait on the process or use a completion-waking background task.
4. **Give each agent its own scratch log.** Concurrent agents never tee into the same file.
5. **Run review agents at high effort, not xhigh**, to reduce quota-limit stalls without increasing
   turn latency.
6. **Run mutation testing only on the packages the diff touches**, not the whole tree.

---

## Recorded baselines, cuts, and retakes

### 2026-09-27 baseline and initial five cuts (`71114ecc` → `d4e435a3`)

On 2026-09-27, warm `go test -short ./...` took 41.2 s (up from 19.0 s on 09-03), local
`just check-ci` median was 54 s, local integration took 518–553 s (CI x64: 1085 s), and full
integration runs had spiked to 28–34/day (with 6 of 16 overlapping runs failing). By 2026-09-30:

- The pre-commit hook was retired (`eb0af5ee`) and `internal/cli/run/.yolo/housekeeping.log`
  in-tree cache invalidation was removed, dropping warm cached `just check-ci` to 6.4 s on 10-01.
- `check-ci` gained `[parallel]` over `lint-ci` and `test-fast`.
- `startExternalServiceHarness` took a short `ServiceReadyTimeout`, `waitForRunningContainer`
  used a faked clock, bootstrap tests gained a fake `fc-cache`, `perf.SlowSpanThreshold` became a
  `var`, and `TestASocketPathThatExistsAccepts` dropped from 2000 to 500 rounds.
- `TestYoloCheckValidConfig` (`bef9fc90`) and `integration/machinelock_test.go` (`2a50babc`)
  isolated concurrent integration runs.
- A port-0 bind race seen once in four unit runs (`TestEnvOverrideRefusesTheMacosUserLaunch`,
  where the claude broker's front claimed the Codex doorway's port before bind) was fixed via
  reserved bound sockets (`internal/launchservice/reserve.go`, [`NC-D69`](../plans/notch-convergence.md#NC-D69),
  [`HS-D26`](host-notch-services.md#HS-D26)).

### 2026-10-08 clean-tree retake (`b2eeffc12b63`)

Measured in a 32-CPU Linux rootful jail (umask `022`; load averages 4.52–14.17; host-wide idleness
not verifiable, so not a valid target-acceptance check). All commands exited 0; 0 `macos-user`
integration tests ran (91 skipped):

| Measurement | Run 1 | Warm / Runs 2–3 | Result | Target |
| :--- | ---: | ---: | ---: | ---: |
| Unit `go test -count=1 -json -short ./...` wall time | 124.156 s | 123.287 s | 123.287 s (warm) | ≤ 25 s |
| Full integration `go test -count=1 -json -timeout 0 ./integration` wall time | 676.432 s | 631.301 s; 606.978 s | 631.301 s (median) | ≤ 450 s |

Top package `Elapsed` values in the warm unit run: `internal/cli/run` (121.2 s), `internal/cli`
(96.1 s), `internal/entrypoint` (72.1 s), `internal/packsrc` (31.1 s), `integration -short`
(31.0 s). These remain the latest whole-suite wall times until an idle-host retake runs.

### 2026-10-16 to 2026-11-03: `internal/cli` macOS git-spawn analysis and darwin witness

- **Diagnosis:** On the maintainer's Mac (Apple Git 2.50.1), `internal/cli` took 1,241 s at
  `8d8e73653` (41 s past the old 20 m timeout) because it spawned 48,536 `git` processes across
  572 tests (mostly patched-fork replays). Apple's `/usr/bin/git` xcrun shim took 20.0–21.1 ms per
  `--version` vs. 10.1–11.2 ms for `xcrun --find git` (cutting `internal/cli` from 1,127 s to
  872 s on 2026-10-23).
- **Owner ruling (2026-11-03):** Prioritize the three levers as *"A, and C if possible. B if it's
  easy."* — (A) fewer `git` starts per replay, (C) parallel `internal/cli` tests, (B) direct CLT
  `git` on darwin.
- **Built:** Levers A (`scratchread.go`, `merge-tree`, `probeComplete`) and B (`gitbin.go`) landed
  2026-11-03, cutting Linux `internal/cli` git spawns from 23,852 to 20,017 (−16%; `rev-list`
  4,892 → 2,375, `commit-tree` 1,347 → 36). Reusing the walk's replay tree inside the build was
  rejected because it skips staleness, refetch, and lock checks. `SHORT_TEST_TIMEOUT` was unified
  in `scripts/go_packages.py` (45 m on 2026-11-03, raised to `3h` on 2026-11-24).
- **Darwin `just done` witness (2026-11-03 at `fd702e9fb`):** After `b208e4f51` and `f25911eb3`
  fixed darwin `go_graph` symlink paths, `/dev/fd` close-on-exec, bounded-command leaf cleanup,
  brokerhook startup, and `kern.procargs2`, all five targeted checks passed; `internal/cli` took
  1,574 s under load.

### 2026-11-25: Mac `internal/cli` / `internal/cli/run` timing breakdown (`033c405d1`)

Measured on the owner's Mac (macOS 26.5, darwin/arm64, Go 1.26.7, 10 cores) at `033c405d1`
(2026-11-25 Mac run, retired report in git history):

- **No single long pole:** `internal/cli` (3,249 top-level tests, 0 parallel, 1,574 s) and
  `internal/cli/run` (3,037 top-level tests, 0 parallel, 919 s) spent most of their time in
  hundreds of 1–5 s tests (`internal/cli`: 440 tests ≥ 1 s = 77%; 20 slowest = 15%).
- **Exec floor and `bin/block/` on `PATH`:** `/bin/echo`, `/usr/bin/true`, and `/bin/ls` cost
  8–10 ms each (CrowdStrike Falcon Sensor active) and `/usr/bin/git --version` cost 24 ms.
  Inheriting a `yolo host` session's `guardrails` `bin/block/` directory first on `PATH` raised
  `git --version` to 44 ms and slowed `internal/cli` from 956 s to 1,574 s (~1.65× upper bound
  across paired runs). Whether test suites should strip `bin/block/` from `PATH` remains open in
  [`#cli-short-suite-slowdown`](../plans/BACKLOG.md#cli-short-suite-slowdown).

### 2026-11-12 and 2026-12-07: event-driven wait cuts and local sharding

- **2026-11-12:** Shortened `gitWaitDelay` to 300 ms in `TestRefreshCancellationIsBoundedWithoutDetach`
  (dropping its elapsed-time pass ceiling) and replaced child `sleep` calls in
  `TestStartDetachedDoesNotWaitAndDetaches` and `TestWaitForScratchRemoversWaitsForTheSpawnedChild`
  with named-pipe synchronization.
- **2026-12-07 (`d488b1501`, `a2e119741`, `c000aff50`):**
  - Landed `just test-integration-sharded` ([TS-D3](#TS-D3)) via `scripts/run-integration-shards.py`
    and `scripts/test_run_integration_shards.py`.
  - Replaced real-clock sleeps in `internal/entrypoint` (`packbootchecks_test.go`,
    `prelaunchrefresh_test.go`), `internal/packsrc` (`refresh_fix_test.go` via `newBudgetHook` /
    `manualDeadlineCtx`, preserving exact-ref-lookup context policy), and `internal/cli/run`
    (`hostdaemonsupervise_test.go`, `hostservicelifecycle_test.go`, `keeper_test.go`,
    `keeperbounded_test.go`, `macosuserportrelay_test.go`).

### 2026-12-05: v0.25 test overhaul deltas (`9ca3b3d82`)

Recorded under [`AS-D5`](../design/anti-slop-and-test-overhaul.md#AS-D5) across commits
`b95317dba` (`internal/cli`), `a940d7a49` (`internal/cli/run`, `internal/entrypoint`), and
`fc1491bdc` (Linux integration shards):

| Directory | `bdf365a3c` (baseline) | `83a5a0eb9` (pre-overhaul) | `b95317dba` (post-`cli`) | `9ca3b3d82` (recorded) |
| :--- | ---: | ---: | ---: | ---: |
| `internal/cli` | 3,422 | 3,435 | 3,413 | 3,418 |
| `internal/cli/run` | 3,206 | 3,221 | 3,221 | 3,222 |
| `internal/entrypoint` | 2,018 | 2,016 | 2,016 | 2,016 |
| `integration` | 739 | 740 | 740 | 740 |

- **`internal/cli` (`b95317dba`, loaded shared host, load 100–300):** parallelizing the 570
  patched-fork fixture tests as child processes cut their wall time from 1,439 s to 332 s (−77%)
  and git starts from 11,152 to 10,564 (−5.3%); whole-package git starts dropped from 13,213 to
  12,565 (−4.9%) by writing loose tag refs and reusing `git version`.
- **Predicted 2-shard Linux integration balance (`fc1491bdc`, offline over 730 `Test*` names):**
  switching `ci.yml` from round-robin to `scripts/nightly-shard.py select` over
  `.github/linux-integration-durations.txt` cut predicted shard spread from 1,943 s (12%) to 0.1 s
  (weighted by the macOS-seeded table until Linux shard logs regenerate it).

---

## Decision Ledger

*Entries marked "Designer decision" below are reversible by the owner; entries marked "Owner
ruling" or "Maintainer ruling" record the owner's own calls.*

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="TS-D1"></a>**TS-D1** | **Maintainer ruling, a standing preference.** Slow agent work is answered by cutting duplicated work and slow tests, never by limiting how much runs at once. Given when a workflow that took hours drew the offer to run one workflow at a time: *"I don't want you to limit parallelism, I just want you to optimize things."* | 2026-09-27 | [Architecture and gates](#architecture-and-gates) | standing |
| <a id="OQ-TS1"></a>**[OQ-TS1](#OQ-TS1)** | **Answered by [TS-D1](#TS-D1), as leaned.** No machine-wide lock lets only one full integration suite run at a time: a lock that makes every other landing wait limits how much runs at once. Isolating the two tests that share state is the fix instead (`bef9fc90`, `2a50babc`). | 2026-09-29 | [Architecture and gates](#architecture-and-gates) | yes |
| <a id="OQ-TS3"></a>**[OQ-TS3](#OQ-TS3)** | **Answered by the once-per-landing rule ([`AGENTS.md` Testing](../../AGENTS.md#testing--workflow)), as leaned: moot.** No variable skips the store-changing integration tests. A run that is not a landing already runs only the tests its change reaches, so the switch's one new effect would be a way to land with those tests skipped. | 2026-09-29 | [Orchestration rules](#orchestration-rules) | n/a |
| <a id="OQ-TS2"></a>**[OQ-TS2](#OQ-TS2)** | **Owner ruling (2026-11-03), not as leaned.** `ci.yml` sets `concurrency: cancel-in-progress: true` keyed on `${{ github.workflow }}-${{ github.ref }}` for every ref, `main` included, so a newer push cancels an older queued or running workflow. Built in `101f766b8`; the comment above `ci.yml`'s `concurrency` block records the ruling. | 2026-11-03 | [`.github/workflows/ci.yml`](../../.github/workflows/ci.yml) | yes |
| <a id="TS-D2"></a><a id="OQ-TS4"></a>**TS-D2 ([OQ-TS4](#OQ-TS4))** | *Designer decision (2026-12-03, reversible by the owner).* **Keep the `GOOS=darwin` lint pass (`go vet` + `staticcheck`) in local `just lint` / `just check-ci`.** `just check-ci` is the single landing gate shared by local contributors and CI's `check-go` job; dropping darwin lint locally would reopen the CI-vs-local drift that caused issue #42 (darwin-only build-tag files going unchecked until push). On a warm cache the darwin pass is near-free, and `just check-ci` already runs `lint-ci` in parallel with `test-fast`; parallelizing the four `lint` passes themselves remains the clean optimization lever if cold lint ever becomes the long pole ([TS-D1](#TS-D1)). Rejected alternative: running darwin lint in CI only (saves cold local lint time only by blinding the local landing gate). | 2026-12-03 | [Architecture and gates](#architecture-and-gates), [`Justfile`](../../Justfile) | yes |
| <a id="TS-D3"></a><a id="OQ-TS5"></a>**TS-D3 ([OQ-TS5](#OQ-TS5))** | *Designer decision (2026-12-03, reversible by the owner).* **Add an opt-in local integration-sharding `Justfile` recipe** (`just test-integration-sharded shards="4" *args:`) that runs separate `go test` shard processes partitioned by `scripts/nightly-shard.py` `select` against [`.github/linux-integration-durations.txt`](../../.github/linux-integration-durations.txt) on Linux or [`.github/nightly-macos-durations.txt`](../../.github/nightly-macos-durations.txt) on darwin, keeping `integration/` strictly serial (`no t.Parallel()`) and keeping `just test` serial as the conservative default. Separate shard processes already overlap safely via [`integration/machinelock_test.go`](../../integration/machinelock_test.go) and halved Linux wall time (498.0 s → 240.0 s on 2026-10-01), aligning with [TS-D1](#TS-D1); reusing `nightly-shard.py` avoids round-robin imbalance without a second partitioner and still runs every test in `go test -list` regardless of table staleness. Built in `d488b1501`. Rejected alternatives: no local sharding recipe (leaves a proven 2× speedup ad-hoc), in-process bounded `t.Parallel()` (requires dismantling `t.Setenv` in `isolateHome`, surgical sentinel/build-root isolation, and rewriting `heldMachineLock` for no gain over separate processes), and sharding `just test` by default (risks memory pressure on macOS Apple Container VMs or shared hosts). | 2026-12-03 | [Integration sharding](#integration-sharding-separate-processes-not-tparallel) | yes |
| <a id="GBT-D1"></a>**GBT-D1** | *Designer decision from operator request (2026-12-11, reversible by the owner).* **Pass `-trimpath` in [`tools/gate/checks/go-build.json`](../../tools/gate/checks/go-build.json)** (`["go", "build", "-trimpath", "./cmd/..."]`), keeping `id`, `label`, `scope` (`"tree"`), `tier` (`"fast"`), `budget_ms` (`80000`), and `reads` unchanged so isolated lane worktrees share `GOCACHE` entries, matching `Justfile` `test-fast` and `scripts/go-affected-test.py` while leaving `just lint` untouched. Built in `796665556`. Rejected alternatives: keeping un-trimmed `go-build` (cross-worktree cache misses exceeded the 80 s budget), adding a wrapper script or `"scope": "change"` (unnecessary indirection), and adding `-trimpath` to `just lint` (cached analyzer diagnostics would replay sibling worktree paths). | 2026-12-11 | [Fast-tier `go-build` gate check (`-trimpath`)](#fast-tier-go-build-gate-check--trimpath) | yes (`796665556`) |
| <a id="GBT-D2"></a>**GBT-D2** | *Designer decision (2026-12-11, reversible by the owner).* **Pin [`tools/gate/checks/go-build.json`](../../tools/gate/checks/go-build.json) with `scripts/test-go-build-check.py` wired into `Justfile`'s `lint-ci` recipe** beside `scripts/test-gofmt-check.py` and `scripts/test-go-affected-test.py`, asserting both the JSON declaration and cross-worktree `GOCACHE` reuse across two isolated temporary worktrees (`slot-a`, `slot-b`) with zero `TMPDIR` leaks. Built in `796665556`. | 2026-12-11 | [Fast-tier `go-build` gate check (`-trimpath`)](#fast-tier-go-build-gate-check--trimpath) | yes (`796665556`) |
| <a id="GAT-D1"></a>GAT-D1 | Register [`tools/gate/checks/go-affected.json`](../../tools/gate/checks/go-affected.json) with `"scope": "change"`, `"tier": "fast"`, `"budget_ms": 120000`, `"command": ["python3", "scripts/go-affected-test.py"]`, and `reads` covering `cmd/`, `internal/`, `packs/`, [`go.mod`](../../go.mod), [`go.sum`](../../go.sum), `vendor/`, `scripts/go-affected-test.py`, `scripts/go_packages.py`, and `scripts/tmp-leak-gate.py`; rejected running full `test-fast` in `"fast"` (too slow per candidate), leaving all Go unit tests in `"heavy"` (regressions land before detection), `"scope": "tree"` (lacks diff bounds and re-runs on non-Go diffs), and tighter `2000`–`3000` ms or heavy `1800000` ms budgets. *Origin:* Designer decision from operator request (reversible by the owner). | 2026-12-11 | Graduated from `go-affected-test.md` (retired 2026-12-17) | Built `4690c505b`, `1655553dd` |
| <a id="GAT-D2"></a>GAT-D2 | Implement `scripts/go-affected-test.py` in Python accepting optional `[base] [head]` arguments from `tillr-gate` (using `--no-renames -z` so deletions and renames are preserved) with `merge-base` / `<head>~1` fallback (failing closed if `git diff` fails), and exit `0` immediately without invoking `go list` when no `.go` file, package-owned asset, or global Go build input changed; rejected a shell script (cannot directly reuse `scripts/go_packages.py`), `--diff-filter=ACMR` (drops deleted `.go` files), and unconditional `go list` on non-Go diffs. *Origin:* Designer decision from operator request (reversible by the owner); reconciled with shipped fail-closed `default_base` on 2026-12-16. | 2026-12-11 | Graduated from `go-affected-test.md` (retired 2026-12-17) | Built `4690c505b`, `1655553dd` |
| <a id="GAT-D3"></a>GAT-D3 | Compute affected packages as directly changed packages (including embedded assets and `testdata/` mapped via ancestor package-directory lookup) plus all in-module packages whose `Deps`, `TestImports`, or `XTestImports` reach a changed package via `go list -json` over `package_patterns` in `scripts/go_packages.py`, falling back to all local packages when global Go build inputs ([`go.mod`](../../go.mod), [`go.sum`](../../go.sum), `vendor/`, or the runner scripts) change; rejected direct-package-only testing (misses broken importers), `.go`-only path filtering (misses embedded/testdata edits), and raw `./...` (walks ignored files and nested modules). *Origin:* Designer decision aligning with `scripts/completion-check.py` and `scripts/go_packages.py` (reversible by the owner). | 2026-12-11 | Graduated from `go-affected-test.md` (retired 2026-12-17) | Built `4690c505b`, `1655553dd` |
| <a id="GAT-D4"></a>GAT-D4 | Execute affected package tests through `scripts/tmp-leak-gate.py` with `go test -short -trimpath -timeout=<go_packages.SHORT_TEST_TIMEOUT>`, pin both the helper and [`tools/gate/checks/go-affected.json`](../../tools/gate/checks/go-affected.json) in `scripts/test-go-affected-test.py`, and wire `scripts/test-go-affected-test.py` into [`Justfile`](../../Justfile)'s `lint-ci` recipe; rejected bare `go test` without `tmp-leak-gate.py` (violates `TMPDIR` hygiene), hardcoded `-timeout=10m` (breaks `internal/cli` on loaded hosts), and unpinned JSON check declarations. *Origin:* Designer decision enforcing repository TMPDIR hygiene, hang-guard timeout, and call-site testing invariants (reversible by the owner). | 2026-12-11 | Graduated from `go-affected-test.md` (retired 2026-12-17) | Built `4690c505b`, `1655553dd` |
| <a id="GAT-D6"></a>GAT-D6 | *Designer's record of choices already shipped (reversible by the owner; no owner ruling is recorded for them).* **Limit `go-affected` by what it selects and keep `budget_ms` at `600000`.** `3122bc10c` raised the budget from `120000`, replacing [GAT-D1](#GAT-D1)'s value. `4c08d8a68` capped an ordinary selection at 25 packages and scoped a `_test.go` change to its own package, narrowing [GAT-D3](#GAT-D3)'s full importer closure. `c6d48a0ea` skipped comment-only Go edits and set a 20-minute batch timeout, replacing [GAT-D4](#GAT-D4)'s `3h`. What the cap leaves out still runs in heavy `test-fast`. This follows [TS-D1](#TS-D1): cut the work, not the parallelism. Rejected: raising the budget again because of the 861–951 s runs (they measured the uncapped selection); lowering the cap further with no timing of a capped run; and lowering `affectedBatchSize` to save time (batches run one after another, and it changes how much each leaves in `TMPDIR`, not what is selected). Reopen it when a gate run that printed `testing <N> package(s) (some)` exceeds the budget with every test passing. | 2026-12-23 | [Fast-tier `go-affected`](#fast-tier-go-affected-gate-check-change-scoped-go-tests) | Built `3122bc10c`, `4c08d8a68`, `c6d48a0ea` |
| <a id="GAT-D7"></a>GAT-D7 | *Designer decision (2026-12-23, reversible by the owner; no owner ruling is recorded).* **Keep `tools/devgate` empty-owner `skip` semantics unchanged and isolate `devgate_test.go` selection fixtures hermetically against enclosing Git metadata.** In production, `hasGitMetadata` + `gitGoFiles` ([`tools/devgate/packages.go`](../../tools/devgate/packages.go)) enumerate only Git-visible directories in a checkout ([`change-aware-completion.md#the-reader-census`](change-aware-completion.md#the-reader-census), [GAT-D3](#GAT-D3)); Git enumeration and `go list` errors already fail closed (`goGraph` returns `nil` → `selectAffected` returns `"all"`, and `runAffectedCmd` exits non-zero on `packagePatterns` error), whereas zero matched owners in a valid graph (such as a `GOOS`-excluded package) intentionally returns `"skip"` instead of triggering a full-module run ([TS-D1](#TS-D1), [GAT-D6](#GAT-D6)). Because `TestSelectAffectedTestOnlyAndProduction` and `TestSelectAffectedHubFanoutFromGoGraph` call `writeDevgateFixture` without a fixture-local Git repo or unset `GIT_*` env vars, running under a Git-ignored `TMPDIR`/`GOTMPDIR` ancestor causes `gitGoFiles` to return zero files and `selectAffected` to return `"skip"`. Fix those fixtures in [`tools/devgate/devgate_test.go`](../../tools/devgate/devgate_test.go) (fixture-local `git init` + unsetting `GIT_DIR`, `GIT_WORK_TREE`, `GIT_COMMON_DIR`, `GIT_INDEX_FILE` from the environment via `os.Unsetenv` with `t.Cleanup` restoration — never `t.Setenv(k, "")`, which leaves an exported empty value and causes `git ls-files` to fail with `fatal: not a git repository: ''` — plus a regression test) with production code unchanged. Rejected: failing closed to `"all"` on an empty selection inside a Git checkout (still fails both tests, which assert `mode == "some"` and populated `goGraph` imports, and turns `GOOS`-excluded edits into full-module runs). | 2026-12-23 | [Fast-tier `go-affected`](#fast-tier-go-affected-gate-check-change-scoped-go-tests) | no (production unchanged; test-fixture isolation pending build) |
