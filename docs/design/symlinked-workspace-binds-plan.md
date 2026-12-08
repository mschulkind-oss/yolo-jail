---
title: "Symlinked workspace bind sources: build hand-off"
date: 2026-12-07
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Task s1 (resolve host-path bind sources in assembleRunCmd across container backends)"
depends-on:
  - symlinked-workspace-binds.md
tags: [plan, podman, macos, symlinks, mounts, workspace]
summary: "Tree-grounded hand-off for OQ-SWB1 Option A: resolve host-path bind sources in container run argvs across podman and Apple Container while preserving the user's typed workspace spelling in messages."
---

# Symlinked workspace bind sources: build hand-off

**Design stamped at:** `2194e0a312602e8f73fec3a55f34add983544b9c`

**Written against:** `fd0c3604b355427abd438c71a653adf08e5889f1`, 2026-12-08. Planning only; no runtime
changed by this document. **Design:** [`symlinked-workspace-binds.md`](symlinked-workspace-binds.md).
Precedence: the design wins on behavior; the tree wins on cosmetic facts; this plan is advice and
is first to be wrong. Never twist code to match an overtaken plan. Stop and report without
committing if a named seam disappears, a proposed red test is not red for the stated reason,
someone else's file is dirty, a fix crosses a task's fence, or an out-of-scope gate fails.

## Map

| Path | Change |
| :--- | :--- |
| `internal/cli/run/assemble.go` | Run one bind-source resolution pass over the assembled container argv before `o.hostPathMapEnvArgs(rt, in.sealed, runCmd)` so every host-path `-v` (and `--mount type=bind,...`) source is resolved across both `podman` and Apple `container` without mutating `o.Workspace`. |
| `internal/cli/run/mounts.go` | Add the pure bind-source resolution helper (reusing `resolvePath` / longest-existing-ancestor resolution) and argv rewriter beside `resolvePath`. |
| `internal/cli/run/mechanicsfactbacking.go` | Compare `backing` against `resolvePath(entry.Source)` as well as `entry.Source` so resolving a symlinked host-file bind source does not misclassify an original host bind as a staged copy. |
| `internal/cli/run/bindresolve_test.go` (new) | Caller-driven unit tests exercising `assembleRunCmd` on both `podman` and `container` with a symlinked workspace, named volumes, missing leaf under a symlinked parent, preserved `o.Workspace`, and `mechanicsHostFileBackings`. |
| `internal/cli/run/*_test.go` (only if broken under symlinked `TMPDIR`) | Update any existing unit test that asserts an unresolved `t.TempDir()` path inside `-v` argv output to expect `resolvePath(...)`. |

## Reuse and engineering choices

- **Single argv chokepoint:** `(*Options).assembleRunCmd` (`internal/cli/run/assemble.go:281`) builds the complete container `run` argv for both `podman` (`podmanBaseMounts`, `assemble_parts.go:142`) and Apple `container` (`appleContainerBaseMounts`, `assemble_parts.go:55`), including workspace binds, `wsState` overlay binds, pack files, `venv-shadows`, `ROFileMountArg`, host CA trust, jail prefix, captures, and loophole runtime binds. Resolving host-path bind sources in one pass inside `assembleRunCmd` covers every emitter uniformly on both container backends (honoring [backend parity](../reference/backend-parity.md)) with no per-backend branch and no missed call site.
- **Reuse `resolvePath` (`internal/cli/run/mounts.go:242`) with longest-existing-ancestor fallback:** `resolvePath` already resolves existing paths via `filepath.Abs` + `filepath.EvalSymlinks` and falls back to the cleaned absolute path when `EvalSymlinks` fails. If a bind source's leaf does not yet exist under a symlinked ancestor (for example, in a dry run or unit test), walking up to the longest existing ancestor, resolving it with `filepath.EvalSymlinks`, and re-joining the remaining suffix resolves `/tmp/proj/.yolo/home/local` → `/private/tmp/proj/.yolo/home/local` while leaving completely synthetic non-existent test paths like `/ws/.yolo/home/local` unchanged.
- **Order relative to `hostPathMapEnvArgs`:** `o.hostPathMapEnvArgs(rt, in.sealed, runCmd)` (`assemble.go:1155`, `translatedroots.go`) parses `-v`/`--volume`/`--mount` entries off `runCmd`. Running bind-source resolution immediately *before* `hostPathMapEnvArgs` keeps `YOLO_HOST_PATH_MAP` aligned with the resolved host paths actually passed to the runtime.
- **No mutation of `o.Workspace` or user-facing messages:** `o.Workspace` and `o.homeDir()` keep the spelling the user invoked yolo with; only the container runtime's mount arguments are rewritten. `runtime.FromWorkspace` (`internal/runtime/naming.go:63`), `runtimeWriteTracking` (`internal/cli/run/run.go:4171`), and user `mounts` (`assemble.go:1566`) already resolve independently.
- **No weakening of `wsState` symlink guards:** `linkedWorkspaceState` (`wsstatebeneath.go:55`) refuses a launch if `.yolo` or `wsState` itself is a symlink, and `preparePodmanBindSources` (`prepare.go:850`) replaces any jail-planted symlink at or above a bind source beneath `wsState` before `assembleRunCmd` runs. Resolving bind sources in `assembleRunCmd` therefore resolves only ancestor symlinks above the workspace (such as `/tmp` → `/private/tmp`), never a jail-controlled symlink inside `wsState`.

## Traps and gates common to every implementation task

