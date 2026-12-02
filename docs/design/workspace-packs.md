---
title: "May a repository's committed config name packs, and which ones?"
date: 2026-10-23
status: accepted
stage: BUILT
next: "Run end-to-end nested-jail integration verification for workspace-selected packs (fresh launch, attach, approval prompt, veto, and host omission) and promote to MEASURED"
tags: [design, packs, workspace, scope, trust, config, mcp]
summary: "OQ-PK1 was ruled on 2026-10-23: no pack may be named at workspace scope for now, mcp_presets is deleted, and the workspace subset gets its own design first. This is that design, audited against the 2026-12-02 tree and settled as five designer decisions (WP-D1 to WP-D5, reversible by the owner): a workspace config may name a pack yolo ships, by bare name, when every contribution in it (and its needs closure) stays inside the jail; the approval presentation shows a labeled footprint block for added workspace packs; a user-scope workspace_packs map lets users veto individual packs; unadmittable bare names skip loudly at launch while erroring in check; and yolo host -- leaves workspace packs out with a one-line notice."
---

# May a repository's committed config name packs, and which ones?

**Status:** Built (unit-verified; nested-jail end-to-end unmeasured). All five decisions
([WP-D1](#WP-D1)–[WP-D5](#WP-D5)) are implemented across `internal/packdecl`, `internal/config`,
`internal/packload`, `internal/entrypoint`, `internal/cli/run`, `internal/cli`,
`internal/setupcensus`, `internal/cli/config_ref.txt`, and `userguide/reference/settings-per-setup.md`.
**MEASURED:** unit tests covering default-refused kind/hook verdicts and all 7 per-instance checks
(`internal/packdecl/workspaceverdict_test.go`), shipped-pack partition, ordering, `workspace_packs`
veto, WP-D4 check-error vs launch-skip split, and approval-block rendering
(`internal/config/workspacepacks_test.go`), launch provenance/veto notices
(`internal/cli/run/workspacepacks_test.go`), `yolo host --` omission notice
(`internal/cli/host_workspacepacks_test.go`), readiness refusal provenance
(`internal/entrypoint/readiness_workspacepack_test.go`), and full `setupcensus` + `config-ref`
parity. **UNMEASURED:** live nested-jail launch/attach end-to-end run and macOS setups. Evidence
cites symbols rather than line numbers.

> **In short.** A workspace config may select a pack yolo ships, by bare name, when every
> contribution in it stays inside the jail. Shipped content is yolo's own and a bare name fetches
> nothing, so a repository gets to *choose* among content yolo already vouches for, and nothing
> more. The collaborator approves that choice in the config-change prompt they already answer.

**Why it matters.** The motivating case is a colleague's repository committing
`packs = ["chrome-devtools"]` so that every collaborator's agent gets the browser MCP server.
`mcp_presets` did that until [OQ-PK1](../reference/pack-system.md#oq-pk1)'s ruling deleted it, and
[OQ-MP7](../reference/mcp-configuration.md#OQ-MP7) said not to lose the case for good.

**The shape.** One verdict per contribution kind, stored beside each kind's footprint (plus
per-instance and pack-level checks); one selection that unions both scopes, with workspace packs
ordered lowest and subject to a user-scope `workspace_packs` veto; one existing consent step, the
config-change gate, with a labeled footprint block in its presentation.

**Cost.** Every kind, present and future, must carry a workspace verdict. A repository that commits
`packs` refuses to launch for any collaborator still on an older yolo
([§10](#10-existing-state-and-rollout)).

**Start at [§3](#3-the-per-kind-verdict)**, the verdict table. The rest follows from it.

**Needs your ruling:** None. All five questions are settled as designer decisions (reversible by
the owner) in the [Decision Ledger](#decision-ledger).

**Reads with:** [`pack-system.md`](../reference/pack-system.md#oq-pk1-background) (the background
to [OQ-PK1](../reference/pack-system.md#oq-pk1), whose options this doc keeps),
[OQ-MP7's demotion](../reference/mcp-configuration.md#OQ-MP7) (the case and
[OQ-MP7](../reference/mcp-configuration.md#OQ-MP7)),
[`config-safety.md`](../reference/config-safety.md) (the gate the consent rides on),
[`config-approval-presentation.md`](../reference/config-approval-presentation.md) (the structured
presentation where the workspace-pack footprint block lands),
[`misguided-agent-principle.md`](../reference/misguided-agent-principle.md) (the threat model).

---

## 1. The verdict

Build option (b) from [OQ-PK1](../reference/pack-system.md#oq-pk1)'s background ([WP-D1](#WP-D1),
designer decision, reversible by the owner): **shipped packs, by bare name, whose contributions
all stay inside the jail.** *WP* is the prefix for this doc's questions and decisions, coined here
for *workspace packs*.

Two terms, both coined here:

- **Workspace-selected pack** — a pack named in `packs` in a workspace config (`yolo-jail.toml` or
  `yolo-jail.local.toml`, or legacy `yolo-jail.jsonc` / `yolo-jail.local.jsonc` /
  `yolo-jail.json`). Not a pack the user selects at user scope that happens to be used in this
  workspace, and not the per-workspace file in `~/.config/yolo-jail/workspaces/`, which is user
  scope ([the per-workspace file](../reference/storage-and-config.md#the-per-workspace-file)).
- **Workspace verdict** — the per-kind answer to "may a workspace-selected pack carry this
  contribution": *admitted* or *refused*, with a reason. Not a trust level and not an approval; it
  is a static fact about the kind, plus a per-instance check for the few kinds where the instance
  decides ([§3.2](#32-per-instance-and-pack-level-checks)).

The reasoning, in order:

1. **Bare names leave the repository nothing to author.** Every byte a workspace-selected pack
   delivers is in the yolo build the collaborator installed. The repository's power is selection
   among content yolo ships, which is a much smaller power than content.
2. **The execution is not new.** A workspace config can already name any command in `mcp_servers`
   and any package in `packages`; no user-scope-only refusal in `internal/config` names either key.
   What (b) adds is the install a shipped pack carries, inside the jail.
3. **The line that matters is the one the codebase already draws**: host reach, credential steering
   and state that crosses into other workspaces. [OQ-MP7](../reference/mcp-configuration.md#OQ-MP7)
   said so: the rule *"was to stop a workspace controlling what runs on the host. An MCP server for
   an agent inside the jail is not that."*
4. **Consent already exists for this actor.** The workspace config is the file the config-change
   gate guards, and every edit to it is explained and asked about at the next fresh launch
   ([config-safety.md P2 and P4](../reference/config-safety.md#principles)).

The honest weakness is in [§9](#9-what-an-agent-editing-the-workspace-config-can-now-cause): (b)
admits agent packs whose contributions stay inside the jail (`omp`, `opencode`), so a repository
can choose to install those agent CLIs in your jail. Core does not know what an agent is, so no
kind-based rule can tell `opencode` from `chrome-devtools`. The user-scope `workspace_packs` veto
([WP-D3](#WP-D3)) answers that.

## 2. What exists today

Verified at `f77ef56ba`.

| Fact | Where |
| :--- | :--- |
| `packs` is read from the user config only, so workspace scope is inexpressible | `LoadPacks` in [`packs.go`](../../internal/config/packs.go) |
| A workspace `packs` key is a validation error, and every launch refuses an invalid config | `WorkspaceUserScopeOnlyKey` in [`workspacescope.go`](../../internal/config/workspacescope.go); `validatePacks` in [`packs.go`](../../internal/config/packs.go); `loadAndValidateConfig` in [`preflight.go`](../../internal/cli/run/preflight.go) |
| `mcp_presets` is retired and refused at both scopes (`config.mcp_presets: REMOVED`) | `validateMCPPresetsRetired` and `MCPPresetsRetiredMessage` in [`validate.go`](../../internal/config/validate.go); [the retired `mcp_presets` key](../reference/mcp-configuration.md#the-retired-mcp_presets-key) |
| A workspace config may name any command in `mcp_servers` and any package in `packages` | `validate.go` and `workspacescope.go` have no workspace refusal for either |
| A repository's own skills reach every agent through the workspace layer, with a confined reader, not through a pack | [the workspace layer](../reference/agent-briefings.md#the-workspace-layer), [OQ-WS1](../reference/agent-briefings.md#oq-ws1); Git skill imports stay separate in [`workspace-git-skills/README.md`](../reference/workspace-git-skills/README.md) |
| A repository's own MCP files (`.mcp.json`, `.vscode/mcp.json`) reach the agents that read them | [`workspace-mcp-sources.md`](workspace-mcp-sources.md) |
| `profiles` and `profile` (and legacy `use_profiles`) are user scope only, for credential steering | [OQ-CS5](../reference/providers.md#oq-cs5); `WorkspaceUserScopeOnlyKey` in [`workspacescope.go`](../../internal/config/workspacescope.go); `userScopeOnlyMessage` in [`profiles.go`](../../internal/config/profiles.go) |
| Config merge union-merges every list, so a workspace can widen a list and never narrow one | [`loophole-system.md`](../reference/loophole-system.md#principles), the caution under R5 |
| Every workspace config edit is explained via structured Interpreted/Exact and sensitive-disclosure blocks and asked about at the next fresh launch, an interactive attach and `yolo config apply`; no terminal and no `--accept-config-changes` refuses | [`config-safety.md`](../reference/config-safety.md#how-the-gate-decides), [`config-approval-presentation.md`](../reference/config-approval-presentation.md) |
| `yolo host` does not read the workspace config, and the host floor holds only user-scope packs' programs | [`host-agent-environment.md`](../reference/host-agent-environment.md#what-the-floor-holds), [HE-D11](../reference/host-agent-environment.md#he-d11) |
| The selection closure adds packs a selected pack's `needs` names, and a service pack an active profile's `via` names | `SelectedPackDeclarations` in [`selectedpacks.go`](../../internal/config/selectedpacks.go) |
| One pack resolver serves every setup; a bare name loads from the build's embedded packs (`packs/*/pack.toml`) | `ResolvePack` and `EmbeddedPackEntry` in [`packresolve.go`](../../internal/config/packresolve.go) |

## 3. The per-kind verdict

Four axes. A kind is admitted only when it is clear on all four.

- **In-jail effect** — what it changes inside the jail. Allowed; this is the point.
- **Host reach** — the host reads, fetches, runs or writes something because of it.
- **Credential steering** — it decides where a credential goes, or which one is used.
- **Cross-workspace state** — it writes something another workspace's jail later reads.

### 3.1 The table

The closed kind set is the key set of `footprints` in [`kinds.go`](../../internal/packdecl/kinds.go)
(`requires` and `launch` are retired in `retiredKinds`, replaced by recipe-less `program` and
`autonomy` respectively).

| Kind | Verdict | Reason |
| :--- | :--- | :--- |
| `skills`, `briefing` | Admitted | Content in the jail's home. Shipped content is yolo's own |
| `files` | Admitted, per instance | A plain tree is content. A patched extension is refused ([§3.2](#32-per-instance-and-pack-level-checks)) |
| `config`, `config-overlay`, `config-list` | Admitted, per instance | Writes jail-side config surfaces. Refused when it writes a credential-steering key ([§3.2](#32-per-instance-and-pack-level-checks)) |
| `env` | Admitted, per instance | Literal strings in the jail. Same `provider_keys` check |
| `models` | Admitted | Model entries are facts about a service the user already declared |
| `blocked-tool` | Admitted | A refusing or path-guarding shim inside the jail |
| `instructions` | Admitted | Declares which repo instruction files an agent reads and the flag/setting that stops it; no host read or mount |
| `program` | Admitted, per instance | Recipe-less needs assert PATH presence; recipes install into the jail's prefix through a launcher. `via = "brew"` is refused |
| `mcp` | Admitted | An entry in the agent's config file; its command runs inside the jail |
| `autonomy` | Admitted, per instance | The pack's own postures; the setup picks one. Same `provider_keys` check on posture config |
| `adapter` | Admitted | A protocol conversion address; runs nothing on the host |
| `service` | Admitted, per instance | An in-jail daemon (`jail_daemon`) and its endpoint file cross no boundary. A `host_daemon` is refused ([§3.2](#32-per-instance-and-pack-level-checks)) |
| `state` | Admitted at `workspace` scope only | `machine` scope is cross-workspace state by definition |
| `hook` | Admitted for `per_jail_history`, `unshare_directory`, `boot_check` | `boot_check` runs a pack-delivered script inside the jail once at boot. `shared_credentials` and `shared_directory` write a machine-wide store every other workspace reads |
| `loophole` | Refused | A host daemon, intercepts, binds or devices: host reach on every instance |
| `intercept` | Refused | A forwarder into a loophole |
| `reads-host`, `mount` | Refused | A host file or directory crosses into the jail |
| `provider`, `profile` | Refused | Credential steering, already user scope ([OQ-CS5](../reference/providers.md#oq-cs5)) |
| `mcp-auth`, `mcp-sign-in-bundle` | Refused | Declares MCP credential stores or native sign-in material |

> [!NOTE]
> **The "in-jail" column means containers (`podman-self`, `apple-container-self`) and the macOS
> Seatbelt setups (`seatbelt-self`, `seatbelt-yolo-account`), never `yolo host`.** At the host
> notch a `program` installs into the host floor and runs as you outside every sandbox, so every
> admitted row above becomes host reach there ([WP-D5](#WP-D5), [§8](#8-setups-and-notches)).

### 3.2 Per-instance and pack-level checks

Seven checks inspect the contribution instance or pack-level declaration, not just the kind. Each
refuses that pack at workspace scope, and the diagnostic names the contribution/field and why.

1. **`state`**: the scope must be `workspace`, which is also what an unset `scope` means.
2. **`hook`**: the hook name must be `per_jail_history`, `unshare_directory`, or `boot_check`. A
   hook added to `KnownHooks` later is refused until it states a verdict
   ([§7](#7-new-kinds-default-to-refused)).
3. **`program`**: `via = "brew"` is refused, as
   [PT-D10](private-tap-programs.md#46-trust-and-disclosure) already rules for every workspace
   case: it makes the host run brew. Recipe-less `program` needs and non-brew recipes are admitted.
4. **`service`**: a declaration carrying `host_daemon` is refused, because `seatbelt-self` /
   `seatbelt-yolo-account` and host workers can spawn a service's host half outside the sandbox.
   In-jail `jail_daemon`-only services are admitted.
5. **`config`, `config-overlay`, `config-list`, `env`, `autonomy`**: a contribution that writes a
   pointer any selected pack lists under `provider_keys` is refused. `packs/claude/pack.toml` lists
   `/env/ANTHROPIC_BASE_URL` among others, and a base URL is where a subscription bearer goes. No
   pack (b) admits today writes one; the check is what keeps that true.
6. **`files`**: a patched extension (a tree built from an upstream with a series replayed) is
   refused, because it puts a fetch and build the host drives into the launch. No shipped pack
   declares one.
7. **Pack-level `host_keychain_env`**: a pack declaring `host_keychain_env`
   ([`hostkeychainenv.go`](../../internal/packdecl/hostkeychainenv.go)) is refused, because the
   launch's host side reads an item from the human's macOS Keychain and passes it into the
   sandbox's agent env file (host reach and credential access).

### 3.3 Which shipped packs each option admits

Derived at `f77ef56ba` from the declarations in each `packs/*/pack.toml` (and pack `home/` trees).
It drifts with the manifests, so re-derive it before relying on it:

```console
$ yolo pack footprint <name>     # per pack, the kinds and claims it makes
```

| Option | Admits today |
| :--- | :--- |
| (a) content kinds only | `guardrails`, `muse-planner` |
| **(b) everything that stays in the jail ([WP-D1](#WP-D1))** | (a)'s, plus `chrome-devtools`, `omp`, `opencode` |

Every other shipped pack either declares a refused kind/field or pulls one in through `needs`:

- `claude` needs `claude-auth` (`loophole`, `provider`), `wire-bridge` (`service` with
  `host_daemon`), and `mcp-auth` (`loophole`), and itself declares `machine`-scope `state`,
  `shared_credentials`, `mcp-auth`, and `native_sign_in`.
- `codex` needs `codex-auth` (`loophole`, `provider`) and `mcp-auth` (`loophole`), and itself
  declares `mcp-auth`.
- `copilot` needs `copilot-auth` (`provider`) and declares `host_keychain_env`.
- `agy`, `muse-code`, and `pi` declare `machine`-scope `state` and `shared_credentials`.
- `wire-bridge` declares `host_daemon` on its `service`.
- Every remaining shipped pack declares `loophole`, `intercept`, or `provider`.

> [!IMPORTANT]
> **This set narrowed since the 2026-10-23 draft (`7424d681a`).** At `7424d681a`, (b) admitted
> `codex`, `copilot`, and `wire-bridge` alongside `chrome-devtools`, `omp`, and `opencode`. Since
> then `codex` gained `needs = ["codex-auth", "mcp-auth"]` and `mcp-auth`, `copilot` gained
> `needs = ["copilot-auth"]` and `host_keychain_env`, `wire-bridge` carries a `host_daemon`
> service half, and `chrome-devtools` gained the in-jail `boot_check` hook (admitted above). So
> (b) now admits two agent packs (`omp`, `opencode`) rather than four.

## 4. How workspace packs join the selection

**One key, both scopes.** A workspace writes `packs`, the same key the user config uses. A second
key name would buy nothing: an older yolo refuses an unknown top-level key exactly as it refuses a
workspace `packs` today.

The rules:

1. **Bare-name strings only.** A workspace entry that is a `file://` or `git+` source, a local
   path, or the object form is refused outright at validation (both `yolo config check` /
   `yolo check` and launch), naming `yolo pack add` and the user config as where it can go. A
   source form reaches the host at selection (a fetch with the user's git credentials, or a read
   of a host directory). The object form's filters only narrow, a second filtered entry for one
   pack is ambiguous, and the user config is where narrowing a pack already lives.
2. **Union, deduplicated by pack name.** A pack named in both scopes is selected once, from the
   user-scope entry, so a user's `only` and `exclude` filters win.
3. **Workspace packs sit lowest in pack order**: workspace entries, then user entries, then packs a
   `needs` pulled in, then the local pack (`~/.config/yolo-jail/local`). The order decides overlays
   (later wins) and skills priority, so the user's own packs always win a conflict with a pack the
   repository chose.
4. **The closure is judged too.** A pack a workspace-selected pack's `needs` pulls in must itself
   pass the verdict, or the workspace entry fails the verdict, naming the pulled pack and its
   refused kind or field. A pack the user's own selection pulls in is judged by nothing new. No
   pack (b) admits today declares a `needs`.
5. **Both workspace files count**, `yolo-jail.toml` and `yolo-jail.local.toml` (and their legacy
   JSONC/JSON equivalents). Both are writable from inside the jail and both go through the
   config-change gate, so they get one rule.
6. **Degenerate inputs.** An empty list selects nothing, the same as an absent key. A duplicate name
   within the workspace scope is selected once, and `yolo config check` / `yolo check` warns.
7. **Unadmittable bare-name entries skip loudly at launch and error in check ([WP-D4](#WP-D4),
   designer decision, reversible by the owner).** When a bare name in a workspace config is not
   shipped by this yolo build (e.g., added in a newer yolo) or fails the workspace verdict (own
   declarations or `needs` closure):
   - **At launch:** the entry is **skipped** rather than refusing the launch, with a loud,
     non-suppressible warning naming the pack, the workspace file, the specific reason, and the
     next step (upgrade yolo for an unknown bare name; `yolo pack add <name>` on the host for a
     pack that carries a refused kind or field).
   - **In `yolo config check` and `yolo check`:** the entry is reported as an **error**, so the
     repository's author catches mistakes and unsupported packs before committing.
   - Structural and source-form violations (rule 1: non-string, `file://`, `git+`, local path,
     object form) remain hard validation errors at both check and launch.
8. **User-scope veto via `workspace_packs` ([WP-D3](#WP-D3), designer decision, reversible by the
   owner).** Because lists union-merge, a veto cannot live in `packs`; it is a user-scope-only key
   `workspace_packs` in `host_floor`'s boolean/map shape (`internal/config/packpolicy.go`, refused
   at workspace scope via `WorkspaceUserScopeOnlyKey`):
   - Default (when absent): `true` (allow all admitted workspace packs).
   - `workspace_packs = false` vetoes every workspace-selected pack.
   - `workspace_packs = { "*" = true, omp = false, opencode = false }` vetoes named packs;
     `workspace_packs = { "*" = false, chrome-devtools = true }` opts in selectively.
   - Editable via `yolo config set workspace_packs.<name> false --user` (or
     `yolo config set workspace_packs false --user`).
   - A vetoed workspace-only pack is skipped at launch (and excluded from name reservation and
     program readiness), with a non-suppressible launch line naming the pack, the workspace file,
     and `workspace_packs`. If the user also selected that pack in their own `packs`, the
     user-scope selection still applies (`workspace_packs` only vetoes workspace-only selections).

## 5. What a collaborator sees

**At the first launch of a cloned repository**, the config-change gate explains the whole workspace
config against nothing, `packs` included, and asks `y/N` (P4 in
[`config-safety.md`](../reference/config-safety.md#principles)). **On every later change** to the
workspace's `packs`, the gate explains the change again. With no terminal and no
`--accept-config-changes`, the launch refuses. Nothing here is a new gate.

**This is consent, and that does not contradict "disclosure, not consent".** That boundary, in
AGENTS.md and `packhostgrants.go`, is about *user-scope* packs: [OQ-TP9](trust-paths.md#decision-ledger)
deleted their approval gate because writing the user config already takes host user authority.
For a workspace-selected pack the actor changes, since a repository author or the in-jail agent wrote
the selection. That passes [Test 1](../reference/gate-placement-principle.md#test-1--the-authority-test-could-this-actor-already-do-it),
and the gate that already exists for this actor is the right one. No second prompt or separate
per-pack approval record is added.

**A labeled footprint block joins the existing approval presentation ([WP-D2](#WP-D2), designer
decision, reversible by the owner).** When a workspace config change adds or modifies admitted
workspace `packs`, the structured approval presentation
([`config-approval-presentation.md`](../reference/config-approval-presentation.md)) prints a
labeled **Workspace packs** disclosure block beside the existing sensitive disclosure blocks
(mount, repository scope, grants), above the Interpreted and Exact blocks. For each newly added
admitted pack, the block lists its footprint lines (programs it installs, MCP servers, postures,
boot checks, workspace state) so the human knows what `packs = ["chrome-devtools"]` actually
installs and configures before answering `y/N`. One `y` approves the whole workspace config change,
and `--accept-config-changes` prints the block before proceeding.

**On every launch**, the launch prints one line per workspace-selected pack, naming it as chosen
by the workspace config and the file it came from, such as
`pack chrome-devtools: selected by yolo-jail.toml (the workspace)`. A pack both scopes name is
reported once, as the user's, with `also named by the workspace`. Vetoed ([WP-D3](#WP-D3)) and
skipped unadmittable ([WP-D4](#WP-D4)) workspace packs each print their own one-line notice. Under
the [no-quiet-mode ruling](../reference/report-tiers.md#why-its-this-way) no flag hides these
lines.

## 6. Reservation, staging and attach

- **Name reservation follows the effective selection**
  ([OQ-BH14](../reference/jail-home.md#reserving-a-name-is-not-creating-a-directory)). An admitted,
  non-vetoed workspace-selected pack is selected, so its writable dirs are reserved in that
  workspace. A user's `writable_home_dirs = [".oh-omp"]` therefore passes in one workspace and is
  refused in a repository that selects `omp`, and the refusal names the pack *and* the workspace
  file that selected it. Vetoed ([WP-D3](#WP-D3)) and skipped unadmittable ([WP-D4](#WP-D4))
  workspace packs are not selected and reserve no names. Validation's reader
  (`resolveSelectedPacks`) and the launch's staged set must both read the same effective union
  through one function, or the two disagree.
- **Staging is unchanged.** A bare name resolves from `packload.Embedded()` through `ResolvePack`,
  and `stagePacks` copies it into the launch's own tree like any selected pack. No fetch, and no
  host path is read.
- **No shared dirs.** A pack's shared dirs, the machine-wide tier, are its `machine`-scope `state`
  claims, which the verdict refuses. So a workspace-selected pack gets only per-workspace overlay
  dirs, and the launch makes no machine-store source for it.
- **Attach never re-stages.** A `packs` edit made while a jail runs takes effect at the next fresh
  launch, exactly as a user-scope `packs` edit does. An interactive attach runs the config-change
  gate, which explains the edit and says it waits for a restart. A non-interactive attach prints the
  existing `yolo config apply` and `yolo config drift` line. `packs` is not added to live apply.

## 7. New kinds default to refused

The verdict lives on the kind's `Footprint` (`internal/packdecl/kinds.go`), beside
`MayBeReviewWorthy`, as a field whose zero value is **refused**. So:

- **A kind added later is refused at workspace scope** until its author writes a verdict, with no
  test to remember.
- **A test fails when a kind's verdict is admitted without a reason string**, so an admission is
  always argued in the registry where the kind is defined.
- **The per-instance checks** ([§3.2](#32-per-instance-and-pack-level-checks)) are named in the
  same entry, so a reader of the registry sees the whole rule.
- **`KnownHooks` gets the same shape**: a hook added later is refused at workspace scope until it
  states an explicit admission (today: `per_jail_history`, `unshare_directory`, `boot_check`).
- **Pack-level host-reaching declarations** (today: `host_keychain_env`) are checked beside the
  per-kind loop so a pack-wide field cannot bypass the kind verdicts.
- **The in-jail tolerant decode is unaffected.** A kind this build does not know is skipped there
  and reported, as today; it can never be admitted, because only the host decides the verdict.

## 8. Setups and notches

| Setup / notch | Workspace-selected packs | Why |
| :--- | :--- | :--- |
| `podman-self`, `apple-container-self` | Honored | The container is the boundary every admitted kind stays inside |
| `seatbelt-self`, `seatbelt-yolo-account` | Honored | The sandbox's home is per workspace under `.yolo/home`, and the deny-by-default Seatbelt profile applies |
| `yolo host --` | **Not honored, with a notice ([WP-D5](#WP-D5))** | Preserves the standing host-floor rule and [HE-D11](../reference/host-agent-environment.md#he-d11): a workspace never adds a binary or unsandboxed config to the host. `yolo host --` reads the workspace `packs` key read-only to print one line naming each omitted workspace-only pack and `yolo pack add <name>` |
| `yolo host apply` | Never | It renders into the real home; a cloned repository never writes there ([OQ-CO8](../reference/config-ownership.md#oq-co8)'s condition) |

This is a deliberate difference between notches, not a gap. The maintainer's parity rule asks every
backend and notch for the same behavior from the same declaration, and the declaration here is a
*confined* one: the verdict is "stays inside the jail", and the host notch has no jail.

## 9. What an agent editing the workspace config can now cause

The threat model is [the misguided agent](../reference/misguided-agent-principle.md): an eager
helper that adds `packs = ["chrome-devtools"]` because it wants a browser. That is the good case,
and the gate shows it — with its footprint block — to the human before it takes effect.

| It can, after the human's `y` | It cannot |
| :--- | :--- |
| Install a shipped program in the jail, including in-jail-only agent CLIs (`omp`, `opencode`) | Make the host fetch, read a host file or keychain item, or run a host daemon |
| Add an MCP server to every selected agent's config | Choose a provider, a profile, a base URL, or an MCP credential store |
| Add yolo's briefing prose, skills, and `boot_check` scripts for that pack | Write state another workspace reads (`machine`-scope state or shared hooks) |
| Add refusing shims (`guardrails`) and literal env vars | Put a binary on `yolo host`'s floor, or reach `yolo host apply` |
| Reserve a home dir name, so a user's `writable_home_dirs` entry is refused in this workspace | Select a pack the user vetoed via `workspace_packs` ([WP-D3](#WP-D3)) |

Three of those deserve a sentence each:

- **A workspace-selected agent pack can read credentials the user already placed in the jail.** If
  the user's environment or `env_sources` hydrates a provider API key into the jail, a repository
  that selects `omp` or `opencode` gets an agent that can read that environment variable inside the
  jail. The repository cannot steer where credentials go, select a profile, or open a host
  credential broker (`claude`, `codex`, and `copilot` are all refused at workspace scope).
- **Readiness can now stop a launch the repository caused.** The boot installs every selected pack's
  programs and stops when one fails, offline included ([program
  readiness](../reference/program-readiness.md#OQ-JR1)). A workspace-selected program is a selected
  program, so an offline collaborator's launch can stop over a pack they did not choose. The
  refusal already names `YOLO_ALLOW_MISSING_PROGRAMS=1`; it should also name the workspace file
  that selected the pack (and `yolo config set workspace_packs.<name> false --user` to veto it).
- **Execution was already available.** Everything in the left column that runs code, a workspace
  could already run through `mcp_servers` or `packages`. The new grant is the install a shipped
  pack performs, and the in-jail agent CLIs (`omp`, `opencode`) it can bring.

## 10. Existing state and rollout

- **Older yolo refuses the key.** A collaborator on a yolo from before this ships gets a validation
  error naming `config.packs: user-scope only` and telling them to remove it and run
  `yolo pack add <name>`, a next step that is wrong once a repository commits `packs`; the right
  one is to upgrade. Nothing can fix an installed binary, so the user guide says it, and the new
  skip/refusal messages ([§11](#11-wording-this-amends)) name the version that admits workspace
  packs.
- **Repositories that committed `mcp_presets`.** `mcp_presets` is already deleted and refused
  (`MCPPresetsRetiredMessage` in [`validate.go`](../../internal/config/validate.go)). Once this
  ships, the retirement message for a workspace-scope `mcp_presets` updates to name
  `packs = ["chrome-devtools"]` in the same file (or `yolo pack add chrome-devtools` on the host)
  as the replacement.
- **Running jails** keep the tree they launched with; nothing changes until a fresh launch.
- **Approval records.** The canonical approval identity already includes workspace config keys
  (including `packs`), so no record format changes. A workspace that adds `packs` gets one ordinary
  approval prompt with the new workspace-packs footprint block ([WP-D2](#WP-D2)).

## 11. Wording this amends

| Text | Change |
| :--- | :--- |
| [`loophole-system.md`](../reference/loophole-system.md#principles) R5, *"Install is user-scope"* | Becomes a rule about host reach: a workspace may select a shipped pack whose every contribution stays in the jail; anything reaching the host stays user scope. [OQ-MP7](../reference/mcp-configuration.md#OQ-MP7) asked for exactly this |
| [The workspace layer's P3](../reference/agent-briefings.md#the-workspace-layer), *"no workspace config selects a pack"* | Becomes "the layer selects no pack": the skills layer still delivers only bytes in the tree, and workspace pack selection is this doc's rule |
| `WorkspaceUserScopeOnlyKey("packs")` in [`workspacescope.go`](../../internal/config/workspacescope.go), `validatePacks`' refusal in [`packs.go`](../../internal/config/packs.go), and `LoadPacks`' "workspace scope is inexpressible" | Replaced by the verdict, bare-name check, and `workspace_packs` veto, with a refusal for non-bare forms and a loud skip (launch) / error (`yolo config check`, `yolo check`) for unadmittable bare names |
| `MCPPresetsRetiredMessage` in [`validate.go`](../../internal/config/validate.go) | Workspace-scope retirement advice names `packs = ["chrome-devtools"]` in the workspace file alongside `yolo pack add chrome-devtools` |
| [`pack-system.md`](../reference/pack-system.md#oq-pk1)'s user-scope rule | Points here |

## 12. Non-goals

- **No repository-carried pack.** Option (c) is not proposed. [Ruling
  2](../reference/pack-system.md#open-rulings-2)'s reason holds: *"A repository needs no
  distribution mechanism to reach files it already owns"*, and the workspace skills layer (plus
  workspace Git skill imports) carries the case that wanted it most.
- **No fetched or local pack from a workspace**, under any option.
- **No producer for the compose engine's `workspace` layer.** A workspace-selected pack contributes
  at its pack's own layers, so [that slot](../reference/pack-system.md#config-surfaces-and-the-compose-engine)
  stays empty.
- **No new consent step.** The config-change gate is the one that exists for this actor.
- **No change to user-scope packs**, their disclosure, or [OQ-TP9](trust-paths.md#decision-ledger).

## 13. Alternatives considered

| Alternative | Verdict |
| :--- | :--- |
| **(a) content kinds only** | Rejected ([WP-D1](#WP-D1)): it holds back [OQ-MP7](../reference/mcp-configuration.md#OQ-MP7)'s own case, `chrome-devtools` (`program`, `mcp`, `boot_check`), to guard execution a workspace already has through `mcp_servers` and `packages` |
| **(c) (b) plus a pack the repository carries** | Rejected ([WP-D1](#WP-D1), [§12](#12-non-goals)) |
| **An enable switch separate from selection** | Rejected in [OQ-MP7](../reference/mcp-configuration.md#OQ-MP7): it is `packs` under a second name |
| **A per-pack allowlist the user must opt into before any workspace pack works** | Rejected ([WP-D3](#WP-D3)): the motivating case is a collaborator who gets the browser without editing their own config. A user-scope veto (`workspace_packs`), not a mandatory allowlist |
| **Agent packs excluded by name** | Rejected: core knows no agent, by rule. A kind-based proxy (say, `autonomy`) would exclude `chrome-devtools` too |

## 14. Risks

| Risk | Mitigation |
| :--- | :--- |
| A kind or hook is admitted without anyone arguing it | Verdict's zero value is refused; an admission needs a reason string, pinned by a test ([§7](#7-new-kinds-default-to-refused)) |
| A shipped pack gains a refused kind or field and silently disappears from repositories that named it | [WP-D4](#WP-D4) makes it loud at launch (skip with reason and next step) and an error in `yolo config check` / `yolo check` |
| A collaborator says `y` to a diff they do not understand | [WP-D2](#WP-D2)'s labeled footprint block in the approval presentation, plus the per-launch provenance line |
| Validation and the launch disagree on what is reserved | Both read the same effective union (after verdict and `workspace_packs` veto) through one function ([§6](#6-reservation-staging-and-attach)) |
| A pack's config writes a credential-steering key | The `provider_keys` check ([§3.2](#32-per-instance-and-pack-level-checks)) |
| The test pins the verdict function and not the call site | Tests must fail when `validatePacks`, `resolveSelectedPacks`, or the launch stops calling it |

## 15. What done looks like

- A repository commits `packs = ["chrome-devtools"]` in `yolo-jail.toml`. A collaborator's first
  launch shows the **Workspace packs** footprint block in the approval presentation; after `y`,
  every agent in that container or Seatbelt jail has the browser MCP server, and the launch prints
  `pack chrome-devtools: selected by yolo-jail.toml (the workspace)`.
- A collaborator who sets `workspace_packs = { "*" = true, omp = false }` in their user config
  (`yolo config set workspace_packs.omp false --user`) launches a repository naming `omp` without
  installing `omp`, sees the one-line veto notice naming `workspace_packs`, and is not blocked by
  `omp`'s home-dir reservation.
- A repository committing `packs = ["claude"]` (or an unknown bare name) gets a
  `yolo config check` and `yolo check` error naming the refused kinds/fields (`loophole`,
  `machine` state, `shared_credentials`, `mcp-auth`, `host_daemon` via `needs`) and
  `yolo pack add claude` on the host; a launch skips `claude` with a loud warning naming the
  reason and next step rather than blocking the collaborator.
- `packs = ["file:///x"]` or `packs = [{ source = "omp" }]` in a workspace config is refused at
  both `yolo config check` / `yolo check` and launch, naming `yolo pack add` and the user config.
- A kind added to `kinds.go` (or a hook added to `KnownHooks`) with no workspace verdict is
  refused at workspace scope.
- `yolo host -- claude` in a repository with `packs = ["chrome-devtools"]` leaves
  `chrome-devtools` off the host floor and prints one line naming `chrome-devtools` as omitted and
  `yolo pack add chrome-devtools` as the fix.

## Open Questions

None. All five filed questions ([OQ-WP1](#OQ-WP1)–[OQ-WP5](#OQ-WP5)) are settled as designer
decisions (reversible by the owner) in the [Decision Ledger](#decision-ledger).

## Decision Ledger

All five decisions below were settled on 2026-12-02 as **designer decisions (reversible by the
owner)** — none is an owner ruling, and the owner may overturn any of them before or after
implementation.

| ID | Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="WP-D1"></a><a id="OQ-WP1"></a>WP-D1 ([OQ-WP1](#OQ-WP1)) | *Designer decision (reversible by the owner).* **Option (b): a workspace config may select shipped packs, by bare name only, whose contributions (and `needs` closure) all stay inside the jail.** Every kind in `packdecl.footprints` and every hook in `packdecl.KnownHooks` carries a workspace verdict whose zero value is refused (so future kinds/hooks default to refused); per-instance checks refuse `machine`-scope `state`, `via = "brew"` `program`, `host_daemon` `service`, patched-extension `files`, and any `config`/`config-overlay`/`config-list`/`env`/`autonomy` entry writing a `provider_keys` pointer; pack-level `host_keychain_env` is refused. Workspace entries sit lowest in pack order (`workspace < user < needs < local`), deduplicated by pack name with user-scope entries winning. At `f77ef56ba` this admits `guardrails`, `muse-planner`, `chrome-devtools`, `omp`, and `opencode`. Rejected alternatives: **(a) content kinds only** (drops `chrome-devtools`, [OQ-MP7](../reference/mcp-configuration.md#OQ-MP7)'s motivating case, while workspaces already run commands via `mcp_servers` and `packages`); **(c) (b) plus repository-carried packs** (reopens Ruling 2 when workspace skills already cover repo-owned instruction files). | 2026-12-02 | [§1](#1-the-verdict), [§3](#3-the-per-kind-verdict), [§4](#4-how-workspace-packs-join-the-selection), [§7](#7-new-kinds-default-to-refused) | Built (`internal/packdecl/workspaceverdict.go`, `internal/config/workspacepacks.go`) |
| <a id="WP-D2"></a><a id="OQ-WP2"></a>WP-D2 ([OQ-WP2](#OQ-WP2)) | *Designer decision (reversible by the owner).* **Option (B): show a labeled Workspace packs footprint block in the existing config-change approval presentation.** When workspace `packs` changes, [`config-approval-presentation.md`](../reference/config-approval-presentation.md)'s presenter renders a labeled block beside the existing sensitive disclosure blocks (mount, repository scope, grants), above the Interpreted and Exact blocks, summarizing each added admitted pack's footprint (programs, MCP servers, postures, boot checks, workspace state). One `y/N` approves the whole workspace config change, and `--accept-config-changes` prints the block first. Every launch also prints a non-suppressible provenance line per workspace-selected pack. Rejected alternatives: **(A) diff/Exact block alone** (leaves a bare pack name like `"chrome-devtools"` opaque to the collaborator); **(C) separate per-pack host-side consent** (adds a second prompt for the same actor and file the config-change gate already covers). | 2026-12-02 | [§5](#5-what-a-collaborator-sees) | Built (`internal/config/snapshot.go`, `internal/cli/run/preflight.go`, `internal/cli/run/packs.go`) |
| <a id="WP-D3"></a><a id="OQ-WP3"></a>WP-D3 ([OQ-WP3](#OQ-WP3)) | *Designer decision (reversible by the owner).* **Option (B): add a user-scope-only `workspace_packs` boolean/map key in `host_floor`'s shape (`internal/config/packpolicy.go`), defaulting to `true` (all admitted workspace packs allowed).** A user can set `workspace_packs = false` or `workspace_packs = { "*" = true, omp = false }` (via `yolo config set workspace_packs.<name> false --user`) to veto workspace-only packs machine-wide without answering `N` to the whole launch. A vetoed workspace-only pack is skipped at launch (reserving no home dir names and triggering no program readiness), with a non-suppressible launch line naming the pack, workspace file, and `workspace_packs`; a pack the user also selects in their own `packs` is unaffected. Rejected alternatives: **(A) no veto** (forces refusing the whole launch over one disliked repo pack); **(C) per-workspace switch plus a new host command** (can be layered later in `~/.config/yolo-jail/workspaces/` if per-repo granularity is needed). | 2026-12-02 | [§4](#4-how-workspace-packs-join-the-selection), [§6](#6-reservation-staging-and-attach) | Built (`internal/config/workspacepacks.go`, `internal/entrypoint/readiness.go`) |
| <a id="WP-D4"></a><a id="OQ-WP4"></a>WP-D4 ([OQ-WP4](#OQ-WP4)) | *Designer decision (reversible by the owner).* **Option (B): skip unadmittable bare-name workspace pack entries at launch with a loud next-step warning, while keeping them as errors in `yolo config check` and `yolo check`.** A bare name not shipped by this build (upgrade yolo) or failing the workspace verdict (move to user scope with `yolo pack add <name>`) does not block a collaborator's launch, while `yolo config check` / `yolo check` still fails for the repository author. Structural and source-form violations (`file://`, `git+`, local path, object form, non-string) remain hard validation errors at both check and launch. Rejected alternative: **(A) refuse the launch on every unadmittable bare name** (breaks launches for collaborators on older yolo versions whenever a repository adopts a newly-shipped pack). | 2026-12-02 | [§4](#4-how-workspace-packs-join-the-selection), [§14](#14-risks), [§15](#15-what-done-looks-like) | Built (`internal/config/packs.go`, `internal/config/validate.go`, `internal/cli/run/preflight.go`) |
| <a id="WP-D5"></a><a id="OQ-WP5"></a>WP-D5 ([OQ-WP5](#OQ-WP5)) | *Designer decision (reversible by the owner).* **Option (A): `yolo host --` does not honor workspace-selected packs, and prints a one-line notice naming each omitted workspace-only pack and `yolo pack add <name>`.** Preserves the standing host-floor rule (a workspace never adds a binary to the host floor) and [HE-D11](../reference/host-agent-environment.md#he-d11) (a cloned repository never controls what tools do outside every sandbox); `yolo host apply` continues to ignore workspace packs completely ([OQ-CO8](../reference/config-ownership.md#oq-co8)). Rejected alternatives: **(B) content kinds only at `yolo host --`** (still omits `chrome-devtools` while letting a repository inject unsandboxed host env/shims/skills); **(C) honor everything (b) admits** (lets a cloned repository install programs that run unsandboxed as the host user). | 2026-12-02 | [§8](#8-setups-and-notches), [§15](#15-what-done-looks-like) | Built (`internal/cli/host.go`) |
