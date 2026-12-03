---
title: "Service conformance: reuse the proof, not the classifier"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: eb4ea4ed1
covers:
  - internal/callbrokerconformance/kit.go
  - internal/callbrokerconformance/kit_test.go
  - internal/callbroker/conformance.go
  - internal/callbroker/conformance_test.go
  - internal/callbroker/conformance_s3_test.go
  - internal/callbroker/conformance_ce_test.go
  - internal/callbroker/conformance_synthetic_test.go
  - internal/cli/packconformance.go
  - internal/cli/packconformance_test.go
tags: [testing, broker, packs, conformance]
summary: "How the reusable call-broker conformance kit checks service-supplied classification and approval/execution examples against production classifier, approval and executor paths without abstracting the production classifiers themselves."
---

# Service conformance: reuse the proof, not the classifier

**Status:** Verified 2026-12-03 against `eb4ea4ed1`. MEASURED: Linux Go tests for
`internal/callbrokerconformance`, the S3, Cost Explorer and synthetic tasks adapters in
`internal/callbroker`, and `yolo pack conformance` in `internal/cli`. UNMEASURED: native
macOS runs, live AWS compatibility, and a nested-jail run of the conformance kit itself
(separate nested AWS mediation coverage lives in `integration/aws_broker_test.go`).

The service conformance kit checks service-supplied examples against yolo's real
classifier, host approval and execution callers. It supplies shared assertions over
adapter callbacks — never production classification, scope, credential or approval
authority. Adapters own fixtures, processes, credentials and service-specific assertions;
the kit owns repeated determinism, count, verdict and output comparisons.

