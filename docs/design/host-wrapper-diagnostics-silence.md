---
title: "Host wrapper diagnostics: silence on unchanged launches vs. `OQ-RO3`"
date: 2026-12-18
status: draft
stage: DESIGN
next: "Owner ruling on OQ-HWD1"
tags: [design, host, wrappers, diagnostics, report-tiers]
summary: "Evaluates whether `yolo host -- <bin>` wrappers may stay silent on stderr when nothing changed, weighing operator ergonomics (`YOLO-JAIL-11`) against standing non-suppressible launch disclosure rulings (`report-tiers.md` P4 / `OQ-RO3`)."
vantage:
  status-chip: true
---

# Host wrapper diagnostics: silence on unchanged launches vs. [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)

**Status:** 2026-12-18. Draft proposal prompted by `YOLO-JAIL-11`; nothing built. Verified against `44988a179`.

> **In short.** `yolo host -- <bin>` already keeps stdout clean for the wrapped program by sending every yolo diagnostic to stderr (`internal/cli/host.go` `hostLaunch`/`hostExec`), so only the second half of `YOLO-JAIL-11` — staying silent on stderr when nothing changed — collides with standing ruling [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) (*"a launch has no quiet mode; disclosures are never suppressible"*).

**Why it matters.** Programs shared onto the host via shims (`exec yolo host -- <bin>`) run repeatedly in scripts, subshells, and interactive prompts. Routine per-invocation stderr lines add visual noise and can trip callers that inspect stderr, while suppressing trust disclosures weakens the standing boundary in [`report-tiers.md`](../reference/report-tiers.md).

**Cost.** Relaxing `P4`/[`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) for host wrappers introduces a second disclosure rule (and state to define "unchanged"), whereas keeping `P4` strictly leaves routine disclosures printing on every wrapped invocation unless narrowed to non-disclosure progress lines.

**Needs your ruling:** [OQ-HWD1](#OQ-HWD1).

**Reads with:** [`report-tiers.md`](../reference/report-tiers.md) (standing P4 and [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)), [`host-agent-environment.md`](../reference/host-agent-environment.md) (host wrapper mechanics and `yolo host apply`).

---

## 1. What is already true vs. what needs a ruling

- **Stderr-only is already satisfied.** `hostLaunch` and `hostExec` in [`internal/cli/host.go`](../../internal/cli/host.go) write all yolo diagnostics to stderr and pass stdout directly to the wrapped program.
- **Silence when nothing changed collides with [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way).** Today, a wrapped launch still prints disclosures (profile warnings, credential routing, launch-flag injections, leftover-file notices) and render-sync/progress lines to stderr on every invocation.

## 2. Open questions

1. 💬 <a id="OQ-HWD1"></a>**OQ-HWD1: Should `yolo host -- <bin>` wrappers stay silent on stderr when nothing changed, and how should that interact with `report-tiers.md` P4 / [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)?**

   `YOLO-JAIL-11` asks for host wrapper diagnostics to go to stderr only (already true) and stay silent when nothing changed. Standing ruling [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) forbids quiet launches and makes trust disclosures non-suppressible.

   - **Option A — Keep `P4` / [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) strictly as ruled:** Every wrapped `yolo host -- <bin>` invocation continues printing its disclosures on stderr; users who want zero wrapper overhead use the shared-without-shim host mode instead.
   - **Option B — Amend `P4` for unchanged repeat host-wrapper launches:** A repeat `yolo host -- <bin>` invocation whose disclosures are identical to the previous launch prints nothing on stderr (changed disclosures still print; full text stays in logs). Requires defining and persisting the "unchanged" disclosure fingerprint.
   - **Option C — Narrow carve-out for non-disclosure lines only:** Keep trust disclosures (profile warnings, credential routing, launch-flag injections, leftover-file notices) printing on stderr per `P4`/[`OQ-RO3`](../reference/report-tiers.md#why-its-this-way), and silence only routine progress and in-sync render-check lines when nothing changed.

   <!-- vantage: question id=OQ-HWD1 leaning="Option C — silence routine progress and in-sync render lines on unchanged wrapper launches while keeping trust disclosures loud under P4/OQ-RO3." -->

   _Leaning:_ Option C — silence routine progress and in-sync render lines on unchanged wrapper launches while keeping trust disclosures loud under `P4`/[`OQ-RO3`](../reference/report-tiers.md#why-its-this-way).

   **Answer:**
   > _(empty — fill in when decided)_
