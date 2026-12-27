---
title: "Scoped broker policy: lifecycle, snapshots, and routing"
status: accepted
stage: CURRENT
verified: 2026-12-26
verified_commit: 19c8f5116
covers:
  - internal/callbroker/daemon.go
  - internal/callbroker/hold.go
  - internal/callbroker/authority.go
  - internal/callbroker/snapshot_reader.go
  - internal/callbroker/context.go
  - internal/callbroker/executor.go
  - internal/callbroker/httpfront.go
  - internal/brokerscope/
  - internal/callbrokerinput/
  - internal/cli/run/launchinput.go
  - internal/cli/run/snapshotapply.go
  - internal/cli/run/liveapplyplan.go
tags: [brokers, lifecycle, snapshots, live-apply, routing, contexts]
summary: "Unified broker approval lifecycle and budgets, live policy snapshot and consumer-proof mechanics, declaration gate rules, and declaration-owned host execution routing."
---

# Scoped broker policy: lifecycle, snapshots, and routing

**Status:** Verified 2026-12-26 against `19c8f5116`.

All four operation brokers share one request, notification, in-call hold, and shutdown lifecycle. Generic brokers additionally support declaration-owned host execution contexts and a launch-bound live policy snapshot protocol (`yolo.broker-policy/1` / `yolo.call-broker-launch/3`) that decouples gate-approved workspace asks from immutable launch inputs.

## Unified broker lifecycle and budgets

`callbroker.Main` (serving both CLI and HTTP fronts), `gitbroker`, and `ghbroker` implement the same observable lifecycle:

- **Filing and notifications:** an asking call files one durable request or joins an identical pending one. The user's `on_request` hook (`brokerhook.Runner`, started via `StartOnRequest`) runs once per filed request; a join never notifies. Hook failure or stdout is recorded and never grants consent. Publication failures are reported (`PublishFailed`) and are never authoritative.
- **In-call hold outside the lock:** every broker holds an asking call briefly for an in-place answer while **not** holding the source lock, so concurrent calls on the same source proceed normally. If answered within the hold, the broker reacquires the source lock, revalidates under fresh authority, spends, and dispatches with a fresh execution budget (preventing a late answer from starving execution).
- **Outcomes:** client timeout returns pending with the request ID (the request persists for `approvalwait.Wait`); client disconnect ends the hold with no dispatch while keeping the request pending; two identical calls holding on one joined request let one exact answer run one call while the other receives once-used; broker shutdown calls `Store.End`, closing that launch's pending requests as refused and waking waiters while preserving workspace-held grants.
- **Host program placement:** at pin time, after symlink resolution, the generic CLI executor applies `brokercore.PlacementRefusal` against the approved workspace. A host binary residing inside the workspace (outside native exemptions) refuses the source.

## Live policy snapshots and `config apply`

To deliver narrowed or widened workspace asks to a running generic broker without relaunching — and without reading raw workspace files — the snapshot architecture splits mutable asks from immutable launch contracts:

