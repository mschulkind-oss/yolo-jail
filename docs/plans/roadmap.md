---
title: "Roadmap"
status: accepted
tags: [roadmap, priorities, milestones]
summary: "Active v0.25.0 consumer tickets and browser-approval sign-off, v0.26.0 live operation and startup polish, Icebox, and External waits."
vantage:
  status-chip: true
---

# Roadmap

**Reconciled:** 2026-12-26.

Prioritize active consumer bugs and high-leverage daily ergonomics first, then finish the remaining verification gates on the current release before starting the next bounded theme. This page owns release grouping and relative priority; each linked document owns its stage, open questions, decisions, and verification criteria. Shipped v0.23.0 and v0.24.0 work lives in git history.

## v0.25.0: Warm/attach launch speed, consumer tickets, pack ergonomics, and browser-approval sign-off

Make warm launches, attaches to running jails, and `yolo host` launches nearly instant across core and packs, close the active consumer tickets (credential reload, startup noise, Mac Cachix race, and Wave 2 pack/store/scope ergonomics), and finish the remaining verification gates for pack-free HTTP proxies and browser approval trust boundaries.

1. [Support repo-relative source paths in `pack.toml`/`pack.json` (`YOLO-JAIL-155`)](../design/pack-repo-relative-sources.md) ([implementation plan](../design/pack-repo-relative-sources-plan.md)) — decided (`from = "//..."`, explicit TOML `local`/`pack` + `subdir` boundary); core slices landed, closing tasks `rsm1`–`rsm5` cover staged-tree loading, bare-`file://` diagnostics, validation/confinement hardening, store/clone fixes, and CLI `lint`/`footprint` `--repo-root` support.
2. [Warm and attach launch speed: near-instant attach, async housekeeping, parallel loopholes, and O(1) pack/Lua/host fast paths](../design/warm-and-attach-launch-speed.md) ([implementation plan](../design/warm-and-attach-launch-speed-plan.md)) — trace-backed `v0.25.0` speed sweep covering all attach (A1–A5), warm-fresh (W1–W5), and pack/algorithmic/`yolo host` (P1–P6) wins (`18.0 s` attach → `< 0.5 s`, `8.5 s` warm → `~1.5–2.0 s`, `2.9 s` host → `< 0.5 s`).
3. [Reuse the last attach's answers when nothing changed](../design/attach-receipt.md) ([implementation plan](../design/attach-receipt-plan.md)) — decided; a fail-closed record per running jail lets an unchanged attach skip the repeated config check and pack loading that item 2 leaves in place.
4. [Wire and test the concurrent startup DAG](../design/concurrent-startup-dag.md) — overlaps independent host launch phases (Region A/B) on the landed `startupDAG` engine.
5. [Cache unchanged container boot artifacts, parallelize entrypoint boot, and move housekeeping post-ready](../design/container-boot-and-teardown-perf.md) ([copier cache handoff](../design/copier-cache-and-housekeeping-handoff.md)) — single pack-tree load, parallel boot lanes, and fail-closed shim/launcher/CA cache.
6. [Close the Claude `--access-only` broker credential-reload ticket (`YOLO-JAIL-152`)](../design/access-only-broker-credential-reload.md) ([implementation plan](../design/access-only-broker-credential-reload-plan.md)) — decided (Option A); most reload regression tests landed in `818e7c977`, and task `s1` adds the last one (legacy login adoption).
7. [Quiet the per-startup Pi unenforced model-list warning](../design/pi-unenforceable-model-list-warning.md) ([implementation plan](../design/pi-unenforceable-model-list-warning-plan.md)) — decided (`PML-D1`); `a171a7257` already enforces multi-API lists with a quiet startup, and task `s1` corrects the docs that still call that unbuilt.
8. [Add per-store advisory budgets and owner-attributed low-headroom warnings to `yolo stores` (`YOLO-JAIL-133`)](../design/stores-budget-headroom-warning.md) — decided ([`OQ-SB1`](../design/stores-budget-headroom-warning.md#OQ-SB1) & [`OQ-SB2`](../design/stores-budget-headroom-warning.md#OQ-SB2) Option A; [plan](../design/stores-budget-headroom-warning-plan.md)); warns before host storage fills and names which store owns the growth.
9. [Finish live `yolo pack upgrade` coherence (`YOLO-JAIL-88`)](../design/live-pack-upgrade-coherence.md) ([implementation plan](../design/live-pack-upgrade-coherence-plan.md)) — decided ([`OQ-LPU1`](../design/live-pack-upgrade-coherence.md#OQ-LPU1) & [`OQ-LPU2`](../design/live-pack-upgrade-coherence.md#OQ-LPU2) Option A); closes companion-files skew and host `--all` fan-out on top of the shipped base upgrade path, fork-lockfile repair, and multi-file `produces` publication.
10. [Surface pack-declared stale worktrees and settle safe opt-in cleanup (`YOLO-JAIL-82`)](../design/pack-worktree-visibility-and-pruning.md) — decided ([`OQ-PW1`](../design/pack-worktree-visibility-and-pruning.md#OQ-PW1) Option A); manifest declaration, `yolo stores` advisory visibility, and opt-in in-jail `yolo prune --pack-worktrees-age` via `internal/worktreereap` are all ready to build.
11. [Support live in-jail rebuild/override of source-built pack programs (`YOLO-JAIL-105`)](../design/in-jail-source-program-dev-override.md) — lets developers iterate on source-built pack programs without launch shims clobbering local builds.
12. [Serve adopted `sign_in = "once"` MCP auth tokens back to host agents (`YOLO-JAIL-159`)](../design/host-mcp-auth-delivery.md) ([implementation plan](../design/host-mcp-auth-delivery-plan.md)) — decided ([`OQ-HMA1`](../design/host-mcp-auth-delivery.md#OQ-HMA1) Option A + `live`/`RefreshToken` usability; bare agents out of scope); `HMA-D1` (`01fc17ab6`), `HMA-D4` (`3afae6710`), `ID-23`/fieldset pins (`29680e520`), and core `HMA-D3` pre-launch refresh (`5c78730dc`) landed; remaining Tasks `hma1`–`hma3` close the pre-launch pins, `HMA-D2` resident `Sources: []` sessions + `HMA-D3` dead-record cleanup/notices, `live`/`RefreshToken` usability, and the host `oncePoll` per-launch wake socket (`HMA-D5`).
13. [Prove pack-free HTTP proxies in a real jail (`t3`)](../design/pack-free-http-proxy-plan.md#task-t3-add-real-jail-end-to-end-integration-test-integrationpackfreehttpproxy_testgo) — final open verification task for the `v0.25.0` pack-free proxy slice (`t1`, `t2`, and `t4` are landed).
14. [Complete real-host and macOS browser-approval trust-boundary sign-off (`bt3`, `bt4`, `bt7`, `bt8`)](../design/approval-experience/browser-trust-boundary-plan.md) — backend (`bt5`) and UI (`bt6`) are landed; real desktop opener and boundary witnesses finish the slice.
15. [Reuse verified patched-extension tree copies across workspaces](../design/shared-tree-copy-reuse.md) ([implementation plan](../design/shared-tree-copy-reuse-plan.md)) — decided ([`OQ-STC1`](../design/shared-tree-copy-reuse.md#OQ-STC1) & [`OQ-STC2`](../design/shared-tree-copy-reuse.md#OQ-STC2) Option A); tasks `stc1`–`stc4` move `podman` and `macos-user` copies to `<GlobalStorage>/tree-copies`, defer superseded-copy reclamation to fail-closed `yolo prune` / `store-gc`, and add `state.tree-copies` to `yolo stores`.
16. [Redesign broker-scope approval prompt UI for human-readable change summaries](../design/broker-scope-approval-ui.md) — replaces string-stitched `scopeBlock`/`grantBlock` output with a pure `ScopeChangeSet` model and unified human-first renderer across launch, refusal, `--accept-config-changes`, and `yolo check`, preserving `AR-D4`, approval triggers, and fail-closed approval records.
17. [Export `YOLO_PACK_COMMIT` to pack-tree program build commands (`YOLO-JAIL-167`)](../design/pack-build-commit-env.md) ([implementation plan](../design/pack-build-commit-env-plan.md)) — decided (`PKC-D1`–`PKC-D6`); tasks `pkc1`–`pkc4` propagate resolved pack git SHAs through `Pack` and `_pack-tree.json`, export `YOLO_PACK_COMMIT` across container and `macos-user` builds while pinning sealed absence boundaries, key `PackTreeRecipe` on non-empty commits for built programs, and document the contract.

## v0.26.0: Live operation and daily UX polish

Select one bounded theme after v0.25.0 ships: zero-restart live operation and JIT pack resolution, or daily wrapper/config/mise ergonomics.

1. [Eliminate `yolo pack install` with JIT pack resolution](../design/jit-pack-resolution.md) — settles offline/missing-commit behavior so launches resolve packs on demand.
2. [Audit and enable zero-restart live operation](../design/zero-restart-live-operation.md) ([plan seed](../design/zero-restart-live-operation-plan.md)) — decided (`ZRL-D1`–`ZRL-D11`); settles the 75-key `changetiming` audit, keeper-owned single-hop loopback-TLS live broker doorway, `LA-D7` effective-config briefings, and pure `yolo config drift --json` (keeping whole pack-tree swaps and two-hop `http_proxy` activation restart-only).
3. [Silence routine host-wrapper diagnostics while keeping mandatory disclosures](../design/host-wrapper-diagnostics-silence.md) — decided ([`HWD-D1`](../design/host-wrapper-diagnostics-silence.md#HWD-D1)); nothing to build, since a wrapped launch with nothing to do already prints no routine line.
4. [Settle workspace backup placement for `yolo config migrate`](../design/config-migration-backup-location.md) — workspace backups have gone under `.yolo/pre-migrate/` since v0.22.0 without an owner ruling; [`OQ-MB1`](../design/config-migration-backup-location.md#OQ-MB1) decides whether to keep that place or go back to beside the file.
5. [Keep other workspaces' `mise` tools out of interactive container shells](BACKLOG.md#interactive-shell-mise-shims) — the one entry `5048bbc68` left exposed; ready to build, no ruling needed. Then [confirm the `macos-user` half on a Mac](BACKLOG.md#mise-shims-mac-check).
6. [Refine non-btrfs Tier-2 local scratch mount (`YOLO-JAIL-32`)](../design/tier2-local-scratch-mount.md) — builds on shipped `scratch_dir` to settle device/filesystem verification and restart-surviving scratch policy.
7. [Shorten serial npm and native provisioning lanes on shared prefixes](../design/shared-prefix-launcher-install-concurrency.md) — reduces cold provisioning wall time where lanes still serialize.
8. [Design `yolo` generation and launch-state rollback](../design/yolo-version-rollback.md) — settles how far back rollback reaches and whether agents or individual projects roll back together.
9. [Finalize agent event watcher doorbell and sidecar lifecycle](../design/agent-event-watchers.md) — settles doorbell scope, multi-notch routing, and hot-enabling sidecars on a running keeper.
10. [Build fine-grained per-workspace external MCP tool filtering](../design/external-tool-filtering.md) ([implementation plan](../design/external-tool-filtering-plan.md)) — decided; tasks 1–8 add per-workspace tool/write filtering and mandatory proxy routing.
11. [Add read-only GitHub broker view for public or uncreated repositories](../design/github-broker-public-repo-view.md) ([implementation plan](../design/github-broker-public-repo-view-plan.md)) — decided; tasks `gpr1` and `gpr2`.
12. [Finish default-on idle CPU priority (`yolo-jails.slice`)](../design/background-cpu-priority-plan.md) — decided; tasks `bcp2`–`bcp6` wire Linux slice placement, `yolo check`, and `resource_groups` composition.
13. [Retire baked Neovim default and reconcile docs](../design/baked-editor-preference-plan.md) — decided; tasks `t2`–`t3` remove `VISUAL=nvim` and `vi`/`vim` aliases.
14. [Complete Claude login without TLS interception](../design/claude-login-without-interception-plan.md) — decided; tasks `t1`–`t4` make the managed credential view unconditional and delete interception code.
15. [Finish cross-jail MCP auth sharing (`m1`–`m7`)](../design/mcp-auth-sharing-plan.md) — decided; live Codex sync, refresh scheduler, Linux host sharing, and adapter expansion.
16. [Add keyed sealed-build tool caches and pruning](../design/circleci-style-build-caches.md) — decided; adds pnpm, uv, and Cargo sealed caches plus `yolo stores`/`yolo prune` support.
17. [Build declarative cross-workspace shared data artifacts (`t1`–`t3`)](../design/shared-data-artifacts-plan.md) — decided; hardened extraction, private grants, and native Mac wiring.
18. [Finish computed pack briefings (`t4`–`t5`)](../design/computed-briefings-plan.md) — decided; composition callers, fatal publication, and live scope refresh.
19. [Finish unified workspace home alias slice and graduate (`u16`, `u20`)](../design/unified-workspace-home-plan.md) — decided; closes the last alias slice and retires stale prose.
20. [Complete startup message gallery and ratchet (`smg3`–`smg8`)](../design/startup-message-gallery-plan.md) — decided; captures contrast sets and AST emit-site coverage.
21. [Gate user-defined remote MCP servers behind per-workspace opt-in and approval](../design/workspace-mcp-opt-in.md) — couples server config projection and broker auth admission into one all-or-nothing capability grant across all agent packs.

## Icebox

Longer-horizon architecture, exploratory research, and evergreen reference convention questions parked behind v0.25.0 and v0.26.0.

1. [Filter agent-bundled third-party connectors that piggyback on provider auth](../design/agent-bundled-connector-filtering.md) — exploratory posture and enforcement boundary questions.
2. [Move Claude's footer from `statusLine` into a hooks extension](../research/claude-code-extensions-footer.md) — awaits live interactive Claude look before step 4.
3. [Break the `sudo -u _yolojail` macOS security-session chain](../research/macos-keychain-session.md) — deep macOS Keychain session research and destructive host authorization questions.
4. [Settle `yolo host apply` report-tier exit and next-command conventions](../reference/report-tiers.md) — evergreen reference convention questions for dry-run exit code and `--assert` footer wording.
5. [Settle workspace-skill symlink gitignore placement](../reference/agent-briefings.md) — evergreen reference convention question for where workspace-skill links are ignored.
6. [Settle `macos-user` home-root `host_files` replacement rule](../reference/macos-user-home-tiers.md) — evergreen reference convention question for replacing real home-root files with `host_files` links.
7. [Route deferred asynchronous queued MCP actions into build items](../design/deferred-queued-mcp-actions.md) — queued host execution after core elicitation stabilizes.
8. [Isolate shared jail caches across workspaces and PID namespaces](../design/cache-isolation.md) ([PID-namespace design](../design/cache-pid-namespace.md)) — larger cache-isolation architecture.
9. [Composable sandbox boundaries and standalone Unix toolbox](../design/composable-sandbox-interface.md) ([toolbox design](../design/yolo-as-a-toolbox.md)) — broad post-v0.26 architectural decomposition.
10. [Multi-disk storage tiers and VM-local volumes](../design/storage-tiers.md) ([VM-local volumes](../design/vm-local-volumes.md)) — broader storage and Mac VM filesystem architecture.
11. [Pack-buildable programs and attach-time daemon activation](../design/pack-buildable-programs.md) ([attach daemons](../design/attach-daemon-activation.md)) — secondary pack/daemon capabilities.

## External waits

Hardware-only Mac verification runs, external upstream filings, and historical audit context that cannot close in a Linux jail alone.

1. [Record Mac checks for Claude Keychain at `yolo host` (`kh4`)](../design/claude-keychain-at-host-plan.md#task-kh4-verify-combined-packages-record-mac-checks-and-advance-to-stage-built) — needs Mac host witness before `stage: BUILT`.
2. [Run Mac native notification gallery capture (`M-1` to `M-13`)](../design/approval-experience/native-notification-gallery-plan.md#task-6-mac-capture-run-m-1-to-m-13) — needs interactive macOS desktop capture.
3. [Run two-minute onboarding audit on Mac and Linux (`t11`, `t20`)](../design/anti-slop-and-test-overhaul-plan.md#task-t11-two-minute-onboarding-audit-on-mac-and-linux) — human cold-reader and onboarding pass.
4. [File Apple Virtualization Feedback Assistant report and diagnose libkrun free-page reporting (`m1`–`m3`)](../research/macos-vm-runtime-comparison-plan.md#task-m1-verify-vz-pre-filing-facts-on-macos-and-file-the-feedback-assistant-request) — Mac-only VM benchmark follow-ups.
5. [Record native Apple Container volume-probe results (`t3`)](../research/apple-container-file-cost-plan.md#task-t3-record-the-mac-runners-ac-volume-probe-results-in-5-and-hand-off-to-vm-local-volumes) — needs Mac runner probe output.
6. [Verify host Pi OpenAI Codex auth against `HEAD` (`s3`)](../design/pi-host-openai-auth-plan.md#task-s3-verify-docsdesignpi-host-openai-authmd-against-head-and-advance-stage-to-built) — final verification before `stage: BUILT`.
7. [Finish host-floor update cadence (`hf2`–`hf4`)](../reference/host-floor-update-cadence.md) — probe-first offline guard and process-tree start token.
8. [Historical 2026-12-19 milestone reset census](milestone-reset-audit-2026-12-19.md) — archived disposition ledger for prior queue reconciliation.
9. [Report the stale-base fault to tillr and close the request that raised it](../design/tillr-fault-requests.md) — decided; the repair belongs to tillr, so nothing is built here.
