---
title: "The host floor checks for updates once per host start, not once an hour"
status: accepted
stage: CURRENT
verified: 2026-12-22
verified_commit: 60e0b85dc
covers:
  - internal/paths/paths.go
  - internal/hostfloor/floor.go
  - internal/hostfloor/ensure.go
  - internal/hostfloor/prelaunch.go
  - internal/hostfloor/nofallback.go
  - internal/cli/hoststarttoken.go
  - internal/cli/hoststarttoken_linux.go
  - internal/cli/hoststarttoken_darwin.go
  - internal/cli/hoststarttoken_other.go
  - internal/cli/host.go
  - internal/cli/hostreadiness.go
  - internal/cli/hostfloor.go
  - internal/hostfloor/floor_test.go
  - internal/hostfloor/prelaunch_test.go
  - internal/hostfloor/evergreen_test.go
  - internal/hostfloor/nofallback_test.go
  - internal/hostfloor/refreshnotice_test.go
  - internal/cli/hoststarttoken_test.go
  - internal/cli/hostreadinessrefuseearly_test.go
  - internal/cli/hostprelaunchrefresh_test.go
  - integration/hostfloor_test.go
tags: [host-floor, updates, program-delivery, host, evergreen]
summary: "How yolo host checks eligible host-floor programs and pre-launch refreshes once per top-level host start using a process-tree start token (YOLO_HOST_START_TOKEN), one concurrent 8 s check phase, lock-free polls with lock re-read, and 8 s probe-first offline guards."
---

# The host floor checks for updates once per host start, not once an hour

