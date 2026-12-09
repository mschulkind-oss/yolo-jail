---
title: "Mac, installed yolo 0.21.0+444: seatbelt-self refuses a read-write mount from your home because of a rule whose reason only holds for the yolo account; read-only mounts from your home work, and the user guide says they don't"
date: 2026-12-08
tags: [lab-report, macos, seatbelt, macos-user, mounts]
summary: "The owner asked to relax the read-write mount rule for seatbelt-self. A seatbelt-self launch with a read-write mounts entry from ~/ is refused with 'macos-user writes only under /Users/Shared/yolo'. The rule's own reason is that only under the shared root does a file the sandbox creates inherit the access that lets you change it. That holds for the yolo account and not for run-as-you, where every file the agent makes is already yours. DarwinContextSitingFor drops the account's home rules for run-as-you mode, but not this one, and no design ruling keeps it. Cache relocation targets, which are always written, have no such rule and may sit in your home in this mode. A read-only mount from ~/ works: the agent read the file, and its write was denied. The user guide still says a folder in your home stops the launch."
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

### 5. Also seen, not investigated

- Every fork build and saved program missed its capture: `mkdir
  /Users/Shared/yolo-staged/captures/auto: operation not permitted` (lines 184–243 of
  `launch-ro.txt`). `/Users/Shared/yolo-staged/captures` is `matt:wheel 0755`. So each
  program installed the normal way, and `launch.macos_user took 118.976s`.
- `yolo: trace recording declined: storage ownership, locking, accounting, or room is
  unavailable` printed on the first launch, with HOME `/Users/matt`, which has no symlinked
  ancestor ([2026-11-27](2026-11-27-mac-trace-store-refuses-a-symlinked-ancestor.md)).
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
3. **The capture store refusal** in section 5. *Decision needed:* whether `captures/auto` is
   meant to be made by the sandboxed bootstrap, and who looks at it.

## Evidence

All of it is under `/Users/Shared/yolo/evidence/2026-12-08b/`:

| File | Contents |
| :--- | :--- |
| `HEAD.txt` | the checkout's commit when this was written |
| `layer-rw.toml`, `launch-rw.txt` | the read-write layer, and its refused launch |
| `layer-ro.toml`, `launch-ro.txt` | the read-only layer, and its launch: `READ:hello`, the denied write, the capture misses |
| `ws-rw/`, `ws-ro/` | the two workspaces |
