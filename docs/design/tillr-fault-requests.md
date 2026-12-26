---
title: "A request to fix tillr cannot be built here, so how should it end?"
date: 2026-12-26
status: accepted
stage: DECIDED
planning-actions: none
next: "The operator session reports the 2026-12-26 stale-base case to tillr, then closes the request that raised it (section 4). Nothing is built in this repository."
tags: [design, tillr, queue, process]
summary: "A queued request whose only fix is in tillr's source is reported to tillr and then closed, with the report named in the closing reason. Records the 2026-12-26 stale-base case behind the rule, and the tillr source that already avoids filing such requests in a repository like this one."
vantage:
  status-chip: true
---

# A request to fix tillr cannot be built here, so how should it end?

**Status:** 2026-12-26. Decided by the designer; the owner may overturn it. No code in this repository
changes. The report to tillr has not been filed. Evidence was read at `2f41a7f7b`.

> **In short.** Report the fault to tillr, then close the request here. Nothing committed to this
> repository can satisfy it, so keeping it queued only sends more workers to the same dead end.

**Why it matters.** The request that prompted this page went through a classifier, a design run and an
escalation, and none of them could end it.

**Cost.** This queue does not show when tillr ships the repair. The report does.

**Start at [§4](#4-how-the-request-ends)**, the procedure.

**Needs your ruling:** None.

**Reads with:** [`roadmap.md`](../plans/roadmap.md) (where the remaining external step is listed).

---

## 1. Terms

- **tillr**: the external work-queue tool that runs this repository's queued work. It is not part
  of yolo-jail.
- **Drain**: tillr's loop that hands queued items to workers and lands their commits.
- **Lane**: the Git worktree and branch the drain gives one item.
- **Hold**: the drain's record that an item is stopped until something changes.
- **Operator session**: the session that watches the queue. It is not a lane.
- **Tillr-fault request** *(coined here)*: a queued request in this repository whose only possible
  fix is a change to tillr's source. A request to change this repository's own tillr configuration
  is not one, because that can be built here.

## 2. The case that exposed the gap

On 2026-12-26 this queue held a request to "diagnose and fix the underlying drain/machinery fault so
stale-base clears automatically".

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

## 3. What belongs to tillr

Both points come from the tillr source delivered to this jail beside its 2026-12-20 documentation
snapshot. **The running build was not compared with that source**, and the report must say so.

- **The conflict.** A replay that hits a conflict puts the lane back and holds the item. Other drain
  paths return a rebase conflict to the worker that wrote the commit. The change to ask for is that
  same return here, with the conflicting files named and the lane's original commit kept.
- **The filing.** The wording quoted in [§2](#2-the-case-that-exposed-the-gap) is the drain's own
  template. In the delivered source the drain files it only when the repository contains
  `tools/tillr-drain`, and a tillr test covers a repository without it. This repository has no such
  directory, and that source's list of holds that trigger a filing does not include `stale-base`.
  So that source would not have filed this request. The report should ask which build did, or
  whether something else copied the wording.

If the running build gains that check, the drain stops filing these requests here. People and
other sessions can still file one, so the ending below is still needed.

## 4. How the request ends

1. **Diagnose.** The seat that meets a tillr-fault request writes in its report what was observed,
   what tillr would have to change, and what was not verified. It changes no code here.
2. **Report.** The operator session reports the fault to tillr. If a report of the same fault is
   open, it adds the new case there.
3. **Check the held item.** The drain can record that a held item waits on the request filed about
   it, and in the delivered source closing an ordinary request does not release that item. If the held
   item is still stopped, the operator session follows that item's own recovery text before closing
   the request.
4. **Close.** The operator session closes the request, and the closing reason names the report.

**When a step fails:**

- If the report cannot be filed, the request stays open and is not sent to another worker. It is never
  closed without a report.
- If the fault returns after tillr ships a repair, it gets a new report that names the earlier one.
- If part of a request can be built here, that part is ordinary work. Only the tillr part is reported.

**A lane never does steps 2 to 4.** Lanes may write only to their own worktree.

**Done looks like:** every closed tillr-fault request names a report in its closing reason, and no held
item is left waiting on a closed request.

## 5. Why this ending

The owner's standing instructions to agents already send faults in tools like tillr to the tool's own
project, and keep this repository's queue for work this repository owns. They do not say what happens
to a request that is already queued here. Closing it once it is reported is the designer's reading of
them, not an owner ruling.

This is a written procedure, the weakest kind of fix. The structural fix is the drain's own check in
[§3](#3-what-belongs-to-tillr), and it can only be made in tillr.

| Alternative | Verdict |
| :--- | :--- |
| Report it, and keep it held until the repair runs here | Rejected: someone must notice the new build and close it, and the report already tracks the repair |
| Build it from here in a tillr checkout | Rejected: lanes would need write access to a second repository that has its own queue |
| Commit a write-up here and count the request as fixed | Rejected: the item would read as done while the fault remains |
| Send the request back to a build worker unchanged | Rejected: no tracked file can satisfy it, so it blocks again |
| Add the rule to [`AGENTS.md`](../../AGENTS.md) | Rejected: every session would load a rule for a rare case that tillr's own check should remove |

## Decision Ledger

These are the designer's decisions, and the owner may overturn them. `Built` is `n/a` because nothing
here is built in this repository.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-TFR1"></a>[OQ-TFR1](#OQ-TFR1) | *Designer decision.* A tillr-fault request is reported to tillr, then closed with the report named in the reason | 2026-12-26 | [§4](#4-how-the-request-ends) | n/a |
| TFR-D1 | *Designer decision.* The operator session reports and closes; a lane only diagnoses | 2026-12-26 | [§4](#4-how-the-request-ends) | n/a |
| TFR-D2 | *Designer decision.* A held item that is still stopped is recovered before the request about it is closed | 2026-12-26 | [§4](#4-how-the-request-ends) | n/a |
