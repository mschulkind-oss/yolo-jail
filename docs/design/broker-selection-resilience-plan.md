---
title: "Broker selection resilience: build hand-off"
date: 2026-12-09
status: accepted
stage: DECIDED
planning-actions: none
depends-on:
  - broker-selection-resilience.md
next: "Build Tasks bsr1..bsr6 (all unblocked; OQ-BSR1 ruled)"
tags: [plan, broker, approvals, packs, reliability, v0.22]
summary: "Six-task build hand-off for broker selection resilience: bounded retry outside brokerlock + atomic writes (BSR-D1), local-clone fallback alignment with ID-14 (BSR-D2), unrelated unreadable manifest isolation (BSR-D4 / OQ-BSR1), live-broker pre-edit user config fallback (BSR-D5 / OQ-BSR1), exact-cause surfacing in yolo approve and yolo history (BSR-D3), and reference doc updates."
---

# Broker selection resilience: build hand-off

**Written against:** `a75881de433191dc9527678fb5863297d41724a7`, 2026-12-09. Planning only; no runtime changed by this document. **Design:** [broker-selection-resilience.md](broker-selection-resilience.md).
Precedence: the design wins on behavior; the tree wins on cosmetic facts; this plan is advice and is first to be wrong. Never twist code to match an overtaken plan.

