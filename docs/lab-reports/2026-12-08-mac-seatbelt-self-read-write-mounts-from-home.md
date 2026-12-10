---
title: "Mac, installed yolo 0.21.0+444: seatbelt-self refuses a read-write mount from your home because of a rule whose reason only holds for the yolo account; read-only mounts from your home work, and the user guide says they don't. Also: the capture read fence fails under Seatbelt, so fork builds go missing, and a reboot leaves the trace store unable to record"
date: 2026-12-08
tags: [lab-report, macos, seatbelt, macos-user, mounts, capture, tracing]
summary: "The owner asked to relax the read-write mount rule for seatbelt-self. A seatbelt-self launch with a read-write mounts entry from ~/ is refused with 'macos-user writes only under /Users/Shared/yolo'. The rule's own reason is that only under the shared root does a file the sandbox creates inherit the access that lets you change it. That holds for the yolo account and not for run-as-you, where every file the agent makes is already yours. DarwinContextSitingFor drops the account's home rules for run-as-you mode, but not this one, and no design ruling keeps it. Cache relocation targets, which are always written, have no such rule and may sit in your home in this mode. A read-only mount from ~/ works: the agent read the file, and its write was denied. The user guide still says a folder in your home stops the launch. Dug into at the owner's request: every macos-user launch loses its 15 fork builds and 3 saved programs. Since 0399bd8aa, Store.BeginRead takes a retirement fence that mkdirs auto/locks in the sealed staged store, Seatbelt answers EPERM, and the read-only fallback only accepts EROFS. Separately, the trace store's 50 entries all record [dev, ino] pairs with the device from before the 2026-12-08 reboot, macOS renumbered the Data volume (16777230 to 16777229), recognizePending rejects every entry, and inventory declines the whole store on the first one, so nothing has been recorded since the reboot."
---

# Mac, installed yolo 0.21.0+444: `seatbelt-self` and read-write mounts from your home

**Checked 2026-12-08 on the owner's Mac** (macOS 26.5, darwin/arm64), with the installed `yolo`
0.21.0+444 (`g194568cbf60e`). The owner now runs `seatbelt-self` as their Mac default. They
asked to look into relaxing the rule that read-write `mounts` must sit under
`/Users/Shared/yolo`. Nothing in yolo was changed.

Each launch used:
- a fresh workspace under `/Users/Shared/yolo/evidence/2026-12-08b/`;
- a `--user-layer` holding one `mounts` entry for `~/yolo-mount-probe` (removed afterwards);
- stdin closed, and `YOLO_ALLOW_MISSING_PROGRAMS=1`.

## Observed

### 1. A read-write mount from your home is refused

`mounts = [ { host = "~/yolo-mount-probe", at = "/ctx/probe", write = true } ]` exited 1
before the sandbox started (`launch-rw.txt`):

> ~/yolo-mount-probe → /ctx/probe (read-write, `mounts`): macos-user writes only under
> /Users/Shared/yolo

### 2. A read-only mount from your home works

The same entry with `mode = "ro"` launched, exit 0 (`launch-ro.txt`):
- the agent read `seed.txt` (`READ:hello`);
- its write to `$YOLO_CONTEXT_DIR/probe/nope.txt` failed with `Operation not permitted`.

### 3. Why the read-write rule binds run-as-you mode

`siteOne` in `internal/macosuser/ctxlinks.go` refuses a read-write source outside
`SharedRoot` in every mode:

```go
if l.RW && (s.SharedRoot == "" || src == s.SharedRoot || !pathWithin(src, s.SharedRoot, false)) {
	return siteVerdict{reason: "a read-write source must sit under " + s.SharedRoot + ", and " + src +
		" does not: only there does a file the sandbox creates inherit the access that lets " +
		"you change it afterwards", ...
```

**That reason is the yolo account's.**
- In `seatbelt-yolo-account` the agent is `_yolojail`. A file it creates is that account's, and
  you can change it only where an inherited access entry (ACL) gives it back to you, which is
  what `/Users/Shared/yolo` is set up for.
