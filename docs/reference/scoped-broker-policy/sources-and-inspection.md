---
title: "Scoped broker policy: per-source adapters and inspection"
status: accepted
stage: CURRENT
verified: 2026-12-26
verified_commit: 19c8f5116
covers:
  - internal/gitbroker/fetchpolicy.go
  - internal/gitbroker/https.go
  - internal/gitbroker/importfetch.go
  - internal/gitbroker/approvalauthority.go
  - internal/ghbroker/factpolicy.go
  - internal/ghbroker/cells.go
  - internal/ghbroker/window.go
  - internal/ghbroker/handover.go
  - packs/aws/loopholes/aws-broker/loophole.toml
  - packs/circleci/loopholes/circleci-broker/loophole.toml
  - internal/awsclassify/
  - internal/circleciclassify/
  - internal/cli/configwhy.go
  - internal/cli/check/brokeredscope.go
  - internal/changetiming/changetiming.go
  - integration/scoped_broker_policy_test.go
tags: [brokers, git, github, aws, circleci, inspection]
summary: "How git, github, aws, and circleci adapt the shared scoped policy, what host inspection surfaces report, and what verification covers."
---

# Scoped broker policy: per-source adapters and inspection

**Status:** Verified 2026-12-26 against `19c8f5116`.

Each of the four shipped operation brokers retains its native transport and classification grammar while projecting onto the shared policy, approval, and lifecycle contract. Host inspection commands expose authored scopes, contexts, inert rules, and live timing without invoking pack classifiers or leaking secret field values.

## Native Git (`internal/gitbroker`)

Git declares one native read capability (`read_capability = "fetch"`, unified with literal `read`) and keeps exact-URL / equivalent-endpoint admission with `[repos.<alias>]` identity matching (normalized repository identity alone never admits a remote, and no scope exists narrower than a repository). Push rules, branch/tag grants, and the working set are decided independently of `fetch`.

