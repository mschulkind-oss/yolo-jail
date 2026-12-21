---
title: "v0.23 onboarding audit (two-minute path, Linux nested jail)"
date: 2026-12-21
status: current
tags: [onboarding, docs, witnesses, as-d6]
summary: "Clean-state onboarding transcripts and timings from a nested Linux jail, an audit of the AS-D3 narrative captures, follow-up fixes, and the real-host witnesses this host cannot give."
---

# v0.23 onboarding audit

**HEAD (measured):** `ceb425b1cbcbc25074a01cefab9d02af21af4fc3`, the base of this lane. No code changed; this is a docs-only report.

## Host environment (c1)

- `uname -a`: `Linux 24078ca64dcf 7.3.9-zen1-1-zen #1 ZEN SMP PREEMPT_DYNAMIC Mon, 14 Dec 2026 17:35:52 +0000 x86_64 GNU/Linux`
- `podman info --format '{{.Host.Security.Rootless}}'`: `false`
- `podman info --format '{{.Host.RootlessNetworkCmd}}'`: `slirp4netns`
- **Nested jail: yes.** `/run/.containerenv` is present. The inherited lane environment sets `YOLO_JAIL=1`, `YOLO_SETUP=podman-self` and `YOLO_VERSION=0.22.0+311.gad8bd023475d`, so every command prints `in-jail`. The `YOLO_VERSION` override is inherited from the lane, not set by this report. No `YOLO_*` variable was unset.
- Host user home (lane): `/home/agent`. Build: `just build-dev-bundle` ran with that `$HOME`.

## Method

- **Build (no image build):** `just build-dev-bundle`, run with the lane's real `$HOME`. It resolved to the cached dev bundle, so nothing was rebuilt.
- **Launcher:** every step invoked the emitted launcher by absolute path, `/home/agent/.local/share/yolo-jail/dev-bundles/a837f8c00ac504d1-d8e72a46a657045f28d5599aaecfeb55/bin/yolo`, never bare `yolo` and never `/bin/yolo`.
- **Clean state:** each step used a fresh `mktemp -d` HOME and a fresh `mktemp -d` workspace, both under the lane scratch directory. Timing is `date +%s%N` around each command, one run each (n=1).
- **Not run:** `yolo check` was run plain, without `--no-build`. Inside a jail it skips the image build by design (`Container Image` SKIP), so nothing was built. `claude` was not launched. `yolo -- claude` was not run.
- **Cleanup:** the throwaway HOME and workspace were removed after the transcripts were saved. The transcripts are kept in the lane scratch directory and are not committed.
- **Redaction:** the only edit to the transcripts is `<throwaway-home>` and `<throwaway-workspace>` in place of the temp paths. Nothing else changed; warning and advice text is complete.

### Timings

```text
init-user-config rc=0 ms=17
pack-add-claude rc=1 ms=18
check rc=0 ms=698
```

Step meanings: `init-user-config` rc=0; `pack-add-claude` rc=1 (refused, expected in a jail, see L1); `check` rc=0. `build` was a cache hit (`real 1.277s`).

### Build output (verbatim)

```text
go run ./tools/deploy bundle build-dev --repo "$(pwd -P)" --home "$HOME"
/home/agent/.local/share/yolo-jail/dev-bundles/a837f8c00ac504d1-d8e72a46a657045f28d5599aaecfeb55/bin/yolo

real	0m1.277s
user	0m0.505s
sys	0m0.504s
```

### `yolo init-user-config`: stdout (verbatim, redacted paths)

```text
Created <throwaway-home>/.config/yolo-jail/config.toml
It selects no packs yet, so a jail has no coding agent. Next:
  1. Choose your agent:  yolo pack add claude
     (`yolo pack --help` says what other packs deliver)
  2. Check the edit:  yolo check
  3. From your project's directory, launch it:  yolo -- claude
```

stderr:

```text
yolo-jail 0.22.0+311.gad8bd023475d | linux/x86_64 | in-jail
```

