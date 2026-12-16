---
title: "Claude's sign-ins in a Mac's Keychain at yolo host: edit one entry of Claude's own item, or leave it alone"
date: 2026-11-12
status: accepted
stage: DECIDED
next: "Wire darwin Claude Keychain sources into host status reporting, then run the remaining live macOS checks and end-to-end verification before marking built"
depends-on: []
tags: [design, macos, keychain, claude, mcp, oauth, credentials, yolo-host]
summary: "On a Mac, host Claude keeps its login and its MCP sign-ins in one login-Keychain item, so the one MCP sign-in that Linux yolo host adopts from ~/.claude/.credentials.json has nothing to adopt from there. This design keeps the Linux mechanism and changes only the store adapter: the launcher reads Claude's own Keychain item through /usr/bin/security, which the item already trusts, and writes back one mcpOAuth entry with the same command Claude itself uses, under Claude's own write lock (OQ-KH1 A). Within security -i's 4,032-byte stdin cap the write goes on stdin; above the cap yolo matches Claude's own behavior and falls back to security's argv (OQ-KH2 C)."
vantage:
  status-chip: true
---

# Claude's sign-ins in a Mac's Keychain at `yolo host`

**Status:** 2026-12-16 (audited against `3846258a0`). [OQ-KH1](#OQ-KH1) (Option A) and
[OQ-KH2](#OQ-KH2) (Option C) were ruled 2026-12-07 ([Decision Ledger](#decision-ledger)). Core
slices `kh1` (`1fbc1e48e` `SourceAdapter` and `KeychainSourceStore`), `kh2` (`cfe51e652`
`mcpauthdaemon` Keychain adoption/status test), and `kh3` (`af2fc933c` darwin `yolo host`
Keychain session, probe, and disclosure) are built on trunk. **Remaining code gap before `BUILT`:**
`run.HostHeaderShare` (`internal/cli/run/mcpauthheader.go`) still populates `share.Sources` only
on Linux, so `yolo mcp-auth status` on macOS (`internal/cli/mcpauthstatus.go` via
`mcpauthdaemon.ReadHostStatus`) cannot yet name Claude's Keychain item per
[§3.7](#37-what-done-looks-like) item 1 (tracked as Task `kh3b` in
[`claude-keychain-at-host-plan.md`](claude-keychain-at-host-plan.md#task-kh3b-wire-darwin-claude-keychain-source-into-hostheadershare-and-host-status)).
**UNMEASURED on macOS:** live Mac checks [W-KH1](#w-kh1) (with host Claude signed in to Slack),
[W-KH2](#w-kh2) step 2 (darwin Claude binary), and [§3.7](#37-what-done-looks-like) end-to-end
verification have not yet been run on macOS. Claude's storage code was read from the Claude Code
2.1.323/2.1.325 bundles installed in this jail (its JavaScript is the same on every platform;
[KE3](#KE3)); Keychain facts come from the
[2026-10-25 Mac session](../plans/runbooks/mac-claude-login-session.md#what-the-table-abbreviates-the-2026-10-25-lab-report-retired-into-this-section),
the 2026-11-13 Mac lab runs below, and [Appendix A](#appendix-a-evidence).

> **In short.** The one MCP sign-in at a Mac's `yolo host` is the Linux mechanism with a second
> store adapter: Claude keeps its MCP sign-ins in one Keychain item that already trusts
> `/usr/bin/security`, so yolo reads it and writes back one entry exactly as Claude does, under
> Claude's own lock ([OQ-KH1](#OQ-KH1)). Writes up to `security -i`'s 4,032-byte stdin cap go on
> stdin; above the cap, yolo matches Claude's own behavior and falls back to `security`'s argv
> ([OQ-KH2](#OQ-KH2)).

**Why it matters.** [OQ-MA10](mcp-auth-sharing.md#OQ-MA10) put the one MCP sign-in at `yolo host`
on Linux by default and left the Mac unsupported until this design exists. Before this design, a
Mac user who signed in to Slack in host Claude saw the launch say the one sign-in was not kept
there; `yolo host -- claude` on macOS now runs the Keychain session adapter on trunk (`af2fc933c`),
while `yolo mcp-auth status` host reporting still needs darwin source wiring.

**The shape.** One new *Keychain source store* beside the file source of the
[MCP sign-in broker](mcp-auth-sharing.md#93-adopting-a-sign-in-an-agent-already-has); the
broker's adoption, refresh and sign-out rules are unchanged ([§3](#3-the-design)).

**Cost.** yolo writes into another program's Keychain item, a narrow named exception to yolo's
own-item rule ([§3.4](#34-what-yolo-never-does)), and when an item exceeds the 4,032-byte stdin
cap it falls back to `security`'s argv as Claude itself does ([OQ-KH2](#OQ-KH2)), briefly exposing
the hex payload to same-user processes for the length of that call.

**Start at [§2](#2-what-claude-does-on-a-mac):** Claude's own Keychain path decides everything
after it.

**Needs your ruling:** None. [OQ-KH1](#OQ-KH1) and [OQ-KH2](#OQ-KH2) were ruled 2026-12-07 and
compacted into the [Decision Ledger](#decision-ledger).

**Reads with:** [`mcp-auth-sharing.md`](mcp-auth-sharing.md) (the broker this adds a store to, and
[§10](mcp-auth-sharing.md#10-parity-every-backend-and-notch)'s Mac row it closes),
[`keychain-from-a-jail.md`](keychain-from-a-jail.md) (the container route to the host keychain,
and the rule that its host half touches no item without yolo's marker),
[`claude-login-without-interception.md`](claude-login-without-interception.md#CL-D27) (the host
Claude *login*, which this design leaves where CL-D27 put it), and the build hand-off plan,
[`claude-keychain-at-host-plan.md`](claude-keychain-at-host-plan.md) (`kh1`–`kh3` built on trunk;
darwin host status wiring `kh3b` and live Mac checks [W-KH1](#w-kh1)–[W-KH2](#w-kh2) and
[§3.7](#37-what-done-looks-like) remain).

---

## 1. Scope

**In scope:** the one MCP sign-in ([`sign_in = "once"`](mcp-auth-sharing.md#93-adopting-a-sign-in-an-agent-already-has))
for `yolo host -- claude` on macOS, where host Claude's store is its Keychain item.

**Not in scope** (non-goals):

- **Claude's login (`claudeAiOauth`).** Host Claude keeps its own login
  ([OQ-NC7](../plans/notch-convergence.md#7-decision-ledger)); the opt-in credential view moves
  the whole store to a file yolo manages and already hides the view's Keychain item from Claude
  ([CL-D27](claude-login-without-interception.md#CL-D27),
  [the Mac follow-ups](mac-claude-lab-followups.md)). Nothing here reads, writes or refreshes
  `claudeAiOauth`; a write-back carries it through byte-for-byte.
- **A host view.** With the credential view switched on, host Claude's store is a file, and the
  tier follows the view's own rules ([ID-16](mcp-auth-sharing-plan.md#id-16)), not this design.
- **Other agents' Keychain stores.** Codex stays on its own store by
  [OQ-MA6](mcp-auth-sharing.md#decision-ledger); Copilot's macOS MCP sign-ins stay `unsupported`
  ([§10](mcp-auth-sharing.md#10-parity-every-backend-and-notch)).
- **Jails and macos-user.** Every container jail runs Linux Claude on a file, and macos-user's
  Claude uses its bridge file ([ID-20](mcp-auth-sharing-plan.md#id-20)).
- **A Claude yolo did not launch.** As on Linux ([ID-21](mcp-auth-sharing-plan.md#id-21)), the
  tier runs only for the length of a `yolo host -- claude` session.

### 1.1 Terms

| Term | Meaning | Origin |
| :--- | :--- | :--- |
| **Claude's item** | The generic-password item in the user's login Keychain that holds host Claude's whole secure storage, `Claude Code-credentials` by default | Claude Code ([KE1](#KE1)) |
| **Keychain source store** | The broker's adapter that reads and writes one `mcpOAuth` entry inside Claude's item. Not a keychain yolo owns, and not a sealed file | *(coined here)* |
| **stdin cap** | The longest `security -i` command line yolo will send, 4032 bytes, the threshold Claude itself uses ([KE4](#KE4)) | *(coined here)* |

## 2. What Claude does on a Mac

Read from the 2.1.323 bundle unless marked; [W-KH1](#w-kh1) to [W-KH3](#w-kh3) confirm each on a Mac.

1. **One item holds the whole store.** Claude's secure storage is one JSON object, `claudeAiOauth`
   and `mcpOAuth` together, read and written whole ([KE2](#KE2)). On macOS that object is one
   Keychain item; that `mcpOAuth` sits in it is INFERRED ([W-KH1](#w-kh1) lists its top-level keys).
2. **Its name follows the config directory.** Service `Claude Code-credentials` when neither
   `CLAUDE_SECURESTORAGE_CONFIG_DIR` nor `CLAUDE_CONFIG_DIR` is set; otherwise that name plus `-`
   and the first eight hex digits of the SHA-256 of the directory. Account: `$USER` if it is
   `[a-zA-Z0-9._-]+`, else `claude-code-user` ([KE1](#KE1)).
3. **It trusts `/usr/bin/security`.** Claude creates and reads the item through `security`, and the
   item's access list holds only `security`, so any same-user process reads it with no dialog
   (SOURCED, [KE5](#KE5)).
4. **It writes through `security -i`, then the argv.** `add-generic-password -U -a … -s … -X <hex>`
   goes on stdin when the command is at most 4032 bytes, and on the argv otherwise ([KE4](#KE4)).
   Hex doubles the JSON, so stdin carries a store of at most about 1.9 KB. [W-KH3](#w-kh3)
   measured that `security -i` cuts a command line at 4,095 characters and **silently stores the
   truncated value** while exiting 1.
5. **Every write takes the file lock, Keychain or not.** Each read-modify-write runs inside one
   wrapper that takes `<storage dir>/.storage-write.lock` (proper-lockfile, ten retries, stale
   after 15 s), skipped only for a diskless launch ([KE2](#KE2); confirmed on Linux, where 2.1.325
   defines the skip's condition as `function K(){return Gt()}function Gt(){return
   n().host.launchOptions.diskless()}`, registers it as `isDiskless:()=>K()`, and nulls the
   plain-text fallback path with the same `K` in `QTe(){return K()?null:P4()}`; the Mac's minified
   names differ, so the Mac's [W-KH2](#w-kh2) step 2 confirms its own). The storage dir is `CLAUDE_SECURESTORAGE_CONFIG_DIR`, else
   the config dir, `~/.claude` by default.
6. **Reads are cached for 30 s**, and a write re-reads first, so a write never starts from a stale
   cache ([KE2](#KE2)).

**What follows:** yolo shares Claude's lock, opens no dialog, and holds nothing Claude does not
already expose to every same-user process ([OQ-KH1](#OQ-KH1)). Above the 4,032-byte stdin cap,
yolo matches item 4's argv fallback ([OQ-KH2](#OQ-KH2)).

## 3. The design

### 3.1 The component

The [ID-21](mcp-auth-sharing-plan.md#id-21) host session (the broker's poll while
`yolo host -- claude` runs, then one last pass) gains a second source store on darwin. Everything
above the store is the broker's, unchanged: matching, the adoption check, moving the refresh token
out, the single refresher, write-back after each refresh, sign-out, the audit log.

| Operation | File source (Linux) | Keychain source (macOS) |
| :--- | :--- | :--- |
| Identify | the store directory | the service and account of [§2](#2-what-claude-does-on-a-mac) item 2, from the launched Claude's environment |
| Lock | `<dir>/.storage-write.lock` | the same lock, in the storage dir of [§2](#2-what-claude-does-on-a-mac) item 5 |
| Read | parse the file | `security find-generic-password -a <account> -s <service> -w`, stdout only |
| Write | temp file, `fsync`, rename | one `add-generic-password -U -a <account> -s <service> -X <hex>` on `security -i`'s stdin within the 4,032-byte stdin cap, or on `security`'s argv above it (matching Claude, [OQ-KH2](#OQ-KH2)) |
| Record's `source_dir` ([ID-18](mcp-auth-sharing-plan.md#id-18)) | the directory | the item, named by service and account, so a jail's bridge file never counts as this store |

**A write is a read-modify-write of one `mcpOAuth` entry, under the lock.** Every other key,
`claudeAiOauth` included, is carried through unchanged, as on Linux. The write is byte-for-byte the
command Claude issues for the same item, so the item's access list is whatever Claude's own
writes leave it.

### 3.2 Reads, outcomes and sign-out

| `security` result | Meaning to the broker |
| :--- | :--- |
| exit 0, JSON object | a clean read (`SourceParsed`): an entry missing from `mcpOAuth` (or an absent `mcpOAuth` member) signs that server out everywhere ([OQ-MA4](mcp-auth-sharing.md#decision-ledger)) |
| exit 0, not a JSON object | unparsed (`SourceMalformed`): never written, never a sign-out ([ID-12](mcp-auth-sharing-plan.md#id-12)) |
| exit 44, item not found | absent (`SourceAbsent`): never a sign-out (matching an absent file under [OQ-MA4](mcp-auth-sharing.md#decision-ledger), [KE6](#KE6)), and not a Keychain failure: polling keeps checking in case Claude later creates the item |
| exit 36 (no dialog allowed), 51, 128, timeout, anything else | unreadable (`SourceUnavailable`): never a sign-out, and the session stops reading the Keychain ([§3.3](#33-failure-paths)) |

### 3.3 Failure paths

- **Locked Keychain at launch.** The first read may raise macOS's unlock dialog while the user is
  at the terminal. It waits up to 2 minutes, as the existing host Keychain read does. Unanswered,
  denied, or with no window server (an SSH session, exit 36): the launch prints one line and the
  tier is off for this session; the poll does not ask again, so no dialog returns every 30 s.

  ```text
  yolo host: MCP one sign-in is off for this session: macOS did not unlock your login keychain (Claude Code-credentials). slack signs in on its own until the next `yolo host -- claude`.
  ```

- **Lock held.** Claude's lock is taken as [ID-12](mcp-auth-sharing-plan.md#id-12) takes it; a pass
  that cannot take it skips the write and retries at the next poll.
- **Item too large.** yolo checks the exact command bytes (newline included) against the 4,032-byte
  stdin cap *before* invoking `security -i`: a write that would exceed the cap is never sent to
  `security -i` (never relying on `security -i` to fail cleanly, because [W-KH3](#w-kh3) proved it
  silently stores truncated bytes past 4,095 characters while exiting 1). Above the cap, yolo
  matches Claude's own behavior and invokes `security add-generic-password -U -a <account> -s
  <service> -X <hex>` on the argv ([OQ-KH2](#OQ-KH2)).
- **Item disappears between read and write.** `-U` would recreate it; the write therefore re-reads
  under the lock and writes only when the item is still present.
- **Claude's config dir changed mid-session.** Not possible: the identity is fixed from the
  launched Claude's environment at session start.

### 3.4 What yolo never does

- Never puts a secret, or the hex of one, on an argv when the write fits within the 4,032-byte
  stdin cap; above that cap, [OQ-KH2](#OQ-KH2) carves out one explicit exception for Claude's item
  so yolo matches Claude's own `security` fallback (the general
  [KC rule](keychain-from-a-jail.md#33-the-host-side-the-doorway-into-the-real-keychain) still
  holds everywhere else).
- Never reads, writes or deletes any Keychain item other than the launched Claude's own, and
  never lists the Keychain. This is the second named exception to "only items yolo created",
  after the host Copilot's login item ([KC-D17](keychain-from-a-jail.md#KC-D17)).
- Never deletes Claude's item, and never creates one that was absent.
- Never adds an application to the item's access list, and never calls Security.framework itself
  ([OQ-KH2](#OQ-KH2)).
- Never runs at a host launch of any program but Claude, or when the credential view is on.

### 3.5 Disclosure

The ID-21 start line (`internal/cli/hostmcponce.go`) is reused with the store named, never a value:

```text
yolo host: MCP one sign-in: slack signs in once for every jail and host session on this machine. yolo takes claude's sign-in over from Claude Code in your login keychain (Claude Code-credentials) and refreshes it while claude runs, and once more when it ends, writing only that server's entry, under claude's own lock; so this launch stays resident instead of exec'ing claude. Follow it with `yolo audit --service mcp-auth`
```

### 3.6 Existing state

A Mac with Claude signed in to Slack has a full `mcpOAuth` entry, refresh token included. The
first session adopts it and removes that refresh token from Claude's item, exactly as Linux does
to `~/.claude/.credentials.json`. A Claude the user later starts without yolo then has no refresh
token for that server and asks for a sign-in once its access token expires (12 hours for Slack);
that sign-in is adopted at the next `yolo host -- claude`. This is the Linux cost, unchanged.

### 3.7 What done looks like

1. On a Mac with host Claude signed in to Slack, `yolo host -- claude` prints the line of
   [§3.5](#35-disclosure), and `yolo mcp-auth status` names the item as the record's source.
2. After the first pass, [W-KH1](#w-kh1)'s key listing shows the Slack entry without
   `refreshToken`, and `claudeAiOauth` unchanged.
3. Codex in a jail uses the same Slack sign-in.
4. For items within the 4,032-byte stdin cap, no `security` process shows the item's contents on
   its argv; items above the cap use `security`'s argv fallback without triggering `security -i`
   truncation.
5. No macOS dialog appears at any launch on an unlocked Keychain.

### 3.8 Alternatives considered

| Alternative | Verdict |
| :--- | :--- |
| Move host Claude's whole store to a file (the credential view, or a private store seeded from the item) | Rejected for this design: the view changes whose *login* host Claude uses, which is CL-D27's opt-in, not this tier's; a private seeded store forks the user's login into two refreshers |
| A `security` shim on host Claude's PATH that fails the Keychain so Claude falls back to its file | Rejected: it moves the user's login out of the Keychain, which [OQ-MA6](mcp-auth-sharing.md#decision-ledger)'s reason forbids: do not relax another program's store |
| Call Security.framework directly (no cgo, dynamic import) | Rejected under [OQ-KH2](#OQ-KH2): would add macOS access-list prompts per `yolo` build; yolo matches Claude's argv fallback above the stdin cap instead |

### 3.9 Risks

| Risk | Mitigation |
| :--- | :--- |
| Claude does not take the lock for a Keychain write on macOS ([§2](#2-what-claude-does-on-a-mac) item 5 is confirmed on Linux; the Mac's own build is not yet read) | [W-KH2](#w-kh2) reads the darwin build; if it does not, a write races Claude's and the tier stays off at a Mac host until a new design |
| A Claude update renames the item or changes its encoding | A read that does not parse is never written and never a sign-out ([§3.2](#32-reads-outcomes-and-sign-out)) |
| Typical items exceed the stdin cap, so the argv fallback runs often | Above the 4,032-byte stdin cap, yolo matches Claude's argv fallback ([OQ-KH2](#OQ-KH2)); [W-KH1](#w-kh1) measures the real size |

## 4. Open questions

None. [OQ-KH1](#OQ-KH1) and [OQ-KH2](#OQ-KH2) were ruled 2026-12-07 and compacted into the
[Decision Ledger](#decision-ledger).

## Mac checks

For the owner's Mac agent, on any main commit at or after the one that adds this document: no yolo
code is involved yet. Each measures Claude's own behavior and changes no Keychain item but
[W-KH3](#w-kh3)'s throwaway. Never print a secret: every command below prints names, keys or byte
counts only.

### W-KH1

**Item identity, contents and size.** Settles [§2](#2-what-claude-does-on-a-mac)
items 1 to 3 and measures how often [OQ-KH2](#OQ-KH2)'s argv fallback fires. **Setup:** host Claude signed in, and signed in to
Slack through its plugin (`/mcp` in a host `claude`). If Slack is not signed in, the agent records
that and stops; the sign-in is the owner's, at the Mac.

1. Name the item:

   ```sh
   security find-generic-password -s 'Claude Code-credentials' | grep -E '"(svce|acct)"'
   ```

   Expected: `"svce"<blob>="Claude Code-credentials"` and an `"acct"` line with your user name,
   with no dialog.
2. Its size in bytes:

   ```sh
   security find-generic-password -s 'Claude Code-credentials' -w | wc -c
   ```

3. Its top-level keys and its `mcpOAuth` keys, never values:

   ```sh
   security find-generic-password -s 'Claude Code-credentials' -w | python3 -c 'import json,sys; d=json.load(sys.stdin); print(sorted(d)); print(sorted(d.get("mcpOAuth",{})))'
   ```

   Expected: a list containing `claudeAiOauth` and `mcpOAuth`, then one key starting
   `plugin:slack:slack|`. If `json.load` fails, record the first 16 characters' class only
   (`hex` or `other`) and stop.

**Report:** the three outputs and the Claude version (`claude --version`). **Decides:** whether
[§2](#2-what-claude-does-on-a-mac) items 1–3 hold; the byte count against the 1.9 KB limit shows
whether [OQ-KH2](#OQ-KH2)'s argv fallback fires in typical use.

*Run 2026-11-13 on 2.1.325* (lab report): the item is named as expected and is 560 bytes, with keys `['claudeAiOauth']` and no `mcpOAuth`: host Claude is not signed in to Slack, so the witness stops at its setup.

### W-KH2

**Claude takes its file lock around a Keychain write.** Settles
[§2](#2-what-claude-does-on-a-mac) item 5 by reading the darwin build. Do not use
`command -v claude`: on a Mac that runs `yolo host` it finds yolo's host wrapper
(`~/.local/share/yolo-jail/bin/wrap/claude`), a shell script, and running it starts a whole
`yolo host` launch. The real binary is the one yolo installed under the host floor:

**Step 1.** Locate it, newest first:

```sh
B="$(ls -t ~/.local/share/yolo-jail/host-floor/programs/claude/*/home/.local/share/claude/versions/* | head -1)"
```

```sh
echo "$B"; "$B" --version
```

Expected: a path of the shape
`…/host-floor/programs/claude/<gen>/home/.local/share/claude/versions/<ver>`, then
`<ver> (Claude Code)`.

**Step 2.** Read the lock call, the import of its guard, and the guard's definition, with a Python byte
search (ugrep calls the patterns too complex, and macOS `grep` caps a repetition at 255):

```sh
python3 -I - "$B" <<'EOF'
import re, sys
b = open(sys.argv[1], 'rb').read()
I = rb'[\w$]+'
m = re.search(rb'if\(await ' + I + rb',(' + I + rb')\(\)\)return await ' + I + rb'\.run\(!0,' + I + rb'\);.{0,120}?"\.storage-write"', b)
if not m:
    sys.exit('no guarded .storage-write lock call found')
g = m.group(1)
print('1 guard:', b[m.start():m.end()].decode())
s = b.rfind(b'// @bun @bytecode', 0, m.start())
imp = re.search(rb'import\{[^}]*\b' + re.escape(g) + rb'\b[^}]*\}from"([^"]*)"', b[s:m.start()])
print('2 import:', imp.group(0).decode() if imp else 'none (the guard is defined in its own chunk)')
for d in re.finditer(rb'function ' + re.escape(g) + rb'\(\)\{return (' + I + rb')\(\)\}function (' + I + rb')\(\)\{return [^}]{0,80}\}', b):
    print('3 definition:', d.group(0).decode())
for d in re.finditer(rb'isDiskless:\(\)=>' + re.escape(g) + rb'\(\)', b):
    print('4 binding:', b[d.start():d.end()].decode())
EOF
```

Expected, as in the Linux build of 2.1.325 (minified names other than the guard's differ
between builds and versions):

```text
1 guard: if(await r,K())return await Be.run(!0,e);let a=…;await se().mkdir(a);let s=await …(…(a,".storage-write"
2 import: import{F,ge,K}from"/$bunfs/root/chunk-….js"
3 definition: function K(){return …()}function …(){return n().host.launchOptions.diskless()}
4 binding: isDiskless:()=>K()
```

Line 3 must end `launchOptions.diskless()}`. `no guarded .storage-write lock call found` means
the guard is not there.

**Report:** the path, the version line and the four lines, verbatim (they hold code, no secret).
**Decides:** if the guard is not there, or line 3 does not end in `launchOptions.diskless()`, the
lock is skipped for something other than a diskless launch, [§3.9](#39-risks)'s first risk is real,
and the design stops.

*Run 2026-11-13 on 2.1.325* (lab report): **the guard is there**, `if(await r,K())return await Be.run(!0,e)` before the `.storage-write` lock; the variable is `Gje`, and the chunk imports `{F,K}`. As written the commands fail: `command -v claude` is yolo's host wrapper, and both ugrep and macOS grep reject the patterns.

*Linux half, read 2026-11-13 on 2.1.325* (`~/.local/share/claude/versions/2.1.325` in the jail, `2.1.325 (Claude Code)`, read with the Python search above): **`K` is the diskless-launch check.** The lock call at byte 303909903 reads `if(await r,K())return await Be.run(!0,e)`, the same guard the Mac read; its chunk imports `import{F,ge,K}from"/$bunfs/root/chunk-r3adsed5.js"` and defines no `K` of its own. The one chunk in the binary that exports a `K` (it exports `F`, `K` and `ge` among 788 names) defines, at byte 300829639, `function K(){return Gt()}function Gt(){return n().host.launchOptions.diskless()}`, and registers `isDiskless:()=>K()`. The credentials chunk (the one that starts `import{F,K}from…`) uses the same `K` as `function QTe(){return K()?null:P4()}`, which is the plain-text fallback being nulled that [§2](#2-what-claude-does-on-a-mac) item 5's inference rested on. 2.1.323 reads the same way (`function K(){return on()}function on(){return n().host.launchOptions.diskless()}`). The Linux and darwin builds of 2.1.325 minify other names differently (Linux `J3r` and `chunk-r3adsed5`, the Mac's `Gje` and `chunk-m8nhymg4`), so the Mac's own `K` is confirmed only by step 2's line 3 on the Mac.

### W-KH3

**`security -i`'s stdin limit, on a throwaway item.** Settles the stdin cap.

```sh
for n in 1900 2100; do h=$(head -c $n /dev/zero | tr '\0' 'a' | xxd -p | tr -d '\n'); printf 'add-generic-password -U -a yolo-kh3 -s yolo-kh3-probe -X %s\n' "$h" | security -i; echo "n=$n exit=$?"; security find-generic-password -a yolo-kh3 -s yolo-kh3-probe -w | wc -c; done
security delete-generic-password -a yolo-kh3 -s yolo-kh3-probe
```

Expected: `n=1900` stores 1900 bytes; `n=2100` (a 4.2 KB command) fails or stores something
shorter. **Report:** both lines and the read-back counts. **Decides:** the stdin cap's real value.

*Run 2026-11-13* (lab report): n=1900 stores whole; n=2100 exits 1 after **silently storing 2,019 bytes**, because `security -i` cuts the command line at 4,095 characters.

## Decision Ledger

| ID | Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="KH-D1"></a>KH-D1 | *Designer decision (owner may overturn).* The Keychain source reuses ID-21's session (`run.HostOnceSession`) and the broker's code; only the store adapter is new | 2026-11-12 | [§3.1](#31-the-component) | `1fbc1e48e`, `cfe51e652`, `af2fc933c` (partial: darwin host status source wiring in `HostHeaderShare` pending, Task `kh3b`) |
| <a id="KH-D2"></a>KH-D2 | *Designer decision (owner may overturn).* An absent item (exit 44) is `SourceAbsent`, never a sign-out (matching an absent file under [OQ-MA4](mcp-auth-sharing.md#decision-ledger), [KE6](#KE6)) and not a Keychain failure; only a cleanly parsed JSON object proves an entry disappeared. Every other failed read (exit 36, 51, 128, timeout) is unreadable, never a sign-out, and stops Keychain reads for the session | 2026-12-02 | [§3.2](#32-reads-outcomes-and-sign-out) | `1fbc1e48e`, `af2fc933c` (`internal/mcpauth/keychainsource.go`, `internal/mcpauth/keychainsource_test.go`, `internal/cli/run/mcpauthboundary.go`, `internal/cli/hostmcponce_test.go`) |
| <a id="KH-D3"></a>KH-D3 | *Designer decision (owner may overturn).* A write re-reads under Claude's lock and never recreates an absent item | 2026-11-12 | [§3.3](#33-failure-paths) | `1fbc1e48e` (`internal/mcpauth/keychainsource.go`, `internal/mcpauth/keychainsource_test.go`) |
| <a id="KH-D4"></a>KH-D4 | *Designer decision (owner may overturn).* The 4,032-byte stdin cap is enforced on the exact command bytes (newline included) before invoking `security -i`, because [W-KH3](#w-kh3) measured `security -i` silently storing truncated bytes past 4,095 characters while exiting 1 | 2026-12-02 | [§3.3](#33-failure-paths) | `1fbc1e48e` (`internal/mcpauth/keychainsource.go`, `internal/mcpauth/keychainsource_test.go`) |
| <a id="OQ-KH1"></a>[`OQ-KH1`](#OQ-KH1) | **Owner ruling, Option A:** `yolo host` on a Mac edits the MCP sign-in entry inside Claude Code's own Keychain item via `/usr/bin/security` under Claude's lock, matching the Linux ruling on the same store, since the item already trusts `security` and yolo gains nothing Claude does not already expose | 2026-12-07 | [§3.1](#31-the-component), [§3.4](#34-what-yolo-never-does) | `1fbc1e48e`, `cfe51e652`, `af2fc933c` (partial: darwin `yolo mcp-auth status` source wiring in `HostHeaderShare` pending, Task `kh3b`) |
| <a id="OQ-KH2"></a>[`OQ-KH2`](#OQ-KH2) | **Owner ruling, Option C:** when Claude's Keychain item exceeds `security -i`'s 4,032-byte stdin cap, yolo matches Claude's own behavior and falls back to `security add-generic-password` on the argv | 2026-12-07 | [§3.1](#31-the-component), [§3.3](#33-failure-paths), [§3.4](#34-what-yolo-never-does) | `1fbc1e48e` (`internal/mcpauth/keychainsource.go`, `internal/mcpauth/keychainsource_test.go`) |

## Appendix A: Evidence

| ID | Kind | Claim | Source |
| :--- | :--- | :--- | :--- |
| <a id="KE1"></a>KE1 | SOURCED | Service and account naming | Claude Code 2.1.323 bundle, `var hzr="-credentials"` at byte 300148478: `GOe` and `SY` |
| <a id="KE2"></a>KE2 | SOURCED | One store object; the lock wrapper around every write, skipped only for a diskless launch (confirmed on Linux; the Mac's minified names differ, so the Mac's [W-KH2](#w-kh2) step 2 confirms its own); the 30 s read cache | 2.1.323 bundle at byte 300186544 (`fgn`, `Re`), and `var TTa=30000` before it; the diskless check in 2.1.325, read in [W-KH2](#w-kh2)'s Linux half |
| <a id="KE3"></a>KE3 | INFERRED | The bundle's storage JavaScript is the same on macOS | The macOS branches (`security`, `O()==="macos"`) are present in the Linux build; [W-KH2](#w-kh2) checks the darwin binary |
| <a id="KE4"></a>KE4 | SOURCED, MEASURED | `security -i` with hex on stdin up to 4032 bytes, the argv beyond; `security -i` truncates at 4,095 chars and silently stores truncated bytes while exiting 1 | [keychain-from-a-jail E10](keychain-from-a-jail.md#E10); [Mac session, C1](../plans/runbooks/mac-claude-login-session.md#what-the-table-abbreviates-the-2026-10-25-lab-report-retired-into-this-section); 2026-11-13 [W-KH3](#w-kh3) run |
| <a id="KE5"></a>KE5 | SOURCED | The item's access list holds only `/usr/bin/security` | [`macos-keychain-exposure-by-program.md`](../research/macos-keychain-exposure-by-program.md#table) |
| <a id="KE6"></a>KE6 | SOURCED | An absent source file (`SourceAbsent`, `parsed=false`) never signs out; only a cleanly parsed store (`SourceParsed`) does | `internal/mcpauth/source.go` (`SourceStore.Read`, `sourceReadFailure`), `internal/mcpauth/outcome_test.go` (`TestOutcomeMalformedUnsafeAndMissingSourcesNeverSignOut`), audited at `fbc32399f` |
