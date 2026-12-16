---
title: "Implementation plan: macos-user staged home-overlay and ctx reclaim and APFS-cloned staging"
date: 2026-12-11
status: accepted
stage: BUILT
planning-actions: none
next: "Delete together with macos-staged-overlay-reclaim.md upon graduation into docs/reference/disk-footprint.md (MSO-D4)"
depends-on:
  - macos-staged-overlay-reclaim.md
tags: [plan, macos, seatbelt, macos-user, disk-footprint, prune]
summary: "Three-task build hand-off implementing liveness-gated PruneStagedHomeOverlays and PruneStagedCtx, wiring them into yolo prune and yolo stores, and staging home-overlay via APFS clonefile(2) with regular-copy fallback."
---

# Implementation plan: macos-user staged home-overlay and ctx reclaim and APFS-cloned staging

**Status:** 2026-12-16 (verified at `3b3442a02`). Tasks t1 (`95a6d3c29`), t2 (`23bedd126`), and t3 (`703f9c3db`) are implemented and unit-tested on trunk. UNMEASURED: live APFS physical-block savings on a macOS host have not been measured post-build. Ready for deletion alongside [`macos-staged-overlay-reclaim.md`](macos-staged-overlay-reclaim.md) when [`MSO-D1`](macos-staged-overlay-reclaim.md#MSO-D1)–[`MSO-D3`](macos-staged-overlay-reclaim.md#MSO-D3) fold into [`docs/reference/disk-footprint.md`](../reference/disk-footprint.md) ([`MSO-D4`](macos-staged-overlay-reclaim.md#MSO-D4)).

**Written against:** `a49bfae298f9ccd04f4c054b186d8f93df1bedf8`, 2026-12-11. Planning only; no runtime code changed by this document. **Design:** [`macos-staged-overlay-reclaim.md`](macos-staged-overlay-reclaim.md) (`MSO-D1`–`MSO-D4`, designer decisions reversible by the owner).

Precedence: the design wins on behavior; the tree wins on cosmetic facts; this plan is advice and is the first thing to be wrong. Stop and report without committing if a test does not fail as predicted, a named file is dirty with someone else's work, a named symbol is gone, a fix needs a file outside the task fence, or a gate fails outside scope.

## Map

| Path | Change |
| :--- | :--- |
| `internal/macosuser/stagedreap.go` | **New** — `PruneStagedHomeOverlays`, `PruneStagedCtx`, and shared `reapStagedDir` helper reusing `PackTreeReap`, `PackTreeReapEntry`, `liveSessionCnames`, `packTreeHolders`, and `removeSealedCommands`. |
| `internal/macosuser/stagedreap_test.go` | **New** — unit tests pinning live session kept, dead entry reclaimed (dry-run and apply), escaped sandbox process kept, unknown/unreadable session records or process table declined, other-UID kept, absent dir not applicable, and `.new` sibling handling. |
| `internal/prune/prunecmd.go` | Add `GuestHomeOverlays` and `GuestCtxDirs` to `prune.Options`; invoke and render both in `prune.Run` (text + JSON categories `"macos_guest_home_overlays"`, `"macos_guest_ctx_dirs"`). |
| `internal/prune/guestpacktrees_test.go` | Extend tests to pin wiring, rendering, decline propagation, and silence when absent for `GuestHomeOverlays` and `GuestCtxDirs`. |
| `internal/cli/commands.go` | Wire `opts.GuestHomeOverlays = guestHomeOverlaySweep` and `opts.GuestCtxDirs = guestCtxSweep` in `pruneOptions` via swappable `pruneStagedHomeOverlays` and `pruneStagedCtx`. |
| `internal/cli/prunepacktrees_test.go` | Extend `TestPruneOptionsWireTheGuestPackTreeSweep` (or add sibling tests) to pin `GuestHomeOverlays` and `GuestCtxDirs` wiring. |
| `internal/cli/stores/inventory.go` | Update `macosUserStateRows` so non-legacy `home-overlay` and `ctx` report `VerdictYolo` and `Reclaimer` naming `macosuser.PruneStagedHomeOverlays` / `macosuser.PruneStagedCtx` with `Trigger: "yolo prune --apply"`. |
| `internal/cli/stores/macosuserrows_test.go` | Update assertions in `TestTheMacosUserSectionListsTheStateDirAndTheHomesStores` (and related macos-user row tests) to pin the new `VerdictYolo` and `Reclaimer` reporting for `home-overlay` and `ctx` while keeping legacy `/var/yolo-jail` as `VerdictHuman`. |
| `internal/macosuser/copytree.go` | **New** — `copyTree(src, dst string) error` walking `src` with `os.Lstat`, recreating dirs and symlinks, and delegating regular files to `cloneOrCopyFile`. |
| `internal/macosuser/copytree_darwin.go` | **New** (`//go:build darwin`) — `cloneOrCopyFile` attempting `unix.Clonefile(src, dst, 0)` + `os.Chmod` with fallback to `copyRegularFile`. |
| `internal/macosuser/copytree_other.go` | **New** (`//go:build !darwin`) — `cloneOrCopyFile` delegating directly to `copyRegularFile`. |
| `internal/macosuser/copytree_test.go` | **New** — unit tests for `copyTree` (nested dirs, regular files, permissions, symlinks preserved without dereferencing, fallback path). |
| `internal/macosuser/copytree_darwin_test.go` | **New** (`//go:build darwin`) — darwin-specific test exercising `cloneOrCopyFile` on a temp dir. |
| `internal/macosuser/macosuser.go`, `internal/macosuser/runplan.go`, `internal/macosuser/orchestrator.go` | Switch home-overlay copy from `/bin/cp -R` in `StageHomeOverlayCommands` to `copyTree` run during the home-overlay staging step, keeping seal, manifest drop, old-tree unseal/remove, atomic `mv -f`, `HomeOverlayStagedCurrent`, and stage timing spans intact. |
| `internal/macosuser/homeoverlayplan_test.go`, `internal/macosuser/overlaycurrent_test.go`, `internal/macosuser/stagetiming_test.go` | Update staging plan/timing assertions for the `copyTree` + post-copy seal/swap split while keeping all existing invariants pinned. |

## Reuse and traps

- **Existing liveness helpers:** `liveSessionCnames`, `packTreeHolders`, `PackTreeReap`, `PackTreeReapEntry`, `reapPackTrees`, `SessionRecordsDir`, and `guestProcessesReal` in `internal/macosuser/packtreeproof.go`.
- **Existing clonefile pattern:** `tryClonePath` in `internal/packstage/clone_darwin.go` (`golang.org/x/sys/unix.Clonefile`).
- **Trap — darwin-only test compilation on Linux:** `GOOS=darwin GOARCH=arm64 go build ./...` does **not** compile `*_darwin_test.go` files. Use `GOOS=darwin GOARCH=arm64 go test -c -o /dev/null ./internal/macosuser` to compile darwin-only test files on Linux.
- **Trap — TMPDIR leak gate:** Run every `go test` under `umask 022 && python3 scripts/tmp-leak-gate.py`.

## Tasks

### Task t1: Add liveness-gated `PruneStagedHomeOverlays` and `PruneStagedCtx` in `internal/macosuser`

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/macosuser/stagedreap.go`, `internal/macosuser/stagedreap_test.go`
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/macosuser -run 'TestPrune|TestReap|TestPackTreeHolders|TestRealDepsWire'`
- **Criteria:**
  - **c1:** `PruneStagedHomeOverlays(mode Mode, apply bool) PackTreeReap` and `PruneStagedCtx(mode Mode, apply bool) PackTreeReap` delegate to `reapStagedDir` sweeping `<stateDir>/home-overlay` and `<stateDir>/ctx` respectively (`MSO-D1`).
  - **c2:** `reapStagedDir` declines (removes nothing, sets `Declined`) when the target dir cannot be read, when `liveSessionCnames` returns `known == false`, or when `procs()` returns an error (`MSO-D1`).
  - **c3:** `reapStagedDir` preserves entries owned by another UID, entries whose `cname` (with trailing `.new` stripped) is in `liveSessionCnames`, and entries for which `packTreeHolders` finds a potential reader; eligible entries are reported on `apply == false` and unsealed+removed on `apply == true` (`MSO-D1`).
  - **c4:** `internal/macosuser/stagedreap_test.go` pins live preserved, dead reclaimed (dry-run + apply), escaped guest kept, unknown runtime/session-record declined, other-UID kept, absent dir not applicable, and `.new` sibling handling; all existing `PrunePackTrees` tests in `internal/macosuser/packtreeproof_test.go` stay green.

### Task t2: Wire staged home-overlay and ctx reclaimers into `yolo prune` and `yolo stores`

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Scope:** `internal/prune/prunecmd.go`, `internal/prune/guestpacktrees_test.go`, `internal/cli/commands.go`, `internal/cli/prunepacktrees_test.go`, `internal/cli/stores/inventory.go`, `internal/cli/stores/macosuserrows_test.go`
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/prune -run 'TestGuest' && umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/cli -run 'TestPruneOptionsWire|TestGuest' && umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/cli/stores -run 'TestTheMacosUser|TestTheLegacyStateDir|TestMacosUser|TestAnUnreadableStagingRoot|TestWithNeitherRoot'`
- **Criteria:**
  - **c1:** `prune.Options` gains `GuestHomeOverlays` and `GuestCtxDirs`; `prune.Run` runs and renders both (text + JSON categories `"macos_guest_home_overlays"` and `"macos_guest_ctx_dirs"`), propagates declines, and accumulates reclaimed bytes into `totalSaved` (`MSO-D2`).
  - **c2:** `pruneOptions` in `internal/cli/commands.go` wires `GuestHomeOverlays` and `GuestCtxDirs` to `macosuser.PruneStagedHomeOverlays` and `macosuser.PruneStagedCtx`, pinned by `internal/cli/prunepacktrees_test.go` (`MSO-D2`).
  - **c3:** `macosUserStateRows` in `internal/cli/stores/inventory.go` reports `VerdictYolo` and `Reclaimer{Func: "macosuser.PruneStagedHomeOverlays" / "macosuser.PruneStagedCtx", Trigger: "yolo prune --apply"}` for non-legacy `home-overlay` and `ctx`, while leaving legacy `/var/yolo-jail` as `VerdictHuman`, pinned by `internal/cli/stores/macosuserrows_test.go` (`MSO-D2`).

### Task t3: Stage `home-overlay` via APFS `clonefile(2)` with regular-copy fallback

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Scope:** `internal/macosuser/copytree.go`, `internal/macosuser/copytree_darwin.go`, `internal/macosuser/copytree_other.go`, `internal/macosuser/copytree_test.go`, `internal/macosuser/copytree_darwin_test.go`, `internal/macosuser/macosuser.go`, `internal/macosuser/runplan.go`, `internal/macosuser/orchestrator.go`, `internal/macosuser/homeoverlayplan_test.go`, `internal/macosuser/overlaycurrent_test.go`, `internal/macosuser/stagetiming_test.go`
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/macosuser -run 'TestRunPlan.*Overlay|TestHomeOverlay|TestAStagedOverlay|TestAnInterruptedRestaging|TestAnOverlayWithoutADigest|TestALaunchStagesTheOverlay|TestTheStageSpans|TestAFailedStageCommand|TestCopyTree' && GOOS=darwin GOARCH=arm64 go test -c -o /dev/null ./internal/macosuser`
- **Criteria:**
  - **c1:** `copyTree` copies nested directories, preserves symlinks without dereferencing, and uses `unix.Clonefile` with transparent `io.Copy` fallback on darwin (`copytree_darwin.go`) and `io.Copy` on non-darwin (`copytree_other.go`) (`MSO-D3`).
  - **c2:** Home-overlay staging runs `copyTree` into `<dst>.new` followed by sealing (`chmod -R a-w,a+rX`), manifest drop, old-tree unseal/remove, and atomic `mv -f <dst>.new <dst>`, while `HomeOverlayStagedCurrent` still skips unchanged overlays and stage timing spans remain intact (`MSO-D3`).
  - **c3:** Unit tests in `copytree_test.go`, `copytree_darwin_test.go`, `homeoverlayplan_test.go`, `overlaycurrent_test.go`, and `stagetiming_test.go` pass on Linux, and `GOOS=darwin GOARCH=arm64 go test -c -o /dev/null ./internal/macosuser` compiles cleanly (`MSO-D3`).
