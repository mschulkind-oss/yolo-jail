---
title: "Plan: Apple Container file-cost follow-ups — upstream drafts and the Mac volume probe"
date: 2026-12-08
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Task t1 (draft the VZ virtio-fs Feedback Assistant report and apple/container discussion #1516 comment in apple-container-file-cost.md) and Task t2 (add fresh-volume lost+found and reverse mount-order capture to .github/workflows/ac-volume-probe.yml); then the maintainer dispatches the probe on container 1.5.0+ and Task t3 records its results in §5"
depends-on:
  - apple-container-file-cost.md
tags: [plan, research, macos, apple-container, virtiofs, performance, volumes]
summary: "Execution plan for the remaining follow-ups in apple-container-file-cost.md, checked against d4170e8d1: §1–§3 are measured, §4 graduated into docs/design/vm-local-volumes.md, and .github/workflows/ac-volume-probe.yml is already committed (0da243092). Three tasks remain: drafting the VZ virtio-fs Feedback Assistant report and apple/container discussion #1516 comment (t1), adding fresh-volume root listing and reverse mount-order capture to the probe workflow (t2), and recording the Mac runner's probe results in §5 once the maintainer dispatches it on container 1.5.0+ (t3)."
---

# Plan: Apple Container file-cost follow-ups — upstream drafts and the Mac volume probe

**Status:** 2026-12-08, checked against `d4170e8d1` (`DECIDED`, partially complete).
[`apple-container-file-cost.md`](apple-container-file-cost.md) is the authority on the measurements,
workload analysis, and follow-up scope; the current tree wins on facts; this plan is execution
advice.

## Where the work stands

- **Measured and settled ([§1](apple-container-file-cost.md#1-the-setup)–[§3](apple-container-file-cost.md#3-what-this-means-for-a-large-python-and-django-monorepo)):** `fs.js`, `imp.py`, and the 100,000-file repository timings are
  recorded in [`apple-container-file-cost.md`](apple-container-file-cost.md#2-results), and the
  Python, Django, and Postgres follow-up without yolo is recorded in
  [`macos-vm-runtime-comparison.md`](macos-vm-runtime-comparison.md).
- **Graduated out of this document ([§4](apple-container-file-cost.md#4-a-design-sketch-vm-local-volumes-for-chosen-workspace-folders)):** the VM-local volumes sketch became its own decided design
  in [`docs/design/vm-local-volumes.md`](../design/vm-local-volumes.md) (with its companion seed
  [`docs/design/vm-local-volumes-plan.md`](../design/vm-local-volumes-plan.md)). Building side disks
  belongs to that plan, not this one; this plan only produces the Mac probe answers that unblock it.
- **Built in the tree ([§5](apple-container-file-cost.md#5-a-planned-probe-on-the-mac-runner) workflow):** [`.github/workflows/ac-volume-probe.yml`](../../.github/workflows/ac-volume-probe.yml)
  is committed (`0da243092`, SHA-pinned in `fdacfe3f1`). It is dispatch-only (`workflow_dispatch`),
  guarded by `github.repository == 'mschulkind-oss/yolo-jail'`, uses `set-safe-directory: false`,
  refuses `container` older than `1.5.0`, extracts `fs.js`, `imp.py`, `Containerfile`, and `wl.sh`
  directly from the docs at run time (all four extract cleanly at `d4170e8d1`), stops and restores
  `yolo-ac-builder`, and cleans up all `acprobe-<run id>-*` objects on failure too.
- **Still owed:**
  1. The two upstream drafts named in [`apple-container-file-cost.md`](apple-container-file-cost.md)'s frontmatter `next:` — a
     Feedback Assistant request for a cache policy on Virtualization.framework's (`VZ`) `virtio-fs`,
     and a comment for `apple/container` discussion #1516 — are not written yet (Task `t1`).
  2. Step 1 of `.github/workflows/ac-volume-probe.yml` tests nested mounting in yolo's order
     (`-v <share>:/workspace -v <vol>:/workspace/.venv`) and checks filesystem types, while
     [`vm-local-volumes.md` §7](../design/vm-local-volumes.md#7-risks) also relies on the same run
     to record `/proc/mounts` for both mount orders and whether a fresh volume's root contains
     `lost+found` (Task `t2`).
  3. The maintainer has not yet upgraded the self-hosted Mac runner's `container` to `1.5.0` or
     dispatched `.github/workflows/ac-volume-probe.yml`; recording its measured output in [§5](apple-container-file-cost.md#5-a-planned-probe-on-the-mac-runner) waits
     on that dispatch (Task `t3`).

## Map

| Path | Task | Change |
| :--- | :--- | :--- |
| `docs/research/apple-container-file-cost.md` | `t1`, `t3` | `t1`: add the unfiled Feedback Assistant draft (VZ `virtio-fs` cache policy) and the `apple/container` discussion #1516 comment draft; `t3`: record the six `MEASURED` probe results in [§5](apple-container-file-cost.md#5-a-planned-probe-on-the-mac-runner) and update frontmatter `next:` |
| `.github/workflows/ac-volume-probe.yml` | `t2` | Extend step 1 to record fresh-volume root contents (`ls -A` before `touch`, checking `lost+found`), `/proc/mounts`, and the reverse `-v` mount order beside yolo's order |
| `docs/design/vm-local-volumes.md`, `docs/design/vm-local-volumes-plan.md` | `t3` (handoff only) | Note the probe's P3, `lost+found`, and per-VM volume count ceiling answers once `t3` records them (do not implement side disks here) |

## Reuse and traps

- **Match the existing Feedback Assistant draft format:** use
  [`macos-vm-runtime-comparison.md` §4.3](macos-vm-runtime-comparison.md#43-draft-feedback-assistant-request)
  as the template — title, area, type, quoted body with a compact measured table, a `Filed: not yet`
  line for the FB number and date, and explicit notes on anything to re-check before filing.
- **Do not break the workflow's `awk` extractor:** `.github/workflows/ac-volume-probe.yml` extracts
  the first fenced code block after exact heading lines `## Appendix: fs.js` and
  `## Appendix: imp.py` in `docs/research/apple-container-file-cost.md`. Keep both headings and
  their fenced blocks intact when editing the document.
- **Self-hosted runner safety is pinned by tests:** any edit to
  `.github/workflows/ac-volume-probe.yml` must keep `workflow_dispatch` as the sole trigger and
  `github.repository == 'mschulkind-oss/yolo-jail'` on the job; `TestSelfHostedWorkflowsCannotBeTriggeredByAFork`
  and `TestSelfHostedJobsRefuseToRunForAFork` in
  [`integration/selfhostedtriggers_test.go`](../../integration/selfhostedtriggers_test.go) enforce
  both under `go test -short ./integration`.
- **No fabricated measurements:** Linux or nested-jail runs cannot execute Apple Container or
  produce [§5](apple-container-file-cost.md#5-a-planned-probe-on-the-mac-runner)'s answers. Task `t3` stays blocked on the maintainer's dispatch artifact; never fill in
  estimated or extrapolated numbers.
- **Do not file upstream reports automatically:** both drafts in `t1` are for the maintainer to
  review and submit manually.

---

## Tasks

### Task t1: Draft the VZ virtio-fs cache-policy Feedback Assistant report and `apple/container` discussion #1516 comment

- **After:** none
- **Seat:** docs
- **Waits on questions:** none
- **Scope:** `docs/research/apple-container-file-cost.md`
- **Verify:** Verify all quoted timings match [`apple-container-file-cost.md` §2](apple-container-file-cost.md#2-results) and [`macos-vm-runtime-comparison.md` §3.2](macos-vm-runtime-comparison.md#32-on-a-shared-mac-folder), confirm the workflow's `awk` extractor still extracts non-empty `fs.js` and `imp.py` blocks from `docs/research/apple-container-file-cost.md`, and run `scripts/vantage-check.sh check --strict docs/research/apple-container-file-cost.md`.
- **Criteria:**
  - **c1:** `docs/research/apple-container-file-cost.md` includes a Feedback Assistant draft requesting a configurable cache policy on Virtualization.framework's (`VZ`) `virtio-fs`, modeled on [`macos-vm-runtime-comparison.md` §4.3](macos-vm-runtime-comparison.md#43-draft-feedback-assistant-request) (title, area, type, summary, why it matters, measured comparison table, what we are asking for, and a `Filed: not yet` slot), led by [`macos-vm-runtime-comparison.md` §3.2](macos-vm-runtime-comparison.md#32-on-a-shared-mac-folder)'s measurements without yolo (Apple Container and `applehv` showing the shared VZ cost, with OrbStack's `virtiofs` row as the control on the same Mac) alongside [§2.1](apple-container-file-cost.md#21-per-file-cost-not-bandwidth)'s `fs.js` per-file figures.
  - **c2:** `docs/research/apple-container-file-cost.md` includes a ready-to-post comment draft for `apple/container` discussion #1516 (`https://github.com/apple/container/discussions/1516`) summarizing the per-file `virtiofs` vs. VM-local `ext4` measurements, noting that `applehv` shares the same VZ `virtio-fs` cost while OrbStack's `virtiofs` control runs near native, and carrying a `Posted: not yet` slot for the comment URL and date.
  - **c3:** Both `## Appendix: fs.js` and `## Appendix: imp.py` headings and code blocks remain unchanged, and frontmatter `next:` is updated to reflect that both drafts are ready for the maintainer to file.

- **Settled, do not re-open:** Keep all existing [§1](apple-container-file-cost.md#1-the-setup)–[§5](apple-container-file-cost.md#5-a-planned-probe-on-the-mac-runner) measurements and terms untouched; mark every number with its exact source section ([`apple-container-file-cost.md` §2.1](apple-container-file-cost.md#21-per-file-cost-not-bandwidth) or [`macos-vm-runtime-comparison.md` §3.2](macos-vm-runtime-comparison.md#32-on-a-shared-mac-folder)) and do not conflate `MEASURED` with `INFERRED`.
- **Fence:** Edit only `docs/research/apple-container-file-cost.md`. Do not submit anything to Feedback Assistant or GitHub.
- **Commit:** `docs(research): draft VZ virtio-fs Feedback Assistant report and discussion #1516 comment`

### Task t2: Capture fresh-volume root listing (`lost+found`) and reverse mount order in `ac-volume-probe.yml`

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `.github/workflows/ac-volume-probe.yml`
- **Verify:** `go test -short -timeout 180s ./integration -run 'TestSelfHosted(WorkflowsCannotBeTriggeredByAFork|JobsRefuseToRunForAFork)'`
- **Criteria:**
  - **c1:** Step 1 of `.github/workflows/ac-volume-probe.yml` records the fresh `$P-nest` volume's initial root listing (`ls -A /workspace/.venv` before creating any file, so `lost+found` presence is explicitly captured) and `/proc/mounts` lines for `/workspace` into `$B/results/answers.tsv`.
  - **c2:** Step 1 also runs a second check with the reverse `-v` argument order (`-v "$P-nest:/workspace/.venv" -v "$B/share:/workspace"`) and records its exit code, filesystem types, and `/proc/mounts` result beside yolo's order, matching [`docs/design/vm-local-volumes.md` §7](../design/vm-local-volumes.md#7-risks).
  - **c3:** The workflow retains `on: workflow_dispatch`, `if: github.repository == 'mschulkind-oss/yolo-jail'`, `set-safe-directory: false`, the `container >= 1.5.0` gate, and the `if: always()` cleanup/builder-restart step; the self-hosted trigger tests pass.

- **Settled, do not re-open:** Keep bare `container` commands with no yolo launch and no agent; keep all temporary objects prefixed with `acprobe-${GITHUB_RUN_ID}-` so the cleanup step removes them.
- **Fence:** Edit only `.github/workflows/ac-volume-probe.yml`. Do not add new workflow triggers or modify `integration/selfhostedtriggers_test.go`.
- **Commit:** `ci(probe): record fresh-volume root contents and reverse mount order in ac-volume-probe`

### Task t3: Record the Mac runner's `ac-volume-probe` results in [§5](apple-container-file-cost.md#5-a-planned-probe-on-the-mac-runner) and hand off to `vm-local-volumes`

- **After:** t2
- **Seat:** docs
- **Waits on questions:** none
- **Scope:** `docs/research/apple-container-file-cost.md`, `docs/design/vm-local-volumes.md`, `docs/design/vm-local-volumes-plan.md`
- **Verify:** Confirm every recorded figure in [`apple-container-file-cost.md` §5](apple-container-file-cost.md#5-a-planned-probe-on-the-mac-runner) matches the downloaded `ac-volume-probe` workflow artifact (`answers.tsv`, `fsjs.tsv`, `wl-share.tsv`, `wl-vol.tsv`, `wl-mixed.tsv`), includes the runner's `container --version` (`>= 1.5.0`) and run date, preserves the appendix headings, and passes `scripts/vantage-check.sh check --strict docs/research/apple-container-file-cost.md docs/design/vm-local-volumes.md docs/design/vm-local-volumes-plan.md`.
- **Criteria:**
  - **c1:** **External prerequisite (maintainer):** the maintainer upgrades `container` to `1.5.0` or later on the self-hosted arm64 Mac runner, dispatches `.github/workflows/ac-volume-probe.yml`, and supplies the `ac-volume-probe` artifact (if this prerequisite has not been run yet, stop with `OBSTACLE: access` naming the missing dispatch artifact rather than fabricating results).
  - **c2:** [`apple-container-file-cost.md` §5](apple-container-file-cost.md#5-a-planned-probe-on-the-mac-runner) records all six `MEASURED` probe answers with `container` version and date:
    - nested mount in both orders, `/proc/mounts`, and fresh-volume root (`lost+found`);
    - maximum volumes per VM up to 32 and first error;
    - one volume in two running containers;
    - `fs.js` on nested volume vs. shared folder;
    - Mac ↔ container `git status` timings;
    - `wl.sh` all-shared vs. all-volume vs. mixed.
  - **c3:** `docs/research/apple-container-file-cost.md` frontmatter `next:` is updated to remove the completed probe item, and [`docs/design/vm-local-volumes.md` §7](../design/vm-local-volumes.md#7-risks) and [`docs/design/vm-local-volumes-plan.md`](../design/vm-local-volumes-plan.md) record the measured P3, `lost+found`, and per-VM volume-ceiling answers (flagging P3 for re-opening if yolo's mount order failed).

- **Settled, do not re-open:** Report only what the workflow artifact measured; do not edit Go code or start implementing `vm-local-volumes.md` in this task.
- **Fence:** Edit only `docs/research/apple-container-file-cost.md`, `docs/design/vm-local-volumes.md`, and `docs/design/vm-local-volumes-plan.md`.
- **Commit:** `docs(research): record Apple Container 1.5.0 volume probe results in section 5`
