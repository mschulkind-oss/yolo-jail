---
title: "Mac at 6d08c168b: macos-user's staged home overlays are never reclaimed, and each one holds a full copy of the patched pi extensions, so a Mac that has launched many workspaces keeps 7.4–10 GiB under /Users/Shared/yolo-staged/home-overlay"
date: 2026-12-10
tags: [lab-report, macos, seatbelt, macos-user, disk-footprint, prune]
summary: "Found while analyzing the owner's disk. /Users/Shared/yolo-staged/home-overlay holds 633 entries, one per jail name (workspace and setup) ever launched under macos-user, 10G by du and 7.4 GiB by yolo stores, which measures +160.7 MiB a day over 47 days. yolo stores says plainly that its reclaimer is 'none (a launch replaces its own jail's copy; nothing removes another's)' and that the human removes one by hand. Most of the bytes are not test leftovers: the 565 integration-test entries (yolo-yolo-it-*) total about 20 MiB. The bulk is in the 44 entries over 100 MiB (117–259 MiB each), nearly all of them witness workspaces, almost all of it .pi/agent/yolo-patched (the patched pi extensions: pi-subagents, pi-extensions, pi-session-search and others), copied whole into every jail's overlay. The workspaces behind them had been deleted, so the overlays could never be replaced again. ctx/ (867 entries) and the per-jail profiles have the same no-reclaimer shape, but are small."
---

# Mac at `6d08c168b`: staged home overlays are never reclaimed

**Checked 2026-12-10 on the owner's Mac** (macOS 26.5, darwin/arm64), with `yolo` installed at
`6d08c168b` (0.21.0+627). The owner asked where their disk could save space. This report
covers the one yolo store in that survey that has no reclaimer. Nothing in yolo was changed.

## Observed

### 1. The store, and what `yolo stores` says about it

A macos-user launch stages each jail's skills, briefings and other copied home content under
`/Users/Shared/yolo-staged/home-overlay/<cname>`, where `<cname>` is the jail name, one per
workspace and setup (`macosuser.StagedHomeOverlay`, `internal/macosuser/macosuser.go`).
`yolo stores` (`yolo-stores.txt`, line 168) reports:

```text
/Users/Shared/yolo-staged/home-overlay/  7.4 GiB (633 jails)  measured  +160.7 MiB/d (47d)  none (a launch replaces its own jail's copy; nothing removes another's)  none  human
```

Its note (line 178) gives the manual removal, one entry at a time:
`chmod -R -- u+w …/home-overlay/<cname> && rm -rf -- …/home-overlay/<cname>`. The reclaimer
text is `internal/cli/stores/inventory.go:1424`. `du` measures the same directory at 10G
(`home-overlay-survey.txt`).

So yolo knows about the store and says it is the human's job, which is honest. But a growth rate
of 160 MiB a day with no reclaimer means the store only grows. Nothing tells the owner until
they go looking. `yolo prune --apply` does not touch it.

### 2. What fills it: one copy of the patched pi extensions per jail

The survey (`home-overlay-survey.txt`) shows:

| Entries | Count | Total |
| :--- | ---: | ---: |
| integration-test jails, `yolo-yolo-it-*` | 565 | about 20 MiB |
| real workspaces | about 68 | the rest |

The largest entries are 258–259 MiB each, and every one of them is a witness workspace that has
been deleted. In the live `~/code/forms` entry (142 MiB), `.pi` is 87 MiB, and almost all of it
is `.pi/agent/yolo-patched`:

| `yolo-patched/` entry | Size |
| :--- | ---: |
| `pi-subagents` | 42 MiB |
| `pi-extensions` | 22 MiB |
| `pi-session-search` | 16 MiB |
| `pi-manage-todo-list` | 4.3 MiB |
| `pi-background-tasks` | 0.6 MiB |

`.local` adds another 52 MiB. Each jail gets its own whole copy. Two workspaces with the same
packs hold the same bytes twice.

**Correction to what this agent first told the owner.** The first pass of the disk survey said
most of this store was integration-test leftovers. That was wrong: the 565 test entries are many,
but they are small. The bytes are in the real workspaces' copies.

### 3. Why nothing can replace them

"A launch replaces its own jail's copy" holds only while the workspace still exists and is
launched again. A workspace that is deleted, or a setup that is no longer used for it, leaves
its overlay forever. On this Mac, the owner's witness workspaces under `/Users/Shared/yolo/`
were deleted today. Their overlays, most of the 44 entries over 100 MiB, could not be reached
by any launch again.

### 4. The same shape, smaller

- `ctx/`: 867 entries, 1.3 MiB in total.
- `env/` and the per-jail `profile-<cname>.sb` files: small.
- `yolo stores` lists all of them with reclaimer `none`.

## Fixed and committed

Nothing in yolo. At the owner's request, the entries for jails that are not running were removed
by hand, after the survey was saved (see [Evidence](#evidence)).

## Open

1. **A reclaimer for the staged per-jail trees.** *Decision needed:*
   - `yolo prune --apply` removes a `home-overlay/<cname>` (and its `ctx/`, `env/` and profile)
     when no running sandbox uses that jail name, the way `macosuser.PrunePackTrees` already
     reclaims `packs/`;
   - or it ages them out after a time no launch has replaced them;
   - or a launch removes the entries of workspaces that no longer exist.

   Pin it with a test: a staged overlay for a jail name with no live session is removed by
   `yolo prune --apply`, and the overlay of a running session is kept.
2. **One copy per jail.** *Decision needed:* whether the patched pi extensions, which are the same
   for every jail with the same packs, should be staged once and shared (for example by content
   key, as `packs/` trees are), or cloned. On APFS a `clonefile` copy would share the blocks.
   `yolo stores` reports 7.4 GiB against `du`'s 10G, so some entries may already share blocks.
   That was not measured here.
3. **Say it before the owner looks.** *Decision needed:* whether `yolo check` should warn when a
   store with no reclaimer passes a size, as it now does for the Go build cache (`255c854b2`).

## Evidence

All of it is under `/Users/Shared/yolo/evidence/2026-12-10c/`:

| File | Contents |
| :--- | :--- |
| `yolo-stores.txt` | `yolo stores` on this Mac before the cleanup |
| `home-overlay-survey.txt` | the staged directory's layout, entry counts, the 25 largest entries, the test entries' total, the live `forms` entry's breakdown, and the `yolo` version |
| `top.txt`, `level1-4.txt` | the whole-disk survey that found it |
