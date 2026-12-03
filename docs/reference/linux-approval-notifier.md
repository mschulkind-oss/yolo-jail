---
title: "Linux approval notifier — an opt-in D-Bus doorbell over the host approval CLI"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: b80249249
covers:
  - internal/approvalnotify/
  - internal/cli/internal.go
  - internal/cli/internalapprovalnotify_test.go
tags: [reference, approvals, notifications, linux]
summary: "How the opt-in Linux D-Bus approval hook (yolo internal approval-notify) owns one pending request notification and forwards deliberate answers through yolo approve without acquiring any approval authority."
---

# Linux approval notifier — an opt-in D-Bus doorbell over the host approval CLI

**Status:** Verified 2026-12-03 against `b80249249`. Graduated from
`docs/design/approval-experience/linux-approval-notifier.md` and its companion plan
`linux-approval-notifier-plan.md` (both removed; recoverable via `git log --follow`).
Protocol, godbus-adapter, signal, hook-runner lifecycle, and real CLI/store boundary behavior are
verified by Go tests in [`internal/approvalnotify/`](../../internal/approvalnotify/) and
[`internal/cli/internalapprovalnotify_test.go`](../../internal/cli/internalapprovalnotify_test.go).
**Unverified / unbuilt:** native Linux recapture of the post-`9d5bcd413` integrated candidate
([NG-D5](../design/approval-experience/native-notification-gallery.md#decision-ledger)), a real host
desktop run, SIGKILL cleanup, the per-user singleton of
[`BB-D71`](../design/boundary-broker.md#BB-D71), macOS rendering, and P-5 through P-9 wording
changes — see [Verification and limits](#verification-and-limits).

> **In short.** A first-party, opt-in Linux `on_request` hook owns its D-Bus notification for one
> pending request and forwards deliberate answers through `yolo approve`, without acquiring any
> approval authority.

**Reads with:** [`boundary-broker.md` §6](../design/boundary-broker.md#6-the-doorbell-a-persistent-desktop-notification)
(the request store, `on_request` hook, and the unbuilt per-user singleton),
[`native-notification-gallery.md` §4](../design/approval-experience/native-notification-gallery.md#4-presentation-changes-the-evidence-justifies)
(P-1 through P-9 findings and NG-D5),
[`linux-notification-capture.md` §4.2](../design/approval-experience/linux-notification-capture.md#42-the-notifier-candidate)
(headless mako/swaync captures of the earlier `ff92fabc4` candidate),
[`herdr-approvals.md`](../design/herdr-approvals.md) (chaining `yolo herdr on-request` with this hook).

| Part | Lives in |
| :--- | :--- |
| Hidden CLI dispatch (`yolo internal approval-notify`) | `internal/cli/internal.go` (`runInternal`) |
| Host-only/Linux-only gate, stdin decode, signal trap, CLI runner | `internal/approvalnotify/main.go` (`Main`, `entry`, `Decision`) |
| Per-request notification loop, signal auth, withdrawal, feedback | `internal/approvalnotify/notifier.go` (`Run`, `validate`, `plain`, `markup`) |
| Explicit-address godbus adapter (`FlagNoAutoStart`) | `internal/approvalnotify/bus.go` (`connectBus`, `dialBus`, `dbusBus`) |
| Unit, adapter, hook-runner, and real CLI/store boundary tests | `internal/approvalnotify/*_test.go`, `internal/cli/internalapprovalnotify_test.go` |

---

## Activation and authority boundary

The notifier is **opt-in**, never automatically activated. A user enables it through the existing
`on_request` hook in host config:

```toml
on_request = 'exec yolo internal approval-notify'
```

Using `exec` keeps `yolo internal approval-notify` as the process that receives the hook runner's
SIGINT directly.

- **`brokerstore` remains the sole decision authority.** Hook stdout never means consent. Every
  answer reaches the store only by invoking the host approval CLI (`YOLO_BIN`), and its success is
  authoritative only through the CLI/store.
- **Hidden, host-only, Linux-only.** `yolo internal approval-notify` is kept out of the public
  dispatch registry (`internal/cli/internal.go`). It takes no arguments and refuses to run on
  non-Linux platforms or inside a jail (`config.InJail()`).
- **Input and binary validation.** Stdin is capped at 128 KiB and decoded as a schema-1
  `brokerstore.EventView` with `event == "request-filed"`, a schema-1 `pending` request whose `id`
  matches `^r-[0-9a-f]{32}$`, and an `expires` timestamp in the future. `YOLO_BIN` must name an
  absolute path to an executable regular file.
- **No fallback or new surface.** Without a bus address, server owner, or `actions` capability,
  nothing is posted or decided. Every failure writes a diagnostic naming the host `yolo approve`
  next step to stderr (the existing background hook-failure path), never to the launch terminal. No
  terminal fallback, startup notice, notice file, dialog, HTTP listener, or new authorization
  surface is introduced.

## Bus connection and notification wire contract

Each invocation opens one private D-Bus connection for that request's lifetime using only the
supplied `DBUS_SESSION_BUS_ADDRESS` (`dbus.Connect(address)`). No address guessing, session
discovery, `dbus-launch`, or server activation is allowed; every D-Bus method call passes
`dbus.FlagNoAutoStart`.

Before posting, the notifier:

1. Resolves the current unique owner (`:...`) of `org.freedesktop.Notifications` via
   `org.freedesktop.DBus.GetNameOwner`.
2. Calls `GetCapabilities` on that owner and requires `"actions"`.
3. Subscribes (`Signal` + `AddMatchSignalContext`) to `org.freedesktop.Notifications` signals on
   `/org/freedesktop/Notifications` and to `org.freedesktop.DBus.NameOwnerChanged` for
   `org.freedesktop.Notifications` on `/org/freedesktop/DBus`, so signals arriving while `Notify` is
   in flight are queued rather than lost.

The request notification is posted to `org.freedesktop.Notifications.Notify` with:

| Field | Value |
| :--- | :--- |
| `app_name` | `"yolo"` |
| `replaces_id` | `0` |
| `summary` | `yolo: <headline>` (control/bidi neutralized via `termsafe.VisibleLines`, truncated at 4096 bytes) |
| `body` | `Description` neutralized and truncated to 4096 bytes before `brokerstore.MarkupEscape` (at most about 6×4096 bytes / ~24 KiB escaped; the bound is 6×, not 5×) |
| `actions` | `once` → `Allow once`, `15m` → `Allow for 15 minutes`, `deny` → `Deny` (no `default` action) |
| `hints` | `urgency = byte(2)` (critical), `resident = true` |
| `expire_timeout` | `0` (persistent until answered, expired, or withdrawn) |

This fixed first-slice action list is not an implementation of the future `approvals.buttons`
configuration in [`boundary-broker.md` §6.4](../design/boundary-broker.md#64-choosing-a-duration).
Removed `--add` / `--remember` flags are not restored.

## Signal authentication and decision dispatch

Every received D-Bus signal is authenticated before it can trigger anything:

- `NameOwnerChanged` on `/org/freedesktop/DBus` from `org.freedesktop.DBus` naming
  `org.freedesktop.Notifications` with a new owner terminates the hook without deciding.
- Notification signals must match `Sender == owner` (the unique owner that issued the id),
  `Path == "/org/freedesktop/Notifications"`, a 2-element typed payload, and `uint32` id equal to the
  issued notification id.
- **Offered actions only.** `ActionInvoked` accepts only `once`, `15m`, or `deny`. Unknown keys,
  `default`, forged senders, wrong ids, and malformed payloads are ignored.
- **Dismissal is Deny.** `NotificationClosed` with `uint32` reason `2` (dismissed by user) invokes
  Deny. Reasons `1` (expired), `3` (closed by `CloseNotification`), and `4` (undefined) do not
  answer. A body click never grants; if the daemon reports it as dismissal reason `2`, it denies.
- **Server loss, connection loss, and unrecognized signals never decide anything.**

Before executing a decision, the notifier re-checks that its context is not cancelled, the request
has not expired, and `GetNameOwner` still returns the same issuing `owner` (a replacement daemon
cannot inherit an old daemon's numeric id).

An accepted action invokes `YOLO_BIN` directly without a shell, once:

| Action | Invoked argv |
| :--- | :--- |
| `once` | `approve <id>` |
| `15m` | `approve <id> --for 15m` |
| `deny` (or `NotificationClosed` reason `2`) | `approve <id> --deny` |

If the CLI refuses `--for` (policy exit 5), the notifier reports that refusal and never substitutes
Allow once. Combined stdout and stderr from the CLI are drained into a 4096-byte bounded buffer.

## Withdrawal, stop bounds, and refusal feedback

**Withdrawal.** Handled SIGINT/SIGTERM, request expiry, and the `brokerhook.Runner` stop when a
request is decided elsewhere or its jail ends all withdraw the issued id via `CloseNotification`
while the same connection is still open. Withdrawal uses an independent 1-second timeout context and
re-checks that `GetNameOwner` still matches the issuing `owner` before closing, so a replacement
daemon never receives an old id. Withdrawal never invokes Deny.

**Stop bounds.**
- **Post round-trip (`postRoundTrip = 5s`).** `Notify` runs under `context.WithoutCancel(ctx)` with
  a 5-second timeout so a stop arriving during the post still learns the returned id and withdraws
  it.
- **In-flight CLI (`decisionWaitDelay = 5s`).** A stop reaching an in-flight `yolo approve` sends
  SIGINT (`cmd.Cancel`) and waits up to 5 seconds (`cmd.WaitDelay`) before Go kills the child, so
  the CLI can finish a store write it is in.
- **Interaction with `brokerhook.Runner`.** The hook runner stops hooks by sending SIGINT to the
  hook's process group, then SIGKILL after `StopGrace` (2 seconds). Both 5-second bounds are
  therefore capped at 2 seconds under the broker hook runner; a direct SIGINT or SIGTERM with no
  follow-up kill may get the full 5 seconds. A post still stalled at the group SIGKILL has an
  unlearned id, so a toast it later shows may be orphaned and cannot be withdrawn.

**Refusal feedback.** After `Decide` returns, the original notification is withdrawn and `id` is
cleared so programmatic close and follow-up toasts cannot loop back into Deny. On CLI exit `3`
(already decided), `5` (policy refusal), or `6` (no longer confirmable), the notifier posts a
short non-actionable follow-up notification:

- Summary: `yolo: approval not applied`
- Body: escaped, bounded CLI output plus `Use host \`yolo approve\` to inspect and answer pending requests.`
- Hints and timeout: normal urgency (`byte(1)`), `resident = false`, 10-second expiry
  (`feedbackExpiryMillis = 10000`), no actions.

The refusal's exit code and text remain available through hook stderr. A failure posting the
follow-up toast does not turn a refusal into success, and closing the follow-up cannot deny the
original request.

## Verification and limits

### What is verified

- **P-1 (reason-2 Deny):** tested via fake D-Bus signals and the real CLI/store boundary. Typed
  dismissal reason 2 runs `--deny` through `yolo approve`, never inferred from empty output.
- **P-2, partial (withdrawal on handled stops):** tested for SIGINT/SIGTERM, request expiry,
  decided-elsewhere/jail-ended `brokerhook.Runner` stops, and a stop landing during `Notify`.
- **P-3 (no default grant on Linux):** verified on the wire contract and adapter tests; no claim
  about macOS.
- **P-4 (refusal feedback):** tested for CLI exits 3, 5, and 6 through the real `yolo approve`
  subprocess and `brokerstore` (non-actionable follow-up, no working-set entry on refusal, real
  audit record, cannot widen a grant).
- **Test coverage:**
  - `internal/approvalnotify/notifier_test.go`: forged/unknown actions, typed reason-2 Deny, owner
    changes, expiry, cleanup ordering, refusal feedback, and stop-during-post withdrawal.
  - `internal/approvalnotify/bus_test.go`: godbus call boundary, explicit address,
    `FlagNoAutoStart`, typed signals queued during `Notify`, wire signatures, and feedback hints.
  - `internal/approvalnotify/main_test.go`: `Main` SIGINT/SIGTERM wiring, `brokerhook.Runner`
    decided/expired/jail-ended withdrawal, and interrupted-CLI SIGINT handling.
  - `internal/cli/internalapprovalnotify_test.go`: `runInternal` dispatch (`TestInternalApprovalNotifyDispatch`)
    and real `yolo approve` subprocess + `brokerstore` boundary (`TestApprovalNotifyRealCLIAndStoreBoundary`).

### What is not verified or not built

- **NG-D5 integrated native recapture.** The 9 + 9 headless mako/swaync captures in
  [`linux-notification-capture.md` §4.2](../design/approval-experience/linux-notification-capture.md#42-the-notifier-candidate)
  are of commit `ff92fabc4`, before the stop-boundary repair (`postRoundTrip` and
  `decisionWaitDelay`) landed at `9d5bcd413`. That integrated candidate has no native capture, and
  swaync body click, refusal feedback, decided-elsewhere, SIGKILL, daemon restart, a real host
  desktop, and macOS were not measured there.
- **SIGKILL, OOM, and uncatchable death.** No cleanup runs on uncatchable process death; no
  every-handled-stop guarantee is claimed.
- **Unbounded D-Bus connect handshake.** `dbus.Connect(address)` takes no context on purpose (see
  [Why it's this way](#why-its-this-way)) and sits outside the 5-second bounds.
- **Known minor follow-up notes from `9d5bcd413` review.** An interrupted CLI that exits 0 is
  reported as a start failure if `cmd.Run` returns a context error; a stop observed before `Notify`
  still posts and then withdraws; no test queues an authenticated action simultaneously with a stop.
- **Unbuilt future scope.** The per-user singleton of
  [`BB-D71`](../design/boundary-broker.md#BB-D71) (auto-start, cross-source watch, lock,
  broker-restart survival, reshow/replacement), macOS native rendering, `approvals.buttons`, and
  P-5 through P-9 wording changes remain outside this hook.

## Why it's this way

- **Transport, hook seam, and no-notifier baseline (`BB-D11`, `BB-D75`, `BB-D98` / [`OQ-BB10`](../design/boundary-broker.md#OQ-BB10)).**
  Settled in [`boundary-broker.md`](../design/boundary-broker.md): `BB-D11` supplies the D-Bus
  transport, `BB-D75` supplies the optional `on_request` hook and CLI-only answer boundary, and
  `BB-D98` / [`OQ-BB10`](../design/boundary-broker.md#OQ-BB10) keep the no-notifier behavior
  unchanged when the hook is not configured.
- **Opt-in per-request hook rather than automatic singleton.** The supervisor approved optional
  delivery through `on_request` so Linux users get safe reason-2 Deny, handled-stop withdrawal, and
  refusal feedback immediately without rewriting
  [`boundary-broker.md` §6](../design/boundary-broker.md#6-the-doorbell-a-persistent-desktop-notification)
  or blocking on the unbuilt `BB-D71` singleton lifecycle.
- **Why `dbus.Connect` takes no context.** Passing the hook's signal-cancellable context into
  `dbus.Connect` would close the D-Bus connection on SIGINT/SIGTERM before the deferred
  `CloseNotification` withdrawal can run. A bounded connect would need a separate mechanism.
- **Why the escaped body bound is 6×, not 5×.** Plain text is cut to 4096 bytes before
  `brokerstore.MarkupEscape`; XML entity escaping (`"` → `&quot;`, `'` → `&#39;` / `&apos;`) can
  expand a single byte up to 6 bytes, so the escaped body is at most about 24 KiB plus the fixed
  next-step wording on refusal feedback.
