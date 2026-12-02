---
title: "The instrument stops at the boundary"
date: 2026-12-02
status: accepted
stage: BUILT
next: "Graduate to docs/reference/ once DB-D1..DB-D6 are owner-reviewed and exercised in a real container / macos-user launch"
tags: [diagnostics, observability, entrypoint, boundary, logging, launch]
summary: "yolo's observability facility is mature and entirely host-side. The one dial that calls itself a diagnostics gate, --verbose, had no vocabulary past the host↔jail boundary at all — two of its jail-side call sites read a variable P5 guarantees never arrives. So every failure whose answer lives inside the container was diagnosed by hypothesis instead of measurement. The built fix is a jail-side diagnostic tier writing to boot.log, a bounded always-on boot snapshot at every give-up led by a listener inventory read from /proc (DB-D2), a supervisor-owned yolo-jaild.log for post-boot lifecycle facts and waitTimeout/openLog reporting (DB-D5), a boolean YOLO_JAIL_DIAG=1 dial translated from typed --verbose (DB-D1, DB-D3), moving healthy re-entry port-forward notices to e.note (DB-D6), and an enumerated call-site give-up gate (DB-D4). All six open questions (OQ-DB1–OQ-DB6) are settled and built as designer decisions (DB-D1–DB-D6, reversible by the owner)."
---

# The instrument stops at the boundary

