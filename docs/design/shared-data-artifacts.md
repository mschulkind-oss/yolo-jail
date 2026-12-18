---
title: "Shared data artifacts: declarative cross-workspace data caches and catalogs"
date: 2026-12-11
status: accepted
stage: DECIDED
next: "Complete remaining closure and wiring tasks in docs/design/shared-data-artifacts-plan.md (Slice 1 fail-closed attribution and tar.zst alignment, [storage] fast/cold tier roots and private request/allow wiring, and yolo run automatic broker/pin lifecycle)"
tags: [design, storage, artifacts, catalogs, reflink, live-apply, broker]
summary: "Declarative, content-addressed cross-workspace data cache and catalog system for jails: host-owned download, sha256 verification, and hardened extraction (zero host code execution); zero-approval public artifacts and dynamic HTTP(S)/pack catalogs; zero-restart live in-session discovery and exposure; and read-only vs copy-on-write (reflink/clonefile) exposure with honest per-setup and per-filesystem capability reporting. Cross-workspace agent-promoted derived assets are explicitly out of scope for v1."
vantage:
  status-chip: true
---

# Shared data artifacts: declarative cross-workspace data caches and catalogs

**Status:** 2026-12-18. All three owner rulings ([`OQ-SDA1`](#OQ-SDA1)–[`OQ-SDA3`](#OQ-SDA3)) settled. Core host artifact store, hardened v1 archive extraction (`raw`, `tar`, `tar.gz`/`tgz`, `zip`), trust classification, fail-closed `cow` probing/gating, base `[[artifact_catalogs]]`/`[[artifacts]]` config parsing, `yolo artifacts` CLI, `yolo stores`/`yolo prune` visibility, RO Podman mount planning, loopback-TLS broker library (`internal/sharedartifacts/broker.go`), and the Slice 4 integration test (`integration/sharedartifacts_test.go`) are landed; remaining Slice 1 fail-closed closure deltas (`ExposeArtifact` ledger validation before full copy, `tar.zst` fail-closed alignment) and Slice 2–3 wiring (`[storage]` `fast`/`cold` tier roots, `changetiming.AppliedNow`, `yolo request`/`yolo allow` private artifact integration, `yolo run` automatic broker/pin lifecycle, and macOS `SharedArtifactReads` runtime wiring) are tracked in [`shared-data-artifacts-plan.md`](shared-data-artifacts-plan.md). Verified against `8afab5ca8`.

> **In short.** Multiple workspaces running in separate jails repeatedly download and store identical gigabyte-scale datasets (such as Android emulator system images, model weights, or test fixtures) because yolo has no shared, content-addressed data cache. A declarative host-owned artifact store and live artifact broker let workspaces pin public or private artifacts and catalogs once, share verified bytes across jails with read-only or copy-on-write exposure, and discover or materialize artifacts live without restarting the jail.

**Why it matters.** Four Android workspaces on one host currently download four independent copies of the same emulator image, pick storage locations blindly without knowing which tier has fast disk or efficient copy-on-write cloning, and have no way to pull a new shared dataset into a running session without a restart.

**The shape.** Workspace and user configs declare catalogs and pinned artifacts; a host-owned content-addressed store deduplicates downloads by `sha256` across storage tiers; a host artifact broker handles live discovery and materialization over loopback TLS; and jails mount or clone artifacts read-only or copy-on-write with truthful per-tier capability reporting.

**Cost.** New user and workspace config tables (`[[artifact_catalogs]]` and `[[artifacts]]`), a new host artifact broker subcommand and `yolo artifacts` CLI verb, a pre-mounted read-only shared artifact root in jails, and one LRU/pin metadata index under the host cache tier.

**Start at [§2](#2-architecture-components-ownership-and-live-flow)** for the component boundaries and live in-session flow. The settled owner rulings and designer decisions are in [§4 Decision Ledger](#4-decision-ledger).

**Reads with:** [`shared-data-artifacts-plan.md`](shared-data-artifacts-plan.md) (the companion implementation plan tracking landed slices and remaining closure/wiring tasks), [`good-citizen-storage-management.md`](good-citizen-storage-management.md) (owns the four storage tiers and `yolo paths`), [`zero-restart-live-operation.md`](zero-restart-live-operation.md) (owns pre-wired broker doorways and live in-session broker activation), and [`boundary-broker.md`](boundary-broker.md) (existing `yolo request` / `yolo allow` approval store reused for private artifacts).

---

## 1. Non-goals and settled constraints

A **data artifact** *(coined here)* is an immutable, versioned or digest-pinned binary file or archive (such as an Android system image, ML model weights, or a test fixture bundle) that multiple workspaces use inside their jails without each workspace downloading its own copy.

An **artifact catalog** *(coined here)* is a declarative manifest (fetched from an HTTP(S) URL or shipped inside a pack) that maps human-readable artifact names and versions to download URLs, `sha256` digests, byte sizes, archive formats, and optional storage-tier hints.

Nine settled constraints bound this design before any owner policy choice:

- **Zero host code execution ([`SDA-D1`](#SDA-D1)).** The host downloads bytes, verifies the `sha256` digest, and runs hardened built-in archive extraction for the v1 Go standard-library formats (`raw`, `tar`, `tar.gz`/`tgz`, `zip`). Extraction rejects path traversal (`..` or absolute paths), symlink/hardlink escapes outside the target root, device/FIFO nodes, and setuid/setgid bits. `tar.zst` is deferred from v1 until a pure-Go zstd decoder is vendored (designer's decision under `SDA-D1`, which the owner may overturn); both config validation and `ExtractArchive` must reject `tar.zst` fail-closed naming the supported v1 formats rather than admitting a format extraction cannot unpack. The host never runs post-install scripts, container hooks, or external extractor plugins.
- **Strict public vs. private trust boundary ([`SDA-D2`](#SDA-D2), [`OQ-SDA2`](#OQ-SDA2)).** Public HTTP(S) catalogs and digest-pinned public artifacts fetched with zero host credentials run with zero approval prompts. Private artifacts (requiring host credentials, local host files, or authenticated endpoints) reuse `yolo request` / `yolo allow` and the boundary broker's approval store rather than inventing a second permissioning system.
- **Zero-restart live in-session operation ([`SDA-D3`](#SDA-D3)).** An agent inside a running jail can list catalogs, inspect which artifacts are already cached vs. remote, inspect storage-tier capabilities (`yolo artifacts list --json`, `yolo artifacts tiers --json`), and trigger download and exposure (`yolo artifacts ensure <ref>`) without restarting the jail. This relies on a pre-mounted read-only shared artifact root and on-demand host broker activation defined in [`zero-restart-live-operation.md`](zero-restart-live-operation.md).
- **Read-only and copy-on-write exposure with honest capability reporting and storage attribution ([`SDA-D4`](#SDA-D4), [`OQ-SDA3`](#OQ-SDA3)).** Every workspace artifact binding chooses `mode = "ro"` (default, shared read-only view) or `mode = "cow"` (copy-on-write clone into a writable target via filesystem `reflink` on Linux XFS/btrfs or `clonefile` on macOS APFS). Every setup reports truthfully per mounted tier whether `ro`, `cow`, `reflink`/`clonefile`, and live exposure are supported. When `mode = "cow"` targets a filesystem without block cloning, yolo fails closed with a capability report naming cloning-capable tiers and the exact byte cost of a full copy, and performs a full copy only on explicit opt-in — validating the attribution ledger up front (never copying bytes without recording them) and recording the copied bytes against the requesting workspace/consumer so future storage pressure and accounting know who caused what disk usage.
- **Storage tier coordination and pin-aware LRU eviction ([`SDA-D5`](#SDA-D5), [`OQ-SDA1`](#OQ-SDA1)).** Shared artifacts live under the shared cache tier coordinated with [`good-citizen-storage-management.md`](good-citizen-storage-management.md), with optional user-configured `fast` (NVMe) and `cold` (bulk) tier roots and a pin-aware 50 GiB LRU cap that never evicts artifacts pinned by a running jail. Workspaces may pass a `tier_hint` (`"fast"` or `"cold"`), which the host treats as an advisory preference bounded by user-configured tier roots and caps. Workspace config can never name arbitrary host filesystem paths.
- **One writer and concurrent fetch deduplication ([`SDA-D6`](#SDA-D6)).** Only the host artifact broker writes to the content-addressed store. Concurrent `ensure` requests for the same `sha256` from multiple jails join one in-flight download via singleflight and a per-digest host lock file, writing to `<store>/staging/<digest>.part` and renaming atomically into `<store>/sha256/<digest>` only after digest verification and extraction finish.
- **Explicit v1 non-goal: no cross-workspace agent-promoted derived assets ([`SDA-D7`](#SDA-D7)).** Agents inside a jail cannot publish or promote derived files into the cross-workspace artifact store in v1. Per-workspace build outputs stay in `build-cache-keyed` or `.yolo/durable/`. This may be revisited only after a concrete cross-workspace need appears.
- **Degenerate inputs, failure paths, and defaults ([`SDA-D8`](#SDA-D8)).** Empty catalog and artifact lists are valid no-ops. Duplicate references with matching `sha256` collapse into one entry; duplicate references with conflicting digests fail closed before any network call. A `sha256` mismatch deletes the staged file immediately and returns a structured refusal naming expected and observed digests. Network fetches default to a 30-second connect timeout, 3 retries with exponential backoff (1s, 4s, 16s), and honor caller cancellation. Hardened archive extraction defaults to a maximum of 50,000 entries, 100x compression expansion ratio, and 64 GiB uncompressed output.
- **Observability and done-state ([`SDA-D9`](#SDA-D9)).** Operators and agents observe artifact state through `yolo artifacts list --json`, `yolo artifacts tiers --json`, `yolo artifacts status --json`, and `yolo stores` (reporting cached bytes, active running-jail pins, storage tier placement, and `reflink`/`clonefile` capability per setup).

## 2. Architecture: components, ownership, and live flow

Four components divide configuration, host-side materialization, live transport, and in-jail exposure:

1. **Declarations (`[[artifact_catalogs]]` and `[[artifacts]]`).** User config may register shared catalogs and tier roots; workspace config may register workspace-local public HTTP(S) catalogs and pin artifacts by catalog reference (`<catalog>/<name>@<version>`) or direct public URL plus `sha256`, along with a jail target path, exposure `mode` (`"ro"` or `"cow"`), and optional `tier_hint`.
2. **Host Artifact Store (single writer).** Stores verified raw or extracted payloads under `<tier-root>/sha256/<digest>/` (immutable once published, mounted read-only into jails) and maintains a small pin/LRU index tracking which running jails currently reference each digest.
3. **Host Artifact Broker (loopback TLS).** Runs on the host behind the pre-wired loopback-TLS doorway ([`zero-restart-live-operation.md`](zero-restart-live-operation.md)). It serves four RPCs to in-jail `yolo artifacts`: `tiers` (report configured tiers and filesystem capabilities), `list` (merge catalogs with cached status), `ensure` (singleflight fetch, verify, extract, pin, and expose), and `status` (cached bytes and active pins).
4. **In-Jail Exposure.** At launch (and live during a session), the jail sees the shared artifact store mounted read-only at `/var/lib/yolo-artifacts/ro`. For `mode = "ro"`, `yolo artifacts ensure` returns the read-only path (or links/binds it at the declared target when supported). For `mode = "cow"`, the jail or host clones the immutable payload from the read-only tier into the jail's writable target path using `reflink`/`clonefile` when supported on that tier.

```mermaid
flowchart LR
  WS["Workspace Config (catalogs, pins)"] --> CLI["In-Jail yolo artifacts CLI"]
  CLI -->|"loopback TLS (ensure / list / tiers)"| BRK["Host Artifact Broker"]
  BRK -->|"singleflight fetch + sha256 + safe extract"| STG["Host Staging Dir"]
  STG -->|"atomic rename"| CAS["Content-Addressed Store (ro / cow source)"]
  CAS -->|"read-only mount"| RO["Jail /var/lib/yolo-artifacts/ro"]
  CAS -->|"reflink / clonefile (when supported)"| COW["Jail Writable Target"]
```

### Live in-session flow

1. **Inspect capabilities (`yolo artifacts tiers --json`).** Before pulling a large image, the agent checks which storage tiers exist (`fast`, `cold`), how much free space is available, and whether `cow` (`reflink`/`clonefile`) works at its intended workspace path.
2. **Discover cached vs. available (`yolo artifacts list --json`).** The broker merges registered catalogs with the local `sha256` index so the agent immediately sees what is already cached locally vs. what must be downloaded.
3. **Materialize live (`yolo artifacts ensure <ref> [--mode ro|cow] [--target <path>]`).** If the digest is already in the store, the broker records a pin for this jail and returns immediately with zero network traffic. Otherwise, the broker fetches into staging, verifies `sha256`, extracts safely if archived, promotes atomically to the content-addressed store, and exposes the result.
4. **Release pins on exit.** Pins are keyed to live jail identity; when a jail stops, its pins are cleared and the store becomes eligible for normal LRU eviction.

## 3. Capability matrix across setups and filesystems

Capabilities are reported truthfully at runtime rather than assumed:

| Setup | Read-only (`ro`) | Copy-on-write (`cow`) | Live in-session `ensure` | Notes |
| :--- | :--- | :--- | :--- | :--- |
| `podman-self` (Linux XFS / btrfs) | Supported (pre-mounted shared store) | Supported via `FICLONE` (`reflink`) when source and target share the filesystem | Supported via pre-mounted store + loopback broker | Reports per-mount filesystem `reflink` capability |
| `podman-self` (Linux ext4 / cross-fs) | Supported | No `reflink` (fails closed or copies only on explicit opt-in) | Supported | Capability JSON flags `reflink: false` and lists reflink-capable tiers |
| `apple-container-self` | Supported (shared host mount) | Depends on VirtioFS/guest mount semantics | Supported when host mount is pre-attached | Reports `reflink: false` if guest mount cannot clone |
| `seatbelt-self` / `seatbelt-yolo-account` (macOS APFS) | Supported (read-only grant to CAS dir) | Supported via APFS `clonefile` on same volume | Supported via loopback broker | Native APFS clone is instant and shares blocks |
| `host-self` | Supported | Supported on XFS/btrfs/APFS (`reflink`/`clonefile`) | Supported directly on host | Same CLI surface and catalog schema |

## 4. Decision Ledger

Owner rulings ([`OQ-SDA1`](#OQ-SDA1)–[`OQ-SDA3`](#OQ-SDA3)) were settled on 2026-12-15. All `SDA-D*` rows below are **designer's decisions** grounded in the owner's standing directives and repository invariants; the owner may overturn any `SDA-D*` row.

| ID | Decision | Rationale |
| :--- | :--- | :--- |
| <a id="OQ-SDA1"></a>[`OQ-SDA1`](#OQ-SDA1) | **Shared cache tier with optional fast/cold roots and pin-aware 50 GiB LRU cap** (owner ruling, 2026-12-15; [§1](#1-non-goals-and-settled-constraints)) | Places shared artifacts under the shared cache tier with optional fast/cold tier roots, pins every artifact held by a running jail against eviction, and prunes unpinned artifacts oldest-first above 50 GiB. |
| <a id="OQ-SDA2"></a>[`OQ-SDA2`](#OQ-SDA2) | **Zero-approval public HTTP(S) catalogs and digest-pinned public artifacts; request/allow for private artifacts** (owner ruling, 2026-12-15; [§1](#1-non-goals-and-settled-constraints)) | Avoids approval friction for open-network public fetches that use zero host credentials, while keeping private artifacts gated behind `yolo request` / `yolo allow`. |
| <a id="OQ-SDA3"></a>[`OQ-SDA3`](#OQ-SDA3) | **Fail closed on missing block cloning with upfront byte-cost disclosure, explicit full-copy opt-in, and per-consumer storage attribution** (owner ruling, 2026-12-15; [§1](#1-non-goals-and-settled-constraints), [§3](#3-capability-matrix-across-setups-and-filesystems)) | Refuses silent multi-gigabyte copies, names reflink-capable tiers and the exact space hit up front, allows an explicit full-copy opt-in, and records full-copy bytes against the requesting workspace/consumer for storage pressure and accounting. |
| <a id="SDA-D1"></a>`SDA-D1` | **Zero host code execution (v1 stdlib extractors)** | Host only downloads, verifies `sha256`, and extracts `raw`, `tar`, `tar.gz`/`tgz`, and `zip` via hardened built-in extractors with traversal/symlink/bomb caps. `tar.zst` is deferred from v1 until a pure-Go zstd decoder is vendored and fails closed at both config validation and `ExtractArchive` (designer's decision, 2026-12-18; owner may overturn). |
| <a id="SDA-D2"></a>`SDA-D2` | **Public vs. private trust split** | Private artifacts reuse `yolo request` / `yolo allow`; public artifacts use zero host credentials. |
| <a id="SDA-D3"></a>`SDA-D3` | **Zero-restart live operation** | Pre-mounted read-only shared artifact root plus loopback broker enables in-session `list`, `tiers`, and `ensure`. |
| <a id="SDA-D4"></a>`SDA-D4` | **Honest `ro` vs. `cow` reporting** | `yolo artifacts tiers --json` reports exact per-setup and per-filesystem `reflink`/`clonefile` support. |
| <a id="SDA-D5"></a>`SDA-D5` | **Storage tier coordination** | Honors user-scope tier roots (`fast`/`cold`) from [`good-citizen-storage-management.md`](./good-citizen-storage-management.md); workspace config never sets host paths. |
| <a id="SDA-D6"></a>`SDA-D6` | **Single writer and singleflight** | Host broker is sole writer; concurrent identical digests share one staged fetch and atomic rename. |
| <a id="SDA-D7"></a>`SDA-D7` | **No cross-workspace promoted assets in v1** | Explicitly deferred until a concrete real-world need justifies trust and provenance rules. |
| <a id="SDA-D8"></a>`SDA-D8` | **Hardened extraction and fetch bounds** | 30s connect timeout, 3 retries (1s/4s/16s), 50,000 files, 100x expansion, 64 GiB cap, fail-closed on digest conflict. |
| <a id="SDA-D9"></a>`SDA-D9` | **CLI and store observability** | `yolo artifacts list|tiers|ensure|status --json` and `yolo stores` expose size, pins, and tier capabilities. |
