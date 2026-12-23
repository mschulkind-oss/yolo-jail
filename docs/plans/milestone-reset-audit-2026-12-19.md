---
title: "Milestone reset audit: December 19, 2026"
status: accepted
tags: [roadmap, audit, reconciliation]
summary: "Fixed census of 299 open records and the disposition of all 146 prior roadmap packets; evidence for the bounded release reset."
planning-actions: none
vantage:
  status-chip: true
---

# Milestone reset audit

This is the fixed review ledger behind the [release roadmap](roadmap.md), not a live queue or implementation authorization. The December 19, 2026 census at approximately 6:09 PM EST used planner cursor **469958** and main **5b974f71bf81125e2495642c8ba068a344e2a179**. The roadmap applies the approved grouping; source contracts and native verification gates remain authoritative.

## Census and evidence limits

All 299 nonterminal records have exactly one assignment: 11 in v0.23.0, 19 in v0.24.0, 17 in v0.25.0, 134 Later, and 118 Close-or-Defer. The inventory excluded 1,154 terminal records (644 landed, 427 closed, 83 resolved elsewhere). Counts describe stored records, not independent features.

The read-only census used supported item/list/show, drain-why, and board-status CLIs. It did not run gates, native hardware probes, agents, or store mutations. PMW2 and BGB1 landed during capture; config/lint repair closure did not establish passing current-tip combined gates. Live state can have advanced since this snapshot.

The following entries reproduce the exact stable IDs, proposed lexical ranks, assessments, and source routing from the approved assignment packet. Ranks are proposed ordering, not observed live ranks. Review labels may be shortened; literal packet bodies preserve original wording. For records without a document, this ledger preserves the captured request and specific criteria as a review packet. Fenced snapshots are historical evidence, not new planning directives or a second editable queue.

Source artifact SHA-256 fingerprints (the original capture is external to git):

```text
2e33a60003de37a24bf7ba692d0b311bd5970f748524f0e940dd7fa880d3da00  milestone-replan-2026-12-19.md
95756eb57b8aab019f13730cbf24cee6c3b999fc7612dfaa2a0db82ea8469ddc  milestone-proposed-assignments-2026-12-19.json
1b23706d29b91cb33732d457ec0226ed846479456e66f8cee6c37f05503208dd  milestone-open-records-final-2026-12-19.json
30fae7cde863d12fc6d279fa838be64bf788da56fab2fa1b212bcf1a510d421c  milestone-roadmap-snapshot-2026-12-19.md
```

## Release and Later assignments

## v0.23.0

### heavy-repair-check-test-fast-5

**Prove test-fast and current-tip combined gates after the landed repairs**

Assignment: **v0.23.0** · proposed rank `r-00010` · census ordinal 299.

test-fast has a newer green watermark at c8072441889f, but it is not the current tip. Reconcile this stale repair only after current-tip heavy proof; do not label current main fully green.

````text
Captured criteria:
heavy-repair: heavy check(s) test-fast pass on trunk (observed failing at fc28d5189fa6). test-fast: test-fast; a1ad8c511895d8856f35938d4e88e8021ed2ad5f
````

### item-part-bfa225162ba4369cedf842bb71a775dd4dd71528bedbaa3d90206a292bc533e2

**Release workspace locks during startup prompts; pin production callers**

Assignment: **v0.23.0** · proposed rank `r-00020` · census ordinal 43.

Candidate f9e72ecfb is documented but not on main. Config-isolation #1 became closed after landing 70a227358 during collection; that allows reproving the candidate but is not candidate acceptance. Existing y/N lock release in 85c469f50 does not cover all requested macos-user prompt sites.

````text
Captured request:
Owner hit an opaque wait when another terminal had a forgotten interactive `yolo config apply` approval prompt open:
`Waiting for concurrent jail launch in workspace /home/matt/code/forms-auto-qa (lock yolo-forms-auto-qa-ccf65bde-podman-self.lock)...`
while `yolo stop` reported `No jail running for this workspace`.

Fix in `internal/cli/run/flock.go`, its callers (`yolo config apply`, startup config-diff approval), and `yolo stop`:
1. Never open the lock file with `O_TRUNC` before holding the flock (`O_CREATE|O_RDWR` instead). Write a small JSON holder record (`pid`, `command`, `phase`, `tty`, `started_at`) only after acquiring the exclusive flock, and expose a method to update `phase`.
2. On `EWOULDBLOCK`/`EAGAIN`, read the holder record and print a Happy-Path notice naming the holder PID, command, phase (e.g., `waiting for approval prompt`), TTY, elapsed time, and next step (switch to that terminal to approve/cancel, or `kill <pid>`). Keep compatibility with existing `flock_test.go` / `concurrentstaging_test.go` / `giveupgate_test.go` / `concurrentlaunchprep_test.go` assertions (or update cleanly).
3. Avoid holding the exclusive workspace launch lock across interactive y/N approval prompts where safe (prompt before taking the lock or release/re-acquire with race-safe re-check).
4. In `yolo stop`, when no container is running, non-blockingly probe the workspace lock and report any active holder so the user immediately sees a parked launch/apply terminal.


Part startup-prompt-lock-and-callsite-pins: Release workspace locks across macos-user startup prompts and pin startup prompt call sites

This part is responsible only for this share: Complete unlocked interactive y/N startup config-diff confirmation and race-safe post-prompt re-checks across all remaining startup prompt paths, and add production call-site unit tests pinning startup prompt lock handling and re-checks: (1) Generalize the prompt lock release/re-acquire helpers in internal/cli/run/liveapply.go so release releases every held workspace lock (o.macosUserKey.arrival, o.launchLock, and o.homeLock — even when o.launchLock is nil/closed) and re-acquire restores only the locks that were actually held before the prompt, in exact launch order (homeLock -> launchLock -> arrivalLock), without prematurely taking o.launchLock on normal macos-user launches and while preserving applyAtAttach/liveApply behavior (keeping sessionLock held across the attach prompt). (2) Wire prompt lock release and race-safe post-prompt re-check at internal/cli/run/run.go's macos-user checkConfigChanges call site (line ~802) and internal/cli/run/seal.go's runSealedMacosUser checkConfigChanges call site (line ~493), keeping direct o.checkConfigChanges(cfg, rt) calls in Run, runSealedMacosUser, and runContainer so all existing AST ordering/enforcement tests stay green: release held homeLock (from selectHome via joinsUnifiedHome/readsLegacyHome), launchLock (from selectFreshHome on --fresh-home or legacy-named launches), and macosUserKey.arrival (from arriveMacosUser when m.joined == nil) across the interactive y/N prompt; after approval (when o.approvalAsked is true), re-check workspace config TOCTOU (readWorkspaceForGateSeam + gateReadIsLoaded), re-probe the macos-user keeper/session arrival state when arrival was released (probeKeeper + tryExclusiveSessionLock, refusing cleanly while keeping the recorded approval if a concurrent keeper/session started or refusing via refuseUnaskableKey/refuseUnkeptKey), and re-check o.jailRuns(cname) when o.FreshHome is true. (3) Add production call-site unit tests in internal/cli/run/liveapplylock_test.go driving Run(*o) directly (never bypassing production wiring by manually assigning o.promptGuard or calling freshLaunchAfterPrompt directly) for: container fresh launch (Run -> runContainer releasing launchLock+homeLock during y/N, re-acquiring on y, and refusing without starting a container when a jail starts or config drifts during the prompt), normal macos-user fresh launch (Run releasing homeLock and arrival lock during y/N, re-acquiring without prematurely taking launchLock, and refusing without invoking MacosUserRun on concurrent keeper start or TOCTOU drift), macos-user --fresh-home launch (Run releasing launchLock from selectFreshHome and arrival lock during y/N, re-acquiring on y, and refusing if a jail starts during the prompt), and sealed macos-user launch (runSealedMacosUser / Run with Sealed=true releasing held homeLock/launchLock during y/N and refusing on TOCTOU drift).
Leaves to config-apply-no-jail-race: Post-approval launch lock acquisition, re-probe, TOCTOU check, docs alignment, and unit tests for yolo config apply when the initial probe saw no running jail (already landed)
Leaves to lock-holder-and-stop: Non-truncating O_CREATE|O_RDWR lock open, JSON holder metadata and phase-update API on workspaceLock, contention output with holder PID/command/phase/TTY/elapsed age and Happy-Path next step, yolo stop non-blocking lock-holder probe, and their unit tests (already landed)
Leaves to prompt-lock-release: Unlocked y/N prompts and post-prompt lock re-acquire/re-check for running-jail configApply, interactive attach applyAtAttach, and container fresh launch checkConfigChanges implementation (already landed)

Captured criteria:
c5: In internal/cli/run/liveapply.go, prompt lock release releases every held workspace lock (o.macosUserKey.arrival, o.launchLock, and o.homeLock even when o.launchLock is nil/closed) and re-acquire restores only the locks that were held before the prompt in launch order (homeLock -> launchLock -> arrival), preserving applyAtAttach/liveApply sessionLock and container fresh-launch behavior
c6: Every startup config-diff confirmation call site — container fresh launch (internal/cli/run/run.go runContainer), macos-user fresh launch (internal/cli/run/run.go macos-user arm, including both normal selectHome/arriveMacosUser and --fresh-home selectFreshHome), and sealed macos-user launch (internal/cli/run/seal.go runSealedMacosUser) — holds no exclusive workspace launch, project/home, or arrival lock while blocked on interactive y/N approval input, keeps direct o.checkConfigChanges(cfg, rt) calls intact for existing AST order/enforcement pins, and runs a race-safe post-prompt re-check when o.approvalAsked is true (workspace config TOCTOU via readWorkspaceForGateSeam + gateReadIsLoaded, container/keeper re-probe on container fresh launch, keeper/session arrival re-probe when macos-user arrival lock was released, and o.jailRuns re-check on --fresh-home) that refuses cleanly with a Happy-Path next step without launching a conflicting jail/sandbox
c7: Production call-site unit tests in internal/cli/run/liveapplylock_test.go drive Run(*o) directly (not hand-wiring o.promptGuard or calling freshLaunchAfterPrompt directly) so deleting the production prompt-guard or post-prompt re-check wiring in run.go or seal.go fails the suite: covering container fresh launch unlock/re-acquire + concurrent-jail/TOCTOU refusal, macos-user normal launch unlock/re-acquire (homeLock + arrival lock) + concurrent-keeper/TOCTOU refusal, macos-user --fresh-home launch unlock/re-acquire (launchLock + arrival lock) + concurrent-jail refusal, and sealed macos-user launch unlock + TOCTOU refusal
c8: All existing tests in internal/cli/run (including flock_test.go, concurrentstaging_test.go, giveupgate_test.go, concurrentlaunchprep_test.go, liveapplylock_test.go, and AST ordering/enforcement tests in configapproval_test.go, macosuserarm_test.go, herdragent_test.go, legacyhomelate_test.go, housekeepingmacosuser_test.go) pass
````

### item-request-1599942522

**Fix guest npm prefix and isolate unrelated program updates (YOLO-JAIL-100)**

Assignment: **v0.23.0** · proposed rank `r-00030` · census ordinal 9.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Source: Flapboard YOLO-JAIL-100-macos-npm-update-writes-nix-store (high priority, reported by project:yolo-mac/agent on macOS 26.5 arm64 seatbelt-self, yolo 0.22.0+53 at cd75d09d9).

Repro: `yolo -- sh -c "flapboard doctor --client"`.
The `flapboard` launcher attempts to update an unrelated npm MCP server (`chrome-devtools-mcp` 1.16.0 -> 1.17.0) via `npm install -g --prefer-online chrome-devtools-mcp`, which fails with:
`EPERM: operation not permitted, mkdir '/nix/store/...-nodejs-slim-24.22.3/lib'`
and blocks `flapboard` from running at all.

Two defects to fix:
1. Wrong global prefix: the npm-server update path under macos-user/seatbelt-self runs `npm install -g` without targeting the writable guest `~/.npm-global` prefix (e.g. `npm_config_prefix` / npmrc), so npm writes into the read-only nix store.
2. Blast radius: a failed update of npm server X (chrome-devtools-mcp) blocks launching an unrelated program Y (flapboard). Isolate unrelated program launches / degrade to warning + keeping the installed version when an unrelated npm server update fails.

Captured criteria:
c5: npm-server update path under macos-user/seatbelt-self targets the writable guest npm prefix (e.g. ~/.npm-global via npm_config_prefix / npmrc) instead of the read-only nix-store node prefix
c6: A launcher for a program whose pack declares no config surface consuming ctx.mcp_servers (e.g. flapboard) bakes SERVERS_ENABLED=0 and runs no MCP server update, so a failing update of an npm MCP server (e.g. chrome-devtools-mcp) can neither block nor delay its launch (PD-D1); launchers of MCP-consuming packs keep the PD-NF1 refusal and its YOLO_USE_INSTALLED hatch unchanged.
c7: Regression tests cover both the npm prefix wiring on the update path and isolation so a failing npm-server update does not block launching an unrelated program
````

### item-request-1b79115131

**Generate child-safe git-broker URL rewrite rules (YOLO-JAIL-99)**

Assignment: **v0.23.0** · proposed rank `r-00040` · census ordinal 10.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Source: Flapboard YOLO-JAIL-99-git-broker-insteadof-in-gitconfig (reported by project:forms-auto-qa/agent, also reproduced in every pi-subagents child in yolo-jail).

Root cause:
- yolo-jail injects git-broker URL rewrites (url.yolo::git@.insteadOf=git@, https://, ssh://, git+ssh://, ssh+git://) only via GIT_CONFIG_COUNT / GIT_CONFIG_KEY_* / GIT_CONFIG_VALUE_* env vars.
- Upstream pi-subagents intentionally strips `git rev-parse --local-env-vars` (which includes GIT_CONFIG_*) when spawning child runners, causing `git fetch origin` inside children to bypass `yolo::` and fail with SSH host key / publickey errors.
- yolo-jail already renders read-only `~/.config/git/config` on launch with `[user]` and `[core]`.

Fix:
- Emit the `[url "yolo::..."]` `insteadOf` entries in the generated git config file alongside `[user]` and `[core]` whenever the git broker is enabled (across container and macos-user setups where git-broker runs).
- Add regression tests proving git still resolves `yolo::` URL rewrites when `GIT_CONFIG_COUNT`/`GIT_CONFIG_KEY_*`/`GIT_CONFIG_VALUE_*` are stripped.

Captured criteria:
c5: Generated read-only ~/.config/git/config emits [url "yolo::..."] insteadOf rules whenever git-broker is enabled (alongside [user]/[core], across container and macos-user setups)
c6: Child git processes with GIT_CONFIG_COUNT/GIT_CONFIG_KEY_*/GIT_CONFIG_VALUE_* stripped (e.g. pi-subagents children stripping git rev-parse --local-env-vars) still route remotes through yolo::
c7: Regression test pins the production config generator and verifies git url rewrite resolution with GIT_CONFIG_* unset
````

### item-request-e96782652f

**Surface the real pack staging/load error**

Assignment: **v0.23.0** · proposed rank `r-00050` · census ordinal 172.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
When a selected pack fails to stage, fetch, or load during config validation (e.g., host /tmp ENOSPC or I/O error), validation currently silently omits the pack's loopholes and emits a misleading error: 'allow.<pack> names no declared broker source or pack'. Surface the underlying pack staging/load error directly (including OS errors like ENOSPC) and do not blame a valid allow.<pack> entry as an unknown broker source/pack when the named pack is selected in packs and failed to load. Add a regression test.

Captured criteria:
c5: When a selected pack fails to stage, fetch, or load during config validation (e.g. ENOSPC or I/O error), validation reports the underlying pack-load error directly instead of silently omitting the pack and blaming a valid allow.<pack> entry as an unknown broker source or pack.
c6: Add a regression test covering a selected pack that fails to resolve/stage alongside an allow.<pack> entry, verifying the underlying error is surfaced and no misleading 'names no declared broker source or pack' error is emitted.
````

### item-request-1c603c5a9d

**Explain withheld authority and allow.git on git push**

Assignment: **v0.23.0** · proposed rank `r-00060` · census ordinal 175.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Bug in internal/gitbroker/access_push.go:475:
  say := func(string) {}
When predicting a push (`yolo access [--json] -- git push ...`), coverForSnapshot (internal/gitbroker/policy.go:159-185) calls say(...) with the exact reason standing authority was withheld (e.g. `could not read allow.git in user config: <authorityErr>`, or missing `allow.git` ceiling, or skipped packs). Because access_push.go passes a no-op `say`, every diagnostic is silently discarded and `yolo access` returns only a generic:
  verdict: asks / rule: one or more refs need approval

This makes it impossible for a human or agent running `yolo access -- git push origin main` to distinguish a broken live broker config reload from a missing `allow.git` ceiling or an unapplied working-set grant without opening Go source or hunting in `yolo history`.

Fix:
- Capture all `say(...)` notes, `authorityErr`, and skipped-pack notes in `access_push.go`.
- Project them honestly in both JSON (`authority_error`, `warnings`/`notes`, and accurate `why`/`next` naming `yolo stop && yolo` or `yolo check` on the host when `authorityErr != nil`) and human-readable text output.
- Pin with unit tests covering `authorityErr != nil`, missing `allow.git` ceiling, and skipped pack notes at the `access_push` call site.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-0abe0546a8

**Report git authority errors and deduplicate repository JSON**

Assignment: **v0.23.0** · proposed rank `r-00070` · census ordinal 176.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Two defects observed live in `yolo access --json git` (internal/gitbroker/access.go):
1. When standing authority is withheld (e.g. `config.BrokeredGrantKindsWithNotes("git")` returns `authorityErr`), `yolo access --json git` still prints `scope_grants: [{"kind":"branch","repo":"...","name":"main"}]` and `state: "running"` with zero indication that standing authority is currently broken/withheld. Include `authority_error` / `authority_warnings` (and actionable `next` guidance) in the standing JSON and text output whenever live user-config authority cannot be read or packs were skipped.
2. `repositories` contains duplicate entries (observed: `["github.com/mschulkind-oss/yolo-jail","github.com/mschulkind/dotfiles","github.com/mschulkind/dotfiles"]`). Deduplicate `repositories` preserving stable order.
Add unit tests pinning both behaviors.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-8d4902d607

**Make history flags and broker diagnosis discoverable**

Assignment: **v0.23.0** · proposed rank `r-00080` · census ordinal 177.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Goldfish friction observed live while diagnosing a withheld git-broker push grant:
1. `yolo history --last 5` fails with `yolo history does not take --last; see yolo history --help` without showing the actual flag(s) or accepting common tail-style aliases (`--last` / `-n` / `--limit`). Add clean flag support or self-teaching usage hint on unknown flag so humans and agents don't fumble.
2. `yolo config why` on renamed loophole keys (e.g. `loopholes.git-broker`) should point directly to the concrete modern config keys (`requests.git`, `allow.git`) and `yolo access --json git` for live standing.
3. Ensure `yolo access --help` and the `yolo-git` / `explaining-what-happened` built-in skills clearly state the one-command diagnostic path (`yolo access --json git` + `yolo access -- <cmd>` + `yolo history`) so an agent never has to guess which tool answers standing vs. prediction vs. past broker refusals.
Verify with `goldfish check` / unit tests.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-build-git-broker-cancel-latch

**Fix git-broker audit cancellation latch**

Assignment: **v0.23.0** · proposed rank `r-00090` · census ordinal 159.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](v0.23-followups.md#git-broker-cancel-latch).

### item-seatbelt-podman-workloads-pmw3

**Wire verified Podman socket into Seatbelt launches and disclosures (pmw3)**

Assignment: **v0.23.0** · proposed rank `r-00100` · census ordinal 143.

Genuinely unfinished: main contains the PMW2 lifecycle but no EnsurePodmanWorkloads caller in cli/run or exact-socket integration in seatbeltdeny.go. Requires native Mac witness before advertising availability.

[Owning source](../design/seatbelt-podman-workloads-plan.md#task-pmw3-wire-seatbelt-exact-socket-allowlist-seatbelt-self-launch-call-site-setup-refusals-and-disclosures).

### item-seatbelt-podman-workloads-pmw4

**Expose Podman workloads in check, stores, and setup docs (pmw4)**

Assignment: **v0.23.0** · proposed rank `r-00110` · census ordinal 144.

Genuinely unfinished PMW visibility/docs dependent on pmw3 and status helper integration. Keep PMW failure/zero-mount disclosures loud.

[Owning source](../design/seatbelt-podman-workloads-plan.md#task-pmw4-surface-yolo-workloads-in-yolo-check-yolo-stores-and-setup-reference-docs).

## v0.24.0

### item-host-command-checker-hch1

**Add manifest hints and propagate the launcher host OS**

Assignment: **v0.24.0** · proposed rank `r-01010` · census ordinal 23.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/host-command-checker-plan.md#task-hch1-add-manifest-hints-and-propagate-the-launcher-host-os).

### item-host-command-checker-hch2

**Build the zero-side-effect checker and wire its CLI entries**

Assignment: **v0.24.0** · proposed rank `r-01020` · census ordinal 24.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/host-command-checker-plan.md#task-hch2-build-the-zero-side-effect-checker-and-wire-its-cli-entries).

### item-host-command-checker-hch3

**Route the briefing through the live checker**

Assignment: **v0.24.0** · proposed rank `r-01030` · census ordinal 25.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/host-command-checker-plan.md#task-hch3-route-the-briefing-through-the-live-checker).

### item-build-jit-host-launch-convergence

**Converge host launches per kind and retire dropped packs directly**

Assignment: **v0.24.0** · proposed rank `r-01040` · census ordinal 92.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/jit-host-launches.md#converge-host-launches-per-kind-and-retire-dropped-packs-directly).

### item-build-host-floor-deselection-gc

**Reconcile deselected host-floor entries and reclaim old host builds without apply**

Assignment: **v0.24.0** · proposed rank `r-01050` · census ordinal 93.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/jit-host-launches.md#reconcile-deselected-host-floor-entries-and-reclaim-old-host-builds-without-apply).

### item-build-jit-host-readiness

**Ensure only the launched command at host launch and install the rest on first use**

Assignment: **v0.24.0** · proposed rank `r-01060` · census ordinal 94.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/jit-host-launches.md#ensure-only-the-launched-command-at-host-launch-and-install-the-rest-on-first-use).

### item-docs-jit-host-launches-reference

**Record the shipped JIT host launch behavior in the reference docs**

Assignment: **v0.24.0** · proposed rank `r-01070` · census ordinal 95.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/jit-host-launches.md#record-the-shipped-jit-host-launch-behavior-in-the-reference-docs).

### item-build-host-check-coalescing

**Add host-wide singleflight and TTL coalescing for preparation checks**

Assignment: **v0.24.0** · proposed rank `r-01080` · census ordinal 118.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/host-launch-coalescing.md#add-host-wide-singleflight-and-ttl-coalescing-for-preparation-checks).

### item-build-host-slot-cap-and-cpu-hints

**Add host build slot cap and CPU contention hints**

Assignment: **v0.24.0** · proposed rank `r-01090` · census ordinal 119.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/fork-build-dedup-and-git-churn.md#add-host-build-slot-cap-and-cpu-contention-hints).

### item-fork-check-concurrency-t3

**Pin the remaining production build-slot coalescer caller (t3)**

Assignment: **v0.24.0** · proposed rank `r-01100` · census ordinal 152.

Core pool coalescing landed in 18903f15d; explicit runBuildSlot production-callsite coverage remains a distinct acceptance delta. Do not rebuild the feature.

[Owning source](../design/fork-check-concurrency-plan.md#task-t3-wire-checkcoalescer-into-buildpool--advancepool-and-pin-production-call-sites).

### item-batched-go-fork-builds-bgb2

**Run batched Go builds with ordered locks and confined admission (bgb2)**

Assignment: **v0.24.0** · proposed rank `r-01110` · census ordinal 161.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/batched-go-fork-builds-plan.md#task-bgb2-effectful-batched-build-runner-with-multi-lock-ordering-and-confined-per-program-admission).

### item-batched-go-fork-builds-bgb3

**Wire batching into buildPool and pack build; pin callers (bgb3)**

Assignment: **v0.24.0** · proposed rank `r-01120` · census ordinal 162.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/batched-go-fork-builds-plan.md#task-bgb3-wire-go-build-batching-into-buildpool-and-yolo-pack-build-with-call-site-tests).

### item-build-launch-gaps-and-housekeeping

**Cut measured launch gaps and move housekeeping off the critical path**

Assignment: **v0.24.0** · proposed rank `r-01130` · census ordinal 157.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](v0.23-followups.md#launch-unspanned-gaps-and-housekeeping).

### item-build-fresh-skills-and-host-floor-perf

**Cache/overlap fresh skills and parallelize measured host-floor probes**

Assignment: **v0.24.0** · proposed rank `r-01140` · census ordinal 158.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](v0.23-followups.md#fresh-skills-and-host-apply-floor-perf).

### item-request-a931e374d8

**Stage pack trees, host-floor, and setups with Linux FICLONE fallback**

Assignment: **v0.24.0** · proposed rank `r-01150` · census ordinal 171.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Wire `internal/reflink` (`FICLONE` with regular-copy fallback) into Linux staging for `packs/trees`, `host-floor/programs`, `.yolo/setups/*/home`, and per-jail `agents/<jail>/pack-trees/` per `docs/plans/roadmap.md` v0.23 item 32.

Captured criteria:
c5: internal/cli/run/wsstatebeneath.go (copyFileBeneath, copyTreeBeneathExcept) and internal/cli/run/packfastpath.go (copyRegular) use internal/reflink (CloneOrCopyFile) on Linux with transparent regular-copy fallback, preserving os.Root containment, in-place inode semantics, and file permission/exec-bit handling; internal/packstage keeps its direct unix.IoctlFileClone path with no internal imports.
c6: Unit tests under go test -short ./... cover copyFileBeneath, copyTreeBeneathExcept, and copyRegular in internal/cli/run, pinning both invocation of the internal/reflink CloneOrCopyFile path (via a package seam so non-reflink filesystems still fail if wiring is removed, plus live FICLONE when supported) and the regular-copy fallback preserving bytes, permission bits, and os.Root safety, alongside passing internal/reflink tests.
````

### item-part-5bc09e93e9f1079a31391ea3ff6ca19324e59fcab0d848ed750fffba40209c10

**Bound capture retention in store-GC (GC-D3)**

Assignment: **v0.24.0** · proposed rank `r-01160` · census ordinal 30.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Consumer Flapboard ticket: YOLO-JAIL-38-bound-host-store-cache-and-gc (priority: high, reporter: project:sysadmin/agent)

Host disk audit on matt-desktop (2026-12-10) found ~286+ GiB of unbounded growth under ~/.local/share/yolo-jail/ with no size cap or TTL pruning in yolo-store-gc:
- cache/ (234+ GiB): mangle-test (69G), staticcheck (64G), pants (37G), tillr (29G), pex (15G), mangle-tmp (8.8G), plus 100+ leaked ad-hoc temp dirs.
- captures/ (29 GiB): entries (24G), auto (3.9G), staging (981M) — no total size/age budget.
- host-floor/programs/ (14 GiB, 172 retained versions): e.g., 23 pi, 11 claude, 10 copilot, 7 each of 10 tillr* binaries.
- packs/trees/ (9.0 GiB): unpruned pack checkouts.

Requested action:
Add bounded LRU/TTL/keep-N retention policies in yolo-store-gc (and yolo prune) for cache/ (including sweeping stale ad-hoc top-level dirs), captures/, host-floor/programs/ (keep N recent versions), and packs/trees/.


Part captures: Wire GC-D3 capture retention policy into yolo internal store-gc and captures authority

This part is responsible only for this share: Addresses F3 for captures/: docs/design/automatic-store-gc.md (GC-D3) and internal/storegc/policy.go (DefaultPolicy(): 24 GiB high / 18 GiB target, 1000/750 keys, 30d unused / 7d superseded, free-space pressure) already define the capture size/count/age budget, and internal/capturegc already snapshots the capture store, but internal/cli/storegc.go (storeGCPass) is still a no-op stub and internal/cli/run/storefamilies.go (capturesAuthority) only runs superseded-only PruneSupersededCapturesWithOptions. Wire storeGCPass, capturesAuthority, and yolo prune to execute storegc.PlanPass with storegc.DefaultPolicy() under the capture retirement fence, covering complete entries, auto, staging, and deletion backlog while respecting durable pins and automatic-store-gc.md P1-P5.
Leaves to cache: Add bounded size/LRU retention over allowlisted cache/ subdirs and wire cache housekeeping into yolo internal store-gc.
Leaves to host-floor: Add lease-gated retention and pruning for superseded host-floor/programs/ versions.
Leaves to packs-trees: Add reference-gated retention and pruning for unreferenced git pack checkouts under packs/trees/.

Captured criteria:
c5: internal/cli/storegc.go (storeGCPass) and the captures family authority execute storegc.PlanPass with storegc.DefaultPolicy() (GC-D3: 24 GiB high / 18 GiB target, 1000/750 keys, 30d unused / 7d superseded, free-space pressure) under the capture retirement fence, covering complete entries, auto, staging, and deletion backlog.
c6: yolo prune shares the same guarded capture retirement path (automatic-store-gc.md P5) and respects durable pins, live/handed keys, and P1 (unknown means retain).
c7: Unit tests fail if storeGCPass or the captures authority reverts to a no-op or bypasses storegc.PlanPass.
````

### item-part-8cb3883a1e73582174144ab07ab0660378b0425f98f7bd5f9acb1514fbf2e152

**Prune pack-tree checkouts only after reference checks**

Assignment: **v0.24.0** · proposed rank `r-01170` · census ordinal 31.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Consumer Flapboard ticket: YOLO-JAIL-38-bound-host-store-cache-and-gc (priority: high, reporter: project:sysadmin/agent)

Host disk audit on matt-desktop (2026-12-10) found ~286+ GiB of unbounded growth under ~/.local/share/yolo-jail/ with no size cap or TTL pruning in yolo-store-gc:
- cache/ (234+ GiB): mangle-test (69G), staticcheck (64G), pants (37G), tillr (29G), pex (15G), mangle-tmp (8.8G), plus 100+ leaked ad-hoc temp dirs.
- captures/ (29 GiB): entries (24G), auto (3.9G), staging (981M) — no total size/age budget.
- host-floor/programs/ (14 GiB, 172 retained versions): e.g., 23 pi, 11 claude, 10 copilot, 7 each of 10 tillr* binaries.
- packs/trees/ (9.0 GiB): unpruned pack checkouts.

Requested action:
Add bounded LRU/TTL/keep-N retention policies in yolo-store-gc (and yolo prune) for cache/ (including sweeping stale ad-hoc top-level dirs), captures/, host-floor/programs/ (keep N recent versions), and packs/trees/.


Part packs-trees: Add reference-gated retention and pruning for packs/trees/ checkouts

This part is responsible only for this share: Add bounded retention and pruning for unreferenced materialized git pack checkouts under ~/.local/share/yolo-jail/packs/trees/ (owned by internal/packsrc/store.go), wired into both yolo prune (dry-run and --apply) and yolo internal store-gc, and reported in internal/cli/stores/inventory.go. Retain every tree referenced by pack.lock, live containers/jails, or active host-floor/staging links; fail closed (automatic-store-gc.md P1: unknown means retain) whenever lockfiles or runtime state cannot be read.
Leaves to cache: Add bounded size/LRU retention over allowlisted cache/ subdirs and wire cache housekeeping into yolo internal store-gc.
Leaves to captures: Wire GC-D3 capture size/count/age policy into storeGCPass, capturesAuthority, and yolo prune.
Leaves to host-floor: Add lease-gated retention and pruning for superseded host-floor/programs/ versions.

Captured criteria:
c5: Unreferenced pack checkouts under ~/.local/share/yolo-jail/packs/trees/ are reported by yolo prune and reclaimed by yolo prune --apply and yolo internal store-gc.
c6: Checkouts referenced by pack.lock, live containers, or active staging/host-floor links are retained, and unreadable lockfiles or unknown runtime liveness cause the sweep to decline and retain everything (automatic-store-gc.md P1).
c7: yolo stores (internal/cli/stores/inventory.go) reports the packs/trees/ reclaimer and trigger, with unit tests covering live preservation, unreferenced removal, and fail-closed unknown liveness.
````

### item-part-8871eb43d4fa5dad1fe67350f6d0ed4eb4b1491a6f7102ff48fd6765a6369342

**Bound allowlisted caches by size and recency**

Assignment: **v0.24.0** · proposed rank `r-01180` · census ordinal 33.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Consumer Flapboard ticket: YOLO-JAIL-38-bound-host-store-cache-and-gc (priority: high, reporter: project:sysadmin/agent)

Host disk audit on matt-desktop (2026-12-10) found ~286+ GiB of unbounded growth under ~/.local/share/yolo-jail/ with no size cap or TTL pruning in yolo-store-gc:
- cache/ (234+ GiB): mangle-test (69G), staticcheck (64G), pants (37G), tillr (29G), pex (15G), mangle-tmp (8.8G), plus 100+ leaked ad-hoc temp dirs.
- captures/ (29 GiB): entries (24G), auto (3.9G), staging (981M) — no total size/age budget.
- host-floor/programs/ (14 GiB, 172 retained versions): e.g., 23 pi, 11 claude, 10 copilot, 7 each of 10 tillr* binaries.
- packs/trees/ (9.0 GiB): unpruned pack checkouts.

Requested action:
Add bounded LRU/TTL/keep-N retention policies in yolo-store-gc (and yolo prune) for cache/ (including sweeping stale ad-hoc top-level dirs), captures/, host-floor/programs/ (keep N recent versions), and packs/trees/.


Part cache: Add bounded size/LRU retention for allowlisted cache/ subdirs and wire into store-gc

This part is responsible only for this share: Addresses F3/F7 for cache/: internal/prune/cachepurge.go already implements allowlist-only age purging (PurgeCacheByAge / PurgeCacheByAgeFrom) for CachePurgeDefaultSubdirs (which already includes pants and pex), and docs/reference/disk-footprint.md P5 plus internal/prune/cachepurge.go expressly forbid blanket sweeping arbitrary ad-hoc top-level dirs under ~/.local/share/yolo-jail/cache/ (bind-mounted read-write as ~/.cache into every jail). Do NOT implement blanket sweeping of arbitrary ad-hoc top-level dirs under cache/. Instead: (1) wire allowlisted cache/ housekeeping into yolo internal store-gc (not only the launch housekeeping slot), and (2) add a bounded total size / oldest-mtime-first eviction pass over allowlisted CachePurgeDefaultSubdirs (preserving cacheHeld credentials/locks, cachePurgeForbidden profiles, cachePurgeUnits, and CachePurgeBudget). Any override of disk-footprint.md P5 for ad-hoc top-level dirs or adding excluded subdirs like staticcheck requires an explicit owner ruling rather than violating P5.
Leaves to captures: Wire GC-D3 capture size/count/age policy into storeGCPass, capturesAuthority, and yolo prune.
Leaves to host-floor: Add lease-gated retention and pruning for superseded host-floor/programs/ versions.
Leaves to packs-trees: Add reference-gated retention and pruning for unreferenced git pack checkouts under packs/trees/.

Captured criteria:
c5: yolo internal store-gc invokes allowlisted cache/ reclamation alongside yolo prune --apply and the launch housekeeping slot.
c6: Allowlisted CachePurgeDefaultSubdirs enforce a bounded size / oldest-mtime-first eviction pass in addition to the existing age cutoff, preserving cacheHeld credentials/locks, cachePurgeForbidden subdirs, and CachePurgeBudget resumption.
c7: Arbitrary ad-hoc top-level directories under cache/ outside the explicit allowlist are never swept (docs/reference/disk-footprint.md P5 and internal/prune/cachepurge.go allowlist invariant), pinned by a unit test.
````

### item-automatic-store-gc-t7

**Prove end-to-end store-GC acceptance and finish reference docs (t7)**

Assignment: **v0.24.0** · proposed rank `r-01190` · census ordinal 274.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/automatic-store-gc-plan.md#task-t7-end-to-end-acceptance-tests-and-shipped-reference-documentation).

## v0.25.0

### item-generalized-service-sign-in-t1

**Add host-only `yolo auth logout`**

Assignment: **v0.25.0** · proposed rank `r-02010` · census ordinal 104.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/generalized-service-sign-in-plan.md#task-t1-add-host-only-yolo-auth-logout).

### item-generalized-service-sign-in-t2

**Wire `yolo allow`/`yolo request auth_services` and workspace approval-gate persistence**

Assignment: **v0.25.0** · proposed rank `r-02020` · census ordinal 105.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/generalized-service-sign-in-plan.md#task-t2-wire-yolo-allowyolo-request-auth_services-and-workspace-approval-gate-persistence).

### item-generalized-service-sign-in-t3

**Wire `pack-brokers-http` `auth_service` consumer binding**

Assignment: **v0.25.0** · proposed rank `r-02030` · census ordinal 106.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/generalized-service-sign-in-plan.md#task-t3-wire-pack-brokers-http-auth_service-consumer-binding).

### item-generalized-service-sign-in-t4

**Migrate existing `sign_in = "once"` MCP servers to default-off per-workspace grants**

Assignment: **v0.25.0** · proposed rank `r-02040` · census ordinal 107.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/generalized-service-sign-in-plan.md#task-t4-migrate-existing-sign_in--once-mcp-servers-to-default-off-per-workspace-grants).

### item-generalized-service-sign-in-t5

**Wire live grant revocation, non-header MCP fallback disclosure, and cross-workspace isolation tests**

Assignment: **v0.25.0** · proposed rank `r-02050` · census ordinal 108.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/generalized-service-sign-in-plan.md#task-t5-wire-live-grant-revocation-non-header-mcp-fallback-disclosure-and-cross-workspace-isolation-tests).

### item-pack-free-http-proxy-t1

**Reconcile Apple Container setup parity and honest launch notice (`PFHP-D8`)**

Assignment: **v0.25.0** · proposed rank `r-02060` · census ordinal 96.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/pack-free-http-proxy-plan.md#task-t1-reconcile-apple-container-setup-parity-and-honest-launch-notice-pfhp-d8).

### item-pack-free-http-proxy-t2

**Pin launch-gate, namespace-isolation, combined-mode, and CLI tests (`PFHP-D7`)**

Assignment: **v0.25.0** · proposed rank `r-02070` · census ordinal 97.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/pack-free-http-proxy-plan.md#task-t2-pin-launch-gate-namespace-isolation-combined-mode-and-cli-tests-pfhp-d7).

### item-pack-free-http-proxy-t3

**Prove pack-free proxy behavior in a real jail (t3)**

Assignment: **v0.25.0** · proposed rank `r-02080` · census ordinal 98.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/pack-free-http-proxy-plan.md#task-t3-add-real-jail-end-to-end-integration-test-integrationpackfreehttpproxy_testgo).

### item-pack-free-http-proxy-t4

**Finish pack-free proxy reference documentation (t4)**

Assignment: **v0.25.0** · proposed rank `r-02090` · census ordinal 99.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/pack-free-http-proxy-plan.md#task-t4-update-evergreen-reference-docs-loophole-systemmd-and-user-configmd).

### item-gme-browser-ui

**Add typed-form and URL elicitation to the browser queue**

Assignment: **v0.25.0** · proposed rank `r-02100` · census ordinal 110.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/generic-mcp-elicitation.md#add-typed-form-and-url-elicitation-to-the-browser-queue).

### item-gme-mcp-proxy

**Add host MCP proxy mediation for server elicitations**

Assignment: **v0.25.0** · proposed rank `r-02110` · census ordinal 111.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/generic-mcp-elicitation.md#add-host-mcp-proxy-mediation-for-server-elicitations).

### item-approval-experience-browser-trust-boundary-bt3

**Prove read-only boundary on real host, jail, and macOS (bt3)**

Assignment: **v0.25.0** · proposed rank `r-02120` · census ordinal 231.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/approval-experience/browser-trust-boundary-plan.md#task-bt3-real-host-real-jail-and-macos-read-only-boundary-verification-t1-t2-t11-mounted-view-t12-yolo-host-run).

### item-approval-experience-browser-trust-boundary-bt4

**Verify the real desktop opener (bt4)**

Assignment: **v0.25.0** · proposed rank `r-02130` · census ordinal 232.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/approval-experience/browser-trust-boundary-plan.md#task-bt4-real-desktop-opener-check-l4).

### item-approval-experience-browser-trust-boundary-bt5

**Build decision backend with view digests and nonces (bt5)**

Assignment: **v0.25.0** · proposed rank `r-02140` · census ordinal 233.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/approval-experience/browser-trust-boundary-plan.md#task-bt5-decision-backend--view-digest-nonces-post-apidecision-and-unit-tests-t14t20).

### item-approval-experience-browser-trust-boundary-bt6

**Build decision UI and browser tests (bt6)**

Assignment: **v0.25.0** · proposed rank `r-02150` · census ordinal 234.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/approval-experience/browser-trust-boundary-plan.md#task-bt6-decision-ui-and-browser-tests-t16-ui-half).

### item-approval-experience-browser-trust-boundary-bt7

**Prove mutation gates in real jail and macOS (bt7)**

Assignment: **v0.25.0** · proposed rank `r-02160` · census ordinal 235.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/approval-experience/browser-trust-boundary-plan.md#task-bt7-real-jail-and-macos-mutation-gate-verification-t21).

### item-approval-experience-browser-trust-boundary-bt8

**Record final boundary evidence and graduate the design (bt8)**

Assignment: **v0.25.0** · proposed rank `r-02170` · census ordinal 236.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/approval-experience/browser-trust-boundary-plan.md#task-bt8-record-final-evidence-and-graduate-the-design).

## Later

### item-request-01fcc3f3e6

**YOLO-JAIL-94 Preserve loopholes/ when staging a local pack's committed branch tip**

Assignment: **Later** · proposed rank `r-10010` · census ordinal 22.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Reported in Flapboard YOLO-JAIL-94 (follow-up to YOLO-JAIL-92): when a pack with local = ~/code/flapboard is at or ahead of origin/main, yolo stages its committed branch tip into yolo-pack-workingtree-* without loopholes/flapboard even though loopholes/flapboard/loophole.toml is committed on HEAD. This causes yolo -- pi and yolo config check to refuse the pack's loophole and broker authority; bypassing the local stager (when behind origin/main) succeeds.

Captured criteria:
c5: When staging a pack configured with local = <clone> from its committed branch tip into yolo-pack-workingtree-*, include loopholes/ (and all other committed pack contribution directories) identically to a pack-store checkout.
c6: Add a regression test pinning a local pack with committed loopholes/<name>/loophole.toml (at or ahead of origin/main) so staging and config validation resolve the loophole directory and broker declaration without missing-directory warnings.
c7: Scope strictly to local-pack committed-tip staging; do not alter pack-store checkout semantics or dirty-tree opt-in behavior.
````

### item-part-ee2e1ee5e0a9821dfdb041b2adc43d013f161d25c962ba8c082c312b0617d2e6

**YOLO-JAIL-58 Run the YOLO-JAIL-58 git-fixture tests green and fix any failure**

Assignment: **Later** · proposed rank `r-10020` · census ordinal 27.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Consumer bug YOLO-JAIL-58 from hs-mbp:
1. A fork whose patch branch fails to merge into upstream (e.g. pi) must refuse ONLY programs provided by that fork, never unrelated host-wrapped tools (e.g. flapboard). Unrelated wrapped tools should run with a concise one-line warning naming the broken fork and repair.
2. Fail fast on fork patch-merge refusals BEFORE starting unrelated launch builds (not after 44s of builds).
3. When a fork patch merge fails against a stale cached patch branch, re-fetch that branch first (or when >1h old) and include `yolo pack update` in the repair text.
4. Do not block an unrelated wrapped tool call on another program's host-floor rebuild (e.g. flapboard waiting 86s for a pi rebuild).
Add targeted unit tests pinning each behavior.


Part verify-patch-fixture-suite: [YOLO-JAIL-58] Run the YOLO-JAIL-58 git-fixture tests green and fix any failure

This part is responsible only for this share: The closing check could not run the git-fixture tests for this item: the lane's git shim refuses the core.hooksPath=/dev/null override that the pack store deliberately passes (internal/packsrc/store.go, replay.go), so the fixture tests stopped at setup. Keep that override in production. Run the named fixture tests with a git that permits it (the real git binary, or CI), including the tests the new parts add, and fix any test or code failure found, so every behavior in this item is shown green rather than inferred by inspection.
Leaves to bypass-path-one-line-warning: Implementing the one-line warning under the patch-failure hatch.
Leaves to conflict-check-before-any-build: Implementing check-before-build ordering.
Leaves to fail-fast-before-builds: Behavior already landed; this part only fixes defects the fixture run reveals.
Leaves to isolate-patch-refusal: Behavior already landed; this part only fixes defects the fixture run reveals.
Leaves to no-unrelated-floor-wait: Behavior already landed; this part only fixes defects the fixture run reveals.
Leaves to no-unrelated-program-floor-wait: Implementing the generalized no-wait path.
Leaves to refetch-stale-patch-branch: Behavior already landed; this part only fixes defects the fixture run reveals.
Leaves to restore-unrelated-patch-warning: The warning when the broken fork has no floor entry.

Captured criteria:
c5: go test -short ./internal/cli ./internal/packsrc -run 'Test(Host.*(Patch|AnotherForksFloor)|AnotherForksPatch|AKnownPatch|APatchRefusal|ARecordedPatch|AnAdvancesPatch|AnExtensionPatch|AWalkRefetches|AConflictThatSurvives|ThePatchBranchRepairHint)' -count=1 exits 0 when run with a git that permits core.hooksPath, and the result names that git.
c6: The pack store's core.hooksPath=/dev/null override is not removed or weakened to make the fixtures run.
c7: Any failure the run reveals is fixed in code or tests, with the test kept.
````

### item-request-c7c21efc6d

**Isolate patch failures/unrelated builds and refresh stale patch branches (YOLO-JAIL-58)**

Assignment: **Later** · proposed rank `r-10030` · census ordinal 28.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Consumer bug YOLO-JAIL-58 from hs-mbp:
1. A fork whose patch branch fails to merge into upstream (e.g. pi) must refuse ONLY programs provided by that fork, never unrelated host-wrapped tools (e.g. flapboard). Unrelated wrapped tools should run with a concise one-line warning naming the broken fork and repair.
2. Fail fast on fork patch-merge refusals BEFORE starting unrelated launch builds (not after 44s of builds).
3. When a fork patch merge fails against a stale cached patch branch, re-fetch that branch first (or when >1h old) and include `yolo pack update` in the repair text.
4. Do not block an unrelated wrapped tool call on another program's host-floor rebuild (e.g. flapboard waiting 86s for a pi rebuild).
Add targeted unit tests pinning each behavior.

Captured criteria:
c5: A fork patch-merge failure refuses only programs provided by that fork; unrelated host-wrapped tools (e.g. flapboard) run with a one-line warning naming the broken fork and repair.
c6: Fork patch-merge failure refuses BEFORE starting unrelated launch builds (not after 44s of builds).
c7: When a fork patch merge fails against a stale cached patch branch, re-fetch that branch first (or if >1h old) and include 'yolo pack update' in the repair hint.
c8: An unrelated wrapped tool call does not block waiting for another program's host-floor rebuild (e.g. flapboard waiting 86s for a pi rebuild).
````

### item-design-design-circleci-style-build-caches

**CircleCI-style keyed build caches and extra tool caches for sealed builds**

Assignment: **Later** · proposed rank `r-10040` · census ordinal 29.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/circleci-style-build-caches.md).

### item-request-4589cf57c6

**YOLO-JAIL-38 Bound ~/.local/share/yolo-jail/{cache,captures,host-floor,packs} growth (~286+ GiB unpruned)**

Assignment: **Later** · proposed rank `r-10050` · census ordinal 34.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Consumer Flapboard ticket: YOLO-JAIL-38-bound-host-store-cache-and-gc (priority: high, reporter: project:sysadmin/agent)

Host disk audit on matt-desktop (2026-12-10) found ~286+ GiB of unbounded growth under ~/.local/share/yolo-jail/ with no size cap or TTL pruning in yolo-store-gc:
- cache/ (234+ GiB): mangle-test (69G), staticcheck (64G), pants (37G), tillr (29G), pex (15G), mangle-tmp (8.8G), plus 100+ leaked ad-hoc temp dirs.
- captures/ (29 GiB): entries (24G), auto (3.9G), staging (981M) — no total size/age budget.
- host-floor/programs/ (14 GiB, 172 retained versions): e.g., 23 pi, 11 claude, 10 copilot, 7 each of 10 tillr* binaries.
- packs/trees/ (9.0 GiB): unpruned pack checkouts.

Requested action:
Add bounded LRU/TTL/keep-N retention policies in yolo-store-gc (and yolo prune) for cache/ (including sweeping stale ad-hoc top-level dirs), captures/, host-floor/programs/ (keep N recent versions), and packs/trees/.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-2dd7da3159

**YOLO-JAIL-11 Per-program opt-out from host_wrappers; quiet wrapper output**

Assignment: **Later** · proposed rank `r-10060` · census ordinal 37.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Consumer Flapboard ticket: YOLO-JAIL-11-per-program-host-wrapper-optout (priority: normal, status: triaged)

## Context
`host_management = "own"` turns on `host_wrappers`. Adding the flapboard pack (program `flapboard`, via = "pack") put `~/.local/share/yolo-jail/bin/wrap/flapboard` ahead of `~/.local/bin/flapboard`, which `just deploy` installs as the host daemon/CLI binary. The first bare `flapboard projects` on the host then:
- built the pack's copy in a sealed jail and ran a full `yolo host apply`,
- printed about 40 lines (profile warnings, credential routing, render sync, leftover-file notices) around the actual output, which buries a tool meant for scripts and agents,
- ran the pack's build instead of the deployed daemon's binary, so CLI and daemon can come from different commits.

## Ask
- A per-program opt-out (for example `host_wrappers = { except = ["flapboard"] }`, or a pack-level `host = false` on `[[program]]`), since `host_wrappers = false` would also drop the claude/pi wrappers that carry Bedrock credentials.
- Wrapper diagnostics on stderr only, and silent when nothing changed.

Version: yolo-jail 0.21.0+286.g3b99602d1517, linux/x86_64

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-5a0a486aeb

**YOLO-JAIL-32 Provide dedicated non-btrfs Tier-2 local scratch mount (TILLR_SCRATCH_DIR) and ionice in jail**

Assignment: **Later** · proposed rank `r-10070` · census ordinal 39.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Consumer Flapboard ticket: YOLO-JAIL-32-tier2-local-scratch-mount-and (priority: normal, status: triaged)

During our btrfs metadata-lock investigation with @sysadmin (TILLR-86), we implemented a 3-tier storage architecture across tillr (Tier 1 tmpfs for throwaway scratch/detached pools, Tier 2 local fast scratch that survives jail restarts for warm lane worktree pools / preserved deps / shared language caches / logs, Tier 3 backed-up workspace for .git and state.db).

Two jail environment gaps we hit:
1. **No dedicated non-btrfs Tier-2 scratch mount:** Without a separate local scratch filesystem (e.g. XFS/ext4/unbacked subvolume exposed via `TILLR_SCRATCH_DIR`), Tier-2 warm lane worktrees still fall back to backed-up workspace btrfs, so 20-lane bursts still contend on `btrfs_tree_read_lock_nested`.
2. **`ionice` is not installed in the jail image:** Background cleanup/pruning tasks can use `nice -n 19` but cannot lower I/O priority with `ionice -c3`.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-d58d10c5e1

**YOLO-JAIL-97 (1/4): Map CURRENT=evergreen in .vantage.toml, fix DECIDED ref docs, retire graduated design docs**

Assignment: **Later** · proposed rank `r-10080` · census ordinal 40.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Part 1 of 4 for YOLO-JAIL-97-map-current-stage-to-evergreen:
1. In `.vantage.toml` under `[planning.stages]`, change `CURRENT = "built"` to `CURRENT = "evergreen"`.
2. Fix `stage: DECIDED` on `docs/reference/claude-oauth-interposition.md` and `docs/reference/pack-system-plan.md` (use `stage: CURRENT` or archive/reclassify appropriately).
3. Verify absorption and retire/delete already-graduated files in `docs/design/`:
   - `docs/design/toml-scoped-pack-imports.md` (already graduated to `docs/reference/toml-scoped-pack-imports/`)
   - `docs/design/jail-state-separation-design.md`
   - `docs/design/live-config-apply.md`
   - `docs/design/isolated-agent-model-auth.md`
   - `docs/design/pack-declared-file-diagnostics.md`
   Repoint all inbound links across the repo and verify with `uvx vantage-check`.

Captured criteria:
c5: .vantage.toml maps CURRENT = "evergreen" under [planning.stages].
c6: docs/reference/claude-oauth-interposition.md and docs/reference/pack-system-plan.md no longer carry stage: DECIDED.
c7: Already-graduated/superseded docs/design/ files (toml-scoped-pack-imports.md, jail-state-separation-design.md, live-config-apply.md, isolated-agent-model-auth.md, pack-declared-file-diagnostics.md) are retired/removed with all inbound links repointed and uvx vantage-check green.
````

### item-request-ee6ab4b365

**Workspace launch lock: report holder PID/command/phase/TTY and avoid holding lock across interactive prompts**

Assignment: **Later** · proposed rank `r-10090` · census ordinal 44.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Owner hit an opaque wait when another terminal had a forgotten interactive `yolo config apply` approval prompt open:
`Waiting for concurrent jail launch in workspace /home/matt/code/forms-auto-qa (lock yolo-forms-auto-qa-ccf65bde-podman-self.lock)...`
while `yolo stop` reported `No jail running for this workspace`.

Fix in `internal/cli/run/flock.go`, its callers (`yolo config apply`, startup config-diff approval), and `yolo stop`:
1. Never open the lock file with `O_TRUNC` before holding the flock (`O_CREATE|O_RDWR` instead). Write a small JSON holder record (`pid`, `command`, `phase`, `tty`, `started_at`) only after acquiring the exclusive flock, and expose a method to update `phase`.
2. On `EWOULDBLOCK`/`EAGAIN`, read the holder record and print a Happy-Path notice naming the holder PID, command, phase (e.g., `waiting for approval prompt`), TTY, elapsed time, and next step (switch to that terminal to approve/cancel, or `kill <pid>`). Keep compatibility with existing `flock_test.go` / `concurrentstaging_test.go` / `giveupgate_test.go` / `concurrentlaunchprep_test.go` assertions (or update cleanly).
3. Avoid holding the exclusive workspace launch lock across interactive y/N approval prompts where safe (prompt before taking the lock or release/re-acquire with race-safe re-check).
4. In `yolo stop`, when no container is running, non-blockingly probe the workspace lock and report any active holder so the user immediately sees a parked launch/apply terminal.

Captured criteria:
c5: acquireWorkspaceLock opens with O_CREATE|O_RDWR (never pre-truncating before holding the flock), writes holder metadata (pid, command, phase, tty, started_at) after acquiring, and contention output names holder PID/command/phase/TTY/age plus a Happy-Path next step
c6: Interactive y/N approval prompts (yolo config apply and startup config-diff confirmation) do not hold the exclusive workspace launch lock while blocked on user input (or update phase cleanly when held) with race-safe re-check
c7: When yolo stop finds no running container for a workspace, it probes the workspace lock non-blockingly and reports any active holder (PID/command/phase/TTY) so a parked launch/apply is immediately visible
c8: Unit tests cover holder metadata without pre-truncation, contention diagnostics + existing flock test compatibility, prompt lock handling, and yolo stop lock-holder reporting
````

### item-request-e4b57d82b2

**YOLO-JAIL-97 (2b/4): Graduate docs/design/confinement-mode-strategies.md per CMS-D4**

Assignment: **Later** · proposed rank `r-10100` · census ordinal 45.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Part 2b of 4 for YOLO-JAIL-97 (OQ-DT1 split of former item-request-293fe979c8). Build-seat doc maintenance is authorized (do not alter settled design decisions or owner rulings): verify section-by-section absorption of docs/design/confinement-mode-strategies.md (t5 landed in 9e574959e) per CMS-D4, graduate into its settled docs/reference/ target, repoint all inbound links (leaving verbatim docs/intake/*.txt untouched), delete docs/design/confinement-mode-strategies.md (and companion plan if built), and verify touched/linked Markdown files with uvx vantage-check.

Captured criteria:
c5: docs/design/confinement-mode-strategies.md is graduated per CMS-D4 with section-by-section absorption verified and deleted.
c6: All inbound docs/ links and code-comment path citations are repointed (leaving verbatim docs/intake/*.txt untouched).
c7: uvx vantage-check passes with 0 errors on every Markdown file created, edited, or carrying a repointed inbound link.
````

### item-part-6c88f9bdf1ab862cf1efad66e5a8906419a14a8f7bd17c4d22f624fcc9bb86c3

**Surface unmet precondition reason when macosUserPreflight declines fork builds or auto-capture**

Assignment: **Later** · proposed rank `r-10110` · census ordinal 46.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
From Mac lab report `docs/lab-reports/2026-12-09-mac-seatbelt-self-home-workspace-skips-fork-builds.md` (commit `9620db3b9` on `origin/main`, observed on macOS 26.5 at `d7066a180`):

### Bug
In `seatbelt-self` (run-as-you mode) with a workspace inside `$HOME` (e.g. `~/code/forms`), ALL fork builds and installer auto-captures are silently skipped, causing every fork-built program (`pi`, `tillr`, `flapboard`, etc.) to fail provisioning with `"the launch that started this jail built no <bin> (a launcher older than the fork route, or a jail with no capture store)"`.

### Root Cause
1. `internal/cli/run/run.go:887-896` (`runForkBuildSlotAndRefusals`) and `internal/cli/run/autocapture.go:112,123` (`autoCaptureMacosUser`) gate on `o.macosUserPreflight()`.
2. `macosUserPreflight()` calls `macosuser.PreflightLaunch(probes(), o.Workspace)` → `unmetLaunchPrecondition(p, workspace)` (`internal/macosuser/preconditions.go:404`), which walks the **account-mode** `LaunchPreconditions()` list — including `workspace-location` (`PreconditionNeutralGround`).
3. Run-as-you (`seatbelt-self`) only checks `selfModePreconditionIDs` (`unmetSelfModePrecondition`), which deliberately allows workspaces anywhere including `$HOME`. So `macosUserPreflight()` returns `false`, silently skips fork builds + auto-capture, and then the `seatbelt-self` backend does NOT refuse, launching a broken jail with zero builds.

### Required Fix
1. **Make `macosUserPreflight` / `macosuser.PreflightLaunch` mode-aware**: check `unmetSelfModePrecondition` when the launch is run-as-you (`seatbelt-self`), and the full `unmetLaunchPrecondition` list only for account mode (`seatbelt-yolo-account`). Check every caller of `PreflightLaunch` / `macosUserPreflight` (`run.go`, `autocapture.go`, etc.) so both fork-build and auto-capture use the launch's actual mode.
2. **No silent skip on mismatch**: if the preflight gate ever declines to run fork builds/auto-capture, record/surface the unmet precondition reason clearly (so if a backend does not refuse, we never silently fall through to a generic "launcher older than the fork route" error).
3. **Tests first (pin call sites, not just helpers)**:
   - Add a failing test first proving that a `seatbelt-self` launch with a workspace inside a temporary `$HOME` runs both the fork-build slot and auto-capture (pinning the `run.go` + `autocapture.go` call sites), while a `seatbelt-yolo-account` launch with the same home workspace still skips both.
   - Verify with `just test-fast` and `just lint-ci` (including `GOOS=darwin`).


Part preflight-decline-reason: Surface unmet precondition reason when macosUserPreflight declines fork builds or auto-capture

This part is responsible only for this share: When macosUserPreflight declines to run fork builds (internal/cli/run/run.go) or auto-capture (internal/cli/run/autocapture.go), record and surface the unmet precondition reason clearly instead of skipping silently, so if a backend does not refuse, the launch never silently falls through to a generic "launcher older than the fork route" error. Pin the decline-reason reporting with tests covering both call sites while preserving backend refusal behavior when the backend does refuse. Verify with just test-fast and just lint-ci (including GOOS=darwin).
Leaves to mode-aware-preflight: Making macosuser.PreflightLaunch and Options.macosUserPreflight() mode-aware for seatbelt-self vs seatbelt-yolo-account and pinning the home-workspace fork-build and auto-capture call sites.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-615e2bdff1

**Fix seatbelt-self home workspace skipping fork builds & auto-capture (mode-aware macosUserPreflight)**

Assignment: **Later** · proposed rank `r-10120` · census ordinal 47.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
From Mac lab report `docs/lab-reports/2026-12-09-mac-seatbelt-self-home-workspace-skips-fork-builds.md` (commit `9620db3b9` on `origin/main`, observed on macOS 26.5 at `d7066a180`):

### Bug
In `seatbelt-self` (run-as-you mode) with a workspace inside `$HOME` (e.g. `~/code/forms`), ALL fork builds and installer auto-captures are silently skipped, causing every fork-built program (`pi`, `tillr`, `flapboard`, etc.) to fail provisioning with `"the launch that started this jail built no <bin> (a launcher older than the fork route, or a jail with no capture store)"`.

### Root Cause
1. `internal/cli/run/run.go:887-896` (`runForkBuildSlotAndRefusals`) and `internal/cli/run/autocapture.go:112,123` (`autoCaptureMacosUser`) gate on `o.macosUserPreflight()`.
2. `macosUserPreflight()` calls `macosuser.PreflightLaunch(probes(), o.Workspace)` → `unmetLaunchPrecondition(p, workspace)` (`internal/macosuser/preconditions.go:404`), which walks the **account-mode** `LaunchPreconditions()` list — including `workspace-location` (`PreconditionNeutralGround`).
3. Run-as-you (`seatbelt-self`) only checks `selfModePreconditionIDs` (`unmetSelfModePrecondition`), which deliberately allows workspaces anywhere including `$HOME`. So `macosUserPreflight()` returns `false`, silently skips fork builds + auto-capture, and then the `seatbelt-self` backend does NOT refuse, launching a broken jail with zero builds.

### Required Fix
1. **Make `macosUserPreflight` / `macosuser.PreflightLaunch` mode-aware**: check `unmetSelfModePrecondition` when the launch is run-as-you (`seatbelt-self`), and the full `unmetLaunchPrecondition` list only for account mode (`seatbelt-yolo-account`). Check every caller of `PreflightLaunch` / `macosUserPreflight` (`run.go`, `autocapture.go`, etc.) so both fork-build and auto-capture use the launch's actual mode.
2. **No silent skip on mismatch**: if the preflight gate ever declines to run fork builds/auto-capture, record/surface the unmet precondition reason clearly (so if a backend does not refuse, we never silently fall through to a generic "launcher older than the fork route" error).
3. **Tests first (pin call sites, not just helpers)**:
   - Add a failing test first proving that a `seatbelt-self` launch with a workspace inside a temporary `$HOME` runs both the fork-build slot and auto-capture (pinning the `run.go` + `autocapture.go` call sites), while a `seatbelt-yolo-account` launch with the same home workspace still skips both.
   - Verify with `just test-fast` and `just lint-ci` (including `GOOS=darwin`).

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-design-design-generic-mcp-elicitation

**Generic MCP Form and URL Elicitation Across Host Approvals and MCP Proxies**

Assignment: **Later** · proposed rank `r-10130` · census ordinal 48.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/generic-mcp-elicitation.md).

### item-part-09fdbc07747633ba791bf35ec5d1fbad1c5743baa9f265e284bd9f2069e9eeab

**Emit concise success output and error-only post-write check for yolo config set/add/unset**

Assignment: **Later** · proposed rank `r-10140` · census ordinal 49.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Owner reported that running a simple `yolo config set ephemeral_storage '"tmpfs"' --user` dumps ~35 lines of confusing, distracting, and contradictory output:
1. A noisy version banner (`yolo-jail 0.21.0+... | linux/x86_64 | host`) on a quick config edit verb.
2. Multi-line pre-existing warnings (`warning: your config already has 4 problems that this edit left as they are: ...`) followed immediately by `Merged config is semantically valid` and `Summary: 6 passed` — directly contradicting itself.
3. The entire 25-line `yolo config check` report, including a 7-line `Scope` section listing everything `config check` did NOT check.

Fix `yolo config set` (and sibling `add`/`unset` edit verbs):
- On success, emit only the concise file path, diff, and `Written.` (plus a single-line hint like `Note: 4 pre-existing config warnings (run \`yolo config check\` to inspect)` if there are pre-existing warnings — not the full warning body and never the full 25-line `Config Check` + `Scope` dump).
- Still run post-write validation, surfacing full details only if the edit introduced a validation error.
- Reconcile `config check` vs `configedit` warning accounting so a config with pre-existing warnings never prints both "4 problems" and "Merged config is semantically valid / 6 passed" without acknowledging the warnings.
- Remove the noisy version banner from `yolo config set`/`add`/`unset`, consistent with Goldfish CLI hygiene.
- Add/update unit tests in `internal/cli` / `internal/configedit` pinning the concise output and error path.


Part concise-output: Emit concise success output and error-only post-write check for yolo config set/add/unset

This part is responsible only for this share: Update yolo config set, add, and unset in internal/cli/configeditverbs.go and internal/cli/configeditpreexisting.go so successful writes print only the file path, diff, and Written. confirmation (plus a single-line hint like `Note: N pre-existing config warnings (run \`yolo config check\` to inspect)` when pre-existing warnings exist, rather than the full multi-line warning body or the full Config Check and Scope dump). Keep post-write validation running and surface full validation details only when the edit introduces a validation error. Add or update unit tests in internal/cli and internal/configedit pinning the concise success output, single-line pre-existing warning hint, and validation error path.
Leaves to no-banner: Remove the startup version banner from yolo config set, add, and unset in command dispatch.
Leaves to warning-accounting: Reconcile config check vs configedit warning accounting so pre-existing warnings never contradict a passing check summary.

Captured criteria:
c5: yolo config set, add, and unset print only the file path, diff, and Written. confirmation on success without the full Config Check or Scope report
c6: When pre-existing config warnings exist on a successful edit, yolo config set, add, and unset emit a single-line hint directing the user to run yolo config check instead of the full warning body
c7: Post-write validation still runs after yolo config set, add, and unset and surfaces full validation details only when the edit introduces a validation error
c8: Unit tests in internal/cli and internal/configedit cover concise success output, the single-line pre-existing warning hint, and the validation error path
````

### item-request-dd46e74bba

**Clean up noisy and contradictory output of yolo config set/add/unset**

Assignment: **Later** · proposed rank `r-10150` · census ordinal 50.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Owner reported that running a simple `yolo config set ephemeral_storage '"tmpfs"' --user` dumps ~35 lines of confusing, distracting, and contradictory output:
1. A noisy version banner (`yolo-jail 0.21.0+... | linux/x86_64 | host`) on a quick config edit verb.
2. Multi-line pre-existing warnings (`warning: your config already has 4 problems that this edit left as they are: ...`) followed immediately by `Merged config is semantically valid` and `Summary: 6 passed` — directly contradicting itself.
3. The entire 25-line `yolo config check` report, including a 7-line `Scope` section listing everything `config check` did NOT check.

Fix `yolo config set` (and sibling `add`/`unset` edit verbs):
- On success, emit only the concise file path, diff, and `Written.` (plus a single-line hint like `Note: 4 pre-existing config warnings (run \`yolo config check\` to inspect)` if there are pre-existing warnings — not the full warning body and never the full 25-line `Config Check` + `Scope` dump).
- Still run post-write validation, surfacing full details only if the edit introduced a validation error.
- Reconcile `config check` vs `configedit` warning accounting so a config with pre-existing warnings never prints both "4 problems" and "Merged config is semantically valid / 6 passed" without acknowledging the warnings.
- Remove the noisy version banner from `yolo config set`/`add`/`unset`, consistent with Goldfish CLI hygiene.
- Add/update unit tests in `internal/cli` / `internal/configedit` pinning the concise output and error path.

Captured criteria:
c5: yolo config set/add/unset prints only the concise edit diff and Written. confirmation (no version banner and no 25-line full Config Check / 7-line Scope disclaimer dump on success); validation still runs and reports errors on failure, and pre-existing warning counts never contradict a passing check summary; covered by unit tests in internal/cli and internal/configedit
````

### item-part-99f019d0dba863a74643c7a5f334cc1c30f4f19f1c2db5a0caedd12914d5c498

**Document high-RAM btrfs ephemeral_storage=tmpfs guidance and add yolo check hint**

Assignment: **Later** · proposed rank `r-10160` · census ordinal 51.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
From Flapboard `YOLO-JAIL-21-disk-space-gc-and-tmpfs` (filed by `project:sysadmin/agent` after a 2026-12-08 `btdu` survey on `matt-desktop`, root NVMe 94% full):

Measured footprint:
- `~/.local/share/yolo-jail`: 93.7 GiB (`cache/` 73.2 GiB, `captures/` 11.0 GiB)
- Rootless Podman images: 44.43 GiB reclaimable (41 images, only 7 active)
- 10 of 11 running jails still use `ephemeral_storage = "volume"` (btrfs-backed `/tmp`), writing 681.5 GiB in 20h (`TILLR-54` showed `ephemeral_storage = "tmpfs"` cuts btrfs fsyncs ~5x).

Tasks:
1. Audit why 41 Podman images (44.43 GiB) and 11 GiB `captures/` + 73 GiB `cache/` accumulated despite existing image reapers (`internal/image`, `docs/reference/image-retention.md`) and `yolo prune` (`internal/prune`, `docs/reference/disk-footprint.md`). Identify any reaper/prune gaps (e.g. unpruned `captures/`, stale `cache/*` subdirs, uncollected Podman images) and add automatic or `yolo prune` reclamation with size/age caps where safe.
2. Document and surface `yolo config set ephemeral_storage tmpfs --user` as the recommended host-wide default on high-RAM workstations (especially btrfs hosts, cross-referencing `SYSADMIN-2` `c7` in `docs/reference/io-priority.md` and `docs/reference/disk-footprint.md`), and consider whether `yolo check` / `yolo stores` should hint when a btrfs host with ample RAM is running volume-backed `/tmp`.


Part tmpfs-guidance: Document high-RAM btrfs ephemeral_storage=tmpfs guidance and add yolo check hint

This part is responsible only for this share: Document yolo config set ephemeral_storage tmpfs --user as the recommended host-wide default on high-RAM workstations (especially Linux btrfs hosts, where volume-backed /tmp amplifies btrfs writes and fsyncs) in docs/design/io-priority.md (note: the tree path is docs/design/io-priority.md, not docs/reference/io-priority.md, and do not add broken references to external tickets SYSADMIN-2 c7 or TILLR-54), docs/reference/disk-footprint.md, and internal/cli/config_ref.txt. Settled design decision (designer's, reversible by the owner) for the hint: yolo check (not yolo stores, which remains inventory-only) emits a non-blocking advisory hint naming yolo config set ephemeral_storage tmpfs --user on Linux Podman hosts when all three hold: (1) effective ephemeral_storage is "volume", (2) the container or global storage filesystem is btrfs, and (3) host total RAM is at least 64 GiB (read via an injectable probe of /proc/meminfo MemTotal). On non-Linux, non-Podman backends, non-btrfs filesystems, hosts below 64 GiB RAM, or when ephemeral_storage = "tmpfs" is already set, yolo check emits nothing for this hint.
Leaves to gc-audit: Audit internal/image, internal/prune, and internal/capture for Podman image, captures/, and cache/* GC/prune gaps and close any identified code-level gaps.

Captured criteria:
c5: docs/reference/io-priority.md, docs/reference/disk-footprint.md, and internal/cli/config_ref.txt recommend yolo config set ephemeral_storage tmpfs --user on high-RAM workstations (especially btrfs hosts) without referencing nonexistent paths or external ticket IDs.
c6: yolo check emits a non-blocking advisory hint naming yolo config set ephemeral_storage tmpfs --user on Linux Podman hosts when ephemeral_storage is "volume", the storage filesystem is btrfs, and host total RAM is at least 64 GiB.
c7: yolo check omits the ephemeral_storage tmpfs hint when ephemeral_storage is "tmpfs", the filesystem is not btrfs, host RAM is below 64 GiB, or the backend is not Linux Podman.
c8: Unit tests in internal/cli/check cover both the emitted hint and the suppression cases using injected filesystem and memory probes.
````

### item-request-0bd8e58433

**Audit cache/captures/image GC gaps and high-RAM ephemeral_storage=tmpfs guidance (YOLO-JAIL-21)**

Assignment: **Later** · proposed rank `r-10170` · census ordinal 52.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
From Flapboard `YOLO-JAIL-21-disk-space-gc-and-tmpfs` (filed by `project:sysadmin/agent` after a 2026-12-08 `btdu` survey on `matt-desktop`, root NVMe 94% full):

Measured footprint:
- `~/.local/share/yolo-jail`: 93.7 GiB (`cache/` 73.2 GiB, `captures/` 11.0 GiB)
- Rootless Podman images: 44.43 GiB reclaimable (41 images, only 7 active)
- 10 of 11 running jails still use `ephemeral_storage = "volume"` (btrfs-backed `/tmp`), writing 681.5 GiB in 20h (`TILLR-54` showed `ephemeral_storage = "tmpfs"` cuts btrfs fsyncs ~5x).

Tasks:
1. Audit why 41 Podman images (44.43 GiB) and 11 GiB `captures/` + 73 GiB `cache/` accumulated despite existing image reapers (`internal/image`, `docs/reference/image-retention.md`) and `yolo prune` (`internal/prune`, `docs/reference/disk-footprint.md`). Identify any reaper/prune gaps (e.g. unpruned `captures/`, stale `cache/*` subdirs, uncollected Podman images) and add automatic or `yolo prune` reclamation with size/age caps where safe.
2. Document and surface `yolo config set ephemeral_storage tmpfs --user` as the recommended host-wide default on high-RAM workstations (especially btrfs hosts, cross-referencing `SYSADMIN-2` `c7` in `docs/reference/io-priority.md` and `docs/reference/disk-footprint.md`), and consider whether `yolo check` / `yolo stores` should hint when a btrfs host with ample RAM is running volume-backed `/tmp`.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-boundary-broker-p4

**Combined verification and stage advancement**

Assignment: **Later** · proposed rank `r-10180` · census ordinal 61.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured criteria:
c1: The combined verification command passes cleanly with `p1`, `p2`, and `p3` integrated, confirming every done condition for `BB-D35`, `BB-D36`, `BB-D71`, `BB-D76`–`BB-D83`, and `BB-D113`.
c2: `docs/design/boundary-broker.md` (status paragraph, [§11](boundary-broker.md#11-the-build-in-the-maintainers-five-steps) build-status table, and Decision Ledger rows [`OQ-BB4`](boundary-broker.md#15-decision-ledger), `BB-D35`, `BB-D36`, `BB-D71`, `BB-D76`–`BB-D83`, `BB-D113`) and `docs/design/boundary-broker-plan.md` are updated with commit SHAs and pinning test names and advanced to `stage: BUILT` (noting that `yolo notify` ping delivery remains tracked in `docs/design/agent-event-watchers.md`).
````

### item-build-sealed-extra-tool-caches

**Add pnpm, uv, and Cargo caches to sealed builds**

Assignment: **Later** · proposed rank `r-10190` · census ordinal 62.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/circleci-style-build-caches.md#add-pnpm-uv-and-cargo-caches-to-sealed-builds).

### item-build-keyed-cache-stores-and-prune

**Add inventory and pruning for keyed build caches**

Assignment: **Later** · proposed rank `r-10200` · census ordinal 63.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/circleci-style-build-caches.md#add-inventory-and-pruning-for-keyed-build-caches).

### item-build-copier-store-path-cache

**Add flake-hashed store-path cache for the image copier**

Assignment: **Later** · proposed rank `r-10210` · census ordinal 64.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/copier-cache-and-housekeeping-handoff.md#5-queue-hand-off).

### item-build-housekeeping-post-ready-handoff

**Move container housekeeping slot after jail readiness**

Assignment: **Later** · proposed rank `r-10220` · census ordinal 65.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/copier-cache-and-housekeeping-handoff.md#5-queue-hand-off).

### item-design-design-concurrent-startup-dag

**Overlap independent host launch phases in a concurrent startup DAG**

Assignment: **Later** · proposed rank `r-10230` · census ordinal 66.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/concurrent-startup-dag.md).

### item-mcp-auth-sharing-m1

**Live sync between running Codex jails : watch, adopt, propagate**

Assignment: **Later** · proposed rank `r-10240` · census ordinal 67.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/mcp-auth-sharing-plan.md#task-m1-live-sync-between-running-codex-jails--watch-adopt-propagate).

### item-mcp-auth-sharing-m2

**Per-agent refresh scheduler, dead record handling, and agents readout in yolo mcp-auth status**

Assignment: **Later** · proposed rank `r-10250` · census ordinal 68.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/mcp-auth-sharing-plan.md#task-m2-per-agent-refresh-scheduler-dead-record-handling-and-agents-readout-in-yolo-mcp-auth-status).

### item-mcp-auth-sharing-m3

**Linux yolo host Codex sharing and mcp_sign_in_store config key**

Assignment: **Later** · proposed rank `r-10260` · census ordinal 69.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/mcp-auth-sharing-plan.md#task-m3-linux-yolo-host-codex-sharing-and-mcp_sign_in_store-config-key).

### item-mcp-auth-sharing-m4

**User-wide mcp_sign_in = "once" opt-in and oauth.client_secret_command**

Assignment: **Later** · proposed rank `r-10270` · census ordinal 70.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/mcp-auth-sharing-plan.md#task-m4-user-wide-mcp_sign_in--once-opt-in-and-oauthclient_secret_command).

### item-mcp-auth-sharing-m5

**Additional lock protocols (proper-lockfile, mkdir-heartbeat) and opencode + pi store adapters**

Assignment: **Later** · proposed rank `r-10280` · census ordinal 71.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/mcp-auth-sharing-plan.md#task-m5-additional-lock-protocols-proper-lockfile-mkdir-heartbeat-and-opencode--pi-store-adapters).

### item-mcp-auth-sharing-m6

**Compose pack-delivered MCP auth bundle scopes (m6)**

Assignment: **Later** · proposed rank `r-10290` · census ordinal 72.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/mcp-auth-sharing-plan.md#task-m6-pack-delivered-bundle-scope-composition-oq-ma2).

### item-mcp-auth-sharing-m7

**Update reference and user docs for MCP auth sharing**

Assignment: **Later** · proposed rank `r-10300` · census ordinal 73.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/mcp-auth-sharing-plan.md#task-m7-update-reference-and-user-docs-for-mcp-auth-sharing).

### item-design-design-flapboard-transparent-proxy-handoff

**Transparent Flapboard proxy: measured support and remaining integration**

Assignment: **Later** · proposed rank `r-10310` · census ordinal 100.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/flapboard-transparent-proxy-handoff.md).

### item-design-design-flapboard-auth-loophole-and-setup-scoped-env

**Flapboard auth-injecting loophole and setup-scoped environment variables**

Assignment: **Later** · proposed rank `r-10320` · census ordinal 102.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/flapboard-auth-loophole-and-setup-scoped-env.md).

### item-design-deferred-queued-mcp-actions

**Route deferred MCP action rulings into build items**

Assignment: **Later** · proposed rank `r-10330` · census ordinal 103.

QMA1/2 settled in 5ad782f96. Remaining work is plan/build-item expansion and ruling propagation; no release can promise an unsized deferred-action platform.

[Owning source](../design/deferred-queued-mcp-actions.md#route-deferred-mcp-action-rulings-into-build-items).

### item-design-external-tool-filtering

**Route external-tool filtering rulings into a build plan**

Assignment: **Later** · proposed rank `r-10340` · census ordinal 109.

EF1-5 are settled. Remaining work is a complete implementation plan, not another design vote or a sized implementation promise.

[Owning source](../design/external-tool-filtering.md#route-external-tool-filtering-rulings-into-a-build-plan).

### item-design-design-claude-keychain-at-host

**Claude's sign-ins in a Mac's Keychain at yolo host: edit one entry of Claude's own item, or leave it alone**

Assignment: **Later** · proposed rank `r-10350` · census ordinal 114.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/claude-keychain-at-host.md).

### item-claude-keychain-at-host-kh4

**Verify combined packages, record Mac checks, and advance to `stage: BUILT`**

Assignment: **Later** · proposed rank `r-10360` · census ordinal 115.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/claude-keychain-at-host-plan.md#task-kh4-verify-combined-packages-record-mac-checks-and-advance-to-stage-built).

### item-design-design-keychain-from-a-jail

**Copilot's keychain, from a jail: a Secret Service inside, the real keychain outside**

Assignment: **Later** · proposed rank `r-10370` · census ordinal 116.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/keychain-from-a-jail.md).

### item-part-8685c3fabd3f234f729798c96587350fac0aa03dc2ff82fe5800a17d5c0b53f7

**Add fail-closed boot artifact digest cache for launch_dir and ca_bundle**

Assignment: **Later** · proposed rank `r-10380` · census ordinal 120.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Part of the plan-synced task item-build-container-boot-artifact-cache (Add boot pack sharing and convergent artifact caching).
Task description: read the plan section docs/design/container-boot-and-teardown-perf.md#add-boot-pack-sharing-and-convergent-artifact-caching.
Design document: docs/design/container-boot-and-teardown-perf.md.
Parent criterion c1: `LoadJailPacks(e)` caches the loaded `[]*packload.Pack` on `*Env` keyed by `(YOLO_PACK_ROOT, WorkspaceDir, YOLO_REPO_INSTRUCTIONS)` (populated once by `bootRun.jailPacks()`), and `ResolveNodeForFloor` memoizes distinct floor lookups per boot pass without breaking standalone `yolo check` or test hooks (`CBT-D3`).
Parent criterion c2: `WriteInPlaceIfChanged` / `writeExecutableIfChanged` (using `os.Lstat`, regular-file, permission, and byte comparison) and convergent `syncAnchorDir` replace destructive `resetAnchorDir` and unconditional writes across shims, launchers, bashrc, bootstrap, venv-precreate, and MCP wrappers, preserving bind-mount inodes, mount anchors, and no-symlink-guessing invariants (`CBT-D4`).
Parent criterion c3: `internal/entrypoint/bootcache.go` implements a fail-closed input-digest cache for the `launch_dir` and `ca_bundle` artifact families that verifies every output file via `os.Lstat`, mode, and SHA-256 hash plus absence of unexpected files, replays recorded warnings/disclosures ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)), and falls back cleanly on any mismatch, tampering, or I/O error (`CBT-D5`).
Parent criterion c4: Unit tests in `internal/entrypoint/bootcache_test.go`, `internal/entrypoint/launcherdir_test.go`, `internal/entrypoint/floorlaunchers_test.go`, and `internal/cli/check` verify single-parse pack caching, floor memoization, zero-write convergence on unchanged artifacts, fail-closed cache invalidation on tampering/extra files/symlinks, disclosure replay, and `TestThePreflightRunsEveryBootGenerator` (`CBT-D3`, `CBT-D4`, `CBT-D5`).


Part boot-cache: Add fail-closed boot artifact digest cache for launch_dir and ca_bundle

This part is responsible only for this share: Implement CBT-D5 on top of pack-cache-and-convergence: add internal/entrypoint/bootcache.go, internal/entrypoint/bootcache_test.go, internal/entrypoint/catrust.go changes, and the bootCache hooks in internal/entrypoint/env.go and internal/entrypoint/bootsteps.go. Fix the inherited verifier finding in launchDirDigest so it digests all PATH directories that generate_shims (generateBlockers / jailRealBin via agentPath / BootPath) reads, including the per-home install prefixes (NpmBin, MiseShims, GoBin, LocalBin / HomePathDirs), and add a regression test proving that installing a blocked-tool replacement under a home install prefix invalidates the launch_dir cache instead of serving stale output.
Leaves to pack-cache-and-convergence: LoadJailPacks caching on *Env, per-boot ResolveNodeForFloor memoization (CBT-D3), and WriteInPlaceIfChanged / writeExecutableIfChanged / convergent syncAnchorDir across shims, launchers, bashrc, floor launchers, and helpers (CBT-D4).

Captured criteria:
c5: `internal/entrypoint/bootcache.go` implements a fail-closed input-digest cache for the `launch_dir` and `ca_bundle` artifact families that verifies every output file via `os.Lstat`, mode, and SHA-256 hash plus absence of unexpected files, replays recorded warnings/disclosures ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)), and falls back cleanly on any mismatch, tampering, or I/O error (`CBT-D5`).
c6: Unit tests in `internal/entrypoint/bootcache_test.go`, `internal/entrypoint/launcherdir_test.go`, `internal/entrypoint/floorlaunchers_test.go`, and `internal/cli/check` verify single-parse pack caching, floor memoization, zero-write convergence on unchanged artifacts, fail-closed cache invalidation on tampering/extra files/symlinks (including newly installed binaries in per-home install prefixes such as MiseShims/NpmBin/GoBin/LocalBin), disclosure replay, and `TestThePreflightRunsEveryBootGenerator` (`CBT-D3`, `CBT-D4`, `CBT-D5`).
````

### item-build-container-boot-artifact-cache

**Add boot pack sharing and convergent artifact caching**

Assignment: **Later** · proposed rank `r-10390` · census ordinal 121.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/container-boot-and-teardown-perf.md#add-boot-pack-sharing-and-convergent-artifact-caching).

### item-shared-data-artifacts-t1

**Finish artifact pre-copy validation and tar.zst alignment (t1)**

Assignment: **Later** · proposed rank `r-10400` · census ordinal 125.

Core shared-artifact library landed, but current c1/c2 specifically require pre-copy ledger validation and tar.zst rejection alignment. Retain those concrete closure deltas.

[Owning source](../design/shared-data-artifacts-plan.md#task-t1-core-host-artifact-store-hardened-extraction-trust-classification-and-fail-closed-cow-slice-1).

### item-shared-data-artifacts-t2

**Finish private artifact grants and storage tier roots (t2)**

Assignment: **Later** · proposed rank `r-10410` · census ordinal 126.

Real remaining storage-tier/private-grant wiring; not completed by existence of base artifacts schema.

[Owning source](../design/shared-data-artifacts-plan.md#task-t2-config-schema-tier-roots-and-private-artifact-approval-integration-slice-2).

### item-shared-data-artifacts-t3

**Finish automatic artifact broker/pins and native Mac wiring (t3)**

Assignment: **Later** · proposed rank `r-10420` · census ordinal 127.

Real remaining automatic broker/pin lifecycle and macOS runtime wiring; not completed by existence of broker library/integration fixture.

[Owning source](../design/shared-data-artifacts-plan.md#task-t3-host-artifact-broker-jail-mounts-yolo-artifacts-cli-and-yolo-storesyolo-prune-integration-slice-3).

### item-design-github-broker-public-repo-view

**Route github-broker public repo view design into build items**

Assignment: **Later** · proposed rank `r-10430` · census ordinal 129.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/github-broker-public-repo-view.md#route-github-broker-public-repo-view-design-into-build-items).

### item-build-startup-dag-wiring

**Route host pre-staging and fresh-launch phases through the startup DAG**

Assignment: **Later** · proposed rank `r-10440` · census ordinal 130.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/concurrent-startup-dag.md#route-host-pre-staging-and-fresh-launch-phases-through-the-startup-dag).

### item-test-startup-dag-concurrency

**Test concurrent startup DAG overlap, refusal precedence, and cancellation**

Assignment: **Later** · proposed rank `r-10450` · census ordinal 131.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/concurrent-startup-dag.md#test-concurrent-startup-dag-overlap-refusal-precedence-and-cancellation).

### item-approval-experience-native-notification-gallery-6

**Mac capture run, M-1 to M-13**

Assignment: **Later** · proposed rank `r-10460` · census ordinal 135.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/approval-experience/native-notification-gallery-plan.md#task-6-mac-capture-run-m-1-to-m-13).

### item-design-cache-pid-namespace

**Route shared cache PID-namespace design into build items**

Assignment: **Later** · proposed rank `r-10470` · census ordinal 139.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/cache-pid-namespace.md#route-shared-cache-pid-namespace-design-into-build-items).

### item-design-design-cache-isolation

**Ordinary jail caches must not be a writable free-for-all**

Assignment: **Later** · proposed rank `r-10480` · census ordinal 140.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/cache-isolation.md).

### item-background-cpu-priority-bcp2

**Implement pure idle-slice planner, yolo-jails.slice realization, warm fast path, and read-only probe**

Assignment: **Later** · proposed rank `r-10490` · census ordinal 146.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/background-cpu-priority-plan.md#task-bcp2-implement-pure-idle-slice-planner-yolo-jailsslice-realization-warm-fast-path-and-read-only-probe).

### item-background-cpu-priority-bcp3

**Wire unmapped Linux Podman placement, degradation disclosures, live-apply next-restart, and macOS parity warnings**

Assignment: **Later** · proposed rank `r-10500` · census ordinal 147.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/background-cpu-priority-plan.md#task-bcp3-wire-unmapped-linux-podman-placement-degradation-disclosures-live-apply-next-restart-and-macos-parity-warnings).

### item-background-cpu-priority-bcp4

**Add read-only CPU priority status to yolo check**

Assignment: **Later** · proposed rank `r-10510` · census ordinal 148.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/background-cpu-priority-plan.md#task-bcp4-add-read-only-cpu-priority-status-to-yolo-check).

### item-background-cpu-priority-bcp5

**Implement mapped resource_groups composition (Option A)**

Assignment: **Later** · proposed rank `r-10520` · census ordinal 149.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/background-cpu-priority-plan.md#task-bcp5-implement-mapped-resource_groups-composition-option-a).

### item-background-cpu-priority-bcp6

**Update config reference, user guide, and graduate background-cpu-priority.md**

Assignment: **Later** · proposed rank `r-10530` · census ordinal 150.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/background-cpu-priority-plan.md#task-bcp6-update-config-reference-user-guide-and-graduate-background-cpu-prioritymd).

### item-request-101ad80c2e

**YOLO-JAIL-105 Support live in-jail rebuild/override of source-built pack programs without launch shim clobbering**

Assignment: **Later** · proposed rank `r-10540` · census ordinal 153.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Owner prioritized YOLO-JAIL-105 ahead of the v0.23 cutoff (see Flapboard YOLO-JAIL-105-in-jail-source-pack-dev-override and related YOLO-JAIL-88). Design and implement a clean in-jail dev-override / rebuild workflow for source-built pack programs so a workspace developing a pack program can build and run its local binary across tabs without the launch shim clobbering it back to the cached fork build.

Captured criteria:
c5: c1:Design how a workspace developing a source-built pack program (e.g. pi-native-tui in matt-pi) can rebuild and test its local binary on PATH inside a running jail across tabs/sessions without ~/.yolo/bin/launch/<prog> reverting it to the older cached fork build.
c6: c2:Specify the safe opt-in/override mechanism, interaction with program-delivery launch shims, multi-tab sessions, and jail restarts, plus clear UX and tests.
c7: c3:Produce a decided design doc and companion implementation plan in docs/design/ ready for immediate build.
````

### item-baked-editor-preference-t2

**Remove `VISUAL=nvim` and `vi`/`vim` aliases and add one-time no-editor launch disclosure**

Assignment: **Later** · proposed rank `r-10550` · census ordinal 155.

Currently candidate/judge, not automatically done. Earlier nvim removal 37b8a8ec2 does not prove the new one-time disclosure criterion.

[Owning source](../design/baked-editor-preference-plan.md#task-t2-remove-visualnvim-and-vivim-aliases-and-add-one-time-no-editor-launch-disclosure).

### item-baked-editor-preference-t3

**Reconcile embedded texts, goldens, `AGENTS.md`, and reference docs**

Assignment: **Later** · proposed rank `r-10560` · census ordinal 156.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/baked-editor-preference-plan.md#task-t3-reconcile-embedded-texts-goldens-agentsmd-and-reference-docs).

### item-unified-workspace-home-u16

**Slice 3, the alias set**

Assignment: **Later** · proposed rank `r-10570` · census ordinal 163.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/unified-workspace-home-plan.md#task-u16-slice-3-the-alias-set).

### item-request-8e6cf25cbe

**muse-planner delivers into pi's state folder without a gate**

Assignment: **Later** · proposed rank `r-10580` · census ordinal 164.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
packs/muse-planner ships a pi-subagents definition and wrapper through home/ into ~/.pi/agent, the shipped pi pack's [[state]] folder, with no when_pack gate (home/ files cannot carry one) and no pi slot for subagent definitions. FS-D8's foreign-parent warning fires for it whenever pi is unselected, and TestNoShippedPackDeliversFilesIntoAnotherShippedPacksState lists it as the one shipped exception. Fix by either converting it to [[files]] entries with when_pack = "pi", or giving packs/pi an [[exposes]] tree slot for ~/.pi/agent/agents and addressing it; then drop the exception.

---
Reported outside work: item=item-design-design-pack-files-for-agent-state run=run-item-design-design-pack-files-for-agent-state-a5-n1

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-idea-9b34c6ba1a

**YOLO-JAIL-53 macOS seatbelt-self: allow in-sandbox memory/RSS inspection (ps**

Assignment: **Later** · proposed rank `r-10590` · census ordinal 165.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured criteria:
c1: The words are in the tree at the idea's words path, byte for byte as saved.
c2: Every piece of work the words ask for is an item block that carries from this idea, written to the prose guide, with paths and criteria; or the design document says it is deliberately not done, and why.
c3: Anything only the owner can decide is an open question in a design document, with options and a leaning. Nothing the owner must decide is guessed.
````

### item-request-5821cf1be75

**YOLO-JAIL-26 Phase 2: cgroup-bound self-profiling telemetry loophole (telemetry = "self")**

Assignment: **Later** · proposed rank `r-10600` · census ordinal 168.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Consumer Flapboard ticket: YOLO-JAIL-26-cgroup-bound-self-telemetry-loophole (priority: normal, status: triaged)

Future Phase 2 feature (logged now so the security boundary is tracked alongside `sysadmin`'s host telemetry plan in `sysadmin/docs/host-telemetry-coordination.md`).

## Problem
Jailed agents cannot run eBPF/`bpftrace` (`CAP_BPF`) to diagnose their own VFS churn, lock waits, or `execve` storms — right now `sysadmin` runs all host traces manually.

## Proposed Security Boundary (Scope A — Self-Profiling Only)
- Host runs a single privileged `yeet` eBPF collector on a host-only Unix socket.
- `yolo-jail` exposes an opt-in loophole (e.g. `telemetry = "self"`), mounting a per-jail Unix socket / bearer token bound strictly to that container's exact `cgroup_id` at launch.
- Because `caller_cgroup` is derived from the jail's socket/token (never from a query param), a jail can inspect its own `vfs_unlink`/`vfs_rename`/`fsync`/`execve`/stall stats and trigger bounded (e.g. 15s) pre-vetted traces **strictly filtered to its own cgroup**, with zero host or cross-jail visibility.
- Cross-jail tool telemetry (e.g. `tillr` across repos) remains `sysadmin`-brokered for now until an allowlist-only redacted schema is vetted.

No immediate action required — Phase 1 (`sysadmin`-operated host `yeet` monitor) comes first.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-part-de645f3ab2c9b57f804e821528bf005ed29dd4e0cc69dbc33d3b97c12aaa9937

**Detect local git lock-file fetch failures and emit Happy Path cleanup message**

Assignment: **Later** · proposed rank `r-10610` · census ordinal 169.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
When git fetch against a shared pack mirror (~/.local/share/yolo-jail/packs/mirrors/<repo>/) fails due to a leftover HEAD.lock or refs/heads/*.lock file (e.g. after an unclean reboot), yolo currently reports "Nothing to do until the network is back; yolo pack update checks on demand." Detect local git lock-file failures separately from network errors: under the mirror lock, auto-clear provably stale lock files and retry once, or at minimum emit a Happy Path message naming the exact lock file path(s) and cleanup command.


Part detect-and-message: Detect local git lock-file fetch failures and emit Happy Path cleanup message

This part is responsible only for this share: Detect local git .lock file failures (such as HEAD.lock or refs/heads/*.lock inside the shared pack mirror) from git fetch errors separately from network errors, extract the exact lock file path(s) within the mirror, and emit a Happy Path warning/error message naming the exact lock file path(s) and cleanup command instead of packsrc.NetworkNext in internal/packsrc (Outcome.Warning and check-error formatting) and internal/cli/patchedadvance.go. Add unit tests reproducing leftover HEAD.lock and refs/heads/*.lock failures and asserting the Happy Path message names the exact lock file path(s) and cleanup command and does not emit NetworkNext.
Leaves to auto-clear-retry: Auto-clearing provably stale git .lock files under the exclusive mirror lock and retrying git fetch once.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-e8fb2a1f9c

**YOLO-JAIL-51 Emit macos_user.build_plan child spans for perf attribution**

Assignment: **Later** · proposed rank `r-10620` · census ordinal 170.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Instrument `buildPlan` in `internal/macosuser/orchestrator.go` with child spans under `macos_user.build_plan.*` (e.g. `home_overlay`, `ctx_tree`, `pack_trees`, `env_file`) so `perf_logging` attributes the ~1.4s `build_plan` duration without changing plan semantics.

Captured criteria:
c5: buildPlan in internal/macosuser/orchestrator.go records child spans under macos_user.build_plan.*.
c6: docs/reference/perf-logging.md documents the new macos_user.build_plan.* child spans.
c7: go test -short ./internal/macosuser/... passes.
````

### item-request-4462d8529f

**Other host daemons never call MarkStartupTraceReady, so their service.startup span stays open until exit**

Assignment: **Later** · proposed rank `r-10630` · census ordinal 173.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
StartStartupTrace is deferred for every host daemon in internaldaemon, but MarkStartupTraceReady is called only from hostservice's serveListenerWithRequestLimit, copilotauth's serveHTTPDual and journald's serveUnixConns. Daemons that bind their own listener without those paths keep the span open for the whole jail lifetime: httpauthproxy ServeUnix/bindUnixSocket -> ServeListener (internal/httpauthproxy/daemon.go), launchservice.ServeListener (internal/launchservice/listener.go; used by the aws-credential doorway, http-auth-proxy-adapter and the openai-auth broker doorway), the pack-upgrade daemon's net.Listen (internal/cli/packupgradedaemon.go), and the aws-credential-adapter's net.Listen (internal/awscredadapter/handler.go). Each needs MarkStartupTraceReady after its listener binds, with a regression test in the same change.

---
Reported outside work: item=item-request-f2fbf8039c run=run-item-request-f2fbf8039c-a2-n2

Captured criteria:
c5: c1
````

### item-request-f8083e220b

**Isolate unrelated scopes.* validation errors during live git/github broker reloads**

Assignment: **Later** · proposed rank `r-10640` · census ordinal 174.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Observed live on 2026-12-18 in yolo-jail (running broker at a1ad8c511): adding a newer AWS scope anchor (cloudwatch:// in scopes.bedrock_cw.resources from YOLO-JAIL-118) caused git-broker's live user-config reload (config.BrokeredGrantKindsWithNotes("git")) to fail with:
  scopes.bedrock_cw.resources: scope must start with exactly one declared anchor
This withheld standing branch authority for refs/heads/main even though allow.git and requests.git.push=["main"] were completely valid.

Even YOLO-JAIL-115 (e84d0e09d, which strips unrecognized future top-level TOML keys) does not protect against a newer scope anchor in an unrelated [scopes.<name>] table.

Fix:
- During live broker user-config reloads (EnableLiveUserConfigFallback / BrokeredGrantKindsWithNotes), do not let an unknown-anchor or unrelated validation error in [scopes.<name>] for another broker wedge git-broker or github-broker's allow.git / allow.github reads.
- Preserve fail-closed behavior for policy-critical subtrees owned by the requesting broker (allow.<source>, repos, forbid_host) and keep short-lived CLI commands (yolo config check/apply, cold launch) strictly validated.
- Add a regression test proving an unrecognized scope anchor in an unrelated [scopes.*] entry logs a warning but does not withhold git-broker standing authority.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-unified-workspace-home-u20

**Retire the stale prose and graduate the design**

Assignment: **Later** · proposed rank `r-10650` · census ordinal 178.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/unified-workspace-home-plan.md#task-u20-retire-the-stale-prose-and-graduate-the-design).

### item-design-design-composable-sandbox-interface

**Composable sandbox boundaries : delegating the wall without unifying the config**

Assignment: **Later** · proposed rank `r-10660` · census ordinal 179.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/composable-sandbox-interface.md).

### item-design-design-yolo-as-a-toolbox

**yolo as a toolbox : standalone Unix utilities that compose into the whole**

Assignment: **Later** · proposed rank `r-10670` · census ordinal 180.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/yolo-as-a-toolbox.md).

### item-anti-slop-and-test-overhaul-t11

**Two-minute onboarding audit on Mac and Linux**

Assignment: **Later** · proposed rank `r-10680` · census ordinal 182.

Onboarding audit is still held; public HN announcement must wait on actual Mac/Linux witnesses, not the completed README/help editorial changes.

[Owning source](../design/anti-slop-and-test-overhaul-plan.md#task-t11-two-minute-onboarding-audit-on-mac-and-linux).

### item-anti-slop-and-test-overhaul-t20

**Cold-reader pass and graduation**

Assignment: **Later** · proposed rank `r-10690` · census ordinal 183.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/anti-slop-and-test-overhaul-plan.md#task-t20-cold-reader-pass-and-graduation).

### item-design-design-pack-buildable-programs

**A pack's own tool, built from its own tree: one more source for the fork route's build act**

Assignment: **Later** · proposed rank `r-10700` · census ordinal 184.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/pack-buildable-programs.md).

### item-design-plans-git-skills-aws-verification

**Git sourced skills and AWS: follow-up verification**

Assignment: **Later** · proposed rank `r-10710` · census ordinal 185.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](git-skills-aws-verification.md).

### item-design-design-attach-daemon-activation

**A later profile can start its daemon without restarting the jail**

Assignment: **Later** · proposed rank `r-10720` · census ordinal 186.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/attach-daemon-activation.md).

### item-design-design-vm-local-volumes

**Where a VM jail keeps the folders only it uses, and why they should stop crossing to the Mac**

Assignment: **Later** · proposed rank `r-10730` · census ordinal 187.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/vm-local-volumes.md).

### item-design-research-claude-code-extensions-footer

**Claude Code's hooks modules: moving yolo's Claude footer from a status-line command into an extension**

Assignment: **Later** · proposed rank `r-10740` · census ordinal 188.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../research/claude-code-extensions-footer.md).

### item-design-research-claude-code-mods-management

**Installing and managing Claude Code mods in yolo, compared with what yolo built for pi extensions**

Assignment: **Later** · proposed rank `r-10750` · census ordinal 189.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../research/claude-code-mods-management.md).

### item-design-research-herdr-image-paste

**herdr image paste in a jail: herdr types a host path the jail cannot see**

Assignment: **Later** · proposed rank `r-10760` · census ordinal 190.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../research/herdr-image-paste.md).

### item-design-design-storage-tiers

**One workspace across several disks, seen as one tree**

Assignment: **Later** · proposed rank `r-10770` · census ordinal 191.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/storage-tiers.md).

### item-design-reference-claude-oauth-interposition

**Claude OAuth interposition : one hostname, one grant, and why there is still a file**

Assignment: **Later** · proposed rank `r-10780` · census ordinal 192.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../reference/claude-oauth-interposition.md).

### item-pi-host-openai-auth-s3

**Verify `docs/design/pi-host-openai-auth.md` against HEAD and advance stage to `BUILT`**

Assignment: **Later** · proposed rank `r-10790` · census ordinal 195.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/pi-host-openai-auth-plan.md#task-s3-verify-docsdesignpi-host-openai-authmd-against-head-and-advance-stage-to-built).

### item-design-research-codex-background-service

**Codex's background service: what it is, why it hid GPT-6.1 Sol, and what it means for yolo**

Assignment: **Later** · proposed rank `r-10800` · census ordinal 196.

The final primary reason is the release cutoff, while the conditions projection also records TILLR-37 (stale objector_head_sha conflict loop), with rulings already on main. Earlier condition evidence is retained below. Ruled no-daemon choice and external provider behavior still need separate acceptance; no live vendor trial ran here.

[Owning source](../research/codex-background-service.md).

### item-host-floor-update-cadence-hf2

**Implement probe-first offline guard and clock-free pre-launch refresh in `internal/hostfloor`**

Assignment: **Later** · proposed rank `r-10810` · census ordinal 201.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../reference/host-floor-update-cadence.md#probe-before-expensive-acts).

### item-host-floor-update-cadence-hf3

**Implement the process-tree start token and wire check phase and nesting through `internal/cli`**

Assignment: **Later** · proposed rank `r-10820` · census ordinal 202.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../reference/host-floor-update-cadence.md#the-host-start-and-start-token).

### item-host-floor-update-cadence-hf4

**Remove obsolete integration stamp aging, verify combined packages, and advance docs to `stage: BUILT`**

Assignment: **Later** · proposed rank `r-10830` · census ordinal 203.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../reference/host-floor-update-cadence.md#decision-ledger).

### item-part-2dea14f9c39cb16372691f2539ed806fcebfa5e85be9414626a0190b1f09c7e2

**Build bounded read-only Git baseline reader and baseline pane resolver**

Assignment: **Later** · proposed rank `r-10840` · census ordinal 205.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Part of the plan-synced task item-startup-message-gallery-smg2 (Build static HTML generator, source/wording index, baseline Git reader, and `just dev-messages`).
Task description: read the plan section docs/design/startup-message-gallery-plan.md#task-smg2-build-static-html-generator-sourcewording-index-baseline-git-reader-and-just-dev-messages.
Design document: docs/design/startup-message-gallery.md.
Parent criterion c1: `internal/messagegallery/ansi.go` converts captured bytes for the five views (Styled, Escapes visible, Plain, Final frame, Persistent log): interprets only the SGR subset emitted by `richtext`/`progress`, `\r`, `\x1b[K`, `\x1b[2K`, and `\x1b[<N>A` for multi-line live tails; renders any unknown escape or OSC as a visible token without interpreting it or creating links (C7); draws each variant in a fixed N-column box with no browser rewrap and a marked overflow zone (C3); computes byte length and rune count and flags non-ASCII lines `"column count approximate"` (C6); separates `stderr`, `stdout`, `log-only` (marked `"not on screen"`), and `boot-log` lanes with a merged-order toggle (C11, C12).
Parent criterion c2: `internal/messagegallery/sourceindex.go` parses non-test Go files under `internal/` at generation time to resolve emit-site ordinals to exact call-expression `path:line` (A15) and match wording sites by splitting string literals at format verbs (longest match wins, all ties shown, A5); validates working-tree scenario pins (failing red on a broken working-tree pin, E10) and renders editor links via `YOLO_MESSAGE_GALLERY_EDITOR_URL` (default `vscode://file/{path}:{line}`) with copyable `path:line` text.
Parent criterion c3: `internal/messagegallery/baseline.go` implements the bounded read-only Git reader restricted to ref resolution, listing the capture dir at commit, reading a capture file at commit, reading named source files at commit, and one log read per capture file for `"capture last changed at <commit>"` (E16). Baseline panes resolve emit sites, wording sites, and pins strictly against baseline source (never current source), emit plain copyable `path:line at <commit>` + `git show` (never editor links), compute site fate (`same site in working tree`, `declaration present, site renumbered`, `declaration gone`; E8), and never fail working-tree generation on missing baseline dir/capture/file, removed scenarios, unreadable baseline schema, or broken baseline pins (E9, E12–E14, E17).
Parent criterion c4: `internal/messagegallery/generate.go` and `template.html` emit a self-contained static HTML page via `html/template` with a CSP forbidding network loads, HTML escaping for hostile text (D7), full visibility with JS disabled (E7), a small embedded no-build script for search/filter/pane-selection, side-by-side comparison (two variants, two scenarios, working vs baseline; E1, E2), and valid `"0 scenarios"` output on an empty capture directory. `TestWriteGallery` in `gallery_test.go` is a no-op unless `YOLO_MESSAGE_GALLERY_OUT` is set.
Parent criterion c5: `Justfile` adds `dev-messages port="8766" baseline="HEAD"`: validates the baseline ref before generating (stopping with instructions to run without a baseline if unresolved, E11), runs capture tests in compare mode (stopping and printing the failing package's update command if stale, E15), generates into `.yolo/durable/message-gallery/`, and serves on `127.0.0.1:{{port}}` with no publish/deploy step (D5, E18).


Part baseline: Build bounded read-only Git baseline reader and baseline pane resolver

This part is responsible only for this share: Deliver `internal/messagegallery/baseline.go` and `internal/messagegallery/baseline_test.go` implementing the bounded read-only Git reader (E16) and complete baseline pane resolution strictly against baseline source: emit sites, plain-text wording sites, baseline pins, plain copyable `path:line at <commit>` + `git show` strings (never editor links), site fate against working-tree source (E8), active and removed scenario baseline panes with variant/outcome diffs (E9, E13), and fault-tolerant degradation on missing baseline dir/capture/file, unreadable baseline schema, or broken baseline pins (E12-E14, E17).
Leaves to ansi: ANSI five-view preview converter in `ansi.go`.
Leaves to dev-messages: Justfile `dev-messages` recipe.
Leaves to gallery-ui: Embedded JS filters, pane selection, and working-vs-baseline side-by-side comparison UI.
Leaves to html-generator: Rendering resolved baseline and removed-scenario panes into static HTML in `generate.go` and `template.html`.
Leaves to source-index: Working-tree Go AST source/wording index in `sourceindex.go`.

Captured criteria:
c5: `internal/messagegallery/baseline.go` implements the bounded read-only Git reader restricted to ref resolution (refusing option-like refs), listing the capture directory at commit, reading a capture file at commit, reading named source files at commit, and one log read per capture file for `"capture last changed at <commit>"` (E16).
c6: Baseline resolution builds its source index strictly from baseline Git bytes (never working-tree files), resolves baseline emit sites, plain-text wording sites, and baseline pins against baseline source, emits plain copyable `path:line at <commit>` plus `git show` commands (never editor links), and computes site fate (`same site in working tree`, `declaration present, site renumbered`, `declaration gone`; E8).
c7: Baseline loading produces structured panes for active scenarios (including outcome and variant comparisons; E9) and removed scenarios (E13), and never fails working-tree generation on a missing baseline dir/capture/file, removed scenario, unreadable baseline schema, or broken baseline pin, recording visible notes instead (E12-E14, E17).
c8: `internal/messagegallery/baseline_test.go` uses temporary Git repositories to test committed-vs-working-tree isolation, option-like ref refusal, all three site-fate verdicts, `git show` with zero editor links, broken baseline pins, missing baseline dir/capture/file, removed scenarios, unreadable baseline schema, and outcome changes.
````

### item-part-f4e88946d3047a5e9fd3b55f67e6b88f7c6713758ff07f931e5904257e1769df

**Build self-contained static HTML gallery generator, template, and TestWriteGallery**

Assignment: **Later** · proposed rank `r-10850` · census ordinal 206.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Part of the plan-synced task item-startup-message-gallery-smg2 (Build static HTML generator, source/wording index, baseline Git reader, and `just dev-messages`).
Task description: read the plan section docs/design/startup-message-gallery-plan.md#task-smg2-build-static-html-generator-sourcewording-index-baseline-git-reader-and-just-dev-messages.
Design document: docs/design/startup-message-gallery.md.
Parent criterion c1: `internal/messagegallery/ansi.go` converts captured bytes for the five views (Styled, Escapes visible, Plain, Final frame, Persistent log): interprets only the SGR subset emitted by `richtext`/`progress`, `\r`, `\x1b[K`, `\x1b[2K`, and `\x1b[<N>A` for multi-line live tails; renders any unknown escape or OSC as a visible token without interpreting it or creating links (C7); draws each variant in a fixed N-column box with no browser rewrap and a marked overflow zone (C3); computes byte length and rune count and flags non-ASCII lines `"column count approximate"` (C6); separates `stderr`, `stdout`, `log-only` (marked `"not on screen"`), and `boot-log` lanes with a merged-order toggle (C11, C12).
Parent criterion c2: `internal/messagegallery/sourceindex.go` parses non-test Go files under `internal/` at generation time to resolve emit-site ordinals to exact call-expression `path:line` (A15) and match wording sites by splitting string literals at format verbs (longest match wins, all ties shown, A5); validates working-tree scenario pins (failing red on a broken working-tree pin, E10) and renders editor links via `YOLO_MESSAGE_GALLERY_EDITOR_URL` (default `vscode://file/{path}:{line}`) with copyable `path:line` text.
Parent criterion c3: `internal/messagegallery/baseline.go` implements the bounded read-only Git reader restricted to ref resolution, listing the capture dir at commit, reading a capture file at commit, reading named source files at commit, and one log read per capture file for `"capture last changed at <commit>"` (E16). Baseline panes resolve emit sites, wording sites, and pins strictly against baseline source (never current source), emit plain copyable `path:line at <commit>` + `git show` (never editor links), compute site fate (`same site in working tree`, `declaration present, site renumbered`, `declaration gone`; E8), and never fail working-tree generation on missing baseline dir/capture/file, removed scenarios, unreadable baseline schema, or broken baseline pins (E9, E12–E14, E17).
Parent criterion c4: `internal/messagegallery/generate.go` and `template.html` emit a self-contained static HTML page via `html/template` with a CSP forbidding network loads, HTML escaping for hostile text (D7), full visibility with JS disabled (E7), a small embedded no-build script for search/filter/pane-selection, side-by-side comparison (two variants, two scenarios, working vs baseline; E1, E2), and valid `"0 scenarios"` output on an empty capture directory. `TestWriteGallery` in `gallery_test.go` is a no-op unless `YOLO_MESSAGE_GALLERY_OUT` is set.
Parent criterion c5: `Justfile` adds `dev-messages port="8766" baseline="HEAD"`: validates the baseline ref before generating (stopping with instructions to run without a baseline if unresolved, E11), runs capture tests in compare mode (stopping and printing the failing package's update command if stale, E15), generates into `.yolo/durable/message-gallery/`, and serves on `127.0.0.1:{{port}}` with no publish/deploy step (D5, E18).


Part html-generator: Build self-contained static HTML gallery generator, template, and TestWriteGallery

This part is responsible only for this share: Deliver `internal/messagegallery/generate.go`, `internal/messagegallery/template.html`, and `internal/messagegallery/gallery_test.go` wiring `ansi.go`, `sourceindex.go`, and `baseline.go` into a self-contained static HTML page via `html/template` with strict network-forbidding CSP, HTML escaping for hostile text (D7), full JS-off visibility (E7), generation-time `SanitizeCapture` and working-tree `CheckPins` enforcement (E10), plain-text wording matching, `NoCaller` handling for `uncovered`, fixed N-column box CSS, `.fg*` and combined style classes, `Rendered.Merged` lane rendering, baseline and removed-scenario HTML panes (zero editor links, `git show`, site fate), valid `"0 scenarios"` output on an empty capture directory, and operator-only `TestWriteGallery`.
Leaves to ansi: ANSI five-view preview converter in `ansi.go`.
Leaves to baseline: Bounded read-only Git baseline reader and baseline pane resolver in `baseline.go`.
Leaves to dev-messages: Justfile `dev-messages` recipe.
Leaves to gallery-ui: Embedded no-build JS and UI controls for search/filters/pane-selection and all three side-by-side comparison modes (E1, E2).
Leaves to source-index: Working-tree Go AST source/wording index in `sourceindex.go`.

Captured criteria:
c5: `Generate` runs `SanitizeCapture` on working-tree captures (D-SMG8), validates working-tree scenario pins via `SourceIndex.CheckPins` failing red on broken pins (E10), matches wording sites against `PlainText` (not raw ANSI), fixes `NoCaller` for helper captures with `Supplements == "uncovered"`, and emits valid `"0 scenarios"` HTML on an empty capture directory.
c6: `generate.go` and `template.html` emit self-contained static HTML via `html/template` with a CSP forbidding network loads, HTML escaping for hostile text (D7), full visibility with JS disabled (E7), fixed N-column box width CSS without browser rewrap (C3), combined style + `.fg*` CSS rules, separated stream lanes plus `Rendered.Merged` view markup (C11, C12), and baseline + removed-scenario HTML panes showing `path:line at <commit>`, `git show`, site fate, and zero editor links (E8, E9, E12-E14, E17).
c7: `TestWriteGallery` in `internal/messagegallery/gallery_test.go` is a no-op unless `YOLO_MESSAGE_GALLERY_OUT` is set and writes `index.html` into that directory when set.
c8: `internal/messagegallery/gallery_test.go` verifies CSP, hostile `<script>` escaping (D7), empty capture dir `"0 scenarios"`, broken working-tree pin refusal (E10), `SanitizeCapture` + `PlainText` wording matching + editor links, fixed N-column box width & merged-order rendering, and baseline/removed-scenario HTML output.
````

### item-part-fc848f34f89cacfefd01d6bfc5bc2fae84f246b07f9bfd466f45451fa86b8c70

**Add embedded no-build search, filters, pane selection, and side-by-side comparison UI**

Assignment: **Later** · proposed rank `r-10860` · census ordinal 207.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Part of the plan-synced task item-startup-message-gallery-smg2 (Build static HTML generator, source/wording index, baseline Git reader, and `just dev-messages`).
Task description: read the plan section docs/design/startup-message-gallery-plan.md#task-smg2-build-static-html-generator-sourcewording-index-baseline-git-reader-and-just-dev-messages.
Design document: docs/design/startup-message-gallery.md.
Parent criterion c1: `internal/messagegallery/ansi.go` converts captured bytes for the five views (Styled, Escapes visible, Plain, Final frame, Persistent log): interprets only the SGR subset emitted by `richtext`/`progress`, `\r`, `\x1b[K`, `\x1b[2K`, and `\x1b[<N>A` for multi-line live tails; renders any unknown escape or OSC as a visible token without interpreting it or creating links (C7); draws each variant in a fixed N-column box with no browser rewrap and a marked overflow zone (C3); computes byte length and rune count and flags non-ASCII lines `"column count approximate"` (C6); separates `stderr`, `stdout`, `log-only` (marked `"not on screen"`), and `boot-log` lanes with a merged-order toggle (C11, C12).
Parent criterion c2: `internal/messagegallery/sourceindex.go` parses non-test Go files under `internal/` at generation time to resolve emit-site ordinals to exact call-expression `path:line` (A15) and match wording sites by splitting string literals at format verbs (longest match wins, all ties shown, A5); validates working-tree scenario pins (failing red on a broken working-tree pin, E10) and renders editor links via `YOLO_MESSAGE_GALLERY_EDITOR_URL` (default `vscode://file/{path}:{line}`) with copyable `path:line` text.
Parent criterion c3: `internal/messagegallery/baseline.go` implements the bounded read-only Git reader restricted to ref resolution, listing the capture dir at commit, reading a capture file at commit, reading named source files at commit, and one log read per capture file for `"capture last changed at <commit>"` (E16). Baseline panes resolve emit sites, wording sites, and pins strictly against baseline source (never current source), emit plain copyable `path:line at <commit>` + `git show` (never editor links), compute site fate (`same site in working tree`, `declaration present, site renumbered`, `declaration gone`; E8), and never fail working-tree generation on missing baseline dir/capture/file, removed scenarios, unreadable baseline schema, or broken baseline pins (E9, E12–E14, E17).
Parent criterion c4: `internal/messagegallery/generate.go` and `template.html` emit a self-contained static HTML page via `html/template` with a CSP forbidding network loads, HTML escaping for hostile text (D7), full visibility with JS disabled (E7), a small embedded no-build script for search/filter/pane-selection, side-by-side comparison (two variants, two scenarios, working vs baseline; E1, E2), and valid `"0 scenarios"` output on an empty capture directory. `TestWriteGallery` in `gallery_test.go` is a no-op unless `YOLO_MESSAGE_GALLERY_OUT` is set.
Parent criterion c5: `Justfile` adds `dev-messages port="8766" baseline="HEAD"`: validates the baseline ref before generating (stopping with instructions to run without a baseline if unresolved, E11), runs capture tests in compare mode (stopping and printing the failing package's update command if stale, E15), generates into `.yolo/durable/message-gallery/`, and serves on `127.0.0.1:{{port}}` with no publish/deploy step (D5, E18).


Part gallery-ui: Add embedded no-build search, filters, pane selection, and side-by-side comparison UI

This part is responsible only for this share: Extend `internal/messagegallery/template.html` and `internal/messagegallery/generate.go` (plus tests in `internal/messagegallery/gallery_ui_test.go`) with the small embedded no-build script (hashed in CSP) and controls for search, domain/evidence/stream/outcome/findings filters, lane/merged-order toggle and pane selection, and all three side-by-side comparison modes (two variants, two scenarios with differing lines marked, working tree vs baseline with before/after panes, unchanged scenarios collapsed, and commit plus uncommitted-changes heading; E1, E2), preserving full visibility when JS is disabled (E7).
Leaves to ansi: ANSI five-view preview converter in `ansi.go`.
Leaves to baseline: Bounded read-only Git baseline reader and baseline pane resolver in `baseline.go`.
Leaves to dev-messages: Justfile `dev-messages` recipe.
Leaves to html-generator: Core static HTML generation, sanitization, pin checking, fixed-width boxes, baseline HTML panes, and `TestWriteGallery`.
Leaves to source-index: Working-tree Go AST source/wording index in `sourceindex.go`.

Captured criteria:
c5: The gallery page embeds a small no-build script (with its matching `sha256-...` hash in the strict network-forbidding CSP) providing substring search, filter controls for domain, evidence class, stream, outcome, and findings, plus pane-selection and separated-vs-merged lane toggle controls (C12).
c6: Side-by-side comparison supports comparing two variants of a scenario and comparing two scenarios with differing lines marked (E1).
c7: Working-tree vs baseline comparison displays before/after panes, collapses unchanged scenarios by default while keeping them expandable, and shows a heading naming the baseline commit and uncommitted working-tree changes (E2), while all tiles remain visible with JS disabled (E7).
c8: `internal/messagegallery/gallery_ui_test.go` verifies the CSP script hash, filter/pane-selection/merged-toggle controls, data attributes and DOM hooks for all three side-by-side comparison modes, and JS-off full visibility.
````

### item-part-f162c55f57ce3419d7fb9d5a15ff80d875b54b2f2b86cade8e59917a558fa692

**Add `just dev-messages` baseline validation, compare-mode check, generation, and loopback server**

Assignment: **Later** · proposed rank `r-10870` · census ordinal 208.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Part of the plan-synced task item-startup-message-gallery-smg2 (Build static HTML generator, source/wording index, baseline Git reader, and `just dev-messages`).
Task description: read the plan section docs/design/startup-message-gallery-plan.md#task-smg2-build-static-html-generator-sourcewording-index-baseline-git-reader-and-just-dev-messages.
Design document: docs/design/startup-message-gallery.md.
Parent criterion c1: `internal/messagegallery/ansi.go` converts captured bytes for the five views (Styled, Escapes visible, Plain, Final frame, Persistent log): interprets only the SGR subset emitted by `richtext`/`progress`, `\r`, `\x1b[K`, `\x1b[2K`, and `\x1b[<N>A` for multi-line live tails; renders any unknown escape or OSC as a visible token without interpreting it or creating links (C7); draws each variant in a fixed N-column box with no browser rewrap and a marked overflow zone (C3); computes byte length and rune count and flags non-ASCII lines `"column count approximate"` (C6); separates `stderr`, `stdout`, `log-only` (marked `"not on screen"`), and `boot-log` lanes with a merged-order toggle (C11, C12).
Parent criterion c2: `internal/messagegallery/sourceindex.go` parses non-test Go files under `internal/` at generation time to resolve emit-site ordinals to exact call-expression `path:line` (A15) and match wording sites by splitting string literals at format verbs (longest match wins, all ties shown, A5); validates working-tree scenario pins (failing red on a broken working-tree pin, E10) and renders editor links via `YOLO_MESSAGE_GALLERY_EDITOR_URL` (default `vscode://file/{path}:{line}`) with copyable `path:line` text.
Parent criterion c3: `internal/messagegallery/baseline.go` implements the bounded read-only Git reader restricted to ref resolution, listing the capture dir at commit, reading a capture file at commit, reading named source files at commit, and one log read per capture file for `"capture last changed at <commit>"` (E16). Baseline panes resolve emit sites, wording sites, and pins strictly against baseline source (never current source), emit plain copyable `path:line at <commit>` + `git show` (never editor links), compute site fate (`same site in working tree`, `declaration present, site renumbered`, `declaration gone`; E8), and never fail working-tree generation on missing baseline dir/capture/file, removed scenarios, unreadable baseline schema, or broken baseline pins (E9, E12–E14, E17).
Parent criterion c4: `internal/messagegallery/generate.go` and `template.html` emit a self-contained static HTML page via `html/template` with a CSP forbidding network loads, HTML escaping for hostile text (D7), full visibility with JS disabled (E7), a small embedded no-build script for search/filter/pane-selection, side-by-side comparison (two variants, two scenarios, working vs baseline; E1, E2), and valid `"0 scenarios"` output on an empty capture directory. `TestWriteGallery` in `gallery_test.go` is a no-op unless `YOLO_MESSAGE_GALLERY_OUT` is set.
Parent criterion c5: `Justfile` adds `dev-messages port="8766" baseline="HEAD"`: validates the baseline ref before generating (stopping with instructions to run without a baseline if unresolved, E11), runs capture tests in compare mode (stopping and printing the failing package's update command if stale, E15), generates into `.yolo/durable/message-gallery/`, and serves on `127.0.0.1:{{port}}` with no publish/deploy step (D5, E18).


Part dev-messages: Add `just dev-messages` baseline validation, compare-mode check, generation, and loopback server

This part is responsible only for this share: Deliver the `dev-messages port="8766" baseline="HEAD"` recipe in `Justfile` that validates the baseline ref up front (accepting empty/`none` and stopping with instructions to run without a baseline if unresolved, E11), runs capture tests in compare mode (stopping and printing the failing package's `YOLO_UPDATE_MESSAGE_CAPTURES=1` update command if stale, E15), generates the static gallery into `.yolo/durable/message-gallery/` via `TestWriteGallery`, and serves it on `127.0.0.1` at the configured port with no publish or deploy step (D5, E18).
Leaves to ansi: ANSI five-view preview converter in `ansi.go`.
Leaves to baseline: Bounded read-only Git baseline reader and baseline pane resolver in `baseline.go`.
Leaves to gallery-ui: Embedded JS filters, pane selection, and side-by-side comparison UI.
Leaves to html-generator: Core static HTML gallery generator and `TestWriteGallery`.
Leaves to source-index: Working-tree Go AST source/wording index in `sourceindex.go`.

Captured criteria:
c5: `Justfile` defines `dev-messages port="8766" baseline="HEAD"` and validates `baseline` up front via read-only `git rev-parse` unless `baseline` is empty or `none`, stopping non-zero with clear instructions on how to run without a baseline when the ref cannot be resolved (E11).
c6: Before generating HTML, `dev-messages` runs message-gallery capture tests in compare mode (without `YOLO_UPDATE_MESSAGE_CAPTURES`), stopping non-zero and printing the failing package's `YOLO_UPDATE_MESSAGE_CAPTURES=1 go test ...` update command when captures are stale (E15).
c7: `dev-messages` invokes `TestWriteGallery` with `YOLO_MESSAGE_GALLERY_OUT=.yolo/durable/message-gallery` and `YOLO_MESSAGE_GALLERY_BASELINE` (empty when `baseline` is `none`) and serves `.yolo/durable/message-gallery/` on `127.0.0.1` at the chosen port with no publish or deploy step (D5, E18).
c8: A targeted test verifies the `dev-messages` recipe's unresolved-baseline refusal message and compare-mode failure guidance without starting a blocking HTTP server.
````

### item-startup-message-gallery-smg3

**Capture the Stage 1 scope-prompt trio in `internal/cli/run`**

Assignment: **Later** · proposed rank `r-10880` · census ordinal 210.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/startup-message-gallery-plan.md#task-smg3-capture-the-stage-1-scope-prompt-trio-in-internalclirun).

### item-startup-message-gallery-smg5

**Capture the Stage 2 contrast set across `cli/run`, `entrypoint`, and `progress`**

Assignment: **Later** · proposed rank `r-10890` · census ordinal 211.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/startup-message-gallery-plan.md#task-smg5-capture-the-stage-2-contrast-set-across-clirun-entrypoint-and-progress).

### item-startup-message-gallery-smg6

**Implement AST emit-site census, coverage page, computed findings, and first `Run`-level narrative**

Assignment: **Later** · proposed rank `r-10900` · census ordinal 212.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/startup-message-gallery-plan.md#task-smg6-implement-ast-emit-site-census-coverage-page-computed-findings-and-first-run-level-narrative).

### item-startup-message-gallery-smg7

**Build the gallery coverage ratchet and widen boot-log coverage (smg7)**

Assignment: **Later** · proposed rank `r-10910` · census ordinal 213.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/startup-message-gallery-plan.md#task-smg7-implement-stage-4-domain-ratchet-coverage-gate-oq-smg1-option-b-boot-log-widening-and-gallery-index).

### item-startup-message-gallery-smg8

**Verify combined suite, acceptance scenarios, and advance design docs to `stage: BUILT`**

Assignment: **Later** · proposed rank `r-10920` · census ordinal 214.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/startup-message-gallery-plan.md#task-smg8-verify-combined-suite-acceptance-scenarios-and-advance-design-docs-to-stage-built).

### item-design-plans-notch-convergence

**Notch convergence : one code path per concern, and the loopback services that assumed a boundary**

Assignment: **Later** · proposed rank `r-10930` · census ordinal 215.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](notch-convergence.md).

### item-computed-briefings-t4

**Composition callers and fatal publication**

Assignment: **Later** · proposed rank `r-10940` · census ordinal 216.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/computed-briefings-plan.md#task-t4-composition-callers-and-fatal-publication).

### item-computed-briefings-t5

**Live scope refresh and delivery**

Assignment: **Later** · proposed rank `r-10950` · census ordinal 217.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/computed-briefings-plan.md#task-t5-live-scope-refresh-and-delivery).

### item-design-research-macos-vm-runtime-comparison

**Compare native Mac VM workload performance without yolo**

Assignment: **Later** · proposed rank `r-10960` · census ordinal 218.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../research/macos-vm-runtime-comparison.md).

### item-research-macos-vm-runtime-comparison-m1

**Verify VZ pre-filing facts on macOS and file the Feedback Assistant request**

Assignment: **Later** · proposed rank `r-10970` · census ordinal 219.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../research/macos-vm-runtime-comparison-plan.md#task-m1-verify-vz-pre-filing-facts-on-macos-and-file-the-feedback-assistant-request).

### item-research-macos-vm-runtime-comparison-m2

**Diagnose why libkrun 1.19.0 free page reporting returned no memory on macOS**

Assignment: **Later** · proposed rank `r-10980` · census ordinal 220.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../research/macos-vm-runtime-comparison-plan.md#task-m2-diagnose-why-libkrun-1190-free-page-reporting-returned-no-memory-on-macos).

### item-research-macos-vm-runtime-comparison-m3

**Record remaining follow-up outcomes in the research doc and close this plan**

Assignment: **Later** · proposed rank `r-10990` · census ordinal 221.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../research/macos-vm-runtime-comparison-plan.md#task-m3-record-remaining-follow-up-outcomes-in-the-research-doc-and-close-this-plan).

### item-design-research-orbstack-as-a-podman-host

**Running yolo on OrbStack without a Docker backend: podman inside an OrbStack Linux machine**

Assignment: **Later** · proposed rank `r-11000` · census ordinal 223.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../research/orbstack-as-a-podman-host.md).

### item-research-apple-container-file-cost-t3

**Record native volume-probe results and hand off to VM-local volumes (t3)**

Assignment: **Later** · proposed rank `r-11010` · census ordinal 224.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../research/apple-container-file-cost-plan.md#task-t3-record-the-mac-runners-ac-volume-probe-results-in-5-and-hand-off-to-vm-local-volumes).

### item-design-design-claude-login-without-interception

**Claude login without interception: share the grant, not the file**

Assignment: **Later** · proposed rank `r-11020` · census ordinal 225.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/claude-login-without-interception.md).

### item-claude-login-without-interception-t1

**Make the credential view unconditional; remove switch and jail bridge (t1)**

Assignment: **Later** · proposed rank `r-11030` · census ordinal 226.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/claude-login-without-interception-plan.md#task-t1-remove-the-temporary-credential-view-switch-and-jail-bridge-make-jail-credential-views-unconditional-and-cut-over-yolo-host----claude-to-the-managed-view-by-default-t1-does-not-remove-interception-tasks-t2-and-t3-do-that-cl-d2-cl-d10-cl-d22-oq-ci1).

### item-claude-login-without-interception-t2

**Remove OAuth terminator, CA minting, and interception-only broker code (t2)**

Assignment: **Later** · proposed rank `r-11040` · census ordinal 227.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/claude-login-without-interception-plan.md#task-t2-delete-oauth-terminator-ca-minting-and-interception-only-broker-code-cl-d2-cl-d7).

### item-claude-login-without-interception-t3

**Remove interception fields from the loophole framework (t3)**

Assignment: **Later** · proposed rank `r-11050` · census ordinal 228.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/claude-login-without-interception-plan.md#task-t3-delete-intercepts-broker_ip-and-ca_cert-from-the-loophole-framework-cl-d7).

### item-claude-login-without-interception-t4

**Graduate the login docs and update the user guide (t4)**

Assignment: **Later** · proposed rank `r-11060` · census ordinal 229.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

[Owning source](../design/claude-login-without-interception-plan.md#task-t4-graduate-docs-close-oq-nc2-and-update-user-guide-oq-cl1-cl-d7).

### item-comments-github-write-scopes-plan-1

**Answer 1 review comments on Plan: the GitHub work kinds, after repository binding**

Assignment: **Later** · proposed rank `r-11070` · census ordinal 239.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured criteria:
c1: Every comment in the batch is addressed in docs/design/github-write-scopes-plan.md (or answered with zero diff) and summarized in replies.jsonl.
c2: The configured document gate checks pass on docs/design/github-write-scopes-plan.md.
c3: replies.jsonl contains one valid JSON line per comment ID in the batch, and no other.
````

### item-request-be843dafc8

**Design: rollback to previous working yolo-jail generation or past launch state**

Assignment: **Later** · proposed rank `r-11080` · census ordinal 240.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Owner request: make it easy to roll back to — or one-shot launch with — a previous known-good yolo-jail generation or past working launch state when an upgrade/relaunch breaks a workflow (as in YOLO-JAIL-16).

Requirements to design and build:
- List recent working yolo-jail installed generations / versions (e.g. ~/.local/share/yolo-jail/flake-bundles/<stamp>/ + host binary generations) and past working launches from yolo history.
- Roll back or one-shot launch a workspace with a chosen prior working yolo-jail generation/state, and consider extending the same rollback/pick-a-working-version pattern to captured agent/pack versions (such as pi fork captures).
- Write a design doc in docs/design/ (placed on docs/plans/roadmap.md) with clear OQs for Vantage Planning Mode before implementation.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-part-a5c8df8cad1a6aee1d6de97a6cb30c776b5e181d5e9c405d78904ec7b5247db2

**Emit preparation.build trace span attributes and restore build-jail log headers**

Assignment: **Later** · proposed rank `r-11090` · census ordinal 241.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Follow-up to item-request-8ccf1c6721 with exact file:line findings from host log audit (638a4fce):

1. Explicit old->new rebuild reason lines so the owner can manually verify every rebuild:
   - Patched forks/extensions (`internal/cli/patchedadvance.go:1633-1657`, `3108-3125`): replace the conflated `"its series or build recipe edited"` string and opaque `v1.8.0 (867444aa) -> v1.8.0 (867444aa)` line with only the changed key(s): `upstream=<old>-><new>`, `patch-branch=<old>-><new>`, `series=<old8>-><new8>`, `recipe=<old12>-><new12>`, or `store=<key8> missing`.
   - Pack-tree programs (`internal/cli/run/packtreebuild.go:405-414`, `forkbuild.go:1414`): print `tree=<prev8|none>-><new8> (<dirty|committed@sha8>)`, `recipe=<prev12|none>-><new12>`, `platform=<os/arch>`, `key=<key8>`.
   - Verify local-clone pack-tree digesting NEVER hashes uncommitted/untracked files when `dirty` is omitted/false (owner's `flapboard` pack has `local = "~/code/flapboard"` without `dirty = true`, yet rebuilt 55 times in 35h).

2. Pack-tree failure backoff & repeat-build bug:
   - `packtreebuild.go:445` retries failed pack-tree builds on every launch with zero backoff (`fork-473bf8c3` failed 5x in 2m; `fork-33a58738` failed 4x in 1m). Add a short/explicit backoff or failure record per `(key, tree_digest)` with clear next step (`yolo pack build` or next commit).
   - Investigate why `f4b652a8` (`fork-e5433aef`) rebuilt with `rc=0` twice in 8 minutes and fix any cache-key/store-write race.

3. Trace & sealed-log attribution:
   - Emit `{target, kind, trigger, old_rev, new_rev, old_recipe, new_recipe, store_key, image_id}` attrs on `preparation.build` trace spans (currently `attrs={}`).
   - Restore the `=== build jail output of <target> at <rev>` header in `build-jail-fork-*.log` (missing since Dec 7 01:43).

Add unit/regression tests for each item.


Part trace-log-attribution: Emit preparation.build trace span attributes and restore build-jail log headers

This part is responsible only for this share: Restore structured trace and sealed build-jail log attribution:
1. Emit `{target, kind, trigger, old_rev, new_rev, old_recipe, new_recipe, store_key, image_id}` attributes on `preparation.build` trace spans (`internal/cli/buildpool.go:345` and its patched-fork/extension and pack-tree build callers) so `preparation.build` spans carry full attribution instead of empty `attrs={}`.
2. Restore the `=== build jail output of <target> at <rev>` header in `build-jail-fork-*.log` (`internal/cli/buildjaillogs.go:307-315`, `internal/cli/forkbuild.go:1103` and log preservation paths) so every preserved `build-jail-fork-*.log` starts with that header.
Add unit/regression tests pinning both the `preparation.build` span attributes and the `build-jail-fork-*.log` header.
Leaves to pack-tree-backoff: Pack-tree failure backoff/record per (key, tree_digest), updating BG-D13 in docs/design/pack-buildable-programs.md, and store-lookup/admission race checks for repeat pack-tree builds.
Leaves to rebuild-reasons: Explicit old->new rebuild reason lines for patched forks/extensions and pack-tree programs, and clean local-clone digesting verification.

Captured criteria:
c5: `preparation.build` trace spans emit the 8-attribute TR-D11-bounded set — `key` (carrying the target on span start) plus `{kind, trigger, old_rev, new_rev, old_recipe, new_recipe, store_key}` on span end, omitting `image_id` (a non-keyed toolchain record per BG-D3) to stay within `MaxAttrs = 8` — across patched-fork/extension and pack-tree builds, pinned by unit/regression tests.
c6: Preserved `build-jail-fork-*.log` files include the `=== build jail output of <target> at <rev>` header across launch and explicit builds, pinned by unit/regression tests.
````

### item-request-197c20a202

**Print exact old->new diff fields on every fork/extension/pack-tree rebuild + fix pack-tree double-build and retry backoff**

Assignment: **Later** · proposed rank `r-11100` · census ordinal 242.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Follow-up to item-request-8ccf1c6721 with exact file:line findings from host log audit (638a4fce):

1. Explicit old->new rebuild reason lines so the owner can manually verify every rebuild:
   - Patched forks/extensions (`internal/cli/patchedadvance.go:1633-1657`, `3108-3125`): replace the conflated `"its series or build recipe edited"` string and opaque `v1.8.0 (867444aa) -> v1.8.0 (867444aa)` line with only the changed key(s): `upstream=<old>-><new>`, `patch-branch=<old>-><new>`, `series=<old8>-><new8>`, `recipe=<old12>-><new12>`, or `store=<key8> missing`.
   - Pack-tree programs (`internal/cli/run/packtreebuild.go:405-414`, `forkbuild.go:1414`): print `tree=<prev8|none>-><new8> (<dirty|committed@sha8>)`, `recipe=<prev12|none>-><new12>`, `platform=<os/arch>`, `key=<key8>`.
   - Verify local-clone pack-tree digesting NEVER hashes uncommitted/untracked files when `dirty` is omitted/false (owner's `flapboard` pack has `local = "~/code/flapboard"` without `dirty = true`, yet rebuilt 55 times in 35h).

2. Pack-tree failure backoff & repeat-build bug:
   - `packtreebuild.go:445` retries failed pack-tree builds on every launch with zero backoff (`fork-473bf8c3` failed 5x in 2m; `fork-33a58738` failed 4x in 1m). Add a short/explicit backoff or failure record per `(key, tree_digest)` with clear next step (`yolo pack build` or next commit).
   - Investigate why `f4b652a8` (`fork-e5433aef`) rebuilt with `rc=0` twice in 8 minutes and fix any cache-key/store-write race.

3. Trace & sealed-log attribution:
   - Emit `{target, kind, trigger, old_rev, new_rev, old_recipe, new_recipe, store_key, image_id}` attrs on `preparation.build` trace spans (currently `attrs={}`).
   - Restore the `=== build jail output of <target> at <rev>` header in `build-jail-fork-*.log` (missing since Dec 7 01:43).

Add unit/regression tests for each item.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-part-2ed1e5d8edcbb1070f567c2f55105343ae9a798f86f1b8af572921e67f183f29

**Investigate non-fatal AC-PARITY #2 DOES NOT HOLD in integration/applecontainerparity_test.go**

Assignment: **Later** · proposed rank `r-11110` · census ordinal 243.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
`Apple Container parity` run `48172751746` (on `14db34c0a`, self-hosted arm64 Mac) passed 21/23 top-level tests (including image realize/load and delta-archive delivery) and failed only 2 tests in `integration/applecontainerkeeper_test.go`:
- `TestAppleContainerKeeperFirstSessionQuitsAlone`: failed 2/15 claims — `the fresh launch discloses its keeper and names its pid (JL-D21)` (line 755) and `the last quit streams the keeper's teardown (JL-D11)` (line 788).
- `TestAppleContainerKeeperMainClientDeath`: failed 1/7 claims — `the last quit streams the keeper's teardown` (line 932).

Both logs actually emitted `The last session ... Ending the jail.` / `The background yolo process is done.` (likely string-match/timestamp/wording drift against the keeper disclosure and teardown stream lines). Also check the two non-fatal `DOES NOT HOLD` lines logged for JL-D30 and AC-PARITY #2 in the same file.

Goal: Inspect `integration/applecontainerkeeper_test.go` around lines 755, 788, 932 vs the actual keeper disclosure/teardown output format in `internal/cli/run` (e.g. timestamp prefix or wording change), fix either the production output (if a real JL-D21/JL-D11 regression) or the test matcher (if benign formatting drift), and verify with `go test -short ./integration` + unit tests for the keeper disclosure/teardown lines.


Part ac-parity-2: Investigate non-fatal AC-PARITY #2 DOES NOT HOLD in integration/applecontainerparity_test.go

This part is responsible only for this share: Inspect the non-fatal DOES NOT HOLD for AC-PARITY #2 — TestAppleContainerRescuesAStrandedSharedDir in integration/applecontainerparity_test.go (lines 256-317; note that the request mistakenly placed AC-PARITY #2 in integration/applecontainerkeeper_test.go) — against stranded shared-directory rescue into GlobalHome in internal/cli/run/prepare.go (prepareWsState / rescueSharedDir), internal/cli/run/storagehelpers.go, and internal/cli/run/legacyhome.go. Fix any test or production defect established from the tree and verify with go test -short ./integration and targeted internal/cli/run unit tests (acseed_test.go, sharedtiermigrate_test.go, legacyhome_test.go); if the cause cannot be established without the macOS CI log or Apple Container hardware, report the obstacle instead of guessing.
Leaves to keeper-wording: Updating the four stale keeper wording assertions (JL-D21, JL-D11, JL-D30) in integration/applecontainerkeeper_test.go (lines 755-756, 788, 880, 932).

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-17e13e1ac1

**Fix Apple Container parity test assertions in integration/applecontainerkeeper_test.go (lines 755, 788, 932)**

Assignment: **Later** · proposed rank `r-11120` · census ordinal 244.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
`Apple Container parity` run `48172751746` (on `14db34c0a`, self-hosted arm64 Mac) passed 21/23 top-level tests (including image realize/load and delta-archive delivery) and failed only 2 tests in `integration/applecontainerkeeper_test.go`:
- `TestAppleContainerKeeperFirstSessionQuitsAlone`: failed 2/15 claims — `the fresh launch discloses its keeper and names its pid (JL-D21)` (line 755) and `the last quit streams the keeper's teardown (JL-D11)` (line 788).
- `TestAppleContainerKeeperMainClientDeath`: failed 1/7 claims — `the last quit streams the keeper's teardown` (line 932).

Both logs actually emitted `The last session ... Ending the jail.` / `The background yolo process is done.` (likely string-match/timestamp/wording drift against the keeper disclosure and teardown stream lines). Also check the two non-fatal `DOES NOT HOLD` lines logged for JL-D30 and AC-PARITY #2 in the same file.

Goal: Inspect `integration/applecontainerkeeper_test.go` around lines 755, 788, 932 vs the actual keeper disclosure/teardown output format in `internal/cli/run` (e.g. timestamp prefix or wording change), fix either the production output (if a real JL-D21/JL-D11 regression) or the test matcher (if benign formatting drift), and verify with `go test -short ./integration` + unit tests for the keeper disclosure/teardown lines.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-part-54fdfce9c6c4034511fd64c3ac04190f450fe78cfbe9a1f0cfc28c0c4ac55451

**Triage and fix remaining 18 macos-user nightly CI failures from run 48006007221**

Assignment: **Later** · proposed rank `r-11130` · census ordinal 245.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
From Mac lab report `2026-12-08-mac-runner-after-reboot-and-parity-keeper-strings.md` (commit `7e38be113`):

1. **Keeper wording drift from `023708f2d` in `integration/`**:
   - `integration/macosuserspawnlock_test.go:256-259` (`hd10KeeperRole`): still matches removed strings `keeper: yolo internal daemon jail-keeper will hold this workspace's` and `keeper: joined yolo internal daemon jail-keeper (pid `, so every launch classifies as `none`. Update to match the current keeper disclosure/join lines (or stable token/event record).
   - Audit `integration/` for any other stale pre-`023708f2d` keeper/launch strings (note `integration/applecontainerkeeper_test.go` is also tracked in `item-request-17e13e1ac1`, coordinate or fix cleanly).

2. **`macos-user` nightly (`48006007221` on `1fbc1e48e`, red since 2026-11-28 with 22 failures)**:
   - Run `gh run view 48006007221 -R mschulkind-oss/yolo-jail --log-failed` (or inspect each failing test) to enumerate all 22 failures.
   - Known examples from the lab report:
     - `TestMacosUserAutopruneRemovesAnOrphan`: expects `boot autoprune: removing yolo-it-orphan`, code now prints `Note: yolo is removing yolo-it-orphan (3 B): ...` (wording drift).
     - `TestMacosUserGuestSessionsReachTheUnifiedHome`: expects `Merged 1 files`, code prints `Merged 2 files from 1 homes into this workspace's shared home.` because `jail-history/<hash>.jsonl` moves too (W-UH7 behavior).
     - `TestMacosUserOpensTheAWSDoorwayOutsideTheSandbox`: expects a line saying it opened the AWS doorway (likely wording drift).
     - `TestMacosUserHostFloorBuildsAForkFixtureForTheMac`: `open .../captures/entries/c2e630b4507c7c0c/capture-manifest.json: no such file or directory`.
   - Fix all wording-drift and behavior regressions across the 22 tests, verify `go test -short ./integration` and relevant unit tests pass under `tmp-leak-gate.py`, and run `just lint-ci`.


Part macos-user-remaining-nightly-failures: Triage and fix remaining 18 macos-user nightly CI failures from run 48006007221

This part is responsible only for this share: Enumerate and fix the remaining 18 unnamed failing tests from GitHub Actions run `48006007221` (`macos-user.yml` on `1fbc1e48e`, red since 2026-11-28 with 22 failures total; the 4 named failures from the lab report are owned by sibling parts). Note: the failed-job log (`macos-user-48006007221.log`) is not in the repository tree (it lives on the owner's Mac at `/Users/Shared/yolo/evidence/2026-12-08a/macos-user-48006007221.log`) and `gh run view 48006007221 -R mschulkind-oss/yolo-jail --log-failed` requires GitHub network access unavailable inside the confined jail. If the log or failing test list is not available in the workspace, stop immediately with `OBSTACLE: access` asking the owner to supply the failing test list or log from run `48006007221`.
Leaves to keeper-wording-drift: Updating stale pre-023708f2d keeper strings in `integration/`.
Leaves to macos-user-host-floor-capture-manifest: Diagnosing and fixing `TestMacosUserHostFloorBuildsAForkFixtureForTheMac`.
Leaves to macos-user-wording-and-unified-home: Fixing `TestMacosUserAutopruneRemovesAnOrphan`, `TestMacosUserOpensTheAWSDoorwayOutsideTheSandbox`, and `TestMacosUserGuestSessionsReachTheUnifiedHome`.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-563961bd59

**Fix remaining macos-user nightly failures and keeper wording drift**

Assignment: **Later** · proposed rank `r-11140` · census ordinal 246.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
From Mac lab report `2026-12-08-mac-runner-after-reboot-and-parity-keeper-strings.md` (commit `7e38be113`):

1. **Keeper wording drift from `023708f2d` in `integration/`**:
   - `integration/macosuserspawnlock_test.go:256-259` (`hd10KeeperRole`): still matches removed strings `keeper: yolo internal daemon jail-keeper will hold this workspace's` and `keeper: joined yolo internal daemon jail-keeper (pid `, so every launch classifies as `none`. Update to match the current keeper disclosure/join lines (or stable token/event record).
   - Audit `integration/` for any other stale pre-`023708f2d` keeper/launch strings (note `integration/applecontainerkeeper_test.go` is also tracked in `item-request-17e13e1ac1`, coordinate or fix cleanly).

2. **`macos-user` nightly (`48006007221` on `1fbc1e48e`, red since 2026-11-28 with 22 failures)**:
   - Run `gh run view 48006007221 -R mschulkind-oss/yolo-jail --log-failed` (or inspect each failing test) to enumerate all 22 failures.
   - Known examples from the lab report:
     - `TestMacosUserAutopruneRemovesAnOrphan`: expects `boot autoprune: removing yolo-it-orphan`, code now prints `Note: yolo is removing yolo-it-orphan (3 B): ...` (wording drift).
     - `TestMacosUserGuestSessionsReachTheUnifiedHome`: expects `Merged 1 files`, code prints `Merged 2 files from 1 homes into this workspace's shared home.` because `jail-history/<hash>.jsonl` moves too (W-UH7 behavior).
     - `TestMacosUserOpensTheAWSDoorwayOutsideTheSandbox`: expects a line saying it opened the AWS doorway (likely wording drift).
     - `TestMacosUserHostFloorBuildsAForkFixtureForTheMac`: `open .../captures/entries/c2e630b4507c7c0c/capture-manifest.json: no such file or directory`.
   - Fix all wording-drift and behavior regressions across the 22 tests, verify `go test -short ./integration` and relevant unit tests pass under `tmp-leak-gate.py`, and run `just lint-ci`.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-part-6535f05fec5b7910a5bbea6e4b33bef0b64f9af78b25d6376fda5dee3fc8692d

**Retire 2026-12-08 Mac runner reboot and parity lab report and repoint inbound link**

Assignment: **Later** · proposed rank `r-11150` · census ordinal 247.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Per `.pi/skills/mac-handoff/SKILL.md` steps 3-4 ("Fold the results in" + "Retire the report"), fold all 7 Mac lab reports into their owning docs, repoint inbound links, `git rm` the retired reports, and verify `./scripts/vantage-check.sh check --strict` passes:

1. `docs/lab-reports/2026-11-25-mac-apple-container-after-macos-user.md` (at `1c0e0d50f`):
   - In `docs/plans/BACKLOG.md`, delete `#apple-container-start-in-macos-user-workspace` and duplicate bullet 5 under `#mac-claude-login-residue` (confirmed resolved at `1c0e0d50f` by per-setup homes `.yolo/setups/<setup>/home`).

2. `docs/lab-reports/2026-11-25-mac-approvalnotify-sigint-and-host-recheck.md` (at `e71c48e9c`):
   - In `docs/plans/BACKLOG.md`:
     - Update `#approvalnotify-decision-flake`: mark cause confirmed deterministic (passes 5/5 foreground & job-controlled `&`, fails 3/3 in 5.18-5.24s `status=-1 out=""` when `SIGINT` is ignored on entry; production `Decision` inherits `SIG_IGN` too; next step is resetting `SIGINT` in fixture/Decision + `SIG_IGN` regression test).
     - Delete `#host-launch-invalid-context-recheck` (`yolo host -- true </dev/null` with `copilot` exited 0 both inside active `yolo host` env and with `YOLO_*`/`PI_CODING_AGENT_DIR` unset).

3. `docs/lab-reports/2026-11-25-mac-check-ci-without-yolo-and-excl-probe.md` (at `898222bc6`):
   - In `docs/design/macos-user-model-plan.md` (`#MMP-D37` ledger row): record that `YOLO_TEST_MACOS_USER=1` integration tests passed natively on macOS at `898222bc6` (2026-11-25): `TestMacosUserDenyDefaultProfileEnforcesItsRules` (76/79 pass, 3 host-env skips), `TestMacosUserDenyDefaultCasesAreWellFormed`, and `TestMacosUserDenyDefaultRegistryMatchesTheProfile`.

4. `docs/lab-reports/2026-11-25-mac-cli-suite-timing-and-dry-run-reread.md` (at `033c405d1`):
   - In `docs/plans/BACKLOG.md`:
     - Update `#cli-short-suite-slowdown` (and `docs/reference/test-suite-speed.md` if needed): record `033c405d1` breakdown (no single long pole; 8-10ms exec floor under CrowdStrike Falcon; inheriting `yolo host` guardrails `bin/block/` on `PATH` raised `git --version` from 24ms to 44ms and slowed `internal/cli` from 956s to 1,574s, ~1.65x) and the open decision on stripping `bin/block/` from `PATH` in test suites.
     - Narrow the 2026-10-04 macos-user launch lines reread entry: mark `--dry-run` reread done (`033c405d1`, plus `declared_device_ioctl_allowed` passed on `macos-user.yml` `45530262435` at `e562dcbcb`), leaving only the real USB serial adapter `stty -f` check.

5. `docs/lab-reports/2026-11-27-mac-trace-store-refuses-a-symlinked-ancestor.md` (at `447f52051`):
   - In `docs/design/startup-tracing.md`: add a 1-line note that `00a884893` was confirmed natively on macOS at `e40bb4c10` (2026-12-02: `/var`-prefixed `HOME` records a launcher lane and all three trace tests pass).

6. `docs/lab-reports/2026-12-02-mac-unified-home-witnesses.md` (at `e40bb4c10`):
   - Refresh `docs/design/unified-workspace-home-plan.md` (`:22`, `:459`) and `docs/design/unified-workspace-home.md` (`:539`, `:552`): note U9-U15 landed and stamp re-run commit floor `452bccd4b` or later for W-UH1, W-UH8, W-UH9, W-UH10.
   - Record the incidental finding (`yolo: trace lane unavailable; continue with host-perf.log and inspect trace-store admission` at macos-user keeper teardown during W-UH4) in `docs/design/startup-tracing.md` or `docs/plans/BACKLOG.md`.
   - Repoint all 5 live inbound links (`docs/reference/jail-home.md:1731`, `docs/design/unified-workspace-home.md:539,552`, `docs/design/unified-workspace-home-plan.md:22,459`) from `../lab-reports/2026-12-02-mac-unified-home-witnesses.md` to plain-text date/commit citations (`2026-12-02 Mac run at e40bb4c10; retired report in git history`).

7. `docs/lab-reports/2026-12-08-mac-runner-after-reboot-and-parity-keeper-strings.md` (from `origin/main` `7e38be113`, at `e8c275383`):
   - In `docs/reference/mac-actions-runner.md`: add a short reboot-recovery note (2026-12-08 at `e8c275383`: `actions.runner`, Apple Container services in `gui/501`, `local.container-system-start`, `yolo-ac-builder`, `com.yolo-jail.mac-runner-dispatch`, and `com.yolo-jail.store-gc` all recovered cleanly after reboot; Podman machine does not auto-start at login and no scheduled self-hosted job needs it).
   - In `docs/plans/BACKLOG.md`: record the Apple Container parity / `macosuserspawnlock_test.go` keeper wording drift since `023708f2d` (including `AC-PARITY #2 VERDICT: DOES NOT HOLD`) and the `macos-user.yml` nightly 22-failure triage (`48006007221`, red since 2026-11-28), noting both are queued for repair.

8. Retire all 7 reports with `git rm` (every `docs/lab-reports/2026-*.md` file present on the branch, leaving `docs/lab-reports/README.md` intact). Verify zero broken links with `./scripts/vantage-check.sh check --strict` and `just lint-ci`.


Part retire-report-7-mac-runner-reboot-parity: Retire 2026-12-08 Mac runner reboot and parity lab report and repoint inbound link

This part is responsible only for this share: Complete the retirement of `docs/lab-reports/2026-12-08-mac-runner-after-reboot-and-parity-keeper-strings.md` (whose fold-ins into `docs/reference/mac-actions-runner.md` and `docs/plans/BACKLOG.md#apple-container-parity-keeper-drift-and-macos-user-nightly` already landed in `07a770e9e`): (1) `git rm docs/lab-reports/2026-12-08-mac-runner-after-reboot-and-parity-keeper-strings.md`; (2) repoint the live inbound link in `docs/lab-reports/2026-12-08-mac-seatbelt-self-read-write-mounts-from-home.md` (line 131, currently linking to `2026-12-08-mac-runner-after-reboot-and-parity-keeper-strings.md#3-the-macos-user-nightly-has-been-red-since-2026-11-28-partly-for-the-same-reason`) to `../plans/BACKLOG.md#apple-container-parity-keeper-drift-and-macos-user-nightly` with a plain-text reference to the 2026-12-08 Mac run at `e8c275383` (retired report in git history); (3) leave `docs/lab-reports/README.md`, `docs/reference/mac-actions-runner.md`, `docs/plans/BACKLOG.md`, and all other lab reports untouched; (4) verify `./scripts/vantage-check.sh check --strict`, `uvx vantage-check` on the modified Markdown file, and `just lint-ci` pass with zero broken links.

Captured criteria:
c5: `docs/lab-reports/2026-12-08-mac-runner-after-reboot-and-parity-keeper-strings.md` is removed with `git rm` and no unrequested files are modified.
c6: The inbound link at `docs/lab-reports/2026-12-08-mac-seatbelt-self-read-write-mounts-from-home.md:131` is repointed to `../plans/BACKLOG.md#apple-container-parity-keeper-drift-and-macos-user-nightly` (noting the retired 2026-12-08 report at `e8c275383` in git history) and no broken links remain.
c7: `./scripts/vantage-check.sh check --strict`, `uvx vantage-check` on `docs/lab-reports/2026-12-08-mac-seatbelt-self-read-write-mounts-from-home.md`, and `just lint-ci` pass.
c8: No `<!-- tillr: item … -->` comment is added, edited, or relied on.
````

### item-request-82536d480c

**Fold in and retire all 7 Mac lab reports (2026-11-25 through 2026-12-08)**

Assignment: **Later** · proposed rank `r-11160` · census ordinal 248.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Per `.pi/skills/mac-handoff/SKILL.md` steps 3-4 ("Fold the results in" + "Retire the report"), fold all 7 Mac lab reports into their owning docs, repoint inbound links, `git rm` the retired reports, and verify `./scripts/vantage-check.sh check --strict` passes:

1. `docs/lab-reports/2026-11-25-mac-apple-container-after-macos-user.md` (at `1c0e0d50f`):
   - In `docs/plans/BACKLOG.md`, delete `#apple-container-start-in-macos-user-workspace` and duplicate bullet 5 under `#mac-claude-login-residue` (confirmed resolved at `1c0e0d50f` by per-setup homes `.yolo/setups/<setup>/home`).

2. `docs/lab-reports/2026-11-25-mac-approvalnotify-sigint-and-host-recheck.md` (at `e71c48e9c`):
   - In `docs/plans/BACKLOG.md`:
     - Update `#approvalnotify-decision-flake`: mark cause confirmed deterministic (passes 5/5 foreground & job-controlled `&`, fails 3/3 in 5.18-5.24s `status=-1 out=""` when `SIGINT` is ignored on entry; production `Decision` inherits `SIG_IGN` too; next step is resetting `SIGINT` in fixture/Decision + `SIG_IGN` regression test).
     - Delete `#host-launch-invalid-context-recheck` (`yolo host -- true </dev/null` with `copilot` exited 0 both inside active `yolo host` env and with `YOLO_*`/`PI_CODING_AGENT_DIR` unset).

3. `docs/lab-reports/2026-11-25-mac-check-ci-without-yolo-and-excl-probe.md` (at `898222bc6`):
   - In `docs/design/macos-user-model-plan.md` (`#MMP-D37` ledger row): record that `YOLO_TEST_MACOS_USER=1` integration tests passed natively on macOS at `898222bc6` (2026-11-25): `TestMacosUserDenyDefaultProfileEnforcesItsRules` (76/79 pass, 3 host-env skips), `TestMacosUserDenyDefaultCasesAreWellFormed`, and `TestMacosUserDenyDefaultRegistryMatchesTheProfile`.

4. `docs/lab-reports/2026-11-25-mac-cli-suite-timing-and-dry-run-reread.md` (at `033c405d1`):
   - In `docs/plans/BACKLOG.md`:
     - Update `#cli-short-suite-slowdown` (and `docs/reference/test-suite-speed.md` if needed): record `033c405d1` breakdown (no single long pole; 8-10ms exec floor under CrowdStrike Falcon; inheriting `yolo host` guardrails `bin/block/` on `PATH` raised `git --version` from 24ms to 44ms and slowed `internal/cli` from 956s to 1,574s, ~1.65x) and the open decision on stripping `bin/block/` from `PATH` in test suites.
     - Narrow the 2026-10-04 macos-user launch lines reread entry: mark `--dry-run` reread done (`033c405d1`, plus `declared_device_ioctl_allowed` passed on `macos-user.yml` `45530262435` at `e562dcbcb`), leaving only the real USB serial adapter `stty -f` check.

5. `docs/lab-reports/2026-11-27-mac-trace-store-refuses-a-symlinked-ancestor.md` (at `447f52051`):
   - In `docs/design/startup-tracing.md`: add a 1-line note that `00a884893` was confirmed natively on macOS at `e40bb4c10` (2026-12-02: `/var`-prefixed `HOME` records a launcher lane and all three trace tests pass).

6. `docs/lab-reports/2026-12-02-mac-unified-home-witnesses.md` (at `e40bb4c10`):
   - Refresh `docs/design/unified-workspace-home-plan.md` (`:22`, `:459`) and `docs/design/unified-workspace-home.md` (`:539`, `:552`): note U9-U15 landed and stamp re-run commit floor `452bccd4b` or later for W-UH1, W-UH8, W-UH9, W-UH10.
   - Record the incidental finding (`yolo: trace lane unavailable; continue with host-perf.log and inspect trace-store admission` at macos-user keeper teardown during W-UH4) in `docs/design/startup-tracing.md` or `docs/plans/BACKLOG.md`.
   - Repoint all 5 live inbound links (`docs/reference/jail-home.md:1731`, `docs/design/unified-workspace-home.md:539,552`, `docs/design/unified-workspace-home-plan.md:22,459`) from `../lab-reports/2026-12-02-mac-unified-home-witnesses.md` to plain-text date/commit citations (`2026-12-02 Mac run at e40bb4c10; retired report in git history`).

7. `docs/lab-reports/2026-12-08-mac-runner-after-reboot-and-parity-keeper-strings.md` (from `origin/main` `7e38be113`, at `e8c275383`):
   - In `docs/reference/mac-actions-runner.md`: add a short reboot-recovery note (2026-12-08 at `e8c275383`: `actions.runner`, Apple Container services in `gui/501`, `local.container-system-start`, `yolo-ac-builder`, `com.yolo-jail.mac-runner-dispatch`, and `com.yolo-jail.store-gc` all recovered cleanly after reboot; Podman machine does not auto-start at login and no scheduled self-hosted job needs it).
   - In `docs/plans/BACKLOG.md`: record the Apple Container parity / `macosuserspawnlock_test.go` keeper wording drift since `023708f2d` (including `AC-PARITY #2 VERDICT: DOES NOT HOLD`) and the `macos-user.yml` nightly 22-failure triage (`48006007221`, red since 2026-11-28), noting both are queued for repair.

8. Retire all 7 reports with `git rm` (every `docs/lab-reports/2026-*.md` file present on the branch, leaving `docs/lab-reports/README.md` intact). Verify zero broken links with `./scripts/vantage-check.sh check --strict` and `just lint-ci`.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-part-a80be7cfbc83fb0c5368c130ceb1889b743a2dc7c2073bf37bc81711d9764649

**Disclose owner CPU governance on mapped launches, including normal priority**

Assignment: **Later** · proposed rank `r-11170` · census ordinal 249.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
`docs/design/background-cpu-priority.md` is now `DECIDED` (`OQ-BCP1` ruled 2026-12-08: Option A — owner-managed `<stem>.slice` governs mapped `resource_groups` launches; `yolo-jails.slice` applies to unmapped launches only, with launch disclosure on how to set `CPUWeight=idle` on `<stem>.slice`).

Implement default-on background CPU priority (`machine.resources.cpu_priority = "idle" | "normal"`, user-scope only, `yolo-jails.slice` runtime systemd user slice, graceful degradation with non-suppressible disclosure, `yolo check` read-only status, and full unit test coverage including `inherit.go` exclusion and `setupcensus`) per `docs/design/background-cpu-priority.md`.


Part mapped-optout-disclosure: Disclose owner-slice CPU governance on mapped launches even when cpu_priority is "normal", and stop yolo check over-promising normal priority

This part is responsible only for this share: Close the OQ-BCP1 gap at the mapped/opt-out intersection found by the closing check, per docs/design/background-cpu-priority.md §5 ("Precedence for mapped launches") and the OQ-BCP1 ledger row. (1) internal/cli/run/cpupriority.go planCPUPriority: the `priority == config.CPUPriorityNormal` early return currently runs before the `mappedUnit != ""` branch, so a mapped resource_groups launch with cpu_priority = "normal" prints no disclosure. Reorder so that, on Linux Podman, a mapped launch always takes the cpuPrioMapped action and prints the disclosure that CPU priority is governed by the owner's <stem>.slice and how to set CPUWeight=idle on it, regardless of cpu_priority: opting out of yolo-jails.slice does not override an owner-managed slice. A mapped launch still emits no --cgroup-parent=yolo-jails.slice, makes no systemctl --user calls, and never mutates <stem>.slice or child CPUWeight. Unmapped opt-out behavior is unchanged: no --cgroup-parent=yolo-jails.slice, no systemctl --user calls, no disclosure. (2) internal/cli/check/section_cpupriority.go: the "normal (opted out)" line currently says "jails run at normal host CPU priority", which is false for jails a resource_groups mapping places under an owner <stem>.slice that sets CPUWeight=idle. Reword it so it claims only that yolo does not place jails in yolo-jails.slice, and, when resource_groups maps any workspace to an owner slice, say that those launches follow the owner slice's CPU policy. Keep the check read-only, with zero host probes inside a jail. (3) Unit tests in the same commit: a planner test for mapped + "normal" asserting the mapped action and disclosure (and no slice parent and no systemctl); a test through the effectful shell or assembled run command that pins the call site, so it fails if the mapped disclosure stops reaching the launch output when cpu_priority is "normal"; and a check-section test for the reworded opted-out line. Change nothing beyond these two code paths and their tests. Live rootless systemd placement is not measurable here (the local podman reports cgroupfs). Say so in the commit body and name the real-host witness from docs/design/background-cpu-priority.md §6 item 5.
Leaves to check-status: the rest of the yolo check CPU priority section (rootless/systemd readiness, cpu.idle read-back, in-jail zero-probe), unchanged except the opted-out wording
Leaves to config: machine.resources.cpu_priority config schema, validation, workspace refusal, inherit.go exclusion, and setup censuses (landed)
Leaves to runtime-slice: unmapped yolo-jails.slice placement, warm/cold paths, degradation disclosures, and macOS VM warnings (unchanged except the mapped/opt-out ordering)

Captured criteria:
c5: A fresh Linux Podman launch mapped by resource_groups to an owner <stem>.slice prints the OQ-BCP1 disclosure, which says CPU priority is governed by <stem>.slice and how to set CPUWeight=idle on it, when machine.resources.cpu_priority is "normal" as well as when it is "idle" or unset. It emits no --cgroup-parent=yolo-jails.slice, makes no systemctl --user calls, and does not modify <stem>.slice or child CPUWeight.
c6: An unmapped launch with machine.resources.cpu_priority = "normal" still emits no --cgroup-parent=yolo-jails.slice, makes no systemctl --user calls, and prints no CPU priority disclosure.
c7: yolo check's opted-out line no longer claims that jails run at normal host CPU priority. It states only that yolo does not place jails in yolo-jails.slice, and it notes that launches mapped by resource_groups follow the owner slice's CPU policy. The check stays read-only and makes zero host probes inside a jail.
c8: Unit tests in the same commit cover the planner's mapped + "normal" case, pin the launch call site so the test fails if the mapped disclosure stops reaching launch output under "normal", and cover the reworded yolo check opted-out line. `go test -short ./internal/cli/run ./internal/cli/check -run CPUPriority` passes.
````

### item-part-cea3377e4396a51cb4a8759495dbde2abe3342b164d315fafd6c2e39189f6257

**Narrow the briefing notice to launches that actually reuse a prior cached capture**

Assignment: **Later** · proposed rank `r-11180` · census ordinal 252.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
From Flapboard YOLO-JAIL-24 (project:forms-auto-review/agent): when a fork or patched-extension capture build fails or is skipped and the jail falls back to a prior cached capture, expose for each fork/captured program: active commit/build SHA, pinned/requested commit SHA, and fallback/skipped status (+ host build log pointer/summary) in `yolo describe` / `yolo pack ls` (including `--json`), and include a concise 1-line notice in the YOLO Environment briefing only when a launch actually fell back to a prior capture.


Part briefing-prior-capture-only: Narrow the briefing notice to launches that actually reuse a prior cached capture

This part is responsible only for this share: Narrow `captureBuildsAlertSection` in `internal/jailcontent/capturebuilds.go` (fed by `launchCaptureBuildStatuses` in `internal/cli/run/capturebuilds.go`) so the 1-line YOLO Environment briefing notice is emitted only for entries whose active build is a prior cached capture rather than the requested build: today the predicate fires on any non-`current` status, including `not-built`, `skipped` and `failed` entries that run no prior capture. Statuses with no prior capture in use stay visible in `yolo describe` and `yolo pack ls` but produce no briefing line. Keep the notice to one line naming each affected fork or extension with its running and requested SHAs. Fatal-by-default refusals (PF-D81, PF-D82, OQ-PPX3, PD-NF1) are untouched.
Leaves to cli-introspection: Per-entry status, SHAs and build-log pointers in yolo describe and yolo pack ls, human and --json, already landed.
Leaves to programs-ls-revert: Removing the out-of-scope capture-build section from yolo programs ls.

Captured criteria:
c5: The YOLO Environment briefing carries the 1-line notice when at least one selected fork or patched/captured extension runs a prior cached capture, and the line names each such entry with its running and requested SHAs.
c6: The briefing carries no capture-build notice when every entry is current, or when the only non-current entries run no prior cached capture (for example `not-built`, `skipped` or `failed` with nothing cached in use).
c7: Unit tests in internal/jailcontent and internal/cli/run cover the notice's presence on a prior-capture launch and its absence on all-current and non-current-without-prior-capture launches, and fail if the narrowed predicate is reverted to any-non-current.
c8: Fatal-by-default patch and build failure refusals (PF-D81, PF-D82, OQ-PPX3, PD-NF1) are unchanged, and no automatic fallback to a prior cached capture is introduced.
````

### item-part-bd2d3cfd696c7f7ab5a52efb18f19fa9b326f3b511f020d3f1dfa0c49e7edee6

**Remove the capture-build section added to yolo programs ls**

Assignment: **Later** · proposed rank `r-11190` · census ordinal 253.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
From Flapboard YOLO-JAIL-24 (project:forms-auto-review/agent): when a fork or patched-extension capture build fails or is skipped and the jail falls back to a prior cached capture, expose for each fork/captured program: active commit/build SHA, pinned/requested commit SHA, and fallback/skipped status (+ host build log pointer/summary) in `yolo describe` / `yolo pack ls` (including `--json`), and include a concise 1-line notice in the YOLO Environment briefing only when a launch actually fell back to a prior capture.


Part programs-ls-revert: Remove the capture-build section added to yolo programs ls

This part is responsible only for this share: Revert the `Capture builds` section that commit 65f5f7de4 added to `programsLs` in `internal/cli/programs.go`: the request names only `yolo describe`, `yolo pack ls` (with `--json`) and the briefing, so `yolo programs ls` must print what it printed before. Drop the `programs_ls` subtest from `internal/cli/capturebuilds_injail_test.go` and the `yolo programs ls` mention in the `CaptureBuildStatus` doc comment in `internal/jailcontent/capturebuilds.go`. Leave the describe and pack ls in-jail coverage in place.
Leaves to briefing-prior-capture-only: Narrowing the briefing notice's predicate.
Leaves to cli-introspection: The capture-build status shown by yolo describe and yolo pack ls, which stays.

Captured criteria:
c5: `yolo programs ls` output, human and --json, carries no capture-build section or fields, and `internal/cli/programs.go` has no capture-build code.
c6: A test in internal/cli asserts that in-jail `yolo programs ls` prints no capture-build section even when `.yolo/capture-builds.json` holds entries, and the describe and pack ls in-jail subtests still pass.
c7: No comment or document still says `yolo programs ls` reads or shows capture-build status.
````

### item-request-acb4d0a422

**perf(entrypoint,cli/run): add sub-spans for unattributed container.provision time**

Assignment: **Later** · proposed rank `r-11200` · census ordinal 256.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
In live host trace `25435b6ca0` (2026-12-10 00:09, `0.21.0+582.g10b2c208dc66`, workspace `a342b980`), `container.provision` (`internal/cli/run/jailperf.go:152`) took **21.85s**, while all recorded `container.boot.*` sub-spans summed to only **~3.2s** (`catalog_installed_orphans` 1.63s, `configure_pack_surfaces` 0.51s, `assert_required_bins` 0.18s, etc.) — leaving **~18.6s** completely unattributed inside `container.provision` (likely `mise install`, `bootstrap`, or program reconciliation).

Emit structured sub-spans (e.g. `container.provision.mise_install`, `container.provision.bootstrap`, `container.provision.reconcile_programs`, etc.) through `boot.log` -> `jailperf.go` so every major phase inside `container.provision` is visible in traces, and add unit tests in `internal/cli/run/jailperf_test.go` and `internal/entrypoint`.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-0f509a5c89

**perf(cli/run): enforce housekeeping.slot budget across long store walks**

Assignment: **Later** · proposed rank `r-11210` · census ordinal 257.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Even after `c751ca312` added a bounded budget to `housekeeping.slot`, live host traces on `10b2c208d` still show `housekeeping.slot` running for **15.69s** (`5a7cc55008`), **15.19s** (`25435b6ca0`), and **7.45s** (`f86358f648`).

Check where `housekeeping.slot` ignores or outruns its context deadline (for example a single uncancelled directory walk, `du`/accounting scan, or podman inspect call inside one store class) and propagate context cancellation through the walk/sub-steps so `housekeeping.slot` honors its budget cleanly without starving concurrent launches. Add a regression test pinning budget cancellation.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-part-ac6901460fb1365e290be35c1688dcd7acdb8ed141489caccd87baaaaab06845

**perf(packdecl): defer full configdoc.Index construction in decodeTOML to error and skip paths**

Assignment: **Later** · proposed rank `r-11220` · census ordinal 258.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Go pprof profiling (artifacts in `/workspace/.yolo/durable/profiler-scout/`) showed `packdecl.decodeTOML` (`internal/packdecl/toml.go:155-195`) dominates manifest decoding across the entire repo:
- `internal/config`: `packdecl.decodeTOML` **65.22% cum CPU**, `configdoc.Parse` **35.02% CPU (21.29s) / 6.10 GB alloc** (`walkTOMLValue` 1.70 GB, `pathKey` 804 MB), `packdecl.unknownFields` **1.38 GB alloc**.
- `internal/packdecl`: `decodeTOML` **52.46% cum CPU**, `configdoc.Parse` **26.23% cum CPU**.
- `internal/packload`: `decodeTOML` **24.68% cum CPU**.

Every `pack.toml` decode currently builds a full `configdoc.Index` (for line/column error reporting), copies to `jsonx.Plain`, `json.Marshal`s to bytes, and `json.Unmarshal`s again — even on the happy path with zero errors.

Defer `configdoc.Parse` / line-column index construction until an error actually needs source locations (or build it lazily), and eliminate redundant JSON marshal/unmarshal passes on the happy path while preserving exact error messages and line/column diagnostics. Pin with unit tests + benchmark/alloc regression check.


Part lazy-index: perf(packdecl): defer full configdoc.Index construction in decodeTOML to error and skip paths

This part is responsible only for this share: Eliminate eager full configdoc.Parse / configdoc.Index construction (indexTOML, walkTOMLValue, pathKey, tomlComments in internal/configdoc/document.go and internal/configdoc/tomlscan.go) on the zero-error happy path of packdecl.decodeTOML (DecodeTOML, DecodeTOMLForUse, DecodeTOMLTolerant, spanning internal/packdecl/toml.go:155-250) while preserving 100% of happy-path ManifestLocation metadata (File, Key, Line, Column) and authored declaration-order sorting. Specifically: (1) Decode ordered TOML values via tomlx.DecodeOrdered while preserving TOML date/time rejection parity (configdoc.validateTOMLConfigValues) and keeping configdoc.Parse / configdoc.FuzzTOMLParse contracts unchanged for existing configedit callers. (2) Supply exact happy-path ManifestLocation (File, Key, Line, Column) and byte offsets (locOffset) via a lightweight structural TOML position pass (without tomlComments or recursive walkTOMLValue/pathKey over leaf scalars, array items, and provider model catalogs) for the exact happy-path structural set: grouped [[<kind>]] contributions (Contribution.Location), [providers.<id>] tables including earliest-descendant fallback when [providers.<id>] has no explicit header (matching locationForProvider/firstIndexedDescendant at internal/packdecl/toml.go:1732-1770), top-level [[launch]] rows, nested [[autonomy]] autonomous/guarded launch rows (AutonomyLaunch.Location) and config rows (AutonomyPosture.configLocations projected onto ConfigOverlay.Location) in both array-table and inline-array spellings, and [[mcp_sign_in_bundle]] rows (internal/packdecl/mcpsigninbundle.go:93). (3) Compute defaultSurfaceCodecs location (internal/packdecl/toml.go:678-685) only on the codec-inference error branch. (4) Construct the full configdoc.Index lazily on demand only when an error, skip, or deep-location fallback requires it (locateTOMLProblems top-level unknown key, providerUnknownLocation, malformed shapes, defaultSurfaceCodecs error path, orderedTableKeys fallback). (5) Preserve all happy-path ManifestLocation values (including packload.launchFlagClaims / LaunchFlagSource.Attribution), authored declaration-order sorting (m.Contributes, groups, merged launches, provider models/variants), and exact strict/use/tolerant error and skip messages with line:column formatting. (6) Pin with unit tests, Go Benchmark* functions, and a deterministic regression test (verifying full configdoc.Index is not built on happy-path decode and enforcing a deterministic testing.AllocsPerRun budget, with no wall-clock timing bounds).
Leaves to direct-decode: Eliminating redundant JSON5 (cleanJSON5) and JSON marshal/unmarshal passes in decodeTOML (including the normalized-map bridge, skew.unknownFields per-key re-parsing overhead, and secondary marshal/unmarshal helpers in normalizeGroupedLaunches, normalizeProvider/decodeStrictValue, and takeManagedMCPMetadata).

Captured criteria:
c5: packdecl.decodeTOML (DecodeTOML, DecodeTOMLForUse, DecodeTOMLTolerant) does not eagerly build a full configdoc.Index (indexTOML, walkTOMLValue, pathKey, tomlComments) on the zero-error happy path; full configdoc.Index construction runs lazily only when an error, skip, or deep-location fallback requires it, and defaultSurfaceCodecs computes its location only on the error branch.
c6: Happy-path ManifestLocation values (File, Key, Line, Column) on Contribution.Location, AutonomyLaunch.Location, AutonomyPosture.configLocations, ConfigOverlay.Location, and LaunchFlagSource.Attribution, plus authored declaration-order sorting across m.Contributes, grouped launches, and provider models/variants, remain identical to eager configdoc.Parse across all shipped packs/*/pack.toml manifests and edge cases (explicit and implicit-header [providers.<id>], top-level [[launch]], nested [[autonomy]] launch/config rows, and [[mcp_sign_in_bundle]]).
c7: TOML date/time rejection parity (validateTOMLConfigValues), exact strict/use/tolerant error and skip messages with line:column diagnostics, and existing configdoc.Parse / configdoc.FuzzTOMLParse contracts for callers outside decodeTOML remain unchanged.
c8: Unit tests, Go Benchmark* functions, and a deterministic lazy-index + testing.AllocsPerRun regression test (with no wall-clock timing assertion) pass under go test -short ./internal/configdoc ./internal/packdecl ./internal/packload.
````

### item-part-83c966ed85582e44067987ba611d38da948f6714f74d901d572421b67d406343

**perf(packdecl): eliminate redundant JSON round-trips and unknownFields re-parsing in decodeTOML**

Assignment: **Later** · proposed rank `r-11230` · census ordinal 259.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Go pprof profiling (artifacts in `/workspace/.yolo/durable/profiler-scout/`) showed `packdecl.decodeTOML` (`internal/packdecl/toml.go:155-195`) dominates manifest decoding across the entire repo:
- `internal/config`: `packdecl.decodeTOML` **65.22% cum CPU**, `configdoc.Parse` **35.02% CPU (21.29s) / 6.10 GB alloc** (`walkTOMLValue` 1.70 GB, `pathKey` 804 MB), `packdecl.unknownFields` **1.38 GB alloc**.
- `internal/packdecl`: `decodeTOML` **52.46% cum CPU**, `configdoc.Parse` **26.23% cum CPU**.
- `internal/packload`: `decodeTOML` **24.68% cum CPU**.

Every `pack.toml` decode currently builds a full `configdoc.Index` (for line/column error reporting), copies to `jsonx.Plain`, `json.Marshal`s to bytes, and `json.Unmarshal`s again — even on the happy path with zero errors.

Defer `configdoc.Parse` / line-column index construction until an error actually needs source locations (or build it lazily), and eliminate redundant JSON marshal/unmarshal passes on the happy path while preserving exact error messages and line/column diagnostics. Pin with unit tests + benchmark/alloc regression check.


Part direct-decode: perf(packdecl): eliminate redundant JSON round-trips and unknownFields re-parsing in decodeTOML

This part is responsible only for this share: Eliminate redundant JSON/JSON5 marshal/unmarshal passes and packdecl.unknownFields re-parsing overhead on the happy path of packdecl.decodeTOML (DecodeTOML, DecodeTOMLForUse, DecodeTOMLTolerant, spanning internal/packdecl/toml.go:155-250) while preserving exact strict/use/tolerant validation, skew/skip policy, and error/skip diagnostics. Specifically: (1) Eliminate the redundant cleanJSON5 (json5.Decode -> jsonx.Plain -> json.Marshal at internal/packdecl/packdecl.go:44-52) and json.Marshal(normalized) -> Decode / decodeForUseWithIndexes / decodeTolerantWithIndexes round-trip on the decodeTOML happy path by decoding the normalized representation directly (or through a clean-JSON-free direct decoder), while keeping legacy pack.json JSON5 decoders (Decode, DecodeForUse, DecodeTolerant) and tomlencode.go contracts unchanged. (2) Eliminate happy-path skew.unknownFields (internal/packdecl/skew.go:241-276) per-key json.Marshal and per-contribution json.NewDecoder.DisallowUnknownFields allocation overhead when no unknown fields exist (e.g., strict-first decode with fallback to per-field isolation only when an unknown field is present, or direct map-to-struct unknown-field tracking), while preserving exact PF-D68 unknown-field skip notes, PF-D69 restrictingKind retention, PF-D76 dependentSkips, retainedIndexes, and formerly.providers checks when skew or unknown fields are present. (3) Eliminate secondary happy-path json.Marshal/json.Unmarshal helpers in normalizeGroupedLaunches (internal/packdecl/toml.go:476-482), normalizeProvider/decodeStrictValue (internal/packdecl/toml.go:1374,1419,1500-1534 and DecodeProviderTable), and takeManagedMCPMetadata (internal/packdecl/mcpsigninbundle.go:71-120) by decoding directly from the parsed map/value representation with identical validation and error/skip messages. (4) Pin with unit tests covering strict/use/tolerant parity, unknown-field skip/restrictingKind/dependentSkips/retainedIndexes/formerly.providers parity, legacy pack.json JSON5 parity, and exact error/skip diagnostics with line:column formatting, plus Go Benchmark* coverage and a deterministic testing.AllocsPerRun regression test (no wall-clock timing bounds).
Leaves to lazy-index: Deferring eager full configdoc.Index construction (indexTOML, walkTOMLValue, pathKey, tomlComments) and implementing the lightweight structural TOML position pass for happy-path ManifestLocation and declaration-order sorting.

Captured criteria:
c5: packdecl.decodeTOML (DecodeTOML, DecodeTOMLForUse, DecodeTOMLTolerant) eliminates redundant cleanJSON5 and JSON marshal/unmarshal round-trips on the happy path, including secondary marshal/unmarshal helpers in normalizeGroupedLaunches, normalizeProvider/decodeStrictValue, and takeManagedMCPMetadata.
c6: Happy-path DecodeTOMLForUse and DecodeTOMLTolerant (and shared skew.go paths) avoid per-key and per-contribution unknownFields JSON marshal/unmarshal re-parsing when no unknown fields are present, while preserving exact unknown-field skip notes (PF-D68), restrictingKind retention (PF-D69), dependentSkips (PF-D76), retainedIndexes, and formerly.providers validation when unknown fields or skew occur.
c7: Exact strict/use/tolerant error and skip messages, line:column diagnostics, happy-path ManifestLocation metadata, legacy pack.json JSON5 decoders (Decode, DecodeForUse, DecodeTolerant), and tomlencode.go contracts remain unchanged.
c8: Unit tests, Go Benchmark* functions, and a deterministic testing.AllocsPerRun regression test (with no wall-clock timing assertion) pass under go test -short ./internal/packdecl ./internal/packload ./internal/config.
````

### item-request-60404ff095

**tillr go/whole-suite shim refuses fuzz-only go test invocations**

Assignment: **Later** · proposed rank `r-11240` · census ordinal 261.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
In a lane worker, `go test -short -run='^$' -fuzz='^FuzzX$' -fuzztime=2s ./internal/<pkg>` (the form scripts/run-fuzz.py uses, which runs no unit tests) is refused by tillr-shim (go/whole-suite) as 'an unnarrowed go test of N tests', for any package whose test count is over the shim's threshold. 22 of 29 targets were refused in run-item-design-design-tcb-fuzzing-a18-n1. The same command with -run '^FuzzX$' is accepted. The shim should treat -run='^$' with -fuzz as narrowed.

---
Reported outside work: item=item-design-design-tcb-fuzzing run=run-item-design-design-tcb-fuzzing-a18-n1

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-idea-91c876e177

**Audit and improve yolo-jail CLIs for Goldfish 0.2.0-dev (Level 3**

Assignment: **Later** · proposed rank `r-11250` · census ordinal 262.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured criteria:
c1: The words are in the tree at the idea's words path, byte for byte as saved.
c2: Every piece of work the words ask for is an item block that carries from this idea, written to the prose guide, with paths and criteria; or the design document says it is deliberately not done, and why.
c3: Anything only the owner can decide is an open question in a design document, with options and a leaning. Nothing the owner must decide is guessed.
````

### item-idea-7b0e301d0e

**perf(packsrc,cli/run): skip or background launch.refresh_configured_packs git**

Assignment: **Later** · proposed rank `r-11260` · census ordinal 263.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured criteria:
c1: The words are in the tree at the idea's words path, byte for byte as saved.
c2: Every piece of work the words ask for is an item block that carries from this idea, written to the prose guide, with paths and criteria; or the design document says it is deliberately not done, and why.
c3: Anything only the owner can decide is an open question in a design document, with options and a leaning. Nothing the owner must decide is guessed.
````

### item-idea-f9df36d830

**perf(cli): parallelize preparation.copy_install across extensions or skip**

Assignment: **Later** · proposed rank `r-11270` · census ordinal 264.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured criteria:
c1: The words are in the tree at the idea's words path, byte for byte as saved.
c2: Every piece of work the words ask for is an item block that carries from this idea, written to the prose guide, with paths and criteria; or the design document says it is deliberately not done, and why.
c3: Anything only the owner can decide is an open question in a design document, with options and a leaning. Nothing the owner must decide is guessed.
````

### item-request-0e7df17003

**YOLO-JAIL-50 perf(run): deliver last-good fork/extension build on launch and background rebuilds + throttle upstream checks**

Assignment: **Later** · proposed rank `r-11280` · census ordinal 266.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Address Flapboard ticket YOLO-JAIL-50-fork-builds-block-launch (perf, reported by project:yolo-mac/agent):

When an upstream moves, `launch.fork_builds` blocks launch for 90–196s; even when nothing moved, each launch spends ~4.4s in 6 parallel `preparation.check` network round trips (plus up to 4.5s in `launch.refresh_configured_packs`, already tracked in `item-idea-7b0e301d0e`).

Requirements:
1. When a newer upstream requires a fork/extension rebuild and a last-good build already exists, deliver the last-good build immediately and run the rebuild in the background (with a loud, non-suppressible disclosure banner), delivering the new build on the next launch.
2. Throttle upstream `preparation.check` network probes (e.g. TTL per source or background refresh) instead of blocking every launch on network round trips.
3. Coordinate with `item-idea-7b0e301d0e` for `launch.refresh_configured_packs` throttling/backgrounding.
4. Add targeted unit tests pinning last-good fallback + disclosure and check throttling.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-e516b5f498

**Split aws-broker read grant into separate S3 and Cost Explorer grants and improve approval text**

Assignment: **Later** · proposed rank `r-11290` · census ordinal 270.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Owner feedback (2026-12-12):
When asking a jail agent to request S3 read-only access (`requests.aws.read = true`), `yolo config apply` displays:
  + aws: read S3 objects/listings and sensitive Cost Explorer financial data under declared service roots; AWS requests may be billable

Cost Explorer should NOT come along when requesting S3 read-only access.
1. Split `packs/aws/loopholes/aws-broker/loophole.toml`'s coarse `read` grant into separate S3 read and Cost Explorer read grants (so requesting S3 read-only never asks for or mentions Cost Explorer).
2. Improve the approval text so it is clear, per-service, and (where roots are declared) root-aware instead of dumping every service `aws-broker` knows about.
3. Preserve/test `call_roots.aws` and `scoped-broker-policy` enforcement, and handle existing `requests.aws.read` cleanly (migration/refusal with clear next step per Happy Path Principle).

Captured criteria:
c5: Requesting S3 read-only access never requests or mentions Cost Explorer financial data in yolo config apply approval output
c6: Cost Explorer read access is requested and approved separately from S3 read access, with clear per-service and root-aware approval text
c7: Existing call_roots.aws / scoped-broker-policy enforcement and legacy requests.aws.read migration or refusal behavior are tested and documented
````

### item-request-3ea243e5f87

**perf(cli/run): eliminate heavy-load stalls in front_publish and shutdown.stop_loopholes**

Assignment: **Later** · proposed rank `r-11300` · census ordinal 271.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
Two fresh host traces under concurrent relaunch load exposed multi-second stalls in loophole front publish and teardown:
1. `54a5202578` (2026-12-10 00:54, `0.21.0+585.g89bffb0ae52b`): `launch.start_loopholes` took **15.09s**, with `launch.start_loophole.front_publish` (`internal/cli/run/loopholesruntime.go:2276`) taking **2.60s–4.36s** per broker (`openai-auth-broker` 4.36s, `copilot-auth-broker` 4.14s, `claude-oauth-broker` 3.64s, `git-broker` 3.16s, `aws-broker` 2.60s) and `wait_ready` taking **10.89s–12.47s** (`mcp-auth-broker`, `github-broker`).
2. `aaba4420e0` (2026-12-09 23:54, `0.21.0+577.g324ba1784935`): `session.keeper_teardown` took **41.83s**, with `shutdown.stop_loopholes` taking **24.62s** — including an **~11s gap** (`+3450.10s → +3461.08s`) before `shutdown.stop_front.*` (`internal/cli/run/loopholesruntime.go:991`) even started, followed by `stop_front.*` taking **6.06s–9.69s** each.

Investigate what blocks `front_publish`, what happens during the 11s pre-`stop_front` window inside `shutdown.stop_loopholes`, and why `stop_front.*` takes 6–10s under host contention. Fix the contention/blocking/serialization and add targeted regression tests.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-idea-fad8c9f05f

**Discover the openai-codex subscription model catalog dynamically from the**

Assignment: **Later** · proposed rank `r-11310` · census ordinal 276.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured criteria:
c1: The words are in the tree at the idea's words path, byte for byte as saved.
c2: Every piece of work the words ask for is an item block that carries from this idea, written to the prose guide, with paths and criteria; or the design document says it is deliberately not done, and why.
c3: Anything only the owner can decide is an open question in a design document, with options and a leaning. Nothing the owner must decide is guessed.
````

### item-request-5ecdab97cb

**go-affected gate overruns its declared budget**

Assignment: **Later** · proposed rank `r-11320` · census ordinal 294.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
scripts/go-affected-test.py ran 861-951 s against a 600 s budget_ms on two consecutive offers, so the verdict fails on cost even when tests pass. Also, internal/cli/run hit ENOSPC on tmpfs during the parallel run, and TestADarwinAutoCaptureRunsTheMacosUserCaptureAct depends on test order via YOLO_RUNTIME.

---
Reported outside work: item=item-part-b78d8d9cee5d7581569b2b859a0a10a0b3113b861814739bf4a185cd92a9234d run=run-item-part-b78d8d9cee5d7581569b2b859a0a1-e1b10307bd67ee94-a6-n1

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-28e3199e26

**go-affected budget (120s) cannot hold a Go-touching selection**

Assignment: **Later** · proposed rank `r-11330` · census ordinal 298.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
tools/gate/checks/go-affected.json sets budget_ms 120000, but changes to global files (go_packages.py) select all 230 packages and ran 785s in the offer gate. The verdict stands on overrun, so the budget or the selection cost needs a trunk owner decision. The selection bug that skipped Go changes under a symlinked checkout is fixed in this commit.

---
Reported outside work: item=defect-98e9cea36389 run=run-defect-98e9cea36389-a3-n1

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-fcdb36ad32

**Git shim refuses ls-remote in lane test runs, failing three pool tests on base**

Assignment: **Later** · proposed rank `r-11340` · census ordinal 300.

Retain the stored criteria and current blocker; completion was not proved by this read-only census. Schedule only the remaining implementation, verification, or source-reconciliation delta, not a rebuild inferred from the title.

````text
Captured request:
On base e8503f8f2, TestOneCtrlCEndsEveryExtensionsBuildInThePool, TestOneCtrlCEndsEveryPatchedForksWaitInALaunch and TestOneCtrlCInAPatchedForksBuildEndsTheTreeArmsWait fail because the tillr-shim refuses git ls-remote (core.hooksPath override) inside lane worker runs. Reproduced with this change stashed.

---
Reported outside work: item=item-part-b6d91219342abd94a58ac8295c64935fc71729f3680863e50362fc8e0f934f3a run=run-item-part-b6d91219342abd94a58ac8295c649-21e6fcd3a8196a34-a5-n1

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

## Landed or partial

13 records. Reconciliation only; retain residual criteria and obtain evidence before closure.

### item-part-a542e8a45f8e85cc1e3ec9f3f6aa44df18524663cdc413691ad180a23c793aa9

**Add lease-gated automatic retention for superseded host-floor/programs/ versions**

Assignment: **Close-or-Defer** · proposed rank `r-90200` · census ordinal 32.

Lease-gated host-floor retention implemented in 9103fa1fd/8e495fb55 and coordinator wiring in 859ca43a9, all main ancestors. Match criteria to inherited leases and legacy retention before closing; do not reimplement.

````text
Captured request:
Consumer Flapboard ticket: YOLO-JAIL-38-bound-host-store-cache-and-gc (priority: high, reporter: project:sysadmin/agent)

Host disk audit on matt-desktop (2026-12-10) found ~286+ GiB of unbounded growth under ~/.local/share/yolo-jail/ with no size cap or TTL pruning in yolo-store-gc:
- cache/ (234+ GiB): mangle-test (69G), staticcheck (64G), pants (37G), tillr (29G), pex (15G), mangle-tmp (8.8G), plus 100+ leaked ad-hoc temp dirs.
- captures/ (29 GiB): entries (24G), auto (3.9G), staging (981M) — no total size/age budget.
- host-floor/programs/ (14 GiB, 172 retained versions): e.g., 23 pi, 11 claude, 10 copilot, 7 each of 10 tillr* binaries.
- packs/trees/ (9.0 GiB): unpruned pack checkouts.

Requested action:
Add bounded LRU/TTL/keep-N retention policies in yolo-store-gc (and yolo prune) for cache/ (including sweeping stale ad-hoc top-level dirs), captures/, host-floor/programs/ (keep N recent versions), and packs/trees/.


Part host-floor: Add lease-gated automatic retention for superseded host-floor/programs/ versions

This part is responsible only for this share: Addresses F3/F7 for host-floor/programs/: naive unleased keep-N deletion violates internal/hostfloor/reconcile.go and docs/design/automatic-store-gc.md P1/P3 because running host agent sessions have no process-to-version liveness record. Implement lease-gated retention for superseded host-floor/programs/ versions following docs/design/jit-host-launches.md JHL-D3/JHL-D4 (per-version .lease flock acquired shared across exec by yolo host -- <cmd>, exclusive non-blocking flock check under the per-program retirement fence in PruneHostFloor and the host-floor family authority in yolo internal store-gc, retaining legacy pre-lease directories during automatic GC per P1 while allowing explicit yolo prune --apply to reap unreferenced legacy directories with a notice). Do not implement unleased keep-N automatic deletion.
Leaves to cache: Add bounded size/LRU retention over allowlisted cache/ subdirs and wire cache housekeeping into yolo internal store-gc.
Leaves to captures: Wire GC-D3 capture size/count/age policy into storeGCPass, capturesAuthority, and yolo prune.
Leaves to packs-trees: Add reference-gated retention and pruning for unreferenced git pack checkouts under packs/trees/.

Captured criteria:
c5: Newly materialized host-floor/programs/<bin>/<version>/ directories carry a .lease file locked shared (LOCK_SH, inherited across exec) by yolo host -- <cmd>, and superseded unleased versions are reclaimed under a non-blocking exclusive flock (LOCK_EX | LOCK_NB) and current-pointer recheck by yolo prune --apply and yolo internal store-gc.
c6: Actively leased versions and legacy pre-lease directories (during automatic GC) are never deleted (automatic-store-gc.md P1/P3); no unleased keep-N rule deletes potentially live host binaries.
c7: Unit tests verify live shared-lease retention, exited-process reclamation, current-pointer protection, and legacy pre-lease conservatism in automatic GC.
````

### item-part-e193f03ed2a635f7402029abe6feb7c2ffeb18fff48de1a2fcf1989f398725b6

**YOLO-JAIL-97 (3/4, part 2/4): Graduate sealed-build-cache design and plan to evergreen docs/reference/sealed-build-cache.md**

Assignment: **Close-or-Defer** · proposed rank `r-90240` · census ordinal 41.

Sealed-build-cache graduation landed in 8c6a86fa8 and docs/reference/sealed-build-cache.md exists. Reconcile the split graduation record against that reference.

````text
Captured request:
Part 3 of 4 for YOLO-JAIL-97-map-current-stage-to-evergreen (disjoint batch B of `stage: BUILT` design docs):
Audit and graduate/retire (following `doc-janitor` + `system-doc` skills; check code/reference absorption first before deleting, and repoint every inbound link):
- `docs/design/pack-brokers.md`
- `docs/design/provisioning-interrupt.md` + `provisioning-interrupt-plan.md`
- `docs/design/request-local-target.md` + `request-local-target-plan.md`
- `docs/design/scoped-broker-policy.md`
- `docs/design/sealed-build-cache.md` + `sealed-build-cache-plan.md`
- `docs/design/seatbelt-chromium-mach-rendezvous.md` + `seatbelt-chromium-mach-rendezvous-plan.md`
- `docs/design/shared-data-artifacts-plan.md`
Verify with `uvx vantage-check`.


Part sealed-build-cache: YOLO-JAIL-97 (3/4, part 2/4): Graduate sealed-build-cache design and plan to evergreen docs/reference/sealed-build-cache.md

This part is responsible only for this share: Design-seat authorization (carried from amend-item-request-1539a5fa5a-1): the build seat is explicitly authorized to graduate and delete docs/design/sealed-build-cache.md and docs/design/sealed-build-cache-plan.md and repoint inbound docs/ and Go code-comment references without altering any settled design decision or owner ruling. Reconcile docs/design/sealed-build-cache.md + docs/design/sealed-build-cache-plan.md against HEAD (Tasks t1–t3 and SBC-D1–SBC-D5 are built across internal/paths/paths.go, internal/cli/run/seal.go, run.go, assemble.go, assemble_parts.go, persistencemap.go, internal/prune/cachepurge.go, prunecmd.go, and internal/cli/stores/inventory.go, with follow-on macOS build-cache support in internal/macosuser/): write an evergreen system-doc at docs/reference/sealed-build-cache.md with status: accepted, stage: CURRENT, verified, verified_commit, covers:, present-tense behavior, component table, ## Current values, and ## Why it's this way preserving SBC-D1–SBC-D6 anchor IDs (zero unaccounted sections per doc-janitor). Delete both docs/design/sealed-build-cache.md and docs/design/sealed-build-cache-plan.md. Repoint all inbound references (docs/design/circleci-style-build-caches.md, docs/design/fork-build-dedup-and-git-churn.md, internal/paths/paths.go, internal/cli/run/assemble.go, internal/cli/run/seal.go), leaving verbatim docs/intake/item-idea-c9da6e3a03.txt untouched and not hand-editing generated scripts/completion-readers.json. Verify all touched Markdown files with `uvx vantage-check` (0 errors) and run `go test -short` on touched Go packages.
Leaves to pack-brokers: Graduating docs/design/pack-brokers.md into evergreen docs/reference/pack-brokers.md and repointing its inbound links and code-comment citations.
Leaves to provisioning-and-seatbelt: Graduating provisioning-interrupt (+ plan) and seatbelt-chromium-mach-rendezvous (+ plan) into evergreen docs/reference/ docs.
Leaves to retire-and-reclassify: Retiring request-local-target (+ plan) into docs/reference/config/editing.md and reclassifying scoped-broker-policy.md and shared-data-artifacts-plan.md as stage: DECIDED.

Captured criteria:
c5: docs/reference/sealed-build-cache.md is authored as an evergreen system-doc (status: accepted, stage: CURRENT, verified, verified_commit, covers:, present-tense prose matching HEAD with no stale 'Nothing built' text, component table, ## Current values, and ## Why it's this way preserving SBC-D1–SBC-D6 anchors) absorbing every section of docs/design/sealed-build-cache.md.
c6: docs/design/sealed-build-cache.md and docs/design/sealed-build-cache-plan.md are deleted, all inbound docs/ links and Go code-comment citations (circleci-style-build-caches.md, fork-build-dedup-and-git-churn.md, internal/paths/paths.go, internal/cli/run/assemble.go, internal/cli/run/seal.go) are repointed to docs/reference/sealed-build-cache.md, the stale docs/design/sealed-build-cache.md entry in scripts/completion-readers.json is removed/updated per prior graduations (e.g. d7066a180), and verbatim docs/intake/item-idea-c9da6e3a03.txt is left untouched.
c7: uvx vantage-check passes with 0 errors on all touched Markdown files, narrowed per-package `go test -short -run` checks pass on the touched Go packages (confirming zero sealed-build-cache citation errors in TestEveryDocCitationFromGoResolves and green seal/assemble tests in ./internal/cli/run), and the commit is handed to the landing gate (without emitting an invalid OBSTACLE: trunk naming go-affected if TestEveryDocCitationFromGoResolves fails solely on the unrelated pre-existing trunk entry scripts/completion-readers.json:11361 for docs/design/pack-brokers.md).
````

### item-parallel-build-progress-ui-t3

**End-to-end TTY/non-TTY/NO_COLOR/SIGINT pool verification and CI gate**

Assignment: **Close-or-Defer** · proposed rank `r-90340` · census ordinal 74.

TTY/non-TTY/NO_COLOR/SIGINT panel verification substantially overlaps 14ff10dbf. Reconcile exact SIGINT gate evidence; if not covered, preserve only that verification delta, not UI rebuild.

[Owning source](../design/parallel-build-progress-ui-plan.md#task-t3-end-to-end-ttynon-ttyno_colorsigint-pool-verification-and-ci-gate).

### item-build-storegc-bounded-families-wiring

**Route bounded store reclaimers through prune and store-GC**

Assignment: **Close-or-Defer** · proposed rank `r-90560` · census ordinal 122.

Unified coordinator and families landed in 859ca43a9. storeGCPass = run.RunStoreGCPass, family authorities and FlakeBundleKeep=3 are present. Static landing evidence; do not replay the old missing-prerequisite diagnosis.

[Owning source](../reference/bounded-pack-and-snapshot-gc/coordinator-and-triggers.md#unified-store-gc-coordinator-bgc-d7).

### item-seatbelt-podman-workloads-pmw2

**Implement `paths.LocksDir()` and the zero-mount `yolo-workloads` VM lifecycle & TCB gate**

Assignment: **Close-or-Defer** · proposed rank `r-90670` · census ordinal 142.

Code landed in cfbdd0534 (main ancestor): LocksDir, zero-mount VM lifecycle, read-only status and tests. Reconcile preserved-work-missing against main; no need to recreate the lost candidate. Native combined PMW acceptance still belongs to pmw3/pmw4.

[Owning source](../design/seatbelt-podman-workloads-plan.md#task-pmw2-implement-pathslocksdir-and-the-zero-mount-yolo-workloads-vm-lifecycle--tcb-gate).

### item-fork-check-concurrency-t2

**Decouple single-mirror fetches from cross-mirror read locks in `findCandidates` / `resolvePatchBranch`**

Assignment: **Close-or-Defer** · proposed rank `r-90690` · census ordinal 151.

Core fetch decoupling/coalescing landed in 4f23853a3/18903f15d; source design explicitly marked built in 3846258a0. Item is currently live: do not interrupt it; let its judge reconcile remaining criteria, then close or retain only its delta.

[Owning source](../design/fork-check-concurrency-plan.md#task-t2-decouple-single-mirror-fetches-from-cross-mirror-read-locks-in-findcandidates--resolvepatchbranch).

### item-part-71768f5dbd56d5ca39d507bd6c967ae855900eb2b8e67c7baf1c8f291d30d289

**YOLO-JAIL-55 Mac: use APFS clone-or-copy when staging captures and pack trees**

Assignment: **Close-or-Defer** · proposed rank `r-90710` · census ordinal 166.

Pack-tree clone staging already existed; capture clone fix landed in 6d103de87. stageclone_test.go pins StageCaptureCommands and StagePackCommands. Keep a native Mac witness if its acceptance remains unproved; do not duplicate staging.

````text
Captured request:
Flapboard YOLO-JAIL-55 (from @yolo-mac on hs-mbp, yolo 0.21.0+654):

1. Staged captures (/Users/Shared/yolo-staged/captures, 1.1 GiB) mirror ~/.local/share/yolo-jail/captures (3.9 GiB) as full byte copies rather than APFS clones (different physical offsets via F_LOG2PHYS_EXT on the same Data volume). Use clonefile (or cp -c with copy fallback) when staging captures and macos_user.stage.pack_tree (parallel to YOLO-JAIL-48 for home-overlay).
2. packs/trees has no reclaimer (55 commit-keyed trees, 3.0 GiB, +41.7 MiB/day; yolo stores shows reclaimer "none"). Add a liveness-gated reclaimer in yolo prune --apply that retains trees referenced by any selected pack's current/previous refs plus any held by a running launch, and reaps older unreferenced commit trees.
3. Also note host-trees/ (91 MiB, untracked host-session liveness) for bounded retention if safe.

Add regression tests covering clone-or-copy staging and packs/trees pruning (keeping current/previous/live trees, reaping old unreferenced ones).


Part macos-clone-staging: [YOLO-JAIL-55] Mac: use APFS clone-or-copy when staging captures and pack trees

This part is responsible only for this share: Use APFS clonefile (or cp -c with automatic fallback to plain copy when cloning is unsupported or cross-volume) when staging install captures (StageCaptureCommands / stageCaptureScript into /Users/Shared/yolo-staged/captures) and guest pack trees (StagePackCommands / macos_user.stage.pack_tree into /Users/Shared/yolo-staged/packs/<cname>.<treeID>). Preserve host ownership, read-only tree sealing, set-id bit clearing on captures, exclusive mkdir reservation on pack trees, atomic staging-to-entries rename on captures, and the no-ACL-carried invariant so no shared-group _yolojail ACE from a capture entry survives onto the staged copy. Add regression tests covering both clone and copy-fallback staging for captures and pack trees. Leave host-trees/ untouched (PruneHostTrees already exists in internal/prune/hosttrees.go and lease-gated bounded retention is designed under JHL-D4 in docs/design/jit-host-launches.md).
Leaves to packs-trees-reclaimer: Adding a liveness-gated reclaimer for packs/trees in yolo prune --apply, updating yolo stores inventory for packs, and adding regression tests for packs/trees pruning.

Captured criteria:
c5: StageCaptureCommands (stageCaptureScript) and StagePackCommands use APFS clonefile (or cp -c) with automatic fallback to plain copy when cloning is unavailable or fails, while preserving host ownership, read-only sealing, set-id clearing, atomic/exclusive destination handling, and the no-ACL-carried invariant on staged captures.
c6: Regression tests cover clone-or-copy staging (including fallback to copy) for both capture staging and pack-tree staging.
````

### item-request-2a4a50a4ef

**YOLO-JAIL-46 Portable mounted-file paths in env.set across containers (/ctx) and Seatbelt ($YOLO_CONTEXT_DIR)**

Assignment: **Close-or-Defer** · proposed rank `r-90910` · census ordinal 265.

Portable YOLO_CONTEXT_DIR expansion landed in 6468e51e7, main ancestor. Reconcile ticket acceptance rather than build a second implementation.

````text
Captured request:
Address Flapboard ticket YOLO-JAIL-46-env-cannot-name-ctx-path-on-seatbelt:

A shared config setting `FLAPBOARD_TOKEN_FILE = "/ctx/flapboard-token"` beside a `mounts` entry `at = "/ctx/flapboard-token"` works in containers, but fails on `seatbelt-self` where `/ctx` does not exist and mounts are delivered under `$YOLO_CONTEXT_DIR` (`/Users/Shared/yolo-staged/ctx/<cname>`). Spelling `"$YOLO_CONTEXT_DIR/flapboard-token"` in `[env.set]` reaches the agent literally, unexpanded.

Requirements:
1. Evaluate and settle the clean portable mechanism (e.g. expanding `$YOLO_CONTEXT_DIR` in `[env.set]` values, or a mount option exporting the delivered path as a named env var) and add a `yolo config check` warning when an `[env.set]` value names `/ctx/...` on a Seatbelt setup without portable delivery.
2. Add targeted unit tests covering both container and Seatbelt rendering and `yolo config check` warning behavior.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-bounded-pack-and-snapshot-gc-t3

**Wire bounded store reclaimers into `yolo prune`, housekeeping, and `cli.storeGCPass`**

Assignment: **Close-or-Defer** · proposed rank `r-90930` · census ordinal 268.

Duplicate companion of item-build-storegc-bounded-families-wiring (#122): same BGC-D5/D7 criteria and same shipped 859ca43a9 implementation. Deduplicate this definition-sync-failed record into #122, then reconcile closure once.

[Owning source](../reference/bounded-pack-and-snapshot-gc/coordinator-and-triggers.md).

### item-request-38b66949ca

**Land lease-gated host-floor/host-trees GC and PruneStaleAgentSubdirsGuarded first**

Assignment: **Close-or-Defer** · proposed rank `r-90940` · census ordinal 269.

Missing-prerequisite follow-up is obsolete: PruneHostFloorLeased, PruneHostTreesLeased and PruneStaleAgentSubdirsGuarded exist (8e495fb55); coordinator caller is present (859ca43a9). The retired design and companion plan paths quoted in the historical excerpt below have graduated into [Bounded store garbage collection](../reference/bounded-pack-and-snapshot-gc/README.md) ([host snapshots and active agent staging](../reference/bounded-pack-and-snapshot-gc/host-snapshots-and-staging.md#host-snapshot-leases-host-floorprograms-and-host-trees)).

````text
Captured request:
This item wires the BGC-D2/BGC-D3 reclaimers into housekeeping, the store-GC coordinator and its call-site tests. Those reclaimers are not in the tree at base 8b86299c6. `PruneStaleAgentSubdirsGuarded`, `HostSnapshotKeep`, the per-version `.lease` files for host-floor and host-trees, and the lease-gated automatic host-floor/host-trees functions all return no hits in `internal/`. `internal/prune/agentstaging.go` has only `PruneOrphanAgentStaging*`. `hostfloor.go` and `hosttrees.go` have only the manual `PruneHostFloor*` and `PruneHostTrees`. They belong to the host-snapshots-and-agents-gc item, which has not landed. Criteria c2, c3 and c4 name them, so they cannot be wired or tested without inventing them here. That item should land before this one is retried. The other reclaimers it needs already exist: `PrunePackTrees`, `PruneSkillImports`, `PruneHostArchiveBuckets` and `PurgeSealedBuildCache`. Only the c1 flake-bundle keep-3 work is independent of the missing code, and it has not been started.

---
Reported outside work: item=item-build-storegc-bounded-families-wiring run=run-item-build-storegc-bounded-families-wiring-a1-n2

Captured criteria:
c5: Implement BGC-D2 per docs/design/bounded-pack-and-snapshot-gc.md (§3.2) and Task t2 of docs/design/bounded-pack-and-snapshot-gc-plan.md: create per-version .lease files in newly materialized host-floor/programs/<bin>/<version>/ and host-trees/<slug>/<version>/ directories, hold inherited shared flock descriptors (LOCK_SH, non-O_CLOEXEC) across yolo host -- <cmd> execution, and add lease-gated automatic reclaim functions (PruneHostFloorLeased, PruneHostTreesLeased) keeping the active version, any EWOULDBLOCK-leased version, and 2 prior revisions (HostSnapshotKeep = 3) while retaining legacy pre-lease directories in automatic mode (P1) and preserving explicit yolo prune --apply legacy cleanup.
c6: Implement BGC-D3 per docs/design/bounded-pack-and-snapshot-gc.md (§3.3) and Task t2 of docs/design/bounded-pack-and-snapshot-gc-plan.md: add prune.PruneStaleAgentSubdirsGuarded in internal/prune/agentstaging.go sweeping stale pack-trees/<old>, home/<old>, and .discard/<old> inside active <AgentsDir>/<cname>/ directories past a 1-hour grace floor under prune.Guard, preserving .live, live container mount sources, and failing closed when runtime or session liveness is unknown (P1).
c7: Wire PruneStaleAgentSubdirsGuarded into yolo prune (internal/prune/prunecmd.go), update stateReclaimers["host-floor"] and stateReclaimers["host-trees"] in internal/cli/stores/inventory.go, and add unit tests pinning inherited-lease protection (EWOULDBLOCK), keep-3 rollback retention, legacy pre-lease retention in automatic mode, unreadable manifest/record fail-closed decline, intra-<cname> .live/mounted/grace protection, and TestEveryNamedReclaimerExists.
````

### item-part-0163dd67ed484ed14e3b4985f654bee581b9018512dae8236067f537dea16bbd

**Auto-clear provably stale git lock files under the mirror lock and retry fetch once**

Assignment: **Close-or-Defer** · proposed rank `r-90950` · census ordinal 272.

Stale mirror-lock cleanup and partial-checkout recovery landed in 5b5a8ebdd. Check this split part against its original words, then close as already implemented.

````text
Captured request:
When git fetch against a shared pack mirror (~/.local/share/yolo-jail/packs/mirrors/<repo>/) fails due to a leftover HEAD.lock or refs/heads/*.lock file (e.g. after an unclean reboot), yolo currently reports "Nothing to do until the network is back; yolo pack update checks on demand." Detect local git lock-file failures separately from network errors: under the mirror lock, auto-clear provably stale lock files and retry once, or at minimum emit a Happy Path message naming the exact lock file path(s) and cleanup command.


Part auto-clear-retry: Auto-clear provably stale git lock files under the mirror lock and retry fetch once

This part is responsible only for this share: Under the exclusive mirror lock (Store.lockMirror around fetchMirror in internal/packsrc/store.go), when git fetch fails with the local git lock-file failure detected by detect-and-message, verify that each reported .lock file is confined inside the mirror directory and provably stale (a regular, non-symlink .lock file under the mirror while this process holds the exclusive mirror lock), remove the stale lock file(s), and retry git fetch once. If clearing is unsafe or fails, or if the single retry still fails on a lock file, return the lock-file failure so callers emit detect-and-message's Happy Path message. Add unit tests covering auto-clear and single retry for leftover HEAD.lock and refs/heads/*.lock, refusal to unlink symlinks or paths outside the mirror, and fallback to the Happy Path message when clearing or retry fails.
Leaves to detect-and-message: Detecting local git lock-file fetch failures separately from network errors and formatting the Happy Path warning/error message naming the exact lock file path(s) and cleanup command.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-ea0987fea7

**Auto-recover or give Happy Path for stale git .lock files in shared pack mirrors**

Assignment: **Close-or-Defer** · proposed rank `r-90960` · census ordinal 273.

Parent stale-git-lock request overlaps landed 5b5a8ebdd and split #169/#272. Keep only an actual remaining diagnostic delta under #169, not a second recovery implementation.

````text
Captured request:
When git fetch against a shared pack mirror (~/.local/share/yolo-jail/packs/mirrors/<repo>/) fails due to a leftover HEAD.lock or refs/heads/*.lock file (e.g. after an unclean reboot), yolo currently reports "Nothing to do until the network is back; yolo pack update checks on demand." Detect local git lock-file failures separately from network errors: under the mirror lock, auto-clear provably stale lock files and retry once, or at minimum emit a Happy Path message naming the exact lock file path(s) and cleanup command.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-parallel-build-progress-ui-t2

**Wire `buildPool` and `buildReport` to `progress.Panel` with short reasons and boot boilerplate filtering**

Assignment: **Close-or-Defer** · proposed rank `r-90970` · census ordinal 275.

Panel buildPool/buildReport implementation is on main in 7373964c1; acceptance coverage in 14ff10dbf. Reconcile current criteria with those commits before closing.

[Owning source](../design/parallel-build-progress-ui-plan.md#task-t2-wire-buildpool-and-buildreport-to-progresspanel-with-short-reasons-and-boot-boilerplate-filtering).

## Duplicates and umbrellas

36 records. Reconciliation only; retain residual criteria and obtain evidence before closure.

### item-request-1539a5fa5a

**YOLO-JAIL-97 (3/4): Graduate/retire stage: BUILT design docs (batch B: pack-brokers..shared-data-artifacts-plan)**

Assignment: **Close-or-Defer** · proposed rank `r-90250` · census ordinal 42.

Parent graduation batch; split #41 and remaining source-doc graduations own the work. Close only after preserving their remaining actions.

````text
Captured request:
Part 3 of 4 for YOLO-JAIL-97-map-current-stage-to-evergreen (disjoint batch B of `stage: BUILT` design docs):
Audit and graduate/retire (following `doc-janitor` + `system-doc` skills; check code/reference absorption first before deleting, and repoint every inbound link):
- `docs/design/pack-brokers.md`
- `docs/design/provisioning-interrupt.md` + `provisioning-interrupt-plan.md`
- `docs/design/request-local-target.md` + `request-local-target-plan.md`
- `docs/design/scoped-broker-policy.md`
- `docs/design/sealed-build-cache.md` + `sealed-build-cache-plan.md`
- `docs/design/seatbelt-chromium-mach-rendezvous.md` + `seatbelt-chromium-mach-rendezvous-plan.md`
- `docs/design/shared-data-artifacts-plan.md`
Verify with `uvx vantage-check`.

Captured criteria:
c5: Each of the 11 listed docs/design/ files is reconciled against HEAD: fully built designs (including UNMEASURED code-built designs carrying an UNMEASURED: status note) are graduated into a new or existing docs/reference/ doc with section-by-section absorption verified and deleted along with any paired listed plan, with all inbound docs/ links and code-comment path citations repointed (leaving verbatim docs/intake/*.txt archives untouched); partially built or unbuilt designs/plans whose companion plan or parent design still has unbuilt work are kept in docs/design/ with stage: DECIDED and an honest prose Status line (no design decisions or owner rulings altered).
c6: uvx vantage-check passes with 0 errors across all touched/linked docs.
````

### item-graduate-design-scoped-broker-policy

**Graduate Scoped broker policy: one allow / ask / deny contract, with resource scopes, for every operation broker**

Assignment: **Close-or-Defer** · proposed rank `r-90310` · census ordinal 58.

Umbrella graduation for scoped broker policy; no second implementation. Verify evergreen reference and retire the wrapper if complete.

[Owning source](../reference/scoped-broker-policy/README.md).

### item-graduate-design-confinement-mode-strategies

**Graduate Confinement mode strategies : explicit boundaries and posture-change control**

Assignment: **Close-or-Defer** · proposed rank `r-90320` · census ordinal 59.

Overlaps the explicitly scoped confinement graduation #45. Keep #45 as canonical; do not run two writers over the same source.

[Owning source](../reference/confinement-mode-strategies.md).

### item-graduate-design-toml-scoped-pack-imports

**Graduate Direct user-level scoped pack imports in TOML**

Assignment: **Close-or-Defer** · proposed rank `r-90330` · census ordinal 60.

Scoped TOML imports graduation wrapper. Verify existing reference/plan state; no new runtime build unless a concrete delta is found.

[Owning source](../reference/toml-scoped-pack-imports/README.md).

### item-design-design-approval-experience-readme

**Make approvals understandable and broad without creating a second authority**

Assignment: **Close-or-Defer** · proposed rank `r-90450` · census ordinal 85.

Approval umbrella. Backend/UI/external acceptance owned by browser-trust-boundary #233-236 and read-only witnesses #231-232; reconcile #86-90 rather than implementing twice.

[Owning source](../design/approval-experience/README.md).

### item-approval-experience-readme-3

**Browser mutation UI and exit-code / state rendering**

Assignment: **Close-or-Defer** · proposed rank `r-90460` · census ordinal 86.

Same browser mutation UI deliverable as #234; canonical browser-trust-boundary item owns implementation.

[Owning source](../design/approval-experience/README-plan.md#task-3-browser-mutation-ui-and-exit-code--state-rendering).

### item-approval-experience-readme-4

**Automated headless browser check for mutation (`T16`)**

Assignment: **Close-or-Defer** · proposed rank `r-90470` · census ordinal 87.

Same browser mutation test gate as #234; retain T16 criteria there.

[Owning source](../design/approval-experience/README-plan.md#task-4-automated-headless-browser-check-for-mutation-t16).

### item-approval-experience-readme-5

**Real-host, rootless-jail verification for mutation (`T21`)**

Assignment: **Close-or-Defer** · proposed rank `r-90480` · census ordinal 88.

Same real-host/rootless mutation gate as #235; transfer T21 evidence there.

[Owning source](../design/approval-experience/README-plan.md#task-5-real-host-rootless-jail-verification-for-mutation-t21).

### item-approval-experience-readme-6

**Reconcile umbrella and browser siblings against HEAD**

Assignment: **Close-or-Defer** · proposed rank `r-90490` · census ordinal 89.

Duplicate umbrella reconciliation text, same title as #90. One final reconciliation only after canonical chain completes.

[Owning source](../design/approval-experience/README-plan.md#task-6-reconcile-umbrella-and-browser-siblings-against-head).

### item-approval-experience-readme-7

**Reconcile umbrella and browser siblings against HEAD**

Assignment: **Close-or-Defer** · proposed rank `r-90500` · census ordinal 90.

Duplicate of #89, same umbrella reconciliation title; merge any distinct evidence then close one.

[Owning source](../design/approval-experience/README-plan.md#task-6-reconcile-umbrella-and-browser-siblings-against-head).

### item-design-design-macos-user-model

**macos-user's model: a second account, or a sandbox that starts from nothing**

Assignment: **Close-or-Defer** · proposed rank `r-90530` · census ordinal 112.

macos-user umbrella retained as tracking/reference reconciliation only. Concrete native fixes and witness packets remain separately visible.

[Owning source](../design/macos-user-model.md).

### item-design-design-dependency-update-lifecycle

**Dependency update lifecycle, startup budgets, and caching**

Assignment: **Close-or-Defer** · proposed rank `r-90550` · census ordinal 117.

Dependency lifecycle umbrella, not an additional implementation of its child startup/cache slices. Matrix/docs residual remains in roadmap R010.

[Owning source](../design/dependency-update-lifecycle.md).

### item-design-design-shared-data-artifacts

**Shared data artifacts: declarative cross-workspace data caches and catalogs**

Assignment: **Close-or-Defer** · proposed rank `r-90580` · census ordinal 124.

Shared-artifacts umbrella; unfinished closure deltas are real in #125-127. Never close those as already shipped merely because the core library exists.

[Owning source](../design/shared-data-artifacts.md).

### item-design-design-boundary-broker

**Reads run, writes ring the doorbell: GitHub access across the jail boundary, one resource at a time**

Assignment: **Close-or-Defer** · proposed rank `r-90620` · census ordinal 134.

Boundary-broker umbrella. #61 and roadmap R023/R127 retain outstanding real-host acceptance.

[Owning source](../design/boundary-broker.md).

### item-design-design-wire-bridge-gateway

**The wire bridge as the jail's model gateway: signing, routing by model and by agent, failover, and allowlists**

Assignment: **Close-or-Defer** · proposed rank `r-90630` · census ordinal 136.

Gateway umbrella; preserve actual live-provider, model and failover residual in roadmap R026/R128/R129 instead of duplicate umbrella build.

[Owning source](../design/wire-bridge-gateway.md).

### item-design-design-model-lists-and-pickers

**Which model ids yolo ships, how an org shapes the list, and what each picker shows**

Assignment: **Close-or-Defer** · proposed rank `r-90640` · census ordinal 137.

Model-list umbrella; preserve picker witnesses and dynamic discovery #276. Reconcile rather than duplicate shipped selector plumbing.

[Owning source](../design/model-lists-and-pickers.md).

### item-design-design-seatbelt-podman-workloads

**macOS Seatbelt Podman Workloads (`yolo-workloads` machine)**

Assignment: **Close-or-Defer** · proposed rank `r-90660` · census ordinal 141.

PMW umbrella; pmw1 and pmw2 are on main, only pmw3/pmw4 implement remaining delivery. Update source on final acceptance, not another implementation.

[Owning source](../design/seatbelt-podman-workloads.md).

### item-design-design-background-cpu-priority

**Yielding the CPU: default-on idle CPU priority for Linux Podman jails**

Assignment: **Close-or-Defer** · proposed rank `r-90680` · census ordinal 145.

Background CPU-priority umbrella; #146-150 retain concrete remaining work. Existing default-on code does not prove mapped-resource and disclosure criteria.

[Owning source](../design/background-cpu-priority.md).

### item-design-design-baked-editor-preference

**yolo has an editor, and it should not : neovim is baked into every jail on every backend**

Assignment: **Close-or-Defer** · proposed rank `r-90700` · census ordinal 154.

Baked-editor umbrella; remove-Visual work is in a live candidate #155, docs in #156. Do not close those by inference from earlier partial removal.

[Owning source](../design/baked-editor-preference.md).

### item-part-934f38349e9431a1d2b153fc58fd88f7efea50ab9750d8bb943e14e88452874d

**YOLO-JAIL-55 Add liveness-gated packs/trees reclaimer to yolo prune**

Assignment: **Close-or-Defer** · proposed rank `r-90720` · census ordinal 167.

Overlaps canonical packs/trees retention #31. Preserve its current/previous/live-tree, unknown-liveness, dry-run/apply and stores-inventory criteria on #31; close the duplicate only after this union is recorded. Do not count one reclaimer as two product deliverables.

````text
Captured request:
Flapboard YOLO-JAIL-55 (from @yolo-mac on hs-mbp, yolo 0.21.0+654):

1. Staged captures (/Users/Shared/yolo-staged/captures, 1.1 GiB) mirror ~/.local/share/yolo-jail/captures (3.9 GiB) as full byte copies rather than APFS clones (different physical offsets via F_LOG2PHYS_EXT on the same Data volume). Use clonefile (or cp -c with copy fallback) when staging captures and macos_user.stage.pack_tree (parallel to YOLO-JAIL-48 for home-overlay).
2. packs/trees has no reclaimer (55 commit-keyed trees, 3.0 GiB, +41.7 MiB/day; yolo stores shows reclaimer "none"). Add a liveness-gated reclaimer in yolo prune --apply that retains trees referenced by any selected pack's current/previous refs plus any held by a running launch, and reaps older unreferenced commit trees.
3. Also note host-trees/ (91 MiB, untracked host-session liveness) for bounded retention if safe.

Add regression tests covering clone-or-copy staging and packs/trees pruning (keeping current/previous/live trees, reaping old unreferenced ones).


Part packs-trees-reclaimer: [YOLO-JAIL-55] Add liveness-gated packs/trees reclaimer to yolo prune

This part is responsible only for this share: Add a liveness-gated reclaimer pass in internal/prune wired into yolo prune / yolo prune --apply for commit-keyed directories under ~/.local/share/yolo-jail/packs/trees/ (paths.PacksDir()/trees). Retain every tree referenced by current pack/fork/skill lockfiles (packs.lock.json, forks.lock.json, skills.lock.json) and check records (checks/), retain any previous commit tree per pack where recorded or needed for rollback, and retain any tree held or referenced by a running launch; fail closed (decline to reap) whenever runtime or launch liveness cannot be determined, per the standing reaper invariant. Report reclaimable bytes on dry-run and remove older unreferenced commit trees only under --apply. Update internal/cli/stores/inventory.go (stateReclaimers) so yolo stores reports the new reclaimer instead of none. Add regression tests covering current/previous/live retention, unknown-liveness decline, dry-run vs --apply, and reaping older unreferenced commit trees. Leave host-trees/ untouched (PruneHostTrees already exists in internal/prune/hosttrees.go and lease-gated bounded retention is designed under JHL-D4 in docs/design/jit-host-launches.md).
Leaves to macos-clone-staging: Using APFS clonefile (or cp -c with copy fallback) when staging captures and macos_user.stage.pack_tree, and adding regression tests for clone-or-copy staging.

Captured criteria:
c5: yolo prune reports reclaimable unreferenced commit trees under packs/trees/ on dry-run and removes them under --apply while retaining trees referenced by current/previous pack refs (packs.lock.json, forks.lock.json, skills.lock.json, checks/) and any tree held by a running launch, failing closed when liveness cannot be determined.
c6: yolo stores reports the packs/trees reclaimer in stateReclaimers instead of none.
c7: Regression tests cover packs/trees pruning (keeping current, previous, and live trees, declining on unknown liveness, dry-run vs --apply, and reaping older unreferenced commit trees).
````

### item-design-design-anti-slop-and-test-overhaul

**Anti-slop and test overhaul : v0.23, v0.25, and v0.26**

Assignment: **Close-or-Defer** · proposed rank `r-90730` · census ordinal 181.

Anti-slop umbrella; #182/#183 own onboarding/cold-reader closure. Earlier prose/test overhaul is already on main.

[Owning source](../design/anti-slop-and-test-overhaul.md).

### item-design-design-pi-host-openai-auth

**Why host Pi cannot select OpenAI Codex : and how to seed its auth**

Assignment: **Close-or-Defer** · proposed rank `r-90750` · census ordinal 194.

Host Pi auth umbrella overlaps concrete verification #195 and landed auth implementation. Keep remaining live-login acceptance as external witness.

[Owning source](../design/pi-host-openai-auth.md).

### item-design-design-host-floor-update-cadence

**The host floor checks for updates once per host start, not once an hour**

Assignment: **Close-or-Defer** · proposed rank `r-90790` · census ordinal 200.

Host-floor cadence umbrella; concrete #201-203 own remaining behavior.

[Owning source](../reference/host-floor-update-cadence.md).

### item-design-design-startup-message-gallery

**A storybook for startup messages: see each line, where it comes from, and how it reads**

Assignment: **Close-or-Defer** · proposed rank `r-90800` · census ordinal 204.

Startup-gallery umbrella; concrete #205-214 own implementation. No second gallery build.

[Owning source](../design/startup-message-gallery.md).

### item-startup-message-gallery-smg2

**Build static HTML generator, source/wording index, baseline Git reader, and `just dev-messages`**

Assignment: **Close-or-Defer** · proposed rank `r-90810` · census ordinal 209.

Gallery generator parent was split into #205-208. Keep the split children and reconcile parent after their acceptance.

[Owning source](../design/startup-message-gallery-plan.md#task-smg2-build-static-html-generator-sourcewording-index-baseline-git-reader-and-just-dev-messages).

### item-design-design-approval-experience-browser-trust-boundary

**Who may talk to the approval queue: a terminal-delivered secret, never an ambient one**

Assignment: **Close-or-Defer** · proposed rank `r-90830` · census ordinal 230.

Browser-boundary umbrella; #231-236 own exact read-only and mutation gates.

[Owning source](../design/approval-experience/browser-trust-boundary.md).

### item-request-dc3992fa54

**Implement default-on idle CPU priority (yolo-jails.slice) per decided docs/design/background-cpu-priority.md**

Assignment: **Close-or-Defer** · proposed rank `r-90860` · census ordinal 250.

Default-on CPU-priority request overlaps #146-150 and mapped-disclosure delta #249. Preserve those explicit deltas.

````text
Captured request:
`docs/design/background-cpu-priority.md` is now `DECIDED` (`OQ-BCP1` ruled 2026-12-08: Option A — owner-managed `<stem>.slice` governs mapped `resource_groups` launches; `yolo-jails.slice` applies to unmapped launches only, with launch disclosure on how to set `CPUWeight=idle` on `<stem>.slice`).

Implement default-on background CPU priority (`machine.resources.cpu_priority = "idle" | "normal"`, user-scope only, `yolo-jails.slice` runtime systemd user slice, graceful degradation with non-suppressible disclosure, `yolo check` read-only status, and full unit test coverage including `inherit.go` exclusion and `setupcensus`) per `docs/design/background-cpu-priority.md`.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-design-design-agent-bundled-connector-filtering

**Filtering agent-bundled third-party connectors that piggyback on provider inference auth**

Assignment: **Close-or-Defer** · proposed rank `r-90870` · census ordinal 251.

Duplicate connector-filtering design umbrella, same source/[OQ-CF1](../design/agent-bundled-connector-filtering.md#OQ-CF1)-3 as canonical #193.

[Owning source](../design/agent-bundled-connector-filtering.md).

### item-request-34ef8cf478

**Surface running fork/capture commit and skipped/failed build status inside the jail**

Assignment: **Close-or-Defer** · proposed rank `r-90880` · census ordinal 254.

Build-status parent overlaps already-landed 65f7f7de4 but split cleanup #252/#253 still remain. Keep those deltas.

````text
Captured request:
From Flapboard YOLO-JAIL-24 (project:forms-auto-review/agent): when a fork or patched-extension capture build fails or is skipped and the jail falls back to a prior cached capture, expose for each fork/captured program: active commit/build SHA, pinned/requested commit SHA, and fallback/skipped status (+ host build log pointer/summary) in `yolo describe` / `yolo pack ls` (including `--json`), and include a concise 1-line notice in the YOLO Environment briefing only when a launch actually fell back to a prior capture.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-design-design-jit-pack-resolution

**JIT pack resolution : eliminating every requirement for yolo pack install**

Assignment: **Close-or-Defer** · proposed rank `r-90890` · census ordinal 255.

Duplicate JIT pack resolution design, same source and [OQ-JPR1](../design/jit-pack-resolution.md#OQ-JPR1) as #133.

[Owning source](../design/jit-pack-resolution.md).

### item-request-fc1b35afd7

**perf(packdecl): defer configdoc.Index to error paths and avoid JSON round-trip in decodeTOML**

Assignment: **Close-or-Defer** · proposed rank `r-90900` · census ordinal 260.

Packdecl decode parent split into #258/#259; preserve those optimization slices.

````text
Captured request:
Go pprof profiling (artifacts in `/workspace/.yolo/durable/profiler-scout/`) showed `packdecl.decodeTOML` (`internal/packdecl/toml.go:155-195`) dominates manifest decoding across the entire repo:
- `internal/config`: `packdecl.decodeTOML` **65.22% cum CPU**, `configdoc.Parse` **35.02% CPU (21.29s) / 6.10 GB alloc** (`walkTOMLValue` 1.70 GB, `pathKey` 804 MB), `packdecl.unknownFields` **1.38 GB alloc**.
- `internal/packdecl`: `decodeTOML` **52.46% cum CPU**, `configdoc.Parse` **26.23% cum CPU**.
- `internal/packload`: `decodeTOML` **24.68% cum CPU**.

Every `pack.toml` decode currently builds a full `configdoc.Index` (for line/column error reporting), copies to `jsonx.Plain`, `json.Marshal`s to bytes, and `json.Unmarshal`s again — even on the happy path with zero errors.

Defer `configdoc.Parse` / line-column index construction until an error actually needs source locations (or build it lazily), and eliminate redundant JSON marshal/unmarshal passes on the happy path while preserving exact error messages and line/column diagnostics. Pin with unit tests + benchmark/alloc regression check.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-9eb6b65a14

**YOLO-JAIL-55 Mac: use APFS clonefile/cp -c for staged captures & pack trees, and add packs/trees reclaimer to yolo prune**

Assignment: **Close-or-Defer** · proposed rank `r-90920` · census ordinal 267.

APFS/prune parent split into #166/#167; prune acceptance stays explicit even if copying is landed.

````text
Captured request:
Flapboard YOLO-JAIL-55 (from @yolo-mac on hs-mbp, yolo 0.21.0+654):

1. Staged captures (/Users/Shared/yolo-staged/captures, 1.1 GiB) mirror ~/.local/share/yolo-jail/captures (3.9 GiB) as full byte copies rather than APFS clones (different physical offsets via F_LOG2PHYS_EXT on the same Data volume). Use clonefile (or cp -c with copy fallback) when staging captures and macos_user.stage.pack_tree (parallel to YOLO-JAIL-48 for home-overlay).
2. packs/trees has no reclaimer (55 commit-keyed trees, 3.0 GiB, +41.7 MiB/day; yolo stores shows reclaimer "none"). Add a liveness-gated reclaimer in yolo prune --apply that retains trees referenced by any selected pack's current/previous refs plus any held by a running launch, and reaps older unreferenced commit trees.
3. Also note host-trees/ (91 MiB, untracked host-session liveness) for bounded retention if safe.

Add regression tests covering clone-or-copy staging and packs/trees pruning (keeping current/previous/live trees, reaping old unreferenced ones).

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-design-design-external-tool-filtering

**Fine-grained per-workspace filtering for external Model Context Protocol tools and writes**

Assignment: **Close-or-Defer** · proposed rank `r-90980` · census ordinal 277.

Duplicate external-tool-filtering design umbrella; canonical #109 owns plan shaping after settled EF decisions.

[Owning source](../design/external-tool-filtering.md).

### item-approval-experience-readme-2

**Browser mutation backend (`POST /api/decision`) and unit/real-store gate tests T14–T20**

Assignment: **Close-or-Defer** · proposed rank `r-90990` · census ordinal 278.

Approval mutation backend is the same POST /api/decision plus T14-T20 as #233. Preserve fixtures/real-store criteria on that canonical item.

[Owning source](../design/approval-experience/README-plan.md#task-2-browser-mutation-backend-post-apidecision-and-unitreal-store-gate-tests-t14t20).

### item-design-design-deferred-queued-mcp-actions

**Deferred asynchronous queued MCP actions: fire-and-queue, host execution, stored results, and revision-pinned edits**

Assignment: **Close-or-Defer** · proposed rank `r-91000` · census ordinal 279.

Duplicate deferred-action design umbrella; canonical #103 owns shaping against settled QMA decisions.

[Owning source](../design/deferred-queued-mcp-actions.md).

### item-design-design-jit-host-launches

**Host launches behave as if yolo host apply does not exist**

Assignment: **Close-or-Defer** · proposed rank `r-91180` · census ordinal 301.

JIT host-launch umbrella; canonical #92-95 own work after 2d999a62a split the design. No separate implementation lane.

[Owning source](../design/jit-host-launches.md).

## Generated failures

23 records. Reconciliation only; retain residual criteria and obtain evidence before closure.

### defect-136c94b2b7c2

**make `land (offer checks) on commit 2373356c3` work**

Assignment: **Close-or-Defer** · proposed rank `r-90010` · census ordinal 2.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `land (offer checks) on commit 2373356c3` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-request-4462d8529f:

Commit 2373356c3 (6 listener sites, 6 event-driven tests, hosttracetest fixture) is clean. Every targeted package passes, and each new test fails when its mark call is neutered. The offer gate failed on environment, not on the changed code: (1) go-affected ran 609688 ms, over its 600000 ms budget; (2) internal/cli/run printed PASS then FAIL with "testing: can't write .../testlog.txt: no space left on device"; (3) the gate reported a TMPDIR LEAK of 180 entries in /tmp/yt.*. Rerunning internal/cli/run through the gate wrapper is refused by the tillr shim ("unnarrowed go test ... bypasses the slot pool"). Free /tmp (tmpfs about 72% used) and rerun the offer checks, or have an operator confirm internal/cli/run passes.
````

### defect-344d997a2fe8

**make `land (offer commit 1c6bd65e924021452da7e8cb4d62534e3f39ee3f); gate:tillr-gate ru clipped` work**

Assignment: **Close-or-Defer** · proposed rank `r-90020` · census ordinal 3.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `land (offer commit 1c6bd65e924021452da7e8cb4d62534e3f39ee3f); gate:tillr-gate runs scripts/go-affected-test.py` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-request-4462d8529f:

The change is committed as 1c6bd65e9 (same 10-file diff as the preserved recovery ref). Its new regression tests pass: awscredadapter TestMainEndsTheStartupSpanWhileServing, cli TestPackUpgradeDaemonEndsTheStartupSpanWhileServing, httpauthproxy and launchservice TestServeListenerEndsTheStartupSpanWhileServing, hostservice StartStartupTrace tests. The gate refused twice. The first run hit ENOSPC across many packages while /tmp was full. The second run failed three internal/cli cases (TestADarwinAutoCaptureRunsTheMacosUserCaptureAct, TestAuditedSemverPrivateClientRefusesMismatchedDeliveries/unlocked_dependency_graph, TestPrivateClientBootstrapExecsOnlyTheBoundVerifiedEntrypoint). Each failed with the capture store's free-space refusal ('needs about 512 MiB, ~500 MiB available') and passes in isolation on this commit. The gate then said 'A new commit is required' for the identical commit, and go-affected overran its budget by 50 s. Re-offering needs a new commit, and the only content left would be an empty commit, so I did not make one.
````

### defect-4bb4e0abff0f

**make `python3 scripts/go-affected-test.py 757bd6765baf0c739c5b50c4c1d3c572f135d6b6 144 clipped` work**

Assignment: **Close-or-Defer** · proposed rank `r-90030` · census ordinal 4.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `python3 scripts/go-affected-test.py 757bd6765baf0c739c5b50c4c1d3c572f135d6b6 144d684a50e74fc7cb75076b8e1a78eb2d843ac0 (run by the landing gate)` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-part-b6d91219342abd94a58ac8295c64935fc71729f3680863e50362fc8e0f934f3a:

The gate's failing cases all end 'this build needs about 512.0 MiB of temporary space and N MiB is available' (N 179–511): the host /tmp tmpfs is full. I did not delete other runs' leftover directories under /tmp. With TMPDIR on workspace storage, 56 of 61 gate-listed cases pass. The other 5 (TestSelectedNPMHostPublicCompatibleReuseFreshAndMismatchFallback, TestSelectedNPMHostPublicNonemptyNodeOptionsFallsBack, TestSelectedNPMHostPublicInvalidatedCaptureReinstallsSameVersion, TestSelectedNPMHostPublicCustomizedRuntimeDoesNotMaterializeBaseArchive, TestSelectedNPMRunPublicUnsupportedDependencyGraphRetainsLegacyFreshChecks) fail only because the lane shim refuses 'ln' under /workspace. None touch internal/cli/buildpool.go or patchedadvance.go. The change's own tests pass: TestAnUnrelatedBuildWaitsForAPatchedKeysFreshConflict, TestAPatchRefusal*, TestARecordedPatchFailure*, TestAnAdvancesPatchFailure*.</evidence>
<parameter name="missing">Free space on the host /tmp tmpfs (remove stale test directories from finished runs, or enlarge the tmpfs), or point the gate's TMPDIR at a disk with room. A gate rerun needs that before it can pass.
````

### defect-6132ad5e95e0

**make `land (offer-checks: go-affected, scripts/go-affected-test.py)` work**

Assignment: **Close-or-Defer** · proposed rank `r-90040` · census ordinal 5.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `land (offer-checks: go-affected, scripts/go-affected-test.py)` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-request-e8fb2a1f9c:

Commit 826433ea6 (buildPlan build_plan.* spans, macosuser only) is complete: go test -short ./internal/macosuser passes in all 26 name-sharded groups except one test that fails identically on the unmodified base (TestTheBootstrapNeverRunsAGitTheAgentCanWrite, git safe.directory); vantage-check passes. The go-affected gate failed on six tests in internal/cli/run, callbroker and cli, none touching buildPlan: TestHTTPClassifierBodyBudgetsAndCanonicalDigest, TestS3FixtureBuildsOutsideCredentialHome, TestS3ShippedPackThroughRealMediation, TestSnapshotStandalonePublicApproveFindsCurrentRootAndCurrentAsk, TestADarwinAutoCaptureRunsTheMacosUserCaptureAct, TestAHomeAssertedIntoBeforeTheRetirementStaysABaselineToTheBoot/macos-user. Each passes when re-run in isolation on this tree. The gate also ran 1229s against a 600s budget. land allows at most 3 flake claims per run, so the six cannot be quarantined in one landing.
````

### defect-7aab474e4d1c

**make `python3 scripts/go-affected-test.py (check go-affected; offer-checks/4, head 9b6 clipped` work**

Assignment: **Close-or-Defer** · proposed rank `r-90050` · census ordinal 6.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `python3 scripts/go-affected-test.py (check go-affected; offer-checks/4, head 9b65e65f1)` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-request-e4b57d82b2:

Offer check go-affected failed on head 9b65e65f1 with no assertion failure in this change's fence. (1) internal/cli/run: "testing: can't write .../go-build2416199177/b510/testlog.txt: no space left on device" with the gate's private TMPDIR on the /tmp tmpfs (7.9G, about 4G free when the run began); this recurred in offer-checks/1, 2, 3 and 4. (2) TMPDIR leak: gate reports /tmp/yt.irfmb5il/tt037esfvjj/ holding 180 entries (yolo-test-embedded-packs-0, yolo-test-home-*, yolo-test-pin-*), the shared embedded-pack cache prefix in internal/packload/embeddedcache.go (TestSharedCachePrefix), left by a package run that the gate does not own. (3) Budget: go-affected ran 705325 ms against budget_ms 600000 (earlier runs 942s, 1092s). Previously-failing TestNoPrivateTerminalProbe and the callbroker classifier TMPDIR leak are fixed in-lane (1e7013483, 9b65e65f1); both targeted tests pass, and internal/callbroker passes in the gate. Changes in this lane: internal/cli/run/flock.go, internal/callbroker/decision_handler_test.go (testtmp.Isolate), docs graduation. Not proved: whether internal/cli/run passes on a roomier tmpfs; the trunk base was not run through the gate.
````

### defect-8e8ff3233fb5

**make `go run ./tools/devgate affected (go-affected); go test -short -count=1 ./interna clipped` work**

Assignment: **Close-or-Defer** · proposed rank `r-90060` · census ordinal 7.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `go run ./tools/devgate affected (go-affected); go test -short -count=1 ./internal/cli -run '^TestBackgroundArtifactPublicationPreservesNewerGeneration$'` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-shared-data-artifacts-t1:

Commit 63b327506 (base c8072441889f) passes its targeted checks: sharedartifacts and config whole-package, cli ConfigRef, darwin build, gofmt. go-affected fails only in internal/cli tests that do not touch this change. TestBackgroundArtifactPublicationPreservesNewerGeneration also fails on the untouched base c8072441889f (git archive export run in scratch), with the tillr-shim refusal "core.hooksPath cannot be overridden in lane runs" (4 occurrences), so the lane shim's git hooks guard, not the change, breaks it. Also failing in the lane on the commit: TestBackgroundPatchFailureRecoveryUsesCurrentCheckAuthority, TestSharedDemandSchedulerStopDetachesBeforeDemandStateUnlock, TestPreparationSchedulerCommandAuthenticatedReplacementDrainsOriginalChild. TestSharedFreshDemandRetriesStateLockAtInitialAndFinalAdmissions passes alone and fails only under full-package load. The lane shim also refuses whole-package go test for ./internal/cli, so that package cannot be run whole here.
````

### defect-a8b6e3042774

**make `go test -short -count=1 ./internal/cli -run 'TestAHostLaunchNamesTheBuildItsLink clipped` work**

Assignment: **Close-or-Defer** · proposed rank `r-90070` · census ordinal 8.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `go test -short -count=1 ./internal/cli -run 'TestAHostLaunchNamesTheBuildItsLinkNames|TestAHostLaunchStopsOnATreesPatchFailureBeforeTheGate|TestAHostLaunchStopsOnAnExtensionsFailedNewerBuild|TestAHostLaunchWithoutApplyOnLaunchStopsOnATreesRecordedPatchFailure'` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-build-jit-host-launch-convergence:

Failure text: 'git ls-remote failed. Git said: tillr-shim (git/hooks-bypass): refused in lane worker (item-build-jit-host-launch-convergence, run-item-build-jit-host-launch-convergence-a2-n1): core.hooksPath cannot be overridden in lane runs'. The lane git shim refuses the core.hooksPath override that these tests' upstream check goes through, so the newer-build refusal never fires. Environmental, not caused by the commit: the same four tests fail on untouched base 4c08d8a68 when run from inside the lane worktree path (/var/tmp/jhl/base2.log) and pass from outside it (/var/tmp/jhl/base.log).
````

### defect-064d58ef2bee

**make `land (offer checks: go-affected via python3 scripts/go-affected-test.py)` work**

Assignment: **Close-or-Defer** · proposed rank `r-90080` · census ordinal 11.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `land (offer checks: go-affected via python3 scripts/go-affected-test.py)` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-part-e193f03ed2a635f7402029abe6feb7c2ffeb18fff48de1a2fcf1989f398725b6:

Commit ff315b5dc on base 687f17ba2 is the complete change: the sealed-build-cache reference doc graduated, both docs/design files deleted, inbound links and Go comments repointed, and the one stale scripts/completion-readers.json line removed (owner-authorized). Targeted checks pass: go test -short ./internal/paths ok; filtered go test -short ./internal/cli/run ok; uvx vantage-check on the three touched Markdown files: 0 errors. The land gate's go-affected check failed three times, each for a reason outside the diff: (1) run 1 TestAutoCapture* 'free disk space (2.0 GiB) is below 2.0 GiB' (single case passes alone); (2) run 2 TestLegacyConfigsLaunchUnchanged 'no space left on device' while the gate's private TMPDIR filled, plus a TMPDIR leak report; (3) run 3 internal/cli/run 'testing: can't write .../testlog.txt: no space left on device' on /tmp (tmpfs 7.9G). Each run overran go-affected's budget_ms 600000 by 294679, 443012 and 402789 ms. Logs: scratch/run-item-part-e193f03ed2a635f7402029abe6feb-558385fe20aafcb8-a{5,6}-n1/offer-checks/{1,2}/go-affected.log and scratch/run-item-part-e193f03ed2a635f7402029abe6feb-558385fe20aafcb8-a6-n1/offer-checks/1/go-affected.log. The gate's own test run exhausts the host /tmp tmpfs, and the gate is over budget every run.
````

### defect-0eec00d39280

**make `python3 scripts/go-affected-test.py (gate check go-affected); python3 scripts/tm clipped` work**

Assignment: **Close-or-Defer** · proposed rank `r-90090` · census ordinal 12.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `python3 scripts/go-affected-test.py (gate check go-affected); python3 scripts/tmp-leak-gate.py go test -short -count=1 ./internal/cli/run` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-request-3d6b9133ba:

Gate output on d3fd2c012: "TMPDIR LEAK: the run left 2 entries ... tt00a1sl396/ (180 entries: yolo-test-embedded-packs-0 ...)" and "check \"go-affected\" ran 556155 ms, over its budget_ms 120000 by 436155 ms; its verdict (fail) stands, and the overrun is a defect against the check's declared cost". The shared-cache prefix is documented in internal/packload/embeddedcache.go:208-234 as the cache base that go test binaries outside cmd/go's $WORK use; the gate counts it as a leak. Narrow runs on the candidate pass (see tried). The candidate is one commit, d3fd2c012, with 4 files changed and no change to any pass/fail path outside the seam.
````

### defect-2499e69083c5

**make `python3 scripts/go-affected-test.py (offer-checks go-affected, run a4-n1)` work**

Assignment: **Close-or-Defer** · proposed rank `r-90100` · census ordinal 13.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `python3 scripts/go-affected-test.py (offer-checks go-affected, run a4-n1)` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-generalized-service-sign-in-t2:

Commit 5099a8830 (feat(auth-services): yolo allow/request auth_services and the config-change gate) is refused by land's go-affected check. Its log (offer-checks/1/go-affected.log) shows internal/cli and internal/cli/run failing with "no space left on device" and the autocapture guard's "free disk space (683.9 MiB) is below 2.0 GiB", i.e. /tmp was full during that run. The same log has TMPDIR LEAK entries and "go-affected ... over its budget_ms 120000 by 331966 ms". The auth-services tests and the previously failing names all pass when rerun on a clean /tmp: `go test -short -count=1 ./internal/cli -run '^(TestAuthService|TestAllowAuthServices|TestRequestAuthServices|TestAutoCapture|TestHostCodex|TestHostOpenAIGrant|TestAnOwnedHostApply|TestHostSideReset|TestALaunchWiresTheAutoCapture)'` returns ok, and `./internal/cli/run -run '^TestAuthServiceRequestGrants'` returns ok. The lane shim also refuses an unnarrowed `go test` and any `core.hooksPath` override, so the gate cannot be re-run from this worker. Not a code defect in this change.
````

### defect-9a85de0dfe70

**make `python3 scripts/go-affected-test.py (the go-affected offer check on commit bbc97 clipped` work**

Assignment: **Close-or-Defer** · proposed rank `r-90110` · census ordinal 14.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `python3 scripts/go-affected-test.py (the go-affected offer check on commit bbc974d8c50b0716c4db15ebfeea2d92c7c39a70)` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-request-7344b59fc1:

The item's change is done and committed as bbc974d8c (test(cli/run): match plain-language retired-key refusals in ruledLegacyRefusals; only internal/cli/run/legacycompat_test.go changed). `go test -run TestLegacyConfigsLaunchUnchanged ./internal/cli/run` (no -short) passes, and `-short` passes too. go-affected failed on internal/cli/run, not on the change: TestAPassRecordsHealthAndStaysQuietWhenItSucceeds and TestPersistentRecoveryFailureIsNoticedOncePerIntervalWithANextStep reported 'free disk space (1.5 GiB) is below 2.0 GiB' and the package log shows 'testing: can't write testlog.txt: no space left on device'. The gate's own run filled /tmp (a tmpfs). After it, df shows /tmp at 3.3G free, and both named tests pass alone on the committed tree (go test -count=1 -run ... ./internal/cli/run: ok). The check also ran 474976 ms against a 120000 ms budget and left a TMPDIR leak (/tmp/yt.n9599fld). The verdict is cached for bbc974d8c, so re-offering is refused and a fix needs a new commit. The owner needs to decide: rerun the gate with the disk space freed, or accept a flake claim for the two disk-space tests. I did not add an empty commit to bypass the cached verdict.
````

### defect-a0649c3bb23e

**make `python3 scripts/vantage-docs-check.py` work**

Assignment: **Close-or-Defer** · proposed rank `r-90120` · census ordinal 15.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `python3 scripts/vantage-docs-check.py` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-request-d58d10c5e1:

Committed f2a22c0bb: .vantage.toml CURRENT = "evergreen" (c5) and docs/reference/claude-oauth-interposition.md stage: CURRENT. `uvx vantage-check docs/reference/claude-oauth-interposition.md` passes. The offer gate `vantage-docs` fails with 73 errors in 451 files, none of them in this change. Examples: docs/design/*, docs/lab-reports/*, docs/research/kitty-paste-freeze-limits-20261028.md, docs/reference/host-notch-services.md. The cause is in scripts/vantage-docs-check.py: its main() runs run_all_targets() whenever the diff touches .vantage.toml, so a required .vantage.toml edit triggers a whole-tree check. That check is already red on the untouched base dd1f414e. It also ran 175256 ms against its declared 3000 ms budget. Log: scratch/run-item-request-d58d10c5e1-a2-n1/offer-checks/1/vantage-docs.log. Still undone, needing the owner or design seat: (c6) docs/reference/pack-system-plan.md still has stage: DECIDED. Its closing step advances pack-system.md to CURRENT only after PK-D2/PK-D3/PK-D4 land, and they are unbuilt, so the owner must choose between leaving it DECIDED and reclassifying or archiving it. (c7) retiring the five docs/design/ files and repointing about 30 inbound links is a design-document edit that build may not make.
````

### defect-b891a04944cf

**make `python3 scripts/go-affected-test.py (offer checks on commit ec5d8d885, rebased o clipped` work**

Assignment: **Close-or-Defer** · proposed rank `r-90130` · census ordinal 16.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `python3 scripts/go-affected-test.py (offer checks on commit ec5d8d885, rebased onto 9d78402ce2a2)` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-request-257eef1a1a:

Lane commit ec5d8d885 (one commit on 9d78402ce) adds the pack-upgrade keeper watch, Pdeathsig on the doorway, and the host shared-refresh YOLO_NO_AUTO_CAPTURE gate, with TestPackUpgradeDaemonEndsWithItsKeeper, TestHostSharedRefreshHonorsNoAutoCapture and TestDoorwayChildDiesWithItsKeeper passing when narrowed. The go-affected gate still fails: (1) internal/cli/run FAIL at 409s with "testing: can't write .../testlog.txt: no space left on device" while /tmp had 6.3G free; (2) TMPDIR leak in /tmp/yt.r_5itkef: tt006pp25rw/ (yolo-cli-staged-tree-* from internal/cli/confighostlayer_test.go:114) and tt006ppptj0/ (yolo-test-embedded-packs-* from internal/packload/embeddedcache.go); (3) go-affected ran 417596 ms against a 120000 ms budget. In the lane, the leak gate refuses the unnarrowed run it needs ("refused in lane worker ... bypasses the machine-wide test slot pool"), and no tools/tillr-gate grant is staged, so internal/cli/run cannot be reproduced or cleared from here. The leaks come from helpers my diff does not touch. Failure 1 (TestManagedMCPSignInLaunchPlacesAndDerivesWithoutExecutingAgents) is not fixed: the foreground required-artifact path (internal/cli/programcapturedemand.go waitOrdinaryPreparation) runs installers without checking YOLO_NO_AUTO_CAPTURE or YOLO_NO_PROGRAM_READINESS, and whether a sign-in launch should need those programs is a product ruling that needs a jail to reproduce.
````

### defect-bd8c3720cdbe

**make `python3 scripts/go-affected-test.py (offer check go-affected on commit 251e821e4 clipped` work**

Assignment: **Close-or-Defer** · proposed rank `r-90140` · census ordinal 17.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `python3 scripts/go-affected-test.py (offer check go-affected on commit 251e821e401a, base f4d04cd47d4e)` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-build-host-check-coalescing:

The go-affected offer verdict for 251e821e401a is cached and fails, and land re-refuses it without rerunning. Its log (scratch/run-item-build-host-check-coalescing-a9-n1/offer-checks/1/go-affected.log) shows: internal/cli/run FAIL 401.7s with "testing: can't write .../testlog.txt: no space left on device"; internal/entrypoint FAIL 189s with "write .../chrome-devtools-mcp: no space left on device"; a TMPDIR LEAK of 2 entries (tt002sxer5h, tt002sxrf6m) whose names are yolo-cli-staged-tree-* (internal/cli/reexectmpdir_test.go) and yolo-test-embedded-packs-* (internal/packload); and a 422785 ms run against a 120000 ms budget. The candidate's diff (10 files, +561/-2, listed by git show --stat HEAD) adds no MkdirTemp/TempDir use outside t.TempDir and a CreateTemp beside the coalesce lock. After the gate run, rerunning the named failing tests on the same commit passes with a healthy tmpfs: TestShippedCopilotCompatibilityRefusesOnlyMacosUserSelf and TestTheWitnessRefusalIsListedAsAServiceNotAGenerator in internal/entrypoint (ok 1.2s), and TestAPassRecordsHealthAndStaysQuietWhenItSucceeds and TestPersistentRecoveryFailureIsNoticedOncePerIntervalWithANextStep in internal/cli/run (ok 0.04s). The packages touched by the candidate pass: internal/packsrc (coalesce, freshness and prune tests), internal/prune (coalesce stamp sweep), go vet and gofmt clean. Inodes on /tmp are 1% used, so ENOSPC was transient under the gate's parallel load. The gate's own 422 s run overran its declared 120 s budget.
````

### defect-8caf0ab3cf01

**make `python3 scripts/go-affected-test.py (offer-checks gate for commit 8265e97fa)` work**

Assignment: **Close-or-Defer** · proposed rank `r-90150` · census ordinal 18.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `python3 scripts/go-affected-test.py (offer-checks gate for commit 8265e97fa)` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-generalized-service-sign-in-t2:

Commit 8265e97fa2296eed4b4e70fb593ec5fa401b417e (the four criteria) is committed on the lane branch, and its own tests pass: TestAuthServiceOnRequestGateGrantsAndRevokes, TestAuthServiceRequestGrantsThroughTheApprovalGate, TestAllowAuthServicesRefusesAnUnregisteredService, TestRequestAuthServicesWritesTheProjectFile. The go-affected gate still fails, for reasons outside the change. (1) internal/cli: five tests fail with 'tillr-shim (git/hooks-bypass): refused in lane worker ... core.hooksPath cannot be overridden in lane runs' inside fixtures' git ls-remote: TestAllowPatchFailuresIsScopedByName, TestBackgroundPatchFailureRecoveryUsesCurrentCheckAuthority, TestSharedDemandSchedulerStopDetachesWhileFreshTreeRequestRemains, TestPreparationInvalidConfigDrainsOwnedChild, TestPreparationSchedulerCommandAuthenticatedReplacementDrainsOriginalChild. (2) Three more in internal/cli (TestHostFloorDoesNotPublish..., TestAgentUpdatesReachesTheFloorsRefresh, TestHostPiCodexOverConfigured...) and TestOverlayLedgerSurvivesAWorkspaceMove fail with 'no space left on device' on /tmp (tmpfs at 100% during the run); on rerun after space was freed, the four named ones pass. (3) internal/cli/run ends 'no space left on device' on testlog.txt. (4) The gate reports the TMPDIR leak check as failed, and its runtime (410s) exceeded budget_ms 120000. Rerunning the affected packages alone with TMPDIR=$HOME/.cache/gotmp: internal/config, internal/cli/run and the new named tests pass. The gate verdict for this commit is cached, so `land` will not re-run it.
````

### defect-cbe60bb541c8

**make `python3 scripts/go-affected-test.py (run by land on HEAD ec5982392)` work**

Assignment: **Close-or-Defer** · proposed rank `r-90160` · census ordinal 19.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `python3 scripts/go-affected-test.py (run by land on HEAD ec5982392)` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-pack-free-http-proxy-t1:

The gate's log (scratch .../offer-checks/2/go-affected.log) shows 26 "no space left on device" writes into /tmp and a TMPDIR leak. Failures in internal/cli/run are ENOSPC in embedded-pack and briefing staging (TestJailBriefingDefaultFromStillWorks, TestTheSharedFileCarriesNoPrivateValue, TestAnAttachIsCountedBeforeItsExec), plus storehealth refusals ("free disk space (332 MiB) is below 2.0 GiB": TestAPassRecordsHealthAndStaysQuietWhenItSucceeds, TestPersistentRecoveryFailureIsNoticedOncePerIntervalWithANextStep). The check ran 438782 ms against a 120000 ms budget. The one real failure from my change, TestEveryBackendBranchIsClassified, is fixed in ec5982392. Targeted run on ec5982392 passes: go test ./internal/cli/run -run 'TestPackFreeHTTPProxy|TestEveryBackendBranchIsClassified|TestEveryNotice|TestPostureLock|TestAPassRecordsHealth'.
````

### defect-2c9fc4ae8d43

**make `just check-ci (landing gate, via tillr-gate change-gate --base 06056359 --head 6 clipped` work**

Assignment: **Close-or-Defer** · proposed rank `r-90170` · census ordinal 20.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `just check-ci (landing gate, via tillr-gate change-gate --base 06056359 --head 648605284)` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-part-8685c3fabd3f234f729798c96587350fac0aa03dc2ff82fe5800a17d5c0b53f7:

Gate verdict 84c721151a7e73efda92e50faa6b3f1047736ddd388581234d70bd3a66afb74d: result fail; go-affected ran 653197 ms against a 120000 ms budget. Every failing case is a disk-space refusal: "no space left on device" or "512.0 MiB of temporary space ... available" (change-logs/00-go-affected.log lines 381-383, 490-503, 1002-1009). Reruns of those exact cases on commit 648605284 pass (internal/cli ok 8.965s; internal/cli/run ok 1.148s).
````

### defect-a25f5e301305

**make `python3 scripts/go-affected-test.py (offer check go-affected, run run-item-build clipped` work**

Assignment: **Close-or-Defer** · proposed rank `r-90180` · census ordinal 21.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `python3 scripts/go-affected-test.py (offer check go-affected, run run-item-build-host-command-hints-schema-a3-n1)` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-build-host-command-hints-schema:

Commit d8e0be8fb (rebased onto staged base 931722da, contains it) fails go-affected for reasons outside its diff. (1) Concurrent run exhausted the shared /tmp tmpfs: "testing: can't write .../testlog.txt: no space left on device" in internal/cli/run and internal/packsrc (TestReadSeriesTakesTheBaseFromACoverLetter: "write .../0002-c-f.txt.patch: no space left on device"). /tmp is 46% used now, so the failure is peak load. (2) TMPDIR leak entries (callbroker-classifier-test-*, tt*/yolo-test-embedded-packs-*, yolo-cli-staged-tree-*) come from tests this diff does not touch (internal/callbroker, internal/cli host/reexec tests); my diff adds no MkdirTemp/CreateTemp/TempDir call. (3) "ran 534203 ms, over its budget_ms 120000 by 414203 ms", the check itself overran its declared cost 4x. Earlier isolated runs pass: packsrc (go test -short -count=1 ./internal/packsrc -run TestTheWholeSeriesAmMakesTheMemberByMemberCommits ok 7.1s), entrypoint (ok 197s in the gate run), loopholedecl, macosuser, paths, packs. The shim refuses an unnarrowed package run, so I cannot re-run the whole check in isolation. Logs: scratch/run-item-build-host-command-hints-schema-a3-n1/offer-checks/1/go-affected.log.
````

### defect-79ed57710c2d

**make `git merge-tree --write-tree --merge-base=eb400738a d4170e8d1853 bbc3f8737` work**

Assignment: **Close-or-Defer** · proposed rank `r-90260` · census ordinal 53.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `git merge-tree --write-tree --merge-base=eb400738a d4170e8d1853 bbc3f8737` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-graduate-design-access-introspection:

The previous candidate bbc3f8737 is already a direct child of main (eb400738a848182722141f9b7b4140b722599a42), yet the harness rejected it as a trunk conflict against d4170e8d1853a797c598607c68adf503154836ab (an ancestor two commits behind main, where lint-ci was last proved green). Because eb400738a848 edited lines 5-6 of docs/design/access-introspection.md and this graduation item deletes docs/design/access-introspection.md, replaying eb400738a848..bbc3f8737 backwards onto d4170e8d1853 deterministically produces "CONFLICT (modify/delete): docs/design/access-introspection.md deleted in bbc3f8737 and modified in d4170e8d1853. Version d4170e8d1853 of docs/design/access-introspection.md left in tree." No candidate based on eb400738a848 that deletes docs/design/access-introspection.md can merge backwards onto d4170e8d1853 until either eb400738a848 is proved green or the harness stops replaying candidates onto older ancestors as a trunk-conflict refusal.
````

### defect-96f6db8e21cd

**make `git merge-tree --write-tree --merge-base=eb400738a d4170e8d1853 6acce44f6` work**

Assignment: **Close-or-Defer** · proposed rank `r-90270` · census ordinal 54.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `git merge-tree --write-tree --merge-base=eb400738a d4170e8d1853 6acce44f6` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-graduate-design-confinement-mode-strategies:

The lane base and refs/heads/main are both eb400738a848182722141f9b7b4140b722599a42, and candidate 6acce44f6817353be0c285b172fd406dea66d15c is a direct child of eb400738a that applies cleanly to main (`git merge-tree --write-tree --merge-base=eb400738a eb400738a 6acce44f6` succeeds with tree e0a2404643fb642bdc1121b371c28635f6143f2d). The tillr landing harness instead ran a 3-way merge transplanting eb400738a..6acce44f6 backwards onto ancestor eb400738a~2 (d4170e8d1853a797c598607c68adf503154836ab, where lint-ci was last proved green). Because eb400738a edited lines 5-6 of docs/design/confinement-mode-strategies.md (`stage: DECIDED` -> `stage: BUILT`), transplanting any commit that deletes or retires docs/design/confinement-mode-strategies.md backwards onto eb400738a~2 deterministically fails with `CONFLICT (modify/delete): docs/design/confinement-mode-strategies.md deleted in 6acce44f6 and modified in d4170e8d1853`.
````

### defect-c41cd2de6b13

**make `git merge-tree --write-tree --merge-base=eb400738a848182722141f9b7b4140b722599a4 clipped` work**

Assignment: **Close-or-Defer** · proposed rank `r-90280` · census ordinal 55.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `git merge-tree --write-tree --merge-base=eb400738a848182722141f9b7b4140b722599a42 d4170e8d1853a797c598607c68adf503154836ab db7b1cf3b845a1c9fea4ab760aba720e76f5dbc2` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-graduate-design-scoped-broker-policy:

The lane base is eb400738a848182722141f9b7b4140b722599a42 (main) and the prior candidate db7b1cf3b845a1c9fea4ab760aba720e76f5dbc2 (refs/tillr/runs/run-item-graduate-design-scoped-broker-policy-a2-n1) is a direct child of eb400738a848 (`git merge-tree --write-tree eb400738a848 db7b1cf3b845` succeeds cleanly with tree 94d6aaa2f33993032e7463faa97f47c196ff926c). The harness squash is merging db7b1cf3b845 backwards onto d4170e8d1853a797c598607c68adf503154836ab (origin/main, 2 commits behind main/eb400738a848) using --merge-base=eb400738a848, which reproduces the exact refusal: `CONFLICT (modify/delete): docs/design/scoped-broker-policy.md deleted in db7b1cf3b845a1c9fea4ab760aba720e76f5dbc2 and modified in d4170e8d1853a797c598607c68adf503154836ab`. Because eb400738a848 modified docs/design/scoped-broker-policy.md after d4170e8d1853 and this item deletes it, any valid candidate based on eb400738a848 deterministically fails the harness's backwards merge onto d4170e8d1853.
````

### defect-dfa55046314e

**make `git merge-tree --write-tree --merge-base=eb400738a d4170e8d1 ad4d2fdf8` work**

Assignment: **Close-or-Defer** · proposed rank `r-90290` · census ordinal 56.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `git merge-tree --write-tree --merge-base=eb400738a d4170e8d1 ad4d2fdf8` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-graduate-design-toml-scoped-pack-imports:

The lane was staged at Base sha eb400738a848182722141f9b7b4140b722599a42 (refs/heads/main), which is 2 commits ahead of refs/remotes/origin/main (d4170e8d1853a797c598607c68adf503154836ab) and modified lines 4-5 of docs/design/toml-scoped-pack-imports.md (stage: DECIDED -> BUILT). The tillr landing squasher attempted to apply eb400738a..ad4d2fdf8 onto the older ref d4170e8d1853a797c598607c68adf503154836ab instead of refs/heads/main (eb400738a), producing: CONFLICT (modify/delete): docs/design/toml-scoped-pack-imports.md deleted in ad4d2fdf8 and modified in d4170e8d1. Because this retry lane is still staged at Base sha eb400738a and any commit that removes or retires docs/design/toml-scoped-pack-imports.md (editing its stage/next frontmatter) will deterministically conflict when squashed from eb400738a onto d4170e8d1, the harness must either land onto refs/heads/main (eb400738a) or restage the lane on d4170e8d1.
````

### defect-ecd8348a8681

**make `tillr gate squash of candidate cac27107fba9238d30be8921f83a113bf1044d4a (parent clipped` work**

Assignment: **Close-or-Defer** · proposed rank `r-90300` · census ordinal 57.

Generated gate/merge failure: retain its exact original tooling criterion and cause, map to current canonical gate repair or conflict resolution, and close only after that cause is demonstrably gone. Old SHA or old Python command alone does not prove closure.

````text
Captured criteria:
tooling-works: `tillr gate squash of candidate cac27107fba9238d30be8921f83a113bf1044d4a (parent eb400738a848182722141f9b7b4140b722599a42) onto d4170e8d1853a797c598607c68adf503154836ab` completes, and the failure below no longer reproduces. Evidence from the tooling obstacle on item item-graduate-design-pack-brokers:

CONFLICT (modify/delete): docs/design/pack-brokers.md deleted in cac27107fba9238d30be8921f83a113bf1044d4a and modified in d4170e8d1853a797c598607c68adf503154836ab. Both `main` and this lane's `Base sha` are `eb400738a848182722141f9b7b4140b722599a42`, which is the direct parent of candidate `cac27107fba9238d30be8921f83a113bf1044d4a` (`git merge-base --is-ancestor d4170e8d1 eb400738a` exits 0; `origin/main` is at `d4170e8d1`, two commits behind `main`). Because `eb400738a` modified `docs/design/pack-brokers.md` and `cac27107f` removes `docs/design/pack-brokers.md` per criterion c1, squashing a candidate based on `eb400738a` onto its ancestor `d4170e8d1` inevitably produces a modify/delete conflict that cannot be resolved inside a lane based on `eb400738a`.
````

## Alert investigations

17 records. Reconciliation only; retain residual criteria and obtain evidence before closure.

### item-request-34f3f01e94

**Investigate resolved watch alert from rule drain-trunk-fixer-filed**

Assignment: **Close-or-Defer** · proposed rank `r-91010` · census ordinal 280.

Historical resolved-alert investigation: reconcile linked alert settlement and any requested root-cause evidence. An alert being resolved is not proof its investigation item is complete. Consolidate by cause; do not schedule one feature lane per alert.

````text
Captured request:
Watch alert alrt-0d5d5978788daa547a71d3360e81e93b (rule drain-trunk-fixer-filed, subject fixer-main-c1d6a476135e, severity warning) resolved without anyone investigating it.

Find why it fired, fix the fault or the rule if one is at fault, and record your root-cause finding and evidence in your final report. Do not touch .tillr/ or modify store state from the lane; the alert settles outside the lane once this item lands.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-4e55e058e4

**Investigate resolved watch alert from rule drain-store-busy**

Assignment: **Close-or-Defer** · proposed rank `r-91020` · census ordinal 281.

Historical resolved-alert investigation: reconcile linked alert settlement and any requested root-cause evidence. An alert being resolved is not proof its investigation item is complete. Consolidate by cause; do not schedule one feature lane per alert.

````text
Captured request:
Watch alert alrt-1ee3607e909a5c9afbad4e72b61f67f7 (rule drain-store-busy, subject global, severity warning) resolved without anyone investigating it.

Find why it fired, fix the fault or the rule if one is at fault, and record your root-cause finding and evidence in your final report. Do not touch .tillr/ or modify store state from the lane; the alert settles outside the lane once this item lands.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-90b959d700

**Investigate resolved watch alert from rule gate-verdict-overdue**

Assignment: **Close-or-Defer** · proposed rank `r-91030` · census ordinal 282.

Historical resolved-alert investigation: reconcile linked alert settlement and any requested root-cause evidence. An alert being resolved is not proof its investigation item is complete. Consolidate by cause; do not schedule one feature lane per alert.

````text
Captured request:
Watch alert alrt-d73662e181b5c20ae0e21a76b77b2ebb (rule gate-verdict-overdue, subject run-defect-746ca4db38e6-a1-n1, severity warning) resolved without anyone investigating it.

Find why it fired, fix the fault or the rule if one is at fault, and record your root-cause finding and evidence in your final report. Do not touch .tillr/ or modify store state from the lane; the alert settles outside the lane once this item lands.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-a7153395da

**Investigate resolved watch alert from rule drain-invariant-alert**

Assignment: **Close-or-Defer** · proposed rank `r-91040` · census ordinal 283.

Historical resolved-alert investigation: reconcile linked alert settlement and any requested root-cause evidence. An alert being resolved is not proof its investigation item is complete. Consolidate by cause; do not schedule one feature lane per alert.

````text
Captured request:
Watch alert alrt-97ea153f8ea0952173a8746186ca8692 (rule drain-invariant-alert, subject worktree-missing:/workspace/.tillr/items/item-request-293fe979c8/scratch/run-item-request-293fe979c8-a2-n1/worktrees/pi-subagents/slot-15/.pool/slot-0, severity warning) resolved without anyone investigating it.

Find why it fired, fix the fault or the rule if one is at fault, and record your root-cause finding and evidence in your final report. Do not touch .tillr/ or modify store state from the lane; the alert settles outside the lane once this item lands.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-8419d2fcd9

**Investigate resolved watch alert from rule drain-restart-unanswered**

Assignment: **Close-or-Defer** · proposed rank `r-91050` · census ordinal 284.

Historical resolved-alert investigation: reconcile linked alert settlement and any requested root-cause evidence. An alert being resolved is not proof its investigation item is complete. Consolidate by cause; do not schedule one feature lane per alert.

````text
Captured request:
Watch alert alrt-3a9e1312e9b02701fc30e982a010b12b (rule drain-restart-unanswered, subject restart-drain-1796876349778-96a4fa93, severity warning) resolved without anyone investigating it.

Find why it fired, fix the fault or the rule if one is at fault, and record your root-cause finding and evidence in your final report. Do not touch .tillr/ or modify store state from the lane; the alert settles outside the lane once this item lands.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-d854011809

**Investigate resolved watch alert from rule drain-conflict-whale**

Assignment: **Close-or-Defer** · proposed rank `r-91060` · census ordinal 285.

Historical resolved-alert investigation: reconcile linked alert settlement and any requested root-cause evidence. An alert being resolved is not proof its investigation item is complete. Consolidate by cause; do not schedule one feature lane per alert.

````text
Captured request:
Watch alert alrt-c33bd5a07c727d932112f776d83594bc (rule drain-conflict-whale, subject defect-2499e69083c5, severity warning) resolved without anyone investigating it.

Find why it fired, fix the fault or the rule if one is at fault, and record your root-cause finding and evidence in your final report. Do not touch .tillr/ or modify store state from the lane; the alert settles outside the lane once this item lands.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-7af3085d22

**Investigate resolved watch alert from rule drain-loop-fault**

Assignment: **Close-or-Defer** · proposed rank `r-91070` · census ordinal 286.

Historical resolved-alert investigation: reconcile linked alert settlement and any requested root-cause evidence. An alert being resolved is not proof its investigation item is complete. Consolidate by cause; do not schedule one feature lane per alert.

````text
Captured request:
Watch alert alrt-3c9b343fc89ffa61d217ec9d3bcea757 (rule drain-loop-fault, subject global, severity warning) resolved without anyone investigating it.

Find why it fired, fix the fault or the rule if one is at fault, and record your root-cause finding and evidence in your final report. Do not touch .tillr/ or modify store state from the lane; the alert settles outside the lane once this item lands.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-66c1f4663d

**Investigate resolved watch alert from rule drain-unrequested-start**

Assignment: **Close-or-Defer** · proposed rank `r-91080` · census ordinal 287.

Historical resolved-alert investigation: reconcile linked alert settlement and any requested root-cause evidence. An alert being resolved is not proof its investigation item is complete. Consolidate by cause; do not schedule one feature lane per alert.

````text
Captured request:
Watch alert alrt-689b7347fb78de2ee9ffeeea828ad630 (rule drain-unrequested-start, subject global, severity warning) resolved without anyone investigating it.

Find why it fired, fix the fault or the rule if one is at fault, and record your root-cause finding and evidence in your final report. Do not touch .tillr/ or modify store state from the lane; the alert settles outside the lane once this item lands.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-fc14c06ea5

**Investigate resolved watch alert from rule trunk-proof-stalled**

Assignment: **Close-or-Defer** · proposed rank `r-91090` · census ordinal 288.

Historical resolved-alert investigation: reconcile linked alert settlement and any requested root-cause evidence. An alert being resolved is not proof its investigation item is complete. Consolidate by cause; do not schedule one feature lane per alert.

````text
Captured request:
Watch alert alrt-67ed59797e45bddfcc4494d3d0c66b03 (rule trunk-proof-stalled, subject global, severity warning) resolved without anyone investigating it.

Find why it fired, fix the fault or the rule if one is at fault, and record your root-cause finding and evidence in your final report. Do not touch .tillr/ or modify store state from the lane; the alert settles outside the lane once this item lands.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-e4cb4deeb8

**Investigate resolved watch alert from rule trunk-red-no-repair**

Assignment: **Close-or-Defer** · proposed rank `r-91100` · census ordinal 289.

Historical resolved-alert investigation: reconcile linked alert settlement and any requested root-cause evidence. An alert being resolved is not proof its investigation item is complete. Consolidate by cause; do not schedule one feature lane per alert.

````text
Captured request:
Watch alert alrt-3a58057914a46c69f870b7a9f49735d7 (rule trunk-red-no-repair, subject global, severity warning) resolved without anyone investigating it.

Find why it fired, fix the fault or the rule if one is at fault, and record your root-cause finding and evidence in your final report. Do not touch .tillr/ or modify store state from the lane; the alert settles outside the lane once this item lands.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-256e647209

**Investigate resolved watch alert from rule drain-base-replay-overlap**

Assignment: **Close-or-Defer** · proposed rank `r-91110` · census ordinal 290.

Historical resolved-alert investigation: reconcile linked alert settlement and any requested root-cause evidence. An alert being resolved is not proof its investigation item is complete. Consolidate by cause; do not schedule one feature lane per alert.

````text
Captured request:
Watch alert alrt-a28c06019b43bb526a057228e52304d1 (rule drain-base-replay-overlap, subject global, severity warning) resolved without anyone investigating it.

Find why it fired, fix the fault or the rule if one is at fault, and record your root-cause finding and evidence in your final report. Do not touch .tillr/ or modify store state from the lane; the alert settles outside the lane once this item lands.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-79279c7ca3

**Investigate resolved watch alert from rule drain-revert-not-possible**

Assignment: **Close-or-Defer** · proposed rank `r-91120` · census ordinal 291.

Historical resolved-alert investigation: reconcile linked alert settlement and any requested root-cause evidence. An alert being resolved is not proof its investigation item is complete. Consolidate by cause; do not schedule one feature lane per alert.

````text
Captured request:
Watch alert alrt-f948b2686dd0be631efbd3239192f829 (rule drain-revert-not-possible, subject 73bd4988cbe5e730160d45d495c1153d1e1ba6cc, severity warning) resolved without anyone investigating it.

Find why it fired, fix the fault or the rule if one is at fault, and record your root-cause finding and evidence in your final report. Do not touch .tillr/ or modify store state from the lane; the alert settles outside the lane once this item lands.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-51e62a5574

**Investigate resolved watch alert from rule condition-unprobed-open**

Assignment: **Close-or-Defer** · proposed rank `r-91130` · census ordinal 292.

Historical resolved-alert investigation: reconcile linked alert settlement and any requested root-cause evidence. An alert being resolved is not proof its investigation item is complete. Consolidate by cause; do not schedule one feature lane per alert.

````text
Captured request:
Watch alert alrt-20cc229926d988f25487f00a9a70953b (rule condition-unprobed-open, subject tillr-150-restart-cap, severity warning) resolved without anyone investigating it.

Find why it fired, fix the fault or the rule if one is at fault, and record your root-cause finding and evidence in your final report. Do not touch .tillr/ or modify store state from the lane; the alert settles outside the lane once this item lands.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-c65da58d20

**Investigate resolved watch alert from rule drain-run-scratch-process-live**

Assignment: **Close-or-Defer** · proposed rank `r-91140` · census ordinal 293.

Historical resolved-alert investigation: reconcile linked alert settlement and any requested root-cause evidence. An alert being resolved is not proof its investigation item is complete. Consolidate by cause; do not schedule one feature lane per alert.

````text
Captured request:
Watch alert alrt-11e67fec6c2387d9876e279ad3e9db68 (rule drain-run-scratch-process-live, subject run-heavy-repair-check-test-fast-4-a1-n1, severity warning) resolved without anyone investigating it.

Find why it fired, fix the fault or the rule if one is at fault, and record your root-cause finding and evidence in your final report. Do not touch .tillr/ or modify store state from the lane; the alert settles outside the lane once this item lands.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-822470b8c4

**Investigate resolved watch alert from rule drain-slot-idle**

Assignment: **Close-or-Defer** · proposed rank `r-91150` · census ordinal 295.

Historical resolved-alert investigation: reconcile linked alert settlement and any requested root-cause evidence. An alert being resolved is not proof its investigation item is complete. Consolidate by cause; do not schedule one feature lane per alert.

````text
Captured request:
Watch alert alrt-af9312ffc665ffe75642a2c88948eda5 (rule drain-slot-idle, subject global, severity warning) resolved without anyone investigating it.

Find why it fired, fix the fault or the rule if one is at fault, and record your root-cause finding and evidence in your final report. Do not touch .tillr/ or modify store state from the lane; the alert settles outside the lane once this item lands.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-c1ca371873

**Investigate resolved watch alert from rule drain-heavy-fault**

Assignment: **Close-or-Defer** · proposed rank `r-91160` · census ordinal 296.

Historical resolved-alert investigation: reconcile linked alert settlement and any requested root-cause evidence. An alert being resolved is not proof its investigation item is complete. Consolidate by cause; do not schedule one feature lane per alert.

````text
Captured request:
Watch alert alrt-2faf42e3b7af577ff2be2667ec68788d (rule drain-heavy-fault, subject 687f17ba21965e435d59e4b3ff3246c96fca9f5d, severity warning) resolved without anyone investigating it.

Find why it fired, fix the fault or the rule if one is at fault, and record your root-cause finding and evidence in your final report. Do not touch .tillr/ or modify store state from the lane; the alert settles outside the lane once this item lands.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-request-3024ec7241

**Investigate resolved watch alert from rule fast-gate-median-slow**

Assignment: **Close-or-Defer** · proposed rank `r-91170` · census ordinal 297.

Historical resolved-alert investigation: reconcile linked alert settlement and any requested root-cause evidence. An alert being resolved is not proof its investigation item is complete. Consolidate by cause; do not schedule one feature lane per alert.

````text
Captured request:
Watch alert alrt-2a1e69878b673a51a19d83dadf008145 (rule fast-gate-median-slow, subject global, severity warning) resolved without anyone investigating it.

Find why it fired, fix the fault or the rule if one is at fault, and record your root-cause finding and evidence in your final report. Do not touch .tillr/ or modify store state from the lane; the alert settles outside the lane once this item lands.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

## Owner and ruling packets

16 records. Reconciliation only; retain residual criteria and obtain evidence before closure.

### item-part-2c97776a42f5990d26a882801cc352813440de46fddbcf043049add0c81e2618

**YOLO-JAIL-58 Do not hold an unrelated wrapped tool call on any other program's floor install or rebuild**

Assignment: **Close-or-Defer** · proposed rank `r-90190` · census ordinal 26.

Open no-unrelated-floor-wait question: route its recorded question to owning source and coordinate with JIT #94; do not guess policy.

````text
Captured request:
Consumer bug YOLO-JAIL-58 from hs-mbp:
1. A fork whose patch branch fails to merge into upstream (e.g. pi) must refuse ONLY programs provided by that fork, never unrelated host-wrapped tools (e.g. flapboard). Unrelated wrapped tools should run with a concise one-line warning naming the broken fork and repair.
2. Fail fast on fork patch-merge refusals BEFORE starting unrelated launch builds (not after 44s of builds).
3. When a fork patch merge fails against a stale cached patch branch, re-fetch that branch first (or when >1h old) and include `yolo pack update` in the repair text.
4. Do not block an unrelated wrapped tool call on another program's host-floor rebuild (e.g. flapboard waiting 86s for a pi rebuild).
Add targeted unit tests pinning each behavior.


Part no-unrelated-program-floor-wait: [YOLO-JAIL-58] Do not hold an unrelated wrapped tool call on any other program's floor install or rebuild

This part is responsible only for this share: no-unrelated-floor-wait disabled floor advance for an unrelated call only on the patched-fork path. Other floor programs still go through Ensure synchronously or in a joined task group, so a wrapped tool call can still wait on another program's install or rebuild. Make a host-wrapped tool call ensure only its own program's floor, and stop it starting or joining any other program's install, rebuild or advance, whether or not that program comes from a fork. Pin it with a targeted unit test where another, non-fork program's rebuild is blocked and the unrelated call returns without waiting for it.
Leaves to bypass-path-one-line-warning: The one-line warning under the patch-failure hatch.
Leaves to conflict-check-before-any-build: Ordering conflict discovery before any unrelated build.
Leaves to fail-fast-before-builds: The landed failFast signal.
Leaves to isolate-patch-refusal: Fork-scoped refusal.
Leaves to no-unrelated-floor-wait: The landed patched-fork no-advance path, which this part generalizes without reverting.
Leaves to refetch-stale-patch-branch: Re-fetching a stale cached patch branch.
Leaves to restore-unrelated-patch-warning: The warning when the broken fork has no floor entry.
Leaves to verify-patch-fixture-suite: Running the git-fixture test suite with a git that permits the store's core.hooksPath override.

Captured criteria:
c5: A host-wrapped tool call does not block waiting for another program's host-floor install, rebuild or advance, whether or not that other program is provided by a fork (e.g. flapboard does not wait for a pi rebuild).
c6: A targeted unit test, which fails if the call site joins the other program's Ensure, pins that the unrelated call returns while another non-fork program's floor rebuild is held.
````

### item-request-006590b594

**YOLO-JAIL-35 Config migration writes yolo-jail.jsonc.pre-migrate into repo root, leaving git status dirty**

Assignment: **Close-or-Defer** · proposed rank `r-90210` · census ordinal 35.

Migration-backup request is question-open although 39c0b4a41 already moved backups. Reconcile standing ruling and code before asking the owner to repeat a decision.

````text
Captured request:
Consumer Flapboard ticket: YOLO-JAIL-35-migration-backup-pollutes-repo-git (priority: normal, status: triaged)

In the `waykeeper` workspace, the `yolo-jail.jsonc` → `yolo-jail.toml` migration left `yolo-jail.jsonc.pre-migrate` untracked in the repository root:

```sh
$ git status --short
 D yolo-jail.jsonc
?? yolo-jail.jsonc.pre-migrate
?? yolo-jail.toml
```

## Impact
- Every commit in the workspace has to carefully avoid staging `yolo-jail.jsonc.pre-migrate`, and `git status` stays dirty until the user manually cleans up the backup file.

## Expected
Store migration backup files under `.yolo/` (which is already gitignored and protected by yolo-jail) rather than the tracked repository root.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-part-95f82d8364035238161649afce54d756bdae68ee3152eef020aab62e064d6991

**Host wrapper diagnostics on stderr only and silent when nothing changed**

Assignment: **Close-or-Defer** · proposed rank `r-90220` · census ordinal 36.

Host-wrapper diagnostics waits on owner [OQ-HWD1](../design/host-wrapper-diagnostics-silence.md#OQ-HWD1); preserve mandatory disclosures. Wrapper opt-out was previously shipped, so scope only the silence delta.

````text
Captured request:
Consumer Flapboard ticket: YOLO-JAIL-11-per-program-host-wrapper-optout (priority: normal, status: triaged)

## Context
`host_management = "own"` turns on `host_wrappers`. Adding the flapboard pack (program `flapboard`, via = "pack") put `~/.local/share/yolo-jail/bin/wrap/flapboard` ahead of `~/.local/bin/flapboard`, which `just deploy` installs as the host daemon/CLI binary. The first bare `flapboard projects` on the host then:
- built the pack's copy in a sealed jail and ran a full `yolo host apply`,
- printed about 40 lines (profile warnings, credential routing, render sync, leftover-file notices) around the actual output, which buries a tool meant for scripts and agents,
- ran the pack's build instead of the deployed daemon's binary, so CLI and daemon can come from different commits.

## Ask
- A per-program opt-out (for example `host_wrappers = { except = ["flapboard"] }`, or a pack-level `host = false` on `[[program]]`), since `host_wrappers = false` would also drop the claude/pi wrappers that carry Bedrock credentials.
- Wrapper diagnostics on stderr only, and silent when nothing changed.

Version: yolo-jail 0.21.0+286.g3b99602d1517, linux/x86_64


Part diagnostics: Host wrapper diagnostics on stderr only and silent when nothing changed

This part is responsible only for this share: Ensure host wrapper (`yolo host -- <bin>`) diagnostics are written to stderr only (never stdout) and are silent when nothing changed, so profile warnings, credential routing, render sync, and leftover-file notices do not bury the output of wrapped tools meant for scripts and agents. Note: `docs/reference/host-apply-staleness.md` already requires the host launch gate to write to stderr and stay silent when in sync, while `docs/reference/report-tiers.md` (`OQ-RO3` / P4) rules that launch disclosures are never suppressible; any suppression of disclosures may require an owner design ruling.
Leaves to opt-out: Per-program opt-out from host_wrappers (for example `host_wrappers = { except = ["flapboard"] }`, or a pack-level `host = false` on `[[program]]`).

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-part-a0d213894dde28823a1238a28dc3e29e101ddb9fd7b3f4615d40dcbf37f792ac

**YOLO-JAIL-32 Provide dedicated non-btrfs Tier-2 local scratch mount (TILLR_SCRATCH_DIR)**

Assignment: **Close-or-Defer** · proposed rank `r-90230` · census ordinal 38.

Tier-2 scratch split has conflicting ownership/rulings although scratch_dir shipped in 610f3fc3b. Reconcile source [OQ-T2](../design/tier2-local-scratch-mount.md#OQ-T2S2)S1/2 and any ionice/control residual.

````text
Captured request:
Consumer Flapboard ticket: YOLO-JAIL-32-tier2-local-scratch-mount-and (priority: normal, status: triaged)

During our btrfs metadata-lock investigation with @sysadmin (TILLR-86), we implemented a 3-tier storage architecture across tillr (Tier 1 tmpfs for throwaway scratch/detached pools, Tier 2 local fast scratch that survives jail restarts for warm lane worktree pools / preserved deps / shared language caches / logs, Tier 3 backed-up workspace for .git and state.db).

Two jail environment gaps we hit:
1. **No dedicated non-btrfs Tier-2 scratch mount:** Without a separate local scratch filesystem (e.g. XFS/ext4/unbacked subvolume exposed via `TILLR_SCRATCH_DIR`), Tier-2 warm lane worktrees still fall back to backed-up workspace btrfs, so 20-lane bursts still contend on `btrfs_tree_read_lock_nested`.
2. **`ionice` is not installed in the jail image:** Background cleanup/pruning tasks can use `nice -n 19` but cannot lower I/O priority with `ionice -c3`.


Part tier2-scratch-mount: [YOLO-JAIL-32] Provide dedicated non-btrfs Tier-2 local scratch mount (TILLR_SCRATCH_DIR)

This part is responsible only for this share: Gap 1 from YOLO-JAIL-32: provide a dedicated non-btrfs Tier-2 local scratch filesystem mount that survives jail restarts (e.g. XFS/ext4/unbacked subvolume exposed via TILLR_SCRATCH_DIR) so Tier-2 warm lane worktrees do not fall back to backed-up workspace btrfs and contend on btrfs_tree_read_lock_nested.
Leaves to jail-ionice: Installing ionice in the jail image so background cleanup/pruning tasks can lower I/O priority with ionice -c3.

Captured criteria:
c1: The change does what the request's words ask, and nothing the words do not ask for is changed.
c2: The change is verified the way this repository's rules require for its kind: new or changed behavior has a test in the same commit, and each changed Markdown document passes `uvx vantage-check` on that file.
c3: No `<!-- tillr: item … -->` comment is added, edited or relied on: the item finishes with no document block.
c4: Nothing only the owner can decide is guessed: such a decision is left to the owner, with a question and its options, not settled in the change.
````

### item-design-plans-backlog

**Backlog : the one implementable list**

Assignment: **Close-or-Defer** · proposed rank `r-90520` · census ordinal 101.

Backlog umbrella holds [OQ-BK1](BACKLOG.md#OQ-BK1)/BK2/BK3/S4/E4. Route each source question; never turn the whole backlog into a release blocker.

[Owning source](BACKLOG.md).

### item-design-research-macos-backend-performance

**Is macos-user faster than Apple Container? What the sources say, and a benchmark to find out**

Assignment: **Close-or-Defer** · proposed rank `r-90540` · census ordinal 113.

Mac performance wording question [OQ-MB2](../research/macos-backend-performance.md#OQ-MB2) plus native measurement waits. Keep distinct from config-migration [OQ-MB2](../research/macos-backend-performance.md#OQ-MB2): question IDs are document-scoped.

[Owning source](../research/macos-backend-performance.md).

### item-design-good-citizen-storage-management

**Route good-citizen storage management design into build items**

Assignment: **Close-or-Defer** · proposed rank `r-90570` · census ordinal 123.

GSM1-3 rulings already recorded in 5ad782f96. Reconcile conflict/fence and expand actual storage plan; not a fresh owner decision by assumption.

[Owning source](../design/good-citizen-storage-management.md#route-good-citizen-storage-management-design-into-build-items).

### item-design-design-resource-groups

**Owner-managed resource groups can bound combined workspace work only when placement and enforcement are proven**

Assignment: **Close-or-Defer** · proposed rank `r-90590` · census ordinal 128.

Resource-groups conflict-owner is a mechanical conflict (2/2 workflow nodes passed), not proof of an unresolved policy question. The final conditions projection also records TILLR-37 (stale objector_head_sha conflict loop), with rulings already on main. Route the exact tooling conflict and preserve native enforcement witnesses; do not reask settled policy.

[Owning source](../design/resource-groups.md).

### item-design-per-side-shadow-mounts

**Route per-side shadow mount design into build items**

Assignment: **Close-or-Defer** · proposed rank `r-90600` · census ordinal 132.

PSM1 ruling already recorded in 5ad782f96. Resolve held conflict and preserve plan expansion, not another owner vote.

[Owning source](../design/per-side-shadow-mounts.md#route-per-side-shadow-mount-design-into-build-items).

### item-design-jit-pack-resolution

**Route JIT pack resolution design into build items**

Assignment: **Close-or-Defer** · proposed rank `r-90610` · census ordinal 133.

Genuine [OQ-JPR1](../design/jit-pack-resolution.md#OQ-JPR1) (offline diagnostics versus bounded JIT fetch) remains open; canonical design item.

[Owning source](../design/jit-pack-resolution.md#route-jit-pack-resolution-design-into-build-items).

### item-design-design-zero-restart-live-operation

**Zero-restart live operation: auditing every broker, config key, permission, and mount**

Assignment: **Close-or-Defer** · proposed rank `r-90650` · census ordinal 138.

Genuine [OQ-ZRL1](../design/zero-restart-live-operation.md#OQ-ZRL1)-3 remain open; zero-restart audit is unsized, not a near-term release commitment.

[Owning source](../design/zero-restart-live-operation.md).

### item-agent-bundled-connector-filtering-design

**Route connector-filtering rulings into vendor measurements and build items**

Assignment: **Close-or-Defer** · proposed rank `r-90740` · census ordinal 193.

Genuine [OQ-CF1](../design/agent-bundled-connector-filtering.md#OQ-CF1)-3 remain open and vendor controls are unmeasured. Missing run link is separate tooling debt, not permission to decide connector policy.

[Owning source](../design/agent-bundled-connector-filtering.md#route-connector-filtering-rulings-into-vendor-measurements-and-build-items).

### item-design-design-config-migration-backup-location

**Where `yolo config migrate` keeps workspace backups: beside the file or under `.yolo/`**

Assignment: **Close-or-Defer** · proposed rank `r-90760` · census ordinal 197.

Source still declares [OQ-MB1](../design/config-migration-backup-location.md#OQ-MB1)/2 while migration code landed in 39c0b4a41. Reconcile stale source/standing ruling first; ask only an actual remaining policy question.

[Owning source](../design/config-migration-backup-location.md).

### item-design-design-host-wrapper-diagnostics-silence

**Host wrapper diagnostics: silence on unchanged launches vs. [OQ-RO3](../reference/report-tiers.md#why-its-this-way)**

Assignment: **Close-or-Defer** · proposed rank `r-90770` · census ordinal 198.

Genuine [OQ-HWD1](../design/host-wrapper-diagnostics-silence.md#OQ-HWD1) remains open (silence versus mandatory trust disclosures).

[Owning source](../design/host-wrapper-diagnostics-silence.md).

### item-design-design-tier2-local-scratch-mount

**Restart-surviving non-btrfs Tier-2 local scratch mount (`YOLO-JAIL-32`)**

Assignment: **Close-or-Defer** · proposed rank `r-90780` · census ordinal 199.

Source [OQ-T2](../design/tier2-local-scratch-mount.md#OQ-T2S2)S1/2 remain open despite scratch_dir implementation 610f3fc3b. Reconcile old question framing and unfinished placement/control requirements first.

[Owning source](../design/tier2-local-scratch-mount.md).

### item-design-research-macos-keychain-session

**Breaking the security-session chain that `sudo -u _yolojail` keeps: why it holds, how to re-verify it, and every way to cut it**

Assignment: **Close-or-Defer** · proposed rank `r-90820` · census ordinal 222.

Mac security-session experiments require owner approval ([OQ-KS1](../research/macos-keychain-session.md#OQ-KS1)-9); keep them external/parked, not an automated build lane.

[Owning source](../research/macos-keychain-session.md).

## Reference graduations

13 records. Reconciliation only; retain residual criteria and obtain evidence before closure.

### item-graduate-reference-config-project-config

**Graduate yolo's own config: a project's file**

Assignment: **Close-or-Defer** · proposed rank `r-90350` · census ordinal 75.

Reference graduation/reconciliation, not a product feature. Verify current frontmatter and source absorption; retain any named native witness in the source and external-wait ledger before closure.

[Owning source](../reference/config/project-config.md).

### item-graduate-reference-program-delivery-rulings

**Graduate Program delivery: why it is this way**

Assignment: **Close-or-Defer** · proposed rank `r-90360` · census ordinal 76.

Reference graduation/reconciliation, not a product feature. Verify current frontmatter and source absorption; retain any named native witness in the source and external-wait ledger before closure.

[Owning source](../reference/program-delivery/rulings.md).

### item-graduate-reference-named-setups

**Graduate Named setups : one name chooses every wall**

Assignment: **Close-or-Defer** · proposed rank `r-90370` · census ordinal 77.

Reference graduation/reconciliation, not a product feature. Verify current frontmatter and source absorption; retain any named native witness in the source and external-wait ledger before closure.

[Owning source](../reference/named-setups.md).

### item-graduate-reference-copilot-native-networking

**Graduate GitHub Copilot CLI native TLS under macOS keychain isolation**

Assignment: **Close-or-Defer** · proposed rank `r-90380` · census ordinal 78.

Reference graduation/reconciliation, not a product feature. Verify current frontmatter and source absorption; retain any named native witness in the source and external-wait ledger before closure.

[Owning source](../reference/copilot-native-networking.md).

### item-graduate-reference-mac-actions-runner

**Graduate Apple Container CI runner : self-hosted arm64 Mac setup and launchd dispatcher**

Assignment: **Close-or-Defer** · proposed rank `r-90390` · census ordinal 79.

Reference graduation/reconciliation, not a product feature. Verify current frontmatter and source absorption; retain any named native witness in the source and external-wait ledger before closure.

[Owning source](../reference/mac-actions-runner.md).

### item-graduate-reference-backend-parity

**Graduate Backend parity : the setup census, the six dispositions, and applied-state briefings**

Assignment: **Close-or-Defer** · proposed rank `r-90400` · census ordinal 80.

Reference graduation/reconciliation, not a product feature. Verify current frontmatter and source absorption; retain any named native witness in the source and external-wait ledger before closure.

[Owning source](../reference/backend-parity.md).

### item-graduate-reference-central-yolo-watcher

**Graduate What a central yolo watcher would buy, and why the answer is mostly a scheduler**

Assignment: **Close-or-Defer** · proposed rank `r-90410` · census ordinal 81.

Reference graduation/reconciliation, not a product feature. Verify current frontmatter and source absorption; retain any named native witness in the source and external-wait ledger before closure.

[Owning source](../reference/central-yolo-watcher.md).

### item-graduate-reference-macos-user-privilege-lifecycle

**Graduate macos-user privilege lifecycle : passwordless startup through one run-as rule**

Assignment: **Close-or-Defer** · proposed rank `r-90420` · census ordinal 82.

Reference graduation/reconciliation, not a product feature. Verify current frontmatter and source absorption; retain any named native witness in the source and external-wait ledger before closure.

[Owning source](../reference/macos-user-privilege-lifecycle.md).

### item-graduate-reference-github-write-approval

**Graduate GitHub write approval : exact Allow once through the host broker and request store**

Assignment: **Close-or-Defer** · proposed rank `r-90430` · census ordinal 83.

Reference graduation/reconciliation, not a product feature. Verify current frontmatter and source absorption; retain any named native witness in the source and external-wait ledger before closure.

[Owning source](../reference/github-write-approval.md).

### item-graduate-reference-host-daemon-ownership

**Graduate Host-side daemon ownership: one daemon per jail**

Assignment: **Close-or-Defer** · proposed rank `r-90440` · census ordinal 84.

Reference graduation/reconciliation, not a product feature. Verify current frontmatter and source absorption; retain any named native witness in the source and external-wait ledger before closure.

[Owning source](../reference/host-daemon-ownership.md).

### item-graduate-reference-gpu-graphics

**Graduate Container graphics driver tree : exposing Nix driver outputs at /run/opengl-driver**

Assignment: **Close-or-Defer** · proposed rank `r-90510` · census ordinal 91.

Reference graduation/reconciliation, not a product feature. Verify current frontmatter and source absorption; retain any named native witness in the source and external-wait ledger before closure.

[Owning source](../reference/gpu-graphics.md).

### item-graduate-reference-local-pack-clones

**Graduate Every launch checks the latest, and a pack's own clone can be the copy that runs**

Assignment: **Close-or-Defer** · proposed rank `r-90840` · census ordinal 237.

Reference graduation/reconciliation, not a product feature. Verify current frontmatter and source absorption; retain any named native witness in the source and external-wait ledger before closure.

[Owning source](../reference/local-pack-clones.md).

### item-graduate-reference-managed-mcp-sign-in-coverage

**Graduate Managed MCP sign-in: synthetic acceptance coverage**

Assignment: **Close-or-Defer** · proposed rank `r-90850` · census ordinal 238.

Reference graduation/reconciliation, not a product feature. Verify current frontmatter and source absorption; retain any named native witness in the source and external-wait ledger before closure.

[Owning source](../reference/managed-mcp-sign-in-coverage.md).

## Previous roadmap packet coverage

All 146 packets are preserved below with their original bodies as literal evidence and working source links beside them. This includes the shipped-history context removed from the active roadmap and all nested clauses. Use the disposition, not old copied lifecycle wording, to choose remaining work.

### R001

v0.24.0: JIT launch convergence/readiness/deselection and reference (#92-95). GC primitives already landed; do not count them twice.

````text
1. [JIT host launches and independent host-build GC (`JHL-D1`–`JHL-D5`)](../design/jit-host-launches.md) — `DECIDED` (owner priority pull-up; [OQ-JHL1](../design/jit-host-launches.md#OQ-JHL1) ruled 2026-12-18; `JHL-D4` core `.lease` `flock`, `PruneHostFloorLeased`/`PruneHostTreesLeased`, and store-GC/housekeeping family wiring landed in `9103fa1fd`, `8e495fb55`, and `859ca43a9`). Under `host_management = "own"`, replace `hostApplyGate`'s all-or-nothing `BlockingDecisions()` skip with per-kind convergence so `yolo host -- <cmd>` refreshes non-blocked host surfaces and patched extensions (including `~/.pi/agent/yolo-patched/...`) inline without `yolo host apply --assert`, retires dropped-pack outputs directly, decouples deselected `host_floor` reconciliation (`Floor.Reconcile`) into `yolo prune`/auto-GC/housekeeping, and narrows `hostReadinessAct` to lazy JIT while keeping all selected commands available on demand for first-use install or update via wrappers/launchers. Ready to execute as the four build items in [§7 of the design](../design/jit-host-launches.md#7-next-step--settle-and-cut-into-build-items) (Tasks `t1`–`t4` in [the companion implementation plan](../design/jit-host-launches-plan.md)).
````

Sources: [JIT host launches and independent host-build GC (`JHL-D1`–`JHL-D5`)](../design/jit-host-launches.md); [OQ-JHL1](../design/jit-host-launches.md#OQ-JHL1); [§7 of the design](../design/jit-host-launches.md#7-build-record-and-hand-off); [the companion implementation plan](../design/jit-host-launches-plan.md).

### R002

v0.24.0: three genuine HCH build slices (#23-25). definition-sync-failed is a sync problem, not proof these slices are duplicates or landed.

````text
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
````

Sources: [Goldfish host-command checker and heuristic loophole discovery (`HCH-D1`–`HCH-D8`)](../design/host-command-checker.md); [§7 Queue hand-off](../design/host-command-checker.md#7-queue-hand-off); [the companion implementation plan](../design/host-command-checker-plan.md).

### R003

v0.25.0: core is on main; retain four parity/test/integration/docs closures (#96-99).

````text
3. [Pack-free, workspace-scoped HTTP auth proxies (`PFHP-D1`–`PFHP-D8`)](../design/pack-free-http-proxy.md) — let users declare workspace-scoped `[http_proxy.<name>]` entries directly in `~/.config/yolo-jail/config.toml` reusing `internal/httpauthproxy/` without authoring a custom pack; [OQ-PFHP1](../design/pack-free-http-proxy.md#OQ-PFHP1) and [OQ-PFHP2](../design/pack-free-http-proxy.md#OQ-PFHP2) are settled (`024543f57`), core config/validation/runtime/status landed (`91b28deff`), and remaining Apple Container parity, launch-gate/CLI tests, real-jail integration tests, and reference docs are ready to execute as Tasks `t1`–`t4` in [the companion implementation plan](../design/pack-free-http-proxy-plan.md).
````

Sources: [Pack-free, workspace-scoped HTTP auth proxies (`PFHP-D1`–`PFHP-D8`)](../design/pack-free-http-proxy.md); [OQ-PFHP1](../design/pack-free-http-proxy.md#OQ-PFHP1); [OQ-PFHP2](../design/pack-free-http-proxy.md#OQ-PFHP2); [the companion implementation plan](../design/pack-free-http-proxy-plan.md).

### R004

Later: paired grants, external pack adoption and upstream Flapboard receiver acceptance. Settled FBP1-3 must not be reopened merely because a conflict-owner hold persists.

````text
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
````

Sources: [Flapboard project representation and adoption](../design/flapboard-transparent-proxy-handoff.md); [setup-scoped env reference](../reference/setup-scoped-env.md); [generic proxy contract](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack); [OQ-FBP1](../design/flapboard-transparent-proxy-handoff.md#OQ-FBP1); [OQ-FBP3](../design/flapboard-transparent-proxy-handoff.md#OQ-FBP3); [fetched-pack delivery and host installation advice](BACKLOG.md#fetched-pack-acceptance); [proxy and scoped environment design](../design/flapboard-auth-loophole-and-setup-scoped-env.md); [its implementation plan](../design/flapboard-auth-loophole-and-setup-scoped-env-plan.md).

### R005

Close shipped host-sharing modes/refresh in dcec63049/c856363b3 after reconciliation. Later only for the explicitly optional config-only shim and any unmet status/disclosure acceptance; no new umbrella feature.

````text
5. **Host-sharing modes, evergreen staging, optional config-only shim.** Name the three ways a pack program reaches the host in one place (`yolo config-ref`, `yolo check`, `yolo host`): not shared, shared without a shim (the binary is staged on the host PATH and called directly), and shared with a shim (`exec yolo host -- bin`, which injects `[env.set]`). State the trade-offs in plain words: per-call startup cost, env injection, shadowing a host tool, update behavior, and host breakage when yolo is unhealthy. `yolo check` and `yolo host status` report, per program, the mode in effect and why (manifest flag, user map, or default), and flag a stale shim. Every jail launch refreshes the staged binary for shared-without-shim programs, replacing it atomically and keeping the previous binary when a build fails, so `yolo host apply` stops being the only update point. Do not build a thin always-current shim. An opt-in, default-off shim that only injects configuration and then execs the staged binary is a later slice; its design question is how it reads config cheaply. Done when a fresh agent reading only `yolo --help` and `config-ref` picks the right mode for a new pack program.
````

### R006

Later: dynamic subscription model discovery (#276). Includes client_version/cache/last-good/wire_id and both host/jail selectors; do not confuse a functioning static picker with discovery completion.

````text
6. **Discover the subscription model catalog instead of declaring it.** Build the `openai-codex` list from the subscription endpoint's own model list, using the broker token, at jail start or from a short cache, and take display name, visibility, context window and maximum window from the response. Resolve the `client_version` the endpoint requires without a local codex, from the npm `latest` tag cached with a last-good fallback, because a stale version silently hides new models. The pack keeps only what discovery cannot supply (aliases, descriptions, ordering); a user entry still overrides per alias. When the endpoint or token is unavailable, keep the last discovered list, not the built-in one, and say so in `yolo check`. Confirm or drop the 1M variants, which exceed the endpoint's stated maximum, and apply the same treatment to any other hand-shipped subscription catalog. This revisits the declared-list ruling for this one provider because the list went stale within weeks. Carry flattened `wire_id` through the Codex selector and registration path, preserve normal and `[1m]` rows plus allowlist enforcement, and cover both host-native and jail paths in [the selector wire-alias acceptance](BACKLOG.md#codex-selector-wire-aliases).
````

Sources: [the selector wire-alias acceptance](BACKLOG.md#codex-selector-wire-aliases).

### R007

Split: v0.25.0 owns GS sign-in and bounded GME/browser closure; Later owns unsized queued actions, external-tool filtering and connector controls. Nested five clauses remain visible below; this is an umbrella, not a sixth independent feature.

````text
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
````

Sources: [`deferred-queued-mcp-actions.md`](../design/deferred-queued-mcp-actions.md); [OQ-QMA1](../design/deferred-queued-mcp-actions.md#OQ-QMA1); [OQ-QMA2](../design/deferred-queued-mcp-actions.md#OQ-QMA2); [Generalized host-side service sign-in : remaining slices (`t1`–`t5`)](../design/generalized-service-sign-in-plan.md); [`OQ-GS2`](../design/generalized-service-sign-in.md#OQ-GS2); [`OQ-GS2`](../design/generalized-service-sign-in.md#OQ-GS2); [`external-tool-filtering.md`](../design/external-tool-filtering.md); [OQ-EF1](../design/external-tool-filtering.md#OQ-EF1); [OQ-EF5](../design/external-tool-filtering.md#OQ-EF5).

### R008

v0.25.0 owns browser/proxy items #110-111; any opt-in in-jail doorway not covered by those criteria is a Later, unsized roadmap-only residual. Do not claim the whole GME design done.

````text
8. [Generic MCP form and URL elicitation (`GME-D1`–`GME-D10`)](../design/generic-mcp-elicitation.md) — broker/CLI/toast elicitation lifecycle landed (`764f7d0fb`, `90f22cd9c`, `735a3b790`, `9f7e84026`); browser approval queue UI, generic host-side MCP proxy for server-initiated `elicitation/create`, and opt-in in-jail client doorway remain open.
````

Sources: [Generic MCP form and URL elicitation (`GME-D1`–`GME-D10`)](../design/generic-mcp-elicitation.md).

### R009

Later/external: remaining macos-user parity, performance, Keychain and native TLS witnesses. Existing default and nix-progress work are historical, not new scope.

````text
9. [First-class macOS non-VM setups](../design/macos-user-model.md) — `seatbelt-self` Mac default ([OQ-SU4](../reference/named-setups.md#OQ-SU4), `2be2834f6`) and nix materialization progress/timeout disclosures (`MNP-D1`–`MNP-D4`, `47810a0b9`, `4cd5a15d7`) landed; finish remaining `seatbelt-self` and `seatbelt-yolo-account` performance, keychain, and TLS work across [the macos-user plan](../design/macos-user-model-plan.md), [macOS no-VM direction](../reference/macos-no-vm-direction.md), [macOS backend performance](../research/macos-backend-performance.md#8-results), [Claude's sign-ins in macOS Keychain at `yolo host`](../design/claude-keychain-at-host.md#3-the-design), [keychain from a jail](../design/keychain-from-a-jail.md), and [native TLS under macos-user](../reference/macos-native-tls.md).
````

Sources: [First-class macOS non-VM setups](../design/macos-user-model.md); [OQ-SU4](../reference/named-setups.md#OQ-SU4); [the macos-user plan](../design/macos-user-model-plan.md); [macOS no-VM direction](../reference/macos-no-vm-direction.md); [macOS backend performance](../research/macos-backend-performance.md#8-results); [Claude's sign-ins in macOS Keychain at `yolo host`](../design/claude-keychain-at-host.md#3-the-design); [keychain from a jail](../design/keychain-from-a-jail.md); [native TLS under macos-user](../reference/macos-native-tls.md).

### R010

v0.24.0 takes only the explicit host-check/slot and lean-build slices. Later: DU matrix/docs, boot-cache work, concurrent startup DAG and cold build-jail image delivery. A multi-design umbrella is not a sized release item.

````text
10. [Dependency update lifecycle, startup budgets, and caching (`DU-D1`–`DU-D8`)](../design/dependency-update-lifecycle.md#7-decision-ledger) —
    `CH-D4` (`42aad8df7`), `HLC-D2` (`6dbef60d7`), `FBD-D1`/`FBD-D4` (`cd1963c5a`), and `CBT-D3`/`CBT-D4`/`CBT-D6`–`CBT-D8` (`9939e3623`) landed. Review the [pending dependency updates](BACKLOG.md#dependency-review) separately from the automation; build remaining `DU-D1`–`DU-D8` matrix/docs and remaining startup-perf slices across [copier cache & housekeeping handoff](../design/copier-cache-and-housekeeping-handoff.md), [host launch coalescing](../design/host-launch-coalescing.md), [fork-build dedup & git churn](../design/fork-build-dedup-and-git-churn.md), and [container boot & teardown perf](../design/container-boot-and-teardown-perf.md). Remove the serial cold image path from sealed build jails and reconcile their image with the parent launch: a new pack-tree build spent 4m03 of 4m22 on jail image, copier, and 3.2 GB layer work before a tiny Go compile, while a workspace `packages:` entry made the parent and build jail request different images sharing 90 layers. [The cold build-jail image work](BACKLOG.md#build-jail-image-delivery) owns the measurements, first stops, and fixture requirements.
````

Sources: [Dependency update lifecycle, startup budgets, and caching (`DU-D1`–`DU-D8`)](../design/dependency-update-lifecycle.md#7-decision-ledger); [pending dependency updates](BACKLOG.md#dependency-review); [copier cache & housekeeping handoff](../design/copier-cache-and-housekeeping-handoff.md); [host launch coalescing](../design/host-launch-coalescing.md); [fork-build dedup & git churn](../design/fork-build-dedup-and-git-churn.md); [container boot & teardown perf](../design/container-boot-and-teardown-perf.md); [The cold build-jail image work](BACKLOG.md#build-jail-image-delivery).

### R011

Close/reconcile landed BGC wiring and stale prerequisite records (#32/#122/#268/#269). v0.24.0 retains only newer capture/cache/pack-tree policy and unified acceptance deltas (#30/#31/#33/#274).

**Historical excerpt note (graduated 2026-12-22):** All `BGC-D1`–`BGC-D7` work is built (`854db3af9`, `cb5a57df5`, `8e495fb55`, `859ca43a9`, `37738f6d5`) — the fenced snapshot below preserves the earlier roadmap wording (including its superseded "execute remaining `BGC-D2`–`BGC-D7` tasks" instruction and retired `../design/bounded-pack-and-snapshot-gc*.md` paths). For the current evergreen reference, see [Bounded store garbage collection (`BGC-D1`–`BGC-D7`)](../reference/bounded-pack-and-snapshot-gc/README.md#why-its-this-way).

````text
11. [Bounded keep-N and age-based GC for pack trees, host snapshots, and global store state (`BGC-D1`–`BGC-D7`)](../design/bounded-pack-and-snapshot-gc.md#6-decision-ledger) —
    `BGC-D1` (`854db3af9`) landed; execute remaining `BGC-D2`–`BGC-D7` tasks in [the companion plan](../design/bounded-pack-and-snapshot-gc-plan.md) for `host-floor/programs`, `host-trees`, intra-`<cname>` stale staging sweeps, `skill-imports/` compaction/orphan cleanup, and unified `yolo prune` wiring, coordinated with [good-citizen storage management](../design/good-citizen-storage-management.md) and [avoiding redundant pack trees](BACKLOG.md#pack-copy-volume).
````

Sources: [Bounded store garbage collection (`BGC-D1`–`BGC-D7`)](../reference/bounded-pack-and-snapshot-gc/README.md#why-its-this-way); [good-citizen storage management](../design/good-citizen-storage-management.md); [avoiding redundant pack trees](BACKLOG.md#pack-copy-volume).

### R012

Later: promote the settled GSM1-3 plan, safe durable tooling, cache-tier policy, host storage sweep, automatic Nix GC/root expiry. The roadmap's waits-on-owner wording is stale: 5ad782f96 recorded rulings.

````text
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
````

Sources: [Good-citizen storage tiering, cache bounds, shadow visibility, and `.yolo/durable` cleanup (`GSM-D1`–`GSM-D9`)](../design/good-citizen-storage-management.md); [OQ-GSM1](../design/good-citizen-storage-management.md#OQ-GSM1); [OQ-GSM2](../design/good-citizen-storage-management.md#OQ-GSM2); [OQ-GSM3](../design/good-citizen-storage-management.md#OQ-GSM3); [the companion plan seed](../design/good-citizen-storage-management-plan.md); [host storage sweep and alert checks](BACKLOG.md#host-storage-sweep).

### R013

Close-or-Defer ruling reconciliation for already-shipped scratch_dir; Later for in-jail Tier-2 moves/control, placement and ionice. Do not close the whole row because the mount exists.

````text
13. **In-jail Tier 2 cold-storage control and non-btrfs local scratch (`ionice`) for workspace artifacts**: `scratch_dir` Tier-2 local scratch mount landed (`610f3fc3b`); give workspace agents direct, safe control to move cold multi-GiB artifacts between Tier 1 (`$YOLO_DURABLE_DIR`) and Tier 2 cold storage without manual host relocation, plus `ionice` inside the jail, coordinated with [good-citizen storage management](../design/good-citizen-storage-management.md) and [shared data artifacts](../design/shared-data-artifacts.md).
````

Sources: [good-citizen storage management](../design/good-citizen-storage-management.md); [shared data artifacts](../design/shared-data-artifacts.md).

### R014

Later, roadmap-only work packet: session-history taxonomy, backup-friendly root, CACHEDIR.TAG/.nobackup and large durable-blob placement. No direct source-key queue match proves neither completion nor absence of equivalent intake.

````text
14. **Isolate agent session histories from regeneratable `.yolo/` state and tier large durable blobs**: establish an authoritative taxonomy separating irreplaceable agent session histories from regeneratable binaries, caches, and setup state inside `.yolo/`, move session histories into a dedicated backup-friendly root, auto-tag regeneratable subdirs with `CACHEDIR.TAG` / `.nobackup`, and route multi-GiB `.yolo/durable/` blobs (such as VM disk images) to Tier 2 storage, coordinated with [good-citizen storage management](../design/good-citizen-storage-management.md) and in-jail Tier 2 cold-storage control. Verify [Pi recording and child-session retention](BACKLOG.md#pi-recording) before moving or reclaiming agent state.
````

Sources: [good-citizen storage management](../design/good-citizen-storage-management.md); [Pi recording and child-session retention](BACKLOG.md#pi-recording).

### R015

Later: resource awareness, pressure and supported limits. yolo-ps --self is the shipped foundation, not evidence of the full CPU/RAM/disk/IO/network framework.

````text
15. **In-jail agent resource awareness, allocation pressure, and optional hard limits**: `yolo-ps --self` landed (`8ab1e7f90`); give a running jail agent a live view of CPU, RAM, disk/storage, I/O, and network consumption with honest per-setup capability reporting, paired with an allocation/pressure framework and optional hard limits where enforcement is supported; coordinates with [resource groups](../design/resource-groups.md) and [good-citizen storage management](../design/good-citizen-storage-management.md).
````

Sources: [resource groups](../design/resource-groups.md); [good-citizen storage management](../design/good-citizen-storage-management.md).

### R016

Split thirteen explicit subactions: v0.24.0 host-floor isolation and fresh-skills timing; Later for trace quarantine, Nix failures, builder endpoint registration, rebuild/authority/mount presentation, installer timeout, phase readout, credential-fixture atomic replacement, cross-ext4 unpack and sealed image-paste exclusions. Reconcile overlaps with concrete defects, but retain every residual below.

````text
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
````

Sources: [launch diagnostics](BACKLOG.md#launch-diagnostics); [launch diagnostics](BACKLOG.md#launch-diagnostics); [launch diagnostics](BACKLOG.md#launch-diagnostics); [launch feedback and config authority](BACKLOG.md#launch-feedback-and-config-authority); [launch feedback and config authority](BACKLOG.md#launch-feedback-and-config-authority); [launch feedback and config authority](BACKLOG.md#launch-feedback-and-config-authority); [launch feedback and config authority](BACKLOG.md#launch-feedback-and-config-authority); [launch feedback and config authority](BACKLOG.md#launch-feedback-and-config-authority); [the build progress readout](BACKLOG.md#build-progress-readout).

### R017

v0.23.0: current-tip lint-ci/test-fast proof after the now-landed lint/config fixture repairs. Later: additional test/build cost reductions and race attribution. Existing batching e6362d5a4/e16919f28 and new repairs f83a94594/70a227358/5b974f71b are landed; closure still does not prove all current gates are green.

````text
17. **Gate and `test-fast` performance.** Count repeated `cmd/yolo` builds in
    `internal/callbroker` and the short integration suite before sharing compiled binaries.
    Keep mutable fixtures private. Reproduce `TestRunPhase1AndPreLockSpansWithoutDuplicates`
    under the race detector in `internal/cli/run` and distinguish CPU starvation from a blocked wait.
    Use the [verification comparison](BACKLOG.md#verification-cost) to decide which work can
    be skipped. Keep the full landing checks until an alternative proves equivalent coverage.
````

Sources: [verification comparison](BACKLOG.md#verification-cost).

### R018

Close as landed: b4187d6aa trimmed AGENTS.md. Do not schedule a second briefing-diet rewrite without a new measured gap.

````text
18. **Briefing diet: trim repo root `AGENTS.md`**: shrink `/workspace/AGENTS.md` using `managing-briefings` discipline by moving subsystem-specific traps and reference tables into on-demand `docs/` files while keeping always-needed invariants and pointers compact.
````

### R019

Later: public-repository refusal/advice plan (#129); GPR1 is settled Option A, not an open owner dependency.

````text
19. [GitHub broker read-only view for uncreated or public repositories (`GPR-D1`–`GPR-D3`)](../design/github-broker-public-repo-view.md) —
    keep host GitHub credentials strictly inside the approved repository scope, document the boundary and
    unauthenticated `https://api.github.com/repos/<owner>/<repo>` public-check path in `yolo-gh`, and keep
    `github-broker` strictly scope-fenced without an anonymous host REST fallback
    ([OQ-GPR1](../design/github-broker-public-repo-view.md#OQ-GPR1) settled under Option A). Update
    out-of-scope read-only refusals, including legacy missing-read-grant cases, to point to the public REST
    check alongside `yolo request repos`, then expand
    [the companion plan seed](../design/github-broker-public-repo-view-plan.md).
````

Sources: [GitHub broker read-only view for uncreated or public repositories (`GPR-D1`–`GPR-D3`)](../design/github-broker-public-repo-view.md); [OQ-GPR1](../design/github-broker-public-repo-view.md#OQ-GPR1); [the companion plan seed](../design/github-broker-public-repo-view-plan.md).

### R020

Later: concurrent startup DAG (#66/#130/#131). Retry/design churn and real lock/refusal precedence make it unsuitable for a tight v0.23.0 or the bounded v0.24.0 batch.

````text
20. [Overlap independent host launch phases in a concurrent startup DAG (`DAG-D1`–`DAG-D7`)](../design/concurrent-startup-dag.md) — `DECIDED` (designer decisions from 2026-12-11, reversible by the owner): replace serial host launch preparation and ad-hoc goroutines (`imageprewarm.go`, inline `miseDone`) in `internal/cli/run` with a declarative concurrent DAG overlapping pre-staging probes/pack refreshes (Region A) and fresh-launch fork builds, jail-prefix resolution, image loading, and mise-store resolution (Region B) while preserving refusal precedence, deterministic output order, `InterruptScope` Ctrl-C cancellation, lock hierarchy, and `host-perf.log` spans. Ready to build the three queue hand-off items in [§7 Queue hand-off](../design/concurrent-startup-dag.md#7-queue-hand-off).
````

Sources: [Overlap independent host launch phases in a concurrent startup DAG (`DAG-D1`–`DAG-D7`)](../design/concurrent-startup-dag.md); [§7 Queue hand-off](../design/concurrent-startup-dag.md#7-queue-hand-off).

### R021

Close-or-Defer source/conflict reconciliation, then Later plan expansion. PSM1 is settled in 5ad782f96; do not wait for it again.

````text
21. [Empty per-side shadow mounts on repo migration (`PSM-D1`–`PSM-D3`)](../design/per-side-shadow-mounts.md) —
    document in-session `Device or resource busy` (`EBUSY`) on `rm -rf .venv` / `node_modules` inside running
    container jails (no runtime unmount) and settle whether default `.venv` and `node_modules` shadow mounts
    stay unconditional, gate on workspace manifests and non-empty directories at launch, or gain a config
    opt-out; waits on owner ruling for [OQ-PSM1](../design/per-side-shadow-mounts.md#OQ-PSM1) before expanding
    [the companion plan seed](../design/per-side-shadow-mounts-plan.md).
````

Sources: [Empty per-side shadow mounts on repo migration (`PSM-D1`–`PSM-D3`)](../design/per-side-shadow-mounts.md); [OQ-PSM1](../design/per-side-shadow-mounts.md#OQ-PSM1); [the companion plan seed](../design/per-side-shadow-mounts-plan.md).

### R022

Close-or-Defer owner packet: genuine JPR1 still open (#133 canonical, #255 duplicate). Later implementation only after the diagnostic side-effect contract is settled.

````text
22. [JIT pack resolution — eliminating every requirement for `yolo pack install` (`JPR-R1`, `JPR-D1`–`JPR-D7`)](../design/jit-pack-resolution.md) — eliminate every call site, broker refusal, and loophole-binary fetch gate that requires running `yolo pack install` while keeping `yolo pack install` useful ad hoc; waits on owner ruling for [OQ-JPR1](../design/jit-pack-resolution.md#OQ-JPR1) before expanding [the companion plan seed](../design/jit-pack-resolution-plan.md).
````

Sources: [JIT pack resolution : eliminating every requirement for `yolo pack install` (`JPR-R1`, `JPR-D1`–`JPR-D7`)](../design/jit-pack-resolution.md); [OQ-JPR1](../design/jit-pack-resolution.md#OQ-JPR1); [the companion plan seed](../design/jit-pack-resolution-plan.md).

### R023

v0.25.0 for concrete browser-boundary acceptance; Later/external for remaining request privacy, desktop notifier, access and managed-sign-in native/provider witnesses. Do not count BB-D114 again.

````text
23. [The approval and broker foundation](../design/boundary-broker.md) —
    [`BB-D114`](../design/boundary-broker.md#BB-D114) (30-minute `WatchCallTimeout`) landed (`85288e1c5`). Close out remaining verification for
    [request history and privacy](../reference/request-history-and-privacy.md) (real-host checks T1, T2, L4 and a headed-browser tab switch),
    [access introspection](../reference/access-introspection.md),
    [the opt-in Linux approval notifier](../reference/linux-approval-notifier.md) ([NG-D5](../design/approval-experience/native-notification-gallery.md#decision-ledger) and [BB-D71](../design/boundary-broker.md#BB-D71) per-user singleton), and
    [managed MCP sign-in](../reference/managed-mcp-sign-in.md) (independent review and native/rootless/Mac/provider witnesses).
````

Sources: [The approval and broker foundation](../design/boundary-broker.md); [`BB-D114`](../design/boundary-broker.md#BB-D114); [request history and privacy](../reference/request-history-and-privacy.md); [access introspection](../reference/access-introspection.md); [the opt-in Linux approval notifier](../reference/linux-approval-notifier.md); [NG-D5](../design/approval-experience/native-notification-gallery.md#decision-ledger); [BB-D71](../design/boundary-broker.md#BB-D71); [managed MCP sign-in](../reference/managed-mcp-sign-in.md).

### R024

Close-or-Defer scoped-import graduation/acceptance reconciliation (#60). The implemented TOML reference exists; preserve any concrete unmet import acceptance rather than infer a full new feature.

````text
24. [Direct user-level scoped TOML pack imports](../design/toml-scoped-pack-imports-plan.md) — cherry-pick
    skills and tools from a shared team pack without wrapper packs, per
    [the behavioral design](../design/toml-scoped-pack-imports.md) and
    [implemented reference](../reference/toml-scoped-pack-imports/README.md).
````

Sources: [Direct user TOML scoped pack imports](../reference/toml-scoped-pack-imports/README.md) (graduated from retired `docs/design/toml-scoped-pack-imports.md` and `docs/design/toml-scoped-pack-imports-plan.md`).

### R025

Later/external: workspace-selected packs' remaining fresh-launch/attach/veto/host omission/macOS acceptance. WM-D1 already landed.

````text
25. [Workspace-selected shipped packs (`WP-D1`–`WP-D5`)](../reference/workspace-packs.md#decision-ledger) —
    `WM-D1` (`workspace_mcp_sources`, `1c823acb5`, `47bab0f65`, `a64d67dd4`) landed; finish remaining workspace-selected shipped pack polish and acceptance checks (keeping [workspace Git skill imports](../reference/workspace-git-skills/README.md) separate).
````

Sources: [Workspace-selected shipped packs (`WP-D1`–`WP-D5`)](../reference/workspace-packs.md#decision-ledger); [workspace Git skill imports](../reference/workspace-git-skills/README.md).

### R026

Later: gateway/model-list polish and real-agent/provider witnesses; no new gateway implementation inferred from umbrella items.

````text
26. [Wire-bridge gateway and org model lists](../design/wire-bridge-gateway.md) — polish non-Claude models in
    Claude Code alongside [model lists and pickers](../design/model-lists-and-pickers.md).
````

Sources: [Wire-bridge gateway and org model lists](../design/wire-bridge-gateway.md); [model lists and pickers](../design/model-lists-and-pickers.md).

### R027

Close-or-Defer genuine ZRL1-3 owner packet (#138), then Later sized work. Zero-restart audit is not release-ready just because some live paths exist.

````text
27. [Zero-restart live operation audit (`ZRL-D1`–`ZRL-D8`)](../design/zero-restart-live-operation.md) —
    audit every broker, config change, permission or grant update, and mount/loophole lifecycle across
    `yolo-jail` so enabling a broker, updating permissions or config, or exposing new resources works live
    in-session without restarting the jail; waits on owner rulings for
    [OQ-ZRL1](../design/zero-restart-live-operation.md#OQ-ZRL1)–[OQ-ZRL3](../design/zero-restart-live-operation.md#OQ-ZRL3)
    before expanding [the companion plan seed](../design/zero-restart-live-operation-plan.md).
````

Sources: [Zero-restart live operation audit (`ZRL-D1`–`ZRL-D8`)](../design/zero-restart-live-operation.md); [OQ-ZRL1](../design/zero-restart-live-operation.md#OQ-ZRL1); [OQ-ZRL3](../design/zero-restart-live-operation.md#OQ-ZRL3); [the companion plan seed](../design/zero-restart-live-operation-plan.md).

### R028

Later: namespace-safe briefing/audit and workspace-private cache implementation. CPN1 is settled Option A; no per-launch isolation or new owner vote.

````text
28. [Shared `/home/agent/.cache` across separate container PID namespaces (`CPN-D1`–`CPN-D3`)](../design/cache-pid-namespace.md) —
    document the cross-PID-namespace `kill -0 <pid>` lock/temp cleanup hazard. [OQ-CPN1](../design/cache-pid-namespace.md#OQ-CPN1)
    is settled under Option A (designer decision, reversible by owner): ship namespace-safe lock/temp
    guidance in the in-jail persistence briefing and docs, audit yolo's own `~/.cache` writers, and deliver
    workspace-private ordinary cache backing through [`cache-isolation.md`](../design/cache-isolation.md)
    slices S1–S5 rather than per-launch isolation; expand
    [the companion plan seed](../design/cache-pid-namespace-plan.md) and cut the build items.
````

Sources: [Shared `/home/agent/.cache` across separate container PID namespaces (`CPN-D1`–`CPN-D3`)](../design/cache-pid-namespace.md); [OQ-CPN1](../design/cache-pid-namespace.md#OQ-CPN1); [`cache-isolation.md`](../design/cache-isolation.md); [the companion plan seed](../design/cache-pid-namespace-plan.md).

### R029

Later, roadmap-only work packet: render-time Git files/docs fetch. Needs a bounded design/plan before scheduling; not hidden in a pack umbrella count.

````text
29. **Deliver pack files and docs from a Git repository or branch at render time**: extend pack rendering so a pack can fetch and render files or docs from a Git repo/branch at host launch/render time without committing stale derived snapshots into pack directories.
````

### R030

Close/reconcile already-landed live program upgrade path (6400af3bf/d13205b08/8bdabc178/42bca3a8c/73bd4988c). Later: companion files surfaces and any unproved native acceptance, not another LPU implementation.

````text
30. [Live in-jail pack program upgrades (`yolo pack upgrade`, `LPU-D1`–`LPU-D6`)](../design/live-pack-program-upgrade.md) —
    `DECIDED`: let a running jail install or upgrade in-jail `[[program]]` binaries live via `yolo pack upgrade`
    with zero opt-in flags, sealed host builds (`runCaptureJail` / `buildFork` / `prepareProgramCapture`),
    a host-path read fence, `internal/capture.Store` cache hits, and atomic `rename(2)` swap into a `:ro`
    live-programs `PATH` anchor via a loopback-TLS host doorway; ready to build Tasks `t1`–`t4` in
    [the companion plan](../design/live-pack-program-upgrade-plan.md). Companion read-only pack `files`
    surfaces remain bound to the launch-time staged tree; live-swapping or detecting changed companion
    files is tracked in [live `yolo pack upgrade` for companion `files` surfaces](BACKLOG.md#live-yolo-pack-upgrade-for-companion-files-surfaces).
````

Sources: [Live in-jail pack program upgrades (`yolo pack upgrade`, `LPU-D1`–`LPU-D6`)](../design/live-pack-program-upgrade.md); [the companion plan](../design/live-pack-program-upgrade-plan.md); [live `yolo pack upgrade` for companion `files` surfaces](BACKLOG.md#live-yolo-pack-upgrade-for-companion-files-surfaces).

### R031

Later/external: published-catalog combined/rootless/synthetic immutable generation/pinning/rollback acceptance. Code publication alone does not close this verification packet.

````text
31. [Verify published asset catalog live delivery](BACKLOG.md#catalog-acceptance) — finish the combined checks, rootless Linux acceptance, synthetic immutable publication, pinning, and rollback verification before relying on the built catalog surface.
````

Sources: [Verify published asset catalog live delivery](BACKLOG.md#catalog-acceptance).

### R032

v0.23.0: pmw3/pmw4 only. pmw1 pack and pmw2 lifecycle landed (6fdb9f9de/cfbdd0534). Preserve zero-mount proof and native Mac gate; reconcile stale pmw2 hold before dependency release.

````text
32. [macOS Seatbelt Podman Workloads (`yolo-workloads` machine, `PMW-D1`–`PMW-D5`)](../design/seatbelt-podman-workloads.md) — `DECIDED` (all owner rulings settled 2026-12-18 from `YOLO-JAIL-123`; ready to build Tasks `pmw1`–`pmw4` in [the companion implementation plan](../design/seatbelt-podman-workloads-plan.md)). Ship the opt-in `packs/podman-workloads` loophole pack gated by `yolo allow` / `yolo request`, lock-serialized auto-create and auto-start of a dedicated zero-host-mount `yolo-workloads` Podman machine (`--volume ""`, DB-ready memory floor `>= 4096` MiB, Rosetta on Apple Silicon when supported) with a fail-closed zero-mount `podman machine inspect` proof on every launch, a single exact Seatbelt unix-socket allowlist rule in `internal/macosuser/seatbeltdeny.go` keeping default Docker/Podman sockets and host `~/.config/containers` denied, non-suppressible shared-VM and loopback trust disclosures, and `yolo check` / `yolo stores` visibility.
````

Sources: [macOS Seatbelt Podman Workloads (`yolo-workloads` machine, `PMW-D1`–`PMW-D5`)](../design/seatbelt-podman-workloads.md); [the companion implementation plan](../design/seatbelt-podman-workloads-plan.md).

### R033

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Published asset catalogs**: immutable catalog generations, session pinning, `yolo catalog` (`a5dd0c969`, `93c5757fb2`, `a9bacc419`).
````

### R034

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Default-on Linux background CPU priority ([OQ-BCP1](../design/background-cpu-priority.md#OQ-BCP1))**: `machine.resources.cpu_priority` and `yolo-jails.slice` (`62ff703ea`, `a602b728d`, `4f53a0da8`; backlog follow-ons remain in [verification cost](BACKLOG.md#verification-cost), [interactive job priority](BACKLOG.md#interactive-job-priority), and [build scratch](BACKLOG.md#build-scratch)).
````

Sources: [OQ-BCP1](../design/background-cpu-priority.md#OQ-BCP1); [verification cost](BACKLOG.md#verification-cost); [interactive job priority](BACKLOG.md#interactive-job-priority); [build scratch](BACKLOG.md#build-scratch).

### R035

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **[Generalized host-side service sign-in (`GS-D1`–`GS-D4`)](../design/generalized-service-sign-in.md)**: user-scope `[auth_services.*]`, host-only OAuth custody, `yolo auth login|status`, `mcp-auth` header-route and `[http_proxy]` consumer bindings, and default-off workspace grant freezing (`138e758c0`, `0ec531dfc`, `84c81ce69`, `1ee13391d`, `5508a65f0`; remaining tasks `t1`–`t5` tracked in [the companion plan](../design/generalized-service-sign-in-plan.md)).
````

Sources: [Generalized host-side service sign-in (`GS-D1`–`GS-D4`)](../design/generalized-service-sign-in.md); [the companion plan](../design/generalized-service-sign-in-plan.md).

### R036

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **`macos-user` staged `home-overlay`/`ctx` reclaim and APFS `clonefile` ([`MSO-D1`](../reference/disk-footprint.md#MSO-D1)–[`MSO-D3`](../reference/disk-footprint.md#MSO-D3))**: liveness-gated reclaimers and `clonefile(2)` staging (`95a6d3c29`, `703f9c3db`, `23bedd126`).
````

Sources: [`MSO-D1`](../reference/disk-footprint.md#MSO-D1); [`MSO-D3`](../reference/disk-footprint.md#MSO-D3).

### R037

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **`macos-user` provisioning performance (`MPP-D1`–`MPP-D6`)**: per-program spans, `provision-state.json` fast path, and parallel installs (`13d4e8dcc`).
````

### R038

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Dedicated and keyed sealed build caches ([`SBC-D1`](../reference/sealed-build-cache.md#SBC-D1)–[`SBC-D6`](../reference/sealed-build-cache.md#SBC-D6), `CBC-D1`–`CBC-D7`)**: persistent `build-cache/` ([`sealed-build-cache.md`](../reference/sealed-build-cache.md)) and host-side keyed `build-cache-keyed/` (`cea84d1c8`, `90488f38e`, `3811f3337`, `0a4292ac7`, `23053df7c`).
````

Sources: [`SBC-D1`](../reference/sealed-build-cache.md#SBC-D1); [`SBC-D6`](../reference/sealed-build-cache.md#SBC-D6); [`sealed-build-cache.md`](../reference/sealed-build-cache.md).

### R039

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Shared data artifacts and catalogs (`SDA-D1`–`SDA-D9`, Slices 1–4)**: `internal/sharedartifacts/`, `yolo artifacts`, loopback-TLS broker, RO/CoW mounts, `yolo stores`/`yolo prune`, and `integration/sharedartifacts_test.go` (`258f10584`, `06f37fa1d`, `1f15d5cf7`, `0caf53979`, `d6dbfc933`, `a57195fd3`; live-host `just test`, automatic `Broker` lifecycle wiring in `yolo run`, and macOS `clonefile`/Seatbelt verification remain pending).
````

### R040

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Embedded-lease `/tmp` inode fix and host `/tmp` consolidation**: shared read-only embedded fallback (`796347bb6`) and single owned `TempRoot` (`e3199139a`).
````

### R041

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **`yolo-jail-keeper` shutdown fix**: bounded 15s `TimeoutStopUSec` and skipping redundant podman teardown during systemd shutdown (`698207540`).
````

### R042

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **SCP `git@` URL rewrite hint**: concrete `ssh://` and `https://` suggestions on `yolo pack add --git` refusal (`7faa81e47`).
````

### R043

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **GitHub broker approval stderr clarity (`GBA-D1`–`GBA-D3`)**: deferred wait notice and exit-0 confirmation (`d55ffc17b`).
````

### R044

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Inactive `mise` shim isolation**: excluded inactive sibling-workspace `mise` shims from jail `PATH` (`5048bbc68`).
````

### R045

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Broker selection resilience (`BSR-D1`–`BSR-D5`)**: resilient broker selection, ID-14 pack skipping, and exact error surfacing in `yolo approve` and `yolo history` (`e7cc5b490`, `ef10f5954`).
````

### R046

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Automatic store maintenance (`GC-D1`–`GC-D4`)**: `internal/storegc` coordinator, `store_maintenance`, host launchd/systemd scheduler, durable pins, and health notices (`2a8fb8637`, `0772c9fd9`, `1c2b14bab`, `197872976`, `d2ed6ae61`, `320822a1c`).
````

### R047

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Seatbelt Chromium `MachPortRendezvousServer` (`CMR-D1`–`CMR-D3`)** (`bc062d5e5`, `e003ea9f5`) and **container Chromium executable env (`CE-D1`–`CE-D4`)** (`5f3d601ee`).
````

### R048

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Parallel build progress UI (`BUI-D1`–`BUI-D8`, `v0.22.1` Wave 1)**: per-build `progress.Panel`, `Fork.ShortLabel()`, filtered boot boilerplate, and height-budgeted tails (`7373964c1`, `14ff10dbf`).
````

### R049

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Local-pack `dirty = false` / `dirty = true` log line (`LPC-D20`)**: explicit current-state wording (`cc664a120`).
````

### R050

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Concurrent fork preparation check coalescing ([`FCC-D1`–`FCC-D5`](../design/fork-check-concurrency.md#5-decision-ledger))**: launch-scoped `CheckCoalescer`, repo-keyed `patchBranchFetches`, single-mirror fetch decoupling with shared read flocks (`rlockMirrors`), and `buildPool`/`runTreesInParallelPrepared` wiring (`4f23853a3`, `18903f15d`; `runBuildSlot` call-site test follow-up remains under `FCC-D5`).
````

Sources: [`FCC-D1`–`FCC-D5`](../design/fork-check-concurrency.md#5-decision-ledger).

### R051

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Removed baked neovim ([OQ-ED1](../design/baked-editor-preference.md#OQ-ED1)–[OQ-ED3](../design/baked-editor-preference.md#OQ-ED3), `ED-D1`)**: dropped baked `neovim`, `VISUAL=nvim`, `vi`/`vim` aliases, and host nvim-config mount (`506c32cee`, `37b8a8ec2`).
````

Sources: [OQ-ED1](../design/baked-editor-preference.md#OQ-ED1); [OQ-ED3](../design/baked-editor-preference.md#OQ-ED3).

### R052

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Scoped broker policy, GitHub write scopes, and pack brokers**: `scoped-broker-policy.md` (`stage: BUILT`), `github-write-scopes-plan.md` Tasks 2–9 (`dff8d81f9`, `4e32a4666`), and [`pack-brokers.md`](../reference/pack-brokers.md) (`stage: BUILT`, `73aab6ffc`, `bc4771c20`, `bd938d8f7`).
````

Sources: [`pack-brokers.md`](../reference/pack-brokers.md).

### R053

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Workspace MCP source collision disclosure (`WM-D1`)**: `workspace_mcp_sources` manifest field and launch collision disclosure (`1c823acb5`, `47bab0f65`, `a64d67dd4`).
````

### R054

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **`--local` on every config-writing `yolo request` form (`RL-D1`–`RL-D3`)** (`8fa406c8`, `2474c6c88`).
````

### R055

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Fast affected-packages Go test gate (`go-affected`, [`GAT-D1`](../reference/test-suite-speed.md#GAT-D1)–[`GAT-D4`](../reference/test-suite-speed.md#GAT-D4))** (`4690c505b`, `1655553dd`).
````

Sources: [`GAT-D1`](../reference/test-suite-speed.md#GAT-D1); [`GAT-D4`](../reference/test-suite-speed.md#GAT-D4).

### R056

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Graduated `v0.22` items**: grouped skill collision refusals (`a6d8e0797`, `02aa54e0c`, `ec2644713`), immediate Ctrl-C cancellation (`6a9ded90b` et al.), `.ignore` for `.tillr/`/`.yolo/` (`c5c2cc86b`), `host_wrappers` opt-out (`d777d4721`), `yolo-ps` wide/JSON (`d801e3b73`, `e0d047ec0`), `go-build -trimpath` (`796665556`), `v0.22` request rulings ([OQ-R34](../reference/patched-forks.md#OQ-R34)/[OQ-R25](../reference/pack-system.md#OQ-R25)), TCB fuzzing (`FZ-D1`–`FZ-D3`), slots/contributions (`SC-D1`–`SC-D7`), per-session profiles (`SP-D1`–`SP-D41`), message shape/CLI polish (`MSG-D1`–`MSG-D5`, `669630fb3`), `[http_proxy]` loophole, Copilot auth via `wire-bridge`, and SHA-scoped release CI.
````

Sources: [OQ-R34](../reference/patched-forks.md#OQ-R34); [OQ-R25](../reference/pack-system.md#OQ-R25).

### R057

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **`macos-user` warm-relaunch budget (`v0.22.1` Wave 1)**: `home-overlay` digest reuse (`26d3a58aa`), lock-before-prep (`0e971794a`), bounded parallel fork builds (`9b8b91626`), and next-launch background advance (`38ea2dd86`).
````

### R058

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Portable `$YOLO_CONTEXT_DIR` in `[env.set]`** (`6468e51e7`), **`.yolo/pre-migrate` backups** (`39c0b4a41`), **`git-broker` unchecked-out pack resilience** (`49365a984`), **in-jail fork/capture build status** (`65f7f7de4`), **`yolo surface` hint updates & capture pruning** (`a6de198b5`, `4624e73b1`), and **broker-backed inference tokens for host daemons (`--credentials-only`)** (`8ef50e436`, `c5489de80`).
````

### R059

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Anti-slop Layer 1 (surface UX, prose, and launch logging)** (`47276960d`, `beb4b14af`, `5cad65aea`, `023708f2d`, `d833fa4a7`, `4f2f8dd19`, `9100b43ac`, `e2051d557`, `0fe98bb44`).
````

### R060

Duplicate roadmap placement of R002. v0.24.0 only, counted once via three HCH items.

````text
- **Goldfish host-command checker and heuristic loophole discovery** (item #2 above) — single self-teaching
  in-jail checker emitting `yolo host-run` lines while interjecting built-in loophole/broker advice
  (`journalctl` → `yolo-journalctl`, `ps` → `yolo-ps`, `log` → `yolo-log`, `gh`, `git`, `aws`, `serial`, etc.)
  whether enabled or not.
````

### R061

Later/high-priority Mac defect packet: build-jail EACCES repro and native acceptance. No exact source-key queue match is not a reason to omit it; do not promise a fix before a bounded reproducer exists.

````text
- **Mac container build-jail `EACCES` fix** — fix fork-build permission errors inside Apple Container /
  Podman build jails on macOS so `macos-user` and container Mac lab witnesses pass cleanly.
````

### R062

Later/external: first guest unified-home merge and witnesses. Preserve #163/#178 plus the native acceptance obligations; distinguish earlier landed gate slices from the unproved first launch.

````text
- **Mac guest first-launch unified-home merge** — ensure the first `seatbelt-yolo-account` guest launch
  merges into the unified workspace home instead of skipping the merge.
````

### R063

v0.23.0: direct pack-load diagnostic fix #172.

````text
- **Surface pack-load failures directly** — when a pack fails to load during launch or config validation,
  report the real pack-load error instead of a misleading `allow.<pack>` refusal.
````

### R064

v0.23.0: git-broker cancellation audit latch #159.

````text
- [Fix `git-broker` `context canceled` audit-warning latch](v0.23-followups.md#git-broker-cancel-latch) —
  in `internal/gitbroker/brokeraudit.go`, distinguish expected client disconnects returning `context.Canceled`
  from genuine audit write failures and pin the behavior with a unit test.
````

Sources: [Fix `git-broker` `context canceled` audit-warning latch](v0.23-followups.md#git-broker-cancel-latch).

### R065

Later: interactive-versus-bulk job priority and resource membership/latency proof. Existing default idle slice is not the full interactive job scheduler.

````text
- [Keep interactive shells and agents responsive during bulk in-jail builds](v0.23-followups.md#interactive-job-priority) —
  separate interactive work from bulk jobs inside the jail across the launcher, agent, and job scheduler
  so bulk subtasks stay inside their parent's limits, with verified process membership/CPU weights and
  load latency measurement before changing defaults (promoted from [`BACKLOG.md#interactive-job-priority`](BACKLOG.md#interactive-job-priority)).
````

Sources: [Keep interactive shells and agents responsive during bulk in-jail builds](v0.23-followups.md#interactive-job-priority); [`BACKLOG.md#interactive-job-priority`](BACKLOG.md#interactive-job-priority).

### R066

Duplicate/expanded R008: bounded v0.25.0 browser/proxy closure; unsized doorway residual Later.

````text
- **Generic MCP form/URL elicitation browser UI, host proxy, and doorway**
  ([`generic-mcp-elicitation.md`](../design/generic-mcp-elicitation.md)) — browser approval queue UI
  (`POST /api/elicit`), host MCP proxy `elicitation/create` mediation, and opt-in in-jail doorway so write
  confirmations work across every agent outside the jail trust boundary.
````

Sources: [`generic-mcp-elicitation.md`](../design/generic-mcp-elicitation.md).

### R067

Later: QMA1/2 already ruled; canonical #103 must write the companion plan and split build work. No multi-hour action queue promise in v0.25.0.

````text
- **Deferred asynchronous queued MCP actions**
  ([`deferred-queued-mcp-actions.md`](../design/deferred-queued-mcp-actions.md)) — fire-and-queue outbound
  MCP writes for multi-hour host review, direct host execution on approval, stored result pickup, and
  revision-pinned withdraw/edit while pending (waits on owner rulings
  [`OQ-QMA1`](../design/deferred-queued-mcp-actions.md#OQ-QMA1) and
  [`OQ-QMA2`](../design/deferred-queued-mcp-actions.md#OQ-QMA2)).
````

Sources: [`deferred-queued-mcp-actions.md`](../design/deferred-queued-mcp-actions.md); [`OQ-QMA1`](../design/deferred-queued-mcp-actions.md#OQ-QMA1); [`OQ-QMA2`](../design/deferred-queued-mcp-actions.md#OQ-QMA2).

### R068

Duplicate R003; four v0.25.0 proxy closure items counted once.

````text
- [Pack-free, workspace-scoped HTTP auth proxies (`PFHP-D1`–`PFHP-D8`)](../design/pack-free-http-proxy.md) —
  user-declared `[http_proxy.<name>]` entries without authoring a custom pack (item #3 above; core landed in `91b28deff`, remaining Tasks `t1`–`t4` in [the companion implementation plan](../design/pack-free-http-proxy-plan.md)).
````

Sources: [Pack-free, workspace-scoped HTTP auth proxies (`PFHP-D1`–`PFHP-D8`)](../design/pack-free-http-proxy.md); [the companion implementation plan](../design/pack-free-http-proxy-plan.md).

### R069

Later: settled EF1-5 plan shaping (#109) and still-open CF1-3 owner packet (#193). Tool filtering and vendor-bundled connectors have distinct enforcement boundaries.

````text
- **Per-workspace external-tool and connector filtering** — generic host-side tool/connector allowlists
  without vendor names in core.
````

### R070

v0.24.0: remaining FICLONE production staging/call-site proof #171. Preserve regular-copy fallback and containment.

**Historical excerpt note (graduated 2026-12-22):** The retired `../design/bounded-pack-and-snapshot-gc.md` path in the fenced historical roadmap snapshot below now lives at [Bounded store garbage collection](../reference/bounded-pack-and-snapshot-gc/README.md).

````text
32. **Linux `FICLONE` / `--reflink=auto` staging for pack trees, `host-floor`, and setups**: use `ioctl(FICLONE)` or `--reflink=auto` with regular-copy fallback when staging `packs/trees`, `host-floor/programs`, `.yolo/setups/*/home`, and per-jail `agents/<jail>/pack-trees/` on reflink-capable filesystems (XFS `reflink=1` and btrfs), complementing [bounded store GC](../design/bounded-pack-and-snapshot-gc.md) and macOS APFS `clonefile(2)` in [disk-footprint.md](../reference/disk-footprint.md#MSO-D3).
````

Sources: [bounded store GC](../reference/bounded-pack-and-snapshot-gc/README.md); [disk-footprint.md](../reference/disk-footprint.md#MSO-D3).

### R071

v0.24.0: launch gaps/housekeeping #157, scoped to measured remaining gaps; some macos-user off-critical-path work already landed in 5915ebe0b.

````text
35. [Instrument and cut the two recurring 400–800 ms unspanned launch gaps and move `housekeeping.slot` off the launch critical path](v0.23-followups.md#launch-unspanned-gaps-and-housekeeping) — host launch traces show two consistent unspanned gaps on every launch (`481–809 ms` between `launch.prepare_pack_pins`/`launch.channel` and `launch.check_config_changes`, and `410–725 ms` between `launch.fork_builds` and `launch.auto_load_image`) plus inline `housekeeping.slot` taking `375–1,672 ms`. Add child spans for both gaps, eliminate redundant synchronous work (including unnecessary `RecordContext` and `ReportDurableDir` walks), and keep non-blocking housekeeping off the interactive launch critical path.
````

Sources: [Instrument and cut the two recurring 400–800 ms unspanned launch gaps and move `housekeeping.slot` off the launch critical path](v0.23-followups.md#launch-unspanned-gaps-and-housekeeping).

### R072

v0.24.0: fresh-skills/host-floor preparation #158. Cache only after output-equivalence and safety proof.

````text
36. [Overlap or cache `launch.prepare_fresh_skills` (`0.87–2.42 s`) and parallelize `host_apply.floor` serial probes](v0.23-followups.md#fresh-skills-and-host-apply-floor-perf) — host launch traces show `launch.prepare_fresh_skills` (`resolve` `410–1,647 ms` + `stage` `419–710 ms`) running serially after `launch.materialize_packs`, while `host_apply.floor` runs unspanned serial probes (`~8.2 s`). Cache warm skill resolution safely or overlap skill preparation with independent launch phases, and add child spans plus bounded concurrency to `host_apply.floor` and `host_apply` `.check` probes.
````

Sources: [Overlap or cache `launch.prepare_fresh_skills` (`0.87–2.42 s`) and parallelize `host_apply.floor` serial probes](v0.23-followups.md#fresh-skills-and-host-apply-floor-perf).

### R073

Split: BGB1 landed during collection in 5b974f71b and is part of the v0.23.0 release base, with zero remaining open records. v0.24.0 retains bgb2/bgb3 effectful runner and caller wiring (bgb2 is already live). The initial main lacked gobuildbatch.go; the final pinned main contains it. Do not count that first observation as current evidence.

````text
79. [Batch Go fork-builds from the same pack/module into one `go build` invocation (`BGB-D1`–`BGB-D7`)](../design/batched-go-fork-builds.md) — on macOS (`YOLO-JAIL-122 c2`/`c4`), a multi-binary Go pack update (`tillr`, 13 binaries in one Go module) spent 213 s running 13 separate `go build` invocations (44–94 s each, 4 at a time). Group compatible pending Go-module pack-tree and plain-fork builds sharing one pack, source tree, module root, build environment, and flags into a single `go build -o <outDir>/ <pkg1> <pkg2> ...` pass inside one sealed build jail while preserving per-program capture entries, deadlock-free lock ordering, error attribution, and live progress reporting across `buildPool` and `yolo pack build`, ready to execute as Tasks `bgb1`–`bgb3` in [the companion implementation plan](../design/batched-go-fork-builds-plan.md).
````

Sources: [Batch Go fork-builds from the same pack/module into one `go build` invocation (`BGB-D1`–`BGB-D7`)](../design/batched-go-fork-builds.md); [the companion implementation plan](../design/batched-go-fork-builds-plan.md).

### R074

Later: macos_user.build_plan span attribution #170. Earlier home-overlay fast path a0701fd28 is already landed; do not count that optimization twice.

````text
- **`macos_user.build_plan` child spans and unchanged-pack-tree fast path** — attribute warm relaunch time
  inside `macos_user.build_plan` and reuse unchanged staged pack trees via APFS `clonefile(2)`.
````

### R075

Later, roadmap-only operational work packet: Darwin floor-cache warm-floor hold after lock bumps. Needs a precise failure/hold contract and witness before commitment.

````text
- **Darwin floor-cache warm-floor hold** — warn or hold main-tracker floor updates cleanly after `flake.lock`
  bumps until the darwin floor cache warms.
````

### R076

Close-or-Defer overlapping confinement graduations (#45/#59), preserving any remaining posture wording/control criteria. Runtime posture foundation is already on main; not a new confinement architecture release.

````text
30. [Confinement mode strategies — explicit boundaries and posture-change control](../reference/confinement-mode-strategies.md) —
    posture surfaces and locks landed (`dea0fe0eb`, `8670c000e`, `55e859437`, `4fbc1b080`); finish remaining
    strategy documentation, explicit non-goals, and posture-change control across `podman-self`,
    `apple-container-self`, `seatbelt-self`, `seatbelt-yolo-account`, and `yolo host`.
````

Sources: [Confinement mode strategies : explicit boundaries and posture-change control](../reference/confinement-mode-strategies.md).

### R077

Later: unified-home alias-set and final graduation (#163/#178) plus Mac witnesses. Do not close specific remaining slices from earlier session-home commits.

````text
31. [One home per workspace — remaining slices and Mac witnesses](../design/unified-workspace-home.md) —
    session-home preservation and `yolo-account` gate slices landed (`ce30c81af`, `8cf3c92d8`, `452bccd4b`,
    `1cbd1b237`); finish remaining slices and Mac witnesses in
    [the plan](../design/unified-workspace-home-plan.md) and
    [`jail-home.md`](../reference/jail-home.md#the-guest-joins-the-unified-workspace-home) so switching between
    container and macOS non-VM setups keeps sessions intact.
````

Sources: [One home per workspace : remaining slices and Mac witnesses](../design/unified-workspace-home.md); [the plan](../design/unified-workspace-home-plan.md); [`jail-home.md`](../reference/jail-home.md#the-guest-joins-the-unified-workspace-home).

### R078

Duplicate R006: Later dynamic subscription discovery #276, counted once.

````text
- **Dynamic `openai-codex` subscription model catalog discovery** (item #6 above) — discover models from the
  subscription endpoint with flattened `wire_id` instead of shipping a stale static list.
````

### R079

Later: concrete shared-artifact closure/wiring #125-127 plus GSM plan. Core store/catalog is already landed, but ledger/tar.zst/private-grant/lifecycle deltas are real.

````text
- **Good-Citizen storage tiering ([`OQ-SDA1`](../design/shared-data-artifacts.md#OQ-SDA1)–[`OQ-SDA3`](../design/shared-data-artifacts.md#OQ-SDA3))** — shared cache tier, optional fast/cold roots,
  pin-aware 50 GiB LRU cap, zero-approval public HTTP(S) catalogs/artifacts, and fail-closed CoW clone
  disclosure.
````

Sources: [`OQ-SDA1`](../design/shared-data-artifacts.md#OQ-SDA1); [`OQ-SDA3`](../design/shared-data-artifacts.md#OQ-SDA3).

### R080

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Actionable `yolo mcp-auth` dead-token diagnostics & unified host/jail remediation** (`a0854a353`, item #33).
````

### R081

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **`launch.probe.config` warm-launch fastpath keyed on committed tree** (`c1d6a4761`, item #34).
````

### R082

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **In-jail `yolo pack upgrade` remote ref fetch & short-name resolution** (`73bd4988c`).
````

### R083

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Darwin Claude Keychain source in host header & status** (`6d0e3596e`).
````

### R084

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Per-call declaration-mode pack working trees & dead-lease temp sweep** (`c75d05520`).
````

### R085

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **Stale git lockfile cleanup under mirror flock & partial checkout cleanup** (`5b5a8ebdd`).
````

### R086

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- **CI `cancel-in-progress: false` on `main`** (`2cc84c69a`, `6d3a82ecf`), **darwin `macosuserarm` nix-children test fix** (`e4ed7645f`), and **Linux ext4/tmpfs lock-inode test fix** (`3e8a0078f`).
````

### R087

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
- [Pre-HN security audit, named TCB, and operating principles (`SA-D1`–`SA-D4`)](../reference/security-audit-and-operating-principles.md) —
  built and graduated to a reference (2026-12-07; audit ledger in
  [`security-audit-v025.md`](../reference/security-audit-v025.md)).
````

Sources: [Pre-HN security audit, named TCB, and operating principles (`SA-D1`–`SA-D4`)](../reference/security-audit-and-operating-principles.md); [`security-audit-v025.md`](../reference/security-audit-v025.md).

### R088

Reference-only release context. Remove from active scope; retain any native/acceptance residual through the linked source.

````text
39. [Open-source hygiene (`OS-D1`–`OS-D4`)](../reference/open-source-hygiene.md) — built and graduated to a
    reference (2026-12-03).
````

Sources: [Open-source hygiene (`OS-D1`–`OS-D4`)](../reference/open-source-hygiene.md).

### R089

Later: composable sandbox seams, toolbox utilities and actual SandVault plugin, gated by native witnesses. HN launch is an acceptance event after this work, not a promised v0.24 date.

````text
24. [Composable sandbox interface](../design/composable-sandbox-interface.md) — define and ship the thin
    runtime seams so yolo and SandVault compose cleanly rather than replacing each other, paired with
    [yolo as a toolbox](../design/yolo-as-a-toolbox.md) and a working SandVault plugin. Seam 1's
    Linux-testable steps S1.1–S1.2 are built
    ([§3.4](../design/composable-sandbox-interface.md#34-seam-1-implementation-plan-and-verification)); S1.3–S1.5 wait on the Mac P0 witnesses.
````

Sources: [Composable sandbox interface](../design/composable-sandbox-interface.md); [yolo as a toolbox](../design/yolo-as-a-toolbox.md); [§3.4](../design/composable-sandbox-interface.md#34-seam-1-implementation-plan-and-verification).

### R090

Later: onboarding #182 and cold-reader/graduation #183. README/userguide/help editorial work is already built; no public launch until native onboarding evidence is recorded.

````text
25. [Anti-slop Layer 3 — public face and HN readiness](../design/anti-slop-and-test-overhaul.md) — [the repository README](../../README.md) (`t17`), `userguide/` (`t18`), and grouped CLI `--help` (`t19`) are built on trunk; only Task `t11` (`v0.23` onboarding audit under [`AS-D6`](../design/anti-slop-and-test-overhaul.md#AS-D6)) and Task `t20` (cold-reader pass and graduation) remain in [`anti-slop-and-test-overhaul-plan.md`](../design/anti-slop-and-test-overhaul-plan.md).
````

Sources: [Anti-slop Layer 3 : public face and HN readiness](../design/anti-slop-and-test-overhaul.md); [the repository README](../../README.md); [`AS-D6`](../design/anti-slop-and-test-overhaul.md#AS-D6); [`anti-slop-and-test-overhaul-plan.md`](../design/anti-slop-and-test-overhaul-plan.md).

### R091

Close shipped compatibility/import feature from active release scope. Runtime sandbox delegation is still R089, and is not closed with this row.

````text
26. [Coming from SandVault or Agent Safehouse (`NB-D1`–`NB-D23`)](../reference/sandvault-safehouse-compat.md#decision-ledger) —
    built and graduated (`yolo try`, `yolo import`, `.imported.toml`, container integration tests, and user guide);
    runtime sandbox delegation continues on the modular SandVault plugin route in `v0.24`.
````

Sources: [Coming from SandVault or Agent Safehouse (`NB-D1`–`NB-D23`)](../reference/sandvault-safehouse-compat.md#decision-ledger).

### R092

Close shipped host-render target from active scope. Any separate native acceptance remains in external packets, not an implementation replay.

````text
27. [Host render target](../reference/host-render-target.md) — built and graduated (`9.2` and `9.6`
    settled as designer decisions, reversible by the owner).
````

Sources: [Host render target](../reference/host-render-target.md).

### R093

Later: pack-authoring/buildable-program schema polish and native verification. Host-notch/provisioner references are already graduated.

````text
28. [Internal pack-authoring schema cleanups](../design/pack-conventions.md) — low near-term user pull:
    [pack buildable programs](../design/pack-buildable-programs.md) and
    [host-notch services (`HS-D35`, graduated)](../reference/host-notch-services.md).
    ([Provisioner sets](../reference/provisioner-sets.md) is graduated.)
````

Sources: [Internal pack-authoring schema cleanups](../design/pack-conventions.md); [pack buildable programs](../design/pack-buildable-programs.md); [host-notch services (`HS-D35`, graduated)](../reference/host-notch-services.md); [Provisioner sets](../reference/provisioner-sets.md).

### R094

Later/external: W-GSS1-3 Mac witnesses (#185); Linux N7 is already recorded.

````text
29. [Git sourced skills and AWS verification](git-skills-aws-verification.md#separate-measurements-and-nonblocking-review-notes) —
    N7 ran on Linux; Mac witnesses W-GSS1–3 remain.
````

Sources: [Git sourced skills and AWS verification](git-skills-aws-verification.md#separate-measurements-and-nonblocking-review-notes).

### R095

Close shipped MC-D1 warning behavior; retain live LSP/Chrome/AgentCore acceptance in R128/R129. Mixed row must not erase those witnesses.

````text
30. [Host `yolo check` warnings for old `pi` and leftover `mcp-adapter.json` (`MC-D1`)](../reference/mcp-configuration.md#MC-D1) —
    built and graduated (pinned by unit tests; live LSP, Chrome DevTools, and AgentCore gateway checks remain in the live-agent and cloud-account checks below).
````

Sources: [Host `yolo check` warnings for old `pi` and leftover `mcp-adapter.json` (`MC-D1`)](../reference/mcp-configuration.md#MC-D1).

### R096

Later: additive daemon activation on attach (#186), respecting sibling sessions and recorded AD-D7.

````text
31. [Enable profile-served daemons on attach (`AD-D7`)](../design/attach-daemon-activation.md#decision-ledger) —
    settled for additive container daemon activation without ending sibling sessions.
````

Sources: [Enable profile-served daemons on attach (`AD-D7`)](../design/attach-daemon-activation.md#decision-ledger).

### R097

Later/external: container 1.5.0 probe and VM-local-volume plan (#187). Native capability proof precedes implementation expansion.

````text
32. [VM-local side disks for per-side paths (`VL-D1`–`VL-D12`)](../design/vm-local-volumes.md#decision-ledger) —
    gated on the `container` 1.5.0 probe before completing
    [vm-local-volumes-plan.md](../design/vm-local-volumes-plan.md).
````

Sources: [VM-local side disks for per-side paths (`VL-D1`–`VL-D12`)](../design/vm-local-volumes.md#decision-ledger); [vm-local-volumes-plan.md](../design/vm-local-volumes-plan.md).

### R098

Later/external: private-tap real delivery/authentication witnesses, centralized in R140. Shipped private-tap implementation is not new scope.

````text
33. [Private-tap programs (`PT-D1`–`PT-D17`)](../reference/private-tap-programs.md#why-its-this-way) —
    built and graduated; native Mac `brew fetch`, macOS delivery, and real private-tap checks remain in item 72.
````

Sources: [Private-tap programs (`PT-D1`–`PT-D17`)](../reference/private-tap-programs.md#why-its-this-way).

### R099

Later/external: live AWS model-allowlist witnesses, centralized in R129.

````text
34. [Bedrock credential model allowlist (`MA-D1`–`MA-D15`)](../reference/model-allowlist.md#why-its-this-way) —
    built and graduated; live AWS measurements remain.
````

Sources: [Bedrock credential model allowlist (`MA-D1`–`MA-D15`)](../reference/model-allowlist.md#why-its-this-way).

### R100

Later/external: real picker/provider reachability and display-name witnesses, centralized in R128.

````text
35. [Provider reachability and model display names](../reference/providers.md#the-built-in-provider-reachability-and-model-name-rulings) —
    built and graduated; live picker verification remains.
````

Sources: [Provider reachability and model display names](../reference/providers.md#the-built-in-provider-reachability-and-model-name-rulings).

### R101

Later/external: real-container/macOS diagnostic snapshots and log/retention witnesses, centralized in R127.

````text
36. [Diagnostics past the boundary (`DB-D1`–`DB-D6`)](../reference/diagnostics-past-the-boundary.md#decision-ledger) —
    built and graduated; live container and `macos-user` runs remain unmeasured.
````

Sources: [Diagnostics past the boundary (`DB-D1`–`DB-D6`)](../reference/diagnostics-past-the-boundary.md#decision-ledger).

### R102

Later/external: workspace-history multi-launch incident flow, centralized in R127/R128.

````text
37. [What just happened in this jail (`JH-D1`–`JH-D21`)](../reference/jail-history.md#why-its-this-way) —
    built and graduated; live multi-launch observation remains.
````

Sources: [What just happened in this jail (`JH-D1`–`JH-D21`)](../reference/jail-history.md#why-its-this-way).

### R103

Later: six agent directory maps and retirement of prune/agentlogs.go. Existing directory kind/evaluator/Pi implementation is shipped; no direct source-key match for the follow-on packet is not completion.

````text
38. [Agent directory map (`AM-D1`–`AM-D30`)](../reference/agent-directory-map.md#follow-on-rollout) —
    `directory` kind, evaluator, all five CLI call sites, and pi's measured map are built and graduated
    (superseding [pack-declared-file-diagnostics.md](../design/pack-declared-file-diagnostics.md) per
    [AM-D28](../reference/agent-directory-map.md#AM-D28)); follow-on maps for `opencode`, `claude`,
    `codex`, `copilot`, `agy`, and `omp` plus `internal/prune/agentlogs.go` retirement remain.
````

Sources: [Agent directory map (`AM-D1`–`AM-D30`)](../reference/agent-directory-map.md#follow-on-rollout); [pack-declared-file-diagnostics.md](../design/pack-declared-file-diagnostics.md); [AM-D28](../reference/agent-directory-map.md#AM-D28).

### R104

Later: Claude footer/hooks and mods-management follow-ups (#188/#189). Do not rebuild already completed research steps.

````text
39. [Claude Code's hooks modules and mods management](../research/claude-code-extensions-footer.md#decision-ledger) —
    steps 1–2 built for footer (`CM-D1`–`CM-D3`) and steps 1–3 for
    [Claude Code mods (`MOD-D1`–`MOD-D3`)](../research/claude-code-mods-management.md#5-decision-ledger).
````

Sources: [Claude Code's hooks modules and mods management](../research/claude-code-extensions-footer.md#decision-ledger); [Claude Code mods (`MOD-D1`–`MOD-D3`)](../research/claude-code-mods-management.md#5-decision-ledger).

### R105

Later/external: actual login/refresh turns, centralized in R126/R128. Shared credential machinery already shipped.

````text
40. [One login per machine (`ULS-D1`–`ULS-D3`)](../reference/agent-credentials.md#managed-host-credential-views-host_shared_credentials) —
    built and graduated; live login/refresh turns remain unmeasured.
````

Sources: [One login per machine (`ULS-D1`–`ULS-D3`)](../reference/agent-credentials.md#managed-host-credential-views-host_shared_credentials).

### R106

Close shipped named execution environments/shims; no distinct unfinished action stated.

````text
41. **Named execution environments (virtualenvs) and generated shims**: built (`5152ff50b`, `[envs.<name>]` and generated shims).
````

### R107

Later/external: idle-host whole-suite retakes, post-push shard spread and cold-reader graduation; concrete gates remain v0.23.0. Layer 2 implementation already shipped.

````text
42. **Anti-slop Layer 2 and test suite overhaul** ([`anti-slop-and-test-overhaul.md`](../design/anti-slop-and-test-overhaul.md)) — built on trunk (`t12`–`t16`: TCB pruning `0fe98bb44`, unit test overhaul `b95317dba` and `a940d7a49`, duration-balanced Linux CI shards `fc1491bdc`, and `AS-D5` speedup record `9f9c9f1ea`, with [test suite speed (`TS-D1`–`TS-D3`)](../reference/test-suite-speed.md#decision-ledger) graduated); idle-host whole-suite wall-time retakes and post-push CI shard spread remain operator-run checks per [`AS-D5`](../design/anti-slop-and-test-overhaul.md#AS-D5), alongside [landing-gate flakes](BACKLOG.md#landing-gate-flakes-2026-11-12) and final graduation in Task `t20`.
````

Sources: [`anti-slop-and-test-overhaul.md`](../design/anti-slop-and-test-overhaul.md); [test suite speed (`TS-D1`–`TS-D3`)](../reference/test-suite-speed.md#decision-ledger); [`AS-D5`](../design/anti-slop-and-test-overhaul.md#AS-D5); [landing-gate flakes](BACKLOG.md#landing-gate-flakes-2026-11-12).

### R108

Later: memory/RSS visibility investigation #165. No entitlement or privilege weakening is authorized by the census.

````text
42. **macOS `seatbelt-self` `ps %mem`/`rss` entitlement investigation**: explore whether a safe entitlement or host-side read-only view can restore per-process `%mem`/`rss` visibility under `seatbelt-self` for in-jail memory monitoring.
````

### R109

Later/external: image-paste M1-M6 and herdr native/remote acceptance, centralized in R141/R142; herdr host-path mismatch #190 remains visible.

````text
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
````

Sources: [Image paste (`PA-D1`–`PA-D16`)](../reference/image-paste.md#decision-ledger); [herdr image paste (`HIP-D1`)](../research/herdr-image-paste.md#4-decision-ledger); [guide](../../userguide/guides/image-paste.md); [herdr integration (`OQ-HR1`, `HR-D1`–`HR-D13`)](../reference/herdr-integration.md#decision-ledger); [herdr per-agent integration (`HAI-D1`–`HAI-D12`)](../reference/herdr-agent-integration.md#decision-ledger); [approvals in herdr (`HA-D1`–`HA-D20`)](../reference/herdr-approvals.md#decision-ledger).

### R110

Later/external: live host/jail user-story launches. Reference graduation does not prove runtime observation.

````text
42. [Environment-manager user stories (`US-D1`–`US-D10`)](../reference/what-yolo-is.md#why-its-this-way) —
    built and graduated into [`what-yolo-is.md`](../reference/what-yolo-is.md); live host/jail
    launches remain unmeasured.
````

Sources: [Environment-manager user stories (`US-D1`–`US-D10`)](../reference/what-yolo-is.md#why-its-this-way); [`what-yolo-is.md`](../reference/what-yolo-is.md).

### R111

Later/external: rootless host/CI shared-tool-store relocation witness, not a rerun in this nested environment.

````text
43. [Shared jail tool store relocation (`STR-D1`–`STR-D6`)](../reference/shared-tool-store-relocation.md#decision-ledger) —
    built and graduated; real Linux rootless-Podman host (or CI) run of
    `integration/misestore_test.go` remains unmeasured.
````

Sources: [Shared jail tool store relocation (`STR-D1`–`STR-D6`)](../reference/shared-tool-store-relocation.md#decision-ledger).

### R112

Later: full storage tiers and companion plan, behind smaller bounded GC work. Source owner #191 remains separate from shared artifacts.

````text
44. [Storage tiers (`BS-D1`–`BS-D18`)](../design/storage-tiers.md#decision-ledger) —
    complete [the companion plan sketch](../design/storage-tiers-plan.md) after higher-priority milestones.
````

Sources: [Storage tiers (`BS-D1`–`BS-D18`)](../design/storage-tiers.md#decision-ledger); [the companion plan sketch](../design/storage-tiers-plan.md).

### R113

Later: ordinary writable-cache isolation #140, coordinated with R028. No implication that store GC alone enforces isolation.

````text
45. [Cache isolation (`CI-D1`–`CI-D10`)](../design/cache-isolation.md#9-decision-ledger) —
    complete [`cache-isolation-plan.md`](../design/cache-isolation-plan.md) after `v0.22` store GC.
````

Sources: [Cache isolation (`CI-D1`–`CI-D10`)](../design/cache-isolation.md#9-decision-ledger); [`cache-isolation-plan.md`](../design/cache-isolation-plan.md).

### R114

Later: two explicit credential-view retirement call-site tests plus live non-logged-out post-retirement publication. Existing retirement machinery is not proof those tests exist.

````text
47. [Claude credential-view retirement test hardening](../reference/claude-oauth-interposition.md#retiring-a-workspace-view-when-a-launch-selects-off) —
    graduated from `claude-view-retirement-plan.md` (built and measured natively under
    [OQ-MT9](../reference/macos-native-tls.md#OQ-MT9)). Two review-backlog unit tests remain:
    separate production-caller cases for switch-off with the broker selected vs. switch-on with
    the broker deselected, and a live non-logged-out selected-view post-retirement publication
    case.
````

Sources: [Claude credential-view retirement test hardening](../reference/claude-oauth-interposition.md#retiring-a-workspace-view-when-a-launch-selects-off); [OQ-MT9](../reference/macos-native-tls.md#OQ-MT9).

### R115

Close-or-Defer genuine CF1-3 owner packet (#193), deduplicate #251. Vendor measurements and build work are Later.

````text
45. [Agent-bundled third-party connector filtering](../design/agent-bundled-connector-filtering.md) —
    lower-priority follow-up to default-off or finely filter external service connectors (such as
    claude.ai connectors) that piggyback on provider inference auth; waiting on owner rulings
    [OQ-CF1](../design/agent-bundled-connector-filtering.md#OQ-CF1)–[OQ-CF3](../design/agent-bundled-connector-filtering.md#OQ-CF3).
````

Sources: [Agent-bundled third-party connector filtering](../design/agent-bundled-connector-filtering.md); [OQ-CF1](../design/agent-bundled-connector-filtering.md#OQ-CF1); [OQ-CF3](../design/agent-bundled-connector-filtering.md#OQ-CF3).

### R116

Close-or-Defer exact resource-group conflict, then Later rootless io.weight/io.cost placement/enforcement proof. RG5 is ruled; heading should not imply it still needs a ruling.

````text
48. **Live host defect (2026-11-26, ruled 2026-12-07):** [resource groups' binding `io.max` cap on the agent child](../design/resource-groups.md#OQ-RG5)
    stalled Btrfs commits across the owner's host; ruled Option B (`io.weight` under `io.cost.qos`, coordinated with the host administrator, not yet built).
````

Sources: [resource groups' binding `io.max` cap on the agent child](../design/resource-groups.md#OQ-RG5).

### R117

Later/reconcile (done): provisioning Ctrl-C logging wording now matches the current reference and source. [OQ-PLW1](../reference/provisioning-interrupt.md#OQ-PLW1) is already ruled and built (Option B: a successful log append reports `StageInterruptedStatus` 83; only a failed append reports `StageLogFailedStatus`); do not reask it. Symlink-workspace native witness stays R123.

````text
49. **Launch defect measured 2026-10-19 (ruled 2026-12-07):** a `Ctrl-C` during provisioning is reported as an
    unwritable log ([OQ-PLW1](../reference/provisioning-interrupt.md#OQ-PLW1), ruled Option B, built: `StageInterruptedStatus` 83).
    (Symlinked workspace bind sources, [OQ-SWB1](../reference/jail-home.md#OQ-SWB1), are built and graduated; their
    live Mac Podman VM launch check is in item 55.)
````

Sources: [OQ-PLW1](../reference/provisioning-interrupt.md#OQ-PLW1); [OQ-SWB1](../reference/jail-home.md#OQ-SWB1).

### R118

Later/external: concrete Pi auth verification #195 and Codex condition #196. Earlier auth implementation/ruling is not a fresh unspecified login-policy build.

````text
50. **Rulings holding a defect's fix:** [whose OpenAI login host pi uses](../design/pi-host-openai-auth.md#OQ-3), since its first
    refresh replaces yours. ([`--no-daemon` for in-jail `codex`](../research/codex-background-service.md#OQ-CDX3) is ruled Option B, 2026-12-07, not yet built.)
````

Sources: [whose OpenAI login host pi uses](../design/pi-host-openai-auth.md#OQ-3); [`--no-daemon` for in-jail `codex`](../research/codex-background-service.md#OQ-CDX3).

### R119

Close-or-Defer mixed owner/source reconciliation. MB/HWD/T2S source questions persist; KH/HF/SMG and earlier ruled/graduated references must be checked individually. Full clause list preserved below; no blanket owner blocker.

````text
51. **Active `v0.22`/`v0.23` builds waiting on rulings:**
    [where `yolo config migrate` keeps workspace backups (`YOLO-JAIL-35`)](../design/config-migration-backup-location.md#OQ-MB1)
    ([OQ-MB2](../design/config-migration-backup-location.md#OQ-MB2));
    [host wrapper diagnostics silence vs. `OQ-RO3` (`YOLO-JAIL-11`)](../design/host-wrapper-diagnostics-silence.md#OQ-HWD1);
    [restart-surviving non-btrfs Tier-2 local scratch mount (`YOLO-JAIL-32`)](../design/tier2-local-scratch-mount.md#OQ-T2S1)
    ([OQ-T2S2](../design/tier2-local-scratch-mount.md#OQ-T2S2));
    [the boundary broker's write kinds for every workspace](../design/boundary-broker.md#OQ-BB23);
    [OQ-KH1](../design/claude-keychain-at-host.md#OQ-KH1) and [OQ-KH2](../design/claude-keychain-at-host.md#OQ-KH2) for
    Claude's MCP sign-ins in macOS Keychain at `yolo host` (its Mac checks size the second);
    [host floor update cadence](../reference/host-floor-update-cadence.md#OQ-HF1)
    ([OQ-HF2](../reference/host-floor-update-cadence.md#OQ-HF2)) carrying "once per start, no hourly throttle" to `yolo host`; and
    [the startup-message gallery's Stage 4 maintenance ratchet](../design/startup-message-gallery.md#OQ-SMG1).
    ([OQ-GW16](../design/github-write-scopes.md#OQ-GW16) is ruled; [OQ-VP1](../reference/cli-color.md#OQ-VP1) is built and graduated; [live config apply](../design/live-config-apply.md#OQ-LA7-question) is graduated.)
````

Sources: [where `yolo config migrate` keeps workspace backups (`YOLO-JAIL-35`)](../design/config-migration-backup-location.md#OQ-MB1); [OQ-MB2](../design/config-migration-backup-location.md#OQ-MB2); [host wrapper diagnostics silence vs. `OQ-RO3` (`YOLO-JAIL-11`)](../design/host-wrapper-diagnostics-silence.md#OQ-HWD1); [restart-surviving non-btrfs Tier-2 local scratch mount (`YOLO-JAIL-32`)](../design/tier2-local-scratch-mount.md#OQ-T2S1); [OQ-T2S2](../design/tier2-local-scratch-mount.md#OQ-T2S2); [the boundary broker's write kinds for every workspace](../design/boundary-broker.md#OQ-BB23); [OQ-KH1](../design/claude-keychain-at-host.md#OQ-KH1); [OQ-KH2](../design/claude-keychain-at-host.md#OQ-KH2); [host floor update cadence](../reference/host-floor-update-cadence.md#OQ-HF1); [OQ-HF2](../reference/host-floor-update-cadence.md#OQ-HF2); [the startup-message gallery's Stage 4 maintenance ratchet](../design/startup-message-gallery.md#OQ-SMG1); [OQ-GW16](../design/github-write-scopes.md#OQ-GW16); [OQ-VP1](../reference/cli-color.md#OQ-VP1); [live config apply](../design/live-config-apply.md#OQ-LA7-question).

### R120

Close-or-Defer actual cross-cutting source questions and wording conflicts; Later computed briefings #216/#217. CBP1/2 are settled, so remaining t4/t5 are implementation, not an owner vote.

````text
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
````

Sources: [Notch convergence](notch-convergence.md); [a table not declared in full](../reference/config-ownership.md#OQ-CO15); [OQ-CO16](../reference/config-ownership.md#OQ-CO16); [the drafted rewordings of the macOS direction](../research/macos-backend-performance.md#OQ-MB2); [whether a successful `yolo host apply --assert` names a next command](../reference/report-tiers.md#OQ-RO10); [where the workspace layer's links are ignored](../reference/agent-briefings.md#OQ-WS6); [the dry run's exit](../reference/report-tiers.md#OQ-RO8); [macos-user's stale home-root file](../reference/macos-user-home-tiers.md#OQ-HT5); [Computed briefings](../design/computed-briefings-plan.md); [OQ-CBP1](../design/computed-briefings.md#OQ-CBP1); [OQ-CBP2](../design/computed-briefings.md#OQ-CBP2).

### R121

Close-or-Defer low-urgency source questions BK1/BK2/BK3/S4/E4. Preserve their owning docs and route; never allow one backlog umbrella to block unrelated release lanes.

````text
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
````

Sources: [closing E5 array-append pinning](BACKLOG.md#OQ-BK1); [the host-file permission asymmetry (E1 + E2)](BACKLOG.md#OQ-BK2); [its host-side twin](pack-host-management-plan.md#open-questions); [same-key `config-overlay` collision (OQ-CO)](BACKLOG.md#OQ-BK3); [the skills fan-out](BACKLOG.md#OQ-S4); [stateful-surface comments](BACKLOG.md#OQ-E4); [the pack system's other calls](../reference/pack-system.md); [pack telemetry](../reference/pack-system.md#oq-acp4); [the pack-file conventions](../design/pack-conventions.md); [the upstream mise issue](../design/jail-state-separation-design.md).

### R122

Later / external witness. Keep the source-specific hardware, provider, or maintainer stop; do not infer completion from implemented code.

````text
54. One session at a Mac, with `sudo`'s password and the runner stopped, completes [the benchmark](../research/macos-backend-performance.md#8-results)
    — [auto-capture](../reference/program-delivery/rulings.md#decision-ledger), Podman Machine on applehv and
    [NFS from macOS's `nfsd`](../research/macos-vm-runtime-comparison.md#6-is-there-an-open-stack-with-faster-shared-folders)
    — first, as [the comparison's refresh](../reference/macos-no-vm-direction.md#when-to-refresh-this) waits on it. It
    also runs `yolo host -- claude` and `yolo host -- agy` for [the host floor's installer agents](../reference/host-agent-environment.md#HP-D2),
    and a macos-user launch with a dotted `packages` entry, the
    [unmeasured half of the attribute-path resolver](../reference/image-staging-vs-baking.md#what-a-packages-entry-names).
````

Sources: [the benchmark](../research/macos-backend-performance.md#8-results); [auto-capture](../reference/program-delivery/rulings.md#decision-ledger); [NFS from macOS's `nfsd`](../research/macos-vm-runtime-comparison.md#6-is-there-an-open-stack-with-faster-shared-folders); [the comparison's refresh](../reference/macos-no-vm-direction.md#when-to-refresh-this); [the host floor's installer agents](../reference/host-agent-environment.md#HP-D2); [unmeasured half of the attribute-path resolver](../reference/image-staging-vs-baking.md#what-a-packages-entry-names).

### R123

Later / external witness. Keep the source-specific hardware, provider, or maintainer stop; do not infer completion from implemented code.

````text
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
````

Sources: [named setups](../reference/named-setups.md#unverified-on-macos); [the account mode](../design/macos-user-model.md); [W-TMP1](../design/macos-user-model-plan.md#W-TMP1); [the keychain witness W-KC5](../design/keychain-from-a-jail.md); [the remaining native TLS witness (OQ-MT6)](../reference/macos-native-tls.md#OQ-MT6); [verify Copilot 1.0.93+ HTTPS under run-as-you](../reference/copilot-native-networking.md#next-native-verification-not-run-here); [keychain session research](../research/macos-keychain-session.md); [the provisioner's Mac confirmations](../reference/provisioner-sets.md#recorded-mac-measurements-m1m5-and-unmeasured-checks); [a pack's own tool built from its tree](../design/pack-buildable-programs.md); [JD-10's guest pack-tree cases](../reference/macos-user-provisioning.md#JD-10); [MCP sign-in sharing](../design/mcp-auth-sharing-plan.md); [secret env scoping](../reference/providers.md#the-two-env-sets-public-and-private); [every launch checks the latest / local pack clones](../reference/local-pack-clones.md#unverified-on-macos); [launcher updates once per jail start](../reference/launcher-update-per-jail-start.md#unverified-on-macos); [pi extension store builds'](../reference/pi-extension-store-builds.md#unverified-and-outstanding); [OQ-XB2](../reference/pi-extension-store-builds.md#OQ-XB2); [Mac fork build `node_floor` parity (`FP-D26`)](../reference/forked-programs-as-packs.md#FP-D26); [symlinked workspace bind sources (`OQ-SWB1`)](../reference/jail-home.md#OQ-SWB1); [the patched fork's remaining verification](../reference/patched-forks.md#14-unbuilt-and-unmeasured).

### R124

Later / external witness. Keep the source-specific hardware, provider, or maintainer stop; do not infer completion from implemented code.

````text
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
````

Sources: [Image build reuse](../reference/image-staging-vs-baking.md); [Podman Machines pinned to applehv](../research/macos-vm-runtime-comparison.md#32-on-a-shared-mac-folder); [OrbStack setup ownership](../research/orbstack-as-a-podman-host.md); [native proof plan](../research/orbstack-as-a-podman-host-plan.md); [the Apple Container volume probe](../research/apple-container-file-cost.md#5-a-planned-probe-on-the-mac-runner); [The two-jail check](../research/macos-backend-performance.md#7-found-on-the-way-two-apple-container-jails-may-mount-one-ext4-disk); [the keeper's remaining Apple Container runs](../reference/jail-keeper.md#unverified-and-unbuilt); [Apple Container image pruning](../reference/image-retention.md#apple-container-image-pruning).

### R125

Later / external witness. Keep the source-specific hardware, provider, or maintainer stop; do not infer completion from implemented code.

````text
57. The next `macos-user.yml` run confirms in CI what [a developer Mac ran](../reference/macos-user-suite-on-a-developer-mac.md):
    the macos-user suite, [the bounded privilege lifecycle](../reference/macos-user-privilege-lifecycle.md)'s narrow-sudo
    step, the macos-user keeper and [the capture fixtures](../reference/install-capture.md); it reads [the manual checks' item 4
    twin](runbooks/macos-user-manual-checks.md) for the first time; and it runs
    [I/O priority](../reference/io-priority.md)'s hardware check for the first time. The ownership-enabled volume still
    needs a Mac with root.
````

Sources: [a developer Mac ran](../reference/macos-user-suite-on-a-developer-mac.md); [the bounded privilege lifecycle](../reference/macos-user-privilege-lifecycle.md); [the capture fixtures](../reference/install-capture.md); [the manual checks' item 4 twin](runbooks/macos-user-manual-checks.md); [I/O priority](../reference/io-priority.md).

### R126

Later / external witness. Keep the source-specific hardware, provider, or maintainer stop; do not infer completion from implemented code.

````text
58. A human with a subscription login finishes [the credential-view runbook](runbooks/claude-credential-view-measures.md)
    for [Claude's login without interception](../design/claude-login-without-interception.md): its Mac half ran on
    2026-10-24 and 2026-10-25, and the Linux parts and the rootless day remain (the no-secret synthetic native
    coordination checks graduated into
    [`agent-credentials.md`](../reference/agent-credentials.md#synthetic-native-coordination-checks); native vendor
    and real-login trials remain separately authorized external work). That releases
    [`yolo host -- claude` joining the shared login](../reference/claude-oauth-interposition.md), notch convergence's
    last held item, and records one browser login and one shared expiry for
    [the OpenAI service](../reference/agent-credentials.md#openai-measured).
````

Sources: [the credential-view runbook](runbooks/claude-credential-view-measures.md); [Claude's login without interception](../design/claude-login-without-interception.md); [`agent-credentials.md`](../reference/agent-credentials.md#synthetic-native-coordination-checks); [`yolo host -- claude` joining the shared login](../reference/claude-oauth-interposition.md); [the OpenAI service](../reference/agent-credentials.md#openai-measured).

### R127

Later / external witness. Keep the source-specific hardware, provider, or maintainer stop; do not infer completion from implemented code.

````text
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
````

Sources: [a real reboot](../reference/podman-readiness.md); [a low-space collection with a jail up](../reference/image-retention.md#owed-host-steps); [the keeper's scope move and logout](../reference/jail-keeper.md#unverified-and-unbuilt); [per-jail host daemons'](../reference/host-daemon-ownership.md#unmeasured); [live config apply's](../reference/live-config-apply.md); [M6](../reference/live-config-apply.md#LA-M6); [resource groups](../design/resource-groups-plan.md); [launch preparation](../design/launch-update-preparation-plan.md#runtime-2026-11-13); [pi extension store builds'](../reference/pi-extension-store-builds.md#unverified-and-outstanding); [pack brokers](../design/pack-brokers-http-plan.md); [forked programs' host-notch measurement](../reference/forked-programs-as-packs.md#host-notch-measurement); [the in-jail nix root watcher](../reference/in-jail-nix-roots.md); [repository binding's rootless reachability and live GitHub authority](../reference/config/project-config.md#named-repositories); [GitHub write approval](../reference/github-write-approval.md#unverified-outside-local-tests); [the approval queue's real-host checks](../design/approval-experience/browser-trust-boundary.md); [request history and privacy's real-host and headed-browser checks](../reference/request-history-and-privacy.md#evidence-and-unverified-checks); [the opt-in Linux approval notifier's real-host desktop check](../reference/linux-approval-notifier.md#what-is-not-verified-or-not-built); [managed MCP sign-in's rootless callback-route witness](../reference/managed-mcp-sign-in.md#native-witnesses-owed); [jail-side diagnostics' real-container and `macos-user` checks](../reference/diagnostics-past-the-boundary.md#unmeasured); [the workspace event record's live multi-launch incident flow](../reference/jail-history.md#unmeasured); [herdr integration's real-host, rootless Podman, and macOS measurements](../reference/herdr-integration.md#unmeasured-on-real-hosts-and-macos); [the graphics-driver tree](../reference/gpu-graphics.md#unverified-on-a-real-gpu-host).

### R128

Later / external witness. Keep the source-specific hardware, provider, or maintainer stop; do not infer completion from implemented code.

````text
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
````

Sources: [the footer](../reference/agent-footer.md#what-has-and-has-not-been-observed); [Claude's LSP plugin](../reference/mcp-configuration.md#lsp-claudes-route-is-a-generated-plugin); [the via route](../design/wire-bridge-gateway.md#41-how-it-is-built); [menus under a model list](../design/model-lists-and-pickers.md#13-build-order-and-what-done-looks-like); [a switch in a provider set](../reference/providers.md#active-set-done-conditions); [Copilot's config migration](../reference/agent-directory-map.md#follow-on-rollout); [a Kilo session](../reference/providers.md#gateway-provider-packs-openrouter-and-kilo); [the restart prompt](../reference/attach-skew.md); [whether the plain agy slot delivers the agent](../reference/pack-system.md#agy-agents-slot-probe); [pi loading a pack's folder](../reference/pack-system.md#pi-packages); [pi loading a captured unmodified extension tree](../reference/pi-extension-store-builds.md#unverified-and-outstanding); [host Chrome from `yolo host -- claude` and under macos-user](../reference/mcp-configuration.md#the-chrome-devtools-pack); [codex, opencode and pi on Bedrock](../reference/providers.md#the-shipped-bedrock-provider); [Pi launch selection](../design/model-lists-and-pickers.md#1411-pis-provider-flag-travels-only-with-an-explicit-model-built-2026-10-07); [built-in provider reachability and display-name overrides](../reference/providers.md#a-provider-the-agent-has-built-in); [simultaneous native authentication](../reference/simultaneous-auth-and-pack-isolation.md); [managed MCP sign-in's native Claude/provider witnesses](../reference/managed-mcp-sign-in.md#native-witnesses-owed); [workspace event record](../reference/jail-history.md#unmeasured).

### R129

Later / external witness. Keep the source-specific hardware, provider, or maintainer stop; do not infer completion from implemented code.

````text
61. A human with the cloud account clears [an SSO lapse mid-turn](../reference/agent-credentials.md#sso-chain-order),
    [settings-only Bedrock mode](../reference/providers.md#two-channels-split-by-payload-type),
    [the Bedrock credential model allowlist's live measurements](../reference/model-allowlist.md#unmeasured-against-live-aws),
    [an AgentCore gateway](../reference/mcp-configuration.md#agentcore-web-search-on-bedrock-profiles) and
    [a Claude usage-limit response](../design/wire-bridge-gateway.md#5-part-4--the-subscription-arm-and-opt-in-failover-ruled),
    which the failover build waits on.
````

Sources: [an SSO lapse mid-turn](../reference/agent-credentials.md#sso-chain-order); [settings-only Bedrock mode](../reference/providers.md#two-channels-split-by-payload-type); [the Bedrock credential model allowlist's live measurements](../reference/model-allowlist.md#unmeasured-against-live-aws); [an AgentCore gateway](../reference/mcp-configuration.md#agentcore-web-search-on-bedrock-profiles); [a Claude usage-limit response](../design/wire-bridge-gateway.md#5-part-4--the-subscription-arm-and-opt-in-failover-ruled).

### R130

Later / external witness. Keep the source-specific hardware, provider, or maintainer stop; do not infer completion from implemented code.

````text
62. The maintainer's own commits and launches clear [the `matt` pack's `briefing/`](../reference/pack-system.md#briefing),
    [its posture list at the host](../reference/pack-system.md#posture-lists-owed),
    [a dropped pack's host output](../reference/pack-system.md#retiring-a-dropped-packs-host-output),
    [the fzf pack](../examples/claude-fzf-pack/README.md#adopting-it), his pack's move to pi's package folder,
    migrating his five unmodified pi extensions ([pi-extension-store-builds.md](../reference/pi-extension-store-builds.md#unverified-and-outstanding)),
    [the listen-port fix where reported](../reference/wire-bridge.md#what-can-hold-the-listen-port-before-the-bridge-does)
    and [the runner Mac's published-ports change](../reference/mac-actions-runner.md).
````

Sources: [the `matt` pack's `briefing/`](../reference/pack-system.md#briefing); [its posture list at the host](../reference/pack-system.md#posture-lists-owed); [a dropped pack's host output](../reference/pack-system.md#retiring-a-dropped-packs-host-output); [the fzf pack](../examples/claude-fzf-pack/README.md#adopting-it); [pi-extension-store-builds.md](../reference/pi-extension-store-builds.md#unverified-and-outstanding); [the listen-port fix where reported](../reference/wire-bridge.md#what-can-hold-the-listen-port-before-the-bridge-does); [the runner Mac's published-ports change](../reference/mac-actions-runner.md).

### R131

Later / external witness. Keep the source-specific hardware, provider, or maintainer stop; do not infer completion from implemented code.

````text
63. A live `llama-server` and one manual turn per agent clear [the `llamacpp` provider](../../packs/llamacpp/README.md),
    whose spellings have never met a server; copilot is the one to try first.
````

Sources: [the `llamacpp` provider](../../packs/llamacpp/README.md).

### R132

Later / external witness. Keep the source-specific hardware, provider, or maintainer stop; do not infer completion from implemented code.

````text
64. The mise use record's first 30-day window gives [the disk footprint's re-measure](../reference/disk-footprint.md#owed-measurements)
    its first offer to check, on the host.
````

Sources: [the disk footprint's re-measure](../reference/disk-footprint.md#owed-measurements).

### R133

Later / external witness. Keep the source-specific hardware, provider, or maintainer stop; do not infer completion from implemented code.

````text
65. Nix dropping Intel Macs, when nixpkgs 26.05's security fixes stop on 2026-12-31, brings back [what replaces the
    Intel macOS runner](../research/macos-support-matrix.md#OQ-MX1), deferred until then.
````

Sources: [what replaces the Intel macOS runner](../research/macos-support-matrix.md#OQ-MX1).

### R134

Later / external witness. Keep the source-specific hardware, provider, or maintainer stop; do not infer completion from implemented code.

````text
66. The maintainer files [VZ's memory request](../research/macos-vm-runtime-comparison.md#43-draft-feedback-assistant-request),
    the upstream reports drafted with the VM-local design on [VZ's virtio-fs cache policy](../research/apple-container-file-cost.md#21-per-file-cost-not-bandwidth)
    and [VZ keeping freed guest memory](../research/macos-vm-runtime-comparison.md#42-adding-a-balloon-to-apple-container-ourselves),
    and the upstream `pi-subagents` issue for a multi-owner required-child-extension registry
    ([PAS-D9](../reference/simultaneous-auth-and-pack-isolation.md#PAS-D9)).
````

Sources: [VZ's memory request](../research/macos-vm-runtime-comparison.md#43-draft-feedback-assistant-request); [VZ's virtio-fs cache policy](../research/apple-container-file-cost.md#21-per-file-cost-not-bandwidth); [VZ keeping freed guest memory](../research/macos-vm-runtime-comparison.md#42-adding-a-balloon-to-apple-container-ourselves); [PAS-D9](../reference/simultaneous-auth-and-pack-isolation.md#PAS-D9).

### R135

Later / external witness. Keep the source-specific hardware, provider, or maintainer stop; do not infer completion from implemented code.

````text
67. The owner's Mac clears [repository instruction files' macOS cells](../reference/workspace-instruction-files.md#unverified-on-macos):
    the `repo_instructions` mode rendering at macos-user and Apple Container, `yolo host -- claude` reading `--settings` on a Mac,
    and a real agent session honoring a setting inside a jail.
````

Sources: [repository instruction files' macOS cells](../reference/workspace-instruction-files.md#unverified-on-macos).

### R136

Later / external witness. Keep the source-specific hardware, provider, or maintainer stop; do not infer completion from implemented code.

````text
68. The owner's Mac clears [tool skills' macOS witnesses](../reference/mise-tool-skills.md#unverified-on-macos): macos-user's
    confined provisioning stage writing the snapshot in both modes, and Apple Container delivering it on the next launch.
````

Sources: [tool skills' macOS witnesses](../reference/mise-tool-skills.md#unverified-on-macos).

### R137

Later / external witness. Keep the source-specific hardware, provider, or maintainer stop; do not infer completion from implemented code.

````text
69. The owner's Mac clears [native macOS per-session profile homes' remaining runtime checks](../reference/macos-user-session-profiles.md#unverified-on-macos):
    Seatbelt physical-path access to `~/.yolo-native-sessions/…` and shared symlink targets, `AccountIdle`
    process census deferring and then retiring detached descendants, crash/relaunch capture and cleanup, and
    real multi-provider Pi subagent sessions.
````

Sources: [native macOS per-session profile homes' remaining runtime checks](../reference/macos-user-session-profiles.md#unverified-on-macos).

### R138

Later / external witness. Keep the source-specific hardware, provider, or maintainer stop; do not infer completion from implemented code.

````text
70. Live nested-jail end-to-end and macOS runs clear [workspace-selected packs' unverified cells](../reference/workspace-packs.md#unverified):
    fresh launch approval prompt with the Workspace packs footprint block, attach, `workspace_packs` veto, `yolo host --`
    omission notice, and macOS setups (`seatbelt-self`, `seatbelt-yolo-account`, `apple-container-self`).
````

Sources: [workspace-selected packs' unverified cells](../reference/workspace-packs.md#unverified).

### R139

Later / external witness. Keep the source-specific hardware, provider, or maintainer stop; do not infer completion from implemented code.

````text
71. The owner's Mac clears [backend parity's unverified macOS cells](../reference/backend-parity.md#unverified-on-macos):
    `network.mode = "host"` on Podman Machine on a Mac ([`BP-D38`](../reference/backend-parity.md#BP-D38)),
    new top-level `host_files` folders on `seatbelt-yolo-account` ([`BP-D39`](../reference/backend-parity.md#BP-D39)),
    and Apple's `--localhost` DNS route on `container` 1.5.0+.
````

Sources: [backend parity's unverified macOS cells](../reference/backend-parity.md#unverified-on-macos); [`BP-D38`](../reference/backend-parity.md#BP-D38); [`BP-D39`](../reference/backend-parity.md#BP-D39).

### R140

Later / external witness. Keep the source-specific hardware, provider, or maintainer stop; do not infer completion from implemented code.

````text
72. The owner's Mac clears [private-tap programs' macOS and private-tap checks](../reference/private-tap-programs.md#unverified-on-macos):
    native `brew fetch --os/--arch` against `mschulkind-oss/homebrew-tap` (`swarf`, `polyclav`, `yolo-jail`),
    real delivery on macOS podman, Apple Container, and `macos-user` (including Seatbelt kernel-deny runs for
    standard Homebrew paths), and real private-tap authentication once a private tap is published.
````

Sources: [private-tap programs' macOS and private-tap checks](../reference/private-tap-programs.md#unverified-on-macos).

### R141

Later / external witness. Keep the source-specific hardware, provider, or maintainer stop; do not infer completion from implemented code.

````text
73. The owner's Mac and real terminal sessions clear [image paste's unverified measurements](../reference/image-paste.md#unverified-and-unmeasured)
    (M1–M6): the `seatbelt-yolo-account` pasteboard probe from a real Terminal session (adding `(global-name "com.apple.pasteboard.1")`
    to `seatbeltProfile` if M1 finds it open per [PA-D14](../reference/image-paste.md#PA-D14)), Darwin terminal-proxy runtime
    verification, real-terminal single-chunk Ctrl+V delivery, and path-paste attachment across all eight shipped agents.
````

Sources: [image paste's unverified measurements](../reference/image-paste.md#unverified-and-unmeasured); [PA-D14](../reference/image-paste.md#PA-D14).

### R142

Later / external witness. Keep the source-specific hardware, provider, or maintainer stop; do not infer completion from implemented code.

````text
74. A human with a second machine clears [herdr approvals' live remote-herdr check](../reference/herdr-approvals.md#unverified-with-a-live-remote-herdr):
    `ssh` into the host running `herdr` with `[ui.toast] delivery = "terminal"` and `herdr --remote <host> --remote-keybindings server`,
    triggering a brokered approval and answering through `prefix+a`.
````

Sources: [herdr approvals' live remote-herdr check](../reference/herdr-approvals.md#unverified-with-a-live-remote-herdr).

### R143

Later / external witness. Keep the source-specific hardware, provider, or maintainer stop; do not infer completion from implemented code.

````text
75. [Validate upstream tools in the workflows that use them](BACKLOG.md#upstream-verification).
    Resolve failed worker launches and unreliable completion signals before depending on unattended runs.
````

Sources: [Validate upstream tools in the workflows that use them](BACKLOG.md#upstream-verification).

### R144

Later/Close-or-Defer boundaries: uncommitted backlog ideas and explicitly iced cache relocation/in-jail Nix/live-apply request/watcher each keep the stated thaw condition. These are not release promises.

````text
76. **Not committed to:** the unverified candidate ideas filed in [`BACKLOG.md`](BACKLOG.md#ideas-from-deleted-docs).
    **Iced**, with what would thaw each: [`yolo cache relocate`](../reference/cache-relocation.md#CR-D9) (someone wanting it),
    [in-jail nix on the container Macs](setup-support-gaps.md#2-ranked-gap-backlog) (a user for whom `packages:`, mise
    and macos-user all fall short), [an in-jail agent's request for a live config apply](../reference/live-config-apply.md#LA-S5)
    (the boundary broker's request store and doorbell being ready) and
    [a central host watcher](../reference/central-yolo-watcher.md#what-would-have-to-be-true-before-building-one) (a
    duty that must hold a listener across launches).
````

Sources: [`BACKLOG.md`](BACKLOG.md#ideas-from-deleted-docs); [`yolo cache relocate`](../reference/cache-relocation.md#CR-D9); [in-jail nix on the container Macs](setup-support-gaps.md#2-ranked-gap-backlog); [an in-jail agent's request for a live config apply](../reference/live-config-apply.md#LA-S5); [a central host watcher](../reference/central-yolo-watcher.md#what-would-have-to-be-true-before-building-one).

### R145

Close-or-Defer source/index debt: existing SS-6/host-files/[OQ-SH1](../research/macos-support-matrix.md#OQ-SH1)/JD-4 links and conditions need reconciliation in their owners, not invented queue blockers.

````text
77. **Ids Vantage cannot index**, reached here by name:
    [SS-6](../design/jail-state-separation-design.md#ss-6),
    [the host-files mode](pack-host-management-plan.md#open-questions), and two
    outside this queue: [OQ-SH1](../research/macos-support-matrix.md#OQ-SH1), which blocks nothing, and
    [JD-4](../reference/macos-user-provisioning.md#JD-4), a maintainer follow-up.
````

Sources: [SS-6](../design/jail-state-separation-design.md#ss-6); [the host-files mode](pack-host-management-plan.md#open-questions); [OQ-SH1](../research/macos-support-matrix.md#OQ-SH1); [JD-4](../reference/macos-user-provisioning.md#JD-4).

### R146

Later/source triage: dangling section citations, marker conventions, min-free witnesses, reserved skill children and bare -p UX. No hidden catch-all release item; each clause is preserved below.

````text
78. **With no id at all:** [Go comments citing sections by number](README.md#the-dangling-n-citations-in-go-comments),
    [check 2's two marker conventions](README.md#check-2-has-two-known-errors-and-a-convention-question-under-each),
    [the storage lifecycle's `min-free` values](../reference/image-retention.md#owed-host-steps), the unruled half of
    [OQ-ST2](../reference/pack-system.md#oq-st2) on user-reserved skill children, and whether a bare `-p` whose packs
    install no CLI should say it selects nothing.
````

Sources: [Go comments citing sections by number](README.md#the-dangling-n-citations-in-go-comments); [check 2's two marker conventions](README.md#check-2-has-two-known-errors-and-a-convention-question-under-each); [the storage lifecycle's `min-free` values](../reference/image-retention.md#owed-host-steps); [OQ-ST2](../reference/pack-system.md#oq-st2).
