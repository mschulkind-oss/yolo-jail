---
title: "A workspace reached through a symlink cannot be bound by podman on a Mac"
date: 2026-11-06
status: accepted
stage: BUILT
next: "Verify a live podman launch from /tmp/<workspace> on a Mac host"
tags: [podman, macos, symlinks, mounts, workspace, happy-path]
summary: "On a Mac, podman runs in a VM that cannot follow the host's /tmp → /private/tmp link, so a launch from /tmp/project dies on a bare statfs naming a path that exists. Ruled (OQ-SWB1, Option A): resolve each bind source before passing it to the container runtime, across all container backends."
---

# A workspace reached through a symlink cannot be bound by podman on a Mac

**Status:** 2026-12-09 ([OQ-SWB1](#OQ-SWB1) ruled Option A; built in `4c004d409` and
`47252659d`): built. `resolveRunCmdBindSources` and `resolveBindSource` (`internal/cli/run/mounts.go`)
resolve all absolute host bind sources in `(*Options).assembleRunCmd` (`internal/cli/run/assemble.go`)
across container backends (`podman` and Apple `container`), with `mechanicsHostFileBackings`
(`internal/cli/run/mechanicsfactbacking.go`) and `planRescue` (`internal/cli/run/keeperrescue.go`)
aligned with resolved bind sources. Measured on a Mac on 2026-10-19: binding `/Users`,
`/private/tmp` and `/Users/Shared/yolo` worked, `/tmp/jail_test` failed, and
`/private/tmp/jail_test` bound; the error named whichever bind podman checked first
(`.yolo/home/local`, `.yolo/home/npm-global`, once `.yolo/home/yolo-gitconfig`), so one cause covers
them all.
Linux unit tests (`internal/cli/run/bindresolve_test.go` and `internal/cli/run/keeperrescue_test.go`,
including under symlinked `TMPDIR`) verify argv resolution; a live macOS Podman VM launch remains a
Mac-host check because a Linux run cannot reproduce the VM's view.

> **In short.** The paths yolo hands podman as bind sources are yolo's own arguments, not the user's
> files, so spelling them the way the VM can reach them is not a guess about a link.

**Why it matters.** The launch dies with `Error: statfs /tmp/jail_test/.yolo/home/local: no such
file or directory`, naming a directory yolo created a moment earlier. Nothing in the message points at
the link, so it reads as a yolo bug, which is the symptom `preparePodmanBindSources` (in
`internal/cli/run`) exists to prevent.

**Needs your ruling:** None.

**Reads with:** [`no-symlink-guessing-principle.md`](../reference/no-symlink-guessing-principle.md)
(the rule any answer must keep), [`jail-home.md`](../reference/jail-home.md) (the binds a launch
makes).

---

## 1. What resolves today, and what does not

A **bind source** is the host path on the left of a `-v <source>:<destination>` argument. A launch
makes several: the workspace itself at `/workspace`, and the overlay directories and files under
`<workspace>/.yolo/home` that `preparePodmanBindSources` creates.

- **Resolved before OQ-SWB1:** the jail's name (`runtime.FromWorkspace` resolves the workspace
  with `runtime.ResolveWorkspace`), the container tracking record (`runtimeWriteTracking`), and the
  sources of a user's own `mounts` entries (`resolvePath` in `internal/cli/run`).
- **Resolved by OQ-SWB1 (`4c004d409`, `47252659d`):** `(*Options).assembleRunCmd` calls
  `resolveRunCmdBindSources` (`resolveBindSource` in `internal/cli/run/mounts.go`) before
  `hostPathMapEnvArgs`, resolving every absolute `-v`/`--volume` and `--mount` (`type=bind`) host
  bind source — including the workspace bind and every bind source under `<workspace>/.yolo` — across
  all container backends (`podman` and Apple `container`). `mechanicsHostFileBackings`
  (`internal/cli/run/mechanicsfactbacking.go`) and `planRescue` (`internal/cli/run/keeperrescue.go`)
  resolve paths with `resolveBindSource` so host-file backing classification and keeper state-move
  rescue match the resolved argv sources. `preparePodmanBindSources` (`internal/cli/run/prepare.go`)
  continues to create Podman's overlay directories under `<workspace>/.yolo/home` without rewriting
  the workspace spelling.

On Linux the kernel follows the link, so both spellings bind. Podman on a Mac runs its containers in
a VM, and the VM cannot follow the host's `/tmp` link, so only the resolved spelling binds.

## 2. Resolution rule

Per [OQ-SWB1](#OQ-SWB1) (Option A), yolo resolves each bind source before passing
`-v <source>:<destination>` to the container runtime, across every container backend
([backend parity](../reference/backend-parity.md)): a resolved spelling binds on Linux too, so no
backend needs its own branch. A launch from `/tmp/jail_test` on a Mac succeeds; the jail still sees
`/workspace`, and user-facing messages keep the workspace path the user typed.

This keeps the [no-symlink-guessing principle](../reference/no-symlink-guessing-principle.md)
intact: the principle governs moving or writing a user's file, whereas resolving an argument yolo
builds for the container runtime reads through the link and writes nothing. The workspace path
itself is not rewritten in recorded or printed messages.

## Decision Ledger

| ID | Ruling | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| OQ-SWB1 | **Option A — resolve the bind sources.** Resolve each bind source before handing `-v` arguments to the container runtime, across every container backend, while keeping the user's typed workspace path in messages. The user never typed the internal bind sources, and resolving an argument reads through the link without writing anything. | 2026-12-07 | [§2 Resolution rule](#2-resolution-rule) | Built (`4c004d409`, `47252659d`); Linux unit tests (including symlinked `TMPDIR`) verify argv resolution, while a live macOS Podman VM launch remains a Mac-host check |
