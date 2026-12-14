---
title: "Refuse writable descendants of read-only context mounts"
status: accepted
stage: DECIDED
next: "Lead runs the final combined landing gates and completion census, then retires this plan into the context-mounts reference."
---

# Refuse writable descendants of read-only context mounts

## Defect and scope

The sysadmin report describes a successful, cleaned-up marker write through an
inherited writable host bind beneath an otherwise read-only context. Top-level Podman inspect metadata is not proof that
its descendants are read-only. This repair covers container context mounts; it does
not change the writable workspace or make host filesystems read-only.

## Design and alternatives

The owner requested a direct repair. The implementation choice is an early,
fail-closed check: the jail reads its own kernel mount table before provisioning,
pack hooks, services, or the agent can run. The launcher sends the read-only context
destinations derived from its actual mounts, including custom destinations. Every
specified root must be an actual read-only mount, and every mounted descendant must
also be read-only. Missing contract data, missing roots, malformed data, or an
unreadable mount table refuse the boot. Session entry checks current read-only roots under `/ctx`, since live apply may
legitimately replace a launch-time mount there. The live injector already enforces
recursive read-only flags. Custom destinations outside `/ctx` require restart and
retain the frozen contract.

A **mounted descendant** means a separate kernel mount whose absolute path is
strictly beneath the root; an ordinary directory named `.yolo` is not evidence.
The check uses per-mount flags, not the backing filesystem's flags, and recognizes
kernel-escaped paths. It neither writes a probe nor changes mounts.

Recursive enforcement by the runtime would preserve access and is preferable when
supported. However, [Podman's documented bind options](https://docs.podman.io/en/latest/markdown/podman-run.1.html#mount-type-type-type-specific-option)
do not expose recursive read-only enforcement; [the upstream proposal](https://github.com/containers/podman/pull/25680)
is not a supported contract to assume. Nonrecursive binding would silently replace
mounted content with the directory hidden underneath it, so it is rejected. A
host-side preflight alone would miss mounts inherited between its check and launch.

The refusal names both paths and tells the user to remove or narrow the offending
context with `yolo config set mounts`, then relaunch. There is no bypass. Existing
running context-bearing jails require replacement by a launcher and entrypoint
containing the repair. The host refuses attachment without a valid frozen repair
contract, unless complete inspected mounts prove the legacy jail has no potentially
read-only host context binds. Unknown inspection and malformed contracts refuse;
the compatibility-skew acknowledgment cannot bypass this check. This change cannot
retrofit an old frozen entrypoint or its mount namespace.

## Implementation plan and tasks

- [x] Add a failing parser/verification regression using the reported ro-parent,
  rw-child shape, plus safe siblings, fully read-only descendants, escaped names,
  missing roots, malformed data, and an unchanged writable workspace.
- [x] Serialize the read-only context contract from the assembled bind mounts.
- [x] Check the actual mount table before boot effects; pin that production call site.
- [x] Add a real-container regression with a disposable writable host bind child,
  accepting only refusal before the command or actual recursive read-only behavior.
- [x] Refuse unsafe attachment to old frozen entrypoints; regress absent/invalid
  contracts, unknown mounts, custom destinations, the compatibility-skew override,
  current contracts, and proven context-free legacy mounts at the real attach caller.
- [x] Run targeted parser, session, assembler, contract-gate, attach, sealed-launch,
  and fuzz-seed tests; verify the inherited-bind launch in nested Linux Podman.
- [x] Fix inspection framing at the shared environment decoder: JSON-frame actual
  entries, preserve multiline values intact, and reject missing/null/malformed
  evidence. Regress the newline-forged repair marker through the actual `Run`
  attach caller, including the skew override, before and after the production fix.
- [ ] Lead runs the final combined landing gate, completion census, and `just done`.
  Retire this working plan after that gate; the reference retains the shipped behavior.

## QA evidence

MEASURED: the nested Linux Podman inherited-bind regression passed, refusing the
writable child before the agent command. The adjacent read-write context regression
passed. Both were rerun successfully against a freshly rebuilt matched bundle of
the repair including the old-entrypoint attach guard. The runtime reported
`Host.Security.Rootless=false`, and the launcher ran with euid 0. Targeted parser, session, assembler, canceled-session, and command-snapshot
tests passed. The first package sweep exposed stale command snapshots and the
canceled-session ordering issue; both were repaired and their targeted tests passed.
The initial unshort package sweep also hit an unrelated legacy-config message
expectation mismatch and a package-wide timeout. Subsequently the lead's
`just check-ci` passed on the original draft (before the additional old-entrypoint
attach guard). Those initial failures are not current short-gate blockers. The
repair lane's expanded targeted sweep passed for `internal/paths`,
`internal/entrypoint`, and `internal/cli/run`, including the old-entrypoint attach
refusal and neighboring attach/contract tests. The lead owns the final combined
landing gate, completion census, and full integration run; no whole-tree green for
the additional attach guard is claimed.

An independent review then reproduced an inspection-framing bypass: a newline in
one ordinary environment value invented a repair-marker entry in the old text
listing. A permanent regression through `Run` and the exact inspection template
first reproduced agent-command execution, then passed after JSON framing replaced
the text listing. Podman, Apple Container, macOS Podman, and nested Podman decoder
tests preserve multiline values and distinguish known-empty from unknown data.
The targeted apply/callback/session-count/keeper caller sweep and the runtime
package passed after fixture responses were converted to the real JSON shape.

A nested test verifies inherited mount behavior but cannot establish rootless-host
or Apple Container behavior. Neither is claimed here. The final reference is
[Read-only container descendants](../reference/context-mounts.md#read-only-container-descendants).
Raw command logs are session evidence under `.yolo/durable/readonly-context-*.log`,
not portable repository references.
