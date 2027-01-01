---
title: "Goldfish compliance audit and contract reconciliation"
date: 2026-12-09
status: accepted
stage: DECIDED
next: "Build the seven remaining items in section 7, in any order, from goldfish-compliance-plan.md"
tags: [design, cli, goldfish, discoverability, json, exit-codes, briefings, anti-rot, good-citizen]
summary: "Audits yolo and its companion binaries against Goldfish Levels 1-3 and GOOD-CITIZEN.md, reconciles the yolo-jail CLI contracts they touch, records designer decisions GF-D1 through GF-D14, and declares the remaining build items."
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
no owner yet. Each is a rule to check the tree against. Worker counts and child processes are surveyed in
full ([§4.5.1](#451-which-workers-and-children-the-rules-cover-gf-d11)); the other two topics have not been
surveyed. Each item starts by completing its survey. The worker who builds the item does the survey and records it in this section;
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

#### 4.5.1 Which workers and children the rules cover (`GF-D11`)

**Worker counts.** The rule covers a number that decides how many jobs yolo runs at once. It does not cover a
statement of how big the machine is, such as the CPU count a virtual machine is given or the base of a
control-group percentage. Those may keep `runtime.NumCPU`, and the test that bans it names each one with its
reason.

The survey covers `internal/` and `cmd/`. Every non-test file was searched for `runtime.GOMAXPROCS`,
`runtime.NumCPU` and the bounded-worker helpers (`orderedpar.Map`, semaphores and `make(chan struct{}, n)` pools).
`cmd/` holds no worker count and no `exec.Command` site; its only `exec` use is `syscall.Exec` in
`cmd/yolo-cglimit/main.go`, which replaces the process and starts no child. The six `syscall.Exec` sites under `internal/` (see the group row in the survey) do the same.

| Count, and the function that sets or applies it | Verdict |
| :--- | :--- |
| `SlotBuildJailsOn` and `SlotBuildJails` in `internal/cli/run/buildslot.go`: `SlotBuildJails` sets the default, applied by `runForkBuildSlot` (`internal/cli/run/buildslot.go`) and `forkDeliveriesFor` (`internal/cli/run/forkbuild.go`) | Covered-fixed: the default count is from `runtime.GOMAXPROCS(0)` (`SlotBuildJails`), or from the count its caller passes (`SlotBuildJailsOn`). |
| `SlotChecks` in `internal/cli/run/buildslot.go`: passed by `runForkBuildSlot` (`internal/cli/run/buildslot.go`) and `runPlainForkPreparation` (`internal/cli/preparationforks.go`), and the fallback of `newBuildPool` (`internal/cli/buildpool.go`) | Worker-count-ok: a constant of 8 checks, network-bound, not sized from the machine. |
| `treeCheckSlots` and `buildSlots` in `internal/cli/treepool.go`: applied by `newAdvancePool`, and `buildSlots` also by `newBuildPool` (`internal/cli/buildpool.go`) | Covered-fixed: `buildSlots` is `run.SlotBuildJailsOn` on `poolCPUs`. `treeCheckSlots` is a constant of 8. |
| `poolCPUs` in `internal/cli/treepool.go`: read by `buildSlots` and by `acquireHostBuildSlot` (`internal/cli/hostbuildslot.go`) | Covered-fixed: returns `runtime.GOMAXPROCS(0)`. It stays a variable so a test can stand a machine in. |
| `defaultMaxHostBuildSlots` and `hostBuildSlots` in `internal/cli/hostbuildslot.go`: `hostBuildSlots` is called by `acquireHostBuildSlot` | Covered-fixed: the default is `min(2, SlotBuildJailsOn(rt, cpus))`, and `hostBuildSlots` is called with `poolCPUs()`. A positive `YOLO_MAX_HOST_BUILDS` overrides the default cap when the runtime runs build jails side by side. That override is a user count and wins. It caps the host, not `SlotBuildJails`. |
| `copyTreeWorkers` in `internal/capture/treecopy.go`, applied by `CopyTree` | Covered-fixed: `runtime.GOMAXPROCS(0)`, clamped to 4..16 and to the entry count. |
| `newCopyPool` in `internal/packstage/packstage.go`, called by `walk` (`internal/packstage/packstage.go`) and `FilePlan.Stage` (`internal/packstage/fileplan.go`) | Covered-fixed: `runtime.GOMAXPROCS(0)`, clamped to 4..16. |
| `statTreeDigest` in `internal/cli/treecopyreuse.go` | Covered-fixed: `runtime.GOMAXPROCS(0)`, clamped to 2..8. |
| `hostSharedRefreshWorkers` in `internal/cli/hostfloor.go`, applied by `refreshHostSharedProgramsForLaunch`, and `floorStatusProbes` in `internal/cli/hostfloor.go`, applied by `floorStatuses` | Worker-count-ok: constants of 4. |
| `defaultLoopholeStartConcurrency` in `internal/cli/run/loopholesruntime.go`, applied by `startLoopholesMatching` | Worker-count-ok: a constant of 8. |
| `skillGroupResolves` in `internal/packsrc/skillpayload.go`, applied by `Store.ResolveSkillPayloads`, and `skillPayloadCopyLimit` in `internal/packload/skillpayloadtree.go`, applied by `StageSkillPayloads` | Worker-count-ok: constants of 4. |
| `DefaultConcurrency` in `internal/awsebs/upload.go`, applied by `Upload` (`internal/awsebs/upload.go`), which uses it when the request gives no count, caps any count at `MaxConcurrency` and starts the workers | Worker-count-ok: a constant of 16 for upload parts (`MaxConcurrency` is 32). |
| `maxJobs` in `BuildersLine` in `internal/containerbuilder/containerbuilder.go` | Worker-count-ok: default of 4 when the caller sets none. |
| `servePreparationControl` in `internal/cli/preparationcontrol.go` | Worker-count-ok: `slots` of 8 bounds connections, not jobs. |
| `numCPU` in `internal/cli/run/helpers.go`, called only by `appliedResourceLimits` in `internal/cli/run/backendcaps.go`. It sizes the Apple Container virtual machine, which is not a job count. | Exempt: machine size. Named in `numCPUAllowed` in `internal/workerbounds/workerbounds_test.go` as `internal/cli/run/helpers.go::numCPU`. |
| `HostCPUs` in `internal/macosuser/orchestrator.go`, set to `runtime.NumCPU` by `RealDeps`. It caps a declared `resources.cpus` at this Mac's CPU count. | Exempt: machine size. Named in `numCPUAllowed` as `internal/macosuser/orchestrator.go::RealDeps`. |
| `cpuCount` in `internal/cgd/cgd.go`, called only by `prepareJob` in `internal/cgd/ops.go`. It is the base of a cgroup `cpu_pct` percentage. | Exempt: machine size. Named in `numCPUAllowed` as `internal/cgd/cgd.go::cpuCount`. |
| `readers` in `RunBoundedCommandWithEnv` in `internal/hostservice/boundedcommand.go`, which starts one reader per output pipe (stdout, stderr) | Worker-count-ok: two readers, one for each pipe, not sized by the machine. |
| `startEgressProbeAsync` in `internal/entrypoint/egress.go` | Worker-count-ok: one probe per target, at most 4 (`egressNeutralHost` plus at most `egressMaxPackTargets`, which is 3), under one shared budget. |
| `parallelReadinessChecks` in `internal/entrypoint/readiness.go` (builds the generated shell script) | Worker-count-ok: at most `maxReadyLanes` (4) background lanes at a time. |
| `ModelLister.Fetch` in `internal/awsauth/modellist.go` | Worker-count-ok: a fixed set of AWS calls. |
| `(*buildPool).runUnder` in `internal/cli/buildpool.go`, behind the `fifoSem` checks and builds (`newBuildPool`) | Worker-count-ok: one goroutine per non-`preResolved` item, behind the FIFO check and build slots. |
| `runTreesUnder` and `newAdvancePool` in `internal/cli/treepool.go` | Worker-count-ok: one goroutine per `trees` fork, behind the check pool and build slots. |
| `runPreparationScheduler` in `internal/cli/preparationscheduler.go` | Worker-count-ok: one active preparation task at a time. |
| `psDiscover` in `internal/cli/ps.go` | Worker-count-ok: one job per applicable source. |
| `psAskContainer` in `internal/cli/ps.go` | Worker-count-ok: one job per listed container row. |
| `runLaunchChecks` in `internal/cli/run/launchcheck.go` | Worker-count-ok: one job per due host-service handle. |
| `stopLoopholeProcesses` in `internal/cli/run/loopholesruntime.go` | Worker-count-ok: one stop job per handle. |
| `cleanupPortForwardingWith` in `internal/cli/run/network.go` | Worker-count-ok: one stop job per forward process. |
| `(*keeperLive).shutdown` in `internal/cli/run/keeperlive.go` | Worker-count-ok: one end job per active live broker. |
| `collectPackContent` in `internal/cli/run/packs.go` | Worker-count-ok: one job per loaded pack when there is more than one. |
| `stageFromPlan` in `internal/cli/run/packstageplan.go` | Worker-count-ok: one job per planned pack. |
| `writePackTreeDigests` in `internal/cli/run/packtree.go` | Worker-count-ok: one job per pack when there is more than one. |
| `diffPackSetsWithMeta` in `internal/cli/run/packtree.go` | Worker-count-ok: two jobs per digest pair that needs comparing. |
| `runDAG` in `internal/cli/run/startupdag.go` (`startNode` is a closure in it) | Worker-count-ok: one job per dependency-ready node. A positive `dag.MaxParallel` caps the in-flight nodes; no production caller sets it. |
| `cachedEmbeddedProfileCLIs` in `internal/config/packs.go` | Worker-count-ok: one job per embedded pack name, once per embedded generation. |
| `useProfileCLIs` in `internal/config/packs.go` | Worker-count-ok: one job per configured non-embedded entry. |
| `selectPacksWithEmbeddedLookup` in `internal/config/packselection.go` | Worker-count-ok: one job per configured entry, and one per closure-added pack, in concurrent mode only. |
| `ProbeServiceReachability` in `internal/entrypoint/reachability.go` | Worker-count-ok: one job per enabled ready service endpoint. |
| `CheckPhase` in `internal/hostfloor/ensure.go` | Worker-count-ok: one version-check job per eligible program. |
| `refreshGrouped` in `internal/packsrc/refresh.go` | Worker-count-ok: one refresh job per distinct repository mirror, with no cap; mirror locks and budgets apply. |
| child teardown in `run` in `internal/supervisor/supervisor.go` | Worker-count-ok: one termination job per child. |

**Goroutines that are not worker counts.** A goroutine per connection, per long-lived process or per stream is not a job count, and a list of several items does not turn it into one. Server per connection: `serveListenerWithRequestLimit` in `internal/hostservice/hostservice.go`. Watcher or supervisor per long-lived process: `run` in `internal/supervisor/supervisor.go`. Process reaper: `startPortForwards` in `internal/cli/run/network.go`. Output copier: `startJailMain` in `internal/cli/run/jailmain.go`. The `housekeepingSlots` WaitGroup (`internal/cli/run/housekeeping.go`, started by `startMacosUserHousekeeping`) runs one background task per invocation. To find the batch sites, search `rg -n 'go func|\.Go\(' internal cmd --glob '!*_test.go'` (read each hit) and `rg -n 'orderedpar.Map|make\(chan struct\{\}' internal cmd --glob '!*_test.go'`.

**Children.** A child is covered when both of these hold:

1. yolo can cancel it or time it out. A function that accepts a context counts, even if no caller cancels it today.
2. The program can start processes of its own. Package managers, `mise`, `nix`, `git`, a shell, a command from
   the user's configuration and `yolo` itself all can. A version probe or a container listing does not, and the
   survey names such queries as one group instead of one by one.

**How a covered child ends.** These points complete the rule in the table above:

- **Ctrl-C must still work.** A child in its own process group no longer receives the terminal's Ctrl-C. The
  command that starts it must therefore cancel the child's context when yolo is interrupted. A context that
  nothing cancels, such as `context.Background()` with only a timeout, is not enough.
- **A child that may ask a question on the terminal keeps the terminal's group.** In a group of its own it would
  be stopped when it tried to read the answer. It falls under the terminal exception.
- **The wait is bounded.** The command sets a nonzero `WaitDelay`, so a process that left the group and still
  holds the output pipe cannot block yolo.
- **A site that already sends an interrupt first keeps that signal.** It sends it to the group, and kills the
  group after the wait.
- **A site that already kills the whole group at once passes.** It leaves nothing running, so it needs no change.
- **A child started without a context follows the same rule.** Its own timeout or stop ends the group, and an
  interrupt of yolo ends it too, whether or not the child is a nix.
- **A container runtime command is never ended as a group** ([GF-D13](#GF-D13)). It is a command whose program,
  `argv[0]` by base name, is `podman` or `container`. At its timeout yolo kills only the process it started, and
  that process stays in yolo's own group, so Ctrl-C reaches it as it does today. The reason is Podman's cleanup
  after a reboot: rootless Podman can hand it to a child process, and every later Podman command waits for it
  ([why a timed-out probe is not a failed Podman](../reference/podman-readiness.md#why-a-timed-out-probe-is-not-a-failed-podman)).
  One function can run both kinds of program, so the program decides, not the function: `realExec` in
  `internal/cli/run/runcmd.go` and in `internal/cli/check/checkcmd.go`, and `realProbeExec` in
  `internal/prune/prunecmd.go`, end the group for `nix`, `git` and every other program.

**How a signal to a launch ends its children** ([GF-D14](#GF-D14)). A launch here is a `yolo run` whose signal arm
is installed. The signal arm is the code that catches a signal, tears the launch down and exits
(`launchSignalArm` in `internal/cli/run/jailmain.go`). Cancelling a child's context is not enough in a launch: the
arm can exit before the group is killed, and only SIGINT cancels that context. These points add to the list above:

- **SIGINT, SIGTERM and SIGHUP end children the same way.** For each signal the arm acts on, the arm's stop
  (`nixchildren.Stop`) ends them. It does not matter whether the signal reached the whole terminal group or yolo
  alone.
- **A covered child a launch runs is tracked.** It starts through `nixchildren.StartChild` and is released once its
  `Wait` has returned, so the stop can find it and wait for it.
- **The stop interrupts, waits, then kills.** It sends SIGINT to each tracked group and waits for the children to be
  released. All of them share one limit, `stopGrace`, which is 10 seconds. A group whose child is still running then
  is killed.
- **A group is also killed when its child exits in time.** A grandchild can ignore the interrupt and outlive the
  child. Once the child is released, the stop kills whatever is left in its group, with no further wait.
- **The rest of the exit is unchanged.** The arm then runs its teardown commands and exits with 128 plus the signal
  number. Commands other than nix may still start after the stop, since the teardown needs them. The stop does not
  end a command that starts after it.
- **The context stays as it is.** SIGINT still cancels it, so SIGINT can reach a child both ways. Either may end the
  group first.
- **Tracking alone ends nothing.** Only a process that calls the stop ends its tracked children. The aws-auth daemon
  runs the same `ExecRunner` and never calls it, so on SIGTERM it still finishes a mint in flight.

Container runtime commands stay outside all of this ([GF-D13](#GF-D13)).

*Status:* built. The four children a launch can run, `Fetcher.runCmd` (brew), `runImportGit`, `ExecRunner`
(the aws model-list fetch) and `scratch.gitRun` (the replay git), start through `nixchildren.RunChild` and are
released once their `Wait` returns. A signal to a launch ends their groups through the stop, and the stop kills the
group of a child that exited in time. Tests: `TestASignalToALaunchEndsEachChildsGrandchild` (SIGINT and SIGTERM to
the launch alone, each child) and `TestStopKillsTheGroupOfATrackedChildThatExitedInTime`.

**What is in this item.** All covered children are, including the npm, approval and nix ones. They share one fix,
so a second item would repeat the survey and the helper.

The survey of child processes is recorded below, by file and function, for every `exec.Command` and
`exec.CommandContext` call site under `internal/` in this tree. Each row carries one verdict from the two tests.
**Status of the covered children:** each row in the table below carries its own status. `covered-fixed` means the
child starts in its own process group, ends with its context (`internal/procgroup`), has a nonzero `WaitDelay`, and
has a test that starts a grandchild, cancels the command and waits for the grandchild's end event. For a child
started without a context, its timeout or stop takes the context's place, and yolo's wait after the kill is bounded.
A child moved out of the terminal's process group is `covered-fixed` only when its row names a trunk test that interrupts yolo and shows the grandchild ending. A function that also runs container runtime commands is `covered-fixed` when its other programs meet this, and its
row names the exception ([GF-D13](#GF-D13)). No child is left open: every covered row is `covered-fixed`, and every
other row is one of the not-covered or exempt verdicts below.
The npm runtime probe, `npm install`, the mise runner and `npm ci` are tested in `internal/cli/programnpm_procgroup_test.go` and `internal/cli/programnpm_signal_test.go`, including an interrupt delivered to `runProgramNPM` itself. `covered-already-ends-group` means the child starts in its own process group through `internal/procgroup` or `nixchildren`, and its existing cancel or timeout path already ends that group, so its row names no new test.

Full survey rows, by file and function (final verdicts):

| file | function | call | verdict |
| :--- | :--- | :--- | :--- |
| internal/approvalnotify/guard.go | spawnGuard |  yolo guard; no ctx | daemon-exempt |
| internal/approvalnotify/main.go | Decision |  bin; ctx | covered-fixed; trunk test `TestInterruptOfDecisionEndsItsGrandchild`. |
| internal/approvalnotify/terminalnotifier.go | resolveTerminalNotifier |  -version; timed | not-covered: version probe |
| internal/approvalnotify/terminalnotifier.go | withdrawTerminalNotifier |  -remove; timed | not-covered: notification removal |
| internal/approvalnotify/terminalnotifier.go | RunDarwin |  notifier; ctx | not-covered: notification UI |
| internal/approvalnotify/terminalnotifier.go | RunDarwin |  feedback; timed | not-covered: notification UI |
| internal/approvalqueue/decider/decider.go | Runner.Decide |  yolo approve; timed | covered-already-ends-group |
| internal/approvalqueue/fakeyolo/fakeyolo.go | startGrandchild |  self; no ctx | not-covered: test fixture; uncancellable |
| internal/approvalqueue/supervisor/supervisor.go | Supervisor.command |  yolo; ctx | covered-already-ends-group |
| internal/awsauth/mint.go | ExecRunner |  argv; ctx | covered-fixed; tracked by the launch stop (`RunChild`); trunk test `TestInterruptOfAWSModelListEndsItsGrandchild`. |
| internal/awsebs/creds.go | runAWS |  aws; ctx; Ctrl-C via InterruptContext | covered-fixed; trunk test `TestInterruptOfAWSEndsItsGrandchild`. |
| internal/broker/brokercmd.go | CLIRealDeps |  tail; no ctx | terminal-exempt |
| internal/broker/brokerlifecycle.go | pgrepArgv |  pgrep; no ctx | not-covered: process query |
| internal/brokerhook/brokerhook.go | Runner.fire |  shell; ctx | covered-already-ends-group |
| internal/callbroker/classifier.go | Classifier.invokePayload |  classifier; timed ctx | covered-already-ends-group |
| internal/callbroker/executor.go | pinnedCLI.run |  pack executor; ctx | covered-already-ends-group |
| internal/callbroker/executor.go | pinnedCLI.run |  pinned CLI; ctx | covered-already-ends-group |
| internal/capture/inner.go | driver.install |  installer; opts ctx | covered-already-ends-group |
| internal/capture/supervisor_linux.go | InstallerSupervisorMain |  installer; lifetime pipe | covered-already-ends-group |
| internal/capture/supervisor_linux.go | driver.installArtifacts |  self; ctx | covered-already-ends-group |
| internal/claudesecurity/claudesecurity.go | runSecurity |  security; no ctx | not-covered: uncancellable wrapper |
| internal/cli/agyusage.go | runAgyUsage |  usage --json; no ctx | not-covered: usage query |
| internal/cli/applyhostdepgate.go | runDepInstallCommand |  shell; no ctx | not-covered: uncancellable; terminal possible (the package-manager branch keeps the terminal; the vendor branch runs through `notty`, see the exempt table) |
| internal/cli/approveelicit.go | openURLOnHost |  URL opener; no ctx | not-covered: uncancellable browser launch |
| internal/cli/auth.go | openBrowserURL |  open; no ctx | not-covered: uncancellable browser launch |
| internal/cli/auth.go | openBrowserURL |  rundll32; no ctx | not-covered: uncancellable browser launch |
| internal/cli/auth.go | openBrowserURL |  xdg-open; no ctx | not-covered: uncancellable browser launch |
| internal/cli/backgroundadvance.go | startBackgroundAdvance |  self; detached | daemon-exempt |
| internal/cli/capturehost.go | captureStagingInNamespace |  podman unshare rm; no ctx | not-covered: uncancellable |
| internal/cli/capturelandlock_linux.go | superviseLandlockExec |  argv; supervisor | covered-already-ends-group |
| internal/cli/capturelandlock_linux.go | runLandlockCapture |  self; signal-aware | covered-already-ends-group |
| internal/cli/check/checkcmd.go | realExec |  argv; timed | covered-fixed: a timeout and a yolo interrupt both end the group, except a container runtime ([GF-D13](#GF-D13)); trunk test `TestASignalToCheckEndsItsProbesGrandchild`. |
| internal/cli/commands.go | psRunCmd |  argv; no ctx | not-covered: runtime listing query |
| internal/cli/forkbuild.go | computeInputTreeSHA |  git ls-tree; no ctx | not-covered: uncancellable query |
| internal/cli/forkbuildchild.go | forkBuildChildExec |  self; caller ctx/timer | covered-already-ends-group |
| internal/cli/herdr.go | runHerdrExec |  herdr; ctx | not-covered: notification/metadata queries |
| internal/cli/hostclaudeview.go | startHostClaudeAccessBroker |  broker; startup timer | daemon-exempt |
| internal/cli/hostclaudeview.go | startHostViewBroker |  broker; startup timer | daemon-exempt |
| internal/cli/hostfloor.go | startHostFloorHousekeepingChild |  self; detached | daemon-exempt |
| internal/cli/import.go | hostImportEnv |  --version; no ctx | not-covered: version probe |
| internal/cli/internalimagecopy.go | imageCopyCapture |  argv; no ctx | not-covered: uncancellable runtime query |
| internal/cli/internalimagecopy.go | imageCopyRun |  copier argv; no ctx; inherited stdio | not-covered: no context or timer; synchronous copy, no own group |
| internal/cli/macosuserprofile.go | runMacosUserProfile |  getconf; no ctx | not-covered: simple query |
| internal/cli/packaddlocal.go | gitOutput |  git; no ctx | not-covered: uncancellable |
| internal/cli/packlintlocalbranch.go | publishedURLOf |  git config; no ctx | not-covered: uncancellable query |
| internal/cli/packupdate.go | execProgramPreparationTo |  launcher; ctx | covered-already-ends-group |
| internal/cli/preparationapple.go | applePreparationListing |  container ls; ctx | not-covered: container listing |
| internal/cli/preparationapple.go | applePreparationInspect |  container inspect; ctx | not-covered: container query |
| internal/cli/preparationscheduler.go | preparationSchedulerProcess | yolo scheduler | daemon-exempt |
| internal/cli/programnpm.go | npmCaptureRunProcess | procgroup.Command | covered-fixed; trunk test `TestInterruptOfRunProgramNPMMiseEndsItsGrandchild`. |
| internal/cli/programnpm.go | observeNPMCaptureRuntimeWithConfig | node -p | covered-fixed; trunk test `TestInterruptOfRunProgramNPMProbeEndsItsGrandchild`. |
| internal/cli/programnpm.go | observeNPMCaptureRuntimeWithConfig | npm --version | not-covered: version probe |
| internal/cli/programnpm.go | resolveNPMCapture | npm install | covered-fixed; trunk test `TestInterruptOfRunProgramNPMEndsItsGrandchild`. |
| internal/cli/programnpm.go | npmCaptureCI | npm ci | covered-fixed; trunk test `TestInterruptOfRunProgramNPMCIEndsItsGrandchild`. |
| internal/cli/ps.go | psRunCmdCtx | runtime argv | not-covered: runtime queries |
| internal/cli/run/attachadditions.go | execWithStdin | runtime control | not-covered: supervisor messenger |
| internal/cli/run/hostkeychainenv.go | DefaultHostKeychainRead | security | not-covered: keychain query |
| internal/cli/run/inheritscope.go | inheritedSandboxUID | id -u | not-covered: identity query; no context |
| internal/cli/run/jailmain.go | startJailMain | runtime argv | not-covered: no context or timer |
| internal/cli/run/keeperrescue.go | rescueStream | runtime exec tar | not-covered: no context or timer |
| internal/cli/run/keeperspawn.go | realSpawnKeeper | keeper argv | daemon-exempt |
| internal/cli/run/loopholesruntime.go | Options.startExternalService | service argv | covered-already-ends-group |
| internal/cli/run/loopholesruntime.go | Options.startPackUpgradeDoorway | doorway argv | covered-already-ends-group |
| internal/cli/run/network.go | Options.startPortForwards | socat | not-covered: no context or timer |
| internal/cli/run/openaiauthmigration.go | singletonUsesLegacyOpenAIStatePath | ps | not-covered: process query |
| internal/cli/run/packfastpath.go | gitReadOnly | git | not-covered: no context or timer |
| internal/cli/run/proxy_other.go | runWithProxy | session argv | terminal-exempt |
| internal/cli/run/proxy_other.go | runArmedSession | session argv | terminal-exempt |
| internal/cli/run/proxy_other.go | runMacosUserProxy | session argv | terminal-exempt |
| internal/cli/run/runcmd.go | realExec | arbitrary argv | covered-fixed: a timeout and a yolo interrupt both end the group, except a container runtime ([GF-D13](#GF-D13)); trunk test `TestASignalToRunEndsItsProbesGrandchild`. |
| internal/cli/run/scratchremoval.go | startDetached | detached argv | daemon-exempt |
| internal/cli/run/storepackages.go | nixBuildImageExtrasProfile | nix build | not-covered: no context or timer; leads its own group (`nixchildren.Run`), ended by the launch signal arm when one is armed |
| internal/cli/run/storepackages.go | ResolvePackageLibraries | nix | not-covered: no context or timer; leads its own group (`nixchildren.Run`), ended by the launch signal arm when one is armed |
| internal/cli/shareddemand.go | sharedPreparationSpawn | yolo worker | daemon-exempt |
| internal/cli/stop.go | realStopExec | runtime argv | not-covered: runtime stop/query |
| internal/cli/storegc.go | reconcileStoreGCWith | yolo store-gc | not-covered: no context or timer |
| internal/cli/stores/stores.go | realProbeExec | runtime argv | not-covered: container queries |
| internal/cli/terminal.go | tmuxCmd | tmux | not-covered: no context or timer |
| internal/cli/terminal.go | kittenCmd | kitten @ | not-covered: no context or timer |
| internal/cli/update.go | installedVersion | --version | not-covered: version probe |
| internal/cliconform/cliconform.go | Build | go build | not-covered: no context or timer |
| internal/clipimage/reader.go | ExecRun | clipboard tool, called by `CopyText` | daemon-exempt: the writer leaves wl-copy or xclip serving the clipboard |
| internal/compat/detect.go | realDSCLUserExists | dscl | not-covered: account query |
| internal/config/localclones.go | gitRead | git | not-covered: no context or timer |
| internal/copilotauth/privatedaemon.go | startPrivateMode | yolo daemon | not-covered: no context or timer |
| internal/darwinpkg/gcroot.go | addRoot | nix-store | not-covered: no context or timer; leads its own group (`nixchildren.Run`), ended by the launch signal arm when one is armed |
| internal/darwinpkg/materialize.go | materializeWithArgv | nix build | not-covered: no context or timer; leads its own group (`nixchildren.Start`), ended by the launch signal arm when one is armed |
| internal/darwinpkg/materialize.go | skippedNames | nix eval | covered-fixed; trunk test `TestASigtermToSkippedNamesEndsItsNixGrandchild`. |
| internal/entrypoint/boot.go | miseUninstallTools | mise uninstall | covered-fixed: its timeout and an interrupt of the entrypoint both end the group (`runWithTimeout`, [runtime.go](../../internal/entrypoint/runtime.go)); the boot is still ended by the signal; trunk test `TestASignalToTheEntrypointEndsItsMiseUninstallsGrandchild`. |
| internal/entrypoint/durablereport.go | startDurableCountFn | yolo-jaild durable-size | daemon-exempt |
| internal/entrypoint/identity.go | gitConfigCmd | git config | not-covered: no context or timer |
| internal/entrypoint/jailmain.go | runProvisionStage | bash -c | terminal-exempt |
| internal/entrypoint/miseuserecord.go | newMiseUseRecorder | mise ls; Ctrl-C via NotifyContext | covered-fixed; trunk test `TestInterruptOfMiseUseLsEndsItsGrandchild`. |
| internal/entrypoint/nixrootwatcher.go | startNixRootWatcherFn | yolo-jaild nix-roots | daemon-exempt |
| internal/entrypoint/nodefloor.go | nodeVersionAt | node --version | not-covered: version probe |
| internal/entrypoint/packbootchecks.go | runPackBootCheck | /bin/sh hook | covered-already-ends-group |
| internal/entrypoint/runtime.go | setupPublishedPortLocalnet |  iptables; timed | not-covered: simple rule update |
| internal/entrypoint/runtime.go | startJailDaemonSupervisor |  yolo-jaild | daemon-exempt |
| internal/entrypoint/runtime.go | startContainerPortForwarding |  socat | daemon-exempt |
| internal/entrypoint/serverrefresh.go | runServerView |  npm; context | covered-already-ends-group |
| internal/entrypoint/serverrefresh.go | runServerInstall |  installer; context | covered-already-ends-group |
| internal/entrypoint/system_boot.go | generateLdCache |  ldconfig; timed | not-covered: simple cache update |
| internal/execx/nixclosure.go | NixClosureCommand |  arbitrary binary | not-covered: no context/deadline here |
| internal/ghbroker/forward.go | gitOriginRepo |  git remote; timed | not-covered: simple query |
| internal/ghbroker/runner.go | Runner.capture |  gh; timed; Ctrl-C via NotifyContext | covered-fixed; trunk test `TestInterruptOfGHCaptureEndsItsGrandchild`. |
| internal/ghbroker/runner.go | Runner.RunContextWithTimeout |  gh; context/timed | covered-already-ends-group |
| internal/gitbroker/https.go | httpsLeg.credentialRunOutput |  git credential; timed | covered-already-ends-group |
| internal/gitbroker/importfetch.go | runImportGit |  git; context | covered-fixed; tracked by the launch stop (`RunChild`); trunk test `TestInterruptOfImportGitEndsItsGrandchild`. |
| internal/gitbroker/selfcheck.go | probeVersion |  version; timed | not-covered: version probe |
| internal/gitbroker/upstream.go | startUpstream |  git; context | covered-already-ends-group |
| internal/gitexclude/gitexclude.go | Check |  git check-ignore | not-covered: no context; simple query |
| internal/gitexclude/gitexclude.go | File |  git rev-parse | not-covered: no context; simple query |
| internal/gitexclude/gitexclude.go | Line |  git rev-parse | not-covered: no context; simple query |
| internal/gitremote/preflight.go | gitOutputWithReapHook |  git; context | covered-already-ends-group |
| internal/hostfloor/prelaunch.go | Floor.runRefresh |  refresh; timed | covered-already-ends-group |
| internal/hostfloor/run.go | Floor.runBoundedTo |  arbitrary command; timed | covered-already-ends-group |
| internal/hostmigrate/hostmigrate.go | New |  migration commands | not-covered: no context/deadline |
| internal/hostmigrate/hostmigrate.go | isGoBinary |  go version | not-covered: version probe; no context |
| internal/hostmigrate/hostmigrate.go | DefaultGOBIN |  go env GOBIN | not-covered: simple query; no context |
| internal/hostmigrate/hostmigrate.go | DefaultGOBIN |  go env GOPATH | not-covered: simple query; no context |
| internal/hostprocesses/hostprocesses.go | runPS |  ps; context | not-covered: process-table query |
| internal/hostservice/boundedcommand.go | RunBoundedCommandWithEnv |  arbitrary command; timed | covered-already-ends-group |
| internal/hostservice/hostservice.go | Session.ExecAllowlisted |  allowlisted command; timed | not-covered: callers only process queries |
| internal/image/autoload.go | AutoLoadOptions.fill |  runtime command | not-covered: no context/deadline |
| internal/image/autoload.go | runCapture |  runtime query | not-covered: no context/deadline |
| internal/hostrun/host.go | hostRun.execute | &exec.Cmd literal | terminal-exempt |
| internal/image/autoload.go | runNixBuildContext |  nix; context | covered-fixed; trunk test `TestASigtermEndsTheImageBuildsNixGrandchild`. |
| internal/image/build.go | BuildOCIImage |  nix build | not-covered: no context/deadline; leads its own group (`nixchildren.Start`), ended by the launch signal arm when one is armed |
| internal/image/builderoffload.go | ensureBuilderKey |  ssh-keygen | not-covered: no context/deadline; no terminal (it runs only when the public key is missing, with `-N ""` and no passphrase prompt) |
| internal/image/builderoffload.go | realSessionDeps |  runtime command | not-covered: no context/deadline |
| internal/image/builderoffload.go | realSessionDeps |  runtime/ssh query | not-covered: no context/deadline |
| internal/image/gcroot.go | AddRoot |  nix-store | not-covered: no context/deadline; leads its own group (`nixchildren.Run`), ended by the launch signal arm when one is armed |
| internal/image/layercopy.go | copyImageWatched |  copier argv (`execx.NixClosureCommand`); no ctx | not-covered: no context or timer; synchronous copy, no own group (`copier` or `podman unshare -- copier`) |
| internal/image/stockimage.go | EvalImageIdentityContext |  nix eval; timed | covered-fixed; trunk tests `TestCancelledNixEvalEndsItsGrandchild` and `TestASigtermEndsTheImageIdentityEvalsNixGrandchild`. |
| internal/image/stockimage.go | nixStorePathValid |  nix-store; timed | not-covered: simple validity query |
| internal/journald/journaldcmd.go | spawnAndStreamWithStop |  journalctl/log; stop channel | not-covered: log query/stream |
| internal/journald/macoslogcmd.go | lookupSandboxUID |  id | not-covered: simple query; no context |
| internal/launchservice/agent.go | RunAgent |  agent; inherited stdio | terminal-exempt |
| internal/launchservice/launchservice.go | Running.spawn |  service; readiness timeout | covered-fixed; trunk test `TestASigtermToTheRunAgentProcessEndsTheServicesGrandchild`. |
| internal/loopholes/runtime.go | runOne |  doctor command; timed | covered-already-ends-group |
| internal/macosuser/guestprocs_darwin.go | sandboxUIDReal |  id; timed | not-covered: simple query |
| internal/macosuser/packtreereap.go | startPackTreeReaperReal |  reaper | daemon-exempt |
| internal/macosuser/podmanworkloadsconflict.go | runPodmanBounded |  podman; timed | not-covered: workload listing |
| internal/macosuser/proctable_other.go | readProcessTable |  ps | not-covered: simple query; no context |
| internal/macosuser/real.go | sandboxUserExistsReal |  id; timed | not-covered: simple query |
| internal/macosuser/real.go | gitConfigReal |  git config; timed | not-covered: simple query |
| internal/macosuser/real.go | commandFor |  foreground command | terminal-exempt |
| internal/macosuser/real.go | takenIDsReal |  dscl; timed | not-covered: simple query |
| internal/macosuser/real.go | setRandomPasswordReal |  openssl rand; timed | not-covered: random generation |
| internal/macosuser/real.go | setRandomPasswordReal |  sudo shell | terminal-exempt |
| internal/macosuser/real.go | runKeychainExport |  security; timed | not-covered: keychain query |
| internal/macosuser/real.go | verifyCAReal |  security; timed | not-covered: trust query |
| internal/macosuser/real.go | stagingRootFactsReal |  ls; timed | not-covered: ACL query |
| internal/macosuser/real.go | darwinUserTempDirReal |  getconf; timed | not-covered: simple query |
| internal/macosuser/real.go | accountNameOfUIDReal |  id; timed | not-covered: simple query |
| internal/macosuser/real.go | primaryGroupOfReal |  id; timed | not-covered: simple query |
| internal/macosuser/sessionguard.go | realGuardSeams |  session command | terminal-exempt |
| internal/mcpauth/keychainsource.go | defaultRunKeychainSecurity |  security; context | not-covered: keychain operation |
| internal/mcpauth/servicecustody.go | runClientSecretCommand |  configured command; timed/context | covered-fixed; trunk test `TestInterruptOfClientSecretCommandEndsItsGrandchild`. |
| internal/modelmenu/modelmenu.go | runCatalogCtx |  catalog command; context | covered-fixed; trunk test `TestInterruptOfRunCatalogEndsItsGrandchild`. |
| internal/notty/notty.go | Main |  configured command; optional timeout | covered-already-ends-group |
| internal/notty/notty.go | detachMain |  detached command | daemon-exempt |
| internal/openaiauthdaemon/login.go | openBrowser |  browser opener | not-covered: no context/timer |
| internal/openaiauthhost/codexdaemon.go | realDaemonProcs |  ps | not-covered: simple query; no context |
| internal/openaiauthhost/host.go | Launch.Run |  agent; inherited stdio | terminal-exempt |
| internal/openaiauthhost/privatedaemon.go | startPrivateMode |  launch-owned daemon | not-covered: no context/timer; ends with parent |
| internal/packmigrate/apply.go | inCheckout |  git rev-parse | not-covered: simple query; no context |
| internal/packmigrate/apply.go | tracked |  git ls-files | not-covered: simple query; no context |
| internal/packmigrate/apply.go | gitMove |  git mv | not-covered: no context/timer |
| internal/packsrc/gitbin.go | askXcrunForGit |  xcrun --find; timed | not-covered: simple query |
| internal/packsrc/replay.go | scratch.gitRun |  git; budget context; Ctrl-C via NotifyContext | covered-fixed; tracked by the launch stop (`RunChild`); trunk test `TestInterruptOfReplayGitEndsItsGrandchild`. |
| internal/packsrc/replay.go | Store.GitVersionContext |  git version; context | not-covered: version probe |
| internal/packsrc/store.go | Store.gitCmdWith |  git; non-Detached owns the terminal, Detached ends its group (DetachGit) | terminal-exempt |
| internal/procgroup/procgroup.go | Command |  arbitrary command; context | covered-already-ends-group |
| internal/prune/prunecmd.go | realProbeExec |  probe argv; timed | covered-fixed: a timeout and a yolo interrupt both end the group, except a container runtime ([GF-D13](#GF-D13)); trunk test `TestASignalToPruneEndsItsProbesGrandchild`. |
| internal/prune/skillimports.go | compactSkillImportObjects |  git gc | not-covered: no context/timer |
| internal/prune/skillimports.go | syncSkillImportKeepRefs |  git for-each-ref | not-covered: simple query; no context |
| internal/prune/skillimports.go | syncSkillImportKeepRefs |  git update-ref -d | not-covered: no context/timer |
| internal/prune/skillimports.go | syncSkillImportKeepRefs |  git cat-file | not-covered: simple query; no context |
| internal/prune/skillimports.go | syncSkillImportKeepRefs |  git update-ref | not-covered: no context/timer |
| internal/runtime/podmanattempt.go | RunPodmanAttempt |  podman probe; deadline | not-covered: readiness queries |
| internal/sandbox/sandbox_linux.go | Run |  self; inherited stdio | terminal-exempt |
| internal/selfupdate/apply.go | RunStep |  update argv; may prompt on the terminal; context source not shown interrupt-aware | terminal-exempt |
| internal/selfupdate/check.go | gitCommand |  git; context | covered-already-ends-group |
| internal/selfupdate/state.go | SpawnBackgroundCheck |  detached yolo check | daemon-exempt |
| internal/skillimports/project.go | Store.gitLimited |  git; output bound only | not-covered: no context/timer |
| internal/skillimports/store.go | Store.EnsureObjectStore |  git init | not-covered: no context/timer |
| internal/skillimports/store.go | Store.HasCommit |  git cat-file | not-covered: simple query; no context |
| internal/storegc/scheduler.go | ExecCommand |  scheduler command | not-covered: no context/timer |
| internal/supervisor/supervisor.go | child.start |  supervised daemon | not-covered: no context/timer; parent-owned |
| internal/tapprograms/archive.go | ExtractBinary |  xz -dc | not-covered: no context/timer; decompressor |
| internal/tapprograms/fetch.go | Fetcher.runCmd |  brew; context; Ctrl-C via InterruptContext | covered-fixed; tracked by the launch stop (`RunChild`); trunk test `TestInterruptOfBrewEndsItsGrandchild`. |
| internal/telemetryd/cgroup_linux.go | resolveContainerCgroupHost |  podman inspect; timed | not-covered: simple query |
| internal/telemetryd/cgroup_linux.go | resolveContainerCgroupHost |  runtime inspect; timed | not-covered: simple query |
| internal/telemetryd/telemetryd.go | defaultProbeRunner |  yeet run; Ctrl-C via NotifyContext | covered-fixed; trunk test `TestInterruptOfDeepProbeEndsItsGrandchild`. |
| internal/testsupport/home.go | startingGoCache |  go env GOCACHE | not-covered: simple query; no context |
| internal/testsupport/releasebaseline/releasebaseline.go | git |  git | not-covered: no context/timer |
| internal/testsupport/shellwords.go | ShellWords |  sh -c | not-covered: no context/timer |
| internal/testutil/yolobinary.go | buildYolo |  go build | not-covered: no context/timer |
| internal/toolskills/runner.go | Runner.List |  mise; timed/context | covered-already-ends-group |
| internal/ttyproxy/ttyproxy.go | Observer.command |  terminal child | terminal-exempt |
| internal/version/srcskew.go | gitOut |  git; timed | not-covered: repository queries |
| internal/version/version.go | binaryDescribe |  git describe; timed | not-covered: version query |
| internal/worktreereap/reap.go | ProcessCwds |  lsof; timed | not-covered: simple query |
| `cmd/yolo-cglimit/main.go`, `internal/capture/landlock_linux.go`, `internal/entrypoint/exec.go`, `internal/entrypoint/iopriority.go`, `internal/sandbox/sandbox_linux.go`, `internal/cli/internal.go` | syscall.Exec group | terminal-exempt: replaces the process and starts no child. |
| internal/worktreereap/reap.go | runGit |  git; timed; Ctrl-C via NotifyContext | covered-fixed; trunk test `TestInterruptOfRunGitEndsItsGrandchild`. |

| Child | Verdict |
| :--- | :--- |
| The configured secret command: `runClientSecretCommand` in `internal/mcpauth/servicecustody.go` | Covered; fixed with `procgroup.Own`. |
| The model catalog program: `runCatalog` in `internal/modelmenu/modelmenu.go` | Covered; fixed with `procgroup.Own`, and Ctrl-C now cancels it through `signal.NotifyContext`. |
| `mise install`, `npm install` and `npm ci`: `npmCaptureRunProcess`, `resolveNPMCapture` and `npmCaptureCI` in `internal/cli/programnpm.go` | Covered; fixed with `procgroup.Command`, and the resolve entry takes Ctrl-C through `signal.NotifyContext`. |
| `yolo approve`, started by `Decision` in `internal/approvalnotify/main.go` | Covered; fixed with `procgroup.OwnInterrupt`: the interrupt goes to the group first, and the group is killed after a cancelled wait. |
| `terminal-notifier`, started from `internal/approvalnotify/terminalnotifier.go` | Not covered: it starts no processes of its own. |
| `nix eval`: `EvalImageIdentityContext` in `internal/image/stockimage.go`, and the cancellable nix children in `internal/image/autoload.go` | Covered; `EvalImageIdentityContext` ends its nix child through `interruptOnCancel`, and is tested by `TestCancelledNixEvalEndsItsGrandchild` and `TestASigtermEndsTheImageIdentityEvalsNixGrandchild`. `runNixBuildContext` in `internal/image/autoload.go` is covered and tested by `internal/image/nixgroup_test.go`: the interrupt goes to the nix process group, and the group is killed after `nixCancelGrace`. |
| `git fetch`: `runImportGit` in `internal/gitbroker/importfetch.go` | Covered; fixed with `procgroup.Command`. Ctrl-C ends git and its children through `procgroup.InterruptContext`, tested by `TestInterruptOfImportGitEndsItsGrandchild`. Git cannot prompt here: the environment sets `GIT_TERMINAL_PROMPT=0`. |
| `aws`: `ExecRunner` in `internal/awsauth/mint.go` | Covered; fixed with `procgroup.Command`. Ctrl-C ends aws and its children through `procgroup.InterruptContext`, tested by `TestInterruptOfAWSModelListEndsItsGrandchild`. It captures both streams and does not read the terminal. |
| `brew`: `Fetcher.runCmd` in `internal/tapprograms/fetch.go` | Covered; fixed with `procgroup.Command`. Ctrl-C ends brew and its children through `procgroup.InterruptContext`, tested by `TestInterruptOfBrewEndsItsGrandchild`. |
| `realProbeExec` in `internal/cli/stores/stores.go` | Not covered: a container query. Its survey row is above. |

**Exempt children.** They keep their behavior. The builder confirmed each row below:

| Child | Exception |
| :--- | :--- |
| `runWithProxy`, `runArmedSession` and `runMacosUserProxy` in `internal/cli/run/proxy_other.go`; `runWithProxy` and `runArmedSession` in `internal/cli/run/proxy_unix.go` (their session child is started through the ttyproxy observer, `Observer.command`, a survey row) | Owns the terminal: the session runs in the user's terminal, under the launch's arm. |
| `Observer.command` in `internal/ttyproxy/ttyproxy.go` | Owns the terminal: the terminal child of a proxied session. |
| `Run` in `internal/sandbox/sandbox_linux.go` | Owns the terminal: it re-executes itself (`/proc/self/exe`) with inherited stdio. The non-Linux `Run` in `internal/sandbox/sandbox_other.go` starts no child. |
| `RunAgent` in `internal/launchservice/agent.go` | Owns the terminal: the agent inherits the launch's stdio. |
| `runProvisionStage` in `internal/entrypoint/jailmain.go` | Owns the terminal: its `bash -c` runs in the boot's foreground, so Ctrl-C reaches it. |
| `commandFor` in `internal/macosuser/real.go` | Owns the terminal: a foreground command run with the launch's stdio. |
| `setRandomPasswordReal` in `internal/macosuser/real.go` (the `sudo` shell) | Owns the terminal: sudo may prompt on the terminal. Its `openssl rand` call is a separate, not-covered survey row. |
| `CLIRealDeps.RunTail` in `internal/broker/brokercmd.go` | Owns the terminal: a follow that the user stops with Ctrl-C on the terminal. |
| `hostRun.execute` in `internal/hostrun/host.go` | Owns the terminal: it keeps the terminal's foreground group (no `Setpgid`), so Ctrl-C and a sudo prompt reach it. The host form ignores INT and forwards TERM and HUP (HX-D8). |
| `realGuardSeams.start` in `internal/macosuser/sessionguard.go` (the session command) | Owns the terminal: the command gets the process's own stdin, stdout and stderr (`os.Stdin`, `os.Stdout`, `os.Stderr`). |
| `Store.gitCmdWith` in `internal/packsrc/store.go`, when the store is not `Detached` | Keeps the terminal's group. Its environment sets `GIT_TERMINAL_PROMPT=0`, but ssh can still read a passphrase from `/dev/tty`, so it is not moved to a group of its own. A `Detached` store already ends its whole group on cancel (`DetachGit`). Consequence: a context cancel that is not a terminal Ctrl-C ends only git, not its transport helper (documented at `store.go`, non-Detached note). |
| `RunStep` in `internal/selfupdate/apply.go` (the update step run by `yolo update`) | Keeps the terminal's group: a step such as a package manager may prompt on `/dev/tty`, so a Ctrl-C from the terminal reaches it and its grandchildren. Consequence: a cancel that is not a terminal Ctrl-C (a context cancel with no terminal signal) ends only the direct child, not the step's grandchildren. |
| `runDepInstallCommand` in `internal/cli/applyhostdepgate.go` | Two branches. A package manager's hint keeps the terminal's group (`c.Run()`), because its `sudo` asks for a password on `/dev/tty`. A vendor installer script (`noTerminal`) runs through `internal/notty` with no controlling terminal and a `/dev/null` stdin, so it cannot prompt on the gate's terminal. Its Setsid group has no timeout and no kill-after, so a script that ignores the signal is not forcibly ended. |
| `spawnGuard` in `internal/approvalnotify/guard.go` | Meant to outlive its parent (Setsid). |
| `startBackgroundAdvance` in `internal/cli/backgroundadvance.go` | Meant to outlive its parent: a detached self-run. |
| `startHostClaudeAccessBroker` and `startHostViewBroker` in `internal/cli/hostclaudeview.go` | Meant to outlive its parent (Setsid). |
| `startHostFloorHousekeepingChild` in `internal/cli/hostfloor.go` | Meant to outlive its parent: a detached child in its own session with no stdio. |
| `preparationSchedulerProcess` in `internal/cli/preparationscheduler.go` | Meant to outlive its parent: the preparation scheduler. |
| `sharedPreparationSpawn` in `internal/cli/shareddemand.go` | Meant to outlive its parent: the detached host worker. |
| `realSpawnKeeper` in `internal/cli/run/keeperspawn.go` | Meant to outlive its parent (Setsid). |
| `startDetached` in `internal/cli/run/scratchremoval.go`, called by `spawnScratchRemover` | Meant to outlive its parent (Setsid). |
| `startDurableCountFn` in `internal/entrypoint/durablereport.go` | Meant to outlive its parent (its own process group). |
| `startNixRootWatcherFn` in `internal/entrypoint/nixrootwatcher.go` | Meant to outlive its parent (its own process group). |
| `startJailDaemonSupervisor` and `startContainerPortForwarding` in `internal/entrypoint/runtime.go` | Meant to outlive its parent: the in-jail supervisor and the socat forwarder. |
| `startPackTreeReaperReal` in `internal/macosuser/packtreereap.go` | Meant to outlive its parent (Setsid). |
| `detachMain` in `internal/notty/notty.go` | Meant to outlive its parent: it detaches the command into its own session. |
| `SpawnBackgroundCheck` in `internal/selfupdate/state.go` | Meant to outlive its parent (Setsid). |
| `ExecRun` in `internal/clipimage/reader.go`, as `CopyText`'s writer | Meant to outlive its parent after a successful copy: the `wl-copy` or `xclip` process serves the clipboard. |
| A `podman` or `container` command run by `realExec` in `internal/cli/run/runcmd.go` or `internal/cli/check/checkcmd.go`, or by `realProbeExec` in `internal/prune/prunecmd.go` | Its own children may be doing work that every later runtime command waits for ([GF-D13](#GF-D13)). Only the process yolo started is killed. |

Filling in and correcting these tables is part of the build. It needs no design ruling, because the two tests
above decide every row.

### 4.6 Feedback to Goldfish (`GF-D9`)

Friction is filed when it is met, by whoever meets it. Every item in [§7](#7-build-items) therefore ends by
filing its own, and one further item files what this audit already found. This way the feedback does not depend
on which item happens to land last.

A worker's run ends when its change lands, so an item that was split into parts has no run report of its own to carry the outcome. For such an item, the outcome for the whole item is recorded here, in this section, as that part of its run report.

This audit's own item reports only what a run of the installed `goldfish` shows ([GF-D12](#GF-D12)). These three
findings are confirmed that way on Goldfish `0.2.0-dev`:

- A probe that allows a non-zero exit accepts any code. It cannot state the code it expects, and an unknown key
  such as `expect_exit` is ignored without a warning.
- Probes inherit the caller's environment, apart from the home and XDG directories and `NO_COLOR`, so results can differ
  inside a jail.
- The bad-envelope message points to `schemas/decision-envelope.schema.json` without saying that the file is in
  Goldfish's repository, not the caller's.

**Goldfish friction in [Hold worker counts and child processes within bounds](#hold-worker-counts-and-child-processes-within-bounds).**
This item was split into parts, and this is its outcome for the whole item, its parts and its closing checks.

- No Goldfish friction was met, as far as the surviving records show.
- Read: the run logs that still exist, the run reports, the commit messages of the landed parts, and the tickets on the Goldfish board.
- No longer existing: the run logs and per-run reports of the first twelve parts. Each kept one final report, which holds no prose, so their commit messages and tickets were read instead.
- Two reports were filed on the Goldfish board by `project:yolo-jail/agent`, and its maintainers closed both as not about Goldfish. Neither stands as Goldfish friction.
  - The first was the lane's test runner refusing a package-wide `go test`. The refusal was also reported once on another board, and the project that owns the runner tracks the fix.
  - The second was drift between the two tables in [§4.5.1](#451-which-workers-and-children-the-rules-cover-gf-d11), which later parts corrected. A search for duplicates is on record before it. No search is on record before the first. A later search found no duplicate of either on the Goldfish board.
- One worker looked for a friction command in `goldfish`, found none, and wrongly concluded that nothing could be filed. Filing goes through `flapboard`, so this is not a fault in Goldfish.

---

## 5. Decision Ledger

Every row is a **designer decision** that the owner may overturn. [GF-D1](#GF-D1) to [GF-D4](#GF-D4) come from
the owner's request (*"now I want you to make all yolo-jail pieces goldfish compliant."*);
[GF-D5](#GF-D5) to [GF-D10](#GF-D10) come from the
[saved request](../intake/item-idea-91c876e177.txt); [GF-D11](#GF-D11) to [GF-D13](#GF-D13) answer
build workers' questions: who writes the surveys, which Goldfish findings the audit's own item reports, and
whether a timed-out Podman command is ended with its children. [GF-D14](#GF-D14) comes from an operator's
filed request and answers a build worker's question: how a signal to a launch ends its children.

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
| <a id="GF-D9"></a>**GF-D9** | File Goldfish feedback with each item, plus one item for what this audit found ([§4.6](#46-feedback-to-goldfish-gf-d9)). For an item split into parts, the outcome is recorded in [§4.6](#46-feedback-to-goldfish-gf-d9). Rejected: one report at the very end, which loses detail and waits on the slowest item. | Friction is described best by whoever just met it. | Partly: this audit's findings; the worker-count item's outcome is recorded too |
| <a id="GF-D10"></a>**GF-D10** | The items in [§7](#7-build-items) can land in any order. An item that needs the shared action-result helper ([§4.2](#42-action-results-gf-d6)) or the shared bypass-flag assertion ([§4.1](#41-level-3-refusals-gf-d5)) adds it if it is not there yet. | No item has to wait for another. | Not applicable |
| <a id="GF-D11"></a>**GF-D11** | The worker who builds an item does its survey and writes the result into this document. For long operations, five classes of work decide what is listed, and each gap is fixed at its caller in `internal/cli/` or inside `progressCoordinator` ([§4.3](#43-progress-for-long-and-parallel-work-gf-d7)). For child processes, a child that yolo can cancel or time out and that can start processes of its own is covered, and one item fixes all of them, including the npm, approval and nix children ([§4.5.1](#451-which-workers-and-children-the-rules-cover-gf-d11)); a covered child must still end on Ctrl-C. Rejected: timing each operation, since the result depends on the machine; replacing `progressCoordinator` with the build panel, which is built around builds; and a follow-up item for the children the first survey did not examine. | A survey records what the code does, so it needs no designer, and fixed classes let two readers reach the same list. Two tests decide every child. | No |
| <a id="GF-D12"></a>**GF-D12** | The audit's own item reports only findings that a run of the installed `goldfish` shows ([§4.6](#46-feedback-to-goldfish-gf-d9)). A gap in Goldfish's Go packages is reported by the item whose code meets it: the missing `ActionResult` assertion in `clitest` belongs to [the everyday actions item](#add-json-results-to-everyday-yolo-actions). Rejected: dropping that gap, since it is real in the installed source. | A run is evidence anyone can repeat, and the worker who needs the assertion can say what it should check. | Not applicable |
| <a id="GF-D13"></a>**GF-D13** | A timed-out child is ended with its process group unless its program is a container runtime, `podman` or `container`; then only the process yolo started is killed, as today ([§4.5.1](#451-which-workers-and-children-the-rules-cover-gf-d11)). Rejected: ending the group for every program, which can abort the cleanup Podman does after a reboot; leaving the three mixed functions unfixed, which keeps their `nix` and `git` children running after a timeout; and marking Podman's own child so that it is spared, since yolo does not start that process. | [`podman-readiness.md`](../reference/podman-readiness.md#the-gate) already forbids killing the readiness attempt's process group, for the same reason ([PR-D2](../reference/podman-readiness.md#PR-D2)). | No |
| <a id="GF-D14"></a>**GF-D14** | SIGINT, SIGTERM and SIGHUP to a launch end its covered children the same way: the launch's stop interrupts each tracked group, waits up to the existing 10 seconds for all of them together, and kills what is left, including a group whose child exited in time ([§4.5.1](#451-which-workers-and-children-the-rules-cover-gf-d11)). Rejected: cancelling each child's context on SIGTERM and SIGHUP too, since the launch could still exit before the group is killed, and the aws-auth daemon would lose a mint in flight; and refusing every command after the stop, since the teardown runs commands of its own. | The stop already tracks, waits and has a limit, so one mechanism covers every signal. | Yes: brew, import git, the aws model-list fetch and the replay git are tracked through `nixchildren.RunChild`, and the stop kills a group whose child exited in time (`TestASignalToALaunchEndsEachChildsGrandchild`, `TestStopKillsTheGroupOfATrackedChildThatExitedInTime`) |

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
  - **Ref:** [§4.5](#45-rules-for-unattended-work-gf-d8), [§4.5.1](#451-which-workers-and-children-the-rules-cover-gf-d11), [GF-D8](#GF-D8), [GF-D11](#GF-D11).
  - **Where:** non-test callers of `runtime.NumCPU` and of `exec.CommandContext` under `internal/` and `cmd/`, and `exec.Command` children that yolo later kills or signals; `internal/capture/inner.go` (`endProcessGroup`) as the pattern to reuse.
  - **Survey:** the builder completes and corrects the tables in [§4.5.1](#451-which-workers-and-children-the-rules-cover-gf-d11) in this same item. A newly found child is judged by the two tests there and needs no new ruling.
  - **Verify:** targeted `go test -short` on each changed package, with tests that wait on events rather than elapsed time.

<!-- tillr: item id="item-goldfish-worker-and-child-bounds" seat="build" paths="internal/,cmd/,docs/design/goldfish-compliance.md" from="item-idea-91c876e177" prose="2" -->

- **c1:** [§4.5.1](#451-which-workers-and-children-the-rules-cover-gf-d11) lists every default worker count and every covered child under `internal/` and `cmd/`, by file and function, with its final verdict. It no longer says that the survey is partial.
- **c2:** No default worker count uses `runtime.NumCPU`, and a test fails if one is added. Uses that state the machine's size are exempted by name, with a reason. `go.mod` declares Go 1.25 or later, or the count reads the quota itself.
- **c3:** A count the user set explicitly still wins.
- **c4:** For each child fixed, a test starts a grandchild, cancels the command, and waits on an event that shows the grandchild has ended. Where the fix moves a child out of the terminal's process group, a test also shows that interrupting yolo cancels that child.
- **c5:** Children that own the terminal or may prompt on it, and daemons meant to outlive their parent, keep their behavior. The exempt table in [§4.5.1](#451-which-workers-and-children-the-rules-cover-gf-d11) names each one by file and function, with its exception.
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