- In `seatbelt-self` the agent runs as you, so every file it creates is already yours.

**Run-as-you siting dropped the account's other home rules.** `DarwinContextSitingFor` sets
`RunsAsYou`, and rule 5's home clause (`homes().containing(src) && !s.RunsAsYou`) stops
applying. Its doc comment says why: "the sandbox runs as you and reaches your home like you do,
and the deny-by-default profile names each source". The read-write rule got no such exemption.
Neither [the model](../design/macos-user-model.md) nor
[the plan](../design/macos-user-model-plan.md) has a ruling that keeps it for run-as-you mode.

**Cache relocations already allow the same thing.** `siteRelocation`, in the same file,
checks a relocation target for:
- the account's home;
- a home only when `!s.RunsAsYou`;
- yolo's state dirs, `/Volumes`, the workspace, and mount overlaps.

It has no shared-root clause, so in run-as-you mode a writable relocation target may sit in
your home, while a read-write `mounts` source may not.

**The safety rules would still hold without it.** `unsafeVerdict` runs whatever the rule order,
and in run-as-you mode refuses a source that:
- is or contains your home (`RealHome`);
- overlaps yolo's state directory, including `~/.local/share/yolo-jail` and
  `~/.config/yolo-jail`, which `DarwinContextSitingFor` adds.

The workspace-overlap and one-mode overlap rules follow the read-write rule in `siteOne`, and
are unaffected.

### 4. The user guide says a home folder stops every Seatbelt launch

`userguide/guides/macos.md:308–313`: "**`mounts` only from folders outside every home.** …
a folder … including one in your home … stops the launch." That is the account mode only.
Section 2 shows a read-only home mount working in `seatbelt-self`.

### 5. Every macos-user launch loses its fork builds and saved programs: the capture read fence needs a write

**What the launch says** (`launch-ro.txt`, lines 184–243). Each of the 15 fork builds and 3
saved programs fails the same way, for example:

> yolo: fork build 4603a1f2f95b3040 for pi is not in the store: mkdir
> /Users/Shared/yolo-staged/captures/auto: operation not permitted
> ⚠ pi is not available: fork yolo-packs/pi-fork's build (4603a1f2f95b3040) could not be put in place

and `yolo: no saved copy of codex for darwin/arm64 (mkdir …/captures/auto: operation not
permitted). Installing it the normal way.` So:
- the fork-built programs are **missing from the session**: `pi`, `pi-profiler`, `tillr` and
  its 10 sibling programs, `statemap`, `flapboard`;
- `codex`, `copilot` and `claude` are installed from the network, which is most of the
  launch's `118.976s`.

**The entries are there.** The host stages the sealed copy before the sandbox starts
(`macosuser.StagedCapturesRoot`, `/Users/Shared/yolo-staged/captures`). Its `entries/` holds
all 18 keys, created at 22:06–22:07 during this launch (`staged-captures.txt`), in the legacy
layout `entries/<key>`. There is no `auto/`.

