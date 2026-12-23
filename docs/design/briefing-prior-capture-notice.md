---
title: "Only launches reusing a prior cached capture should add a briefing notice"
date: 2026-12-23
status: accepted
stage: DECIDED
planning-actions: none
next: "Build the narrowed briefing predicate and tests in internal/jailcontent and internal/cli/run under the filed request"
tags: [briefings, capture-builds, patched-forks, pi-extensions, observability]
summary: "Narrows the 1-line YOLO Environment briefing capture-build notice so it fires only for entries actively running a prior cached capture rather than the requested build, keeping non-cached statuses in yolo describe and yolo pack ls without bloating the briefing."
---

# Only launches reusing a prior cached capture should add a briefing notice

**Status:** 2026-12-23. Nothing in this design is built. Checked against `main` at `7fbbc661e`.

> **In short.** The YOLO Environment briefing alert for fork and extension capture builds should
> fire only when a launch actually runs a prior cached capture in place of the requested build,
> not on every non-`current` status.

**Why it matters.** Today the alert triggers on `not-built`, `skipped`, `failed`, and non-cache
`fallback` entries that run no prior cached capture, adding noise to the agent briefing on
launches that never fell back to an older capture.

**The shape.** Keep the full per-entry status collection and `<workspace>/.yolo/capture-builds.json`
record unchanged for `yolo describe` and `yolo pack ls`, and narrow the pure briefing-alert
predicate and its 1-line label in `internal/jailcontent`.

**Cost.** Launches with only `skipped`, `not-built`, `failed`, or non-cache `fallback` entries no
longer carry a capture-build line in the agent briefing; operators and agents inspect those
statuses via `yolo describe` and `yolo pack ls`.

