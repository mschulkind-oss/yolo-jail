---
title: "Mac lab report: Claude Keychain witnesses for kh4 (2026-12-21)"
date: 2026-12-21
status: current
tags: [testing, macos, keychain]
summary: "W-KH1 cannot run (host Claude has no Keychain item), and W-KH2 step 2 cannot read Claude 2.1.353, which ships Bun bytecode and appears to use a new overflow/sealed credential layout."
---

# Mac lab report: Claude Keychain witnesses for kh4

This is the Mac half of `item-claude-keychain-at-host-kh4` ([plan task kh4](../design/claude-keychain-at-host-plan.md#task-kh4-verify-combined-packages-record-mac-checks-and-advance-to-stage-built), criterion c2), requested in Flapboard `FORMS-MAC-5-v024-mac-lab-witnesses`.

**Machine:** Apple Silicon (arm64), macOS 26.5 (25F71). yolo `0.22.0+311.gad8bd023475d`, with main at `f082c29a6` when the report was written. Claude Code `2.1.353`, the host-floor binary at `~/.local/share/yolo-jail/host-floor/programs/claude/<gen>/home/.local/share/claude/versions/2.1.353`.

## Observed

| Witness | Result | Why |
| :--- | :--- | :--- |
| [W-KH1](../design/claude-keychain-at-host.md#w-kh1) | **Cannot run yet** | `security find-generic-password -s 'Claude Code-credentials'` exits **44**: the item is absent. Host Claude on this Mac uses a Bedrock provider and is not signed in to claude.ai, so there is no item to name, measure or list. The Slack sign-in the setup asks for is also missing. Both sign-ins are the owner's, at the Mac. |
| [W-KH2](../design/claude-keychain-at-host.md#w-kh2) step 1 | Pass | The path has the expected shape, and `--version` prints `2.1.353 (Claude Code)`. |
| [W-KH2](../design/claude-keychain-at-host.md#w-kh2) step 2 | **Cannot run as written** | The script prints `no guarded .storage-write lock call found`. That alone does not show the guard is gone. The binary does not hold the minified JavaScript the search expects: it holds `"\.storage-write"` zero times, `storage-write` once, inside a run of pooled string constants, and `launchOptions.diskless()` zero times. This looks like a Bun bytecode build, where source text no longer sits next to the strings it uses. |
| [§3.7](../design/claude-keychain-at-host.md#37-what-done-looks-like) | **Cannot run yet** | Items 1–3 need the claude.ai and Slack sign-ins above. Items 4–5 need a working source. |
| [W-KH3](../design/claude-keychain-at-host.md#w-kh3) | Not re-run | Already settled on 2026-11-13, and nothing found here bears on it. |

## Open: Claude's credential storage appears to have changed

The string pool around the lock name reads, in order:

```text
.credentials.json.overflow-.storage-write.lock.credentials.json.sealednot a secret.oauth_refresh.lock.ownerWarning: Storing credentials in plaintext
```

Next to `add-generic-password` it holds:

```text
[keychain] couldn't back up the overflow: [keychain] readAsync failed; not caching a null
keychain_overflow_lost  keychain_backup_failed  keychain_sealing_paused
[keychain] the credentials that have to stay in the item exceed the security -i stdin limit
keychain_too_long
add-generic-password -U -a "
[keychain] the credentials exceed the security -i stdin limit; using argv
```

These are inferences from string constants only. No code path was read.

- The strings suggest Claude 2.1.353 can keep part of its credentials outside the Keychain item, in a `.credentials.json.overflow` file, possibly a "sealed" `.credentials.json.sealed`, and separates credentials that "have to stay in the item" from the rest.
- An `.oauth_refresh.lock` sits beside `.storage-write.lock`.
- The literal `Claude Code-credentials` and `"-credentials"` no longer appear as single strings, so the service name may now be assembled differently.

Each of these could change what [§2](../design/claude-keychain-at-host.md#2-what-claude-does-on-a-mac) says Claude does, what store adapter KH-D1 and OQ-KH1 rely on, and where an MCP sign-in entry lives.

**Decision needed (design seat):**
1. Re-derive §2 against Claude 2.1.353 or later. Look for a readable source of the credential code path, such as the Linux build if it is still plain JavaScript, or a published package.
2. Re-state W-KH2 step 2 so it can read a bytecode build, or replace it with a behavioral witness (for example, watch the lock files while Claude writes).
3. Decide whether the overflow/sealed layout changes the design before kh4 can advance.

## Open: the sign-ins

W-KH1 and §3.7 need host Claude signed in to claude.ai, so the Keychain item exists, and to Slack through its plugin. On this Mac host Claude runs on Bedrock. **Decision needed (owner):** whether to sign host Claude in to claude.ai and Slack for this witness, or to keep W-KH1 and §3.7 unrun on this Mac.

## Evidence

All commands ran on the host as the user. None printed a secret: only key names, counts and byte offsets were printed.

```text
$ security find-generic-password -s 'Claude Code-credentials' >/dev/null 2>&1; echo "exit $?"
exit 44

$ "$B" --version
2.1.353 (Claude Code)

$ python3 -I wkh2.py "$B"          # W-KH2 step 2, verbatim from the design doc
no guarded .storage-write lock call found

$ grep -a -c -F <pattern> "$B"     # counts of lines that contain the pattern
storage-write: 1
Claude Code-credentials: 0
"-credentials": 0
diskless: 37
add-generic-password: 1
```

The `"\.storage-write"` and `launchOptions\.diskless\(\)` counts (both 0) come from the Python regex search in `wkh2-context.py`. The scripts and their full output are on the Mac under `/Users/Shared/yolo/evidence/2026-12-21/`: `wkh2.py`, `wkh2-output.txt`, `wkh2-context.py` and `wkh2-context-output.txt`.
