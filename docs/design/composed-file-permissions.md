---
title: "Composed-file postures — the three questions left open"
date: 2026-07-25
status: accepted
stage: BUILT
next: "Retire this stub once the owner confirms CFP-D1–CFP-D3 (all three decisions and the audited degradation table are folded into docs/reference/composed-file-permissions.md)"
tags: [config, prism, permissions, open-questions]
summary: "A stub. The taxonomy, postures, 0o444 finding, and writer-class split graduated to docs/reference/composed-file-permissions.md; its three remaining consequence questions (CFP-1–CFP-3) were settled as designer decisions CFP-D1–CFP-D3 (2026-12-02, reversible by the owner) and folded into docs/reference/composed-file-permissions.md on 2026-12-03."
---

# Composed-file postures — the three questions left open

**Status:** 2026-12-03 (re-checked against `c9f43617d`; originally audited at `df3a92b1c`). The settled body of this doc graduated on 2026-09-09 to
[`../reference/composed-file-permissions.md`](../reference/composed-file-permissions.md) — the
Derived/Shared/State taxonomy, the host-linked axis, the `0o444` asymmetry finding, the model,
the `host_files` mode collapse, the home-root symlink decision, the program-operation /
directed-agent split, and the restart axis all live there and describe shipped behavior. The
three remaining consequence questions ([CFP-1](#CFP-1)–[CFP-3](#CFP-3)) were settled 2026-12-02 as
designer decisions [CFP-D1](#CFP-D1)–[CFP-D3](#CFP-D3) (reversible by the owner) and folded into
[`../reference/composed-file-permissions.md`](../reference/composed-file-permissions.md) on
2026-12-03 (including the [audited per-Derived-surface `:ro` degradation table](../reference/composed-file-permissions.md#per-derived-surface-ro-degradation)).
This stub remains only until the owner confirms `CFP-D1`–`CFP-D3`, after which it can be retired.

> **In short.** Any Derived surface that adopts a `:ro` bind must be composed host-side and opted in per-surface rather than blanket (`CFP-D1`); the per-Derived-surface `:ro` degradation table for Apple Container and `macos-user` lives in `docs/reference/composed-file-permissions.md` rather than a second code registry (`CFP-D2`); and jail capture overlay sidecars stay per-workspace under `<workspace>/.yolo/prism/` (`CFP-D3`).

**Needs your ruling:** None. Every question is settled ([Decision Ledger](#decision-ledger)); [CFP-D1](#CFP-D1)–[CFP-D3](#CFP-D3) are designer decisions that the owner may overturn.

**Reads with:** [`../reference/composed-file-permissions.md`](../reference/composed-file-permissions.md) (the graduated authority for postures and `host_files`), [`../../userguide/reference/settings-per-setup.md`](../../userguide/reference/settings-per-setup.md) (the code-pinned per-setup table for config keys and pack contribution kinds).

**Related decisions tracked elsewhere:** the `0o444`-vs-`:ro` question for `host_files` is
`E1`/`E2` in [`../plans/BACKLOG.md`](../plans/BACKLOG.md) and `OQ-B` in
[`../plans/pack-host-management-plan.md`](../plans/pack-host-management-plan.md). **CFP-1 is
deliberately not a fourth ID for it** — it settles the narrower consequence rule that applies
*if* `E2` is answered yes (or for any future Derived surface adopting `:ro`).

---

## 1. Per-surface host-side composition for `:ro` Derived surfaces (`CFP-D1`)

A jail cannot compose into a `:ro` mount in-place. Any Derived surface that adopts a kernel-enforced `:ro` bind therefore **must be composed on the host** (and staged outside the workspace wherever possible so the inode is unreachable from the jail, matching the Derived model in [`../reference/composed-file-permissions.md`](../reference/composed-file-permissions.md#derived--read-only-and-say-so)).

Opting a surface into host-side `:ro` delivery is strictly **per-surface, never blanket**:

- **Eligible:** pure-overwrite Derived surfaces with no `managed`/`defaults` layering or capture overlay to lose (such as host-composed git identity, skills, briefings, pack `files`, and inherited user scope).
- **Ineligible:** any surface carrying `managed`/`defaults` layering or a capture overlay, where a blanket `:ro` rule would silently drop layered composition or break capture. (The Lua transform was removed under [`pack-system.md`](../reference/pack-system.md#oq-lt1), so the per-surface boundary turns on `managed`/`defaults` and capture alone.)

This settles the conditional architecture without changing any shipped `host_files` mode while [`E1`](../plans/BACKLOG.md#E1), [`E2`](../plans/BACKLOG.md#E2), and [`OQ-B`](../plans/pack-host-management-plan.md#open-questions) remain open. If `E2` later closes "no", `CFP-D1` remains the standing rule for any future Derived surface.

## 2. Per-Derived-surface `:ro` degradation table (`CFP-D2`)

The per-Derived-surface `:ro` degradation table belongs in [`../reference/composed-file-permissions.md`](../reference/composed-file-permissions.md), beside the Derived/Shared/State posture model. Two existing mechanisms stay in their own lanes:

- [`userguide/reference/settings-per-setup.md`](../../userguide/reference/settings-per-setup.md) (pinned by `internal/setupcensus/`) stays the user-facing table for config keys (`host_files`, `mounts`, `workspace_readonly`) and pack contribution kinds.
- `internal/render/FieldSet` and `render.HostUnimplemented` (`internal/render/fieldset.go`) stay the mechanism for the host-notch vs. jail-notch field split rather than growing a second code-level capability table for per-backend `:ro` mechanics.

### Audited degradation table (2026-12-02, tree `df3a92b1c`)

Every Derived surface a Podman launch binds `:ro` into the jail home, and what Apple Container (`acROBindsFloor = "1.1.0"`, `internal/cli/run/backendcaps.go`) and `macos-user` (`seatbelt-self`, `seatbelt-yolo-account`) do with it. **Read from code, not run on macOS:** every cell outside the `podman` column is a Mac runtime behavior derived from source inspection.

| Derived surface | `podman` | Apple Container `< 1.1.0` | Apple Container `>= 1.1.0` | `macos-user` (`seatbelt-self` / `seatbelt-yolo-account`) |
| :--- | :--- | :--- | :--- | :--- |
| A `skills` destination | `:ro` bind of the launch's staging dir (`assemble.go`, `packSkillTargets` loop) | same `-v ...:ro` bind emitted (loop asks no `roBindsUnsupported` check), `:ro` ignored: writable onto the host's staging dir, which the next launch re-stages | `:ro` honored | copied in by the home overlay (`buildMacosHomeOverlayDelivering`, `macoshomeoverlay.go`); Seatbelt denies writes at the physical path and anchors every directory and layout link above it (`macosuser.ResolveHomeReadonly`, `homereadonly.go`) |
| A `briefing` destination | `:ro` bind of the staged file (`assemble.go`, `briefingDestinations` loop) | copied into the writable home (`wsState`) after applied facts refresh staged bytes, rewritten each fresh launch | same writable copy on every version | home overlay and Seatbelt deny + anchors (`ResolveHomeReadonly`) |
| A `files` directory | `:ro` bind of the directory in the launch's staged pack tree (`packFilesMountArgs`, `packfiles.go`) | same `-v ...:ro` bind emitted (`packFilesMountArgs` asks no `roBindsUnsupported` check), `:ro` ignored: writable into the staged pack tree an attach reads | `:ro` honored | home overlay and Seatbelt deny + anchors (`ResolveHomeReadonly`) |
| A `files` single file | `:ro` bind (`packFilesMountArgs`, `packfiles.go`) | materialized copy into the writable home (`acMaterialize`), rewritten each fresh launch | same writable copy on every version | home overlay and Seatbelt deny + anchors (`ResolveHomeReadonly`) |
| Inherited user scope (`~/.config/yolo-jail/config.toml`, etc.) | written into `wsState`, bound `:ro` as a single file (`userConfigMountArgsForHome`, `inheritscope.go`) | copied into the writable home (`writeFileBeneath`), rewritten each fresh launch | same writable copy on every version | delivered as a core `overlayFile` via `buildMacosHomeOverlayWith` (`macosUserInheritedScope`, `inheritscope.go`) and Seatbelt write-protected by `ResolveHomeReadonly`; stale files removed on launch (`removeStaleInheritedScope`) |
| Git identity (`~/.config/git/config` and `~/.config/git/ignore`) | composed on the host into `wsState/yolo-gitconfig`, bound `:ro` at `/home/agent/.config/git/config`; host gitignore bound `:ro` at `/home/agent/.config/git/ignore` (`assemble_parts.go`) | written/materialized into the writable home (`wsState/.config/git/config` and `.config/git/ignore`), rewritten each fresh launch | same writable copies on every version | `~/.gitconfig` (via layout redirect to `.config/git/config`), written by `configureGit` (`internal/entrypoint/identity.go`) from `YOLO_GIT_NAME` and `YOLO_GIT_EMAIL`, with `core.excludesFile` pointed at the host's global gitignore copied into the root-owned context tree (read-only to the sandbox there): writable and kept, identity re-set each launch and host-cleared keys removed while still matching the forwarded value ([`git-identity.md`](../reference/git-identity.md#clearing-on-macos-user-remove-what-yolo-forwarded)); no Seatbelt deny |
| Per-agent env files (`~/.config/yolo-agent-env/`) | `:ro` bind of a directory `deliverChannel` rewrites on every entry (`assemble.go`, `agentenvfiles.go`) | written into the writable home (`<wsState>/.config/yolo-agent-env`) on every entry (`deliverChannel`) | same writable directory on every version | written into `<sidecar>/.config/yolo-agent-env` (the sandbox's `HOME` in both setups, `MMP-D5`/`MMP-D25`) on every launch (`writeMacosUserAgentEnvFiles`, `agentenvfiles.go`); no Seatbelt deny |
| The home root | per-jail skeleton, bound `:ro` at `/home/agent` (`podmanBaseMounts`, `assemble_parts.go`) | workspace state dir bound writable over the whole home | same writable whole-home bind | workspace home sidecar (`<workspace>/.yolo/setups/<setup>/home`, or legacy `<workspace>/.yolo/home`) is `HOME` in both setups, writable except where the Seatbelt profile denies (`ResolveHomeReadonly` + `workspace_readonly`); a home-root `host_files` file is the skeleton's own relative link into the workspace's `.config` ([`HT-D9`](../reference/macos-user-home-tiers.md#ht-d9)) |

**Two rows worth tracking when those paths change:**

1. **Apple Container `< 1.1.0` `files` directory:** the bind targets the same staged pack tree that the pack-tree arm copies via `acMaterializeTree` specifically to prevent an in-jail write into the tree an attach reads (`assemble.go`). A `files` directory holds no manifest, but it sits inside that tree.
2. **`macos-user` git identity and per-agent env files:** neither receives a Seatbelt deny. The env files are rewritten on every launch, while `~/.gitconfig` persists whatever else is written to it.

Both rows are documented as current behavior rather than silently omitted; any future code change that closes either gap updates the reference table in the same commit.

## 3. Capture overlay sidecar scope (`CFP-D3`)

Jail capture overlay sidecars remain **per-workspace** under `<workspace>/.yolo/prism/` (`render.Target.SidecarDir()`, `internal/render/target.go`).

- **Why the host notch differs:** `render.Target.ProvenanceDir()` puts host records under `<home>/.local/share/yolo-jail/host-provenance/` because `yolo host apply` has no workspace and renders real `$HOME` from user config and packs alone.
- **Why the jail stays per-workspace:** workspaces are independent environments with distinct projects, pack selections, `mise_tools`, `host_files`, and agent experiments. Sharing capture sidecars machine-wide would let an agent's in-jail config edit in one workspace silently outrank the host layer in every other workspace, violating workspace isolation. Promoting a captured edit to all workspaces remains an explicit, reviewable user action (`yolo config promote` or user config).
- **Guest notch unchanged:** `KindGuest`'s sidecar/provenance scope (`render.Target.ProvenanceDir()` returning `""`) remains Phase 7's decision (`internal/render/target.go`).

---

## Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="CFP-D1"></a><a id="CFP-1"></a>**CFP-D1 ([CFP-1](#CFP-1))** | *Designer decision (2026-12-02, reversible by the owner).* **Yes to host-side composition, and per-surface — never blanket.** Any Derived surface adopting a `:ro` bind must be composed on the host (staged outside the workspace where possible), and `:ro` is opted in per pure-overwrite Derived surface rather than blanket across all surfaces, preserving `managed`/`defaults` and capture overlays on layered/Shared surfaces. Conditional on [`E2`](../plans/BACKLOG.md#E2) for `host_files`; no shipped mode changes today. Rejected alternative: blanket `:ro` across all composed surfaces (silently downgrades layered/Shared surfaces). | 2026-12-02 | [§1](#1-per-surface-host-side-composition-for-ro-derived-surfaces-cfp-d1) | folded into [`../reference/composed-file-permissions.md`](../reference/composed-file-permissions.md#CFP-D1) (2026-12-03; policy rule) |
| <a id="CFP-D2"></a><a id="CFP-2"></a>**CFP-D2 ([CFP-2](#CFP-2))** | *Designer decision (2026-12-02, reversible by the owner).* **Yes — document the per-Derived-surface `:ro` degradation table in [`docs/reference/composed-file-permissions.md`](../reference/composed-file-permissions.md)** (audited against `df3a92b1c` and re-checked at `c9f43617d`, covering `podman`, Apple Container `< 1.1.0` / `>= 1.1.0`, and `macos-user`, including the inherited-user-scope core overlay row and calling out the two notable rows). Keep `userguide/reference/settings-per-setup.md` (`internal/setupcensus/`) for config keys and pack kinds, and `render.FieldSet`/`HostUnimplemented` for the host-vs-jail field split rather than adding a second code capability table. Rejected alternative: a new code-level Derived-surface capability registry (duplicates `setupcensus` and `FieldSet` for a small, posture-specific table). | 2026-12-02 | [§2](#2-per-derived-surface-ro-degradation-table-cfp-d2) | folded into [`../reference/composed-file-permissions.md`](../reference/composed-file-permissions.md#per-derived-surface-ro-degradation) (2026-12-03) |
| <a id="CFP-D3"></a><a id="CFP-3"></a>**CFP-D3 ([CFP-3](#CFP-3))** | *Designer decision (2026-12-02, reversible by the owner).* **Yes — keep jail capture overlay sidecars per-workspace (`<workspace>/.yolo/prism/`).** Host provenance remains user-scoped (`~/.local/share/yolo-jail/host-provenance/`) because `yolo host apply` has no workspace; jail capture stays workspace-scoped so an in-jail edit in one workspace cannot silently override host truth in another, with cross-workspace promotion staying explicit (`yolo config promote` or user config). `KindGuest` remains Phase 7's call. Rejected alternative: per-machine jail capture sidecars (breaks workspace isolation and causes silent cross-workspace override drift). | 2026-12-02 | [§3](#3-capture-overlay-sidecar-scope-cfp-d3) | shipped; folded into [`../reference/composed-file-permissions.md`](../reference/composed-file-permissions.md#CFP-D3) (2026-12-03) |

---

## Open Questions

None. Every filed question is settled in the [Decision Ledger](#decision-ledger) ([CFP-1](#CFP-1)/[CFP-D1](#CFP-D1) through [CFP-3](#CFP-3)/[CFP-D3](#CFP-D3) are designer decisions from 2026-12-02 that the owner may overturn).
