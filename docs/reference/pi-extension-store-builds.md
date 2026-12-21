---
title: "Pi extension store builds — unmodified extensions, parallel build pool, and update timing"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: d6e0b8df6
covers:
  - internal/packdecl/patchedext.go
  - internal/packdecl/probeargs.go
  - internal/packdecl/packdecl.go
  - internal/packload/patchedtrees.go
  - internal/packload/treefallback.go
  - internal/packsrc/npm.go
  - internal/packsrc/series.go
  - internal/packsrc/store.go
  - internal/nodesemver/nodesemver.go
  - internal/config/packpolicy.go
  - internal/cli/buildpool.go
  - internal/cli/treepool.go
  - internal/cli/treedelivery.go
  - internal/cli/backgroundadvance.go
  - internal/cli/applebuildcapability.go
  - internal/cli/preparationapple.go
  - internal/cli/preparationforks.go
  - internal/cli/preparationprogram.go
  - internal/cli/preparationscheduler.go
  - internal/cli/run/buildslot.go
  - internal/cli/run/imageprewarm.go
  - internal/cli/run/retiredshareddirs.go
  - internal/entrypoint/prelaunchrefresh.go
  - internal/entrypoint/probeargs.go
  - internal/entrypoint/compilecache.go
  - internal/entrypoint/patchedtrees.go
  - packs/pi/pack.toml
tags: [pi, extensions, packs, builds, parallelism, locks, updates, startup]
summary: "How yolo builds unmodified pi extensions through the patched-tree pipeline with an empty patch series, runs a launch's checks and sealed builds in one parallel pool under per-key locks, scopes pi's refresh lock and markers per workspace, schedules updates at launch or for the next launch, gates Apple Container builds by inspecting /opt/yolo-jail/bin mounts, and accelerates launcher startup with probe arguments and per-workspace compile caches."
---

# Pi extension store builds — unmodified extensions, parallel build pool, and update timing

