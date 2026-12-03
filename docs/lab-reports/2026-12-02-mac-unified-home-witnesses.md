---
title: "Mac at e40bb4c10: unified-home witnesses W-UH1, W-UH4, W-UH5, W-UH7 to W-UH10; a fresh workspace's first launch composes nothing the agent creates later, a moved guest workspace is refused, and each switch merges pi's generated session tree; the symlinked-home trace fix holds"
date: 2026-12-02
tags: [lab-report, macos, unified-home, apple-container, podman, seatbelt, tracing]
summary: "Run on the owner's Mac from a dev bundle at e40bb4c10. Pass: W-UH5 (both refusals word as designed; with Podman stopped, the Apple Container launch goes ahead with a 'Could not ask Podman' line), W-UH7 (says 'Merged 2 files', not 1), W-UH10, and W-UH4's writes in both directions (YOLO_HOST_DIR is empty in the account, so its commands needed the path spelled out). Fail or deviate: W-UH9, because after a move the guest launch is refused ('existing user file …/config.toml is in the way') and the guest's history.jsonl is an absolute link that dangles. W-UH1 reads 'ac', but the first Apple Container launch composes no projects link, because PlanCompose links only names that exist at launch. W-UH8 as written writes nothing, for the same reason. Every container switch merges pi's 46-file .pi/.yolo-sessions/<id> tree and keeps an identical history.jsonl link twice as .from-podman-self. W-UH6 was not run. 00a884893 is confirmed: a HOME through /var records its trace."
---

# Mac at `e40bb4c10`: the unified-home witnesses

**Checked 2026-12-02 on the owner's Mac** (macOS 26.5, darwin/arm64, Podman machine aarch64),
at main `e40bb4c10`. Every launch used:
- the dev bundle `just build-dev-bundle` emitted at that commit (`launcher.txt`);
- a fresh workspace per witness under `/Users/Shared/yolo/uh/` (W-UH9's moved to
  `/Users/Shared/yolo/uh2/`), left in place;
- no workspace config, because the user config already selects `claude`, which avoided a
  config-approval step;
- stdin closed;
- every `YOLO_*` variable and `PI_CODING_AGENT_DIR` unset;
- `YOLO_ALLOW_MISSING_PROGRAMS=1`, because the owner's `board` and `pi` fork builds fail on
  darwin.

The "terminals" of W-UH5 and W-UH8 were background launches. No CI job was running on this
Mac's runner. The Podman machine was stopped and started again for W-UH5. Nothing in yolo was
changed.

CI is green at `e40bb4c10`. The fix for the 2026-11-27 report landed as `00a884893`.

## Observed

### 0. `00a884893` (traces under a symlinked home), confirmed

| HOME | Launcher lanes |
| :--- | ---: |
| `/var/folders/…/T//trc.…/home`, through the `/var` link | 1 (it was 0) |
| `/private/var/folders/…/home` | 1 |

In addition, `TestRunRunInvocationTraceOutlivesTitleRestore`,
`TestRunRunInvocationTraceFinalizesWithNoIndicator` and
`TestOpenTraceStoreAcceptsSymlinkedAncestorsButNotARootLink` pass natively
(`replay-paths.txt`, `trace-tests.txt`).

One line to look at: the macos-user keeper in W-UH4 printed `yolo: trace lane unavailable;
continue with host-perf.log and inspect trace-store admission` at teardown (`w-uh4-1.txt`,
`w-uh4b-3.txt`). It was not investigated.

### 1. Results by witness

