---
title: "Cache the image copier store path and move container housekeeping past jail readiness: completion hand-off"
date: 2026-12-21
status: accepted
stage: DECIDED
planning-actions: none
next: "Complete — CH-D1–CH-D4 are unit-verified at bac169ad3d65 and graduated in docs/design/copier-cache-and-housekeeping-handoff.md by the design seat; nothing remains to edit in ch3"
depends-on:
  - copier-cache-and-housekeeping-handoff.md
tags: [plan, image, nix, startup-perf, housekeeping, podman]
summary: "Tree-grounded completion hand-off for the flake-hashed image-copier store-path cache and the post-readiness asynchronous container housekeeping slot."
---

# Cache the image copier store path and move container housekeeping past jail readiness: completion hand-off

**Written against:** `7adee74607239a133fab103d16252e6e085ffa54`, 2026-12-21. Planning only; no runtime changed by this document. **Design:** [copier-cache-and-housekeeping-handoff.md](copier-cache-and-housekeeping-handoff.md) (`CH-D1`–`CH-D4`).

Precedence: the settled design wins on behavior; the tree wins on cosmetic and source-present facts; this plan is the first thing to become wrong. Do not reopen `CH-D1`–`CH-D4`, add a fallback copier transport, or introduce a Nix subprocess on a cache hit. A missing named seam is a `definition` obstacle, and a failing reproduction that predates the candidate is reported as a `trunk` obstacle rather than folded into this hand-off.

## Built-source ledger at this tree

Both halves are source-built at the plan's base. The implementation commits are ancestors of this tree, so the remaining work is verification and design graduation, not a second implementation.

