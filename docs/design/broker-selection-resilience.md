---
title: "Keep transient pack and config blips from flipping core brokers to selection unknown"
date: 2026-12-08
status: in-review
stage: DESIGN
next: "Rule OQ-BSR1 (whether unreadable present manifests in unrelated packs stay fail-closed per ID-14 or are isolated from shipped git/github brokers); once decided, complete docs/design/broker-selection-resilience-plan.md and build BSR-D1–BSR-D3 plus the ruled OQ-BSR1 posture"
tags: [broker, git-broker, github-broker, approvals, packs, reliability, security, v0.22]
summary: "Diagnoses why transient unrelated-pack or config-edit blips strip standing authority from shipped git/github brokers and hide the failing pack in yolo approve / yolo history. Settles bounded retry outside broker store locks and atomic config/lockfile writes (BSR-D1), local-clone fallback alignment with ID-14 (BSR-D2), and exact-cause surfacing on the final line of yolo approve and in yolo history (BSR-D3), while filing OQ-BSR1 for the owner on whether unreadable present manifests in unrelated packs should widen ID-14's residual window."
vantage:
  status-chip: true
design-audit:
  content-sha256: "2d238832c5e840de5701a38dd4683351e502fbf3d709590f69e2f587ea984eef"
  open-oqs:
    - OQ-BSR1
---

# Keep transient pack and config blips from flipping core brokers to selection unknown

