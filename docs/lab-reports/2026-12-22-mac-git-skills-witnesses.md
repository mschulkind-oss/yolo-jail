---
title: "Mac: git-sourced skills witnesses W-GSS1 to W-GSS3"
date: 2026-12-22
tags: [lab-report, macos, apple-container, seatbelt, skills, witnesses]
summary: "W-GSS1 to W-GSS3 from git-skills-aws-verification.md on the owner's Mac. Apple Container maps and copies a git-sourced skill, and an attach with the cache removed and the origin offline gives identical output. Both Seatbelt modes register the skill under the staged pack root and run it through its links, with sealed modes. Seatbelt has no attach, so the same offline step is a fresh launch, which refuses with the right next step but blames git. The guard tests pass with one darwin skip."
---

# Mac: git-sourced skills witnesses (W-GSS1 to W-GSS3)

**Run on 2026-12-22 on the owner's Mac:** Apple M1 Max, arm64, macOS 26.5 (25F71), APFS, Apple Container 1.8.0 (Homebrew), system `/usr/bin/git`. These are the [Mac checks](../plans/git-skills-aws-verification.md#mac-checks) for [Git sourced skills](../reference/git-sourced-skills.md). No AWS or credential call was made.

- **Launchers:** both are from `just build-dev-bundle`, called by absolute path.
  - W-GSS2 used `yolo-jail 0.23.0+162.g792c8daca218`, built from main `792c8daca`.
  - The CI runner's after-job cleanup deleted that bundle mid-run (see [Open](#open)), so W-GSS1 used `0.23.0+166.ge032b3122b9c`, built from main `e032b3122`.
- **Fixtures:** one fresh fixture per setup, built by [`mkfixture.sh`](2026-12-22-mac-git-skills-witnesses/mkfixture.sh), which is the plan's fixture setup with the base as a parameter. The bases were `/Users/Shared/yolo/gss-2026-12-22-{ac,sbself,sbacct}`, each with its own HOME, and all four suppressions were set.
- **Cleanup:** every fixture was deleted after its jail was confirmed gone.
- **Evidence:** each row's output is beside this report in [`2026-12-22-mac-git-skills-witnesses/`](2026-12-22-mac-git-skills-witnesses/), with the owner's username and an employer CA name redacted.

## Observed