**Status:** BUILT, 2026-12-02 (originally 2026-09-19). Every open question is settled and built as
a designer decision reversible by the owner ([DB-D1](#DB-D1)–[DB-D6](#DB-D6)). All five steps of
[§8](#8-what-i-would-build-in-order) plus the ruling-free byte-retention fragment
([§4.6](#46-retention-and-size-decided)) are **built**: step 2 (`internal/listeners`, `cf91ab33`),
step 1 (the port-forward skip naming what holds a port, `68562ded`, with its healthy-re-entry line
now moved to `e.note` under [DB-D6](#DB-D6)), step 3 (`internal/entrypoint/bootsnapshot.go`,
[DB-D2](#DB-D2)), step 4 (`yolo-jaild.log` in `internal/supervisor/supervisor.go`, `runtime.go`'s
supervisor notices moved to `e.note` with dead `VerboseEnv` removed, and the enumerated call-site
give-up gate in `internal/cli/run/giveupgate_test.go` + `internal/supervisor/supervisorlog_test.go`,
[DB-D4](#DB-D4), [DB-D5](#DB-D5)), and step 5 (`paths.JailDiagEnv` = `YOLO_JAIL_DIAG` translated
from typed `--verbose` in `assemble.go` and `run.go`'s macos-user arm, recorded in `bootLogFacts`,
and wired to `noteSelectionClears`, [DB-D1](#DB-D1), [DB-D3](#DB-D3)). The one-line defect
[§3.1](#31-one-of-the-six-is-not-this-designs-problem) set aside was fixed 2026-10-01: the jail
boot's drop notice names the dropped table and where each kind of entry is declared, instead of
`mcp_servers` for every table.

> **In short.** The problem is not log volume. yolo's observability facility is careful,
> principled — and it stops at the container wall, so the measurements that settle a
> jail-side failure are exactly the ones no sink carries. More host-side verbosity would
> not have shortened a single one of today's six investigations.

**Why it matters.** Four wrong hypotheses went into the `127.0.0.1:8214` collision because
the decisive fact — *which process in that jail holds the port* — is recorded nowhere, and
the container is gone at the refusal. The host answer actively misled: `ss -ltnp` was empty,
the host end being a UNIX socket.

**The shape.** A **jail diagnostic tier** *(coined here)* — `boot.log` through the log-only
channel that already exists for boot-time facts, and one supervisor-owned sink
(`yolo-jaild.log`, [DB-D5](#DB-D5)) for post-boot lifecycle facts, because `boot.log` is closed at
handover; a bounded, always-on **boot snapshot** *(coined here)* at every give-up ([DB-D2](#DB-D2)),
led by a listener inventory read from `/proc`; a boolean `YOLO_JAIL_DIAG=1` dial translated from a
typed `--verbose` ([DB-D1](#DB-D1), [DB-D3](#DB-D3)); and an enumerated call-site gate for the
give-up shape ([DB-D4](#DB-D4)).

**Cost.** One boolean dial (`YOLO_JAIL_DIAG=1`) crossing the boundary, which `perf-logging.md`'s
P5 makes a deliberate act. Nothing added to a healthy launch's terminal ([DB-D6](#DB-D6) moves step
1's healthy-re-entry line off it). One new supervisor-owned sink (`yolo-jaild.log`, 8 MiB bounded
total), because a give-up on a daemon's own sink cannot be reported to it ([DB-D5](#DB-D5)).

**Start at [§3](#3-the-failures-are-the-specification)** — the six failures and the one
measurement each needed. [§4](#4-the-proposal) falls out of that table and nothing else.

**Needs your ruling:** **None.** Every question is settled in the
[Decision Ledger](#decision-ledger); [DB-D1](#DB-D1)–[DB-D6](#DB-D6) are designer decisions from
2026-12-02 that the owner may overturn.

**Reads with:** [`perf-logging.md`](../reference/perf-logging.md) (the host half this extends;
P5 forbids the obvious shortcut), [`report-tiers.md`](../reference/report-tiers.md) ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way),
the ruling this must not dent), [`wire-bridge.md`](../reference/wire-bridge.md#what-can-hold-the-listen-port-before-the-bridge-does)
(where the motivating investigation graduated; its [`OQ-PC2`](../reference/wire-bridge.md#oq-pc2) owns *disclosure*, a different question from
*recording*), [`loopback-tls-reachability.md`](../reference/loopback-tls-reachability.md) (the
witness whose failure is this design's trigger).

---

## 1. Goal, and non-goals

**Goal.** Make a jail-side failure diagnosable from the artifacts one failed launch leaves
behind, without a second launch and without a live container.

### Non-goals — what this does not license

- **Not a level system for the launch terminal.** Nothing here adds, removes or gates a
  line the launch prints. [§5](#5-why-this-is-compatible-with-the-no-quiet-mode-ruling) is
  the argument, and it is load-bearing rather than defensive.
- **Not a tracer, and not a metrics system.** No spans with children, no attributes, no
  propagation, no counters. [`perf-logging.md`](../reference/perf-logging.md)'s
  *What this does not do* already rules that and this inherits it whole.
- **Not a remote sink.** Everything lands in files a human can `cat`, in directories that
  already exist.
- **Not forwarding `YOLO_VERBOSE`.** That is the obvious move and P5 forbids it, for a
  stated reason: a second host↔jail spelling of one variable is a deploy-skew bug, and the
  two halves of yolo deploy on different cadences ([§2.3](#23-the-one-dial-that-crosses-and-the-one-that-does-not)).
- **Not a fix for any of the six failures.** Each has or will have its own owner. This
  designs the instrument that would have found them.

## 2. What exists today, precisely

### 2.1 The host half is mature

`internal/perf` plus the run pipeline give the host process spans, marks, records, an
incremental file sink, a slow-span notice, and a Window A attribution for the stretch no
yolo code is present for. Since 2026-09-24 Window A is split into podman's teardown and the
`podman run` client's exit, and the client that outlives its container is sampled from `/proc`
(`internal/lingerprobe`); free-form lines like those samples reach `host-perf.log` as a `Note`
event that stays out of the `--timing` table. Two gates separate **recording** from **reporting**, and the rule
for classifying the next opt-in is written down: an explicit per-invocation flag prints, a
persistent setting records silently. Read
[`perf-logging.md`](../reference/perf-logging.md); this doc changes none of it.

### 2.2 The jail half is one always-on log and a two-line gated vocabulary

The jail side is not uninstrumented. It has a good sink and almost no writers for the part
of it that matters.

- **`boot.log`** is a tee installed on `e.Stderr` itself, so every warning the boot path
  emits is persisted in `<workspace>/.yolo/logs/` — on the bind mount, which is the whole point:
  it survives a boot that refused, when there is no container left to read anything from
  (`internal/entrypoint/bootlog.go`). It rotates one generation aside as `boot.log.prev`,
  because the natural reaction to a broken jail is to launch it again, and that would
  otherwise overwrite the only evidence. (For hold-main jails, subsequent session passes write
  `boot.session.log` / `boot.session.log.prev` so `boot.log` stays the main process's alone.)
- **`Env.LogOnly`, reached through `e.note`,** is a second channel into the same file that
  does *not* reach the terminal. Its docstring states the exact problem this doc
  generalises: *"silence is ambiguous exactly where it is most expensive… 'ran and was
  silent' then reads identically to 'never ran'"* (`internal/entrypoint/env.go`).
- **The gated jail vocabulary is two call sites**, both in
  `internal/entrypoint/runtime.go` (lines 250 and 398): the supervisor-reuse notice and the
  per-service-ready notice. Both are about **daemon lifecycle**, not about timing, and both
  are gated on `YOLO_JAIL_TIMING` (plus the dead `VerboseEnv` conjunct).

`e.note` has grown beyond its original four callers (now used across catalog, session capture,
caller auth, egress, durable report, I/O priority, git identity, pack boot checks, model
references, pack surfaces, reconcile, reachability, requires, selection clears, and runtime),
but `e.warn` still heavily outnumbers it, and the two `runtime.go` supervisor notices remain
gated on `YOLO_JAIL_TIMING` rather than always-on in `boot.log`.

### 2.3 The one dial that crosses, and the one that does not

| Dial | Set by | Reaches the jail? | What it does there |
| :--- | :--- | :--- | :--- |
| `YOLO_JAIL_TIMING` | the launcher, as an explicit `-e` pair on the container argv, under the **reporting** gate | **yes** | three `date +%s%N` deltas in generated bash, a re-print of `~/.yolo-perf.log`, and the two `runtime.go` notices |
| `YOLO_VERBOSE` | `--verbose`/`-v` at the front door, via `os.Setenv` | **no** | nothing |

`YOLO_VERBOSE` does not reach the jail on any backend, and this is by ruling rather than by
oversight — P5: *"read by the launcher and deliberately not forwarded… so a grep for one can
never match the other and forwarding can never look intended."* Verified three ways at
`e42092127`: the container env is a closed list of explicit `-e` pairs in
`internal/cli/run/assemble.go` and `YOLO_VERBOSE` is not among them; no code path passes
`--env-host`; and `macos-user` crosses into its sandbox through
`sudo --user=… /usr/bin/env -i …`, a scrubbed environment whose baked list contains no
verbosity variable (the host-side `internal/macosuser/orchestrator.go:1341` reads
`paths.VerboseEnv` only for its own host seatbelt disclosure, never forwarding it).

> [!WARNING]
> **Two jail-side conditions read `paths.VerboseEnv`, and that conjunct is dead.**
> `internal/entrypoint/runtime.go` gates both its notices on
> `VerboseEnv != "" || YOLO_JAIL_TIMING != ""`. The first disjunct can never be true in a
> jail. The lines still work — the second disjunct is live — so nothing fails, no test
> touches `VerboseEnv` anywhere in `internal/entrypoint`, and the code reads as though the
> host flag reaches the jail. It does not. This is what a boundary with no vocabulary of its
> own looks like from the inside: an author reached for the host's spelling because there
> was no jail one to reach for.

`internal/cli/verbose.go`'s header still calls itself *"the future gate for launcher
diagnostics, wired in v1 to the same timing-span surface `--timing` drives"*. That
reservation was **spent on 2026-09-12**: [`OQ-RO2`](../reference/report-tiers.md#why-its-this-way) made `--verbose` the detail gate for
`yolo host apply`'s report (`reportVerbose`, `internal/cli/hostapplydetail.go`), and
[`perf-logging.md`](../reference/perf-logging.md) records the spending in its own
*What this does not do*. So `--verbose` is not a placeholder. It has three host-side
meanings — the timing report, `yolo stop`'s table, and the `host apply` detail view — and
**zero jail-side meaning**, which is a narrower and more actionable statement than
"placeholder".

### 2.4 The sinks, and who owns each

**Fifteen diagnostic file families, and no index except the `diagnosing-the-jail`
skill.** Re-inventoried for the byte-cap fragment: receipts have both Go and generated-shell
writers, and launch-owned host services add a file family absent from the earlier inventory.

| Sink | Writer | Gate | Bound | Survives a refused boot |
| :--- | :--- | :--- | :--- | :---: |
| `<ws>/.yolo/logs/boot.log` | `entrypoint.attachBootLog` (tee on `e.Stderr`, + `e.LogOnly`); hold-main sessions write `boot.session.log`, macos-user writes `boot-perf.log` | always-on | **1 generation** (`boot.log.prev`) | **yes** |
| `<ws>/.yolo/logs/launch.log` | `run.teeLog` | always-on | newest `perf.MaxRuns` launches (trimmed to one fewer at open, then appended) | yes (host-side) |
| `<ws>/.yolo/logs/host-perf.log` | `hostPerfFileSink` → `paths.OpenWorkspaceLogFile` → `perf.FileSinkTo` | recording gate | newest `perf.MaxRuns` = 50 runs | yes (host-side) |
| `<ws>/.yolo/logs/housekeeping.log` | `run.housekeepingNote` | when a slot fires | `logcap`: byte trim at each note, one archive | yes (host-side) |
| `<ws>/.yolo/logs/startup.log` | generated `provision.Script` through the shipped Go append/tee helper | always-on | active reset each run; byte trim at helper writes, one archive | only if provisioning was reached |
| `<ws>/.yolo/receipts.jsonl` | `entrypoint.AppendReceiptLine` (returns its error) and generated `_yolo_receipt` | captures and installers | byte trim at Go and generated-shell append, one archive | yes |
| `~/.yolo-perf.log` | `entrypoint`'s `perfLog.dump` | always-on | newest `perf.MaxRuns` runs via `TrimRunsInOpenFile` | via the home overlay |
| `~/.yolo-socat.log` | `entrypoint.startContainerPortForwarding`, fd inherited by every forked `socat` | port forwards configured | `logcap`: byte trim at spawn, one archive | via the home overlay |
| `~/.yolo-shared-creds.log` | `entrypoint.logSharedHook` | a `shared_credentials` hook | `logcap`: byte trim at each decision, one archive | via the home overlay |
| `~/.local/state/yolo-jail-daemons/<name>.log` | `internal/supervisor` (`openLog`, `child.logf`) | always-on per daemon | **5 MB × 2** generations | via the home overlay |
| `~/.local/state/yolo-jail-daemons/yolo-jaild.log` ([DB-D5](#DB-D5)) | `internal/supervisor` (supervisor-only, mutex-serialized) | always-on per supervisor | `logcap`: **4 MiB + 1 archive = 8 MiB** | via the home overlay |
| `<state>/logs/host-service-<name>.log` | `run` loophole runtime (child's stdout+stderr) | per spawned host service | `logcap`: byte trim at spawn/reuse, one archive | host-side |
| `<state>/logs/<cname>-socat.log` | `run.network` — open error **discarded** | `forward_host_ports` | `logcap`: byte trim at spawn, one archive | host-side |
| `<state>/logs/launch-service-<service>.log` | `launchservice.Running.spawn` (host child stdout+stderr) | per launch-owned service | `logcap`: byte trim at spawn, one archive | host-side |
| `<state>/logs/crossings.log` | `internal/crossaudit` | always-on per crossing | **4 MiB + 1 archive = 8 MiB, ever** | host-side |
| `<state>/logs/cgroup-delegate-audit.log` | `internal/cgd.Append` | on a delegate request | `logcap`: byte trim at append, one archive | host-side |

Four facts follow, and each shapes [§4](#4-the-proposal):

1. **`boot.log` is the only sink designed for the refused-boot case**, and the only one whose
   retention is expressed in *boots* rather than in *runs* — which is the unit a diagnostic
   reader actually has ("did it work last time?").
2. **The generated writers share Go retention:** `_yolo_receipt` and provisioning's
   header, streaming output and failure marker call a hidden helper in the shipped `yolo`
   binary. Workspace Go receipts use the same trim-and-append lock. Both active and archive
   opens are confined beneath `.yolo` and never follow file links. Startup resets the active
   file each run, so an old failure marker cannot make a healthy run look failed; the archive
   stays outside the failure reader's input. Housekeeping, jail socat, shared-credentials,
   cgroup audit and host service logs also use `logcap`, and entrypoint perf shares
   `perf.TrimRunsInOpenFile`. The archive holds at most `MaxBytes` (4 MiB); the active file
   can exceed that cap by what is written after the last trim. This is retention at
   open/append, **not a hard total or per-launch byte ceiling**.
3. **Sink failure reporting differs by writer:** host perf and cgroup audit warn;
   Go receipts return their error, while shell receipts remain best-effort and silent.
   Provisioning's helper reports write failures but keeps streaming setup output to stderr.
   The setup's own status, not the helper's, controls refusal and the failure marker.
4. **`startup.log` is the exception to the invariant the workspace-side sinks rest on.**
   `launch.log`'s own header states the rule — the `.yolo` directory is inside the live
   workspace bind, so *"a jail can write the host's record. Nothing reads this file back to
   make a decision, which is what keeps that a disclosure rather than a trust hole."*
   `startup.log` **is** read back to make a decision: `jailcontent.ReadProvisioningFailed`
   greps it from the host side to decide whether to print the provisioning-failure banner.
   Noted rather than fixed here; it bounds what any new sink may be used for
   ([§4.2](#42-the-boot-snapshot-and-what-it-captures)).

A fifth, smaller fact: a reader who does not already know this table cannot find the daemon
logs. The one line that names them (`"  Daemon diagnostics: …"`) prints only on a launch that
waits for readiness. (Since 2026-10-05 not even then: the path rides the readiness wait's progress
line once it runs past two seconds, and its refusal, [WB-D20](../reference/wire-bridge.md#wb-d20).)

## 3. The failures are the specification

Six real investigations from 2026-09-19. Each row is an acceptance test: the design is
right if the middle column would have been in an artifact before the second hypothesis was
formed.

| Failure | The measurement that settles it | Where it belongs |
| :--- | :--- | :--- |
| **`127.0.0.1:8214` held before the bridge binds it.** Four hypotheses; the cause was a provider-table aliasing that let a pack's jail-loopback address into the user-provider table, so the in-jail `socat` took the port before the supervisor started | **the jail's own listener table, with owning PIDs and argv**, at the moment the bind failed. `ss -ltnp` on the host was empty because the host end is a UNIX socket | the boot snapshot, at readiness failure. **Half built 2026-09-19**: the skipped forward and the wire-bridge bind failure now name the holder from `internal/listeners`; the snapshot is not built |
| **A ~10 s silent gap at teardown**, between the agent's goodbye and yolo's last two lines | a span or mark covering the gap — the host half already has the shape (a dangling `start` is the answer to "who is doing it"); what is missing is a span over that stretch | host `host-perf.log`; owned elsewhere — see [§7](#7-risks) R3. **Instrumented 2026-09-24** (`f491d192`): the gap is Window A, now split into podman's teardown and the `podman run` client lingering after its container is removed, with the lingering client sampled — see [`perf-logging.md`](../reference/perf-logging.md#window-a-attribution) |
| **`dropComputedTables` blamed for the wrong remedy.** Dropping a user's `enabledPlugins` or `env` entry prints *"add under `mcp_servers` to keep it"* | the dropped key's own name in the remedy. The message is a `Fprintf` with the table name in the subject and `mcp_servers` hardcoded in the predicate | not a diagnostic-tier problem at all — a one-line defect, [§3.1](#31-one-of-the-six-is-not-this-designs-problem). Both examples went stale 2026-09-25: `enabledPlugins` is no longer written, and `env` is not declared in full (`CO13`), so neither reaches the message now. **Fixed 2026-10-01**: the remedy names the dropped table and each kind's config table, so a pack's non-MCP table is no longer told `mcp_servers` alone ([§3.1](#31-one-of-the-six-is-not-this-designs-problem)) |
| **`supervisor.waitTimeout` abandons live goroutines** after 10 s and reports nothing, leaking a process that can hold a port — which is how the 8214 port came to be held | *that the deadline fired*, and which children had not settled. ⚠ **It was examined and deliberately left unfixed**, and the reason is this design's central constraint rather than an oversight: the only channel available is the per-daemon log that may itself be the wedged thing ([§4.1.1](#411-the-sink-may-not-be-the-resource-under-diagnosis-and-it-must-outlive-the-boot)) | a supervisor-owned sink independent of any service (`yolo-jaild.log`, [DB-D5](#DB-D5)) |
| **The Apple Container stale-image loop** (three compounding faults) | which image identity the launch resolved, which it found loaded, and why it did not replace it — each as a recorded fact rather than an inference from a retry | host-side; `launch.log` already carries the disclosures, so this is a *coverage* gap in what the image path states, not a tier gap |
| **A darwin-only `unlinkat …: bad file descriptor`** surfacing in an unrelated test. Cause: `os.NewFile` arms a finalizer unconditionally, so every daemon spawn minted a second owner of an inherited fd and a GC closed it. Fixed in `16ef96cb`/`281acc5a`; the `terminate`/`start` publish race found alongside it was a real but separate bug (`13ecc5da`), **not** this failure's cause | that a process held a descriptor it did not own. ⚠ **The only visible trace was GitHub's own orphan-process cleanup step** — the diagnosis came from CI infrastructure rather than from anything yolo emitted, which is this table's thesis arriving from outside the product | CI; out of scope for the tier, and named so the table is honest |

**Three of the six are inside this design's reach, and the table says which.** That is the
useful reading of it: a diagnostic tier is not a universal remedy, and pretending otherwise
is how one gets built for the wrong three.

### 3.1 One of the six is not this design's problem

The wrong-remedy message is worth stating precisely, because the fault was mis-attributed
during the investigation and the mis-attribution points at the wrong file. `dropComputedTables`
(`internal/agentcfg/staterender.go`) reports **nothing at all** — it silently drops keys from
an adopted residue. The over-drop it was known for was
fixed on 2026-09-25 by [`CO13`](../reference/config-ownership.md#in-full-tables):
it now takes whole only a table its derive declares in full. The message naming `mcp_servers` comes from a
different pass in a different package: `noteDroppedManagedEntries`
(`internal/entrypoint/prism.go`), which interpolates the dropped table's name into the
sentence and then hardcodes `mcp_servers` in the remedy clause, so `claude/settings`'
`enabledPlugins` and `env` both get advice that cannot be followed.

It earns its row for one reason: **a remedy that names the wrong key is worse than no
remedy**, and it is the same defect class as a give-up with no report — a diagnostic that
is present, confident and wrong. The fix is one `Fprintf`. It was assigned to whoever fixed
the over-drop; `CO13` fixed it and left the message as it was, and it then had no owner until
the roadmap gave it one. Only `regenerateManagedTables`, on an `rmw` surface, calls it, the host
render's `Env` carries no `Stderr`, and the one shipped `rmw` surface whose derive returns a table
is `claude/config`, whose table is `mcpServers`; `claude/settings` is not `rmw`. So with the
shipped packs the wrong remedy was reachable only from a pack that declares such a surface
(checked 2026-09-25 and 2026-09-30).

**Fixed 2026-10-01.** The notice now reads *"`<agent>/<surface>`: dropping from `<table>` (not in
config): `<names>` — yolo rebuilds `<table>` from its config at every boot; to keep it, declare it
in ~/.config/yolo-jail/config.jsonc on the host, or in this workspace's yolo-jail.jsonc (an MCP
server under `mcp_servers`, an LSP server under `lsp_servers`, a provider under `providers`),
reaching every agent"* (`noteDroppedManagedEntries`, `internal/entrypoint/prism.go`). The table
is named as what yolo rebuilds and never as where to declare: the first wording, *"declare it in
yolo-jail.jsonc under the table `<table>` is built from"*, read as an instruction to add the
agent's own key to the config. The user config comes first, as the host's remedy and the
[remedy contract](../reference/report-tiers.md#the-remedy-contract)'s group key have it, because
a workspace config refuses a provider's endpoints, key variable and platform
(`validateProviderCredentialScope`), so the first wording's yolo-jail.jsonc alone sent a dropped
provider to a refusal; the workspace file stays named, for an MCP or LSP server, which it
accepts and an agent in the jail can edit. It names each kind's config table rather than one,
because no declaration tells core which config table a pack's derive builds a table from, and
that is the form the host's twin, `mcpEntryRemedy`, already gives the same loss class
([HC-D20](../reference/host-agent-environment.md#HC-D20)). It offers no `config-overlay`, unlike the host's: in a
jail an `rmw` render asserts overlays before the derived tables and then clears each table it
regenerates (`applyRMWLayers`, `internal/entrypoint/prism.go`), so an overlay's entry
under one is dropped and announced like any other. Pinned through the boot loop by
`TestTheBootDropNoticeNamesTheRemedyForATableThatIsNotMCP`,
`TestTheBootDropRemedyDeclaresOnlyUnderAConfigTable`,
`TestTheBootDropRemedyNamesTheUserConfigFirst`,
`TestFollowingTheBootDropRemedyKeepsTheEntry` and
`TestTheBootDropNoticeForClaudesMCPTableStillNamesMCPServers`
(`internal/entrypoint/droppedentryremedy_test.go`).

A second wrong remedy, on the same day: an MCP server **declared** under `mcp_servers` and
withheld by capability-driven delivery, because the agent's active source does the job its
`provides` names, was told "not in config" and handed the remedy above, which changes nothing
for it. It now gets a line of its own, naming the capability, the source that performs it and the
one change that delivers it, removing its `provides`
([the MCP reference](../reference/mcp-configuration.md#a-launch-with-a-provides-server-recorded-2026-10-01)
has the measurement and the line).

### 3.2 The 8214 failure, as the worked case

The ordering that makes it fatal is a fact, re-verified independently of
[`wire-bridge.md`](../reference/wire-bridge.md#forwarders-start-before-daemons-so-a-forward-always-wins): `internal/entrypoint/bootsteps.go`
(lines 612 and 639) calls `startContainerPortForwarding` and *then* `startJailDaemons`
(`startJailDaemonSupervisor`). Two properties of the earlier call are what made the failure mute:

1. **The collision branch was the one silent branch in a loud function.** An invalid entry
   warns, a missing socket warns, a missing `socat` warns, a failed `Start` warns — and
   `if portInUse(localPort) { continue }` said nothing, in either direction. A forward that
   silently did not happen and a forward that silently stole a port are the same
   observation from outside. *Fixed 2026-09-19 (`68562ded`): the branch now reports in two
   registers, "already established" for a re-entered container and a warning naming the
   holder otherwise.*
2. **`portInUse` was the repo's only listener probe, and it probes by binding.** It answers
   *occupied* and can never answer *by whom* — which is the only answer that was wanted.
   There was no `/proc/net/tcp` parsing anywhere in the tree at `16ef96cb`; `internal/listeners`
   added it the same day, and the skipped-forward report asks it *by whom*.

Note what this is not: [`OQ-PC2`](../reference/wire-bridge.md#oq-pc2) in the wire-bridge reference asks whether an implicit provider forward
should be **disclosed** on the launch terminal. That is a question about the user's
attention and it stays there. This doc asks only whether it is **recorded**, which is a
question about a file, and the two answers are independent.

## 4. The proposal

### 4.1 The jail diagnostic tier

A **jail diagnostic tier** is the class of jail-side fact that is worth persisting and not
worth a terminal line: a check that ran and found nothing, a table of state at a decision
point, the branch a bounded wait actually took. It is a tier in exactly
[`report-tiers.md`](../reference/report-tiers.md)'s sense — a property of the *fact*, assigned
where the fact is produced — and deliberately not a level an emitter picks in the moment.

**For a fact produced during the boot, its sink is `boot.log`, through `e.note`** — no new
file, no new retention policy, one existing writer. Three consequences, all of them wanted:

- It is **absent from the terminal by construction**, so it cannot dent [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way).
- It **survives a refused boot**, because that is what `boot.log` was built for.
- It is **bounded in boots, not in runs** — one generation of history, which is the unit
  "did it work last time?" is asked in.

What gets a tier line, at minimum, for this design to be done:

1. **Every bounded wait states which branch it took** ([§4.4](#44-a-give-up-reports-the-rule-and-its-narrow-shape)).
2. **The port-forward loop states every skip**, with the port and the reason — including
   the `portInUse` branch, which today is the silent one.
3. **The daemon supervisor states its lifecycle**: started with pid N, reused the live one,
   reclaimed an orphan, each service's readiness verdict. The two `runtime.go` notices
   already say two of these and are gated on a timing dial; they become tier lines and lose
   the gate.

Items 1 and 3 are where "the sink is `boot.log`" stops being true, for two independent
reasons, and getting this wrong is what has kept the canonical defect unfixed.

#### 4.1.1 The sink may not be the resource under diagnosis, and it must outlive the boot

**Two hard constraints, both already stated in the tree, neither guessable from the sink
table.** They are constraints rather than choices, and [DB-D5](#DB-D5) *(designer decision,
2026-12-02, reversible by the owner)* settles the sink that satisfies them: **one
supervisor-owned log file, `~/.local/state/yolo-jail-daemons/yolo-jaild.log`**, independent of
every per-daemon `<name>.log`.

**First: `boot.log` is closed at handover, so it cannot carry a lifecycle fact.**
`bootLog.finish` closes the file, and `internal/entrypoint/runtime.go` says what that means
for anything reporting later — the supervisor's `Wait` error *"arrives … after Main closed
boot.log, so e.Stderr is a MultiWriter over a closed file. Reporting from here would be a
write race on a sink that no longer exists, against a reader who has already been handed the
terminal."* The same file states the correct resolution one function over, for the socat
case: a forward's diagnostics go to the log it inherited, *"which outlives the boot and is the
right reader for a forward that dies hours in."* So the tier has **two sinks by necessity**:
`boot.log` for boot-time facts, and `yolo-jaild.log` for everything the supervisor does
afterwards.

**Second, and sharper: a give-up ON a sink cannot be reported TO that sink.** This is the
measured reason `supervisor.Run`'s `waitTimeout` is still silent. It was examined
deliberately and left, because the supervisor's only reporting channel is `child.logf` →
`openLog` → **the same per-daemon log that may itself be the wedged thing being waited on**,
and its own stderr is `nil` by construction (`startJailDaemonSupervisor` sets `cmd.Stderr =
nil`, which `supervisor.go` records as *"the supervisor's own stderr is /dev/null in a real
jail … So an error reported anywhere else is an error reported nowhere"*). The obvious
instruction — *write to the sink the package already uses* — is **exactly wrong here**, and
following it produces either a report nobody can read or a test that asserts a sentence
rather than an observation.

**Contract for `yolo-jaild.log` ([DB-D5](#DB-D5)):**
- **One writer, never inherited:** `yolo-jaild` (`internal/supervisor`) alone opens and
  appends to `~/.local/state/yolo-jail-daemons/yolo-jaild.log`, serialized behind a single
  `sync.Mutex`. No child daemon inherits its fd (`cmd.Stderr` remains the per-daemon
  `<name>.log` pipe; `yolo-jaild`'s own `cmd.Stderr` remains `nil`, preserving boot-path
  detachment).
- **Retention & bound:** byte-capped via `logcap` on `crossaudit`'s model — **4 MiB** active
  trim + **1 archive** (`yolo-jaild.log.1`, at most 4 MiB) = **8 MiB** steady-state ceiling.
- **What writes to it:** supervisor start (PID, daemon list) and clean shutdown;
  `waitTimeout` expiry (recording the 10 s deadline and the exact names of every daemon
  goroutine that had not settled); per-daemon `openLog` failure (so losing a daemon's own log
  is no longer silent); and post-boot daemon give-ups.
- **Failure mode:** if `yolo-jaild.log` itself cannot be opened or written, the write degrades
  silently (the sink-on-itself carve-out) and never blocks supervisor teardown or daemon
  management.

### 4.2 The boot snapshot, and what it captures

A **boot snapshot** is a bounded dump of jail state written into `boot.log` at a point where
the boot is about to give up. Under [DB-D2](#DB-D2) *(designer decision, 2026-12-02,
reversible by the owner)*, it is **always-on** and **never gated or suppressible** (no
`YOLO_NO_BOOT_SNAPSHOT` hatch). Its trigger is precise: **a readiness failure or a refused
boot** — specifically, right before `blog.finish(err)` whenever `err != nil`, the two paths
where the container is about to stop existing. It never runs on a healthy boot (`err == nil`).

It captures, in this order:

1. **The listener inventory** — every listening socket in the jail's network namespace with
   the owning pid, process name and argv ([§4.3](#43-the-listener-inventory-in-go)).
2. **The daemon roster** — for each name in `YOLO_JAIL_DAEMONS`: pid if alive (or `not
   running`), the endpoint file's presence and mtime, and the **last 20 lines** of its
   `~/.local/state/yolo-jail-daemons/<name>.log`, plus the **last 20 lines** of
   `~/.local/state/yolo-jail-daemons/yolo-jaild.log` if present ([DB-D5](#DB-D5)). This is the
   step that stops the reader needing to already know [§2.4](#24-the-sinks-and-who-owns-each)'s
   table.
3. **The boundary facts** — the `bootLogFacts` set is already written at the head of every
   `boot.log` and is not repeated; the snapshot adds only what has *changed* since, which
   today is nothing, so this component starts empty and exists to be extended.

**Bounds, with units.** 20 lines per daemon log (and per `yolo-jaild.log`); **64 KiB**
(`65536` bytes) total for one snapshot, and the listener inventory is written first so a
truncation loses the least valuable component. Truncation appends an explicit
`[boot snapshot truncated at 65536 bytes]` marker — a diagnostic that silently truncated is
this design's own failure mode.

**It is never fatal, and it is never a step the boot waits on.** Same ruling as
`attachBootLog`'s and `perf`'s P2, for the same reason: an instrument that can fail the thing
it measures is a worse bug than the blindness. Every failure inside the snapshot degrades to
a single line in `boot.log` naming the component that failed, and the refusal the boot was
already going to emit is unchanged and unreordered. The snapshot is written **before**
`bootLog.finish` closes the file.

**Degenerate cases, stated.** No `YOLO_JAIL_DAEMONS`: the roster is one line saying so — an
empty roster and a roster that was never gathered must not read alike, which is `e.note`'s
own argument. No listeners: likewise one line. `/proc` unreadable, or a non-Linux backend
where it does not exist: the inventory is one line naming the reason and the snapshot
continues. A pid that exits mid-walk: the row is emitted with what was read, marked
incomplete; no retry, no lock.

### 4.3 The listener inventory, in Go

**BUILT 2026-09-19** as `internal/listeners` (`cf91ab33`), a standalone unit tested against a
fixture `/proc`, as [§8](#8-what-i-would-build-in-order) step 2 asked. Its two callers today are
the port-forward skip and the wire-bridge's port-holder report (`wirebridged/portholder.go`);
the boot snapshot that was to be its first caller is not built. Its snapshot carries its own
gaps, so an owner-less socket from an exhaustive walk and one from a walk that could not look
are never spelled alike. What follows is the design it was built to.

Parsed from `/proc/net/tcp`, `/proc/net/tcp6` and their UDP siblings for the socket→inode
mapping, joined to owners by walking `/proc/<pid>/fd` for `socket:[<inode>]` links. **No
subprocess, and specifically not `ss` or `lsof`**: the jail may bake neither, `macos-user`
bakes nothing at all, and a diagnostic whose availability depends on `packages:` is a
diagnostic that is missing from the minimal jail that most needs it.

One property is worth stating because it is what the 8214 case turned on: **the inventory is
taken from inside the namespace**, so it sees what the jail sees. A host-side `ss` cannot,
and in that case actively misled — the host end of the forward was a UNIX socket, so the
host's TCP table was correctly empty.

Permission is not a blocker and should not be assumed to be one: the entrypoint runs as the
same identity as the daemons it is inventorying. A socket whose owner cannot be resolved is
listed **with its inode and no owner**, which is still the answer to "is this port taken".

### 4.4 A give-up reports: the rule, and its narrow shape

**Any code path that abandons work on a deadline states that it did, and what it abandoned.**
That is the whole rule. It is not "log more"; it is a ban on one shape: **a bounded wait, in
a lifecycle or teardown path, whose two branches are indistinguishable to the caller.**

#### The belief is not what is missing

This is the part worth getting right, because it inverts the obvious framing. Silence-as-defect
is not a scattered motif in this codebase — it is its **dominant explanatory idiom**. A
comment-level survey of `internal/` + `cmd/` found **946 distinct production sites** reasoning
about silence (`silently` alone accounts for 516 lines), clustered in the launch pipeline
(`internal/cli/run` 173, `internal/cli` 134) and the entrypoint (105). A further **1,004 sites
in test files**, of which **161 encode the polarity in the test's own name**.

Classifying the production sites by what the adjacent code actually does:

| Class | Count | What it is |
| :--- | ---: | :--- |
| **(a) made loud** | 316 | the hazard was named and a report was added beside it |
| **(b) hazard noted, still silent** | 153 | the give-up is documented, and still reports nothing |
| **(unclassifiable)** | 477 | file- or type-level historical prose, no adjacent branch to judge |

**So the deficit is not belief, and it is not documentation — it is application, and it is
measurable at 153 sites.** The `socat` loop was the cleanest illustration in the tree: four
loud branches and one silent one in the same `for` body, written by an author who plainly
held the belief. `internal/cli/run/loopholesruntime.go` originally carried the density that
made the shape worth naming — **18** discarded errors and **four** `case <-time.After`
branches, of which **three** were silent give-ups and the fourth a 50 ms loop pacer. By
`e42092127`, both `killServiceGroup` (`loopholesruntime.go:1057`) and `awaitFrontClosed`
(`loopholesruntime.go:2151`) have been made loud on grace expiry (leaving only the two
`servicePollInterval` loop pacers at lines 1193 and 1198), while `supervisor.waitTimeout`
remains silent until `yolo-jaild.log` ([DB-D5](#DB-D5)) ships.

#### The carve-out: when the reporting channel is what broke

A distinct sub-pattern runs through the (b) set and it is **not** a defect — it is a design
position, arrived at independently in at least four places (`supervisor`, `launchlog`,
`perf/filesink`, `perf`). `internal/supervisor` states it best: *"Best-effort by necessity — a
supervisor cannot report that it could not report. When openLog is itself what failed, the
caller's error is lost, and that is the one remaining silent path."* (Once `yolo-jaild.log`
ships under [DB-D5](#DB-D5), a per-daemon `openLog` failure reports to `yolo-jaild.log`,
narrowing the carve-out to `yolo-jaild.log` itself.) `launch.log` reaches the same answer from
the other end — a log that announces its own failure adds a line to the launch stream that P4
requires stay readable, so it degrades silently by choice.

**The rule does not apply to a sink reporting on itself.** Stating the carve-out is what keeps
the rule narrow enough to be a rule: without it, the first honest reading of this section is a mandate
to make sixteen sink families announce their own failures onto the terminal [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) protects.

#### The canonical specimen, and the enumerated call-site gate ([DB-D4](#DB-D4))

`internal/supervisor`'s `waitTimeout` `select`s between a `done` channel and `time.After` and
returns **identically either way**, so ten seconds of abandoned goroutines and a clean settle
are one event to its caller. Note the contrast one file over: `waitAndMaybeRestart`'s docstring
states the rule this design generalises — *"Every give-up is announced in `<name>.log`: an
abandoned daemon that says nothing is indistinguishable from a running one"* — and honours it
in three branches. The same file both states the rule and, twenty lines later, breaks it.

Under [DB-D4](#DB-D4) *(designer decision, 2026-12-02, reversible by the owner)*, the rule is
enforced by an **enumerated-list regression gate** (a Go test table naming each lifecycle and
teardown bounded wait — starting with `supervisor.waitTimeout`, `loopholesruntime.awaitFrontClosed`,
`loopholesruntime.killServiceGroup`, and `run.acquireWorkspaceLock`'s production `lockNotices`
wiring — and asserting that each **production call site** reports on deadline expiry), rather
than a syntactic lint over `time.After`. One existing test shows why the gate must pin the
**call site**, matching [`AGENTS.md`](../../AGENTS.md)'s rule: `internal/cli/run/flock_test.go`
names the defect outright (`"no waiting notice while the lock was held (the silent-hang
defect)"`) and pins `flock.go`'s notice, while nothing asserts the production wiring — the
`lockNotices` literal in `run.go`'s workspace-flock block (`run.go:2005`, plus `flock.go:326,
380` and `keeperspawn.go:1168`) that supplies the `waiting` closure. Delete that one line and
the silent hang returns with a green suite. `flock.go` itself flags the adjacent hazard (a
`warn, waiting` argument pair that "would be silent and exactly backwards" if transposed) and
mitigates it with a struct rather than a test.

What the rule must not become is a general "handle every error" campaign. `_ = os.Setenv` on
an unset variable is fine, `internal/perf`'s package-level ruling that *"no method returns an
error; sinks swallow theirs and go quiet"* is ruled ground, and `internal/loopholes`'
swallow-per-manifest is a documented interface contract. The 153 is a population to work
through with judgement, not a lint target.

### 4.5 What `--verbose` means past the boundary

Under [DB-D1](#DB-D1) and [DB-D3](#DB-D3) *(designer decisions, 2026-12-02, reversible by the
owner)*, the jail side gets a **boolean dial**, `YOLO_JAIL_DIAG=1` (`paths.JailDiagEnv`,
default unset; no numeric levels), and a **typed** `--verbose` / `-v` on the launcher
(`explicitVerbose()`) translates to `-e YOLO_JAIL_DIAG=1` on the container argv and in
`macos-user`'s scrubbed sandbox environment — never *"the jail reads `YOLO_VERBOSE`"*. An
inherited `YOLO_VERBOSE=1` in a shell profile records host perf silently as before (`D12`) and
does **not** set `YOLO_JAIL_DIAG=1`. The precedent is already in the tree and is the right one:
`YOLO_JAIL_TIMING` is a separately-named variable the launcher emits as an explicit `-e` pair,
host-side-generated, moving in one commit with the code that reads it.

Three consequences:

- **The dead conjunct in `runtime.go` goes.** Its two notices (`reusing the live in-jail
  daemon supervisor` at line 250 and `required in-jail service ready` at line 398) become
  always-on `boot.log` tier lines (`e.note`) and stop being gated on `YOLO_JAIL_TIMING` or
  `VerboseEnv`.
- **The new dial is additive and serves opt-in verbose terminal lines.** All `boot.log` tier
  lines and the boot snapshot ([DB-D2](#DB-D2)) are always-on and never wait on
  `YOLO_JAIL_DIAG=1`. What checks `e.Getenv(paths.JailDiagEnv) != ""` is a jail-side caller
  with an explicit owner ruling to echo a routine `boot.log` line to stderr only in verbose
  mode — starting with [`OQ-PSW4`](../reference/providers.md#oq-psw4)'s `noteSelectionClears`.
- **The new dial is named where it is enforced**, not in a reference table. `YOLO_*` dials
  have no authority row by policy, so its documentation is: the invariant in
  [`AGENTS.md`](../../AGENTS.md) that names it, `unknownlaunchenv.go`'s known-env list, and
  `bootLogFacts` at the head of `boot.log` — *"from in here they are unknowable, and each one
  changes how a later line in this same log should be read"* is a description of exactly this
  dial.

### 4.6 Retention and size, decided

For the boot half, no new sink and therefore no new retention policy: `boot.log` keeps one
generation, the snapshot is capped at 64 KiB and rides inside it, and the upper bound this
design adds is two boot logs per workspace. For the lifecycle half, `yolo-jaild.log`
([DB-D5](#DB-D5)) is capped via `logcap` at **4 MiB active + 1 archive = 8 MiB** steady-state
ceiling, written by the supervisor alone behind a mutex and never inherited by child daemons.

**The ruling-free byte-retention fragment is built.** The inventory and bounds are in
[§2.4](#24-the-sinks-and-who-owns-each). Workspace append paths and both generated writers
use confined Go opens; no host renderer opens the literal in-jail `/workspace` path.
Generated receipts and Go captures share one trim-plus-append lock. Startup's helper owns
all log writes, resets the active run safely, and preserves streaming stderr, setup status
and the failure marker. Its binary is already shipped: containers resolve `yolo` via the
image's `/bin` link, and macos-user's sandbox PATH includes the staged binary's directory.
No service or separate bounding package is added.

**MEASURED:** targeted generated-shell tests execute the freshly built dispatcher against an
oversized receipt file and simultaneous Go/shell writes; startup tests cover oversized
setup output, live stderr before setup finishes, refusal status, failure-marker retention,
and a failed run followed by a healthy run using the production briefing reader. Confined
active/archive/lock link tests also pass. Real container and macOS sandbox runs remain
unmeasured for this fragment. These are trim-point retention tests, not proof of a hard
per-launch ceiling.

All five steps of [§8](#8-what-i-would-build-in-order) — the boot snapshot ([DB-D2](#DB-D2)),
`yolo-jaild.log` ([DB-D5](#DB-D5)), the `YOLO_JAIL_DIAG=1` dial ([DB-D1](#DB-D1),
[DB-D3](#DB-D3)), the enumerated give-up gate ([DB-D4](#DB-D4)), and moving step 1's
healthy-re-entry line to `e.note` ([DB-D6](#DB-D6)) — are **built** and covered by unit tests
(`internal/supervisor/supervisorlog_test.go`, `internal/entrypoint/bootsnapshot_test.go`,
`internal/entrypoint/portforwardskip_test.go`, `internal/cli/run/jaildiag_test.go`,
`internal/cli/run/giveupgate_test.go`).

## 5. Why this is compatible with the no-quiet-mode ruling

[`report-tiers.md`](../reference/report-tiers.md)'s [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) says a launch may **compress**
progress but may never **suppress** a disclosure, and `TestTheLaunchHasNoQuietFlag` fails if
a flag that could hide one appears on `runFlags`. This design is compatible in the strongest
available sense: **the tier is purely additive to files, nothing is suppressed from the
terminal, and no flag is added to `runFlags`.** No disclosure moves off the stream, no
existing default line acquires a gate, and `YOLO_JAIL_DIAG=1` only ever *adds* opt-in verbose
lines (such as `OQ-PSW4`'s selection-clear echo) when the user explicitly types `--verbose`.

The ruling and this tier are about different readers, and the distinction is already in the
tree rather than invented here: `e.note` exists precisely so a positive record can reach the
log *without* putting a line on every healthy launch, and `boot.log`'s own docstring frames
"too much on the terminal" as answered by reading the file.

Two places it *would* come into tension, stated so the next author does not walk into them:

- **If a default disclosure were ever hidden behind `YOLO_JAIL_DIAG=1`**, that dial would
  become a quiet flag by the back door — the line would be suppressible, and [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) is about
  suppressibility rather than about volume. The tier's sink is the file, full stop; the dial
  may only add opt-in verbose echoes, never hide a default line.
- **If the boot snapshot's own trigger were made suppressible**, a refused boot could be
  made to explain less than it does today. Under [DB-D2](#DB-D2) it is always-on on every
  give-up path and has no opt-out.

## 6. Alternatives considered

| Alternative | Verdict |
| :--- | :--- |
| **Forward `YOLO_VERBOSE` into the container** — one spelling, no new name | **Rejected, by ruling.** P5 forbids it and states the cost: two halves that deploy on different cadences, plus a prefix collision that makes one grep conflate two mechanisms. The `YOLO_PROFILE` → `YOLO_JAIL_TIMING` rename (D13) exists because that already happened once |
| **A numeric log level in the jail** (`-v`, `-vv`, `-vvv`) | **Rejected ([DB-D1](#DB-D1)).** A level is a property the emitter picks; `report-tiers.md` ruled the opposite model for the same codebase, and a level system re-decides density at every call site — which is how the current unevenness arose |
| **A structured event stream** (JSON lines, one schema) | **Rejected as premature.** Nothing consumes it, and that is measured rather than assumed: **no code in the tree reads `boot.log` back** — `startup.log` is the sink with a programmatic reader ([§2.4](#24-the-sinks-and-who-owns-each) fact 4), and conflating the two is the mistake to avoid. A schema buys parseability nobody has asked for and costs the tee, which is what makes the sink complete rather than curated |
| **Shell out to `ss`/`lsof` for the listener table** | **Rejected.** The minimal jail bakes neither and `macos-user` bakes nothing; a diagnostic that is missing exactly where the jail is most stripped is the wrong shape |
| **Keep the container alive on a refused boot and let a human `exec` in** | **Already shipped, and complementary rather than alternative** (`6c54c575`, `internal/entrypoint/hold.go`). It requires a human at a terminal at the moment of failure. The snapshot is what serves the reader who was not there, and CI, which never is |
| **More host-side verbosity, which is what was asked for** | **Rejected as the primary answer.** It would not have shortened any of [§3](#3-the-failures-are-the-specification)'s three in-scope investigations, because in all three the missing fact was inside the jail |

## 7. Risks

| Risk | Mitigation |
| :--- | :--- |
| **R1. The snapshot becomes the thing that fails the boot** — a `/proc` walk on a huge process table, a blocked read on a daemon log | Non-fatal by construction, bounded in bytes, and it runs only on a path that is already refusing. No lock, no retry, no wait |
| **R2. The tier becomes a dumping ground**, and `boot.log` stops being readable — the exact fate that made the terminal stream need [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) | The tier has an admission test, not a level: a fact is tier-worthy if a reader of a *failed* boot would want it. One generation of retention is also a self-limiting budget |
| **R3. Parts of this are being built while it is being designed.** The teardown gap and the supervisor leak are under investigation, and work on the listener inventory and on several class-(b) sites in `svcendpoint`, `wirebridged`, `loopholesruntime` and the entrypoint boot path is in flight concurrently | **The doc is written not to depend on any of it**, and this is the deliberate choice rather than an accident of timing. Every specimen cited — `waitTimeout`, the `socat` branch, the `time.After` sites — is cited as *evidence of a shape*, never as work to schedule. If each is fixed before this is built, [§4.4](#44-a-give-up-reports-the-rule-and-its-narrow-shape)'s rule is unchanged and loses examples; the 153-site population and the settled decisions are what survive. *As of 2026-12-02 (`e42092127`): the listener inventory, the port-forward loop, Window A teardown instrumentation, and `loopholesruntime`'s `awaitFrontClosed`/`killServiceGroup` grace warnings have landed; `waitTimeout` is still silent.* |
| **R4. The listener inventory is the one component with no cross-backend answer** — `macos-user` has no `/proc` and no namespace | Degrades to one line naming the reason, like every other component. Worth stating rather than discovering: the backend that most needs a listener table is the one that cannot have this implementation of it |

## 8. What I would build, in order

All five steps are **BUILT**; they stay listed because the order is the argument.

1. **The give-up rule applied to the port-forward loop**, which is one branch and buys the
   8214 case most of its answer. It needs no dial and no ruling. **BUILT 2026-09-19
   (`68562ded`)**, and adjusted 2026-12-02 under [DB-D6](#DB-D6): the healthy-re-entry
   `"already established"` line in `internal/entrypoint/runtime.go` now uses `e.note`
   (`boot.log` only), while the unexpected-holder collision warning stays on `e.warn`.
2. **The listener inventory**, as a standalone readable unit with no caller. It is the
   component with real content and it is testable against a fixture `/proc`. **BUILT
   2026-09-19 (`cf91ab33`)** as `internal/listeners`.
3. **The always-on boot snapshot** ([DB-D2](#DB-D2)), wired to refusal paths in
   `internal/entrypoint/boot.go` and `internal/entrypoint/darwin.go` right before
   `blog.finish(err)`, capped at 64 KiB (20 lines per daemon log and `yolo-jaild.log`).
   **BUILT 2026-12-02** (`internal/entrypoint/bootsnapshot.go`, `bootsnapshot_test.go`).
4. **The supervisor lifecycle sink (`yolo-jaild.log`, [DB-D5](#DB-D5)) and the tier lines** in
   `internal/entrypoint/runtime.go`, moving the two supervisor notices to `e.note`, removing
   the dead `VerboseEnv` conjunct, reporting `waitTimeout` and per-daemon `openLog` failures
   into `yolo-jaild.log`, and adding the enumerated call-site give-up gate ([DB-D4](#DB-D4)).
   **BUILT 2026-12-02** (`internal/supervisor/supervisor.go`, `supervisorlog_test.go`,
   `internal/cli/run/giveupgate_test.go`).
5. **The `YOLO_JAIL_DIAG=1` boolean dial** ([DB-D1](#DB-D1), [DB-D3](#DB-D3)), translated from
   a typed `--verbose` / `-v` on container argv (`assemble.go`) and `macos-user` sandbox env
   (`run.go`), recorded in `bootLogFacts` and `unknownlaunchenv.go`, and wired to opt-in
   verbose echoes such as `OQ-PSW4`'s `noteSelectionClears`. **BUILT 2026-12-02**
   (`internal/paths/paths.go`, `internal/cli/run/jaildiag_test.go`, `internal/entrypoint/prism.go`).

## 9. Success criteria

Observable outcomes a human can check, not test names:

- Reproduce the 8214 collision, launch once, and read `<ws>/.yolo/logs/boot.log`: it names the
  process holding 8214, its argv, and the branch the port-forward loop took.
- Kill a required daemon so readiness fails, launch once: `<ws>/.yolo/logs/boot.log` holds the
  daemon roster and the tail of the dead daemon's own log (plus `yolo-jaild.log`), without the
  reader knowing those log paths.
- Launch a jail with no daemons at all: on a refused boot, the snapshot is not silent — it
  says the roster is empty.
- The enumerated call-site give-up gate ([DB-D4](#DB-D4)) covers every bounded wait in
  lifecycle and teardown paths and fails if a production call site's report is deleted.
- **Wedge a daemon so `supervisor.Run`'s 10 s deadline fires, and find the record** in
  `~/.local/state/yolo-jail-daemons/yolo-jaild.log` — a sink the wedged daemon does not own
  ([DB-D5](#DB-D5)). Its test must assert on `yolo-jaild.log`, not on wording alone.
- A launch's terminal output is byte-identical to before for a healthy jail (including a
  healthy re-entry, once [DB-D6](#DB-D6) moves `"already established"` to `e.note`). This is
  the check on [§5](#5-why-this-is-compatible-with-the-no-quiet-mode-ruling) and it is the one
  most worth automating.

## Open Questions

None. Every filed question is settled in the [Decision Ledger](#decision-ledger)
([DB-D1](#DB-D1)–[DB-D6](#DB-D6) are designer decisions from 2026-12-02 that the owner may
overturn).

## Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="DB-D1"></a><a id="oq-db1"></a>**DB-D1 ([OQ-DB1](#oq-db1))** | *Designer decision (2026-12-02, reversible by the owner).* **Boolean dial (`YOLO_JAIL_DIAG=1`), not a numeric level.** Matches [`report-tiers.md`](../reference/report-tiers.md)'s model: the fact carries the tier, never a numeric level the emitter picks. All `boot.log` tier lines (`e.note`) and the boot snapshot are always-on and never wait on the dial; `YOLO_JAIL_DIAG=1` (`paths.JailDiagEnv`, default unset, recorded in `bootLogFacts` and listed in `unknownlaunchenv.go`) serves opt-in verbose echoes such as [`OQ-PSW4`](../reference/providers.md#oq-psw4)'s `noteSelectionClears`. The dead `VerboseEnv` conjunct in `internal/entrypoint/runtime.go` is removed and those two supervisor notices become always-on `e.note` lines. **Rejected:** numeric levels (`-v`/`-vv`/`-vvv` or `YOLO_JAIL_DIAG=2`) — re-introduces per-call-site density choices and skews vocabulary across the boundary. | 2026-12-02 | [§4.5](#45-what---verbose-means-past-the-boundary), [§8](#8-what-i-would-build-in-order) | BUILT 2026-12-02 |
| <a id="DB-D2"></a><a id="oq-db2"></a>**DB-D2 ([OQ-DB2](#oq-db2))** | *Designer decision (2026-12-02, reversible by the owner).* **Boot snapshot is always-on on give-up paths (readiness failure or refused boot), never gated or suppressible.** Runs synchronously right before `blog.finish(err)` whenever `err != nil`, never on a healthy boot (`err == nil`). Order: listener inventory (`internal/listeners`), daemon roster (PID, endpoint mtime, last 20 lines of each `<name>.log` and `yolo-jaild.log`), boundary delta. Bounded at **64 KiB** (`65536` bytes) total with explicit truncation marker; non-fatal, no lock, no retry, no subprocess; missing `/proc` or empty `YOLO_JAIL_DAEMONS` emits one explicit line. **Rejected:** gating the snapshot behind a flag — a refused boot has no second chance by construction. | 2026-12-02 | [§4.2](#42-the-boot-snapshot-and-what-it-captures), [§5](#5-why-this-is-compatible-with-the-no-quiet-mode-ruling) | BUILT 2026-12-02 |
| <a id="DB-D3"></a><a id="oq-db3"></a>**DB-D3 ([OQ-DB3](#oq-db3))** | *Designer decision (2026-12-02, reversible by the owner).* **A typed `--verbose` / `-v` (`explicitVerbose()`) translates to `YOLO_JAIL_DIAG=1` across the boundary** on both container argv (`internal/cli/run/assemble.go`) and `macos-user`'s scrubbed sandbox env (`internal/cli/run/run.go` → `internal/macosuser`), matching `YOLO_JAIL_TIMING=1` and preserving P5 (`YOLO_VERBOSE` itself never crosses). An inherited `YOLO_VERBOSE=1` from a shell profile records host perf silently (`D12`) and does not set `YOLO_JAIL_DIAG=1`. **Rejected:** a separate user-facing flag — forces two spellings for one user intent when P5 only requires separate host/jail variable names. | 2026-12-02 | [§4.5](#45-what---verbose-means-past-the-boundary), [§8](#8-what-i-would-build-in-order) | BUILT 2026-12-02 |
| <a id="DB-D4"></a><a id="oq-db4"></a>**DB-D4 ([OQ-DB4](#oq-db4))** | *Designer decision (2026-12-02, reversible by the owner).* **Enumerated-list call-site regression gate (Go test table), not a syntactic lint.** Enumerates bounded waits in lifecycle and teardown paths (`supervisor.waitTimeout`, `loopholesruntime.awaitFrontClosed`, `loopholesruntime.killServiceGroup`, and `run.acquireWorkspaceLock`'s production `lockNotices` wiring in `run.go` / `flock.go` / `keeperspawn.go`) and asserts each **production call site** reports on deadline expiry — closing `flock_test.go`'s callee-only gap. Sink-on-itself failures remain carved out. **Rejected:** AST/regex lint over `time.After` (false positives on loop pacers like `servicePollInterval`) and convention-only (produced the 153 silent sites). | 2026-12-02 | [§4.4](#44-a-give-up-reports-the-rule-and-its-narrow-shape), [§9](#9-success-criteria) | BUILT 2026-12-02 |
| <a id="DB-D5"></a><a id="oq-db5"></a>**DB-D5 ([OQ-DB5](#oq-db5))** | *Designer decision (2026-12-02, reversible by the owner).* **One supervisor-owned lifecycle sink: `~/.local/state/yolo-jail-daemons/yolo-jaild.log`.** Written only by `yolo-jaild` (`internal/supervisor`) behind a single `sync.Mutex`, never inherited by child daemons (`yolo-jaild`'s own `cmd.Stderr` remains `nil`), capped via `logcap` at **4 MiB active + 1 archive = 8 MiB** steady-state ceiling. Records supervisor start/shutdown, `waitTimeout` expiry (with unsettled daemon names), per-daemon `openLog` failures, and post-boot give-ups; degrades silently only if `yolo-jaild.log` itself fails. Tailed (last 20 lines) by the boot snapshot when present. **Rejected:** wiring `yolo-jaild`'s `cmd.Stderr` to a file/terminal — re-decides boot-path detachment for a diagnostic reason. | 2026-12-02 | [§4.1.1](#411-the-sink-may-not-be-the-resource-under-diagnosis-and-it-must-outlive-the-boot), [§4.6](#46-retention-and-size-decided) | BUILT 2026-12-02 |
| <a id="DB-D6"></a><a id="oq-db6"></a>**DB-D6 ([OQ-DB6](#oq-db6))** | *Designer decision (2026-12-02, reversible by the owner).* **Move step 1's healthy-re-entry `"already established"` line (`internal/entrypoint/runtime.go`) from `e.warn` to `e.note` (`boot.log` only).** Restores [§9](#9-success-criteria)'s healthy-jail terminal byte-identity invariant and matches `report-tiers.md`. The unexpected-holder collision warning stays on `e.warn` (terminal + `boot.log`). **Rejected:** leaving `"already established"` on `e.warn` — prints noise on every healthy re-entry. | 2026-12-02 | [§8](#8-what-i-would-build-in-order), [§9](#9-success-criteria) | BUILT 2026-12-02 |