- **Named volumes are not host paths.** `-v yolo-mise-store:/mise`, `-v yolo-mise-<cname>:/mise`, and `-v yolo-scratch-...:/tmp` have bare volume names without a leading `/`. Passing a non-absolute source to `filepath.Abs` would corrupt it into `<cwd>/<volume>`. Only resolve sources where `filepath.IsAbs(src)` (or `strings.HasPrefix(src, "/")`); leave named volumes and anonymous `-v /dest` specs untouched.
- **Mount flag forms.** Handle `-v <spec>`, `--volume <spec>`, `--volume=<spec>`, and `--mount <kv,...>` (`type=bind` with `source=`/`src=`), preserving destination and mount options (`:ro`, `:rw`, `:ro,z`, etc.) verbatim. Stop scanning once the image/command boundary is reached (or run the pass before `in.jailImage()` is appended).
- **`mechanicsHostFileBackings` equality check.** `internal/cli/run/mechanicsfactbacking.go:39` checks `backing == entry.Source` to decide `"read-only bind from original host source"` vs `"read-only bind from staged host-source copy"`. When `backing` is resolved and `entry.Source` is under a symlinked parent, compare `backing == entry.Source || backing == resolvePath(entry.Source)`.
- **Darwin path-resolution parity on Linux.** Reproduce macOS's `/tmp` → `/private/tmp` and `/var` → `/private/var` behavior on Linux by running the test suite under a symlinked `TMPDIR` (`mkdir -p /tmp/real && ln -sfn /tmp/real /tmp/link && TMPDIR=/tmp/link go test -short ./internal/cli/run`).
- **Mac podman verification limit.** A Linux host or nested jail cannot reproduce the macOS podman VM's `statfs` failure. Report Linux unit tests (including symlinked `TMPDIR`) and nested smoke honestly without claiming native macOS podman runtime verification; do not mark [`symlinked-workspace-binds.md`](symlinked-workspace-binds.md) `BUILT` with `MEASURED` until a Mac podman launch has been observed.
- **Standard build gates:** caller-driven red test first; targeted `go test -short ./internal/cli/run` (both default and symlinked `TMPDIR`); `just format`; `just build-dev-bundle` + nested smoke from a throwaway workspace for `internal/cli/run` logic; leave full-repo `just check-ci` and integration suite to landing.

## Tasks

### Task s1: Resolve host-path bind sources in container run argvs

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Verify:** `go test -short ./internal/cli/run`
- **Criteria:**
  - **c1:** `assembleRunCmd` resolves every host-path bind source (`-v`, `--volume`, `--mount type=bind`) before passing the argv to `podman` or Apple `container`, across both container backends with no backend-specific branch.
  - **c2:** Named volumes (such as `yolo-mise-store`, `yolo-mise-<cname>`, and `yolo-scratch-*`), anonymous volumes, tmpfs mounts, and mount options (`:ro`, `:rw`, etc.) are preserved unchanged.
  - **c3:** `o.Workspace` and user-facing messages keep the workspace spelling the user typed; `o.hostPathMapEnvArgs` sees the resolved bind sources, and `mechanicsHostFileBackings` still classifies an original host-file bind under a symlinked ancestor as `"read-only bind from original host source"`.
  - **c4:** Caller-driven tests in `internal/cli/run/bindresolve_test.go` exercise `assembleRunCmd` on both `podman` and `container` with a workspace reached through a symlink (covering `/workspace`, `.yolo` bind sources, a missing leaf beneath a symlinked parent, named volumes, and `mechanicsHostFileBackings`), and `go test -short ./internal/cli/run` passes under both default `TMPDIR` and a symlinked `TMPDIR`.

- **Settled, do not re-open:** [`OQ-SWB1`](symlinked-workspace-binds.md#decision-ledger) Option A — resolve bind sources on every container backend while keeping the user's typed workspace path in messages. Do not refuse symlinked workspaces and do not rewrite `o.Workspace`.
- **Tests first:** Add `TestAssembleRunCmdResolvesSymlinkedBindSources` and `TestMechanicsHostFileBackingsRecognizesResolvedOriginalSource` in `internal/cli/run/bindresolve_test.go` using a real directory reached via a symlink (`<real>/proj` and `<link>/proj` with `wsState` beneath `<link>/proj/.yolo/home`) for both `podman` and `container` backends. Confirm red with `go test -short ./internal/cli/run -run 'TestAssembleRunCmdResolvesSymlinkedBindSources|TestMechanicsHostFileBackingsRecognizesResolvedOriginalSource' -count=1`.
- **Change:** Add a pure bind-source resolver (`resolveBindSource` with longest-existing-ancestor symlink resolution) and argv rewriter (`resolveBindSourcesInArgv`) in `internal/cli/run/mounts.go`, invoke it in `(*Options).assembleRunCmd` (`internal/cli/run/assemble.go`) right before `o.hostPathMapEnvArgs`, and update `mechanicsHostFileBackings` (`internal/cli/run/mechanicsfactbacking.go`) to match `resolvePath(entry.Source)`. Update any existing `internal/cli/run` unit test that breaks under a symlinked `TMPDIR` because it asserted an unresolved `t.TempDir()` inside `-v`.
- **Gates:** red above, then `go test -short ./internal/cli/run`, symlinked-`TMPDIR` run (`TMPDIR=<symlink> go test -short ./internal/cli/run`), `just format`, and nested dev-bundle smoke from a throwaway workspace.
- **Fence:** `internal/cli/run` only; do not change `macos-user` (which already resolves via `resolvePathAbs`), do not change `preparePodmanBindSources`'s `os.Root` symlink-replacement security checks, and do not mark [`symlinked-workspace-binds.md`](./symlinked-workspace-binds.md) `MEASURED` without a Mac podman run. **Commit:** `fix(run): resolve host-path bind sources for container launches`. **Report:** red/green, symlinked-`TMPDIR` test result, nested smoke result, and explicit note that native Mac podman verification remains pending.
