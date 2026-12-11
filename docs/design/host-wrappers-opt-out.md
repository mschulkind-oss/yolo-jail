---
title: "Per-program opt-out from host_wrappers"
date: 2026-12-10
status: accepted
stage: BUILT
next: "Graduate into docs/reference/host-agent-environment.md after exercising host_wrappers opt-out in a live host apply"
tags: [host, wrappers, config, packs]
summary: "Draft design for allowing a user or pack to exclude specific programs from ~/.local/share/yolo-jail/bin/wrap without disabling host_wrappers globally, surfacing the collision with host-agent-environment.md Principle P5 and OQ-5 for owner ruling."
design-audit:
  content-sha256: "0aa82f9f17a73a2c66cb69521c2e88f0f3727ac80f2ec7472d6d33fe22f3c8da"
  open-oqs:
    - OQ-HW1
    - OQ-HW2
    - OQ-HW3
---

# Per-program opt-out from `host_wrappers`

**Status:** 2026-12-11. Built under owner direction on `YOLO-JAIL-21` ([`OQ-HW1`](#OQ-HW1) = A, [`OQ-HW2`](#OQ-HW2) = C, [`OQ-HW3`](#OQ-HW3) = B with per-binary fallback).

> **In short.** Under `host_management = "own"`, `host_wrappers` wraps every program declared by every selected pack unconditionally, which lets a pack's CLI shadow a locally deployed host binary in `~/.local/bin` while turning `host_wrappers = false` globally drops the `claude`/`pi` wrappers that deliver provider credentials. Adding a per-program opt-out requires revising [`host-agent-environment.md`](../reference/host-agent-environment.md) Principle P5 and [`OQ-5`](../reference/host-agent-environment.md#oq-5) and choosing the opt-out surface.

**Why it matters.** Selecting a pack that declares a non-agent CLI (such as `flapboard`, `via = "pack"`) alongside `host_management = "own"` places `~/.local/share/yolo-jail/bin/wrap/flapboard` ahead of `~/.local/bin/flapboard`. Bare host invocations then build and execute the pack's copy through `yolo host` instead of the host-deployed binary, risking CLI/daemon commit skew and running a full `yolo host apply` on a tool meant for scripts and agents.

**The shape.** An explicit opt-out filter applied to the wrapper set produced by `hostwrap.Bins`, leaving `host_wrappers` enabled for all remaining programs (and leaving `yolo host -- <bin>` itself unchanged).

**Cost.** Relaxes the unconditional wrapper-set invariant in [`host-agent-environment.md`](../reference/host-agent-environment.md) (Principle P5 and [`OQ-5`](../reference/host-agent-environment.md#oq-5)) for explicitly excluded entries, and adds one opt-out surface to config validation, `yolo host apply`, `yolo check`, and `yolo host wrappers status`.

**Start at [§2](#2-collision-with-standing-rulings)** — why this cannot be built without an owner ruling, followed by the open questions in [§4](#4-open-questions).

**Needs your ruling:** [OQ-HW1](#OQ-HW1), [OQ-HW2](#OQ-HW2), [OQ-HW3](#OQ-HW3).

**Reads with:** [`host-agent-environment.md`](../reference/host-agent-environment.md) (governing reference for `host_wrappers`, Principle P5, [`OQ-5`](../reference/host-agent-environment.md#oq-5), and `host_floor`).

---

## 1. Problem

When a user sets `host_management = "own"` in user-scope config, `config.HostWrappersEnabled()` derives `host_wrappers = true` (`internal/config/hostwrappers.go`), and `applyHostWrappers` (`internal/cli/hostapply.go`) populates `~/.local/share/yolo-jail/bin/wrap/` with a wrapper for every valid `Bin` returned by `hostwrap.Bins(packs)` (`internal/hostwrap/hostwrap.go`). Because the wrap directory is prepended to `PATH` ahead of `~/.local/bin`, every program declared by any selected pack shadows any host-installed copy of the same binary.

That works for coding agents (`claude`, `pi`, `codex`) whose provider credentials arrive through `yolo host`, but breaks down for a pack that also declares a helper CLI whose host copy is independently deployed beside a local daemon (for example, `flapboard` deployed into `~/.local/bin/flapboard` via `just deploy`):

1. A bare `flapboard` command on the host hits `~/.local/share/yolo-jail/bin/wrap/flapboard`, invoking `yolo host -- flapboard`, which builds the pack's copy in a sealed jail and runs the pack's build rather than `~/.local/bin/flapboard`.
2. The host CLI and the host daemon can silently come from different commits.
3. Setting `host_wrappers = false` globally is not a viable workaround because it removes the `claude` and `pi` wrappers that carry Bedrock and other provider credentials.

**Scope boundary.** Wrapper launch diagnostics (routing diagnostics to `stderr` only and staying silent when nothing changed) are tracked separately and are not part of this design.

## 2. Collision with standing rulings

This request directly collides with two settled statements in [`host-agent-environment.md`](../reference/host-agent-environment.md):

- **Principle P5:** *"The PATH claim is opt-in; the wrapper set is not conditional on anything. One user-level decision (`host_wrappers`) enables the directory. After that a wrapper exists for **every host program a selected pack installs**, unconditionally — never per-agent opt-in, and never gated on the resolved environment."*
- **[`OQ-5`](../reference/host-agent-environment.md#oq-5):** *"every host program a selected pack installs gets a wrapper, unconditionally — The wrap dir is an addressable launch surface; a path that exists on some machines and not others is not one. Overrules an earlier 'only when the resolved env is non-empty' leaning."*

Those rulings are also enforced in code comments and validation:

- `internal/config/validate.go` (`validateHostWrappers`) rejects any non-boolean `host_wrappers` value specifically because [`OQ-5`](../reference/host-agent-environment.md#oq-5) makes the wrapper set unconditional.
- `internal/hostwrap/hostwrap.go` (`Bins`) computes the wrapper set solely from `Pack.HonoredInstalls()` across selected packs, with no exclusion filter.
- `internal/cli/check/section_hostwrappers.go` and `internal/cli/host.go` (`hostWrappersStatus`) assume `config.HostWrappersEnabled()` is a single boolean and `hostwrap.Bins` is the complete expected set.

Because [`OQ-5`](../reference/host-agent-environment.md#oq-5) is a settled ruling, revising it requires an owner decision ([OQ-HW1](#OQ-HW1)), and the request intentionally left the configuration/manifest surface open ([OQ-HW2](#OQ-HW2), [OQ-HW3](#OQ-HW3)).

## 3. Proposed behavior and invariants

If [OQ-HW1](#OQ-HW1) is approved, the design keeps every existing security and behavioral invariant intact while adding an explicit exclusion filter:

- **User-scope security boundary preserved.** Any config-side exclusion is read directly from user-scope config (`config.UserScopeConfigOrEmpty()`), never from workspace config, matching `host_wrappers` (`internal/config/hostwrappers.go`), `host_apply_on_launch` (`internal/config/hostapplyonlaunch.go`), and `host_floor` (`internal/config/hostfloor.go`). A workspace spelling remains a validation refusal.
- **No implicit env-gating.** Wrapper generation remains independent of resolved environment variables; only an explicit exclusion omits a wrapper.
- **Removal on apply.** When an excluded program already has a wrapper on disk in `~/.local/share/yolo-jail/bin/wrap/`, `yolo host apply --assert` removes that wrapper (via `hostwrap.PlanFor` / `hostwrap.Generate`'s existing `Removed` diff) while leaving all other wrappers intact.
- **Consistent readers.** `applyHostWrappers` (`internal/cli/hostapply.go`), `yolo check` (`internal/cli/check/section_hostwrappers.go`), and `yolo host wrappers status` (`internal/cli/host.go`) all consume the same filtered wrapper set so `yolo check` does not warn about an intentionally excluded wrapper being missing.
- **`host_apply_on_launch` derivation preserved.** When `host_wrappers` is enabled with exclusions (not `false`), an unset `host_apply_on_launch` continues to derive `true` (`internal/config/hostapplyonlaunch.go`).
- **Explicit `yolo host -- <bin>` unaffected.** Excluding a program from `bin/wrap/` only stops yolo from placing a wrapper on `PATH`; explicitly invoking `yolo host -- <bin>` still works.
- **Degenerate inputs.** Excluding a name that no selected pack installs is a no-op (or a non-fatal warning, if decided); excluding every installed program leaves `bin/wrap/` empty without disabling `host_wrappers` globally.

## 4. Open Questions

1. ✅ **OQ-HW1: Should `host_wrappers` allow excluding specific programs (or packs) from the wrapper directory, revising [`OQ-5`](../reference/host-agent-environment.md#oq-5) and Principle P5?**

   A user has `host_management = "own"` (which enables `host_wrappers` automatically) and selects a pack whose `[[program]]` installs a non-agent CLI (`flapboard`) that they already deploy locally into `~/.local/bin/flapboard` beside a host daemon. Today [`host-agent-environment.md`](../reference/host-agent-environment.md) Principle P5 and [`OQ-5`](../reference/host-agent-environment.md#oq-5) require a wrapper for every selected pack's program unconditionally, so `~/.local/share/yolo-jail/bin/wrap/flapboard` shadows `~/.local/bin/flapboard` and setting `host_wrappers = false` would drop the `claude`/`pi` wrappers that carry Bedrock credentials. Allowing an explicit opt-out relaxes [`OQ-5`](../reference/host-agent-environment.md#oq-5)'s unconditional rule, while keeping [`OQ-5`](../reference/host-agent-environment.md#oq-5) intact leaves no per-program escape hatch.

   - **A — Allow explicit opt-out (revise Principle P5 and [`OQ-5`](../reference/host-agent-environment.md#oq-5)).** Wrapper generation remains independent of resolved environment variables, but explicitly excluded entries are omitted from `bin/wrap/` and removed on the next `yolo host apply --assert`.
   - **B — Keep Principle P5 and [`OQ-5`](../reference/host-agent-environment.md#oq-5) unconditional.** Reject per-program wrapper opt-out; users must either drop the pack from user-scope `packs`, disable `host_wrappers` globally, or invoke the host binary by absolute path or shell alias.

   <!-- vantage: question id=OQ-HW1 leaning="A (Allow explicit opt-out) — OQ-5 rejected implicit env-gated wrapper sets; an explicit opt-out resolves real host PATH shadowing without reintroducing env-dependent wrapper generation." -->

   _Leaning:_ A (Allow explicit opt-out) — [`OQ-5`](../reference/host-agent-environment.md#oq-5) rejected implicit env-gated wrapper sets; an explicit opt-out resolves real host `PATH` shadowing without reintroducing env-dependent wrapper generation.

   **Answer:**
   > **Option A** (owner directed direct implementation of `YOLO-JAIL-21`, 2026-12-11): allow explicit per-pack/per-program opt-out from `bin/wrap/` while keeping wrapper generation independent of resolved environment variables.

2. ✅ **OQ-HW2: Where should the wrapper opt-out be declared — user-scope config, pack manifest (`[[program]]`), or both?**

   If [OQ-HW1](#OQ-HW1) permits excluding a program from `bin/wrap/`, the exclusion can be owned by the user on a specific machine, by the pack author in `pack.toml`, or by both. One user may deploy `flapboard` locally into `~/.local/bin` while another user of the same pack wants yolo's wrapper; conversely, a pack author may ship a jail-only helper CLI that no host user wants wrapped.

   - **A — User-scope config only.** Exclusion lives solely in user-scope config beside `host_wrappers` and `host_floor`. Works for any pack without editing manifests and keeps all host-`PATH` decisions in user scope.
   - **B — Pack manifest `[[program]]` field only (for example `host = false` or `host_wrapper = false`).** Pack authors mark programs that should not be wrapped on the host, with zero user config, but a user cannot opt out of wrapping a pack that does not set the flag (nor override a pack's choice on one machine).
   - **C — Both pack manifest default and user-scope config override.** A pack's `[[program]]` may declare a default (for example `host_wrapper = false`) and user-scope config may exclude or re-include any entry on that machine, at the cost of two surfaces to document and validate.

   <!-- vantage: question id=OQ-HW2 leaning="A (User-scope config only) — whether a host already has a locally deployed binary in ~/.local/bin is a per-machine fact, and user-scope config already owns host_wrappers, host_floor, and host_path." -->

   _Leaning:_ A (User-scope config only) — whether a host already has a locally deployed binary in `~/.local/bin` is a per-machine fact, and user-scope config already owns `host_wrappers`, `host_floor`, and `host_path`.

   **Answer:**
   > **Option C** (owner directed direct implementation of `YOLO-JAIL-21`, 2026-12-11): support both `host_wrapper = false` on `[[program]]` / `kind: "program"` in pack manifests and user-scope `host_wrappers` overrides (`config.HostWrappersAllows`).

3. ✅ **OQ-HW3: What user-scope config shape and granularity should express the opt-out?**

   Today `host_wrappers` is a user-scope boolean (`true` or `false`, unset derived from `host_management = "own"`), whereas `host_floor` (`internal/config/hostfloor.go`) and `agent_updates` use a boolean-or-map shape keyed by pack name (`false` or `{ "*" = true, "<pack>" = false }`) read by `entrypoint.PackPolicyAllows` and edited via `yolo config set host_floor.<pack> false --user`. The operator's request instead sketched `host_wrappers = { except = ["flapboard"] }` keyed by binary name. Choosing the shape decides both config ergonomics and whether exclusion is per-pack or per-binary.

   - **A — Extend `host_wrappers` to accept `{ except = ["<bin>", ...] }` (binary-level), keeping `true`/`false`.** Matches the request's example and handles a single binary inside a multi-program pack; introduces a table shape distinct from `host_floor`, and setting `except` implicitly enables `host_wrappers` even if `host_management` is not `"own"`.
   - **B — Extend `host_wrappers` to `host_floor`'s boolean-or-map shape (`false` or `{ "*" = true, "<pack>" = false }`, pack-level).** Reuses `entrypoint.PackPolicyAllows`, `yolo config set host_wrappers.<pack> false --user`, and the exact mental model of `host_floor` and `agent_updates`; trades away per-binary granularity inside a multi-program pack.
   - **C — Keep `host_wrappers` boolean and add a sibling user-scope key (for example `host_wrappers_except = ["<bin>"]`).** Preserves `host_wrappers` as a plain boolean and keeps `host_management = "own"` derivation independent of the exclusion list, at the cost of adding a new top-level key.

   <!-- vantage: question id=OQ-HW3 leaning="B (Boolean-or-map shape matching host_floor) — reuses the existing PackPolicyAllows reader and yolo config set host_wrappers.<pack> false --user idiom without inventing a second opt-out syntax." -->

   _Leaning:_ B (Boolean-or-map shape matching `host_floor`) — reuses the existing `PackPolicyAllows` reader and `yolo config set host_wrappers.<pack> false --user` idiom without inventing a second opt-out syntax.

   **Answer:**
   > **Option B with per-binary fallback** (owner directed direct implementation of `YOLO-JAIL-21`, 2026-12-11): `host_wrappers` accepts a boolean or a `host_floor`-style map (`{ "*" = true, "<pack-or-bin>" = false }`) checked by `config.HostWrappersAllows` (pack name first, then binary name, then manifest `host_wrapper` default, then `"*"`), enabling `yolo config set host_wrappers.<pack> false --user`.
