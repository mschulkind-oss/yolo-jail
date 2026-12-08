---
title: "Symlinked workspace bind sources: build hand-off"
date: 2026-12-08
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Task s2 (align keeperrescue planRescue with resolved bind sources), then Task s3 (verify symlinked-workspace-binds.md against HEAD and advance stage to BUILT)"
depends-on:
  - symlinked-workspace-binds.md
tags: [plan, podman, macos, symlinks, mounts, workspace]
summary: "Post-4c004d409 hand-off for OQ-SWB1 Option A: core bind-source resolution in assembleRunCmd is built; remaining work aligns keeperrescue planRescue with resolved argv sources and advances symlinked-workspace-binds.md to BUILT."
---

# Symlinked workspace bind sources: build hand-off

**Design stamped at:** `2194e0a312602e8f73fec3a55f34add983544b9c`

**Written against:** `a6c0ad3d7ac4d549d5ad592a71b278b8166fc81a`, 2026-12-08. Planning only; no runtime
changed by this document. **Design:** [`symlinked-workspace-binds.md`](symlinked-workspace-binds.md).
Precedence: the design wins on behavior; the tree wins on cosmetic facts; this plan is advice and
is first to be wrong. Never twist code to match an overtaken plan. Stop and report without
committing if a named seam disappears, a proposed red test is not red for the stated reason,
someone else's file is dirty, a fix crosses a task's fence, or an out-of-scope gate fails.

## Built foundations — reuse, do not schedule again

| Unit | Present in this tree (`4c004d409`) | Limit of the claim |
| :--- | :--- | :--- |
| s1 — container argv bind-source resolution | `resolveRunCmdBindSources` and `resolveBindSource` in `internal/cli/run/mounts.go`; call in `(*Options).assembleRunCmd` (`internal/cli/run/assemble.go`) immediately before `o.hostPathMapEnvArgs`; `mechanicsHostFileBackings` in `internal/cli/run/mechanicsfactbacking.go`; caller-driven tests in `internal/cli/run/bindresolve_test.go` covering both `podman` and Apple `container`. | `planRescue` (`internal/cli/run/keeperrescue.go`) still compares unresolved `home` against resolved `m.Source` in `p.RunCmd`; `docs/design/symlinked-workspace-binds.md` is still `stage: DECIDED` (`Built: Not built`); live macOS Podman VM launch remains a Mac-host-only check. |

## Map

| Path | Change |
| :--- | :--- |
| `internal/cli/run/keeperrescue.go` | Resolve `home` in `planRescue` via `resolveBindSource(filepath.Clean(home))` (or `runtime.ResolveThroughExisting`) before `filepath.Rel(home, src)` so keeper state-move rescue still matches home binds when `p.Home` is spelled through a symlink while `p.RunCmd` carries resolved sources. |
| `internal/cli/run/keeperrescue_test.go` | Add a caller-driven test driving `assembleRunCmd` + `planRescue` with a workspace and `home` reached through a symlink, asserting every writable non-internal home bind is retained in the rescue plan. |
| `docs/design/symlinked-workspace-binds.md` | Verify every claim and symbol against HEAD, advance frontmatter to `stage: BUILT`, and update `next`, `**Status:**`, and the `## Decision Ledger` `Built` column for `OQ-SWB1`. |

## Reuse and traps

- **Reuse `resolveBindSource`** (`internal/cli/run/mounts.go`, or `runtime.ResolveThroughExisting` in
  `internal/runtime/machineshares.go`) — do not invent a third symlink walker.
- **Do not mutate `o.Workspace` or `p.Home` in messages.** Per
  [`OQ-SWB1`](symlinked-workspace-binds.md#decision-ledger) Option A, user-facing warnings and
  messages keep the workspace spelling the user typed; only the path comparison in `planRescue`
  normalizes `home`.
- **Darwin path-resolution parity on Linux.** Reproduce macOS's `/tmp` → `/private/tmp` and
  `/var` → `/private/var` behavior on Linux by running targeted tests under a symlinked `TMPDIR`
  (`mkdir -p /tmp/swb-real && ln -sfn /tmp/swb-real /tmp/swb-link && TMPDIR=/tmp/swb-link go test -short -timeout 120s ./internal/cli/run`).
- **Mac podman verification limit.** A Linux host or nested jail cannot reproduce the macOS podman
  VM's `statfs` failure. When advancing [`symlinked-workspace-binds.md`](symlinked-workspace-binds.md)
  to `stage: BUILT`, record honestly that argv resolution is verified by Linux unit tests (including
  symlinked `TMPDIR`), while live macOS Podman VM binding remains unmeasured until run on a Mac.

## Tasks

### Task s2: Align `planRescue` with resolved bind sources in `p.RunCmd`

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 120s ./internal/cli/run -run 'TestPlanRescue|TestAssembleRunCmdResolvesSymlinkedBindSources|TestMechanicsHostFileBackingsRecognizesResolvedOriginalSource'`
- **Criteria:**
  - **c1:** `planRescue` (`internal/cli/run/keeperrescue.go`) resolves `home` with `resolveBindSource(filepath.Clean(home))` before `filepath.Rel(home, src)` so a symlinked `p.Home` still matches resolved bind sources in `p.RunCmd`.
  - **c2:** A caller-driven test in `internal/cli/run/keeperrescue_test.go` fails before the fix and passes after it: given a symlinked workspace and `home` paired with an `assembleRunCmd`-produced argv, `planRescue` returns the expected writable non-internal home binds.
  - **c3:** `go test -short -timeout 120s ./internal/cli/run` passes under both default `TMPDIR` and a symlinked `TMPDIR`.

### Task s3: Verify `docs/design/symlinked-workspace-binds.md` against HEAD and advance stage to `BUILT`

- **After:** s2
- **Seat:** docs
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 120s ./internal/cli/run -run 'TestAssembleRunCmdResolvesSymlinkedBindSources|TestMechanicsHostFileBackingsRecognizesResolvedOriginalSource|TestPlanRescue'`
- **Criteria:**
  - **c1:** Every claim, symbol (`resolveRunCmdBindSources`, `resolveBindSource`, `assembleRunCmd`, `mechanicsHostFileBackings`, `planRescue`, `preparePodmanBindSources`), and backend statement in `docs/design/symlinked-workspace-binds.md` is verified against HEAD.
  - **c2:** `docs/design/symlinked-workspace-binds.md` frontmatter is updated to `stage: BUILT`, with `next`, `**Status:**`, and the `## Decision Ledger` `Built` column for `OQ-SWB1` accurately reflecting the landed commits and noting honestly that Linux unit tests (including symlinked `TMPDIR`) verify argv resolution while a live macOS Podman VM launch remains a Mac-host check.
