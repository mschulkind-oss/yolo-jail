---
title: "Goldfish compliance audit and contract reconciliation"
date: 2026-12-09
status: in-review
stage: DESIGN
next: "Rule OQ-GF1, OQ-GF2, OQ-GF3, and OQ-GF4 before implementing Layer A, Layer B, and anti-rot checks"
tags: [design, cli, goldfish, discoverability, json, exit-codes, briefings, anti-rot]
summary: "Audits yolo, yolo-ps, yolo-cglimit, yolo-journalctl, yolo-serial, yolo-log, yolo-entrypoint, and yolo-jaild against Goldfish Levels 1-3, reconciles existing yolo-jail CLI contracts and tests, and surfaces genuine owner policy calls as Vantage OQs."
vantage:
  status-chip: true
---

# Goldfish compliance audit and contract reconciliation

> **In short.** `yolo-jail` already meets several Goldfish invariants mechanically — zero-side-effect
> `--help` on `yolo`, `NO_COLOR` / TTY-gated ANSI via `richtext`, `TestEveryHintedYoloCommandExists`,
> and single-source `--format json` on several reporting verbs — but fails Goldfish Level 1–3 on
> root `--help` curation (48 commands dumped at root), missing `docs` / `docs --output json` /
> `docs --reference` surfaces, inconsistent exit codes and `--help` stream/status hygiene across
> companion binaries, and missing `DecisionEnvelope` / `clitest` mechanical conformance gates.

