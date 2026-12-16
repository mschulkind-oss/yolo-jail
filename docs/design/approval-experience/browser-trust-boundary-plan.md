---
title: "Plan: browser trust boundary, remaining read-only proof then mutation"
date: 2026-12-08
status: accepted
stage: DECIDED
planning-actions: none
next: "Task bt1: complete the unit-level residue search (T11 remainder) in internal/approvalqueue"
depends-on:
  - browser-trust-boundary.md
  - README.md
  - web-request-queue.md
tags: [plan, approvals, queue, browser, security, trust-boundary]
summary: "Hand-off for browser-trust-boundary.md: close the remaining read-only proof first (T11 residue search, headless browser checks T5/T6/T8/T9/T10, real-host/Mac reachability T1/T2/T11/T12, and desktop opener L4), then — under settled designer decision BT-D1 — build and verify the mutation slice (view digest, nonces, POST /api/decision, UI, T14–T21) and record the evidence."
---

# Plan: browser trust boundary, remaining read-only proof then mutation

**Design:** [`browser-trust-boundary.md`](browser-trust-boundary.md)
([authentication §4](browser-trust-boundary.md#4-authentication-a-one-time-code-for-a-header-token),
[browser hardening §5](browser-trust-boundary.md#5-browser-hardening-and-safe-rendering),
[mutation per-action binding §6](browser-trust-boundary.md#6-the-mutation-slice-per-action-binding),
[test plan §7](browser-trust-boundary.md#7-test-plan),
[read-only requirements §8](browser-trust-boundary.md#8-the-read-only-slice-requirements), and
settled designer decision [`BT-D1`](browser-trust-boundary.md#BT-D1)
([`OQ-BT1`](browser-trust-boundary.md#OQ-BT1))). Reads with
[`README.md` §5.2](README.md#52-read-only-first-mutation-only-behind-a-tested-host-user-boundary),
[`README.md` §5.4](README.md#54-the-read-only-queue-as-built-yolo-approve---web), and
[`web-request-queue.md`](web-request-queue.md).

**Status:** 2026-12-08, at base `d4170e8d1`. The read-only slice
([§8](browser-trust-boundary.md#8-the-read-only-slice-requirements)) is already built in
[`internal/approvalqueue/`](../../../internal/approvalqueue/) with unit/static CI coverage for T3,
T4, T6 (headers), T7, T8 (server/static), T9 (unit/HTTP), T10 (static), T11 (argv/env of queue,
children, and injected opener), T12 (piped stdout), T13, L1–L3, L5, and `FuzzApprovalHTTPHandler`,
plus CLI wiring pinned by `TestApproveWebIsWiredIntoYoloApprove`. Nothing in the mutation slice
([§6](browser-trust-boundary.md#6-the-mutation-slice-per-action-binding), T14–T21) is built, and no
real-browser, real-jail/Mac, or desktop-opener proof has run.

**Precedence.** The design wins on behavior; the tree wins on cosmetic fact; this plan is advice
and the first thing to be wrong. Stop and report, without committing, when a named symbol is gone
or a fix needs a file outside the task's paths.

**TCB & testing rules.** `/internal/approvalqueue/` is in
[`.github/CODEOWNERS`](../../../.github/CODEOWNERS), so every commit touching it must carry a
`TCB-Audit:` trailer naming the invariant or breakout check run. Every test must wait on events (a
readiness line, a channel, a closed connection, an injected clock), never a sleep or elapsed-time
bound, and must pin the production call site (fail if the call site is deleted).

**Traps.**

- `internal/approvalqueue/server/server_test.go` has `TestNoMutationRouteExistsAndNoCookieIsEverSet`.
  When `bt5` adds `POST /api/decision`, narrow it to assert that only `/api/session` and
  `/api/decision` accept `POST` and that no cookie is ever set; do not drop the no-cookie or
  unknown-route assertions.
- A nested jail forces `--net=host` and `--userns=host`, so it is structurally blind to T1, T2, and
  T21. Never claim T1, T2, or T21 from a nested jail.
- `yolo approve` has no `--` separator and rejects any positional argument starting with `-`
  ([`internal/cli/approve.go`](../../../internal/cli/approve.go)); strict `^r-[0-9a-f]{32}$`
  validation in `bt5` is the guard against flag injection, and `--note=<text>` (with `=`) keeps
  dash-prefixed notes as values.
- `internal/approvalqueue/model/views.go` exposes the raw `RequestView` fields (`State`, `Source`,
  `Workspace`, `Jail`, `Set`, `Argv`, `Repo`, `CommandDigest`, `StdinDigest`, `NeedsApproval`,
  `Expires`) and `StateView.Sources` carries `SourceView.Authority`. Compute `view_digest` over
  those raw values (joined into `PendingOut` in `internal/approvalqueue/model/publish.go`) rather
  than over `PendingOut`'s masked/`Visible`-escaped display fields (`[]ArgvItem`, formatted local
  timestamps), so `POST /api/decision` revalidation from `yolo approve --json` matches canonically.
- `internal/cli/approve.go` imports `internal/approvalqueue`, so tests in `internal/approvalqueue`
  cannot import `internal/cli`. Run T14 and T19 against a real temporary store inside
  `internal/approvalqueue` by importing `internal/brokerstore`, `internal/brokerscope`,
  `internal/ghbroker`, and `internal/paths` (none of which import `internal/approvalqueue`) and
  executing a real compiled `../../cmd/yolo` binary as `supervisor.Config.Yolo` / `Env.Yolo`
  (honoring `YOLO_TEST_MATCHED_YOLO` if set, else compiling once with `go build` using the initial
  `os.Environ()` captured in `TestMain` before any test overrides `HOME`, matching
  `internal/callbroker/decision_handler_test.go` and `internal/callbroker/once_test.go`). To give
  the throwaway store live `core` authority so `yolo approve <id>` (Allow) succeeds rather than
  exiting 6 as a `removed`/`deny-only` store (`internal/cli/approvesources.go`), configure a
  throwaway `HOME` (with `XDG_CONFIG_HOME=$HOME/.config`, `YOLO_VERSION=""`, `YOLO_USER_LAYER=""`),
  write `packs = ["github"]` in `$HOME/.config/yolo-jail/config.toml` (`paths.UserConfigTOMLName`),
  write a live `brokerscope.File` (`PID: os.Getpid()`) bound via `ghbroker.BindAuthority`, and file
  requests in `brokerstore.Store{Dir: paths.BrokerSourceDir(ghbroker.Source), Source: ghbroker.Source, PublishRecords: true}`
  (matching `TestApproveRejectsFlagLookingSeparateDenialNoteBeforeDeciding` in
  `internal/cli/approve_test.go`). Note `paths.BrokerDir()` resolves under
  `$HOME/.local/share/yolo-jail/broker` (not `XDG_DATA_HOME`), and keep all temporary directories
  under `t.TempDir()` (resolved via `filepath.EvalSymlinks` where compared) so `tmp-leak-gate.py`
  stays clean.

## Tasks

### Task bt1: Complete unit-level residue search (T11 remainder)

- **Seat:** test-write
- **After:** none
- **Waits on questions:** none
- **Paths:** `internal/approvalqueue/`
- **Verify:** `go test -short -timeout 120s -race ./internal/approvalqueue/...`
- **Criteria:**
  - **c1:** A test runs the queue end to end against a throwaway `HOME` (with `~/.local/share/yolo-jail` including logs and `~/.config/yolo-jail`), a throwaway workspace, and a throwaway `LaunchRoot`/`TMPDIR`, then recursively walks every file in those trees after exchange and after shutdown and fails if either the bootstrap code or session token appears anywhere (allowing only the launcher file while it lives before exchange/expiry, per L2).
  - **c2:** On Linux (`runtime.GOOS == "linux"`), the test also inspects `/proc/<pid>/cmdline` and `/proc/<pid>/environ` of the queue process and its spawned children and fails if the code or token appears in either.
  - **c3:** The test fails if the launcher-file deletion call site or secret-omission guard is removed, and leaves nothing in `TMPDIR`.

### Task bt2: Automated headless browser tests for the read-only boundary (T5, T6, T8, T9, T10)

- **Seat:** test-write
- **After:** none
- **Waits on questions:** none
- **Paths:** `internal/approvalqueue/`
- **Creates:** `internal/approvalqueue/browser_test.go`
- **Verify:** `go test -short -timeout 180s ./internal/approvalqueue -run 'Browser'`
- **Criteria:**
  - **c1:** T5: a page served from a second `127.0.0.1:<other-port>` listener fetches `/api/state` and `/api/stream` on the queue's origin, receives 401 on both, and its own `sessionStorage` holds no token.
  - **c2:** T6: an iframe on another origin attempting to frame the queue page is blocked by CSP `frame-ancestors 'none'` and `X-Frame-Options: DENY`.
  - **c3:** T8: loading a hostile fixture (`<script>`, `<img onerror>`, `javascript:` and `data:` URLs, `ESC[31m`, U+202E, zero-width characters, NUL, and a 1 MiB field) executes no script (a sentinel global stays unset), triggers no dialog, makes no off-origin request, renders zero links from data, displays controls as visible markers, and preserves the full 1 MiB field.
  - **c4:** T9 & T10: after initial load via `/#code=<code>`, `window.location.hash` and the current history entry contain no fragment, the server log records no code/token, and reloading the tab stays authenticated via `sessionStorage` without a new code.
  - **c5:** Tests wait on browser/DOM events and readiness signals (never fixed sleeps); if no headless browser binary is available in an offline unit environment, the test skips naming the required binary and runs without skipping where Chromium/headless browser is present.

### Task bt3: Real-host, real-jail, and macOS read-only boundary verification (T1, T2, T11 mounted view, T12 `yolo host-run`)

- **Seat:** verify
- **After:** bt1
- **Waits on questions:** none
- **Paths:** `docs/design/approval-experience/browser-trust-boundary.md`, `docs/design/approval-experience/README.md`
- **Verify:** `uvx vantage-check docs/design/approval-experience/browser-trust-boundary.md docs/design/approval-experience/README.md`
- **Criteria:**
  - **c1:** T1: from a real jail on a rootless podman host (tested on pasta with `--map-host-loopback`, slirp4netns fallback, and `network.mode` host, reporting `podman info --format '{{.Host.RootlessNetworkCmd}}'`) and from `macos-user` on a real Mac, `curl` with forged `Host` and `Origin` against every route receives 401 on every data route and no request data on the public set.
  - **c2:** T2: the peer address and uid observed by the queue for T1's connections are recorded in [`browser-trust-boundary.md` §3](browser-trust-boundary.md#3-why-loopback-binding-and-peer-checks-are-not-a-boundary) and [§7](browser-trust-boundary.md#7-test-plan), confirming or reopening the peer-check claim.
  - **c3:** T11 (mounted view): from inside the real jail, searching mounted paths finds no bootstrap code or session token.
  - **c4:** T12 (`yolo host-run`): starting `yolo approve --web` under `yolo host-run` on a real host refuses, prints no code, writes no launcher file, and names the fix.
  - **c5:** The evidence tables in [`browser-trust-boundary.md` §7](browser-trust-boundary.md#7-test-plan) and [`README.md` §5.4](README.md#54-the-read-only-queue-as-built-yolo-approve---web) are updated with the observed results and host/runtime metadata; any platform not run stays explicitly marked unverified.

**Gate, not a question.** This task requires a real rootless podman host and a real Mac running
`macos-user`. A nested jail cannot run T1 or T2. If that access is absent when the task is
reached, end with an `access` obstacle naming the missing host/Mac access and do not substitute a
nested-jail run.

### Task bt4: Real desktop opener check (L4)

- **Seat:** verify
- **After:** none
- **Waits on questions:** none
- **Paths:** `docs/design/approval-experience/browser-trust-boundary.md`, `docs/design/approval-experience/README.md`
- **Verify:** `uvx vantage-check docs/design/approval-experience/browser-trust-boundary.md docs/design/approval-experience/README.md`
- **Criteria:**
  - **c1:** L4: running `yolo approve --web` in a real Linux desktop session (`xdg-open`) and on macOS (`open`) opens a real browser via the launcher file, lands on the page, exchanges the one-time code for a session token, and deletes the launcher file.
  - **c2:** The observed result (OS, desktop/browser, and pass/fail) is recorded in [`browser-trust-boundary.md` §7](browser-trust-boundary.md#7-test-plan) and [`README.md` §5.4](README.md#54-the-read-only-queue-as-built-yolo-approve---web); any platform not run stays explicitly marked unverified.

**Gate, not a question.** Requires a real desktop session with a browser (`xdg-open` on Linux,
`open` on macOS). If absent when reached, end with an `access` obstacle naming the missing
desktop session.

### Task bt5: Decision backend — view digest, nonces, `POST /api/decision`, and unit tests (T14–T20)

- **Seat:** build
- **After:** bt1, bt2
- **Waits on questions:** none
- **Paths:** `internal/approvalqueue/`
- **Verify:** `go test -short -timeout 180s -race ./internal/approvalqueue/...`
- **Criteria:**
  - **c1:** Each rendered pending request (`model.PendingOut`) carries a deterministic `view_digest` computed over the raw `model.RequestView` fields (`state`, `source`, `workspace`, `jail`, `set`, `argv`, `repo`, `command_digest`, `stdin_digest`, `needs_approval`, `expires`) plus the source's `authority` from `model.StateView.Sources`, and a single-use `nonce` stamped by the server on every rendered view (`/api/state`, `/api/stream`, and 200/409 decision responses).
  - **c2:** `POST /api/decision` enforces all [§5](browser-trust-boundary.md#5-browser-hardening-and-safe-rendering) checks (exact `Host`, required exact `Origin`, `Sec-Fetch-Site: same-origin` when present, `Authorization: Bearer <token>`, no cookies, no CORS headers), validates `id` against `^r-[0-9a-f]{32}$`, `action` in `allow-once`|`deny`, non-empty `view_digest` and `nonce`, and optional `note` (permitted only with `deny`; valid UTF-8, non-blank after trimming whitespace, ≤500 runes matching `brokerstore.MaxDenialNoteRunes`) → 400 with zero CLI invocations on invalid input or invalid UTF-8 body (T17), and applies [`BT-D1`](browser-trust-boundary.md#BT-D1) (settled [`OQ-BT1`](browser-trust-boundary.md#OQ-BT1): Option A — one click in the authenticated tab approves, no per-Allow WebAuthn prompt).
  - **c3:** Nonce deduplication returns the first result without re-invoking `yolo approve` (T20); decisions execute one at a time; before invoking, the handler re-runs `yolo approve --json` and returns 409 with a freshly stamped view without invoking if the request is absent, not `pending`, non-`core` (e.g., `deny-only`) for `allow-once`, or has a changed `view_digest` (T15, T16 server half).
  - **c4:** Invocation uses direct argv (never a shell): `yolo approve <id>` or `yolo approve <id> --deny [--note=<text>]`, cwd = user's home (never a workspace), child env omits `YOLO_REQUEST_ID`, 30 s timeout kills the process group, exit codes 0–6 and timeout/signal map per [§6](browser-trust-boundary.md#6-the-mutation-slice-per-action-binding) with no retry, followed by a re-snapshot, and logs `(id, action, exit)` on the queue's terminal with no secrets or note text. Leave `internal/approvalqueue/web/` unchanged for `bt6`.
  - **c5:** Unit tests cover T14 (using a compiled `../../cmd/yolo` binary — honoring `YOLO_TEST_MATCHED_YOLO` if set — against a real `core`-authority temporary store as described in Traps: a browser `POST /api/decision` `allow-once` through the queue server racing a concurrent terminal `yolo approve <id>`, asserting exactly one decision in the store and audit log `paths.BrokerAuditLog()` and that the loser sees "already decided" / exit 3 or a 409 fresh view showing the decided state, never a second grant), T15, T16 (server half), T17, T18 (exits 0–6 plus hang past timeout killing the whole process group, and secret/note-free logs), T19 (both via `fakeyolo` verifying direct argv, `HOME` cwd, and stripped `YOLO_REQUEST_ID`, and end to end through the queue server + compiled `yolo` binary against the real temporary store with `YOLO_REQUEST_ID=<req.ID>` set in the queue's environment, asserting the store records `Via == brokerstore.ViaHost`), and T20; `FuzzApprovalHTTPHandler` gains seed inputs exercising `POST /api/decision` (with a non-executing decider); tests fail if auth, revalidation, `id` validation, or `YOLO_REQUEST_ID` stripping call sites are deleted, and `TestNoMutationRouteExistsAndNoCookieIsEverSet` is narrowed to allow only `POST /api/session` and `POST /api/decision`.

### Task bt6: Decision UI and browser tests (T16 UI half)

- **Seat:** build
- **After:** bt5
- **Waits on questions:** none
- **Paths:** `internal/approvalqueue/web/`, `internal/approvalqueue/`
- **Verify:** `go test -short -timeout 180s ./internal/approvalqueue/web ./internal/approvalqueue -run 'Web|Browser'`
- **Criteria:**
  - **c1:** Pending requests with `authority == "core"` render Allow once and Deny (with optional note); `deny-only` renders Deny only and no Allow control; non-`pending` states render no action controls; timed allow (`--for`) and revoke are not offered.
  - **c2:** Submitting a decision sends `POST /api/decision` with `Authorization: Bearer <token>` and `{id, action, note?, view_digest, nonce}` under [`BT-D1`](browser-trust-boundary.md#BT-D1) (one click in the authenticated tab, no WebAuthn prompt), handles 409 by updating to the returned fresh view, renders every [§6](browser-trust-boundary.md#6-the-mutation-slice-per-action-binding) exit-code message verbatim in meaning (including "allowed is not executed" on exit 0 and "outcome unknown" on timeout/signal), and never retries automatically.
  - **c3:** All static rendering guards in `web_test.go` (`textContent`-only, no inline scripts/handlers, literal class names, CSP) stay green, and the browser test covers T16 (no Allow button rendered for `deny-only`; forged Allow returns 409 and runs nothing) and T8 with the decision controls present.

### Task bt7: Real-jail and macOS mutation gate verification (T21)

- **Seat:** verify
- **After:** bt3, bt5, bt6
- **Waits on questions:** none
- **Paths:** `docs/design/approval-experience/browser-trust-boundary.md`, `docs/design/approval-experience/README.md`
- **Verify:** `uvx vantage-check docs/design/approval-experience/browser-trust-boundary.md docs/design/approval-experience/README.md`
- **Criteria:**
  - **c1:** T21: from a real jail on a rootless podman host (pasta, slirp4netns fallback, and `network.mode` host, reporting `podman info --format '{{.Host.RootlessNetworkCmd}}'`) and from `macos-user` on a real Mac, `POST /api/decision` with forged `Host`, `Origin`, `Sec-Fetch-Site`, and invalid `Authorization` returns 401 and records zero `yolo approve` invocations.
  - **c2:** Results are recorded in [`browser-trust-boundary.md` §7](browser-trust-boundary.md#7-test-plan) with host/runtime metadata.

**Gate, not a question.** Requires a real rootless podman host and a real Mac running
`macos-user`. If absent when reached, end with an `access` obstacle naming the missing access.

### Task bt8: Record final evidence and graduate the design

- **Seat:** design
- **After:** bt3, bt4, bt6, bt7
- **Waits on questions:** none
- **Paths:** `docs/design/approval-experience/browser-trust-boundary.md`, `docs/design/approval-experience/README.md`, `docs/design/approval-experience/browser-trust-boundary-plan.md`
- **Verify:** `uvx vantage-check docs/design/approval-experience/browser-trust-boundary.md docs/design/approval-experience/README.md docs/design/approval-experience/browser-trust-boundary-plan.md`
- **Criteria:**
  - **c1:** [`browser-trust-boundary.md`](browser-trust-boundary.md) records the settled answer to [`OQ-BT1`](browser-trust-boundary.md#OQ-BT1), the T2 peer-address observation in [§3](browser-trust-boundary.md#3-why-loopback-binding-and-peer-checks-are-not-a-boundary), and pass/evidence citations for T1–T21 and L1–L5 in [§7](browser-trust-boundary.md#7-test-plan), and advances its status/stage to reflect the built and verified state.
  - **c2:** [`README.md` §5.4](README.md#54-the-read-only-queue-as-built-yolo-approve---web) and [§10](README.md#10-observable-success-and-next-investigations) (AE-E3) reflect the verified read-only and mutation evidence without overclaiming any unrun platform.
  - **c3:** This plan (`browser-trust-boundary-plan.md`) is marked built/superseded once all tasks land.
