---
title: "Pack brokers: build hand-off"
date: 2026-11-04
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Tasks 1–6; HTTP runtime G1–G4/H remain tracked in pack-brokers-http-plan.md"
depends-on:
  - ../reference/pack-brokers.md
  - access-introspection-plan.md
  - pack-brokers-http.md
tags: [plan, broker, packs, extension-point, circleci, local-testing]
summary: "Remaining build tasks to complete docs/reference/pack-brokers.md on HEAD, plus integrated A–F history and HTTP cross-reference."
---

# Pack brokers: build hand-off

**Design stamped at:** dfdb4d078bddc0c5066e40c768cd37be1e862c20

**Precedence:** [../reference/pack-brokers.md](../reference/pack-brokers.md) wins on behavior; the tree wins on cosmetic fact; this plan is advice and first to be wrong. Do not twist source to match it. Stop and report without committing if a named symbol disappears, a proposed red test is not red for the predicted reason, another writer dirties a fenced file, a fix escapes the task fence, or an out-of-scope gate fails.

## Completed (integrated on HEAD)

- **A — Source-neutral approval registry and cell validation:** `runApprove`/`approveAll` resolve selected loophole declarations without hardcoded source branches while keeping git/GitHub revalidation core-owned; removed packs stay listable but cannot be approved.
- **B — Denial note on every source:** `yolo approve --deny --note` records optional feedback in `brokerstore` and `approvalwait.Record`, displayed by `yolo wait` and `yolo history` across git, GitHub, and pack sources.
- **C — Local fixtures and host controls:** `tools/broker-fixture/` and independent pack inputs under `integration/testdata/pack-broker-cli/` and `integration/testdata/pack-broker-http/` provide local CLI/HTTP/GraphQL test services and host controls (`start`, `seed`, `inspect`, `change`, `reset`, `stop`).
- **D — Manifest, scopes, and disclosed defaults:** strict `call_broker` decoding (`internal/loopholedecl/callbroker.go`), declared roots/remotes, resource hierarchy, cells/defaults/max-duration, lookups, floor exceptions, ceiling/request validation, gate disclosure, staged classifier identity, and selected-state fencing are integrated.
- **E — Shared CLI call pipeline and timed answers:** `internal/callbroker` implements the versioned classifier protocol (2 s / 64 KiB / three-round lookup boundary), selected private `launch_input` delivery, host-bound `call-root` scope/lifetime, core CLI executor, audited lookups, and timed multiwrite answers capped by the smallest cell `max_for` and persisted all-or-none ([BX-D17](../reference/pack-brokers.md#BX-D17)–[BX-D19](../reference/pack-brokers.md#BX-D19)), with `BX-D20` hardening and permanent Add/`--remember` kept refused per [OQ-BX7](../reference/pack-brokers.md#OQ-BX7).
- **F — Bounded CircleCI CLI slice:** `packs/circleci/` and `internal/circleciclassify/` implement explicit project-scoped `run list` reads, refusal of unclassified verbs/flags and `api` passthrough, declaration-selected host environment capture, XDG credential fencing, and `integration/circleci_broker_test.go` (`TestCircleCIFakeHostCLIUsesRealClassifier`). Live authentication and positive real grants remain unverified.
- **W-BX1 Mac check witness:** `TestCircleCIFakeHostCLIUsesRealClassifier` passed on macOS (`YOLO_SETUP=podman-self`, 2026-11-09 at `04f300a9e`, 16.19s) and in Nightly macOS Integration run `42833734953` at `4fe6d30d9` (shard 12, 112.34s).
- **Remaining audit-transaction gap (independent of pack activation):** `brokerstore` commits multi-resource working entries with the request rename atomically for grant-state readers, but the required host audit append still precedes that rename. If audit succeeds and the rename fails, the audit log can retain a `decision` entry while the request stays pending with zero new authority (`TestDecideWorkingRequestRenameFailureKeepsTheWholeAnswerPending`).
- **HTTP runtime cross-reference:** [pack-brokers-http.md](pack-brokers-http.md) and [pack-brokers-http-plan.md](pack-brokers-http-plan.md) own HTTP G1–G4 (including G4 Task 4 real-client cell publication and native rootless/macOS per-cell proofs).

## Tasks

### Task 1: Framework status readout and yolo access dispatch for pack brokers

- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/callbroker/`, `internal/cli/access.go`, `internal/cli/access_test.go`
- **Criteria:**
  - **c1:** `{"op":"status"}` is handled on both `CLIHandler` and `HTTPHandler` in `internal/callbroker/`.
  - **c2:** `internal/cli/access.go` dispatches `yolo access [source]`, `yolo access -- <cmd>`, and `yolo access --ask -- <cmd>` source-neutrally across selected pack brokers without hardcoded `github`/`git` branches.
  - **c3:** The Apple Container unreachable readout line is emitted where host daemons are not admitted.
- **Tests first:** add red-first tests in `internal/callbroker/` and `internal/cli/access_test.go` covering `{"op":"status"}` on both `CLIHandler` and `HTTPHandler`, source-neutral `yolo access [source]`, `yolo access -- <cmd>`, and `yolo access --ask -- <cmd>` dispatch for a selected pack broker, and the Apple Container unreachable readout line where host daemons are not admitted.
- **Change:** implement `{"op":"status"}` on `internal/callbroker` (`CLIHandler` and `HTTPHandler`, [BX-D13](../reference/pack-brokers.md#decision-ledger), [§5.1](../reference/pack-brokers.md#51-the-host-broker-framework)) and replace the hardcoded `github`/`git`-only check in `internal/cli/access.go` with source-neutral dispatch over selected pack brokers ([R3](../reference/pack-brokers.md#11-requirements), [§18.2](../reference/pack-brokers.md#18-what-i-would-build-in-order), [§19](../reference/pack-brokers.md#19-what-done-looks-like)), including the Apple Container unreachable readout line.
- **Verify:** `go test -short -timeout 60s ./internal/callbroker ./internal/cli`

### Task 2: CLI pack executor dispatch

- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/callbroker/`
- **Criteria:**
  - **c1:** `{program:<bin>}` resolves from the checksum-pinned staged pack tree in `internal/callbroker/`.
  - **c2:** The pack executor is invoked only after core's decision permits execution, receiving the canonical form on stdin, with stdout/stderr/exit-status relay and audit logging.
  - **c3:** The pack executor is never invoked on refused, ask, or evaluate calls, and credentials are never exposed to the classifier.
- **Tests first:** add red-first tests in `internal/callbroker/executor_test.go` and `internal/callbroker/decision_handler_test.go` verifying `{program:<bin>}` resolution from the checksum-pinned staged pack tree, invocation only after core's decision permits execution with the canonical form on stdin, stdout/stderr/exit-status relay, audit logging, and non-invocation on refused, ask, or evaluate calls (with credentials never exposed to the classifier).
- **Change:** implement `{program:<bin>}` custom pack executor dispatch for CLI call brokers in `internal/callbroker` ([§8.3](../reference/pack-brokers.md#83-the-pack-executor), [OQ-BX1](../reference/pack-brokers.md#OQ-BX1), [§12.2](../reference/pack-brokers.md#122-calls-and-failure-scenarios)). HTTP custom header-only signer wire remains owned by [pack-brokers-http.md](pack-brokers-http.md) ([OQ-HTTP1](pack-brokers-http.md#OQ-HTTP1)).
- **Verify:** `go test -short -timeout 60s ./internal/callbroker`

### Task 3: Working-set creation extraction and cross-source follows

- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/callbrokerinput/`, `internal/callbroker/`
- **Criteria:**
  - **c1:** `joins_working_set.cell` resource extraction on allowed calls is wired through `internal/callbrokerinput/` and `internal/callbroker/`.
  - **c2:** Cross-source `follows = { source, fact }` evaluation reads only the named selected source's workspace working set and never its grants.
- **Tests first:** add red-first tests in `internal/callbroker/` exercising `joins_working_set.cell` resource extraction on allowed calls and cross-source `follows = { source, fact }` evaluation reading only the named selected source's workspace working set (never its grants).
- **Change:** wire `joins_working_set` (`cell` creation extraction and `follows = { source, fact }`) from `internal/loopholedecl/callbroker.go` through `internal/callbrokerinput` and `internal/callbroker` ([§7.4](../reference/pack-brokers.md#74-working-set-rules), [BX-D6](../reference/pack-brokers.md#decision-ledger), [§19](../reference/pack-brokers.md#19-what-done-looks-like)).
- **Verify:** `go test -short -timeout 60s ./internal/callbrokerinput ./internal/callbroker`

### Task 4: Complete CircleCI CLI classifier surface and lookups

- **After:** 3
- **Waits on questions:** none
- **Scope:** `packs/circleci/loopholes/circleci-broker/loophole.toml`, `internal/circleciclassify/`, `integration/circleci_broker_test.go`
- **Criteria:**
  - **c1:** `packs/circleci/loopholes/circleci-broker/loophole.toml` and `internal/circleciclassify/classifier.go` cover the documented verb matrix: `run get/watch/trigger/cancel/approve`, `workflow list/get/rerun/cancel`, `job get/output/artifact`, `testresult list/get`, `pipeline list/run/create`, `envvar list/set/delete`, `context list/get/create/delete`, `context secret list/set/delete`.
  - **c2:** `workflow get` and `job get` read lookups are rooted in approved workspace roots, with `joins_working_set` wired for `trigger_pipelines` and `follows = { source = "git", fact = "branch" }`.
  - **c3:** Explicit refusals with next steps are enforced for `api`, `auth`, `setting`, `env subst`, `extension`, `mcp`, `preflight run`, `runner`, `orb publish`, `namespace delete`, and file-writing flags, verified by unit tests and `integration/circleci_broker_test.go` with no HTTP fallback or live-auth claim.
- **Tests first:** add red-first tests in `internal/circleciclassify/classifier_test.go` and `integration/circleci_broker_test.go` covering the full documented verb matrix, `workflow get` and `job get` lookups, `joins_working_set` (`trigger_pipelines` and `follows = { source = "git", fact = "branch" }`), explicit refusals with next steps, and nested-jail fake-host execution.
- **Change:** expand `packs/circleci/loopholes/circleci-broker/loophole.toml` and `internal/circleciclassify/classifier.go` ([§11.2](../reference/pack-brokers.md#112-classification), [§11.3](../reference/pack-brokers.md#113-refused-with-the-next-step), [§19](../reference/pack-brokers.md#19-what-done-looks-like)) beyond `run list` to cover `run get/watch/trigger/cancel/approve`, `workflow list/get/rerun/cancel`, `job get/output/artifact`, `testresult list/get`, `pipeline list/run/create`, `envvar list/set/delete`, `context list/get/create/delete`, and `context secret list/set/delete`; add `workflow get` and `job get` read lookups rooting in approved workspace roots; wire `joins_working_set`; and enforce explicit refusals with next steps for `api`, `auth`, `setting`, `env subst`, `extension`, `mcp`, `preflight run`, `runner`, `orb publish`, `namespace delete`, and file-writing flags. Keep no HTTP fallback and no live-auth claim.
- **Verify:** `go test -short -timeout 60s ./internal/circleciclassify ./integration`

### Task 5: Pack-author conformance kit command

- **After:** 1
- **Waits on questions:** none
- **Creates:** `internal/callbroker/conformance.go`
- **Scope:** `internal/callbroker/`, `internal/cli/`
- **Criteria:**
  - **c1:** A CLI-invocable conformance kit in `internal/callbroker/conformance.go` wraps `internal/callbrokerconformance` and is wired into `internal/cli/`.
  - **c2:** The conformance kit loads a pack's manifest block, runs fixture calls twice for classifier determinism, compares `act` and `evaluate` verdicts, and verifies every declared lookup classifies as a read.
- **Tests first:** add red-first tests in `internal/callbroker/conformance_test.go` and `internal/cli/` covering manifest block loading, running fixture calls twice for classifier determinism, comparing `act` and `evaluate` verdicts, and verifying every declared lookup classifies as a read.
- **Change:** add a CLI-invocable conformance kit (`internal/callbroker/conformance.go`, wrapping `internal/callbrokerconformance`, plus CLI dispatch in `internal/cli/`) that a pack author runs against a pack ([§18.6](../reference/pack-brokers.md#18-what-i-would-build-in-order), [§19](../reference/pack-brokers.md#19-what-done-looks-like)).
- **Verify:** `go test -short -timeout 60s ./internal/callbroker ./internal/cli`

### Task 6: Nested-jail CLI/HTTP fixture proofs and host demo walkthrough

- **After:** 1, 2, 3, 5
- **Waits on questions:** none
- **Creates:** `integration/packbroker_test.go`
- **Scope:** `integration/packbroker_test.go`, `userguide/guides/pack-broker-demo.md`, `docs/reference/loophole-grants.md`, `docs/reference/loophole-transport.md`, `docs/reference/pack-system.md`
- **Criteria:**
  - **c1:** `integration/packbroker_test.go` exercises `tools/broker-fixture/` and independently loadable packs under `integration/testdata/pack-broker-cli/` and `integration/testdata/pack-broker-http/` through real fronts, transport, classifiers, approvals, executors (including the synthetic signed pack-executor case), GraphQL named-operation/multi-write handling, redirect/redaction guards, predict/pre-ask/approve/deny-note/act, and audit.
  - **c2:** `userguide/guides/pack-broker-demo.md` is updated with verified brokered walkthrough commands and overlapping reference docs `docs/reference/loophole-grants.md`, `docs/reference/loophole-transport.md`, and `docs/reference/pack-system.md` are rechecked; `scripts/completion-census.py` output is committed if new integration tests read outside their package.
- **Tests first:** add `integration/packbroker_test.go` (`TestPackBrokerCLIEndToEnd`, `TestPackBrokerHTTPEndToEnd`, `TestPackBrokerConformance`) exercising `tools/broker-fixture/` and independently loadable packs under `integration/testdata/pack-broker-cli/` and `integration/testdata/pack-broker-http/` through real fronts, transport, classifiers, approvals, executors (including the synthetic signed pack-executor case), GraphQL named-operation/multi-write handling, redirect/redaction guards, predict/pre-ask/approve/deny-note/act, and audit ([§12.2](../reference/pack-brokers.md#122-calls-and-failure-scenarios)–[§12.4](../reference/pack-brokers.md#124-end-to-end-acceptance), [§18.6](../reference/pack-brokers.md#18-what-i-would-build-in-order), [§19](../reference/pack-brokers.md#19-what-done-looks-like), [R6](../reference/pack-brokers.md#11-requirements), [R9](../reference/pack-brokers.md#11-requirements), [R10](../reference/pack-brokers.md#11-requirements)).
- **Change:** implement the integration tests above, update `userguide/guides/pack-broker-demo.md` with verified brokered walkthrough commands, and recheck overlapping reference docs (`docs/reference/loophole-grants.md`, `docs/reference/loophole-transport.md`, `docs/reference/pack-system.md`). Real HTTP client cell publication and native rootless/macOS per-cell proofs remain owned by [pack-brokers-http-plan.md](pack-brokers-http-plan.md) G4 Task 4. Run `python3 scripts/completion-census.py` and commit its output if new integration tests read outside their package.
- **Verify:** `go test -count=1 -timeout 300s -run '^TestPackBroker(CLIEndToEnd|HTTPEndToEnd|Conformance)$' ./integration`
