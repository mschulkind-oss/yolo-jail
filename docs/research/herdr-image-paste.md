---
title: "herdr image paste in a jail: herdr types a host path the jail cannot see"
date: 2026-11-30
status: in-review
stage: DESIGN
tags: [research, herdr, paste, images, mounts]
summary: "When herdr bridges an image paste, its server saves the image to its own temporary folder on the host and types that file's path into the pane. A jailed agent gets a path to a folder the jail cannot see, so the paste does nothing. Herdr has no clipboard protocol that reaches the program in the pane, and the agents read images with host clipboard tools a jail cannot reach, so the kitty protocol is not a way through. The smallest fix is a read-only mount of herdr's folder at the same path in the jail. One ruling is owed: who adds that mount."
next: "Measure M1 (which program writes the /tmp file the owner sees), then rule OQ-HIP1"
---

# herdr image paste in a jail: herdr types a host path the jail cannot see

**Status:** 2026-11-30. Research; nothing here is built. herdr evidence was read from its source at
commit `e8d7d97` (2026-11-20). The owner reported the symptom: pasting an image into a jailed agent
in a herdr pane "keeps adding the image in /tmp on the host". Nothing has been run in a herdr pane
for this doc ([§5](#5-what-is-unmeasured)).

> **In short.** herdr saves a pasted image to a file on the host and types its path. The jail cannot
> see that folder. Mounting the folder read-only at the same path in the jail makes the typed path
> work, with no change to yolo or herdr.

**Needs your ruling:** [OQ-HIP1](#OQ-HIP1).

**Reads with:** [image paste in a jail](../design/image-paste.md) (yolo's own design for the same
problem, and `yolo paste`, which works today), [herdr integration](herdr-integration.md).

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
   an image whose path is pasted to it ([image paste §2.1](../design/image-paste.md#21-how-each-agent-gets-a-pasted-image)).

**Why it fails in a jail.** The path is real on the host. A jail has its own `/tmp` and sees none of
the host's, so the agent is handed a path that does not exist where it runs.

## 2. Why the kitty protocol is not a way through

- **herdr passes no clipboard protocol to the pane.** OSC 5522, kitty's clipboard protocol, appears
  only in herdr's vendored copy of Ghostty's terminal parser (`vendor/libghostty-vt`), and nothing
  in herdr's own code (`src/`) handles it.
- **The agents do not use one.** Claude Code, pi and the others read a pasted image by running a
  host clipboard tool (`wl-paste`, `xclip`, `osascript`;
  [image paste §2.1](../design/image-paste.md#21-how-each-agent-gets-a-pasted-image)). None of those reaches the host clipboard from inside
  a jail, and yolo's design deliberately gives the jail no clipboard
  ([image paste §3](../design/image-paste.md#3-the-recommendation-type-the-path-dont-open-a-channel)).

So a path to a file the jail can read is the only form in which an image reaches a jailed agent.

## 3. The fix: mount herdr's staging folder at the same path

A read-only mount of the staging folder at its own path makes the path herdr types resolve inside
the jail. It needs no change to yolo or herdr. A read-only mount may land outside `/ctx`; only a
read-write one must land under it (`yolo config-ref`, `mounts`).

With uid 1000 and herdr's server on the default `/tmp`, the entry in the user config is:

```toml
mounts = [
  { host = "/tmp/herdr-clipboard-images-1000", at = "/tmp/herdr-clipboard-images-1000", mode = "ro", optional = true },
]
```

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
[image paste design](../design/image-paste.md) ("Drag-and-drop of a host file … a different
feature"). The owner called it "too fancy" on 2026-11-28, so it is recorded here and not proposed.

## 4. Open question

1. 💬 <a id="OQ-HIP1"></a>**OQ-HIP1: Who adds the mount of herdr's staging folder?**

   The mount in [§3](#3-the-fix-mount-herdrs-staging-folder-at-the-same-path) works for anyone who
   writes it. The question is whether yolo writes it.

   - **A — A `herdr` pack declares it.** No such pack ships yet; one is proposed in
     [herdr agent integration](../design/herdr-agent-integration.md#OQ-HR6). Whoever selects it gets image paste in herdr
     panes with nothing to write. The pack also creates the folder at launch, so it always exists.
     The cost is that every jail sees the last day's herdr pastes.
   - **B — The user adds it.** The user guide documents the mount entry, and yolo ships nothing. Each
     user who wants it decides about the cross-project visibility.

   <!-- vantage: oq id=OQ-HIP1 leaning="B until M1 confirms herdr is what writes the file; then A, since a herdr user wants paste to work." -->

   _Leaning:_ B until M1 confirms herdr is what writes the file; then A, since a herdr user wants
   paste to work.

   **Answer:**
   > _(empty — fill in when decided)_

## 5. What is unmeasured

| # | Measurement | Decides |
| :--- | :--- | :--- |
| M1 | Paste an image into a jailed agent in a herdr pane and read the path it receives. A path under `herdr-clipboard-images-<uid>` confirms herdr wrote it; anything else means another program did, most likely the terminal | Whether [§3](#3-the-fix-mount-herdrs-staging-folder-at-the-same-path) fixes the reported case at all |
| M2 | Whether the owner's herdr client counts as attached to a server that is not local. [§1](#1-what-herdr-does-with-a-pasted-image) step 2 says the bridge does not run otherwise | Why the bridge runs in the owner's setup |
| M3 | Launch a jail with the mount and paste an image | That the agent attaches the image |
