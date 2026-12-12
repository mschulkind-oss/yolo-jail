---
title: "Keep transient pack and config blips from flipping core brokers to selection unknown"
date: 2026-12-08
status: accepted
stage: BUILT
next: "None: built; graduate to a system reference when convenient"
tags: [broker, git-broker, github-broker, approvals, packs, reliability, security, v0.22]
summary: "Diagnoses why transient unrelated-pack or config-edit blips strip standing authority from shipped git/github brokers and hide the failing pack in yolo approve / yolo history. Settles bounded retry outside broker store locks and atomic config/lockfile writes (BSR-D1), local-clone fallback alignment with ID-14 (BSR-D2), exact-cause surfacing on the final line of yolo approve and in yolo history (BSR-D3), and OQ-BSR1 (apply every syntactically valid manifest, isolate running brokers from unrelated unreadable manifests, and fall back to the last known-good pre-edit user config on live-broker hot-reload syntax errors)."
vantage:
  status-chip: true
---

# Keep transient pack and config blips from flipping core brokers to selection unknown

**Status:** 2026-12-09 (symbols re-verified against `e7cc5b490`). Built: `ErrUserConfigSyntax`, `isTransientAuthorityReadErr`, `skippableUnreadablePack`, `EnableLiveUserConfigFallback` and `FailureLineMax` exist at HEAD. The file:line anchors below describe the pre-build diagnosis at `a75881de4` and may have moved. [BSR-D1](#BSR-D1)–[BSR-D5](#BSR-D5) are settled as designer decisions (reversible by the owner) and [OQ-BSR1](#OQ-BSR1) is ruled by the owner (2026-12-08), extending [ID-14](../reference/git-broker.md#ID-14).

> **In short.** Broker authority reads re-evaluate user config and every selected pack on every request, so a transient read, lock, or local-clone blip in an unrelated pack currently strips standing authority from shipped `git`/`github` brokers — and `yolo approve`'s two-line stderr layout drops the failing pack's name and error before `yolo history` records the hook failure.

**Why it matters.** A single transient blip on the host turns standing-covered pushes across every running jail into a storm of bogus approval prompts that `yolo approve` itself refuses to allow (exit 6, `selection unknown`), with no clue in `yolo history` as to which pack or file caused it.

**The shape.** Three uncontested layers — short bounded retry outside broker store locks plus atomic config/lockfile writes ([BSR-D1](#BSR-D1)), local-clone fallback alignment with `ID-14` ([BSR-D2](#BSR-D2)), and exact-cause surfacing on `yolo approve`'s final line and in `yolo history` ([BSR-D3](#BSR-D3)) — plus the settled [OQ-BSR1](#OQ-BSR1) rule for unreadable manifests and live-broker user-config syntax errors.

**Cost.** Up to 250 ms latency on genuinely failing authority reads outside broker store locks, plus a wider accepted residual window on [ID-14](../reference/git-broker.md#ID-14) for unreadable non-core manifests and last-known-good pre-edit user config fallback during live broker reads (never during cold launches, `yolo check`, or `yolo config check`).

**Start at [§1 Incident and root-cause diagnosis](#1-incident-and-root-cause-diagnosis)** — the code seams that turned one host blip into an undiagnosable `selection unknown` storm.

**Reads with:** [`broker-selection-resilience-plan.md`](broker-selection-resilience-plan.md) (the companion build plan), [`git-broker.md#ID-14`](../reference/git-broker.md#ID-14) (the standing 2026-11-25 owner ruling on skipping absent packs for broker approvals), and [`jail-history.md`](../reference/jail-history.md) (how workspace events and `on_request` hook failures are recorded).

---

## 1. Incident and root-cause diagnosis

On 2026-12-08, jails operating under a standing `branch:main` push grant suddenly spammed approval prompts:

- `11:19:59` — `git-receive-pack` on `refs/heads/main` filed an approval request instead of running under standing.
- `11:20:35` — the `on_request` hook failed with exit 6: `yolo approve: this request came from git, which is selection unknown; deny/revoke only, no active core approval authority, so yolo cannot allow it.`
- `11:20:59` (24 s later) — retrying the exact same push ran `rc 0, under standing`.

Auditing the live code at `d4170e8d1853a` surfaces four concrete mechanisms behind this failure class:

1. **Zero retry on transient config, lockfile, or git/pack-store reads.**
   - `BrokeredGrantKindsWithNotes` / `BrokeredGrantKindsForRepo` (`internal/config/readableallow.go:1284-1351`) and `UserScopeSelectedPacksWithNotes` (`internal/config/vanishedlocalpack.go:42-116`) read `config.toml`, its includes/fragments, `packs.lock.json`, and every selected pack once and immediately fail closed on the first error.
   - Any transient filesystem or git race — an editor doing non-atomic truncate-and-write on `config.toml` or a local `pack.toml`, a concurrent `git` operation holding `index.lock` or updating `packed-refs` in a local pack or mirror (`internal/packsrc/store.go:1304-1360`, `internal/packsrc/workingtree.go:79-180`), or a transient `ENOENT` mid-checkout — is not in `missingArtifactKinds` (`internal/config/missingpack.go:29`), so `skippableMissingPack` returns `false` and the entire broker authority read fails.
   - While `internal/configedit/` writes atomically via temp file + rename, other writers (e.g. `internal/config/snapshot.go:709` or external editors/tools) can leave a brief truncate window.
2. **Local-clone (`local`) pack entries are excluded from `ID-14` skipping.**
   - `skippableMissingPack` (`internal/config/missingpack.go:53`) unconditionally returns `false` when `entry.Local != ""`.
   - When `ResolveWorkingTree` (`internal/packsrc/workingtree.go:79`) fails during a git operation in the local clone, `resolvePack` (`internal/config/packresolve.go:255`) falls back to origin's held copy. If origin's copy is not currently held in the pack store (`ErrNotFetched` / `ErrNotCheckedOut` / `ErrRevisionMissing` / `ErrDefaultRefUnavailable`), `missingpack.go:53` refuses to fetch or skip it, immediately flipping every broker to `selection unknown`.
3. **Every `INCOMPLETE` pack failure strips authority from all sources, including shipped core brokers.**
   - In `approvalStores()` (`internal/cli/approvesources.go:105-130`), any `!complete || len(diagnostics) != 0` sets `ApprovalStatus = "unknown"` and clears `Revalidate`, `Entries`, and `TimedLimit` on every registered store — including shipped embedded `git` and `github`.
   - Notice the incident timeline: the failure persisted for at least **36 seconds** (`11:19:59` to `11:20:35`) and cleared by `11:20:59`. A 36-second window is far longer than a millisecond non-atomic file save; it matches an unrelated local pack sitting mid-edit, mid-rebase, or with a temporarily broken `pack.toml`, or a local clone whose working tree could not be staged while origin was absent.
4. **The exact failing pack and error are silently lost before reaching `yolo history`.**
   - In `internal/cli/approve.go:409-413`, `yolo approve` prints `s.ApprovalDiagnostic` (which carries `INCOMPLETE: ... (pack <name>: <err>)`) on **Line 1** of stderr, and prints `yolo approve: this request came from git, which is selection unknown...` on **Line 2**.
   - `brokerhook.failureLine()` (`internal/brokerhook/brokerhook.go:514-530`) extracts **only the last non-empty line** of hook output (capped at `FailureLineMax = 240` bytes) for `Request.HookFailure`. Line 1 is discarded completely, so `yolo history` and `yolo approve`'s summary show `"selection unknown"` with no pack name and no error.
   - Independently, when `gitbroker` (`internal/gitbroker/policy.go:159-185`) or `ghbroker` (`internal/ghbroker/workingset.go:75`) loses standing authority because `authorityErr != nil`, `gitbroker` prints to push stderr (`say(...)`), but `yolo history` (`events.jsonl`) records no authority-withdrawal reason naming the failing pack or config error.

---

## 2. Settled design: retry, local-clone alignment, and diagnostics

Three parts of the fix are pure reliability and observability improvements that strengthen fail-closed behavior without weakening any security invariant. They are settled as designer decisions ([BSR-D1](#BSR-D1)–[BSR-D3](#BSR-D3), reversible by the owner).

### 2.1 Bounded retry outside broker store locks and atomic writers (`BSR-D1`)

- **Trigger:** Every broker authority read (`BrokeredGrantKindsWithNotes`, `BrokeredGrantKindsForRepo`, `UserScopeSelectedPacksWithNotes`, `UserScopeSelectedPacksWithNotesScoped`) wraps its user-config + pack-selection read in one shared retry helper. Launches, `yolo check`, and `yolo config check` are untouched.
- **Retry budget and backoff:** Up to **3 retries** (4 attempts total) with backoff **`25ms`, `75ms`, `150ms`** (**`250ms` total sleep budget**), using an injected sleep seam so unit tests are deterministic and event-driven (no wall-clock sleeps in tests).
- **Concurrency and lock-ordering rule (forbidden behavior):** Never sleep or retry while `brokerlock.Held()` is true (`internal/brokerlock`). When a broker store lock is held (e.g., `access_push.go`'s late-coverage recheck or `brokercore/timed.go`), execute **1 attempt only (0 retries)**, preserving `ID-14`'s invariant that no broker store lock is held across waits or I/O retries.
- **Pure retry classifier (separate from the effectful retry loop):** A pure function `isTransientAuthorityReadErr(err error) bool` decides whether an error is retryable:
  - **Retryable:** `fs.ErrNotExist`, `syscall.ESTALE`, `syscall.EAGAIN`, `syscall.EBUSY`, unexpected EOF / truncated or syntax-error reads of user config, included fragments, `packs.lock.json`, or a pack manifest (`pack.toml`/`pack.json`), and transient git/working-tree errors (`index.lock`, `cannot lock ref`, `packed-refs`, `ResolveWorkingTree` failure).
  - **Never retried (immediate fail-closed):** deterministic policy/semantic refusals — duplicate broker source ownership, explicit `off` tombstone, `forbid_host`, escaping symlink refusal (`packstage`), invalid repo identity, or a `skippedProfileProblem` where all readable packs already parsed cleanly.
- **Atomic writes (one-writer rule):** Audit yolo's own writers of user config, lockfiles, and broker-read snapshots (`internal/config/`, `internal/packsrc/`) so every writer uses temp-file-in-same-dir + `fsync` (where already used) + `os.Rename`, never in-place `os.WriteFile` truncation. External editors remain outside yolo's control; the retry budget absorbs their brief truncate-and-write windows.

### 2.2 Local-clone (`local`) fallback alignment with `ID-14` (`BSR-D2`)

- **Trigger:** When `entry.Local != ""` fails `ResolveWorkingTree` (`out.WorkingTreeFallback != ""`) and `resolvePack` falls back to origin's held copy (`internal/config/packresolve.go:255`), and that origin resolution fails with one of `missingArtifactKinds` (`ErrNotFetched`, `ErrNotCheckedOut`, `ErrRevisionMissing`, `ErrDefaultRefUnavailable`).
- **Behavior:** `skippableMissingPack` (`internal/config/missingpack.go`) treats this fallback identically to an unfetched remote pack under `ID-14`:
  - Attempt in-line origin fetch (`fetchMissingPackNow`) when enabled and `!brokerlock.Held()`.
  - If the fetch succeeds, re-resolve and read origin's copy.
  - If the fetch fails (or is skipped under a broker store lock), skip the entry for broker authority only and emit a loud note naming the pack, the working-tree fallback reason, and the origin fetch error, with the next steps (`yolo pack install` / `yolo pack remove <name>`).
- **Guards preserved unchanged:** Never skip if the entry is embedded, named like a shipped pack (`namedLikeAShippedPack`), duplicate-named in `packs`, or needed for a selected profile (`skippedProfileProblem`). If origin's copy *is* held and has an unreadable/broken manifest, it is governed by [OQ-BSR1](#OQ-BSR1), not `BSR-D2`.

### 2.3 Exact-cause diagnostics in `yolo approve` and `yolo history` (`BSR-D3`)

- **`yolo approve` refusal line:** When `yolo approve <id>` refuses a request because the source is `selection unknown` (`internal/cli/approve.go:409-413`), keep the full `INCOMPLETE:` diagnostic AND embed a compact cause directly in the **final** stderr line **before** the trailing next-step advice:
  `yolo approve: this request came from <source>, which is selection unknown (<compact cause: exact pack or config path and unwrapped error>), so yolo cannot allow it. Deny with ...`
  - **Why before the advice:** `brokerhook.failureLine()` (`internal/brokerhook/brokerhook.go:514-530`) takes only the last non-empty line and truncates at `FailureLineMax = 240` bytes. Putting the exact pack/config path and error immediately after `selection unknown` guarantees `Request.HookFailure` and `yolo history` always preserve the root cause even when truncated.
  - **Degenerate inputs:** If `ApprovalDiagnostic` is empty (no recorded pack/config cause), omit the parenthetical cleanly; if multiple packs failed, list the first failing pack + error and `(+N more)` so the first cause stays inside 240 bytes; sanitize every string with `termsafe.Visible`.
- **`yolo history` on standing-authority withdrawal:** When `gitbroker` (`internal/gitbroker/policy.go:159`) or `ghbroker` (`internal/ghbroker/workingset.go:75`) encounters `authorityErr != nil` and therefore withholds standing authority (falling back to filing an approval request or refusing), record the sanitized `authorityErr` (naming the exact pack or config path and underlying error, never secrets or raw config values) in the workspace's `yolo history` event stream (`jailhistory.AppendBestEffort` / request `Reason`).
- **Diagnostic completeness in `approvalStores()`:** Every `INCOMPLETE:` diagnostic in `internal/cli/approvesources.go` must name either the exact config file path (when `LoadPacks` fails) or the exact pack name and unwrapped underlying error (when pack resolution, closure, loophole reading, or duplicate broker-source ownership fails; do not suppress a duplicate-source diagnostic when an earlier `INCOMPLETE:` diagnostic is already present).

### 2.4 What done looks like

- A transient non-atomic config write, lockfile rewrite, or transient git-lock error in an unrelated pack during a broker check retries cleanly (outside broker store locks) and keeps `git`/`github` standing grants and `yolo approve` live with zero bogus approval prompts.
- A `local` clone pack whose working tree transiently fails during a git operation while origin is uncached fetches or skips under `ID-14` with a loud note instead of flipping `git`/`github` to `selection unknown`.
- An unrelated local pack whose present manifest is temporarily unreadable or invalid is skipped in broker authority reads with a loud note (keeping all `ID-14` guards and strict launch/`yolo check` refusals), leaving shipped `git`/`github` standing grants and `yolo approve` live ([OQ-BSR1](#OQ-BSR1), [BSR-D4](#BSR-D4)).
- A long-lived host broker daemon that hits a user-config syntax error on hot-reload beyond the 250 ms retry falls back to its in-memory last known-good pre-edit user config with a loud note and immediately adopts the repaired config on the next read, while cold startup without a prior snapshot, semantic/policy refusals, `yolo approve`, launches, and `yolo check` remain strictly fail-closed ([OQ-BSR1](#OQ-BSR1), [BSR-D5](#BSR-D5)).
- Whenever `selection unknown` genuinely occurs, both `yolo approve <id>`'s final stderr line (captured in `Request.HookFailure` under `FailureLineMax = 240`) and `yolo history` name the exact failing pack (or config file) and its underlying error.
- Deterministic unit tests (using injected retry/sleep seams, no wall-clock sleeps) pin every call site (`BrokeredGrantKindsWithNotes`, `BrokeredGrantKindsForRepo`, `UserScopeSelectedPacksWithNotes`, `approvalStores`, `runApprove`, `gitbroker` standing fallback, and daemon opt-in wiring) and fail if any call site is removed.

---

## 3. Unreadable manifests and live-broker config fallback

Sections 2.1–2.3 eliminate short transient blips (≤ 250 ms), local-clone fallback failures, and blind `selection unknown` diagnostics. Two longer-lived edit states remain: an unrelated local pack whose manifest IS present on disk but temporarily unparseable (e.g., mid-edit, two-step pack addition, or git merge conflict for 30+ seconds), and a user-level `config.toml` temporarily saved with a syntax error while jails are already running.

By owner ruling ([OQ-BSR1](#OQ-BSR1), 2026-12-08, extending [ID-14](../reference/git-broker.md#ID-14)), two concrete mechanisms (`BSR-D4` and `BSR-D5`, designer mechanisms reversible by the owner) implement this posture:

### 3.1 Unreadable present manifests in unrelated packs (`BSR-D4`)

- **Scope:** Broker authority reads only (`readableBrokerSelection` in `internal/config/readablebrokerselection.go`, `userScopeSelectedPacksWithNotes` in `internal/config/vanishedlocalpack.go`, and `approvalStores` in `internal/cli/approvesources.go`). Cold launches, `yolo check`, `yolo config check`, and every non-broker reader remain strictly fail-closed.
- **Skip predicate (beside `skippableMissingPack` in `internal/config/missingpack.go`):** Because an additional pack cannot narrow another broker's ceiling, when a selected pack's manifest (`pack.toml` / `pack.json`) IS present on disk but fails to parse or fails declaration validation (`ResolvePack` error or `len(resolved.Problems) != 0`) — or, in `approvalStores()`, when an unrelated non-official pack's loophole declarations fail `packload.ReadableLoopholeModules(pack)` (`err != nil` or `len(refusals) != 0 || len(warnings) != 0`) — broker authority reads apply every syntactically valid manifest and skip the unreadable pack **if and only if** all `ID-14` guards pass:
  - not an embedded/shipped pack (`!entry.Embedded() && entry.EmbeddedName == ""`, and `!pack.Official` in `approvalStores()`);
  - not named like a shipped pack (`!namedLikeAShippedPack(entry, addr, embeddedNames)`);
  - not duplicate-named in `packs`;
  - not needed for a selected profile (`skippedProfileProblem` still fails closed if a selected profile is absent from every readable pack and user profile).
- **Still fail-closed:** Embedded/shipped packs (`git`, `github`, etc.), duplicate broker-source ownership among readable packs, pack closure errors (`resolved.ClosureErr != nil`), and escaping-symlink / confinement refusals (`packstage`).
- **Disclosure:** Emit a loud, non-suppressible note naming the skipped pack, its manifest/source path, the unwrapped parse/validation error, why broker grants are unaffected, and the next step (fix the manifest or `yolo pack remove <name>`). The note reaches push stderr, `yolo approve` (`NOTE:`), and broker stderr; `approvalStores()` treats a skipped unrelated pack as `complete == true` with its note attached rather than flipping sources to `selection unknown`.

### 3.2 Last known-good pre-edit user config on live-broker hot-reload (`BSR-D5`)

- **Process opt-in (long-lived daemons only):** Add an explicit opt-in switch beside `EnableMissingPackFetch` (e.g. `config.EnableLiveUserConfigFallback(log io.Writer)`), called only by long-lived host broker daemons (`brokercore.Daemon.Main` in `internal/brokercore/daemon.go` and `callbroker.Main` in `internal/callbroker/daemon.go`). Short-lived `yolo approve`, cold launches, `yolo check`, `yolo config check`, `yolo config apply`, and in-jail readers never opt in. No on-disk shadow config file is written: the last known-good snapshot lives solely in the running broker daemon's memory (under its own `sync.RWMutex`, completely independent of `brokerlock` so no lock-order cycle can occur).
- **Typed syntax-error classification:** Wrap TOML/JSONC parse failures in `handleParseFailure` (`internal/config/load.go:99-106`, called from `loadTOMLConfigFile` in `internal/config/newreadableconfig.go:68-90` and `loadJSONCFile`) with a typed error sentinel/wrapper (e.g. `ErrUserConfigSyntax`) preserving the config file label and underlying parse error, so fallback and retry never rely on brittle string matching.
- **Fallback rule:** When an opted-in broker daemon rereads user-level `config.toml` (and its included fragments / `config.d/*.toml`) and still hits `ErrUserConfigSyntax` after [BSR-D1](#BSR-D1)'s bounded retry:
  - If the daemon already holds a previously loaded valid `(user, sources)` snapshot in memory, return that pre-edit snapshot alongside a loud, non-suppressible note naming the failing config path, the unwrapped parse error, and that the running broker is holding its pre-edit config until the syntax error is fixed (logged to broker stderr, push notes, and `yolo history`).
  - **Never fall back on:** initial broker startup with no prior known-good snapshot, or deterministic semantic/policy refusals (`validateReadableTOML`, `consumeReadableFormat`, missing included file, `off` tombstone, `forbid_host`, permission error `EACCES`) — all of those remain strictly fail-closed.
- **Immediate recovery:** Every successful user-config read in an opted-in daemon atomically replaces the in-memory known-good snapshot, so the very next broker check after the user fixes the syntax error immediately adopts the new config and clears the note.

---

## 4. Decision Ledger

| ID | Decision | Date | Owner / Source | Reversible by |
| :--- | :--- | :--- | :--- | :--- |
| <a id="BSR-D1"></a>**BSR-D1** | **Short bounded retry outside broker store locks + atomic config/lockfile writes.** Broker authority reads retry transient filesystem, truncated-config/lockfile, and git-lock errors up to 3 times (`25ms`, `75ms`, `150ms`; `250ms` max, injected sleep seam), executing 0 retries while `brokerlock.Held()` is true; never retry deterministic policy/semantic refusals. Audit yolo-owned config/lockfile writers to use atomic temp-file + rename. | 2026-12-08 | Designer decision (from operator request) | Owner |
| <a id="BSR-D2"></a>**BSR-D2** | **Align local-clone (`local`) fallback with `ID-14`.** When `ResolveWorkingTree` fails and falls back to an uncached origin (`missingArtifactKinds`), allow in-line fetch (outside broker store locks) or `ID-14` skip with a loud note naming the pack, working-tree fallback reason, and origin error, keeping all `ID-14` shadowing/duplicate/profile guards. | 2026-12-08 | Designer decision (from operator request) | Owner |
| <a id="BSR-D3"></a>**BSR-D3** | **Surface exact pack/config path and error on `yolo approve`'s final line and in `yolo history`.** Embed `(cause: <pack or config>: <error>)` before trailing advice on the final stderr line of `yolo approve` so `brokerhook.failureLine()` (`FailureLineMax = 240`) preserves it; record `authorityErr` in `yolo history` when `gitbroker`/`ghbroker` withholds standing authority. | 2026-12-08 | Designer decision (from operator request) | Owner |
| <a id="BSR-D4"></a>**BSR-D4** | **Skip unreadable/invalid present manifests in unrelated packs during broker authority reads.** Implements the pack half of [OQ-BSR1](#OQ-BSR1): broker authority reads (`readableBrokerSelection`, `userScopeSelectedPacksWithNotes`, `approvalStores`) apply every syntactically valid manifest and skip unrelated packs with unreadable/invalid present manifests under all `ID-14` guards (never embedded packs, shipped-name collisions, duplicates, profile-providing packs, or closure/confinement refusals), emitting a loud note naming the pack and error. Launches, `yolo check`, and `yolo config check` stay strictly fail-closed. | 2026-12-09 | Designer mechanism implementing [OQ-BSR1](#OQ-BSR1) | Owner |
| <a id="BSR-D5"></a>**BSR-D5** | **In-memory last known-good pre-edit user config fallback for long-lived broker daemons on syntax errors.** Implements the user-config half of [OQ-BSR1](#OQ-BSR1): explicit process opt-in (`EnableLiveUserConfigFallback` in `brokercore`/`callbroker` daemons only; never `yolo approve`, launches, or `yolo check`, and no on-disk shadow file), keyed on a typed `ErrUserConfigSyntax` wrapper from `handleParseFailure` (never semantic/policy refusals or cold startup without a prior snapshot), emitting a loud note and adopting the repaired config immediately on the next valid read. | 2026-12-09 | Designer mechanism implementing [OQ-BSR1](#OQ-BSR1) | Owner |
| <a id="OQ-BSR1"></a>[**OQ-BSR1**](#OQ-BSR1) | **Apply syntactically valid manifests, isolate running brokers from unrelated unreadable manifests, and fall back to last known-good pre-edit user config on live-broker syntax errors.** Because an additional pack cannot narrow another broker's ceiling, broker authority reads skip unrelated unreadable present manifests with a loud note (keeping all `ID-14` guards), and live host broker daemons fall back to their previously loaded valid user config on hot-reload syntax errors with a loud note. Cold launches, initial broker startup without a prior valid config, `yolo check`, and `yolo config check` remain strictly fail-closed. See [§3](#3-unreadable-manifests-and-live-broker-config-fallback). | 2026-12-08 | Owner ruling (Vantage `114e957b`, extending `ID-14`) | Owner |
| [`ID-14`](../reference/git-broker.md#ID-14) | **Standing owner ruling (referenced, extended by [OQ-BSR1](#OQ-BSR1)).** Absent artifacts (vanished local dir, unfetched remote) are fetched in line or skipped for broker approvals only; [OQ-BSR1](#OQ-BSR1) extends this isolation to unrelated unreadable present manifests and live-broker pre-edit user config fallback. | 2026-11-25 | Owner ruling (verbatim in `git-broker.md#ID-14`) | Owner |
