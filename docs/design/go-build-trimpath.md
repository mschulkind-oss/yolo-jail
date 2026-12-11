---
title: "Share Go build cache across worktrees in go-build with -trimpath"
date: 2026-12-11
status: accepted
stage: DECIDED
next: "Execute Task t1 in go-build-trimpath-plan.md to add -trimpath to tools/gate/checks/go-build.json, add scripts/test-go-build-check.py, and wire it into Justfile lint-ci"
tags: [gate, tillr, performance, go, caching]
summary: "Pass -trimpath in tools/gate/checks/go-build.json so isolated lane worktrees share Go build cache entries, matching test-fast and go-affected-test.py, and pin the check with a regression test in Justfile lint-ci."
vantage:
  status-chip: true
---

# Share Go build cache across worktrees in `go-build` with `-trimpath`

**Status:** 2026-12-11. Nothing built yet. Evidence verified at `23053df7c`.

> **In short.** Pass `-trimpath` in `tools/gate/checks/go-build.json` (`["go", "build", "-trimpath", "./cmd/..."]`) so parallel lane worktrees share compiled Go object entries in `GOCACHE` instead of missing the cache on checkout path differences, matching `just test-fast` and `scripts/go-affected-test.py`.

**Why it matters.** Without `-trimpath`, the Go compiler embeds the absolute checkout directory into build action IDs, so every **slot worktree** (a pooled `git worktree` checkout under a distinct directory path that executes one queued item) misses `GOCACHE` entries compiled in sibling worktrees. A Dec 11 `gate.timing.jsonl` audit (`n=27` code-touching runs) measured `go-build` at `p50=85.8s`, `p90=236.5s`, and `max=278.5s`, compared with `8.6s` warm — burning minutes per pre-merge **candidate** (a proposed branch commit submitted to the fast-tier gate before landing on trunk).

**The shape.** One flag addition in `tools/gate/checks/go-build.json`, one Python regression test (`scripts/test-go-build-check.py`) pinning both the declaration and cross-worktree cache reuse, and one `lint-ci` line in `Justfile`.

**Cost.** Zero impact on runtime binaries, shipped images, `flake.nix`'s `goSrc` fileset, or `just lint` analyzer diagnostics. One modified JSON gate declaration, one new test script under `scripts/`, and one line in `Justfile`.

