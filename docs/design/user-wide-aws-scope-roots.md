---
title: "User-scope always-allowed scopes can supply default broker roots without workspace boilerplate"
date: 2026-12-24
status: in-review
stage: DESIGN
next: "Rule OQ-AR1 and OQ-AR2 — relaxing RC-D73 and read-only vs. ordinary default-root admission wait on the owner"
tags: [design, aws, brokers, config, scopes, authority]
summary: "Proposes deriving default call-broker admission roots from user-scope [scopes.<alias>] entries whose allow.always grants read, removing per-workspace [call_roots] boilerplate while preserving the workspace-request ceiling for on_request scopes, SBP-D26 active-declaration approval, pack-level offline root grammar, and workspace-root precedence across S3, EC2, and CloudWatch."
vantage:
  status-chip: true
---

# User-scope always-allowed scopes can supply default broker roots without workspace boilerplate

**Status:** 2026-12-24. Drafted from saved idea [`item-idea-1e24d80ea5.txt`](../intake/item-idea-1e24d80ea5.txt); nothing built. Codebase verified at `1bdf28b4b`.

> **In short.** When a host operator explicitly configures a user-scope `[scopes.<alias>]` with `allow.always = ["read"]`, yolo can expose its valid declared resources as default admission roots to jails without repeating `[call_roots]` in every workspace — provided we relax [RC-D73](../reference/config/rulings.md#RC-D73) explicitly, keep `on_request` scopes behind workspace requests, keep [`SBP-D26`](../reference/scoped-broker-policy/README.md#SBP-D26) active pack-declaration approval intact, validate root grammar offline via pack-declared `[call_broker.scope].root_patterns`, and keep workspace-approved roots dominant over nested or competing user defaults across S3, EC2, and CloudWatch.

**Why it matters.** Today an operator who grants standing read access to a shared S3 bucket or Cost Explorer in user config must still copy `[call_roots] aws = [...]` into every workspace and approve it at every workspace gate before the AWS broker will even start.

**The shape.** Packs declare their offline admission-root grammar in `[call_broker.scope].root_patterns`; a pure projection in `internal/config` derives tagged **user-derived default roots** from eligible user `[scopes.<alias>]` entries; `internal/cli/run` composes them with workspace-approved `[call_roots]` (suppressing user defaults covered by a workspace-approved prefix ancestor), keeps the one-time [`SBP-D26`](../reference/scoped-broker-policy/README.md#SBP-D26) pack-declaration gate on first activation without writing user roots into `.scope.json`, passes generic root-origin metadata to classifiers so pack rules (single-fence EC2 selection and CloudWatch `host-login` vs. namespace matching) prefer workspace-approved roots, and discloses both origins separately.

**Cost.** Relaxes the workspace-only root rule in [RC-D73](../reference/config/rulings.md#RC-D73), activates the broker in any workspace that selects the pack when the user has matching default roots (prompting once per workspace for the active pack declaration per [`SBP-D26`](../reference/scoped-broker-policy/README.md#SBP-D26)), and updates `packs/aws`'s `CallBrokerDeclarationHash` when `root_patterns` is added to its manifest (triggering one standard workspace gate re-confirmation).

**Start at [§2](#2-proposed-shape-and-boundaries)** — the root-derivation boundary, manifest root grammar, and precedence rules.

**Needs your ruling:** [OQ-AR1](#OQ-AR1), [OQ-AR2](#OQ-AR2).

**Reads with:** [`authority.md`](../reference/aws-operation-broker/authority.md) (AWS root grammar, coverage, and service isolation `P1`–`P3`), [`rulings.md`](../reference/config/rulings.md#RC-D73) (`RC-D73`), [`scoped-broker-policy/README.md`](../reference/scoped-broker-policy/README.md) (`SBP-D1`, `SBP-D26`), and [`policy-and-scopes.md`](../reference/scoped-broker-policy/policy-and-scopes.md) (rule layers and `ScopeMatcher`).

---

## 1. What exists today — and why it collides with RC-D73

Operation-broker access currently separates two orthogonal layers ([`scoped-broker-policy/README.md`](../reference/scoped-broker-policy/README.md)):

1. **Admission (`[call_roots]`):** Workspace-only TOML (`call_roots.<source> = [...]`, lowered to canonical `brokered.<source>.roots` per [RC-D73](../reference/config/rulings.md#RC-D73)). User-scope `call_roots` and outside-workspace declaring files are refused at config load ([`readablevalidate.go`](../../internal/config/readablevalidate.go#L159-L173), [`callroots.go`](../../internal/config/callroots.go#L12-L47)). A workspace must declare its roots and pass the host-side config-change gate before the broker starts ([`SBP-D26`](../reference/scoped-broker-policy/README.md#SBP-D26)). At runtime, `Classifier.validateChain` ([`classifier.go`](../../internal/callbroker/classifier.go#L454-L483)) requires the terminal resource ID of every classified chain to byte-equal an approved root.
2. **Policy ceiling (`[scopes.<alias>]`):** User-scope `[scopes.<alias>]` entries declare `source`, `resource` (or `resources`), and `[scopes.<alias>.allow]` (`always`, `on_request`, `never`) ([`scopedbrokerpolicy.go`](../../internal/config/scopedbrokerpolicy.go#L385-L529)). Scopes govern whether an admitted operation runs, asks, or refuses, and today they **never admit a resource** ([`authority.md`](../reference/aws-operation-broker/authority.md#scoped-broker-policy)).

### The collision with standing rulings

Allowing user-scope `[scopes.<alias>]` entries with `allow.always = ["read"]` to supply default admission roots directly revisits two standing constraints:

- **[RC-D73](../reference/config/rulings.md#RC-D73)** (author-approved, 2026-11-17): refuses user authorship of `call_roots.<source>` and defines roots as workspace-only context, never a grant or ceiling.
- **[`authority.md`](../reference/aws-operation-broker/authority.md#scoped-broker-policy) & [`SBP-D26`](../reference/scoped-broker-policy/README.md#SBP-D26):** state that `[scopes]` rows never widen what an approved root covers, that a pack declaration with zero workspace-approved or requested roots stays inactive and starts no pack code, and that active declaration changes get their own workspace gate prompt and refuse until approved. This design proposes relaxing the first half (letting user-derived default roots activate a selected declaration) while **preserving** the second half (active declaration approval on first activation and on declaration-hash changes).

Because both are standing rulings rather than incidental implementation details, relaxing them requires an explicit owner decision ([OQ-AR1](#OQ-AR1)).

### Critical tree finding: valid scope resources are not all valid AWS roots

`ScopeMatcher.ValidateScope` ([`resource.go`](../../internal/brokerpolicy/resource.go#L68-L94)) checks only that a `segment`-mode scope starts with a declared anchor (`s3://`, `ce://`, `ec2://`, `cloudwatch://`), and `ValidCallBrokerRoot` ([`callbroker.go`](../../internal/loopholedecl/callbroker.go#L115-L127)) is only a generic character-set and dot-segment check. Both accept non-root strings such as `s3://demo-bucket/team` and `ce://host-login/get-tags`. The stricter service-specific admission grammars live in the AWS classifier (`parseRoots` in [`classifier.go`](../../internal/awsclassify/classifier.go#L352-L395), `classifyCE` in [`ce.go`](../../internal/awsclassify/ce.go#L113-L121), `parseEC2FenceRoot` in [`ec2.go`](../../internal/awsclassify/ec2.go#L131-L162), and `cwMatchRoot` in [`cloudwatch.go`](../../internal/awsclassify/cloudwatch.go#L166-L195)), pinned directly by [`scopeparity_test.go`](../../internal/awsclassify/scopeparity_test.go#L68-L75):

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

If the owner approves relaxing [RC-D73](../reference/config/rulings.md#RC-D73) in [OQ-AR1](#OQ-AR1), the remaining architecture is settled as follows (all `AR-D*` items are designer proposals, reversible by the owner):

### Generic declared-root core ([`AR-D1`](#AR-D1))

The derivation rule belongs to the generic declared-root `[call_broker]` machinery (`scope.roots = "declared"`), not a hardcoded `source == "aws"` branch in core. Remote-derived sources (such as `circleci`) do not use declared roots and are unaffected. AWS is the first shipped declared-root consumer.

### Eligibility and `on_request` preservation ([`AR-D3`](#AR-D3))

A user-scope `[scopes.<alias>]` entry (expanding multi-resource `resources = [...]` to one candidate per resource string) qualifies for default-root derivation when all four hold:

1. Its `source` is a selected `[call_broker]` pack in `scope.roots = "declared"` mode.
2. Under [OQ-AR1](#OQ-AR1): either automatically (Option A) or when explicitly marked `default_root = true` (Option B).
3. Its user `[scopes.<alias>.allow]` grants standing read allowance in `always` — either broad `"read"` or at least one explicit `"read.<cell>"` token — and no covering `never` token at that same scope removes all read allowance.
4. Its resource string passes the pack's offline root grammar ([`AR-D2`](#AR-D2)).

**`on_request` ceiling preserved:** A user scope whose only read allowance is `on_request` (or `never`, or write-only tokens) **never** produces a default root. Workspaces must still declare `[call_roots]` and pass the workspace config-change gate for `on_request` scopes.

### Declarative offline root grammar in `[call_broker.scope]` ([`AR-D2`](#AR-D2))

Because core config loading and `yolo check` must never run pack classifiers or host binaries ([`policy-and-scopes.md`](../reference/scoped-broker-policy/policy-and-scopes.md#what-scope-matching-is-not)), and core must not hardcode AWS-specific root syntax ([`AR-D1`](#AR-D1)), add an optional `root_patterns` list (`[]string`, `json:",omitempty"`) to `[call_broker.scope]` in `CallBrokerScope` ([`callbroker.go`](../../internal/loopholedecl/callbroker.go#L67-L74)):

- **Manifest schema & validation:** Each entry in `root_patterns` is an anchored RE2 regular expression (must begin with `^` and end with `$`, bounded in count and byte length, compiled with `regexp.Compile` during manifest decode in `parseCallBrokerScope`). Unknown or invalid regexes fail manifest decode.
- **Offline candidate check:** A candidate resource string is a valid admission root if and only if it passes:
  1. `ValidCallBrokerRoot` ([`callbroker.go`](../../internal/loopholedecl/callbroker.go#L115-L127)) — character set, length, no control chars, no `.` or `..` path segments;
  2. Not byte-equal to a bare anchor in `[call_broker.scope].anchors`; and
  3. When `root_patterns` is non-empty, matches at least one compiled pattern in `root_patterns`. (When a third-party or legacy pack omits `root_patterns`, steps 1–2 apply.)
- **AWS pack `root_patterns`:** [`packs/aws/loopholes/aws-broker/loophole.toml`](../../packs/aws/loopholes/aws-broker/loophole.toml#L41-L45) declares four patterns mirroring `internal/awsclassify`:
  - S3 bucket or trailing-slash prefix: `^s3://[a-z0-9][a-z0-9.-]{1,61}[a-z0-9](/([A-Za-z0-9._-]+/)*)?$` (rejects `s3://`, `s3://demo-bucket/team`, and empty `//` segments; `parseRoots` continues to enforce S3's dotted-quad IP and `..`-in-bucket checks at runtime).
  - Cost Explorer exact root: `^ce://host-login$` (rejects `ce://` and `ce://host-login/get-tags`).
  - EC2 fence root: `^ec2://[a-z0-9][a-z0-9._-]{0,62}/?$` (rejects `ec2://` and `ec2://dev-fence/instance/i-123`).
  - CloudWatch root: `^cloudwatch://(?:host-login|[A-Za-z0-9._:-]+(?:/[A-Za-z0-9._:-]+)*)$` (rejects `cloudwatch://`, trailing `/`, and empty `//` segments).
  - A parity test in [`scopeparity_test.go`](../../internal/awsclassify/scopeparity_test.go) pins that `packs/aws`'s `root_patterns` agrees with `parseRoots`, `classifyCE`, `parseEC2FenceRoot`, and `cwMatchRoot` across valid and invalid root vectors so manifest and classifier cannot drift.
- **Declaration hash effect:** Because `CallBrokerScope.RootPatterns` carries `json:",omitempty"`, manifests that omit `root_patterns` keep their exact existing `CallBrokerDeclarationHash` (preserving [`TestScopedMetadataPreservesOldDeclarationHashes`](../../internal/loopholedecl/scopedmetadata_test.go#L86-L103)). Adding `root_patterns` to `packs/aws` **intentionally updates** `packs/aws`'s `CallBrokerDeclarationHash` (`CallBrokerDeclarationHash` hashes `json.Marshal(b)` at [`callbroker.go`](../../internal/loopholedecl/callbroker.go#L302-L305)), so workspaces with an existing `aws` gate approval will re-confirm the updated pack declaration at their next config-change gate — standard pack-manifest upgrade behavior, never bypassed.
- **Non-root outcome & no silent widening:** Under Option A of [OQ-AR1](#OQ-AR1), a valid policy scope whose resource fails `root_patterns` (such as `s3://`, `s3://demo-bucket/team`, `ce://host-login/get-tags`, or `ec2://dev-fence/instance/i-123`) stays a valid policy-only scope, is **not** promoted into default roots, starts no broker on its own, and is surfaced by `yolo check` and `yolo config why` as policy-only. Under Option B (`default_root = true`), setting `default_root = true` on a resource that fails `root_patterns` is a config-load error naming the invalid root. Core never repairs or widens a resource string (never appends `/` to `s3://demo-bucket/team` or truncates `ce://host-login/get-tags`).

### Read-only vs. ordinary admission ([OQ-AR2](#OQ-AR2))

A subtle security boundary arises when a user holds a source-wide write ceiling (such as `[allow.aws] on_request = ["all.put_objects"]` or `always = ["all.put_objects"]`) alongside a read-only user scope `[scopes.logs]` (`resource = "s3://logs-bucket/"`, `allow.always = ["read"]`). Because scope policy inherits broader source-scope write rules when the scope sets no `never`, promoting `s3://logs-bucket/` as an **ordinary** root would also admit writes (or write-approval prompts) on `s3://logs-bucket/` in every workspace. [OQ-AR2](#OQ-AR2) asks the owner whether user-derived default roots admit **reads only** (writes still require a workspace-approved `[call_roots]` entry) or act as **ordinary roots** governed by existing write policy — taking into account the nested-root precedence rule in [`AR-D4`](#AR-D4).

### Pure vs. effectful split and one-writer ownership ([`AR-D5`](#AR-D5))

| Layer | Component | Responsibility | One-writer rule |
| :--- | :--- | :--- | :--- |
| **Manifest grammar** | `internal/loopholedecl` | Decodes and compiles `[call_broker.scope].root_patterns` and exposes offline root-validity check on `CallBrokerScope`. | Pure manifest decoder; no runtime I/O. |
| **Pure decision & gate** | `internal/config` | Computes `DefaultCallRoots` from the parsed user `ScopedBrokerPolicy` and selected declared-root declarations, tagging each root with `Origin` (`user-default` vs. `workspace-approved`), source alias, and declaring user file; updates `compareScope` ([`scopeapproval.go`](../../internal/config/scopeapproval.go#L569-L625)) so a declaration activated solely by user-derived default roots triggers the [`SBP-D26`](../reference/scoped-broker-policy/README.md#SBP-D26) active-declaration gate without recording user-derived roots in `.scope.json` root records. | Read-only pure projection for root derivation; gate writes only declaration disclosure/hash under `selectedDeclarationRecordKey(s)`, never user-derived roots under `s.Source`. |
| **Effectful shell** | `internal/cli/run` | Composes `DefaultCallRoots` with gate-approved workspace `[call_roots]` (applying [`AR-D4`](#AR-D4) nested-root suppression), renders launch disclosure, and writes the broker scope file and launch input (`yolo.call-broker-launch/2` today; `yolo.call-broker-launch/3` live snapshots once activated) carrying generic root-origin metadata. | Sole writer of broker scope files and launch inputs. Never writes user-derived roots into workspace config or workspace `.scope.json` root records. |
| **Runtime enforcement** | `internal/callbroker` & `internal/awsclassify` | `callbroker` enforces terminal-root admission in `validateChain` (and read-only root admission if [OQ-AR2](#OQ-AR2) selects Option A) and forwards generic root-origin metadata in `callbroker.CLIInput` (no AWS branch in core); `parseEC2FenceRoot` honors workspace-approved single-fence precedence when `YOLO_AWS_FENCE` is unset and `cwMatchRoot` prefers covering workspace-approved `cloudwatch://` roots before user-derived defaults ([`AR-D4`](#AR-D4)). | Reads immutable launch input / verified snapshot only; never mutates config or approvals. |

### Composition, precedence, workspace narrowing, and live-reload timing ([`AR-D4`](#AR-D4))

Effective launch roots are composed from workspace-approved `[call_roots]` and user-derived default roots with explicit precedence rules so adding a user-wide default root cannot break a working workspace:

- **Exact duplicate:** When the same root appears in both lists, it is deduplicated to one effective root carrying **workspace-approved** provenance (so under [OQ-AR2](#OQ-AR2) Option A, an explicit workspace `[call_roots]` entry upgrades that root to full workspace-approved admission).
- **Nested / overlapping roots (workspace ancestor covers user default):** S3's classifier selects the longest covering root string (`cover` in [`classifier.go`](../../internal/awsclassify/classifier.go#L382-L395)) for both reads and writes ([`classifier.go`](../../internal/awsclassify/classifier.go#L265)), and timed approvals bind the full resource chain including that terminal root ([`authority.md`](../reference/aws-operation-broker/authority.md#coverage)). If a workspace already has an approved root `W` (for example `s3://b/` or `s3://b`) that covers a narrower user-derived default root `D` (for example `s3://b/team/`) under the pack's `ScopeMatcher` (treating `s3://<bucket>` and `s3://<bucket>/` as equivalent bucket roots), `D` adds zero admission coverage over `W`. Composition **suppresses `D` from the classifier's effective root list** while keeping `[scopes.<alias>]` policy evaluation on `D` intact and disclosing `D` as *covered by workspace-approved root `W`* in `yolo check` and `yolo config why`. This guarantees that `D` neither shadows `W` into a read-only root under [OQ-AR2](#OQ-AR2) Option A nor alters the terminal `location` chain and invalidates existing timed approvals on `W` under either option.
- **Nested / overlapping roots (user default covers workspace descendant):** When a user default root `D` (`s3://b/`) is broader than a workspace-approved root `W` (`s3://b/team/`), both remain in the effective root list. S3's longest-covering-root rule still selects workspace-approved `W` for calls under `s3://b/team/` (preserving writes and timed approvals there), while `D` admits calls in sibling prefixes such as `s3://b/other/` according to [OQ-AR2](#OQ-AR2).
- **Multiple EC2 fences across layers:** Today `parseEC2FenceRoot` ([`ec2.go`](../../internal/awsclassify/ec2.go#L131-L162)) requires no `YOLO_AWS_FENCE` selector when a workspace has a single approved `ec2://<ws-fence>` root, and fails closed when two or more `ec2://` roots exist. Using the generic root-origin metadata passed in `callbroker.CLIInput` (no AWS branch in core per [`AR-D1`](#AR-D1)), to keep existing single-fence workspaces working when the operator adds a user-derived `ec2://<user-fence>` default root:
  - When `YOLO_AWS_FENCE` is **explicitly set**, it may select any effective `ec2://` root (workspace-approved or user-derived default).
  - When `YOLO_AWS_FENCE` is **unset** and there is **exactly one** workspace-approved `ec2://` root, `parseEC2FenceRoot` selects that workspace-approved fence rather than failing on ambiguity with user-derived default fences.
  - Otherwise (zero workspace-approved EC2 roots with multiple user-derived EC2 roots, or multiple workspace-approved EC2 roots), `YOLO_AWS_FENCE` remains required as today.
- **CloudWatch `host-login` vs. namespace-fenced roots across layers:** `cloudwatch://host-login` covers every CloudWatch namespace in the classifier, but is not a string prefix of `cloudwatch://AWS/Bedrock`, so core's generic `ScopeMatcher` prefix check cannot suppress the user default without adding an AWS-specific branch to core (violating [`AR-D1`](#AR-D1)). Today `cwMatchRoot` ([`cloudwatch.go`](../../internal/awsclassify/cloudwatch.go#L166-L195)) prefers a namespace-fenced root over `cloudwatch://host-login` and derives both the query ID and terminal root from it ([`cloudwatch.go`](../../internal/awsclassify/cloudwatch.go#L163)), which would allow a user default `cloudwatch://AWS/Bedrock` (`allow.always = ["read"]`) to shadow a workspace-approved `cloudwatch://host-login` (bypassing workspace `requests.read = "ask"`, timed approvals, and context routes tied to `host-login`). Using the same generic root-origin metadata in `callbroker.CLIInput`, `cwMatchRoot` matches in two passes:
  1. First, match against **workspace-approved** `cloudwatch://` roots (preferring a workspace-approved namespace root over a workspace-approved `cloudwatch://host-login`, preserving existing behavior).
  2. Only if no workspace-approved `cloudwatch://` root covers the query, match against **user-derived default** `cloudwatch://` roots (preferring a user-derived namespace root over a user-derived `cloudwatch://host-login`).
  This guarantees that a workspace-approved `cloudwatch://host-login` is never shadowed by a user-derived `cloudwatch://<namespace>` default, and that a workspace-approved `cloudwatch://AWS/Bedrock` stays selected for Bedrock queries when the user adds a `cloudwatch://host-login` default (while other namespaces fall through to user-derived `cloudwatch://host-login`).
- **Workspace gate: no root gate for user defaults, active pack-declaration gate ([`SBP-D26`](../reference/scoped-broker-policy/README.md#SBP-D26)) preserved:** User config is already host-user-authored and outside the workspace trust boundary, so user-derived default roots themselves require no workspace `[call_roots]` entry, are never written into workspace config or `.scope.json` root records (`out.next[s.Source]`), and adding or editing them never triggers a workspace root prompt. However, the second half of [`SBP-D26`](../reference/scoped-broker-policy/README.md#SBP-D26) remains in force: when user-derived default roots activate a pack declaration in a workspace that has zero workspace `[call_roots]` and no prior declaration approval, `compareScope` ([`scopeapproval.go`](../../internal/config/scopeapproval.go#L584-L618)) treats the source as active rather than skipping it, prompts once to approve the active pack declaration (disclosing its host program, classifier, and `CallBrokerDeclarationHash` and recording only `selectedDeclarationRecordKey(s)` in `.scope.json` without writing any root entry under `s.Source`), and refuses until approved — and re-prompts whenever the active declaration changes (such as on pack upgrade). Workspace pack selection (if `aws` is workspace-selected rather than user-selected) and workspace `[call_roots]` keep their existing config-change gate untouched.
- **Workspace narrowing:** Because [`scopedbrokerpolicy.go`](../../internal/config/scopedbrokerpolicy.go#L385-L430) validates the user (`ceiling`) and workspace (`ask`) `[scopes.<alias>]` layers independently and requires both `source` and `resource` (or `resources`) in each layer, a workspace that wants to refuse reads on a user-derived default root writes the full workspace scope block repeating `source` and `resource`:

  ```toml
  [scopes.team_bucket]
  source = "aws"
  resource = "s3://demo-bucket/team/"

  [scopes.team_bucket.requests]
  read = false
  ```

  A workspace can also disable the broker entirely by not selecting the pack. Writing `[call_roots] aws = []` in a local workspace file keeps its existing meaning (resetting project-layer `call_roots`) and does not mutate user-authored defaults.
- **Live-reload timing:** Because the production generic call-broker launch producer currently emits `yolo.call-broker-launch/2` ([`launchinput.go`](../../internal/cli/run/launchinput.go#L154-L164)), changes to user-derived default roots take effect on the **next launch** (matching [`changetiming.go`](../../internal/changetiming/changetiming.go#L117-L120)), and will follow the live snapshot path once `/3` production apply is activated.

### Loud disclosure and inspection ([`AR-D6`](#AR-D6))

Every surface that reports broker roots must distinguish user-derived default roots from workspace-approved roots:

- **Launch disclosure:** lists active user-derived default roots with their declaring `[scopes.<alias>]` (and read-only tag if [OQ-AR2](#OQ-AR2) selects Option A) separately from workspace-approved `[call_roots]`.
- **`yolo check`:** reports active user-derived default roots, notes any default root suppressed because a workspace-approved root already covers it, flags non-root `always` read scopes as policy-only (not promoted), and notes when a workspace `[call_roots]` entry duplicates a user default root.
- **`yolo config why call_roots.<source>`:** shows workspace-declared `call_roots`, active user-derived default roots, and suppressed user-derived default roots with their `[scopes.<alias>]` user-config file/line provenance.
- **`yolo access`:** reflects effective roots from the running broker (unchanged source of truth), displaying origin/read-only metadata when present.

---

## 3. Edge cases, failure modes, and forbidden behavior

| Case | Required behavior |
| :--- | :--- |
| **Zero eligible user scopes** | Broker behavior is byte-for-byte identical to today: without workspace `[call_roots]`, the declaration stays inactive ([`SBP-D26`](../reference/scoped-broker-policy/README.md#SBP-D26)) and starts no daemon. |
| **Multi-resource `resources = [...]` with mixed valid/non-root entries** | Under [OQ-AR1](#OQ-AR1) Option A, entries matching `[call_broker.scope].root_patterns` promote and non-root entries stay policy-only with a `yolo check` note. Under Option B (`default_root = true`), any entry failing `root_patterns` fails config load cleanly. |
| **Duplicate root in user scope and workspace `[call_roots]`** | Deduplicated to one effective root carrying workspace-approved provenance; never triggers duplicate-root validation failure. |
| **Nested roots: workspace ancestor covers narrower user default (e.g. workspace `s3://b/`, user `s3://b/team/`)** | User default `s3://b/team/` is suppressed from the classifier's root list so S3 longest-prefix selection keeps resolving calls under `team/` to workspace-approved `s3://b/` (preserving writes and existing timed approvals on `s3://b/`). User `[scopes.<alias>]` policy rules for `s3://b/team/` still apply, and `yolo check` / `yolo config why` report the suppression. |
| **Nested roots: user default covers narrower workspace root (e.g. user `s3://b/`, workspace `s3://b/team/`)** | Both roots stay active; S3 longest-prefix selection resolves `s3://b/team/*` to workspace-approved `s3://b/team/` (writes and timed approvals intact) and resolves sibling prefixes (`s3://b/other/*`) to user-derived `s3://b/` under [OQ-AR2](#OQ-AR2). |
| **Multiple EC2 fences across workspace and user layers** | Explicit `YOLO_AWS_FENCE` selects any effective fence (workspace-approved or user-derived). When `YOLO_AWS_FENCE` is unset and the workspace has exactly one workspace-approved `ec2://` root, that workspace fence remains the implicit selection so existing single-fence workspaces keep working. Otherwise (multiple workspace fences, or zero workspace fences with multiple user-derived fences), `YOLO_AWS_FENCE` is required ([`ec2.go`](../../internal/awsclassify/ec2.go#L131-L162)). |
| **CloudWatch `host-login` vs. namespace-fenced roots across layers** | `cwMatchRoot` ([`cloudwatch.go`](../../internal/awsclassify/cloudwatch.go#L166-L195)) uses generic root-origin metadata in `callbroker.CLIInput` to match workspace-approved `cloudwatch://` roots before user-derived defaults. When a workspace approves `cloudwatch://host-login` and the user adds `cloudwatch://AWS/Bedrock` (`allow.always = ["read"]`), Bedrock queries still resolve to `cloudwatch://host-login` (preserving workspace `requests.read = "ask"`, timed approvals, and context routes tied to `host-login`). Conversely, when a workspace approves `cloudwatch://AWS/Bedrock` and the user adds `cloudwatch://host-login`, Bedrock queries stay on `cloudwatch://AWS/Bedrock` while other namespaces fall through to user-derived `cloudwatch://host-login`. |
| **First activation with user-derived defaults only (zero workspace `[call_roots]`)** | Under [`SBP-D26`](../reference/scoped-broker-policy/README.md#SBP-D26), `compareScope` ([`scopeapproval.go`](../../internal/config/scopeapproval.go#L584-L618)) treats the declaration as active rather than skipping it: the workspace gate prompts once to approve the active pack declaration (disclosing host program and declaration hash, recording only `selectedDeclarationRecordKey(s)` in `.scope.json` and never user-derived roots) and refuses until approved. Subsequent launches and user default-root changes require no workspace prompt unless the pack declaration itself changes. |
| **Unselected pack in user config** | User `[scopes.<alias>]` for an unselected pack stays inert, emits no default root, and starts no daemon. |
| **Transient syntax error in user config** | Cold launch, `yolo check`, and `yolo approve` fail closed. Long-lived broker daemons keep their existing last-valid-config fallback with a loud note ([`sources-and-inspection.md`](../reference/scoped-broker-policy/sources-and-inspection.md#host-inspection-editing-and-resilience)). |
| **Concurrency and ordering** | Pure projection runs once per launch/check in deterministic alias + resource order. Once `/3` live snapshots are active, updates serialize under the source lock (`ReplacePolicyContext`). |
| **Existing workspaces and legacy JSONC** | Existing workspaces with `[call_roots]` or legacy JSONC `brokered.<source>.roots` require no config migration and keep their workspace root approvals, with two explicit effects: (1) adding `[call_broker.scope].root_patterns` to `packs/aws` updates its `CallBrokerDeclarationHash`, triggering one standard workspace gate re-confirmation for `aws`; (2) any non-suppressed user-derived default roots become additionally available in workspaces that select the pack (while nested workspace-covered defaults are suppressed and single workspace EC2 fences stay the implicit default). |

**Forbidden behavior:**
- Never promote `on_request`-only or `never`-only user scopes into default roots.
- Never silently widen or repair a non-root scope resource into a root (for example, `s3://`, `s3://bkt/team`, `ce://host-login/get-tags`, or `ec2://dev-fence/instance/i-123`).
- Never let a user-derived default root shadow a covering workspace-approved root (including S3 prefix roots and CloudWatch `host-login` vs. namespace-fenced roots) and break workspace ask rules, writes, context routes, or timed approvals.
- Never bypass [`SBP-D26`](../reference/scoped-broker-policy/README.md#SBP-D26) active pack-declaration approval when a broker activates solely from user-derived default roots.
- Never write user-derived default roots into workspace config files or workspace `.scope.json` root approval records.
- Never invoke pack classifiers or host `aws` during config load, `yolo check`, or `yolo config why`.
- Never admit a user-derived default root silently without surfacing it in launch disclosure and `yolo config why`.

---

## 4. What done looks like

An operator can verify the shipped behavior directly without reading internal tests:

1. **Zero workspace boilerplate for standing read scopes (with one-time declaration approval):** Configure `[scopes.team_bucket]` in user config with `source = "aws"`, `resource = "s3://demo-bucket/team/"`, and `allow.always = ["read"]`. In a workspace that selects `aws` and declares **no** `[call_roots]`, the first launch prompts once to approve the active `aws` pack declaration per [`SBP-D26`](../reference/scoped-broker-policy/README.md#SBP-D26) (recording only the declaration hash in `.scope.json`, never the user-derived root); once approved, launching a jail discloses `s3://demo-bucket/team/` as a user-derived default root, starts the AWS broker, and allows read calls under `s3://demo-bucket/team/`. Adding another valid user-derived default root later requires no workspace `[call_roots]` edit and no workspace gate prompt.
2. **`on_request` ceiling stays workspace-gated:** Configure `[scopes.audit_bucket]` in user config with `allow.on_request = ["read"]` (and no `always`). In that same workspace with no `[call_roots]`, `s3://audit-bucket/` is **not** admitted until the workspace declares `[call_roots] aws = ["s3://audit-bucket/"]` and passes `yolo config apply`.
3. **Non-root scopes rejected offline by pack `root_patterns`:** Configure user scopes with `s3://`, `s3://demo-bucket/team` (missing trailing `/`), and `ce://host-login/get-tags` with `allow.always = ["read"]`. None is promoted as a default root and none starts the broker on its own; `yolo check` explains each is policy-only under Option A (or config load refuses them if `default_root = true` is selected in [OQ-AR1](#OQ-AR1)).
4. **Nested workspace-approved S3 roots stay intact:** In a workspace with approved `[call_roots] aws = ["s3://demo-bucket/"]` and a user default scope for `s3://demo-bucket/team/`, calls under `s3://demo-bucket/team/` still resolve to workspace-approved `s3://demo-bucket/` — writes and existing timed approvals on `s3://demo-bucket/` continue working, and `yolo check` reports `s3://demo-bucket/team/` as covered by `s3://demo-bucket/`.
5. **Single-fence EC2 workspaces stay intact alongside user EC2 defaults:** In a workspace with one approved `ec2://prod-fence` root and a user default scope for `ec2://dev-fence`, unprefixed `aws ec2 describe-instances` continues targeting `ec2://prod-fence` without requiring `YOLO_AWS_FENCE`, while `YOLO_AWS_FENCE=dev-fence aws ec2 describe-instances` reaches the user-derived default fence.
6. **CloudWatch `host-login` stays intact alongside user namespace defaults:** In a workspace with approved `[call_roots] aws = ["cloudwatch://host-login"]` (and workspace `[scopes.cw.requests] read = "ask"`) plus a user default scope for `cloudwatch://AWS/Bedrock` (`allow.always = ["read"]`), Bedrock CloudWatch queries still resolve to `cloudwatch://host-login` and trigger the workspace's ask rule (keeping timed approvals and context routes bound to `host-login` intact). Conversely, when a workspace approves `cloudwatch://AWS/Bedrock` and the user adds `cloudwatch://host-login`, Bedrock queries stay on `cloudwatch://AWS/Bedrock` while other namespaces fall through to user-derived `cloudwatch://host-login`.
7. **Inspection tells the truth:** `yolo config why call_roots.aws`, `yolo check`, and `yolo access` each distinguish active user-derived default roots, suppressed user defaults, and workspace-approved `[call_roots]`.
8. **Write boundary matches [OQ-AR2](#OQ-AR2):** If Option A is ruled, a write call against an un-covered user-derived default root without a matching workspace `[call_roots]` entry is refused naming `yolo config add call_roots.aws ...`.

---

## 5. Open questions

1. 💬 **OQ-AR1: Should user-scope `[scopes.<alias>]` entries with `allow.always` read grants supply default broker roots (relaxing [RC-D73](../reference/config/rulings.md#RC-D73)), and should that be automatic or opt-in?**

   An operator configures `[scopes.team_bucket]` in user config with `source = "aws"`, `resource = "s3://demo-bucket/team/"`, and `allow.always = ["read"]`, then launches a workspace that selects `aws`. Today the broker stays inactive until every workspace repeats `[call_roots] aws = ["s3://demo-bucket/team/"]` and approves it, because [RC-D73](../reference/config/rulings.md#RC-D73) forbids user-authored roots. Relaxing that rule saves boilerplate, but activates the broker from user config alone.

   - **A — Automatic for valid `allow.always` read scopes.** Any user scope with `allow.always` read whose resource matches `[call_broker.scope].root_patterns` becomes a default root; `on_request` scopes still require workspace `[call_roots]` and non-root scopes stay policy-only.
   - **B — Explicit `default_root = true` on the user scope.** Same relaxation of [RC-D73](../reference/config/rulings.md#RC-D73), but only marked scopes become default roots; marking a non-root resource is a config-load error.
   - **C — Keep [RC-D73](../reference/config/rulings.md#RC-D73) strict.** Every workspace continues declaring and approving `[call_roots]`.

   <!-- vantage: question id=OQ-AR1 leaning="A (Automatic for valid allow.always read scopes) — removes per-workspace boilerplate directly while keeping on_request scopes workspace-gated and non-root scopes unpromoted." -->

   _Leaning:_ A (Automatic for valid `allow.always` read scopes) — removes per-workspace boilerplate directly while keeping `on_request` scopes workspace-gated and non-root scopes unpromoted.

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 **OQ-AR2: Should a user-derived default root admit reads only, or act as an ordinary admission root for writes too?**

   An operator has a broad user write ceiling `[allow.aws] on_request = ["all.put_objects"]` and adds a user read scope `[scopes.logs]` with `resource = "s3://logs-bucket/"` and `allow.always = ["read"]`. In a workspace with no `[call_roots]`, the agent attempts `aws s3 cp` to write an object into `s3://logs-bucket/`. Because scope policy inherits source-scope write rules unless `never` blocks them, promoting `s3://logs-bucket/` as an ordinary root would also admit write-approval prompts (or silent writes under `always`) in every workspace.

   **Nested-root interaction:** Because S3 selects the longest covering root for both reads and writes ([`classifier.go`](../../internal/awsclassify/classifier.go#L382-L395)), a naive union where a workspace approves `s3://b/` and the user adds a narrower default root `s3://b/team/` would resolve calls under `team/` to `s3://b/team/` — refusing writes there under Option A despite the workspace's approval, and changing the terminal resource chain (invalidating timed approvals bound to `s3://b/`) under either option ([`authority.md`](../reference/aws-operation-broker/authority.md#coverage)). [`AR-D4`](#AR-D4) mitigates this by suppressing user-derived default roots that are already covered by a workspace-approved root, so Option A's read-only restriction applies only to prefixes admitted *solely* by a user-derived default root (including sibling prefixes when a user default `s3://b/` is broader than a workspace root `s3://b/team/`).

   - **A — Read-only admission.** User-derived default roots admit read operations only (on resources not already covered by a workspace-approved root); any write still requires an explicit workspace-approved `[call_roots]` entry.
   - **B — Ordinary admission root.** User-derived default roots admit both reads and writes, with existing ceiling/ask policy governing writes (still suppressing workspace-covered nested defaults per [`AR-D4`](#AR-D4) so timed approvals on broader workspace roots stay valid).

   <!-- vantage: question id=OQ-AR2 leaning="A (Read-only admission) — matches standing read intent, prevents a broad write ceiling from making every read-default bucket writable across all workspaces, and avoids breaking workspace writes thanks to AR-D4 nested-root suppression." -->

   _Leaning:_ A (Read-only admission) — matches standing read intent, prevents a broad write ceiling from making every read-default bucket writable across all workspaces, and avoids breaking workspace writes thanks to AR-D4 nested-root suppression.

   **Answer:**
   > _(empty — fill in when decided)_

---

## 6. Decision ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="AR-D1"></a>AR-D1 | *Designer's decision (reversible by the owner).* Implement default-root derivation generically for any `[call_broker]` pack in `scope.roots = "declared"` mode rather than hardcoding `source == "aws"` in core; remote-derived sources stay unaffected. | 2026-12-24 | [§2](#2-proposed-shape-and-boundaries) | No |
| <a id="AR-D2"></a>AR-D2 | *Designer's decision (reversible by the owner).* Add optional `[call_broker.scope].root_patterns` (`[]string`, `json:",omitempty"`) anchored RE2 patterns to pack manifests so core validates default-root candidates offline without running classifiers or hardcoding AWS rules; adding `root_patterns` to `packs/aws` intentionally updates its `CallBrokerDeclarationHash`, pinned by classifier parity tests in `internal/awsclassify/scopeparity_test.go`; never silently widen or repair non-root resources. | 2026-12-24 | [§2](#2-proposed-shape-and-boundaries) | No |
| <a id="AR-D3"></a>AR-D3 | *Designer's decision (reversible by the owner).* Both broad `allow.always = ["read"]` and explicit read-cell tokens (`allow.always = ["read.<cell>"]`) qualify when not overridden by a covering `never` at that scope; `on_request`-only and `never`-only scopes never produce default roots. | 2026-12-24 | [§2](#2-proposed-shape-and-boundaries) | No |
| <a id="AR-D4"></a>AR-D4 | *Designer's decision (reversible by the owner).* Effective launch roots are the composed union of workspace-approved `[call_roots]` and user-derived default roots: exact duplicates keep workspace-approved provenance; user defaults covered by a workspace-approved prefix ancestor are suppressed from the classifier root list (preserving S3 writes and timed approvals while keeping policy scopes intact); generic root-origin metadata in `callbroker.CLIInput` lets pack classifiers preserve workspace precedence without AWS branches in core — `parseEC2FenceRoot` keeps a single workspace-approved `ec2://` root as the implicit fence when `YOLO_AWS_FENCE` is unset and `cwMatchRoot` matches workspace-approved `cloudwatch://` roots (including `cloudwatch://host-login`) before user-derived defaults; [`SBP-D26`](../reference/scoped-broker-policy/README.md#SBP-D26) active pack-declaration approval remains required on first activation and declaration-hash changes (recording only `selectedDeclarationRecordKey(s)` in `.scope.json`, never user-derived roots); workspaces narrow via a full workspace `[scopes.<alias>]` block repeating `source` and `resource` with `[scopes.<alias>.requests] read = false`. | 2026-12-24 | [§2](#2-proposed-shape-and-boundaries) | No |
| <a id="AR-D5"></a>AR-D5 | *Designer's decision (reversible by the owner).* `internal/loopholedecl` compiles `[call_broker.scope].root_patterns`; pure projection in `internal/config` computes tagged `DefaultCallRoots` and `compareScope` (`scopeapproval.go`) gates active declarations without recording user-derived roots in `.scope.json` root records; `internal/cli/run` is the sole writer of launch inputs and scope files carrying generic root-origin metadata; `internal/callbroker` forwards root-origin metadata in `CLIInput` to pack classifiers. | 2026-12-24 | [§2](#2-proposed-shape-and-boundaries) | No |
| <a id="AR-D6"></a>AR-D6 | *Designer's decision (reversible by the owner).* Launch disclosure, `yolo check`, `yolo config why`, and `yolo access` explicitly distinguish active user-derived default roots, workspace-covered suppressed defaults, and workspace-approved `[call_roots]` (naming the declaring user `[scopes.<alias>]`). | 2026-12-24 | [§2](#2-proposed-shape-and-boundaries) | No |

---

## 7. Queue hand-off

### Route user-wide AWS default-root rulings into build items

When an operator grants standing read access to a shared AWS resource in their user config, every workspace that selects the AWS pack currently still has to repeat that resource in its own workspace root list and pass the workspace approval gate before the broker will start. Removing that boilerplate requires revisiting the standing workspace-only root ruling and deciding whether user-derived default roots admit reads only or also admit writes under existing policy. Once the owner rules on those two open questions, a follow-up design pass must compact the rulings into this document, update the affected authority reference if needed, and cut a companion implementation plan with concrete build items.

**Outcomes:**
- Compact the owner's rulings on user-derived default roots and read-only versus ordinary admission into the settled design and decision ledger.
- Author a companion implementation plan with ordered build items covering manifest root-pattern validation, pure root projection, active-declaration gating, workspace-root precedence across S3, EC2, and CloudWatch, broker admission enforcement, launch disclosure, and host inspection.
- Route the settled design and companion plan from the roadmap and verify all documentation checks pass.

**Agent Details:**
- **Ref:** [`user-wide-aws-scope-roots.md`](user-wide-aws-scope-roots.md) ([OQ-AR1](#OQ-AR1), [OQ-AR2](#OQ-AR2), [`AR-D1`](#AR-D1)–[`AR-D6`](#AR-D6)), [`authority.md`](../reference/aws-operation-broker/authority.md), [`rulings.md`](../reference/config/rulings.md#RC-D73), and [`item-idea-1e24d80ea5.txt`](../intake/item-idea-1e24d80ea5.txt).
- **Where:** `docs/design/user-wide-aws-scope-roots.md`, `docs/design/user-wide-aws-scope-roots-plan.md`, `docs/plans/roadmap.md`.
- **Verify:** `uvx vantage-check check --strict docs/design/user-wide-aws-scope-roots.md docs/design/user-wide-aws-scope-roots-plan.md docs/plans/roadmap.md && uvx vantage-check index`

<!-- tillr: item id="item-design-user-wide-aws-scope-roots" seat="design" paths="docs/design/user-wide-aws-scope-roots.md,docs/design/user-wide-aws-scope-roots-plan.md,docs/plans/roadmap.md" from="item-idea-1e24d80ea5" prose="2" -->

- **c1:** Compact the owner's rulings on [OQ-AR1](#OQ-AR1) and [OQ-AR2](#OQ-AR2) into the normative body and [Decision ledger](#6-decision-ledger) of [`user-wide-aws-scope-roots.md`](user-wide-aws-scope-roots.md), remove the answered question scaffolds, and set frontmatter `status: accepted` and `stage: DECIDED`.
- **c2:** If [OQ-AR1](#OQ-AR1) relaxes [RC-D73](../reference/config/rulings.md#RC-D73), author a companion implementation plan beside this design (`docs/design/user-wide-aws-scope-roots-plan.md`) with ordered build items covering `[call_broker.scope].root_patterns` decoding and `packs/aws` parity/hash updates (`internal/loopholedecl`, `packs/aws`, `internal/awsclassify`), pure default-root projection and `SBP-D26` active-declaration gating (`internal/config`), nested-root suppression and launch-input/scope-file wiring (`internal/cli/run`), admission, generic `CLIInput` root-origin forwarding, single-fence EC2 precedence, and CloudWatch workspace-root preference (`internal/callbroker`, `internal/awsclassify`), disclosure/inspection (`yolo check`, `yolo config why`, `yolo access`), and reference-doc updates; if Option C is ruled, record the refusal and close without build items.
- **c3:** Update [`roadmap.md`](../plans/roadmap.md) to reflect the settled design and companion plan, and verify `uvx vantage-check check --strict` and `uvx vantage-check index` pass with zero errors and zero unanswered questions on this design.
