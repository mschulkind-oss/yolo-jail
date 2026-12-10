---
title: "Isolating inactive mise shims from jail PATH"
date: 2026-12-10
status: draft
stage: DESIGN
next: "Owner ruling on OQ-MS1 and OQ-MS2 before revising OQ-DM3 / OQ-PD27 and implementing"
tags: [mise, path, shims, containers, macos-user]
summary: "Draft design for preventing inactive mise shims from sibling workspaces in the shared machine store from appearing on PATH, surfacing the collision with OQ-DM3 and OQ-PD27 for owner ruling."
design-audit:
  content-sha256: "58402df2106b245f0639cc2a7a5f989df49008258538d9177d7b99947fc7c6e3"
  open-oqs:
    - OQ-MS1
    - OQ-MS2
---

# Isolating inactive `mise` shims from jail `PATH`

**Status:** 2026-12-10. Draft for owner ruling; nothing built. Evidence verified at `02aa54e0c`.

> **In short.** The `mise` data store (`/mise` in containers, `~/.yolo/mise` on `macos-user`) is shared across workspaces on a host, and `entrypoint.HomePathDirs` puts `$MISE_DATA_DIR/shims` unconditionally on `PATH`. Because `mise` has no `MISE_SHIMS_DIR` override, any tool installed by workspace A leaves a shim in the shared directory that `command -v` / `which` resolves in workspace B — and fails on invocation when the tool is neither active in workspace B nor present in the base image. Ending this exposure requires choosing between dropping `$MISE_DATA_DIR/shims` from `HomePathDirs` in favor of `mise env` / `mise activate` or synthesizing a per-workspace shims directory, which collides with [`OQ-DM3`](../reference/macos-user-suite-on-a-developer-mac.md#OQ-DM3) and [`OQ-PD27`](../reference/program-delivery/rulings.md#OQ-PD27).

**Why it matters.** In a `podman-self` jail (`blender` workspace), `which ffmpeg` resolves to `/mise/shims/ffmpeg` (left by another workspace's `mise` install), and invoking it fails with `mise ERROR No version is set for shim: ffmpeg`. Scripts and agents that probe `command -v <tool>` treat the tool as installed and then fail at runtime; for tools that are also in the image (such as `rg` or `python3`), `command -v` reports the wrong path and every invocation pays a `mise` lookup before falling through ([stale mise shims](../plans/BACKLOG.md#stale-mise-shims)).

**The shape.** Either remove `$MISE_DATA_DIR/shims` from `HomePathDirs` and expose only active `mise` tool `bin/` directories via `mise env` / `mise activate`, or replace `$MISE_DATA_DIR/shims` in `HomePathDirs` with a yolo-maintained per-workspace shims directory.

**Cost.** Revises [`OQ-DM3`](../reference/macos-user-suite-on-a-developer-mac.md#OQ-DM3) (which pinned mise shims ahead of the floor on `SandboxPath` for parity with `BootPath`) and potentially changes `macos-user` launch activation (`LaunchArgvWithGuard`, `ProvisionArgv`) or adds per-workspace shim generation at boot.

**Start at [§2](#2-collision-with-standing-rulings)** — why this cannot be built without an owner ruling, followed by the open questions in [§5](#5-open-questions).

**Needs your ruling:** [OQ-MS1](#OQ-MS1), [OQ-MS2](#OQ-MS2).

**Reads with:** [`macos-user-suite-on-a-developer-mac.md`](../reference/macos-user-suite-on-a-developer-mac.md) (owns [`OQ-DM3`](../reference/macos-user-suite-on-a-developer-mac.md#OQ-DM3) and the floor-vs-shims precedence rule), [`program-delivery/rulings.md`](../reference/program-delivery/rulings.md) (owns [`OQ-PD1`](../reference/program-delivery/rulings.md#OQ-PD1), [`OQ-PD3`](../reference/program-delivery/rulings.md#OQ-PD3), [`OQ-PD12a`](../reference/program-delivery/rulings.md#OQ-PD12a), and [`OQ-PD27`](../reference/program-delivery/rulings.md#OQ-PD27)), [`BACKLOG.md`](../plans/BACKLOG.md#stale-mise-shims) (prior measurement of cross-workspace shim shadowing).

---

## 1. Problem

Every jail on a host shares one machine-tier `mise` data store so installed tool bytes are not duplicated per workspace: `/mise` in container jails and `macosuser.SandboxMiseData` (`<machine-home>/.yolo/mise`, `internal/macosuser/macosuser.go`) on `macos-user`. `mise` writes a shim for every installed binary into `$MISE_DATA_DIR/shims` (`(*Env).MiseShims`, `internal/entrypoint/env.go`), and `mise` exposes no `MISE_SHIMS_DIR` setting to relocate shims per workspace (`mise reshim --help`, `mise settings ls --all` on `mise 2026.10.17`).

Four sites place `e.MiseShims()` unconditionally on `PATH`:

1. `entrypoint.HomePathDirs` (`internal/entrypoint/boot.go`) — the shared head `[BlockDir, LaunchDir, NpmBin, MiseShims, GoBin, LocalBin]` used by both `entrypoint.BootPath` (`internal/entrypoint/boot.go`) and `macosuser.sandboxPathForHomes` / `SandboxPath` (`internal/macosuser/macosuser.go`).
2. `entrypoint.Bashrc` (`internal/entrypoint/shell.go`) — mirrors `BootPath` in its `export PATH=...` line before interactive `eval "$(mise activate bash)"`.
3. `entrypoint.BootstrapScript` (`internal/entrypoint/shell.go`) — interpolates `__YOLO_MISE_SHIMS__` onto its provisioning `PATH`.
4. `macosuser.sandboxEnvPairs` (`internal/macosuser/macosuser.go`) — passes `SandboxPath` (and `DarwinLoginPathEnv`) into `LaunchArgvWithGuard` and `ProvisionArgv` (`internal/macosuser/provision.go`), which do not run `mise env`.

When workspace A installs a tool via `mise` (for example `ffmpeg`), `/mise/shims/ffmpeg` exists for every workspace on the machine:

- **Tool absent from the base image (live failure):** In workspace B (which does not declare `ffmpeg` in its `mise.toml`), `command -v ffmpeg` and `which ffmpeg` return `/mise/shims/ffmpeg`, and executing it fails with `mise ERROR No version is set for shim: ffmpeg`.
- **Tool present in the base image (shadowing):** `mise`'s `not_found_system_fallback = true` falls through to `/bin/<tool>` on execution, but `command -v` reports `/mise/shims/<tool>` and every call pays a `mise` lookup ([stale mise shims](../plans/BACKLOG.md#stale-mise-shims)).

## 2. Collision with standing rulings

Resolving this collides with two settled decisions in the reference tree:

- **[`OQ-DM3`](../reference/macos-user-suite-on-a-developer-mac.md#OQ-DM3) (owner ruling, 2026-10-18):** *"Mise shims outrank the floor, for parity with the jail (option B). Preserves `SandboxPath`'s order; the floor test checks the floor's reach past `$HOME` and `$MISE_DATA_DIR`, and blames `path_helper` or Homebrew only when that second lookup loses."*
- **[`OQ-PD27`](../reference/program-delivery/rulings.md#OQ-PD27) (implementation decision, reversible, 2026-10-04):** *"`macos-user`'s `SandboxPath` derives its head from `entrypoint.HomePathDirs` (matching `BootPath`) and keeps macOS's own tail."*

Removing `e.MiseShims()` from `HomePathDirs` reverses [`OQ-DM3`](../reference/macos-user-suite-on-a-developer-mac.md#OQ-DM3) and leaves `macos-user` without `mise` activation unless `LaunchArgvWithGuard` and `ProvisionArgv` also activate `mise` (or `macos-user` diverges from `HomePathDirs`, reversing [`OQ-PD27`](../reference/program-delivery/rulings.md#OQ-PD27)). Conversely, replacing `$MISE_DATA_DIR/shims` with a yolo-generated per-workspace shims directory introduces a new boot-managed directory and synchronization contract not settled in any design doc.

## 3. Candidate approaches and trade-offs

| Approach | How active tools reach `PATH` | Inactive sibling shims | Cross-backend parity | Main cost / risk |
| :--- | :--- | :--- | :--- | :--- |
| **A. Drop `MiseShims()` and rely on `mise env` / `mise activate`** | Containers already run `eval "$(mise env -s bash)"` in `activationPrefix` (`internal/entrypoint/boot.go`) and `eval "$(mise activate bash)"` in interactive `Bashrc` (`internal/entrypoint/shell.go`); `macos-user` runs `eval "$(mise env -s zsh)"` in its session wrapper (or diverges under [OQ-MS2](#OQ-MS2)). | Eliminated — only active tool `bin/` dirs enter `PATH`. | Full if `macos-user` adopts `mise env`; split if deferred. | Supersedes [`OQ-DM3`](../reference/macos-user-suite-on-a-developer-mac.md#OQ-DM3); adds one `mise env` call on `macos-user` launch; `Bashrc` must preserve active mise `bin/` entries when resetting `PATH` for non-interactive shells; `env -i` subprocesses outside an activated shell do not see mise tools. |
| **B. Per-workspace filtered shims directory** | Boot/provisioning populates `~/.yolo/mise-shims/` with shims/symlinks only for tools active in this workspace's `mise` config; `HomePathDirs` names that directory instead of `$MISE_DATA_DIR/shims`. | Eliminated for declared tools at boot. | Full — `HomePathDirs` keeps its exact slot order on both backends. | New generated directory to build and prune; goes stale if the user runs `mise use` / `mise install` mid-session (unless refreshed or paired with `mise activate`); keeps per-invocation shim dispatch overhead. |
| **C. Keep status quo** | `$MISE_DATA_DIR/shims` stays on `HomePathDirs`. | Remain visible and broken for non-image tools. | Unchanged. | Declines the user report; `command -v` continues advertising broken shims. |

### Rejected alternative: globally activating a default version

The operator report suggested *"or activate a default version cleanly"* as a fallback. That alternative is **rejected** under [`OQ-PD1`](../reference/program-delivery/rulings.md#OQ-PD1) and [`OQ-PD3`](../reference/program-delivery/rulings.md#OQ-PD3): project toolchains follow repo-committed `mise.toml` / `mise.lock`. Auto-activating a tool installed by workspace A inside workspace B would leak undeclared dependencies across workspaces and break workspace hermeticity.

## 4. Invariants any chosen design must preserve

- **Blockers and launchers stay ahead of `mise`.** `BlockDir` (`~/.yolo/bin/block`) and `LaunchDir` (`~/.yolo/bin/launch`) must continue to outrank active `mise` tools ([`OQ-PD12a`](../reference/program-delivery/rulings.md#OQ-PD12a)), and `privateClientPathShell` (`internal/entrypoint/boot.go`, `internal/entrypoint/shell.go`) must stay ahead of `mise`-prepended entries.
- **Active `mise` tools still outrank the image and nix floor.** Any tool declared by the workspace's `mise.toml` (or user global `mise/config.toml`) must still win over `/bin` and the macOS nix floor.
- **No `mise` hook deadlock in non-interactive shells.** Interactive `Bashrc` keeps the `[[ $- == *i* ]]` guard around `mise activate bash` (`internal/entrypoint/shell.go`) so non-interactive `bash -lc` does not re-enter `mise` locking.
- **Machine-tier store stays shared.** Installed tool bytes remain in `/mise` (containers) and `SandboxMiseData` (`macos-user`); isolation applies to `PATH` exposure, not to duplicating tool installations per workspace.

## 5. Open Questions

1. 💬 **OQ-MS1: How should jails expose active `mise` tools without exposing inactive shims from other workspaces?**

   Because the `mise` store is shared across workspaces and `$MISE_DATA_DIR/shims` sits on `HomePathDirs` (per [`OQ-DM3`](../reference/macos-user-suite-on-a-developer-mac.md#OQ-DM3)), a tool installed in workspace A (such as `ffmpeg`) resolves via `which`/`command -v` in workspace B and fails with `mise ERROR No version is set for shim: ffmpeg`. `mise` has no `MISE_SHIMS_DIR` setting.

   - **A — Drop `$MISE_DATA_DIR/shims` from `HomePathDirs` (`BootPath`, `Bashrc`, `BootstrapScript`, `SandboxPath`) and rely on `mise env` / `mise activate`.** Only active tool `bin/` directories appear on `PATH`, ending both broken shims and shim lookup overhead, and revising [`OQ-DM3`](../reference/macos-user-suite-on-a-developer-mac.md#OQ-DM3).
   - **B — Generate a per-workspace filtered shims directory (for example `~/.yolo/mise-shims`) in `HomePathDirs`.** Preserves shim-based lookup and [`OQ-DM3`](../reference/macos-user-suite-on-a-developer-mac.md#OQ-DM3)'s `PATH` shape, at the cost of a boot-maintained directory that can lag mid-session `mise use`.
   - **C — Keep `$MISE_DATA_DIR/shims` on `HomePathDirs` and decline the request.**

   <!-- vantage: question id=OQ-MS1 leaning="A (Drop $MISE_DATA_DIR/shims from HomePathDirs and rely on mise env / mise activate) — containers already activate mise this way, mise has no MISE_SHIMS_DIR override, and direct bin paths eliminate both broken inactive shims and per-invocation shim overhead." -->

   _Leaning:_ A (Drop `$MISE_DATA_DIR/shims` from `HomePathDirs` and rely on `mise env` / `mise activate`) — containers already activate `mise` this way, `mise` has no `MISE_SHIMS_DIR` override, and direct `bin/` paths eliminate both broken inactive shims and per-invocation shim overhead.

   **Answer:**
   > Option A — drop `$MISE_DATA_DIR/shims` from `HomePathDirs` (`BootPath`, `Bashrc`, `BootstrapScript`, `SandboxPath`) and rely on `mise env` / `mise activate` so only active tool `bin/` directories appear on `PATH` (revising [`OQ-DM3`](../reference/macos-user-suite-on-a-developer-mac.md#OQ-DM3)).

2. 💬 **OQ-MS2: If [OQ-MS1](#OQ-MS1) chooses Option A, should `macos-user` move to `mise env` in the same change or keep `$MISE_DATA_DIR/shims` until measured on Mac hardware?**

   Containers already run `eval "$(mise env -s bash)"` in `activationPrefix`, whereas `macos-user`'s `LaunchArgvWithGuard` and `ProvisionArgv` currently invoke `env -i` with `SandboxPath` and no `mise env` call. Moving both backends together preserves [`OQ-PD27`](../reference/program-delivery/rulings.md#OQ-PD27) parity and fixes inactive shims on `macos-user` too, but adds a `mise env` invocation to every `macos-user` launch.

   - **A — Move both containers and `macos-user` together (preserve [`OQ-PD27`](../reference/program-delivery/rulings.md#OQ-PD27) parity).** Add `mise env` activation to `macos-user`'s launch, provisioning, and login-rc paths alongside dropping `MiseShims()` from `HomePathDirs`.
   - **B — Drop `MiseShims()` on containers first; keep `$MISE_DATA_DIR/shims` on `macos-user` until measured on a Mac.** Fixes container jails immediately with zero macOS launch-latency risk, at the cost of temporarily diverging `SandboxPath` from `HomePathDirs` ([`OQ-PD27`](../reference/program-delivery/rulings.md#OQ-PD27)).

   <!-- vantage: question id=OQ-MS2 leaning="A (Move both containers and macos-user together) — keeps HomePathDirs as the single cross-backend PATH head (OQ-PD27) and fixes the identical inactive-shim exposure on macos-user in one pass." -->

   _Leaning:_ A (Move both containers and `macos-user` together) — keeps `HomePathDirs` as the single cross-backend `PATH` head ([`OQ-PD27`](../reference/program-delivery/rulings.md#OQ-PD27)) and fixes the identical inactive-shim exposure on `macos-user` in one pass.

   **Answer:**
   > Option A — move both containers and `macos-user` together (preserving [`OQ-PD27`](../reference/program-delivery/rulings.md#OQ-PD27) parity), adding `mise env` activation to `macos-user`'s launch, provisioning, and login-rc paths alongside dropping `MiseShims()` from `HomePathDirs`.
