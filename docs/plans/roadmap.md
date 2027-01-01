---
title: "Roadmap"
status: accepted
tags: [roadmap, priorities, milestones]
summary: "Active v0.25.0 consumer tickets and browser-approval sign-off, v0.26.0 live operation and startup polish, Icebox, and External waits."
vantage:
  status-chip: true
---

# Roadmap

**Reconciled:** 2026-12-27.

Prioritize active consumer bugs and high-leverage daily ergonomics first, then finish the remaining verification gates on the current release before starting the next bounded theme. This page owns release grouping and relative priority; each linked document owns its stage, open questions, decisions, and verification criteria. Shipped v0.23.0 and v0.24.0 work lives in git history.

## v0.25.0: Warm/attach launch speed, consumer tickets, pack ergonomics, and browser-approval sign-off

Finish the remaining `v0.25.0` launch-speed slices, Wave 2 pack/store/scope ergonomics, broker-scope approval UI rework, and verification gates for pack-free HTTP proxies and browser approval trust boundaries. *(Shipped `v0.25.0` slices — warm/attach speed `s1`–`s4`, container boot cache, `YOLO-JAIL-152`, Pi startup warning, `YOLO-JAIL-105`, `YOLO-JAIL-108`, `shared-tree-copy-reuse`, `YOLO-JAIL-167`, and `YOLO-JAIL-160` — are landed on `main`.)*

