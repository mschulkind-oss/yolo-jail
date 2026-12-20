---
title: "yolo's own config: a project's file"
status: current
stage: CURRENT
verified: 2026-12-20
verified_commit: d4170e8d1
covers:
  - internal/config/schema.go
  - internal/config/workspacescope.go
  - internal/config/validate_httpproxy.go
  - internal/config/readablevalidate.go
  - internal/config/removals.go
  - internal/config/mounts.go
  - internal/config/mountsrequest.go
  - internal/config/portforwards.go
  - internal/config/envsets.go
  - internal/config/readableallow.go
  - internal/config/readablenamed.go
  - internal/config/brokeredskipped.go
  - internal/config/workspacebrokergrants.go
  - internal/brokerscope/grant.go
  - internal/configmigrate/reposbinding.go
  - internal/ghbroker/scope.go
  - internal/ghbroker/workingset.go
  - internal/cli/requestrepos.go
  - internal/cli/allowrepos.go
  - internal/cli/run/offswitch.go
tags: [config, workspace, install, mounts, requests, repos, reference]
summary: "A project's yolo-jail.toml and yolo-jail.local.toml: what a project installs, mounts, sets on the machine and in the environment, what it requests of the user's logins, which other repositories it names, how the local file turns something off, and what a project file may not say."
---

# yolo's own config: a project's file

**Status:** Verified 2026-12-20 against `d4170e8d1`.

