---
title: "Workspace repository-scope widening for brokered loopholes"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: 6a8c2a99e
covers:
  - internal/config/brokered.go
  - internal/config/gateread.go
  - internal/config/wsroot.go
  - internal/config/scopeapproval.go
  - internal/brokerscope/file.go
  - internal/ghbroker/scope.go
  - internal/ghbroker/classify.go
  - internal/cli/run/brokeredscope.go
  - internal/cli/run/preflight.go
  - internal/cli/check/brokeredscope.go
  - packs/github/skills/yolo-gh/SKILL.md
tags: [broker, github, config, approvals, scope, workspace, loopholes]
summary: "As-built reference for workspace-declared repository scope widening: how extra repositories declared in a workspace's `[repos.<alias>]` TOML tables (or legacy `brokered.<source>.repos` JSONC) join a brokered loophole's scope through the config-change gate, how source tracking, wildcards, workspace containment and terminal escaping work, how the broker receives approved scope (including live apply), and why the retired user-scope `workspaces` form is refused."
---

# Workspace repository-scope widening for brokered loopholes

**Status:** Verified 2026-12-03 against `6a8c2a99e` (graduated from
`docs/design/workspace-widening.md`, built 2026-10-05 and extended with wildcards on 2026-10-16).
MEASURED: all gate, source-tracking, containment, escaping, wildcard, retired-form and broker
unit tests pass across `internal/config`, `internal/brokerscope`, `internal/ghbroker`,
`internal/cli/run` and `internal/cli/check`; end-to-end podman behavior is pinned by
`integration/githubbroker_test.go` (`TestGitHubBrokerAWideningEntryAdmitsARepositoryForOneWorkspace`).
Subsequent landings layered TOML `[repos.<alias>]` (`yolo request repos`,
[`github-write-scopes.md`](../design/github-write-scopes.md) GW-D75), live scope reload
(`yolo config apply` and interactive attach, [`live-config-apply.md`](live-config-apply.md)),
and the `yolo-gh` skill (`packs/github/skills/yolo-gh/SKILL.md`, successor to
`packs/github/briefing/gh.md`) over this foundation; the legacy JSONC `brokered.<source>.repos`
path and every gate, containment and source-tracking invariant remain live.

