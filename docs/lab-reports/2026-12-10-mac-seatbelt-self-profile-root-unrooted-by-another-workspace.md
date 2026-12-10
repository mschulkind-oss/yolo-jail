---
title: "Mac at 6d08c168b: a running seatbelt-self session lost its whole toolset mid-session, because another workspace's launch moved the one per-home profile GC root, and the runner's post-job nix-collect-garbage then deleted the live profile"
date: 2026-12-10
tags: [lab-report, macos, seatbelt, macos-user, nix, gc-root, self-hosted-runner]
summary: "The owner's ~/code/forms pi session (yolo 0.21.0+627, seatbelt-self) ran wharf's tests from 15:09Z. At 15:26:00Z `rg` was 'command not found', and at 15:42:58Z `python3` fell through to macOS's /usr/bin stub ('xcode-select: Failed to locate python3'). The session's PATH names /nix/store/ccwkjbl7…-yolo-noncontainer-profile/bin, and that store path no longer exists. darwinpkg.Materialize roots the macos-user profile at ONE fixed link per home (build/package-roots/packages). forms adds workspace packages, so its profile differs from a config-free workspace's. A config-free seatbelt-self launch at 15:07:52Z built the other profile and retargeted the link, leaving forms' live profile unrooted. At 10:25:08 EST (15:25:08Z) the self-hosted runner's post-job hook ran nix-collect-garbage, with 96 GiB free and its threshold at 100 GiB, and deleted 323 store paths. MaterializeAt's own comment names this hazard for jail hosts and gives them a content-keyed link; the macos-user path still takes the fixed leaf."
---

# Mac at `6d08c168b`: a live `seatbelt-self` session's profile is unrooted by another workspace's launch

**Checked 2026-12-10 on the owner's Mac** (macOS 26.5, darwin/arm64). This is the owner's
`~/code/forms` session, started at 10:07:23 EST (15:07:23Z) with `yolo` installed at
`6d08c168b` (0.21.0+627) under `seatbelt-self`, and still running when read. The session's agent
(pi) was asked to "run wharf through its paces and fix anything needed to have this work on a mac
inside a yolo-jail self jail". Nothing in yolo was changed.

## Observed

### 1. The session lost `rg` and `python3` partway through

From the session transcript (`forms-commands.txt`, `forms-toolresults.txt`,
`forms-pairs.jsonl`):

| Time (UTC) | Command | Result |
| :--- | :--- | :--- |
| before 15:26 | `rg -n …`, many times | worked |
| 15:26:00 | `cd wharf && rg -n "connects to system Postgres…" internal/` | `/bin/bash: rg: command not found`, exit 127 |
| 15:42:58 | `python3 -c '…'` | `xcode-select: Failed to locate 'python3', and no install could be requested`, exit 72 |

The session's PATH, printed early on by its own `echo "PATH=$PATH"`, names
`/nix/store/ccwkjbl7dbwg8gvi83v5gkhh95qgk93w-yolo-noncontainer-profile/bin`, the Mac floor, which
holds `rg`, `python3` and the rest. **That store path no longer exists**
(`store-state.txt`). With it gone, `python3` resolves to `/usr/bin/python3`, the Command Line
Tools stub.

### 2. Why the profile was collectable: one GC root per home

`darwinpkg.Materialize` (`internal/darwinpkg/materialize.go`) builds the profile with
`--out-link ProfileRootLink(home)`, which is
`~/.local/share/yolo-jail/build/package-roots/packages`
(`internal/darwinpkg/gcroot.go`). The leaf is fixed, by design: "at most one non-container
profile is current per home", so "a changed `packages:` list moves this one link to the new
profile and the OLD profile becomes collectable at the next GC … the previous closure is not in
use once the new one is resolved."

That premise does not hold for `seatbelt-self`, where several workspaces' sessions run at once.
`~/code/forms/yolo-jail.toml` adds `[install] nix = ["libdmtx", "mupdf", "zbar", "glib",
"coreutils"]`, so its profile differs from a workspace with no config. The host perf logs
(`forms-host-perf-materialize.txt`, `ws-host-perf-materialize.txt`) give the order:

