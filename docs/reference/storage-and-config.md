---
status: current
verified: 2026-09-24
verified_commit: f491d192
covers:
  - internal/paths/
  - internal/config/load.go
  - internal/config/workspacefile.go
  - internal/config/assembled.go
  - internal/config/drift.go
  - internal/config/snapshot.go
  - internal/config/packs.go
  - internal/storage/ensure.go
  - internal/packsrc/store.go
  - internal/cli/run/flock.go
  - internal/provision/provision.go
  - internal/entrypoint/identity.go
  - internal/entrypoint/bootlog.go
  - integration/harness_test.go
tags: [storage, config, scopes, identity, locks, state]
summary: "Where yolo's bytes live and who owns them: the three config scopes and how they merge, the machine-wide storage tree, the per-workspace state dir, the config-ownership principle that governs everything yolo generates inside a jail, git identity, and which shared paths carry no lock."
---

# Storage, config scopes and identity

**Status:** CURRENT as of 2026-09-24; the commit it was checked against is the `verified_commit` field in this file's front matter. The `home/` and `agents/` entries and the `.yolo/home/` description were updated 2026-09-25 for the per-jail home skeleton ([`jail-home.md`](jail-home.md#why-the-home-root-is-a-read-only-skeleton-with-symlink-hatches)).

Every durable byte yolo writes lands in one of three places, and which one is a
consequence of a single question: **is this state one truth per machine, one per
workspace, or one per jail?** This document is the map — the config scopes and their merge
order, the machine-wide storage tree, the per-workspace state dir, and the ownership rules
that decide who may write what. How those paths become `/home/agent` is
[`jail-home.md`](jail-home.md).

| Component | Lives in |
| :--- | :--- |
| Every storage path, and the one-writer rule for deriving them | `internal/paths` (`GlobalStorage`, `GlobalStorageUnder`, `WorkspaceStateDir`, `WorkspaceHomeState`) |
| Config load, merge, includes | `internal/config` (`MergeConfig`, `LoadJSONCWithIncludes`, `LoadConfig`) |
| The assembled config and the frozen boot baseline | `internal/config` (`WorkspaceAssembledConfigPath`, `WorkspaceConfigBootPath`) |
| Approval snapshots | `internal/config` (`snapshot.go`), `paths.ApprovalsDir` |
| Pack selection's scope rule | `internal/config` (`LoadPacks`) |
| Pack address resolution, and the staged-tree fallback | `internal/packsrc` (`Store.Resolve`, `Resolved.StagedFrom`, `Store.Getenv`) |
| Machine store construction and layout migration | `internal/storage` (`EnsureGlobalStorage`, `MigrateStorageLayout`) |
| The per-jail home skeleton (podman) | `internal/cli/run` (`buildHomeSkeleton`), `internal/paths` (`HomeSkeletonRoot`) |
| The launch lock | `internal/cli/run` (`flock.go`) |
| Git identity composition | `internal/cli/run` (`gitIdentityMountArgs`, `composeGitconfig`), `internal/entrypoint` (`configureGit`, darwin only) |
| Boot and provisioning logs | `internal/entrypoint` (`bootlog.go`), `internal/provision` (`StartupLog`) |

