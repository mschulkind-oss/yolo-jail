---
title: "Roadmap"
status: accepted
tags: [roadmap, priorities, milestones]
summary: "Staged release roadmap (v0.22 to v0.24) owning the priority order of yolo-jail's open work and the reason for each milestone; each linked document owns its own state and next step."
vantage:
  status-chip: true
---

# Roadmap

**Reconciled:** 2026-12-19.

This page owns the order in which open work is taken up, and why. Document order is priority order — both for
Vantage and for `tillr`. Each linked document owns its own state, next step, and gates; read it before starting,
because a place on this list is not permission to build.

## Ordering basis

Work is staged into three release milestones (`v0.22` to `v0.24`), drained one milestone at a time. Earlier
releases come first; within each milestone, items are ordered by priority. Explicitly downranked or shelved
work sits in the Parked section after `v0.24`, followed by open owner rulings and external waits. Doc
graduations run opportunistically only when higher-milestone lanes are idle.

## v0.22: Remaining v0.22.1+ follow-ups (post-v0.22.0 & Wave 1)

Close out the remaining open `v0.22` items after `v0.22.0` and `v0.22.1` Wave 1: JIT host launches
and independent host-build GC, Goldfish host-command checker and loophole discovery, pack-free HTTP
auth proxies, Flapboard representation, host-sharing modes, subscription model discovery, coworker
external-tool and connector filtering, remaining MCP elicitation proxy/doorway slices, remaining macOS
non-VM and startup perf follow-ups, storage tiering/session-history isolation, and zero-restart live
operation.

