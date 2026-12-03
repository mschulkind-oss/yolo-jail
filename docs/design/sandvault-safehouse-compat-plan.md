---
title: "SandVault and Safehouse import: build hand-off"
date: 2026-12-03
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Tasks 1–5 (detector and translator, imported user layer and required source locks, yolo import, yolo try and empty-packs pointer, integration tests and docs)"
depends-on:
  - sandvault-safehouse-compat.md
tags: [plan, sandvault, safehouse, import, compatibility]
summary: "Tree-grounded implementation hand-off for docs/design/sandvault-safehouse-compat.md: read-only detector and pure translator, .imported.toml user-layer integration and required source locks, yolo import, yolo try with packless-launch pointer, and integration tests plus docs."
---

# SandVault and Safehouse import: build hand-off

**Design stamped at:** e9a22c175ccaa17281b5b00804affec09aab1256

**Written against:** `d6e0b8df6ca21b48964d63b49eb354580e725f5e`, 2026-12-03. Planning only; no
runtime code changed by this document. **Design:**
[`sandvault-safehouse-compat.md`](sandvault-safehouse-compat.md) (all rulings settled:
[`OQ-NB4`](sandvault-safehouse-compat.md#11-decision-ledger) by standing rulings and
[`NB-D1`](sandvault-safehouse-compat.md#NB-D1)–[`NB-D23`](sandvault-safehouse-compat.md#NB-D23)
as designer decisions reversible by the owner).

**Precedence:** the design wins on behavior; the tree wins on cosmetic fact; this plan is advice
and is first to be wrong. Never twist code to match an overtaken plan. Stop and report without
committing if a named seam disappears, a proposed red test is not red for the stated reason,
someone else's file is dirty, a fix crosses a task's fence, or an out-of-scope gate fails.

## Map

| Path | Task | Change |
| :--- | :--- | :--- |
| `internal/compat/` (new: `detect.go`, `xargs.go`, `trust.go`, `sandvault.go`, `safehouse.go`, `translate.go`, `report.go`, `*_test.go`) | 1 | Read-only detector (no execution of `sv`/`safehouse`, injectable `dscl`/fs/env), `xargs -n1` quoting for `SANDVAULT_ARGS`, Safehouse ordered trust precedence, version-stamped mapping tables, pure translator producing config fragment + required source locks + trial-only env grants + disclosure/gap report. |
| `internal/config/importedfile.go` (new), `internal/config/importedfile_test.go` (new) | 2 | `.imported.toml` path helper reusing `WorkspaceFilePath` stem (`resolveWorkspaceForFile`), strict schema (`workspace`, `[imported]`, `packs`, `mounts`, `env.files`, `workspace_readonly`, `setup`), workspace-match check, and required-lock extraction. |
| `internal/config/userlayer.go`, `internal/config/load.go`, `internal/config/packs.go`, `internal/config/workspacepacks.go`, `internal/config/mounts.go`, `internal/config/validate.go` | 2 | Explicit jail/inspection-context user-layer loading for `.imported.toml` and trial in-memory layer at `--user-layer` precedence; `LoadPacks`/`LoadEffectivePacks`/`LoadRWMounts`/`validateMountScope` coverage; exclusion from `LoadConfigWithoutWorkspaceFile*`, `yolo host --`, and `yolo host apply`; post-composition required source lock union. |
| `internal/cli/run/mounts.go`, `internal/cli/run/ctxmounts.go`, `internal/cli/run/run.go`, `internal/cli/configdrift.go`, `internal/cli/configwhy.go`, `internal/cli/check/` | 2 | Enforce required source locks strictly (refuse missing/escaping target or `roBindsUnsupported`, never warn-and-skip); wire imported-layer inspection into `yolo check`, `yolo config dump`, `yolo config why`; disclose imported file on launch (`NB-D10`); refuse Seatbelt setups (`seatbelt-self`, `seatbelt-yolo-account`). |
| `internal/cli/import.go` (new), `internal/cli/import_test.go` (new), `internal/cli/dispatch.go`, `internal/cli/help.go` | 3 | `yolo import sandvault|safehouse`, `--setup`, `--dry-run`, `--replace`, `--remove`, `--global`, `--trust-workdir-config`, `--without-profile`; host-only and workspace-scope guards; Seatbelt and Apple Container `< 1.1.0` preflight refusals; atomic write and diff on overwrite or changed source. |
| `internal/cli/try.go` (new), `internal/cli/try_test.go` (new), `internal/cli/dispatch.go`, `internal/cli/help.go`, `internal/cli/run/run.go`, `internal/cli/run/assemble.go`, `internal/cli/run/nopacks_test.go`, `internal/cli/run/trial_test.go` (new) | 4 | `yolo try sandvault|safehouse` running the translated in-memory user layer + trial-only `--env-pass` launch grants without writing config; running-jail / existing-import / Seatbelt / policy-only refusals; environment-first disclosure block with `.yolo/` undo line; plain-launch attach notice for a running trial jail; `(*Options).warnIfNoPacks` host-only detection pointer. |
| `integration/compat_import_try_test.go` (new), `userguide/guides/migrating-from-sandvault-and-safehouse.md` (new), `userguide/README.md`, `docs/reference/config/README.md`, `docs/design/sandvault-safehouse-compat.md` | 5 | Offline container integration tests for `yolo try`, `yolo import`, required source lock enforcement against legacy `null`/`[]`, and `--remove`; environment-first user guide with [§7](sandvault-safehouse-compat.md#7-per-backend-support) backend table; reference links and design ledger status update. |

## Reuse and engineering choices

- **Single-file read-only grants (checked against the tree):** in `internal/cli/run/ctxmounts.go`,
  `configCtxMounts` checks `fileExists(source)` (accepting both files and directories) and emits
  `-v source:dest:ro` via `bindArg()`, and `internal/config/mounts.go` admits single-file
  read-only `mounts` entries on container setups (`podman-self` and `apple-container-self`).
  Because Seatbelt setups are declined in this design (`NB-D21`, [§7](sandvault-safehouse-compat.md#7-per-backend-support)), single-file read-only
  grants (such as Safehouse's `--add-dirs-ro=~/.gitignore`) translate directly to read-only
  `mounts` entries at `/ctx/<basename>` (`NB-D18`); `host_files` is only needed if a future
  backend cannot bind single files.
- **Per-workspace `.imported.toml` stem and resolver:** reuse `resolveWorkspaceForFile` and
  `workspaceFileSlug` in `internal/config/workspacefile.go` so `<slug>-<12-hex-sha256>.imported.toml`
  under `paths.WorkspaceFilesDir()` shares the exact canonicalization (symlink resolution and
  case-insensitive canonical case) as `config.WorkspaceFilePath(workspace)`.
- **Explicit jail/inspection context, not ambient user-scope loading (`NB-D14`):** `loadUserScopeConfig`
  in `internal/config/userlayer.go` is called by host-notch readers as well as jail/inspection
  readers. Do not auto-merge `.imported.toml` inside every `loadUserScopeConfig` call. Instead,
  pass an explicit workspace/imported-layer context for jail launches (`internal/cli/run`),
  `yolo check`, `yolo config dump`, `yolo config why`, and their `LoadPacks`/`LoadEffectivePacks`,
  `LoadRWMounts`, and `validateMountScope` calls. Leave `LoadConfigWithoutWorkspaceFile*`,
  `yolo host --`, and `yolo host apply` completely excluded.
- **Trial in-memory layer uses the same reader (`NB-D1`, `NB-D16`):** feed the trial's translated
  TOML bytes into the exact same jail/inspection user-layer mechanism at `--user-layer` precedence
  rather than building a second config-merge path. Keep it absent from nested inherited scope and
  host-notch readers.
- **Required source locks are post-composition (`NB-D17`):** `mergeConfigTables`
  (`internal/config/load.go`) still lets a legacy JSONC `null` erase `workspace_readonly`,
  `validateWorkspaceReadonly` (`internal/config/validate.go`) accepts `nil`, and
  `workspaceReadonlyMountArgs` (`internal/cli/run/mounts.go`) warns and skips on missing/escaping
  targets or `roBindsUnsupported(rt)`. Carry required lock targets separately from the translator
  result (trial) or `[imported]` provenance (import preflight and later imported launches), union
  them into effective `workspace_readonly` after all workspace/local/include composition, and
  refuse (never warn-and-skip) if any required target is missing, escapes the workspace, or
  cannot be enforced (`roBindsUnsupported(rt)` using `acROBindsFloor = "1.1.0"` in
  `internal/cli/run/backendcaps.go`).
- **Empty-packs pointer (`NB-D20`):** `(*Options).warnIfNoPacks` (`internal/cli/run/run.go`)
  already calls `config.LoadEffectivePacks(o.Workspace, ...)` and prints `config.NoPacksMessage`
  and `config.NoPacksGuidance`. Add the read-only host-only detection pointer right beside
  `config.NoPacksGuidance` (skip when `o.inContainer()`, never block or fail when nothing or only
  a partial SandVault setup is detected).
- **Version reading (`NB-D3`):** read `readonly VERSION="..."` from `sv` (via `PATH` or Homebrew
  prefix `/opt/homebrew/opt/sandvault/...`) and the bootstrap version constant from Safehouse's
  script as plain text; never execute either binary.

## Traps and gates

- **Never execute `sv`, `safehouse`, or shell rc files (`P2`):** all detector and translator tests
  use fake filesystem trees, fake env maps, and an injected `dscl` reader — never a real macOS
  account or real `sv`/`safehouse` binary.
- **Seatbelt setup refusal happens before any write or launch ([§7](sandvault-safehouse-compat.md#7-per-backend-support), `NB-D21`):** refuse
  `--setup seatbelt-self`, `--setup seatbelt-yolo-account`, and config-selected Seatbelt setups
  even when Seatbelt preflight would pass. Never add ACLs to SandVault's tree or accept a copied
  workspace outside `/Users/Shared/sv-$USER`.
- **Policy-only argv ([§4.4](sandvault-safehouse-compat.md#44-safehouse-trust-is-a-precedence-rule-not-an-or), `NB-D15`):** `--stdout` before the wrapped command refuses before
  any launch or import write, naming `yolo import safehouse --dry-run -- <remaining args>`;
  `--stdout` after the first positional command is the command's argument, not Safehouse's flag.
  A copied policy-only list with no wrapped command refuses `yolo try` and refuses writing in
  `yolo import` (allowed in `yolo import safehouse --dry-run`). `--explain` alone is not
  policy-only.
- **Safehouse trust precedence ([§4.4](sandvault-safehouse-compat.md#44-safehouse-trust-is-a-precedence-rule-not-an-or), `NB-D5`):** test every branch — explicit false overriding
  a stored `trusted-workdirs` entry; empty, mixed-case, and whitespace-padded booleans; effective
  invalid `SAFEHOUSE_TRUST_WORKDIR_CONFIG` refusing (never continuing untrusted); higher-priority
  CLI bypassing env; conflicting `--always-trust-workdir-config=true` +
  `--trust-workdir-config=false` refusing; and `--always-trust-workdir-config=false` ignoring
  stored trust for this run without writing Safehouse's file.
- **No silent overwrites or secret writes (`NB-D7`, `NB-D12`, `NB-D22`):** no env var values
  ever enter `.imported.toml`; `--env=FILE` with `$`-expansion, command substitution, or reserved
  names (`PATH`, `HOME`, `SHELL`, `USER`, `YOLO_*`) refuses naming the offending lines;
  `--env-pass` / `SAFEHOUSE_ENV_PASS` passes non-reserved set variables on trials only (disclosed
  by name without values) and is `not mirrored` on import.
- **Common build gates:** caller-driven red tests first; targeted `go test -short -timeout 120s`;
  `just format`; `just build-dev-bundle` and nested smoke from a throwaway workspace for
  `internal/`/`cmd/` logic; `just check-ci` at combined-tree landing.

## Tasks

### Task 1: Read-only detector and pure SandVault/Safehouse translator

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Creates:** `internal/compat/`
- **Paths:** `internal/compat/`
- **Verify:** `go test -short -timeout 120s ./internal/compat`
- **Criteria:**
  - **c1:** Read-only detector identifies SandVault (install marker + injected `dscl` account + `/Users/Shared/sv-$USER`, partial states, text-only `sv` version read) and Safehouse (`SAFEHOUSE_*`, `.safehouse`, `trusted-workdirs`, `-- <args>`, text-only script version read) without ever executing `sv`, `safehouse`, or shell files (`P2`, `NB-D3`).
  - **c2:** `SANDVAULT_ARGS` splits with `xargs -n1`-compatible single/double/backslash quoting (`NB-D11`), and Safehouse argv parsing enforces flag termination at `--`/first positional, `NAME=VALUE` reporting, `--stdout`/no-command policy-only refusals (`--stdout` after command stays a command arg; `--explain` alone is allowed), and strict `.safehouse` grammar (`NB-D15`).
  - **c3:** Safehouse trust resolution implements the exact 5-step precedence in [§4.4](sandvault-safehouse-compat.md#44-safehouse-trust-is-a-precedence-rule-not-an-or) (`NB-D5`), including whitespace/case-insensitive booleans, explicit false beating stored trust, effective invalid `SAFEHOUSE_TRUST_WORKDIR_CONFIG` refusing, CLI bypass of env, true/false conflict refusal, and `--always-trust-workdir-config=false` ignoring stored trust without writing Safehouse's file.
  - **c4:** Pure translator (`P1`, `NB-D1`) produces the canonical config fragment (`packs`, `mounts` with `/ctx/<basename>` deduplication per `NB-D18`, `env.files` with `NB-D12` validation, `workspace_readonly`), required source lock targets and SHA-256 hashes (`NB-D17`), trial-only `--env-pass` launch grants (`NB-D22`), skip-permission flag stripping (`NB-D6`), `.sb` `(deny` refusal + `--without-profile` (`NB-D19`), and version-stamped mapping/unknown reports across all five disclosure kinds (`NB-D8`, `P4`, `P5`).
  - **c5:** Table-driven unit tests using fake trees and fake `dscl` pass under `go test -short -timeout 120s ./internal/compat`.

- **Tests first:** add red-first tests in `internal/compat/` for `xargs` quoting (from `sv` README examples), full [§4.4](sandvault-safehouse-compat.md#44-safehouse-trust-is-a-precedence-rule-not-an-or) trust precedence matrix, policy-only `--stdout`/no-command vs `--explain`, `--env=FILE` expansion/reserved refusal, `--env-pass` trial-only reserved/unset handling, `.sb` `(deny` refusal + `--without-profile`, `/ctx/<basename>` dedup, and SandVault/Safehouse fixture detection + translation.
- **Change:** implement `internal/compat/` (`detect.go`, `xargs.go`, `trust.go`, `sandvault.go`, `safehouse.go`, `translate.go`, `report.go`).
- **Fence:** new `internal/compat/` package only; no CLI or config loader edits yet.

### Task 2: Per-workspace `.imported.toml` user layer, in-memory trial layer, and required source locks

- **Seat:** build
- **After:** 1
- **Waits on questions:** none
- **Creates:** `internal/config/importedfile.go`, `internal/config/importedfile_test.go`
- **Paths:** `internal/config/importedfile.go`, `internal/config/userlayer.go`, `internal/config/load.go`, `internal/config/packs.go`, `internal/config/workspacepacks.go`, `internal/config/mounts.go`, `internal/config/validate.go`, `internal/cli/run/mounts.go`, `internal/cli/run/ctxmounts.go`, `internal/cli/run/run.go`, `internal/cli/configdrift.go`, `internal/cli/configwhy.go`, `internal/cli/check/`
- **Verify:** `go test -short -timeout 120s ./internal/config ./internal/cli/run ./internal/cli ./internal/cli/check`
- **Criteria:**
  - **c1:** `.imported.toml` reuses `WorkspaceFilePath`'s stem and `resolveWorkspaceForFile` resolver (`<slug>-<12-hex>.imported.toml`), accepts only `workspace`, `[imported]` provenance, `packs`, `mounts`, `env.files`, `workspace_readonly`, and `setup`, refuses unknown keys with a next step, and ignores workspace-mismatch files with a warning (`NB-D2`).
  - **c2:** Explicit jail/inspection-context loading merges `.imported.toml` (and the trial's in-memory layer via the same reader) at `--user-layer` precedence across `LoadConfig`/`LoadReadableConfig`, `LoadPacks`/`LoadEffectivePacks`, `LoadRWMounts`, `validateMountScope` (user-scope provenance for imported RW mounts), `yolo check`, `yolo config dump`, and `yolo config why`, dropping and naming exact duplicates (`NB-D14`).
  - **c3:** `LoadConfigWithoutWorkspaceFile*` (nested inherited scope), `yolo host --`, and `yolo host apply` do not consume `.imported.toml` or the trial in-memory layer, verified by dedicated exclusion tests (`NB-D14`, [§5](sandvault-safehouse-compat.md#5-the-import), [§8](sandvault-safehouse-compat.md#8-non-goals)).
  - **c4:** Required source locks from translator output or `[imported]` provenance are unioned into effective `workspace_readonly` after all workspace/local/include composition (surviving legacy JSONC `null` and `[]`), and missing/escaping targets or `roBindsUnsupported` (including Apple Container `< 1.1.0` or unknown version) refuse before launching, never warn and skip (`NB-D17`, `P7`).
  - **c5:** Every launch reading `.imported.toml` prints a one-line disclosure naming the file and source tool (`NB-D10`) and refuses `seatbelt-self` / `seatbelt-yolo-account` (`NB-D21`, [§7](sandvault-safehouse-compat.md#7-per-backend-support)); each supported production call site has a test that fails if deleted.

- **Tests first:** add red-first tests covering `.imported.toml` schema/mismatch, call-site tests for `LoadPacks`, `LoadRWMounts`, `validateMountScope`, `yolo check`, `yolo config dump`, `yolo config why`, exclusion tests for `LoadConfigWithoutWorkspaceFile*`, `yolo host --`, and `yolo host apply`, and production-path lock tests with legacy JSONC `null`, `[]`, escaping/missing targets, and Apple Container `< 1.1.0`/unknown version.
- **Change:** add `internal/config/importedfile.go` and thread explicit jail/inspection imported-layer + required-lock handling through `internal/config/`, `internal/cli/run/`, `internal/cli/`, and `internal/cli/check/`.
- **Fence:** no `yolo import` or `yolo try` subcommand wiring yet.

### Task 3: `yolo import` subcommand

- **Seat:** build
- **After:** 1, 2
- **Waits on questions:** none
- **Creates:** `internal/cli/import.go`, `internal/cli/import_test.go`
- **Paths:** `internal/cli/import.go`, `internal/cli/import_test.go`, `internal/cli/dispatch.go`, `internal/cli/help.go`
- **Verify:** `go test -short -timeout 120s ./internal/cli`
- **Criteria:**
  - **c1:** `yolo import sandvault [--setup <name>] [--dry-run] [--replace]`, `yolo import safehouse [--trust-workdir-config] [--without-profile FILE] [--dry-run] [--replace] [-- <args>]`, `yolo import --remove`, and `--global` (prints `config.toml` block and writes nothing, [`OQ-NB4`](sandvault-safehouse-compat.md#11-decision-ledger)) are registered in `internal/cli/dispatch.go` and documented in `internal/cli/help.go`.
  - **c2:** Host-only guard refuses in-jail runs naming the host command; workspace-scope guard (`paths.WorkspaceScopeBreach`) refuses forbidden directories; Seatbelt setups (`--setup` or config-selected `seatbelt-self`/`seatbelt-yolo-account`) and Apple Container `< 1.1.0`/unknown version when locks or RO grants are needed refuse before writing (`NB-D21`, [§7](sandvault-safehouse-compat.md#7-per-backend-support)).
  - **c3:** Existing `.imported.toml` prints a diff and exits 1 without `--replace`; `--replace` writes atomically via temp file + rename (`NB-D7`); re-import after source file hash drift prints the diff first (`NB-D17`); `--remove` deletes the file regardless of tool; `--dry-run` prints report + file contents and writes nothing.
  - **c4:** Nothing-detected, empty-result, both-tools-detected (`NB-D13`), and policy-only no-command requests ([§4.4](sandvault-safehouse-compat.md#44-safehouse-trust-is-a-precedence-rule-not-an-or): allowed in `--dry-run`, refused for write) behave per spec; no secret values or `--env-pass` entries are ever written (`NB-D22`).
  - **c5:** `go test -short -timeout 120s ./internal/cli` passes with tests exercising every flag, refusal, diff, and atomic write path.

- **Tests first:** add red-first tests in `internal/cli/import_test.go` covering host-only/workspace-scope/Seatbelt/Apple-Container-RO/policy-only refusals, `--dry-run`, `--replace` diff and atomic write, changed-source hash diff, `--remove`, `--global`, and `--env-pass` `not mirrored` reporting.
- **Change:** implement `internal/cli/import.go` and register `"import": runImport` in `internal/cli/dispatch.go` and `internal/cli/help.go`.
- **Fence:** `yolo import` only; do not wire `yolo try` or `warnIfNoPacks` here.

### Task 4: `yolo try` subcommand and packless-launch detection pointer

- **Seat:** build
- **After:** 1, 2, 3
- **Waits on questions:** none
- **Creates:** `internal/cli/try.go`, `internal/cli/try_test.go`, `internal/cli/run/trial_test.go`
- **Paths:** `internal/cli/try.go`, `internal/cli/try_test.go`, `internal/cli/dispatch.go`, `internal/cli/help.go`, `internal/cli/run/run.go`, `internal/cli/run/assemble.go`, `internal/cli/run/nopacks_test.go`, `internal/cli/run/trial_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/cli ./internal/cli/run`
- **Criteria:**
  - **c1:** `yolo try sandvault [--setup <name>] [--dry-run] <args>` and `yolo try safehouse [--setup <name>] [--trust-workdir-config] [--without-profile FILE] [--dry-run] -- <args>` are registered in `internal/cli/dispatch.go`; missing or unknown `<tool>` refuses naming `sandvault` and `safehouse` (`NB-D20`).
  - **c2:** `yolo try` refuses in-jail, refuses workspace-scope breaches, refuses when a jail is already running for the workspace (naming `yolo stop`), refuses when `.imported.toml` exists (naming a plain launch or `yolo import --remove`), refuses Seatbelt setups and unsupported RO backends, and refuses policy-only `--stdout` or no-command requests (naming `yolo import safehouse --dry-run -- ...`).
  - **c3:** `yolo try` runs the translated result as an in-memory user layer (`P1`, `NB-D1`, `NB-D16`) with no configuration file written (`P3`), passes Safehouse non-reserved set `--env-pass`/`SAFEHOUSE_ENV_PASS` variables as trial-only launch grants disclosed by name without values (not inherited by nested launches, `NB-D22`), enforces required source locks (`NB-D17`), and `yolo try … --dry-run` prints the in-memory layer for hand comparison with `yolo import … --dry-run`.
  - **c4:** Trial prints the [§6.2](sandvault-safehouse-compat.md#62-the-disclosure) disclosure block before build (environment-first `yolo adds: ...`, backend line, five disclosure words, newly-created `<workspace>/.yolo/` with `rm -rf .yolo` undo per `NB-D23`, and final `Keep it: yolo import <tool>` line naming the file), and a plain launch attaching to a running trial jail says so on its first line ([§6](sandvault-safehouse-compat.md#6-the-trial-launching-from-a-detected-setup-writing-no-configuration) step 1).
  - **c5:** `(*Options).warnIfNoPacks` in `internal/cli/run/run.go` runs read-only host-only detection and prints the exact `yolo try <tool>` pointer (or both spellings when both tools are detected, `NB-D13`, `NB-D20`), never emitted in-jail and never blocking when nothing or only a partial SandVault setup is present.

- **Tests first:** add red-first tests in `internal/cli/try_test.go`, `internal/cli/run/trial_test.go`, and `internal/cli/run/nopacks_test.go` verifying trial-vs-import config equality (`NB-D1`, `NB-D16`), trial-only `--env-pass` grant delivery and non-inheritance, disclosure ordering and `.yolo/` undo line, running-jail/existing-import/Seatbelt refusals, plain-launch attach notice, and `warnIfNoPacks` host-only pointer.
- **Change:** implement `internal/cli/try.go`, register `"try": runTry`, wire trial in-memory layer + launch grants + attach notice in `internal/cli/run/`, and add the pointer to `(*Options).warnIfNoPacks`.
- **Fence:** no integration tests or user guide edits yet.

### Task 5: Container integration tests and user/reference documentation

- **Seat:** build
- **After:** 3, 4
- **Waits on questions:** none
- **Creates:** `integration/compat_import_try_test.go`, `userguide/guides/migrating-from-sandvault-and-safehouse.md`
- **Paths:** `integration/compat_import_try_test.go`, `userguide/guides/migrating-from-sandvault-and-safehouse.md`, `userguide/README.md`, `docs/reference/config/README.md`, `docs/design/sandvault-safehouse-compat.md`
- **Verify:** `go test -short -timeout 120s ./integration`
- **Criteria:**
  - **c1:** `integration/compat_import_try_test.go` (serial, `requireJail(t)`, no real agents or host accounts) exercises `yolo try safehouse --trust-workdir-config` in a container, confirms the workspace `.safehouse` source lock is read-only inside the jail even when workspace config sets `workspace_readonly` to `[]` or legacy JSONC `null`, confirms `yolo import safehouse` applies on the next fresh launch with the one-line disclosure, and confirms `yolo import --remove` clears it.
  - **c2:** `userguide/guides/migrating-from-sandvault-and-safehouse.md` (linked from `userguide/README.md`) documents `yolo try` and `yolo import` environment-first, including the [§7](sandvault-safehouse-compat.md#7-per-backend-support) per-backend support table, and `docs/reference/config/README.md` documents `.imported.toml` provenance and precedence.
  - **c3:** `docs/design/sandvault-safehouse-compat.md` ledger `Built` column and `stage: BUILT` are updated after verification; `python3 scripts/completion-census.py` output is committed if the new integration test reads outside its package.

- **Tests first:** write `integration/compat_import_try_test.go` and run `go test -count=1 -timeout 300s -run '^TestCompat' ./integration`.
- **Change:** add the integration test, user guide page, reference doc note, and design ledger update.
- **Fence:** no runtime behavior changes beyond bug fixes discovered by the integration test; no `CHANGELOG.md` edit.

## Ships with / boundaries

- **In scope:** read-only detection, pure translation, `.imported.toml` per-workspace user layer,
  required source lock enforcement, `yolo import`, `yolo try`, packless-launch detection pointer,
  offline container integration tests, and user/reference docs.
- **Out of scope (explicitly deferred by design):** Seatbelt setup compatibility (`seatbelt-self`
  and `seatbelt-yolo-account`), closing the `com.apple.DiskArbitration.diskarbitrationd` or
  Safehouse Seatbelt profile deltas, workspace migration from `/Users/Shared/sv-$USER` to
  `/Users/Shared/yolo`, host-notch consumption (`yolo host --` and `yolo host apply`), SBPL
  export/passthrough, reading host agent logins, and new agent packs.
- **Cheap implementer choices:** internal Go struct/file layout inside `internal/compat/`,
  non-fixed item prose in disclosure lines (while preserving the five disclosure words, the
  environment-first ordering, the backend line, the `.yolo/` undo line, and the `Keep it:` line).
