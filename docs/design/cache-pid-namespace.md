---
title: "Shared /home/agent/.cache across separate container PID namespaces"
date: 2026-12-11
status: draft
stage: DESIGN
next: "Rule OQ-CPN1 on whether Podman jails isolate /home/agent/.cache per workspace or per launch, or rely on documented namespace-safe conventions"
tags: [design, storage, cache, podman, pid-namespace]
summary: "Why sharing /home/agent/.cache across Podman containers in separate PID namespaces breaks kill -0 <pid> lock and temp cleanup, why yolo cannot enforce lock protocols on third-party tools, and the owner ruling needed between workspace-private cache isolation, per-launch isolation, and documentation-only conventions."
vantage:
  status-chip: true
design-audit:
  content-sha256: "7c4c137e3f149e2b625f564bdbeb6450b9b483f226a1756fde7469ee390ceafa"
  open-oqs:
    - OQ-CPN1
---

# Shared `/home/agent/.cache` across separate container PID namespaces

**Status:** 2026-12-11. Nothing built. Evidence verified at `faac12c68`.

> **In short.** Ordinary Podman jails bind one machine-wide cache directory at `/home/agent/.cache` while each container runs in its own Linux PID namespace, so `kill -0 <pid>` stale-lock or temp cleanup in one jail misreads PIDs written by another jail. Third-party lock conventions cannot be enforced by yolo, and explicit sharing (`hostcas`, `cache_relocations`) still spans PID namespaces even after workspace isolation ships; the owner ruling is whether to pair documented namespace-safe conventions with workspace-private `~/.cache` ([`cache-isolation.md`](cache-isolation.md)), keep `~/.cache` shared with documentation only, or isolate `~/.cache` per launch.

**Why it matters.** Concurrent Podman jails running tools that write PID-tagged lock or temp files under `/home/agent/.cache` either delete an active sibling jail's files on false `ESRCH` or wedge permanently on an accidental PID collision in the checking container.

