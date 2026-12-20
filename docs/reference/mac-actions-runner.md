---
title: "Apple Container CI runner — self-hosted arm64 Mac setup and launchd dispatcher"
status: accepted
stage: CURRENT
verified: 2026-12-20
verified_commit: d4170e8d1
covers:
  - .github/workflows/apple-container.yml
  - scripts/mac-runner-dispatch.sh
  - scripts/com.yolo-jail.mac-runner-dispatch.plist
  - integration/selfhostedtriggers_test.go
  - integration/applecontainer_test.go
tags: [ci, macos, apple-container, self-hosted, runbook]
next: "Owner-held fact, tracked in docs/plans/roadmap.md (the maintainer's own commits and launches): record what changed on the runner Mac before backend-parity.md's #10 held on 2026-10-03 (apple-container.yml run 37133569003), and add it to this procedure if it was a Local Network grant"
summary: "How a maintainer's arm64 Mac runs apple-container.yml as a self-hosted GitHub Actions runner: the account decision forced by launchd, Apple Container's per-user apiserver, runner registration and its one custom label, image realization via Cachix and the Apple Container Linux builder, the optional launchd dispatcher that replaced a cron plus an admin PAT, and non-ephemeral runner housekeeping."
---

# Apple Container CI runner — self-hosted arm64 Mac setup and launchd dispatcher

**Status:** Graduated and current. This page replaced the runbook that lived at
`docs/plans/runbooks/mac-actions-runner.md`, which is deleted; no design doc preceded it, every
inbound link points here, and [the roadmap](../plans/roadmap.md) links here from its entry for the
maintainer's own commits and launches. Re-verified 2026-12-20 against `d4170e8d1`: since the
previous verification at `778ad9aa8`, the covered files changed only in comments that repoint
links to graduated reference pages. Nothing about graduation is outstanding.

A maintainer's Mac was registered by this procedure on 2026-09-14:
[`apple-container.yml`](../../.github/workflows/apple-container.yml) had its first green run on
2026-09-14T18:03Z (`c72aeb6e`), 69 runs (52 green) by 2026-09-18, and has run continuously since.
One runner-side fact remains unrecorded: what changed on the runner Mac before
[`backend-parity.md`](backend-parity.md)'s #10 held on 2026-10-03 (`apple-container.yml` run
`37133569003`) — if it was a macOS Local Network permission grant, add that step here.

**Audience:** the maintainer, at the Mac, setting up a replacement machine, a second runner, or a
rebuild after a wipe, or diagnosing a runner that has stopped dialling. **Time:** ~20 minutes,
most of it waiting on GitHub's UI. **Needs:** admin on the Mac, admin on the repository.

**Reads with:** [`.github/workflows/apple-container.yml`](../../.github/workflows/apple-container.yml)
(its header states the design — why self-hosted is forced rather than preferred, why scheduling
lives on the Mac instead of a cron, and the fork-safety rule),
[`mac-ac-container-builder.md`](../plans/runbooks/mac-ac-container-builder.md) (the zero-sudo
Apple Container Linux builder procedure), and
[`macos-support-matrix.md`](../research/macos-support-matrix.md) (hardware results).

| Part | Lives in |
| :--- | :--- |
| The dispatch-only Apple Container parity and delta-archive workflow | `.github/workflows/apple-container.yml` |
| The local launchd dispatcher script | `scripts/mac-runner-dispatch.sh` |
| The LaunchAgent plist template | `scripts/com.yolo-jail.mac-runner-dispatch.plist` |
| The Apple Container Linux builder automation | `scripts/mac-ac-linux-builder.sh` |
| The `-short` guard refusing fork-causable triggers on any `self-hosted` workflow | `integration/selfhostedtriggers_test.go` |
| The `TestAppleContainer…` parity subset gate and growing rule | `integration/applecontainer_test.go` |

---

## The account decision and the launchd constraint

**This repo's usual hidden-account pattern does not work here.** Every service account on the
maintainer's Mac is hidden — `sandvault-matt` (uid 601) and `_yolojail` (uid 602) are both
`IsHidden: 1`, matching `macosuser.CreateUserCommands`. That pattern is right for yolo's own
`macos-user` backend, which reaches its account through `sudo` and `sandbox-exec`.

It is wrong for a runner, and the reason is **launchd**:

- GitHub's `svc.sh` on macOS installs a **LaunchAgent** at
  `~/Library/LaunchAgents/actions.runner.<owner>-<repo>.<name>.plist`.
