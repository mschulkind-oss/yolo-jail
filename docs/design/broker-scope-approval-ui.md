---
title: "Replace string-stitched broker-scope prompts with a structured, human-first change summary"
date: 2026-12-26
status: accepted
stage: DECIDED
next: "Build Tasks bsp1 through bsp4 in docs/design/broker-scope-approval-ui-plan.md"
tags: [design, cli, approval, broker-scope, ux, tcb, v0.25]
summary: "Replaces the string-stitched scopeBlock/grantBlock formatter with a pure ScopeChangeSet model and unified human-first renderer across interactive launch, non-interactive refusal, --accept-config-changes, yolo check, and yolo config apply, while preserving AR-D4, approval triggers, and fail-closed approval records."
vantage:
  status-chip: true
---

# Replace string-stitched broker-scope prompts with a structured, human-first change summary

**Status:** 2026-12-27. All rulings recorded (2026-12-27) and companion implementation plan authored. Nothing built yet. Evidence verified at `757f61fd7`.

> **In short.** The broker-scope approval prompt breaks on routine transitions because `compareScope` stitches raw prose fragments, internal grant tokens, and unconditional three-counter strings directly while computing authority; separating a pure `ScopeChangeSet` diff model from a single human-first renderer fixes empty provenance, zero-delta noise, and presentation drift without changing approval semantics, canonical `.scope.json` records, or [`AR-D4`](../reference/scoped-broker-policy/README.md#AR-D4).

**Why it matters.** A human answering `[y/N]` at launch currently meets broken headers (`read from :`), noisy zero counters (`0 added, 0 removed, 0 now read from a different place`), and raw internal keys that obscure which broker is asking, what access is changing, where each grant came from, and what pressing `y` writes.

**The shape.** A pure `ScopeChangeSet` builder in `internal/config` feeding one shared human-first layout formatter across every broker-scope approval and inspection surface, with terminal wrapping and color applied in `internal/cli/run`.

**Cost.** Replaces legacy `ScopeBlock`/`ScopeCounts` string fixtures across existing unit tests and retires the interleaved flat-table layout in favor of grouped per-broker cards; `.scope.json`, `.scope-sources.json`, and approval triggers stay identical so existing workspaces do not re-prompt.

**Start at [§2](#2-structured-change-model-and-human-first-presentation)** — the pure change model and human-first layout.

**Needs your ruling:** None.

**Reads with:** [`broker-scope-approval-ui-plan.md`](broker-scope-approval-ui-plan.md) (tree-verified implementation plan, file map, TCB audit notes, and tasks `bsp1`–`bsp4`), [`config-approval-presentation.md`](../reference/config-approval-presentation.md) (the sibling workspace-config presentation architecture and [`OQ-CAP1`](../reference/config-approval-presentation.md#why-its-this-way)), [`scoped-broker-policy/README.md`](../reference/scoped-broker-policy/README.md) (settled [`AR-D4`](../reference/scoped-broker-policy/README.md#AR-D4) default-root exemption and [`AR-D6`](../reference/scoped-broker-policy/README.md#AR-D6) disclosure), [`config-safety.md`](../reference/config-safety.md) (gate placement and frozen approval identity), and [`item-idea-fb7111a79d.txt`](../intake/item-idea-fb7111a79d.txt) (verbatim saved idea).

---

## 1. Why the current scope prompt breaks down

In [`item-idea-fb7111a79d.txt`](../intake/item-idea-fb7111a79d.txt), the owner reported on 2026-12-26 that the current broker-scope approval prompt UI is too broken for small patches and does not list changes in a human-understandable way. Direct inspection at `6e542bb20` traces every observed defect to one structural cause: `compareScope` ([`scopeapproval.go`](../../internal/config/scopeapproval.go#L609-L765)) computes authority records, diffs state, and concatenates raw display strings in a single pass, with no structured counterpart to `ApprovalChangeSet` ([`approvaldiff.go`](../../internal/config/approvaldiff.go#L13-L93)).

| Observed failure | Root cause in the tree | Evidence |
| :--- | :--- | :--- |
| **Broken empty provenance (`read from :`)** | `scopeBlock` unconditionally prints `s.Label + " " + what + ", read from " + from + ":"`. For a declared-root call broker (`ScopeKind != ""`, `RemoteHost == ""`) whose workspace entry files are empty (for example, when removing the last `[call_roots]` entry or on a grant-only transition), `from` is `""`. | [`scopeapproval.go`](../../internal/config/scopeapproval.go#L776-L801) |
| **Zero-delta noise (`0 added, 0 removed, 0 now read from a different place`)** | `scopeBlock` always formats all three counters even when all three are zero. When only grants or first-read `policyWriteLines` changed, `compareScope` keeps that all-zero string and appends `; grants: 1 added, 0 removed`. | [`scopeapproval.go`](../../internal/config/scopeapproval.go#L685-L697), [`scopeapproval.go`](../../internal/config/scopeapproval.go#L898-L900) |
| **Raw internal keys and tokens mixed into human lines** | `grantBlock` prints canonical `brokerscope.Grant.String()` tokens (`+ grant create-branch github.com/o/r`) flat below repo rows. Native broker disclosures (`nativeDeclarationScope`) and non-shipped call-broker diffs dump raw `key=value` lines (`unqualified_requests=`, `read_max_for=`, `front=`, `program=`, `executor=`). | [`scopeapproval.go`](../../internal/config/scopeapproval.go#L715-L740), [`scopeapproval.go`](../../internal/config/scopeapproval.go#L955-L969), [`scopedbrokergate.go`](../../internal/config/scopedbrokergate.go#L42-L69) |
| **Wrong nouns on non-repository brokers** | `ChangedParts` always calls scope `"repository scope"` regardless of `NonRepoScope`, and `yolo check` hardcodes `"Repository scope"` headings. | [`snapshot.go`](../../internal/config/snapshot.go#L406-L430), [`brokeredscope.go`](../../internal/cli/check/brokeredscope.go#L36-L49), [`check.go`](../../internal/cli/check/check.go#L979-L985) |
| **Missing persistence clarity and poor scannability** | Multi-broker changes concatenate into one flat `[]string` without card boundaries, width-aware terminal wrapping, or any statement of what answering `y` records in workspace approval state. | [`preflight.go`](../../internal/cli/run/preflight.go#L758-L783), [`preflight.go`](../../internal/cli/run/preflight.go#L922-L977) |
| **Presentation drift across broker-scope surfaces** | `ScopeChanges` omits `brokeredSkippedGateLines` from its formatted output, and legacy `ChangePrompter.Prompt` drops `ScopeCounts` when concatenating scope lines before the config diff. | [`scopeapproval.go`](../../internal/config/scopeapproval.go#L986-L1017), [`snapshot.go`](../../internal/config/snapshot.go#L762-L769) |

**TCB boundary expansion ([`OQ-BSP3`](#OQ-BSP3)):** Section `# 7 approval` of [`.github/CODEOWNERS`](../../.github/CODEOWNERS#L31-L42) currently lists [`snapshot.go`](../../internal/config/snapshot.go), [`gateread.go`](../../internal/config/gateread.go), and [`approvalpresentation.go`](../../internal/cli/run/approvalpresentation.go) (with [`preflight.go`](../../internal/cli/run/preflight.go) under `# 6 workspacepacks`), omitting [`scopeapproval.go`](../../internal/config/scopeapproval.go) and [`scopedbrokergate.go`](../../internal/config/scopedbrokergate.go). Under [`OQ-BSP3`](#OQ-BSP3), this work adds [`scopeapproval.go`](../../internal/config/scopeapproval.go), `scopechangeset.go`, [`scopedbrokergate.go`](../../internal/config/scopedbrokergate.go), and `scopepresentation.go` to `# 7 approval` so future edits require a `TCB-Audit:` trailer checked by `go run ./tools/ci tcb-audit`.

---

## 2. Structured change model and human-first presentation

### 2.1 Pure vs. effectful split and one-writer rules (`BSP-D1`)

The redesign mirrors the architecture established for workspace config approval in [`config-approval-presentation.md`](../reference/config-approval-presentation.md), separating authority comparison, presentation layout, terminal rendering, and disk writes into strict layers:

| Layer | Component | Responsibility | One-writer / purity rule |
| :--- | :--- | :--- | :--- |
| **Pure authority & diff** | `compareScope` in [`scopeapproval.go`](../../internal/config/scopeapproval.go) | Computes the persisted record transition (`next`, `nextSources`, `approved`, `approvedDefaultRoots`, `inactiveDeclarations`, `changed`) and builds a pure typed **`ScopeChangeSet`** *(coined here)* describing every changed broker without formatting display prose. | Pure function; zero I/O, zero mutations of caller inputs. Canonical `.scope.json` and `.scope-sources.json` serialization and approval predicates stay byte-identical. |
| **Pure layout formatter** | `FormatScopeChangeSet` in `internal/config` | Projects a `ScopeChangeSet` into ordered, semantically tagged display lines (`heading`, `subheading`, `added`, `changed`, `removed`, `context`, `note`, `footer`, `blank`) and non-zero summary count lines (`FormatScopeSummaryCounts`), escaping every untrusted string through `termsafe.Visible`. | Pure function; shared by interactive launch, non-interactive refusal, `--accept-config-changes`, `yolo check`, and `yolo config apply`. Never emits empty provenance or zero-delta counters. |
| **Effectful terminal shell** | `internal/cli/run` (new `scopepresentation.go` + [`preflight.go`](../../internal/cli/run/preflight.go)) | Applies CLI color markup ([`cli-color.md`](../reference/cli-color.md) / `NO_COLOR`), `richtext.Escape`, and `wrapApprovalLine` at `approvalPresentationWidth` (minimum 40 columns on TTY; unwrapped on non-TTY). | Read-only display shell; never alters approval decisions or writes records. |
| **Persistence shell** | `recordApproval` / `writeScopeRecords` in [`scopeapproval.go`](../../internal/config/scopeapproval.go#L1022-L1109) | Sole writer of `.scope.json` and `.scope-sources.json` (plus config snapshot and grant records). Writes only on interactive `y` or explicit `--accept-config-changes`; writes nothing on `N`, non-interactive refusal, or [`AR-D4`](../reference/scoped-broker-policy/README.md#AR-D4) defaults-only activation. | One writer for all approval record files; crash ordering (`.scope-sources.json` before `.scope.json`) unchanged. |

### 2.2 The `ScopeChangeSet` data model (`BSP-D2`)

`ChangeReport` ([`snapshot.go`](../../internal/config/snapshot.go#L345-L395)) and `ChangedNonInteractiveError` ([`snapshot.go`](../../internal/config/snapshot.go#L115-L178)) carry `*ScopeChangeSet` alongside compatibility projections (or direct formatted lines derived solely from `ScopeChangeSet`). Each changed broker in `ScopeChangeSet.Brokers` holds:

- **Broker identity:** `Source` (e.g. `github`, `aws`), `Label` (e.g. `github-broker`, `aws-broker`), `Pack`, `Shipped` flag, and `ResourceKind` (`repositories` when `ScopeKind == ""`, otherwise `resources`).
- **State transition flags:** `FirstApproval` (`!had` and current scope is non-empty), `ClearsRecord` (`had` and the approved broker now has zero workspace resources and zero grants), and `HasActiveUserDefaults` (`len(s.Defaults) > 0`, informational only for the persistence footer — never a diff item).
- **Resource/repository deltas:** Disjoint slices `Added`, `Moved`, `Removed`, and `Unchanged`. Every entry carries:
  - `Target` (exact repository name, remote URL, or call-broker root),
  - `Origins` (typed list of `OriginGitRemote{Name, GitConfig}`, `OriginWorkspaceFile{File, Key}`, or `OriginUserConfig{File, Key}`),
  - `PreviousOrigins` (populated on `Moved` and on `Removed` from `.scope-sources.json` when present; nil triggers `"previously approved"` on removal or `"sources not recorded before"` on move),
  - `WildcardNote` (from `brokerscope.WildcardNote`, e.g. `every repository on github.com`), and
  - `CoveredByGrants` (standing wildcard grants covering a newly added remote per [`GB-D25`](../reference/git-broker.md#L542)).
- **Grant deltas:** Disjoint slices `AddedGrants`, `RemovedGrants`, and `UnchangedGrants`. Every entry carries:
  - `Canonical` (`brokerscope.Grant.String()`),
  - `Summary` (plain-English description of the access, e.g. `create branches on github.com/acme/app`, `trigger workflow deploy.yml on github.com/acme/infra`, `push branch main on github.com/acme/infra`, `read any approved repository`),
  - `Notes` (wildcard reach from `brokerscope.GrantNote` plus any cell `GrantNotes`), and
  - `Origin` (typed workspace `File` + `Key`, or user config `File` + `Key` + `EveryWorkspace: true`).
- **Held-write policy upgrades:** `PolicyUpgradeWrites []string` (when `FirstRead && len(s.policyWriteLines) > 0`), formatted as structured `Added` items instead of leaving resource counters at zero.
- **Declaration change:** Typed `DeclarationChange` distinguishing:
  - `None` (unchanged or exempt under `selectedDeclarationChanged`),
  - `ShippedCallBroker` (plain-English summary from `CallBrokerDeclaration` + `yolo pack footprint <pack>`),
  - `ShippedNativeBroker` (plain-English translation of native broker settings such as `unqualified_requests` and `read_max_for`, rather than raw `key=value` dumps), and
  - `CustomBroker` (structured labeled diff of every security-relevant field — `Host program` + `sha256`, `HTTP target`, `Credential paths`, `Host env vars`, `Resources`, `Cells`, `Classifier` — stripping internal `declaration_sha256=` lines while preserving 100% TCB disclosure).
- **Read diagnostics:** `ReadProblem` (git config read failure) and `Excluded` (skipped remotes).
- **Skipped requests:** `SkippedRequests` (from `brokeredSkippedGateLines`), carried in `ScopeChangeSet` so `ScopeChanges` and launch prompts render the same skipped-request notes.

### 2.3 Human-first layout answering the four approval questions (`BSP-D3`)

Every rendered prompt answers the four questions named in [`item-idea-fb7111a79d.txt`](../intake/item-idea-fb7111a79d.txt) in strict visual order:

1. **Which broker/service is asking:** Each changed broker starts its own visually separated card with a bold header naming the broker, pack (when known), and resource class — never a `read from <list>:` clause that can collapse to `read from :`:
   - `github-broker (pack: github — repositories)`
   - `aws-broker (pack: aws — resources)`
2. **What exact access is being added, changed, or removed:** Inside each broker card, only non-empty delta sections appear, in fixed order: `Added:`, `Changed:`, `Removed:`, `Broker policy:`, and `Notes:`. Each item carries an unambiguous text prefix (`+`, `~`, `-`) so meaning survives `NO_COLOR` and non-TTY logs.
   - **Unchanged items ([`OQ-BSP1`](#OQ-BSP1)):** Changes appear first; when unchanged already-approved repositories, resources, or grants exist, one compact dim summary line follows (for example, ``Unchanged: 6 repositories, 4 grants already approved (run `yolo check` to inspect).``).
   - **Single human-first block ([`OQ-BSP2`](#OQ-BSP2)):** Each broker renders one unified plain-English block carrying exact resource names, branch/workflow names, and `file: key` origins inline, with no duplicate `Exact` section; raw records remain inspectable via `yolo check` and `yolo pack footprint`.
3. **Where each grant or resource came from:** Provenance is rendered directly on each item using three consistent phrasings:
   - Git remote: `from git remote "origin" (.git/config)` (or the actual `Read.GitConfig` path when outside `.git/config`),
   - Workspace config: `from workspace yolo-jail.toml ([repos.infra])` or `from workspace yolo-jail.toml (requests.github.runs)`,
   - User config: `from user config ~/.config/yolo-jail/config.toml (allow.github.always, every workspace)`.
   - On `Removed` items, prior provenance is pulled from `.scope-sources.json` (`was from workspace yolo-jail.toml`), falling back to `was previously approved` when absent — never an empty label.
   - On `Changed` (source-moved) items, both `now:` and `was:` lines are shown cleanly on indented sub-lines so long paths never crush columns.
4. **What approving writes into workspace state:** One explicit persistence footer sits beneath the broker cards (and above the summary counts and `[y/N]` question):
   - Interactive prompt / refusal: `Approving records this workspace's broker scope in host state (.scope.json, .scope-sources.json). Declining writes nothing.`
   - When every changed broker is clearing its last saved entry (`ClearsRecord`): `Approving clears this workspace's saved broker scope from host state (.scope.json, .scope-sources.json). Declining writes nothing.`
   - When any prompted broker also carries active [`AR-D4`](../reference/scoped-broker-policy/README.md#AR-D4) user-wide read-only default roots: appends `User-wide read-only defaults come from your user config and are not written to workspace state.`
   - Unattended `--accept-config-changes` (`ReportAccepted`): past/recording phrasing (`Recording this workspace's broker scope in host state (.scope.json, .scope-sources.json).`), emitted before `recordAll`.

**Illustrative prompt specimens:**

Initial grant (multi-source repository broker):

```text
github-broker (pack: github — repositories)
  First approval for this workspace (nothing was approved before).

  Added:
    + github.com/acme/app  (read)
        from git remote "origin" (.git/config)
    + github.com/acme/infra  (read)
        from workspace yolo-jail.toml ([repos.infra])
    + trigger workflow deploy.yml on github.com/acme/infra
        from workspace yolo-jail.toml (repos.infra.requests.github.runs)
    + read any approved repository
        from user config ~/.config/yolo-jail/config.toml (allow.github.always, every workspace)

Approving records this workspace's broker scope in host state (.scope.json, .scope-sources.json). Declining writes nothing.

github-broker: 2 repositories added, 2 grants added
Accept these repository scope changes? [y/N]
```

Narrowing (removing the last workspace `[call_roots]` entry on `aws-broker` — formerly emitted `read from :` and `0 added, 1 removed, 0 now read from a different place`):

```text
aws-broker (pack: aws — resources)

  Removed:
    - s3://demo-bucket/team/
        was from workspace yolo-jail.toml (call_roots.aws)

Approving clears this workspace's saved broker scope from host state (.scope.json, .scope-sources.json). Declining writes nothing.

aws-broker: 1 resource removed
Accept these broker scope changes? [y/N]
```

Grant-only widening (formerly emitted `github-broker: 0 added, 0 removed, 0 now read from a different place; grants: 1 added, 0 removed`):

```text
github-broker (pack: github — repositories)

  Added:
    + create branches on github.com/acme/app
        from workspace yolo-jail.toml (requests.github.create_branch)

  Unchanged: 2 repositories, 1 grant already approved (run `yolo check` to inspect).

Approving records this workspace's broker scope in host state (.scope.json, .scope-sources.json). Declining writes nothing.

github-broker: 1 grant added
Accept these repository scope changes? [y/N]
```

### 2.4 Non-zero summary counts and unified headings (`BSP-D4`)

Per [`WW-D20`](../reference/workspace-widening.md#L370), per-broker summary count lines remain directly above the `[y/N]` question (and in non-interactive refusals) so a long workspace config diff cannot push the size of the scope change off-screen. Every summary line is built strictly from **non-zero** clauses joined with `, `:

- Resource/repository clauses (singular/plural aware, matching `ResourceKind`): `N repository added` / `N repositories added`, `N resource removed` / `N resources removed`, `N repository source changed` / `N resource sources changed`.
- Grant clauses: `N grant added` / `N grants added`, `N grant removed` / `N grants removed`.
- Policy/declaration clauses: `N write upgrade added` (when `PolicyUpgradeWrites` is non-empty), `broker policy changed` (when `DeclarationChange != None`).
- **Hard invariant:** A clause with count `0` is **never** constructed or emitted. A changed broker always has at least one non-zero clause; an unchanged broker emits no count line.

**Headings across all callers:** `ScopeNoun(nonRepo)` and `ChangedParts(configChanged, scopeChanged, grantsChanged, nonRepo)` both respect `NonRepoScope`, where `NonRepoScope` is `true` whenever **any** changed broker is a non-repository (call/resource) broker (so pure repository changes say `"repository scope"`, while call-broker or mixed repo+call-broker changes say `"broker scope"`). [`brokeredscope.go`](../../internal/cli/check/brokeredscope.go#L36-L49) and [`check.go`](../../internal/cli/check/check.go#L979-L985) use the same noun helper instead of hardcoding `"Repository scope"`.

### 2.5 Surface parity across broker-scope callers (`BSP-D4`)

| Surface | Path | Required presentation behavior |
| :--- | :--- | :--- |
| **Interactive launch, attach, `yolo config apply`** | `PromptReport` in [`preflight.go`](../../internal/cli/run/preflight.go#L922-L977) | Renders `ScopeChangeSet` with TTY width wrapping (`>= 40` cols), CLI colors, persistence footer, and non-zero summary counts directly above `[y/N]`. |
| **Non-interactive refusal** | `printChangeRefusal` ([`preflight.go`](../../internal/cli/run/preflight.go#L713-L731)) & `ChangedNonInteractiveError.Error()` ([`snapshot.go`](../../internal/config/snapshot.go#L289-L319)) | Same broker cards, persistence note, non-zero summary counts, and unchanged actionable refusal advice; writes nothing. |
| **Unattended `--accept-config-changes`** | `ReportAccepted` ([`preflight.go`](../../internal/cli/run/preflight.go#L985-L1019)) | Emits the same structured broker-scope cards, recording footer, and non-zero counts **before** `recordAll` whenever broker scope changes are reported. |
| **`yolo check --accept-config-changes`** | `ScopeChanges` ([`scopeapproval.go`](../../internal/config/scopeapproval.go#L986-L1017)) & `printRecordedGateChanges` ([`brokeredscope.go`](../../internal/cli/check/brokeredscope.go#L36-L49)) | Uses the same `ScopeChangeSet` formatter (including skipped broker requests) and `ScopeNoun(rep.NonRepoScope)` heading, without changing when `ScopeChanges` invokes `policyApprovalCheck`. |
| **Legacy `ChangePrompter.Prompt` fallback** | [`snapshot.go`](../../internal/config/snapshot.go#L762-L769) | Includes both the formatted scope lines and the non-zero summary counts before the raw config diff. |

**Deliberately out of scope (approval behavior kept unchanged):**
- **When `yolo check` runs `policyApprovalCheck`:** [`ScopeChanges`](../../internal/config/scopeapproval.go#L986-L1006) currently calls `policyApprovalCheck(scope)` only when `sc.changed` is true, not on loophole-grant-only changes. Changing when `policyApprovalCheck` runs alters approval behavior rather than prompt presentation; because [`item-idea-fb7111a79d.txt`](../intake/item-idea-fb7111a79d.txt) specifies a presentation redesign that preserves approval semantics, this trigger is deliberately left unchanged.
- **Unattended `AcceptedReporter` reporting for isolated auth/MCP grants:** The guard in [`snapshot.go`](../../internal/config/snapshot.go#L750-L752) checks `grants.out.changed` rather than combined `report.GrantsChanged` (which also includes `authGrants.changed` and `mcpGrants.changed`). Auth and MCP service grants are outside broker-scope reporting; modifying that guard extends beyond broker-scope presentation and is deliberately excluded here so any fix is tracked separately.

---

## 3. Edge cases, failure modes, and forbidden behavior

| Case | Required behavior |
| :--- | :--- |
| **Zero changed brokers** | `ScopeChangeSet` is empty; no broker card, no persistence footer, and no count line are rendered. |
| **[`AR-D4`](../reference/scoped-broker-policy/README.md#AR-D4) defaults-only activation (`[scopes.<alias>]` with `allow.always = ["read"]`, zero workspace `[call_roots]`, no prior `.scope.json` entry)** | `compareScope` produces zero `BrokerScopeChange` entries, sets `changed = false`, hands over `approvedDefaultRoots`, raises **no** prompt, and writes **nothing** into `.scope.json` or `.scope-sources.json` (preserving commit `12d79de66` verbatim). |
| **Dormant source ([`BB-D110`](boundary-broker.md#L2557))** | Stays completely out of `ScopeChangeSet` and writes nothing; first read grant compares against empty history (`FirstApproval = true`). |
| **Workspace adds `[call_roots]` on a broker that also has [`AR-D4`](../reference/scoped-broker-policy/README.md#AR-D4) user defaults** | Prompts strictly for the workspace-declared `[call_roots]` (and declaration if changed). User defaults stay out of the diff and `.scope.json`, and the persistence footer notes that user-wide read-only defaults stay in user config. |
| **All workspace entries removed (`len(cur) == 0`, `had == true`)** | Renders `Removed:` items with prior provenance from `.scope-sources.json` (or `was previously approved`), never emits `read from :`, and prints `N removed` summary count; approving deletes the broker's keys from `.scope.json` and `.scope-sources.json`. |
| **Missing or undecodable `.scope.json` / `.scope-sources.json`** | Fails closed identically to today: corrupt `.scope.json` treats prior state as empty (`FirstApproval = true`, all current entries under `Added:`); missing `.scope-sources.json` marks non-remote entries under `Changed:` with `was: sources not recorded before`. |
| **Git config read failure (`Read.Problem`) or excluded remotes (`Read.Excluded`)** | Rendered under `Notes:` inside that broker's card; empty read still fails closed as today. |
| **Hostile / untrusted strings (ANSI escapes, control chars, `[red]` markup in filenames, remote names, repo/resource strings, pack names)** | Escaped once via `termsafe.Visible` in the pure formatter and once via `richtext.Escape` before CLI color wrapping. |
| **Wildcard repositories and wildcard ref/workflow grants ([`GB-D25`](../reference/git-broker.md#L542))** | Always show plain-English reach notes (`every repository on github.com`, `matches every branch/tag; applies to future approved remotes`, and `now covered by standing grant ...` on newly added remotes). |
| **Multi-broker changes (`github-broker` + `git-broker` + `aws-broker`)** | Rendered as distinct cards separated by a blank line in deterministic `ScopeCheck.Sources` order, each with its own non-zero summary count line above `[y/N]`. |
| **Concurrency, ordering, and existing workspaces** | Pure comparison and formatting perform zero I/O and sort entries deterministically. Disk writes stay serialized under the existing launch lock and atomic `writeSnapshot`. Existing `.scope.json` / `.scope-sources.json` files need no migration and cause zero upgrade re-prompts. |
| **TCB ownership boundary** | Existing `# 6` / `# 7` ownership in [`.github/CODEOWNERS`](../../.github/CODEOWNERS) stays intact, and `# 7 approval` is expanded in this work to cover [`scopeapproval.go`](../../internal/config/scopeapproval.go), [`scopedbrokergate.go`](../../internal/config/scopedbrokergate.go), and the new scope-presentation files ([`OQ-BSP3`](#OQ-BSP3)). |

**Forbidden behavior:**
- Never emit empty provenance labels (`read from :`, `from :`, `was: `).
- Never emit zero-delta summary clauses (`0 added`, `0 removed`, `0 now read from a different place`).
- Never print internal hash lines (`declaration_sha256=`, `http declaration_sha256=`) or raw shipped-pack manifest plumbing (`classifier_argv_json=`, `front=`, `executor=`) in human approval prompts.
- Never prompt per workspace or write workspace `.scope.json` when a broker activates solely from [`AR-D4`](../reference/scoped-broker-policy/README.md#AR-D4) user-wide read-only default roots.
- Never truncate, paginate, or elide any changed resource, grant, or non-shipped broker declaration field.
- Never alter `.scope.json` or `.scope-sources.json` canonical bytes, approval triggers, or fail-closed refusal semantics.

---

## 4. What done looks like

An operator approving a launch (or inspecting a refusal / `--accept-config-changes` log / `yolo check --accept-config-changes` output) can verify:

- **At-a-glance clarity:** Every changed broker appears as a distinct card naming the broker, pack, and resource kind, grouping `Added:`, `Changed:`, and `Removed:` access in plain English with exact resource identifiers, showing per-item provenance across git remotes, workspace files/keys, and user config, and stating what approving writes into `.scope.json` and `.scope-sources.json`.
- **Golden/snapshot coverage:** Checked-in golden tests pin the full rendered prompt text (plain and wrapped) across every transition: initial grant, widening (repo/resource and grant-only), narrowing (partial and removing the last workspace root), source change (remote-to-file, added remote, missing sources record), policy-upgrade held writes, declaration change (shipped call broker, shipped native broker, custom call broker), multi-broker (`github` + `git` + `aws`), and non-interactive refusal / `--accept-config-changes`.
- **Explicit negative invariants:** Automated assertions across every transition prove that rendered output never contains `read from :`, trailing empty provenance colons, `0 added`, `0 removed`, `0 now read from a different place`, or raw `declaration_sha256=` / `classifier_argv_json=` plumbing.
- **Preserved [`AR-D4`](../reference/scoped-broker-policy/README.md#AR-D4) and TCB invariants:** Defaults-only user-scope activation remains silent and writes nothing to `.scope.json`; declining or running non-interactively without `--accept-config-changes` records nothing; approval triggers stay unchanged; and [`.github/CODEOWNERS`](../../.github/CODEOWNERS) `# 7 approval` includes [`scopeapproval.go`](../../internal/config/scopeapproval.go), [`scopedbrokergate.go`](../../internal/config/scopedbrokergate.go), and the new scope-presentation files ([`OQ-BSP3`](#OQ-BSP3)).

---

## 5. Decision Ledger

Owner-stated constraints come verbatim from [`item-idea-fb7111a79d.txt`](../intake/item-idea-fb7111a79d.txt) (2026-12-26) and prior ruling [`AR-D4`](../reference/scoped-broker-policy/README.md#AR-D4). [`OQ-BSP1`](#OQ-BSP1), [`OQ-BSP2`](#OQ-BSP2), and [`OQ-BSP3`](#OQ-BSP3) were ruled by the owner on 2026-12-27; `BSP-D1`–`BSP-D4` record the companion architectural decisions.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-BSP1"></a>[`OQ-BSP1`](#OQ-BSP1) | **Owner ruling:** Show changes first (`Added`, `Changed`, `Removed`), followed by one compact dim `Unchanged:` summary line when already-approved repositories, resources, or grants exist (directing full inspection to `yolo check`). | 2026-12-27 | [§2.3](#23-human-first-layout-answering-the-four-approval-questions-bsp-d3) | No |
| <a id="OQ-BSP2"></a>[`OQ-BSP2`](#OQ-BSP2) | **Owner ruling:** Render a single human-first block per broker carrying exact resource names, branch/workflow names, and `file: key` origins inline, with no duplicate `Exact` section; raw records remain inspectable via `yolo check` and `yolo pack footprint`. | 2026-12-27 | [§2.3](#23-human-first-layout-answering-the-four-approval-questions-bsp-d3) | No |
| <a id="OQ-BSP3"></a>[`OQ-BSP3`](#OQ-BSP3) | **Owner ruling:** Expand [`.github/CODEOWNERS`](../../.github/CODEOWNERS) `# 7 approval` in this work to cover [`scopeapproval.go`](../../internal/config/scopeapproval.go), [`scopedbrokergate.go`](../../internal/config/scopedbrokergate.go), and the new scope-presentation files so future edits require a `TCB-Audit:` trailer. | 2026-12-27 | [§1](#1-why-the-current-scope-prompt-breaks-down), [§3](#3-edge-cases-failure-modes-and-forbidden-behavior) | No |
| <a id="BSP-D1"></a>`BSP-D1` | **Designer's decision (reversible by owner):** Split pure authority comparison (`compareScope` → `ScopeChangeSet`) and shared pure formatting (`FormatScopeChangeSet`) in `internal/config` from terminal color/wrapping in `internal/cli/run` and sole disk persistence in `recordApproval`/`writeScopeRecords`; keep `.scope.json`, `.scope-sources.json`, and approval triggers unchanged. | 2026-12-26 | [§2.1](#21-pure-vs-effectful-split-and-one-writer-rules-bsp-d1) | No |
| <a id="BSP-D2"></a>`BSP-D2` | **Designer's decision (reversible by owner):** Represent every broker's resource deltas, grant deltas (with plain-English summaries), held-write upgrades, typed provenance (`OriginGitRemote`, `OriginWorkspaceFile`, `OriginUserConfig`), declaration changes (shipped call, shipped native, custom structured), read notes, and skipped requests in a typed `ScopeChangeSet`. | 2026-12-26 | [§2.2](#22-the-scopechangeset-data-model-bsp-d2) | No |
| <a id="BSP-D3"></a>`BSP-D3` | **Owner-stated goal (`item-idea-fb7111a79d.txt`, 2026-12-26) + designer's layout (reversible by owner):** Render per-broker cards with grouped `Added:` / `Changed:` / `Removed:` sections, per-item provenance (eliminating `read from :`), and an explicit workspace-state persistence footer naming `.scope.json` and `.scope-sources.json` while keeping [`AR-D4`](../reference/scoped-broker-policy/README.md#AR-D4) defaults-only activation silent and unrecorded. | 2026-12-26 | [§2.3](#23-human-first-layout-answering-the-four-approval-questions-bsp-d3) | No |
| <a id="BSP-D4"></a>`BSP-D4` | **Designer's decision (reversible by owner):** Emit only non-zero clauses in per-broker summary counts (banning `0 added, 0 removed, 0 now read from a different place`), make `ChangedParts` and `yolo check` respect `NonRepoScope`, and unify broker-scope presentation across launch prompt, refusal, `--accept-config-changes`, `yolo check`, and legacy `Prompt` on `ScopeChangeSet` without altering `policyApprovalCheck` triggers or auth/MCP grant reporting. | 2026-12-26 | [§2.4](#24-non-zero-summary-counts-and-unified-headings-bsp-d4), [§2.5](#25-surface-parity-across-broker-scope-callers-bsp-d4) | No |

---

## 6. Queue hand-off

### Route broker-scope approval prompt rulings into build items

When a workspace adds, removes, or changes broker-scoped access at launch, the approval gate is the moment a human decides whether to trust that widening. Today that prompt stitches raw internal tokens, unconditional zero counters, and empty source labels straight into the terminal, making routine changes look broken and hiding which broker is asking, where each grant came from, and what answering yes saves. Because the clean redesign needs owner rulings on how already-approved unchanged items appear, whether broker scopes use one human-first block or a paired interpreted-and-exact layout, and whether to expand trust-boundary ownership to the broker-scope approval files, this design item waits on those three questions before settling the design and cutting the implementation work into build items.

- **Outcomes:**
  - Fold the owner's rulings on unchanged-item visibility, single-versus-two-block presentation, and trust-boundary ownership into this design document and its Decision Ledger.
  - Mark the design accepted and author the companion implementation plan covering the pure change model, shared formatter, terminal presenter, and broker-scope caller parity.
  - Cut bounded build items with golden-test and negative-invariant coverage for every scope transition, and update the roadmap.
- **Agent Details:**
  - **Ref:** [`docs/design/broker-scope-approval-ui.md`](broker-scope-approval-ui.md), [`docs/intake/item-idea-fb7111a79d.txt`](../intake/item-idea-fb7111a79d.txt).
  - **Where:** `docs/design/broker-scope-approval-ui.md`, `docs/design/broker-scope-approval-ui-plan.md`, `docs/plans/roadmap.md`.
  - **Verify:** `uvx vantage-check check --strict docs/design/broker-scope-approval-ui.md docs/plans/roadmap.md` and `uvx vantage-check index` report zero errors and zero open questions on `broker-scope-approval-ui.md`.



### Build the pure `ScopeChangeSet` diff model, shared formatter, and `CODEOWNERS` coverage

`compareScope` currently stitches display strings while computing authority records, making it impossible to separate broker-scope presentation fixes from approval persistence or to keep launch, refusal, and `yolo check` surfaces aligned. Introducing a pure `ScopeChangeSet` model and shared `FormatScopeChangeSet` / `FormatScopeSummaryCounts` formatter in `internal/config` gives every caller one structured, human-first representation without disturbing `.scope.json` or `.scope-sources.json` serialization.

Populating `ScopeChanges *ScopeChangeSet` additively alongside the existing `ScopeBlock` and `ScopeCounts` fields lets downstream CLI callers switch cleanly before retiring legacy string builders, keeping every intermediate commit green. At the same time, adding the broker-scope approval files to `# 7 approval` in `.github/CODEOWNERS` satisfies [`OQ-BSP3`](#OQ-BSP3) as the code is introduced.

- **Outcomes:**
  - Introduce pure `ScopeChangeSet`, `FormatScopeChangeSet` ([`OQ-BSP1`](#OQ-BSP1) compact `Unchanged:` summary, [`OQ-BSP2`](#OQ-BSP2) single human-first block per broker, per-item provenance, persistence footer, `termsafe.Visible` escaping), and `FormatScopeSummaryCounts` (strictly non-zero clauses) in `internal/config/scopechangeset.go`.
  - Wire `compareScope`, `ChangeReport`, and `ChangedNonInteractiveError` to carry `*ScopeChangeSet` additively while preserving [`AR-D4`](../reference/scoped-broker-policy/README.md#AR-D4) defaults-only silence, canonical record bytes, and existing approval triggers.
  - Expand `.github/CODEOWNERS` `# 7 approval` with `scopeapproval.go`, `scopechangeset.go`, and `scopedbrokergate.go`, and pin the model and full-gate `AR-D4` silence with unit tests.
- **Agent Details:**
  - **Ref:** [`docs/design/broker-scope-approval-ui.md`](broker-scope-approval-ui.md) ([§2.1](#21-pure-vs-effectful-split-and-one-writer-rules-bsp-d1)–[§2.4](#24-non-zero-summary-counts-and-unified-headings-bsp-d4), [`OQ-BSP1`](#OQ-BSP1)–[`OQ-BSP3`](#OQ-BSP3), [`BSP-D1`](#BSP-D1)–[`BSP-D4`](#BSP-D4)), [`docs/design/broker-scope-approval-ui-plan.md`](broker-scope-approval-ui-plan.md#task-bsp1-build-pure-scopechangeset-formatscopechangeset-and-formatscopesummarycounts-in-internalconfig-and-expand-githubcodeowners).
  - **Where:** `internal/config/scopechangeset.go` (new), `internal/config/scopechangeset_test.go` (new), `internal/config/scopeapproval.go`, `internal/config/scopedbrokergate.go`, `internal/config/callbroker.go`, `internal/config/snapshot.go`, `.github/CODEOWNERS`. This item is code-only and does not edit `docs/design/broker-scope-approval-ui.md`; Decision Ledger `Built` rows remain `No` on the branch and update after landing on trunk. Include a `TCB-Audit:` commit trailer.
  - **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -trimpath -race ./internal/config && go run ./tools/ci tcb-audit`.

<!-- tillr: item id="item-build-broker-scope-changeset-model" seat="build" paths="internal/config/scopechangeset.go,internal/config/scopechangeset_test.go,internal/config/scopeapproval.go,internal/config/scopedbrokergate.go,internal/config/callbroker.go,internal/config/snapshot.go,.github/CODEOWNERS" from="item-idea-fb7111a79d" prose="2" -->

- **c1:** `internal/config/scopechangeset.go` defines the pure `ScopeChangeSet` data model (`BrokerScopeChange`, `ResourceDelta`, `GrantDelta`, typed `OriginGitRemote` / `OriginWorkspaceFile` / `OriginUserConfig`, typed `DeclarationChange`, `SkippedRequests`, `NonRepoScope()`) plus pure `FormatScopeChangeSet` (single human-first block per broker per [`OQ-BSP2`](#OQ-BSP2), compact `Unchanged:` summary line per [`OQ-BSP1`](#OQ-BSP1), plain-English grant summaries, per-item provenance with `was previously approved` / `was: sources not recorded before` fallbacks, workspace-state persistence footer naming `.scope.json` and `.scope-sources.json`, and `termsafe.Visible` escaping) and `FormatScopeSummaryCounts` (strictly non-zero singular/plural clauses).
- **c2:** `compareScope` in `internal/config/scopeapproval.go` populates `out.changeSet *ScopeChangeSet` and `ChangeReport` / `ChangedNonInteractiveError` in `internal/config/snapshot.go` expose `ScopeChanges *ScopeChangeSet` plus `ChangedPartsForScope(config, scope, grants, nonRepo bool)`, while keeping legacy `ScopeBlock`/`ScopeCounts`, canonical `.scope.json`/`.scope-sources.json` serialization, `Dormant`/`Defaults`/`concrete()` [`AR-D4`](../reference/scoped-broker-policy/README.md#AR-D4) ordering, and `policyApprovalCheck` / `grants.out.changed` triggers unchanged.
- **c3:** `.github/CODEOWNERS` `# 7 approval` adds `/internal/config/scopeapproval.go`, `/internal/config/scopechangeset.go`, and `/internal/config/scopedbrokergate.go` (`@mschulkind`) per [`OQ-BSP3`](#OQ-BSP3), and `go run ./tools/ci tcb-audit` passes with a `TCB-Audit:` commit trailer.
- **c4:** `internal/config/scopechangeset_test.go` verifies every `ScopeChangeSet` transition, hostile `termsafe.Visible` escaping, explicit negative assertions banning `read from :` / empty provenance colons / `0 added` / `0 removed` / raw `declaration_sha256=` or `classifier_argv_json=` lines, and an end-to-end `ApproveConfigAndScope` + `ApprovedDefaultRootDetails` [`AR-D4`](../reference/scoped-broker-policy/README.md#AR-D4) defaults-only test confirming zero prompt and zero `.scope.json`/`.scope-sources.json` writes.

### Wire width-aware terminal presentation in `internal/cli/run` and unify `internal/cli/check`

Interactive launches, non-interactive refusals, unattended `--accept-config-changes` runs, and `yolo check --accept-config-changes` currently print flat un-wrapped strings and hardcode `"Repository scope"` even when call brokers like `aws-broker` change. Adding a dedicated terminal presenter in `internal/cli/run/scopepresentation.go` applies width-aware wrapping, CLI colors (`NO_COLOR` compliant), and `richtext.Escape` protection directly over `ScopeChangeSet`.

Updating `preflight.go` (including `declineLines`) and `internal/cli/check` to consume `ScopeChangeSet` and `config.ScopeNoun` eliminates presentation drift across every CLI surface while keeping `internal/config` unit tests intact until the config-layer cutover follows. Adding `scopepresentation.go` to `.github/CODEOWNERS` completes the [`OQ-BSP3`](#OQ-BSP3) TCB expansion.

- **Outcomes:**
  - Add `internal/cli/run/scopepresentation.go` reusing `wrapApprovalLine`, `approvalPresentationWidth`, `richtext.Escape`, and `printer` (`NO_COLOR` compliant), and add it to `.github/CODEOWNERS` `# 7 approval` ([`OQ-BSP3`](#OQ-BSP3)).
  - Switch `PromptReport`, `printChangeRefusal`, `ReportAccepted` (emitting the recording footer before `recordAll`), `declineLines`, and `internal/cli/check` (`brokeredscope.go`, `check.go`) to render `ScopeChangeSet` and `NonRepoScope`-aware headings.
  - Add presenter unit tests and update affected CLI tests without weakening security, escaping, or decline-no-write assertions.
- **Agent Details:**
  - **Ref:** [`docs/design/broker-scope-approval-ui.md`](broker-scope-approval-ui.md) ([§2.1](#21-pure-vs-effectful-split-and-one-writer-rules-bsp-d1), [§2.3](#23-human-first-layout-answering-the-four-approval-questions-bsp-d3)–[§2.5](#25-surface-parity-across-broker-scope-callers-bsp-d4), [`OQ-BSP3`](#OQ-BSP3)), [`docs/design/broker-scope-approval-ui-plan.md`](broker-scope-approval-ui-plan.md#task-bsp2-add-width-aware-colored-terminal-presenter-in-internalclirun-and-unify-internalclicheck-presentation).
  - **Where:** `internal/cli/run/scopepresentation.go` (new), `internal/cli/run/scopepresentation_test.go` (new), `internal/cli/run/preflight.go`, `internal/cli/run/brokeredscope_test.go`, `internal/cli/run/brokeredscope_vacuous_test.go`, `internal/cli/run/brokeredscope_macosuser_test.go`, `internal/cli/run/scopedbrokergate_test.go`, `internal/cli/run/liveapplyscopekeys_callbroker_e2e_test.go`, `internal/cli/run/writablemountprompt_test.go`, `internal/cli/check/brokeredscope.go`, `internal/cli/check/check.go`, `internal/cli/check/brokeredaccept_test.go`, `.github/CODEOWNERS`. This item is code-only and does not edit `docs/design/broker-scope-approval-ui.md`; include a `TCB-Audit:` commit trailer.
  - **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -trimpath -race ./internal/cli/run ./internal/cli/check && go run ./tools/ci tcb-audit`.

<!-- tillr: item id="item-build-broker-scope-terminal-presenter" seat="build" paths="internal/cli/run/scopepresentation.go,internal/cli/run/scopepresentation_test.go,internal/cli/run/preflight.go,internal/cli/run/brokeredscope_test.go,internal/cli/run/brokeredscope_vacuous_test.go,internal/cli/run/brokeredscope_macosuser_test.go,internal/cli/run/scopedbrokergate_test.go,internal/cli/run/liveapplyscopekeys_callbroker_e2e_test.go,internal/cli/run/writablemountprompt_test.go,internal/cli/check/brokeredscope.go,internal/cli/check/check.go,internal/cli/check/brokeredaccept_test.go,.github/CODEOWNERS" blocked_by="item-build-broker-scope-changeset-model" from="item-idea-fb7111a79d" prose="2" -->

- **c1:** `internal/cli/run/scopepresentation.go` renders `*config.ScopeChangeSet` using `FormatScopeChangeSet` / `FormatScopeSummaryCounts`, `richtext.Escape`, CLI color markup (`NO_COLOR` compliant), and `wrapApprovalLine` at `approvalPresentationWidth(o)` (minimum 40 columns on TTY; unwrapped on non-TTY), with a safe wrapped/escaped fallback when a synthetic `ChangeReport` has `ScopeChanges == nil`; `.github/CODEOWNERS` `# 7 approval` adds `/internal/cli/run/scopepresentation.go @mschulkind` ([`OQ-BSP3`](#OQ-BSP3)).
- **c2:** `PromptReport`, `printChangeRefusal`, `ReportAccepted` (with recording footer emitted before `recordAll`), and `declineLines` in `internal/cli/run/preflight.go` all use `scopepresentation.go` and `NonRepoScope`-aware `ScopeNoun` / `ChangedPartsForScope` headings so call-broker and mixed changes say `"broker scope"` / `"resources"` instead of hardcoded `"repository scope"` / `"repositories"`.
- **c3:** `internal/cli/check/brokeredscope.go` (`printRecordedGateChanges`) and `internal/cli/check/check.go` replace hardcoded `"Repository scope"` / `"repository scope"` headings with `config.ScopeNoun(nonRepo)` and render `rep.ScopeChanges` (including skipped broker requests) via `FormatScopeChangeSet` + `FormatScopeSummaryCounts`.
- **c4:** `internal/cli/run/scopepresentation_test.go` and updated CLI tests in `internal/cli/run` and `internal/cli/check` pass under `-race` and `tmp-leak-gate.py`, verifying TTY wrapping (`0`/`40`/`60`/`80`), `NO_COLOR`, hostile `[red]` + ANSI escaping, decline/refusal no-write semantics, and `go run ./tools/ci tcb-audit`.

### Retire legacy `scopeBlock`/`grantBlock` and unify `internal/config` on `ScopeChangeSet`

Once CLI callers render from `ScopeChangeSet`, the legacy `scopeBlock` and `grantBlock` formatters in `internal/config/scopeapproval.go` remain as dead string-stitching code that can still emit `read from :` and `0 added, 0 removed` through `ChangedNonInteractiveError.Error()`, `ScopeChanges`, or the legacy `ChangePrompter.Prompt` fallback. Removing them makes `ScopeChangeSet` the single source of truth for every broker-scope surface.

This cutover also fixes `out.nonRepo` so any mixed repository + call-broker change reports `"broker scope"`, collapses `ChangedParts` to a single `nonRepo`-aware signature across `snapshot.go` and `preflight.go`, includes `brokeredSkippedGateLines` in `ScopeChanges` and `ScopeCounts` in legacy `Prompt`, and updates existing `internal/config/*_test.go` fixtures without changing `policyApprovalCheck` triggers or auth/MCP grant reporting.

- **Outcomes:**
  - Delete legacy `scopeBlock` and `grantBlock` from `internal/config/scopeapproval.go` and project `ScopeBlock`/`ScopeCounts` solely from `FormatScopeChangeSet`/`FormatScopeSummaryCounts`.
  - Fix `out.nonRepo` on mixed repo+call-broker changes, unify `ChangedParts(config, scope, grants, nonRepo bool)`, include skipped broker requests in `ScopeChanges`, and include `ScopeCounts` in legacy `ChangePrompter.Prompt` fallback while keeping `policyApprovalCheck` and `grants.out.changed` triggers unchanged.
  - Update `internal/config/*_test.go` assertions to the structured human-first format without relaxing any security, escaping, or [`AR-D4`](../reference/scoped-broker-policy/README.md#AR-D4) invariant.
- **Agent Details:**
  - **Ref:** [`docs/design/broker-scope-approval-ui.md`](broker-scope-approval-ui.md) ([§2.4](#24-non-zero-summary-counts-and-unified-headings-bsp-d4)–[§3](#3-edge-cases-failure-modes-and-forbidden-behavior), [`BSP-D1`](#BSP-D1)–[`BSP-D4`](#BSP-D4)), [`docs/design/broker-scope-approval-ui-plan.md`](broker-scope-approval-ui-plan.md#task-bsp3-retire-legacy-scopeblockgrantblock-fix-nonreposcope--changedparts-and-cut-over-internalconfig-tests).
  - **Where:** `internal/config/scopeapproval.go`, `internal/config/snapshot.go`, `internal/config/*_test.go`, `internal/cli/run/preflight.go`. This item is code-only and does not edit `docs/design/broker-scope-approval-ui.md`; include a `TCB-Audit:` commit trailer.
  - **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -trimpath -race ./internal/config ./internal/cli/run ./internal/cli/check && go run ./tools/ci tcb-audit`.

<!-- tillr: item id="item-build-broker-scope-config-cutover" seat="build" paths="internal/config/scopeapproval.go,internal/config/snapshot.go,internal/config/,internal/cli/run/preflight.go" blocked_by="item-build-broker-scope-terminal-presenter" from="item-idea-fb7111a79d" prose="2" -->

- **c1:** Legacy `scopeBlock` and `grantBlock` are deleted from `internal/config/scopeapproval.go`; `out.block` and `out.counts` project solely from `FormatScopeChangeSet` and `FormatScopeSummaryCounts`, `out.nonRepo` is `true` whenever any changed broker has `s.ScopeKind != ""`, and `ScopeChanges` includes `brokeredSkippedGateLines(scope)` without changing its `if sc.changed` `policyApprovalCheck` trigger.
- **c2:** `ChangedParts` in `internal/config/snapshot.go` (and its call sites in `internal/cli/run/preflight.go`) takes `(config, scope, grants, nonRepo bool)` with no transitional shim left behind, `ChangedNonInteractiveError.Error()` renders the unified `ScopeChangeSet` output and non-zero counts, legacy `ChangePrompter.Prompt` includes `report.ScopeCounts`, and the `grants.out.changed` unattended guard (`snapshot.go:747-749`) remains unchanged.
- **c3:** All affected `internal/config/*_test.go` fixtures are updated to the new structured output with zero weakened security, escaping, fail-closed, or [`AR-D4`](../reference/scoped-broker-policy/README.md#AR-D4) checks, and `rg '\b(scopeBlock|grantBlock)\b' internal/` returns empty.
- **c4:** `go test -short -trimpath -race ./internal/config ./internal/cli/run ./internal/cli/check` passes under `tmp-leak-gate.py` and `go run ./tools/ci tcb-audit` passes.

### Pin every broker-scope transition with golden tests and explicit negative invariants

Because prompt regressions tend to sneak back on sparse edge cases — removing the last `[call_roots]` entry, adding a single grant, or combining repo and call brokers — checking in golden snapshots across every transition makes future formatting drift immediately reviewable. Pairing those goldens with a shared negative-invariant ratchet guarantees that broken provenance (`read from :`), zero-delta noise (`0 added`, `0 removed`), and raw internal hash/plumbing lines can never silently return.

This final slice locks down both plain `internal/config` output and wrapped/colored `internal/cli/run` and `internal/cli/check` output across every transition named in [`broker-scope-approval-ui.md` §4](#4-what-done-looks-like), alongside explicit non-regression pins for [`AR-D4`](../reference/scoped-broker-policy/README.md#AR-D4) silence, canonical `.scope.json`/`.scope-sources.json` stability, and unchanged approval triggers.

- **Outcomes:**
  - Check in plain and wrapped-TTY golden files for initial grant, widening, grant-only widening, partial/full narrowing, source changes, held-write policy upgrades, shipped/native/custom declaration changes, multi-broker prompts, non-interactive refusal, `--accept-config-changes`, `yolo check --accept-config-changes`, and `AR-D4` mixed-defaults prompts.
  - Enforce a shared negative-invariant helper across every transition banning `read from :`, trailing empty provenance colons, `0 added` / `0 removed` / `0 now read from a different place`, and raw `declaration_sha256=` / `classifier_argv_json=` / `front=` / `executor=` plumbing.
  - Pin `AR-D4` defaults-only silence, decline/refusal no-write behavior, canonical `.scope.json`/`.scope-sources.json` byte stability, and unchanged `policyApprovalCheck` / `grants.out.changed` triggers.
- **Agent Details:**
  - **Ref:** [`docs/design/broker-scope-approval-ui.md`](broker-scope-approval-ui.md) ([§3](#3-edge-cases-failure-modes-and-forbidden-behavior)–[§4](#4-what-done-looks-like)), [`docs/design/broker-scope-approval-ui-plan.md`](broker-scope-approval-ui-plan.md#task-bsp4-pin-every-broker-scope-transition-with-checked-in-golden-tests-and-explicit-negative-invariants).
  - **Where:** `internal/config/scopeapproval_golden_test.go` (new), `internal/config/testdata/scope_approval/` (new), `internal/cli/run/scopepresentation_golden_test.go` (new), `internal/cli/run/testdata/scope_approval/` (new), `internal/cli/check/brokeredaccept_test.go`. This item is test-only and does not edit `docs/design/broker-scope-approval-ui.md`.
  - **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -trimpath -race ./internal/config ./internal/cli/run ./internal/cli/check`.

<!-- tillr: item id="item-build-broker-scope-golden-tests" seat="build" paths="internal/config/scopeapproval_golden_test.go,internal/config/testdata/scope_approval/,internal/cli/run/scopepresentation_golden_test.go,internal/cli/run/testdata/scope_approval/,internal/cli/check/brokeredaccept_test.go" blocked_by="item-build-broker-scope-config-cutover" from="item-idea-fb7111a79d" prose="2" -->

- **c1:** `internal/config/scopeapproval_golden_test.go` and checked-in `internal/config/testdata/scope_approval/*.golden` snapshots pin exact plain output across initial grant, widening (repo/resource + wildcard + `GB-D25`), grant-only widening (with [`OQ-BSP1`](#OQ-BSP1) compact `Unchanged:` line), narrowing (partial + removing last workspace `[call_roots]` with `ClearsRecord` footer), source change (remote-to-file, added remote, missing `.scope-sources.json`), held-write policy upgrade, declaration change (shipped call, shipped native, custom call broker), multi-broker (`github`+`git`+`aws`), and workspace root alongside active `AR-D4` defaults.
- **c2:** `internal/cli/run/scopepresentation_golden_test.go` and checked-in `internal/cli/run/testdata/scope_approval/*.golden` snapshots pin interactive `PromptReport`, non-interactive `printChangeRefusal`, and unattended `--accept-config-changes` `ReportAccepted` (recording footer before `recordAll`) in both unwrapped (`NO_COLOR`) and wrapped TTY (`40`/`60`/`80` cols) modes plus hostile ANSI/`[red]` escaping, and `internal/cli/check/brokeredaccept_test.go` pins `yolo check --accept-config-changes` parity.
- **c3:** A shared negative-invariant assertion runs over every transition output proving rendered text never contains `read from :`, trailing empty provenance colons (`from :`, `was: `), `0 added`, `0 removed`, `0 now read from a different place`, or raw `declaration_sha256=` / `http declaration_sha256=` / `classifier_argv_json=` / `front=` / `executor=` lines.
- **c4:** Explicit non-regression tests pin [`AR-D4`](../reference/scoped-broker-policy/README.md#AR-D4) defaults-only silence (zero prompt, zero `.scope.json`/`.scope-sources.json` writes), decline/refusal no-write behavior, byte-identical canonical `.scope.json`/`.scope-sources.json` records, and unchanged `ScopeChanges` `policyApprovalCheck` and `snapshot.go` `grants.out.changed` triggers under `tmp-leak-gate.py` and `-race`.
