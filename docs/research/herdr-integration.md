---
title: "herdr: a terminal multiplexer for coding agents, and how yolo fits inside its panes"
date: 2026-09-29
status: accepted
tags: [research, herdr, terminal, multiplexer, sessions, lifecycle, worktrees, host, notches, integration]
summary: "herdr is a terminal multiplexer built for coding agents. A background server owns every pane's terminal, so agents keep running when the window closes, and herdr shows which agent is working, blocked or done. It sits beside yolo rather than competing with it: herdr is where the terminals live, and yolo is the environment each agent runs in. `yolo host -- <agent>` in a herdr pane already gets everything herdr offers. Option 2 (`herdragent.go`, ruled in core by OQ-HR1 on 2026-10-01), `herdr_agent` (`packs/omp/pack.toml`, 2026-11-26), Option 3 (host-built per-pane resume in `herdrresume.go` + `resume_args` on `claude`/`codex`/`pi` packs, HR-D11), and Option 4 (linked-worktree common `.git` mount + checkout host-path bind guard in `internal/paths/worktreegit.go`, `internal/cli/run/worktreegit.go`, and `internal/macosuser/seatbeltdeny.go`, HR-D12) are built. The keeper (`jail-lifetime-last-session-wins.md`, BUILT) isolates container jails from pane-close signal forwarding (`--sig-proxy=false`), and HR-D13 keeps herdr's socket and orchestration door out of jails. OQ-HR5..OQ-HR7 live in `herdr-agent-integration.md`, and OQ-HR8 was closed by owner ruling HR-D10."
stage: BUILT
next: "Complete the remaining §6 real-host, rootless podman, and Mac measurements. Option 2 (OQ-HR1), `herdr_agent`, Option 3 (HR-D11), and Option 4 (HR-D12) are built; OQ-HR5..OQ-HR7 and OQ-HR9 are tracked in docs/design/herdr-agent-integration.md"
vantage:
  status-chip: true
---

# herdr: a terminal multiplexer for coding agents, and how yolo fits inside its panes

