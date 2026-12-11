---
title: "Share Go build cache across worktrees in go-build with -trimpath: build hand-off"
date: 2026-12-11
tags: [plan, gate, tillr, performance, go, caching]
summary: "Single-task implementation hand-off to add -trimpath to tools/gate/checks/go-build.json, add scripts/test-go-build-check.py, and wire it into Justfile lint-ci."
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Task t1 to add scripts/test-go-build-check.py (red first), update tools/gate/checks/go-build.json to pass -trimpath, and wire the test into Justfile lint-ci"
depends-on:
  - go-build-trimpath.md
vantage:
  status-chip: true
---

# Share Go build cache across worktrees in `go-build` with `-trimpath`: build hand-off

**Status:** 2026-12-11. Completed against the tree, written against `23053df7c9ab3e5e0d06da99fddbe4d3c0019b25`. Planning only; no runtime changed by this document. **Design:** [go-build-trimpath.md](go-build-trimpath.md) (`GBT-D1`–`GBT-D2` settled as designer decisions from an operator request, reversible by the owner). Precedence: the design wins on behavior; the tree wins on cosmetic facts; this plan is advice and is first to be wrong.

## Map

| Path | Change |
| :--- | :--- |
| `tools/gate/checks/go-build.json` | Update `command` from `["go", "build", "./cmd/..."]` to `["go", "build", "-trimpath", "./cmd/..."]` per [GBT-D1](go-build-trimpath.md#GBT-D1). |
| `scripts/test-go-build-check.py` | New executable Python unit test pinning `tools/gate/checks/go-build.json`'s schema/command and proving cross-worktree `GOCACHE` reuse across two isolated temporary worktrees per [GBT-D2](go-build-trimpath.md#GBT-D2). |
| `Justfile` | Register `python3 scripts/test-go-build-check.py` in `lint-ci` beside `python3 scripts/test-gofmt-check.py` and `python3 scripts/test-go-affected-test.py` (~`Justfile:417-418`) per [GBT-D2](go-build-trimpath.md#GBT-D2). |

## Reuse and traps

- **Mirror `scripts/test-gofmt-check.py`:** Load `tools/gate/checks/go-build.json` via `ROOT = Path(__file__).resolve().parent.parent` and execute its declared `command` directly so deleting or reverting `-trimpath` fails the test immediately.
- **Keep `GOCACHE` isolated inside the test's `TemporaryDirectory()`:** Pass a temp `GOCACHE` subdirectory only to the two synthetic `slot-a` / `slot-b` fixture builds so the test is deterministic and leaves the real shared `GOCACHE` untouched. Never run `go clean -cache` or `go env -w`.
- **Avoid `TMPDIR` leaks:** Use `tempfile.TemporaryDirectory()` for both the synthetic worktrees and the fixture `GOCACHE`, and avoid leaving compiled binaries outside the temp directory (`go build ./cmd/...` in a package directory writes nothing to disk when building multiple packages or writes to `-o` / temp cwd — pass `cwd=wt` inside `TemporaryDirectory()` so any artifact stays inside the cleaned-up temp dir).
- **Do not touch `just lint`:** `Justfile` (~`:338`) intentionally omits `-trimpath` on `go vet` and `staticcheck`.
- **No `CHANGELOG.md` edit:** [The changelog is written at release time](../../AGENTS.md#the-changelog-is-written-at-release-time).

## Tasks

### Task t1: Add `-trimpath` to `tools/gate/checks/go-build.json`, add `scripts/test-go-build-check.py`, and wire into `Justfile`

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `tools/gate/checks/go-build.json`, `scripts/test-go-build-check.py`, `Justfile`
- **Creates:** `scripts/test-go-build-check.py`
- **Verify:** `jq . tools/gate/checks/go-build.json && python3 scripts/test-go-build-check.py`
- **Criteria:**
  - **c1:** `tools/gate/checks/go-build.json` sets `"command": ["go", "build", "-trimpath", "./cmd/..."]` while keeping `"id": "go-build"`, `"label"`, `"scope": "tree"`, `"tier": "fast"`, `"budget_ms": 80000`, and `"reads": ["cmd/", "internal/", "packs/", "go.mod", "go.sum", "vendor/"]` unchanged.
  - **c2:** `scripts/test-go-build-check.py` pins `tools/gate/checks/go-build.json`'s fields (including `"-trimpath"` in `command`) and proves cross-worktree `GOCACHE` reuse across two distinct temporary worktrees (`slot-a`, `slot-b`) containing an identical minimal `go.mod` + `cmd/app/main.go` sharing one temporary `GOCACHE` (second worktree runs `go build -x` with the declared flags and does not re-invoke the Go compiler on `main.go`).
  - **c3:** `Justfile` runs `python3 scripts/test-go-build-check.py` inside `lint-ci` beside `python3 scripts/test-gofmt-check.py` and `python3 scripts/test-go-affected-test.py`.
  - **c4:** `python3 scripts/test-go-build-check.py` passes cleanly under `python3 scripts/tmp-leak-gate.py python3 scripts/test-go-build-check.py`, leaving zero `TMPDIR` leftovers, and `Justfile`'s `lint` recipe is unchanged.
- **Settled, do not re-open:** `GBT-D1`, `GBT-D2`.
- **Tests first:** Write `scripts/test-go-build-check.py` first and run `python3 scripts/test-go-build-check.py` to confirm it fails red against the unmodified `tools/gate/checks/go-build.json` (both on the `-trimpath` command pin and on the cross-worktree cache-hit assertion).
- **Change:** Update `tools/gate/checks/go-build.json` to `["go", "build", "-trimpath", "./cmd/..."]`, add `python3 scripts/test-go-build-check.py` to `Justfile`'s `lint-ci` recipe (~`Justfile:418`), and re-run `python3 scripts/tmp-leak-gate.py python3 scripts/test-go-build-check.py` to confirm green.
- **Fences:** Do not edit `Justfile`'s `lint` or `test-fast` recipes, `scripts/go-affected-test.py`, `flake.nix`, `CHANGELOG.md`, or any Go source files.
- **Commit:** `perf(gate): pass -trimpath in go-build check to share Go build cache`