1. [JIT host launches and independent host-build GC (`JHL-D1`–`JHL-D5`)](../design/jit-host-launches.md) — `DECIDED` (owner priority pull-up; [OQ-JHL1](../design/jit-host-launches.md#OQ-JHL1) ruled 2026-12-18; `JHL-D4` core `.lease` `flock`, `PruneHostFloorLeased`/`PruneHostTreesLeased`, and store-GC/housekeeping family wiring landed in `9103fa1fd`, `8e495fb55`, and `859ca43a9`). Under `host_management = "own"`, replace `hostApplyGate`'s all-or-nothing `BlockingDecisions()` skip with per-kind convergence so `yolo host -- <cmd>` refreshes non-blocked host surfaces and patched extensions (including `~/.pi/agent/yolo-patched/...`) inline without `yolo host apply --assert`, retires dropped-pack outputs directly, decouples deselected `host_floor` reconciliation (`Floor.Reconcile`) into `yolo prune`/auto-GC/housekeeping, and narrows `hostReadinessAct` to lazy JIT while keeping all selected commands available on demand for first-use install or update via wrappers/launchers. Ready to execute as the four build items in [§7 of the design](../design/jit-host-launches.md#7-next-step--settle-and-cut-into-build-items) (Tasks `t1`–`t4` in [the companion implementation plan](../design/jit-host-launches-plan.md)).

2. [Goldfish host-command checker and heuristic loophole discovery (`HCH-D1`–`HCH-D8`)](../design/host-command-checker.md) — `DECIDED` (designer decisions from 2026-12-17, reversible by the owner; ready to build via the three queue hand-off items in [§7 Queue hand-off](../design/host-command-checker.md#7-queue-hand-off) and [the companion implementation plan](../design/host-command-checker-plan.md)).
   Whenever an in-jail agent wants the human to run a command line on the host, steer it (via a short
   Goldfish briefing line pointing to the live CLI) through `yolo host-run check` (shared with enriched
   in-jail `yolo host-run` and a non-broker pointer in `yolo access`) so it both emits the exact
   `yolo host-run` line and runs manifest-driven heuristics over the requested command to surface better
   built-in paths at the right moment. When a matching yolo loophole, broker, or pack exists (for
   example `journalctl` → `journal` / `yolo-journalctl`, `ps` → `host-processes` / `yolo-ps`,
   `log` → `macos-log` / `yolo-log`, `gh` → `github-broker`, `git push`/`fetch` → `git-broker`,
   `aws` → `aws-broker` + `aws-auth` advisory, `serial` → `serial` / `yolo-serial`, or `yolo`
   config/allow/request/approval verbs):
   - **If already enabled in this jail:** tell the agent it can run the in-jail tool directly instead of
     bothering the human, printing the exact in-jail command (while keeping advisory credential services
     like `aws-auth` from falsely emitting `allow` for CLI commands).
   - **If available in yolo but not currently enabled:** disclose the loophole/pack anyway and print the
     exact `yolo request` / `yolo allow` (or `yolo pack add`) suggestion the agent can offer the user,
     alongside the one-off `yolo host-run` line if they still want a single host run.
   - **Always a happy path:** return structured `DecisionEnvelope` JSON (`--json`) and plain human-readable
     advice with zero disk side effects so every hard-to-discover loophole becomes self-teaching from the
     live binary, with zero duplicated cheat-sheets in always-loaded briefings.

3. [Pack-free, workspace-scoped HTTP auth proxies (`PFHP-D1`–`PFHP-D8`)](../design/pack-free-http-proxy.md) — let users declare workspace-scoped `[http_proxy.<name>]` entries directly in `~/.config/yolo-jail/config.toml` reusing `internal/httpauthproxy/` without authoring a custom pack; [OQ-PFHP1](../design/pack-free-http-proxy.md#OQ-PFHP1) and [OQ-PFHP2](../design/pack-free-http-proxy.md#OQ-PFHP2) are settled (`024543f57`), core config/validation/runtime/status landed (`91b28deff`), and remaining Apple Container parity, launch-gate/CLI tests, real-jail integration tests, and reference docs are ready to execute as Tasks `t1`–`t4` in [the companion implementation plan](../design/pack-free-http-proxy-plan.md).

4. [Flapboard project representation and adoption](../design/flapboard-transparent-proxy-handoff.md) —
    establish approved project/role bindings before external adoption, so shared repository discovery
    assists requests without creating a Git-to-Flapboard grant dependency. The
    [setup-scoped env reference](../reference/setup-scoped-env.md) and
    [generic proxy contract](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack)
    own the underlying environment and transport mechanisms. Project/role rulings are settled under
    [OQ-FBP1](../design/flapboard-transparent-proxy-handoff.md#OQ-FBP1) through
    [OQ-FBP3](../design/flapboard-transparent-proxy-handoff.md#OQ-FBP3): workspace-scoped paired
    `<project>:<role>` valued grants naming Flapboard project slugs, with Git grants independent.
    Next is paired-grant validation, external Flapboard pack adoption, and upstream receiver support.
    In parallel, verify [fetched-pack delivery and host installation advice](BACKLOG.md#fetched-pack-acceptance).
    Check the [proxy and scoped environment design](../design/flapboard-auth-loophole-and-setup-scoped-env.md)
    and [its implementation plan](../design/flapboard-auth-loophole-and-setup-scoped-env-plan.md)
    against combined CI, then verify that the fetched pack exposes client settings in the jail
    but not on the host. Keep this acceptance test independent of the identity decision.

5. **Host-sharing modes, evergreen staging, optional config-only shim.** Name the three ways a pack program reaches the host in one place (`yolo config-ref`, `yolo check`, `yolo host`): not shared, shared without a shim (the binary is staged on the host PATH and called directly), and shared with a shim (`exec yolo host -- bin`, which injects `[env.set]`). State the trade-offs in plain words: per-call startup cost, env injection, shadowing a host tool, update behavior, and host breakage when yolo is unhealthy. `yolo check` and `yolo host status` report, per program, the mode in effect and why (manifest flag, user map, or default), and flag a stale shim. Every jail launch refreshes the staged binary for shared-without-shim programs, replacing it atomically and keeping the previous binary when a build fails, so `yolo host apply` stops being the only update point. Do not build a thin always-current shim. An opt-in, default-off shim that only injects configuration and then execs the staged binary is a later slice; its design question is how it reads config cheaply. Done when a fresh agent reading only `yolo --help` and `config-ref` picks the right mode for a new pack program.

6. **Discover the subscription model catalog instead of declaring it.** Build the `openai-codex` list from the subscription endpoint's own model list, using the broker token, at jail start or from a short cache, and take display name, visibility, context window and maximum window from the response. Resolve the `client_version` the endpoint requires without a local codex, from the npm `latest` tag cached with a last-good fallback, because a stale version silently hides new models. The pack keeps only what discovery cannot supply (aliases, descriptions, ordering); a user entry still overrides per alias. When the endpoint or token is unavailable, keep the last discovered list, not the built-in one, and say so in `yolo check`. Confirm or drop the 1M variants, which exceed the endpoint's stated maximum, and apply the same treatment to any other hand-shipped subscription catalog. This revisits the declared-list ruling for this one provider because the list went stale within weeks. Carry flattened `wire_id` through the Codex selector and registration path, preserve normal and `[1m]` rows plus allowlist enforcement, and cover both host-native and jail paths in [the selector wire-alias acceptance](BACKLOG.md#codex-selector-wire-aliases).

7. **Host-mediated external-tool approval, MCP elicitation, and connector filtering (coworker release)** —
   generic host-side controls that make yolo compelling for teammates and internal org adoption without
   hardcoding any vendor or service names in core:
   - **Approval-broker form/URL elicitation & host MCP proxy mediation**: elicitation broker/CLI/toast
     lifecycle landed (`764f7d0fb`, `90f22cd9c`, `735a3b790`, `9f7e84026`); browser approval UI and
     host-side MCP proxy `elicitation/create` handling remain open so write confirmations work across
     every agent outside the jail trust boundary.
   - **Deferred asynchronous queued MCP actions**: fire-and-queue outbound MCP writes with multi-hour
     host approval review, direct host execution on approval, bounded result pickup, and
     revision-pinned agent edits/withdrawals on top of the host approval queue and generic MCP proxy.
     Designed in [`deferred-queued-mcp-actions.md`](../design/deferred-queued-mcp-actions.md); owner
     rulings [OQ-QMA1](../design/deferred-queued-mcp-actions.md#OQ-QMA1) and
     [OQ-QMA2](../design/deferred-queued-mcp-actions.md#OQ-QMA2) are pending.
   - **[Generalized host-side service sign-in — remaining slices (`t1`–`t5`)](../design/generalized-service-sign-in-plan.md)**:
     the `v0.22.1` Wave 1 foundation (`138e758c0`, `0ec531dfc`, `84c81ce69`, `1ee13391d`, `5508a65f0`)
     landed; finish `yolo auth logout` (`t1`), `yolo allow`/`yolo request auth_services` + workspace
     approval-gate persistence (`t2`), `pack-brokers-http` `source = "auth_service"` (`t3`),
     [`OQ-GS2`](../design/generalized-service-sign-in.md#OQ-GS2) default-off migration for existing
     `mcp_servers.<name>.sign_in = "once"` servers (`t4`), and live grant revocation + non-header
     MCP backend fallback (`t5`).
   - **Fine-grained per-workspace external-tool filtering**: per-workspace allow/ask/deny rules for
     external MCP tools and writes on top of [`OQ-GS2`](../design/generalized-service-sign-in.md#OQ-GS2) default-off service grants. Designed in [`external-tool-filtering.md`](../design/external-tool-filtering.md); owner rulings [OQ-EF1](../design/external-tool-filtering.md#OQ-EF1) through [OQ-EF5](../design/external-tool-filtering.md#OQ-EF5) are recorded (2026-12-18); the companion implementation plan is next.
   - **Agent-bundled connector filtering**: gate or filter third-party connectors that ride on inference
     auth so workspaces cannot silently reach external services through an agent's built-in connector plane.

8. [Generic MCP form and URL elicitation (`GME-D1`–`GME-D10`)](../design/generic-mcp-elicitation.md) — broker/CLI/toast elicitation lifecycle landed (`764f7d0fb`, `90f22cd9c`, `735a3b790`, `9f7e84026`); browser approval queue UI, generic host-side MCP proxy for server-initiated `elicitation/create`, and opt-in in-jail client doorway remain open.

9. [First-class macOS non-VM setups](../design/macos-user-model.md) — `seatbelt-self` Mac default ([OQ-SU4](../reference/named-setups.md#OQ-SU4), `2be2834f6`) and nix materialization progress/timeout disclosures (`MNP-D1`–`MNP-D4`, `47810a0b9`, `4cd5a15d7`) landed; finish remaining `seatbelt-self` and `seatbelt-yolo-account` performance, keychain, and TLS work across [the macos-user plan](../design/macos-user-model-plan.md), [macOS no-VM direction](../reference/macos-no-vm-direction.md), [macOS backend performance](../research/macos-backend-performance.md#8-results), [Claude's sign-ins in macOS Keychain at `yolo host`](../design/claude-keychain-at-host.md#3-the-design), [keychain from a jail](../design/keychain-from-a-jail.md), and [native TLS under macos-user](../reference/macos-native-tls.md).

10. [Dependency update lifecycle, startup budgets, and caching (`DU-D1`–`DU-D8`)](../design/dependency-update-lifecycle.md#7-decision-ledger) —
    `CH-D4` (`42aad8df7`), `HLC-D2` (`6dbef60d7`), `FBD-D1`/`FBD-D4` (`cd1963c5a`), and `CBT-D3`/`CBT-D4`/`CBT-D6`–`CBT-D8` (`9939e3623`) landed. Review the [pending dependency updates](BACKLOG.md#dependency-review) separately from the automation; build remaining `DU-D1`–`DU-D8` matrix/docs and remaining startup-perf slices across [copier cache & housekeeping handoff](../design/copier-cache-and-housekeeping-handoff.md), [host launch coalescing](../design/host-launch-coalescing.md), [fork-build dedup & git churn](../design/fork-build-dedup-and-git-churn.md), and [container boot & teardown perf](../design/container-boot-and-teardown-perf.md). Remove the serial cold image path from sealed build jails and reconcile their image with the parent launch: a new pack-tree build spent 4m03 of 4m22 on jail image, copier, and 3.2 GB layer work before a tiny Go compile, while a workspace `packages:` entry made the parent and build jail request different images sharing 90 layers. [The cold build-jail image work](BACKLOG.md#build-jail-image-delivery) owns the measurements, first stops, and fixture requirements.

11. [Bounded keep-N and age-based GC for pack trees, host snapshots, and global store state (`BGC-D1`–`BGC-D7`)](../design/bounded-pack-and-snapshot-gc.md#6-decision-ledger) —
    `BGC-D1` (`854db3af9`) landed; execute remaining `BGC-D2`–`BGC-D7` tasks in [the companion plan](../design/bounded-pack-and-snapshot-gc-plan.md) for `host-floor/programs`, `host-trees`, intra-`<cname>` stale staging sweeps, `skill-imports/` compaction/orphan cleanup, and unified `yolo prune` wiring, coordinated with [good-citizen storage management](../design/good-citizen-storage-management.md) and [avoiding redundant pack trees](BACKLOG.md#pack-copy-volume).

12. [Good-citizen storage tiering, cache bounds, shadow visibility, and `.yolo/durable` cleanup (`GSM-D1`–`GSM-D9`)](../design/good-citizen-storage-management.md) —
    consolidate cache/durable storage tiering and shadow cleanup under a four-tier Goldfish Good-Citizen storage model with
    zero-side-effect `yolo paths --json`, fast workspace and host/jail `per_side_paths` shadow visibility,
    safe `yolo durable ls|prune`, and orphan shadow cleanup; waits on owner rulings for
    [OQ-GSM1](../design/good-citizen-storage-management.md#OQ-GSM1) (declarative `[storage]` tiering),
    [OQ-GSM2](../design/good-citizen-storage-management.md#OQ-GSM2) (`cache/` eviction polarity), and
    [OQ-GSM3](../design/good-citizen-storage-management.md#OQ-GSM3) (`.yolo/durable/` auto-GC boundary)
    before expanding [the companion plan seed](../design/good-citizen-storage-management-plan.md).
    Include the [host storage sweep and alert checks](BACKLOG.md#host-storage-sweep) to distinguish
    recoverable space from active work, add bounded `captures/` and `cache/` retention in
    `yolo internal store-gc`, and add scheduled/automatic Nix store GC and root expiry.

13. **In-jail Tier 2 cold-storage control and non-btrfs local scratch (`ionice`) for workspace artifacts**: `scratch_dir` Tier-2 local scratch mount landed (`610f3fc3b`); give workspace agents direct, safe control to move cold multi-GiB artifacts between Tier 1 (`$YOLO_DURABLE_DIR`) and Tier 2 cold storage without manual host relocation, plus `ionice` inside the jail, coordinated with [good-citizen storage management](../design/good-citizen-storage-management.md) and [shared data artifacts](../design/shared-data-artifacts.md).

14. **Isolate agent session histories from regeneratable `.yolo/` state and tier large durable blobs**: establish an authoritative taxonomy separating irreplaceable agent session histories from regeneratable binaries, caches, and setup state inside `.yolo/`, move session histories into a dedicated backup-friendly root, auto-tag regeneratable subdirs with `CACHEDIR.TAG` / `.nobackup`, and route multi-GiB `.yolo/durable/` blobs (such as VM disk images) to Tier 2 storage, coordinated with [good-citizen storage management](../design/good-citizen-storage-management.md) and in-jail Tier 2 cold-storage control. Verify [Pi recording and child-session retention](BACKLOG.md#pi-recording) before moving or reclaiming agent state.

15. **In-jail agent resource awareness, allocation pressure, and optional hard limits**: `yolo-ps --self` landed (`8ab1e7f90`); give a running jail agent a live view of CPU, RAM, disk/storage, I/O, and network consumption with honest per-setup capability reporting, paired with an allocation/pressure framework and optional hard limits where enforcement is supported; coordinates with [resource groups](../design/resource-groups.md) and [good-citizen storage management](../design/good-citizen-storage-management.md).

16. **Launch, trace, credential, configuration, progress, and sealed-build fixes.** Start with
    reproducible failures before changing startup order:
    - Seed a corrupt trace beside a valid one. Quarantine only the bad entry, name the failed
      invariant instead of advising entry deletion, and verify that recording continues without losing
      the good history. See [launch diagnostics](BACKLOG.md#launch-diagnostics).
    - On a Nix daemon connection reset, print one concise host daemon status, journal, and restart hint
      and collapse repeated extension image-build failures while keeping the refusal guard. See
      [launch diagnostics](BACKLOG.md#launch-diagnostics).
    - After a successful build, make background-builder registration wait for or recover `control.endpoint`
      and print one truthful message instead of success followed by recorded and could-not-record
      warnings. See [launch diagnostics](BACKLOG.md#launch-diagnostics).
    - Collapse repeated fork and extension relaunch blocks and show the exact pack, file, version, and
      credential-capability diff in repository-scope approval prompts. Remove deleted keys from managed
      `rmw` maps during apply and report them. See
      [launch feedback and config authority](BACKLOG.md#launch-feedback-and-config-authority).
    - Make `yolo check` exercise the broker authority projection and make namespaced pack selections use
      unique readable-declaration keys, so approval reports the real duplicate name instead of
      `selection unknown`. See
      [launch feedback and config authority](BACKLOG.md#launch-feedback-and-config-authority).
    - Fix workspace-config approval highlighting and mount rendering so changed values are colored, added
      mount lists show readable entries, and skipped optional mount sources are named instead of silently
      omitted from the live-apply plan. See
      [launch feedback and config authority](BACKLOG.md#launch-feedback-and-config-authority).
    - Stop unrelated selected-pack `host_floor` binaries that cannot relocate out of `/home/agent` from
      blocking a different `yolo host --` command; group relocation failures by pack and digest, keep the
      opt-out hint visible, and avoid repeating render/readiness work on unchanged retries. See
      [launch feedback and config authority](BACKLOG.md#launch-feedback-and-config-authority).
    - Bound `yolo pack update` installer refreshes and print visible progress plus an actionable timeout
      error (or clean active-session handling) so an installer URL cannot hang silently for tens of minutes.
      See [launch feedback and config authority](BACKLOG.md#launch-feedback-and-config-authority).
    - Make active build progress report the real phase inside each build jail: waiting on a lock, image
      Nix build, copier build, layer copy, jail boot, program build or capture, and teardown, with
      elapsed time and last update from actual events. Keep warnings visible and completed rows compact.
      See [the build progress readout](BACKLOG.md#build-progress-readout).
    - Replace a shared credential fixture by atomic rename during synchronization. Prove that
      the newer local copy survives.
    - Trace a cold launch through `prepare_fresh_skills` and `refresh_jail_briefings`. Remove
      repeated skill preparation only if both produce the same files. Measure
      `launch.probe_store_prune` separately before moving it off the startup path.
    - Reproduce capture unpacking across two ext4 mounts. Check whether staging on the
      destination avoids the extra copy without changing the installed tree.
    - Launch a sealed build fixture and check that it neither prepares interactive image paste
      nor advertises it. Confirm ordinary interactive launches still offer it.

17. **Gate and `test-fast` performance.** Count repeated `cmd/yolo` builds in
    `internal/callbroker` and the short integration suite before sharing compiled binaries.
    Keep mutable fixtures private. Reproduce `TestRunPhase1AndPreLockSpansWithoutDuplicates`
    under the race detector in `internal/cli/run` and distinguish CPU starvation from a blocked wait.
    Use the [verification comparison](BACKLOG.md#verification-cost) to decide which work can
    be skipped. Keep the full landing checks until an alternative proves equivalent coverage.

18. **Briefing diet: trim repo root `AGENTS.md`**: shrink `/workspace/AGENTS.md` using `managing-briefings` discipline by moving subsystem-specific traps and reference tables into on-demand `docs/` files while keeping always-needed invariants and pointers compact.

19. [GitHub broker read-only view for uncreated or public repositories (`GPR-D1`–`GPR-D3`)](../design/github-broker-public-repo-view.md) —
    keep host GitHub credentials strictly inside the approved repository scope, document the boundary and
    unauthenticated `https://api.github.com/repos/<owner>/<repo>` public-check path in `yolo-gh`, and keep
    `github-broker` strictly scope-fenced without an anonymous host REST fallback
    ([OQ-GPR1](../design/github-broker-public-repo-view.md#OQ-GPR1) settled under Option A). Update
    out-of-scope read-only refusals, including legacy missing-read-grant cases, to point to the public REST
    check alongside `yolo request repos`, then expand
    [the companion plan seed](../design/github-broker-public-repo-view-plan.md).

20. [Overlap independent host launch phases in a concurrent startup DAG (`DAG-D1`–`DAG-D7`)](../design/concurrent-startup-dag.md) — `DECIDED` (designer decisions from 2026-12-11, reversible by the owner): replace serial host launch preparation and ad-hoc goroutines (`imageprewarm.go`, inline `miseDone`) in `internal/cli/run` with a declarative concurrent DAG overlapping pre-staging probes/pack refreshes (Region A) and fresh-launch fork builds, jail-prefix resolution, image loading, and mise-store resolution (Region B) while preserving refusal precedence, deterministic output order, `InterruptScope` Ctrl-C cancellation, lock hierarchy, and `host-perf.log` spans. Ready to build the three queue hand-off items in [§7 Queue hand-off](../design/concurrent-startup-dag.md#7-queue-hand-off).

21. [Empty per-side shadow mounts on repo migration (`PSM-D1`–`PSM-D3`)](../design/per-side-shadow-mounts.md) —
    document in-session `Device or resource busy` (`EBUSY`) on `rm -rf .venv` / `node_modules` inside running
    container jails (no runtime unmount) and settle whether default `.venv` and `node_modules` shadow mounts
    stay unconditional, gate on workspace manifests and non-empty directories at launch, or gain a config
    opt-out; waits on owner ruling for [OQ-PSM1](../design/per-side-shadow-mounts.md#OQ-PSM1) before expanding
    [the companion plan seed](../design/per-side-shadow-mounts-plan.md).

22. [JIT pack resolution — eliminating every requirement for `yolo pack install` (`JPR-R1`, `JPR-D1`–`JPR-D7`)](../design/jit-pack-resolution.md) — eliminate every call site, broker refusal, and loophole-binary fetch gate that requires running `yolo pack install` while keeping `yolo pack install` useful ad hoc; waits on owner ruling for [OQ-JPR1](../design/jit-pack-resolution.md#OQ-JPR1) before expanding [the companion plan seed](../design/jit-pack-resolution-plan.md).

23. [The approval and broker foundation](../design/boundary-broker.md) —
    [`BB-D114`](../design/boundary-broker.md#BB-D114) (30-minute `WatchCallTimeout`) landed (`85288e1c5`). Close out remaining verification for
    [request history and privacy](../reference/request-history-and-privacy.md) (real-host checks T1, T2, L4 and a headed-browser tab switch),
    [access introspection](../reference/access-introspection.md),
    [the opt-in Linux approval notifier](../reference/linux-approval-notifier.md) ([NG-D5](../design/approval-experience/native-notification-gallery.md#decision-ledger) and [BB-D71](../design/boundary-broker.md#BB-D71) per-user singleton), and
    [managed MCP sign-in](../reference/managed-mcp-sign-in.md) (independent review and native/rootless/Mac/provider witnesses).

24. [Direct user-level scoped TOML pack imports](../design/toml-scoped-pack-imports-plan.md) — cherry-pick
    skills and tools from a shared team pack without wrapper packs, per
    [the behavioral design](../design/toml-scoped-pack-imports.md) and
    [implemented reference](../reference/toml-scoped-pack-imports/README.md).

25. [Workspace-selected shipped packs (`WP-D1`–`WP-D5`)](../reference/workspace-packs.md#decision-ledger) —
    `WM-D1` (`workspace_mcp_sources`, `1c823acb5`, `47bab0f65`, `a64d67dd4`) landed; finish remaining workspace-selected shipped pack polish and acceptance checks (keeping [workspace Git skill imports](../reference/workspace-git-skills/README.md) separate).

26. [Wire-bridge gateway and org model lists](../design/wire-bridge-gateway.md) — polish non-Claude models in
    Claude Code alongside [model lists and pickers](../design/model-lists-and-pickers.md).

27. [Zero-restart live operation audit (`ZRL-D1`–`ZRL-D8`)](../design/zero-restart-live-operation.md) —
    audit every broker, config change, permission or grant update, and mount/loophole lifecycle across
    `yolo-jail` so enabling a broker, updating permissions or config, or exposing new resources works live
    in-session without restarting the jail; waits on owner rulings for
    [OQ-ZRL1](../design/zero-restart-live-operation.md#OQ-ZRL1)–[OQ-ZRL3](../design/zero-restart-live-operation.md#OQ-ZRL3)
    before expanding [the companion plan seed](../design/zero-restart-live-operation-plan.md).

28. [Shared `/home/agent/.cache` across separate container PID namespaces (`CPN-D1`–`CPN-D3`)](../design/cache-pid-namespace.md) —
    document the cross-PID-namespace `kill -0 <pid>` lock/temp cleanup hazard. [OQ-CPN1](../design/cache-pid-namespace.md#OQ-CPN1)
    is settled under Option A (designer decision, reversible by owner): ship namespace-safe lock/temp
    guidance in the in-jail persistence briefing and docs, audit yolo's own `~/.cache` writers, and deliver
    workspace-private ordinary cache backing through [`cache-isolation.md`](../design/cache-isolation.md)
    slices S1–S5 rather than per-launch isolation; expand
    [the companion plan seed](../design/cache-pid-namespace-plan.md) and cut the build items.

29. **Deliver pack files and docs from a Git repository or branch at render time**: extend pack rendering so a pack can fetch and render files or docs from a Git repo/branch at host launch/render time without committing stale derived snapshots into pack directories.

30. [Live in-jail pack program upgrades (`yolo pack upgrade`, `LPU-D1`–`LPU-D6`)](../design/live-pack-program-upgrade.md) —
    `DECIDED`: let a running jail install or upgrade in-jail `[[program]]` binaries live via `yolo pack upgrade`
    with zero opt-in flags, sealed host builds (`runCaptureJail` / `buildFork` / `prepareProgramCapture`),
    a host-path read fence, `internal/capture.Store` cache hits, and atomic `rename(2)` swap into a `:ro`
    live-programs `PATH` anchor via a loopback-TLS host doorway; ready to build Tasks `t1`–`t4` in
    [the companion plan](../design/live-pack-program-upgrade-plan.md). Companion read-only pack `files`
    surfaces remain bound to the launch-time staged tree; live-swapping or detecting changed companion
    files is tracked in [live `yolo pack upgrade` for companion `files` surfaces](BACKLOG.md#live-yolo-pack-upgrade-for-companion-files-surfaces).

31. [Verify published asset catalog live delivery](BACKLOG.md#catalog-acceptance) — finish the combined checks, rootless Linux acceptance, synthetic immutable publication, pinning, and rollback verification before relying on the built catalog surface.

32. [macOS Seatbelt Podman Workloads (`yolo-workloads` machine, `PMW-D1`–`PMW-D5`)](../design/seatbelt-podman-workloads.md) — `DECIDED` (all owner rulings settled 2026-12-18 from `YOLO-JAIL-123`; ready to build Tasks `pmw1`–`pmw4` in [the companion implementation plan](../design/seatbelt-podman-workloads-plan.md)). Ship the opt-in `packs/podman-workloads` loophole pack gated by `yolo allow` / `yolo request`, lock-serialized auto-create and auto-start of a dedicated zero-host-mount `yolo-workloads` Podman machine (`--volume ""`, DB-ready memory floor `>= 4096` MiB, Rosetta on Apple Silicon when supported) with a fail-closed zero-mount `podman machine inspect` proof on every launch, a single exact Seatbelt unix-socket allowlist rule in `internal/macosuser/seatbeltdeny.go` keeping default Docker/Podman sockets and host `~/.config/containers` denied, non-suppressible shared-VM and loopback trust disclosures, and `yolo check` / `yolo stores` visibility.

### Shipped in `v0.22.0` and `v0.22.1` Wave 1

Verified against `git log v0.21.0..HEAD`:

- **Published asset catalogs**: immutable catalog generations, session pinning, `yolo catalog` (`a5dd0c969`, `93c5757fb2`, `a9bacc419`).
- **Default-on Linux background CPU priority ([OQ-BCP1](../design/background-cpu-priority.md#OQ-BCP1))**: `machine.resources.cpu_priority` and `yolo-jails.slice` (`62ff703ea`, `a602b728d`, `4f53a0da8`; backlog follow-ons remain in [verification cost](BACKLOG.md#verification-cost), [interactive job priority](BACKLOG.md#interactive-job-priority), and [build scratch](BACKLOG.md#build-scratch)).
- **[Generalized host-side service sign-in (`GS-D1`–`GS-D4`)](../design/generalized-service-sign-in.md)**: user-scope `[auth_services.*]`, host-only OAuth custody, `yolo auth login|status`, `mcp-auth` header-route and `[http_proxy]` consumer bindings, and default-off workspace grant freezing (`138e758c0`, `0ec531dfc`, `84c81ce69`, `1ee13391d`, `5508a65f0`; remaining tasks `t1`–`t5` tracked in [the companion plan](../design/generalized-service-sign-in-plan.md)).
- **`macos-user` staged `home-overlay`/`ctx` reclaim and APFS `clonefile` ([`MSO-D1`](../reference/disk-footprint.md#MSO-D1)–[`MSO-D3`](../reference/disk-footprint.md#MSO-D3))**: liveness-gated reclaimers and `clonefile(2)` staging (`95a6d3c29`, `703f9c3db`, `23bedd126`).
- **`macos-user` provisioning performance (`MPP-D1`–`MPP-D6`)**: per-program spans, `provision-state.json` fast path, and parallel installs (`13d4e8dcc`).
- **Dedicated and keyed sealed build caches ([`SBC-D1`](../reference/sealed-build-cache.md#SBC-D1)–[`SBC-D6`](../reference/sealed-build-cache.md#SBC-D6), `CBC-D1`–`CBC-D7`)**: persistent `build-cache/` ([`sealed-build-cache.md`](../reference/sealed-build-cache.md)) and host-side keyed `build-cache-keyed/` (`cea84d1c8`, `90488f38e`, `3811f3337`, `0a4292ac7`, `23053df7c`).
- **Shared data artifacts and catalogs (`SDA-D1`–`SDA-D9`, Slices 1–4)**: `internal/sharedartifacts/`, `yolo artifacts`, loopback-TLS broker, RO/CoW mounts, `yolo stores`/`yolo prune`, and `integration/sharedartifacts_test.go` (`258f10584`, `06f37fa1d`, `1f15d5cf7`, `0caf53979`, `d6dbfc933`, `a57195fd3`; live-host `just test`, automatic `Broker` lifecycle wiring in `yolo run`, and macOS `clonefile`/Seatbelt verification remain pending).
- **Embedded-lease `/tmp` inode fix and host `/tmp` consolidation**: shared read-only embedded fallback (`796347bb6`) and single owned `TempRoot` (`e3199139a`).
- **`yolo-jail-keeper` shutdown fix**: bounded 15s `TimeoutStopUSec` and skipping redundant podman teardown during systemd shutdown (`698207540`).
- **SCP `git@` URL rewrite hint**: concrete `ssh://` and `https://` suggestions on `yolo pack add --git` refusal (`7faa81e47`).
- **GitHub broker approval stderr clarity (`GBA-D1`–`GBA-D3`)**: deferred wait notice and exit-0 confirmation (`d55ffc17b`).
- **Inactive `mise` shim isolation**: excluded inactive sibling-workspace `mise` shims from jail `PATH` (`5048bbc68`).
- **Broker selection resilience (`BSR-D1`–`BSR-D5`)**: resilient broker selection, ID-14 pack skipping, and exact error surfacing in `yolo approve` and `yolo history` (`e7cc5b490`, `ef10f5954`).
- **Automatic store maintenance (`GC-D1`–`GC-D4`)**: `internal/storegc` coordinator, `store_maintenance`, host launchd/systemd scheduler, durable pins, and health notices (`2a8fb8637`, `0772c9fd9`, `1c2b14bab`, `197872976`, `d2ed6ae61`, `320822a1c`).
- **Seatbelt Chromium `MachPortRendezvousServer` (`CMR-D1`–`CMR-D3`)** (`bc062d5e5`, `e003ea9f5`) and **container Chromium executable env (`CE-D1`–`CE-D4`)** (`5f3d601ee`).
- **Parallel build progress UI (`BUI-D1`–`BUI-D8`, `v0.22.1` Wave 1)**: per-build `progress.Panel`, `Fork.ShortLabel()`, filtered boot boilerplate, and height-budgeted tails (`7373964c1`, `14ff10dbf`).
- **Local-pack `dirty = false` / `dirty = true` log line (`LPC-D20`)**: explicit current-state wording (`cc664a120`).
- **Concurrent fork preparation check coalescing ([`FCC-D1`–`FCC-D5`](../design/fork-check-concurrency.md#5-decision-ledger))**: launch-scoped `CheckCoalescer`, repo-keyed `patchBranchFetches`, single-mirror fetch decoupling with shared read flocks (`rlockMirrors`), and `buildPool`/`runTreesInParallelPrepared` wiring (`4f23853a3`, `18903f15d`; `runBuildSlot` call-site test follow-up remains under `FCC-D5`).
- **Removed baked neovim ([OQ-ED1](../design/baked-editor-preference.md#OQ-ED1)–[OQ-ED3](../design/baked-editor-preference.md#OQ-ED3), `ED-D1`)**: dropped baked `neovim`, `VISUAL=nvim`, `vi`/`vim` aliases, and host nvim-config mount (`506c32cee`, `37b8a8ec2`).
- **Scoped broker policy, GitHub write scopes, and pack brokers**: `scoped-broker-policy.md` (`stage: BUILT`), `github-write-scopes-plan.md` Tasks 2–9 (`dff8d81f9`, `4e32a4666`), and [`pack-brokers.md`](../reference/pack-brokers.md) (`stage: BUILT`, `73aab6ffc`, `bc4771c20`, `bd938d8f7`).
- **Workspace MCP source collision disclosure (`WM-D1`)**: `workspace_mcp_sources` manifest field and launch collision disclosure (`1c823acb5`, `47bab0f65`, `a64d67dd4`).
- **`--local` on every config-writing `yolo request` form (`RL-D1`–`RL-D3`)** (`8fa406c8`, `2474c6c88`).
- **Fast affected-packages Go test gate (`go-affected`, [`GAT-D1`](../reference/test-suite-speed.md#GAT-D1)–[`GAT-D4`](../reference/test-suite-speed.md#GAT-D4))** (`4690c505b`, `1655553dd`).
- **Graduated `v0.22` items**: grouped skill collision refusals (`a6d8e0797`, `02aa54e0c`, `ec2644713`), immediate Ctrl-C cancellation (`6a9ded90b` et al.), `.ignore` for `.tillr/`/`.yolo/` (`c5c2cc86b`), `host_wrappers` opt-out (`d777d4721`), `yolo-ps` wide/JSON (`d801e3b73`, `e0d047ec0`), `go-build -trimpath` (`796665556`), `v0.22` request rulings ([OQ-R34](../reference/patched-forks.md#OQ-R34)/[OQ-R25](../reference/pack-system.md#OQ-R25)), TCB fuzzing (`FZ-D1`–`FZ-D3`), slots/contributions (`SC-D1`–`SC-D7`), per-session profiles (`SP-D1`–`SP-D41`), message shape/CLI polish (`MSG-D1`–`MSG-D5`, `669630fb3`), `[http_proxy]` loophole, Copilot auth via `wire-bridge`, and SHA-scoped release CI.
- **`macos-user` warm-relaunch budget (`v0.22.1` Wave 1)**: `home-overlay` digest reuse (`26d3a58aa`), lock-before-prep (`0e971794a`), bounded parallel fork builds (`9b8b91626`), and next-launch background advance (`38ea2dd86`).
- **Portable `$YOLO_CONTEXT_DIR` in `[env.set]`** (`6468e51e7`), **`.yolo/pre-migrate` backups** (`39c0b4a41`), **`git-broker` unchecked-out pack resilience** (`49365a984`), **in-jail fork/capture build status** (`65f7f7de4`), **`yolo surface` hint updates & capture pruning** (`a6de198b5`, `4624e73b1`), and **broker-backed inference tokens for host daemons (`--credentials-only`)** (`8ef50e436`, `c5489de80`).
- **Anti-slop Layer 1 (surface UX, prose, and launch logging)** (`47276960d`, `beb4b14af`, `5cad65aea`, `023708f2d`, `d833fa4a7`, `4f2f8dd19`, `9100b43ac`, `e2051d557`, `0fe98bb44`).

## v0.23: Coworker-org platform, confinement strategies, unified home, and Linux FICLONE

Carry forward the coworker-org platform, Goldfish CLI UX, performance, and cross-setup reliability items
into `v0.23` alongside the built TCB audit and open-source hygiene foundations. Organized into four cuttable
submilestones (`v0.23a`–`v0.23d`) so any slice can be shipped or deferred cleanly as a unit.

### v0.23a: Goldfish CLI UX, Mac Lab Fixes, and Ship-Blockers

Must-ship UX, diagnostics, and cross-platform correctness fixes for `v0.23.0`:

- **Goldfish host-command checker and heuristic loophole discovery** (item #2 above) — single self-teaching
  in-jail checker emitting `yolo host-run` lines while interjecting built-in loophole/broker advice
  (`journalctl` → `yolo-journalctl`, `ps` → `yolo-ps`, `log` → `yolo-log`, `gh`, `git`, `aws`, `serial`, etc.)
  whether enabled or not.
- **Mac container build-jail `EACCES` fix** — fix fork-build permission errors inside Apple Container /
  Podman build jails on macOS so `macos-user` and container Mac lab witnesses pass cleanly.
- **Mac guest first-launch unified-home merge** — ensure the first `seatbelt-yolo-account` guest launch
  merges into the unified workspace home instead of skipping the merge.
- **Surface pack-load failures directly** — when a pack fails to load during launch or config validation,
  report the real pack-load error instead of a misleading `allow.<pack>` refusal.
- [Fix `git-broker` `context canceled` audit-warning latch](v0.23-followups.md#git-broker-cancel-latch) —
  in `internal/gitbroker/brokeraudit.go`, distinguish expected client disconnects returning `context.Canceled`
  from genuine audit write failures and pin the behavior with a unit test.
- [Keep interactive shells and agents responsive during bulk in-jail builds](v0.23-followups.md#interactive-job-priority) —
  separate interactive work from bulk jobs inside the jail across the launcher, agent, and job scheduler
  so bulk subtasks stay inside their parent's limits, with verified process membership/CPU weights and
  load latency measurement before changing defaults (promoted from [`BACKLOG.md#interactive-job-priority`](BACKLOG.md#interactive-job-priority)).

### v0.23b: Coworker-Org Platform (MCP Elicitation, Deferred Queued Actions, and Proxy/Connector Controls)

Cuttable as a unit if coworker features slip past `v0.23.0`:

- **Generic MCP form/URL elicitation browser UI, host proxy, and doorway**
  ([`generic-mcp-elicitation.md`](../design/generic-mcp-elicitation.md)) — browser approval queue UI
  (`POST /api/elicit`), host MCP proxy `elicitation/create` mediation, and opt-in in-jail doorway so write
  confirmations work across every agent outside the jail trust boundary.
- **Deferred asynchronous queued MCP actions**
  ([`deferred-queued-mcp-actions.md`](../design/deferred-queued-mcp-actions.md)) — fire-and-queue outbound
  MCP writes for multi-hour host review, direct host execution on approval, stored result pickup, and
  revision-pinned withdraw/edit while pending (waits on owner rulings
  [`OQ-QMA1`](../design/deferred-queued-mcp-actions.md#OQ-QMA1) and
  [`OQ-QMA2`](../design/deferred-queued-mcp-actions.md#OQ-QMA2)).
- [Pack-free, workspace-scoped HTTP auth proxies (`PFHP-D1`–`PFHP-D8`)](../design/pack-free-http-proxy.md) —
  user-declared `[http_proxy.<name>]` entries without authoring a custom pack (item #3 above; core landed in `91b28deff`, remaining Tasks `t1`–`t4` in [the companion implementation plan](../design/pack-free-http-proxy-plan.md)).
- **Per-workspace external-tool and connector filtering** — generic host-side tool/connector allowlists
  without vendor names in core.

### v0.23c: Launch and Disk Performance (Linux FICLONE, Mac Relaunch Budget, and Trace Gaps)

Cuttable as a unit if perf work splits into a `v0.23.1` patch:

32. **Linux `FICLONE` / `--reflink=auto` staging for pack trees, `host-floor`, and setups**: use `ioctl(FICLONE)` or `--reflink=auto` with regular-copy fallback when staging `packs/trees`, `host-floor/programs`, `.yolo/setups/*/home`, and per-jail `agents/<jail>/pack-trees/` on reflink-capable filesystems (XFS `reflink=1` and btrfs), complementing [bounded store GC](../design/bounded-pack-and-snapshot-gc.md) and macOS APFS `clonefile(2)` in [disk-footprint.md](../reference/disk-footprint.md#MSO-D3).

35. [Instrument and cut the two recurring 400–800 ms unspanned launch gaps and move `housekeeping.slot` off the launch critical path](v0.23-followups.md#launch-unspanned-gaps-and-housekeeping) — host launch traces show two consistent unspanned gaps on every launch (`481–809 ms` between `launch.prepare_pack_pins`/`launch.channel` and `launch.check_config_changes`, and `410–725 ms` between `launch.fork_builds` and `launch.auto_load_image`) plus inline `housekeeping.slot` taking `375–1,672 ms`. Add child spans for both gaps, eliminate redundant synchronous work (including unnecessary `RecordContext` and `ReportDurableDir` walks), and keep non-blocking housekeeping off the interactive launch critical path.

36. [Overlap or cache `launch.prepare_fresh_skills` (`0.87–2.42 s`) and parallelize `host_apply.floor` serial probes](v0.23-followups.md#fresh-skills-and-host-apply-floor-perf) — host launch traces show `launch.prepare_fresh_skills` (`resolve` `410–1,647 ms` + `stage` `419–710 ms`) running serially after `launch.materialize_packs`, while `host_apply.floor` runs unspanned serial probes (`~8.2 s`). Cache warm skill resolution safely or overlap skill preparation with independent launch phases, and add child spans plus bounded concurrency to `host_apply.floor` and `host_apply` `.check` probes.

79. [Batch Go fork-builds from the same pack/module into one `go build` invocation (`BGB-D1`–`BGB-D7`)](../design/batched-go-fork-builds.md) — on macOS (`YOLO-JAIL-122 c2`/`c4`), a multi-binary Go pack update (`tillr`, 13 binaries in one Go module) spent 213 s running 13 separate `go build` invocations (44–94 s each, 4 at a time). Group compatible pending Go-module pack-tree and plain-fork builds sharing one pack, source tree, module root, build environment, and flags into a single `go build -o <outDir>/ <pkg1> <pkg2> ...` pass inside one sealed build jail while preserving per-program capture entries, deadlock-free lock ordering, error attribution, and live progress reporting across `buildPool` and `yolo pack build`, ready to execute as Tasks `bgb1`–`bgb3` in [the companion implementation plan](../design/batched-go-fork-builds-plan.md).

- **`macos_user.build_plan` child spans and unchanged-pack-tree fast path** — attribute warm relaunch time
  inside `macos_user.build_plan` and reuse unchanged staged pack trees via APFS `clonefile(2)`.
- **Darwin floor-cache warm-floor hold** — warn or hold main-tracker floor updates cleanly after `flake.lock`
  bumps until the darwin floor cache warms.

### v0.23d: Confinement Strategies, Unified Home Parity, Model Discovery, and Storage Tiering

Cuttable individually if any slice needs more Mac or host soak time:

30. [Confinement mode strategies — explicit boundaries and posture-change control](../design/confinement-mode-strategies.md) —
    posture surfaces and locks landed (`dea0fe0eb`, `8670c000e`, `55e859437`, `4fbc1b080`); finish remaining
    strategy documentation, explicit non-goals, and posture-change control across `podman-self`,
    `apple-container-self`, `seatbelt-self`, `seatbelt-yolo-account`, and `yolo host`.

31. [One home per workspace — remaining slices and Mac witnesses](../design/unified-workspace-home.md) —
    session-home preservation and `yolo-account` gate slices landed (`ce30c81af`, `8cf3c92d8`, `452bccd4b`,
    `1cbd1b237`); finish remaining slices and Mac witnesses in
    [the plan](../design/unified-workspace-home-plan.md) and
    [`jail-home.md`](../reference/jail-home.md#the-guest-joins-the-unified-workspace-home) so switching between
    container and macOS non-VM setups keeps sessions intact.

- **Dynamic `openai-codex` subscription model catalog discovery** (item #6 above) — discover models from the
  subscription endpoint with flattened `wire_id` instead of shipping a stale static list.
- **Good-Citizen storage tiering ([`OQ-SDA1`](../design/shared-data-artifacts.md#OQ-SDA1)–[`OQ-SDA3`](../design/shared-data-artifacts.md#OQ-SDA3))** — shared cache tier, optional fast/cold roots,
  pin-aware 50 GiB LRU cap, zero-approval public HTTP(S) catalogs/artifacts, and fail-closed CoW clone
  disclosure.

### Shipped in `v0.23` (on `main`)

- **Actionable `yolo mcp-auth` dead-token diagnostics & unified host/jail remediation** (`a0854a353`, item #33).
- **`launch.probe.config` warm-launch fastpath keyed on committed tree** (`c1d6a4761`, item #34).
- **In-jail `yolo pack upgrade` remote ref fetch & short-name resolution** (`73bd4988c`).
- **Darwin Claude Keychain source in host header & status** (`6d0e3596e`).
- **Per-call declaration-mode pack working trees & dead-lease temp sweep** (`c75d05520`).
- **Stale git lockfile cleanup under mirror flock & partial checkout cleanup** (`5b5a8ebdd`).
- **CI `cancel-in-progress: false` on `main`** (`2cc84c69a`, `6d3a82ecf`), **darwin `macosuserarm` nix-children test fix** (`e4ed7645f`), and **Linux ext4/tmpfs lock-inode test fix** (`3e8a0078f`).
- [Pre-HN security audit, named TCB, and operating principles (`SA-D1`–`SA-D4`)](../reference/security-audit-and-operating-principles.md) —
  built and graduated to a reference (2026-12-07; audit ledger in
  [`security-audit-v025.md`](../reference/security-audit-v025.md)).

39. [Open-source hygiene (`OS-D1`–`OS-D4`)](../reference/open-source-hygiene.md) — built and graduated to a
    reference (2026-12-03).

## v0.24: SandVault plugin and HN launch

Ship modular sandbox and toolbox interop with a working SandVault plugin, and complete a final Layer 3 public
editorial pass over the repository README, `userguide/`, `--help`, and first-run demos before posting to HN.

24. [Composable sandbox interface](../design/composable-sandbox-interface.md) — define and ship the thin
    runtime seams so yolo and SandVault compose cleanly rather than replacing each other, paired with
    [yolo as a toolbox](../design/yolo-as-a-toolbox.md) and a working SandVault plugin. Seam 1's
    Linux-testable steps S1.1–S1.2 are built
    ([§3.4](../design/composable-sandbox-interface.md#34-seam-1-implementation-plan-and-verification)); S1.3–S1.5 wait on the Mac P0 witnesses.

25. [Anti-slop Layer 3 — public face and HN readiness](../design/anti-slop-and-test-overhaul.md) — [the repository README](../../README.md) (`t17`), `userguide/` (`t18`), and grouped CLI `--help` (`t19`) are built on trunk; only Task `t11` (`v0.23` onboarding audit under [`AS-D6`](../design/anti-slop-and-test-overhaul.md#AS-D6)) and Task `t20` (cold-reader pass and graduation) remain in [`anti-slop-and-test-overhaul-plan.md`](../design/anti-slop-and-test-overhaul-plan.md).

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

41. **Named execution environments (virtualenvs) and generated shims**: built (`5152ff50b`, `[envs.<name>]` and generated shims).

42. **Anti-slop Layer 2 and test suite overhaul** ([`anti-slop-and-test-overhaul.md`](../design/anti-slop-and-test-overhaul.md)) — built on trunk (`t12`–`t16`: TCB pruning `0fe98bb44`, unit test overhaul `b95317dba` and `a940d7a49`, duration-balanced Linux CI shards `fc1491bdc`, and `AS-D5` speedup record `9f9c9f1ea`, with [test suite speed (`TS-D1`–`TS-D3`)](../reference/test-suite-speed.md#decision-ledger) graduated); idle-host whole-suite wall-time retakes and post-push CI shard spread remain operator-run checks per [`AS-D5`](../design/anti-slop-and-test-overhaul.md#AS-D5), alongside [landing-gate flakes](BACKLOG.md#landing-gate-flakes-2026-11-12) and final graduation in Task `t20`.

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
    unwritable log ([OQ-PLW1](../reference/provisioning-interrupt.md#OQ-PLW1), ruled Option B, not yet built).
    (Symlinked workspace bind sources, [OQ-SWB1](../reference/jail-home.md#OQ-SWB1), are built and graduated; their
    live Mac Podman VM launch check is in item 55.)

50. **Rulings holding a defect's fix:** [whose OpenAI login host pi uses](../design/pi-host-openai-auth.md#OQ-3), since its first
    refresh replaces yours. ([`--no-daemon` for in-jail `codex`](../research/codex-background-service.md#OQ-CDX3) is ruled Option B, 2026-12-07, not yet built.)

51. **Active `v0.22`/`v0.23` builds waiting on rulings:**
    [where `yolo config migrate` keeps workspace backups (`YOLO-JAIL-35`)](../design/config-migration-backup-location.md#OQ-MB1)
    ([OQ-MB2](../design/config-migration-backup-location.md#OQ-MB2));
    [host wrapper diagnostics silence vs. `OQ-RO3` (`YOLO-JAIL-11`)](../design/host-wrapper-diagnostics-silence.md#OQ-HWD1);
    [restart-surviving non-btrfs Tier-2 local scratch mount (`YOLO-JAIL-32`)](../design/tier2-local-scratch-mount.md#OQ-T2S1)
    ([OQ-T2S2](../design/tier2-local-scratch-mount.md#OQ-T2S2));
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
    [the drafted rewordings of the macOS direction](../research/macos-backend-performance.md#OQ-MB2);
    and remaining reference calls:
    [whether a successful `yolo host apply --assert` names a next command](../reference/report-tiers.md#OQ-RO10),
    [where the workspace layer's links are ignored](../reference/agent-briefings.md#OQ-WS6),
    [the dry run's exit](../reference/report-tiers.md#OQ-RO8) (code sets 1 where the ruling says 0), and
    [macos-user's stale home-root file](../reference/macos-user-home-tiers.md#OQ-HT5).
    ([Computed briefings](../design/computed-briefings-plan.md)'s
    [OQ-CBP1](../design/computed-briefings.md#OQ-CBP1) and
    [OQ-CBP2](../design/computed-briefings.md#OQ-CBP2) are settled as designer decisions, reversible
    by the owner; `t1` (`5d40ff8b8`) and `t2` (`8b86299c6`) are built on trunk and `t3`–`t5` are
    ready to build.)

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
    (`host-yolo-account`);
    [the account mode](../design/macos-user-model.md)'s remaining slices and witnesses (its shared `/tmp`, [W-TMP1](../design/macos-user-model-plan.md#W-TMP1), passed 2026-11-24); [the keychain witness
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
