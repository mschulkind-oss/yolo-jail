---
status: current
verified: 2026-09-13
verified_commit: 71e86789
covers:
  - internal/cli/hostapplysurvey.go
  - internal/cli/hostapplyverdict.go
  - internal/cli/hostapplyfailures.go
  - internal/cli/hostapplyremedy.go
  - internal/cli/hostapplydetail.go
  - internal/cli/hostapplynotch.go
  - internal/cli/hostapplyjson.go
  - internal/cli/applyhostdeps.go
  - internal/cli/applyhostdepgate.go
  - internal/cli/applyhostprune.go
  - internal/cli/apply.go
  - internal/cli/run/launchlog.go
  - internal/cli/run/launchcontext.go
  - internal/cli/run/hostlaunchcontext.go
  - internal/cli/hostlaunchcontext.go
  - internal/progress/
  - internal/entrypoint/catalog.go
  - internal/depcheck/
tags: [cli, ux, host-apply, launch, reporting, tiers]
summary: "How yolo decides what to print: a report tier is assigned where a fact is produced and consumed by the printer, so the classification rather than the emitter decides the rendering. Every `yolo host apply` run ends in one sentence stating its own result; a launch has no quiet mode; and a missing declared dependency is a blocker that refuses an apply rather than a line in the middle of one."
---

# Report tiers — what `yolo host apply` and a launch decide to print

**Status:** CURRENT. [The verdict block](#the-verdict-block) (its outcome table, its counts and
the footer) was re-verified on 2026-10-02 against `fe504e58` and the changes landed with this
revision; the rest was last verified in full against `71e86789`, 2026-09-13.

