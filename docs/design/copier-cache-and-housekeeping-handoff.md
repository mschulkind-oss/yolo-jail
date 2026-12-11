---
title: "Cache the image copier store path and move container housekeeping past jail readiness"
date: 2026-12-11
status: accepted
stage: DECIDED
next: "Implement CH-D1 through CH-D3 in internal/image and CH-D4 in internal/cli/run"
tags: [image, nix, startup-perf, housekeeping, podman]
summary: "Settled design for caching the resolved .#imageCopier Nix store path by flake and host-system hash in internal/image, and moving the container housekeeping slot past jail readiness in internal/cli/run so it stops contending with container.create for Podman's storage lock."
vantage:
  status-chip: true
---

# Cache the image copier store path and move container housekeeping past jail readiness

**Status:** 2026-12-11. Nothing built yet. Evidence verified against `415c946bf`.

> **In short.** Every container image delivery currently re-evaluates `flake.nix` via `nix build .#imageCopier` even when the copier store path is already realized, and the container housekeeping slot starts on `frameRunning` while `container.create` still holds Podman's storage lock. Caching the copier's Nix store path by flake-and-system hash eliminates redundant Nix evaluations on warm deliveries, and starting the housekeeping goroutine after `frameReady` removes storage-lock contention from container startup.

**Why it matters.** Host performance logs (`Sessions 13–28`) show `image.copier_build` burning `2.2–5.4s` on every image copy and `housekeeping.slot` colliding with `container.create` for Podman's storage lock (`0.6–1.3s` typical, `11.9s` under contention).

