---
title: "Diagnostics past the boundary — jail-side diagnostic tier, boot snapshot, and YOLO_JAIL_DIAG"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: d6e0b8df6
covers:
  - internal/entrypoint/bootsnapshot.go
  - internal/entrypoint/bootsnapshot_test.go
  - internal/entrypoint/boot.go
  - internal/entrypoint/bootlog.go
  - internal/entrypoint/darwin.go
  - internal/entrypoint/runtime.go
  - internal/entrypoint/prism.go
  - internal/entrypoint/portforwardskip_test.go
  - internal/entrypoint/droppedentryremedy_test.go
  - internal/listeners/
  - internal/supervisor/supervisor.go
  - internal/supervisor/supervisorlog_test.go
  - internal/paths/paths.go
  - internal/cli/run/assemble.go
  - internal/cli/run/run.go
  - internal/cli/run/unknownlaunchenv.go
  - internal/cli/run/jaildiag_test.go
  - internal/cli/run/giveupgate_test.go
tags: [diagnostics, observability, entrypoint, boundary, logging, launch]
summary: "How yolo makes jail-side failures diagnosable from the artifacts a failed launch leaves behind: the always-on boot.log diagnostic tier (e.note), the bounded 64 KiB boot snapshot led by /proc listener inventory (DB-D2), the supervisor-owned yolo-jaild.log lifecycle sink (DB-D5), the boolean YOLO_JAIL_DIAG=1 dial translated from typed --verbose (DB-D1, DB-D3), healthy re-entry port-forward logging (DB-D6), and the enumerated lifecycle give-up gate (DB-D4)."
---

# Diagnostics past the boundary — jail-side diagnostic tier, boot snapshot, and `YOLO_JAIL_DIAG`

