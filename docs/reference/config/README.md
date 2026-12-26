---
title: "yolo's own config: the files, the two scopes, and how they merge"
status: current
stage: CURRENT
verified: 2026-11-12
verified_commit: 8dc1bab44
covers:
  - internal/paths/paths.go
  - internal/config/load.go
  - internal/config/newreadableconfig.go
  - internal/config/userlayer.go
  - internal/config/confignamestate.go
  - internal/config/readablemerge.go
  - internal/config/removals.go
  - internal/config/emptylistreset.go
  - internal/config/sources.go
  - internal/config/renames.go
  - internal/config/schema.go
  - internal/config/readablevalidate.go
  - internal/config/workspacefile.go
tags: [config, toml, scopes, merge, reference]
summary: "The front of the config reference: which files yolo reads for its own config, in what order, which of two scopes each key belongs to, how layers merge and how a layer turns something off, the TOML format and the legacy JSONC window, and which page answers which question."
---

# yolo's own config: the files, the two scopes, and how they merge

**Status:** Verified 2026-11-12 against `8dc1bab44`.

yolo's config is a small set of TOML files a person writes: one for the user, read by every
launch, and one or two for a project, read by launches in that workspace. Each section names a
decision in a word a person would use (`packs`, `allow`, `requests`, `active_provider`), says each
fact once, and leaves out whatever is the default. yolo can edit any of these files one value at a
time without disturbing anything else in them ([editing.md](editing.md)), and a fast read-only
command says whether an edit is valid ([validation.md](validation.md)). Every key, with its type,
is listed by `yolo config-ref`; these pages describe the shape and the rules, not each key.

## Vocabulary

- **User config.** The files under `~/.config/yolo-jail/` that hold what every project gets:
  the pack selection, logins and their ceilings, providers. Only the user, on the host, edits it.
- **Project config** (also *workspace config*). `yolo-jail.toml` at the workspace root, committed,
  and `yolo-jail.local.toml` beside it, this machine's and uncommitted. An agent in the jail may
  edit it; a change reaches a launch only through the config-change prompt
  ([`config-safety.md`](../config-safety.md)).
- **Scope.** Which of those two a key may be written in. A key is user-only, project-only, or
  both (`config.SchemaScope`). Nothing that decides where inference goes or what a jail may do
  with the user's logins is accepted in a project file, because that file is the agent's to edit.
