---
status: accepted
stage: CURRENT
verified: 2026-12-17
verified_commit: 32fa28e20
covers:
  - internal/provision/
  - internal/macosuser/orchestrator.go
  - internal/macosuser/provision_test.go
  - internal/entrypoint/jailmain.go
  - internal/cli/logsink.go
tags: [provisioning, diagnostics, happy-path, interrupts, logging]
summary: "A provisioning stage that stops because its log writer was interrupted reports an interrupt, not an unwritable log. The stage appends a line to the log before it blames the log."
---

# Provisioning interrupts are reported as interrupts, not as an unwritable log

**Status:** Verified 2026-12-17 against `32fa28e20`. UNMEASURED: no real-Mac run of the interrupt path is recorded. The bug was measured on a Mac on 2026-10-19; the fix is verified by unit tests in `internal/provision` and `internal/macosuser` only.

> **In short.** A log writer that stopped because the user interrupted the launch has not shown that the
> log is unwritable. The provisioning stage therefore does not say it is, and does not send the user to fix
> permissions or free disk space. It checks the log with an append first, and reports an interrupt when the
> append succeeds.

Each stop must name the easiest next step that keeps the user's trust
([`happy-path-principle.md`](happy-path-principle.md)). An interrupted stage names the one step that is true,
which is to run `yolo` again.

**Reads with:** [`storage-and-config.md`](storage-and-config.md) (where the provisioning log lives).

## Principles and invariants

- **A log failure is a claim, and it needs a proof.** The stage may say the log could not be written only
  after an append to it has failed. A writer that was killed while the log stayed writable proves nothing
  about the log.
- **Genuine log failures still stop the launch.** Without a writable log the stage cannot tell whether
  provisioning refused the launch, so an unwritable log stops it with the permissions-and-disk guidance.
- **Refusals win.** A pack refusal exits with the refusal status ahead of any writer or log failure, and
  never prompts.
- **An interrupted stage never prompts and never starts the agent.** It must not reach the
  `continue anyway? [Y/n]` prompt, and it must not fall through to a launch that treats the tools as
  installed-or-not-attempted.
- **The check covers every way the writer can stop.** No signal number is special-cased. Whatever made the
  writer exit non-zero, the probe decides.

## How the stage decides

The **provisioning stage** is the shell script that `provision.Script` generates. It resets the workspace's
startup log (`provision.StartupLog`), runs the setup steps piped through `yolo internal log-append --tee`,
and keeps both exit statuses of that pipe. The **log writer** is that `log-append` process, which lives in
`internal/cli/logsink.go`.

Once the setup has finished, the script decides in this order:

1. A non-zero setup status appends `FailedMarker` through the writer. That append is also the writability
   probe. A failed append is an unwritable log; a successful one carries on.
2. A refusal status exits with the refusal status and prints the refusal line.
3. A non-zero writer status with a failed probe is an unwritable log.
4. A non-zero writer status with a successful probe is an interrupt. The stage prints the run-again line and
   exits with the interrupt status. It does not prompt.

The probe line is not `FailedMarker`, so it never reads as a failed provisioning run to
`jailcontent.ReadProvisioningFailed`. It is non-empty on purpose: a zero-byte write can succeed on a full
disk.

## How each backend reads the exit

- **macos-user.** `runProvisionStage` in `internal/macosuser/orchestrator.go` handles the interrupt status by
  checking for a missing guest `yolo` first, then printing the interrupt line. When host `yolo` received the
  `SIGINT` too, `Deps.Ending` suppresses the stage's own lines and the launch ends with the signal's status.
  A missing guest binary is still reported as missing.
- **Containers.** `yolo-entrypoint` catches and drops `SIGINT` for the stage's lifetime, so the stage decides
  what `Ctrl-C` means. It records any non-zero stage status as a refusal of that session and ends the
  session with it. The user sees the stage's own stderr line.

## Component table

| Component | Lives in |
| :--- | :--- |
| Stage script, exit-status constants, the writability probe | `internal/provision` (`Script`, `logInterrupted`, `logFailure`, `StageInterruptedStatus`) |
| Log writer (`--tee`, 32 KiB chunks) | `internal/cli/logsink.go` |
| macos-user stage handling | `internal/macosuser` (`runProvisionStage`, `Deps.sayFailed`) |
| Container stage handling | `internal/entrypoint` (`runProvisionStage`, `sessionGate.provision`) |

## Behavior contract

- **A probe that succeeds reports an interrupt.** The interrupt status is `StageInterruptedStatus`. It is
  bounded and separate from the log-failure status, so a backend that handles it cannot confuse the two.
- **Only a failed probe reports an unwritable log.** Then the stage names the permissions-and-disk guidance
  and exits with `StageLogFailedStatus`.
- **Probe edge cases.**
  - *Failed setup:* the failed-marker append is the probe. Its status decides, with no second write.
  - *Successful setup, non-zero writer:* a separate interrupt line is appended, and its status decides.
  - *Initial reset failure:* stays `StageLogFailedStatus`, because setup never started.
  - *Missing guest `yolo`:* the probe fails with the command-not-found status, so the stage stays
    `StageLogFailedStatus` and macos-user's missing-binary check reports it.
- **Near-full disk.** `log-append --tee` writes in 32 KiB chunks. A disk that fills mid-stream with a few
  dozen bytes free can let the one-line probe succeed after `--tee` failed. The OS error still reaches
  stderr from `--tee`, so the failure is visible even though the status says interrupt.

## Interrupts are not refusals and do not prompt

A `Ctrl-C` on `macos-user` or a container backend stops the launch. It does not print the `[Y/n]` prompt, does
not start the agent, and does not print "Provisioning log could not be written" or name `.yolo` permissions
or disk space. A refusal at a terminal does not offer to continue either.

## Why it's this way

| ID | Ruling a maintainer would otherwise undo |
| :--- | :--- |
| <a id="OQ-PLW1"></a>[OQ-PLW1](#OQ-PLW1) | **Check the log before blaming it.** When the log writer exits non-zero, append a line to the log first. A successful append proves writability and reports an interrupt (`StageInterruptedStatus`). Only a failed append reports an unwritable log (`StageLogFailedStatus`). This tests the claim the message makes for every way the writer can stop, and a failed setup already makes such an append. |

## Current values

Verified at `32fa28e20`. The prose above explains what each value is for; this table is the only place the
numbers themselves are stated.

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Refusal status (pack floor) | 78, consumed as `RefusedStatus` | `internal/provision/provision.go` |
| Stage refused status | 79 (`StageRefusedStatus`) | `internal/provision/provision.go` |
| Stage aborted status | 80 (`StageAbortedStatus`) | `internal/provision/provision.go` |
| Stage log-failed status | 81 (`StageLogFailedStatus`) | `internal/provision/provision.go` |
| Stage yolo-missing status | 82 (`StageYoloMissingStatus`) | `internal/provision/provision.go` |
| Stage interrupted status | 83 (`StageInterruptedStatus`) | `internal/provision/provision.go` |
| Startup log | `<workspace>/.yolo/logs/startup.log` (`StartupLogName`) | `internal/provision/provision.go` |
| Writer chunk size | 32 KiB | `internal/cli/logsink.go` |
