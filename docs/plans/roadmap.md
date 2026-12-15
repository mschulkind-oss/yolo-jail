---
title: "Roadmap"
status: accepted
tags: [roadmap, priorities, milestones]
summary: "Staged release roadmap (v0.22 to v0.24) owning the priority order of yolo-jail's open work and the reason for each milestone; each linked document owns its own state and next step."
vantage:
  status-chip: true
---

# Roadmap

**Reconciled:** 2026-12-15.

This page owns the order in which open work is taken up, and why. Document order is priority order — both for
Vantage and for `tillr`. Each linked document owns its own state, next step, and gates; read it before starting,
because a place on this list is not permission to build.

## Ordering basis

Work is staged into three release milestones (`v0.22` to `v0.24`), drained one milestone at a time. Earlier
releases come first; within each milestone, items are ordered by priority. Explicitly downranked or shelved
work sits in the Parked section after `v0.24`, followed by open owner rulings and external waits. Doc
graduations run opportunistically only when higher-milestone lanes are idle.

## v0.22: Close out in-flight work, TCB fuzzing, first-class macOS non-VM, confinement strategies, startup perf, anti-slop Layer 1, and coworker release

Finish every in-flight multi-slice build and Go `testing.F` TCB fuzzing, make `seatbelt-self` and `macos-user`
first-class for performance alongside Linux Podman, lock explicit confinement posture contracts per setup, make
dependency updates and startup caching predictable, clean up surface prose and verbose launch logs, and give
teammates on macOS and Linux a compelling shareable team pack with minutes-long onboarding, safe brokered
approval gates for external tools, automatic disk maintenance, and optional non-Claude models in Claude Code.

