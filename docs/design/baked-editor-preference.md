---
title: "yolo has an editor, and it should not — neovim is baked into every jail on every backend"
date: 2026-09-22
status: accepted
tags: [image, flake, core-floor, env, preferences, packs, macos-user]
summary: "neovim sits in coreFloorNames, so it is baked into the image AND installed into the darwin nix profile, and its stated justification is that yolo sets VISUAL=nvim unconditionally — a circular argument yolo wrote for itself. Seven places carry the preference. The fix is the move the repo already made for blocked tools: the core floor carries yolo's dependencies, a human's editor comes from their own config, and VISUAL stays unset unless named."
stage: DECIDED
next: "Implement Tasks t1–t3 in docs/design/baked-editor-preference-plan.md"
vantage:
  status-chip: true
---

# yolo has an editor, and it should not — neovim is baked into every jail on every backend

**Status:** 2026-12-08 — decided ([OQ-ED1](#OQ-ED1), [OQ-ED2](#OQ-ED2), [OQ-ED3](#OQ-ED3) ruled 2026-12-08; [OQ-ED4](#8-decision-ledger) decided as [ED-D1](#ED-D1)). Nothing built yet — `"neovim"` is still in `coreFloorNames` and both `VISUAL=nvim` copies are still constants. Code is cited by symbol, not by line.

> **In short.** The core floor should carry what yolo's own machinery cannot run without. An editor
> is a human's preference, and it belongs in that human's config.

**Why it matters.** The justification is circular, and it is written down as one:
the `coreFloorNames` entry in [`flake.nix`](../../flake.nix) says neovim is baked *"because the run env sets `VISUAL=nvim`
unconditionally … nvim must exist without any `mise_tools` entry."* yolo set that variable, so yolo
created the requirement it is now satisfying. Meanwhile a user who wants a different editor cannot
remove this one — `packages:` adds and never subtracts.

**The shape.** `neovim` leaves `coreFloorNames`; `VISUAL` is left unset unless the user names one;
the `vi`/`vim` aliases are dropped; and the host `~/.config/nvim` mount and boot copy step are
deleted.

**Cost.** The image moves once for everyone (it moves for any `flake.nix` change), and `VISUAL`
becomes a thing that can be unset — which is a behaviour change for Copilot's ctrl-g.

**Start at [§2](#2-dependency-or-preference--the-test-the-floor-does-not-apply)** — the test that
decides what the floor is for. The seven sites fall out of it.

**Reads with:** [`baked-editor-preference-plan.md`](baked-editor-preference-plan.md) (the companion
build hand-off), [`../reference/image-staging-vs-baking.md`](../reference/image-staging-vs-baking.md)
(what baking costs and when the image moves),
[`../reference/macos-user-provisioning.md`](../reference/macos-user-provisioning.md) (the
non-container floor, and [`OQ-P1`](../reference/macos-user-provisioning.md#oq-p1)'s exclusion list), [`program-delivery.md`](../reference/program-delivery/README.md) (the delivery routes an editor would
use instead).

---

## 1. Where the preference lives — seven sites

| # | Site | What it does |
| :--- | :--- | :--- |
| 1 | `coreFloorNames` in [`flake.nix`](../../flake.nix) | `"neovim"` in the image core, unconditional |
| 2 | `noncontainerFloorNames` in [`flake.nix`](../../flake.nix) | the **non-container** floor derives from the same list, so `macos-user` installs it into the darwin nix profile too |
| 3 | [`assemble.go`](../../internal/cli/run/assemble.go) | `-e VISUAL=nvim` on the container argv |
| 4 | [`shell.go`](../../internal/entrypoint/shell.go) | `export VISUAL=nvim` in the generated `.bashrc` — a second, independent copy |
| 5 | [`shell.go`](../../internal/entrypoint/shell.go) | `alias vi='nvim'` and `alias vim='nvim'` — yolo redirects two commands to a third program |
| 6 | `copyHostNvimConfig` in [`boot.go`](../../internal/entrypoint/boot.go), marked as the `nvim_config` boot step; the host half is the `--- host nvim config ---` bind in [`assemble.go`](../../internal/cli/run/assemble.go) | a whole boot step copying `/ctx/host-nvim-config` into `$HOME/.config/nvim` |
| 7 | the `/ctx` mountpoint `mkdir` in [`flake.nix`](../../flake.nix) | `$out/ctx/host-nvim-config` — an editor-specific mountpoint baked into the image |

The comment at site 1 also records that this was **promoted** rather than designed:
*"Was `mise_tools: {neovim: stable}` by default; a tool yolo wants in EVERY jail belongs in the
image, not a per-workspace mise store."* So the preference existed as a default `mise_tools` entry,
and the fix for a delivery problem moved it somewhere harder to remove.

> [!NOTE]
> **The briefing line was stale and has been corrected; it now has to move with this doc.**
> [`briefing.txt`](../../internal/cli/briefing.txt) used to tell every agent *"Editors: nvim
> (stable by default, configurable via `mise_tools`)"*. Since `ead07715` (2026-09-22) it reads
> *"Editors: nvim, baked into the image; override it with mise_tools"*, which is true today — and
> becomes false the moment [§3](#3-the-proposal) item 1 lands, so the briefing line is part of this
> change, not a follow-up. So is a second copy, found 2026-09-30: the *Tools & Runtimes* block of
> [`config_ref.txt`](../../internal/cli/config_ref.txt) says *"Editors: nvim (version configurable via
> mise_tools config)"*.

## 2. Dependency or preference — the test the floor does not apply

The floor is worth having. The question is what belongs in it, and there is a test that separates
the entries cleanly: **does yolo's own machinery stop working if this is absent?**

| Entry | Absent ⇒ what breaks | Verdict |
| :--- | :--- | :--- |
| `git` | identity composition, `packsrc` | dependency |
| `mise` | the whole tool-provisioning path | dependency |
| `nodejs_24` | the MCP/LSP wrappers, every `via: npm` program | dependency |
| `cacert` | TLS for every child yolo spawns | dependency |
| `neovim` | **nothing** — except `VISUAL=nvim`, which yolo set itself | **preference** |

That is the whole argument. Every other entry is something yolo needs in order to be yolo; neovim is
something a person might like, and the only thing that "needs" it is a variable yolo chose to export.

**The repo has already made this exact move once.** `defaultBlockedList()` is **empty**, and
`grep -r`/`find` interception moved into an opt-in **`guardrails`** pack — because a default that
assumed the image bakes `rg` and `fd` was false on `macos-user`. Same shape: a helpful default,
baked on an assumption, relocated to something a user opts into.

**And `flake.nix` already states the principle, one backend short.** The non-container floor drops
its own copy of anything the user declared themselves, and says why (the comment on
`noncontainerFloorNames`, [`flake.nix`](../../flake.nix)):

> *"Dropping the floor's copy lets the user's spec win, which is the only answer that is not a
> surprise."*

That reasoning is not backend-specific. It is applied on `macos-user` only because that is where a
version collision made it urgent.

### The rest of the floor: measured, and left to a follow-up

**`neovim` is not the only preference in the floor, and this doc rules on it alone**
([ED-D1](#ED-D1)). MEASURED 2026-09-22: `coreFloorNames` held 36 entries, and
`darwinpkg.ImageCoreNames` matched it entry for entry, so the drift gate holds. Applying the test
above mechanically (zero exec, zero env reference, zero manifest reference across `internal/`,
`cmd/` and `packs/`) split them 21 dependency, 13 preference, 2 pack-dependency.

The 13 with no consumer: `neovim`, `gh`, `sox`, `overmind`, `which`, `gnupatch`, `diffutils`,
`gzip`, `bzip2`, `xz`, `gnutar`, `unzip`, `zip`. In measured-bytes order the only ones worth a
decision are **neovim ~220 MB, sox ~100 MB, gh 41 MB, overmind 18 MB**; the remaining nine are
under 10 MB combined. Each other entry is its own call about what every jail carries, so a
follow-up takes them in that byte order, each with its own ruling, and none rides on neovim's.

> [!WARNING]
> **Two entries look like candidates and are not what they seem.**
>
> - **`ripgrep` and `fd` are NOT stale.** They are live dependencies of `packs/guardrails`, which
>   declares `requires` for both, and a blocker shim is generated only when its `replacement`
>   resolves on the agent's PATH. Drop them and guardrails **silently stops blocking** `grep`
>   and `find`, which is the failure mode that pack exists to prevent.
> - **`overmind`'s baked justification is false, but not for the reason to act on.** `flake.nix`
>   says "exercised by overmind isolation tests"; the test only echoes `$OVERMIND_SOCKET` and
>   `cat`s the socket path. The binary is never run.

The same audit found that `briefing.txt` and `config_ref.txt` told every agent that `gh` was
pre-authenticated, which nothing in a jail makes true. Both say it is not signed in since
2026-09-25, held by `TestBriefingDoesNotClaimGhIsAuthenticated` and
`TestConfigRefDoesNotClaimGhIsAuthenticated` (`internal/cli/briefingclaims_test.go`).

## 3. The proposal

1. **`neovim` leaves `coreFloorNames`** ([OQ-ED1](#OQ-ED1)). The fatal floor gate needs no change — dropping an entry is
   one of the two fixes its own error message offers
   (`noncontainerFloorPackages`, [`flake.nix`](../../flake.nix)). A user who wants it writes one `mise_tools` or `packages`
   entry in their own config, which is where a preference belongs.
2. **`VISUAL` is unset unless the user names one, with the launch saying so once** ([OQ-ED1](#OQ-ED1)).
   Both copies of the constant `VISUAL=nvim` (container `-e` and `.bashrc`) are removed. `EDITOR=cat` **stays**: it is
   not a preference, it is what stops `git commit` hanging an agent, and it has a stated reason.
3. **The two `.bashrc` aliases (`alias vi` / `alias vim`) are dropped**, with no new rule added to `AGENTS.md` ([OQ-ED3](#OQ-ED3)).
   Aliasing `vi` and `vim` to a third program overrides a command the user may have installed deliberately and points at nothing once nvim leaves the image.
4. **The host `~/.config/nvim` mount, `/ctx/host-nvim-config` mountpoint, and `nvim_config` boot copy step are deleted** ([OQ-ED2](#OQ-ED2)).
   No opt-in pack replaces them; a user who wants their editor config in the jail configures a mount in their own config or pack.

### What must not change

- **`EDITOR=cat`.** It is a dependency of agent behaviour, not a taste.
- **The `/lib` farm and the dynamic-linking story.** Removing an entry from the floor must not
  change how anything else resolves.
- **The floor's fatality.** A hole in the floor stays fatal; this removes an entry rather than
  softening the gate.
- **Anyone's existing setup, silently.** A user relying on baked nvim should be told once, not
  discover it when `vi` stops working.

## 4. Alternatives, with verdicts

| Alternative | Verdict |
| :--- | :--- |
| **A. Leave it; one editor in the image is harmless** | **Rejected** — it is not removable, so "harmless" is only true for people who happen to agree. `packages:` adds and never subtracts, which makes a baked preference permanent. |
| **B. Add an exclusion key so a user can drop a core entry** | **Runner-up, and the more general fix.** A `packages` subtraction would solve this and every future instance. Rejected *for this doc* because it is a new config surface answering a question that goes away once the floor holds dependencies only — and it would let a user break a real dependency. |
| **C. Move it to an opt-in `editor` pack** | **Rejected** ([OQ-ED2](#OQ-ED2)) — deletes the host-nvim-config mount and boot copy outright rather than creating a pack for editor config. |
| **D. Keep it baked but make `VISUAL` configurable** | **Rejected as the worst of both** — it keeps ~200 MB of somebody else's editor in every image while admitting the preference was wrong. |
| **E. Put it back as a default `mise_tools` entry** | **Rejected** — that is where it came from, and site 1's comment records the real problem with it: a per-workspace mise store is the wrong place for something wanted in every jail. The answer is *not in every jail*, not *a different store*. |

## 5. Risks

| Risk | Mitigation |
| :--- | :--- |
| **R1.** Copilot's ctrl-g stops working for a user who set nothing. | [OQ-ED1](#OQ-ED1) settled this: `VISUAL` is unset unless named, and the launch says once that no editor is configured so the user can act on it. |
| **R2.** A user's muscle-memory `vi` breaks. | The aliases going is the visible half of the change and belongs in release notes. `vi` resolving to nothing is a clearer signal than `vi` silently being a different editor. |
| **R3.** The image rebuild lands on everyone at once. | It is one rebuild, and the image moves for any `flake.nix` change already. The image gets smaller, which is the direction [`disk-footprint.md`](../reference/disk-footprint.md) wants. |
| **R4.** `macos-user` loses an editor it only just gained. | That backend's floor exists so the backend is usable at all; an editor is not part of that claim. The exclusion machinery it already has is where a carve-out would go if one is wanted. |
| **R5.** The change is made and nothing fails when the removal is reverted. | The done-conditions in [§6](#6-what-done-looks-like) are observable states of a fresh jail, not test names. |

## 6. What done looks like

1. A fresh jail with an empty config has **no `nvim`** on `PATH`, and the boot log has no
   `nvim_config` / editor-config copy step ([OQ-ED2](#OQ-ED2)).
2. `VISUAL` in that jail is unset ([OQ-ED1](#OQ-ED1)) in **both** copies (the container `-e` and
   the `.bashrc`), which is the pair that has drifted before, `vi`/`vim` are not aliased to `nvim`
   ([OQ-ED3](#OQ-ED3)), and the launch discloses once that no editor is configured.
3. `EDITOR` is still `cat`, and `git commit` in that jail still does not hang.
4. A user who declares an editor in their **own** config gets it, on both container backends and
   `macos-user` (verified on Linux via unit tests and `internal/darwinpkg/floor.go`'s drift gate;
   live `macos-user` execution remains a Mac witness).
5. `yolo check` does not report the floor as holed, `internal/darwinpkg/floor.go`'s drift gate
   still agrees with `flake.nix`, and embedded briefing/config-ref/skill texts no longer claim baked
   `nvim` or `/ctx/host-nvim-config`.
6. `flake.nix` removes `"neovim"` from `coreFloorNames` and `$out/ctx/host-nvim-config` from `/ctx`,
   with no other `coreFloorNames` entry changed ([ED-D1](#ED-D1)).

## 7. Open Questions

None — [OQ-ED1](#OQ-ED1), [OQ-ED2](#OQ-ED2), and [OQ-ED3](#OQ-ED3) were ruled on 2026-12-08 and compacted into [§8 Decision Ledger](#8-decision-ledger).

## 8. Decision Ledger

All open questions are ruled; implementation is still unbuilt.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-ED1"></a>[`OQ-ED1`](#OQ-ED1) | **Option A — `VISUAL` unset unless the user names one, with the launch disclosing it once; `neovim` leaves `coreFloorNames`.** Unset `VISUAL` fails legibly for Copilot's ctrl-g where a dangling `VISUAL=nvim` cannot. | 2026-12-08 | [§3 The proposal](#3-the-proposal) | unbuilt |
| <a id="OQ-ED2"></a>[`OQ-ED2`](#OQ-ED2) | **Option C — Delete the host `~/.config/nvim` mount, `/ctx/host-nvim-config` mountpoint, and `nvim_config` boot copy step.** No opt-in pack replaces them. | 2026-12-08 | [§3 The proposal](#3-the-proposal) | unbuilt |
| <a id="OQ-ED3"></a>[`OQ-ED3`](#OQ-ED3) | **Option B — Drop `alias vi` / `alias vim` from the generated `.bashrc`, with no new rule added to `AGENTS.md`.** | 2026-12-08 | [§3 The proposal](#3-the-proposal) | unbuilt |
| OQ-ED4 | **Is `neovim` the only preference in the floor? No; this doc rules on `neovim` alone.** Decided as an implementation choice, [ED-D1](#ED-D1), reversible: the other twelve entries with no consumer go to a follow-up in measured byte order, each needing its own ruling, and `ripgrep` and `fd` stay as live dependencies of the guardrails pack | 2026-09-30 | [The rest of the floor](#the-rest-of-the-floor-measured-and-left-to-a-follow-up) | nothing to build |
| <a id="ED-D1"></a>ED-D1 | *Implementation decision, [OQ-ED4](#8-decision-ledger).* **This doc rules on `neovim` alone; the rest of the floor audit is a follow-up.** The [measurement](#the-rest-of-the-floor-measured-and-left-to-a-follow-up) answered the factual question (neovim is not the only entry with no consumer), and what is left is the scope of this doc. Each other entry is a separate call about what every jail carries, so none is decided here, and none should ride on neovim's ruling. The follow-up takes them in the measured byte order: `sox`, `gh`, `overmind`, then the nine small ones. `ripgrep` and `fd` are not candidates: `packs/guardrails` generates its blockers only when they are on the agent's PATH. Reversible: the follow-up can be folded back into this doc | 2026-09-30 | [The rest of the floor](#the-rest-of-the-floor-measured-and-left-to-a-follow-up) | nothing to build |