- **Immutable launch input (`/2` vs `/3`):** On `yolo.call-broker-launch/2`, `selectedCallBrokerLaunchInputWithDefaults` carries disjoint frozen `Roots` (workspace-approved) and `DefaultReadOnlyRoots` (non-suppressed user defaults), and `daemon.go` verifies both slices against the scope file at startup. On `yolo.call-broker-launch/3` (`callbrokerinput.SnapshotLaunchVersion`), launch input freezes only the declaration hash, program and classifier identities, and host environment names: both `MarshalJSON` and `ValidateAuthorityVersion` reject frozen authority (`roots`, `default_read_only_roots`, `effective_cells`, read standing), even as `null`. `/2` and `/3` inputs never pair across mismatched versions.
- **Private policy snapshot (`internal/brokerscope`):** gate-approved workspace asks (source-scope `read`, cell requests, and `[scopes]` requests) plus disjoint composed `Roots` and `DefaultReadOnlyRoots` and policy model live in a private sidecar file (`0600`) bound to launch ID, source, workspace, declaration hash, input digest, and a monotonic sequence number. `brokerscope.ReplacePolicyContext` writes the immutable sidecar first and commits its locator alongside mirrored `File.Repos` and `File.DefaultReadOnlyRoots` atomically under the source lock. On `/2`, `yolo config apply` recomposes both disjoint lists via `config.ComposeCallRoots` and replaces them atomically (`ReplaceScopeRootsContext` / `ReplaceScopeRootsCheckedContext`), and bound CLI/HTTP daemons refresh both `classifier.Roots` and `classifier.DefaultReadOnlyRoots` at every live-authority boundary.
- **Exclusive reader (`callbroker/snapshot_reader.go`):** a `/3` daemon reads its workspace asks solely from the committed snapshot at every effect boundary (`snapshotPolicy`, `currentSnapshot`) and never consults legacy grant files for snapshot-held asks. User ceilings, contexts, and routes are never stored in the snapshot; they are read fresh from host user config in one generation per boundary.
- **Daemon-authored consumer proof (`brokerscope/consumer.go`):** `yolo config apply` never assumes a running broker reads snapshots (older brokers decode scope files leniently and ignore unknown keys). A consuming daemon publishes its own private `SnapshotConsumer` record bound to its live lease and PID. Before applying any changed ask, `verifySnapshotConsumer` proves that record under the source lock; without proof, apply changes nothing for that source (roots included), classifies the step as pending (`outcomeSnapshotPending` / `outcomeOlderAskPending`), and exits nonzero naming the jail to stop. Roots-only changes on legacy non-consuming brokers keep the baseline root-apply path.
- **Failure semantics:** if snapshot or ancillary grant installation fails, apply writes a sequence-aware refusal marker under the same lock so the broker refuses every call for that source until repaired or relaunched; if the marker itself cannot be written, apply exits nonzero and states that the old policy remains live.
- **What a fresh launch writes:** a fresh call-broker launch writes launch input `yolo.call-broker-launch/3`. Its input carries no roots, default roots, effective cells, or read standing; the policy (roots, default roots, and asks) lives in the policy snapshot that the scope file names. The launch commits policy snapshot sequence 1 before the daemon starts. If that commit fails, or the asks captured for the broker are missing, the launch starts no broker and leaves no input file. There is no fallback to `/2` for a new launch.
- **Approved workspace asks reach the running broker:** for a `/3` launch, an approved workspace ask (`[scopes.<alias>.requests]`) or a roots change reaches the running broker's next call after `yolo config apply`. The apply commits a new snapshot sequence, and the broker re-reads the snapshot at every decision. The apply needs a verified consumer proof for that source; without one it reports the change `at next restart`.
- **Older jails keep `/2`:** a call-broker jail launched by an older yolo keeps `yolo.call-broker-launch/2`, whose input freezes the asks. Daemons still accept `/2` for those launches. Such a jail takes a workspace ask change only at its next launch, but its roots still change live.

## Declaration changes at the config gate

