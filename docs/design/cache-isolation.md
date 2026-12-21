---
title: "Ordinary jail caches must not be a writable free-for-all"
status: accepted
stage: DECIDED
next: "Promote docs/design/cache-isolation-plan.md to status: accepted, stage: DECIDED with planning-actions: none, depends-on: [cache-isolation.md], and ## Tasks (### Task s1–s5, plus s6 gated on Mac checks N1–N4 and A1–A5) re-mapped against the current tree"
tags: [design, storage, security]
---

# Ordinary jail caches must not be a writable free-for-all

**Status:** 2026-12-02 (audited at `1974d34e3`). Partially built: [CI-D7](#CI-D7)'s bounded traversal, credential/lock holds, and unit-directory removal shipped for the legacy global cache (`c840861ef`, `90808ebc5`, `ef3915620`, `f5080ca8b`); private scope allocation, grant refusal, admission fencing, positive classification, and native isolation remain unbuilt. [OQ-CI1](#OQ-CI1) and [OQ-CI2](#OQ-CI2) are settled 2026-12-02 as designer decisions [CI-D9](#CI-D9) and [CI-D10](#CI-D10) (reversible by the owner). Linux verification results (from `8f52d3561`) and the [Mac and rootless checks still owed](cache-isolation-plan.md#independent-native-experiment-owed) are in [the companion](cache-isolation-plan.md#verification-results-2026-10-09).

> **In short.** An agent's environment keeps ordinary cache writes within its workspace's trust, with fenced reclamation shipped beside isolation rather than postponed.

**Why it matters.** Today's shared writable cache lets an unrelated jail choose bytes another consumes or inspect its cached data.
**The shape.** One workspace-private persistent backing per workspace ([CI-D9](#CI-D9)), host-owned discovery, and fenced offered age reclamation ([CI-D10](#CI-D10)); sharing is an explicit, disclosed exception.
**Cost.** A cold first launch per workspace and duplicated downloads for unaliased caches; same-workspace sessions remain mutually trusted.
**Start at [§3](#3-scope-and-identity)** — workspace-private scope and the host-only anchor.
**Needs your ruling:** None. Every question is settled ([Decision ledger](#9-decision-ledger)); [CI-D9](#CI-D9) and [CI-D10](#CI-D10) are designer decisions that the owner may overturn.
**Reads with:** [research](../research/cache-trust-and-reclamation.md) (source findings), [companion](cache-isolation-plan.md) (verification results, owed Mac/rootless checks, and build hand-off sketch).

---

## 1. Direction and boundaries

The maintainer's direction is **not a writable cache free-for-all** ([CI-DIR1](#CI-DIR1)).
Ordinary launches use **workspace-private persistent backing** ([CI-D9](#CI-D9), designer decision, reversible by the owner) with **offered 30-day age reclamation** and no budget key ([CI-D10](#CI-D10), designer decision, reversible by the owner).

Governing constraints:

- **P1. Private by default.** No ordinary launch receives the machine-wide cache read-write
  merely because it is a jail. Another workspace is neither a trusted writer nor a cache reader.
- **P2. One resolved backing.** Admission, delivery, attach, inspection and reclaim agree
  on the directory actually in use; they do not independently reconstruct a default.
- **P3. Reclaim only known disposable bytes.** Positive ownership, known regenerability,
  known inactivity and consent are all required. A cache-shaped pathname is not enough.
- **P4. No safety inferred from age or locks.** Age is a retention rule, not liveness;
  a host lock which tools never take cannot authenticate cache bytes or protect live writers.
- **P5. Ship the lifecycle together.** Persistent private storage ships with discovery,
  bounded inspection, safe reclamation and truthful migration reporting on delivery day.

### What this does not isolate

This is **ordinary `.cache` isolation**, not all writable state isolation.
It does not split `/mise`, Rust/Cargo stores, selected machine-scope pack state,
credentials, the host environment, or `seatbelt-yolo-account`'s shared `_yolojail` uid.
The existing [state-separation contract](../reference/jail-state-separation-design.md)
and [native-account limitations](../reference/macos-user-home-tiers.md#seatbelt-does-the-read-only-half-of-a-bind-and-the-launcher-does-the-other)
remain. Same-workspace sessions remain mutually trusted.

No new arbitrary writable host root, cache quota/size knob, forced active eviction,
account-wide cleanup, credential reset or new administrative privilege is introduced.
[Storage tiers](storage-tiers.md), [shared-tool relocation](../reference/shared-tool-store-relocation.md)
(graduated, `STR-D1`–`STR-D6`), and [VM-local volumes](vm-local-volumes.md) (`DECIDED`, where
[VL-D10](vm-local-volumes.md#VL-D10) keeps `~/.cache` as a host-managed bind rather than a
VM-local disk) retain their independent decisions.

## 2. What exists, and what is missing

Audited against `1974d34e3` (2026-12-02):

- **Container ordinary cache.** `podman-self` and `apple-container-self` still bind
  `paths.GlobalCache()` (`<GlobalStorage>/cache`) writable at `/home/agent/.cache`
  ([`run.go:2544`](../../internal/cli/run/run.go#L2544),
  [`assemble_parts.go`](../../internal/cli/run/assemble_parts.go)). It is yolo-owned jail
  storage, not the host user's normal cache. Sealed builds already get private cache and mise
  directories via `sealedStores` ([`run.go:2547`](../../internal/cli/run/run.go#L2547)); their
  stronger contract stays.
- **Native macos-user ordinary cache.** Both `seatbelt-self` and `seatbelt-yolo-account` now
  give every workspace its own `HOME` (`<workspace>/.yolo/homes/<setup>`, `MMP-D5`/`MMP-D25`)
  and run under a deny-default Seatbelt profile (`610d94b42`, `1db71d8a4`). However, both still
  link `HOME/.cache` and `HOME/Library/Caches` out to their machine root `h.Machine`
  ([`darwinhomelayout.go:298-302`](../../internal/entrypoint/darwinhomelayout.go#L298-L302)):
  `paths.MacosUserMachineRootUnder(hostHome)` in `seatbelt-self`, and `/Users/_yolojail` in
  `seatbelt-yolo-account` ([`mode.go:74-90`](../../internal/macosuser/mode.go#L74-L90)). Two
  workspaces now run concurrently in both modes (the account-home hold was deleted in `610d94b42`),
  so sibling workspaces share that writable machine cache.
- **Host-cache aliasing (`hostcas`).** Under [OQ-BF11](../reference/disk-footprint.md#OQ-BF11)
  (ruled and built 2026-10-22, [`hostcas.go:1-70`](../../internal/hostcas/hostcas.go#L1-L70)),
  rootless Linux `podman-self` and macOS `seatbelt-self` alias a fixed list of existing host
  package caches (`pants-lmdb-store`, `npm-cacache`, `pnpm-store`, `pnpm-cache`, `yarn-cache`,
  `pip-cache`, `uv-cache`, `go-build-cache`, `go-mod-cache`, `cargo-registry`, `mise-downloads`)
  writable into the jail when the host directory already exists and passes every gate, disclosed
  on every launch. Everything not aliased — unaliased tools, tools whose host cache is absent or
  declined, and all launches on rootful Podman, macOS Podman, `apple-container-self`, and
  `seatbelt-yolo-account` — still writes into the shared ordinary `.cache`.
- **Cache purge and budget.** `PurgeCacheByAgeFrom` (`internal/prune/cachepurge.go`) now runs
  bounded 256-entry batched walks beneath `os.Root` (`CachePurgeBudget = 60s`), resumes via
  `CachePurgeCursor`, removes tool-trusted unit directories whole, holds credentials (`token`,
  `auth`) and lock/control files (`cacheHeld`), and leaves partial or failed passes unstamped
  (`internal/cli/run/housekeeping.go:355-430`). What remains missing is positive class admission
  (holding unlisted shapes instead of purging everything not explicitly held), host-owned
  discovery across private workspace scopes, per-scope admission fencing, and native reclaimer
  coverage for `seatbelt-self` and `seatbelt-yolo-account`.

A digest check verifies bytes against a digest, **not who chose the digest**.
For unaliased ordinary caches, an npm URL index or Go action index lets a writer select both
lookup and matching bytes; do not mistake "safe concurrent writers" for "safe adversarial
writers" between unrelated workspaces.

## 3. Scope and identity

**Workspace-private persistent backing** ([CI-D9](#CI-D9)) means the same workspace reuses its
cache across fresh jail launches; a distinct workspace receives distinct backing.
"Private" here is from other ordinary workspace jails, not from the host owner,
other sessions of that workspace, or explicitly shared exceptions (`hostcas` aliases and
user-configured `cache_relocations`).

The identity is the **exact resolved launching workspace**, not a basename, Git remote,
branch, repository content or the constant guest path `/workspace`.
Use the launcher's resolved absolute path as the recorded identity, preserving its existing
container naming contract ([`naming.go:24-95`](../../internal/runtime/naming.go#L24-L95)).
A shortened hash may name a directory but cannot authorize it: records must match the full
identity and opened directory. A case alias of one physical workspace joins the existing scope
only when device, inode, and case-folded path all match its record; otherwise it gets a fresh
scope and the mismatch is reported ([CI-D2](#CI-D2)).

### Where the backing may live

Use a **source-shaped root**: storage yolo derives from the recorded workspace identity,
not a user-supplied ambient directory.

- **Containers (`podman-self`, `apple-container-self`) and `seatbelt-self`:**
  `<GlobalStorage>/ordinary-caches/<ws-key>/scopes/w/cache`, where `<ws-key>` is the full
  SHA-256 hex of the resolved workspace path and `w` is the fixed workspace scope id
  ([CI-D1](#CI-D1), [CI-D9](#CI-D9)). This sits under the existing yolo-owned store but
  **outside** `GlobalCache()`, workspace/durable trees, and installed-program dedup roots.
  A `<workspace>/.yolo/` sidecar is forbidden: a jail can replace its source through `/workspace`
  before a runtime reopens it, and [the pinned delivery trace](../research/cache-trust-and-reclamation.md#runtime-delivery-retains-a-pathname-boundary)
  provides no portable inherited-descriptor replacement for that pathname boundary.
- **`seatbelt-yolo-account`:** `/var/yolo-jail/ordinary-caches/<ws-key>/scopes/w/cache`, with
  root-owned parents and a leaf writable by `_yolojail` ([CI-D4](#CI-D4)). The guest account
  cannot traverse `/Users/<host>` ([V3](cache-isolation-plan.md#v3-the-native-anchor-cannot-sit-under-the-host-home)).

The root and scope parent are host-only namespace anchors; ownership records (`record`), the
never-unlinked `admission.lock`, and `attempts/` sit outside the exposed `cache` leaf.
Expose **only** the selected content leaf, never its authority parent or another scope.
Guest writes may change leaf contents, not its parent entry. Host writers and reclaimers keep
that entry and its ancestors stable through starting/live/unknown holds and all potential
runtime reopens, including restart. Refuse links, replacements, or any conflicting grant
(`mounts` rw/ro, pack `mount`, `host_files`, `cache_relocations`) whose resolved source is the
root, an ancestor of it, or anything inside it other than the delivered leaf; name the grant
and ask the owner to narrow it and retry ([CI-D3](#CI-D3)).
Legacy global-cache mounts cannot reach the new sibling root, even on rollback.
If the leaf cannot be delivered under existing authority, stop rather than widen access or fall
back.

**Verified on Linux Podman, 2026-10-09** (rootful, nested; see
[V1](cache-isolation-plan.md#v1-the-host-only-anchor-holds-on-linux-podman)):

- No jail-writable bind on a real launch reaches the proposed parent.
- A guest cannot reach the parent or a sibling scope from the leaf.
- The runtime **reopens the source by pathname and follows links**, at `run` and again at
  every `start`. So the anchor's protection is that only host yolo can write the parents,
  across every restart.

Scope lifecycle rules:

- Restart at the same resolved workspace reuses the backing. Two concurrent launches of that
  workspace share it intentionally and join the same admission/liveness protection.
- Separate clones and worktrees have separate scopes even with identical repository contents.
- A moved workspace has a new resolved identity. Do not adopt an old cache solely because
  its basename matches or a record points at the new location. Report the mismatch; preserve
  prior bytes and admit a fresh empty child.
- Workspace deletion leaves a record for inspection, not authority to delete whatever later
  occupies the path. Missing/unreadable/changed backing is unknown, never an empty cache.
- A launch with no cache content creates an empty private backing; an empty selection of packs
  does not restore the global default. A read-only workspace grant does not make cache read-only.

## 4. Admission, delivery and attach

The host launcher is the sole writer of scope ownership and admission records, held outside
all jail-writable mounts. The agent/tool writes cache contents, never ownership authority.
Inventory reads; the host reclaimer deletes only what its independent rules admit.
Records name the full workspace identity, concrete backing identity, backend and lifecycle
state. Their serialization is the implementer's choice, not a public schema.

1. Resolve the workspace and selected scope once; validate allowed roots and conflicting
   grants ([CI-D3](#CI-D3)) **before creating**.
2. Enter the host launch/reclaim fence, verify full identity, and record **starting** before
   any consumer can use the backing. Create only absent managed directories using beneath-root
   `Mkdir` ([CI-D8](#CI-D8)), never `MkdirAll` on a joined path and never import data.
3. Refuse links at agent-replaceable managed components; open beneath checked real directories
   and preserve their identity through delivery. A changed root is a refusal, not a new grant.
   Checked-root helpers protect operations through their handles, **not a later runtime reopen
   by pathname**; protection across reopens comes from the host-only anchor above, not another
   final `Lstat` or an unproved `/proc`/`/dev/fd` substitution.
4. Deliver only that scope's backing. On successful start, hand protection to backend liveness
   without a gap; on failure retain a starting/unknown hold until absence is proved.
5. After exit, keep the cache warm. Only a later fenced, known-inactive pass may reclaim bytes.

| Failure | Disposition and next step |
| :--- | :--- |
| Unsafe root, forged/mismatched ownership, or link/race at a managed component | Refuse before delivery; name the offending component and ask the owner to move it aside and retry. Follow or delete no target. |
| Conflicting grant exposing the anchor or sibling scopes ([CI-D3](#CI-D3)) | Refuse before delivery; name the grant (`mounts`, pack `mount`, `host_files`, or `cache_relocations`) and ask the owner to narrow it and retry. |
| Private backing cannot be created, addressed or protected | Refuse; name the filesystem/permission problem and the host-side correction. Never fall back to the machine cache or another disk. |
| Runtime/start status cannot be established | Retain the scope as unknown; inspect runtime/session health before trying reclaim again. |
| Disk full or I/O error during a session | Writes fail normally; no spill into global cache and no retry loop. Name inspection/free-space recovery, not forced active eviction. |
| Inventory or housekeeping fails | Preserve data and launch outcome; record incomplete coverage and offer inspection/retry, never a fake zero or successful full pass. |

**Attach uses the running jail's actual backing**, including a legacy global cache.
It allocates and migrates nothing. A newer default is not retroactive to existing mounts.
The disclosure and persistence briefing name legacy sharing and the fresh-launch remedy;
changing configuration is not evidence that a running jail changed source.
Native macos-user setups have no container attach; an additional native session receives its
own resolved addressing and joins the same workspace scope's admission hold.

### Backend delivery obligations

| Setup | Required behavior and verification gate |
| :--- | :--- |
| `podman-self` (Linux, rootless) | Private source visible/writable through the actual ID mapping; inventory and reclaim work without recursively changing ownership. A nested jail cannot prove the rootless cell (check R1). |
| `podman-self` (Linux, rootful) | Same isolation contract; root-owned bytes may need existing privileged runtime access. Unreadable/unremovable bytes remain unknown/failed, not silently reclaimed; no new broad `sudo` deletion authority. |
| `podman-self` (macOS Podman Machine) | Only the workspace's cache backing is shared into the VM. Restart, mapping and host reclaim must be verified natively (check R2). |
| `apple-container-self` | Keep the whole writable workspace home and one nested private cache source compatible with its device limit (check R3). VM-local placement stays off per [VL-D10](vm-local-volumes.md#VL-D10). |
| `seatbelt-self` (macOS, run-as-you) | Workspace `HOME` is already per-workspace (`<workspace>/.yolo/homes/seatbelt-self`). Point `HOME/.cache` and `XDG_CACHE_HOME`/`NPM_CONFIG_CACHE`/`GOCACHE` at `<GlobalStorage>/ordinary-caches/<ws-key>/scopes/w/cache`, allow only that leaf in the deny-default Seatbelt profile, and deny reads/writes of the anchor parent, sibling scopes, and legacy `<Machine>/.cache` (preserving explicit `cache_relocations` and `hostcas` aliases). |
| `seatbelt-yolo-account` (macOS, `_yolojail`) | Workspace `HOME` is already per-workspace (`<workspace>/.yolo/homes/seatbelt-yolo-account`). Use the root-owned `/var/yolo-jail/ordinary-caches/<ws-key>/scopes/w/cache` anchor ([CI-D4](#CI-D4)), allow only that leaf in the deny-default Seatbelt profile, deny legacy `/Users/_yolojail/.cache` (preserving explicit `cache_relocations`), and verify N1–N4 and A1–A5 on hardware before enabling. Until verified, refuse unsupported native launches with the container-backend remedy; never fall back to the shared machine `.cache`. |

<a id="native-delivery-adjustment-under-investigation"></a>

### Native delivery details (`seatbelt-self` and `seatbelt-yolo-account`)

Both native setups already give each workspace its own `HOME` (`MMP-D5`, `MMP-D25`) and run
under a deny-default Seatbelt profile (`internal/macosuser/seatbelt.go`). Rather than linking
`HOME/.cache` to `h.Machine/.cache` (`darwinhomelayout.go:299`):

- Hand the admitted absolute backing leaf to bootstrap generators, provisioning, guest daemons,
  and agent env. Point `HOME/.cache` at that leaf (or set `XDG_CACHE_HOME` to it), set
  `NPM_CONFIG_CACHE` to its `npm` child, and set explicit `GOCACHE` to its `go-build` child
  (XDG alone does not move Darwin Go). Check final env after composition; do not allow a dotenv
  override to become an ambient host grant.
- Change yolo's stamp lookup to the session's selected cache at invocation, not a baked
  machine `.cache` path. Keep install prefixes, receipts, mise, and credentials in their
  existing tiers.
- In the deny-default Seatbelt profile, allow reads/writes of the **physical** selected leaf
  only; do not grant the `ordinary-caches` parent, sibling scopes, or legacy `<Machine>/.cache`
  (preserving only explicitly granted `cache_relocations` targets and, on `seatbelt-self`,
  admitted `hostcas` aliases). Deny Go's old native `Library/Caches/go-build` fallback.
- `Library/Caches` is not covered by current relocation. Explicit `GOCACHE` redirection is a
  named consumer adjustment, not privatization or deletion of that whole directory. Unknown
  native consumers targeting hardcoded legacy paths fail under the deny-default profile with a
  named next step rather than silently falling back to shared legacy bytes.
- Because two workspaces now run concurrently in both `seatbelt-self` and `seatbelt-yolo-account`,
  each session keeps its own env file, profile, and admission hold; no shared machine-level
  `.cache` link is overwritten by another workspace.

## 5. Discovery and bounded inspection

Persistent scopes must remain discoverable after their containers or native sessions exit.
A durable **host-owned allowlist of admitted backings**, not scanning arbitrary workspace
records, supplies inspection candidates. Its directory and immutable identity records are not
mounted into any jail. Refresh liveness separately; a record's "inactive" field is not proof.
No marker written under `.cache` or `.yolo` can create ownership or deletion authority.

Every inventory row reports:

- Workspace scope and actual backing; selected, legacy, relocated or host-owned exception.
- Known size or a partial lower bound; unreadable/unvisited bytes explicitly **unknown**.
- Covered regenerable classes, opaque/profile/credential holds and age rule.
- Live, starting, inactive or unknown state; the reclaimer/consent required and next action.

Enumeration, sizing and candidate selection share a **real interruptible work budget**
(`CachePurgeBudget = 60s`, 256-entry `ReadDir` batches beneath `os.Root`, [CI-D7](#CI-D7)).
Check cancellation and elapsed budget during traversal and before each destructive unit.
Metadata work at launch stays small; full inventory runs on demand or in housekeeping, not
before startup. An uninterruptible filesystem call is a reported limitation, not a hard
wall-time promise.

No completion stamp on interruption or failure. Partial results may support an explicitly
partial offer, never a claim of complete coverage; the next eligible pass resumes via
`CachePurgeCursor`.
Report logical bytes separately from actual reclaimed bytes and filesystem capacity,
without double-counting backings or claiming external-drive deletions free the state disk.
Inspection must not read content through links or reveal held credential contents.

## 6. Reclamation is part of isolation

**Regenerable** here means an admitted class yolo can discard and the tool can rebuild or
re-fetch without losing unique user state; it does not mean authenticated or cheap.
Ownership, regular-file shape, old mtime and a familiar directory name are insufficient alone.
Class definitions come from trusted host-side code/declarations, not an agent-editable manifest.
Keep browser profiles, cookies, tokens, installed programs and unclassified vendor data held.
The shipped credential/lock holds (`cacheHeld`) and unit-directory whole removal
(`cachePurgeUnits`) in `internal/prune/cachepurge.go` are a floor, not the full positive
classifier: define disposable entry shapes per supported tool/version before admitting them
([V6](cache-isolation-plan.md#v6-positive-classes-and-bounded-traversal)), leave unlisted
shapes held, and skip multiply linked files (`Nlink > 1`) whose other writer/ownership cannot
be established. Walk every managed component without following links, including links staying
inside the cache into opaque data. No recursive whole-scope removal while opaque bytes remain.

### The launch/reclaim fence

One mandatory per-backing admission mutex (`admission.lock`, stable and never unlinked/renamed),
plus separate immutable attempt identities and durable lifecycle updates.
All authority lives in host-only state outside the workspace/account home/cache and every
jail-writable mount. A shortened name, guest manifest or free lifetime lock grants nothing.
No shared-to-exclusive flock upgrade: admission and lifetime evidence are different objects.

| Transition under admission protection | Required evidence / result |
| :--- | :--- |
| Absent → prepared | Host exclusively creates the scope/attempt record, validates full workspace and opened backing identity, and holds a lifetime witness before publishing. No writer dispatched yet; atomic publication failure refuses launch. |
| Prepared → starting | Persist **dispatched** before the first possible cache writer: container runtime submission or native bootstrap/provision/daemon, not agent start. Record-write failure dispatches nothing. |
| Starting → live | Record a backend instance identity and settled submission with no unprotected interval. Keep the starting hold until that acknowledgment; a progress frame or successful client return alone is insufficient. |
| Live → inactive | All holders ended, no pending submission/restart capability remains, and the exact backend instance is known quiescent. Any remaining container referencing the source, even stopped/paused, retains it. Native launcher exit needs proof its bootstrap, guest daemons and descendants cannot continue writing. |
| Any dispatched attempt → unknown | Lost launcher/keeper, failed handoff, unreadable record, unmatched instance or failed enumeration persists a hold. A free flock, elapsed age or currently absent container does not settle a delayed submission. No timeout clears it. |
| Prepared → inactive without dispatch | Under the same mutex, prove no writer was submitted. An incomplete/missing dispatch record is unknown, not evidence of this transition. |

After a crash, reconcile from the durable attempt state plus backend proof; never synthesize
inactive from an empty lock count. Legacy/unregistered consumers also retain their ambiguous
backing.

Every manual/slot deletion takes the admission mutex non-blocking, revalidates host ownership,
opens the exact recorded root without links, and queries all holders. Only known-inactive,
positively classified units with current consent proceed. Bind measurement candidates to
opened root/file identities; under protection recheck no-follow parents, class, identity and
age before a descriptor-relative unlink. Busy/error/identity change means retain and retry.
Delete a bounded unit then release: a new admission publishes starting before the next unit
can proceed. Detached pending pathnames never bypass these checks. Interruption/failure leaves
partial accounting unstamped, not a fresh inactive declaration.

This excludes **host admissions**, not npm/Go writers or arbitrary host-owner actions. Guest
writers need not take a host lock; their whole reachable lifetime must be covered by evidence.
[The companion](cache-isolation-plan.md#production-handoff-and-reclaimer-wiring) maps the actual
keeper/native/manual/slot crossings. The backend proofs "known quiescent" relies on are written
as predicates:
[containers](cache-isolation-plan.md#v4-container-quiescence-predicate) ([CI-D5](#CI-D5)) and
[macos-user](cache-isolation-plan.md#v5-native-quiescence-predicate) ([CI-D6](#CI-D6)).

### Consent, reach and capacity policy

Preserve [OQ-BF1/BF2](../reference/disk-footprint.md#why-its-this-way)'s **2026-09-08**
offered policy and [OQ-DF4](../reference/disk-footprint.md#why-its-this-way)'s **2026-10-05**
no-budget-key ruling ([CI-D10](#CI-D10)) for private ordinary cache scopes: known default cache
classes age out after 30 days; a standing yes permits automatic housekeeping, not-now defers,
never stops asking, and heavy re-fetch stays opt-in. For the shared global `cache/`
(`GlobalCache()`), the later **2026-12-18** owner ruling
[`OQ-GSM2`](good-citizen-storage-management.md#OQ-GSM2) (not yet built) adds a built-in
`20 GiB` high / `15 GiB` target oldest-mtime-first byte cap alongside the 30-day age cutoff,
still without a byte-budget config key or unprivileged OS storage quota.
Inspection, offers, manual prune, and the post-launch slot cover all newly admitted workspace
scopes, including exited workspaces and both native setups' actual backings.
Leave host-owned exceptions (`hostcas` aliases) and opaque legacy data out of automatic deletion.

**Age and consent cannot guarantee a hard byte cap:** frequently written, live, unknown,
opaque, or non-consented bytes can grow indefinitely. The tree has no storage-quota mechanism
(its only quota is cgroup `cpu.max` in [`internal/cgd/ops.go:99-112`](../../internal/cgd/ops.go#L99-L112)),
and rootless Podman and macos-user offer no unprivileged per-directory quota. Enforcing a strict
cap would require new privilege or per-scope filesystem images, which [§1](#1-direction-and-boundaries)
excludes. Visibility via `yolo stores` and safe inactive-cache reclamation are the shipped
mitigations.

## 7. Migration and sharing exceptions

New ordinary scopes **start cold**. Do not copy the global tree blindly, share its writable
indexes, hardlink duplicates across private scopes, wipe it globally or drop credentials.
Old live jails retain their mounts/inodes; preserve their sources and disclose legacy sharing.
An inactive legacy tree is still heterogeneous: inventory first, classify positively,
then use the unchanged consent/liveness rules for eligible bytes only.
Rollback does not erase private or legacy trees; it may restore older sharing behavior,
which must be disclosed rather than advertised as a security-preserving downgrade.

- **Explicit `cache_relocations`** retain their user-scope authority and may intentionally share
  a target between workspaces. Inspect/disclose each exception's target and sharing without
  expanding its grant, converting it into ownership, or creating a host-side reflection.
  Relocation mountpoints inside a private leaf use beneath-root `Mkdir` ([CI-D8](#CI-D8)).
  The settled [OQ-CR1](../reference/cache-relocation.md#OQ-CR1),
  [OQ-CR2](../reference/cache-relocation.md#OQ-CR2) and
  [OQ-CR3](../reference/cache-relocation.md#OQ-CR3) remain unchanged.
- **Host-cache aliasing (`hostcas`)** under [OQ-BF11](../reference/disk-footprint.md#OQ-BF11)
  remains an explicit, disclosed sharing exception on rootless Linux `podman-self` and macOS
  `seatbelt-self` for its fixed list of existing host package caches (never configs or
  credentials). Aliased stores are listed as `not yolo's` and never reclaimed by yolo.
  `planHostCASAlias`'s stranded-private-copy check reads the workspace's selected private leaf
  rather than `GlobalCache()`. Every store that declines aliasing (absent host cache, rootful
  Podman, macOS Podman, `apple-container-self`, `seatbelt-yolo-account`, or an unlisted tool)
  lands in the workspace's private ordinary cache.

## 8. Costs, alternatives and observable completion

| Alternative | Verdict and cost |
| :--- | :--- |
| Global writable default with locks | **Rejected:** locks coordinate writers, not their authority; unrelated readers/writers remain. |
| Workspace-private persistent default | **Selected ([CI-D9](#CI-D9)):** warm restart, cold new workspace, duplicated working sets for unaliased caches; trusts same-workspace sessions (which already share source, home, and container attach). |
| Strict per-launch private default | **Rejected ([CI-D9](#CI-D9)):** repeats cold downloads, breaks warm restart, does not separate concurrent terminals attaching to one container (`run.go:1962,2051,2088`), and multiplies teardown/residue work. |
| Strict storage capacity cap / quota | **Rejected ([CI-D10](#CI-D10)):** requires new privilege or per-scope filesystem images; age-based offered reclamation plus `yolo stores` visibility preserves [OQ-DF4](../reference/disk-footprint.md#why-its-this-way). |
| Trusted admitted read-only blobs with private indexes/locks | **Future only:** expected digests must come from trusted resolution and consumers must support separated storage. Mounting a complete npm/Go cache read-only is not that design. |
| Fetch broker before isolation | **Rejected as prerequisite:** adds a service/protocol while leaving the ordinary lifecycle unresolved. |

| Risk | Mitigation / remaining cost |
| :--- | :--- |
| Duplication fills disk faster | Inventory and safe reclaim ship together (P5); `hostcas` deduplicates eligible host caches where active; [CI-D10](#CI-D10) keeps offered age reclamation without a hard cap. |
| Forged records or symlink races widen host deletion | Host-only allowlist, exact identity, opened-root checks and beneath-root operations; unknown retains. |
| A hidden native/global path defeats isolation | Source trace plus native experiments (N1–N4, A1–A5); no parity claim from static success. |
| Reclaim interrupts active use | Fence admission and all reclaimer callers; retain active/starting/unknown scopes. |
| Explicit sharing survives | Name exceptions (`hostcas`, `cache_relocations`) and limits; do not promise all-state or credential isolation. |

Completion must demonstrate, using harmless offline fixtures rather than live agents:

- **Two active workspaces:** distinct backings; A's planted lookup/content, read sentinel and
  deletion attempts do not alter or reveal B's private cache. Both continue running.
- **Warm lifecycle:** same-workspace restart retains a sentinel; attach reads the actual backing;
  a legacy attach remains honestly legacy. Sealed builds retain their stronger exclusions.
- **Adversarial paths:** planted and raced links at roots, parents, descendants or ownership
  records neither grant host access nor cause host-file deletion. Cross-scope hardlinks are absent.
- **Real callers:** deleting production selection, grant refusal, fence registration, inventory
  or prune/slot wiring makes its control fail; testing only a resolver or a comment is insufficient.
- **Reclaim:** inactive eligible bytes can go with consent; live/starting/unknown, opaque and
  credential fixtures stay. Race a new launch against deletion, abort a walk at its budget,
  and retry interruption without overstating coverage or completed work.
- **Native/backend gates:** rootless and rootful Linux, Podman Machine, Apple Container,
  `seatbelt-self`, and `seatbelt-yolo-account` provide separate applicable evidence. Native path
  overrides, deny-default profile rules, concurrent sessions, and the actual native reclaimer
  must run natively before claims of support.

### Companion-plan hand-off

Promoting [the companion plan sketch](cache-isolation-plan.md) from `stage: SKETCH` to an
executable plan requires YAML frontmatter carrying `status: accepted`, `stage: DECIDED`,
`planning-actions: none`, and `depends-on` listing `cache-isolation.md`, plus a `## Tasks`
section whose headings use `### Task <local_id>: <Title>` (with `- **After:**`, `- **Seat:**`,
`- **Waits on questions:**`, and `- **Criteria:**`) covering slices S1–S5 as one coordinated
vertical slice under P5 and S6 separately gated on Mac hardware checks N1–N4 and A1–A5.

## 9. Decision ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="CI-DIR1"></a>CI-DIR1 | Maintainer direction: ordinary cache writes must not be a free-for-all. This is a principle, not selection of workspace/per-launch scope or a capacity mechanism. | 2026-10-09 | [§1](#1-direction-and-boundaries) | — |
| <a id="CI-D1"></a>CI-D1 | *Implementation decision, reversible:* the container and `seatbelt-self` root is `<GlobalStorage>/ordinary-caches/<ws-key>/`, holding `record`, a never-unlinked `admission.lock`, `attempts/` and `scopes/w/cache`. `<ws-key>` is the full SHA-256 hex of the resolved workspace path; `w` is the fixed workspace scope id ([CI-D9](#CI-D9)). Only the leaf is ever bound or exposed. | 2026-10-09 (amended 2026-12-02) | [§3](#3-scope-and-identity), [V1](cache-isolation-plan.md#v1-the-host-only-anchor-holds-on-linux-podman) | — |
| <a id="CI-D2"></a>CI-D2 | *Implementation decision:* a case alias of one physical workspace joins the existing scope only when the device, the inode and the case-folded path all match its record. Otherwise it gets a fresh scope, and the mismatch is reported. | 2026-10-09 | [§3](#3-scope-and-identity) | — |
| <a id="CI-D3"></a>CI-D3 | *Implementation decision:* a launch refuses any grant whose resolved source is the ordinary-caches root, an ancestor of it, or anything inside it other than the delivered leaf. That covers read-only and read-write `mounts`, pack `mount`, `host_files` and `cache_relocations` targets. The refusal names the grant and asks the owner to narrow it. | 2026-10-09 | [§3](#3-scope-and-identity), [V2](cache-isolation-plan.md#v2-two-read-only-grant-paths-can-expose-the-anchor) | — |
| <a id="CI-D4"></a>CI-D4 | *Implementation decision, conditional on checks N1–N4:* `seatbelt-self` uses `<GlobalStorage>/ordinary-caches/<ws-key>/scopes/w/cache` confined by its deny-default Seatbelt profile (host reclaim needs no ACL or sudo). `seatbelt-yolo-account` uses `/var/yolo-jail/ordinary-caches/<ws-key>/scopes/w/cache` with root-owned parents, a leaf writable by `_yolojail`, deny-default Seatbelt profile allowing only that leaf, and host reclaim via the inheriting shared-group ACE with no sudo deletion. | 2026-10-09 (amended 2026-12-02) | [§3](#3-scope-and-identity), [§4](#4-admission-delivery-and-attach), [V3](cache-isolation-plan.md#v3-the-native-anchor-cannot-sit-under-the-host-home) | — |
| <a id="CI-D5"></a>CI-D5 | *Implementation decision:* container quiescence comes from `inspect`ing every container's mount sources (`podman inspect` / `container inspect`). `ps --filter volume=` is not used, because it matches destinations, which every jail shares. Any query failure means unknown. | 2026-10-09 | [§6](#6-reclamation-is-part-of-isolation), [V4](cache-isolation-plan.md#v4-container-quiescence-predicate) | — |
| <a id="CI-D6"></a>CI-D6 | *Implementation decision:* native quiescence under `seatbelt-yolo-account` requires (under a machine-wide fence) no live/unknown session records, zero `_yolojail` processes (uid-wide, so any concurrent account-mode workspace defers reclaim), and no launchd/cron jobs for `_yolojail`; if an unprivileged host user cannot list `_yolojail` processes (A1), account-mode reclaim stays a support stop and never escalates to sudo. Under `seatbelt-self`, quiescence uses the per-scope admission mutex, live/unknown session records for that scope, and recorded sandbox process-group/keeper liveness (retaining unknown on unclean teardown). | 2026-10-09 (amended 2026-12-02) | [§6](#6-reclamation-is-part-of-isolation), [V5](cache-isolation-plan.md#v5-native-quiescence-predicate) | — |
| <a id="CI-D7"></a>CI-D7 | *Implementation decision:* traversal reads directories in batches of 256 beneath `os.Root`, checks context and deadline (`CachePurgeBudget = 60s`) before each batch and each unlink, returns a `partial` flag every caller honors, and writes no completion stamp on partial or failed passes. Admission uses the positive class table ([V6](cache-isolation-plan.md#v6-positive-classes-and-bounded-traversal)), and everything unlisted is held. | 2026-10-09 | [§5](#5-discovery-and-bounded-inspection), [§6](#6-reclamation-is-part-of-isolation), [V6](cache-isolation-plan.md#v6-positive-classes-and-bounded-traversal) | Partial: bounded 256-entry walk, cursor resume, unit removal, credential/lock holds, and no-stamp-on-partial shipped for legacy global cache (`internal/prune/cachepurge.go`, `internal/cli/run/housekeeping.go`); positive class table and per-scope admission fencing unbuilt. |
| <a id="CI-D8"></a>CI-D8 | *Implementation decision:* relocation mountpoints and every managed directory inside a private leaf are created with a beneath-root `Mkdir`, never `MkdirAll` on a joined path. | 2026-10-09 | [§4](#4-admission-delivery-and-attach), [V2](cache-isolation-plan.md#v2-two-read-only-grant-paths-can-expose-the-anchor) | — |
| <a id="CI-D9"></a><a id="OQ-CI1"></a>CI-D9 ([OQ-CI1](#OQ-CI1)) | *Designer decision (reversible by the owner).* **Option A: workspace-private persistent ordinary cache (`scopes/w/cache`).** Matches the existing same-workspace trust boundary (shared source, shared per-workspace home, and container attach on `run.go:1962,2051,2088`) and keeps restarts warm while isolating unrelated workspaces. Rejected alternative: **B (private per launch)** (repeats cold downloads, breaks warm restart, does not separate concurrent terminals attaching to one container, and multiplies teardown work). | 2026-12-02 | [§3](#3-scope-and-identity), [§8](#8-costs-alternatives-and-observable-completion) | — |
| <a id="CI-D10"></a><a id="OQ-CI2"></a>CI-D10 ([OQ-CI2](#OQ-CI2)) | *Designer decision (reversible by the owner).* **Option A: keep the ruled offered 30-day age-cleanup policy ([OQ-BF1](../reference/disk-footprint.md#why-its-this-way)/[OQ-BF2](../reference/disk-footprint.md#why-its-this-way), [OQ-DF4](../reference/disk-footprint.md#why-its-this-way), no budget key), extended to all admitted private scopes.** Delivers honest `yolo stores` visibility and fenced inactive-cache reclamation without introducing unprivileged-impossible storage quotas. Rejected alternative: **B (strict capacity guarantee)** (no quota mechanism exists in the tree — only cgroup `cpu.max` in `internal/cgd/ops.go:99-112` — and rootless Podman/macos-user have no unprivileged per-directory quota). *Note (2026-12-21):* for shared global `cache/`, owner ruling [`OQ-GSM2`](good-citizen-storage-management.md#OQ-GSM2) (2026-12-18, not yet built) authorizes a built-in `20 GiB` high / `15 GiB` target oldest-mtime-first eviction pass alongside the 30-day age cutoff (still no byte-budget config key and no OS quota). | 2026-12-02 (noted 2026-12-21) | [§6](#6-reclamation-is-part-of-isolation), [§8](#8-costs-alternatives-and-observable-completion) | — |
