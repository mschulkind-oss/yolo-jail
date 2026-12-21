---
title: "Program delivery: no silent fallback to an older version (PD-NF1)"
status: current
stage: CURRENT
verified: 2026-12-03
verified_commit: d6e0b8df6
covers:
  - internal/entrypoint/shims.go
  - internal/entrypoint/serverrefresh.go
  - internal/entrypoint/updaterefusal_test.go
  - internal/hostfloor/nofallback.go
  - internal/hostfloor/ensure.go
  - internal/hostfloor/prelaunch.go
  - internal/patchrecovery/patchrecovery.go
  - internal/cli/hostreadiness.go
  - internal/cli/hostprelaunchrefresh.go
  - internal/cli/programcapturehost.go
  - internal/cli/patchedadvance.go
  - internal/cli/patchfailure.go
tags: [no-fallback, updates, hatches, refusal, probes, reference]
summary: "PD-NF1 and its implementation rules (PD-NF2–PD-NF8): when yolo finds a newer version of a managed program and installing, capturing, or building it fails, the command or launch stops and names the recovery hatches rather than quietly running the older copy; unreachable upstreams stay could-not-check."
---

# No silent fallback to an older version (PD-NF1)

**Status:** Verified 2026-12-03 against `d6e0b8df6`.

Under [`PD-NF1`](rulings.md#PD-NF1) (owner ruling, 2026-10-16), whenever yolo has found a newer
version of a program it manages from an upstream — a pack program, an agent CLI, an MCP server, a
patched fork or extension, or a host-floor install — and installing, capturing, or building it fails
(including failures in yolo's own build steps), **the act stops and lists the recovery hatches**.
Yolo never quietly runs the older version with a warning. Only an explicit user hatch or an
`agent_updates` hold runs the older version.

**Not a failure:** being unable to reach upstream at all (offline, upstream down). Yolo cannot know
whether a newer version exists, so it runs what is installed and prints that it could not check.

---

## Refusal format and `YOLO_USE_INSTALLED` (`PD-NF2`)

Every refusal shares one layout (`internal/patchrecovery`), matching
[`patched-forks.md`](../patched-forks.md#85-recovery-hatches): an `ERROR` line naming what was
found, the facts, a blank line, `Repair:` with a command to copy, and `Start anyway:` with the
hatches:

```text
yolo: ERROR: tool 1.0.0 → 9.9.9: installing the newer version failed
  npm install -g tool@latest exited with an error (its output is above).

Repair:
  fix what stopped it (its output is above), then run tool again, which retries the update:
    tool

Start anyway:
  YOLO_USE_INSTALLED=tool tool            in this jail: run the installed 1.0.0
  YOLO_USE_INSTALLED=tool yolo -- tool    from the host: run the installed 1.0.0
```

A launcher's refusal exits **75** and removes the act's throttle stamp so the next invocation
retries.

**`YOLO_USE_INSTALLED` (`PD-NF2`):**

- The unpatched counterpart to `YOLO_USE_CACHED_GOOD`, using the same grammar: `1`, or comma-separated
  names matching the program's pack, its binary name, or an MCP server's package.
- Inside a jail, read at runtime from the command environment (`YOLO_USE_INSTALLED=claude claude`).
- From the host, read by `yolo host` and forwarded into a fresh container launch, an attach, and a
  `macos-user` session (`YOLO_USE_INSTALLED=claude yolo -- claude`).
- Never baked into a launcher, so one invocation's hatch does not outlive it.
- Does not bypass an explicit `--update`.

---

## Post-failure upstream probing (`PD-NF3`)

An update act that asks no separate version question — a vendor update verb, an installer re-run, a
pre-launch refresh, or a host-floor re-capture — cannot tell up front whether a newer version
exists. When such an act fails or times out, yolo probes upstream **after** the failure (keeping
successful acts free of extra network calls), bounded to **10 s** in a jail and **8 s** on the host
floor:

- **npm-backed acts:** `npm ping`.
- **Installer-backed acts:** HTTP `HEAD` to the program's declared `update_probes` entry first when
  its pack names one (e.g. `downloads.claude.ai`), then to the installer URL.
- **Outcome:** if upstream answers, the failure is a failed update and the command stops; if
  upstream does not answer (or the installer script itself could not be downloaded), it is the
  could-not-check case and the installed version runs, saying so.

---

## Exceptions and adjacent rules (`PD-NF4`–`PD-NF8`)

- **Ctrl-C at an update act (`PD-NF4`):** still runs the installed version and says the update was
  interrupted — the user chose the older version at that moment. A Ctrl-C at a cold install still
  ends the launcher.
- **Busy update lock (`PD-NF5`):** an invocation that finds another invocation updating checked
  nothing, so it runs the installed version and says another update is in progress. (By contrast, a
  patched build's lock wait that times out knows the newer candidate it waited for and refuses under
  `PD-NF7`.)
- **Moved declaration (`PD-NF6`):** when a pack's pinned version, `via`, or Node floor changed, yolo
  knows the target without consulting upstream, so a failed reinstall refuses **offline too**. In a
  jail an `agent_updates` hold still runs the installed version; on the host floor a declaration
  move is not an update and is not held.
- **Patched build step failures (`PD-NF7`):** yolo's own build-step failures (build jail failing to
  start, Apple Container concurrency limit, build-lock wait timeout, patch replay error, retained
  build workspace, host git too old) refuse through the patched-build refusal path with their cause
  named (`PF-D91`–`PF-D96` in [`patched-forks.md`](../patched-forks.md)). An unreachable upstream at
  `yolo host` now runs the good build and says it could not check.
- **Ordinary machine preparation (`PD-NF8`):** a check that failed before resolving a newer
  candidate is could-not-check (no separate probe). A resolved newer candidate whose preparation
  failed is recorded; the next launch retries it in front of the program and refuses if it fails
  again. `YOLO_USE_INSTALLED` runs the prepared version without retrying; `--update` stays strict
  and ignores it.

---

## Path inventory

| Path | Behavior |
| :--- | :--- |
| npm launcher, unpinned: `npm view` found newer, `npm install -g` failed | Refuses (exit 75); `YOLO_USE_INSTALLED` runs installed copy |
| npm launcher: `npm view` could not answer | Stamped could-not-check; runs installed copy |
| npm launcher, pinned: declaration moved, install failed | Refuses, offline included (`PD-NF6`); `agent_updates` hold runs installed copy |
| Native launcher: update verb or installer re-run failed/timed out | Post-failure upstream probe (`PD-NF3`): answering refuses; unreachable runs installed copy; undownloadable installer is could-not-check |
| Pre-launch refresh (`pi update --extensions`) failed/timed out | Post-failure probe (`PD-NF3`): answering refuses; unreachable runs installed copy |
| Background (`next-launch`) refresh failed *(retired 2026-12-21 by [`LUP-R1`](../../design/launch-update-preparation.md#LUP-R1), `ff86372d6`, pending build)* | On current trunk only: next launch retries in front of program and refuses if it fails again; path removed under [`LUP-D1`](../../design/launch-update-preparation.md#LUP-D1) |
| Stale yolo-installed MCP server refresh failed or timed out | `npm view` first; newer version that fails refuses agent command; unreachable keeps installed server |
| Update act interrupted by Ctrl-C | Runs installed copy (`PD-NF4`) |
| Another invocation holds update lock | Runs installed copy (`PD-NF5`) |
| Readiness act (cold install) | Installs absent programs only; never meets an older version (`--update` fails loudly) |
| Host floor: newer npm version failed to install | Refuses `yolo host` and `yolo host apply --assert`; `YOLO_USE_INSTALLED` runs installed copy |
| Host floor: moved declaration reinstall failed | Refuses, offline included (`PD-NF6`) |
| Host floor: installer program re-capture failed | Post-failure URL probe (`PD-NF3`): answering refuses; unreachable keeps installed copy |
| Host floor: `npm view` failed | Could-not-check; runs installed copy |
| Host pre-launch refresh failed/timed out | Post-failure probe (`PD-NF3`): answering refuses; unreachable keeps installed copy |
| Ordinary preparation (jail or host): newer candidate failed to prepare | Next launch retries in front of program and refuses if it fails again (`PD-NF8`); `YOLO_USE_INSTALLED` runs prepared copy; unresolved check is could-not-check; `agent_updates` hold runs unchecked |
| Auto-capture failed | Launch continues via ordinary install (serves no older copy) |
| Patched build: newer build or yolo build step failed | Refuses with patched-build hatches ([`OQ-PPX3`](../pi-extensions.md#OQ-PPX3), `PD-NF7`, `PF-D91`–`PF-D96`) |
| Patched build at `yolo host`: upstream fetch failed | Runs good build and says could-not-check (`PD-NF7`, `PF-D95`) |