- Apple Container's apiserver is likewise **per-user** — its app-root is
  `~/Library/Application Support/com.apple.container`, and `container system status` answers
  for the invoking user only.
- A LaunchAgent needs the user's launchd domain, and **a session-less account has none.**
  Measured 2026-09-14 on macOS 26.5: `launchctl print user/602` and `gui/602` both report no
  such domain, while `user/501` (the logged-in human) exists.

So a hidden `_ghrunner` can host neither the runner service nor the apiserver. Three ways out,
trading isolation against friction:

| Option | Works? | Trade |
| :--- | :--- | :--- |
| Hidden service account | **No** | Blocked by the launchd domain constraint above. Do not spend time here. |
| Dedicated *loginable* account | Yes | A job cannot read the human's home. Costs: add it to nix `trusted-users`, log in once per boot (or enable auto-login), start its own apiserver. |
| The maintainer's own account | Yes | Zero setup — nix trust, apiserver, Go and PATH all already work. A job runs with full read access to that home. |

**The maintainer's own account was chosen (2026-09-14), and the reasoning holds only while its
premise holds:** the only trigger is `workflow_dispatch`, which a fork cannot cause and which
needs write access — held by the maintainer. So the code that executes is code the maintainer
merged, which is what they already run locally as themselves.

> [!WARNING]
> **That premise is enforced, not trusted.**
> `integration/selfhostedtriggers_test.go` fails if any workflow targeting a `self-hosted` runner
> declares a trigger a fork can cause, and fails if such a workflow has no `github.repository ==`
> guard. It is keyed on the `self-hosted` label rather than on a filename, so a workflow added
> later is covered automatically. It runs under `-short`, on every push.
>
> Two practical consequences of running as the maintainer's account:
>
> - **Checkout must not mutate `~/.gitconfig`.** `apple-container.yml` sets
>   `set-safe-directory: false` on `actions/checkout` because the default appends
>   `[safe] directory = …` globally on every run (measured 2026-09-16: 116 accumulated lines in a
>   symlinked dotfiles repo). Because `Runner.Worker` and the workspace share the same user, the
>   entry is unnecessary.
> - **The optional dispatcher is unattended.** If installed
>   ([below](#optional-let-the-mac-dispatch-itself)), it fires on wake and every five minutes,
>   including on commits an agent pushed. Skipping the dispatcher removes this entirely: without it
>   nothing runs that you did not type.
>
> Both third-party actions (`actions/checkout` and `actions/setup-go`) are pinned to full commit
> SHAs in `apple-container.yml` rather than mutable tags.

## Apple Container's apiserver

Installed is not running. On a fresh Mac `container system status` reports *"apiserver is not
running and not registered with launchd"*, and every test in the subset will fail on it.

```console
$ container --version
$ container system start          # registers the per-user launchd agent
$ container system status
```

`container system start` **prompts to install a kernel** unless given `--enable-kernel-install`
or `--disable-kernel-install`. Answer it interactively here rather than discovering it inside a
CI step that has no terminal.

> [!NOTE]
> **The workflow records `container --version` on every run.** Its `Runner facts` step prints
> `sw_vers`, `uname -m`, `container --version`, and `container system status` because the
> `container` release decides half of what the parity suite measures (the `:ro` behavior
> especially). Earlier research measured **0.12.3**; the runner Mac ran **1.1.0** on 2026-09-14.

## Register the runner

The label is the contract: `apple-container.yml` selects
`runs-on: [self-hosted, apple-container]`, and a runner missing either is never chosen. GitHub
does not report that as an error — the run sits waiting for a runner matching the labels, which
reads like a machine that is off.

**`--labels apple-container` is the only label you pass.** `self-hosted` is added automatically,
and OS/arch labels are deliberately not selected on: `apple-container` is carried by one machine,
so OS/arch labels narrow nothing while adding strings that must match GitHub's auto-label
spelling exactly. Verified 2026-09-14: the runner's own `_diag` logs report `self-hosted`,
`ARM64` and `apple-container`, but for the OS they say `Darwin` and `OSX`, never `macOS`.

1. Repo → Settings → Actions → Runners → **New self-hosted runner** → macOS / arm64.
2. Run the commands it gives you (they carry a short-lived registration token). Install into its
   own directory, not a repo checkout:

```console
$ mkdir -p ~/actions-runner && cd ~/actions-runner
$ curl -o actions-runner-osx-arm64.tar.gz -L <URL from the UI>
$ tar xzf actions-runner-osx-arm64.tar.gz
$ ./config.sh --url https://github.com/mschulkind-oss/yolo-jail \
    --token <TOKEN from the UI> \
    --name <this-mac> \
    --labels apple-container \
    --work _work
```

`--labels` adds to the automatic labels rather than replacing them, so `apple-container` is all
you need. Add `--unattended` to skip the interactive prompts (runner group, name, work folder —
every default is fine).

Install and start the LaunchAgent service:

```console
$ ./svc.sh install
$ ./svc.sh start
$ ./svc.sh status
```

## Verify and realize the jail image

Check the runner locally — this needs no credentials:

```console
$ launchctl list | grep 'actions\.runner\.'
-   0   actions.runner.mschulkind-oss-yolo-jail.<this-mac>
```

Confirm GitHub agrees on **Settings → Actions → Runners** (`gh` can only query that endpoint with
an admin PAT, which this design removed):

> Idle · `self-hosted` `macOS` `ARM64` `apple-container`

Extra labels there are fine — the job selects on `[self-hosted, apple-container]`.

Drive a run by hand:

```console
$ gh workflow run apple-container.yml --repo mschulkind-oss/yolo-jail --ref main
$ gh run watch
```

**Expect the job to start within seconds, not sit queued.** Queued means the runner is not
connected — check the `launchctl` line above — and *"waiting for a runner matching the labels"*
means a label is missing rather than the Mac being down.

### Image realization and nix trust

An arm64 Mac evaluates and needs **`aarch64-linux`** derivations for `.#ociImage`. The workflow
handles this in two steps:

1. **Realize (`Realize the jail image (building through the Apple Container builder)`):**
   - `nightly-macos.yml`'s `push-arm-image-cache` job (running on `ubuntu-24.04-arm`) publishes
     the `aarch64-linux` closure to Cachix on the nightly cadence. When Cachix holds the closure
     for the commit's `flake.nix` + `flake.lock`, nix substitutes it without building.
   - When Cachix misses (for instance, a commit that moved `flake.nix` or `flake.lock` before
     the nightly ran), the workflow invokes `scripts/mac-ac-linux-builder.sh` (which automates
     [`mac-ac-container-builder.md`](../plans/runbooks/mac-ac-container-builder.md)): it starts
     the zero-sudo Linux builder inside Apple Container, discovers its current IP (which changes
     between starts), pins its SSH host key in the builder spec, and passes `--builders "$SPEC"`
     (overriding any stale builder entry in `/etc/nix/nix.custom.conf`).
   - **Prerequisite:** the runner user **must be in nix `trusted-users`**, or
     `--accept-flake-config` and `--builders` are silently ignored. Check that `nix store info`
     reports `Trusted: 1`. (A dedicated account needs adding to `trusted-users` explicitly.)
2. **Load (`Load the realized image into Apple Container's store`):**
   - Runs `YOLO_LOAD_RUNTIME=container just load` on every dispatch so a new `imageIdentity`
     lands under its own content tag beside existing images without overwriting them.

## Optional: let the Mac dispatch itself

Everything above gives a runner you drive by hand. Installing the LaunchAgent below makes
dispatch automatic; it is the half that replaced a GitHub Actions `schedule:` plus an admin PAT.

Two committed files wire it up:

```console
$ install -m 755 scripts/mac-runner-dispatch.sh ~/.local/bin/mac-runner-dispatch.sh
$ sed "s|__HOME__|$HOME|g" scripts/com.yolo-jail.mac-runner-dispatch.plist \
    > ~/Library/LaunchAgents/com.yolo-jail.mac-runner-dispatch.plist
$ launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.yolo-jail.mac-runner-dispatch.plist
```

`RunAtLoad` plus `StartInterval 300` fires when the Mac **wakes** and every five minutes while
awake — which a cron on GitHub's side cannot do. Watch its log:

```console
$ tail -f ~/.local/state/yolo-jail/mac-runner-dispatch.log
2026-09-14T11:55:51-0400  no actions.runner launchd agent is loaded, so a dispatch would
                          queue instead of running. Start it with: (cd ~/actions-runner && ./svc.sh start)
```

Key properties of `scripts/mac-runner-dispatch.sh`:

- **Checks the runner locally before dispatching.** A dispatch onto a machine whose runner is
  not listening queues; the Mac being awake is necessary but not sufficient (`svc.sh install` may
  not have run, or the runner may be stopped).
- **Dispatches a commit at most once.** Records the dispatched SHA under
  `~/.local/state/yolo-jail/last-dispatched-<workflow>-<ref>`, so an unchanged `main` never
  re-runs. Re-running an unchanged commit is a manual `gh workflow run`.
- **Unsets `GH_TOKEN` and `GITHUB_TOKEN`.** Prevents a shadowing fine-grained token (e.g. from a
  repo `.env` without `actions: write`) from overriding the stored `gh auth` login and failing
  with HTTP 403.
- **Every outcome exits 0 and is logged.** launchd has no terminal, and ordinary states ("runner
  not running", "nothing new") should not generate system-log failures.
- **Concurrency lets the running job finish.** `apple-container.yml` sets
  `cancel-in-progress: false` so a burst of pushes finishes the active run and replaces only the
  queued successor rather than cancelling every run mid-flight.

**Measured tick cost** (2026-09-14 on the runner Mac): ~0.4 s wall and **~0.1 s CPU** per tick
(25 ms for the local `launchctl` check, ~370 ms for the GitHub SHA check, mostly network wait).
At 300 s that is 288 ticks/day (~29 s of CPU daily) and 12 API calls/hour against an
authenticated limit of 5000. Launchd does not wake a sleeping Mac — missed intervals coalesce
into one run on wake.

Uninstall:

```console
$ launchctl bootout gui/$(id -u)/com.yolo-jail.mac-runner-dispatch
$ rm ~/Library/LaunchAgents/com.yolo-jail.mac-runner-dispatch.plist
```

## Housekeeping on a non-ephemeral runner

**The runner is not ephemeral.** Every other macOS job in this repo runs on a fresh VM that is
discarded; here a leaked container or an unremovable workspace persists on an actual laptop until
the next run trips over it. The workflow's `Leftovers (report only)` step lists `container ls
--all` and `container image ls` without deleting anything — the fixtures clean up after
themselves, so anything still standing is evidence of one that failed to, and reaping it would
destroy the trace. Read that step's output when a run is red.

To stop or remove the runner:

```console
$ cd ~/actions-runner && ./svc.sh stop
$ ./svc.sh uninstall            # keeps the registration
$ ./config.sh remove --token <a fresh removal token from the UI>
```

### Reboot recovery

Observed 2026-12-08 at `e8c275383` (~75 minutes after a Mac reboot, with no manual start or
stop): `actions.runner.mschulkind-oss-yolo-jail.matt` (`gui/501`), the Apple Container services
in `gui/501` (`apiserver`, `machine-apiserver`, `container-core-images`,
`container-network-vmnet.default`), `local.container-system-start`, `yolo-ac-builder`,
`com.yolo-jail.mac-runner-dispatch`, and `com.yolo-jail.store-gc` all recovered cleanly and
served parity runs. The Podman machine does not auto-start at login, and no scheduled
self-hosted job needs it (only manual `orbstack.yml` uses `podman`, while `nightly-macos.yml`'s
podman job runs on hosted `macos-26-intel`).

## Why it's this way

### No repository secret or probe PAT

Earlier drafts of the workflow used a `schedule:` plus a hosted `runner-check` job querying
`GET /repos/{owner}/{repo}/actions/runners` with a fine-grained PAT (`Administration: Read-only`)
stored as `YOLO_RUNNER_PROBE_TOKEN`, because `administration` cannot be granted to `GITHUB_TOKEN`.
Without it, a cron targeting an absent Mac queued jobs for up to 24 hours.

Because a self-hosted runner is an **outbound long-poll client** (it dials GitHub and holds the
connection open, which is why it needs no inbound ports and works behind NAT), GitHub only knew
the Mac was online because the Mac had told it. Answering the question locally on the Mac via
`launchctl list | grep 'actions\.runner\.'` and dispatching with the maintainer's existing `gh`
login (`repo` scope) eliminated the PAT, the secret, the hosted probe job, and the duplicate
runner-label selector.

### What is deliberately not here

- **Whether Apple Container works at all.** [`mac-ac-container-builder.md`](../plans/runbooks/mac-ac-container-builder.md)
  and [`macos-support-matrix.md`](../research/macos-support-matrix.md) carry the hardware results.
- **What the subset tests assert.** `integration/applecontainer_test.go`'s header is the
  authority, including the rule for growing the suite: one test at a time, each added only after
  it has passed on hardware (or as an explicit experiment that passes on either answer).
- **The podman macOS suite.** `nightly-macos.yml` runs on `macos-26-intel` because GitHub's
  hosted Apple Silicon runners lack nested virtualization. Moving that suite to this self-hosted
  Mac was considered and deferred on 2026-09-14; see
  [`macos-support-matrix.md#OQ-MX1`](../research/macos-support-matrix.md#OQ-MX1).