This document audits the bounded binary set against Goldfish Levels 1–3, reconciles every
existing `yolo-jail` contract that interacts with Goldfish, and records the unresolved owner
policy calls as [Vantage OQs](#5-open-questions). Implementation is split into downstream parts
for `yolo` Layer A, companion binaries Layer A, Layer B briefings, and mechanical anti-rot tests.

---

## 1. Scope

**In scope (audited below):**
- Primary CLI: `yolo` ([`cmd/yolo/main.go`](../../cmd/yolo/main.go), [`internal/cli/`](../../internal/cli/cli.go)).
- Companion in-jail user-facing binaries: `yolo-ps` ([`cmd/yolo-ps/main.go`](../../cmd/yolo-ps/main.go)),
  `yolo-cglimit` ([`cmd/yolo-cglimit/main.go`](../../cmd/yolo-cglimit/main.go)),
  `yolo-journalctl` ([`cmd/yolo-journalctl/main.go`](../../cmd/yolo-journalctl/main.go)),
  `yolo-serial` ([`cmd/yolo-serial/main.go`](../../cmd/yolo-serial/main.go)), and
  `yolo-log` ([`cmd/yolo-log/main.go`](../../cmd/yolo-log/main.go)).
- Infrastructure binaries (`--help` and exit-code hygiene only):
  `yolo-entrypoint` ([`cmd/yolo-entrypoint/main.go`](../../cmd/yolo-entrypoint/main.go)) and
  `yolo-jaild` ([`cmd/yolo-jaild/main.go`](../../cmd/yolo-jaild/main.go)).

**Excluded:** `goprobe` (deployment tripwire excluded from runtime `PATH`).

---

## 2. Audit against Goldfish Levels 1–3

Goldfish defines three progressive conformance levels across Layer A (bare `PATH` floor),
structured refusals, and mechanical anti-rot verification:
- **Level 1 (Discoverable & Safe):** curated front-door `--help` (4–6 daily commands in task order,
  `>= 2` runnable examples, pointer to `<tool> docs`), `--help` to stdout with exit 0 and zero
  side effects, zero ANSI on non-TTY or `NO_COLOR`, and non-zero exit on unknown commands/misuse.
- **Level 2 (Composable & Self-Describing):** complete `docs [topic]` index grouped by user task,
  `docs --output json` (and/or `__schema`), generated `docs --reference` from the live command
  tree, honest `--json` / `--format json` on state-reporting and action verbs, clean `stdout` data
  vs `stderr` diagnostics, and non-TTY stdin safety.
- **Level 3 (Structured Refusals & Anti-Rot):** single-source projection from typed `DecisionEnvelope` /
  `ActionResult` structs separating cause (`policy | precondition | downstream-hook | state-hold |
  runtime-fault`) from next mover (`agent | human | system`) with exact runnable `agent_next` /
  `human_next` commands, fenced untrusted downstream output, `goldfish.json` probe specs, and
  `clitest` conformance assertions in `go test -short`.

### 2.1 Binary-by-binary audit

| Binary | Level 1 (`--help`, stdout/0, no side effects, ANSI, misuse exit) | Level 2 (`docs`, `docs --output json`, `docs --reference`, JSON/pipes) | Level 3 (`DecisionEnvelope`, `goldfish.json`, `clitest`) | Key gaps found |
| :--- | :--- | :--- | :--- | :--- |
| `yolo` | Partial | Partial | Missing | `yolo --help` dumps all 48 commands across 4 sections instead of a curated 4–6 command front door; unknown command exits `1` instead of `2` (while `refuseUnknownFlags` and `refuseRenamedVerb` exit `2`); no `docs` / `docs --output json` / `docs --reference`; `config-ref` is hand-maintained prose rather than generated from the command tree; `--json` / `--format json` exists on state verbs (`ps`, `check`, `loopholes`, `host-daemon`, `prune`, `stores`, `nix-roots`, `access`, `features`, `describe`, `apply` dry-run) but not uniformly as `ActionResult` / `DecisionEnvelope`. |
| `yolo-ps` | Fail | Fail | Missing | Uses `flag.NewFlagSet(..., flag.ExitOnError)` with no explicit `--help` handler: `--help` prints standard `flag` usage to `stderr` and exits `2` instead of `stdout` and exit `0`; no runnable examples; no `docs` or `--json` output mode (streams daemon stdout directly); exit `2` on missing endpoint/dial error, exit `64` on grant/inert refusal. |
| `yolo-cglimit` | Partial | Fail | Missing | `--help` / `-h` exits `0` to `stdout` with 5 runnable examples, but missing `docs` pointer, usage/misuse errors exit `1` instead of `2` (`no command specified`, `unknown option`, bad `--cpu`/`--pids`/`--weight`/`--join`), and no `--json` output (e.g. for `--join`). |
| `yolo-journalctl` | Partial | Fail (pass-through) | Missing | `--help` / `-h` as `args[0]` exits `0` to `stdout` with 3 examples (plus `YOLO_JOURNALCTL_PASSTHROUGH_HELP`), but missing `docs` pointer; missing endpoint and dial failures exit `1` instead of `4` / `1` distinction; pass-through args to host `journalctl` constrain bare `docs` subcommand ([OQ-GF2](#OQ-GF2)). |
| `yolo-serial` | Partial | Partial | Missing | `--help` / `-h` / `help` exits `0` **but writes to `os.Stderr`** (`printUsage()` uses `fmt.Fprintf(os.Stderr, ...)`), and bare `yolo-serial` (no args) exits `2` to `stderr`; `list` supports `--json`, while `read`/`write`/`monitor`/`pty` have no `--json` / `ActionResult` mode and no `docs` command. |
| `yolo-log` | Partial | Fail (pass-through) | Missing | `--help` / `-h` as `args[0]` exits `0` to `stdout` with 2 examples, but missing `docs` pointer; missing endpoint exits `1`; pass-through args to host Apple `log` constrain bare `docs` subcommand ([OQ-GF2](#OQ-GF2)). |
| `yolo-entrypoint` | Fail (hygiene) | N/A (PID 1) | N/A | `entrypoint.Main(os.Args[1:])` has no `--help` / `-h` handler; invoking `yolo-entrypoint --help` attempts container boot and fails or treats `--help` as a command. Needs `--help` / `-h` → `stdout`, exit `0` before `applyIOPriority`/side effects. |
| `yolo-jaild` | Fail (hygiene) | N/A (daemon) | N/A | `run(args)` prints usage to `stderr` and exits `2` on empty args, `--help`, and `-h` alike (`default: return usage()`). Needs explicit `--help` / `-h` → `stdout`, exit `0` with subcommand summary, keeping unknown/missing subcommand → `stderr`, exit `2`. |

### 2.2 What already passes

- **Zero-side-effect `--help` on `yolo`:** [`internal/cli/subhelp.go`](../../internal/cli/subhelp.go)
  and `TestEveryRegisteredCommandAnswersHelp` verify that every key in `registry` answers
  `--help` / `-h` on `stdout`, exit `0`, empty `stderr`, no ANSI, and no filesystem writes in empty
  `HOME` / `cwd`.
- **ANSI / `NO_COLOR` discipline on `yolo`:** [`internal/richtext/`](../../internal/richtext/) and
  `colorForWriter` strip style tags when stdout/stderr is not a TTY or `NO_COLOR` is set.
  Companion binaries emit plain text without ANSI escapes.
- **Mechanical hint verification:** `TestEveryHintedYoloCommandExists` and
  `TestEveryHelpExampleExists` in [`internal/cli/hintcommands_test.go`](../../internal/cli/hintcommands_test.go)
  already enforce Goldfish's hint-resolution invariant for `yolo` subcommands and help examples.
- **Layer B briefing shape (partial):** `packs/{claude,git,github,pi}/briefing/*.md` are already
  1–3 line pointers; [`internal/jailcontent/briefingcore.go`](../../internal/jailcontent/briefingcore.go)
  and [`briefingtopics.go`](../../internal/jailcontent/briefingtopics.go) already separate an
  always-loaded core from on-demand topic files, though they must be audited for per-tool brevity
  and live `--help` / `docs` pointers in the `briefings-layer-b` part.

---

## 3. Contract reconciliation

Adopting Goldfish Levels 1–3 touches six existing `yolo-jail` contracts and tests. None require
weakening `yolo-jail`'s security or trust invariants; each has a clean reconciliation path.

### 3.1 `self-documenting-cli.md` item 4 and `TestEveryRegisteredCommandIsListedInHelp`

- **Current contract:** [`docs/reference/self-documenting-cli.md`](../reference/self-documenting-cli.md)
  item 4 requires `yolo --help` (`commandHelp` in [`internal/cli/help.go`](../../internal/cli/help.go))
  to be exhaustive over `registry` minus `hiddenFromCommandHelp`.
  `TestEveryRegisteredCommandIsListedInHelp` and `TestEveryListedCommandHasOneSection` in
  [`internal/cli/help_test.go`](../../internal/cli/help_test.go) enforce this by parsing
  `usageText()`.
- **Goldfish requirement:** Level 1 requires a curated front-door `--help` showing 4–6 daily
  commands in task order, `>= 2` runnable examples, and a pointer to `yolo docs`, never dumping
  all 48 subcommands at the root. Level 2 puts the exhaustive, task-grouped index in `yolo docs`
  (and `yolo docs --output json` / `yolo docs --reference`).
- **Reconciliation:** Move the exhaustive bidirectional sync invariant from `yolo --help` to
  `yolo docs`. Specifically:
  1. `yolo --help` renders the curated 4–6 daily commands (e.g., `run`, `host`, `check`, `ps`,
     `stop`, `config`) plus runnable examples and `Run 'yolo docs' for all commands`.
  2. `yolo docs` renders the full task-grouped index from `commandSections` / `commandHelp`, so
     `TestEveryRegisteredCommandIsListedInHelp` and `TestEveryListedCommandHasOneSection` assert
     against `yolo docs` output instead of root `yolo --help`.
  3. A new test asserts that every command listed in root `yolo --help` exists in `registry`,
     stays within the curated 4–6 command budget, and includes the `yolo docs` pointer.
  4. Update `self-documenting-cli.md` item 4 to reflect the two-tier `yolo --help` (front door)
     → `yolo docs` (complete registry-synced index) chain. See [OQ-GF1](#OQ-GF1).

### 3.2 `TestTheLaunchHasNoQuietFlag` and `report-tiers.md` [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)

- **Current contract:** [`docs/reference/report-tiers.md`](../reference/report-tiers.md) P4
  ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)) and `TestTheLaunchHasNoQuietFlag` in
  [`internal/cli/runcmd_test.go`](../../internal/cli/runcmd_test.go) forbid `--quiet`, `--silent`,
  and `--no-progress` on `yolo run`. Launch disclosures (pack read/exec banners, cache aliases,
  passthrough, loopback verdict) are the trust boundary and are never suppressible.
- **Goldfish requirement:** Level 2 requires clean `stdout` data vs `stderr` diagnostics on
  composable commands and zero ANSI on non-TTY / `NO_COLOR`.
- **Reconciliation:** **No conflict; keep `TestTheLaunchHasNoQuietFlag` intact.** `yolo run`
  launches an interactive or wrapped command whose own stdout/stderr belong to the session, while
  yolo's own launch disclosures go to `stderr` (and `launch.log`) and respect `NO_COLOR` / TTY
  detection (`richtext`). Goldfish does not require a `--quiet` flag on a launcher, and
  disclosures on `stderr` do not pollute `stdout` pipes.

### 3.3 `TestConfigRefTOMLSectionNamesTheVerbsTheCLIHas`

- **Current contract:** `TestConfigRefTOMLSectionNamesTheVerbsTheCLIHas` in
  [`internal/cli/configreftoml_test.go`](../../internal/cli/configreftoml_test.go) pins the
  `THE TOML FORMAT` section of [`internal/cli/config_ref.txt`](../../internal/cli/config_ref.txt)
  to `registry` verbs (`allow`, `request`, `active-provider`, and phrase checks for `yolo config`,
  `yolo pack`, `yolo init`, `yolo setup`).
- **Goldfish requirement:** Level 2 (`docs --reference`) generates flag/command reference from the
  live command tree rather than hand-maintained prose.
- **Reconciliation:** **Keep `TestConfigRefTOMLSectionNamesTheVerbsTheCLIHas` intact.** `yolo config-ref`
  is the *config file schema* concept manual (`yolo-jail.toml` keys, merge order, legacy JSONC
  renames), not the CLI command reference. `yolo docs --reference` will be generated from
  `registry`, `subcommandUsage`, and flag definitions for CLI commands, while `yolo config-ref`
  remains the config-schema manual (and can be cross-linked from `yolo docs config`). Any new
  `yolo docs` verbs do not break `TestConfigRefTOMLSectionNamesTheVerbsTheCLIHas` as long as the
  existing config/pack/broker verbs remain in `registry`.

### 3.4 Exit-64 broker refusal contracts (`gh`, `yolo-ps`, `yolo-journalctl`, `yolo-serial`, `yolo-log`)

- **Current contract:**
  - `loopholegrant.RefusedExit = 64` ([`internal/loopholegrant/refusal.go`](../../internal/loopholegrant/refusal.go))
    is the documented grant/inert refusal exit code for `yolo-ps`, `yolo-journalctl`,
    `yolo-serial`, and `yolo-log`.
  - `yolo gh` ([`internal/cli/gh.go`](../../internal/cli/gh.go)) documents exit `64` (refused or
    out of scope), `69` (no broker or no host login), `75` (pending host approval), and `77`
    (host policy denied), alongside `gh`'s own exit codes.
- **Goldfish requirement:** Level 2/3 prescribes `0` ok, `1` runtime fault, `2` usage/misuse, and
  `4` policy/precondition refusal, while explicitly preserving documented protocol contracts.
- **Reconciliation:**
  - **Preserve exit `64` (and `gh`'s `64`/`69`/`75`/`77`)** where broker/grant protocols already
    document and test them (`loopholegrant.RefusedExit`, `cmd/yolo-ps/main_test.go`,
    `cmd/yolo-journalctl/main_test.go`, `cmd/yolo-serial/grants_test.go`,
    `cmd/yolo-log/main_test.go`, `internal/cli/gh.go`).
  - **Standardize all non-broker exits** across `yolo` and companion binaries: `0` success, `2`
    usage/unknown-command/bad-flag (fixing `yolo` unknown command `1 → 2`, `yolo-cglimit`
    usage errors `1 → 2`), `1` runtime/transport fault, and `4` for new policy/precondition
    refusals outside the exit-64 broker contract.

### 3.5 Happy Path Principle (`docs/reference/happy-path-principle.md`)

- **Current contract:** [`docs/reference/happy-path-principle.md`](../reference/happy-path-principle.md)
  requires every stop to name the highest-rung next step (do it, one command, exact platform
  instructions, or name the owner), tested by `TestEveryHintedYoloCommandExists`, without
  suggesting bypasses as the primary path.
- **Goldfish requirement:** Structured refusals (`DecisionEnvelope`) separate cause
  (`policy | precondition | downstream-hook | state-hold | runtime-fault`) from next mover
  (`agent | human | system`), populate `agent_next` / `human_next` with runnable commands, forbid
  bypass flags (`--force`, `--no-verify`) in refusal hints, and fence untrusted downstream output
  (`downstream.trusted = false`).
- **Reconciliation:** **Direct alignment.** `DecisionEnvelope` is the typed, single-source
  representation of a Happy Path Principle stop: its `agent_next` / `human_next` fields carry the
  exact runnable commands that `TestEveryHintedYoloCommandExists` and `clitest.AssertHintsResolve`
  validate, and its human renderer emits the existing Happy-Path prose while `--json` /
  `--format json` emits the envelope verbatim. See [OQ-GF4](#OQ-GF4).

### 3.6 Hermetic `vendor/` policy for `github.com/mschulkind-oss/goldfish`

- **Current contract:** [`flake.nix`](../../flake.nix) builds Go binaries hermetically with
  `GOFLAGS="-mod=vendor"` and `GOPROXY=off`, reading `goSrc` (`go.mod`, `go.sum`, `vendor/`,
  `cmd/`, `internal/`, `packs/`). Today `github.com/mschulkind-oss/goldfish` is absent from
  [`go.mod`](../../go.mod) and `vendor/`.
- **Goldfish requirement:** Import `github.com/mschulkind-oss/goldfish/pkg/decision` for
  `DecisionEnvelope` / `ActionResult` and `github.com/mschulkind-oss/goldfish/pkg/clitest` for
  in-test conformance assertions.
- **Reconciliation:** Any direct import of `github.com/mschulkind-oss/goldfish` **must** be
  accompanied by `go.mod`, `go.sum`, and committed `vendor/` updates in the same commit, or the
  hermetic nix build breaks while `go test` passes. If the module is not yet fetchable in the
  offline build environment, an interim local mirror in `internal/` is needed until vendored. See
  [OQ-GF3](#OQ-GF3).

---

## 4. Phased implementation plan (handoff to downstream parts)

1. **`yolo-cli-layer-a`:** Curate `yolo --help` to 4–6 daily commands + examples + `yolo docs`
   pointer; add `yolo docs [topic]`, `yolo docs --output json`, and `yolo docs --reference`;
   standardize unknown-command exit `2`; project `DecisionEnvelope` / `ActionResult` cleanly.
2. **`companion-binaries-layer-a`:** Fix `yolo-ps` (`--help` to stdout exit `0`), `yolo-serial`
   (`--help` to stdout), `yolo-cglimit` (usage exit `2`, `docs` pointer), `yolo-journalctl` /
   `yolo-log` (consistent exit codes and help pointers), and `--help` exit-`0` hygiene on
   `yolo-entrypoint` and `yolo-jaild`.
3. **`briefings-layer-b`:** Audit `internal/jailcontent/briefing*` and `packs/*/briefing/` so
   always-loaded per-tool briefings are 1–3 lines pointing to live `--help` / `docs`, keeping
   multi-step workflows in on-demand skills.
4. **`mechanical-anti-rot`:** Add `goldfish.json` probe specs and `clitest` assertions (zero side
   effects, no ANSI on non-TTY/`NO_COLOR`, hint resolution, JSON/exit-code conformance) wired into
   `just check-ci` / `go test -short`.

---

## 5. Open questions

1. 💬 <a id="OQ-GF1"></a>**OQ-GF1: Curated front-door `yolo --help` vs exhaustive root help (`self-documenting-cli.md` item 4)**

   Should `yolo --help` be narrowed to a curated 4–6 command front door with a pointer to
   `yolo docs` (moving `TestEveryRegisteredCommandIsListedInHelp` and
   `TestEveryListedCommandHasOneSection` to `yolo docs`), or should `yolo --help` remain exhaustive
   over all 48 commands?
   - **Option A (Recommended):** Narrow `yolo --help` to 4–6 daily commands in task order + `>= 2`
     runnable examples + `yolo docs` pointer; move the exhaustive registry sync test to `yolo docs`
     and update [`docs/reference/self-documenting-cli.md`](../reference/self-documenting-cli.md)
     item 4.
   - **Option B:** Keep all 48 commands in `yolo --help` and add `yolo docs` as a duplicate view
     (does not meet Goldfish Level 1's "never dump 30 subcommands at the root").

   <!-- vantage: question id=OQ-GF1 leaning="A — adopt Goldfish's curated 4-6 command front-door on `yolo --help` and move the bidirectional exhaustiveness gate (`TestEveryRegisteredCommandIsListedInHelp`) to `yolo docs`, updating `self-documenting-cli.md` item 4." -->

   _Leaning:_ A — adopt Goldfish's curated 4–6 command front-door on `yolo --help` and move the
   bidirectional exhaustiveness gate (`TestEveryRegisteredCommandIsListedInHelp`) to `yolo docs`,
   updating `self-documenting-cli.md` item 4.

2. 💬 <a id="OQ-GF2"></a>**OQ-GF2: `docs` / `__schema` scope on pass-through wrappers (`yolo-journalctl`, `yolo-log`, `yolo gh`)**

   `yolo-journalctl`, `yolo-log`, and `yolo gh` forward positional arguments to host tools
   (`journalctl`, Apple `log`, `gh`), where a bare `docs` subcommand could collide with upstream
   invocations. How should Level 2 `docs` / `__schema` apply to them?
   - **Option A (Recommended):** Require full Goldfish Level 2 (`docs`, `docs --output json`,
     `docs --reference`) on `yolo` and `yolo-serial` (and flag-based `--docs` / `--json` on
     `yolo-ps` and `yolo-cglimit`), while keeping pass-through wrappers (`yolo-journalctl`,
     `yolo-log`, `yolo gh`) at `--help` / `-h` (first arg only) + exit-code hygiene, and
     infrastructure binaries (`yolo-entrypoint`, `yolo-jaild`) at `--help` / exit-code hygiene.
   - **Option B:** Add a flag-only `--yolo-docs` / `--yolo-schema` to pass-through wrappers too.

   <!-- vantage: question id=OQ-GF2 leaning="A — exempt pass-through wrappers and internal infrastructure binaries from bare `docs` subcommands so upstream `journalctl`/`log`/`gh` arguments are never shadowed." -->

   _Leaning:_ A — exempt pass-through wrappers and internal infrastructure binaries from bare
   `docs` subcommands so upstream `journalctl`/`log`/`gh` arguments are never shadowed.

3. 💬 <a id="OQ-GF3"></a>**OQ-GF3: Hermetic `vendor/` adoption of `github.com/mschulkind-oss/goldfish`**

   [`flake.nix`](../../flake.nix) builds with `-mod=vendor` and `GOPROXY=off`. How should
   `github.com/mschulkind-oss/goldfish` (`pkg/decision`, `pkg/clitest`) be integrated?
   - **Option A (Recommended):** Add `github.com/mschulkind-oss/goldfish` to `go.mod` and commit
     `go mod vendor` before `yolo-cli-layer-a` and `mechanical-anti-rot` land.
   - **Option B:** Implement schema-compatible local `DecisionEnvelope` / `clitest` helpers in
     `internal/` until `github.com/mschulkind-oss/goldfish` is tagged and vendored.

   <!-- vantage: question id=OQ-GF3 leaning="A — add `github.com/mschulkind-oss/goldfish` to `go.mod` and commit `go mod vendor` so `pkg/decision` and `pkg/clitest` are used directly; fall back to B only if the module cannot be fetched in the build environment." -->

   _Leaning:_ A — add `github.com/mschulkind-oss/goldfish` to `go.mod` and commit `go mod vendor`
   so `pkg/decision` and `pkg/clitest` are used directly; fall back to B only if the module cannot
   be fetched in the build environment.

4. 💬 <a id="OQ-GF4"></a>**OQ-GF4: Structured `DecisionEnvelope` output channel alongside exit-64 broker refusals**

   When a broker or loophole refuses a call (exit `64` for `loopholegrant.RefusedExit` and `gh`, or
   exit `4` for new policy/precondition refusals), how should `DecisionEnvelope` be surfaced?
   - **Option A (Recommended):** Construct the refusal once as a `DecisionEnvelope`; render Happy
     Path Principle prose on `stderr` in default mode, and emit the `DecisionEnvelope` JSON on
     `stdout` when `--json` / `--format json` is requested, preserving documented exit codes (`64`,
     `69`, `75`, `77` for brokers; `4` for new policy refusals).
   - **Option B:** Emit `DecisionEnvelope` JSON on `stderr` whenever `stderr` is not a TTY.

   <!-- vantage: question id=OQ-GF4 leaning="A — single-source projection: build refusals from `DecisionEnvelope`, render Happy-Path prose on stderr by default, and emit `DecisionEnvelope` JSON on stdout when `--json` / `--format json` is passed, preserving exit 64." -->

   _Leaning:_ A — single-source projection: build refusals from `DecisionEnvelope`, render
   Happy-Path prose on `stderr` by default, and emit `DecisionEnvelope` JSON on `stdout` when
   `--json` / `--format json` is passed, preserving exit 64.