A project's file says what the project needs, inside what the user's config allows. It is
`yolo-jail.toml` at the workspace root, committed, with `yolo-jail.local.toml` beside it for this
machine ([README](README.md#the-files)). An agent in the jail may edit it; a change reaches the
jail through the config-change prompt at the next launch or `yolo config apply`. Most projects need
no file at all.

```toml
mounts = [                                # read-only unless write = true
  "~/code/acme-shared",                   # a bare path lands at /ctx/acme-shared
  { host = "~/x", at = "/ctx/x" },
  { host = "~/scratch", at = "/ctx/scratch", write = true },  # needs the user's [allow.mounts]
]

[install]
nix = ["postgresql", "just"]
mise = { node = "22", python = "3.12" }   # a version stays a string

[machine]
gpu = true                                # warns and starts without one where there is none
resources = { memory = "16g", cpus = 8 }
ports = [{ host = 8000, jail = 8000 }]    # the host reaches the jail's :8000
forward = [{ jail = 5432, host = 5432 }]  # the jail reaches the host's :5432 at localhost

[env]
files = ["~/.config/yolo-jail/secrets.env"]
set = { PAGER = "cat" }
unset = ["AWS_PROFILE"]

[requests.git]                            # from the user's [allow.git] on_request list
push = ["main"]
new_branches = true

[requests.github]
create_pr = true                          # on origin

[repos.shared]                            # a repository beyond this one's own remotes
repo = "github.com/acme/shared"
```

## The sections

- **`packs`** may name packs yolo ships, by bare name, when everything the pack and its `needs`
  add stays inside the jail; the config-change prompt shows what each one installs, and the user's
  `workspace_packs` setting can veto it ([workspace-packs.md](../workspace-packs.md)). A source form
  (a `git+` or `file://` URL, a local path, or a table entry) is refused; those belong in the user
  config. A bare name this build does not ship, or whose pack reaches outside the jail, is an error
  in `yolo config check` and is skipped with a warning at launch.
- **`mounts`** is one top-level list, so it sits before the first `[section]` (in TOML a bare key
  after a heading belongs to that table). An entry is a path, or a table with `host`, `at`,
  `write`, `optional` and `mode`. How a mount reaches each backend is
  [`context-mounts.md`](../context-mounts.md).
- **`[install]`**: `nix` packages (a name, or a table pinning `nixpkgs`, `version`, `url`,
  `outputs` or `platforms`) and `mise` tools by version. A change rebuilds the image.
- **`[machine]`**: `gpu` (`true`, or a table with `vendor`, `devices`, `capabilities`, `mode` and
  the vendor's own options), `resources`, `ports` and `forward`. A direction is a key, never a
  position in a string: `ports` entries are `{ host, jail }`, with optional `address` (the host
  interface) and `protocol` (`"tcp"` or `"udp"`), and `forward` entries are `{ jail, host }`.
- **`[env]`**: `files` (dotenv paths), `set`, `unset`, and `sources`, an ordered list whose entries
  are a dotenv path or `{ set = {…}, unset = […] }`, for when order across files and inline values
  matters. Values meant to stay out of reports go in `[env.secrets]`, which `yolo config secret`
  writes.
- **`[mcp_servers.<name>]`** and `[lsp_servers.<name>]` add servers for this project.
- **`[requests.<source>]`** asks for what the user's `allow.<source>.on_request` lists
  ([user-config.md](user-config.md#what-a-jail-may-do-with-your-logins)). `git` takes `push` (branch
  names or patterns), `push_tags` and `new_branches`; `github` takes `create_pr`, `create_issue`,
  `runs` (workflow files), `dispatch_workflows` and `approve_runs` (actors). A loophole pack with
  grant kinds takes its own: `[requests.journal]`. A request outside the user's ceiling is reported
  and skipped, naming the `yolo allow` line that would allow it; the jail runs without it. An
  HTTP auth proxy pack's `[requests.<pack>]` may also request `allowed_routes` and
  `allowed_methods`; those are refused, not skipped, when the user's `[allow.<pack>]` table is
  missing or does not cover them (`validate_httpproxy.go`; the keys are in
  [loophole-system.md](../loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack)).

Every key and its type is `yolo config-ref`.

## Named repositories

A project's unqualified `[requests.github]` lines (list or boolean) lower to one concrete identity:
the `<host>/<path>` that the clone's `origin` remote resolves to, and no other target
([GW-D79](../../design/github-write-scopes.md#GW-D79)). Any other repository joins by a named table:

```toml
[repos.infra]                             # yolo request repos infra github.com/acme/infra
repo = "github.com/acme/infra"

[repos.infra.requests.github]             # writes there come only from its own lines
runs = ["deploy.yml"]
```

**Origin-only lowering.** A broker opts in by declaring `unqualified_requests = "origin"` on its
`[brokered]` manifest table (`packs/github/loopholes/github-broker/loophole.toml`; refused on
any-host sources). Another named-host source without it keeps fan-out for unqualified lines, while
`[repos.<name>]` tables serve every selected named-host source. An unqualified GitHub line where
`origin` is absent or not on `github.com` is a config error naming the next step; it never falls
back to another remote, and `[repos.origin] repo` does not redirect it. Read scope does not shrink:
every remote and every named repository keeps its `read` grant and row. Both grant projections,
`ProduceReadableGateInput` and `WorkspaceBrokerGrantsOf`, narrow identically
(`TestTheWorkspaceGrantProjectionAgreesWithTheGate`).

**Table rules.** A `[repos.<name>]` table puts the repository in scope and requests read, for the
GitHub broker and for git's read scope alike ([user-config.md](user-config.md#what-a-jail-may-do-with-your-logins)).
Writes on it come only from lines under its own `[repos.<name>.requests.<broker>]`:

- `repo` is `<host>/<path>` (bare `owner/repo` is refused naming `github.com/owner/repo`). Omitting
  `repo` in a project file binds to the clone's remote of that name; if no such remote exists,
  validation refuses naming the clone's remotes and `yolo request repos <name> <host>/<path>`. A
  user-scope `[repos.<name>]` table requires `repo`.
- Declaring a name equal to a remote's name pins that table's lines and read to the declared `repo`;
  the remote stays in read scope as a remote, and unqualified lines remain on `origin`.
- `[repos.origin.requests.github]` is refused naming `[requests.github]`; `all` is refused as a
  table name; unknown keys under `repos.<name>` are refused; `requests` is project-only and `allow`
  is user-only. Git's lines sit directly under `[repos.<name>.requests]` (`push`, `push_tags`,
  `new_branches`), with no `.git` table (a `[repos.<name>.requests.git]` table is refused naming the
  direct form). Each lowers to git-broker grants on that name's identity alone, and `[repos.origin.requests]`
  Git lines mean `origin` alone, while unqualified `[requests.git]` still means every remote. A user
  `[repos.<name>.allow]` takes `always` and `on_request` Git tokens beside `fetch`, and meets a request by
  the repository its `repo` line admits. `yolo request repos.<name> <key> [resource] [--local]` and
  `yolo allow repos.<name> always|on_request <token>` write them.
- Retargeting a scalar `repo`, or an `origin` remote resolving elsewhere, is a new identity: the
  gate shows old and new and asks again. Gate and ceiling readers keep user and workspace `repos`
  tables apart instead of reading the merged `repos` map.

**Wildcard pattern `repo` (`RepoPattern`).** `repo` may put the whole-segment wildcard `*` in the
owner and/or repository segments, never the host, in both project and user configs
(`brokerscope.Admits`, [GW-D80](../../design/github-write-scopes.md#GW-D80)). A project pattern
table lowers one grant per line with the pattern as its repository, marked `RepoPattern = true`
(never enumerated and never `AnyRepo`), and is not handed to any-host sources (git needs exact
URLs). The gate prints what the pattern admits in plain words (`brokerscope.WildcardNote`). In the
broker, `grantRepoCovers` matches a marked grant by whole segments behind the scope and read floor,
and an unmarked grant only by exact `sameRepo`, so a legacy or previously recorded pattern grant
stays inert. `sameRepo` itself remains exact (such as for run head-repository checks).

**Scoped user ceilings.** A user `[repos.<name>.allow.<broker>]` table adds to `[allow.<broker>]`
for every repository its `repo` admits (by host and whole-segment match, so a literal segment never
admits a wildcard) and never narrows it; names meet only at the repository identity. The broker
checks the live identity-aware ceiling (`config.BrokeredGrantKindsForRepo` in
`internal/config/readableallow.go`, called from `internal/ghbroker/workingset.go`), so removing a
scoped table withdraws its authority at relaunch or `yolo config apply`. Scoped read policy ([`SBP-D3`](../scoped-broker-policy/README.md#SBP-D3)) is supported in config (`35524a7f4`) and
mediated by `github-broker` (`1a8f86dda`); `yolo allow repos.<alias>.<broker>` still refuses `read`
and points to `yolo allow <broker> always read`.

**Migration and refusal of `requests.<source>.repos`.** The old list, `requests.<source>.repos`, is
refused at load naming `[repos.<name>]` and `yolo config migrate` (its schema rows stay so
`yolo config migrate` and edit verbs can still load and convert the file). `yolo config migrate`
preserves the exact grant set before and after (reading the old-reach projection on the before side
only while an old spelling is present): it writes explicit lines for each listed repository and
each non-`origin` remote, printing each retained write as identity, file and key. Legacy `repo = "*"`
grants and legacy pattern entries or grants are not converted and stay in their old file with their
reason and next step. A TOML workspace holding no old spelling is not rewritten; its non-`origin`
remotes lose unqualified lines at the gate ([OQ-GW13](../../design/github-write-scopes.md#OQ-GW13)).

**Stored approvals and live changes.** Approval records are comparison baselines only and never hand
authority to a broker. Editing a config file revokes nothing in a running jail; changes take effect
at a fresh launch or host `yolo config apply`. Stored broker answers are never rewritten or expired
by a launch or migration (`yolo approve --revoke` ends them).

**Verification and unmeasured bounds.** Built 2026-11-12 as the first slice of
[`github-write-scopes.md`](../../design/github-write-scopes.md#8-which-repository-a-line-is-for)
(`0121997f1`, recorded in `28757f5a0`, plan retired). MEASURED: `just check-ci`, the full
integration suite (`e0ad3eaa0`), and a nested launch accepting `[repos.lib]` (`8a819c29e`), plus
permanent unit and integration tests covering the verbs, migration, gate, and broker. UNMEASURED:
native macOS, rootless reachability, a GitHub call under live authority, agent delivery, and the
hand-run CLI smoke of `yolo request repos …` / `yolo config migrate --dry-run` in a nested jail.

## No file at all

`yolo` in a folder with no project file runs with the user's config and the defaults.
`yolo init` writes a three-line pointer file only when asked, and writes no ignore file: `.yolo/`
keeps itself out of commits with its own `.gitignore`, and neither the project's `.gitignore` nor
the clone's `.git/info/exclude` is touched (`TestInitWritesThePointerFileOnly`).

## The local file, and turning something off

`yolo-jail.local.toml` is this machine's, uncommitted, merged after the project file. It is where a
project turns off something the user's config added. Because lists merge by union, "off" is a word
on the thing, never a shorter list ([README](README.md#how-layers-merge-and-how-a-layer-turns-something-off)):

```toml
mcp_servers.tavily = "off"        # the user's config adds it; not wanted here

[requests.journal]
off = true                        # keep the journal pack's loophole off in this workspace

[machine]
resources = { memory = "32g" }
```

`yolo config unset mcp_servers.tavily --local` writes the first line ([editing.md](editing.md)).

## What a project file may not say

A project file is the agent's to edit, so nothing that decides where inference goes or what a jail
may do with the user's logins is accepted in it. A user-only key there is refused with the
`yolo config set <key> <value> --user` line that writes it in the user config, or a key's own verb
(`readablevalidate.go`). The user-only keys are the top-level keys
`config.WorkspaceUserScopeOnlyKey` lists in `workspacescope.go` (among them `programs`, `setup`,
`setups`, `cache_relocations`, `perf_logging`, `workspace_packs` and the `host_*` keys), the
readable schema's `pack_sources`, `allow` and `active_provider`, and a provider's selection and
routing keys (`name`, `alias`, `model`, `via`, `variants`, `endpoints` and their kin;
`readableProviderScope`). A provider's model facts may be written in either scope.

Some keys a project might want stay refused for a structural reason a consent cannot answer:

| Keys | Why a project file may not hold them |
| :--- | :--- |
| `host_wrappers`, `host_apply_on_launch`, `host_management`, `promotion_target` | machine-wide |
| `perf_logging` | read before the workspace config loads |
| a loophole's install, `env`, `doctor_cmd` | reach a host daemon |
| `cache_relocations`, source-bearing `host_files`, a provider's `base_url` | agent-editable, and `base_url` steers inference and credentials |

The one widening a project may request is a writable mount, under the user's `[allow.mounts]`
ceiling. It is read from the file that declares it, never from an included file, and never from a
legacy JSONC workspace file; the config-change prompt shows it in red. The ruling and the
alternatives it replaced are [rulings.md](rulings.md#a-writable-mount-from-a-workspace).

## Where the code lives

- Scope of each key and the refusal: `internal/config/schema.go` (`ReadableSchemaKeys`,
  `readableProviderScope`), `workspacescope.go`, `readablevalidate.go`. Workspace-selected packs:
  `internal/config/workspacepacks.go`.
- Mounts and the writable request: `internal/config/mounts.go`, `mountsrequest.go`,
  `mountsrequestbind.go`. Ports: `portforwards.go`, and `readablemerge.go`'s `PublishPortSpec`. Env: `envsets.go`,
  `envsources.go`.
- Requests, skips and named repositories: `internal/config/readableallow.go`, `brokeredskipped.go`,
  `validate_httpproxy.go`, `readablenamed.go`, `workspacebrokergrants.go`; pattern grants: `internal/brokerscope/grant.go`;
  broker matching and live ceiling: `internal/ghbroker/scope.go`, `workingset.go`; migration:
  `internal/configmigrate/reposbinding.go`; verbs: `internal/cli/requestrepos.go`, `allowrepos.go`.
- The off switches: `internal/cli/run/offswitch.go`.
