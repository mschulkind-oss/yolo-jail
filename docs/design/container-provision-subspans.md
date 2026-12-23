---
title: "The container launcher should read the provisioning timings the jail already writes"
date: 2026-12-23
status: accepted
stage: DECIDED
planning-actions: none
next: "Build the behavior in sections 2 to 4 under the filed request, on a base that contains 1936e3346"
tags: [observability, timing, tracing, startup, perf, provisioning]
summary: "Attributes a container launch's provisioning time by reading the stage's existing provision-perf.log into container.provision.<phase> spans, and by timing the four steps that file does not cover yet."
---

# The container launcher should read the provisioning timings the jail already writes

**Status:** 2026-12-23. Nothing in this design is built. Checked against `main` at `2068dd8f6`.

> **In short.** The provisioning stage already writes how long most of its steps took. On a
> container launch nobody reads that file, so the whole stage shows as one opaque number.

**Why it matters.** In trace `25435b6ca0` (2026-12-10), `container.provision` took 21.85 s and
nothing in the record said which step spent it.

**The shape.** The jail appends one line per step, the launcher clears the file before the boot,
and reads it back when the first session ends.

**Cost.** Eight more span names, and two more `date` calls for each newly timed stage step.

**Needs your ruling:** None. Every decision here is the designer's, made from an operator request;
the owner may overturn any row of the [Decision Ledger](#6-decision-ledger).

**Reads with:** [`perf-logging.md`](../reference/perf-logging.md) (the spans that exist, and the
rule that timing never changes a launch) and [`startup-tracing.md`](startup-tracing.md) (the trace
these spans land in).

The build is carried by the filed request, so `planning-actions: none` keeps this document from
creating a second item for the same work.

---

## 1. What exists

The **provisioning stage** is the shell script the jail's first session runs before its command.
It prunes the tool store, runs `mise install`, refreshes tool skills, creates the workspace's
Python environment, then runs the generated **bootstrap** script. The bootstrap refreshes the font
cache, installs any Node version a program needs, and installs each declared program.

Since `1936e3346` the stage appends its timings to `<workspace>/.yolo/logs/provision-perf.log`,
one tab-separated line per step:

```text
<phase>	<program>	<duration_ms>	<exit status>
```

| Step | Timed today | Read by a macos-user launch | Read by a container launch |
| :--- | :--- | :--- | :--- |
| `mise install` | yes, `mise_install` | yes | no |
| Tool skills | yes, `tool_skills` | yes | no |
| Bootstrap, whole script | yes, `bootstrap` | yes | no |
| Each program's install | yes, `launcher_install` | yes | no |
| Store prune | no | not run there | no |
| Python environment | no | not run there | no |
| Font cache | no | no | no |
| Node versions | no | no | no |

Three facts correct the request's wording:

- **`boot.log` carries prose, not timings.** The launcher reads boot timings from the jail home's
  `.yolo-perf.log`, and the stage's step timings are in `provision-perf.log`.
- **Reconciling installed programs is not part of the stage.** It runs earlier, in the boot, and is
  already recorded as `container.boot.reconcile_installed_programs`. The program work inside the
  stage is each program's install.
- **The container launcher never clears `provision-perf.log`**, so it holds lines from every
  earlier launch of the workspace.

## 2. The spans

`container.provision` keeps its name, its source and its value. Beside it, a container launch
records one completed span per timed step:

| Span | Covers |
| :--- | :--- |
| `container.provision.store_prune` | removing dangling tool-store links |
| `container.provision.mise_install` | `mise install` |
| `container.provision.tool_skills` | the tool-skills refresh |
| `container.provision.venv_precreate` | creating the workspace's Python environment |
| `container.provision.bootstrap` | the whole bootstrap script |
| `container.provision.font_cache` | the font-cache refresh, inside the bootstrap |
| `container.provision.node_floors` | all Node version checks and installs, inside the bootstrap |
| `container.provision.launcher_install` | one program's install, inside the bootstrap; one span per program |

These eight are every major phase of the stage. The first five run one after another. The last
three are inside `bootstrap`, and program installs run at the same time as each other, so the eight
durations do not add up to `container.provision`.

Each span carries the attributes the macos-user launch already uses: `phase`, `rc`, and `program`
on `launcher_install`. The spans have no parent span, because `container.provision` is itself
recorded after the fact and has no identity to point at.

## 3. Writing the timings

The four untimed steps append lines in the existing format, with the phase names above and `-` as
the program. The existing rules hold for them:

- A step's exit status is unchanged, including the status that refuses the launch.
- A line that cannot be written is dropped silently.
- With no timing file named in the environment, nothing is written.
- A step that is skipped because an earlier one failed writes no line. `node_floors` writes one
  line even when no program needs a Node version; its exit status is 1 when a required Node version
  could not be provided, and 0 otherwise.

Stage steps keep their whole-second resolution, so a step shorter than a second can read as 0 s or
1 s. That is enough to attribute a stage of many seconds, and it keeps one timer for both backends.
Steps inside the bootstrap use its existing millisecond clock.

## 4. Reading the timings

**When.** Only when the launch records timings, and only on a fresh container launch. An attach
runs no stage and records nothing.

1. Before the keeper starts, where the launcher notes the boot log's last block, it removes
   `provision-perf.log`. A missing file counts as removed. If the removal fails, no step spans are
   recorded for this launch, so an old line is never reported as new.
2. When the first session ends, and only if `container.provision` was recorded, it reads the file
   and records the spans in file order, on success and failure alike.

**The jail can write this file, so it is untrusted input.** It is opened the way the launcher opens
the boot timings: beneath a root on the workspace's `.yolo`, regular files only, at most the last
1 MiB. The removal goes through the same root and removes a link rather than its target. A line is
dropped unless all of these hold:

- it has exactly four fields, and the phase is one of the eight;
- the duration is a whole number of milliseconds from 0 to 24 hours, and the exit status is a whole
  number;
- the program is `-`, except on `launcher_install`, where it is 1 to 64 letters, digits, or
  `. _ + @ -`.

Only the first 80 valid lines are recorded, the limit already set for timings read from a jail. A missing file,
or one with no valid line, leaves `container.provision` alone, as today.

**One parser and one phase list serve both backends**, in the package that already owns the file's
name and format. The bootstrap is shared, so a macos-user launch then also records
`macos_user.provision.font_cache` and `macos_user.provision.node_floors`. Its other behavior does
not change.

**Terminal output does not grow.** A slow stage still prints its one
`container.provision took …` line. The step spans are left out of that notice, as boot steps are.

## 5. What done looks like

1. With `--timing`, a fresh container launch lists the steps that ran as
   `container.provision.<phase>`, beside an unchanged `container.provision`. The host perf log and
   the launch's trace carry them too.
2. A second launch reports only its own steps.
3. A stage that refuses the launch still reports the steps that ran.
4. Malformed, oversized, linked or stale input records nothing false and never affects the launch.
5. Tests in `internal/cli/run/jailperf_test.go` drive a whole launch, so removing either the clear
   or the read fails them. Tests in `internal/entrypoint` run the generated bootstrap and check its
   new lines, and tests in `internal/provision` cover the shared parser and the two newly timed
   stage steps.
6. [`perf-logging.md`](../reference/perf-logging.md) lists the new spans and their source file.

**Not covered:** making the stage faster, timing individual `mise` tools, finer resolution for
stage steps, and any new flag, config key or environment variable.

## 6. Decision Ledger

Each row is a designer decision from an operator request, 2026-12-23, and the owner may overturn it.

| ID | Decision | Rejected alternative | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="CPS-D1"></a>`CPS-D1` | Read the stage's existing `provision-perf.log`. | New lines in `.yolo-perf.log` or `boot.log`: a second record of timings the stage already writes. | [Section 1](#1-what-exists) | — |
| <a id="CPS-D2"></a>`CPS-D2` | Record the eight named phases, timing the four that are untimed. | Only the four already timed: the Python environment and Node installs would stay unattributed. | [Section 2](#2-the-spans) | — |
| <a id="CPS-D3"></a>`CPS-D3` | Clear the file before the boot, and record nothing if that fails. | Telling launches apart by file position: the file would grow with every launch. | [Section 4](#4-reading-the-timings) | — |
| <a id="CPS-D4"></a>`CPS-D4` | Share one parser and one phase list across both backends. | A second copy for containers: the two lists would drift. | [Section 4](#4-reading-the-timings) | — |
| <a id="CPS-D5"></a>`CPS-D5` | Leave step spans out of the slow-step terminal notice. | One line per slow step: up to eight or more lines as the session closes. | [Section 4](#4-reading-the-timings) | — |
