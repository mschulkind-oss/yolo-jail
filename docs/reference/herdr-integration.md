---
title: "herdr integration — running yolo inside herdr panes"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: 22073904f
covers:
  - internal/cli/run/herdragent.go
  - internal/cli/run/herdrresume.go
  - internal/cli/run/worktreegit.go
  - internal/cli/run/termprogram.go
  - internal/cli/terminal.go
  - internal/paths/worktreegit.go
  - internal/macosuser/seatbeltdeny.go
  - internal/macosuser/runplan.go
  - internal/macosuser/orchestrator.go
  - internal/packdecl/herdragent.go
  - internal/packdecl/contributes.go
  - internal/packload/packload.go
  - packs/omp/pack.toml
  - packs/claude/pack.toml
  - packs/codex/pack.toml
  - packs/pi/pack.toml
tags: [herdr, terminal, multiplexer, sessions, lifecycle, worktrees, host, notches, integration]
summary: "How yolo integrates with herdr panes: host-side agent hint, pane registration and labeling (herdragent.go, OQ-HR1), pack-declared herdr_agent (omp), host-built per-pane resume commands (herdrresume.go, HR-D11), linked-worktree common .git mount and Seatbelt allowance (worktreegit.go, HR-D12), kitty indicator stand-down (HR-D5), and the socket security boundary keeping all herdr handles out of jails (HR-D2, HR-D13)."
---

# herdr integration — running yolo inside herdr panes