**Status:** 2026-12-02; `BUILT`. Option 2 (`herdragent.go`,
ruled in core by [OQ-HR1](#7-decision-ledger) on 2026-10-01; [built note](#built-2026-09-30)),
`herdr_agent` (`packs/omp/pack.toml`, 2026-11-26), Option 3 (host-built per-pane resume in
`herdrresume.go` + `resume_args` on `claude`/`codex`/`pi`, [HR-D11](#HR-D11)), and Option 4
(linked-worktree common `.git` mount + checkout host-path bind guard in `worktreegit.go` and
Seatbelt `worktree-git-allow`, [HR-D12](#HR-D12)) are built; the keeper
([`jail-lifetime-last-session-wins.md`](../design/jail-lifetime-last-session-wins.md)) is `BUILT`.
Audited against `c7afd343a` on 2026-12-02: [OQ-HR2](#OQ-HR2)–[OQ-HR4](#OQ-HR4) are settled as
designer decisions [HR-D11](#HR-D11)–[HR-D13](#HR-D13) (reversible by the owner),
[OQ-HR5](#OQ-HR5)–[OQ-HR7](#OQ-HR7) moved to
[`herdr-agent-integration.md`](../design/herdr-agent-integration.md), and [OQ-HR8](#OQ-HR8) was
closed by owner ruling [HR-D10](#HR-D10). Original herdr evidence was read at tag `v0.9.3` (commit
`7b116c05`) and `v0.9.5` ([§8](#8-herdrs-agent-extensions-and-how-a-jail-could-carry-them)), and yolo evidence at `e766fb23` and `a91ddedea`. No agent CLI was
run. One research lens ran the herdr 0.9.3 release binary as a headless named herdr session in a
scratch directory, with `sh` and `sleep` probes in its panes (marked MEASURED); a second lens on
2026-10-01 measured [§6](#6-what-is-unmeasured) item 8 on rootful podman nested in a jail
([§4.5](#45-option-4-git-in-herdrs-worktrees)).

**Update, 2026-11-26.** [§8](#8-herdrs-agent-extensions-and-how-a-jail-could-carry-them) maps what
`herdr integration install` writes for each agent yolo ships, what each does in a jail and at the
host, how herdr's socket channel stops at the jail boundary, and ranks the ways to help. The same
day, the owner ruled [HR-D10](#HR-D10) (closing [OQ-HR8](#OQ-HR8)), and
[`herdr-agent-integration.md`](../design/herdr-agent-integration.md) took over
[OQ-HR5](#OQ-HR5) to [OQ-HR7](#OQ-HR7). Two stale claims were fixed below:
`host_management: "assert"` is retired ([§3.6](#36-two-writers-on-one-agent-config-file)), and
herdr's integrations cover eighteen agents as of v0.9.5
([§2.4](#24-hooks-self-reports-and-resume-commands)).

**Update, 2026-09-30.** Option 2 is built in core ([built note](#built-2026-09-30)). It was built
ahead of [OQ-HR1](#7-decision-ledger)'s ruling, and on 2026-10-01 the maintainer ruled it in core.
A second design written in parallel, `terminal-multiplexer-integration.md`, is folded into
[§4.9](#49-folded-in-the-terminal-multiplexer-design) rather than kept beside this doc.

> **In short.** herdr is tmux rebuilt for coding agents. herdr and yolo are two layers of one
> setup: herdr owns the terminals, and yolo owns what runs in them. `yolo host` already works in
> herdr. A jailed agent shows up as a plain terminal, because herdr looks for it among host
> processes. The fix is for the launcher to tell herdr what is inside, and that is small. Never
> give a jail herdr's socket.

**Why it matters.** The maintainer asked, on 2026-09-29, how yolo could integrate with herdr.
herdr went from its first release to about 41,000 GitHub stars in six months. Its users run
several agents at once in one repository, which is the several-sessions-in-one-jail case
[`jail-lifetime-last-session-wins.md`](../design/jail-lifetime-last-session-wins.md) is designing
for.

**The shape.** Six options, smallest first
([§4](#4-integration-options-smallest-first)):

- do nothing;
- a shell recipe, with no yolo code;
- the launcher tells herdr what is inside (the recommended first slice);
- resume after a herdr restart;
- git in herdr-made worktrees;
- only if wanted, a narrow herdr door for jailed agents.

**Cost of the first slice.** Small: a herdr arm beside yolo's tmux and kitty jail indicators, and
one variable on the runtime client, which needs an environment seam in the two TTY proxies
([§4.3](#43-option-2-the-launcher-tells-herdr-what-is-inside)). The slice passes nothing of
herdr's into the jail.

**Start at [§3](#3-where-it-meets-yolo-today-notch-by-notch)**, which says what works and what breaks
today.

**Needs your ruling:** None. [OQ-HR1](#7-decision-ledger) and [HR-D10](#HR-D10) are owner rulings;
[OQ-HR2](#OQ-HR2)–[OQ-HR4](#OQ-HR4) are settled as designer decisions
[HR-D11](#HR-D11)–[HR-D13](#HR-D13) (reversible by the owner). [OQ-HR5](#OQ-HR5)–[OQ-HR7](#OQ-HR7)
live in [`herdr-agent-integration.md`](../design/herdr-agent-integration.md).

**Reads with:**

- [`herdr-agent-integration.md`](../design/herdr-agent-integration.md): vendored `herdr` pack for
  per-agent extensions under `host_management = "own"`, owning [OQ-HR5](../design/herdr-agent-integration.md#OQ-HR5)–[OQ-HR7](../design/herdr-agent-integration.md#OQ-HR7) and [OQ-HR9](../design/herdr-agent-integration.md#OQ-HR9).
- [`herdr-approvals.md`](../design/herdr-approvals.md): the approval front end built on the pane
  registration this doc describes (a jail token on the pane, a stock `on_request` notifier, a picker).
- [`jail-lifetime-last-session-wins.md`](../design/jail-lifetime-last-session-wins.md): several
  sessions in one jail. This doc adds evidence to its [OQ-JL1](../design/jail-lifetime-last-session-wins.md#OQ-JL1).
- [`agent-event-watchers.md`](../design/agent-event-watchers.md): pinging a running agent. herdr is
  not a delivery route for it.
- [`jail-home.md`](../reference/jail-home.md#storage-classes-and-the-durable-dir): worktrees and the absolute paths
  git writes.
- [`host-agent-environment.md`'s launch PATH](../reference/host-agent-environment.md#the-launch-path-and-which-copy-of-a-program-runs): which variables `yolo host`
  passes through.
- [`host-notch-services.md`](../design/host-notch-services.md): services a host launch owns.
- [`central-yolo-watcher.md`](central-yolo-watcher.md): herdr's server is the kind of resident
  process that doc declines to build.

---

## 1. The short answer

### 1.1 What herdr is, in plain words

herdr is a terminal multiplexer: a program in the tmux family that splits one terminal window
into many terminals. It is built for people who run several coding agents at once. Three things
set it apart:

- **Agents outlive the window.** A background server owns every terminal. Closing the window, or
  detaching with `ctrl+b q`, leaves every agent running, and running `herdr` again reattaches.
- **It knows what each agent is doing.** It recognizes about two dozen agent CLIs (Claude Code,
  Codex, pi, opencode, Copilot and others). It reads each one's screen and marks the pane working,
  blocked, done or idle, and it can pop a notification when one needs you.
- **It is scriptable.** A JSON socket and a CLI let scripts, plugins and agents split panes, start
  agents, type prompts and read output.

It is one person's project, Apache-2.0, written in Rust. It reached v0.9.3 today and is in Y
Combinator's Fall 2026 batch ([§2.1](#21-the-project)).

### 1.2 How it fits yolo

herdr decides where terminals live and what the human sees about them. yolo decides the
environment an agent works in: its tools, config, skills and credentials, and how confined it is
([`what-yolo-is.md`](../reference/what-yolo-is.md)). So the fit is herdr on the host, with `yolo`
running in its panes.

| You run in a herdr pane | What you get today |
| :--- | :--- |
| `yolo host -- claude` | Everything herdr offers: status, notifications, herdr's own integration hook, and restore after a herdr restart ([§3.3](#33-yolo-host)) |
| `yolo -- claude` (a container jail) | The agent runs, but herdr sees only `yolo` and `podman`, so the pane is a plain terminal: no status and no notification ([§3.1](#31-a-container-jail)) |
| `HERDR_AGENT=claude yolo -- claude` | herdr reads Claude's screen and shows its status. The pane shows idle while the jail builds and boots |

### 1.3 The best integration, and its cost

**When the launcher runs inside a herdr pane and its command is a program a selected pack
installs, it tells herdr which agent is in the jail and labels the pane as a jail**
([§4.3](#43-option-2-the-launcher-tells-herdr-what-is-inside), [HR-D8](#HR-D8)). It is built in
core, as [OQ-HR1](#7-decision-ledger) was ruled, and it also reports the agent to herdr directly
([built note](#built-2026-09-30)).

- **The first half** puts `HERDR_AGENT=<the command's name>` on the host-side runtime process
  that the launcher starts (`podman run`, `podman exec` or `container run`). That variable is
  herdr's own documented fix for a sandbox that hides the agent.
- **The second half** is `herdr pane report-metadata`, a display-only label. It is the herdr
  version of the marker yolo already puts on a tmux pane border or a kitty tab.

**Cost: small.** A herdr arm beside yolo's tmux and kitty indicators, one variable on the runtime
client threaded through an environment seam in the TTY proxies, and tests. It needs no new
channel, and the slice passes nothing of herdr's into the jail.

**What it does not fix.** Each of these belongs somewhere else:

- Before the keeper shipped, closing a herdr pane or restarting herdr SIGKILLed the launcher half
  a second after hanging it up, and podman forwarded the same hangup into the jail
  ([§3.4](#34-closing-a-pane-is-a-kill)). That was evidence for
  [OQ-JL1](../design/jail-lifetime-last-session-wins.md#OQ-JL1); the keeper (`BUILT` in
  [`jail-lifetime-last-session-wins.md`](../design/jail-lifetime-last-session-wins.md)) now runs
  one `setsid` background process per container jail with `--sig-proxy=false` on pid 1, so no pane
  close reaches it.
- Option 3 ([HR-D11](#HR-D11), built 2026-12-02) reports host-built per-pane resume commands via
  `herdr pane report-agent-session` when a jailed agent writes a validated session id to
  `<workspace>/.yolo/herdr-resume/<YOLO_SESSION_ID>`.
- Option 4 ([HR-D12](#HR-D12), built 2026-12-02) mounts a linked worktree's outside common `.git`
  directory read-write (with a non-colliding host-path checkout bind guard in container jails and
  a matching Seatbelt allowance on macos-user).

> [!CAUTION]
> **Never hand a jail herdr's socket.** Its only lock is the socket file's `0600` mode. Anything
> that can connect can open a new host shell pane and type into it, so a jail with the socket is a
> jail with a host shell ([§3.8](#38-the-socket-is-full-control-of-the-host)).

### 1.4 Terms

- **herdr server.** The background process that owns every pane's terminal in one herdr session.
  It is not the TUI you look at, which herdr calls a client.
- **pane.** herdr's word for one terminal in its layout. herdr nests session, herdr workspace,
  tab and pane.
  - This doc always writes **herdr session** and **herdr workspace** with the product name,
    because both words mean something else in yolo.
  - A *workspace* on its own is yolo's: the directory a jail mounts.
  - A *jail session* is [`jail-lifetime-last-session-wins.md`](../design/jail-lifetime-last-session-wins.md#11-terms)'s:
    one `yolo` invocation running a command in a jail that others may share.
- **Foreground process group.** A standard POSIX term: the process group that a terminal
  delivers keyboard signals to, as returned by [tcgetpgrp(3)](https://man7.org/linux/man-pages/man3/tcgetpgrp.3.html).
  herdr looks for agents only among its members. It is not the whole process tree under the
  pane.
- **Agent hint** *(coined here)*. The variable `HERDR_AGENT=<agent>`, set on some process in a
  pane's foreground process group, that tells herdr which agent's screen rules to apply. herdr
  documents the variable; the phrase is ours.
- **Screen reading** *(coined here)*. herdr's default way of telling an agent's state. It matches
  per-agent rules, in a file herdr calls a *screen manifest*, against the bottom of the pane and
  the terminal title. It is not a report from the agent.
- **Resume command.** herdr's term: a command line herdr stores for a pane and types into that
  pane's shell after a herdr server restart.
- **Launcher.** The host-side `yolo` process of one invocation. The term comes from
  [`jail-lifetime-last-session-wins.md`](../design/jail-lifetime-last-session-wins.md#2-what-ties-a-jail-to-its-first-terminal-today).
- **Runtime client** *(coined here)*. The `podman run`, `podman exec` or `container run` process
  that the launcher starts on the host to run or enter the container. It is not the container,
  and not conmon, podman's per-container monitor, which runs in a session of its own.
- **Teardown.** The launcher's end-of-jail chain, which stops the container, then the port
  forwards and loopholes, then clears tracking files and captures config. It is described in
  [`jail-lifetime-last-session-wins.md` §2](../design/jail-lifetime-last-session-wins.md#2-what-ties-a-jail-to-its-first-terminal-today),
  row 6.
- **Jail indicator.** yolo's existing marker on the terminal around a jail: a red
  "🔒 JAIL &lt;project&gt;" tmux pane border or kitty tab title. yolo sets it at launch and restores
  it at exit (`SetupJailIndicator` in [`terminal.go`](../../internal/cli/terminal.go)).
- **Notch.** A position on yolo's confinement dial: a container jail, macos-user, or `yolo host`.
  Defined in [the launch-PATH ruling](../reference/host-agent-environment.md#he-dir1).

Evidence is marked **MEASURED** (run and observed), **SOURCED** (read in source, docs or an issue)
or **INFERRED** (reasoned from those, not observed).

---

## 2. What herdr is and how it works

herdr source links below point at tag `v0.9.3` unless they say otherwise.

### 2.1 The project

| Fact | Value | Mark |
| :--- | :--- | :--- |
| Repository | [herdrdev/herdr](https://github.com/herdrdev/herdr). The old `ogulcancelik/herdr` redirects there | MEASURED (`gh api`) |
| First release | v0.1.0 on 2026-03-27, the day the repository was created | MEASURED (`gh release list`) |
| Latest | v0.9.3 on 2026-09-29, a same-day hotfix for v0.9.2. There are 59 stable releases | MEASURED |
| License | Apache-2.0 since 2026-07-22. AGPL before that, with a dual-licensing note from 2026-05-26 | MEASURED (the `LICENSE` commit history) |
| Team | One maintainer, Can Celik. Y Combinator Fall 2026, team size 1 | SOURCED ([blog post](https://herdr.dev/blog/herdr-is-joining-y-combinator), [YC page](https://www.ycombinator.com/companies/herdr)) |
| Stack | Rust, terminal emulation from vendored libghostty-vt, a ratatui/crossterm TUI, tokio | SOURCED ([`Cargo.toml`](https://github.com/herdrdev/herdr/blob/v0.9.3/Cargo.toml)) |
| Size | 41,451 stars, 3,188 forks and 383 open issues and pull requests at 2026-09-29T20:44Z. GitHub's `open_issues_count` counts both; at 22:00Z it was 381, which split into 361 open issues and 20 open pull requests (`gh api` search queries) | MEASURED |

**Where it is going.** The maintainer's guide describes *"migrating toward a server-owned runtime
protocol with the TUI as one client"*. The YC post names *"a sandbox for risky code and ephemeral
agents"* among the machines that *"should be connected"*. The source already mentions three
connection kinds, *"Local, SSH, and Cloud"*, and the third has no public docs
([`endpoint.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/protocol/endpoint.rs#L5)).
SOURCED.

### 2.2 One server per herdr session owns every terminal

- **Start, detach and reattach.** Running `herdr` starts the server for the herdr session, or
  attaches to it if it is already running. `ctrl+b q` detaches the client while every pane keeps
  running
  ([`concepts.mdx`](https://github.com/herdrdev/herdr/blob/v0.9.3/docs/next/website/src/content/docs/concepts.mdx)).
  SOURCED.
- **State lives in the config directory.** The default herdr session keeps `herdr.sock`,
  `herdr-client.sock`, `session.json` and its logs in `~/.config/herdr/`. A named herdr session
  keeps its own under `~/.config/herdr/sessions/<name>/`, and herdr honors `XDG_CONFIG_HOME`
  ([`session.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/session.rs#L157-L171)).
  SOURCED. The research lens's `herdr status server` printed the socket path. MEASURED.
- **The server inherits the environment of the terminal that started it.** It inherits the whole
  environment of the first client, with no clearing
  ([`autodetect.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/server/autodetect.rs#L194-L240)).
  So every pane's environment comes from whichever terminal started the server. SOURCED.
- **What a pane's environment holds.** MEASURED in a probe pane, and SOURCED
  ([`pane.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/pane.rs#L92-L117),
  [`pane.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/pane.rs#L162-L205)):
  - it sets `TERM=xterm-256color`, `COLORTERM`, `TERM_PROGRAM=herdr` and `TERM_PROGRAM_VERSION`;
  - it removes the outer terminal's handles: `TMUX`, `TMUX_PANE`, `KITTY_WINDOW_ID`,
    `WEZTERM_PANE`, `ITERM_SESSION_ID`, `WT_SESSION`, `STY`, `ZELLIJ*` and `LC_TERMINAL*`;
  - it removes outer agent identity: `CLAUDECODE`, `CLAUDE_CODE_SESSION_ID`,
    `CLAUDE_CODE_MESSAGING_TOKEN`, `CODEX_THREAD_ID` and `OMPCODE`;
  - it adds `HERDR_ENV=1`, `HERDR_SOCKET_PATH`, `HERDR_BIN_PATH`, `HERDR_SESSION`,
    `HERDR_WORKSPACE_ID`, `HERDR_TAB_ID` and `HERDR_PANE_ID`.
- **herdr refuses to nest.** Inside a pane, where `HERDR_ENV=1`, herdr will not start unless
  `[experimental] allow_nested = true` is set
  ([`main.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/main.rs#L452)). SOURCED.

### 2.3 How herdr finds an agent, and reads its state

- **Five states:** working, blocked, done (finished but not yet looked at), idle and unknown.
- **Identity comes from the foreground process group.** herdr reads the pane terminal's
  foreground process group and matches its members' names and argv against 24 known agent kinds,
  22 of which have screen manifests
  ([`detect/mod.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/detect/mod.rs#L43-L121)).
  SOURCED.
- **State comes from screen reading.** Rules match the live bottom of the pane plus the terminal
  title and progress strings, and output activity counts as working. **Blocked is strict:** it is
  set only when a known approval or question UI is on screen. Otherwise a known agent falls back
  to idle, and Codex falls back to unknown
  ([`agents.mdx`](https://github.com/herdrdev/herdr/blob/v0.9.3/docs/next/website/src/content/docs/agents.mdx#L71-L77)).
  SOURCED.
- **Manifests update without a binary update.** herdr downloads them from `herdr.dev`
  (`[update] manifest_check = false` stops that), and local overrides live in
  `~/.config/herdr/agent-detection/<agent>.toml`
  ([`manifest_update.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/detect/manifest_update.rs#L16)).
  SOURCED.
- **The agent hint.** herdr's docs name wrappers and sandboxes as the thing that hides an agent.
  They tell the user to put `HERDR_AGENT=<agent>` on the host-visible wrapper, and they warn:
  *"Herdr cannot see it if you set it only inside a VM or container"*
  ([`agents.mdx`](https://github.com/herdrdev/herdr/blob/v0.9.3/docs/next/website/src/content/docs/agents.mdx#L65-L69)).
  On Linux herdr reads the variable from `/proc/<pid>/environ` of **any** member of the
  foreground group
  ([`linux.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/platform/linux.rs#L714-L724),
  [`app/agents.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/app/agents.rs#L438-L447)).
  On macOS it reads it through `KERN_PROCARGS2`
  ([`macos.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/platform/macos.rs#L948-L954)).
  SOURCED.
- **The hint works on a child of the wrapper.** The research lens ran three probe panes:
  - a plain `sh -c 'sleep 300; true'` was not an agent;
  - with `HERDR_AGENT=claude` on the parent wrapper, the pane was claude;
  - with the hint only on a child in the same process group, and none on the parent, the pane
    was also claude.

  With the hint set and no Claude UI on screen, the pane read `idle`. MEASURED.
- **Upstream will not guess across a sandbox.** An issue about an agent hidden behind
  `docker exec` was closed as not planned, with the hint as the answer
  ([herdr#2999](https://github.com/herdrdev/herdr/issues/2999)). A gVisor report
  ([herdr#1982](https://github.com/herdrdev/herdr/issues/1982)) led to a server opt-in,
  `HERDR_PROCESS_DETECTION=child-groups`, for runtimes with no terminal foreground group. SOURCED.

### 2.4 Hooks, self-reports and resume commands

- **`herdr integration install <agent>` edits the agent's own config.** As of v0.9.5 it covers
  eighteen agents, listed per yolo agent in
  [§8.1](#81-what-herdr-installs-and-what-happens-to-it-per-agent-yolo-ships); the detail below is
  the 0.9.3 reading of the first four. It honors
  `CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `COPILOT_HOME` and `PI_CODING_AGENT_DIR`, and needs the
  directory to exist already
  ([`integrations.mdx`](https://github.com/herdrdev/herdr/blob/v0.9.3/docs/next/website/src/content/docs/integrations.mdx#L104-L142)).
  SOURCED.
  - **claude** gets `~/.claude/hooks/herdr-agent-state.sh` and a `SessionStart` hook in
    `settings.json`. The hook reports only which session is running. It exits unless
    `HERDR_ENV=1`, `HERDR_SOCKET_PATH` and `HERDR_PANE_ID` are all set
    ([`herdr-agent-state.sh`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/integration/assets/claude/herdr-agent-state.sh),
    [`claude_settings.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/integration/claude_settings.rs#L19)).
  - **codex** gets `hooks.json` and `[features] hooks = true` in `config.toml`. **pi** gets an
    extension file. **copilot** gets an edit to its `settings.json`.
- **Only six sources may override the screen.** herdr grants full authority over state to six
  of its own sources (pi, omp, mastracode, opencode, kilo and kimi). Claude, Codex and Copilot
  state is always read from the screen
  ([`detect/mod.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/detect/mod.rs#L323-L343)).
  SOURCED.
- **Agents can report for themselves.** An agent calls
  `"$HERDR_BIN_PATH" pane report-agent` with a state and a sequence number,
  `report-agent-session`, and `release-agent` on exit
  ([`add-herdr-support.mdx`](https://github.com/herdrdev/herdr/blob/v0.9.3/docs/next/website/src/content/docs/add-herdr-support.mdx#L36-L87)).
  Self-reported state existed by 0.9.0 at the latest: herdr's `CHANGELOG.md` under 0.9.0 changes
  how `pane report-agent` and `pane report-agent-session` parse their arguments (#2926). What
  0.9.2 added is a self-reported *resume command*
  ([herdr#4687](https://github.com/herdrdev/herdr/pull/4687), *"feat: let agents report their own
  resume command"*). SOURCED.
- **Rules for a resume command.** The first word must be a plain command name, made of
  `[A-Za-z0-9_.-]`, with no path and no leading `-`. The command may have at most 64 arguments and
  8 KiB, and no apostrophes or control characters
  ([`agent_resume.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/agent_resume.rs#L56-L89)).
  SOURCED.
- **Who may set a resume command is looser than the docs say.** When no hook holds authority over
  the pane, herdr records a resume command from **any** source whose reported agent matches the
  pane's detected agent
  ([`state.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/terminal/state.rs#L1933-L1942)).
  The socket docs say a custom agent must first claim the pane. SOURCED.
- **Measured end to end.** The research lens sent
  `pane report-agent-session <pane> --source yolo --agent claude --seq N -- yolo -- claude --resume <id>`
  to a pane identified through the hint, and herdr accepted it.
  - The same call on an unidentified pane failed with `resume_not_accepted`.
  - A first word that was a path failed with `invalid_resume_argv`.
  - After the herdr session was stopped, restarted and reattached, herdr typed each stored command
    into its restored pane's shell and ran it. One of them, an `sh -c "echo … > file"`, created
    the file.

  MEASURED.

> [!NOTE]
> herdr's own page says resume commands need herdr 0.10.0
> ([`add-herdr-support.mdx`](https://github.com/herdrdev/herdr/blob/v0.9.3/docs/next/website/src/content/docs/add-herdr-support.mdx#L93)).
> They shipped in 0.9.2 and ran in 0.9.3, so that line is stale. It is recorded here only: this
> investigation does not comment upstream.

### 2.5 The socket, and its one lock

- **The API.** Newline-delimited JSON over a Unix socket. The socket is chosen by `--session`, then
  `HERDR_SOCKET_PATH`, then `HERDR_SESSION`, then the default
  ([`socket-api.mdx`](https://github.com/herdrdev/herdr/blob/v0.9.3/docs/next/website/src/content/docs/socket-api.mdx#L641-L646)),
  and `herdr api schema --json` prints the whole schema. SOURCED.
- **The number 22 is not the JSON API's.** `PROTOCOL_VERSION = 22` in
  [`wire.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/protocol/wire.rs#L20) versions
  herdr's private server-and-client protocol, *"the binary protocol over local sockets"*, and
  [`endpoint.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/protocol/endpoint.rs#L1-L9)
  calls the endpoint contract *"independent from the private binary protocol"*. The JSON API
  reports that number in its `ping` reply, `session.snapshot` and the schema document, but it
  counts incompatible changes to the binary wire format. It is not a measure of how fast the JSON
  API changes. SOURCED.
- **The JSON API does change.** Four public methods, `pane.graphics.info`, `.set`, `.clear` and
  `.stream`, were removed: they *"are no longer available. There is no replacement socket image
  API"*
  ([`socket-api.mdx`](https://github.com/herdrdev/herdr/blob/v0.9.3/docs/next/website/src/content/docs/socket-api.mdx#L182-L185)).
  SOURCED.
- **The methods reach everything.** They cover servers, notifications, herdr workspaces,
  worktrees, tabs, panes (split, type text and keys, read, report), layouts, agents (start,
  prompt, wait, read), event streams and plugins.
- **The file mode is the only lock.** The socket is created `0600`
  ([`socket_paths.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/server/socket_paths.rs#L11-L12),
  [`socket_paths.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/server/socket_paths.rs#L72-L75)).
  The API has no peer-credential check, no token and no per-pane scoping. SOURCED, and MEASURED by
  the lens with an `rg` for peer-credential and authorization code that found none.
- **Nothing upstream is scheduled.** A user reported that a read-only bind of `~/.config/herdr`
  into a bubblewrap sandbox gave the sandbox full RPC, and asked for caller tiers based on peer
  credentials ([herdr#3727](https://github.com/herdrdev/herdr/issues/3727)). It was closed as not
  planned, but as a duplicate: herdr's triage bot folded it into the still-open Ideas discussion
  [herdr#514](https://github.com/herdrdev/herdr/discussions/514) (*"I'm consolidating it
  there"*). Two related PRs were closed without merging:
  - [herdr#2434](https://github.com/herdrdev/herdr/pull/2434), a report-only listener for SSH
    panes that accepts only the five `pane.report_*` methods plus `ping`, and rejects every other
    method with `method_not_allowed`;
  - [herdr#3026](https://github.com/herdrdev/herdr/pull/3026), which reads the peer's process id
    from the kernel (`SO_PEERCRED`, `LOCAL_PEERPID`) and stamps it onto agent reports.

  So the proposal is open and unscheduled, not refused. SOURCED (`gh issue view`, `gh pr view`,
  2026-09-29).

### 2.6 Restore, worktrees, automation, notifications, plugins and remotes

**What survives what**
([`session-state.mdx`](https://github.com/herdrdev/herdr/blob/v0.9.3/docs/next/website/src/content/docs/session-state.mdx#L8-L15)),
SOURCED:

| Event | Processes | Layout | Agent conversation |
| :--- | :--- | :--- | :--- |
| Detach and reattach | keep running | kept | kept, because nothing stopped |
| herdr server restart | end | restored, with each pane's directory | only through a resume command; every other pane comes back as a fresh shell in its saved directory |
| `herdr update --handoff` | best effort, experimental, and not for brew, mise or nix installs | kept | kept if the handoff succeeds |

- **Restore details.** Restored agents start 100 ms apart (`[session] startup_per_agent_delay_ms`).
  herdr's built-in resume for Claude is `claude --resume <id>`, from a session id that herdr's own
  Claude hook reported
  ([`session-state.mdx`](https://github.com/herdrdev/herdr/blob/v0.9.3/docs/next/website/src/content/docs/session-state.mdx#L73-L115)).
  Screen history is opt-in, because it stores whatever was on screen, secrets included. SOURCED.
- **Worktrees.** `herdr worktree create` runs `git worktree add` into
  `<worktrees.directory>/<repo>/<branch-slug>`, where the directory defaults to
  `~/.herdr/worktrees`. It opens the checkout as a new herdr workspace grouped under the source,
  and `--path` puts the checkout somewhere else. `herdr worktree remove` runs `git worktree remove`
  and never deletes the branch
  ([`cli-reference.mdx`](https://github.com/herdrdev/herdr/blob/v0.9.3/docs/next/website/src/content/docs/cli-reference.mdx#L173-L186)).
  SOURCED.
- **Automation.**
  - `herdr agent start <name> --kind claude --pane <id> -- <args>` **types** the kind's canonical
    executable name, `claude`, and the arguments into an idle shell pane. It then waits up to
    30 s until herdr detects that kind in the same terminal
    ([`app/agents.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/app/agents.rs#L150-L230)).
  - `herdr agent prompt <pane> <text>` types text and Enter into an agent, and refuses one that is
    blocked
    ([`cli-reference.mdx`](https://github.com/herdrdev/herdr/blob/v0.9.3/docs/next/website/src/content/docs/cli-reference.mdx#L343-L359)).
  - An open issue reports that Codex's model picker reads as idle, so a prompt can answer the
    picker ([herdr#4647](https://github.com/herdrdev/herdr/issues/4647)).

  SOURCED.
- **Notifications.** They are off by default (`[ui.toast] delivery = "off"`). The choices are an
  in-app toast, an OSC 9 escape to the outer terminal, or a macOS system notification. Any socket
  client can raise one with `herdr notification show`, and `events.subscribe` streams status
  changes. SOURCED.
- **Plugins.** A plugin is a `herdr-plugin.toml` manifest of commands, event hooks and panes.
  Plugins run as the user, inherit the environment, and are neither sandboxed nor reviewed. The
  marketplace is the GitHub topic `herdr-plugin`
  ([`plugins.mdx`](https://github.com/herdrdev/herdr/blob/v0.9.3/docs/next/website/src/content/docs/plugins.mdx)).
  SOURCED.
- **Remote machines.** These go only over OpenSSH (`herdr --remote`, `herdr machine add`). With
  consent, herdr installs itself on the remote at `~/.local/bin/herdr`. SOURCED.
- **Closing a pane.** herdr sends SIGHUP to every process in the pane's terminal session, then
  SIGTERM 250 ms later, then SIGKILL 250 ms after that. It takes the list of processes before the
  first signal, and a process that called `setsid` is in another session and is never signalled
  ([`pane.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/pane.rs#L1616-L1660)). SOURCED.
  The lens stopped a herdr session over a script that trapped HUP and TERM. The script logged HUP
  at *t* and TERM at *t* + 262 ms, and then died with no further line. MEASURED.

### 2.7 How it is installed

- **The routes.** `curl https://herdr.dev/install.sh | sh`, `brew install herdr`,
  `mise use -g herdr`, the upstream nix flake, or nixpkgs, whose `pkgs/by-name/he/herdr` is at
  0.9.1. `herdr update` is disabled for brew, mise and nix installs. SOURCED
  ([`install.mdx`](https://github.com/herdrdev/herdr/blob/v0.9.3/docs/next/website/src/content/docs/install.mdx)),
  and MEASURED for the nixpkgs version.
- **yolo's pinned nixpkgs carries it.** Revision `e158d9ed` in [`flake.lock`](../../flake.lock)
  has herdr 0.9.1 (`nix eval`). MEASURED.
- **herdr ships an agent skill.** Its first step is to stop unless `HERDR_ENV=1`
  ([`SKILL.md`](https://github.com/herdrdev/herdr/blob/v0.9.3/skills/herdr/SKILL.md#L13)).
  SOURCED.

### 2.8 Other people's container plugins

- **[mrshll/herdr-container-agents](https://github.com/mrshll/herdr-container-agents)** (MIT,
  2026-08-21) finds a `docker exec` client in a pane's foreground job. It reads the container
  session's foreground process group from host `/proc`, claims the pane, and relays herdr's own
  verdict about that screen. It is Linux-only.
  - Its README says that once it reports, herdr stops applying screen rules. herdr's source gives
    that authority only to the six official sources, so for this plugin a visible blocker on
    screen can still override its report
    ([`state.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/terminal/state.rs#L2078-L2099)).
  - SOURCED.
- **[gambtho/herdr-devcontainer](https://github.com/gambtho/herdr-devcontainer)** (MIT,
  2026-08-12) opens panes that `docker exec` into a repository's Dev Container. SOURCED.

Neither is needed for yolo, because the launcher can set the hint itself
([§4.3](#43-option-2-the-launcher-tells-herdr-what-is-inside)).

---

## 3. Where it meets yolo today, notch by notch

### 3.1 A container jail

This is what happens today when you type `yolo -- claude` in a herdr pane on podman on Linux:

1. **The shell starts `yolo` as a job** in the pane's foreground process group.
2. **podman stays in yolo's process group.** yolo's TTY proxy starts the runtime client with no
   `setsid`, because *"setsid broke `podman -it`"*. So *"podman stays in this process's group ON
   THE HOST TTY"* ([`ttyproxy.go`](../../internal/ttyproxy/ttyproxy.go#L18),
   [`ttyproxy.go`](../../internal/ttyproxy/ttyproxy.go#L76-L80)). SOURCED.
3. **Claude runs outside that group.** It runs inside the container, under conmon. herdr's
   foreground job is `{yolo, podman}`, and neither is an agent. INFERRED.
4. **No herdr handle reaches the jail.** From the host terminal's environment the launcher
   forwarded only `TERM`, `COLORTERM` and `NO_COLOR` when this was written, and adds
   `TERM_PROGRAM` since 2026-11-06 (`termprogram.go` in `internal/cli/run`), never `HERDR_*`. So the jail has no `HERDR_*`
   variable, no herdr binary and no socket. herdr's skill stops at its first check, and herdr's
   hooks would do nothing even if they were present. SOURCED. **One herdr artifact does cross
   today:** the `SessionStart` hook entry that `herdr integration install claude` writes into the
   host's `~/.claude/settings.json` reaches jail Claude through the settings layer
   ([§3.6](#36-two-writers-on-one-agent-config-file), [HR-D9](#HR-D9)).

| In a herdr pane | Today | With an agent hint on the runtime client |
| :--- | :--- | :--- |
| Typing, colour, resize | work: the proxy passes the bytes through | the same |
| herdr's status for the pane | a plain terminal | Claude's screen rules apply. It shows blocked on a visible question, and idle while the jail builds and boots (the idle fallback was MEASURED) |
| Notifications and "done" | none | from that status, when notifications are enabled |
| `herdr agent prompt <pane>` from a host script | refused: there is no agent in the pane | types into Claude. During boot it would type into yolo's output |
| `herdr agent start --kind claude` | types `claude` into the host shell, which runs a host claude, or the shell function of [§4.2](#42-option-1-a-recipe-with-no-yolo-code) | the same |
| Detaching, or closing the terminal window | the launcher keeps running: herdr owns the pane | the same |
| Closing the pane, or stopping or restarting herdr | herdr signals the launcher and the runtime client, podman forwards the hangup into the jail, and the launcher is probably SIGKILLed during its teardown (INFERRED, [§3.4](#34-closing-a-pane-is-a-kill)) | the same |
| After a herdr restart | a plain shell in the saved directory | the same, until Option 3 reports a host-built resume command ([HR-D11](#HR-D11)) |
| A herdr worktree | git is broken inside the jail ([§3.5](#35-herdrs-worktrees)) | the same |

**podman on macOS and Apple Container.** The runtime client is an ordinary process of the user's,
so herdr can read a hint on it through `KERN_PROCARGS2`. INFERRED. On those backends the launcher
has no signal handler at all ([`proxy_other.go`](../../internal/cli/run/proxy_other.go)), so a pane
close skips the teardown entirely. That is the same as a window close there today
([`jail-lifetime-last-session-wins.md` §2.2](../design/jail-lifetime-last-session-wins.md#22-which-backends-have-the-problem)).
SOURCED.

> [!WARNING]
> **yolo's kitty indicator probably misfires inside a herdr pane that runs in kitty.** herdr
> removes `KITTY_WINDOW_ID` but not `KITTY_PID`. yolo's kitty arm needs only `KITTY_PID`, and when
> the window id is missing it falls back to `--match recent:0`
> (`kittySetupJailTab` in [`terminal.go`](../../internal/cli/terminal.go)). So one jail pane would retitle the
> kitty tab holding all of herdr "🔒 JAIL &lt;project&gt;", and two jail panes would fight over it.
> That only happens where kitty's remote control reaches it, for example through an inherited
> `KITTY_LISTEN_ON`. INFERRED and unmeasured. The tmux arm is safe, because herdr removes `TMUX`.
> [HR-D5](#HR-D5) handles it.

### 3.2 macos-user

- **No herdr variable crosses.** The launch runs
  `sudo --user=<sandbox> /usr/bin/env -i <a closed list> sandbox-exec -f <profile> -- …`
  ([`macosuser.go`](../../internal/macosuser/macosuser.go#L770-L815)). `env -i` and the closed list
  mean no `HERDR_*` variable reaches the agent. SOURCED.
- **herdr probably cannot see the agent under `seatbelt-yolo-account`.** In the second-account
  setup (`seatbelt-yolo-account`, `_yolojail`), the agent runs as the sandbox account via `sudo`,
  and macOS normally refuses to show another account's process arguments and environment without
  root. A hint on the launcher, which is the human's own process, is the one herdr can read. Under
  the run-as-you setup (`seatbelt-self`), the agent runs as the user's own account without `sudo`,
  so process visibility differs; `env -i` still strips `HERDR_*`. Both setups are INFERRED, and
  not measured on a Mac.
- **Whether the agent is even in the pane's foreground group is unknown.** It depends on whether
  macOS's `sudo` gives the command a terminal of its own. Unmeasured.
- **herdr worktrees break git here too.** The Seatbelt profile denies reads under `/Users` outside
  the workspace and the sandbox home
  ([`seatbelt.go`](../../internal/macosuser/seatbelt.go#L131)). INFERRED.
- **Several sessions do not share a sandbox.** macos-user has no attach, so each pane is its own
  sandbox, and the several-sessions problem of [§3.4](#34-closing-a-pane-is-a-kill) does not
  arise. SOURCED
  ([`jail-lifetime-last-session-wins.md` §2.2](../design/jail-lifetime-last-session-wins.md#22-which-backends-have-the-problem)).

### 3.3 `yolo host`

**herdr sees the agent.** `yolo host -- claude` either execs the agent
([`host.go`](../../internal/cli/host.go#L457)), or, when the launch needs a service it owns, runs
the agent as a child in the launch's foreground process group
([`agent.go`](../../internal/launchservice/agent.go#L20)). Either way herdr finds `claude` by name.
SOURCED for yolo, and INFERRED for herdr's side.

**The `HERDR_*` variables arrive, by ruling.** The agent receives the whole ambient environment.
`HERDR_*` are *carried variables* under
[the child's PATH](../reference/host-agent-environment.md#which-copy-runs):
yolo only hands them to the child and decides nothing with them. That doc's governing ruling
(2026-09-25) is that `yolo host` must not depend on its caller's environment for its own
*decisions*, and it carries session variables through on purpose. It was revised for PATH on
2026-09-29 ([HE-DIR1](../reference/host-agent-environment.md#he-dir1)): yolo's checks read the
caller's PATH. Two 2026-09-29 rulings in
[`host-agent-environment.md`](../reference/host-agent-environment.md#the-host-agent-floor) refine that:

- **[HP-DIR2](../reference/host-agent-environment.md#HP-DIR2), the maintainer's direction on two
  environment layers.** (1) `yolo host -- <cmd>` composes an environment on top of the user's
  PATH, project tools and mise shims included, with yolo's floor as a fallback. (2) An agent yolo
  delivers from the floor starts in a set, predictable environment: the floor's own node by
  absolute path, mise stripped.
- **[OQ-HP7](../reference/host-agent-environment.md#OQ-HP7), ruled (a) under principle
  [HP-DIR3](../reference/host-agent-environment.md#HP-DIR3).** Only the delivered agent's own startup
  is fixed. The commands the agent runs see the user's own shell environment.

Neither layer, as written, drops a carried variable such as `HERDR_*`: layer 2 fixes the agent's
node and strips mise, and
[the child's PATH](../reference/host-agent-environment.md#which-copy-runs)
passes carried variables through unchanged. So herdr's official hook, its skill and its native
restore all work. INFERRED; nothing was run.

**What a host launch in herdr looks like, end to end:**

- **Restore comes back through yolo, when the wrappers are on.** After a herdr restart, herdr
  types `claude --resume <id>` into a host shell. With `host_wrappers` on and the wrap directory
  first on `PATH`, `claude` is `exec yolo host -- claude`, so both restore and
  `herdr agent start` come back through yolo. `host_wrappers` is on by default under
  `host_management: "own"` (`yolo config-ref`). Without the wrappers, a bare host claude runs
  without yolo's composed environment. [OQ-HS3](../design/host-notch-services.md#11-decision-ledger)'s ruling
  accepted exactly that. The maintainer: *"I'm totally fine with agents either being broken or not
  having features (same as broken) if not launched correctly once host management is on."*
  INFERRED.
- **A pane close ends the host launch cleanly.** A service the launch owns is in its own process
  group but in the same terminal session, so herdr signals it too. Its lifetime rules already
  cover a parent that dies
  ([`host-notch-services.md` §4.4](../design/host-notch-services.md#44-lifetime), step 4).
  INFERRED.

### 3.4 Closing a pane is a kill

**What yolo does on a hangup.** The launcher's handler runs the teardown in this order
([`run.go`](../../internal/cli/run/run.go#L1634-L1662)), SOURCED:

1. `stopJail`, which is `podman stop -t 5`, allowed up to 10 s
   ([`lifecycle.go`](../../internal/cli/run/lifecycle.go#L18),
   [`lifecycle.go`](../../internal/cli/run/lifecycle.go#L159-L167));
2. port-forward cleanup;
3. `stopLoopholes`;
4. `forgetGoneContainer`;
5. scratch-volume removal;
6. the config capture at quit (called E3 in the tree).

**What herdr does.** herdr signals every process in the pane's session: SIGHUP, SIGTERM about
250 ms later, and SIGKILL about 250 ms after that
([§2.6](#26-restore-worktrees-automation-notifications-plugins-and-remotes)). That list holds the
runtime client as well as the launcher, because the client stays in the launcher's process group
([§3.1](#31-a-container-jail)).

**Pre-keeper baseline (measured 2026-09-29): podman forwarded those signals into the container.**
Before the keeper shipped, yolo started the jail with
`podman run --rm -i --init … -t` and never passed `--sig-proxy`; podman's default is
*"Proxy received signals to the process (default true)"* (`podman run --help`, podman 5.8.7).
SOURCED. MEASURED here, on this jail's nested rootful podman 5.8.7: a `podman run --rm -it --init`
client, run under a Python pty over `localhost/yolo-jail:latest` with a `bash` that traps HUP, was
sent SIGHUP. The container's `bash` logged HUP and exited, and the client exited 0. The keeper
([`jail-lifetime-last-session-wins.md`](../design/jail-lifetime-last-session-wins.md), now `BUILT`)
removes this path for container jails: the keeper runs pid 1 with `--sig-proxy=false`
([`assemble.go:430`](../../internal/cli/run/assemble.go#L430)) inside a `setsid` session outside
herdr's pane process list.

What that probably leaves:

- **The container probably stops, for that reason.** Its main process gets the forwarded HUP and
  TERM and, if it exits, the container ends with it. The `podman stop` the handler started came
  after herdr took its list of processes, so herdr does not signal it, and it probably finishes
  on its own. INFERRED.
- **The launcher is probably SIGKILLed in its teardown.** If the forwarded hangup ends the
  container quickly, step 1's `podman stop` can return early, and the teardown can get past
  step 1 before the SIGKILL at about 500 ms. Whatever has not run by then is left for the next
  launch's reaper or `yolo prune`: the sockets directory, the tracking file, the home skeleton,
  the pack tree, the scratch volumes and the config capture. The loophole daemons, which were
  started with `setsid`, are orphaned. INFERRED from the order; how far it gets is unmeasured
  ([§6](#6-what-is-unmeasured) item 3).
- **An attached pane forwards nothing.** Its runtime client is `podman exec`, which has no
  sig-proxy option (`podman exec --help`, 5.8.7). MEASURED.
- **An attached pane's agent keeps running.** An attached pane's launcher passes no teardown. Its
  agent keeps running headless in the jail, which is defect 1 of
  [`jail-lifetime-last-session-wins.md` §2.3](../design/jail-lifetime-last-session-wins.md#23-four-defects-found-on-the-way).
  SOURCED there.
- **A herdr server restart does this to every pane at once.**

**What herdr removes** is the window-close case. Closing the terminal window only detaches a herdr
client, so the launcher keeps running. SOURCED
([`session-state.mdx`](https://github.com/herdrdev/herdr/blob/v0.9.3/docs/next/website/src/content/docs/session-state.mdx#L8-L15)).

> [!IMPORTANT]
> **This was evidence for
> [OQ-JL1](../design/jail-lifetime-last-session-wins.md#OQ-JL1), which the
> maintainer directed on 2026-09-29.** That doc carries it as its
> [§3.1](../design/jail-lifetime-last-session-wins.md#31-what-a-pane-close-does-measured)
> ([HR-D6](#HR-D6)), and its answer is a **keeper**
> ([§9](../design/jail-lifetime-last-session-wins.md#9-the-keeper-design-2026-09-29)):
> one small background process per running container jail, spawned by the fresh launch before any
> host service or the container exists, that owns the jail's host services while any session is
> open and ends itself. That design is now `BUILT` (audited 2026-12-02 against `c7afd343a`). What
> this section's evidence says about it:
>
> - **It told against a launcher that holds the jail.**
>   [OQ-JL1](../design/jail-lifetime-last-session-wins.md#OQ-JL1) leaned to D:
>   after its own agent quits, the first launcher holds the jail for the others, and survives a
>   window-close hangup the way `nohup` does. Inside herdr the hangup is followed by SIGKILL within
>   0.5 s, and a launcher
>   started from a shell leads its own process group, so it cannot leave the pane's session:
>   [setsid(2)](https://man7.org/linux/man-pages/man2/setsid.2.html) fails with `EPERM` for a
>   group leader. The maintainer rejected D in his own terms, *"I don't want a solution where the
>   first terminal waits"*, and under the keeper no launcher has to outlive its pane.
> - **What survives a pane close is a process outside herdr's list.** herdr takes that list once,
>   before the first signal (`shutdown_pane_processes` calls `session_processes` once,
>   [`pane.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/pane.rs#L1616-L1660)). The
>   keeper is spawned with `setsid`, which a child may call because the `EPERM` applies only to a
>   group leader, so it is in a session of its own and outside the list. That doc's
>   [§3.1](../design/jail-lifetime-last-session-wins.md#31-what-a-pane-close-does-measured)
>   measured a setsid'd child surviving the pane-close sequence.
> - **No runtime client sits in a pane, so no hangup is forwarded to pid 1.** Today's attached
>   `podman run` client forwards a pane close's HUP and TERM into the container's main process
>   (the HUP was MEASURED above), and an ordinary window close does the same. Under the keeper,
>   pid 1 is a hold, a process that only keeps the container running. The keeper keeps pid 1's
>   runtime client itself, attached with no tty and `--sig-proxy=false`, and the hold ignores
>   SIGHUP and SIGINT and ends only on SIGTERM
>   ([JL-D15](../design/jail-lifetime-last-session-wins.md#JL-D15)). That doc's
>   [§3.1](../design/jail-lifetime-last-session-wins.md#31-what-a-pane-close-does-measured)
>   measured pid 1 untouched by a pane close both with the container started outside the pane
>   and with an attached client under `--sig-proxy=false`.
> - **A pane close ends only that pane's session.** Each session's launcher still dies with its
>   pane, and its signal arm never stops the jail
>   ([JL-D4](../design/jail-lifetime-last-session-wins.md#JL-D4)). Under
>   [OQ-JL8](../design/jail-lifetime-last-session-wins.md#OQ-JL8) (now ruled and built), the
>   session's agent ends with its pane instead of running on headless. The arm has about 500 ms
>   before the SIGKILL, and one exec round trip took 56 to 71 ms in that doc's measurement, so the
>   hangup fits. INFERRED.
> - **The timing budget told against a successor.** B's successor, spawned only when the first
>   launcher quits, would have had to finish its handoff inside that 0.5 s with no launcher left
>   to wait for it. That is one of the reasons
>   [JL-D14](../design/jail-lifetime-last-session-wins.md#JL-D14) chose a keeper
>   started with the jail.
> - **A herdr server restart ends the jail.** Every pane's launcher is signalled at once, so no
>   session is left, and the keeper tears the jail down
>   ([§4.4](../design/jail-lifetime-last-session-wins.md#44-failure-paths)). What a
>   jail pane does when herdr brings it back is settled in [HR-D11](#HR-D11).

### 3.5 herdr's worktrees

- **Each herdr worktree becomes its own jail.** herdr's worktree flow checks out
  `~/.herdr/worktrees/<repo>/<slug>` and opens it as a new herdr workspace, whose panes start in
  that directory. yolo takes the current directory as the workspace
  ([`runcmd.go`](../../internal/cli/run/runcmd.go#L752-L757)). So `yolo -- claude` there is a
  separate jail, with its own `.yolo/`, its own per-workspace home and its own durable directory.
  SOURCED.
- **git fails inside it.** The checkout's `.git` file names the main repository's admin
  directory by absolute path, and a container jail does not mount that path. With the main
  repository's path absent, `git status` in the worktree fails with
  `fatal: not a git repository: (null)`. MEASURED here, with git 2.55.0, in a scratch repository
  under the research scratch directory. [`jail-home.md`](../reference/jail-home.md#a-worktree-records-absolute-paths)
  measured the mirror case, a worktree made in a jail and read on the host.
- **This is not new; herdr makes it common.** Any `git worktree add` to a place outside the
  repository has the same fault. herdr makes it the default flow.
- **The other notches.** macos-user fails the same way ([§3.2](#32-macos-user)). `yolo host` is
  unaffected, because it sees real paths.
- **Removing a herdr worktree deletes its jail state.** `herdr worktree remove` runs
  `git worktree remove`, and git removed a worktree whose only extra content was an ignored
  `.yolo/` without `--force`, taking `.yolo/home` with it. MEASURED here, with git 2.55.0. So
  removing a herdr worktree also removes that jail's per-workspace home, which holds the agents'
  transcripts, and its durable directory. That matches the durable-dir design's *"deleting a
  workspace deletes its durable dir with it"*
  ([`jail-home.md`](../reference/jail-home.md#the-durable-dir)), but
  a herdr user may not expect it. INFERRED.

[HR-D12](#HR-D12) settles what the launch does.

### 3.6 Two writers on one agent config file

**herdr's hook leaks into jails.**

- `herdr integration install claude` adds a `SessionStart` hook to the host's
  `~/.claude/settings.json`. Its command runs `bash` on the hook script at the host's absolute
  home path
  ([`command.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/integration/command.rs#L27)).
  SOURCED.
- The claude pack's settings surface reads the host file as a layer (`readsHost: true`,
  [`pack.toml`](../../packs/claude/pack.toml)) and deep-merges it with no default key filter
  ([`compose.go`](../../internal/agentcfg/compose.go#L389-L416)); only a user's own
  `host_import_exclusions` subtracts keys ([`config-ref`](../../internal/cli/config_ref.txt), lines
  1241 to 1245). SOURCED.
- So jail Claude runs herdr's hook at every session start, at a host path that does not exist in
  the jail. It fails, and Claude treats a failing `SessionStart` hook as a non-blocking error.
  Even with the file present, the hook would exit early for lack of `HERDR_*`. INFERRED: what the
  user sees has not been measured.
- This is the one herdr artifact that crosses into a jail today. [HR-D9](#HR-D9) owns it.

**At the host, the two writers coexist today.**

- Under `host_management` unset or `"none"`, yolo writes nothing into the real home, and
  `yolo host apply` refuses naming the key, so herdr's install is untouched.
- Under `"own"`, herdr's edit counts as the user's: yolo captures it and re-applies it on top of
  every render. The old `"assert"` mode, which rewrote only the keys a pack declares, is retired
  and refused ([`config-ref`](../../internal/cli/config_ref.txt), lines 1377 to 1395).
- SOURCED from `yolo config-ref`, and INFERRED for herdr. Today the claude pack declares no
  `hooks` key (`rg -i hooks packs/claude` finds nothing), so there is no rewrite to survive.

**What would collide.** The unbuilt design in
[`agent-event-watchers.md`](../design/agent-event-watchers.md) has the claude pack render `hooks`
entries. If that pack comes to own the `hooks` key under `own`, herdr's entry has to survive
the capture and re-render. That is the same composition check the design already owes for its `Stop` hooks
([`agent-event-watchers.md` §8](../design/agent-event-watchers.md#8-costs-and-risks)).

### 3.7 herdr inside the jail instead

- **It works.** `packages: ["herdr"]` would bake herdr into the image, since the pinned nixpkgs
  carries 0.9.1 ([§2.7](#27-how-it-is-installed)). Inside the jail, detection is native, and
  herdr's skill is safe to use, because the socket reaches only jail processes. INFERRED.
- **It loses herdr's headline feature.** Detaching ends the yolo session. The herdr client is the
  jail's command, so when it exits the container stops and takes the herdr server with it
  ([`jail-lifetime-last-session-wins.md` §2](../design/jail-lifetime-last-session-wins.md#2-what-ties-a-jail-to-its-first-terminal-today),
  rows 1 and 2). The fix would be a jail that outlives every session, and
  [JL-P2](../design/jail-lifetime-last-session-wins.md#JL-P2) rules that out: *"Nothing inside the
  jail can hold the jail open."* So agents that survive the window are exactly what this shape
  gives up. INFERRED.
- **So it is a use, not a design target.** It is a way to run many agents in one confined room,
  with native detection, and not the shape to build for ([HR-D1](#HR-D1)).

### 3.8 The socket is full control of the host

A process that can reach herdr's socket can run host commands in at least four ways:

1. **`pane.split`** makes a new host shell pane, and `pane.send_text` types into it.
2. **`layout.apply`** takes a command line for each pane.
3. **`plugin.link` and `plugin.action.invoke`** run a plugin manifest's command as the user.
4. **A resume command such as `sh -c "…"`** is typed into a host shell at the next herdr restart.
   That one was MEASURED ([§2.4](#24-hooks-self-reports-and-resume-commands)).

SOURCED
([`socket-api.mdx`](https://github.com/herdrdev/herdr/blob/v0.9.3/docs/next/website/src/content/docs/socket-api.mdx)).

So no herdr handle may cross into a jail: not the socket, not `~/.config/herdr` even read-only
([herdr#3727](https://github.com/herdrdev/herdr/issues/3727)), and not `HERDR_SOCKET_PATH` or
`HERDR_BIN_PATH` ([HR-D2](#HR-D2)). If yolo ever reports a resume command, the host builds it and
the jail never supplies one ([HR-D7](#HR-D7)).

---

## 4. Integration options, smallest first

### 4.1 Option 0: nothing

- **You type:** `yolo -- claude` in a herdr pane.
- **You see:** the agent works. herdr shows a plain terminal, sends no notification, and cannot
  prompt or start the agent. Closing the pane and restarting herdr behave as in
  [§3.4](#34-closing-a-pane-is-a-kill).
- **Cost:** none.

### 4.2 Option 1: a recipe, with no yolo code

A shell function, active only inside herdr panes. This is a specimen, not run:

```bash
# ~/.bashrc or ~/.zshrc
if [ "${HERDR_ENV:-}" = 1 ]; then
  claude() { HERDR_AGENT=claude command yolo -- claude "$@"; }
  codex()  { HERDR_AGENT=codex  command yolo -- codex  "$@"; }
fi
```

- **You type:** `claude` in a pane. herdr's `agent start --kind claude` types the same word, so it
  also lands in a jail.
- **You see:** the pane shows Claude's status. It also shows idle while the jail builds and
  boots, so `agent start` reports ready early, and a following `agent prompt` could type into
  yolo's output (INFERRED from the measured idle fallback). You get no jail label. Pane close and
  restore behave as in Option 0.
- **Cost:** none to yolo. A user-guide paragraph at most.
- **A trap.** Never put `HERDR_AGENT` on the pane itself, for example through a `layout.apply`
  pane environment or `pane split --env`. The idle shell would then read as Claude too. herdr's
  docs warn against setting it globally
  ([`agents.mdx`](https://github.com/herdrdev/herdr/blob/v0.9.3/docs/next/website/src/content/docs/agents.mdx#L67)).
- **A second trap: the name.** A shell function outranks every `PATH` entry, so inside herdr panes
  the recipe's `claude` shadows the `host_wrappers` `claude` of [§3.3](#33-yolo-host). That is the
  "`claude` means two notches" problem [§4.7](#47-rejected)'s last row rejects for a yolo-built
  version. With the recipe's names, `herdr agent start --kind claude` and herdr's native restore
  both go to the jail. That breaks the native restore of a `yolo host -- claude` pane: herdr types
  `claude --resume <id>` with a host session id, and the jail has no such conversation. INFERRED.
  A distinct name, such as `jclaude`, or typing `yolo -- claude` explicitly, avoids both.

### 4.3 Option 2: the launcher tells herdr what is inside

**Recommended as the first slice.** When the launcher's environment has `HERDR_ENV=1` and
`HERDR_BIN_PATH`, it does two things.

**1. It puts the agent hint on the runtime client.** It adds
`HERDR_AGENT=<the base name of the first word after -->` to the environment of `podman run`, of
`podman exec` on an attach, and of `container run`.

- **Not into the jail.** It is never passed with `-e`.
- **Not on the launcher itself.** The runtime client starts after the pre-flights, the build, the
  staging and the config-diff prompt. The idle window then shrinks to the jail's boot.
- **Core still decides nothing about agents.** herdr ignores a name it does not know, so
  `yolo -- bash` changes nothing. herdr decides what counts as an agent.
- **The research lens measured that a hint on a child in the group is enough**
  ([§2.3](#23-how-herdr-finds-an-agent-and-reads-its-state)).

**2. It labels the pane.** A specimen:

```bash
"$HERDR_BIN_PATH" pane report-metadata "$HERDR_PANE_ID" \
  --source yolo --agent claude --title "🔒 JAIL yolo-jail"
```

- At exit it clears the label with `--clear-title`, the way the tmux arm restores its border.
- The `--agent` guard makes the title stop applying once the pane's agent changes, which should
  cover a launcher killed before it could clear it. INFERRED from
  [`socket-api.mdx`](https://github.com/herdrdev/herdr/blob/v0.9.3/docs/next/website/src/content/docs/socket-api.mdx#L751).
- **The guard limits the label to agents herdr recognizes.** herdr checks it at display time
  against the pane's current agent (`metadata_guards_match`, called from `agent_metadata_is_valid`
  in [`metadata.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/terminal/metadata.rs#L129-L142)).
  A label such as `bash` is accepted (`normalize_reported_agent_label` in
  [`api_helpers.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/app/api_helpers.rs#L191-L200)),
  but it never matches. So a pane running bare `yolo`, `yolo -- bash` or any command herdr does
  not recognize shows no jail label, and with [HR-D5](#HR-D5) standing the kitty arm down it gets
  no jail marker at all. Today's tmux and kitty indicators mark every jail. SOURCED.
  [HR-D8](#HR-D8) states that scope and names the non-agent case as a follow-up.
- The option set is SOURCED
  ([`cli-reference.mdx`](https://github.com/herdrdev/herdr/blob/v0.9.3/docs/next/website/src/content/docs/cli-reference.mdx#L309-L332)).

**What you type and see:**

- **You type:** `yolo -- claude` in a herdr pane, and nothing else.
- **You see:**
  - herdr's sidebar lists the pane as claude: working, blocked on a question, or done;
  - the pane's border reads "🔒 JAIL yolo-jail", on a split pane, or on any pane with
    `pane_borders = "always"` (see the [first real run](#built-2026-09-30));
  - herdr's notifications fire, if you turned them on;
  - `herdr agent prompt <pane> "…"` from a host script reaches the jailed agent.
- **After you quit:** the label goes, and the pane is a shell again.

**Cost: small.** The files the slice touches:

- **The label:** a herdr arm beside the tmux and kitty indicators in
  [`terminal.go`](../../internal/cli/terminal.go).
- **The hint:** one variable on the runtime client's environment. The client is spawned through
  `runWithProxy`, which is [`proxy_linux.go`](../../internal/cli/run/proxy_linux.go) over
  [`ttyproxy`](../../internal/ttyproxy/ttyproxy.go) on Linux and
  [`proxy_other.go`](../../internal/cli/run/proxy_other.go) elsewhere. Both take argv only and
  inherit the launcher's environment, and no caller sets a child environment today. So the hint
  needs an environment seam in both proxies, carried on `run.Options`
  ([`runcmd.go`](../../internal/cli/run/runcmd.go)) and set by the fresh arm and the attach arm
  in [`run.go`](../../internal/cli/run/run.go). The cheaper alternative is to set the variable in
  the launcher's own environment with `os.Setenv` just before the spawn. That still leaves the
  launcher's starting environment, the one herdr reads, untouched ([HR-D3](#HR-D3)), but every
  later subprocess of the launcher would inherit it.
- **Tests:** that `HERDR_ENV=1` puts the hint on the runtime client, that no `HERDR_*` appears in
  the container's argv, and that the label's argv goes through a seam like `tmuxCmd`.
- The kitty fix of [HR-D5](#HR-D5) rides along.

**[OQ-HR1](#7-decision-ledger)'s ruling, A on 2026-10-01, decides whether a jail launch may do
this.** The predictability ruling, in
[`host-agent-environment.md`'s launch PATH](../reference/host-agent-environment.md#the-launch-path-and-which-copy-of-a-program-runs),
governs `yolo host`. [OQ-HE7](../reference/host-agent-environment.md#oq-he7) asked whether to extend
it to a jail launch's host-side PATH lookups: podman, nix and the macOS tools. It was retired on
2026-09-29 by [HE-DIR1](../reference/host-agent-environment.md#he-dir1), so a jail launch keeps
finding those on the PATH it was started with. That settles PATH lookups and nothing else. Nobody
had asked whether a jail launch may decide from its launcher's session variables, or run a
program one of them names. This section said that ruling A or B would also rule that, for the
herdr arm, and A was ruled. The change adds nothing the agent sees.

- **This is not output styling.** The exemption in
  [the child's PATH](../reference/host-agent-environment.md#which-copy-runs)
  covers *"Output styling (`NO_COLOR`, color detection)"*. Option 2 reads `HERDR_ENV` to decide
  whether to run a host program, and the program is the one the ambient `HERDR_BIN_PATH` names.
  That is a decision input: which program to run.
- **The precedent is exact, and it is built, not ruled.** The tmux arm already reads `TMUX` to
  decide to act, and runs `tmux` from the ambient `PATH` (`tmuxCmd` in
  [`terminal.go`](../../internal/cli/terminal.go)). The kitty arm does the same with `KITTY_PID`
  and `kitten`. No ruling covers those arms either. The herdr arm differs in one respect: under
  Option 2 it runs the program the ambient `HERDR_BIN_PATH` names, where the other two look a
  name up on `PATH`. The narrower variant below removes that difference.
- **A narrower variant** resolves `herdr` by name on `PATH`, rather than executing
  `$HERDR_BIN_PATH` blindly. That narrows the decision input to whether and where to label,
  from `HERDR_ENV` and `HERDR_PANE_ID`.

**Not at `yolo host`.** No jail label is applied there. The label reads "🔒 JAIL &lt;project&gt;",
and `yolo host` is the unconfined notch, so it would be a false safety signal. Today
`SetupJailIndicator` runs only on the jail path, in `runRun`
([`commands.go`](../../internal/cli/commands.go#L1179)), never at `yolo host`. The hint is not
needed there either, because the agent is in the foreground group itself. Reading `HERDR_ENV` at
`yolo host` would also make `HERDR_*` a decision input there, against [§3.3](#33-yolo-host)'s
"yolo only hands them to the child". If a host label is ever wanted, it must name the notch
accurately and be classified under
[the child's PATH](../reference/host-agent-environment.md#which-copy-runs)
as a decision input.

**How to verify it.** A nested jail can show the hint on rootful nested podman: run herdr inside
this jail, and the freshly built launcher in one of its panes. One part a nested jail cannot show:
whether herdr can read the environment of a *rootless* podman process that has re-entered its user
namespace. That is the rootless carve-out in [`AGENTS.md`](../../AGENTS.md#testing), and only a
real rootless host settles it. INFERRED.

**macos-user.** herdr can read only the launcher. A process cannot add a variable to the
environment it started with, and that starting environment is what herdr reads. So the launcher
would have to re-exec itself with the hint. Until a Mac measures it, macos-user is left out.
INFERRED.

**What it fixes:** status and the label. **What it does not fix:** pane close, restore and
worktrees.

#### Built, 2026-09-30

[`herdragent.go`](../../internal/cli/run/herdragent.go), called by each backend arm just before its
session starts, once that arm's signal handler is installed
([when it registers](#when-it-registers-revised-2026-10-01)). It does what this section describes,
with three differences:

- **A self-report as well as the hint.** It also runs `herdr pane report-agent <pane> --source
  yolo-jail --agent <bin> --state unknown`, and `release-agent` when the session ends. That
  identifies the pane from the session's start, and on macos-user, where no runtime client carries
  the hint. The `yolo-jail` source matches a hand-written wrapper some users already run, so a
  machine running both ends up with one registration. Whether herdr accepts `report-agent-session`
  on a pane identified this way, without the hint, is unmeasured
  ([§2.4](#24-hooks-self-reports-and-resume-commands) measured only the hint), so Option 3 should
  rely on the hint.
- **Which panes it acts in.** Only a launch whose command is a program a selected pack installs
  (`Pack.InstallBins`) gets the hint, the report or the label. An attach matches the packs the
  running jail booted from, as every host-side reader on an attach does. `yolo -- bash` and bare
  `yolo` get none of them, as [HR-D8](#HR-D8) scopes the label. Core still names no agent.
- **The narrower variant.** It runs the `herdr` found on `PATH`, never the ambient
  `HERDR_BIN_PATH`.

Also built: the hint goes on `runtimeClientEnv`, which only `runArmedSession` reads, so it reaches
each session's runtime client and nothing else ([HR-D3](#HR-D3)). The kitty arm stands down in a
herdr pane ([HR-D5](#HR-D5)), detected by `HERDR_ENV=1` as well as `TERM_PROGRAM=herdr`, because
herdr 0.7.5 leaves the outer terminal's `TERM_PROGRAM` set and does not set `HERDR_BIN_PATH`.
MEASURED in a herdr 0.7.5 pane on macOS. `YOLO_NO_HERDR=1` turns off the hint, the report and the
label. The kitty stand-down does not read it, because that arm would retitle the kitty tab holding
all of herdr either way. The label carries `--applies-to-source yolo-jail` as well as `--agent`, so
it applies only while this launch's report holds the pane. A failed report prints one line saying
why: the first line herdr wrote, or that herdr could not be run from `PATH` or did not answer
within 2 s. The launch then continues with only the hint.

**First real run, 2026-09-30, herdr 0.7.5, podman on macOS, iTerm2.** A `yolo -- claude` built
from this slice made herdr's sidebar show Claude's status, the same result as the hand-written
wrapper. MEASURED.

**The label shows only on a pane border, and by default only a split pane has one.** In 0.9.3
herdr draws the reported title in exactly one place: the pane's border label, where it takes
priority over a manual pane name (`border_label` in `src/terminal/state.rs`, called only from
`src/ui/panes.rs`). The sidebar never shows it. With the default `[ui] pane_borders = "auto"`,
herdr draws borders only around split panes, so a pane alone in its tab has nowhere to show the
label. `pane_borders = "always"` also frames a lone pane. Both SOURCED at `v0.9.3`. A
`report-metadata --title "🔒 JAIL probe"` probe, sent with this slice's `--source` and `--agent`
guard, did not appear while its pane was alone in the tab, on 0.7.5 or 0.9.3. Once the tab was
split, it appeared on the pane's border on 0.9.3. MEASURED. So the label in [§4.3](#43-option-2-the-launcher-tells-herdr-what-is-inside) shows
only on a split pane, unless the user turns borders on for every pane.

##### When it registers, revised 2026-10-01

**The first version registered above the backend dispatch, and a signal there left the pane
registered.** The report and the label went out before the config prompt and the image build, and
no signal handler is installed in that stretch. Neither is one once the session's arm is disarmed,
and the last session then streams its keeper's teardown. A Ctrl-C or SIGTERM in the first stretch,
or a SIGHUP in the second, ended the launcher by Go's default action. The report and the label
stayed behind. MEASURED in review with a fake `herdr` on `PATH` that logs its calls.

**herdr does not retire them by itself.** For a label it can identify by process, such as
`claude`, herdr keeps a report from a source it does not know until one of these happens:

- the source releases it;
- another report replaces it;
- herdr sees that agent's process exit, or detects a different agent in the pane;
- the pane closes.

It clears a self-report at the pane's idle shell prompt only for a label it cannot identify
(`self_reported_agent_active` in `src/terminal/state.rs`). That report is also what satisfies the
label's `--agent` guard. So a host shell, or a later unconfined `claude` in the same pane, read as
the jailed agent under "🔒 JAIL". SOURCED at `v0.9.3`.

**Now each arm registers only once its signal arm is installed:**

- the fresh launch just after `armLaunchSignals`;
- an attach just after `attachSignalArm`;
- macos-user just before its sandbox starts, under the signal arm it has had since 2026-10-05
  ([`macosuserarm.go`](../../internal/cli/run/macosuserarm.go)), installed after its config
  prompt.

Each releases when its session's runtime client returns. That is before the arm is disarmed and
before the jail's teardown is streamed, so the label lasts as long as the agent in that pane. Both
teardowns a signal runs release too, and `run.Run` defers the release for every other return.

MEASURED 2026-10-01 with the same fake `herdr`, in a nested jail on a rootful podman:

- a Ctrl-C or SIGTERM during the build, and a Ctrl-C at the config prompt, now send herdr nothing;
- each of these sends one registration and one release: a normal exit; a SIGINT before ready; a
  Ctrl-C or SIGTERM after it; a SIGHUP while the teardown streams; and an attach from a second
  pane, which releases its own registration and leaves the first pane's;
- every release comes before the keeper's teardown is streamed.

**macos-user's launcher ends a signaled launch through `run.Run`'s defers**, the release among
them, since it got a signal arm on 2026-10-05: a signal before its session ends the launch at the
next step, and one during it is forwarded to the session's `sudo`, whose command's exit returns the
launcher normally. A signal before the arm, at the config prompt, comes before the registration,
so it leaves none behind. A pane close ends herdr's state for the pane either way. Unmeasured on a
Mac.

**Where the hint lands.** MEASURED in review from `/proc/<pid>/environ` during a session, and again
after the revision:

- `HERDR_AGENT=<bin>` is on the session's `podman exec` client only, with and without a terminal,
  and on an attach's exec;
- the launcher, the keeper and the keeper's `podman run` carry only the pane's `HERDR_ENV` and
  `HERDR_PANE_ID`;
- no process in the container has any `HERDR_` variable.

The keeper's `podman run` could not carry the hint usefully anyway. The keeper is spawned with
`setsid`, so that client is outside the pane's foreground process group, which is where herdr looks.

Still untested on a real herdr: the label and the status clearing after a quit and after a Ctrl-C,
and whether the status came from the hint or from the self-report.

### 4.4 Option 3: resume after a herdr restart

- **The idea.** The launcher reports a resume command it builds itself:
  `yolo <its own flags> -- <program> <that pack's resume arguments> <session id>`. It sends the
  report through `"$HERDR_BIN_PATH" pane report-agent-session --source yolo`. herdr accepts it on
  a pane it has identified through the hint, which was MEASURED
  ([§2.4](#24-hooks-self-reports-and-resume-commands)). So this depends on Option 2.
- **What it needs** (INFERRED; a sketch, not a design):
  - **A jail-to-host channel for the session id.** For example, each agent pack's own session
    hook writes the id to a per-session file that the host reads without following links.
  - **Validation on the host** against a strict character set.
  - **A resume template in each agent pack**, such as claude's `--resume <id>`, codex's
    `resume <id>` and pi's `--session <id>`, so core still knows no agent.
  - **A per-session key.** Several panes share one jail, so `--continue`, which resumes the most
    recent conversation in the workspace, is wrong.
- **You see:** after a reboot, each jail pane starts again in its own conversation, 100 ms apart.
  The first pane launches the jail fresh and the rest attach.
- **Cost: medium.** **Built 2026-12-02 ([HR-D11](#HR-D11)):**
  [`internal/packdecl/herdragent.go`](../../internal/packdecl/herdragent.go) (`resume_args`
  validation with `{id}` placeholder), [`internal/packload/packload.go`](../../internal/packload/packload.go)
  (`Pack.ResumeArgsFor`), `resume_args` declared on `packs/claude/pack.toml`,
  `packs/codex/pack.toml`, and `packs/pi/pack.toml`, and
  [`internal/cli/run/herdrresume.go`](../../internal/cli/run/herdrresume.go) (pure
  `ValidHerdrSessionID` + `BuildHerdrResumeArgv`; effectful `O_NOFOLLOW` reader on
  `<workspace>/.yolo/herdr-resume/<sessionKey>`, background watcher started under `herdrPane` and
  stopped/cleaned up on `releaseHerdrAgent`, calling `herdr pane report-agent-session` on `PATH`
  bounded by `herdrTimeout`, never failing the launch). Missing, unreadable, symlinked, or invalid
  session ids report nothing.

#### Four panes after a reboot: the scenario and each answer

The scenario and options of [OQ-HR2](#OQ-HR2), as filed.

**Setup.** Matt has four herdr panes, each running `yolo -- claude` in the same repository: one
jail, four sessions. He reboots. herdr restores the layout: four panes, each a plain shell in
the repository, with nothing running. Today he types `yolo -- claude --resume` four times and
picks each conversation from Claude's list. It is a question because herdr would retype a
command for him if yolo reported one, but the conversation id lives inside the jail, and each
cheap variant has a cost.

- **A. Report nothing,** as today. *You see:* four shells, and you relaunch by hand.
- **B. Report the launch's own command,** `yolo -- claude`, with no id. *You see:* four agents
  start by themselves, 100 ms apart, in one jail. The panes look restored, but every
  conversation is new, and the old ones are reachable only through Claude's own resume picker.
- **C. Report `yolo -- claude --resume <id>`, built on the host**
  ([§4.4](#44-option-3-resume-after-a-herdr-restart)). *You see:* each pane comes back in its
  own conversation. The cost is a jail-to-host channel for the id, a resume template in each
  agent pack, and a per-session key. It depends on Option 2.

### 4.5 Option 4: git in herdr's worktrees

- **The idea.** When the workspace is a linked worktree whose main repository is outside it, the
  launch mounts that repository's git directory into the jail, at its host path, read-write, and
  says so at launch.
- **The rest of the mechanism:**
  - the macos-user profile gets a matching read-write allowance;
  - a path inside the credential boundary is refused by the same check that guards the workspace
    ([`workspacescope.go`](../../internal/paths/workspacescope.go)).
- **You see:** git works in a herdr worktree jail, and the launch prints one line naming the extra
  mount.
- **Cost: small to medium.** **Built 2026-12-02 ([HR-D12](#HR-D12)):**
  [`internal/paths/worktreegit.go`](../../internal/paths/worktreegit.go) (pure `ParseGitFileDir`,
  `ResolveWorktreeCommonDir`, `ContainerPathCollidesReserved`, and `DiscoverLinkedWorktreeGit`
  with `WritableSourceScopeBreach`), [`internal/cli/run/worktreegit.go`](../../internal/cli/run/worktreegit.go)
  (wired into `assemble.go`: mounts the outside common `.git` directory read-write, binds the
  worktree checkout at its host path beside `/workspace` whenever it does not collide with
  reserved container paths, discloses the mount at launch, and refuses credential-boundary paths
  with Option B's actionable warning naming `yolo host` or `$YOLO_DURABLE_DIR`), and
  [`internal/macosuser/seatbeltdeny.go`](../../internal/macosuser/seatbeltdeny.go) +
  [`internal/macosuser/runplan.go`](../../internal/macosuser/runplan.go) +
  [`internal/macosuser/orchestrator.go`](../../internal/macosuser/orchestrator.go) (Seatbelt
  `worktree-git-allow` read-write grant + ancestor metadata traversal and disclosure/refusal).
  Safehouse ships the same read-write common-directory grant
  ([`sandvault-safehouse-compat.md`](../design/sandvault-safehouse-compat.md#9-what-yolo-should-adopt-from-each-tool)). Rootless
  podman uid-mapping / `safe.directory` behavior remains to be verified on a real rootless host
  ([§6](#6-what-is-unmeasured) item 8).

**What a bind of the repository's `.git` does to git.** MEASURED on 2026-10-01
([§6](#6-what-is-unmeasured) item 8), with the rootful podman 5.8.7 nested in a jail, git 2.55.0
and the jail image `localhost/yolo-jail` (image ID `b617a1ad0710`). Every container was started
with `--read-only` and ran as uid 0. A scratch repository under `/tmp` was laid out the way
herdr leaves one: the linked worktree's `.git` file names `/home/u/code/repo/.git/worktrees/slug`,
and that directory's `gitdir` file names the checkout's host path,
`/home/u/.herdr/worktrees/repo/slug/.git`. The checkout was bound at `/workspace`, and the
repository's `.git` at its host path, in four ways. "Outside" below is the outer jail, standing
in for the host.

| The `.git` bind | `git status` | `git add` and `git commit` | `git worktree add` |
| :--- | :--- | :--- | :--- |
| read-write, as Option 4 has it | exit 0 | exit 0, and the commits are on the `slug` branch outside | exit 0 |
| read-only | exit 0, and silent with a stat-dirty index | exit 128, `--allow-empty` included: `fatal: Unable to create '/home/u/code/repo/.git/worktrees/slug/index.lock': Read-only file system` | exit 128 with `--detach`: `fatal: could not create directory of '/home/u/code/repo/.git/worktrees/wt3': Read-only file system`. Exit 255 with `-b`: `fatal: cannot lock ref 'refs/heads/wt2'` |
| read-only, with `worktrees/slug` read-write over it | exit 0 | `git add` exit 128: `error: unable to create temporary file: Read-only file system`, then `fatal: adding files failed`, so nothing is staged to commit. `git commit --allow-empty` exit 128: `fatal: failed to write commit object` | as read-only |
| read-write, with `config` and `hooks` read-only over it | exit 0 | exit 0 | exit 0 |

- **Only a writable `.git` commits.** The objects and refs live in the repository's `.git`
  itself, not in the worktree's own directory under it, `worktrees/slug`. So a read-only bind
  keeps `status` and `log` working and refuses every write. `git hash-object -w` failed the same
  way, exit 128 with `error: unable to create temporary file: Read-only file system`. MEASURED.
- **The jail sees its own checkout as prunable.** The `gitdir` file names the checkout's host
  path, and the jail mounts the checkout at `/workspace` instead. So `git worktree list --porcelain`
  marks it `prunable gitdir file points to non-existent location`. With the bind read-write:
  - `git worktree prune -v` printed
    `Removing worktrees/slug: gitdir file points to non-existent location`, exited 0, and the
    directory was gone outside the container too;
  - every git command after it failed with `fatal: not a git repository: (null)`, exit 128, and the
    `slug` branch survived;
  - `git gc` did the same once the worktree's `index` file was four months old, and failed mid-run
    with `fatal: not a git repository: '/home/u/code/repo/.git/worktrees/slug'` and
    `fatal: failed to run rerere`, exit 128. It kept the directory while the `index` was fresh,
    even with only `gitdir` aged.

  MEASURED. git's default grace period for that is three months
  ([`gc.adoc`](https://github.com/git/git/blob/v2.55.0/Documentation/config/gc.adoc#L107-L113),
  git 2.55.0). SOURCED.
- **This is not new with Option 4.** A jail started in the main checkout also lists the outside
  worktree as prunable, and `git worktree prune -n -v` names it for removal. MEASURED. So a jail in
  the main checkout can already delete `.git/worktrees/<name>`, the directory git keeps for each
  linked worktree, for every herdr worktree of that repository. Option 4 adds the same reach from
  a worktree jail, its own checkout included. INFERRED from the same listing.
- **Two things kept the checkout.** Binding it a second time, at its host path beside
  `/workspace`, cleared `prunable`, and `git worktree prune -v` then removed nothing. Locking it
  worked by the path git recorded, and not by the path the jail sees:
  `git worktree lock --reason probe /home/u/.herdr/worktrees/repo/slug` exited 0, and
  `prune -n -v` then named nothing. `git worktree lock slug` worked too. `git worktree lock /workspace`
  exited 128 with `fatal: '/workspace' is not a working tree`, and `git worktree lock .` the same.
  MEASURED. git accepts a unique trailing part of a worktree's recorded path as its name
  ([`git-worktree.adoc`](https://github.com/git/git/blob/v2.55.0/Documentation/git-worktree.adoc#L289-L295),
  git 2.55.0). herdr does not lock the worktrees it makes: its two `git worktree add` commands pass
  no `--lock`
  ([`worktree.rs`](https://github.com/herdrdev/herdr/blob/v0.9.3/src/worktree.rs#L239-L278)).
  SOURCED.
- **A worktree made in the jail stays registered outside it.** `git worktree add -b wt2 /tmp/wt2`
  registered `worktrees/wt2` with the `gitdir` `/tmp/wt2/.git`, a path in the container's own
  `/tmp`, which ended with the container. Outside, `git worktree list` marks it prunable and names
  its `wt2` branch. MEASURED.
- **A read-only `config` over a read-write `.git` lasts until the next write outside.** In the
  jail, `git config probe.key value` exited 4 with
  `error: could not write config file /home/u/code/repo/.git/config: Device or resource busy`, and
  writing `hooks/post-commit` failed with `Read-only file system`. Then one `git config` outside the
  container, which replaces the file by renaming a new one over it, removed the jail's `config`
  mount, and the jail's `/proc/self/mountinfo` no longer listed it. The jail's next
  `git config jail.key 1` exited 0, and the line was in the outside file. The `hooks` mount
  stayed. MEASURED, on Linux 7.2.7. The kernel refuses a rename onto a mountpoint of the caller's
  own mount namespace with `EBUSY`, and after a rename from any other namespace detaches every
  mount on the replaced file
  (`vfs_rename`'s [refusal](https://github.com/torvalds/linux/blob/v7.2/fs/namei.c#L6040-L6042)
  and [detach](https://github.com/torvalds/linux/blob/v7.2/fs/namei.c#L6079-L6086), Linux 7.2).
  SOURCED.
- **Ownership.** Everything git wrote was owned by uid 0 outside, the uid the container ran as and
  the uid that owned the scratch repository, so these runs could not exercise git's ownership
  check (`safe.directory`). git left the `gitdir` file as it was, read back after the first read-write and read-only
  runs. MEASURED. A rootless host maps uids differently and is unmeasured.

#### A herdr worktree jail: the scenario, each answer, and what was measured since the leaning

The scenario and options of [OQ-HR3](#OQ-HR3), as filed, then what was measured after its
leaning was written.

**Setup.** Matt presses herdr's worktree key in yolo-jail. herdr runs
`git worktree add ~/.herdr/worktrees/yolo-jail/<slug>` and opens a new herdr workspace there.
In its pane he runs `yolo -- claude`. The jail starts with that directory as `/workspace`, and
every git command inside fails with `fatal: not a git repository: (null)`
([§3.5](#35-herdrs-worktrees)). The checkout's `.git` file points at the main repository's
`.git` under `~/code`, which the jail never mounted. Any `git worktree add ../x` does the same;
herdr only makes it the everyday flow. It is a question because the fix widens what a jail can
write.

- **A. Mount the main repository's git directory at its host path, read-write, and disclose it**
  ([§4.5](#45-option-4-git-in-herdrs-worktrees)). *You see:* git works, and the launch prints
  one line naming the extra mount. The jail can then write that repository's refs, config and
  hooks. A jail started in the main checkout can already do exactly that, but this jail was
  started somewhere else. A path inside the credential boundary is refused.
- **B. Refuse, or warn, at launch.** *You see:* a message naming the fault and the ways round
  it (`yolo host`, or a worktree the agent makes inside the jail under `$YOLO_DURABLE_DIR`),
  instead of a git that fails later with `(null)`.
- **C. Leave it as it is.** *You see:* git fails inside the jail with
  `fatal: not a git repository: (null)`.

_Measured since the leaning_ (2026-10-01, rootful podman,
[§4.5](#45-option-4-git-in-herdrs-worktrees)). A's premise holds: with the `.git` bound
read-write at its host path, the worktree commits and the commits land where the host reads
them. A read-only bind is no middle way: `git status` works and every commit fails. Two things
A's text does not say yet:

- Inside the jail its own checkout shows as `prunable`. So a `git worktree prune`, or a `git gc`
  once the checkout's index is three months old, deletes `.git/worktrees/<name>`, the directory
  git keeps for the checkout, for the host too. A jail in the main checkout can already do that
  to every outside worktree.
- A narrower A, with a read-only `config` file bound over the read-write `.git`, holds only
  until the host's next `git config`.

[§4.5](#45-option-4-git-in-herdrs-worktrees) measured two guards against the first; [HR-D12](#HR-D12)
takes the second-bind guard (binding the checkout at its host path beside `/workspace` when it does
not collide with reserved container paths) rather than `git worktree lock`.

### 4.6 Option 5: a narrow herdr door for jailed agents

- **The idea.** A loophole (a host capability deliberately opened into a jail through a mediated
  channel, as [`loophole-system.md`](../reference/loophole-system.md) defines it). It would take
  the jail's requests on the host and forward only an allowlist to herdr for the jail's own pane,
  such as a toast or a label. It would refuse every method that starts or types into anything.
- **You see:** a jailed agent can raise a herdr toast, for example "done, look at pane 2". It
  cannot open panes.
- **Cost: medium, and it keeps growing.** The allowlist is the whole boundary, over an API that
  changes: it has already removed four public `pane.graphics.*` methods with no replacement
  ([§2.5](#25-the-socket-and-its-one-lock)).
- **Prior art that would make it cheap.** herdr's unmerged
  [herdr#2434](https://github.com/herdrdev/herdr/pull/2434) is a report-only listener: the five
  `pane.report_*` methods plus `ping`, everything else refused. If upstream ships a listener of
  that shape, the label half of this door, and self-reported agent state, would need no filter
  written by yolo. It does not include `notification.show`, so a toast would still need yolo's
  own filter. INFERRED.
- **Settled ([HR-D13](#HR-D13), designer decision 2026-12-02, reversible by the owner):** Option A
  — no herdr handle or orchestration door crosses into a jail ([HR-D2](#HR-D2) stands). Revisit
  only if in-jail multi-pane orchestration is explicitly requested, or if
  [`herdr-agent-integration.md#OQ-HR5`](../design/herdr-agent-integration.md#OQ-HR5) opens a narrow
  report-only state channel.

#### Starting three reviewers: the scenario and each answer

The scenario and options of [OQ-HR4](#OQ-HR4), as filed.

**Setup.** herdr ships an agent skill that teaches an agent to split panes, start sibling agents
and read their output. Matt's jailed Claude is asked to "start three reviewers in new panes".
Today it cannot: the jail has no herdr binary, no socket and no `HERDR_*` variables, and herdr's
skill stops at its first line. It is a question because herdr's socket has one lock, its file
mode. Whoever connects can split a host pane and type into it, so any door is a filter that
yolo would have to write and keep current
([§3.8](#38-the-socket-is-full-control-of-the-host)).

- **A. No.** No herdr handle crosses into a jail. *You see:* the skill refuses inside a jail.
  You drive herdr yourself, or run the orchestrating agent at `yolo host`.
- **B. A notify-and-label door** ([§4.6](#46-option-5-a-narrow-herdr-door-for-jailed-agents)).
  *You see:* a jailed agent can raise a herdr toast and label its own pane. It cannot open or
  type into panes. herdr's unmerged report-only listener
  ([herdr#2434](https://github.com/herdrdev/herdr/pull/2434)) is prior art: if upstream ships
  one, the label half would need no yolo filter.
- **C. An orchestration door** that can open new panes only to run `yolo -- <agent>` in the
  same workspace. *You see:* the skill's "start reviewers" flow works, and every reviewer is
  jailed. The cost is that yolo re-implements a filtered slice of an API that has already
  removed public methods with no replacement ([§2.5](#25-the-socket-and-its-one-lock)), and
  that filter is the whole security boundary.

### 4.7 Rejected

| Idea | Why not |
| :--- | :--- |
| Bind-mount herdr's socket, or `~/.config/herdr`, into the jail | Host code execution ([§3.8](#38-the-socket-is-full-control-of-the-host)) |
| Forward herdr's official hooks and socket into the jail so herdr sees a jailed Claude natively | Decisively, the socket crossing into the jail is host code execution ([§3.8](#38-the-socket-is-full-control-of-the-host)). Restore is wrong too: herdr would store a jailed session id under its own Claude source, and at the next restart type `claude --resume <id>` into a host shell. That resumes at the host notch whether or not wrappers are on, since with them `claude` is `yolo host -- claude`. It would most likely find no such conversation, because a jailed Claude's transcripts live in the workspace overlay (`<workspace>/.yolo/home/claude/…`, [`AGENTS.md`](../../AGENTS.md)), not in the host's `~/.claude/projects`. INFERRED from [`session-state.mdx`](https://github.com/herdrdev/herdr/blob/v0.9.3/docs/next/website/src/content/docs/session-state.mdx#L73-L115) |
| Deliver `yolo notify` pings through `herdr agent prompt` | The text arrives as if the user typed it, which [EW-P3](../design/agent-event-watchers.md#EW-P3) rules out, and [herdr#4647](https://github.com/herdrdev/herdr/issues/4647) shows a prompt can answer a picker ([HR-D4](#HR-D4)) |
| herdr inside the jail as the supported shape | Detaching ends the jail ([§3.7](#37-herdr-inside-the-jail-instead)) |
| A herdr plugin shipped by yolo, in the style of herdr-container-agents | It would rebuild the agent hint by reading host `/proc`, as unsandboxed plugin code, when the launcher can simply set the hint |
| yolo generating a host `claude` that launches the jail | `host_wrappers` already own the bare name on the host for `yolo host`. A second meaning would make `claude` mean two notches. The recipe of [§4.2](#42-option-1-a-recipe-with-no-yolo-code) stays the user's |

### 4.8 Implementation decisions

Each of these has one sensible answer, so none is asked.

| ID | Decision | Rests on |
| :--- | :--- | :--- |
| <a id="HR-D1"></a>HR-D1 | *Implementation decision.* **herdr runs on the host, and yolo runs in its panes.** herdr inside a jail works with `packages: ["herdr"]` and is documented, not built for | [§3.7](#37-herdr-inside-the-jail-instead), [JL-P2](../design/jail-lifetime-last-session-wins.md#JL-P2) |
| <a id="HR-D2"></a>HR-D2 | *Implementation decision.* **No herdr handle crosses into a jail**: no socket, no `HERDR_SOCKET_PATH`, `HERDR_BIN_PATH` or `HERDR_PANE_ID`, and no `~/.config/herdr`. True today. The one herdr artifact that does cross today is not a handle: the host `SessionStart` hook entry of [§3.6](#36-two-writers-on-one-agent-config-file), owned by [HR-D9](#HR-D9). Once Option 2 reads `HERDR_*`, a test pins that none reaches the container's argv. The user guide says that mounting `~/.config/herdr` exposes the socket | [§3.8](#38-the-socket-is-full-control-of-the-host) |
| <a id="HR-D3"></a>HR-D3 | *Implementation decision.* **The agent hint goes on the runtime client only.** It is never passed with `-e`, and never set on the launcher's own starting environment. Its value is the installing pack's declared `herdr_agent` (`packs/omp/pack.toml:21`, built 2026-11-26), else the command's base name, and herdr decides whether that is an agent | [§4.3](#43-option-2-the-launcher-tells-herdr-what-is-inside), [§8.5](#85-recommendation-and-the-smallest-first-slice) |
| <a id="HR-D4"></a>HR-D4 | *Implementation decision.* **`yolo notify` never delivers through `herdr agent prompt`.** herdr's notifications remain the human's signal, beside `yolo notify` | [EW-P3](../design/agent-event-watchers.md#EW-P3) |
| <a id="HR-D5"></a>HR-D5 | *Implementation decision.* **The kitty indicator stands down when `TERM_PROGRAM=herdr`,** and the herdr label takes its place | [§3.1](#31-a-container-jail) |
| <a id="HR-D6"></a>HR-D6 | *Implementation decision.* **The pane-close kill is [OQ-JL1](../design/jail-lifetime-last-session-wins.md#OQ-JL1)'s input, not a herdr-specific fix.** The evidence of [§3.4](#34-closing-a-pane-is-a-kill) is carried into that doc, and no herdr-only teardown path is built. What is carried: (1) podman forwards a pane close's HUP (MEASURED) and TERM (its default proxies every received signal) into the container, so under D the hold at pid 1 needs `--sig-proxy=false`, a detached start, or to ignore forwarded signals, and this holds for an ordinary window close too; (2) what survives a pane close is any process outside herdr's one-time process list: A's keeper, or a detached process the launcher spawns on the hangup, within about 500 ms (250 ms if SIGTERM ends the launcher). So B's successor, or a D-plus-successor hybrid, survives too. *Carried 2026-09-29, now `BUILT`:* that doc's [§3.1](../design/jail-lifetime-last-session-wins.md#31-what-a-pane-close-does-measured) holds the evidence, and [OQ-JL1](../design/jail-lifetime-last-session-wins.md#OQ-JL1) was directed to A's keeper, so the conditionals on D and B no longer apply. The keeper is now built with both halves: pid 1's runtime client runs with `--sig-proxy=false` (`assemble.go:430`) and the hold ignores SIGHUP ([JL-D15](../design/jail-lifetime-last-session-wins.md#JL-D15)), and the keeper is spawned with `setsid` ([§9.1](../design/jail-lifetime-last-session-wins.md#91-what-starts-it)) | [§3.4](#34-closing-a-pane-is-a-kill) |
| <a id="HR-D7"></a>HR-D7 | *Implementation decision.* **If yolo reports a resume command, the host builds it.** The jail supplies at most a session id, checked against a strict character set. herdr types whatever it stores into a host shell | [§2.4](#24-hooks-self-reports-and-resume-commands), MEASURED |
| <a id="HR-D8"></a>HR-D8 | *Implementation decision, revised 2026-10-01 from review.* **The pane label carries the `--agent` and `--applies-to-source` guards. The report and the label are sent only under a signal arm, and released when the session ends** ([when it registers](#when-it-registers-revised-2026-10-01)). The guards alone do not retire what a killed launcher leaves: the launcher's own report is what makes the pane's agent match, and herdr keeps that report until it is released or replaced, or the pane closes. **Scope:** the self-report satisfies the guard, so the label appears for any program a selected pack installs. A jail running bare `yolo`, `yolo -- bash` or any other command gets no herdr marker. The non-agent case is a follow-up, with one candidate: an unguarded label with `--ttl-ms`, refreshed by the launcher, so a killed launcher's label expires | [§4.3](#43-option-2-the-launcher-tells-herdr-what-is-inside) |
| <a id="HR-D9"></a>HR-D9 | *Implementation decision.* **herdr's host `SessionStart` hook reaching jail Claude is a follow-up for the claude pack's host-layer composition, not part of the herdr slice.** It crosses today through the `readsHost` settings layer, which folds host keys with no filter ([§3.6](#36-two-writers-on-one-agent-config-file)). First measure what the user sees ([§6](#6-what-is-unmeasured) item 5). Then either drop, and disclose, a host-layer hook command whose absolute host path does not exist in the jail, or accept the failing hook and document it. The choice covers every host hook, not only herdr's, so it belongs with the pack's composition rules | [§3.6](#36-two-writers-on-one-agent-config-file) |

### 4.9 Folded in: the terminal-multiplexer design

A second design, `terminal-multiplexer-integration.md` (its questions [OQ-TM1](#OQ-TM1) to [OQ-TM4](#OQ-TM4), anchored in the table below), was written on
2026-09-30 on a branch that started before this doc landed. It shipped with the first version of
the registration above. Its useful parts are recorded here, and the doc itself is not carried, so
there is one place for herdr questions.

**Other multiplexers.** Both of these are read from code and docs, and neither was run:

- **mato** decides a tab is active from output recency alone and has no API.
- **cmux** reads terminal notification escapes (OSC 9, 99 and 777). Its socket can also send input
  and read screens, so it must never be relayed, for the reason [§3.8](#38-the-socket-is-full-control-of-the-host)
  gives for herdr's.

On Linux the TTY proxy copies output bytes unchanged
([`ttyproxy.go`](../../internal/ttyproxy/ttyproxy.go)), and elsewhere the runtime writes to the
launcher's own stdout. So both should work with a jail as they are. herdr is the only one with a
registration API, so no general multiplexer abstraction is built.

**Its jail-side pack, and where each part belongs here.** It proposed an opt-in `herdr` pack with
four parts: hook entries in each agent's generated config, a `yolo internal herdr-hook` client
inside the jail, a loophole forwarding herdr's report calls for the launching pane, and resume.

| Its question | What it asked | Where it belongs here |
| :--- | :--- | :--- |
| <a id="OQ-TM1"></a>[OQ-TM1](#OQ-TM1) | Build the jail side now, or wait | [OQ-HR2](#OQ-HR2) and [OQ-HR4](#OQ-HR4). Its leaning, wait, matches theirs |
| <a id="OQ-TM2"></a>[OQ-TM2](#OQ-TM2) | What a resume command reported from a jail becomes | [OQ-HR2](#OQ-HR2) C, **under [HR-D7](#HR-D7)**. See the correction below |
| <a id="OQ-TM3"></a>[OQ-TM3](#OQ-TM3) | What the loophole forwards | [OQ-HR4](#OQ-HR4) B. Its report-only allowlist is the same as herdr#2434's listener |
| <a id="OQ-TM4"></a>[OQ-TM4](#OQ-TM4) | Where per-agent hook entries live | [HR-D9](#HR-D9), and the deliverer question in [`agent-event-watchers.md`](../design/agent-event-watchers.md). Its leaning, entries in each agent's pack, agrees with that doc |

> [!WARNING]
> **Its resume design broke [HR-D7](#HR-D7), and it is corrected here.** It had the in-jail
> `herdr-hook` client rewrite the resume command to `yolo -- <agent> --resume <id>` *"before it
> leaves the jail"*, then forward it through the loophole. herdr types a stored resume command into
> a host shell at its next restart. That was MEASURED with an `sh -c` command
> ([§2.4](#24-hooks-self-reports-and-resume-commands)). So a resume command built inside the jail
> is a way for the jail to run host commands, whatever rewrite the jail claims to have done. Under
> HR-D7 the jail supplies a session id at most. The host checks it against a strict character set
> and builds the command from the agent pack's resume template
> ([§4.4](#44-option-3-resume-after-a-herdr-restart)). A loophole that forwards
> `report_agent_session` from a jail must refuse any resume command the jail supplies.

Two of its claims are corrected by this doc's evidence:

- *"herdr's own hook integrations cannot close the gap: `herdr integration install claude` writes
  the HOST's `~/.claude`, which the jail never reads."* Jail Claude does read host keys: the
  `SessionStart` entry crosses through the unfiltered `readsHost` settings layer
  ([§3.6](#36-two-writers-on-one-agent-config-file), [HR-D9](#HR-D9)). The conclusion still holds:
  the hook exits without `HERDR_*` and reports nothing.
- *"herdr's full command set was not checked."* It was. [§3.8](#38-the-socket-is-full-control-of-the-host)
  lists four ways to run host commands through the socket.

---

## 5. Open questions

None. [OQ-HR1](#7-decision-ledger) (2026-10-01) and [HR-D10](#HR-D10) (2026-11-26) are owner
rulings; [OQ-HR2](#OQ-HR2) ([HR-D11](#HR-D11)), [OQ-HR3](#OQ-HR3) ([HR-D12](#HR-D12)), and
[OQ-HR4](#OQ-HR4) ([HR-D13](#HR-D13)) are settled in the [Decision Ledger](#7-decision-ledger) as
designer decisions from 2026-12-02 that the owner may overturn. [OQ-HR5](#OQ-HR5)–[OQ-HR7](#OQ-HR7)
moved to [`herdr-agent-integration.md`](../design/herdr-agent-integration.md), and
[OQ-HR8](#OQ-HR8) was closed by owner ruling [HR-D10](#HR-D10).

---

## 6. What is unmeasured

1. **A real `yolo -- claude` in a host herdr pane.** One run on herdr 0.7.5 showed the status.
   A label probe on 0.9.3 showed on a split pane's border, which is the only place herdr draws it
   ([first real run](#built-2026-09-30)). Still owed on a real host:
   - whether the hint on the runtime client alone makes herdr pick Claude's manifest (that run
     also self-reported, so it cannot tell);
   - how long the idle window lasts during boot;
   - what the screen rules make of Claude under `--dangerously-skip-permissions`;
   - the label from a real jail launch, rather than a probe, and that it clears at exit.
2. **Rootless podman.** Whether herdr can read `HERDR_AGENT` from a rootless podman process that
   has re-entered its user namespace, and whether host `/proc` shows a jailed agent's process
   group at all. A nested jail runs rootful and cannot show either. Only a real rootless host can.
3. **The launcher under herdr's pane-close sequence.** Which teardown steps ran, whether the
   container stopped, and whether podman's forwarded hangup or the launcher's `podman stop` ended
   it, measured on a real host with a real jail. The forwarding itself was MEASURED on a probe
   container; the rest of [§3.4](#34-closing-a-pane-is-a-kill) is inferred from the order.
4. **macOS.** On macos-user: whether herdr can identify an agent that runs as another account,
   whether it can read a hint on the launcher, and whether macOS's `sudo` moves the agent to a
   terminal of its own. On the podman machine and Apple Container: whether a hint on the runtime
   client works.
5. **herdr's host hook inside jail Claude.** What the failing `SessionStart` hook of
   [§3.6](#36-two-writers-on-one-agent-config-file) looks like to the user.
6. **The kitty misfire.** Whether [§3.1](#31-a-container-jail)'s kitty indicator really retitles
   the kitty tab that holds herdr.
7. **Resume through yolo, end to end.** The measured resume ran `sh` and `sleep`, not `yolo`. A
   restore that runs `yolo -- claude --resume <id>` in several panes of one jail, 100 ms apart, has
   not been tried.
8. **Option 4's mount, on a rootless host.** Both halves were MEASURED on 2026-10-01 with the
   rootful podman 5.8.7 nested in a jail (`podman info` reports `rootless: false`). The mount
   half: a scratch repository's `.git` was bound read-write at `/home/u/code/repo/.git` into a
   `--read-only` container of the jail image, beside its linked worktree bound at `/workspace`,
   whose `.git` file named `/home/u/code/repo/.git/worktrees/slug`. Podman created `/home/u` and
   the path below it in the read-only root, and the bound directory listed in full. The commit
   half, and what a read-only bind does instead, is
   [§4.5](#45-option-4-git-in-herdrs-worktrees)'s table and the list below it. A rootless host is
   still open. Its uid mapping decides who owns what git writes into that directory, and whether
   git's ownership check then accepts the directory at all. INFERRED.
9. **herdr's own docs lag its code.** The resume page says 0.10.0. At the v0.9.3 tag,
   `docs/versions/manifest.json` still says the current version is 0.9.1. So the live `herdr.dev`
   pages may lag the `docs/next` tree read here.
10. **Third-party claims.** Claims in READMEs and news posts, such as marketplace size and "native
    support" lists, were not checked beyond what herdr's source shows.

---

## 7. Decision Ledger

| ID | Ruling / Decision | Date | Settled in |
| :--- | :--- | :--- | :--- |
| **OQ-HR1** | **A: yolo's herdr knowledge lives in core, beside the tmux and kitty indicators.** The maintainer ruled it in their own words: *"I definitely want PR49 in core. haven't read the doc yet, but you can take that as ruled and let's get this PR in."* PR #49 is that build ([built note](#built-2026-09-30)). B, a shipped `herdr` pack, needed a contribution kind that runs host commands and sets environment on the runtime client, and herdr would have been its only user. C, documentation only, gave no label and no status before a shell function was added. Neither was taken. [§4.3](#43-option-2-the-launcher-tells-herdr-what-is-inside) said A would also settle a point no other ruling covers, for the herdr arm: a jail launch may decide from its launcher's `HERDR_ENV` and `HERDR_PANE_ID`, and run a host program. As built, that program is the `herdr` on `PATH`, never the ambient `HERDR_BIN_PATH` | 2026-10-01 | [§4.3](#43-option-2-the-launcher-tells-herdr-what-is-inside) |
| <a id="HR-D10"></a>**HR-D10** | **herdr's agent integration must work with host management on, so yolo cannot take it by importing what herdr's installer writes into the host's agent config.** The maintainer, 2026-11-26: *"this herdr stuff also needs to work with host management on, so can't just import from the host locations that herdr writes. we need to sidestep that somehow."* Under `host_management = "own"` yolo owns those files, so herdr's own installer is a second writer on them ([§3.6](#36-two-writers-on-one-agent-config-file)). Every option in [§8.4](#84-options-ranked) that relies on herdr's installer having written the host files, or on a host import carrying them, is out. yolo must deliver whatever herdr integration it keeps itself, the same way on every notch (jail, macos-user, host). The same day the maintainer added: *"I want to explore everything we can do ourselves without involving upstream"*, so no design may depend on a herdr change or request, and [OQ-HR8](#OQ-HR8)'s upstream asks are not pursued | 2026-11-26 | [§8.4](#84-options-ranked) |
| <a id="HR-D11"></a><a id="OQ-HR2"></a>**HR-D11 ([OQ-HR2](#OQ-HR2))** | *Designer decision (2026-12-02, reversible by the owner).* **Option C — report `yolo <flags> -- <program> <resume-args> <id>`, built on the host per [HR-D7](#HR-D7)**, as the next slice after Option 2 (which is now built), keeping **A** (report nothing) until built. Each agent pack declares its resume template so core names no agent; the jail writes at most a session id to a per-session file read without following symlinks and validated against a strict character set on the host, and missing/invalid ids report nothing without failing the launch. Rejected alternative: **B** (reporting bare `yolo -- <agent>` with no id looks restored while silently losing every conversation, worse than an honest empty shell) | 2026-12-02 | [§4.4](#44-option-3-resume-after-a-herdr-restart) |
| <a id="HR-D12"></a><a id="OQ-HR3"></a>**HR-D12 ([OQ-HR3](#OQ-HR3))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A with the second-bind guard — mount a linked worktree's outside common `.git` directory read-write at its host path and disclose it at launch, and bind the worktree checkout read-write at its host path beside `/workspace` whenever that path does not collide with reserved container paths.** Measured ([§4.5](#45-option-4-git-in-herdrs-worktrees)): only a read-write `.git` bind commits, and binding the checkout at its host path clears `prunable` against `git worktree prune` without mutating host git lock files or interfering with `herdr worktree remove`. If the common `.git` directory breaches the credential boundary (`paths.WritableSourceScopeBreach`), refuse the extra mount and fall back to **B**'s actionable warning (`yolo host`, or a worktree under `$YOLO_DURABLE_DIR`). macos-user gets the matching Seatbelt read-write allowance (its checkout is already at its host path). Rejected alternatives: **B** alone (leaves herdr's headline worktree flow broken in every container jail), **C** (silent `(null)` git failures), read-only `.git` (refuses every commit), and `git worktree lock` (mutates host git state and outlives a killed launcher) | 2026-12-02 | [§4.5](#45-option-4-git-in-herdrs-worktrees) |
| <a id="HR-D13"></a><a id="OQ-HR4"></a>**HR-D13 ([OQ-HR4](#OQ-HR4))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — no herdr handle or orchestration door crosses into a jail** ([HR-D2](#HR-D2) stands). Revisit only if in-jail multi-pane orchestration is explicitly requested, or if [`herdr-agent-integration.md#OQ-HR5`](../design/herdr-agent-integration.md#OQ-HR5) opens a narrow report-only state channel. Rejected alternatives: **B** (duplicates `yolo notify` and herdr's own status notifications; the narrower state-only case is tracked in [`herdr-agent-integration.md#OQ-HR5`](../design/herdr-agent-integration.md#OQ-HR5)) and **C** (puts a yolo-maintained filter over a changing socket API as the security boundary, with no upstream listener under [HR-D10](#HR-D10)) | 2026-12-02 | [§4.6](#46-option-5-a-narrow-herdr-door-for-jailed-agents) |

---

## 8. herdr's agent extensions, and how a jail could carry them

> **Designed in full, 2026-11-26:** [`herdr-agent-integration.md`](../design/herdr-agent-integration.md) designs how yolo delivers these integrations itself, and now owns [OQ-HR5](#OQ-HR5) to [OQ-HR7](#OQ-HR7).

Added 2026-11-26. The ask: *"explore integrating better with herdr. herdr wants to install
extensions to each agent and seems like we could give some help here. I want as seamless as
possible."* herdr evidence in this section was read from `herdr.dev/docs` (integrations, socket API,
agents; docs version 0.9.5, the latest release, 2026-10-14) and from herdr's source at tag `v0.9.5`
(the Claude hook script, the pi extension, `detect/mod.rs`). yolo evidence was read at
`a91ddedea`. herdr was not installed or run, so every herdr behavior here is SOURCED and every
statement about what yolo plus herdr does together is INFERRED unless marked MEASURED.

> **In short.** herdr's per-agent installs are of two kinds. For pi, opencode and omp the
> installed extension reports the agent's live state and replaces screen reading. For claude,
> codex, copilot and agy the installed hook reports only a session id, and herdr keeps reading the
> screen. In a jail, none of them can reach herdr, because they talk straight to a Unix socket
> named by `HERDR_SOCKET_PATH`, and no `HERDR_*` variable crosses
> ([§3.8](#38-the-socket-is-full-control-of-the-host) is why). Delivering herdr's files alone would
> change nothing, and for the four hook agents it would do harm, because the session id feeds
> herdr's restore, which types a host command. The help worth giving is, in order: fix the
> host-side identity yolo already sends, close the one leak that exists, report resume from the
> host, and only then consider a report-only relay for the three agents whose state it would
> change.

### 8.1 What herdr installs, and what happens to it, per agent yolo ships

`herdr integration install <name>` writes into the agent's own config directory, which must exist
already (except mastracode), atomically, and `herdr integration status` lists versions. The
settings screen can install "recommended integrations for agents found on your `PATH`"
([integrations](https://herdr.dev/docs/integrations/)). SOURCED.

"Reports" below is what the installed file sends. "Host" is the agent run bare, or through
`yolo host`. "Jail" is `yolo -- <agent>` in a container jail.

| yolo pack (program) | herdr integration, files, config key | What it reports; state authority | Host | Jail |
| :--- | :--- | :--- | :--- | :--- |
| `claude` (`claude`) | `~/.claude/hooks/herdr-agent-state.sh`, and a `SessionStart` hook in `settings.json`, matching only the sources `startup`, `resume`, `clear`, `compact` and `fork`. Honors `CLAUDE_CONFIG_DIR` | The session id only. State is read from the screen | Works. Under `host_management = "own"` herdr's edit is captured and re-applied (INFERRED from [`config-ref`](../../internal/cli/config_ref.txt), line 1381) | **Leaks, then does nothing.** The hook entry reaches the jail through the settings layer's host read ([`packs/claude/pack.toml:146`](../../packs/claude/pack.toml), `readsHost = true`), and no pack declares a `hooks` key (`rg -i hooks packs/claude` finds nothing). The script path is the host's and `HERDR_ENV` is unset, so the hook cannot report ([§3.6](#36-two-writers-on-one-agent-config-file)) |
| `codex` (`codex`) | `herdr-agent-state.sh` under `CODEX_HOME`, entries in `hooks.json`, and `[features] hooks = true` in `config.toml` | Session id; state from the screen | Works | **Silently lost.** The codex config surface has no host layer ([`packs/codex/pack.toml:92`](../../packs/codex/pack.toml)), so neither file is read |
| `copilot` (`copilot`) | `hooks/herdr-agent-state.sh` and a `SessionStart` entry in `settings.json`, under `COPILOT_HOME` | Session id; screen | Works | **Silently lost.** The settings surface is `rmw` with no host layer ([`packs/copilot/pack.toml:77-80`](../../packs/copilot/pack.toml)) |
| `pi` (`pi`) | `~/.pi/agent/extensions/herdr-agent-state.ts`, or under `PI_CODING_AGENT_DIR`. One file, no config key | **Live state** (`working`, `blocked`, `idle`) and the session reference, over the socket directly. herdr then ignores the screen for the pane. The extension exits unless `HERDR_ENV=1` and both other variables are set | Works under bare `pi`. Under `yolo host -- pi` the launch sets `PI_CODING_AGENT_DIR` to a per-launch session home that links everything else to the real directory ([`hostsessionhome.go:6`](../../internal/cli/hostsessionhome.go)), so the file is probably reached (INFERRED, unmeasured) | **Silently lost.** The extension is an auto-discovered file, not a settings key, so the host read of `~/.pi/agent/settings.json` ([`packs/pi/pack.toml:206`](../../packs/pi/pack.toml)) does not carry it, and the jail's `~/.pi` is workspace state |
| `omp` (`oh-omp`) | `~/.omp/agent/extensions/herdr-omp-agent-state.ts`, resolved from `PI_CODING_AGENT_DIR`, else `$PI_CONFIG_DIR/agent`, else `~/.omp/agent`. Refuses if omp and pi resolve to one directory | Live state, label `omp`, session identity | **Probably written where yolo's omp never reads it.** yolo's omp home is `~/.oh-omp/agent`, selected by `PI_CODING_AGENT_DIR` ([`packs/omp/pack.toml:9`](../../packs/omp/pack.toml)); a bare `herdr integration install omp` writes `~/.omp/agent` (INFERRED) | **Silently lost**, for the pi reason |
| `opencode` (`opencode`) | `~/.config/opencode/plugins/herdr-agent-state.js`, `herdr-tui-session.js`, `herdr-opencode/tui.js`, registered in `tui.jsonc` (V1) or `cli.json` (V2) | Live state through a pane-local TUI plugin | Works. yolo's `tui` surface also writes a `plugin` array into `tui.jsonc` ([`packs/opencode/pack.toml:290`](../../packs/opencode/pack.toml)), so under `own` the two writers meet on that key. Unmeasured | **Silently lost**, and the jail's own `tui.jsonc` carries only yolo's footer plugin |
| `agy` (`agy`) | `~/.gemini/config/hooks/herdr-agent-state.sh` and a Herdr-owned `herdr` block in `hooks.json`, honoring `ANTIGRAVITY_CLI_CONFIG_DIR` | Session only, from the `PreInvocation` hook; screen state | Works. yolo writes skills and `AGENTS.md` beside it ([`packs/agy/pack.toml:19,29`](../../packs/agy/pack.toml)), not `hooks.json` | **Silently lost** |
| `muse-code` (`muse`) | None. herdr's agents page lists Muse Code as supported by the agent itself, with nothing to install | n/a | n/a | n/a. The hint name `muse` is one herdr recognizes (`lookup_agent`) |
| `kilo` | herdr has a kilo integration, but yolo's `kilo` pack installs no CLI (no `[[program]]` in [`packs/kilo/pack.toml`](../../packs/kilo/pack.toml)) | n/a | n/a | n/a |

SOURCED: herdr's per-agent rows from [integrations](https://herdr.dev/docs/integrations/) and, for
the Claude hook and pi extension behavior, the files at
[`claude/herdr-agent-state.sh`](https://github.com/herdrdev/herdr/blob/v0.9.5/src/integration/assets/claude/herdr-agent-state.sh)
and [`pi/herdr-agent-state.ts`](https://github.com/herdrdev/herdr/blob/v0.9.5/src/integration/assets/pi/herdr-agent-state.ts).
Authoritative state comes only from pi, omp, kimi, opencode, kilo and mastracode
([integrations, "How Herdr uses integrations"](https://herdr.dev/docs/integrations/)); the others
leave state to screen detection.

**A second, smaller finding (fixed 2026-11-26): the identity yolo sent could be wrong for `oh-omp`.**
Originally the launcher set `HERDR_AGENT` and reported `--agent` as the base name of the command
([`herdragent.go:106`, `:115`, `:117`](../../internal/cli/run/herdragent.go)). herdr's `lookup_agent`
recognizes `omp` and no `oh-omp`, and recognizes `agy`, `muse` and `copilot`
([`detect/mod.rs`](https://github.com/herdrdev/herdr/blob/v0.9.5/src/detect/mod.rs)). On 2026-11-26
`[[program]]` gained `herdr_agent`, `packs/omp/pack.toml:21` set `herdr_agent = "omp"`, and the
launcher now reports the declared name else the base name ([§8.5](#85-recommendation-and-the-smallest-first-slice));
a real herdr must still confirm the pane is identified.

### 8.2 How the channel crosses the jail boundary today

- **What herdr gives a pane.** `HERDR_SOCKET_PATH`, `HERDR_ENV=1`, `HERDR_WORKSPACE_ID`,
  `HERDR_TAB_ID` and `HERDR_PANE_ID` are injected into every managed pane. `HERDR_BIN_PATH` is for
  plugin processes only. The default socket is `~/.config/herdr/herdr.sock`, and a named session's
  is `~/.config/herdr/sessions/<name>/herdr.sock`. The protocol is newline-delimited JSON over a
  Unix domain socket, and the page describes no authentication
  ([socket API](https://herdr.dev/docs/socket-api/)). SOURCED.
- **The extensions use the socket directly.** The Claude hook opens an `AF_UNIX` stream to
  `HERDR_SOCKET_PATH` from an embedded Python block with a 0.5 s timeout, and the pi extension uses
  `node:net`. Neither runs the `herdr` CLI. Each exits at once unless `HERDR_ENV=1`, the socket
  path and the pane id are all set. SOURCED (the two files above).
- **Nothing of that crosses into a jail, by ruling.** `TERM_PROGRAM` is the only terminal variable
  the launcher forwards, and `HERDR_*` deliberately is not
  ([`termprogram.go:10-13`](../../internal/cli/run/termprogram.go); [HR-D2](#HR-D2)). MEASURED on
  2026-11-26: the jail this research ran in was started from a herdr pane, and its environment has
  `TERM_PROGRAM=herdr` and no `HERDR_*` variable.
- **What does cross is host-side.** The launcher itself runs `herdr pane report-agent` and
  `report-metadata` from the host ([`herdragent.go`](../../internal/cli/run/herdragent.go)),
  `HERDR_AGENT` rides only the runtime client's environment, and (since 2026-12-02,
  [HR-D11](#HR-D11)) `herdrresume.go` reports host-built resume commands via
  `herdr pane report-agent-session` when a jailed agent writes a validated session id. That is a
  working host-side identity, label, and resume channel; it carries no agent-originated state
  reports.
- **A Unix socket could not cross on every backend anyway.** On macOS with podman or Apple
  Container a socket's inode crosses a virtiofs share but the connection does not
  ([`loophole-transport.md:56`](../reference/loophole-transport.md)). yolo's answer is
  `loopback-tls`, a TCP hop to `127.0.0.1` that a daemon sits behind. macos-user starts the agent
  under `env -i` with a closed variable list ([§3.2](#32-macos-user)), and the sandbox account
  could not open a `0600` socket the user owns.

So today: **identity and label work, agent-to-herdr reporting is unreachable, and the extensions
are inert in a jail.** Nothing herdr installs is refused loudly. The one artifact that arrives,
the Claude hook entry, arrives without its script.

### 8.3 What the extensions would add, and what they would break

- **pi, omp and opencode: real value, modest.** herdr prefers their reports to the screen, so
  `working`, `blocked` and `idle` would be exact instead of inferred from the screen. The hint
  already gives these agents screen reading, and herdr has screen manifests for pi and opencode
  ([§2.3](#23-how-herdr-finds-an-agent-and-reads-its-state)); how much the extension adds in a
  real pane is unmeasured.
- **claude, codex, copilot and agy: no state value, and a hazard.** Their hooks report only a
  session id. The reader of that id is herdr's restore: it stores a resume command and types it
  into the pane's shell after a herdr restart. herdr's own resume for Claude is
  `claude --resume <id>`, which would run a host `claude`, not the jail's, and the id names a
  conversation the host never saw ([§4.7](#47-rejected), [HR-D7](#HR-D7)). So the right help for
  these four is host-built resume ([OQ-HR2](#OQ-HR2), C), and not delivering herdr's hooks.
- **The seamless user path already exists on the host side.** The user runs
  `herdr integration install <agent>` once on the host. Everything that follows should need no
  second step. That is the bar for the options below.

### 8.4 Options, ranked

Ranked by value over cost and risk. The first two do not depend on a ruling about a channel.

**1. Make the host-side half right. Small, low risk.** Four changes, each independent:

- *A pack-declared herdr agent name.* A program declares the name herdr knows it by (`omp` for
  `oh-omp`), and the launcher uses it for `HERDR_AGENT` and `--agent` where it has one. Core names
  no agent, and the fallback stays the base name. Confirm first on a real herdr that `oh-omp` is
  unrecognized.
- *The Claude hook leak ([HR-D9](#HR-D9)).* Today's remedy is the user's
  `host_import_exclusions = { "claude/settings" = ["/hooks"] }`
  ([`config-ref`, lines 1241 to 1245](../../internal/cli/config_ref.txt)), which only works while
  `host_management` is unset or `"none"`, and drops every host hook, not herdr's alone. The durable
  fix is the composition rule HR-D9 already names: drop, and disclose, a host-layer hook whose
  command path does not exist in the jail.
- *Resume from the host* ([OQ-HR2](#OQ-HR2) C), for the four hook agents and also for pi and
  opencode. Built on the host, per HR-D7.
- *Measure* the unmeasured items that decide the rest: items 1 and 5 of
  [§6](#6-what-is-unmeasured), plus the `oh-omp` identity, on a real host with a real herdr pane.

**2. Ask upstream, in parallel. Free, slow.** herdr takes no unsolicited pull requests (the bot
that closed [herdr#2434](https://github.com/herdrdev/herdr/pull/2434) said so), so these are
issues:

- a documented report-only transport for a sandboxed agent. herdr#2434 was exactly that for SSH
  panes (an opt-in `[remote] agent_reporting`, five report methods plus `ping`, a reverse socket
  forward). The YC post already names *"a sandbox for risky code and ephemeral agents"* as a machine
  to connect ([§2.1](#21-the-project)). If upstream owns the listener, the relay of option 3 needs
  no yolo-written filter;
- an `omp` alias for `oh-omp`, or a documented hint value for it;
- a way to print an integration's files without a live config directory, such as
  `herdr integration export <agent> --dir <path>`, so a launch can mirror the exact, versioned
  bytes instead of copying them;
- a "containers and sandboxes" paragraph on the integrations page that says the hooks need
  `HERDR_SOCKET_PATH`.

**3. A report-only relay, for pi, opencode and omp. Large, medium risk, needs a ruling.** The
shape, with every part a pack's or an existing mechanism:

- *Channel.* A loophole contributed by a shipped `herdr` pack. Host side, a
  `yolo internal daemon herdr-relay` behind `loopback-tls`. Jail side, a small in-jail daemon,
  `yolo-jaild herdr-relay`, that listens on a Unix socket inside the jail and forwards to the host
  daemon. That lets herdr's own, unmodified extension connect to `HERDR_SOCKET_PATH`, with no
  generated client ([`AGENTS.md`](../../AGENTS.md); wire-bridge is the precedent for an in-jail
  service a pack declares).
- *Filter.* The host daemon allows `pane.report_agent`, `pane.report_agent_session`, a title-only
  `pane.report_metadata` and `ping`. It overwrites `pane_id` with the launching pane's, drops
  `resume_argv` (HR-D7), pins the agent to the launch's, and refuses everything else, so no pane
  can be split and nothing typed ([§3.8](#38-the-socket-is-full-control-of-the-host)).
- *Env.* The jail would get `HERDR_ENV=1`, `HERDR_SOCKET_PATH=<the in-jail socket>` and a
  `HERDR_PANE_ID` the relay ignores. That amends [HR-D2](#HR-D2) and answers
  [OQ-HR4](#OQ-HR4) B, so it is the owner's ruling ([OQ-HR5](#OQ-HR5)). The values cannot be a
  plain pack `env` contribution, which is literal and ungated
  ([`pack-system.md`, `env`](../reference/pack-system.md)); they are delivered only where the
  relay is served, as a `served_by` contribution already is.
- *Delivery of the extension bytes.* Either mirror the host-installed file with the user's
  source-bearing `host_files` entry (user scope only, version-matched, no copy in the repository),
  or ask upstream for the export of option 2. Vendoring herdr's asset into the pack would drift
  from herdr's integration version.
- *Gating.* `requires.command_on_path = "herdr"` on the loophole
  ([`keys.go:286`](../../internal/loopholedecl/keys.go)), plus the launcher's existing pane check
  ([`herdragent.go:98-101`](../../internal/cli/run/herdragent.go)). Outside a herdr pane the relay
  has no pane to pin and refuses.
- *Cost and what cannot be checked here.* A new loophole, a new in-jail daemon, tests, and docs.
  A nested jail is structurally blind to reachability ([`AGENTS.md`](../../AGENTS.md), Testing), so
  only a real rootless host with herdr settles it, and macos-user would need its own path.
- *Risk.* The filter is the whole boundary over an API that changes
  ([§4.6](#46-option-5-a-narrow-herdr-door-for-jailed-agents)), and a jail can falsify its own
  pane's state (display-only, but it could hide a `blocked` notification). herdr's authority rules
  were not measured for a second source on one pane.

**4. Auto-select the pack when launched inside herdr. Small once option 3 exists, and a rule
change.** [`AGENTS.md`](../../AGENTS.md) allows one `selected_by_default` pack, `cgroup-delegate`,
because it can only limit a jail. A relay widens what a jail can reach, so it does not qualify.
[OQ-HR1](#7-decision-ledger) already lets core read `HERDR_ENV` on the host, but that decision opens nothing into the
jail. What squares with "nothing is active by default": the user runs `yolo pack add herdr` once,
the launch banner discloses it as it does every pack, and detection only decides whether the
selected pack is live in a given launch. Auto-adding the pack would need an owner ruling to change
that rule ([OQ-HR6](#OQ-HR6)).

**Not recommended:** mounting `~/.config/herdr` or the socket (host code execution,
[§4.7](#47-rejected)); copying herdr's hooks for claude, codex, copilot and agy into the jail (the
hazard of [§8.3](#83-what-the-extensions-would-add-and-what-they-would-break)); herdr inside the
jail ([HR-D1](#HR-D1)).

### 8.5 Recommendation, and the smallest first slice

Do option 1 and option 2 now, and hold option 3 until a measurement says it is worth it.

**The smallest first slice** is the pack-declared herdr agent name (option 1, first bullet). It is
a few lines on `packdecl` and the launcher, it fixes a wrong identity for one shipped agent, it
tests on the existing `herdragent_test.go` seam, and it needs herdr only to confirm, not to build.
**Built, 2026-11-26:** a `[[program]]` may declare `herdr_agent`, `packs/omp` sets it to `omp`
(the only shipped program whose base name herdr does not recognize), and the launcher reports the
declared name, else the base name; a real herdr must still confirm the pane is identified.
Land it with the upstream issues drafted for the owner to file. The measurement and the host-built
resume follow as the second slice. The relay waits for two things: a real-herdr measurement that
exact state from pi or opencode beats the screen reading the hint already gives, and an answer on
[OQ-HR5](#OQ-HR5).

### 8.6 Questions for the owner

None remain open in this document:

| ID | Disposition |
| :--- | :--- |
| <a id="OQ-HR5"></a>**[OQ-HR5](#OQ-HR5)** | Moved to [`herdr-agent-integration.md#OQ-HR5`](../design/herdr-agent-integration.md#OQ-HR5) (may a jail's agent report its state to herdr?) |
| <a id="OQ-HR6"></a>**[OQ-HR6](#OQ-HR6)** | Moved to [`herdr-agent-integration.md#OQ-HR6`](../design/herdr-agent-integration.md#OQ-HR6) (how does a user turn the `herdr` pack on?) |
| <a id="OQ-HR7"></a>**[OQ-HR7](#OQ-HR7)** | Moved to [`herdr-agent-integration.md#OQ-HR7`](../design/herdr-agent-integration.md#OQ-HR7) (do claude, codex, copilot and agy get herdr's hook inside a jail?) |
| <a id="OQ-HR8"></a>**[OQ-HR8](#OQ-HR8)** | Closed / not pursued by owner ruling [HR-D10](#HR-D10) (2026-11-26: *"I want to explore everything we can do ourselves without involving upstream"*) |

### 8.7 Sources

- herdr docs: [integrations](https://herdr.dev/docs/integrations/), [socket API](https://herdr.dev/docs/socket-api/),
  [agents](https://herdr.dev/docs/agents/), [connecting machines](https://herdr.dev/docs/connecting-machines/).
- herdr source at `v0.9.5`:
  [`claude/herdr-agent-state.sh`](https://github.com/herdrdev/herdr/blob/v0.9.5/src/integration/assets/claude/herdr-agent-state.sh),
  [`pi/herdr-agent-state.ts`](https://github.com/herdrdev/herdr/blob/v0.9.5/src/integration/assets/pi/herdr-agent-state.ts),
  [`detect/mod.rs`](https://github.com/herdrdev/herdr/blob/v0.9.5/src/detect/mod.rs).
- [herdr#2434](https://github.com/herdrdev/herdr/pull/2434), closed unmerged 2026-08-06 by herdr's bot;
  [releases](https://github.com/herdrdev/herdr/releases) (v0.9.5, 2026-10-14, is the latest).
- yolo, at `a91ddedea`: [`herdragent.go`](../../internal/cli/run/herdragent.go),
  [`termprogram.go`](../../internal/cli/run/termprogram.go),
  [`hostsessionhome.go`](../../internal/cli/hostsessionhome.go),
  [`loophole-transport.md`](../reference/loophole-transport.md), `packs/*/pack.toml`.
