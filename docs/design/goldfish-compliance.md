---
title: "Goldfish compliance audit and contract reconciliation"
date: 2026-12-09
status: accepted
stage: DECIDED
next: "Build the seven remaining items in section 7, in any order, from goldfish-compliance-plan.md"
tags: [design, cli, goldfish, discoverability, json, exit-codes, briefings, anti-rot, good-citizen]
summary: "Audits yolo and its companion binaries against Goldfish Levels 1-3 and GOOD-CITIZEN.md, reconciles the yolo-jail CLI contracts they touch, records designer decisions GF-D1 through GF-D12, and declares the remaining build items."
vantage:
  status-chip: true
---

# Goldfish compliance audit and contract reconciliation

**Status:** 2027-01-01. Levels 1 and 2 are built (`311489ccb`, `8e24c7193`, `8a1b04271`); Level 3, action
results and the good-citizen work are not. Evidence was read at `05488d63c`. No conformance run of
yolo was repeated for this revision. The findings in [§4.6](#46-feedback-to-goldfish-gf-d9) were checked against
the installed Goldfish, `0.2.0-dev`.

> **In short.** yolo's commands already explain themselves to a newcomer. What is missing is the
> other half of the Goldfish contract: a refusal or an action that a program can read as reliably
> as a person can.

**Why it matters.** No yolo command returns Goldfish's action result today, and an agent whose request
finds no broker can get only prose. It then has to guess whether to retry, ask or give up.

**The shape.** One refusal document, one action document, one progress renderer, and a short set of
rules for unattended work. Each reuses something already in the tree.

**Cost.** Three companion binaries gain a read-only `explain` surface, and the acting verbs gain a JSON
document that has to stay stable afterwards.

**Start at [§4](#4-design-for-the-remaining-work)**, which holds the behavior. [§7](#7-build-items) cuts
it into work.

**Needs your ruling:** None.

**Reads with:** [`parallel-build-progress-ui.md`](parallel-build-progress-ui.md) (the build panel),
[`good-citizen-storage-management.md`](good-citizen-storage-management.md) (storage tiers and disk growth),
[`host-command-checker.md`](host-command-checker.md) (the host-command preflight and its envelope),
[`item-idea-91c876e177.txt`](../intake/item-idea-91c876e177.txt) (the saved request).

---

## 1. Scope

**In scope:**
- Primary CLI: `yolo` ([`cmd/yolo/main.go`](../../cmd/yolo/main.go), [`internal/cli/`](../../internal/cli/cli.go)).
- Companion binaries: `yolo-ps` ([`cmd/yolo-ps/main.go`](../../cmd/yolo-ps/main.go)),
  `yolo-cglimit` ([`cmd/yolo-cglimit/main.go`](../../cmd/yolo-cglimit/main.go)),
  `yolo-journalctl` ([`cmd/yolo-journalctl/main.go`](../../cmd/yolo-journalctl/main.go)),
  `yolo-serial` ([`cmd/yolo-serial/main.go`](../../cmd/yolo-serial/main.go)) and
  `yolo-log` ([`cmd/yolo-log/main.go`](../../cmd/yolo-log/main.go)).
- Infrastructure binaries, for `--help` and exit codes only:
  `yolo-entrypoint` ([`cmd/yolo-entrypoint/main.go`](../../cmd/yolo-entrypoint/main.go)) and
  `yolo-jaild` ([`cmd/yolo-jaild/main.go`](../../cmd/yolo-jaild/main.go)).

**Excluded:** `goprobe`, a deployment tripwire that is not on the runtime `PATH`.

### 1.1 Deliberately not done

- **No goldfish upgrade.** The pinned version already has every API this design needs
  ([GF-D3](#GF-D3)). An item that finds otherwise upgrades it in its own commit.
- **No storage-tier or disk-cap item.** [`good-citizen-storage-management.md`](good-citizen-storage-management.md)
  owns both topics, with owner rulings. A second set of items here would compete with it.
- **No Level 2 or 3 claim for pass-through wrappers.** `yolo-journalctl` and `yolo-log` stay at Level 1
  ([GF-D2](#GF-D2)).
- **No memory-based worker cap.** See [§4.5](#45-rules-for-unattended-work-gf-d8).
- **No quiet launch.** [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) stands.

---

## 2. Audit against Goldfish Levels 1–3

Goldfish defines three conformance levels:

- **Level 1 (discoverable and safe):** a short front-door `--help` on stdout with exit 0 and no side
  effects, no ANSI off a terminal or under `NO_COLOR`, and a non-zero exit on misuse.
- **Level 2 (composable and self-describing):** a complete `docs` index, `docs --output json`, a generated
  reference, and data on stdout with diagnostics on stderr.
- **Level 3 (structured refusals):** a refusal is a `DecisionEnvelope`, the JSON record that separates what
  blocked the command (`layer`) from who moves next (`actor`), with runnable next steps. `goldfish.json`
  names *probes*: argument lists that Goldfish runs in an empty home directory, checking the envelope they print.

### 2.1 Binary-by-binary audit

"Pinned" is the level that the binary's conformance test asserts through
[`internal/cliconform`](../../internal/cliconform/cliconform.go) or `internal/cli/docs_test.go`.

| Binary | Pinned | Target | What is missing |
| :--- | :--- | :--- | :--- |
| `yolo` | 2 | 3 | [`goldfish.json`](../../goldfish.json) has no probes. `yolo access --json -- <command>` prints prose, not an envelope, when no broker is running. Acting verbs have no common JSON result. |
| `yolo-ps` | 2 | 3 | No probes and no structured refusal. |
| `yolo-cglimit` | 2 | 3 | No probes and no structured refusal. |
| `yolo-serial` | 2 | 3 | No probes and no structured refusal. |
| `yolo-journalctl` | 1 | 1 | Nothing; it forwards its arguments ([GF-D2](#GF-D2)). |
| `yolo-log` | 1 | 1 | Nothing; it forwards its arguments ([GF-D2](#GF-D2)). |
| `yolo-entrypoint` | Help only | Help only | Nothing; `answerHelp` prints help to stdout and exits 0 before any boot work. |
| `yolo-jaild` | Help only | Help only | Nothing; `--help` prints to stdout and exits 0, and an unknown subcommand exits 2. |

### 2.2 What already exists for the remaining work

- **Envelope helpers:** `newDecisionEnvelope`, `newFencedDownstream` and `emitDecision` in
  [`internal/cli/decision.go`](../../internal/cli/decision.go), used by
  [`internal/cli/access.go`](../../internal/cli/access.go).
- **Probe plumbing:** `cliconform.Check` already reads `probes` from `goldfish.json` and passes them to
  Goldfish. Only the probes are missing.
- **A bypass-flag rule:** [`HCH-D7`](host-command-checker.md#HCH-D7) keeps `--force` and `--no-verify` out of the
  next steps that `yolo host-run check` prints, and
  [`internal/hostcmdcheck/envelope.go`](../../internal/hostcmdcheck/envelope.go) enforces it. `yolo access` and the
  companion binaries have no such test.
- **Hint checking:** `TestEveryHintedYoloCommandExists` and `TestEveryHelpExampleExists` in
  [`internal/cli/hintcommands_test.go`](../../internal/cli/hintcommands_test.go).
- **Build panel:** `progress.Panel` in [`internal/progress/panel.go`](../../internal/progress/panel.go), started
  by [`internal/cli/buildpool.go`](../../internal/cli/buildpool.go).

---

## 3. Contract reconciliation

Goldfish touches these existing contracts. None of them has to weaken.

### 3.1 `self-documenting-cli.md` item 4 and `TestEveryRegisteredCommandIsListedInHelp`

`yolo --help` shows six daily commands, and `yolo docs` carries the complete index that stays in step
with the command registry. Settled in [GF-D1](#GF-D1) and recorded in
[`self-documenting-cli.md`](../reference/self-documenting-cli.md).

### 3.2 `TestTheLaunchHasNoQuietFlag` and `report-tiers.md` [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)

There is no conflict. Launch disclosures are a trust boundary and go to stderr, so they never pollute a
pipe. Goldfish does not ask a launcher for a quiet flag.

### 3.3 `TestConfigRefTOMLSectionNamesTheVerbsTheCLIHas`

There is no conflict. `yolo config-ref` is the manual for the config file, not for the commands. The command
reference is generated by `yolo docs --reference`.

### 3.4 Exit-64 broker refusal contracts (`gh`, `yolo-ps`, `yolo-journalctl`, `yolo-serial`, `yolo-log`)

Documented broker exits stay as they are: 64 for a refused grant
([`internal/loopholegrant/refusal.go`](../../internal/loopholegrant/refusal.go)), and 64, 69, 75 and 77 for
`yolo gh` ([`internal/cli/gh.go`](../../internal/cli/gh.go)). Everywhere else, 0 is success, 1 a runtime
fault, 2 misuse, and 4 a policy or precondition refusal. Adding an envelope to an existing refusal never
changes its exit code.

### 3.5 Happy Path Principle (`docs/reference/happy-path-principle.md`)

The [Happy Path Principle](../reference/happy-path-principle.md) says every stop names an easy next step.
The envelope's `agent_next` and `human_next` fields are that step in typed form. The default output stays
prose; the envelope appears when JSON is asked for ([GF-D4](#GF-D4)).

### 3.6 Hermetic `vendor/` policy for `github.com/mschulkind-oss/goldfish`

[`go.mod`](../../go.mod) pins `v0.0.0-20261208160152-ef224a49f3b8`, and `vendor/` holds its `pkg/decision` and
`pkg/clitest`. Any version change commits `go.mod`, `go.sum` and `go mod vendor` together, because the nix
build has no network ([GF-D3](#GF-D3)).

---

## 4. Design for the remaining work

### 4.1 Level 3 refusals (`GF-D5`)

**`yolo`.** `yolo access --json` is its preflight: it reports whether a request would be served and changes
nothing. Every refusal it makes itself prints one envelope on stdout, including
`yolo access --json -- <command>` when no broker is running. Exit codes do not change.

**`yolo-ps`, `yolo-cglimit` and `yolo-serial`.** Each gains a preflight that answers "would this work
here?" without doing the work. The two flag-style binaries spell it `--explain`; `yolo-serial` has
subcommands, so it spells it `yolo-serial explain`.

| Situation | Decision | Layer | Actor | Exit |
| :--- | :--- | :--- | :--- | :--- |
| The host service's endpoint is not present in this environment | `deny` | `precondition` | `human` | 4 |
| The endpoint is present | `allow` | `precondition` | `agent` | 0 |
| The preflight itself failed, for example on an unreadable endpoint file | `blocked` | `runtime-fault` | `agent` | 1 |

- The preflight always prints an envelope as JSON, and takes no other arguments. Extra arguments exit 2.
- It reads only local facts. It never connects to the host service, because connecting could log, prompt or
  use a grant. The `allow` text therefore says that the host can still refuse the request.
- `human_next` names the existing command that turns the service on. `agent_next` on a runtime fault names
  the binary's `--help`.
- Ordinary output and ordinary refusals of these binaries do not change.

**Probes.** Each `goldfish.json` with Level 3 as its target declares at least one refusal probe that runs in an
empty home directory with no broker. The conformance test removes every `YOLO_*` variable first, because
Goldfish passes the caller's environment through and a jail sets many. Goldfish accepts any non-zero exit
once a probe allows one, so the Go test asserts the exact code.

**Fencing.** Output from another program goes in the envelope's `downstream` field with `trusted` false, never
in `why` or a next step. No probe can reach that without a real broker, so a unit test feeds hostile text
through `newFencedDownstream` and validates the result.

**No bypass flags.** A *bypass flag* is `--force` or `--no-verify`, matched as a whole word, as in
[`HCH-D7`](host-command-checker.md#HCH-D7). No envelope offers one in `agent_next` or `human_next`, because an
agent that follows its instructions would then skip the check that stopped it. When the only known way past a
refusal is a bypass flag, the next step names the command that shows or clears the cause. Goldfish makes this
check on each probed refusal, but a probe reaches only the refusals that an empty home directory can produce.
So a Go conformance test builds every refusal the preflight can return and checks each one. The same test
passes in an envelope that does carry a bypass flag and expects it to be rejected, which shows that the check
can fail. No preflight accepts a bypass flag as an argument either: both exit as misuse.

### 4.2 Action results (`GF-D6`)

An *acting verb* *(coined here)* is a `yolo` command that changes something and then returns. It is not a
command that reports state, and not one that wraps a session, such as `run`.

**One flag, three spellings.** `--json`, `--format json` and `--output json` mean the same thing wherever
`parseOutputFormat` is used. Two spellings that disagree exit 2. A verb that already uses `--output` for a
path keeps that meaning.

**One document.** In JSON mode, stdout holds exactly one object:

| What happened | stdout | Exit |
| :--- | :--- | :--- |
| The action finished | `ActionResult` with `ok: true`, and its steps | The same as in text mode |
| There was nothing to do | `ActionResult` with `ok: true` and a summary that says so | The same as in text mode |
| It started, then failed | `ActionResult` with `ok: false`, and the steps that were completed | The same as in text mode |
| It was refused before changing anything | `DecisionEnvelope` | The same as in text mode |
| The arguments were wrong | Nothing; usage goes to stderr | 2 |

- A refusal envelope follows the bypass-flag rule in [§4.1](#41-level-3-refusals-gf-d5), even where the text-mode
  message names `--force`.
- Text mode keeps its present wording and streams, and prints each line as it happens.
- Warnings and disclosures still go to stderr in both modes.
- A verb that would stop to ask a question does not ask in JSON mode. It refuses with an envelope that names
  the non-interactive spelling, or the human when there is none.
- An interrupted command may print no object. Callers read the exit code first.
- **A verb that already prints JSON keeps its own document.** `yolo prune` is the known case. Wrapping it
  would break its readers and gain nothing.

**Verbs that adopt it:** `stop`, `allow`, `request`, `init`, `init-user-config`, `setup new`,
`active-provider`, `import`, `skills`, `update`, `host-daemon stop` and `restart`, and the changing
subcommands of `pack`, `config`, `nix-roots` and `programs`.

**Verbs that keep refusing JSON:** `yolo host apply --assert`, `yolo apply --setup host-self --assert` and the
macOS guest `yolo apply` ([`OQ-RO4`](../reference/report-tiers.md#why-its-this-way)); `yolo approve <id>`;
`yolo surface promote` without `--plan`; and `yolo host-daemon logs`. Session, login and pass-through verbs
are outside the rule: `run`, `host -- <command>`, `try`, `capture`, `wait`, `paste`, `gh`, `git-remote`,
`host-run`, `mcp-auth`, `yolo-account` and the `*-auth` verbs.

### 4.3 Progress for long and parallel work (`GF-D7`)

Three renderers exist, and nothing here adds a fourth: the build panel, `progress.Line` for a single step, and
`progressCoordinator`, which shows one row for each startup step running at the same time. The panel's own design already settles how it behaves, and this document changes none of it:

| Decision | What it settles |
| :--- | :--- |
| [`BUI-D1`](parallel-build-progress-ui.md#BUI-D1) | Short build names that stay distinct |
| [`BUI-D2`](parallel-build-progress-ui.md#BUI-D2) | One live section per build, in a fixed order, that collapses to a result row |
| [`BUI-D3`](parallel-build-progress-ui.md#BUI-D3) | The fixed list of build reasons |
| [`BUI-D4`](parallel-build-progress-ui.md#BUI-D4) | One quiet status line until the build's container has started |
| [`BUI-D5`](parallel-build-progress-ui.md#BUI-D5) | How many output lines each build gets for the terminal's height |
| [`BUI-D6`](parallel-build-progress-ui.md#BUI-D6) | Color, `NO_COLOR` and output that is not a terminal |
| [`BUI-D7`](parallel-build-progress-ui.md#BUI-D7) | Disclosures, warnings, failure output and log files are kept |
| [`BUI-D8`](parallel-build-progress-ui.md#BUI-D8) | Locking, redraw rate and cancellation |

**The panel is wired in, with three suspected defects.** They were found by reading code and have not been
reproduced, so each starts with a failing test:

1. Final summary rows can carry color when output is piped and `NO_COLOR` is unset. `progressConfig` sets
   `Plain` from `NO_COLOR` alone, and `SummaryLine` colors whenever `Plain` is false.
2. A build that was skipped can be reported as reused, because `poolItem.end` falls through to the reused state
   when the host-pin branch of `buildGoBatchForLaunch` returns early.
3. A batch of Go builds always gives `first build` as its reason, because `buildGoBatchForLaunch` hard-codes it.

**Other long operations follow one rule.** Anything in `yolo` that can run for more than two seconds, which is
`progress.Line`'s existing silent period:

- shows what it is doing and the elapsed time, on stderr;
- prints a start line, a heartbeat every 15 seconds and a result line when stderr is not a terminal, with no
  cursor movement;
- names its log file when it fails, if it has one.

#### Which operations the rule covers (`GF-D11`)

Nobody has to time anything. An operation counts as able to exceed two seconds when `yolo` waits for it in the
foreground and reading the code shows that it does one of these:

1. uses the network;
2. runs a Nix build, a container build, a sealed build or an installer;
3. loads an image, or waits on a container runtime with a limit above two seconds or with no limit;
4. waits for a lock or for another process to exit, with a limit above two seconds or with no limit;
5. walks, hashes, copies or deletes a tree whose size the code does not bound.

Four things are outside it: builds that the build panel already shows, sessions that hand the terminal to another
program, detached background work, and the boot steps that `yolo-entrypoint` runs inside the jail.

**The worker who builds the item fills in the table below.** What the code does is a fact to read, not a design
choice, so adding, correcting or removing a row needs no designer. A row names the outermost function in
`internal/cli/` that can wrap the operation, and one row covers everything that function waits for. The verdict is
`meets`, `gap` or `fixed`; a `gap` becomes `fixed` in the commit that fixes it.

| Operation | File and function | Verdict |
| :--- | :--- | :--- |
| Concurrent startup steps (network, image load, runtime waits) | `internal/cli/run/launchprogress.go`, `progressCoordinator` (`Start`, `Done`, `Fail`, its timer): elapsed time and a 15-second heartbeat per active row; `internal/cli/run/startupregions.go`, `nodeProgressConfig` keeps the node's own heartbeat off so only the row's heartbeat shows | `fixed` |
| Pack install (network fetch, lock waits) | `internal/cli/pack.go`, `packInstallPins` (`Refresh` under a `longOp` line) | `fixed` |
| Pack binaries and prebuilt artifacts (downloads) | `internal/cli/packbinaries.go`, `fetchPackBinaries` (covers `fetchPackTreePrebuilts`) | `fixed` |
| Pack build (container or Nix builds) | `internal/cli/packbuild.go`, `packBuildOne` | `fixed` |
| Pack upgrade (remote ref fetch, then upgrade) | `internal/cli/packupgrade.go`, `packUpgradeRunner.upgrade` (`resolveFn`, `upgradeOnePack`) | `fixed` |
| Pack lint with `--online` (upstream checks) | `internal/cli/pack.go`, `packLint` (`lintOnline`) | `fixed` |
| `yolo update` check and deploy (network, installer-style deploy) | `internal/cli/update.go`, `updateMain` (check) and `deployFrom` (deploy) | `fixed` |
| `yolo skills add` and `update` (fetch) | `internal/cli/skills.go`, `skillsAdd` and `skillsUpdate` | `fixed` |
| Store cleanup (`yolo prune`, tree walks and deletes) | `internal/cli/commands.go`, `runPrune` | `fixed` |
| Migration of older workspace state (tree copies) | `internal/cli/run/prepare.go`, `prepareWsState` (`migrateStep`) | `fixed` |
| Host apply dependency installers (runs the installer) | `internal/cli/applyhostdepgate.go`, `gateHostDeps`: a `longOp` line when the installer has no terminal, and a non-redrawing line when it keeps the terminal for a password | `fixed` |
| `yolo capture` (fork fetch and build) | `internal/cli/capturehost.go`, `captureFork` | `fixed` |
| `yolo capture` (workspace cleanup, which can wait up to two minutes for a scratch remover) | `internal/cli/capturehost.go`, `captureHostWith`: its deferred `cleanupCaptureWorkspace` runs under a `longOp` line | `fixed` |

#### How a gap is fixed

- **At the caller.** The function in `internal/cli/` starts a `progress.Line` around the call, even when the slow code
  lives in another package. Packages below it gain no progress code.
- **Never across a question.** A line is not running while the command waits for an answer from the user.
- **Other output goes through the line.** Anything else printed to the terminal meanwhile uses the line as its writer,
  or `progress.Guard`, so the two do not overwrite each other.
- **The startup steps are fixed inside `progressCoordinator`.** Each active row shows its elapsed time, counted from
  when the step began rather than from when its row appeared. On a terminal the rows redraw once a second, and still
  pause while the build panel is showing. Off a terminal each active row prints a heartbeat every 15 seconds,
  including while the panel is running. `Done` and `Fail` print the elapsed time. The clock comes from the
  coordinator's `progress.Config`, so tests can inject it, and `Close` stops the timer.

### 4.4 Storage and disk growth

[`good-citizen-storage-management.md`](good-citizen-storage-management.md) owns storage tiers, the path report,
cache caps and durable-directory cleanup. This design adds no rule to it.

### 4.5 Rules for unattended work (`GF-D8`)

Goldfish's `GOOD-CITIZEN.md` is advice for tools that run unattended. Four of its topics apply here and have
no owner yet. Each is a rule to check the tree against. The tree has not been surveyed for any of them, so
each item starts with that survey. The worker who builds the item does the survey and records it in this section;
that is not a design change ([GF-D11](#GF-D11)).

| Topic | Rule | Exception |
| :--- | :--- | :--- |
| CPU quota | A default worker count comes from `runtime.GOMAXPROCS(0)`, never `runtime.NumCPU()`. The first follows a container's CPU quota from Go 1.25 onward; the second does not. | A count the user set, such as `YOLO_MAX_HOST_BUILDS`, always wins. |
| Child processes | A cancelled or timed-out child is ended together with its own children: terminate the process group, wait, then kill it. | A child that owns the user's terminal, and a daemon meant to outlive its parent. |
| Read-only or full disk | A write the command can live without (a cache, a timestamp, a usage record) never fails the command. It prints one stderr line naming the path and what is lost, at most once per run. | A write the command was asked to make fails with the path and the next step. |
| Network and work | No network call happens inside a sealed build, or while holding a lock that other work needs. | A lock that protects only the thing being fetched. |

Two choices need explaining:

- **Warn once, not silence.** Goldfish asks for quiet degradation. yolo does not hide a lost capability
  ([`report-tiers.md`](../reference/report-tiers.md)), so one line is the quietest allowed form.
- **No memory cap on workers.** Builds are the memory-heavy work, and `4fbc57796` already limits them to two
  at a time by default. A memory heuristic would add a guess where a fixed limit works.

### 4.6 Feedback to Goldfish (`GF-D9`)

Friction is filed when it is met, by whoever meets it. Every item in [§7](#7-build-items) therefore ends by
filing its own, and one further item files what this audit already found. This way the feedback does not depend
on which item happens to land last.

This audit's own item reports only what a run of the installed `goldfish` shows ([GF-D12](#GF-D12)). These three
findings are confirmed that way on Goldfish `0.2.0-dev`:

- A probe that allows a non-zero exit accepts any code. It cannot state the code it expects, and an unknown key
  such as `expect_exit` is ignored without a warning.
- Probes inherit the caller's environment, apart from the home and XDG directories and `NO_COLOR`, so results can differ
  inside a jail.
- The bad-envelope message points to `schemas/decision-envelope.schema.json` without saying that the file is in
  Goldfish's repository, not the caller's.

---

## 5. Decision Ledger

Every row is a **designer decision** that the owner may overturn. [GF-D1](#GF-D1) to [GF-D4](#GF-D4) come from
the owner's request (*"now I want you to make all yolo-jail pieces goldfish compliant."*);
[GF-D5](#GF-D5) to [GF-D10](#GF-D10) come from the
[saved request](../intake/item-idea-91c876e177.txt); [GF-D11](#GF-D11) and [GF-D12](#GF-D12) answer
build workers' questions: who writes the surveys, and which Goldfish findings the audit's own item reports.

| ID | Decision | Why | Built |
| :--- | :--- | :--- | :--- |
| <a id="GF-D1"></a><a id="OQ-GF1"></a>**GF-D1** | Root `yolo --help` shows six commands (`run`, `host`, `check`, `ps`, `stop`, `config`), at least two examples and a pointer to `yolo docs`. `yolo docs` carries the complete registry index, as text, JSON and a generated reference. Resolves [`OQ-GF1`](#OQ-GF1). | Meets Levels 1 and 2 while the registry-sync guarantee moves intact to `yolo docs`. | Yes (`311489ccb`) |
| <a id="GF-D2"></a><a id="OQ-GF2"></a>**GF-D2** | Full Level 2 on `yolo` and `yolo-serial`, and through `--docs` and `--json` flags on `yolo-ps` and `yolo-cglimit`. Pass-through wrappers (`yolo-journalctl`, `yolo-log`, `yolo gh`) keep first-argument `--help` and clean exit codes only. Infrastructure binaries keep `--help` on stdout with exit 0. Resolves [`OQ-GF2`](#OQ-GF2). | A bare `docs` argument would shadow the program being wrapped. | Yes (`8e24c7193`, `8a1b04271`) |
| <a id="GF-D3"></a><a id="OQ-GF3"></a>**GF-D3** | Import Goldfish's `pkg/decision` and `pkg/clitest` directly, vendored, with no local copy. Upgrade only when an item needs a newer API. Resolves [`OQ-GF3`](#OQ-GF3). | Avoids schema drift. The pinned version already has `ActionResult` and Level 3 probes. | Yes |
| <a id="GF-D4"></a><a id="OQ-GF4"></a>**GF-D4** | Build a structured refusal once as a `DecisionEnvelope`: prose on stderr by default, the envelope on stdout when JSON is requested. Keep documented broker exits; elsewhere use 0, 1, 2 and 4. Resolves [`OQ-GF4`](#OQ-GF4). | One source for both readers, and no surprise JSON in human logs. | Partly: `yolo access` |
| <a id="GF-D5"></a>**GF-D5** | `yolo`, `yolo-ps`, `yolo-cglimit` and `yolo-serial` reach Level 3 through a read-only preflight, checked-in probes, and a test that no refusal offers a bypass flag ([§4.1](#41-level-3-refusals-gf-d5)). Rejected: changing ordinary refusals of the companions, which would alter output that callers already read. | A preflight is safe to probe and useful to an agent before it tries. | No |
| <a id="GF-D6"></a>**GF-D6** | Acting verbs print one `ActionResult` in JSON mode, and `--output json` becomes a third spelling ([§4.2](#42-action-results-gf-d6)). Verbs with their own JSON keep it. Rejected: wrapping every JSON output in one shape, which would break existing readers. | A caller can tell finished, failed and refused apart without parsing prose. | No |
| <a id="GF-D7"></a>**GF-D7** | Keep the three existing progress renderers, repair the panel, and hold every other long operation to one rule ([§4.3](#43-progress-for-long-and-parallel-work-gf-d7)). Rejected: a new stacked renderer, since the panel is already one. | The gap is coverage, not machinery. | Partly: the panel |
| <a id="GF-D8"></a>**GF-D8** | Apply four `GOOD-CITIZEN.md` topics as rules with named exceptions, and leave storage to its own design ([§4.5](#45-rules-for-unattended-work-gf-d8)). Rejected: silent degradation and a memory-based worker cap. | Gives each survey a fixed rule to judge against. | No |
| <a id="GF-D9"></a>**GF-D9** | File Goldfish feedback with each item, plus one item for what this audit found ([§4.6](#46-feedback-to-goldfish-gf-d9)). Rejected: one report at the very end, which loses detail and waits on the slowest item. | Friction is described best by whoever just met it. | No |
| <a id="GF-D10"></a>**GF-D10** | The items in [§7](#7-build-items) can land in any order. An item that needs the shared action-result helper ([§4.2](#42-action-results-gf-d6)) or the shared bypass-flag assertion ([§4.1](#41-level-3-refusals-gf-d5)) adds it if it is not there yet. | No item has to wait for another. | Not applicable |
| <a id="GF-D11"></a>**GF-D11** | The worker who builds an item does its survey and writes the result into this document. For long operations, five classes of work decide what is listed, and each gap is fixed at its caller in `internal/cli/` or inside `progressCoordinator` ([§4.3](#43-progress-for-long-and-parallel-work-gf-d7)). Rejected: timing each operation, since the result depends on the machine; and replacing `progressCoordinator` with the build panel, which is built around builds. | A survey records what the code does, so it needs no designer, and fixed classes let two readers reach the same list. | No |
| <a id="GF-D12"></a>**GF-D12** | The audit's own item reports only findings that a run of the installed `goldfish` shows ([§4.6](#46-feedback-to-goldfish-gf-d9)). A gap in Goldfish's Go packages is reported by the item whose code meets it: the missing `ActionResult` assertion in `clitest` belongs to [the everyday actions item](#add-json-results-to-everyday-yolo-actions). Rejected: dropping that gap, since it is real in the installed source. | A run is evidence anyone can repeat, and the worker who needs the assertion can say what it should check. | Not applicable |

---

## 6. Open questions

None. Existing rulings and ordinary engineering practice settle every choice above.

---

## 7. Build items

### Add structured refusal probes to yolo

When a broker is missing, an agent that asks `yolo access` whether a command would work can get a paragraph of prose even though it asked for JSON. It cannot tell whether to fix something itself or ask a person, so it tends to retry. Nothing in the test suite notices, because the conformance check stops one level short of refusals. Making every refusal from the preflight a structured record, and probing it in the ordinary test run, lets agents act on a refusal and keeps it from drifting back to prose.

- **Outcomes:**
  - Return a structured refusal from the access preflight whenever JSON is requested.
  - Check yolo's refusals at the highest Goldfish level on every test run.
  - Fail the tests if any refusal tells an agent to bypass a check.
- **Agent Details:**
  - **Ref:** [§4.1](#41-level-3-refusals-gf-d5), [GF-D4](#GF-D4), [GF-D5](#GF-D5), [`HCH-D7`](host-command-checker.md#HCH-D7).
  - **Where:** `goldfish.json`, `internal/cliconform/cliconform.go`, `internal/cli/access.go` (`runAccessCommand`), `internal/cli/decision.go`, `internal/cli/docs_test.go`; the bypass-flag assertion goes in `internal/cliconform/` and its test, `TestAccessRefusalsOfferNoBypassFlags`, in `internal/cli/access_test.go`.
  - **Verify:** `go test -short ./internal/cliconform ./internal/cli -run 'Goldfish|Conform|Access|Decision'`, which includes `TestAccessRefusalsOfferNoBypassFlags`, then `goldfish check <built yolo> --level 3 --probes goldfish.json`.

<!-- tillr: item id="item-goldfish-yolo-refusal-probes" seat="build" paths="goldfish.json,internal/cliconform/,internal/cli/" from="item-idea-91c876e177" prose="2" -->

- **c1:** `yolo access --json -- <command>` with no broker prints one valid `DecisionEnvelope` on stdout and keeps its present exit code. A test that fails before the change pins this.
- **c2:** `goldfish.json` declares at least one refusal probe for `yolo access --json`, with its expected decision, layer and actor, and yolo's conformance test asserts Level 3.
- **c3:** The conformance harness removes every `YOLO_*` variable before probing and asserts each probe's exact exit code, so the result is the same inside and outside a jail.
- **c4:** A unit test passes hostile text through `newFencedDownstream` and shows that it appears only in the `downstream` field, marked untrusted, and that the envelope validates.
- **c5:** `TestAccessRefusalsOfferNoBypassFlags` builds every refusal envelope that `yolo access --json` can return and fails if any `agent_next` or `human_next` entry contains `--force` or `--no-verify` as a whole word. It also shows that a planted entry of each kind is rejected.
- **c6:** The same test shows that `yolo access --json --force` and `yolo access --json --no-verify` are refused as misuse, print no envelope, and keep the present usage exit code.
- **c7:** Any Goldfish friction met is filed under `--project goldfish --as project:yolo-jail/agent` after a search for duplicates, and the run report names it or says there was none.

### Add a preflight to the companion binaries

Inside a jail, the process, resource-limit and serial helpers depend on a service the host may not have turned on. Today the only way to find out is to run the real command and read its error. An agent should be able to ask first and learn who has to act. Adding a read-only preflight gives it that answer without contacting the host, and gives the conformance check a safe refusal to test.

- **Outcomes:**
  - Answer whether each helper can work here, and name who acts next when it cannot.
  - Check the three helpers at the highest Goldfish level, and keep the two pass-through wrappers at the first.
- **Agent Details:**
  - **Ref:** [§4.1](#41-level-3-refusals-gf-d5), [GF-D2](#GF-D2), [GF-D5](#GF-D5).
  - **Where:** `cmd/yolo-ps/`, `cmd/yolo-cglimit/`, `cmd/yolo-serial/` (each `main.go`, `goldfish.json`, `conformance_test.go`), `internal/companiondocs/`, `internal/cliconform/` (the bypass-flag assertion).
  - **Verify:** `go test -short ./cmd/yolo-ps ./cmd/yolo-cglimit ./cmd/yolo-serial ./cmd/yolo-journalctl ./cmd/yolo-log`, which includes `TestPreflightOffersNoBypassFlags`, then `goldfish check` at levels 1 to 3 on each built binary.

<!-- tillr: item id="item-goldfish-companion-preflight" seat="build" paths="cmd/yolo-ps/,cmd/yolo-cglimit/,cmd/yolo-serial/,internal/companiondocs/,internal/cliconform/" from="item-idea-91c876e177" prose="2" -->

- **c1:** `yolo-ps --explain`, `yolo-cglimit --explain` and `yolo-serial explain` print one `DecisionEnvelope` with the decision, layer, actor and exit code from the table in [§4.1](#41-level-3-refusals-gf-d5).
- **c2:** Tests show that the preflight never connects to the host service, writes nothing, and exits 2 on extra arguments.
- **c3:** The help and docs output of each binary lists the preflight, and every `human_next` command exists.
- **c4:** The three conformance tests assert Level 3 with a checked-in refusal probe. `yolo-journalctl` and `yolo-log` still assert Level 1.
- **c5:** In each of the three binaries, `TestPreflightOffersNoBypassFlags` builds the refusal and fault envelopes from that table and fails if a next step contains `--force` or `--no-verify` as a whole word. It also shows that the preflight exits 2 when given either flag.
- **c6:** Ordinary output, refusals and exit codes of all five binaries are unchanged.
- **c7:** Any Goldfish friction met is filed under `--project goldfish --as project:yolo-jail/agent` after a search for duplicates, and the run report names it or says there was none.

### Add JSON results to everyday yolo actions

When an agent stops a jail or asks for access, no command gives it a result in one agreed shape. A script cannot reliably tell a finished action from one that failed halfway or was refused at the start. The everyday verbs should keep printing progress for people, and print one result object when a program asks. The same work settles one meaning for the three common ways of asking for JSON.

- **Outcomes:**
  - Print one JSON result for the everyday acting verbs, and keep the text output as it is.
  - Accept the same three JSON spellings wherever yolo already accepts one.
- **Agent Details:**
  - **Ref:** [§4.2](#42-action-results-gf-d6), [GF-D6](#GF-D6), [GF-D10](#GF-D10).
  - **Where:** `internal/cli/outputformat.go` (`parseOutputFormat`), `internal/cli/stop.go`, `allow.go`, `request.go`, `setupcmd.go`, `commands.go` (`runInit`, `runInitUserConfig`, `runHostDaemon`), the handlers for `active-provider`, `import`, `skills` and `update`, and `docs/reference/self-documenting-cli.md`.
  - **Known Goldfish friction:** `clitest`, Goldfish's Go test helpers, has no assertion for `ActionResult`, so the table test in c3 checks for one JSON object by hand. Report that gap under c7 ([GF-D12](#GF-D12)).
  - **Verify:** `go test -short ./internal/cli`, including a table test over every adopted verb.

<!-- tillr: item id="item-goldfish-action-results-everyday" seat="build" paths="internal/cli/,docs/reference/self-documenting-cli.md" from="item-idea-91c876e177" prose="2" -->

- **c1:** `--json`, `--format json` and `--output json` give identical bytes wherever `parseOutputFormat` is used. Conflicting spellings exit 2, and a verb that uses `--output` for a path keeps that meaning.
- **c2:** `stop`, `allow`, `request`, `init`, `init-user-config`, `setup new`, `active-provider`, `import`, `skills`, `update`, and `host-daemon stop` and `restart` follow the outcome table in [§4.2](#42-action-results-gf-d6).
- **c3:** A table test decodes stdout for each adopted verb and shows exactly one JSON object for a finished, a failed and a refused action, with the text-mode exit code. Each refusal passes `decision.Validate`, which rejects a next step that offers `--force` or `--no-verify`.
- **c4:** A verb that would prompt refuses in JSON mode instead of waiting for input.
- **c5:** Tests for the verbs that refuse JSON, and for `yolo prune`'s existing document, still pass unchanged.
- **c6:** `self-documenting-cli.md` describes the three spellings and the action result, and no longer says that `yolo docs` has yet to land.
- **c7:** Any Goldfish friction met is filed under `--project goldfish --as project:yolo-jail/agent` after a search for duplicates, and the run report names it or says there was none.

### Add JSON results to pack and config changes

Installing a pack or editing configuration often involves several steps, and a failure partway through leaves some of them done. In prose, an agent can easily miss which ones. These commands also have many subcommands, some of which only report state, so they need more care than the everyday verbs. Giving each changing subcommand one result that lists its completed steps makes a partial failure recoverable.

- **Outcomes:**
  - Print one JSON result, with completed steps, for every pack, config, root and program change.
  - Leave the reporting subcommands and their existing JSON alone.
- **Agent Details:**
  - **Ref:** [§4.2](#42-action-results-gf-d6), [GF-D6](#GF-D6), [GF-D10](#GF-D10).
  - **Where:** `internal/cli/pack.go` (`runPack`), `internal/cli/config.go` (`runConfig`), and the handlers for `nix-roots` and `programs`.
  - **Verify:** `go test -short ./internal/cli`, including a table test over every changing subcommand.



### Prevent wrong colors and results in build progress

The live build panel now runs on every launch with several builds, and reading its code turned up three places where it may mislead. Piped output may contain color codes, a build that never ran may be listed as reused, and a batch of Go builds always claims to be a first build. Each one costs someone time when they are trying to work out why a launch was slow. None has been reproduced yet, so each needs a failing test before a fix.

- **Outcomes:**
  - Keep color codes out of piped build output.
  - Report the true result and reason for every build, including skipped and batched ones.
- **Agent Details:**
  - **Ref:** [§4.3](#43-progress-for-long-and-parallel-work-gf-d7), [GF-D7](#GF-D7). The defects concern [`BUI-D2`](parallel-build-progress-ui.md#BUI-D2), [`BUI-D3`](parallel-build-progress-ui.md#BUI-D3) and [`BUI-D6`](parallel-build-progress-ui.md#BUI-D6); the plan check in c5 covers those and [`BUI-D1`](parallel-build-progress-ui.md#BUI-D1), [`BUI-D4`](parallel-build-progress-ui.md#BUI-D4), [`BUI-D5`](parallel-build-progress-ui.md#BUI-D5), [`BUI-D7`](parallel-build-progress-ui.md#BUI-D7) and [`BUI-D8`](parallel-build-progress-ui.md#BUI-D8).
  - **Where:** `internal/progress/panel.go` (`SummaryLine`), `internal/cli/run/launchprogress.go` (`progressConfig`), `internal/cli/buildpool.go` (`poolItem.end`), `internal/cli/` (`buildGoBatchForLaunch`), and the two `docs/design/parallel-build-progress-ui*.md` files.
  - **Verify:** `go test -short ./internal/progress ./internal/cli ./internal/cli/run`.

<!-- tillr: item id="item-goldfish-build-panel-truth" seat="build" paths="internal/progress/,internal/cli/,docs/design/parallel-build-progress-ui.md,docs/design/parallel-build-progress-ui-plan.md" from="item-idea-91c876e177" prose="2" -->

- **c1:** With `NO_COLOR` unset and stderr not a terminal, or with `TERM=dumb`, build output has no escape sequences.
- **c2:** A build skipped because the host pins its program is not reported as reused, and its row says why it was skipped.
- **c3:** A batched Go build reports the real reason from the [`BUI-D3`](parallel-build-progress-ui.md#BUI-D3) vocabulary.
- **c4:** Each fix has a test that failed first. If a suspected defect cannot be reproduced, a passing test pins the correct behavior and the commit body says so.
- **c5:** The panel's design and plan state what is built, checked against every task criterion in the plan. Anything still unbuilt is named.
- **c6:** Any Goldfish friction met is filed under `--project goldfish --as project:yolo-jail/agent` after a search for duplicates, and the run report names it or says there was none.

### Add elapsed time and heartbeats to long operations

Outside the build panel, some long steps print a line when they start and nothing more until they finish. In a log file or an agent's transcript, a slow step then looks exactly like a hung one, and people cancel work that was going fine. When such a step fails, the log that explains it may not be mentioned. Every long operation should show that it is alive, how long it has been running, and where to look if it fails.

- **Outcomes:**
  - Show elapsed time and a regular heartbeat for every long operation.
  - Name the log file whenever a logged operation fails.
- **Agent Details:**
  - **Ref:** [§4.3](#43-progress-for-long-and-parallel-work-gf-d7), [GF-D7](#GF-D7), [GF-D11](#GF-D11), [`report-tiers.md`](../reference/report-tiers.md), [`cli-color.md`](../reference/cli-color.md).
  - **Start with:** the survey. Finish the table in [§4.3](#43-progress-for-long-and-parallel-work-gf-d7) by reading the code; this item's worker owns it, and it needs no design change.
  - **Where:** `internal/cli/run/launchprogress.go` (`progressCoordinator`), `internal/progress/`, and the callers in `internal/cli/` for image build and load, pack fetch and upgrade, prune, capture, migration and host apply.
  - **Verify:** `go test -short ./internal/progress ./internal/cli ./internal/cli/run` with injected clocks.



### Hold worker counts and child processes within bounds

yolo often runs inside a container that may use only a few of the machine's processors, and alongside other jails doing the same. A worker count taken from the whole machine starts far too many jobs there. Cancelling has a similar blind spot: ending a child process without its own children can leave builds or downloads running after the command appears to have stopped. Both take resources from work the user still wants.

- **Outcomes:**
  - Size default parallelism from the processors the container may actually use.
  - End a cancelled command's whole process tree, not just its first child.
- **Agent Details:**
  - **Ref:** [§4.5](#45-rules-for-unattended-work-gf-d8), [GF-D8](#GF-D8).
  - **Where:** non-test callers of `runtime.NumCPU` and of `exec.CommandContext` under `internal/` and `cmd/`; `internal/capture/inner.go` (`endProcessGroup`) as the pattern to reuse.
  - **Verify:** targeted `go test -short` on each changed package, with tests that wait on events rather than elapsed time.

<!-- tillr: item id="item-goldfish-worker-and-child-bounds" seat="build" paths="internal/,cmd/,docs/design/goldfish-compliance.md" from="item-idea-91c876e177" prose="2" -->

- **c1:** [§4.5](#45-rules-for-unattended-work-gf-d8) lists every default worker count and every cancellable long-running child, by file and function, with its verdict against the rule.
- **c2:** No default worker count uses `runtime.NumCPU`, and a test fails if one is added. `go.mod` declares Go 1.25 or later, or the count reads the quota itself.
- **c3:** A count the user set explicitly still wins.
- **c4:** For each child fixed, a test starts a grandchild, cancels the command, and waits on an event that shows the grandchild has ended.
- **c5:** Children that own the terminal and daemons meant to outlive their parent keep their behavior, and the list names them.
- **c6:** Any Goldfish friction met is filed under `--project goldfish --as project:yolo-jail/agent` after a search for duplicates, and the run report names it or says there was none.

### Prevent optional writes and fetches from blocking work

A command should not fail because it could not save a cache entry or a timestamp, yet a read-only home directory or a full disk can cause exactly that. Slow networks cause a related problem: when a download happens while holding a lock, unrelated work waits for it. In both cases something optional or slow stops something that could have continued. People meet this in sandboxes, in CI and on poor connections, where it is hardest to diagnose.

- **Outcomes:**
  - Finish a command when only an optional write failed, and say once what was lost.
  - Keep downloads out of sealed builds and away from locks that other work needs.
- **Agent Details:**
  - **Ref:** [§4.5](#45-rules-for-unattended-work-gf-d8), [GF-D8](#GF-D8), [`report-tiers.md`](../reference/report-tiers.md).
  - **Where:** writers of caches, timestamps and usage records under `internal/`; callers that fetch over the network while holding a file lock.
  - **Verify:** targeted `go test -short` on each changed package as an unprivileged user, since root ignores directory permissions.

<!-- tillr: item id="item-goldfish-optional-writes-and-fetches" seat="build" paths="internal/,cmd/,docs/design/goldfish-compliance.md" from="item-idea-91c876e177" prose="2" -->

- **c1:** [§4.5](#45-rules-for-unattended-work-gf-d8) lists the optional writes, and the network calls made under a lock or in a sealed build, by file and function, with a verdict for each.
- **c2:** With a read-only or full state directory, each optional write leaves the command's result and exit code unchanged and prints one stderr line that names the path and what is lost.
- **c3:** A write the command was asked to make still fails, naming the path and a next step.
- **c4:** No network call runs in a sealed build or under a lock that other work needs. A lock that protects only the thing being fetched is listed as an exception.
- **c5:** Tests inject the write errors instead of depending on the machine, so they also pass as root.
- **c6:** Any Goldfish friction met is filed under `--project goldfish --as project:yolo-jail/agent` after a search for duplicates, and the run report names it or says there was none.

### Route the audit's findings to Goldfish

Adopting a new Goldfish release is the best moment to tell its maintainers what was confusing, and the saved request requires it. This audit found three problems in how the conformance command behaves. A report that is wrong, or that repeats an earlier one, wastes the maintainers' time, so each finding needs a reproduction and a search for duplicates before it is sent. Friction that the other items meet is filed by those items.

- **Outcomes:**
  - Send Goldfish a separate, reproducible report for each confirmed finding.
  - Record in the design that this audit's findings have been sent.
- **Agent Details:**
  - **Ref:** [§4.6](#46-feedback-to-goldfish-gf-d9), [GF-D9](#GF-D9), [GF-D12](#GF-D12).
  - **Where:** the **Built** cell of [GF-D9](#GF-D9) in `docs/design/goldfish-compliance.md`, which the worker who builds this item edits, and the `flapboard` command with `--project goldfish --as project:yolo-jail/agent`.
  - **Existing tickets:** an earlier run of this item filed all three findings. Find those tickets by searching, and do not file them again.
  - **Verify:** `goldfish version`, one probe run per finding, and a Flapboard search that shows a ticket for each finding.

<!-- tillr: item id="item-goldfish-audit-feedback" seat="build" paths="docs/design/goldfish-compliance.md" from="item-idea-91c876e177" prose="2" -->

- **c1:** Each finding in [§4.6](#46-feedback-to-goldfish-gf-d9) is shown by a run of the installed `goldfish`, and the run report records the version, command and output.
- **c2:** Each finding has one ticket on Flapboard under `--project goldfish`, with its reproduction and a suggested fix. An existing ticket is reused; a missing one is filed `--as project:yolo-jail/agent` after a search for duplicates.
- **c3:** The **Built** cell of [GF-D9](#GF-D9) reads `Partly: this audit's findings`. The list in [§4.6](#46-feedback-to-goldfish-gf-d9) names the version and holds only findings confirmed on it, so a finding that no longer holds is removed. Neither place contains a ticket number.
- **c4:** The run report names the ticket for every finding, whether this run or an earlier one filed it.
