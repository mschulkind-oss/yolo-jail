---
title: "JIT pack resolution — eliminating every requirement for yolo pack install"
date: 2026-12-10
status: in-review
stage: DESIGN
next: "Rule OQ-JPR1 (offline vs JIT fetch for diagnostic verbs when a remote pin is absent from disk), then compact the ruling and cut build items"
tags: [design, packs, packsrc, brokers, jit, v0.22]
summary: "Audits every call site, error message, and doc requiring yolo pack install and designs host-side JIT pack resolution so every host verb and broker works without manual pack installation while keeping yolo pack install useful ad hoc."
vantage:
  status-chip: true
design-audit:
  content-sha256: "1acd6ca58cdb47534aa90000a9d1ce2744ac2d60cb116664a388b33e9843cf85"
  open-oqs:
    - OQ-JPR1
---

# JIT pack resolution — eliminating every requirement for `yolo pack install`

**Status:** 2026-12-10. Nothing built. Evidence verified against `8cf41bb4a`.

> **In short.** Updating a pack pin or adding a pack in `~/.config/yolo-jail/config.toml` should work immediately across every host verb and broker without running `yolo pack install` first, just as `yolo host` launches work without `yolo host apply`.

**Why it matters.** Today, advancing a pinned fetched pack commit before the next host launch causes `yolo config check` to skip validation, non-launch host verbs (`yolo config apply`, `yolo check-deps`, `yolo capture`, `yolo pack build`, `yolo config set|add`) to fail or skip naming `yolo pack install`, and hot-path brokers (`git-broker`, `github-broker`, `yolo approve`) to drop standing authority (`exit 77`) or flip to `selection unknown` (`exit 6`) — even when a configured `local` clone already holds the commit on disk.

**The shape.** One host-side JIT pack-resolution model across three reader classes — on-demand local-clone and mirror materialization/fetch under `Store.lockMirror` for host verbs, local-clone-aware `ID-14` isolation for hot-path brokers, and JIT sha256-verified fetch for third-party loophole binaries — with `yolo pack install` retained strictly as an optional ad-hoc pre-fetch and check command.

**Cost.** Overturns `BP-D5` (loophole binary fetches move from `pack install`-only to launch/apply JIT), widens `skippableMissingPack` to cover `local`-backed entries whose working-tree record does not match an edited ref, and requires sweeping ~55 production error/advice strings and ~47 doc references that treat `yolo pack install` as a prerequisite.

