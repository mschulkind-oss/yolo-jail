---
title: "macos-user provisioning performance: per-program spans, no-op fast path, and parallel installs"
date: 2026-12-11
status: accepted
stage: BUILT
next: "Complete combined five-package verification per docs/design/macos-user-provision-perf-plan.md (task t4); graduate to a system doc when convenient"
tags: [macos-user, provisioning, perf, tracing, readiness]
summary: "Design for YOLO-JAIL-49: emit per-program and per-phase child trace spans under macos_user.provision, add a fail-closed host-side no-op fast path that skips the confined provisioning stage when declared mise_tools and selected programs match their recorded state on disk, and parallelize independent program installs across conflict-free install-prefix lanes."
---

# macos-user provisioning performance: per-program spans, no-op fast path, and parallel installs

**Status:** 2026-12-11: built (`stage: BUILT`, zero open questions). Implementation tasks `t1` (`78557f970`), `t2` (`1936e3346`), and `t3` (`e37ddd152`) have landed; combined five-package verification (`t4` in [`macos-user-provision-perf-plan.md`](macos-user-provision-perf-plan.md#task-t4-verify-combined-packages)) is pending.

> **In short.** On `macos-user` (`seatbelt-self` and `seatbelt-yolo-account`), the confined
> provisioning stage (`macos_user.provision`) currently runs on every steady-state relaunch
> whenever `mise_tools` is declared, emits zero child spans into the host trace or `host-perf.log`,
> and executes program readiness launchers sequentially. This design adds structured per-program
> child spans, a fail-closed host-side no-op fast path, and conflict-free lane parallelism while
> preserving [AR-L3](../reference/agent-program-runtimes.md#ar-l3),
> [AR-L4](../reference/agent-program-runtimes.md#ar-l4),
> [AR-L5](../reference/agent-program-runtimes.md#ar-l5), and
> [JR-D2](../reference/program-readiness.md#JR-D2).

**Needs your ruling:** None. Every design choice below is a designer decision grounded in the
operator request (YOLO-JAIL-49) and standing rulings; the owner may overturn any row in the
[Decision Ledger](#6-decision-ledger).

**Reads with:** [`macos-user-provisioning.md`](../reference/macos-user-provisioning.md#the-stage)
(the confined stage and its skip rule),
[`perf-logging.md`](../reference/perf-logging.md#principles) (best-effort timing spans and
nil-safety), [`program-readiness.md`](../reference/program-readiness.md#JR-D2) (host admission and
install-only launchers), and [`agent-program-runtimes.md`](../reference/agent-program-runtimes.md#ar-l3)
(Node floor admission and bootstrap ordering).

---

## 1. Problem and evidence in the tree

Operator traces from `seatbelt-self` on macOS (Flapboard ticket YOLO-JAIL-49) reported
`macos_user.provision` taking 16–36s on steady-state relaunches where nothing changed (and 48–114s
when installing), with `launch.log` showing only a single opaque `macos_user.provision` duration.

Inspecting the repository establishes four concrete causes:

1. **Zero child spans and opaque diagnostics.** In `internal/macosuser/orchestrator.go`,
   `RunMacosUser` wraps `runProvisionStage` in a single `steps.begin("provision")` span. Unlike
   `macos_user.bootstrap` — which clears and reads `<workspace>/.yolo/logs/boot-perf.log` through
   `clearBootPerf` and `recordBootPerf` in `internal/macosuser/bootperf.go` — `runProvisionStage`
   reads back no child timings. `provision.StepMiseInstall` in `internal/provision/provision.go`
   has no trace hooks at all, and `_yolo_ready` in `internal/entrypoint/shell.go` writes only
   coarse whole-second lines to `$HOME/.yolo-perf.log` (via `_yolo_phase_perf` in
   `internal/entrypoint/programphaseperf.go`), which `macos-user` never ingests into the host
   `perf.Log` or JSONL trace, and `_yolo_trace` carries no `program` attribute.
2. **Incomplete host-side no-op fast path.** In `internal/macosuser/provision.go`,
   `ProvisionNeeded(cfg, floors)` returns `true` unconditionally whenever
   `config.MergeMiseTools(cfg)` is non-empty, without checking whether those tools are already
   installed for the current workspace and `mise_tools` declaration. Meanwhile,
   `entrypoint.MissingProgramReadiness` in `internal/entrypoint/readiness.go` checks only
   `isExecutableFile(path)` — confirming binary existence, not that the installed program matches
   its declared pack spec or recorded state. Any workspace with `mise_tools` therefore pays the
   full confined `sudo` / `sandbox-exec` + `mise` + bootstrap stage on every relaunch.
3. **Sequential `_yolo_ready` execution.** In `internal/entrypoint/readiness.go`,
   `readinessChecks` emits one sequential `_yolo_ready <bin> <who> <mode>` call per declared
   program into `BootstrapScript` (`internal/entrypoint/shell.go`), even when programs target
   independent install prefixes.
4. **No attribute-bearing foreign-span recorder in `internal/perf`.** `perf.Log.Record` in
   `internal/perf/perf.go` records a completed interval with `KindEnd` and `Recorded: true`, but
   accepts neither a parent `SpanID` nor `[]perf.Attr`, even though `perf.Event` and `traceLine`
   in `internal/perf/trace.go` already carry `Parent` and `Attrs`.

---

## 2. Per-program and per-phase child trace spans

### 2.1 Collector extension (`internal/perf`)

Extend `internal/perf` with explicit-parent, attribute-bearing recorded spans ([MPP-D1](#MPP-D1)):

- `(*Log).RecordWith(name string, dur time.Duration, attrs ...Attr)` records a completed interval
  (`KindEnd`, `Recorded: true`, bounded `Attrs` via `boundAttrs`) with no explicit parent.
- `(*Span).RecordChild(name string, dur time.Duration, attrs ...Attr)` records a completed
  interval whose `Parent` is the receiver span's `SpanID`, with bounded `Attrs`. It is a no-op on
  a nil `*Span` or disabled `*Log`.
- `traceSinkTo` in `internal/perf/trace.go` already serializes `Parent`, `Dur`, and `Attrs` on
  `k: "record"` lines; verify that `Attrs` on `Recorded` events are emitted identically to start
  events and remain bounded by `MaxAttrs` and `MaxAttrValueBytes`.
- **Attribute safety:** Only non-secret identifiers (`program`, `phase`, `kind`, `rc`, `skipped`,
  `reason`) are attached — never environment values, tokens, home paths, or command output
  (matching `perf.Attr`'s contract).
- **Rejected alternative:** Synthesizing fake `Start`/`End` timestamp pairs via `Span.Child` +
  `End` after the fact would fabricate wall-clock start times that collide with real host events
  and break timeline ordering; recording completed foreign intervals with `Recorded: true` keeps
  foreign durations honest.

### 2.2 Host-side readiness probe spans

In `internal/macosuser/orchestrator.go`, span the host-side admission work explicitly
([MPP-D2](#MPP-D2)):

- Wrap `programReadinessStageFor` and the host-side fast-path state check in a child span
  `macos_user.provision.readiness_probe` (carrying attributes such as `missing_count`, `fast_path`,
  and `reason`).
- For each declared program probed on the host during readiness/state verification, emit a child
  span `macos_user.provision.program_probe` with `perf.Attr{Key: "program", Value: bin}` and
  `perf.Attr{Key: "status", Value: "ready"|"missing"|"stale"|"unknown"}`.
- When the fast path skips the confined stage, emit a `macos_user.provision` span (or mark inside
  `steps.begin("provision")`) with `perf.Attr{Key: "skipped", Value: "true"}` and
  `perf.Attr{Key: "reason", Value: "noop_fast_path"}` so traces distinguish a fast-path skip from a
  stage that ran.
- **Rejected alternative:** Omitting `macos_user.provision` completely on a fast-path hit would
  make traces ambiguous between "stage skipped by fast path" and "tracing broken or workspace had
  nothing to provision."

### 2.3 Guest-to-host provision timing handoff

Mirror `bootperf.go` (`clearBootPerf` / `recordBootPerf`) with a dedicated, best-effort
provision-stage perf file `<workspace>/.yolo/logs/provision-perf.log` ([MPP-D3](#MPP-D3)):

- **Clear before run:** `clearProvisionPerf(deps, plan.Workspace)` removes any stale
  `provision-perf.log` before `deps.Run(plan.ProvisionArgv)` when `deps.Perf.Enabled()` is true. If
  removal fails, nothing is read back afterwards (so stale data is never attributed to this launch).
- **Guest writes:** The provision stage appends tab-separated lines to `provision-perf.log` (best
  effort; write errors never fail the stage):
  ```text
  <phase>\t<program>\t<duration_ms>\t<rc>
  ```
  where:
  - `<phase>` is one of `mise_install`, `tool_skills`, `bootstrap`, or `launcher_install`;
  - `<program>` is `-` for stage-wide steps (`mise_install`, `tool_skills`, `bootstrap`) and the
    program's `Bin` name for each `_yolo_ready` install-only launcher run;
  - `<duration_ms>` is integer milliseconds (computed from `EPOCHREALTIME` when available, else
    whole seconds × 1000 via `SECONDS` on stock macOS `/bin/bash` 3.2);
  - `<rc>` is the step's exit status.
- **Host ingests after run:** `recordProvisionPerf(deps, provisionSpan, paths)` parses the file on
  both success and failure (a failed or refused stage's spans up to the failure are the most useful
  to inspect) and records each valid line via `provisionSpan.RecordChild`:
  - `mise_install` → `macos_user.provision.mise_install` (`phase=mise_install`, `rc=<rc>`)
  - `tool_skills` → `macos_user.provision.tool_skills` (`phase=tool_skills`, `rc=<rc>`)
  - `bootstrap` → `macos_user.provision.bootstrap` (`phase=bootstrap`, `rc=<rc>`)
  - `launcher_install` → `macos_user.provision.launcher_install` (`program=<bin>`,
    `phase=launcher_install`, `rc=<rc>`)
- Malformed lines are silently dropped; missing or unreadable files are a silent no-op (matching
  [`perf-logging.md`](../reference/perf-logging.md#principles) P2).
- **Rejected alternatives:**
  - *Reusing `boot-perf.log` or `$HOME/.yolo-perf.log`:* `boot-perf.log` belongs to
    `macos_user.bootstrap` and is cleared/read on a different lifecycle; `$HOME/.yolo-perf.log`
    uses coarse whole-second formatting and mixes unrelated launcher runs across sessions.
  - *Parsing stdout/stderr from `runProvisionStage`:* mixes user-facing diagnostic output with
    machine-parsed timing data and breaks whenever a tool prints arbitrary text.

---

## 3. Host-side no-op fast path

### 3.1 Pure admission rule (fail-closed)

The host skips `macos_user.provision` (leaving `ProvisionArgv` empty) **if and only if** every one
of the following holds ([MPP-D4](#MPP-D4)):

1. **No explicit update requested:** `YOLO_LAUNCH_UPDATE` is not `"1"`. An explicit `--update`
   always runs the confined stage.
2. **All declared Node floors are met on the host:** `floors.Needed()` is `false`
   ([AR-L3](../reference/agent-program-runtimes.md#ar-l3)).
3. **All selected launcher-backed programs are present on disk:** `programs.Needed()` is `false`
   ([JR-D2](../reference/program-readiness.md#JR-D2)), and `programs.Disabled` is `false` (or if
   `YOLO_NO_PROGRAM_READINESS` is set, program presence is not required and only `mise_tools` /
   floors govern admission).
4. **Provision state stamp matches current inputs and disk state:** When either `mise_tools` is
   non-empty OR at least one launcher-backed program is selected, a valid host-written stamp file
   `<workspace>/.yolo/provision-state.json` exists and proves that:
   - the declared-inputs fingerprint equals the current launch's fingerprint;
   - every recorded selected program's resolved binary path on disk still exists, is executable,
     and matches its recorded version/state snapshot (for `kind == "npm"`, the installed
     `package.json` `version` matches; for `kind == "native"`, `"source"`, and `"brew"`, the
     binary's `(size, mtime_ns)` or symlink target matches);
   - when `mise_tools` is non-empty, the sandbox's `MISE_DATA_DIR` directory still exists.

Any missing stamp, corrupt JSON, version/fingerprint mismatch, unreadable file, new or modified
pack declaration, edited workspace `mise.toml` / `.mise.toml` / `.tool-versions`, or missing binary
returns `needed = true` and runs the confined provisioning stage as before.

### 3.2 Declared-inputs fingerprint and state stamp

The stamp is written **only by the host** (`internal/macosuser/orchestrator.go`) immediately after
`runProvisionStage` succeeds (exit 0, not aborted, not refused), using atomic temp-file + rename
inside `<workspace>/.yolo/` (one writer: host launcher while holding the workspace lock;
[MPP-D5](#MPP-D5)).

The deterministic SHA-256 `inputs_digest` covers:

- **Merged `mise_tools`** (`config.MergeMiseTools(cfg)`), canonicalized in sorted key order;
- **Workspace mise config files**, if present (`mise.toml`, `.mise.toml`, `.tool-versions` in
  `workspace`, hashed by content; absent files hashed as absent);
- **Selected program declarations** (sorted by `Bin`), hashing every delivery-affecting
  `packdecl.Install` field from `internal/packdecl/packdecl.go`:
  `Kind` (`kind`), `Bin` (`bin`), `Package` (`package`), `Flags` (`flags`), `NodeFloor`
  (`node_floor`), `InstallerURL` (`installerUrl`), `VersionsDir` (`versions_dir`), `InstallerEnv`
  (`installer_env`), `Formula` (`formula`), `BrewPath` (`brew_path`), `Source` (`source`),
  `Build` (`build`), `Produces` (`produces`), `Patches` (`patches`), `Follow` (`follow`),
  `PatchBranch` (`patch_branch`), `PackFrom` (`pack_from`), `PackRun` (`pack_run`),
  `Prebuilt` (`prebuilt`), and `ForkedBy` (`forked_by`);
- **Declared Node floors** (`entrypoint.DeclaredNodeFloorsAt(packRoot)`), sorted;
- **Effective install prefixes** (`NPM_CONFIG_PREFIX`, `MISE_DATA_DIR`, and sandbox home path).

If writing the stamp fails, the launch still succeeds — a failed stamp write merely means the next
launch cannot take the fast path and runs the confined stage normally (best-effort, fail-closed).

### 3.3 Alternatives considered and rejected for the fast path

- **Probing `mise ls` / `mise status` inside the sandbox on every launch:** Rejected because
  spawning the confined `sudo` / `sandbox-exec` wrapper plus `mise` still pays multi-second
  overhead on every steady-state relaunch instead of skipping the stage in sub-second host code.
- **Trusting `entrypoint.MissingProgramReadiness` (`isExecutableFile`) alone without a receipt:**
  Rejected because checking only binary existence misses edited `mise_tools`, edited workspace
  `mise.toml` / `.tool-versions`, upgraded `packdecl.Install` specs, or replaced binaries.
- **Having the guest provision script write `provision-state.json`:** Rejected because the guest
  runs inside the untrusted sandbox; keeping the host launcher as the sole writer preserves the
  single-writer workspace-lock boundary and prevents guest-side state tampering from suppressing
  host admission checks.

### 3.4 Degenerate inputs and invariants

- **Empty `mise_tools` and zero selected programs:** Already skips the stage without needing a
  stamp; unchanged.
- **Cold workspace (no stamp yet):** Stamp is absent → stage runs → on success, host writes the
  stamp → next unchanged relaunch hits the fast path and skips the stage.
- **Stale/upgraded pack or edited `mise.toml`:** `inputs_digest` changes → fast path declines →
  stage runs → stamp is refreshed.
- **Manually deleted or replaced binary in install prefix:** Per-program snapshot check fails →
  fast path declines → stage runs → stamp is refreshed.
- **Refusal preservation:** Neither a Node-floor refusal
  ([AR-L3](../reference/agent-program-runtimes.md#ar-l3),
  [AR-L4](../reference/agent-program-runtimes.md#ar-l4)) nor a missing-program refusal
  ([JR-D2](../reference/program-readiness.md#JR-D2)) can ever be skipped by the fast path.

---

## 4. Conflict-free parallel program installs

### 4.1 Phase ordering (unchanged)

1. `mise install` and `StepToolSkills` run first (`provision.Stage`).
2. The generated bootstrap script runs next whether or not `mise install` succeeded
   ([AR-L4](../reference/agent-program-runtimes.md#ar-l4)).
3. Inside the bootstrap script, Node-floor checks and floor-pending launcher regeneration
   (`yolo internal node-floor-launchers`, [AR-L5](../reference/agent-program-runtimes.md#ar-l5))
   run before any `_yolo_ready` call.
4. Program readiness (`_yolo_ready`) runs last.

### 4.2 Conflict-free lane partitioning

Reading `internal/entrypoint/shims.go` establishes two shared install-prefix locks:

- `kind == "npm"` launchers share `LOCK_DIR="$NPM_CONFIG_PREFIX/.yolo-update.lock"`, acquired via
  non-blocking `_take_lock`.
- `kind == "native"` launchers share `LOCK_DIR="$HOME/.local/.yolo-update.lock"`, acquired via
  non-blocking `_take_lock`.
- `kind == "source"` and `kind == "brew"` launchers do not contend on either shared update lock.

Running two `npm` launchers concurrently or two `native` launchers concurrently would collide on
the non-blocking lock and silently skip or fail an install. Therefore, `readinessChecks` in
`internal/entrypoint/readiness.go` partitions declared ready programs into **conflict-free lanes**
([MPP-D6](#MPP-D6)):

- **Lane `npm`:** all `kind == "npm"` programs, executed sequentially within the lane (in
  declaration order).
- **Lane `native`:** all `kind == "native"` programs, executed sequentially within the lane (in
  declaration order).
- **Independent lanes:** each `kind == "source"` and `kind == "brew"` program gets its own lane.

**Rejected alternatives:**
- *Unbounded parallel `_yolo_ready` across every program:* collides on the non-blocking
  `$NPM_CONFIG_PREFIX/.yolo-update.lock` and `$HOME/.local/.yolo-update.lock` locks and causes
  spurious skips or install failures.
- *Replacing `_take_lock` with a blocking lock to allow parallel `npm`/`native` installs:*
  reopens the launcher update-lock contract across all backends and still serializes on `npm`'s
  shared prefix anyway without reducing install time.

### 4.3 Execution, output ordering, and macOS bash 3.2 compatibility

- When at most one lane is non-empty (or `YOLO_SERIAL_PROVISION=1` is set), `readinessChecks`
  emits the direct sequential `_yolo_ready` calls with zero subshell overhead.
- When two or more lanes are non-empty, each lane runs as a background subshell (bounded to at
  most 4 concurrent lanes; default cap 4, no `wait -n` and no associative arrays so the script
  stays valid under macOS stock `/bin/bash` 3.2).
- Each `_yolo_ready` call writes its captured stderr/stdout to a per-program temp file and its
  failure summary (if `_rc != 0`) to a per-program status file under one `mktemp -d` staging
  directory cleaned up on exit.
- The parent waits for every lane PID, replays captured install outputs in deterministic
  declaration order to stderr, appends every non-empty per-program failure summary into
  `_yolo_ready_failed` in declaration order, and runs the existing refusal /
  `YOLO_ALLOW_MISSING_PROGRAMS` block unchanged.
- Each `_yolo_ready` call still invokes its own launcher in `YOLO_INSTALL_ONLY=1` mode
  ([JR-D4](../reference/program-readiness.md#JR-D4)) and appends its timing line to
  `provision-perf.log` (single-line `printf` append, well below `PIPE_BUF`).

---

## 5. Verification and observable done conditions

A build satisfies this design when targeted unit tests pin every production call site:

1. **Per-program span emission at production call sites:**
   - `internal/perf`: `Span.RecordChild` and `Log.RecordWith` emit `KindEnd` (`Recorded: true`)
     with explicit `Parent` and bounded `Attrs` into both memory events and `TraceSink` JSONL.
   - `internal/macosuser`: running `RunMacosUser` / `runProvisionStage` with a stubbed provision
     script that writes `provision-perf.log` produces `macos_user.provision.mise_install` and
     `macos_user.provision.launcher_install` child spans with `program=<bin>` attributes under the
     `macos_user.provision` parent span, plus `macos_user.provision.readiness_probe` and
     `macos_user.provision.program_probe` on the host side.
2. **Host-side no-op fast path at production call sites:**
   - `internal/macosuser`: when the host stamp matches declared `mise_tools`, `packdecl.Install`
     specs, Node floors, and on-disk program binaries/versions, `BuildRunPlanWithStages` /
     `RunMacosUser` leaves `ProvisionArgv` empty, does not invoke `deps.Run` for the provision
     stage, and records the skip on the trace.
   - Mutating `mise_tools`, workspace `mise.toml`, a pack's `packdecl.Install` spec, deleting a
     binary, setting `YOLO_LAUNCH_UPDATE=1`, or corrupting the stamp all fail closed and run the
     confined stage.
3. **Conflict-free parallel installs:**
   - `internal/entrypoint`: `readinessChecks` partitions `npm`, `native`, and `source`/`brew`
     programs into conflict-free lanes, executes distinct lanes concurrently (proven via an
     event-driven barrier/lockfile test in bash without fragile sleeps), serializes programs
     within the same shared-prefix lane, and preserves deterministic failure aggregation and
     refusal status.

---

## 6. Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="MPP-D1"></a>**MPP-D1** | *Designer decision (2026-12-11, from operator request YOLO-JAIL-49; reversible by the owner).* Add `Log.RecordWith` and `Span.RecordChild` to `internal/perf` so foreign completed intervals carry explicit `Parent` and bounded `Attrs` without inventing synthetic start timestamps. **Rejected alternative:** fabricating `Start`/`End` pairs via `Span.Child` + `End` after the fact (corrupts wall-clock ordering). | 2026-12-11 | [§2.1](#21-collector-extension-internalperf) | Built (`78557f970`) |
| <a id="MPP-D2"></a>**MPP-D2** | *Designer decision (2026-12-11, from operator request YOLO-JAIL-49; reversible by the owner).* Span host-side readiness and state checks under `macos_user.provision.readiness_probe` and per-program `macos_user.provision.program_probe` (`program=<bin>`), and tag fast-path skips with `skipped=true`, `reason=noop_fast_path`. **Rejected alternative:** omitting `macos_user.provision` on fast-path hits (leaves traces ambiguous between a fast-path skip and missing instrumentation). | 2026-12-11 | [§2.2](#22-host-side-readiness-probe-spans) | Built (`e37ddd152`) |
| <a id="MPP-D3"></a>**MPP-D3** | *Designer decision (2026-12-11, from operator request YOLO-JAIL-49; reversible by the owner).* Pass guest provision timings back to the host via `<workspace>/.yolo/logs/provision-perf.log` (`clearProvisionPerf` / `recordProvisionPerf`), mirroring `boot-perf.log`, best-effort and nil-safe per [`perf-logging.md`](../reference/perf-logging.md#principles) P2. **Rejected alternatives:** reusing `boot-perf.log` or `$HOME/.yolo-perf.log` (wrong lifecycle and coarse whole-second format), or scraping stage stdout/stderr (fragile against arbitrary installer output). | 2026-12-11 | [§2.3](#23-guest-to-host-provision-timing-handoff) | Built (`1936e3346`, `e37ddd152`) |
| <a id="MPP-D4"></a>**MPP-D4** | *Designer decision (2026-12-11, from operator request YOLO-JAIL-49; reversible by the owner).* Skip `macos_user.provision` on the host only when `YOLO_LAUNCH_UPDATE != 1`, `floors.Needed()` is false ([AR-L3](../reference/agent-program-runtimes.md#ar-l3)), `programs.Needed()` is false ([JR-D2](../reference/program-readiness.md#JR-D2)), and `<workspace>/.yolo/provision-state.json` proves the current declared-inputs digest and on-disk program snapshots match; fail closed on any doubt. **Rejected alternatives:** probing `mise ls` inside the sandbox on every launch (still pays multi-second `sudo`/`sandbox-exec` + `mise` startup cost), or trusting `isExecutableFile` alone without a receipt (misses `mise_tools`, `mise.toml`, and `packdecl.Install` changes). | 2026-12-11 | [§3.1](#31-pure-admission-rule-fail-closed) | Built (`e37ddd152`) |
| <a id="MPP-D5"></a>**MPP-D5** | *Designer decision (2026-12-11, from operator request YOLO-JAIL-49; reversible by the owner).* Host launcher is the sole writer of `<workspace>/.yolo/provision-state.json` (atomic write after exit-0 stage completion under the workspace lock); fingerprint covers merged `mise_tools`, workspace mise files, all delivery-affecting `packdecl.Install` fields, declared Node floors, and effective prefixes. **Rejected alternative:** having the guest provision script write the receipt (grants untrusted sandbox code write authority over host admission state and breaks the single-writer boundary). | 2026-12-11 | [§3.2](#32-declared-inputs-fingerprint-and-state-stamp) | Built (`e37ddd152`) |
| <a id="MPP-D6"></a>**MPP-D6** | *Designer decision (2026-12-11, from operator request YOLO-JAIL-49; reversible by the owner).* Partition `_yolo_ready` into conflict-free install-prefix lanes (`npm` serialized within lane, `native` serialized within lane, `source`/`brew` independent lanes), bounded to 4 concurrent lanes, bash 3.2 compatible, with deterministic declaration-order output and refusal aggregation (`YOLO_SERIAL_PROVISION=1` forces serial). **Rejected alternatives:** unbounded parallel `_yolo_ready` across all programs (collides on non-blocking `$NPM_CONFIG_PREFIX/.yolo-update.lock` and `$HOME/.local/.yolo-update.lock`), or changing `_take_lock` to blocking (reopens cross-backend update-lock semantics without speeding up shared-prefix installs). | 2026-12-11 | [§4.2](#42-conflict-free-lane-partitioning) | Built (`1936e3346`) |
