---
title: "Programs update at the first invocation of a jail start, not once an hour"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: a364a8c74
covers:
  - internal/entrypoint/jailstart.go
  - internal/entrypoint/bootsteps.go
  - internal/entrypoint/shims.go
  - internal/entrypoint/prelaunchrefresh.go
  - internal/entrypoint/serverrefresh.go
  - internal/entrypoint/updatebound.go
  - internal/entrypoint/jailstart_test.go
  - internal/entrypoint/npmlauncherjailstart_test.go
  - internal/entrypoint/nativelauncherjailstart_test.go
  - internal/entrypoint/prelaunchrefreshstart_test.go
  - internal/entrypoint/pnpmthrottle_test.go
  - internal/entrypoint/serverrefresh_test.go
  - integration/installmechanism_test.go
  - integration/macosusernpm_test.go
tags: [launchers, updates, program-delivery, macos-user, evergreen]
summary: "How every in-jail launcher checks an unpinned program once per jail start at its first invocation, using the boot's jail-start record and an O_EXCL check marker, and how relaunching the jail picks up a newer version."
---

# Programs update at the first invocation of a jail start, not once an hour

**Status:** Verified 2026-12-03 against `a364a8c74`. Graduated from
`docs/design/launcher-update-per-jail-start.md`. Linux podman behavior is covered by unit tests and
`integration/installmechanism_test.go`; macOS witnesses are **unverified** and tracked in
[Unverified on macOS](#unverified-on-macos). The host floor's counterpart cadence is designed
separately in [`host-floor-update-cadence.md`](../design/host-floor-update-cadence.md)
([LU-D11](#LU-D11)).

Every in-jail launcher drops the old hourly `UPDATE_INTERVAL` throttle. An unpinned program is
checked **once per jail start, at its first invocation**; relaunching the jail (or running
`yolo pack update`) is how a user picks up a newer version. The boot writes one fresh **jail-start
record**; a launcher checks when it has not yet claimed a **check marker** under that record.

A jail left running for a week checks each program once. Scoping the marker to the jail start also
removes the old cross-workspace scope bug where a machine-wide stamp in `~/.cache` silenced another
workspace's per-workspace install prefix.

**Reads with:**
[`program-delivery.md`](../design/program-delivery.md#35-the-second-axis-who-the-dependency-serves-amendment-2026-09-03)
(the evergreen ruling and the refusal rules this keeps),
[`pi-extension-store-builds.md`](../design/pi-extension-store-builds.md#XB-D14) (the refresh's
stamp scope), [`pi-extensions.md`](pi-extensions.md#17-the-pre-launch-refresh) (the refresh's
tiers), [`program-readiness.md`](program-readiness.md) (readiness vs. currency),
[`happy-path-principle.md`](happy-path-principle.md) (every stop names the next step),
[`host-floor-update-cadence.md`](../design/host-floor-update-cadence.md) (the same rule at the
host, where there is no jail start).

| Part | Lives in |
| :--- | :--- |
| Jail-start record writer and paths | `internal/entrypoint/jailstart.go` |
| Boot step `write_jail_start` (`notSessionPass`) | `internal/entrypoint/bootsteps.go` |
| `O_EXCL` check claim, `lockShellFns`, npm / native / pnpm templates | `internal/entrypoint/shims.go` |
| Shared update-bound failure line (`_yolo_failed_act`) | `internal/entrypoint/updatebound.go` |
| Pre-launch refresh per-start marker (`<bin>.stamp.<id>`) | `internal/entrypoint/prelaunchrefresh.go` |
| MCP server refresh per-start marker (`servers/<package>.<id>`) | `internal/entrypoint/serverrefresh.go` |
| Unit tests (record, npm, native, refresh, pnpm, servers) | `internal/entrypoint/*jailstart_test.go`, `prelaunchrefreshstart_test.go`, `pnpmthrottle_test.go`, `serverrefresh_test.go` |
| Integration tests | `integration/installmechanism_test.go`, `integration/macosusernpm_test.go` |

---

## Non-goals

- No change to `agent_updates` holds, to pinned programs (they compare their declaration offline
  and are untouched), to the no-silent-fallback refusals, or to any bound (`UPDATE_TIMEOUT`,
  `UPDATE_GRACE`, `PROBE_TIMEOUT`, `STALE_LOCK`, `REFRESH_HEARTBEAT`, `ServerRefreshTimeout`).
- No eager check at boot: updating every program on every start is the shape
  [`OQ-PD12a`](../design/program-delivery.md#decision-ledger) deleted.
- Host-side checks are out of scope here: pack branch refresh and the patched fork's upstream check
  belong to [`local-pack-clones.md`](local-pack-clones.md), and the host floor's
  evergreen poll and pre-launch refresh belong to
  [`host-floor-update-cadence.md`](../design/host-floor-update-cadence.md) ([LU-D11](#LU-D11)).

## The ruling

The owner, 2026-11-23: *"I'm thinking we skip the hour. We drop the hourly throttle entirely. There
doesn't seem to be a good reason for it. It's not like these things update 100 times a day. We want
the updates when the updates come out as long as the check is not expensive."* On the offline case:
*"What's the point of launching a jail without good internet? … just because it should be able to
run without network doesn't mean that it has to always."* On the shape proposed for it: *"yes, only
update at first jail launch. relaunch is how you pick up changes."*

An update check is not cheap on every invocation. A launcher runs for every agent start, including
every subagent (a `pi` fan-out starts it dozens of times), and an npm check is a node start plus a
registry round trip before the `exec`. Hence the shape: once per jail start.

## Vocabulary

- **Jail start** *(coined here)*: one run of the boot table by the jail's own boot — a container's
  main process booting, or one macos-user bootstrap. Not an attach: an exec into a running
  container runs the table again as a session pass, and the boot table marks `write_jail_start`
  with `notSessionPass`. On macos-user a session is a jail start, since that backend has no attach.
- **Jail-start record** *(coined here)*: the file `~/.local/state/yolo/jail-start`, holding one
  random hex id the boot step writes atomically via temp file + rename, so a reader sees either the
  old id or the new one.
- **Check marker** *(coined here)*: an empty file `<bin>.<id>` under
  `~/.local/state/yolo/launch-checks/` (a program's check), `<store>/.yolo-refresh/<bin>.stamp.<id>`
  (its pre-launch refresh), or `~/.local/state/yolo/launch-checks/servers/<package>.<id>` (an MCP
  server's refresh). Its existence means this jail start has had that check, or a check is in
  flight. Not a timestamp: no decision reads a clock.

## How it works

### The jail-start record

The boot step `write_jail_start` (`internal/entrypoint/bootsteps.go`, `jailstart.go`) runs in both
container and macos-user boots, placed after `darwin_home_layout` and ahead of every generator and
program install, with `noMark: true` and `notSessionPass`. It generates 16 random bytes (32 hex
chars + newline) and atomically renames the temp file into `~/.local/state/yolo/jail-start`.

Launchers read the id with `$(<file)`, a bash builtin that works under `env -i` and in macOS
`/bin/bash` 3.2, so no environment variable carries it.

The last writer wins by design: two macos-user sessions sharing one home share the later start's
id; the earlier session's launchers adopt it, so a start costs at most one extra check per program
and two sessions cannot make each other re-check in a loop.

The boot is the **only** writer. A failed write at boot is non-fatal (the boot warns with the
relaunch step and continues). A launcher that finds no record (an older boot, a failed write)
checks nothing, runs the installed version, and prints its disclosure naming the relaunch step.

### The check, as a claim

After the `agent_updates` gate and the pinned and probe branches, a launcher decides whether a
check is due in one atomic step: it **claims** `<bin>.<id>` under
`~/.local/state/yolo/launch-checks/` using `set -o noclobber` (`O_CREAT|O_EXCL` in the kernel). The
creator checks. Every other invocation sees the file already exists, skips the check, and `exec`s
the installed version at once, so a subagent fan-out pays for one check without needing a lock.

A winner that ends without a verdict **releases** the marker (`_release_check`), so the next
invocation of the same start can check. A verdict keeps it:

| Outcome of the claimed check | Marker | What the launcher says next |
| :--- | :--- | :--- |
| Already current, or updated | kept | `is already current` / `Updating a → b` |
| Registry did not answer, or check timed out | **kept** ([LU-D2](#LU-D2): no retry until the next start) | runs the installed version; line ends with the next step |
| Newer version found and its install failed | **released** ([LU-D10](#LU-D10)) | refusal, exit 75 ([`PD-NF1`](../design/program-delivery.md#PD-NF1)) |
| `YOLO_USE_INSTALLED` covers the program | kept | existing line; choice lasts this start |
| Install lock held by another jail | released | `another update is in progress — running the installed version` ([`PD-NF5`](../design/program-delivery.md#PD-NF5)) |
| Ctrl-C at the act | kept | existing line ([`PD-NF4`](../design/program-delivery.md#PD-NF4)) |
| Launcher ended by `SIGTERM` or `SIGHUP` mid-act | released, by the shield's cleanup | none |
| Launcher killed by `SIGKILL` mid-act | kept (accepted: no code runs) | none; a relaunch or `yolo pack update` checks |

A cold install (nothing installed) is not a check: it installs, and on success records this start's
marker (`_record_cold_install_check`), because it just installed the latest. Install-only runs and
version probes never claim.

**Garbage collection.** The claimer deletes `<bin>.*` markers belonging to other ids whose mtime is
older than 7 days (`CHECK_GARBAGE=604800`). That is garbage collection only and decides nothing.

### How each consumer uses the record

| Consumer | Rule |
| :--- | :--- |
| npm launcher (`_update_due`) | Claims `~/.local/state/yolo/launch-checks/<bin>.<id>` with `noclobber`. |
| native launcher (`_update_due`) | Same claim; its update verb or installer re-run is the act. |
| pnpm launcher | A failed install writes `<bin>.failed.<id>` and is retried at the next start; the failure line names both the relaunch and the `rm -f` that retries now. |
| source (fork) launcher | Has no program update (`UPDATE_INTERVAL` deleted); runs the pre-launch refresh rule only. |
| pre-launch refresh (`_refresh_due`) | Due when watched content is unseen (`DueOnChange`), or when `<store>/.yolo-refresh/<bin>.stamp.<id>` does not exist. Keeps its lock and marker-at-the-end model; markers carry `<id>` so two homes sharing a store never overwrite one record. |
| failed-refresh marker | `<key>.failed.<id>`: due again at the next start; a success removes all `<key>.failed*` markers. |
| MCP server refresh (`serverRefreshDue`) | `~/.local/state/yolo/launch-checks/servers/<package>.<id>`, kept on every outcome except a refusal (and not written on a busy lock); `ServerRefreshInterval` deleted. |
| `UPDATE_TIMEOUT`, `UPDATE_GRACE`, `PROBE_TIMEOUT`, `STALE_LOCK`, `REFRESH_HEARTBEAT`, `ServerRefreshTimeout` | Unchanged: all are bounds or lock liveness, not throttles. |
| host `DefaultUpdateInterval`, `BranchRefreshInterval`, patch check | Unchanged here ([LU-D11](#LU-D11)). |

Existing legacy `*.stamp` files and `~/.cache/yolo-agent-stamps` are ignored and never deleted
([LU-D9](#LU-D9)).

### Exclusive locks (`O_EXCL`, not `mkdir`)

The install-prefix lock (both shell templates and the Go server refresh) and the pre-launch refresh
lock previously used `mkdir` as a mutex. A 2026-11-14 CI recording on ubuntu-26.04 showed uutils
coreutils' `mkdir` succeeding on a racing create, so two launchers from different jails sharing a
prefix could both install into it.

Every launcher lock is now an `O_EXCL` file claimed by the shell itself
(`( set -o noclobber; printf '%s\n' "$2" > "$1" )`, `lockShellFns` in `internal/entrypoint/shims.go`),
involving no coreutils binary, so exclusivity holds across GNU, uutils, busybox and bash 3.2. It
writes the owner token in the same open, checks it on release, and reaps stale locks via a second
`O_EXCL` claim (`<lock>.reap.<token>.<mtime>`) so two waiters never both remove-then-create. A
directory lock left by an earlier version is treated as busy while young and removed via `rmdir`
once stale.

## Disclosures

Every stop names the next step ([`happy-path-principle.md`](happy-path-principle.md)):

- **Could not ask / timed out (npm, native, `_yolo_failed_act`, MCP servers):** runs the installed
  version and ends with:
  `It asks again the next time this jail starts (yolo stop on the host, then launch), or now with: yolo pack update.`
- **No jail-start record (npm, native, MCP servers):**
  `<bin>: this jail has no start record, so it checked nothing for updates — running the installed <version>. Relaunch the jail (yolo stop on the host, then launch) to write it.`
- **Boot failed to write the record:**
  `yolo: could not write the jail-start record (<err>): programs will not check for updates in this jail. Relaunch the jail (yolo stop on the host, then launch) to write it.`
- **pnpm failed install:** names `Relaunching the jail (yolo stop on the host, then launch) retries it.`
  alongside the `rm -f` line that retries immediately.
- **Skipped check (already claimed for this start):** prints nothing.

## Unverified on macOS

Linux podman behavior is covered by unit tests and `integration/installmechanism_test.go`. These
macOS claims have not been observed on a Mac and wait on the owner's Mac:

- **macos-user concurrent sessions:** two macos-user sessions sharing one home share the later
  start's id and incur at most one extra check per program.
- **`/bin/bash` 3.2 `noclobber`:** `set -o noclobber` opens with `O_CREAT|O_EXCL` under macOS
  `/bin/bash` 3.2.
- **Apple Container shared host directories:** the `O_EXCL` install-prefix lock holds across shared
  host directories under Apple Container.

The Mac-waiting group of
[the roadmap](../plans/roadmap.md#waiting-on-a-mac-ci-a-rootless-host-or-an-outside-account) tracks
these witnesses.

## Current values

Verified at `a364a8c74`.

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Jail-start record path | `~/.local/state/yolo/jail-start` | `entrypoint.JailStartRel` (`jailstart.go`) |
| Program check markers directory | `~/.local/state/yolo/launch-checks/` | `entrypoint.LaunchChecksDirRel` (`jailstart.go`) |
| Record format | 16 random bytes as 32 lowercase hex chars + `\n` | `writeJailStart` (`jailstart.go`) |
| Program check marker garbage age | 604800 s (7 days) | `CHECK_GARBAGE` (`shims.go`) |
| MCP server marker path | `~/.local/state/yolo/launch-checks/servers/<package>.<id>` | `serverMarks` (`serverrefresh.go`) |
| MCP server marker garbage age | 7 days (`7*24*time.Hour`) | `serverMarks.keep` (`serverrefresh.go`) |
| Pre-launch refresh marker | `<store>/.yolo-refresh/<bin>.stamp.<id>` | `prelaunchRefreshShellFn` (`prelaunchrefresh.go`) |
| Failed refresh marker | `<store>/.yolo-refresh/<bin>.seen/<key>.failed.<id>` | `prelaunchRefreshShellFn` (`prelaunchrefresh.go`) |
| pnpm failed-install marker | `<stamp-dir>/<bin>.failed.<id>` | `shims.go` |

<a id="decision-ledger"></a>

## Why it's this way

Rulings a maintainer reading only the text above might undo. The ids are cited from code comments
and sibling docs.

| ID | Ruling / Decision | Date |
| :--- | :--- | :--- |
| <a id="LU-D1"></a>LU-D1 | **Owner ruling.** The hourly throttle is dropped entirely; an unpinned program is checked once per jail start, at its first invocation, and relaunching is how a user picks up changes (quotes in [The ruling](#the-ruling)). Supersedes the "at most once per `UPDATE_INTERVAL`" clause of [`OQ-PD12`](../design/program-delivery.md#decision-ledger), the hourly stamp of [`XB-D14`](../design/pi-extension-store-builds.md#XB-D14)'s scope sentence, and [`XB-D26`](../design/pi-extension-store-builds.md#XB-D26)'s "older than `UPDATE_INTERVAL`". | 2026-11-23 |
| <a id="LU-D2"></a>LU-D2 | **Owner ruling.** A failed or timed-out check runs the installed version and does not retry until the next start. | 2026-11-23 |
| <a id="LU-D3"></a>LU-D3 | *Implementation decision, reversible.* A jail start is one run of the jail's own boot, never an attach; its observable is a record the boot step writes whole. | 2026-11-23 |
| <a id="LU-D4"></a>LU-D4 | *Implementation decision, reversible.* The record is a file read with `$(<file)`, not an environment variable, so it survives `env -i`. | 2026-11-23 |
| <a id="LU-D5"></a>LU-D5 | *Implementation decision, reversible.* The marker is created by an `O_EXCL` claim (`noclobber`) before the check; no new `mkdir` mutex. | 2026-11-23 |
| <a id="LU-D6"></a>LU-D6 | *Implementation decision, reversible.* Absent record: check nothing and say so; the boot is the only writer. | 2026-11-23 |
| <a id="LU-D7"></a>LU-D7 | *Implementation decision, reversible.* The pnpm failed-install retry follows the same per-start rule. | 2026-11-23 |
| <a id="LU-D8"></a>LU-D8 | *Implementation decision, reversible.* The refresh keeps its lock and end-of-act marker; its markers are per id. | 2026-11-23 |
| <a id="LU-D9"></a>LU-D9 | *Implementation decision, reversible.* Old stamps are ignored, never deleted. | 2026-11-23 |
| <a id="LU-D10"></a>LU-D10 | *Coordinator decision.* A refused install (exit 75) releases the marker, so the next invocation retries. | 2026-11-23 |
| <a id="LU-D11"></a>LU-D11 | *Coordinator decision.* This change covers the in-jail launchers only; pack refresh and the patch check belong to [`local-pack-clones.md`](local-pack-clones.md), and the host floor's poll belongs to [`host-floor-update-cadence.md`](../design/host-floor-update-cadence.md), under the same ruling. | 2026-11-23 |
