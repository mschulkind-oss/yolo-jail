---
title: "Live in-jail pack program upgrades (`yolo pack upgrade`)"
date: 2026-12-16
status: accepted
stage: BUILT
next: "Graduate into docs/reference/program-delivery/README.md; follow-on coherence gaps (companion files, host --all) live in live-pack-upgrade-coherence.md"
tags: [design, packs, live-apply, capture, programs, loopback-tls]
summary: "Let a running jail install or upgrade in-jail [[program]] binaries live via `yolo pack upgrade` with zero opt-in flags, sealed host builds, a host-path read fence, capture-store cache hits, and atomic rename(2) swap into a read-only live-programs PATH anchor."
vantage:
  status-chip: true
---

# Live in-jail pack program upgrades (`yolo pack upgrade`)

**Status:** 2026-12-25. Tasks `t1`–`t4` landed (`6400af3bf`, `d13205b08`, `8bdabc178`, `42bca3a8c`; follow-ups `43c9646cc`, `e0e0fc670`, `73bd4988c`, `0ea3d6302`, `6f145499b`, `4eb0fe782`, `e678968c8`); symbols verified against `55a1126bf`. **MEASURED:** unit tests in `internal/cli/packupgrade_test.go`, `internal/entrypoint/launcherdir_test.go`, and `internal/macosuser/sandboxpathorder_test.go`, plus end-to-end `TestPackUpgradeLiveInRunningJail` (`integration/packupgrade_test.go`), cover the `:ro` live-programs `PATH` anchor, host-path fence, capture cache hit, atomic swap, doorway round trip, and setup refusals. **UNMEASURED:** native macOS `macos-user` runtime delivery (where `StagedLiveProgramsDir` is staged and passed to the doorway, while `SandboxPath` puts `$HOME/.yolo/bin/live` on `PATH` without a verified host-side link in `internal/macosuser/`; tracked for closure in [`live-pack-upgrade-coherence-plan.md`](live-pack-upgrade-coherence-plan.md#task-lpu3-macos-user-live-programs-and-live-files-anchor-parity)). Follow-on coherence gaps ([`OQ-LPU1`](live-pack-upgrade-coherence.md#OQ-LPU1), [`OQ-LPU2`](live-pack-upgrade-coherence.md#OQ-LPU2), [`LPUC-D1`](live-pack-upgrade-coherence.md#LPUC-D1), [`LPUC-D3`](live-pack-upgrade-coherence.md#LPUC-D3)) are tracked in [`live-pack-upgrade-coherence.md`](live-pack-upgrade-coherence.md).

> **In short.** `yolo pack upgrade <pack>...` lets a running jail install or upgrade in-jail `[[program]]` binaries live without restarting the container or sandbox. The host resolves the pack, runs any required build inside a sealed capture jail, reuses `internal/capture.Store` hits across jails, and atomically swaps binaries via `rename(2)` into a read-only live-programs directory ordered behind `~/.yolo/bin/block` and ahead of startup launchers on `PATH`.

**Why it matters.** Today, upgrading a pack's `[[program]]` binary or pulling in a newly updated remote or local tool mid-session forces a full jail restart, tearing down active agent sessions and background processes even when an unprompted relaunch would have pulled in the new binary automatically.

**The governing principle.**

> "If a relaunch without any approval prompt would have pulled in this new thing, the jail should be able to do that on its own."

**Cost.** One per-launch loopback-TLS host doorway (`yolo internal daemon pack-upgrade`), one per-jail `:ro` live-programs directory bound into `BootPath` / `SandboxPath`, and one `yolo pack upgrade` CLI verb in `internal/cli/pack.go`.

**Reads with:** [`live-pack-program-upgrade-plan.md`](live-pack-program-upgrade-plan.md) (the completed `t1`–`t4` implementation plan), [`live-pack-upgrade-coherence.md`](live-pack-upgrade-coherence.md) and [`live-pack-upgrade-coherence-plan.md`](live-pack-upgrade-coherence-plan.md) (follow-on companion-files live swap, host `--all` fan-out, and landed `forks.lock.json` / multi-file `produces` repairs), [`zero-restart-live-operation.md`](zero-restart-live-operation.md) (the broader live-operation audit and loopback-TLS doorway pattern), [`pack-buildable-programs.md`](pack-buildable-programs.md) (`yolo pack build` and `buildFork`), and [`program-delivery/README.md`](../reference/program-delivery/README.md) (`BootPath` and capture materialization).

---

## 1. Problem and current state

Inside a running jail, `yolo-jail` already exposes the pack's startup binaries through `/home/agent/.yolo/bin/launch` and startup install prefixes (`NpmBin`, `GoBin`, `LocalBin` in [`boot.go`](../../internal/entrypoint/boot.go)). However:

- `yolo pack update` (`internal/cli/packupdate.go`) only refreshes startup launchers inside the jail and cannot rebuild `via: "pack"` or forked programs (`buildFork`), pull newly committed local-pack binaries across jails, or introduce a `[[program]]` binary from a pack not yet staged at boot.
- `yolo pack build` (`internal/cli/packbuild.go`) runs on the host and populates `internal/capture.Store`, but its built entries only reach a running jail on a full relaunch because the jail's pack tree (`packtree.go`) and home skeleton (`homeskeleton.go`) are immutable for the container's lifetime.
- An agent inside the jail can already download or compile arbitrary binaries into its writable workspace or `~/.local/bin`, so blocking live upgrades of public/shipped/remote or host-configured local pack binaries adds friction without improving confinement.

## 2. Architecture and invariants

### 2.1 Unprompted-relaunch trust equivalence (`LPU-D1`)

`yolo pack upgrade` enforces exact trust equivalence with an unprompted relaunch:

- **No opt-in flag.** Live program upgrades are enabled by default with zero configuration dials.
- **No "already-selected only" restriction for public/shipped/remote packs.** Any shipped pack (`internal/packreg`), any fetched remote pack reference (`internal/packsrc`), or any host-configured local pack (by configured pack name) can have its in-jail `[[program]]` binaries upgraded or installed live without an interactive approval prompt.
- **Boundary on host-trust expansion.** Anything that would have required a host-side approval prompt or widened host trust on relaunch (new loopholes, host mounts, `reads-host`, host-shared binaries, or unconfigured local filesystem paths) remains refused or relaunch-only.

### 2.2 Three real host-side invariants (`LPU-D2`)

1. **Sealed build.** Every build or installer capture runs **sealed** on the host through the existing capture machinery (`runCaptureJail` in `internal/cli/capturehost.go`, `buildFork` in `internal/cli/forkbuild.go`, and `prepareProgramCapture` in `internal/cli/programcapture.go`, plus `macosuser` Seatbelt capture on macOS). Builds never run unsandboxed on the host.
2. **Host-filesystem read fence.** A jail may request an upgrade by shipped pack name, public/remote pack reference, or **host-configured** local pack name (resolved via `config.LoadPacks` / `packload`), but may **never** supply an arbitrary host filesystem path from inside the jail. Any request carrying a raw host path or path-traversal reference is refused before resolution.
3. **Binary-only live surface.** Live staging delivers only in-jail `[[program]]` binaries into the jail's `:ro` live-programs anchor. Non-binary manifest surfaces (`loophole`, `mount`, `reads-host`, `config`, `hook`, `env`, `skills`, `briefing`, and host-shared binaries) are **not** activated live; if the upgraded pack declares or changes non-binary surfaces, `yolo pack upgrade` reports clearly that those surfaces require a jail relaunch.

### 2.3 Uniform pack-source resolution and capture-store cache hits (`LPU-D3`)

All three pack sources flow through one host resolution and capture pipeline:

- **Shipped/embedded packs:** resolved from the host's active pack registry (`internal/packreg` / `packload.Embedded`).
- **Fetched remote packs:** fetched/resolved on the host via `internal/packsrc` (`Store`) using the same branch/tag/commit rules as a launch.
- **Host-configured local packs:** resolved from the host's configured pack list (`config.LoadPacks`), picking up the latest local working tree / commit digest for cross-jail rebuilds.

Because every resolved program keys `internal/capture.Store` by `(pack, commit/tree-digest, runtime/arch)` (plus `ProgramInputs.Identity()`), if another jail or `yolo pack build` already built the exact target revision, `capture.Select` / `capture.Store.Resolve` serves an instant cache hit with no rebuild.

### 2.4 Atomic swap into a `:ro` live-programs `PATH` anchor (`LPU-D4`)

```text
BootPath / SandboxPath head:
  1. ~/.yolo/bin/block    (BlockDir: blockers always win)
  2. ~/.yolo/bin/live     (LiveDir:  :ro live-programs anchor, atomic rename(2) target)
  3. ~/.yolo/bin/launch   (LaunchDir: startup lazy installers)
  4. npm / go / local bin (startup install prefixes)
```

- **Anchor placement:** `entrypoint.HomePathDirs` (`internal/entrypoint/boot.go`) inserts `e.LiveDir()` (`~/.yolo/bin/live`) immediately after `e.BlockDir()` and ahead of `e.LaunchDir()`. Because `macosuser.SandboxPath` (`internal/macosuser/macosuser.go`) derives its head from `HomePathDirs`, both container and `macos-user` setups share one `PATH` authority (`TestBootPathIsTheOnlyPathAuthority`, `TestTheSandboxPathHeadIsBootPathsHead`).
- **Read-only inside the jail, atomic `rename(2)` on the host:**
  - On Podman, `buildHomeSkeleton` (`internal/cli/run/homeskeleton.go`) creates the `.yolo/bin/live` mountpoint and `podmanBaseMounts` (`internal/cli/run/assemble_parts.go`) mounts `<AgentsDir>/<cname>/live-programs/<launch-id>` `:ro` at `/home/agent/.yolo/bin/live` (note: `~/.yolo/bin` itself is `rw` for `block`/`launch`, while the nested `.yolo/bin/live` mount is `:ro` so the jail cannot mutate it).
  - On `macos-user`, the live-programs directory lives in a host-owned `0755` directory outside the sandboxed account's writable paths.
  - To activate a built/cached capture entry (`Entry.Tree`), the host materializes or links the binary into a staging sibling on the **same filesystem** and calls `os.Rename` into `<live-dir>/<bin>`. Running processes keep their open old inodes, and the next `exec` resolves the new binary immediately.

### 2.5 Loopback-TLS host doorway (`LPU-D5`)

```mermaid
sequenceDiagram
  participant Agent as "yolo pack upgrade (in-jail)"
  participant Doorway as "pack-upgrade doorway (host)"
  participant Resolver as "packload / packsrc (host)"
  participant Capture as "capture.Store / runCaptureJail"
  participant LiveDir as "live-programs dir (:ro in jail)"

  Agent->>Doorway: Dial /run/yolo-services/pack-upgrade.endpoint (TLS + bearer token)
  Doorway->>Resolver: Validate request (LPU-D1/LPU-D2 fence, no raw host paths)
  Resolver->>Capture: Lookup (pack, revision, runtime/arch)
  alt Cache hit
    Capture-->>Doorway: Existing capture.Entry
  else Cache miss
    Capture->>Capture: Run sealed build (buildFork / prepareProgramCapture)
    Capture-->>Doorway: Admitted capture.Entry
  end
  Doorway->>LiveDir: Atomic rename(2) binary into live-programs dir
  Doorway-->>Agent: Upgraded <bin> (plus relaunch note if non-binary surfaces changed)
```

- **Host doorway lifecycle:** Every launch on a supported setup starts `yolo internal daemon pack-upgrade` via `internal/cli/run/loopholesruntime.go` (`svcendpoint.ServeFrontWithOptions`), publishing `/run/yolo-services/pack-upgrade.endpoint` and setting `YOLO_SERVICE_PACK_UPGRADE_ENDPOINT`. The doorway holds the workspace launch/pack-upgrade lock during builds so concurrent upgrade requests serialize cleanly.
- **Host-side invocation:** Running `yolo pack upgrade <pack>...` directly on the host resolves the workspace's running jail (via `readLiveLaunchID` / `runningJailPackTree` in `internal/cli/run/packtree.go`) and runs the same upgrade + atomic swap against its live-programs directory, or refuses clearly if no live jail is running.

### 2.6 Per-setup delivery parity and honest reporting (`LPU-D6`)

| Setup | Live binary delivery | Behavior of `yolo pack upgrade` |
| :--- | :--- | :--- |
| `podman-self` (Linux & macOS) | Yes (`:ro` bind mount at `~/.yolo/bin/live`) | Resolves, builds sealed if uncached, atomically `rename(2)`s into live dir. |
| `seatbelt-self`, `seatbelt-yolo-account` (`macos-user`) | Yes (host-owned `0755` dir on `SandboxPath`) | Resolves, builds sealed via Seatbelt capture if uncached, atomically `rename(2)`s into live dir. |
| `apple-container-self` | No (home state is copied at fresh launch; no live host bind) | Refuses live swap honestly with the exact relaunch command (optionally warming `capture.Store` when run on host). |
| `yolo host` | Not applicable (binaries run directly on host) | Directs to `yolo host apply` / host-floor staging. |

## 3. Non-goals

- **No live activation of non-binary pack surfaces.** Loopholes, host mounts, `reads-host`, `env`, `hooks`, `skills`, `briefing`, and host-shared binaries continue to require a relaunch.
- **No mutable jail pack tree.** `packtree.go`'s per-launch immutable pack tree ([`OQ-PK2`](../reference/pack-system.md#oq-pk2)) stays unchanged; live upgrades layer strictly through the separate `:ro` live-programs anchor.
- **No arbitrary host-path reads from inside the jail.** Unconfigured host filesystem paths are always refused (`LPU-D2`).

## 4. Decision Ledger

| ID | Decision | Rationale | Built |
| :--- | :--- | :--- | :--- |
| <a id="LPU-D1"></a>`LPU-D1` | **Unprompted-relaunch trust equivalence (no opt-in flag)** | Enshrines the owner's invariant: *"If a relaunch without any approval prompt would have pulled in this new thing, the jail should be able to do that on its own."* Avoids security theatre and unnecessary flags. | Yes (`d13205b08`, `internal/cli/packupgrade.go`) |
| <a id="LPU-D2"></a>`LPU-D2` | **Three real host-side invariants** | Sealed build (`runCaptureJail` / `buildFork` / `captureNativeProgramSealed`), host-filesystem read fence (no raw host paths from in-jail requests), and binary-only live surface (`[[program]]` binaries only; later amended for pre-existing companion `files` by [`OQ-LPU1`](live-pack-upgrade-coherence.md#OQ-LPU1)). | Yes (`d13205b08`, `validatePackUpgradeRef`, `nonBinaryPackSurfaces`) |
| <a id="LPU-D3"></a>`LPU-D3` | **Uniform pack-source resolution and capture-store cache hits** | Shipped, fetched remote, and host-configured local packs share one resolution and `internal/capture.Store` keying path for instant cross-jail cache hits. | Yes (`d13205b08`, `73bd4988c`, `resolvePackForUpgrade`, `lookupCaptureHit`) |
| <a id="LPU-D4"></a>`LPU-D4` | **Atomic `rename(2)` swap into a `:ro` live-programs `PATH` anchor** | Places `~/.yolo/bin/live` behind `BlockDir()` and ahead of `LaunchDir()` in `HomePathDirs` / `BootPath` / `SandboxPath`; preserves open inodes for running processes. | Yes (`6400af3bf`, `d13205b08`, `LiveProgramsDir`, `HomePathDirs`, `atomicSwapProgramBinary`) |
| <a id="LPU-D5"></a>`LPU-D5` | **Loopback-TLS host doorway (`yolo internal daemon pack-upgrade`)** | Reuses `svcendpoint` + bearer token over `/run/yolo-services/pack-upgrade.endpoint` so `yolo pack upgrade` works identically from inside a jail or on the host. | Yes (`8bdabc178`, `0ea3d6302`, `runPackUpgradeDaemon`, `startPackUpgradeDoorway`, `upgradePacksViaDoorway`) |
| <a id="LPU-D6"></a>`LPU-D6` | **Per-setup delivery parity and honest reporting** | Delivers live on `podman-self`, `seatbelt-self`, and `seatbelt-yolo-account`; refuses honestly with relaunch guidance on `apple-container-self` and `yolo host`. | Podman + setup refusals built (`6400af3bf`, `42bca3a8c`, `e0e0fc670`); `macos-user` home-to-`StagedLiveProgramsDir` link unmeasured and tracked in [`live-pack-upgrade-coherence-plan.md`](live-pack-upgrade-coherence-plan.md#task-lpu3-macos-user-live-programs-and-live-files-anchor-parity) |
