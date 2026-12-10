---
title: "Mac at 6c327fe28: the neovim floor removal holds in seatbelt-self, but a seatbelt-self agent gets none of the env hygiene (EDITOR=cat, PAGER=cat), because only an interactive bash reads it, and SHELL is zsh"
date: 2026-12-09
tags: [lab-report, macos, seatbelt, macos-user, editor, env-hygiene]
summary: "Live seatbelt-self witness for 506c32cee, from a dev bundle at 6c327fe28. The Mac floor (yolo-noncontainer-profile) has no nvim or vim. The launch printed no nvim notice and made no host nvim-config mount. The owner's own [install.mise] neovim reached PATH through the mise shims (done-condition 4). VISUAL=nvim and the vi/vim aliases are still in the generated .bashrc, which is the plan's later task. Separately: in seatbelt-self, EDITOR, PAGER and GIT_PAGER are unset in the agent's own environment, and the generated files set them only in .bashrc, so only `bash -i` gets them. SHELL is /bin/zsh, and zsh -i, zsh -l and bash -l get none, so in the agent's sandbox `git var GIT_EDITOR` is vi and GIT_PAGER is less. Also re-confirmed at this commit: all 15 fork builds are still unavailable (the capture read fence, 2026-12-08 report), and traces record again since the store was cleared. And 4cb920773 is confirmed live: a read-write mount from ~/ works both ways, and ~ itself is still refused."
---

# Mac at `6c327fe28`: the editor floor in `seatbelt-self`, and the agent's missing env hygiene

**Checked 2026-12-09 on the owner's Mac** (macOS 26.5, darwin/arm64). It used:
- the dev bundle `just build-dev-bundle` emitted at main `6c327fe28` (`launcher.txt`);
- a fresh workspace, `/Users/Shared/yolo/evidence/2026-12-09a/ws-ed1`;
- the owner's user config, whose default setup is now `seatbelt-self`;
- stdin closed, and `YOLO_ALLOW_MISSING_PROGRAMS=1`.

Nothing in yolo was changed.

## Observed

### 1. The neovim floor removal (`506c32cee`) holds on `macos-user`

