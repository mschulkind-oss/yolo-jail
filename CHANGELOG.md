# Changelog

What changed in each release of YOLO Jail, newest first.

Releases before 0.11.0 are summarized one section per minor line, such as `0.10.x`, rather than
one per patch release.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project
adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.25.0] - 2026-12-28

Warm attaches and fresh launches run much faster, broker-scope approval prompts now show clear human-first change summaries, and running jails can hot-swap pack files and brokers without a restart.

### Added

**Inspect broker-scope changes in one clear summary.** Approval prompts for scoped brokers now show what changed first, tuck unchanged settings into a compact summary line, and wrap cleanly at any terminal width.

**Hot-swap pack files and brokers inside running jails.** Running Podman and `macos-user` jails now refresh companion pack files, start or stop host brokers, and fan out `yolo pack upgrade --all` across active sessions without restarting.

**Point a pack program at a local source checkout.** Run `yolo programs override set`, `clear`, and `ls` to route a pack's source-built launcher to a local checkout in your workspace, and inspect active overrides with `yolo programs ls`.

**Define user-wide read-only AWS defaults once.** User-scope default call roots now apply read-only access automatically across workspaces without per-workspace prompts or extra scope files, and show their origin in `yolo check` and `yolo access`.

**Share Codex MCP sign-ins and check subscription usage.** Host and jailed Codex sessions now share MCP sign-ins live, `yolo usage` reports normalized quota pace in text or JSON, and `yolo config drift --json` audits every live config key.

**Monitor store headroom before disks fill.** Configure advisory `[stores]` budgets and `headroom_floor` in user config to receive pre-attach warnings when space runs low, inspect pack-declared worktree roots in `yolo stores`, and reclaim shared tree copies automatically.

**Stage pack files relative to a repository root and cache builds per binary.** Packs can now reference files outside their subdirectory with repository-relative sources (and `--repo-root` on `yolo pack lint`), while batched Go builds cache by per-binary input hash with shared build telemetry.

### Changed

- **Warm attaches skip pack loading when inputs have not changed.** Attach receipts stamp embedded, fetched, and local-clone packs so unchanged re-attaches bypass pack resolution and loading.
- **Fresh launches overlap independent startup work.** Pack skill staging, host-shared program refreshes, unchanged config snapshots, and container boot artifacts now run concurrently or reuse cached digests and reflinks.
- **Workspaces share one machine-wide tree-copy store.** Podman and `macos-user` workspaces reuse stamped tree copies from a single host store instead of duplicating copies per workspace.

### Fixed

- Capture garbage collection now retires older entries past protected keys and reaps entries when key counts exceed policy caps instead of reporting done early.
- Concurrent launch lock wait notices print directly to live stderr while startup tasks run, and `yolo host apply` shows progress with a capped file list.
- Nested container launches resolve bundle roots from platform helper paths, allow attach receipts, and match live-broker bind mounts inside keepers.
- `yolo config apply` reports live policy changes accurately for `call_roots`, `scopes`, and `repos`, and `yolo pack upgrade` repins source forks in `forks.lock.json`.
- Pi sessions no longer show a noisy startup toast when an enforced model list replaces extension rows.
- `yolo check` hints at `tmpfs` ephemeral storage on high-RAM btrfs hosts, and `yolo pack upgrade --help` documents the live upgrade workflow directly.

## [0.24.0] - 2026-12-23

Approval-queue requests can now be decided directly in the browser, compatible Go fork builds batch into a single confined build jail, `yolo host-run check` previews loophole and pack coverage before asking the host, `yolo auth logout` completes generalized `auth_service` credential management, and automatic store/capture garbage collection lands alongside Linux reflink copies and attach/autoprune reliability fixes.

### Added

**Decide approval-queue requests in the browser.** The approval-queue web UI supports signed, nonce-protected approve and deny decisions directly from the page (`POST /api/decision`), backed by view digests.

**Check host commands before requesting `yolo host-run`.** Run `yolo host-run check` (and inspect `host_command_hints` in `yolo access`) to see whether a command is already served by an active loophole or pack before asking the host.

**Complete generalized `auth_service` sign-in and add `yolo auth logout`.** Bind `auth_service` credentials to HTTP pack brokers, grant and revoke them live with `yolo allow` and `yolo request`, default `sign_in = "once"` MCP servers to per-workspace grants, and clear saved credentials atomically with `yolo auth logout`.

**Batch compatible Go builds across launches and `yolo pack build`.** Compatible Go fork builds run together in one confined build jail instead of spawning a separate jail per tool.

**Check Codex and AGY subscription usage.** Added `codex-usage` and `agy-usage` host endpoints alongside `yolo claude-auth usage`.

**Automatic store and capture garbage collection with shared-cache size caps.** `yolo internal store-gc` and capture retention enforce GC policies automatically, `yolo prune` caps the allowlisted shared cache by size, and storage-tier declarations (`storagetiers`) add host-only tier initialization and disk admission state.

**Pack modifiers, pair-formatted grants, and host environment signals.** Packs support `optional`, `same_platform`, and `when_mount` modifiers; `loophole.toml` gains `value_format = "pair"` grants; launches propagate `YOLO_HOST_OS` and `YOLO_REMOTE_TTY=1` over SSH/tmux; and deploy/install output reports the running `yolo` version.

### Changed

- **Multi-API Pi providers enforce narrowed model lists.** Configured model-list narrowing is enforced across multi-API Pi providers.
- **Linux state and pack-tree copies use reflinks.** Staging file copies use CoW reflinks where supported on Linux.
- **Host launches check unsettled programs just in time and drop the hourly refresh stamp.** Unsettled launch programs are checked against upstream before expensive pre-launch work, build progress panels show quiet-output duration and post-output phase status, and `agent_updates` refuses legacy string modes (`"launch"` and `"next-launch"`).

### Fixed

- Attach exit 127 probes `/opt/yolo-jail/bin/yolo-entrypoint` inside the container (passing `DetachKeysArgs`) before blaming a broken mount.
- Entrypoint autoprune spares user-owned `~/.local/bin` symlinks pointing outside yolo-managed stores while continuing to prune managed-store orphans, and omits the `programs.autoprune` tip when already enabled or nothing is prunable.
- Declaration-mode `ResolvePack` precomputes `Pack.WorkingTreeDigest` before deferred `yolo-pack-workingtree-*` cleanup, preventing `lstat` failures on deleted temp directories during attach pack diffs.
- Signalled keepers skip the client-exit runtime probe during `systemctl --user` shutdown, eliminating a shutdown race with `podman ps`.
- Apple Container launches fall back to `container image ls` when Apple Container 1.8.0 `status` fails in Aqua and warn on pack-free HTTP proxies; build jails terminate process groups cleanly on exit; and the read-only home skeleton pre-creates `.yolo-launch-invocation`.

## [0.23.0] - 2026-12-21

`seatbelt-self` jails on macOS can now run container workloads through a shared Podman machine, host launches install commands just in time and converge per surface, and AWS brokers gain explicit EC2 fence selection alongside serialized parallel launch quotas.

### Added

**Run container workloads from macOS `seatbelt-self` jails.** Enable the `podman-workloads` loophole to reach a shared, zero-mount `yolo-workloads` Podman machine from inside Seatbelt jails without widening host filesystem access. `yolo check` and `yolo stores` report its socket, status, resources, and disk usage, and the VM stops automatically to reclaim RAM when the last `podman-workloads` session exits without touching user-owned Podman machines.

**Select among configured AWS EC2 fences explicitly.** Choose a named EC2 fence per call with `YOLO_AWS_FENCE` when a workspace grants more than one fence, and merge caller tag specifications with fence tags.

**Mediate MCP server elicitations on the host.** Typed-form and URL elicitations from jailed MCP servers are mediated on the host and shown read-only in the browser approval queue.

**Install host-managed commands just in time.** Host launches install only the command you invoke right away and bring in the rest on first use, while retiring dropped packs without waiting on a manual apply.

**Check Claude subscription usage and diagnose package library links.** Run `yolo claude-auth usage` on the host to inspect Claude usage without exposing credentials inside jails, and run `yolo check --libs` to diagnose missing shared-library links in jail packages.

**Preserve `yolo-sandbox` agent transcripts on exit.** `yolo-sandbox` keeps per-run agent transcripts in durable storage and binds `.yolo/bin` and `mise` tools into the sandbox environment.

### Changed

- **Host build jails are capped per runtime and report host CPU pressure.** Parallel fork builds now share a host-wide slot cap per runtime and display a host CPU busy hint when the machine is under contention.
- **`yolo pack prepare status` prints a compact one-line table.** Default output shows one aligned line per entry with a single log header; pass `--verbose` (`-v`) for full per-entry hashes and details.
- **Host preparation checks coalesce across launches, and skill resolution overlaps in parallel.** Concurrent launches share in-flight preparation checks with short-lived freshness stamps, and sourced-skill fetches and host-floor status probes run concurrently.
- **Copy-pasteable bypass and retry commands stay clean.** Launch refusals emit pure runnable commands without inline comments or duplicate recovery lines, and suppress cascading not-built warnings after a patch refusal.

### Fixed

- Parallel AWS EC2 broker calls serialize per fence across the quota check and launch so concurrent `run-instances` and `start-instances` calls no longer overshoot `max_instances`.
- `yolo host apply` no longer adopts untracked skills that a configured pack already delivers, preventing self-inflicted local-pack collisions on launch.
- Startup config prompts release workspace locks while waiting so concurrent launches do not stall behind an interactive prompt.
- Git broker refusals explain withheld authority, history flags, and diagnostic paths, child repositories inherit broker URL rewrites, and audit appends survive early client cancellation.
- Selected pack load failures surface directly, live broker reloads skip unrecognized future shipped packs, and in-jail config validation ignores host-local pack load errors.
- Guest `npm` MCP server refreshes stay in a writable prefix and run only for workspaces that consume them.
- Jail `ldconfig` honors configured cache paths, and `yolo prune --session-strays` cleans up stray session directories.