**Status:** Verified 2026-12-03 against `d6e0b8df6`. MEASURED: unit tests cover every built
component — `internal/listeners` against fixture `/proc`, `internal/entrypoint/bootsnapshot_test.go`,
`internal/entrypoint/portforwardskip_test.go`, `internal/entrypoint/droppedentryremedy_test.go`,
`internal/supervisor/supervisorlog_test.go`, `internal/cli/run/jaildiag_test.go`,
`internal/cli/run/giveupgate_test.go`, and generated-shell receipt/startup log retention tests.
UNMEASURED: real container and `macos-user` launches exercising the boot snapshot,
`yolo-jaild.log`, `YOLO_JAIL_DIAG=1`, and generated-shell byte retention end to end (see
[Unmeasured](#unmeasured)). Rulings [DB-D1](#DB-D1)–[DB-D6](#DB-D6) are designer decisions
(2026-12-02) reversible by the owner.

yolo's host-side observability (`internal/perf`, `host-perf.log`, `launch.log`) stops at the
container or sandbox wall. To make a jail-side failure diagnosable from the artifacts one failed
launch leaves behind — without a second launch and without a live container — yolo pairs its
host-side logs with four jail-side mechanisms:

- **A jail diagnostic tier** split across two always-on sinks: `<workspace>/.yolo/logs/boot.log`
  (via `e.note` / `Env.LogOnly`) for boot-time facts, and a supervisor-owned
  `~/.local/state/yolo-jail-daemons/yolo-jaild.log` ([DB-D5](#DB-D5)) for post-boot lifecycle
  facts after `boot.log` closes at handover.
- **An always-on, bounded boot snapshot** ([DB-D2](#DB-D2)) written to `boot.log` on every
  refused boot or readiness failure, led by a `/proc`-based listener inventory (`internal/listeners`)
  and the daemon roster with log tails.
- **A boolean boundary dial**, `YOLO_JAIL_DIAG=1` (`paths.JailDiagEnv`, [DB-D1](#DB-D1),
  [DB-D3](#DB-D3)), emitted only when `--verbose` / `-v` is typed on the command line, serving
  opt-in verbose terminal echoes without forwarding `YOLO_VERBOSE`.
- **An enumerated call-site give-up gate** ([DB-D4](#DB-D4)) pinning that bounded waits in
  lifecycle and teardown paths report when their deadline fires.

**Reads with:** [`perf-logging.md`](perf-logging.md) (the host half this extends; P5 forbids
forwarding `YOLO_VERBOSE`), [`report-tiers.md`](report-tiers.md) ([`OQ-RO3`](report-tiers.md#why-its-this-way),
the no-quiet-mode ruling this preserves),
[`wire-bridge.md`](wire-bridge.md#what-can-hold-the-listen-port-before-the-bridge-does) (where
the motivating `127.0.0.1:8214` investigation graduated; its [`OQ-PC2`](wire-bridge.md#oq-pc2)
owns terminal *disclosure* rather than file *recording*),
[`loopback-tls-reachability.md`](loopback-tls-reachability.md) (the reachability witness whose
failure triggers the boot snapshot), and [`jail-history.md`](../design/jail-history.md) (the
structured per-workspace decision record that sits beside these failure sinks).

| Part | Lives in |
| :--- | :--- |
| Boot log (`boot.log` / `boot.log.prev`), `bootLogFacts` | `internal/entrypoint/bootlog.go`, `env.go` |
| Always-on boot snapshot (64 KiB cap, 20-line tails) | `internal/entrypoint/bootsnapshot.go`, wired from `boot.go` and `darwin.go` |
| In-namespace `/proc` listener inventory | `internal/listeners/` |
| Port-forward skip registers (`e.note` vs `e.warn`) and supervisor boot notices | `internal/entrypoint/runtime.go` |
| Supervisor-owned `yolo-jaild.log` (`logcap`, mutex-serialized) | `internal/supervisor/supervisor.go` |
| `YOLO_JAIL_DIAG` constant and host→jail translation | `internal/paths/paths.go`, `internal/cli/run/assemble.go`, `internal/cli/run/run.go`, `internal/cli/run/unknownlaunchenv.go` |
| Opt-in verbose selection-clear echo ([`OQ-PSW4`](providers.md#oq-psw4)) and dropped-table remedy | `internal/entrypoint/prism.go` |
| Enumerated call-site give-up gate | `internal/cli/run/giveupgate_test.go`, `internal/supervisor/supervisorlog_test.go` |

---

## The jail diagnostic tier

A **jail diagnostic tier** carries jail-side facts worth persisting and not worth a terminal
line: a check that ran and found nothing, state at a decision point, or the branch a bounded wait
took. Like [`report-tiers.md`](report-tiers.md), tier membership is a property of the *fact*,
not a verbosity level chosen ad hoc at each call site.

For facts produced during boot, the sink is **`<workspace>/.yolo/logs/boot.log`**, written
through `e.note` (`Env.LogOnly`):

- Absent from the terminal by construction, preserving [`OQ-RO3`](report-tiers.md#why-its-this-way).
- Survives a refused boot because it lives on the workspace bind mount and rotates one generation
  aside as `boot.log.prev` (hold-main subsequent sessions write `boot.session.log` /
  `boot.session.log.prev`; `macos-user` writes `boot-perf.log`).
- Bounded in *boots* (one previous generation), which is the unit a human asks "did it work last
  time?" in.

Key boot-time facts carried on `e.note`:

- **Supervisor boot notices** (`internal/entrypoint/runtime.go`): reusing a live in-jail daemon
  supervisor and per-service readiness notices are always-on `e.note` lines, no longer gated on
  `YOLO_JAIL_TIMING` or the dead `VerboseEnv` conjunct ([DB-D1](#DB-D1)).
- **Healthy re-entry port-forward skips** (`internal/entrypoint/runtime.go`, [DB-D6](#DB-D6)):
  when `startContainerPortForwarding` finds a port already held by an earlier `socat` forward in
  a re-entered container (`"already established"`), it logs to `e.note` (`boot.log` only). When
  the port is held by an unexpected process, it warns on `e.warn` (terminal + `boot.log`) naming
  the holder from `internal/listeners`.

### The supervisor-owned lifecycle sink (`yolo-jaild.log`)

Two hard constraints force a second sink for post-boot supervisor lifecycle facts
([DB-D5](#DB-D5)):

1. **`boot.log` is closed at handover.** `bootLog.finish` closes the file before the jail execs
   the agent or enters its hold, so post-boot supervisor events cannot write to `boot.log`.
2. **A give-up on a sink cannot be reported to that sink.** `yolo-jaild`'s own `cmd.Stderr` is
   `nil` by construction (`startJailDaemonSupervisor` keeps boot-path detachment), and a wedged
   daemon's `<name>.log` may itself be the failed or blocked resource.

`yolo-jaild` therefore owns **`~/.local/state/yolo-jail-daemons/yolo-jaild.log`**
(`supervisor.SupervisorLogPath()`):

- **One writer, never inherited:** `internal/supervisor` opens, trims via `logcap`, appends, and
  closes under a single `sync.Mutex` (`supervisorLogger.logf`). No fd is held open across child
  spawns, no child daemon inherits it, and `yolo-jaild`'s own `cmd.Stderr` remains `nil`.
- **Retention & bound:** `logcap` byte trim — **4 MiB** active trim + **1 archive**
  (`yolo-jaild.log.1`, at most 4 MiB) = **8 MiB** steady-state ceiling.
- **What writes to it:** supervisor start (PID and daemon list), clean shutdown, `waitTimeout`
  expiry (the 10 s teardown deadline and the exact names of unsettled daemon goroutines),
  per-daemon `openLog` failures, and post-boot daemon give-ups.
- **Failure mode:** if `yolo-jaild.log` itself cannot be opened or written, `logf` degrades
  silently (the sink-on-itself carve-out) and never blocks supervisor teardown or daemon
  management.

---

## The boot snapshot

A **boot snapshot** is a bounded dump of jail state written to `boot.log` (`e.LogOnly`, never
the terminal) right before `blog.finish(err)` closes it on a refused boot or readiness failure
(`internal/entrypoint/bootsnapshot.go`, wired in `boot.go` and `darwin.go`, [DB-D2](#DB-D2)).

- **Always-on, never gated or suppressible:** runs whenever `err != nil`, never on a healthy boot
  (`err == nil`), and has no opt-out hatch.
- **Contents, in order:**
  1. **Listener inventory** — every listening socket in the jail's network namespace with owning
     PID, process name, and argv (`internal/listeners`). Written first so truncation loses the
     least valuable tail.
  2. **Daemon roster** — for each spec in `YOLO_JAIL_DAEMONS`: live PIDs (or `not running`),
     endpoint file presence and mtime, and the **last 20 lines** of
     `~/.local/state/yolo-jail-daemons/<name>.log`, plus the **last 20 lines** of
     `~/.local/state/yolo-jail-daemons/yolo-jaild.log` when present ([DB-D5](#DB-D5)).
  3. **Boundary delta** — `bootLogFacts` is already written at the head of every `boot.log` and
     not repeated; this slot starts empty and exists to record post-header boundary changes.
- **Bounds:** 20 lines per daemon log and per `yolo-jaild.log` (read from at most the last
  64 KiB of each file); **64 KiB** (`65536` bytes) hard ceiling for the entire snapshot, appending
  `\n[boot snapshot truncated at 65536 bytes]\n` whenever truncated.
- **Non-fatal by construction:** takes no locks, performs no retries, spawns no subprocesses, and
  degrades any component error to a single explanatory line without altering or reordering the
  refusal.
- **Explicit degenerate cases:** unset/empty `YOLO_JAIL_DAEMONS` emits
  `daemon roster: none (YOLO_JAIL_DAEMONS unset or empty)`; no listeners or an unreadable/absent
  `/proc` (such as `macos-user`) emits a single explanatory line; a PID exiting mid-walk is
  emitted with what was read and marked incomplete.

### The listener inventory in Go

`internal/listeners` reads `/proc/net/tcp`, `/proc/net/tcp6`, and their UDP siblings for the
socket→inode mapping, then walks `/proc/<pid>/fd` for `socket:[<inode>]` links to resolve owners:

- **No subprocess** (`ss` or `lsof`): minimal jails and `macos-user` bake neither.
- **In-namespace view:** taken from inside the jail's network namespace so it sees jail-local
  listeners (such as an in-jail `socat` whose host end is a UNIX socket, invisible to host `ss`).
- **Explicit gaps:** an unresolved socket is still listed with its inode and port, and the
  snapshot records read gaps so an exhaustive empty walk and a walk that could not inspect `/proc`
  never read alike.

---

## Boundary dials: `YOLO_JAIL_DIAG` and `YOLO_VERBOSE`

| Dial | Set by | Reaches the jail? | What it does there |
| :--- | :--- | :--- | :--- |
| `YOLO_JAIL_TIMING` | launcher (`assemble.go`, `macos-user` env), under the **reporting** gate (`--timing` / `--verbose`) | **yes** | `date +%s%N` deltas in generated bash and re-print of `~/.yolo-perf.log` |
| `YOLO_JAIL_DIAG` | launcher (`assemble.go`, `run.go` `macos-user` arm), only when `--verbose` / `-v` is typed (`o.Verbose`) | **yes** | boolean opt-in for verbose jail-side terminal echoes (e.g. `noteSelectionClears`) |
| `YOLO_VERBOSE` | `--verbose` / `-v` on the host, or inherited in shell env | **no** | nothing — host-only by P5 |

Rules ([DB-D1](#DB-D1), [DB-D3](#DB-D3)):

- **`YOLO_VERBOSE` never crosses the boundary.** [`perf-logging.md`](perf-logging.md)'s P5 forbids
  forwarding it: the container env in `internal/cli/run/assemble.go` is a closed list of explicit
  `-e` pairs, no path passes `--env-host`, and `macos-user` uses a scrubbed environment.
- **Typed `--verbose` / `-v` translates to `YOLO_JAIL_DIAG=1`.** `paths.JailDiagEnv` is emitted
  only when `o.Verbose` (`explicitVerbose()`) is true. An inherited `YOLO_VERBOSE=1` in a shell
  profile records host perf silently (`D12`) and does **not** set `YOLO_JAIL_DIAG=1`
  (`TestJailDiagEnvFollowsExplicitVerboseOnly`, `TestMacosUserJailDiagEnvFollowsExplicitVerboseOnly`).
- **Boolean and additive only.** No numeric levels (`-vv`, `YOLO_JAIL_DIAG=2`). All `boot.log`
  tier lines and the boot snapshot are always-on and never wait on `YOLO_JAIL_DIAG=1`. Callers
  checking `e.Getenv(paths.JailDiagEnv) != ""` are limited to opt-in verbose terminal echoes with
  an explicit ruling — starting with [`OQ-PSW4`](providers.md#oq-psw4)'s `noteSelectionClears`
  (`internal/entrypoint/prism.go`).
- **Where it is documented:** per repo policy (`YOLO_*` dials carry no `config-ref` authority
  row), `YOLO_JAIL_DIAG` is documented in `AGENTS.md`, listed in `unknownlaunchenv.go`, and
  recorded in `bootLogFacts` at the head of every `boot.log`.

---

## The sinks and who owns each

| Sink | Writer | Gate | Bound | Survives a refused boot |
| :--- | :--- | :--- | :--- | :---: |
| `<ws>/.yolo/logs/boot.log` | `entrypoint.attachBootLog` (tee on `e.Stderr`, + `e.LogOnly`); hold-main sessions write `boot.session.log`, `macos-user` writes `boot-perf.log` | always-on | **1 generation** (`boot.log.prev`) | **yes** |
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
| `<state>/logs/<cname>-socat.log` | `run.network` (open error discarded) | `forward_host_ports` | `logcap`: byte trim at spawn, one archive | host-side |
| `<state>/logs/launch-service-<service>.log` | `launchservice.Running.spawn` (host child stdout+stderr) | per launch-owned service | `logcap`: byte trim at spawn, one archive | host-side |
| `<state>/logs/crossings.log` | `internal/crossaudit` | always-on per crossing | **4 MiB + 1 archive = 8 MiB, ever** | host-side |
| `<state>/logs/cgroup-delegate-audit.log` | `internal/cgd.Append` | on a delegate request | `logcap`: byte trim at append, one archive | host-side |

Four structural invariants hold across these sinks:

1. **`boot.log` is the sink built for refused boots** and the only one bounded in *boots* rather
   than *runs*.
2. **Generated writers share confined Go retention.** `_yolo_receipt` and provisioning's header,
   streaming output, and failure marker call a hidden helper in the shipped `yolo` binary.
   Workspace Go receipts share the same trim-and-append lock. Both active and archive opens are
   confined beneath `.yolo` and never follow file links. `startup.log` resets the active file
   each run so an old failure marker cannot mark a healthy run failed; its archive stays outside
   the failure reader's input. `logcap` trims at open/append (4 MiB archive cap; active file can
   exceed 4 MiB by writes after the last trim) — it is retention at open/append, not a hard
   per-launch byte ceiling.
3. **Sink failure reporting differs by writer.** Host perf and cgroup audit warn; Go receipts
   return their error while shell receipts stay best-effort and silent. Provisioning's helper
   reports write failures while continuing to stream setup output to stderr; the setup's own exit
   status controls refusal and the failure marker.
4. **Workspace sinks are not trust inputs — with one exception.** Because `<workspace>/.yolo/` is
   writable by the jail, nothing reads `launch.log` or `boot.log` back to make a host decision.
   `startup.log` is the one exception: `jailcontent.ReadProvisioningFailed` scans it to decide
   whether to print the provisioning-failure banner. No new diagnostic sink may be read back for
   control-flow decisions.

---

## Bounded waits and the give-up gate

**Rule:** any code path in a lifecycle or teardown flow that abandons work on a deadline states
that it did, and what it abandoned. A bounded wait whose clean-settle branch and timeout-abandon
branch are indistinguishable to the caller is a defect.

**Carve-out:** the rule does not apply to a sink reporting on itself (`launch.log`,
`perf/filesink`, and `yolo-jaild.log` itself when `yolo-jaild.log` cannot be opened or written).
Per-daemon `openLog` failures in `internal/supervisor` report to `yolo-jaild.log` ([DB-D5](#DB-D5)),
narrowing the supervisor's silent carve-out to `yolo-jaild.log` itself.

**Enforcement ([DB-D4](#DB-D4)):** an enumerated-list call-site regression gate (Go test table,
not a syntactic lint over `time.After`, which would false-positive on loop pacers such as
`servicePollInterval`):

- `TestEnumeratedLifecycleBoundedWaitsReportOnGiveUp` (`internal/cli/run/giveupgate_test.go`)
  exercises `loopholesruntime.awaitFrontClosed`, `loopholesruntime.killServiceGroup`, and
  `run.acquireWorkspaceLock`'s production `lockNotices` wiring (`run.go`, `flock.go`,
  `keeperspawn.go`) through their production call sites.
- `TestSupervisorWaitTimeoutReportsUnsettledDaemonsToSupervisorLog`
  (`internal/supervisor/supervisorlog_test.go`) exercises `supervisor.waitTimeout` live through
  `supervisor.Run` and asserts the unsettled daemon names land in `yolo-jaild.log`.

---

## Compatibility with the no-quiet-mode ruling

[`report-tiers.md`](report-tiers.md)'s [`OQ-RO3`](report-tiers.md#why-its-this-way) forbids
suppressing any launch disclosure (`TestTheLaunchHasNoQuietFlag`). This facility is purely
additive to files, suppresses nothing from the terminal, and adds no flag to `runFlags`:

- **Never gate a default disclosure behind `YOLO_JAIL_DIAG=1`.** That would turn the dial into a
  quiet flag by the back door; `YOLO_JAIL_DIAG=1` may only *add* opt-in verbose echoes.
- **Never make the boot snapshot suppressible.** Under [DB-D2](#DB-D2), a refused boot always
  emits it.
- **Healthy launches stay terminal-identical.** Moving healthy re-entry `"already established"`
  port-forward lines to `e.note` ([DB-D6](#DB-D6)) keeps healthy terminal output unchanged.

---

## Dropped managed-table entry remedy

When the jail boot regenerates a managed table on an `rmw` surface and drops entries not in
config, `noteDroppedManagedEntries` (`internal/entrypoint/prism.go`) names the dropped table as
what yolo rebuilds and directs the reader to `~/.config/yolo-jail/config.toml` (user config
first, since workspace config refuses provider endpoints/credentials) or workspace config with
each kind's config table (`mcp_servers`, `lsp_servers`, `providers`) — never hardcoding
`mcp_servers` for non-MCP tables. It does not suggest `config-overlay` because `applyRMWLayers`
asserts overlays before regenerating managed tables. Pinned through the boot loop by
`internal/entrypoint/droppedentryremedy_test.go`.

An MCP server declared under `mcp_servers` and withheld by capability-driven delivery (`provides`)
gets its own line (`noteWithheldMCPEntries`) naming the capability, the active source performing
it, and removing `provides`
([`mcp-configuration.md`](mcp-configuration.md#a-launch-with-a-provides-server-recorded-2026-10-01)).

---

## Unmeasured

The following live-environment observations remain unmeasured (all logic is covered by unit tests):

- **Real container refusal:** triggering a readiness failure or refused boot in a real container
  and confirming `<workspace>/.yolo/logs/boot.log` holds the listener inventory, daemon roster,
  and `<name>.log` + `yolo-jaild.log` tails after the container exits.
- **Real `macos-user` refusal and verbose launch:** confirming `darwin.go`'s boot snapshot
  degrades the `/proc` listener inventory to one explanatory line while capturing the daemon
  roster, and confirming typed `--verbose` sets `YOLO_JAIL_DIAG=1` in the scrubbed sandbox env.
- **Real container / `macos-user` generated-shell retention:** exercising `_yolo_receipt` and
  `startup.log` Go helpers end to end inside a real container and macOS sandbox.
- **Owner review of designer decisions [DB-D1](#DB-D1)–[DB-D6](#DB-D6).**

---

## Why it's this way

### Motivating investigations (2026-09-19)

Three real failures drove this design:

- **`127.0.0.1:8214` held before `wire-bridge` bound it:** four wrong hypotheses formed because
  the jail's listener table was recorded nowhere and the container exited at refusal, while host
  `ss -ltnp` was empty (the host end was a UNIX socket). Solved by `internal/listeners`, the
  port-forward skip report, and the always-on boot snapshot.
- **`supervisor.waitTimeout` silently abandoning live goroutines after 10 s:** previously left
  unfixed because the only channel was the per-daemon log that could itself be wedged and
  `yolo-jaild`'s stderr is `nil`. Solved by `yolo-jaild.log` ([DB-D5](#DB-D5)) and pinned by the
  give-up gate ([DB-D4](#DB-D4)).
- **`noteDroppedManagedEntries` hardcoding `mcp_servers`:** a confident wrong remedy is the same
  defect class as a silent give-up. Fixed in `internal/entrypoint/prism.go` and pinned in
  `droppedentryremedy_test.go`.

### Rejected alternatives

| Alternative | Why rejected |
| :--- | :--- |
| **Forward `YOLO_VERBOSE` into the container** | Rejected by [`perf-logging.md`](perf-logging.md) P5: host and jail deploy on different cadences, and one variable name across both halves causes deploy-skew and grep conflation (as `YOLO_PROFILE` → `YOLO_JAIL_TIMING` already demonstrated). |
| **Numeric log levels (`-v`, `-vv`, `-vvv`)** | Rejected ([DB-D1](#DB-D1)): re-introduces per-call-site density decisions where [`report-tiers.md`](report-tiers.md) assigns tier to the fact. |
| **Structured JSONL event stream for `boot.log`** | Rejected for `boot.log`: nothing consumes `boot.log` programmatically, and a schema would cost the raw stderr tee. Structured decision events live separately in `<workspace>/.yolo/events.jsonl` ([`jail-history.md`](../design/jail-history.md)). |
| **Shelling out to `ss` / `lsof`** | Rejected: minimal jails and `macos-user` bake neither. |
| **Keep container alive on refusal instead of snapshot** | Complementary, not alternative (`internal/entrypoint/hold.go` already ships for interactive humans; the snapshot serves unattended runs and CI). |
| **More host-side verbosity** | Rejected as primary answer: the missing facts lived inside the jail namespace. |

### Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="DB-D1"></a><a id="oq-db1"></a>**DB-D1 ([OQ-DB1](#oq-db1))** | *Designer decision (2026-12-02, reversible by the owner).* **Boolean dial (`YOLO_JAIL_DIAG=1`), not a numeric level.** Matches [`report-tiers.md`](report-tiers.md)'s model: the fact carries the tier, never a numeric level the emitter picks. All `boot.log` tier lines (`e.note`) and the boot snapshot are always-on and never wait on the dial; `YOLO_JAIL_DIAG=1` (`paths.JailDiagEnv`, default unset, recorded in `bootLogFacts` and listed in `unknownlaunchenv.go`) serves opt-in verbose echoes such as [`OQ-PSW4`](providers.md#oq-psw4)'s `noteSelectionClears`. The dead `VerboseEnv` conjunct in `internal/entrypoint/runtime.go` is removed and those two supervisor notices become always-on `e.note` lines. **Rejected:** numeric levels (`-v`/`-vv`/`-vvv` or `YOLO_JAIL_DIAG=2`). | 2026-12-02 | [Boundary dials](#boundary-dials-yolo_jail_diag-and-yolo_verbose), [The jail diagnostic tier](#the-jail-diagnostic-tier) | ✅ |
| <a id="DB-D2"></a><a id="oq-db2"></a>**DB-D2 ([OQ-DB2](#oq-db2))** | *Designer decision (2026-12-02, reversible by the owner).* **Boot snapshot is always-on on give-up paths (readiness failure or refused boot), never gated or suppressible.** Runs synchronously right before `blog.finish(err)` whenever `err != nil`, never on a healthy boot (`err == nil`). Order: listener inventory (`internal/listeners`), daemon roster (PID, endpoint mtime, last 20 lines of each `<name>.log` and `yolo-jaild.log`), boundary delta. Bounded at **64 KiB** (`65536` bytes) total with explicit truncation marker; non-fatal, no lock, no retry, no subprocess; missing `/proc` or empty `YOLO_JAIL_DAEMONS` emits one explicit line. **Rejected:** gating the snapshot behind a flag. | 2026-12-02 | [The boot snapshot](#the-boot-snapshot), [Compatibility with the no-quiet-mode ruling](#compatibility-with-the-no-quiet-mode-ruling) | ✅ |
| <a id="DB-D3"></a><a id="oq-db3"></a>**DB-D3 ([OQ-DB3](#oq-db3))** | *Designer decision (2026-12-02, reversible by the owner).* **A typed `--verbose` / `-v` (`explicitVerbose()`) translates to `YOLO_JAIL_DIAG=1` across the boundary** on both container argv (`internal/cli/run/assemble.go`) and `macos-user`'s scrubbed sandbox env (`internal/cli/run/run.go` → `internal/macosuser`), matching `YOLO_JAIL_TIMING=1` and preserving P5 (`YOLO_VERBOSE` itself never crosses). An inherited `YOLO_VERBOSE=1` from a shell profile records host perf silently (`D12`) and does not set `YOLO_JAIL_DIAG=1`. **Rejected:** a separate user-facing flag. | 2026-12-02 | [Boundary dials](#boundary-dials-yolo_jail_diag-and-yolo_verbose) | ✅ |
| <a id="DB-D4"></a><a id="oq-db4"></a>**DB-D4 ([OQ-DB4](#oq-db4))** | *Designer decision (2026-12-02, reversible by the owner).* **Enumerated-list call-site regression gate (Go test table), not a syntactic lint.** Enumerates bounded waits in lifecycle and teardown paths (`supervisor.waitTimeout`, `loopholesruntime.awaitFrontClosed`, `loopholesruntime.killServiceGroup`, and `run.acquireWorkspaceLock`'s production `lockNotices` wiring in `run.go` / `flock.go` / `keeperspawn.go`) and asserts each **production call site** reports on deadline expiry. Sink-on-itself failures remain carved out. **Rejected:** AST/regex lint over `time.After` and convention-only. | 2026-12-02 | [Bounded waits and the give-up gate](#bounded-waits-and-the-give-up-gate) | ✅ |
| <a id="DB-D5"></a><a id="oq-db5"></a>**DB-D5 ([OQ-DB5](#oq-db5))** | *Designer decision (2026-12-02, reversible by the owner).* **One supervisor-owned lifecycle sink: `~/.local/state/yolo-jail-daemons/yolo-jaild.log`.** Written only by `yolo-jaild` (`internal/supervisor`) behind a single `sync.Mutex`, never inherited by child daemons (`yolo-jaild`'s own `cmd.Stderr` remains `nil`), capped via `logcap` at **4 MiB active + 1 archive = 8 MiB** steady-state ceiling. Records supervisor start/shutdown, `waitTimeout` expiry (with unsettled daemon names), per-daemon `openLog` failures, and post-boot give-ups; degrades silently only if `yolo-jaild.log` itself fails. Tailed (last 20 lines) by the boot snapshot when present. **Rejected:** wiring `yolo-jaild`'s `cmd.Stderr` to a file/terminal. | 2026-12-02 | [The supervisor-owned lifecycle sink (`yolo-jaild.log`)](#the-supervisor-owned-lifecycle-sink-yolo-jaildlog) | ✅ |
| <a id="DB-D6"></a><a id="oq-db6"></a>**DB-D6 ([OQ-DB6](#oq-db6))** | *Designer decision (2026-12-02, reversible by the owner).* **Move step 1's healthy-re-entry `"already established"` line (`internal/entrypoint/runtime.go`) from `e.warn` to `e.note` (`boot.log` only).** Restores the healthy-jail terminal byte-identity invariant and matches [`report-tiers.md`](report-tiers.md). The unexpected-holder collision warning stays on `e.warn` (terminal + `boot.log`). **Rejected:** leaving `"already established"` on `e.warn`. | 2026-12-02 | [The jail diagnostic tier](#the-jail-diagnostic-tier), [Compatibility with the no-quiet-mode ruling](#compatibility-with-the-no-quiet-mode-ruling) | ✅ |