**Needs your ruling:** [OQ-RO8](#OQ-RO8) (whether the dry run's exit follows its ruling or its
code) and [OQ-RO10](#OQ-RO10) (whether a successful `--assert` names a next command). [OQ-RO9](#OQ-RO9) was ruled in review on 2026-10-05: a launch's disclosure shows a build
line by its digest, and every act that builds prints the line in full first. That ruling was
built on 2026-10-08 in `d180f627a`.

Two commands in yolo produce long output for three different readers: `yolo host apply`, which
renders pack surfaces into a real `$HOME`, and a container launch. A **report tier** *(coined
here)* is the class of fact a line states, assigned **where the fact is produced** — in the result
structs and the survey — and consumed by the printer to decide *whether* the line prints, *how many
times*, and *under which flag*.

A tier is deliberately neither a log level nor a severity. A level is a property the emitter picks
in the moment; a tier is a property of the fact, so two emitters stating the same fact get the same
tier. Severity cuts across it: a kind refusal is a refusal and sits in tier 1, while an MCP entry
loss is a warning and sits in tier 3.

Above the tiers sits the thing they serve: **the command states its own result.** Every `host
apply` run — in both postures, on every branch, including the degenerate ones — ends in one
sentence saying how it went, with the counts underneath it as evidence rather than in place of it.

| Component | Lives in |
| :--- | :--- |
| The tier vocabulary and the roll-up that carries it | `internal/cli` (`reportTier`, `tierRun`, `tierLoss`, `hostApplySurvey`) |
| The verdict line, the counts, the footer | `internal/cli` (`printHostApplyVerdict`, `hostApplyVerdict`, `hostApplyOutcome`) |
| Tier-3 grouping and the remedy contract | `internal/cli` (`hostDepBlockers`, `depBlockerGroups`, `printRemedyGroups`) |
| The default/detail split | `internal/cli` (`reportVerbose`, `reportDestination`, `hostapplydetail.go`) |
| Tier-1 notch facts, said once | `internal/cli` (`hostapplynotch.go`) |
| The dependency pre-flight and its gate | `internal/cli` (`resolveHostDeps`, `gateHostDeps`, `hostDepFinding`), `internal/depcheck` |
| The machine document, and the acting posture's refusal | `internal/cli` (`buildHostApplyDoc`, `emitHostApplyDoc`, `jsonRefusedForPosture`, `refuseJSONForActingApply`) |
| The launcher's half of one launch's record | `internal/cli/run` (`launchLog`, `LaunchLogName`) |
| The [archaeology records](#archaeology-records) in both launch logs | `internal/cli/run` (`recordLaunchContext`, `HostLaunchLog.RecordContext`), `internal/cli` (`hostlaunchcontext.go`) |
| The boot catalog's compression | `internal/entrypoint` (`CatalogInstalledOrphans`, `catalogSummary`) |

**Reads with:** [`host-apply-staleness.md`](host-apply-staleness.md) (the change predicate and the
survey's gate semantics, which this doc consumes and does not alter),
[`self-documenting-cli.md`](self-documenting-cli.md) (the machine-readable-output requirement whose
boundary this extends from verb to posture),
[`information-at-the-point-of-need.md`](information-at-the-point-of-need.md) (where reasoning goes
when it leaves a report), [`perf-logging.md`](perf-logging.md) (the `--verbose` flag's reservation,
and the per-workspace log precedent `launch.log` inherits).

For the flags themselves — `--assert`, `--verbose`, `--format` — run `yolo host apply --help`. That
is the authority for the surface; this doc is the mechanism behind it.

---

## Principles

Cited by number from sibling docs and code comments. **P7 is the one the other seven serve** — it
is numbered last so the existing P1–P6 citations keep resolving, not because it ranks last.

- **P1 — One fact, once.** A property of the *notch* is stated once per run. A property of the
  *pack set* is stated once per set. A per-destination fact is stated per destination only when it
  is a change or a loss.
- **P2 — Every loss names its remedy, in copy-paste form, and names the scope the remedy covers.**
  A loss with no remedy says so rather than borrowing a `⚠` it cannot cash. Feedback belongs at the
  point of the act, so the message at that point has to carry the whole load — nothing else will.
- **P3 — Facts and remedies; the *why* lives in the manual.** The report states what is true of
  this run and what to do about it. The reasoning behind a rule is for the person changing the
  rule, not the person meeting it
  ([`information-at-the-point-of-need.md`](information-at-the-point-of-need.md), *What about the
  reasoning?*), and P8 says where it goes instead.
- **P4 — Disclosures are never suppressible.** Progress and provenance may be compressed to a line,
  but the decision they report stays visible on every launch. A quiet mode that could hide the
  host-access banner would delete the one thing
  [`OQ-TP9`](trust-paths.md#OQ-TP9) kept when it deleted the approval gate.
- **P5 — No silent skip survives this.** The census invariant is *named*, not *itemized*: a kind
  the host notch refuses appears in the report, and appearing once is appearing.
- **P6 — Counts count what the reader cares about.** Files, keys, servers, skills — not the
  destinations a loop visited; and "in sync" means *compared and equal*, not *not compared*.
- **P7 — The command states its own result; the reader never computes it.** Every run ends in one
  sentence saying how it went, and the counts sit underneath that sentence rather than standing in
  for it. A reader who has to sum lines to learn the outcome is being handed the command's own job.
  The corollary is the sharper half: a finding that decides the outcome belongs **in** the result,
  not merely somewhere in the stream that scrolled past.
- **P8 — The report states facts, not rationale.** The reader is experienced with this tool, and
  explaining a design decision to them is what a manual is for. Terse and consistent beats
  self-explaining, which is why P8 comes with a closed vocabulary
  ([the report vocabulary](#the-report-vocabulary)): one fixed word per outcome, used everywhere,
  never varied for the sake of prose. The carve-out is explicit — a sentence or two where something
  really is unique to this run.

## Invariants

- **A tier is assigned where the fact is produced, never where it is printed.** The result structs
  and the survey carry it; the printer only reads it. An emitter that picks its own rendering is
  the failure this whole mechanism replaces.
- **The verdict prints on every path, in both postures**, the zero-packs branch included. Both
  branches are callers of `printHostApplyVerdict`.
- **Every tier-3 class is represented in the verdict.** A loss contributes a count; a blocker
  contributes its *name*. Grouping may compress the lines above the verdict; it may never leave the
  verdict silent about a class.
- **No default view omits a loss or a blocker.** Grouping compresses the *lines*, never the *set*:
  every dropped entry name, every adopted skill name and every missing binary appears in the
  default view, in its group, and again by class in the verdict line.
- **The user's existing value is never printed, at any verbosity.** A config value can be a
  credential and a terminal transcript gets pasted into bug reports. The *incoming* value is the
  pack's declaration and may be shown under `--verbose`.
- **A dependency yolo could not probe is not missing.** A contribution with no `bin`, or one the
  probe never saw, is *not probed* and counts separately. yolo may not call an environment unready
  on evidence it does not have.
- **Silence is NO.** `promptYesNo` returns false for a nil stdin and for EOF, so an unattended
  `--assert` refuses rather than installing.

## The tiers

| Tier | Definition | Default rendering | `--verbose` adds |
| :--- | :--- | :--- | :--- |
| **1 — Notch facts** | True of this notch regardless of the home: which kinds apply *at launch only* and which do not apply here, which keys the user config declares that the host leaves undone (the config-key census, [OQ-DP5](../design/declaration-parity.md#decision-ledger)), and the entries of an honored key it does nothing with (a `host_files` entry with a source, an inline loophole), an inert `packages:`, the autonomy posture | **one line per run**, naming the at-launch kinds, then the kinds, keys and entries that do not apply, `packages` when it is inert, and the posture in [the vocabulary](#the-report-vocabulary)'s words (`printNotchFacts`). A kind can be in both clauses, each for its own contributions | the full lines: each clause's kinds with the `yolo config-ref` pointer, and, for a kind in both, which packs' contributions landed in each; the keys and entries, `describe`'s own `packages` line, and where the posture folded. Never the reasoning; that is the manual's (P8) |
| **2 — Run facts** | Vary with the home but need no action: in-sync, skipped and unchanged surfaces, delivered files and wrappers, composed-from, inferred destinations, would-render surfaces, a reserved skills tree already reported, and a declared dependency that is **present** | counted in the verdict; a destination that changes is itemized, of every kind | every destination, and the per-entry lines |
| **3 — Losses and blockers** | Two members, one treatment. A **loss**: something of the user's is replaced, dropped, moved or archived. A **blocker**: something stands between this home and a completed apply — a missing declared dependency, a refusal, a pack that failed to render | always itemized, grouped by remedy, each group carrying its remedy once, and every group represented in the verdict line | the per-destination expansion of each group |
| **4 — Disclosures** (launch only) | Host access this launch has: pack read/exec claims, the cache alias, passthrough, the loopback verdict | always, unchanged, never grouped or compressed. **One exception**, ruled 2026-10-05 and built 2026-10-08: a build line is shown by its recipe's digest and `yolo pack status <key>` ([OQ-RO9](#OQ-RO9)) | nothing — there is no more to say |

**Only tiers 2 and 3 have constants.** `reportTier` declares `tierRun` and `tierLoss` and stops,
because tiers 1 and 4 have no per-destination representative: a notch fact is true of the *notch*
rather than of a destination, and a disclosure belongs to a *launch*.

**Why losses and blockers share a tier.** They differ in whose problem they are and agree on
everything the tier decides: both are always itemized, both carry a remedy stated once, and both
change what the verdict line says. A tier is a rendering decision, so two facts that want the same
rendering are one tier. Dependency state splits across tiers for the same reason — *present* needs
no action and is counted (tier 2); *missing* blocks the apply and is named (tier 3).

```mermaid
flowchart LR
    F["a fact, produced by a render<br/>(HostRenderResult, hostskills.Result, survey)"] --> T{tier}
    T -->|"1 notch"| A["named once per run<br/>rationale on demand"]
    T -->|"2 run"| B["counted in the verdict<br/>itemized on demand"]
    T -->|"3 loss / blocker"| C["itemized, grouped by remedy<br/>remedy once per group<br/>named in the verdict"]
    T -->|"4 disclosure"| D["printed, always, as is"]
```

The fatal refusals — an `agents` selector naming nobody, a doubly-owned surface, a name claimed
twice — are tier 3 in shape and already right: they itemize, they name the fix, and they exit 1
before anything renders.

**The loophole loader's own warnings are not the report's lines.** The tier-1 line reads loophole
discovery, for the doorways and the inline loopholes it names, and the loader says what it finds
wrong (a module that is missing or does not load, a manifest key this build does not know, a
supersession nothing matches) as `warning:` lines on stderr, each line once per process. It says
them that way in every verb that discovers loopholes: a jail launch, `yolo host --`, `yolo check`.
So `yolo host apply` prints them on stderr just above the tier-1 line whose loophole outcome they
explain, and `--format json` leaves them on stderr. Making them report lines would take a
per-call warning channel in the loader, which is not built; the warning's sink is shared by the
whole process, so swapping it for one apply would race with the observe pass `yolo host --` runs
on a goroutine of its own when `host_apply_on_launch` is on.

## The verdict block

Two parts, in this order: the **verdict line**, which states the result, and the **counts**, which
are the evidence for it. The ordering is P7 — a reader who stops after one line still has the
answer.

### The outcome, as a stable token

`hostApplyOutcome` reduces a run to one of seven tokens, and **the order of the cases is the ruling**.
It lives in one function rather than in the sentence builder so the token and the sentence cannot
disagree about the outcome they report.

| Token | The run found |
| :--- | :--- |
| `refused` | a configured pack could not be resolved (an incomplete pack set is never applied), or your config's providers or profiles cannot be composed for the host, which every surface reads: either way an `--assert` writes nothing. **Dry run only** — an `--assert` refuses before it reaches a verdict |
| `incomplete` | a pack failed to render, or a destination could not be written because it is a [broken link](#broken-links), so the counts are missing those surfaces; or a stage of the apply failed (destinations, overlays, skills, briefing, retire or wrappers), with no packs configured too. The verdict names a failed stage by the word its own lines above lead with, and those lines say what failed: the stage's name, except that a destinations failure is named by the kind its `<kind> refused` line names (`skills`, `briefing`) and an overlays failure by the contribution's kind (`config-overlay`, `config-list`, `autonomy`). The document's `failed_stages` keeps the stage's own token; or [yolo's floor](host-agent-environment.md#the-host-agent-floor) will not install a program over a record a newer yolo wrote ([HP-D8](host-agent-environment.md#HP-D8)), or an `--assert`'s floor install failed. The verdict names whose config is missing; the failure itself is stated once, with its fix, in its group. It also names each program the floor will not install, with the step that clears it, in a dry run and an `--assert` alike, and each an `--assert` could not install: an `--assert` writes the rest and exits 1 |
| `no_packs` | no packs are configured, and nothing failed. Distinct from `nothing_to_do`, and the difference is the next action: one is *your config names nothing*, the other *your home already matches what it names* |
| `blocked` | a declared dependency is missing. **Dry run only** — an `--assert` with one is refused by the gate before it reaches a verdict at all |
| `nothing_to_do` | this home already matches what the packs declare, and no output of a pack dropped from `packs` waits to be retired: a dry run lists none, or an `--assert` asked and was answered |
| `applied` | an `--assert` wrote what it planned |
| `would_complete` | a dry run that found work and no blocker |

The precedence is what makes it a result rather than a summary. A **blocker outranks
`would_complete`** because a blocker is what decides the outcome. A **render failure outranks a
blocker** because it has already cost the run a pack's worth of surfaces — every count is missing
them, so no verdict may claim a completed apply out of an incomplete traversal.

`nothing_to_do` carries two subtleties worth keeping. It requires no changes and no adoptions:
an adoption composes the file out of what it already holds, so the canonical one reproduces the
bytes and reports no change — while having copied the user's file into a slot there is one of,
forever. A run that walked through a one-way door is not a run with nothing to do.

It also requires, in a dry run, no **retire still waiting**: the paths and config keys a pack no
longer in `packs` left in the home, which the run lists as `would archive` and `would remove key`
and an `--assert` asks about before retiring. The dry run used to list them and end "Nothing to do
— this home is up to date." They are counted apart from the changed destinations, and that is
[the non-licence](#what-this-does-not-license) rather than a convenience: the survey grows fields
and `Changes()` keeps its meaning. The launch gate decides whether to apply from
`Changes()`, and a retire waits on a question the gate may not ask, so folding them in would turn
a launch with nothing to render into one that stops to report a decision
(`TestTheLaunchGateDoesNotCountARetireStillWaiting`). With no packs configured they join the
destinations the verdict says would be retired.

An `--assert` answered `n` at that question has nothing left to do, so it is `nothing_to_do` (or
`applied`, beside other work), but its sentence names what it kept in place of "this home is up
to date": *Nothing to apply — 2 paths from dropped packs are still in your home, not retired
(above).* With no packs configured it said "nothing left to retire" there, on the line after
`not retired — 2 path(s) … are still in your home`
(`TestAnAssertThatDeclinesTheRetireSaysWhatStays`). That keeps `nothing_to_do` one finding in
both postures, as the warning below requires: nothing waits on the run. A dry run's retire still
waits, because nothing has answered it, and an `--assert`'s `n` settles it.

> [!WARNING]
> **The tokens name the outcome, never the posture.** `nothing_to_do` is the same finding in a dry
> run and an `--assert`; only the sentence differs, because the sentence is what the posture
> changes. A consumer branches on these, so they change only when the set of distinguishable
> outcomes does.

### What the verdict does not cover

The early refusals — an `agents` selector naming nobody, a doubly-owned surface, a name claimed
twice, a declined loss confirmation — each already end in their own result sentence naming that
nothing was written. A second verdict there would be a second sentence about one outcome.

**Agent directory map findings** (`In your agent directories:`, emitted after the verdict block by
`reportHostApplyAgentDirectories` in `internal/cli/hostdirmap.go` and carried in `--format json` as
`AgentDirectoryFindings`) are also outside the verdict: they report dangling links, wrong types,
shadows, relocations and new unexplained entries (capped at 5 per root) as observations only and
never change the verdict token or exit code
([`agent-directory-map.md`](agent-directory-map.md#each-verb), [AM-D24](agent-directory-map.md#AM-D24)).

### The counts

Each count is chosen by P6 — the unit the reader cares about, not the loop count.

| Count | Unit | Source |
| :--- | :--- | :--- |
| config files that would change | files | the survey's `config` changes |
| surfaces adopted | surfaces | `HostRenderResult.Archived` |
| skills that would move into your local pack, composed skills, retired skills | skills, deduplicated by name | the skills results |
| briefing destinations, delivered files and wrapper directories that would change | destinations | the survey's `briefing`, `files` and `host_wrappers` changes |
| paths and config keys from dropped packs that would be archived or removed (dry run only) | paths, keys | the dropped-pack retire (`hostApplySurvey.DroppedRetires`), never one of the survey's changes |
| destinations already in sync | destinations | `hostApplySurvey.InSync`: every destination an `--assert` would leave as it is, one the render skipped or refused included, so the count does not claim each was compared |
| values of yours replaced | keys, with the file count | `HostRenderResult.Overwrites` |
| entries of yours dropped (an MCP server, an LSP server, a provider) | entry names, said as *N of your entries from M surfaces* | `HostRenderResult.EntryLosses` |
| declared dependencies present, missing, not probed, with no build for this host, and those [yolo's floor](host-agent-environment.md#the-host-agent-floor) will not install or could not, which are never counted present | binaries | `resolveHostDeps`, and the floor stage |
| surfaces that would lose comments of yours | surfaces | `HostRenderResult.Formatting` |
| first apply of a surface into this home | flag | `HostRenderResult.FirstApply` |

The kinds that apply at launch only, and the ones that do not apply at this notch, are not a count:
the tier-1 line names them once per run (P1).

**Only the dry run has a footer.** It states the posture — nothing was written — and names
`--verbose`, because the default view counts what it does not itemize and the reader has to be told
the word that produces it. An `--assert` has none: its header already says *applying into
&lt;home&gt;*, the verdict says what happened, and the line it used to end on ("Without --assert it
is a dry run") explained the flag the reader had just typed.

- 💬 <a id="OQ-RO10"></a>**[`OQ-RO10`](#OQ-RO10) — should a successful `--assert` end by naming a next
  command?**

  You run `yolo host apply --assert`, it applies your packs to your home and ends on its verdict and
  counts. Nothing tells you what to run next, which the
  [happy path principle](happy-path-principle.md#the-rules)'s rule 2 calls a dead end. This section
  says an `--assert` has no footer, so adding one needs a ruling.

  - **A.** A one-line footer after a completed apply names the next command: launching an agent at
    the host, such as `yolo host -- <agent>` for the agent the packs set up.
  - **B.** No footer: the verdict is the end of an acting verb, and rule 2 gets this as a recorded
    exception.

  <!-- vantage: question id=OQ-RO10 leaning="A, one line and only after a completed apply, since the reader's likely next step is to start the agent they just configured; a run that did not complete already names its remedy." -->

  _Leaning:_ A, one line and only after a completed apply, since the reader's likely next step is to start the agent they just configured; a run that did not complete already names its remedy.

  **Answer:**
  > _(empty — fill in when decided)_

## The remedy contract

Every tier-3 group states **what** is lost or blocked, **whose** it is, **where**, and **the remedy
in a form that can be pasted**, naming the scope the remedy covers. Grouping is by *remedy key* —
the config key, the local-pack path, the missing binary, or "none" — never by text similarity.

| Loss class | Group by | Remedy | Scope word |
| :--- | :--- | :--- | :--- |
| table entry dropped (an MCP server, an LSP server in Copilot's config, or a provider in pi's catalog) | the user config, one group across agents; its items are the entry names | declare it there under `mcp_servers`, `lsp_servers` or `providers`, which reaches every agent's host files as it reaches a jail's ([HC-D20](host-agent-environment.md#HC-D20)); or, for one agent's file alone, a `config-overlay` in the local pack's `pack.json` under the table key its loss line names | *every agent*, or *per surface* |
| declared MCP server dropped because an agent's `requires_env` gate left it out (its loss line reads `dropped — in your config, required env not set: <VAR>`) | `env_sources`, one group across agents; its items are the server names | set the variable in a dotenv file listed under `env_sources` in the user config, or, for a variable a provider claims, select for that agent a profile resolving to that provider with the `profile` key ([the credential gate](providers.md#the-credential-gate)); declaring the server again keeps nothing | *this agent* |
| skill adopted (moved, unioned, archived) | the skill name, across dirs | remove it from the agent dir before applying, to opt one out; otherwise the move is the remedy | *all N dirs* |
| your value replaced by the owning pack's managed key | the winner | **none exists** at this notch — that layer outranks every declaration — so the group states it and stops, with no `⚠` | — |
| your value replaced by a pack's `config-overlay` | the winner, one group per pack | remove the key from that pack's `config-overlay` for the surface, naming its `pack.json`; a shipped pack's overlay is not the user's to edit, so its group says to drop the pack instead | *this pack's overlay* |
| comment dropped above a changed key | the surface | none possible; stated as a fact under the surface | — |
| first apply would replace a value yolo never asserted | the home | the `[y/N]` prompt on `--assert` (`confirmHostLosses`); in a dry run, the flag in the verdict | — |
| **blocker:** a declared dependency is missing | the binary, across packs | the remedy `depcheck` resolves for the detected manager, plus the package-manager alternative when the primary is the tool's own installer | *this host* |
| **blocker:** the apply refuses | as today — these already meet P2 | — | — |
| **blocker:** a pack failed to render | the pack | the error, stated once in the group rather than on stderr between report lines, and *fix what it names, then `yolo host apply --assert`* | *this pack* |
| **blocker:** a destination is a [broken link](#broken-links) | the link | `rm <link>`, or recreate the target's directory, then `yolo host apply --assert` | *this destination* |

### Broken links

A **broken link** *(coined here)* is a symlink on a destination's path — the destination itself or
a directory above it — whose chain ends in a directory that does not exist. A dotfiles manager
leaves one when the directory it linked into is moved or deleted. The render refuses that
destination by name (`entrypoint.FindBrokenLink`), leaves the link as it is, creates nothing at its
target, and renders the rest of the pack. The report states it once, in its group, and never also
as the surface's own line; an `--assert` that met one exits 1, and a dry run exits 0. A link whose
target is missing but whose target's *directory* exists is not broken: it is written through, as a
dotfiles checkout that has not created the file yet expects. Measured on the maintainer's host
2026-09-28, where a link into a deleted `~/.dotfiles/pi` used to fail the whole pi pack.

A link **cycle** is the other shape. The jail repairs one only when the walk proves a repeated symlink,
all of its chain stays within the jail home, and the exact entry can be quarantined and revalidated
under that home without crossing a linked parent. The warning says the verified loop was removed
and the render is starting; it does not claim the surface write succeeded. A finite chain is not a
cycle, even at the walk limit. An outside-home loop or a chain whose status cannot be proved is left
untouched and refused with a next step. Measured 2026-10-29, where agy's declared `mcp_config.json`
and its `~/.gemini/config` target self-looped and the resulting `ELOOP` refused a whole jail launch
on that one boot step. At the host notch a cycle is still a destination that cannot be written, so
it is refused there like any other unwritable destination.

## Detail on demand

**The compressed view is the default** and **`--verbose` carries the detail.** The operator is the
common reader and the one who stops reading; the auditor is the one who asks for more, and the
footer tells them how.

The `--verbose` view is the exhaustive report reorganized under the same headings: every tier-1
line expanded to name which pack declared each kind, every tier-2 destination itemized, every
tier-3 group expanded to its per-destination lines. Every *fact* the default states survives. The
one thing that does not move behind the flag is the kind-refusal rationale, which leaves the report
altogether — **`--verbose` is a longer report, never a more explanatory one.**

`reportVerbose` reads the **environment**, so a typed `--verbose` and one inherited through
`YOLO_VERBOSE` both reach the report; `explicitVerbose` is deliberately not the gate. A long report
a user asked for in their own shell profile is not the table-at-every-quit that
[`perf-logging.md`](perf-logging.md)'s D12 guards against.

## The report vocabulary

P8 takes the report's explanations away, so the words carry what the paragraphs did. The
**report vocabulary** *(coined here)* is closed: one fixed term per outcome, used at every notch, in
both postures, in the verdict line and in the lines above it. The reader learns this table once
instead of re-reading a paragraph per contribution.

| Term | States | Never used for |
| :--- | :--- | :--- |
| **would change** / **changed** | the destination's content differs from what a render produces; an `--assert` writes it | a destination nothing compared |
| **unchanged** | compared, and equal | a destination that was skipped or refused |
| **skipped** | yolo did not touch it, and it stays the user's | something yolo declined for its own reasons |
| **at launch only** *(coined here)* | at the host notch, `yolo host -- <program>` delivers this declaration to the program it starts, and `yolo host apply` writes no file for it: an env var, a blocker, an adapter's address, a service's host half, a credential loophole's doorway. Decided per contribution with the launch's own admission and doorway checks (an adapter's by the service that answers its address, when its pack declares one), read as if every selected loophole were switched on, so it states what an enabled declaration gets at `yolo host --`. A launch can still hold back one the user switched off, or one its agent's selection does not ask for | a declaration no host verb delivers, which is *does not apply* |
| **does not apply** | this declaration has no meaning at this notch: no verb there, `yolo host apply` or `yolo host --`, does anything with it | anything that stops the apply, and anything `yolo host --` delivers |
| **refused** | the apply stopped; nothing was rendered | a notch fact |
| **replaces** | a value of the user's is overwritten by a managed key or a pack's `config-overlay`, measured against the file the write produces | a key yolo already owned, or one the write leaves as the file has it |
| **kept** | under `host_management: own`, the user's captured edit outranks a pack's `config-overlay`, so the pack's value is not in effect. Not a loss: stated on its own line with how to take the pack's value (set it in the file and apply again) or drop every captured edit (`yolo config reset <surface> --setup host-self`) | a replaced value |
| **drops** | an entry of the user's is removed | a replaced value |
| **moves** | a file of the user's becomes yolo-managed in the local pack | a copy — the original does not stay |
| **archives** | content is retired into this run's archive generation | a delete; nothing is deleted |
| **missing** | a declared dependency is not on this host | one yolo could not probe, which is *not probed* |
| **dry run** | the posture that writes nothing | the `--assert` posture, which is *applying* |

Three rows resolve collisions and are worth stating outright:

- **`refused` belongs to the apply, not to a kind.** A kind the notch has no meaning for reads
  *does not apply*, which leaves the word `refused` free for the thing that actually stops an
  apply.
- **A kind can be *at launch only* and *does not apply* in one run.** The unit is the
  contribution, not the kind: aws-auth's loophole opens a doorway at `yolo host --` while
  host-processes' has no client off-container, a plain pack env var is
  delivered while audio's pointer at a socket only a jail binds is withheld, and an adapter is
  delivered unless its address is answered by its own pack's service and that service has no host
  half the launch admits. Until 2026-10-04 the
  report named env, adapter, blocked-tool, service and loophole as not applying at the host
  while `yolo host -- env` printed the pack env.
- **The user-facing word for the observing posture is *dry run*.** `observe` stays the posture's
  name in the code, because that is what it is called at the call site; the report says *dry run*,
  because that is the question the reader is asking. One word reaches the user, not two.

### Where the rationale goes

The kind-refusal reasons live in the manual — `yolo config-ref` and `yolo pack --help` — and
**no terminal view prints them, at any verbosity**. `render.HostFields().Refuse` keeps the strings:
it is still what the code decides by, and it is what the drift gate compares the manual against.

> [!WARNING]
> **Moving prose out of a mechanism and into a hand-written doc is how this codebase loses
> documentation, and the only reason it is safe here is the gate.** Retyped text drifts from the
> thing it describes, so the move carries a requirement rather than a hope:
> `TestEveryHostNotchInapplicableKindHasItsReasonDocumented` asserts that every kind that can land
> under *does not apply* has its reason documented, and `TestEveryHostAtLaunchKindHasItsRowDocumented`
> that every *at launch only* kind has its row, with `TestHostNotchDocGateIsNotVacuous` and
> `TestHostAtLaunchDocGateIsNotVacuous` as their controls. `TestNoHostNotchListCarriesARowItsKindCannotReach`
> is the converse: a row left behind for a kind that moved, which the presence gates cannot see. A
> reason that lands in prose no test reads is exactly the predicted failure. Do not move a reason
> into the manual without extending the gates.

## The launch stream

A launch keeps its stream shape — a process narrated in time — and adopts the tier vocabulary
without the report layout. **Share the vocabulary, not the layout:** the launch does not get a
verdict block, and the report does not get a progress stream.

**For container launches, lines the launcher presents in the table below are written to stderr.**
The container launcher's stdout carries the jailed command's output (`yolo run -- cmd | jq`) and the
few outputs that are a verb's payload, which the doc comment on `attachLaunchLog`
([`launchlog.go`](../../internal/cli/run/launchlog.go)) lists. The launcher's stdout and stderr
presentation streams are teed to `.yolo/logs/launch.log`; ordinary container command/session stdout and
stderr use the process's real streams and are outside that tee. Automatic-capture's named
installer-session stdout/stderr are separately routed through that tee by its caller; that narrower
routing does not include ordinary session output.

> [!NOTE]
> This complete stderr-routing contract does not cover native `macos-user` orchestration, whose
> output and color routing are separate. Automatic-capture's named session stdout/stderr tee is
> narrower: it does not establish routing for all native launch output or guarantee that macOS
> command stdout is otherwise payload-only.

| Line | Tier | Treatment |
| :--- | :--- | :--- |
| version banner, `Flake source:`, `Jail binaries:`, `Jail:` | provenance (a decision) | unchanged. Each answers a different question |
| nix build, image delivery, provisioning, `⚡ Executing:` | progress | unchanged; a stream needs its progress — see [Progress lines](#progress-lines) |
| pack read/exec disclosures, the argv rewrite, cache alias, loopback verdict, passthrough | **disclosure** | unchanged, and un-gate-able by construction (P4); a fork's or built extension's build line is shown by its digest ([OQ-RO9](#OQ-RO9), built 2026-10-08) |
| the config-change diff and prompt | disclosure (approval) | unchanged — [`config-safety.md`](config-safety.md)'s |
| the boot catalog | notch fact with state | **one line**, naming how many installed programs no selected pack declares; the list lands in `boot.log` through the same tee (`CatalogInstalledOrphans`, `catalogSummary`) |
| captured-in-jail-edit notices | run fact **with a remedy** | unchanged — each already meets P2, and five surfaces are five facts |
| the reachability witness, the cgroup line, credential symlinks | run facts / disclosures | unchanged |
| warnings and refusals | tier 3 | unchanged |

> [!WARNING]
> **A launch has no quiet mode, and no flag may be added that could acquire one.** The compression
> above is the whole density control. A flag that could hide a disclosure is refused by P4 — the
> pack read/exec banners are the entire trust boundary, so hiding one deletes what
> [`OQ-TP9`](trust-paths.md#OQ-TP9) kept when it deleted the approval gate — and
> a flag that could hide only progress would save four
> lines. `TestTheLaunchHasNoQuietFlag` is P4 as a gate: it fails if such a flag appears on
> `runFlags`, the list an author would reach for. `YOLO_NO_BANNER` is the one hatch and it is
> narrow on purpose (the version line, nothing else).

<a id="oq-ro9-background"></a>**A fork's build line is a disclosure, printed whole on every
launch.** A fork's footprint claim, and a patched extension's, names its build line verbatim
(`forkClaimDetail` and `patchedTreeClaimDetail` in `internal/packload`), and the claim prints in
the launch's *Pack environment this launch* block, so tier 4's "unchanged" keeps it at full length.
The maintainer's patched pi fork has a build line of about 600 characters of inline JavaScript,
which his first patched launch printed there in full on 2026-10-05. Every act that builds now
names the build line whole, under the seal it runs in, before the sealed jail runs it, which is
when the line matters: a jail launch on the build's start line, `yolo capture` and `yolo host` on
the line under the build's own (`cli/buildreport.go`,
[PF-D79](patched-forks.md#PF-D79)). So [OQ-RO9](#OQ-RO9) asked whether the block may stop
repeating it. **Truncation is no answer**: a payload can sit at character 590. Ruled 2026-10-05:
the block shows the digest, as the answer below records.

- ✅ <a id="OQ-RO9"></a>**[`OQ-RO9`](#OQ-RO9) — once a build's start line prints its build line,
  may the launch's disclosure block name that line instead of printing it again?**

  Decides whether tier 4's "unchanged" admits a reference ([background](#oq-ro9-background)).

  - **(a) Unchanged.** *You pay:* about 600 characters a launch for the maintainer's fork, twice
    on a launch that builds.
  - **(b) "Built by the build line above"** on a launch that built; others print it whole.
    *You pay:* the common launch, which builds nothing, is unchanged.
  - **(c) The recipe's digest** on every launch, naming `yolo pack status <key>`, which prints the
    line (it does not today). *You pay:* tier 4 gains an exception; a changed line shows as a new
    digest, and whole at its build.

  _Leaning:_ (c) — the digest moves when any character of the line does, a new or changed build
  line is a new recipe that is built before anything runs it and whose start line prints it whole,
  and (b) leaves the launch that builds nothing, the common one, as it is. ⚠ The digest must cover
  the whole line, never a prefix, and (c) holds only if every act that builds (a launch,
  `yolo capture`, `yolo host`) prints the full line first.

  **Answer:**
  > **Ruled in review 2026-10-05, as leaned (c)** (the maintainer's answer: *"207 C"*). Every
  > launch's disclosure of a build line shows the recipe's short digest and
  > `yolo pack status <key>` (for the maintainer's fork, `yolo pack status pi-fork/pi`), which
  > prints the full line. Every act that builds, a launch, `yolo capture` and `yolo host`, prints
  > the full build line before it runs. Truncation is never used: the digest is taken over the
  > whole line, never over a prefix of it. It is the one exception to tier 4's *"always,
  > unchanged"*, and it holds because a changed line is always built before anything runs it, and
  > that build's start line shows it in full, so new text is always seen whole once, and on demand
  > after that.

  **Built 2026-10-08.** The build's start line prints the line whole (`cli/buildreport.go`,
  `buildRuns`); `yolo pack status <pack>/<name>` prints it with its digest
  (`cli/packstatuskey.go`); and the launch's disclosure block renders each fork's and built tree's
  claim through `packload.Claim.LaunchDisclosureSentence`, which replaces the claim's quoted line
  with ``built by recipe <digest> (`yolo pack status <key>` prints its build line)``.
  `yolo pack footprint` keeps the line whole, since the claim's Detail is unchanged. Two
  implementation choices, reversible: the digest is the first 12 hex characters of the line's
  SHA-256 (`packload.BuildLineDigest`), and a built npm tree's digest is of its recipe, the install
  line with the version left out, so one digest serves every version, as the build's recipe does.
  A sentence that does not quote the line exactly is printed whole rather than rewritten.

### Progress lines

A **progress line** *(coined here)* is how a launch step that can run for more than a couple of
seconds says it is still running: the image build and copy, the copier build, the archive load
on the macOS backends, the lock waits, the pack fetch, the host-service start, the in-jail
readiness and reachability waits, the macos-user native build, and a launch's fork and patched
builds and their upstream checks. One renderer,
`internal/progress`, draws all of them, and the rules are its:

- **A step that ends within two seconds prints nothing**, so a warm launch prints what it
  printed before progress lines existed.
- **On a terminal the line redraws in place** with the step's detail and elapsed time
  (`Copying the image into podman… layer 37 of 92 (1.2 of 3.2 GB) (8s)`). The launch.log tee
  keeps those redraws on the terminal (`teeLog.WriteTransient`), so the log holds only
  each shown step's start and result lines.
- **Anywhere else it is lines**: a start line, a heartbeat every 15 seconds, a result line,
  and never a carriage return. The in-jail boot always takes this form, because its stderr
  is also `boot.log`.
- **A shown step always closes with its result** (`…: done — 92 layer(s), 3.2 GB (12.8s)`, or
  `failed`).

A progress line is not a density control and hides nothing, so P4 and [`OQ-RO3`](#why-its-this-way) are untouched.

**A launch's builds are one progress line, their jails' output in the file**
([PF-D79](patched-forks.md#PF-D79), [PF-D80](patched-forks.md#PF-D80)). A
launch's fork or patched build runs a whole nested launch, whose provenance, provisioning and build
output used to land among the launch's own lines. Now the builds run at once under one progress
line, and the terminal shows each build's start line at once, which carries its disclosures (the
seal, and the build line whole, before it runs), and its result, the move line, among its key's
lines in declaration order; the nested launch's warnings and refusals are repeated under it, a
failed build's as well as an admitted one's; and
every line of a build jail goes to `launch.log` (the stream's log half alone, `run.LaunchLogOnly`)
and to the build's own `<workspace>/.yolo/logs/build-<slug>.log`, whose last lines a failed build
prints.

**The launcher persists its presentation streams.** The launcher's own stdout and stderr, through its
launch writers, are appended to `<workspace>/.yolo/logs/launch.log` (`launchLog`, `LaunchLogName`),
beside the entrypoint's `boot.log`, so both halves of one launch sit in one directory. This is not a
transcript of ordinary command or session output: container-session processes use the process's real
stdout and stderr, outside this tee. The installer/session stream for automatic capture is separate
and reaches this log only when that caller explicitly routes it through the log writer; that is not
ordinary session capture. "Too much on the terminal" is answered by reading the file rather than by
hiding the line. The caveat is [`perf-logging.md`](perf-logging.md)'s D2, inherited whole: the
directory is inside the live workspace bind, so a jail can write the host's record. Nothing reads it
back to make a decision.

**So does the host notch's launch, in a machine-wide file.** Since 2026-10-04 every
`yolo host -- <cmd>` past its argument check appends one block to
`~/.local/share/yolo-jail/logs/host-launch.log` (`run.HostLaunchLog`): a header naming the yolo
version, the directory's short code and the program's base name, every line yolo itself printed
to stderr, ANSI-stripped, and a trailer, `=== handed over (pid <n>): exec ===` or
`=== launch done (pid <n>), rc=<n> ===`. It keeps the newest 50 blocks, trimmed at open under a
sibling `.lock`. It is not `<cwd>/.yolo/logs/launch.log`, because a host launch has no workspace and a
`.yolo` minted in the home breaks the workspace walk. The command's own output never passes
through it: the exec replaces yolo, and an agent yolo stays the parent of (a launch-owned service,
a managed Codex login) is handed the caller's own stderr, so it keeps its terminal. Like the
jail's log it is never fatal and never prints. The same launch also leaves its line in the
machine-wide `launches.log`, with `runtime=host`
([`OQ-PR3`](podman-readiness.md#OQ-PR3)).

The file keeps nothing typed after the program, and never the directory it was typed in, by
[`OQ-PR3`](podman-readiness.md#OQ-PR3)'s rule for a machine-wide record: an argument can be a secret or a prompt, the directory
names a project, and the logs directory is one a jail may mount. The terminal still gets every
line whole. In the log, a disclosure that yolo changed the command names each command by its
program and argument count (`you asked for: codex <2 arguments>`), a program typed as a path is
named by its base name, and the directory itself, or a path under it, is written
`<cwd>`; a directory that is the root, the home or above the home is left as it is. These
choices and the launch id below are
[`PR-D26`](podman-readiness.md#PR-D26), reversible; the plain
`yolo: timings recorded in` line a host command prints is [`perf-logging.md`](perf-logging.md#why-its-this-way)'s
D20.

Launches interleave in the file, so every line names its launch. The header carries the
process id (`=== yolo host launch <time> (pid <n>) ===`), every line of the block starts with it,
and so does each trailer. Host wrappers make concurrent launches ordinary, and a launch yolo stays
resident under writes its last lines and its trailer when the agent exits, often below later
launches' blocks: read a trailer by its pid, never by where it sits. A resident launch whose header
a later launch's trim removed leaves its late lines and its trailer with no header above them.

<a id="archaeology-records"></a>**Both logs also carry records no line on the terminal states.**
An **archaeology record** *(coined here)* is a line the launcher writes to its log file alone
(`teeLog.WriteLog`, so the terminal is unchanged): a fact that decided what the launch did, kept
so the launch can be explained afterwards from the file. They exist because, on 2026-10-11, four
launches of one workspace whose config said `"profile": {"*": "bedrock", "claude": null}` put
claude on Bedrock once and on its subscription three times, and the log could not say why: the
one that differed had been started with `-p bedrock`. A jail launch's block holds these, in this
order (`launchcontext.go`):

```text
  invocation: yolo -p bedrock -- claude --resume
  jail: yolo-002-43017c6e  runtime=podman  notch=jail
  profile: claude=bedrock (-p bedrock), pi=bedrock (-p bedrock)
  config files: ~/.config/yolo-jail/config.toml (regular file, modified 2026-10-11T12:30:01-0400, sha256 378115d2c078) CHANGED, was (symlink to ../../dotfiles/yolo/config.toml, modified 2026-10-11T12:16:40-0400, sha256 378115d2c078); <workspace>/yolo-jail.jsonc (absent)
  config: effective config changed since the previous launch (2026-10-11T12:16:02-0400):
    --- previous launch (2026-10-11T12:16:02-0400)
    +++ this launch
    @@ -1,4 +1,5 @@
     {
    +  "perf_logging": false,
  packs: changed since the previous launch: + gh (embedded 1a2b3c4d5e6f), ~ claude (embedded 3477e129590b → embedded 9f8e7d6c5b4a)
  captured edits: claude/settings (~/.claude/settings.json), re-applied on every boot: ultracode=true, permissions.ask (list); `yolo config reset claude/settings` discards them
  decision: fresh launch of yolo-002-43017c6e (no running jail to attach to)
```

- **`invocation:`**, in the header: yolo's argv as typed, its own tokens whole and the command
  after them with a value redacted where its NAME says it may be a credential (`API_KEY=…`,
  `--token …`; the name-only rule of `internal/sensitivename`). A launch yolo starts itself, a
  capture or a build jail, says it was typed by nobody.
- **`decision:`** — `attach to the running jail <name>` (with `started by another launch
  meanwhile` when the post-lock re-check found it), `fresh launch of <name>`, or for macos-user
  whether the session joined the workspace's keeper.
- **`profile:`** — every CLI the selected packs install, its active set, and its source, read off
  the profile fold itself (`config.ProfileFold.Origins`): `config profile.<cli>`,
  `config profile."*"` (or `config profile` for the key's string form), the `-p` spelling, or
  `nothing selects one`. The same config launched without the flag records
  `claude=none (config profile.claude), pi=bedrock (config profile."*")`.
- **`config:`** and **`packs:`** — a unified diff of the effective config in `yolo config dump`'s
  canonical form against the previous launch's, a key's value redacted where its name says it may
  be a credential and the diff cut at 200 lines; the packs added, removed or changed by origin and
  content digest; and each config file's kind, modification time and digest. The user config watched is the file the loader reads (`config.toml`, else a legacy name), and a symlink is recorded with its link text (read, never followed for meaning), so a link that became a regular file reads CHANGED even when its bytes are the same. The first launch says `no
  previous launch recorded`. The comparison's inputs are `<workspace>/.yolo/last-launch-config.json`
  (the snapshot, so `diff` against `yolo config dump` works by hand) and `last-launch.json`, which
  every launch that reaches the record rewrites, an attach included.
- **`captured edits:`** — per surface, each captured in-jail edit's key path, with a value shown
  only for a boolean (`ultracode=true`) or a deletion (`(removed)`), because neither can carry a
  credential and they are the edits that switch behavior; a string or number is named by its kind.
  List captures count their entries. Each line names its `yolo config reset` command.

A `yolo host --` block holds the same records but the decision, its `invocation:` keeping the
program's base name and argument count only (PR-D26's rule above), and its captured edits read from
the host's capture store, which exists under `host_management: "own"` alone, with
`yolo config reset <agent/surface> --setup host-self`. Its comparison files are under
`~/.local/share/yolo-jail/host-launches/<code>-last-launch*.json`, 0600, keyed by the directory's
short code: not in the logs directory, which a jail may mount, because the snapshot is the whole
config unredacted. Neither pair is read back to decide anything; a jail can rewrite the workspace's,
which can only make a later diff wrong, as it can already write `launch.log` itself.

## Machine consumers

[`self-documenting-cli.md`](self-documenting-cli.md)'s requirement 7 says anything that reports
state must emit machine-readable output on request, and its non-licence says an acting verb refuses
the flag rather than growing a second output mode. `yolo host apply` is an acting verb whose
**default posture is a state report**, so the boundary runs between *postures*, not *verbs*.

- **The dry run emits the document.** It is the survey: destinations with tier, action and path;
  losses and blockers with class, names and remedy key; the counts; the verdict's outcome as a
  stable token; the first-apply flag. It goes through the existing `parseOutputFormat` front end,
  both spellings. It names the kinds that do not apply (`inapplicable_kinds`) and the ones that
  apply at launch only (`at_launch_kinds`), and **does not carry their prose reasons** — rationale
  is not data.
- **`--assert --format json` refuses**, exit 2, stdout empty. *Nothing to report must still be a
  document*: zero packs emits a document with empty lists and the retire passes' results.

> [!WARNING]
> **The refusal has to stop a COMMAND, not a render.** Reached only from inside the render path it
> stopped the render and left every later stage running — `yolo host apply --assert --shell-init
> --format json` exited 2 with empty stdout and **still appended the PATH line to the user's shell
> rc**, silently, because the confirmation line went through a sink JSON mode discards. That is why
> `jsonRefusedForPosture` is decided from argv alone and checked at the top of both entry points.
> A refusal that edits a shell rc file is the write P3 forbids. The flag is removed since
> ([HE-D1](host-agent-environment.md#he-d1)); the rule stays, for whatever stage comes next.

### Exit codes

The dry run **exits 0 whatever it finds** — its output *is* the finding. `--assert` exits 0 only
when the apply completed, and non-zero names why. The asymmetry is the posture split, not an
inconsistency: a dry run that failed on its own findings would train scripts to ignore its exit
code, while an acting verb that returned 0 over an unready environment would be stating a result it
did not achieve (P7).

`config drift`'s 0/3/4 is the house precedent for a report verb encoding its finding, and it is
deliberately not copied: a dry run that has JSON does not need the exit code to carry the verdict.

**The code does not yet match that ruling** ([OQ-RO8](#OQ-RO8), filed 2026-10-02). **READ FROM CODE**:
`applyHostSurveyed` (`internal/cli/apply.go`) returns 1 from a dry run that meets a refusal or
an overlay problem; a [broken link](#broken-links) leaves it at 0. The launch gate reads a
non-zero observe pass as *cannot determine* (`hostapplygate.go`). The question has no leaning
yet: which scripts read the dry run's exit is the fact a leaning would need.

- 💬 <a id="OQ-RO8"></a>**[`OQ-RO8`](#OQ-RO8) — the dry run exits 1 on a refusal or a failed
  stage. Does the code move, or the ruling?**

  [OQ-RO5](#why-its-this-way) rules exit 0; the code differs ([Exit codes](#exit-codes)).

  - **(a) The code follows the ruling.** The dry run exits 0 every time, and the launch gate reads
    a failure from the survey. *You pay:* a script reading the 1 reads `--format json`'s
    `outcome` instead.
  - **(b) The ruling follows the code.** The dry run exits 1 when it meets a refusal or a failed
    stage, and 0 for every other finding. *You pay:* [OQ-RO5](#why-its-this-way)'s reason, that a
    dry run failing on its own findings trains scripts to ignore its exit.

  <!-- vantage: question id=OQ-RO8 -->

  No leaning yet; [Exit codes](#exit-codes) names the fact one needs.

  **Answer:**
  > _(empty — fill in when decided)_

## The dependency rule

`program` and `requires` share one probe at the host notch — below the jail notch both ask the host
the same question, so `isDepKind` folds them together. The posture decides the treatment:

| Posture | A declared dependency is missing |
| :--- | :--- |
| **dry run** | **Reported, never prompted.** A tier-3 blocker: itemized with its remedy, named in the verdict line, which says an `--assert` would not complete. Exit 0 — the dry run writes nothing, installs nothing, prompts for nothing |
| **`--assert`** | **Prompted, and a decline is fatal at the prompt.** yolo offers to run the install, showing the command; a NO stops the run there, not at the end. Exit 1, nothing written |

Six properties an implementer would otherwise decide by accident:

1. **The probe is a pre-flight**, run once over every configured pack before the first render. Run
   per pack *inside* the render loop, aborting mid-loop would leave the packs already visited
   written and the rest not. *"We cannot continue"* has to also mean *"nothing was written"*, and
   only a pre-flight delivers both.
2. **Fatal at the prompt, not at the end**, and the reason is forward-looking rather than tidy: a
   later stage of the apply may come to rely on the tool, so continuing past a decline is continuing
   into an environment already known to be incomplete.
3. **One prompt**, listing every missing dependency and the exact command each install would run,
   answered once. The blocker groups print **above** the prompt, whether the answer is yes, no or
   nobody's — that visibility is the protection against a piped `y`, since `promptYesNo` has no
   terminal gate by contract. A `via: installer` program's command downloads the script to a
   temporary file, checks it and only then runs it, never a pipe into `sh`
   ([`PS-D4`](../design/provisioner-sets.md#PS-D4)), and it runs with no terminal and no stdin,
   which the prompt says before it is answered
   ([`PS-D1`](../design/provisioner-sets.md#PS-D1)); a package manager's command keeps the
   terminal for `sudo`.
4. **Silence is NO**, so an unattended `--assert` refuses rather than installing.
5. **An install that runs and leaves the binary missing is a decline.** The re-probe is the
   command's *answer*, not its exit code: an installer that exits 0 and delivers nothing leaves the
   environment exactly as unready as one that failed loudly. One exit status does decide, ahead of
   the re-probe: an installer run with no terminal that an interrupt (Ctrl-C), a hangup or a
   terminate signal stopped (yolo forwards those to it) stops the run with that signal's status
   and nothing written, even when the installer had already put its binary in place
   ([`PS-D7`](../design/provisioner-sets.md#PS-D7)).
6. **Both shapes are fatal; only a `program` with a recipe gets the install offer.**
   `hostDepFinding.installable` splits them. Offering to install a need (a `program` with no `via`,
   the `requires` kind until [`OQ-PS11`](../design/provisioner-sets.md#OQ-PS11)) would contradict
   what a need means, so it refuses with the remedy named — and when any blocker is un-offerable the whole set is refused
   rather than prompting for the installable half, because the run cannot complete either way and a
   prompt there would spend the user's `y` on a host this run has already refused.

> [!WARNING]
> **There is no `--ignore-missing-deps`, and adding one is the mistake this section exists to
> prevent.** An escape hatch is for a user's broken configuration, not for a verdict the user
> dislikes. The way to say *"not on this machine"* is to drop the pack from `packs`; the way to see
> the config half regardless is the dry run, which prints everything and writes nothing.

> [!NOTE]
> **The probe does not go through the argv path that mangles forwarded commands.** `depcheck`
> probes with in-process `exec.LookPath`, not by forwarding a command through a launch, so the
> `sudo --login` concatenation found on `macos-user` cannot reach it. That matters because the same
> defect once made a probe run report five successes for commands that never ran, and a dependency
> fatal built on a probe that can silently report *present* would be worse than no fatal at all.
> The seam is a `var` for test overriding, which is the only way the answer changes.

> [!NOTE]
> **The probe resolves against the process PATH, which at the host notch is the caller's.** So the
> same `yolo host` gives a different verdict from a terminal and from a desktop launcher that never
> ran shell activation. That is by ruling
> ([HE-DIR1](host-agent-environment.md#he-dir1)): yolo cannot otherwise know where a
> user's tools are. [`host-agent-environment.md`'s launch PATH](host-agent-environment.md#one-resolver)
> keeps the probe on that PATH, adds a user-scope `host_path` list after it, routes the probe and
> the exec through one resolver, and has a miss name the PATH it searched and the fix. None of
> that is built.

## What this does not license

- **Not color or glyphs.** [`cli-color.md`](cli-color.md) owns the mechanism (how markup becomes
  ANSI, and when a stream gets it), and [`cli-visual-polish.md`](../plans/cli-visual-polish.md) owns
  the palette and the glyphs; the tier-to-style mapping is a consumer of that plan's semantic
  table, not a change to it.
- **Not the change predicate, the survey's gate semantics, or the launch gate's dispositions.**
  [`host-apply-staleness.md`](host-apply-staleness.md) owns them. The survey grows fields; it does
  not change what `Changes()` means, and the launch gate keeps reading the same struct — one
  collector, both consumers.
- **Not a remedy for managed-key overwrites**, which is
  [`config-ownership.md`](config-ownership.md)'s.
- **Not a change to what an apply writes, nor to the existing loss confirmation.** `--assert` has
  exactly one refusal the report added — a missing declared dependency whose install is declined.
- **Not a ruling on `yolo check-deps`' future.** The overlap between it and `apply` is recorded
  because it justifies the exit code; whether the two verbs should stay separate is open elsewhere.
- **Not a ruling on whether `program` and `requires` should both exist.** They share the host probe
  and make different claims; only the narrow question the dependency fatal needed is settled.
- **Not a `--quiet` for `yolo host apply`.** The default *is* the quiet view.
- **Not the jail notch's `apply` output**, which is a stub pointing at launch.

## Why it's this way

Rulings a maintainer would otherwise undo, keeping their original `OQ-RO` ids — cited from Go
comments and sibling docs, and this is where they resolve.

| ID | Ruling |
| :--- | :--- |
| `OQ-RO1` | **The compressed view is the default**, and the exhaustive report sits behind a flag. The operator is the common reader and the one who stops reading; a flag nobody knows to type changes nothing for them. |
| `OQ-RO2` | **`--verbose` carries the detail**, honoring both a typed flag and one inherited through `YOLO_VERBOSE`. This spends [`perf-logging.md`](perf-logging.md)'s D14 reservation: D1 created the flag so the next non-timing diagnostic would have a home. |
| `OQ-RO3` | **No quiet flag for the launch, ever**; the boot catalog compresses to one line with the list in `boot.log`; and **P4 is the written rule** so the next author does not re-decide it in a docstring. |
| `OQ-RO4` | **JSON for the dry run; refused with `--assert`** (exit 2, stdout empty). Extends [`self-documenting-cli.md`](self-documenting-cli.md)'s boundary from *verb* to *posture*, on the standard's own rationale: agents are the primary operators and an in-jail agent cannot read the host by hand. |
| `OQ-RO5` | **The dry run exits 0 — it is information.** `--assert` carries an accurate exit code: 0 only when the apply completed. Recorded with it: *observe* undersells what the posture is for — it is a **dry run**, and the report says so in those words. |
| `OQ-RO6` | **Offer to install, with a confirm — and a decline is fatal at the prompt**, not at the end of the run. The dry run reports and never prompts. Silence is NO. |
| `OQ-RO7` | **Both kinds are fatal; only `program` gets the install offer.** A missing `requires` is the more clear-cut blocker — `guardrails` removes `grep`/`find` in favour of binaries that must be present, and a block may never leave a jail with neither the tool nor its replacement — while offering to install one would contradict the kind's own definition. |
| `OQ-RO9` | **A build line is disclosed by its recipe's short digest and `yolo pack status <key>`, which prints it in full; every act that builds (a launch, `yolo capture`, `yolo host`) prints the full line before it runs; truncation is never used.** Ruled in review 2026-10-05, (c). Tier 4's one exception to *"always, unchanged"*, and it holds only because a changed line always builds before it runs and its start line shows it whole. Built 2026-10-08 |
| — | **Tier 3 has two members, not two tiers.** A tier is a rendering decision and a loss and a blocker want the same rendering, so `tierLoss` carries both. Splitting them would be severity creeping back in. |

> [!WARNING]
> **Do not add log levels to the printer.** A level is chosen by the emitter, per call — which is
> how the unreadable report was chosen in the first place. The classification has to attach to the
> *fact*, in the result structs, or the next emitter picks its own level and the stream reverts.

> [!WARNING]
> **Do not replace the report with a unified diff.** The launch gate already ruled *change list,
> not diff* for its surface, and a diff prints the user's existing values, which the privacy
> invariant forbids.

## Current values

Verified at `71e86789`. The prose above explains what each of these is for; this table is the only
place the values themselves are stated.

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Report tiers with a constant | `tierRun` = 2, `tierLoss` = 3 | `internal/cli` (`reportTier`) |
| Outcome tokens | `refused`, `incomplete`, `no_packs`, `blocked`, `nothing_to_do`, `applied`, `would_complete` | `internal/cli` (`hostapplyverdict.go`) |
| Dry-run exit code | 1 when it meets a refusal or a failed stage, 0 otherwise, a broken link included; re-read at `b830eabb6`. The ruling says 0 whatever it finds ([OQ-RO8](#OQ-RO8)) | `internal/cli` (`applyHostSurveyed`) |
| `--assert` refusal exit code | 1 | `internal/cli` (`gateHostDeps`) |
| Acting-posture JSON refusal | exit 2, stdout empty | `internal/cli` (`refuseJSONForActingApply`) |
| Launcher log | `launch.log`, under `<workspace>/.yolo/` | `internal/cli/run` (`LaunchLogName`) |
| Host-notch launcher log (`yolo host --`), newest 50 blocks | `host-launch.log`, under `~/.local/share/yolo-jail/logs/` | `internal/cli/run` (`HostLaunchLogName`, `perf.MaxRuns`) |
| Detail flag | `--verbose`, and `YOLO_VERBOSE` in the environment | `internal/cli` (`reportVerbose`) |
| Launch banner hatch | `YOLO_NO_BANNER` (the version line only) | `internal/cli/run` |
