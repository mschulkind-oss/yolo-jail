---
title: "Plan: native notification gallery, rule fixes then wording"
date: 2026-12-04
status: accepted
stage: DECIDED
planning-actions: none
next: "Task 1: finish P-2 SIGKILL withdrawal in the Linux approval notifier"
depends-on:
  - native-notification-gallery.md
tags: [plan, approvals, notifications, gallery, fixtures]
summary: "Hand-off for native-notification-gallery.md: close the notifier's rule breaks (P-1 to P-4) first, recapture them integrated on Linux, then land the wording changes P-5 to P-9 each proven by a fixture or capture diff, run the Mac checks when the owner's Mac is available, and record the result in NG-D5. No task waits on a question."
---

# Plan: native notification gallery, rule fixes then wording

**Design:** [`native-notification-gallery.md`](native-notification-gallery.md): the baseline
findings ([§2](native-notification-gallery.md#2-the-owners-current-toasts-the-baseline)), the
presentation changes P-1 to P-9
([§4](native-notification-gallery.md#4-presentation-changes-the-evidence-justifies)) and decision
[NG-D5](native-notification-gallery.md#decision-ledger). The fixture format, capture test and gallery
(NG-D1 to NG-D4) are built and are not re-opened here.

**Status:** 2026-12-04, at base `478b1fb21`. Not started. The notifier already has P-1 reason-2 Deny,
partial P-2 withdrawal and P-4 refusal feedback
([`linux-approval-notifier.md`](../../reference/linux-approval-notifier.md)). Its 9 + 9 candidate
captures are of `ff92fabc4`, before the stop-boundary repair at `9d5bcd413`.

**Precedence.** The design wins on behavior; the tree wins on cosmetic fact; this file is advice and
the first thing to be wrong. Stop and report, without committing, when a named symbol is gone or a
fix needs a file outside the task's paths.

**Order is fixed by NG-D5:** rule fixes (Tasks 1 and 2) come before any wording change (Tasks 3 to
7). Every wording task is proven by a fixture diff or a re-capture.

**Out of scope.** P-3 changes the owner's personal `on_request` script
([§5](native-notification-gallery.md#5-what-this-does-not-cover)). It is a finding to report to the
owner, not a task. The Mac half of P-3 (a notification rather than a modal dialog) belongs to the Mac
renderer and is not built here.

## Tasks

### Task 1: P-2 withdraw on SIGKILL and every other stop

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Paths:** `internal/approvalnotify/`, `internal/brokerhook/`
- **Verify:** `go test -short -timeout 120s ./internal/approvalnotify ./internal/brokerhook`
- **Criteria:**
  - **c1:** a notification the notifier posted is closed by id when the notifier is killed by SIGKILL, by a broker-side close or by the singleton of [boundary-broker §6](../boundary-broker.md#6-the-doorbell-a-persistent-desktop-notification), not left on screen with live buttons ([B-2](native-notification-gallery.md#2-the-owners-current-toasts-the-baseline)).
  - **c2:** a test fails if the production close-by-id call site is deleted.
  - **c3:** the test waits on an event (a closed notification or a closed connection), never a timer.

### Task 2: Integrated Linux recapture of P-1, P-2 and P-4

- **Seat:** build
- **After:** 1
- **Waits on questions:** none
- **Paths:** `internal/approvalfixtures/`, `docs/design/approval-experience/gallery/`, `docs/design/approval-experience/linux-notification-capture.md`
- **Verify:** `go test -short -timeout 120s ./internal/approvalfixtures ./internal/cli -run 'Gallery|Fixture|ApprovalCapture'`
- **Criteria:**
  - **c1:** native captures of the repaired notifier (after `9d5bcd413` and Task 1) replace the `ff92fabc4` candidate captures in the gallery, covering reason-2 Deny, refusal feedback, decided-elsewhere, SIGKILL and restart, with provenance keys that name the build captured.
  - **c2:** the gallery test passes, and each new entry validates under `Validate`.
  - **c3:** what the run could not capture (swaync body click, host, macOS) is stated in the capture doc as missing with a reason.

### Task 3: P-5 and P-7 request descriptions in the GitHub and git brokers

- **Seat:** build
- **After:** 2
- **Waits on questions:** none
- **Paths:** `internal/ghbroker/`, `internal/gitbroker/`, `internal/approvalfixtures/fixtures/`, `internal/cli/approvalcapture_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/ghbroker ./internal/gitbroker && YOLO_UPDATE_APPROVAL_FIXTURES=1 go test -timeout 120s -run TestApprovalCapture ./internal/cli/ && go test -short -timeout 120s ./internal/approvalfixtures`
- **Criteria:**
  - **c1:** the `github-pr-comment` description carries the comment body, truncated with a route to the full text ([C-1](native-notification-gallery.md#2-the-owners-current-toasts-the-baseline)).
  - **c2:** `github-workflow-run` and `github-approve-run` name the workflow and ref, the run's actor and whether its head is a fork (C-6).
  - **c3:** `git-push-force` and `git-push-new-branch` are marked as such, and `git-push-working-set-miss` says a ref needing no approval rides along (C-4, C-5).
  - **c4:** the change shows up as a regenerated fixture diff, and the capture test fails on drift without the update variable.

### Task 4: P-6 and P-8 notifier body

- **Seat:** build
- **After:** 3
- **Waits on questions:** none
- **Paths:** `internal/approvalnotify/`, `internal/approvalfixtures/`, `docs/design/approval-experience/gallery/`
- **Verify:** `go test -short -timeout 120s ./internal/approvalnotify ./internal/approvalfixtures`
- **Criteria:**
  - **c1:** the body shows the request id, workspace and expiry, and "Allow 1h" names its reach (P-6, [C-3](native-notification-gallery.md#2-the-owners-current-toasts-the-baseline)).
  - **c2:** the body does not repeat the headline when the title shows it (P-8, C-2).
  - **c3:** a Linux re-capture of the changed body is in the gallery beside the earlier one, with provenance.

### Task 5: P-9 refusal text without internal paths

- **Seat:** build
- **After:** 3
- **Waits on questions:** none
- **Paths:** `internal/cli/`, `internal/approvalfixtures/fixtures/state-stale.json`
- **Verify:** `go test -short -timeout 120s ./internal/cli -run 'Approve|ApprovalCapture' && go test -short -timeout 120s ./internal/approvalfixtures`
- **Criteria:**
  - **c1:** the not-confirmable refusal (exit 6) names the next step and no scope-file path ([C-7](native-notification-gallery.md#2-the-owners-current-toasts-the-baseline)).
  - **c2:** `state-stale` is regenerated by the capture test, not edited by hand, and the diff shows the new text.

### Task 6: Mac capture run, M-1 to M-13

- **Seat:** verify
- **After:** 2
- **Waits on questions:** none
- **Paths:** `docs/design/approval-experience/mac-capture-runner.md`, `docs/design/approval-experience/gallery/`
- **Verify:** `go test -short -timeout 120s ./internal/approvalfixtures`
- **Criteria:**
  - **c1:** the checks M-1 to M-13 in [`mac-capture-runner.md`](mac-capture-runner.md#4-mac-checks) are run on the owner's Mac and recorded in its [run record](mac-capture-runner.md#7-run-record).
  - **c2:** each native capture is folded into its fixture with the seven provenance keys; a check that could not run stays `missing` with a reason.
  - **c3:** nothing from M-11 to M-13 (the baseline) is taken as evidence of how any other macOS notification behaves.

**Gate, not a question.** This task cannot start until the owner unlocks the Mac and grants Screen
Recording to the Mac agent's session
([§7.3](mac-capture-runner.md#73-what-m-1-to-m-13-still-need)). If that access is absent when the task
is reached, end it with an `access` obstacle naming that, and do not substitute a Linux capture.

### Task 7: Close NG-D5 in the design

- **Seat:** design
- **After:** 2, 3, 4, 5
- **Waits on questions:** none
- **Paths:** `docs/design/approval-experience/native-notification-gallery.md`
- **Verify:** `go test -short -timeout 120s ./internal/approvalfixtures`
- **Criteria:**
  - **c1:** NG-D5's Built column and the "Bounded Linux implementation status" paragraph of §4 say what is built, with the Linux recapture as evidence.
  - **c2:** the coverage and evidence counts in §1.4 match the fixture set after Tasks 2 to 5, checked by running the counts before writing them.
  - **c3:** Mac evidence is stated as built only if Task 6 ran; otherwise it stays missing, and NG-D5 stays partial for that reason alone.

## Findings to report, not tasks

- **P-3, owner's script.** The `osascript` fallback sets `default button "Allow once"`, and the script
  calls alerter 26.5 with single-dash flags, which it rejects, so nothing is posted
  ([B-4](native-notification-gallery.md#2-the-owners-current-toasts-the-baseline),
  [B-7](native-notification-gallery.md#b-7)). The dotfiles are the owner's to change.