A brokered loophole (such as `packs/github`'s `github-broker`) limits its host-side calls to
the workspace's approved **repository scope**. That scope is the union of two workspace inputs:
the workspace's own git remotes on the loophole's declared forge host, and any extra
repositories declared in the workspace's own config — written as `[repos.<alias>]` tables in
TOML (`yolo request repos <alias> <host>/<path>`) or as `brokered.<source>.repos` in legacy
JSONC. Both inputs are agent-editable, and both take effect only once a human approves them at
the config-change gate.

| Component | Lives in |
| :--- | :--- |
| Config key validation, retired-form refusal, unbrokered-source warning | `internal/config/brokered.go` |
| Strict single gate read and entry extraction | `internal/config/gateread.go` (`ReadWorkspaceForGate`, `WorkspaceRead.Entry`) |
| Workspace containment via `os.Root` on the open that reads the bytes | `internal/config/wsroot.go` |
| Scope comparison, sources record, scope block rendering, `ApprovalRecordFiles` | `internal/config/scopeapproval.go` |
| Pattern validation, wildcard matching and plain-language notes, scope file I/O | `internal/brokerscope/file.go` |
| Broker-side scope matching and out-of-scope / account-wide refusal text | `internal/ghbroker/scope.go`, `internal/ghbroker/classify.go` |
| Launch gate, keeper plan `ApprovedScopes`, scope file write and launch line | `internal/cli/run/brokeredscope.go`, `internal/cli/run/preflight.go` |
| Host `yolo check --accept-config-changes` and full retired-form listing | `internal/cli/check/brokeredscope.go`, `internal/cli/check/check.go` |
| Agent-facing `gh` guidance | `packs/github/skills/yolo-gh/SKILL.md` |

**Reads with:** [`config-safety.md`](config-safety.md) (the config-change gate),
[`loophole-system.md`](loophole-system.md#a-brokered-loopholes-repository-scope) (brokered
loophole declarations), [`boundary-broker.md`](../design/boundary-broker.md) (the broker model),
[`github-write-scopes.md`](../design/github-write-scopes.md) (TOML `[repos.<alias>]` and write
grants), and [`live-config-apply.md`](live-config-apply.md) (live scope reload via
`yolo config apply`).

---

## Terms

- **Widening entry** *(design/reference term only)*: a workspace's declared extra repositories
  beyond its git remotes — in TOML, `[repos.<alias>]` tables written by `yolo request repos`; in
  legacy JSONC, the `brokered.<source>.repos` list. Text an agent or user reads names the verb
  or config spelling, never *"widening entry"* ([WW-D13](#WW-D13)).
- **Repository scope**: the set of repositories (and approved whole-segment wildcards) a jail's
  brokered calls may touch.
- **Approval record**: the host-side record of what a human approved for a workspace under
  `paths.ApprovalsDir()`, named by container name and never mounted into any jail:
  - the **config part**, `<container-name>.json`: canonical JSON of the workspace config with
    `brokered` projected out;
  - the **scope part**, `<container-name>.scope.json`: the approved repository list per source;
  - the **sources record**, `<container-name>.scope-sources.json`: where each approved
    repository came from (remote names and workspace-relative files).
  Deleting any one part fails safe: a missing part diffs against none and prompts.
- **Scope block**: the labeled list of repositories added, removed, source-changed and
  unchanged that the gate prints above the config presentation whenever the scope changed.

## Principles

- <a id="WW-P1"></a>**WW-P1. One gate for every workspace input to the scope.** The remotes and
  the workspace's repository entries are both agent-writable, and each reaches the broker only
  through a human's approval at the config-change gate.
- <a id="WW-P2"></a>**WW-P2. The broker gets what this gate approved.** The scope file, and the
  keeper's plan, carry the gate's own in-memory result for each source: the set this gate
  recorded or confirmed. Nothing re-reads a config file or the approval record after the gate.
  No approval means no repositories.
- <a id="WW-P3"></a>**WW-P3. The scope is shown as the scope, legibly.** Each repository is a
  row in the scope block that names where it came from. Legacy `brokered` entries never appear
  as JSON lines in the config diff. Every label the agent could have chosen is escaped before it
  reaches the human's terminal.
- <a id="WW-P4"></a>**WW-P4. Every stop names its next step.** The out-of-scope refusal names the
  command and host approval step, and the retired user-scope form's refusal names the edit to
  make ([happy-path principle](happy-path-principle.md)).

## The workspace entry

### Current TOML spelling and legacy JSONC spelling

In TOML workspace config (`yolo-jail.toml` / `yolo-jail.local.toml`), extra repositories are
declared as `[repos.<alias>]` tables, written with `yolo request repos <alias> <host>/<path>`
(GW-D75):

```toml
[repos.lib]
repo = "github.com/org/lib"

[repos.all]
repo = "github.com/*/*"
```

In legacy JSONC workspace config (`yolo-jail.jsonc` / `yolo-jail.local.jsonc`, or `.json`
fallbacks), the same mechanism is spelled under `brokered.<source>.repos`, where `<source>` is
the loophole manifest's `brokered.source` (`github` for the github pack, so core names no tool;
[WW-D8](#WW-D8)):

```jsonc
{
  "brokered": { "github": { "repos": ["org/lib", "org/docs"] } }
}
```

Both forms feed the same gate, scope part, sources record and scope file.

### Wildcards

An entry may be a **whole-segment wildcard** (`brokerscope.ValidPattern`, [WW-D31](#WW-D31)):

- `*/*` — every repository on the source's host;
- `OWNER/*` — every repository of one owner;
- `*/REPO` — that repository name under any owner.

Partial globs (`org*`, `*/lib*`, a bare `*`) are malformed and refused. Only a workspace entry
takes a wildcard: a git remote cannot be one, and any repository a jail names on a command line
is checked by `brokerscope.ValidRepo`, which refuses wildcards. A wildcard widens which
repositories are in scope; it never admits account-wide commands (such as `gh repo list` or
`gh status`) and does not grant writes by itself. In the scope block and on the launch line, a
wildcard entry is shown with plain words explaining what it admits (`brokerscope.WildcardNote`,
e.g. *"every repository on github.com"*).

### Containment, merging and validation

- **Inside the workspace only** ([WW-D17](#WW-D17), [WW-D25](#WW-D25)). Scope-contributing
  entries (`brokered`, `repos`, `requests`, `scopes`) are accepted only from files whose bytes
  were opened beneath an `os.Root` on the workspace (`internal/config/wsroot.go`). `os.Root`
  follows symlinks that stay inside the workspace and refuses symlinks that leave it or are
  absolute, in the same open that reads the bytes — avoiding any check-then-read TOCTOU race
  against a concurrent agent session. An entry arriving from outside the workspace (through
  `../` in `include_if_found` or an escaping/absolute symlink) is a config error naming the
  file and the include or link that reached it.
- **Unbrokered source warning** ([WW-D22](#WW-D22)). A `brokered.<source>` whose `<source>` no
  selected pack brokers is reported as a warning by host `yolo check` alone (`config.UnbrokeredSourceWarnings`),
  naming the next step. A launch says nothing about it, so a committed entry does not warn
  contributors who do not select that pack. Inside a jail the check is skipped.
- **Merging** ([WW-D10](#WW-D10)). Lists union across the committed file, its includes, the
  local file and its includes. Repositories compare case-insensitively; the first spelling in
  merge order is kept (with a remote's spelling first when a remote also lists it). In JSONC,
  `"repos": null` in a later layer clears the list by the generic merge rule.
- **Duplicate keys in one JSONC file** ([WW-D24](#WW-D24)). Writing `brokered`, `<source>` or
  `repos` twice in one workspace file is a config error naming the file and key, because the
  decoder would otherwise keep only the last object silently.
- **Malformed elements**. A host prefix in JSONC `repos`, a URL, one or three segments, a
  non-string, or a partial wildcard is a config error located at the element's file and line.
  Both `yolo config check` / `yolo check --no-build` and launches/attaches refuse it; the reader
  also skips bad elements as defense in depth.

### Refused shapes

| Written | Where | Result |
| :--- | :--- | :--- |
| `brokered.<source>.repos` | user config, its includes, `--user-layer` | Error on the host naming the workspace files (warning in a jail with the host-fix suffix) ([WW-D9](#WW-D9)) |
| `brokered.<source>.workspaces` | any scope | Retired old form; machine-wide host error ([The retired user-scope form](#the-retired-user-scope-form)) |
| `brokered.<source>.sets` | any scope | Unknown key until permission sets are built; user-scope-only when built ([WW-D14](#WW-D14)) |
| `brokered` | per-workspace host file | Refused (that file holds `workspace` and `loopholes` alone) |
| `brokered` / `repos` / `requests` / `scopes` | file outside the workspace (include or symlink) | Config error naming the file ([WW-D17](#WW-D17)) |
| `brokered`, `<source>` or `repos` written twice | one JSONC workspace file | Config error naming the file and key ([WW-D24](#WW-D24)) |

## The config-change gate and sources record

```mermaid
flowchart LR
  R["remotes<br/>.git/config"] --> S
  E["workspace entry<br/>[repos.<alias>] / brokered.<source>.repos"] --> S
  S["current scope<br/>(union, with sources)"] --> C{"same set and<br/>same sources?"}
  C -->|yes| F["scope file:<br/>this gate's result"]
  C -->|no| B["scope block and count,<br/>then y/N"]
  B -->|y| W["record scope part<br/>and sources"] --> F
  B -->|N or no terminal| X["nothing recorded,<br/>launch exits"]
```

- **Trigger.** Runs at every fresh launch that starts a brokered loophole (by the same
  predicate the spawn uses, `loopholes.Set.BrokeredToStart`), in host `yolo config apply`, at
  an interactive attach, and in host `yolo check --accept-config-changes`. Where no broker
  starts, the entry is inert and nothing prompts ([WW-D15](#WW-D15)).
- **One strict read** ([WW-D18](#WW-D18)). `config.ReadWorkspaceForGate` reads the workspace
  config once, strictly, with provenance and containment checks, feeding both the config part
  and the scope entry reader for launches and `yolo check --accept-config-changes` alike. Any
  read error refuses the gate naming the file; it never falls back to `{}`.
- **Config part projection** ([WW-D11](#WW-D11), [WW-D15](#WW-D15)). `approvalConfigPart`
  projects `brokered` out of the workspace config before `SnapshotJSON` at every comparison and
  writer, whether or not a broker starts, so `brokered` never appears as raw JSON lines in the
  config diff and turning a broker on or off does not disturb the config part's bytes. A fresh
  workspace whose only key is `brokered` records an empty config part silently and prompts for
  its scope when a broker first starts — within [`OQ-S3`](config-safety.md#oq-s3)'s purpose.
- **Sources record** ([WW-D11](#WW-D11), [WW-D26](#WW-D26), [WW-D32](#WW-D32)).
  `<container-name>.scope-sources.json` sits beside `<container-name>.scope.json` and records
  each approved repository's sources keyed as `remote:<name>` or `file:<workspace-relative path>`
  (`config.remoteSourceKey`). Any change in a repository's source set — including renaming a
  remote or adding a second source for an already-approved repository — is a prompted
  *source changed* row. With no recorded sources for a repository (e.g. an older record),
  current sources are recorded unasked only when the repository set is unchanged and every
  source is a remote; any entry source asks, so deleting the sources record alone fails safe.
  `config.ApprovalRecordFiles` lists all record parts so deletion paths (such as
  `cleanupCaptureWorkspace`) remove every part together ([WW-D27](#WW-D27)).
- **Scope block, count line and escaping** ([WW-D19](#WW-D19), [WW-D20](#WW-D20),
  [WW-D30](#WW-D30)). When the scope changes, the prompt opens with a labeled scope block
  naming the files read, one row per repository with its sources (and old sources for
  *source changed* rows), and a per-source count line directly above the `y/N` question and in
  the non-interactive refusal. Every agent-controlled file label goes through
  `termsafe.Visible` (and `richtext.Escape` where printed through markup), and launch / `yolo check`
  config errors and warnings pass through `termsafe.VisibleLines`.
- **Flag paths** ([WW-D20](#WW-D20)). Both non-interactive `--accept-config-changes` and host
  `yolo check --accept-config-changes` print the scope block and count line before recording.
- **Declining.** Answering `N` records nothing and exits. When an entry row changed (added,
  removed or source-changed), the decline lines name the file to edit and the remediation
  (`yolo request repos <alias> <host>/<path>` for TOML, or the authored key).
- **`yolo config drift`** keeps diffing the whole workspace config, so an entry edit reports as
  drift (accurate whenever a broker runs; accepted where no broker runs).

## What the broker receives

- **This gate's in-memory result, and nothing else** ([WW-P2](#WW-P2), [WW-D12](#WW-D12)). The
  scope file is written from the approved set held in memory by the gate that just ran — never
  re-read from disk config or the approval record. On the container arm, the gate's result
  crosses into the keeper plan as `ApprovedScopes` (repositories with already-escaped source
  labels, [WW-D28](#WW-D28)).
- **Fail closed.** A spawn with no approved scope from the gate hands the broker an empty
  scope and says so, reversing [BB-D44](../design/boundary-broker.md#BB-D44)'s 2026-10-01
  revision.
- **Scope file format** (`internal/brokerscope/file.go`). The approved union is written to
  `repos`; `widened` is no longer written (still decoded for backward compatibility). The file
  carries `ConfigFile` and `LocalFile` ([WW-D23](#WW-D23), omitted when empty) and `LiveScope`
  (set when the broker reloads the file per request for `yolo config apply`). The broker never
  reads workspace config or approval records directly.
- **Launch disclosure.** One launch line names each approved repository and its escaped
  sources (plus plain-language wildcard notes), replacing the retired *"scope widened by user
  config"* line.
- **`gh auth status`** prints the flat repository list (or the empty-scope message). The host
  audit log records the repository touched and carries no source field.

## What the agent is told

With TOML config ([`github-write-scopes.md`](../design/github-write-scopes.md) GW-D75),
[`live-config-apply.md`](live-config-apply.md) and the `yolo-gh` skill
([BD-D2](agent-briefings.md#BD-D2)), the live agent-facing texts say:

- **Out-of-scope refusal (`ghbroker.Scope.widenAdvice`, exit 64)** ([WW-D5](#WW-D5)): tells the
  agent to run `yolo request repos <alias> github.com/OWNER/REPO` (which adds a `[repos.<alias>]`
  table in the project's config), run `yolo check --no-build`, and ask the user to run
  `yolo config apply` on the host (when `LiveScope` is true) or restart the jail and approve the
  repository scope at launch (when not). It names no host path and no user config, and states
  that nothing sent through `gh` adds a repository. For workflow-run commands, it also notes
  that the table alone is not a `runs` grant.
- **Empty-scope and account-wide refusals** (`internal/ghbroker/scope.go`, `classify.go`): name
  `[repos.<name>]` rather than *"widening entry"* ([WW-D13](#WW-D13)), and state that no
  `[repos.<name>]` table can add an account-wide command.
- **`yolo-gh` skill (`packs/github/skills/yolo-gh/SKILL.md`)** ([WW-D6](#WW-D6)): instructs the
  agent to run `yolo request repos <alias> github.com/OWNER/REPO`, run `yolo config check`, and
  ask the user to run `yolo config apply` on the host and answer `y` to the repository-scope
  prompt (or restart for an older jail), and explains whole-segment wildcards.
- **`configuring-the-jail` skill**: contrasts host-only loophole controls with workspace
  repository requests and notes that `yolo-jail.local.*` is conventionally untracked rather
  than automatically gitignored by yolo.

## Applying changes: live apply, restart, and backends

- **Live apply** ([`live-config-apply.md`](live-config-apply.md)): `yolo config apply`
  on the host, or an interactive attach (stdin is a TTY), runs the gate and rewrites the
  running broker's scope file; the broker classifies against the updated file on its next call.
  A non-interactive attach does not prompt and prints one line naming `yolo config apply`.
- **Fresh launch / restart**: ending the jail (`yolo stop` or exiting all sessions) and running
  `yolo` runs the gate and starts the broker with the approved scope.
- **`macos-user`**: every invocation is fresh and runs the gate; `yolo config apply` also
  rewrites the scope of sessions already running.
- **Apple Container**: the broker does not run there, so the entry is inert.
- **Nested launches and `yolo host`** ([WW-D16](#WW-D16)): `brokered` stays out of inherited
  user-scope files (`internal/config/inherit.go`) and stays not applicable at `yolo host`
  (`internal/render/configkeys.go`).

## The retired user-scope form

The v0.11.1 user-scope form `brokered.<source>.workspaces.<host-path>.repos` is retired and
refused at every scope ([WW-D2](#WW-D2), [WW-D21](#WW-D21), [WW-D29](#WW-D29)):

- **Machine-wide host error.** Any user config holding `brokered.<source>.workspaces` fails
  host `yolo check`, every launch and every attach until removed.
- **Launch-safe output.** Because launch output is teed into `<workspace>/.yolo/logs/launch.log`
  (readable by the jail), the shared validator (`config.ValidateConfig`) prints the exact move
  edit — targeting the project's local config file, noting yolo does not gitignore it — only
  for the launching workspace and prints only a count for other projects. Host `yolo check`
  prints every project's edit in its own section (`internal/cli/check/brokeredscope.go`), whose
  output is never copied into a workspace.
- **In-jail warning.** Inside a jail, the refusal is a warning naming no edit (the keys are
  host paths), and `yolo check` never prints the full list there.
- **Delivery copies.** Because no user-scope entry exists and workspace entries are confined to
  each workspace ([WW-D17](#WW-D17)), `.yolo/config-assembled.json` carries no other
  workspace's paths or repositories ([WW-D7](#WW-D7), making
  [OQ-BB11](../design/boundary-broker.md#15-decision-ledger) moot).

## Who writes what

| File | Who writes it | Read by |
| :--- | :--- | :--- |
| `yolo-jail.toml` / `yolo-jail.jsonc` (and `.json` fallback) | Human or agent (read-only in jail if covered by `workspace_readonly`) | Config loader, gate and `yolo check` |
| `yolo-jail.local.toml` / `yolo-jail.local.jsonc` (and `.json`) | Human or agent (stays writable in jail even under `workspace_readonly`) | Same loader |
| Workspace-internal `include_if_found` file | Human or agent (unless covered by `workspace_readonly`) | Same loader (confined via `os.Root`) |
| `.git/config` | Human or agent (unless covered by `workspace_readonly`) | `brokerscope.ReadRemotes` at the gate |
| Approval record parts (`<container>.json`, `.scope.json`, `.scope-sources.json`) | Host `yolo` alone (`y`, `--accept-config-changes`, host `yolo check --accept-config-changes`, `yolo config apply`) under `paths.ApprovalsDir()`, never mounted | The gate |
| Per-workspace host file (`~/.config/yolo-jail/workspaces/…`) | Human on the host; not mounted | Loader, merged last |
| User config | Human on the host (jail sees only inherited copy without `brokered`) | Loader and retired-form check |
| Launch scope file (`broker/<source>/scope/<launch-id>.json`) | Host launch / keeper / `yolo config apply` from gate result; workspace `mounts` reaching it are refused ([BB-D26](../design/boundary-broker.md#BB-D26)) | The broker |
| Audit log | The broker; mounted into no jail | `yolo audit` |

## What this does not license

- **Not turning a broker on from the workspace.** Enabling a broker or setting user-level
  ceilings stays on the host; a workspace can only request repositories and grants within the
  user's ceiling, each behind the human's `y`.
- **Not admitting account-wide commands.** Even a `*/*` wildcard only widens repository-scoped
  calls; account-wide commands remain refused ([OQ-BB9](../design/boundary-broker.md#15-decision-ledger)).
- **Not git-ignoring the local config file.** Yolo adds only `.yolo/` to `.gitignore`; users and
  agents must check `git check-ignore` for `yolo-jail.local.*`.
- **Not locking the local config file under `workspace_readonly`.** That file remains writable
  for every key ([RC-D24](config/rulings.md#a-writable-mount-from-a-workspace)); its entries
  still require the human's `y` at the gate.

## Why it's this way

Every ruling and implementation decision from the original design keeps its ID here so code
comments, sibling docs and tests continue to resolve.

| ID | Ruling / Decision | Date | Built |
| :--- | :--- | :--- | :--- |
| <a id="WW-D1"></a>[`WW-D1`](#why-its-this-way) | **Maintainer ruling:** extra repositories are a workspace-config key, honored once a human approves it at the config-change gate. [OQ-BB6](../design/boundary-broker.md#15-decision-ledger) is re-ruled from (a) to (d), and (e) stays not adopted. *"it should not be in the user file because this is just unworkable. So I should be able to give an agent a repo. It will say it doesn't have access. It will add it to the config, and then I will say restart and yes, and then it will have access, whatever that access is."* | 2026-10-05 | `config.ReadWorkspaceForGate` and `config.NewScopeCheck`, read by `run.Options.checkConfigChanges` and `yolo check --accept-config-changes`; pinned by `TestAWorkspaceEntryIsApprovedAtTheGateAndReachesTheBroker` and `TestGitHubBrokerAWideningEntryAdmitsARepositoryForOneWorkspace` |
| <a id="WW-D2"></a>[`WW-D2`](#why-its-this-way) | **Maintainer ruling:** the user-scope form is deleted. The old key is refused, naming where the entry goes now, and the CHANGELOG gets a `### Changed` line naming the one action. *"Yes, all of that sounds right."* | 2026-10-05 | `config.validateBrokeredRetired`, pinned by `TestTheRetiredFormNamesThisProjectsEditAndOnlyCountsTheRest` |
| <a id="WW-D3"></a>[`WW-D3`](#why-its-this-way) | **Maintainer ruling:** the JSONC shape is `brokered.github.repos`, in either workspace file (committed for project needs, local for uncommitted entries); later complemented by TOML `[repos.<alias>]` (GW-D75). | 2026-10-05 | `config.brokeredShapeProblems` and `WorkspaceRead.Entry`, pinned by `TestAWorkspaceEntryIsAcceptedAndEachBadShapeIsRefusedWhereItWasWritten` |
| <a id="WW-D4"></a>[`WW-D4`](#why-its-this-way) | **Maintainer ruling:** the entry is shown in the labeled scope block with its source, never as JSON lines in the config diff. | 2026-10-05 | `config.scopeBlock` and `approvalConfigPart`, pinned by `TestAnEntryIsARowNamingItsFileAndTheGateReturnsWhatItApproved` and `TestTheConfigPartLeavesBrokeredOut` |
| <a id="WW-D5"></a>[`WW-D5`](#why-its-this-way) | **Maintainer ruling:** the out-of-scope refusal names the workspace entry (now `yolo request repos` / `[repos.<alias>]`) and tells the agent to ask for host approval (`yolo config apply` when live scope is enabled, else restart). | 2026-10-05 | `ghbroker.Scope.widenAdvice`, pinned by `TestTheBrokerRunsAnEntrysRepositoryAndNamesTheEntryForAnother` |
| <a id="WW-D6"></a>[`WW-D6`](#why-its-this-way) | **Maintainer ruling:** the briefing tells the agent that after adding the entry it must ask the user to approve/restart. *"the agent should be told if this is added to the config file, then you have to ask the user to restart or whatever."* | 2026-10-05 | Originally `packs/github/briefing/gh.md`, moved to `packs/github/skills/yolo-gh/SKILL.md` by [BD-D2](agent-briefings.md#BD-D2), pinned by `TestTheGitHubPackBriefsEveryAgentOnGHInTheJail`; the `configuring-the-jail` skill line by `TestTheJailSkillTellsTheTruthAboutTheBrokeredKeysAndTheLocalFile` |
| <a id="WW-D7"></a>[`WW-D7`](#why-its-this-way) | *Consequence of WW-D1 and WW-D2:* [OQ-BB11](../design/boundary-broker.md#15-decision-ledger) is moot. With no user-scope entry and workspace containment ([WW-D17](#WW-D17)), `.yolo/config-assembled.json` carries only this workspace's own entry, so no delivery-copy filter is built. | 2026-10-05 | No filter; [WW-D17](#WW-D17) keeps every other workspace's list out |
| <a id="WW-D8"></a>[`WW-D8`](#why-its-this-way) | *Implementation decision:* the ruled `github` key is the manifest's `brokered.source`, so the general JSONC shape is `brokered.<source>.repos` with no path key, and core names no tool. | 2026-10-05 | `config.brokeredReposPath` |
| <a id="WW-D9"></a>[`WW-D9`](#why-its-this-way) | *Implementation decision:* a user-scope `brokered.<source>.repos` is refused as well as the old form (error on host, warning in jail), since a list with no workspace key would widen every workspace. | 2026-10-05 | `config.validateBrokeredUserScope`, pinned by `TestAUserScopeReposListIsRefusedNamingTheWorkspaceFiles` |
| <a id="WW-D10"></a>[`WW-D10`](#why-its-this-way) | *Implementation decision:* the reader takes the workspace config alone, never the merged config: both files, their `.json` spellings, and includes inside the workspace. Lists union, repositories compare without case, first spelling in merge order is kept, and `null` clears the list. | 2026-10-05 | `config.WorkspaceRead.Entry`, pinned by `TestTheGatesReadIsStrictAndItsEntryNamesEachFile` |
| <a id="WW-D11"></a>[`WW-D11`](#why-its-this-way) | *Implementation decision:* the scope part takes the entry in and keeps its flat shape. A sources record beside it, `<container-name>.scope-sources.json`, makes a change of source a prompted row, a remote's rename included ([WW-D32](#WW-D32)). With no recorded sources for a repository, current sources are recorded unasked only when the set is unchanged and every source is a remote; any entry source asks, so deleting the sources record alone fails safe ([BB-D30](../design/boundary-broker.md#BB-D30)). The config part drops `brokered` through one projection outside `SnapshotJSON` at every comparison and writer. | 2026-10-05 | `config.compareScope`, `scopeBlock`, `approvalConfigPart`, pinned by `TestAChangeOfSourceAsks`, `TestASourcesRecordMissingFailsSafe` and `TestTheConfigPartLeavesBrokeredOut` |
| <a id="WW-D12"></a>[`WW-D12`](#why-its-this-way) | *Implementation decision:* the scope file, and the keeper's plan with its sources, come from this gate's in-memory result alone. The entry fails closed too, reversing [BB-D44](../design/boundary-broker.md#BB-D44)'s 2026-10-01 revision. `widened` is no longer written. | 2026-10-05 | `config.ApproveConfigAndScope` and `run.Options.writeScopeFiles`, pinned by `TestNothingAfterTheGateReachesTheScopeFile` and `TestASpawnWithNoApprovedScopeFailsClosed` |
| <a id="WW-D13"></a>[`WW-D13`](#why-its-this-way) | *Implementation decision:* text an agent or user reads names the key or verb, never *"widening entry"*. Core-side text stays source-neutral; only github-pack text writes `github`. Every gate text and the launch line name every source. | 2026-10-05 | Gate, check and broker texts, pinned by `TestEveryAccountWideRefusalNamesANextStep` and `TestClassifyEmptyScopeRunsOnlyScopeFreeReads` |
| <a id="WW-D14"></a>[`WW-D14`](#why-its-this-way) | *Implementation decision:* `brokered` splits by child: `<source>.repos` is workspace scope, and `<source>.sets` stays user scope when built. | 2026-10-05 | `sets` refused as unknown key at every scope until built, pinned by `TestAWorkspaceEntryIsAcceptedAndEachBadShapeIsRefusedWhereItWasWritten` and `TestAUserScopeReposListIsRefusedNamingTheWorkspaceFiles` |
| <a id="WW-D15"></a>[`WW-D15`](#why-its-this-way) | *Implementation decision:* where no broker starts, the entry is inert and nothing asks about it; the first launch that starts the broker asks. A config whose only key is `brokered` records its empty config part silently, within [`OQ-S3`](config-safety.md#oq-s3)'s purpose because nothing in `brokered` takes effect until the scope part's prompt approves it. | 2026-10-05 | Pinned by `TestTheConfigPartLeavesBrokeredOut` and `TestTheGateAsksNothingWhereNoBrokerStarts` |
| <a id="WW-D16"></a>[`WW-D16`](#why-its-this-way) | *Implementation decision:* `brokered` stays out of inherited user-scope files and stays not applicable at `yolo host`. | 2026-10-05 | `internal/config/inherit.go` and `internal/render/configkeys.go`, pinned by `TestBrokeredIsNotApplicableAtTheHost` |
| <a id="WW-D17"></a>[`WW-D17`](#why-its-this-way) | *Implementation decision:* scope-contributing keys are read only from files whose bytes came from inside the workspace, decided on the open that read the bytes beneath an `os.Root` on the workspace (never check-then-read). One from outside is a config error naming the file. | 2026-10-05 | `internal/config/wsroot.go`, pinned by `TestContainmentIsDecidedOnTheOpenThatReadsTheBytes` and `TestABrokeredKeyFromAFileOutsideTheWorkspaceIsRefused` |
| <a id="WW-D18"></a>[`WW-D18`](#why-its-this-way) | *Implementation decision:* the gate reads the workspace config once, strictly, with its sources, feeding both the config part and entry reader. Any read error refuses the gate naming the file rather than falling back to `{}`. | 2026-10-05 | `config.ReadWorkspaceForGate`, pinned by `TestAConfigBrokenAfterTheLaunchsReadRefusesAtTheGate` and `TestTheGatesReadIsStrictAndItsEntryNamesEachFile` |
| <a id="WW-D19"></a>[`WW-D19`](#why-its-this-way) | *Implementation decision:* every file label printed at the gate, by `yolo check`, and on the launch line goes through `termsafe.Visible` (and `richtext.Escape` where printed through markup). | 2026-10-05 | Pinned by `TestAFileLabelIsEscapedEverywhereTheGatePrintsIt`, `TestARecordedFileLabelIsEscapedInASourceChangedRow`, `TestTheDeclineNamesAnAgentChosenFileAsText`, `TestTheGateReadRefusalNamesAnAgentChosenFileAsText` and `TestTheLaunchLineNamesAnAgentChosenFileAsText` |
| <a id="WW-D20"></a>[`WW-D20`](#why-its-this-way) | *Implementation decision:* both flag paths (`--accept-config-changes` and host `yolo check --accept-config-changes`) print the scope block before recording, for remotes as well as entries, after [EW-D33](../design/agent-event-watchers.md#EW-D33). A per-source count line sits directly above the `y/N` question and in the non-interactive refusal. | 2026-10-05 | `config.AcceptedReporter` and `yolo check`, pinned by `TestTheFlagPathShowsTheBlockBeforeRecording` and `TestCheckAcceptShowsAndRecordsTheWorkspaceEntry` |
| <a id="WW-D21"></a>[`WW-D21`](#why-its-this-way) | *Implementation decision:* the retired `workspaces` form is a machine-wide host error. The shared validator always emits the launch-safe form (exact move edit for the launching project into its local file, count only for other projects) so no jail-readable launch log leaks other workspaces; host `yolo check` prints every project's edit from its own section. | 2026-10-05 | Pinned by `TestTheOldFormsLaunchRefusalNamesNoOtherWorkspace` and `TestCheckListsEveryProjectsMoveAndWarnsOfAnUnbrokeredSource` |
| <a id="WW-D22"></a>[`WW-D22`](#why-its-this-way) | *Implementation decision:* a source no selected pack brokers is warned about by host `yolo check` alone and never at a launch. | 2026-10-05 | `config.UnbrokeredSourceWarnings`, pinned by `TestAnUnbrokeredSourceIsTheChecksWarningAndNeverTheLaunchs` and `TestALaunchSaysNothingOfAnEntryNoSelectedPackBrokers` |
| <a id="WW-D23"></a>[`WW-D23`](#why-its-this-way) | *Implementation decision:* the scope file carries `ConfigFile` and `LocalFile` (file names alone, omitted when empty) without bumping the file version. | 2026-10-05 | `brokerscope.File.ConfigFile` and `LocalFile`, pinned by `TestTheBrokerRunsAnEntrysRepositoryAndNamesTheEntryForAnother` and `TestAWorkspaceEntryIsApprovedAtTheGateAndReachesTheBroker` |
| <a id="WW-D24"></a>[`WW-D24`](#why-its-this-way) | *Implementation decision:* a `brokered`, `<source>` or `repos` key written twice in one JSONC workspace config file is a config error naming the file and key (`json5.Index.Locate`). | 2026-10-05 | `config.brokeredWrittenTwiceProblems`, pinned by `TestABrokeredKeyWrittenTwiceInOneFileIsRefused` |
| <a id="WW-D25"></a>[`WW-D25`](#why-its-this-way) | *Implementation decision:* containment is a field on `srcFile.contained`, set on the one open that reads the file; only workspace loads recording sources open `os.Root`. Absolute symlinks count as outside and the refusal suggests a relative link. | 2026-10-05 | `internal/config/wsroot.go`, pinned by `TestContainmentIsDecidedOnTheOpenThatReadsTheBytes` |
| <a id="WW-D26"></a>[`WW-D26`](#why-its-this-way) | *Implementation decision:* the sources record keys a source as `remote:<name>` or `file:<workspace-relative path>` from one function (`config.remoteSourceKey`). Removed or source-changed rows take their old files from the record so the decline names the file an entry was removed from. | 2026-10-05 | `config.remoteSourceKey`, pinned by `TestAChangeOfSourceAsks`, `TestADeclinedEntryNamesTheFileItIsIn` and `TestARemovedEntryNamesTheFileItWasIn` |
| <a id="WW-D27"></a>[`WW-D27`](#why-its-this-way) | *Implementation decision:* `config.ApprovalRecordFiles` is the single list of approval record parts, and `cleanupCaptureWorkspace` deletes through it so every part is removed together. | 2026-10-05 | Pinned by `TestCaptureCleanupRemovesEveryApprovalPart` and `TestRecordApprovalWritesEveryPartAndTheRecordNamesThem` |
| <a id="WW-D28"></a>[`WW-D28`](#why-its-this-way) | *Implementation decision:* the keeper's plan carries `ApprovedScopes` (each approved repository with its already-escaped source labels). Host `yolo check --accept-config-changes` prints the block and count lines above its flat recorded lines. | 2026-10-05 | `run.keeperPlan.ApprovedScopes`, pinned by `TestTheKeepersPlanCarriesTheApprovedScopes` and `TestGitHubBrokerAWideningEntryAdmitsARepositoryForOneWorkspace` |
| <a id="WW-D29"></a>[`WW-D29`](#why-its-this-way) | *Implementation decision:* inside a jail the retired form's refusal is a warning naming no edit, and `yolo check` never prints the full project list there. | 2026-10-05 | Pinned by `TestTheRetiredFormNamesThisProjectsEditAndOnlyCountsTheRest` |
| <a id="WW-D30"></a>[`WW-D30`](#why-its-this-way) | *Implementation decision:* launches and host `yolo check` escape every config error, warning and load error at the printer (`termsafe.VisibleLines`, preserving yolo's own newlines) and escape file labels where they enter located messages (`srcFile.label`). | 2026-10-06 | `run.configMessageText`, check config section, `config.srcFile.label`; pinned by `TestTheLaunchsConfigMessagesPrintTheAgentsTextAsText`, `TestCheckPrintsTheAgentsConfigTextAsText`, `TestABrokeredRefusalNamesAnAgentChosenFileAsText`, `TestALoadRefusalNamesAnAgentChosenFileAsText` and `TestVisibleLines` |
| <a id="WW-D31"></a>[`WW-D31`](#why-its-this-way) | **Maintainer ruling, extending [OQ-BB9](../design/boundary-broker.md#15-decision-ledger):** a `repos` entry may be a whole-segment wildcard (`*/*`, `OWNER/*`, `*/REPO`), so one entry can grant every repository the login reaches. *"I want you to add wildcards for the GitHub grants in JL configs. I want to be able to grant an agent full read-only access to my GitHub account … we don't have to expand the scope of what account access means, but I just want it at least to be all repos."* Partial globs are malformed; account-wide commands remain refused; only workspace entries take wildcards; the gate and launch line explain what a wildcard admits in plain words. | 2026-10-16 | `brokerscope.ValidPattern`, `Admits`, `WildcardNote`, `ghbroker.Scope.Contains`, `brokerscope.ValidateCurrent`; pinned by `TestValidPatternAndAdmits`, `TestValidateCurrentAdmitsUnderAWildcardAndFailsClosedOnAMalformedEntry`, `TestClassifyAWildcardScope`, `TestAWildcardEntryIsARowThatSaysWhatItAdmits` and `TestAWildcardEntryIsApprovedAtTheGateAndReachesTheBroker` |
| <a id="WW-D32"></a><a id="OQ-WW1"></a>[`WW-D32`](#why-its-this-way) ([OQ-WW1](#OQ-WW1)) | *Designer decision (2026-12-02, reversible by the owner).* **(a) — keep remote names in the sources record (`remote:<name>`).** Any change in where a repository comes from — including renaming a remote or adding a second remote for an approved repository — asks once as *source changed* in every workspace where a broker runs. Option (b) (recording remotes by kind alone) would reopen the gap [WW-D11](#WW-D11) closes: a human removing `origin` while a second agent-added remote keeps the repository in scope unseen. Reversible by the owner by changing `config.remoteSourceKey` alone, with no record-format change. | 2026-12-02 | `config.remoteSourceKey` in `internal/config/scopeapproval.go`, pinned by `TestAChangeOfSourceAsks` |
