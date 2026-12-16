---
title: "Shared /home/agent/.cache across separate container PID namespaces"
date: 2026-12-16
status: accepted
stage: DECIDED
next: "Expand cache-pid-namespace-plan.md into a complete Option A implementation plan and cut bounded build items"
tags: [design, storage, cache, podman, pid-namespace]
summary: "Why sharing /home/agent/.cache across Podman containers in separate PID namespaces breaks kill -0 <pid> lock and temp cleanup, why yolo cannot enforce lock protocols on third-party tools, and the settled Option A behavior: ship namespace-safe briefing and doc guidance now and deliver workspace-private ~/.cache through cache-isolation.md."
vantage:
  status-chip: true
design-audit:
  open-oqs: []
---

# Shared `/home/agent/.cache` across separate container PID namespaces

**Status:** 2026-12-16 (drafted 2026-12-11). Decided ([`OQ-CPN1`](#OQ-CPN1) settled under Option A on 2026-12-16 as a designer's decision, reversible by owner); nothing built. Evidence verified at `3846258a0`.

> **In short.** Ordinary Podman jails share one machine-wide `/home/agent/.cache` while each container runs in its own Linux PID namespace, so `kill -0 <pid>` stale-lock or temp cleanup in one jail misreads PIDs from another jail. Because [`CI-DIR1`](cache-isolation.md#CI-DIR1) rules out leaving ordinary caches shared and [`CI-D9`](cache-isolation.md#CI-D9) selects workspace-private backing over per-launch isolation, yolo ships namespace-safe conventions now and delivers ordinary cache isolation through [`cache-isolation.md`](cache-isolation.md).

**Why it matters.** Concurrent Podman jails running tools that write PID-tagged lock or temp files under `/home/agent/.cache` either delete an active sibling jail's files on false `ESRCH` or wedge permanently on an accidental PID collision.

**The shape.** Document the cross-PID-namespace hazard and namespace-safe conventions now ([`CPN-D2`](#CPN-D2)), keep yolo's own `~/.cache` writers free of cross-container PID-liveness checks ([`CPN-D3`](#CPN-D3)), and isolate ordinary `/home/agent/.cache` per workspace via [`cache-isolation.md`](cache-isolation.md) ([`OQ-CPN1`](#OQ-CPN1)).

**Cost.** The immediate guidance slice touches four files with zero runtime cost. Workspace-private `~/.cache` ([`cache-isolation.md`](cache-isolation.md)) incurs a cold first launch per workspace and duplicated unaliased downloads, while avoiding per-launch cold restarts.

**Start at [§3](#3-settled-behavior-and-rejected-alternatives)** for the settled Option A behavior. [§2](#2-why-pid-liveness-cleanup-breaks-today) explains the failure modes and how they intersect with [`cache-isolation.md`](cache-isolation.md).

**Needs your ruling:** None.

**Reads with:** [`cache-pid-namespace-plan.md`](cache-pid-namespace-plan.md) (the companion implementation plan seed to expand against this settled Option A design), [`cache-isolation.md`](cache-isolation.md) (decided-but-unbuilt workspace-private ordinary cache design, [`CI-DIR1`](cache-isolation.md#CI-DIR1) and [`CI-D9`](cache-isolation.md#CI-D9)), [`jail-home.md`](../reference/jail-home.md#sharing-semantics) (shipped sharing scopes), [`disk-footprint.md`](../reference/disk-footprint.md#host-cas-aliasing) (`hostcas` PID-namespace note), and [`item-idea-ef76e71c8a.txt`](../intake/item-idea-ef76e71c8a.txt) (original shared-cache report).

---

## 1. Non-goals and settled constraints

A **PID namespace** (Linux [`pid_namespaces(7)`](https://man7.org/linux/man-pages/man7/pid_namespaces.7.html)) is an isolated process-ID number space per container; PID `42` in Jail A is invisible to Jail B and may belong to an unrelated process there.

Three constraints bound this design:

- **No runtime enforcement on third-party lock protocols ([`CPN-D1`](#CPN-D1)).** Yolo cannot rewrite arbitrary third-party tools (`pip`, `uv`, `npm`, `go`, `cargo`, test runners, custom scripts) or intercept `kill -0` calls inside a container without breaking legitimate same-container liveness checks. Runtime enforcement is therefore limited to yolo's own in-jail code; third-party tools are governed by isolation boundaries and documented conventions.
- **Document the PID-namespace hazard regardless of isolation choice ([`CPN-D2`](#CPN-D2)).** Even after ordinary `/home/agent/.cache` becomes workspace-private ([`cache-isolation.md`](cache-isolation.md)), explicitly shared mounts nested inside `~/.cache` (`hostcas` aliases under [`OQ-BF11`](../reference/disk-footprint.md#OQ-BF11) and user `cache_relocations` under [`OQ-CR1`](../reference/cache-relocation.md#OQ-CR1)) continue to span separate container PID namespaces and the host. Agents and tool authors therefore need clear guidance that PID-liveness (`kill -0 <pid>`) is invalid under shared cache trees and that PID-checked locks or temp files belong in per-container `/tmp` or `/run` (or must use kernel `flock`/`fcntl` advisory locks instead of PID files).
- **Keep yolo's own `~/.cache` writers PID-liveness-free ([`CPN-D3`](#CPN-D3)).** Yolo's own in-jail cache artifacts (such as `~/.cache/yolo-program-captures/` in [`programcaptures.go`](../../internal/entrypoint/programcaptures.go) and package-manager stamps) must not rely on cross-container `kill -0 <pid>` cleanup. Same-container liveness checks stay scoped to the calling container (for example, [`prelaunchrefresh.go`](../../internal/entrypoint/prelaunchrefresh.go) uses an owner token rather than `$$` alone across containers and sends `kill -0` only to its own local launcher PID).

## 2. Why PID-liveness cleanup breaks today

Today, every ordinary container launch (`podman-self` and `apple-container-self`) binds the single machine-wide `paths.GlobalCache()` directory read-write at `/home/agent/.cache` ([`run.go`](../../internal/cli/run/run.go), [`assemble_parts.go`](../../internal/cli/run/assemble_parts.go)), while each container runs in its own PID namespace.

When a tool in Jail A writes a lockfile or temp-cleanup marker containing its container-local PID (for example PID `42`) under `/home/agent/.cache/<tool>/`, a sibling Jail B inspecting that path with `kill -0 42` hits two failure modes:

1. **False dead (`ESRCH`).** PID `42` does not exist in Jail B's PID namespace, so Jail B treats Jail A's live lock or in-flight temp directory as orphaned and deletes or steals it while Jail A is still writing.
2. **False alive (PID collision).** Because every container starts numbering from PID 1, low PIDs routinely collide. If PID `42` happens to be an unrelated long-lived process in Jail B, Jail B treats an actually dead lock from Jail A as alive and blocks or leaks forever.

Neither the in-jail persistence briefing ([`persistencesection.go`](../../internal/jailcontent/persistencesection.go)) nor [`jail-home.md`](../reference/jail-home.md#sharing-semantics) or [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md) warns agents or users about this PID-namespace hazard. [`disk-footprint.md`](../reference/disk-footprint.md) notes only in passing that concurrent writers across PID namespaces are the status quo for `hostcas` stores.

### Interaction with ordinary cache isolation

[`cache-isolation.md`](cache-isolation.md) (`stage: DECIDED`, currently parked at item 45 in [`roadmap.md`](../plans/roadmap.md)) already specifies replacing the shared global `/home/agent/.cache` with **workspace-private persistent backing** (`<GlobalStorage>/ordinary-caches/<ws-key>/scopes/w/cache`) under designer decision [`CI-D9`](cache-isolation.md#CI-D9) (reversible by the owner):

- **What workspace-private `~/.cache` eliminates:** All cross-workspace PID-namespace collisions on ordinary unaliased caches (the dominant case when running parallel Podman jails across different repos or worktrees).
- **What remains cross-PID-namespace even after [`cache-isolation.md`](cache-isolation.md) ships:** Explicitly aliased host caches (`hostcas`), explicitly shared `cache_relocations`, and the rare case of two separate containers launched against the same workspace.
- **What `CI-D9` already rejected:** Strict per-launch (per-container) `/home/agent/.cache` isolation, because it repeats cold downloads on every restart, breaks warm restart, does not separate concurrent terminals attaching to one container, and multiplies teardown/residue work.

## 3. Settled behavior and rejected alternatives

### 3.1 Normative behavior (Option A)

[`OQ-CPN1`](#OQ-CPN1) is settled under **Option A** on 2026-12-16 as a **designer's decision (reversible by owner)**. It applies maintainer direction [`CI-DIR1`](cache-isolation.md#CI-DIR1) (2026-10-09: ordinary cache writes must not be a free-for-all) and designer decision [`CI-D9`](cache-isolation.md#CI-D9) (2026-12-02, reversible by owner: workspace-private persistent backing over strict per-launch isolation):

- **Update the in-jail persistence briefing now ([`CPN-D2`](#CPN-D2)).** Extend `persistenceSection` ([`persistencesection.go`](../../internal/jailcontent/persistencesection.go)) so that whenever `~/.cache` or another machine-shared cache is mounted, the briefing warns that jails run in separate PID namespaces. State that tools and scripts must not rely on `kill -0 <pid>` for lock or temp cleanup under `~/.cache`, and must put PID-checked locks and temp files in per-container `/tmp` or `/run` or use `flock`/`fcntl` advisory locks.
- **Mirror the convention in reference and user docs ([`CPN-D2`](#CPN-D2)).** Add the same guidance to [`jail-home.md`](../reference/jail-home.md#sharing-semantics), [`disk-footprint.md`](../reference/disk-footprint.md#host-cas-aliasing), and [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md). Cover both ordinary shared `~/.cache` (while it remains shared) and explicitly shared mounts (`hostcas` aliases and user `cache_relocations`) that continue to span PID namespaces after workspace isolation ships.
- **Audit yolo's own `~/.cache` writers ([`CPN-D3`](#CPN-D3)).** Verify that yolo's in-jail `~/.cache` writers (such as `~/.cache/yolo-program-captures/` in [`programcaptures.go`](../../internal/entrypoint/programcaptures.go) and package-manager stamp writers) contain no cross-container `kill -0 <pid>` cleanup. Keep same-container liveness checks (such as [`prelaunchrefresh.go`](../../internal/entrypoint/prelaunchrefresh.go)) scoped to the calling container.
- **Deliver ordinary `/home/agent/.cache` isolation through [`cache-isolation.md`](cache-isolation.md) (`CI-D9`).** Do not build a second isolation mechanism here. Ordinary `/home/agent/.cache` moves to workspace-private persistent backing (`<GlobalStorage>/ordinary-caches/<ws-key>/scopes/w/cache`) when [`cache-isolation-plan.md`](cache-isolation-plan.md) slices S1–S5 ship. That ends cross-workspace PID-namespace collisions on ordinary caches while keeping restarts warm. This decision coordinates with roadmap item 45 without claiming an owner priority override on it.
- **What done looks like.** A running container jail's persistence briefing warns against `kill -0 <pid>` cleanup under shared caches. Reference and user docs carry the same rule for ordinary shared `~/.cache`, `hostcas`, and `cache_relocations`. Yolo's own `~/.cache` writers pass the `CPN-D3` audit. The companion plan and roadmap link ordinary `/home/agent/.cache` isolation to [`cache-isolation.md`](cache-isolation.md) slices S1–S5.

### 3.2 Rejected alternatives

- **Option B: Document conventions only and leave `~/.cache` permanently shared (rejected under [`OQ-CPN1`](#OQ-CPN1), 2026-12-16, designer's decision reversible by owner).** Leaving ordinary `/home/agent/.cache` permanently shared as a writable global directory conflicts with maintainer direction [`CI-DIR1`](cache-isolation.md#CI-DIR1) and leaves third-party tools that store PID files under `~/.cache` exposed across unrelated workspaces.
- **Option C: Isolate `/home/agent/.cache` per container launch (rejected under [`OQ-CPN1`](#OQ-CPN1), 2026-12-16, designer's decision reversible by owner).** [`CI-D9`](cache-isolation.md#CI-D9) already rejected strict per-launch isolation because it repeats cold downloads on every restart, breaks warm restart, does not separate concurrent terminals attaching to one container, and increases teardown churn. Explicitly shared mounts (`hostcas` aliases and `cache_relocations`) still span PID namespaces under per-launch isolation, so documented conventions remain necessary either way.

## 4. Decision Ledger

All rows below are **designer's decisions (reversible by owner)** grounded in container namespace semantics and existing cache architecture. None is a new owner ruling, and the owner may overturn any of them.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-CPN1"></a>[`OQ-CPN1`](#OQ-CPN1) | **Designer's decision (reversible by owner), Option A:** Ship namespace-safe lock and temp guidance in the in-jail persistence briefing and docs now (`CPN-D2`), keep yolo's own `~/.cache` writers free of cross-container PID-liveness checks (`CPN-D3`), and deliver ordinary `/home/agent/.cache` isolation through [`cache-isolation.md`](cache-isolation.md) workspace-private persistent backing (`CI-D9`, slices S1–S5) without overturning `CI-D9` or claiming an owner priority override on roadmap item 45. Rejects Option B (permanently shared `~/.cache`, conflicting with maintainer direction [`CI-DIR1`](cache-isolation.md#CI-DIR1)) and Option C (per-launch isolation, rejected by [`CI-D9`](cache-isolation.md#CI-D9)). | 2026-12-16, designer | [§3.1](#31-normative-behavior-option-a), [§3.2](#32-rejected-alternatives) | No |
| <a id="CPN-D1"></a>`CPN-D1` | **Designer's decision (reversible by owner):** Do not attempt syscall interception or binary rewriting to enforce namespace-safe locking on arbitrary third-party tools under `/home/agent/.cache`; address the hazard through isolation boundaries and documented conventions. | 2026-12-11, designer | [§1](#1-non-goals-and-settled-constraints) | No |
| <a id="CPN-D2"></a>`CPN-D2` | **Designer's decision (reversible by owner):** Document the cross-PID-namespace `kill -0 <pid>` hazard and namespace-safe lock/temp conventions (per-container `/tmp` or `/run`, or `flock`/`fcntl` advisory locks) in the in-jail persistence briefing ([`persistencesection.go`](../../internal/jailcontent/persistencesection.go)), [`jail-home.md`](../reference/jail-home.md#sharing-semantics), [`disk-footprint.md`](../reference/disk-footprint.md#host-cas-aliasing), and [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md). | 2026-12-11 (updated 2026-12-16), designer | [§1](#1-non-goals-and-settled-constraints), [§3.1](#31-normative-behavior-option-a) | No |
| <a id="CPN-D3"></a>`CPN-D3` | **Designer's decision (reversible by owner):** Keep yolo's own in-jail `~/.cache` writers free of cross-container PID-liveness (`kill -0 <pid>`) cleanup. | 2026-12-11, designer | [§1](#1-non-goals-and-settled-constraints), [§3.1](#31-normative-behavior-option-a) | No |

---

## 5. Queue hand-off

### Route shared cache PID-namespace design into build items

Concurrent Podman jails share one machine-wide `/home/agent/.cache` while each container runs in its own PID namespace. A tool that checks `kill -0 <pid>` on a shared lock or temp file can delete a live sibling jail's file or wedge on a PID collision. [`OQ-CPN1`](#OQ-CPN1) is settled under **Option A** (2026-12-16, designer's decision reversible by owner, grounded in [`CI-DIR1`](cache-isolation.md#CI-DIR1) and [`CI-D9`](cache-isolation.md#CI-D9)). Yolo ships the `CPN-D2` briefing and doc updates and audits its own `CPN-D3` cache writers now, while ordinary `/home/agent/.cache` isolation ships through [`cache-isolation.md`](cache-isolation.md) slices S1–S5. This design-seat item verifies the settled design against current HEAD, expands the companion plan seed for Option A, and cuts the bounded build items.

- **Outcomes:**
  - Confirm [`docs/design/cache-pid-namespace.md`](cache-pid-namespace.md) matches current HEAD under settled Option A ([`OQ-CPN1`](#OQ-CPN1), 2026-12-16, designer's decision reversible by owner) with zero open questions and `status: accepted` / `stage: DECIDED`.
  - Expand [`docs/design/cache-pid-namespace-plan.md`](cache-pid-namespace-plan.md) against the live tree into a complete Option A implementation plan with exact touchpoints, reuse points, tests, verification gates, and bounded build tasks.
  - Update [`docs/plans/roadmap.md`](../plans/roadmap.md) to reflect the settled Option A design and link the completed plan without claiming an owner priority override on roadmap item 45.
- **Agent Details:**
  - **Ref:** [`docs/design/cache-pid-namespace.md`](cache-pid-namespace.md), [`docs/design/cache-pid-namespace-plan.md`](cache-pid-namespace-plan.md), [`docs/design/cache-isolation.md`](cache-isolation.md), [`docs/intake/item-idea-ef76e71c8a.txt`](../intake/item-idea-ef76e71c8a.txt).
  - **Where:** `docs/design/cache-pid-namespace.md`, `docs/design/cache-pid-namespace-plan.md`, `docs/plans/roadmap.md`.
  - **Verify:** `uvx vantage-check check --strict docs/design/cache-pid-namespace.md docs/design/cache-pid-namespace-plan.md docs/plans/roadmap.md` and `uvx vantage-check index` report zero errors and zero open questions on `cache-pid-namespace.md`.

<!-- tillr: item id="item-design-cache-pid-namespace" seat="design" paths="docs/design/cache-pid-namespace.md,docs/design/cache-pid-namespace-plan.md,docs/plans/roadmap.md" from="item-idea-ef76e71c8a" prose="2" -->

- **c1:** Confirm [`docs/design/cache-pid-namespace.md`](cache-pid-namespace.md) reflects the settled Option A decision ([`OQ-CPN1`](#OQ-CPN1), 2026-12-16, designer's decision reversible by owner, grounded in [`CI-DIR1`](cache-isolation.md#CI-DIR1) and [`CI-D9`](cache-isolation.md#CI-D9)), stays at `status: accepted` and `stage: DECIDED` with zero open questions, and cites current live-tree symbols and evidence commit.
- **c2:** Promote [`docs/design/cache-pid-namespace-plan.md`](cache-pid-namespace-plan.md) from a design seed to a complete Option A implementation plan (covering the `CPN-D2` briefing and doc updates and `CPN-D3` writer audit, and coordinating ordinary `/home/agent/.cache` isolation with [`docs/design/cache-isolation-plan.md`](cache-isolation-plan.md) slices S1–S5 without overturning `CI-D9`) with file map, reuse points, verification gates, and bounded build tasks.
- **c3:** Update [`docs/plans/roadmap.md`](../plans/roadmap.md) to reflect the settled Option A design and link the completed plan (without claiming an owner priority override on roadmap item 45), with `uvx vantage-check check --strict` passing on all touched docs.