| Fetch path | Decision point | `run` | `ask` | `refuse` (`never` / `false` / absent) |
| :--- | :--- | :--- | :--- | :--- |
| SSH fetch | Before `ssh` is resolved or spawned | Runs | Files request + holds; no `ssh` process before answer | Refused; zero `ssh` spawn |
| HTTPS fetch, credentialed leg | Every `credentialPolicy` check (after 401) | Fills and sends credential | Files request + holds at first credential need; no fill before answer | No host credential filled or sent; request fails as unauthenticated |
| HTTPS fetch, anonymous leg | Not a policy subject ([`OQ-SBP1`](README.md#why-its-this-way)) | Sent | Sent | Sent anonymously |
| Workspace skill / cache import | `DecideImportAccess` / `FetchImport` | Credentialed import | Treated as no credential: SSH refuses, HTTPS goes anonymous; **never files a request** | Same as `ask` |

A live timed `fetch` answer counts as `run` on every path (including imports) and never overrides a refusal.

> [!WARNING]
> **Authenticated-cache boundary (`cacheAccessAllows`):** Formerly credentialed cached Git bytes in `internal/skillimports` are never relabeled as public when credential authority is withdrawn; a fresh public fetch proceeds only after the separate skill-registration gate, and raw skill-import declarations never add a root or grant.

## Native GitHub (`internal/ghbroker`)

GitHub mediates reads through one repository-level read cell covering supported reads and provider fact reads under normalized repository identity (`[repos.<alias>]`).

- **Implemented `never` tokens:** GitHub `never` accepts only the shipped capability vocabulary (`read`, `create_pr`, `create_issue`, `runs`, `approve_runs`); `all`, `working_set`, and cell paths are refused in `never` as in the other lists.
- **Fact reads and withheld fallback:** `factpolicy.go` bounds provider fact sends per invocation and discards them on return. When read is `ask` or `refuse`, grants requiring a fact value (default branch, run actor, job run, live working-set item state) cover nothing; working-set writes fall back to non-member `ask` with zero provider reads before or after a once answer, and timed answers on withheld-fact writes are capped by `RoleWithheldWrite` rather than the legacy write maximum.
- **Tables and batch admission:** `cells.go` enforces `working_set`, `review_requested` (comment, edit, approve PR), and `all` with no cross-table fallback; `handover.go` supports bounded batch working-set admission. Known-write-only requests retain their shipped maximum window and over-limit wording, while answered writes receive a fresh execution budget after the hold.

## AWS and CircleCI (`[call_broker]` packs)

- **AWS (`packs/aws/loopholes/aws-broker/loophole.toml`, `internal/awsclassify`):** declares `segment` nesting (separator `/`, anchors `s3://`, `ce://`, `ec2://`, `cloudwatch://`), four anchored offline `[call_broker.scope].root_patterns` entries pinned by manifest-to-classifier and `validateChain` parity tests (`internal/awsclassify/scopeparity_test.go`, `internal/callbroker/defaultroots_test.go`), a CLI execution context (`profile` → `AWS_PROFILE`, unsetting `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN`, `route_anchors = ["s3://", "ce://", "cloudwatch://"]`), typed `/2` read cells (`list_objects`, `get_objects`, `head_objects`, four Cost Explorer queries, three CloudWatch metric reads, `ec2_read`, `ssm_read`), and write cells (`put_objects`, `delete_objects`, `ec2_mutate`, `ssm_send_command`, `ssm_start_session`) with EC2 working-set joins. Fenced EBS snapshot uploads use a dedicated executor execution budget override rather than a separate manifest cell. Core's `ScopeMatcher` parity with `awsclassify` root cover is pinned by unit tests (`s3://<bucket>` and `s3://<bucket>/` remain distinct scopes; `parseRoots` accepts bucket roots without a trailing slash), and AWS-specific default-root workspace precedence across S3, Cost Explorer, EC2, and CloudWatch is documented in [AWS broker: authority and roots](../aws-operation-broker/authority.md#user-derived-default-roots-and-workspace-precedence). `aws-auth` and `reportAWSCredentialBypass` stay unchanged.
- **CircleCI (`packs/circleci/loopholes/circleci-broker/loophole.toml`, `internal/circleciclassify`):** declares `exact` nesting over remote-derived `gh/{owner}/{repo}` roots, nested project/pipeline/workflow/job/context resources, `workflow-project` and `job-project` lookups, read cells (`list_runs`, `get_resources`), write cells (`trigger_pipelines`, `rerun_workflows`, `cancel`, `approve_holds`, `project_envvars`, `contexts`, `project_settings`), and no execution-context block. Operations the classifier refuses remain refused regardless of authored rules and are reported as unimplemented during inspection.

## Host inspection, editing, and resilience

- **Launch disclosure (`internal/cli/run/brokeredscope.go`):** prints active user-derived default roots separately from workspace-approved `[call_roots]`, naming each root, its declaring user `[scopes.<alias>]`, and `(read-only)` tag ([`AR-D6`](README.md#AR-D6)). Launches with zero active user defaults emit no extra line.
- **`yolo config why` (`internal/cli/configwhy.go`, `configwhyscoped.go`):** reports provenance for `scopes` and `contexts` without revealing context field values. For `call_roots.<source>`, preserves canonical workspace `brokered.<source>.roots` values and writer locations and additionally lists active user-derived default roots, workspace-covered suppressed defaults (naming the covering workspace root), and policy-only `allow.always` read scopes with their `[scopes.<alias>]` user-config file/line provenance.
- **`yolo check` (`internal/cli/check/brokeredscope.go`):** inspects authored scopes, contexts, and composed default roots offline via `config.InspectScopedPolicy` (never starting a classifier or host program) and reports active user-derived default roots (`[scopes.<alias>]`, `(read-only)`), suppressed user defaults covered by a workspace root, workspace/default duplicates, non-root `allow.always` read scopes as policy-only, unselected-source inert scopes/contexts, declared-but-unimplemented capabilities, and workspace write asks that remain active after a read grant is removed (naming `[allow.<pack>] off = true` as the whole-source stop). Prints nothing when no scopes or contexts are authored, leaving existing check output and `aws-auth` bypass reporting unchanged.
- **`yolo access` (`internal/cli/access.go`, `internal/callbroker/status.go`):** reads `yolo.access/1` status from the running broker (`AccessStatus.Repositories` for all effective roots, `DefaultReadOnlyRoots` as `default_read_only_roots,omitempty`), rendering `(user-default, read-only)` vs `(workspace-approved)` tags in text output while preserving raw JSON passthrough on `--json`.
- **`yolo approve` (`internal/cli/approvesources.go`):** surfaces ordered read/write cell summaries, withheld candidates, and the execution context **name only** (never field values).
- **Change timing (`internal/changetiming/changetiming.go`):** classifies `call_roots`, `scopes`, and `contexts` alongside `brokered` (live at next call when live broker scope is proved; otherwise next launch/restart; Apple Container reports no broker).
- **Live reload resilience:** long-lived broker daemons opt into `config.EnableLiveUserConfigFallback`, retaining their last valid pre-edit user config on transient syntax errors with a loud note (cold launches, `yolo check`, and `yolo approve` stay strictly fail-closed).

## Evidence boundary

Unit suites across `internal/brokerpolicy`, `internal/loopholedecl`, `internal/config`, `internal/brokerstore`, `internal/brokerscope`, `internal/callbroker`, `internal/gitbroker`, `internal/ghbroker`, `internal/skillimports`, and `internal/cli` prove pure matching, precedence, digests, timed caps, snapshot/consumer verification, Git fetch/import fences, and GitHub fact caps. Four-source conformance tests exercise the unified lifecycle across `git`, `github`, `aws`, and `circleci`. `integration/scoped_broker_policy_test.go` proves an AWS `never = ["all.put_objects"]` refusal through the real front with a fake host `aws` binary against a loopback S3 fixture on Linux Podman. Native macOS execution, rootless-only paths, and live AWS/GitHub/Git/CircleCI accounts remain **UNMEASURED**.

### U12 conformance disposition

Dispositions below were checked on HEAD `f36b8371c` against the U12 rows of `81367a706:docs/design/scoped-broker-policy-plan.md`. **PASS** means the named test or subtest ran and passed. **NO TEST** means the function the plan names is absent on HEAD, so the row is not claimed. **SKIP** means the test skips in short mode and is not claimed. Rows marked *adapter-boundary* use injected GitHub candidates and do not prove a reachable GitHub producer.

| Family | Rows | Disposition | Witness on HEAD |
| :--- | :--- | :--- | :--- |
| Rules table | B12 | NO TEST | `TestScopedBrokerRules` absent |
| Withheld candidates (generic daemon) | C6, C7, C7a, C7b, C7d–C7h, C7n, H18 | PASS (generic front; GitHub is adapter-boundary only) | `TestGenericWithheldFactCandidates` subtests |
| GitHub bound facts | C7c, C7i, C7j | PASS (built-rights producer) | `TestBoundFactPolicy/C7c`, `/C7i`, `/C7j` |
| GitHub bound facts, public serve | C7k | NO TEST | no `C7k` subtest on HEAD |
| GitHub built rights | C7l, C7m | PASS | `TestGitHubBuiltRights/C7l/*`, `/C7m-*` |
| Built timed roles | H18a, H18b | PASS | `TestGitHubBuiltTimedRoles/H18a`, `/H18b` |
| AWS auth unchanged | F9 | PASS | `TestScopedPolicyLeavesAWSAuthUnchanged/F9` |
| Snapshot apply, old broker | G6c, G6d | SKIP (not claimed) | `TestSnapshotApplyRealOldBroker` skips in `-short`; fast pins are in `liveapplypins_test.go` |
| Snapshot and exclusive ask | G6, G6a, G6b | NO TEST | `TestScopedPolicyFailure`, `TestExclusiveSnapshotAsk` absent |
| Public approve of live root | G6e | NO TEST | `TestApproveCurrentLiveRoot` absent; the nearest test, `TestSnapshotStandalonePublicApproveFindsCurrentRootAndCurrentAsk`, passes but is not claimed as the G6e witness |
| Timed fetch / import | G15a | PASS | `TestTimedFetchImport/G15a` |
| Scoped matching | H1, H2, H3, H4, H5, H7, H8, H12, H14 | PASS | `TestScopedBrokerMatching` subtests (brokerpolicy, callbroker, gitbroker) |
| Declaration metadata | H10, H31 | PASS | `TestScopedDeclarationMetadata/H10-*`, `/H31-*` |
| AWS declared-scope parity | H9 | PASS under a different name | `TestAWSRunAndShippedScopeMatcherAgreeWithoutWideningAdmission`; plan's `TestAWSDeclaredScopeCoverParity` absent |
| Matching, not ID-tagged | H6, H11, H13 | NOT CLAIMED | no ID-tagged subtest on HEAD |
| Timed caps | H15, H17, H19, H21 | NO TEST | `TestScopedBrokerTimedCaps` absent; not claimed |
| Timed roles, not ID-tagged | H16, H20 | NOT CLAIMED | nearest `internal/brokerstore` timed-role tests pass but are not ID-tagged |
| Native read compatibility | H22, H23 | PASS | `TestNativeReadCompatibility/H22-*`, `/H23-*` |
| Native read cap / validation | H24, H25 | PASS (package-level) | `TestScopedBrokerPolicyValidation` (`internal/config`), `TestNativeReadMetadataCompatibility` (`internal/loopholedecl`) |
| Read-cell cardinality | H26, H27, H28 | PASS | `TestReadCellCardinality/H26`, `/H27`, `/H28` |
| Read-cell cardinality, not ID-tagged | H29, H30, H32 | NOT CLAIMED | no ID-tagged test on HEAD |

**Reading the table:** GitHub producer coverage is limited to built rights (C7c, C7i, C7j, C7l, C7m, H18a, H18b). Differing-candidate cases for C6, C7-family, and H18 are generic-daemon witnesses. C7k, B12, D1–D11, G6, G6a, G6b, and G6e have no witness on HEAD and are not claimed. The D-series is represented only by bare ID mentions in unrelated tests.

## Current values

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Git fetch / push hold wait | `30s` / `30s` | `gitbroker.fetchWait`, `pushWait` (`internal/gitbroker`) |
| Git credential helper timeout | `2m` | `gitbroker.credentialTimeout` (`internal/gitbroker`) |
| Git timed fetch / push caps | `15m` default / `15m` max; push `15m` / `24h` max | `gitbroker.fetchPolicy`, `pushPolicy` (`internal/gitbroker`) |
| GitHub decide / hold / execute budgets | `30s` / `30s` / `30s` | `internal/ghbroker/factpolicy.go` |
| GitHub timed write max / batch working-set cap | `12h` max / `25` items | `ghbroker/window.go`, `ghbroker.maxWorkingSetBatch` (`handover.go`) |
| GitHub runner output / stdin / watch caps | `16 MiB` / `1 MiB` / `30m` | `ghbroker.Runner.OutputCap`, `StdinCap`, `WatchCallTimeout` |
| GitHub broker exit codes | `64` refused, `69` unavailable, `75` pending, `77` denied, `124` timeout | `internal/brokercore`, `internal/ghbroker` |
| AWS manifest cells & write caps | `12` read cells, `5` write cells; `put_objects`/EC2/SSM `1h`, `delete_objects` `15m` | `packs/aws/loopholes/aws-broker/loophole.toml` |
| CircleCI manifest cells | `2` read cells, `7` write cells; `exact` roots `gh/{owner}/{repo}` | `packs/circleci/loopholes/circleci-broker/loophole.toml` |

## Where the code lives

| Component | Package and anchors |
| :--- | :--- |
| Native Git fetch policy, HTTPS anonymous-first, imports | `internal/gitbroker` (`fetchpolicy.go`, `https.go`, `importfetch.go`, `approvalauthority.go`), `internal/skillimports` |
| Native GitHub read/fact mediation, tables, batch handover | `internal/ghbroker` (`factpolicy.go`, `cells.go`, `window.go`, `handover.go`) |
| AWS & CircleCI manifests and `/2` classifiers | `packs/aws`, `packs/circleci`, `internal/awsclassify`, `internal/circleciclassify` |
| Host inspection, timing, and integration witness | `internal/cli/configwhy.go`, `internal/cli/check/brokeredscope.go`, `internal/changetiming`, `integration/scoped_broker_policy_test.go` |
