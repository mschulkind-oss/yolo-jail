---
title: Broker-scope approval presentation
status: accepted
stage: CURRENT
verified: 2026-12-27
verified_commit: 7fe7e2e79
covers:
  - internal/config/scopechangeset.go
  - internal/config/scopeapproval.go
  - internal/config/snapshot.go
  - internal/cli/run/scopepresentation.go
  - internal/cli/run/preflight.go
  - internal/cli/check/brokeredscope.go
  - internal/cli/check/check.go
summary: How the broker-scope approval prompt is built from a pure ScopeChangeSet and rendered identically across launch, refusal, --accept-config-changes, and yolo check.
---

# Broker-scope approval presentation

**Status:** Verified 2026-12-27 against `7fe7e2e79`. All four build slices landed on `main`:
`4e3e567ac` (`ScopeChangeSet` model), `95d4f15ab` (presenter), `9844bd472` (cutover off the
legacy formatter), and `7fe7e2e79` (golden snapshots and negative invariants).

The broker-scope prompt explains which brokers are asking, what access changes, where each
grant or resource came from, and what answering `y` writes. [Scoped broker policy](scoped-broker-policy/README.md)
owns the authority model ([`AR-D4`](scoped-broker-policy/README.md#AR-D4) and
[`AR-D6`](scoped-broker-policy/README.md#AR-D6)). [Workspace widening](workspace-widening.md)
owns the gate placement and the non-interactive flags. [Config safety](config-safety.md)
owns the approval identity and the record files. This page owns only the presentation.
[Config approval presentation](config-approval-presentation.md) is the sibling page for
workspace config diffs.

## Layers

| Layer | Component | Rule |
| :--- | :--- | :--- |
| Pure authority and diff | `compareScope` in `internal/config/scopeapproval.go` | Computes the persisted transition and a typed `ScopeChangeSet` with no display prose and no I/O. `.scope.json` and `.scope-sources.json` bytes and approval predicates are unchanged. |
| Pure layout | `FormatScopeChangeSet` and `FormatScopeSummaryCounts` in `internal/config/scopechangeset.go` | Emits ordered semantic lines and non-zero count lines. Every untrusted string passes through `termsafe.Visible`. Shared by every surface. |
| Terminal shell | `internal/cli/run/scopepresentation.go` and `preflight.go` | Applies wrapping at `approvalPresentationWidth` (minimum 40 columns on a TTY, unwrapped otherwise), CLI color markup, and `richtext.Escape`. Display only. |
| Persistence shell | `recordApproval` and `writeScopeRecords` in `scopeapproval.go` | The sole writer of `.scope.json` and `.scope-sources.json`. Writes on interactive `y` or `--accept-config-changes` only. Sources are written before the scope record. |

## The change model

`ScopeChangeSet.Brokers` holds one entry per changed broker. Each entry carries:

- **Identity:** `Source`, `Label`, `Pack`, `Shipped`, and `ResourceKind` (`repositories` when
  there is no `ScopeKind`, otherwise `resources`).
- **Transition flags:** `FirstApproval`, `ClearsRecord`, and `HasActiveUserDefaults`. The last
  is informational for the footer only and is never a diff item.
- **Resource deltas:** disjoint `Added`, `Moved`, `Removed`, and `Unchanged`. Each entry has its
  `Origins`, `PreviousOrigins`, `WildcardNote`, and `CoveredByGrants` ([`GB-D25`](git-broker.md)).
- **Grant deltas:** disjoint `AddedGrants`, `RemovedGrants`, and `UnchangedGrants`. Each has its
  canonical `brokerscope.Grant.String()`, a plain-English `Summary`, `Notes`, and `Origin`.
- **Held-write upgrades:** `PolicyUpgradeWrites`, shown as `Added` items on a first read.
- **Declaration change:** `None`, `ShippedCallBroker`, `ShippedNativeBroker` (translated to plain
  English), or `CustomBroker` (a labeled diff of every security-relevant field, with internal
  hash lines stripped).
- **Read diagnostics and skips:** `ReadProblem`, `Excluded`, and `SkippedRequests`.

## Layout

Each changed broker is a card. Cards are separated by a blank line, in `ScopeCheck.Sources` order.

```text
github-broker (pack: github — repositories)

  Added:
    + github.com/acme/app  (read)
        from git remote "origin" (.git/config)
    + trigger workflow deploy.yml on github.com/acme/infra
        from workspace yolo-jail.toml (repos.infra.requests.github.runs)

  Unchanged: 2 repositories, 1 grant already approved (run `yolo check` to inspect).

Approving records this workspace's broker scope in host state (.scope.json, .scope-sources.json). Declining writes nothing.

github-broker: 1 repository added, 1 grant added
Accept these repository scope changes? [y/N]
```

Inside a card, only non-empty sections appear, in this order: `Added:`, `Changed:`, `Removed:`,
`Broker policy:`, `Notes:`. Each item has a text prefix (`+`, `~`, `-`) so meaning survives
`NO_COLOR` and non-TTY logs. Provenance uses three phrasings:

- git remote: `from git remote "origin" (.git/config)`
- workspace: `from workspace yolo-jail.toml ([repos.infra])`
- user config: `from user config ~/.config/yolo-jail/config.toml (allow.github.always, every workspace)`

A `Removed` item uses its prior provenance from `.scope-sources.json`, or `was previously approved`
when none is recorded. A `Changed` item shows `now:` and `was:` on indented sub-lines.

The persistence footer sits below the cards and above the counts and the `[y/N]` question. It has
four forms:

- Prompt or refusal: `Approving records this workspace's broker scope in host state (.scope.json, .scope-sources.json). Declining writes nothing.`
- Every changed broker clears its last entry (`ClearsRecord`): `Approving clears this workspace's saved broker scope from host state (...). Declining writes nothing.`
- A prompted broker also has active user-wide defaults: appends `User-wide read-only defaults come from your user config and are not written to workspace state.`
- Unattended `--accept-config-changes`: past tense, `Recording this workspace's broker scope in host state (...).`, emitted before `recordAll`.

Summary count lines use only non-zero clauses joined by `, `: `N repository added` or
`N repositories added`, `N resource removed`, `N repository source changed`, `N grant added`,
`N grant removed`, `N write upgrade added`, and `broker policy changed`. A changed broker always
has at least one clause. An unchanged broker emits no count line.

Headings use `ScopeNoun(nonRepo)`. `NonRepoScope` is true when any changed broker has a
`ScopeKind`, so a pure repository change says `repository scope` and a call-broker or mixed
change says `broker scope`.

## Surfaces

| Surface | Path | Behavior |
| :--- | :--- | :--- |
| Interactive launch, attach, `yolo config apply` | `PromptReport` in `preflight.go` | Cards, width wrap, colors, footer, counts directly above `[y/N]`. |
| Non-interactive refusal | `printChangeRefusal` and `ChangedNonInteractiveError.Error()` in `snapshot.go` | The same cards, footer, and counts, plus the refusal advice. Writes nothing. |
| Unattended `--accept-config-changes` | `ReportAccepted` in `preflight.go` | The same cards and recording footer before `recordAll`. |
| `yolo check --accept-config-changes` | `ScopeChanges` in `scopeapproval.go` and `printRecordedGateChanges` in `internal/cli/check/brokeredscope.go` | The same formatter, including skipped requests, with the same noun. |
| Legacy `ChangePrompter.Prompt` fallback | `snapshot.go` | The formatted scope lines and the counts, before the raw config diff. |

## Invariants

These hold across every surface and are pinned by golden tests and negative assertions under
`internal/config/testdata/scope_approval/` and `internal/cli/run/testdata/scope_approval/`.

- Output never contains `read from :`, `from :`, a trailing `was: `, `0 added`, `0 removed`,
  `0 now read from a different place`, `declaration_sha256=`, `classifier_argv_json=`, `front=`,
  or `executor=`.
- Defaults-only activation under [`AR-D4`](scoped-broker-policy/README.md#AR-D4) raises no prompt,
  produces no `ScopeChangeSet` entry, and writes neither `.scope.json` nor `.scope-sources.json`.
- Declining `[y/N]`, or failing non-interactively without `--accept-config-changes`, writes no
  approval file.
- `.scope.json` and `.scope-sources.json` canonical bytes, key order, and write order (sources
  before scope) are unchanged. Existing workspaces do not re-prompt.
- Approval triggers are unchanged: `ScopeChanges` calls `policyApprovalCheck` only when
  `sc.changed` is true, and the unattended guard in `snapshot.go` still reads `grants.out.changed`.
- Long lists are never truncated, paginated, or elided.
- Every untrusted string is escaped with `termsafe.Visible` in the pure formatter and with
  `richtext.Escape` before color wrapping.

## Boundaries

- Auth and MCP service grants are outside broker-scope reporting. The unattended guard reads only
  `grants.out.changed`, and widening that guard is a separate change.
- Pure comparison and formatting do no I/O and sort entries deterministically. Disk writes stay
  under the launch lock and atomic `writeSnapshot`.
- The TCB boundary is `# 7 approval` in [`.github/CODEOWNERS`](../../.github/CODEOWNERS), which
  covers `scopeapproval.go`, `scopedbrokergate.go`, `scopechangeset.go`, and `scopepresentation.go`.
  Edits there need a `TCB-Audit:` trailer.

## Where the code lives

- `internal/config/scopechangeset.go`: `ScopeChangeSet`, `NonRepoScope`, `OriginUserConfig`,
  `DeclShippedNativeBroker`, `FormatScopeChangeSet`, `FormatScopeSummaryCounts`.
- `internal/config/scopeapproval.go`: `compareScope`, `ApprovedDefaultRootDetails`, `ScopeChanges`,
  `recordApproval`, `writeScopeRecords`.
- `internal/config/snapshot.go`: `ChangedParts(config, scope, grants, nonRepo)`, `ScopeNoun`,
  `ChangeReport.ScopeChanges`, `ChangedNonInteractiveError`.
- `internal/cli/run/scopepresentation.go`: TTY wrapping, color, and the footer for each surface.
- `internal/cli/run/preflight.go`: `PromptReport`, `printChangeRefusal`, `ReportAccepted`, `declineLines`.
- `internal/cli/check/brokeredscope.go` and `check.go`: `printRecordedGateChanges` and the scope heading.

## Why it's this way

Rulings are recorded as the owner gave them (2026-12-26 and 2026-12-27), with the original
design doc's IDs kept so code comments resolve.

| ID | Ruling | Date | Status |
| :--- | :--- | :--- | :--- |
| <a id="OQ-BSP1"></a>[`OQ-BSP1`](#OQ-BSP1) | Show changes first (`Added`, `Changed`, `Removed`), then one compact dim `Unchanged:` summary line when already-approved repositories, resources, or grants exist, directing full inspection to `yolo check`. | 2026-12-27 | Built (`4e3e567ac`–`7fe7e2e79`) |
| <a id="OQ-BSP2"></a>[`OQ-BSP2`](#OQ-BSP2) | Each broker gets one human-first block with exact names and `file: key` origins inline, with no duplicate `Exact` section. Raw records stay inspectable through `yolo check` and `yolo pack footprint`. | 2026-12-27 | Built (`4e3e567ac`–`7fe7e2e79`) |
| <a id="OQ-BSP3"></a>[`OQ-BSP3`](#OQ-BSP3) | Option A: `scopeapproval.go`, `scopedbrokergate.go`, `scopechangeset.go`, and `scopepresentation.go` join `# 7 approval` in `.github/CODEOWNERS`, so changes need a `TCB-Audit:` trailer. | 2026-12-27 | Built (`4e3e567ac`–`7fe7e2e79`) |
| <a id="BSP-D1"></a>[`BSP-D1`](#BSP-D1) | Pure comparison, pure layout, effectful terminal shell, and one persistence writer, as in the layers table above. | 2026-12-27 | Built (`4e3e567ac`–`7fe7e2e79`) |
| <a id="BSP-D2"></a>[`BSP-D2`](#BSP-D2) | A typed `ScopeChangeSet` carries the changes, and display prose is derived from it alone. | 2026-12-27 | Built (`4e3e567ac`–`7fe7e2e79`) |
| <a id="BSP-D3"></a>[`BSP-D3`](#BSP-D3) | The four questions (which broker, what access changes, where it came from, what `y` writes) are answered in that order inside each card. | 2026-12-27 | Built (`4e3e567ac`–`7fe7e2e79`) |
| <a id="BSP-D4"></a>[`BSP-D4`](#BSP-D4) | Non-zero counts only, a shared noun helper, and identical rendering across all surfaces. Approval triggers and the unattended guard stay unchanged. | 2026-12-27 | Built (`4e3e567ac`–`7fe7e2e79`) |

The design doc's "Needs your ruling: None" held when it was graduated. The companion plan's
tasks `bsp1`–`bsp4` are complete and are not kept as a separate document.
