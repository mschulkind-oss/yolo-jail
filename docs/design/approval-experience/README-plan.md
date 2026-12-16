---
title: "Plan: approval-experience umbrella remaining work"
date: 2026-12-16
status: accepted
stage: DECIDED
planning-actions: none
next: "Run Task 1 (real-host/desktop read-only verification) and Task 2 (browser mutation backend and T14–T20 under BT-D1) in parallel"
depends-on:
  - README.md
  - browser-trust-boundary.md
  - web-request-queue.md
tags: [plan, approvals, queue, browser, notifications, brokers]
summary: "Hand-off for the remaining acceptance work in docs/design/approval-experience/README.md: real-host/desktop read-only queue checks, browser mutation backend/UI and mutation gate checks under settled decision BT-D1, and umbrella/sibling reconciliation. Already-built W1/W2/W3 slices and work owned by sibling plans are not re-planned."
---

# Plan: approval-experience umbrella remaining work

**Design:** [`README.md`](README.md#make-approvals-understandable-and-broad-without-creating-a-second-authority)
is the umbrella for W1 (native notification gallery), W2 (optional browser request queue), and W3
(repeatable service mediation).

**Status:** Reconciled with
[`README.md`](README.md#make-approvals-understandable-and-broad-without-creating-a-second-authority)
on 2026-12-16 by verifying the shipped symbols (`approvalnotify.Main`, `approvalnotify.RunDarwin`,
`approvalqueue.Main`, `TestBrowserCrossOriginFetchIsRejected_T5`, `TestNoSecretResidueEndToEnd`,
`FuzzApprovalHTTPHandler`, `circleciclassify.Classify`, `TestS3ShippedPackThroughRealMediation`)
and running `scripts/vantage-check.sh docs/design/approval-experience/README.md docs/design/approval-experience/README-plan.md`
(pass, zero fixes needed). The umbrella's delivered slices and follow-up work are already built:

- **W1 (Native notifications and gallery):** Built pieces include the fixture format and gallery
  (`internal/approvalfixtures/`), the Linux approval notifier
  ([`linux-approval-notifier.md`](../../reference/linux-approval-notifier.md#linux-approval-notifier--an-opt-in-d-bus-doorbell-over-the-host-approval-cli)),
  P-1/P-2 (including SIGKILL), P-4, P-5–P-9, Linux recaptures, and the NG-D5 status update. The
  macOS `terminal-notifier` renderer (`internal/approvalnotify/terminalnotifier.go`, dispatched from
  `internal/approvalnotify/main.go`) is also built. Native Mac capture evidence (M-1–M-13) remains
  outstanding and is owned by
  [`native-notification-gallery-plan.md`](native-notification-gallery-plan.md#task-6-mac-capture-run-m-1-to-m-13).
  Headless swaync virtual-pointer control is owned by
  [`linux-notification-capture.md`](linux-notification-capture.md#capturing-approval-notifications-on-linux-headless-and-reproducibly).
- **W2 (Optional browser request queue):** Host-only read-only `yolo approve --web`
  (`internal/approvalqueue/`) is built. It includes one-time code bootstrap, the launcher file,
  Bearer token auth, `Host`/`Origin`/CSP/`X-Frame-Options` checks, the race alarm, and secret
  masking. Opt-in `--ended` history and lifecycle audit events (`grant-ended`, `working-set-joined`,
  `working-set-ended`, [`BB-D113`](../boundary-broker.md#BB-D113) Option A and Option B) are built.
  Unit and static tests cover T3, T4, T6 headers, T7, T8 static/server, T9 HTTP, T10 static, T11
  unit disk and `/proc` residue search (`TestNoSecretResidueEndToEnd`), T12 unit, T13, L1–L3, L5,
  and `FuzzApprovalHTTPHandler`. Headless browser tests (`internal/approvalqueue/browser_test.go`)
  cover T5, T6, T8, T9, T10, and `--ended` history tab-switch re-masking.
  [`OQ-BT1`](browser-trust-boundary.md#OQ-BT1) is settled by designer decision
  [`BT-D1`](browser-trust-boundary.md#BT-D1) (2026-12-08, reversible by the owner: Option A, where
  one click in the authenticated tab approves, without per-Allow WebAuthn). The mutation slice
  (Tasks 2–5) is unblocked.
- **W3 (Service mediation):** Bounded `packs/aws` (6 S3 rows plus 4 read-only Cost Explorer queries,
  graduated to
  [`docs/reference/aws-operation-broker/README.md`](../../reference/aws-operation-broker/README.md#aws-operation-broker))
  and the service conformance kit
  ([`docs/reference/service-conformance.md`](../../reference/service-conformance.md#service-conformance-reuse-the-proof-not-the-classifier),
  `yolo pack conformance`) are built. Further AWS or non-AWS services require their own scope
  decision and root scheme ([README §1.2](README.md#12-non-goals-and-privacy),
  [§6.2](README.md#62-aws-s3-first-ec2-selectively-a-third-service-only-for-a-reason),
  [§10](README.md#10-observable-success-and-next-investigations)). The second real non-AWS service
  adapter (`AE-E5`) is owned by
  [`service-mediation.md`](service-mediation.md#service-mediation-adding-a-service-should-be-filling-in-a-table-and-here-is-the-table)
  and future adapter siblings.

**Precedence.** The design wins on behavior; the tree wins on cosmetic fact; this file is advice and
the first thing to be wrong. Stop and report, without committing, when a named symbol is gone or a
fix needs a file outside the task's paths.

**TCB & testing rules.** `/internal/approvalqueue/` is in `.github/CODEOWNERS`, so every commit
touching it must carry a `TCB-Audit:` trailer naming the invariant or breakout check run. Every test
must wait on events (a readiness line, a channel, a closed connection, an injected clock), never a
sleep or elapsed-time bound, and must pin the production call site.

**Out of scope.** Sibling work already planned in
[`native-notification-gallery-plan.md`](native-notification-gallery-plan.md#plan-native-notification-gallery-rule-fixes-then-wording)
(Mac captures M-1 to M-13),
[`linux-notification-capture.md`](linux-notification-capture.md#capturing-approval-notifications-on-linux-headless-and-reproducibly),
and
[`service-mediation.md`](service-mediation.md#service-mediation-adding-a-service-should-be-filling-in-a-table-and-here-is-the-table)
(second non-AWS service adapter) is not duplicated here.

## Tasks

### Task 1: Real-host, rootless-jail, and desktop-opener verification for the built read-only queue

- **Seat:** verify
- **After:** none
- **Waits on questions:** none
- **Paths:** `docs/design/approval-experience/README.md`, `docs/design/approval-experience/browser-trust-boundary.md`, `docs/design/approval-experience/web-request-queue.md`
- **Verify:** `scripts/vantage-check.sh docs/design/approval-experience/README.md docs/design/approval-experience/browser-trust-boundary.md docs/design/approval-experience/web-request-queue.md` plus real-host/desktop verification against `yolo approve --web` on a rootless podman host (recording `podman info --format '{{.Host.RootlessNetworkCmd}}'`) and desktop session (nested jails are structurally blind to T1 and T2).
- **Criteria:**
  - **c1:** **T1** and **T2** pass from a real jail on a rootless host (pasta and slirp4netns/bridge). The run records the observed peer address and uid and confirms 401 on all data routes.
  - **c2:** **T11** (mounted host-dir/tmp residue search from a real jail), **T12** (`yolo host-run` refusal on a real host), **L4** (real `xdg-open`/`open` desktop session launch), and **AE-E2** (live host store with real jails filing requests) are exercised and recorded with environment provenance.

**Gate, not a question.** This task cannot run inside a nested jail; it requires a real rootless
podman host and a desktop session. If that access is absent when the task is reached, end it with
an `access` obstacle naming that, and do not substitute a nested-jail run.

### Task 2: Browser mutation backend (`POST /api/decision`) and unit/real-store gate tests T14–T20

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Paths:** `internal/approvalqueue/server/`, `internal/approvalqueue/model/`, `internal/approvalqueue/supervisor/`, `internal/approvalqueue/queue.go`, `internal/approvalqueue/queue_test.go`, `internal/approvalqueue/fakeyolo/`
- **Verify:** `go test -short -race -count=1 -timeout 120s ./internal/approvalqueue/...`
- **Criteria:**
  - **c1:** `POST /api/decision` implements the six-step per-action binding contract of [`browser-trust-boundary.md` §6](browser-trust-boundary.md#6-the-mutation-slice-per-action-binding) under [`BT-D1`](browser-trust-boundary.md#BT-D1). Every request requires Bearer auth, a matching `Origin`, `Sec-Fetch-Site: same-origin`, a strict `^r-[0-9a-f]{32}$` request id, and a single-use per-view `nonce`. The server revalidates the bound `view_digest` against a fresh `yolo approve --json` snapshot and returns 409 with the fresh view on drift or non-pending state. Valid requests invoke `yolo approve <id>` or `yolo approve <id> --deny [--note=<text>]` by argv only, strip `YOLO_REQUEST_ID`, enforce a 30s process-group timeout, and map exit codes 0–6 and timeouts faithfully.
  - **c2:** `deny-only` sources never execute Allow and return 409 on forged Allow. Non-pending states offer no decision action. `TestNoMutationRouteExistsAndNoCookieIsEverSet` is narrowed to allow `POST` only on `/api/session` and `/api/decision` while retaining no-cookie and unknown-route assertions. `FuzzApprovalHTTPHandler` adds seed inputs exercising `POST /api/decision`.
  - **c3:** Unit and real-store gate tests **T14–T20** ([`browser-trust-boundary.md` §7](browser-trust-boundary.md#7-test-plan)) pass: real-store race (T14), view-digest drift (T15), `deny-only` unit half (T16), malformed id rejection (T17), exit codes 0–6 plus hang (T18), stripped `YOLO_REQUEST_ID` and `via: host` provenance (T19), and nonce replay deduplication (T20). The commit carries a `TCB-Audit:` trailer.

### Task 3: Browser mutation UI and exit-code / state rendering

- **Seat:** build
- **After:** 2
- **Waits on questions:** none
- **Paths:** `internal/approvalqueue/web/`, `internal/approvalqueue/server/`
- **Verify:** `go test -short -race -count=1 -timeout 120s ./internal/approvalqueue/...`
- **Criteria:**
  - **c1:** Pending cards with `core` authority render Allow once and Deny (with an optional non-empty note up to 500 UTF-8 characters) per [`BT-D1`](browser-trust-boundary.md#BT-D1). `deny-only` sources render Deny only. Non-pending cards render no decision buttons.
  - **c2:** Every decision submits `{id, action, note?, view_digest, nonce}` with `Authorization: Bearer <token>`. The page renders all responses, exit-code messages (0–6 and timeout "Outcome unknown"), and "allowed is not executed" / consumed-use warnings ([README §5.3](README.md#53-honest-history-and-decision-outcomes)) via `textContent` only.
  - **c3:** `web_test.go` and CSP/static checks (T7) pass with zero inline scripts or `on*` handlers and no decision buttons rendered for `deny-only` or non-pending items. The commit carries a `TCB-Audit:` trailer.

### Task 4: Automated headless browser check for mutation (`T16`)

- **Seat:** test-write
- **After:** 3
- **Waits on questions:** none
- **Paths:** `internal/approvalqueue/browser_test.go`, `internal/approvalqueue/web/`, `internal/approvalqueue/server/`
- **Verify:** `go test -short -timeout 120s ./internal/approvalqueue -run 'Browser'`
- **Criteria:**
  - **c1:** An automated headless browser test verifies **T16** (browser half: no Allow button is rendered on a `deny-only` source).
  - **c2:** All waits are event-driven (readiness lines, DOM events, or network events), never fixed sleeps. The commit carries a `TCB-Audit:` trailer.

### Task 5: Real-host, rootless-jail verification for mutation (`T21`)

- **Seat:** verify
- **After:** 3
- **Waits on questions:** none
- **Paths:** `docs/design/approval-experience/README.md`, `docs/design/approval-experience/browser-trust-boundary.md`
- **Verify:** `scripts/vantage-check.sh docs/design/approval-experience/README.md docs/design/approval-experience/browser-trust-boundary.md` plus real-host verification of `POST /api/decision` from a real jail on a rootless podman host (recording `podman info --format '{{.Host.RootlessNetworkCmd}}'`).
- **Criteria:**
  - **c1:** **T21** passes from a real jail on a rootless host (pasta and slirp4netns/bridge): `POST /api/decision` with every forged header returns 401 and invokes no `yolo approve` process.

**Gate, not a question.** This task cannot run inside a nested jail; it requires a real rootless
podman host. If that access is absent when the task is reached, end it with an `access` obstacle
naming that, and do not substitute a nested-jail run.

### Task 6: Reconcile umbrella and browser siblings against HEAD

- **Seat:** design
- **After:** 1, 2, 3, 4, 5
- **Waits on questions:** none
- **Paths:** `docs/design/approval-experience/README.md`, `docs/design/approval-experience/browser-trust-boundary.md`, `docs/design/approval-experience/web-request-queue.md`
- **Verify:** `scripts/vantage-check.sh docs/design/approval-experience/README.md docs/design/approval-experience/browser-trust-boundary.md docs/design/approval-experience/web-request-queue.md docs/design/approval-experience/README-plan.md`
- **Criteria:**
  - **c1:** Update [`README.md`](README.md#make-approvals-understandable-and-broad-without-creating-a-second-authority) ([§5.4](README.md#54-the-read-only-queue-as-built-yolo-approve---web), [§10](README.md#10-observable-success-and-next-investigations) `AE-E2` and `AE-E3`), [`browser-trust-boundary.md`](browser-trust-boundary.md#who-may-talk-to-the-approval-queue-a-terminal-delivered-secret-never-an-ambient-one) ([§7](browser-trust-boundary.md#7-test-plan), [§8](browser-trust-boundary.md#8-the-read-only-slice-requirements), status/stage), and [`web-request-queue.md`](web-request-queue.md#a-read-only-browser-queue-over-a-lossy-watch-stream-snapshot-is-truth-events-are-hints) to reflect the completed Tasks 1–5: the implemented mutation slice (T14–T21), the real-host/desktop read-only measurements (T1, T2, T11 mounted view, T12 `yolo host-run`, L4, live host store), and any remaining unrun platform checks marked explicitly as missing, plus syncing those two browser siblings with already-built headless browser and T11 unit checks.
  - **c2:** `scripts/vantage-check.sh` passes with zero broken links or anchors.
