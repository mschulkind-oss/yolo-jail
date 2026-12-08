---
title: "Stop workspace empty lists from wiping user-scope config"
date: 2026-12-08
status: accepted
stage: DECIDED
next: "Execute Tasks t1–t4 in workspace-empty-list-preservation-plan.md (policy split, scope-boundary merge unification, yolo check and yolo config why alignment, regression tests, and docs/reference/config updates)"
tags: [config, merge, scopes, toml, workspace, user-config]
summary: "Owner ruling (2026-12-08) and settled design: across the user-to-workspace scope boundary, an explicit empty list ([]) in a workspace config (yolo-jail.toml, yolo-jail.local.toml, or their includes) never wipes user-scope additive lists (mounts, install.nix, env.files, env.sources, machine.ports, packs, etc.). Intra-user-scope resets, intra-workspace-scope resets (including call_roots.* and requests.*), and intentional cross-scope overrides (security.blocked_tools = [] and per-entry nested lists) stay intact."
vantage:
  status-chip: true
---

# Stop workspace empty lists from wiping user-scope config

**Status:** 2026-12-08. Nothing built yet. Evidence verified against `d4170e8d1`.

> **In short.** An empty list (`[]`) in a workspace config means "this project adds nothing" —
> never "delete everything the user configured globally." Empty-list resets remain valid *within*
> user scope and *within* workspace scope, and for explicitly cross-scope-clearable keys such as
> `security.blocked_tools`, but never wipe user-scope additive lists across the user → workspace
> boundary.

**Why it matters.** Leftover scaffolding or a cleared project list such as `mounts = []` in
`yolo-jail.toml` silently deletes unrelated user-scope entries (for example,
`~/.config/flapboard/token -> /ctx/flapboard-token` from `~/.config/yolo-jail/config.toml`).
The owner ruled on 2026-12-08: *"I keep getting bitten by this... but it shouldn't break
user-configured things. this will break all sorts of things?"*

**The shape.** Separate intra-workspace composition from the user → workspace boundary merge,
restrict cross-scope empty-list clearing in `config.ReadableRemovalPolicies()` to an explicit
opt-in allowlist (defaulting every `RemovalEmptyList` rule to within-scope only), and route both
`LoadReadableConfig` and `MergeConfigWithSources` (`yolo check`) through that one merge seam.

**Cost.** Workspace configs can no longer use `[]` to wipe a user's additive lists (`mounts`,
`install.nix`, `env.files`, etc.). Existing tests that asserted workspace `install.nix = []`
wipes user `install.nix` are updated to assert preservation.