- **Ceiling and request.** The two words for the two scopes. The user config's `allow` says what
  every project's jail gets and what a project may ask for; a project file's `requests` is the
  ask. A request outside the ceiling is skipped and reported, never an error
  ([user-config.md](user-config.md#what-a-jail-may-do-with-your-logins)).
- **Layer.** One file in the merge order below. A higher layer adds to or overrides a lower one.
- **Legacy config.** The JSONC (or JSON) files yolo read before TOML. They are still read for a
  few releases, and `yolo config migrate` converts them
  ([`config-migration.md`](../../design/config-migration.md)).

## The files

| Scope | TOML name | Legacy names, still read |
| :--- | :--- | :--- |
| user | `~/.config/yolo-jail/config.toml`, then `config.d/*.toml` | `config.jsonc`, `config.json` |
| project | `<workspace>/yolo-jail.toml` | `yolo-jail.jsonc`, `yolo-jail.json` |
| project, this machine | `<workspace>/yolo-jail.local.toml` | `yolo-jail.local.jsonc`, `yolo-jail.local.json` |

The names are constants in `internal/paths` (`UserConfigTOMLName`, `WorkspaceConfigTOMLName` and
their siblings).

- **The file name is the format.** A `.toml` file is TOML; a `.jsonc` or `.json` file is legacy.
  A TOML file may carry `format = 2`; absent means 2, a higher number is refused naming
  `yolo update`, and a lower one is refused as unsupported (`consumeReadableFormat`). No migrated
  file writes the key.
- **One format in one place.** A TOML file beside a legacy one of the same scope is refused
  (`readableSiblingCollisionError`). The refusal names each file and the step: when the legacy
  file is the one `yolo config migrate` already converted (its `<name>.pre-migrate` holds the same
  thing), it says the file came back and gives the one `rm`; otherwise it offers each file to
  keep. Two legacy names without a TOML one are read as before, `.jsonc` first.
- **A name that exists but cannot be read is a refusal, never "no file".** A dangling symbolic
  link, a link loop, a directory or an unreadable file at a config name is refused in every scope,
  naming what it is and the next step (`configNameState`, presence by `os.Lstat`). For a dangling
  link the message gives the link's own text and says to restore the target or `rm` the link.
- **`config.d/`.** Beside a TOML `config.toml`, every `config.d/*.toml` is read after it, in name
  order. A machine-specific file (a work or a personal one a dotfiles manager links in on the
  right machines) goes there and needs no line in `config.toml`.
- **`include_if_found`.** A list of paths, relative to the including file, read after it. An entry
  that names no file, or one that exists but cannot be read, is skipped with one notice saying how
  to include it: the key means "include if we can".
- **The per-workspace file.** yolo keeps its own file for one workspace in
  `~/.config/yolo-jail/workspaces/`, for state it writes on its own; it is not the user's to edit
  and is described in `workspacefile.go`'s header. A command the user types writes the user's
  file; a side effect never does.
- **The per-workspace imported file (`.imported.toml`).** `yolo import` writes
  `~/.config/yolo-jail/workspaces/<slug>-<12-hex-sha256>.imported.toml` (sharing the stem of the
  per-workspace switch file; see [`sandvault-safehouse-compat.md`](../sandvault-safehouse-compat.md)). It carries `workspace`, an `[imported]` provenance table (`tool`,
  `version`, `date`, `source_files`, `lock_hashes`), and only `packs`, `mounts`, `env.files`,
  `workspace_readonly`, and `setup`; any other key is refused. `yolo import --remove` deletes it.

On the maintainer's machines the user config is four files, `config.toml`, `config.d/overrides.toml`,
and a work and a personal file a dotfiles manager places in `config.d/` on the right machines. A
migration converts each where it is and never merges them.

## Merge order

```text
config.toml ── its include_if_found ── config.d/*.toml ── --user-layer / .imported.toml   (user scope)
      │
yolo-jail.toml ── its includes ── yolo-jail.local.toml ── its includes                    (project scope)
      │
the per-workspace file yolo writes                                                        (one workspace)
```

`LoadReadableConfig` composes the user scope (`loadReadableUserScopeWithInputUse`), then the
project files over it, then the per-workspace file (`applyWorkspaceFile`). `--user-layer` is a
launch flag naming one more user-scope file. For jail launches and their inspection commands
(`yolo check`, `yolo config dump`, `yolo config why`, `LoadPacks`, `LoadRWMounts`), the
workspace's `.imported.toml` (or `yolo try`'s in-memory trial layer) merges at `--user-layer`
precedence after `config.d/*.toml`; nested inherited scope (`LoadConfigWithoutWorkspaceFile*`)
and host-notch commands (`yolo host --`, `yolo host apply`) do not consume it. Required source
locks from `[imported]` provenance (or trial translator output) are unioned into
`workspace_readonly` **after** all workspace, local, and included composition so workspace
overrides (`[]` or legacy JSONC `null`) cannot remove them. Inside a jail the config is a
generated snapshot of the host's merge, so a check there cannot judge host paths
([validation.md](validation.md)).

Every value keeps a record of the file and line that wrote it, which is what `yolo config why`
prints and what every refusal names.

## How layers merge, and how a layer turns something off

- **Tables merge key by key**, recursively; a scalar in a higher layer replaces the lower one.
- **Lists merge by union**, in order: the lower layer's items, then each higher item not already
  present (`mergeLists`). So a layer can add to a list and never remove from it by listing less.
- **A removal is a word at the place**, one per kind of thing, because TOML has no `null` and
  because a reserved string may never stand where a string is a legal value:

| To remove | Spelling | Example |
| :--- | :--- | :--- |
| a table-valued thing a lower layer declared (an MCP or LSP server, a provider, a variant, a mise tool, everything a project requests of one pack) | the string `"off"` in the table's place | `mcp_servers.tavily = "off"` |
| an environment variable another layer sets (your own `env.set` line is removed with `yolo config unset env.set.NAME`) | its name in `env.unset` | `unset = ["AWS_PROFILE"]` |
| every item of certain lists | an empty list, which replaces rather than unions (`security.blocked_tools = []` and the per-entry lists of one MCP server, provider or model fact clear across scopes; for the additive lists only within one scope, see below) | `security.blocked_tools = []` |
| an agent's provider | `"native"`: the agent is left to its own login | `claude = "native"` |

The paths that take each spelling are `config.ReadableRemovalPolicies`. A string in a table's
place is refused unless it is exactly `"off"`, which is legal only because a server or a
provider is never a string. A legacy file's `null` (one value did every removal) is read through
the same policies.

**A workspace `[]` adds zero project items and does not wipe your user-scope lists**
([RC-D76](rulings.md#RC-D76)). Composition happens in three stages: user scope composes first
(`config.toml`, its `include_if_found`, `config.d/*.toml`, `--user-layer` / `.imported.toml` /
trial layer), workspace scope composes second (`yolo-jail.toml`, its includes,
`yolo-jail.local.toml`, and its includes), and then the composed workspace merges onto the
composed user scope across the scope boundary (`mergeReadableConfigCrossScope`).

- **Intra-scope `[]` still clears:** a later `config.d/*.toml` fragment or `--user-layer` clears
  `config.toml`; `yolo-jail.local.toml` clears `yolo-jail.toml` (including `call_roots.*` and
  `requests.*`).
- **Cross-scope additive lists preserve user entries:** across the user to workspace boundary,
  every `RemovalEmptyList` rule in `config.ReadableRemovalPolicies` defaults to within-scope only
  (`CrossScopeClearable: false`). An empty additive list (`mounts`, `install.nix`, `machine.ports`,
  `machine.forward`, `env.sources`, `env.files`, `env.secrets.files`, `env.unset`, `devices`,
  `writable_home_dirs`, `host_files`, `host_path`, `packs`, `required_capabilities`) in a workspace
  file contributes nothing, suppresses `clearList`, and leaves the user's entries in place.
  Cross-key `env.sources` / `env.files` merges (`alignEnvForMerge`) preserve user entries too;
  `canonicalEnvReset` runs only when the merged list is actually empty. Nested launches
  (`LoadConfigWithoutWorkspaceFile`) cross the same boundary, so an inner workspace's `[]` cannot
  wipe the inherited user scope.
- **Explicit cross-scope allowlist:** `security.blocked_tools = []` clears the user's list from a
  workspace, as do the per-entry nested lists (`mcp_servers.*.{command,args,oauth.scopes,requires_env}`,
  `providers.*.capabilities`, `providers.*.{every_model,models.*}.{thinking,accepts}`,
  `model_facts.*.{thinking,accepts}`); `config.RemovalClearsAcrossScopes` is the single authority.
- **Single merge seam and diagnostics:** `config.MergeConfigWithSources` (used by `yolo check`)
  routes through the same cross-scope merge seam as `LoadReadableConfig`, so `yolo check`,
  `yolo config why`, `yolo config dump`, and jail launches agree. `yolo check`
  (`config.WorkspaceEmptyListResets`) warns about an empty-list reset only when a workspace `[]`
  actually clears a non-empty user-scope list on a cross-scope-clearable path, never for additive
  lists. `yolo config why <list>` prints the preserved user-scope entries as the effective value,
  lists both writers, and attributes surviving items to the user file.

## Format

TOML, for every file a person writes; files only yolo reads stay JSON. TOML keeps a one-line
table one line when a tool rewrites it, reads a version such as `3.10` as text when it is quoted,
and was already a dependency (`internal/tomlx`). A key in the legacy vocabulary written in a TOML
file is refused naming its replacement, from the conversion's own rename table
(`config.RenameDescriptors`); there are no aliases. A few renames, for orientation:

| Legacy | TOML |
| :--- | :--- |
| `packages`, `mise_tools` | `install.nix`, `install.mise` |
| `gpu`, `resources`, `network.ports`, `network.forward_host_ports` | `machine.gpu`, `machine.resources`, `machine.ports`, `machine.forward` |
| `env_sources` | `env.sources` (and `env.files`, `env.set`, `env.unset`) |
| `brokered` | `allow.<source>` (user) and `requests.<source>` (project) |
| `profile`, `profiles` | `active_provider`, `providers.<id>` and its `variants` |
| `loopholes.<p>.settings` | `allow.<p>` |

The legacy reader stays for a few releases. Until it goes, a config that launched as legacy JSONC
launches unchanged and means the same, and converting it is optional and exact
([Legacy configs keep working](rulings.md#legacy-configs-keep-working)). A launch over a legacy file offers
`yolo config migrate`; `"convert_later": true` written by hand in the legacy user file stops the
offer. What the migration converts and proves is [`config-migration.md`](../../design/config-migration.md).

## Declared call roots

**Call roots** are source context: the resource identifiers a selected call broker may
classify beneath, not permissions. The source name is the manifest's call-broker source,
not necessarily its pack name. A workspace using a declaration with `roots = "declared"`
can write:

```toml
[call_roots]
aws = ["s3://bkt/team/", "ce://host-login"]
```

The generic root grammar and selected source are validated; the classifier separately owns
the service grammar. A root never grants standing read access, relaxes a ceiling or bypasses
approval ([call-broker authority](../pack-brokers.md#2-terms),
[AWS admission](../aws-operation-broker/authority.md#service-isolation-principles)). Roots are workspace-only
and every declaring file must be contained in that workspace. An empty list is valid and
resets a lower readable list; other lists union in existing order, with duplicates within a
single authored list refused. Declaring filenames remain part of the gate's provenance.

**User-derived default roots.** A user `[scopes.<alias>]` entry whose `allow.always` grants read
(broad `"read"` or at least one `"read.<cell>"`, not negated by `never`) and whose resource matches
the declaring pack's `root_patterns` also admits that resource as a **read-only default root**, with
no workspace `call_roots` line and no per-workspace gate prompt ([user-derived default roots](../scoped-broker-policy/policy-and-scopes.md#user-derived-default-roots)).
It admits reads only: a write to it refuses naming `yolo config add call_roots.<source> <root> --project`.
Any covering workspace-approved root (exact duplicate or prefix ancestor) suppresses the default while
keeping workspace approval. A user read scope that does not match `root_patterns` stays policy-only.
`yolo config why call_roots.<source>`, `yolo check`, and `yolo access` name each default and its
origin, and a launch with an active default prints it with `(read-only)`. Neither form is a grant.

Edit with `yolo config add call_roots.aws ce://host-login --project`, validate with
`yolo config check`, then approve with host `yolo config apply`. Legacy JSONC
`brokered.<source>.roots` remains readable; `call_roots` is TOML-only and is refused in
legacy JSONC before normalization or migration. Raw `brokered` TOML and both spellings for
one source in a merged read refuse, naming each declaring file. `requests.<pack>.roots` is still a valued grant when
that pack declares it; it is not root context. `yolo config why call_roots.aws` shows the
canonical effective roots and their declaring locations.

`yolo config migrate` safely refuses declared roots before touching originals, naming the
TOML key: the declaring filename changes on conversion, and approval must not be silently
rebound. No roots are dropped or source identities migrated. See [RC-D73](rulings.md#RC-D73).

## Principles

1. **Name the decision, not the mechanism.** `push = ["main"]`, not a `{"kind": "branch", …}`
   grant object under a section called `brokered`.
2. **Say each fact once.** A key is the value it names; facts several entries share sit in one
   place (`every_model`).
3. **Write nothing that is the default**, and a convention is a line never written at all
   ([user-config.md](user-config.md#lines-you-never-write)).
4. **One switch, one place.** `packs` is the switch; a heading or a declaration never selects or
   grants anything.
5. **No value is a reserved string**, with one word excepted: `"native"`, for an agent left to
   its own login (`"off"` stands only where a string is never a legal value).
6. **Two words for two scopes:** `allow` and `requests`.
7. **Plural for a collection you fill, singular for one thing:** `packs`, `providers.<id>`,
   `mcp_servers.<name>`; `active_provider`, `allow.git`.
8. **An edit yolo makes changes only the bytes it was asked to** ([editing.md](editing.md)).

## What the config is not

- **Not a custom format, and not code.** TOML carries the shape; a manifest is data
  ([`pack-system.md`](../pack-system.md#grouped-pack-toml)).
- **Not a second approval path.** Which scope may hold which key, and what the config-change
  prompt approves, are the gate's ([`config-safety.md`](../config-safety.md)).
- **Not migrated automatically.** A launch offers the conversion; a person answers.
- **Not where a generated agent surface is edited.** `yolo config` is yolo's own config; an
  agent's rendered settings files are `yolo surface …` ([editing.md](editing.md#yolo-config-and-yolo-surface)).

## Which page answers which question

| Page | Question |
| :--- | :--- |
| [user-config.md](user-config.md) | What does the user config say: packs and their sources, conventions, providers and `active_provider`, the `allow` ceilings, a login pack's settings? |
| [project-config.md](project-config.md) | What does a project file say: install, mounts, machine, env, `requests`, named repositories, the local file? |
| [editing.md](editing.md) | Which command writes which key, and what does a write do to the file? |
| [validation.md](validation.md) | How is a config edit checked, and how does that differ from `yolo check`? |
| [rulings.md](rulings.md) | Why is it this way: every ruling and decision behind these pages, by id. |
| [`config-migration.md`](../../design/config-migration.md) | How legacy files become TOML (a design doc until the old reader is removed). |

## Where the code lives

- File names: `internal/paths/paths.go`.
- Selection and loading: `internal/config/load.go` (`LoadReadableConfig`, `resolveWorkspaceConfigPath`,
  `mergeLists`), `newreadableconfig.go` (`resolveUserConfigPath`, `config.d`, `format`, the
  sibling refusal), `userlayer.go`, `confignamestate.go`.
- The readable merge and removal spellings: `internal/config/readablemerge.go`, `removals.go`.
- The schema, its scopes and the rename table: `internal/config/schema.go`, `renames.go`,
  `readablevalidate.go`.
- The per-workspace files: `internal/config/workspacefile.go`, `importedfile.go`.
