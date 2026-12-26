---
title: "Zero-restart live operation: implementation plan"
date: 2026-12-25
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Task s3 (on_request per request and the first policy snapshot), then s5; s9 can be built beside them"
depends-on:
  - zero-restart-live-operation.md
  - attach-daemon-activation.md
tags: [plan, live-apply, brokers, changetiming, zero-restart]
summary: "Implementation hand-off for the accepted full changetiming key audit, keeper-owned live-broker doorway, fenced lost-reply cleanup, in-jail witness, live policy publication, effective-config briefings, and additive daemon activation."
---

# Zero-restart live operation: implementation plan

**Design:** [`zero-restart-live-operation.md`](zero-restart-live-operation.md). This plan implements the accepted `ZRL-D1`–`ZRL-D13` decisions and does not reopen them.

**Precedence:** the design governs behavior, the current tree governs exact call sites, and this plan is the first thing to be wrong. Preserve [`OQ-PK2`](../reference/pack-system.md#oq-pk2), [`OQ-LA6`](../reference/live-config-apply.md#OQ-LA6), the single approval gate, no-automatic-restart behavior, the immutable pack tree, and the launch-time endpoint exposure described by the design.

## Current state

The design is accepted. The key audit (s1) and the keeper doorway (s2) are in the tree. The rest was one task, s3, until a build run found it too large for one run. It is now s3 and s5–s11, one buildable part each, checked against `ec424b5be` on 2026-12-26. Line numbers below are from that commit. No line of s3 or s5–s11 is in the tree there, but two earlier commits hold usable parts: `bc0b71f2c` for s3 and `9d590fd22` for s7.

## Map

| Slice | Paths | Design decisions |
| :--- | :--- | :--- |
| `s1` | `internal/changetiming/`, `internal/config/`, `internal/cli/configdrift.go` | `ZRL-D1`, `ZRL-D5`, `ZRL-D9` |
| `s2` | `internal/paths/`, `internal/svcendpoint/`, `internal/cli/run/keeper*.go`, `hostdaemonsupervise.go`, `assemble_parts.go`, `contracttags.go`, `liveapply*.go`, `internal/cli/check/` | `ZRL-D2`, `ZRL-D3`, `ZRL-D4`, `ZRL-D6`, `ZRL-D10`, `ZRL-D11` |
| `s3` | `internal/brokerscope/`, `internal/callbrokerinput/`, `internal/brokerhook/`, the broker daemons, `internal/cli/run/launchinput.go` | `ZRL-D13` |
| `s5` | `internal/changetiming/`, `internal/cli/run/` (`liveapplyplan.go`, `contracttags.go`) | `ZRL-D7`, `ZRL-D13` |
| `s6` | `internal/sharedartifacts/`, `internal/internaldaemon/`, `internal/cli/run/` (`keeperlive.go`, `liveapplybrokers.go`) | `ZRL-D4`, `SDA-D3` |
| `s7` | `internal/config/effectiveconfig.go` (new), `internal/cli/run/` (`preflight.go`, `liveapply.go`) | `ZRL-D12` |
| `s8` | `internal/cli/run/` (`run.go`, `prepare.go`, `mechanicsfacts.go`) | `LA-D7`, `ZRL-D12` |
| `s9` | `internal/supervisor/`, `cmd/yolo-jaild/`, `internal/entrypoint/runtime.go` | `AD-D1`, `AD-D3`–`AD-D5` |
| `s10` | `internal/cli/run/` (`run.go`, `profiledaemons.go`, `sessionsnapshot.go`), `internal/packload/profileserved.go` | `AD-D1`–`AD-D6` |
| `s11` | `internal/awscredadapter/`, `internal/wirebridged/` | `AD-D4`, `AD-D7` |
| `s4` | changed packages plus `docs/design/` | all decisions and delivery verification |

## Traps

- A read-only `status` absence cannot confirm cleanup after a lost activation reply. `cancel-activation(name, request_id)` must establish the tombstone and wait for matching work to finish; only then may it acknowledge cleanup.
- The keeper must not acknowledge cancellation while a matching child or endpoint remains. Context expiry before the postcondition is `cleanup_unconfirmed`, not `canceled_before_publish`.
- `http_proxy` activation and rebinding stay restart-only on Podman because its client-facing in-jail HTTP adapter is a second hop. Only mediated grants for an already-running proxy are live.
- Never move launch-time endpoint files out of `/run/yolo-services` as part of this work, and never publish a live-activated endpoint there.
- `yolo config drift` is pure: no keeper calls, no mutable failure cache, and no `jailhistory` reads. Witness failures and cleanup uncertainty belong in history.
- Cancellation and rollback are ownership-scoped. Never tear down an already-recorded `created: false` or `preserved_existing` broker.
- `config-boot.json` is workspace-only, `config-assembled.json` is frozen at launch, and the jail can write both. Neither is the source for attach briefings; the host-private effective-config record is (`ZRL-D12`).
- On Podman, passing the effective config to `refreshJailBriefings` is not enough: the saved launch briefing (`facts.Briefing`, `appliedWorkspaceMechanics`) overwrites the fields built from it, so applied live keys would still be missing.
- There is no `livePolicy` publisher to build. The Go `livePolicy` and `approvalLivePolicy` fields are test-only; production policy travels in the broker scope file and policy snapshot, which brokers already re-read at every decision (`ZRL-D13`).
- A daemon started from a `/2` launch input refuses a scope file that has a policy snapshot. Never add one to a jail launched without it.
- Reachability is proved on a real rootless host, not by nested Podman; record `podman info --format '{{.Host.Security.Rootless}}'` for that witness.

## Tasks

### Task s1: Complete the 75-key audit and structured drift surface

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/changetiming/`, `internal/config/workspacescope.go`, `internal/config/provisioners.go`, `internal/cli/configdrift.go`, tests in `internal/cli/run/` that pin these outcomes, `docs/design/zero-restart-live-operation.md` ([§2.3](zero-restart-live-operation.md#23-completing-the-changetiming-key-audit-and-safe-promotions-zrl-d1-zrl-d7) table only, when a new key must be added)
- **Verify:** targeted short tests for `internal/changetiming`, `internal/config`, and `internal/cli` covering classification and drift JSON
- **Criteria:**
  - **c1:** Every `schemaRows` key (76 at `736ee96df`; the 75 in this task's title is the earlier count, kept because the title names the task) has exactly one audit bucket, as listed in design [§2.3](zero-restart-live-operation.md#23-completing-the-changetiming-key-audit-and-safe-promotions-zrl-d1-zrl-d7), and an explicit setup-aware reason; no key falls through to unexplained `at next restart`. A test compares the buckets with `schemaRows` as sets in both directions and asserts no literal total. `mcp_sign_in_store` is in bucket 6 with the per-setup outcomes that section gives: `not applicable` on Podman and Apple Container, `next session` on `macos-user`, `applied now` at the host (added to `hostApplyConsumedKeys`), and `user scope only` in workspace config. A key that joins `schemaRows` later is placed by that section's rule, not raised as a conflict (`ZRL-D1`).
  - **c2:** `repo_instructions`, `perf_logging`, and `skill_imports` receive the settled next-session disposition, while two-hop `http_proxy` activation/rebinding remains restart-only on Podman and mediated grants for an already-running proxy remain live (`ZRL-D4`, `ZRL-D7`).
  - **c3:** `yolo config drift --json` emits the sorted contract from the design, preserves exit codes, reports `user_scope_checked: false` in jail, and classifies purely from frozen launch facts and effective config (`ZRL-D5`, `ZRL-D9`).
  - **c4:** The `provisioners` workspace/user-scope validator mismatch is aligned without broadening workspace approval authority.

### Task s2: Build the keeper doorway, fenced cancellation, witness, and reconciliation

- **After:** s1
- **Seat:** tricky
- **Waits on questions:** none
- **Scope:** `internal/paths/`, `internal/cli/run/`, `internal/svcendpoint/`, affected single-hop client wrappers, internal probe command, and `internal/cli/check/`
- **Verify:** targeted race tests for keeper protocol, live apply, endpoint lookup, witness failure, cancellation, rollback ownership, and orphan reconciliation
- **Criteria:**
  - **c1:** Every fresh Podman launch mounts an empty host-owned live endpoint directory read-only, advertises `live-host-brokers` only with the mount, and creates the host-private keeper control socket with the settled permissions and peer-UID verification (`ZRL-D2`, `ZRL-D3`, `ZRL-D10`).
  - **c2:** The keeper implements `status`, `activate-broker`, `cancel-activation`, and `deactivate-broker`; maintains `active`, `inFlight`, and fail-closed capped `canceled` tables; supervises spawned brokers; and atomically publishes only to the read-only live directory (`ZRL-D2`, `ZRL-D6`).
  - **c3:** A lost reply always uses `cancel-activation(name, request_id)`. An empty or separate `status` result never confirms cleanup. Cancellation tombstones before admission can race it, waits for a matching in-flight spawn to exit, and acknowledges only after its endpoint and owned child are absent (`ZRL-D11`).
  - **c4:** The keeper does not acknowledge cancellation while matching work remains. Cleanup-context expiry is an error, `apply` records `cleanup_unconfirmed`, and the next apply/check/stop path can reconcile the orphan (`ZRL-D6`, `ZRL-D11`).
  - **c5:** The in-jail probe reads the live endpoint, matches the keeper certificate fingerprint, and completes pinned TLS plus token acknowledgement before a key folds into config. Witness failure rolls back only an owned activation and uses a separate cleanup budget (`ZRL-D11`).
  - **c6:** Event-driven fault tests cover delayed admission after an independent empty status, mid-spawn cancellation, lost reply after publication, rollback activation-ID mismatch, incomplete termination at deadline, and established-broker preservation (`ZRL-D8`, `ZRL-D11`).
  - **c7:** File permission, read-only mount, fingerprint mismatch, forged launch-time endpoint, and socket permission tests pin the doorway's provenance boundary (`ZRL-D3`, `ZRL-D10`).

### Task s3: Wire live policy, effective briefings, and additive daemons

> This task now covers only the broker and launch side of live policy. The rest of its earlier scope moved to s5–s11, because the whole was more than one build run could finish. The title is kept because it names the task.

- **After:** s2
- **Seat:** tricky
- **Waits on questions:** none
- **Scope:** `internal/brokerscope/`, `internal/callbroker/`, `internal/callbrokerinput/`, `internal/brokercore/`, `internal/brokerhook/`, `internal/ghbroker/`, `internal/config/onrequest.go` and its test, `internal/cli/run/` (`launchinput.go`, `callbrokerpolicy.go`, `snapshotapply.go`, `privatehttpclients.go`, and tests that pin the launch input version), `docs/reference/scoped-broker-policy/`, `docs/reference/live-config-apply.md`, `docs/reference/pack-brokers.md`
- **Verify:** `go test -short ./internal/brokerscope ./internal/callbroker ./internal/callbrokerinput ./internal/brokercore ./internal/brokerhook ./internal/ghbroker ./internal/gitbroker ./internal/config ./internal/cli/run`
- **Criteria:**
  - **c1:** The brokers read `on_request` for each new request, as design ["What is left to build"](zero-restart-live-operation.md#live-policy) settles (`ZRL-D13`). An empty value runs nothing. An unreadable user config runs no hook, logs why, and leaves the request waiting. A hook already running keeps its command. This slice is already written, in commit `bc0b71f2c` (parent `60e60653a`, ref `refs/tillr/runs/run-item-zero-restart-live-operation-s3-a7-n1`). If `internal/brokerhook/requesthookcommand_test.go` is missing from the checkout, take that commit with `git cherry-pick --no-commit bc0b71f2c`; do not write it again. Its three choices stand: a strict config parse, no start-up log line about the hook, and `TestNoOnRequestRunsNothing` rewritten to the new behavior.
  - **c2:** A fresh call-broker launch writes a `yolo.call-broker-launch/3` input (`callbrokerinput.SnapshotLaunchVersion`) and commits policy snapshot sequence 1 before the daemon starts (`ZRL-D13`). `internal/cli/run/launchinput.go` (about line 162) builds the `/2` input today. A `/3` input omits `Roots`, `DefaultReadOnlyRoots`, `EffectiveCells`, `ReadStanding`, `ReadGrantStanding`, and `ReadWithheld`. The `call-broker-scope` producer in the same file (about line 237) must accept `/3`. For the first commit, add one function to `internal/brokerscope/snapshotcommit.go` that creates sequence 1 and refuses a scope file that already has a snapshot. `ReplacePolicyContext` cannot do it, because it refuses a file with none. Reuse `PreparePolicyLocked`, `policyRoots`, `write`, and `brokerlock.WithTransactionContext`. Its content is the gate's approval: reuse `proposedSnapshot` from `snapshotapply.go`, which already calls `workspaceAsksFromDelivered` (same file) and `composeDefaultReadOnlyRoots` (`launchinput.go`). It copies `Version` and `Binding` from the snapshot it is given, so pass one with those two set and `Sequence` 0. Call the new function in `writeLaunchInput`, after `bindCallInput` and before the service starts. If the gate captured no asks for this broker, that is an error too; today the code skips that case. Put its error on the existing failure path, which removes the input and does not start the broker. There is no fallback to `/2`. Three functions in `internal/brokerscope/policy.go` check the result. `validatePolicy` checks the snapshot: `InputDigest` (the SHA-256 of the delivered input's bytes) and `DeclarationHash` are 64 lowercase hex digits, `Roots` and `Asks.Scopes` are not nil, and `Asks.Requests` is an object. `ReadPolicy` checks the scope file against it: `Repos` and `DefaultReadOnlyRoots` equal the snapshot's, and the scope file's `Widened` is empty. `policyDirectories` requires mode `0700` on the source's directories.
  - **c3:** `callbrokerinput.PublishDelivered` (`delivered.go`, about line 97) accepts `/3`. Both version checks in `privatehttpclients.go` (about lines 522 and 631) accept `/3` and still accept `/2`, because they check a running jail, which may be older. `ValidatePreparedHTTPClientLaunch` (`internal/callbrokerinput/privateclient.go`) requires the scope file's roots to equal the input's. A `/3` input has no roots, so skip that one comparison for `/3`, where the snapshot holds the roots; keep it for `/2`. `olderaskapply.go` (about line 111) stays `/2`-only, because it serves jails launched without a snapshot. Daemons keep accepting `/2`. A jail launched with `/2` is never given a snapshot, and its scope file keeps its bytes when a workspace ask changes.
  - **c4:** Tests go through the launch call site. They cover: a production launch writes `/3` and sequence 1, and the daemon writes its consumer proof; a failed first commit starts no broker; a call-broker the keeper starts live, through the same `writeLaunchInput`, also gets `/3` and sequence 1; a session can attach to a `/3` jail whose HTTP-front broker has approved roots; after an approved apply, a changed `[scopes.<alias>.requests]` ask governs the next call with no broker restart; and a `/2` launch still takes a roots change live. Tests that pin `/2` as the production version are rewritten to `/3`, not relaxed: `callbrokerdisjoint_test.go`, `callbrokerlaunchinput_test.go`, `callbrokerpolicy_test.go`, and `privatehttpclients_test.go` in `internal/cli/run/`, and `delivered_test.go` in `internal/callbrokerinput/`. The `/2` tests in `internal/callbroker/` cover the kept older path and stay.
  - **c5:** The comment above `Launch.MarshalJSON` in `internal/callbrokerinput/launch.go` that says the launch producer remains `/2`, and the reference text that calls `/2` the active version, describe the new state. That text is in the scoped broker policy [overview](../reference/scoped-broker-policy/README.md), [lifecycle and routing](../reference/scoped-broker-policy/lifecycle-and-routing.md), and [policy and scopes](../reference/scoped-broker-policy/policy-and-scopes.md) pages, and in the [live config apply](../reference/live-config-apply.md) and [pack brokers](../reference/pack-brokers.md) references.

### Task s5: Report live policy changes honestly

- **After:** s3
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/changetiming/`, `internal/cli/run/` (`liveapplyplan.go`, `snapshotapply.go`, `contracttags.go`, `mechanicsfacts.go`, and the site that calls `launchContractTagsFor`), `internal/cli/configdrift.go`, and tests beside them
- **Verify:** `go test -short ./internal/changetiming ./internal/cli ./internal/cli/run`
- **Criteria:**
  - **c1:** In `buildApplyPlan` (`liveapplyplan.go`), a changed `call_roots`, `scopes`, or `repos` key takes the outcome of the `changeScope` steps for the broker sources it affects (`ZRL-D13`). Today these keys fall through to `keyOutcome`, which never passes `LiveScope`, so they always report a restart. Reuse `scopeChangeOutcome` for a source whose files differ and `verifiedScopeOutcome` for one that already matches. If the affected sources cannot be told apart, use every source in the plan; that can only delay a fold.
  - **c2:** Such a key folds only when every one of those steps succeeded. `foldApplied` folds a key only if every change naming it took effect, and each `applyChange` names one key, so a scope step that fails while it runs must also hold back `call_roots`, `scopes`, and `repos`. Add that link explicitly; the outcome planned beforehand is not enough. When `blockIncompleteSnapshotApply` or a missing consumer proof stops a source, its scope file keeps its bytes, the keys stay `at next restart` with the reason, and `apply` exits `3`.
  - **c3:** A `repos` change folds only if the scope file's repositories and grants express all of it. Beside the code that turns `[repos.<name>]` tables into approved repositories and grants, list the table fields it reads for that purpose. A change to any other field stays `at next restart` and says why. A test fails when a `repos` field is on neither side of that list.
  - **c4:** `changetiming.Classify` treats `repos` as it treats `scopes`: `applied now` when live scope is proved. `contexts` and `aws_ec2_fences` are `applied now` on Podman with no proof needed, because the broker reads them from user config on every call. `contexts` therefore leaves the live-scope case it shares with `scopes` on Podman today, and keeps its answers for the other backends. `on_request` is `applied now` on Podman only when the jail has the `live-broker-asks` tag, because a broker from an older build read it once at start. Apple Container keeps `no broker runs in this jail` for all of them. The reasons in `restartReasons` (`audit.go`) stop naming a live publisher. `TestMechanicsTimingMatchesProductionPlannerForEveryConfigKey` stays green without being weakened.
  - **c5:** Add the contract tag `live-broker-asks` in `contracttags.go`. It is per launch, like `live-host-brokers`: emitted from `launchContractTagsFor` only when every call-broker of the launch starts from a snapshot, which includes a launch with no call-broker. No attach needs it. `yolo config drift` reports a workspace `scopes` change `at next restart` without the tag, and reads no snapshot or proof. `apply` still decides from the proof.
  - **c6:** Tests run the apply end to end for a changed `call_roots` entry, `scopes` ask, and `repos` request. They cover the applied and folded case, a widening answered `N`, a missing proof, and a scope step that fails while it runs.

### Task s6: Activate the artifact broker through the doorway

- **After:** s5
- **Seat:** tricky
- **Waits on questions:** none
- **Scope:** `internal/sharedartifacts/broker.go`, `internal/internaldaemon/`, `internal/cli/artifacts.go`, `internal/changetiming/`, `internal/cli/run/` (`keeperlive.go`, `keeperlivespawn.go`, `liveapplybrokers.go`, `liveapplyplan.go`, `mechanicsfacts.go`), and tests beside them
- **Verify:** `go test -short ./internal/sharedartifacts ./internal/internaldaemon ./internal/changetiming ./internal/cli ./internal/cli/run` and `go test -race -short -run 'Live|Keeper' ./internal/cli/run`
- **Criteria:**
  - **c1:** A host daemon member `shared-artifacts` in `internal/internaldaemon` serves `sharedartifacts.Broker`. Task t3 of [`shared-data-artifacts-plan.md`](shared-data-artifacts-plan.md) needs the same daemon: whichever task lands first builds it, and the other reuses it. Starting it at a fresh launch, tier roots, private-artifact approval, and pins stay with that plan. The daemon re-reads and validates the declared catalogs and artifacts on every `list` and `ensure`, and answers an error when that read fails. Private artifacts stay refused, as `Broker.handleEnsure` already does.
  - **c2:** The daemon trusts nothing in a jail's request but the artifact reference. `Broker.handleEnsure` today passes `target_path`, or the `target` of a workspace-declared artifact, to `ExposeArtifact` on the host, and a jail controls both. So this daemon refuses any exposure (a target from either place, or mode `cow`) and says to run `yolo artifacts ensure` on the host. It also ignores the request's `jail_id` and `consumer_id` and uses its own. Tests show that a request with an absolute target writes nothing.
  - **c3:** The keeper can activate this broker. `liveBrokerSpec` names a loophole and the keeper takes the command from that loophole's record, but this broker is not a loophole. Give the spawner one built-in case for the name `shared-artifacts`, with a fixed command. A command never comes from the control socket. Leave the config out of this spec, so a changed declaration gives the same spec hash and the running broker is reused rather than refused with `spec_conflict`.
  - **c4:** For a changed `artifacts` or `artifact_catalogs` key, the apply plan starts or reuses that one broker, runs the in-jail witness, and folds both keys on success. The second key rides the first key's step (`changeBrokerRide`). When neither key declares anything any more, the plan stops the broker (`changeBrokerOff`). Orphan and check reporting must know the broker is recorded when either key is in `config-boot.json`; `brokerRecorded` reads only `loopholes` today.
  - **c5:** A jail launched without artifacts has no `paths.SharedArtifactsDirEnv` in its inspected environment and no artifact mount. There the keys stay `at next restart`, with the reason that the folder is mounted only when a jail starts. Do not mount the store in every jail to avoid this: it holds other workspaces' data. `changetiming` gets the `Context.LiveArtifacts` field described in t2 of that plan, unless it already exists, and it is set only from proved facts.
  - **c6:** In a jail, `yolo artifacts list` and `ensure` use the broker when an endpoint resolves, through the live-directory-first lookup `svcendpoint.ResolveEndpoint`, and otherwise behave as today. `ensure` prints the path under `paths.JailSharedArtifactsDir`, not the host path the broker returns.
  - **c7:** Loopholes that need interception, a bind, a device, or an in-jail HTTP adapter stay restart-only (`ZRL-D4`). `liveBrokerIneligible` (`keeperlivespawn.go`) already decides these four. Add a table test over them if none exists, and change no rule. A host-switch loophole, one that runs whenever its pack is selected, is not one of its cases and needs none: `changetiming.Classify` reports `host switch` for it from `Context.HostSwitch`, and `TestHostSwitchOnlyChangesLoopholeTiming` pins that. Leave both as they are.

### Task s7: Record and fold the effective config

- **After:** s5
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/config/effectiveconfig.go` (new) and its test, `internal/cli/run/` (`preflight.go`, `run.go`, `assemble*.go`, `unknownlaunchenv.go`, `liveapply.go`, `mechanicsrecord.go`, `workspaceskills.go`), and tests beside them
- **Verify:** `go test -short ./internal/config ./internal/cli/run`
- **Criteria:**
  - **c1:** The host-private, token-checked record exists exactly as design [§2.5](zero-restart-live-operation.md#25-effective-config-briefings-la-d7-and-additive-in-jail-daemons-ad-d1ad-d7-zrl-d7) describes it (`ZRL-D12`). Start from commit `9d590fd22` (ref `refs/tillr/runs/run-item-zero-restart-live-operation-s3-a3-n1`), which has the record's read, write, and fold functions, their tests, and the `foldApplied` call. It has not been reviewed: check it against that section before relying on it.
  - **c2:** A fresh, unsealed Podman or Apple Container launch writes the record from the config it launched with and passes `YOLO_EFFECTIVE_CONFIG_TOKEN` to the container. That commit does not do this. Write it where `writeLaunchConfigArtifacts` (`preflight.go`) writes `config-boot.json`, and pass the token the way `YOLO_CTX_MOUNTS_TOKEN` is passed. The two tokens stay separate. `macos-user` and sealed launches write no record.
  - **c3:** `foldApplied` updates the record before `config-boot.json`. `workspace` takes its value from `run.current` and `merged` from `run.cfg`, except that `merged` keeps the launch value of `providers`. If the record write fails, neither file folds that path, `apply` warns, and `drift` still lists it. A jail with no trusted record folds `config-boot.json` as today, and no record is created for it. `config-assembled.json` is never rewritten.
  - **c4:** An approved `skill_imports` change runs `resolveFreshSkillImports` (`workspaceskills.go`) after the gate passes and before the key folds, within the `10 s` step budget. An import that cannot be resolved is named and withheld, and does not stop the fold.
  - **c5:** Tests go through the launch and apply call sites. They cover the written record and token, a workspace fold that keeps the user config's part of a merged table, a wrong token, a failed record write, and a jail with no record.

### Task s8: Render attach briefings from the effective config

- **After:** s7
- **Seat:** tricky
- **Waits on questions:** none
- **Scope:** `internal/cli/run/` (`run.go`, `prepare.go`, `mechanicsfacts.go`, `mechanicsrecord.go`, `workspaceskills.go`, `sessioninputs.go`), `internal/jailcontent/`, and tests beside them
- **Verify:** `go test -short ./internal/jailcontent ./internal/cli/run`
- **Criteria:**
  - **c1:** `attachExisting` builds one map from the trusted record and passes it as `cfg` to both `refreshJailBriefings` and `refreshLegacyJailBriefings`, after `applyAtAttach` has run. The table under "What an attach renders" in design [§2.5](zero-restart-live-operation.md#25-effective-config-briefings-la-d7-and-additive-in-jail-daemons-ad-d1ad-d7-zrl-d7) says which keys take today's user config, which follow the session channel, and which keep the record's value (`ZRL-D12`). Build the map in a function of its own that reads no files, so the table can be tested row by row. If composing today's user config fails, those keys use the record's values and the attach warns.
  - **c2:** With a trusted record, the saved launch briefing no longer hides applied keys. Both places that restore it, `facts.Briefing` in `refreshJailBriefingsMode` and `appliedWorkspaceMechanics`, follow the list under "The saved launch briefing must not hide applied keys" in the same section. `updateMechanicsAfterApply` stores the text from the effective map.
  - **c3:** The Apple Container path also renders the `agents_md_extra` text, workspace skills, and skill imports it leaves out today.
  - **c4:** Without a trusted record, the attach renders as today and is not refused. When changes are pending, it prints one line that says the briefing may describe changes this jail does not have, and names `yolo stop`, then `yolo`.
  - **c5:** Tests cover every case under "Attach briefings follow the effective config" in the design's acceptance list, through `attachExisting`.

### Task s9: Let the in-jail supervisor add a daemon

> This task and the two after it build [`attach-daemon-activation.md`](attach-daemon-activation.md) (`AD-D1`–`AD-D7`), and serve as the build plan that design asks for. That design wins on behavior.

- **After:** s2
- **Seat:** tricky
- **Waits on questions:** none
- **Scope:** `internal/supervisor/`, `cmd/yolo-jaild/`, `internal/entrypoint/runtime.go`, `internal/paths/`, and tests beside them
- **Verify:** `go test -race -short ./internal/supervisor ./cmd/yolo-jaild` and `go test -short ./internal/entrypoint ./internal/paths`
- **Criteria:**
  - **c1:** The supervisor reads a second launch-frozen payload, the eligible additions, in the same entry format as `YOLO_JAIL_DAEMONS` plus the declared listen address and whether a caller token is required. It starts none of them at boot. With an empty first payload and at least one eligible addition it stays running; today both `supervisor.Main` and `startJailDaemonSupervisor` return early. With both empty, nothing starts, as today. Task s10 makes the launch write this payload, so until then this code is inactive in real jails.
  - **c2:** The supervisor listens on an owner-only Unix socket in the jail's own runtime directory and answers `status`, `prepare`, `commit`, and `cancel`, as [§3](attach-daemon-activation.md#3-admit-an-addition-not-a-new-environment) of that design specifies. A `yolo-jaild` client subcommand carries one JSON request on standard input. A request names daemons, never commands or tokens. An unknown name, a stale jail instance, a conflicting duplicate, or a message over 1 MiB is refused before anything starts.
  - **c3:** `prepare` reserves an address inside the jail and starts nothing, by the rules in [§4.3](attach-daemon-activation.md#43-addresses-are-settled-in-the-namespace-that-will-bind). An unused reservation is released after 30 seconds. `commit` reads the committed entry snapshot, starts only the missing daemons as children of the supervisor, and gives each only the shared inputs and its own token. Repeating either call for the same handle changes nothing.
  - **c4:** Each start of an added daemon gets its own readiness pipe, using the existing `ready <name>` / `failed <name> <reason>` lines. A restarted child is not ready until it answers again. At the 30-second deadline, only children that never became ready are stopped, with the existing five-second grace. A ready daemon is never stopped by a later failure or by `cancel`.
  - **c5:** Only the jail's main boot may start a supervisor just for eligible additions; an attach never does. The orphan check (`refuseOnOrphanedJailDaemons`) also looks for the eligible additions, since an added daemon can outlive a dead supervisor.
  - **c6:** Tests use a fixture daemon with no credentials and an injected clock. They cover two concurrent commits of one name that start one child, a restart that loses readiness, a daemon that never answers, a lost reply followed by `status`, and every refusal in c2.

### Task s10: Add profile daemons when a session attaches

- **After:** s8, s9
- **Seat:** tricky
- **Waits on questions:** none
- **Scope:** `internal/packload/profileserved.go`, `internal/cli/run/` (`run.go`, `packservices.go`, `profiledaemons.go`, `callertokens.go`, `servedaddresses.go`, `sessionsnapshot.go`, `agentenvfiles.go`, `contracttags.go`, `assemble*.go`), `internal/entrypoint/` where it reads the entry snapshot, `integration/`, and tests beside them
- **Verify:** `go test -short ./internal/packload ./internal/entrypoint ./internal/cli/run`, plus the new integration test by name
- **Criteria:**
  - **c1:** A fresh container launch freezes the eligible additions: the profile-served daemons `jailDaemonsFor` leaves out only because no selected agent needs them (`packload.UnselectedProfileServedDaemons`), when their packs, mounts, grants, and host services are already part of this launch. It then advertises a new contract tag for the protocol. A daemon with a missing prerequisite is not eligible.
  - **c2:** When `missingProfileServedDaemons` finds a daemon that is eligible in a jail with the tag, `attachExisting` adds it instead of taking the restart-or-refuse path. A daemon that is not eligible, or a jail without the tag, keeps today's path. The running set comes from the supervisor's `status`, not from the frozen `YOLO_JAIL_DAEMONS`. An `http_proxy` adapter is never eligible (`ZRL-D4`).
  - **c3:** The order is the one in [§4.1](attach-daemon-activation.md#41-attach-ordering) of that design. Two things in `attachExisting` must move. The missing-daemon check runs before the session is counted, but the control requests must run after. The launch lock is released before the entry snapshot is written, but an attach that adds a daemon must hold it until the daemon is ready. An attach that adds nothing keeps its timing, except that its snapshot is pinned before the lock is released.
  - **c4:** The host keeps one record per jail of every daemon ever admitted, with its token and address, beside the entry snapshots. It writes the record before `commit`, never changes an existing entry, keeps entries after a profile is deselected, and removes the record with the other credential files once the jail is known gone.
  - **c5:** Each failure ends as [§5.2](attach-daemon-activation.md#52-outcomes-are-explicit) of that design says. A failed addition refuses this entry only, names the daemon and its log, and leaves sibling sessions and ready daemons alone. `YOLO_ALLOW_UNREACHABLE_SERVICES=1` lets the entry through with the failure printed.
  - **c6:** An integration test uses a fixture pack: a jail starts without the daemon, a later attach with the profile gets it, a second attach reuses the same token and address, and closing the first session stops neither the daemon nor its sibling. A unit test at the `attachExisting` call site covers an old jail and a refused addition.

### Task s11: Bring the AWS adapter and wire bridge into the protocol

- **After:** s10
- **Seat:** tricky
- **Waits on questions:** none
- **Scope:** `internal/awscredadapter/`, `internal/wirebridged/`, `internal/cli/run/` (`profiledaemons.go`, `run.go`), `docs/reference/wire-bridge.md`, `docs/reference/providers.md`, and tests beside them
- **Verify:** `go test -short ./internal/awscredadapter ./internal/wirebridged ./internal/cli/run` and `go test -race -short ./internal/wirebridged`
- **Criteria:**
  - **c1:** The AWS credential adapter reports `ready` on its readiness pipe once it holds its token and its listener is bound, and `failed` with a reason otherwise. Ready does not mean the AWS login is valid. Core gains no special case for AWS.
  - **c2:** An idle wire bridge takes its first plan from the committed entry snapshot, after the daemons it depends on are ready, and acknowledges that exact plan. The appearance of an endpoint file does not count. A later rewrite of the shared files does not change the plan, even after a restart ([§7](attach-daemon-activation.md#7-an-existing-wire-bridge-route-is-immutable) of that design).
  - **c3:** A bridge that is already serving is never restarted or changed. An entry whose routes all match the serving plan reuses it. An entry with a missing or different route is refused before any pointer is delivered, naming the conflicting selection and the two ways on: a supported profile, or a fresh jail once sibling sessions end (`AD-D7`).
  - **c4:** Tests cover c1–c3 with no cloud credential and no provider request. The two reference documents stop saying that a profile-served daemon starts only at a fresh launch.

### Task s4: Join and verify the delivery

- **After:** s2, s3, s5, s6, s7, s8, s9, s10, s11
- **Seat:** verify
- **Waits on questions:** none
- **Scope:** all paths changed by s1–s3 and s5–s11, and `docs/design/zero-restart-live-operation-plan.md`
- **Verify:** combined targeted checks from s1–s3 and s5–s11, `git diff --check`, and `tillr-item sync --check-plan docs/design/zero-restart-live-operation-plan.md --root . --json`
- **Criteria:**
  - **c1:** Targeted audit, keeper, witness, policy, artifact, briefing, and supervisor checks pass together, including race coverage for keeper cancellation and rollback ownership (`ZRL-D8`).
  - **c2:** `yolo check` truthfully reports doorway readiness and unrecorded live brokers, while `yolo history` carries pending and `cleanup_unconfirmed` records with the next commands required by the design.
  - **c3:** Pre-existing jails and unsupported setups degrade to `at next restart` without attach refusal; supported Podman setup behavior is proved on a real rootless host with rootless status recorded.
  - **c4:** The final diff contains no in-jail apply trigger, mutable pack-tree swap, persistent drift failure cache, endpoint-directory relaxation, or live two-hop proxy adapter, and introduces no unrelated CLI/config surface.
  - **c5:** `git diff --check` and the store-free plan validator report no findings; this remains an accepted `DECIDED` companion plan.

## Delivery order

1. Land s1 as the pure classification and reporting foundation.
2. Land s2 in bounded pieces: endpoint mount/control socket, protocol and supervision, endpoint discovery/witness, then apply cleanup/reconciliation and fault tests.
3. Land s3, then s5. After s5, s6 and s7 can be built side by side. Both edit files in `internal/cli/run/`, so the second to land merges the first. Then land s8.
4. s9 needs only s2 and can be built beside any of those. Land s10 after s8 and s9, because s8 and s10 both edit `attachExisting`, then s11.
5. Each of these tasks is one commit that leaves its own checks green. If a task's block disagrees with the tree in more than a moved line or a renamed helper, stop and report what differs.
6. Run s4's combined verification; leave broad landing-gate and real-host integration coverage to the landing workflow rather than expanding the implementation to unrelated failures.