## [0.22.0] - 2026-12-16

macOS now defaults to `seatbelt-self` for fast native confinement, packs and workspaces gain host-side OAuth custody, shared data artifacts, published asset catalogs, named execution environments, and fine-grained GitHub and CLI brokers, and warm macOS relaunches and fork builds are substantially faster.

### Added

**Run natively on macOS by default with `seatbelt-self`.** New macOS launches default to Apple Seatbelt (`seatbelt-self`) without requiring a container VM. Existing macOS users with prior Podman state receive a one-time prompt offering to try `seatbelt-self` or keep `podman-self` explicitly in their user config.

**Grant fine-grained GitHub write permissions and batch working sets.** Choose which GitHub write actions an agent can run without asking—such as opening pull requests or issues, updating ones the agent opened, starting named workflows, approving held workflow runs, or reading `review_requested` cells—using `yolo request` and `yolo allow` (including `--local` across every config-writing `yolo request` form and batch working-set admission). Every other write, including merges, still asks you first. See [GitHub Without a Token in the Jail](userguide/guides/github.md).

**Ship brokered CLI tools in packs with O(1) streaming transfers.** Packs can declare custom host-brokered CLI tools (`circleci`, `aws-auth`, and custom packs) with named-profile `yolo allow`/`yolo request` verbs, multi-resource scopes, unbounded O(1)-memory stdout/stderr streaming, and pack-declared local output sinks for large transfers.

**Manage host-only OAuth credentials with `yolo auth`.** Register user-scope `[auth_services.<name>]` OAuth 2.0 services with host-only refresh-token custody, sign in once on the host via `yolo auth login` and inspect with `yolo auth status`, and grant per-workspace access (default-off) to `mcp_servers` and `http_proxy` consumers. Host daemons can also request renewable OpenAI, Claude, and Copilot access tokens.

**Deliver shared data artifacts and published asset catalogs.** Configure `artifact_catalogs` and `artifacts` (with `yolo artifacts`) to download, verify, cache, and mount read-only shared datasets into jails with pin-aware LRU caps and copy-on-write staging (`clonefile`/`FICLONE`), and publish immutable session-pinned asset generations via `yolo catalog`.

**Define named execution environments (`[envs.<name>]`) and Tier-2 local scratch.** Declare named execution environments with generated shims, opt into a user-scope `scratch_dir` local scratch mount, and let high-RAM Linux hosts automatically size `ephemeral_storage` tmpfs mounts.

**Inspect in-jail process memory and cgroup-bound self-telemetry.** Run `yolo-ps --self` inside a jail for local process and memory stats, and opt into the `telemetry` loophole (`yolo-telemetry`) for cgroup-bound CPU and I/O self-profiling.

**Inspect broker permissions, build status, and workspace storage in one place.** `yolo config why`, `yolo check`, and `yolo approve` show effective broker permissions and apply changes atomically. `yolo pack status` and in-jail alerts surface fork/capture build status and fallback notices, `yolo stores` and `yolo prune` account for `.yolo/{durable,setups,unified-home}` with strictly opt-in retention and bounded store reclaimers, and `yolo pack lint`/`yolo check` warn when a pack writes into another pack's state folder.

### Changed

- **Warm macOS relaunches and fork builds are much faster.** `macos-user` stages home overlays via APFS `clonefile`, skips unchanged overlay destinations using verified digests, runs fork builds in bounded parallel, and reuses a host-side keyed build cache. Launches deliver last-good fork and extension builds and throttle background update checks instead of blocking startup.
- **Linux jails default to background CPU priority.** Launches realize a `yolo-jails.slice` unit so background agent builds stay polite to interactive host work.
- **Neovim is no longer baked into the core floor.** Dropped baked `neovim`, `VISUAL=nvim`, `vi`/`vim` aliases, and the host nvim-config mount; install your preferred editor explicitly.
- **Approval prompts spell out what the agent will do.** Broker approval prompts show comment text, workflow run approvals, new branch names, and extra pushed branches or tags instead of raw payloads, dismiss stale desktop notifications when a helper exits early, and hide internal state paths on refusal.
- **Container jails export Chromium executable paths automatically, and Seatbelt permits headless Chromium rendezvous.** Container boot exports `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH` and `PUPPETEER_EXECUTABLE_PATH` when Chromium is present and unset, and Seatbelt allows Chromium's `MachPortRendezvousServer.` prefix.
- **`gh run watch` and `gh pr checks --watch` get a 30-minute broker call timeout.**
- **Host ephemeral scratch is consolidated under a single owned temp root.** Temporary directories now live under `$XDG_RUNTIME_DIR/yolo-jail` (or a private per-user temp directory) with bounded stale-entry cleanup in `yolo prune`, and embedded-pack fallbacks share one content-addressed read-only tree instead of duplicating per-process `/tmp` leases.
- **Launches disclose workspace MCP source collisions.** When a repository `.mcp.json` or agent MCP file collides with a configured or pack-delivered `mcp_servers` entry, launch output discloses the collision clearly.

### Fixed

- `yolo-jail-keeper` systemd scopes now set a bounded 15-second stop timeout and skip redundant rootless `podman` teardown calls during systemd session shutdown so shutdown no longer hangs for 90 seconds.
- SCP-style `git@host:owner/repo` pack URLs now suggest exact `ssh://` and `https://` rewrites on refusal.

- Unified workspace home preserves session directories across setups, leaves yolo-managed links intact, and keeps built-tree parent directories per-setup while retiring stale mountpoints.
- Workspace `.pre-migrate` config backups are stored under `.yolo/pre-migrate/` instead of cluttering the repository root.
- Inactive `mise` shims are isolated from jail `PATH`, and `$YOLO_CONTEXT_DIR` expands cleanly in environment values.
- Contended workspace launch locks wait before pack refresh and staging, and shared artifact `.complete` markers update via atomic rename to prevent concurrent read races.
- Apple Container launches refresh agent briefings on attach, patched-fork builds record completion metadata so later launches reuse them, and sandbox Lua hooks no longer expose Go memory addresses through `tostring` or `string.format`.
- Local-pack uncommitted-files notices explicitly state whether `dirty = true` or `dirty = false` is active, and `yolo config promote` preserves list additions and removals cleanly.

## [0.21.0] - 2026-12-03

Startup tracing now captures every launch process end to end, workspaces can select shipped packs, and jailed agents support clipboard image paste and workspace history.

### Added

**Collect and export startup traces across every launch process.** When performance recording is on (`--timing`, `--verbose`, `YOLO_TIMING=1`, or `perf_logging = true`), yolo records launcher, keeper, host-service, and jail-entrypoint spans in the host log store. Inspect retained launches with `yolo trace list` and `yolo trace show`, or write Chrome trace-event and OTLP JSON with `yolo trace export`. No launch sends traces over the network unless you pass `--otlp-endpoint` to `yolo trace export`. See [perf-logging](docs/reference/perf-logging.md).

**Select shipped packs from a workspace.** A workspace config can list bare shipped pack names in `packs` so a repository asks for the tools it expects. Your user config remains in charge and can veto or restrict workspace-selected packs with `workspace_packs`.

**Paste clipboard images into jailed agents.** On Linux and macOS, the terminal proxy forwards Ctrl+V clipboard images into the jail so agents can inspect screenshots directly.

**Inspect recent workspace events with `yolo history`.** View approval requests, config changes, and launches for a workspace in one place. A built-in `explaining-what-happened` skill teaches agents to check `yolo history` before answering what changed or why a command was refused.

**Deliver private Homebrew tap programs, root plugins, and herdr approvals.** Packs can declare private Homebrew tap binaries that yolo verifies on the host before mounting them read-only into a jail, as well as root-level agent plugins. An interactive approval picker and a new `herdr` pack streamline managing pending requests.

**Bridge Copilot and oh-omp to AWS Bedrock with enforced model lists.** The `bedrock` pack automatically joins `wire-bridge` when Copilot or oh-omp is selected, enforces narrowed model lists inside the AWS STS session policy, and includes an AgentCore web search MCP preset.

### Changed

- **GitHub and Git brokers evaluate scoped repository grants and cells.** GitHub reads and writes now check per-repository grants and cell ceilings, and credentialed Git fetches ask for approval before spawning host SSH without blocking public clones.
- **Broker scope-change prompts show readable grant differences.** When an installed pack updates a broker declaration, the approval prompt lists the changed grants and rules instead of raw SHA-256 hashes.
- **User config can share managed host credentials or forbid host launches.** Set `host_shared_credentials = true` to expose managed credential views during `yolo host`, or set `forbid_host = true` to disable host launches on a machine.
- **Shipped agent packs expose named slots.** Agent packs now declare `[[exposes]]` slots for briefings, skills, and config surfaces and inherit a pack-level `agent` field across their contributions.

### Fixed

- Unified home adoption removes emptied subdirectories and identical duplicate files cleanly so resuming a session no longer fails on leftover paths.
- `yolo pack remove` updates the exact user-scope file and entry where a pack was declared, including `config.d` fragments and scoped pack tables.
- `yolo host apply` dry runs no longer write state files to disk.
- Waiting sessions finish booting even if the starting terminal tab closes before the jail is ready.
- macOS fork builds honor `node_floor`, and macOS guest launches compose their homes into the unified workspace home.

## [0.20.1] - 2026-11-25

Git pushes keep their permission when a selected pack is missing, a linked config file stays linked through a migration, and slow launch steps now say what they are doing.

### Added