1. [Pack-free, workspace-scoped HTTP auth proxies (`PFHP-D1`–`PFHP-D6`)](../design/pack-free-http-proxy.md) — let users declare workspace-scoped `[http_proxy.<name>]` entries directly in `~/.config/yolo-jail/config.toml` reusing `internal/httpauthproxy/` without authoring a custom pack; waits on owner rulings for [OQ-PFHP1](../design/pack-free-http-proxy.md#OQ-PFHP1) (workspace scoping and gate model) and [OQ-PFHP2](../design/pack-free-http-proxy.md#OQ-PFHP2) (TOML namespace) before expanding [the companion plan seed](../design/pack-free-http-proxy-plan.md).

2. [Flapboard project representation and adoption](../design/flapboard-transparent-proxy-handoff.md) —
    establish approved project/role bindings before external adoption, so shared repository discovery
    assists requests without creating a Git-to-Flapboard grant dependency. The
    [setup-scoped env reference](../reference/setup-scoped-env.md) and
    [generic proxy contract](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack)
    own the underlying environment and transport mechanisms.
    In parallel, verify [fetched-pack delivery and host installation advice](BACKLOG.md#fetched-pack-acceptance).
    Check the [proxy and scoped environment design](../design/flapboard-auth-loophole-and-setup-scoped-env.md)
    against combined CI, then verify that the fetched pack exposes client settings in the jail
    but not on the host. Keep this acceptance test independent of the identity decision.

3. [Verify published asset catalogs](BACKLOG.md#catalog-acceptance) before enrolling consumers.
    A foreground session must keep its selected version while a new worker can resolve a later one.
    Keep this separate from [shared data placement](../design/shared-data-artifacts.md) and
    [live service changes](../design/zero-restart-live-operation.md).

4. **Host-sharing modes, evergreen staging, optional config-only shim.** Name the three ways a pack program reaches the host in one place (`yolo config-ref`, `yolo check`, `yolo host`): not shared, shared without a shim (the binary is staged on the host PATH and called directly), and shared with a shim (`exec yolo host -- bin`, which injects `[env.set]`). State the trade-offs in plain words: per-call startup cost, env injection, shadowing a host tool, update behavior, and host breakage when yolo is unhealthy. `yolo check` and `yolo host status` report, per program, the mode in effect and why (manifest flag, user map, or default), and flag a stale shim. Every jail launch refreshes the staged binary for shared-without-shim programs, replacing it atomically and keeping the previous binary when a build fails, so `yolo host apply` stops being the only update point. Do not build a thin always-current shim. An opt-in, default-off shim that only injects configuration and then execs the staged binary is a later slice; its design question is how it reads config cheaply. Done when a fresh agent reading only `yolo --help` and `config-ref` picks the right mode for a new pack program.
5. **Discover the subscription model catalog instead of declaring it.** Build the `openai-codex` list from the subscription endpoint's own model list, using the broker token, at jail start or from a short cache, and take display name, visibility, context window and maximum window from the response. Resolve the `client_version` the endpoint requires without a local codex, from the npm `latest` tag cached with a last-good fallback, because a stale version silently hides new models. The pack keeps only what discovery cannot supply (aliases, descriptions, ordering); a user entry still overrides per alias. When the endpoint or token is unavailable, keep the last discovered list, not the built-in one, and say so in `yolo check`. Confirm or drop the 1M variants, which exceed the endpoint's stated maximum, and apply the same treatment to any other hand-shipped subscription catalog. This revisits the declared-list ruling for this one provider because the list went stale within weeks. 
6. [Default-on background CPU priority for Linux Podman jails](../design/background-cpu-priority.md)
   ([OQ-BCP1](../design/background-cpu-priority.md#OQ-BCP1)) — place unmapped rootless Linux Podman jails in a
   runtime `yolo-jails.slice` with `CPUWeight=idle` (`cpu.idle=1`) so interactive desktop wakeups preempt jail
   workloads, with a user-scope opt-out; waits on the owner's ruling on composition with mapped `resource_groups`.

   - [Bound verification load and compare native Go caching](BACKLOG.md#verification-cost)
     before making the full test suite the default for ordinary edits.
   - [Protect interactive work inside each jail](BACKLOG.md#interactive-job-priority).
     Desktop priority alone cannot keep an agent responsive when its own builds saturate the jail.
   - [Separate build scratch from test fixtures and agent worktrees](BACKLOG.md#build-scratch)
     so verification cannot exhaust the memory-backed temporary filesystem.

7. **Generalized host-side service sign-in ([`OQ-GS1`](../design/generalized-service-sign-in.md#OQ-GS1)–[`OQ-GS2`](../design/generalized-service-sign-in.md#OQ-GS2), `GS-D1`–`GS-D4`)** —
   [`docs/design/generalized-service-sign-in.md`](../design/generalized-service-sign-in.md) — `DECIDED`
   (2026-12-09): reusable user-scope `[auth_services.*]` registrations (100% generic in core), host-only
   `client_secret`/refresh-token custody with host-side `yolo auth login <service>` (narrowing `MS-R2`),
   consumer bindings across `mcp-auth`, `[http_proxy]`, and `pack-brokers-http`, and default-off
   per-workspace grants for all external service auth (superseding [`OQ-MA5`](../design/mcp-auth-sharing.md#decision-ledger)/`MA-D11`). Highest priority
   build slice for `v0.22`.

8. **Host-mediated external-tool approval, MCP elicitation, and connector filtering (coworker release)** —
   generic host-side controls that make yolo compelling for teammates and internal org adoption without
   hardcoding any vendor or service names in core:
   - **Approval-broker form/URL elicitation & host MCP proxy mediation** (`item-idea-5223bdbc7c`): extend
     `internal/approvalqueue`, the browser approval UI, desktop notifications, and `yolo approve` with
     generic typed-form (`form_schema`) and URL-mode prompts (visibly separated from yolo capability
     grants), plus host-side MCP proxy `elicitation/create` handling so write confirmations work across
     every agent outside the jail trust boundary.
   - **Fine-grained per-workspace external-tool filtering**: per-workspace allow/ask/deny rules for
     external MCP tools and writes on top of [`OQ-GS2`](../design/generalized-service-sign-in.md#OQ-GS2) default-off service grants.
   - **Agent-bundled connector filtering** (`item-idea-f9fc6f0a21`): gate or filter third-party
     connectors that ride on inference auth so workspaces cannot silently reach external services through
     an agent's built-in connector plane.

9. [Generic MCP form and URL elicitation (`GME-D1`–`GME-D10`)](../design/generic-mcp-elicitation.md) — extend `internal/brokerstore`, `yolo approve`, desktop notifications, and the browser approval queue with constrained typed-form and URL elicitation under strict trust-boundary framing, paired with a generic host-side MCP proxy for server-initiated `elicitation/create` and an opt-in in-jail client doorway (zero vendor/service names in core).

10. [First-class macOS non-VM setups](../design/macos-user-model.md) — finish remaining `seatbelt-self` and
    `seatbelt-yolo-account` performance, keychain, and TLS work across
    [the macos-user plan](../design/macos-user-model-plan.md),
    [macOS no-VM direction](../reference/macos-no-vm-direction.md),
    [macOS backend performance](../research/macos-backend-performance.md#8-results),
    [Claude's sign-ins in macOS Keychain at `yolo host`](../design/claude-keychain-at-host.md#3-the-design),
    [keychain from a jail](../design/keychain-from-a-jail.md), and
    [native TLS under macos-user](../reference/macos-native-tls.md).
    Follow-on nix materialization UX slice:
    [macos-user nix materialization: skip-eval timeout disclosure, generous guard, and live build progress (`MNP-D1`–`MNP-D4`)](../design/macos-user-nix-progress.md) —
    designer decisions (2026-12-11, reversible by the owner); ready to build Tasks
    `t1`–`t2` from [the companion plan](../design/macos-user-nix-progress-plan.md): raise `skippedNames`'s
    120s kill to a 10m failure guard with an explicit, actionable timeout disclosure line and surface
    live summarized nix stderr progress alongside the elapsed tick on the `macos-user` progress line.

11. [macos-user staged `home-overlay` and `ctx` reclaim and APFS-cloned staging (`MSO-D1`–`MSO-D3`)](../design/macos-staged-overlay-reclaim.md#4-decision-ledger) —
    `DECIDED` (`MSO-D1`–`MSO-D3`, designer decisions from operator request, 2026-12-11,
    reversible by the owner): execute Tasks `t1`–`t3` in
    [the companion build plan](../design/macos-staged-overlay-reclaim-plan.md) to add fail-closed,
    liveness-gated `macosuser.PruneStagedHomeOverlays` and `macosuser.PruneStagedCtx` reclaimers,
    wire them into `yolo prune` / `yolo prune --apply` and `yolo stores`, and stage `home-overlay`
    via APFS `clonefile(2)` with regular-copy fallback while preserving
    [`GC-D1`](../design/automatic-store-gc.md#GC-D1) automatic-maintenance follow-up.

12. **Linux `FICLONE` / `--reflink=auto` staging for pack trees, `host-floor`, and setups**: use `ioctl(FICLONE)` or `--reflink=auto` with regular-copy fallback when staging `packs/trees`, `host-floor/programs`, and `.yolo/setups/*/home` on reflink-capable filesystems (XFS `reflink=1` and btrfs), complementing [bounded store GC](../design/bounded-pack-and-snapshot-gc.md) and macOS APFS `clonefile(2)` in [macos-staged-overlay-reclaim.md](../design/macos-staged-overlay-reclaim.md). First stop: add a shared Linux reflink copy helper and wire it into pack-tree, `host-floor`, and setup staging. Measured on a 500 GiB XFS host, the same files exist hundreds of times and a weekly `duperemove` pass that ran 17 hours is the only thing hiding the growth, so the helper also covers the per-jail staging copies under `agents/<jail>/pack-trees/`, a fourth site that `packs/trees` alone does not reach.

13. [macos-user provisioning performance — per-program spans, no-op fast path, and parallel installs (`MPP-D1`–`MPP-D6`)](../design/macos-user-provision-perf.md#6-decision-ledger) —
    `DECIDED` (`MPP-D1`–`MPP-D6`, designer decisions from operator request, 2026-12-11,
    reversible by the owner): execute Tasks `t1`–`t4` in
    [the companion build plan](../design/macos-user-provision-perf-plan.md) to add attribute-bearing
    recorded child spans in `internal/perf`, emit per-program and per-phase `macos_user.provision`
    timings via `<workspace>/.yolo/logs/provision-perf.log` and host readiness probes, add a
    fail-closed host-side `<workspace>/.yolo/provision-state.json` no-op fast path, and parallelize
    independent `_yolo_ready` installs across conflict-free install-prefix lanes.

14. [Dependency update lifecycle, startup budgets, and caching (`DU-D1`–`DU-D8`)](../design/dependency-update-lifecycle.md#7-decision-ledger) —
    review the [pending dependency updates](BACKLOG.md#dependency-review) separately from the automation;
    establish one predictable update matrix across `yolo`, Nix/OCI image, `mise`, pack programs/`host_floor`,
    and git packs/extensions, paired with trace-driven cold/warm startup caching building on
    [startup tracing](../design/startup-tracing.md) ([plan](../design/startup-tracing-plan.md)),
    [launcher updates per jail start](../reference/launcher-update-per-jail-start.md), and
    [host floor update cadence](../design/host-floor-update-cadence.md#the-rule).
    `dependency-update-lifecycle.md` is `DECIDED` (`DU-D1`–`DU-D8`, designer decisions settling
    [`OQ-DU1`](../design/dependency-update-lifecycle.md#OQ-DU1)–[`OQ-DU4`](../design/dependency-update-lifecycle.md#OQ-DU4),
    reversible by the owner): ready to build `DU-D1`–`DU-D3`, `DU-D5`, and
    `userguide/guides/updates-and-performance.md` now, with `DU-D4`/`DU-D8` following `U7b`–`U9`.
    Follow-on startup-perf slice:
    [copier store-path cache and post-ready housekeeping handoff (`CH-D1`–`CH-D4`)](../design/copier-cache-and-housekeeping-handoff.md) —
    `DECIDED` (designer decisions from 2026-12-11, reversible by the owner): cache the resolved
    `.#imageCopier` store path in pure Go by flake-and-system hash and move container housekeeping
    past jail readiness so it stops contending with `container.create` for Podman's storage lock.
    Next startup-perf slice:
    [host-wide launch coalescing, image-load singleflight, and unchanged pack/config fast paths (`HLC-D1`–`HLC-D5`)](../design/host-launch-coalescing.md) —
    `DECIDED` (designer decisions from 2026-12-11, reversible by the owner): coalesce cross-process
    `preparation.check` probes by `(repo, ref)` with a 15-second TTL, serialize `launch.auto_load_image`
    misses by `imageIdentity` ahead of `image.nix_build`, and fast-path unchanged `launch.probe.config`,
    `launch.stage_packs`, and `launch.materialize_packs` via in-process sharing and host-only read-only
    pack snapshots.
    Follow-on fork-build & guardrails slice:
    [cross-workspace fork-build deduplication, host CPU contention hints, and guardrails git fast path (`FBD-D1`–`FBD-D5`)](../design/fork-build-dedup-and-git-churn.md) —
    `DECIDED` (designer decisions from 2026-12-11, reversible by the owner): deduplicate fork builds across
    pack names and refs by build content, cap concurrent `fork-build-jail` runs host-wide, surface active
    build phases and Linux CPU pressure contention hints on the progress line, and eliminate extra subshell
    forks in `packs/guardrails`'s `git` shim.
    Follow-on container boot & teardown slice:
    [container boot parallelism, unchanged boot artifact caching, and Podman teardown latency (`CBT-D1`–`CBT-D8`)](../design/container-boot-and-teardown-perf.md) —
    `DECIDED` (designer decisions from 2026-12-11, reversible by the owner): parallelize independent
    `container.boot.*` steps across five lanes behind a frozen environment spine with explicit per-step
    timings, share loaded packs and Node-floor lookups with convergent writes and a fail-closed digest cache
    for unchanged boot artifacts (including `generate_agent_launchers`), and eliminate redundant Podman
    probes and serial host-process waits in keeper and `yolo stop` teardown.

15. [Bounded keep-N and age-based GC for pack trees, host snapshots, and global store state (`BGC-D1`–`BGC-D7`)](../design/bounded-pack-and-snapshot-gc.md#6-decision-ledger) —
    `DECIDED` (designer decisions, 2026-12-11, reversible by the owner): execute Tasks
    `t1`–`t3` in [the companion plan](../design/bounded-pack-and-snapshot-gc-plan.md) to add fail-closed
    keep-3 and 14-day age GC for `packs/trees`, lease-gated keep-3 GC for `host-floor/programs` and
    `host-trees`, intra-`<cname>` stale staging sweeps under `agents/`, lossless `objects.git` compaction
    and fail-closed orphan cleanup for `skill-imports/`, and unified wiring of `flake-bundles`, `archive`,
    `build-cache`, and all bounded families into `yolo prune`, quiet post-launch housekeeping, and
    `cli.storeGCPass`, coordinated with [good-citizen storage management](../design/good-citizen-storage-management.md).
    [Avoid redundant pack trees](BACKLOG.md#pack-copy-volume) before tuning copy speed.
    Cheaper copies still leave the same number of paths to inspect and retire.

16. [Dedicated persistent build cache for sealed build jails (`SBC-D1`–`SBC-D6`)](../design/sealed-build-cache.md#5-decision-ledger) —
   `DECIDED` (designer decisions from 2026-12-08, reversible by the owner): give container sealed build jails
   one dedicated, credential-free, yolo-owned persistent Go/npm cache store (`~/.local/share/yolo-jail/build-cache`
   mounted at `/var/cache/yolo-build` with `GOCACHE`, `GOMODCACHE`, `NPM_CONFIG_CACHE`, and `npm_config_cache`),
   accounted for in the persistence map and seal contract and visible to `yolo stores` and `yolo prune` (Tasks
   `t1`–`t3` in [the companion plan](../design/sealed-build-cache-plan.md)). Follow-on:
   [CircleCI-style keyed build caches and extra tool caches for sealed builds (`CBC-D1`–`CBC-D7`)](../design/circleci-style-build-caches.md#6-decision-ledger) —
   `DECIDED` (designer decisions from 2026-12-10, reversible by the owner): extend `build-cache/` with pnpm,
   uv, and Cargo registry/git caches and add host-side, checksum-keyed directory snapshots in
   `~/.local/share/yolo-jail/build-cache-keyed/` declared via `build_caches` in `pack.toml`/`pack.json`,
   visible to `yolo stores` and LRU/age-pruned by `yolo prune`.

17. [Good-citizen storage tiering, cache bounds, shadow visibility, and `.yolo/durable` cleanup (`GSM-D1`–`GSM-D9`)](../design/good-citizen-storage-management.md) —
    consolidate cache/durable storage tiering and shadow cleanup under a four-tier Goldfish Good-Citizen storage model with
    zero-side-effect `yolo paths --json`, fast workspace and host/jail `per_side_paths` shadow visibility,
    safe `yolo durable ls|prune`, and orphan shadow cleanup; waits on owner rulings for
    [OQ-GSM1](../design/good-citizen-storage-management.md#OQ-GSM1) (declarative `[storage]` tiering),
    [OQ-GSM2](../design/good-citizen-storage-management.md#OQ-GSM2) (`cache/` eviction polarity), and
    [OQ-GSM3](../design/good-citizen-storage-management.md#OQ-GSM3) (`.yolo/durable/` auto-GC boundary)
    before expanding [the companion plan seed](../design/good-citizen-storage-management-plan.md).
    Include the [host storage sweep and alert checks](BACKLOG.md#host-storage-sweep) to distinguish
    recoverable space from active work.

18. [Shared data artifacts and catalogs (`SDA-D1`–`SDA-D9`)](../design/shared-data-artifacts.md) —
    `IMPLEMENTED (Slices 1–4)` (2026-12-15; owner rulings [OQ-SDA1](../design/shared-data-artifacts.md#OQ-SDA1)–[OQ-SDA3](../design/shared-data-artifacts.md#OQ-SDA3) settled):
    add a declarative, content-addressed data package manager for jails, coordinated with
    [good-citizen storage management](../design/good-citizen-storage-management.md): host-owned download,
    `sha256` verification, hardened archive extraction (zero host code execution), deduplication, and
    shared-cache placement with optional fast/cold roots and pin-aware 50 GiB LRU eviction; zero-approval
    public HTTP(S) catalogs and digest-pinned public artifacts with `yolo request` / `yolo allow` for
    private artifacts; zero-restart live in-session discovery and `ro` vs `cow` (`reflink`/`clonefile`)
    exposure that fails closed with upfront byte-cost disclosure, explicit full-copy opt-in, and
    per-consumer storage attribution (excluding cross-workspace agent-promoted derived assets in v1).
    Slices 1–3 (`internal/sharedartifacts/`, `internal/config/artifacts.go`, `yolo artifacts`,
    `/var/lib/yolo-artifacts/ro` mounts, `yolo stores`/`yolo prune` integration) and Slice 4
    (`integration/sharedartifacts_test.go`) are implemented in [the plan](../design/shared-data-artifacts-plan.md);
    live-host `just test` execution, automatic `sharedartifacts.Broker` lifecycle wiring in `yolo run`,
    and macOS `clonefile`/Seatbelt verification remain pending live-host runs.

19. **In-jail Tier 2 cold-storage control and non-btrfs local scratch (`ionice`) for workspace artifacts**: give workspace agents direct, safe control to move cold multi-GiB artifacts (such as Android SDKs or emulator images) between Tier 1 (`$YOLO_DURABLE_DIR`) and Tier 2 cold storage without manual host relocation, and support a dedicated non-btrfs Tier-2 local scratch mount plus `ionice` inside the jail, coordinated with [good-citizen storage management](../design/good-citizen-storage-management.md) and [shared data artifacts](../design/shared-data-artifacts.md). First stop: specify the workspace cold-tier/scratch mount or `yolo durable` tiering verb and host-side tier mapping.

20. **Isolate agent session histories from regeneratable `.yolo/` state and tier large durable blobs**: establish an authoritative taxonomy separating irreplaceable agent session histories from regeneratable binaries, caches, and setup state inside `.yolo/`, move session histories into a dedicated backup-friendly root, auto-tag regeneratable subdirs with `CACHEDIR.TAG` / `.nobackup`, and route multi-GiB `.yolo/durable/` blobs (such as VM disk images) to Tier 2 storage, coordinated with [good-citizen storage management](../design/good-citizen-storage-management.md) and in-jail Tier 2 cold-storage control. First stop: inventory every agent pack's session-history vs. regeneratable paths across `.yolo/setups/`, `.yolo/unified-home/`, and `.yolo/home/`.
    Verify [Pi recording and child-session retention](BACKLOG.md#pi-recording) before moving
    or reclaiming agent state. Missing observations are not evidence that a file is disposable.

21. **In-jail agent resource awareness, allocation pressure, and optional hard limits**: give a running jail agent a live view of the resources it is consuming (CPU, RAM, disk/storage, I/O, network, and any other relevant dimensions, with honest per-setup capability reporting where a backend cannot observe a metric), paired with a clear allocation framework and pressure signals so the agent actively budgets parallel jobs, caches, and heavy workloads, plus a clean path to optional hard limits where enforcement is supported; coordinates with [resource groups](../design/resource-groups.md) and [good-citizen storage management](../design/good-citizen-storage-management.md). First stop: inventory what each setup (`podman-self`, `apple-container-self`, `seatbelt-self`, `macos-user`, `host-self`) can already measure via cgroups, host probes, or `yolo`, and design the in-jail reporting surface, pressure/budget model, and escalation path to hard caps.

22. **Stop `yolo-embedded-lease-*` from exhausting `/tmp` tmpfs inodes**: investigate why `loadFallbackLocked()` in `internal/packload/embeddedcache.go` unpacks per-process `yolo-embedded-lease-*` trees into `/tmp` across ~33 processes (~43.6k inodes per lease on `terrapin`, exhausting the 1M tmpfs inode cap), and replace per-process `/tmp` duplication with a shared/read-only cache or non-tmpfs fallback. First stop: inspect callers triggering `loadFallbackLocked()` and measure the materialized `yolo-embedded-lease-*` tree contents.

23. **Consolidate host `/tmp` usage under a single owned temp root**: stop scattering dozens of top-level `yolo-*` directories and files directly into host `/tmp` (`yolo-launch-service-*`, `yolo-skills-*`, `.yolo-skill-inventory-*`, `yolo-embedded-lease-*`, `yolo-pack-*`, `yolo-config-migrate-*`, `yolo-host-skills-*`, etc.) by routing ephemeral host scratch through one per-user runtime/temp root (e.g., `$XDG_RUNTIME_DIR/yolo-jail/` or `/tmp/yolo-jail-<uid>/`) with bounded cleanup/reaping in `yolo prune`, coordinated with `yolo-embedded-lease-*` `/tmp` inode relief and [good-citizen storage management](../design/good-citizen-storage-management.md). First stop: audit every production `os.MkdirTemp("", ...)` / `os.CreateTemp("", ...)` / `os.TempDir()` call site in `internal/` and introduce a shared `paths` temp-root helper with a lint/test guard against new bare `/tmp` prefixes.

24. **Prevent `yolo-jail-keeper` shutdown from spawning `catatonit` and hanging 90s on `TimeoutStopSec`**: set a tight `TimeoutStopSec` on `yolo-jail-keeper-*.scope` units, prevent rootless `podman` teardown from spawning a `catatonit` pause process inside the keeper `.scope` when `podman-pause` is already stopping during systemd session shutdown, and avoid N-keeper concurrent `podman` DB contention when systemd is tearing down `libcontainer-*.scope`. First stop: inspect `internal/cli/run/keeper_linux.go` and `keeper.go` scope properties and `SIGTERM` teardown path.

25. **Launch, trace, credential, and sealed-build fixes.** Start with reproducible failures before
    changing startup order:

    - Seed a corrupt trace beside a valid one. Quarantine only the bad entry and verify that
      recording continues without losing the good history.
    - Replace a shared credential fixture by atomic rename during synchronization. Prove that
      the newer local copy survives.
    - Trace a cold launch through `prepare_fresh_skills` and `refresh_jail_briefings`. Remove
      repeated skill preparation only if both produce the same files. Measure
      `launch.probe_store_prune` separately before moving it off the startup path.
    - Reproduce capture unpacking across two ext4 mounts. Check whether staging on the
      destination avoids the extra copy without changing the installed tree.
    - Launch a sealed build fixture and check that it neither prepares interactive image paste
      nor advertises it. Confirm ordinary interactive launches still offer it.

26. **Gate and `test-fast` performance.** Count repeated `cmd/yolo` builds in
    `internal/callbroker` and the short integration suite before sharing compiled binaries.
    Keep mutable fixtures private. Reproduce `TestRunPhase1AndPreLockSpansWithoutDuplicates`
    under the race detector in `internal/cli/run` and distinguish CPU starvation from a blocked wait.
    Use the [verification comparison](BACKLOG.md#verification-cost) to decide which work can
    be skipped. Keep the full landing checks until an alternative proves equivalent coverage.

27. **Suggest `https://` or `ssh://` rewrite when `yolo pack add --git` rejects SCP `git@` URLs**: print a concrete Happy Path rewrite suggestion (or accept SCP syntax safely) instead of stopping on the bare URL-scheme error. First stop: locate the URL validator in `internal/cli` / `internal/packsrc` and emit the rewritten `https://` / `ssh://` suggestion.

28. **Briefing diet: trim repo root `AGENTS.md`**: shrink `/workspace/AGENTS.md` (currently 44,581 B / 519 lines, loaded into every worker turn and `tillr` lane) using `managing-briefings` discipline by moving subsystem-specific traps and reference tables into on-demand `docs/` files while keeping always-needed invariants and pointers compact. First stop: audit `/workspace/AGENTS.md` sections by turn-frequency and split out cold subsystem details.

29. [GitHub broker: clear stderr when interactive approval succeeds (`GBA-D1`–`GBA-D3`)](../design/github-broker-approval-stderr.md#5-decision-ledger): `DECIDED` (zero open questions; designer decisions, reversible by the owner); ready to build from [the companion plan](../design/github-broker-approval-stderr-plan.md): defer `assessment.message` in `windowWithScope` to non-running returns, emit a one-line `stderr` confirmation on approved exit-0 completion, and keep all non-approved refusal/timeout UX and exit codes unchanged.

30. [GitHub broker read-only view for uncreated or public repositories (`GPR-D1`–`GPR-D3`)](../design/github-broker-public-repo-view.md) —
    keep host GitHub credentials strictly inside the approved repository scope, document the boundary and
    unauthenticated `https://api.github.com/repos/<owner>/<repo>` public-check path in `yolo-gh`, and settle
    whether `github-broker` stays strictly scope-fenced with clearer refusal guidance or adds a
    credential-free anonymous REST fallback; waits on owner ruling for
    [OQ-GPR1](../design/github-broker-public-repo-view.md#OQ-GPR1) before expanding
    [the companion plan seed](../design/github-broker-public-repo-view-plan.md).

31. [Isolating inactive mise shims from jail PATH](../design/mise-shim-isolation.md) (`item-request-9618fbd938`): stop exposing inactive sibling-workspace `mise` shims such as `/mise/shims/ffmpeg` on `PATH` so `command -v` and runtime probes never resolve to broken shims (revising [`OQ-DM3`](../reference/macos-user-suite-on-a-developer-mac.md#OQ-DM3) / [`OQ-PD27`](../reference/program-delivery/rulings.md#OQ-PD27) per [`OQ-MS1`](../design/mise-shim-isolation.md#OQ-MS1) and [`OQ-MS2`](../design/mise-shim-isolation.md#OQ-MS2)).

32. [Overlap independent host launch phases in a concurrent startup DAG (`DAG-D1`–`DAG-D7`)](../design/concurrent-startup-dag.md) — `DECIDED` (designer decisions from 2026-12-11, reversible by the owner): replace serial host launch preparation and ad-hoc goroutines (`imageprewarm.go`, inline `miseDone`) in `internal/cli/run` with a declarative concurrent DAG overlapping pre-staging probes/pack refreshes (Region A) and fresh-launch fork builds, jail-prefix resolution, image loading, and mise-store resolution (Region B) while preserving refusal precedence, deterministic output order, `InterruptScope` Ctrl-C cancellation, lock hierarchy, and `host-perf.log` spans. Ready to build the three queue hand-off items in [§7 Queue hand-off](../design/concurrent-startup-dag.md#7-queue-hand-off).

33. [Unserializing concurrent fork preparation checks within a launch (`FCC-D1`–`FCC-D5`)](../design/fork-check-concurrency.md#5-decision-ledger) — build [the companion plan](../design/fork-check-concurrency-plan.md) (`t1`–`t3`): launch-scoped `CheckCoalescer`, repo-keyed `patchBranchFetches`, single-mirror fetch decoupling in `findCandidates`/`resolvePatchBranch`, and `buildPool`/`advancePool` wiring with event-driven concurrency and call-count tests, while preserving every fresh-launch upstream probe ([`LPC-D6`](../reference/local-pack-clones.md#LPC-D6)) and lock order ([`PF-D17`](../reference/patched-forks.md#66-locks-and-their-order)). `fork-check-concurrency.md` is `DECIDED` (`FCC-D1`–`FCC-D5` are designer decisions reversible by the owner).

34. [Broker selection resilience (`BSR-D1`–`BSR-D5`)](../design/broker-selection-resilience.md#4-decision-ledger) — prevent transient unrelated-pack or config-edit blips from flipping shipped `git`/`github` brokers to `selection unknown`, surface the exact failing pack/config and error on `yolo approve`'s final line and in `yolo history`, skip unrelated unreadable present manifests with a loud note, and fall back to the in-memory last known-good pre-edit user config on live-broker hot-reload syntax errors ([build hand-off](../design/broker-selection-resilience-plan.md)). `broker-selection-resilience.md` is `DECIDED` ([`OQ-BSR1`](../design/broker-selection-resilience.md#OQ-BSR1) ruled by the owner, `BSR-D1`–`BSR-D5` settled as designer decisions reversible by the owner); Tasks `bsr1`–`bsr6` ready to build.

35. [JIT host launches and independent host-build GC](../design/jit-host-launches.md) — make `yolo host -- <cmd>` under `host_management = "own"` converge non-blocked surfaces inline, retire dropped-pack outputs directly, and decouple deselected `host_floor` reconciliation and old host-build GC from `yolo host apply --assert`.

36. [Automatic store maintenance (`GC-D1`–`GC-D4`)](../design/automatic-store-gc.md#decision-ledger) — build
    [the companion plan](../design/automatic-store-gc-plan.md) (`t2`–`t7`, preserving
    [the independent advice](../research/automatic-store-gc-advisory-20261028.md)) so new users never
    silently fill their disks.

37. [Seatbelt `MachPortRendezvousServer` grant for Playwright headless Chromium (`CMR-D1`–`CMR-D3`)](../design/seatbelt-chromium-mach-rendezvous.md#4-decision-ledger) —
    `DECIDED` (`CMR-D1`–`CMR-D3`, designer decisions from operator request, 2026-12-11,
    reversible by the owner): execute Task `t1` in
    [the companion build plan](../design/seatbelt-chromium-mach-rendezvous-plan.md) to emit a
    bounded `(allow mach-register mach-lookup ...)` rule for the three Chromium/Chrome
    `MachPortRendezvousServer.` `global-name-prefix` entries unconditionally in
    `internal/macosuser/seatbeltdeny.go` before `closingDenies`, pin both `DenyDefaultProfile` and
    `BuildRunPlanWithStages` in `internal/macosuser/seatbeltdeny_test.go`, and record `MMP-D38` and
    Mac witness `W-CH1` in [the macos-user plan](../design/macos-user-model-plan.md#mac-checks).

38. [Export Chromium executable path defaults in container jails (`CE-D1`–`CE-D4`)](../design/chromium-executable-env.md#4-decision-ledger) —
    `DECIDED` (`CE-D1`–`CE-D4`, designer decisions from consumer request, 2026-12-10,
    reversible by the owner): add container-only boot step `export_chromium_executable_env` in
    `internal/entrypoint` to probe `/run/yolo/packages/bin/chromium`, `/bin/chromium`, and
    `/usr/bin/chromium` and export `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH` and
    `PUPPETEER_EXECUTABLE_PATH` when unset, without overwriting user overrides or touching minimal
    images or non-container backends.

39. [Concise, grouped, and actionable skill name collision refusals](../reference/pack-system.md#grouped-skill-collision-refusals) ([`SCM-D1`](../reference/pack-system.md#SCM-D1)–[`SCM-D3`](../reference/pack-system.md#SCM-D3)) —
    built (`a6d8e0797`, `02aa54e0c`, `ec2644713`) and graduated into
    [`pack-system.md`](../reference/pack-system.md#grouped-skill-collision-refusals) (2026-12-12):
    group identical skill name collisions across agent skill directories into one refusal entry
    across launch, `yolo host apply`, and `yolo check`, replace hand-edit `bare = false` advice
    with concrete `yolo` CLI verbs (`NamespaceStep`, `yolo pack remove`), and show pack-relative
    paths for non-local packs instead of internal SHA cache paths (`SCM-D1`–`SCM-D3`, designer
    decisions from operator request, 2026-12-08, reversible by the owner).

40. [Parallel build progress UI — per-build sections, short names, and boot boilerplate filtering (`BUI-D1`–`BUI-D8`)](../design/parallel-build-progress-ui.md#4-decision-ledger) —
    `DECIDED` (designer decisions from 2026-12-10 grounded in owner UX feedback, reversible by the owner):
    execute Tasks `t1`–`t3` in [the companion build plan](../design/parallel-build-progress-ui-plan.md) to
    replace the shared interleaved tail and giant wrapped status line during parallel fork/program/extension
    builds with a fixed-order per-build `progress.Panel`, `Fork.ShortLabel()`, closed-vocabulary build
    reasons, `jailReady`-gated inner-jail boot boilerplate filtering, dynamic terminal-height tail budgeting
    (`tty.Height`) that expands as completed builds collapse to `✓`/`✗`/`!` summaries, additive `richtext`
    color honoring `NO_COLOR`, concise non-TTY heartbeats, and full preservation of trust/recipe disclosures
    and `.yolo/logs/build-*.log`.

41. [Immediate Ctrl-C cancellation of launch program/extension builds and wait loops](../reference/patched-forks.md#71-cancelling-a-launchs-builds) ([`BC-D1`](../reference/patched-forks.md#BC-D1)–[`BC-D6`](../reference/patched-forks.md#BC-D6)) —
    built (`6a9ded90b`, `baea7451c`, `899850893`, `05a0cacec`, `2435585d3`, `f99897f1f`) and
    graduated into [`patched-forks.md`](../reference/patched-forks.md#71-cancelling-a-launchs-builds)
    (2026-12-12): two-tier `InterruptScope` escalation so repeat Ctrl-C is never swallowed, exit
    `130` with a clear cancellation message when any required launch build is interrupted
    (preserving [`PF-D25`](../reference/patched-forks.md#PF-D25) when every interrupted key has a
    serving good build), context-aware cancellation across all `buildFork`/`buildPool` wait loops,
    clean sealed build-container teardown on child and parent sides, and signal-aware
    `yolo internal capture-run` context in `internal/capture` with event-driven regression tests
    (`BC-D1`–`BC-D6`, designer decisions, 2026-12-08, reversible by the owner).

42. [Empty per-side shadow mounts on repo migration (`PSM-D1`–`PSM-D3`)](../design/per-side-shadow-mounts.md) —
    document in-session `Device or resource busy` (`EBUSY`) on `rm -rf .venv` / `node_modules` inside running
    container jails (no runtime unmount) and settle whether default `.venv` and `node_modules` shadow mounts
    stay unconditional, gate on workspace manifests and non-empty directories at launch, or gain a config
    opt-out; waits on owner ruling for [OQ-PSM1](../design/per-side-shadow-mounts.md#OQ-PSM1) before expanding
    [the companion plan seed](../design/per-side-shadow-mounts-plan.md).

43. [Repository `.ignore` for `.tillr/` and `.yolo/`](../reference/open-source-hygiene.md#root-ignore-for-search-tools) ([`SIF-D1`](../reference/open-source-hygiene.md#SIF-D1)–[`SIF-D2`](../reference/open-source-hygiene.md#SIF-D2)) —
    built (`c5c2cc86b`) and graduated into
    [`open-source-hygiene.md`](../reference/open-source-hygiene.md#root-ignore-for-search-tools)
    (2026-12-12): root `.ignore` excluding `.tillr/` and `.yolo/` for `rg` and `fd` even under
    `--no-ignore-vcs`, `--hidden`/`-H`, or non-git trees, pinned by
    `TestRootSearchIgnoreExcludesTillrAndYolo` in `internal/entrypoint/rootsearchignore_test.go`
    with `scripts/completion-readers.json` updated (`SIF-D1`–`SIF-D2`, designer decisions from
    operator request, 2026-12-09, reversible by the owner).

44. [Explicit `dirty = false` / `dirty = true` local-pack uncommitted-files log line (`LPC-D20`)](../design/local-pack-uncommitted-log-line.md) — replace the hypothetical `ignored unless dirty = true` phrasing in `internal/packsrc/localcopy.go` with explicit current-state wording for both `dirty = false` and `dirty = true`, via [the companion build plan](../design/local-pack-uncommitted-log-line-plan.md).

45. [JIT pack resolution — eliminating every requirement for `yolo pack install` (`JPR-R1`, `JPR-D1`–`JPR-D7`)](../design/jit-pack-resolution.md) — eliminate every call site, broker refusal, and loophole-binary fetch gate that requires running `yolo pack install` (including local-clone commit resolution when a pin advances, hot-path broker isolation, and JIT loophole binary downloads) while keeping `yolo pack install` useful ad hoc; waits on owner ruling for [OQ-JPR1](../design/jit-pack-resolution.md#OQ-JPR1) (offline vs JIT fetch for diagnostic verbs when a remote pin is absent from disk) before expanding [the companion plan seed](../design/jit-pack-resolution-plan.md).

46. [Remove baked neovim, `VISUAL=nvim`, `vi`/`vim` aliases, and host nvim-config mount (`OQ-ED1`–`OQ-ED3`, `ED-D1`)](../design/baked-editor-preference.md#8-decision-ledger) —
    `DECIDED` ([`OQ-ED1`](../design/baked-editor-preference.md#OQ-ED1) Option A,
    [`OQ-ED2`](../design/baked-editor-preference.md#OQ-ED2) Option C,
    [`OQ-ED3`](../design/baked-editor-preference.md#OQ-ED3) Option B ruled 2026-12-08): execute
    Tasks `t1`–`t3` in [the companion build plan](../design/baked-editor-preference-plan.md) to drop
    `"neovim"` from `coreFloorNames` and `darwinpkg.ImageCoreNames`, unset `VISUAL` by default with
    a one-time launch disclosure when no editor is configured (`EDITOR=cat` stays), drop
    `alias vi`/`alias vim` from `.bashrc`, delete the host `~/.config/nvim` mount,
    `/ctx/host-nvim-config` mountpoint, and `nvim_config` boot step, and reconcile embedded texts,
    goldens, and reference docs.

47. [Scoped broker policy](../design/scoped-broker-policy.md) — finish final slice U12 in
   [the build hand-off](../design/scoped-broker-policy-plan.md): common conformance, remaining scope rows,
   inspection, integrations, and docs.

48. [GitHub write scopes](../design/github-write-scopes.md) — finish Tasks 3–7 in
   [the plan](../design/github-write-scopes-plan.md): cell resolution in the broker, request/allow verbs,
   timed grants, working-set verbs, and gate/launch disclosure.

49. [Pack brokers](../design/pack-brokers.md) — finish remaining slices in
   [the HTTP plan](../design/pack-brokers-http-plan.md) (working-set extraction, CircleCI CLI classifier
   surface, nested-jail CLI/HTTP fixture proofs), which provide the substrate for gating third-party tools.
   The bounded [service conformance kit and `yolo pack conformance`](../reference/service-conformance.md)
   are built and graduated to a reference; remaining exclusions (no second real non-AWS service, no HTTP-front
   end-to-end mediation proof, and native macOS / live AWS limits) stay documented there.

50. [The approval and broker foundation](../design/boundary-broker.md) —
   implement [`BB-D114`](../design/boundary-broker.md#BB-D114) (30-minute `WatchCallTimeout` for
   `gh run watch` and `gh pr checks --watch`, ready to build Task `t1` in
   [the companion plan](../design/boundary-broker-plan.md)), and close out remaining verification for
   [request history and privacy](../reference/request-history-and-privacy.md) (graduated to a reference,
   2026-12-03; real-host checks T1, T2, L4 and a headed-browser tab switch remain unverified),
   [access introspection](../design/access-introspection.md),
   [the opt-in Linux approval notifier](../reference/linux-approval-notifier.md) (graduated to a reference,
   2026-12-03; integrated native Linux recapture for
   [NG-D5](../design/approval-experience/native-notification-gallery.md#decision-ledger) and the
   [BB-D71](../design/boundary-broker.md#BB-D71) per-user singleton remain unbuilt), and
   [managed MCP sign-in](../reference/managed-mcp-sign-in.md) (graduated to a reference, 2026-12-03;
   [synthetic coverage](../reference/managed-mcp-sign-in-coverage.md); independent review and native/rootless/Mac/provider witnesses remain owed).
   [Workspace repository-scope widening (`WW-D1`–`WW-D32`)](../reference/workspace-widening.md) is built and graduated to a reference (2026-12-03).

51. [Confinement mode strategies — explicit boundaries and posture-change control](../design/confinement-mode-strategies.md) —
   define one conscious, documented strategy per setup (`podman-self`, `apple-container-self`, `seatbelt-self`,
   `seatbelt-yolo-account`, `yolo host`) with explicit non-goals and posture-change control so modes never
   drift organically.

52. [One home per workspace](../design/unified-workspace-home.md) — finish remaining slices and Mac witnesses
    in [the plan](../design/unified-workspace-home-plan.md) and
    [`jail-home.md`](../reference/jail-home.md#the-guest-joins-the-unified-workspace-home) so switching between
    container and macOS non-VM setups keeps sessions intact.

53. [Anti-slop Layer 1 — surface UX, prose, and launch logging](../design/anti-slop-and-test-overhaul.md) —
    tighten 2-minute Mac and Linux onboarding, cut verbose unconsidered launch/boot logging, and eliminate
    weird or over-clever prose.

54. [Direct user-level scoped TOML pack imports](../design/toml-scoped-pack-imports-plan.md) — cherry-pick
    skills and tools from a shared team pack without wrapper packs, per
    [the behavioral design](../design/toml-scoped-pack-imports.md) and
    [implemented reference](../reference/toml-scoped-pack-imports/README.md).

55. [Workspace MCP files (`WM-D1`)](../design/workspace-mcp-sources.md#decision-ledger) and
    [workspace-selected shipped packs (`WP-D1`–`WP-D5`)](../reference/workspace-packs.md#decision-ledger) —
    make repo `.mcp.json` and workspace packs work smoothly out of the box (keeping
    [workspace Git skill imports](../reference/workspace-git-skills/README.md) separate), pairing team-pack
    defaults with `v0.22` brokered approval gates for external tools.
    `workspace-mcp-sources.md` is `DECIDED` ([WM-D1](../design/workspace-mcp-sources.md#WM-D1), designer
    decision settling [OQ-WM1](../design/workspace-mcp-sources.md#OQ-WM1), reversible by the owner): each
    agent's vendor merge order stands and yolo discloses collisions between canonical `mcp_servers` and a
    selected pack's declared `workspace_mcp_sources` on the launch stream; ready to build across
    `internal/packdecl`, `internal/packload`, `internal/cli/run`, and `packs/{claude,copilot,pi}/pack.toml`,
    then fold into [`../reference/mcp-configuration.md`](../reference/mcp-configuration.md).

56. [Wire-bridge gateway and org model lists](../design/wire-bridge-gateway.md) — polish non-Claude models in
    Claude Code alongside [model lists and pickers](../design/model-lists-and-pickers.md).

57. [Zero-restart live operation audit (`ZRL-D1`–`ZRL-D8`)](../design/zero-restart-live-operation.md) —
    audit every broker, config change, permission or grant update, and mount/loophole lifecycle across
    `yolo-jail` (building on [`live-config-apply.md`](../reference/live-config-apply.md) and
    [`boundary-broker.md`](../design/boundary-broker.md)) so enabling a broker, updating permissions or
    config, or exposing new resources works live in-session without restarting the jail, including starting
    host brokers on demand and honest per-setup capability reporting; waits on owner rulings for
    [OQ-ZRL1](../design/zero-restart-live-operation.md#OQ-ZRL1) (pre-wired loopback doorway and on-demand
    host brokers), [OQ-ZRL2](../design/zero-restart-live-operation.md#OQ-ZRL2) (in-jail live-apply
    doorbell request), and [OQ-ZRL3](../design/zero-restart-live-operation.md#OQ-ZRL3) (full pack-tree swap
    boundary) before expanding [the companion plan seed](../design/zero-restart-live-operation-plan.md).

58. [Shared `/home/agent/.cache` across separate container PID namespaces (`CPN-D1`–`CPN-D3`)](../design/cache-pid-namespace.md) —
    document the cross-PID-namespace `kill -0 <pid>` lock/temp cleanup hazard in the in-jail persistence
    briefing and reference/user docs (needed even under workspace isolation because `hostcas` and
    `cache_relocations` still span PID namespaces), and settle whether Podman jails isolate
    `/home/agent/.cache` per workspace via [`cache-isolation.md`](../design/cache-isolation.md), keep it
    shared with documented conventions only, or isolate per launch; waits on owner ruling for
    [OQ-CPN1](../design/cache-pid-namespace.md#OQ-CPN1) before expanding
    [the companion plan seed](../design/cache-pid-namespace-plan.md).

59. **Deliver pack files and docs from a Git repository or branch at render time** (`item-idea-0b72990fca`): extend pack rendering so a pack can fetch and render files or docs from a Git repo/branch at host launch/render time without committing stale derived snapshots into pack directories. First stop: design the manifest surface and host fetch/render lifecycle alongside direct Git-branch program builds.

60. [Per-program opt-out from `host_wrappers`](../reference/host-agent-environment.md#explicit-opt-out-manifest-default-and-user-scope-map) ([`OQ-HW1`](../reference/host-agent-environment.md#OQ-HW1)–[`OQ-HW3`](../reference/host-agent-environment.md#OQ-HW3)) —
    built (`d777d4721`) under owner direction and graduated into
    [`host-agent-environment.md`](../reference/host-agent-environment.md#explicit-opt-out-manifest-default-and-user-scope-map)
    (2026-12-12): `host_wrapper = false` on `[[program]]` / `kind: "program"` and user-scope
    boolean-or-map `host_wrappers` (`config.HostWrappersAllows`, pack name → binary name →
    manifest default → `"*"`).

61. [Untruncated command lines and JSON output for `yolo-ps`](../reference/loophole-protocol.md#the-host-processes-client-and-daemon) ([`YP-D1`](../reference/loophole-protocol.md#YP-D1)–[`YP-D4`](../reference/loophole-protocol.md#YP-D4)) —
    built (`d801e3b73`, `e0d047ec0`) and graduated into
    [`loophole-protocol.md`](../reference/loophole-protocol.md#the-host-processes-client-and-daemon)
    (2026-12-11): `--format <table|json>` and `--wide` / `-w` in `cmd/yolo-ps`, optional
    `format`/`wide` keys on the v1 frame-protocol request in `internal/hostprocesses`, `-ww` +
    `args`-last wide tables, and `settings.fields`-narrowed JSON via bounded multi-query `ps`
    collection across GNU procps and BSD `ps` while preserving default output and BSD forged-row
    protection.

62. [Support `--local` on every config-writing `yolo request` form (`RL-D1`–`RL-D3`)](../design/request-local-target.md#decision-ledger) —
    `DECIDED` (`RL-D1`–`RL-D3`, designer decisions, 2026-12-11, reversible by the owner): execute
    Task `t1` in [the companion build plan](../design/request-local-target-plan.md) to honor
    `--local` via `config.EditTargetLocal` across unqualified broker capabilities, grant-declaring
    loophole packs, and named-repository non-cell broker capabilities, keep `--ask` restricted to
    GitHub write cells, refuse `--local` and `--ask` on `yolo request github working-set`, and
    update `requestUsage`, `docs/reference/config/editing.md`, and `internal/cli` unit tests.

63. [Fast affected-packages Go test gate (`go-affected`, `GAT-D1`–`GAT-D4`)](../design/go-affected-test.md#4-decision-ledger) —
    `DECIDED` (`GAT-D1`–`GAT-D4`, designer decisions from operator request, 2026-12-11, reversible by
    the owner): execute Tasks `t1`–`t2` in
    [the companion build plan](../design/go-affected-test-plan.md) to implement
    `scripts/go-affected-test.py` (computing changed Go/package-owned files and in-module reverse
    dependencies via `go list -json` over `go_packages.package_patterns()`, skipping fast on non-Go
    diffs, and running `go test -short` under `scripts/tmp-leak-gate.py`), add unit tests in
    `scripts/test-go-affected-test.py` wired into `Justfile`'s `lint-ci` recipe, and register the
    fast-tier change-scoped gate check in `tools/gate/checks/go-affected.json`.

64. [Share Go build cache across worktrees in `go-build` with `-trimpath`](../reference/test-suite-speed.md#fast-tier-go-build-gate-check--trimpath) ([`GBT-D1`](../reference/test-suite-speed.md#GBT-D1)–[`GBT-D2`](../reference/test-suite-speed.md#GBT-D2)) —
    built (`796665556`) and graduated into
    [`test-suite-speed.md`](../reference/test-suite-speed.md#fast-tier-go-build-gate-check--trimpath)
    (2026-12-12): `tools/gate/checks/go-build.json` runs `["go", "build", "-trimpath", "./cmd/..."]`
    so isolated `slot-*` worktrees share `GOCACHE` (matching `test-fast` and
    `scripts/go-affected-test.py` while leaving `just lint` without `-trimpath`), pinned by
    `scripts/test-go-build-check.py` in `Justfile`'s `lint-ci` recipe.

65. **v0.22 request rulings (Req #34 and Req #25)** —
   settled, built, and graduated into their owning references (2026-12-04): diverged `patch/<name>`
   patch-equivalence fallback witness beside `wasRemoteTip` under `PF-D99`
   ([`OQ-R34`](../reference/patched-forks.md#OQ-R34), landed in `f997dc71d`/`571da496f` and folded into
   [`patched-forks.md`](../reference/patched-forks.md#PF-D99)), and convergent pack `files` retirement
   closed as already implemented across host (`26f4706b8`), container (`8c85066b2`), and macOS-user notches
   ([`OQ-R25`](../reference/pack-system.md#OQ-R25), folded into
   [`pack-system.md`](../reference/pack-system.md#host-files-converge)).

66. [TCB fuzzing — property-based testing of untrusted inputs and security classifiers (`FZ-D1`–`FZ-D3`)](../reference/tcb-fuzzing.md) —
   built and graduated to a reference (2026-12-04): all Phase 1 and Phase 2 `testing.F` harnesses across
   brokers, confinement/shell quoting, untrusted TOML/pack/loophole parsers, loopback HTTP/wire-bridge/approval
   parsers, and platform confinement (`cgd`, `macosuser`) carry checked-in `testdata/fuzz/` corpora replayed by
   `just test-fast`, with `scripts/run-fuzz.py`, `just fuzz`, and `.github/workflows/fuzz-nightly.yml` in the
   tree and leak-free; watching `fuzz-nightly.yml` run in CI once remains [unverified](../reference/tcb-fuzzing.md#unverified).

67. [Slots and contributions (`OQ-D1`–`OQ-D5`, `SC-D1`–`SC-D7`)](../reference/pack-system.md#slots-and-contributions) —
   built and graduated into [the pack-system reference](../reference/pack-system.md#slots-and-contributions)
   (2026-12-03): pack-scope `agent`, `[[exposes]]` slots, `to` addressing, shipped agent pack migrations,
   `yolo pack migrate`, and skew tests are in the tree. Unblocks
   [the pi extension-tree rework](../design/pi-pack-extensions.md) (Slice 4 derive source) and
   [pack files for agent state](../reference/pack-system.md#foreign-parent-delivery) (graduated into
   the pack-system reference; one manual `agy` `/agents` check left).
   The grouped `pack.toml` manifest format, manifest-less directories (`home/`, `overlays/`), and
   `yolo pack migrate` are graduated into [the pack-system reference](../reference/pack-system.md#grouped-pack-toml).

68. [Per-session profiles (`SP-D1`–`SP-D41`, `SP-R1`, `OQ-SP1`–`OQ-SP6`)](../reference/per-session-profiles.md#decision-ledger) —
   built and graduated to a reference (2026-12-03): entry snapshots, per-session homes, capture,
   host `own` boundary, `YOLO_SESSION_HOMES` bindings, model-menu session-home resolution, nested
   `.yolo-sessions` state-root layout (`SP-D40`), and `pi`, `omp`, and `codex` declarations are in
   the tree; `claude`, `copilot`, and `opencode` wait on their
   [per-agent unlocks](../reference/per-session-profiles.md#undeclared-agents-and-limits).

69. [How a yolo message reads (`MSG-D1`–`MSG-D5`)](../reference/plain-language-principle.md#message-shape) —
    applied rules `S1`–`S13` from [`plain-language-principle.md`](../reference/plain-language-principle.md)
    across all six partitions of [the message audit](../research/message-rewrites/README.md)
    (graduated 2026-12-08; wrong-today fixes and `S1`–`S13` sweep commits recorded in
    [`plain-language-principle.md`](../reference/plain-language-principle.md#sweep-record)),
    alongside [a local startup-message gallery](../design/startup-message-gallery.md#the-architecture-in-one-picture) and
    [CLI visual polish](../reference/cli-color.md#per-command-styling) (graduated 2026-12-09 into
    [`cli-color.md`](../reference/cli-color.md); all items built, including
    [`OQ-VP1`](../reference/cli-color.md#OQ-VP1) in `669630fb3`).

70. [Generic HTTP/SSE auth-proxy loophole](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack) ([`OQ-HP1`](../reference/loophole-system.md#oq-hp1)–[`OQ-HP4`](../reference/loophole-system.md#oq-hp4)) — built and graduated into [`loophole-system.md`](../reference/loophole-system.md#custom-host-daemons-and-declarative-httpsse-auth-proxies) and [`loophole-protocol.md`](../reference/loophole-protocol.md#the-publishes--socket-lifecycle-and-settings-contract) (2026-12-07): declarative `[http_proxy]` loophole daemon (`internal/httpauthproxy/`), user-scope `[allow.<pack>]` URL/fenced-token/ceiling enforcement, SSE streaming + disconnect cancellation, non-suppressible launch disclosure, and custom host-daemon contract docs in `yolo config-ref` and `docs/reference/`.

71. [Brokered GitHub Copilot auth via `wire-bridge`](../reference/agent-credentials.md#the-github-copilot-credential-service) ([`CWB-D1`](../reference/agent-credentials.md#CWB-D1)–[`CWB-D6`](../reference/agent-credentials.md#CWB-D6)) — built and graduated into [`agent-credentials.md`](../reference/agent-credentials.md#the-github-copilot-credential-service), [`wire-bridge.md`](../reference/wire-bridge.md#the-github-copilot-provider-route-providergithub-copilotsubpath), and [`providers.md`](../reference/providers.md) (2026-12-07): host-only `copilot-auth-broker` loophole daemon (`internal/copilotauth/`), `yolo copilot-auth <login|import|status|logout>`, provider-scoped `/provider/github-copilot/<subpath>` route in `wire-bridge`, and env-driven `yolo-copilot-auth.js` extension in `packs/pi` across jails, `macos-user`, and `yolo host -- pi`.

72. [Release CI via SHA-scoped `workflow_dispatch`](../reference/release-process.md#sha-scoped-ci-dispatch) ([`RCI-D1`](../reference/release-process.md#RCI-D1)–[`RCI-D5`](../reference/release-process.md#RCI-D5)) — built (`d947b200a`, `880193bc1`, `584c51418`, `ec772fd3d`) and graduated into [`release-process.md`](../reference/release-process.md#sha-scoped-ci-dispatch) (2026-12-11): SHA-scoped `workflow_dispatch` (`CI-release-${{ inputs.sha }}`, `cancel-in-progress: false`) in `.github/workflows/ci.yml` while keeping `CI-${{ github.ref }}` burst cancellation for ordinary `push`/`pull_request` runs, dual-event matching and at-most-once dispatch in `tools/release-gate/`, and `RELEASE_DISPATCH_CI=1` wiring in `release-request.yml` / `tools/release-wiring/preflight.sh`.

73. **Pilot headless, event-driven roadmap-sync mode with `tillr`**: co-design and pilot a generic, zero-polling background roadmap-sync runner (inbound external-ticket events -> `docs/plans/roadmap.md` triage/sync + `vantage-check` + `origin/main` push; outbound `git.push` events -> `git pull --ff-only origin main` + commit-to-item reconciliation), running alongside `tillr-drain`/`tillr-view` without a foreground whale session. First stop: align with `tillr` on the `git.push` event source and serialized `docs/plans/roadmap.md` rebase/push contract.

    Keep the pilot independent of [agent event watchers](../design/agent-event-watchers.md):
    their delivery and opt-in decisions must not block a headless check.

74. **`macos-user` warm-relaunch budget (`home-overlay` copy elimination, lock-before-prep, and background fork rebuilds)**: drive warm `seatbelt-self` relaunches down from ~88 s by eliminating the per-launch `home-overlay` build/stage/install triple copy (digest-keyed reuse), acquiring the workspace launch lock before spending ~22 s on redundant preparation when a second launch collides, and delivering the last-good fork/extension build immediately while rebuilding updates in the background.

75. **Portable mounted-file paths in `[env.set]` across Podman and Seatbelt**: expand `$YOLO_CONTEXT_DIR` (or a setup-neutral context-mount variable) in `[env.set]` values so env vars referencing mounted host files work portably on both Linux Podman (`/ctx/...`) and macOS Seatbelt (where `/ctx` does not exist).

76. [Choose where config migration keeps backups](../design/config-migration-backup-location.md).
    Settle recovery and ownership before moving `.pre-migrate` files out of the repository root.

77. **`git-broker` pack-store push resilience**: handle pushes when the pack store does not yet hold the remote commit (fetch/refresh or return a concrete recovery step instead of failing with `'not checked out in the pack store'`).

78. **Surface running fork/capture commit and build status inside the jail**: expose the active fork/capture revision and any skipped or failed background build status in the jail environment/diagnostics so agents can tell which build they are running.

79. **Update stale `yolo config diff`/`reset` hints to `yolo surface` and auto-prune redundant captures**: replace remaining `yolo config diff`/`reset` advice strings with `yolo surface` and automatically prune superseded redundant capture entries.

80. **Broker-backed inference tokens for host daemons (`--credentials-only`)**: extend [OpenAI daemon access](../reference/openai-daemon-access.md) to Claude and Copilot so daemons can obtain short-lived access tokens without reading credential files.

## v0.23: Security audit, test overhaul, and anti-slop Layer 2

Pre-HN hardening: audit and red-team the named Trusted Computing Base, land Phase 2 fuzzing and supply-chain
checks, overhaul the test suite, prune bloated critical-layer code, and publish concrete development operating
principles plus a plain-English Security Policy and Threat Model in `userguide/`.

21. [Pre-HN security audit, named TCB, and operating principles (`SA-D1`–`SA-D4`)](../reference/security-audit-and-operating-principles.md) —
    built and graduated to a reference (2026-12-07; audit ledger in
    [`security-audit-v025.md`](../reference/security-audit-v025.md)): ten-part TCB in `.github/CODEOWNERS`
    with `TCB-Audit:` CI guard (`SA-D1`), TCB fuzzers unified with [`tcb-fuzzing.md`](../reference/tcb-fuzzing.md)
    (`SA-D2`), live-jail adversarial breakout suites on Linux and macOS (`SA-D3`), SHA-pinned Actions and
    `govulncheck` CI gate (`SA-D4`), operating principles in `AGENTS.md`, and
    `userguide/guides/security-and-threat-model.md` + `SECURITY.md`.
    The 27-path inbound trust inventory is graduated into [the trust-paths reference](../reference/trust-paths.md).

22. [Anti-slop Layer 2 and test suite overhaul](../design/anti-slop-and-test-overhaul.md) — prune dead or
    over-abstracted critical-layer code, remove redundant or prose-pinning unit tests, speed up integration
    shards via [test suite speed (`TS-D1`–`TS-D3`, graduated to a reference 2026-12-07)](../reference/test-suite-speed.md#decision-ledger)
    ([`TS-D2`](../reference/test-suite-speed.md#TS-D2) keeps darwin lint in `just check-ci`;
    [`TS-D3`](../reference/test-suite-speed.md#TS-D3) built `just test-integration-sharded` reusing
    `scripts/nightly-shard.py`, reversible by the owner), and resolve
    [landing-gate flakes](BACKLOG.md#landing-gate-flakes-2026-11-12).

23. [Open-source hygiene (`OS-D1`–`OS-D4`)](../reference/open-source-hygiene.md) — built and graduated to a
    reference (2026-12-03): `docs/research/` swept (`OS-D1`), `.gitignore` tidied (`OS-D2`), `last-release`
    omission recorded (`OS-D3`), and `internal/hostmigrate` kept until `v1.0.0` (`OS-D4`).

## v0.24: SandVault plugin and HN launch

Ship modular sandbox and toolbox interop with a working SandVault plugin, and complete a final Layer 3 public
editorial pass over the repository README, `userguide/`, `--help`, and first-run demos before posting to HN.

24. [Composable sandbox interface](../design/composable-sandbox-interface.md) — define and ship the thin
    runtime seams so yolo and SandVault compose cleanly rather than replacing each other, paired with
    [yolo as a toolbox](../design/yolo-as-a-toolbox.md) and a working SandVault plugin. Seam 1's
    Linux-testable steps S1.1–S1.2 are built
    ([the plan](../design/composable-sandbox-interface-plan.md)); S1.3–S1.5 wait on the Mac P0 witnesses.

25. [Anti-slop Layer 3 — public face and HN readiness](../design/anti-slop-and-test-overhaul.md) — final
    human-grade editorial pass over the repository README, `userguide/`, CLI `--help`, and first-run Mac and Linux
    demos before posting to HN.

## Parked, deferred, and opportunistic

Work below is explicitly downranked behind `v0.22`–`v0.24`, already built pending verification or graduation,
or opportunistic filler when higher-milestone lanes are idle.

26. [Coming from SandVault or Agent Safehouse (`NB-D1`–`NB-D23`)](../reference/sandvault-safehouse-compat.md#decision-ledger) —
    built and graduated (`yolo try`, `yolo import`, `.imported.toml`, container integration tests, and user guide);
    runtime sandbox delegation continues on the modular SandVault plugin route in `v0.24`.

27. [Host render target](../reference/host-render-target.md) — built and graduated (`9.2` and `9.6`
    settled as designer decisions, reversible by the owner).

28. [Internal pack-authoring schema cleanups](../design/pack-conventions.md) — low near-term user pull:
    [pack buildable programs](../design/pack-buildable-programs.md) and
    [host-notch services (`HS-D35`, graduated)](../reference/host-notch-services.md).
    ([Provisioner sets](../reference/provisioner-sets.md) is graduated.)

29. [Git sourced skills and AWS verification](git-skills-aws-verification.md#separate-measurements-and-nonblocking-review-notes) —
    N7 ran on Linux; Mac witnesses W-GSS1–3 remain.

30. [Host `yolo check` warnings for old `pi` and leftover `mcp-adapter.json` (`MC-D1`)](../reference/mcp-configuration.md#MC-D1) —
    built and graduated (pinned by unit tests; live LSP, Chrome DevTools, and AgentCore gateway checks remain in the live-agent and cloud-account checks below).

31. [Enable profile-served daemons on attach (`AD-D7`)](../design/attach-daemon-activation.md#decision-ledger) —
    settled for additive container daemon activation without ending sibling sessions.

32. [VM-local side disks for per-side paths (`VL-D1`–`VL-D12`)](../design/vm-local-volumes.md#decision-ledger) —
    gated on the `container` 1.5.0 probe before completing
    [vm-local-volumes-plan.md](../design/vm-local-volumes-plan.md).

33. [Private-tap programs (`PT-D1`–`PT-D17`)](../reference/private-tap-programs.md#why-its-this-way) —
    built and graduated; native Mac `brew fetch`, macOS delivery, and real private-tap checks remain in item 72.

34. [Bedrock credential model allowlist (`MA-D1`–`MA-D15`)](../reference/model-allowlist.md#why-its-this-way) —
    built and graduated; live AWS measurements remain.

35. [Provider reachability and model display names](../reference/providers.md#the-built-in-provider-reachability-and-model-name-rulings) —
    built and graduated; live picker verification remains.

36. [Diagnostics past the boundary (`DB-D1`–`DB-D6`)](../reference/diagnostics-past-the-boundary.md#decision-ledger) —
    built and graduated; live container and `macos-user` runs remain unmeasured.

37. [What just happened in this jail (`JH-D1`–`JH-D21`)](../reference/jail-history.md#why-its-this-way) —
    built and graduated; live multi-launch observation remains.

38. [Agent directory map (`AM-D1`–`AM-D30`)](../reference/agent-directory-map.md#follow-on-rollout) —
    `directory` kind, evaluator, all five CLI call sites, and pi's measured map are built and graduated
    (superseding [pack-declared-file-diagnostics.md](../design/pack-declared-file-diagnostics.md) per
    [AM-D28](../reference/agent-directory-map.md#AM-D28)); follow-on maps for `opencode`, `claude`,
    `codex`, `copilot`, `agy`, and `omp` plus `internal/prune/agentlogs.go` retirement remain.

39. [Claude Code's hooks modules and mods management](../research/claude-code-extensions-footer.md#decision-ledger) —
    steps 1–2 built for footer (`CM-D1`–`CM-D3`) and steps 1–3 for
    [Claude Code mods (`MOD-D1`–`MOD-D3`)](../research/claude-code-mods-management.md#5-decision-ledger).

40. [One login per machine (`ULS-D1`–`ULS-D3`)](../reference/agent-credentials.md#managed-host-credential-views-host_shared_credentials) —
    built and graduated; live login/refresh turns remain unmeasured.

41. **Named execution environments (virtualenvs) and generated shims**: declare reusable named environments (`[envs.<name>]` with packs, tools, and scopes) in user config and generate host/jail shims for them.

42. **macOS `seatbelt-self` `ps %mem`/`rss` entitlement investigation**: explore whether a safe entitlement or host-side read-only view can restore per-process `%mem`/`rss` visibility under `seatbelt-self` for in-jail memory monitoring.

41. [Image paste (`PA-D1`–`PA-D16`)](../reference/image-paste.md#decision-ledger) (built and graduated;
    macOS and real-terminal measurements M1–M6 remain in item 73) and herdr integrations —
    [herdr image paste (`HIP-D1`)](../research/herdr-image-paste.md#4-decision-ledger)
    ([guide](../../userguide/guides/image-paste.md)),
    [herdr integration (`OQ-HR1`, `HR-D1`–`HR-D13`)](../reference/herdr-integration.md#decision-ledger)
    (built and graduated; real-host, rootless Podman, and macOS measurements remain),
    [herdr per-agent integration (`HAI-D1`–`HAI-D12`)](../reference/herdr-agent-integration.md#decision-ledger)
    (built across all seven agents and graduated; real-herdr pane and Mac measurements remain),
    and [approvals in herdr (`HA-D1`–`HA-D20`)](../reference/herdr-approvals.md#decision-ledger)
    (built and graduated; live remote-herdr check remains).

42. [Environment-manager user stories (`US-D1`–`US-D10`)](../reference/what-yolo-is.md#why-its-this-way) —
    built and graduated into [`what-yolo-is.md`](../reference/what-yolo-is.md); live host/jail
    launches remain unmeasured.

43. [Shared jail tool store relocation (`STR-D1`–`STR-D6`)](../reference/shared-tool-store-relocation.md#decision-ledger) —
    built and graduated; real Linux rootless-Podman host (or CI) run of
    `integration/misestore_test.go` remains unmeasured.

44. [Storage tiers (`BS-D1`–`BS-D18`)](../design/storage-tiers.md#decision-ledger) —
    complete [the companion plan sketch](../design/storage-tiers-plan.md) after higher-priority milestones.

45. [Cache isolation (`CI-D1`–`CI-D10`)](../design/cache-isolation.md#9-decision-ledger) —
    complete [`cache-isolation-plan.md`](../design/cache-isolation-plan.md) after `v0.22` store GC.

47. [Claude credential-view retirement test hardening](../reference/claude-oauth-interposition.md#retiring-a-workspace-view-when-a-launch-selects-off) —
    graduated from `claude-view-retirement-plan.md` (built and measured natively under
    [OQ-MT9](../reference/macos-native-tls.md#OQ-MT9)). Two review-backlog unit tests remain:
    separate production-caller cases for switch-off with the broker selected vs. switch-on with
    the broker deselected, and a live non-logged-out selected-view post-retirement publication
    case.

45. [Agent-bundled third-party connector filtering](../design/agent-bundled-connector-filtering.md) —
    lower-priority follow-up to default-off or finely filter external service connectors (such as
    claude.ai connectors) that piggyback on provider inference auth; waiting on owner rulings
    [OQ-CF1](../design/agent-bundled-connector-filtering.md#OQ-CF1)–[OQ-CF3](../design/agent-bundled-connector-filtering.md#OQ-CF3).

## Waiting on an owner ruling

Each entry names the open questions that hold it, ordered by priority: live defects first, active `v0.22`
builds second, cross-cutting architecture and wording third, and low-urgency backlog last.

48. **Live host defect (2026-11-26, ruled 2026-12-07):** [resource groups' binding `io.max` cap on the agent child](../design/resource-groups.md#OQ-RG5)
    stalled Btrfs commits across the owner's host; ruled Option B (`io.weight` under `io.cost.qos`, coordinated with the host administrator, not yet built).

49. **Launch defect measured 2026-10-19 (ruled 2026-12-07):** a `Ctrl-C` during provisioning is reported as an
    unwritable log ([OQ-PLW1](../design/provisioning-interrupt.md#OQ-PLW1), ruled Option B, not yet built).
    (Symlinked workspace bind sources, [OQ-SWB1](../reference/jail-home.md#OQ-SWB1), are built and graduated; their
    live Mac Podman VM launch check is in item 55.)

50. **Rulings holding a defect's fix:** [whose OpenAI login host pi uses](../design/pi-host-openai-auth.md#OQ-3), since its first
    refresh replaces yours. ([`--no-daemon` for in-jail `codex`](../research/codex-background-service.md#OQ-CDX3) is ruled Option B, 2026-12-07, not yet built.)

51. **Active `v0.22` builds waiting on rulings:**
    [the boundary broker's write kinds for every workspace](../design/boundary-broker.md#OQ-BB23);
    [OQ-KH1](../design/claude-keychain-at-host.md#OQ-KH1) and [OQ-KH2](../design/claude-keychain-at-host.md#OQ-KH2) for
    Claude's MCP sign-ins in macOS Keychain at `yolo host` (its Mac checks size the second);
    [host floor update cadence](../design/host-floor-update-cadence.md#OQ-HF1)
    ([OQ-HF2](../design/host-floor-update-cadence.md#OQ-HF2)) carrying "once per start, no hourly throttle" to `yolo host`; and
    [the startup-message gallery's Stage 4 maintenance ratchet](../design/startup-message-gallery.md#OQ-SMG1).
    ([OQ-GW16](../design/github-write-scopes.md#OQ-GW16) is ruled; [OQ-VP1](../reference/cli-color.md#OQ-VP1) is built and graduated; [live config apply](../design/live-config-apply.md#OQ-LA7-question) is graduated.)

52. **Cross-cutting architecture and wording:**
    [Notch convergence](notch-convergence.md)'s `rmw` rule on [a table not declared in full](../reference/config-ownership.md#OQ-CO15),
    with [OQ-CO16](../reference/config-ownership.md#OQ-CO16);
    [computed briefings](../design/computed-briefings-plan.md) ([OQ-CBP1](../design/computed-briefings.md#OQ-CBP1)
    and [OQ-CBP2](../design/computed-briefings.md#OQ-CBP2));
    [the drafted rewordings of the macOS direction](../research/macos-backend-performance.md#OQ-MB2);
    and remaining reference calls:
    [whether a successful `yolo host apply --assert` names a next command](../reference/report-tiers.md#OQ-RO10),
    [where the workspace layer's links are ignored](../reference/agent-briefings.md#OQ-WS6),
    [the dry run's exit](../reference/report-tiers.md#OQ-RO8) (code sets 1 where the ruling says 0), and
    [macos-user's stale home-root file](../reference/macos-user-home-tiers.md#OQ-HT5).

53. **Low-urgency backlog rulings:**
    [closing E5 array-append pinning](BACKLOG.md#OQ-BK1),
    [the host-file permission asymmetry (E1 + E2)](BACKLOG.md#OQ-BK2) with
    [its host-side twin](pack-host-management-plan.md#open-questions) (graduated stub),
    [same-key `config-overlay` collision (OQ-CO)](BACKLOG.md#OQ-BK3),
    [the skills fan-out](BACKLOG.md#OQ-S4), and
    [stateful-surface comments](BACKLOG.md#OQ-E4).
    (Closed or non-blocking pointers: [the pack system's other calls](../reference/pack-system.md),
    [pack telemetry](../reference/pack-system.md#oq-acp4),
    [the pack-file conventions](../design/pack-conventions.md), and
    [the upstream mise issue](../design/jail-state-separation-design.md).)

## Waiting on a Mac, CI, a rootless host or an outside account

External hardware, runner, and real-account witnesses that cannot be run inside a nested Linux container.

54. One session at a Mac, with `sudo`'s password and the runner stopped, completes [the benchmark](../research/macos-backend-performance.md#8-results)
    — [auto-capture](../reference/program-delivery/rulings.md#decision-ledger), Podman Machine on applehv and
    [NFS from macOS's `nfsd`](../research/macos-vm-runtime-comparison.md#6-is-there-an-open-stack-with-faster-shared-folders)
    — first, as [the comparison's refresh](../reference/macos-no-vm-direction.md#when-to-refresh-this) waits on it. It
    also runs `yolo host -- claude` and `yolo host -- agy` for [the host floor's installer agents](../reference/host-agent-environment.md#HP-D2),
    and a macos-user launch with a dotted `packages` entry, the
    [unmeasured half of the attribute-path resolver](../reference/image-staging-vs-baking.md#what-a-packages-entry-names).

55. The owner's Mac and the Mac runner, for work whose code is in: [named setups](../reference/named-setups.md#unverified-on-macos)' W-SU3
    (`host-yolo-account`), plus the owner's call to flip the Mac default to `seatbelt-self` ([OQ-SU4](../reference/named-setups.md#OQ-SU4));
    [the account mode](../design/macos-user-model.md)'s remaining slices and witnesses (its shared `/tmp`, [W-TMP1](../design/macos-user-model-plan.md#W-TMP1), passed 2026-11-24); [the Seatbelt profile's disclosure on a
    real launch](../research/agent-safehouse.md); [the keychain witness
    W-KC5](../design/keychain-from-a-jail.md); [the remaining native TLS witness (OQ-MT6)](../reference/macos-native-tls.md#OQ-MT6)
    [verify Copilot 1.0.93+ HTTPS under run-as-you](../reference/copilot-native-networking.md#next-native-verification-not-run-here)
    without relaxing the keychain restriction. Keep [keychain session research](../research/macos-keychain-session.md)
    separate until the owner approves the Mac experiments; continue with
    [the provisioner's Mac confirmations](../reference/provisioner-sets.md#recorded-mac-measurements-m1m5-and-unmeasured-checks);
    [a pack's own tool built from its tree](../design/pack-buildable-programs.md), which fails under run-as-you mode;
    [JD-10's guest pack-tree cases](../reference/macos-user-provisioning.md#JD-10) a native run has not yet shown;
    [MCP sign-in sharing](../design/mcp-auth-sharing-plan.md)'s Mac witnesses (the owner checked Linux `yolo host`
    on 2026-11-13);
    [secret env scoping](../reference/providers.md#the-two-env-sets-public-and-private)'s macos-user rows;
    [every launch checks the latest / local pack clones](../reference/local-pack-clones.md#unverified-on-macos)'s Mac witnesses
    (all code slices 1–7 and Nov 27–Dec 1 follow-ups are built);
    [launcher updates once per jail start](../reference/launcher-update-per-jail-start.md#unverified-on-macos)'s
    Mac witnesses (graduated to reference; all code slices built);
    [pi extension store builds'](../reference/pi-extension-store-builds.md#unverified-and-outstanding) native Apple
    Container mount-inspect exemption ([OQ-XB2](../reference/pi-extension-store-builds.md#OQ-XB2)) and check-only
    scheduling;
    [Mac fork build `node_floor` parity (`FP-D26`)](../reference/forked-programs-as-packs.md#FP-D26)'s sealed-profile `mise` install (reversible by the owner);
    [symlinked workspace bind sources (`OQ-SWB1`)](../reference/jail-home.md#OQ-SWB1)'s live macOS Podman VM launch from a symlinked workspace such as `/tmp/project`; and
    [the patched fork's remaining verification](../reference/patched-forks.md#14-unbuilt-and-unmeasured), with the
    maintainer's test of the migration kit.

56. [Image build reuse](../reference/image-staging-vs-baking.md)'s native Apple Container warm-launch validation (its
    dispatch passed on 2026-11-13); then [Podman Machines pinned to applehv](../research/macos-vm-runtime-comparison.md#32-on-a-shared-mac-folder),
    as Podman's installer gives libkrun, the slowest shared folder measured; then
    [OrbStack setup ownership](../research/orbstack-as-a-podman-host.md) and the
    [native proof plan](../research/orbstack-as-a-podman-host-plan.md), when the maintainer
    dispatches `orbstack.yml`; and the maintainer pushes and dispatches [the Apple Container volume
    probe](../research/apple-container-file-cost.md#5-a-planned-probe-on-the-mac-runner).
    [The two-jail check](../research/macos-backend-performance.md#7-found-on-the-way-two-apple-container-jails-may-mount-one-ext4-disk)
    holds; the next `apple-container.yml` dispatch re-asks [the keeper's remaining Apple Container
    runs](../reference/jail-keeper.md#unverified-and-unbuilt), someone at the runner Mac
    upgrades `container` to 1.5.0 (its kernel prompt is interactive) before the VM-local probe, and a native
    post-prune launch clears [Apple Container image pruning](../reference/image-retention.md#apple-container-image-pruning)'s
    owed reload witness (dropping a stale `image-delivery/<id>.delivered.json` record).

57. The next `macos-user.yml` run confirms in CI what [a developer Mac ran](../reference/macos-user-suite-on-a-developer-mac.md):
    the macos-user suite, [the bounded privilege lifecycle](../reference/macos-user-privilege-lifecycle.md)'s narrow-sudo
    step, the macos-user keeper and [the capture fixtures](../reference/install-capture.md); it reads [the manual checks' item 4
    twin](runbooks/macos-user-manual-checks.md) for the first time; and it runs
    [I/O priority](../reference/io-priority.md)'s hardware check for the first time. The ownership-enabled volume still
    needs a Mac with root.

58. A human with a subscription login finishes [the credential-view runbook](runbooks/claude-credential-view-measures.md)
    for [Claude's login without interception](../design/claude-login-without-interception.md): its Mac half ran on
    2026-10-24 and 2026-10-25, and the Linux parts and the rootless day remain (the no-secret synthetic native
    coordination checks graduated into
    [`agent-credentials.md`](../reference/agent-credentials.md#synthetic-native-coordination-checks); native vendor
    and real-login trials remain separately authorized external work). That releases
    [`yolo host -- claude` joining the shared login](../reference/claude-oauth-interposition.md), notch convergence's
    last held item, and records one browser login and one shared expiry for
    [the OpenAI service](../reference/agent-credentials.md#openai-measured).

59. A real rootless Linux host, which a nested jail is not, clears [a real reboot](../reference/podman-readiness.md),
    [a low-space collection with a jail up](../reference/image-retention.md#owed-host-steps),
    [the keeper's scope move and logout](../reference/jail-keeper.md#unverified-and-unbuilt),
    [per-jail host daemons'](../reference/host-daemon-ownership.md#unmeasured) first launch, [live config apply's](../reference/live-config-apply.md)
    rootless evidence, with [M6](../reference/live-config-apply.md#LA-M6) and a live forward's traffic, [resource
    groups](../design/resource-groups-plan.md)' native delegation, child creation, placement and lifetime (the writer and the launcher placement are built under RG-R5 and unverified; the witness list is in the plan; the prototype's
    review is done; its creation step needs the owner's authorization), [launch preparation](../design/launch-update-preparation-plan.md#runtime-2026-11-13)'s
    and [pi extension store builds'](../reference/pi-extension-store-builds.md#unverified-and-outstanding) rootless acceptance (Darwin's is the Mac's), [pack brokers](../design/pack-brokers-http-plan.md)' rootless per-cell
    proof once a client is listed, the patched fork's rootless check, [forked programs' host-notch measurement](../reference/forked-programs-as-packs.md#host-notch-measurement) (rerun once the maintainer names the motivating fork and a native-addon build), [the in-jail nix root watcher](../reference/in-jail-nix-roots.md)'s
    host-side observation, [repository binding's rootless reachability and live GitHub authority](../reference/config/project-config.md#named-repositories)
    (native macOS and agent delivery remain unmeasured there too), [GitHub write approval](../reference/github-write-approval.md#unverified-outside-local-tests)'s
    rootless/macOS/live-GitHub checks, [the approval queue's real-host checks](../design/approval-experience/browser-trust-boundary.md),
    [request history and privacy's real-host and headed-browser checks](../reference/request-history-and-privacy.md#evidence-and-unverified-checks),
    [the opt-in Linux approval notifier's real-host desktop check](../reference/linux-approval-notifier.md#what-is-not-verified-or-not-built),
    [managed MCP sign-in's rootless callback-route witness](../reference/managed-mcp-sign-in.md#native-witnesses-owed),
    [jail-side diagnostics' real-container and `macos-user` checks](../reference/diagnostics-past-the-boundary.md#unmeasured)
    (boot snapshot on refusal, `yolo-jaild.log`, `YOLO_JAIL_DIAG=1`, and generated-shell retention),
    [the workspace event record's live multi-launch incident flow](../reference/jail-history.md#unmeasured),
    and [herdr integration's real-host, rootless Podman, and macOS measurements](../reference/herdr-integration.md#unmeasured-on-real-hosts-and-macos).
    A real Linux GPU host verifies [the graphics-driver tree](../reference/gpu-graphics.md#unverified-on-a-real-gpu-host) and tests Mesa 26.2.5 with it present.

60. One live agent session per check, which no test may start: [the footer](../reference/agent-footer.md#what-has-and-has-not-been-observed),
    [Claude's LSP plugin](../reference/mcp-configuration.md#lsp-claudes-route-is-a-generated-plugin),
    [the via route](../design/wire-bridge-gateway.md#41-how-it-is-built),
    [menus under a model list](../design/model-lists-and-pickers.md#13-build-order-and-what-done-looks-like),
    [a switch in a provider set](../reference/providers.md#active-set-done-conditions),
    [Copilot's config migration](../reference/agent-directory-map.md#follow-on-rollout), [a Kilo session](../reference/providers.md#gateway-provider-packs-openrouter-and-kilo),
    [the restart prompt](../reference/attach-skew.md), [whether the plain agy slot delivers the agent](../reference/pack-system.md#agy-agents-slot-probe),
    [pi loading a pack's folder](../reference/pack-system.md#pi-packages), [pi loading a captured unmodified extension tree](../reference/pi-extension-store-builds.md#unverified-and-outstanding), [host Chrome from `yolo host -- claude` and under
    macos-user](../reference/mcp-configuration.md#the-chrome-devtools-pack), [codex, opencode and pi on
    Bedrock](../reference/providers.md#the-shipped-bedrock-provider) under SSO, the Claude and Copilot unlocks of
    per-session profiles, [Pi launch selection](../design/model-lists-and-pickers.md#1411-pis-provider-flag-travels-only-with-an-explicit-model-built-2026-10-07),
    [built-in provider reachability and display-name overrides](../reference/providers.md#a-provider-the-agent-has-built-in)
    and [simultaneous native authentication](../reference/simultaneous-auth-and-pack-isolation.md) (launch arguments and
    source inspection do not establish authentication isolation), and
    [managed MCP sign-in's native Claude/provider witnesses](../reference/managed-mcp-sign-in.md#native-witnesses-owed)
    (plugin loading, paste fallback, `headersHelper` reconnect/401 rerun and OAuth suppression, writeback, and provider refresh acceptance),
    and a live agent transcript exercising the `explaining-what-happened` skill and `yolo history`
    ([workspace event record](../reference/jail-history.md#unmeasured)).

61. A human with the cloud account clears [an SSO lapse mid-turn](../reference/agent-credentials.md#sso-chain-order),
    [settings-only Bedrock mode](../reference/providers.md#two-channels-split-by-payload-type),
    [the Bedrock credential model allowlist's live measurements](../reference/model-allowlist.md#unmeasured-against-live-aws),
    [an AgentCore gateway](../reference/mcp-configuration.md#agentcore-web-search-on-bedrock-profiles) and
    [a Claude usage-limit response](../design/wire-bridge-gateway.md#5-part-4--the-subscription-arm-and-opt-in-failover-ruled),
    which the failover build waits on.

62. The maintainer's own commits and launches clear [the `matt` pack's `briefing/`](../reference/pack-system.md#briefing),
    [its posture list at the host](../reference/pack-system.md#posture-lists-owed),
    [a dropped pack's host output](../reference/pack-system.md#retiring-a-dropped-packs-host-output),
    [the fzf pack](../examples/claude-fzf-pack/README.md#adopting-it), his pack's move to pi's package folder,
    migrating his five unmodified pi extensions ([pi-extension-store-builds.md](../reference/pi-extension-store-builds.md#unverified-and-outstanding)),
    [the listen-port fix where reported](../reference/wire-bridge.md#what-can-hold-the-listen-port-before-the-bridge-does)
    and [the runner Mac's published-ports change](../reference/mac-actions-runner.md).

63. A live `llama-server` and one manual turn per agent clear [the `llamacpp` provider](../../packs/llamacpp/README.md),
    whose spellings have never met a server; copilot is the one to try first.

64. The mise use record's first 30-day window gives [the disk footprint's re-measure](../reference/disk-footprint.md#owed-measurements)
    its first offer to check, on the host.

65. Nix dropping Intel Macs, when nixpkgs 26.05's security fixes stop on 2026-12-31, brings back [what replaces the
    Intel macOS runner](../research/macos-support-matrix.md#OQ-MX1), deferred until then.

66. The maintainer files [VZ's memory request](../research/macos-vm-runtime-comparison.md#43-draft-feedback-assistant-request),
    the upstream reports drafted with the VM-local design on [VZ's virtio-fs cache policy](../research/apple-container-file-cost.md#21-per-file-cost-not-bandwidth)
    and [VZ keeping freed guest memory](../research/macos-vm-runtime-comparison.md#42-adding-a-balloon-to-apple-container-ourselves),
    and the upstream `pi-subagents` issue for a multi-owner required-child-extension registry
    ([PAS-D9](../reference/simultaneous-auth-and-pack-isolation.md#PAS-D9)).

67. The owner's Mac clears [repository instruction files' macOS cells](../reference/workspace-instruction-files.md#unverified-on-macos):
    the `repo_instructions` mode rendering at macos-user and Apple Container, `yolo host -- claude` reading `--settings` on a Mac,
    and a real agent session honoring a setting inside a jail.

68. The owner's Mac clears [tool skills' macOS witnesses](../reference/mise-tool-skills.md#unverified-on-macos): macos-user's
    confined provisioning stage writing the snapshot in both modes, and Apple Container delivering it on the next launch.

69. The owner's Mac clears [native macOS per-session profile homes' remaining runtime checks](../reference/macos-user-session-profiles.md#unverified-on-macos):
    Seatbelt physical-path access to `~/.yolo-native-sessions/…` and shared symlink targets, `AccountIdle`
    process census deferring and then retiring detached descendants, crash/relaunch capture and cleanup, and
    real multi-provider Pi subagent sessions.

70. Live nested-jail end-to-end and macOS runs clear [workspace-selected packs' unverified cells](../reference/workspace-packs.md#unverified):
    fresh launch approval prompt with the Workspace packs footprint block, attach, `workspace_packs` veto, `yolo host --`
    omission notice, and macOS setups (`seatbelt-self`, `seatbelt-yolo-account`, `apple-container-self`).

71. The owner's Mac clears [backend parity's unverified macOS cells](../reference/backend-parity.md#unverified-on-macos):
    `network.mode = "host"` on Podman Machine on a Mac ([`BP-D38`](../reference/backend-parity.md#BP-D38)),
    new top-level `host_files` folders on `seatbelt-yolo-account` ([`BP-D39`](../reference/backend-parity.md#BP-D39)),
    and Apple's `--localhost` DNS route on `container` 1.5.0+.

72. The owner's Mac clears [private-tap programs' macOS and private-tap checks](../reference/private-tap-programs.md#unverified-on-macos):
    native `brew fetch --os/--arch` against `mschulkind-oss/homebrew-tap` (`swarf`, `polyclav`, `yolo-jail`),
    real delivery on macOS podman, Apple Container, and `macos-user` (including Seatbelt kernel-deny runs for
    standard Homebrew paths), and real private-tap authentication once a private tap is published.

73. The owner's Mac and real terminal sessions clear [image paste's unverified measurements](../reference/image-paste.md#unverified-and-unmeasured)
    (M1–M6): the `seatbelt-yolo-account` pasteboard probe from a real Terminal session (adding `(global-name "com.apple.pasteboard.1")`
    to `seatbeltProfile` if M1 finds it open per [PA-D14](../reference/image-paste.md#PA-D14)), Darwin terminal-proxy runtime
    verification, real-terminal single-chunk Ctrl+V delivery, and path-paste attachment across all eight shipped agents.

74. A human with a second machine clears [herdr approvals' live remote-herdr check](../reference/herdr-approvals.md#unverified-with-a-live-remote-herdr):
    `ssh` into the host running `herdr` with `[ui.toast] delivery = "terminal"` and `herdr --remote <host> --remote-keybindings server`,
    triggering a brokered approval and answering through `prefix+a`.

75. [Validate upstream tools in the workflows that use them](BACKLOG.md#upstream-verification).
    Resolve failed worker launches and unreliable completion signals before depending on unattended runs.

## Boundaries

76. **Not committed to:** the unverified candidate ideas filed in [`BACKLOG.md`](BACKLOG.md#ideas-from-deleted-docs).
    **Iced**, with what would thaw each: [`yolo cache relocate`](../reference/cache-relocation.md#CR-D9) (someone wanting it),
    [in-jail nix on the container Macs](setup-support-gaps.md#2-ranked-gap-backlog) (a user for whom `packages:`, mise
    and macos-user all fall short), [an in-jail agent's request for a live config apply](../reference/live-config-apply.md#LA-S5)
    (the boundary broker's request store and doorbell being ready) and
    [a central host watcher](../reference/central-yolo-watcher.md#what-would-have-to-be-true-before-building-one) (a
    duty that must hold a listener across launches).

77. **Ids Vantage cannot index**, reached here by name:
    [SS-6](../design/jail-state-separation-design.md#ss-6),
    [the host-files mode](pack-host-management-plan.md#open-questions), and two
    outside this queue: [OQ-SH1](../research/macos-support-matrix.md#OQ-SH1), which blocks nothing, and
    [JD-4](../reference/macos-user-provisioning.md#JD-4), a maintainer follow-up.

78. **With no id at all:** [Go comments citing sections by number](README.md#the-dangling-n-citations-in-go-comments),
    [check 2's two marker conventions](README.md#check-2-has-two-known-errors-and-a-convention-question-under-each),
    [the storage lifecycle's `min-free` values](../reference/image-retention.md#owed-host-steps), the unruled half of
    [OQ-ST2](../reference/pack-system.md#oq-st2) on user-reserved skill children, and whether a bare `-p` whose packs
    install no CLI should say it selects nothing.