**Needs your ruling:** None. Every decision here is the designer's, made from an operator request;
the owner may overturn any row of the [Decision Ledger](#6-decision-ledger).

**Reads with:** [`agent-briefings.md`](../reference/agent-briefings.md) (how the YOLO Environment
briefing is composed and staged), [`patched-forks.md`](../reference/patched-forks.md) (patched-fork
recovery hatches and holds), and [`pi-extensions.md`](../reference/pi-extensions.md) (patched and
captured extension recovery and fatal-by-default rules).

**Scope note.** This design covers only the briefing-notice share (`briefing-prior-capture-only`).
Per-entry CLI introspection in `yolo describe` and `yolo pack ls` (`cli-introspection`) is already
landed, and removing the out-of-scope capture-build section and doc-comment mention from
`yolo programs ls` belongs to sibling part `programs-ls-revert`. The build is carried by the filed
request, so `planning-actions: none` keeps this document from creating a second item for the same
work.

---

## 1. What exists and why the predicate is too wide

On every fresh host launch (except sealed builds), the launch shell in
`internal/cli/run` resolves the status of each configured fork and patched or captured extension
into a slice of `CaptureBuildStatus` entries. It is the **sole writer** of
`<workspace>/.yolo/capture-builds.json`, which `yolo describe` and `yolo pack ls` read inside the
jail. That same slice feeds the pure briefing composer in `internal/jailcontent`, and an attach
re-composes the briefing from the running jail's applied snapshot.

Today, the briefing alert skips only empty and `"current"` statuses. Any other status produces a
`⚠ **Fallback/skipped fork or capture builds:**` line in the YOLO Environment briefing:

| Status emitted by launch | Active build running | Runs a prior cached capture? | Today | Desired |
| :--- | :--- | :--- | :--- | :--- |
| `current` | Requested build (`ActiveSHA == RequestedSHA`) | No | Omitted | Omitted |
| `not-built` | None (or stale series/recipe not delivered as cached-good) | No | Emitted | Omitted |
| `skipped` | None (`YOLO_SKIP_EXTENSIONS`) or unmodified upstream (`YOLO_SKIP_PATCHES`) | No | Emitted | Omitted |
| `failed` | None (`ActiveSHA == ""`) | No | Emitted | Omitted |
| `fallback` | None; raw pack `fallback` entry substituted (e.g. upstream `npm:` package) | No | Emitted | Omitted |
| `cached-good` | Prior cached good build under a recovery hatch or alongside a patch failure | Yes (when `ActiveSHA != ""`) | Emitted | Emitted |
| `held` | Cached good build held by `agent_updates`, walk-back, unreachable upstream, or SHA mismatch | Only when `ActiveSHA != ""` and `RequestedSHA != ""` and `ActiveSHA != RequestedSHA` | Always emitted | Emitted only on SHA mismatch |

Three concrete consequences make the current predicate wrong against the request:

- **No-prior-capture statuses leak into the briefing.** A skipped extension (`YOLO_SKIP_EXTENSIONS`),
  skipped patch series (`YOLO_SKIP_PATCHES`), unbuilt entry (`not-built`), failed entry (`failed`),
  or unmodified extension using its raw `fallback` entry (`fallback`) runs no prior cached capture,
  yet still emits a briefing alert.
- **Unmoved holds bloat routine offline or policy-held launches.** A `held` entry whose running
  cached build already matches the last known requested SHA (or has no resolved requested SHA) is
  not running a prior capture in place of a different requested build.
- **The alert heading names `skipped` builds.** Once skipped entries leave the briefing notice,
  the `Fallback/skipped` label is inaccurate.

## 2. Architecture: pure predicate, unchanged writer

The change preserves a strict split between the effectful host launch shell and the pure briefing
formatter:

- **Effectful host shell (`internal/cli/run`, unchanged):** `launchCaptureBuildStatuses` continues
  to collect every configured fork and patched/captured extension with its full status, SHAs,
  hatch or fallback name, and build-log pointer/summary, and remains the sole writer of
  `<workspace>/.yolo/capture-builds.json`. Sealed builds continue to clear `CaptureBuilds` to `nil`.
  Attaches continue to carry the running jail's applied `CaptureBuilds` snapshot.
- **Pure briefing predicate and formatter (`internal/jailcontent`, narrowed):** A pure helper
  evaluates each `CaptureBuildStatus` with no I/O or global state, keeps only entries actively
  running a prior cached capture, and formats either `nil` (no section) or the 1-line notice.

Concurrency cannot arise in the predicate because it reads an immutable slice constructed once per
launch or attach.

## 3. Exact predicate and degenerate inputs

An entry `b` qualifies for the YOLO Environment briefing notice if and only if one of these two
conditions holds:

1. **`b.Status == "cached-good"` and `b.ActiveSHA != ""`.** The launch explicitly ran a prior cached
   good build (via `YOLO_USE_CACHED_GOOD`, `YOLO_ALLOW_PATCH_FAILURES`,
   `YOLO_ALLOW_OLDER_UPSTREAM`, or alongside a recorded patch failure). Requiring a non-empty
   `ActiveSHA` guards against synthetic or malformed records that claim `cached-good` without an
   active build. Even when `ActiveSHA == RequestedSHA`, a `cached-good` launch can still be reusing
   a prior cached build from an older patch series or recipe on the same upstream commit, so
   `cached-good` with a non-empty `ActiveSHA` always qualifies.
2. **`b.Status == "held"` and `b.ActiveSHA != ""` and `b.RequestedSHA != ""` and
   `b.ActiveSHA != b.RequestedSHA`.** The jail is running a prior cached good build at `ActiveSHA`
   while a different commit `RequestedSHA` was requested or observed (walk-back hold,
   `agent_updates` hold after upstream moved ahead, offline hold after an earlier check saw a newer
   tip, or any other delivered/requested SHA mismatch).

Every other case is excluded and produces no entry in the briefing notice:

- Empty or `nil` `CaptureBuilds` slice: returns `nil`.
- All-`current` entries: returns `nil`.
- `""`, `"not-built"`, `"skipped"`, `"failed"`, `"fallback"`, `"pending"`, or any unknown status
  string: excluded, regardless of whether `ActiveSHA` or `RequestedSHA` is populated (this notably
  excludes `YOLO_SKIP_PATCHES`, which sets `Status = "skipped"` while running unmodified upstream).
- `"cached-good"` with `ActiveSHA == ""`: excluded.
- `"held"` with `ActiveSHA == ""`, `RequestedSHA == ""`, or `ActiveSHA == RequestedSHA`: excluded.
- **Mixed slices** (both qualifying and non-qualifying entries present): only the qualifying
  entries appear in the briefing line, in input order. Non-qualifying entries remain visible in
  `<workspace>/.yolo/capture-builds.json`, `yolo describe`, and `yolo pack ls`.

## 4. One-line notice format

When zero entries qualify, the formatter returns `nil` and adds no lines to the briefing.

When one or more entries qualify, the formatter returns a single non-empty Markdown line followed
by one empty line (matching the existing briefing alert layout):

```text
⚠ **Prior cached fork or capture builds:** `<key>` (<detail>); `<key2>` (<detail2>). Run `yolo describe --json` or `yolo pack ls` for details.
```

Each entry's `<detail>` is formatted as:

- Base token: `b.Status` (`cached-good` or `held`).
- Optional hatch clause: when `b.Hatch != ""`, append `` via `<hatch>` ``. The `Fallback` field is
  only populated for `status == "fallback"`, which never qualifies, so the formatter does not emit
  a fallback clause.
- SHA clause: append `: ` followed by comma-separated SHA items:
  - Always ``running `<shortActive>` `` (guaranteed non-empty by the predicate).
  - Whenever `b.RequestedSHA != ""`, append ``requested `<shortRequested>` `` — including when
    `b.RequestedSHA == b.ActiveSHA` on a `cached-good` entry, so the line always names both running
    and requested SHAs whenever both are known. When `b.RequestedSHA == ""`, omit the requested item
    rather than printing empty backticks.
- Short SHA rule: unchanged — truncate SHAs longer than 8 characters to their first 8 characters;
  keep shorter SHAs intact.

Keeping all qualifying entries on one semicolon-separated line preserves the briefing's compact
budget regardless of how many entries qualify.

## 5. Invariants, existing state, and what done looks like

**Forbidden behavior and unchanged invariants:**

- **Fatal-by-default refusals are untouched.** [`PF-D81`](../reference/patched-forks.md#PF-D81),
  [`PF-D82`](../reference/patched-forks.md#PF-D82), [`OQ-PPX3`](../reference/pi-extensions.md#OQ-PPX3),
  and [`PD-NF1`](../reference/program-delivery/rulings.md#PD-NF1) keep their exact refusal behavior.
  No automatic fallback to a prior cached capture is introduced anywhere.
- **CLI introspection is untouched.** `<workspace>/.yolo/capture-builds.json` keeps its schema and
  records every configured fork and patched/captured extension (including `current`, `not-built`,
  `skipped`, `failed`, `fallback`, `held`, and `cached-good`) for `yolo describe` and
  `yolo pack ls` (human and `--json`).
- **Sibling scope is untouched.** `internal/cli/programs.go`, `internal/cli/capturebuilds_injail_test.go`,
  and the `yolo programs ls` mention in `CaptureBuildStatus`'s doc comment remain owned by sibling
  part `programs-ls-revert`.

**Existing state.** Already-written `<workspace>/.yolo/capture-builds.json` files and existing
applied attach snapshots keep the same JSON schema with no migration; an attach against a running
jail immediately renders the narrowed predicate on its next briefing refresh.

**What done looks like:**

1. A launch where at least one selected fork or patched/captured extension runs a prior cached
   capture (`cached-good` with `ActiveSHA`, or `held` with `ActiveSHA != RequestedSHA`) includes
   the 1-line `⚠ **Prior cached fork or capture builds:**` notice in the YOLO Environment briefing,
   naming each qualifying entry with its running and requested SHAs (when known) and omitting any
   non-qualifying siblings from that line.
2. A launch where every entry is `current`, or where the only non-current entries run no prior
   cached capture (`not-built`, `skipped`, `failed`, `fallback`, or `held` without a distinct
   requested SHA), emits no capture-build notice in the briefing while still persisting those
   statuses to `<workspace>/.yolo/capture-builds.json` for `yolo describe` and `yolo pack ls`.
3. Unit tests in `internal/jailcontent` and `internal/cli/run` cover all three outcomes (prior
   cached capture present, all-current absent, non-current without prior capture absent, plus mixed
   slices), update the existing `skipped` launch test so it asserts absence from the briefing and
   presence in `.yolo/capture-builds.json`, and fail if the narrowed predicate is reverted to
   any-non-current (`status != "" && status != "current"`).
4. Fatal-by-default patch and build failure refusal tests continue to pass unchanged.

## 6. Decision Ledger

Each row is a designer decision from an operator request, 2026-12-23, and the owner may overturn it.

| ID | Decision | Rejected alternative | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="BPC-D1"></a>`BPC-D1` | Qualify an entry for the briefing notice only when `status == "cached-good"` with non-empty `active_sha`, or `status == "held"` with non-empty `active_sha`, non-empty `requested_sha`, and `active_sha != requested_sha`. | Qualifying only `cached-good` (drops walk-back and `agent_updates` holds that actively run an older cached SHA than requested); qualifying any non-`current` status (emits noise for `not-built`, `skipped`, `failed`, `fallback`, and unmoved holds). | [Section 3](#3-exact-predicate-and-degenerate-inputs) | — |
| <a id="BPC-D2"></a>`BPC-D2` | Reword the 1-line notice prefix from `Fallback/skipped fork or capture builds:` to `Prior cached fork or capture builds:`. | Keeping `Fallback/skipped`: misleading once `skipped` entries and non-cache `fallback` entries no longer trigger the line. | [Section 4](#4-one-line-notice-format) | — |
| <a id="BPC-D3"></a>`BPC-D3` | Always render ``requested `<shortRequested>` `` whenever `requested_sha` is non-empty on a qualifying entry, even when `active_sha == requested_sha` on `cached-good`. | Omitting `requested` when `active_sha == requested_sha`: hides the requested SHA on same-commit series/recipe cached-good recovery. | [Section 4](#4-one-line-notice-format) | — |
| <a id="BPC-D4"></a>`BPC-D4` | Keep `launchCaptureBuildStatuses`, `<workspace>/.yolo/capture-builds.json`, `yolo describe`, and `yolo pack ls` unchanged, narrowing only the pure briefing predicate in `internal/jailcontent`. | Filtering entries out of `launchCaptureBuildStatuses`: would hide `not-built`, `skipped`, `failed`, and `fallback` from `yolo describe` and `yolo pack ls`. | [Section 2](#2-architecture-pure-predicate-unchanged-writer) | — |