A source with no approved root, no requested root, and no eligible user-derived default root is **inactive**: selection alone raises no scope prompt, writes no scope record, and starts no classifier or host binary on any call. Under owner ruling [`AR-D4`](README.md#AR-D4), when a non-dormant source has **only** host-user-authored read-only default roots (and no workspace `[call_roots]` or prior workspace root record), `compareScope` hands over `approvedDefaultRoots` directly without raising a per-workspace gate prompt and without writing anything into workspace `.scope.json`; launch output still discloses the active user-derived defaults and their declaring `[scopes.<alias>]`. When a source has workspace-declared `[call_roots]`, the full [`SBP-D26`](README.md#SBP-D26) gate applies: first activation discloses roots and declaration together, and when an active workspace-declared source's declaration hash changes with roots unchanged, the gate presents a dedicated declaration-change prompt listing removed and added disclosure lines (with no `.git/config` origin or added/removed root counts) and refuses the source under both old and new declarations until approved. Origin wording matches root mode (declaring file for declared roots; `.git/config` for remote-derived roots), and pack read/exec trust disclosures remain unchanged.

## Execution contexts and routing

A CLI-front `[call_broker]` manifest may declare a `[call_broker.context]` block (`loopholedecl.CallBrokerContext`, hashed with the declaration) specifying nonsecret string fields, the host environment variable each field sets, host variables to unset on routed calls, and `route_anchors` (required non-empty subset of `anchors` in `segment` mode; omitted in `exact` mode where every scope is routable). Declaring a context block on an HTTP-front manifest is a load error.

- **Host-only config:** users define `[contexts.<name>]` (`source` + declared fields) and attach `context = "<name>"` to `[scopes.<alias>]` in user config only. Workspace files cannot declare contexts or routes, classifiers never receive field or environment values, and jail flags (`--profile`, `AWS_PROFILE`, etc.) remain refused.
- **Selection (`callbroker.routedContextFor`):** among applying scopes carrying `context`, the most specific scope selects the context using the shared `ScopeMatcher` order (a rule and a route may match different scopes). Absent a matching route, the pinned default host environment runs. Two routes at one scope fail at load; a multi-operation call selecting differing contexts is refused; a broken matched context fails the call and **never falls back** to the default context.
- **Environment application and redaction (`callbroker/context.go`):** core copies the pin-time captured environment per call, unsets declared names (for AWS, `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN` so static credentials never override `AWS_PROFILE`), sets declared field variables byte-for-byte without trimming, and redacts field values from output.
- **Approval binding (`brokerstore.ContextIdentity`):** hashes source, declaration hash (including set/unset rules), context name, field names/values, and matched scope resource. The default context adds nothing to digests or timed keys. Editing a route or context changes the identity live (user config is re-read per boundary), invalidating pending requests, unspent answers, and timed entries. Approvers see only the context **name**, never field values. Profile names are trusted host selectors: changing what a profile resolves to inside host AWS config is neither detected nor bound, and `aws-auth` stays a separate boundary.

## What lifecycle and routing do not do

The launcher never writes a consumer proof on a daemon's behalf, routed execution never retries in the default environment, user config changes after launch never mutate the pin-time captured base environment, and `aws-auth` credentials are never constrained by broker routes or rules.

## Current values

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Classifier per-process / whole-call budget | `2s` / `30s` (`64 KiB` reply cap) | `callbroker.classifierDeadline`, `classificationBudget`, `classifierLimit` |
| Generic decide / hold / fresh execute budgets | `30s` / `30s` / `30s` (`20ms` poll) | `callbroker.decideBudget`, `holdBudget`, `executeBudget`, `holdPollInterval` |
| Generic front connection / dial / HTTP seal | `100s` (10s margin) / `5s` / `30s` | `callbroker.connectionBudget`, `forwardDialBudget`, `httpFrontSealTimeout` |
| AWS EBS upload execution budget override | `4h` | `callbroker.ebsUploadBudget` (`internal/callbroker`) |
| Generic front exit codes | `64` refused, `72` once-used, `75` pending | `callbroker.verdictExit` (`internal/callbroker`) |
| `approvalwait.Wait` exit codes | `0` allow, `72` used, `75` pending, `77` deny, `78` expired, `79` closed | `internal/approvalwait` |
| Launch input versions | `yolo.call-broker-launch/3` (`SnapshotLaunchVersion`, written by every fresh launch); `/2` only for jails launched by an older yolo, still accepted by daemons | `internal/callbrokerinput` (`launch.go`) |
| Snapshot / consumer / scope file versions | `yolo.broker-policy/1`, `yolo.snapshot-consumer/1`, `FileVersion = 1` | `internal/brokerscope` (`policy.go`, `consumer.go`, `file.go`) |
| Snapshot & consumer bounds and modes | `<= 1 MiB` payload, `<= 4096` roots, `<= 4096` scopes; dirs `0700`, files `0600` | `internal/brokerscope` (`validatePolicy`, `consumer.go`) |
| Context field bounds (config vs. store) | Config load: `<= 1024 B`; store `ContextIdentity`: `<= 8192 B`/field, `<= 65536 B` total, `<= 64` fields | `brokerpolicy.ValidateText`; `brokerstore.ContextIdentity` |

## Where the code lives

| Component | Package and anchors |
| :--- | :--- |
| Generic daemon, hold loop, budgets, placement, HTTP front | `internal/callbroker` (`Main`, `hold.go`, `authority.go`, `executor.go`, `httpfront.go`) |
| Snapshot reader and live policy seam | `internal/callbroker` (`snapshotPolicy`, `currentSnapshot`, `snapshotReadTransaction`) |
| Context selection, env copy, redaction | `internal/callbroker` (`routedContextFor`, `context.go`) |
| Snapshot/consumer storage and atomic replacement | `internal/brokerscope` (`PolicySnapshot`, `SnapshotConsumer`, `ReplacePolicyContext`) |
| Launch input contract and production producer | `internal/callbrokerinput` (`Launch`), `internal/cli/run` (`selectedCallBrokerLaunchInput`, `applySnapshotScope`) |