**Status:** Verified 2026-12-03 against `d6e0b8df6`. MEASURED on Linux rootful nested Podman:
unmodified git and npm extension capture and read-only mount delivery ([XB-D35](#XB-D35)–[XB-D38](#XB-D38)),
the parallel build pool ([XB-D39](#XB-D39), [XB-D40](#XB-D40), [XB-D56](#XB-D56), [XB-D57](#XB-D57)),
per-workspace refresh unsharing and launcher probes/compile caches ([XB-D14](#XB-D14), [XB-D41](#XB-D41),
[XB-D51](#XB-D51)–[XB-D55](#XB-D55)), and Podman built-tree detached next-launch advance with
termination/kill recovery ([XB-D58](#XB-D58)–[XB-D65](#XB-D65)). Apple Container check-only
scheduling, `/opt/yolo-jail/bin` mount-inspect gating ([OQ-XB2](#OQ-XB2)), owner-scoped host
delivery, and patched-fork/captured-program timing are in `main` under unit tests. UNMEASURED:
rootless Podman and native macOS / Apple Container runtime acceptance, real pi loading a tree built
this way, and migrating the maintainer's five unmodified extensions ([Unverified and
outstanding](#unverified-and-outstanding)). No question is open ([OQ-XB2](#OQ-XB2) is a settled
designer decision that the owner may overturn).

An unmodified pi extension is a patched extension with no patches. Every extension a pack declares
is built on the host in the sealed, credential-free capture jail, under per-key locks, all keys of
a launch at once, published by rename, and handed to each fresh launch as a read-only copy — either
at launch (the default) or in the background for the next launch. Entries no pack declares stay
pi's own, installed and refreshed per workspace with no machine-wide lock.

**Reads with:**
- [`pi-extensions.md`](pi-extensions.md) and [`patched-forks.md`](patched-forks.md): the build,
  admit, delivery, recovery hatches and locks this reuses. Every `PPX` and `PF` term and row cited
  here is theirs.
- [`pack-system.md`](pack-system.md): the `files`, `program` (`probe_args`, `temp_caches`,
  `refresh.only_if`) and `unshare_directory` manifest rules.
- [`program-delivery/`](program-delivery/README.md): agent CLI delivery and machine-level
  capture ([OQ-PD23](program-delivery/rulings.md#decision-ledger)).
- [`launch-update-preparation.md`](../design/launch-update-preparation.md) and
  [`launch-update-preparation-plan.md`](../design/launch-update-preparation-plan.md): the
  persistent host scheduler extending the next-launch mode to patched forks, captured programs,
  host launches and Apple Container check-only scheduling.
- [`launcher-update-per-jail-start.md`](launcher-update-per-jail-start.md): [LU-D1](launcher-update-per-jail-start.md#LU-D1),
  which replaced the hourly launcher/refresh stamp with per-jail-start markers while keeping the
  per-workspace scope established here.

| Component | Lives in |
| :--- | :--- |
| Unmodified extension validation, `fallback`, default git/npm build recipes | `internal/packdecl/patchedext.go`, `internal/packdecl/contributes.go` |
| Fallback substitution before list collection | `internal/packload/treefallback.go`, `internal/entrypoint/patchedtrees.go`, `internal/cli/hosttrees.go` |
| Host-side npm packument check and `npm-pick-manifest` matcher | `internal/packsrc/npm.go`, `internal/nodesemver/nodesemver.go` |
| Empty series digest and fixed-ref settled check | `internal/packsrc/series.go`, `internal/packsrc/checkrecord.go` |
| Parallel fork/extension build pool and image prewarm | `internal/cli/buildpool.go`, `internal/cli/treepool.go`, `internal/cli/run/buildslot.go`, `internal/cli/run/imageprewarm.go` |
| `agent_updates` timing policy (`launch` / `next-launch`) | `internal/config/packpolicy.go`, `internal/cli/treedelivery.go` |
| One-shot background advance, `NoWait` locks, outcome records | `internal/cli/backgroundadvance.go`, `internal/packsrc/store.go`, `internal/paths/paths.go` |
| Apple Container build capability and `/opt/yolo-jail/bin` mount inspect | `internal/cli/applebuildcapability.go`, `internal/cli/preparationapple.go`, `internal/runtime/acmounts.go` |
| Ongoing preparation scheduler and fork/program/host adapters | `internal/cli/preparationscheduler.go`, `internal/cli/preparationforks.go`, `internal/cli/preparationprogram.go`, `internal/cli/hostfloor.go` |
| Per-workspace refresh lock/state, `refresh.only_if`, retired shared-dir notice | `internal/entrypoint/prelaunchrefresh.go`, `internal/cli/run/retiredshareddirs.go`, `internal/basehome/decls.go` |
| Version probes (`probe_args`) and per-workspace compile caches (`temp_caches`, `NODE_COMPILE_CACHE`) | `internal/packdecl/probeargs.go`, `internal/entrypoint/probeargs.go`, `internal/entrypoint/compilecache.go` |

---

## Defined terms

Coined here unless a link says otherwise:

- **Unmodified extension**: a `files` contribution that names a `source` and no `patches`. Its bytes
  are the upstream at one commit or version, built in the sealed capture jail. Not a
  [patched extension](pi-extensions.md#1-defined-terms), which carries a series, and not a pi
  `git:` or `npm:` entry, which pi installs and updates itself.
- **Raw entry**: an element of pi's `packages` list written in pi's own source grammar (`git:`,
  `npm:`, a URL), which pi installs and updates itself, whoever wrote it: a pack's `config-list`, the
  host layer, or a `pi install` inside a jail. Not a local path, which pi only loads.
- **Background advance**: the check and advance ([PF-D5](patched-forks.md#PF-D5),
  [PF-D8](patched-forks.md#PF-D8)) a fresh launch starts as a detached host process (or delegates to
  the persistent preparation scheduler) after handing each key the build it already has. Not the
  in-jail pre-launch refresh, which pi runs.
- **Update timing**: which of two moments a key's advance runs at, **at launch** (the launch waits
  for it, bounded) or **for the next launch** (a background advance). A per-pack value of
  `agent_updates` ([The setting](#the-setting)).

[Built tree](pi-extensions.md#1-defined-terms), extension key, owner key, owning agent pack, newest
fit, good build, check, advance and held keep their meanings in [`pi-extensions.md`](pi-extensions.md)
and [`patched-forks.md`](patched-forks.md). The held store's own **tree**, **mirror** and
**pointer** keep [theirs](#the-held-store).

## Principles

- **XB-P1. One build for one property.** An extension tree is built one way, patched or not; two
  mechanisms for one property is the drift [OQ-5](#OQ-5)'s ruling named.
- **XB-P2. Per key, never per machine.** Every lock, record and throttle this system adds names one
  extension key, one repository or one workspace, never the machine.
- **XB-P3. Publish complete, read without locking.** A tree or record becomes visible by one rename,
  completion marker last, and a reader checks the marker and takes no lock.
- **XB-P4. Nothing a jail can write feeds another jail or the host.** Not a tree, not a record, not a
  cache a build reads.
- **XB-P5. Timing changes when, never what.** Either timing hands a launch only an admitted build or
  the author's fallback; the background mode only changes which launch first gets a newer one.

## Capturing unmodified extensions

### The declaration

An unmodified extension is declared as a `files` contribution with `source` and no `patches`,
reusing the patched-extension pipeline through `packdecl.Contribution.IsBuiltTree` ([XB-D1](#XB-D1),
[XB-D35](#XB-D35)):

```jsonc
{ "kind": "files",
  "into": ".pi/agent/yolo-ext/pi-web-access",
  "source": "npm:pi-web-access",
  "fallback": "npm:pi-web-access" },
{ "kind": "files",
  "into": ".pi/agent/yolo-ext/pi-thread-goal",
  "source": "git+https://github.com/T50-Systems/pi-thread-goal?ref=5650274186687d1c5bfb18c8d11276a31830e0b3",
  "fallback": "git:github.com/T50-Systems/pi-thread-goal@5650274186687d1c5bfb18c8d11276a31830e0b3" }
// and in the pack's config-list on pi/settings at /packages:
//  "~/.pi/agent/yolo-ext/pi-web-access/node_modules/pi-web-access"
//  "~/.pi/agent/yolo-ext/pi-thread-goal"
```

| Field | Rule beside `source` with no `patches` |
| :--- | :--- |
| `source` | A git source as [PF-D1](patched-forks.md#PF-D1) has it (refusing `?ref=HEAD`), or `npm:<name>[@<spec>]`, where `<spec>` is an exact version, a node-semver range, or a dist-tag, and absent means `*` ([XB-D5](#XB-D5), [XB-D36](#XB-D36), [XB-D47](#XB-D47)) |
| `follow` | Git only. Defaults to `head`; a tag or full commit `?ref=` is fixed and checked only until it first resolves ([XB-D2](#XB-D2), [XB-D37](#XB-D37)). Refused beside an npm source |
| `build` | Git only, optional. Absent runs pi's dependency command `npm install --omit=dev --legacy-peer-deps` whenever the checkout has a `package.json` ([XB-D3](#XB-D3)). Refused beside an npm source |
| `produces`, `into` | As for a patched extension ([`pi-extensions.md` §4](pi-extensions.md#4-the-declaration)) |
| `fallback` | Optional: one-line raw entry pi installs itself where this launch hands no tree ([Delivery and the fallback](#delivery-and-the-fallback)). Refused beside `patches` and on every other contribution kind; may not equal the tree's own list entry |

**The tree's list entry** (`packdecl.TreeListEntry`) is `~/<into>` for a git source and
`~/<into>/node_modules/<name>` for an npm source, matching pi's own npm prefix layout ([XB-D6](#XB-D6)).
The lint, the owning agent pack's match ([PPX-D4](pi-extensions.md#PPX-D4)) and the fallback all
compare that exact string; core reads none of pi's grammar.

A `program` contribution still requires at least one patch beside `source` ([PF alternative
H](patched-forks.md#11-traps-the-obvious-alternatives), [XB-D1](#XB-D1)). `from`, `fork_of`, `agent`
and `agents` are refused beside `source` on `files`.

### Building and admitting

Unmodified extensions share [`pi-extensions.md` §7](pi-extensions.md#7-the-build-and-the-admit)'s
check, ratchet, back-off, sealed build jail (narrowed to the contributing pack), image `/bin/node`
and `/bin/npm`, final copy into `~/.local/share/yolo-tree/<name>`, and admit checks. What an empty
series changes:

- **One-entry walk.** Every candidate fits, so the newest is taken: the branch tip under
  `follow: "head"`, the newest version tag under `release`, or the resolved npm version. Fixed refs
  (git tag/commit or exact npm version) stop checking once resolved (`packsrc.CheckRecord.Settled`,
  [XB-D37](#XB-D37), [XB-D49](#XB-D49)).
- **Fixed empty-series digest.** `packsrc.EmptySeries`'s digest keeps patched and unmodified builds
  of the same commit in separate capture entries ([XB-D4](#XB-D4)).
- **Host-side Go npm resolution.** `packsrc.fetchNpmPackument` queries the public registry's
  abbreviated metadata over one keep-alive HTTP client per process, never via `npm view`
  ([XB-D5](#XB-D5), [XB-D11](#XB-D11)). An exact version makes no HTTP request. Ranges resolve via
  `internal/nodesemver` following `npm-pick-manifest` 11.0.3 (less `engines`): explicit dist-tags
  resolve directly; ranges pick `latest` when non-deprecated and satisfying (or range `*`), else
  highest non-deprecated satisfying version, else highest ([XB-D36](#XB-D36), [XB-D47](#XB-D47)).
  A registry 404 or unmatched spec is reported as a spec edit error, not a transient fetch failure
  ([XB-D48](#XB-D48)).
- **npm prefix build.** Starts from an empty checkout and runs
  `npm install <name>@<version> --prefix <tree> --legacy-peer-deps` (`packdecl.NpmTreeInstall`,
  [XB-D6](#XB-D6)).

### Delivery and the fallback

Built trees are delivered identically to patched ones ([`pi-extensions.md` §8](pi-extensions.md#8-delivery)):
a per-launch copy (reflink or copy, never hardlink) mounted read-only at `~/<into>`, named in
`YOLO_PATCHED_TREES` ([XB-D8](#XB-D8)), or a host-private versioned copy and owned symlink on the
host.

**Where a launch hands no tree**, `packload.ApplyTreeFallbacks` substitutes the author's `fallback`
string in place of the tree's list entry in copies of the contributing pack's own `config-list` and
posture-list contributions, before `packoverlay.Collect` merges anything ([XB-D7](#XB-D7),
[XB-D38](#XB-D38)). Because it chooses between two strings written by one author before the fold,
[`OQ-LT2`](pack-system.md#oq-lt2) stands untouched. Each fallback taken is disclosed once at launch
(`run.FallbackLine`), and a key with a `fallback` never triggers [PPX-D24](pi-extensions.md#PPX-D24)'s
stop or [PPX-D40](pi-extensions.md#PPX-D40)'s launch refusal. Without a `fallback`, an unmodified
extension obeys the same stop/refusal rules as a patched one.

Read-only mounting is a behavioral difference from pi's own writable install: an extension that writes
into its own directory at run time fails with `EROFS`, and the fallback does not catch it because a
tree was handed ([Risks](#risks)).

### Entries no pack declares

A raw entry stays pi's, installed and refreshed per workspace once `.pi-shared-npm` is retired
([Retirement of `.pi-shared-npm` and per-workspace refresh state](#retirement-of-pi-shared-npm-and-per-workspace-refresh-state)).
Nothing rewrites it, and there is no conversion verb ([XB-D9](#XB-D9)): moving a raw entry into a
pack is a manifest edit adding the `files` contribution, its list entry, and its old raw string as
`fallback`.

## Parallel build pool

### The pipeline

Every key a fresh jail launch's fork-build slot serves — patched forks, plain forks' missing builds,
patched extensions, and unmodified extensions — runs in one concurrent pool (`run.Options.BuildSlot`,
`cli/buildpool.go`, [XB-D10](#XB-D10), [XB-D56](#XB-D56)); host acts run their tree advances in
`cli/treepool.go` ([XB-D39](#XB-D39)):

```mermaid
flowchart LR
  subgraph "per key, all keys at once"
    check["check: at most 8 at a time"] --> adv{"candidate?"}
    adv -- "no" --> copy["per-launch copy"]
    adv -- "yes" --> build["replay + sealed build: at most 4 at a time"]
    build --> admit["admit by rename; move the good build"] --> copy
  end
  copy --> hand["YOLO_PATCHED_TREES, the mount, the jail starts"]
```

- **Checks:** up to 8 concurrent (`run.SlotChecks`), network-bound.
- **Builds:** up to `min(4, max(1, CPUs/2))` concurrent (`run.SlotBuildJails`), FIFO by declaration
  order; **1 on Apple Container** (`run.BuildJailsSideBySide`), where a second capture jail cannot
  start beside a running one. Each pooled build runs as a `yolo internal fork-build-jail` child
  process so concurrent builds never share process-wide signal handlers, and the delivery record's
  read-modify-write is serialized by `run.handedFileMu` ([XB-D56](#XB-D56)).
- **Patch-applicability settle barrier before any build ([XB-D66](#XB-D66)):** when no patch-refusal
  hatch is set (`!patchRefusalBypassed()` — neither `YOLO_ALLOW_PATCH_FAILURES` nor
  `YOLO_ALLOW_MISSING_PROGRAMS` is non-empty), a key whose patch failure would refuse the launch
  (`advance.launchRefusesForFailure`: patched forks, and patched extensions with no `fallback` that
  a selected agent pack loads, excluding keys whose patches are skipped via `YOLO_SKIP_PATCHES`)
  must settle its patch-series applicability before any key in the pool starts a sealed build —
  whether an unrelated key (plain fork, pack-tree program, unmodified extension, or non-refusing
  patched extension) or another patched key whose own walk already succeeded. A recorded or fresh
  conflict closes `buildPool.refusing` (`buildPool.failFast`), so no unrelated build starts; when
  every refusing-capable patched key settles cleanly, every waiting key proceeds into its build
  slot. A settler waiting at the barrier holds no build slot, preventing deadlock on 1-slot pools
  (`maxBuilds == 1`, such as Apple Container or `< 4`-CPU hosts). With a patch-refusal hatch set (or
  no refusing-capable patched keys in the slot), the barrier is a no-op and each key starts its
  build as soon as its own check finds a candidate ([XB-D10](#XB-D10)). *(On trunk today,
  `buildPool.failFast` and `advance.failFastOnRecordedPatchFailure` stop unstarted builds once a
  refusal is recorded or reported; the cross-key settle barrier for fresh conflicts is built
  (`buildPool.addSettlingFork`, `awaitSettled`; `TestAnIndependentBuildWaitsForAFreshConflictToSettle`).)*
- **One build jail per key:** measured under 5 s per warm build jail (1.2–1.3 s in the pool,
  1.5–3.3 s in the integration cell), so per-pack batching was not built ([XB-D13](#XB-D13),
  [XB-D40](#XB-D40)).
- **Copies:** start as each key's advance ends.
- **Image prewarm beside the slot:** when a fresh launch's slot has keys to ready (and image inputs
  are known), `run/imageprewarm.go` (`image.Prewarm`) runs the image identity eval
  (`run.identityMemo`) and nix build silently in parallel with the slot, overlapping them without
  loading, tagging or rooting ([XB-D57](#XB-D57)). Under [XB-D66](#XB-D66), when the slot contains
  at least one refusing-capable patched key and no patch-refusal hatch is set, `runForkBuildSlot`
  (`internal/cli/run/buildslot.go`) defers `startImagePrewarm` until the pool's settle barrier opens
  cleanly (neither refusing nor cancelled), so a refusing patch conflict never launches a wasted nix
  eval or image build; with no refusing-capable patched keys or a patch-refusal hatch set, prewarm
  starts immediately beside the slot. *(Deferring `startImagePrewarm` to the settle barrier is
  specified by [XB-D66](#XB-D66) and not yet built.)*
- **Locks:** unchanged from [`patched-forks.md` §6.6](patched-forks.md#66-locks-and-their-order) —
  two keys of one repository serialize on its mirror lock for fetch/prefetch/replay and build in
  parallel ([PPX-D13](pi-extensions.md#PPX-D13)).

### What is shared and what never is

| Shared | Why it is safe |
| :--- | :--- |
| One bare mirror per repository, host-side, with one blob prefetch per checkout | `packsrc`'s, under its per-repository flock; no jail writes it |
| Registry abbreviated metadata, fetched once per package name per check | Read-only, verified again by npm integrity at install |
| A built tree, per machine, for every workspace | Admitted by the sealed build and copied per launch |

**Never share an npm cache between builds or with any jail** ([XB-D12](#XB-D12)). npm's `_cacache`
index lets a writer choose bytes for a request; a build runs upstream install scripts, so a shared
cache would let one extension's install script poison another's bytes or let a jail poison a host
build. Each sealed build uses its own private cache under its staging directory, removed with it.

### Output, interrupts and bounds

- **Declaration-ordered output:** each key's lines are buffered and printed once it and every key
  before it finish, while one progress line stands for the pool and each build's start line prints
  immediately naming its log ([PPX-D13](pi-extensions.md#PPX-D13), [XB-D50](#XB-D50),
  [XB-D56](#XB-D56)).
- **One Ctrl-C cancels the whole pool** ([PF-D57](patched-forks.md#PF-D57), [XB-D56](#XB-D56)):
  every in-flight check, lock wait, build and image prewarm cancels together; keys with a good build
  serve it, and keys without take their fallback or refuse/stop.
- **Per-key bounds:** 60 s check fetch, 60 s walk, `forkBuildWaitBound` (20 minutes) build
  ([OQ-PFK3](patched-forks.md#why-its-this-way)). A launch waits for the slowest key, not the sum.

## Lock and throttle scoping

### Lock inventory

| Lock / throttle | Scope |
| :--- | :--- |
| pi's refresh lock (`.pi/.yolo-update.lock`) and markers (`.pi/.yolo-refresh/`) | One workspace ([XB-D14](#XB-D14), [XB-D29](#XB-D29)) |
| Program install-prefix lock (`$NPM_CONFIG_PREFIX/.yolo-update.lock`) and MCP server refresh lock | One workspace |
| Build lock | One build identity (kernel `flock`) |
| Owner key record lock | One key (kernel `flock`) |
| Mirror lock | One repository (kernel `flock`) |
| Launch lock | One workspace |

### The six lock rules

[XB-D15](#XB-D15) binds every lock on this path:

1. **A reader never locks.** It checks a completion marker written last and a record published by
   rename. Correctness never depends on a lock being held, except a completed build's settle and
   compare-and-swap of a record ([PF-D8](patched-forks.md#PF-D8), [XB-D63](#XB-D63)).
2. **A lock names one key, one repository or one workspace** ([XB-P2](#principles)), never the
   machine, respecting [`patched-forks.md` §6.6](patched-forks.md#66-locks-and-their-order)'s lock
   order.
3. **A lock is single-flight, not a gate.** A build that loses a rename to an identical one discards
   its copy.
4. **A kernel lock where every contender shares a kernel** (host, `macos-user`, podman), so a dead
   holder releases immediately; a directory lock with a heartbeat only where contenders may not share
   one (Apple Container VMs over a host directory).
5. **A background holder never waits.** It tries each lock once (`packsrc.Store.NoWait`,
   `packsrc.flockTry`) and skips a held key, including sibling mirror locks in its own process
   ([XB-D59](#XB-D59), [XB-D62](#XB-D62), [XB-D63](#XB-D63)).
6. **A throttle has its lock's scope.** A stamp or marker covering one workspace's work lives beside
   that workspace's lock.

### Retirement of `.pi-shared-npm` and per-workspace refresh state

[XB-D14](#XB-D14) (confirmed 2026-10-05) ended the live cross-jail leakage of the shared npm prefix:

- `packs/pi` no longer declares `.pi-shared-npm` or `shared_directory`; its `unshare_directory` hook
  replaces any leftover symlink with a per-workspace directory, and the refresh lock lives at
  `.pi/.yolo-update.lock`. The `shared_directory` hook remains in core for other packs ([XB-D33](#XB-D33)).
- Refresh markers live beside the lock in `<store>/.yolo-refresh/` (`entrypoint.RefreshStateDirName`,
  [XB-D29](#XB-D29)). *Note:* [LU-D1](launcher-update-per-jail-start.md#LU-D1)
  (2026-11-23) replaced the hourly stamp with per-jail-start markers (`<bin>.stamp.<id>`,
  `<key>.failed.<id>`); the per-workspace scope beside the lock stands.
- A missing or unwritable refresh store is reported at every launch with the cause and next step
  ([XB-D30](#XB-D30), [XB-D45](#XB-D45)).
- Fresh Podman/Apple Container launches print a one-line `rm -rf` reminder while a retired
  `unshare_directory` folder still exists in the machine store, never naming any directory a shipped
  pack declares shared ([XB-D31](#XB-D31), [XB-D44](#XB-D44)), and `yolo check`'s base-home sweep
  treats retired shared dirs as known-retired ([XB-D32](#XB-D32)).

## Update timing and background advance

### The setting

`agent_updates` (user scope only) accepts four values at top level or per pack ([XB-D17](#XB-D17)):

```toml
[agent_updates]
"*" = true            # true or "launch": update at launch (default)
pi = "next-launch"    # "next-launch": update in the background for the next launch
# false: hold
```

- **Precedence for a built tree** (`config.PackTimingDecision`, [XB-D18](#XB-D18), [XB-D58](#XB-D58)):
  `false` from the contributing pack or owning agent pack holds the tree ([PPX-D9](pi-extensions.md#PPX-D9));
  otherwise timing is read from the owning agent pack's entry, then the contributing pack's, then
  `"*"`, then top-level, then `"launch"`. A patched fork reads its own pack's entry.
- `"may it move"` reads both `"launch"` and `"next-launch"` as true; `host_floor` stays boolean.

### At launch vs for the next launch

| Update | Runs at | Default (`true` / `"launch"`) | Option (`"next-launch"`) |
| :--- | :--- | :--- | :--- |
| Built trees (patched or unmodified), patched forks, captured programs | Host (fresh launch / preparation scheduler) | Waits, bounded | Background advance / ongoing preparation ([XB-D28](#XB-D28)) |
| pi's refresh of raw entries | In-jail pi exec | Waits, 60 s bound | Stays in front ([What stays in front](#what-stays-in-front)) |

**At launch (default):** checks due keys, builds candidates in parallel up to `forkBuildWaitBound`
(Ctrl-C ends the wait), or serves the good build / fallback.

**For the next launch (`"next-launch"`):**
1. **Immediate delivery:** each key with a good build gets it immediately; a key with no good build
   and a `fallback` takes its fallback this once; a key with neither builds in front.
2. **Detached host advance & ongoing preparation:** originally launched as a one-shot detached host
   process (`yolo internal background-advance`, [XB-D19](#XB-D19), [XB-D60](#XB-D60)) running at
   normal priority in its own session with streams redirected to
   `~/.local/share/yolo-jail/logs/background-advance.log`, resolving keys from user config rather
   than the launch's staged tree. Under [ongoing preparation](../design/launch-update-preparation.md),
   the tree launch caller also registers selected next-launch keys (even when no check is due) and
   starts/joins the persistent host scheduler (`yolo pack prepare start|stop|status`), which
   reauthorizes policy/declarations and guards record publication with owner/input/generation checks;
   the one-shot verb remains valid.
3. **Non-blocking locks & atomic publication:** the background advance uses `NoWait` locks so a busy
   key is skipped, and publishes completed builds via the record's compare-and-swap without touching
   any running jail's copy or the host's active link ([XB-D59](#XB-D59), [XB-D63](#XB-D63)).
4. **Signal and crash safety:** on `SIGTERM`/`SIGHUP` the background advance kills its builds'
   process groups and removes each build jail by name (`<runtime> rm -f <cname>`, [XB-D65](#XB-D65)).
   Before clearing staging, every build checks whether a container of its name is still running; only
   a known `"no"` clears staging, while `"yes"` or `"unknown"` leaves staging intact and the
   candidate pending ([XB-D19](#XB-D19)).
5. **Disclosure and outcome records:** spawn is disclosed in one line naming keys and log; per-key
   outcome records live under `~/.local/share/yolo-jail/background-advance/` (never `cache/`),
   written by rename and claimed by the next fresh launch via rename to report moves, failures
   (with log and retry time), or unfinished advances ([XB-D20](#XB-D20), [XB-D64](#XB-D64)). No flag
   hides these lines ([`OQ-RO3`](report-tiers.md#why-its-this-way)).

### Apple Container build gate

On Apple Container, a capture/build jail cannot start beside a running yolo jail
([`patched-forks.md` §9](patched-forks.md#9-notch-coverage)), so the background advance checks
without building ([XB-D21](#XB-D21)). The next fresh launch builds a pending candidate in front only
when no other yolo jail is running; otherwise it starts on the good build and names
`yolo capture <pack>/<name>`.

To distinguish a running yolo jail from a non-jail helper container (`yolo-ac-builder`,
`yolo-linux-builder`, or a custom `YOLO_AC_BUILDER_NAME`), `appleContainerCanBuildNow`
(`internal/cli/applebuildcapability.go`) and `applePreparationInspect`
(`internal/cli/preparationapple.go`) apply [OQ-XB2](#OQ-XB2):

1. List running containers via `container ls` (normalizing Apple Container 1.1.0's two-token
   `MEMORY` cell). If no running container ID starts with `yolo-`, no inspect runs and the build
   proceeds.
2. For each running `yolo-*` container, run a bounded `container inspect <id>` and read its mounts
   via `runtime.MountsFromContainerInspectJSON` (`internal/runtime/acmounts.go`), matching the store
   reapers' tri-state `inspectMountSourceKnown` (`internal/prune/probes.go`):
   - **Binds `/opt/yolo-jail/bin`** (`prune.PrefixBinMountDest`) with a non-empty source — counts as
     a running yolo jail and blocks the build, naming the container.
   - **Known no mount at `/opt/yolo-jail/bin`** — helper container, skipped.
   - **Inspect failed, timed out, or returned unparseable JSON** — fails closed as unknown liveness
     and refuses to start the build child, naming the container and cause.

Non-`yolo-*` containers are never inspected. If an older jail without `/opt/yolo-jail/bin` causes
Apple Container to reject the concurrent build jail, [PF-D92](patched-forks.md#PF-D92) handles that
refusal cleanly.

### What stays in front

By the owner's 2026-10-05 ruling ([XB-D28](#XB-D28) / [OQ-XB1](#OQ-XB1)), in `"next-launch"` mode
everything yolo builds or captures — extension trees, patched forks and extensions, and captured
programs — updates in the background; only pi's refresh of hand-installed raw entries (which rewrites
in-place files a running pi reads) and anything not yet delivered by a build or capture stays in
front.

## Launcher probes and compile caches

- **Skip empty refreshes (`refresh.only_if`, [XB-D23](#XB-D23), [XB-D41](#XB-D41), [XB-D46](#XB-D46)):**
  a pack's refresh may declare `files`, `project_files`, and fixed `contains` strings; the launcher
  reads them with bash's `$(<file)` (never `cat`, which a user blocker shim could intercept) and
  skips the refresh when no file matches. `packs/pi` checks `~/.pi/agent/settings.json` and
  `.pi/settings.json` for `"npm:`, `"git:`, `"http://`, `"https://`, `"ssh://`.
- **Version probes (`probe_args`, [XB-D24](#XB-D24), [XB-D51](#XB-D51)):** a `program` may declare
  `probe_args`; when the launcher's first argument matches, it skips program updates, pin
  reinstalls, MCP server refreshes, pre-launch refreshes, authentication steps, model menus, and
  tree gates/steps (cold install and fork materialization still run). `packs/pi` declares
  `--version` and `-v` (not `--help`, which initializes pi's full runtime); `claude`, `codex`,
  `copilot`, `opencode`, `oh-omp` and `agy` declare `--version`.
- **Tree gate first ([XB-D25](#XB-D25)):** in all three launcher templates, the patched-tree gate
  runs right after update-mode exit and before any install, update or refresh so a stopped launch
  pays for nothing.
- **Failed refresh throttle ([XB-D26](#XB-D26), amended by [LU-D1](launcher-update-per-jail-start.md#LU-D1)):**
  a failed refresh on new settings content records a failure marker so it does not retry on every
  launch until the next jail start.
- **Clean stdout on installs ([XB-D34](#XB-D34), [XB-D43](#XB-D43)):** npm, native-installer, and
  package-manager launcher installs send output to stderr (`>&2`) so piped runs (`pi -p … | consumer`)
  are not polluted.
- **Per-workspace compile caches ([XB-D52](#XB-D52)–[XB-D55](#XB-D55)):**
  - `program.temp_caches` links missing `<tmpdir>/<name>` entries to
    `~/.local/state/yolo/compile-cache/tmp/<name>` before exec (never replacing an existing entry;
    `packs/pi` declares `jiti`).
  - Launchers with a resolved `node_floor` export
    `NODE_COMPILE_CACHE=~/.local/state/yolo/compile-cache/node` unless already set.
  - At most once per day per workspace, the launcher prunes compile-cache files untouched for 7 days
    without removing directories.
  - At the host (`yolo host`), none of the jail launcher templates run, so pi's host defaults stand.

## Risks

| Risk | Mitigation |
| :--- | :--- |
| Cold machine first launch waits for several build jails | Builds run up to 4 at once; `"next-launch"` with a `fallback` hands pi's own install that once; paid once per machine per version |
| Long-lived jail runs old extensions | Attach discloses when a newer good build waits ([`pi-extensions.md` §8.1](pi-extensions.md#81-in-a-jail)) |
| Private npm registry | Not covered: no credential reaches the host check or sealed build; keep as a raw entry ([XB-D5](#XB-D5)) |
| Install script needing a credential | Fails sealed; good build or fallback serves, and the line names the log |
| Per-launch copies without reflinks | ~100 MB for nine extensions (38 MB git, 62 MB npm) |
| Extension writing into its own directory at run time | Fails with `EROFS` under read-only `~/<into>`, and fallback does not trigger because a tree was handed; keep that extension raw (its `fallback` string back in the list) |
| Apple Container concurrency | Capped at 1 build at a time ([XB-D10](#XB-D10)) and none while another yolo jail runs ([XB-D21](#XB-D21), [OQ-XB2](#OQ-XB2)); launch names `yolo capture <pack>/<name>` |

## Unverified and outstanding

- **Rootless Podman runtime acceptance:** Podman background preparation was runtime-checked only on Linux
  rootful nested Podman (`next-launch` mode itself is retired 2026-12-21 by [`LUP-R1`](../design/launch-update-preparation.md#LUP-R1), `ff86372d6`, pending build); rootless Podman acceptance for optional pre-warming stays tracked in
  [launch preparation](../design/launch-update-preparation-plan.md#remaining-acceptance).
- **Native macOS / Apple Container runtime acceptance:** `appleContainerCanBuildNow`'s
  `/opt/yolo-jail/bin` mount-inspect exemption ([OQ-XB2](#OQ-XB2)), Apple Container check-only
  scheduling ([XB-D21](#XB-D21)), and Darwin host/macos-user behavior are unit-tested and statically
  vetted only.
- **Real pi session loading a built tree:** no live pi session has loaded an unmodified tree built
  by this pipeline.
- **Maintainer pack migration:** migrating the maintainer's five unmodified extensions in his own
  pack to `files` contributions with `fallback` remains a maintainer action.

## The held store

`pi-git-extension-caching.md` (deleted 2026-10-16; git history keeps it) designed an in-jail machine
store that [OQ-6](#OQ-6) (c) left unmerged on branch `held/pi-extension-store` (`d44cb88b9`). Its
three terms:

- a **mirror** is a bare git repository per extension repository, only ever fetched into;
- a **tree** is one extension at one resolved commit with dependencies installed, keyed by commit
  plus **recipe** (dependency command and Node version);
- a **pointer** is a per-workspace symlink to a tree, written into pi's settings by a post-merge
  `yolo.finalize` rewrite (which would have amended [`OQ-LT2`](pack-system.md#oq-lt2)).

Every pi jail could write that store (so read-only bits did not bind a root-in-userns container
agent). Its ledger row PG-D8 introduced the generic `unshare_directory` hook.

The rulings that design recorded still stand and are cited across the codebase:

| ID | Ruling | Date |
| :--- | :--- | :--- |
| <a id="OQ-2"></a>[OQ-2](#OQ-2) | **A launch's result never depends on other launches.** It waits for what it needs and never boots on another launch's leftovers (*"what you get in a launch should not depend on the state of other launches"*). [XB-D27](#XB-D27) amends it for a pack set to `"next-launch"` | 2026-09-25 |
| <a id="OQ-3"></a>[OQ-3](#OQ-3) | **No winner.** Jails pick their own versions (*"You can't have one jail's configuration impact another"*) | 2026-09-25 |
| <a id="OQ-4"></a>[OQ-4](#OQ-4) | **No leakage of effects between jails**; sharing and efficiency yes (*"something has to change about your design"*) | 2026-09-25 |
| <a id="OQ-5"></a>[OQ-5](#OQ-5) | npm gets the immutable-tree design too (*"one mechanism, and pi's updater touches nothing in a jail"*). Overtaken by [OQ-6](#OQ-6) (c) and [XB-D14](#XB-D14): entries no pack declares stay pi's, per workspace | 2026-09-26 |
| <a id="OQ-6"></a>[OQ-6](#OQ-6) | **(c):** pack-declared extensions are built on the host as patched ones are, with zero patches, a read-only copy per new jail; nothing rewrites pi's list; the held store stays unmerged (*"I think the jail restart is the update mechanism. It is a fairly accepted YOLO convention at this point."*). The copy per jail and first-launch waits are to optimize later | 2026-10-05 |

<a id="decision-ledger"></a>

## Why it's this way

Rulings and implementation decisions kept with their original IDs so Go comments, tests, and sibling
docs continue to resolve here. Every row is a reversible implementation decision unless marked as an
owner ruling or maintainer confirmation.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="XB-D1"></a>XB-D1 | *Under (c), following the request of 2026-10-05.* **A `files` contribution may name `source` with no `patches`; the patched extension's check, walk, build, admit, delivery, ratchet, back-off, hold and explicit acts apply unchanged with an empty series.** `follow`, `build` and `produces` are accepted beside `source` alone on `files`; a `program` keeps [PF alternative H](patched-forks.md#11-traps-the-obvious-alternatives) | 2026-10-05 | [The declaration](#the-declaration) | yes, 2026-10-05, declared as [XB-D35](#XB-D35) has it |
| <a id="XB-D2"></a>XB-D2 | *Under (c).* **With no `patches`, `follow` defaults to `head`, what pi does with the same `git:` entry; a tag or commit `?ref=` is fixed, and checked only until it first resolves** | 2026-10-05 | [The declaration](#the-declaration) | yes, 2026-10-05; the fixed ref is [XB-D37](#XB-D37) |
| <a id="XB-D3"></a>XB-D3 | *Under (c).* **An unmodified git source with no `build` runs pi 1.0.1's npm dependency command, `npm install --omit=dev --legacy-peer-deps`, whenever the checkout has a `package.json`, exactly when pi runs it, and nothing otherwise.** A narrower skip for a `package.json` with no dependencies is not taken (npm-workspaces roots and `binding.gyp` roots still need it). A patched extension keeps [PPX-D3](pi-extensions.md#PPX-D3)'s rule | 2026-10-05 | [The declaration](#the-declaration) | yes, 2026-10-05: `packdecl.UnmodifiedGitBuild` |
| <a id="XB-D4"></a>XB-D4 | *Under (c).* **The recipe of a build with no series carries a fixed series digest**, so a patched and an unmodified build of one commit never share a capture entry | 2026-10-05 | [Building and admitting](#building-and-admitting) | yes, 2026-10-05: `packsrc.EmptySeries`'s digest |
| <a id="XB-D5"></a>XB-D5 | *Under (c).* **An npm source is `npm:<name>[@<spec>]` against the public registry. The host resolves it from the registry's abbreviated metadata: an exact version with no request, a dist-tag to its version, a range to its highest match by node-semver's rules, prereleases only where the range names one.** No credential reaches the check or the build, so a private registry is not covered | 2026-10-05 | [Building and admitting](#building-and-admitting) | yes, 2026-10-05, with npm's own pick rule ([XB-D36](#XB-D36)) |
| <a id="XB-D6"></a>XB-D6 | *Under (c).* **An npm tree is an npm prefix built with pi's own invocation, `npm install <name>@<version> --prefix <tree> --legacy-peer-deps`, and its list entry is `~/<into>/node_modules/<name>`**: pi's own layout, so Node resolves the package's dependencies as it does under pi's install | 2026-10-05 | [The declaration](#the-declaration) | yes, 2026-10-05: `packdecl.NpmTreeInstall`, `packdecl.TreeListEntry` |
| <a id="XB-D7"></a>XB-D7 | *Under (c).* **An unmodified extension may declare `fallback`. Wherever the launch hands no tree for its key, whatever the reason, core contributes the fallback in place of the tree's list entry in the contributing pack's own list contributions, before the fold, and says so once. A key with a fallback never sets [PPX-D24](pi-extensions.md#PPX-D24)'s stop.** Refused beside `patches` | 2026-10-05 | [Delivery and the fallback](#delivery-and-the-fallback) | yes, 2026-10-05 ([XB-D38](#XB-D38)) |
| <a id="XB-D8"></a>XB-D8 | *Under (c).* **`YOLO_PATCHED_TREES` keeps its name and shape and carries unmodified keys too; an absent wire means nothing was handed.** Renaming it moves a host↔jail contract for no behavior | 2026-10-05 | [Delivery and the fallback](#delivery-and-the-fallback) | yes, 2026-10-05: the wire is unchanged |
| <a id="XB-D9"></a>XB-D9 | *Under (c).* **Raw entries are not rewritten and stay pi's, per workspace; moving one into a pack is an edit, with no verb** | 2026-10-05 | [Entries no pack declares](#entries-no-pack-declares) | yes, 2026-10-05: nothing rewrites a raw entry |
| <a id="XB-D10"></a>XB-D10 | **The fork-build slot runs every owner key's pipeline concurrently: checks up to 8 at once, builds up to `min(4, max(1, CPUs/2))` and 1 on Apple Container, decided by the backend capability [XB-D21](#XB-D21) reads; each key's build as soon as its own check finds a candidate, copies as each advance ends; [PF §6.6](patched-forks.md#66-locks-and-their-order)'s locks and order unchanged; lines buffered per key and printed in declaration order, with one start line per build at once; one Ctrl-C cancels every wait.** *(Amended for refusing-capable patched keys by [XB-D66](#XB-D66), designer decision reversible by the owner: following [PF-D81](patched-forks.md#PF-D81) and `failFast`, builds wait for every refusing-capable patched key's patch applicability to settle unless a patch-refusal hatch is set)* | 2026-10-05 | [The pipeline](#the-pipeline), [Output, interrupts and bounds](#output-interrupts-and-bounds) | 2026-10-05 tree arms ([XB-D39](#XB-D39)); 2026-10-06 unified pool ([XB-D56](#XB-D56)): `cli/buildpool.go`, `run.Options.BuildSlot`; `failFast` 2026-12-12 (`4727f2ef1`) |
| <a id="XB-D11"></a>XB-D11 | *Under (c).* **npm metadata is fetched by the host in Go over one keep-alive client per process, once per package name per check, never by an `npm view` subprocess** | 2026-10-05 | [What is shared and what never is](#what-is-shared-and-what-never-is) | yes, 2026-10-05: `packsrc.fetchNpmPackument` |
| <a id="XB-D12"></a>XB-D12 | **No npm cache is shared between builds or with any jail; each build keeps the seal's private cache, removed with its staging** | 2026-10-05 | [What is shared and what never is](#what-is-shared-and-what-never-is) | yes, 2026-10-05 |
| <a id="XB-D13"></a>XB-D13 | **One build jail per key.** Measured on an extension with nothing to install ([XB-D40](#XB-D40)) and in the unified pool (1.2–1.3 s per build, 2026-10-06): under 5 s, so per-pack batching was not built | 2026-10-05 | [The pipeline](#the-pipeline) | measured 2026-10-05 ([XB-D40](#XB-D40)) and 2026-10-06 |
| <a id="XB-D14"></a>XB-D14 | *Confirmed by the maintainer 2026-10-05 ("yes, unshare now").* **`.pi-shared-npm` is retired as `.pi-shared-git` was (its state and `shared_directory` hook gone, `unshare_directory` in their place, refresh lock at `.pi/.yolo-update.lock`, host directory left for a human to delete), and a refresh's stamp and seen-content markers move into its lock's directory so the throttle has the lock's scope.** *(Superseded for the hourly interval on 2026-11-23 by [LU-D1](launcher-update-per-jail-start.md#LU-D1): the marker is now `<bin>.stamp.<id>`, once per jail start; its per-workspace scope beside the lock stands.)* | 2026-10-05 | [Retirement of `.pi-shared-npm` and per-workspace refresh state](#retirement-of-pi-shared-npm-and-per-workspace-refresh-state) | yes, 2026-10-05, with [XB-D29](#XB-D29)–[XB-D33](#XB-D33) |
| <a id="XB-D15"></a>XB-D15 | **[The six lock rules](#the-six-lock-rules) bind every lock this system adds** | 2026-10-05 | [The six lock rules](#the-six-lock-rules) | — |
| <a id="XB-D16"></a>XB-D16 | *Inactive (held store option (a)/(b) only).* Recorded the fixes required if the held store had landed instead of [OQ-6](#OQ-6) (c) | 2026-10-05 | [The held store](#the-held-store) | not taken ([OQ-6](#OQ-6) c) |
| <a id="XB-D17"></a>XB-D17 | ~~`agent_updates` takes `true`, `false`, `"launch"` and `"next-launch"`, at its top level or per pack, user scope only; `true` is `"launch"`. "May it move" reads both strings as yes; a separate reader answers "when"; `host_floor` stays boolean~~ **Superseded 2026-12-21 by owner ruling [`LUP-R1`](../design/launch-update-preparation.md#LUP-R1) (`ff86372d6`) and [`LUP-D1`](../design/launch-update-preparation.md#LUP-D1) (pending build):** `agent_updates` accepts only boolean (`true` / `false`) or a pack-name table of booleans (matching `host_floor`); `"next-launch"` and `"launch"` are retired | 2026-10-05 · superseded 2026-12-21 | [The setting](#the-setting) | superseded (pending build) |
| <a id="XB-D18"></a>XB-D18 | **`false` from a tree's contributing or owning agent pack holds it** *(timing clause for `"next-launch"` superseded 2026-12-21 by [`LUP-R1`](../design/launch-update-preparation.md#LUP-R1) / [`LUP-D1`](../design/launch-update-preparation.md#LUP-D1), pending build; hold rule via `run.PatchedForkHold` stands)* | 2026-10-05 · amended 2026-12-21 | [The setting](#the-setting) | `run.PatchedForkHold` stands; timing reader retired (pending build) |
| <a id="XB-D19"></a>XB-D19 | ~~In next-launch mode a fresh launch hands each key its good build or fallback at once...~~ **Superseded 2026-12-21 for offline next-launch delivery by owner ruling [`LUP-R1`](../design/launch-update-preparation.md#LUP-R1) (`ff86372d6`) and [`LUP-D2`](../design/launch-update-preparation.md#LUP-D2)–[`LUP-D3`](../design/launch-update-preparation.md#LUP-D3) (pending build):** every fresh `agent_updates = true` launch probes with `LaunchCheckThrottle = 0` and builds synchronously; optional proactive pre-warming (`preparationscheduler.go`, `yolo pack prepare start`) retains detached build safety (compare-and-swap, `SIGTERM`/`SIGHUP` build-jail cleanup, known-"no" staging clear) without offline stale-code delivery | 2026-10-05 · superseded 2026-12-21 | [At launch vs for the next launch](#at-launch-vs-for-the-next-launch) | superseded (pending build) |
| <a id="XB-D20"></a>XB-D20 | ~~A background advance is disclosed at spawn (naming keys and log) and its outcome at the next launch (move line, or failure with log and retry time)~~ **Superseded 2026-12-21 by owner ruling [`LUP-R1`](../design/launch-update-preparation.md#LUP-R1) (`ff86372d6`) and [`LUP-D3`](../design/launch-update-preparation.md#LUP-D3) (pending build):** launch-side one-time background outcome notices (`noteBackgroundOutcome`) and detached failure reconciliation are retired with `next-launch` | 2026-10-05 · superseded 2026-12-21 | [At launch vs for the next launch](#at-launch-vs-for-the-next-launch) | superseded (pending build) |
| <a id="XB-D21"></a>XB-D21 | **On Apple Container the background advance checks without building, and the next fresh launch builds a pending candidate in front only when no other yolo jail is running; while one is, it starts on the good build and names `yolo capture <pack>/<name>`** | 2026-10-05 | [Apple Container build gate](#apple-container-build-gate) | source-built in `main` (`internal/cli/preparationapple.go`, `internal/cli/applebuildcapability.go`), with [OQ-XB2](#OQ-XB2) built 2026-12-02; native macOS runtime acceptance remains |
| <a id="XB-D22"></a>XB-D22 | ~~At the Linux host, `yolo host -- <bin>` of an owning agent in next-launch mode starts the same background advance; the next host render swaps the link~~ **Superseded 2026-12-21 by owner ruling [`LUP-R1`](../design/launch-update-preparation.md#LUP-R1) (`ff86372d6`) and [`LUP-D2`](../design/launch-update-preparation.md#LUP-D2) (pending build):** `next-launch` host delivery is retired; proactive pre-warming is optional via `yolo pack prepare start` | 2026-10-05 · superseded 2026-12-21 | [At launch vs for the next launch](#at-launch-vs-for-the-next-launch) | superseded (pending build) |
| <a id="XB-D23"></a>XB-D23 | **A pack's refresh may declare `only_if` (`files`, `project_files`, `contains`); the launcher skips the refresh when none of those files holds any of those fixed strings. `packs/pi` declares `~/.pi/agent/settings.json`, `.pi/settings.json`, and `"npm:`, `"git:`, `"http://`, `"https://`, `"ssh://`** | 2026-10-05 | [Launcher probes and compile caches](#launcher-probes-and-compile-caches) | yes, 2026-10-05 ([XB-D41](#XB-D41)) |
| <a id="XB-D24"></a>XB-D24 | **A program may declare `probe_args`; an invocation whose first argument matches runs no hourly update, MCP server refresh, pre-launch refresh, tree gate or tree step (cold install still runs). `packs/pi` declares `--version` and `-v` (not `--help`)** | 2026-10-05 | [Launcher probes and compile caches](#launcher-probes-and-compile-caches) | yes, 2026-10-05, folded into [XB-D51](#XB-D51) |
| <a id="XB-D25"></a>XB-D25 | **The tree gate runs first in every launcher template, right after update-mode exit and before any install, update or refresh**, amending [PPX-D24](pi-extensions.md#PPX-D24) | 2026-10-05 | [Launcher probes and compile caches](#launcher-probes-and-compile-caches) | yes, 2026-10-05 ([XB-D41](#XB-D41)) |
| <a id="XB-D26"></a>XB-D26 | **A refresh that fails on new settings content records when it failed so it is throttled** *(amended 2026-11-23 by [LU-D1](launcher-update-per-jail-start.md#LU-D1): due again at the next jail start via `<key>.failed.<id>`)* | 2026-10-05 | [Launcher probes and compile caches](#launcher-probes-and-compile-caches) | yes, 2026-10-05 ([XB-D41](#XB-D41)) |
| <a id="XB-D27"></a>XB-D27 | *Confirmed by the maintainer 2026-10-05.* ~~For a pack set to `"next-launch"`, the update-timing ruling amends [OQ-2](#OQ-2): which admitted build a launch gets may depend on what an earlier launch's background advance finished.~~ **Superseded 2026-12-21 by owner ruling [`LUP-R1`](../design/launch-update-preparation.md#LUP-R1) (`ff86372d6`, pending build):** `"next-launch"` is retired; every fresh `agent_updates = true` launch probes live with `LaunchCheckThrottle = 0` | 2026-10-05 · superseded 2026-12-21 | [The held store](#the-held-store) | superseded (pending build) |
| <a id="XB-D28"></a><a id="OQ-XB1"></a>XB-D28 / [OQ-XB1](#OQ-XB1) | **Owner ruling (2026-10-05), superseded 2026-12-21 by owner ruling [`LUP-R1`](../design/launch-update-preparation.md#LUP-R1) (`ff86372d6`, pending build):** ~~In `"next-launch"` mode, everything yolo builds or captures updates in the background.~~ Under [`LUP-R1`](../design/launch-update-preparation.md#LUP-R1), `"next-launch"` mode is retired completely; optional proactive background pre-warming (`preparationscheduler.go`, [`LUP-D2`](../design/launch-update-preparation.md#LUP-D2)) continues to cover trees, forks, and captured programs without serving stale code on relaunch | 2026-10-05 · superseded 2026-12-21 | [What stays in front](#what-stays-in-front) | superseded (pending build) |
| <a id="XB-D29"></a>XB-D29 | **A pre-launch refresh's markers and seen directory live in `<store>/.yolo-refresh/` (`entrypoint.RefreshStateDirName`), beside its lock; writing them never creates the store** | 2026-10-05 | [Retirement of `.pi-shared-npm` and per-workspace refresh state](#retirement-of-pi-shared-npm-and-per-workspace-refresh-state) | yes, 2026-10-05 |
| <a id="XB-D30"></a>XB-D30 | **A refresh whose store is missing or refuses writes says so at every launch** (no machine-wide stamp outside the store) | 2026-10-05 | [Retirement of `.pi-shared-npm` and per-workspace refresh state](#retirement-of-pi-shared-npm-and-per-workspace-refresh-state) | yes, 2026-10-05 |
| <a id="XB-D31"></a>XB-D31 | **A fresh Podman/Apple Container launch (not a sealed build) prints one `rm -rf` reminder line for each `unshare_directory` hook's `at` that still exists as a real directory in the machine store and is not shared by any selected pack; nothing deletes it automatically** | 2026-10-05 | [Retirement of `.pi-shared-npm` and per-workspace refresh state](#retirement-of-pi-shared-npm-and-per-workspace-refresh-state) | yes, 2026-10-05 |
| <a id="XB-D32"></a>XB-D32 | **`basehome.Decls.RetiredSharedDirs` marks each shipped `unshare_directory` hook's `at` as retired so `yolo check`'s base-home sweep neither moves it nor flags it as unknown** | 2026-10-05 | [Retirement of `.pi-shared-npm` and per-workspace refresh state](#retirement-of-pi-shared-npm-and-per-workspace-refresh-state) | yes, 2026-10-05 |
| <a id="XB-D33"></a>XB-D33 | **The `shared_directory` hook stays in core with no shipped user**, keeping configured packs working | 2026-10-05 | [Retirement of `.pi-shared-npm` and per-workspace refresh state](#retirement-of-pi-shared-npm-and-per-workspace-refresh-state) | yes, 2026-10-05 |
| <a id="XB-D34"></a>XB-D34 | **The npm launcher's `npm install -g` sends output to stderr (`>&2`) on every path** so piped launches stay clean | 2026-10-05 | [Launcher probes and compile caches](#launcher-probes-and-compile-caches) | yes, 2026-10-05 |
| <a id="XB-D35"></a>XB-D35 | **Unmodified extensions reuse the `files` + `source` declaration with no `patches` (`packdecl.Contribution.IsBuiltTree`); `from`, `fork_of`, `agent`, `agents`, `?ref=HEAD`, and `follow`/`build` on npm are refused; `fallback` is one line, not equal to the tree's list entry, refused beside `patches` and on every other kind** | 2026-10-05 | [The declaration](#the-declaration) | yes, 2026-10-05: `unmodifiedExtensionProblems`, `fallbackPlacementProblems`, `packload.PatchedTrees` |
| <a id="XB-D36"></a>XB-D36 | **npm source names follow `validate-npm-package-name` (no leading `-`); specs parse as exact version, strict node-semver range (`internal/nodesemver`), or dist-tag; refined to exact `npm-pick-manifest` 11.0.3 rules in [XB-D47](#XB-D47)** | 2026-10-05 | [Building and admitting](#building-and-admitting) | yes, 2026-10-05: `packsrc.ParseNpm`, `npmPackument.pick`, `RefKindNpm*` |
| <a id="XB-D37"></a>XB-D37 | **An unmodified extension naming a fixed revision (git tag/full commit or exact npm version) is checked only until first resolved (`packsrc.CheckDue` / `CheckRecord.Settled`)** | 2026-10-05 | [The declaration](#the-declaration) | yes, 2026-10-05 |
| <a id="XB-D38"></a>XB-D38 | **Fallback substitution is `packload.ApplyTreeFallbacks` applied before `packoverlay.Collect` at jail boot (`entrypoint.withTreeFallbacks`) and host apply/preview (`cli.hostTreeFallbacks`), disclosed once via `run.FallbackLine`, setting no stop** | 2026-10-05 | [Delivery and the fallback](#delivery-and-the-fallback) | yes, 2026-10-05 |
| <a id="XB-D39"></a>XB-D39 | **Parallel tree advance (`cli.runTreesInParallel`) runs up to 8 checks and `min(4, max(1, CPUs/2))` builds (1 on Apple Container) under one interrupt scope, with declaration-ordered output (`cli.orderedOutput`) and pooled child builds (`forkbuildchild.go`)** | 2026-10-05 | [The pipeline](#the-pipeline) | yes, 2026-10-05; jail launches superseded by [XB-D56](#XB-D56), host acts still use this pool |
| <a id="XB-D40"></a>XB-D40 | *Measurement of [XB-D13](#XB-D13).* **Warm build jail start + `npm:is-number@7.0.0` install cost 1.5–3.3 s (n=3), under 5 s, so per-pack batching was not built** | 2026-10-05 | [The pipeline](#the-pipeline) | — |
| <a id="XB-D41"></a>XB-D41 | **Implementation of [XB-D23](#XB-D23)–[XB-D26](#XB-D26):** `refresh.only_if` (`onlyIfSplices`), `probe` (merged into [XB-D51](#XB-D51)'s `probe_args`), tree gate first in all three templates, and `<key>.failed` marker (`_refresh_record_failed`) | 2026-10-05 | [Launcher probes and compile caches](#launcher-probes-and-compile-caches) | yes, 2026-10-05 |
| <a id="XB-D42"></a>XB-D42 | ~~Podman next-launch mode for built trees reads timing and starts a detached background advance; fresh launch serves last good build or fallback, building in front only when neither exists~~ **Superseded 2026-12-21 by owner ruling [`LUP-R1`](../design/launch-update-preparation.md#LUP-R1) (`ff86372d6`, pending build)** | 2026-10-05 · superseded 2026-12-21 | [At launch vs for the next launch](#at-launch-vs-for-the-next-launch) | superseded (pending build) |
| <a id="XB-D43"></a>XB-D43 | **Native-installer and package-manager launcher installs also send output to stderr (`>&2`), matching [XB-D34](#XB-D34)** | 2026-10-05 | [Launcher probes and compile caches](#launcher-probes-and-compile-caches) | yes, 2026-10-05 |
| <a id="XB-D44"></a>XB-D44 | **The retired-shared-dir launch reminder never names any directory declared shared by a shipped pack (`packload.EmbeddedSharedDirs`)**, preventing a configured pack's `unshare_directory` from printing `rm -rf` for another pack's live shared dir | 2026-10-05 | [Retirement of `.pi-shared-npm` and per-workspace refresh state](#retirement-of-pi-shared-npm-and-per-workspace-refresh-state) | yes, 2026-10-05 |
| <a id="XB-D45"></a>XB-D45 | **A refresh lock that cannot be taken gives the next step by cause:** missing store names `yolo stop` + relaunch; existing unwritable store prints `printf %q`-quoted `ls -ld` of both paths | 2026-10-05 | [Retirement of `.pi-shared-npm` and per-workspace refresh state](#retirement-of-pi-shared-npm-and-per-workspace-refresh-state) | yes, 2026-10-05 |
| <a id="XB-D46"></a>XB-D46 | **The refresh worth test and lock owner check read files with bash's `$(<file)` rather than `cat`**, so a user's `security.blocked_tools` shim for `cat` cannot break refreshes or lock release | 2026-10-05 | [Launcher probes and compile caches](#launcher-probes-and-compile-caches) | yes, 2026-10-05 |
| <a id="XB-D47"></a>XB-D47 | **npm version selection matches `npm-pick-manifest` 11.0.3 (less `engines`):** explicit dist-tag resolves directly; no spec is `*`; ranges pick non-deprecated `latest` when satisfying (or `*`, prerelease included), else highest non-deprecated satisfying version, else highest | 2026-10-05 | [Building and admitting](#building-and-admitting) | yes, 2026-10-05: `npmPackument.pick` |
| <a id="XB-D48"></a>XB-D48 | **A registry 404 or unmatched npm dist-tag/range is reported as a spec edit error (with `yolo pack update`), never as a transient `FetchErr`** | 2026-10-05 | [Building and admitting](#building-and-admitting) | yes, 2026-10-05: `packsrc.errNpmNoPackage`, `findNpmCandidates` |
| <a id="XB-D49"></a>XB-D49 | **`yolo pack status` reports a settled unmodified extension (`CheckRecord.Settled`) as having no next scheduled check, naming `yolo pack update` to check manually, and omits series phrasing for `?ref=` holds and nested-launch reasons** | 2026-10-06 | [The declaration](#the-declaration) | yes, 2026-10-06 |
| <a id="XB-D50"></a>XB-D50 | **A host act's tree build log (`<logs>/tree-build-<slug>.log`) is opened only once the build starts under its lock, appended after a header line, and rotated to `.1` past 1 MiB rather than truncated** (jail launches write per-launch `.yolo/build-<slug>.log`, [PF-D79](patched-forks.md#PF-D79)) | 2026-10-06 | [Output, interrupts and bounds](#output-interrupts-and-bounds) | yes, 2026-10-06 |
| <a id="XB-D51"></a>XB-D51 | **`probe_args` across all three launcher templates (first arg only) also skips auth steps, model menus, and pin-move reinstalls while keeping fork materialization; declared on `pi` (`--version`, `-v`) and `claude`, `codex`, `copilot`, `opencode`, `oh-omp`, `agy` (`--version`)** | 2026-10-05 | [Launcher probes and compile caches](#launcher-probes-and-compile-caches) | yes, 2026-10-05: `internal/entrypoint/probeargs.go` |
| <a id="XB-D52"></a>XB-D52 | **`program.temp_caches` links missing `<tmpdir>/<name>` to `~/.local/state/yolo/compile-cache/tmp/<name>` before exec (never replacing an existing entry); `packs/pi` declares `jiti`** | 2026-10-05 | [Launcher probes and compile caches](#launcher-probes-and-compile-caches) | yes, 2026-10-05: `internal/entrypoint/compilecache.go` |
| <a id="XB-D53"></a>XB-D53 | **Launchers with a resolved `node_floor` set `NODE_COMPILE_CACHE=~/.local/state/yolo/compile-cache/node` unless already set** (not for native-binary agents) | 2026-10-05 | [Launcher probes and compile caches](#launcher-probes-and-compile-caches) | yes, 2026-10-05: `internal/entrypoint/compilecache.go` |
| <a id="XB-D54"></a>XB-D54 | **At most once a day per workspace, launchers prune files under `~/.local/state/yolo/compile-cache` untouched for 7 days without removing directories** | 2026-10-05 | [Launcher probes and compile caches](#launcher-probes-and-compile-caches) | yes, 2026-10-05: `internal/entrypoint/compilecache.go` |
| <a id="XB-D55"></a>XB-D55 | **At the host (`yolo host`), no jail launcher template runs, so pi's host compile-cache defaults stand** | 2026-10-05 | [Launcher probes and compile caches](#launcher-probes-and-compile-caches) | yes, 2026-10-05 |
| <a id="XB-D56"></a>XB-D56 | **Unified jail build slot (`run.Options.BuildSlot`, `cli/buildpool.go`) runs patched forks, plain forks' missing builds, and extensions in one goroutine pool under one interrupt scope, FIFO by declaration order, child builds via `yolo internal fork-build-jail`, delivery record writes serialized by `run.handedFileMu`, one progress line, declaration-ordered output, and Ctrl-C ending every wait ([PF-D80](patched-forks.md#PF-D80))** | 2026-10-05 | [The pipeline](#the-pipeline), [Output, interrupts and bounds](#output-interrupts-and-bounds) | yes, 2026-10-05: `cli/buildpool.go`, `run/buildslot.go`, `run.handedFileMu` |
| <a id="XB-D57"></a>XB-D57 | **A fresh launch whose slot has work starts its image identity eval (`run.identityMemo`) and nix derivation build silently beside the slot (`image.Prewarm`), overlapping them without loading, tagging or rooting.** *(Amended for slots with refusing-capable patched keys by [XB-D66](#XB-D66), designer decision reversible by the owner: prewarm waits for the patch-applicability settle barrier unless a patch-refusal hatch is set)* | 2026-10-05 | [The pipeline](#the-pipeline) | yes, 2026-10-05: `run/imageprewarm.go`, `image.Prewarm`; [XB-D66](#XB-D66) deferral pending build |
| <a id="XB-D58"></a>XB-D58 | ~~Built-tree timing precedence: owning agent pack's `agent_updates` entry, then contributing pack's, then `"*"`, then top-level, then at-launch~~ **Superseded 2026-12-21 by owner ruling [`LUP-R1`](../design/launch-update-preparation.md#LUP-R1) (`ff86372d6`) and [`LUP-D1`](../design/launch-update-preparation.md#LUP-D1) (pending build):** `config.PackTimingDecision` is retired along with `"next-launch"` and `"launch"` | 2026-10-08 · superseded 2026-12-21 | [The setting](#the-setting) | superseded (pending build) |
| <a id="XB-D59"></a>XB-D59 | **Background advance uses `NoWait` on check record, mirror, walk mirror, and build locks, skipping held keys silently (only completed-build settle waits); a check hitting a held mirror lock restores its prior stamp** | 2026-10-08 | [The six lock rules](#the-six-lock-rules) | yes, 2026-10-08: `packsrc.Store.NoWait`, `packsrc.ErrLockHeld`, `advance.lockHeldSkip` |
| <a id="XB-D60"></a>XB-D60 | **Background advance resolves keys from user config with background context, `NoWait`, and detached-git posture; unresolved keys record `"unresolved"` naming `yolo capture`** | 2026-10-08 | [At launch vs for the next launch](#at-launch-vs-for-the-next-launch) | yes, 2026-10-08: `cli.runBackgroundAdvanceUnder`, `config.ResolvePackSpec` |
| <a id="XB-D61"></a>XB-D61 | *Slice 1 transitional behavior (2026-10-08):* Apple Container, host launches, patched forks and captured programs initially fell back to at-launch updates. **Superseded in `main` by [ongoing preparation](../design/launch-update-preparation.md)** (`preparationapple.go`, `hostfloor.go`, `preparationforks.go`, `preparationprogram.go`) | 2026-10-08 | [At launch vs for the next launch](#at-launch-vs-for-the-next-launch) | superseded in `main` |
| <a id="XB-D62"></a>XB-D62 | **A background key skips a held sibling mirror lock in its own process too (`packsrc.flockTry`), while independent repositories build in parallel** | 2026-10-08 | [The six lock rules](#the-six-lock-rules) | yes, 2026-10-08: `packsrc.flockTry` |
| <a id="XB-D63"></a>XB-D63 | **Only a completed build's settle may wait for its record lock; initialization, legacy re-key, replay bookkeeping, and cleanup use `NoWait`** | 2026-10-08 | [The six lock rules](#the-six-lock-rules) | yes, 2026-10-08: `advance.records`, `advance.loadOrRecover`, `run.RekeyLegacyGood` |
| <a id="XB-D64"></a>XB-D64 | **Per-key background outcomes live under `~/.local/share/yolo-jail/background-advance/` (never `cache/`), written by rename and claimed by the next fresh launch via rename; shared log `~/.local/share/yolo-jail/logs/background-advance.log` rotates past 1 MiB** | 2026-10-08 | [At launch vs for the next launch](#at-launch-vs-for-the-next-launch) | yes, 2026-10-08: `cli.noteBackgroundOutcome`, `paths.BackgroundAdvanceDir` |
| <a id="XB-D65"></a>XB-D65 | **A cancelled background build child has its build jail removed by name at once on its recorded runtime before staging is inspected; background builds keep `forkBuildWaitBound`, and spawns skip keys whose background lock is held** | 2026-10-08 | [At launch vs for the next launch](#at-launch-vs-for-the-next-launch) | yes, 2026-10-08: `advance.removeBuildJailOf`, `run.ForceRemoveContainer` |
| <a id="XB-D66"></a>XB-D66 | *Designer decision (from operator request `YOLO-JAIL-58`; reversible by the owner), amending [XB-D10](#XB-D10) and [XB-D57](#XB-D57) to honor [PF-D81](patched-forks.md#PF-D81) (fatal patch conflicts, ruled 2026-10-09).* **In a fresh jail launch's fork-build slot (`run.Options.BuildSlot`, `internal/cli/buildpool.go`, `internal/cli/run/buildslot.go`), every key whose patch failure refuses the launch (`advance.launchRefusesForFailure`: patched forks, and patched extensions with no `fallback` that a selected agent pack loads, excluding keys under `YOLO_SKIP_PATCHES`) settles its patch-series applicability — including fresh, uncached conflict discovery (`advance.walk`) — before any key in the pool starts a sealed build and before `startImagePrewarm` starts `image.Prewarm`.** A conflict that refuses the launch closes `buildPool.refusing` (`buildPool.failFast`) so no unrelated build or image prewarm starts; waiting settlers hold no build slot so 1-slot pools (`maxBuilds == 1`) cannot deadlock. When a patch-refusal hatch is set (`patchRefusalBypassed`: `YOLO_ALLOW_PATCH_FAILURES` or `YOLO_ALLOW_MISSING_PROGRAMS` non-empty) or no refusing-capable patched key is in the slot, the barrier is bypassed and [XB-D10](#XB-D10) / [XB-D57](#XB-D57) stand unchanged. Host acts (`cli/treepool.go`) and `yolo capture` are unchanged | 2026-12-18 | [The pipeline](#the-pipeline) | partial: `failFast` and `failFastOnRecordedPatchFailure` landed 2026-12-12 (`4727f2ef1`); cross-key settle barrier landed (`addSettlingFork`, 2026-12-18); deferred `image.Prewarm` pending build |
| <a id="OQ-XB2"></a>[OQ-XB2](#OQ-XB2) | *Designer decision (reversible; the owner may overturn), Option C — tier 1 structural fix.* **On Apple Container, `appleContainerCanBuildNow` (`internal/cli/applebuildcapability.go`) counts a running `yolo-*` container as a running yolo jail only when a bounded `container inspect <id>` (`runtime.MountsFromContainerInspectJSON`) confirms it binds `/opt/yolo-jail/bin` (`prune.PrefixBinMountDest`) with a non-empty source — matching the store reapers' tri-state `inspectMountSourceKnown` (`internal/prune/probes.go`).** Helper containers without that mount (`yolo-ac-builder`, `yolo-linux-builder`, custom `YOLO_AC_BUILDER_NAME`) are skipped; inspect errors, timeouts, or parse failures fail closed as unknown liveness. Rejected: hardcoded name lists (break under `YOLO_AC_BUILDER_NAME`) and labels (miss already-running builders) | 2026-12-02 | [Apple Container build gate](#apple-container-build-gate) | yes, 2026-12-02: `appleContainerIsYoloJail`, `applePreparationInspect`; native macOS runtime acceptance remains |
