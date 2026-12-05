# GitHub Without a Token in the Jail

The `github` pack lets an agent in a jail use `gh`, the GitHub command-line tool, with **your own
GitHub login on your machine**. The jail never holds a GitHub token. Instead, a small service on
your machine, the **github-broker**, runs each command for the jail and sends back what it printed.

Reads run once you grant them. A write runs without asking only where you have granted it ahead of
time: opening pull requests or issues, writing to the ones the agent opened (its **working set**),
starting a workflow you name, approving a held workflow run. Every other write, a merge always
included, **asks you first**: the broker files a request, the jail waits briefly, and nothing runs
until you answer `yolo approve <id>` on your machine
([Approving What the Agent Asks For](approvals.md)). Every call is recorded on your machine, and
`yolo audit` lists them.

## Turning it on

You need `gh` installed on your machine and logged in:

```bash
gh auth login          # on your machine, once
```

Then select the pack and grant read access, on your machine:

```bash
yolo pack add github
yolo allow github read
```

Your user config (`~/.config/yolo-jail/config.toml`) then holds:

```toml
packs = ["claude", "github"]

[allow.github]
always = ["read"]
```

Selecting the pack puts yolo's `gh` in front of the jail's own copy and starts the broker, in
every project, and on its own it **grants nothing**: without the read grant, every call is
refused, naming the grant to add. The read grant lets each project read its own repositories,
[below](#the-repositories-it-can-reach): never every repository your login can reach.

The grant never takes effect unseen. Each project's next config-change prompt, or
`yolo config apply` run on your machine in the project, shows it as a line of the
repository-scope block, marked as coming from your user config, beside the remotes it covers,
and asks you to approve it. A running jail's broker takes it at its next call, with no restart.
Without the read grant, the prompt asks nothing about the broker at all; withdrawing the grant
shows the remotes and the grant removed once, and after that the prompt is silent again.

### Turning it off

The broker has no on/off switch: `yolo loopholes enable github-broker` refuses, and `yolo check`
and the launch refuse a `github-broker` switch in your user config or in a project's config. To
stop the broker, run `yolo pack remove github`. An older yolo's per-project switch is ignored with
a warning; `yolo loopholes disable github-broker` removes it.

If you answer `N` at the repository prompt, the launch stops and says the same: take the pack out
of `packs`, or the next launch asks again.

## The repositories it can reach

The broker only works on **this project's own GitHub repositories**: the `github.com` remotes in
the project's `.git/config`, such as `origin` and `upstream`, and any repository the project's
config names in a `[repos.<name>]` table, [below](#adding-a-repository-the-project-has-no-remote-for),
and, with a `*` in its owner or repository segment, the repositories that pattern matches.
With no such entry it never reaches your other repositories, even though your login can.

Because an agent can edit `.git/config` and the project's config, yolo asks you to approve that
list. The first launch of a project with a GitHub remote shows it at the top of the usual
config-change prompt:

```text
⚠  Repository scope changed since last run:

github-broker repository scope, read from /home/you/code/app/.git/config:
  + you/app  remote "origin"  added
  (no scope was approved for this workspace before)

github-broker: 1 added, 0 removed, 0 source changed
Accept these repository scope changes? [y/N]
```

Answer `y` to approve it. After that, yolo asks again only when the list changes, or where a
repository comes from changes: a remote added, removed or renamed, or a repository added to the
config. A change made while a jail is running reaches it through `yolo config apply`, and only
once you approve it there.

Without a terminal, such as in a script, the launch stops and prints the same list. Approve it for
that launch with `--accept-config-changes`, or ahead of time on your machine with
`yolo check --accept-config-changes`.

### Adding a repository the project has no remote for

A project sometimes needs another repository, such as a library it depends on. Name it as its own
`[repos.<name>]` table, the name being yours to choose and the `repo` line the repository's host and
path. Run this in the project (add `--dry-run` to see the edit first):

```bash
yolo request repos lib github.com/you/lib
```

It writes this table to the project's `yolo-jail.toml`, runs `yolo check`, and names the host step,
`yolo config apply`:

```toml
[repos.lib]
repo = "github.com/you/lib"
```

For a repository the project should not commit, add `--local` to write the table in
`yolo-jail.local.toml` beside it instead. yolo does not git-ignore that file, so check your
`.gitignore` before keeping a private repository there.

The agent can ask for one too. When it asks for a repository outside the project's remotes and its
`[repos.<name>]` tables, the refusal names `yolo request repos <alias> github.com/<owner>/<repo>`
and asks you to approve it on your machine. Nothing changes until you do: `yolo config apply`, or the
next launch, shows the repository as a row of the repository-scope prompt, naming the file it came
from, and asks you to approve it. A running jail takes an approved repository at its next call,
with no restart.

After `y`, that project can reach the repository as it reaches its own remotes, and no other project
gets it. No entry allows a command across your whole account, such as a search with no `--repo`.
`yolo config-ref` has the details.

### What a named repository may do

A `[repos.<name>]` table adds the repository its `repo` line names, or, with no `repo` line, the
clone's remote of the same name. It reaches that repository and no other, under these rules:

- **Unqualified lines are for `origin`.** A `[requests.github]` line in the project's config
  applies to the clone's `origin` remote and to nothing else. Any other repository is reached
  through its own table.
- **Reading needs the broad read grant.** A named repository is read under the same broad grant as
  your own repositories, the one `yolo allow github always read` gives on your machine. A table
  cannot grant a read.
- **Writes are named in the table.** A write to a named repository needs a line under its own
  `[repos.<name>.requests.github]`, such as `runs = ["ci.yml"]`, and that line is only as wide as
  your ceiling. Your ceiling is `[repos.<name>.allow.github]` in your user config, which lists the
  write capabilities for the repository its `repo` line admits (`always` or `on_request`). The
  ceiling never adds a repository, and your `[allow.github]` still applies to it.
- **Git's pushes are named the same way.** A push to a named repository needs a Git line directly
  under `[repos.<name>.requests]`, such as `push = ["main"]`, written by
  `yolo request repos.<name> push main`; it reaches that repository and no other. Your ceiling for it
  is `always` or `on_request` under `[repos.<name>.allow]`, beside `fetch`, written by
  `yolo allow repos.<name> on_request push`.
- **A changed `repo` line is a new repository.** Pointing a name at another repository, or an
  `origin` that resolves elsewhere, makes the gate show the old and the new and ask again.
- **A table waits for your approval.** A new or changed table takes effect only once you approve it:
  at the next launch's prompt, or at `yolo config apply` on your machine. `yolo config migrate`
  writes the tables for an old list, and approves none of them.

### Every repository, or every repository of one owner

A `repo` line may put `*` in the owner or repository segment, and never in the host. A `*` is a
whole segment: `github.com/you/*` is every repository under one owner, and `github.com/*/lib` is
that repository name under any owner. A partial glob, such as `github.com/you*/*`, is refused.

```toml
# yolo-jail.toml, or yolo-jail.local.toml
[repos.mine]
repo = "github.com/you/*"
```

Such a pattern is approved at the same gate as any other entry, and the gate says in plain words
what it admits. A wildcard widens which repositories the agent can reach, and nothing else. Writes
still need a grant or your approval, as everywhere. It also does not allow a command that acts
across your whole account rather than on a repository, such as `gh search code` with no `--repo`,
`gh repo list` or `gh status`: those are refused whatever the scope holds.

The wildcard is a workspace entry like any other: the project's own config file, or the local one
beside it, honored only from files inside the workspace, and taking effect once you approve it.

The old way, a `brokered.github.workspaces` entry in your user config keyed by the project's
folder, is retired. A user config that still has one stops every launch, and the message names
the entry to put in each project's local config instead.

## What an agent can run

| The agent runs | What happens |
|---|---|
| `gh pr view 32`, `gh issue list`, `gh run view --log`, `gh workflow list`, `gh repo view`, `gh release list`, `gh api repos/OWNER/REPO/...` and other reads | It runs with your login, and the output comes back as if it ran in the jail |
| `gh pr create` or `gh issue create` under a `create_pr` or `create_issue` grant, and `gh pr comment 32`, `gh pr edit 32`, `gh pr review 32 --comment`, `gh issue close 32` and other comments and edits on a PR or issue in the project's working set | It runs without asking. What the agent creates joins the working set, and an item leaves it when it is merged or closed. An approval (`gh pr review 32 --approve`) or a merge still asks. See [the working set](#the-working-set) |
| `gh workflow run nightly.yml` on the repository's default branch, `gh run rerun <id>` of a run of that workflow on the default branch, and `gh run cancel <id>`, under a `runs` grant naming that workflow | It runs without asking. See [running a workflow](#running-a-workflow) |
| `gh api -X POST repos/OWNER/REPO/actions/runs/<id>/approve` under an `approve_runs` grant naming the run's triggering actor, for a run from the repository itself | It runs without asking. See [approving a held run](#approving-a-held-run) |
| `gh pr merge`, and other in-scope writes nothing above covers | A request is filed and the command waits 30 seconds for your answer; unanswered, it is refused with the ways to allow it. `yolo approve <id>` on your machine allows that exact command once; the agent then runs it again. See [one action](approvals.md#one-action-yolo-approve) |
| `gh auth status` | Says which of your GitHub accounts the broker uses and which repositories the jail can reach. It never shows the token or its scopes |
| `gh auth token`, `--web`, `gh api` to a full URL, a command that would read or write a file on your machine | Never runs, whatever else is allowed. It exits with code 64 and says why |
| A repository outside this project, or a command across your whole account, such as a search with no `--repo` | Never runs. It exits with code 64 and names the repositories it can reach, and, for a repository, [where to add it](#adding-a-repository-the-project-has-no-remote-for) |
| A search whose words could reach another repository: a `repo:`, `org:`, `user:` or `owner:` in the query, a parenthesis, or the word `OR` or `NOT`, in `gh search`, or in `gh pr list`, `gh issue list` or `gh discussion list` with `--search` or a filter | Never runs. It exits with code 64 and says which words. Search with plain words, and filter the `--json` output inside the jail instead |

The repository is the one `-R OWNER/REPO` names, or else the project's `origin` remote. To send
text on standard input, pass `-`, as in `--body-file -`.

### Inspecting before a write

In the jail, `yolo access` reads the GitHub broker's approved repository scope, live workspace
grants, working set and requests. Give it a proposed `gh` command to see whether yolo would run it,
ask for approval, or refuse it:

```bash
yolo access --json
yolo access -- gh pr merge 40 --squash
yolo access --json -- gh pr merge 40 --squash
```

A prediction does not file a request or run the command. To file the approval request first, without
merging, use `--ask`:

```bash
yolo access --ask -- gh pr merge 40 --squash
```

When the result is `asks`, it returns the request id; the agent can wait with `yolo wait <id>` and
you answer on the host with `yolo approve <id>`. The agent then runs the original `gh` command
again. `--ask` files nothing when the prediction is `runs` or `refused`, and never spends a grant.
For a command that reads standard input, the exact bytes are included in the prediction and approval
binding, so changing the input means a different command. This readout and prediction currently
cover the GitHub broker only. Outside a jail, `yolo access` names `yolo approve --json` for the
host-side request and grant view.

### Answering a write that asked

A refused write names its request, and `yolo approve` on your machine lists it. Allow once,
`yolo approve <id>`, is the exact command, its repository and its standard input, one use within
15 minutes. `yolo approve <id> --for 15m` gives more: that kind of write on it (or, for a creation
or a repository-level write, in its repository) for that long, at most 12 hours. A write that names
a PR by branch rather than number takes Allow once only. [Getting notified](approvals.md#getting-notified) says how to
have a request pop up on your desktop.

A standing `read-write` entry under `allow.github.sets` in your user config is refused: the broker tells you to remove it, and every write then asks or runs under a
grant as above. Standing reads are unaffected.

### The working set

The working set is the PRs and issues the agent may write to without asking. One joins when the
agent creates it under a grant or an approval. A PR or issue you added with the old
`yolo approve <id> --add`, now removed, stays in it until you revoke it. An item leaves when it is merged or closed (the broker checks before each write) or
when you remove it with `yolo github working-set remove <n>` or revoke its entry. To let the agent open PRs without asking in one project, allow the
capability on request in your user config and request it in the project:

```sh
yolo allow github on_request create_pr   # on your machine: your ceiling
yolo request github create_pr            # in the project (or the jail)
yolo config apply                        # on your machine, in the project: approve the grant
```

The project's `yolo-jail.toml` then holds `create_pr = true` under `[requests.github]`;
`create_issue` works the same way. `yolo allow github always create_pr` gives every project the
grant instead, with no request, each project's next prompt still showing it once.

On a PR or issue in the working set, comments and edits run without asking: a comment, a review
that comments or requests changes, a title or body edit, marking a PR ready or draft, closing and
reopening. By default an approval asks, and so does a merge, unless the `working_set.approve_prs` or
`working_set.merge_prs` cell grants it: `yolo approve <id> --for 15m` on an approval lets the
agent approve that one PR for that long, and nothing else. A review whose verdict is not on the
command line (a `gh api` body read from `--input`) asks too. Every REST `DELETE` is refused, not
asked (see [What is refused under every grant](#what-is-refused-under-every-grant)).

`yolo approve` lists each project's working set as `w-<id>` entries; `yolo approve --revoke
w-<id>` ends one.

### Running a workflow

To let the agent start, re-run and cancel workflow runs without asking, allow the capability and
name the workflow file in the project:

```sh
yolo allow github on_request runs                        # on your machine: your ceiling
yolo request github runs nightly.yml                     # in the project (or the jail)
yolo config apply                                        # on your machine, in the project: approve it
```

The project file then holds `runs = ["nightly.yml"]` under `[requests.github]`;
`"*"` there names every workflow in the repository. With it, `gh workflow run nightly.yml` runs
without asking, with any inputs (`-f`, `-F`, `--json`), but only on the repository's default
branch: leave out `--ref`, or pass the default branch's name. The broker sends that run as the
full branch ref (`refs/heads/main`), so a tag with the same name cannot stand in for the
branch. A run on any other branch or tag
asks, because a workflow runs as its file is on that ref, with the repository's secrets, and an
agent that can push a branch could change the file there first. The agent must name the workflow
by its file name; a numeric id or display name asks.

The same grant lets the agent re-run a run of that workflow, `gh run rerun <id>` (with `--failed`,
`--debug`, or `--job <job-id>` in place of the id), when the run's branch is the repository's
default branch and the run is from the repository itself, not a fork: a re-run runs the workflow
file of the run's own commit, which is then one on the default branch. A re-run of a run on any
other branch, or from a fork, asks. Any `runs` grant on the repository also lets the agent cancel
any of its runs, `gh run cancel <id>`, since cancelling runs no code. Enabling and disabling
workflows, and deleting runs, always ask.

A config written before this grant was named `runs` says `dispatch_workflows`; yolo reads that as
`runs`, so it keeps working, and now covers re-runs and cancels too.

### Approving a held run

GitHub holds some workflow runs at `action_required` until someone approves them, such as the
runs of a pull request a bot opened. To let the agent approve those without asking, allow the
capability and name the GitHub login that triggers the runs in the project:

```sh
yolo allow github on_request approve_runs                       # on your machine: your ceiling
yolo request github approve_runs 'github-actions[bot]'          # in the project (or the jail)
yolo config apply                                               # on your machine, in the project: approve it
```

The project file then holds `approve_runs = ["github-actions[bot]"]` under `[requests.github]`;
`"*"` there names every actor. With it, `gh api -X POST repos/OWNER/REPO/actions/runs/<id>/approve`
runs without asking, but only after the broker reads the run and finds both that the login
triggered it and that its head is in the repository itself. A run from a fork always asks,
whoever triggered it, because approving it runs code from outside the repository. So does a run
the broker cannot read. The agent must send exactly that call, with `-X POST`, a numeric run id
and no fields. Re-running, cancelling and approving a deployment always ask.

For output formatting, `--jq` and `--template` work as they do in `gh`, and so does piping
`--json` output into `jq` inside the jail.

In the jail, `type gh` shows `~/.yolo/bin/block/gh`. That is the pack's forwarder, not a blocked
tool. The jail's own copy of `gh` is still there, holding no login: run it with
`YOLO_BYPASS_SHIMS=1 gh ...`.

## Finer write grants: cells and repository grants

A grant per kind of write lives in two tables of the project's `yolo-jail.toml`:
`[requests.github.working_set]` for the PRs and issues the agent created or was handed (its
[working set](#the-working-set)), and `[requests.github.all]` for every other one in the
repository. Each table takes the same six cells, `comment_prs`, `comment_issues`, `edit_prs`,
`edit_issues`, `approve_prs` and `merge_prs`, each `true` (runs without asking, once your
ceiling allows it and you said `y`), `"ask"` (asks here, whatever the ceiling says) or `false`
(refused here, with nothing to approve).

What ships without any line: the working set's `comment_prs`, `comment_issues`, `edit_prs` and
`edit_issues` are `true`, so the agent comments on and edits what it created. Its `approve_prs`
and `merge_prs`, and every cell in `all`, are absent, so those writes ask. A write on a
working-set item reads only the `working_set` table and any other write only `all`; whatever
`all` grants, `working_set` must grant too, or the config is refused.

```sh
yolo allow github on_request all.comment_issues     # on your machine: your ceiling
yolo request github all.comment_issues              # in the project (or the jail)
yolo request github working_set.merge_prs --ask     # a cell that asks, whatever the ceiling says
yolo config apply                                   # on your machine, in the project: approve it
```

A bare `approve`, `merge`, `comment` or `edit` under `[requests.github]` is refused: name the table
and the cell.

### Handing an item to the working set

An agent that wants to write to a PR or issue it did not create asks for it to join the working
set. A plain `yolo approve r-<id>` on your machine adds it; `--for`, `--add` and `--remember` are
refused on this request.

```sh
yolo request github working-set 70      # in the jail: the agent asks (also owner/repo#70)
yolo approve r-<id>                     # on your machine: add the item
yolo github working-set                 # on your machine: list members and how each entered
yolo github working-set remove 70       # on your machine: take one out
```

An item leaves the working set when it is merged or closed, or when you remove it; nothing
expires. `yolo approve --revoke w-<id>` ends an entry too.

### Repository-level grants

Beside the cells, opt-in grants in `[requests.github]` cover the repository itself:

| Line | Lets the agent, without asking |
|---|---|
| `dispatch_refs = ["release/*"]` | Start a granted workflow (`runs`) on matching branches; alone it covers nothing |
| `approve_fork_runs = ["<login>"]` | Approve a held run that login triggered from a fork |
| `releases = ["draft"]` or `["draft", "publish"]` | Create and edit releases on a tag that already exists; a published release is public and runs release workflows |
| `labels = true` | Create and edit labels |
| `projects = ["acme/5"]` | Add this repository's items to project board `acme/5` and set their fields |

Each needs its token in your `on_request` list, such as `yolo allow github on_request releases`,
and the project asks with `yolo request github releases draft`.

### What is refused under every grant

A repository's settings, secrets, variables, deploy keys, rulesets, branch protection and
collaborators; archive, transfer and `repo delete`; any delete, including every REST `DELETE`
(use `gh issue edit <n> --remove-assignee <login>` or `gh pr edit <n> --remove-reviewer <login>`
instead); and raw GraphQL. No cell or grant widens these.

The whole design, with every example config and refusal message, is
[Where the GitHub line is drawn](https://github.com/mschulkind-oss/yolo-jail/blob/main/docs/design/github-write-scopes.md).

## What it records

Every command the broker is sent is written to a log on your machine, whether it ran or not. yolo
mounts that log into no jail. If a `mounts` entry of your own reaches it, yolo allows the mount
and warns you that the jail can read it. To read the log:

```bash
yolo audit                       # every call, oldest first
yolo audit --since 1h            # the last hour
yolo audit --set refused         # refused for the credential or for your machine
yolo audit --set out-of-scope    # refused because it reached outside the project
yolo audit --json                # one JSON object per call
```

A command a jail sent can contain any characters. `yolo audit` shows control characters as escapes,
such as `\x1b`, so a command cannot change what your terminal shows.

## Where it works

| Setup | |
|---|---|
| Podman on Linux | Works |
| Podman on a Mac | Should work; not yet run end to end on a Mac |
| Apple Container | Does not work: a jail there cannot connect back to your Mac, and the launch says so |
| Seatbelt setups (`seatbelt-self`, `seatbelt-yolo-account`) | Starts, but not yet run on a Mac |
| `yolo host` | Not offered: there the agent already is you, and can run your own `gh` |

## What it does not protect against

- **What a read returns.** An agent can read a private repository in the project's scope and send
  what it read elsewhere over its own network.
- **`git push` and `git fetch`.** They are the [`git` pack's](git.md), with its own grants; without
  it they use whatever credential the jail has, or none.
- **A token you give the jail yourself**, such as a `GH_TOKEN` in an env file or in a file in the
  project. A `gh` that finds one uses it directly.
- **Programs running as you on your machine.** The broker keeps the token out of the jail; it is not
  a guard against your own account.

## If something goes wrong

- **`gh` exits 64** saying the workspace holds no read grant: run `yolo allow github read` on your
  machine, then `yolo config apply` in the project, and approve it.
- **`gh` exits 75** naming a request id: the write needs your approval and did not run. Run
  `yolo approve <id>` on your machine, or one of the other answers the message lists, and have the
  agent run the command again ([Approving What the Agent Asks For](approvals.md#one-action-yolo-approve)).
- **`gh` exits 77**: you denied the request, or your config refuses the write. The agent should
  not run it again without asking you.
- **`gh` exits 69** saying the jail has no github-broker endpoint: the broker did not start for
  this launch, or the jail was started before you selected the pack. Run `yolo check` on your
  machine, in the project, and start a fresh jail.
- **`gh` exits 69** saying the host has no `gh` or no login: install `gh` on your machine and run
  `gh auth status` there.
- **`gh` exits 69** saying the broker will not run the host `gh`: the first `gh` on your `PATH` is
  inside the project or inside yolo's jail home, where an agent could have put it. The broker
  also skips relative `PATH` entries such as `./bin`. Make sure the `gh` you installed comes first
  on your `PATH`, from a directory outside the project.
- **`yolo check`** shows the broker's own check: which `gh` it would run, its version, and whether
  it found a login.
