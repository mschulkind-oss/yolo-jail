---
title: "Roadmap"
status: accepted
tags: [roadmap, priorities, milestones]
summary: "Bounded v0.23.0 stabilization, v0.24.0 host/build/storage work, v0.25.0 coworker approvals, and a fully routed Later backlog."
vantage:
  status-chip: true
---

# Roadmap

**Reconciled:** 2026-12-19.

Ship the current release base before adding broader architecture. Within each release, follow the item order below; source documents own criteria, decisions, and verification gates. Placement is not permission to build, and this document does not change live queue ranks, holds, or the release cutoff.

## Release Overview

| Version | Theme | Count | Ship Boundary |
| :--- | :--- | ---: | :--- |
| v0.23.0 | Stabilization, bounded defects, PMW finish | 11 | Current-tip combined proof; verified PMW integration or explicit whole-slice deferral. |
| v0.24.0 | Predictable host launches, lean builds, bounded storage | 19 | Production caller tests, real batching acceptance, and bounded GC acceptance. |
| v0.25.0 | Scoped sign-in, proxies, browser approvals | 17 | Real-host/jail/macOS boundary proof before mutation graduation. |
| v0.26.0 / Later | Ranked candidates and external witnesses | 134 | Select and size one bounded theme; no blanket release promise. |

Counts are existing open records at the approved census (cursor 469958), not feature estimates or live completion counters. Another 118 records require reconciliation; additional unsized source packets remain visible below.

## v0.23.0: Stabilization and PMW finish

Release atop the 236+ post-v0.22.0 commits, including explicit EC2 fence selection (YOLO-JAIL-127, `cc84f4420`) and the Go batching planner BGB1 (`5b974f71b`). BGB1 is release base, not an open task; effectful batching stays in v0.24.0.

First prove current-tip gates after the landed config/lint repairs. Give each optional defect/PMW slice one bounded repair/review pass; if native PMW proof or convergence fails, explicitly defer the whole unverified slice and its claims before cutting. Reconcile landed pmw2 before pmw3/4; do not reopen its implementation.