This is the live witness that
[§6 item 4 of the design](../design/baked-editor-preference.md#6-what-done-looks-like) and
[the plan](../design/baked-editor-preference-plan.md) leave to a Mac (`ed1.txt`):

| Check | Result |
| :--- | :--- |
| `nvim` or `vim` in the Mac floor (`/nix/store/…-yolo-noncontainer-profile/bin`) | **none** |
| the macos-user `~/.config/nvim` notice, or a `host-nvim-config` mount | **none** in the launch output |
| a user-declared editor (the owner's `[install.mise] neovim = "nightly"`) | **delivered**: `command -v nvim` is `~/.local/share/yolo-jail/macos-user/.yolo/mise/shims/nvim` |
| `vim` | `/usr/bin/vim`, macOS's own |

**Not done yet, as the plan expects.** The generated `.bashrc` still has `export VISUAL=nvim`
(line 32) and `alias vi='nvim'`/`alias vim='nvim'` (lines 114–115), from
`internal/entrypoint/shell.go`. The no-editor disclosure is not built either. These are the
`VISUAL` and alias tasks that have not landed. An empty-config run (done-condition 1) was not
made, because the owner's config is the one in use.

### 2. A `seatbelt-self` agent gets no env hygiene

AGENTS.md's env hygiene ("agents can't handle interactive UI") sets `PAGER`/`GIT_PAGER=cat`
and `EDITOR=cat`. On a container these are `-e` flags (`internal/cli/run/assemble.go`, lines
1277–1282) **and** `.bashrc` exports. On `macos-user`, a search of `internal/` finds them only in the
`.bashrc` template (`shell.go:238–247`). The generated `.zshrc` and `.bash_profile` hold only
the `YOLO_DARWIN_LOGIN_PATH` re-prepend.

Measured from inside the sandbox (`shell-env.txt`):

| Where | `EDITOR` | `PAGER` |
| :--- | :--- | :--- |
| the agent's own environment | unset | unset (`GIT_PAGER` too) |
| `bash -ic` | `cat` | `cat` |
| `bash -lc` | unset | unset |
| `zsh -ic` | unset | unset |
| `zsh -lc` | unset | unset |

`SHELL` is `/bin/zsh`. In a fresh repository in the sandbox, `git var GIT_EDITOR` is **`vi`**,
and `git var GIT_PAGER` is **`less`**. The first launch's probe ran `git commit --allow-empty`
with no `-m`, and git opened `vi`. Its stdin was closed, so it failed with `error: there was a
problem with the editor 'vi'` rather than hanging (`ed1.txt`).

**What that means for an agent (inferred, not run):**
- Claude Code's Bash tool runs commands in a snapshot of the user's `$SHELL` configuration, which
  here is zsh with none of these.
- So a `git commit` without `-m`, a `git rebase --continue` or a `git log` from the agent
  would open `vi` or `less` on a terminal the agent cannot drive.

A search for `EDITOR=cat` and `PAGER` finds no note of this in `settings-per-setup.md`, `macos.md` or
the macOS-user design docs.

### 3. Re-confirmed at `6c327fe28`

- **The capture read fence**
  ([2026-12-08 §5](2026-12-08-mac-seatbelt-self-read-write-mounts-from-home.md#5-every-macos-user-launch-loses-its-fork-builds-and-saved-programs-the-capture-read-fence-needs-a-write))
  is unchanged. The same `mkdir /Users/Shared/yolo-staged/captures/auto: operation not
  permitted` appears, and `pi`, `pi-profiler`, `tillr` and its siblings, `statemap` and
  `flapboard` are "not available" (30 such lines across the bootstrap and its summary).
- **Traces** record again: neither launch printed a decline, since the store was cleared on
  2026-12-08.
- **Launch time:** `launch.macos_user` took `107.785s` the first time, with `codex`,
  `copilot` and `claude` installed from the network, and `50.602s` the second.

### 4. `4cb920773` (read-write mounts from your home in `seatbelt-self`), confirmed live

This was checked with a second dev bundle at `793cdf94c`, which includes `4cb920773`
(`launcher-2.txt`, `HEAD-2.txt`). `mounts = [ { host = "~/yolo-mount-probe", at = "/ctx/probe",
mode = "rw" } ]` launched with exit 0 (`launch-rw.txt`):
- the agent read the seed file (`READ:hello`);
- it wrote a file (`WROTE`), and made a directory and a file in it (`MKDIR-OK`);
- on the host, all three are `matt:staff`, and appending to the agent's file as the owner
  worked.

The same layer naming `~` itself was refused at config validation, before the sandbox
(`launch-home.txt`): "the read-write source IS your home directory (/Users/matt)". The probe
folder was removed afterwards.

### 5. `930c79f69` (the capture read fence accepts `EPERM`), confirmed live

Checked with a third dev bundle at `6a93f4e77`, which includes `930c79f69`, in a fresh
workspace (`/Users/Shared/yolo/evidence/2026-12-09b/`, `launch.txt`):
- no `not in the store` and no `is not available` line;
- `codex`, `copilot` and `claude` were unpacked from their saved copies "by reflink";
- `pi --version` printed `1.8.0`, and `flapboard --version` printed `flapboard dev`;
- `launch.macos_user` took `84.760s`. That includes rebuilding `pi`'s fork and `flapboard`,
  whose sources had moved since their last good builds.

Also printed, and already known (the upstream issue it names): `yolo: ERROR: copilot 1.0.124
is installed. Copilot CLI 1.0.93 and newer cannot make HTTPS requests under macos-user self's
required SecurityServer deny`. So `copilot` is on PATH in `seatbelt-self`, but cannot reach
its service.

### 6. `37b8a8ec2` (the pager and editor defaults move to `guardrails`), confirmed live on 2026-12-10

`37b8a8ec2` moved `EDITOR`, `PAGER`, `GIT_PAGER` and `BAT_PAGER` out of the container's `-e`
flags and the `.bashrc` template, into an `[[env]]` entry of the opt-in `guardrails` pack. The
owner's user config selects `guardrails`.

Checked with `yolo` installed at `6d08c168b`, in a fresh workspace under
`/Users/Shared/yolo/evidence/2026-12-10b/` (`version.txt`, `env.txt`):

| Where | `EDITOR` | `PAGER` |
| :--- | :--- | :--- |
| the agent's own environment | `cat` | `cat` (`GIT_PAGER=cat`, `BAT_PAGER` empty) |
| `bash -ic`, `bash -lc`, `zsh -ic`, `zsh -lc` | `cat` | `cat` |

In a fresh repository in the sandbox, `git var GIT_EDITOR` and `git var GIT_PAGER` are both
`cat`. `VISUAL` is unset, which is the editor plan's done-condition 2.

**This holds only with `guardrails` selected.** That is the ruling the move encodes: without
the pack, a `seatbelt-self` agent is back to `vi` and `less`. Not measured here.

## Fixed and committed

Nothing. This report only.

## Open

1. **Settled by `37b8a8ec2`**, confirmed live on 2026-12-10 ([section 6](#6-37b8a8ec2-the-pager-and-editor-defaults-move-to-guardrails-confirmed-live-on-2026-12-10)): the variables are `guardrails`' `[[env]]`. Was: **env hygiene for `macos-user`.** *Decision needed:*
   - set `PAGER`, `GIT_PAGER`, `BAT_PAGER`, `EDITOR` (and later `VISUAL`) in the sandbox's
     session environment, as the container's `-e` flags do;
   - or emit them into the generated `.zshrc` and `.bash_profile` as well as `.bashrc`.

   The session environment covers every shell and the agent process itself, so it is the
   smaller surface. Pin it with a test that reads the macos-user session env, and fails when
   the `EDITOR=cat` entry is deleted.
2. **The editor plan's `macos-user` witness.** Done-conditions 2 and 3 (`VISUAL` unset, the
   aliases gone, `EDITOR=cat`) cannot hold on `macos-user` until item 1 is settled, because
   `EDITOR` is not `cat` there today. *Decision needed:* whether the plan's remaining tasks
   take item 1 with them.
3. Still open from 2026-12-08: the trace store's device-pinned identities. The capture read
   fence is fixed ([section 5](#5-930c79f69-the-capture-read-fence-accepts-eperm-confirmed-live)). The read-write home mount rule is fixed ([section 4](#4-4cb920773-read-write-mounts-from-your-home-in-seatbelt-self-confirmed-live))
   ([that report](2026-12-08-mac-seatbelt-self-read-write-mounts-from-home.md#open)).

## Evidence

All of it is under `/Users/Shared/yolo/evidence/2026-12-09a/`:

| File | Contents |
| :--- | :--- |
| `HEAD.txt`, `build-dev-bundle.txt`, `launcher.txt` | the commit, the dev bundle build, and the launcher used |
| `ed1.txt` | the first launch: `nvim`/`vim`/`VISUAL`/`EDITOR`, the `.bashrc` lines, PATH, the `vi` failure, the capture misses |
| `shell-env.txt` | the second launch: `SHELL`, and the env in each shell mode, plus `git var` |
| `build-dev-bundle-2.txt`, `launcher-2.txt`, `HEAD-2.txt` | the second dev bundle, at `793cdf94c` |
| `layer-rw.toml`, `launch-rw.txt`, `layer-home.toml`, `launch-home.txt` | `4cb920773`'s check: the read-write home mount, and the refused whole-home mount |
| `../2026-12-09b/` (`HEAD.txt`, `launcher.txt`, `launch.txt`, `ws/`) | `930c79f69`'s check |
| `ws-ed1/` | the workspace, with its generated home under `.yolo/setups/seatbelt-self/home` |
