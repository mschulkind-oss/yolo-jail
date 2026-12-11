---
title: "Cross-workspace fork-build deduplication, host CPU contention hints, and guardrails git fast path: build seed"
date: 2026-12-11
status: draft
stage: DESIGN
tags: [plan, startup-perf, fork-build, concurrency, progress, guardrails, git]
summary: "Implementation seed for FBD-D1–FBD-D5 parked during design; expand against the live tree before building."
next: "Expand this seed into a tree-grounded implementation plan or execute directly from the three hand-off items in fork-build-dedup-and-git-churn.md"
depends-on:
  - fork-build-dedup-and-git-churn.md
---

# Cross-workspace fork-build deduplication, host CPU contention hints, and guardrails git fast path: build seed

**Status:** 2026-12-11 — seeded during design; not a hand-off, and incomplete until expanded against the live tree. **Design:** [`fork-build-dedup-and-git-churn.md`](fork-build-dedup-and-git-churn.md) (`FBD-D1`–`FBD-D5` settled as designer decisions on 2026-12-11, reversible by the owner). Precedence: the design wins on behavior; the tree wins on cosmetic facts.

## Surfaces noticed during design

- **Content-addressed fork deduplication (`FBD-D1`):**
  - `internal/cli/forkbuild.go` (`forkBuild.id()`, `patchedBuildID`, `buildID`, `forkBuild.lockPath()`, `buildFork`, `buildForkUnderLock`).
  - `internal/cli/patchedadvance.go` (`resolvePatchedBuildGuarded`, `(*advance).onlyThisFork`, `(*advance).building`, `reapOthers`, `reapOne`). Check how `internal/capture` / `capturerecords` appends a new `capture.Record` onto an existing entry before implementing adoption.
  - `internal/cli/capturematerialize.go` (`resolveForkBuildGuarded`, `forkBuildMissError`).
- **Host-wide build-slot cap (`FBD-D2`):**
  - `internal/cli/run/buildslot.go` (`SlotBuildJails`, `SlotBuildJailsOn`).
  - `internal/cli/buildpool.go` (`buildPool`, `poolItem`, `builds *fifoSem`, `setNote`, `renderLocked`).
  - Lock files under `filepath.Join(paths.GlobalStorage(), "locks", "build-slot-<idx>.lock")`. Check `internal/pidlock` vs `syscall.Flock` reuse (`internal/image/copylock.go` uses `flock` with `LOCK_NB` probe).
- **Build phase and CPU PSI hints (`FBD-D3`):**
  - `internal/cli/buildreport.go` (`buildRun.phase`, `buildReport`).
  - `internal/progress/progress.go` (`DefaultGrace`, `DefaultHeartbeat`, `Line.Set`).
  - Linux `/proc/pressure/cpu` format: `some avg10=87.05 avg60=... avg300=... total=...`. Provide a reader seam (`readCPUPSI`) and clock seam (`now`) for event-driven tests.
- **Guardrails `git` zero-fork fast path (`FBD-D4`):**
  - `internal/entrypoint/guardshim.go` (`guardScript`, `guardBody`, line 112 `_yg_wsr=$(_yg_dir "$_yg_ws")`).
  - `internal/entrypoint/guardgit.go` (`_yg_git_find`, `_yg_git_query`, `_yg_git`, line 131 `(_yg_git "$@")`).
  - Check POSIX `sh` (`dash`/`ash`/`bash`) portability when parsing two lines from `git rev-parse --show-toplevel --show-prefix` (note that at the repository root `--show-prefix` prints an empty line, and command substitution `$(...)` strips trailing newlines — verify with a sentinel or `printf` trick in `guardgit_test.go`).

## Traps to verify before building

- **No sleep-based tests:** Every concurrency, lock-wait, and PSI-sampling test must use barriers/channels and injected clocks.
- **Temp-dir hygiene:** Every test runs under `scripts/tmp-leak-gate.py`; use `t.TempDir()` / `EvalSymlinks(t.TempDir())`.
- **Reap safety on shared entries:** Verify `reapOthers` and `reapOne` in `internal/cli/patchedadvance.go` never delete an entry that has `r.Fork` records for another fork, and verify `(*advance).building` recognizes an active content-keyed build lock.
