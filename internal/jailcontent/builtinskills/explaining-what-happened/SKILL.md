---
name: explaining-what-happened
description: "Explain what happened: how a request was answered, why a config change took or did not, what a relaunch changed, or what refused a push/gh call. Use before saying you cannot tell."
---

# Explaining What Happened

Read the workspace event record before guessing or saying you cannot tell.

## 1. Read first, then speak

For live standing, run `yolo access --json git` for Git alone, or `yolo access --json` for every
broker at once. To predict one command before it runs, use `yolo access -- <cmd>`. What already
happened is `yolo history`.

1. Run `yolo history` for this launch's events, `yolo history requests` for every broker request,
   `yolo history r-<id>` for one request end to end, `yolo history config` for config gates and
   skips, or `yolo history launches` for launches and attaches.
2. Never say "I can't tell" or name a cause before running `yolo history`.
3. If `yolo history` reports that the event record does not exist yet, read
   `<workspace>/.yolo/logs/launch.log` from its last `=== yolo launch` header and
   `<workspace>/.yolo/logs/boot.log` beside it (directly in `.yolo` for an older yolo), and say
   what you read.

## 2. Requested is not allowed is not applied

- **Requested**: the project's config asks for it (`yolo request`).
- **Allowed**: the human's user config ceiling permits it always or on request (`yolo allow`, host only).
- **Applied**: the human approved the project's asks at a config gate (`yolo config apply` or the launch prompt).
- **Taken**: the running jail holds it now.

When `yolo config apply` says *"Nothing to apply"* and `yolo history` shows a
`config.request-skipped` event, the ceiling — not the project's ask — is missing. Hand the human
the exact `yolo allow` command from the event. Run interactively in a workspace, it already asks for the approval; `yolo config apply` is only needed if that prompt was skipped or declined.

## 3. A relaunch changes nothing in the ceiling

Relaunching re-reads the same two config files. If `yolo history` shows the same skip across two
launches, relaunching did not and will not grant it; only `yolo allow` on the host widens the
ceiling.

## 4. An allowed-and-spent request is done

Do not retry a request that is `allowed` and spent, and do not wait on it. Run
`yolo history r-<id>` to see the call that spent it. Requests answered `--for` (timed window) or
`--add` (working set) do not wait on you either.

## 5. A request refused with `broker-stopped` died with its jail

When `yolo history` shows a request `refused (broker-stopped)`, the jail that filed it ended
before it was answered. Run the command again in this jail to file a fresh request.

## 6. A waiter started before a relaunch is gone

If a `yolo wait` was started in a previous launch, it was orphaned when that jail ended. Start a
new waiter only if `yolo history r-<id>` shows the request is still pending.

## 7. Where the free text is

When `yolo history` points at a free-text log range (such as `launch.log:6301-6320`), read those
lines directly. The free-text logs are `<workspace>/.yolo/logs/launch.log`,
`<workspace>/.yolo/logs/boot.log`, and the host-run mailbox at `<workspace>/.yolo/host-run/`.
`yolo audit` is host-only and refuses inside a jail by design.
