---
title: "User-scope always-allowed scopes can supply default broker roots without workspace boilerplate"
date: 2026-12-24
status: accepted
stage: BUILT
next: "Complete reference-doc, CLI config-reference, and user-guide reconciliation in Task ar6 of docs/design/user-wide-aws-scope-roots-plan.md"
tags: [design, aws, brokers, config, scopes, authority]
summary: "Settled design for deriving read-only default call-broker admission roots from user-scope [scopes.<alias>] entries whose allow.always grants read, removing per-workspace [call_roots] boilerplate and per-workspace approval prompts for user-wide defaults while preserving the workspace-request ceiling for on_request scopes, pack-level offline root grammar, and workspace-root precedence across S3, EC2, and CloudWatch."
vantage:
  status-chip: true
---

# User-scope always-allowed scopes can supply default broker roots without workspace boilerplate

**Status:** 2026-12-26. Built — runtime Tasks `ar1`–`ar5` landed on trunk (`deed21b98`, `86fe1e7a2`, `7112a4148`, `55b90982e`, `1913d2467`, `f97c670a0`, `12d79de66`, `de0bb9bdb`, `d72edcf48`, `b8eff82e5`; verified on trunk at `a4a83cd04`). Settled ([`OQ-AR1`](#OQ-AR1) Option A, [`OQ-AR2`](#OQ-AR2) Option A, [`AR-D4`](#AR-D4)) from saved idea [`item-idea-1e24d80ea5.txt`](../intake/item-idea-1e24d80ea5.txt); reference-doc, CLI config-reference, and user-guide reconciliation is tracked in Task `ar6` of [`user-wide-aws-scope-roots-plan.md`](user-wide-aws-scope-roots-plan.md#task-ar6-update-reference-docs-cli-config-reference-user-guide-and-mark-design-built).

> **In short.** Under this settled design, when a host operator explicitly configures a user-scope `[scopes.<alias>]` with `allow.always = ["read"]`, yolo exposes its valid declared resources as read-only default admission roots to jails without repeating `[call_roots]` or prompting per workspace — relaxing [RC-D73](../reference/config/rulings.md#RC-D73) under [`OQ-AR1`](#OQ-AR1) (Option A) and restricting default roots to read-only admission under [`OQ-AR2`](#OQ-AR2) (Option A), while keeping `on_request` scopes and workspace-declared `[call_roots]` behind workspace approval, validating root grammar offline via pack-declared `[call_broker.scope].root_patterns`, and keeping workspace-approved roots dominant over nested or competing user defaults across S3, EC2, and CloudWatch.

**Why it matters.** Today an operator who grants standing read access to a shared S3 bucket or Cost Explorer in user config must still copy `[call_roots] aws = [...]` into every workspace and approve it at every workspace gate before the AWS broker will even start.

**The shape.** Packs declare their offline admission-root grammar in `[call_broker.scope].root_patterns`; a pure projection in `internal/config` derives tagged **user-derived default roots** from eligible user `[scopes.<alias>]` entries; `internal/cli/run` composes them with workspace-approved `[call_roots]` (suppressing user defaults covered by a workspace-approved prefix ancestor), hands over defaults-only user-config activations without prompting per workspace or writing into `.scope.json` (per owner ruling [`AR-D4`](#AR-D4)), passes generic root-origin metadata to classifiers so pack rules (single-fence EC2 selection and CloudWatch `host-login` vs. namespace matching) prefer workspace-approved roots, and discloses both origins separately.

**Cost.** Relaxes the workspace-only root rule in [RC-D73](../reference/config/rulings.md#RC-D73), activates the broker in any workspace that selects the pack when the user has matching default roots (without a per-workspace prompt when only user-wide read-only defaults apply), and updates `packs/aws`'s `CallBrokerDeclarationHash` when `root_patterns` is added to its manifest (triggering one standard workspace gate re-confirmation in workspaces with workspace-declared `[call_roots]`).

**Start at [§2](#2-proposed-shape-and-boundaries)** — the root-derivation boundary, manifest root grammar, and precedence rules.

**Reads with:** [`user-wide-aws-scope-roots-plan.md`](user-wide-aws-scope-roots-plan.md) (companion implementation plan — Tasks `ar1`–`ar6`), [`authority.md`](../reference/aws-operation-broker/authority.md) (AWS root grammar, coverage, and service isolation `P1`–`P3`), [`rulings.md`](../reference/config/rulings.md#RC-D73) (`RC-D73`), [`scoped-broker-policy/README.md`](../reference/scoped-broker-policy/README.md) (`SBP-D1`, `SBP-D26`), and [`policy-and-scopes.md`](../reference/scoped-broker-policy/policy-and-scopes.md) (rule layers and `ScopeMatcher`).

---

## 1. What exists today — and why it collides with RC-D73

Operation-broker access currently separates two orthogonal layers ([`scoped-broker-policy/README.md`](../reference/scoped-broker-policy/README.md)):

1. **Admission (`[call_roots]`):** Workspace-only TOML (`call_roots.<source> = [...]`, lowered to canonical `brokered.<source>.roots` per [RC-D73](../reference/config/rulings.md#RC-D73)). User-scope `call_roots` and outside-workspace declaring files are refused at config load ([`readablevalidate.go`](../../internal/config/readablevalidate.go#L159-L173), [`callroots.go`](../../internal/config/callroots.go#L12-L47)). A workspace must declare its roots and pass the host-side config-change gate before the broker starts ([`SBP-D26`](../reference/scoped-broker-policy/README.md#SBP-D26)). At runtime, `Classifier.validateChain` ([`classifier.go`](../../internal/callbroker/classifier.go#L460-L488)) requires the terminal resource ID of every classified chain to byte-equal an approved root.
2. **Policy ceiling (`[scopes.<alias>]`):** User-scope `[scopes.<alias>]` entries declare `source`, `resource` (or `resources`), and `[scopes.<alias>.allow]` (`always`, `on_request`, `never`) ([`scopedbrokerpolicy.go`](../../internal/config/scopedbrokerpolicy.go#L385-L529)). Scopes govern whether an admitted operation runs, asks, or refuses, and today they **never admit a resource** ([`authority.md`](../reference/aws-operation-broker/authority.md#scoped-broker-policy)).

### The collision with standing rulings

Allowing user-scope `[scopes.<alias>]` entries with `allow.always = ["read"]` to supply default admission roots directly revisits two standing constraints:

- **[RC-D73](../reference/config/rulings.md#RC-D73)** (author-approved, 2026-11-17): refuses user authorship of `call_roots.<source>` and defines roots as workspace-only context, never a grant or ceiling.
- **[`authority.md`](../reference/aws-operation-broker/authority.md#scoped-broker-policy) & [`SBP-D26`](../reference/scoped-broker-policy/README.md#SBP-D26):** state that `[scopes]` rows never widen what an approved root covers, that a pack declaration with zero workspace-approved or requested roots stays inactive and starts no pack code, and that active declaration changes get their own workspace gate prompt and refuse until approved. Under owner ruling [`AR-D4`](#AR-D4), user-derived read-only defaults come from host-user config and apply to every jail rather than workspace state, so defaults-only activation hands over `approvedDefaultRoots` without triggering a per-workspace approval prompt or writing into workspace `.scope.json`; workspaces with workspace-declared `[call_roots]` still go through [`SBP-D26`](../reference/scoped-broker-policy/README.md#SBP-D26) active declaration approval as before.

Because both are standing rulings rather than incidental implementation details, relaxing them required an explicit owner ruling ([`OQ-AR1`](#OQ-AR1), ruled Option A).

### Critical tree finding: valid scope resources are not all valid AWS roots

`ScopeMatcher.ValidateScope` ([`resource.go`](../../internal/brokerpolicy/resource.go#L68-L94)) checks only that a `segment`-mode scope starts with a declared anchor (`s3://`, `ce://`, `ec2://`, `cloudwatch://`), and `ValidCallBrokerRoot` ([`callbroker.go`](../../internal/loopholedecl/callbroker.go#L145-L157)) is only a generic character-set and dot-segment check. Both accept non-root strings such as `s3://demo-bucket/team` and `ce://host-login/get-tags`. The stricter service-specific admission grammars live in the AWS classifier (`parseRoots` in [`classifier.go`](../../internal/awsclassify/classifier.go#L365-L399), `classifyCE` in [`ce.go`](../../internal/awsclassify/ce.go#L113-L121), `parseEC2FenceRoot` in [`ec2.go`](../../internal/awsclassify/ec2.go#L131-L162), and `cwMatchRoot` in [`cloudwatch.go`](../../internal/awsclassify/cloudwatch.go#L166-L195)), pinned directly by [`scopeparity_test.go`](../../internal/awsclassify/scopeparity_test.go#L68-L75):

| Scope resource string | Valid `[scopes.<alias>]`? | Valid AWS admission root? | Reason |
| :--- | :--- | :--- | :--- |
| `s3://demo-bucket` or `s3://demo-bucket/` | Yes | Yes | Valid S3 bucket root |
| `s3://demo-bucket/team/` | Yes | Yes | Valid S3 prefix root (ends in `/`) |
| `s3://demo-bucket/team` | Yes | **No** | Missing trailing `/` on S3 prefix |
| `s3://` or `ce://` or `cloudwatch://` | Yes | **No** | Bare service anchor; names no bucket, host-login, or namespace |
| `ce://host-login` | Yes | Yes | Exact Cost Explorer root |
| `ce://host-login/get-tags` | Yes | **No** | Narrower operation scope, not the CE root |
| `ec2://dev-fence` | Yes | Yes | Valid EC2 fence root (subject to `YOLO_AWS_FENCE` when multiple exist) |
| `ec2://dev-fence/instance/i-123` | Yes | **No** | Sub-resource scope, not a fence root |

Because core config loading must never run pack classifiers and must not hardcode AWS rules in core, the pack manifest itself must declare its offline root grammar ([`AR-D2`](#AR-D2)).

---

## 2. Proposed shape and boundaries

**User-derived default root** *(coined here)*: an admission root derived from a host-user-authored `[scopes.<alias>]` entry for a selected declared-root `[call_broker]` source, delivered to jails without a per-workspace `[call_roots]` declaration or workspace file-binding gate. It is distinct from a **workspace-approved root**, which is declared in workspace config and bound to its literal declaring file at the workspace config-change gate.

With [RC-D73](../reference/config/rulings.md#RC-D73) relaxed under [`OQ-AR1`](#OQ-AR1) (Option A) and read-only default-root admission settled under [`OQ-AR2`](#OQ-AR2) (Option A), the remaining architecture is settled as follows (all `AR-D*` items are designer decisions, reversible by the owner):

### Generic declared-root core ([`AR-D1`](#AR-D1))

The derivation rule belongs to the generic declared-root `[call_broker]` machinery (`scope.roots = "declared"`), not a hardcoded `source == "aws"` branch in core. Remote-derived sources (such as `circleci`) do not use declared roots and are unaffected. AWS is the first shipped declared-root consumer.

### Eligibility and `on_request` preservation ([`AR-D3`](#AR-D3))

A user-scope `[scopes.<alias>]` entry (expanding multi-resource `resources = [...]` to one candidate per resource string) automatically qualifies for default-root derivation ([`OQ-AR1`](#OQ-AR1), Option A) when all three hold:

1. Its `source` is a selected `[call_broker]` pack in `scope.roots = "declared"` mode.
2. Its user `[scopes.<alias>.allow]` grants standing read allowance in `always` — either broad `"read"` or at least one explicit `"read.<cell>"` token — and no covering `never` token at that same scope removes all read allowance.
3. Its resource string passes the pack's offline root grammar ([`AR-D2`](#AR-D2)).

**`on_request` ceiling preserved:** A user scope whose only read allowance is `on_request` (or `never`, or write-only tokens) **never** produces a default root. Workspaces must still declare `[call_roots]` and pass the workspace config-change gate for `on_request` scopes.

### Declarative offline root grammar in `[call_broker.scope]` ([`AR-D2`](#AR-D2))

Because core config loading and `yolo check` must never run pack classifiers or host binaries ([`policy-and-scopes.md`](../reference/scoped-broker-policy/policy-and-scopes.md#what-scope-matching-is-not)), and core must not hardcode AWS-specific root syntax ([`AR-D1`](#AR-D1)), add an optional `root_patterns` list (`[]string`, `json:",omitempty"`) to `[call_broker.scope]` in `CallBrokerScope` ([`callbroker.go`](../../internal/loopholedecl/callbroker.go#L72-L82)):

- **Manifest schema & validation:** Each entry in `root_patterns` is an anchored RE2 regular expression (must begin with `^` and end with `$`, bounded in count and byte length, compiled with `regexp.Compile` during manifest decode in `parseCallBrokerScope`). Unknown or invalid regexes fail manifest decode.
- **Offline candidate check:** A candidate resource string is a valid admission root if and only if it passes:
  1. `ValidCallBrokerRoot` ([`callbroker.go`](../../internal/loopholedecl/callbroker.go#L145-L157)) — character set, length, no control chars, no `.` or `..` path segments;
  2. Not byte-equal to a bare anchor in `[call_broker.scope].anchors`; and
  3. When `root_patterns` is non-empty, matches at least one compiled pattern in `root_patterns`. (When a third-party or legacy pack omits `root_patterns`, steps 1–2 apply.)
- **AWS pack `root_patterns`:** [`packs/aws/loopholes/aws-broker/loophole.toml`](../../packs/aws/loopholes/aws-broker/loophole.toml#L40-L52) declares four patterns mirroring `internal/awsclassify`:
  - S3 bucket or trailing-slash prefix: `^s3://[a-z0-9][a-z0-9.-]{1,61}[a-z0-9](/([A-Za-z0-9._-]+/)*)?$` (rejects `s3://`, `s3://demo-bucket/team`, and empty `//` segments; `parseRoots` continues to enforce S3's dotted-quad IP and `..`-in-bucket checks at runtime).
  - Cost Explorer exact root: `^ce://host-login$` (rejects `ce://` and `ce://host-login/get-tags`).
  - EC2 fence root: `^ec2://[a-z0-9][a-z0-9._-]{0,62}$` (rejects `ec2://`, trailing-slash `ec2://dev-fence/` because `parseEC2FenceRoot` emits canonical `ec2://<name>` without a trailing `/` and `validateChain` requires byte-equality, and `ec2://dev-fence/instance/i-123`).
  - CloudWatch root: `^cloudwatch://(?:host-login|[A-Za-z0-9._:-]+(?:/[A-Za-z0-9._:-]+)*)$` (rejects `cloudwatch://`, trailing `/`, and empty `//` segments).
  - Parity tests in [`scopeparity_test.go`](../../internal/awsclassify/scopeparity_test.go) and [`internal/callbroker/defaultroots_test.go`](../../internal/callbroker/defaultroots_test.go) pin that `packs/aws`'s `root_patterns` agrees with `parseRoots`, `classifyCE`, `parseEC2FenceRoot`, `cwMatchRoot`, and `callbroker`'s `validateChain` byte-equality across valid and invalid root vectors so manifest and classifier cannot drift.
- **Declaration hash effect:** Because `CallBrokerScope.RootPatterns` carries `json:",omitempty"`, manifests that omit `root_patterns` keep their exact existing `CallBrokerDeclarationHash` (preserving [`TestScopedMetadataPreservesOldDeclarationHashes`](../../internal/loopholedecl/scopedmetadata_test.go#L86-L103)). Adding `root_patterns` to `packs/aws` **intentionally updates** `packs/aws`'s `CallBrokerDeclarationHash` (`CallBrokerDeclarationHash` hashes `json.Marshal(b)` at [`callbroker.go`](../../internal/loopholedecl/callbroker.go#L335-L338)), so workspaces with an existing `aws` gate approval will re-confirm the updated pack declaration at their next config-change gate — standard pack-manifest upgrade behavior, never bypassed.
- **Non-root outcome & no silent widening:** Under [`OQ-AR1`](#OQ-AR1) (Option A), a valid policy scope whose resource fails `root_patterns` (such as `s3://`, `s3://demo-bucket/team`, `ce://host-login/get-tags`, or `ec2://dev-fence/instance/i-123`) stays a valid policy-only scope, is **not** promoted into default roots, starts no broker on its own, and is surfaced by `yolo check` and `yolo config why` as policy-only. Core never repairs or widens a resource string (never appends `/` to `s3://demo-bucket/team` or truncates `ce://host-login/get-tags`).

### Read-only admission ([`OQ-AR2`](#OQ-AR2))

A subtle security boundary arises when a user holds a source-wide write ceiling (such as `[allow.aws] on_request = ["all.put_objects"]` or `always = ["all.put_objects"]`) alongside a read-only user scope `[scopes.logs]` (`resource = "s3://logs-bucket/"`, `allow.always = ["read"]`). Because scope policy inherits broader source-scope write rules when the scope sets no `never`, promoting `s3://logs-bucket/` as an ordinary root would also admit writes (or write-approval prompts) on `s3://logs-bucket/` in every workspace. Under [`OQ-AR2`](#OQ-AR2) (Option A), user-derived default roots admit **reads only** on resources not already covered by a workspace-approved root (per [`AR-D4`](#AR-D4)); any write still requires an explicit workspace-approved `[call_roots]` entry.

### Pure vs. effectful split and one-writer ownership ([`AR-D5`](#AR-D5))

| Layer | Component | Responsibility | One-writer rule |
| :--- | :--- | :--- | :--- |
| **Manifest grammar** | `internal/loopholedecl` | Decodes and compiles `[call_broker.scope].root_patterns` and exposes offline root-validity check on `CallBrokerScope`. | Pure manifest decoder; no runtime I/O. |
| **Pure decision & gate** | `internal/config` | Computes `DefaultCallRoots` from the parsed user `ScopedBrokerPolicy` and selected declared-root declarations, tagging each root with `Origin` (`user-default` vs. `workspace-approved`), source alias, and declaring user file; updates `compareScope` ([`scopeapproval.go`](../../internal/config/scopeapproval.go#L594-L646)) so defaults-only activation hands over `approvedDefaultRoots` without triggering a per-workspace approval prompt or writing into workspace `.scope.json` ([`AR-D4`](#AR-D4)). | Read-only pure projection for root derivation; gate writes nothing into workspace `.scope.json` for defaults-only activation and still gates workspace-declared `[call_roots]` normally. |
| **Effectful shell** | `internal/cli/run` | Composes `DefaultCallRoots` with gate-approved workspace `[call_roots]` (applying [`AR-D4`](#AR-D4) nested-root suppression), renders launch disclosure, and writes the broker scope file and launch input (`yolo.call-broker-launch/2` today; `yolo.call-broker-launch/3` live snapshots once activated) carrying generic root-origin metadata. | Sole writer of broker scope files and launch inputs. Never writes user-derived roots into workspace config or workspace `.scope.json` root records. |
| **Runtime enforcement** | `internal/callbroker` & `internal/awsclassify` | `callbroker` enforces terminal-root admission and read-only default-root admission ([`OQ-AR2`](#OQ-AR2)) in `validateChain`, and forwards generic root-origin metadata in `callbroker.CLIInput` (no AWS branch in core); `parseEC2FenceRoot` honors workspace-approved single-fence precedence when `YOLO_AWS_FENCE` is unset and `cwMatchRoot` prefers covering workspace-approved `cloudwatch://` roots before user-derived defaults ([`AR-D4`](#AR-D4)). | Reads immutable launch input / verified snapshot only; never mutates config or approvals. |

### Composition, precedence, workspace narrowing, and live-reload timing ([`AR-D4`](#AR-D4))

Effective launch roots are composed from workspace-approved `[call_roots]` and user-derived default roots with explicit precedence rules so adding a user-wide default root cannot break a working workspace:

- **Exact duplicate:** When the same root appears in both lists, it is deduplicated to one effective root carrying **workspace-approved** provenance (so an explicit workspace `[call_roots]` entry upgrades that root from read-only default admission under [`OQ-AR2`](#OQ-AR2) to full workspace-approved admission).
- **Nested / overlapping roots (workspace ancestor covers user default):** S3's classifier selects the longest covering root string (`cover` in [`classifier.go`](../../internal/awsclassify/classifier.go#L388-L399)) for both reads and writes ([`classifier.go`](../../internal/awsclassify/classifier.go#L270)), and timed approvals bind the full resource chain including that terminal root ([`authority.md`](../reference/aws-operation-broker/authority.md#coverage)). If a workspace already has an approved root `W` (for example `s3://b/` or `s3://b`) that covers a narrower user-derived default root `D` (for example `s3://b/team/`) under the pack's `ScopeMatcher` (treating `s3://<bucket>` and `s3://<bucket>/` as equivalent bucket roots), `D` adds zero admission coverage over `W`. Composition **suppresses `D` from the classifier's effective root list** while keeping `[scopes.<alias>]` policy evaluation on `D` intact and disclosing `D` as *covered by workspace-approved root `W`* in `yolo check` and `yolo config why`. This guarantees that `D` neither shadows `W` into a read-only root under [`OQ-AR2`](#OQ-AR2) nor alters the terminal `location` chain and invalidates existing timed approvals on `W`.
- **Nested / overlapping roots (user default covers workspace descendant):** When a user default root `D` (`s3://b/`) is broader than a workspace-approved root `W` (`s3://b/team/`), both remain in the effective root list. S3's longest-covering-root rule still selects workspace-approved `W` for calls under `s3://b/team/` (preserving writes and timed approvals there), while `D` admits read-only calls in sibling prefixes such as `s3://b/other/` under [`OQ-AR2`](#OQ-AR2).
- **Multiple EC2 fences across layers:** Today `parseEC2FenceRoot` ([`ec2.go`](../../internal/awsclassify/ec2.go#L131-L162)) requires no `YOLO_AWS_FENCE` selector when a workspace has a single approved `ec2://<ws-fence>` root, and fails closed when two or more `ec2://` roots exist. Using the generic root-origin metadata passed in `callbroker.CLIInput` (no AWS branch in core per [`AR-D1`](#AR-D1)), to keep existing single-fence workspaces working when the operator adds a user-derived `ec2://<user-fence>` default root:
  - When `YOLO_AWS_FENCE` is **explicitly set**, it may select any effective `ec2://` root (workspace-approved or user-derived default).
  - When `YOLO_AWS_FENCE` is **unset** and there is **exactly one** workspace-approved `ec2://` root, `parseEC2FenceRoot` selects that workspace-approved fence rather than failing on ambiguity with user-derived default fences.
  - Otherwise (zero workspace-approved EC2 roots with multiple user-derived EC2 roots, or multiple workspace-approved EC2 roots), `YOLO_AWS_FENCE` remains required as today.
- **CloudWatch `host-login` vs. namespace-fenced roots across layers:** `cloudwatch://host-login` covers every CloudWatch namespace in the classifier, but is not a string prefix of `cloudwatch://AWS/Bedrock`, so core's generic `ScopeMatcher` prefix check cannot suppress the user default without adding an AWS-specific branch to core (violating [`AR-D1`](#AR-D1)). Today `cwMatchRoot` ([`cloudwatch.go`](../../internal/awsclassify/cloudwatch.go#L166-L195)) prefers a namespace-fenced root over `cloudwatch://host-login` and derives both the query ID and terminal root from it ([`cloudwatch.go`](../../internal/awsclassify/cloudwatch.go#L163)), which would allow a user default `cloudwatch://AWS/Bedrock` (`allow.always = ["read"]`) to shadow a workspace-approved `cloudwatch://host-login` (bypassing workspace `requests.read = "ask"`, timed approvals, and context routes tied to `host-login`). Using the same generic root-origin metadata in `callbroker.CLIInput`, `cwMatchRoot` matches in two passes:
  1. First, match against **workspace-approved** `cloudwatch://` roots (preferring a workspace-approved namespace root over a workspace-approved `cloudwatch://host-login`, preserving existing behavior).
  2. Only if no workspace-approved `cloudwatch://` root covers the query, match against **user-derived default** `cloudwatch://` roots (preferring a user-derived namespace root over a user-derived `cloudwatch://host-login`).
  This guarantees that a workspace-approved `cloudwatch://host-login` is never shadowed by a user-derived `cloudwatch://<namespace>` default, and that a workspace-approved `cloudwatch://AWS/Bedrock` stays selected for Bedrock queries when the user adds a `cloudwatch://host-login` default (while other namespaces fall through to user-derived `cloudwatch://host-login`).
- **Workspace gate: no per-workspace prompt for user-wide read-only defaults (owner ruling [`AR-D4`](#AR-D4)):** User config is already host-user-authored, outside the workspace trust boundary, and applies identically to every jail (unlike `.git/config` remotes, which depend on workspace state). Therefore, when a non-dormant source has **only** user-derived default roots (`!s.concrete() && len(s.Defaults) > 0` and no prior workspace root record), `compareScope` ([`scopeapproval.go`](../../internal/config/scopeapproval.go#L608-L646)) hands over `out.approvedDefaultRoots[s.Label]` without prompting per workspace and without writing any record into workspace `.scope.json`. Workspace pack selection (if `aws` is workspace-selected rather than user-selected) and workspace-declared `[call_roots]` keep their existing config-change gate and [`SBP-D26`](../reference/scoped-broker-policy/README.md#SBP-D26) declaration approval untouched.
- **Workspace narrowing:** Because [`scopedbrokerpolicy.go`](../../internal/config/scopedbrokerpolicy.go#L385-L430) validates the user (`ceiling`) and workspace (`ask`) `[scopes.<alias>]` layers independently and requires both `source` and `resource` (or `resources`) in each layer, a workspace that wants to refuse reads on a user-derived default root writes the full workspace scope block repeating `source` and `resource`:

  ```toml
  [scopes.team_bucket]
  source = "aws"
  resource = "s3://demo-bucket/team/"

  [scopes.team_bucket.requests]
  read = false
  ```

  A workspace can also disable the broker entirely by not selecting the pack. Writing `[call_roots] aws = []` in a local workspace file keeps its existing meaning (resetting project-layer `call_roots`) and does not mutate user-authored defaults.
- **Live-reload timing:** The production generic call-broker launch producer emits `yolo.call-broker-launch/2` ([`launchinput.go`](../../internal/cli/run/launchinput.go#L159-L179)) and bound daemons refresh both `Repos` and `DefaultReadOnlyRoots` from the live scope file on every request. Running `yolo config apply` recomposes workspace-approved roots and user-derived default roots and atomically replaces both disjoint lists in the live scope file (via `ReplaceScopeRootsContext` / `ReplaceScopeRootsCheckedContext` on `/2`, and `ReplacePolicyContext` on `/3` once activated), so applied root changes reach a running broker's next call (matching [`changetiming.go`](../../internal/changetiming/changetiming.go#L117-L120)), while un-applied edits take effect on the **next launch**. Once `/3` production apply is activated, `yolo.call-broker-launch/3` launch inputs omit frozen root authority and both disjoint root lists live strictly in the verified `PolicySnapshot`.

### Loud disclosure and inspection ([`AR-D6`](#AR-D6))

Every surface that reports broker roots must distinguish user-derived default roots from workspace-approved roots:

- **Launch disclosure:** lists active user-derived default roots with their declaring `[scopes.<alias>]` and read-only tag ([`OQ-AR2`](#OQ-AR2)) separately from workspace-approved `[call_roots]`.
- **`yolo check`:** reports active user-derived default roots, notes any default root suppressed because a workspace-approved root already covers it, flags non-root `always` read scopes as policy-only (not promoted), and notes when a workspace `[call_roots]` entry duplicates a user default root.
- **`yolo config why call_roots.<source>`:** shows workspace-declared `call_roots`, active user-derived default roots, and suppressed user-derived default roots with their `[scopes.<alias>]` user-config file/line provenance.
- **`yolo access`:** reflects effective roots from the running broker (unchanged source of truth), displaying origin/read-only metadata when present.

---

## 3. Edge cases, failure modes, and forbidden behavior

| Case | Required behavior |
| :--- | :--- |
| **Zero eligible user scopes** | Broker behavior is byte-for-byte identical to today: without workspace `[call_roots]`, the declaration stays inactive ([`SBP-D26`](../reference/scoped-broker-policy/README.md#SBP-D26)) and starts no daemon. |
| **Multi-resource `resources = [...]` with mixed valid/non-root entries** | Under [`OQ-AR1`](#OQ-AR1) (Option A), entries matching `[call_broker.scope].root_patterns` promote and non-root entries stay policy-only with a `yolo check` note. |
| **Duplicate root in user scope and workspace `[call_roots]`** | Deduplicated to one effective root carrying workspace-approved provenance; never triggers duplicate-root validation failure. |
| **Nested roots: workspace ancestor covers narrower user default (e.g. workspace `s3://b/`, user `s3://b/team/`)** | User default `s3://b/team/` is suppressed from the classifier's root list so S3 longest-prefix selection keeps resolving calls under `team/` to workspace-approved `s3://b/` (preserving writes and existing timed approvals on `s3://b/`). User `[scopes.<alias>]` policy rules for `s3://b/team/` still apply, and `yolo check` / `yolo config why` report the suppression. |
| **Nested roots: user default covers narrower workspace root (e.g. user `s3://b/`, workspace `s3://b/team/`)** | Both roots stay active; S3 longest-prefix selection resolves `s3://b/team/*` to workspace-approved `s3://b/team/` (writes and timed approvals intact) and resolves sibling prefixes (`s3://b/other/*`) to read-only user-derived `s3://b/` under [`OQ-AR2`](#OQ-AR2). |
| **Multiple EC2 fences across workspace and user layers** | Explicit `YOLO_AWS_FENCE` selects any effective fence (workspace-approved or user-derived). When `YOLO_AWS_FENCE` is unset and the workspace has exactly one workspace-approved `ec2://` root, that workspace fence remains the implicit selection so existing single-fence workspaces keep working. Otherwise (multiple workspace fences, or zero workspace fences with multiple user-derived fences), `YOLO_AWS_FENCE` is required ([`ec2.go`](../../internal/awsclassify/ec2.go#L131-L162)). |
| **CloudWatch `host-login` vs. namespace-fenced roots across layers** | `cwMatchRoot` ([`cloudwatch.go`](../../internal/awsclassify/cloudwatch.go#L166-L195)) uses generic root-origin metadata in `callbroker.CLIInput` to match workspace-approved `cloudwatch://` roots before user-derived defaults. When a workspace approves `cloudwatch://host-login` and the user adds `cloudwatch://AWS/Bedrock` (`allow.always = ["read"]`), Bedrock queries still resolve to `cloudwatch://host-login` (preserving workspace `requests.read = "ask"`, timed approvals, and context routes tied to `host-login`). Conversely, when a workspace approves `cloudwatch://AWS/Bedrock` and the user adds `cloudwatch://host-login`, Bedrock queries stay on `cloudwatch://AWS/Bedrock` while other namespaces fall through to user-derived `cloudwatch://host-login`. |
| **First activation with user-derived defaults only (zero workspace `[call_roots]`)** | Under owner ruling [`AR-D4`](#AR-D4), `compareScope` ([`scopeapproval.go`](../../internal/config/scopeapproval.go#L608-L646)) hands over `out.approvedDefaultRoots[s.Label]` without raising a per-workspace `[y/N]` prompt and without writing anything into workspace `.scope.json`. Launch output still discloses the active user-derived default roots and their declaring `[scopes.<alias>]`. |
| **Unselected pack in user config** | User `[scopes.<alias>]` for an unselected pack stays inert, emits no default root, and starts no daemon. |
| **Transient syntax error in user config** | Cold launch, `yolo check`, and `yolo approve` fail closed. Long-lived broker daemons keep their existing last-valid-config fallback with a loud note ([`sources-and-inspection.md`](../reference/scoped-broker-policy/sources-and-inspection.md#host-inspection-editing-and-resilience)). |
| **Concurrency and ordering** | Pure projection runs once per launch/check in deterministic alias + resource order. Once `/3` live snapshots are active, updates serialize under the source lock (`ReplacePolicyContext`). |
| **Existing workspaces and legacy JSONC** | Existing workspaces with `[call_roots]` or legacy JSONC `brokered.<source>.roots` require no config migration and keep their workspace root approvals, with two explicit effects: (1) adding `[call_broker.scope].root_patterns` to `packs/aws` updates its `CallBrokerDeclarationHash`, triggering one standard workspace gate re-confirmation for `aws`; (2) any non-suppressed user-derived default roots become additionally available in workspaces that select the pack (while nested workspace-covered defaults are suppressed and single workspace EC2 fences stay the implicit default). |

**Forbidden behavior:**
- Never promote `on_request`-only or `never`-only user scopes into default roots.
- Never silently widen or repair a non-root scope resource into a root (for example, `s3://`, `s3://bkt/team`, `ce://host-login/get-tags`, or `ec2://dev-fence/instance/i-123`).
- Never let a user-derived default root shadow a covering workspace-approved root (including S3 prefix roots and CloudWatch `host-login` vs. namespace-fenced roots) and break workspace ask rules, writes, context routes, or timed approvals.
- Never prompt per workspace or write workspace `.scope.json` records when a broker activates solely from host-user-authored read-only default roots ([`AR-D4`](#AR-D4)); keep dormant-source refusal and workspace-declared `[call_roots]` gating intact.
- Never write user-derived default roots into workspace config files or workspace `.scope.json` root approval records.
- Never invoke pack classifiers or host `aws` during config load, `yolo check`, or `yolo config why`.
- Never admit a user-derived default root silently without surfacing it in launch disclosure and `yolo config why`.

---

## 4. What done looks like

An operator can verify the shipped behavior directly without reading internal tests:

1. **Zero workspace boilerplate and zero per-workspace prompt for standing read scopes:** Configure `[scopes.team_bucket]` in user config with `source = "aws"`, `resource = "s3://demo-bucket/team/"`, and `allow.always = ["read"]`. In a workspace that selects `aws` and declares **no** `[call_roots]`, launching a jail requires no per-workspace approval prompt and writes nothing to `.scope.json` ([`AR-D4`](#AR-D4)); it discloses `s3://demo-bucket/team/` as a user-derived default root, starts the AWS broker, and allows read calls under `s3://demo-bucket/team/`. Adding another valid user-derived default root later requires no workspace `[call_roots]` edit and no workspace gate prompt.
2. **`on_request` ceiling stays workspace-gated:** Configure `[scopes.audit_bucket]` in user config with `allow.on_request = ["read"]` (and no `always`). In that same workspace with no `[call_roots]`, `s3://audit-bucket/` is **not** admitted until the workspace declares `[call_roots] aws = ["s3://audit-bucket/"]` and passes `yolo config apply`.
3. **Non-root scopes rejected offline by pack `root_patterns`:** Configure user scopes with `s3://`, `s3://demo-bucket/team` (missing trailing `/`), and `ce://host-login/get-tags` with `allow.always = ["read"]`. None is promoted as a default root and none starts the broker on its own; `yolo check` explains each is policy-only ([`OQ-AR1`](#OQ-AR1)).
4. **Nested workspace-approved S3 roots stay intact:** In a workspace with approved `[call_roots] aws = ["s3://demo-bucket/"]` and a user default scope for `s3://demo-bucket/team/`, calls under `s3://demo-bucket/team/` still resolve to workspace-approved `s3://demo-bucket/` — writes and existing timed approvals on `s3://demo-bucket/` continue working, and `yolo check` reports `s3://demo-bucket/team/` as covered by `s3://demo-bucket/`.
5. **Single-fence EC2 workspaces stay intact alongside user EC2 defaults:** In a workspace with one approved `ec2://prod-fence` root and a user default scope for `ec2://dev-fence`, unprefixed `aws ec2 describe-instances` continues targeting `ec2://prod-fence` without requiring `YOLO_AWS_FENCE`, while `YOLO_AWS_FENCE=dev-fence aws ec2 describe-instances` reaches the user-derived default fence.
6. **CloudWatch `host-login` stays intact alongside user namespace defaults:** In a workspace with approved `[call_roots] aws = ["cloudwatch://host-login"]` (and workspace `[scopes.cw.requests] read = "ask"`) plus a user default scope for `cloudwatch://AWS/Bedrock` (`allow.always = ["read"]`), Bedrock CloudWatch queries still resolve to `cloudwatch://host-login` and trigger the workspace's ask rule (keeping timed approvals and context routes bound to `host-login` intact). Conversely, when a workspace approves `cloudwatch://AWS/Bedrock` and the user adds `cloudwatch://host-login`, Bedrock queries stay on `cloudwatch://AWS/Bedrock` while other namespaces fall through to user-derived `cloudwatch://host-login`.
7. **Inspection tells the truth:** `yolo config why call_roots.aws`, `yolo check`, and `yolo access` each distinguish active user-derived default roots, suppressed user defaults, and workspace-approved `[call_roots]`.
8. **Read-only write boundary ([`OQ-AR2`](#OQ-AR2)):** A write call against an un-covered user-derived default root without a matching workspace `[call_roots]` entry is refused naming `yolo config add call_roots.aws ...`.

---

## 5. Decision ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-AR1"></a>[`OQ-AR1`](#OQ-AR1) | **Option A — Automatic for valid `allow.always` read scopes.** Relax [RC-D73](../reference/config/rulings.md#RC-D73) so any user-scope `[scopes.<alias>]` entry with `allow.always` read whose resource matches `[call_broker.scope].root_patterns` becomes a default admission root; `on_request` scopes still require workspace `[call_roots]` and non-root scopes stay policy-only. | 2026-12-24 | [§2](#2-proposed-shape-and-boundaries) | Yes (`deed21b98`, `f97c670a0`, `12d79de66`, `de0bb9bdb`, `d72edcf48`) |
| <a id="OQ-AR2"></a>[`OQ-AR2`](#OQ-AR2) | **Option A — Read-only admission.** User-derived default roots admit read operations only (on resources not already covered by a workspace-approved root per [`AR-D4`](#AR-D4)); any write still requires an explicit workspace-approved `[call_roots]` entry. | 2026-12-24 | [§2](#2-proposed-shape-and-boundaries) | Yes (`86fe1e7a2`, `1913d2467`, `de0bb9bdb`, `d72edcf48`) |
| <a id="AR-D1"></a>AR-D1 | *Designer's decision (reversible by the owner).* Implement default-root derivation generically for any `[call_broker]` pack in `scope.roots = "declared"` mode rather than hardcoding `source == "aws"` in core; remote-derived sources stay unaffected. | 2026-12-24 | [§2](#2-proposed-shape-and-boundaries) | Yes (`deed21b98`, `86fe1e7a2`, `1913d2467`, `f97c670a0`, `de0bb9bdb`, `d72edcf48`) |
| <a id="AR-D2"></a>AR-D2 | *Designer's decision (reversible by the owner).* Add optional `[call_broker.scope].root_patterns` (`[]string`, `json:",omitempty"`) anchored RE2 patterns to pack manifests so core validates default-root candidates offline without running classifiers or hardcoding AWS rules; EC2 rejects trailing `/` (`^ec2://[a-z0-9][a-z0-9._-]{0,62}$`) to match `validateChain` byte-equality without silent normalization; adding `root_patterns` to `packs/aws` intentionally updates its `CallBrokerDeclarationHash`, pinned by classifier and `validateChain` parity tests; never silently widen or repair non-root resources. | 2026-12-25 | [§2](#2-proposed-shape-and-boundaries) | Yes (`deed21b98`, `55b90982e`) |
| <a id="AR-D3"></a>AR-D3 | *Designer's decision (reversible by the owner).* Both broad `allow.always = ["read"]` and explicit read-cell tokens (`allow.always = ["read.<cell>"]`) qualify when not overridden by a covering `never` at that scope; `on_request`-only and `never`-only scopes never produce default roots. | 2026-12-24 | [§2](#2-proposed-shape-and-boundaries) | Yes (`f97c670a0`) |
| <a id="AR-D4"></a>AR-D4 | **Owner ruling (2026-12-26, reversing designer's initial `SBP-D26` default-only prompt choice):** Effective launch roots are the composed union of workspace-approved `[call_roots]` and user-derived default roots: exact duplicates keep workspace-approved provenance; user defaults covered by a workspace-approved prefix ancestor are suppressed from the classifier root list (preserving S3 writes and timed approvals while keeping policy scopes intact); generic root-origin metadata in `callbroker.CLIInput` lets pack classifiers preserve workspace precedence without AWS branches in core — `parseEC2FenceRoot` keeps a single workspace-approved `ec2://` root as the implicit fence when `YOLO_AWS_FENCE` is unset and `cwMatchRoot` matches workspace-approved `cloudwatch://` roots (including `cloudwatch://host-login`) before user-derived defaults; **user-wide read-only defaults come from host-user config and apply to every jail rather than workspace state, so defaults-only activation never prompts per workspace and writes nothing into workspace `.scope.json`** (workspace-declared `[call_roots]` and dormant-source refusal stay gated); workspaces narrow via a full workspace `[scopes.<alias>]` block repeating `source` and `resource` with `[scopes.<alias>.requests] read = false`. | 2026-12-26 | [§2](#2-proposed-shape-and-boundaries) | Yes (`1913d2467`, `f97c670a0`, `12d79de66`, `de0bb9bdb`, `d72edcf48`) |
| <a id="AR-D5"></a>AR-D5 | *Designer's decision (reversible by the owner; updated per [`AR-D4`](#AR-D4) / `12d79de66`).* `internal/loopholedecl` compiles `[call_broker.scope].root_patterns`; pure projection in `internal/config` computes tagged `DefaultCallRoots` and `compareScope` (`scopeapproval.go`) hands over defaults-only user-config activations without prompting per workspace or writing `.scope.json` while keeping workspace-declared `[call_roots]` gated; `internal/cli/run` is the sole writer of launch inputs and scope files carrying generic root-origin metadata; `internal/callbroker` forwards root-origin metadata in `CLIInput` to pack classifiers. | 2026-12-24 | [§2](#2-proposed-shape-and-boundaries) | Yes (`deed21b98`, `86fe1e7a2`, `7112a4148`, `1913d2467`, `f97c670a0`, `12d79de66`, `de0bb9bdb`, `d72edcf48`) |
| <a id="AR-D6"></a>AR-D6 | *Designer's decision (reversible by the owner).* Launch disclosure, `yolo check`, `yolo config why`, and `yolo access` explicitly distinguish active user-derived default roots, workspace-covered suppressed defaults, and workspace-approved `[call_roots]` (naming the declaring user `[scopes.<alias>]`). | 2026-12-24 | [§2](#2-proposed-shape-and-boundaries) | Yes (`de0bb9bdb`, `d72edcf48`, `b8eff82e5`) |

---

## 6. Queue hand-off

### Route user-wide AWS default-root rulings into build items

When an operator grants standing read access to a shared AWS resource in their user config, every workspace that selects the AWS pack previously had to repeat that resource in its own workspace root list and pass the workspace approval gate before the broker would start. Both owner open questions are ruled Option A in the [Decision ledger](#5-decision-ledger): [`OQ-AR1`](#OQ-AR1) relaxes [RC-D73](../reference/config/rulings.md#RC-D73) so valid user `allow.always` read scopes automatically supply default broker roots, and [`OQ-AR2`](#OQ-AR2) restricts those user-derived default roots to read-only admission, with [`AR-D4`](#AR-D4) (`12d79de66`) removing per-workspace prompting for user-wide defaults. Runtime Tasks `ar1`–`ar5` are landed on trunk (`status: accepted`, `stage: BUILT`); Task `ar6` of [`user-wide-aws-scope-roots-plan.md`](user-wide-aws-scope-roots-plan.md#task-ar6-update-reference-docs-cli-config-reference-user-guide-and-mark-design-built) reconciles the reference docs, CLI config reference, and user guide.

**Outcomes:**
- Keep the settled [`OQ-AR1`](#OQ-AR1) (Option A) and [`OQ-AR2`](#OQ-AR2) (Option A) rulings aligned between this design's normative body, decision ledger, and companion plan.
- Author a companion implementation plan with ordered build items covering manifest root-pattern validation, pure root projection, active-declaration gating, workspace-root precedence across S3, EC2, and CloudWatch, read-only default-root admission enforcement, launch disclosure, and host inspection.
- Route the settled design and companion plan from the roadmap and verify all documentation checks pass.

**Agent Details:**
- **Ref:** [`user-wide-aws-scope-roots.md`](user-wide-aws-scope-roots.md) ([`OQ-AR1`](#OQ-AR1), [`OQ-AR2`](#OQ-AR2), [`AR-D1`](#AR-D1)–[`AR-D6`](#AR-D6)), [`authority.md`](../reference/aws-operation-broker/authority.md), [`rulings.md`](../reference/config/rulings.md#RC-D73), and [`item-idea-1e24d80ea5.txt`](../intake/item-idea-1e24d80ea5.txt).
- **Where:** `docs/design/user-wide-aws-scope-roots.md`, `docs/design/user-wide-aws-scope-roots-plan.md`, `docs/plans/roadmap.md`.
- **Verify:** `uvx vantage-check check --strict docs/design/user-wide-aws-scope-roots.md docs/design/user-wide-aws-scope-roots-plan.md docs/plans/roadmap.md && uvx vantage-check index`