**Why the read fails.** `0399bd8aa` (2026-12-02, "namespace isolation, and retirement
fence") made every reader take the retirement fence. `Store.BeginRead`
(`internal/capture/fence.go:213`), called by every materialize path in
`internal/cli/capturematerialize.go` (lines 168, 297, 328 and 648) and twice in
`patchedadvance.go`, runs `withFence`. That takes `pidlock.Acquire` on
`<store>/auto/locks/retirement-fence.lock`, which must create `auto/locks`. The staged store is
read-only to the sandbox, so Seatbelt answers `EPERM`.

`BeginRead` has a read-only fallback, but it fires only on `EROFS`:

```go
func isReadOnlyFS(err error) bool {
	return errors.Is(err, syscall.EROFS)
}
```

That is what a container's `:ro` bind returns. Seatbelt's deny is `EPERM`, which the fallback
does not cover, so the read fails instead of taking the no-op obligation. The installed build
(`194568cbf`) contains `0399bd8aa`, `7d1574548` and `9b80f8ffc`.

**Not checked:**
- whether `apple-container-self` and `podman-self` are affected. Their store is a `:ro` bind,
  which gives `EROFS`, so they should not be;
- whether this is one of the 22 macos-user nightly failures, such as
  `TestMacosUserHostFloorBuildsAForkFixtureForTheMac`
  ([2026-12-08](2026-12-08-mac-runner-after-reboot-and-parity-keeper-strings.md#3-the-macos-user-nightly-has-been-red-since-2026-11-28-partly-for-the-same-reason)).

**A failing test on Linux.** This should reproduce off a Mac: a store directory the test makes
`0555` gives a non-root `mkdir` `EACCES`, which is not `EROFS` either.

### 6. After a reboot, the trace store records nothing again: its identities pin the device number, which macOS changed

Both launches printed `yolo: trace recording declined: storage ownership, locking, accounting,
or room is unavailable`. HOME was `/Users/matt`, which has no symlinked ancestor. So this is not
the 2026-11-27 symlinked-ancestor decline (retired into [startup-tracing's decision ledger](../design/startup-tracing.md), `TR-D23`).

**The store is full, and none of it can be pruned.**
- `~/.local/share/yolo-jail/logs/traces` holds 50 entries, which is `MaxRetainedTraces`.
- The newest is from 2026-12-08 14:08 EST, before the 16:20 EST reboot (`kern.boottime`).
- Nothing has been written since.

**Which check declines.** A temporary diagnostic, reverted afterwards (`tracestore.go.orig`
is the unpatched file), did three things:
- added a caller report to `traceDeclined`;
- ran a test that opens the real store read-only and calls `inventory` and
  `recognizePending` on each entry;
- recorded its output in `trace-diag.txt`.

What it showed:
- `OpenTraceStore` succeeds.
- `inventory` declines at its `if !e.known { … return inv, traceDeclined() }`. **One entry it
  does not recognize declines the whole store**, so it never reaches pruning.
- `recognizePending` declines for **every** entry, at `if err != nil || inode(si) !=
  control.SealSlot`.

**Why** (`trace-store-devices.txt`). Each entry's `.pending` and `.identity` record
`[dev, ino]` pairs. Every recorded pair has device `16777230`. Today the same files, with the
same inode numbers, report device `16777229`, and so do `/` and `/System/Volumes/Data`:

| File | Recorded in `.pending` / `.identity` | `stat` now |
| :--- | :--- | :--- |
| `.publication-seal` | `[16777230, 210229638]` | `16777229`, `210229638` |
| `meta.json` | `[16777230, 210229637]` | `16777229`, `210229637` |
| the entry's directory | `[16777230, 210229633]` | `16777229`, `210229633` |
| the traces root | `[16777230, 194000166]` | `16777229`, `194000166` |

macOS gave the Data volume a different device number at this boot. Every identity the store
recorded no longer matches, every entry is "unknown", and the store declines every launch until
someone clears it. Because `inventory` returns early, the decline happens even before the room
check. It will recur after any reboot that renumbers the volume.

**Cleared afterwards, at the owner's word.** The owner had the store deleted at 22:39 EST
("they're not useful yet"), after the evidence above was saved. The next launch printed no
decline and recorded a trace with a launcher lane, a keeper lane and 8 host-service lanes
(`launch-after-trace-reset.txt`). The bug itself stands: the next reboot that renumbers the
volume brings it back.

**Fixed since, and checked 2026-12-09.** `4d788abc2` ("recognize trace store entries across
volume dev changes") compares each recorded `[dev, ino]` by its inode, on the store root's
current device (`matchesInodeOnDev`). No reboot was available, so the renumbering was
simulated (`/Users/Shared/yolo/evidence/2026-12-09d/`):
- the store's 10 traces were backed up (`traces-backup/`);
- every `[16777229,` in their `.pending` and `.identity` was rewritten to `[16777230,`, which is
  the condition section 6 measured: the old device, the same inodes (`simulate.txt`);
- a launch with the installed `yolo` at `d7066a180`, which contains `4d788abc2`, printed no
  decline and added an eleventh trace (`control-installed.txt`).

Before the fix, the same condition declined at `recognizePending`'s seal check, as above.

### 7. Also seen

- The object form `{ host, at, write = true }` passed validation and siting, and was read as
  read-write. Without `write` or `mode`, the object form is refused ("`mode` is required").
  config-ref documents `write = true`, so this is only noted.

## Fixed and committed

Nothing. This report only.

## Open

1. **Relax the read-write rule for run-as-you mode.** The owner wants this. *Decision needed*
   on the shape. A proposal:
   - In `siteOne`, guard the rule with `!s.RunsAsYou`, as rule 5's home clause is.
   - Also check whether the run-as-you launch applies the shared-root ACL entries to a
     read-write source, and skip them outside `/Users/Shared/yolo`.
   - Tests:
     - a run-as-you launch with a read-write `mounts` entry in a temporary home is admitted,
       and the agent's write lands;
     - the account mode still refuses it, and keeps
       `TestMacosUserRefusesAReadWriteMountOutsideTheSharedRootAndADryRunToo`
       (`internal/cli/run/macosctxtree_test.go:607`);
     - read-write sources that are the home, contain it, or overlap `~/.config/yolo-jail` are
       still refused in run-as-you mode.
   - `internal/macosuser/` is a CODEOWNERS path, so the commit needs a `TCB-Audit:` trailer.
2. **The user guide's mounts bullet** (`macos.md:308`). *Decision needed:* split it by setup.
   For `seatbelt-self`: read-only from anywhere on the startup disk, including your home, and
   read-write (today) only under `/Users/Shared/yolo`. For `seatbelt-yolo-account`: as written.
3. **The capture read fence under Seatbelt** ([section 5](#5-every-macos-user-launch-loses-its-fork-builds-and-saved-programs-the-capture-read-fence-needs-a-write)).
   *Decision needed:* either
   - treat `EPERM` and `EACCES` from the fence like `EROFS` in `BeginRead`, so that a reader of a
     store it cannot write takes the no-op obligation;
   - or keep readers off the fence entirely for a sealed, staged copy, which no reaper retires
     from under a reader.

   Either way, write the Linux test first (a `0555` store). Pin the call site too: a
   materialize from a read-only store succeeds.
4. **The trace store's device-pinned identities** (fixed by `4d788abc2`, checked by simulation
   on 2026-12-09; the first two questions below are answered) ([section 6](#6-after-a-reboot-the-trace-store-records-nothing-again-its-identities-pin-the-device-number-which-macos-changed)).
   *Decision needed:*
   - whether an identity should compare the inode alone, or the inode plus something that
     survives a reboot;
   - whether `inventory` should skip (or quarantine) an entry it cannot recognize, rather than
     decline the whole store;
   - whether the decline line should say which check failed, as `traceDeclinedAt` already does
     for the root walk;
   - The owner's store was cleared on 2026-12-08, so it is no longer a live reproduction.
     The pairs in `trace-store-devices.txt` are what remains of it.

## Evidence

All of it is under `/Users/Shared/yolo/evidence/2026-12-08b/`:

| File | Contents |
| :--- | :--- |
| `HEAD.txt` | the checkout's commit when this was written |
| `layer-rw.toml`, `launch-rw.txt` | the read-write layer, and its refused launch |
| `layer-ro.toml`, `launch-ro.txt` | the read-only layer, and its launch: `READ:hello`, the denied write, the capture misses |
| `ws-rw/`, `ws-ro/` | the two workspaces |
| `staged-captures.txt` | the staged capture store's layout and entry creation times |
| `trace-store-devices.txt` | two trace entries' recorded `[dev, ino]` pairs against `stat` now, the root's, and `kern.boottime` |
| `launch-after-trace-reset.txt` | the first launch after the store was cleared: no decline |
| `trace-diag.txt`, `tracestore.go.orig` | the temporary diagnostic's output, and the unpatched file it was reverted to |