**Reads with:** [AWS operation broker](aws-operation-broker/README.md) (the shipped S3 and
Cost Explorer tables), [service mediation recipe](../design/approval-experience/service-mediation.md)
(including SM-D5 and [§9](../design/approval-experience/service-mediation.md#9-the-test-checklist)'s test checklist), [pack brokers](../design/pack-brokers.md)
(the call-broker contract and [§19](../design/pack-brokers.md#19-what-done-looks-like)).

| Component | Lives in |
| :--- | :--- |
| Stdlib-only assertion package (`CheckClassifications`, `CheckSteps`) | `internal/callbrokerconformance/kit.go` |
| Checker self-tests (including deliberately broken adapters) | `internal/callbrokerconformance/kit_test.go` |
| Shared nine-step lifecycle table and observation/approval helpers | `internal/callbroker/conformance_test.go` |
| S3 classification, lifecycle and shim-refusal adapter | `internal/callbroker/conformance_s3_test.go` |
| Cost Explorer classification and core-chain adapter | `internal/callbroker/conformance_ce_test.go` |
| Test-only synthetic tasks adapter and negative/expiry/oversized controls | `internal/callbroker/conformance_synthetic_test.go` |
| Pack-author conformance runner (`RunPackConformance`) | `internal/callbroker/conformance.go` |
| `yolo pack conformance` CLI command and tests | `internal/cli/packconformance.go`, `internal/cli/packconformance_test.go` |

---

## Scope and principles

- **Assertions over callbacks, never a shared production classifier ([SC-D1](#SC-D1)).**
  The kit does not relax SM-D5: there is no shared table-driven production classifier
  abstraction. Each service owns its own pure classifier and fixture harness.
- **No import cycle.** `internal/callbrokerconformance` uses the Go standard library only
  and does not import `internal/callbroker` or any classifier package, so package-local
  test adapters and `internal/callbroker/conformance.go` can import it directly.
- **No authority in the kit.** The kit adds no credential route, grant, default scope,
  approval authority or production dispatch.
- **Fail closed on malformed inputs.** Empty tables/scripts, nil classifiers/actions,
  missing case or step names, invalid expected JSON, missing expectations, and ambiguous
  success-plus-error expectations all return named errors rather than passing.

---

## Two assertion surfaces

`internal/callbrokerconformance` exports two entry points (`kit.go`), both returning
named errors that identify the failing row or step so checker self-tests can prove
deliberately broken adapters are rejected without launching services.

### `CheckClassifications`

`CheckClassifications(ctx, classify, cases)` runs each `ClassificationCase` (a stable row
`Name`, `Call{Argv, Stdin}`, and either an exact expected JSON `Want` or an
`ErrorContains` substring):

- Invokes `classify` **twice** with copied `Argv`/`Stdin` slices for every row — including
  negative core-validation cases — and checks both determinism and the expectation.
- Compares JSON answers as values rather than raw formatting: object key order is ignored,
  **array order remains significant**, and JSON numbers are compared exactly (without
  `float64` rounding or spelling differences).
- Positive answers verify canonical `argv`, `stdin_sha256`, complete ordered resource
  chains/cells/descriptions and refusals.
- Negative cases require both invocations to fail with identical error text containing
  `ErrorContains`.

### `CheckSteps`

`CheckSteps(ctx, steps)` runs a slice of `Step` values in listed order and stops at the
first mismatch:

- Each step carries a `Name`, a `Run` callback returning `(Observation, error)`, an exact
  `WantVerdict`, exact `WantCounts` (`Counts{Writes, Pending, GrantUses}`), optional
  `ErrorContains`, and optional `OutputContains` / `OutputExcludes` substrings.
- An error expectation (`ErrorContains != ""`) cannot be combined with a success verdict
  (`runs` or `approved`); `refused` with an expected error is valid.
- Callbacks must return observations derived from actual fixture and store snapshots
  (for example, filtering `snap.Requests` where `State == "pending"` and summing recorded
  exact-grant `Uses`), never echoing expected counts back.
- Counts and output substring checks are shared; fixture-specific object bytes, upstream
  request logs, audit records and credential checks stay with the adapter.

---

## Consumer paths and shared lifecycle

The Go conformance tests in `internal/callbroker` exercise real production callers rather
than calling private validators directly ([SC-D2](#SC-D2), [SC-D3](#SC-D3)):

- **Shipped S3 (`conformance_s3_test.go`):** reuses `newS3E2E(t)` — shipped `packs/aws`
  declarations loaded through selection/pack loading, the real subprocess classifier via
  `Classifier.ClassifyCLI`, generated shim (`f.aws`), authenticated front, live handler
  and store, built host `yolo approve`, core CLI executor, and the SigV4-verifying
  loopback fixture. S3 `act` steps traverse `f.aws` (mapping exit codes `0`/`75`/`64` to
  `runs`/`asks`/`refused`); `evaluate` and `ask` steps invoke `serveCLI`.
- **Shipped Cost Explorer (`conformance_ce_test.go`):**
  `TestConformanceCEClassificationsAndCoreChains` checks the four read-only CE operations
  (`get-cost-and-usage`, `get-cost-forecast`, `get-dimension-values`, `get-tags`) through
  `ClassifyCLI` with roots `[s3Root, "ce://host-login"]`, verifying zero requests,
  invocations or pending approvals.
- **Synthetic tasks (`conformance_synthetic_test.go`):** reuses `selectedOnceFixture(t)`
  (a test-only selected pack with a distinct resource vocabulary and argv table),
  `ClassifyCLI`, `serveCLI` for `evaluate`/`ask`/`act`, and the built host `yolo approve`.
  `TestConformanceSyntheticClassifications` also exercises `update a1` through
  `lookupWithClassifier` to prove a declared read lookup runs as a standing read with a
  `lookup`/`read`/`ran` audit record and zero writes or pending requests.
- **Fixture binary build environment:** `conformanceYolo(t)` builds `cmd/yolo` (or uses
  `YOLO_TEST_MATCHED_YOLO` when supplied) via `callBrokerTestBuild` before execution
  `HOME` is isolated, preserving the caller's Go build environment and shared caches.
  All endpoints and credentials are local and synthetic.

### Shared nine-step lifecycle

`checkConformanceLifecycle` (`conformance_test.go`) runs one shared nine-step script for
both S3 (`TestConformanceS3Lifecycle`) and synthetic tasks
(`TestConformanceSyntheticLifecycle`), asserting no synthetic secret appears in any output:

| Step | Operation | Expected verdict | Expected `Counts{Writes, Pending, GrantUses}` |
| :--- | :--- | :--- | :--- |
| `read act` | `act` (read) | `runs` | `{0, 0, 0}` |
| `write evaluate` | `evaluate` (write) | `asks` | `{0, 0, 0}` |
| `ask` | `ask` (write) | `asks` | `{0, 1, 0}` |
| `duplicate ask` | `ask` (same write) | `asks` | `{0, 1, 0}` |
| `host approve` | `yolo approve <id>` | `approved` | `{0, 0, 1}` |
| `approved evaluate` | `evaluate` (write) | `runs` | `{0, 0, 1}` |
| `changed stdin` | `act` (write, changed stdin) | `asks` | `{0, 1, 1}` |
| `exact act` | `act` (original write) | `runs` | `{1, 1, 0}` |
| `replay` | `act` (original write again) | `asks` | `{1, 2, 0}` |

---

## Negative controls

Each destructive control runs against a fresh fixture:

- **S3 classification and shim refusals (`TestConformanceS3Classifications`,
  `TestConformanceS3ShimRefusals`):** checks R1/R2/R3/W1/W2, recursive and `=`-flag
  normalization, longest covering root (`s3://bkt` vs `s3://bkt/team/`), malformed root
  (`s3://bkt/team` covers nothing), and four refusals (global `--endpoint-url`,
  unsupported `s3 sync`, uncovered bucket, malformed uppercase bucket name). Through the
  shim, each refusal exits `64` and leaves **both** the upstream fixture request log and
  store write/pending counts unchanged.
- **Malicious classifier answers (`TestConformanceSyntheticInvalidAnswers`):** pinned
  fixture subprocesses emit empty canonical argv, NUL in canonical argv, changed
  `stdin_sha256`, undeclared resource type, repeated type (caught by parent-chain check),
  wrong parent, uncovered top root (`team:gamma`, since the fixture covers `team:alpha`
  and `team:beta`), a 65537-byte response (`> 64 KiB`), and strict-JSON extra fields.
  Each fails both `ClassifyCLI` invocations and `serveCLI` `act` with verdict `refused`
  and zero writes, pending requests or grants.
- **Stale approvals (`TestConformanceSyntheticStaleApproval`):**
  - *Expired exact approval:* advances `f.store.Now` past `grant.Expires` (no sleeping);
    `act` refuses with `brokerstore.IsLapsedAllow` (`Allow once expired`), retains the
    grant use count, and performs zero writes.
  - *Withdrawn write ceiling:* replaces `"all.change"` with `"all.blocked"` in fixture
    user config; `act` refuses with zero writes and retains the grant, and `yolo approve`
    on a pending request after withdrawal fails without granting.
- **Completed oversized executor response
  (`TestConformanceSyntheticCompletedOversizedResponse`):** approves and runs a write
  whose executor returns an oversized response. Under the completed-response contract,
  this is **not** a safe no-effect refusal: the write executes (`Writes: 1`), the grant
  and request are spent (`Uses: 0`, `EndedBy() == EndUsed`), `act` returns
  `completedWriteResponse` with verdict `refused`, partial/sentinel output is withheld,
  guidance says `inspect host state before retrying`, audit records `outcome: "ran"` and
  `reason: "host-cli-response-rejected"` with no stdin/sentinel/home leak, and replay asks
  for a new approval.

---

## Pack-author CLI (`yolo pack conformance`)

In addition to the Go test suite, `yolo pack conformance` (`internal/cli/packconformance.go`,
backed by `callbroker.RunPackConformance` in `internal/callbroker/conformance.go`, landed
in `307436159`) lets a pack author run deterministic conformance checks against a pack
directory:

```console
yolo pack conformance [--fixtures <file>] [--root <root>] [--loophole <name>] [--json] [dir]
```

`RunPackConformance` stages the pack into a temporary directory, loads its manifest and
`call_broker` loophole declarations (resolving pinned program identities), reads fixture
cases from `--fixtures` or `fixture-cases.v1.json` / `conformance-cases.json` in the pack
directory, and for each matching `call_broker` loophole:

1. Runs every fixture call twice through `callbrokerconformance.CheckClassifications`
   (supporting both `cli` and `http` fronts, plus per-case `lookup_facts`) to verify
   classifier determinism and optional `want` / `error_contains` / `expected` assertions.
2. Compares `evaluate` and `act` verdicts across the fixture cases.
3. Verifies every declared lookup classifies as a read.

---

## Exclusions and unverified boundaries

- **Not a complete proof of every pack-broker surface ([SC-D4](#SC-D4)):** the kit and
  adapters do not provide automatic repository-wide pack discovery, an every-pack
  block-loading report, an exhaustive arbitrary lookup proof, a second real non-AWS
  service, or an HTTP-front end-to-end mediation proof.
- **Path difference in Go tests:** S3 `act` steps traverse the generated shim and
  authenticated front, while S3 `evaluate`/`ask` and synthetic tasks steps call `serveCLI`
  directly. Both approval paths invoke the built host `yolo approve`.
- **Unmeasured environments:** native macOS runs, live AWS CLI/IAM/account compatibility,
  and a nested-jail run of the conformance kit itself are unmeasured here. Existing nested
  AWS mediation coverage (`integration/aws_broker_test.go`) is separate evidence.

---

## Why it is this way (decision ledger)

| ID | Decision | Authority |
| :--- | :--- | :--- |
| <a id="SC-D1"></a>**SC-D1** | Reuse assertions over callbacks; no production classifier abstraction | Bounded kit design; SM-D5 in [service mediation](../design/approval-experience/service-mediation.md) remains intact |
| <a id="SC-D2"></a>**SC-D2** | Demonstrate with shipped AWS (S3, later joined by Cost Explorer) and test-only synthetic tasks | Bounded kit design; no second real non-AWS service |
| <a id="SC-D3"></a>**SC-D3** | Exercise actual classifier, host approval and executor callers | [Service recipe §9](../design/approval-experience/service-mediation.md#9-the-test-checklist); [pack-brokers §19](../design/pack-brokers.md#19-what-done-looks-like) |
| <a id="SC-D4"></a>**SC-D4** | Report partial coverage honestly rather than claiming full completion of every [§19](../design/pack-brokers.md#19-what-done-looks-like) surface | Bounded kit design; [pack-brokers §19](../design/pack-brokers.md#19-what-done-looks-like) |
