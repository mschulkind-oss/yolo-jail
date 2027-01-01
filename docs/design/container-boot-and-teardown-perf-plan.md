---
title: "Container boot parallelism, unchanged boot artifact caching, and Podman teardown latency: build seed"
date: 2026-12-11
status: draft
stage: DESIGN
tags: [plan, startup-perf, container-boot, entrypoint, caching, teardown, podman, keeper]
summary: "Implementation seed for CBT-D1–CBT-D13 parked during design; expand against the live tree before building."
next: "Expand this seed into a tree-grounded implementation plan or execute directly from the three hand-off items in container-boot-and-teardown-perf.md"
depends-on:
  - container-boot-and-teardown-perf.md
---

# Container boot parallelism, unchanged boot artifact caching, and Podman teardown latency: build seed

**Status:** 2026-12-11 — seeded during design; not a hand-off, and incomplete until expanded against the live tree. **Design:** [`container-boot-and-teardown-perf.md`](container-boot-and-teardown-perf.md) (`CBT-D1`–`CBT-D8` settled as designer decisions on 2026-12-11 and `CBT-D9`–`CBT-D13` on 2027-01-01, reversible by the owner). Precedence: the design wins on behavior; the tree wins on cosmetic facts.

## Surfaces noticed during design

- **Parallel container boot lanes & per-step timing (`CBT-D1`, `CBT-D2`):**
  - `internal/entrypoint/bootsteps.go` (`bootStep`, `bootRun`, `runSteps`, `bootSteps`, `startJailPacks`, `jailPacks`).
  - `internal/entrypoint/env.go` (`Env` accumulation slices/maps: `genFailures`, `genRecords`, `serviceRefusals`, `notReadyServices`, `warnedOnce`, `Stderr`, `LogOnly`).
  - `internal/entrypoint/boot.go` (`perfEntry`, `perfLog`, `mark`, `dump`).
  - `internal/perf/foreign.go` (`ForeignMark`, `StepsFromMarks`).
  - `internal/cli/run/jailperf.go` (`parseJailPerfMark`, `recordBoot`).
  - Check whether `GenerateBootstrapScript` (`internal/entrypoint/shell.go`) reads any file written by `GenerateAgentLaunchers` (`FloorPendingDir`) at generation time; if so, add an ordering edge rather than placing it in a separate lane.
- **Pack sharing, convergent writes & fail-closed boot artifact cache (`CBT-D3`, `CBT-D4`, `CBT-D5`):**
  - `internal/entrypoint/packsurfaces.go` (`LoadJailPacks`, `loadJailPacksSnapshot`, `replayPackSkew`).
  - `internal/entrypoint/nodefloor.go` (`ResolveNodeForFloor`, `imageNodeVersion`, `packageFloorNodes`, `miseNodeStoreDir`).
  - `internal/entrypoint/fsx.go` (`WriteInPlace`, `ClearContents`) and `internal/entrypoint/helpers.go` (`writeExecutable`, `writeInPlaceString`).
  - `internal/entrypoint/shims.go` (`resetAnchorDir`, `GenerateShims`, `GenerateAgentLaunchers`, `GeneratePackageManagerLaunchers`), `internal/entrypoint/launchwrapper.go` (`DeliverLaunchFlags`), `internal/entrypoint/shell.go` (`GenerateBashrc`, `GenerateBootstrapScript`, `GenerateVenvPrecreateScript`), `internal/entrypoint/mcp_wrappers.go` (`GenerateMCPWrappers`), `internal/entrypoint/catrust.go` (`applyCATrust`, `GenerateCABundle`).
  - `internal/cli/check/entrypoint.go` and `internal/cli/check/preflightgenerators_test.go` (`TestThePreflightRunsEveryBootGenerator`).
- **Shared executable inventory (`CBT-D9`):**
  - `internal/entrypoint/requires.go` (`lookPathIn`, `isExecutableFile`, `agentPath`, `AssertRequiredBins`), `internal/entrypoint/launchercollision.go` (`imageProbePath`), `internal/entrypoint/shims.go` (`generateBlockers`, `jailRealBin`, `generateAgentLaunchers`), `internal/entrypoint/launchwrapper.go`, `internal/entrypoint/interceptshims.go`, `internal/entrypoint/bootcache.go` (`launchDirDigest`, `beginLaunchDirFamily`).
  - Test that a program present only in a home install directory satisfies `assert_required_bins` and still gets its launcher, and that a file written to `LaunchDir` mid-chain is seen.