**Start at [§2](#2-jit-pack-resolution-architecture)** — the three reader classes, local-clone resolution, locking, and broker isolation.

**Needs your ruling:** [OQ-JPR1](#OQ-JPR1).

**Reads with:** [`jit-pack-resolution-plan.md`](jit-pack-resolution-plan.md) (the companion plan seed — incomplete while [OQ-JPR1](#OQ-JPR1) is open), [`host-apply-staleness.md`](../reference/host-apply-staleness.md) (the parallel `yolo host apply` JIT launch gate), [`broker-selection-resilience.md`](broker-selection-resilience.md) (settled retry, `BSR-D2`, and [`OQ-BSR1`](broker-selection-resilience.md#OQ-BSR1) broker isolation), [`pack-system.md`](../reference/pack-system.md#fetch-refresh-lock) ([`OQ-PF1`](../reference/pack-system.md#oq-pf1) launch-time git fetch), [`pack-binaries.md`](../reference/pack-binaries.md) (`BP-D4`–`BP-D5` and [`OQ-BP8`](../reference/pack-binaries.md#OQ-BP8)), [`config/validation.md`](../reference/config/validation.md) (`yolo config check` side-effect contract), and [`item-idea-7675e2ad17.txt`](../intake/item-idea-7675e2ad17.txt) (the verbatim saved idea).

---

## 1. Live failure repro and codebase audit

### 1.1 Owner ruling (`JPR-R1`)

Owner ruling (2026-12-09):
> "`yolo pack install` should be just like `yolo host apply`: it should NEVER be needed, everything should work without it. We need an audit just like the `host apply` one (`docs/design/jit-host-launches.md`) to remove every place that requires `yolo pack install` — while keeping `yolo pack install` useful ad hoc to pre-fetch or check things."

*(Note: `docs/design/jit-host-launches.md` graduated into [`docs/reference/host-apply-staleness.md`](../reference/host-apply-staleness.md).)*

### 1.2 Why the live failure happened

When a user updates a pinned fetched pack commit in `~/.config/yolo-jail/config.toml` (for example `mschulkind-oss/tillr` pinned to `36cfeaa4` with `local = "~/code/tillr"`) before the next host launch, four code seams combine to block non-launch readers:

1. **Stale local-copy record falls through silently.** `Store.ResolveWorkingTree` (`internal/packsrc/workingtree.go:79-85`) checks `rec.Ref != ref` against the previous launch's local-copy record. Because the user just edited the ref, `ResolveWorkingTree` returns `(nil, "")` — setting no `WorkingTreeFallback` string — and `config.ResolvePack` (`internal/config/packresolve.go:255-275`) falls through to the pack store (`store.ResolveExisting`), ignoring the configured `entry.Local` clone even when `~/code/tillr` already holds `36cfeaa4`.
2. **Read-only store refuses unchecked-out commits.** `Store.existingFromStore` (`internal/packsrc/store.go:1320-1352`) checks `trees/<commit>/.yolo-tree-complete`. When absent, it returns `packsrc.ErrNotCheckedOut` (`"commit 36cfeaa4 is not checked out in the pack store; the next host launch or yolo pack install checks it out"`), never materializing the tree even when the commit is already in the bare mirror.
3. **`skippableMissingPack` excludes every `local`-backed entry.** `internal/config/missingpack.go:53` returns `false` unconditionally whenever `entry.Local != ""`. As a result, `UserScopeSelectedPacksWithNotes` (`internal/config/vanishedlocalpack.go:74-103`) and `readableBrokerSelection` (`internal/config/readablebrokerselection.go:98-115`) neither invoke `fetchMissingPackNow` nor skip the entry under `ID-14`. *(Note: even once `BSR-D2` from [`broker-selection-resilience.md`](broker-selection-resilience.md#22-local-clone-local-fallback-alignment-with-id-14-bsr-d2) is built, `BSR-D2` triggers only when `out.WorkingTreeFallback != ""`, which is empty here because `rec.Ref != ref` returned `(nil, "")`.)*
4. **Incomplete selection trips every broker and `yolo approve`.** `UserScopeSelectedPacksWithNotes` returns `complete = false`: `gitbroker` (`internal/gitbroker/policy.go:159`) and `ghbroker` (`internal/ghbroker/workingset.go:75`) suspend standing grants (`exit 77`), `approvalStores` (`internal/cli/approvesources.go:34-120`) downgrades every broker store to `ApprovalStatus = "unknown"` (`Revalidate = nil`), and `yolo approve` (`internal/cli/approve.go:408`) exits `6` (`selection unknown`). Meanwhile, `yolo config apply` (`internal/cli/run/liveapply.go:142`) calls `loadAndValidateConfig()` without refreshing packs, and `yolo config check` (`internal/cli/check/configcheck.go:196`) skips the pack and tells the user to run `yolo pack install`.

### 1.3 Complete codebase audit

Auditing `internal/config/`, `internal/packsrc/`, `internal/packload/`, `internal/cli/`, `internal/cli/check/`, `internal/cli/run/`, `internal/gitbroker/`, `internal/ghbroker/`, `internal/brokercore/`, `internal/callbroker/`, `docs/`, and `userguide/` surfaces four distinct categories of `yolo pack install` requirements:

| Category | Audited locations (verified at `8cf41bb4a`) | Current behavior | Target under JIT resolution |
| :--- | :--- | :--- | :--- |
| **1. Non-launch host action & inspection verbs reading `ReadOnlyStore: true`** | `internal/cli/run/liveapply.go:142` (`yolo config apply`), `internal/cli/checkdeps.go:298,399` (`yolo check-deps`), `internal/cli/capturehost.go:637,713` (`yolo capture`), `internal/cli/packbuild.go:206` (`yolo pack build`), `internal/cli/configpromote.go:739` (`yolo config promote`), `internal/cli/activeprovider.go:62,90` (`yolo active-provider`), `internal/cli/allow.go:71` (`yolo allow`), `internal/cli/configwhy.go:121` (`yolo config why`), `internal/cli/packstatuskey.go:33` (`yolo pack status`), `internal/cli/pack.go:1663` (`yolo pack explain`), `internal/config/editvalidation_sources.go:356-405` (`yolo config set\|add\|unset`) | Calls `ResolveExisting` or `UserScopeSelectedPacks` read-only; skips or fails on `ErrNotCheckedOut` / `ErrNotFetched` and directs user to `yolo pack install`. `editvalidation_sources.go` also bypasses `entry.Local`. | JIT-resolve on host: read from `entry.Local` if it holds the commit, else materialize from bare mirror, else bounded fetch under `Store.lockMirror` (never rewriting `packs.lock.json`). |
| **2. Hot-path host brokers & approval readers** | `internal/config/missingpack.go:42,53,119`, `internal/config/missingpackfetch.go:121`, `internal/config/vanishedlocalpack.go:42-116`, `internal/config/readablebrokerselection.go:92`, `internal/config/userselectiongap.go:28`, `internal/gitbroker/policy.go:159`, `internal/ghbroker/workingset.go:75`, `internal/brokercore/timed.go:16`, `internal/callbroker/authority.go:112`, `internal/callbroker/context.go:205`, `internal/callbroker/snapshot_reader.go:94`, `internal/cli/approvesources.go:34`, `internal/cli/approve.go:408` | `EnableMissingPackFetch` handles plain remote packs, but `entry.Local != ""` is excluded from both fetch and `ID-14` skip; `ResolveWorkingTree` silently falls through on `rec.Ref != ref`, flipping all brokers to `exit 77` / `exit 6` (`selection unknown`). | Consult `entry.Local` when it holds the commit; remove blanket `entry.Local != ""` exclusion in `skippableMissingPack`; fetch in line outside `brokerlock.Held()` or skip unrelated missing packs with a loud note. |
| **3. Remaining hard `yolo pack install` requirements** | **Loophole binaries (`BP-D5`):** `internal/cli/packbinaries.go:44`, `internal/cli/check/sections_loopholes.go:157`, `docs/reference/pack-binaries.md:137,227`, `docs/reference/loophole-system.md:452,465`. **Default-branch pins:** `internal/packsrc/lockeddefault.go:17-45`, `internal/config/missingpackfetch.go:142`. **Sourced skills & fork pins:** `internal/packsrc/skillslock.go:41,51`, `internal/packsrc/skillpayload.go:122,339-344,803-829,997`, `internal/packload/forkpin.go:60,65,173`, `internal/cli/preparationscheduler.go:576,755`. | Loophole binaries are fetched *only* by `yolo pack install` (`BP-D5`). Unpinned omitted-ref packs, damaged/missing skill payloads, and missing fork pins all direct the user to run `yolo pack install`. | Overturn `BP-D5`: host launches and `yolo apply`/`host apply` JIT-fetch sha256-verified third-party loophole binaries (`JPR-D5`). JIT-resolve default-ref pins, fork pins, and skill payloads on demand (`JPR-D6`). |
| **4. Diagnostic verbs & advice/doc strings** | `internal/cli/check/configcheck.go:75,185-205` (`yolo config check`), `internal/cli/check/packs.go:282,578-632` (`yolo check`), `internal/cli/check/nextsteps.go:288`, `internal/packsrc/store.go:844,854,1348,1364,1367`, `internal/packsrc/lock.go:113`, `internal/packsrc/refresh.go:251`, `internal/cli/hostapplyremedy.go:171`, `internal/cli/pack.go:2195-2279`; plus 47 hits across 18 files in `docs/` and `userguide/`. | `yolo config check` and `yolo check` skip `ErrNotCheckedOut` / `ErrNotFetched` and tell the user to run `yolo pack install`; ~55 production error/advice strings and docs present `yolo pack install` as a required next step. | Eliminate `ErrNotCheckedOut` completely via zero-write temp checkout from local clone or bare mirror; settle offline vs JIT fetch for truly absent remotes via [OQ-JPR1](#OQ-JPR1); rewrite advice and docs so `yolo pack install` is strictly optional. |

---

## 2. JIT pack-resolution architecture

The design separates the **pure resolution policy** (which source tier answers for a given reader class and entry) from the **effectful shell** (git local-clone inspection, `Store.lockMirror`, `Store.Materialize`, remote fetch, and loophole binary download).

### 2.1 Three reader classes and one resolution policy (`JPR-D1`)

Every host-side pack reader belongs to exactly one of three explicit classes:

| Reader class | Callers | Local clone (`entry.Local`) | Bare mirror (commit present, tree missing) | Remote absent from disk | `packs.lock.json` writes |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **1. Launch & host action verbs** | `yolo` (jail launch), `yolo host`, `yolo apply`, `yolo host apply`, `yolo config apply`, `yolo check-deps`, `yolo capture`, `yolo pack build`, `yolo pack status`, `yolo pack explain`, `yolo pack skills`, `yolo config set\|add\|unset\|why\|promote`, `yolo active-provider`, `yolo allow` | Active working tree when launch record matches (`LPC-D14`); otherwise read commit directly from `entry.Local` if present (`JPR-D2`). | Materialize `trees/<commit>/` on demand under `Store.lockMirror`. | Bounded JIT fetch under `Store.lockMirror` (host only; `config.InJail()` never fetches). | Launches and explicit `pack install`/`update` update `packs.lock.json`; non-launch verbs do **not** update existing pins so the next launch's `"Fetched pack"` / `"Updated pack"` disclosure stays loud (`JPR-D7`). |
| **2. Hot-path host brokers & approvals** | `git-broker`, `github-broker`, `callbroker`, `brokercore.SelectedTimedLimit`, `yolo approve`, `yolo access` | Same as Class 1 (staged into per-call temp dir via `WorkingTreeDir` for long-lived daemons). | Materialize `trees/<commit>/` on demand under `Store.lockMirror` when `!brokerlock.Held()`, or temp checkout from mirror when `brokerlock.Held()`. | In-line JIT fetch via `fetchMissingPackNow` when `!brokerlock.Held()`; if fetch fails or `brokerlock.Held()`, skip unrelated pack under `ID-14` with a loud note (`JPR-D4`). | Never writes `packs.lock.json`. |
| **3. Diagnostic verbs** | `yolo config check`, `yolo check` | Read commit from `entry.Local` into a private temporary directory removed on exit (zero persistent writes, zero network). | Read commit from bare mirror into a private temporary directory removed on exit (zero persistent writes, zero network). | **Pending [OQ-JPR1](#OQ-JPR1)** (whether `yolo config check` / `yolo check` skip or bounded-fetch when neither local clone nor bare mirror holds the commit). | Never writes `packs.lock.json`. |

**In-jail invariant:** Whenever `config.InJail()` is true, all three classes operate strictly read-only against the jail's staged pack tree and never attempt mirror mutations or network fetches.

### 2.2 Local-clone-aware resolution and eliminating `ErrNotCheckedOut` (`JPR-D2`)

`ErrNotCheckedOut` exists today only because `Store.ResolveExisting` refuses to check out a commit that is already present in the local bare mirror, and `config.ResolvePack` ignores `entry.Local` whenever `ResolveWorkingTree`'s launch record does not match the current ref.

Under `JPR-D2`, resolving a Git pack entry on the host follows a strict four-tier fallback ladder:

1. **Active working tree (`LPC-D14`):** When `entry.Local != ""` and `ResolveWorkingTree` matches the launch record (`CopyWorkingTree`, same clone/ref/dirty posture), stage from the working tree as today.
2. **Local-clone committed tree (zero network):** When `entry.Local != ""` did not match a working-tree record (including `rec == nil` or `rec.Ref != ref` after editing a pinned commit in `config.toml`), probe `entry.Local` read-only (`git -C <local> rev-parse --verify <ref>^{commit}` with `GIT_OPTIONAL_LOCKS=0` and fsmonitor disabled). If the local clone holds that commit:
   - Materialize the immutable tree for that commit (for Class 1/2 writing readers, into `trees/<commit>/` under `Store.lockMirror`; for Class 3 / `ReadOnlyStore` / `brokerlock.Held()` readers, into a caller-owned temporary directory removed on exit).
   - Apply the same subdir and escaping-symlink confinement rules (`packstage`) as a fetched tree (`LPC-D13`), never following symlinks outside the pack root.
   - `editvalidation_sources.go` (`selectedFetchedPackRoot`) routes through this same seam instead of bypassing `entry.Local`.
3. **Existing bare mirror (zero network):** If the commit is already present in the bare mirror (`Store.storeCommit`), materialize `trees/<commit>/` under `Store.lockMirror` (Class 1/2 when `!brokerlock.Held()`) or into a private temporary directory (Class 3 / `brokerlock.Held()`). **`ErrNotCheckedOut` is no longer returned on the host for any commit present in the mirror or `entry.Local`.**
4. **Bounded remote fetch:** Only when neither `entry.Local` nor the bare mirror holds the commit does a Class 1/2 host reader fetch the missing ref into the bare mirror under `Store.lockMirror` and materialize `trees/<commit>/`.

### 2.3 Concurrency locking and deadlock freedom (`JPR-D3`)

Parallel launches, background host brokers, and ad-hoc CLI verbs (`yolo config apply`, `yolo approve`, `yolo check`) routinely run concurrently against the same `~/.local/share/yolo-jail/packs/` store.

- **One lock per mirror (cross-process):** All mirror fetches and `trees/<commit>/` materializations serialize on the existing exclusive flock `<PacksDir>/locks/<mirrorSlug(repo)>.lock` (`Store.lockMirror` in `internal/packsrc/refresh.go:1103`).
- **In-process coalescing:** Concurrent goroutines within one host broker daemon requesting the same `(name, source, packsDir)` share one in-flight fetch via `missingFetchMu` (`internal/config/missingpackfetch.go`), rather than piling up on the flock.
- **Lock-free warm reads:** `checkoutTree` writes into `trees/<commit>/` under `Store.lockMirror` and creates `.yolo-tree-complete` only after the tree is complete. Once `.yolo-tree-complete` exists, readers return immediately with zero locking because commits are immutable.
- **Strict lock-ordering rule (forbidden behavior):** No code path may acquire `Store.lockMirror` or perform network I/O while `brokerlock.Held()` is true (`internal/brokerlock`). If a broker authority check runs inside a broker store transaction and encounters an unmaterialized commit, it either reads from `entry.Local` / bare mirror into a private temp dir (zero mirror lock, zero network) or skips the unrelated missing pack under `ID-14` (`JPR-D4`), leaving the next lock-free check to populate the store.
- **Local-clone read safety:** Every `git -C <local>` invocation sets `GIT_OPTIONAL_LOCKS=0` and disables fsmonitor so yolo never contends with the user's own `git` commands in their checkout.

### 2.4 Hot-path broker and `yolo approve` isolation (`JPR-D4`)

Extending [`ID-14`](../reference/git-broker.md#ID-14) and [`broker-selection-resilience.md`](broker-selection-resilience.md) (`BSR-D1`–`BSR-D5`, [`OQ-BSR1`](broker-selection-resilience.md#OQ-BSR1)):

- **Remove the blanket `entry.Local != ""` exclusion in `skippableMissingPack` (`internal/config/missingpack.go:53`).** When a `local`-backed fetched pack cannot be resolved from its working tree *or* its local clone's committed tree (`JPR-D2`) and falls back to origin's pack store, an absent artifact (`ErrNotFetched`, `ErrNotCheckedOut`, `ErrRevisionMissing`, `ErrDefaultRefUnavailable`) is eligible for in-line fetch (`fetchMissingPackNow`, outside `brokerlock.Held()`) and, if that fetch fails or is deferred under `brokerlock.Held()`, for `ID-14` skipping with a loud note.
- **Default-ref packs without a saved pin:** When an omitted-ref (`AllowDefaultRef`) pack has no pin in `packs.lock.json` yet, brokers never fail unrelated sources: `ErrDefaultRefUnavailable` is skipped under `ID-14` with a loud note naming the pack, leaving the next launch (or JIT verb) to record the pin.
- **All `ID-14` security guards stay intact:** Never skip an embedded/shipped pack, a pack named like a shipped pack (`namedLikeAShippedPack`), a duplicate-named pack entry, a pack needed for a selected profile (`skippedProfileProblem`), or the broker's *own* declaring pack.
- **Result:** Updating an unrelated pack's commit pin (with or without `local = "..."`) can never flip `git-broker`, `github-broker`, `callbroker`, `brokercore.SelectedTimedLimit`, or `yolo approve` to `selection unknown` (`exit 6`) or drop standing grants (`exit 77`).

### 2.5 JIT fetch for third-party loophole binaries (`JPR-D5`)

[`BP-D5`](../reference/pack-binaries.md#BP-D5) currently states that `yolo pack install` is the only command that downloads declared loophole binaries, leaving a newly selected third-party pack's loophole inert at launch until the user runs `yolo pack install`.

Under `JPR-R1`, `JPR-D5` overturns `BP-D5`:

- **Trigger:** Host launches (`yolo`, `yolo host`), `yolo apply`, and `yolo host apply` JIT-fetch any missing loophole binary declared by a selected third-party pack whose `sha256` is absent from the digest-keyed binary cache.
- **Security boundary preserved unchanged (`BP-D1`–`BP-D4`, [`OQ-BP8`](../reference/pack-binaries.md#OQ-BP8)):** Every download still enforces HTTPS-only at every hop, the size ceiling, mandatory `sha256` verification before atomic rename into the digest-keyed cache outside every jail mount, and non-suppressible launch disclosure. Official packs still declare zero binaries ([`OQ-BP8`](../reference/pack-binaries.md#OQ-BP8), `BP-D32`).
- **Failure path:** If the host is offline or the download fails, the launch reports the exact URL, error, and that the loophole is inert (never silently running an unverified binary and never demanding `yolo pack install` as a prerequisite when online).

### 2.6 Default-ref pins, fork pins, skill payloads, and the optional role of `yolo pack install` (`JPR-D6`)

- **Default-ref packs (`AllowDefaultRef`):** Class 1 host verbs that encounter an omitted-ref pack with no entry in `packs.lock.json` resolve the remote default branch and record the pin under `Store.WithLock` (emitting the disclosure line) instead of refusing with `"Run yolo pack install to save one"`.
- **Fork pins and sourced skill payloads:** Already fetched at launch (`ensureForkPins`, `ResolveSelectedSkillPayloads(..., true)`); host verbs that need them materialize them on demand rather than failing with `"run yolo pack install"`. Damaged/symlinked payload directories still fail closed with actionable repair steps, without implying `yolo pack install` is required on the happy path.
- **Retained role of `yolo pack install`:** `yolo pack install` stays a first-class, **strictly optional** ad-hoc command to:
  1. Pre-fetch all configured Git packs, third-party loophole binaries, fork pins, and sourced skill payloads ahead of time (for example before going offline).
  2. Verify network reachability and SSH/credential prompts interactively at a terminal.
  3. Prune lockfile entries for packs/forks removed from config.
  4. Force-refresh a re-pointed immutable tag (alongside `yolo pack update`).
- **Message and doc sweep:** Every production error, warning, skip note, and doc/userguide sentence audited in [§1.3](#13-complete-codebase-audit) is updated so `yolo pack install` is never presented as a required step to unblock a normal workflow.

### 2.7 Trust and security invariants (`JPR-D7`)

- **No silent trust-boundary widening ([`OQ-TP9`](../reference/trust-paths.md#OQ-TP9)):** JIT resolution only ever fetches packs already declared in host user-scope `~/.config/yolo-jail/config.toml` (and `config.d/*.toml`). Workspace configs still cannot add remote packs (`workspacescopeguard.go`).
- **No swallowed launch disclosures:** Non-launch JIT fetches populate the content-addressed mirror and `trees/<commit>/` cache without overwriting existing `packs.lock.json` pins, so the next host launch still compares against the previous pin and prints `"Fetched pack …"` / `"Updated pack …"` before running host code.
- **Immutable pins stay frozen ([`OQ-PF1`](../reference/pack-system.md#oq-pf1)):** JIT resolution fetches a commit SHA or tag only when it is *absent* from the local store; a cached tag is never silently re-fetched to follow an upstream force-push (that remains an explicit `yolo pack update` / `yolo pack install` act).
- **Confinement parity (`LPC-D13`):** Materializing a commit from `entry.Local` enforces the exact same no-escaping-symlink and subdir checks as materializing from origin's bare mirror.

---

## 3. Failure paths, degenerate inputs, and observability

| Scenario | Behavior | Observable signal |
| :--- | :--- | :--- |
| **Empty `packs = []` or only embedded packs** | Zero git subprocesses, zero mirror locks, zero network calls. | No pack-fetch lines; unchanged latency. |
| **Host is offline; commit already in `entry.Local` or bare mirror** | Succeeds cleanly with zero network traffic (Class 1/2/3). | No error or skip; normal output. |
| **Host is offline; commit absent from `entry.Local` and bare mirror** | **Class 1 (launch/action):** fails closed naming the pack, ref, and git transport error (with optional `yolo pack install` / retry guidance once online). **Class 2 (brokers):** skips unrelated pack under `ID-14` with a loud note; keeps `git`/`github` grants and `yolo approve` live. **Class 3 (diagnostic):** governed by [OQ-JPR1](#OQ-JPR1). | Exact pack name, ref, and unwrapped git error on stderr / broker note / `yolo history`. |
| **`entry.Local` directory missing, dirty, or lacks the pinned commit** | Falls through cleanly from tier 2 to tier 3 (bare mirror) and tier 4 (remote fetch); never aborts a host verb or broker just because `entry.Local` is absent or behind origin. | Disclosed only when a fallback fetch also fails or when `ResolveWorkingTree` explicitly fell back. |
| **Two parallel verbs/launches need the same unmaterialized commit** | Serialized on `Store.lockMirror` (and coalesced in-process via `missingFetchMu`). Second caller observes `.yolo-tree-complete` immediately upon lock release without re-fetching or clobbering. | Optional wait notice if lock contention exceeds the existing wait threshold; zero `RemoveAll` races. |
| **Corrupt `packs.lock.json` or `skills.lock.json`** | Fails closed naming the corrupt lockfile path and that removing it lets the next launch regenerate it (never claiming only `yolo pack install` can regenerate it). | Clear error naming exact file path. |
| **In-jail invocation (`config.InJail() == true`)** | Strictly read-only against staged pack trees; zero network, zero store writes. | Same in-jail skip/refusal wording as today. |

### What done looks like

- Editing a pinned fetched pack commit in `~/.config/yolo-jail/config.toml` (with or without `local = "..."`) and immediately running `yolo config apply`, `yolo check-deps`, `yolo approve`, `git push` (via `git-broker`), or `gh` (via `github-broker`) succeeds with zero `ErrNotCheckedOut` errors, zero `selection unknown` (`exit 6`) refusals, and zero dropped standing grants (`exit 77`) — without running `yolo pack install`.
- Adding a third-party pack with a declared loophole binary and launching a jail downloads and sha256-verifies the binary on launch without requiring `yolo pack install`.
- `yolo pack install` continues to work ad hoc to pre-fetch all configured packs/binaries/forks/skills and report their status.
- Deterministic, event-driven tests (no wall-clock sleeps) pin five core behaviors:
  - local-clone commit resolution when `rec.Ref != ref`;
  - concurrent mirror checkout and fetch locking across two callers;
  - `git-broker`, `github-broker`, and `yolo approve` staying live when an unrelated `local`-backed pack advances its pin;
  - `yolo config apply` and `yolo check-deps` JIT-resolving an unchecked-out pin;
  - third-party loophole binary JIT fetch on launch.

---

## 4. Non-goals and risks

### Non-goals

- **Removing `yolo pack install`.** It stays useful ad hoc for offline warm-up, pre-fetching, and lockfile pruning (`JPR-R1`).
- **Auto-following re-pointed immutable tags at launch.** Tags remain frozen by default ([`OQ-PF1`](../reference/pack-system.md#oq-pf1)); moving a re-pointed tag stays an explicit `yolo pack update` / `yolo pack install` action.
- **Allowing workspace configs to select remote packs.** User-scope pack ownership ([`OQ-TP9`](../reference/trust-paths.md#OQ-TP9)) is unchanged.
- **Re-implementing [`broker-selection-resilience.md`](broker-selection-resilience.md).** Bounded retry (`BSR-D1`), unreadable-manifest skipping (`BSR-D4`), and live-broker config syntax fallback (`BSR-D5`) remain owned by [`broker-selection-resilience.md`](broker-selection-resilience.md); this design composes directly with them and closes the `rec.Ref != ref` + `entry.Local != ""` gap that `BSR-D2` alone did not cover.

### Risks and mitigations

| Risk | Mitigation |
| :--- | :--- |
| **Swallowing launch `"Fetched pack"` / `"Updated pack"` disclosures** if non-launch JIT fetches update `packs.lock.json`. | Non-launch JIT fetches populate only the content-addressed mirror and `trees/<commit>/` cache and never overwrite existing pins in `packs.lock.json` (`JPR-D7`). |
| **Deadlock or stall in host brokers** if a broker takes `Store.lockMirror` or blocks on network while holding a broker store lock. | Enforce `!brokerlock.Held()` before any mirror lock or network fetch (`JPR-D3`), matching `missingpackfetch.go` and `BSR-D1`. |
| **Escaping symlinks in `entry.Local`** bypassing fetched-pack confinement when reading a commit from a local clone. | Read committed trees from `entry.Local` via git tree objects / `packstage` confinement (`LPC-D13`), never following symlinks outside the pack root (`JPR-D2`). |
| **Latency regression in `yolo config check`** (which runs automatically after every `yolo config set\|add\|unset`). | Eliminating `ErrNotCheckedOut` uses local-only git objects (mirror or `entry.Local`, milliseconds); network fetches for genuinely absent remotes are gated on [OQ-JPR1](#OQ-JPR1). |

---

## 5. Open Questions

1. 💬 **OQ-JPR1: When a newly pinned remote pack commit is absent from BOTH the bare mirror AND any configured `local` clone, should diagnostic verbs (`yolo config check` and `yolo check`) stay offline or perform a bounded JIT fetch?**

   Note that whenever the commit *is* already in the bare mirror or in a configured `local` clone (including the `~/code/tillr` repro), both `yolo config check` and `yolo check` will resolve it into a private temporary directory with zero network and zero persistent writes regardless of this ruling — eliminating `ErrNotCheckedOut` completely. This question is solely about the genuinely uncached remote case, where [`docs/reference/config/validation.md`](../reference/config/validation.md#effects)'s standing rule (*`yolo config check` makes no persistent writes and runs no network*) collides with the goal of eliminating every `yolo pack install` skip after editing a remote pin.

   - **Option A (Offline `yolo config check`, JIT-fetch `yolo check`):** Keep `yolo config check` strictly offline and side-effect-free (preserving fast post-edit validation after `yolo config set|add`): if a newly pinned remote commit is not on disk yet, skip only that pack's declaration checks with a non-blocking note naming the next launch or `yolo check` (never presenting `yolo pack install` as required). Meanwhile, `yolo check` (full host readiness check) performs a bounded JIT fetch into the content-addressed pack store (never writing `packs.lock.json`), so `yolo check` validates newly pinned packs in one shot.
   - **Option B (Bounded JIT fetch in both `yolo config check` and `yolo check`):** Both commands perform a bounded JIT fetch on the host into the content-addressed mirror/tree cache (under `Store.lockMirror`, never writing `packs.lock.json` or `config.toml`), so editing a remote pin and immediately running `yolo config check` validates the pack with zero skips; only in-jail runs skip.
   - **Option C (Strictly offline in both `yolo config check` and `yolo check`):** Neither diagnostic verb touches the network; both read from `entry.Local` or the bare mirror (eliminating `ErrNotCheckedOut`), and both skip genuinely absent remotes noting that the next launch (or optional `yolo pack install`) will fetch them.

   <!-- vantage: question id=OQ-JPR1 leaning="Option A — keep yolo config check strictly fast, offline, and side-effect-free (still eliminating ErrNotCheckedOut via zero-write local-clone/mirror reads), and let yolo check JIT-fetch genuinely absent remotes." -->

   _Leaning:_ Option A — keep `yolo config check` strictly fast, offline, and side-effect-free (still eliminating `ErrNotCheckedOut` via zero-write local-clone/mirror reads), and let `yolo check` JIT-fetch genuinely absent remotes.

   **Answer:**
   > _(empty — fill in when decided)_

---

## 6. Decision Ledger

`JPR-R1` records the owner's 2026-12-09 ruling verbatim. All `JPR-D1`–`JPR-D7` rows are **designer's decisions** implementing `JPR-R1` within standing rulings ([`OQ-PF1`](../reference/pack-system.md#oq-pf1), [`OQ-TP9`](../reference/trust-paths.md#OQ-TP9), `ID-14`, [`OQ-BSR1`](broker-selection-resilience.md#OQ-BSR1), `LPC-D13`, `BP-D4`, [`OQ-BP8`](../reference/pack-binaries.md#OQ-BP8)); the owner may overturn any of them.

| ID | Ruling / Decision | Date | Source | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="JPR-R1"></a>`JPR-R1` | **`yolo pack install` is never required; everything works without it while keeping it useful ad hoc.** Verbatim (2026-12-09): *"`yolo pack install` should be just like `yolo host apply`: it should NEVER be needed, everything should work without it. We need an audit just like the `host apply` one (`docs/design/jit-host-launches.md`) to remove every place that requires `yolo pack install` — while keeping `yolo pack install` useful ad hoc to pre-fetch or check things."* | 2026-12-09 | Owner ruling | No |
| <a id="JPR-D1"></a>`JPR-D1` | **Designer's decision (reversible by owner):** Partition host pack readers into three explicit classes — Launch & host action verbs (JIT resolve/materialize/fetch), Hot-path brokers & approvals (JIT resolve + `ID-14` skip), and Diagnostic verbs (zero-write local-clone/mirror reads; remote fetch pending [OQ-JPR1](#OQ-JPR1)) — with `config.InJail()` strictly read-only across all three. | 2026-12-10 | Designer decision implementing `JPR-R1` | No |
| <a id="JPR-D2"></a>`JPR-D2` | **Designer's decision (reversible by owner):** Eliminate `ErrNotCheckedOut` on the host via a four-tier fallback ladder: (1) active working tree (`LPC-D14`), (2) committed tree read from `entry.Local` when the clone holds the requested commit (even when `rec.Ref != ref`), (3) on-demand checkout from the bare mirror (into `trees/<commit>/` under `Store.lockMirror`, or a private temp dir for side-effect-free/`brokerlock.Held()` readers), (4) bounded remote fetch. Route `editvalidation_sources.go` through this same seam. | 2026-12-10 | Designer decision implementing `JPR-R1` | No |
| <a id="JPR-D3"></a>`JPR-D3` | **Designer's decision (reversible by owner):** Serialize all cross-process mirror fetches and `trees/<commit>/` checkouts on `Store.lockMirror`, coalesce concurrent in-process fetches via `missingFetchMu`, keep warm `.yolo-tree-complete` reads lock-free, pass `GIT_OPTIONAL_LOCKS=0` on `entry.Local`, and forbid acquiring `Store.lockMirror` or touching the network while `brokerlock.Held()` is true. | 2026-12-10 | Designer decision implementing `JPR-R1` | No |
| <a id="JPR-D4"></a>`JPR-D4` | **Designer's decision (reversible by owner):** Remove the blanket `entry.Local != ""` exclusion in `skippableMissingPack` so a `local`-backed pack whose commit is absent from its clone and store can be fetched in line (outside `brokerlock.Held()`) or skipped under `ID-14` with a loud note — never flipping `git-broker`, `github-broker`, `callbroker`, `brokercore.SelectedTimedLimit`, or `yolo approve` to `selection unknown` (`exit 6` / `exit 77`). Keep all `ID-14` security guards intact. | 2026-12-10 | Designer decision implementing `JPR-R1` | No |
| <a id="JPR-D5"></a>`JPR-D5` | **Designer's decision (reversible by owner):** Overturn `BP-D5`: host launches (`yolo`, `yolo host`), `yolo apply`, and `yolo host apply` JIT-fetch missing sha256-verified loophole binaries for selected third-party packs using the existing `BP-D4` digest-keyed cache, HTTPS-only, size-bounded, verified-rename boundary. Official packs remain binary-free ([`OQ-BP8`](../reference/pack-binaries.md#OQ-BP8), `BP-D32`). | 2026-12-10 | Designer decision implementing `JPR-R1` | No |
| <a id="JPR-D6"></a>`JPR-D6` | **Designer's decision (reversible by owner):** JIT-resolve unpinned default-ref packs, fork pins, and sourced skill payloads on demand in host verbs; keep `yolo pack install` strictly as an optional ad-hoc pre-fetch, verification, lockfile-pruning, and re-pointed-tag refresh command; sweep every error/advice string and doc so no happy path presents `yolo pack install` as required. | 2026-12-10 | Designer decision implementing `JPR-R1` | No |
| <a id="JPR-D7"></a>`JPR-D7` | **Designer's decision (reversible by owner):** Preserve all trust invariants: host user-scope pack selection only ([`OQ-TP9`](../reference/trust-paths.md#OQ-TP9)), non-launch JIT fetches never overwrite existing pins in `packs.lock.json` (preserving launch `"Fetched pack"` / `"Updated pack"` disclosures), cached immutable tags stay frozen ([`OQ-PF1`](../reference/pack-system.md#oq-pf1)), and `entry.Local` committed-tree reads enforce `LPC-D13` symlink confinement. | 2026-12-10 | Designer decision implementing `JPR-R1` | No |

---

## 7. Queue hand-off

### Route JIT pack resolution design into build items

Updating a pinned fetched pack commit in user config today blocks non-launch host verbs and flips live brokers and `yolo approve` to `selection unknown` until the user manually runs `yolo pack install`, even when a local clone already holds the commit. Because diagnostic verbs (`yolo config check` and `yolo check`) have a genuine policy trade-off between staying strictly offline and JIT-fetching genuinely uncached remote pins ([OQ-JPR1](#OQ-JPR1)), this design-seat item waits on that single owner ruling, then folds the answer into this document, expands the companion implementation plan, and cuts the settled build items.

- **Outcomes:**
  - Fold the owner's ruling on [OQ-JPR1](#OQ-JPR1) into the normative design and Decision Ledger and mark the design accepted.
  - Expand the companion implementation plan seed against the live tree with file maps, concurrency tests, and verification gates.
  - Declare the bounded build items covering JIT store/local-clone resolution, broker isolation, host verbs, loophole binaries, and message/doc sweeps.
- **Agent Details:**
  - **Ref:** [`docs/design/jit-pack-resolution.md`](jit-pack-resolution.md), [`docs/design/jit-pack-resolution-plan.md`](jit-pack-resolution-plan.md), [`docs/intake/item-idea-7675e2ad17.txt`](../intake/item-idea-7675e2ad17.txt).
  - **Where:** `docs/design/jit-pack-resolution.md`, `docs/design/jit-pack-resolution-plan.md`, `docs/plans/roadmap.md`.
  - **Verify:** `uvx vantage-check check --strict docs/design/jit-pack-resolution.md docs/design/jit-pack-resolution-plan.md docs/plans/roadmap.md` and `uvx vantage-check index` report zero errors and zero open questions on `jit-pack-resolution.md`.

<!-- tillr: item id="item-design-jit-pack-resolution" seat="design" paths="docs/design/jit-pack-resolution.md,docs/design/jit-pack-resolution-plan.md,docs/plans/roadmap.md" from="item-idea-7675e2ad17" prose="2" -->

- **c1:** Fold the owner's ruling on [OQ-JPR1](#OQ-JPR1) into the normative body and Decision Ledger of `docs/design/jit-pack-resolution.md`, updating frontmatter to `status: accepted` and `stage: DECIDED`.
- **c2:** Promote `docs/design/jit-pack-resolution-plan.md` from a design seed to a complete implementation plan with file map, reuse points, verification gates, and bounded build tasks.
- **c3:** Update `docs/plans/roadmap.md` to reflect the settled design and link the completed plan, with `uvx vantage-check check --strict` passing on all touched docs.
