---
title: "Plan: approval-experience umbrella remaining work"
date: 2026-12-08
status: accepted
stage: DECIDED
planning-actions: none
next: "Run unblocked read-only queue checks (Tasks 1 and 2) in parallel; resolve OQ-BT1 in browser-trust-boundary.md before Task 3"
depends-on:
  - README.md
  - browser-trust-boundary.md
  - web-request-queue.md
tags: [plan, approvals, queue, browser, notifications, brokers]
summary: "Hand-off for the remaining acceptance work in docs/design/approval-experience/README.md: unblocked read-only browser and real-host/desktop queue checks, browser mutation backend/UI and mutation gate checks (gated on OQ-BT1), and umbrella/sibling reconciliation. Already-built W1/W2/W3 slices and work owned by sibling plans are not re-planned."
---

# Plan: approval-experience umbrella remaining work

**Design:** [`README.md`](README.md) (umbrella for W1 native notification gallery, W2 optional
browser request queue, and W3 repeatable service mediation).

**Status:** 2026-12-08, at base `d4170e8d1`. Not started. The umbrella's delivered first slices and
follow-up work are already built on HEAD:

- **W1 (Native notifications and gallery):** Fixture format and gallery
  (`internal/approvalfixtures/`), Linux approval notifier
  ([`linux-approval-notifier.md`](../../reference/linux-approval-notifier.md)), P-1/P-2 (including
  SIGKILL), P-4, P-5–P-9, Linux recaptures, and NG-D5 status update are built. The macOS renderer
  is **not** built (`internal/approvalnotify/main.go` rejects non-Linux hosts). Remaining Mac
  capture work (M-1–M-13) is already owned by
  [`native-notification-gallery-plan.md`](native-notification-gallery-plan.md#task-6-mac-capture-run-m-1-to-m-13);
  headless swaync virtual-pointer control is owned by
  [`linux-notification-capture.md`](linux-notification-capture.md).
- **W2 (Optional browser request queue):** Host-only read-only `yolo approve --web`
  (`internal/approvalqueue/`), one-time code bootstrap and launcher file, Bearer token auth,
  `Host`/`Origin`/CSP/`X-Frame-Options`, race alarm, secret masking, opt-in `--ended` history
  ([BB-D113](../boundary-broker.md#BB-D113)), and unit/static tests (T3, T4, T6 headers, T7, T8
  static/server, T9 HTTP, T10 static, T11 children/argv, T12 unit, T13, L1–L3, L5) are built.
- **W3 (Service mediation):** Bounded `packs/aws` (5 S3 rows + 4 read-only Cost Explorer queries,
  graduated to [`docs/reference/aws-operation-broker/README.md`](../../reference/aws-operation-broker/README.md))
  and the service conformance kit (`docs/reference/service-conformance.md`, `yolo pack conformance`)
  are built. Further AWS or non-AWS services require their own scope decision and root scheme
  ([README §1.2](README.md#12-non-goals-and-privacy),
  [§6.2](README.md#62-aws-s3-first-ec2-selectively-a-third-service-only-for-a-reason),
  [§10](README.md#10-observable-success-and-next-investigations)); the second real non-AWS service
  adapter (`AE-E5`) is owned by [`service-mediation.md`](service-mediation.md) and future adapter
  siblings.

**Precedence.** The design wins on behavior; the tree wins on cosmetic fact; this file is advice and
the first thing to be wrong. Stop and report, without committing, when a named symbol is gone or a
fix needs a file outside the task's paths.

**Out of scope.** Sibling work already planned in
[`native-notification-gallery-plan.md`](native-notification-gallery-plan.md) (Mac captures M-1 to
M-13), [`linux-notification-capture.md`](linux-notification-capture.md),
[`service-mediation.md`](service-mediation.md) (second non-AWS service adapter), and
[`boundary-broker.md`](../boundary-broker.md) (separate audit-event projection) is not duplicated
here.

## Tasks

### Task 1: Automated headless browser checks for the built read-only queue

- **Seat:** test-write
- **After:** none
- **Waits on questions:** none
- **Paths:** `internal/approvalqueue/web/`, `internal/approvalqueue/server/`
- **Verify:** `go test -short -timeout 120s ./internal/approvalqueue/...`
- **Criteria:**
  - **c1:** Automated headless browser checks verify **T5** (cross-port fetch 401 and empty `sessionStorage`), **T6** (cross-origin framing blocked), **T8** (hostile fixture: no script execution, no dialog, no off-origin request, zero data links, control markers shown, 1 MiB field intact), **T9** (token survives reload), **T10** (no `#code=` fragment left in address bar/history), and switching to the `--ended` history tab ([README §10](README.md#10-observable-success-and-next-investigations)).
  - **c2:** All waits are event-driven (readiness lines, DOM or network events), never fixed sleeps.

### Task 2: Real-host, rootless-jail, and desktop-opener verification for the built read-only queue

- **Seat:** verify
- **After:** none
- **Waits on questions:** none
- **Paths:** `docs/design/approval-experience/README.md`, `docs/design/approval-experience/browser-trust-boundary.md`, `docs/design/approval-experience/web-request-queue.md`
- **Verify:** `scripts/vantage-check.sh docs/design/approval-experience/README.md docs/design/approval-experience/browser-trust-boundary.md docs/design/approval-experience/web-request-queue.md` plus real-host/desktop verification against `yolo approve --web` on a rootless podman host (recording `podman info --format '{{.Host.RootlessNetworkCmd}}'`) and desktop session (nested jails are structurally blind to T1 and T2).
- **Criteria:**
  - **c1:** **T1** and **T2** pass from a real jail on a rootless host (pasta and slirp4netns/bridge), recording the observed peer address and uid and confirming 401 on all data routes.
  - **c2:** **T11** (mounted host-dir/tmp residue search from a real jail), **T12** (`yolo host-run` refusal on a real host), **L4** (real `xdg-open`/`open` desktop session launch), and **AE-E2** (live host store with real jails filing requests) are exercised and recorded with environment provenance.

**Gate, not a question.** This task cannot run inside a nested jail; it requires a real rootless
podman host and a desktop session. If that access is absent when the task is reached, end it with
an `access` obstacle naming that, and do not substitute a nested-jail run.

### Task 3: Browser mutation backend (`POST /api/decision`) and unit/real-store gate tests T14–T20

- **Seat:** build
- **After:** none
- **Waits on questions:**
  - [`browser-trust-boundary.md#OQ-BT1`](browser-trust-boundary.md#OQ-BT1) — must be ruled before any browser mutation route is built ([README §5.2](README.md#52-read-only-first-mutation-only-behind-a-tested-host-user-boundary), [§10](README.md#10-observable-success-and-next-investigations)).
- **Paths:** `internal/approvalqueue/server/`, `internal/approvalqueue/model/`, `internal/approvalqueue/queue.go`, `internal/approvalqueue/queue_test.go`, `internal/approvalqueue/fakeyolo/`
- **Verify:** `go test -short -race -count=1 -timeout 120s ./internal/approvalqueue/...`
- **Criteria:**
  - **c1:** `POST /api/decision` implements the six-step per-action binding contract of [`browser-trust-boundary.md` §6](browser-trust-boundary.md#6-the-mutation-slice-per-action-binding): Bearer auth + required `Origin`, strict `^r-[0-9a-f]{32}$` id validation, single-use per-view `nonce` deduplication, fresh `yolo approve --json` revalidation against the bound `view_digest` (409 with fresh view on drift or non-pending), argv-only invocation (`yolo approve <id>` or `yolo approve <id> --deny [--note=<text>]`) with `YOLO_REQUEST_ID` stripped and 30s process-group timeout, and faithful exit-code (0–6) and timeout mapping.
  - **c2:** `deny-only` sources never execute Allow (409 on forged Allow); non-pending states offer no decision action.
  - **c3:** Unit and real-store gate tests **T14–T20** ([`browser-trust-boundary.md` §7](browser-trust-boundary.md#7-test-plan)) pass: real-store race (T14), view-digest drift (T15), `deny-only` unit half (T16), malformed id rejection (T17), exit codes 0–6 plus hang (T18), stripped `YOLO_REQUEST_ID` and `via: host` provenance (T19), and nonce replay deduplication (T20).

### Task 4: Browser mutation UI and exit-code / state rendering

- **Seat:** build
- **After:** 3
- **Waits on questions:**
  - [`browser-trust-boundary.md#OQ-BT1`](browser-trust-boundary.md#OQ-BT1) (transitively via Task 3).
- **Paths:** `internal/approvalqueue/web/`, `internal/approvalqueue/server/`
- **Verify:** `go test -short -race -count=1 -timeout 120s ./internal/approvalqueue/...`
- **Criteria:**
  - **c1:** Pending cards with `core` authority render Allow once and Deny (with optional non-empty note up to 500 UTF-8 characters); `deny-only` sources render Deny only; non-pending cards render no decision buttons.
  - **c2:** Every decision submits `{id, action, note?, view_digest, nonce}` with `Authorization: Bearer <token>` and `textContent`-only rendering of all responses, exit-code messages (0–6 and timeout "Outcome unknown"), and "allowed is not executed" / consumed-use warnings ([README §5.3](README.md#53-honest-history-and-decision-outcomes)).
  - **c3:** `web_test.go` and CSP/static checks (T7) pass with zero inline scripts or `on*` handlers and no decision buttons rendered for `deny-only` or non-pending items.

### Task 5: Automated headless browser check for mutation (`T16`)

- **Seat:** test-write
- **After:** 4
- **Waits on questions:**
  - [`browser-trust-boundary.md#OQ-BT1`](browser-trust-boundary.md#OQ-BT1) (transitively via Task 3).
- **Paths:** `internal/approvalqueue/web/`, `internal/approvalqueue/server/`
- **Verify:** `go test -short -timeout 120s ./internal/approvalqueue/...`
- **Criteria:**
  - **c1:** Automated headless browser check verifies **T16** (browser half: no Allow button rendered on a `deny-only` source).
  - **c2:** All waits are event-driven (readiness lines, DOM or network events), never fixed sleeps.

### Task 6: Real-host, rootless-jail verification for mutation (`T21`)

- **Seat:** verify
- **After:** 4
- **Waits on questions:**
  - [`browser-trust-boundary.md#OQ-BT1`](browser-trust-boundary.md#OQ-BT1) (transitively via Task 3).
- **Paths:** `docs/design/approval-experience/README.md`, `docs/design/approval-experience/browser-trust-boundary.md`
- **Verify:** `scripts/vantage-check.sh docs/design/approval-experience/README.md docs/design/approval-experience/browser-trust-boundary.md` plus real-host verification of `POST /api/decision` from a real jail on a rootless podman host (recording `podman info --format '{{.Host.RootlessNetworkCmd}}'`).
- **Criteria:**
  - **c1:** **T21** passes from a real jail on a rootless host (pasta and slirp4netns/bridge): `POST /api/decision` with every forged header returns 401 and invokes no `yolo approve` process.

**Gate, not a question.** This task cannot run inside a nested jail; it requires a real rootless
podman host. If that access is absent when the task is reached, end it with an `access` obstacle
naming that, and do not substitute a nested-jail run.

### Task 7: Reconcile umbrella and browser siblings against HEAD

- **Seat:** design
- **After:** 1, 2, 3, 4, 5, 6
- **Waits on questions:** none
- **Paths:** `docs/design/approval-experience/README.md`, `docs/design/approval-experience/browser-trust-boundary.md`, `docs/design/approval-experience/web-request-queue.md`
- **Verify:** `scripts/vantage-check.sh docs/design/approval-experience/README.md docs/design/approval-experience/browser-trust-boundary.md docs/design/approval-experience/web-request-queue.md docs/design/approval-experience/README-plan.md`
- **Criteria:**
  - **c1:** [`README.md`](README.md) ([§5.4](README.md#54-the-read-only-queue-as-built-yolo-approve---web), [§10](README.md#10-observable-success-and-next-investigations) `AE-E2` and `AE-E3`), [`browser-trust-boundary.md`](browser-trust-boundary.md) ([§7](browser-trust-boundary.md#7-test-plan), [§8](browser-trust-boundary.md#8-the-read-only-slice-requirements), status/stage), and [`web-request-queue.md`](web-request-queue.md) are updated to reflect the implemented mutation slice, automated browser tests, and real-host/desktop measurements (or explicitly record any unrun platform checks as missing).
  - **c2:** `scripts/vantage-check.sh` passes with zero broken links or anchors.