**Status:** Verified 2026-12-22 against `60e0b85dc`. Graduated from
`docs/design/host-floor-update-cadence.md` and `docs/design/host-floor-update-cadence-plan.md`
(both deleted; built across `3db2bc261`, `3de7b39e6`, `a50a62557`, `d1c50edfe`, `76e68fbe7`,
`b02b1ef5f`, `7e64b6f85`, and `75f38b5a5`). MEASURED: unit and hermetic CLI tests on Linux pin the
concurrent check phase, `PrepareNPM` capture-backed skip and native-installed eligibility
([`HF-D12`](#HF-D12)), lock-free poll and lock re-read ([`HF-D3`](#HF-D3)), refuse-early
`HoldRefresh` ([`HF-D11`](#HF-D11)), probe-first offline guards for pre-launch refresh and stale
capture recapture ([`OQ-HF2`](#OQ-HF2)), clock-free pre-launch refresh ([`HF-D8`](#HF-D8)), and
live/dead/reused-PID/malformed `YOLO_HOST_START_TOKEN` nesting through `hostExec`
([`OQ-HF1`](#OQ-HF1)). UNMEASURED: live macOS `kern.proc.pid` start-token execution and online or
offline wall-clock launch durations ([Unverified on macOS](#unverified-on-macos)).

> **In short.** The owner's rule for launchers is "check once per start; relaunching is how you
> pick up a new version" ([`LU-D1`](launcher-update-per-jail-start.md#LU-D1)). The host has no
> jail start, so its start is a top-level `yolo host --` launch (or `yolo host apply --assert`): it
> checks every eligible program in scope once, concurrently under one 8 s deadline, probes upstream
> under 8 s before expensive refresh or capture acts, and suppresses checks in launches nested
> inside a still-running host start.

| Part | Lives in |
| :--- | :--- |
| Process-tree start token env var (`YOLO_HOST_START_TOKEN`) | [`internal/paths/paths.go`](../../internal/paths/paths.go) (`HostStartTokenEnv`) |
| Token minting, parsing, live check, copy-on-write injection | [`internal/cli/hoststarttoken.go`](../../internal/cli/hoststarttoken.go), `hoststarttoken_{linux,darwin,other}.go` |
| Lazy launch check scope, nesting, refuse-early `HoldRefresh` | [`internal/cli/hostreadiness.go`](../../internal/cli/hostreadiness.go) (`hostReadinessActMode`, `hostCheckScope`, `hostLaunchNested`) |
| Child environment token forwarding and `yolo host apply --assert` check phase | [`internal/cli/hostfloor.go`](../../internal/cli/hostfloor.go) (`childEnviron`, `applyHostFloor`), [`internal/cli/host.go`](../../internal/cli/host.go) (`hostLaunch`, `hostLaunchCredentialsOnly`) |
| Floor constants, `Nested`, `HoldRefresh`, schema 1 `Record` | [`internal/hostfloor/floor.go`](../../internal/hostfloor/floor.go) (`FloorCheckDeadline`, `DefaultPollTimeout`, `DefaultCaptureRefreshAge`) |
| Concurrent check phase, lock-free poll, lock re-read, probe-first capture | [`internal/hostfloor/ensure.go`](../../internal/hostfloor/ensure.go) (`Floor.CheckPhase`, `Floor.refresh`, `Floor.recaptureWhenOld`) |
| Clock-free pre-launch refresh and probe-first refresh guard | [`internal/hostfloor/prelaunch.go`](../../internal/hostfloor/prelaunch.go) (`Floor.PrelaunchRefresh`, `Floor.PrelaunchRefreshManual`) |
| Upstream 8 s HEAD probe (`UpstreamProbeTimeout`) | [`internal/hostfloor/nofallback.go`](../../internal/hostfloor/nofallback.go) (`probeUnderBound`, `firstUnreachable`, `refreshUpstream`) |
| Unit, CLI, and integration tests | [`internal/hostfloor/floor_test.go`](../../internal/hostfloor/floor_test.go), `prelaunch_test.go`, `evergreen_test.go`, `nofallback_test.go`, `refreshnotice_test.go`, [`internal/cli/hoststarttoken_test.go`](../../internal/cli/hoststarttoken_test.go), `hostreadinessrefuseearly_test.go`, `hostprelaunchrefresh_test.go`, [`integration/hostfloor_test.go`](../../integration/hostfloor_test.go) |

**Reads with:** [`launcher-update-per-jail-start.md`](launcher-update-per-jail-start.md) (the
in-jail counterpart this carries to the host, [`LU-D11`](launcher-update-per-jail-start.md#LU-D11)),
[`host-agent-environment.md`](host-agent-environment.md#the-host-agent-floor) (the host floor
architecture and the `HP-D13`/`HP-D16`/`HP-D19` rows this amends),
[`local-pack-clones.md`](local-pack-clones.md) (the pack branch refresh and patched-fork upstream
check), [`program-delivery/rulings.md`](program-delivery/rulings.md#PD-NF1) (no-silent-fallback
refusal and `UpstreamProbeTimeout` rules),
[`pi-extension-store-builds.md`](pi-extension-store-builds.md#XB-D26) (watched-content refresh
failure rule), [`happy-path-principle.md`](happy-path-principle.md) (every stop names the next
step), [`report-tiers.md`](report-tiers.md#why-its-this-way) (no quiet launch mode), and
[`jit-host-launches.md`](../design/jit-host-launches.md#OQ-JHL1) (lazy host launch scope).

---

## Non-goals

- **Pack branch refresh and patched-fork upstream checks.**
  [`local-pack-clones.md`](local-pack-clones.md) owns them; host launches run `refreshHostPacks`
  under its 5 s `PackCheckDeadline` at every invocation.
- **Independent throttles, pins, and refusals.** Pinned npm declarations, `agent_updates` holds,
  `PD-NF1` refusals ([`program-delivery/rulings.md`](program-delivery/rulings.md#PD-NF1)),
  source/fork builds (`InstallKindSource`), flake-pinned Nix closures (`NixProvisioner`), and the
  private Homebrew tap's independent hourly `tapprograms.DefaultUpdateInterval`
  ([`private-tap-programs.md`](private-tap-programs.md#PT-D15)) are untouched.
- **In-jail launchers.** [`launcher-update-per-jail-start.md`](launcher-update-per-jail-start.md)
  owns them. Carrying [`OQ-HF2`](#OQ-HF2)'s probe-first guard to in-jail launchers is tracked
  separately.

## Vocabulary

- **Host start** *(coined here)*: a `yolo host --` launch, or a `yolo host apply --assert`, that is
  not nested in another live host start. It is the host's counterpart of a
  [jail start](launcher-update-per-jail-start.md#vocabulary).
- **Nested launch** *(coined here)*: a `yolo host --` run by a process whose environment carries a
  start token minted by a host start that is still alive with the same start time
  ([`OQ-HF1`](#OQ-HF1)).
- **Check phase** *(coined here)*: the single step of a host start in which every
  evergreen-eligible program in scope is checked concurrently for a newer version. **Eligible**
  means provisioned inside the floor, not pending or newer-schema, not `InstallKindSource` or
  `NixProvisioner`, not pinned, allowed by `agent_updates`, and (for npm when `PrepareNPM` is
  wired) not capture-backed ([`HF-D12`](#HF-D12)).
- **Verdict** *(coined here)*: one program's result stored by the check phase for the current
  launch: current, a newer version string, or an error (`could not check`).

---

## How it works

<a id="the-start"></a>

### The host start and start token

A top-level host start mints a process-tree start token (`<pid>:<start-unix-nanos>`, e.g.
`4242:1700000000123456789`) in `YOLO_HOST_START_TOKEN` (`paths.HostStartTokenEnv`) and injects it
into the **child environment slice only** via `withHostStartToken` inside
`hostComposition.childEnviron` (covering both `hostLaunch` and `hostLaunchCredentialsOnly`, and
skipped when `config.InJail()` is true). The launching process never calls `os.Setenv`, so repeated
in-process launches in tests each remain a fresh start.

When a later `yolo host --` starts, `hostLaunchNested(update)` inspects `os.Environ()` (taking the
last `YOLO_HOST_START_TOKEN=` entry if repeated):

- **Live token (same PID and exact start time):** the launch is **nested** (`Floor.Nested = true`).
  It runs no check phase and no automatic pre-launch refresh, and forwards the inherited token
  unchanged into its own child environment.
- **Missing, malformed, dead PID, reused PID (different start time), or unreadable start time:**
  fails open to a **host start** and mints a fresh token for `os.Getpid()` (or omits the token if
  this process's own start time cannot be read).
- **Platform process-start readers:** Linux (`hoststarttoken_linux.go`) reads `/proc/<pid>/stat`
  field 22 and `/proc/stat` `btime` (`linuxStartUserHZ = 100`); macOS (`hoststarttoken_darwin.go`)
  queries `kern.proc.pid` (`P_starttime`); other platforms (`hoststarttoken_other.go`) always fail
  open.

Because the token lives in the child's environment and is bound to the minting launch's live PID and
start time, nothing is written to disk, nothing needs garbage collection, a terminal multiplexer
started inside an agent and kept open past the agent's exit does not silence later launches, and
`env -i yolo host -- <bin>` starts fresh and checks.

### The check phase

After `hostReadinessActMode` runs fast local checks for source/patched programs — preserving
refuse-early (`Floor.HoldRefresh`, [`HF-D11`](#HF-D11)) so a known patch or update refusal never
starts a network check phase — the launch calls `Floor.CheckPhase(ctx, programs)` once:

- **Launch scope (`yolo host -- <cmd>`):** under the lazy-readiness ruling
  ([`OQ-JHL1`](../design/jit-host-launches.md#OQ-JHL1), [`HF-D12`](#HF-D12)), `hostCheckScope`
  passes only the launched bare command's own floor program (when not already settled by the act)
  plus its projected MCP server floor programs (`hostMCPPacks` / `packload.HeldMCPServers`), never
  unrelated selected packs' floor programs (which install on first use behind `<state>/bin/lazy/`).
- **Apply scope (`yolo host apply --assert`):** `applyHostFloor` (when `write == true`) passes all
  `floorPrograms(packs)` ([`HF-D10`](#HF-D10)).
- **Concurrency and deadline:** all eligible programs run concurrently in goroutines under one
  shared `FloorCheckDeadline` (8 s, matching `UpstreamProbeTimeout`; a tighter caller context
  deadline wins), never 8 s per program. A poll still running at the deadline is cancelled and
  records a `could not check` verdict.
- **Verdict consumption:** `CheckPhase` stores verdicts in `f.checkVerdicts[bin]`. The launch's
  later `Ensure` / `refresh` deletes and consumes its verdict once so no program is polled twice.
  If an earlier program's update fails and sets `Floor.HoldRefresh`, later programs skip optional
  updates even when they already hold a newer verdict ([`HF-D11`](#HF-D11)).
- **Machine-prepared npm captures (`PrepareNPM`, [`HF-D12`](#HF-D12)):** `Floor.CheckPhase` never
  calls `Floor.PrepareNPM` and skips npm programs whose installed record is capture-backed
  (`Record.Capture != ""` when `Floor.PrepareNPM != nil`). `Floor.refresh` invokes
  `selectPreparedNPM(..., f.installTimeout())` (600 s) once per `Ensure` and reuses that cached
  selection, preserving compatibility repair (`replaceInvalidatedNPM`), single disclosure/refusal
  rendering (`PD-NF8` / `PD-NF1`), and warm-floor timeout bounds. Native-installed npm records
  (`Record.Capture == ""`) stay eligible in `CheckPhase` even when `Floor.PrepareNPM != nil`: they
  appear in the single phase progress line ([`HF-D9`](#HF-D9)) and poll `npm view` directly under
  `FloorCheckDeadline`; if `refresh` later selects a newly compatible capture (`selectedChanged`),
  that selection supersedes the stored verdict.
- **Installer programs:** an installer program's phase check is an offline read of the capture
  store (`ResolveCapture`), adding no network wait to the phase.

### The act, under the lock

Version polling holds **no lock**. Only when a program has a newer verdict (or needs a manual
update or stale native recapture) does `Floor.refresh` acquire `locks/<bin>.lock` without waiting
(`acquire(..., false, nil)`). Under the lock it re-reads `Status(p)`, rejects a newer-schema
record, and skips installation if another launch already installed that version
(`rec.Version == newer`). Only an active install — never a poll — can contend on the program lock.

### The failure rule

No hourly interval or check-outcome stamp exists (`DefaultUpdateInterval`, `Floor.UpdateInterval`,
the `rec.Checked` gate, and the stamp-first write / take-backs were deleted by [`HF-D2`](#HF-D2)
and [`HF-D3`](#HF-D3)). `Record.Checked` remains in record schema 1, set to `rec.Installed` on
install and read by nothing, avoiding a schema bump.

| Outcome | What runs and what is said | Next host start |
| :--- | :--- | :--- |
| Registry did not answer, or `FloorCheckDeadline` passed | Runs installed version: `yolo host: <bin>: could not check for a newer version (<err>); running the installed <ver>. It asks again at the next start, or now with: yolo host --update -- <bin>` | Asks again |
| Newer version found, install fails | `PD-NF1` refusal block (`YOLO_USE_INSTALLED=<bin>` hatch), exit non-zero | Asks again |
| Another launch's install holds the program lock | `yolo host: <bin>: another update is in progress; running the installed <ver>` | Asks again |
| `agent_updates` holds the pack, or version is pinned | Nothing checked or printed | Nothing |
| Another `yolo capture <bin>` holds the capture lock | `yolo host: <bin>: another \`yolo capture <bin>\` is in progress; running the installed <ver>` | Asks again |

### The pre-launch refresh

Declared pre-launch refreshes (such as `pi update --extensions`) follow the same host-start rule
([`HF-D8`](#HF-D8)), bringing the host into alignment with the jail launcher's per-start rule
([`LU-D8`](launcher-update-per-jail-start.md#LU-D8)):

- Runs at every top-level host start when `agent_updates` allows the pack; skipped completely when
  `Floor.Nested` is true.
- Watched-content tracking (`refresh/<bin>.seen/<32-hex>`) and `refresh/<bin>.lock` remain: when
  watched content is unseen and another refresh holds the lock, a host start waits up to
  `PollTimeout` (60 s) and skips if the holder already refreshed that content key. A refresh that
  fails on unseen content does not record the key, so the next host start retries it — never nested
  launches ([`XB-D26`](pi-extension-store-builds.md#XB-D26)).
- `refresh/<bin>.stamp` is neither read, written, nor deleted; any stamp left by an older yolo is
  ignored.
- Its execution bound remains `DefaultPollTimeout` (60 s) plus `RefreshKillAfter` (5 s) because the
  refresh is an update act, not a probe.

### Probe before expensive acts

Before running an expensive network-dependent act automatically (`!manual`), a host start probes
the upstream with one HTTP `HEAD` request bounded by `UpstreamProbeTimeout` (8 s, where connection
errors, timeouts, and 5xx responses count as unreachable; any other HTTP status counts as
reachable, [`OQ-HF2`](#OQ-HF2)):

- **Pre-launch refresh (`prelaunchRefresh`):** probes `refreshUpstream(env)` (`npm_config_registry`,
  then `NPM_CONFIG_REGISTRY`, else `https://registry.npmjs.org/`). If unreachable, skips the
  command, prints the could-not-check line, leaves watched content unrecorded, and returns
  `RefreshUnchecked`. If the act runs and fails, a post-failure probe distinguishes a dropped
  network from a genuine `PD-NF1` refusal.
- **Stale installer recapture (`recaptureWhenOld`):** when the store holds nothing newer and the
  newest capture receipt log (or install time) is at least `DefaultCaptureRefreshAge` (24 h) old,
  probes `UpdateProbeURL` and `InstallerURL` via `probeUnderBound` before booting a capture jail or
  host Landlock capture. If unreachable, skips the capture, prints the could-not-check line, and
  runs the installed version.

Offline host starts therefore wait at most 8 s instead of ~68 s or a full capture-jail run, at the
cost of one `HEAD` request on online starts.

<a id="--update-the-capture-age-and-what-stays"></a>

### `--update`, the capture age, and `yolo host apply --assert`

- **`--update` / `-u` (`ManualUpdate`, [`HF-D7`](#HF-D7)):** bypasses `Nested` (`hostLaunchNested`
  returns `false`), `agent_updates`, `CheckPhase`, the pre-act offline probe, and the 24 h capture
  age. It still honors pinned versions, provisioner ownership, and platform rules, and keeps the
  serial 60 s `DefaultPollTimeout` bound.
- **24 h installer capture age (`DefaultCaptureRefreshAge`, [`HP-D16`](host-agent-environment.md#HP-D16),
  [`HF-D6`](#HF-D6)):** retained because booting a capture jail or sandbox-account installer is an
  expensive act, not a cheap version check. With the hourly gate gone, the age check runs at every
  host start at the cost of one `stat`.
- **`yolo host apply --assert` ([`HF-D10`](#HF-D10)):** treated as a host start and runs one
  `Floor.CheckPhase` across all `floorPrograms(packs)` before ensuring each entry.

---

## Disclosures

A launch has no quiet mode ([`report-tiers.md`](report-tiers.md#why-its-this-way)), and progress is
compressed to one line per phase (`Floor.Prefix` is `"yolo host: "`):

- **Phase progress line ([`HF-D9`](#HF-D9)):** printed once before concurrent polls, only when at
  least one native-installed npm poll is in the phase:
  `yolo host: checking <bin1>, <bin2> for newer versions (at most 8 s)`. Current programs print
  nothing.
- **Found update:** `yolo host: updating <bin> <old> → <new> for yolo host` and
  `yolo host: updated <bin> to <new>`.
- **Could not check (npm poll / phase deadline):**
  `yolo host: <bin>: could not check for a newer version (<err>); running the installed <ver>. It asks again at the next start, or now with: yolo host --update -- <bin>`.
- **Could not check (pre-launch refresh pre-probe):**
  `yolo host: <bin>: could not check for newer add-ons: <url> is unreachable (<why>) — running what is installed`.
- **Could not check (stale capture pre-probe):**
  `yolo host: <bin>: could not check for a newer release: <url> is unreachable (<why>); running the installed <ver>`.

---

## Unverified on macOS

Linux behavior is pinned by unit tests in `internal/hostfloor` and hermetic `hostExec` tests in
`internal/cli/hoststarttoken_test.go`. The following remain unverified on macOS hardware:

- **Darwin `kern.proc.pid` start token (`hoststarttoken_darwin.go`):** live `P_starttime` lookup,
  nested-launch suppression, and PID-reuse fail-open through a real macOS `yolo host --` launch.
- **Wall-clock timings:** real online and offline launch durations for `npm view`,
  `pi update --extensions`, and stale native recapture (neither Linux nor macOS timings have been
  measured).

---

## Current values

Verified at `60e0b85dc`.

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Start-token environment variable | `YOLO_HOST_START_TOKEN` (`<pid>:<start-unix-nanos>`) | `paths.HostStartTokenEnv` ([`internal/paths/paths.go`](../../internal/paths/paths.go)), `hostStartTokenFormat` ([`internal/cli/hoststarttoken.go`](../../internal/cli/hoststarttoken.go)) |
| Concurrent check-phase bound | `8s` | `hostfloor.FloorCheckDeadline` ([`internal/hostfloor/floor.go`](../../internal/hostfloor/floor.go)) |
| Pre-act upstream HEAD probe bound | `8s` | `hostfloor.UpstreamProbeTimeout` ([`internal/hostfloor/nofallback.go`](../../internal/hostfloor/nofallback.go)) |
| Serial poll / pre-launch refresh act bound | `60s` | `hostfloor.DefaultPollTimeout` ([`internal/hostfloor/floor.go`](../../internal/hostfloor/floor.go)) |
| Pre-launch refresh SIGTERM-to-SIGKILL grace | `5s` | `hostfloor.RefreshKillAfter` ([`internal/hostfloor/prelaunch.go`](../../internal/hostfloor/prelaunch.go)) |
| Install / `PrepareNPM` bound | `600s` | `hostfloor.DefaultInstallTimeout` ([`internal/hostfloor/floor.go`](../../internal/hostfloor/floor.go)) |
| Installer recapture age | `24h` | `hostfloor.DefaultCaptureRefreshAge` ([`internal/hostfloor/floor.go`](../../internal/hostfloor/floor.go)) |
| Default npm refresh probe registry | `https://registry.npmjs.org/` | `defaultNpmRegistry` ([`internal/hostfloor/nofallback.go`](../../internal/hostfloor/nofallback.go)) |
| Linux `/proc/<pid>/stat` tick rate | `100` Hz | `linuxStartUserHZ` ([`internal/cli/hoststarttoken_linux.go`](../../internal/cli/hoststarttoken_linux.go)) |
| Floor record schema | `1` (`Record.Checked` retained, written on install only) | `recordSchema` ([`internal/hostfloor/floor.go`](../../internal/hostfloor/floor.go)) |
| Pre-launch refresh state | `refresh/<bin>.lock`, `refresh/<bin>.seen/<32-hex>` (no `.stamp`) | [`internal/hostfloor/prelaunch.go`](../../internal/hostfloor/prelaunch.go) |

---

<a id="decision-ledger"></a>

## Why it's this way

Rulings and decisions a maintainer reading only the behavior above might otherwise undo. All IDs
are preserved from the graduated design for code comments and sibling references.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="HF-D1"></a>HF-D1 | **Owner ruling (standing).** The owner, 2026-11-23 ([`launcher-update-per-jail-start.md`](launcher-update-per-jail-start.md#the-ruling)): *"We drop the hourly throttle entirely… We want the updates when the updates come out as long as the check is not expensive."* And: *"yes, only update at first jail launch. relaunch is how you pick up changes."* Carries [`LU-D11`](launcher-update-per-jail-start.md#LU-D11) to the host floor's evergreen poll and pre-launch refresh. | 2026-11-23 | [How it works](#how-it-works) | `3db2bc261` |
| <a id="HF-D2"></a>HF-D2 | *Designer decision, reversible (owner may overturn).* `DefaultUpdateInterval`, `Floor.UpdateInterval`, the gate on `Record.Checked`, and `refreshDue`'s age test are deleted with no replacement constant. `Record.Checked` remains in record schema 1, written on install only and read by nothing, avoiding a schema bump while older yolo generations only poll more. | 2026-11-27 | [The failure rule](#the-failure-rule) | `3db2bc261`, `b02b1ef5f`, `7e64b6f85`, `75f38b5a5` |
| <a id="HF-D3"></a>HF-D3 | *Designer decision, reversible (owner may overturn).* Polls take no lock; acting on a newer version takes `locks/<bin>.lock` non-blocking and re-reads the record under it. The stamp-first write and both take-backs are deleted. | 2026-11-27 | [The act, under the lock](#the-act-under-the-lock) | `3db2bc261` |
| <a id="HF-D4"></a>HF-D4 | *Designer decision, reversible (owner may overturn).* One concurrent `Floor.CheckPhase` under a single 8 s `FloorCheckDeadline`; later `Ensure` calls consume the stored verdict so dropping the hourly gate does not serialize 60 s polls. | 2026-11-27 | [The check phase](#the-check-phase) | `3db2bc261`, `a50a62557` |
| <a id="HF-D5"></a>HF-D5 | *Designer decision, reversible (owner may overturn).* No outcome is stamped; every failed or deadline-hit check asks again at the next host start, with a line naming `yolo host --update -- <bin>`. | 2026-11-27 | [The failure rule](#the-failure-rule) | `3db2bc261` |
| <a id="HF-D6"></a>HF-D6 | *Designer decision, reversible (owner may overturn).* Retain `DefaultCaptureRefreshAge` (24 h, [`HP-D16`](host-agent-environment.md#HP-D16)); a vendor-installer capture is not a cheap check, and the owner's rule is conditioned on cheap checks. | 2026-11-27 | [`--update`, the capture age, and `yolo host apply --assert`](#--update-the-capture-age-and-what-stays) | kept (`3db2bc261`) |
| <a id="HF-D7"></a>HF-D7 | *Designer decision, reversible (owner may overturn).* `--update` (`ManualUpdate`) bypasses nesting, `agent_updates`, the check phase, pre-act probes, and the 24 h capture age, keeps pins/provisioner/platform rules, and keeps the 60 s serial `DefaultPollTimeout`. | 2026-11-27 | [`--update`, the capture age, and `yolo host apply --assert`](#--update-the-capture-age-and-what-stays) | `a50a62557` |
| <a id="HF-D8"></a>HF-D8 | *Designer decision, reversible (owner may overturn).* Pre-launch refresh follows the host-start rule; `refresh/<bin>.stamp` is neither read, written, nor deleted; a refresh failing on unseen watched content retries at the next host start only. | 2026-11-27 | [The pre-launch refresh](#the-pre-launch-refresh) | `3de7b39e6` |
| <a id="HF-D9"></a>HF-D9 | *Designer decision, reversible (owner may overturn).* Print one phase progress line naming the npm bins and 8 s bound, only when at least one native-installed npm registry poll is in the phase. | 2026-11-27 | [Disclosures](#disclosures) | `a50a62557`, `d1c50edfe` |
| <a id="HF-D10"></a>HF-D10 | *Designer decision, reversible (owner may overturn).* `yolo host apply --assert` is a host start running `CheckPhase` across all `floorPrograms(packs)`; pack branch refresh remains [`local-pack-clones.md`](local-pack-clones.md)'s. | 2026-11-27 | [`--update`, the capture age, and `yolo host apply --assert`](#--update-the-capture-age-and-what-stays) | `a50a62557` |
| <a id="HF-D11"></a>HF-D11 | *Designer decision, reversible (owner may overturn).* Refuse-early (`Floor.HoldRefresh`) is preserved: source/patched checks run before `CheckPhase`, and an update refusal suppresses optional updates of later programs even with a newer verdict. | 2026-12-02 | [The check phase](#the-check-phase) | `a50a62557` |
| <a id="HF-D12"></a>HF-D12 | *Designer decision, reversible (owner may overturn).* `Floor.CheckPhase` never calls `Floor.PrepareNPM` and skips capture-backed npm records (`Record.Capture != ""` when `PrepareNPM != nil`); native-installed npm records (`Record.Capture == ""`) stay eligible and appear in the [`HF-D9`](#HF-D9) progress line, polling `npm view` directly under `FloorCheckDeadline`, while `Floor.refresh`'s initial `selectPreparedNPM(..., f.installTimeout())` makes the sole underlying `PrepareNPM` call per `Ensure`. Under [`OQ-JHL1`](../design/jit-host-launches.md#OQ-JHL1), a lazy `yolo host -- <cmd>` start passes only `cmd0`'s unsettled floor program and its projected MCP server programs to `CheckPhase`; `yolo host apply --assert` still passes all `floorPrograms(packs)`. | 2026-12-21 | [The check phase](#the-check-phase) | `d1c50edfe`, `76e68fbe7` |
| <a id="OQ-HF1"></a>[`OQ-HF1`](#OQ-HF1) | **Owner ruling, Option B:** a launch nested inside another live host launch checks nothing (one check per start via the process-tree `YOLO_HOST_START_TOKEN` environment token bound to live PID + start time; fan-out pays once, no disk state to collect; Option A is the rejected fallback). | 2026-12-07 | [The host start and start token](#the-host-start-and-start-token) | `a50a62557` |
| <a id="OQ-HF2"></a>[`OQ-HF2`](#OQ-HF2) | **Owner ruling, Option B:** probe upstream first with an 8 s `HEAD` (`UpstreamProbeTimeout`) before running an expensive automatic pre-launch refresh or stale installer capture, capping offline starts at 8 s instead of ~68 s or a capture-jail run at the cost of one `HEAD` request online; the jail launchers' matching change is a separate doc. | 2026-12-07 | [Probe before expensive acts](#probe-before-expensive-acts) | `3de7b39e6` |
