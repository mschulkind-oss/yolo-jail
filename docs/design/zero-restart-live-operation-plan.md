---
title: "Zero-restart live operation: implementation plan"
date: 2026-12-25
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Task s1, then deliver the keeper doorway and cancellation protocol in Task s2 before wiring policy, briefings, and in-jail daemons"
depends-on:
  - zero-restart-live-operation.md
tags: [plan, live-apply, brokers, changetiming, zero-restart]
summary: "Implementation hand-off for the accepted full changetiming key audit, keeper-owned live-broker doorway, fenced lost-reply cleanup, in-jail witness, live policy publication, effective-config briefings, and additive daemon activation."
---

# Zero-restart live operation: implementation plan

**Design:** [`zero-restart-live-operation.md`](zero-restart-live-operation.md). This plan implements the accepted `ZRL-D1`–`ZRL-D13` decisions and does not reopen them.

**Precedence:** the design governs behavior, the current tree governs exact call sites, and this plan is the first thing to be wrong. Preserve [`OQ-PK2`](../reference/pack-system.md#oq-pk2), [`OQ-LA6`](../reference/live-config-apply.md#OQ-LA6), the single approval gate, no-automatic-restart behavior, the immutable pack tree, and the launch-time endpoint exposure described by the design.

## Current state

The design is accepted. The `changetiming` key audit, host-private keeper control protocol, read-only live endpoint directory, in-jail witness, live host-policy publication, effective-config briefings, and additive in-jail daemon protocol remain implementation work. The plan must be checked against HEAD before implementation and must pin the lost-reply race described in `ZRL-D11` rather than treating a status snapshot as cleanup proof.

## Map

| Slice | Paths | Design decisions |
| :--- | :--- | :--- |
| `s1` | `internal/changetiming/`, `internal/config/`, `internal/cli/configdrift.go` | `ZRL-D1`, `ZRL-D5`, `ZRL-D9` |
| `s2` | `internal/paths/`, `internal/svcendpoint/`, `internal/cli/run/keeper*.go`, `hostdaemonsupervise.go`, `assemble_parts.go`, `contracttags.go`, `liveapply*.go`, `internal/cli/check/` | `ZRL-D2`, `ZRL-D3`, `ZRL-D4`, `ZRL-D6`, `ZRL-D10`, `ZRL-D11` |
| `s3` | `internal/brokerscope/`, `internal/callbroker/`, `internal/callbrokerinput/`, `internal/brokercore/`, `internal/brokerhook/`, `internal/ghbroker/`, `internal/gitbroker/`, `internal/changetiming/`, `internal/cli/run/` (`launchinput.go`, `callbrokerpolicy.go`, `contracttags.go`, `prepare.go`, `run.go`, `liveapply.go`, `liveapplyplan.go`, `snapshotapply.go`, `mechanicsrecord.go`, `mechanicsfacts.go`, `workspaceskills.go`, `assemble*.go`, the new effective-config record), `internal/config/`, `internal/jailcontent/`, `cmd/yolo-jaild/`, `internal/supervisor/`, `docs/reference/scoped-broker-policy/` | `ZRL-D7`, `ZRL-D12`, `ZRL-D13` |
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

- **After:** s2
- **Seat:** tricky
- **Waits on questions:** none
- **Scope:** `internal/brokerscope/`, `internal/callbroker/`, `internal/callbrokerinput/`, `internal/brokercore/`, `internal/brokerhook/`, `internal/ghbroker/`, `internal/gitbroker/`, `internal/changetiming/`, `internal/cli/run/`, `internal/config/`, `internal/jailcontent/`, `cmd/yolo-jaild/`, `internal/supervisor/`, `docs/reference/scoped-broker-policy/` (the text that says production launches use `/2` and write no snapshot)
- **Verify:** targeted short tests for the first policy snapshot at launch, live policy changes, `on_request` read per request, the effective-config record, briefing refresh, and supervisor add/attach behavior
- **Criteria:**
  - **c1:** Running brokers take `call_roots`, `scopes`, `contexts`, `repos`, `aws_ec2_fences`, and `on_request` changes without a restart, by the path the design gives for each key under ["How policy changes reach a running broker"](zero-restart-live-operation.md#live-policy) (`ZRL-D7`, `ZRL-D13`). That path is the existing broker scope file, policy snapshot, and host user config, which brokers re-read at every decision; build no new file, socket, push, or keeper verb. Build all four pieces that section lists under "What is left to build": the first policy snapshot at launch (`/3` launch input), `on_request` read for each request, honest outcomes and folding in the apply plan and the `changetiming` reasons, and the `live-broker-asks` contract tag for `drift`. A broker without the needed proof is left unchanged, its key stays `at next restart`, and `apply` exits `3`. Tests cover each case under "Policy changes reach a running broker" in the design's acceptance list, through the launch, apply, and broker call sites.
  - **c2:** Artifact and other eligible single-hop brokers activate through the Task s2 doorway; ineligible host-switch, interception, bind/device, and HTTP-adapter cases remain restart-only (`ZRL-D4`, `SDA-D3`).
  - **c3:** Attach renders briefings and skills from effective config, so applied live keys appear next session while unapplied restart-only edits do not leak in (`LA-D7`, `ZRL-D7`). The source is the host-private, token-checked effective-config record in design [§2.5](zero-restart-live-operation.md#25-effective-config-briefings-la-d7-and-additive-in-jail-daemons-ad-d1ad-d7-zrl-d7) (`ZRL-D12`), not `config-boot.json` or `config-assembled.json`. A fresh Podman or Apple Container launch writes it. `foldApplied` updates it before `config-boot.json`, taking merged values from `run.cfg`; `config-assembled.json` is not rewritten. User-config edits are not folded: that section's table says which keys take today's value, which follow the session channel, and which wait for a restart. An approved `skill_imports` change resolves its imports before it folds. A jail with no trusted record keeps today's rendering and still attaches. Tests cover each case under "Attach briefings follow the effective config" in the design's acceptance list, through the attach and apply call sites.
  - **c4:** The `yolo-jaild` supervisor `add` protocol implements only launch-frozen profile-served additive daemons and does not alter sibling routes or live-spawn a new `http_proxy` adapter (`AD-D1`–`AD-D7`).

### Task s4: Join and verify the delivery

- **After:** s2, s3
- **Seat:** verify
- **Waits on questions:** none
- **Scope:** all paths changed by s1–s3 and `docs/design/zero-restart-live-operation-plan.md`
- **Verify:** combined targeted checks from s1–s3, `git diff --check`, and `tillr-item sync --check-plan docs/design/zero-restart-live-operation-plan.md --root . --json`
- **Criteria:**
  - **c1:** Targeted audit, keeper, witness, policy, briefing, and supervisor checks pass together, including race coverage for keeper cancellation and rollback ownership (`ZRL-D8`).
  - **c2:** `yolo check` truthfully reports doorway readiness and unrecorded live brokers, while `yolo history` carries pending and `cleanup_unconfirmed` records with the next commands required by the design.
  - **c3:** Pre-existing jails and unsupported setups degrade to `at next restart` without attach refusal; supported Podman setup behavior is proved on a real rootless host with rootless status recorded.
  - **c4:** The final diff contains no in-jail apply trigger, mutable pack-tree swap, persistent drift failure cache, endpoint-directory relaxation, or live two-hop proxy adapter, and introduces no unrelated CLI/config surface.
  - **c5:** `git diff --check` and the store-free plan validator report no findings; this remains an accepted `DECIDED` companion plan.

## Delivery order

1. Land s1 as the pure classification and reporting foundation.
2. Land s2 in bounded pieces: endpoint mount/control socket, protocol and supervision, endpoint discovery/witness, then apply cleanup/reconciliation and fault tests.
3. Land s3 after the doorway and baseline-folding behavior are stable.
4. Run s4's combined verification; leave broad landing-gate and real-host integration coverage to the landing workflow rather than expanding the implementation to unrelated failures.
