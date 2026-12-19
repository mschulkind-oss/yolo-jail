---
title: "Empty per-side shadow mounts on repo migration: busy on rm, and when to mount them"
date: 2026-12-10
status: accepted
stage: DECIDED
next: "Promote docs/design/per-side-shadow-mounts-plan.md and cut bounded build items"
tags: [design, storage, per-side-paths, mounts, podman]
summary: "Why rm -rf .venv or node_modules fails with Device or resource busy inside a running container jail, why runtime unmount is rejected, and the owner ruling needed on default shadow-mount lifecycle."
vantage:
  status-chip: true
---

# Empty per-side shadow mounts on repo migration: busy on rm, and when to mount them

**Status:** 2026-12-18. Decided (owner ruled [`OQ-PSM1`](#OQ-PSM1)); nothing built yet. Evidence verified at `415c946`.

> **In short.** Container jails unconditionally bind-mount private directories over `/workspace/.venv` and `/workspace/node_modules` at launch, so `rm -rf` inside a running jail empties the directory and then fails with `Device or resource busy` (`EBUSY`). Runtime unmounting inside an unprivileged jail is rejected; the remaining call is whether default shadow mounts stay unconditional (documented) or stop attaching once a repo no longer uses Python or Node.

**Why it matters.** When a repository migrates from Python or Node to Rust inside a running Podman jail, `rm -rf .venv` fails with `Device or resource busy`, nothing in the in-jail briefing explains why, and restarting the jail today re-attaches the same empty mounts.

**The shape.** Keep shadow-mount changes at container launch only ([`PSM-D1`](#PSM-D1)), document conditional auto-shadowing and in-session `EBUSY` everywhere agents and users look ([`PSM-D2`](#PSM-D2)), and mount default `.venv` / `node_modules` shadows conditionally at launch when active — enabled by default, harmless when also listed explicitly in `per_side_paths`, and overridable off in workspace config ([`OQ-PSM1`](#OQ-PSM1)).

**Start at [§2](#2-why-rm--rf-fails-and-what-happens-on-restart)** for the mechanics. The settled default-mount policy is in [§3.2](#32-settled-default-shadow-mount-lifecycle) and [§4](#4-decision-ledger).

**Reads with:** [`per-side-shadow-mounts-plan.md`](per-side-shadow-mounts-plan.md) (companion implementation plan seed, ready to expand now that [`OQ-PSM1`](#OQ-PSM1) is settled), [`docs/reference/jail-state-separation-design.md`](../reference/jail-state-separation-design.md) (the shipped per-side shadow model), and [`item-idea-93b34d90be.txt`](../intake/item-idea-93b34d90be.txt) (original bind-mount cleanup report).

---

## 1. Non-goals and settled constraints

A **per-side shadow mount** (defined in [`docs/reference/jail-state-separation-design.md`](../reference/jail-state-separation-design.md#why-the-three-changes-are-one-change)) is a container bind mount from the workspace's private jail state directory over a workspace subpath such as `/workspace/.venv` or `/workspace/node_modules` so host and jail keep separate platform-built dependencies at the same path.

Three constraints bound this design before any product choice:

- **No runtime unmount inside a running container ([`PSM-D1`](#PSM-D1)).** Detaching a bind mount requires `CAP_SYS_ADMIN` in the container's mount namespace, which unprivileged jails drop and must never grant. Even if a host-side helper could unmount it, removing a shadow mid-session would expose the host's `/workspace/.venv` or `/workspace/node_modules` if a tool later recreated it before restart. Shadow-mount membership therefore changes only at container launch (`AtNextRestart`, matching [`changetiming.go`](../../internal/changetiming/changetiming.go)).
- **No teardown `rmdir` of host mountpoints ([`PSM-D3`](#PSM-D3)).** Podman creates empty `<workspace>/.venv` and `<workspace>/node_modules` mountpoint directories in the live host workspace when a bind mount targets them. Removing those directories at teardown was briefly tried and reverted the same day ([`venvShadowMountArgs`](../../internal/cli/run/mounts.go), which notes that teardown removal was `"REVERTED the same day (maintainer's call)"`) because `rmdir`-on-exit must be right about ownership, emptiness, and concurrent jails every time, and silently disappearing directories are worse to debug than empty ones.
- **Explicit declarations stay unconditional and compose cleanly.** Any path listed in config `per_side_paths` or declared via `env._.python.venv` in a workspace `mise` config continues to mount unconditionally on container launches. Listing `.venv` or `node_modules` explicitly in `per_side_paths` alongside auto-detection deduplicates cleanly (never errors or breaks), and workspace config can explicitly disable default auto-shadowing even when language manifests are present ([`OQ-PSM1`](#OQ-PSM1)).

## 2. Why `rm -rf` fails and what happens on restart

Today, container launches compute the shadow set from [`perside.DefaultRels`](../../internal/perside/perside.go), which unconditionally returns `{".venv", "node_modules"}` plus any `mise`-declared venv path, unioned with config `per_side_paths`. [`venvShadowMountArgs`](../../internal/cli/run/mounts.go) emits `-v <wsState>/venv-shadows/<rel>:/workspace/<rel>` for every valid entry that is not a host file or symlink.

That produces two surprises during a language migration (such as Python/Node to Rust):

1. **In-session `EBUSY` on `rm -rf`.** Running `rm -rf .venv` inside a running container deletes every file inside the shadow backing directory (`<wsState>/venv-shadows/.venv`), then calls `rmdir("/workspace/.venv")`. Because `/workspace/.venv` is an active mountpoint in the container's mount namespace, Linux VFS fails the `rmdir` with `Device or resource busy`.
2. **Restarting the jail does not clear default shadow mounts today.** Because `perside.DefaultRels` is unconditional, restarting the jail after deleting `pyproject.toml` and emptying `.venv` still bind-mounts both `.venv` and `node_modules` on the next launch, and Podman still creates empty mountpoint directories in the host workspace if they were removed on the host.
3. **Documentation does not explain `EBUSY`.** [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md#workspace-mounts-and-host-files) (footnote `[^leftover]`) and [`docs/reference/jail-state-separation-design.md`](../reference/jail-state-separation-design.md#why-the-three-changes-are-one-change) note that empty directories may remain on the host after exit, but neither they, `yolo config-ref`, nor the in-jail persistence briefing ([`persistenceSection`](../../internal/jailcontent/persistencesection.go)) tell an agent that active shadow mountpoints cannot be removed with `rm -rf` while the jail is running.

## 3. Baseline behavior and options

### 3.1 Baseline independent of the open ruling

- **Document in-session `EBUSY` everywhere an agent or user looks ([`PSM-D2`](#PSM-D2)).** Update the in-jail persistence briefing ([`persistenceSection`](../../internal/jailcontent/persistencesection.go)) so agents know that active per-side paths are bind mounts whose contents can be deleted with `rm -rf` while the empty mountpoint itself stays busy until the container stops. Mirror that explanation in [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md#workspace-mounts-and-host-files) (footnote `[^leftover]`), the `per_side_paths` entry in [`config_ref.txt`](../../internal/cli/config_ref.txt), and [`docs/reference/jail-state-separation-design.md`](../reference/jail-state-separation-design.md#why-the-three-changes-are-one-change).
- **Keep one shared shadow-set resolver ([`PSM-D3`](#PSM-D3)).** Whatever rule [OQ-PSM1](#OQ-PSM1) selects must live in one place ([`internal/perside`](../../internal/perside/perside.go)) so container mount assembly ([`venvShadowMountArgs`](../../internal/cli/run/mounts.go)), workspace-skill exclusion ([`perSideShadowRels`](../../internal/cli/run/workspaceskills.go)), and the persistence briefing ([`persistenceMapForSources`](../../internal/cli/run/persistencemap.go)) never disagree about which paths are shadowed.

### 3.2 Settled default shadow-mount lifecycle

By owner ruling ([`OQ-PSM1`](#OQ-PSM1)), default `.venv` and `node_modules` shadow mounts use **conditional launch-time mounting (Option B)** with explicit controls and clear documentation:

- **Default-enabled auto-detection:** At container launch, attach `.venv` only when a Python manifest (`pyproject.toml`, `requirements.txt`, `Pipfile`) exists or either the host `.venv` or shadow backing dir is non-empty; attach `node_modules` only when `package.json` exists or either the host `node_modules` or shadow backing dir is non-empty. Because Podman creates an empty host mountpoint on earlier launches, checking **non-emptiness** (not bare directory existence) ensures migrated or non-Python/Node repos drop empty mountpoints cleanly on restart.
- **Harmless explicit opt-in:** Explicitly listing `.venv` or `node_modules` in `per_side_paths` always turns that shadow mount on and deduplicates cleanly with auto-detection (two ways to enable, never a conflict or error).
- **Workspace config opt-out:** Workspace config must be able to disable default auto-shadowing for `.venv` / `node_modules` even when manifest files are present.
- **Clear documentation everywhere:** Document both conditional auto-shadowing (including the restart boundary when bootstrapping Python/Node in a fresh repo and how to opt in/out) and in-session `EBUSY` across the in-jail persistence briefing, `yolo config-ref`, [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md#workspace-mounts-and-host-files), and [`docs/reference/jail-state-separation-design.md`](../reference/jail-state-separation-design.md#why-the-three-changes-are-one-change) so agents stay on the happy path and are never surprised.

---

## 4. Decision Ledger

The `PSM-D*` rows below are **designer's decisions** grounded in container security boundaries and existing codebase rulings (reversible by the owner); [`OQ-PSM1`](#OQ-PSM1) is a settled owner ruling.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="PSM-D1"></a>`PSM-D1` | **Designer's decision (reversible by owner):** Never unmount per-side shadow bind mounts from inside a running container (`CAP_SYS_ADMIN` confinement boundary and mid-session host-leakage prevention). Shadow-mount membership changes only at container launch (`AtNextRestart`). | 2026-12-10 | [§1](#1-non-goals-and-settled-constraints) | No |
| <a id="PSM-D2"></a>`PSM-D2` | **Designer's decision (reversible by owner):** Document that active per-side shadow mounts return `Device or resource busy` (`EBUSY`) on `rm -rf` inside a running container (emptying contents while leaving the mountpoint until stop) across the in-jail persistence briefing ([`persistenceSection`](../../internal/jailcontent/persistencesection.go)), [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md#workspace-mounts-and-host-files), `yolo config-ref`, and [`docs/reference/jail-state-separation-design.md`](../reference/jail-state-separation-design.md#why-the-three-changes-are-one-change). | 2026-12-10 | [§3.1](#31-baseline-independent-of-the-open-ruling) | No |
| <a id="PSM-D3"></a>`PSM-D3` | **Designer's decision (reversible by owner):** Keep the existing maintainer decision not to `rmdir` host mountpoints at container teardown ([`venvShadowMountArgs`](../../internal/cli/run/mounts.go)), and keep container mount assembly, workspace-skill exclusion, and persistence briefing reading one shared shadow-set resolver in `internal/perside`. | 2026-12-10 | [§1](#1-non-goals-and-settled-constraints), [§3.1](#31-baseline-independent-of-the-open-ruling) | No |
| <a id="OQ-PSM1"></a>[`OQ-PSM1`](#OQ-PSM1) | **Owner ruling (Option B + explicit controls & docs):** Mount default `.venv` and `node_modules` shadows conditionally at launch when a language manifest or non-empty host/shadow dir exists (enabled by default); deduplicate harmlessly if explicitly listed in `per_side_paths`; provide a workspace-config opt-out even when manifests exist; and clearly document the behavior across all briefing/reference/config docs so agents are never surprised. | 2026-12-18 | [§3.2](#32-settled-default-shadow-mount-lifecycle) | No |

---

## 5. Queue hand-off

### Route per-side shadow mount design into build items

When a repository migrates away from Python or Node inside a running Podman jail, deleting the old dependency directory fails with a busy mountpoint error because the container unconditionally bind-mounts private shadow directories over `.venv` and `node_modules`, and restarting the jail re-attaches them. Because deciding whether default shadow mounts stay unconditional, gate on workspace manifests and non-empty directories at launch, or gain a config opt-out is a product trade-off owned by the maintainer ([OQ-PSM1](#OQ-PSM1)), this design-seat item waits on that ruling, then folds the answer into this document, expands the companion implementation plan, and cuts the settled build items.

- **Outcomes:**
  - Fold the owner's ruling on default shadow-mount lifecycle into the normative design and Decision Ledger and mark the design accepted.
  - Expand the companion implementation plan seed against the live tree with exact touchpoints, tests, and verification gates.
  - Declare the bounded build items for the in-jail briefing and documentation updates plus any launch-time mount gating or config opt-out the ruling selects.
- **Agent Details:**
  - **Ref:** [`docs/design/per-side-shadow-mounts.md`](per-side-shadow-mounts.md), [`docs/design/per-side-shadow-mounts-plan.md`](per-side-shadow-mounts-plan.md), [`docs/intake/item-idea-93b34d90be.txt`](../intake/item-idea-93b34d90be.txt).
  - **Where:** `docs/design/per-side-shadow-mounts.md`, `docs/design/per-side-shadow-mounts-plan.md`, `docs/plans/roadmap.md`.
  - **Verify:** `uvx vantage-check check --strict docs/design/per-side-shadow-mounts.md docs/design/per-side-shadow-mounts-plan.md docs/plans/roadmap.md` and `uvx vantage-check index` report zero errors and zero open questions on `per-side-shadow-mounts.md`.

<!-- tillr: item id="item-design-per-side-shadow-mounts" seat="design" paths="docs/design/per-side-shadow-mounts.md,docs/design/per-side-shadow-mounts-plan.md,docs/plans/roadmap.md" from="item-idea-93b34d90be" prose="2" -->

- **c1:** Fold the owner's ruling on [OQ-PSM1](#OQ-PSM1) into the normative body and Decision Ledger of [`docs/design/per-side-shadow-mounts.md`](per-side-shadow-mounts.md), updating frontmatter to `status: accepted` and `stage: DECIDED`.
- **c2:** Promote [`docs/design/per-side-shadow-mounts-plan.md`](per-side-shadow-mounts-plan.md) from a design seed to a complete implementation plan with file map, reuse points, verification gates, and bounded build tasks.
- **c3:** Update [`docs/plans/roadmap.md`](../plans/roadmap.md) to reflect the settled design and link the completed plan, with `uvx vantage-check check --strict` passing on all touched docs.
