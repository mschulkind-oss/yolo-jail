# CLI Reference

Find the command for a task: launching agents, checking the setup, changing config, selecting packs,
answering approvals, and reclaiming disk. The commands you are most likely to need are grouped by
task here. `yolo --help` lists every command, and
`yolo <command> --help` is the complete reference for that command's flags. The
[command list](#every-command) at the end names each one.

## Run agents

```bash
yolo                         # a shell in this project's jail
yolo -- claude               # run a command in the jail; everything after -- is the command's
yolo -p zai -- claude        # the same, on a provider profile, for this launch only
yolo apply                   # start the jail, install every agent its packs select, then exit
yolo stop                    # stop this project's jail; the next launch starts fresh
yolo ps                      # the running jails, and the project each belongs to
```

Running `yolo` in a project whose jail is already running **joins** that jail instead of starting a
new one, and the joined jail keeps the config it started with. To pick up a config change, run
`yolo stop`, then launch again.

A jail that starts installs every agent and tool its packs select before your command runs, and
only the first time in each project. If one cannot be installed, offline included, the launch stops
and says which and why; `YOLO_ALLOW_MISSING_PROGRAMS=1 yolo …` starts the jail without it, and it
installs the first time you run it.

Launch flags, placed before `--`:

| Flag | What it does |
|---|---|
| `-p <profile>`, `--profile <profile>` | Select a provider profile for this launch; see [Providers and Models](../guides/providers-and-models.md) |
| `--with-credentials <provider,…\|all>` | Start the jail holding those providers' keys from `env_sources`, keys only, for every process and later session in it; see [Give a shell a provider's key](../guides/providers-and-models.md#give-a-shell-a-providers-key) |
| `--accept-config-changes` | Approve a changed project config on a launch with no terminal, such as CI; see [Approving config changes](configuration.md#approving-config-changes) |
| `--network bridge\|host` | Choose the network mode for a jail this launch starts, overriding the config's `network.mode` |
| `--setup <name>` | Choose a named setup for this launch; `yolo setup list` shows them |
| `--timing` | Report where the launch spent its time |
| `--fresh-home` | Start the jail on a new, empty home, without this project's agent sessions, logins and installs, and leave the usual home untouched. The new home is kept after the jail stops; `yolo stores` lists each one with the command that deletes it. Refused while the project's jail runs (`yolo stop` first), and by `yolo host` |

## Set up and check

```bash
yolo init-user-config        # write ~/.config/yolo-jail/config.toml, every key commented out
yolo init                    # write this project's yolo-jail.toml pointer file
yolo check                   # broad readiness: Nix, the runtime, config, and image
yolo check --no-build        # all readiness sections except the image build
yolo config check            # fast, read-only config validation only
yolo config-ref              # every config key, with types, defaults and examples
yolo update --check          # is a newer yolo out? installs nothing
yolo update                  # install it the same way yolo was installed
```

`yolo doctor` is another name for the broad `yolo check`. After a config edit, run
`yolo config check`; `yolo check` is for machine and launch readiness. For disk inventory and
reclaim, use `yolo stores` and `yolo prune`.
[Upgrade](../getting-started.md#upgrade) covers `yolo update` for each way of installing yolo.

## Inspect what yolo builds

```bash
yolo describe                # the whole resolved environment, in one summary
yolo describe --json         # the merged config, for a script or an agent
yolo surface ls              # every settings file yolo writes for your agents
yolo surface render claude   # what a launch would write for Claude, without writing it
yolo config drift            # inside a jail: does the project config differ from the running one?
yolo config why <key>        # the effective value, every file and line that sets it
```

[Settings Across Agents](../guides/agent-settings.md) covers `yolo surface diff`, `reset`,
`promote` and `capture`.

## Change the config

These write the right file and keep your comments. After a config edit, use `yolo config check`
for config validity; `yolo check` is the broader readiness report. Public workspace `config set`,
`add` and `unset` writes run that config check automatically.
[Configuration](configuration.md#change-it-with-a-command) says which run on the host and which in
a jail.

```bash
yolo allow git fetch                  # let every project's jail use your git login for this
yolo allow git on_request push        # let a project ask for it
yolo request git push main            # a project asks, in its own config
yolo request repos lib github.com/acme/lib   # ... for a repository beyond its own remotes
yolo request github all.comment_issues       # a GitHub write cell (<table>.<cell>; --ask makes it ask)
yolo request github working-set 70           # ask to hand a PR or issue to the working set
yolo github working-set                      # on the host: list the working set
yolo github working-set remove 70            # ... take one item out (also owner/repo#70)
yolo active-provider claude bedrock   # which provider an agent runs on
yolo config set <key> <value> [--user|--project|--local]   # also: config add, config unset
yolo config migrate [--dry-run]       # convert JSONC config files to TOML, once
yolo config migrate <file>            # convert one --user-layer file and the files it includes
yolo config migrate --only <file>     # ... that file alone; it keeps including the old ones
```

## Packs

```bash
yolo pack add <name>         # select a pack in your user config (pack remove drops it)
yolo pack migrate <dir>      # rewrite a pack of your own from pack.json to pack.toml
yolo pack ls                 # the packs you selected, and what each delivers
yolo pack footprint <pack>   # everything a pack claims, before you select it
yolo pack install            # fetch every git pack now
yolo pack update             # re-fetch git packs, and update agents installed from npm
yolo pack status             # the commits you are pinned to
yolo pack status <pack>/<name>  # a fork's or built tree's full build line
yolo pack build [<pack>...]  # build programs a pack builds from its own tree, as a launch would
yolo pack init <dir>         # start a pack of your own
yolo pack lint <dir>         # check it
yolo features                # what this yolo can read in a pack, such as patch-series
```

`yolo pack build` and `yolo pack upgrade` run each pack-tree program's `build` with `YOLO_PACK_COMMIT`
set to the pack's resolved git commit. It is unset for `file://` packs, local clone working trees,
embedded packs and dev checkout overrides. A pack that declares a Go `build` can stamp that commit
into the binary with `-ldflags "-X main.commit=${YOLO_PACK_COMMIT:-dev}"`.

A launch leaves out any part of a pack this yolo cannot read, such as a field a newer yolo added,
and says which part; `yolo pack lint` refuses the same field, so a misspelling is still caught.

See [Packs and Skills](../guides/packs-and-skills.md) and
[Writing Your Own Pack](../guides/migrating-to-packs.md).

## Your own machine

```bash
yolo host apply              # what would change in your real home; writes nothing
yolo host apply --assert     # write it
yolo host apply --revert     # what removing yolo's keys would do; add --assert to do it
yolo host -- claude          # run a host agent with its keys and profile
yolo check-deps              # which tools your packs need that your host lacks
```

See [Writing Your Own Pack](../guides/migrating-to-packs.md#part-2--manage-your-host).

## Logins and host services

```bash
yolo broker status           # the shared Claude login service; also stop, restart, logs
yolo claude-auth status      # the shared Claude login; also inspect, refresh, logout
yolo mcp-auth status         # the one sign-in your MCP servers share; header <server> prints its token
yolo openai-auth status      # the shared ChatGPT login; also import --from, logout
yolo host-daemon status      # every host service shared by all jails
yolo loopholes list          # the loopholes your config selects, and what this project holds
yolo loopholes status        # on the host: run each loophole's self-check
yolo audit                   # on the host: every brokered call, such as the jail's gh commands
yolo host-run -- <cmd>       # on the host: run a command and send its output to the agent
yolo host-run wait           # in the jail: wait for that output; also show
yolo paste                   # on the host: save the clipboard's image for the agent; paste its path
```

`yolo audit` takes `--since 1h`, `--service <source>` (such as `github` or `git`), `--jail <id>`, `--workspace <path>`, `--set <name>` and `--json`.

## Approvals

```bash
yolo approve                         # on the host: pending requests, live grants, each project's working set
yolo approve r-<id>                  # allow that exact push or gh write once, within 15 minutes
yolo approve r-<id> --for 15m        # allow pushes to those refs, or that kind of gh write, for a time
yolo approve r-<id> --deny           # refuse it
yolo approve --revoke <g-id|w-id|all> [--workspace <path>]   # end a grant or a working-set entry
yolo approve --json                  # the same, as one JSON document
yolo approve --watch --json          # the state, then one JSON object per event, for a UI of your own
yolo wait r-<id>                     # in the jail: wait for the host's answer to a request
yolo wait <label>                    # in the jail: the same as yolo host-run wait --name <label>
```

A request is a push or a `gh` write that no grant covers; the refusal the agent sees names it.
A branch declared in the project's config (`c-…`) is refused by `--revoke`, which names the file to
edit instead. [Approving What the Agent Asks For](../guides/approvals.md) explains each answer, the
`on_request` notification hook, and `--watch`; `yolo approve --help` has the exit codes.

Inside a jail, `yolo gh -- <args>` is what a bare `gh` runs when the `github` pack is selected; see
[GitHub](../guides/github.md). `yolo git-remote -- <remote> <url>` is the remote helper the jail's
git runs, as `git-remote-yolo`, for a remote the `git` pack sends to the git-broker; see
[Git](../guides/git.md).

`yolo openai-auth` and `yolo host-daemon` arrive in the release after 0.10.0. On 0.10.0 the first is
`yolo internal openai-auth`, and the second has no equivalent beyond `yolo broker`.

See [Logins](../guides/authentication.md), [Host Access and Loopholes](../guides/loopholes.md) and
[Run a Host Command for the Agent](../guides/host-commands.md).

## Disk

```bash
yolo stores                  # everything yolo keeps on disk, its size, and what reclaims it
yolo prune                   # what yolo would reclaim; deletes nothing
yolo prune --apply           # reclaim it
```

See [Storage](../guides/storage.md).

## Inside a jail

```bash
yolo programs ls             # installed programs no pack asks for any more, with sizes
yolo programs remove         # what removing them would delete; add --apply to do it
```

Dropping a pack removes its launcher but not the program it installed, so these clean up what is
left. Setting `programs.autoprune` to `true` in your user config (`yolo config set programs.autoprune true --user`) removes them at every launch
instead; it is off by default and cannot be undone, so read `yolo programs ls` first.

**`yolo capture <agent>`** records what an agent's vendor installer leaves behind, once per
machine, so every other project puts that copy in place instead of downloading it again. A launch
does this by itself the first time it needs an agent; set `YOLO_NO_AUTO_CAPTURE=1` to skip it, for
example on a metered connection. Old recordings are reclaimed automatically under store
maintenance or manually by `yolo prune`; use `yolo capture pin <key>`, `yolo capture unpin <key>`,
and `yolo capture pins` to protect an exact key permanently.

## Setups and the yolo account

```bash
yolo setup list              # built-in and user-defined setups, and the current selection
yolo setup show <name>       # show a setup's confinement and run_as fields
yolo setup new <name> --from <setup>  # copy a setup into your user config
yolo yolo-account create     # create the separate yolo account on macOS
yolo yolo-account remove     # remove the account
yolo yolo-account share <dir>   # let the yolo account use a directory
yolo yolo-account unshare <dir>
```

See [macOS](../guides/macos.md#choosing-a-setup) for setup choices and [Where Agents Run](../guides/confinement.md) for the user-only selection rule.

## Every command

One line each; `yolo <command> --help` has the details.

| Command | What it does |
|---|---|
| `run` | Run a command, or an interactive shell, in the jail (what plain `yolo` does) |
| `host` | Run agents on your own machine with no walls: `host -- <cmd>`, `host apply` |
| `stop`, `ps` | Stop this project's jail; list running jails |
| `setup`, `yolo-account` | Choose where agents run; manage the yolo account on a Mac |
| `check`, `update`, `trace` | Readiness checks (also `doctor`), self-update, and startup traces |
| `prune`, `stores`, `nix-roots` | Reclaim disk, inventory every store, and manage the Nix roots a jail holds |
| `host-daemon`, `broker` | See and stop the host services jails share; `broker` is the Claude login service |
| `claude-auth`, `openai-auth`, `mcp-auth` | Shared Claude, OpenAI and MCP-server logins |
| `loopholes` | List and self-check host capabilities |
| `gh`, `access`, `git-remote` | In a jail: GitHub and git through the brokers, and the standing they hold |
| `github`, `herdr` | On the host: the GitHub working set, and herdr approval alerts |
| `audit`, `history` | Every brokered call, and what happened to this project's requests |
| `approve`, `wait`, `host-run`, `paste` | Answer, wait for, and deliver the host-side work an agent asks for |
| `init`, `init-user-config` | Write the project's `yolo-jail.toml`, and your user config |
| `config`, `config-ref` | Edit and inspect configuration; print the full key reference |
| `allow`, `request`, `active-provider` | Set your ceiling, ask for a capability, choose a provider |
| `surface` | List, render, diff, reset, promote and capture the settings files yolo composes |
| `describe`, `apply`, `check-deps` | Print the resolved environment, make it real, and probe the host for missing tools |
| `pack`, `skills`, `features` | Packs, third-party Git skills, and what this yolo can read in a pack |
| `capture`, `programs` | Record a vendor installer once; clean up installed programs |

## Output

**The first line.** Every `yolo` command first prints one line to stderr naming its version, the
platform, and whether it runs on the host or inside a jail:

```text
yolo-jail 0.15.0+g1a2b3c4d5e6f | darwin/arm64 | host
```

Include it in a bug report; `yolo check 2>&1 | pbcopy` captures it on a Mac. It never goes to
stdout, so commands whose output is JSON are unaffected. Inside a jail it shows the version of the
yolo that started the jail. Set `YOLO_NO_BANNER=1` to turn it off.

**Color.** Commands color their output in a terminal and print plain text into a pipe or a file.
Set `NO_COLOR=1` to turn color off everywhere, including inside the jails you launch, following the
[NO_COLOR](https://no-color.org) convention.
