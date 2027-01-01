---
title: "Container boot parallelism, unchanged boot artifact caching, and Podman teardown latency: build seed"
date: 2026-12-11
status: draft
stage: DESIGN
tags: [plan, startup-perf, container-boot, entrypoint, caching, teardown, podman, keeper]
summary: "Implementation seed for CBT-D1–CBT-D16 parked during design; expand against the live tree before building."
next: "Expand this seed into a tree-grounded implementation plan or execute directly from the three hand-off items in container-boot-and-teardown-perf.md"
depends-on:
  - container-boot-and-teardown-perf.md
---

# Container boot parallelism, unchanged boot artifact caching, and Podman teardown latency: build seed

**Status:** 2026-12-11 — seeded during design; not a hand-off, and incomplete until expanded against the live tree. **Design:** [`container-boot-and-teardown-perf.md`](container-boot-and-teardown-perf.md) (`CBT-D1`–`CBT-D8` settled as designer decisions on 2026-12-11 and `CBT-D9`–`CBT-D16` on 2027-01-01, reversible by the owner). Precedence: the design wins on behavior; the tree wins on cosmetic facts.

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
  - The full input list is closed in [§2.13](container-boot-and-teardown-perf.md#213-skip-one-pack-surfaces-compose-and-write-when-its-fingerprint-is-unchanged-cbt-d13). `internal/agentcfg` and `internal/render` need no further reading and no change.
  - Build it in this order. Each step compiles and passes its own tests, so a builder that runs out of time can commit the finished steps and leave the rest. The request is complete only after the last one.
    1. **Look before composing an old copy.** In `retireMatchingCopies`, resolve the `RetireIfMatchesRender` paths and keep those that exist and decode; return before any compose when none is left. Test with the shipped `pi` pack (`piMCPEnv`, `shippedPi`, `bootJail`, `plant`): no copy means no extra compose, and a matching copy is still removed.
    2. **Record map.** Add `Surfaces map[string]surfaceRecord` to `bootCacheFile`, where a record is a fingerprint and the printed lines (`[]bootCacheLine`). The key is `<agent>/<name>`. A file without the field is a miss. Test that storing another family keeps the map.
    3. **File state reader**, in a new `internal/entrypoint/surfacecache.go`. `os.Lstat` only: a path is absent, or a regular file with its full mode and content hash. The full mode is the whole `info.Mode()` value, not `info.Mode().Perm()`, which drops the setuid, setgid and sticky bits. The fingerprint and the comparison before storing both use it. A symlink, any other file type, an `IsMountPoint` path or a read error returns "no record". Do not use `digester.file`: it follows symlinks, reports any failed `Lstat` as absent, and ignores the mode. The paths are `SurfacePath`, `prismLastRenderPath` and that path plus `seededBaselineSuffix`, `prismOverlayPath`, `prismListCapturePath`, `ListRecordPath`, `prismSelectionRecordPath` and `prismProvenancePath`.
    4. **Fingerprint function**, same file. It names every field of `manifest.Surface` (including `WhenListed`'s exported fields), `surfaceLayers` and `surfaceContribs`, and writes each with a label through `digester.str`. Values of type `any` go through one small recursive encoder: a type tag and the value for nil, bool, string, each number type the layers hold, slices, plain maps with sorted keys, and ordered maps in their own order. Write each string with its length first, because `digester.str` only separates strings with a zero byte, which a value may contain. Anything else returns "no record". A `regexp` is written as its `String()`. It also returns "no record" when a host-only contribution field is set, when `captureOnly` is set, or when `renderTarget` and `sharedRenderTarget` give this surface different `SurfacePath` or `last_render` paths. Use reflection in a test to compare the field counts of the three structs with the number the function names, so a new field fails the test until it is added.
    5. **Pass state and the gate.** `ConfigurePackSurfaces` reads the record file once into a pass state on `Env`, and after the loop drops records of surfaces no pack plans, writes the file once if it changed, and clears the state. With no pass state there is no gate, which leaves the host render and `ConfigurePackByName` as they are. In `renderPlannedSurface`, one wrapper replaces the `writeSurfaceThrough` call and stays after `captureFromSessionHomes`:
       - compute the fingerprint; with no fingerprint, call the writer and store nothing;
       - on a match, `replayLines`, note the hit, and return a zero `surfaceWrite`;
       - otherwise call the writer between `startCapture` and `stop`, which still prints the lines, then read the file state again. No writer prints through `warnOnce`, so a captured list is never short because another surface printed the line first; keep it that way;
       - store when the error is nil, the `surfaceWrite` is zero, and the state is the one read before the write; otherwise delete this surface's old record.
    6. **Tests through `ConfigurePackSurfaces`.** Start from `jailAdoptionHome` and `archiveJailPack`, and give the pack one surface of each mode.
  - The gate has one path for all three modes, so `computed`, `rmw` and `stateful` need no separate gates. Write the tests for `computed` first, then add rows for the other two.
  - Tests to write in step 6:
    - For each mode, count writer calls over three boots: the first writes, the second writes and stores, the third skips. Removing the gate's call site must fail this test.
    - A table that changes one input at a time and expects a render: a declaration field, host bytes, the computed layer, another pack's overlay, the build stamp, the surface file's content, and each side file changed, removed or given another mode. The mode rows cover a permission bit and one of setuid, setgid or sticky.
    - A corrupt record file renders normally. A symlinked or unreadable file, and a write that failed, was refused or changed a file, store nothing.
    - A hit replays the recorded warnings and notes, and the derive, its notices, pack hooks, session capture, reconciliation and model-reference reports still run.
    - On the boot after a hit, an agent's edit to a `stateful` surface is captured and an edited managed key is restored.
    - A hit, and the write that stored its record, leave `capture.log` unchanged.
    - A render into a session's own home neither reads nor stores a record.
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
- **Keeper wait, container stop and config capture (`CBT-D14`, `CBT-D15`, `CBT-D16`):** three independent changes. Each is its own part of the split request, with its own tests and its own landing, in any order. None of the files below is on the `.github/CODEOWNERS` list at `2de46b656`.
  - `CBT-D14`: `internal/cli/run/keeperexit.go` (`keeperWaiter`, `newKeeperWaiter`, `pause`), the per-platform files beside it (`keeperexit_linux.go`, `keeperexit_darwin.go`, `keeperexit_other.go`, whose shape the log watch copies), `internal/cli/run/keeperstate.go` (`waitForKeeper`), and `internal/cli/run/keeperspawn.go` (`streamKeeperTeardown`, which reads the MCP outcome).
    - Linux: inotify from `golang.org/x/sys/unix` with `IN_MODIFY`, polled beside a cancel pipe as `watchProcessExit` does. macOS: `EVFILT_VNODE` with `NOTE_WRITE` and `NOTE_EXTEND`, with the same `EVFILT_USER` cancel. Send on a one-slot channel without blocking.
    - Only a wait with a line callback arms the log watch.
    - `TestWaitForKeeperStreamsLinesWhileTheExitWatchIsArmed` in `keeperexit_test.go` sets `keeperPoll` to 1 ms to get its lines. Drive it with a fake log watch and an hour-long `keeperPoll`, and keep a case with no log watch that polls.
  - `CBT-D15`: `internal/cli/run/keeper.go` (`run`, `watchContainer`, `endJail`) and `internal/cli/run/keepervanish.go` (`explainUnrecordedEnd`). `run` holds the channel in a local variable, so it becomes a field of `keeper`. A test that builds a `keeper` by hand leaves it nil, which means stop as today.
  - `CBT-D16`: `internal/cli/configcapture.go` (`captureOnTerminateIn`) and `internal/cli/configdiff.go` (`captureLocation`, `captureSurfaceAt`). `captureSurfaceAt` also serves `yolo config capture`, so the skip needs a field that only the teardown sets.

## Traps to verify before building

- **Boot-table golden pins:** `TestTheContainerBootRunsItsStepsInOrder`, `TestTheMacosUserBootRunsItsStepsInOrder`, and `TestTheContainerPerfLogKeepsItsLabels` in `internal/entrypoint/bootsteps_test.go` assert exact canonical slices from `bootSteps()`. Keep `bootSteps()` in canonical order and drive parallelism from step metadata.
- **No symlink guessing & inode preservation:** Every file-change check (`WriteInPlaceIfChanged`, `syncAnchorDir`, `bootcache.go`) must use `os.Lstat`, reject symlinks as non-matching regular files, and write through `WriteInPlace` (never temp+rename onto bind-mounted files).
- **Tamper-proof in-jail cache:** `<wsState>/yolo-bin` is agent-writable inside the jail. `bootcache.go` must verify output file `Lstat` + permissions + SHA-256 + absence of unexpected files on every hit, and must exclude `.boot-cache.json` from `syncAnchorDir` pruning and launcher directory scans.
- **Unkept-jail and orphan-reap safety:** `stopLoopholesWithProbe` must keep taking the non-blocking workspace relaunch lock (`locks/<cname>.lock`), and non-keeper callers must still run `probeExistingContainer` (`TestReapingAnOrphanKeepsTheDirOfARelaunch`).
- **Event-driven tests only:** Use barriers, channels, and fakes — zero sleeps or elapsed-time bounds (`AGENTS.md#testing`).