### `yolo pack add claude`: stdout empty; stderr (rc 1, verbatim)

```text
yolo-jail 0.22.0+311.gad8bd023475d | linux/x86_64 | in-jail
yolo pack add: the pack list is in your user config, which only the host can change. Ask the human to paste this line into a host terminal:
    yolo host-run -C /workspace --name pack-add -- yolo pack add claude
```

### `yolo check`: stdout (verbatim, redacted paths)

```text

YOLO Jail Check

Version: 0.22.0+311.gad8bd023475d (YOLO_VERSION override; binary 0.23.0+17.gceb425b1cbcb; build stamp v0.23.0-17-gceb425b1cbcb, commit ceb425b1cbcb)

Container Runtime
  ✓ [PASS] podman: podman version 6.2.1

Nix
  ✓ [PASS] Nix: 2.35.6
  ✓ [PASS] Nix daemon: connected

Global Storage
  ✓ [PASS] Home: <throwaway-home>/.local/share/yolo-jail/home
  ! [WARN] Mise (jail store) directory missing: <throwaway-home>/.local/share/yolo-jail/mise
         -> Will be created on first run
  ✓ [PASS] Containers: <throwaway-home>/.local/share/yolo-jail/containers
  ✓ [PASS] Agents: <throwaway-home>/.local/share/yolo-jail/agents
  ✓ [PASS] Build: <throwaway-home>/.local/share/yolo-jail/build

Config Files
  ✓ [PASS] Parsed user config: <throwaway-home>/.config/yolo-jail/config.toml
  ✓ [PASS] No workspace config found (yolo-jail.toml; a project needs none, and `yolo init` writes one)

Resource Groups
  Resource groups: disabled (no workspace mapping)

  ✓ [PASS] flake.nix found: /home/agent/.local/share/yolo-jail/dev-bundles/a837f8c00ac504d1-d8e72a46a657045f28d5599aaecfeb55/share/yolo-jail/flake.nix (via flake bundle beside the binary)
Merged Configuration
  ✓ [PASS] Runtime available: podman
  ✓ [PASS] Merged config is semantically valid

Packs
  ! [WARN] No packs are configured, so this jail has no coding agent
         -> Each agent comes in a pack. To add one, run `yolo pack add claude` on the host. `yolo pack --help` lists the other ways.
  ✓ [PASS] cgroup-delegate: ships with yolo

Entrypoint Dry-Run
  ✓ [PASS] Generated per-agent jail config in a temp home

Image Build
  ! [WARN] Skipped nix build (--no-build)
         -> `yolo check` without --no-build builds the image this config needs.

Container Image
    [SKIP] yolo check does not check the container image from inside a jail
         -> The image is the host's to build and load; run `yolo check` there.

Running Jails
  ✓ [PASS] No jails currently running

Loopholes
    [SKIP] yolo check does not check host services from inside a jail
         -> Host services run on the host. Run `yolo check` on the host to see whether they are healthy.

Per-jail host-service liveness
    [SKIP] yolo check does not test whether host services answer from inside a jail
         -> These probes dial host sockets; run `yolo check` on the host.

Scope
  - Disk usage: inventory and reclaim are separate from readiness checks — yolo stores / yolo prune

Background CPU priority
    [SKIP] Background CPU priority: host systemd slice status is not visible from inside a jail

FHS loader (nix-ld)
  ✓ [PASS] mise node runs env-free: v22.24.0 (nix-ld OK)
  ! [WARN] mise air interpreter glibc differs from merged tree: glibc-2.42-67 (tool) vs glibc-2.44-57 (image)
         -> Tool /mise/installs/go-github-com-air-verse-air/1.67.4/bin/air was built against /nix/store/qqiqd3ah10x8hzsif4j1y4xc1miw23nx-glibc-2.42-67, but the jail image provides /nix/store/754mnxiiif3q5jm5qvczm0a0d50bp9zf-glibc-2.44-57. If ambient LD_LIBRARY_PATH exports /lib or /usr/lib, this causes GLIBC_PRIVATE symbol lookup errors. Reinstall the tool under the current image to align the interpreter.
  ! [WARN] mise overmind interpreter glibc differs from merged tree: glibc-2.44-25 (tool) vs glibc-2.44-57 (image)
         -> Tool /mise/installs/go-github-com-darth-sim-overmind-v2/2.5.1/bin/overmind was built against /nix/store/h4wfwic161kxrr74jlzla5lsm28hgary-glibc-2.44-25, but the jail image provides /nix/store/754mnxiiif3q5jm5qvczm0a0d50bp9zf-glibc-2.44-57. If ambient LD_LIBRARY_PATH exports /lib or /usr/lib, this causes GLIBC_PRIVATE symbol lookup errors. Reinstall the tool under the current image to align the interpreter.
  ! [WARN] mise lua interpreter glibc differs from merged tree: glibc-2.44-25 (tool) vs glibc-2.44-57 (image)
         -> Tool /mise/installs/lua/5.4.9/bin/lua was built against /nix/store/h4wfwic161kxrr74jlzla5lsm28hgary-glibc-2.44-25, but the jail image provides /nix/store/754mnxiiif3q5jm5qvczm0a0d50bp9zf-glibc-2.44-57. If ambient LD_LIBRARY_PATH exports /lib or /usr/lib, this causes GLIBC_PRIVATE symbol lookup errors. Reinstall the tool under the current image to align the interpreter.
  ! [WARN] mise luac interpreter glibc differs from merged tree: glibc-2.44-25 (tool) vs glibc-2.44-57 (image)
         -> Tool /mise/installs/lua/5.4.9/bin/luac was built against /nix/store/h4wfwic161kxrr74jlzla5lsm28hgary-glibc-2.44-25, but the jail image provides /nix/store/754mnxiiif3q5jm5qvczm0a0d50bp9zf-glibc-2.44-57. If ambient LD_LIBRARY_PATH exports /lib or /usr/lib, this causes GLIBC_PRIVATE symbol lookup errors. Reinstall the tool under the current image to align the interpreter.

Nix auto-GC (store growth net)
    [SKIP] Nix auto-GC: the host daemon's min-free — a host fact, not visible from inside a jail
         -> `nix config show` here reads this jail's own nix config, not the host daemon's. Run `yolo check` on the host.

Store maintenance (automatic cleanup)
  ✓ [PASS] store maintenance is healthy: scheduler unknown, 0 B protected, 0 B reclaimable
  - no scheduler state has been recorded yet; cleanup runs on producer events and launches until one is

Summary
  17 passed, 7 warnings, 5 skipped
```