**The shape.** A content-hashed store-path cache under `paths.BuildDir()` for the **image copier** (the Nix-built `skopeo` carrying `nix2container`'s `nix:` source transport), plus moving the **housekeeping slot** (the asynchronous post-launch cleanup pass in the launcher) past the **keeper** ([`jail-keeper.md`](../reference/jail-keeper.md), `yolo internal daemon jail-keeper`) readiness handoff.

**Cost.** One small metadata file per unique flake-and-system hash under `paths.BuildDir()/image-copiers/`. Refused boots no longer run housekeeping; no image format, CLI flag, or `flake.nix` change is required.

**Start at [§2](#2-design-decisions)** — the four decisions (`CH-D1`–`CH-D4`). Everything else follows from them.

**Needs your ruling:** None. `CH-D1`–`CH-D4` are designer decisions grounded in the saved request ([`item-idea-8d12ce8c9b.txt`](../intake/item-idea-8d12ce8c9b.txt)) and existing caching and lifecycle invariants; the owner may overturn any of them.

**Reads with:** [`image-staging-vs-baking.md`](../reference/image-staging-vs-baking.md) (how `.#imageCopier` delivers OCI layers with no fallback transport), [`in-jail-nix-roots.md`](../reference/in-jail-nix-roots.md) (translated Nix GC roots for in-jail builds), [`jail-keeper.md`](../reference/jail-keeper.md) (how the keeper relays `frameRunning` and `frameReady`), and [`perf-logging.md`](../reference/perf-logging.md) (host perf spans including `image.copier_build`, `container.create`, and `housekeeping.slot`).

---

## 1. Problem and current state

Two independent startup bottlenecks appear in host performance traces:

1. **Redundant Nix evaluation in `image.copier_build`.** Whenever `AutoLoadImage` in [`autoload.go`](../../internal/image/autoload.go) needs to deliver an image into the container runtime, `(*AutoLoadOptions).resolveCopier` invokes `BuildImageCopier` in [`layercopy.go`](../../internal/image/layercopy.go), which unconditionally runs `nix build .#imageCopier --out-link <outLink>`. Even when `packages.imageCopier` (`n2cAll.skopeo-nix2container` in [`flake.nix`](../../flake.nix)) is already realized in `/nix/store`, Nix re-evaluates the flake on every delivery (`2.2–5.4s`).
2. **Housekeeping contention during `container.create`.** In [`run.go`](../../internal/cli/run/run.go), `(*Options).runContainer` starts `housekeepingSlots.Go(...)` inside `kp.relay`'s `running` callback, which fires as soon as `(*keeper).awaitRunning` in [`keeper.go`](../../internal/cli/run/keeper.go) observes the container in `podman ps`. At that moment `container.create` (`k.createSpan`) has not ended yet and container boot is still in flight. The housekeeping goroutine immediately runs `podman ps -a`, `podman images`, and `podman rmi` via `(*Options).runHousekeeping` in [`housekeeping.go`](../../internal/cli/run/housekeeping.go), contending directly with container creation and first-session startup for Podman's storage lock.

---

## 2. Design decisions

All four decisions below are designer decisions derived from the saved request and standing repository invariants, reversible by the owner.

### 2.1 Pure-Go flake-and-system cache key (`CH-D1`)

Compute the copier cache key in pure Go with zero Nix subprocesses from three inputs:

- the raw bytes of `flake.nix` in `repoRoot`,
- the raw bytes of `flake.lock` in `repoRoot`, and
- the host Nix system string mapped from `runtime.GOOS` and `runtime.GOARCH` (`x86_64-linux`, `aarch64-linux`, `x86_64-darwin`, `aarch64-darwin`), because `packages.imageCopier` builds for the host system (`import nix2container { inherit pkgs; }` in [`flake.nix`](../../flake.nix)).

Hash the canonical framing of those three inputs (for example, the hex SHA-256 of `flake.nix`, the hex SHA-256 of `flake.lock`, and the host Nix system marshaled as a JSON string array) with SHA-256 and hex-encode the digest. If `repoRoot` is empty, either flake file cannot be read, or the host OS/architecture has no supported Nix system mapping, return an empty key and fall straight through to `nix build .#imageCopier`.

**Rejected alternatives:**

- *Running `nix eval` to derive a copier identity hash.* Invoking `nix eval` re-pays the flake evaluation latency (`2.2–5.4s`) that this cache exists to remove.
- *Keying only by `flake.lock`.* Changes to how [`flake.nix`](../../flake.nix) wires `packages.imageCopier` or host `pkgs` overlays would silently serve a stale copier binary.
- *Keying only by `repoRoot` path.* A `flake.lock` update or `flake.nix` edit inside the same checkout would serve an outdated copier.

### 2.2 Atomic store-path cache and fast hit validation (`CH-D2`)

Store resolved copier store paths under `filepath.Join(paths.BuildDir(), "image-copiers", key)`, mirroring `launchRecordPath` in [`launchrecord.go`](../../internal/image/launchrecord.go). Each record contains the single-line Nix store path (`<storePath>\n`), written atomically via `os.CreateTemp` in the same directory followed by `os.Rename`.

On lookup inside `BuildImageCopier` ([`layercopy.go`](../../internal/image/layercopy.go)):

1. Compute the key from [§2.1](#21-pure-go-flake-and-system-cache-key-ch-d1). If empty, skip the cache and run the Nix build.
2. Read the record file. If missing or unreadable, treat as a cache miss.
3. Trim whitespace and validate the recorded `storePath` without spawning a subprocess:
   - `filepath.IsAbs(storePath)` and `strings.HasPrefix(storePath, "/nix/store/")`, and
   - `os.Stat(ImageCopierBinary(storePath))` succeeds and reports a regular file with at least one execute bit (`fi.Mode().IsRegular() && fi.Mode()&0o111 != 0`).
4. On a valid hit, skip `runNixBuild`, refresh GC-root state per [§2.3](#23-gc-root-preservation-and-translated-roots-on-cache-hit-ch-d3), and return `ImageCopierBinary(storePath), nil`.
5. On a miss (absent record, invalid format, or garbage-collected store path), run the existing `runNixBuild` for `.#imageCopier`. When it succeeds, write the cache record best-effort (a write failure never fails the launch) and return `ImageCopierBinary(storePath), tail`.

Nothing changes when the Nix build itself fails: the launch still fails closed with the existing failure report and no fallback delivery transport.

**Rejected alternatives:**

- *Running `nix-store --check-validity` on every cache hit.* `/nix/store` paths are immutable once committed and disappear when collected; `os.Stat` on `ImageCopierBinary(storePath)` proves the binary is present and executable in microseconds with zero subprocess overhead.
- *Failing the launch if the cache record cannot be written.* A read-only or unwritable cache directory degrades only to a future cache miss; it must never block image delivery.
- *Placing the cache in `AutoLoadOptions.resolveCopier` instead of `BuildImageCopier`.* Tests that stub `AutoLoadOptions.BuildCopier` expect the seam to intercept copier resolution directly, while placing the cache in `BuildImageCopier` keeps all existing stubs intact and covers every direct caller.

### 2.3 GC-root preservation and translated roots on cache hit (`CH-D3`)

On a cache hit, `BuildImageCopier` must preserve both host out-link hygiene and in-jail translated-root registration ([NR-D2](../reference/in-jail-nix-roots.md#NR-D2)):

1. Ensure `outLink := ImageCopierOutLink(repoRoot)` points at `storePath`: if `os.Readlink(outLink)` already equals `storePath`, leave it untouched; otherwise create the parent directory and atomically replace `outLink` with a symlink to `storePath` (best-effort, never failing the hit).
2. If `rootOutLink != nil` (`AutoLoadOptions.RootCopier`, wired in-jail to register translated roots), call `rootOutLink(outLink, storePath)` on a cache hit just as on a cache miss, so the jail's translated root renews its 7-day lease ([NR-D4](../reference/in-jail-nix-roots.md#NR-D4)).

`PruneImageCopierLinks` in [`buildstate.go`](../../internal/prune/buildstate.go) continues to own `BUILD_DIR/image-copier-<sha16>` links unchanged.

**Rejected alternatives:**

- *Skipping `rootOutLink` on a cache hit.* In-jail translated roots expire after 7 days ([NR-D4](../reference/in-jail-nix-roots.md#NR-D4)); skipping `rootOutLink` on hits would let an active jail's copier root expire and be garbage-collected on the host, forcing a 2m+ source rebuild of `skopeo`.
- *Creating a second GC-root directory under `BUILD_DIR/image-copiers/`.* `PruneImageCopierLinks` already manages `BUILD_DIR/image-copier-<sha16>` links (keeping the newest and sweeping aged or dangling links); adding a second root directory would duplicate reaper logic and risk leaking uncollected Nix roots.
- *Running `nix-store --add-root` on every host cache hit.* Spawning a Nix subprocess on every hit reintroduces latency when the initial `nix build --out-link` already registered the host GC root, and if `nix-collect-garbage` ever reclaims the store path, the next launch cleanly takes a cache miss and rebuilds.

### 2.4 Start container housekeeping after jail readiness (`CH-D4`)

In `(*Options).runContainer` ([`run.go`](../../internal/cli/run/run.go)):

1. Remove `housekeepingSlots.Go(...)` from `kp.relay`'s `running` callback (`frameRunning`), which fires while `container.create` (`k.createSpan`) and container boot are still in flight.
2. Start `housekeepingSlots.Go(func() { safeRun(func() { o.runHousekeeping(rt, reclaimConsent, cname) }) })` only after `kp.relay` returns `ready == true` (after `(*keeper).endCreateSpan` has closed `container.create` and `o.OnJailReady()` has run), immediately before `runArmedSession(firstExec, arm, o)` in `(*Options).runContainer` ([`run.go`](../../internal/cli/run/run.go)).

Because `housekeepingSlots.Go(...)` remains asynchronous on its own goroutine, it still overlaps the interactive session, never blocks `runArmedSession(firstExec, arm, o)`, dies with the launcher process on exit, and is still waited on by tests via `housekeepingSlots.Wait()`. Refused or failed boots (`!ready`) no longer trigger housekeeping.

`(*Options).recordCurrentImage` ([`currentimage.go`](../../internal/cli/run/currentimage.go)) stays in its existing position after `autoLoadImage` and before `runHousekeeping`, preserving `TestRunContainerReapsImagesAfterTheLoad` ([`autoreapcallsite_test.go`](../../internal/cli/run/autoreapcallsite_test.go)), `TestReapRunsInTheSlotNotBeforeTheContainer` ([`housekeeping_test.go`](../../internal/cli/run/housekeeping_test.go)), `TestRunContainerRecordsTheCurrentImageBetweenTheLoadAndTheReap` ([`currentimagecallsite_test.go`](../../internal/cli/run/currentimagecallsite_test.go)), and all five tests in [`currentimage_test.go`](../../internal/cli/run/currentimage_test.go) (`TestRecordCurrentImageMakesThisLaunchsImageTheRetentionEvidence`, `TestRecordCurrentImageRecordsNothingForADegradedLaunch`, `TestRecordCurrentImageSurvivesAnUnwritablePointerDir`, `TestRecordCurrentImageTakesTheHousekeepingLock`, `TestRecordCurrentImageNeedsNoLockInJail`).

Update `TestHousekeepingSlotDoesNotBlockLaunchReadiness` in [`housekeepingslot_test.go`](../../internal/cli/run/housekeepingslot_test.go) to pin the new handoff contract: `housekeeping.slot` must not start before `o.OnJailReady()` fires, and once started after `ready` a paused slot must not block `runArmedSession(firstExec, arm, o)` or launch return.

**Rejected alternatives:**

- *Moving housekeeping into the keeper (`yolo internal daemon jail-keeper`).* Violates `JL-D10`: the keeper stays minimal and per-jail, while the housekeeping slot belongs to the launcher process and dies with it, restartable by design.
- *Running housekeeping synchronously after `runArmedSession(firstExec, arm, o)` returns.* A housekeeping pass can take tens of seconds or minutes (measured `62s`–`116s` on real hosts) and would stall the user's shell prompt after the agent exits.
- *Adding a fixed sleep delay inside the `running` callback.* Fixed sleeps are fragile and violate the event-driven rule; `frameReady` is the exact event proving `container.create` and container boot have handed off.
- *Changing `(*Options).startMacosUserHousekeeping`.* The `macos-user` setup runs no container runtime and has no `container.create` or Podman storage lock; its slot already skips all container-runtime classes.

---

## 3. Non-goals and forbidden behavior

- **Do not add a fallback image-delivery transport.** A failed copier build on a cache miss remains fatal (`image-staging-vs-baking.md`).
- **Do not invoke `nix` on a copier cache hit.** Key computation and store-path validation must remain pure Go plus `os.Stat`.
- **Do not change `flake.nix` or `imageIdentity`.** Both changes live purely in Go under `internal/image` and `internal/cli/run`.
- **Do not run housekeeping synchronously on the launch thread or after session exit.** It must remain asynchronous on `housekeepingSlots.Go(...)`.
- **Do not alter `(*Options).recordCurrentImage` or `(*Options).startMacosUserHousekeeping`.** Retention pointer ordering and macOS non-VM housekeeping stay intact.

---

## 4. Decision Ledger

All `CH-D*` rows below are **designer's decisions** grounded in the saved request ([`item-idea-8d12ce8c9b.txt`](../intake/item-idea-8d12ce8c9b.txt)) and standing repository invariants; none is an owner ruling, and the owner may overturn any of them.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="CH-D1"></a>`CH-D1` | **Designer's decision (reversible by owner):** Key the image copier store-path cache in pure Go by SHA-256 over `flake.nix` bytes, `flake.lock` bytes, and the host Nix system (`x86_64-linux`, `aarch64-linux`, `x86_64-darwin`, `aarch64-darwin`); fall through to `nix build` on missing files or unsupported system. | 2026-12-11 | [§2.1](#21-pure-go-flake-and-system-cache-key-ch-d1) | No |
| <a id="CH-D2"></a>`CH-D2` | **Designer's decision (reversible by owner):** Persist copier store paths atomically under `paths.BuildDir()/image-copiers/<key>`, validate hits via `/nix/store/` absolute prefix and executable regular file `os.Stat` on `ImageCopierBinary(storePath)` with zero subprocesses, and write cache entries best-effort after a miss build succeeds. | 2026-12-11 | [§2.2](#22-atomic-store-path-cache-and-fast-hit-validation-ch-d2) | No |
| <a id="CH-D3"></a>`CH-D3` | **Designer's decision (reversible by owner):** On a cache hit, ensure `ImageCopierOutLink(repoRoot)` points at the cached store path and still invoke `rootOutLink` (`RootCopier`) so in-jail translated roots renew their lease under [NR-D2](../reference/in-jail-nix-roots.md#NR-D2). | 2026-12-11 | [§2.3](#23-gc-root-preservation-and-translated-roots-on-cache-hit-ch-d3) | No |
| <a id="CH-D4"></a>`CH-D4` | **Designer's decision (reversible by owner):** Move `housekeepingSlots.Go(...)` out of `kp.relay`'s `running` callback to after `kp.relay` returns `ready == true`, immediately before `runArmedSession(firstExec, arm, o)` in `(*Options).runContainer`, keeping housekeeping asynchronous and leaving `recordCurrentImage` and `startMacosUserHousekeeping` unchanged. | 2026-12-11 | [§2.4](#24-start-container-housekeeping-after-jail-readiness-ch-d4) | No |

---

## 5. Queue hand-off

### Add flake-hashed store-path cache for the image copier

Every container image copy currently runs a Nix build for the image copier even when the copier binary is already realized in the Nix store. Because Nix re-evaluates the flake on each invocation, every image delivery pays several seconds of avoidable evaluation latency. Caching the resolved copier store path by the flake files and host system lets warm deliveries reuse the verified binary directly in microseconds while falling back cleanly to a full Nix build on any miss or garbage-collected store path.

- **Outcomes:**
  - Compute the copier cache key in pure Go from the flake definition, lockfile, and host system with no Nix subprocesses.
  - Reuse a verified cached copier binary on warm image deliveries, and rebuild and record the path atomically on any cache miss.
  - Preserve the copier out-link and renew in-jail translated Nix roots on cache hits so garbage collection does not reclaim active copiers.
- **Agent Details:**
  - **Ref:** [`docs/design/copier-cache-and-housekeeping-handoff.md`](copier-cache-and-housekeeping-handoff.md) (`CH-D1`–`CH-D3`).
  - **Where:** `internal/image/copiercache.go` (new), `internal/image/copiercache_test.go` (new), `internal/image/layercopy.go`, `internal/image/layercopy_test.go`. This item is code-only and does not edit `docs/design/copier-cache-and-housekeeping-handoff.md`; frontmatter `next:`, `**Status:**`, Section 1 item 1, the Section 4 `Built` rows (`No` for `CH-D1`–`CH-D3`), and the `(new)` markers here remain pre-landing on the branch and update after landing on trunk.
  - **Verify:** `go test -short -timeout 120s ./internal/image`; assert cache key changes on `flake.nix`, `flake.lock`, or host system change; assert empty key on missing flake files; assert hit skips `nix` subprocess and returns `ImageCopierBinary(storePath)`; assert stale/non-`/nix/store/`/non-executable entry triggers miss rebuild and atomic overwrite; assert hit refreshes `ImageCopierOutLink(repoRoot)` and invokes `rootOutLink` (`RootCopier`); assert unwritable cache dir does not fail delivery.

<!-- tillr: item id="item-build-copier-store-path-cache" seat="build" paths="internal/image/copiercache.go,internal/image/copiercache_test.go,internal/image/layercopy.go,internal/image/layercopy_test.go" from="item-idea-8d12ce8c9b" prose="2" -->

- **c1:** `internal/image/copiercache.go` computes a SHA-256 hex cache key from `flake.nix` bytes, `flake.lock` bytes, and the host Nix system (`x86_64-linux`, `aarch64-linux`, `x86_64-darwin`, `aarch64-darwin`) with zero subprocesses, returning `""` when `repoRoot` is empty, either file is unreadable, or the host system is unsupported (`CH-D1`).
- **c2:** Cache records live at `filepath.Join(paths.BuildDir(), "image-copiers", key)` and are written atomically (`os.CreateTemp` + `os.Rename`) on successful miss builds; write failures never fail `BuildImageCopier` (`CH-D2`).
- **c3:** `BuildImageCopier` in `internal/image/layercopy.go` checks the cache before calling `runNixBuild`, accepting a hit only when the trimmed path is absolute under `/nix/store/` and `os.Stat(ImageCopierBinary(storePath))` confirms an executable regular file; any miss or invalid entry falls through cleanly to `runNixBuild` (`CH-D2`).
- **c4:** On a cache hit, `BuildImageCopier` ensures `ImageCopierOutLink(repoRoot)` points at `storePath` and calls `rootOutLink(outLink, storePath)` when `rootOutLink != nil`, renewing in-jail translated roots (`CH-D3`).
- **c5:** `internal/image/copiercache_test.go` and `internal/image/layercopy_test.go` cover key sensitivity, missing flake files, cache hit without invoking `nix`, stale/invalid/non-executable cache fallback, atomic write and unwritable-dir resilience, out-link refresh, and `RootCopier` invocation on hit, passing `go test -short -timeout 120s ./internal/image` (`CH-D1`–`CH-D3`).

### Move container housekeeping slot after jail readiness

The container launcher currently starts its background housekeeping pass as soon as the runtime reports the container exists, while container creation and boot provisioning are still running. Because housekeeping immediately queries and prunes container images, it competes with container startup for Podman's storage lock and can stall launches for over ten seconds under contention. Starting the housekeeping goroutine only after the keeper signals jail readiness eliminates that lock contention during startup while keeping cleanup asynchronous during the session.

- **Outcomes:**
  - Delay the container housekeeping goroutine until jail readiness completes so it never competes with container creation for Podman's storage lock.
  - Avoid starting housekeeping on refused or failed container boots while keeping the pass asynchronous once the session starts.
  - Preserve current-image retention pointer ordering and macOS non-VM housekeeping behavior unchanged.
- **Agent Details:**
  - **Ref:** [`docs/design/copier-cache-and-housekeeping-handoff.md`](copier-cache-and-housekeeping-handoff.md) (`CH-D4`).
  - **Where:** `internal/cli/run/run.go`, `internal/cli/run/housekeepingslot_test.go`. This item is code-only and does not edit `docs/design/copier-cache-and-housekeeping-handoff.md`; frontmatter `next:`, `**Status:**`, and the `CH-D4` Decision Ledger `Built` row remain pre-landing (`No`) on the branch and update after landing on trunk.
  - **Verify:** `go test -short -timeout 120s ./internal/cli/run -run 'TestHousekeepingSlotDoesNotBlockLaunchReadiness|TestNoLaunchTestOutlivesItsHousekeepingSlot|TestRunContainerReapsImagesAfterTheLoad|TestReapRunsInTheSlotNotBeforeTheContainer|TestRunContainerRecordsTheCurrentImageBetweenTheLoadAndTheReap|TestRecordCurrentImageMakesThisLaunchsImageTheRetentionEvidence|TestRecordCurrentImageRecordsNothingForADegradedLaunch|TestRecordCurrentImageSurvivesAnUnwritablePointerDir|TestRecordCurrentImageTakesTheHousekeepingLock|TestRecordCurrentImageNeedsNoLockInJail'`.

<!-- tillr: item id="item-build-housekeeping-post-ready-handoff" seat="build" paths="internal/cli/run/run.go,internal/cli/run/housekeepingslot_test.go" from="item-idea-8d12ce8c9b" prose="2" -->

- **c1:** `(*Options).runContainer` in `internal/cli/run/run.go` no longer starts `housekeepingSlots.Go(...)` inside `kp.relay`'s `running` callback (`CH-D4`).
- **c2:** `(*Options).runContainer` in `internal/cli/run/run.go` starts `housekeepingSlots.Go(func() { safeRun(func() { o.runHousekeeping(rt, reclaimConsent, cname) }) })` only after `kp.relay` returns `ready == true` and immediately before `runArmedSession(firstExec, arm, o)`, so refused/failed boots do not start housekeeping (`CH-D4`).
- **c3:** `(*Options).recordCurrentImage` and `(*Options).startMacosUserHousekeeping` remain unchanged, keeping `TestRunContainerReapsImagesAfterTheLoad`, `TestReapRunsInTheSlotNotBeforeTheContainer`, `TestRunContainerRecordsTheCurrentImageBetweenTheLoadAndTheReap`, `TestRecordCurrentImageMakesThisLaunchsImageTheRetentionEvidence`, `TestRecordCurrentImageRecordsNothingForADegradedLaunch`, `TestRecordCurrentImageSurvivesAnUnwritablePointerDir`, `TestRecordCurrentImageTakesTheHousekeepingLock`, and `TestRecordCurrentImageNeedsNoLockInJail` green (`CH-D4`).
- **c4:** `TestHousekeepingSlotDoesNotBlockLaunchReadiness` in `internal/cli/run/housekeepingslot_test.go` verifies both that `housekeeping.slot` does not start before `o.OnJailReady()` fires and that a paused slot after `ready` does not block `runArmedSession(firstExec, arm, o)` or launch return, passing `go test -short -timeout 120s ./internal/cli/run` (`CH-D4`).