All design questions are settled ([`OQ-BSR1`](broker-selection-resilience.md#OQ-BSR1) ruled by the owner on 2026-12-08; [`BSR-D1`](broker-selection-resilience.md#BSR-D1)–[`BSR-D5`](broker-selection-resilience.md#BSR-D5) settled as designer decisions reversible by the owner); all six tasks (`bsr1`–`bsr6`) are unblocked.

## Map

| Path | Change |
| :--- | :--- |
| `internal/config/load.go`, `newreadableconfig.go` | Wrap TOML/JSONC parse failures in `handleParseFailure` with typed `ErrUserConfigSyntax` preserving file label and underlying parse error. |
| `internal/config/authorityretry.go` (new), `internal/config/authorityretry_test.go` (new), `readableallow.go`, `vanishedlocalpack.go`, `snapshot.go` | Pure `isTransientAuthorityReadErr`, bounded retry (`25ms`, `75ms`, `150ms`; injected sleep seam; 0 retries while `brokerlock.Held()`) on broker authority reads, and atomic temp-file + rename audit for yolo-owned config/lockfile writers. |
| `internal/packsrc/workingtree.go`, `internal/config/missingpack.go`, `internal/config/missingpackauthority_test.go` | Relax `skippableMissingPack` for `local`-clone `WorkingTreeFallback` + `missingArtifactKinds` (in-line fetch outside `brokerlock` or `ID-14` skip with loud note) while keeping all `ID-14` guards. |
| `internal/config/missingpack.go`, `readablebrokerselection.go`, `vanishedlocalpack.go`, `internal/cli/approvesources.go`, `internal/config/unrelatedpack_test.go`, `internal/cli/approvevanishedpack_test.go`, `internal/gitbroker/unrelatedpack_test.go` | Add `skippableUnreadablePack` (`BSR-D4` / [`OQ-BSR1`](broker-selection-resilience.md#OQ-BSR1)) to skip unrelated packs with unreadable/invalid present manifests during broker authority reads with loud notes, keeping launches and `yolo check` strictly fail-closed. |
| `internal/config/liveuserfallback.go` (new), `internal/config/liveuserfallback_test.go` (new), `userlayer.go`, `readableallow.go`, `vanishedlocalpack.go`, `internal/brokercore/daemon.go`, `internal/callbroker/daemon.go` | Process-scoped `EnableLiveUserConfigFallback(log io.Writer)` (`BSR-D5` / [`OQ-BSR1`](broker-selection-resilience.md#OQ-BSR1)) opted in only by long-lived broker daemons, holding the in-memory last known-good `(user, sources)` snapshot behind its own `sync.RWMutex` and falling back only on `ErrUserConfigSyntax`. |
| `internal/cli/approvesources.go`, `internal/cli/approve.go`, `internal/brokerhook/brokerhook.go`, `internal/gitbroker/policy.go`, `internal/ghbroker/workingset.go`, `internal/brokerstore/record.go` | Surface exact failing pack or config path and error in `approvalStores()`, embed compact `(cause: ...)` on the final stderr line of `yolo approve` within `FailureLineMax = 240`, and record `authorityErr` in `yolo history`. |
| `docs/reference/git-broker.md`, `docs/design/broker-selection-resilience.md` | Add [`OQ-BSR1`](broker-selection-resilience.md#OQ-BSR1) amendment note to `ID-14`, verify symbols against HEAD, and stamp `stage: BUILT`. |

## Reuse and traps

- **Lock discipline (`internal/brokerlock/transaction.go`):** Never sleep, retry, or perform network/git fetches while `brokerlock.Held()` is true (the `ID-14` `errFetchUnderBrokerLock` invariant in `internal/config/missingpackfetch.go`). The in-memory last-known-good user config cache in `BSR-D5` must use its own `sync.RWMutex` with zero dependency on `brokerlock`.
- **Typed syntax vs. semantic errors (`internal/config/load.go:99-106`):** `handleParseFailure` currently formats into a plain `configErr`; wrapping a typed `ErrUserConfigSyntax` lets both `BSR-D1` (retry) and `BSR-D5` (live-broker pre-edit fallback) distinguish syntax errors from deterministic semantic/policy refusals (`validateReadableTOML`, `consumeReadableFormat`, missing includes, `off` tombstones, `forbid_host`, `EACCES`) without string matching.
- **No on-disk shadow config:** `BSR-D5` keeps the last known-good snapshot strictly in the running broker daemon's memory — never on disk, never opted in by `yolo approve`, cold launches, `yolo check`, or `yolo config check`.
- **Hook truncation (`internal/brokerhook/brokerhook.go:514-530`):** `failureLine()` keeps only the **last** non-empty stderr line of `yolo approve` and truncates it at `FailureLineMax = 240`; `internal/cli/approve.go:409-413` currently prints `s.ApprovalDiagnostic` on line 1 and a generic line on line 2, so the cause is lost unless embedded on the final line before trailing advice.
- **Event-driven tests:** Inject a fake sleep/clock seam for retry tests (zero wall-clock sleeps), and write caller-driven tests that fail if any production call site is deleted.

## Tasks

### Task bsr1: Add typed syntax error, bounded transient retry outside brokerlock, and atomic config/lockfile writes

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/config/load.go`, `internal/config/newreadableconfig.go`, `internal/config/authorityretry.go` (new), `internal/config/authorityretry_test.go` (new), `internal/config/readableallow.go`, `internal/config/vanishedlocalpack.go`, `internal/config/snapshot.go`
- **Verify:** `go test -short -timeout 120s ./internal/config ./internal/brokerlock`
- **Criteria:**
  - **c1:** `handleParseFailure` wraps TOML/JSONC parse failures with a typed `ErrUserConfigSyntax` preserving the file label and underlying parse error without changing existing user-facing error text.
  - **c2:** Pure `isTransientAuthorityReadErr` classifies transient filesystem/config/lockfile/git-lock read errors (`ENOENT`, `EAGAIN`, `ESTALE`, `io.EOF`/`io.ErrUnexpectedEOF`, `ErrUserConfigSyntax`, `.git/index.lock` / `cannot lock ref`) as retryable and never retries deterministic semantic/policy refusals (`validateReadableTOML`, missing includes, `EACCES`, escaping symlinks, duplicate broker sources).
  - **c3:** `BrokeredGrantKindsWithNotes`, `BrokeredGrantKindsForRepo`, `UserScopeSelectedPacksWithNotes`, and `UserScopeSelectedPacksWithNotesScoped` retry transient errors up to 3 times (`25ms`, `75ms`, `150ms`; injected sleep seam) when `!brokerlock.Held()`, and execute 0 retries when `brokerlock.Held()` is true.
  - **c4:** Yolo-owned config and lockfile writers use atomic temp-file + rename in the same directory; unit tests pin both retry-succeeds, retry-skipped-under-brokerlock, and non-retryable-refusal paths.

### Task bsr2: Align local-clone WorkingTreeFallback origin misses with ID-14

- **After:** bsr1
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/packsrc/workingtree.go`, `internal/config/missingpack.go`, `internal/config/missingpackauthority_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/packsrc ./internal/config`
- **Criteria:**
  - **c1:** When a `local` clone pack falls back from `ResolveWorkingTree` (`WorkingTreeFallback`) to an uncached origin (`missingArtifactKinds`), broker authority reads allow in-line fetch (when `MissingPackFetchEnabled()` and `!brokerlock.Held()`) or `ID-14` skip instead of unconditionally refusing `entry.Local != ""`.
  - **c2:** All `ID-14` guards remain intact (never skip embedded packs, `namedLikeAShippedPack`, duplicates, or profile-providing packs via `skippedProfileProblem`).
  - **c3:** The emitted note names the pack, why the working tree fell back, and the origin fetch/cache error; unit tests pin fetch, skip, and guard-refusal paths.

### Task bsr3: Skip unreadable present manifests in unrelated packs for broker authority reads (BSR-D4)

- **After:** bsr2
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/config/missingpack.go`, `internal/config/readablebrokerselection.go`, `internal/config/vanishedlocalpack.go`, `internal/cli/approvesources.go`, `internal/config/unrelatedpack_test.go`, `internal/cli/approvevanishedpack_test.go`, `internal/gitbroker/unrelatedpack_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/config ./internal/cli ./internal/gitbroker`
- **Criteria:**
  - **c1:** `skippableUnreadablePack` (beside `skippableMissingPack`) skips unrelated packs whose present `pack.toml`/`pack.json` fails to parse or validate in `readableBrokerSelection`, `userScopeSelectedPacksWithNotes`, and `approvalStores` (and skips unrelated non-official packs whose loophole declarations fail `packload.ReadableLoopholeModules` in `approvalStores`), applying every syntactically valid manifest.
  - **c2:** All `ID-14` and security guards remain strictly fail-closed: embedded/shipped packs, `namedLikeAShippedPack`, duplicate pack names, duplicate broker-source ownership among readable packs, `skippedProfileProblem`, `resolved.ClosureErr != nil`, and escaping-symlink/confinement refusals.
  - **c3:** Skipped unreadable packs emit a loud, non-suppressible note naming the pack, manifest/source path, unwrapped error, and next step (`fix <path>` or `yolo pack remove <name>`); `approvalStores()` keeps `complete == true` with the note attached.
  - **c4:** Cold launches, `yolo check`, and `yolo config check` remain strictly fail-closed on unreadable manifests; caller-driven tests fail if the skip or guard call sites are removed.

### Task bsr4: Add in-memory last known-good pre-edit user config fallback for live broker daemons (BSR-D5)

- **After:** bsr1
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/config/liveuserfallback.go` (new), `internal/config/liveuserfallback_test.go` (new), `internal/config/userlayer.go`, `internal/config/readableallow.go`, `internal/config/vanishedlocalpack.go`, `internal/brokercore/daemon.go`, `internal/callbroker/daemon.go`
- **Verify:** `go test -short -timeout 120s ./internal/config ./internal/brokercore ./internal/callbroker`
- **Criteria:**
  - **c1:** `config.EnableLiveUserConfigFallback(log io.Writer)` (process-scoped, beside `EnableMissingPackFetch`) is called only by `brokercore.Daemon.Main` and `callbroker.Main` — never by `yolo approve`, cold launches, `yolo check`, or `yolo config check`.
  - **c2:** Every successful user-config read in an opted-in daemon updates an in-memory `(user, sources)` snapshot protected by its own `sync.RWMutex` (independent of `brokerlock`, no on-disk shadow file).
  - **c3:** When a subsequent user-config read still fails with `ErrUserConfigSyntax` after `BSR-D1` retries and a prior valid snapshot exists, the broker returns the pre-edit snapshot plus a loud, non-suppressible note naming the failing config path and parse error.
  - **c4:** Initial startup without a prior snapshot and deterministic semantic/policy refusals (`validateReadableTOML`, missing includes, `off` tombstone, `forbid_host`, `EACCES`) fail closed; fixing the syntax error immediately adopts the new config and clears the note on the next read.

### Task bsr5: Surface exact failing pack/config cause in yolo approve and yolo history (BSR-D3)

- **After:** bsr3, bsr4
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/cli/approvesources.go`, `internal/cli/approve.go`, `internal/brokerhook/brokerhook.go`, `internal/gitbroker/policy.go`, `internal/ghbroker/workingset.go`, `internal/brokerstore/record.go`
- **Verify:** `go test -short -timeout 120s ./internal/cli ./internal/brokerhook ./internal/gitbroker ./internal/ghbroker ./internal/brokerstore`
- **Criteria:**
  - **c1:** `approvalStores()` emits complete `INCOMPLETE:` diagnostics naming the exact failing pack or config file and unwrapped error whenever `complete == false` or a fail-closed diagnostic is recorded (including duplicate broker-source ownership even when an earlier `INCOMPLETE:` diagnostic is already present).
  - **c2:** `runApprove` embeds compact `(cause: <pack or config>: <error>)` before trailing advice on its final stderr line so `brokerhook.failureLine()` (`FailureLineMax = 240`) preserves the root cause in `Request.HookFailure` instead of truncating it away.
  - **c3:** When `gitbroker` or `ghbroker` withholds standing authority (or falls back to pre-edit config), `authorityErr` (and fallback notes) are recorded in `yolo history` via `brokerstore` so the operator can diagnose past approval prompts after the transient clears.
  - **c4:** Caller-driven unit tests pin `approvalStores`, `runApprove` + `brokerhook.failureLine`, and `gitbroker`/`ghbroker` history recording.

### Task bsr6: Update ID-14 reference note and graduate broker-selection-resilience

- **After:** bsr5
- **Seat:** docs
- **Waits on questions:** none
- **Scope:** `docs/reference/git-broker.md`, `docs/design/broker-selection-resilience.md`
- **Verify:** `uvx vantage-check docs/reference/git-broker.md docs/design/broker-selection-resilience.md docs/design/broker-selection-resilience-plan.md`
- **Criteria:**
  - **c1:** `docs/reference/git-broker.md#ID-14` notes the [`OQ-BSR1`](../design/broker-selection-resilience.md#OQ-BSR1) extension (unrelated unreadable present manifests and live-broker pre-edit user config fallback).
  - **c2:** `docs/design/broker-selection-resilience.md` claims and symbols are verified against HEAD and `stage: BUILT` is stamped.
