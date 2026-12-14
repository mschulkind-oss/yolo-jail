---
title: "Enforce recursive read-only context mounts"
status: accepted
stage: DECIDED
next: "Lead runs the final combined landing gates and completion census, then retires this plan into the context-mounts reference."
---

# Enforce recursive read-only context mounts

## Defect and scope

The sysadmin report describes a successful, cleaned-up marker write through an
inherited writable host bind beneath an otherwise read-only context. Top-level Podman inspect metadata is not proof that
its descendants are read-only. This repair covers container context mounts; it does
not change the writable workspace or make host filesystems read-only.

## Design and alternatives

The owner rejected refusal alone: preserve access by enforcing recursive read-only
protection wherever possible, and refuse only when protection cannot be guaranteed.
The jail runs this before environment hydration, provisioning, hooks, services, or
the agent. The launcher supplies the read-only context destinations, including
custom paths. The entrypoint reads actual kernel per-mount flags, repairs an unsafe
tree with recursive `mount_setattr(MOUNT_ATTR_RDONLY)`, then rereads and verifies
the kernel table. The jail's existing binds are separate mounts: modifying their
per-mount attributes does not change host sources or backing filesystem flags.
Standard Podman launches already have `SYS_ADMIN`; no privilege is added.

If the recursive syscall fails, attempt read-only bind remounts of each writable
mount, deepest first, preserving its per-mount security and access-time flags.
Verify the whole required tree afterward. An already safe tree needs no mutation.
Missing contract data, missing roots, unreadable/malformed tables, syscall failure
with no working fallback, or a remaining writable mount refuses before boot effects.
There is no bypass, host-source remount, dropped recursion, or context write probe.
This path does not depend on a runtime-specific recursive-read-only mount option.
The installed runtime measured here is Podman 6.1.4, not an inferred future version.

Session entry uses current read-only roots under `/ctx`, since live apply may
legitimately replace a launch-time mount there. Intentional rw contexts remain rw.
The live injector already makes its private recursive clones read-only before
attachment. Custom destinations outside `/ctx` keep the frozen launch contract.
The refusal names the affected context and operation or verification failure and
provides `yolo config set mounts` to remove/narrow it, or a kernel/runtime update
when recursive protection is unavailable. Existing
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
- [x] Replace refusal-only handling with recursive kernel enforcement and safe
  per-bind fallback, followed by independent kernel verification.
- [x] Add syscall-error, verification-failure, no-mutation safe/rw controls and a
  real-kernel fallback regression preserving VFS flags and host writable controls.
- [x] Require the real-container inherited-bind regression to launch successfully,
  retain mounted content, and verify read-only root/child and writable host controls.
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

MEASURED: the nested Linux Podman inherited-bind regression now launches
successfully. The root and child are read-only in the jail's actual mount table,
the inherited sentinel remains readable, the original host-side child retains rw
mount flags, and the workspace command runs. Podman 6.1.4 reports
`Host.Security.Rootless=false`; the launcher euid is 0. A private-namespace real
kernel test also exercises the old-kernel bind-remount fallback, retaining host rw
controls and nosuid/nodev/noexec/nosymfollow/access-time flags. No context write probes are used.
The initial enforcement regression failed with zero enforcement calls on the
refusal-only implementation, then passed with enforcement and verification wired in.
Targeted gate, session, parser, syscall failure, and verification failure tests pass.

The full short paths/runtime/ctxinject packages passed. A combined entrypoint/run
package command exhausted its 600-second command budget without completed package
results. A diagnostic entrypoint-only run exhausted 240 seconds while ordinary
later tests were progressing; it did not identify an RO assertion failure. A
subsequent longer sweep was stopped on the lead's steering. No full-package green
is claimed for entrypoint/run here: the lead owns the configured generous final
combined gate, completion census, and integration run. The adjacent read-write
context control also passed against the final matched bundle.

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
