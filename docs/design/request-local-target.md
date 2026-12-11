---
title: "Support --local on every config-writing yolo request form"
date: 2026-12-11
status: accepted
stage: DECIDED
next: "Build --local support across all config-writing yolo request forms, refuse --local/--ask on working-set, and update requestUsage and editing.md"
depends-on:
  - github-write-scopes.md
tags: [design, cli, config, request, local, toml]
summary: "Allow --local on every config-writing form of yolo request so workspace-local grants write to yolo-jail.local.toml uniformly, keep --ask restricted to GitHub write cells, and refuse both flags on yolo request github working-set because it files a live broker request and writes no config file."
---

# Support `--local` on every config-writing `yolo request` form

**Status:** 2026-12-11. Nothing built. Verified against `097d21fba`.

> **In short.** Every config-writing form of `yolo request` should honor `--local` by targeting `yolo-jail.local.toml` through `config.EditTargetLocal`, while `--ask` stays restricted to GitHub write cells and `yolo request github working-set` refuses both flags because it writes no config file.

**Why it matters.** `yolo-jail.toml` already tells contributors to keep machine-local requests (`git push`, GitHub workflow runs, the journal) in git-ignored `yolo-jail.local.toml`, and [`github-write-scopes.md` §5](github-write-scopes.md#5-every-stop-names-its-next-step) already prints `yolo request repos.dotfiles.github runs sync.yml --local`, yet `yolo request` currently refuses `--local` on those exact forms.

**Needs your ruling:** None. All decisions below are designer decisions (reversible by the owner) grounded in the existing `configedit` and `yolo request` contracts.

**Reads with:** [`github-write-scopes.md`](github-write-scopes.md) (write cells, named repositories, and the hand-over request), [`editing.md`](../reference/config/editing.md#the-commands) (config-writing verb contract and target selection).

---

## 1. Problem

`yolo request` already parses `--local` at the top of `requestRunIn` in `internal/cli/request.go` and already honors it via `config.EditTargetChoice{Kind: config.EditTargetLocal}` on four config-writing forms:

1. `yolo request repos <alias> <host>/<path> --local` (`requestReposDeclare` in `internal/cli/requestrepos.go`)
2. `yolo request repos.<alias> <git-capability> [resource] --local` (`requestGitLine` in `internal/cli/requestrepos.go`)
3. `yolo request github <table>.<cell> [--ask] --local` (`requestCell` in `internal/cli/githubcells.go`)
4. `yolo request repos.<alias>.github <table>.<cell> [--ask] --local` (`requestCell` in `internal/cli/githubcells.go`)

However, three config-writing forms currently refuse `--local` and hardcode `config.EditTargetProject`:

- **Unqualified broker capabilities** (`requestRunIn` and `requestWriteEdit` in `internal/cli/request.go`): `yolo request git push main --local`, `yolo request git new_branches --local`, `yolo request github create_pr --local`, `yolo request github runs nightly.yml --local`. These fail with exit `2` and the refusal ``yolo request: --local applies to `yolo request repos` and a GitHub cell only.``
- **Grant-declaring loophole packs** (`requestRunIn`, `requestLoopholeKind`, and `requestAppendValues` in `internal/cli/request.go`): `yolo request journal read --local`, `yolo request host-processes view postgres --local`. These hit the same `--local` refusal in `requestRunIn` and hardcode `config.EditTargetProject` downstream.
- **Named-repository non-cell broker capabilities** (`requestReposNamed` in `internal/cli/requestrepos.go`): `yolo request repos.<alias>.github runs deploy.yml --local` (already shown as an example in [`github-write-scopes.md` §5](github-write-scopes.md#5-every-stop-names-its-next-step)). This fails with exit `2` because `requestReposNamed` checks `local || ask` together.

Meanwhile, `yolo request github working-set <item>` (`requestRunIn` dispatching to `requestWorkingSet` in `internal/cli/githubworkingset.go`) files a live broker request and writes no config file ([GW-D47](github-write-scopes.md#GW-D47)), yet currently returns before checking `local` or `ask`, silently ignoring both flags.

## 2. Design

### 2.1 `--local` on every config-writing form

Per [RL-D1](#RL-D1), every config-writing form of `yolo request` accepts `--local` and selects `config.EditTargetChoice{Kind: config.EditTargetLocal}` when set, or `config.EditTargetChoice{Kind: config.EditTargetProject}` when omitted:

| Form | Handler | Target with `--local` |
| :--- | :--- | :--- |
| `yolo request <source> <capability> [resource] [--local]` | `requestRunIn` -> `requestWriteEdit` | `yolo-jail.local.toml` (`EditTargetLocal`) |
| `yolo request <pack> <kind> [value...] [--local]` | `requestLoopholeKind`, `requestAppendValues` | `yolo-jail.local.toml` (`EditTargetLocal`) |
| `yolo request repos.<alias>.<broker> <capability> [resource] [--local]` | `requestReposNamed` -> `requestWriteEdit` | `yolo-jail.local.toml` (`EditTargetLocal`) |
| `yolo request repos <alias> <host>/<path> [--local]` | `requestReposDeclare` (already supported) | `yolo-jail.local.toml` (`EditTargetLocal`) |
| `yolo request repos.<alias> <git-capability> [resource] [--local]` | `requestGitLine` (already supported) | `yolo-jail.local.toml` (`EditTargetLocal`) |
| `yolo request github <table>.<cell> [--ask] [--local]` | `requestCell` (already supported) | `yolo-jail.local.toml` (`EditTargetLocal`) |
| `yolo request repos.<alias>.github <table>.<cell> [--ask] [--local]` | `requestCell` (already supported) | `yolo-jail.local.toml` (`EditTargetLocal`) |

Target resolution continues to go through `configedit.ResolveTarget`, which creates `yolo-jail.local.toml` on a real write when absent and never creates it on `--dry-run` ([`editing.md`](../reference/config/editing.md#which-file-a-generic-edit-writes)).

**Alternatives rejected:**

- **Allow `--local` only on `yolo request git` subcommands:** Rejected. `yolo-jail.toml` already directs contributors to put machine-local GitHub workflow runs and journal requests in `yolo-jail.local.toml`, and [`github-write-scopes.md` §5](github-write-scopes.md#5-every-stop-names-its-next-step) already prints `yolo request repos.dotfiles.github runs sync.yml --local`. Restricting `--local` to `git` would leave the other config-writing forms contradicting the documented contract.
- **Tell users to use `yolo config set|add --local` instead of `yolo request --local`:** Rejected. `yolo config` is a raw key editor and skips capability validation, standing-grant checks, ceiling-skip reporting, `jailhistory` recording, and `yolo config apply` / `yolo allow` next-step guidance.
- **Default `yolo request` to `yolo-jail.local.toml` without a flag:** Rejected. Project-shared requests belong in committed `yolo-jail.toml` by default, and `--local` is the established opt-in across `yolo config` and the four `yolo request` forms that already honor it ([`editing.md`](../reference/config/editing.md#which-file-a-generic-edit-writes)).

### 2.2 Flag restrictions

Per [RL-D2](#RL-D2):

- **`--ask` stays restricted to GitHub write cells** (`<table>.<cell>`, unqualified or under `repos.<alias>.github`), refusing every other form with exit `2` and naming a cell example ([GW-D46](github-write-scopes.md#GW-D46)). *Rejected alternative:* accepting `--ask` on non-cell broker capabilities or loophole packs — rejected because those keys carry boolean or list grants with no `"ask"` schema value, and [GW-D46](github-write-scopes.md#GW-D46) scopes `--ask` to write cells.
- **`yolo request github working-set <item>` refuses `--local` and `--ask` with exit `2`** before dispatching to `requestWorkingSet`. Because a hand-over request files a live broker request and writes no config file ([GW-D47](github-write-scopes.md#GW-D47)), silently ignoring either flag is misleading; the refusal states that `working-set` writes no config file and names the command without `--local` or `--ask`. *Rejected alternative:* continuing to silently ignore `--local` and `--ask` on `working-set` — rejected because silently accepting an inert flag misleads callers into thinking a local config file was edited or an ask policy was recorded.

### 2.3 Preserved semantics and documentation

Per [RL-D3](#RL-D3):

- `--dry-run`, `requestReportStanding`, `requestConvertFirst`, post-write `yolo check`, ceiling/skip reporting, `jailhistory` events, and `requestApprovalLine` keep their existing behavior when `--local` is passed. *Rejected alternative:* skipping post-write `yolo check` or `requestApprovalLine` for `--local` writes — rejected because `yolo-jail.local.toml` is validated and approved through the same `yolo check` and `yolo config apply` gate as `yolo-jail.toml`.
- Update `requestUsage` in `internal/cli/request.go` so `[--local]` appears on all config-writing forms.
- Update the command table in [`editing.md`](../reference/config/editing.md#the-commands) so `[--local]` is documented on `yolo request` forms uniformly.

## 3. Non-goals

- No change to config layering, merge semantics, or approval-gate behavior for `yolo-jail.local.toml`.
- No change to `yolo allow` (which writes user config only) or `yolo config set|add|unset` (which already supports `--local`).
- No change to `.gitignore` or `.git/info/exclude` (per [`editing.md`](../reference/config/editing.md#what-editing-is-not)).

## 4. Verification

Observable outcomes for the build:

- `yolo request git push main --local --dry-run` succeeds and previews the hunk targeting `yolo-jail.local.toml` without creating the file.
- `yolo request git push <branch> --local` and `yolo request git new_branches --local` write to `yolo-jail.local.toml` (leaving `yolo-jail.toml` untouched).
- `yolo request` with `--local` also writes to `yolo-jail.local.toml` for grant-declaring loophole packs (such as `journal` / `host-processes`) and named-repository non-cell broker capabilities (`repos.<alias>.github <capability>`).
- `--ask` on non-cell forms continues to exit `2`.
- `yolo request github working-set <item>` with `--local` or `--ask` exits `2` with a next-step refusal.

## Open Questions

None. All settled decisions are recorded in the [Decision Ledger](#decision-ledger).

## Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="RL-D1"></a>RL-D1 | Honor `--local` via `config.EditTargetLocal` on every config-writing `yolo request` form: unqualified broker capabilities, grant-declaring loophole packs, and named-repository non-cell broker capabilities, matching the four forms that already support `--local`. Rejected: limiting `--local` to `git` subcommands alone (leaves documented GitHub/journal/named-repo examples broken), routing through `yolo config --local` (loses validation, ceiling checks, and approval guidance), or defaulting to `yolo-jail.local.toml` (breaks shared-project default). Designer decision grounded in `yolo-jail.toml` and [`editing.md`](../reference/config/editing.md#which-file-a-generic-edit-writes) (reversible by the owner). | 2026-12-11 | [§2.1](#21---local-on-every-config-writing-form) | no |
| <a id="RL-D2"></a>RL-D2 | Keep `--ask` restricted to GitHub cells (`<table>.<cell>`) with exit `2` elsewhere, and refuse `--local` and `--ask` on `yolo request github working-set <item>` with exit `2` because `working-set` files a live broker request and writes no config file. Rejected: allowing `--ask` on non-cell grants (no `"ask"` schema value) or silently ignoring `--local`/`--ask` on `working-set` (misleads callers). Designer decision consistent with [GW-D46](github-write-scopes.md#GW-D46) and [GW-D47](github-write-scopes.md#GW-D47) (reversible by the owner). | 2026-12-11 | [§2.2](#22-flag-restrictions) | no |
| <a id="RL-D3"></a>RL-D3 | Keep `--dry-run`, `requestReportStanding`, `requestConvertFirst`, post-write `yolo check`, ceiling/skip reporting, `jailhistory`, and `requestApprovalLine` semantics unchanged for `--local`; update `requestUsage` and [`editing.md`](../reference/config/editing.md#the-commands) to reflect `[--local]` on all config-writing forms. Rejected: skipping post-write `yolo check` or approval guidance for `--local` writes (`yolo-jail.local.toml` uses the same validation and approval gate). Designer decision following existing `configedit` and `yolo request` contracts (reversible by the owner). | 2026-12-11 | [§2.3](#23-preserved-semantics-and-documentation) | no |
