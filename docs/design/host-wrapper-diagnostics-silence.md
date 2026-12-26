---
title: "Host wrapper diagnostics: silence on unchanged launches vs. `OQ-RO3`"
date: 2026-12-18
status: accepted
stage: DECIDED
planning-actions: none
next: "Nothing to build. Reopen only if the owner overturns HWD-D1 or amends P4."
tags: [design, host, wrappers, diagnostics, report-tiers]
summary: "Settles `YOLO-JAIL-11` with no code change. A host wrapper already sends yolo's own lines to stderr, and already prints no routine progress or in-sync line when nothing needs doing. Disclosures, provenance and warnings stay visible under `report-tiers.md` P4 / `OQ-RO3`; a program that must print none of them opts out of its wrapper."
vantage:
  status-chip: true
---

# Host wrapper diagnostics: silence on unchanged launches vs. [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)

**Status:** 2026-12-26. Settled by the designer under standing rulings; no code change. Verified against `736ee96df`.

> **In short.** A wrapped launch with nothing to do is already as quiet as the standing rulings allow: it prints what the launch discloses, where the program came from, and what is wrong, and nothing else.

**Why it matters.** Wrappers put host programs on the `PATH`, so they run again and again in scripts, subshells and prompts, where a routine stderr line is noise and can trip a caller that inspects stderr. The disclosures are different: they are what [`OQ-TP9`](../reference/trust-paths.md#OQ-TP9) kept when it deleted the approval gate.

**Cost.** A wrapped program keeps printing its disclosures on every launch. One that must print nothing gives up its wrapper, and the profile and credentials the wrapper delivers.

**Start at [§2](#2-what-a-settled-launch-prints)**, the table of what prints and what does not.

**Needs your ruling:** None.

**Reads with:** [`report-tiers.md`](../reference/report-tiers.md) (P4 and [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)), [`host-apply-staleness.md`](../reference/host-apply-staleness.md) (the host launch gate), [`perf-logging.md`](../reference/perf-logging.md#the-host-notch) (timing at the host), [`host-agent-environment.md`](../reference/host-agent-environment.md) (wrappers and their opt-out).

---

## 1. The request and its terms

`YOLO-JAIL-11` is an operator request with two halves: host wrapper diagnostics go to stderr only, and they stay silent when nothing changed.

- A **wrapper** is the generated script that puts a pack's program on the host `PATH`. It runs `yolo host -- <bin>`. This doc covers that form, launched as the user's own account.
- A **disclosure** names host access or behavior this launch has. **Provenance** says where something came from. **Progress** says a slow step is still running. [`report-tiers.md`](../reference/report-tiers.md#the-tiers) owns these words.
- The **host launch gate** is the check, defined in [`host-apply-staleness.md`](../reference/host-apply-staleness.md), that compares the agent config files in the home with what the packs would render now.
- A **settled launch** *(coined here)* is a wrapped launch that finds nothing to do. It is not a launch identical to the previous one, and yolo keeps no record of earlier output to compare with. All of these hold:
  1. **No preparation is due.** No pack, patched extension, program or pre-launch refresh needs fetching, building or installing.
  2. **The host launch gate is off, or finds the home in sync** ([below](#when-the-gate-is-off)).
  3. **Every step that has a progress line finishes within one second**, the progress grace period (`perf.SlowSpanThreshold`).
  4. **Timing is not being recorded.** `perf_logging`, `YOLO_TIMING` and `YOLO_VERBOSE` are all off, and neither `--timing` nor `--verbose` was typed.

### When the gate is off

The gate does nothing and prints nothing in any of three cases:

- the process is already inside a jail;
- **the effective `host_apply_on_launch` value is false**;
- the effective `host_management` value is `none`, which is also what an unset key means.

> [!WARNING]
> An unset `host_apply_on_launch` does not mean the gate is off. Unset, it takes the value of `host_wrappers` ([OQ-1](../reference/host-apply-staleness.md#why-its-this-way)), which is itself on by default when the user config says `host_management: own`, and on when `host_wrappers` is a map. So for a wrapped launch under `host_management: own`, the gate is **on** unless `host_apply_on_launch` is explicitly `false`.

The default is read in `hostApplyOnLaunchValue` ([`hostapplyonlaunch.go`](../../internal/config/hostapplyonlaunch.go)) and `hostWrappersValue` ([`hostwrappers.go`](../../internal/config/hostwrappers.go)). Under `own`, then, a settled launch is normally quiet because the gate looked and found the home in sync, not because it was off. With wrappers on but `host_management` unset or `none`, the gate is silent because there is no render to check.

## 2. What a settled launch prints

**Stdout belongs to the program.** `hostLaunch` ([`host.go`](../../internal/cli/host.go)) writes its own lines to stderr and hands stdout to the program it runs. The gate writes its prompts to stderr too ([`hostapplygate.go`](../../internal/cli/hostapplygate.go)).

| Kind of stderr line | On a settled launch | Otherwise |
| :--- | :--- | :--- |
| Progress, such as `Composing the launch…` ([`hostphaseprogress.go`](../../internal/cli/hostphaseprogress.go)) | Silent | Prints once its step passes the grace period |
| Host launch gate | Silent | `yolo host: synchronized host configuration (…)` when it changed something, with a line for each path it retired or left for you to decide |
| Timing ([`hosttiming.go`](../../internal/cli/run/hosttiming.go)) | Silent: with recording off there is no collector, so no measured step can print a `took …` line, whether or not it has a progress line | With recording on, a `took …` line for a measured step over one second that no progress line covered, then the report or the name of the log file |
| Disclosures: profile and credential routing, launch flags added, model menu, services started | **Prints each one that applies** | Same |
| Provenance: `yolo host: starting <bin> (<origin>, <path>)`, and the build of each patched extension the program loads | **The `starting` line always prints; an extension line prints when one is loaded** | Same |
| Warnings about a condition that still stands: a missing dependency, a config file yolo cannot write, a leftover file you edited | **Prints while the condition stands** | Same |

Two limits on reading this table:

- **"Prints on every launch" does not mean "prints the same text".** The line for a started service carries its process ID, which is new each time.
- **A home waiting on a decision is not settled.** If you have not answered whether yolo may adopt a file of yours, the gate has something to say on each launch until you do.

**The log is not a full copy of stderr.** Lines written through the launch's log writer also go to `~/.local/share/yolo-jail/logs/host-launch.log` ([the launch stream](../reference/report-tiers.md#the-launch-stream)). Lines printed before that log opens do not, such as usage errors and the earliest refusals. Neither does the program's own stderr.

## 3. What the standing rulings leave open

Nothing. Each way to answer the second half of the request is either refused or already in place:

- **Print nothing when the disclosures match the last launch's: refused.** [P4](../reference/report-tiers.md#principles) says disclosures are never suppressible, and that the decision progress and provenance report *"stays visible on every launch"*. [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) rules *"No quiet flag for the launch, ever"*. An operator request does not overturn either. It would also need stored state whose only job is to hide disclosures, plus a rule for which parts of a line count as a change, since a process ID always differs.
- **Silence only routine progress and in-sync lines: already so.** [§2](#2-what-a-settled-launch-prints) leaves no such line to remove.
- **Drop the `starting` line: refused.** It is provenance under P4, and it is what lets a slow start be blamed on the program rather than on yolo.
- **Run a program with no yolo output at all: already possible, per program.** Setting `host_wrappers.<name>` to `false` in user config, or `host_wrapper = false` in the pack, removes that program's wrapper ([`OQ-HW1`](../reference/host-agent-environment.md#OQ-HW1), [`OQ-HW2`](../reference/host-agent-environment.md#OQ-HW2)). The name then runs the user's own copy, without yolo. This suits a helper command that needs nothing from yolo, not an agent that relies on its profile or credentials.

### What must stay true

- Yolo's own lines from a wrapped launch never go to stdout.
- A settled launch prints no progress, gate or timing line.
- No flag, environment variable or stored fingerprint hides a disclosure, the `starting` line or a standing warning.

### What this does not cover

Launches with flags before the `--` (such as `--update`, which asks for work and reports it), launches as the separate yolo account, jail launches, and anything the wrapped program prints itself.

## 4. Decision Ledger

| ID | Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-HWD1"></a>[`OQ-HWD1`](#OQ-HWD1) | Should wrappers stay silent on stderr when nothing changed? Closed by [HWD-D1](#HWD-D1), not by an owner ruling. | 2026-12-26 | [§3](#3-what-the-standing-rulings-leave-open) | No change needed |
| <a id="HWD-D1"></a>[HWD-D1](#HWD-D1) | *Designer's decision, applying P4 and [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way); the owner may overturn it.* Keep today's behavior: yolo's lines on stderr, no routine line on a settled launch, and disclosures, provenance and standing warnings always visible. Add no quiet mode and no stored fingerprint. A program that must print nothing opts out of its wrapper. | 2026-12-26 | [§2](#2-what-a-settled-launch-prints), [§3](#3-what-the-standing-rulings-leave-open) | Already in the tree at `736ee96df` |