**Reads with:** [`jail-home.md`](jail-home.md) (how these paths are mounted into a jail),
[`pack-system.md`](pack-system.md) (a pack's own config surfaces, and `packs` selection),
[`config-safety.md`](config-safety.md) (the approval flow),
[`image-staging-vs-baking.md`](image-staging-vs-baking.md) (the image and package caches
under `build/`). **`yolo config-ref` is the authority for config keys** — this document
describes scopes and ownership, never the key list.

---

## Principles

**One truth per fact, at exactly one scope.** Nothing is stored twice at two scopes with a
reconciliation rule; a fact is machine-wide, per-workspace, or per-jail, and the choice is
made once.

**A path is derived in one place.** `internal/paths` owns every storage path. A caller that
has *already resolved a home* must pass it in (`GlobalStorageUnder`, `WrapDirUnder`,
`CapturesDirUnder`) rather than re-deriving from `$HOME` — the two differ the moment
anything renders into a home it was handed, and re-deriving silently writes into the
invoking user's real state dir.

**The workspace tree belongs to the operating agent.** `/workspace` is bind-mounted from
the host and yolo leaves it alone. The only exceptions are narrow, enumerated
isolation-boundary shadows.

**Config ownership: yolo composes generated config into the jail USER scope only.** Stated
in full below — it is the rule that constrains every generated file in a jail.

## The config scopes

Five sources, merged in order, later overriding earlier:

| Scope | File | What may live here |
| :--- | :--- | :--- |
| User | `~/.config/yolo-jail/config.toml` (legacy `config.jsonc`) | anything, including every install-shaped key |
| Workspace | `<workspace>/yolo-jail.toml` (legacy `yolo-jail.jsonc`) | the repo's own needs; committed |
| Workspace-local | `<workspace>/yolo-jail.local.toml` (legacy `yolo-jail.local.jsonc`) | per-machine tweaks; kept out of version control |
| Per-workspace file | `~/.config/yolo-jail/workspaces/<folder>-<hash>.jsonc` | loophole switches an older yolo wrote for that one workspace; nothing writes it now, and a migration carries its switches into grants |
| Environment | a small set of `YOLO_*` variables | last-resort overrides |

TOML is the current format and the legacy JSONC files are still read for a few releases
([RC-D19](config/rulings.md#RC-D19)). A scope holds one format: a TOML file beside
a legacy file of the same scope is refused, and a launch that finds a legacy file offers
`yolo config migrate`, which converts them together and keeps each original as `<name>.pre-migrate`
(`convert_later` in a legacy user file silences the offer). Edit with the named verbs
(`yolo allow`, `yolo request`, `yolo active-provider`, `yolo pack add`, `yolo config set`) rather than by
hand; `yolo config why <key>` says which file and line set a key.

`yolo-jail.local.toml` is auto-merged whenever it sits beside `yolo-jail.toml` (likewise the
legacy `.jsonc` pair) — no
`include_if_found` entry needed. Any file at any scope may pull in more with
`include_if_found`, resolved relative to the *including* file's directory; a missing
include is skipped, later wins, and cycles are detected.

**The merge rule is uniform and recursive: maps merge key-by-key, lists union, and
anything else is replaced by the override.** There is no per-key exception — the one that
existed (a workspace value replacing the user's for agent selection) was deleted along with
the key it served, rather than left inert.

> [!CAUTION]
> **A user-scope ceiling that a workspace narrows is inexpressible.** Because every list
> unions at every depth, a workspace can only ever **widen** a list — which for an
> allowlist inverts the intended property. Any setting that needs to be bounded from above
> must be a scalar, or must declare its own scope. This is the correction recorded as `R5`
> in [`loophole-system.md`](loophole-system.md#why-its-this-way).

**Install-shaped keys are user-scope only, and are read from the user file directly.**
`LoadPacks` deliberately takes no merged config: reading the user file is what makes
workspace scope *inexpressible* rather than merely refused. The same reasoning applies to
`cache_relocations` and `mise_store`, which mount an arbitrary host path read-write, and to a `host_files`
entry that names a `source`. The general shape: a weak, agent-editable scope may ask only for
what the strong scope already installed and allows, and a human approves the ask.

### The per-workspace file

The **per-workspace file** *(coined in [`boundary-broker.md`](../design/boundary-broker.md#BB-D53))*
is user scope for one workspace: a file yolo keeps beside the user config, in
`~/.config/yolo-jail/workspaces/`, that holds switches applying to that workspace alone. It is not
the user config, which yolo never writes, and not a workspace config, which the workspace's agent
can edit.

- **Who writes it.** Nobody adds to it now. `yolo loopholes enable` and `disable` wrote it until
  they were retired ([LG-D8](loophole-grants.md#LG-D8)); `disable` still removes a switch it finds
  there, and the host migration of the user config removes every grant-declaring loophole's switch
  once it has carried it into the workspace's approval record as a grant
  ([`loophole-grants.md` §6](loophole-grants.md#6-migration)). Until then, the launch reads such a
  switch as a legacy grant.
- **Its name and its key.** One file per workspace, `<the folder's name>-<12 hex digits>.jsonc`,
  the digits from the SHA-256 of the workspace's resolved path, each name in it spelled as its
  folder lists it, so two spellings of one folder on a case-insensitive file system name one
  file. Its `workspace` field is
  authoritative: a file whose field does not resolve to the launching workspace is ignored, and the
  launch and `yolo check` warn.
- **What it holds.** `loopholes.<name>.enabled` alone. A brokered loophole's entry is ignored
  with a warning, and `yolo loopholes disable <name>` removes it
  ([BB-D109](../design/boundary-broker.md#BB-D109)). Any other key is refused, with a next
  step, so later per-project properties have a home and a typo is never silent.
- **Where it merges.** Last, over the workspace's own config files too, since each key it holds was
  a human's switch for this workspace. `yolo config dump`, `yolo check` and the launch all read it.
- **No jail sees it.** A launch binds the user scope it generates into a jail as single files,
  never the folder, and composes that scope without this file, because its key is a host path no
  jail has ([BB-D56](../design/boundary-broker.md#BB-D56)). The delivery copy below holds the
  merged values of the launching workspace's switches, and nothing about any other workspace.

### The two per-launch artifacts

Both live in the workspace state dir, beside each other, and they answer different
questions.

- **`config-assembled.json`** — the merged config the host assembled for *this* launch,
  read verbatim in-jail. Every launch rewrites it. It is how an in-jail `yolo` sees the
  same effective config the launcher used without re-reading a user file it cannot reach.
  Beside it, `config-assembled-origins.json` records which host file set each key, so a
  refusal in the jail names that file and says an edit takes effect at relaunch. The
  generated user-scope files carry the same record as one `// yolo-origins:` comment line.
- **`config-boot.json`** — the frozen *workspace* config the running jail was built from.
  It is the baseline `yolo config drift` compares against, which is why it is the
  workspace half rather than the merged whole: folding in the user scope would make "the
  config changed" fire on a user-config edit that this jail's workspace never saw.

**The approval record is not among them.** A config-change approval is stored host-side
under `approvals/<container-name>.json` and is **never mounted into a jail**, so the record
of what a human approved cannot be rewritten by whatever edited the config.

### The config-ownership principle

> **yolo composes generated config into the jail USER scope only. The workspace tree is the
> operating agent's, and mirrors the host.**

This governs every config file yolo *generates* inside a jail — agent settings, MCP and LSP
config, the global mise config, git identity — as distinct from yolo's own
`yolo-jail.jsonc`, which the scopes above govern.

- **User scope, yolo-owned.** yolo writes each generated file under `/home/agent`, into a
  per-workspace writable overlay. This is the *only* config surface yolo regenerates.
- **Workspace scope, agent-owned and host-mirrored.** yolo writes no agent's
  project-scope config. The one enumerated exception is the `/dev/null` shadow over an
  overmind socket — a route artifact, not agent config. (Workspace MCP config is NOT
  shadowed, by position: an agent finding `.vscode/mcp.json` is desired. A shadow over it
  was removed on 2026-09-22 — it was never a boundary, and its character-device
  destination made a tracked file unaddable in git.)
- **Managed scope, yolo-owned and outside both.** Security-boundary keys go to an agent's
  *managed* config where one exists, which yolo owns outright with no contention.

The consequence that matters for regeneration: yolo and the agent write the **same**
user-scope file — yolo regenerates it each boot, the agent persists its own in-jail edits
there — so surviving regeneration needs a capture-diff overlay at the user scope,
uniformly, for every agent. No agent gets a "yolo owns a separate file" shortcut, because
the only separate file is a workspace file yolo will not touch.

## Machine-wide storage

Everything persistent lives under `~/.local/share/yolo-jail/`. **The set of subdirectories
is not listed here** — it has grown steadily and any list in prose is stale within a
sprint. `internal/paths` is the enumeration; `rg -n 'GlobalStorage\(\)' internal/` finds
every one. The four that carry meaning for how a jail behaves:

- **`home/`** — the **machine store**: the machine-scope shared dirs (each bound read-write
  at `/home/agent/<dir>` into every jail that selects its pack) and the Claude login seed
  (`.claude/claude.json`, read and written by the host only). It is mounted at `/home/agent`
  by nothing: until 2026-09-25 every podman jail bound it there `:ro` as one shared base, and
  each now gets its own skeleton under `agents/` instead
  ([`jail-home.md`](jail-home.md#why-the-home-root-is-a-read-only-skeleton-with-symlink-hatches)).
  Per-workspace bytes an older yolo left here, from when this was the shared *writable* home,
  are unmounted and unread; `yolo check` reports them and prints an optional `mv`
  (the maintainer's [`OQ-BH13`](jail-home.md#oq-bh13) ruling).
- **`cache/`** — mounted read-write at `~/.cache` in every jail. A shared download cache.
- **`mise/`** — the default jail-land mise store, mounted at `/mise`. Shared by every jail
  (on Linux rootless Podman, user-scope `mise_store` can select one external host directory
  instead — see [`shared-tool-store-relocation.md`](shared-tool-store-relocation.md)). **The
  host's own mise installation is never a party to this** and is never mounted.
- **`agents/<container-name>/`** — the per-jail staging tree for composed briefings and
  merged skills, rebuilt on every invocation and mounted `:ro`; under `home/`, the podman
  jail's home skeletons: a new one per fresh launch, bound `:ro` at `/home/agent`, never
  edited, and reaped either inside an active root by `PruneStaleAgentSubdirsGuarded`
  ([`bounded-pack-and-snapshot-gc/host-snapshots-and-staging.md`](bounded-pack-and-snapshot-gc/host-snapshots-and-staging.md#intra-root-stale-agent-staging-agentscname))
  or with the whole orphan entry; and under `pack-trees/`, the staged packs: a new
  tree per launch, bound `:ro` at `/ctx/packs`, never edited, swept once unreferenced and
  unmounted or when its container is known gone ([`OQ-PK2`](pack-system.md#oq-pk2)). A `packs/` directory there is the one
  shared tree a jail launched before per-launch trees still binds; nothing writes it. On
  podman and macos-user, the machine-wide `<GlobalStorage>/tree-copies/` holds each patched
  extension's copy, one per build, shared across workspaces by the launches handed it
  ([`PPX-D51`](pi-extensions.md#PPX-D51)). Apple Container keeps its copy per launch for the jail's
  life ([`PPX-D22`](pi-extensions.md#PPX-D22)).
  Its reclaimer is `PruneSharedTreeCopies`: it keeps the newest valid copy per extension and any
  copy a lease or a live podman container holds, and it runs deferred (`yolo prune --apply`, the
  post-launch slot, hourly store GC), declining the whole sweep when podman's liveness is unknown.

Also worth knowing by name, because each is a distinct on-disk contract rather than a
cache: `approvals/` (never mounted), `captures/` (the machine-wide install-capture store,
mounted `:ro` at `/ctx/captures`), `packs/` (the content-addressed pack store; bare
`packs/mirrors/` are retained while materialized `packs/trees/` checkouts are bounded by
[`bounded-pack-and-snapshot-gc/pack-and-skill-stores.md`](bounded-pack-and-snapshot-gc/pack-and-skill-stores.md#pack-commit-trees-packstrees)),
`flake-bundle` (a symlink `just install` swaps at the newest staged generation under
`flake-bundles/<stamp>/`, bounded to keep-3 plus live mounts/processes by
[`bounded-pack-and-snapshot-gc/coordinator-and-triggers.md`](bounded-pack-and-snapshot-gc/coordinator-and-triggers.md#newly-wired-store-families-bgc-d5),
so a running jail keeps the generation it bound), `locks/`, `bin/wrap` (the one generated
directory a *user* is asked to prepend to their own PATH), and `host-floor/` (the **host agent
floor**: yolo's own copies of the selected packs' agents, which `yolo host` runs by path; `0700`,
on no PATH of the user's, and never mounted into a jail in any mode, because the host executes it
— [`host-agent-environment.md`](host-agent-environment.md#the-host-agent-floor)), and `pack-binaries/` (the
programs loophole manifests declare as downloads, at `<sha256>/<name>`, mode `0555`, fetched
into only by `yolo pack install`, and seeded by a from-source `just install` with the tree's own
builds of the official ones; never mounted as a directory, since a host daemon's build runs from
there, and each jail daemon's build reaches its jail as one read-only file bind —
[`loophole-system.md`](loophole-system.md#a-program-the-loophole-downloads)). Nothing reclaims
`pack-binaries/` yet: a build stays until it is deleted by hand. `model-menus/<pack>/<bin>/` holds
the model menus `yolo host --` hands the programs it runs, one `<key>.json` per list and program
build: `0700`, never mounted into a jail in any mode, because a menu carries the prompt text a host
program runs its model with, and self-bounded, since a launch that writes a new menu removes the
others once no program holding one runs
([`model-lists-and-pickers.md` MM-D27](../design/model-lists-and-pickers.md#MM-D27)).
`host-trees/` holds the host's copies of each patched extension's good build, one directory per
build, which the link `yolo host apply` owns at the extension's place in the home names: `0700`,
never mounted into a jail in any mode, because the host agent loads that code. Newly materialized
builds carry a `.lease` file locked by `yolo host --` across `exec`; automatic housekeeping and
hourly `store-gc` keep the linked build, any leased build, all pre-lease legacy directories, and
the two newest unlinked builds (`HostSnapshotKeep = 3`), while `yolo prune --apply` clears
unlinked legacy builds — `yolo host apply` never reclaims superseded `host-trees/` during render
([`bounded-pack-and-snapshot-gc/host-snapshots-and-staging.md`](bounded-pack-and-snapshot-gc/host-snapshots-and-staging.md#host-snapshot-leases-host-floorprograms-and-host-trees),
[`pi-extensions.md` §8.3](pi-extensions.md#83-at-the-host)).

**`embedded-packs/`** holds the on-disk copy of the packs compiled into the binary: one
read-only tree per build, named by a content hash of the embedded pack files, populated by
the first process that reads a pack and reused by every later process of the same build.
Each reader holds a shared `flock` on the tree's `.lease` file, which is the liveness
evidence a reaper asks for. It sits here rather than under `cache/` on purpose: `cache/` is
mounted read-write into every jail, and host yolo loads this tree with the authority of a
pack yolo ships (`host_files` grants, loophole host exec), so a jail able to edit it could
choose what the host runs. No launch mounts `embedded-packs/`.

In-jail processes keep their own tree at the jail's `$HOME/.local/share/yolo-jail/embedded-packs`,
written by the first in-jail process that reads a pack (an in-jail `yolo` command; the boot
itself reads none). That directory is per-workspace on every backend, reached through a different
mount on each ([`jail-home.md`](jail-home.md) has the full per-backend layout):

- **podman:** `~/.local` is its own bind, so the host path is
  `<workspace>/.yolo/home/local/share/yolo-jail/embedded-packs`.
- **Apple Container:** the whole jail home is one bind, so the host path is
  `<workspace>/.yolo/home/.local/share/yolo-jail/embedded-packs`.
- **macos-user:** the tree is at `/Users/_yolojail/.local/share/yolo-jail/embedded-packs`, where
  `~/.local` is the home layout's symlink to `<workspace>/.yolo/home/local`.

Host `yolo prune` and the host launch's housekeeping slot sweep only the host's own
`embedded-packs/`. A workspace's in-jail trees from older builds are reaped only by a `yolo prune`
run inside that workspace's jail, or by the slot of a launch made inside it, and host dedup never
links them, because sharing an inode across workspaces would let one jail write
another's tree.

When the directory cannot be used, a process falls back to a private tree in
`$TMPDIR/yolo-embedded-lease-*` that it deletes on release; one left by a killed process
is swept by the next fallback once its lease is free. A Go test binary normally uses neither: one that
`go test` runs keeps its tree inside the build's temporary work directory, and any other (a
`go test -c` binary) shares one leased tree per build under `$TMPDIR/yolo-test-embedded-packs-<uid>`,
since nothing would delete a per-process tree at a test binary's exit; a load from it also reaps
dead fallback trees in `$TMPDIR`, and it is refused unless it is a real directory only that
user can write. The completion census (`scripts/completion-census.py`), which runs every test
as such a binary, removes that directory once its last test has exited. The layout and trust rules are in
[`embeddedcache.go`](../../internal/packload/embeddedcache.go).

### What is shared and writable, and what serializes it

Three tiers are shared across jails **and writable**, so "jails do not share writable
paths" is false as a general statement:

- `cache/`, at `~/.cache`;
- `mise/`, at `/mise`;
- every pack `state` contribution declared `scope: "machine"`, mounted from `home/` rather
  than from the workspace.

The first two are content-addressed caches, where concurrent writers are benign. The
machine-scope credential dirs are **not** caches: one of them is precisely what the OAuth
broker's host-side lock exists to serialize, because two jails refreshing at once burn a
single-use refresh token.

More writable binds are shared, and they are not yolo's storage at all: a fixed list of
recognized host caches (`hostcas.Stores`: pants' content-addressed `lmdb_store`, and the npm,
pnpm, yarn, pip, uv, Go, cargo registry and mise download caches) is aliased into the jail at the path
the jail's own copy of each tool uses. Caches cross, never a tool's config or credentials, and a package cache
only on rootless podman. The gates and the reasoning are in
[`disk-footprint.md`](disk-footprint.md#host-cas-aliasing).

What the host CLI does guard:

- **Image build** — the flake builds in place, and nix's own store handles concurrent
  builds atomically. The run-result link uses a per-PID unique path so one build cannot
  delete another's.
- **Two launches of one workspace** — an exclusive `flock` under `locks/`, keyed on the
  container name, which derives from the workspace path. Taken before a fresh launch and
  released once the container is visible, so the loser attaches instead of racing. On
  `macos-user`, which has no container to attach to, the same lock is held from the
  bootstrap through the provisioning stage and released before the agent starts, so a
  second terminal in that workspace waits for provisioning and never for the session. **It is
  per workspace and says nothing about two different workspaces writing the shared tier
  above.**

**No cross-jail interference on the per-workspace tier** is therefore a consequence of the
*split*, not of a lock: a jail's install prefixes, overlays and generated script dirs are
all backed by its own workspace state dir, so two jails on different workspaces write
different directories and cannot collide.

> [!WARNING]
> **`~/.yolo-entrypoint.lock` is a vestige — its name is the only thing that claims a
> lock.** It is created, mounted and reserved against `writable_home_dirs`, and **nothing
> in Go ever `flock`s it.** It is residue from a real guard in an earlier CLI, which worked
> because `/home/agent` was then shared and writable, so a lock in `$HOME` was
> machine-wide. Both premises are gone: the home root is `:ro`, generation targets the
> per-workspace overlays, and this file is itself one of those overlays — so even `flock`ed
> it could not serialize two workspaces. It is **not** the launch lock, which is host-side
> and under `locks/`. Do not read the filename as a guarantee.

The one race still live at that file's per-workspace scope is a *same-workspace* one: the
blocker and launcher generators wipe-then-repopulate their dirs, and the host lock releases
when the container reports running rather than when provisioning is done, so a second
launch's entrypoint can empty the blocker dir mid-populate. Deleting the vestigial file is
correct only once that is either serialized or ruled out.

## Per-workspace state

Each workspace carries a `.yolo/` directory. `paths.EnsureWorkspaceStateDir` is the one
place it is created, and it **refuses** a workspace that is or contains `$HOME`,
`~/.config/yolo-jail` or `~/.local/share/yolo-jail`, or sits inside either of the latter two
(`paths.WorkspaceScopeBreach`): a `.yolo/` there would make the credential boundary part of
the workspace. It also makes the directory **un-committable as it creates it**: it writes a self-ignoring `.gitignore` — a bare `*`, which
ignores that file too — so the directory stays invisible to git in a repo that has never heard
of yolo. It is written whenever the file is absent rather than only on a first creation, so a
workspace launched before the feature existed gets one too; a `.gitignore` already there is
never overwritten, whatever it says.

That matters because this is not a directory of noise. `launch.log` carries everything the
launcher printed, `archive/config/` holds verbatim copies of your own pre-yolo agent config
files, and `home/` is the jail's whole home overlay — credentials in all three. Its two
documented halves:

- **`.yolo/home/`** — the writable overlays. On podman they are bind-mounted over the `:ro`
  home skeleton: one subdirectory per rw home path (named with its leading dot stripped), one
  file per single-file bind, one backing dir per `writable_home_dirs` entry, and
  `venv-shadows/` holding the per-side backing for `/workspace/.venv` and any other
  `per_side_paths` entry (a `/` in an entry becomes `__` in the directory name). On Apple
  Container the whole directory is the home, so its entries carry their dotted home names
  and none of podman's bind sources exist. **The contents are pack data**, not a fixed
  list: which state dirs exist follows from which packs are selected. **Since the unified
  home's first two slices** the layout above is each setup's slice at `.yolo/setups/<name>/home`
  (`paths.SetupHomeState`), and on a container setup or `seatbelt-self` its agent-state directories are links into
  **`.yolo/unified-home/`**, the one copy of sessions and history every such setup of the
  workspace shares (`seatbelt-yolo-account` stays private for now) (`paths.UnifiedHome`;
  [what goes where](../design/unified-workspace-home.md#4-what-goes-where)). `yolo prune`'s
  agent-log sweep reads both.
- **Logs and per-launch config** — `config-assembled.json` and `config-boot.json` as
  above, `startup.log` from the last new-container provisioning run, `boot.log` (plus one
  rotation) which carries everything the entrypoint said as the jail started,
  `boot.session.log` (plus one rotation) which carries the same for each session that entered
  it since, and `launch.log` which carries everything the host launcher said, plus the
  [archaeology records](report-tiers.md#archaeology-records) it writes there alone, compared
  against `last-launch-config.json` and `last-launch.json`, which each launch leaves for the next.

`boot.log` exists because it **outlives the container**: a boot that *refused* leaves no
jail to ask, and the provisioning log is written by a shell wrapper that only runs on a
fresh container, so it cannot cover an exec or a refusal. `launch.log` is the other half of
the same launch — the flake source, the nix build, image delivery, the pack disclosures —
which was written down nowhere until it existed. The two retentions differ on purpose: a
jail boots once per launch, so `boot.log` keeps one generation aside and answers "did it
work last time?", while a host accumulates launches, so `launch.log` appends one run block
per launch and trims to the newest 50, exactly as `host-perf.log` does beside it. Every
session of a jail, the first included, runs the entrypoint's boot again before its command,
and that pass goes to `boot.session.log`, never to `boot.log`: a session that rotated
`boot.log` would push the jail's own start aside, and a relaunch after a refused boot would
then lose that refusal's log entirely.

First boot for a new workspace installs tools into empty overlay dirs; later boots reuse
what is there.

## Identity

Git identity is **composed on the host and mounted read-only** on the container backends.
The host's `user.name` and `user.email` are read with `git config --get` (so a repo-local
identity wins, matching what a human would get), rendered into a whole config file, and
bound `:ro` over the jail's global git config. The host's own `~/.gitconfig` is never
mounted — it may hold credentials, tokens and aliases.

Regenerating the **whole file** every run is the point: it reflects an identity that was
*changed or cleared*, which the old env-forward plus in-jail `git config --global` replay
structurally could not — an add-only setter can never remove a key. On macos-user, where
there are no mounts, `configureGit` still performs that replay from forwarded env vars.

The composed file opens with an `[include]` of a **writable sibling** in the same overlay
directory. Git applies includes in file order and last-wins per key, so putting the include
first keeps yolo's identity authoritative for the keys it sets while letting anything else
— aliases, `pull.rebase`, a per-user override — persist.

> [!WARNING]
> **Do not make `~/.gitconfig` writable to "fix" `git config --global`.** That command
> still fails, deliberately: the home-root path is a symlink onto the `:ro` composed file.
> What the include buys is that the file it fails on now *tells* the user where to write.
> Making the write succeed means making the composed file writable, which reopens the
> identity-composition hole the `:ro` mount exists to close. Pairing it with a
> `GIT_CONFIG_GLOBAL` export is not a fix either — that is only set for shells that source
> the generated bashrc, so a git invoked from an agent subprocess with a sanitized
> environment fails exactly as before.

The global gitignore *is* mounted, `:ro`, when the host's `core.excludesFile` (or the
conventional path) resolves to a real file, and the composed config's `excludesFile` points
at the in-jail path. With no identity **and** no gitignore, nothing is emitted at all.

## Pack address resolution inside a jail

A jail can see neither the host paths a local pack was selected by nor the machine's pack
store, so both resolve to a "not a directory" / "never fetched" failure in there for the
same structural reason. **The staged tree the launcher mounted is what was actually
delivered**, so `Store.Resolve` tries the address first and falls back to that tree when
the address fails.

Three properties of that fallback are easy to get wrong:

- **It keys on the failure, not on `IsLocal()` or on "am I in a jail".** Keying on the
  failure covers the fetched-pack case for free, and it cannot misfire on a host, where no
  staged tree is mounted and the branch never fires.
- **`Resolved.StagedFrom` names the tree it fell back to**, and is empty for every ordinary
  resolve. That is what lets `yolo check` report `staged at <path>` while the launch stays
  silent — for a nested launch the delivered copy is the *normal* source, not a
  degradation.
- **The delivered directory is named by the entry's slug, not its name.** They agree for
  every conventional name and diverge silently for one needing escaping, so both callers
  pass the slug. And the name has to be *threaded* rather than derived: it is a config fact
  (an explicit `name:`, else the source URL's last path segment), so recovering it inside
  `packsrc` would be a second spelling of a rule `internal/config` owns.

> [!WARNING]
> **Do not copy this fallback into a second caller.** It lives inside `Resolve` so every
> caller — including one written tomorrow — is correct by construction. The bug it fixed
> was exactly this shape: the rule existed, tested, in `yolo check` alone, and the launch
> path never learned it, so a nested launch refused outright while the preflight printed
> `[PASS]`. The layering cost is real and named where it happens: a store that resolves
> *addresses* now knows something about *mounts*.

## Test-harness isolation

Container integration tests **isolate `HOME` by default**, in `requireJail` rather than in
any project-writing helper: `requireJail` is the line every container test already writes,
so a new test cannot read machine state by forgetting a helper — it would have to skip the
gate that makes it a container test. `isolateHome` wraps the shared-store seeding so there
is one implementation of that rule, and `ambientHome(t, reason)` is the opt-out, which
must name its reason.

The reason is not flakiness. **An ambient user config does not only break assertions; it
can satisfy them.** Blocked tools, mise tools, MCP servers and loopholes all merge into the
jail a test launches, so a machine-local config can make a test pass for a reason the test
never states. And it is **asymmetric with CI**: a fresh runner has no user config, so CI
structurally cannot observe either direction.

Two details the isolation needs and a naive version gets wrong:

- **The host home is captured on first redirect.** A packs-needing test isolates twice, and
  reading `$HOME` the second time links the second home's shared stores to the *first* temp
  home's symlinks — a chain that dangles as soon as that tempdir is removed.
- **The nix fetcher cache and nix config are shared stores.** The nix *store* is shared
  regardless, but the cache mapping a locked flake input to its store path is HOME-rooted,
  and the nix config holds the substituter that decides download-versus-compile. Hiding
  them sends nix to the network for inputs it already had.

## What this does not license

- **Not** a second place to derive a storage path. `internal/paths` is the only one, and a
  resolved home is passed in rather than re-read.
- **Not** writing agent project-scope config. The workspace tree mirrors the host; the
  `/dev/null` shadows are the whole enumerated exception.
- **Not** an install-shaped key at workspace scope. The scope split is what makes
  per-workspace enablement safe to offer at all.
- **Not** a lock inferred from a filename. The one real launch lock is host-side and under
  `locks/`; the shared writable tiers carry none, and the parts that need serialization say
  so where they need it.

## Current values

Verified at the front matter's `verified_commit`. The prose above explains what each of these is for; this table is
the only place the values themselves are stated.

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Machine storage root | `~/.local/share/yolo-jail/` | `paths.GlobalStorage`, `paths.GlobalStorageUnder` |
| Workspace state dir | `<workspace>/.yolo/` | `paths.WorkspaceStateDir` |
| Workspace logs dir: every log below that names `.yolo/logs/`. A jail started by a yolo older than this directory writes its logs directly in `.yolo/`, and host readers fall back to that path; the locks directly in `.yolo/` stay there | `<workspace>/.yolo/logs/` | `paths.WorkspaceLogsDir`, `paths.OpenWorkspaceLogFile`, `paths.FindWorkspaceLog` |
| Workspace home overlays | `<workspace>/.yolo/home/` | `paths.WorkspaceHomeState` |
| User config | `~/.config/yolo-jail/config.toml`, or the legacy `config.jsonc` | `config.UserConfigFile`, `paths.UserConfigPath` (legacy) |
| Per-workspace files: folder 0700, each file 0600 | `~/.config/yolo-jail/workspaces/<folder>-<12 hex>.jsonc` | `paths.WorkspaceFilesDir`, `config.WorkspaceFilePath` |
| Pack lock | `~/.config/yolo-jail/packs.lock.json` | `packsrc.LockPath` |
| Fork lock: each fork's pinned commit, written by the first launch that carries the fork (or `yolo pack install`) and moved by explicit `yolo pack update` or host `--update` | `~/.config/yolo-jail/forks.lock.json` | `packsrc.ForkLockPath` |
| Workspace config, and its local sibling | `yolo-jail.toml`, `yolo-jail.local.toml` (legacy `.jsonc`) | `internal/config/load.go` |
| Per-launch merged config | `<workspace>/.yolo/config-assembled.json` | `config.WorkspaceAssembledConfigPath` |
| Frozen drift baseline | `<workspace>/.yolo/config-boot.json` | `config.WorkspaceConfigBootPath` |
| Approval snapshot (host-only, never mounted) | `<machine storage>/approvals/<container-name>.json` | `paths.ApprovalsDir` |
| Launch lock | `<machine storage>/locks/<container-name>.lock` | `internal/cli/run/flock.go` |
| Storage layout version | 2 | `storage.StorageLayoutVersion` |
| Boot log, and its one rotation | `<workspace>/.yolo/logs/boot.log`, `boot.log.prev` | `internal/entrypoint/bootlog.go` |
| A session's boot pass, and its one rotation | `<workspace>/.yolo/logs/boot.session.log`, `boot.session.log.prev` | `internal/entrypoint/bootlog.go` (`attachPassLog`) |
| Launch log (the host half), trimmed to the newest 50 runs | `<workspace>/.yolo/logs/launch.log` | `internal/cli/run/launchlog.go`, `perf.MaxRuns` |
| Host-notch launch log (`yolo host --`), trimmed to the newest 50 runs under a sibling `.lock` | `<machine storage>/logs/host-launch.log` | `internal/cli/run/launchlog.go` (`HostLaunchLogName`), `perf.MaxRuns` |
| The previous launch's effective config and pack identities, for the launch log's change records | `<workspace>/.yolo/last-launch-config.json`, `last-launch.json` | `internal/cli/run/launchcontext.go` ([archaeology records](report-tiers.md#archaeology-records)) |
| The same, for `yolo host --`, per directory short code, 0600 | `<machine storage>/host-launches/<code>-last-launch-config.json`, `<code>-last-launch.json` | `internal/cli/run/hostlaunchcontext.go` (`HostLaunchStateDir`) |
| Host-notch perf log (`yolo host --`, `yolo host apply`) | `<machine storage>/logs/host-notch-perf.log` | `internal/cli/run/hosttiming.go` (`HostNotchPerfLogName`) |
| Machine-wide launch line, one per launch at either notch | `<machine storage>/logs/launches.log` | `internal/cli/run/launchrecord.go` (`MachineLaunchLogName`) |
| Provisioning log (fresh containers only) | `<workspace>/.yolo/logs/startup.log` | `provision.StartupLog` |
| Host launch-wrapper dir (the one a user prepends) | `<machine storage>/bin/wrap` | `paths.WrapDir` |
| mise store, in-jail | `/mise`; the `yolo-mise-data-v2` named volume on a Podman Machine, and on Apple Container a tool disk per workspace, `<container name>.mise` | `internal/cli/run/assemble.go`, `internal/prune/misevolumes.go` |
| Jail env: the mise block | `MISE_DATA_DIR=/mise`, `MISE_TRUSTED_CONFIG_PATHS=/workspace`, `MISE_ENV=jail`, `RUSTUP_HOME=/mise/rustup`, `CARGO_HOME=/mise/cargo` | `internal/cli/run/assemble.go` |
| Jail env: the loader path | `LD_LIBRARY_PATH` unset at launch, then `/usr/local/lib/yolo-ld` (and `/run/yolo/packages/lib`, the `packages:` libraries, when store-delivered); never `/lib` | `internal/cli/run/assemble.go` (`--unsetenv`), `internal/entrypoint/storepackages.go` |
| Jail env: install prefixes | `NPM_CONFIG_PREFIX=/home/agent/.npm-global`, `GOPATH=/home/agent/go` | `internal/cli/run/assemble.go` |
| Jail env: no interactive UI | `VISUAL=nvim` (core); `PAGER=cat`, `GIT_PAGER=cat`, `BAT_PAGER=""`, `EDITOR=cat` (via opt-in `guardrails` pack) | `internal/cli/run/assemble.go`, `packs/guardrails/pack.toml` |
| Jail env: the full set | one `-e` block plus the per-entry channel file | `internal/cli/run/assemble.go`, `writeUserEnvFile` |
| Writable git-config sibling | `~/.config/git/config.local`, pulled in by an `[include]` | `internal/cli/run/assemble_parts.go` (`gitLocalConfigInJail`) |

## Why it's this way

Forward-facing rulings a maintainer would otherwise undo. Ids keep their original
spelling — they are cited from code comments and integration tests, and after the design
doc was deleted this table is where they resolve.

| ID | Ruling | Why it stays |
| :--- | :--- | :--- |
| <a id="oq-sc1"></a>[`OQ-SC1`](#oq-sc1) | The staged-tree fallback lives **inside `packsrc.Store.Resolve`**, not copied into the launch path | One writer, every caller correct by construction rather than by remembering. The alternative had already shipped once as its own defect: the rule existed and was tested in `yolo check` alone, so a nested launch refused while the preflight passed. Supersedes an earlier *inheritance* framing entirely — the generated config was never the defect, because a local pack's host address is its true provenance. |
| <a id="oq-sc2"></a>[`OQ-SC2`](#oq-sc2) | **Withdrawn**: "should the preflight predict this refusal" was the wrong question | `yolo check` is *ahead* of the launcher here, not behind it — it had already resolved the staged tree and was reporting `[PASS]`. The general concern that a preflight does not predict a launch refusal stands on its own for the fetched-pack case; this was not an instance of it. |
| <a id="oq-sc3"></a>[`OQ-SC3`](#oq-sc3) | Container integration tests **isolate `HOME` by default**, and an ambient-config test must opt in and name its reason | It finishes a rule the harness already half-enforced by refusing a workspace `packs` key. An ambient config can *satisfy* an assertion, and CI — with no user config — structurally cannot see either direction, so the exposure is invisible exactly where it would be caught. |
| `OQ-D1` | The approval snapshot is host-side and never mounted | The record of what a human approved must not be rewritable by whatever edited the config. Settled in [`config-safety.md`](config-safety.md). |
| `A5` | The composed git config includes a **writable sibling**, placed first | Without it `~/.gitconfig` was a decoy: the write failed on a path that looks writable with an error explaining nothing. Include-first keeps yolo's keys authoritative while everything else persists. |