1. [Support repo-relative source paths in `pack.toml`/`pack.json` (`YOLO-JAIL-155`)](../design/pack-repo-relative-sources.md) ([implementation plan](../design/pack-repo-relative-sources-plan.md)) — decided (`from = "//..."`, explicit TOML `local`/`pack` + `subdir` boundary); core slices landed, closing tasks `rsm1`–`rsm5` cover staged-tree loading, bare-`file://` diagnostics, validation/confinement hardening, store/clone fixes, and CLI `lint`/`footprint` `--repo-root` support.
2. [Reuse the last attach's answers when nothing changed](../design/attach-receipt.md) ([implementation plan](../design/attach-receipt-plan.md)) — decided; `r1`–`r4`, `r6`, and `r8`–`r10` landed; remaining tasks `r5` (real-jail measurement) and `r7` (loaded-packs storage) close the slice.
3. [Wire and test the concurrent startup DAG](../design/concurrent-startup-dag.md) — overlaps independent host launch phases (Region A/B) on the landed `startupDAG` engine.
4. [Add per-store advisory budgets and owner-attributed low-headroom warnings to `yolo stores` (`YOLO-JAIL-133`)](../design/stores-budget-headroom-warning.md) — decided ([`OQ-SB1`](../design/stores-budget-headroom-warning.md#OQ-SB1) & [`OQ-SB2`](../design/stores-budget-headroom-warning.md#OQ-SB2) Option A; [plan](../design/stores-budget-headroom-warning-plan.md)); warns before host storage fills and names which store owns the growth.
5. [Finish live `yolo pack upgrade` coherence (`YOLO-JAIL-88`)](../design/live-pack-upgrade-coherence.md) ([implementation plan](../design/live-pack-upgrade-coherence-plan.md)) — decided (`lpu1`–`lpu4` landed); final task `lpu5` proves companion-files coherence and `--all` refusal end to end.
6. [Surface pack-declared stale worktrees and settle safe opt-in cleanup (`YOLO-JAIL-82`)](../design/pack-worktree-visibility-and-pruning.md) — decided ([`OQ-PW1`](../design/pack-worktree-visibility-and-pruning.md#OQ-PW1) Option A); manifest declaration, `yolo stores` advisory visibility, and opt-in in-jail `yolo prune --pack-worktrees-age` via `internal/worktreereap` are ready to route and build.
7. [Serve adopted `sign_in = "once"` MCP auth tokens back to host agents (`YOLO-JAIL-159`)](../design/host-mcp-auth-delivery.md) ([implementation plan](../design/host-mcp-auth-delivery-plan.md)) — decided ([`OQ-HMA1`](../design/host-mcp-auth-delivery.md#OQ-HMA1) Option A + `live`/`RefreshToken` usability; bare agents out of scope); `HMA-D1` (`01fc17ab6`), `HMA-D4` (`3afae6710`), `ID-23`/fieldset pins (`29680e520`), and core `HMA-D3` pre-launch refresh (`5c78730dc`) landed; remaining tasks `hma1`–`hma3` close the pre-launch pins, `HMA-D2` resident `Sources: []` sessions + `HMA-D3` dead-record cleanup/notices, `live`/`RefreshToken` usability, and the host `oncePoll` per-launch wake socket (`HMA-D5`).
8. [Redesign broker-scope approval prompt UI for human-readable change summaries](../reference/broker-scope-approval-ui.md) — landed (`4e3e567ac`–`7fe7e2e79`); a pure `ScopeChangeSet` model and one human-first renderer serve launch, refusal, `--accept-config-changes`, and `yolo check`, with transition goldens and negative invariants, preserving `AR-D4`, approval triggers, and fail-closed approval records.
9. [Prove pack-free HTTP proxies in a real jail (`t3`)](../design/pack-free-http-proxy-plan.md#task-t3-add-real-jail-end-to-end-integration-test-integrationpackfreehttpproxy_testgo) — final open real-host verification task for the `v0.25.0` pack-free proxy slice (`t1`, `t2`, and `t4` are landed).
10. [Complete real-host and macOS browser-approval trust-boundary sign-off (`bt3`, `bt4`, `bt7`, `bt8`)](../design/approval-experience/browser-trust-boundary-plan.md) — backend (`bt5`) and UI (`bt6`) are landed; real desktop opener and boundary witnesses finish the slice.

## v0.26.0: Live operation and daily UX polish

Select one bounded theme after v0.25.0 ships: zero-restart live operation and JIT pack resolution, or daily wrapper/config/mise ergonomics.

1. [Eliminate `yolo pack install` with JIT pack resolution](../design/jit-pack-resolution.md) — settles offline/missing-commit behavior so launches resolve packs on demand.
2. [Audit and enable zero-restart live operation](../design/zero-restart-live-operation.md) ([implementation plan](../design/zero-restart-live-operation-plan.md)) — decided (`ZRL-D1`–`ZRL-D13`); `s1`, `s2`, and `s9` landed; `s3`, `s5`–`s8`, `s10`–`s13`, and `s4` are draining live policy, effective-config briefings, and additive daemons.
3. [Settle workspace backup placement for `yolo config migrate`](../design/config-migration-backup-location.md) — workspace backups have gone under `.yolo/pre-migrate/` since v0.22.0 without an owner ruling; [`OQ-MB1`](../design/config-migration-backup-location.md#OQ-MB1) decides whether to keep that place or go back to beside the file.
4. [Confirm interactive-shell `mise` shim isolation on `macos-user`](BACKLOG.md#mise-shims-mac-check) — the container half landed in `534a42ff9`; Mac confirmation remains.
5. [Refine non-btrfs Tier-2 local scratch mount (`YOLO-JAIL-32`)](../design/tier2-local-scratch-mount.md) — builds on shipped `scratch_dir` to settle device/filesystem verification and restart-surviving scratch policy ([`OQ-T2S1`](../design/tier2-local-scratch-mount.md#OQ-T2S1)–[`OQ-T2S2`](../design/tier2-local-scratch-mount.md#OQ-T2S2)).
6. [Shorten serial npm and native provisioning lanes on shared prefixes](../design/shared-prefix-launcher-install-concurrency.md) — reduces cold provisioning wall time where lanes still serialize ([`OQ-SPL1`](../design/shared-prefix-launcher-install-concurrency.md#OQ-SPL1)).
7. [Design `yolo` generation and launch-state rollback](../design/yolo-version-rollback.md) — settles how far back rollback reaches and whether agents or individual projects roll back together ([`OQ-RB1`](../design/yolo-version-rollback.md#OQ-RB1)–[`OQ-RB3`](../design/yolo-version-rollback.md#OQ-RB3)).
8. [Finalize agent event watcher doorbell and sidecar lifecycle](../design/agent-event-watchers.md) — settles doorbell scope, multi-notch routing, and hot-enabling sidecars on a running keeper ([`OQ-EW11`](../design/agent-event-watchers.md#OQ-EW11)–[`OQ-EW13`](../design/agent-event-watchers.md#OQ-EW13)).
9. [Gate user-defined remote MCP servers behind per-workspace opt-in and approval](../design/workspace-mcp-opt-in.md) — awaiting Vantage rulings ([`OQ-MCO1`](../design/workspace-mcp-opt-in.md#OQ-MCO1)–[`OQ-MCO4`](../design/workspace-mcp-opt-in.md#OQ-MCO4)); couples server config projection and broker auth admission into one all-or-nothing capability grant across all agent packs.
10. [Build fine-grained per-workspace external MCP tool filtering](../design/external-tool-filtering.md) ([implementation plan](../design/external-tool-filtering-plan.md)) — decided; tasks 1–8 add per-workspace tool/write filtering and mandatory proxy routing.
11. [Add read-only GitHub broker view for public or uncreated repositories](../design/github-broker-public-repo-view.md) ([implementation plan](../design/github-broker-public-repo-view-plan.md)) — decided; tasks `gpr1` and `gpr2`.
12. [Finish default-on idle CPU priority (`yolo-jails.slice`)](../design/background-cpu-priority-plan.md) — decided; tasks `bcp2`–`bcp6` wire Linux slice placement, `yolo check`, and `resource_groups` composition.
13. [Retire baked Neovim default and reconcile docs](../design/baked-editor-preference-plan.md) — decided; tasks `t2`–`t3` remove `VISUAL=nvim` and `vi`/`vim` aliases.
14. [Complete Claude login without TLS interception](../design/claude-login-without-interception.md) ([implementation plan](../design/claude-login-without-interception-plan.md)) — decided (`t1`–`t4` make the managed credential view unconditional and delete interception code; includes open [`OQ-CL3`](../design/claude-login-without-interception.md#OQ-CL3)).
15. [Finish cross-jail MCP auth sharing (`m1`–`m7`)](../design/mcp-auth-sharing-plan.md) — decided; live Codex sync, refresh scheduler, Linux host sharing, and adapter expansion.
16. [Add keyed sealed-build tool caches and pruning](../design/circleci-style-build-caches.md) — decided; adds pnpm, uv, and Cargo sealed caches plus `yolo stores`/`yolo prune` support.
17. [Build declarative cross-workspace shared data artifacts (`t1`–`t3`)](../design/shared-data-artifacts-plan.md) — decided; hardened extraction, private grants, and native Mac wiring.
18. [Finish computed pack briefings (`t4`–`t5`)](../design/computed-briefings-plan.md) — decided; composition callers, fatal publication, and live scope refresh.
19. [Finish unified workspace home alias slice and graduate (`u16`, `u20`)](../design/unified-workspace-home-plan.md) — decided; closes the last alias slice and retires stale prose.
20. [Complete startup message gallery and ratchet (`smg3`–`smg8`)](../design/startup-message-gallery-plan.md) — decided; captures contrast sets and AST emit-site coverage.
21. Add store headroom share and APFS swap visibility — `renderHeadroomWarning` and `yolo stores --json` show the inventoried-versus-total-used share, and darwin lists APFS `VM` swap siblings via `diskutil apfs list -plist`.
22. Add per-workspace `$YOLO_DURABLE_DIR` size visibility — budget warnings, plus `yolo durable ls`/`prune` or opt-in TTL markers.
23. Cache `launch.build_home_overlay` by digest — reuse the overlay on unchanged `seatbelt-self` macOS relaunches, which take 19–22 s today.
24. [Make refusals, actions and long operations readable by agents](../design/goldfish-compliance.md) ([implementation plan](../design/goldfish-compliance-plan.md)) — last in this theme because nothing waits on it; its seven remaining items can land in any order, and storage cleanup stays with its own design.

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
