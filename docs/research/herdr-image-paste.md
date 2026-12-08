---
title: "herdr image paste in a jail: herdr types a host path the jail cannot see"
date: 2026-11-30
status: accepted
stage: DECIDED
tags: [research, herdr, paste, images, mounts]
summary: "When herdr bridges an image paste, its server saves the image to its own temporary folder on the host and types that file's path into the pane. A jailed agent gets a path to a folder the jail cannot see, so the paste does nothing. Herdr has no clipboard protocol that reaches the program in the pane, and the agents read images with host clipboard tools a jail cannot reach, so the kitty protocol is not a way through. The smallest fix is a read-only mount of herdr's folder at the same path in the jail. Designer decision HIP-D1 (2026-12-02, reversible by the owner) settles OQ-HIP1 for Option B: the user adds the mount via user config and the user guide documents it once M1–M3 confirm it, with no yolo or herdr code change."
next: "Run M1–M3 in a real herdr pane; once confirmed, add the herdr mount recipe to userguide/guides/image-paste.md per HIP-D1"
---

# herdr image paste in a jail: herdr types a host path the jail cannot see

**Status:** 2026-12-02 (audited at `4f93d09c7`). Research and settled decision; nothing built.
herdr evidence was read from its source at commit `e8d7d97` (2026-11-20).
[OQ-HIP1](#OQ-HIP1) is settled 2026-12-02 as designer decision [HIP-D1](#HIP-D1) (reversible by
the owner). The owner reported the symptom: pasting an image into a jailed agent in a herdr pane
"keeps adding the image in /tmp on the host". Nothing has been run in a herdr pane for this doc
([§6](#6-what-is-unmeasured)).

> **In short.** herdr saves a pasted image to a file on the host and types its path. The jail cannot
> see that folder. Mounting the folder read-only at the same path in the jail makes the typed path
> work, with no change to yolo or herdr; the user adds that mount in user config ([HIP-D1](#HIP-D1)).

**Needs your ruling:** None. [OQ-HIP1](#OQ-HIP1) is settled in the
[Decision Ledger](#4-decision-ledger) as designer decision [HIP-D1](#HIP-D1) (reversible by the
owner).

**Reads with:** [image paste in a jail](../reference/image-paste.md) (`CURRENT`; yolo's own
mechanism for the same problem, and `yolo paste`, which works on every backend),
[herdr agent integration](../reference/herdr-agent-integration.md) (the shipped `herdr` pack),
[herdr integration](../reference/herdr-integration.md).

## 1. What herdr does with a pasted image

**Defined terms.**

- **Image bridge** *(herdr's mechanism; the name is coined here)*: herdr's client reads an image and
  sends its bytes to herdr's server, which saves the image and types its path into the pane.
- **Staging folder**: where herdr's server saves the image.

The steps:

1. **The trigger.** You press Ctrl+V with an image on the clipboard, or drop an image file on the
   terminal. The key is herdr's `keys.remote_image_paste` setting, which defaults to Ctrl+V. An empty
   bracketed paste counts too.
2. **Only for a server that is not local.** The bridge runs only when the client is attached to a
   herdr server that is not on this machine (`endpoint_accepts_local_images` and
   `should_bridge_clipboard_image_paste`, `src/client/clipboard_images.rs`). With a local server the
   key goes to the pane unchanged.
3. **The client reads the image.** It uses the platform's clipboard reader (`read_clipboard_image`),
   or reads the dropped file, and sends the bytes to the server (`src/client/mod.rs`).
4. **The server saves it.** It writes
   `<temp dir>/herdr-clipboard-images-<uid>/client-<id>-clipboard-<time>-<n>.<ext>`
   (`src/server/clipboard_image.rs`). `<temp dir>` is the server process's `TMPDIR`, else `/tmp`.
   The folder is mode 0700 and each file 0600. Files older than 24 hours are deleted at the next
   paste.
5. **The server types the path.** It sends the file's path to the pane as a paste
   (`paste_client_clipboard_image_path`, `src/server/headless.rs`). Every agent yolo ships attaches
   an image whose path is pasted to it ([image paste](../reference/image-paste.md#how-each-agent-attaches-a-pasted-image)).

**Why it fails in a jail.** The path is real on the host. A jail has its own `/tmp` and sees none of
the host's, so the agent is handed a path that does not exist where it runs.

## 2. Why the kitty protocol is not a way through

- **herdr passes no clipboard protocol to the pane.** OSC 5522, kitty's clipboard protocol, appears
  only in herdr's vendored copy of Ghostty's terminal parser (`vendor/libghostty-vt`), and nothing
  in herdr's own code (`src/`) handles it.
- **The agents do not use one.** Claude Code, pi and the others read a pasted image by running a
  host clipboard tool (`wl-paste`, `xclip`, `osascript`;
  [image paste](../reference/image-paste.md#how-each-agent-attaches-a-pasted-image)). None of those reaches the host clipboard from inside
  a jail, and yolo's design deliberately gives the jail no clipboard
  ([image paste](../reference/image-paste.md#how-the-paste-arm-works)).

So a path to a file the jail can read is the only form in which an image reaches a jailed agent.

## 3. The fix: mount herdr's staging folder at the same path

A read-only mount of the staging folder at its own path makes the path herdr types resolve inside
the jail. It needs no change to yolo or herdr. A read-only mount may land outside `/ctx`; only a
read-write one must land under `/ctx/` (`internal/config/mounts.go`, `ParseMountElement`;
`yolo config-ref`, `mounts`).

With uid 1000 and herdr's server on the default `/tmp`, the user adds the entry to user config with:

```bash
yolo config add mounts '{ host = "/tmp/herdr-clipboard-images-1000", at = "/tmp/herdr-clipboard-images-1000", mode = "ro", optional = true }' --user
```

which writes:

```toml
mounts = [
  { host = "/tmp/herdr-clipboard-images-1000", at = "/tmp/herdr-clipboard-images-1000", mode = "ro", optional = true },
]
```

**Who adds the mount ([HIP-D1](#HIP-D1)).** The user adds this entry; yolo ships no pack mount or
host `/tmp` directory creation for it. Once [M1–M3](#6-what-is-unmeasured) confirm the path and
attach behavior in a real herdr pane, [`userguide/guides/image-paste.md`](../../userguide/guides/image-paste.md)
documents the `yolo config add mounts` command, the login `mkdir -m 700 -p` gap-closer, the
`TMPDIR` caveat, and the cross-project visibility trade-off. Putting the mount in a `herdr` pack
instead is rejected for now: no `herdr` pack ships yet
([herdr agent integration](../reference/herdr-agent-integration.md#OQ-HR6)), pack `reads-host` and
`mount` contributions only accept host-home-relative sources landing under `/ctx`
(`internal/packdecl/contributes.go:751, 2749`) rather than absolute `/tmp` paths with UID/`TMPDIR`
expansion or host `/tmp` `mkdir`, M1 is still unmeasured, and cross-project visibility of pasted
images is better left as an explicit user opt-in.

**Per-setup behavior.** On `podman-self` and `apple-container-self` (1.1.0+, and podman-on-macOS
when the VM shares `/tmp`), the read-only bind mounts the staging folder at the same path inside
the jail. On Seatbelt setups (`seatbelt-self`, `seatbelt-yolo-account`), `mounts` links into
`$YOLO_CONTEXT_DIR` and skips an `optional = true` entry whose `at` is outside `/ctx` or overlaps
`/tmp`. `yolo host` is unconfined and already sees the host `/tmp`.

**What it costs.**

- **The folder must exist before the jail starts.** herdr creates it at the first bridged paste, and
  a reboot clears `/tmp`. With `optional = true` a missing folder is skipped, so a jail started
  before the first paste does not see it until it restarts. Running
  `mkdir -m 700 -p /tmp/herdr-clipboard-images-$(id -u)` at login removes that gap.
- **Every jail sees every image pasted through herdr in the last 24 hours,** not only those pasted
  into its own pane. They are images you chose to paste, kept read-only, but a jail for one project
  can read an image pasted into another.
- **A server with its own `TMPDIR`** saves elsewhere, and the mount has to name that path.

**The alternative, a path rewrite in yolo's terminal proxy.** The proxy sees every paste. When a
paste is only the path to an image file outside the workspace, it would copy the image into the
project's `.yolo/paste/`, as `yolo paste` does, and pass the paste on with the path the jail sees.
That would also fix drag-and-drop and any terminal that pastes files the same way, and it would show
each jail only its own pastes. But it is new code, and it reverses a non-goal of the
[image paste reference](../reference/image-paste.md#non-goals) ("Drag-and-drop of a host file … a different
feature"). The owner called it "too fancy" on 2026-11-28, so it is recorded here and not proposed.

## 4. Decision Ledger

| ID | Decision | Date | Section |
| :--- | :--- | :--- | :--- |
| <a id="HIP-D1"></a><a id="OQ-HIP1"></a>**HIP-D1 ([OQ-HIP1](#OQ-HIP1))** | *Designer decision (2026-12-02, reversible by the owner).* **Option B — the user adds the read-only mount in user config, and the user guide documents it once M1–M3 confirm the symptom.** Works today with no yolo or herdr code change (`internal/config/mounts.go` already allows read-only mounts outside `/ctx`), keeps 24-hour cross-project paste visibility an explicit user opt-in, and avoids inventing pack-manifest support for absolute `/tmp` mounts, UID/`TMPDIR` expansion, and host `/tmp` `mkdir` for an unmeasured case. Rejected alternative: **A** (a `herdr` pack declares the mount and creates the folder at launch — no `herdr` pack ships yet, pack manifests only support host-home-relative `/ctx` mounts, M1 is unmeasured, and it would silently expose every herdr paste across jails). | 2026-12-02 | [§3](#3-the-fix-mount-herdrs-staging-folder-at-the-same-path) |

## 5. Open questions

None. Every filed question is settled in the [Decision Ledger](#4-decision-ledger)
([OQ-HIP1](#OQ-HIP1) / [HIP-D1](#HIP-D1) is a designer decision from 2026-12-02 that the owner may
overturn).

## 6. What is unmeasured

| # | Measurement | Decides |
| :--- | :--- | :--- |
| M1 | Paste an image into a jailed agent in a herdr pane and read the path it receives. A path under `herdr-clipboard-images-<uid>` confirms herdr wrote it; anything else means another program did, most likely the terminal | Whether [§3](#3-the-fix-mount-herdrs-staging-folder-at-the-same-path) fixes the reported case at all |
| M2 | Whether the owner's herdr client counts as attached to a server that is not local. [§1](#1-what-herdr-does-with-a-pasted-image) step 2 says the bridge does not run otherwise | Why the bridge runs in the owner's setup |
| M3 | Launch a jail with the mount and paste an image | That the agent attaches the image, unblocking the user-guide entry in [`userguide/guides/image-paste.md`](../../userguide/guides/image-paste.md) ([HIP-D1](#HIP-D1)) |
