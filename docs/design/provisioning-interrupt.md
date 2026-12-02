---
title: "A Ctrl-C during provisioning is reported as an unwritable log"
date: 2026-11-06
status: in-review
stage: DESIGN
next: "Rule OQ-PLW1; the repair in internal/provision and internal/macosuser waits on it"
tags: [provisioning, diagnostics, happy-path, interrupts, logging]
summary: "When the provisioning stage is interrupted, the log writer is signalled with it, and the stage reports that the log could not be written and names permissions and disk space, neither of which was true when measured. One ruling decides how the stage tells an interrupted writer from a failed one."
---

# A Ctrl-C during provisioning is reported as an unwritable log

**Status:** 2026-12-02 (audited against `9b0d46ea8`): nothing built (`logFailure` in
`internal/provision/provision.go` still names both causes). Measured on a Mac on 2026-10-19: the
log was 6637 bytes, owned by the user, with 67 GiB free, and its last line was
`PROVISIONING FAILED (exit 141)`.

> **In short.** A log writer that stopped because the user interrupted the launch has not shown that
> the log is unwritable, so the stage should not say it is, and should not send the user to fix
> permissions or free disk space.

**Why it matters.** Each stop must name the easiest next step that keeps the user's trust
([`happy-path-principle.md`](../reference/happy-path-principle.md)). This one names two wrong steps,
and the same run then wrote its failure line into the log it had just called unwritable.

