---
title: "Check host commands before asking the human: Goldfish heuristic loophole and broker discovery"
date: 2026-12-17
status: accepted
stage: DECIDED
next: "Build HCH-D1 through HCH-D8 via the three queue hand-off items in §7"
tags: [design, cli, goldfish, host-run, access, loopholes, brokers, briefings]
summary: "Settled design for a zero-side-effect Goldfish host-command checker (`yolo host-run check` and enriched in-jail `yolo host-run`) using manifest-driven loophole hints, truthful jail standing detection, read-only broker prediction, approval/credential guardrails, and a minimal briefing pointer."
vantage:
  status-chip: true
---

# Check host commands before asking the human: Goldfish heuristic loophole and broker discovery

**Status:** 2026-12-17. Nothing built yet. Evidence verified at `8d767bc4f`.

> **In short.** Today, an in-jail agent asking the human to run a command on the host either hand-writes a `yolo host-run` line or runs `yolo host-run -- <cmd>` in the jail and receives a blind paste line — even when an active loophole or broker already handles the command, when a shipped pack exists to enable it cleanly, or when wrapping an approval verb in `host-run` violates a standing rule. A single zero-side-effect Goldfish checker (`yolo host-run check [--json]`), shared by enriched in-jail `yolo host-run` and a non-broker pointer in `yolo access`, turns the live binary into the self-teaching source of truth using manifest-driven hints and one compact briefing line.

**Why it matters.** Agents repeatedly ask humans to paste `journalctl`, `ps`, `gh`, `git push`, `aws`, or even `yolo approve` through `yolo host-run` because always-loaded briefings deliberately stay small and cannot carry a static loophole cheat-sheet. Every unnecessary host-run turn breaks autonomy, risks routing human-only approvals through a piped mailbox, or misses an existing mediated capability.