**The shape.** Document the cross-PID-namespace hazard and namespace-safe conventions regardless of isolation ([`CPN-D2`](#CPN-D2)), keep yolo's own `~/.cache` writers free of PID-liveness checks ([`CPN-D3`](#CPN-D3)), and rule on the `/home/agent/.cache` isolation boundary ([OQ-CPN1](#OQ-CPN1)).

**Cost.** Documentation-only touches four files and leaves unaliased ordinary caches shared across containers. Shipping workspace-private `~/.cache` ([`cache-isolation.md`](cache-isolation.md)) incurs cold first launches per workspace and duplicated unaliased downloads; per-launch isolation repeats cold downloads on every restart.

**Start at [§2](#2-why-pid-liveness-cleanup-breaks-today)** for the failure modes and how they intersect with [`cache-isolation.md`](cache-isolation.md). The owner decision is in [§4](#4-open-questions).

**Needs your ruling:** [OQ-CPN1](#OQ-CPN1).

**Reads with:** [`cache-pid-namespace-plan.md`](cache-pid-namespace-plan.md) (the implementation plan's seed, incomplete while [OQ-CPN1](#OQ-CPN1) is open), [`cache-isolation.md`](cache-isolation.md) (decided-but-unbuilt workspace-private ordinary cache design, [`CI-D9`](cache-isolation.md#CI-D9)), [`jail-home.md`](../reference/jail-home.md#sharing-semantics) (shipped sharing scopes), [`disk-footprint.md`](../reference/disk-footprint.md#the-shared-mise-tool-store) (`hostcas` PID-namespace note), and [`item-idea-ef76e71c8a.txt`](../intake/item-idea-ef76e71c8a.txt) (original Flapboard report `YOLO-JAIL-13`).

---

## 1. Non-goals and settled constraints

A **PID namespace** (Linux [`pid_namespaces(7)`](https://man7.org/linux/man-pages/man7/pid_namespaces.7.html)) is an isolated process-ID number space per container; PID `42` in Jail A is invisible to Jail B and may belong to an unrelated process there.

Three constraints bound this design before any product choice:

- **No runtime enforcement on third-party lock protocols ([`CPN-D1`](#CPN-D1)).** Yolo cannot rewrite arbitrary third-party tools (`pip`, `uv`, `npm`, `go`, `cargo`, test runners, custom scripts) or intercept `kill -0` calls inside a container without breaking legitimate same-container liveness checks. "Enforce" is therefore limited to yolo's own in-jail code; third-party tools are governed by isolation boundaries and documented conventions.
- **Document the PID-namespace hazard regardless of isolation choice ([`CPN-D2`](#CPN-D2)).** Even if ordinary `/home/agent/.cache` becomes workspace-private ([`cache-isolation.md`](cache-isolation.md)), explicitly shared mounts nested inside `~/.cache` — `hostcas` aliases ([`OQ-BF11`](../reference/disk-footprint.md#OQ-BF11)) and user `cache_relocations` ([`OQ-CR1`](../reference/cache-relocation.md#OQ-CR1)) — continue to be shared across separate container PID namespaces (and the host). Agents and tool authors therefore always need clear guidance that PID-liveness (`kill -0 <pid>`) is invalid under shared cache trees and that PID-checked locks or temp files belong in per-container `/tmp` or `/run` (or must use kernel `flock`/`fcntl` advisory locks instead of PID files).
- **Keep yolo's own `~/.cache` writers PID-liveness-free ([`CPN-D3`](#CPN-D3)).** Yolo's own in-jail cache artifacts (such as `~/.cache/yolo-program-captures/` in [`programcaptures.go`](../../internal/entrypoint/programcaptures.go) and package-manager stamps) must not rely on cross-container `kill -0 <pid>` cleanup; same-container liveness checks (such as [`prelaunchrefresh.go`](../../internal/entrypoint/prelaunchrefresh.go)) remain scoped to per-container state and the calling container's own PIDs.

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

## 3. Baseline behavior and options

### 3.1 Baseline independent of the open ruling

- **Update the in-jail persistence briefing ([`CPN-D2`](#CPN-D2)).** Extend [`persistenceSection`](../../internal/jailcontent/persistencesection.go) so when `~/.cache` (or any machine-shared cache) is mounted, the briefing states that jails run in separate PID namespaces: never rely on `kill -0 <pid>` lock or temp cleanup under `~/.cache`; put PID-checked locks and temp files in per-container `/tmp` or `/run`, or use `flock`/`fcntl` advisory locks.
- **Mirror the convention in reference and user docs ([`CPN-D2`](#CPN-D2)).** Add the same note to [`jail-home.md`](../reference/jail-home.md#sharing-semantics), [`disk-footprint.md`](../reference/disk-footprint.md), and [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md).

### 3.2 Options for `/home/agent/.cache` isolation and conventions

| Option | Behavior for `/home/agent/.cache` | Impact on `YOLO-JAIL-13` | Trade-off / cost |
| :--- | :--- | :--- | :--- |
| **A. Document conventions now; isolate per workspace via [`cache-isolation.md`](cache-isolation.md)** | Ship the briefing and doc guidance immediately, and promote/build [`cache-isolation.md`](cache-isolation.md) slices S1–S5 (`CI-D9` workspace-private persistent backing). | Eliminates cross-workspace PID collisions on ordinary caches; documents the remaining `hostcas` / `cache_relocations` boundary. | Cold first launch per workspace and duplicated unaliased downloads; requires completing the S1–S5 build slices ([`cache-isolation-plan.md`](cache-isolation-plan.md)). |
| **B. Document conventions only (keep shared `~/.cache` for now)** | Ship only the briefing and reference/user doc guidance; leave `paths.GlobalCache()` shared across ordinary Podman jails (keeping [`cache-isolation.md`](cache-isolation.md) parked). | Agents and custom scripts know to put PID-checked locks in `/tmp` or `/run` or use `flock`, but third-party tools using PID files under `~/.cache` remain exposed across concurrent jails. | Smallest change, zero cold-cache or disk-duplication cost, but leaves third-party PID-liveness corruption unfixed for concurrent workspaces. |
| **C. Isolate `/home/agent/.cache` per container/launch (overturning [`CI-D9`](cache-isolation.md#CI-D9))** | Give every container launch its own private `/home/agent/.cache` backing (default or opt-in), matching the container's PID namespace 1:1. | Eliminates cross-container PID collisions on ordinary caches even for two containers of the same workspace (`hostcas` aliases would still span namespaces unless disabled). | Repeats cold downloads on every restart, breaks warm restart, and increases teardown/storage churn. |

## 4. Open Questions

1. 💬 **OQ-CPN1: Should Podman jails isolate `/home/agent/.cache` per workspace or per launch, or rely on documented conventions?**

   Multiple Podman jails share one `/home/agent/.cache` while running in separate PID namespaces, so a tool checking `kill -0 <pid>` on a lock or temp file in `~/.cache` either deletes another jail's active file on false `ESRCH` or wedges on a PID collision.

   - **Option A: Document conventions now and isolate per workspace via [`cache-isolation.md`](cache-isolation.md).** Ships briefing/doc guidance immediately and prioritizes workspace-private `~/.cache` (`CI-D9`), ending cross-workspace collisions while keeping restarts warm.
   - **Option B: Document conventions only.** Leaves `~/.cache` shared across jails for now; zero cold-cache cost, but third-party PID-liveness tools stay exposed.
   - **Option C: Isolate `/home/agent/.cache` per container launch.** Overturns [`CI-D9`](cache-isolation.md#CI-D9) for 1:1 PID-namespace isolation, at the cost of cold restarts.

   <!-- vantage: question id=OQ-CPN1 leaning="Option A: document namespace-safe lock/temp conventions immediately in the in-jail briefing and docs, and resolve ordinary cache isolation via cache-isolation.md's workspace-private persistent backing (CI-D9) rather than per-launch isolation." -->

   _Leaning:_ Option A: document namespace-safe lock/temp conventions immediately in the in-jail briefing and docs, and resolve ordinary cache isolation via [`cache-isolation.md`](cache-isolation.md)'s workspace-private persistent backing ([`CI-D9`](cache-isolation.md#CI-D9)) rather than per-launch isolation.

   **Answer:**
   > _(empty: fill in when decided)_

---

## 5. Decision Ledger

All `CPN-D*` rows below are **designer's decisions** grounded in container namespace semantics and existing cache architecture; none is an owner ruling, and the owner may overturn any of them.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="CPN-D1"></a>`CPN-D1` | **Designer's decision (reversible by owner):** Do not attempt syscall interception or binary rewriting to enforce namespace-safe locking on arbitrary third-party tools under `/home/agent/.cache`; address the hazard through isolation boundaries and documented conventions. | 2026-12-11 | [§1](#1-non-goals-and-settled-constraints) | No |
| <a id="CPN-D2"></a>`CPN-D2` | **Designer's decision (reversible by owner):** Document the cross-PID-namespace `kill -0 <pid>` hazard and namespace-safe lock/temp conventions (per-container `/tmp` or `/run`, or `flock`/`fcntl` advisory locks) in the in-jail persistence briefing ([`persistencesection.go`](../../internal/jailcontent/persistencesection.go)), [`jail-home.md`](../reference/jail-home.md#sharing-semantics), [`disk-footprint.md`](../reference/disk-footprint.md), and [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md) regardless of the ruling on [OQ-CPN1](#OQ-CPN1). | 2026-12-11 | [§1](#1-non-goals-and-settled-constraints), [§3.1](#31-baseline-independent-of-the-open-ruling) | No |
| <a id="CPN-D3"></a>`CPN-D3` | **Designer's decision (reversible by owner):** Keep yolo's own in-jail `~/.cache` writers free of cross-container PID-liveness (`kill -0 <pid>`) cleanup. | 2026-12-11 | [§1](#1-non-goals-and-settled-constraints) | No |

---

## 6. Queue hand-off

### Route shared cache PID-namespace design into build items

When multiple Podman jails run at the same time, they share one machine-wide cache directory while each container runs in its own process-ID namespace. Any tool or script that writes PID-tagged lock or temporary files into the shared cache and checks liveness with a process signal can delete an active sibling jail's files or wedge on a process-ID collision. Because choosing between prioritizing workspace-private cache isolation, keeping the shared cache with documented conventions only, or isolating caches per container launch is a product and priority trade-off owned by the maintainer ([OQ-CPN1](#OQ-CPN1)), this design-seat item waits on that ruling, then folds the answer into this document, expands the companion implementation plan, and cuts the settled build items.

- **Outcomes:**
  - Fold the owner's ruling on shared cache isolation and conventions into the normative design and Decision Ledger and mark the design accepted.
  - Expand the companion implementation plan seed against the live tree with exact touchpoints, tests, and verification gates.
  - Declare the bounded build items for the in-jail briefing and documentation updates plus any cache-isolation or scheduling changes the ruling selects.
- **Agent Details:**
  - **Ref:** [`docs/design/cache-pid-namespace.md`](cache-pid-namespace.md), [`docs/design/cache-pid-namespace-plan.md`](cache-pid-namespace-plan.md), [`docs/design/cache-isolation.md`](cache-isolation.md), [`docs/intake/item-idea-ef76e71c8a.txt`](../intake/item-idea-ef76e71c8a.txt).
  - **Where:** `docs/design/cache-pid-namespace.md`, `docs/design/cache-pid-namespace-plan.md`, `docs/plans/roadmap.md`.
  - **Verify:** `uvx vantage-check check --strict docs/design/cache-pid-namespace.md docs/design/cache-pid-namespace-plan.md docs/plans/roadmap.md` and `uvx vantage-check index` report zero errors and zero open questions on `cache-pid-namespace.md`.

<!-- tillr: item id="item-design-cache-pid-namespace" seat="design" paths="docs/design/cache-pid-namespace.md,docs/design/cache-pid-namespace-plan.md,docs/plans/roadmap.md" from="item-idea-ef76e71c8a" prose="2" -->

- **c1:** Fold the owner's ruling on [OQ-CPN1](#OQ-CPN1) into the normative body and Decision Ledger of [`docs/design/cache-pid-namespace.md`](cache-pid-namespace.md), updating frontmatter to `status: accepted` and `stage: DECIDED`.
- **c2:** Promote [`docs/design/cache-pid-namespace-plan.md`](cache-pid-namespace-plan.md) from a design seed to a complete implementation plan with file map, reuse points, verification gates, and bounded build tasks (coordinating with [`docs/design/cache-isolation-plan.md`](cache-isolation-plan.md) if Option A or C is chosen).
- **c3:** Update [`docs/plans/roadmap.md`](../plans/roadmap.md) to reflect the settled design and link the completed plan, with `uvx vantage-check check --strict` passing on all touched docs.