**Give groups of your own processes a share of the processor.** With the `cgroup-delegate` pack, `yolo-cglimit --weight N --name NAME -- COMMAND` runs a command in a named group with a relative CPU weight from 1 to 10000. `yolo-cglimit --name NAME --join PID` moves a running process of the jail into a group. A weight only matters when the processor is busy, and it never holds work back on an idle machine. See [loopholes](userguide/guides/loopholes.md).

**Slow launch steps show progress.** Every launch step that takes longer than a second now prints a line, such as `Staging packs` or `Composing the launch`, and says how long it took. A step that prints its own line no longer prints a second timing line.

### Changed

- **Two container setups that share a workspace's home no longer run at once.** A launch of one while the other is running is refused, and the message names the command that stops the running one.
- **A resource group must be a systemd slice.** Its two children are now systemd child slices of the unit you name, such as `batch-yolo-agent.slice` for `batch-yolo.slice`. If `yolo check` refuses your unit, name a slice with `yolo config set --user resource_groups.default`.

### Fixed

- A selected pack that is deleted or not yet fetched no longer takes away git push permission in every workspace. The launch fetches the pack, and only a failed fetch leaves the old permission rules in force.
- When an approval cannot read your pack selection, `yolo approve` names each failing pack and its error.
- `yolo config migrate` keeps a symlinked config file linked and writes through the link, with its backup beside the real file.
- `yolo check` warns when your user config is no longer linked to its original file and prints the two commands that restore it.
- The config approval view shows `[` and `]` in values as written, instead of `\u005B` and `\u005D`.
- The launch's skill import notice is one line.
- When an MCP server's sign-in is not shared into the jail, the launch says why and what to do.
- A profile that reaches several programs for the same reason now gets one warning for all of them.
- `yolo pack update` and a fork build no longer fail when another launch changes the pack's checks at the same time.
- The host setup check no longer times out on a busy machine.

## [0.20.0] - 2026-11-24

You can run your own clone of a pack, skills from your mise tools reach your agents, and every launch now checks for newer packs instead of waiting up to an hour.

### Added

**Run your own clone of a pack.** Add `local = "~/src/mypack"` to a git pack entry in your user config. A launch then runs your clone's working tree, uncommitted files included, when the clone is level with or ahead of the branch on the remote. Each launch says which copy runs and why, and yolo never writes to your clone. See [Run your own clone of a pack](userguide/guides/packs-and-skills.md#run-your-own-clone-of-a-pack).

**Skills from your mise tools reach your agents.** When a tool in your user config's mise tools ships skills, yolo delivers them to your agents one session after the tool installs. The launch says which skills it delivered, which a built-in or pack skill replaced, and which it skipped.

