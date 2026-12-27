---
title: "Plan: Apple Container file-cost follow-ups — upstream drafts and the Mac volume probe"
date: 2026-12-08
status: accepted
stage: DECIDED
planning-actions: none
next: "The design-seat handoff into docs/design/vm-local-volumes.md and docs/design/vm-local-volumes-plan.md is complete; Task t3 (docs seat) is scoped solely to docs/research/apple-container-file-cost.md (verifying the six §5 probe answers, frontmatter next:, and status prose against docs/lab-reports/2026-12-21-mac-ac-volume-probe.md, container 1.8.0, run 50986068079)."
depends-on:
  - apple-container-file-cost.md
tags: [plan, research, macos, apple-container, virtiofs, performance, volumes]
summary: "Execution record for the follow-ups to apple-container-file-cost.md. The VZ virtio-fs Feedback Assistant and apple/container discussion drafts (t1), the fresh-volume/reverse-mount probe work (t2), the Mac runner probe artifact (docs/lab-reports/2026-12-21-mac-ac-volume-probe.md), and the design-seat handoff into vm-local-volumes.md and vm-local-volumes-plan.md are complete; Task t3 (docs seat) owns only the apple-container-file-cost.md record and verification."
---

# Plan: Apple Container file-cost follow-ups — upstream drafts and the Mac volume probe