stderr:

```text
yolo-jail 0.22.0+311.gad8bd023475d | linux/x86_64 | in-jail
```

## Audit of the live clean-state transcripts (c2)

Each finding names its evidence and a concrete follow-up.

- **L1 (blocking for a new user).** The init "Next" list (step 1) says `yolo pack add claude`, and `yolo check` says "run `yolo pack add claude` on the host". Inside a jail that command is refused (rc 1). Nothing in the init output says step 1 runs on the host. Evidence: init stdout; `pack-add-claude` rc=1 (18 ms). The refusal is printed by `printPackHostRun` at `internal/cli/packadd.go:33-37`. **Fix:** when `in-jail`, print the `yolo host-run ...` line in the init "Next" list, or say "on your computer, outside the jail" next to step 1.
- **L2 (jargon, written for an agent).** The refusal says "Ask the human to paste this line into a host terminal". A new user is the human here, and "host terminal" is not a term a user knows. Evidence: `internal/cli/packadd.go:36`. **Fix:** "Run this in a terminal on your computer, outside the jail:".
- **L3 (confusing version line).** Every command prints `yolo-jail 0.22.0+311.gad8bd023475d`. `yolo check` says `Version: 0.22.0+311.gad8bd023475d (YOLO_VERSION override; binary 0.23.0+17.gceb425b1cbcb; ...)`. The launcher is the 0.23.0 bundle, so a user cannot tell which version runs. The confusion is limited to environments with an override, which is this lane's case. **Fix:** name the binary version as the primary version, and mark an override once, with what it changes.
- **L4 (developer-only advice in a user check).** The four `mise ... interpreter glibc differs` WARNs in `yolo check` say "Reinstall the tool under the current image" and name `/mise/installs/...` paths, with no command. The check's own output shows the throwaway HOME has no mise store (`Mise (jail store) directory missing`). The `/mise` tree is the lane's host-mapped store (`YOLO_HOST_PATH_MAP` maps `/mise`), not something this user created. A new user cannot act on these and reads them as a broken install. Evidence: the full WARN blocks above; `internal/cli/check/section_nixld.go:88-93` (the message). **Fix:** show these only when the jail's tools live under the user's HOME, or give the reinstall command. Do not ask a user to act on a path they did not create.
- **L5 (host-only facts shown as skips).** Five in-jail SKIP blocks (`Container Image`, `Loopholes`, `Per-jail host-service liveness`, `Background CPU priority`, `Nix auto-GC`) tell the user to run `yolo check` on the host. They are accurate, but a new user reads a list of SKIPs as failures, and `Nix auto-GC` uses the term "host daemon's min-free". **Fix:** collapse them into one line in an in-jail check: "host checks: run `yolo check` on your computer".
- **L6 (benign warning reads as a problem).** The `Mise (jail store) directory missing ... Will be created on first run` WARN is benign, but it counts in the summary (`7 warnings`). Source: `internal/cli/check/check.go:611`. **Fix:** report "will be created on first run" as a note, not a warning, and leave it out of the warning count.
- **L7 (jargon in the store line).** `Store maintenance ... no scheduler state has been recorded yet; cleanup runs on producer events and launches until one is` uses "producer events" and "scheduler" with no user meaning. Source: `internal/storegc/health.go:29`. **Fix:** "Cleanup runs when you launch a jail; nothing has run yet."
- **L8 (CPU priority is not checked in a jail).** The live check skips `Background CPU priority` because the host's systemd slice is not visible from inside a jail. No live transcript witnesses the CPU-priority claim in C4 below; it is owed to a real host (AS-D6).
- **L9 (the `check` version line hides the user's real build).** Covered by L3; listed for the separate `Version:` header only.

## Audit of the AS-D3 narrative captures (c2)

Sources: `internal/cli/run/testdata/launch_cold.stderr.txt`, `launch_cold.launch.log.txt`, `launch_warm.stderr.txt`, `launch_warm.launch.log.txt`, `internal/cli/check/testdata/check_one_pack.stdout.txt`, `check_one_pack.stderr.txt`. Line numbers are from these files at HEAD.

- **C1 (developer jargon in launch disclosure).** `launch_cold.stderr.txt:4-5` says `RUNS yolo internal daemon claude-oauth-broker --socket '{socket}' ... --self-check on your machine`. A user cannot act on a socket flag. **Fix:** "starts its sign-in helper on your computer", and move the command to the launch log.
- **C2 (unpinned installer: a warning with no next step).** `launch_cold.stderr.txt:14` (also `launch_cold.launch.log.txt:31`, `launch_warm.stderr.txt:14`): "RUNS an installer downloaded from the internet, INSIDE THE JAIL ... https://claude.ai/install.sh — NOT PINNED: whatever that URL serves at that moment is what runs". The line gives no choice and no next step. This audit found no user option for pinning in the captures, so none is claimed. **Fix (owner decision):** either name the user action if a pin key exists (look it up before naming it), or say plainly that there is no option today.
- **C3 (warm launch repeats the whole disclosure).** `cmp` of `launch_cold.stderr.txt` and `launch_warm.stderr.txt` reports them identical (verified). The warm launch log already says `config: effective config unchanged since the previous launch` (`launch_warm.launch.log.txt:12`) and `packs: unchanged since the previous launch` (line 13), yet the user-facing stderr prints the full pack block. **Fix:** on a warm launch with unchanged packs, print one line ("Packs unchanged since the last launch; see the log") and keep the full block for a cold or changed launch.
- **C4 (CPU priority: two different values for one host).** The launch prints `running at normal CPU priority` (`launch_cold.stderr.txt:11`; the disclosure string is at `internal/cli/run/cpupriority.go:109`). The check prints `machine.resources.cpu_priority: idle (default) — Podman is rootful` as a WARN (`check_one_pack.stdout.txt:78`; the rootful branch is `internal/cli/check/section_cpupriority.go:102`, and the label `idle (default)` is the configured value). A user reads "normal" at launch and "idle" in the check, on the same rootful condition. **Source-only finding:** the two captures are fixtures, and the live check here skips this section (L8), so this is not witnessed on a real host. **Fix:** report the effective value in both places in one clause, for example "CPU priority: normal (rootful Podman; idle needs rootless Podman)". Verify on the real rootful host (AS-D6).
- **C5 (config jargon in the launch line).** `launch_cold.stderr.txt:10` says `setup podman-self (Podman, as you; bridged) - from --setup`, and `launch_cold.launch.log.txt:9` says `notch=jail`. Neither is explained. **Fix:** print `Jail: yolo-... (Podman, as you)` on stderr, and keep `notch` and the setup name out of user output.
- **C6 (developer variable list).** `launch_cold.launch.log.txt:4` lists ten `YOLO_*` variables as unset. That is for a maintainer. It is in the log file, not on stderr, which is correct. **Fix:** none; keep it out of user output.
- **C7 (ambiguous "done").** `launch_cold.stderr.txt:19-20`: "Started the background yolo process (pid <pid>)." then "The background yolo process is done." A user reads "done" as "finished", when the background process keeps the jail running. **Fix:** "The jail is running in the background; quit your session to stop it."
- **C8 (unexplained exit code in the launch log).** `launch_cold.launch.log.txt:38` and `launch_warm.launch.log.txt:38` read `=== launch done, rc=3 ===`. The value is passed in by the caller (`internal/cli/run/launchlog.go:234`). Neither the log nor stderr says what 3 means, so a user cannot tell from `launch_cold.stderr.txt:20` whether the launch worked. **Fix:** print a plain success or failure line on stderr, and name what rc=3 means in the log.
- **C9 (`just` advice to a brew user).** `check_one_pack.stdout.txt:65` says "run `--init-ca` or `just deploy`". A brew install has no `just` and no checkout. Source: `internal/oauthbroker/selfcheck.go:61`. **Fix:** name only the in-product command (`--init-ca`).
- **C10 (internal wording in MCP advice).** `check_one_pack.stdout.txt:69` says "sign in to a user-level server with your selected agent". "User-level server" is config vocabulary, not a user task. Source: `internal/mcpauthdaemon/main.go:108`. **Fix:** "sign in to an MCP server from your agent, then relaunch the jail."
- **C11 (config keys in default check output).** `check_one_pack.stdout.txt:84-87` shows `yolo's copies of your agents` and `host-floor`, `host_wrappers`, `host_management` in the default output. A new user cannot act on them. **Fix:** show the first line only, and move the config keys behind `--verbose`.
- **C12 (benign missing-directory warnings read as five problems).** `check_one_pack.stdout.txt:15-24` shows five WARN lines (Home, Mise, Containers, Agents, Build), each "Will be created on first run". All are benign, and the live check (L6) has the same shape. **Fix:** fold them into one line: "5 directories will be created on the first run."
- **C13 (no-action warning).** `check_one_pack.stdout.txt:11-12` says yolo could not run nix to test the Nix daemon, and gives the exact command. This one is actionable. It is listed so the audit covers every warning in the capture; no change is needed.

## Fixed and committed

None. This is a docs-only report. No code, design doc, or plan row changed. The findings above are follow-ups.

## Open decisions

- **L1 / C2 (owner):** whether the in-jail init "Next" list prints the `host-run` line or a separate in-jail path. Either is a code change for a later item.
- **C2 (owner):** whether the unpinned installer has a user option. None was found in the captures; this report does not claim one exists.
- **C4 (owner):** which value is the single source of truth for CPU priority, the configured value or the effective one. This report recommends the effective value.

## Owed real-host witnesses (AS-D6)

**Nested-jail statement:** a nested Linux jail cannot witness the `apple-container-self` or `seatbelt-self` setups, which are macOS-only. It also cannot witness reachability (`--net=host`) or the rootless-only paths of a real rootless Linux host. This host is nested and rootful (`Rootless=false`, `RootlessNetworkCmd=slirp4netns`). Everything above is nested-jail evidence only. The CPU-priority claim (C4) is unwitnessed, and the three setups below are owed from real hosts.

### macOS witness (`apple-container-self` and `seatbelt-self`)

Run on a real macOS host, not inside a jail:

```sh
set -eu
brew install mschulkind-oss/tap/yolo-jail
YOLO_BIN="$(brew --prefix yolo-jail)/bin/yolo"
test -x "$YOLO_BIN" || { echo "STOP: no launcher at $YOLO_BIN; the formula did not install"; exit 1; }
"$YOLO_BIN" --version
T="$(mktemp -d)"; W="$(mktemp -d)"
HOME="$T" "$YOLO_BIN" init-user-config
HOME="$T" "$YOLO_BIN" pack add claude
(cd "$W" && HOME="$T" "$YOLO_BIN" check)
(cd "$W" && HOME="$T" "$YOLO_BIN" -- claude)
rm -rf "$T" "$W"
```

Record for each setup: the `yolo: setup ...` line from the launch (it must name `apple-container-self` or `seatbelt-self`), the three timings, and the `yolo check` output verbatim. To witness both setups on one host, run the sequence once with `YOLO_SETUP=apple-container-self` and once with `YOLO_SETUP=seatbelt-self`.

### Rootless Linux witness (`podman-self`)

Run on the real rootless Linux host, not inside a jail:

```sh
set -eu
brew install mschulkind-oss/tap/yolo-jail
YOLO_BIN="$(brew --prefix yolo-jail)/bin/yolo"
test -x "$YOLO_BIN" || { echo "STOP: no launcher at $YOLO_BIN; the formula did not install"; exit 1; }
podman info --format 'rootless={{.Host.Security.Rootless}} network={{.Host.RootlessNetworkCmd}}'
test "$(podman info --format '{{.Host.Security.Rootless}}')" = true || { echo "STOP: host is not rootless; this witness needs a rootless host"; exit 1; }
T="$(mktemp -d)"; W="$(mktemp -d)"
HOME="$T" "$YOLO_BIN" init-user-config
HOME="$T" "$YOLO_BIN" pack add claude
(cd "$W" && HOME="$T" "$YOLO_BIN" check)
(cd "$W" && HOME="$T" "$YOLO_BIN" -- claude)
rm -rf "$T" "$W"
```

Record the `podman info` line (both `Rootless` and `RootlessNetworkCmd`), the `yolo: setup podman-self` line, and the timings. On this rootless host, also confirm C4: the check and the launch must report the same effective CPU priority.

## Evidence

- Build: `just build-dev-bundle` with the lane's `$HOME`, rc 0, cache hit (content hash `a837f8c00ac504d1-d8e72a46a657045f28d5599aaecfeb55`).
- Live runs: transcripts saved under the lane scratch directory (`transcripts/`); throwaway HOME and workspace removed afterward.
- AS-D3 captures: the checked-in files named above, read at HEAD `ceb425b1c`. `cmp` of the cold and warm stderr captures: identical.
- Source checks: `internal/cli/packadd.go:33-37`, `internal/cli/run/cpupriority.go:109`, `internal/cli/check/section_cpupriority.go:102`, `internal/cli/run/launchlog.go:234`, `internal/oauthbroker/selfcheck.go:61`, `internal/mcpauthdaemon/main.go:108`, `internal/cli/check/section_nixld.go:88-93`, `internal/cli/check/check.go:611`, `internal/storegc/health.go:29`.