**Start at [§2](#2-scope-boundary-merge-model)** — the two-step composition rule. Every detail
falls out of it.

**Needs your ruling:** None. The owner ruled the behavioral boundary on 2026-12-08 ([WE-D1](#WE-D1));
mechanism details ([WE-D2](#WE-D2)–[WE-D5](#WE-D5)) are designer decisions reversible by the owner.

**Reads with:** [`workspace-empty-list-preservation-plan.md`](workspace-empty-list-preservation-plan.md)
(the companion build hand-off), [`../reference/config/README.md`](../reference/config/README.md)
(the config merge reference), and [`../reference/config/rulings.md`](../reference/config/rulings.md#RC-D52)
(`RC-D52`, which this supersedes for workspace-over-user additive lists).

---

## 1. Root cause in the current tree

Today, `internal/config/removals.go` (`ReadableRemovalPolicies`) marks ~52 list paths with
`RemovalEmptyList`. When a TOML file is parsed (`internal/config/newreadableconfig.go`),
`readableResetTree` and `markReadableRemovalValues` set `srcNode.clearList = true` on every
empty list at one of those paths.

During composition, `composeReadableAuthoredConfigWithTrial` (`internal/config/load.go:658`)
loads the user scope and hands it straight to `loadReadableWorkspaceConfigOverWithInputUse`
(`internal/config/load.go:517`), which merges `yolo-jail.toml` and `yolo-jail.local.toml` directly
onto the user scope via `mergeReadableConfigMode(..., clearEmptyLists: true)`
(`internal/config/readablemerge.go:407`). At `readablemerge.go:468`, any `overrideListNode.clearList`
or `clearEmptyLists && len(overrideList) == 0` replaces `baseList` with `overrideList` (`[]`).

Two consequences follow:

1. **Silent user-config wipe.** Writing `mounts = []`, `install.nix = []`, `env.files = []`,
   `env.sources = []`, `env.secrets.files = []`, `env.unset = []`, `machine.ports = []`,
   `machine.forward = []`, `devices = []`, `writable_home_dirs = []`, `host_files = []`,
   `host_path = []`, `packs = []`, or `required_capabilities = []` in `yolo-jail.toml` or
   `yolo-jail.local.toml` wipes every user-scope entry for that key.
2. **Loader vs. `yolo check` skew.** `yolo check` (`internal/cli/check/check.go:648`) merges
   user and workspace configs through `config.MergeConfigWithSources` (`internal/config/sources.go:312`),
   which calls legacy `mergeConfig` (union-only, never clears lists), while
   `workspaceEmptyListResetWarnings` (`internal/cli/check/check.go:665`) warns that the effective
   value is `[]`. The two paths already disagreed.

## 2. Scope-boundary merge model

Config composition has **three** distinct stages, not two:

1. **Intra-user-scope composition** (`config.toml` → `include_if_found` → `config.d/*.toml` →
   `--user-layer` / `.imported.toml` / trial layer, and inherited user scope in nested launches):
   every `RemovalEmptyList` path retains full empty-list reset semantics. A user's
   `config.d/override.toml` or `--user-layer` may still clear `config.toml` with `[]`.
2. **Intra-workspace-scope composition** (`yolo-jail.toml` → its `include_if_found` →
   `yolo-jail.local.toml` → its `include_if_found`):
   every `RemovalEmptyList` path retains full empty-list reset semantics *within* workspace scope.
   For example:
   - `yolo-jail.local.toml` writing `install.nix = []` clears a package declared in committed
     `yolo-jail.toml`, yielding a workspace contribution of `[]`.
   - `yolo-jail.local.toml` writing `call_roots.aws = []` or `requests.git.push = []` clears
     `yolo-jail.toml`'s workspace-only list.
   - `yolo-jail.toml` writing `install.nix = []` followed by `yolo-jail.local.toml` writing
     `install.nix = ["b"]` yields a workspace contribution of `["b"]`.
3. **User → workspace boundary merge** (composed workspace scope over composed user scope):
   an empty list (or carried `clearList` bit) in the composed workspace config clears the
   user-scope list **if and only if** the path's removal rule explicitly permits cross-scope
   clearing ([§3](#3-path-classification-and-default-safe-policy)). For every other list path:
   - The merge suppresses `clearList` and performs normal union-merge (`mergeLists(userList, wsList)`).
   - The workspace's `clearList` bit does **not** propagate onto the merged `srcNode` (only a
     user-scope `clearList` bit is preserved).
   - If the user list is `["u"]` and the composed workspace list is `[]`, the effective list is
     `["u"]`.
   - If the user list is `["u"]` and the composed workspace list is `["b"]` (even if
     `yolo-jail.toml` wrote `[]` and `yolo-jail.local.toml` wrote `["b"]`), the effective list is
     `["u", "b"]`.
   - If the user list is absent or empty and the workspace writes `[]`, the effective list is `[]`.
   - After the cross-scope merge, `keepUserOffSwitchesOff`, `lowerReadableCallRoots`, the
     per-workspace file (`applyWorkspaceFile`), and `applyRequiredSourceLocksNode` run as today.

### `env.sources` and `env.files` alignment

`alignEnvForMerge` (`internal/config/envlowering.go`) aligns `env.sources` and `env.files` under
one key before walking tables, and `canonicalEnvReset` rewrites an empty merged `env.sources` to
`env.files`. Because neither `env.sources` nor `env.files` is cross-scope-clearable:

- User `env.files = ["~/u.env"]` + workspace `env.files = []` → `["~/u.env"]`.
- User `env.sources = ["~/u.env"]` + workspace `env.files = []` → aligned to `env.sources`,
  union-merged without clearing → `["~/u.env"]`.
- User `env.files = ["~/u.env"]` + workspace `env.sources = []` → aligned to `env.sources`,
  union-merged without clearing → `["~/u.env"]`.
- User `env.files = ["~/u.env"]` + `yolo-jail.toml` `env.files = ["p.env"]` + `yolo-jail.local.toml`
  `env.files = []` → workspace composes to `[]`, cross-scope merge preserves `["~/u.env"]`.
- `canonicalEnvReset` only runs when the merged list is actually empty, so preserved user entries
  are untouched.

### Nested launches and legacy JSONC

- **Nested launches:** `LoadConfigWithoutWorkspaceFile` uses the same cross-scope merge when
  composing the inherited user scope handed to a jail. Inside the jail, an inner workspace's `[]`
  crosses the same user → workspace boundary and cannot wipe the inherited user scope.
- **Legacy JSONC:** `RemovalEmptyList` remains the removal policy for `LowerLegacyNulls`
  (`internal/config/nulllowering.go`), so `yolo config migrate` and inherited delivery continue to
  lower legacy `null` entries cleanly (`RC-D50`, `RC-D52`). A legacy JSONC `[]` never cleared
  lower layers and continues not to.

## 3. Path classification and default-safe policy

`internal/config/removals.go` (`ReadableRemovalPolicies`) is the single authority for list removal
semantics. Each `RemovalRule` with `Policy: RemovalEmptyList` defaults to **within-scope only**
(`CrossScope: false` — fail-safe for every future additive list key). Only paths explicitly marked
cross-scope-clearable clear across the user → workspace boundary.

| Category | Paths | Intra-scope `[]` clears? | Workspace `[]` clears user? | Rationale |
| :--- | :--- | :--- | :--- | :--- |
| **Cross-scope additive collections** | `packs`, `mounts`, `install.nix`, `machine.ports`, `machine.forward`, `env.sources`, `env.files`, `env.secrets.files`, `env.unset`, `devices`, `writable_home_dirs`, `host_files`, `host_path`, `required_capabilities` | Yes | **No** | User-configured global environment, packs, mounts, env, ports, and devices must never be wiped by a workspace `[]` ([WE-D1](#WE-D1)). |
| **Intentional cross-scope disable** | `security.blocked_tools` | Yes | **Yes** | A workspace may legitimately turn off user-configured `blocked_tools` / `guardrails` shims (`RC-D52`, owner request). |
| **Per-entry nested lists inside named tables** | `mcp_servers.*.command`, `mcp_servers.*.args`, `mcp_servers.*.oauth.scopes`, `mcp_servers.*.requires_env`, `providers.*.capabilities`, `providers.*.every_model.{thinking,accepts}`, `providers.*.models.*.{thinking,accepts}`, `model_facts.*.{thinking,accepts}` | Yes | **Yes** | Fields inside an explicitly named entry (e.g., overriding `[mcp_servers.foo]`'s `args = []`), never top-level resource scaffolding. |
| **Workspace-only lists** | `call_roots.*`, `skill_imports.*.only`, `requests.git.{push,push_tags}`, `requests.github.{runs,dispatch_workflows,dispatch_refs,approve_runs,approve_fork_runs,releases,projects,repos}`, `requests.*.repos` | Yes | N/A (absent in user scope) | `yolo-jail.local.toml` clearing `yolo-jail.toml` works unchanged. |
| **User-only lists** | `allow.*.{always,on_request,never}`, `scopes.*.allow.*`, `repos.*.allow.*`, `repos.*.allow.*.*`, `workspace_sets.*.workspaces`, `providers.*.variants.*.capabilities` | Yes | N/A (refused in workspace scope) | `config.d/*.toml` / `--user-layer` clearing `config.toml` works unchanged. |
| **Per-file / list-element fields** | `include_if_found`, `install.nix.*.{outputs,platforms}`, `env.sources.*.unset` | Yes | N/A (consumed per-file or inside list elements) | Never merged by key across scopes. |

## 4. Diagnostics, inspection, and single merge authority

### Single merge seam (`LoadReadableConfig` and `MergeConfigWithSources`)

`MergeConfigWithSources` (`internal/config/sources.go:312`, called by `yolo check`'s
`mergeScopes`) must call the exact same cross-scope merge function as
`loadReadableWorkspaceConfigOverWithInputUse` (`internal/config/load.go`). This guarantees
`yolo check`, `yolo config why`, `yolo config dump`, and jail launches never disagree about what
effective config a workspace produces.

### `yolo check` (`workspaceEmptyListResetWarnings`)

`workspaceEmptyListResetWarnings` (`internal/cli/check/check.go:665`) currently warns on every
path where `wsSrc.ClearsList("config." + keyPath)` is true and the user list is non-empty,
claiming `(effective value is [])`.

Under the new rule:

- For additive lists (`mounts`, `install.nix`, `env.files`, etc.), the effective value is **not**
  `[]` — it preserves the user-scope list. `yolo check` must **not** emit a reset warning for
  these paths.
- For cross-scope-clearable paths (`security.blocked_tools`, or a named entry's nested list),
  workspace `[]` *does* reset the user-scope list to `[]`, so `workspaceEmptyListResetWarnings`
  continues to warn **only** when the path's removal rule actually permits cross-scope clearing.

### `yolo config why`

When user `config.toml` sets `mounts = [{ host = "...", at = "..." }]` and workspace
`yolo-jail.toml` sets `mounts = []`:

- `yolo config why mounts` prints the preserved user-scope mount(s) as the effective value (never
  `[]`), and lists both writers (`yolo-jail.toml` and `~/.config/yolo-jail/config.toml`) from
  `sources.Locations("config.mounts")`.
- `yolo config why mounts[0]` attributes the surviving item exclusively to
  `~/.config/yolo-jail/config.toml`.

### `yolo config unset`

`yolo config unset <list-key> --project` (`internal/cli/configeditverbs.go:531`) continues to
write `<list-key> = []` in TOML. In `yolo-jail.local.toml` this clears `yolo-jail.toml`'s entries
while preserving user-scope entries; in `yolo-jail.toml` it clears any lower workspace layer while
preserving user-scope entries; with `--user` in `config.d/` it clears `config.toml`. No verb
signature changes.

## 5. Forbidden behavior and observable done criteria

**Forbidden behavior:**

- A workspace file (`yolo-jail.toml`, `yolo-jail.local.toml`, or any file they include) must never
  wipe a user-scope additive list via `[]`.
- A workspace `srcNode.clearList` flag on an additive list must never cross the user → workspace
  boundary or clear user items during `mergeReadableConfigWalk`.
- `yolo check` must never emit a warning claiming `effective value is []` for an additive list
  whose user-scope entries were preserved.
- No `YOLO_ALLOW_*` hatch or opt-in flag is added; this is the unconditional merge rule.

**What done looks like:**

- A workspace writing `mounts = []`, `install.nix = []`, `env.files = []`, `env.sources = []`,
  `env.secrets.files = []`, `env.unset = []`, `machine.ports = []`, `machine.forward = []`,
  `devices = []`, `writable_home_dirs = []`, `host_files = []`, `host_path = []`, `packs = []`,
  or `required_capabilities = []` preserves all user-scope entries in `LoadReadableConfig`,
  `MergeConfigWithSources`, `yolo config why`, `yolo check`, and jail launches.
- A three-layer config (user `["u"]` → `yolo-jail.toml` `["p"]` → `yolo-jail.local.toml` `[]`)
  yields `["u"]` (local clears project, user is preserved); and (user `["u"]` → `yolo-jail.toml`
  `[]` → `yolo-jail.local.toml` `["l"]`) yields `["u", "l"]`.
- `security.blocked_tools = []` in workspace still clears user-scope `security.blocked_tools`,
  and `yolo check` still warns on that reset.
- Intra-user `[]` (`config.d/*.toml`, `--user-layer`) and intra-workspace `[]` (`call_roots.*`,
  `requests.*`, `yolo-jail.local.toml` over `yolo-jail.toml`) continue to clear within their scope.
- [`../reference/config/README.md`](../reference/config/README.md) and
  [`../reference/config/rulings.md`](../reference/config/rulings.md) record the 2026-12-08 owner
  ruling (`RC-D76`), superseding `RC-D52` for workspace-over-user additive lists.

## 6. Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="WE-D1"></a>WE-D1 | **Owner ruling:** Across the user → workspace scope boundary, an empty list (`[]`) in a workspace config (`yolo-jail.toml`, `yolo-jail.local.toml`, or their includes) must never wipe user-scope additive lists (`mounts`, `install.nix`, `machine.ports`, `machine.forward`, `env.sources`, `env.files`, `env.secrets.files`, `env.unset`, `devices`, `writable_home_dirs`, `host_files`, `host_path`, `packs`, `required_capabilities`). Owner (2026-12-08): *"I keep getting bitten by this... but it shouldn't break user-configured things. this will break all sorts of things?"* Supersedes [`RC-D52`](../reference/config/rulings.md#RC-D52) for workspace-over-user additive lists; to be recorded as `RC-D76` in `docs/reference/config/rulings.md` on landing. | 2026-12-08 | [§2](#2-scope-boundary-merge-model), [§3](#3-path-classification-and-default-safe-policy) | Pending |
| <a id="WE-D2"></a>WE-D2 | *Designer decision (reversible by the owner):* **Compose workspace scope before merging onto user scope.** `yolo-jail.toml` and `yolo-jail.local.toml` (with their includes) compose first with intra-workspace empty-list resets enabled, then the composed workspace config merges onto user scope across the scope boundary. This preserves intra-workspace clearing (`yolo-jail.local.toml` clearing `yolo-jail.toml`, including `call_roots.*` and `requests.*`) while never letting any workspace `[]` wipe user-scope additive lists. | 2026-12-08 | [§2](#2-scope-boundary-merge-model) | Pending |
| <a id="WE-D3"></a>WE-D3 | *Designer decision (reversible by the owner):* **Default-safe cross-scope allowlist in `ReadableRemovalPolicies()`.** Every `RemovalEmptyList` rule defaults to within-scope only (`CrossScope: false`); only `security.blocked_tools` and per-entry nested lists inside named tables (`mcp_servers.*.{command,args,oauth.scopes,requires_env}`, `providers.*.capabilities`, `providers.*.every_model.{thinking,accepts}`, `providers.*.models.*.{thinking,accepts}`, `model_facts.*.{thinking,accepts}`) opt in to cross-scope clearing. | 2026-12-08 | [§3](#3-path-classification-and-default-safe-policy) | Pending |
| <a id="WE-D4"></a>WE-D4 | *Designer decision (reversible by the owner):* **Unify `MergeConfigWithSources` onto the cross-scope merge seam.** `config.MergeConfigWithSources` (used by `yolo check`) calls the same cross-scope merge function as `LoadReadableConfig`, eliminating loader-vs-check skew. | 2026-12-08 | [§4](#4-diagnostics-inspection-and-single-merge-authority) | Pending |
| <a id="WE-D5"></a>WE-D5 | *Designer decision (reversible by the owner):* **Gate `yolo check`'s `workspaceEmptyListResetWarnings` on cross-scope-clearable paths only.** `yolo check` stops emitting false reset warnings for additive lists (`mounts`, `install.nix`, `env.files`, etc.) and warns only when a workspace `[]` actually resets a non-empty user-scope list (e.g., `security.blocked_tools = []`). | 2026-12-08 | [§4](#4-diagnostics-inspection-and-single-merge-authority) | Pending |