**Ignore or replace a repository's own agent instructions.** Set `repo_instructions.mode` to `ignore`, and Claude Code, Codex and pi stop reading the instruction files a repository ships for agents, such as its `CLAUDE.md`. With `replace`, they read a file you name instead. Other agents keep reading the files, and each launch says so. See [Keep, ignore or replace a repository's own instruction files](userguide/guides/agent-settings.md#keep-ignore-or-replace-a-repositorys-own-instruction-files).

### Changed

- **Launches check for updates at every start.** Each launch asks the remote whether a branch pack, a patched fork or a Git skill import has moved, instead of at most once an hour. The check stops after five seconds, and the launch then runs the copy it has and says so. Agent launchers, MCP server refreshes and pi extension updates now run the first time you use them after each jail start. Relaunch the jail to pick up a new release. See [Keep agents and packs up to date](userguide/guides/packs-and-skills.md#keep-agents-and-packs-up-to-date).
- **The `slack-mcp` pack is no longer bundled.** If your config lists it, run `yolo pack remove slack-mcp`. To keep a Slack integration, supply a pack of your own.

### Fixed

- A launch you decline, or that fails, no longer moves the project's old home into a setup's home.
- An Apple Container setup no longer takes over a home that Podman laid and it cannot read. The launch names the Podman setup to start instead.
- `yolo pack remove` now removes a pack listed in a `config.d` file. Before, it changed nothing.
- Ctrl-C now ends a launch's check of a patched fork's upstream at once, instead of when its five-second limit runs out.
- Change previews now mark every changed line.
- `yolo config unset env.set.<NAME>` now removes that variable from the file, instead of refusing.
- `yolo config migrate` now lists the old-format files it kept, instead of saying there is nothing to migrate.
- `yolo check` no longer asks for an AWS login profile you set under the older `loopholes` table, and no longer blames filters for an empty local pack.
- `yolo check` names an exported `YOLO_REPO_ROOT` as the problem, instead of giving generic reinstall advice.
- On a Mac, the keychain message now says that choosing Always Allow also lets later reads over ssh through.
- Two jails that share an install folder no longer install into it at once on systems whose `mkdir` is from uutils coreutils.
- On a Mac, two yolo processes that create the same lock file at once no longer fail with "no such file or directory".
- A launch that refreshes an agent no longer leaves a `sleep` process running for a minute afterward.
- Several jails launched at once no longer fail because another launch updated a patched fork's build state; the launch rereads it and goes on.
- A host launch now updates your agents' settings even while files a removed pack left behind wait for you to retire them.
- On a Mac, Pants and Python's `multiprocessing` now run in a jail that runs as you.

## [0.19.0] - 2026-11-19

Workspaces can import skills directly from Git repositories, yolo config approval-diff previews configuration changes before launch, packs can export skills without their binaries, and agents can query AWS Cost Explorer through your AWS login.

### Added

**Workspaces can import skills directly from Git repositories.** `yolo skills add <url>` lets a workspace import skills directly from an upstream Git repository without wrapper packs or full-pack installation. Skills are fetched through your approved Git broker permissions and isolated into the jail. Run `yolo skills list`, `yolo skills update`, `yolo skills pin` or `yolo skills remove`. Machine-wide imports can be turned off with `workspace_skill_imports = false` in your host configuration.

**Preview pending config approvals before launch.** `yolo config approval-diff` inspects changes between approved and active workspace configuration on the host without starting a jail or touching files. Launch confirmation prompts now summarize multi-scope changes in clear diff views.

**Select only skills from a pack in user TOML config.** You can narrow packs directly in your configuration with `yolo pack add <pack> --skills-dir <dir> --only <glob> --exclude <glob>`, pulling instructions and documentation while leaving binaries, background hooks, and loopholes inert. Inspect available import tuples ahead of time with `yolo pack explain <pack>`.

**Managed MCP sign-in and bundled Slack pack.** MCP servers configured with `sign_in = "once"` now share credentials across agents and jails through managed native sign-in bundles (`[[mcp_sign_in_bundle]]`). A new `slack-mcp` pack ships with pinned Slack skills and native credential sharing.

**Read-only AWS Cost Explorer queries through host AWS login.** Agents can query AWS Cost Explorer alongside S3 under declared `call_roots.aws` prefixes (`ce://host-login`). Read-only cost queries are classified and forwarded to your host's `aws` CLI without sharing credentials or access keys with the jail.

**Inspect completed requests and ended grants.** `yolo approve --json --ended` outputs decided approval requests, ended grants, and ended working-set entries within the broker store's 7-day retention horizon.

**Agent-scoped exact model menus.** Pack manifests can restrict model menus to specific agents using `agents = ["claude"]` on `[[models]]` `only` contributions, keeping specialized pickers isolated to designated tools while other agents see standard lists.

**Pack-declared Git-sourced skill registrations.** Pack manifests can declare `[[skills]]` sourced directly from Git subtrees and repositories, resolved and isolated at pack staging time.

**Preview inherited jail delivery and disclose omissions in check.** `yolo check` and `yolo config check` preview the inherited configuration, environment variables, and mounts delivered to the jail, and disclose any host-only settings omitted from jail user scope.

### Changed

- The `aws` pack replaces `aws-s3`. Declared roots move from `brokered.aws-s3.roots` to workspace TOML `call_roots.aws` (or legacy `brokered.aws.roots`).
- `yolo config unset` now successfully removes any configuration key or table advised by diagnostic hints, without leaving dangling table headers or whitespace lines.
- `yolo config migrate` retains legacy JSONC pack entries with `only` or `exclude` filters and advises manual conversion rather than altering candidate selection.
- Console and documentation resource paths across `config-ref` are colorized consistently with state commands, and tag-to-ANSI formatting tables are consolidated.

### Fixed

- When macOS account-mode provisioning cannot find `yolo` on PATH, yolo reports the staged command directory and next debugging steps rather than misleading permission or disk errors.
- Host management refusals now name unreadable user configuration files instead of reporting the setting as unset.
- The `⚡ Executing:` banner is now printed only after preparation and refresh steps finish rather than before.
- Model list filtering preserves wire IDs and normalizes readable rows before applying filters.

## [0.18.0] - 2026-11-13

API keys now reach only the agents that use them, your own instructions come first in every agent's instructions file, and agents can work with S3 through your own AWS login.

### Added

**API keys reach only the agents that use them.** A key under `[env.secrets]` goes only to the agents whose provider or MCP server needs it. `yolo config secret NAME` moves a key there from `[env]`. See [public and private environment variables](userguide/reference/configuration.md#public-and-private-environment-variables).

**Agents can use S3 through your AWS login.** With `yolo pack add aws-s3`, an agent can list, read, upload and delete objects under the S3 prefixes the project lists in `brokered.aws-s3.roots`, using your host's `aws` login. Each upload or delete asks you first.

**Check a config edit in seconds.** `yolo config check` validates your config files and writes nothing. See [Troubleshooting](userguide/guides/troubleshooting.md).

**A Bedrock API key has its own provider.** Select `bedrock-key` with `yolo -p bedrock-key` or `yolo active-provider claude bedrock-key`. It takes the model list and region you set for `bedrock`. See [Use a Bedrock API key](userguide/guides/providers-and-models.md#use-a-bedrock-api-key-with-the-shipped-provider).

**A project can name each extra GitHub repository.** `yolo request repos lib github.com/acme/lib` lets the project's agents reach that repository under the name `lib`. You can allow writes to it alone with `yolo allow repos.lib.github on_request <capability>`. See [GitHub](userguide/guides/github.md#adding-a-repository-the-project-has-no-remote-for).

**Each setup runs its own jail.** A workspace can run one jail per setup at the same time. `yolo ps` lists every running jail on the machine in one table, and `yolo stop`, `yolo ps` and `yolo stores` take `--setup`.

**Resource limits reach a running jail.** On podman, `yolo config apply` applies changed `resources` limits to a running jail.

**Your own instructions come first.** Each agent's instructions file now starts with your rules and ends with yolo's text, which is a tenth of its old size. The rest of yolo's text is in skills an agent reads when it needs it. If Claude's file grows past the length Claude warns about, the launch says which pack to trim.

**Pi shares the one MCP sign-in.** Pi can use remote MCP servers, and a server set to `sign_in = "once"` reuses the sign-in every jail shares.

### Changed

- A selected provider's key in `[env]` or `env_sources` now stops the launch, and the message names the `yolo config secret` command that moves it. With a JSONC config, run `yolo config migrate` first.
- A name in both `[env]` and `[env.secrets]` stops the launch. Run `yolo config secret NAME --drop` to keep one copy.
- The `bedrock` provider no longer gives agents a Bedrock API key. Select `bedrock-key` for it.
- A project's `[requests.github]` lines now apply to its `origin` remote only, and yolo refuses `requests.github.repos`. Run `yolo config migrate`, which gives each other repository its own table.
- A running jail that an earlier yolo started must stop before this version launches in that workspace. Run `yolo stop`.
- When an agent approves a pull request, yolo now asks you first, even on one the agent opened.
- The `seatbelt-yolo-account` setup no longer shares your Mac's `/tmp`. Run `yolo config set macos_user_shared_tmp true --user` to share it again.
- `yolo check` no longer reports disk usage; run `yolo stores`.

### Fixed

- Podman inside a jail works again when the jail's home holds your own `containers.conf`.
- Inside a podman jail, `podman exec` and `podman healthcheck run` now work in a nested container that runs as a non-root user.
- Installing a newer yolo while a jail runs no longer breaks that jail's git access.
- Pi with a curated GitHub Copilot model list no longer fails every turn.
- A long-running `yolo host` session no longer loses its agent when a newer version installs.
- On a busy machine, a CircleCI command that succeeded is no longer reported as failed.
- `yolo allow circleci on_request all.rerun_workflows` now works.
- `yolo config migrate` now converts a `null` GPU setting to the default it meant.

## [0.17.1] - 2026-11-09

You can paste a clipboard image into the agent, a workspace's agent sessions are much harder to lose, and one MCP sign-in now serves every jail.

### Added

**Paste an image into the agent.** Run `yolo paste` on your host with an image on the clipboard, then paste into the agent: it gets the image as an attachment. Only the pixels reach the jail. See [Paste an Image into the Agent](userguide/guides/image-paste.md).

**Start an agent without the workspace's saved state.** `yolo --fresh-home` runs the setup on a new, empty home and leaves your usual one untouched. `yolo stores` lists each fresh home and the command that deletes it.

**A moved `.yolo` no longer takes your sessions with it.** If the workspace's `.yolo` folder is moved or deleted while a jail runs, yolo copies the agents' homes out before the jail stops and prints the command that restores them. `yolo stores` lists each rescue. `.yolo` now holds a README saying what in it cannot be replaced, and every agent is told its own session lives there.

**One MCP sign-in for every jail.** A user-level MCP server with `sign_in = "once"` reuses the sign-in Claude Code already has, such as its Slack plugin's, and yolo keeps it fresh for every jail on the machine. `yolo host` does not keep it yet, and says so.

**Config changes reach a running jail.** A change to `mise_tools`, MCP or LSP servers, or security settings applies to the next session you open in a running jail, without restarting it.

### Changed

- Each setup now has its own agent home under `.yolo/setups/<setup>/home`. The first launch with no jail running moves your existing `.yolo/home` there and says so.
- yolo's logs for a workspace are now written under `.yolo/logs/`.
- `yolo approve` refuses `--add` and `--remember`. Answer once, use `--for 15m`, or request the push with `yolo request git push <branch>` and approve it with `yolo config apply`.
- The opt-in `guardrails` pack now refuses an `mv` or `rm` that would move or delete the workspace's `.yolo`, except your own files under its `durable/` folder.
- A pack's content for an agent that no selected pack provides is skipped with a notice instead of refusing the launch.
- Pack authors: a pack now declares a provider as `[providers.<id>]`. The old spellings still load, and `yolo pack migrate` rewrites them.

### Fixed

- yolo no longer edits your git ignore files or your mise config as a side effect of another command, and `yolo host` no longer creates a skills link in your workspace.
- The `muse-code` pack launches again.
- `yolo init-user-config` no longer writes a `config.jsonc` beside an existing `config.toml`.
- Links in Pi inside a jail are clickable again in terminals that support them.
- Copying from Pi 1.5 or newer works inside a jail, including the macOS sandbox, through your terminal's clipboard support. `yolo host` is unchanged.
- With both Pi and oh-my-pi selected, each keeps its own sessions.
- On Apple Container, `yolo ps` shows each jail's real state, and a relaunch no longer fails on its own config copy.
- `yolo config migrate` no longer widens a GitHub grant whose repository is written in capitals, or a workflow grant that names no workflow.
- A pack forked from a pack yolo does not ship now finds its base.

### Contributors

Thanks to [Kurt Galiatsatos](https://github.com/kurt-hs) for clickable links and clipboard copying in Pi.

## [0.17.0] - 2026-11-06

You now choose where an agent runs by naming a setup, MCP servers can run remotely, and an agent can check whether a GitHub command would run before it tries.

### Added

**You choose where an agent runs by naming a setup.** A setup names what the agent runs in and the account it runs as, such as `podman-self` (a podman container, as you) or `seatbelt-yolo-account` (the macOS sandbox, as a separate account). Pick one for a single launch with `--setup <name>`, or set a default with `YOLO_SETUP` or `setup` in your user config. `yolo setup list` shows every setup you can pick. See [where agents run](userguide/guides/confinement.md#choosing-a-setup).

**MCP servers can run remotely.** An `mcp_servers` entry can give a `url` instead of a `command`, and agents reach the server over streamable HTTP or SSE, with headers and OAuth client settings. When an agent cannot use a remote server, the launch names it.

**An agent can check a GitHub command before running it.** In a jail, `yolo access` lists the GitHub repositories and permissions the workspace has. Given a `gh` command, it says whether yolo would run it, ask you first, or refuse it, and `--ask` sends you the approval request without running the command. See [GitHub](userguide/guides/github.md#inspecting-before-a-write).

**Agents can read CircleCI.** `yolo pack add circleci` lets an agent read CircleCI runs through your host's `circleci` login, for this workspace's repositories only.

### Changed

- yolo now refuses the `confinement`, `runtime` and `macos_user_mode` config keys, and the refusal names the setup each one meant. Run `yolo config migrate`, or `yolo config set setup <name> --user`.
- yolo refuses the `--at` flag. Use `--setup <name>` instead, or `yolo host` where you passed `--at host`.
- On the host, yolo refuses `YOLO_RUNTIME`. Set `YOLO_SETUP` instead.
- When the selected setup cannot give the network you asked for with `network.mode` or `--network`, such as `bridge` in the macOS sandbox, yolo refuses the launch and names a setup that can.

### Fixed

- On a Mac that is already set up, `yolo yolo-account create` no longer asks for a password or fails. Pass `--recheck` to run the full check anyway.
- When a workspace config turns a loophole off with `enabled: false` but also requests it, `yolo config migrate` now keeps it off.
- The PATH line that `yolo host`, `yolo host apply` and `yolo check` print now starts with `$HOME` instead of your home folder's full path, so the line still works when you copy it into dotfiles you share across machines.

## [0.16.1] - 2026-11-04

Every config that launched on 0.15.1 launches again and means the same, `yolo config migrate` converts all of it, and macos-user runs two workspaces at once.

### Added

**Old configs keep working.** A JSONC config's `loopholes` block grants what it granted on 0.15.1, `enabled: false` keeps a loophole off, and a project can turn one off with `[requests.<pack>] off = true`. `yolo config migrate` now converts every config that launches, and converting one file first never changes what another still-JSONC file means. See [configuration](userguide/reference/configuration.md#change-it-with-a-command).

**Two macos-user workspaces at once.** The yolo account runs a jail per workspace side by side, each with its own temporary and XDG directories. See [macos-user](userguide/guides/macos.md#the-macos-user-backend).

**`yolo history requests`.** The approvals record says how each request was answered, and `yolo wait` names what it leaves out.

### Changed

- `yolo macos-setup`, `macos-teardown`, `macos-fix-permissions` and `macos-unshare` are now `yolo yolo-account create`, `remove`, `share` and `unshare`. The old names are refused with the exact new command to run.
- A config file that is a broken link, a loop, a directory or unreadable is refused in every scope. An `include_if_found` entry in that state is skipped with a notice.

### Fixed

- The jail no longer refuses a config the host accepted.
- `yolo config migrate` no longer widens your user ceiling without asking, and never rewrites a list you wrote.
- A refusal about a loophole's scope names the user config file you actually have, and a project's request names its own file on the approval line.
- A slow approvals store no longer hides an approval from a waiting `git push` or `gh` call.
- macos-user refuses an Apple Container home by name, with the move that clears it, and clears an occupied workspace home safely.
- macos-user keeps unchanged delivered files across relaunches instead of rewriting them.
- When run-as-you refuses Copilot 1.0.93 or later, macos-user names the setups that do run it.

## [0.16.0] - 2026-11-02

Config is TOML changed with commands, and agents reach git and GitHub through your host's login, under grants and approvals you control.

### Added

**Config in TOML, changed with commands.** Project and user configs are TOML files, and JSONC ones are still read; `yolo config migrate` converts them, including a profile a pack declares. `yolo config set`, `add`, `unset` and `why`, `yolo pack add` and `remove`, and `yolo active-provider` replace hand edits. See [configuration](userguide/reference/configuration.md#change-it-with-a-command).

**You set the ceiling; a project asks.** `yolo allow` puts what projects get or may request in your user config, `yolo request` writes a project's ask, and `yolo config apply` approves it. A request outside your ceiling warns, naming the `yolo allow` line that fixes it. See [approvals](userguide/guides/approvals.md#standing-access-the-ceiling-and-the-request).

**Git through your host's credentials.** The `git` pack fetches and pushes with your host's SSH keys or credential helper. Grants let an agent push its own new branches, or branches and tags you name; any other push asks you. See [git](userguide/guides/git.md).

**GitHub writes that need no answer.** Grants let an agent open pull requests and issues and keep writing to them, run a named workflow on the default branch, and approve a held workflow run; other writes ask. See [GitHub](userguide/guides/github.md#what-an-agent-can-run).

**Answer with `yolo approve`; resume with `yolo wait`.** Allow a request once, for a time, or for good. A refusal lists every answer, and `yolo wait` wakes the agent when you give one. See [one action](userguide/guides/approvals.md#one-action-yolo-approve).

**Get notified with `on_request`.** A command in your user config runs for each request, with a short safe headline and a markup-escaped description ready for a notifier. Once the request is answered it gets SIGINT, so `notify-send` closes its own notification, and one you ignore is no failure. See [getting notified](userguide/guides/approvals.md#getting-notified).

**Hand the host a command with `yolo host-run`.** An agent hands you one line to run on your machine and gets its output back. See [host commands](userguide/guides/host-commands.md).

**Jails share your package caches.** With rootless podman on Linux, your npm, pnpm, yarn, pip, uv, Go, cargo and mise download caches are shared with the jail, never config or credentials. See [host-cache aliasing](docs/reference/disk-footprint.md#host-cas-aliasing).

**Jails trust your host's certificate authorities**, including your macOS login keychain's, and the launch names each. See [host CA trust across every jail](docs/reference/provisioner-sets.md#host-ca-trust-across-every-jail).

**Packs can build their own tools** from source, again only when it changes; `yolo pack build` builds ahead, and `programs.overrides` builds from your checkout. See [programs built from a pack's tree](docs/reference/pack-system.md#program-via-pack).

**Run the macOS agent as you (experimental).** With `"macos_user_mode": "self"`, `macos-user` runs the agent as you, with no setup, under a stricter sandbox; tools there find your fonts. See [the macos-user backend](userguide/guides/macos.md#the-macos-user-backend).

- Every jail links `~/ctx` to its mounted folders.
- With `chrome-devtools` selected, a launch that finds no browser says what to install.
- A `mesa` package's drivers reach programs in a GPU-enabled container jail. See [Mesa](userguide/guides/devices-and-gpus.md#mesa-graphics-libraries).

### Changed

- **The GitHub broker grants nothing until you allow reads**: run `yolo allow github read`.
- `yolo loopholes enable` and `disable` are retired for `yolo request` and `yolo allow`; earlier switches still count.
- The `openai-auth` pack is now `codex-auth`: rename it in `packs`.
- A loophole's `default_enabled` is refused: delete it; a loophole runs whenever its pack is selected.
- `cgroup-delegate` is selected in every jail.
- `mcp_presets` is removed: add the `chrome-devtools` pack instead. See [MCP and LSP](userguide/guides/mcp-and-lsp.md#mcp_presets-is-gone).
- A pack's `requires` entry is refused: make it `"kind": "program"`. See [a program with no recipe](docs/reference/pack-system.md#program-needs).
- A from-source install no longer follows its checkout: run `just install` there. See [from-source installs](docs/reference/self-update.md#from-source-installs).

### Fixed

- In a container jail, your `SSL_CERT_FILE` applies to every TLS tool.
- `yolo host apply` removes a file a pack stopped shipping, keeping any you changed.
- On `macos-user`, a dropped pack's skills and files leave the agent's home, and a workspace once run under podman launches.
- Suspending with Ctrl-Z no longer leaves your terminal raw.

### Contributors

Thanks to Kurt Galiatsatos ([@kurt-hs](https://github.com/kurt-hs)) for fixes to running the macOS agent as you, and to the development launcher on macOS.

## [0.15.1] - 2026-10-22

You can keep chosen host settings out of your jails, and run a yolo checkout without replacing your installed command.

### Added

**Keep chosen host settings out of the jail.** With `host_management` unset or `"none"`, list exact settings in your user config under `host_import_exclusions`, such as Claude's `/hooks`, and yolo drops them from what it imports. Your host files are never edited. See `yolo config-ref`.

**Run a checkout without replacing your installed command.** Use `just dev`, or symlink the checkout's development launcher, [`scripts/dev-wrapper.sh`](scripts/dev-wrapper.sh), to any name on your PATH, including `yolo`. Each launch uses the build that matches the checkout. See [development from a checkout](userguide/getting-started.md#other-ways-to-install).

### Changed

- **`YOLO_REPO_ROOT` no longer selects launch sources**, and a launch refuses it. Remove it from your shell configuration; to run a checkout, use `just dev` or [`scripts/dev-wrapper.sh`](scripts/dev-wrapper.sh).

### Fixed

- On macOS (`macos-user`), patched forks and extensions launch again instead of refusing with "did not materialize as the admitted output tree".

## [0.15.0] - 2026-10-19

Jails can apply approved changes live, Pi sessions keep their own profiles, and patches follow upstream branches.

### Added

**Apply eligible changes to a running jail.** `yolo config apply` uses the launch approval gate for live mounts and GitHub scope; it names changes that need a restart. Human-led attaches use the same gate. See [when a change takes effect](userguide/reference/configuration.md#when-a-change-takes-effect).

**Keep each Pi session's profile and settings separate.** In a jail, one session no longer overwrites the profile files another session reads. Pi settings changed during a normal `yolo host -- pi` session are captured for later applies. See [profiles and options](docs/reference/per-session-profiles.md).

**Build patched forks and extensions on `macos-user` and the Mac host floor.** The native `macos-user` path is experimental: a symlinked `.local` sidecar can still make a launch refuse. See [patch series](userguide/guides/patch-series.md).

**Keep patches on an upstream branch.** Set `patch_branch` to have yolo merge upstream changes and name conflicts. Offline, `yolo pack series check` uses its recorded verdict; `--online` checks a disposable copy. See [patch series](userguide/guides/patch-series.md#keep-your-patches-on-a-branch).

**The GitHub broker accepts wildcard scopes** such as `*/*`, `OWNER/*` and `*/REPO`, still read-only. See [GitHub](userguide/guides/github.md#every-repository-or-every-repository-of-one-owner).

Troubleshooting now explains how to identify and recover from a launch without internet. See [troubleshooting](userguide/guides/troubleshooting.md).

**See slow launch steps with `--timing`** on every backend, including boot and builds. See [timing spans](docs/reference/perf-logging.md).

**Skip a mount a setup cannot deliver** by setting `"optional": true`. See [settings per setup](userguide/reference/settings-per-setup.md#workspace-mounts-and-host-files).

**Pi model rows retain unstated catalog facts; `null` removes a fact, and `wire_id` lets a model appear under two context-window ids.** Company lists that only add models appear after Claude Code's own. See `yolo config-ref` and [`wire_id`](docs/reference/providers.md#wire-id).

**Recover from a broken patched build.** Errors name commands that start anyway. See [patch series](userguide/guides/patch-series.md#when-a-build-breaks).

### Changed

- **`yolo host -- <command>` now requires an explicit ownership choice.** Set `"host_management": "own"` in your user config to run host commands. Inspection and read-only configuration remain available without it.
- `yolo --version` names the commit in each build.
- A model list without `only` lets you use models you type, including in Pi child agents.
- `YOLO_PI_SUBAGENTS_MODEL_SETTINGS` is removed. To pass that flag to Pi, declare [`launch_computed`](docs/reference/pack-system.md#launch_computed) in a pack that forks `pi`.
- Claude keeps your `/model` choice and its tier when you switch providers.
- **macOS (`macos-user`) launches no longer ask for a password.** Run `yolo macos-setup` once after upgrading. See [the macOS guide](userguide/guides/macos.md).
- **Each jail runs its own credential services** for Claude, OpenAI and AWS. Launches refresh a nearly expired Claude login and restart a crashed service. After older jails end, stop the host-wide service with `yolo host-daemon stop --host-wide <name>`. See [host services](userguide/guides/host-services.md).
- **A newer agent, tool or patched build that fails to install now stops the launch**, naming the command that runs what you have. Offline, yolo starts what is installed.

### Fixed

- macOS (`macos-user`) launches no longer leave packs behind; `yolo prune --apply` removes old copies. Unchanged relaunches reuse skills, extensions and nix.
- Pi sends OpenRouter routing on your providers, warns about unused pins and keeps extension-registered models unless the profile enforces a list.
- On Apple Container, an expired-login check points network symptoms at the jail's network, not the Claude broker; a damaged shared Claude login names `/login` as the fix.
- An offline patch fetch retries. A series applies when upstream releases a compatible version; rebased exports work across Git versions and settings.
- `yolo check` and launch warnings name a `subagents` model or `modelScope` pattern that matches no model, including when Pi's selected model is outside its child scope.
- With `agent_updates` off, a patched fork or extension keeps its good build when a newer one fails.
- A config refusal in a jail names the host file that set the key.
- A cached fork launch on Linux restores a stale executable link from the admitted build.

## [0.14.0] - 2026-10-15

Your environment prepares builds between launches, checks them fresh when you ask, and records
what each launch did.

### Added

**Daemon logs you can reconstruct a request from.** Daemon lines carry millisecond timestamps, and
the wire bridge and credential adapters log each request's outcome, timing and caller.
See [the daemon log](docs/reference/wire-bridge.md#the-daemon-log).

**Launch logs that explain a launch.** Each launch log records your command, profile sources,
changes since the last launch and slow steps, and build-jail logs are kept.
See [the launch records](docs/reference/report-tiers.md#archaeology-records).

**Fresh builds on demand with `--update`.** `yolo --update` and `yolo host --update` check this
launch's build inputs, reusing unchanged good builds.
See [explicit update](docs/design/launch-update-preparation.md#explicit-update-and-launch-materialization).

**Prepare builds for a later launch.** Set a pack's `agent_updates` entry to `"next-launch"` and
updates are prepared while you work; `yolo pack prepare` manages the worker.
See [launch preparation](docs/design/launch-update-preparation.md).

**Packs can remove list entries.** A `config-list` contribution now takes `remove`, which deletes
matching entries without restating the array, and `profile`, which applies it only under that
profile. See [`config-list`](docs/reference/pack-system.md#adding-entries-to-an-array-config-list).

**Git skips optional index refreshes with `guardrails`.** Commands like `git status` no longer take
the index lock; set `GIT_OPTIONAL_LOCKS=1` to opt back in.
See [guardrails](packs/guardrails/README.md).

**See how far a patch series has fallen behind.** `yolo pack status` and the launch's fork line name
the releases newer than the series' base.
See [Follow an upstream with a patch series](userguide/guides/patch-series.md#rebase-the-series).

**`yolo stop --force` ends a jail that will not end.**

**Declare what a profile's subagents run on.** A profile's `subagents` names the `default` and
per-role models for pi's child agents.
See [profiles and options](docs/reference/providers.md#profiles-and-options).

**Meta's Muse Code CLI as a pack.** Add `muse-code` to `packs` and run `yolo -- muse`; one login
covers every jail on the machine.
See [choosing your packs](userguide/guides/packs-and-skills.md#choose-your-packs).

### Changed

**`yolo stop` waits for teardown, up to about two minutes,** streaming its progress; `--force` ends
it now.

**Agent packs no longer bring the Bedrock and OpenAI-subscription packs with them.** Add `bedrock`
or `openai-auth` to `packs` if you use their profiles; a launch that needs one names it.

**Repeat launches with the same packages skip the rebuild.**
See [image staging](docs/reference/image-staging-vs-baking.md).

**`yolo pack rebase` is removed.** A conflict now prints the git commands to rebase the series
yourself or with an agent.
See [Rebase the series](userguide/guides/patch-series.md#rebase-the-series).

### Fixed

- A launch skips a patch upstream already contains, even one upstream edited again, instead of
  stopping at a conflict.
- A Bedrock setting captured during a session no longer overrides Claude Code on its subscription
  profile.
- Quitting a jail no longer waits for its patched-extension copies to be deleted.
- Claude always uses its profile's provider, even from another Claude shell or with Bedrock or
  gateway settings in the environment.
- Keeper teardown completes even when the runtime already stopped the jail.
- Apple Container stops wait when its jail listing lags instead of assuming the jail is gone.
- With a profile active, pi no longer starts with an outside provider or saves it as default.
- A profile's `model` may use one of your provider's aliases; an unknown alias stops the launch with
  the declared ids.

## [0.13.0] - 2026-10-09

Pi keeps to the active profile set, Nix builds made in a jail survive host garbage collection,
and a patch series that no longer applies stops the launch instead of running an old build.

### Added

**Nix builds in a jail survive host garbage collection.** A `result` link, profile or nix-direnv
cache made in a podman jail is kept for a week after its last build; `yolo nix-roots` lists and
releases them.
See [In-jail Nix roots](docs/reference/in-jail-nix-roots.md).

**Pi keeps to the active profile set.** With a profile set active, Pi refuses and hides every provider
outside it, saved logins included, and names the set to relaunch with. See [the provider policy](docs/reference/simultaneous-auth-and-pack-isolation.md#accepted-provider-use-policy).

**Pi reaches Bedrock through the wire bridge.** On the `bedrock-bridge` profile, with a Bedrock
model list, Pi speaks Bedrock's own API through the bridge, which signs each request. See [the wire bridge](docs/reference/wire-bridge.md#converse-on-a-via-route).

**OpenRouter routing per model.** A model entry can carry `openrouter_routing`, sent as
OpenRouter's `provider` field, and `base` to inherit a pi catalog row for a variant id.
See [Per-model OpenRouter routing](docs/reference/providers.md#per-model-openrouter-routing).

**The Mac's unified log in a `macos-user` jail.** Select the `macos-log` pack and turn its
loophole on, and `yolo-log` reads your Mac's log, by default only the sandbox's own entries.
See [the `macos-log` pack](packs/macos-log/README.md).

**Built extensions update in the background.** With `"agent_updates": { "pi": "next-launch" }`,
pi extensions yolo builds no longer hold up a podman launch.
See [the packs guide](userguide/guides/packs-and-skills.md#keep-agents-and-packs-up-to-date).

**Clearer checks and disclosures.** `yolo check` names a model list that leaves a program
with no usable model. A launch names a fork's build line by a short digest, which
`yolo pack status <pack>/<name>` prints in full. See [the CLI reference](userguide/reference/cli-reference.md#packs).

**Colored `yolo config` help** on a terminal; piped output and `NO_COLOR` stay plain.

### Changed

**A patch series that no longer applies stops the launch.** A launch, `yolo host` and
`yolo host apply --assert` stop with one error naming the patch, its conflict and the fix.
Put `YOLO_ALLOW_PATCH_FAILURES=1` in front of the command to run your last good build once.
See [When your patches stop applying](userguide/guides/patch-series.md#when-your-patches-stop-applying).

**`yolo host` installs every declared program.** `yolo host -- <command>` installs your selected
packs' programs first, as a jail does, and never falls back to a copy on your PATH. Keep your own copy
with `"host_floor": {"<pack>": false}` in your user config. See [host readiness](docs/reference/host-agent-environment.md#the-host-readiness-act).

- A `shared_credentials` or `shared_directory` hook whose `at` is not a machine-scope `state` of its pack is refused: declare that path as one.
- `macos_log` is refused: delete it and select the `macos-log` pack ([how](packs/macos-log/README.md#turning-it-on)).

### Fixed

- A patched program whose current build fails can run its last good build for one launch with `YOLO_USE_CACHED_GOOD=<pack>/<program>` ([how](userguide/guides/patch-series.md#when-a-build-fails)).
- A host service that refuses its settings stops the launch at once with its cause and fix, and Bedrock's names invalid profile settings without printing their values.
- Cache cleanup no longer deletes login tokens or lock files, and stops at its time limit.
- The GitHub broker keeps working when the host's `gh` updates.
- `uvx yolo-jail` now runs yolo.
- Leaving `yolo-serial pty` or `monitor`, or `yolo-journalctl -f`, releases the host device or process at once.
- Ctrl-C during startup extension builds stops the compilers promptly, and a provider-only Pi profile no longer fails at startup.
- A profile's config overlay applies for any member of the active set, not only the first.
- With `workspace_readonly`, the agent asks you to apply config changes instead of failing.
- An MCP server dropped for an unset `requires_env` variable now names that variable.
- An AMD GPU in `mode: "cdi"` without a CDI spec starts the jail without the GPU and names the fix.
- A second terminal on a running jail opens faster and no longer repeats the durable-dir line.
- A pack declaring one `state` path at both scopes is refused by name, not with a duplicate-mount error.

## [0.12.1] - 2026-10-06

Homebrew installations build in place, nested Podman jails inherit Bedrock access, and macos-user
prepares programs before launch.

### Added

**Bedrock in a nested jail.** A podman jail launched from inside a jail now reaches Bedrock with
the launching jail's own credentials and region, narrowed by the host and never wider, instead of
failing to start its AWS service. See
[agent-credentials.md](docs/reference/agent-credentials.md#a-nested-jail-uses-its-launching-jails-pointer).

**Choose how yolo installs an agent.** A `provisioners` list in your user config ranks your package
managers above a pack's own installer, so `"host": ["brew"]` gets claude from Homebrew at the host.
See [Confinement](userguide/guides/confinement.md).

**Programs ready on macos-user.** A selected pack's missing program is installed before your
command runs; a failed install stops the launch unless you set
`YOLO_ALLOW_MISSING_PROGRAMS=1`. See
[macos-user provisioning](docs/reference/macos-user-provisioning.md).

### Fixed

- Fixed Nix builds and checks failing because Homebrew's Git repository ignores the installed bundle; no manual flake copy or persistent `YOLO_REPO_ROOT` override is needed.
- Terminating a macos-user launch during setup now reliably reaches a provisioning command that is starting.

## [0.12.0] - 2026-10-06

Packs can carry your patches onto an upstream program, `yolo host` and macos-user do most of what
a jail does, and Bedrock launches use your region's own model list.

### Added

**Patch series.** A pack can name an upstream program or pi extension and your patches to it, and
yolo builds them onto each new release they fit, keeping the last good build when one conflicts.
`yolo pack rebase` and `yolo pack series check` keep a series applying, from a jail too. See
[Follow an upstream with a patch series](userguide/guides/patch-series.md).

**Pi extensions built once per machine.** Extensions a pack names are built on the host and shared
read-only. `"agent_updates": { "pi": "next-launch" }` runs pi's update while you work. See
[Build a pi extension as it is](userguide/guides/patch-series.md#build-a-pi-extension-as-it-is).

**More of the jail at `yolo host`.** `yolo host --` applies your blocked tools, links a
repository's skills and runs a local pack's services. See
[Your own machine](userguide/guides/confinement.md#your-own-machine).

**macos-user catches up.** Port remaps, `host_files` folders, `cache_relocations`, serial ports,
`resources` and `yolo config drift` work there, and `"confinement": "guest"` needs no `runtime`
key. See [each setting on each setup](userguide/reference/settings-per-setup.md).

**Bedrock's own model list.** Where nothing else lists Bedrock models, yolo reads your region's
list, so Copilot offers it and starts on a model Bedrock serves. See
[the providers yolo ships](userguide/guides/providers-and-models.md#the-providers-yolo-ships).

**Chrome DevTools as a pack.** `"chrome-devtools"` in `packs` gives your agent a browser at
`yolo host` and on macos-user too. See
[MCP configuration](docs/reference/mcp-configuration.md#the-chrome-devtools-pack).

**Unused tool versions cleaned up.** On Linux, a launch offers to remove mise tool versions no jail
has used for 30 days. See [Storage](userguide/guides/storage.md#see-and-reclaim-disk).

### Changed

- `host_management` defaults to `"none"` and refuses `"assert"`: set `"own"` to keep
  `yolo host apply` writing your agents' config.
- A jail installs every program its packs declare, patched builds included, before your command,
  and stops if one is missing: `YOLO_ALLOW_MISSING_PROGRAMS=1` starts it anyway.
- Copilot comes from GitHub's installer and updates itself: to freeze it, set `agent_updates` false
  for it and `COPILOT_AUTO_UPDATE=false` in `env_sources`.
- On a Mac, `yolo host -- copilot` runs your own copilot: `brew install --cask copilot-cli`.
- pi's extensions are per project: delete the old shared folder a launch names.
- A host-wide service an older yolo started, such as `aws-auth`, stops a launch: run the
  `yolo host-daemon restart` it names.
- yolo ships no Bedrock model list: name a model in a profile's `model` or
  `providers.bedrock.models`.
- Claude Code on `-p bedrock-bridge` uses its own Bedrock mode: name another maker's model in the
  profile's `model`.
- pi, oh-omp and opencode use their own model list for a provider they build in, such as zai or
  openrouter: pick models in the agent, or rename the provider to keep the wire bridge.
- `brokered.github.workspaces` stops a launch: move its repositories to each project's
  `yolo-jail.local.jsonc` as `brokered.github.repos`.
- `yolo host apply` refuses in a jail, and `yolo host --` refuses an unmet `required_capabilities`
  and honors `guardrails` (`YOLO_BYPASS_SHIMS=1` bypasses).
- `yolo-ps --tree` shows allowlisted processes' descendants: narrow `visible` to see less.
- On macos-user, a profile beats `env_sources`; port remaps listen on every interface (write
  `127.0.0.1:8000:3000`); a launch stops while another project's session runs; `macos_log: "off"`
  hides the log (use `"user"`); an unusable host service stops the launch
  (`YOLO_ALLOW_UNREACHABLE_SERVICES=1`); and `host_files` refuses `~/.zshrc` (use `~/.zshenv`).

### Fixed

- Pi starts faster after a jail restart, and an agent's `--version` answers at once.
- Piping an agent, as in `claude -p … | jq`, no longer passes on its install log.
- A Ctrl-C as a terminal's session starts no longer leaves its command running.
- After a `/login`, Claude no longer keeps the old login's permissions or expiry.
- On Apple Container, two projects' jails can run at once, and `yolo stop` works.
- A launch no longer hangs when nix prints a very long line.
- Stopping a host service that was not running no longer stops the Claude OAuth broker.
- On rootless podman, capturing an installer agent such as Codex or Copilot no longer fails and leaves
  files you cannot delete.
- A fork's build no longer gets a copy of your config, your MCP servers' settings or your own
  `mise_tools`.
- A jail's `gh` runs `--jq` and `--template`, and can no longer reach past the project.

## [0.11.1] - 2026-10-02

`yolo host` runs yolo's own copy of your agents, a jail now ends with its last terminal, and agent
updates no longer hang a launch.

### Added

**Your agents at the host.** `yolo host -- <agent>` runs yolo's own, current copy where it can
(`"host_floor": false` opts out), and `yolo host apply` writes your MCP servers, providers and
model into its config. See
[yolo's own copy of your agents](userguide/guides/confinement.md#yolos-own-copy-of-your-agents).

**`gh` without a token.** The `github` pack runs `gh` for the jail through your login, read-only
and only on the project's repositories. Turn it on per project with
`yolo loopholes enable github-broker`; `enable` and `disable` now switch any loophole for one
project. See [GitHub](userguide/guides/github.md).

**More agents, more providers.** `-p bedrock` sets up codex, opencode and pi, `-p codex` runs
opencode on ChatGPT, and pi, opencode and oh-omp mix providers (`-p pi=zai,openrouter`). On
macos-user, `-p bedrock` and profiles that need the wire bridge, such as `-p cerebras -- claude`,
now work.

**Choose each provider's models.** A pack's `models` entry adds to a provider's model list or
narrows it, and agents that allow it, Claude Code included, offer only that list. See
[a company's model list](userguide/guides/providers-and-models.md#model-menus-and-a-companys-model-list).

**Agent scratch space that survives a restart.** Every jail has `$YOLO_DURABLE_DIR`, a folder for an
agent's own files that yolo never deletes. It isn't part of your project, and you never need to
look in it.

**Read-write mounts.** A `mounts` entry in your user config can be read-write:
`{"host": "~/scratch", "mode": "rw"}`.

**herdr shows a jailed agent.** [herdr](https://herdr.dev)'s sidebar shows a `yolo -- <agent>`
working, blocked or done, and a split pane's border reads `🔒 JAIL <project>`;
`YOLO_NO_HERDR=1` turns it off. Contributed by Kurt Galiatsatos
([@kurt-hs](https://github.com/kurt-hs)).

**Your own fork of an agent.** A small pack names your fork and its build command. Its first launch
pins it, and yolo builds that commit once for every workspace. See
[Run your own fork](userguide/guides/packs-and-skills.md#run-your-own-fork-of-a-program).

### Changed

- Each terminal's agent ends with its terminal, and a jail with its last one or `yolo stop`.
- `use_profiles` is now `profile` (the refusal shows the rewrite), and a profile name may not hold
  a comma.
- Later packs in `packs` now win: list yours after the shipped pack it overrides.
- Credentials go only to agents: `yolo host -p` and `yolo host env -p` refuse a command that isn't
  an agent (use `--with-credentials`), and a jail's shell gets no AWS credentials.
- A pi, opencode or Codex key only in your shell stops a jail launch: put it in `env_sources`.
- A project config may not set a provider's `api_key_env_name` or `endpoints`, or remove a
  provider: use your user config.
- A Bedrock launch with no region is refused: set `providers.bedrock.region` or your AWS
  profile's region.
- Two packs shipping one skill name stop the launch: rename one, or set
  `"skills_tier": "namespaced"` in one pack's `pack.json`. A `supersedes` nothing serves stops it
  too: fix or delete the claim, or remove that pack.
- A namespaced pack's skills are `/<pack>:<skill>` in a jail too, as at your host: call them by
  that name.
- A pack's `install_hints` may hold only package names before its first ` && `: move anything
  else after it.
- pi reads yolo's MCP servers itself: remove `pi-mcp-adapter` if you added it for them.
- pi on `-p codex` runs only yolo's models there, `pi --model` included: add one to
  `providers.openai-codex.models`, or set `"enforce_models": false` on your profile.
- pi's subagents run only your profile's provider's models: add a provider to pi's set
  (`-p pi=zai,openrouter`) to give them its models.
- GPT-6.1 Sol replaces GPT-6 Sol on `-p codex`: pick again if you chose it.
- `yolo host` refuses `codex agents`, and yolo turns Codex's background copy off.
- Two mounts at one path fail `yolo check`: give one another `at`. On macos-user, a mount from
  inside a home stops the launch: copy the folder under `/Users/Shared/yolo`, or remove the mount.
- `yolo pack ls`, `install`, `update` and `status` take no argument: run them bare.

### Fixed

- A launch no longer hangs on an agent's update, or on a timed-out helper's leftover process.
- A value you set, such as `ANTHROPIC_MODEL=x claude`, beats the profile's again, and pi's
  subagents start on your profile's model.
- `yolo check`'s Nix advice fits Determinate and upstream Nix, and `check`, `check-deps`,
  `capture` and `host apply`'s wrappers step name the fix for each problem.
- Rootless Podman on stock Ubuntu 26.04 works again, a Claude login on a Mac no longer needs
  repeating after it refreshes, and git on macos-user no longer refuses your project for "dubious
  ownership".
- A project can't reach your machine through a loophole path with a space or a `.json` project
  config, and `workspace_readonly` locks `yolo-jail.json`.
- A git pack can't copy your machine's files into the jail through a symlink in its address.
- The "runs pack code on your machine" list skips switched-off loopholes.
- `yolo host apply` no longer empties Claude Code's `permissions.additionalDirectories`: add your
  folders back once.
- `--network` overrides the project's `network.mode`.
- `yolo pack update --help` no longer runs the update, and neither it nor `yolo host apply`
  reports a failed run as a success.
- A Ctrl-C while a podman or Apple Container launch builds or waits at a prompt no longer leaves
  your tab in the jail's colors.

### Contributors

Thanks to Kurt Galiatsatos ([@kurt-hs](https://github.com/kurt-hs)) for herdr support (above), and
for fixes to tests that failed on a Mac with Homebrew or in a full parallel run.

## [0.11.0] - 2026-09-28

Claude can use Bedrock through your AWS SSO login, `yolo update` keeps yolo current, and a
provider's key now reaches only the agent that selected it.

### Added

**`yolo update` keeps yolo current.** It updates a Homebrew or from-source install and tells any
other install what to run. A daily check prints a line when a release is waiting;
`"update_check": false` in your user config stops it. See
[Self-update](docs/reference/self-update.md).

**Bedrock from your SSO login.** The `aws-auth` pack turns a host `aws sso login` into a
short-lived credential for a role you name, so the jail holds no AWS key. Set it up from
[its README](packs/aws-auth/README.md), then run `yolo -p bedrock -- claude`.

**Repository skills reach every agent.** Skills a repository commits for one agent, such as
`.claude/skills/`, now reach every agent in the jail. See
[the workspace layer](docs/reference/agent-briefings.md#the-workspace-layer).

**An agent footer.** Each agent's status line shows who is billed and whether it runs in a jail
or on your host.

**Lower disk priority.** On Linux, `"resources": {"io": "low"}` or `"idle"` lowers a podman
jail's disk priority where the disk's scheduler honors it, so builds stop stalling your desktop.
See [resources per setup](userguide/reference/settings-per-setup.md#resources-devices-and-networking).

**A user guide.** Read it at [docs.yolo-jail.mschulkind.dev](https://docs.yolo-jail.mschulkind.dev).

### Changed

- **A provider's key reaches only the agent that selected it**, and a variable set on an agent's
  command line no longer overrides its profile. Give a script a key with
  `yolo host --with-credentials <provider> -- <command>`. See
  [the credential gate](docs/reference/providers.md#the-credential-gate).
- **Host wrappers sync your host config without asking**, and are on whenever `host_management`
  is `"own"`. Opt out in your user config with `"host_apply_on_launch": false` or
  `"host_wrappers": false`.
- **Pack briefings come only from `briefing/`.** Move a pack's root briefing file to
  `briefing/<pack>.md`.
- **`lsp_servers` installs nothing.** Install language servers through `mise_tools` or `packages`.
- **Git packs are fetched at launch**, so a branch pin follows its branch. Pin a tag or commit.
- **A running jail keeps the packs it started with**, and refuses a profile it cannot serve unless
  you confirm a restart. `yolo stop`, then launch, to pick up a change.
- **The `codex` profiles offer GPT-6, not GPT-5.** Add a model under
  `providers.openai-codex.models` to keep it.
- **Refused, each naming what to do instead:** a provider's bare `base_url` (write
  `endpoints.<protocol>.base_url`), the `claude_plugins` hook, `yolo host wrappers enable|disable`,
  `yolo host apply --shell-init`, and two `host_files` entries for one destination. An unknown flag
  exits 2 instead of being ignored.
- A launch whose agent cannot speak its provider's protocol is refused, and `yolo check` predicts
  it.
- `writable_home_dirs` and `host_files` refuse every selected pack's directories, shipped or not,
  and no others.
- Ctrl-C interrupts what runs in the jail instead of ending your session.
- On macos-user, an agent can no longer read other processes' command lines or the system
  keychains, and may use `ioctl` only on terminals.

### Fixed

- **Security:** any process on your machine could use yolo's ChatGPT sign-in, Claude login
  refresh or wire bridge when a jail shared your host's network, on macos-user, or under
  `yolo host`. Each now requires a credential yolo gives your agents.
- **Security:** an agent could make the next launch or `yolo prune` write outside the jail through
  a symbolic link, or on macos-user rewrite the skills and briefing yolo delivers.
- **Security:** a provider key could be sent to `api.anthropic.com`, a new workspace's Claude login
  carried other workspaces' projects and MCP servers, and Apple Container older than 1.1.0 mounted
  a `host_files` directory writable.
- On macos-user, every launch with the pi, omp, agy or opencode pack deleted that agent's settings,
  sign-in and sessions.
- `nix-collect-garbage` could delete the tools of a Linux jail running for over a week.
- On a Mac with Podman, a folder your Podman machine does not share made a jail fail with a bare
  `statfs` error. yolo now names the folder.
- Claude Code could stop with `api_request_oauth_refresh_exhausted`.
- `yolo host apply --assert` dropped your own `env` variables from `~/.claude/settings.json`, and
  took over `~/.claude/skills/synced/`, so Claude Code's next sync lost your edits.

### Contributors

Thanks to Kurt Galiatsatos ([@kurt-hs](https://github.com/kurt-hs)) for `yolo update`.

## 0.10.x

_0.10.0, September 2026._

Agents can use local and gateway models. The `llamacpp` pack points them at a llama.cpp server on
your host, `kilo` and `openrouter` add gateway providers, and `zai` gained the Z.ai coding plan. A
provider on your host's loopback is reachable from the jail.

### Changed

- A launch from your home directory, `~/.config/yolo-jail` or `~/.local/share/yolo-jail`, or from
  a directory containing one, is refused. Launch from a project directory.
- A launch whose `required_capabilities` no selected pack satisfies is refused, and `yolo check`
  predicts it.

## 0.9.x

_0.9.0, September 2026._

`yolo host` runs an agent on your own machine, and `yolo host apply` writes your packs' config,
skills and briefing there. Providers and profiles arrived, picked with `-p`.

### Changed

- Run `yolo broker restart` once after upgrading, or Claude's token refreshes fail.
- Host services, audio included, are packs you select and enable. Move the top-level `journal` and
  `host_processes` keys under `loopholes.journal` and `loopholes.host-processes`.
- yolo updates agent CLIs as you run them, at most hourly; `agent_updates: false` freezes them.
- `grep -r` and `find` are no longer blocked; the `guardrails` pack blocks them.
- `yolo host` reads only your user config. Move host-launch `env_sources` and `providers` there.
- The jail keeps its own `node_modules`; install packages there too.
- Without a terminal, a changed workspace config refuses the launch; pass
  `--accept-config-changes` in CI.
- `yolo run --new` and `yolo apply --host` are refused; use `yolo stop` and `yolo host apply`.

## 0.8.x

_0.8.0, August 2026._

Agents became packs. The `packs` key selects them by name, and an empty config gives a jail with no
coding agent. `yolo pack` creates, lints and installs packs, including git-hosted ones. Google's
Antigravity CLI (`agy`) arrived, and `host_files` brings named host files into the jail.

### Changed

- The `agents` key is refused. List agents in `packs` instead.
- Your git identity comes from your host and is read-only in the jail. Set it on the host.
- The Gemini CLI agent was removed.

### Contributors

Thanks to Dong ([@liudonggalaxy](https://github.com/liudonggalaxy)) for faster mise workspace
trust and a non-fatal optional install, Georgi Popov
([@georgipopovhs](https://github.com/georgipopovhs)) for an image reload fix, and Svet
([@neykov](https://github.com/neykov)) for macOS Podman checks in `yolo check`.

## 0.7.x

_0.7.0 – 0.7.1, July 2026._

yolo stopped being a Python package and became one Go binary. Install it with `brew install` from
the project's tap, a platform archive from a release, or the PyPI wheel, which now wraps the Go
binary. On a Mac, the jail image builds through a published Linux builder container, with no Linux
machine to set up.

## 0.6.x

_0.6.0, July 2026._

OpenAI Codex joined the agents you can choose from. The `macos-user` backend arrived: a dedicated
macOS account confined by Seatbelt, with no VM.

## 0.5.x

_0.5.0, July 2026._

AMD GPUs pass through with ROCm, and video decoding with `gpu.vaapi`. `yolo-jail.local.jsonc`
layers untracked overrides over a workspace config, MCP servers take their own `env`, and the audio
loophole bridges PipeWire and ALSA as well as PulseAudio. Ctrl-Z in a jail drops you back to the
host shell.

### Changed

- `env_sources`, an ordered list of files and values, replaced the `env` key. Move your variables
  there.
- Docker is no longer a runtime. Use podman or Apple Container.
- Language servers are opt-in. List the ones you want in `lsp_servers`.

### Contributors

Thanks to Kurt Galiatsatos ([@kurt-hs](https://github.com/kurt-hs)) for macOS Podman image builds
that need less from a Linux builder, and for keeping agents in a jail from modifying yolo's own
code.

## 0.4.x

_0.4.0 – 0.4.3, April to May 2026._

macOS became a supported host, with Podman Machine, Apple Container or Docker, which 0.5 removed.
Loopholes arrived, each a host service a jail may use, such as the Claude OAuth broker, which
serializes token refreshes across jails. `yolo prune` reclaims disk, dry-run by default, and
`kvm: true` passes `/dev/kvm` through.

### Contributors

Thanks to Toan Vuong ([@Toad2186](https://github.com/Toad2186)) for an Apple Container fix and the
NixOS builder documentation, and to Georgi Yanchev
([@georgi-yanchev](https://github.com/georgi-yanchev)) for Apple Container startup and `yolo check`
fixes.

## 0.3.x

_0.3.0 – 0.3.1, April 2026._

Containers got readable names, and a jail can run inside another jail. Jails starting at once
stopped racing on shared state, and Claude's login works in a jail with a read-only home.

## 0.2.x

_0.2.0, April 2026._

NVIDIA GPUs pass through to the jail, and `yolo check` verifies the driver setup. `resources` sets
a jail's memory, CPU and process limits. Claude Code is supported, with a separate history per jail.

## 0.1.x

_0.1.0, March 2026._

The first public release: a container jail in which Copilot and Gemini run in YOLO mode with no
access to your SSH keys, git identity or cloud credentials, configured by
`yolo-jail.jsonc`. Blocked tools explain themselves and suggest what to use
instead.
