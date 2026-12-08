---
title: "Approvals in herdr — remote alerts, pane markers, and host-side answering"
status: accepted
stage: CURRENT
verified: 2026-12-08
verified_commit: 523d7d5b9
covers:
  - internal/cli/herdr.go
  - internal/cli/herdr_test.go
  - internal/cli/approvepick.go
  - internal/cli/approvepick_test.go
  - internal/cli/approve.go
  - internal/cli/dispatch.go
  - internal/cli/run/herdragent.go
  - internal/cli/run/herdragent_test.go
  - internal/brokerhook/brokerhook.go
  - internal/brokerstore/watch.go
tags: [herdr, approvals, broker, on_request, terminal, host, remote, notifications]
summary: "How yolo delivers approval alerts, pane markers, and host-side answering through herdr for an owner who is not at the host desktop: yolo herdr on-request raises a herdr notification and marks matching jail panes with a TTL-bounded token and state label, yolo herdr check verifies setup and rings a test alert, and yolo approve --pick provides a host-side terminal picker over yolo approve --watch --json."
---

# Approvals in herdr — remote alerts, pane markers, and host-side answering

**Status:** Verified 2026-12-08 against `523d7d5b9`. MEASURED: herdr's notification forwarding,
pane-escape drop, and metadata TTL behavior against herdr `v0.9.5` (commit `2ecf19a92`, Linux release
binary sha256 `14d9e8bc…`, run headless), and yolo's launcher tokens, notifier, exit-3 fallback
contract, and picker against stand-in `herdr` and store fixtures (`herdr_test.go`,
`approvepick_test.go`, `herdragent_test.go`). UNMEASURED: end-to-end human verification over a live
remote `herdr` session (`ssh` and `herdr --remote --remote-keybindings server`), tracked in
[Unverified with a live remote herdr](#unverified-with-a-live-remote-herdr).

An approval hook (`on_request`) runs on the host, so a desktop toast pops up on the host's screen
where an owner connected over SSH never sees it
([`approvals.md:241`](../../userguide/guides/approvals.md)). herdr knows where the owner's terminal
is and forwards notifications it raises itself — while dropping escape sequences a pane prints — so
yolo drives herdr's own surfaces from the host:

1. **The alert:** `yolo herdr on-request` raises one herdr notification, which herdr's attached
   client delivers to the owner's outer terminal or desktop.
2. **The marker:** `yolo herdr on-request` sets a TTL-bounded token (`yolo_req`) and state label on
   every herdr pane carrying the jail's `yolo_jail` token.
3. **The answer:** a herdr popup key runs `yolo approve` or `yolo approve --pick` on the host.

Every approval remains a human keystroke on the host. Nothing of herdr's crosses into a jail, no
change to herdr is required, and nothing a jail writes can raise this alert.

**Reads with:** [`herdr-integration.md`](herdr-integration.md) (launcher pane
registration; its [HR-D2](herdr-integration.md#HR-D2),
[HR-D4](herdr-integration.md#HR-D4),
[HR-D10](herdr-integration.md#HR-D10), and
[HR-D13](herdr-integration.md#HR-D13) rulings bind here),
[`approvals.md`](../../userguide/guides/approvals.md) (the user-facing approval surface),
[`boundary-broker.md`](../design/boundary-broker.md) (the request store and `on_request`),
[`linux-approval-notifier.md`](linux-approval-notifier.md) (the
desktop toast notifier this chains with).

| Part | Lives in |
| :--- | :--- |
| `yolo herdr on-request` and `yolo herdr check [--ring]` | `internal/cli/herdr.go` |
| Subcommand dispatch and help entry | `internal/cli/dispatch.go`, `internal/cli/subhelp.go` |
| `yolo approve --pick [--jail \| --pane]` | `internal/cli/approvepick.go` |
| `answers` field in `yolo approve --json` | `internal/brokerstore/watch.go`, `internal/cli/approve.go` |
| Launcher `yolo_jail` and `yolo_project` pane tokens | `internal/cli/run/herdragent.go` |
| Hook environment pane-identity strip | `internal/brokerhook/brokerhook.go` |

---

## Terms

- **Request.** One pending approval the host broker filed for a jail's `git push`, `gh` write, or
  other brokered source, with an id `r-…`, answered by `yolo approve`. A jail may have at most three
  pending at once ([`limits.go:40`](../../internal/brokerstore/limits.go)).
- **`on_request` hook.** The command user config names, run once per request as the user on the
  host. It has no terminal (output goes to a buffer,
  [`brokerhook.go:386`](../../internal/brokerhook/brokerhook.go)) and its stdin is the request JSON.
  yolo sends it `SIGINT` when the request stops waiting and `SIGKILL` two seconds later; on Linux
  the kernel sends `SIGKILL` outright if the broker dies
  ([`procattr_linux.go:9`](../../internal/brokerhook/procattr_linux.go)).
- **Jail id.** The 8-hex key a request carries as `YOLO_REQUEST_JAIL`: `paths.JailShortHash` of the
  container name, derived from the resolved workspace path on every backend, macos-user included.
- **Outer terminal** *(coined here)*. The terminal emulator the owner is actually looking at. Under
  herdr it is the one herdr's attached client draws into, which is not the pane's pty.
- **herdr client** and **delivery mode** *(herdr's)*. The client is the process that draws herdr
  into an outer terminal. It runs on the host when the owner runs `herdr` in an SSH session, and on
  the owner's own machine for `herdr --remote` and saved machines. The delivery mode is the client's
  `[ui.toast] delivery` setting: `off`, `herdr` (in-app toast), `terminal` (escape sequence to the
  outer terminal), or `system` (client machine's desktop notification service).
- **Pane token** and **state label** *(herdr's)*. Display-only values set on a pane with
  `herdr pane report-metadata`: `--token NAME=VALUE` renders in the sidebar as `$NAME`;
  `--state-label STATUS=TEXT` replaces herdr's state word.
- **Alert** *(coined here)*. The one message per request telling the owner a request is waiting. It
  is a doorbell naming the request and the command that answers it; it is never a button.
- **Marker** *(coined here)*. The token and state label on the pane that asked, visible until the
  request is answered or expires.
- **Picker** *(coined here)*. The interactive `yolo approve --pick`: a host-only terminal UI over
  pending requests that runs `yolo approve` for the chosen row. It is not a daemon and not a herdr
  pane.

---

## How herdr delivers notifications

### Measured behavior on herdr v0.9.5

herdr splits server (holding panes) and client (drawing them). The server decides *that* a
notification is due and sends it to every attached client; **the client decides how to deliver it**
from the client's own config
([`notification_policy.rs:207-246`](https://github.com/herdrdev/herdr/blob/v0.9.5/src/client/shell/notification_policy.rs#L207-L246)).
herdr documents `terminal` as "an outer-terminal notification that also works over SSH"
([`configuration.mdx:495`](https://github.com/herdrdev/herdr/blob/v0.9.5/docs/next/website/src/content/docs/configuration.mdx#L495)).

Measured with the `v0.9.5` Linux release binary (sha256 `14d9e8bc…`) headless in a scratch home,
with a client in a pty (`[ui.toast] delivery = "terminal"`) and the pty master read for every byte
written:

| Probe | Result |
| :--- | :--- |
| A pane's process prints `ESC ] 9 ;`, `ESC ] 777 ; notify`, `ESC ] 99 ;`, and `BEL` | **None reaches the client's output**, under `TERM` `xterm-ghostty`, `xterm-kitty`, `xterm-256color`, and `TERM_PROGRAM=iTerm.app`. The text never appears. |
| `herdr notification show "t" --body b` with `TERM=xterm-ghostty`, or `TERM_PROGRAM=iTerm.app` | The client writes `ESC ] 9 ; t: b ESC \` |
| The same with `TERM=xterm-kitty` | The client writes `ESC ] 99 ; i=1:d=0 ; t` and `ESC ] 99 ; i=1:p=body ; b` |
| The same with `TERM=xterm-256color` and no `TERM_PROGRAM` | **Nothing is written, and the API still answers `shown: true`** |
| The same with the client's `delivery = "off"` | Nothing is written; the API still answers `shown: true` |
| `notification show` with no client attached | `no_foreground_client`, or `disabled` when the server's own delivery is `off` |
| `pane report-agent … --state blocked` on a pane in a background tab, source `yolo-jail` | Pane state reads `blocked`; the client writes `ESC ] 9 ; claude needs attention: <workspace> · 1 · 1` |
| `--state unknown` afterwards | State returns to `unknown` |
| `report-metadata` with a token and `--state-label working=…` and `unknown=…`, `--ttl-ms 2500` | Both appear on the pane, and **both are gone after the TTL** |

Five consequences follow:

1. **A pane cannot ring the owner's terminal under herdr.** Pane bytes pass through herdr's terminal
   emulator, which installs callbacks for size, bell, working directory, clipboard write, colour
   scheme, and pty writes, and none for desktop notifications
   ([`lib.rs:925-961`](https://github.com/herdrdev/herdr/blob/v0.9.5/crates/ghostty-vt/src/lib.rs#L925-L961),
   [`:1151`](https://github.com/herdrdev/herdr/blob/v0.9.5/crates/ghostty-vt/src/lib.rs#L1151)). yolo
   therefore never writes notification escapes into a pane ([HA-D12](#HA-D12)).
2. **herdr emits two dialects**, chosen from the client's `TERM_PROGRAM`, `KITTY_WINDOW_ID`, and
   `TERM`: OSC 9 for Ghostty, iTerm2, and WezTerm; OSC 99 for kitty; nothing for any other terminal
   ([`terminal_notify.rs:11-56`](https://github.com/herdrdev/herdr/blob/v0.9.5/src/terminal_notify.rs#L11-L56)).
   SSH forwards `TERM` by default and `TERM_PROGRAM` only when both ends configure `SendEnv` /
   `AcceptEnv`, so a Ghostty, iTerm2, or WezTerm user whose `TERM` is `xterm-256color` gets nothing
   over plain SSH. `herdr --remote` runs the client on the owner's machine, where all three are
   detected.
3. **`shown: true` means herdr handed the message to a client, not that a human saw it.** The alert
   is therefore never the sole evidence of a pending request: the pane marker and `yolo approve` are.
4. **A `notification show` alert is never suppressed for the active tab.** Active-tab suppression
   applies only to notifications naming a pane's tab or workspace, and `notification show` names
   neither
   ([`notification_policy.rs:196`](https://github.com/herdrdev/herdr/blob/v0.9.5/src/client/shell/notification_policy.rs#L196),
   [`:295-312`](https://github.com/herdrdev/herdr/blob/v0.9.5/src/client/shell/notification_policy.rs#L295-L312)).
   An agent blocked inside a tool call does not show an approval screen, so the owner looking at that
   pane still needs the alert.
5. **herdr's in-app toast lasts five seconds**
   ([`notification_policy.rs:15-22`](https://github.com/herdrdev/herdr/blob/v0.9.5/src/client/shell/notification_policy.rs#L15-L22))
   and the API rate-limits alerts to one per second
   ([`api.rs:19`](https://github.com/herdrdev/herdr/blob/v0.9.5/src/app/api.rs#L19)). Because a
   request waits minutes, the marker — not the toast — provides durable visibility.

### Attach modes and where config lives

herdr's three attach modes differ in where `[ui.toast] delivery` and the popup keybinding live:

| The owner attaches by | The client runs on | Set `[ui.toast] delivery` in | `prefix+a` must be configured in |
| :--- | :--- | :--- | :--- |
| SSH to the host, then `herdr` | the host | the host's herdr config: `terminal` if the terminal is detected, else `herdr` | the host's config |
| `herdr --remote host` | the owner's machine | the owner's local config: `system` or `terminal` | the **host's** config, with `--remote-keybindings server`: "local custom command keybindings are not sent, because those commands would run on the remote host" ([`persistence-remote.mdx:59`](https://github.com/herdrdev/herdr/blob/v0.9.5/docs/next/website/src/content/docs/persistence-remote.mdx#L59)) |
| A saved machine in a local herdr | the owner's machine | the owner's local config | the host's config; the server's custom commands "still run there" ([`connecting-machines.mdx:112`](https://github.com/herdrdev/herdr/blob/v0.9.5/docs/next/website/src/content/docs/connecting-machines.mdx#L112)) |

yolo never writes herdr's config ([HA-D15](#HA-D15)); `yolo herdr check` prints the lines to add.

---

## Pane identity and the marker

### Exact jail-id match

A request's jail field is `paths.JailShortHash(sf.Container)`
([`approvalauthority.go:119`](../../internal/gitbroker/approvalauthority.go)), where `sf.Container`
is `runtime.FromWorkspace(workspace)` ([`run.go:181`](../../internal/cli/run/run.go)), written into
the broker scope file ([`brokeredscope.go`](../../internal/cli/run/brokeredscope.go)). An attach
computes the same name from the same workspace, so one jail id covers every session of a jail across
every backend, including `macos-user`.

### Launcher tokens (`yolo_jail`, `yolo_project`)

The launcher already labels its herdr pane under the signal arm
([`herdragent.go:130`](../../internal/cli/run/herdragent.go)), sending
`--source yolo-jail --agent <agent>` ([`herdragent.go:209`](../../internal/cli/run/herdragent.go)).
It adds two tokens to that `report-metadata` call ([HA-D1](#HA-D1)):

```text
herdr pane report-metadata <pane> --source yolo-jail --agent claude --applies-to-source yolo-jail \
  --title "🔒 JAIL yolo-jail" --token yolo_jail=<jail id> --token yolo_project=yolo-jail
```

- `yolo_jail` matches the request's `YOLO_REQUEST_JAIL` byte for byte. `yolo_project` carries the
  label's project name.
- Tokens are not guarded by `--agent`, so release clears them explicitly with `--clear-token` on the
  path that clears the title. A SIGKILLed launcher leaves display-only tokens that die with the pane.
- Finding a jail's panes runs `herdr pane list` (JSON) and filters client-side on
  `tokens.yolo_jail`. Zero matching panes is normal (for example, a jail launched outside herdr or
  as a bare shell where the launcher did not register the pane).

### Pane marker (`yolo_req` and state labels)

While a jail has pending requests, `yolo herdr on-request` marks each matching pane under a second
source (`yolo-approvals`) so the launcher's `yolo-jail` source stays untouched ([HA-D2](#HA-D2),
[HA-D3](#HA-D3)):

```text
herdr pane report-metadata <pane> --source yolo-approvals --applies-to-source yolo-jail \
  --token yolo_req=r-3f9a --state-label idle=… --state-label working=… --state-label blocked=… \
  --state-label done=… --state-label unknown=… --ttl-ms <ms until expiry> --seq <unix ms>
```

- **Token and label text.** `yolo_req` holds `r-3f9a` (or `r-3f9a +2` when two more requests are
  pending for the jail), and the state label is `awaiting approval r-3f9a` (or
  `awaiting approval r-3f9a +2`). The id shown is the oldest pending request for the jail.
- **All five states labelled.** Because an agent blocked in a tool call may read as `working`,
  `idle`, or `unknown` to herdr's screen rules, the display-only label rides on all five states
  (`idle`, `working`, `blocked`, `done`, `unknown`) and leaves with the marker.
- **TTL cleanup.** `--ttl-ms` is the remaining life until the latest expiry among the jail's pending
  requests (falling back to `YOLO_REQUEST_EXPIRES` when needed), clamped to `[1000, 86_400_000]` ms.
  If no pending request has remaining life `> 0`, the marker is cleared instead of passing a
  non-positive TTL. Because herdr removes both the token and all state labels when the TTL expires,
  a marker cannot outlive its request even if the broker and hook are SIGKILLed.
- **Source guard.** `--applies-to-source yolo-jail` retires the label with the launcher's report if
  a clear is lost.
- **Concurrent writers.** Every write recomputes the marker from the live store, and `--seq` (unix
  milliseconds) orders concurrent writers. herdr accepts sequenced token reports from at most 32
  distinct sources per pane; yolo uses two (`yolo-jail` and `yolo-approvals`).
- **Sidebar visibility.** Showing `$yolo_req` in the sidebar requires
  `rows = [["state_icon", "agent", "$yolo_req"]]` under `[ui.sidebar.agents]`; `yolo herdr check`
  reports whether it is configured and prints the line when missing.

### Hook environment and herdr session routing

`on_request` inherits the broker's environment, which outlives the pane that started the broker. The
hook runner strips pane identity (`HERDR_PANE_ID`, `HERDR_TAB_ID`, `HERDR_WORKSPACE_ID`,
`TMUX_PANE`, `ZELLIJ_PANE_ID`, `WEZTERM_PANE`, `KITTY_WINDOW_ID`) and preserves session identity
(`HERDR_SOCKET_PATH`, `HERDR_SESSION`) ([`brokerhook.go:225`](../../internal/brokerhook/brokerhook.go),
[HA-D4](#HA-D4)). `yolo herdr` invokes `herdr` from `PATH`. A broker started outside herdr reaches
herdr's default session; an owner using a named session starts the broker from inside it.

---

## The alert

### `yolo herdr on-request`

`yolo herdr on-request` is a host-only verb configured in user-scope `on_request`
([`onrequest.go:52`](../../internal/config/onrequest.go)). It reads its environment and the live
broker store, never stdin, so a chained fallback still receives the request JSON
([HA-D2](#HA-D2)):

1. **Validate hook environment.** Require non-empty `YOLO_REQUEST_ID` and `YOLO_REQUEST_HEADLINE`;
   otherwise print the usage/next-step line and exit 2.
2. **Raise the alert.** Run
   `herdr notification show "yolo: <headline>" --body "run: yolo approve <id>" --sound request`.
   Only `YOLO_REQUEST_HEADLINE` and `YOLO_REQUEST_ID` (sanitized through `termsafe.Visible`) enter
   the alert ([HA-D7](#HA-D7)).
3. **Inspect herdr's answer.**
   - `shown: true`: continue to step 4.
   - `reason: "rate_limited"`: wait `1.1s` and retry once (two requests filed together).
   - Missing `herdr`, unreachable server, `no_foreground_client`, `disabled`, second `rate_limited`,
     or any other non-shown reason: print one line naming the cause and next step, and **exit 3 at
     once** so a chained fallback runs ([HA-D9](#HA-D9)).
4. **Mark matching panes.** Query `herdr pane list` for panes whose `tokens.yolo_jail` equals
   `YOLO_REQUEST_JAIL`. If `YOLO_REQUEST_JAIL` is empty or zero panes match, exit 0. If
   `herdr pane list` or reading pending requests fails after the alert was accepted, print one
   diagnostic line and **exit 0** (never exit 3, which would re-fire a chained fallback and
   duplicate the alert). If `report-metadata` fails on one pane, continue marking any remaining
   panes.
5. **Wait.** Block until `SIGINT` or `SIGTERM` (yolo sends `SIGINT` when the request leaves
   pending), bounded by the request's expiry when known.
6. **Clear or recompute.** Within a `1.5s` cleanup budget (fitting yolo's `2s` `KillWait` grace),
   re-read the jail's pending requests: if none remain (or the store read fails), clear with
   `--clear-token yolo_req --clear-state-labels`; otherwise rewrite `yolo_req`, labels, and
   `--ttl-ms` for the remaining pending requests.

Each individual `herdr` call is bounded by a `2s` timeout. `--sound request` plays on the herdr
client's machine
([`configuration.mdx:503`](https://github.com/herdrdev/herdr/blob/v0.9.5/docs/next/website/src/content/docs/configuration.mdx#L503)).

### One approval, one alert

Three layers keep alerts to one per request ([HA-D14](#HA-D14)):

1. **One hook per request.** A broker lifetime runs the hook once per filed request
   ([`brokerhook.go:300`](../../internal/brokerhook/brokerhook.go)).
2. **One alert producer per request, via chaining.** `yolo herdr on-request` exits 3 whenever herdr
   did not accept the alert, so the desktop notifier runs only as a fallback ([HA-D18](#HA-D18)):

   ```toml
   on_request = 'yolo herdr on-request || exec yolo internal approval-notify'
   ```

   An owner who wants no desktop fallback uses `yolo herdr on-request` alone; one who wants both
   uses `yolo herdr on-request & exec yolo internal approval-notify`.
3. **One alert kind per request.** The verb raises a notification and does not also report a
   `blocked` pane agent state, which would cause herdr to emit a second "needs attention" alert and
   could leave the pane stuck `blocked` if the hook were killed ([HA-D19](#HA-D19)).

Nothing withdraws an alert: OSC 9 cannot be recalled and herdr's in-app toast expires on its own. If
a request was already answered elsewhere, `yolo approve <id>` exits 3 ("already decided").

### Why there is no remote detection

yolo does not guess whether the owner is local or remote ([HA-D13](#HA-D13)):

- `SSH_CONNECTION` in the hook environment belongs to whichever session started the broker, not
  necessarily the owner's current session.
- `DISPLAY`, `WAYLAND_DISPLAY`, and `DBUS_SESSION_BUS_ADDRESS` are present on an unattended desktop
  too ([`notifier.go:134`](../../internal/approvalnotify/notifier.go)).
- herdr's API exposes no client count or client location, only whether a foreground client received
  the notification (`shown`, `no_foreground_client`, `disabled`).

Routing therefore keys solely on herdr's observable outcome (`shown` vs. exit 3). Whether the outer
terminal then displays the notification depends on the client's delivery setting and terminal
detection, which `yolo herdr check --ring` tests directly.

### `yolo herdr check`

`yolo herdr check [--ring]` is host-only, makes no persistent writes, and never edits herdr's config
([HA-D15](#HA-D15)). It checks and prints:

1. Whether `herdr` is on `PATH`.
2. Whether a herdr server is reachable at the resolved socket.
3. Whether the host's herdr config contains the `$yolo_req` sidebar row under
   `[ui.sidebar.agents]` (printing the line to add if absent).
4. Whether the host's herdr config defines the `prefix+a` popup command (printing the block to add
   and noting `--remote-keybindings server` for remote clients if absent).
5. The current process's `TERM`, `TERM_PROGRAM`, and `KITTY_WINDOW_ID` and whether herdr recognizes
   a terminal notification backend for them (run in the terminal that starts the herdr client, not
   inside a pane whose environment is the server's).

With `--ring`, it raises one test alert (`yolo: test alert, no request pending` /
`run: yolo approve`), which is the only proof that an outer terminal or desktop actually displayed
the alert.

---

## Answering

**Every approval is a human keystroke on the host.** Alerts and markers only identify the request;
nothing is decided by clicking a notification, and no approval surface is reachable from a jail
([HA-D8](#HA-D8)).

### Host popup without a picker

herdr's `type = "popup"` command runs on the host
([`configuration.mdx:204`](https://github.com/herdrdev/herdr/blob/v0.9.5/docs/next/website/src/content/docs/configuration.mdx#L204)):

```toml
[[keys.command]]
key = "prefix+a"
type = "popup"
command = "yolo approve; exec \"${SHELL:-sh}\""
```

### The interactive picker (`yolo approve --pick`)

`yolo approve --pick [--jail <id> | --pane <herdr pane id>]` is a host-only full-screen terminal UI
over the same broker stores `yolo approve` reads, updated live via `WatchFrom`
([`approvepick.go`](../../internal/cli/approvepick.go), [HA-D6](#HA-D6)). It works in any terminal,
and in herdr binds cleanly to the popup key:

```toml
[[keys.command]]
key = "prefix+a"
type = "popup"
command = "yolo approve --pick --pane \"$HERDR_ACTIVE_PANE_ID\""
```

(A popup is not a herdr pane and gets no `HERDR_PANE_ID`, so `HERDR_ACTIVE_PANE_ID` names the
underlying pane.)

| Key | Action | Runs |
| :--- | :--- | :--- |
| `↑` / `k`, `↓` / `j` | Move between pending requests; detail view shows headline, project, jail, repository, command, refs needing approval, expiry, and any failed `on_request` line | none |
| `Enter` or `o` | Allow once (when `"once"` is in `answers`) | `yolo approve r-…` |
| `f` | Allow for a duration, prompted (empty accepts `15m`; `Esc` cancels; when `"for"` is in `answers`) | `yolo approve r-… --for <d>` |
| `d` | Deny (when `"deny"` is in `answers`) | `yolo approve r-… --deny` |
| `g` | Jump to the first pane carrying the jail's `yolo_jail` token (if none or `herdr` fails, shows a status line and stays open) | `herdr agent focus <pane>` |
| `q`, `Esc`, `Ctrl+C` | Close | none |

- **Keys come from `answers` in `yolo approve --json`.** Each pending request carries an `answers`
  list (`once`, `for`, `deny`; `--add` and `--remember` are retired,
  [`approve.go:609`](../../internal/cli/approve.go),
  [`approve.go:1055`](../../internal/cli/approve.go),
  [HA-D5](#HA-D5)). Allow-once-only sources omit `for`, deny-only sources carry only `deny`, and the
  picker offers only keys present in `answers`.
- **Empty queue.** With zero pending requests, `--pick` stays open showing
  `no pending requests (waiting; q to close)` until a request arrives or the user quits.
- **One key, one `yolo approve`.** Every decision runs through the same `yolo approve` checks,
  refusals, and audit path; output is displayed verbatim and never retried.
- **Filtering.** `--jail` filters to one jail id. `--pane` queries `herdr pane get <pane>` for
  `tokens.yolo_jail`; if the pane has no token or `herdr` fails, the picker opens unfiltered with a
  banner naming why. `--jail` and `--pane` are mutually exclusive (exit 2).

---

## Every stop names its next step

| Stop | Message and next step | Exit |
| :--- | :--- | :--- |
| `yolo herdr on-request` without hook env | `yolo herdr on-request: YOLO_REQUEST_ID and YOLO_REQUEST_HEADLINE are required; configure it as on_request in user config or run yolo herdr check --ring to test` | 2 |
| `herdr` not on `PATH` | `yolo herdr: herdr is not on PATH, so no alert was raised; install herdr, or remove "yolo herdr on-request" from on_request` | 3 |
| No herdr server | `yolo herdr: no herdr server at <socket>; start herdr, or set HERDR_SESSION where yolo is launched` | 3 |
| `no_foreground_client` | `yolo herdr: no herdr client is attached, so the alert had no one to reach; attach with herdr, or chain a fallback: on_request = 'yolo herdr on-request \|\| exec yolo internal approval-notify'` | 3 |
| `disabled` | `yolo herdr: herdr's toast delivery is off; set [ui.toast] delivery in the config of the machine that runs your herdr client` | 3 |
| `rate_limited` twice | `yolo herdr: herdr limits alerts to one a second; this request has no alert, see yolo approve` | 3 |
| `shown` but nothing displayed | Undetectable by the hook; run `yolo herdr check --ring` in the terminal that starts herdr | — |
| `herdr pane list` fails after alert succeeded | `yolo herdr: alert raised, but could not list panes to mark (<reason>); run yolo herdr check` | 0 |
| No pane carries the jail | `yolo herdr: no herdr pane runs jail <id> (launched outside herdr?); alert raised, nothing to mark` | 0 |
| Token set but invisible in sidebar | `yolo herdr check` prints `rows = [["state_icon", "agent", "$yolo_req"]]` under `[ui.sidebar.agents]` | — |
| `--pick` outside a terminal | `yolo approve --pick needs a terminal; use yolo approve r-<id>` | 2 |
| `--pick` with both `--jail` and `--pane` | `yolo approve --pick: pass --jail or --pane, not both` | 2 |
| `--pane` has no token or `herdr` fails | Opens unfiltered with banner `pane <id> runs no jail yolo knows; showing every request` (or the `herdr` error) | 0 |
| `yolo approve` refuses inside picker | Refusal shown verbatim in the status line; row stays | 0 |
| `yolo herdr` run inside a jail | `yolo herdr is host-only: herdr runs on the host and its socket is never mounted into a jail. Run \`yolo herdr\` in a terminal on the host.` (matches [`approve.go:261`](../../internal/cli/approve.go), [`audit.go:74`](../../internal/cli/audit.go)) | 2 |

Any non-zero hook exit is recorded on the request, so an unchained failure surfaces in
`yolo approve` as `your on_request failed, so you may not have been notified`
([`approve.go:940`](../../internal/cli/approve.go)).

---

## Security

- **Host-only socket boundary.** herdr's socket is full control of the host's terminals
  ([HR-D2](herdr-integration.md#HR-D2)). It is never mounted into a jail, no `HERDR_*`
  variable crosses, and no herdr network mode is opened to a jail ([HA-D8](#HA-D8)).
- **Human keystrokes only.** Approvals happen only through `yolo approve` on the host; the picker
  binds no port, and a jail reaches neither the hook, the picker, nor herdr's socket.
- **A jail cannot raise this alert.** Under herdr, pane escape sequences are dropped (measured on
  v0.9.5). Under tmux, `allow-passthrough` defaults to off (measured on tmux 3.8). In a bare
  terminal over SSH with no multiplexer, yolo's tty proxy does not filter OSC escapes, so a jail can
  print a lookalike terminal notification there; this is why the alert is never an authority and
  `yolo approve` always re-reads the store and scope file ([HA-D16](#HA-D16)).
- **Safe fields only.** The alert uses only a fixed prefix, `YOLO_REQUEST_HEADLINE` (documented as
  safe in any renderer, [`watch.go:218`](../../internal/brokerstore/watch.go)), and
  `YOLO_REQUEST_ID` — never agent free-text fields (`TITLE`, `REFS`, `DESCRIPTION`, `SUMMARY`).
  Values pass `termsafe.Visible` in both the hook runner
  ([`brokerhook.go:342`](../../internal/brokerhook/brokerhook.go)) and `yolo herdr on-request`, and
  herdr strips control characters and caps title/body length
  ([`terminal_notify.rs:65-93`](https://github.com/herdrdev/herdr/blob/v0.9.5/src/terminal_notify.rs#L65-L93))
  ([HA-D7](#HA-D7)).
- **Bounded spam.** At most three requests may be pending per jail and a same-command denial is
  quiet for ten minutes ([`limits.go`](../../internal/brokerstore/limits.go)).
- **Display-only text in herdr.** Request text never enters `herdr agent prompt`, `send-text`,
  `pane run`, a shell, or a resume command ([HR-D4](herdr-integration.md#HR-D4),
  [HR-D7](herdr-integration.md#HR-D7), [HA-D7](#HA-D7)).
- **Tokens are hints, not authority.** `yolo_jail` selects panes to mark and requests to filter;
  `yolo approve` always validates against the broker store and live scope file.

---

## Boundaries and non-goals

- No herdr handle crosses into a jail, and no agent drives herdr
  ([HR-D13](herdr-integration.md#HR-D13)).
- No automatic focus steal (`g` moves focus only on keystroke) and no retry injection (`yolo wait`
  wakes the agent after approval) ([HA-D10](#HA-D10)).
- Not a general event feed: the marker reflects pending `on_request` items only; grants,
  revocations, and audit stay in `yolo approve` and `yolo audit`.
- No push or chat transport (ntfy, Slack, email): an owner who wants one chains it into
  `on_request`.
- No yolo escape-sequence writer for non-herdr terminals ([HA-D20](#HA-D20)). A tmux user over SSH
  who wants an OSC 9 alert without herdr can own this `on_request` recipe (measured on tmux 3.8 to
  reach a Ghostty/iTerm2/WezTerm outer terminal, accepting the interleave hazard against tmux
  redraws):

  ```toml
  on_request = '''for tty in $(tmux list-clients -F '#{client_tty}' 2>/dev/null); do printf '\033]9;yolo: %s — run: yolo approve %s\033\\' "$YOLO_REQUEST_HEADLINE" "$YOLO_REQUEST_ID" > "$tty"; done'''
  ```

---

## Verification

Automated tests run without a real herdr binary ([HA-D11](#HA-D11)):

- `internal/cli/herdr_test.go`: stand-in `herdr` and injected deps covering every `notification show`
  reason, the exit-3 fallback contract, single retry on `rate_limited`, control-byte sanitization,
  pane selection by `yolo_jail`, marker formatting and TTL computation, SIGINT cleanup/recompute,
  chained-hook stdin preservation (`TestHerdrOnRequestDoesNotConsumeStdinOnFallback`), and
  `yolo herdr check --ring`.
- `internal/cli/approvepick_test.go`: scripted keystrokes over a broker store fixture covering
  navigation, `o`/`Enter`/`f`/`d`/`g`/`q`, `answers`-driven key gating, `--jail` and `--pane`
  filtering, and non-TTY refusal.
- `internal/cli/run/herdragent_test.go`: `yolo_jail`/`yolo_project` token emission, `--clear-token`
  release, and `TestHerdrPaneJailTokenMatchesBrokerRequestIdentity` pinning exact jail-id parity
  across real and symlinked workspace paths.

### Unverified with a live remote herdr

No CI environment runs herdr, so one manual check remains outside CI:

1. From a second machine, `ssh` to the host and run `herdr` there with
   `[ui.toast] delivery = "terminal"` in a Ghostty, iTerm2, WezTerm, or kitty window.
2. In a herdr pane, run `yolo -- claude` and trigger a brokered approval (such as a `git push` to
   `main`). Verify the desktop/terminal notification arrives on the second machine, the sidebar row
   reads `awaiting approval r-…`, `prefix+a` opens the popup, answering with `yolo approve r-…` (or
   `--pick`) lets the push succeed, and the sidebar row clears.
3. Repeat once with `herdr --remote <host> --remote-keybindings server`.

---

<a id="decision-ledger"></a>

## Why it's this way

*All `HA-D*` entries below are designer decisions (reversible by the owner);
[HA-D17](#HA-D17)–[HA-D20](#HA-D20) settled [OQ-HA1](#OQ-HA1)–[OQ-HA4](#OQ-HA4) on 2026-12-02.*

| ID | Decision | Date | Where |
| :--- | :--- | :--- | :--- |
| <a id="HA-D1"></a>HA-D1 | The pane token `yolo_jail` is the request's jail id exactly, `paths.JailShortHash(runtime.FromWorkspace(workspace))`, set with the existing label call under the signal arm and cleared at release with `--clear-token`; no TTL; `yolo_project` beside it; fresh, attach, and macos-user alike | 2026-11-02 | `internal/cli/run/herdragent.go` |
| <a id="HA-D2"></a>HA-D2 | The stock notifier is a host-only verb, `yolo herdr on-request`, run by `on_request`; it raises the alert first, marks panes found client-side from `herdr pane list` under source `yolo-approvals` guarded by `--applies-to-source`, waits for `SIGINT`, and clears or rewrites in one call. It reads no stdin, so a chained command still gets the request JSON | 2026-11-26 | `internal/cli/herdr.go` |
| <a id="HA-D3"></a>HA-D3 | One `yolo_req` token per pane: the jail's oldest pending id plus ` +N`, recomputed from the store by every writer, ordered by `--seq` in unix milliseconds. The state label is set on all five states, and the write carries `--ttl-ms` equal to the request's remaining life, so a hook killed with its broker leaves nothing behind | 2026-11-26 | `internal/cli/herdr.go` |
| <a id="HA-D4"></a>HA-D4 | The hook-env strip drops pane identity (`HERDR_PANE_ID`, `HERDR_TAB_ID`, `HERDR_WORKSPACE_ID`, `TMUX_PANE`, `ZELLIJ_PANE_ID`, `WEZTERM_PANE`, `KITTY_WINDOW_ID`) and keeps session identity (`HERDR_SOCKET_PATH`, `HERDR_SESSION`); `herdr` is resolved from `PATH` | 2026-11-02 | `internal/brokerhook/brokerhook.go`, `internal/cli/herdr.go` |
| <a id="HA-D5"></a>HA-D5 | `yolo approve --json` carries `answers` per request; the picker and any front end offer only those, hardcoding no flag | 2026-11-02 | `internal/brokerstore/watch.go`, `internal/cli/approve.go` |
| <a id="HA-D6"></a>HA-D6 | `yolo approve --pick [--jail\|--pane]` is a terminal UI over `--watch --json` / `WatchFrom`; one key answers one request through one `yolo approve`, output shown verbatim, never retried; `g` focuses the asking pane | 2026-11-02 | `internal/cli/approvepick.go` |
| <a id="HA-D7"></a>HA-D7 | Request text reaches only herdr text fields; never `agent prompt`, `send-text`, `pane run`, a shell, or a resume command. The alert's text is a fixed prefix, the headline (safe-in-any-renderer), and the id, never an agent free-text field | 2026-11-26 | `internal/cli/herdr.go` |
| <a id="HA-D8"></a>HA-D8 | No herdr handle crosses into a jail and no network door opens for one; approvals are host keystrokes only; the picker binds no port | 2026-11-02 | `internal/cli/herdr.go`, `internal/cli/approvepick.go` |
| <a id="HA-D9"></a>HA-D9 | A missing `herdr`, no server, or an alert herdr did not accept exits 3 at once with one line naming the next step, so a chain falls back and a lone hook is recorded failed; no pane for the jail is a no-op after the alert (exit 0) | 2026-11-26 | `internal/cli/herdr.go` |
| <a id="HA-D10"></a>HA-D10 | No focus steal and no retry injection: a request moves no cursor and types nothing; `yolo wait` wakes the agent | 2026-11-02 | [Boundaries and non-goals](#boundaries-and-non-goals) |
| <a id="HA-D11"></a>HA-D11 | Verified without herdr via stand-in `herdr` on `PATH`, a store fixture with scripted keys for the picker, and an identity-match test; one human check on a real remote herdr remains outside CI | 2026-11-26 | `herdr_test.go`, `approvepick_test.go`, `herdragent_test.go` |
| <a id="HA-D12"></a>HA-D12 | The alert is a herdr notification requested from the host, never bytes written into a pane's tty: herdr drops a pane's OSC 9, 777, and 99 (measured), and in a bare terminal the write would land inside the agent's own drawing | 2026-11-26 | `internal/cli/herdr.go` |
| <a id="HA-D13"></a>HA-D13 | The remote owner is not detected. The channel is chosen by outcome: herdr's `shown` result decides whether a chained fallback runs; `SSH_CONNECTION`, `DISPLAY`, and the bus address are not read because the hook inherits the broker's environment | 2026-11-26 | `internal/cli/herdr.go` |
| <a id="HA-D14"></a>HA-D14 | One alert per request: one hook per request, one producer via the `\|\|` chain, one alert kind (a notification, not also a `blocked` report). Nothing withdraws an alert | 2026-11-26 | `internal/brokerhook`, `internal/cli/herdr.go` |
| <a id="HA-D15"></a>HA-D15 | yolo never writes herdr's config. `yolo herdr check` prints the lines to add for delivery, the sidebar row, and the popup key, names the attach mode's requirement (host config, `--remote-keybindings server`), and `--ring` raises one test alert | 2026-11-26 | `internal/cli/herdr.go` |
| <a id="HA-D16"></a>HA-D16 | A jail's own escape output is not filtered by this design; the alert is a hint, never an authority, and `yolo approve` re-reads the store every time | 2026-11-26 | [Security](#security) |
| <a id="HA-D17"></a><a id="OQ-HA1"></a>**HA-D17 ([OQ-HA1](#OQ-HA1))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — In yolo core.** `yolo herdr on-request`, `yolo herdr check`, and `yolo approve --pick` ship with yolo; the owner adds one `on_request` line and one herdr popup key, keeping JSON parsing, the exit-3 fallback contract, control-byte safety, and stand-in `herdr` tests in Go beside the store. Rejected: **B** (a `herdr` pack) and **C** (dotfiles only — no exit-3 fallback contract) | 2026-12-02 | `internal/cli/herdr.go`, `internal/cli/approvepick.go` |
| <a id="HA-D18"></a><a id="OQ-HA2"></a>**HA-D18 ([OQ-HA2](#OQ-HA2))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — herdr first, desktop toast only when no herdr client took the alert** (`yolo herdr on-request \|\| exec yolo internal approval-notify`). Keeps one doorbell per request while restoring desktop Allow buttons when no herdr client is attached; an owner wanting both writes `&`. Rejected: **B** (both always) and **C** (herdr only) | 2026-12-02 | [One approval, one alert](#one-approval-one-alert) |
| <a id="HA-D19"></a><a id="OQ-HA3"></a>**HA-D19 ([OQ-HA3](#OQ-HA3))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — A herdr notification only, not a `blocked` agent-state report.** Carries the request id and answering command, is never suppressed for the active tab, and avoids leaving a pane stuck `blocked` if the hook is killed; durable visibility comes from the TTL-bounded marker. Rejected: **B** (`blocked` state only) and **C** (both) | 2026-12-02 | [One approval, one alert](#one-approval-one-alert) |
| <a id="HA-D20"></a><a id="OQ-HA4"></a>**HA-D20 ([OQ-HA4](#OQ-HA4))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — No yolo escape writer for non-herdr terminals.** yolo ships no tmux or tty-proxy escape injector; [Boundaries and non-goals](#boundaries-and-non-goals) documents the user-owned `tmux list-clients` `on_request` recipe. Rejected: **B** (tmux tty escape writer) and **C** (B plus tty-proxy injection) | 2026-12-02 | [Boundaries and non-goals](#boundaries-and-non-goals) |