| Time (UTC) | Launch | Profile root `packages` → |
| :--- | :--- | :--- |
| 15:01:59–15:02:11 | `~/code/forms`, a dev bundle at `0b73f4b65` (this Mac agent's check of `f43c2ae0a`) | forms' profile, `ccwkjbl7…` (`macos_user.materialize.build`) |
| 15:07:53 | `~/code/forms`, the owner's launch | unchanged: `macos_user.materialize.cached`, since the link still rooted forms' profile |
| 15:07:52–15:07:59 | a config-free workspace under `/Users/Shared/yolo/evidence/2026-12-10b/ws` (this Mac agent's `EDITOR`/`PAGER` check) | **retargeted** to `9i2aahm4…`, the config-free profile |

After 15:07:59 nothing roots `ccwkjbl7…`, although the forms session is executing from it. Today
`nix-store --query --roots` on `9i2aahm4…` returns only that one link (`store-state.txt`).

**The code already names this hazard.** `MaterializeAt`'s comment, in the same file:

> A machine running jails is the other case — several workspaces with different `packages:`
> lists are legitimately live at once, exactly as several images are — so a fixed leaf would let
> jail B's launch unroot the closure jail A is still executing from. C4's caller therefore passes
> a CONTENT-KEYED link

The macos-user path still calls `Materialize`, with the fixed leaf. The defect
`gcroot.go` says it closes ("equally out from under a LONG-RUNNING session still executing
binaries from it") reopens as soon as a second workspace with a different `packages:` list
launches.

### 3. What ran the GC: the self-hosted runner's post-job hook

This Mac's GitHub Actions runner runs `~/actions-runner/yolo-post-job-cleanup.sh` after every
job (`ACTIONS_RUNNER_HOOK_JOB_COMPLETED` in `~/actions-runner/.env`;
`yolo-post-job-cleanup.sh` copied into the evidence). Its step 4 runs `nix-collect-garbage` when
the Data volume has less than `NIX_GC_BELOW_GIB=100` GiB free. Its log
(`runner-post-job-cleanup.txt`):

```text
=== 2026-12-10T10:25:08-0500 job apple-container run 48575871278
…
free: 96 GiB
323 store paths deleted, 1.2 GiB freed
```

That is 15:25:08Z, 52 seconds before the first `rg: command not found`. Today the volume has
92 GiB free, so every runner job now ends with a full `nix-collect-garbage`. The two later jobs
deleted 981 and 48 paths.

Nothing in yolo itself ran a GC. `nix store gc` is called only by `yolo prune --apply`
(`internal/prune/prunecmd.go`), and yolo's launch-time deleter
(`internal/prune/storeoutputs.go`) is limited to `-yolo-jail-install-prefix` and
`-yolo-jail-go-0-dev` outputs. No nix-darwin GC agent and no `min-free` are configured. The
runner hook is the trigger here, but any `nix-collect-garbage` the owner runs would do the same.

### 4. Other things in the session, for completeness

These are **wharf's**, or yolo working as designed, and not yolo defects:
- `mkdir /tmp/sock…: operation not permitted` in wharf's `bundle_route_test.go`. This is the
  shared `/tmp` that run-as-you mode closes
  ([MMP-D18](../design/macos-user-model-plan.md#MMP-D18)); the briefing says to use `$TMPDIR`.
- `pnpm-store-operation-locks: Operation not permitted` in wharf's
  `TestNodeOfflineKeepsLifecycleHooks`. Not traced. It may be the same class: a path outside
  what the profile grants.
- The launch's own warnings (`forms-latest-launch.txt`) are all for keys this backend does not
  read (`gpu.enabled`, `ephemeral_storage = "tmpfs"`) and the four `mounts` that do not exist on
  this Mac. The workspace file says it is for "the NVIDIA A10G ORCA dev box".

### 5. Side effect of the same hook

Step 3 of the hook deletes `dev-bundles/<id>` directories that no running process names. This is
why a dev bundle this agent built on 2026-12-09 had vanished by its next use. It is harmless for
CI, but a dev bundle that is built and not yet launched can disappear between the two.

## Fixed and committed

Nothing. This report only.

## Open

1. **Root the macos-user profile per content, as `MaterializeAt` does for jails.** *Decision
   needed:*
   - give `Materialize`'s macos-user caller a content-keyed out-link (or one root per
     workspace), so a launch elsewhere cannot unroot a live session's profile;
   - then decide who reaps old roots: for example the launch's housekeeping, by liveness, the
     way image roots are reaped.

   Pin the call site with a test: two launches with different `packages:` lists in a temporary
   home leave both profiles rooted.
2. **The runner hook's `nix-collect-garbage`.** *Decision needed:* with 92 GiB free and a
   100 GiB threshold, every CI job on this Mac now runs a full GC on the owner's working
   machine. Lower the threshold, or switch to yolo's own liveness-checked reclaim, at least until
   item 1 lands. This is the owner's runner script (`docs/reference/mac-actions-runner.md`
   describes the runner), so it is their call.
3. **Recovery for the forms session.** The running session cannot get its tools back. Relaunching
   `~/code/forms` rebuilds and re-roots its profile, but it will be unrooted again at the next
   launch of any workspace with a different `packages:` list.

## Evidence

All of it is under `/Users/Shared/yolo/evidence/2026-12-10b/`:

| File | Contents |
| :--- | :--- |
| `forms-commands.txt`, `forms-toolresults.txt`, `forms-pairs.jsonl` | the forms session's commands and tool results, extracted from its transcript |
| `forms-latest-launch.txt` | the owner's 15:07:23Z forms launch, from `.yolo/logs/launch.log` |
| `forms-host-perf-materialize.txt`, `ws-host-perf-materialize.txt` | the `macos_user.materialize` spans of the forms and config-free launches |
| `runner-post-job-cleanup.txt`, `yolo-post-job-cleanup.sh` | the runner hook's log from 10:00 EST on, and the script |
| `store-state.txt` | the missing profile, the surviving one, its only root, and `df` |
| `env.txt`, `ws/` | the config-free launch whose build retargeted the root |
