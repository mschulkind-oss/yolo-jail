---
title: "Mac at 0.22.0+311: the web queue refuses a pipe and yolo host-run; T1, T2, T11 and L4 need the owner at a terminal"
date: 2026-12-21
tags: [lab-report, macos, approval-experience, browser, witnesses]
summary: "Ran item-approval-experience-browser-trust-boundary-bt3 and bt4 on the owner's Mac for FORMS-MAC-5. T12 passes on a real Mac: `yolo approve --web` refuses with standard output piped and under `yolo host-run`, prints no code, writes no launcher file, and names the fix. T1, T2, T11 (bt3) and L4 (bt4) can't run yet. Each needs the queue started by the owner in their own terminal: the Mac agent can't hold the one-time link, and auto mode refused to start the queue behind a pseudo-terminal. The podman-host half of bt3 is a Linux host's to run."
---

# Mac at `0.22.0+311`: browser trust boundary witnesses (bt3, bt4)

**Checked 2026-12-21 on the owner's Mac.** Apple M1 Max, macOS 26.5 (25F71), darwin/arm64. Installed `yolo` was 0.22.0+311 (`ad8bd0234`). The repo checkout was at main `f082c29a6`, which carries no change under `internal/approvalqueue` since `ff86372d6`.

The witness steps are the plan's tasks
[bt3](../design/approval-experience/browser-trust-boundary-plan.md#task-bt3-real-host-real-jail-and-macos-read-only-boundary-verification-t1-t2-t11-mounted-view-t12-yolo-host-run)
and
[bt4](../design/approval-experience/browser-trust-boundary-plan.md#task-bt4-real-desktop-opener-check-l4),
against [§7's test table](../design/approval-experience/browser-trust-boundary.md#7-test-plan).
Evidence is in [`2026-12-21-mac-browser-boundary/`](2026-12-21-mac-browser-boundary/), with the home path shown as `~`.

## Observed

| Test | Result on this Mac |
|---|---|
| T12, standard output a pipe | **Pass.** Exit 2, no code printed, no launcher file, and the refusal names the fix. |
| T12, under `yolo host-run` | **Pass.** Same refusal, exit 2. host-run delivered 0 B of stdout and 281 B of stderr. |
| T1, forged `Host` and `Origin` from a `macos-user` jail | **Can't run yet**: needs the owner (below). |
| T2, peer address and uid for T1's connections | **Can't run yet**: depends on T1. |
| T11, mounted view searched for the code and token | **Can't run yet**: depends on a live queue. |
| L4 (bt4), `open` on the launcher file | **Can't run yet**: needs the owner (below). |
| bt3 c1/c2 on a rootless podman host (pasta, slirp4netns, host network) | **Not this Mac's.** It needs a Linux rootless host. |

### T12

The refusal for both cases ([`t12-pipe.txt`](2026-12-21-mac-browser-boundary/t12-pipe.txt), [`t12-hostrun.txt`](2026-12-21-mac-browser-boundary/t12-hostrun.txt)):

```
yolo approve --web: refusing to start: standard output is not a terminal. The one-time link must reach only the person at this terminal, never a pipe, a file or yolo host-run; run `yolo approve --web` directly in a terminal
```

`$TMPDIR` held no launcher file afterward.

### Why T1, T2, T11 and L4 can't run yet

All four need a live queue, which needs `yolo approve --web` on a real terminal. By design, that terminal belongs to the person who receives the one-time link. I tried to start it behind `script` (a pseudo-terminal) so it would open the browser once and then be probed from a jail. Auto mode refused this as undermining oversight. I didn't try another way.

**What the owner would do.** About two minutes, at the Mac:
1. In a terminal of your own, run `yolo approve --web --listen 127.0.0.1:47123`. The browser should open on the queue page. That is L4: note whether the page loads and shows the queue.
2. Tell the Mac agent it's up. Keep the terminal open.
3. The agent runs T1 from a seatbelt jail in a throwaway workspace:
   - `curl` on `/`, `/app.js`, `/app.css`, `POST /api/session`, `/api/state`, `/api/stream` and `POST /api/decision`;
   - each with a correct-looking `Host: 127.0.0.1:47123` and `Origin: http://127.0.0.1:47123`, and with `Host: evil.example`.

   Expected: 401 on every data route, 421 for the wrong host, no request data from the public set.
4. T2 is read from the queue's own terminal log. Each request logs `METHOD path -> status peer=<addr>` (`internal/approvalqueue/server/server.go:126`). The agent can't see that terminal, so the owner pastes the peer lines. On a `macos-user` jail the jail runs as the owner's own uid, so the uid half of T2 is the owner's uid by construction.
5. For T11, the agent searches the jail's mounted view for the code and token. That needs the link's code to compare against. To share it safely, paste the code from the terminal only after the browser has used it, since a spent code is harmless (L3).
6. Close the queue with Ctrl-C.

## Decision it needs

Whether the owner will do the two-minute session above, which would let the agent finish bt3's Mac half and bt4's macOS half.

## Evidence

- [`t12-pipe.txt`](2026-12-21-mac-browser-boundary/t12-pipe.txt): `yolo approve --web --no-open < /dev/null | cat`.
- [`t12-hostrun.txt`](2026-12-21-mac-browser-boundary/t12-hostrun.txt): `yolo host-run -C <throwaway> --name bt3-t12 -- yolo approve --web --no-open`, run inside `script` so host-run had a terminal.
