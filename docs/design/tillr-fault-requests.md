---
title: "A request to fix tillr cannot be built here, so how should it end?"
date: 2026-12-26
status: draft
stage: DESIGN
next: "Rule OQ-TFR1 — how a queued request about a tillr fault leaves this repository's queue"
tags: [design, tillr, queue, process]
summary: "The tillr drain files requests to repair its own faults into the queue of whichever repository it is serving. This repository tracks tillr's configuration and none of its source, so no worker can build such a request and no recorded rule says how it ends. Records the 2026-12-26 stale-base case that exposed the gap and asks the owner one question (OQ-TFR1)."
vantage:
  status-chip: true
---

# A request to fix tillr cannot be built here, so how should it end?

**Status:** 2026-12-26 — drafted by the design seat while answering a filed request. No process or
code has changed. Evidence was read at `cad0ed329`, plus the later trunk commit `b7508f55c`.

> **In short.** A queued request whose only fix is in tillr should leave this queue once the fault is
> reported to tillr, because nothing committed here can satisfy it.

**Why it matters.** Such a request blocks at every seat. The one that prompted this page went
through a classifier, a design run and an escalation, and none could end it.

**Cost.** Under the recommended answer, this queue stops tracking when tillr ships the repair.

**Start at [§2](#2-the-case-that-exposed-the-gap)** — the worked case.

**Needs your ruling:** [OQ-TFR1](#OQ-TFR1).

**Reads with:** [`roadmap.md`](../plans/roadmap.md) (where this question is routed).

---

## 1. Terms

- **tillr** — the external work-queue tool that runs this repository's queued work. It is not part
  of yolo-jail.
- **Drain** — tillr's loop that hands queued items to workers and lands their commits.
- **Lane** — the Git worktree and branch the drain gives one item.
- **Hold** — the drain's record that an item is stopped until something changes.
- **Tillr-fault request** *(coined here)* — a queued request in this repository whose only possible
  fix is a change to tillr's source. It is not a request to change this repository's own tillr
  configuration, which can be built here.

## 2. The case that exposed the gap

On 2026-12-26 the drain filed a request here to "diagnose and fix the underlying drain/machinery
fault so stale-base clears automatically". Its words name an earlier investigation of the same hold.

**What this repository owns.** [`.tillr.toml`](../../.tillr.toml) names the commands the drain calls,
and [`gate-policy.json`](../../config/tillr/gate-policy.json) sets landing policy. Neither controls how
a stale lane is recovered, and no drain source is tracked.

**What happened to the lane:**

1. The lane held two commits. Trunk already had the first as `1d2996db4`; the second was not on trunk.
2. The second commit also repaired tests in three files. Trunk commit `cad0ed329` had meanwhile made
   the same repairs with different comments, so replaying the lane onto it conflicts in:
   - [`launchinputmcp_provenance_test.go`](../../internal/cli/run/launchinputmcp_provenance_test.go)
   - [`brewlauncher_test.go`](../../internal/entrypoint/brewlauncher_test.go)
   - [`programcompatibility_test.go`](../../internal/entrypoint/programcompatibility_test.go)
3. The drain held the item. The hold's recovery text said to rebase the lane and resolve any
   conflict, and warned that a retry alone would raise the hold again.
4. The work later landed as `b7508f55c`, without the lane's edits to those three tests. **Nothing is
   waiting on this hold now.** Git does not record who or what resolved the conflict.

**What remains is a tillr behavior.** In the tillr source delivered with its 2026-12-20
documentation snapshot, a replay that hits a conflict puts the lane back and holds the item. Other
drain paths return a rebase conflict to the worker that wrote the commit. The change to ask tillr
for is that same return here, with the conflicting files named and the lane's original commit kept.
The running build was not compared with that source, so the report should say so.

## 3. What does not change

- A request to change this repository's own tillr configuration is ordinary work and is built here.
- A lane never reports to tillr or closes its own item. Lanes may write only to their own worktree.
- Closing a tillr-fault request does not release the item that was held. That item keeps its own hold
  and its own recovery text.
- This page proposes no change to yolo-jail's code.

## 4. The proposed ending

This is the designer's proposal under option A of [OQ-TFR1](#OQ-TFR1), and the owner may overturn it.

1. The seat that meets a tillr-fault request writes the diagnosis in its report: what was observed,
   what tillr would have to change, and what was not verified.
2. The operator session, meaning the session that watches the queue and is not a lane, reports the
   fault to tillr. If a report of the same fault is open, it adds the new case there.
3. The same session closes the item, and the reason names the report.

If the report cannot be filed, the item stays open; it is never closed without one. If the fault
returns after tillr ships a repair, it gets a new report that names the earlier one.

**Done looks like:** every closed tillr-fault request names a report in its closing reason, and none
is dispatched to a build worker.

| Alternative | Verdict |
| :--- | :--- |
| Commit a write-up here and count the request as fixed | Rejected: the item would read as done while the fault remains |
| Send the request back to a build worker unchanged | Rejected: no tracked file can satisfy it, so it blocks again |
| Stop the drain filing these requests here | Not available here: that is itself a change to tillr, and can be asked for in the report |

## Open Questions

1. 💬 **OQ-TFR1: When the queue holds a request that only a tillr change can fix, how should it end?**

   You open the yolo-jail queue and find a request to fix the drain's handling of a stuck lane. The
   stuck work has since landed, but tillr can still stop the same way. Every worker given the request
   stops, because the code is in another repository. Nothing says whether to close it, keep it or
   build it elsewhere. Two such requests are known here; older ones were not counted.

   - **A — Report it to tillr, then close it.** You see a closed item whose reason names the report.
     This queue no longer shows when the repair ships.
   - **B — Report it, and keep it held until the repair is running here.** You see one held item per
     fault. Someone must notice the new build and close it.
   - **C — Build it from here in a tillr checkout.** You see a tillr commit made by a yolo-jail lane.
     Lanes would need write access to a second repository that has its own queue.

   <!-- vantage: question id=OQ-TFR1 leaning="A (Report it to tillr, then close it) — the repair is tracked where it can be built, and a held item here would only wait." -->

   _Leaning:_ A (Report it to tillr, then close it) — the repair is tracked where it can be built, and a held item here would only wait.

   **Answer:**
   > _(empty — fill in when decided)_