| Witness | Result | Detail |
| :--- | :--- | :--- |
| [W-UH1](../design/unified-workspace-home.md#mac-checks) | **Reads `ac`; the layout deviates** | [§2](#2-w-uh1-the-first-launch-in-a-fresh-workspace-composes-nothing-the-agent-creates-later) |
| [W-UH4](../design/unified-workspace-home.md#mac-checks) | **Pass**, with the witness's commands adjusted | [§5](#5-w-uh4-writes-both-ways-pass-with-two-harness-gaps) |
| [W-UH5](../design/unified-workspace-home.md#mac-checks) | **Pass** | [§4](#4-w-uh5-and-w-uh10-pass) |
| [W-UH6](../design/unified-workspace-home.md#mac-checks) | **Not run** | It needs a workspace whose homes a yolo from before slice 1 made |
| [W-UH7](../design/unified-workspace-home-guest-plan.md#mac-checks) | **Pass, except the line's count** | `Merged 2 files from 1 homes …`, not `1 files`: the guest's `jail-history/<hash>.jsonl` also moves. `s.jsonl` sits once under `unified-home`, and `projects` → `../../../../unified-home/.claude/projects` (`w-uh7-*.txt`) |
| [W-UH8](../design/unified-workspace-home-guest-plan.md#mac-checks) | **The refusal passes; the writes fail as written** | [§3](#3-w-uh8-as-written-writes-nothing) |
| [W-UH9](../design/unified-workspace-home-guest-plan.md#mac-checks) | **Fail** | [§6](#6-w-uh9-fails-a-moved-guest-workspace-is-refused-and-one-link-dangles) |
| [W-UH10](../design/unified-workspace-home-guest-plan.md#mac-checks) | **Pass** | [§4](#4-w-uh5-and-w-uh10-pass) |

### 2. W-UH1: the first launch in a fresh workspace composes nothing the agent creates later

Redone in a second fresh workspace, `w-uh1b`, listing the three homes after each launch
(`w-uh1b-layout.txt`):

| After | `unified-home/.claude` | Apple Container's slice `.claude` | Podman's slice `claude` | Launch line |
| :--- | :--- | :--- | :--- | :--- |
| 1. Apple Container writes `w-uh1.jsonl` | empty | `projects/`, `jail-history/` real directories; `history.jsonl` → `/home/agent/.claude/jail-history/<hash>.jsonl`; **the session is in the slice** | none | none |
| 2. Podman reads it | `projects/`, `jail-history/`, `history.jsonl` | entries gone (merged) | `projects` → `/workspace/.yolo/unified-home/.claude/projects`, `jail-history` → …, `history.jsonl` → `/home/agent/…` | `Merged 49 files from 1 homes …`, then `ac` |
| 3. Apple Container again | adds **`history.jsonl.from-podman-self`** | `projects`, `jail-history` links; plus `history.jsonl.from-podman-self` → `/workspace/.yolo/unified-home/.claude/history.jsonl.from-podman-self` | `history.jsonl` gone | `Merged 47 files from 1 homes … 1 kept twice (<name>.from-<setup>).`, then `ac` |

Three findings:

1. **The first launch composes no link for a directory the agent makes later.**
   `PlanCompose` (`internal/unifiedhome/compose.go:48`) plans a step only for names in the
   slice's or the unified home's listing at launch. A fresh workspace has neither `projects`
   nor `jail-history`, so the first session of each setup writes into its own slice, and the
   files move only at the next quiesced launch. W-UH1's expectation (`projects` a link in
   Apple Container's slice) holds from the second Apple Container launch on.
2. **Every switch merges pi's generated per-session tree.** Of the 50 entries in
   `unified-home` after step 3, 46 are under `.pi/.yolo-sessions/<id>/` (`w-uh1b-unified-files.txt`).
   They are mostly links into `/home/agent/.pi/agent/…`, plus a generated `settings.json` and
   `models.json`. That tree is what the `Merged 49` and `Merged 47` lines count. UH-D2 says
   generated paths stay in the slice.
3. **An identical yolo-laid link is kept twice.** `history.jsonl` is the same link
   (`/home/agent/.claude/jail-history/<hash>.jsonl`) in both container slices. After the
   switch back, the unified home holds it as `history.jsonl` and as
   `history.jsonl.from-podman-self`, and Apple Container's slice gains a link to the second.
   W-UH6's rule is "no `.from-` name unless two files differed". The line also prints the
   placeholder `<name>.from-<setup>` literally rather than the name.

### 3. W-UH8 as written writes nothing

In a fresh workspace, `~/.claude/projects` does not exist in either setup. So both writers'
appends fail with `sh: line 1: /home/agent/.claude/projects/c.jsonl: No such file or
directory`, 15 times each (`w-uh8-t1.txt`, `w-uh8-t2.txt`). That is the first finding of [W-UH1](#2-w-uh1-the-first-launch-in-a-fresh-workspace-composes-nothing-the-agent-creates-later) again.

The refusal part passes. With Podman's writer and the guest's writer running,
`seatbelt-yolo-account` printed `Refusing to launch: seatbelt-self is running for this
workspace and shares its home with seatbelt-yolo-account. Stop it with yolo stop --setup
seatbelt-self, then launch again.` and exited 1 (`w-uh8-t3.txt`).

A rerun with `mkdir -p ~/.claude/projects` first (`w-uh8b-*.txt`):
- `c.jsonl` landed in `setups/podman-self/home/claude/projects/`, and `g.jsonl` in
  `setups/seatbelt-self/home/.claude/projects/`;
- both were real directories, and neither file reached `unified-home`.

My shortened guest loop ended before the third launch checked, so that run's account launch
ran and is no evidence either way.

### 4. W-UH5 and W-UH10 pass

**W-UH5** (`w-uh5-*.txt`):
- With Apple Container holding a `sleep 600` jail, Podman was refused: `Refusing to launch:
  apple-container-self is running for this workspace and shares its home with podman-self.
  Stop it with yolo stop --setup apple-container-self, then launch again.`
- `seatbelt-self` ran beside it and printed `GUEST-RAN`.
- Then the Podman machine was stopped, the jail stopped with `yolo stop --setup
  apple-container-self`, and Apple Container launched again. It was **not refused**. It printed
  `Could not ask Podman whether podman-self is running for this workspace; its keeper and
  sessions say it is not, so this launch goes ahead.`, then `The seatbelt-self home waits to
  merge into this workspace's shared home: yolo could not ask the container runtime whether a
  jail of this project is running. Run yolo stop and launch again to merge it.`, and ran.
- The Podman machine was started again afterwards.

**W-UH10** (`w-uh10.txt`) printed UHG-D12's first line in full:
`This setup keeps a private home: the yolo account's access to this workspace's shared home is
not verified yet, so its sessions are not shared with the workspace's other setups. A later
release shares them.` `~/.claude` held no `projects`. `history.jsonl` is an absolute host-path
link, and `jail-history` a real directory.

### 5. W-UH4: writes both ways pass, with two harness gaps

Setup: two `seatbelt-self` launches made `unified-home/.claude/projects`. Then:

| Step | Result |
| :--- | :--- |
| the account writes `a` | **as written it fails**: `$YOLO_HOST_DIR` is empty in the account's environment (`HOSTDIR=`), so the path was `/.yolo/…`; spelled out absolutely, it succeeds |
| you read it and append `u` | `a`, rc 0 |
| the account reads it and appends `a2` | **as written it fails**: `cat: stdout: Operation not permitted`, because the sandbox refuses `cat`'s write to a stdout redirected to a file. Read with the shell's `read` instead, it printed `READ:a`, `READ:u`, `APPENDED` |
| the account makes `~/.claude/probe/f`; you `mv -n` it into the unified home and link it back | rc 0; the link is `../../../../unified-home/.claude/probe` |

The final `w-uh4-a` holds `a`, `u`, `a2`. The file and its directory carry `group:_yolojail
inherited allow …` and the same entry for a second UUID (`w-uh4b-4.txt`, `w-uh4-5.txt`). The
account's slice `.claude` is owned by `_yolojail`. Whether this opens the gate (UHG-D8) is the
other agent's call, given the two adjusted commands.

### 6. W-UH9 fails: a moved guest workspace is refused, and one link dangles

After W-UH7, the workspace moved from `/Users/Shared/yolo/uh/w-uh7` to
`/Users/Shared/yolo/uh2/w-uh7`.

**The links, before any launch** (`w-uh9-0.txt`):

| Link in the slice | Target | Resolves? |
| :--- | :--- | :--- |
| `projects` | `../../../../unified-home/.claude/projects` | yes |
| `jail-history` | `../../../../unified-home/.claude/jail-history` | yes |
| `history.jsonl` | `/Users/Shared/yolo/uh/w-uh7/.yolo/setups/seatbelt-self/home/.claude/jail-history/b4ea6ab705eb.jsonl` | **no, it dangles** |

**The launch** `yolo --setup seatbelt-self -- …` from the new path exited 1 (`w-uh9-1.txt`):

> refusing macos-user inherited preflight scope: existing user file
> /Users/Shared/yolo/uh2/w-uh7/.yolo/setups/seatbelt-self/home/.config/yolo-jail/config.toml
> is in the way, and the home-overlay installer cannot prove it is a file it delivered before,
> so installing the user config there could overwrite it. Review it, …, then move it aside (mv
> … config.toml.moved-aside) and relaunch

The same workspace had relaunched without this before the move. The overlay ledger
(`.yolo-home-overlay-installed.json`) lists the file by relative path
(`.config/yolo-jail/config.toml`), with digests. The slice's launchers in `.yolo/bin/launch/`
also embed the old absolute path. It was not dug into further, and the file was not moved
aside.

## Fixed and committed

Nothing. This report only.

## Open

1. **Composition at the first launch.** *Decision needed:*
   - whether composition creates the shared directories the selected packs declare (for
     example `projects`, `jail-history`), so that a fresh workspace's first session writes
     through a link;
   - or whether the first-launch window is accepted, in which case W-UH1 and W-UH8 need their
     expected outputs changed.
2. **The merge takes pi's `.pi/.yolo-sessions/<id>/` and yolo-laid links.** *Decision needed:*
   - whether `stayPaths` should name pi's per-session tree as generated;
   - whether two identical links count as one file;
   - and the line's literal `<name>.from-<setup>`.
3. **W-UH9.** *Decision needed:*
   - the guest's `history.jsonl` link is absolute, so it should be relative, or laid fresh each
     launch;
   - the preflight refusal after a move, which the ledger apparently ties to the old path.
4. **W-UH4's harness.** *Decision needed:*
   - whether `YOLO_HOST_DIR` should reach the account's command;
   - or whether the witness's commands change to the absolute path, and how the gate (UHG-D8)
     reads this pass.
5. **W-UH7's count** ("2 files" against the expected "1 files") and **W-UH6**, still owed.
   *Decision needed:* amend W-UH7's expected text, and say whether W-UH6 should be run with
   homes the installed older `yolo` makes.
6. **The keeper's `trace lane unavailable` line** at macos-user teardown. *Decision needed:*
   whether it is expected.

## Evidence

All of it is under `/Users/Shared/yolo/evidence/2026-12-02a/`, captured at `e40bb4c10`
(`HEAD.txt`). The workspaces themselves are left under `/Users/Shared/yolo/uh/` and
`/Users/Shared/yolo/uh2/`.

| File | Contents |
| :--- | :--- |
| `replay-paths.txt`, `trace-tests.txt` | [the trace fix](#0-00a884893-traces-under-a-symlinked-home-confirmed) |
| `build-dev-bundle.txt`, `launcher.txt` | the dev bundle |
| `w-uh1-*.txt`, `w-uh1b-*.txt`, `w-uh1b-layout.txt`, `w-uh1b-unified-files.txt` | W-UH1, both workspaces |
| `w-uh4-*.txt`, `w-uh4b-*.txt`, `w-uh4c-3.txt` | W-UH4, as written and adjusted |
| `w-uh5-t1.txt` to `w-uh5-t4.txt`, `w-uh5-*stop.txt`, `podman-start.txt` | W-UH5 |
| `w-uh7-*.txt` | W-UH7 |
| `w-uh8-t*.txt`, `w-uh8b-t*.txt` | W-UH8 and its rerun |
| `w-uh9-*.txt` | W-UH9 |
| `w-uh10.txt` | W-UH10 |