**Status:** 2026-12-22 (`DECIDED`; Mac probe artifact landed and design-doc handoff complete; Task
`t3` scoped to [`apple-container-file-cost.md`](apple-container-file-cost.md) on the `docs` seat).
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
- **Complete in the repository:**
  1. Task `t1` is implemented in `d7af4d619`: the Feedback Assistant cache-policy request and the
     `apple/container` discussion #1516 comment are ready to review and submit manually in
     [`apple-container-file-cost.md` §6](apple-container-file-cost.md#6-upstream-drafts-ready-to-file-unfiled).
  2. Task `t2` is implemented in `8c5a1929c`: step 1 of
     [`.github/workflows/ac-volume-probe.yml`](../../.github/workflows/ac-volume-probe.yml)
     records a fresh volume's initial root listing, yolo's and the reverse mount orders, filesystem
     types, and `/proc/mounts` lines.
- **Mac probe artifact landed and design handoff complete (2026-12-22):** the maintainer ran
  [`.github/workflows/ac-volume-probe.yml`](../../.github/workflows/ac-volume-probe.yml) on Apple
  Container `1.8.0` (run `50986068079`) and checked the artifact into
  [`docs/lab-reports/2026-12-21-mac-ac-volume-probe.md`](../lab-reports/2026-12-21-mac-ac-volume-probe.md)
  and [`docs/lab-reports/2026-12-21-mac-ac-volume-probe/`](../lab-reports/2026-12-21-mac-ac-volume-probe/)
  (`5b39d501c`). The design seat has recorded the P3, `lost+found` (`VL-D13`), and per-VM
  volume-count (20 attached, `Code=1` at 24; counts 21–23 untested; `VL-D8`) answers in
  [`docs/design/vm-local-volumes.md`](../design/vm-local-volumes.md) and
  [`docs/design/vm-local-volumes-plan.md`](../design/vm-local-volumes-plan.md). Task `t3` (`docs`
  seat) is scoped strictly to [`docs/research/apple-container-file-cost.md`](apple-container-file-cost.md)
  ([§5](apple-container-file-cost.md#5-a-planned-probe-on-the-mac-runner) verification, frontmatter
  `next:`, and status prose), with no `docs/design/` edits remaining.

## Map

| Path | Task | Change |
| :--- | :--- | :--- |
| `docs/research/apple-container-file-cost.md` | `t1` complete, `t3` (`docs` seat) | The two upstream drafts are written; `t3` owns the six `MEASURED` probe results from [`2026-12-21-mac-ac-volume-probe.md`](../lab-reports/2026-12-21-mac-ac-volume-probe.md) in [§5](apple-container-file-cost.md#5-a-planned-probe-on-the-mac-runner) plus frontmatter `next:` and status prose |
| `.github/workflows/ac-volume-probe.yml` | `t2` complete | Step 1 records fresh-volume root contents (`ls -A` before `touch`, including `lost+found`), `/proc/mounts`, and the reverse `-v` mount order beside yolo's order |
| `docs/design/vm-local-volumes.md`, `docs/design/vm-local-volumes-plan.md` | design-seat handoff complete | Recorded the measured P3, `lost+found` (`VL-D13`), and per-VM volume-count (20 attached, `Code=1` at 24; 21–23 untested; `VL-D8`) answers on the design seat; do not edit under `t3`'s `docs` seat |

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
  produce [§5](apple-container-file-cost.md#5-a-planned-probe-on-the-mac-runner)'s answers. Task `t3` must copy only the measured figures from [`docs/lab-reports/2026-12-21-mac-ac-volume-probe/`](../lab-reports/2026-12-21-mac-ac-volume-probe/) (`5b39d501c`); never fill in
  estimated or extrapolated numbers.
- **Do not file upstream reports automatically:** both drafts in `t1` are for the maintainer to
  review and submit manually.

---

## Tasks

### Task t1: Draft the VZ virtio-fs cache-policy Feedback Assistant report and `apple/container` discussion #1516 comment

- **State:** Complete in `d7af4d619`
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

- **State:** Complete in `8c5a1929c`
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

- **State:** In progress on the `docs` seat (artifact landed in [`docs/lab-reports/2026-12-21-mac-ac-volume-probe.md`](../lab-reports/2026-12-21-mac-ac-volume-probe.md); design-doc handoff in `vm-local-volumes.md` and `vm-local-volumes-plan.md` completed by the design seat)
- **After:** t2
- **Seat:** docs
- **Waits on questions:** none
- **Scope:** `docs/research/apple-container-file-cost.md`
- **Verify:** Confirm every recorded figure in [`apple-container-file-cost.md` §5](apple-container-file-cost.md#5-a-planned-probe-on-the-mac-runner) matches the checked-in `ac-volume-probe` artifact in [`docs/lab-reports/2026-12-21-mac-ac-volume-probe/`](../lab-reports/2026-12-21-mac-ac-volume-probe/) (`answers.tsv`, `fsjs.tsv`, `wl-share.tsv`, `wl-vol.tsv`, `wl-mixed.tsv`), includes the runner's `container --version` (`1.8.0`, `>= 1.5.0`) and run date (`2026-12-22`), preserves both appendix headings and code blocks (`## Appendix: fs.js`, `## Appendix: imp.py`), and passes `scripts/vantage-check.sh check --strict docs/research/apple-container-file-cost.md`.
- **Criteria:**
  - **c1:** Confirm the prerequisite `ac-volume-probe` artifact is present on trunk at [`docs/lab-reports/2026-12-21-mac-ac-volume-probe.md`](../lab-reports/2026-12-21-mac-ac-volume-probe.md) and [`docs/lab-reports/2026-12-21-mac-ac-volume-probe/`](../lab-reports/2026-12-21-mac-ac-volume-probe/) (workflow run `50986068079`, Apple Container `1.8.0`, 2026-12-22; landed at `5b39d501c`).
  - **c2:** [`apple-container-file-cost.md` §5](apple-container-file-cost.md#5-a-planned-probe-on-the-mac-runner) records all six `MEASURED` probe answers with `container` version (`1.8.0`) and date (`2026-12-22`):
    - nested mount in both orders, `/proc/mounts`, and fresh-volume root (`lost+found`);
    - maximum volumes per VM up to 32 (20 attached, first refusal at 24; counts 21–23 untested) and first error;
    - one volume in two running containers;
    - `fs.js` on nested volume vs. shared folder;
    - Mac ↔ container `git status` timings;
    - `wl.sh` all-shared vs. all-volume vs. mixed.
  - **c3:** `docs/research/apple-container-file-cost.md` frontmatter `next:` and status prose are updated to remove the completed probe item and point to the design-seat handoff already recorded in [`docs/design/vm-local-volumes.md` §7](../design/vm-local-volumes.md#7-risks) and [`docs/design/vm-local-volumes-plan.md`](../design/vm-local-volumes-plan.md) (do not edit `docs/design/` in this `docs`-seat task).

- **Settled, do not re-open:** Report only what the workflow artifact measured; do not edit Go code, `docs/design/vm-local-volumes.md`, or `docs/design/vm-local-volumes-plan.md` in this task.
- **Fence:** Edit only `docs/research/apple-container-file-cost.md`.
- **Commit:** `docs(research): record Apple Container 1.8.0 volume probe results in section 5`
