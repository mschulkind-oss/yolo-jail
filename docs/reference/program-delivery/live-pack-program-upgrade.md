---
title: "Live in-jail pack program upgrades: why it is this way"
status: current
stage: CURRENT
verified: 2026-12-25
verified_commit: 55a1126bf
covers:
  - internal/cli/packupgrade.go
  - internal/cli/packupgradedaemon.go
  - internal/paths/packtree.go
  - internal/entrypoint/boot.go
  - internal/entrypoint/env.go
  - internal/cli/run/loopholesruntime.go
  - internal/cli/run/homeskeleton.go
  - internal/cli/run/assemble_parts.go
  - internal/macosuser/macosuser.go
  - integration/packupgrade_test.go
tags: [packs, live-apply, capture, programs, loopback-tls, reference]
summary: "How `yolo pack upgrade` installs or upgrades in-jail [[program]] binaries into a running jail: trust equivalence with an unprompted relaunch, the three host-side invariants, uniform pack-source resolution with capture-store cache hits, the atomic rename(2) swap into a read-only live-programs PATH anchor, the loopback-TLS doorway, and per-setup parity (LPU-D1–LPU-D6)."
---

# Live in-jail pack program upgrades: why it is this way

**Status:** Verified 2026-12-25 against `55a1126bf`. Graduated from `docs/design/live-pack-program-upgrade.md`
and its completed build plan, which git history keeps. **MEASURED:** unit tests in
`internal/cli/packupgrade_test.go`, `internal/entrypoint/launcherdir_test.go`, and
`internal/macosuser/sandboxpathorder_test.go`, plus the end-to-end `TestPackUpgradeLiveInRunningJail`
(`integration/packupgrade_test.go`), cover the `:ro` live-programs `PATH` anchor, the host-path fence,
capture cache hits, the atomic swap, the doorway round trip, and setup refusals. **UNMEASURED:** native
`macos-user` live delivery. The host-side link from the staged live-programs directory into the sandboxed
account's `$HOME/.yolo/bin/live` is not yet verified on a Mac; it is tracked in
[`live-pack-upgrade-coherence-plan.md`](../../design/live-pack-upgrade-coherence-plan.md#task-lpu3-macos-user-live-programs-and-live-files-anchor-parity).
Follow-on gaps (companion read-only `files` surfaces, host `--all` fan-out) are not in this page; they
live in [`live-pack-upgrade-coherence.md`](../../design/live-pack-upgrade-coherence.md)
([`OQ-LPU1`](../../design/live-pack-upgrade-coherence.md#OQ-LPU1), [`OQ-LPU2`](../../design/live-pack-upgrade-coherence.md#OQ-LPU2)).

> **In short.** `yolo pack upgrade <pack>...` installs or upgrades in-jail `[[program]]` binaries in a
> running jail without restarting the container or sandbox. The host resolves the pack, builds it sealed
> when there is no cached capture, reuses `internal/capture.Store` hits across jails, and swaps binaries
> with `rename(2)` into a read-only live-programs directory that sits behind `~/.yolo/bin/block` and ahead
> of the startup launchers on `PATH`.

**Why it matters.** Upgrading a pack's `[[program]]` binary, or pulling in a newly updated remote or local
tool, used to force a full jail restart. That tears down agent sessions and background processes even when
an unprompted relaunch would have pulled in the new binary on its own.

**The governing principle.** *"If a relaunch without any approval prompt would have pulled in this new
thing, the jail should be able to do that on its own."*

**Cost.** One per-launch loopback-TLS host doorway (`yolo internal daemon pack-upgrade`), one per-jail
`:ro` live-programs directory on `BootPath` / `SandboxPath`, and the `yolo pack upgrade` verb.

**Reads with:** [`program-delivery/README.md`](README.md) (`BootPath` and capture materialization),
[`zero-restart-live-operation.md`](../../design/zero-restart-live-operation.md) (the broader live-operation
audit and the loopback-TLS doorway pattern), and [`pack-buildable-programs.md`](../../design/pack-buildable-programs.md)
(`yolo pack build` and `buildFork`).

---

## 1. Problem and current state

Inside a running jail, `yolo-jail` exposes a pack's startup binaries through `/home/agent/.yolo/bin/launch`
and the startup install prefixes (`NpmBin`, `GoBin`, `LocalBin` in `internal/entrypoint/boot.go`). However:

- `yolo pack update` (`internal/cli/packupdate.go`) refreshes startup launchers inside the jail only. It
  cannot rebuild `via: "pack"` or forked programs, pull newly committed local-pack binaries across jails, or
  introduce a `[[program]]` binary from a pack that was not staged at boot.
- `yolo pack build` runs on the host and fills `internal/capture.Store`, but a running jail sees those
  entries only after a full relaunch. The jail's pack tree and home skeleton are immutable for the
  container's lifetime.
- An agent inside the jail can already download or compile binaries into its writable workspace or
  `~/.local/bin`. Blocking live upgrades of public, shipped, remote, or host-configured local pack binaries
  adds friction without improving confinement.

## 2. Architecture and invariants

### 2.1 Unprompted-relaunch trust equivalence (`LPU-D1`)

`yolo pack upgrade` matches what an unprompted relaunch would do:

- **No opt-in flag.** Live program upgrades are on by default, with no configuration dial.
- **No "already selected" restriction for public, shipped, or remote packs.** A shipped pack, a fetched remote
  pack reference, or a host-configured local pack (by configured name) can have its in-jail `[[program]]`
  binaries installed or upgraded live without an approval prompt.
- **Host-trust expansion stays refused or relaunch-only.** New loopholes, host mounts, `reads-host`,
  host-shared binaries, and unconfigured host paths keep the approval or relaunch path they had before.

### 2.2 Three host-side invariants (`LPU-D2`)

1. **Sealed build.** Every build or installer capture runs sealed on the host through the existing capture
   machinery (`runCaptureJail`, `buildFork`, `prepareProgramCapture`, and the Seatbelt capture on macOS).
   Builds never run unsandboxed on the host.
2. **Host-filesystem read fence.** A jail names a pack by shipped name, public or remote reference, or
   host-configured local name. It never supplies a raw host path. `validatePackUpgradeRef` refuses any raw
   host path or traversal reference before resolution.
3. **Binary-only live surface.** Live staging delivers only in-jail `[[program]]` binaries. Non-binary
   surfaces (`loophole`, `mount`, `reads-host`, `config`, `hook`, `env`, `skills`, `briefing`, and host-shared
   binaries) are not activated live. `nonBinaryPackSurfaces` finds them, and the command reports that a
   relaunch is required.

### 2.3 Uniform source resolution and capture-store cache hits (`LPU-D3`)

All three pack sources use one host resolution and capture path:

- **Shipped packs:** the embedded pack registry (`packload.Embedded`).
- **Fetched remote packs:** `packsrc.Store`, with the same branch, tag, and commit rules as a launch.
- **Host-configured local packs:** `config.LoadPacks`, which picks up the current working-tree or commit digest.

`capture.Store` keys each program by pack, commit or tree digest, runtime, and architecture, plus
`ProgramInputs.Identity()`. When another jail or `yolo pack build` has already built the same revision,
`capture.Select` and `Store.Resolve` return a hit with no rebuild (`lookupCaptureHit`).

### 2.4 Atomic swap into a `:ro` live-programs `PATH` anchor (`LPU-D4`)

```text
BootPath / SandboxPath head:
  1. ~/.yolo/bin/block    (BlockDir: blockers always win)
  2. ~/.yolo/bin/live     (LiveDir: :ro live-programs anchor, rename(2) target)
  3. ~/.yolo/bin/launch   (LaunchDir: startup lazy installers)
  4. npm / go / local bin (startup install prefixes)
```

- **One `PATH` authority.** `entrypoint.HomePathDirs` (`internal/entrypoint/boot.go`) places `e.LiveDir()`
  immediately after `BlockDir()` and ahead of `LaunchDir()`. `macosuser.SandboxPath` derives its head from
  the same list. `TestBootPathIsTheOnlyPathAuthority` and `TestTheSandboxPathHeadIsBootPathsHead` pin the two
  together. Do not duplicate the order elsewhere.
- **Podman.** `buildHomeSkeleton` creates the `.yolo/bin/live` mountpoint. `podmanBaseMounts` binds
  `paths.LiveProgramsDir(cname, launchID)` `:ro` at `/home/agent/.yolo/bin/live`, so the jail cannot write to
  it. `~/.yolo/bin` itself stays writable for `block` and `launch`.
- **macos-user.** The live-programs directory is host-owned, mode `0755`, and outside the sandboxed
  account's writable paths.
- **Swap.** The host stages the built or cached binary in a hidden temp file on the same filesystem as the
  live directory, then calls `os.Rename` onto `<live-dir>/<bin>` (`atomicSwapProgramBinary`). Running
  processes keep their open inodes, and the next `exec` resolves the new binary.

### 2.5 Loopback-TLS host doorway (`LPU-D5`)

```mermaid
sequenceDiagram
  participant Agent as "yolo pack upgrade (in jail)"
  participant Doorway as "pack-upgrade doorway (host)"
  participant Resolver as "packload / packsrc (host)"
  participant Capture as "capture.Store / runCaptureJail"
  participant LiveDir as "live-programs dir (:ro in jail)"

  Agent->>Doorway: Dial pack-upgrade.endpoint (TLS + bearer token)
  Doorway->>Resolver: Validate request (LPU-D1/LPU-D2 fence)
  Resolver->>Capture: Lookup (pack, revision, runtime/arch)
  alt Cache hit
    Capture-->>Doorway: Existing capture.Entry
  else Cache miss
    Capture->>Capture: Sealed build (buildFork / prepareProgramCapture)
    Capture-->>Doorway: Admitted capture.Entry
  end
  Doorway->>LiveDir: rename(2) binary into live-programs dir
  Doorway-->>Agent: Upgraded binary, plus relaunch note for non-binary surfaces
```

- **Lifecycle.** Each launch on a supported setup starts `yolo internal daemon pack-upgrade`
  (`runPackUpgradeDaemon`) from `startPackUpgradeDoorway`. It serves through
  `svcendpoint.ServeFrontWithOptions` at `/run/yolo-services/pack-upgrade.endpoint`, with
  `YOLO_SERVICE_PACK_UPGRADE_ENDPOINT` set. Upgrades serialize under the workspace lock.
- **Host side.** Running `yolo pack upgrade <pack>...` on the host finds the running jail through
  `readLiveLaunchID` and `runningJailPackTree`, then runs the same swap. With no live jail, it refuses and
  names the launch command.

### 2.6 Per-setup parity and honest reporting (`LPU-D6`)

| Setup | Live delivery | `yolo pack upgrade` behavior |
| :--- | :--- | :--- |
| `podman-self` | Yes (`:ro` bind at `~/.yolo/bin/live`) | Resolves, builds sealed if uncached, swaps with `rename(2)`. |
| `seatbelt-self`, `seatbelt-yolo-account` (`macos-user`) | Designed (host-owned `0755` directory on `SandboxPath`); the home link is UNMEASURED | Same flow; the Seatbelt capture is the build path. |
| `apple-container-self` | No (home state is copied at a fresh launch) | Refuses with the exact relaunch command. |
| `yolo host` | Not applicable (binaries run directly on the host) | Points to `yolo host apply`. |

## 3. Non-goals

- **No live activation of non-binary surfaces.** Loopholes, host mounts, `reads-host`, `env`, hooks, skills,
  briefing, and host-shared binaries still need a relaunch.
- **No mutable jail pack tree.** The per-launch immutable pack tree ([`OQ-PK2`](../pack-system.md#oq-pk2))
  is unchanged. Live upgrades use the separate `:ro` live-programs anchor only.
- **No arbitrary host-path reads from inside the jail.** Unconfigured host paths are always refused (`LPU-D2`).

## 4. Decision ledger

| ID | Decision | Rationale | Built |
| :--- | :--- | :--- | :--- |
| <a id="LPU-D1"></a>`LPU-D1` | **Unprompted-relaunch trust equivalence, no opt-in flag** | Enshrines the owner's invariant above. Avoids flags that add nothing to security. | Yes (`d13205b08`, `internal/cli/packupgrade.go`) |
| <a id="LPU-D2"></a>`LPU-D2` | **Three host-side invariants: sealed build, host-path read fence, binary-only live surface** | Builds stay sandboxed; in-jail requests cannot name host paths; only `[[program]]` binaries go live. The binary-only rule was later amended for pre-existing companion `files` by [`OQ-LPU1`](../../design/live-pack-upgrade-coherence.md#OQ-LPU1). | Yes (`d13205b08`; `validatePackUpgradeRef`, `nonBinaryPackSurfaces`) |
| <a id="LPU-D3"></a>`LPU-D3` | **Uniform source resolution and capture-store cache hits** | Shipped, remote, and host-configured local packs share one resolution path and one capture key, so cross-jail cache hits are instant. | Yes (`d13205b08`, `73bd4988c`; `resolvePackForUpgrade`, `lookupCaptureHit`) |
| <a id="LPU-D4"></a>`LPU-D4` | **Atomic `rename(2)` swap into a `:ro` live-programs `PATH` anchor** | `~/.yolo/bin/live` sits behind `BlockDir()` and ahead of `LaunchDir()` in one `PATH` authority. Running processes keep their inodes. | Yes (`6400af3bf`, `d13205b08`; `LiveProgramsDir`, `HomePathDirs`, `atomicSwapProgramBinary`) |
| <a id="LPU-D5"></a>`LPU-D5` | **Loopback-TLS host doorway, `yolo internal daemon pack-upgrade`** | Reuses `svcendpoint` and a bearer token, so `yolo pack upgrade` behaves the same from inside a jail or on the host. | Yes (`8bdabc178`, `0ea3d6302`; `runPackUpgradeDaemon`, `startPackUpgradeDoorway`, `upgradePacksViaDoorway`) |
| <a id="LPU-D6"></a>`LPU-D6` | **Per-setup parity and honest reporting** | Live on Podman; designed on `macos-user`; refused with the next command on `apple-container-self` and `yolo host`. | Podman and refusals built (`6400af3bf`, `42bca3a8c`, `e0e0fc670`); the `macos-user` home link is UNMEASURED ([coherence plan](../../design/live-pack-upgrade-coherence-plan.md#task-lpu3-macos-user-live-programs-and-live-files-anchor-parity)) |
