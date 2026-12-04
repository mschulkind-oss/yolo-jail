---
title: "Plan: the GitHub work kinds, after repository binding"
date: 2026-11-12
status: accepted
stage: DECIDED
planning-actions: none
next: "Task 9: Git lines under a repository name (GW-D76, GW-D77's Git-key forms)"
depends-on:
  - github-write-scopes.md
tags: [plan, github, broker, grants, config]
summary: "Hand-off for the work kinds of github-write-scopes.md, after the repository-binding slice: Tasks 1 to 8 (the cell classifier, the cell tables in config, their resolution, the verbs, the per-cell timed grant, the hand-over request, the disclosure, and the repository-level grants of §7 with GW-D55's hard refusals) are built; Task 9, Git lines under a repository name, is the one left."
---

# Plan: the GitHub work kinds, after repository binding

**Design stamped at:** 02e01393c183acabd88c8f47d3fb9ca9076e731a

**Status:** 2026-12-04. Reconciled against `9cdbe03df` (originally written against `8dc1bab44`,
reconciled against `6cce13081`). Tasks 1 to 8 are built on `main`; Task 9, added in this
reconciliation for the design's one unbuilt piece, is not. Built here means the code and its tests
are in a commit. It does not mean a release, a host install, or any grant or config file changed.

