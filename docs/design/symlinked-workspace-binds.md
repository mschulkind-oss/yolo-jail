---
title: "A workspace reached through a symlink cannot be bound by podman on a Mac"
date: 2026-11-06
status: accepted
stage: DECIDED
next: "Implement OQ-SWB1 Option A (resolve bind sources in internal/cli/run); verification needs podman on a Mac"
tags: [podman, macos, symlinks, mounts, workspace, happy-path]
summary: "On a Mac, podman runs in a VM that cannot follow the host's /tmp → /private/tmp link, so a launch from /tmp/project dies on a bare statfs naming a path that exists. Ruled (OQ-SWB1, Option A): resolve each bind source before passing it to the container runtime, across all container backends."
---

# A workspace reached through a symlink cannot be bound by podman on a Mac

**Status:** 2026-12-07 ([OQ-SWB1](#OQ-SWB1) ruled Option A; re-read against main 2026-11-23): accepted, nothing
built (`preparePodmanBindSources` still resolves nothing). Measured on a Mac on 2026-10-19: binding
`/Users`, `/private/tmp` and `/Users/Shared/yolo` worked, `/tmp/jail_test` failed, and
`/private/tmp/jail_test` bound; the error named whichever bind podman checked first
(`.yolo/home/local`, `.yolo/home/npm-global`, once `.yolo/home/yolo-gitconfig`), so one cause covers
them all.
Any fix needs a podman launch on a Mac to verify; a Linux run cannot reproduce the VM's view.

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

- **Already resolved:** the jail's name (`runtime.FromWorkspace` resolves the workspace with
  `runtime.ResolveWorkspace`), the container tracking record (`runtimeWriteTracking`), and the
  sources of a user's own `mounts` entries (`resolvePath` in `internal/cli/run`).
- **Not resolved:** the workspace bind and every bind source under its `.yolo`, which keep the
  spelling the launch was started with.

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
| OQ-SWB1 | **Option A — resolve the bind sources.** Resolve each bind source before handing `-v` arguments to the container runtime, across every container backend, while keeping the user's typed workspace path in messages. The user never typed the internal bind sources, and resolving an argument reads through the link without writing anything. | 2026-12-07 | [§2 Resolution rule](#2-resolution-rule) | Not built |
