---
title: "Workspace-selected packs — which shipped packs a repository's config may select"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: d6e0b8df6
covers:
  - internal/packdecl/workspaceverdict.go
  - internal/packdecl/kinds.go
  - internal/config/workspacepacks.go
  - internal/config/packs.go
  - internal/config/validate.go
  - internal/config/snapshot.go
  - internal/config/selectedpacks.go
  - internal/config/schema.go
  - internal/config/inherit.go
  - internal/packload/packload.go
  - internal/cli/run/packs.go
  - internal/cli/run/preflight.go
  - internal/cli/host.go
  - internal/entrypoint/readiness.go
  - internal/setupcensus/configkeys.go
  - internal/cli/config_ref.txt
  - userguide/reference/settings-per-setup.md
tags: [packs, workspace, scope, trust, config, mcp]
summary: "How a repository's committed workspace config may select shipped packs by bare name when every contribution in the pack (and its needs closure) stays inside the jail: the default-refused per-kind and per-instance verdicts, selection union and ordering, the user-scope workspace_packs veto, approval-block disclosure, check-vs-launch behavior, and host omission."
---

# Workspace-selected packs — which shipped packs a repository's config may select

**Status:** Verified 2026-12-03 against `d6e0b8df6`. **MEASURED:** unit tests covering
default-refused kind/hook verdicts and all 7 per-instance checks
(`internal/packdecl/workspaceverdict_test.go`, `internal/packdecl/brew_test.go`), shipped-pack
partition, ordering, `workspace_packs` veto, check-error vs launch-skip split, and approval-block
rendering (`internal/config/workspacepacks_test.go`), launch provenance/veto notices
(`internal/cli/run/workspacepacks_test.go`), `yolo host --` omission notice
(`internal/cli/host_workspacepacks_test.go`), and readiness refusal provenance
(`internal/entrypoint/readiness_workspacepack_test.go`). **UNMEASURED:** live nested-jail
launch/attach end-to-end run and macOS setups (see [Unverified](#unverified)). All five design
decisions ([WP-D1](#WP-D1)–[WP-D5](#WP-D5)) are designer decisions reversible by the owner.

A repository's workspace config (`yolo-jail.toml` or `yolo-jail.local.toml`, and their legacy
JSONC/JSON equivalents) may select a pack yolo ships, by bare name, when every contribution in it
and its `needs` closure stays inside the jail ([WP-D1](#WP-D1)). Shipped content is yolo's own and
a bare name fetches nothing, so a repository gets to *choose* among content yolo already vouches
for, and nothing more. The collaborator approves that choice in the config-change prompt they
already answer, with a labeled footprint block showing what each added pack installs and
configures ([WP-D2](#WP-D2)).

Two terms:

- **Workspace-selected pack** — a pack named in `packs` in a workspace config. Not a pack the user
  selects at user scope that happens to be used in this workspace, and not the per-workspace file
  in `~/.config/yolo-jail/workspaces/`, which is user scope
  ([the per-workspace file](storage-and-config.md#the-per-workspace-file)).
- **Workspace verdict** — the per-kind answer to "may a workspace-selected pack carry this
  contribution": *admitted* or *refused*, with a reason. Not a trust level and not an approval; it
  is a static fact about the kind, plus a per-instance check for the few kinds where the instance
  decides.

**Reads with:** [`pack-system.md`](pack-system.md#oq-pk1-background) (the background to
[OQ-PK1](pack-system.md#oq-pk1)),
[`mcp-configuration.md`](mcp-configuration.md#OQ-MP7) (the motivating `chrome-devtools` case and
retired `mcp_presets`),
[`config-safety.md`](config-safety.md) (the config-change gate consent rides on),
[`config-approval-presentation.md`](config-approval-presentation.md) (the structured presentation
holding the Workspace packs footprint block),
[`misguided-agent-principle.md`](misguided-agent-principle.md) (the threat model),
[`workspace-git-skills/README.md`](workspace-git-skills/README.md) (separate workspace Git skill
imports).

| Part | Lives in |
| :--- | :--- |
| Per-kind verdicts on `Footprint` | [`internal/packdecl/kinds.go`](../../internal/packdecl/kinds.go) |
| Hook verdicts, `ProviderKeyIndex`, `CheckWorkspaceAdmission` | [`internal/packdecl/workspaceverdict.go`](../../internal/packdecl/workspaceverdict.go) |
| Workspace-pack evaluation, `workspace_packs` policy, approval block, host read-only probe | [`internal/config/workspacepacks.go`](../../internal/config/workspacepacks.go) |
| Effective pack loading, validation (`ValidateConfig` vs `ValidateConfigForLaunch`), `MCPPresetsRetiredMessage` | [`internal/config/packs.go`](../../internal/config/packs.go), [`internal/config/validate.go`](../../internal/config/validate.go), [`internal/config/selectedpacks.go`](../../internal/config/selectedpacks.go) |
| Config-change approval report block (`WorkspacePacksBlock`) | [`internal/config/snapshot.go`](../../internal/config/snapshot.go) |
| Schema path `workspace_packs.*` and container inheritance | [`internal/config/schema.go`](../../internal/config/schema.go), [`internal/config/inherit.go`](../../internal/config/inherit.go) |
| Launch provenance, veto, and skip notices | [`internal/cli/run/packs.go`](../../internal/cli/run/packs.go), [`internal/cli/run/preflight.go`](../../internal/cli/run/preflight.go) |
| `yolo host --` omission notice | [`internal/cli/host.go`](../../internal/cli/host.go) |
| In-jail readiness refusal provenance (`WorkspaceFile` + veto command) | [`internal/packload/packload.go`](../../internal/packload/packload.go), [`internal/entrypoint/readiness.go`](../../internal/entrypoint/readiness.go) |
| Setup census and config reference | [`internal/setupcensus/configkeys.go`](../../internal/setupcensus/configkeys.go), [`internal/cli/config_ref.txt`](../../internal/cli/config_ref.txt) |

---

## Per-kind and per-instance verdicts

A contribution kind is admitted at workspace scope only when it is clear on all four axes:

- **In-jail effect** — what it changes inside the jail (allowed; this is the point).
- **Host reach** — whether the host reads, fetches, runs, or writes something because of it.
- **Credential steering** — whether it decides where a credential goes or which one is used.
- **Cross-workspace state** — whether it writes something another workspace's jail later reads.

The closed kind set is the key set of `footprints` in
[`internal/packdecl/kinds.go`](../../internal/packdecl/kinds.go):

| Kind | Verdict | Reason |
| :--- | :--- | :--- |
| `skills`, `briefing` | Admitted | Content in the jail's home; shipped content is yolo's own |
| `files` | Admitted, per instance | A plain tree is content; a patched extension is refused |
| `config`, `config-overlay`, `config-list` | Admitted, per instance | Writes jail-side config surfaces; refused when writing a `provider_keys` pointer |
| `env` | Admitted, per instance | Literal strings in the jail; same `provider_keys` check |
| `models` | Admitted | Model entries are facts about a service the user already declared |
| `blocked-tool` | Admitted | A refusing or path-guarding shim inside the jail |
| `instructions` | Admitted | Declares which repo instruction files an agent reads and the flag/setting that stops it; no host read or mount |
| `program` | Admitted, per instance | Recipe-less needs assert PATH presence; non-brew recipes install into the jail's prefix through a launcher; `via = "brew"` is refused |
| `mcp` | Admitted | An entry in the agent's config file; its command runs inside the jail |
| `autonomy` | Admitted, per instance | The pack's own postures; the setup picks one; same `provider_keys` check on posture config |
| `adapter` | Admitted | A protocol conversion address; runs nothing on the host |
| `service` | Admitted, per instance | An in-jail `jail_daemon` and its endpoint file cross no boundary; `host_daemon` is refused |
| `state` | Admitted at `workspace` scope only | `machine` scope is cross-workspace state by definition |
| `hook` | Admitted for `per_jail_history`, `unshare_directory`, `boot_check` | `boot_check` runs a pack-delivered script inside the jail once at boot; `shared_credentials` and `shared_directory` write machine-wide stores every other workspace reads |
| `loophole` | Refused | Host daemon, intercepts, binds, or devices: host reach on every instance |
| `intercept` | Refused | Forwarder into a loophole |
| `reads-host`, `mount` | Refused | Host file or directory crosses into the jail |
| `provider`, `profile` | Refused | Credential steering, user scope only ([OQ-CS5](providers.md#oq-cs5)) |
| `mcp-auth`, `mcp-sign-in-bundle` | Refused | Declares MCP credential stores or native sign-in material |

> [!NOTE]
> **"In-jail" means containers (`podman-self`, `apple-container-self`) and the macOS Seatbelt
> setups (`seatbelt-self`, `seatbelt-yolo-account`), never `yolo host`.** At the host notch a
> `program` installs into the host floor and runs unsandboxed as the host user, so workspace packs
> are not honored there ([Per-setup behavior](#per-setup-behavior), [WP-D5](#WP-D5)).

### Per-instance and pack-level checks

`CheckWorkspaceAdmission` in
[`internal/packdecl/workspaceverdict.go`](../../internal/packdecl/workspaceverdict.go) runs seven
checks beyond the kind verdict. Each refuses the pack at workspace scope, naming the contribution
or field and why:

1. **`state`**: `scope` must be `workspace` (or unset, which means `workspace`); `machine` is refused.
2. **`hook`**: the hook name must be `per_jail_history`, `unshare_directory`, or `boot_check`. Any
   other hook is refused.
3. **`program`**: `via = "brew"` is refused ([PT-D10](../design/private-tap-programs.md#PT-D10)),
   because it makes the host run Homebrew. Recipe-less needs and non-brew recipes are admitted.
4. **`service`**: a declaration carrying `host_daemon` is refused, because Seatbelt setups and host
   workers spawn a service's host half outside the sandbox. `jail_daemon`-only services are admitted.
5. **`config`, `config-overlay`, `config-list`, `env`, `autonomy`**: any contribution writing a
   JSON pointer or env var listed under `provider_keys` / `ProviderEnv` by any selected pack
   (`BuildProviderKeyIndex`) is refused, preventing credential steering (such as overriding a base
   URL where a subscription bearer travels).
6. **`files`**: a patched extension (built from an upstream with a patch series) is refused, because
   it puts a host-driven fetch and build into the launch.
7. **Pack-level `host_keychain_env`**: refused, because the host launch reads an item from the
   human's macOS Keychain into the sandbox's agent env file.

### New kinds and hooks default to refused

The verdict lives on `Footprint` (`WorkspaceAdmitted`, `WorkspaceReason`, `WorkspacePerInstance` in
[`internal/packdecl/kinds.go`](../../internal/packdecl/kinds.go)) and on `HookWorkspaceVerdict`
(`hookWorkspaceVerdicts` in
[`internal/packdecl/workspaceverdict.go`](../../internal/packdecl/workspaceverdict.go)), both with
zero value `Admitted = false` (refused):

- A kind added to `footprints` or a hook added to `KnownHooks` later is automatically refused at
  workspace scope until its author argues an admission.
- `TestWorkspaceVerdictDefaultsToRefusedAndAdmittedKindsCarryReason` fails if any admitted kind or
  hook has an empty reason string, or if any `KnownHooks` entry lacks a verdict entry.
- The in-jail tolerant decode is unaffected: only the host evaluates workspace verdicts.

### Shipped packs admitted today

Derived from `packs/*/pack.toml` and pinned by `TestWorkspacePacksShippedPartitionMatchesDesign` in
[`internal/config/workspacepacks_test.go`](../../internal/config/workspacepacks_test.go) (re-derive
per pack with `yolo pack footprint <name>`):

- **Admitted:** `guardrails`, `muse-planner`, `chrome-devtools`, `omp`, `opencode`.
- **Refused** (by own declarations or `needs` closure): `claude`, `claude-auth`, `codex`,
  `codex-auth`, `copilot`, `copilot-auth`, `pi`, `agy`, `muse-code`, `wire-bridge`, `github`,
  `git`, `journal`, `aws`, `aws-auth`, `bedrock`, `host-processes`, `cgroup-delegate`, `serial`,
  `macos-log`, `cerebras`, `kilo`, `zai`.

---

## Selection, ordering, veto, and validation

A workspace uses the same `packs` key as user config, evaluated by `EvaluateWorkspacePacks` and
`LoadEffectivePacks` in [`internal/config/workspacepacks.go`](../../internal/config/workspacepacks.go):

1. **Bare-name strings only.** Any workspace `packs` entry that is not a bare shipped-pack name —
   `file://`, `git+`, a local path, the table/object form, or a non-string — is a hard structural
   validation error in both `yolo config check` / `yolo check` and launch, naming `yolo pack add`
   and the user config.
2. **Union, deduplicated by pack name.** A pack named in both scopes is selected once from the
   user-scope entry, so the user's `only` and `exclude` filters win.
3. **Workspace packs sit lowest in pack order:** workspace entries, then user entries, then packs
   pulled in by `needs`, then the conventional local pack (`~/.config/yolo-jail/local`). Because
   later wins in overlays and skills priority, user packs always outrank workspace packs.
4. **`needs` closure is judged too.** Every pack pulled in by a workspace-selected pack's `needs`
   must pass `CheckWorkspaceAdmission`, or the workspace entry fails the verdict naming the pulled
   pack and its refused kind or field.
5. **Both workspace files count.** `yolo-jail.toml` and `yolo-jail.local.toml` (and their legacy
   JSONC/JSON equivalents) follow one rule; both are agent-writable and guarded by the
   config-change gate.
6. **Degenerate inputs.** An empty list selects nothing. A duplicate bare name within workspace
   scope is selected once with a warning in `yolo config check` / `yolo check`.
7. **Unadmittable bare-name entries skip at launch and error in check ([WP-D4](#WP-D4)).** When a
   bare name is not shipped by this yolo build (for example, added in a newer release) or fails the
   workspace verdict:
   - **At launch (`ValidateConfigForLaunch`):** skipped rather than refusing the launch, with a
     loud, non-suppressible warning naming the pack, workspace file, specific reason, and next step
     (upgrade yolo for an unknown bare name; `yolo pack add <name>` on the host for a refused pack).
   - **In `yolo config check` and `yolo check` (`ValidateConfig`):** reported as an error so the
     repository author catches mistakes before committing.
   - Structural and source-form violations (rule 1) remain hard errors everywhere.
8. **User-scope veto via `workspace_packs` ([WP-D3](#WP-D3)).** Because list merge is union-only,
   a veto lives in a user-scope-only key `workspace_packs` in `host_floor`'s boolean/map shape
   (refused at workspace scope via `WorkspaceUserScopeOnlyKey`, editable via
   `yolo config set workspace_packs.<name> false --user` or
   `yolo config set workspace_packs false --user`):
   - Absent: defaults to `true` (all admitted workspace packs allowed).
   - `workspace_packs = false`: vetoes every workspace-only pack.
   - `workspace_packs = { "*" = true, omp = false }`: vetoes named packs;
     `workspace_packs = { "*" = false, chrome-devtools = true }` opts in selectively.
   - A vetoed workspace-only pack is skipped at launch, reserves no home directory names, and
     triggers no program readiness, with a non-suppressible launch line naming the pack, workspace
     file, and `workspace_packs`. If the user also selects the pack in their own `packs`, the
     user-scope entry still applies.

---

## Collaborator visibility and approval

- **Existing config-change gate.** On the first launch of a cloned repository, the config-change
  gate explains the whole workspace config against nothing, `packs` included, and asks `y/N`
  ([`config-safety.md`](config-safety.md#principles)). Every subsequent change to workspace `packs`
  runs the gate again; with no terminal and no `--accept-config-changes`, the launch refuses. This
  is consent for an untrusted actor (the repository or an in-jail agent), which passes
  [Test 1](gate-placement-principle.md#test-1--the-authority-test-could-this-actor-already-do-it)
  and does not contradict "disclosure, not consent" for user-scope packs.
- **Labeled footprint block ([WP-D2](#WP-D2)).** When a workspace config change adds or removes
  admitted workspace packs, `WorkspacePacksApprovalBlock`
  ([`internal/config/workspacepacks.go`](../../internal/config/workspacepacks.go)) populates
  `ChangeReport.WorkspacePacksBlock` ([`internal/config/snapshot.go`](../../internal/config/snapshot.go)),
  rendered beside the sensitive disclosure blocks in
  [`config-approval-presentation.md`](config-approval-presentation.md) above Interpreted and Exact.
  Each added pack lists its footprint (programs, MCP servers, postures, boot checks, workspace
  state, shims, skills) so a bare name like `"chrome-devtools"` is never opaque before `y/N`.
  `--accept-config-changes` prints the block before proceeding.
- **Per-launch provenance lines.** `noteWorkspacePacks`
  ([`internal/cli/run/packs.go`](../../internal/cli/run/packs.go)) prints one non-suppressible line
  per workspace-selected pack on every launch (`pack <name>: selected by <file> (the workspace)`),
  notes `also named by the workspace` when both scopes name a pack, and prints one-line notices for
  each vetoed ([WP-D3](#WP-D3)) and skipped unadmittable ([WP-D4](#WP-D4)) entry. Under the
  [no-quiet-mode ruling](report-tiers.md#why-its-this-way), no flag hides these lines.

---

## Reservation, staging, and attach

- **Name reservation follows the effective union.** Both validation
  (`resolveSelectedPacksForWorkspace` in
  [`internal/config/selectedpacks.go`](../../internal/config/selectedpacks.go)) and the launch read
  the same effective selection through `LoadEffectivePacks`. Admitted, non-vetoed workspace packs
  reserve their writable home dirs in that workspace, and a collision refusal names both the pack
  and the workspace file that selected it. Vetoed and skipped unadmittable packs reserve nothing.
- **Staging is unchanged.** Bare names resolve from `packload.Embedded()` via `ResolvePack`, and
  `stagePacks` copies them into the launch's private tree with no fetch and no host path read.
- **No shared dirs.** Because `machine`-scope `state` is refused, workspace-selected packs never
  create or mount machine-wide shared directories.
- **Attach never re-stages.** A `packs` edit made while a jail runs takes effect on the next fresh
  launch, matching user-scope `packs`. An interactive attach runs the config-change gate and notes
  that the change waits for a restart; `packs` is not part of live apply.

---

## Per-setup behavior

| Setup / notch | Workspace-selected packs | Why |
| :--- | :--- | :--- |
| `podman-self`, `apple-container-self` | Honored | The container is the boundary every admitted kind stays inside |
| `seatbelt-self`, `seatbelt-yolo-account` | Honored | The sandbox's home is per workspace under `.yolo/home`, and the deny-by-default Seatbelt profile applies |
| `yolo host --` | **Not honored, with a notice ([WP-D5](#WP-D5))** | Preserves the host-floor rule and [HE-D11](host-agent-environment.md#he-d11): a workspace never adds a binary or unsandboxed config to the host. `noteHostOmittedWorkspacePacks` ([`internal/cli/host.go`](../../internal/cli/host.go)) reads workspace `packs` read-only and prints one line naming each omitted workspace-only pack and `yolo pack add <name>` |
| `yolo host apply` | Never | Renders into the real home; a cloned repository never writes there ([OQ-CO8](config-ownership.md#oq-co8)) |

---

## Threat boundary and operational limits

Under [the misguided-agent threat model](misguided-agent-principle.md), an agent editing the
workspace config can — only after the human approves the config-change prompt — install an admitted
shipped program (including in-jail-only agent CLIs `omp` and `opencode`), add an MCP server, add
shipped briefing prose/skills/`boot_check` scripts/refusing shims/literal env vars, and reserve a
home dir name in that workspace. It cannot make the host fetch, read host files or Keychain items,
run a host daemon, choose a provider/profile/base URL/MCP credential store, write cross-workspace
state, reach `yolo host`'s floor or `yolo host apply`, or override a user's `workspace_packs` veto.

Three operational consequences:

- **Ambient in-jail credentials.** If the user hydrates a provider API key into the jail via
  environment or `env_sources`, a workspace-selected agent pack (`omp`, `opencode`) can read that
  environment variable inside the jail. The repository cannot steer where credentials go or open a
  host credential broker (`claude`, `codex`, `copilot` are all refused).
- **Program readiness stops.** A workspace-selected pack's programs participate in boot-time
  [program readiness](program-readiness.md#OQ-JR1). If an install fails (for example offline), the
  refusal names `YOLO_ALLOW_MISSING_PROGRAMS=1`, the workspace file that selected the pack
  (`WorkspaceFile` carried in `YOLO_PACKS`), and `yolo config set workspace_packs.<name> false --user`
  to veto it ([`internal/entrypoint/readiness.go`](../../internal/entrypoint/readiness.go)).
- **Rollout and retired `mcp_presets`.** Older yolo builds from before workspace packs shipped
  refuse workspace `packs` with `config.packs: user-scope only`; upgrading yolo resolves it.
  `MCPPresetsRetiredMessage` ([`internal/config/validate.go`](../../internal/config/validate.go))
  points workspace-scope `mcp_presets` users at `packs = ["chrome-devtools"]` in the workspace file
  or `yolo pack add chrome-devtools` on the host.

---

## Unverified

- **Nested-jail end-to-end launch and attach:** unit tests cover every decision and seam above, but
  a live nested-jail end-to-end run (fresh launch approval prompt, attach, veto, and `yolo host --`
  omission) has not yet been recorded.
- **macOS setups (`seatbelt-self`, `seatbelt-yolo-account`, `apple-container-self`):** unverified on
  a Mac.

---

<a id="decision-ledger"></a>

## Why it's this way

All five decisions below were settled on 2026-12-02 as **designer decisions (reversible by the
owner)** — none is an owner ruling, and the owner may overturn any of them.

| ID | Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="WP-D1"></a><a id="OQ-WP1"></a>WP-D1 ([OQ-WP1](#OQ-WP1)) | *Designer decision (reversible by the owner).* **Option (b): a workspace config may select shipped packs, by bare name only, whose contributions (and `needs` closure) all stay inside the jail.** Every kind in `packdecl.footprints` and every hook in `packdecl.KnownHooks` carries a workspace verdict whose zero value is refused (so future kinds/hooks default to refused); per-instance checks refuse `machine`-scope `state`, `via = "brew"` `program`, `host_daemon` `service`, patched-extension `files`, and any `config`/`config-overlay`/`config-list`/`env`/`autonomy` entry writing a `provider_keys` pointer; pack-level `host_keychain_env` is refused. Workspace entries sit lowest in pack order (`workspace < user < needs < local`), deduplicated by pack name with user-scope entries winning. Admits `guardrails`, `muse-planner`, `chrome-devtools`, `omp`, and `opencode`. Rejected alternatives: **(a) content kinds only** (drops `chrome-devtools`, [OQ-MP7](mcp-configuration.md#OQ-MP7)'s motivating case, while workspaces already run commands via `mcp_servers` and `packages`); **(c) (b) plus repository-carried packs** (reopens Ruling 2 when workspace skills already cover repo-owned instruction files). | 2026-12-02 | [Per-kind and per-instance verdicts](#per-kind-and-per-instance-verdicts), [Selection, ordering, veto, and validation](#selection-ordering-veto-and-validation) | ✅ (`internal/packdecl/workspaceverdict.go`, `internal/config/workspacepacks.go`) |
| <a id="WP-D2"></a><a id="OQ-WP2"></a>WP-D2 ([OQ-WP2](#OQ-WP2)) | *Designer decision (reversible by the owner).* **Option (B): show a labeled Workspace packs footprint block in the existing config-change approval presentation.** When workspace `packs` changes, [`config-approval-presentation.md`](config-approval-presentation.md)'s presenter renders a labeled block beside the existing sensitive disclosure blocks (mount, repository scope, grants), above the Interpreted and Exact blocks, summarizing each added admitted pack's footprint (programs, MCP servers, postures, boot checks, workspace state). One `y/N` approves the whole workspace config change, and `--accept-config-changes` prints the block first. Every launch also prints a non-suppressible provenance line per workspace-selected pack. Rejected alternatives: **(A) diff/Exact block alone** (leaves a bare pack name like `"chrome-devtools"` opaque to the collaborator); **(C) separate per-pack host-side consent** (adds a second prompt for the same actor and file the config-change gate already covers). | 2026-12-02 | [Collaborator visibility and approval](#collaborator-visibility-and-approval) | ✅ (`internal/config/snapshot.go`, `internal/cli/run/preflight.go`, `internal/cli/run/packs.go`) |
| <a id="WP-D3"></a><a id="OQ-WP3"></a>WP-D3 ([OQ-WP3](#OQ-WP3)) | *Designer decision (reversible by the owner).* **Option (B): add a user-scope-only `workspace_packs` boolean/map key in `host_floor`'s shape (`internal/config/packpolicy.go`), defaulting to `true` (all admitted workspace packs allowed).** A user can set `workspace_packs = false` or `workspace_packs = { "*" = true, omp = false }` (via `yolo config set workspace_packs.<name> false --user`) to veto workspace-only packs machine-wide without answering `N` to the whole launch. A vetoed workspace-only pack is skipped at launch (reserving no home dir names and triggering no program readiness), with a non-suppressible launch line naming the pack, workspace file, and `workspace_packs`; a pack the user also selects in their own `packs` is unaffected. Rejected alternatives: **(A) no veto** (forces refusing the whole launch over one disliked repo pack); **(C) per-workspace switch plus a new host command** (can be layered later in `~/.config/yolo-jail/workspaces/` if per-repo granularity is needed). | 2026-12-02 | [Selection, ordering, veto, and validation](#selection-ordering-veto-and-validation), [Reservation, staging, and attach](#reservation-staging-and-attach) | ✅ (`internal/config/workspacepacks.go`, `internal/entrypoint/readiness.go`) |
| <a id="WP-D4"></a><a id="OQ-WP4"></a>WP-D4 ([OQ-WP4](#OQ-WP4)) | *Designer decision (reversible by the owner).* **Option (B): skip unadmittable bare-name workspace pack entries at launch with a loud next-step warning, while keeping them as errors in `yolo config check` and `yolo check`.** A bare name not shipped by this build (upgrade yolo) or failing the workspace verdict (move to user scope with `yolo pack add <name>`) does not block a collaborator's launch, while `yolo config check` / `yolo check` still fails for the repository author. Structural and source-form violations (`file://`, `git+`, local path, object form, non-string) remain hard validation errors at both check and launch. Rejected alternative: **(A) refuse the launch on every unadmittable bare name** (breaks launches for collaborators on older yolo versions whenever a repository adopts a newly-shipped pack). | 2026-12-02 | [Selection, ordering, veto, and validation](#selection-ordering-veto-and-validation) | ✅ (`internal/config/packs.go`, `internal/config/validate.go`, `internal/cli/run/preflight.go`) |
| <a id="WP-D5"></a><a id="OQ-WP5"></a>WP-D5 ([OQ-WP5](#OQ-WP5)) | *Designer decision (reversible by the owner).* **Option (A): `yolo host --` does not honor workspace-selected packs, and prints a one-line notice naming each omitted workspace-only pack and `yolo pack add <name>`.** Preserves the standing host-floor rule (a workspace never adds a binary to the host floor) and [HE-D11](host-agent-environment.md#he-d11) (a cloned repository never controls what tools do outside every sandbox); `yolo host apply` continues to ignore workspace packs completely ([OQ-CO8](config-ownership.md#oq-co8)). Rejected alternatives: **(B) content kinds only at `yolo host --`** (still omits `chrome-devtools` while letting a repository inject unsandboxed host env/shims/skills); **(C) honor everything (b) admits** (lets a cloned repository install programs that run unsandboxed as the host user). | 2026-12-02 | [Per-setup behavior](#per-setup-behavior) | ✅ (`internal/cli/host.go`) |
