---
title: "Mac at 0d981ae14: five owed macOS witnesses run on seatbelt-self, four pass and one partly; two new defects found while running them"
date: 2026-12-11
tags: [lab-report, macos, seatbelt, macos-user, witnesses]
summary: "Ran the macOS witnesses from roadmap items 54–57 that need no sudo, no runner stop and no config approval, on the owner's Mac with yolo 0.21.0+800 (0d981ae14), in a throwaway workspace. The Seatbelt profile disclosure (agent-safehouse §8.3) passes. The staged skills and briefing reach the agent, but the briefing does not open with the YOLO section when a user pack adds briefing prose. /bin/bash 3.2 noclobber refuses the second write. Two overlapping macos-user sessions share the later start's jail-start id. W-CH1 partly passes: Playwright's headless Chromium runs under seatbelt-self, but the full Chrome binary with --headless aborts silently (SIGABRT) inside the sandbox and runs outside it. Found on the way: an external program's stdout fails with EPERM when `yolo -- <cmd>` is redirected to a file outside the workspace, and the flapboard pack's loophole proxy dies at every launch because its user-scope url is unset, with a warning that does not name the setting."
---

# Mac at `0d981ae14`: five owed macOS witnesses on `seatbelt-self`

**Checked 2026-12-11 on the owner's Mac** (macOS 26.5, darwin/arm64), with `yolo` installed at
`0d981ae14` (0.21.0+800). Every launch ran in the throwaway workspace
`/Users/Shared/yolo/evidence/2026-12-10d/ws`, which has no config of its own, under the default
`seatbelt-self` setup and the owner's user config.

I picked only witnesses that need no `sudo`, no CI runner stop and no workspace config approval.
The rest of items 54–57 need one of those, or the owner at the display, or an outside account.

Evidence is in [`2026-12-11-mac-witnesses/`](2026-12-11-mac-witnesses/).

## Results