**Start at [§2](#2-normative-contract)** — the exact `go-build.json` command and regression-test contract.

**Needs your ruling:** None. Decisions [`GBT-D1`](#GBT-D1) and [`GBT-D2`](#GBT-D2) are designer decisions from an operator request (reversible by the owner).

**Reads with:** [`go-build-trimpath-plan.md`](go-build-trimpath-plan.md) (the build hand-off), [`tools/gate/checks/go-build.json`](../../tools/gate/checks/go-build.json) (the gate check being updated), [`Justfile`](../../Justfile) (`test-fast` already passes `-trimpath`; `lint` deliberately omits it for analyzers), [`scripts/go-affected-test.py`](../../scripts/go-affected-test.py) (fast-tier Go test check already passing `-trimpath`), [`scripts/test-gofmt-check.py`](../../scripts/test-gofmt-check.py) (pattern for pinning gate check declarations).

---

## 1. Problem and context

`tools/gate/checks/go-build.json` registers the fast-tier tree-scoped gate check that compiles every binary under `./cmd/...` on each code-touching candidate:

```json
{
  "id": "go-build",
  "label": "Go binaries build cleanly",
  "command": ["go", "build", "./cmd/..."],
  "scope": "tree",
  "tier": "fast",
  "budget_ms": 80000,
  "reads": ["cmd/", "internal/", "packs/", "go.mod", "go.sum", "vendor/"]
}
```

Both Go test entrypoints in this repository already pass `-trimpath` so worktrees share `GOCACHE`:

- `Justfile` (`test-fast`) runs `go test -short -trimpath -timeout=3h`.
- `scripts/go-affected-test.py` runs `go test -short -trimpath -timeout=<SHORT_TEST_TIMEOUT>`.

`tools/gate/checks/go-build.json` omits `-trimpath`. Because `go build` without `-trimpath` includes the absolute working-tree path in compile action keys, each `slot-*` worktree recompiles unchanged packages from scratch, routinely exceeding `go-build`'s `80000` ms budget (`p50=85.8s`, `p90=236.5s`, `max=278.5s` across `n=27` code-touching runs in the Dec 11 `gate.timing.jsonl` sample, versus `8.6s` warm).

`Justfile`'s `lint` recipe intentionally omits `-trimpath` for `go vet` and `staticcheck` because cached analyzer diagnostics would otherwise replay file paths from whichever worktree populated the cache. That constraint does not apply to `go build`: `go build` produces compiled build objects and exits non-zero only on compile errors in the current checkout's source files, never replaying cached linter findings across worktrees.

## 2. Normative contract

### 2.1 Add `-trimpath` to `tools/gate/checks/go-build.json` ([`GBT-D1`](#GBT-D1))

Update `tools/gate/checks/go-build.json` so `command` is:

```json
{
  "id": "go-build",
  "label": "Go binaries build cleanly",
  "command": ["go", "build", "-trimpath", "./cmd/..."],
  "scope": "tree",
  "tier": "fast",
  "budget_ms": 80000,
  "reads": ["cmd/", "internal/", "packs/", "go.mod", "go.sum", "vendor/"]
}
```

- **Exact flag placement:** `-trimpath` sits between `"build"` and `"./cmd/..."` so `go build` applies it to every package in the build graph.
- **Unchanged metadata:** Keep `id`, `label`, `scope` (`"tree"`), `tier` (`"fast"`), `budget_ms` (`80000`), and `reads` unchanged.
- **Alternatives rejected:**
  - Leaving `go-build` without `-trimpath`: rejected because cross-worktree cache misses drive `go-build` past its 80s budget on routine code-touching candidates.
  - Wrapping `go-build` in a custom script or changing `scope` to `"change"`: rejected as unnecessary indirection; `go build -trimpath ./cmd/...` is already ~8.6s warm and tree scope guarantees every shipped binary under `./cmd/...` compiles.
  - Adding `-trimpath` to `just lint`: rejected because `Justfile` forbids `-trimpath` on `go vet` / `staticcheck` to prevent stale cross-worktree diagnostic paths.

### 2.2 Regression test and `lint-ci` wiring ([`GBT-D2`](#GBT-D2))

Add `scripts/test-go-build-check.py` (mirroring `scripts/test-gofmt-check.py` and `scripts/test-go-affected-test.py`) and register `python3 scripts/test-go-build-check.py` in `Justfile`'s `lint-ci` recipe:

1. **Declaration pin:** Parse `tools/gate/checks/go-build.json` and assert `id == "go-build"`, `scope == "tree"`, `tier == "fast"`, `budget_ms == 80000`, `reads` includes `cmd/`, `internal/`, `packs/`, `go.mod`, `go.sum`, and `vendor/`, and `command == ["go", "build", "-trimpath", "./cmd/..."]`.
2. **Cross-worktree cache-hit proof:** Inside an isolated `tempfile.TemporaryDirectory()` (leaving zero files in `TMPDIR` and never touching the real shared `GOCACHE`), create two distinct worktree directories (`slot-a` and `slot-b`) containing an identical minimal Go module (`go.mod` and `cmd/app/main.go`) plus one temporary `GOCACHE` directory shared between them.
   - Run the declared `command` in `slot-a` with `GOCACHE` set to the temp cache; assert exit code `0`.
   - Run `go build -x` with the declared flags and target (`["go", "build", "-x", *command[2:]]`) in `slot-b` with the same temp `GOCACHE`; assert exit code `0` and assert that the Go compiler is not re-invoked for `main.go` (proving the second worktree reused the cache entry populated by `slot-a`).
3. **CI and landing-gate wiring:** Run `python3 scripts/test-go-build-check.py` from `Justfile`'s `lint-ci` recipe right beside `scripts/test-gofmt-check.py` and `scripts/test-go-affected-test.py` so `just check-ci` and CI enforce the pin permanently.

### 2.3 Non-changes

- Do not modify `Justfile`'s `lint` recipe (keep `go vet` and `staticcheck` without `-trimpath`).
- Do not modify `Justfile`'s `test-fast` recipe, `scripts/go-affected-test.py`, `flake.nix`, `CHANGELOG.md`, or any runtime Go code.

## 3. What done looks like

1. `tools/gate/checks/go-build.json` passes `["go", "build", "-trimpath", "./cmd/..."]` with all other fields intact.
2. `scripts/test-go-build-check.py` fails before the JSON edit, passes after it, and verifies both the JSON declaration and cross-worktree `GOCACHE` reuse in an isolated temp directory with zero `TMPDIR` leaks.
3. `Justfile`'s `lint-ci` recipe runs `python3 scripts/test-go-build-check.py`.

## 4. Decision Ledger

| ID | Decision | Origin | Date |
| :--- | :--- | :--- | :--- |
| <a id="GBT-D1"></a>GBT-D1 | Update `tools/gate/checks/go-build.json` `command` from `["go", "build", "./cmd/..."]` to `["go", "build", "-trimpath", "./cmd/..."]` while keeping `id`, `label`, `scope`, `tier`, `budget_ms`, and `reads` unchanged, matching `Justfile` `test-fast` and `scripts/go-affected-test.py` and leaving `just lint` untouched; rejected keeping un-trimmed `go-build` (cross-worktree cache misses), adding a wrapper script or `"scope": "change"` (unnecessary indirection), and adding `-trimpath` to `just lint` (breaks analyzer diagnostic paths). | Designer decision from operator request (reversible by the owner). | 2026-12-11 |
| <a id="GBT-D2"></a>GBT-D2 | Pin `tools/gate/checks/go-build.json` with `scripts/test-go-build-check.py` (asserting the JSON schema/command and proving cross-worktree `GOCACHE` reuse across two isolated temp worktrees) and wire `python3 scripts/test-go-build-check.py` into `Justfile`'s `lint-ci` recipe beside `scripts/test-gofmt-check.py` and `scripts/test-go-affected-test.py`. | Designer decision enforcing repository test and call-site pinning invariants (reversible by the owner). | 2026-12-11 |