1. [Wire verified Podman socket into Seatbelt launches and disclosures (pmw3)](../design/seatbelt-podman-workloads-plan.md#task-pmw3-wire-seatbelt-exact-socket-allowlist-seatbelt-self-launch-call-site-setup-refusals-and-disclosures) · `item-seatbelt-podman-workloads-pmw3`.
2. [Expose Podman workloads in check, stores, and setup docs (pmw4)](../design/seatbelt-podman-workloads-plan.md#task-pmw4-surface-yolo-workloads-in-yolo-check-yolo-stores-and-setup-reference-docs) · `item-seatbelt-podman-workloads-pmw4`.
3. [Prove test-fast and current-tip combined gates after the landed repairs](milestone-reset-audit-2026-12-19.md#heavy-repair-check-test-fast-5) · `heavy-repair-check-test-fast-5`.
4. [Release workspace locks during startup prompts; pin production callers](milestone-reset-audit-2026-12-19.md#item-part-bfa225162ba4369cedf842bb71a775dd4dd71528bedbaa3d90206a292bc533e2) · `item-part-bfa225162ba4369cedf842bb71a775dd4dd71528bedbaa3d90206a292bc533e2`.
5. [Fix guest npm prefix and isolate unrelated program updates (YOLO-JAIL-100)](milestone-reset-audit-2026-12-19.md#item-request-1599942522) · `item-request-1599942522`.
6. [Generate child-safe git-broker URL rewrite rules (YOLO-JAIL-99)](milestone-reset-audit-2026-12-19.md#item-request-1b79115131) · `item-request-1b79115131`.
7. [Surface the real pack staging/load error](milestone-reset-audit-2026-12-19.md#item-request-e96782652f) · `item-request-e96782652f`.
8. [Explain withheld authority and allow.git on git push](milestone-reset-audit-2026-12-19.md#item-request-1c603c5a9d) · `item-request-1c603c5a9d`.
9. [Report git authority errors and deduplicate repository JSON](milestone-reset-audit-2026-12-19.md#item-request-0abe0546a8) · `item-request-0abe0546a8`.
10. [Make history flags and broker diagnosis discoverable](milestone-reset-audit-2026-12-19.md#item-request-8d4902d607) · `item-request-8d4902d607`.
11. [Fix git-broker audit cancellation latch](v0.23-followups.md#git-broker-cancel-latch) · `item-build-git-broker-cancel-latch`.

## v0.24.0: Predictable host launches, builds, and storage

Finish checker and just-in-time host launches before optimizing their shared build path. Keep bounded policy/acceptance together; startup DAG, boot-cache expansion, host-floor cadence, and full storage tiers remain Later.

1. [Add manifest hints and propagate the launcher host OS](../design/host-command-checker-plan.md#task-hch1-add-manifest-hints-and-propagate-the-launcher-host-os) · `item-host-command-checker-hch1`.
2. [Build the zero-side-effect checker and wire its CLI entries](../design/host-command-checker-plan.md#task-hch2-build-the-zero-side-effect-checker-and-wire-its-cli-entries) · `item-host-command-checker-hch2`.
3. [Route the briefing through the live checker](../design/host-command-checker-plan.md#task-hch3-route-the-briefing-through-the-live-checker) · `item-host-command-checker-hch3`.
4. [Converge host launches per kind and retire dropped packs directly](../design/jit-host-launches.md#converge-host-launches-per-kind-and-retire-dropped-packs-directly) · `item-build-jit-host-launch-convergence`.
5. [Reconcile deselected host-floor entries and reclaim old host builds without apply](../design/jit-host-launches.md#reconcile-deselected-host-floor-entries-and-reclaim-old-host-builds-without-apply) · `item-build-host-floor-deselection-gc`.
6. [Ensure only the launched command at host launch and install the rest on first use](../design/jit-host-launches.md#ensure-only-the-launched-command-at-host-launch-and-install-the-rest-on-first-use) · `item-build-jit-host-readiness`.
7. [Record the shipped JIT host launch behavior in the reference docs](../design/jit-host-launches.md#record-the-shipped-jit-host-launch-behavior-in-the-reference-docs) · `item-docs-jit-host-launches-reference`.
8. [Add host-wide singleflight and TTL coalescing for preparation checks](../design/host-launch-coalescing.md#add-host-wide-singleflight-and-ttl-coalescing-for-preparation-checks) · `item-build-host-check-coalescing`.
9. [Add host build slot cap and CPU contention hints](../design/fork-build-dedup-and-git-churn.md#add-host-build-slot-cap-and-cpu-contention-hints) · `item-build-host-slot-cap-and-cpu-hints`.
10. [Pin the remaining production build-slot coalescer caller (t3)](../design/fork-check-concurrency-plan.md#task-t3-wire-checkcoalescer-into-buildpool--advancepool-and-pin-production-call-sites) · `item-fork-check-concurrency-t3`.
11. [Run batched Go builds with ordered locks and confined admission (bgb2)](../design/batched-go-fork-builds-plan.md#task-bgb2-effectful-batched-build-runner-with-multi-lock-ordering-and-confined-per-program-admission) · `item-batched-go-fork-builds-bgb2`.
12. [Wire batching into buildPool and pack build; pin callers (bgb3)](../design/batched-go-fork-builds-plan.md#task-bgb3-wire-go-build-batching-into-buildpool-and-yolo-pack-build-with-call-site-tests) · `item-batched-go-fork-builds-bgb3`.
13. [Cut measured launch gaps and move housekeeping off the critical path](v0.23-followups.md#launch-unspanned-gaps-and-housekeeping) · `item-build-launch-gaps-and-housekeeping`.
14. [Cache/overlap fresh skills and parallelize measured host-floor probes](v0.23-followups.md#fresh-skills-and-host-apply-floor-perf) · `item-build-fresh-skills-and-host-floor-perf`.
15. [Stage pack trees, host-floor, and setups with Linux FICLONE fallback](milestone-reset-audit-2026-12-19.md#item-request-a931e374d8) · `item-request-a931e374d8`.
16. [Bound capture retention in store-GC (GC-D3)](milestone-reset-audit-2026-12-19.md#item-part-5bc09e93e9f1079a31391ea3ff6ca19324e59fcab0d848ed750fffba40209c10) · `item-part-5bc09e93e9f1079a31391ea3ff6ca19324e59fcab0d848ed750fffba40209c10`.
17. [Prune pack-tree checkouts only after reference checks](milestone-reset-audit-2026-12-19.md#item-part-8cb3883a1e73582174144ab07ab0660378b0425f98f7bd5f9acb1514fbf2e152) · `item-part-8cb3883a1e73582174144ab07ab0660378b0425f98f7bd5f9acb1514fbf2e152`.
18. [Bound allowlisted caches by size and recency](milestone-reset-audit-2026-12-19.md#item-part-8871eb43d4fa5dad1fe67350f6d0ed4eb4b1491a6f7102ff48fd6765a6369342) · `item-part-8871eb43d4fa5dad1fe67350f6d0ed4eb4b1491a6f7102ff48fd6765a6369342`.
19. [Prove end-to-end store-GC acceptance and finish reference docs (t7)](../design/automatic-store-gc-plan.md#task-t7-end-to-end-acceptance-tests-and-shipped-reference-documentation) · `item-automatic-store-gc-t7`.

## v0.25.0: Scoped coworker sign-in and browser approvals

Finish workspace-scoped sign-in and proxy closure, then elicitation and browser mutation. Keep real read-only/desktop witnesses with the backend/UI chain; queued actions, connector filtering, expanded auth sharing, and the in-jail elicitation doorway remain Later.

1. [Add host-only `yolo auth logout`](../design/generalized-service-sign-in-plan.md#task-t1-add-host-only-yolo-auth-logout) · `item-generalized-service-sign-in-t1`.
2. [Wire `yolo allow`/`yolo request auth_services` and workspace approval-gate persistence](../design/generalized-service-sign-in-plan.md#task-t2-wire-yolo-allowyolo-request-auth_services-and-workspace-approval-gate-persistence) · `item-generalized-service-sign-in-t2`.
3. [Wire `pack-brokers-http` `auth_service` consumer binding](../design/generalized-service-sign-in-plan.md#task-t3-wire-pack-brokers-http-auth_service-consumer-binding) · `item-generalized-service-sign-in-t3`.
4. [Migrate existing `sign_in = "once"` MCP servers to default-off per-workspace grants](../design/generalized-service-sign-in-plan.md#task-t4-migrate-existing-sign_in--once-mcp-servers-to-default-off-per-workspace-grants) · `item-generalized-service-sign-in-t4`.
5. [Wire live grant revocation, non-header MCP fallback disclosure, and cross-workspace isolation tests](../design/generalized-service-sign-in-plan.md#task-t5-wire-live-grant-revocation-non-header-mcp-fallback-disclosure-and-cross-workspace-isolation-tests) · `item-generalized-service-sign-in-t5`.
6. [Reconcile Apple Container setup parity and honest launch notice (`PFHP-D8`)](../design/pack-free-http-proxy-plan.md#task-t1-reconcile-apple-container-setup-parity-and-honest-launch-notice-pfhp-d8) · `item-pack-free-http-proxy-t1`.
7. [Pin launch-gate, namespace-isolation, combined-mode, and CLI tests (`PFHP-D7`)](../design/pack-free-http-proxy-plan.md#task-t2-pin-launch-gate-namespace-isolation-combined-mode-and-cli-tests-pfhp-d7) · `item-pack-free-http-proxy-t2`.
8. [Prove pack-free proxy behavior in a real jail (t3)](../design/pack-free-http-proxy-plan.md#task-t3-add-real-jail-end-to-end-integration-test-integrationpackfreehttpproxy_testgo) · `item-pack-free-http-proxy-t3`.
9. [Finish pack-free proxy reference documentation (t4)](../design/pack-free-http-proxy-plan.md#task-t4-update-evergreen-reference-docs-loophole-systemmd-and-user-configmd) · `item-pack-free-http-proxy-t4`.
10. [Add typed-form and URL elicitation to the browser queue](../design/generic-mcp-elicitation.md#add-typed-form-and-url-elicitation-to-the-browser-queue) · `item-gme-browser-ui`.
11. [Add host MCP proxy mediation for server elicitations](../design/generic-mcp-elicitation.md#add-host-mcp-proxy-mediation-for-server-elicitations) · `item-gme-mcp-proxy`.
12. [Prove read-only boundary on real host, jail, and macOS (bt3)](../design/approval-experience/browser-trust-boundary-plan.md#task-bt3-real-host-real-jail-and-macos-read-only-boundary-verification-t1-t2-t11-mounted-view-t12-yolo-host-run) · `item-approval-experience-browser-trust-boundary-bt3`.
13. [Verify the real desktop opener (bt4)](../design/approval-experience/browser-trust-boundary-plan.md#task-bt4-real-desktop-opener-check-l4) · `item-approval-experience-browser-trust-boundary-bt4`.
14. [Build decision backend with view digests and nonces (bt5)](../design/approval-experience/browser-trust-boundary-plan.md#task-bt5-decision-backend--view-digest-nonces-post-apidecision-and-unit-tests-t14t20) · `item-approval-experience-browser-trust-boundary-bt5`.
15. [Build decision UI and browser tests (bt6)](../design/approval-experience/browser-trust-boundary-plan.md#task-bt6-decision-ui-and-browser-tests-t16-ui-half) · `item-approval-experience-browser-trust-boundary-bt6`.
16. [Prove mutation gates in real jail and macOS (bt7)](../design/approval-experience/browser-trust-boundary-plan.md#task-bt7-real-jail-and-macos-mutation-gate-verification-t21) · `item-approval-experience-browser-trust-boundary-bt7`.
17. [Record final boundary evidence and graduate the design (bt8)](../design/approval-experience/browser-trust-boundary-plan.md#task-bt8-record-final-evidence-and-graduate-the-design) · `item-approval-experience-browser-trust-boundary-bt8`.

## v0.26.0 / Later: Ranked backlog and external witnesses

Choose one bounded theme after v0.24.0 experience. This is a parking order, not a 134-item v0.26.0 commitment. SandVault/HN, broad runtime/storage architecture, and unsized designs wait here; source gates still apply.

1. [YOLO-JAIL-94 Preserve loopholes/ when staging a local pack's committed branch tip](milestone-reset-audit-2026-12-19.md#item-request-01fcc3f3e6) · `item-request-01fcc3f3e6`.
2. [YOLO-JAIL-58 Run the YOLO-JAIL-58 git-fixture tests green and fix any failure](milestone-reset-audit-2026-12-19.md#item-part-ee2e1ee5e0a9821dfdb041b2adc43d013f161d25c962ba8c082c312b0617d2e6) · `item-part-ee2e1ee5e0a9821dfdb041b2adc43d013f161d25c962ba8c082c312b0617d2e6`.
3. [Isolate patch failures/unrelated builds and refresh stale patch branches (YOLO-JAIL-58)](milestone-reset-audit-2026-12-19.md#item-request-c7c21efc6d) · `item-request-c7c21efc6d`.
4. [CircleCI-style keyed build caches and extra tool caches for sealed builds](../design/circleci-style-build-caches.md) · `item-design-design-circleci-style-build-caches`.
5. [YOLO-JAIL-38 Bound ~/.local/share/yolo-jail/{cache,captures,host-floor,packs} growth (~286+ GiB unpruned)](milestone-reset-audit-2026-12-19.md#item-request-4589cf57c6) · `item-request-4589cf57c6`.
6. [YOLO-JAIL-11 Per-program opt-out from host_wrappers; quiet wrapper output](milestone-reset-audit-2026-12-19.md#item-request-2dd7da3159) · `item-request-2dd7da3159`.
7. [YOLO-JAIL-32 Provide dedicated non-btrfs Tier-2 local scratch mount (TILLR_SCRATCH_DIR) and ionice in jail](milestone-reset-audit-2026-12-19.md#item-request-5a0a486aeb) · `item-request-5a0a486aeb`.
8. [YOLO-JAIL-97 (1/4): Map CURRENT=evergreen in .vantage.toml, fix DECIDED ref docs, retire graduated design docs](milestone-reset-audit-2026-12-19.md#item-request-d58d10c5e1) · `item-request-d58d10c5e1`.
9. [Workspace launch lock: report holder PID/command/phase/TTY and avoid holding lock across interactive prompts](milestone-reset-audit-2026-12-19.md#item-request-ee6ab4b365) · `item-request-ee6ab4b365`.
10. [YOLO-JAIL-97 (2b/4): Graduate docs/design/confinement-mode-strategies.md per CMS-D4](milestone-reset-audit-2026-12-19.md#item-request-e4b57d82b2) · `item-request-e4b57d82b2`.
11. [Surface unmet precondition reason when macosUserPreflight declines fork builds or auto-capture](milestone-reset-audit-2026-12-19.md#item-part-6c88f9bdf1ab862cf1efad66e5a8906419a14a8f7bd17c4d22f624fcc9bb86c3) · `item-part-6c88f9bdf1ab862cf1efad66e5a8906419a14a8f7bd17c4d22f624fcc9bb86c3`.
12. [Fix seatbelt-self home workspace skipping fork builds & auto-capture (mode-aware macosUserPreflight)](milestone-reset-audit-2026-12-19.md#item-request-615e2bdff1) · `item-request-615e2bdff1`.
13. [Generic MCP Form and URL Elicitation Across Host Approvals and MCP Proxies](../design/generic-mcp-elicitation.md) · `item-design-design-generic-mcp-elicitation`.
14. [Emit concise success output and error-only post-write check for yolo config set/add/unset](milestone-reset-audit-2026-12-19.md#item-part-09fdbc07747633ba791bf35ec5d1fbad1c5743baa9f265e284bd9f2069e9eeab) · `item-part-09fdbc07747633ba791bf35ec5d1fbad1c5743baa9f265e284bd9f2069e9eeab`.
15. [Clean up noisy and contradictory output of yolo config set/add/unset](milestone-reset-audit-2026-12-19.md#item-request-dd46e74bba) · `item-request-dd46e74bba`.
16. [Document high-RAM btrfs ephemeral_storage=tmpfs guidance and add yolo check hint](milestone-reset-audit-2026-12-19.md#item-part-99f019d0dba863a74643c7a5f334cc1c30f4f19f1c2db5a0caedd12914d5c498) · `item-part-99f019d0dba863a74643c7a5f334cc1c30f4f19f1c2db5a0caedd12914d5c498`.
17. [Audit cache/captures/image GC gaps and high-RAM ephemeral_storage=tmpfs guidance (YOLO-JAIL-21)](milestone-reset-audit-2026-12-19.md#item-request-0bd8e58433) · `item-request-0bd8e58433`.
18. [Combined verification and stage advancement](milestone-reset-audit-2026-12-19.md#item-boundary-broker-p4) · `item-boundary-broker-p4`.
19. [Add pnpm, uv, and Cargo caches to sealed builds](../design/circleci-style-build-caches.md#add-pnpm-uv-and-cargo-caches-to-sealed-builds) · `item-build-sealed-extra-tool-caches`.
20. [Add inventory and pruning for keyed build caches](../design/circleci-style-build-caches.md#add-inventory-and-pruning-for-keyed-build-caches) · `item-build-keyed-cache-stores-and-prune`.
21. [Add flake-hashed store-path cache for the image copier](../design/copier-cache-and-housekeeping-handoff.md#5-queue-hand-off) · `item-build-copier-store-path-cache`.
22. [Move container housekeeping slot after jail readiness](../design/copier-cache-and-housekeeping-handoff.md#5-queue-hand-off) · `item-build-housekeeping-post-ready-handoff`.
23. [Overlap independent host launch phases in a concurrent startup DAG](../design/concurrent-startup-dag.md) · `item-design-design-concurrent-startup-dag`.
24. [Live sync between running Codex jails : watch, adopt, propagate](../design/mcp-auth-sharing-plan.md#task-m1-live-sync-between-running-codex-jails--watch-adopt-propagate) · `item-mcp-auth-sharing-m1`.
25. [Per-agent refresh scheduler, dead record handling, and agents readout in yolo mcp-auth status](../design/mcp-auth-sharing-plan.md#task-m2-per-agent-refresh-scheduler-dead-record-handling-and-agents-readout-in-yolo-mcp-auth-status) · `item-mcp-auth-sharing-m2`.
26. [Linux yolo host Codex sharing and mcp_sign_in_store config key](../design/mcp-auth-sharing-plan.md#task-m3-linux-yolo-host-codex-sharing-and-mcp_sign_in_store-config-key) · `item-mcp-auth-sharing-m3`.
27. [User-wide mcp_sign_in = "once" opt-in and oauth.client_secret_command](../design/mcp-auth-sharing-plan.md#task-m4-user-wide-mcp_sign_in--once-opt-in-and-oauthclient_secret_command) · `item-mcp-auth-sharing-m4`.
28. [Additional lock protocols (proper-lockfile, mkdir-heartbeat) and opencode + pi store adapters](../design/mcp-auth-sharing-plan.md#task-m5-additional-lock-protocols-proper-lockfile-mkdir-heartbeat-and-opencode--pi-store-adapters) · `item-mcp-auth-sharing-m5`.
29. [Compose pack-delivered MCP auth bundle scopes (m6)](../design/mcp-auth-sharing-plan.md#task-m6-pack-delivered-bundle-scope-composition-oq-ma2) · `item-mcp-auth-sharing-m6`.
30. [Update reference and user docs for MCP auth sharing](../design/mcp-auth-sharing-plan.md#task-m7-update-reference-and-user-docs-for-mcp-auth-sharing) · `item-mcp-auth-sharing-m7`.
31. [Transparent Flapboard proxy: measured support and remaining integration](../design/flapboard-transparent-proxy-handoff.md) · `item-design-design-flapboard-transparent-proxy-handoff`.
32. [Flapboard auth-injecting loophole and setup-scoped environment variables](../design/flapboard-auth-loophole-and-setup-scoped-env.md) · `item-design-design-flapboard-auth-loophole-and-setup-scoped-env`.
33. [Route deferred MCP action rulings into build items](../design/deferred-queued-mcp-actions.md#route-deferred-mcp-action-rulings-into-build-items) · `item-design-deferred-queued-mcp-actions`.
34. [Fine-grained per-workspace filtering for external MCP tools and writes](../design/external-tool-filtering.md) · `item-design-external-tool-filtering`. Settled ([OQ-EF1](../design/external-tool-filtering.md#OQ-EF1)–[OQ-EF5](../design/external-tool-filtering.md#OQ-EF5), [`EF-D1`](../design/external-tool-filtering.md#EF-D1)–[`EF-D7`](../design/external-tool-filtering.md#EF-D7)); [Tasks 1–8](../design/external-tool-filtering-plan.md#tasks) specify the pending implementation (evaluator, config tables, pack defaults, editing verbs, host gate and disclosure, proxy enforcement and ask lifecycle, mandatory launch proxy routing with direct credential retirement, and end-to-end integration proof).
35. [Claude's sign-ins in a Mac's Keychain at yolo host: edit one entry of Claude's own item, or leave it alone](../design/claude-keychain-at-host.md) · `item-design-design-claude-keychain-at-host`.
36. [Verify combined packages, record Mac checks, and advance to `stage: BUILT`](../design/claude-keychain-at-host-plan.md#task-kh4-verify-combined-packages-record-mac-checks-and-advance-to-stage-built) · `item-claude-keychain-at-host-kh4`.
37. [Copilot's keychain, from a jail: a Secret Service inside, the real keychain outside](../design/keychain-from-a-jail.md) · `item-design-design-keychain-from-a-jail`.
38. [Add fail-closed boot artifact digest cache for launch_dir and ca_bundle](milestone-reset-audit-2026-12-19.md#item-part-8685c3fabd3f234f729798c96587350fac0aa03dc2ff82fe5800a17d5c0b53f7) · `item-part-8685c3fabd3f234f729798c96587350fac0aa03dc2ff82fe5800a17d5c0b53f7`.
39. [Add boot pack sharing and convergent artifact caching](../design/container-boot-and-teardown-perf.md#add-boot-pack-sharing-and-convergent-artifact-caching) · `item-build-container-boot-artifact-cache`.
40. [Finish artifact pre-copy validation and tar.zst alignment (t1)](../design/shared-data-artifacts-plan.md#task-t1-core-host-artifact-store-hardened-extraction-trust-classification-and-fail-closed-cow-slice-1) · `item-shared-data-artifacts-t1`.
41. [Finish private artifact grants and storage tier roots (t2)](../design/shared-data-artifacts-plan.md#task-t2-config-schema-tier-roots-and-private-artifact-approval-integration-slice-2) · `item-shared-data-artifacts-t2`.
42. [Finish automatic artifact broker/pins and native Mac wiring (t3)](../design/shared-data-artifacts-plan.md#task-t3-host-artifact-broker-jail-mounts-yolo-artifacts-cli-and-yolo-storesyolo-prune-integration-slice-3) · `item-shared-data-artifacts-t3`.
43. [Completed the github-broker public-repository design](../design/github-broker-public-repo-view.md) · `item-design-github-broker-public-repo-view`. [Tasks `gpr1` then `gpr2`](../design/github-broker-public-repo-view-plan.md) specify the pending implementation; document triage must declare them as separate runnable build items.
44. [Route host pre-staging and fresh-launch phases through the startup DAG](../design/concurrent-startup-dag.md#route-host-pre-staging-and-fresh-launch-phases-through-the-startup-dag) · `item-build-startup-dag-wiring`.
45. [Test concurrent startup DAG overlap, refusal precedence, and cancellation](../design/concurrent-startup-dag.md#test-concurrent-startup-dag-overlap-refusal-precedence-and-cancellation) · `item-test-startup-dag-concurrency`.
46. [Mac capture run, M-1 to M-13](../design/approval-experience/native-notification-gallery-plan.md#task-6-mac-capture-run-m-1-to-m-13) · `item-approval-experience-native-notification-gallery-6`.
47. [Route shared cache PID-namespace design into build items](../design/cache-pid-namespace.md#route-shared-cache-pid-namespace-design-into-build-items) · `item-design-cache-pid-namespace`.
48. [Ordinary jail caches must not be a writable free-for-all](../design/cache-isolation.md) · `item-design-design-cache-isolation`.
49. [Implement pure idle-slice planner, yolo-jails.slice realization, warm fast path, and read-only probe](../design/background-cpu-priority-plan.md#task-bcp2-implement-pure-idle-slice-planner-yolo-jailsslice-realization-warm-fast-path-and-read-only-probe) · `item-background-cpu-priority-bcp2`.
50. [Wire unmapped Linux Podman placement, degradation disclosures, live-apply next-restart, and macOS parity warnings](../design/background-cpu-priority-plan.md#task-bcp3-wire-unmapped-linux-podman-placement-degradation-disclosures-live-apply-next-restart-and-macos-parity-warnings) · `item-background-cpu-priority-bcp3`.
51. [Add read-only CPU priority status to yolo check](../design/background-cpu-priority-plan.md#task-bcp4-add-read-only-cpu-priority-status-to-yolo-check) · `item-background-cpu-priority-bcp4`.
52. [Implement mapped resource_groups composition (Option A)](../design/background-cpu-priority-plan.md#task-bcp5-implement-mapped-resource_groups-composition-option-a) · `item-background-cpu-priority-bcp5`.
53. [Update config reference, user guide, and graduate background-cpu-priority.md](../design/background-cpu-priority-plan.md#task-bcp6-update-config-reference-user-guide-and-graduate-background-cpu-prioritymd) · `item-background-cpu-priority-bcp6`.
54. [YOLO-JAIL-105 Support live in-jail rebuild/override of source-built pack programs without launch shim clobbering](milestone-reset-audit-2026-12-19.md#item-request-101ad80c2e) · `item-request-101ad80c2e`.
55. [Remove `VISUAL=nvim` and `vi`/`vim` aliases and add one-time no-editor launch disclosure](../design/baked-editor-preference-plan.md#task-t2-remove-visualnvim-and-vivim-aliases-and-add-one-time-no-editor-launch-disclosure) · `item-baked-editor-preference-t2`.
56. [Reconcile embedded texts, goldens, `AGENTS.md`, and reference docs](../design/baked-editor-preference-plan.md#task-t3-reconcile-embedded-texts-goldens-agentsmd-and-reference-docs) · `item-baked-editor-preference-t3`.
57. [Slice 3, the alias set](../design/unified-workspace-home-plan.md#task-u16-slice-3-the-alias-set) · `item-unified-workspace-home-u16`.
58. [muse-planner delivers into pi's state folder without a gate](milestone-reset-audit-2026-12-19.md#item-request-8e6cf25cbe) · `item-request-8e6cf25cbe`.
59. [YOLO-JAIL-53 macOS seatbelt-self: allow in-sandbox memory/RSS inspection (ps](milestone-reset-audit-2026-12-19.md#item-idea-9b34c6ba1a) · `item-idea-9b34c6ba1a`.
60. [YOLO-JAIL-26 Phase 2: cgroup-bound self-profiling telemetry loophole (telemetry = "self")](milestone-reset-audit-2026-12-19.md#item-request-5821cf1be75) · `item-request-5821cf1be75`.
61. [Detect local git lock-file fetch failures and emit Happy Path cleanup message](milestone-reset-audit-2026-12-19.md#item-part-de645f3ab2c9b57f804e821528bf005ed29dd4e0cc69dbc33d3b97c12aaa9937) · `item-part-de645f3ab2c9b57f804e821528bf005ed29dd4e0cc69dbc33d3b97c12aaa9937`.
62. [YOLO-JAIL-51 Emit macos_user.build_plan child spans for perf attribution](milestone-reset-audit-2026-12-19.md#item-request-e8fb2a1f9c) · `item-request-e8fb2a1f9c`.
63. [Other host daemons never call MarkStartupTraceReady, so their service.startup span stays open until exit](milestone-reset-audit-2026-12-19.md#item-request-4462d8529f) · `item-request-4462d8529f`.
64. [Isolate unrelated scopes.* validation errors during live git/github broker reloads](milestone-reset-audit-2026-12-19.md#item-request-f8083e220b) · `item-request-f8083e220b`.
65. [Retire the stale prose and graduate the design](../design/unified-workspace-home-plan.md#task-u20-retire-the-stale-prose-and-graduate-the-design) · `item-unified-workspace-home-u20`.
66. [Composable sandbox boundaries : delegating the wall without unifying the config](../design/composable-sandbox-interface.md) · `item-design-design-composable-sandbox-interface`.
67. [yolo as a toolbox : standalone Unix utilities that compose into the whole](../design/yolo-as-a-toolbox.md) · `item-design-design-yolo-as-a-toolbox`.
68. [Two-minute onboarding audit on Mac and Linux](../design/anti-slop-and-test-overhaul-plan.md#task-t11-two-minute-onboarding-audit-on-mac-and-linux) · `item-anti-slop-and-test-overhaul-t11`.
69. [Cold-reader pass and graduation](../design/anti-slop-and-test-overhaul-plan.md#task-t20-cold-reader-pass-and-graduation) · `item-anti-slop-and-test-overhaul-t20`.
70. [A pack's own tool, built from its own tree: one more source for the fork route's build act](../design/pack-buildable-programs.md) · `item-design-design-pack-buildable-programs`.
71. [Git sourced skills and AWS: follow-up verification](git-skills-aws-verification.md) · `item-design-plans-git-skills-aws-verification`.
72. [A later profile can start its daemon without restarting the jail](../design/attach-daemon-activation.md) · `item-design-design-attach-daemon-activation`.
73. [Where a VM jail keeps the folders only it uses, and why they should stop crossing to the Mac](../design/vm-local-volumes.md) · `item-design-design-vm-local-volumes`.
74. [Claude Code's hooks modules: moving yolo's Claude footer from a status-line command into an extension](../research/claude-code-extensions-footer.md) · `item-design-research-claude-code-extensions-footer`.
75. [Installing and managing Claude Code mods in yolo, compared with what yolo built for pi extensions](../research/claude-code-mods-management.md) · `item-design-research-claude-code-mods-management`.
76. [herdr image paste in a jail: herdr types a host path the jail cannot see](../research/herdr-image-paste.md) · `item-design-research-herdr-image-paste`.
77. [One workspace across several disks, seen as one tree](../design/storage-tiers.md) · `item-design-design-storage-tiers`.
78. [Claude OAuth interposition : one hostname, one grant, and why there is still a file](../reference/claude-oauth-interposition.md) · `item-design-reference-claude-oauth-interposition`.
79. [Verify `docs/design/pi-host-openai-auth.md` against HEAD and advance stage to `BUILT`](../design/pi-host-openai-auth-plan.md#task-s3-verify-docsdesignpi-host-openai-authmd-against-head-and-advance-stage-to-built) · `item-pi-host-openai-auth-s3`.
80. [Codex's background service: what it is, why it hid GPT-6.1 Sol, and what it means for yolo](../research/codex-background-service.md) · `item-design-research-codex-background-service`.
81. [Implement probe-first offline guard and clock-free pre-launch refresh in `internal/hostfloor`](../reference/host-floor-update-cadence.md#probe-before-expensive-acts) · `item-host-floor-update-cadence-hf2`.
82. [Implement the process-tree start token and wire check phase and nesting through `internal/cli`](../reference/host-floor-update-cadence.md#the-host-start-and-start-token) · `item-host-floor-update-cadence-hf3`.
83. [Remove obsolete integration stamp aging, verify combined packages, and advance docs to `stage: BUILT`](../reference/host-floor-update-cadence.md#decision-ledger) · `item-host-floor-update-cadence-hf4`.
84. [Build bounded read-only Git baseline reader and baseline pane resolver](milestone-reset-audit-2026-12-19.md#item-part-2dea14f9c39cb16372691f2539ed806fcebfa5e85be9414626a0190b1f09c7e2) · `item-part-2dea14f9c39cb16372691f2539ed806fcebfa5e85be9414626a0190b1f09c7e2`.
85. [Build self-contained static HTML gallery generator, template, and TestWriteGallery](milestone-reset-audit-2026-12-19.md#item-part-f4e88946d3047a5e9fd3b55f67e6b88f7c6713758ff07f931e5904257e1769df) · `item-part-f4e88946d3047a5e9fd3b55f67e6b88f7c6713758ff07f931e5904257e1769df`.
86. [Add embedded no-build search, filters, pane selection, and side-by-side comparison UI](milestone-reset-audit-2026-12-19.md#item-part-fc848f34f89cacfefd01d6bfc5bc2fae84f246b07f9bfd466f45451fa86b8c70) · `item-part-fc848f34f89cacfefd01d6bfc5bc2fae84f246b07f9bfd466f45451fa86b8c70`.
87. [Add `just dev-messages` baseline validation, compare-mode check, generation, and loopback server](milestone-reset-audit-2026-12-19.md#item-part-f162c55f57ce3419d7fb9d5a15ff80d875b54b2f2b86cade8e59917a558fa692) · `item-part-f162c55f57ce3419d7fb9d5a15ff80d875b54b2f2b86cade8e59917a558fa692`.
88. [Capture the Stage 1 scope-prompt trio in `internal/cli/run`](../design/startup-message-gallery-plan.md#task-smg3-capture-the-stage-1-scope-prompt-trio-in-internalclirun) · `item-startup-message-gallery-smg3`.
89. [Capture the Stage 2 contrast set across `cli/run`, `entrypoint`, and `progress`](../design/startup-message-gallery-plan.md#task-smg5-capture-the-stage-2-contrast-set-across-clirun-entrypoint-and-progress) · `item-startup-message-gallery-smg5`.
90. [Implement AST emit-site census, coverage page, computed findings, and first `Run`-level narrative](../design/startup-message-gallery-plan.md#task-smg6-implement-ast-emit-site-census-coverage-page-computed-findings-and-first-run-level-narrative) · `item-startup-message-gallery-smg6`.
91. [Build the gallery coverage ratchet and widen boot-log coverage (smg7)](../design/startup-message-gallery-plan.md#task-smg7-implement-stage-4-domain-ratchet-coverage-gate-oq-smg1-option-b-boot-log-widening-and-gallery-index) · `item-startup-message-gallery-smg7`.
92. [Verify combined suite, acceptance scenarios, and advance design docs to `stage: BUILT`](../design/startup-message-gallery-plan.md#task-smg8-verify-combined-suite-acceptance-scenarios-and-advance-design-docs-to-stage-built) · `item-startup-message-gallery-smg8`.
93. [Notch convergence : one code path per concern, and the loopback services that assumed a boundary](notch-convergence.md) · `item-design-plans-notch-convergence`.
94. [Composition callers and fatal publication](../design/computed-briefings-plan.md#task-t4-composition-callers-and-fatal-publication) · `item-computed-briefings-t4`.
95. [Live scope refresh and delivery](../design/computed-briefings-plan.md#task-t5-live-scope-refresh-and-delivery) · `item-computed-briefings-t5`.
96. [Compare native Mac VM workload performance without yolo](../research/macos-vm-runtime-comparison.md) · `item-design-research-macos-vm-runtime-comparison`.
97. [Verify VZ pre-filing facts on macOS and file the Feedback Assistant request](../research/macos-vm-runtime-comparison-plan.md#task-m1-verify-vz-pre-filing-facts-on-macos-and-file-the-feedback-assistant-request) · `item-research-macos-vm-runtime-comparison-m1`.
98. [Diagnose why libkrun 1.19.0 free page reporting returned no memory on macOS](../research/macos-vm-runtime-comparison-plan.md#task-m2-diagnose-why-libkrun-1190-free-page-reporting-returned-no-memory-on-macos) · `item-research-macos-vm-runtime-comparison-m2`.
99. [Record remaining follow-up outcomes in the research doc and close this plan](../research/macos-vm-runtime-comparison-plan.md#task-m3-record-remaining-follow-up-outcomes-in-the-research-doc-and-close-this-plan) · `item-research-macos-vm-runtime-comparison-m3`.
100. [Running yolo on OrbStack without a Docker backend: podman inside an OrbStack Linux machine](../research/orbstack-as-a-podman-host.md) · `item-design-research-orbstack-as-a-podman-host`.
101. [Record native volume-probe results and hand off to VM-local volumes (t3)](../research/apple-container-file-cost-plan.md#task-t3-record-the-mac-runners-ac-volume-probe-results-in-5-and-hand-off-to-vm-local-volumes) · `item-research-apple-container-file-cost-t3`.
102. [Claude login without interception: share the grant, not the file](../design/claude-login-without-interception.md) · `item-design-design-claude-login-without-interception`.
103. [Make the credential view unconditional; remove switch and jail bridge (t1)](../design/claude-login-without-interception-plan.md#task-t1-remove-the-temporary-credential-view-switch-and-jail-bridge-make-jail-credential-views-unconditional-and-cut-over-yolo-host----claude-to-the-managed-view-by-default-t1-does-not-remove-interception-tasks-t2-and-t3-do-that-cl-d2-cl-d10-cl-d22-oq-ci1) · `item-claude-login-without-interception-t1`.
104. [Remove OAuth terminator, CA minting, and interception-only broker code (t2)](../design/claude-login-without-interception-plan.md#task-t2-delete-oauth-terminator-ca-minting-and-interception-only-broker-code-cl-d2-cl-d7) · `item-claude-login-without-interception-t2`.
105. [Remove interception fields from the loophole framework (t3)](../design/claude-login-without-interception-plan.md#task-t3-delete-intercepts-broker_ip-and-ca_cert-from-the-loophole-framework-cl-d7) · `item-claude-login-without-interception-t3`.
106. [Graduate the login docs and update the user guide (t4)](../design/claude-login-without-interception-plan.md#task-t4-graduate-docs-close-oq-nc2-and-update-user-guide-oq-cl1-cl-d7) · `item-claude-login-without-interception-t4`.
107. [Answer 1 review comments on Plan: the GitHub work kinds, after repository binding](milestone-reset-audit-2026-12-19.md#item-comments-github-write-scopes-plan-1) · `item-comments-github-write-scopes-plan-1`.
108. [Design: rollback to previous working yolo-jail generation or past launch state](milestone-reset-audit-2026-12-19.md#item-request-be843dafc8) · `item-request-be843dafc8`.
109. [Emit preparation.build trace span attributes and restore build-jail log headers](milestone-reset-audit-2026-12-19.md#item-part-a5c8df8cad1a6aee1d6de97a6cb30c776b5e181d5e9c405d78904ec7b5247db2) · `item-part-a5c8df8cad1a6aee1d6de97a6cb30c776b5e181d5e9c405d78904ec7b5247db2`.
110. [Print exact old->new diff fields on every fork/extension/pack-tree rebuild + fix pack-tree double-build and retry backoff](milestone-reset-audit-2026-12-19.md#item-request-197c20a202) · `item-request-197c20a202`.
111. [Investigate non-fatal AC-PARITY #2 DOES NOT HOLD in integration/applecontainerparity_test.go](milestone-reset-audit-2026-12-19.md#item-part-2ed1e5d8edcbb1070f567c2f55105343ae9a798f86f1b8af572921e67f183f29) · `item-part-2ed1e5d8edcbb1070f567c2f55105343ae9a798f86f1b8af572921e67f183f29`.
112. [Fix Apple Container parity test assertions in integration/applecontainerkeeper_test.go (lines 755, 788, 932)](milestone-reset-audit-2026-12-19.md#item-request-17e13e1ac1) · `item-request-17e13e1ac1`.
113. [Triage and fix remaining 18 macos-user nightly CI failures from run 48006007221](milestone-reset-audit-2026-12-19.md#item-part-54fdfce9c6c4034511fd64c3ac04190f450fe78cfbe9a1f0cfc28c0c4ac55451) · `item-part-54fdfce9c6c4034511fd64c3ac04190f450fe78cfbe9a1f0cfc28c0c4ac55451`.
114. [Fix remaining macos-user nightly failures and keeper wording drift](milestone-reset-audit-2026-12-19.md#item-request-563961bd59) · `item-request-563961bd59`.
115. [Retire 2026-12-08 Mac runner reboot and parity lab report and repoint inbound link](milestone-reset-audit-2026-12-19.md#item-part-6535f05fec5b7910a5bbea6e4b33bef0b64f9af78b25d6376fda5dee3fc8692d) · `item-part-6535f05fec5b7910a5bbea6e4b33bef0b64f9af78b25d6376fda5dee3fc8692d`.
116. [Fold in and retire all 7 Mac lab reports (2026-11-25 through 2026-12-08)](milestone-reset-audit-2026-12-19.md#item-request-82536d480c) · `item-request-82536d480c`.
117. [Disclose owner CPU governance on mapped launches, including normal priority](milestone-reset-audit-2026-12-19.md#item-part-a80be7cfbc83fb0c5368c130ceb1889b743a2dc7c2073bf37bc81711d9764649) · `item-part-a80be7cfbc83fb0c5368c130ceb1889b743a2dc7c2073bf37bc81711d9764649`.
118. [Narrow the briefing notice to launches that actually reuse a prior cached capture](milestone-reset-audit-2026-12-19.md#item-part-cea3377e4396a51cb4a8759495dbde2abe3342b164d315fafd6c2e39189f6257) · `item-part-cea3377e4396a51cb4a8759495dbde2abe3342b164d315fafd6c2e39189f6257`.
119. [Remove the capture-build section added to yolo programs ls](milestone-reset-audit-2026-12-19.md#item-part-bd2d3cfd696c7f7ab5a52efb18f19fa9b326f3b511f020d3f1dfa0c49e7edee6) · `item-part-bd2d3cfd696c7f7ab5a52efb18f19fa9b326f3b511f020d3f1dfa0c49e7edee6`.
120. [perf(entrypoint,cli/run): add sub-spans for unattributed container.provision time](milestone-reset-audit-2026-12-19.md#item-request-acb4d0a422) · `item-request-acb4d0a422`.
121. [perf(cli/run): enforce housekeeping.slot budget across long store walks](milestone-reset-audit-2026-12-19.md#item-request-0f509a5c89) · `item-request-0f509a5c89`.
122. [perf(packdecl): defer full configdoc.Index construction in decodeTOML to error and skip paths](milestone-reset-audit-2026-12-19.md#item-part-ac6901460fb1365e290be35c1688dcd7acdb8ed141489caccd87baaaaab06845) · `item-part-ac6901460fb1365e290be35c1688dcd7acdb8ed141489caccd87baaaaab06845`.
123. [perf(packdecl): eliminate redundant JSON round-trips and unknownFields re-parsing in decodeTOML](milestone-reset-audit-2026-12-19.md#item-part-83c966ed85582e44067987ba611d38da948f6714f74d901d572421b67d406343) · `item-part-83c966ed85582e44067987ba611d38da948f6714f74d901d572421b67d406343`.
124. [tillr go/whole-suite shim refuses fuzz-only go test invocations](milestone-reset-audit-2026-12-19.md#item-request-60404ff095) · `item-request-60404ff095`.
125. [Audit and improve yolo-jail CLIs for Goldfish 0.2.0-dev (Level 3](milestone-reset-audit-2026-12-19.md#item-idea-91c876e177) · `item-idea-91c876e177`.
126. [perf(packsrc,cli/run): skip or background launch.refresh_configured_packs git](milestone-reset-audit-2026-12-19.md#item-idea-7b0e301d0e) · `item-idea-7b0e301d0e`.
127. [perf(cli): parallelize preparation.copy_install across extensions or skip](milestone-reset-audit-2026-12-19.md#item-idea-f9df36d830) · `item-idea-f9df36d830`.
128. [YOLO-JAIL-50 perf(run): deliver last-good fork/extension build on launch and background rebuilds + throttle upstream checks](milestone-reset-audit-2026-12-19.md#item-request-0e7df17003) · `item-request-0e7df17003`.
129. [Split aws-broker read grant into separate S3 and Cost Explorer grants and improve approval text](milestone-reset-audit-2026-12-19.md#item-request-e516b5f498) · `item-request-e516b5f498`.
130. [perf(cli/run): eliminate heavy-load stalls in front_publish and shutdown.stop_loopholes](milestone-reset-audit-2026-12-19.md#item-request-3ea243e5f87) · `item-request-3ea243e5f87`.
131. [Discover the openai-codex subscription model catalog dynamically from the](milestone-reset-audit-2026-12-19.md#item-idea-fad8c9f05f) · `item-idea-fad8c9f05f`.
132. [go-affected gate overruns its declared budget](milestone-reset-audit-2026-12-19.md#item-request-5ecdab97cb) · `item-request-5ecdab97cb`.
133. [go-affected budget (120s) cannot hold a Go-touching selection](milestone-reset-audit-2026-12-19.md#item-request-28e3199e26) · `item-request-28e3199e26`.
134. [Git shim refuses ls-remote in lane test runs, failing three pool tests on base](milestone-reset-audit-2026-12-19.md#item-request-fcdb36ad32) · `item-request-fcdb36ad32`.
135. [Pack files and programs from canonical repo paths, without pack-sync mirrors](../design/pack-repo-relative-sources.md) · `item-design-pack-repo-relative-sources`.

### Additional source packets and external witnesses

These are source routes, not additional counted release records. Every document linked by the previous roadmap remains directly reachable; the audit keeps all original section/question links and the complete packet dispositions. Reference-only context creates no new build obligation.

1. [Host launches behave as if yolo host apply does not exist](../design/jit-host-launches.md) · [R001 scope](milestone-reset-audit-2026-12-19.md#r001).
2. [Implementation plan: JIT host launches and independent host-build GC](../design/jit-host-launches-plan.md) · [R001 scope](milestone-reset-audit-2026-12-19.md#r001).
3. [Check host commands before asking the human: Goldfish heuristic loophole and broker discovery](../design/host-command-checker.md) · [R002 scope](milestone-reset-audit-2026-12-19.md#r002).
4. [Host-command checker: implementation plan](../design/host-command-checker-plan.md) · [R002 scope](milestone-reset-audit-2026-12-19.md#r002).
5. [Pack-free, workspace-scoped HTTP auth proxies in user config](../design/pack-free-http-proxy.md) · [R003 scope](milestone-reset-audit-2026-12-19.md#r003).
6. [Implementation plan: pack-free, workspace-scoped HTTP auth proxies](../design/pack-free-http-proxy-plan.md) · [R003 scope](milestone-reset-audit-2026-12-19.md#r003).
7. [Setup-scoped environment variables](../reference/setup-scoped-env.md) · [R004 scope](milestone-reset-audit-2026-12-19.md#r004).
8. [The loophole system : packaging, activation and disclosure](../reference/loophole-system.md) · [R004 scope](milestone-reset-audit-2026-12-19.md#r004).
9. [fetched-pack delivery and host installation advice](BACKLOG.md#fetched-pack-acceptance) · [R004 scope](milestone-reset-audit-2026-12-19.md#r004).
10. [Flapboard auth proxy and setup-scoped env : implementation plan](../design/flapboard-auth-loophole-and-setup-scoped-env-plan.md) · [R004 scope](milestone-reset-audit-2026-12-19.md#r004).
11. [the selector wire-alias acceptance](BACKLOG.md#codex-selector-wire-aliases) · [R006 scope](milestone-reset-audit-2026-12-19.md#r006).
12. [Deferred asynchronous queued MCP actions: fire-and-queue, host execution, stored results, and revision-pinned edits](../design/deferred-queued-mcp-actions.md) · [R007 scope](milestone-reset-audit-2026-12-19.md#r007).
13. [Implementation plan: generalized host-side service sign-in](../design/generalized-service-sign-in-plan.md) · [R007 scope](milestone-reset-audit-2026-12-19.md#r007).
14. [Generalized host-side service sign-in: register once at user scope, grant per jail](../design/generalized-service-sign-in.md) · [R007 scope](milestone-reset-audit-2026-12-19.md#r007).
15. [Fine-grained per-workspace filtering for external Model Context Protocol tools and writes](../design/external-tool-filtering.md) ([implementation plan](../design/external-tool-filtering-plan.md)) · [R007 scope](milestone-reset-audit-2026-12-19.md#r007).
16. [macos-user's model: a second account, or a sandbox that starts from nothing](../design/macos-user-model.md) · [R009 scope](milestone-reset-audit-2026-12-19.md#r009).
17. [Named setups : one name chooses every wall](../reference/named-setups.md) · [R009 scope](milestone-reset-audit-2026-12-19.md#r009).
18. [Plan: rebuild macos-user on one deny-by-default profile, run as you by default](../design/macos-user-model-plan.md) · [R009 scope](milestone-reset-audit-2026-12-19.md#r009).
19. [The macOS direction : three axes, one composed product](../reference/macos-no-vm-direction.md) · [R009 scope](milestone-reset-audit-2026-12-19.md#r009).
20. [Is macos-user faster than Apple Container? What the sources say, and a benchmark to find out](../research/macos-backend-performance.md) · [R009 scope](milestone-reset-audit-2026-12-19.md#r009).
21. [macOS native TLS under Seatbelt's SecurityServer deny](../reference/macos-native-tls.md) · [R009 scope](milestone-reset-audit-2026-12-19.md#r009).
22. [Dependency update lifecycle, startup budgets, and caching](../design/dependency-update-lifecycle.md) · [R010 scope](milestone-reset-audit-2026-12-19.md#r010).
23. [pending dependency updates](BACKLOG.md#dependency-review) · [R010 scope](milestone-reset-audit-2026-12-19.md#r010).
24. [Cache the image copier store path and move container housekeeping past jail readiness](../design/copier-cache-and-housekeeping-handoff.md) · [R010 scope](milestone-reset-audit-2026-12-19.md#r010).
25. [Host-wide launch coalescing, image-load singleflight, and unchanged pack/config fast paths](../design/host-launch-coalescing.md) · [R010 scope](milestone-reset-audit-2026-12-19.md#r010).
26. [Cross-workspace fork-build deduplication, host CPU contention hints, and guardrails git fast path](../design/fork-build-dedup-and-git-churn.md) · [R010 scope](milestone-reset-audit-2026-12-19.md#r010).
27. [Container boot parallelism, unchanged boot artifact caching, and Podman teardown latency](../design/container-boot-and-teardown-perf.md) · [R010 scope](milestone-reset-audit-2026-12-19.md#r010).
28. [The cold build-jail image work](BACKLOG.md#build-jail-image-delivery) · [R010 scope](milestone-reset-audit-2026-12-19.md#r010).
29. [Bounded store garbage collection](../reference/bounded-pack-and-snapshot-gc/README.md) · [R011 scope](milestone-reset-audit-2026-12-19.md#r011).
31. [Good-citizen storage tiering, cache bounds, shadow visibility, and `.yolo/durable` cleanup](../design/good-citizen-storage-management.md) · [R011 scope](milestone-reset-audit-2026-12-19.md#r011).
32. [avoiding redundant pack trees](BACKLOG.md#pack-copy-volume) · [R011 scope](milestone-reset-audit-2026-12-19.md#r011).
33. [Good-citizen storage management : implementation plan seed](../design/good-citizen-storage-management-plan.md) · [R012 scope](milestone-reset-audit-2026-12-19.md#r012).
34. [host storage sweep and alert checks](BACKLOG.md#host-storage-sweep) · [R012 scope](milestone-reset-audit-2026-12-19.md#r012).
35. [Shared data artifacts: declarative cross-workspace data caches and catalogs](../design/shared-data-artifacts.md) · [R013 scope](milestone-reset-audit-2026-12-19.md#r013).
36. [Pi recording and child-session retention](BACKLOG.md#pi-recording) · [R014 scope](milestone-reset-audit-2026-12-19.md#r014).
37. [Owner-managed resource groups can bound combined workspace work only when placement and enforcement are proven](../design/resource-groups.md) · [R015 scope](milestone-reset-audit-2026-12-19.md#r015).
38. [launch diagnostics](BACKLOG.md#launch-diagnostics) · [R016 scope](milestone-reset-audit-2026-12-19.md#r016).
39. [launch feedback and config authority](BACKLOG.md#launch-feedback-and-config-authority) · [R016 scope](milestone-reset-audit-2026-12-19.md#r016).
40. [the build progress readout](BACKLOG.md#build-progress-readout) · [R016 scope](milestone-reset-audit-2026-12-19.md#r016).
41. [verification comparison](BACKLOG.md#verification-cost) · [R017 scope](milestone-reset-audit-2026-12-19.md#r017).
42. [GitHub broker read-only view for uncreated or public repositories: boundary and refusal guidance](../design/github-broker-public-repo-view.md) · [R019 scope](milestone-reset-audit-2026-12-19.md#r019).
43. [GitHub broker read-only view for uncreated or public repositories: completed Option A implementation plan](../design/github-broker-public-repo-view-plan.md) · [R019 scope](milestone-reset-audit-2026-12-19.md#r019).
44. [Empty per-side shadow mounts on repo migration: busy on rm, and when to mount them](../design/per-side-shadow-mounts.md) · [R021 scope](milestone-reset-audit-2026-12-19.md#r021).
45. [Empty per-side shadow mounts on repo migration : implementation plan seed](../design/per-side-shadow-mounts-plan.md) · [R021 scope](milestone-reset-audit-2026-12-19.md#r021).
46. [JIT pack resolution : eliminating every requirement for `yolo pack install`](../design/jit-pack-resolution.md) · [R022 scope](milestone-reset-audit-2026-12-19.md#r022).
47. [JIT pack resolution : implementation plan seed](../design/jit-pack-resolution-plan.md) · [R022 scope](milestone-reset-audit-2026-12-19.md#r022).
48. [Reads run, writes ring the doorbell: GitHub access across the jail boundary, one resource at a time](../design/boundary-broker.md) · [R023 scope](milestone-reset-audit-2026-12-19.md#r023).
49. [Approval request history and privacy : what a host view may show, keep, and claim](../reference/request-history-and-privacy.md) · [R023 scope](milestone-reset-audit-2026-12-19.md#r023).
50. [Ask before you act: the jail reads its own access, and a dry run answers with the broker's own decision](../reference/access-introspection.md) · [R023 scope](milestone-reset-audit-2026-12-19.md#r023).
51. [Linux approval notifier : an opt-in D-Bus doorbell over the host approval CLI](../reference/linux-approval-notifier.md) · [R023 scope](milestone-reset-audit-2026-12-19.md#r023).
52. [What approval toasts look like today, and the fixture set that lets us prove it](../design/approval-experience/native-notification-gallery.md) · [R023 scope](milestone-reset-audit-2026-12-19.md#r023).
53. [Managed MCP sign-in : the agent's own sign-in first, then capture, delivery, status and recovery](../reference/managed-mcp-sign-in.md) · [R023 scope](milestone-reset-audit-2026-12-19.md#r023).
54. [Direct user TOML scoped pack imports](../reference/toml-scoped-pack-imports/README.md) · [R024 scope](milestone-reset-audit-2026-12-19.md#r024).
57. [Workspace-selected packs : which shipped packs a repository's config may select](../reference/workspace-packs.md) · [R025 scope](milestone-reset-audit-2026-12-19.md#r025).
58. [Workspace Git skill imports](../reference/workspace-git-skills/README.md) · [R025 scope](milestone-reset-audit-2026-12-19.md#r025).
59. [The wire bridge as the jail's model gateway](../design/wire-bridge-gateway.md) · [R026 scope](milestone-reset-audit-2026-12-19.md#r026).
60. [Which model ids yolo ships, how an org shapes the list, and what each picker shows](../design/model-lists-and-pickers.md) · [R026 scope](milestone-reset-audit-2026-12-19.md#r026).
61. [Zero-restart live operation: auditing every broker, config key, permission, and mount](../design/zero-restart-live-operation.md) · [R027 scope](milestone-reset-audit-2026-12-19.md#r027).
62. [Zero-restart live operation: implementation plan seed](../design/zero-restart-live-operation-plan.md) · [R027 scope](milestone-reset-audit-2026-12-19.md#r027).
63. [Shared `/home/agent/.cache` across separate container PID namespaces](../design/cache-pid-namespace.md) · [R028 scope](milestone-reset-audit-2026-12-19.md#r028).
64. [Shared `/home/agent/.cache` across separate container PID namespaces : implementation plan seed](../design/cache-pid-namespace-plan.md) · [R028 scope](milestone-reset-audit-2026-12-19.md#r028).
65. [Live in-jail pack program upgrades (`yolo pack upgrade`)](../design/live-pack-program-upgrade.md) · [R030 scope](milestone-reset-audit-2026-12-19.md#r030).
    - [Live pack upgrade coherence: companion files, multi-jail fan-out, and fork-lock repair](../design/live-pack-upgrade-coherence.md) · follow-on design for `YOLO-JAIL-88` (`R030` companion-files skew, host `--all`, `forks.lock.json` repair, and multi-file `produces` fidelity).
66. [Implementation plan: live in-jail pack program upgrades (`yolo pack upgrade`)](../design/live-pack-program-upgrade-plan.md) · [R030 scope](milestone-reset-audit-2026-12-19.md#r030).
67. [live `yolo pack upgrade` for companion `files` surfaces](BACKLOG.md#live-yolo-pack-upgrade-for-companion-files-surfaces) · [R030 scope](milestone-reset-audit-2026-12-19.md#r030).
68. [Verify published asset catalog live delivery](BACKLOG.md#catalog-acceptance) · [R031 scope](milestone-reset-audit-2026-12-19.md#r031).
69. [Yielding the CPU : default-on idle CPU priority for Linux Podman jails](../design/background-cpu-priority.md) · [R034 scope](milestone-reset-audit-2026-12-19.md#r034).
72. [interactive job priority](BACKLOG.md#interactive-job-priority) · [R034 scope](milestone-reset-audit-2026-12-19.md#r034).
73. [build scratch](BACKLOG.md#build-scratch) · [R034 scope](milestone-reset-audit-2026-12-19.md#r034).
74. [Disk footprint : reclamation that runs without a human](../reference/disk-footprint.md) · [R036 scope](milestone-reset-audit-2026-12-19.md#r036).
75. [Sealed build cache : persistent tool caches for sealed build jails](../reference/sealed-build-cache.md) · [R038 scope](milestone-reset-audit-2026-12-19.md#r038).
76. [Unserializing concurrent fork preparation checks within a launch](../design/fork-check-concurrency.md) · [R050 scope](milestone-reset-audit-2026-12-19.md#r050).
77. [yolo has an editor, and it should not : neovim is baked into every jail on every backend](../design/baked-editor-preference.md) · [R051 scope](milestone-reset-audit-2026-12-19.md#r051).
78. [Pack brokers: a third-party pack brokers its own service through core's grants, approvals and dry run](../reference/pack-brokers.md) · [R052 scope](milestone-reset-audit-2026-12-19.md#r052).
    - [Scoped broker policy](../reference/scoped-broker-policy/README.md) · graduated system reference (`R052`; follow-up seam: switch production generic call-broker launch inputs in `internal/cli/run/launchinput.go` from `yolo.call-broker-launch/2` to `yolo.call-broker-launch/3` snapshots — first step: wire `applySnapshotScope` and daemon `SnapshotConsumer` publication into `selectedCallBrokerLaunchInput`).
79. [Test suite speed : budgets, sharding, measurement recipes, and settled rulings](../reference/test-suite-speed.md) · [R055 scope](milestone-reset-audit-2026-12-19.md#r055).
80. [Patched forks : a patch series that follows its upstream](../reference/patched-forks.md) · [R056 scope](milestone-reset-audit-2026-12-19.md#r056).
81. [The pack system : how a jail gets everything in it](../reference/pack-system.md) · [R056 scope](milestone-reset-audit-2026-12-19.md#r056).
82. [Keep interactive shells and agents responsive during bulk in-jail builds](v0.23-followups.md#interactive-job-priority) · [R065 scope](milestone-reset-audit-2026-12-19.md#r065).
83. [Batch Go fork-builds from the same pack/module into one `go build` invocation](../design/batched-go-fork-builds.md) · [R073 scope](milestone-reset-audit-2026-12-19.md#r073).
84. [Implementation plan: batch Go fork-builds from the same pack/module](../design/batched-go-fork-builds-plan.md) · [R073 scope](milestone-reset-audit-2026-12-19.md#r073).
85. [Confinement mode strategies](../reference/confinement-mode-strategies.md) · [R076 scope](milestone-reset-audit-2026-12-19.md#r076).
86. [One home per workspace, shared by every setup](../design/unified-workspace-home.md) · [R077 scope](milestone-reset-audit-2026-12-19.md#r077).
87. [Plan: the unified workspace home, slices 1 and 3 to 5 and the Mac follow-ups](../design/unified-workspace-home-plan.md) · [R077 scope](milestone-reset-audit-2026-12-19.md#r077).
88. [The jail home : how `/home/agent` is composed](../reference/jail-home.md) · [R077 scope](milestone-reset-audit-2026-12-19.md#r077).
89. [Named TCB, security audit, supply-chain hygiene, and operating principles](../reference/security-audit-and-operating-principles.md) · [R087 scope](milestone-reset-audit-2026-12-19.md#r087).
90. [v0.25 Ten-Boundary TCB Security Audit Ledger](../reference/security-audit-v025.md) · [R087 scope](milestone-reset-audit-2026-12-19.md#r087).
91. [Open-source hygiene](../reference/open-source-hygiene.md) · [R088 scope](milestone-reset-audit-2026-12-19.md#r088).
92. [Anti-slop and test overhaul: v0.23, v0.25, and v0.26](../design/anti-slop-and-test-overhaul.md) · [R090 scope](milestone-reset-audit-2026-12-19.md#r090).
93. [YOLO Jail](../../README.md) · [R090 scope](milestone-reset-audit-2026-12-19.md#r090).
94. [Anti-slop and test overhaul: build hand-off](../design/anti-slop-and-test-overhaul-plan.md) · [R090 scope](milestone-reset-audit-2026-12-19.md#r090).
95. [Coming from SandVault or Agent Safehouse](../reference/sandvault-safehouse-compat.md) · [R091 scope](milestone-reset-audit-2026-12-19.md#r091).
96. [The render target model : one renderer across jail, guest, preview, and host](../reference/host-render-target.md) · [R092 scope](milestone-reset-audit-2026-12-19.md#r092).
97. [A pack file should state only what is particular to it](../design/pack-conventions.md) · [R093 scope](milestone-reset-audit-2026-12-19.md#r093).
98. [Host-notch services and credential doorways](../reference/host-notch-services.md) · [R093 scope](milestone-reset-audit-2026-12-19.md#r093).
99. [Provisioner sets : program needs, provisioner precedence, locator variables, and host CA trust](../reference/provisioner-sets.md) · [R093 scope](milestone-reset-audit-2026-12-19.md#r093).
100. [MCP and LSP configuration : one table, projected per tool](../reference/mcp-configuration.md) · [R095 scope](milestone-reset-audit-2026-12-19.md#r095).
101. [VM-local volumes : implementation sketch](../design/vm-local-volumes-plan.md) · [R097 scope](milestone-reset-audit-2026-12-19.md#r097).
102. [Tools from a private Homebrew tap: the host fetches, the jail receives bytes](../reference/private-tap-programs.md) · [R098 scope](milestone-reset-audit-2026-12-19.md#r098).
103. [Model allowlist : enforcing the narrowed model list on the provider credential](../reference/model-allowlist.md) · [R099 scope](milestone-reset-audit-2026-12-19.md#r099).
104. [The provider system : catalog, composition, and selection](../reference/providers.md) · [R100 scope](milestone-reset-audit-2026-12-19.md#r100).
105. [Diagnostics past the boundary : jail-side diagnostic tier, boot snapshot, and `YOLO_JAIL_DIAG`](../reference/diagnostics-past-the-boundary.md) · [R101 scope](milestone-reset-audit-2026-12-19.md#r101).
106. [Workspace event record, launch id, and `yolo history`](../reference/jail-history.md) · [R102 scope](milestone-reset-audit-2026-12-19.md#r102).
107. [Agent directory maps : classifying every path under an agent's directory](../reference/agent-directory-map.md) · [R103 scope](milestone-reset-audit-2026-12-19.md#r103).
108. [Pack-declared file diagnostics: detecting bypassed dotfiles without core agent knowledge](../reference/agent-directory-map.md#AM-D28) · [R103 scope](milestone-reset-audit-2026-12-19.md#r103).
109. [Agent credentials : what crosses the jail boundary, and how](../reference/agent-credentials.md) · [R105 scope](milestone-reset-audit-2026-12-19.md#r105).
110. [landing-gate flakes](BACKLOG.md#landing-gate-flakes-2026-11-12) · [R107 scope](milestone-reset-audit-2026-12-19.md#r107).
111. [Image paste in a jail : the keypress fetches the image, and the agent gets a path](../reference/image-paste.md) · [R109 scope](milestone-reset-audit-2026-12-19.md#r109).
112. [Paste an Image into the Agent](../../userguide/guides/image-paste.md) · [R109 scope](milestone-reset-audit-2026-12-19.md#r109).
113. [herdr integration : running yolo inside herdr panes](../reference/herdr-integration.md) · [R109 scope](milestone-reset-audit-2026-12-19.md#r109).
114. [herdr per-agent integration : vendored extensions delivered by the herdr pack](../reference/herdr-agent-integration.md) · [R109 scope](milestone-reset-audit-2026-12-19.md#r109).
115. [Approvals in herdr : remote alerts, pane markers, and host-side answering](../reference/herdr-approvals.md) · [R109 scope](milestone-reset-audit-2026-12-19.md#r109).
116. [What yolo is : the charter, named setups, and the boundaries](../reference/what-yolo-is.md) · [R110 scope](milestone-reset-audit-2026-12-19.md#r110).
117. [One configured home for jail tools : without moving the host's mise](../reference/shared-tool-store-relocation.md) · [R111 scope](milestone-reset-audit-2026-12-19.md#r111).
118. [Storage tiers implementation sketch : not a build hand-off](../design/storage-tiers-plan.md) · [R112 scope](milestone-reset-audit-2026-12-19.md#r112).
119. [Sketch: trace private cache delivery and safe reclaim before building](../design/cache-isolation-plan.md) · [R113 scope](milestone-reset-audit-2026-12-19.md#r113).
120. [Filtering agent-bundled third-party connectors that piggyback on provider inference auth](../design/agent-bundled-connector-filtering.md) · [R115 scope](milestone-reset-audit-2026-12-19.md#r115).
121. [Provisioning interrupts are reported as interrupts, not as an unwritable log](../reference/provisioning-interrupt.md) · [R117 scope](milestone-reset-audit-2026-12-19.md#r117).
122. [Why host Pi cannot select OpenAI Codex : and how to seed its auth](../design/pi-host-openai-auth.md) · [R118 scope](milestone-reset-audit-2026-12-19.md#r118).
123. [Where `yolo config migrate` keeps workspace backups: beside the file or under `.yolo/`](../design/config-migration-backup-location.md) · [R119 scope](milestone-reset-audit-2026-12-19.md#r119).
124. [Host wrapper diagnostics: silence versus mandatory disclosures](../design/host-wrapper-diagnostics-silence.md) · [R119 scope](milestone-reset-audit-2026-12-19.md#r119).
125. [Restart-surviving non-btrfs Tier-2 local scratch mount (`YOLO-JAIL-32`)](../design/tier2-local-scratch-mount.md) · [R119 scope](milestone-reset-audit-2026-12-19.md#r119).
126. [The host floor checks for updates once per host start, not once an hour](../reference/host-floor-update-cadence.md) · [R119 scope](milestone-reset-audit-2026-12-19.md#r119).
127. [A storybook for startup messages: see each line, where it comes from, and how it reads](../design/startup-message-gallery.md) · [R119 scope](milestone-reset-audit-2026-12-19.md#r119).
128. [Where the GitHub line is drawn: which writes run unasked, per user and per workspace](../design/github-write-scopes.md) · [R119 scope](milestone-reset-audit-2026-12-19.md#r119).
129. [Terminal color : rich markup, one gate, one probe, one convention](../reference/cli-color.md) · [R119 scope](milestone-reset-audit-2026-12-19.md#r119).
130. [Live config apply : the one open question](../design/live-config-apply.md) · [R119 scope](milestone-reset-audit-2026-12-19.md#r119).
131. [Config ownership : `host_management`, adoption, and promotion out of capture](../reference/config-ownership.md) · [R120 scope](milestone-reset-audit-2026-12-19.md#r120).
132. [Report tiers : what `yolo host apply` and a launch decide to print](../reference/report-tiers.md) · [R120 scope](milestone-reset-audit-2026-12-19.md#r120).
133. [Agent briefings : the text an agent reads at session start](../reference/agent-briefings.md) · [R120 scope](milestone-reset-audit-2026-12-19.md#r120).
134. [Today, macos-user's global home routes workspace state through sidecar symlinks](../reference/macos-user-home-tiers.md) · [R120 scope](milestone-reset-audit-2026-12-19.md#r120).
135. [Computed briefings: current-tree implementation handoff](../design/computed-briefings-plan.md) · [R120 scope](milestone-reset-audit-2026-12-19.md#r120).
136. [A briefing that knows what this jail may push: computed pack prose](../design/computed-briefings.md) · [R120 scope](milestone-reset-audit-2026-12-19.md#r120).
137. [closing E5 array-append pinning](BACKLOG.md#OQ-BK1) · [R121 scope](milestone-reset-audit-2026-12-19.md#r121).
138. [the host-file permission asymmetry (E1 + E2)](BACKLOG.md#OQ-BK2) · [R121 scope](milestone-reset-audit-2026-12-19.md#r121).
139. [Pack-managed host briefings, skills, and files : the one question left](pack-host-management-plan.md) · [R121 scope](milestone-reset-audit-2026-12-19.md#r121).
140. [same-key `config-overlay` collision (OQ-CO)](BACKLOG.md#OQ-BK3) · [R121 scope](milestone-reset-audit-2026-12-19.md#r121).
141. [the skills fan-out](BACKLOG.md#OQ-S4) · [R121 scope](milestone-reset-audit-2026-12-19.md#r121).
142. [stateful-surface comments](BACKLOG.md#OQ-E4) · [R121 scope](milestone-reset-audit-2026-12-19.md#r121).
143. [Host↔jail state separation : the one open question](../design/jail-state-separation-design.md) · [R121 scope](milestone-reset-audit-2026-12-19.md#r121).
144. [Program delivery: why it is this way](../reference/program-delivery/rulings.md) · [R122 scope](milestone-reset-audit-2026-12-19.md#r122).
145. [Delivering environment to host agents : two channels and a wrapper directory](../reference/host-agent-environment.md) · [R122 scope](milestone-reset-audit-2026-12-19.md#r122).
146. [Image delivery : what the image bakes, and what a launch mounts in](../reference/image-staging-vs-baking.md) · [R122 scope](milestone-reset-audit-2026-12-19.md#r122).
147. [GitHub Copilot CLI native TLS under macOS keychain isolation](../reference/copilot-native-networking.md) · [R123 scope](milestone-reset-audit-2026-12-19.md#r123).
148. [Breaking the security-session chain that `sudo -u _yolojail` keeps](../research/macos-keychain-session.md) · [R123 scope](milestone-reset-audit-2026-12-19.md#r123).
149. [macos-user provisions itself : a native floor, then a confined stage](../reference/macos-user-provisioning.md) · [R123 scope](milestone-reset-audit-2026-12-19.md#r123).
150. [Plan: the remote `mcp_servers` form, then one MCP sign-in per user-level server for Codex (slice 1)](../design/mcp-auth-sharing-plan.md) · [R123 scope](milestone-reset-audit-2026-12-19.md#r123).
151. [Every launch checks the latest, and a pack's own clone can be the copy that runs](../reference/local-pack-clones.md) · [R123 scope](milestone-reset-audit-2026-12-19.md#r123).
152. [Programs update at the first invocation of a jail start, not once an hour](../reference/launcher-update-per-jail-start.md) · [R123 scope](milestone-reset-audit-2026-12-19.md#r123).
153. [Pi extension store builds : unmodified extensions, parallel build pool, and update timing](../reference/pi-extension-store-builds.md) · [R123 scope](milestone-reset-audit-2026-12-19.md#r123).
154. [Forked programs as packs : distributing source-built programs through a pack](../reference/forked-programs-as-packs.md) · [R123 scope](milestone-reset-audit-2026-12-19.md#r123).
155. [OrbStack Podman host : checked build handoff](../research/orbstack-as-a-podman-host-plan.md) · [R124 scope](milestone-reset-audit-2026-12-19.md#r124).
156. [Why file work is slow in an Apple Container jail, and what it means for a large Python monorepo](../research/apple-container-file-cost.md) · [R124 scope](milestone-reset-audit-2026-12-19.md#r124).
157. [Jail lifetime and the keeper : last session wins](../reference/jail-keeper.md) · [R124 scope](milestone-reset-audit-2026-12-19.md#r124).
158. [Image and GC-root retention : two reapers, two questions](../reference/image-retention.md) · [R124 scope](milestone-reset-audit-2026-12-19.md#r124).
159. [The macos-user integration suite : host contract, privilege floor, and developer-Mac measurements](../reference/macos-user-suite-on-a-developer-mac.md) · [R125 scope](milestone-reset-audit-2026-12-19.md#r125).
160. [macos-user privilege lifecycle : passwordless startup through one run-as rule](../reference/macos-user-privilege-lifecycle.md) · [R125 scope](milestone-reset-audit-2026-12-19.md#r125).
161. [Install capture : recording a vendor installer once per machine](../reference/install-capture.md) · [R125 scope](milestone-reset-audit-2026-12-19.md#r125).
162. [What only a Mac can verify](runbooks/macos-user-manual-checks.md) · [R125 scope](milestone-reset-audit-2026-12-19.md#r125).
163. [Disk I/O priority : kernel levers, schedulers, and per-backend behavior](../reference/io-priority.md) · [R125 scope](milestone-reset-audit-2026-12-19.md#r125).
164. [RUNBOOK : the Claude credential view's measures, M1 to M11 and H1 to H5, on a real host](runbooks/claude-credential-view-measures.md) · [R126 scope](milestone-reset-audit-2026-12-19.md#r126).
165. [Podman readiness : the launch's one patient `podman info`](../reference/podman-readiness.md) · [R127 scope](milestone-reset-audit-2026-12-19.md#r127).
166. [Host-side daemon ownership: one daemon per jail](../reference/host-daemon-ownership.md) · [R127 scope](milestone-reset-audit-2026-12-19.md#r127).
167. [Live config apply : approving config changes once on the host](../reference/live-config-apply.md) · [R127 scope](milestone-reset-audit-2026-12-19.md#r127).
168. [Plan: owner-selected resource groups](../design/resource-groups-plan.md) · [R127 scope](milestone-reset-audit-2026-12-19.md#r127).
169. [Combined preparation: implementation map and remaining verification](../design/launch-update-preparation-plan.md) · [R127 scope](milestone-reset-audit-2026-12-19.md#r127).
170. [Pack broker HTTP: bounded build hand-off](../design/pack-brokers-http-plan.md) · [R127 scope](milestone-reset-audit-2026-12-19.md#r127).
171. [In-jail nix roots : translated roots and the root watcher](../reference/in-jail-nix-roots.md) · [R127 scope](milestone-reset-audit-2026-12-19.md#r127).
172. [yolo's own config: a project's file](../reference/config/project-config.md) · [R127 scope](milestone-reset-audit-2026-12-19.md#r127).
173. [GitHub write approval : exact Allow once through the host broker and request store](../reference/github-write-approval.md) · [R127 scope](milestone-reset-audit-2026-12-19.md#r127).
174. [Who may talk to the approval queue: a terminal-delivered secret, never an ambient one](../design/approval-experience/browser-trust-boundary.md) · [R127 scope](milestone-reset-audit-2026-12-19.md#r127).
175. [Container graphics driver tree : exposing Nix driver outputs at /run/opengl-driver](../reference/gpu-graphics.md) · [R127 scope](milestone-reset-audit-2026-12-19.md#r127).
176. [The agent footer : billing route and notch in every agent's status line](../reference/agent-footer.md) · [R128 scope](milestone-reset-audit-2026-12-19.md#r128).
177. [Attach skew : the contract gate between a newer host and an older jail](../reference/attach-skew.md) · [R128 scope](milestone-reset-audit-2026-12-19.md#r128).
178. [Pi active profile sets : constraining supported model calls without touching saved logins](../reference/simultaneous-auth-and-pack-isolation.md) · [R128 scope](milestone-reset-audit-2026-12-19.md#r128).
179. [claude-fzf : a personal pack for Claude Code's `@`-file finder](../examples/claude-fzf-pack/README.md) · [R130 scope](milestone-reset-audit-2026-12-19.md#r130).
180. [The wire bridge : an Anthropic endpoint on the jail's loopback](../reference/wire-bridge.md) · [R130 scope](milestone-reset-audit-2026-12-19.md#r130).
181. [Apple Container CI runner : self-hosted arm64 Mac setup and launchd dispatcher](../reference/mac-actions-runner.md) · [R130 scope](milestone-reset-audit-2026-12-19.md#r130).
182. [`llamacpp` : the official pack that ships a local `llama-server` as a provider](../../packs/llamacpp/README.md) · [R131 scope](milestone-reset-audit-2026-12-19.md#r131).
183. [macOS support matrix : every runtime × builder × config](../research/macos-support-matrix.md) · [R133 scope](milestone-reset-audit-2026-12-19.md#r133).
184. [Repository instruction files : keep, ignore or replace what an agent reads from the workspace](../reference/workspace-instruction-files.md) · [R135 scope](milestone-reset-audit-2026-12-19.md#r135).
185. [Tool skills : the skills a mise tool declares, delivered as one more skills layer](../reference/mise-tool-skills.md) · [R136 scope](milestone-reset-audit-2026-12-19.md#r136).
186. [Native macOS per-session profile homes](../reference/macos-user-session-profiles.md) · [R137 scope](milestone-reset-audit-2026-12-19.md#r137).
187. [Backend parity : the setup census, the six dispositions, and applied-state briefings](../reference/backend-parity.md) · [R139 scope](milestone-reset-audit-2026-12-19.md#r139).
188. [Validate upstream tools in the workflows that use them](BACKLOG.md#upstream-verification) · [R143 scope](milestone-reset-audit-2026-12-19.md#r143).
189. [`BACKLOG.md`](BACKLOG.md#ideas-from-deleted-docs) · [R144 scope](milestone-reset-audit-2026-12-19.md#r144).
190. [Cache relocation : let a cache subdir live on other storage](../reference/cache-relocation.md) · [R144 scope](milestone-reset-audit-2026-12-19.md#r144).
191. [Backend gap tracker](setup-support-gaps.md) · [R144 scope](milestone-reset-audit-2026-12-19.md#r144).
192. [What a central yolo watcher would buy, and why the answer is mostly a scheduler](../reference/central-yolo-watcher.md) · [R144 scope](milestone-reset-audit-2026-12-19.md#r144).
193. [Go comments citing sections by number](README.md#the-dangling-n-citations-in-go-comments) · [R146 scope](milestone-reset-audit-2026-12-19.md#r146).
194. [check 2's two marker conventions](README.md#check-2-has-two-known-errors-and-a-convention-question-under-each) · [R146 scope](milestone-reset-audit-2026-12-19.md#r146).
195. [Optional config-only host shim and remaining mode disclosures](milestone-reset-audit-2026-12-19.md#r005) · `R005`; size the remaining work separately.
196. [In-jail Tier-2 cold-storage control and ionice](milestone-reset-audit-2026-12-19.md#r013) · `R013`; size the remaining work separately.
197. [Separate irreplaceable session history and tier large durable blobs](milestone-reset-audit-2026-12-19.md#r014) · `R014`; size the remaining work separately.
198. [Agent resource awareness, pressure, and optional supported limits](milestone-reset-audit-2026-12-19.md#r015) · `R015`; size the remaining work separately.
199. [Render pack files and docs from a Git repository or branch](milestone-reset-audit-2026-12-19.md#r029) · `R029`; size the remaining work separately.
200. [Remaining launch, trace, credential, config, and sealed-build defects](milestone-reset-audit-2026-12-19.md#r016) · `R016`; size the remaining work separately.
201. [Remaining gate-cost reductions and race attribution](milestone-reset-audit-2026-12-19.md#r017) · `R017`; size the remaining work separately.
202. [Per-store advisory budgets and owner-attributed low-headroom warnings in `yolo stores`](../design/stores-budget-headroom-warning.md) · `item-design-stores-budget-headroom-warning` ([plan seed](../design/stores-budget-headroom-warning-plan.md), blocked on [OQ-SB1](../design/stores-budget-headroom-warning.md#OQ-SB1) and [OQ-SB2](../design/stores-budget-headroom-warning.md#OQ-SB2)).
203. [User-scope always-allowed scopes can supply default broker roots without workspace boilerplate](../design/user-wide-aws-scope-roots.md) · `item-design-user-wide-aws-scope-roots`.
204. [Packs declare their workspace worktree roots so yolo can surface stale ones and settle safe opt-in cleanup](../design/pack-worktree-visibility-and-pruning.md) · `YOLO-JAIL-82`; advisory visibility ready (manifest then `yolo stores`), opt-in cleanup awaits [`OQ-PW1`](../design/pack-worktree-visibility-and-pruning.md#OQ-PW1).
205. [Do not silently spend 18 minutes building the Darwin floor while Cachix is still filling](../design/darwin-floor-cachix-race.md) · `item-darwin-floor-cachix-race-design`; Mac `main` / `just install` Cachix race guard awaiting owner rulings ([OQ-FC1](../design/darwin-floor-cachix-race.md#OQ-FC1), [OQ-FC2](../design/darwin-floor-cachix-race.md#OQ-FC2)).

## Reconciliation / Close-or-Defer

Reconcile these 118 records against evidence before closing or reslicing. A partial landing, old green gate, or resolved alert does not prove the remaining contract complete; genuine residual work must survive. These buckets are review work, not 118 completed items.

1. [Landed or partial: 13 records](milestone-reset-audit-2026-12-19.md#landed-or-partial).
2. [Duplicates and umbrellas: 36 records](milestone-reset-audit-2026-12-19.md#duplicates-and-umbrellas).
3. [Generated failures: 23 records](milestone-reset-audit-2026-12-19.md#generated-failures).
4. [Alert investigations: 17 records](milestone-reset-audit-2026-12-19.md#alert-investigations).
5. [Owner and ruling packets: 16 records](milestone-reset-audit-2026-12-19.md#owner-and-ruling-packets).
6. [Reference graduations: 13 records](milestone-reset-audit-2026-12-19.md#reference-graduations).

The audit records all 299 assignments and all 146 prior roadmap packets, including the 21 nested clauses. Queue synchronization and any accepted closure require separately authorized supported CLI mutations; this roadmap rewrite performs none.
