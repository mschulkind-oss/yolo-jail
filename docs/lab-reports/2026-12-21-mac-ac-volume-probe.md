---
title: "Mac runner: the ac-volume-probe prerequisite isn't met (container 1.1.0, probe never dispatched)"
date: 2026-12-21
tags: [lab-report, macos, apple-container, vm-local-volumes, witnesses]
summary: "Checked item-research-apple-container-file-cost-t3 on the owner's Mac for FORMS-MAC-5. The task's external prerequisite (c1) isn't met. The Mac runner has container CLI 1.1.0, the task needs 1.5.0 or later, and the current release is 1.8.0 (2026-12-15). .github/workflows/ac-volume-probe.yml has never run. OBSTACLE: access. There's no artifact to record, so §5 is unchanged."
---

# Mac runner: the `ac-volume-probe` prerequisite (t3)

**Checked 2026-12-21 on the owner's Mac**, the self-hosted arm64 runner: Apple M1 Max, macOS 26.5 (25F71). yolo-jail main was at `f082c29a6`.

[Task t3](../research/apple-container-file-cost-plan.md#task-t3-record-the-mac-runners-ac-volume-probe-results-in-5-and-hand-off-to-vm-local-volumes) records the `ac-volume-probe` artifact in [§5](../research/apple-container-file-cost.md#5-a-planned-probe-on-the-mac-runner). Its c1 is a maintainer prerequisite: upgrade `container` to 1.5.0 or later on the runner, then dispatch the workflow.

## Observed

| Check | Result |
|---|---|
| `container --version` on the runner | `container CLI version 1.1.0`, below the required 1.5.0 |
| Latest `apple/container` release | `1.8.0`, published 2026-12-15; Homebrew's `container` is also 1.8.0 |
| `gh run list --workflow ac-volume-probe.yml` | no runs |
| t3 c2, c3 | **Can't run yet.** There's no artifact, so nothing was recorded or fabricated. |

**OBSTACLE: access.** There's no `ac-volume-probe` artifact. Producing one takes two owner steps.

## Decision it needs

Both steps belong to the owner:
1. **Upgrade `container` on this Mac from 1.1.0 to 1.8.0.** It's a system change: it restarts Apple Container's services, so it stops the running `yolo-ac-builder` and any Apple Container jail. It may also change behavior yolo's Apple Container setup depends on.
2. **Dispatch `ac-volume-probe.yml`.** The workflow creates volumes on this Mac, so check free disk first (YOLO-JAIL-132-ac-parity-disk-guard).

Once the artifact exists, the Mac agent or a docs seat can do c2 and c3 from it.