**Status:** Verified 2026-12-03 against `22073904f`. All four shipped slices are built and
unit-tested (plus nested-jail verified where applicable): host-side pane registration and labeling
(`herdragent.go`, [OQ-HR1](#OQ-HR1)), pack-declared `herdr_agent` (`packs/omp/pack.toml`),
host-built per-pane resume (`herdrresume.go`, [HR-D11](#HR-D11)), and linked-worktree common `.git`
mounting plus Seatbelt allowance (`worktreegit.go` and `seatbeltdeny.go`, [HR-D12](#HR-D12)).
Real-host, rootless Podman, and macOS measurements remain unverified: see
[Unmeasured on real hosts and macOS](#unmeasured-on-real-hosts-and-macos).

[herdr](https://github.com/herdrdev/herdr) is a terminal multiplexer built for coding agents: a
background server owns every pane's terminal, reads each agent's screen to mark panes working,
blocked, done, or idle, and exposes a JSON Unix-socket API. herdr and yolo are two layers of one
setup: **herdr runs on the host and owns the terminals; yolo owns the environment inside each
pane** ([HR-D1](#HR-D1), [`what-yolo-is.md`](what-yolo-is.md)).

Without help, a jailed agent runs behind `yolo` and `podman`, so herdr sees only a plain shell.
yolo bridges that gap entirely from the host — **no herdr socket, binary path, or `HERDR_*` handle
ever crosses into a jail** ([HR-D2](#HR-D2), [HR-D13](#HR-D13)).

**Reads with:**

- [`herdr-agent-integration.md`](../design/herdr-agent-integration.md): vendored `herdr` pack for
  per-agent extensions under `host_management = "own"`, owning
  [OQ-HR5](../design/herdr-agent-integration.md#OQ-HR5)–[OQ-HR7](../design/herdr-agent-integration.md#OQ-HR7)
  and [OQ-HR9](../design/herdr-agent-integration.md#OQ-HR9).
- [`herdr-approvals.md`](../design/herdr-approvals.md): remote approval front end built on the
  launcher's pane tokens (`yolo_jail`, `yolo_project`).
- [`jail-lifetime-last-session-wins.md`](../design/jail-lifetime-last-session-wins.md): the
  per-jail keeper that isolates container jails from herdr pane-close signal bursts
  (`--sig-proxy=false`, `setsid`).
- [`agent-event-watchers.md`](../design/agent-event-watchers.md): pinging a running agent (never
  delivered through `herdr agent prompt`, [HR-D4](#HR-D4)).
- [`jail-home.md`](jail-home.md#storage-classes-and-the-durable-dir): worktrees and absolute paths
  git writes.
- [`host-agent-environment.md`](host-agent-environment.md#the-launch-path-and-which-copy-of-a-program-runs):
  how `yolo host` carries `HERDR_*` variables through unchanged.

| Part | Lives in |
| :--- | :--- |
| Host-side agent hint, `report-agent`, `report-metadata`, tokens, release, activation hint | `internal/cli/run/herdragent.go` |
| Host-built per-pane resume (`report-agent-session`, `O_NOFOLLOW` id reader, watcher) | `internal/cli/run/herdrresume.go` |
| Linked-worktree common `.git` discovery, scope check, container path collision | `internal/paths/worktreegit.go` |
| Container-jail worktree `.git` mount and host-path checkout bind guard | `internal/cli/run/worktreegit.go` |
| macOS Seatbelt `worktree-git-allow` read-write grant and ancestor traversal | `internal/macosuser/seatbeltdeny.go`, `runplan.go`, `orchestrator.go` |
| Kitty indicator stand-down in a herdr pane (`HR-D5`) | `internal/cli/terminal.go` |
| `TERM_PROGRAM` forwarding (without `HERDR_*`) | `internal/cli/run/termprogram.go` |
| Pack schema and validation for `herdr_agent` and `resume_args` | `internal/packdecl/herdragent.go`, `contributes.go`; `internal/packload/packload.go` |
| Shipped pack declarations (`herdr_agent`, `resume_args`) | `packs/omp/pack.toml`, `packs/claude/pack.toml`, `packs/codex/pack.toml`, `packs/pi/pack.toml` |

---

## Terms

- **herdr server.** The background process that owns every pane's terminal in one herdr session
  (distinct from the TUI client).
- **herdr session / herdr workspace.** Named with the product prefix to distinguish them from a
  yolo *workspace* (the directory a jail mounts) and a *jail session* (one `yolo` invocation in a
  shared jail).
- **Foreground process group.** The POSIX process group receiving keyboard signals on a terminal
  (`tcgetpgrp(3)`). herdr scans only this group when identifying agents.
- **Agent hint.** `HERDR_AGENT=<agent>` set on a host-visible process in the pane's foreground
  process group, telling herdr which agent's screen rules to apply.
- **Runtime client.** The host-side `podman run`, `podman exec`, or `container run` process
  spawned by the launcher (distinct from `conmon` and the container).
- **Resume command.** A command line stored by herdr for a pane and typed into that pane's host
  shell after a herdr server restart.

---

## How herdr detects agents and manages panes

Evidence below was sourced from herdr `v0.9.3` and `v0.9.5` and measured against headless `herdr`
0.9.3 panes where noted.

### Pane environment

Every managed herdr pane receives:

- `TERM=xterm-256color`, `COLORTERM`, `TERM_PROGRAM=herdr`, `TERM_PROGRAM_VERSION`;
- `HERDR_ENV=1`, `HERDR_SOCKET_PATH`, `HERDR_SESSION`, `HERDR_WORKSPACE_ID`, `HERDR_TAB_ID`,
  `HERDR_PANE_ID` (`HERDR_BIN_PATH` is set for plugin processes);
- outer multiplexer and agent handles stripped: `TMUX`, `TMUX_PANE`, `KITTY_WINDOW_ID` (but not
  `KITTY_PID`), `WEZTERM_PANE`, `ITERM_SESSION_ID`, `WT_SESSION`, `STY`, `ZELLIJ*`,
  `LC_TERMINAL*`, `CLAUDECODE`, `CLAUDE_CODE_SESSION_ID`, `CLAUDE_CODE_MESSAGING_TOKEN`,
  `CODEX_THREAD_ID`, `OMPCODE`.

### Detection, screen reading, and authoritative sources

- herdr classifies each pane into five states: `working`, `blocked`, `done`, `idle`, and `unknown`.
- By default it inspects the pane's foreground process group against known agent kinds (24 in
  v0.9.3, 22 with screen manifests) and reads the bottom of the screen plus terminal title and
  progress strings. `blocked` is strict and fires only on a visible approval/question UI.
- For agents hidden behind a wrapper or sandbox, herdr reads `HERDR_AGENT=<agent>` from
  `/proc/<pid>/environ` (Linux) or `KERN_PROCARGS2` (macOS) on **any** member of the foreground
  process group, including a child of the wrapper (measured).
- Only six official extension sources may override screen reading: `pi`, `omp`, `mastracode`,
  `opencode`, `kilo`, and `kimi`. Claude, Codex, Copilot, and agy always take state from the
  screen; their hooks report only session identity.
- Agents and wrappers can also self-report via `herdr pane report-agent`,
  `report-agent-session`, `report-metadata`, and `release-agent`.

### Pane close, restart, and worktrees

- **Closing a pane** sends `SIGHUP` to every process in the pane's terminal session, `SIGTERM`
  250 ms later, and `SIGKILL` 250 ms after that, from a process list captured once before the
  first signal (measured: HUP at *t*, TERM at *t* + 262 ms, then kill). Any process that called
  `setsid` sits in another session and is not signalled.
  - Because the container-jail keeper
    ([`jail-lifetime-last-session-wins.md`](../design/jail-lifetime-last-session-wins.md)) runs
    under `setsid` and holds pid 1 with `--sig-proxy=false`, closing one pane ends only that
    pane's session and never kills a shared container jail.
  - A herdr server restart closes every pane at once, ending all sessions so the keeper tears the
    jail down; herdr then restores the layout and types any stored resume commands into the
    restored panes 100 ms apart (`startup_per_agent_delay_ms`).
- **herdr worktrees** (`herdr worktree create`) run `git worktree add` under
  `~/.herdr/worktrees/<repo>/<branch-slug>` without `--lock` and open the checkout as a new herdr
  workspace. `herdr worktree remove` runs `git worktree remove`, which also deletes an ignored
  `.yolo/` directory (including `.yolo/home` and the workspace durable dir) without `--force`
  (measured with git 2.55.0).

---

## Behavior by notch

| Notch | What happens in a herdr pane |
| :--- | :--- |
| **Container jail** (`podman-self`, `apple-container-self`) | The launcher sets `HERDR_AGENT` on the runtime client, reports identity and the `🔒 JAIL <project>` border label + `yolo_jail`/`yolo_project` tokens via `herdr` on `PATH`, watches `<workspace>/.yolo/herdr-resume/<sessionKey>` for host-built resume commands, mounts outside linked-worktree `.git` dirs read-write, forwards `TERM_PROGRAM` (never `HERDR_*`), and stands down the kitty indicator. |
| **macos-user** (`seatbelt-self`, `seatbelt-yolo-account`) | Starts the sandbox under `env -i` with a closed variable list, so no `HERDR_*` crosses. Registers and releases the pane via `herdr pane report-agent` and `report-metadata` under `macosuserarm.go`'s signal arm (no runtime client exists to carry `HERDR_AGENT`). Grants Seatbelt `worktree-git-allow` for an outside linked-worktree `.git` dir. Each pane is its own sandbox (no attach). |
| **`yolo host`** | Unconfined. The agent runs directly (exec or child in the foreground group), so herdr detects it natively. `HERDR_*` are carried variables passed through unchanged ([`host-agent-environment.md`](host-agent-environment.md#which-copy-runs)). No jail label is applied (a jail marker on an unconfined notch would be a false safety signal). With `host_wrappers` on, herdr's native restore (`claude --resume <id>`) and `herdr agent start` route back through `yolo host`. |
| **herdr inside a jail** (`packages = ["herdr"]`) | Works functionally (nixpkgs carries herdr), and the socket is confined to the jail, but detaching ends the jail because the herdr client is the jail's command and [JL-P2](../design/jail-lifetime-last-session-wins.md#JL-P2) forbids anything inside a jail from holding it open. Documented as a use case, not a design target ([HR-D1](#HR-D1)). |

### Two writers on one agent config file

- Under `host_management` unset or `"none"`, yolo writes nothing to the real home, so
  `herdr integration install` is untouched.
- Under `host_management = "own"`, yolo owns the host agent config files; any edit
  `herdr integration install` makes is a second writer. By owner ruling [HR-D10](#HR-D10), yolo
  delivers its own herdr integration rather than importing host locations written by herdr's
  installer (see [`herdr-agent-integration.md`](../design/herdr-agent-integration.md)).
- One herdr artifact can still reach jail Claude today if the user ran
  `herdr integration install claude` on the host: the `SessionStart` hook entry in
  `~/.claude/settings.json` crosses through the claude pack's `readsHost = true` settings layer.
  The hook points at a host path absent in the jail and `HERDR_ENV` is unset, so it cannot report
  ([HR-D9](#HR-D9)).

---

## Host-side pane registration and labeling

Implemented in [`internal/cli/run/herdragent.go`](../../internal/cli/run/herdragent.go) (ruled in
core by [OQ-HR1](#OQ-HR1)).

### Trigger and scope

`registerHerdrAgent` runs when all of the following hold:

- `HERDR_ENV=1` and `HERDR_PANE_ID` is non-empty;
- `YOLO_NO_HERDR` is not `"1"` (opt-out switch for the hint, report, label, resume watcher, and
  activation hint);
- not a dry run;
- `argv[0]` is a program installed by a **selected** pack (`Pack.InstallBins`, matching the running
  jail's packs on attach). Bare `yolo` and `yolo -- bash` register nothing; core holds no agent
  name table ([HR-D8](#HR-D8)).

The reported agent name is the installing pack's declared `herdr_agent` field if set (validated in
[`internal/packdecl/herdragent.go`](../../internal/packdecl/herdragent.go): one lowercase word
matching `^[a-z0-9][a-z0-9._-]*$`, allowed only on `[[program]]`), otherwise `argv[0]`'s base name
([HR-D3](#HR-D3)). Shipped override: `packs/omp/pack.toml` sets `herdr_agent = "omp"` for
`bin = "oh-omp"`, because herdr recognizes `omp` and not `oh-omp`.

### Three host-side actions

All `herdr` CLI calls invoke `herdr` resolved on `PATH` (never executing ambient `HERDR_BIN_PATH`)
with a 2-second timeout (`herdrTimeout`), and **never fail a launch**: a failed report logs one
dim/warning line naming `YOLO_NO_HERDR=1` and the launch proceeds with the hint alone.

1. **Agent hint (`HR-D3`).** Sets `HERDR_AGENT=<agent>` in `runtimeClientEnv`, read only by
   `runArmedSession`. It reaches only the session's `podman exec` / `container run` client — never
   the launcher, never the keeper, and never `-e` into the container.
2. **Self-report.** Runs:
   ```text
   herdr pane report-agent <pane> --source yolo-jail --agent <agent> --state unknown
   ```
   Using `--source yolo-jail` converges with existing hand-written wrappers onto one registration
   and identifies the pane from session start (including on macos-user). Screen rules decide state.
3. **Pane label and approval tokens (`HR-D8`).** Runs:
   ```text
   herdr pane report-metadata <pane> --source yolo-jail --agent <agent> \
     --applies-to-source yolo-jail --title "🔒 JAIL <project>" \
     --token yolo_jail=<jail-id> --token yolo_project=<project>
   ```
   herdr displays `--title` on the pane border (for split panes by default, or every pane when
   `[ui] pane_borders = "always"`). The `yolo_jail` and `yolo_project` tokens feed
   [`herdr-approvals.md`](../design/herdr-approvals.md).

When `HERDR_ENV=1`, `YOLO_NO_HERDR!=1`, `HERDR_PANE_ID` is non-empty, `argv[0]` is a selected
pack's program, the `herdr` pack is not selected, and a selected pack is covered by
`packs/herdr/pack.toml` (`agy`, `claude`, `codex`, `copilot`, `omp`, `opencode`, `pi`),
`maybeHintHerdrPack` prints a one-line activation hint
(`herdr detected: add the integration with yolo pack add herdr`, `HAI-D10`).

### Registration and release lifecycle

herdr retains a self-report from an unknown source until it is released, replaced, or the pane
closes, and that report is what satisfies `--agent` on the label. Therefore each backend arm
registers **only after its signal arm is installed** (`armLaunchSignals`, `attachSignalArm`, or
`macosuserarm.go`), never before the config prompt or image build, and calls `releaseHerdrAgent`
when the session's runtime client returns (before disarming signals and before streaming keeper
teardown). Signal teardowns and `run.Run`'s defer also call `releaseHerdrAgent` idempotently under
`herdrPane.mu`.

Release stops the resume watcher, cleans up the per-session id file, and runs:

```text
herdr pane report-metadata <pane> --source yolo-jail --agent <agent> \
  --clear-title --clear-token yolo_jail --clear-token yolo_project
herdr pane release-agent <pane> --source yolo-jail --agent <agent>
```

### Kitty indicator stand-down and `TERM_PROGRAM`

- **Kitty stand-down ([HR-D5](#HR-D5)).** herdr strips `KITTY_WINDOW_ID` but leaves `KITTY_PID`,
  which would cause `SetupJailIndicator` ([`internal/cli/terminal.go`](../../internal/cli/terminal.go))
  to fall back to `--match recent:0` and retitle the kitty tab holding all of herdr. When
  `HERDR_ENV=1` or `TERM_PROGRAM=herdr`, the kitty arm stands down (even if `YOLO_NO_HERDR=1`).
  The tmux arm needs no special case because herdr strips `TMUX`.
- **`TERM_PROGRAM` forwarding.** [`internal/cli/run/termprogram.go`](../../internal/cli/run/termprogram.go)
  forwards `TERM_PROGRAM` (e.g. `herdr`) into the container so agent TUIs such as pi enable OSC 8
  hyperlinks, while keeping all `HERDR_*` variables out.

---

## Host-built per-pane resume

Implemented in [`internal/cli/run/herdrresume.go`](../../internal/cli/run/herdrresume.go)
([HR-D11](#HR-D11), [HR-D7](#HR-D7)).

> [!CAUTION]
> **Security boundary ([HR-D7](#HR-D7)).** herdr types a stored resume command straight into a host
> shell on restart (measured with `sh -c`). The jail therefore **never** supplies a command or argv
> — at most a single conversation/session id, validated on the host before the host builds the
> `yolo` command itself.

### Mechanism

1. **Pack template (`resume_args`).** Agent packs declare `resume_args` on `[[program]]` containing
   the `{id}` placeholder (`packdecl.ResumeIDPlaceholder`), validated in
   [`internal/packdecl/herdragent.go`](../../internal/packdecl/herdragent.go):
   - `packs/claude/pack.toml`: `["--resume", "{id}"]`
   - `packs/codex/pack.toml`: `["resume", "{id}"]`
   - `packs/pi/pack.toml`: `["--session", "{id}"]`
2. **Per-session id file.** Each session receives a validated `sessionKey` (`YOLO_SESSION_ID` /
   `launchID`, matching `^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`). A jailed agent or hook writes its
   session id to `<workspace>/.yolo/herdr-resume/<sessionKey>`.
3. **Symlink-safe host read and validation.** A background watcher (polling every 500 ms while the
   pane is registered) opens `.yolo`, `herdr-resume`, and `<sessionKey>` with `O_NOFOLLOW`, rejects
   non-regular files and files over 256 bytes, and validates the id against
   `^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$` (no whitespace, quotes, metacharacters, path separators,
   or leading `-`).
4. **Host assembly and report.** `BuildHerdrResumeArgv` builds
   `yolo <persistent-launch-flags> -- <program> <substituted-resume-args>` (carrying persistent
   flags such as setup, network, profile, verbose, timing; excluding one-shot flags such as
   `--fresh-home`, `--update`, `--dry-run`, `--accept-config-changes`), verifies herdr's
   `agent_resume.rs` limits (plain argv[0], ≤ 64 args, ≤ 8 KiB, no apostrophes or control bytes),
   and reports it via:
   ```text
   herdr pane report-agent-session <pane> --source yolo-jail --agent <agent> --seq <n> -- <argv...>
   ```
5. **Failure and cleanup.** Missing, symlinked, oversized, or invalid ids report nothing and never
   fail the launch. `releaseHerdrAgent` stops the watcher and best-effort removes the session id
   file.

---

## Linked git worktrees

Implemented in [`internal/paths/worktreegit.go`](../../internal/paths/worktreegit.go),
[`internal/cli/run/worktreegit.go`](../../internal/cli/run/worktreegit.go), and
[`internal/macosuser/seatbeltdeny.go`](../../internal/macosuser/seatbeltdeny.go)
([HR-D12](#HR-D12)).

A linked git worktree (such as one created by `herdr worktree create` under
`~/.herdr/worktrees/<repo>/<slug>`) has a `.git` file pointing at the main repository's admin
directory (`<main>/.git/worktrees/<slug>`), which sits outside the workspace. Without mounting it,
git inside the jail fails with `fatal: not a git repository: (null)`.

### Discovery and credential-boundary guard

`paths.DiscoverLinkedWorktreeGit` reads `<workspace>/.git`, `<gitdir>/commondir`, and optionally
`<gitdir>/gitdir` without following symlinks on the metadata files (bounded to 8 KiB each). When
the resolved common `.git` directory sits outside the workspace:

- It checks `paths.WritableSourceScopeBreach` against the credential boundary (`$HOME`,
  `~/.config/yolo-jail`, `~/.local/share/yolo-jail`).
- If the common directory breaches the boundary, the extra mount is **refused** and the launch
  prints an actionable warning naming `yolo host` or creating a worktree under `$YOLO_DURABLE_DIR`.

### Container jails and macos-user

- **Container jails** (`worktreeGitMountArgs`, skipped on sealed builds):
  - Mounts the common `.git` directory **read-write** at its host path (`-v <common>:<common>`)
    and discloses the mount on stderr.
  - Binds the worktree checkout read-write at its host path beside `/workspace` whenever that path
    does not equal `commonDir` and does not collide with reserved container paths (`/workspace`,
    `/home/agent`, `/opt/yolo-jail`, `/run`, `/tmp`, `/etc`, `/usr`, `/bin`, `/sbin`, `/lib`,
    `/lib64`, `/var`, `/proc`, `/sys`, `/dev`). This second bind clears git's `prunable` status
    against `git worktree prune` / `git gc` without mutating host git lock files or interfering
    with `herdr worktree remove`.
- **macos-user** (`worktreeGitAllow`, profile block `worktree-git-allow`):
  - Renders `(allow file-read* file-write* (subpath "<common>"))` plus metadata-only traversal on
    ancestors. No second checkout bind is needed because the workspace is already at its host path.

### Measured `.git` bind behavior (rootful Podman, git 2.55.0)

| `.git` bind posture | `git status` | `git add` / `git commit` | `git worktree add` |
| :--- | :--- | :--- | :--- |
| Read-write (shipped) | exit 0 | exit 0; commits land on host branch | exit 0 |
| Read-only | exit 0 | exit 128 (`index.lock: Read-only file system`) | exit 128/255 |
| Read-only with `worktrees/<slug>` rw | exit 0 | exit 128 (`failed to write commit object`) | as read-only |
| Read-write with `config` and `hooks` ro | exit 0 | exit 0, but host `git config` atomically replaces `config` and detaches the container's ro bind on Linux | exit 0 |

Without the second checkout bind, a jail sees its own checkout as `prunable`, so `git worktree
prune` (or `git gc` once the index is > 3 months old) deletes `.git/worktrees/<slug>` on the host
too. Binding the checkout at its host path cleared `prunable` in measurement.

---

## Security boundary: no herdr handle in jails

> [!CAUTION]
> **Never mount herdr's socket or `~/.config/herdr` (even read-only) into a jail, and never
> forward `HERDR_SOCKET_PATH`, `HERDR_BIN_PATH`, or `HERDR_PANE_ID`.**

herdr's socket is protected solely by its `0600` file mode: there is no peer-credential check,
token, or per-pane scope. Any client that can connect can execute host commands via:

1. `pane.split` + `pane.send_text` (open a host shell pane and type into it);
2. `layout.apply` (run a command line per pane);
3. `plugin.link` + `plugin.action.invoke` (run a plugin manifest's command as the user);
4. `pane.report_agent_session` with a resume command such as `sh -c "…"` (typed into a host shell
   at the next herdr restart; measured).

By [HR-D2](#HR-D2) and [HR-D13](#HR-D13), no herdr handle or orchestration door crosses into a
jail. `TestHerdrEnvNeverReachesTheContainer` pins that no `HERDR_*` variable appears in the
container's argv.

---

## Per-agent herdr extensions

What `herdr integration install <name>` writes as of herdr v0.9.5, and how each behaves at the host
versus in a jail. Delivery of vendored extensions under `host_management = "own"` is designed in
[`herdr-agent-integration.md`](../design/herdr-agent-integration.md) (built across all seven
covered agents in `packs/herdr/`).

| yolo pack (program) | herdr v0.9.5 integration | Reports / state authority | Host | Jail |
| :--- | :--- | :--- | :--- | :--- |
| `claude` (`claude`) | `~/.claude/hooks/herdr-agent-state.sh` + `SessionStart` in `settings.json` | Session id only; screen state | Works (second writer under `own`, [HR-D10](#HR-D10)) | Hook entry leaks via `readsHost`; inert without script/`HERDR_*` ([HR-D9](#HR-D9)) |
| `codex` (`codex`) | `herdr-agent-state.sh`, `hooks.json`, `[features] hooks = true` | Session id; screen state | Works | Not read (no host layer) |
| `copilot` (`copilot`) | `hooks/herdr-agent-state.sh` + `SessionStart` in `settings.json` | Session id; screen state | Works | Not read |
| `pi` (`pi`) | `~/.pi/agent/extensions/herdr-agent-state.ts` | **Authoritative live state** + session ref over socket | Works (vendored by `packs/herdr/`) | Inert without socket; screen reading via hint |
| `omp` (`oh-omp`) | `~/.omp/agent/extensions/herdr-omp-agent-state.ts` | **Authoritative live state** (`omp`) + session | Bare install misses `~/.oh-omp/agent` | Inert without socket; hint uses `herdr_agent = "omp"` |
| `opencode` (`opencode`) | `~/.config/opencode/plugins/herdr-*.js` + `tui.jsonc`/`cli.json` | **Authoritative live state** | Meets yolo's `tui.jsonc` `plugin` key | Inert without socket |
| `agy` (`agy`) | `~/.gemini/config/hooks/herdr-agent-state.sh` + `hooks.json` | Session id; screen state | Works | Not read |
| `muse-code` (`muse`) | None (agent-native) | n/a | n/a | Hint `muse` recognized by herdr |

---

## Unmeasured on real hosts and macOS

Unit tests and nested rootful Podman runs cannot verify the following; they wait on real-host,
rootless Linux, and macOS runs (tracked in
[`docs/plans/roadmap.md`](../plans/roadmap.md#waiting-on-a-mac-ci-a-rootless-host-or-an-outside-account)):

1. **Real `yolo -- claude` and `yolo -- oh-omp` in a host herdr pane:** whether `HERDR_AGENT`
   alone triggers Claude's screen manifest without self-report, how long the boot idle window
   lasts, how Claude under `--dangerously-skip-permissions` reads, whether the pane label clears
   cleanly after quit and Ctrl-C on real herdr, and confirmation that `herdr_agent = "omp"`
   identifies an `oh-omp` pane.
2. **Rootless Podman:** whether herdr reads `HERDR_AGENT` from a rootless `podman` process after
   user-namespace re-entry, and how rootless uid mapping interacts with Option 4's read-write
   common `.git` mount and git's `safe.directory` ownership check.
3. **macOS:** on `seatbelt-self` and `seatbelt-yolo-account`, whether herdr sees the agent or
   relies on `report-agent`, whether macOS `sudo` changes the foreground group, and whether
   `HERDR_AGENT` works on Podman Machine and Apple Container via `KERN_PROCARGS2`; plus Seatbelt
   `worktree-git-allow` on a real Mac.
4. **End-to-end multi-pane resume:** restoring multiple `yolo -- claude --resume <id>` panes 100 ms
   apart into one shared jail after a real herdr server restart.
5. **Host Claude hook leak UX ([HR-D9](#HR-D9)):** what the user sees in jail Claude when
   herdr's host `SessionStart` hook fails on a missing host path.
6. **Kitty misfire ([HR-D5](#HR-D5)):** confirming on a real kitty + herdr setup that the stand-down
   prevents retitling the outer kitty tab.

---

## Why it's this way

### Decision ledger

| ID | Ruling / Decision | Date |
| :--- | :--- | :--- |
| <a id="OQ-HR1"></a>**[OQ-HR1](#OQ-HR1)** | **Owner ruling — A: yolo's herdr integration lives in core, beside the tmux and kitty indicators.** The owner, 2026-10-01: *"I definitely want PR49 in core. haven't read the doc yet, but you can take that as ruled and let's get this PR in."* A shipped pack would have needed a single-user contribution kind to run host commands and set runtime-client env; documentation alone gave no status or label. This also settled, for the herdr arm, that a jail launch may read `HERDR_ENV` and `HERDR_PANE_ID` and invoke `herdr` from `PATH` (never executing ambient `HERDR_BIN_PATH`). | 2026-10-01 |
| <a id="HR-D10"></a><a id="OQ-HR8"></a>**HR-D10 ([OQ-HR8](#OQ-HR8))** | **Owner ruling — herdr's agent integration must work with host management on, and without depending on upstream.** The owner, 2026-11-26: *"this herdr stuff also needs to work with host management on, so can't just import from the host locations that herdr writes. we need to sidestep that somehow."* Same day: *"I want to explore everything we can do ourselves without involving upstream."* Any option relying on `herdr integration install` writing host files or on upstream herdr changes is ruled out; [OQ-HR8](#OQ-HR8)'s upstream asks are closed. | 2026-11-26 |
| <a id="HR-D11"></a><a id="OQ-HR2"></a>**HR-D11 ([OQ-HR2](#OQ-HR2))** | *Designer decision (2026-12-02, reversible by the owner).* **Option C — host-built per-pane resume (`yolo <flags> -- <program> <resume-args> <id>`), per [HR-D7](#HR-D7).** Each agent pack declares `resume_args` so core names no agent; the jail writes at most a session id to `<workspace>/.yolo/herdr-resume/<sessionKey>`, read with `O_NOFOLLOW` and strictly validated on the host; missing/invalid ids report nothing without failing the launch. Rejected: bare `yolo -- <agent>` (looks restored while silently losing every conversation). | 2026-12-02 |
| <a id="HR-D12"></a><a id="OQ-HR3"></a>**HR-D12 ([OQ-HR3](#OQ-HR3))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A with the second-bind guard — mount a linked worktree's outside common `.git` directory read-write at its host path and disclose it, and bind the checkout at its host path beside `/workspace` when it does not collide with reserved container paths.** Measured: only a read-write `.git` bind commits, and the second checkout bind clears `prunable` without mutating host git locks or interfering with `herdr worktree remove`. If `commonDir` breaches `paths.WritableSourceScopeBreach`, refuse the mount with an actionable warning (`yolo host` or `$YOLO_DURABLE_DIR`). macos-user gets the matching Seatbelt read-write allowance. Rejected: read-only `.git` (refuses commits), `git worktree lock` (mutates host git state and outlives a killed launcher), warning-only (leaves herdr worktrees broken in every jail), and doing nothing (silent `(null)` git failure). | 2026-12-02 |
| <a id="HR-D13"></a><a id="OQ-HR4"></a>**HR-D13 ([OQ-HR4](#OQ-HR4))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — no herdr handle or orchestration door crosses into a jail ([HR-D2](#HR-D2) stands).** Revisit only if in-jail multi-pane orchestration is explicitly requested or if [`herdr-agent-integration.md#OQ-HR5`](../design/herdr-agent-integration.md#OQ-HR5) opens a narrow report-only state channel. Rejected: notify-and-label door (duplicates `yolo notify` and herdr's own notifications) and orchestration door (makes a yolo-maintained filter over a changing socket API the security boundary). | 2026-12-02 |

### Implementation decisions

| ID | Decision |
| :--- | :--- |
| <a id="HR-D1"></a>**HR-D1** | *Implementation decision.* **herdr runs on the host, and yolo runs in its panes.** herdr inside a jail works with `packages = ["herdr"]` and is documented, not built for, because detaching ends the jail ([JL-P2](../design/jail-lifetime-last-session-wins.md#JL-P2)). |
| <a id="HR-D2"></a>**HR-D2** | *Implementation decision.* **No herdr handle crosses into a jail:** no socket, no `HERDR_SOCKET_PATH`, `HERDR_BIN_PATH`, or `HERDR_PANE_ID`, and no `~/.config/herdr`. Pinned by unit tests. |
| <a id="HR-D3"></a>**HR-D3** | *Implementation decision.* **The agent hint (`HERDR_AGENT`) goes on the runtime client only**, never `-e` into the container and never on the launcher's starting environment. Its value is the installing pack's `herdr_agent`, else the command's base name. |
| <a id="HR-D4"></a>**HR-D4** | *Implementation decision.* **`yolo notify` never delivers through `herdr agent prompt`**, because injected text arrives as user keystrokes ([EW-P3](../design/agent-event-watchers.md#EW-P3)) and can answer an interactive picker. |
| <a id="HR-D5"></a>**HR-D5** | *Implementation decision.* **The kitty jail indicator stands down in a herdr pane** (`HERDR_ENV=1` or `TERM_PROGRAM=herdr`) so it does not retitle the outer kitty tab holding all of herdr. |
| <a id="HR-D6"></a>**HR-D6** | *Implementation decision.* **The pane-close kill is an input to the keeper ([OQ-JL1](../design/jail-lifetime-last-session-wins.md#OQ-JL1)), not a herdr-specific teardown.** Evidence carried into [`jail-lifetime-last-session-wins.md` §3.1](../design/jail-lifetime-last-session-wins.md#31-what-a-pane-close-does-measured); resolved by the `setsid` keeper and `--sig-proxy=false` ([JL-D15](../design/jail-lifetime-last-session-wins.md#JL-D15)). |
| <a id="HR-D7"></a>**HR-D7** | *Implementation decision.* **Host-built resume only.** The jail supplies at most a validated session id; the host assembles the resume command, because herdr types stored resume commands into a host shell on restart. |
| <a id="HR-D8"></a>**HR-D8** | *Implementation decision (revised 2026-10-01).* **Pane report and `--agent`/`--applies-to-source` guarded label are sent only under a signal arm and released when the session ends.** Scoped to programs installed by a selected pack; bare `yolo` and `yolo -- bash` register nothing (an unguarded TTL-refreshed marker for non-agent jails remains a possible follow-up). |
| <a id="HR-D9"></a>**HR-D9** | *Implementation decision.* **herdr's host `SessionStart` hook reaching jail Claude belongs to the claude pack's `readsHost` composition rules**, not the herdr launcher slice. |

### Disposition of follow-on questions

| ID | Disposition |
| :--- | :--- |
| <a id="OQ-HR5"></a>**[OQ-HR5](#OQ-HR5)** | Moved to [`herdr-agent-integration.md#OQ-HR5`](../design/herdr-agent-integration.md#OQ-HR5) (whether a jail's agent may report state to herdr). |
| <a id="OQ-HR6"></a>**[OQ-HR6](#OQ-HR6)** | Moved to [`herdr-agent-integration.md#OQ-HR6`](../design/herdr-agent-integration.md#OQ-HR6) (how a user turns the `herdr` pack on). |
| <a id="OQ-HR7"></a>**[OQ-HR7](#OQ-HR7)** | Moved to [`herdr-agent-integration.md#OQ-HR7`](../design/herdr-agent-integration.md#OQ-HR7) (whether hook-only agents get herdr's hook inside a jail). |

### Rejected alternatives

- **Bind-mounting `herdr.sock` or `~/.config/herdr` into jails:** host code execution ([HR-D2](#HR-D2)).
- **Forwarding herdr's official Claude hook and socket into jails:** host code execution, and herdr's native restore (`claude --resume <id>`) would launch a host `claude` against a jailed transcript path it does not have.
- **Delivering `yolo notify` via `herdr agent prompt`:** violates [EW-P3](../design/agent-event-watchers.md#EW-P3) ([HR-D4](#HR-D4)).
- **Shipping a herdr plugin (e.g. `herdr-container-agents` style):** duplicates `HERDR_AGENT` via unsandboxed host `/proc` scraping.
- **Generating a host `claude` wrapper that launches a jail:** collides with `host_wrappers` owning `claude` for `yolo host`.

### Folded note: `terminal-multiplexer-integration.md`

A parallel 2026-09-30 draft (`terminal-multiplexer-integration.md`, never carried separately)
proposed a generic multiplexer abstraction and an in-jail `herdr-hook` client that rewrote resume
commands inside the jail. No generic abstraction was built because `mato` (output recency) and
`cmux` (OSC 9/99/777; its socket carries the same host-control risk as herdr's) need no
registration API. Its four questions folded here:
<a id="OQ-TM1"></a>[`OQ-TM1`](#OQ-TM1) → [HR-D11](#HR-D11)/[HR-D13](#HR-D13);
<a id="OQ-TM2"></a>[`OQ-TM2`](#OQ-TM2) → [HR-D11](#HR-D11) under [HR-D7](#HR-D7) (rejecting in-jail resume rewriting);
<a id="OQ-TM3"></a>[`OQ-TM3`](#OQ-TM3) → [HR-D13](#HR-D13);
<a id="OQ-TM4"></a>[`OQ-TM4`](#OQ-TM4) → [HR-D9](#HR-D9) and [`agent-event-watchers.md`](../design/agent-event-watchers.md).