**Status:** 2026-12-08 (audited at `d4170e8d1853a`). Nothing built. [BSR-D1](#BSR-D1)–[BSR-D3](#BSR-D3) are settled as designer decisions (reversible by the owner); [OQ-BSR1](#OQ-BSR1) waits on the owner because it directly touches the standing TCB ruling [ID-14](../reference/git-broker.md#ID-14) (2026-11-25).

> **In short.** Broker authority reads re-evaluate user config and every selected pack on every request, so a transient read, lock, or local-clone blip in an unrelated pack currently strips standing authority from shipped `git`/`github` brokers — and `yolo approve`'s two-line stderr layout drops the failing pack's name and error before `yolo history` records the hook failure.

**Why it matters.** A single transient blip on the host turns standing-covered pushes across every running jail into a storm of bogus approval prompts that `yolo approve` itself refuses to allow (exit 6, `selection unknown`), with no clue in `yolo history` as to which pack or file caused it.

**The shape.** Three uncontested layers — short bounded retry outside broker store locks plus atomic config/lockfile writes ([BSR-D1](#BSR-D1)), local-clone fallback alignment with `ID-14` ([BSR-D2](#BSR-D2)), and exact-cause surfacing on `yolo approve`'s final line and in `yolo history` ([BSR-D3](#BSR-D3)) — plus one owner policy call ([OQ-BSR1](#OQ-BSR1)) on unreadable *present* manifests in unrelated packs.

**Cost.** Up to 250 ms latency on genuinely failing authority reads outside broker store locks; if [OQ-BSR1](#OQ-BSR1) chooses Option B, a wider accepted residual window on [ID-14](../reference/git-broker.md#ID-14) for unreadable non-core manifests during approvals (never during launches or `yolo check`).

**Start at [§1 Incident and root-cause diagnosis](#1-incident-and-root-cause-diagnosis)** — the code seams that turned one host blip into an undiagnosable `selection unknown` storm.

**Needs your ruling:** [OQ-BSR1](#OQ-BSR1).

**Reads with:** [`broker-selection-resilience-plan.md`](broker-selection-resilience-plan.md) (the companion plan seed — incomplete while [OQ-BSR1](#OQ-BSR1) is open), [`git-broker.md#ID-14`](../reference/git-broker.md#ID-14) (the standing 2026-11-25 owner ruling on skipping absent packs for broker approvals), and [`jail-history.md`](../reference/jail-history.md) (how workspace events and `on_request` hook failures are recorded).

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
- **Diagnostic completeness in `approvalStores()`:** Every `INCOMPLETE:` diagnostic in `internal/cli/approvesources.go` must name either the exact config file path (when `LoadPacks` fails) or the exact pack name and unwrapped underlying error (when pack resolution, closure, or loophole reading fails).

### 2.4 What done looks like

- A transient non-atomic config write, lockfile rewrite, or transient git-lock error in an unrelated pack during a broker check retries cleanly (outside broker store locks) and keeps `git`/`github` standing grants and `yolo approve` live with zero bogus approval prompts.
- A `local` clone pack whose working tree transiently fails during a git operation while origin is uncached fetches or skips under `ID-14` with a loud note instead of flipping `git`/`github` to `selection unknown`.
- Whenever `selection unknown` genuinely occurs, both `yolo approve <id>`'s final stderr line (captured in `Request.HookFailure` under `FailureLineMax = 240`) and `yolo history` name the exact failing pack (or config file) and its underlying error.
- Deterministic unit tests (using injected retry/sleep seams, no wall-clock sleeps) pin every call site (`BrokeredGrantKindsWithNotes`, `BrokeredGrantKindsForRepo`, `UserScopeSelectedPacksWithNotes`, `approvalStores`, `runApprove`, `gitbroker` standing fallback) and fail if any call site is removed.

---

## 3. The TCB boundary tension with `ID-14`

Sections 2.1–2.3 eliminate short transient blips (≤ 250 ms), local-clone fallback failures, and blind `selection unknown` diagnostics. One real-world case remains: **an unrelated local pack whose `pack.toml` / `pack.json` IS present on disk, but is unparseable or unreadable for seconds or minutes** (e.g., mid-edit, unresolved git merge conflict, or broken local checkout — matching the 36-second window observed on 2026-12-08).

This directly confronts the standing owner ruling [ID-14](../reference/git-broker.md#ID-14) (2026-11-25):

- Owner's words (2026-11-25): *"I don't think I want to be skipping any packs, although I could be convinced that just for these approvals that maybe you could skip a pack, because that seems safe."*
- `ID-14` drew the fail-closed line at **absent artifacts only**: a vanished local directory or an unfetched remote pack is skipped, while **an unreadable or invalid manifest that IS present** still fails closed and withdraws `git`/`github` authority.
- **Why `ID-14` drew that line:** If a present pack's manifest is unparseable, yolo cannot read whether that pack declares a duplicate `source = "git"` or `source = "github"` broker (which would be a duplicate-ownership collision) or a selected profile.
- **Why a cached "last known non-broker" classification is rejected (not offered below):** Caching pack declarations across reads violates yolo's core invariant that host brokers reread user config and packs fresh on every call, introduces stale-state invalidation bugs across processes (`yolo approve` is short-lived, broker daemons are long-lived), and still fails on the first read after daemon start.

Whether to preserve `ID-14`'s fail-closed line on unreadable present manifests or widen `ID-14`'s residual window to isolate shipped core brokers (`git`, `github`) from unrelated broken packs is a genuine security-posture vs. reliability policy call for the owner ([OQ-BSR1](#OQ-BSR1)).

---

## 4. Open Questions

1. 💬 **OQ-BSR1: When an unrelated local pack's manifest IS present on disk but temporarily unreadable or invalid (e.g. mid-edit or git merge conflict for 30+ seconds), should shipped core brokers (`git`, `github`) keep their standing and `yolo approve` authority, or stay fail-closed per `ID-14`?**

   During the 2026-12-08 incident, `git` standing authority and `yolo approve` failed for at least 36 seconds (`11:19:59` → `11:20:35`) before recovering at `11:20:59`. [BSR-D1](#BSR-D1) (250 ms bounded retry) and [BSR-D2](#BSR-D2) (local-clone origin fallback) cover millisecond save/lock races and uncached local-clone fallbacks, and [BSR-D3](#BSR-D3) ensures any remaining `selection unknown` names the exact failing pack and error. Only a multi-second broken/unreadable present manifest in an unrelated local pack still depends on this choice.

   - **A — Keep `ID-14`'s fail-closed line on unreadable present manifests.** Shipped `git`/`github` brokers continue to fail closed if any selected pack has an unreadable/invalid manifest on disk (beyond the 250 ms retry in [BSR-D1](#BSR-D1)). `ID-14`'s TCB residual window does not widen, and [BSR-D3](#BSR-D3) immediately names the exact broken pack and parse error in `yolo approve` and `yolo history` so the user fixes it in seconds.
   - **B — Isolate shipped core brokers (`git`, `github`) from unreadable present manifests in unrelated packs.** In broker authority reads only (`readableBrokerSelection` and `UserScopeSelectedPacksWithNotes` / `approvalStores`), if an unrelated pack (not embedded `git`/`github`, not named like a shipped pack, not duplicate-named, and not needed for a selected profile) has an unreadable/invalid manifest, skip it with a loud note naming the pack and error so shipped `git`/`github` keep their standing and `yolo approve` authority. Non-core/unknown pack brokers still fail closed, and launches / `yolo check` / `yolo config check` still refuse the broken pack strictly. **Trade-off:** widens `ID-14`'s accepted residual window — if a user edited a non-`git`-named pack to add a duplicate `source = "git"` broker and left a syntax error in it, broker authority reads would skip it until fixed (launches still refuse).

   <!-- vantage: question id=OQ-BSR1 leaning="B — isolate shipped core brokers (git, github) from unreadable present manifests in unrelated packs, with loud notes and all ID-14 guards intact. Shipped git/github manifests are embedded in the binary and their allow.git/allow.github ceilings live in config.toml (which remains strictly fail-closed); letting a typo in an unrelated local skills pack break git push approvals across every running jail is the exact spam failure mode reported, and the residual window (a broken non-git-named pack trying to declare a duplicate git source) is narrow and refused at launch." -->

   _Leaning:_ B — isolate shipped core brokers (`git`, `github`) from unreadable present manifests in unrelated packs, with loud notes and all `ID-14` guards intact. Shipped `git`/`github` manifests are embedded in the binary and their `allow.git`/`allow.github` ceilings live in `config.toml` (which remains strictly fail-closed); letting a typo in an unrelated local skills pack break git push approvals across every running jail is the exact spam failure mode reported, and the residual window (a broken non-`git`-named pack trying to declare a duplicate `git` source) is narrow and refused at launch.

   **Answer:**
   > _(empty — fill in when decided)_

---

## 5. Decision Ledger

| ID | Decision | Date | Owner / Source | Reversible by |
| :--- | :--- | :--- | :--- | :--- |
| <a id="BSR-D1"></a>**BSR-D1** | **Short bounded retry outside broker store locks + atomic config/lockfile writes.** Broker authority reads retry transient filesystem, truncated-config/lockfile, and git-lock errors up to 3 times (`25ms`, `75ms`, `150ms`; `250ms` max, injected sleep seam), executing 0 retries while `brokerlock.Held()` is true; never retry deterministic policy/semantic refusals. Audit yolo-owned config/lockfile writers to use atomic temp-file + rename. | 2026-12-08 | Designer decision (from operator request) | Owner |
| <a id="BSR-D2"></a>**BSR-D2** | **Align local-clone (`local`) fallback with `ID-14`.** When `ResolveWorkingTree` fails and falls back to an uncached origin (`missingArtifactKinds`), allow in-line fetch (outside broker store locks) or `ID-14` skip with a loud note naming the pack, working-tree fallback reason, and origin error, keeping all `ID-14` shadowing/duplicate/profile guards. | 2026-12-08 | Designer decision (from operator request) | Owner |
| <a id="BSR-D3"></a>**BSR-D3** | **Surface exact pack/config path and error on `yolo approve`'s final line and in `yolo history`.** Embed `(cause: <pack or config>: <error>)` before trailing advice on the final stderr line of `yolo approve` so `brokerhook.failureLine()` (`FailureLineMax = 240`) preserves it; record `authorityErr` in `yolo history` when `gitbroker`/`ghbroker` withholds standing authority. | 2026-12-08 | Designer decision (from operator request) | Owner |
| [`ID-14`](../reference/git-broker.md#ID-14) | **Standing owner ruling (referenced, not modified here).** Absent artifacts (vanished local dir, unfetched remote) are fetched in line or skipped for broker approvals only; unreadable present manifests stay fail-closed unless [OQ-BSR1](#OQ-BSR1) widens this line. | 2026-11-25 | Owner ruling (verbatim in `git-broker.md#ID-14`) | Owner |