| Decision | Source present at this tree | Verification limit |
| :--- | :--- | :--- |
| `CH-D1` | `internal/image/copiercache.go` hashes `flake.nix`, `flake.lock`, and the mapped host Nix system; the key helpers cover supported systems and fall through on missing/unsupported inputs. | Targeted `ch1` unit run passed at `bac169ad3d65` (Task `ch1`'s `Verify` command, 7 named `./internal/image` tests, `ok`, `0.271s`). |
| `CH-D2` | `copierCachePath`, `cachedImageCopier`, `writeCopierCache`, and `BuildImageCopier` provide the cache record, executable-binary validation, atomic best-effort write, and rebuild-on-miss path. | Covered by the same `bac169ad3d65` `ch1` targeted unit run (`ok`, `0.271s`); unit-seam evidence only. |
| `CH-D3` | `ensureCopierOutLink` repairs the durable out-link on a hit, and `BuildImageCopier` calls `rootOutLink` for both hits and successful misses. | Covered by the same `bac169ad3d65` `ch1` targeted unit run (`ok`, `0.271s`); root registration is pinned by injected seams, not by a real Nix GC or real host-root witness. |
| `CH-D4` | `internal/cli/run/run.go` starts `housekeepingSlots.Go(...)` only after `kp.relay` returns `ready == true` and before `runArmedSession`; `housekeepingslot_test.go` pins the readiness/nonblocking handoff. | Targeted `ch2` unit run passed at `bac169ad3d65` (Task `ch2`'s `Verify` command, 10 named `./internal/cli/run` tests, `ok`, `1.774s`); Linux unit/AST-pin evidence only, not a real Podman storage-lock contention benchmark or native macOS backend witness. |

Commits named by the accepted design and the later tree agree: `07e503a43` owns `CH-D4`, and `0062d681c` owns the `CH-D1`–`CH-D3` source slice. Fresh targeted unit runs at `bac169ad3d65` using the exact `Verify` commands under Tasks `ch1` and `ch2` below (`ch1`: 7 named `./internal/image` tests `ok` in `0.271s`; `ch2`: 10 named `./internal/cli/run` tests `ok` in `1.774s`; zero failures, no code changes) verified both slices at the unit/AST-pin level without exercising real-host Nix GC, native Podman storage-lock contention, or native macOS backends. The design seat has graduated [copier-cache-and-housekeeping-handoff.md](copier-cache-and-housekeeping-handoff.md) directly to reflect these verified status facts.

## Map

| Path | Relevant ownership |
| :--- | :--- |
| `internal/image/copiercache.go` | Pure-Go cache key, record path, hit validation, atomic best-effort write, and best-effort out-link repair. |
| `internal/image/copiercache_test.go` | Key sensitivity/determinism, unsupported and missing inputs, record location, atomic overwrite, and executable-store-path rejection. |
| `internal/image/layercopy.go` | The production `BuildImageCopier` caller: hit refreshes the out-link/root, miss runs the existing Nix build and records the result. |
| `internal/image/layercopy_test.go` | Caller-driven cache-hit/no-Nix, invalid/stale rebuild, cache overwrite, root renewal, and unwritable-cache behavior. |
| `internal/image/autoload.go` | Existing `BuildCopier` and `RootCopier` seams; the cache remains inside `BuildImageCopier`, not in `resolveCopier`. |
| `internal/cli/run/run.go` | Post-`ready` launch handoff that starts the asynchronous housekeeping slot. |
| `internal/cli/run/housekeepingslot_test.go` | No slot before `OnJailReady`, and a paused slot neither blocks `runArmedSession` nor launch return. |
| `docs/design/copier-cache-and-housekeeping-handoff.md` | Frontmatter/status, the `CH-D1`–`CH-D4` `Built` ledger, and Section 5 queue hand-off graduated by the design seat to match the verified tree. |

## Reuse, invariants, and fences

- Keep the cache in `BuildImageCopier`. The existing `AutoLoadOptions.BuildCopier` seam must continue to intercept copier resolution; caching in `resolveCopier` would bypass tests and other direct callers.
- The key is a pure-Go operation over raw `flake.nix` bytes, raw `flake.lock` bytes, and a supported host Nix system. Do not replace it with `nix eval`, and do not key by lockfile or checkout path alone.
- A hit performs only file reads/stat and symlink/root-maintenance work. The recorded copier must be an executable regular file below the required `/nix/store/` prefix. A missing, stale, malformed, relative, or non-executable entry is a miss and takes the existing fatal-on-Nix-failure path.
- Cache metadata is disposable. A directory-creation, temp-file, write, or rename failure must never fail image delivery after the Nix build succeeds.
- Preserve both forms of GC protection: repair `ImageCopierOutLink(repoRoot)` on a hit and call `rootOutLink(outLink, storePath)` on hits as well as misses. Do not add a second root directory or a Nix subprocess to the hit path.
- Keep `recordCurrentImage` ordering unchanged: loading the image, recording retention evidence, then reaping in housekeeping. Do not move or duplicate `startMacosUserHousekeeping` onto the container readiness path.
- Housekeeping remains asynchronous and owned by the launcher process. It must not run on `!ready`, run synchronously on the session thread, or start inside the keeper's `running` callback.
- Tests must remain event/channel driven. Do not replace readiness boundaries with sleeps or elapsed-time assumptions. Preserve caller-driven assertions that fail if the production call site disappears.
- Temp fixtures must follow repository TMPDIR hygiene (`t.TempDir` / `testtmp` helpers and `EvalSymlinks` where relevant), and verification must not mutate a real Nix store or Podman store.

## Decision-to-task traceability

| Decision | Verification task | Required evidence |
| :--- | :--- | :--- |
| `CH-D1` | `ch1` | Key changes under all three input changes; unavailable input returns an empty key and exercises the miss path. |
| `CH-D2` | `ch1` | Valid hit is subprocess-free; invalid/stale entry rebuilds; successful miss atomically overwrites the record; cache-write failure remains non-fatal. |
| `CH-D3` | `ch1` | Hit repairs the durable out-link and renews `rootOutLink` with the exact recorded store path. |
| `CH-D4` | `ch2` | Readiness precedes slot entry; blocked cleanup does not block the session; failed readiness starts no slot. |

`ch3` is deliberately downstream of both verification tasks. Documentation must not label a decision `Built` merely because source is present: it needs the named fresh test evidence, and the graduation must distinguish that unit evidence from a real host's Nix-GC or Podman behavior.

## Tasks

### Task ch1: Verify the landed image-copier cache against CH-D1 through CH-D3

- **After:** none
- **Seat:** verify
- **Waits on questions:** none
- **Scope:** Read-only verification of `internal/image/copiercache.go`, `internal/image/copiercache_test.go`, `internal/image/layercopy.go`, `internal/image/layercopy_test.go`, and the `BuildCopier`/`RootCopier` seams in `internal/image/autoload.go`.
- **Verify:** `go test -short -timeout 120s ./internal/image -run 'TestCopierCacheKeySensitivityAndInputs|TestCopierCacheKeyReturnsEmptyOnMissingOrUnsupportedInputs|TestCopierCacheRecordPathAndAtomicWrite|TestIsValidCopierStorePathRejectsNonStorePrefix|TestBuildImageCopierCacheHitSkipsNixAndRefreshesOutLinkAndRootCopier|TestBuildImageCopierFallsBackToNixOnInvalidOrStaleCache|TestBuildImageCopierSurvivesUnwritableCacheDirOnMiss'`
- **Criteria:**
  - **c1:** Changing `flake.nix`, `flake.lock`, or the supported host Nix system changes the deterministic 64-character lowercase-hex key; missing flake files, an empty root, or an unsupported system yield an empty key.
  - **c2:** Cache records live at `paths.BuildDir()/image-copiers/<key>` and use a same-directory temp file plus rename; a best-effort write failure does not fail a successful copier build.
  - **c3:** A valid hit skips Nix, returns `ImageCopierBinary(storePath)`, repairs `ImageCopierOutLink(repoRoot)`, and calls `rootOutLink`; invalid, stale, relative, non-store, non-regular, or non-executable entries invoke the existing build path and are replaced after a successful build.
  - **c4:** No subprocess is used for keying or hit validation, and a failed Nix build still returns the existing fatal copier result with no fallback image-delivery transport.

- **Disposition if green:** No code change is scheduled for CH-D1–CH-D3; record the exact command, selected test set, result, and base SHA as verification evidence for `ch3`.
- **Disposition if red:** Stop this hand-off at the named failing case. Diagnose whether the source or tree contract is wrong before proposing code; never silently weaken the criterion to match the failure.

### Task ch2: Verify the landed post-readiness housekeeping handoff against CH-D4

- **After:** none
- **Seat:** verify
- **Waits on questions:** none
- **Scope:** Read-only verification of `internal/cli/run/run.go`, `internal/cli/run/housekeepingslot_test.go`, `internal/cli/run/housekeeping.go`, and the existing current-image/housekeeping ordering tests.
- **Verify:** `go test -short -timeout 120s ./internal/cli/run -run 'TestHousekeepingSlotDoesNotBlockLaunchReadiness|TestNoLaunchTestOutlivesItsHousekeepingSlot|TestRunContainerReapsImagesAfterTheLoad|TestReapRunsInTheSlotNotBeforeTheContainer|TestRunContainerRecordsTheCurrentImageBetweenTheLoadAndTheReap|TestRecordCurrentImageMakesThisLaunchsImageTheRetentionEvidence|TestRecordCurrentImageRecordsNothingForADegradedLaunch|TestRecordCurrentImageSurvivesAnUnwritablePointerDir|TestRecordCurrentImageTakesTheHousekeepingLock|TestRecordCurrentImageNeedsNoLockInJail'`
- **Criteria:**
  - **c1:** `housekeepingSlots.Go(...)` starts only after `kp.relay` returned `ready == true`, after `OnJailReady`, and immediately before the first `runArmedSession`; a refused or failed boot starts no container housekeeping slot.
  - **c2:** A blocked housekeeping body does not block the session or launch return, and launcher tests wait for the slot so it cannot leak work into a later test's `HOME`.
  - **c3:** The existing image-load → `recordCurrentImage` → housekeeping ordering remains intact, and `startMacosUserHousekeeping` remains on its independent native path.
  - **c4:** No fixed delay, synchronous cleanup, or keeper-owned housekeeping process is introduced.

- **Disposition if green:** No code change is scheduled for CH-D4; record the exact command, selected test set, result, and base SHA as verification evidence for `ch3`.
- **Disposition if red:** Stop at the named failing readiness or ordering case and classify unrelated base failures separately; do not move housekeeping to the keeper or add timing sleeps as a workaround.

### Task ch3: Graduate the accepted design's build status after fresh evidence

- **After:** ch1, ch2
- **Seat:** design
- **Waits on questions:** none
- **Scope:** `docs/design/copier-cache-and-housekeeping-handoff.md` only, plus documentation-local link/status checks. Assigned to the `design` seat (`.tillr.toml` default `work-then-judge@v1`) because only the designer may edit design documents under `docs/design/`. Because the queued item remained on a `docs`-seat session that cannot edit `docs/design/`, the design seat has already applied the `c1`–`c4` graduation edits directly to `docs/design/copier-cache-and-housekeeping-handoff.md`. Do not alter the four decisions, implementation code, `flake.nix`, `imageIdentity`, or `CHANGELOG.md`.
- **Verify:** `uvx vantage-check docs/design/copier-cache-and-housekeeping-handoff.md docs/design/copier-cache-and-housekeeping-handoff-plan.md`, `git status --short`, and confirm every criterion `c1`–`c4` holds in `docs/design/copier-cache-and-housekeeping-handoff.md`. Do not edit `docs/design/` from a `docs`-seat run and do not re-run Go test suites; the fresh `ch1` and `ch2` targeted unit runs are already recorded at `bac169ad3d65` in `## Built-source ledger at this tree` above (`ch1`: 7 named `./internal/image` tests `ok` in `0.271s`; `ch2`: 10 named `./internal/cli/run` tests `ok` in `1.774s`).
- **Criteria:**
  - **c1:** Frontmatter `next` no longer instructs the reader to implement already-landed CH-D1–CH-D3, and the status paragraph describes both the cache and housekeeping handoff as source-built on the verified tree.
  - **c2:** The CH-D1–CH-D4 Decision Ledger `Built` rows are truthful, and the Section 5 queue hand-off is marked complete or retired rather than re-dispatching the same landed work.
  - **c3:** The graduation names the fresh targeted verification from `ch1` and `ch2` (recorded at `bac169ad3d65` in `## Built-source ledger at this tree`); it does not claim a real-host Nix-GC or Podman lock-contention witness that the unit tests did not provide.
  - **c4:** The design remains `status: accepted`, and CH-D1–CH-D4 behavior, non-goals, rejected alternatives, and the existing source references remain unchanged except for verified status facts.
- **Disposition when nothing is to change:** When `docs/design/copier-cache-and-housekeeping-handoff.md` already satisfies `c1`–`c4` on trunk and `uvx vantage-check docs/design/copier-cache-and-housekeeping-handoff.md docs/design/copier-cache-and-housekeeping-handoff-plan.md` passes with a clean worktree, **nothing is to change**: close this item with those verification commands and results and no commit (do not edit `docs/design/` from a `docs`-seat run).

## Completion proof

The hand-off is complete only when all of the following are distinct in the report:

1. the exact targeted image-cache test command and result;
2. the exact targeted housekeeping/readiness test command and result;
3. the documentation diff that reconciles the accepted design with those source and verification facts; and
4. a statement that no real Nix-GC, native Podman contention, or native macOS backend behavior was inferred from unit tests.