**Needs your ruling:** [OQ-PLW1](#OQ-PLW1).

**Reads with:** [`storage-and-config.md`](../reference/storage-and-config.md)
(where the provisioning log lives).

---

## 1. How the stage decides the log failed

The **provisioning stage** is the shell script `provision.Script` (in `internal/provision/provision.go`)
generates: it resets `<workspace>/.yolo/logs/startup.log` (`provision.StartupLog`), runs the setup
steps piped through `yolo internal log-append <ws> startup.log --tee`, and captures both sides of
that pipe (`PIPESTATUS`). The **log writer** is that `log-append` process (`internal/cli/logsink.go`).
When the setup exits non-zero, the script appends `PROVISIONING FAILED (exit $_prc)` through
`log-append`, checks for a Node-floor refusal (`RefusedStatus`, `78` → exits `StageRefusedStatus`,
`79`), and then checks whether the writer's status (`_plog`) was non-zero — never clearing `_plog`
even when that append succeeded. Any non-zero `_plog` prints *"Provisioning log could not be written:
… — repair workspace .yolo permissions or free disk space, then retry yolo."* to stderr and exits
with `provision.StageLogFailedStatus` (`81`).

A `Ctrl-C` signals the foreground process group, so the writer is killed too and `_plog` is non-zero.
In the measured run the setup's status was `141` (SIGPIPE, because the writer had gone), the script's
next append of `PROVISIONING FAILED (exit 141)` into the same log succeeded, and `_plog` still sent
the script to `logFailure`.

How each backend handles that exit:

- **macos-user** (`runProvisionStage` in `internal/macosuser/orchestrator.go`): when host `yolo` also
  received the `SIGINT` (the normal `Ctrl-C` path under `MacosUserArm` in
  `internal/cli/run/macosuserarm.go`), `deps.sayFailed` suppresses `runProvisionStage`'s own second
  unwritable-log line and `RunMacosUser` returns `130`. The user still sees `provision.Script`'s
  stderr `logFailure` line printed before the guest shell exited `81`. When `Deps.Ending` is not set
  (for example, the writer was signalled without host `yolo` seeing the signal), `runProvisionStage`
  checks `guestBinGoneStop` (to rule out a missing staged `yolo` binary) and then prints its own
  permissions-and-disk line for `StageLogFailedStatus`.
- **Container backends** (`runProvisionStage` and `sessionGate.provision` in
  `internal/entrypoint/jailmain.go`): `yolo-entrypoint` catches and drops `SIGINT` for the stage's
  lifetime so the stage decides what `Ctrl-C` means, then records any non-zero stage status as
  `refused <rc>` in `/run/yolo/main/provision.outcome` and returns it as the session's exit status.
  The user sees `provision.Script`'s stderr `logFailure` line directly.

## 2. What does not change

- **Genuine log failures still stop the launch.** A writer that really cannot write — a full disk, an
  unwritable `.yolo`, or a missing guest `yolo` binary — still exits `StageLogFailedStatus` (`81`),
  because without the log the stage cannot prove whether provisioning refused the launch
  (`provision.StageLogFailedStatus`'s comment says why).
- **Refusals still win.** A pack Node-floor refusal (`RefusedStatus`, `78`) still exits
  `StageRefusedStatus` (`79`) ahead of any log or writer failure and never prompts.
- **Interrupts still stop without prompting.** An interrupted provisioning stage must never reach the
  `"Provisioning failed — continue anyway? [Y/n]"` prompt or start the agent.
- **Container multi-session outcome handling is unchanged.** `sessionGate.provision`
  (`internal/entrypoint/jailmain.go`) continues to record any non-zero stage status as
  `outcomeRefused` and end the session; multi-session provisioning takeover is out of scope here.

## 3. Behavior contract once ruled

The mechanics below are designer-specified (reversible by the owner) so whichever option
[OQ-PLW1](#OQ-PLW1) chooses can be built without silent guesses across `internal/provision` and
`internal/macosuser`.

- **Bounded exit-status contract.** Under Option A or B, an interrupted writer exits with a new
  bounded status (`StageInterruptedStatus = 83`, extending the reserved `79–82` range in
  `internal/provision/provision.go`) rather than reusing `StageLogFailedStatus` (`81`) or returning
  an unrecognized code:
  - Reusing `81` sends `macosuser.runProvisionStage` (when `Deps.Ending` is false) straight back to
    its permissions-and-disk message.
  - Returning an unrecognized code when `FailedMarker` was not written trips
    `macosuser.runProvisionStage`'s legacy *"never ran — launching anyway"* branch, starting the
    agent after an interrupt.
  - Handling `StageInterruptedStatus` in `macosuser.runProvisionStage` stops the launch without
    printing permissions-and-disk guidance (while `Deps.Ending` still wins and suppresses `sayFailed`
    when host `yolo` was signalled). Under Option C, `StageLogFailedStatus` (`81`) remains the single
    status and `macosuser.runProvisionStage`'s wording matches `provision.Script`'s revised line.
- **Option B probe edge cases** (applicable if Option B is chosen):
  - *Failed setup (`_prc != 0`):* the existing `PROVISIONING FAILED (exit $_prc)` append already
    tests writability; its exit status decides directly without a second write.
  - *Succeeded setup (`_prc == 0`) with non-zero writer (`_plog != 0`):* append a non-empty line
    distinct from `FailedMarker` (for example, `PROVISIONING INTERRUPTED (writer exit $_plog)\n`) —
    non-empty because a zero-byte write can succeed on a full disk (`ENOSPC`), and distinct from
    `PROVISIONING FAILED` so it does not trip `jailcontent.ReadProvisioningFailed`.
  - *Initial `--reset` failure:* stays `StageLogFailedStatus` (runs before setup starts).
  - *Missing guest `yolo` (`exit 127`):* the probe append also fails with `127`, preserving
    `StageLogFailedStatus` and `macos-user`'s `guestBinGoneStop`.
  - *Near-full disk trade-off:* `log-append --tee` writes 32 KiB chunks (`internal/cli/logsink.go`),
    so a disk that fills mid-stream leaving a few dozen bytes free could allow a one-line probe to
    succeed after `--tee` failed with `ENOSPC`; `log-append --tee` still prints the underlying OS
    error to stderr in that case.
- **Observable done conditions.**
  - Pressing `Ctrl-C` during provisioning on `macos-user` or a container backend stops the launch
    without prompting `[Y/n]`, without starting the agent, and without printing *"Provisioning log
    could not be written"* or naming `.yolo` permissions or disk space.
  - A genuinely unwritable `.yolo` directory or full disk still stops with `StageLogFailedStatus`
    and the permissions-and-disk guidance (and a missing guest `yolo` on `macos-user` still prints
    `guestBinGoneStop`).
  - A pack Node-floor refusal (`RefusedStatus`, `78`) still exits `StageRefusedStatus` (`79`)
    regardless of log writability.

## Open Questions

1. 💬 **OQ-PLW1: When the user presses Ctrl-C during provisioning, what should the launch say?**

   Matt launches a jail and presses Ctrl-C while `mise install` runs. The launch prints
   *"Provisioning log could not be written … repair workspace .yolo permissions or free disk
   space, then retry yolo."* His log is complete, he owns it, and the disk has 67 GiB free. He
   spends time checking permissions and disk before realizing his own Ctrl-C caused it. The stage
   reads only the writer's exit status, and a signalled writer and a failed one both exit non-zero.

   - **A — Read the status as an interrupt.** A writer that exited from SIGINT or SIGPIPE (status
     130 or 141) prints *"Provisioning interrupted — run yolo again to continue."* A writer killed
     by any other signal still gets the permissions-and-disk message.
   - **B — Check the log before blaming it.** When the writer exits non-zero, the stage appends one
     more line to the log. If that append succeeds, the log is writable, and the stage says the
     provisioning was interrupted and to run `yolo` again. Only a failed append gets the
     permissions-and-disk message. No signal numbers are involved, and it covers any way the writer
     can die.
   - **C — Stop naming causes.** Keep one message, but drop the guesses: *"Provisioning stopped
     before its log was complete (writer exit 130); run yolo again, and if this repeats, check that
     .yolo is writable and the disk has space."* Nothing new is decided, and a real write failure
     reads the same as an interrupt.

   <!-- vantage: question id=OQ-PLW1 leaning="B — check the log before blaming it. It tests the claim the message makes, so it is right for every way the writer can stop, and a failed setup already makes such an append today." -->

   _Leaning:_ B — check the log before blaming it. It tests the claim the message makes, so it is
   right for every way the writer can stop, and a failed setup already makes such an append today.

   **Answer:**
   > _(empty — fill in when decided)_

## Appendix A: Evidence

Audited at `9b0d46ea8` (2026-12-02) in the source; nothing was run.

- `internal/provision/provision.go`: `StageRefusedStatus` (`79`), `StageAbortedStatus` (`80`),
  `StageLogFailedStatus` (`81`), `StageYoloMissingStatus` (`82`), `StartupLog`
  (`<workspace>/.yolo/logs/startup.log`), `Script`, and `logFailure`.
- `internal/cli/logsink.go`: `runInternalLogAppend` (`--tee` writes 32 KiB chunks, prints write
  errors to stderr, and exits `1` on read/write error or `2` on usage error; killed by a signal it
  exits `128+N`).
- `internal/macosuser/orchestrator.go`: `Deps.sayFailed` (suppresses output when `Deps.Ending` is
  true), `RunMacosUser` (returns `deps.ending()` after `runProvisionStage`), and `runProvisionStage`
  (`StageLogFailedStatus` checks `guestBinGoneStop`, then prints the permissions-and-disk line;
  unrecognized non-zero statuses without `FailedMarker` in the log fall through to *"never ran —
  launching anyway"*).
- `internal/cli/run/macosuserarm.go`: `MacosUserArm` catches `SIGINT` during setup and reports `130`
  through `Ending`.
- `internal/entrypoint/jailmain.go`: `runProvisionStage` catches and drops `SIGINT` while the stage
  runs; `sessionGate.provision` records any non-zero status as `outcomeRefused`.
- Goldens embedding `provision.Script` verbatim: `internal/cli/run/testdata/final_cmd_bash.txt` and
  `internal/macosuser/testdata/runas_account_argvs.golden.json`.
