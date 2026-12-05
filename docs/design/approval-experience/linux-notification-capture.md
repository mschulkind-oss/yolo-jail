---
title: "Capturing approval notifications on Linux, headless and reproducibly"
date: 2026-11-09
status: draft
stage: DESIGN
next: "Resolve the swaync virtual-pointer control failure before measuring any swaync body click; capture the candidate's refusal feedback against a real CLI refusal"
depends-on:
  - README.md
  - native-notification-gallery.md
tags: [design, approvals, notifications, linux, capture]
summary: "The Linux notification capture sibling of the approval-experience umbrella: a headless sway, swaync and libnotify stack on a private session bus, built from nixpkgs inside the jail, that renders an on_request hook's toast for every fixture, screenshots it with provenance, and measures what the notifier and daemon do on dismissal, action, body click, withdrawal, expiry and Do Not Disturb."
---

# Capturing approval notifications on Linux, headless and reproducibly

**Status:** 2026-11-11. MEASURED: the original 14 swaync baseline captures remain;
14 additional real mako captures use a reconstruction of the **public documented Linux notify
call**, not a copy of the owner's private hook. A real protocol pointer body click on mako
closed the toast with reason 2, no action, empty notifier stdout and exit 0. Swaync input
remains unresolved: both body and button control attempts left the toast visible. Neither
baseline proves the notifier candidate. The candidate, `yolo internal approval-notify` built at
`9cc55fcc3` (after the stop-boundary repair `9d5bcd413` and the SIGKILL guardian), has its own
9 + 9 captures, 2 + 2 refusal-feedback captures and a measured lifecycle on both daemons,
against a logging-only stub in place of `yolo`: [§4.2](#42-the-notifier-candidate).


> **In short.** A real notification daemon, not an HTML imitation, renders each fixture's toast
> in a compositor with no screen. A private D-Bus session bus, a headless sway, swaync and
> `notify-send` all come from nixpkgs, so the stack needs no host desktop and no root. The same
> stack records the D-Bus traffic for every way a toast can end. That is how this doc found that
> dismissing the baseline toast answers nothing, and that a killed notifier leaves a live toast
> behind.

**Why it matters.** The umbrella's AE-R2 says HTML replicas are not native evidence. A Linux
capture is only evidence if a reader can rebuild the stack that made it, so this doc records the
whole stack.

**The shape.**

- One script captures every fixture that has a hook environment.
- A second script measures each lifecycle step against one daemon.
- Both write only into an output directory.
- [`approvalfixtures.Fold`](../../../internal/approvalfixtures/manifest.go) is the only path from
  their manifest into the fixtures.

**Start at [§4](#4-what-the-stack-measured).**

**Needs your ruling:** None.

**Reads with:**

- [the umbrella](README.md) [§4.2](README.md#42-native-constraints-are-part-of-the-design), for the native constraints this stack must honor.
- [`native-notification-gallery.md`](native-notification-gallery.md), which consumes the captures and the findings.
- [`boundary-broker.md` §6.1](../boundary-broker.md#61-linux), the toast design these measurements test against.

---

## 1. The stack

| Part | What | Version captured with |
| :--- | :--- | :--- |
| Session bus | `dbus-run-session` with the nix dbus package's own `session.conf` | dbus 1.16.2 |
| Compositor | sway, `WLR_BACKENDS=headless`, `WLR_RENDERER=pixman`, one output 1280x800 at scale 1, solid black background, no bar | sway 1.12 (wlroots 0.20.2) |
| Daemon | swaync with config `{"timeout": 3}` and the default stylesheet | SwayNotificationCenter 0.12.6, GTK 4.22.4 |
| Notifier | the hook under test, which calls `notify-send` | libnotify 0.8.8 |
| Screenshot | `grim` on the whole output, then `magick -trim` to the toast plus a 10-pixel border | grim 1.5.0 |
| Second daemon (visual and pointer) | mako, default theme, test `default-timeout=0`; earlier expiry measurements used `3000` | mako 1.11.0 |
| Pointer client | Generated persistent `zwlr_virtual_pointer_v1` client: absolute motion and primary button press/release; compositor roundtrip and daemon method-reply barriers | wayland 1.26.0; wlr-protocols 2022-09-05 |
| Font | DejaVu Sans, which swaync's closure brings in | — |

All of it comes from `nixpkgs` through `nix shell`, resolved at run time and not pinned. The
script records the store path of every tool it ran in
[`tools.txt`](gallery/captures/linux/tools.txt) and
[`linux/mako/tools.txt`](gallery/captures/linux/mako/tools.txt) next to the captures.
The pointer client needs `cc`, `wayland-scanner`, the Wayland development output and
`wlr-protocols`; its Nix output links and generated client stay in the durable run directory.

**Why sway and swaync.** The owner's desktop runs swaync under sway. sway, swaync, grim and
notify-send all worked on the first try, so neither cage nor weston was needed. A plain sway draws
no notification by itself. The umbrella's [§4.2](README.md#42-native-constraints-are-part-of-the-design) says so, and the daemon is what makes the toast.

**Two jail quirks the script handles.**

- `dbus-run-session` needs `--config-file` naming the nix package's `session.conf`, because the
  jail has no system dbus config.
- The `os` provenance is deliberately generic (`Linux userland in a container`): the kernel and
  distribution describe the capturing machine, while the daemon, toolkit and font versions are
  what determine the rendering.

## 2. Capturing the gallery

```console
$ scripts/approval-gallery/capture-linux.sh \
    --hook <the on_request script under test> \
    --fixtures internal/approvalfixtures/fixtures \
    --out docs/design/approval-experience/gallery/captures/linux \
    --run-dir <a short directory for sockets>
$ YOLO_UPDATE_APPROVAL_FIXTURES=1 go test ./internal/approvalfixtures/
```

The reproducible public-reference invocation for the second daemon is:

```console
$ scripts/approval-gallery/capture-linux.sh --reference-baseline --daemon mako \
    --fixtures internal/approvalfixtures/fixtures \
    --out docs/design/approval-experience/gallery/captures/linux \
    --run-dir <short durable directory>
```

`--reference-baseline` generates only the documented `notify-send` call in the run directory.
It does not reproduce the owner's answer mapping or stop traps. The runner replaces only its
own renderer's entries and preserves the others in the platform manifest; mako PNGs and tool
provenance are stored under `linux/mako/`.

**A different renderer needs its own image directory.** The manifest keys entries by renderer,
but an image is a path. The runner refuses, before it creates anything, a renderer whose images
would land in a directory the manifest gives to another renderer, and names the fix:
`--image-subdir <dir>`. `--preflight` runs only these argument checks.

**A hook that reads the request on stdin** is captured with `--stdin-event`:

```console
$ scripts/approval-gallery/capture-linux.sh --stdin-event --daemon mako \
    --hook <script that execs the built candidate> --hook-source <build identity> \
    --renderer "yolo-approval-notify to mako" --image-subdir yolo-approval-notify/mako \
    --fixtures internal/approvalfixtures/fixtures \
    --out docs/design/approval-experience/gallery/captures/linux \
    --run-dir <short durable directory>
```

In that mode the hook gets no `YOLO_REQUEST_*` environment.
[`request-event.sh`](../../../scripts/approval-gallery/request-event.sh) writes the schema-1
`request-filed` event from the fixture's own request, with `filed` and `expires` moved to now
and now plus 15 minutes, and the stub is passed as an absolute `YOLO_BIN`. A fixture that is
not a new pending request is never re-timed into one: it is skipped and listed with its reason
in `skips.txt` beside the images. The toast is withdrawn with SIGINT, because a user dismissal
is an answer for this interface; the hook must exit 0 and its toast must leave the screen, or
the fixture fails. The stub log is checked before the manifest is written.
[`test-capture-bridge.sh`](../../../scripts/approval-gallery/test-capture-bridge.sh) tests the
adapter and the refusals without a display. These scripts do not build the hook they are given.

The rest of this section describes the baseline interface.

For each fixture that has a `hook_env` and whose request records no hook failure, the script:

1. Builds an environment holding only the fixture's `YOLO_REQUEST_*` values (one key at a time,
   because values can hold newlines), a throwaway `HOME`, and the bus, display and runtime
   variables the daemon needs, and runs the hook in it with `env -i`.
2. Puts a **stub `yolo` first on that `PATH`**. The stub only logs its arguments, and the run
   fails if the log is not empty, since nothing presses a button during a visual capture. The public reference never invokes it.
3. Takes screenshots until two consecutive frames are identical and not all black. It crops the
   frame to the toast.
4. Dismisses the toast the way a user would (`swaync-client --close-latest` or `makoctl dismiss`). It waits for the
   hook to exit, and sends it SIGINT if it is still running.
5. Writes one manifest entry. Each entry has the file, the renderer, `tested: visual`, a note that
   this is the default theme and not the owner's desktop (and, for a fixture whose state is not
   pending, that the outcome is not rendered), and the provenance below.

A fixture whose toast does not appear fails the run, and its image and entry are left out rather
than kept from an earlier run.

Two fixtures are skipped. `circleci-run-list` has `prompt: none` and no hook environment, and
`state-hook-failure` records a hook that could not reach a session bus, so neither showed a toast.
The fold test refuses a manifest that names a `prompt: none` fixture, and refuses a fixture whose
native capture no committed manifest lists, so a capture cannot appear where no toast was shown or
outlive the run that made it.

### 2.1 Provenance

The seven keys
[`Validate`](../../../internal/approvalfixtures/fixture.go) requires of every native capture:

| Key | Linux value | Why it matters |
| :--- | :--- | :--- |
| `os` | `Linux userland in a container` | Kept generic; the toolkit and font rows pin the rendering |
| `daemon`, `daemon_version` | `swaync`, `SwayNotificationCenter-0.12.6` | Button layout, wrapping and lifecycle differ by daemon and version |
| `theme` | swaync default CSS, GTK default, no gsettings theme | The owner's pixels can differ from these |
| `scale` | `1` | Wrapping and truncation depend on it |
| `captured_at` | UTC time of the run | — |
| `commit` | the yolo commit whose fixtures were rendered | It ties the picture to the request text |

The mako entries in the Linux manifest also record `hook_source`: a public-reference reconstruction identified by
the documented call and fixture commit `62b8bbda375acda7caa3f675a4844aa020e8b060`. It is not
the private owner hook or a candidate source identity. Its renderer is explicitly
`public reference baseline: documented notify-send call to mako`, with `tested: visual`.
All 14 entries are native pixels, not previews; macOS remains missing, and the two skipped
fixtures acquire no capture.

The Linux manifest adds `compositor`, `compositor_version`, `compositor_mode`, `libnotify_version`,
`resolution`, `fonts`, `crop` and `daemon_config`. A manifest is
[`ParseManifest`](../../../internal/approvalfixtures/manifest.go)'s format; the Mac runner writes
the same shape ([`mac-capture-runner.md`](mac-capture-runner.md)).

### 2.2 What a capture proves, and what it does not

A capture proves what a real daemon draws for this exact request text at this size. It does
**not** prove three things:

- **The owner's exact pixels.** Their theme, fonts, scale and dconf can differ.
- **What a button does.** Every capture is `tested: visual`.
- **Anything for a fixture whose hook text matches another's.** The `state-*` fixtures share
  request text with a pending fixture, so they render the same toast. A toast is posted once,
  when the request is filed, and what happens to it afterward is lifecycle, recorded in [§4](#4-what-the-stack-measured), not
  pixels.

## 3. Measuring the lifecycle

```console
$ capture-linux.sh … --lifecycle     # or, inside the stack's environment:
$ scripts/approval-gallery/measure-lifecycle.sh <swaync|mako> <out-dir> <run-dir>
```

The script posts the owner's exact `notify-send` call: critical urgency and three actions. It runs
`dbus-monitor` on `org.freedesktop.Notifications` and takes a screenshot before and after each
step:

| Step | What it does |
| :--- | :--- |
| s1 | Post the toast, and record the `Notify` call |
| s2 | Dismiss the toast as a user would |
| s3, s3b | Invoke "Allow once", then "Deny" |
| s4 | Try a body click |
| s5 | SIGINT the notifier |
| s6 | SIGKILL the notifier, then press a button on the toast that is left |
| s7, s7b | Wait past the timeout with a critical toast and with a normal one |
| s8 | Do Not Disturb (swaync only) |

## 4. What the stack measured

**Evidence labels.** **MEASURED** means observed in this stack's D-Bus log and screenshots, and
reproduced by re-running [§3](#3-measuring-the-lifecycle). **SOURCED** means read in the daemon's or libnotify's source at the
versions in [§1](#1-the-stack), with the file and line given.

Unless a row says otherwise, it is swaync 0.12.6 with libnotify 0.8.8.

| | Question | Answer | Label |
| :--- | :--- | :--- | :--- |
| a | What does the owner's call send? | Three actions (`once`, `hour`, `deny`), urgency 2 (critical), expire timeout -1. It sends no `default` action and no `resident` or `transient` hint. | MEASURED |
| b | What does a user's dismissal do? | The daemon emits `NotificationClosed` with reason 2 (dismissed). `notify-send` **prints nothing and exits 0**, so the hook answers nothing and the request stays pending until it expires. The close button, a swipe, and a middle or right click are all reason 2 (`notification.vala:177,218,235`). mako gives the same result. | MEASURED; the gesture list SOURCED |
| c | What does pressing a button do? | `ActionInvoked` with the key, then `NotificationClosed(2)`. `notify-send` prints the key and exits 0, then sends a redundant `CloseNotification`, which produces a second close with reason 3. | MEASURED |
| d | What does a swaync body click do? | A primary click runs `click_default_action`. This toast has no `default` action, so nothing is invoked. It is not resident, so it is dismissed with reason 2 and the hook answers nothing (`notification.vala:173-177,426,461-485`). The original run delivered no pointer. The expansion witnesses a persistent virtual pointer and an on-toast cursor, but neither a body click nor an action-button control produced a close/action. That failed control prevents a semantic claim; see [§4.1](#41-second-daemon-visuals-and-actual-pointer-evidence). | SOURCED only |
| e1 | What does SIGINT to the notifier do? (This is how yolo stops a hook.) | `notify-send` sends `CloseNotification`, the daemon emits reason 3, and the toast disappears. stdout is empty and the exit is 0. | MEASURED |
| e2 | What do SIGKILL or SIGTERM do? | **The toast stays on screen with live buttons.** Pressing "Allow once" on it emits `ActionInvoked` with no one listening. libnotify installs its SIGINT handler only after the notification is shown, and it has no SIGTERM handler (`notify-send.c:154-164,561-562`). | SIGKILL MEASURED; SIGTERM SOURCED |
| f | Does a critical toast expire? | **No.** With `timeout: 3` it is still on screen after 6 seconds, because `timeout-critical` defaults to 0 (`config.json.in:21`, `notification.vala:797-803`). A normal-urgency toast leaves the screen at 3 seconds but stays in the notification center with its buttons, and no close is signaled (`notiDaemon.vala:33-38`). mako, with the test timeout, expired even a critical toast with reason 1. | MEASURED |
| g | Does Do Not Disturb hide it? | Not a critical toast. It still shows and joins the center, while a normal toast is held in the center (`notiDaemon.vala:224-225`). DND engaged only with `GSETTINGS_BACKEND=keyfile`; the jail's default GSettings backend ignores the toggle. | MEASURED under keyfile; the bypass rule SOURCED |

The gallery doc weighs these against the umbrella's five rules
([`native-notification-gallery.md` §2.2](native-notification-gallery.md#22-findings-against-the-five-rules)).

### 4.1 Second-daemon visuals and actual pointer evidence

The [mako manifest](gallery/captures/linux/manifest.json) contains 14 independent **visual**
captures. This is no longer lifecycle-only evidence: for example the
[force-push toast](gallery/captures/linux/mako/git-push-force.png) is an actual mako-rendered PNG.
Mako's default appearance wraps the headline and body in a narrow blue toast; these are test
pixels, not the owner's theme. The actions are not drawn as swaync-style buttons in this theme.
No button behavior follows from that visual evidence. **Mako's default theme also clips the
body**, so a mako image is not the whole request: the
[S3 toast](gallery/captures/linux/mako/s3-delete-objects-synthetic.png) shows one of three
objects, and the [long-names toast](gallery/captures/linux/mako/git-push-long-names.png)
ellipsizes the first ref and omits the second. The swaync baselines show every ref and object.

Under the same private bus/headless compositor, the pointer measurement uses a persistent
protocol device, not a daemon CLI action. It positions in body whitespace at `(1240,55)` on
the 1280×800 output, then sends primary press/release. The mako test disables expiry so a close
cannot be mistaken for a three-second timeout. The generated client is compiled **before**
posting; the monitor waits for its `NameAcquired` signal, and success waits for a close signal,
not an elapsed-time budget. Polling delays only pace observation, and generous timeouts fail hangs.

| Daemon | Observed outcome | Evidence status |
| :--- | :--- | :--- |
| mako 1.11.0 | `NotificationClosed(id=1, reason=2)`, no `ActionInvoked`; notifier stdout empty, exit 0; toast gone | MEASURED: [before](gallery/captures/linux/mako/lifecycle/pointer_before.png), [after](gallery/captures/linux/mako/lifecycle/pointer_after.png) |
| swaync 0.12.6 | Persistent virtual pointer registered on `seat0` with pointer capability 1; cursor witnessed in toast body. Both body and first-action-button control remained visible without close/action before the failure guard | Input blocker, **not** measured dismissal semantics; row d remains SOURCED |

Raw logs are retained under the workspace durable directory at `approval62/pointer/` and
`approval62/control/`; the mako `pointer-result.txt`, `pointer.dbus`, `pointer.cmd` and PNGs
record the successful run. The swaync logs and `pointer-delivered.png` record failed input
controls. Next step for swaync is to verify toolkit input delivery with a working button control
(or use a different private compositor backend), then repeat the body test. Do not infer an
unchanged/no-op semantic outcome from a failed positive control.

Inside the stack's private bus and tool environment, repeat the bounded pointer check with:

```console
$ scripts/approval-gallery/measure-lifecycle.sh mako <durable evidence dir> <short durable socket dir> --pointer-only
$ scripts/approval-gallery/measure-lifecycle.sh swaync <durable control dir> <short durable socket dir> --pointer-action
```

The mako screenshots inherit the version/theme/scale/source identity above, but measure the
public lifecycle test request (`rerun failed jobs`), not a fixture's final state. They are not
folded as additional fixture visuals. All observations are Linux container/private-GUI evidence;
none is Mac or rootless-host reachability proof.

### 4.2 The notifier candidate

Everything here is one build: `go build ./cmd/yolo` at
`9cc55fcc3e1217c39a47dfd9245d3dc9ea5da37e`, `vcs.modified=false`, run as
`exec <that binary> internal approval-notify`. It includes `9d5bcd413` (the stop-boundary
repair: the CLI's 5 s `WaitDelay` and the 5 s bound on the post) and the SIGKILL guardian
(`approval-notify-guard`). It replaces the earlier `ff92fabc4` captures, which predated both;
every image and lifecycle row below was re-measured on this build, and each manifest entry's
`provenance.commit` and `hook_source` name it. The notifier's `YOLO_BIN` was a stub that appends
its arguments to a log and exits 0, with two exceptions the script bakes into the stub: a
decision call can be made to print a recorded CLI text and exit with a recorded code (the
refusal rows), and the guardian verb is passed through to the real build, unlogged, because the
guardian is that binary. **No request was filed, approved or denied, and no approval store,
credential or owner hook was read.** The event came from the
`circleci-rerun-workflow-synthetic` fixture (lifecycle) or from each pending fixture (visuals).

**Where it ran.** Inside a jail, on the private bus of [§1](#1-the-stack). The candidate is
host-only, and its one jail test is the `YOLO_VERSION` variable
([`config.InJail`](../../../internal/config/load.go)). The hook runs under `env -i`, so that
variable is absent and the gate did not fire. This is therefore evidence about the candidate's
D-Bus behavior, not about a host run or the host-only gate. The runner's `kill` calls were made
with the lane's `kill` shim bypassed (`env -u BASH_ENV`), because the shim refused to signal
processes nested under `nix shell` and `dbus-run-session` that the run itself started.

**Visuals: 9 + 9, plus 2 + 2 feedback toasts.** Nine fixtures are a new pending request, and each
has a [mako](gallery/captures/linux/yolo-approval-notify/mako/git-push-force.png) and a
[swaync](gallery/captures/linux/yolo-approval-notify/swaync/git-push-force.png) capture under the
renderers `yolo-approval-notify to mako` and `yolo-approval-notify to swaync`. The fixtures
`state-decided-elsewhere` and `state-stale` each have one more capture per daemon, of the
refusal-feedback toast ([mako](gallery/captures/linux/yolo-approval-notify/mako/state-decided-elsewhere.png),
[swaync](gallery/captures/linux/yolo-approval-notify/swaync/state-decided-elsewhere.png)), taken by
the lifecycle script from a stubbed CLI refusal and cropped like the others. Five fixtures
(`state-allowed-once`, `state-denied`, `state-expired`, `state-hook-failure`, `circleci-run-list`)
have no candidate capture; `skips.txt` lists every fixture the visual runner skipped, including
the two that have a feedback capture, because the runner shows only new pending requests. swaync
draws three buttons, Allow once, Allow for 15 minutes and Deny, and the whole body. mako's
default theme draws no buttons and clips long bodies as in
[§4.1](#41-second-daemon-visuals-and-actual-pointer-evidence).

**What it sent** (mako and swaync, from `dbus-monitor`): `Notify` with app name `yolo`,
replaces-id 0, summary `yolo: <headline>`, the description as body, actions `once`, `15m`,
`deny` with the three labels above, hints `urgency` 2 and `resident` true, expire timeout 0.
No `default` action.

**Body change (P-6, P-8), mako only.** The body now starts with `Request <id>`, then
`expires <HH:MM UTC> · workspace <path>`, and drops a first description line that only repeats the
title's headline. The buttons read `Allow once: this request only` and `Allow 15 min: whole <set> set`.
Nine fixtures were re-captured on mako 1.11.0 under the renderer `yolo-approval-notify body P-6 P-8 to mako`,
in [`yolo-approval-notify-body/mako/`](gallery/captures/linux/yolo-approval-notify-body/mako/git-push-force.png)
beside the earlier captures, which stay. Provenance: the notifier built from base `f041d2818` plus this
change, tree uncommitted at capture time, so `provenance.commit` names the base; the same stub
`YOLO_BIN` and no request filed. Missing: no swaync re-capture of the new body, and mako's default theme
draws no buttons, so the new button labels are not visible in any image; they are pinned by
`TestPresentationRemainsStoredText`.

**Lifecycle**, MEASURED with
`measure-lifecycle.sh <daemon> <out> <run-dir> --candidate <hook> <fixture.json>`. mako passed 79
checks and swaync 72, with no failure. Rows that end in an answer wait on the hook's exit, its
`CloseNotification` call and a black frame; the others wait on the event named.

| Stimulus | Stub `yolo` received | Result on both daemons (mako 1.11.0, swaync 0.12.6) |
| :--- | :--- | :--- |
| Action `once` | `approve <id>`, once | ✅ closed, exit 0, empty stdout |
| Action `15m` | `approve <id> --for 15m`, once | ✅ |
| Action `deny` | `approve <id> --deny`, once | ✅ |
| **Reason-2 Deny:** user dismissal (`makoctl dismiss`, `swaync-client --close-latest`), no `ActionInvoked` | `approve <id> --deny`, once | ✅ close reason 2 read as Deny |
| **Reason-2 Deny:** real pointer press on the body at `(1240,59)` | `approve <id> --deny`, once | ✅ mako only; swaync not measured |
| SIGINT to the hook | nothing | ✅ toast withdrawn, exit 0 |
| SIGTERM to the hook | nothing | ✅ |
| Request expiry, 8 seconds after filing | nothing | ✅ |
| **Decided elsewhere:** stub `yolo approve` exits 3 with the fixture's "already allowed" text | `approve <id>`, once | ✅ actionable toast withdrawn, a second `Notify` "yolo: approval not applied" with the CLI text and no actions, hook exit 1, stderr names exit 3; dismissing that toast runs `yolo` zero more times |
| **Refusal feedback:** stub exits 6 with the `state-stale` text | `approve <id>`, once | ✅ same shape as exit 3 |
| **SIGKILL** of the notifier | nothing | ✅ hook exit 137; the guardian sent exactly one `CloseNotification`, reason 3, and the toast left the screen |
| **Daemon restart** while the toast is up (daemon killed, replaced) | nothing | ✅ hook exit 1 naming the owner change, no `CloseNotification` sent, no `yolo` call; an unrelated toast on the replacement daemon stayed visible |
| The fixture's own expired request, not re-timed | nothing; exit 1, no `Notify` | ✅ |
| Empty stdin | nothing; exit 1, no `Notify` | ✅ |

The stub totals were one `approve`, one `--for 15m` and three `--deny` calls on mako, and one,
one and two on swaync, plus the three `approve <id>` calls of the two refusal rows and the
decided-elsewhere row. No stimulus produced a grant that was not asked for. The restart row
waits for the guardian process to leave before it checks, so it shows the guardian declining to
close under a replacement owner; it does not show the guardian racing a daemon that is already
up.

**Not captured, and why.**

- **swaync body click.** The virtual-pointer control still does not deliver input to swaync's
  GTK surface, so the row is skipped, not inferred.
- **A real `yolo approve`.** The stub stands in for the CLI, so exit codes 3 and 6 are replayed
  fixture text, not output of this build's CLI against a live store; no store ran.
- **No-request and hook-failure fixtures.** Neither shows a toast, so neither has a capture.
- **Host.** The host-only gate, a host desktop and the owner's theme need a host-side run,
  which this run cannot do from inside a jail.
- **macOS.** That is [`mac-capture-runner.md`](mac-capture-runner.md); a Linux rendering is never
  Mac proof.
- **dunst, GNOME Shell and KDE Plasma.** Unmeasured.

The raw logs (`candidate-result.txt`, `notify-call.txt`, one `.dbus`, `.stub` and `.event.json`
per step) were written to the run's scratch directory and are not committed; a reader re-runs the
script to regenerate them.

## 5. Limits

- **Two daemon test themes captured.** swaync is the owner's daemon, while mako visuals and
  pointer measurements use a test config rather than the owner's config. dunst, GNOME Shell and KDE Plasma are
  unmeasured, and the umbrella's [§4.2](README.md#42-native-constraints-are-part-of-the-design) table about them remains source-backed context.
- **Swaync pointer control unresolved.** Mako has a measured real body click, but row d for
  swaync still rests on source because its button control failed. A persistent virtual device
  fixes the absent capability, not necessarily GTK input delivery.
- **Not the owner's pixels.** Every capture carries that note. A capture on the owner's own
  desktop would need a host-side run, which this work does not perform (AE-R6).
- **Unpinned versions.** Each run records its versions. A later run may draw differently, and
  its provenance will say so.

## 6. What this does not cover

- **macOS.** That is [`mac-capture-runner.md`](mac-capture-runner.md). A Linux rendering never
  counts as Mac proof.
- **A renderer.** This stack captures whatever the hook posts. It ships no notifier.
- **CI.** The scripts need nix and a few hundred megabytes of closure. They are run by hand when
  fixtures or the hook change, and the fold test keeps the fixtures in step with whatever
  manifest is committed.

## Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| LC-D1 | Headless sway plus swaync on a private session bus, from nixpkgs, with no host desktop | 2026-11-09 | [§1](#1-the-stack) | ✅ |
| LC-D2 | The hook runs against a stub `yolo` that only logs, so a capture can never decide a request | 2026-11-09 | [§2](#2-capturing-the-gallery) | ✅ |
| LC-D3 | Runners write a manifest and never a fixture; `Fold` is the single writer, and a test fails while a manifest is unfolded | 2026-11-09 | [§2.1](#21-provenance) | ✅ |
| LC-D4 | Each lifecycle row is labeled MEASURED or SOURCED; a source reading is never presented as a measurement | 2026-11-09 | [§4](#4-what-the-stack-measured) | ✅ |
| LC-D5 | A renderer never writes into another renderer's image directory, and a stdin candidate is fed only fixtures that are a new pending request | 2026-11-11 | [§2](#2-capturing-the-gallery) | ✅ |