| Witness | Where it is owed | Result |
|---|---|---|
| Seatbelt profile disclosure on a real launch | [agent-safehouse §8.3](../research/agent-safehouse.md#83-disclose-the-profile-on-a-real-launch--small-cost-clear-ruling-behind-it) | **Pass** |
| Staged skills and briefing reach the agent (item 4 twin, by hand) | [manual checks §4](../plans/runbooks/macos-user-manual-checks.md) | **Pass**, with one note |
| `/bin/bash` 3.2 `noclobber` refuses an overwrite | [launcher updates, unverified on macOS](../reference/launcher-update-per-jail-start.md#unverified-on-macos) | **Pass** (behavior only) |
| Two macos-user sessions share the later start's id | same section | **Pass** |
| W-CH1: headless Chromium under `seatbelt-self` | [macos-user plan](../design/macos-user-model-plan.md#W-CH1) | **Partial** |

### Seatbelt profile disclosure

`yolo -- true` printed exactly one line after "Setting up the sandbox (Seatbelt profile +
bootstrap).":

```text
sandbox: Seatbelt profile /Users/Shared/yolo-staged/profile-yolo-ws-16fd714f-seatbelt-self.412148462178e77e.sb (deny-default, 737 lines) (--verbose prints it in full)
```

The same line is in `<ws>/.yolo/logs/launch.log`. With `--verbose`, the line ends "follows:" and
the full profile is printed from `(version 1)`. The profile's bracketed section comments, such as
`;;   [00-base]     profiles/00-base.sb`, print as written. See `w-seatbelt-1.txt` (line 156) and
`w-seatbelt-verbose-head.txt`.

### Staged skills and briefing

Inside the sandbox, `~/.claude/skills` holds `configuring-the-jail` and `diagnosing-the-jail`.
The briefing `~/.claude/CLAUDE.md` contains `# YOLO Environment — setup seatbelt-self`, but at
line 118, not first. The first heading is `# Agent Developer Guide` from the owner's own briefing
pack (`w-skills-noclobber.txt`).

**Note for `TestMacosUserStagedSkillsAndBriefingReachTheAgent`:** its assertion that the
briefing *opens with* `# YOLO Environment — setup ` holds only when no selected pack adds
briefing prose. On a real user config, the YOLO section comes after the user's prose. The test
fixture has no user briefing, so it still passes. Whether the YOLO section should come first is a
briefing-composition question, not a Mac one.

### `noclobber` under `/bin/bash` 3.2

Under `/bin/bash` 3.2.57 inside the sandbox, `set -o noclobber; echo a >f; echo b >f` refused the
second write with `f: cannot overwrite existing file` (`w-skills-noclobber.txt`). This shows the
behavior only. Showing that the open uses `O_CREAT|O_EXCL` needs `dtruss`, which needs root.

### Overlapping sessions share the later start's id

Session A printed `~/.local/state/yolo/jail-start`, slept 150 s, and printed it again. Session B
started 10 s after A, waited on the workspace lock, joined A's keeper ("Joined the background
yolo process … for 2 sessions"), and printed the record (`w-conc2-A.txt`, `w-conc2-B.txt`):

```text
A-START=1797046196 6257dfbc64bd3147af3db9c8af936b17
B-START=1797046254 75e21a4b524ec27dc0a4eacff3d076e4
A-END=1797046346   75e21a4b524ec27dc0a4eacff3d076e4
```

A's record moved to B's later id while A was still running, as designed. The claim's second half,
"at most one extra check per program", was not separately observed.

A first attempt with A sleeping only 25 s did not overlap: B's command started 31 s after A's
ended, because B waited for A's whole launch on the lock first.

### W-CH1: headless Chromium

`bc062d5e5` (the `ChromiumMachRendezvousAllowID` grant) is in the installed build. The script
[`wch1.sh`](2026-12-11-mac-witnesses/wch1.sh) installs Playwright 1.x and its Chromium inside the
sandbox, then launches it two ways (`w-ch1.txt`):

- **Playwright's `chromium.launch({headless: true})`**, which uses `chromium_headless_shell-1259`:
  the page returned `W-CH1-OK`, with no `MachPortRendezvousServer` trap. **Pass.** This is the path
  the forms workspace's tests take.
- **The full "Google Chrome for Testing" binary with `--headless --no-sandbox --disable-gpu
  --dump-dom`**: `Abort trap: 6` (exit 134), with nothing on stderr. The same command run
  unsandboxed on the host printed the DOM and exited 0. **Fails inside the sandbox only.**

The sandbox denial behind the abort is not recorded. `log show --predicate 'sender == "Sandbox"'`
failed with "Could not open local log store: Operation not permitted", because it needs an admin.
The negative case (a `bootstrap_check_in` of a name outside the three prefixes is denied) was not
run; it needs a small helper.

**Owed:** someone with admin, to capture the Sandbox log for the full-Chrome abort and run the
negative case.

## Found on the way

### 1. Redirecting `yolo -- <cmd>` to a file outside the workspace breaks the command

```text
$ yolo -- /bin/cat /etc/hosts > /Users/Shared/yolo/evidence/2026-12-11f/w-redirect-file.txt
cat: stdout: Operation not permitted          (exit 1)
$ yolo -- /bin/cat /etc/hosts | wc -l          → 20 lines, exit 0
$ yolo -- /bin/cat /etc/hosts > <ws>/inws.txt  → 20 lines, exit 0
```

When the launch's stdout is a regular file outside the paths the Seatbelt profile opens, a program
in the sandbox cannot write to the descriptor it inherited. The 11 lines in the file are yolo's own
host-side output. Bash built-ins in the same session (`echo`) could still write through it, but an
exec'd program could not (`w-redirect-file.err`, `w-skills-noclobber.txt`). `yolo -- make > ~/build.log`
and any script that captures a launch's output to a file outside the workspace fail this way.

### 2. The flapboard pack's loophole proxy dies at every launch

Each launch warned:

```text
Warning: host service 'flapboard' exited at startup (exit status 1) — the jail cannot reach it.
```

`~/.local/share/yolo-jail/logs/host-service-flapboard.log` holds only
`yolo-http-auth-proxy: url must be a non-empty http:// or https:// URL`, once per launch. The
flapboard pack's `loopholes/flapboard/loophole.toml` declares a user-scope `url` setting with no
default, and this Mac does not set it. The agents reach the hub through an `[env.set]
FLAPBOARD_URL` in the owner's dotfiles instead. The warning names neither the setting nor the
command that sets it, which the [happy-path principle](../reference/happy-path-principle.md)
requires. A loophole whose required setting is unset should not start at all, and its launch line
should name `yolo config set …` for that setting.

## What was not run, and why

The other witnesses in items 54–57 need one of the following:
- the owner at the display: W-KC5's keychain Allow dialog;
- `sudo`, or yolo's own account switch: W-SU3, HP-D2, the item 54 benchmark;
- config approval or user-config edits: secret env scoping, local pack clones, pack-built
  programs, FP-D26, dotted `packages`;
- an MDM or intercepting network: OQ-MT6;
- a running Apple Container or Podman machine: the warm-launch validation, OQ-SWB1;
- a CI dispatch: item 57.
