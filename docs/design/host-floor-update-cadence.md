---
title: "The host floor checks for updates once per host start, not once an hour"
date: 2026-11-27
status: accepted
tags: [host-floor, updates, program-delivery, host, evergreen]
summary: "The host floor's hourly evergreen poll and its hourly pre-launch refresh go. A top-level `yolo host --` launch checks every program once, in parallel under one short deadline; a launch nested inside another host launch checks nothing (OQ-HF1 B), and an offline start probes upstream first under the 8 s bound before running expensive refresh or capture acts (OQ-HF2 B)."
stage: BUILT
next: "None. Tasks hf1–hf4 are built and verified; see the Decision ledger Built column."
---

# The host floor checks for updates once per host start, not once an hour

**Status:** 2026-12-21 (re-audited against `3de7b39e6`). Tasks `hf1` (`3db2bc261`), `hf2` (`3de7b39e6`), `hf3` (`a50a62557`, with the HF-D12 fix in `d1c50edfe`), and `hf4` (`7e64b6f85`, the obsolete-interval cleanup) are landed on trunk. Verified by `go test -short -count=1` on `./internal/hostfloor ./internal/cli ./internal/prune ./integration` (cli needs `-timeout 800s`; its suite takes about 6 minutes) and `staticcheck` on the same packages, all clean. [OQ-HF1](#OQ-HF1) and [OQ-HF2](#OQ-HF2) were ruled 2026-12-07 ([Decision ledger](#decision-ledger), [Appendix A](#appendix-a-evidence)); [HF-D12](#decision-ledger) (2026-12-21) settles `CheckPhase`'s interaction with `PrepareNPM` and the 2026-12-18 lazy-readiness ruling ([`OQ-JHL1`](jit-host-launches.md#OQ-JHL1)); no timing here is measured.

> **In short.** The owner's rule for launchers is "check once per start; relaunching is how you pick up a new
> version" ([LU-D1](../reference/launcher-update-per-jail-start.md#LU-D1)). The host has no jail start, so its start is the
> top-level `yolo host --` launch: it asks every program once, all at once under one short deadline, and a launch
> nested inside it asks nothing.

**Why it matters.** `yolo host -- claude` right after a release still runs the old version for up to an hour, while a jail
launcher and the pack check already follow the ruling ([LU-D11](../reference/launcher-update-per-jail-start.md#LU-D11)).

**The shape.** A **host start** ([Vocabulary](#vocabulary)) gates one **check phase**; what the phase finds is acted on
under the program's own lock. No clock decides anything.

**Cost.** An offline top-level launch pays the 8 s probe deadline each time instead of once an hour ([OQ-HF2](#OQ-HF2)).

**Start at [The rule](#the-rule).**

**Needs your ruling:** None. [OQ-HF1](#OQ-HF1) and [OQ-HF2](#OQ-HF2) were ruled 2026-12-07 and compacted into the [Decision ledger](#decision-ledger).

**Reads with:** [`launcher-update-per-jail-start.md`](../reference/launcher-update-per-jail-start.md) (the rule this carries to the host),
[`local-pack-clones.md`](../reference/local-pack-clones.md) (the pack check, which owns the sibling branch refresh and the probe-and-deadline
shape reused here), [`host-agent-environment.md`](../reference/host-agent-environment.md#HP-D13) (the floor and the rows this
changes), [`program-delivery.md`](../reference/program-delivery/rulings.md#PD-NF3) (the failure rules).

---

## Goal and non-goals

**Goal.** A user who relaunches an agent at the host after a release runs the new version, and no launch waits long for a
check that finds nothing.

**Non-goals.**

- **The pack branch refresh and the patched-fork upstream check.** [`local-pack-clones.md`](../reference/local-pack-clones.md) owns them; the host launch
  already runs them at every invocation (`refreshHostPacks`, under its 5 s deadline).
- **Pinned programs, `agent_updates` holds, the no-silent-fallback refusals ([PD-NF1](../reference/program-delivery/rulings.md#PD-NF1)) and a fork's
  build.** None is a throttle; all are untouched.
- **The jail's launchers.** Their rule is built; where a question below would change them too, it says so.

## What exists today

| Piece | Today | Evidence |
| :--- | :--- | :--- |
| The poll's gate | `Floor.refresh` skips a program checked less than `DefaultUpdateInterval` (1 h) ago, read from the record's `checked` time | `ensure.go`, `floor.go` |
| Stamp on any outcome | `checked` is written **before** the poll, so a registry that is down is not asked again for an hour; a refused update and a busy capture put the old value back | `refresh`, `failedUpdate` |
| Who reads `checked` | Only that gate (and the install, which sets it to the install time); no verb reports it | `rg` over `internal/` |
| What one launch asks | The readiness act runs source/patched programs first and sets `Floor.HoldRefresh` so a known patch or update refusal starts no optional refresh of other programs (`15eb2abc1`); otherwise it runs `Ensure` for every other program a selected pack declares, one after another; target resolution runs it for the command; the MCP step for the servers' programs | `hostReadinessAct`, `Floor.HoldRefresh`, `resolveHostLaunchTarget`, `ensureMCPPrograms` |
| The poll's cost | One `npm view`, announced by one line per program before it, bounded at 60 s (`DefaultPollTimeout`), run holding the program's lock | `newerThan`, `refresh` |
| The installer recipe | Nothing newer in the capture store: a capture runs once the newest capture is 24 h old (`DefaultCaptureRefreshAge`, [HP-D16](../reference/host-agent-environment.md#HP-D16)) | `recaptureWhenOld` |
| The pre-launch refresh | Due when its stamp is missing or an hour old, or when watched content is unseen; its stamp is `refresh/<bin>.stamp` | `refreshDue`, `PrelaunchRefresh` |
| Who runs the floor's copy | The launcher in `bin/` execs the program and decides nothing; the wrapper a user puts on PATH runs `yolo host -- <bin>` | `launcherScript`, `hostwrap.BodyFor` |

Two consequences drive the design. Deleting the gate alone would make **every launch poll every program one after another,
each up to 60 s, holding each program's lock**. And a **subagent fan-out reaches `yolo host --` only through a wrapper**
that sits ahead of the floor's `bin/` on the agent's PATH; the floor's own launcher never polls. Whether a real agent's PATH
puts a wrapper first is NOT MEASURED.

## Vocabulary

- **Host start** *(coined here)*: a `yolo host --` launch, or a `yolo host apply --assert`, that is not nested in another.
  It is the host's counterpart of a [jail start](../reference/launcher-update-per-jail-start.md#vocabulary).
- **Nested launch** *(coined here)*: a `yolo host --` run by a process that descends from a host start still running
  ([OQ-HF1](#OQ-HF1)).
- **Check phase** *(coined here)*: the one step of a host start in which every evergreen-eligible program is asked
  whether a newer version exists. **Eligible** means installed, not pinned, not a fork's build, allowed by `agent_updates`,
  and inside the floor.
- **Verdict**: a program's answer from the phase: current, a newer version, or could not check (with why).

## The rule

### The start

A host start mints a **start token** and puts it in the child's environment, and only the child's: never the launching
process's own. A `yolo host --` that finds a token whose minting launch is **still running** is nested: it runs no check
phase and no pre-launch refresh beyond [what a changed settings file still asks](#the-pre-launch-refresh), and it passes the same token on.
A token whose minter has gone, an unreadable token and no token all make a start. Every failure to prove nesting
therefore checks, and a surviving token never silences a floor for longer than its launch lives: a terminal multiplexer
started inside an agent and left for weeks does not turn every later launch into a nested one.

| Question | Answer |
| :--- | :--- |
| Where does the marker live? | In the process tree: one environment variable of the child. Nothing on disk |
| Who owns its lifetime? | The minting launch: it exists exactly as long as that process, and nothing needs collecting |
| What can it do? | Suppress a check, which keeps the installed version. It grants nothing, and `agent_updates` and pins are read as before |
| What does `env -i yolo host -- <bin>` (a launcher that scrubs the environment) do? | Starts: it checks |

### The check phase

After the fast local check of source/patched programs (preserving `Floor.HoldRefresh`: if a patch failure is already known to
refuse the launch, the check phase does not start), the launch asks, **concurrently and in one phase**, every eligible program
this launch will actually ensure. Under the owner's 2026-12-18 lazy-readiness ruling ([`OQ-JHL1`](jit-host-launches.md#OQ-JHL1)),
a `yolo host -- <cmd>` start passes only the launched command's own floor program (when bare and not already settled) and its
projected MCP server programs — never unrelated selected packs' floor programs, which sit behind first-use lazy launchers.
`yolo host apply --assert` still passes all `floorPrograms(packs)` because it ensures every floor program. The phase has **one
deadline, `FloorCheckDeadline`, 8 s** (new, a constant, tests inject the context), not 8 s per program. A poll still running at
the deadline is cancelled and reads as could not check. The verdicts are kept for this launch, and the later `Ensure` of that
program uses its verdict and never polls again. If an earlier program's update fails and refuses the launch (PD-NF1),
`Floor.HoldRefresh` still suppresses optional updates of later programs even when they already have a newer verdict.

- **Machine-prepared npm captures (`PrepareNPM`, [`HF-D12`](#decision-ledger)).** `Floor.CheckPhase` **never invokes
  `Floor.PrepareNPM`** and **skips npm programs whose installed record is capture-backed (`Record.Capture != ""` when
  `Floor.PrepareNPM != nil`)**. Production floors always wire `wireFloorOrdinaryCapture` (`internal/cli/programcapturehost.go`)
  into `Floor.PrepareNPM` on every host, and `Floor.refresh` already calls `selectPreparedNPM` with `f.installTimeout()` (600 s)
  before any registry poll. Under [`OQ-PD23`](../reference/program-delivery/rulings.md#OQ-PD23),
  [`PD-NF8`](../reference/program-delivery/rulings.md#PD-NF8), and [`PD-NF1`](../reference/program-delivery/rulings.md#PD-NF1),
  `PrepareNPM` is an admitted-generation decision rather than an 8 s read-only poll: it may trigger compatibility repair
  (`replaceInvalidatedNPM`), print fallback or hatch disclosures (`admittedServes`), or run a foreground retry of a failed newer
  candidate (`hostOrdinaryCheck` / `retriedAdmitted`, rendering `UpdateRefusal`). Calling `PrepareNPM` inside `CheckPhase`
  under `FloorCheckDeadline` and again inside `refresh`'s `selectPreparedNPM` duplicates retries and refusal/disclosure output,
  violates the warm-floor install-timeout bound (`TestAPreparedSelectionOnAWarmFloorIsBoundedByTheInstallTimeout`), and leaks
  `npm view` onto invalidated captures. Conversely, npm programs installed via the bounded host installer (`Record.Capture == ""`,
  covering macOS and Linux hosts without an admitted capture) stay eligible in `CheckPhase` even when `Floor.PrepareNPM != nil`:
  they appear in the single phase progress line ([`HF-D9`](#decision-ledger)) and poll `npm view` concurrently under
  `FloorCheckDeadline` without calling `PrepareNPM`. When `refresh` later runs `selectPreparedNPM`, a newly compatible capture
  supersedes the verdict (`selectedChanged`), while a `nil` selection consumes the stored verdict with no second `npm view`.
- The 8 s is the existing upstream-probe bound ([`UpstreamProbeTimeout`](../reference/program-delivery/rulings.md#PD-NF3)): an `npm view` starts
  Node before it asks the registry, so it gets more than the pack check's 5 s.
- An installer program's check is its offline read of the capture store, so it adds no network wait to the phase.
- `yolo host --update` keeps the 60 s serial poll of the program it names ([`--update`](#--update-the-capture-age-and-what-stays)).

### The act, under the lock

The poll takes **no lock**: it only reads. A program with a newer verdict then takes its lock without waiting, **re-reads its
record under it** (another launch may have installed that version), and installs. A lock another launch holds is today's
`another update is in progress` line, and the installed version runs. Only an install can meet that line now; a poll cannot.

### The failure rule

Nothing is stamped on any outcome, so every row below says only whether the next start asks again.

| Outcome | What runs and what is said | Next start |
| :--- | :--- | :--- |
| Registry did not answer, or the deadline passed | The installed version runs. `yolo host: could not check claude for a newer version (…); running the installed 2.1.0. It asks again at the next start, or now with: yolo host --update -- claude` | Asks again |
| A newer version found, its install fails | PD-NF1's refusal block, exit unchanged | Asks again (there is no stamp to take back) |
| Another launch's install holds the lock | One line; the installed version runs | Asks again |
| `agent_updates` holds the pack, or the version is pinned | Nothing | Nothing |
| The capture is busy (another `yolo capture` of it) | One line; the installed version runs | Asks again |

Today's wording lacks the next step on the first row ([happy-path-principle.md](../reference/happy-path-principle.md)); it gains it.

### The pre-launch refresh

`pi update --extensions` follows the same start rule, so the host and the jail agree ([LU-D8](../reference/launcher-update-per-jail-start.md#LU-D8)).
It is due at a start; it is also due when a watched file holds content no refresh has succeeded with, **at a start only**: a
nested launch never refreshes, so a refresh that fails on new content is retried at the next start and not at every launch, as
[XB-D26](../reference/pi-extension-store-builds.md#XB-D26) rules for the jail. Its `refresh/<bin>.stamp` file has no reader and goes; `<bin>.seen/`
and the lock stay, and a stamp an older yolo left is ignored and never deleted. Its 60 s bound is unchanged: it is an act, not a probe.

### Probe before expensive acts

Before running an expensive act that depends on the network — `pi update --extensions` (60 s bound) or booting a capture jail when a
capture is past its 24 h age — a host start probes the upstream first under the 8 s `UpstreamProbeTimeout` bound ([OQ-HF2](#OQ-HF2)).
When the probe fails, the launch skips the act, prints "could not check", and runs the installed version, so an offline start waits
at most 8 s instead of ~68 s or a capture jail's run. Online starts pay one extra HEAD request. The jail's launchers have the same
shape per jail start, so the matching jail-side change is owed separately in its own doc.

### `--update`, the capture age and what stays

- **`--update` (`ManualUpdate`)** keeps its meaning: it checks now whatever the start, the token, `agent_updates` or the capture
  age says, and still honors pins, provisioner ownership and platform rules. Nothing remains for it to bypass in a throttle.
- **The 24 h capture age stays ([HP-D16](../reference/host-agent-environment.md#HP-D16)).** A capture boots a jail or the sandbox
  account and runs the vendor's installer, which is the expense the owner's "as long as the check is not expensive" excludes, and
  it is not a poll of anything. With the hourly gate gone its age test runs at every start, and it costs one `stat`. The cost is an
  asymmetry with the jail's native launcher, which asks the vendor's update verb at each start; a newer cheap signal for a vendor
  release would close it.
- **`yolo host apply --assert`** is a host start and runs the phase, as it runs `Ensure` today.

### Disclosures

A launch has no quiet mode ([OQ-RO3](../reference/report-tiers.md#why-its-this-way)), but progress may be compressed. The per-program line
before each poll becomes **one line per phase** naming the programs that ask the registry and the deadline (`yolo host:
checking claude, pi for newer versions (at most 8 s)`), and it prints only when such a program is in the phase. A current program
says nothing. A found update prints today's `updating …` and `updated …` lines.

## Open questions

None. [OQ-HF1](#OQ-HF1) and [OQ-HF2](#OQ-HF2) were ruled 2026-12-07 and compacted into the
[Decision ledger](#decision-ledger).

## Test impact

Every row must fail if its production call site is deleted, and none waits on a clock or the network (fake `npm` that logs each call, as `newWorld` does).

| Existing test | Change |
| :--- | :--- |
| `internal/hostfloor/floor_test.go` `TestTheEvergreenRefreshIsThrottledAndFollowsAgentUpdates` | Replaced: two `Ensure`s make two `npm view`s with no clock moved; a pinned program, a frozen pack and a nested launch make none; `ManualUpdate` makes one |
| `internal/hostfloor/prelaunch_test.go` `TestPrelaunchRefreshRunsOnceAnIntervalOnItsOwnStamp` (reads `DefaultUpdateInterval`) | Replaced: a start refreshes, a nested launch does not, changed content refreshes at a start and fails closed until the next; no `pi.stamp` is written |
| `internal/hostfloor/evergreen_test.go` `TestNoRecaptureRunsInsideTheAgeOrTheIntervalOrUnderAHold`, `…WaitsOutTheInterval` | The stamp half is deleted; the age and hold halves stay; the offline test pins probe-first ([OQ-HF2](#OQ-HF2)) |
| `internal/cli/hostfloorwiring_test.go` (3 sites), `hostnofallback_test.go` | Drop `f.UpdateInterval = time.Nanosecond` (the field is deleted); `CaptureRefreshAge` lines stay |
| `integration/hostfloor_test.go` `ageFloorRecordCheck` and its call | Deleted: nothing gates on `checked`, so the pinned-program check no longer needs it to reach the pinned rule |
| `internal/cli/hostreadinessrefuseearly_test.go` | Kept and extended: a known source/patched refusal starts no check phase, and a known update refusal starts no optional update for later programs |
| New, at the call site in `internal/cli` | A host launch's child environment carries a token; a launch started with a live token runs no poll and no refresh; one started with a dead, unreadable or no token does. The token goes into the child's environment only, so the tests that launch repeatedly in one process each remain a start. A dead minter is a helper process the test waits on |

## Decision ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| HF-D1 | **Owner ruling (standing).** The owner, 2026-11-23 ([`launcher-update-per-jail-start.md`](../reference/launcher-update-per-jail-start.md#the-ruling)): *"We drop the hourly throttle entirely… We want the updates when the updates come out as long as the check is not expensive."* And: *"yes, only update at first jail launch. relaunch is how you pick up changes."* The host floor's evergreen poll and pre-launch refresh are the part not yet built ([LU-D11](../reference/launcher-update-per-jail-start.md#LU-D11)) | 2026-11-23 | [What exists today](#what-exists-today) | 3db2bc261 |
| HF-D2 | *Designer decision, reversible (owner may overturn).* `DefaultUpdateInterval`, `Floor.UpdateInterval`, the gate on `checked` and `refreshDue`'s age test are deleted, and no constant replaces them. `checked` stays in record schema 1, written by the install only and read by nothing: no schema bump, and an older yolo that still gates on it only polls more | 2026-11-27 | [The failure rule](#the-failure-rule) | 3db2bc261, 7e64b6f85 |
| HF-D3 | *Designer decision, reversible (owner may overturn).* The poll takes no lock; the act takes it without waiting and re-reads the record under it. The stamp-first rule and its two take-backs are deleted | 2026-11-27 | [The act](#the-act-under-the-lock) | 3db2bc261 |
| HF-D4 | *Designer decision, reversible (owner may overturn).* One concurrent check phase under one 8 s deadline (`FloorCheckDeadline`); a launch's later `Ensure` consumes the verdict. Without it, deleting the gate makes a launch run every poll serially at up to 60 s each | 2026-11-27 | [The check phase](#the-check-phase) | 3db2bc261, a50a62557 |
| HF-D5 | *Designer decision, reversible (owner may overturn).* No outcome is stamped; every failed or deadline-hit check is asked again at the next start, with one line naming `yolo host --update -- <bin>` | 2026-11-27 | [The failure rule](#the-failure-rule) | 3db2bc261 |
| HF-D6 | *Designer decision, reversible (owner may overturn).* The 24 h capture age stays; a capture is not a cheap check, and the owner's rule is conditioned on cheap | 2026-11-27 | [`--update`…](#--update-the-capture-age-and-what-stays) | kept (3db2bc261 left it) |
| HF-D7 | *Designer decision, reversible (owner may overturn).* `--update` bypasses the start rule, `agent_updates` and the capture age, keeps pins, and keeps the 60 s serial bound | 2026-11-27 | [`--update`…](#--update-the-capture-age-and-what-stays) | a50a62557 |
| HF-D8 | *Designer decision, reversible (owner may overturn).* The pre-launch refresh follows the start rule; its stamp file is deleted; a refresh failing on changed content is retried at the next start only | 2026-11-27 | [The pre-launch refresh](#the-pre-launch-refresh) | 3de7b39e6 |
| HF-D9 | *Designer decision, reversible (owner may overturn).* The progress line is one per phase, printed only when a registry poll is in it | 2026-11-27 | [Disclosures](#disclosures) | a50a62557 |
| HF-D10 | *Designer decision, reversible (owner may overturn).* `yolo host apply --assert` is a start; the pack branch refresh stays [`local-pack-clones.md`](../reference/local-pack-clones.md)'s | 2026-11-27 | [`--update`…](#--update-the-capture-age-and-what-stays) | a50a62557 |
| HF-D11 | *Designer decision, reversible (owner may overturn).* Refuse-early (`Floor.HoldRefresh`, `15eb2abc1`) is preserved: source/patched checks run before the concurrent check phase starts, and an update refusal suppresses later programs' optional updates even with a newer verdict | 2026-12-02 | [The check phase](#the-check-phase) | a50a62557 |
| HF-D12 | *Designer decision, reversible (owner may overturn).* `Floor.CheckPhase` never calls `Floor.PrepareNPM` and skips capture-backed npm records (`Record.Capture != ""` when `Floor.PrepareNPM != nil`); native-installed npm records (`Record.Capture == ""`) stay eligible and appear in the `HF-D9` phase progress line even when `PrepareNPM` is wired, polling `npm view` directly under `FloorCheckDeadline`, while `Floor.refresh`'s initial `selectPreparedNPM(..., f.installTimeout())` makes the sole underlying `Floor.PrepareNPM` call per `Ensure` (later `selectPreparedNPM` calls in `newerThan`/`checkVersion` and `installNpm` reuse its cached `preparedNPM` decision, preserving `PD-NF8`/`PD-NF1` retry counts, refusal/disclosure rendering, and `TestAPreparedSelectionOnAWarmFloorIsBoundedByTheInstallTimeout`). Under [`OQ-JHL1`](jit-host-launches.md#OQ-JHL1), a lazy `yolo host -- <cmd>` start passes only `cmd0`'s floor program and its projected MCP server programs to `CheckPhase`, never unrelated selected packs' programs; `yolo host apply --assert` still passes all `floorPrograms(packs)` | 2026-12-21 | [The check phase](#the-check-phase) | d1c50edfe |
| <a id="OQ-HF1"></a>[`OQ-HF1`](#OQ-HF1) | **Owner ruling, Option B:** a launch nested inside another live host launch checks nothing (one check per start via a process-tree start token; fan-out pays once, no file to own; Option A is the fallback) | 2026-12-07 | [The start](#the-start) | no |
| <a id="OQ-HF2"></a>[`OQ-HF2`](#OQ-HF2) | **Owner ruling, Option B:** probe upstream first under the 8 s bound before running an expensive refresh or capture act, so an offline start waits at most 8 s instead of ~68 s and online starts pay one HEAD request; the jail's matching change is a separate doc | 2026-12-07 | [Probe before expensive acts](#probe-before-expensive-acts) | no |

## Appendix A: Evidence

Read at `fd75c97c4` (2026-11-27), re-audited at `d72cde4d7` (2026-12-02) and `355a81b9b` (2026-12-08) in the source; nothing was run.

- The gate, the stamp-first write and its two take-backs: `Floor.refresh` and `failedUpdate` in `internal/hostfloor/ensure.go`.
  `Floor.refresh` also skips flake-pinned Nix closures (`st.Record.Via == NixProvisioner`, `f6d5ea08f`) alongside `InstallKindSource`
  (untouched by this design).
  `checked` is read by `refresh` and set to the install time by the install, and by nothing else in `internal/` (`rg`).
  `internal/tapprograms/fetch.go` (`07ff6c6f5`) defines its own `DefaultUpdateInterval` (1 h, PT-D15, private Homebrew tap fetches),
  independent of `hostfloor.DefaultUpdateInterval` and untouched by this design.
- The refuse-early guard (`15eb2abc1`): `Floor.HoldRefresh` in `internal/hostfloor/floor.go`, checked at the top of `Floor.refresh`
  in `internal/hostfloor/ensure.go`, and wired in `hostReadinessAct` (`internal/cli/hostreadiness.go`) after ordering
  `InstallKindSource` programs ahead of npm/native programs.
- The constants: `DefaultPollTimeout` (60 s), `DefaultUpdateInterval` (1 h), `DefaultCaptureRefreshAge` (24 h) in
  `internal/hostfloor/floor.go`; `UpstreamProbeTimeout` (8 s) in `internal/hostfloor/nofallback.go`; `PackCheckDeadline` (5 s) in
  `internal/packsrc/refresh.go`.
- The calls one launch makes: `hostReadinessAct` (serial loop, source/patched first, skips the command's own program),
  `resolveHostLaunchTarget`, `ensureMCPPrograms` (skips what the act settled), and the pack refresh `refreshHostPacks` at the top
  of `hostExec` (`internal/cli/host.go`); `yolo host apply --assert` calls `floor.Ensure` in `internal/cli/hostfloor.go`.
- The refresh's gate and stamp: `refreshDue`, `touchRefreshStamp`, `refreshStampPath` in `internal/hostfloor/prelaunch.go`; the content
  rule `contentUnseen` bypasses the stamp, so a failing refresh on changed content is due at every launch today.
- The floor launcher execs the program and decides nothing (`launcherScript`); the wrapper execs `yolo host -- <bin>` (`hostwrap.BodyFor`).
- `refresh` also calls `selectPreparedNPM` with the install timeout **before** the hourly gate; it already runs at every launch and this design does not move it.
- Process-start-time readers already exist on both supported host platforms: `internal/prune/procstart_linux.go` (reads `/proc/<pid>/stat`
  and `btime`) and `internal/prune/procstart_darwin.go` (reads `kern.proc.uid` via `unix.SysctlKinfoProcSlice` and `P_starttime`).
- NOT MEASURED: any launch's duration; `npm view` and `pi update --extensions` online and offline; whether an agent's PATH puts the
  wrapper ahead of the floor's `bin/`.
