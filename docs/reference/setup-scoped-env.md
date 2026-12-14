---
title: "Setup-scoped environment variables"
status: accepted
stage: CURRENT
verified: 2026-12-14
verified_commit: f5e27c266
covers:
  - internal/configmigrate/lower.go
  - internal/config/envdiagnostic.go
  - internal/cli/configwhy.go
  - internal/config/envlayers.go
  - internal/config/envsets.go
  - internal/config/envsources.go
  - internal/config/envsourcescope.go
  - internal/config/schema.go
  - internal/config/validationprojection.go
  - internal/config/inherit.go
  - internal/config/envprivateredact.go
  - internal/config/envlocate.go
  - internal/cli/host.go
  - internal/cli/configsecret.go
tags: [config, env, setups, secrets]
summary: "How config env selects setup-specific operations while preserving layer order, public/private membership and nested-jail isolation."
---

# Setup-scoped environment variables

**Status:** Implemented candidate, not yet landed on main. Combined gates and landing remain.
Verified 2026-12-14 against `f5e27c266`. MEASURED with loader, projection,
validation and command regressions, plus a rootful Podman nested-to-nested launch.
This observation does not establish rootless networking or macOS execution.

Config env can apply to every setup or only to a matching kind of environment, confinement
or named setup. This keeps container-only paths and hostnames out of host and guest commands.
Setup selection does not change the [public/private env contract](providers.md#the-two-env-sets-public-and-private).

`yolo config-ref` owns the complete key vocabulary. This reference explains how its env
blocks compose. [Named setups](named-setups.md) owns setup definitions and selection;
[config editing](config/editing.md) owns the editing commands.

## Selectors

Unscoped `[env]` applies everywhere. The optional class blocks select:

- `[env.container]`: container setups (`setup.KindJail`).
- `[env.guest]`: guest setups (`setup.KindGuest`).
- `[env.host]`: unconfined host setups (`setup.KindHost`).

`[env.for.<target>]` selects a confinement identifier or an exact built-in/custom setup
name. A custom name must have a valid user-scope setup definition. A workspace can refer
to that definition, but cannot define a setup itself. A selector grants no setup capability.
`yolo setup list` names the setups available to the user.

Every selected block has the ordinary public `sources`, `files`, `set` and `unset` fields,
plus its own private `secrets` table, whose fields are `files` and `set` only.
For example:

```toml
[env.set]
TOOLS_MODE = "shared"

[env.container.set]
TOOLS_MODE = "container"

[env.for.podman.set]
TOOLS_MODE = "podman"

[env.for.podman-self.set]
TOOLS_MODE = "podman-self"
```

A `podman-self` launch uses the last assignment in this example. A host launch uses
`shared`. The same shapes support private declarations, such as
`[env.container.secrets.set]`; a matching selector does not make a private value public.

## Order and membership

The resolver walks config layers in their merge order, with user config before workspace
config. Within each layer it applies:

1. Unscoped env.
2. The matching class block.
3. The matching confinement block under `for`.
4. The exact setup block under `for`.

If the confinement and setup have the same name, their one `for` block runs once.
A later config layer wins within a set even when its declaration is less specific.
For example, a workspace `[env.set] TOOLS_MODE = "workspace"` overrides the user's
`[env.for.podman-self.set] TOOLS_MODE = "podman-self"`.

The same layer order applies when every declaration is unscoped. If the user sets
`C = "user"` in `[env.set]` and a later workspace dotenv file assigns `C=devfile`, the
workspace file wins. Earlier unscoped `set` operations no longer run in a global phase after
all files, as they did in the former flattened implementation.

A legacy null-list reset removes earlier source/file lists, including their inline source
entries. It leaves a surviving native `env.set` assignment at its original layer; that
assignment still precedes a later workspace file. Converting the null to `sources = []`
preserves the ordered walk and resolved values after each piecemeal conversion, in either
file-conversion order. This is the [migration invariant](config/rulings.md#RC-D50), rather
than a promise to retain the former global phase order.

Within a block, the order is public `sources`, public `files`, public `set`, private
`files`, private `set`, then public `unset`. Entries in each list retain their order.
A later assignment replaces an earlier assignment **within the same set**. Assigning a
name in the other set does not move it: a name remaining in both sets refuses the launch.
`unset` removes the name from both sets. A later assignment can cancel that removal.

## Explicit ordered layers and resets

The public `env.layers` form records env operations without flattening their owners.
Each array element is an ordinary env block, including optional selectors and private
fields. It is accepted authored input as well as the form used when env blocks merge.

```toml
[[env.layers]]
[env.layers.container.set]
TOOLS_MODE = "first-layer-specific"

[[env.layers]]
[env.layers.set]
TOOLS_MODE = "second-layer-broad"
```

A container resolves this to `second-layer-broad`. A sequence A, B, A remains three
operations; merging does not union-deduplicate layers. The file and inline operations stay
symbolic through merge and serialization. Neither step hydrates dotenv values.

A table containing `layers` cannot also contain native env fields or selectors. Elements
cannot contain another `layers` array. Malformed elements and unknown keys are refused.

List resets act during config composition, separately from variable removal at hydration:

- In a same-config-scope readable merge, an empty public `files` or `sources` list resets
  earlier public file/source lists at that same selector. Empty private `secrets.files`
  and public `unset` reset their corresponding earlier lists there.
- An empty `env.layers` resets the earlier sequence in a same-scope readable merge.
- Workspace empty lists do not erase the user's earlier lists. Same-scope resets do not
  erase other selectors' operations or unrelated inline `set` fields.
- Legacy null-list resets retain their existing meaning when lowered from legacy config.
  TOML uses empty lists instead of null.

An empty dotenv list does not remove a variable by name. Use the selected block's `unset`
for that. See [config merge rules](config/README.md) for file scopes and composition.

## Validation and file access

All blocks are validated, including inactive ones: types, variable names, selector names
and workspace path boundaries. Relative dotenv paths anchor beside the declaring file,
including an include's own directory. Workspace paths must resolve inside the workspace,
with symlink escapes refused. User-scope paths may name files outside the workspace.

Only active blocks open their dotenv files. An inactive missing file produces no hydration
warning. An active missing or unreadable file warns and is skipped. The host reader also
drops an unanchored relative entry rather than resolving it against a workspace-controlled
current directory.

Run `yolo config check` after editing. `yolo host env --setup <host-setup>` uses the same
host setup selector as host exec, including a host-valued `YOLO_SETUP`. `yolo check` predicts
the environment for its selected setup. `yolo config why` retains declaration origins;
private inline values are redacted, including indexed layer paths.

Native queries such as `yolo config why env.files` or
`yolo config why env.container.set.TOOLS_MODE` show symbolic declarations across layers
with their original writers. They do not read dotenv files or resolve a launch environment.
The diagnostic identifies this declaration view because later files, selectors and removals
can change the runtime result. `yolo config why env.layers` retains the actual ordered layout;
list resets do not resurrect removed entries in native-path queries.

## Private inheritance and inline remedies

Nested inheritance removes every private `secrets` subtree, including its names, values
and file entries, at every selector and layer. Preflight inheritance excludes env entirely.
Nested public env retains class, confinement and built-in selectors. It drops custom setup
selectors alongside their non-inherited setup definitions, so the inherited config validates
without granting new setup capabilities. Projection does not read dotenv files.

`yolo config secret NAME` and `yolo config unsecret NAME` move an inline declaration between
the sets **inside its existing env block and layer**. `--drop` keeps the other set's copy
instead of moving the source. Scoped and indexed inline sites remain addressable; moves
never print a value. Lookup does not open inactive scoped dotenv files merely to find an
inline name. These inline guarantees do not add per-name discovery inside scoped dotenv
files; file-entry editing and ordinary dotenv moves retain their existing supported forms.

## Implementation anchors and limits

`ResolveEnvForSetup` and `HydratedEnv` in `internal/config` own resolution and membership.
`mergeEnvironmentLayers` preserves ordered operations, `validateReadableEnvironment`
checks selectors, and `FilterInherit` enforces the nested/preflight boundaries.
`RedactPrivateEnvValues` covers ordinary and indexed private inline tables. Host composition,
Run's profile channel and check use the selected setup rather than separate env rules.

The HTTP auth proxy is a separate transport mechanism. Ordinary `FLAPBOARD_URL` and
`FLAPBOARD_TOKEN` discovery should work transparently with the proxy; `FLAPBOARD_AUTH=proxy`
suppresses client authentication and is the wrong mode for that path. This env implementation
does not establish real-client integration or claim an operator config migration. The
[active two-part design](../design/flapboard-auth-loophole-and-setup-scoped-env.md)
owns proxy authentication and integration; this reference describes the implemented env system only.