**Design:** [`github-write-scopes.md`](github-write-scopes.md): the cells ([§1](github-write-scopes.md#1-the-cells)),
the ceiling and the ask ([§2](github-write-scopes.md#2-the-ceiling-and-the-ask)), the working set
([§3](github-write-scopes.md#3-the-working-set)), the resolution ([§4](github-write-scopes.md#4-how-one-call-resolves)),
the stops ([§5](github-write-scopes.md#5-every-stop-names-its-next-step)) and the repository-level grants
([§7](github-write-scopes.md#7-repository-level-grants-and-what-is-refused-outright)). Repository binding,
the first slice, is built and graduated into [Named repositories](../reference/config/project-config.md#named-repositories).

**Precedence.** The design wins on behavior. The tree wins on fact, for cosmetic drift only. This
file is advice and is the first thing to be wrong. **Stop and report, do not commit**, when: a red
test does not fail as the task predicts; a named file is dirty with someone else's work; a named
symbol is gone; the fix needs a file outside the task's fence; or a gate fails outside the task's
scope.

## What the seed got right and wrong

Kept: the classifier is `targetOf` in `internal/ghbroker/writetarget.go`; `prSubResource` and
`issueSubResource` stay the fence; `readIssue` gives PR-ness and `merged_at`; the four tests the
seed names still pin the old line. Dropped or corrected:

- **The seed's state-read note.** No second read is needed for Task 1: `issues/{n}` already says
  PR or issue. The `auto_merge` and `draft` read it mentions serves only the gate line's wording
  ([OQ-GW5](github-write-scopes.md#OQ-GW5) ruled an approval stays an approval), so no task reads
  `pulls/{n}`.
- **`yolo approve --add`** is removed (built 2026-11-06, [OQ-GW2](github-write-scopes.md#OQ-GW2)), so
  the seed's verb line about its output is void.
- **Pack call brokers already have cells.** `validateReadableCallBrokerRequests`,
  `validateReadableCallBrokerCeiling` and `readableCallBrokerCeilingAllows` in
  `internal/config/readableallow.go`, and `decideCall` in `internal/callbroker/decision.go`, hold
  the same `working_set`/`all` tables, `true`/`"ask"`/`false` values, cell-path ceiling tokens
  and a partial invariant. The seed did not know; it is the main reuse below.
- **Where the cells reach the broker** is decided here as [GW-D81](github-write-scopes.md#GW-D81):
  lowered into the scope file, beside the grants.

## Map

| Path | Task | Change |
| :--- | :--- | :--- |
| `internal/ghbroker/writetarget.go` | 1 (built) | `writeTarget.Verb`; `commandVerb`, `prAPIVerb`, `reviewVerdict`, `cellOf`; `--delete-branch` merge and `DELETE` are repository writes; approval's covering kinds |
| `internal/ghbroker/cells.go` | 1, 3 (built) | new: shipped working-set cells, `entryCovers`, the stop text; Task 3 replaces the shipped map with the resolved policy |
| `internal/ghbroker/evaluate.go`, `workingset.go` | 1, 3 (built) | the working-set search reads the cell; the audit carries it |
| `internal/ghbroker/approvalstore.go` | 1, 5 (built) | `RequestEntries` records a timed approval as its own kind; Task 5 per cell |
| `internal/brokerstore/workingresource.go` | 1, 5 (built) | `WorkingApprove`; `DispatchWorkingMatchContext` |
| `internal/brokeraudit/brokeraudit.go` | 1 (built) | `Event.Cell` |
| `internal/config/schema.go` | 2 (built) | rows for `requests.github.working_set.*`, `requests.github.all.*` (mixed: boolean or string) and the same under `repos.*.requests.github` |
| `internal/config/readableallow.go`, `brokercells.go` | 2 (built) | the GitHub cells' validation, invariant and ceiling tokens, lowered as GW-D81 says |
| `internal/brokerscope/grant.go` | 2 (built) | a `cell` grant: `Cell` (`working_set.merge_prs`) and `Value` (`true`, `ask`, `false`) |
| `packs/github/loopholes/github-broker/loophole.toml` | 2 (built) | the cells declared, so a ceiling token validates |
| `internal/ghbroker/cells.go`, `evaluate.go`, `workingset.go`, `menu.go` | 3 (built) | [§4](github-write-scopes.md#4-how-one-call-resolves)'s resolution from the live scope file, both tables; [§5](github-write-scopes.md#5-every-stop-names-its-next-step)'s stops |
| `internal/cli/request.go`, `internal/cli/allow.go`, `githubcells.go` | 4 (built) | `yolo request github <table>.<cell> [--ask] [--local]`; `yolo allow github [on_request] <path>` |
| `internal/brokerstore/workingresource.go`, `internal/ghbroker/approvalstore.go` | 5 (built) | GW-D10 for every cell: a timed entry names its cell |
| `internal/cli/request.go`, new `internal/cli/githubworkingset.go`, `internal/ghbroker` | 6 (built) | `yolo request github working-set <n>`, its broker request and approval line; `yolo github working-set [remove <n>]` |
| `internal/config/readableallow.go` (`ProduceReadableGateInput`), launch disclosure | 7 (built) | the gate line and the launch line per repository (GW-D13, [§5](github-write-scopes.md#5-every-stop-names-its-next-step)'s last rows) |
| `internal/ghbroker/runs.go`, `approverun.go`, `releases.go`, `labels.go`, `projects.go`, `api.go` | 8 (built) | `dispatch_refs`, `approve_fork_runs`, `releases`, `labels`, `projects`, and GW-D55's refusals |
| `internal/config/readablenamed.go` (`readableNamedRequests`) | 9 | accept Git's keys under `[repos.<name>.requests]` and lower them on the name's identity, in place of the "not built yet" refusals |
| `internal/config/scopedbrokernative.go` (`nativeReadLists`) | 9 | accept Git's `always`/`on_request` tokens beside `fetch` in a user `[repos.<name>.allow]` |
| `internal/cli/requestrepos.go` (`refuseReposAliasForm`), `internal/cli/allowrepos.go` | 9 | `yolo request repos.<name> <git key> [resource]` and `yolo allow repos.<name> always\|on_request <token>` write the line instead of refusing |
| `internal/gitbroker/policy.go` | 9 | a grant's `Repo` is already compared against the pushed repository; confirm a named grant covers that repository only |

## Reuse before you write

These sections serve Task 9; Tasks 1 to 8 are built, and their code is the reuse.

- **The named table's walk:** `readableNamedRequests` (`internal/config/readablenamed.go`) already
  reads every key under `[repos.<name>.requests]`, sends a broker's name to that broker's table, and
  for a Git word (`anyHostCapabilityOf`) or a source with `remote_host = "*"` returns the
  "not built yet" refusal. Task 9 replaces those two returns; it adds no second walk.
- **The scoped ceiling:** `ReadableScopedCeiling`, `scopedCeilingAdmits` and
  `scopedCeilingAdmitting` in the same file already meet a request with a user
  `[repos.<name>.allow.<source>]` table by concrete identity; Git's lines sit directly under
  `[repos.<name>.allow]` ([GW-D76](github-write-scopes.md#GW-D76)), which `nativeReadLists`
  (`internal/config/scopedbrokernative.go`) reads today for `fetch` alone.
- **Lowering on one identity:** the GitHub lines and cells under a name lower on that name's identity
  (`TestGitHubCellsNamedRepoLowersOnItsIdentityOnly`); Git's lines take the same path with Git's
  `kind_capabilities` (`create-branch = "new_branches"`, `branch = "push"`, `tag = "push_tags"`,
  `packs/git/loopholes/git-broker/loophole.toml`).
- **The verbs:** `requestReposNamed` (`internal/cli/requestrepos.go`) and `allowReposNamed`
  (`internal/cli/allowrepos.go`) write under a named table for a broker; the Git form drops the
  broker word, as [GW-D77](github-write-scopes.md#GW-D77) spells it.

## Traps

- **The git broker serves every host.** Its declaration is `remote_host = "*"`, and the scope it
  connects to is exact remote URL strings (`"form": "remote-url"`), not `<host>/<path>`. A named
  repository that is not a remote reaches Git only through
  [RC-D26](../reference/config/rulings.md#RC-D26)'s two github.com URLs. **Stop and report** if
  lowering a push on a named non-remote repository needs a URL form RC-D26 does not give.
- **RC-D26 still drops every unqualified Git line on a named repository.** Only a line under the
  name reaches it; `TestAReadableRequestedRepoJoinsGitsReadScopeAtTheGateAndNeverItsPushes` must stay
  green unchanged.
- **`origin` is different for Git.** `[repos.origin.requests]` Git lines are accepted and mean
  `origin` alone, while unqualified `[requests.git]` means every remote; only GitHub's lines under
  `origin` are refused as having one home ([GW-D77](github-write-scopes.md#GW-D77)).
- **No `.git` subtable and no `repos.all`:** a key under `requests` or `allow` is a Git word or a
  broker's name, and a pack whose broker would take a Git word is refused ([GW-D76](github-write-scopes.md#GW-D76)).

## Completed (built on HEAD)

- **Task 1 — the cell classifier and the working set's shipped defaults (`12eee4656`):** a cell is a verb ([§1](github-write-scopes.md#1-the-cells)'s table) plus `_prs` or `_issues` by the item's own state; `pr review` takes its verdict from its flag and `gh api` from a plain `event` field, unreadable otherwise (GW-D2, GW-D4); ready is an edit (GW-D3); all of `pr merge` is merge (GW-D5); no cell covers a delete (GW-D56). The working set's comment and edit cells ship `true`; `approve_prs` and `merge_prs` ship absent, so they ask (GW-D42). A covered write is audited with its cell (GW-D13). Pinned by `TestTargetOfNamesTheCellVerb`, `TestCellOfReadsPROrIssueFromTheItem`, `TestAWorkingSetPRRunsItsShippedCellsAndAsksForAnApproval`, `TestAWorkingSetIssueRunsItsIssueCells`, `TestAMergeThatDeletesItsBranchAsksEvenUnderATimedMerge`.
- **Task 2 — the cell tables in config (`5452eeb1e`):** schema rows for both tables at top level and under `repos.*.requests.github`, the cells declared in the github broker's manifest, GW-D58's invariant, GW-D44's ceiling tokens, GW-D40's refusals, GW-D7's merge, and GW-D81's `cell` grants (new `internal/config/brokercells.go`). Pinned by `TestGitHubCellsInvariantFiveFailingAndThreePassingPairs`, `TestGitHubCellsNamedRepoLowersOnItsIdentityOnly`, `TestGitHubCellsTrueAboveCeilingIsSkippedAndReported`, `TestCellGrantValidationAndRoundTrip`.
- **Task 3 — resolution by cell (`2559d8a86`):** the broker reads the live scope file, picks the table first with no fallback (GW-D57), and a `false` refuses without filing a request. Pinned by `TestAWorkingSetItemReadsOnlyTheWorkingSetTable`, `TestAFalseCellRefusesWithoutFilingARequest`, `TestACellReadsTheLiveScopeFile`.
- **Task 4 — the cell verbs (`c5e713889`):** `yolo request github <table>.<cell>`, `yolo allow github` cell tokens, and the `repos.<name>.github` forms. Pinned by `TestRequestGitHubCellWritesTheCellLine`, `TestAllowGitHubCellTokens`, `TestRequestReposAliasWritesACellLine`.
- **Task 5 — a timed answer per cell (`a5b25682c`):** cell-keyed timed kinds; `WorkingApprove` records stay readable. Pinned by `TestATimedAnswerCoversItsCellOnItsItemOnly`, `TestCellKindsAreTimedAndKeepOlderKindsReadable`.
- **Task 6 — the hand-over request (`16e5552b5`):** `yolo request github working-set <n>`, its approval line, `yolo github working-set [remove <n>]`, and eviction on close. Pinned by `TestHandoverFilesARequestFromOneRead`, `TestPlainApproveAddsTheItemAndItsWritesRunUnasked`, `TestGithubWorkingSetListsAndRemoves`, `TestAnItemLeavesTheWorkingSetOnClose`.
- **Task 7 — disclosure (`7fd0581b6`):** the launch line per repository and the gate lines. Pinned by `TestCellLaunchLinesOnePerRepositoryNamingWhatRunsAndAsks`, `TestALaunchDisclosesTheCellsThatRunAndAsk`, `TestProduceReadableGateInputRendersCellGateLines`.
- **Task 8 — repository-level grants and hard refusals (`49b970440`):** `dispatch_refs`, `approve_fork_runs`, `releases`, `labels`, `projects`, and GW-D55's refusals, every REST `DELETE` included ([OQ-GW16](github-write-scopes.md#OQ-GW16) Option A). Built as one commit rather than one per grant. Pinned by `TestDispatchRefsWidensRunsToMatchingBranchesOnly`, `TestApproveForkRunsCoversForkRunsOnly`, `TestReleasesGrantChecksExistingTagAndMode`, `TestLabelsGrantCoversCreateAndEditOnly`, `TestProjectsGrantEndToEnd`, `TestGWD55HardRefusals`.
- **Docs that followed:** `b8a522b0b` (the user guide's GitHub page), `2dc243429` (shipped cell defaults in `yolo config why`, `yolo github --help` and config-ref), `d2edf30cd` (stale merge and REST `DELETE` statements).

## Tasks

Tasks 1 to 8 are built (above). Only Task 9 follows.

### Task 9: Git lines under a repository name

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 120s ./internal/config ./internal/cli ./internal/gitbroker`
- **Criteria:**
  - **c1:** A workspace `[repos.<name>.requests]` accepts Git's keys (`push`, `push_tags`, `new_branches`) and lowers each to git-broker grants on that name's identity only; `[repos.origin.requests]` Git lines mean `origin` alone ([GW-D76](github-write-scopes.md#GW-D76), [GW-D77](github-write-scopes.md#GW-D77)). The "not built yet: a Git line under a name" refusals in `internal/config/readablenamed.go` are gone.
  - **c2:** A user `[repos.<name>.allow]` accepts Git's `always` and `on_request` tokens beside `fetch`, and meets a request by concrete identity as the GitHub scoped ceiling does; a Git line above the ceiling is skipped and reported, as a GitHub one is.
  - **c3:** `yolo request repos.<name> <git key> [resource] [--local]` and `yolo allow repos.<name> always|on_request <token>` write the line; the gate and launch disclosure show it under the git broker's scope with its key and file, as [§8](github-write-scopes.md#8-which-repository-a-line-is-for)'s example shows.
  - **c4:** Unit tests in `internal/config`, `internal/cli` and `internal/gitbroker` cover each criterion, and a push to a repository the named line does not name stays outside its grant.

- **Settled, do not re-open:** [GW-D76](github-write-scopes.md#GW-D76) (Git is the base: Git's lines sit directly under `requests`/`allow`, no `.git` subtable, `repos.all` refused); [GW-D77](github-write-scopes.md#GW-D77) (the verbs and refusals; `origin`'s Git lines accepted and meaning `origin` alone); [GW-D80](github-write-scopes.md#GW-D80)'s other bounds; [RC-D26](../reference/config/rulings.md#RC-D26) for unqualified lines.
- **Tests first:** the refusal tests pinning today's "not built yet" text become acceptance tests (rewrite, do not relax); one test that a `[repos.infra.requests] push = ["main"]` lowers a `branch` grant on `infra`'s identity and on no remote; one that `[repos.origin.requests] push` lowers on `origin` alone while `[requests.git] push` still lowers on every remote.
- **Fences:** no change to the GitHub cells or to `internal/ghbroker`.
- **Commit:** `feat(config): Git lines under a repository name`.

## Ships with

- **Docs that restate the line:** for Task 9, [Named repositories](../reference/config/project-config.md#named-repositories)
  (which today says Git lines under a name are refused), the git pack's briefing and the
  git-broker's `description` in `loophole.toml`, `userguide/guides/github.md` where it names
  `[repos.<name>]`, and the design's Built column for GW-D76 and GW-D77.
  [BB-D111](boundary-broker.md#BB-D111)'s prose is the superseded design's and stays.
- **Tests that will move:** none pins today's refusal text ("not built yet: a Git line under a
  name"), so Task 9 writes its acceptance tests fresh; RC-D26's tests stay unchanged.
- **Integration:** `integration/githubbroker_test.go` drives reads and the repository scope
  through a launch and no write through a cell; the broker tests drive `ServeContext`, the entry
  point a jail's `gh` reaches. A launch that creates a PR under a grant and comments on it is still
  unwritten; Task 9 adds the Git counterpart only if a named push needs a launch to prove.

## Don't

- Don't read a cell from the command's noun (`gh issue comment 32` on a PR is `comment_prs`).
- Don't make a lasting working-set entry carry a cell: membership is one population (GW-D39),
  and what it may do is the table's, read at each write.
- Don't add a second store read per entry: `readIssue` runs once per write (`facts.issueRead`).

## Blockers

None. Task 9 waits on no question; its one risk, a named non-remote repository's push URL, is a
stop-and-report trap above, not a blocker.