| Witness | Result | Evidence |
|---|---|---|
| **W-GSS1 step 1**: Apple Container (`apple-container-self`), reading root and copy | **Pass.** Printed `payload-v1` then `sibling-v1`. `SKILL.md` is a regular file, not a link, and `hidden` is not registered. `scripts` points to `/home/agent/.yolo-packs/_skill-payloads/d6d063bb…/skills/chosen/scripts`, below the expected root. The guest's copy is writable (`-rw-r--r-- root`), as the plan says. | [`w1-run1.txt`](2026-12-22-mac-git-skills-witnesses/w1-run1.txt) |
| **W-GSS1 step 2**: held session, cache removed, origin offline, then attach | **Pass.** After readiness, the producer was still alive. Removing `packs/mirrors` and `packs/skill-payloads` and renaming the origin left `Attaching to existing jail (yolo-workspace-c8dc45ea-apple-container-self)...`, with output identical to step 1, exit 0. Neither cache was recreated. | [`w1-hold-attach.txt`](2026-12-22-mac-git-skills-witnesses/w1-hold-attach.txt), [`hold-attach-ac.sh`](2026-12-22-mac-git-skills-witnesses/hold-attach-ac.sh) |
| **W-GSS1 step 3**: release, stop, liveness | **Pass.** The held session printed `held-session-released` and exited 0. `yolo stop` then found no jail, and `container list` shows no `yolo-workspace-*` container. `captures/` is empty, so there are no capture or install markers. | same |
| **W-GSS2**: `seatbelt-self` (run as you) | **Pass.** `YOLO_PACK_ROOT=/Users/Shared/yolo-staged/packs/yolo-workspace-447fdfd9-seatbelt-self.sha256-1e2241e5…`, and the `scripts` link points into that same root's `_skill-payloads/`. It ran through the registration link: `payload-v1`, then `sibling-v1`. The marker is a regular file, mode `-r--r--r--`, owner `<owner>:_yolojail`. Payload directories are `dr-xr-xr-x` and files `-r--r--r--` (`probe.sh` is `-r-xr-xr-x`). Origin still clean (`git status` empty), owner unchanged, `captures/` empty. | [`w2-self-run1.txt`](2026-12-22-mac-git-skills-witnesses/w2-self-run1.txt) |
| **W-GSS2**: `seatbelt-yolo-account` (already provisioned, `_yolojail` UID 602) | **Pass**, the same shape as seatbelt-self, running as `id=_yolojail`. The root is `…/yolo-workspace-968e900c-seatbelt-yolo-account.sha256-0227a252…`, the registration files are `_yolojail:_yolojail`, and the payload is sealed the same way. Nothing was provisioned and no credential was changed. | [`w2-acct-run1.txt`](2026-12-22-mac-git-skills-witnesses/w2-acct-run1.txt) |
| **W-GSS2**: step 2 on both modes | **Not applicable as written; refusal observed.** macos-user keeps no jail between invocations (`yolo stop`: "every invocation is a fresh sandbox"). So the second command during the held session is a fresh launch, not an attach. With the cache gone and the origin offline, it refuses: `Refusing fresh launch: pack fixture/selected skills[0]: not fetched … run yolo pack install`. The refusal is correct, but its cause is wrong (below). Neither cache was recreated. | [`w2-self-hold-attach.txt`](2026-12-22-mac-git-skills-witnesses/w2-self-hold-attach.txt), [`w2-acct-hold-attach.txt`](2026-12-22-mac-git-skills-witnesses/w2-acct-hold-attach.txt), [`hold-attach.sh`](2026-12-22-mac-git-skills-witnesses/hold-attach.sh) |
| **W-GSS3**: filesystem and owned-copy guards | **Pass.** All three `go test` lines pass. The selected-refusal cases (`selected-case`, `selected-unicode-case`, `ancestor-case`, `selected-cycle`, `selected-dangling`, `selected-escape`, `marker-symlink`, `marker-bound`, `missing-*`, the license cases) and the `safe-support` omission group pass on APFS, which is case-insensitive. So do the no-follow archive fallback and owned-link sync. **One darwin skip:** `TestRemoveSealedSkillTreeOrdinaryCompatibilityAsUnprivilegedOwner` ("foreign-owner fixture needs a root parent; child runs as uid65534"), a Linux-only UID control. No test temp directory was left; the only new temp entries came from a CI parity job running at the same time. | [`w3-results.txt`](2026-12-22-mac-git-skills-witnesses/w3-results.txt) |

### Deviations from the plan

- **Fixture paths:** the base is `gss-2026-12-22-<setup>` rather than `/Users/Shared/yolo/git-skills-verification`, so each setup got its own fresh fixture, as the plan requires.
- **The probe:** the witness command ran as a script, `probe.sh`, in the workspace. It holds the plan's `sh -c` checks plus an `echo` of `YOLO_PACK_ROOT`, `HOME` and `id`, and an `ls -la` of the registration.
- **W-GSS1 readiness and release:** these used the held session's own stdout (`READY-HELD`) and stdin, not FIFOs in the workspace. A host FIFO inside Apple Container's virtiofs share isn't connected to the guest's end. The readiness event is still observed as a line, not timed, and the producer was confirmed alive after it.

## What this settles

Native mapping and copy on Apple Container, and registration through sealed links under the staged root on both macos-user modes. As the plan notes, it doesn't settle agent scanning, and it doesn't settle read-only integrity on Apple Container, whose guest copy is writable.

## Open

1. **The offline refusal names the wrong cause.** `internal/packsrc/store.go` `revParse` runs git with the mirror as its working directory. When the mirror directory is gone, Go reports `fork/exec <git>: no such file or directory`, and `revParse` maps that `os.ErrNotExist` to `ErrGitUnavailable`. The launch then says `git executable unavailable` and names the git path, even though git is present and only the mirror is missing. The refusal and its next step (`yolo pack install`) are still right. Filed as a yolo-jail ticket.
2. **Staged pack trees stay after exit** under `/Users/Shared/yolo-staged/packs/` for both Seatbelt fixtures. That's by design: content-keyed trees are kept (JD-14, `94b69651e`) until `yolo prune --apply`. They were left for prune.
3. **The CI runner's after-job cleanup deleted the dev bundle these witnesses were using.** It keeps the three newest bundles, and integration tests run on this Mac between launches had built newer ones. The witnesses were re-run on a fresh bundle; nothing was lost.