- **Library cache and surface writes (`CBT-D10`):**
  - `internal/entrypoint/system_boot.go` (`generateLdCache`, which drops `runBoundedStep`'s outcome), `internal/entrypoint/bootcache.go` (new `ld_cache` family), and the three surface writers reached from `internal/entrypoint/surfaceloop.go`.
  - Test that an unchanged second render of every surface mode leaves each file's inode and modification time alone.
- **Surface fingerprint gate (`CBT-D13`):**
  - `internal/entrypoint/packsurfaces.go` (`ConfigurePackSurfaces`, `renderPlannedSurface`), `internal/entrypoint/surfaceloop.go` (`writeSurfaceThrough`, `surfaceLayers`, `surfaceWrite`), `internal/entrypoint/prism.go` (the three writers and `surfaceContribs`), `internal/entrypoint/bootcache.go` (the record file, `startCapture`, `replayLines`), `internal/entrypoint/surfaceretire.go` (`retireMatchingCopies`).
  - `bootCacheFile` needs the new map before any family rewrites the file, or `storeBootCache` erases it.
  - Detecting a session's own home may need a small exported question on `render.Target`, or a comparison of the surface path under the session target and the shared one.
  - Read first: `agentcfg.ComposeStateful`, the session redirect in `internal/render`, and `logOverlayChange`.
  - Tests go through `ConfigurePackSurfaces` and count writer calls for a `computed`, an `rmw` and a `stateful` surface: first boot writes, second stores, third skips. Removing the gate's call site must fail them.
- **Provisioning warm cache (`CBT-D11`) and Python environment skip (`CBT-D12`):**
  - `internal/entrypoint/jailmain.go` (`provisionThisSession`, `runProvisionStage`), `internal/provision/provision.go` (`StepMiseInstall`, `StepRunBootstrap`), `internal/entrypoint/readiness.go`, `internal/entrypoint/nodefloor.go` (`ResolveNodeForFloor`), `internal/entrypoint/shell.go` (`BootstrapScript`, `venvPrecreateScript`).
  - Not read during design: `programCaptureShell`'s effects when an npm program is already present, and the tests that pin the stage's bytes. Read both before editing.
- **Podman keeper and `yolo stop` teardown latency (`CBT-D6`, `CBT-D7`, `CBT-D8`):**
  - `internal/cli/run/keeper.go` (`endJail`, `confirmGone`, `keeperGoneAttempts`, `finish`).
  - `internal/cli/run/lifecycle.go` (`TeardownStopTimeoutSeconds`, `stopJail`, `probeExistingContainer`, `probeRunningContainer`).
  - `internal/cli/run/run.go` (`teardownAfterExit`).
  - `internal/cli/run/loopholesruntime.go` (`stopLoopholesWithProbe`, `killServiceGroup`).
  - `internal/cli/run/network.go` (`cleanupPortForwarding`).
  - `internal/cli/run/perfevents.go` (`attributeWindowA`, `recordWindowA`).
  - `internal/cli/stop.go` (`stopJailEndedHolding`, `stopContainerGone`) and `internal/cli/run/keeperspawn.go` (`FinishStop`, `streamKeeperTeardown`).

## Traps to verify before building

- **Boot-table golden pins:** `TestTheContainerBootRunsItsStepsInOrder`, `TestTheMacosUserBootRunsItsStepsInOrder`, and `TestTheContainerPerfLogKeepsItsLabels` in `internal/entrypoint/bootsteps_test.go` assert exact canonical slices from `bootSteps()`. Keep `bootSteps()` in canonical order and drive parallelism from step metadata.
- **No symlink guessing & inode preservation:** Every file-change check (`WriteInPlaceIfChanged`, `syncAnchorDir`, `bootcache.go`) must use `os.Lstat`, reject symlinks as non-matching regular files, and write through `WriteInPlace` (never temp+rename onto bind-mounted files).
- **Tamper-proof in-jail cache:** `<wsState>/yolo-bin` is agent-writable inside the jail. `bootcache.go` must verify output file `Lstat` + permissions + SHA-256 + absence of unexpected files on every hit, and must exclude `.boot-cache.json` from `syncAnchorDir` pruning and launcher directory scans.
- **Unkept-jail and orphan-reap safety:** `stopLoopholesWithProbe` must keep taking the non-blocking workspace relaunch lock (`locks/<cname>.lock`), and non-keeper callers must still run `probeExistingContainer` (`TestReapingAnOrphanKeepsTheDirOfARelaunch`).
- **Event-driven tests only:** Use barriers, channels, and fakes — zero sleeps or elapsed-time bounds (`AGENTS.md#testing`).
