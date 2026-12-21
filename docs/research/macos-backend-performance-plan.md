---
title: "Plan: macOS backend performance — complete the Mac benchmark follow-ups"
date: 2026-12-21
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Task b1 to add the Podman Machine arm to Appendix A; file the two recorded defects in Task b2; then run the current-tree Apple Container, macos-user, native and applehv protocol on the maintainer's Mac (b3) and record the artifacts (b4)"
depends-on:
  - macos-backend-performance.md
tags: [plan, research, macos, apple-container, macos-user, podman, applehv, performance, benchmark]
summary: "Execution handoff for the remaining work in macos-backend-performance.md: preserve the original benchmark evidence, add an applehv Podman Machine arm to the embedded harness, file the two unfiled defects, run all owed Mac-host checks (including the auto-capture, stock-tag, M8, M11/M12 and two-jail follow-ups), and record only supplied Mac artifacts."
---

# Plan: macOS backend performance — complete the Mac benchmark follow-ups

**Status:** 2026-12-21 (`DECIDED`). The authority is
[`macos-backend-performance.md`](macos-backend-performance.md). This plan executes the work named
in its frontmatter `next:`; it does not reopen the comparison's protocol, the `MB-D9` wording
ruling, or the decision to keep both macOS backends. The current tree wins on facts and the
research document wins on the benchmark questions and evidence labels.

## Where the work stands

The original Mac sessions already establish the 2026-10-02 Apple Container/native and 2026-10-03
macos-user/native results. Keep those dated tables intact. The remaining work is not a new design:

