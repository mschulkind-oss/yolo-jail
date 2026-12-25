---
title: "Implementation plan: live in-jail pack program upgrades (`yolo pack upgrade`)"
date: 2026-12-16
status: accepted
stage: BUILT
planning-actions: none
next: "Tasks t1–t4 landed; follow-on coherence work lives in live-pack-upgrade-coherence-plan.md"
depends-on:
  - live-pack-program-upgrade.md
tags: [plan, packs, live-apply, capture, programs, loopback-tls]
summary: "Four-task build hand-off implementing the :ro live-programs PATH anchor, host-side pack resolution with sealed builds and atomic rename(2) swap, the loopback-TLS pack-upgrade host doorway, and the in-jail/host `yolo pack upgrade` CLI."
vantage:
  status-chip: true
---

# Implementation plan: live in-jail pack program upgrades (`yolo pack upgrade`)

**Status:** 2026-12-25. Tasks `t1` (`6400af3bf`), `t2` (`d13205b08`), `t3` (`8bdabc178`), and `t4` (`42bca3a8c`) landed (follow-ups `43c9646cc`, `e0e0fc670`, `73bd4988c`, `0ea3d6302`, `6f145499b`, `4eb0fe782`, `e678968c8`); symbols verified against `55a1126bf`. **MEASURED:** unit tests in `internal/cli/packupgrade_test.go`, `internal/entrypoint/launcherdir_test.go`, and `internal/macosuser/sandboxpathorder_test.go`, plus `TestPackUpgradeLiveInRunningJail` (`integration/packupgrade_test.go`), cover Podman live upgrades, host-path refusal, cache hits, doorway round trip, and setup refusals. **UNMEASURED:** native macOS `macos-user` runtime delivery (host-side `StagedLiveProgramsDir` to `$HOME/.yolo/bin/live` wiring is tracked in [`live-pack-upgrade-coherence-plan.md`](live-pack-upgrade-coherence-plan.md#task-lpu3-macos-user-live-programs-and-live-files-anchor-parity)). **Design:** [`live-pack-program-upgrade.md`](live-pack-program-upgrade.md) (`LPU-D1`–`LPU-D6`).

**Originally written against:** `947d970b463f76420a522da867ee215a0e4fed4c`, 2026-12-16. Note: `t2` landed native installer capture via `captureNativeProgramSealed` (`internal/cli/packupgrade.go`) rather than `prepareProgramCapture`, and `t3` registered `internaldaemon.PackUpgrade = runPackUpgradeDaemon` in `internal/cli/internal.go`.

Precedence: the design wins on behavior; the tree wins on cosmetic facts; this plan is advice and is the first thing to be wrong. Stop and report without committing if a test does not fail as predicted, a named file is dirty with someone else's work, a named symbol is gone, a fix needs a file outside the task fence, or a gate fails outside scope.

## Map

| Path | Change |
| :--- | :--- |
| `internal/paths/packtree.go` | Add `LiveProgramsRoot(cname)` / `LiveProgramsDir(cname, launchID)` helpers for per-launch live-programs directories. |
| `internal/entrypoint/env.go`, `internal/entrypoint/boot.go`, `internal/entrypoint/launcherdir_test.go` | Add `(e *Env) LiveDir()` (`~/.yolo/bin/live`) and insert it into `HomePathDirs` immediately after `BlockDir()` and ahead of `LaunchDir()`; update `TestBootPathIsTheOnlyPathAuthority` and `BootPath` parity tests. |
| `internal/cli/run/homeskeleton.go`, `internal/cli/run/assemble_parts.go`, `internal/cli/run/persistencemap.go`, `internal/cli/run/packtree.go` | Create `.yolo/bin/live` mountpoint in `buildHomeSkeleton`, mount `LiveProgramsDir(cname, launchID):/home/agent/.yolo/bin/live:ro` in `podmanBaseMounts`, record in `podmanEarlyHomeBinds` / persistence map, and clean up with `discardPackTree`. |
| `internal/macosuser/macosuser.go`, `internal/macosuser/sandboxpathorder_test.go` | Expose host-owned `0755` live-programs directory on `SandboxPath` via `entrypoint.HomePathDirs`; verify `TestTheSandboxPathHeadIsBootPathsHead`. |
| `internal/cli/packupgrade.go`, `internal/cli/packupgrade_test.go` | **New** — host-side pack resolver (shipped, fetched remote, host-configured local), host-path read fence (`LPU-D2`), sealed build / `capture.Store` hit resolution (`buildFork` / `prepareProgramCapture`), same-FS atomic `os.Rename` swap into the live-programs dir (`LPU-D4`), non-binary surface relaunch notice, and CLI client/host dispatch. |
| `internal/cli/packupgradedaemon.go`, `internal/cli/internal.go` | **New** — `yolo internal daemon pack-upgrade` loopback-TLS host doorway handler (`LPU-D5`), serialized under workspace lock. |
| `internal/cli/run/loopholesruntime.go`, `internal/cli/run/assemble.go` | Start `pack-upgrade` host doorway per launch on supported setups (`podman-self`, `seatbelt-self`, `seatbelt-yolo-account`), publishing `/run/yolo-services/pack-upgrade.endpoint` and `YOLO_SERVICE_PACK_UPGRADE_ENDPOINT`. |
| `internal/cli/pack.go` | Register `upgrade` subcommand in `packMain` and document it in `packUsage`. |
| `integration/packupgrade_test.go` | **New** — end-to-end test verifying `yolo pack upgrade` inside a running jail (sealed build, capture cache hit, atomic binary swap preserving running-process inode, and host-path fence refusal). |

## Reuse and traps

- **Single `PATH` authority:** `entrypoint.BootPath` / `HomePathDirs` and `macosuser.SandboxPath` are pinned together by `TestBootPathIsTheOnlyPathAuthority` and `TestTheSandboxPathHeadIsBootPathsHead`. Never duplicate `PATH` order outside `HomePathDirs`.
- **Same-filesystem `os.Rename`:** `rename(2)` is atomic only within one filesystem. Stage the extracted/linked binary in a hidden temp file inside the target `LiveProgramsDir` (or a sibling temp dir under it) before `os.Rename` to `<LiveProgramsDir>/<bin>`.
- **Sealed build reuse:** Do not invent a second builder. Route `via: "pack"` and forked programs through `buildFork` (`internal/cli/forkbuild.go`) and installer-captured programs through `prepareProgramCapture` (`internal/cli/programcapture.go`), both backed by `runCaptureJail` (`internal/cli/capturehost.go`).
- **Trap — TMPDIR leak gate:** Run every `go test` under `umask 022 && python3 scripts/tmp-leak-gate.py`.

## Tasks

### Task t1: Add `:ro` live-programs `PATH` anchor across `BootPath`, Podman, and `macos-user`

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/paths/packtree.go`, `internal/entrypoint/env.go`, `internal/entrypoint/boot.go`, `internal/entrypoint/launcherdir_test.go`, `internal/cli/run/homeskeleton.go`, `internal/cli/run/assemble_parts.go`, `internal/cli/run/persistencemap.go`, `internal/cli/run/packtree.go`, `internal/macosuser/macosuser.go`, `internal/macosuser/sandboxpathorder_test.go`
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/paths ./internal/entrypoint ./internal/cli/run ./internal/macosuser -run 'TestBootPath|TestTheSandboxPathHead|TestHomeSkeleton|TestPodmanBaseMounts|TestPackTree'`
- **Criteria:**
  - **c1:** `entrypoint.HomePathDirs` returns `BlockDir()`, `LiveDir()`, `LaunchDir()`, `NpmBin()`, `GoBin()`, `LocalBin()` in exact order (`LPU-D4`).
  - **c2:** `podmanBaseMounts` binds `paths.LiveProgramsDir(cname, launchID)` `:ro` at `/home/agent/.yolo/bin/live` with the mountpoint created in `buildHomeSkeleton` and cleaned up on `discardPackTree`.
  - **c3:** `macosuser.SandboxPath` inherits `LiveDir()` from `HomePathDirs` with a host-owned `0755` directory outside the sandboxed account's writable paths (`LPU-D6`).

### Task t2: Implement host-side pack resolution, sealed capture/cache-hit, and atomic `rename(2)` swap

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Scope:** `internal/cli/packupgrade.go`, `internal/cli/packupgrade_test.go`, `internal/cli/pack.go`
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/cli -run 'TestPackUpgrade|TestPackMain'`
- **Criteria:**
  - **c1:** Resolves shipped (`packload.Embedded`), fetched remote (`packsrc.Store`), and host-configured local (`config.LoadPacks`) packs uniformly without any opt-in config flag (`LPU-D1`, `LPU-D3`).
  - **c2:** Host-filesystem read fence refuses any raw host path or traversal reference from an upgrade request before resolution (`LPU-D2`).
  - **c3:** Reuses `capture.Store` (`Select`/`Resolve`) for instant cross-jail cache hits and falls back to `buildFork` / `prepareProgramCapture` (`runCaptureJail`) for sealed builds (`LPU-D2`, `LPU-D3`).
  - **c4:** Atomically swaps binaries into the target jail's live-programs directory via same-filesystem `os.Rename`, and emits a clear relaunch notice when the pack declares non-binary surfaces (`loophole`, `mount`, `reads-host`, `hook`, `env`, host-shared binaries) (`LPU-D2`, `LPU-D4`).

### Task t3: Wire `yolo internal daemon pack-upgrade` loopback-TLS host doorway

- **Seat:** build
- **After:** t1, t2
- **Waits on questions:** none
- **Scope:** `internal/cli/packupgradedaemon.go`, `internal/cli/internal.go`, `internal/cli/run/loopholesruntime.go`, `internal/cli/run/assemble.go`
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/cli ./internal/cli/run -run 'TestPackUpgradeDaemon|TestLoopbackDoorway'`
- **Criteria:**
  - **c1:** `yolo internal daemon pack-upgrade` serves typed upgrade requests over `svcendpoint.ServeFrontWithOptions` (`TLS` + launch bearer token), serialized under the workspace lock (`LPU-D5`).
  - **c2:** Launches on `podman-self`, `seatbelt-self`, and `seatbelt-yolo-account` start the doorway per launch and publish `/run/yolo-services/pack-upgrade.endpoint` + `YOLO_SERVICE_PACK_UPGRADE_ENDPOINT`.

### Task t4: Wire `yolo pack upgrade` CLI client/host paths, setup refusals, and integration test

- **Seat:** build
- **After:** t2, t3
- **Waits on questions:** none
- **Scope:** `internal/cli/packupgrade.go`, `internal/cli/pack.go`, `integration/packupgrade_test.go`
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/cli ./integration -run 'TestPackUpgrade'`
- **Criteria:**
  - **c1:** Inside a jail, `yolo pack upgrade <pack>...` dials `YOLO_SERVICE_PACK_UPGRADE_ENDPOINT` (`svcendpoint.Dial`) and streams progress/results from the host doorway (`LPU-D5`).
  - **c2:** On the host, `yolo pack upgrade <pack>...` locates the workspace's running jail and applies the live swap, or refuses with the launch command if none is running (`LPU-D5`).
  - **c3:** `apple-container-self` and `yolo host` refuse live swap honestly with the exact next command (`LPU-D6`).
  - **c4:** `integration/packupgrade_test.go` verifies end-to-end live binary upgrade in a running jail (sealed build, cache hit, atomic swap, and host-path fence refusal).
