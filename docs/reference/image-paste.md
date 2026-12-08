---
title: "Image paste in a jail — the keypress fetches the image, and the agent gets a path"
status: accepted
stage: CURRENT
verified: 2026-12-08
verified_commit: e4c5e9878
covers:
  - internal/clipimage/
  - internal/cli/paste.go
  - internal/ttyproxy/pastekey.go
  - internal/ttyproxy/platform_darwin.go
  - internal/ttyproxy/platform_linux.go
  - internal/ttyproxy/ttyproxy.go
  - internal/config/imagepaste.go
  - internal/cli/run/imagepaste.go
  - internal/cli/run/proxy_unix.go
  - internal/cli/run/macosuserarm.go
  - internal/cli/run/housekeeping.go
  - internal/prune/prunecmd.go
  - integration/imagepaste_test.go
  - integration/macosuserpasteboard_test.go
  - userguide/guides/image-paste.md
tags: [ttyproxy, clipboard, paste, images, security, macos-user]
summary: "How yolo delivers a host clipboard image to any shipped agent inside a jail without giving the jail a clipboard channel: the host terminal proxy intercepts an exact Ctrl+V while bracketed paste is active, reads and re-encodes the host clipboard image as a fresh PNG under <workspace>/.yolo/paste/, and types its in-jail path into the agent as a bracketed paste; host `yolo paste` provides the same path-paste flow on every backend."
---

# Image paste in a jail — the keypress fetches the image, and the agent gets a path