- defects 3 and 4 in the [defect list](macos-backend-performance.md#defects-found-on-the-way) still need to be
  filed separately;
- Apple Container needs a fresh Mac run after the auto-capture fixes, the stock image tag, and
  container 1.5.0;
- M8 owes a macos-user run after Appendix A began trusting the clone's `mise.toml`;
- M11 and M12 need paired evidence from the same Mac with the invoking terminal both excluded from
  and included in macOS's developer-tool setting;
- the two-workspace Apple Container check in [§7](macos-backend-performance.md#7-found-on-the-way-two-apple-container-jails-may-mount-one-ext4-disk)
  needs a hand run on 1.5.0 or later; and
- Podman Machine (`podman-machine-default`, the `applehv` provider) must be exercised **through
  yolo**, not by rerunning the bare-runtime scripts in [`macos-vm-runtime-comparison.md`](macos-vm-runtime-comparison.md).

The last point also requires a harness change. Appendix A currently accepts only `container`,
`macos-user`, and `native`; the existing `BENCH_BACKENDS` branch, launch command, wait logic,
report, memory attribution, and disk rows all encode that three-backend model.

## Scope and evidence rules

- A Linux or nested-jail run can validate the POSIX script, report formatting, and stubbed control
  flow only. It cannot produce Apple Container, Seatbelt, XProtect, Virtualization.framework, or
  Podman Machine measurements.
- The Mac run is the evidence source. Do not copy expectations from the existing tables, extrapolate
  from one runtime, or label a Linux probe `MEASURED`.
- Preserve the 2026-10-02 and 2026-10-03 rows and raw-artifact descriptions. Add a new dated run and
  update the standing comparison only from that run's logs.
- `macos-user` remains `macos-user`; do not rename the native control as a backend. `applehv` is a
  Podman Machine *backend arm* and uses yolo setup `podman-self`.
- The bare Podman workload in [`macos-vm-runtime-comparison.md`](macos-vm-runtime-comparison.md) is useful comparison context, but it
  is not this protocol's yolo proof. A future Podman row must come from Appendix A's `yolo` launch
  path and its own host-side timing.
- Filing a defect records evidence; it does not authorize its fix in this item. Conversely, do not
  file a stale defect as new if the current-tree reproducer proves it is already fixed; record that
  disposition and the fixing commit instead.

## Map

| Task | Seat | Paths / host work | Product of the task |
| :--- | :--- | :--- | :--- |
| `b1` | build | `docs/research/macos-backend-performance.md` (Appendix A only) | Podman/`applehv` backend arm, including lifecycle, memory, disk, and report support |
| `b2` | docs | `docs/intake/item-idea-*.txt`, then `docs/research/macos-backend-performance.md` | Filed records for defects 3 and 4, or an evidence-based already-fixed disposition |
| `b3` | test-run | real Apple Silicon Mac; no repository edits | Dated result directory, raw launch/M8/M11/M12/memory/disk/two-jail artifacts, and developer-tool-state evidence |
| `b4` | docs | `docs/research/macos-backend-performance.md`, this plan, `docs/reference/macos-no-vm-direction.md` | Dated results, standing comparison, follow-up closure, and final next-state |

## Reuse and traps

- **Appendix extraction contract:** the executable example extracts the four-backtick `sh` block by
  its fences. Keep exactly one such harness block and preserve the extraction command, headings,
  and POSIX `sh` entry point.
- **Do not broaden the runtime benchmark into production work.** `b1` edits the embedded research
  harness only. It must not change `internal/`, workflows, or backend selection behavior.
- **One Mac, one results directory, explicit variants.** The normal run uses all three yolo backends
  and native. Run M11/M12 again with only the developer-tool state changed; give the two runs distinct
  result directories and record the terminal application's exact setting beside each.
- **Podman shares a VM.** Unlike Apple Container, Podman Machine is a long-lived machine shared by
  every container. Its memory row is the machine's footprint, not proof that a single jail owns it.
  Require the harness to detect and report a machine that was already running rather than silently
  claiming a per-jail delta. Preflight and teardown must not stop a machine the harness did not start.
- **Podman setup is `podman-self`:** select the existing default `podman-machine-default` connection
  explicitly. Record `podman info` facts (including `VMType=applehv`, rootless state, machine name and
  CPUs/memory), but never print connection identity material.
- **Podman and macos-user own different machine lifecycles.** The benchmark harness may stop
  `podman-machine-default` only when that run recorded that the harness started it; a pre-existing
  machine is refused (or explicitly admitted by an ownership override) and is never auto-stopped.
  Before a macos-user phase, the transition guard must prove the default machine is stopped, so a
  later `podman-workloads` launch cannot collide with it. The harness never starts or stops
  `yolo-workloads`: before returning to Podman, it must prove both that the workload machine is
  stopped and that no live `yolo-workloads` lease remains. A lease alone blocks the transition even
  when the machine is already stopped; the refusal preserves the existing typed recovery command
  and leaves the operator to end the remaining jail/lease, stop `yolo-workloads`, and rerun the
  checkpoint. Keep the two machines distinct rather than treating Podman configuration as one VM.
- **Warm launch includes stock-image behavior.** The run must preserve
  `YOLO_TIMING=1` / `--timing` spans, identify whether the stock tag skipped `image.nix_build`, and
  compare warm-up plus timed fresh launches. Do not replace that distinction with `YOLO_NO_AUTO_CAPTURE=1`.
- **M8 is comparable only on equal package counts.** Preserve the existing pass/FAIL-count logic and
  raw `go-test.*.txt` logs. A successful exit alone does not make two platform-specific package sets
  comparable.
- **No unattended `sudo` substitution.** The macos-user run requires the maintainer to invoke the
  harness in a terminal, validate `sudo -v`, and keep the credential alive. Keep the existing refusal
  when sudo cannot retain a credential.
- **Do not re-run the two-jail check inside the main measurement.** Appendix A refuses concurrent
  jails. Run the [§7](macos-backend-performance.md#7-found-on-the-way-two-apple-container-jails-may-mount-one-ext4-disk)
  procedure separately after all timing and memory phases.

## Tasks

### Task b1: Add Podman Machine (`applehv`) to Appendix A's benchmark harness

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `docs/research/macos-backend-performance.md` Appendix A only
- **Verify:** Extract the script with the documented `awk` command and pass `sh -n`, `dash -n`, and
  ShellCheck 0.11.0 (including ShellCheck's bash mode for the emitted payload). Run the existing
  stubbed whole-flow selection with `BENCH_BACKENDS="podman"` and reduced fake counts, including
  the pre-existing-machine refusal and controlled-start teardown paths. Also stub both transition
  directions: a harness-owned default machine must stop before macos-user is admitted, while a
  running `yolo-workloads` machine blocks the return to Podman and a live `yolo-workloads` lease
  also blocks it when that machine is stopped. Assert that blocked transitions print the one
  typed recovery command and do not invoke a stop for an unowned machine. Run
  `scripts/vantage-check.sh check --strict docs/research/macos-backend-performance.md`.
- **Criteria:**
  - **c1:** `BENCH_BACKENDS` accepts `podman` beside `container`, `macos-user`, and `native`; all
    help/comments, preflight lists, loops, result tables, failure reports, and disk rows name it
    without treating it as a synonym for Apple Container.
  - **c2:** Every Podman launch uses the normal yolo production path with
    `YOLO_SETUP=podman-self` and explicit `podman-machine-default` selection. Preflight proves on the
    selected machine that Podman is rootless, `VMType`/provider is `applehv`, the bench workspace is
    in a read/write machine share, and `yolo check --no-build` succeeds; failures name the next
    command rather than silently dropping the backend.
  - **c3:** Warm-up, fresh launch, attach, payload phases, and quiet-wait logic run for Podman. The
    harness starts the default machine only when it was stopped, records who started it, and stops
    only that harness-owned machine. An already-running machine is either explicitly admitted by an
    ownership override or refused before measurements because other containers can confound them;
    the harness never stops an unowned default machine. On the transition to macos-user, a harness-
    started `podman-machine-default` is stopped and the guard proves it is stopped before a launch
    can request `yolo-workloads`. On the return to Podman, the guard separately proves that
    `yolo-workloads` is stopped **and** that no live workload lease remains; a live lease blocks the
    transition even with a stopped machine. Any blocked transition preserves the current typed
    refusal and its one recovery command instead of inventing a force-stop or cleanup action.
  - **c4:** Podman M4 records the shared machine VM's host RSS/footprint, helper RSS, machine memory
    ceiling, and container-vs-machine lifecycle. The report says whether the jail removal left the
    VM present, and never attributes a shared VM's whole footprint to one yolo jail. M13 records the
    Podman store/machine data and `podman system df` alongside existing disk rows.
  - **c5:** The generated report includes `podman` rows, keeps the existing
    container-against-macos-user verdict column, and has a separate factual Podman comparison (or raw
    rows) without forcing a misleading three-way winner. Existing native and two-container results
    remain parseable by the same result reader.
- **Settled, do not re-open:** M1–M13's workloads, run counts, 10%/non-overlap rule, M8's
  package-count exception, and the original backend definitions. Do not add a new aggregate score.
- **Tests first:** Add/adjust the stubbed Podman command selection before changing the Podman launch
  branch; prove the selected-connection and start/stop ownership assertions fail until the branch is
  complete. Add transition fixtures before the guards: default-running blocks entry to macos-user;
  a harness-started default is stopped and admitted into macos-user; workload-machine-running blocks
  return to Podman; and workload-machine-stopped with a live lease still blocks return to Podman.
  Pin that every refusal names the existing recovery command and that no stop is sent for an
  unowned machine.
- **Fence:** Edit only Appendix A in `docs/research/macos-backend-performance.md`. Do not alter the
  measured [§8 tables](macos-backend-performance.md#8-results), production Go/Nix code, CI workflows, or [`macos-vm-runtime-comparison.md`](macos-vm-runtime-comparison.md).
- **Commit:** `test(bench): add Podman applehv arm to macOS backend harness`

### Task b2: File the two unresolved benchmark defects without implementing either fix

- **After:** none
- **Seat:** docs
- **Waits on questions:** none
- **Scope:** `docs/intake/item-idea-*.txt`, `docs/research/macos-backend-performance.md`
- **Verify:** `scripts/vantage-check.sh check --strict docs/research/macos-backend-performance.md` and
  inspect each new intake file as plain text. If current-tree code appears to have fixed either case,
  run only that case's focused native/unit reproducer before recording an already-fixed disposition.
- **Criteria:**
  - **c1:** Defect 3 is filed as one saved intake item stating that one workspace cannot alternate
    from Apple Container to `macos-user` and back: include the `.yolo/home` real-directory
    (`darwin_home_layout`) and symlink (`.claude-shared-credentials`, errno 17) failures, the fact
    that `yolo check` reported neither, the 2026-10-02/03 evidence, and the concrete reproduction
    path. Do not prescribe the eventual ownership/layout migration here.
  - **c2:** Defect 4 is filed separately, not hidden in c1: an inert Apple Container `openai-auth`
    loophole is still launched as an in-jail `openai-auth-broker` and attempts Podman's
    `host.containers.internal` DNS name. Include the launch notice, daemon log text, affected path,
    and the distinction between noise and refusal/failure.
  - **c3:** Each intake file is one defect, has no generated implementation assumptions, and names a
    reproduction plus expected/actual behavior. The research defect list links to the filed paths (or
    records a current-tree fixing commit with evidence) and no longer says the defect is merely
    unfiled.
- **Settled, do not re-open:** The observed facts and original severity in [§8](macos-backend-performance.md#8-results) are the filing seed;
  this task neither designs cross-backend home migration nor changes loophole startup policy.
- **Fence:** Add only saved-idea intake text plus links/status in the research document. Do not modify
  production code or create a design decision in the intake files.
- **Commit:** `docs(research): file backend switching and inert broker defects`

### Task b3: Run the current-tree protocol and owed checks on one Apple Silicon Mac

- **After:** b1
- **Seat:** test-run
- **Waits on questions:** none
- **Scope:** no repository writes; maintainer's Mac and a new scratch benchmark results directory
- **Verify:** Supply one artifact bundle containing `results.md`, `env.txt`, `config-dump.txt`, raw
  logs, `launch.tsv`, `times.tsv`, `memory.tsv`, disk output, `go-test.*.txt`, stock-image timing
  spans, Podman/Apple Container versions, the two-jail check transcript, and separate M11/M12 raw
  output for both developer-tool states. Record `podman info --format '{{.Host.Security.Rootless}}'`
  and the result's macOS/VZ provider evidence with the bundle.
- **Criteria:**
  - **c1:** Run Appendix A's full protocol on the same Apple Silicon Mac and released current-tree
    commit from a real terminal, with the runner stopped and the preflight's no-other-jail/process
    conditions satisfied. Use the Podman and macos-user phases serially (never with both Podman VMs
    active), with a recorded `podman machine list --format json` checkpoint between them; the
    complete backend set remains `container macos-user podman native`. Use container 1.5.0 or later
    and the machine's `applehv` Podman `podman-machine-default`; capture model, macOS, CPU, memory,
    yolo, container, Podman, power, runner, endpoint-security, and developer-tool state.
  - **c2:** In the Apple Container run, verify the [auto-capture implementation decisions](../reference/program-delivery/rulings.md#decision-ledger) end to end: the first fresh launch
    stores claude, codex, and agy (or records the documented first-failure backoff), later fresh
    launches do no repeat installer capture, and attach performs none. Keep the stock tag intact;
    report whether warm launches skip the no-op `image.nix_build` span and include the stock-tag
    warm fresh/attach timings.
  - **c3:** Run M8 for every applicable backend and retain package counts and raw test logs. The
    macos-user run must show the `MISE_TRUSTED_CONFIG_PATHS` fix took effect; runs that cannot be
    compared because package sets differ remain explicit rather than being averaged away.
  - **c4:** Run M11 and M12 twice on the native/macos-user side with the invoking terminal excluded
    from, then included in, the macOS developer-tool setting, changing no other machine or software
    state. Preserve raw per-run values and identify the terminal app; do not diagnose XProtect from a
    timing result alone.
  - **c5:** After the main run, execute [§7](macos-backend-performance.md#7-found-on-the-way-two-apple-container-jails-may-mount-one-ext4-disk)'s two-workspace procedure on container 1.5.0 or later and
    record both `/mise` mounts or the second launch's exact refusal. Also record cleanup and confirm
    no benchmark jail/Podman machine was left running contrary to ownership recorded by b1.
  - **c6:** If the maintainer, Apple Container, macOS account, Podman machine, or physical Mac is
    unavailable, stop with `OBSTACLE: access` naming the missing Mac-host prerequisite/artifact;
    never substitute Linux output, prior CI logs, or source predictions for c1–c5.
- **Settled, do not re-open:** No agent sessions or model calls run in the benchmark, and the native
  control uses macos-user's darwin floor when present. The item measures; it does not choose a
  backend or change a default.
- **Tests first:** The complete preflight and warm-up must pass before starting timed phases. A failed
  warm-up invalidates that backend's run; do not patch expected timings or continue with partial
  results hidden as successes.
- **Fence:** Do not edit the repository or production runtime during the benchmark run. Changes found
  during the run become new filed evidence, not silent hot fixes in this item.
- **Commit:** none (test-run seat; no repository edit)

### Task b4: Record the new Mac evidence and close the benchmark's owed follow-ups

- **After:** b2, b3
- **Seat:** docs
- **Waits on questions:** none
- **Scope:** `docs/research/macos-backend-performance.md`, `docs/research/macos-backend-performance-plan.md`, `docs/reference/macos-no-vm-direction.md`
- **Verify:** Check every number against b3's raw artifacts, re-extract and syntax-check Appendix A,
  run `scripts/vantage-check.sh check --strict` on all three changed documents.
- **Criteria:**
  - **c1:** [§8](macos-backend-performance.md#8-results) retains the 2026 results and adds a separate,
    dated current-tree run with exact Mac/runtime/yolo versions, all M1–M13 results supplied by b3,
    package-count caveats, Podman shared-VM caveat, developer-tool-state rows, and links/paths to the
    retained artifact bundle. Every new figure is `MEASURED`; source-based interpretation is explicitly
    `INFERRED`.
  - **c2:** The Apple Container launch section records auto-capture and stock-tag outcomes, M8 records
    the macos-user trust fix, M11/M12 compares the two developer-tool states without asserting cause,
    and [§7](macos-backend-performance.md#7-found-on-the-way-two-apple-container-jails-may-mount-one-ext4-disk) records the container 1.5.0+ two-jail result. Contradicted or unresolved old predictions
    remain visible as dated evidence rather than being overwritten.
  - **c3:** The standing comparison in
    [`macos-no-vm-direction.md`](../reference/macos-no-vm-direction.md#what-the-numbers-bear-on) is
    updated from the new measured run and includes Podman through yolo in its existing measurement
    table; the three-axis direction and the `MB-D9` rulings remain unchanged.
  - **c4:** The research frontmatter `next:` no longer lists completed b1–b3 work. This plan records
    task states, points at the measured artifact, and identifies only genuinely external or newly
    discovered follow-ups. Both documents continue to say that speed does not by itself choose a
    macOS backend.
- **Settled, do not re-open:** the tool-disk and direction decisions in the [research decision ledger](macos-backend-performance.md#10-decision-ledger), the [auto-capture decisions](../reference/program-delivery/rulings.md#decision-ledger), and the product rule that macos-user and a VM container path both continue. Do not turn benchmark findings into backend implementation work in this documentation closure.
- **Fence:** Documentation only. Preserve Appendix A's one executable block and do not modify the
  b2 intake evidence while recording results.
- **Commit:** `docs(research): record completed macOS backend benchmark follow-ups`
