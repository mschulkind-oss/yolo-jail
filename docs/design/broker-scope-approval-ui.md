---
title: "Replace string-stitched broker-scope prompts with a structured, human-first change summary"
date: 2026-12-26
status: draft
stage: DESIGN
next: "Rule OQ-BSP1, OQ-BSP2, and OQ-BSP3 — unchanged-item visibility, single-vs-two-block layout, and CODEOWNERS expansion wait on them"
tags: [design, cli, approval, broker-scope, ux, tcb, v0.25]
summary: "Replaces the string-stitched scopeBlock/grantBlock formatter with a pure ScopeChangeSet model and unified human-first renderer across interactive launch, non-interactive refusal, --accept-config-changes, yolo check, and yolo config apply, while preserving AR-D4, approval triggers, and fail-closed approval records."
vantage:
  status-chip: true
---

# Replace string-stitched broker-scope prompts with a structured, human-first change summary

**Status:** 2026-12-26. Nothing built. Evidence verified at `6e542bb20`.

> **In short.** The broker-scope approval prompt breaks on routine transitions because `compareScope` stitches raw prose fragments, internal grant tokens, and unconditional three-counter strings directly while computing authority; separating a pure `ScopeChangeSet` diff model from a single human-first renderer fixes empty provenance, zero-delta noise, and presentation drift without changing approval semantics, canonical `.scope.json` records, or [`AR-D4`](../reference/scoped-broker-policy/README.md#AR-D4).

**Why it matters.** A human answering `[y/N]` at launch currently meets broken headers (`read from :`), noisy zero counters (`0 added, 0 removed, 0 now read from a different place`), and raw internal keys that obscure which broker is asking, what access is changing, where each grant came from, and what pressing `y` writes.

**The shape.** A pure `ScopeChangeSet` builder in `internal/config` feeding one shared human-first layout formatter across every broker-scope approval and inspection surface, with terminal wrapping and color applied in `internal/cli/run`.

**Cost.** Replaces legacy `ScopeBlock`/`ScopeCounts` string fixtures across existing unit tests and retires the interleaved flat-table layout in favor of grouped per-broker cards; `.scope.json`, `.scope-sources.json`, and approval triggers stay identical so existing workspaces do not re-prompt.

**Start at [§2](#2-structured-change-model-and-human-first-presentation)** — the pure change model and human-first layout.

**Needs your ruling:** [OQ-BSP1](#OQ-BSP1), [OQ-BSP2](#OQ-BSP2), [OQ-BSP3](#OQ-BSP3).

**Reads with:** [`config-approval-presentation.md`](../reference/config-approval-presentation.md) (the sibling workspace-config presentation architecture and [`OQ-CAP1`](../reference/config-approval-presentation.md#why-its-this-way)), [`scoped-broker-policy/README.md`](../reference/scoped-broker-policy/README.md) (settled [`AR-D4`](../reference/scoped-broker-policy/README.md#AR-D4) default-root exemption and [`AR-D6`](../reference/scoped-broker-policy/README.md#AR-D6) disclosure), [`config-safety.md`](../reference/config-safety.md) (gate placement and frozen approval identity), and [`item-idea-fb7111a79d.txt`](../intake/item-idea-fb7111a79d.txt) (verbatim saved idea).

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

**TCB boundary discrepancy:** The saved idea assumes [`scopeapproval.go`](../../internal/config/scopeapproval.go) is already listed in [`.github/CODEOWNERS`](../../.github/CODEOWNERS). At `6e542bb20`, section `# 7 approval` of [`.github/CODEOWNERS`](../../.github/CODEOWNERS#L33-L45) lists [`snapshot.go`](../../internal/config/snapshot.go), [`gateread.go`](../../internal/config/gateread.go), and [`approvalpresentation.go`](../../internal/cli/run/approvalpresentation.go) (and `# 6 workspacepacks` lists [`preflight.go`](../../internal/cli/run/preflight.go)), but omits [`scopeapproval.go`](../../internal/config/scopeapproval.go) and [`scopedbrokergate.go`](../../internal/config/scopedbrokergate.go). Whether to expand [`.github/CODEOWNERS`](../../.github/CODEOWNERS) in this work or track that TCB expansion separately is left open in [OQ-BSP3](#OQ-BSP3).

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
   - How unchanged standing items appear is settled by [OQ-BSP1](#OQ-BSP1).
   - Whether a duplicate canonical `Exact` block follows is settled by [OQ-BSP2](#OQ-BSP2).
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

**Illustrative prompt specimens (under the leanings of [OQ-BSP1](#OQ-BSP1) and [OQ-BSP2](#OQ-BSP2)):**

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
| **TCB ownership boundary** | Existing `# 6` / `# 7` ownership in [`.github/CODEOWNERS`](../../.github/CODEOWNERS) stays intact; whether to add [`scopeapproval.go`](../../internal/config/scopeapproval.go), [`scopedbrokergate.go`](../../internal/config/scopedbrokergate.go), and the new scope-presentation files in this work is settled by [OQ-BSP3](#OQ-BSP3). |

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
- **Preserved [`AR-D4`](../reference/scoped-broker-policy/README.md#AR-D4) and TCB invariants:** Defaults-only user-scope activation remains silent and writes nothing to `.scope.json`; declining or running non-interactively without `--accept-config-changes` records nothing; approval triggers stay unchanged; and [`.github/CODEOWNERS`](../../.github/CODEOWNERS) reflects the owner's ruling on [OQ-BSP3](#OQ-BSP3).

---

## 5. Open questions

1. 💬 **OQ-BSP1: How should already-approved (unchanged) resources and grants appear during a broker-scope update prompt?**

   Maya's workspace already approved six GitHub repositories and four workflow grants. Today she adds one new repository in `yolo-jail.toml` and launches `yolo`. Standing ruling [`BB-D31`](boundary-broker.md#L2467) lists every unchanged repository and grant inline for full-reach context, while the sibling workspace-config prompt ([`config-approval-presentation.md`](../reference/config-approval-presentation.md)) shows only changed values so small edits stay scannable.

   - **A — Changes first, with a compact unchanged summary line.** Show `Added`, `Changed`, and `Removed` items at the top, followed by one dim summary line (for example, `Unchanged: 6 repositories, 4 grants already approved — run yolo check to inspect`).
   - **B — Changes first, with a separate dim `Already approved (unchanged)` list below.** Keep every standing repository and grant visible on screen beneath the changes, never interleaved with `+`/`~`/`-`.
   - **C — Changes only (strict delta).** Show only what is added, changed, or removed, matching [`config-approval-presentation.md`](../reference/config-approval-presentation.md).

   <!-- vantage: question id=OQ-BSP1 leaning="A (Changes first, with a compact unchanged summary line) — keeps widening and narrowing prompts scannable on large workspaces while still reminding the operator that standing approvals remain active." -->

   _Leaning:_ A (Changes first, with a compact unchanged summary line) — keeps widening and narrowing prompts scannable on large workspaces while still reminding the operator that standing approvals remain active.

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 **OQ-BSP2: Should broker-scope approval render one unified human-first block per broker, or a two-block Interpreted + Exact layout?**

   Devon approves a workspace adding a GitHub workflow grant and an AWS S3 root. For workspace config JSON trees, standing ruling [`OQ-CAP1`](../reference/config-approval-presentation.md#why-its-this-way) renders both an `Interpreted` summary and an `Exact` path/value block. For shipped call brokers, [`callbroker.go`](../../internal/config/callbroker.go#L106-L168) uses one calm plain-English block with exact resource strings inline and `yolo pack footprint` for raw details.

   - **A — Single human-first block per broker.** Show plain-English access lines carrying exact resource names, branch/workflow names, and `file: key` origins inline, with no duplicate `Exact` section; inspect raw records via `yolo check` or `yolo pack footprint`.
   - **B — Two-block Interpreted + Exact layout.** Render the plain-English summary per broker, then an `Exact` section listing every canonical `.scope.json` and `.scope-sources.json` entry being written, mirroring [`OQ-CAP1`](../reference/config-approval-presentation.md#why-its-this-way).

   <!-- vantage: question id=OQ-BSP2 leaning="A (Single human-first block per broker) — broker scope items are flat resource and grant tuples whose exact identifiers already read naturally inline, so repeating every item in an Exact block doubles prompt height without adding clarity." -->

   _Leaning:_ A (Single human-first block per broker) — broker scope items are flat resource and grant tuples whose exact identifiers already read naturally inline, so repeating every item in an Exact block doubles prompt height without adding clarity.

   **Answer:**
   > _(empty — fill in when decided)_

3. 💬 **OQ-BSP3: Should this redesign expand `.github/CODEOWNERS` to cover broker-scope approval files, or leave TCB membership unchanged and track that separately?**

   The saved idea assumes [`scopeapproval.go`](../../internal/config/scopeapproval.go) is already in [`.github/CODEOWNERS`](../../.github/CODEOWNERS). Today `# 7 approval` covers [`snapshot.go`](../../internal/config/snapshot.go), [`gateread.go`](../../internal/config/gateread.go), and [`approvalpresentation.go`](../../internal/cli/run/approvalpresentation.go) (with [`preflight.go`](../../internal/cli/run/preflight.go) under `# 6`), while [`scopeapproval.go`](../../internal/config/scopeapproval.go) and [`scopedbrokergate.go`](../../internal/config/scopedbrokergate.go) are unlisted.

   - **A — Expand `.github/CODEOWNERS` in this work.** Add [`scopeapproval.go`](../../internal/config/scopeapproval.go), [`scopedbrokergate.go`](../../internal/config/scopedbrokergate.go), and the new scope-presentation files under `# 7 approval` so future edits require a `TCB-Audit:` trailer.
   - **B — Leave `.github/CODEOWNERS` unchanged here and track TCB expansion separately.** Keep this slice strictly a UI refactor under existing ownership, and decide any TCB additions in a dedicated change.

   <!-- vantage: question id=OQ-BSP3 leaning="A (Expand .github/CODEOWNERS in this work) — the saved idea already treats scopeapproval.go as TCB-protected, and adding the scope-approval and presentation files alongside approvalpresentation.go closes an accidental gap while the code is being reworked." -->

   _Leaning:_ A (Expand `.github/CODEOWNERS` in this work) — the saved idea already treats [`scopeapproval.go`](../../internal/config/scopeapproval.go) as TCB-protected, and adding the scope-approval and presentation files alongside [`approvalpresentation.go`](../../internal/cli/run/approvalpresentation.go) closes an accidental gap while the code is being reworked.

   **Answer:**
   > _(empty — fill in when decided)_

---

## 6. Decision Ledger

Owner-stated constraints come verbatim from [`item-idea-fb7111a79d.txt`](../intake/item-idea-fb7111a79d.txt) (2026-12-26) and prior ruling [`AR-D4`](../reference/scoped-broker-policy/README.md#AR-D4); `BSP-D1`–`BSP-D4` record the designer's proposed architectural decisions (all reversible by the owner when ruling [OQ-BSP1](#OQ-BSP1), [OQ-BSP2](#OQ-BSP2), and [OQ-BSP3](#OQ-BSP3)).

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="BSP-D1"></a>`BSP-D1` | **Designer's decision (reversible by owner):** Split pure authority comparison (`compareScope` → `ScopeChangeSet`) and shared pure formatting (`FormatScopeChangeSet`) in `internal/config` from terminal color/wrapping in `internal/cli/run` and sole disk persistence in `recordApproval`/`writeScopeRecords`; keep `.scope.json`, `.scope-sources.json`, and approval triggers unchanged. | 2026-12-26 | [§2.1](#21-pure-vs-effectful-split-and-one-writer-rules-bsp-d1) | No |
| <a id="BSP-D2"></a>`BSP-D2` | **Designer's decision (reversible by owner):** Represent every broker's resource deltas, grant deltas (with plain-English summaries), held-write upgrades, typed provenance (`OriginGitRemote`, `OriginWorkspaceFile`, `OriginUserConfig`), declaration changes (shipped call, shipped native, custom structured), read notes, and skipped requests in a typed `ScopeChangeSet`. | 2026-12-26 | [§2.2](#22-the-scopechangeset-data-model-bsp-d2) | No |
| <a id="BSP-D3"></a>`BSP-D3` | **Owner-stated goal (`item-idea-fb7111a79d.txt`, 2026-12-26) + designer's layout (reversible by owner):** Render per-broker cards with grouped `Added:` / `Changed:` / `Removed:` sections, per-item provenance (eliminating `read from :`), and an explicit workspace-state persistence footer naming `.scope.json` and `.scope-sources.json` while keeping [`AR-D4`](../reference/scoped-broker-policy/README.md#AR-D4) defaults-only activation silent and unrecorded. | 2026-12-26 | [§2.3](#23-human-first-layout-answering-the-four-approval-questions-bsp-d3) | No |
| <a id="BSP-D4"></a>`BSP-D4` | **Designer's decision (reversible by owner):** Emit only non-zero clauses in per-broker summary counts (banning `0 added, 0 removed, 0 now read from a different place`), make `ChangedParts` and `yolo check` respect `NonRepoScope`, and unify broker-scope presentation across launch prompt, refusal, `--accept-config-changes`, `yolo check`, and legacy `Prompt` on `ScopeChangeSet` without altering `policyApprovalCheck` triggers or auth/MCP grant reporting. | 2026-12-26 | [§2.4](#24-non-zero-summary-counts-and-unified-headings-bsp-d4), [§2.5](#25-surface-parity-across-broker-scope-callers-bsp-d4) | No |

---

## 7. Queue hand-off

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

<!-- tillr: item id="item-design-broker-scope-approval-ui" seat="design" paths="docs/design/broker-scope-approval-ui.md,docs/design/broker-scope-approval-ui-plan.md,docs/plans/roadmap.md" from="item-idea-fb7111a79d" prose="2" -->

- **c1:** Fold the owner's rulings on [OQ-BSP1](#OQ-BSP1), [OQ-BSP2](#OQ-BSP2), and [OQ-BSP3](#OQ-BSP3) into the normative body and Decision Ledger of [`docs/design/broker-scope-approval-ui.md`](broker-scope-approval-ui.md), advancing frontmatter to `status: accepted` and `stage: DECIDED`.
- **c2:** Author `docs/design/broker-scope-approval-ui-plan.md` with a tree-verified file map, reuse points, TCB audit notes, and bounded build tasks covering the pure `ScopeChangeSet` and formatter in `internal/config`, terminal wrapping/color rendering in `internal/cli/run`, presentation parity in `internal/cli/check` and [`snapshot.go`](../../internal/config/snapshot.go), preserved `AR-D4` defaults-only silence, and any [`.github/CODEOWNERS`](../../.github/CODEOWNERS) update required by [OQ-BSP3](#OQ-BSP3).
- **c3:** Declare bounded build items (`from="item-idea-fb7111a79d"`) implementing the redesigned broker-scope approval prompt UI (keeping approval triggers and non-broker grant reporting unchanged) and golden/snapshot tests for every transition (initial grant, widening, narrowing, source change, grant-only, declaration change, multi-broker, refusal, `--accept-config-changes`) with explicit negative assertions banning `read from :` and zero-delta noise lines (`0 added`, `0 removed`).
- **c4:** Update [`docs/plans/roadmap.md`](../plans/roadmap.md) to reflect the settled design and plan, with `uvx vantage-check check --strict` and `uvx vantage-check index` passing with zero errors and zero open questions on `broker-scope-approval-ui.md`.