**Status:** Verified 2026-12-08 against `e4c5e9878`. Unit-tested on Linux and cross-compiled for
`darwin/arm64` and `darwin/amd64`; `TestLaunchDisclosesImagePasteState` pins the launch disclosure
line on Linux. **Unverified:** macOS runtime behavior and real-terminal/real-agent measurements
M1–M6 (see [Unverified and unmeasured](#unverified-and-unmeasured)). Designer decisions
[PA-D14](#PA-D14)–[PA-D16](#PA-D16) (2026-12-02) settled [OQ-PA1](#OQ-PA1)–[OQ-PA3](#OQ-PA3) and
remain reversible by the owner.

The authority for an image paste is the user's keypress, and yolo already holds that keypress on
the host before the jail sees it. Rather than handing the jail a clipboard channel (which would
give an agent a standing read of copied passwords), the host-side terminal proxy sees an exact
Ctrl+V press, reads the host clipboard's image itself, decodes and re-encodes it as a fresh PNG
under `<workspace>/.yolo/paste/`, and types that file's in-jail path into the agent as a bracketed
paste. Every surveyed agent attaches an image whose path is pasted to it, so one mechanism covers
all shipped agents, Codex and Copilot included. A host command, `yolo paste`, provides the same
path-paste flow without the proxy on every backend.

**Clipboard reader** — `internal/clipimage.Reader`, the single host-side component that knows
`wl-paste`, `xclip`, and `osascript` and returns one image or nothing. **Paste store** —
`<workspace>/.yolo/paste/`, a flat workspace directory of re-encoded PNGs readable in the jail
through the workspace bind. **Paste arm** *(coined here)* — the terminal proxy's Ctrl+V
interception path joining the key to the reader and store. **Bracketed-paste gate** *(coined
here)* — the rule that the paste arm fires only while the program in the jail has DEC private mode
2004 (bracketed paste) enabled.

**Reads with:** [`ctrl-z-and-the-tty-proxy.md`](ctrl-z-and-the-tty-proxy.md) (the proxy this
extends), [`loophole-transport.md`](loophole-transport.md) (the channel this deliberately does not
use), [`host-run-mailbox.md`](host-run-mailbox.md) (the same "host writes into `.yolo/`, jail
reads the workspace bind" pattern), [`report-tiers.md`](report-tiers.md) (non-suppressible launch
disclosure), [`happy-path-principle.md`](happy-path-principle.md) (every refusal names the next
step), and [Paste an Image into the Agent](../../userguide/guides/image-paste.md) (the user guide).

| Part | Lives in |
| :--- | :--- |
| Host clipboard reader, image checks, PNG re-encode, paste store, retention | `internal/clipimage` (`reader.go`, `image.go`, `store.go`) |
| Fallback host verb `yolo paste` | `internal/cli` (`paste.go`, `dispatch.go`) |
| Pure exact-Ctrl+V matcher and bracketed-paste output tracker | `internal/ttyproxy` (`pastekey.go`) |
| Off-loop paste callback dispatch and ordered input queuing | `internal/ttyproxy` (`ttyproxy.go`, `platform_linux.go`, `platform_darwin.go`) |
| User-scope-only `image_paste` config key | `internal/config` (`imagepaste.go`, `workspacescope.go`) |
| Session probe, launch disclosure, `launch.log` records, end-of-session summary | `internal/cli/run` (`imagepaste.go`, `proxy_unix.go`, `macosuserarm.go`) |
| Launch housekeeping and `yolo prune` sweeps for `.yolo/paste/` | `internal/cli/run/housekeeping.go`, `internal/prune/prunecmd.go` |
| Launch disclosure test and `seatbelt-yolo-account` pasteboard probe (M1) | `integration/imagepaste_test.go`, `integration/macosuserpasteboard_test.go` |

---

## Non-goals

- **Text paste.** The terminal's own paste (Ctrl+Shift+V, Cmd+V) already delivers text as a
  bracketed paste into the jail and keeps working unchanged.
- **Copy-out** (jail to host clipboard). Agents use OSC 52 for that, which the terminal handles.
- **Drag-and-drop of a host file.** A dropped host path does not exist in the jail; that is path
  translation, a separate feature.
- **Non-image clipboard formats**: files, rich text, HTML.
- **A general clipboard for programs in the jail.** `xclip -o` in a jail keeps failing.

## Goals and invariants

- **P1. Every agent yolo ships.** Claude Code, Codex, Copilot CLI, opencode, pi, agy, `omp`
  (`oh-omp`), and `muse-code` (`muse`). `kilo` and `cerebras` install no program and have no paste.
- **P2. The user's keypress is the authority.** An image crosses only because a human pressed the
  paste key on the host terminal at that moment (or ran `yolo paste` on the host).
- **P3. The agent alone cannot read the host clipboard.** Nothing in the jail can ask for the
  clipboard at any time.
- **P4. Nothing but images crosses.** No text, no file lists, no metadata; only pixels the host has
  decoded and re-encoded.
- **P5. Every stop names the next step** ([happy path principle](happy-path-principle.md)), and
  **every crossing is disclosed** ([no-quiet-mode ruling](report-tiers.md#why-its-this-way)).

## How each agent attaches a pasted image

Surveyed at the 2026-10-09 research pass (Claude Code 2.1.296, Codex 0.162.1, Copilot CLI 1.0.92,
opencode 1.18.35, pi 1.0.1, agy 1.2.9):

| Agent | Paste key | Where the bytes come from on Linux | Attaches a pasted image path? |
| :--- | :--- | :--- | :--- |
| Claude Code | Ctrl+V | runs `xclip` or `wl-paste` | yes: an absolute path ending `.png`/`.jpg`/`.gif`/`.webp` |
| Codex | Ctrl+V, Ctrl+Alt+V | in-process X11/Wayland (arboard) | yes (`handle_paste_image_path`) |
| Copilot CLI | Ctrl/Alt/Super+V | in-process clipboard library | yes: a bracketed path becomes an `[image]` attachment |
| opencode | Ctrl+V | runs `wl-paste`, then `xclip` | yes |
| pi | Ctrl+V | runs `wl-paste` or `xclip` | its own paste inserts a temp path as text, which it reads |
| agy | Ctrl+V | runs `wl-paste`/`xclip` (arguments unverified) | unverified ([M3](#unverified-and-unmeasured)) |
| omp (`oh-omp`) | Ctrl+V (unverified) | unverified | unverified ([M3](#unverified-and-unmeasured)) |
| muse-code (`muse`) | Ctrl+V (unverified) | unverified | unverified ([M3](#unverified-and-unmeasured)) |

On macOS, Claude Code and opencode run `osascript` for `«class PNGf»`; pi, Codex, and Copilot use
NSPasteboard in-process. No agent implements OSC 5522 (kitty's clipboard protocol). Because Codex
and Copilot read the clipboard in-process, faking `xclip`/`wl-paste` cannot reach them, whereas
every verified agent attaches an image whose path is pasted to it.

## How the paste arm works

On an interactive host terminal session running under `internal/ttyproxy`:

1. The user presses Ctrl+V.
2. The proxy sees a stdin chunk that is **exactly** that one key ([Forged-keystroke defense](#forged-keystroke-defense)).
3. If the program in the jail has bracketed paste enabled ([The chord and the bracketed-paste gate](#the-chord-and-the-bracketed-paste-gate)),
   the proxy invokes `Observer.OnImagePaste` off the pump loop (waking the loop via `eventfd` on
   Linux or a non-blocking pipe on Darwin). Subsequent stdin chunks are queued in order while jail
   output keeps flowing.
4. When the host clipboard holds a valid image, the callback decodes and re-encodes it as a new PNG
   ([Checks and re-encoding](#checks-and-re-encoding)), writes it atomically into
   `<workspace>/.yolo/paste/` ([The paste store](#the-paste-store)), logs one record to
   `launch.log`, and returns the file's in-jail path. The proxy writes
   `ESC[200~` + `<in-jail path>` + `ESC[201~` to the pty **instead of** the Ctrl+V key, then flushes
   any held input.
5. When there is no image or any step fails, the proxy forwards the original Ctrl+V bytes unchanged
   and flushes the held input.

**Pure vs. effectful split.** Key matching (`isExactPasteKey`) and bracketed-paste mode tracking
(`bracketedPasteTracker`) are pure state transitions in `internal/ttyproxy/pastekey.go`. Clipboard
reading, image validation and re-encoding, atomic store writes, `launch.log` records, and
end-of-session summaries live in `internal/cli/run/imagepaste.go`; `internal/ttyproxy` never imports
`internal/clipimage`.

**Not a loophole.** A [loophole](loophole-system.md) is a host capability the jail calls through a
mediated channel. Here the jail calls nothing; the image arrives only through the user's own
keystrokes on the host terminal.

## The chord and the bracketed-paste gate

The paste arm consumes Ctrl+V **only** when all three hold; otherwise the key is forwarded byte for
byte:

1. The stdin read is **exactly** one Ctrl+V press (`isExactPasteKey`).
2. **Bracketed paste is on** in the session's pty: the proxy has observed `CSI ? <params> h` with
   parameter `2004` and no later `CSI ? <params> l` with `2004` or `ESC c`.
3. **The host clipboard holds an image** that passes all checks and saves cleanly.

A program that enables bracketed paste promises to treat bracketed text as pasted data rather than
commands, preventing path injection into modes such as vim Normal mode. bash (readline) and vim
also enable bracketed paste, so while an image is on the host clipboard, Ctrl+V in bash or vim
types the image's path instead of quoting the next character or starting block visual mode; with
text or nothing on the clipboard, Ctrl+V forwards unchanged ([PA-D15](#PA-D15)).

**On by default, with a user-scope off switch ([PA-D16](#PA-D16)).** The top-level boolean config
key `image_paste` defaults to `true` (`internal/config/imagepaste.go`). Setting
`image_paste = false` in `~/.config/yolo-jail/config.toml` (`yolo config set --user image_paste false`)
disables the paste arm. `image_paste` is user-scope only and refused in workspace config (and not
inherited into nested launches) so a repository cannot silently re-enable host key interception.

**Other chords.** Codex's Ctrl+Alt+V and Copilot's Alt/Super+V are forwarded unchanged. There is no
configurable chord in v1 ([PA-D4](#PA-D4)).

## Forged-keystroke defense

Because jail output reaches the host terminal unfiltered, an adversary in the jail can try to make
the terminal emit replies on stdin.

### Exact single-key chunk matching

`isExactPasteKey` (`internal/ttyproxy/pastekey.go`) matches a stdin read only if its entire
contents are one of:

- the raw control byte `0x16`;
- kitty keyboard protocol `CSI 118 ; <mods> u` or `CSI 118 ; <mods>:<event> u`, Ctrl only (lock
  modifiers masked), press or repeat;
- xterm modifyOtherKeys `CSI 27 ; <mods> ; 118 ~`, Ctrl only.

A Ctrl+V inside a larger chunk is **never** matched (unlike Ctrl-Z, which is stripped wherever it
appears so a session cannot wedge):

- **Terminal replies** (cursor reports `…R`, device attributes `…c`, window reports `…t`, OSC 52
  replies `ESC ] 52 ;`) are not any of the three encodings. Xterm's ENQ answerback is empty by
  default.
- **Bracketed text pastes** arrive wrapped in `ESC[200~ … ESC[201~`, so even a clipboard holding
  the single byte `0x16` arrives as a larger chunk and does not match.
- **Key-release events** (kitty `:3`) never match, so one press produces one paste.

### Bounded blast radius

Even a successful forgery could only read an image already on the user's clipboard, write a
re-encoded PNG into the workspace the jail already owns, type a visible path, and leave an
end-of-session count ([Disclosure and failure paths](#disclosure-and-failure-paths)).

## Per backend

| Backend | Terminal proxy | Paste arm | Fallback |
| :--- | :--- | :--- | :--- |
| Linux `podman-self` | `internal/ttyproxy` (`platform_linux.go`, `proxy_unix.go`) | active (fresh and attach) | `yolo paste` |
| macOS `podman-self` | `internal/ttyproxy` (`platform_darwin.go`, `proxy_unix.go`) | built (unverified on a Mac) | `yolo paste` |
| macOS `apple-container-self` | `internal/ttyproxy` (`platform_darwin.go`, `proxy_unix.go`) | built (unverified on a Mac) | `yolo paste` |
| `seatbelt-self` (macos-user, run-as-you) | `MacosUserArm.RunSession` via `runMacosUserProxy` (`macosuserarm.go`, `proxy_unix.go`) | built (unverified on a Mac); pasteboard already denied | `yolo paste` |
| `seatbelt-yolo-account` (macos-user, `_yolojail`) | `MacosUserArm.RunSession` via `runMacosUserProxy` | built (unverified on a Mac); close pasteboard at once if M1 finds it open ([PA-D14](#PA-D14)) | `yolo paste` |
| `yolo host` | none | none: the agent reads the host clipboard natively | — |

**macos-user pasteboard isolation.** `seatbelt-self` is `(deny default)` and explicitly denies
`(global-name "com.apple.pasteboard.1")` (`internal/macosuser/seatbeltdeny.go:1016`) as well as
launchd's per-user listener sockets, so P3 holds there. `seatbelt-yolo-account` is `(allow default)`
(`internal/macosuser/seatbelt.go:177`) with no mach-lookup deny; whether `_yolojail` inherits a
bootstrap namespace that reaches the user's pasteboard is measured by [M1](#unverified-and-unmeasured).
If M1 finds it open, `seatbeltProfile` denies `(global-name "com.apple.pasteboard.1")` immediately
([PA-D14](#PA-D14)).

## Fallback on every backend: `yolo paste`

`yolo paste [--setup NAME]` (`internal/cli/paste.go`) is a host-only command run from inside a
workspace. It:

1. reads the host clipboard image with `internal/clipimage.Reader` and applies the same checks;
2. writes the re-encoded PNG atomically into `<workspace>/.yolo/paste/`;
3. prints the in-jail path for the setup a launch in that workspace would select (`--setup`
   overriding: `/workspace/.yolo/paste/<name>` for container setups, the host path for Seatbelt
   setups and `yolo host`, [PA-D12](#PA-D12)); and
4. replaces the host clipboard with that path as text (`wl-copy`, `xclip`, or `pbcopy`) so the
   user's next ordinary paste (Cmd+V, Ctrl+Shift+V) attaches the image ([PA-D9](#PA-D9)).

Running `yolo paste` inside a jail or outside a workspace refuses with the next step.

## Clipboard reader, normalization, and paste store

### Reading the host clipboard

`internal/clipimage/reader.go` is the single place that invokes host clipboard tools:

| Host | First choice | Fallback | Neither |
| :--- | :--- | :--- | :--- |
| Linux, `WAYLAND_DISPLAY` set | `wl-paste --list-types`, then `wl-paste --type <type>` | X11 below, only if `DISPLAY` is set and `wl-paste` is not on PATH ([PA-D12](#PA-D12)) | reader off |
| Linux, `DISPLAY` set | `xclip -selection clipboard -t TARGETS -o`, then `-t <type> -o` | — | reader off |
| Linux, no display | — | — | reader off ("no graphical session") |
| macOS | `osascript -e 'the clipboard as «class PNGf»'`, parsing `«data PNGf<hex>»` directly ([PA-D11](#PA-D11)) | — | reader off (`osascript` missing from PATH) |

- **Type preference:** `image/png`, then `image/jpeg`, then `image/gif`. Other image types alone
  (webp, bmp, tiff) are refused with "copy it as PNG". On macOS, `«class PNGf»` coerces TIFF
  screenshots to PNG.
- **No version gates:** whichever `wl-paste`, `xclip`, or `osascript` is on the host PATH is used.
- **Deadline:** `clipimage.Deadline` = **2 seconds** for the whole clipboard read.
- **Session probe:** `Reader.Probe()` runs once at session start and drives the launch disclosure
  line.

### Checks and re-encoding

`clipimage.Normalize` (`internal/clipimage/image.go`, [PA-D5](#PA-D5)) enforces:

| Check | Limit / rule | On failure |
| :--- | :--- | :--- |
| Raw bytes read | `MaxBytes` = **32 MiB** (applied to hex on macOS, [PA-D11](#PA-D11)) | refused: too large |
| Dimensions from header before decode | `MaxPixels` = **40,000,000 pixels** | refused: too large |
| Full decode via Go stdlib (`image/png`, `image/jpeg`, `image/gif`) | must succeed | refused: not an image |
| Output | a **fresh PNG** encoded from decoded pixels | — |

Re-encoding guarantees P4: EXIF, GPS, embedded color profiles, and trailing data are stripped, and
Go's memory-safe stdlib decoders bound the cost of a hostile clipboard payload without adding any
external dependency.

### The paste store

`internal/clipimage/store.go` ([PA-D6](#PA-D6)):

- **Location:** `<workspace>/.yolo/paste/`, one flat directory per workspace (git-ignored with
  `.yolo`, readable in the jail through the workspace bind).
- **Name:** `<YYYYMMDDTHHMMSSZ>-<8 random hex>.png`, collision-free across concurrent sessions.
- **Atomic write:** written to a temporary file in the store directory and renamed before the path
  is typed.
- **In-jail path:** `clipimage.InJailPath(jailWorkspace, name)`, using the workspace mount
  destination handed in by the launcher (`/workspace` on container backends, the host workspace
  path on Seatbelt setups and `yolo host`).
- **Retention:** files older than **7 days** (`MaxAge`) are removed, and beyond **200 files**
  (`MaxFiles`) the oldest go first. Sweeps run in `yolo paste` ([PA-D13](#PA-D13)), launch
  housekeeping (`reapWorkspacePastes` in `internal/cli/run/housekeeping.go`), and `yolo prune`
  (`internal/prune/prunecmd.go`).
- **`workspace_readonly`:** does not block writes because the host writes to `.yolo/paste/`, not
  the jail.

## Bracketed-paste tracking, tmux, attach, and SSH

- **Output tracking (`bracketedPasteTracker` in `internal/ttyproxy/pastekey.go`):** observes the
  jail's output stream without delaying or modifying bytes. `CSI ? <params> h` containing `2004`
  sets the bit; `CSI ? <params> l` containing `2004` or `ESC c` clears it. Up to `bpTailCap` (16)
  trailing bytes are carried across reads so split sequences are still recognized. Initial state is
  off.
- **tmux inside the jail:** tmux enables bracketed paste toward the proxy exactly when its active
  pane enables it and forwards the brackets to that pane, so the gate tracks the active pane with
  no tmux-specific code.
- **Host tmux:** forwards Ctrl+V as a key; the proxy injects into the jail's pty directly.
- **Attach:** each attaching session runs its own proxy, paste arm, and bracketed-paste bit,
  sharing `<workspace>/.yolo/paste/` safely.
- **SSH:** with no display, the reader is off and the launch says so; with X11 forwarding,
  `DISPLAY` reads the remote user's clipboard.

## Disclosure and failure paths

- **At launch** (`prepareImagePaste` in `internal/cli/run/imagepaste.go`), one non-suppressible
  line ([`OQ-RO3`](report-tiers.md#why-its-this-way)):
  - active: `image paste: Ctrl+V with an image on the host clipboard saves it to .yolo/paste/ and types its path (<tool>)`
  - disabled by user config: `image paste: off — disabled by image_paste = false in user config; run yolo config set --user image_paste true to re-enable`
  - no graphical session: `image paste: off — no graphical session (DISPLAY and WAYLAND_DISPLAY unset)`
  - no reader on Linux: `image paste: off — no clipboard reader on this host; install wl-clipboard (wl-paste) or xclip`
  - no reader on macOS: `image paste: off — no clipboard reader on this host (osascript is not on PATH); add /usr/bin to PATH`
- **Per paste:** one line in `<workspace>/.yolo/logs/launch.log` with timestamp, file name, source
  MIME type, PNG byte count, and dimensions. Never printed mid-session into a raw terminal
  ([PA-D7](#PA-D7)).
- **At session end** (`reportSummary`), after the terminal is restored, one summary line when at
  least one image was pasted, plus one line per refusal naming its next step.

Every failure path forwards the original Ctrl+V key unchanged ([PA-D8](#PA-D8)):

| Failure | What the user sees | Key |
| :--- | :--- | :--- |
| No reader or disabled at launch | launch's `image paste: off` line | forwarded |
| Bracketed paste off | nothing | forwarded |
| Clipboard holds text or nothing | agent's own "no image" handling | forwarded |
| Read past 2 s deadline, too large, undecodable, unsupported type | end-of-session refusal line with next step | forwarded |
| Store write fails (disk full, permissions) | end-of-session line naming the store path | forwarded |
| Second Ctrl+V while one is in flight | queued and handled in order after the first | per its own result |

## Unverified and unmeasured

All code for Linux and Darwin is built and unit-tested (Darwin cross-compiled for `darwin/arm64`
and `darwin/amd64`). The following real-host, macOS, and real-terminal/agent measurements remain
unverified:

| ID | Measurement | Why |
| :--- | :--- | :--- |
| M1 | From a `seatbelt-yolo-account` sandbox session, read the pasteboard (`pbpaste`, `osascript` for `«class PNGf»`). `TestMacosUserPasteboardProbe` in `integration/macosuserpasteboard_test.go` logs one `MEASUREMENT` line per method on macOS CI; a human must repeat it from a real Terminal session (CI runners are not logged-in Aqua sessions) | Decides whether [PA-D14](#PA-D14)'s `(global-name "com.apple.pasteboard.1")` deny must be added to `seatbeltProfile` |
| M2 | Common terminals (kitty, Ghostty, WezTerm, foot, Alacritty, GNOME Terminal, iTerm2, Terminal.app) with only an image on the clipboard: verify Ctrl+V arrives as one chunk rather than being intercepted by the terminal | Validates single-chunk assumption in `isExactPasteKey` |
| M3 | All eight shipped agents (Claude Code, Codex, Copilot CLI, opencode, pi, agy, `omp`, `muse-code`) in a jail: verify each turns bracketed paste on and attaches a bracketed paste of `/workspace/.yolo/paste/x.png` (especially agy, Copilot, `omp`, and `muse-code`) | Validates P1 end to end |
| M4 | Per backend (rootless podman uid map, Apple Container virtiofs, macos-user account): verify the jail can read a host-written file in `.yolo/paste/` | Validates paste store permissions across backends |
| M5 | Kitty CSI-u and xterm modifyOtherKeys encodings of Ctrl+V arrive as one chunk | Validates escape-sequence matching in real terminals |
| M6 | `wl-paste --list-types` and `xclip … TARGETS` for screenshots from common tools; `«class PNGf»` from a macOS screenshot | Validates reader type preference |

---

## Why it's this way

### Why a typed path instead of a clipboard loophole

Three alternatives were rejected ([PA-D2](#PA-D2)):

- **Armed clipboard loophole (Option B / B+X):** `xclip`/`wl-paste` intercept shims calling a host
  daemon armed briefly after Ctrl+V cannot reach Codex or Copilot (which read X11/Wayland/NSPasteboard
  in-process) without running a private in-jail X server per jail. It also opens a jail-callable
  channel that a polling agent can race during every armed window, and requires a new `cmd/` client
  binary, host daemon, and per-session arming socket.
- **Per-read host approval (Option C):** requires a host doorbell and asks the user to confirm in a
  second place a paste they just requested with Ctrl+V.

Typing the path of a host-written PNG has no jail-to-host request channel at all (P3 holds by
construction) and covers every agent with one mechanism ([fill-the-matrix principle](fill-the-matrix-principle.md)).

### Why consuming Ctrl+V is compatible with the Ctrl-C forwarding ruling

The 2026-09-19 ruling forwarded Ctrl-C because stealing it took away line-clearing and
interruption that worked inside the jail. Inside a jail, every agent's own Ctrl+V handler tries to
read an unreachable clipboard and reports "no image". Consuming Ctrl+V only when bracketed paste is
on and an image is present delivers what the user pressed the key for without triggering a spurious
error from the agent's own handler; forwarding it in every other case preserves native behavior.

### Decision ledger

| ID | Decision | Date | Status |
| :--- | :--- | :--- | :--- |
| <a id="PA-D1"></a>PA-D1 | The proxy types the saved image's in-jail path; no clipboard channel into the jail | 2026-10-09 | Built (`ttyproxy.Observer.OnImagePaste`, `run.prepareImagePaste`) |
| <a id="PA-D2"></a>PA-D2 | The armed clipboard loophole (B, B+X) and per-read approval (C) are rejected | 2026-10-09 | — |
| <a id="PA-D3"></a>PA-D3 | Ctrl+V is consumed only for one exact key chunk, with bracketed paste on and an image present; else forwarded | 2026-10-09 | Built (`ttyproxy.isExactPasteKey`, `bracketedPasteTracker`) |
| <a id="PA-D4"></a>PA-D4 | Only Ctrl+V triggers; no configurable chord in v1 | 2026-10-09 | Built (`ttyproxy.isExactPasteKey`) |
| <a id="PA-D5"></a>PA-D5 | The host decodes and re-encodes every image as PNG; PNG, JPEG, and GIF accepted; 32 MiB and 40 MP caps | 2026-10-09 | Built (`clipimage.Normalize`) |
| <a id="PA-D6"></a>PA-D6 | Store at `<workspace>/.yolo/paste/`, atomic writes, 7-day and 200-file retention | 2026-10-09 | Built (`clipimage.Save`, `Sweep`/`SweepApply`, housekeeping, `yolo prune`) |
| <a id="PA-D7"></a>PA-D7 | Nothing printed mid-session; per-paste lines go to `launch.log`, refusals to an end-of-session summary | 2026-10-09 | Built (`run.imagePasteSession`) |
| <a id="PA-D8"></a>PA-D8 | Every failure forwards the original key | 2026-10-09 | Built (`ttyproxy.proxyLoop` `completePaste`) |
| <a id="PA-D9"></a>PA-D9 | `yolo paste` is the fallback on every backend and replaces the clipboard with the path | 2026-10-09 | Built (`internal/cli/paste.go`) |
| <a id="PA-D10"></a>PA-D10 | Darwin gets the arm by porting the proxy's input path, not by a darwin-only mechanism | 2026-10-09 | Built (`ttyproxy/platform_darwin.go`, `run/proxy_unix.go`, `run/macosuserarm.go`) |
| <a id="PA-D11"></a>PA-D11 | The macOS reader parses `osascript`'s printed `«data PNGf<hex>»` result instead of writing a temporary file; the cap applies to the hex (twice the bytes) | 2026-11-06 | Built (`clipimage.Reader.readMac`) |
| <a id="PA-D12"></a>PA-D12 | `yolo paste` prints the path for the setup a launch in that workspace would select (`--setup` overriding); on Linux, X11 is the fallback only when `wl-paste` is not on PATH, not when it answers "no image" | 2026-11-06 | Built (`pasteJailWorkspace`, `clipimage.Reader.readTool`) |
| <a id="PA-D13"></a>PA-D13 | Retention runs after each `yolo paste` in addition to launch housekeeping and `yolo prune` | 2026-11-06 | Built (`pasteMain`, `reapWorkspacePastes`, `prunecmd.go`) |
| <a id="PA-D14"></a><a id="OQ-PA1"></a>**PA-D14 ([OQ-PA1](#OQ-PA1))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — close `seatbelt-yolo-account`'s pasteboard at once if M1 finds it open**, without waiting for the darwin proxy port. `seatbelt-self` already denies `(global-name "com.apple.pasteboard.1")` (`internal/macosuser/seatbeltdeny.go:1016`); an open pasteboard in `seatbelt-yolo-account` is a standing read of copied passwords (violating P3), and `yolo paste` covers image paste in the interim. Rejected alternative: **B** (wait for the darwin paste arm). | 2026-12-02 | Conditional on [M1](#unverified-and-unmeasured) |
| <a id="PA-D15"></a><a id="OQ-PA2"></a>**PA-D15 ([OQ-PA2](#OQ-PA2))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — consume Ctrl+V in bash and vim when bracketed paste is on and an image is on the host clipboard.** Ctrl+V is the one key every agent documents; with text or nothing on the clipboard Ctrl+V forwards unchanged, and an accidental paste in bash or vim is visible and undone in one keystroke. Rejected alternatives: **B** (a yolo-only chord such as Ctrl+Shift+V collides with terminals' text-paste binding); **C** (both chords). | 2026-12-02 | Built (`ttyproxy.isExactPasteKey`) |
| <a id="PA-D16"></a><a id="OQ-PA3"></a>**PA-D16 ([OQ-PA3](#OQ-PA3))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — the paste arm is on by default, disclosed at every launch, with user-scope-only `image_paste = false` in TOML to turn it off** (`yolo config set --user image_paste false`; refused in workspace config so a repo cannot re-enable host key interception). Rejected alternative: **B** (off by default). | 2026-12-02 | Built (`config.ImagePaste`, `run.prepareImagePaste`) |