**The shape.** Additive `[[host_command_hints]]` metadata on loophole manifests plus automatic derivation from `[[intercept]]`, `call_broker`, and `client_bin` with explicit-hint precedence and non-executable `advisory` entries ([`HCH-D3`](#HCH-D3)); a pure evaluation and `DecisionEnvelope` projection package separated from a zero-write environment collector ([`HCH-D2`](#HCH-D2), [`HCH-D5`](#HCH-D5)–[`HCH-D7`](#HCH-D7)); CLI wiring on `yolo host-run check`, in-jail `yolo host-run`, and `yolo access` ([`HCH-D1`](#HCH-D1), [`HCH-D4`](#HCH-D4)); and a compact pointer inside the existing always-loaded briefing bullet ([`HCH-D8`](#HCH-D8)).

**Cost.** One optional additive table in `loophole.toml`, one new launch env var (`YOLO_HOST_OS`), one new leaf package (`internal/hostcmdcheck`), and one new subcommand (`yolo host-run check`) beside `wait` and `show`. No new top-level CLI verb, no disk writes, and no briefing budget increase.

**Start at [§3](#3-design-decisions)** — the eight settled designer decisions (`HCH-D1`–`HCH-D8`). Failure modes and observable completion sit in [§4](#4-failure-paths-degenerate-inputs-and-observability).

**Needs your ruling:** None. `HCH-D1`–`HCH-D8` are designer decisions grounded in the saved brief ([`item-idea-9c4cc1ed6f.txt`](../intake/item-idea-9c4cc1ed6f.txt)) and standing rulings ([`OQ-A6`](../reference/loophole-system.md#oq-a6), [`OQ-A10`](../reference/loophole-system.md#oq-a10), [`HX-D42`](../reference/host-run-mailbox.md#HX-D42), [`HX-D17`](../reference/host-run-mailbox.md#HX-D17), [`GF-D1`](goldfish-compliance.md#GF-D1), [`GF-D4`](goldfish-compliance.md#GF-D4), [`BD-D4`](../reference/agent-briefings.md#budgets-and-the-size-line)); the owner may overturn any of them.

**Reads with:** [`host-run-mailbox.md`](../reference/host-run-mailbox.md) (the paste-line contract and exit-64 in-jail ready line), [`access-introspection.md`](../reference/access-introspection.md) (live broker `evaluate` and loophole grant snapshots), [`goldfish-compliance.md`](goldfish-compliance.md) (Goldfish Levels 1–3, `DecisionEnvelope`, and exit-code reconciliation), [`agent-briefings.md`](../reference/agent-briefings.md) (the 1,800-byte core budget and anti-duplication rule), [`loophole-system.md`](../reference/loophole-system.md) (pack-owned loopholes and manifest schema boundary), [`roadmap.md`](../plans/roadmap.md) (`v0.22` item #1), and [`item-idea-9c4cc1ed6f.txt`](../intake/item-idea-9c4cc1ed6f.txt) (verbatim saved brief).

---

## 1. Problem, terms, and scope

A **host-command check** *(coined here)* is a pure, zero-side-effect evaluation of a proposed host command line (`-C`, `--name`, and `argv` after `--`) against the current jail's live endpoints, launch grant snapshot, host OS, and embedded/selected pack manifests, returning structured advice on whether to run an in-jail tool directly, request or enable a loophole/broker, run a bare host-terminal command, or hand the human a ready-to-paste `yolo host-run` line.

Three concrete gaps exist on trunk (`8d767bc4f`):

1. **In-jail `yolo host-run -- <cmd>` formats blindly.** [`hostRunReadyLine`](../../internal/cli/hostrun.go#L148-L177) validates flags and runes, fills `-C` from `YOLO_HOST_DIR`, prints the paste line + `yolo wait`, and exits `64`. It runs zero loophole, broker, or verb checks:
   - Running `yolo host-run -- journalctl -u foo` prints a paste line even when `yolo-journalctl` is already granted in the jail, or when the shipped `journal` pack is available.
   - Running `yolo host-run -- yolo approve r-123`, `yolo host-run -- yolo config apply`, or `yolo host-run -- yolo allow ...` prints a wrapped `yolo host-run` paste line, contradicting the standing approval boundary pinned by `TestNoBuiltinSkillRoutesAnApprovalThroughHostRun` and `TestRenderBuiltinSkillsKeepsHostRunProcedureInHostRequestsTopic`.
   - Running `yolo host-run -- gh auth token` prints a paste line that the host's step-8 gate ([`PrintsGHCredential`](../../internal/hostrun/ghcred.go#L12-L41)) will immediately refuse.
   - It offers no `--json` or `DecisionEnvelope` output.
2. **`yolo access -- <cmd>` stops at selected brokers.** [`runAccessCommand`](../../internal/cli/access.go#L363-L408) evaluates live selected brokers (`github`, `git`, `aws`, `circleci`, or pack `call_broker` modules) authoritatively, but when no selected broker handles `command[0]` it only prints `no selected broker handles "<cmd>"` and exits `69` without naming matching grant loopholes (`journal`, `host-processes`, `macos-log`, `serial`) or unselected shipped packs.
3. **Briefings cannot carry a loophole lookup table.** [`briefingcore.go`](../../internal/jailcontent/briefingcore.go#L30-L48) holds an always-loaded 1,800-byte core (`coreBudget`), capped at four active CLI-bearing loopholes (`coreLoopholeListMax = 4`), and [`agent-briefings.md`](../reference/agent-briefings.md#budgets-and-the-size-line) prohibits growing the core with static cheat-sheets. Without a self-teaching CLI verb, agents either guess wrong or fall back to asking the human.

### Non-goals and settled boundaries

- **No execution and no approval bypass.** The checker never runs `COMMAND`, never opens a mailbox directory, never files an approval request (`yolo access --ask` is never called automatically), and never widens a user ceiling or workspace grant.
- **No hardcoded loophole registry in core.** Standing rulings [`OQ-A6`](../reference/loophole-system.md#oq-a6) and [`OQ-A10`](../reference/loophole-system.md#oq-a10) forbid naming shipped loopholes in core schemas or core dispatch tables; loophole command hints live in each pack's `loophole.toml` or derive automatically from `[[intercept]]`, `call_broker`, and `client_bin`.
- **No shell parser.** Arguments arrive after `--` as an already-tokenized `argv` slice (consistent with [`host-run-mailbox.md`](../reference/host-run-mailbox.md)); the checker normalizes only leading `env` assignments and `sudo` prefixes and never parses shell pipelines or redirects.

---

## 2. What exists today and what we reuse

| Existing component | Exact location | Reused for |
| :--- | :--- | :--- |
| Paste-line parser, rune/length checks, formatter, and `gh` credential detector | [`internal/hostrun/line.go`](../../internal/hostrun/line.go), [`internal/hostrun/ghcred.go`](../../internal/hostrun/ghcred.go#L12-L41) | Validating `-C`, `--name`, `--`, 300-char limit, control/bidi runes, formatting paste lines, and catching `gh` credential-printing forms before suggesting host-run. |
| In-jail ready line and `host-run` dispatch | [`internal/cli/hostrun.go`](../../internal/cli/hostrun.go#L74-L177) | Adding `yolo host-run check` beside `wait` and `show` and routing `hostRunReadyLine` through the shared checker. |
| Broker access discovery and live `evaluate` | [`internal/cli/access.go`](../../internal/cli/access.go#L363-L408) | Calling read-only broker `evaluate` when a matched broker is live, and adding a non-broker catalog pointer when `runAccessCommand` finds no selected broker. |
| Sanitized per-launch loophole grant snapshot | [`internal/loopholegrant/snapshot.go`](../../internal/loopholegrant/snapshot.go) | Reading `<workspace>/.yolo/access/<YOLO_LAUNCH_ID>.json` read-only with symlink refusal (`yolo.access.snapshot/1`) to distinguish `granted`, `requestable`, `pending`, and `not_allowed`. |
| Embedded shipped packs FS and leaf manifest decoder | [`packs/embed.go`](../../packs/embed.go), [`internal/loopholedecl/loopholedecl.go`](../../internal/loopholedecl/loopholedecl.go) | Reading shipped `pack.toml` and `loophole.toml` declarations **in-memory** (`io/fs`) with zero disk writes or embedded-pack cache materialization. |
| Goldfish `DecisionEnvelope` and single-source CLI helpers | [`internal/cli/decision.go`](../../internal/cli/decision.go), `vendor/github.com/mschulkind-oss/goldfish/pkg/decision` | Emitting validated schema-v1 `DecisionEnvelope` JSON (`--json` / `--format json`) and clean prose projection, verified with `decision.Validate` and `clitest.AssertZeroSideEffects`. |
| Always-loaded briefing core and host-requests topic | [`internal/jailcontent/briefingcore.go`](../../internal/jailcontent/briefingcore.go#L38-L42), [`internal/jailcontent/briefing.go`](../../internal/jailcontent/briefing.go#L564-L616) | Steering agents with one compact pointer inside the existing `Host-only work` bullet and two lines in `hostRunSection()`. |

---

## 3. Design decisions

All decisions `HCH-D1` through `HCH-D8` below are **designer's decisions (reversible by the owner)** grounded in the saved brief and standing repository rulings.

### 3.1 CLI surface, streams, and exit codes (`HCH-D1`)

Add one read-only subcommand under `yolo host-run`, enrich in-jail bare `yolo host-run`, and add a non-broker discovery hint to `yolo access -- <cmd>` — adding zero new top-level `yolo` verbs:

1. **`yolo host-run check [--json | --format json] [-C DIR] [--name LABEL] -- COMMAND [ARG...]`** (primary Goldfish checker):
   - Dispatched in `hostRunMain` ([`internal/cli/hostrun.go`](../../internal/cli/hostrun.go#L74-L88)) alongside `wait` and `show`. Because bare `yolo host-run` requires `--` before `COMMAND`, `check` before `--` is unambiguous.
   - Zero side effects on both jail and host (`side_effects: "none"`).
   - Supports `--help` / `-h` before `--` (stdout, exit `0`, zero side effects); `--help` after `--` belongs to `COMMAND` and is checked normally.
   - Writes structured `DecisionEnvelope` JSON (`--json` or `--format json`) or scannable plain human-readable advice (default) to **stdout**. Usage/flag/line-validation errors write to **stderr** with empty stdout and exit **`2`**.
   - Exit codes follow Goldfish `DecisionEnvelope.ExitCode()` ([`GF-D4`](goldfish-compliance.md#GF-D4)):
     - **`0`** — `decision: "allow"` (agent can run the in-jail tool or verb directly right now, or the caller is already on the host).
     - **`4`** — `decision: "ask" | "deny" | "blocked"` (human action, grant/approval, pack enablement, one-off host-run, or forbidden host-run refusal).
     - **`2`** — CLI usage misuse, bad `--format`, invalid `--name`, missing `--`, or `hostrun.CheckLine` failure (unsafe runes or `>300`-char line).
     - **`1`** — unexpected internal/runtime fault.
2. **Enriched in-jail bare `yolo host-run [--json | --format json] [-C DIR] [--name LABEL] -- COMMAND [ARG...]`:**
   - When `config.InJail()` is true, `hostRunReadyLine` ([`internal/cli/hostrun.go`](../../internal/cli/hostrun.go#L148-L177)) delegates to the **exact same checker engine**.
   - Preserves [`HX-D42`](../reference/host-run-mailbox.md#HX-D42) and all existing `hostrun_test.go` invariants: never executes, writes nothing, emits human-readable advice to **stderr** (or `DecisionEnvelope` JSON to **stdout** when `--json` / `--format json` is passed), and always exits **`64`** (`hostrun.ExitRefused`) via `emitDecisionWithExit` so `&&`-chained commands fail closed because nothing ran.
   - For ordinary unmatched commands (e.g. `yolo host-run --name t1 -- echo hi`), the human-readable stderr layout preserves the `yolo host-run:` prefix, `"nothing ran here"`, the indented ready-to-paste line, and `yolo wait <label>` / `yolo host-run wait`.
   - On the **host** (`!config.InJail()`), passing `--json` or `--format` to bare `yolo host-run -- <cmd>` is refused (stderr, exit `64`), directing the user to `yolo host-run check --json -- <cmd>`, because host execution streams raw child terminal output.
3. **Cross-entry hint in `yolo access [--json] -- <cmd>`:**
   - When `runAccessCommand` ([`internal/cli/access.go`](../../internal/cli/access.go#L363-L380)) finds no selected broker for `command[0]` inside a jail, it queries the same pure catalog matcher. If a shipped loophole or unselected broker matches, the message names that loophole/pack and points to `yolo host-run check -- <cmd>` (preserving exit `69` `ExitUnavailable` and all existing broker `evaluate`/`--ask` behavior).

*Rejected alternatives:* (a) A new top-level `yolo host-check` verb was rejected because [`GF-D1`](goldfish-compliance.md#GF-D1) keeps root discovery narrow and any agent running `yolo host-run -- <cmd>` directly would miss it; (b) making `yolo access` the sole host-command checker was rejected because `yolo access` owns authoritative broker `evaluate`/`--ask` verdicts without `-C`/`--name` paste-line generation.

### 3.2 Pure checker core separated from effectful environment collection (`HCH-D2`)

Split the implementation cleanly into a pure decision core and a strictly read-only effectful collector under a new package `internal/hostcmdcheck/`:

- **Pure core (zero I/O, zero env reads, zero network, zero clock):**
  - `Evaluate(line hostrun.Line, snap CheckSnapshot, brokerPred *BrokerPrediction) CheckResult` — deterministic classification of `line` against `snap` (host OS, jail/host flag, `YOLO_HOST_DIR`, backend, grant snapshot, live endpoint/inert/no-grant markers, and decoded catalog entries) plus an optional pre-fetched broker `evaluate` result.
  - `ProjectEnvelope(res CheckResult) *decision.DecisionEnvelope` — deterministic projection to a schema-v1 `DecisionEnvelope` passing `decision.Validate`.
  - `RenderHuman(res CheckResult, style RenderStyle) string` — deterministic plain-text rendering for `yolo host-run check` (`StyleCheck`) and bare in-jail `yolo host-run` (`StyleHostRunRefusal`).
- **Effectful shell (`CollectSnapshot`, invoked only from `internal/cli`):**
  - Reads env vars (`YOLO_VERSION`, `YOLO_HOST_DIR`, `YOLO_HOST_OS`, `YOLO_JAIL_BACKEND`, `YOLO_WORKSPACE`, `YOLO_LAUNCH_ID`, `YOLO_PACK_ROOT`, `YOLO_SERVICE_*_ENDPOINT`, `YOLO_LOOPHOLE_INERT_*`, `YOLO_LOOPHOLE_NO_GRANT_*`) and checks `/run/yolo-services/cgroup-delegate.sock` via `os.Stat` when applicable.
  - Reads `<workspace>/.yolo/access/<YOLO_LAUNCH_ID>.json` via `loopholegrant.ReadSnapshot` (degrading cleanly when absent or unreadable).
  - Decodes shipped packs **in-memory** directly from `packs.FS` (`io/fs`, zero disk writes, never calling `packload.Embedded()` materialization), and overlays any readable selected third-party packs from `YOLO_PACK_ROOT` (read-only).
  - If and only if the normalized command matches a selected live executable broker whose endpoint env var is non-empty, runs a single read-only broker `evaluate` RPC under a bounded **`2s`** timeout, degrading cleanly to static broker advice on timeout or error.
- **One-writer rule:** None — the checker has **zero writers**. Every read is read-only and `clitest.AssertZeroSideEffects` pins zero filesystem mutations in `$HOME`, `$TMPDIR`, and the workspace.

### 3.3 Manifest-driven loophole hints and automatic derivation (`HCH-D3`)

Preserve [`OQ-A6`](../reference/loophole-system.md#oq-a6) and [`OQ-A10`](../reference/loophole-system.md#oq-a10) (core names no shipped loophole) by deriving hints from pack and loophole manifests:

1. **Automatic derivation and explicit-hint precedence (zero extra TOML required for simple brokers/clients):**
   - Any pack declaring `[[intercept]] bin = "<bin>"` or loophole declaring `call_broker.program = "<bin>"` automatically registers a `keep_argv` hint for `<bin>` (`gh`, `aws`, `circleci`, and any third-party call broker).
   - Any loophole declaring `client_bin = "<bin>"` automatically registers a `keep_argv` self-hint for `<bin>` (catching agents that mistakenly wrap `yolo-journalctl`, `yolo-ps`, `yolo-log`, `yolo-serial`, `yolo-cglimit`, or `yolo-telemetry` in `yolo host-run`).
   - **Precedence and deduplication rule:** Auto-derived hints are deduplicated per `(pack, loophole, bin)`. Whenever a loophole declares explicit `[[host_command_hints]]` whose `commands` list includes `<bin>`, those explicit hints **suppress and replace** the auto-derived catch-all hint for `<bin>` on that loophole. For example, [`packs/git/loopholes/git-broker/loophole.toml`](../../packs/git/loopholes/git-broker/loophole.toml) declares `client_bin = "git"`; adding an explicit `[[host_command_hints]]` entry with `commands = ["git"]` and `subcommands = ["push", "fetch", "pull", "ls-remote", "clone"]` suppresses the catch-all `client_bin = "git"` self-hint, so local `git status`, `git commit`, and `git diff` do **not** match `git-broker`.
2. **Additive `[[host_command_hints]]` schema in `loophole.toml` (`internal/loopholedecl`):**

```toml
[[host_command_hints]]
commands = ["journalctl"]          # matched against filepath.Base(normalizedArgv[0])
subcommands = []                   # optional: match only when first non-flag arg is in this list
arg_globs = []                     # optional: match any command when an arg matches a path.Match glob
rewrite = "replace_bin"            # "replace_bin" | "keep_argv" | "template" | "advisory"
example = ""                       # required when rewrite == "template"; forbidden when "advisory"
narrowed_note = ""                 # required when rewrite == "advisory"; optional caveat otherwise
```

Static validation in `internal/loopholedecl` enforces:
- Each hint declares at least one entry in `commands` or `arg_globs`.
- `rewrite` is one of `""`, `"replace_bin"`, `"keep_argv"`, `"template"`, or `"advisory"`. When `""`, it defaults to `"template"` if `example != ""`, else `"replace_bin"` if `client_bin != ""`, else `"advisory"` if `narrowed_note != ""` (otherwise validation fails).
- `rewrite == "replace_bin"` requires non-empty `client_bin` on the loophole.
- `rewrite == "keep_argv"` requires non-empty `client_bin`, or a `[call_broker]` or `[brokered]` declaration on the loophole (preventing credential-only services with no CLI from ever declaring an executable `keep_argv` hint).
- `rewrite == "template"` requires non-empty `example`.
- `rewrite == "advisory"` requires non-empty `narrowed_note` and forbids non-empty `example` (declaring that the loophole is a companion or credential service rather than an executable in-jail CLI replacement for the matched command).
- Every `arg_globs` entry is a valid `path.Match` pattern (catching typos at `yolo config check` / `go test` time).

3. **Initial shipped pack hints:**

| Shipped pack / loophole | Source of hint | Matched host commands | Rewrite / in-jail tool |
| :--- | :--- | :--- | :--- |
| `journal` / `journal` | `[[host_command_hints]]` (`platforms = ["linux"]`) | `journalctl` | `replace_bin` → `yolo-journalctl <args...>` (`read` forces `--user`; `read_all` passes through) |
| `host-processes` / `host-processes` | `[[host_command_hints]]` (`platforms = ["linux", "darwin"]`) | `ps`, `pgrep`, `pstree` | `template` → `yolo-ps` (notes `--tree` and allowlisted `view` grant) |
| `macos-log` / `macos-log` | `[[host_command_hints]]` (`platforms = ["darwin"]`) | `log` with `subcommands = ["show", "stream"]` | `replace_bin` → `yolo-log <args...>` (`read` narrows to sandbox account; `read_all` passes through) |
| `serial` / `serial` | `[[host_command_hints]]` | `commands = ["minicom", "picocom", "cu", "stty", "tio"]` and `arg_globs = ["/dev/ttyUSB*", "/dev/ttyACM*", "/dev/cu.usb*", "/dev/serial/by-id/*"]` | `template` → `yolo-serial list` (notes `monitor`/`read`/`write` and `devices` glob grant) |
| `git` / `git-broker` | `[[host_command_hints]]` (suppresses auto-derived `client_bin = "git"`) | `git` with `subcommands = ["push", "fetch", "pull", "ls-remote", "clone"]` | `keep_argv` → `git <args...>` (plus live `evaluate` when enabled; local `git status`/`commit`/`diff` does not match) |
| `github` / `github-broker` | Automatic from `[[intercept]] bin = "gh"` | `gh` (non-credential forms) | `keep_argv` → `gh <args...>` (plus live `evaluate` when enabled) |
| `aws` / `aws-broker` | Automatic from `[[intercept]] bin = "aws"` / `call_broker.program = "aws"` | `aws` | `keep_argv` → `aws <args...>` (scoped S3/Cost Explorer CLI mediation, zero credentials in-jail; live `evaluate` when enabled) |
| `aws-auth` / `aws-auth` | `[[host_command_hints]]` | `aws` | `advisory` (never executable / never `allow`) — clarifies `aws-auth` serves narrowed AWS SSO credentials to Bedrock SDKs (`platform = "aws-bedrock"`, no `aws` CLI shipped); points to `packs/aws` (`aws-broker`) for scoped S3/CE `aws` CLI mediation and to running `aws sso login` directly in a host terminal to refresh the host SSO session |
| `circleci` / `circleci-broker` | Automatic from `call_broker.program = "circleci"` | `circleci` | `keep_argv` → `circleci <args...>` (live `evaluate` when enabled) |

4. **Pure argv wrapper normalization:** Before matching, strip leading `env` followed by `KEY=VAL` tokens (and optional `--`), and detect leading `sudo` (strip for matching and record `had_sudo = true` so advice notes honestly that `sudo` is absent in-jail and `yolo host-run` runs as the human user without adding `sudo` automatically). The fallback `yolo host-run` line always preserves the caller's exact validated `argv`.

### 3.4 Core `yolo` verb classification and safety guardrails (`HCH-D4`)

Core classifies its own `yolo` verbs (matched when `filepath.Base(normalizedArgv[0])` is `"yolo"` or the running launcher's base name) **before** loophole heuristics, plus one non-negotiable `gh` credential rule:

1. **Forbidden `host-run` targets (`decision: "deny"`, `layer: "policy"`, NO `yolo host-run` paste line emitted):**
   - **Human-only approval & ceiling verbs:** `yolo approve ...` (including `yolo approve --web`, which fails under pipes per [`browser-trust-boundary.md`](approval-experience/browser-trust-boundary.md)), `yolo config apply ...`, and `yolo allow ...`.
     - `actor: "human"`, `human_next: [<bare host-terminal command>]` (subject to the `HCH-D7` bypass-token guard), `agent_next: []`, `details.host_run_line: ""` (omitted), `details.host_command: <bare host-terminal command>`.
     - Explains plainly that approvals and ceiling edits are human actions run directly in a host terminal, never through `yolo host-run`.
   - **Credential-printing `gh` forms** (`hostrun.PrintsGHCredential(normalizedArgv)` — [`HX-D17`](../reference/host-run-mailbox.md#HX-D17)): `gh auth token`, `gh auth status -t/--show-token`, `gh config get` of a token key.
     - `actor: "agent"`, `agent_next: ["yolo access --json github"]`, `human_next: []`, `details.host_run_line: ""` (omitted).
     - Explains plainly that the host's `yolo host-run` refuses commands that print GitHub credentials and points to `github-broker`.
2. **In-jail-capable `yolo` verbs (`decision: "allow"`, `layer: "policy"`, `actor: "agent"`, `standing: "active"`):**
   - `yolo request ...` (runs directly in-jail to edit `yolo-jail.toml` / `yolo-jail.local.toml`, noting that the human then runs bare `yolo config apply` on the host).
   - `yolo config set|add|unset ...` when flags do **not** include `--user` (project/local edits work directly in-jail).
   - Read-only / in-jail verbs: `yolo access`, `yolo loopholes list`, `yolo config check|drift|dump|why`, `yolo history`, `yolo wait`, `yolo docs`, `yolo pack ls|explain|footprint|upgrade`, `yolo paths`.
   - `agent_next: [<formatted command>]` (subject to the `HCH-D7` bypass-token guard), `human_next: []`.
3. **Host-only non-approval `yolo` verbs (`decision: "ask"`, `layer: "policy"`, `actor: "human"`):**
   - `yolo pack add|remove ...`, `yolo config set|add|unset --user ...`, `yolo config migrate ...`, `yolo check ...`, `yolo stores ...`, `yolo prune ...`: valid `yolo host-run` targets; emit the exact `yolo host-run -C <YOLO_HOST_DIR> [--name <label>] -- <cmd>` line in `human_next` (subject to the `HCH-D7` guard) and `yolo wait <label>` (or `yolo host-run wait`) in `agent_next`.
   - Interactive host login verbs (`yolo auth login ...`, `yolo mcp-auth login ...`): emit the bare host-terminal command first in `human_next` (`details.host_command`) and note that interactive browser/TTY logins work best directly in a host terminal rather than under `yolo host-run`'s piped stdout.

### 3.5 Five-state truthful jail detection and host-OS propagation (`HCH-D5`)

For each catalog match compatible with the host OS, classify its truthful state in this jail. Only **executable** hints (`rewrite` in `replace_bin`, `keep_argv`, `template`) can enter `enabled_ready` or elevate to `decision: "allow"`; `advisory` hints (`rewrite == "advisory"`, such as `packs/aws-auth`) never claim an executable in-jail CLI:

| Match state | Evidence in `CheckSnapshot` | `DecisionEnvelope` projection | Advice emitted |
| :--- | :--- | :--- | :--- |
| **`enabled_ready`** | **Executable hint** (`rewrite != "advisory"`); live endpoint env (`YOLO_SERVICE_<SLUG>_ENDPOINT`) or cgroup socket present; neither `INERT` nor `NO_GRANT` env set; AND (grant snapshot shows an applicable `granted` kind, OR broker `evaluate` returned `"allow"`, OR executable loophole declares no grant table). | `decision: "allow"`, `layer: "policy"`, `actor: "agent"`, `standing: "active"` | Exact in-jail command in `agent_next` (and `details.in_jail_command`). If narrowed (e.g. `journal` `read` forces `--user`, or `host-processes` is allowlist-filtered), disclose the narrowing honestly and carry the fallback paste line in `details.host_run_line`. |
| **`enabled_needs_grant`** | **Executable hint**; pack/loophole is selected/published in this jail, OR Apple Container unadmitted, OR grant snapshot shows `requestable`/`pending`/`not_allowed`, OR broker `evaluate` returned `"ask"`/`"deny"` or timed out. | `decision: "ask"`, `layer: "precondition"` (or `"policy"` for broker `"ask"`), `standing: "missing"` | Exact next step from snapshot/broker: `yolo request <pack> <kind>` (`requestable`), bare `yolo config apply` (`pending`), bare `yolo allow <pack> on_request <kind>` + `yolo request ...` (`not_allowed`), `yolo access --ask -- <cmd>` (broker `ask`), or `yolo access -- <cmd>` (probe timeout) — **alongside** the one-off `yolo host-run` line + `yolo wait`. |
| **`enabled_advisory`** | **Advisory hint** (`rewrite == "advisory"`); pack/loophole is selected or live in this jail (e.g. `aws-auth` active for a Bedrock profile). | Never elevates to `allow`; keeps `decision: "ask"`, `actor: "human"` (unless another executable match is `enabled_ready`) | Discloses `narrowed_note` honestly (e.g. `aws-auth` serves narrowed AWS SSO credentials to Bedrock SDKs only and does not provide an in-jail `aws` CLI) alongside any executable match or the one-off `yolo host-run` line. |
| **`available_not_selected`** | Present in embedded `packs.FS`, not selected in this jail, and `platforms` includes `host_os` (or is empty). Carries `advisory: true` when `rewrite == "advisory"`. | `decision: "ask"`, `layer: "precondition"`, `actor: "human"`, `standing: "missing"` | Disclose pack + loophole (`<access>` or `narrowed_note`), derive exact enablement commands from `loophole.toml` (`yolo pack add <pack>`, plus `yolo request` / bare `yolo allow` / user setting as declared, noting next-relaunch timing for pack add), **alongside** the one-off `yolo host-run` line + `yolo wait`. |
| **`platform_incompatible`** | `platforms` non-empty and excludes `host_os`. | Filtered out of primary matches | Omitted so Linux jails never suggest `macos-log` for a `log` command and macOS jails never suggest `journal` for `journalctl`. |

**Host-OS propagation (`YOLO_HOST_OS`):** Containers running on Podman Machine or Apple Container on macOS report `runtime.GOOS == "linux"` inside the guest while their host is `darwin`. Define `paths.HostOSEnv = "YOLO_HOST_OS"` in [`internal/paths/paths.go`](../../internal/paths/paths.go) and emit the launcher's `runtime.GOOS`:
- Container launches: append `-e paths.HostOSEnv+"="+runtime.GOOS` in [`internal/cli/run/assemble.go`](../../internal/cli/run/assemble.go#L773-L774) beside `paths.JailBackendEnv`, updating the golden container argv in [`internal/cli/run/assemble_test.go`](../../internal/cli/run/assemble_test.go#L588-L591), the closed `sealedEnvAllowlist` in [`internal/cli/run/seal_test.go`](../../internal/cli/run/seal_test.go#L38-L54), and `knownLaunchYOLOEnvNames` in [`internal/cli/run/unknownlaunchenv.go`](../../internal/cli/run/unknownlaunchenv.go#L56-L75) (so nested launches never warn about an unknown `YOLO_HOST_OS`).
- `macos-user` launches: set `paths.HostOSEnv` on `sandboxEnv` in [`internal/macosuser/runplan.go`](../../internal/macosuser/runplan.go#L844-L847) beside `paths.HostLoopbackEnvVar` and `paths.LaunchIDEnv`, pinned in [`internal/macosuser/serviceprobe_test.go`](../../internal/macosuser/serviceprobe_test.go).
- Backward-compatible fallback for already-running jails predating `YOLO_HOST_OS`: infer `"darwin"` when `runtime.GOOS == "darwin"`, `YOLO_JAIL_BACKEND` is `"macos-user"` or `"container"`, or `YOLO_HOST_DIR` starts with `"/Users/"`; otherwise default to `"linux"`.

### 3.6 Multi-match ordering and unmatched host commands (`HCH-D6`)

- **Multiple matches** (most notably `aws`, matching both `packs/aws` [`aws-broker`, executable `keep_argv`] and `packs/aws-auth` [`aws-auth`, `advisory`]): sort deterministically by `(stateRank, packName, loopholeName)` where:
  - `0` = `enabled_ready` (executable only)
  - `1` = `enabled_needs_grant` (executable only)
  - `2` = `available_not_selected` (executable)
  - `3` = `enabled_advisory` (`advisory`)
  - `4` = `available_not_selected` (`advisory`)
  - Only an executable `enabled_ready` match (rank `0`) elevates the check to `decision: "allow"` with `agent_next` set to its in-jail command, while keeping all matches in `details.matches[]`.
  - Concretely for `aws s3 ls`:
    - When `packs/aws` (`aws-broker`) is live: broker `evaluate` decides `enabled_ready` (`allow`, `agent_next: ["aws s3 ls"]`) or `enabled_needs_grant` (`ask`, pointing to `yolo access --ask -- aws s3 ls`).
    - When `packs/aws-auth` is live (Bedrock jail) and `packs/aws` is **not** selected: `packs/aws` ranks first (`available_not_selected`, rank `2`) and `packs/aws-auth` ranks second (`enabled_advisory`, rank `3`). The check emits `decision: "ask"` (never `allow`, never `agent_next: ["aws s3 ls"]`), discloses that `aws-auth` serves Bedrock SDK credentials only (no `aws` CLI), offers `yolo pack add aws` + `call_roots.aws`, and provides the one-off `yolo host-run` line.
    - When neither is selected: discloses `packs/aws` (scoped S3/Cost Explorer CLI mediation with zero credentials in-jail) first and `packs/aws-auth` (Bedrock SSO credential service, advisory; host `aws sso login` refreshes the SSO session) second, alongside the single one-off `yolo host-run` line.
- **Unmatched ordinary host commands** (e.g. `brew upgrade`, `systemctl restart foo`): emit `decision: "ask"`, `layer: "policy"`, `actor: "human"`, `standing: "not-applicable"`, `side_effects: "none"`, `human_next: ["yolo host-run -C <YOLO_HOST_DIR> [--name <label>] -- <cmd>"]` (subject to the `HCH-D7` bypass-token guard), and `agent_next: ["yolo wait <label>" | "yolo host-run wait"]`.

### 3.7 Goldfish `DecisionEnvelope` schema and validation invariants (`HCH-D7`)

Every JSON output of `yolo host-run check --json` (and in-jail `yolo host-run --json`) emits one schema-v1 `decision.DecisionEnvelope` passing `decision.Validate(env)` with zero violations:

- Always sets `schema_version: 1`, non-nil `agent_next` and `human_next` slices, and `side_effects: "none"`.
- Never pairs `layer: "policy"` + `standing: "active"` with `decision != "allow"` (active brokers returning `"ask"` emit `standing: "missing"` because approval standing is absent, satisfying `decision.Validate`).
- Always populates the named `actor`'s `*_next` slice whenever `decision != "allow"`.
- **Uniform bypass-token projection rule for `--force` / `--no-verify`:** `decision.Validate` ([`vendor/github.com/mschulkind-oss/goldfish/pkg/decision/decision.go`](../../vendor/github.com/mschulkind-oss/goldfish/pkg/decision/decision.go)) simultaneously enforces `checkNoBypass` (rejecting exact whitespace-delimited tokens `"--force"` and `"--no-verify"` inside every `agent_next` and `human_next` entry) and `decision != "allow" && actor == "human" => len(human_next) > 0` (and `actor == "agent" => len(agent_next) > 0`). To satisfy both invariants on **every** possible caller `argv` without ever mutating or silently stripping flags from the caller's command:
  1. Always store the exact verbatim command in `details` (`details.host_run_line` for host-run paste lines, `details.host_command` for bare host-terminal commands, and `details.in_jail_command` for in-jail commands), and always print the exact verbatim command in plain human output (`RenderHuman`).
  2. In `ProjectEnvelope`, check each caller-derived `agent_next` and `human_next` string with `hasForbiddenBypassToken(s)` (matching `strings.Fields(s)` against `"--force"` and `"--no-verify"`). Whenever a caller-derived entry contains either token, append a diagnostic note to `details.warnings[]` and replace that `*_next` entry with a bypass-free action pointing at the exact `details` field:
     - Host-run paste line (`human_next`): `"Run the validated host-run line in details.host_run_line on the host after confirming the force/no-verify flag is intended"`
     - Bare host-terminal command (`human_next`): `"Run the command in details.host_command directly in a host terminal after confirming the force/no-verify flag is intended"`
     - In-jail command (`agent_next`): `"Run the command in details.in_jail_command in-jail after confirming the force/no-verify flag is intended"`
  3. Unit tests run `decision.Validate(env)` across every checker branch, explicitly including unmatched `brew reinstall --force`, `custom-tool --no-verify`, and `git push --force`.
- Structured `details` payload (`schema: "yolo.host-command-check/1"`):

```json
{
  "schema": "yolo.host-command-check/1",
  "in_jail": true,
  "host_os": "linux",
  "host_dir_set": true,
  "snapshot_state": "present",
  "had_sudo": false,
  "in_jail_command": "yolo-journalctl -u foo",
  "host_command": "",
  "host_run_line": "yolo host-run -C /home/you/code/app --name logs-1 -- journalctl -u foo",
  "wait_command": "yolo wait logs-1",
  "matches": [
    {
      "pack": "journal",
      "loophole": "journal",
      "state": "enabled_ready",
      "advisory": false,
      "client_bin": "yolo-journalctl",
      "access": "read the host's journal",
      "in_jail_command": "yolo-journalctl -u foo",
      "grant_standing": { "read": "granted", "read_all": "not_allowed" },
      "narrowed_note": "The `read` grant forces --user; use host-run or request `read_all` for system-wide logs.",
      "enable_commands": []
    }
  ],
  "warnings": []
}
```

### 3.8 Minimal briefing steering without cheat-sheet duplication (`HCH-D8`)

Keep the live `yolo` binary as the sole source of truth and stay strictly inside `coreBudget = 1800` bytes ([`briefingbudget_test.go`](../../internal/jailcontent/briefingbudget_test.go)):

- **Always-loaded core ([`briefingcore.go`](../../internal/jailcontent/briefingcore.go#L38-L42)):** update the existing single `Host-only work` bullet (adding ~45 bytes, zero new bullets) to steer agents to run `yolo host-run check [--name <id>] -- <cmd>` first. Update the two exact-substring expectations in `TestTheJailBriefingFrontLoadsHostOnlyWork` ([`briefing_hostrun_test.go`](../../internal/jailcontent/briefing_hostrun_test.go#L9-L44) — currently `"Need host environment/capability? Request \`yolo host-run\`"` and `"check active loopholes first"`) to pin the new `yolo host-run check` wording while preserving the front-loading invariant (`yolo host-run` before `yolo approve`) and every other assertion (`yolo wait`, `yolo approve`, `yolo config apply`, `yolo allow`).
- **On-demand topic (`hostRunSection()` in [`briefing.go`](../../internal/jailcontent/briefing.go#L564-L616), rendered into `jail-mechanics/topics/host-requests.md`):** add 2 lines instructing the agent to run `yolo host-run check [--json] [--name <fresh-label>] -- <command>` first so yolo checks active/available loopholes and brokers and formats the exact command, pinned in `TestRenderBuiltinSkillsKeepsHostRunProcedureInHostRequestsTopic` ([`briefing_hostrun_test.go`](../../internal/jailcontent/briefing_hostrun_test.go#L46-L73)).
- **Forbidden:** never embed a static loophole-to-command table in `briefingcore.go`, `briefing.go`, or `builtinskills/`.

---

## 4. Failure paths, degenerate inputs, and observability

| Scenario | Behavior | Observable signal |
| :--- | :--- | :--- |
| **Missing `--`, empty argv after `--`, unknown flag before `--`, invalid `--name`, or bad `--format`** | `ParseHostArgs` / flag parser rejects before any snapshot or heuristic runs; nothing executes. | Stderr usage error naming `yolo host-run check --help`; empty stdout; exit `2` (`check`) or `64` (bare). |
| **Unsafe control/bidi rune or paste line `>300` bytes** | `hostrun.CheckLine` rejects before emitting any paste line. | Stderr error naming the offending rune or length; no paste line printed; exit `2` (`check`) or `64` (bare). |
| **`YOLO_HOST_DIR` unset in-jail** | Formats paste line without `-C`; sets `details.host_dir_set = false`. | Prints existing note that the human must run it from a terminal inside the workspace. |
| **Full path binary (`/usr/bin/journalctl`) or `env K=V` / `sudo` wrapper** | Normalizes base command name for matching while keeping original validated `argv` in `details.host_run_line`. | Matches `journal`; sets `details.had_sudo = true` and adds honest note when `sudo` was present. |
| **User command containing `--force` or `--no-verify`** | Preserves exact verbatim command in `details.host_run_line` / `details.host_command` / `details.in_jail_command` and in plain human output; projects bypass-free pointer into `human_next` / `agent_next` per [`HCH-D7`](#HCH-D7). | `decision.Validate` passes with zero violations; `details.warnings[]` records the projection note. |
| **`<workspace>/.yolo/access/<YOLO_LAUNCH_ID>.json` missing, symlinked, or corrupt** | `loopholegrant.ReadSnapshot` failure caught; degrades to endpoint env + `INERT`/`NO_GRANT` markers without failing the check. | `details.snapshot_state = "absent"`; advice stays truthful and notes relaunch for full grant snapshot. |
| **Selected live broker `evaluate` times out (`2s`) or returns malformed JSON** | Context cancels probe cleanly; degrades to `enabled_needs_grant` / static broker guidance pointing to `yolo access -- <cmd>`. | Warning recorded in `details.warnings[]`; never hangs or crashes. |
| **Unreadable third-party pack under `YOLO_PACK_ROOT`** | Skips only the broken pack; embedded `packs.FS` catalog still evaluates cleanly. | Diagnostic entry in `details.warnings[]`; shipped loopholes still discovered. |
| **`yolo host-run check` run on the host (`!config.InJail()`)** | Reports that the caller is already on the host and can run the command directly without `yolo host-run`. | `decision: "allow"`, `actor: "human"`, exit `0`, zero side effects. |
| **`yolo host-run check -- <cmd>` on Apple Container** | Detects `isAppleContainerUnadmitted` for host-service loopholes. | Discloses Apple Container host-service limitation honestly and offers `yolo --setup podman-self` or one-off `yolo host-run`. |

### What done looks like

- Inside a jail with `journal` granted (`read`), `yolo host-run check --json -- journalctl -u foo` exits `0`, prints a valid `DecisionEnvelope` (`decision: "allow"`, `agent_next: ["yolo-journalctl -u foo"]`), and creates zero files in `$HOME`, `$TMPDIR`, or the workspace.
- Inside a jail without `journal` selected, `yolo host-run check --name logs-1 -- journalctl -u foo` exits `4` and prints both the permanent enablement path (`yolo pack add journal`, `yolo request journal read`, `yolo config apply`) and the ready-to-paste `yolo host-run -C <YOLO_HOST_DIR> --name logs-1 -- journalctl -u foo` + `yolo wait logs-1` lines.
- Inside a jail with `git` selected, `yolo host-run check -- git status` does **not** trigger `git-broker`, while `yolo host-run check -- git push origin feat` queries `git-broker` `evaluate`.
- Inside a jail, `yolo host-run check -- yolo approve r-123` (and bare `yolo host-run -- yolo approve r-123`) refuses to emit a `yolo host-run` paste line, sets `decision: "deny"`, and prints bare `yolo approve r-123` for the human's host terminal.
- Inside a jail, `yolo host-run check -- gh auth token` refuses to emit a `yolo host-run` paste line and points to `github-broker`.
- Inside a Bedrock jail with `aws-auth` active and `packs/aws` unselected, `yolo host-run check --json -- aws s3 ls` exits `4` (`decision: "ask"`, never `allow`), reports `aws` (`aws-broker`) as `available_not_selected` and `aws-auth` as `enabled_advisory` (Bedrock SDK credentials only, no `aws` CLI), and provides the one-off `yolo host-run` line; with `packs/aws` live, it reports the live broker `evaluate` verdict.
- Inside a jail, `yolo host-run check --json -- brew reinstall --force` exits `4`, passes `decision.Validate` with zero violations, preserves the verbatim paste line in `details.host_run_line`, and populates `human_next` with the bypass-free pointer.
- On Linux vs macOS hosts (`YOLO_HOST_OS`), `log show` matches `macos-log` only on `darwin` and `journalctl` matches `journal` only on `linux`.
- Existing `internal/cli/hostrun_test.go`, `internal/jailcontent/briefingbudget_test.go`, and `internal/jailcontent/briefing_hostrun_test.go` stay green, and `clitest.AssertZeroSideEffects` passes for `yolo host-run check`.

---

## 5. Risks and mitigations

| Risk | Mitigation |
| :--- | :--- |
| **False-positive heuristics on generic command names** (e.g. a local script named `log` on Linux triggering `macos-log`, or local `git status` triggering `git-broker` via `client_bin = "git"`). | Gate `macos-log` on `platforms = ["darwin"]` **and** `subcommands = ["show", "stream"]`; enforce explicit-hint precedence so `git-broker`'s `[[host_command_hints]]` suppresses its auto-derived `client_bin = "git"` catch-all and matches only remote-touching subcommands (`push`, `fetch`, `pull`, `ls-remote`, `clone`). |
| **Credential-only services (`aws-auth`) falsely returning `allow` for CLI commands** when active without shipping a CLI binary. | Require `rewrite = "advisory"` (validated in `loopholedecl`) for services with no `client_bin`/`call_broker`/`brokered`, and classify them as `enabled_advisory` so they never elevate to `decision: "allow"` ([`HCH-D3`](#HCH-D3), [`HCH-D5`](#HCH-D5)). |
| **User commands carrying `--force` / `--no-verify` tripping `decision.Validate`** against either `checkNoBypass` or non-empty `human_next`/`agent_next`. | Uniform bypass-token projection in `ProjectEnvelope` keeps the verbatim command in `details` and plain text while emitting a bypass-free `*_next` pointer ([`HCH-D7`](#HCH-D7)). |
| **Broken backward compatibility on bare in-jail `yolo host-run -- <cmd>`** breaking `hostrun_test.go` or `&&` chaining. | Keep bare in-jail `yolo host-run` at exit `64` on stderr with the existing `yolo host-run:` / `"nothing ran here"` / paste-line / `yolo wait` framing for ordinary commands ([`HCH-D1`](#HCH-D1)). |
| **Silent disk side effects from `packload.Embedded()`** failing Goldfish `clitest.AssertZeroSideEffects`. | Decode shipped manifests directly in-memory from `packs.FS` via `io/fs` (`loopholedecl` / `packdecl`), never calling `packload.Embedded()` materialization ([`HCH-D2`](#HCH-D2)). |
| **Stale hardcoded loophole list drifting from `packs/`** when a pack is renamed or added. | Zero hardcoded loophole table in core; hints derive from `[[intercept]]`, `call_broker`, `client_bin`, and `[[host_command_hints]]` in `loophole.toml` ([`HCH-D3`](#HCH-D3)). |
| **Briefing budget regression** pushing the always-loaded core past 1,800 bytes. | Update only the existing `Host-only work` bullet (~45 bytes delta) with zero cheat-sheets, pinned by `TestTheCoreFitsItsBudget` ([`HCH-D8`](#HCH-D8)). |

---

## 6. Decision Ledger

All `HCH-D1` through `HCH-D8` rows below are **designer's decisions (reversible by the owner)** grounded in [`item-idea-9c4cc1ed6f.txt`](../intake/item-idea-9c4cc1ed6f.txt) and standing repository rulings.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="HCH-D1"></a>`HCH-D1` | **Designer's decision (reversible by owner):** Add read-only `yolo host-run check [--json\|--format json] [-C DIR] [--name LABEL] -- <cmd>` (stdout, Goldfish exits `0`/`4`/`2`/`1`), route in-jail bare `yolo host-run [--json] -- <cmd>` through the same engine while preserving exit `64` (`HX-D42`), and add a non-broker catalog hint to `yolo access -- <cmd>` (preserving exit `69`). | 2026-12-17 | [§3.1](#31-cli-surface-streams-and-exit-codes-hch-d1) | No |
| <a id="HCH-D2"></a>`HCH-D2` | **Designer's decision (reversible by owner):** Separate pure `internal/hostcmdcheck` evaluation, `DecisionEnvelope` projection, and human rendering from a zero-write `CollectSnapshot` shell that reads `packs.FS` in-memory, `YOLO_PACK_ROOT` read-only, `loopholegrant.ReadSnapshot`, env markers, and an optional `2s`-bounded read-only broker `evaluate` RPC. | 2026-12-17 | [§3.2](#32-pure-checker-core-separated-from-effectful-environment-collection-hch-d2) | No |
| <a id="HCH-D3"></a>`HCH-D3` | **Designer's decision (reversible by owner):** Derive loophole/broker command hints declaratively — automatically from `[[intercept]]`, `call_broker.program`, and `client_bin` (suppressed when an explicit hint covers the same command), plus an additive validated `[[host_command_hints]]` table supporting `replace_bin`, `keep_argv`, `template`, and non-executable `advisory` — keeping core free of any hardcoded loophole table ([`OQ-A6`](../reference/loophole-system.md#oq-a6), [`OQ-A10`](../reference/loophole-system.md#oq-a10)). | 2026-12-17 | [§3.3](#33-manifest-driven-loophole-hints-and-automatic-derivation-hch-d3) | No |
| <a id="HCH-D4"></a>`HCH-D4` | **Designer's decision (reversible by owner):** Classify core `yolo` verbs and `gh` credential forms ahead of loophole heuristics: refuse to emit `yolo host-run` paste lines for `yolo approve`, `yolo config apply`, `yolo allow` (printing the bare host command instead) and `hostrun.PrintsGHCredential` forms (`HX-D17`); direct in-jail `yolo` verbs (`request`, project/local `config set/add/unset`, read-only verbs) to run directly in-jail. | 2026-12-17 | [§3.4](#34-core-yolo-verb-classification-and-safety-guardrails-hch-d4) | No |
| <a id="HCH-D5"></a>`HCH-D5` | **Designer's decision (reversible by owner):** Classify each matched loophole/broker truthfully across five states (`enabled_ready`, `enabled_needs_grant`, `enabled_advisory`, `available_not_selected`, `platform_incompatible`) where only executable hints can enter `enabled_ready`, and propagate `YOLO_HOST_OS` (`paths.HostOSEnv`) from container (`assemble.go`, `unknownlaunchenv.go`, `seal_test.go`) and `macos-user` (`runplan.go`) launches with backward-compatible fallback inference for already-running jails. | 2026-12-17 | [§3.5](#35-five-state-truthful-jail-detection-and-host-os-propagation-hch-d5) | No |
| <a id="HCH-D6"></a>`HCH-D6` | **Designer's decision (reversible by owner):** Sort multi-match commands (such as `aws` matching executable `aws` broker and advisory `aws-auth`) deterministically by `(stateRank, packName, loopholeName)` with executable matches ahead of advisory matches, elevating only an executable `enabled_ready` match to `allow` and concisely disclosing both options alongside the one-off `yolo host-run` line when no executable match is ready. | 2026-12-17 | [§3.6](#36-multi-match-ordering-and-unmatched-host-commands-hch-d6) | No |
| <a id="HCH-D7"></a>`HCH-D7` | **Designer's decision (reversible by owner):** Project every checker JSON response as a schema-v1 `decision.DecisionEnvelope` (`side_effects: "none"`, structured `details` with `schema: "yolo.host-command-check/1"`) with a uniform `--force`/`--no-verify` bypass-token projection guard preserving verbatim commands in `details` so every branch passes `decision.Validate` and `clitest.AssertZeroSideEffects`. | 2026-12-17 | [§3.7](#37-goldfish-decisionenvelope-schema-and-validation-invariants-hch-d7) | No |
| <a id="HCH-D8"></a>`HCH-D8` | **Designer's decision (reversible by owner):** Keep the live binary as the single source of truth by updating only the existing `Host-only work` core briefing bullet (within the 1,800-byte core budget) and adding a two-line pointer in the `host-requests` topic, with zero duplicated loophole cheat-sheets. | 2026-12-17 | [§3.8](#38-minimal-briefing-steering-without-cheat-sheet-duplication-hch-d8) | No |

---

## 7. Queue hand-off

### Add manifest host-command hints and launch host OS

Core must not hardcode a table of shipped loophole names, because loopholes belong to packs and third-party packs need to participate in command discovery on equal footing. Meanwhile, containers running inside a macOS virtual machine report Linux as their guest operating system, so without the launcher's host operating system a checker cannot tell whether a macOS log command belongs to the macOS log bridge or whether a Linux journal command belongs to the systemd journal bridge. Adding an optional, statically validated host-command hint declaration to loophole manifests, populating the shipped loophole packs, and propagating the host operating system into every launch gives the host-command checker truthful, pack-owned metadata with zero hardcoded loophole lists in core.

- **Outcomes:**
  - Declare and validate optional host-command hint entries on loophole manifests (including non-executable advisory notes) so packs own which host commands map to their in-jail tools or companion services.
  - Populate host-command hints across the shipped journal, host-processes, macOS log, serial, git, and AWS auth loophole packs.
  - Propagate the launcher's host operating system into container and macOS native jail environments, and register the new variable across the sealed-build allowlist, launch-env census, and golden launch tests.
- **Agent Details:**
  - **Ref:** [`docs/design/host-command-checker.md#33-manifest-driven-loophole-hints-and-automatic-derivation-hch-d3`](host-command-checker.md#33-manifest-driven-loophole-hints-and-automatic-derivation-hch-d3), [`#35-five-state-truthful-jail-detection-and-host-os-propagation-hch-d5`](host-command-checker.md#35-five-state-truthful-jail-detection-and-host-os-propagation-hch-d5) (`HCH-D3`, `HCH-D5`).
  - **Where:** `internal/loopholedecl/`, `internal/paths/paths.go`, `internal/paths/paths_test.go`, `internal/cli/run/assemble.go`, `internal/cli/run/assemble_test.go`, `internal/cli/run/seal_test.go`, `internal/cli/run/unknownlaunchenv.go`, `internal/cli/run/unknownlaunchenv_test.go`, `internal/macosuser/runplan.go`, `internal/macosuser/serviceprobe_test.go`, `packs/journal/loopholes/journal/loophole.toml`, `packs/host-processes/loopholes/host-processes/loophole.toml`, `packs/macos-log/loopholes/macos-log/loophole.toml`, `packs/serial/loopholes/serial/loophole.toml`, `packs/git/loopholes/git-broker/loophole.toml`, `packs/aws-auth/loopholes/aws-auth/loophole.toml`.
  - **Verify:** `go test -short ./internal/loopholedecl ./internal/packload ./internal/paths ./internal/cli/run ./internal/macosuser`; assert valid/invalid `[[host_command_hints]]` validation cases (including `advisory` and `keep_argv` requirements), every shipped `loophole.toml` decoding cleanly via `internal/loopholedecl`, and `YOLO_HOST_OS` emitted and registered across container (`assemble_test.go`, `seal_test.go`, `unknownlaunchenv_test.go`) and `macos-user` (`serviceprobe_test.go`) launch tests.

<!-- tillr: item id="item-build-host-command-hints-schema" seat="build" paths="internal/loopholedecl/,internal/paths/paths.go,internal/paths/paths_test.go,internal/cli/run/assemble.go,internal/cli/run/assemble_test.go,internal/cli/run/seal_test.go,internal/cli/run/unknownlaunchenv.go,internal/cli/run/unknownlaunchenv_test.go,internal/macosuser/runplan.go,internal/macosuser/serviceprobe_test.go,packs/journal/loopholes/journal/loophole.toml,packs/host-processes/loopholes/host-processes/loophole.toml,packs/macos-log/loopholes/macos-log/loophole.toml,packs/serial/loopholes/serial/loophole.toml,packs/git/loopholes/git-broker/loophole.toml,packs/aws-auth/loopholes/aws-auth/loophole.toml" from="item-idea-9c4cc1ed6f" prose="2" -->

- **c1:** Add the optional `HostCommandHint` (`[[host_command_hints]]`) schema to `internal/loopholedecl/` supporting `commands`, `subcommands`, `arg_globs`, `rewrite` (`replace_bin` | `keep_argv` | `template` | `advisory`), `example`, and `narrowed_note`, keeping `internal/loopholedecl` a pure leaf package (`HCH-D3`).
- **c2:** Validate `[[host_command_hints]]` statically in `internal/loopholedecl/` (non-empty `commands` or `arg_globs`, valid `rewrite` enum and defaults, required `client_bin` for `replace_bin`, required `client_bin`/`call_broker`/`brokered` for `keep_argv`, required `example` for `template`, required `narrowed_note` and forbidden `example` for `advisory`, valid `path.Match` globs) with unit tests covering every rejection and default (`HCH-D3`).
- **c3:** Populate `[[host_command_hints]]` on the six shipped loophole manifests (`journal`, `host-processes`, `macos-log`, `serial`, `git-broker`, and `advisory` on `aws-auth`) per [§3.3](#33-manifest-driven-loophole-hints-and-automatic-derivation-hch-d3) and verify all shipped manifest tests pass (`HCH-D3`).
- **c4:** Define `paths.HostOSEnv = "YOLO_HOST_OS"` in `internal/paths/paths.go`, emit `runtime.GOOS` in container launch assembly (`internal/cli/run/assemble.go`) and `macos-user` plan env construction (`internal/macosuser/runplan.go`), register `paths.HostOSEnv` in `knownLaunchYOLOEnvNames` (`internal/cli/run/unknownlaunchenv.go`) and `sealedEnvAllowlist` (`internal/cli/run/seal_test.go`), and pin both backends in `internal/cli/run/assemble_test.go` and `internal/macosuser/serviceprobe_test.go` (`HCH-D5`).

### Add Goldfish host-command checker engine and CLI

Agents inside a jail currently receive a blind host-run paste line even when an active loophole or broker already satisfies their request, when a shipped pack could enable the capability cleanly, or when wrapping a human-only approval verb or credential-printing command violates a standing boundary. Building a pure, zero-side-effect host-command checker engine and wiring it into the host-run check subcommand, the in-jail host-run fallback, and the access command's unmatched-broker path turns the live binary into a self-teaching decision aid with structured JSON and plain human-readable advice.

- **Outcomes:**
  - Evaluate proposed host commands purely against in-memory shipped packs, selected third-party packs, launch grant standings, live endpoints, host OS, and bounded read-only broker predictions with zero disk writes.
  - Refuse to wrap human-only approval verbs and credential-printing GitHub commands in host-run paste lines, direct in-jail verbs and granted executable loopholes to run directly, keep advisory credential services from falsely allowing CLI commands, and disclose unselected or ungranted packs alongside the one-off paste line.
  - Expose the checker via the read-only host-run check subcommand with validated JSON and human-readable output, enrich bare in-jail host-run without breaking its exit-64 contract, and add a discovery pointer when the access command finds no selected broker.
- **Agent Details:**
  - **Ref:** [`docs/design/host-command-checker.md#31-cli-surface-streams-and-exit-codes-hch-d1`](host-command-checker.md#31-cli-surface-streams-and-exit-codes-hch-d1) through [`#37-goldfish-decisionenvelope-schema-and-validation-invariants-hch-d7`](host-command-checker.md#37-goldfish-decisionenvelope-schema-and-validation-invariants-hch-d7) (`HCH-D1`–`HCH-D7`).
  - **Where:** `internal/hostcmdcheck/` (new package), `internal/cli/hostrun.go`, `internal/cli/hostrun_test.go`, `internal/cli/access.go`, `internal/cli/access_test.go`, `internal/cli/help.go`, `internal/cli/docs_test.go`.
  - **Verify:** `go test -short -race ./internal/hostcmdcheck ./internal/cli`; assert every branch (including commands carrying `--force`/`--no-verify`) passes `decision.Validate`, `clitest.AssertZeroSideEffects` passes on `yolo host-run check`, existing `hostrun_test.go` assertions remain green, and `yolo host-run --help` / `yolo docs` document `check`.

<!-- tillr: item id="item-build-host-command-checker-engine-and-cli" seat="build" blocked_by="item-build-host-command-hints-schema" paths="internal/hostcmdcheck/,internal/cli/hostrun.go,internal/cli/hostrun_test.go,internal/cli/access.go,internal/cli/access_test.go,internal/cli/help.go,internal/cli/docs_test.go" from="item-idea-9c4cc1ed6f" prose="2" -->

- **c1:** Implement the pure `internal/hostcmdcheck` engine (`Evaluate`, `ProjectEnvelope`, `RenderHuman`) covering `env`/`sudo` argv normalization, core `yolo` verb classification (refusing `approve`/`config apply`/`allow` wrapping, directing in-jail verbs directly, handling host-only verbs), `hostrun.PrintsGHCredential` refusal, manifest-derived + `[[host_command_hints]]` matching (with explicit-hint suppression of auto-derived `client_bin` hints), five-state standing classification (`enabled_ready`, `enabled_needs_grant`, `enabled_advisory`, `available_not_selected`, `platform_incompatible`), deterministic multi-match ordering, and the uniform `--force`/`--no-verify` bypass-token projection guard (`HCH-D2`–`HCH-D7`).
- **c2:** Implement read-only `CollectSnapshot` decoding `packs.FS` in-memory (zero `packload.Embedded()` disk writes), reading `YOLO_PACK_ROOT` and `loopholegrant.ReadSnapshot` read-only, resolving `YOLO_HOST_OS` with fallback inference, and probing a single live selected executable broker's read-only `evaluate` RPC under a `2s` timeout with graceful degradation (`HCH-D2`, `HCH-D5`).
- **c3:** Wire `yolo host-run check [--json|--format json] [-C DIR] [--name LABEL] -- COMMAND [ARG...]` in `internal/cli/hostrun.go` (stdout, Goldfish exits `0`/`4`/`2`/`1`, host-side `allow` mode, zero side effects) and route in-jail `hostRunReadyLine` through the same engine while preserving exit `64` and `HX-D42` framing (`HCH-D1`).
- **c4:** Add the read-only catalog discovery hint to `runAccessCommand` in `internal/cli/access.go` when no selected broker handles `command[0]`, preserving exit `69` and existing broker `evaluate`/`--ask` paths, and update `hostRunUsage` / `yolo docs` help (`HCH-D1`).
- **c5:** Add comprehensive unit tests covering every state (`enabled_ready`, `enabled_needs_grant`, `enabled_advisory` for active `aws-auth` on `aws s3 ls`, `available_not_selected`, `platform_incompatible`, unmatched, local `git status` non-match vs `git push` match, multi-match `aws`, approval refusal, `gh` credential refusal, `--force`/`--no-verify` projection, Apple Container, missing snapshot, broker timeout, on-host check), pinning `decision.Validate` and `clitest.AssertZeroSideEffects` (`HCH-D3`–`HCH-D7`).

### Route jail briefings through the host-command checker

Even a self-teaching host-command checker does no good if freshly started agents never learn to invoke it before handing a host command to the human. At the same time, always-loaded jail briefings carry a strict byte budget and forbid duplicating static loophole cheat-sheets that drift as packs change. Updating the existing single host-work bullet in the briefing core and adding a two-line pointer in the on-demand host-requests topic steers every agent straight to the live checker while keeping the briefing compact and single-sourced.

- **Outcomes:**
  - Update the always-loaded host-work bullet in the briefing core to steer agents to run the host-command checker first while staying inside the core byte budget.
  - Add a brief pointer in the generated host-requests topic naming the host-command checker as the first step before formatting a host-run line, with zero duplicated loophole tables.
  - Pin the updated wording and briefing budget invariants with call-site tests.
- **Agent Details:**
  - **Ref:** [`docs/design/host-command-checker.md#38-minimal-briefing-steering-without-cheat-sheet-duplication-hch-d8`](host-command-checker.md#38-minimal-briefing-steering-without-cheat-sheet-duplication-hch-d8) (`HCH-D8`).
  - **Where:** `internal/jailcontent/briefingcore.go`, `internal/jailcontent/briefing.go`, `internal/jailcontent/briefing_hostrun_test.go`, `internal/jailcontent/briefingbudget_test.go`.
  - **Verify:** `go test -short ./internal/jailcontent`; assert `TestTheCoreFitsItsBudget`, `TestTheJailBriefingFrontLoadsHostOnlyWork`, `TestRenderBuiltinSkillsKeepsHostRunProcedureInHostRequestsTopic`, and `TestNoBuiltinSkillRoutesAnApprovalThroughHostRun` all pass with the new checker pointer pinned.

<!-- tillr: item id="item-build-host-command-checker-briefing-pointer" seat="build" blocked_by="item-build-host-command-checker-engine-and-cli" paths="internal/jailcontent/briefingcore.go,internal/jailcontent/briefing.go,internal/jailcontent/briefing_hostrun_test.go,internal/jailcontent/briefingbudget_test.go" from="item-idea-9c4cc1ed6f" prose="2" -->

- **c1:** Update the existing `Host-only work` bullet in `internal/jailcontent/briefingcore.go` to steer agents to `yolo host-run check [--name <id>] -- <cmd>` first without adding a new bullet or duplicating any loophole list (`HCH-D8`).
- **c2:** Add a 1–2 line pointer in `hostRunSection()` (`internal/jailcontent/briefing.go`) naming `yolo host-run check [--json] [--name <fresh-label>] -- <command>` as the live self-teaching step before handing the human a `yolo host-run` line (`HCH-D8`).
- **c3:** Update the exact-substring expectations in `TestTheJailBriefingFrontLoadsHostOnlyWork` (`internal/jailcontent/briefing_hostrun_test.go`) to pin the new `yolo host-run check` core pointer while keeping its front-loading invariant (`yolo host-run` before `yolo approve`), pin the topic pointer in `TestRenderBuiltinSkillsKeepsHostRunProcedureInHostRequestsTopic`, and keep `TestTheCoreFitsItsBudget` (`1800`-byte core cap) and `TestNoBuiltinSkillRoutesAnApprovalThroughHostRun` green (`HCH-D8`).
