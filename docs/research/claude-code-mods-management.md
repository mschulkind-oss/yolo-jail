---
title: "Installing and managing Claude Code mods in yolo, compared with what yolo built for pi extensions"
date: 2026-10-03
status: accepted
stage: CURRENT
next: "Open human check, [MOD-D2 live check](#mod-d2-live-check): a person confirms in one live Claude session that the relocated read-only seed loads a host-enabled plugin. Steps 1 to 6 (G1, G2, G10, MOD-D1/G3+G4, MOD-D2/G5, MOD-D3) are built; G6 is owned by the claude directory-map rollout in agent-directory-map.md (AM-D28, AM-D30)"
tags: [research, claude, mods, plugins, hooks-modules, marketplaces, packs, pi, extensions, seed-directory]
summary: "yolo needs much less for Claude Code mods than it built for pi extensions. Claude installs, pins, updates and cleans up its own plugins, and a mod installs as a plugin. So yolo should carry Claude's settings, not build a second installer. Steps 1 to 6 (G1 hooks-module disclosure, G2 user-guide page, G10 jail root-plugin delivery, MOD-D1 manifest-less root-plugin delivery + --from-plugin generated-types skip, MOD-D2 read-only host plugin seed, and MOD-D3 config-overlay plugin disclosure + guide update) are built. Remaining in this doc's scope: the open human live check of the relocated seed (MOD-D2 live check); G6 (policy notice) is owned by the claude directory-map rollout under agent-directory-map.md AM-D28/AM-D30."
---

# Installing and managing Claude Code mods in yolo, compared with what yolo built for pi extensions

**Status:** 2026-12-26. Research conducted 2026-10-03; build-order steps 1 to 6 are built (G1
hooks-module disclosure `043f8e08b`, G2 user-guide page `976dfff32` at
[`userguide/guides/claude-plugins-and-mods.md`](../../userguide/guides/claude-plugins-and-mods.md), G10
jail root-plugin delivery `8d0e86bf5`, [MOD-D1](#MOD-D1) manifest-less root-plugin whole delivery and
`--from-plugin` generated-types skip, and [MOD-D3](#MOD-D3) `config-overlay` plugin launch disclosure and
guide update, both landed in `63e94d1bc`). [MOD-D2](#MOD-D2) (G5 host plugins seed mount) is built in
`488e93598`, `779b8cfc3` and `371707503`, and verified by focused tests and a nested-jail check
([build evidence](#mod-d2-build-evidence)). Its human live relocated-seed check is still open and
UNMEASURED: [MOD-D2 live check](#mod-d2-live-check). [G6](#g6-an-organization-policy-silently-blocks-the-whole-route) is owned
by the `claude` directory-map rollout under
[`agent-directory-map.md`](../reference/agent-directory-map.md#AM-D28)
([AM-D30](../reference/agent-directory-map.md#AM-D30)). The maintainer asked: *"Is there
anything we need to add to make the Claude Code mods easier to install and manage, similarly to how we did
something for pi extensions?"*

How this round was done:

- **yolo** was read on `main` at the commit this doc lands on, and the pi side through its four design documents.
- **Claude Code** was read from its public documentation, fetched 2026-10-03, and from what 2.1.288 ships for
  plugin authors ([Sources](#sources)).
- **Run here** with a scratch `CLAUDE_CONFIG_DIR`: `claude plugin validate`, `list`, `details` and
  `marketplace list`, under `strace` ([Appendix A](#appendix-a-evidence)). No agent session was started and no
  model or API was called.
- **A review pass** re-ran `validate`, `details` and `list`, probed a project skills folder, read 2.1.288's strings,
  and ran two throwaway Go tests against the tree, deleted afterwards (also [Appendix A](#appendix-a-evidence)).
- **The earlier round** on mods, [claude-code-extensions-footer.md](claude-code-extensions-footer.md), is the
  starting point. This doc repeats none of its API reading.

**Labels.** **READ**: a file in the tree. **SOURCED**: Claude Code's documentation, help text or shipped
reference. **MEASURED**: run here, or read from a file in this jail. **INFERRED**: reasoned, not checked.
**UNMEASURED**: needs a live Claude session, which no test or agent here may start.

> **In short.** Much less than pi needed. pi's own installer keeps no lockfile, shares nothing across jails and
> updates only when asked, so yolo built a shared store and a refresh around it. Claude's has marketplaces,
> versions, auto-update, dependency installs and cleanup, and a mod installs as a plugin. So yolo should compose
> Claude's settings and place plugin trees, never run Claude's installer. Steps 1 to 3 — the hooks-module
> disclosure line ([G1](#g1-the-disclosure-cannot-see-a-mod-on-main)), the user-guide page
> ([G2](#g2-no-user-guide-page-says-how-to-bring-a-plugin-or-mod)), and jail delivery of a root plugin with no
> skills folder ([G10](#g10-a-mod-with-no-skills-folder-reaches-the-host-but-no-jail)) — are built on `main`.
> Designer decisions [MOD-D1](#MOD-D1) to [MOD-D3](#MOD-D3) (2026-12-02, with [MOD-D2](#MOD-D2) amended
> 2026-12-21, all reversible by the owner) settle the rest: a manifest-less root-plugin repository delivers whole
> as a `packs` entry, matching-OS/arch claude jails mount the host's plugins root read-only as a seed via generic
> `optional`/`same_platform` mount and `when_mount` env gates (with a post-build human live check), and any pack
> may enable a marketplace plugin via `config-overlay` with an unsuppressible launch disclosure line.

**Needs your ruling:** None. Every question is settled ([Decision Ledger](#5-decision-ledger));
[MOD-D1](#MOD-D1) to [MOD-D3](#MOD-D3) are designer decisions that the owner may overturn.

## Terms used here

- **Mod**: Claude Code's own term, *"a plugin that changes how Claude Code looks and behaves"*, made of
  JavaScript or TypeScript event handlers
  ([Mods overview](https://code.claude.com/docs/en/plugins/mods/overview)). Not a command hook in settings, which
  Claude now calls a *settings hook* there.
- **Hooks module**: the code file a mod's `hooks/hooks.json` names under `modules`, as defined in
  [claude-code-extensions-footer.md, *Terms used here*](claude-code-extensions-footer.md#terms-used-here).
- **Plugins root**: Claude's directory of plugin files and records, `~/.claude/plugins` unless
  `CLAUDE_CODE_PLUGIN_CACHE_DIR` moves it
  ([Plugin loading reference](https://code.claude.com/docs/en/plugins/loading#find-plugins-on-disk)).
- **Seed directory**: Claude's term for a read-only, pre-built plugins root named by
  `CLAUDE_CODE_PLUGIN_SEED_DIR`, whose marketplaces Claude registers at startup without cloning
  ([Seed containers and CI](https://code.claude.com/docs/en/plugins/org#seed-containers-and-ci)). Not the plugins
  root itself, which Claude writes.
- **Skills-folder plugin**: a plugin Claude auto-loads from `~/.claude/skills/<name>/`, or from the project's
  `.claude/skills/<name>/` once the folder is trusted, id `<name>@skills-dir`, on by default
  ([loading reference](https://code.claude.com/docs/en/plugins/loading#find-where-a-plugin-came-from)).
  The `~/.claude/skills` form is yolo's only delivery route for a plugin today.
- **Wrapped plugin**: yolo's term, used throughout the pack code, for a Claude plugin carried as pack content: a
  plugin tree in a pack whose `skills_tier` is `namespaced`, written whole into the skills folder
  ([packinitplugin.go:3-11](../../internal/cli/packinitplugin.go#L3-L11)). Not a plugin Claude installed.
- **Notch**: one setting of yolo's confinement dial, as defined in
  [agent-footer.md, *Terms used throughout*](../reference/agent-footer.md#terms-used-throughout).

## 1. Side by side

The **Gap?** column links the gap in [§2](#2-the-gaps-and-what-each-would-cost). *Claude's* means Claude Code
already does the job, and yolo only has to carry its settings.

| Capability | pi extensions in yolo today | Claude plugins and mods in yolo today | Claude Code's own mechanism | Gap? |
| :--- | :--- | :--- | :--- | :--- |
| **Declare in a pack** | `config-list` appends to pi's `packages` ([pack-system.md](../reference/pack-system.md#adding-entries-to-an-array-config-list)); `files` places one extension file each ([packs/pi/pack.toml](../../packs/pi/pack.toml)) | A plugin tree in a pack declaring `skills_tier = "namespaced"` ([pluginpack.go](../../internal/pluginpack/pluginpack.go), [PN-D14](../reference/pack-system.md#PN-D14)), or a manifest-less root-plugin pack ([MOD-D1](#MOD-D1)), scaffolded as `pack.toml` by `yolo pack init --from-plugin` ([packinitplugin.go](../../internal/cli/packinitplugin.go)). A `config-overlay` can add `enabledPlugins` keys ([overlay rules](../reference/pack-system.md#overlay-rules)) | No pack concept. A mod is a folder with `.claude-plugin/plugin.json` and a `hooks/hooks.json` naming `modules` ([Create a mod](https://code.claude.com/docs/en/plugins/mods/create#write-a-mod-yourself)) | [G3](#g3-a-mods-repository-is-not-a-pack-by-itself) ([MOD-D1](#MOD-D1), built); [G10](#g10-a-mod-with-no-skills-folder-reaches-the-host-but-no-jail) (built) |
| **Install from npm** | pi installs `npm:` entries into the shared store; yolo runs no npm ([packs/pi/pack.toml](../../packs/pi/pack.toml)) | Nothing | An `npm` plugin source in a marketplace entry. A plugin's own `package.json` dependencies install with `--ignore-scripts` under 60 s ([loading reference](https://code.claude.com/docs/en/plugins/loading#nodejs-package-dependencies)). 2.1.288 also carries `claude plugin install <package>@npm`, straight from a registry and gated per account (*"Installing plugins straight from an npm registry (`<package>@npm`) is not enabled for this account"*); MEASURED: binary strings and `install --help`'s `--registry`, not in the docs fetched | *Claude's* |
| **Install from git** | pi clones `git:` entries per workspace; immutable per-commit trees are built only on a held branch ([the held store](../reference/pi-extension-store-builds.md#the-held-store)) | A git pack holding the plugin, a subdirectory allowed, pinned in `packs.lock.json` ([addr.go:7-12](../../internal/packsrc/addr.go#L7-L12); [pack-system.md](../reference/pack-system.md#fetch-refresh-lock)) | `github`, `git` and `git-subdir` plugin sources ([loading reference](https://code.claude.com/docs/en/plugins/loading#how-claude-code-computes-the-version)) | [G3](#g3-a-mods-repository-is-not-a-pack-by-itself) ([MOD-D1](#MOD-D1), built) |
| **Install from a local path** | A local path in `packages`, loaded in place ([pack-system.md, pi packages](../reference/pack-system.md#pi-packages)) | A `file://` pack holding the plugin. Also, with no yolo code: a plugin in the workspace's own `.claude/skills/<name>/` loads in place as a project skills-folder plugin, since the claude pack pre-accepts the workspace's trust dialog ([packs/claude/pack.toml](../../packs/claude/pack.toml)). MEASURED with a scratch config: `list --json` skips such a folder until `.claude.json` trusts it, then shows `<name>@skills-dir`, scope `project`, enabled | `--plugin-dir` and `CLAUDE_CODE_PLUGIN_DIRS` (`@inline`, one session), a `directory` marketplace loaded in place, the user and project skills folders ([loading reference](https://code.claude.com/docs/en/plugins/loading#in-place-and-copied-plugins)) | — |
| **Install from a marketplace** | pi has none | Never by yolo ([packdecl.go](../../internal/packdecl/packdecl.go)). Your own `/plugin install` in a jail lands in that workspace's `~/.claude` ([packs/claude/pack.toml](../../packs/claude/pack.toml)) | `claude plugin install name@marketplace`, copied to `cache/<marketplace>/<plugin>/<version>/` ([loading reference](https://code.claude.com/docs/en/plugins/loading#find-plugins-on-disk)). Scope `user` (the default), `project` or `local` picks only which settings file records `enabledPlugins`; the files land in the plugins root either way ([Install plugins](https://code.claude.com/docs/en/plugins/install#choose-an-install-scope); `install --help`). `/plugin install` opens a panel to choose the scope; the shell verb asks only before running a command a marketplace declares (`install --help`'s `-y`) | *Claude's*; [MOD-D3](#MOD-D3) (built) |
| **Where it lands, and its scope** | npm: one store per machine. git: per workspace ([packs/pi/pack.toml](../../packs/pi/pack.toml)). `files`: a read-only mount per launch | A wrapped plugin: `~/.claude/skills/<namespace>-<plugin>/` (or `<plugin>/` when `bare = true`), a read-only copy per launch in a jail ([assemble.go](../../internal/cli/run/assemble.go), [pack-system.md](../reference/pack-system.md#delivered-names)). Claude's own installs and `dev-mods`: per workspace | Plugins root per user, `@inline` per session, `~/.claude/dev-mods/<session>/` per session ([Create a mod](https://code.claude.com/docs/en/plugins/mods/create#ask-claude-for-a-mod)) | [G5](#g5-the-hosts-installed-plugins-never-reach-a-jail) ([MOD-D2](#MOD-D2)), [G7](#g7-a-mods-saved-state-is-per-workspace) |
| **Enable** | A file in pi's extensions folder, or an entry in `packages`, is loaded ([pack-system.md, pi packages](../reference/pack-system.md#pi-packages)) | A skills-folder plugin is on by default, so yolo writes no `enabledPlugins` ([derive.lua](../../packs/claude/derive.lua)). Your host `enabledPlugins` fold in ([packs/claude/pack.toml](../../packs/claude/pack.toml); [prism_claude_test.go:179-200](../../internal/entrypoint/prism_claude_test.go#L179-L200)) | `enabledPlugins`, merged key by key over six sources ([loading reference](https://code.claude.com/docs/en/plugins/loading#find-where-a-plugin-is-enabled)) | — |
| **Update and pin** | `pi update --extensions` before launch, hourly ([packs/pi/pack.toml](../../packs/pi/pack.toml); [prelaunchrefresh.go](../../internal/entrypoint/prelaunchrefresh.go)). Pins are pi's grammar; yolo pins nothing | A wrapped plugin moves with its pack: a commit never moves, a branch at most hourly ([pack-system.md](../reference/pack-system.md#fetch-refresh-lock)). A `--from-plugin` copy never updates ([packinitplugin.go](../../internal/cli/packinitplugin.go)) | Version from the manifest, the entry, or the commit. Auto-update after the first message, on by default for `claude-plugins-official` and marketplaces added from claude.ai, off for third-party ones unless their entry sets `autoUpdate`, and off under background-traffic-off ([loading reference](https://code.claude.com/docs/en/plugins/loading#when-auto-update-runs)) | [G8](#g8-marketplace-mods-do-not-auto-update-under-two-profiles) |
| **Share across workspaces** | One mutable store per machine, ruled a leak on 2026-09-26; the fix is held ([`pi-extension-store-builds.md` OQ-5](../reference/pi-extension-store-builds.md#OQ-5)) | Pack trees come from one machine pack store, placed per launch. Claude's own installs are per workspace. The host's plugin cache, marketplaces and marketplace index reach a jail on the host's own OS and architecture as a read-only seed ([MOD-D2](#MOD-D2), built). The claude.ai sync runs per workspace: this workspace's `~/.claude/plugins/synced/` exists (MEASURED) | A read-only seed directory ([Seed containers and CI](https://code.claude.com/docs/en/plugins/org#seed-containers-and-ci)). Plugins turned on for your claude.ai account load as `<name>@synced` in every session signed in with it, not under `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` or a token-only credential ([synced plugins](https://code.claude.com/docs/en/plugins/loading#synced-plugins)) | [G5](#g5-the-hosts-installed-plugins-never-reach-a-jail) ([MOD-D2](#MOD-D2)) |
| **Reach: jail (podman)** | Store linked by the `shared_directory` hook ([packhooks.go](../../internal/entrypoint/packhooks.go)) | Skills folder mounted read-only (MEASURED: `touch` there fails with `Read-only file system`) | — | — |
| **Reach: `yolo host`** | pi manages the real `~/.pi/agent`, with no pre-launch refresh ([host.go](../../internal/cli/host.go)) | `yolo host apply` writes a wrapped plugin into the real `~/.claude/skills`, replaced whole on change ([plugin.go](../../internal/hostskills/plugin.go)). `yolo host apply` writes yolo's LSP plugin there too ([at the host](../reference/mcp-configuration.md#at-the-host-yolo-host-apply-writes-it)) | The real plugins root | — |
| **Reach: macos-user** | Store mirrored into the workspace sidecar ([darwinhomelayout.go](../../internal/entrypoint/darwinhomelayout.go)) | Skills copied into the sandbox home, read-only; not yet measured on a Mac ([settings-per-setup.md](../../userguide/reference/settings-per-setup.md#what-a-pack-can-contribute-per-setup)) | — | Unmeasured |
| **Reach: Apple Container** | The machine store is a bind mount, its lock a `mkdir` because each jail is its own VM ([pi-extensions.md §17.3](../reference/pi-extensions.md#173-the-concurrency-tier)) | Skills as on podman ([settings-per-setup.md](../../userguide/reference/settings-per-setup.md#what-a-pack-can-contribute-per-setup)). A pack `mount` binds read-only from Apple Container 1.1.0 and skips below it ([kinds.go](../../internal/setupcensus/kinds.go)); [MOD-D2](#MOD-D2)'s `same_platform` gate skips the host plugins seed because the VM is Linux on a macOS host | — | [MOD-D2](#MOD-D2) |
| **Remove on deselect** | Gone at the next launch; at the host, inserted entries stay once their owner pack is gone too ([pack-system.md](../reference/pack-system.md#adding-entries-to-an-array-config-list)) | Gone at the next launch; at the host, a dropped pack's skills are archived behind a prompt ([pack-system.md](../reference/pack-system.md#retiring-a-dropped-packs-host-output)) | `claude plugin uninstall`; old versions go 14 days after they are orphaned ([loading reference](https://code.claude.com/docs/en/plugins/loading#cleanup-of-previous-versions)) | — |
| **Disclosure** | `files` and `config-list` print nothing at launch ([packloopholes.go](../../internal/cli/run/packloopholes.go)) | A wrapped plugin's declared and default-location hooks (including hooks modules with `claude plugin validate <dir>`, built in `043f8e08b`), MCP and LSP servers print per claim as code ([packloopholes.go](../../internal/cli/run/packloopholes.go), [pluginpack.go](../../internal/pluginpack/pluginpack.go)). A `config-overlay` that enables a marketplace plugin prints an unsuppressible launch disclosure line (built in [MOD-D3](#MOD-D3), `63e94d1bc`). A plugin in the workspace's `.claude/skills/` prints nothing | `claude plugin validate` prints `hooks:` and `calls:` ([Mods overview](https://code.claude.com/docs/en/plugins/mods/overview#list-what-a-mod-does-before-you-install-one)) | [G1](#g1-the-disclosure-cannot-see-a-mod-on-main) (built), [MOD-D3](#MOD-D3) (built) |
| **Validate and test** | Nothing pi-specific | yolo runs no Claude command on a pack | `claude plugin validate [--strict]`, `claude plugin test` with no session, sign-in or network, `details`, `eval` ([Create a mod](https://code.claude.com/docs/en/plugins/mods/create#check-what-claude-code-reads-from-your-mod)). `claude plugin test` in a folder holding no mod says whether mods can load here at all, though not whether an allowlist drops the skills folder ([Check whether mods can load](https://code.claude.com/docs/en/plugins/mods/troubleshoot#check-whether-mods-can-load)) | [G1](#g1-the-disclosure-cannot-see-a-mod-on-main) (built) |
| **Author a mod** | pi loads a file in place | In a jail, `~/.claude/dev-mods` is writable and kept per workspace (MEASURED). So is the workspace's `.claude/skills/`, which Claude watches like the user skills folder (reference:68). `claude plugin init` scaffolds into the read-only `~/.claude/skills`, so it cannot work there (INFERRED from the measured mount), and it scaffolds a plugin of command hooks, not a mod (reference:9). Documented in [`claude-plugins-and-mods.md`](../../userguide/guides/claude-plugins-and-mods.md) | Claude writes the mod into `dev-mods` and hot-reloads it after *Enable for this session*; it loads only in that session, and the folder is deleted after `cleanupPeriodDays` ([Create a mod](https://code.claude.com/docs/en/plugins/mods/create#use-the-mod-in-other-sessions)). It lays type declarations and a `tsconfig.json` into that folder and any `--plugin-dir` folder at each load ([reference:40-49](#sources)) | [G2](#g2-no-user-guide-page-says-how-to-bring-a-plugin-or-mod) (built), [G4](#g4---from-plugin-copies-claudes-generated-files) (built) |
| **Version floor and rollout flag** | `node_floor` ([packs/pi/pack.toml](../../packs/pi/pack.toml)) | None. A jail installs the latest Claude ([packs/claude/pack.toml](../../packs/claude/pack.toml)) | Mods need 2.1.287 or later ([Mods overview](https://code.claude.com/docs/en/plugins/mods/overview#turn-mods-on-or-off)), behind a remote rollout flag that defaults on ([footer research §5](claude-code-extensions-footer.md#5-what-it-cannot-do-and-what-it-costs)) | [G9](#g9-no-claude-version-floor-a-pack-can-declare) |
| **Managed policy** | None | Nothing reads or reports it | An allowlist without `{"source": "skills-dir"}` stops skills-folder plugins and the mods Claude writes; `disableSideloadFlags` stops `--plugin-dir`, `CLAUDE_CODE_PLUGIN_DIRS` and the mods Claude writes; `allowManagedModsOnly` stops every user mod ([control matrix](https://code.claude.com/docs/en/plugins/org#control-matrix); [admin guide](https://code.claude.com/docs/en/plugins/mods/admin#decide-whether-to-leave-mods-on)). In 2.1.288 any `strictPluginOnlyCustomization` lock also skips the skills-folder scan (MEASURED: minified binary strings; the docs name only plain skills) | [G6](#g6-an-organization-policy-silently-blocks-the-whole-route) |

### 1.1 Where Claude's own machinery already does the job

pi's installer keeps no lockfile and shares nothing across jails, so yolo built around it. Claude's installer
versions, caches and updates on its own, so the pi mechanisms mostly do not carry over:

- **A machine-wide read-write store is ruled out.** It is what got pi's store ruled a leak: one jail's install
  changes what another runs. The rulings are general, not pi's: no winner between jails
  ([pi-extension-store-builds.md OQ-3](../reference/pi-extension-store-builds.md#OQ-3)) and no leakage of effects
  between jails ([OQ-4](../reference/pi-extension-store-builds.md#OQ-4)). **Verdict: rejected.**
- **A pre-launch refresh is not needed.** Claude updates its own installs, with `claude plugin update` and with
  auto-update where a marketplace has it on, and a wrapped plugin moves with its pack's own fetch. The claude program declares no `refresh`
  ([packs/claude/pack.toml](../../packs/claude/pack.toml)), and a `claude plugin update` before every
  launch would be a vendor install verb in a jail. **Verdict: rejected.**
- **A yolo-built seed is ruled out.** Building one means running `claude plugin install` into a scratch plugins
  root: a vendor install verb filling a vendor cache. The placer principle says no vendor install verb runs in a
  jail and no vendor cache is filled ([pi-pack-extensions.md](../design/pi-pack-extensions.md)),
  and a seed built on the host still breaks the second half. It is the same reason yolo's
  LSP plugin was kept off marketplace ids ([OQ-LSP1](../reference/mcp-configuration.md#oq-lsp1)). **Verdict:
  rejected.**

**What already works, by composing settings or with no yolo code at all** (INFERRED from the code and docs
cited; not run end to end):

1. **Your host's marketplace plugins already follow you into each jail.** `claude plugin marketplace add` writes
   `extraKnownMarketplaces` into your user settings
   ([loading reference](https://code.claude.com/docs/en/plugins/loading#check-which-stage-a-plugin-reached)), and
   a user-scope install writes `enabledPlugins` there
   ([Install plugins](https://code.claude.com/docs/en/plugins/install)). Both reach the jail, because the settings surface folds in your host file
   ([packs/claude/pack.toml](../../packs/claude/pack.toml)). At session start Claude clones a declared
   marketplace it lacks and downloads the enabled plugins it has not cached
   ([loading reference](https://code.claude.com/docs/en/plugins/loading#plugins-and-marketplaces-that-arent-on-disk-at-session-start)).
   Today your host declares none (MEASURED: `enabledPlugins: {}`, no `extraKnownMarketplaces`).
2. **An in-jail install can be spread to every jail.** A `/plugin install` writes the same two keys into the
   jail's settings, which yolo captures per workspace. `yolo surface promote claude/settings` (formerly
   `yolo config promote`, [surfacecmd.go](../../internal/cli/surfacecmd.go)), run on the host,
   turns them into declared entries in your local pack, which renders in every jail and on the host.
3. **A pack can do the same.** A `config-overlay` on `claude/settings` may set `managed` keys
   ([overlay rules](../reference/pack-system.md#overlay-rules)). `enabledPlugins` is an object map, so the entry
   merges beside yours. pi needed `config-list` because its `packages` is an array; Claude's map does not
   ([pack-system.md, pi packages](../reference/pack-system.md#pi-packages)). No marketplace repository is
   needed: an `extraKnownMarketplaces` entry with a `settings` source lists plugins inline, each with a `github`
   or `git-subdir` source that a `sha` pins to one commit
   ([`extraKnownMarketplaces`](https://code.claude.com/docs/en/settings-reference#extraknownmarketplaces);
   [plugin sources](https://code.claude.com/docs/en/plugins/marketplace-reference#plugin-sources)). So one mod
   repository becomes one settings entry, pinned, with Claude doing the fetch. Today the overlay prints nothing at
   launch ([packloopholes.go](../../internal/cli/run/packloopholes.go)). Under designer decision
   [MOD-D3](#MOD-D3) (2026-12-02, reversible by the owner), any pack may declare these keys, and enabling plugins
   via `config-overlay` gets an unsuppressible launch disclosure line naming the pack and the enabled plugin ids.
4. **A mod kept in the repository already loads.** A plugin in the workspace's own `.claude/skills/<name>/`
   loads as a project skills-folder plugin, because the claude pack pre-accepts the workspace's trust dialog
   ([packs/claude/pack.toml](../../packs/claude/pack.toml); MEASURED with a scratch config, see
   [Appendix A](#appendix-a-evidence)). It is writable in a jail, watched for saves (reference:68), survives a
   restart, and reaches host sessions in the same folder and every collaborator who clones it.

What this costs, and what the rest of this doc is about:

- **Each workspace fetches its own copy.** The first session in a fresh workspace runs without the plugin until
  the background fetch lands and you run `/reload-plugins` or start again (SOURCED, same section). See
  [G5](#g5-the-hosts-installed-plugins-never-reach-a-jail).
- **A jail has no git credentials of yours**, so a private marketplace cannot be cloned there (INFERRED from
  AGENTS.md's credential boundary).
- **A host marketplace added from a local `directory` names a host path**, which a jail does not have (INFERRED).
- **Plugins turned on for your claude.ai account** already reach every jail on a subscription login, as
  `<name>@synced`, each workspace downloading its own copy (SOURCED,
  [synced plugins](https://code.claude.com/docs/en/plugins/loading#synced-plugins)). Not on Bedrock, or on the
  `codex` and routed profiles, which set `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` (INFERRED from the same page
  and [G8](#g8-marketplace-mods-do-not-auto-update-under-two-profiles)).

## 2. The gaps, and what each would cost

### G1. The disclosure cannot see a mod on main

**Built (`043f8e08b`).** When this research ran, `pluginpack.Components` reported only manifest-declared hooks,
leaving a mod's default `hooks/hooks.json` invisible. Both the default-location scan (`465de3b48`,
[pluginpack.go](../../internal/pluginpack/pluginpack.go)) and the hooks-module launch clause (`043f8e08b`,
[packloopholes.go](../../internal/cli/run/packloopholes.go),
[pluginhooksmodule_test.go](../../internal/cli/run/pluginhooksmodule_test.go)) are now on `main`: when a
disclosed plugin's `hooks/hooks.json` (or a hooks file named by path in the manifest) declares non-empty
`modules`, the launch line states that its hooks include a hooks module Claude Code loads into its own process
and prints `claude plugin validate <dir>` so the user can inspect what it calls.

- **Verdict: built (`043f8e08b`).**

### G2. No user-guide page says how to bring a plugin or mod

**Built (`976dfff32`).** [`userguide/guides/claude-plugins-and-mods.md`](../../userguide/guides/claude-plugins-and-mods.md)
now documents all four routes (wrapping as a pack, keeping a mod in `.claude/skills/`, host-enabled marketplace
plugins, and in-jail `/plugin install` + `yolo surface promote`), developing a mod in a jail, what yolo
discloses, the per-workspace store and profile auto-update notes, and the organization allowlist trap. Once
[MOD-D1](#MOD-D1) to [MOD-D3](#MOD-D3) land, its *Planned* section updates to reflect them.

- **Verdict: built (`976dfff32`); update its *Planned* section as [MOD-D1](#MOD-D1)–[MOD-D3](#MOD-D3) land.**

### G3. A mod's repository is not a pack by itself

**Today.** A repository with `.claude-plugin/plugin.json` at its root and no pack manifest (`pack.toml`,
`pack.json`, or `pack.jsonc`) can be listed in `packs`. It arrives the way any manifest-less pack does: its
content goes to every skills folder the selected packs name ([mergedest.go](../../internal/packload/mergedest.go)),
at the default flat plugin tier. A flat delivery carries skills only
([plugin.go](../../internal/hostskills/plugin.go)), so the hooks module never arrives and is refused by name.

To get it whole today you need a pack manifest saying `skills_tier = "namespaced"`
([PN-D14](../reference/pack-system.md#PN-D14)). In your own repository the pack root may itself be the plugin
([pluginpack.go](../../internal/pluginpack/pluginpack.go)), and since [G10](#g10-a-mod-with-no-skills-folder-reaches-the-host-but-no-jail)
landed that shape reaches both the host and jails. For someone else's repository, it still means
`yolo pack init --from-plugin`, which copies the tree under the pack's `skills/`, and that copy never updates on
its own ([packinitplugin.go](../../internal/cli/packinitplugin.go)).

**Claude's own way to make a mod one entry**, with no yolo build: an inline `settings` marketplace naming the
repository at a `sha`, written by a `config-overlay`
([§1.1](#11-where-claudes-own-machinery-already-does-the-job), item 3). It differs from G3 in who fetches. Claude
fetches per workspace, needs the network and, for a private repository, git credentials the jail lacks, and
installs the plugin's dependencies. yolo fetches once on the host, pins in `packs.lock.json`, and names the
module at launch. Both routes are allowed; [MOD-D3](#MOD-D3) settles the overlay route and its launch disclosure.

**Settled ([MOD-D1](#MOD-D1), designer decision 2026-12-02, reversible by the owner).** Option A — a
**manifest-less** pack (no `pack.toml`, `pack.json`, or `pack.jsonc`) whose root carries
`.claude-plugin/plugin.json` is resolved as `namespaced` for whole-plugin delivery, so a mod's repository
becomes one `packs` line, pinned like any pack:
`"git+https://github.com/<owner>/<repo>//<path>?ref=<commit>"`.

Normative rules and edge cases:

- **Manifest-less root plugins only.** If a pack carries a manifest (`pack.toml`, `pack.json`, or `pack.jsonc`),
  its explicit `skills_tier` continues to govern ([PN-D14](../reference/pack-system.md#PN-D14)): omitting
  `skills_tier` or setting `skills_tier = "flat"` on a manifested wrapper still delivers only flat skills and
  refuses hooks and MCP servers by name. A manifest-less pack whose root has no `.claude-plugin/plugin.json`
  (even if it holds a plugin nested under `skills/<subplugin>/`) stays at the default flat tier.
- **Same delivery, naming, fencing, and disclosure on both notches.** The inferred tier feeds the single
  `hostskills` writer on both jails and `yolo host apply`, landing at every skills folder the selected packs
  name under the pack-naming rules (`<namespace>-<manifest name>`, or `<manifest name>` when the `packs` entry
  or source sets `bare = true`), subject to collision refusal, reserved-child fencing (e.g. `synced`), and the
  unsuppressible code-running / hooks-module disclosure.
- **Smallest version:** one inference where the pack's plugin tier is resolved, read by both notches through the
  one writer, and tests through a staged manifest-less root-plugin pack on both jail and `yolo host apply`.
- **Cost:** small in code.
- **Verdict: built ([MOD-D1](#MOD-D1)).** `packload.Pack.InferredRootPluginTier`
  ([plugins.go](../../internal/packload/plugins.go)), `pluginpack.Plugin.HasClaudeManifest`
  ([pluginpack.go](../../internal/pluginpack/pluginpack.go)), and `hostskills.PackLayer`
  ([compose.go](../../internal/hostskills/compose.go)) infer `TierNamespaced` for a manifest-less root
  Claude plugin on both notches, pinned by [jailrootplugin_test.go](../../internal/cli/run/jailrootplugin_test.go),
  [applyhostrootmod_test.go](../../internal/cli/applyhostrootmod_test.go), and
  [plugins_test.go](../../internal/packload/plugins_test.go).

### G4. --from-plugin copies Claude's generated files

**Built ([MOD-D1](#MOD-D1)).** `copyPluginTree` ([packinitplugin.go](../../internal/cli/packinitplugin.go))
now skips `.claude-plugin/types/` and a root `tsconfig.json` whose `extends` points into
`.claude-plugin/types/`, while keeping user-authored and nested `tsconfig.json` files (pinned by
[packinitplugin_test.go](../../internal/cli/packinitplugin_test.go)).

- **Verdict: built ([MOD-D1](#MOD-D1)).**

### G5. The host's installed plugins never reach a jail

**Built ([MOD-D2](#MOD-D2)).** When this research ran, your host's `enabledPlugins` reached every jail, but the
plugin files did not: nothing mounted the host's plugins root (READ), so each workspace fetched its own ([§1.1](#11-where-claudes-own-machinery-already-does-the-job)).
That was the closest thing to pi's problem: a mod installed once should be usable everywhere. Claude's claude.ai
sync already covers the plugins you turn on for your account, on a subscription login only
([§1.1](#11-where-claudes-own-machinery-already-does-the-job)).

**Settled ([MOD-D2](#MOD-D2), designer decision 2026-12-02, amended 2026-12-21, reversible by the owner).** Option A — every claude
jail with a matching host OS/arch receives the host's plugins root as a read-only seed directory. A seed has the
plugins root's own layout and *"can be mounted at a different path than you built it at"*; Claude never writes it
and turns its auto-update off
([Seed containers and CI](https://code.claude.com/docs/en/plugins/org#seed-containers-and-ci)). Its plugins load
only where `enabledPlugins` names them, which your host settings already do.

Normative rules and edge cases (all core primitives below are generic — core adds no Claude- or plugin-specific
switch):

- **Three generic manifest modifiers, no new kind.** Today `packdecl.KindMount` (`[[mount]]`,
  [contributes.go](../../internal/packdecl/contributes.go)) takes only `host` and `into`: `packCtxMounts`
  ([ctxmounts.go](../../internal/cli/run/ctxmounts.go)) warns on every missing host path, binds on `PodmanMac`
  and `AppleContainer` 1.1.0+ ([kinds.go](../../internal/setupcensus/kinds.go)), and `macosCtxLinks` /
  `planMacosUserCtxMounts` ([macosctxtree.go](../../internal/cli/run/macosctxtree.go)) refuses any `macos-user`
  launch whose declared home-relative mount directory exists (`DP-D15`). Likewise `packdecl.KindEnv` (`[[env]]`)
  has no mount-delivery gate. Adding three optional, skew-tolerant fields (older tolerant readers ignore unknown
  contribution fields per [releasedecode_test.go](../../packs/releasedecode_test.go)) closes those holes cleanly:
  1. `optional = true` on `[[mount]]` (default `false`; refused on any kind other than `mount`): when `~/<host>`
     does not exist on the host, `packCtxMounts` skips it silently instead of printing
     `Warning: pack <name> mount source does not exist, skipping`.
  2. `same_platform = true` on `[[mount]]` (default `false`; refused on any kind other than `mount`):
     `packCtxMounts` delivers the mount only when the jail runtime shares the host's OS and architecture
     (`hostcas.HostPlatform() == hostcas.JailPlatform()` on container backends — Linux host → Linux Podman jail,
     matching [hostcas.go](../../internal/hostcas/hostcas.go)) and skips it silently without warning or refusal on
     cross-OS container VMs (`PodmanMac`, `AppleContainer` on macOS) and on `macos-user` (where home-relative
     directory mounts are refused under `DP-D15` and seed behavior is unmeasured on a Mac).
  3. `when_mount = "<into>"` on `[[env]]` (optional relative path validated with `appendPathProblems`; refused on
     any kind other than `env` and on private `bin` env; always withheld on unconfined `yolo host` just like
     `jail_only = true`): core exports `vars` into the jail's env channel (`yolo-user-env.sh` / per-agent env
     files) **if and only if** this launch's `packCtxMounts` actually delivered a pack mount whose `into` equals
     `when_mount` (exact match).
- **Declared in [`packs/claude/pack.toml`](../../packs/claude/pack.toml).** Three `[[mount]]` entries with
  `optional = true` and `same_platform = true` carry the seed's parts into `/ctx/claude-plugin-seed/`:
  - `host = ".claude/plugins/cache"`, `into = "claude-plugin-seed/cache"`
  - `host = ".claude/plugins/marketplaces"`, `into = "claude-plugin-seed/marketplaces"`
  - `host = ".claude/plugins/known_marketplaces.json"`, `into = "claude-plugin-seed/known_marketplaces.json"`
  Paired with one `[[env]]` entry: `jail_only = true`,
  `when_mount = "claude-plugin-seed/known_marketplaces.json"`,
  `vars = { CLAUDE_CODE_PLUGIN_SEED_DIR = "/ctx/claude-plugin-seed" }`.
  **Never mount `data/` or `store/`**, which hold plugins' own saved per-machine state.
- **Degenerate inputs and failure paths.**
  - Host has no `~/.claude/plugins` (or lacks `known_marketplaces.json`, including hosts with `enabledPlugins: {}`
    and no marketplaces): missing paths are skipped with no warning, `CLAUDE_CODE_PLUGIN_SEED_DIR` is not
    exported, and per-workspace fetching continues unchanged.
  - Host has `known_marketplaces.json` and `marketplaces/` while `cache/` is absent (a marketplace added with no
    plugin cached yet): existing paths bind read-only, the missing `cache/` is skipped silently, and
    `CLAUDE_CODE_PLUGIN_SEED_DIR` is exported.
  - Cross-OS containers (`PodmanMac`, `AppleContainer` on macOS), `macos-user`, unconfined `yolo host`, and sealed
    builds (which withhold `KindMount` host reads): zero seed mounts cross, no warning or refusal is emitted, and
    `CLAUDE_CODE_PLUGIN_SEED_DIR` is withheld.
  - Single-file mount (`known_marketplaces.json`) uses the existing `ROFileMountArg` path in `hostMountArgs`
    ([packhostgrants.go](../../internal/cli/run/packhostgrants.go)); directory mounts use `-v <src>:<dest>:ro`.
- **Pure/effectful split and truthful disclosure.** Today `packCtxMounts`
  ([ctxmounts.go](../../internal/cli/run/ctxmounts.go)) is an effectful selector — it probes the host filesystem
  (`isDir` / `isFile`) and invokes its `note` diagnostic callback, feeding `hostMountArgs` and `briefedCtxMounts`
  on container backends and supplying the initial pack-mount list to `macosCtxLinks`
  ([macosctxtree.go](../../internal/cli/run/macosctxtree.go)), which remains `macos-user`'s own siting decider.
  Extract the mount-eligibility decision (`optional`, `same_platform`, backend `:ro` support, and host-path
  presence → deliver / skip-silent / skip-warn) into a pure helper called by `packCtxMounts`, keeping
  `packCtxMounts` as the effectful filesystem-probe and diagnostic shell; skipping `same_platform = true` there
  drops those grants before `macosCtxLinks` passes them to `macosuser.SiteContextLinks`, without unifying or
  altering `macosCtxLinks`'s siting ownership. Filter `when_mount` env vars purely against the delivered mount
  `into` set, separate from the effectful shells (`hostMountArgs`, `yolo-user-env.sh` channel write, and launch
  disclosure in `notePackHostAccess`, [`run.go`](../../internal/cli/run/run.go), which filters claims via
  `disclosedClaimsWhere` in [packloopholes.go](../../internal/cli/run/packloopholes.go)). Static
  `yolo pack footprint` continues to report every declared `mount` and `env` (noting `optional`,
  `same_platform`, and `when_mount`). At launch, `notePackHostAccess` discloses every delivered `optional` /
  `same_platform` mount and every delivered `when_mount` env var unsuppressibly, and omits ones this launch
  skipped (`DP-B2`: never claim a host read or env var that did not cross). Host plugin paths are strictly
  read-only; yolo never writes under `~/.claude/plugins`.
- **Organization policy interaction.** An organization allowlist checks a seed marketplace's source too
  ([seed rules](https://code.claude.com/docs/en/plugins/org#seed-containers-and-ci)), so the policy in
  [G6](#g6-an-organization-policy-silently-blocks-the-whole-route) stops a seed as well; yolo does not bypass
  organization policy.
- **Why this differs from the 2026-09-19 ruling.** Mounting the host's own copy read-only runs no vendor install
  verb and reproduces no cache layout ([pi-pack-extensions.md §7.2](../design/pi-pack-extensions.md#72-the-decision)).
  A host update writes a new version folder and keeps the old one 14 days, so a running session is not broken
  (SOURCED, [cleanup](https://code.claude.com/docs/en/plugins/loading#cleanup-of-previous-versions)).
- **Post-build live verification check (amended 2026-12-21).** Claude's static commands never read a seed
  (MEASURED: `list`, `details` and `marketplace list` touched no file under one), and automated runs may never
  start Claude interactively or make API calls ([AGENTS.md](../../AGENTS.md#testing--workflow)). Keeping a live Claude
  session as a *pre-build* gate therefore deadlocks automated builds. Because Claude Code's public documentation
  explicitly guarantees relocated read-only seed mounting (and 2.1.288 carries `CLAUDE_CODE_PLUGIN_SEED_DIR`
  beside *"registered from the read-only seed directory"*, [Appendix A](#appendix-a-evidence)), and because the
  `optional` + `same_platform` + `when_mount` gates make the change a strict no-op on hosts without host
  marketplaces and strictly `:ro` when active, MOD-D2 builds now — verified by unit tests,
  [`packs/releasedecode_test.go`](../../packs/releasedecode_test.go), and a nested-jail check confirming the
  read-only `/ctx/claude-plugin-seed` binds and `CLAUDE_CODE_PLUGIN_SEED_DIR` env — and the human live session
  confirming a relocated seed loads a host-enabled plugin moves to a **post-build verification check**. If that
  live check uncovers a Claude Code relocation bug, revert the four
  [`packs/claude/pack.toml`](../../packs/claude/pack.toml) declarations and fall back to per-workspace fetches.
- **The live check is recorded, not awaited (designer decision, 2026-12-26, reversible by the owner).** No
  automated run can produce a person's result, so no build task waits for one.
  [MOD-D2 live check](#mod-d2-live-check) holds the steps, the pass condition and the rules for reading a
  failure, with the result marked UNMEASURED until a person reports one. The seed case uses Claude Code's own
  documented check: the `init` event
  of `claude -p --output-format stream-json --verbose` lists each loaded plugin's `path`, which is under the seed
  when the seed supplied it (SOURCED,
  [Seed containers and CI](https://code.claude.com/docs/en/plugins/org#seed-containers-and-ci), read 2026-12-26).
  That command makes a model call, so only a person runs it.
- **Verdict: built ([MOD-D2](#MOD-D2), [evidence](#mod-d2-build-evidence)). The human live check of the relocated seed is open: [MOD-D2 live check](#mod-d2-live-check).**

### G6. An organization policy silently blocks the whole route

**Today.** With a Team or Enterprise login, Claude applies its organization's server-delivered policy
([server-managed settings](https://code.claude.com/docs/en/server-managed-settings#platform-availability)). Any
`strictKnownMarketplaces` allowlist without `{"source": "skills-dir"}` stops every skills-folder plugin
([keep skills-directory plugins loading](https://code.claude.com/docs/en/plugins/org#keep-skills-directory-plugins-loading)),
the mods Claude writes too ([admin guide](https://code.claude.com/docs/en/plugins/mods/admin#decide-whether-to-leave-mods-on)).
That is every plugin yolo delivers: wrapped plugins, yolo's LSP plugin and the planned footer plugin.

- **Seen here.** The policy cached in this jail's `~/.claude/remote-settings.json` sets
  `strictKnownMarketplaces: []` (MEASURED). An empty allowlist blocks every marketplace source, the official one
  included ([control matrix](https://code.claude.com/docs/en/plugins/org#control-matrix)), and a seed's
  marketplaces with it. So where it applies, no marketplace, seed, skills-folder or mods-folder route
  loads a mod, [MOD-D2](#MOD-D2) and [MOD-D3](#MOD-D3) included; `--plugin-dir` and `CLAUDE_CODE_PLUGIN_DIRS`
  still would, since the policy sets no `disableSideloadFlags` (SOURCED for each rule; the combination INFERRED;
  whether claude.ai-synced plugins pass it is unread).
- **A second key does the same.** In 2.1.288 the skills-folder scan also returns nothing when
  `strictPluginOnlyCustomization` is `true` or names any of `skills`, `agents`, `hooks` or `mcp` (MEASURED: minified
  binary strings, the scan's guard reading that key; the docs say only that plain skills stop).
- **When it applies.** A launch that exports a `CLAUDE_CODE_USE_*` variable or a non-default
  `ANTHROPIC_BASE_URL` skips the fetch (SOURCED, same page). This jail runs on Bedrock, so the cached copy should
  not apply to it (INFERRED). A subscription launch in this workspace would likely load none of yolo's plugins
  (INFERRED, not seen live).
- **What the user sees.** Only an Errors row in `/plugin`.

**A correction to two documents, made in place.** [The footer research §5](claude-code-extensions-footer.md#5-what-it-cannot-do-and-what-it-costs)
and [OQ-LSP3's falsifier](../reference/mcp-configuration.md#oq-lsp3) said `disableSideloadFlags` stops the skills
folder. Claude's control matrix says it rejects `--plugin-dir`, `--plugin-url`, `--agents`, the SDK's `plugins`
option, `--mcp-config` and `CLAUDE_CODE_PLUGIN_DIRS`, and does not list the skills folder
([control matrix](https://code.claude.com/docs/en/plugins/org#control-matrix), SOURCED). The binary agrees: the
skills-folder scan's guard reads the allowlist, the blocklist and `strictPluginOnlyCustomization`, never
`disableSideloadFlags`, which does refuse the mods folder's hot reload (MEASURED, binary strings). Both lines now
say so.

**What yolo would add.** A notice the claude pack declares: when the cached policy, or a managed settings file at
the host, sets an allowlist without the skills-folder entry, say that yolo's plugins will not load, and that the
organization's admin is who can change it.

- **Cost:** small, once packs can declare such a check at all. The `directory` kind shipped in
  [the agent directory map](../reference/agent-directory-map.md) (whose [AM-D28](../reference/agent-directory-map.md#AM-D28)
  absorbed [pack-declared file diagnostics](../reference/agent-directory-map.md#AM-D28), now superseded); G6 waits on the `claude` map slice.
- **Rejected: switching to `CLAUDE_CODE_PLUGIN_DIRS`**, which an allowlist does not cover
  ([plan for what managed settings can't enforce](https://code.claude.com/docs/en/plugins/org#plan-for-what-managed-settings-cant-enforce)).
  Choosing a route because a policy misses it works against the organization's stated choice.
- **Verdict: deferred to the `claude` map slice of [the agent directory map](../reference/agent-directory-map.md#follow-on-rollout) ([AM-D28](../reference/agent-directory-map.md#AM-D28), [AM-D30](../reference/agent-directory-map.md#AM-D30)) — out of scope for this document's remaining build work; until then [`claude-plugins-and-mods.md`](../../userguide/guides/claude-plugins-and-mods.md) names it.**

### G7. A mod's saved state is per workspace

Claude describes `$.store` as *"a key-value store that every session on the machine shares"*
([Mods reference](https://code.claude.com/docs/en/plugins/mods/reference)). In a jail it lives in the
workspace's `~/.claude/plugins/store/` (MEASURED: a built-in mod's store file there), as does
`${CLAUDE_PLUGIN_DATA}` ([loading reference](https://code.claude.com/docs/en/plugins/loading#find-plugins-on-disk)).
So a mod's saved state differs per workspace and from the host. Its options do not all follow: non-secret ones
sit in user settings under `pluginConfigs`, which the host's settings feed, and secret ones in
`~/.claude/.credentials.json` ([`pluginConfigs`](https://code.claude.com/docs/en/settings-reference#pluginconfigs)),
which the claude pack shares across workspaces ([packs/claude/pack.toml](../../packs/claude/pack.toml);
INFERRED that a mod's secret lands there in a jail).

**Verdict: keep it; documented in [`claude-plugins-and-mods.md`](../../userguide/guides/claude-plugins-and-mods.md).**
Sharing it read-write is the leak [§1.1](#11-where-claudes-own-machinery-already-does-the-job) rules out.

### G8. Marketplace mods do not auto-update under two profiles

yolo turns Claude's background traffic off on the `codex` profile and on routed providers
([derive.lua](../../packs/claude/derive.lua)). That also
turns off plugin auto-update unless `FORCE_AUTOUPDATE_PLUGINS=1` is set
([loading reference](https://code.claude.com/docs/en/plugins/loading#when-auto-update-runs)). A wrapped plugin is
unaffected, and a third-party marketplace auto-updates on no profile unless its entry sets `autoUpdate` (same
section).

**Verdict: not now; documented in [`claude-plugins-and-mods.md`](../../userguide/guides/claude-plugins-and-mods.md).**
The plugin still updates the next time the workspace starts on another profile; set the variable in the claude
derive only if someone hits it.

### G9. No Claude version floor a pack can declare

Mods need 2.1.287 or later. `node_floor` is the only floor a pack declares. A jail installs the latest Claude,
and `yolo host` runs the host's own copy ([host.go](../../internal/cli/host.go)), so both
notches run a recent one.

**Verdict: not now.** Revisit if a mod ships for a notch that can run an older Claude.

### G10. A mod with no skills folder reaches the host but no jail

**Built (`8d0e86bf5`).** When this research ran, a root plugin with no `skills/` folder reached `yolo host apply`
but had no layer in the jail's skill plan. `jailSkillSources` ([jailskills.go](../../internal/cli/run/jailskills.go))
and `packload.Pack.SkillsAudience` ([governance.go](../../internal/packload/governance.go)) now carry a pack's
root plugins to the destinations its skills reach even when `skills/` is absent, pinned by
[jailrootplugin_test.go](../../internal/cli/run/jailrootplugin_test.go) and
[applyhostrootmod_test.go](../../internal/cli/applyhostrootmod_test.go).

- **Verdict: built (`8d0e86bf5`).**

## 3. Recommendation

**Compose, never install.** yolo carries Claude's settings and places plugin trees. Claude's own marketplace,
`enabledPlugins` and auto-update do the installing, pinning and updating. Everything Claude-specific below is
declared by `packs/claude`, except G1, G3, G4 and G10, which extend the plugin-layout reading and delivery core
already does in `pluginpack`, `hostskills` and `yolo pack init`, and G5's three generic pack-manifest modifiers
(`optional` and `same_platform` on `KindMount`, `when_mount` on `KindEnv`).

Build order:

1. **G1, the hooks-module line** — **BUILT (`043f8e08b`).**
2. **G2, the user-guide page** — **BUILT (`976dfff32`)**, at
   [`userguide/guides/claude-plugins-and-mods.md`](../../userguide/guides/claude-plugins-and-mods.md).
3. **G10, the jail delivering a root plugin with no skills folder** — **BUILT (`8d0e86bf5`).**
4. **G3 and G4 ([MOD-D1](#MOD-D1))** — **BUILT.** Manifest-less root-plugin packs infer whole-plugin
   delivery in `hostskills.PackLayer` via `packload.Pack.InferredRootPluginTier`, and
   `yolo pack init --from-plugin` skips `.claude-plugin/types/` and its generated root `tsconfig.json`.
5. **G5 ([MOD-D2](#MOD-D2))** — **BUILT.** The generic modifiers are in `488e93598`, delivery, env and
   disclosure gating in `779b8cfc3`, and the four [`packs/claude/pack.toml`](../../packs/claude/pack.toml)
   declarations with the guide update in `371707503`. Focused unit tests and a nested-jail check passed
   ([build evidence](#mod-d2-build-evidence)).
   - **Human check, still open:** [MOD-D2 live check](#mod-d2-live-check),
     one human Claude session on a Linux host with a host-enabled marketplace plugin, confirming that the
     relocated read-only `CLAUDE_CODE_PLUGIN_SEED_DIR=/ctx/claude-plugin-seed` loads it. Its
     result is UNMEASURED until a person reports one, and it holds up no build task. No rollback has been
     made; a confirmed loader failure reverts only the four declarations.
6. **Overlay plugin disclosure and guide update ([MOD-D3](#MOD-D3))** — **BUILT.**
   `overlayPluginJailCodeSummary` ([packloopholes.go](../../internal/cli/run/packloopholes.go)) emits an
   unsuppressible launch disclosure line whenever a pack's `config-overlay` (or conventional `overlays/` file)
   enables plugins in `enabledPlugins` or declares `extraKnownMarketplaces` (pinned by
   [overlayplugindisclosure_test.go](../../internal/cli/run/overlayplugindisclosure_test.go) and the
   unsuppressibility guard in [packloopholes_test.go](../../internal/cli/run/packloopholes_test.go)), and
   [`claude-plugins-and-mods.md`](../../userguide/guides/claude-plugins-and-mods.md) documents both routes.
7. **G6, the policy notice** — **OUT OF SCOPE HERE**, tracked with the `claude` map slice of
   [`agent-directory-map.md`](../reference/agent-directory-map.md#AM-D28)
   ([AM-D30](../reference/agent-directory-map.md#AM-D30)). With step 5 built, no automatable build work remains in
   this document.

Not now: G7, G8 and G9, each named on the guide page instead.

## 4. Open Questions

None. Every filed question is settled in the [Decision Ledger](#5-decision-ledger)
([OQ-MOD1](#OQ-MOD1) / [MOD-D1](#MOD-D1), [OQ-MOD2](#OQ-MOD2) / [MOD-D2](#MOD-D2), and
[OQ-MOD3](#OQ-MOD3) / [MOD-D3](#MOD-D3) are designer decisions from 2026-12-02, with
[MOD-D2](#MOD-D2) amended 2026-12-21, that the owner may overturn).

## 5. Decision Ledger

Designer decisions settling [OQ-MOD1](#OQ-MOD1) to [OQ-MOD3](#OQ-MOD3) (each reversible by the owner):

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="MOD-D1"></a><a id="OQ-MOD1"></a>**MOD-D1 ([OQ-MOD1](#OQ-MOD1))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — a plugin manifest at a manifest-less pack's root is the opt-in to whole-plugin delivery.** When a pack has no yolo manifest (`pack.toml`, `pack.json`, `pack.jsonc`) and its root carries `.claude-plugin/plugin.json`, yolo delivers the plugin whole (`namespaced` plugin tier) to every skills folder the selected packs name, under pack-naming rules (`<namespace>-<manifest name>`, or `<manifest name>` when `bare = true`), with the same collision refusal, reserved-child fencing (`synced`), and code-running / hooks-module disclosure on both notches. Manifested packs continue to follow `skills_tier` ([PN-D14](../reference/pack-system.md#PN-D14)); manifest-less packs without a root plugin stay flat. `yolo pack init --from-plugin` also skips `.claude-plugin/types/` and a root `tsconfig.json` extending it ([G4](#g4---from-plugin-copies-claudes-generated-files)). Rejected alternatives: **B** (per-entry `skills_tier` in `packs` config adds a config key for a fact already in the plugin manifest); **C** (keeping the wrapper forces a static `--from-plugin` copy that never updates on its own) | 2026-12-02 | [G3](#g3-a-mods-repository-is-not-a-pack-by-itself), [G4](#g4---from-plugin-copies-claudes-generated-files), [§3](#3-recommendation) | built (2026-12-02) |
| <a id="MOD-D2"></a><a id="OQ-MOD2"></a>**MOD-D2 ([OQ-MOD2](#OQ-MOD2))** | *Designer decision (2026-12-02, amended 2026-12-21, reversible by the owner).* **Option A — every matching-OS/arch claude jail mounts the host's plugins root read-only as a seed directory via generic manifest gates.** Core adds three generic, skew-tolerant modifiers (no Claude-specific logic): `optional` (silent skip when absent) and `same_platform` (`hostcas.HostPlatform() == hostcas.JailPlatform()`, cleanly skipping cross-OS `PodmanMac`/`AppleContainer` VMs and `macos-user` without warning or `DP-D15` refusal) on `packdecl.KindMount`, plus `when_mount` (export `vars` only when the named mount `into` was delivered, always withheld on `yolo host`) on `packdecl.KindEnv`, with `notePackHostAccess` disclosing delivered conditional mounts and env vars truthfully. [`packs/claude/pack.toml`](../../packs/claude/pack.toml) declares three `optional = true, same_platform = true` `[[mount]]` entries (`~/.claude/plugins/{cache,marketplaces,known_marketplaces.json}` → `/ctx/claude-plugin-seed/...`, never `data/` or `store/`) and sets `CLAUDE_CODE_PLUGIN_SEED_DIR = "/ctx/claude-plugin-seed"` with `jail_only = true, when_mount = "claude-plugin-seed/known_marketplaces.json"`. The 2026-12-21 amendment moves the human live relocated-seed check from a pre-build blocker to a post-build verification check so MOD-D2 can ship now (zero effect when host plugins are absent, strictly `:ro` when active, cleanly revertible). A 2026-12-26 designer amendment, also reversible by the owner, makes the plan's Task m5 record that check as open and UNMEASURED instead of waiting for a person's result. Rejected alternatives: **B** (behind a user config knob leaves host `enabledPlugins` half-wired by default for no security gain); **C** (no seed forces every fresh workspace to re-download host plugins and miss them in its first session) | 2026-12-21 | [G5](#g5-the-hosts-installed-plugins-never-reach-a-jail), [§3](#3-recommendation) | built (2026-12-26; `488e93598`, `779b8cfc3`, `371707503`; [evidence](#mod-d2-build-evidence)) |
| <a id="MOD-D3"></a><a id="OQ-MOD3"></a>**MOD-D3 ([OQ-MOD3](#OQ-MOD3))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — any pack may enable a marketplace plugin via `config-overlay` on `claude/settings`, with an unsuppressible launch disclosure line.** Packs may declare `extraKnownMarketplaces` (including inline `settings` marketplaces pinned by `sha`) and `enabledPlugins` via `config-overlay` and leave fetching, pinning, dependency installs and updates to Claude (yolo runs no vendor install verb and fills no vendor cache, preserving the placer principle). Because this causes Claude to fetch and run code at session start, every launch prints an unsuppressible disclosure line naming the pack and the plugin ids its overlay enables (keeping core free of agent-name switches). Documented in [`claude-plugins-and-mods.md`](../../userguide/guides/claude-plugins-and-mods.md). Rejected alternatives: **B** (user config / local pack only blocks team and shared packs from declaring pinned marketplace plugins with npm dependencies); **C** (requiring every pack to vendor plugin trees loses Claude's version pinning, auto-updates and `package.json` dependency installs) | 2026-12-02 | [§1.1](#11-where-claudes-own-machinery-already-does-the-job), [§3](#3-recommendation) | built (2026-12-02) |

## Fast-moving — verify before building

- **Claude Code's documentation pages**, fetched 2026-10-03 against 2.1.288. The mods pages are new with 2.1.287.
- **The seed directory's rules**: read-only, forced auto-update off, re-mountable at another path, overriding a
  same-named marketplace. All SOURCED; none seen live (tracked as [MOD-D2](#MOD-D2)'s post-build human live
  verification check).
- **Which folders Claude lays types into**: the mods folder and `--plugin-dir` or `CLAUDE_CODE_PLUGIN_DIRS`
  folders, per the 2.1.288 reference; not the skills folder.
- **Policy reach**: which logins fetch server-managed settings, and that a third-party provider skips them.
- **`claude plugin list` and `details`** read no seed and register no settings-declared marketplace in 2.1.288.
- **Binary-only facts**: `<package>@npm` installs, and `strictPluginOnlyCustomization` skipping the skills-folder
  scan, are read from 2.1.288's minified strings and are in no page fetched.

## Appendix A: evidence

Every Claude run used `/home/agent/.local/share/claude/versions/2.1.288` directly (not the jail's launcher), a scratch
`CLAUDE_CONFIG_DIR` under `/tmp`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, `DISABLE_TELEMETRY=1`, a dead
proxy at `127.0.0.1:9`, and no provider variable.

| Claim | Evidence | Label |
| :--- | :--- | :--- |
| A settings-declared `directory` marketplace is not registered by the static commands | `extraKnownMarketplaces` naming a local marketplace plus `enabledPlugins` for its plugin: `claude plugin list --json` printed `[]`, nothing was written under the config's `plugins/`, and `claude plugin details probe@yolo-probe` printed *"Marketplace 'yolo-probe' not found in configuration"* | MEASURED |
| `CLAUDE_CODE_PLUGIN_DIRS` loads a folder in place, from the process env or the settings `env` block | Both ways, `list --json` showed `probe@inline`, `"scope": "session"`, `installPath` the folder itself | MEASURED |
| A skills-folder plugin is listed and enabled | A copy under the scratch config's `skills/`: `probe2@skills-dir`, `"scope": "user"`, `"enabled": true` | MEASURED |
| Claude's inventory does not count a hooks module | `claude plugin details probe@inline` printed `Hooks (0)`; `claude plugin validate` on the same folder printed `hooks: session.start` and `calls: $.ui.status` | MEASURED |
| The static commands never read a seed | A hand-built seed named by `CLAUDE_CODE_PLUGIN_SEED_DIR`: `list --json` printed `[]`, and `strace -e trace=file` over it showed no path under the seed; `details` and `marketplace list` did not see its marketplace | MEASURED |
| The seed is still in 2.1.288 | `CLAUDE_CODE_PLUGIN_SEED_DIR` occurs 6 times in the binary, beside *"registered from the read-only seed directory"* | MEASURED |
| Nothing left the jail | Each `list` attempted three connections, all to the dead proxy, and none elsewhere (`strace -e trace=connect`) | MEASURED |
| The jail's skills folder is read-only | `touch` and `mkdir` under `~/.claude/skills` failed with `Read-only file system`; `/proc/self/mountinfo` shows it `ro` | MEASURED |
| A mod's store is per workspace | `~/.claude/plugins/store/` in this workspace's `.claude` holds a built-in mod's JSON file | MEASURED |
| `dev-mods` is writable here | `~/.claude/dev-mods/<this session>/` exists, empty | MEASURED |
| The cached organization policy | `~/.claude/remote-settings.json`, written 2026-10-02: `strictKnownMarketplaces: []`; no `disableSideloadFlags`, `blockedMarketplaces` or `strictPluginOnlyCustomization` | MEASURED |
| This launch is on Bedrock | The jail's `~/.claude/settings.json` `env` holds `CLAUDE_CODE_USE_BEDROCK` | MEASURED |
| Your host declares no marketplace plugins | `/ctx/host-claude/settings.json`: `enabledPlugins: {}`, no `extraKnownMarketplaces` | MEASURED |
| The plugin verbs | `claude plugin --help` lists `configure`, `details`, `disable`, `enable`, `eval`, `init`, `install`, `list`, `marketplace`, `prune`, `tag`, `test`, `uninstall`, `update`, `validate` | MEASURED |
| The user guide has no plugin page | `rg -c -i plugin userguide`: two files, `settings-per-setup.md` and `guides/mcp-and-lsp.md`, both about LSP | MEASURED |
| A project skills-folder plugin loads once the folder is trusted | A plugin under a scratch git repository's `.claude/skills/projmod/`: `list --json` printed one `(suppressed)@skills-dir` row with a *"not trusted"* note, then, with `projects.<repo>.hasTrustDialogAccepted: true` in the scratch `.claude.json`, `projmod@skills-dir`, `"scope": "project"`, `"enabled": true` | MEASURED |
| A root plugin with no `skills/` reaches the host but no jail | Throwaway Go tests, deleted after the run: `jailSkillSources` over `SkillsSources()` gave zero sources and zero riding plugins for such a pack, with and without a `namespaced` `pack.json`, and one of each once `skills/` existed; `ComposeHostSkills` then `ComposeInto` on the `pack.json` case wrote `first-mod/` with `hooks/hooks.json` and `hooks/register.js` | MEASURED |
| `disableSideloadFlags` does not gate the skills folder | 2.1.288 strings: the skills-folder scan returns nothing on `strictPluginOnlyCustomization` or when the allowlist or blocklist excludes `skills-dir`; the mods folder's refusal list has both `sideload_disabled` and `local_dirs_blocked` | MEASURED |
| The claude.ai sync has run in this workspace | `~/.claude/plugins/synced/` holds one bucket, dated 2026-09-17 | MEASURED |

## Sources

- **Claude Code's documentation**, fetched 2026-10-03, the pages most used:
  - [Plugin loading reference](https://code.claude.com/docs/en/plugins/loading): origins, enabling, the plugins
    root, versions, auto-update and name conflicts. The backbone of [§1](#1-side-by-side).
  - [Manage plugins for your organization](https://code.claude.com/docs/en/plugins/org): the seed directory, the
    control matrix and the allowlist rules behind [G5](#g5-the-hosts-installed-plugins-never-reach-a-jail) and
    [G6](#g6-an-organization-policy-silently-blocks-the-whole-route).
  - [Mods overview](https://code.claude.com/docs/en/plugins/mods/overview),
    [Create a mod](https://code.claude.com/docs/en/plugins/mods/create) and
    [Manage mods for your organization](https://code.claude.com/docs/en/plugins/mods/admin): what a mod is, the
    mods folder, the version floor and the mod policy keys.
  - [Configure server-managed settings](https://code.claude.com/docs/en/server-managed-settings): which logins
    fetch the organization's policy.
  - [Environment variables](https://code.claude.com/docs/en/env-vars): `CLAUDE_CODE_PLUGIN_DIRS`,
    `CLAUDE_CODE_PLUGIN_CACHE_DIR` and `CLAUDE_CODE_PLUGIN_SEED_DIR`.
- **The plugin-authoring reference** shipped with 2.1.288, `reference.md` beside the types in the per-launch
  folder `/tmp/claude-0/bundled-skills/2.1.288/<build>/plugin-authoring/`. Cited as *reference:N*; lines 40-49
  name the folders Claude lays types into. Regenerate it on a later build rather than trusting the lines.
- [claude-code-extensions-footer.md](claude-code-extensions-footer.md): the API reading, the version floor and the
  rollout flag this round builds on.
- [pi-extensions.md](../reference/pi-extensions.md#17-the-pre-launch-refresh),
  [pi-extension-store-builds.md](../reference/pi-extension-store-builds.md),
  [pack-system.md, pi packages](../reference/pack-system.md#pi-packages) and
  [pi-pack-extensions.md](../design/pi-pack-extensions.md): what yolo built and ruled for pi, the baseline of
  [§1](#1-side-by-side).
- `agent-config-distribution.md` and
  `agent-config-packs.md`, both deleted 2026-10-16: the seed directory as first read against
  2.1.220, planned as a bridge and never built.

### MOD-D2 build evidence

Recorded 2026-12-26 against `3e3609dc9`. No Claude session was started and no model was called, so nothing here
shows Claude loading a plugin from the seed; that is
the open [MOD-D2 live check](#mod-d2-live-check).

**Nested-jail check.** A development bundle launched two jails from throwaway workspaces, each with its own scratch
home and only the `claude` pack configured. The jails were Podman on a Linux host, run as root inside another jail
(`podman info` reports rootless `false`), so rootless Podman was not exercised.

| Case | Observed in the jail | Label |
| :--- | :--- | :--- |
| Host home has `cache/`, `marketplaces/`, `known_marketplaces.json`, `data/` and `store/` | The first three are mounted `ro` under `/ctx/claude-plugin-seed`, and a write to each failed with *"Read-only file system"*. `data/` and `store/` are absent. `CLAUDE_CODE_PLUGIN_SEED_DIR=/ctx/claude-plugin-seed`. The launch named all three mounts and the variable | MEASURED |
| Host home has no `.claude/plugins` | No seed mount, no `/ctx/claude-plugin-seed`, the variable unset, and no seed line or warning at launch | MEASURED |

**Focused tests**, all passing:

| Covers | Tests |
| :--- | :--- |
| Schema and version skew | [mountmodifiers_test.go](../../internal/packdecl/mountmodifiers_test.go), [modifierprojection_test.go](../../internal/packload/modifierprojection_test.go), [releasedecode_test.go](../../packs/releasedecode_test.go) |
| Backend parity, one delivery decision, and argv, env and disclosure agreeing at launch | [packmountdelivery_test.go](../../internal/cli/run/packmountdelivery_test.go) |
| Exact `when_mount` gating | [whenmount_test.go](../../internal/packload/whenmount_test.go) |
| The shipped declarations, no `data/` or `store/`, and the no-op without host plugins | [packs/claudepluginseed_test.go](../../packs/claudepluginseed_test.go), and through the launch assembly [run/claudepluginseed_test.go](../../internal/cli/run/claudepluginseed_test.go) |

### MOD-D2 live check

This check is open: nobody has reported a result, and no rollback has been made. It asks whether Claude Code loads
a plugin from the read-only seed, which the [build evidence](#mod-d2-build-evidence) does not show. Only a person
runs it, because it needs a live Claude session and no automated run may start one
([AGENTS.md](../../AGENTS.md#testing--workflow), "No agent tests"). `claude plugin list`, `details` and
`marketplace list` never replace it: they read no seed ([Appendix A](#appendix-a-evidence)).

| Case | Result | Label |
| :--- | :--- | :--- |
| Seed: a host-enabled plugin loads from `/ctx/claude-plugin-seed` | UNMEASURED, no session reported | UNMEASURED |
| Fallback, host with no `~/.claude/plugins` at all: no seed mount, and the variable unset | Observed in a nested jail, second case of the [build evidence](#mod-d2-build-evidence) | MEASURED |
| Fallback, same host: normal per-workspace fetching still installs and loads a plugin | UNMEASURED, no session reported | UNMEASURED |

**Seed case.** What must hold first:

- the installed yolo contains `371707503`, and the jail was started after that install;
- the host is Linux and the jail has the same processor type;
- the host has `~/.claude/plugins/known_marketplaces.json`, the plugin's marketplace under
  `~/.claude/plugins/marketplaces/`, and its files under `~/.claude/plugins/cache/<marketplace>/<plugin>/`;
- the plugin is `true` under `enabledPlugins` in the jail's `~/.claude/settings.json`;
- the workspace is new, so its own `~/.claude/plugins/` holds no copy;
- no organization policy blocks the marketplace ([G6](#g6-an-organization-policy-silently-blocks-the-whole-route)).

Then, in the jail:

1. Record the platform, the variable and the mounts:

   ```bash
   uname -sm; echo "$CLAUDE_CODE_PLUGIN_SEED_DIR"; rg claude-plugin-seed /proc/self/mountinfo
   ```

2. Run Claude Code's [documented seed check](https://code.claude.com/docs/en/plugins/org#seed-containers-and-ci),
   which makes one model call and prints the plugins the session loaded:

   ```bash
   claude -p "Reply with ok" --output-format stream-json --verbose |
     jq -c 'select(.type == "system" and .subtype == "init") | .plugins'
   ```

It passes when the variable is `/ctx/claude-plugin-seed`, every seed mount is `ro`, and the plugin's `path` starts
with `/ctx/claude-plugin-seed/cache/`. A path under the workspace's own `~/.claude/plugins/` means that Claude
fetched a copy, so the seed was not what loaded it.

**Fallback case.** Use a host account that has no `~/.claude/plugins` directory. Never move or delete that directory
in an account that has one.

1. Start a jail in a new workspace. Confirm that `CLAUDE_CODE_PLUGIN_SEED_DIR` is unset and
   `/ctx/claude-plugin-seed` is absent, so no host `data/` or `store/` is visible there.
2. In an ordinary Claude session, run `/plugin install <plugin>@<marketplace>`.

It passes when the plugin is installed into the workspace's own `~/.claude/plugins/` and loads.

A host that lacks only the marker file, `known_marketplaces.json`, is a different case, and the nested-jail result
does not cover it. `when_mount` gates the variable, not the mounts, so the variable is unset while `cache/` and
`marketplaces/`, where the host has them, are still mounted read-only. A test,
`TestClaudeSeedNamesItsDirectoryOnlyWithTheMarkerFile`
([claudepluginseed_test.go](../../internal/cli/run/claudepluginseed_test.go)), pins this for `cache/`, so the person
does not need to repeat it.

**Recording a result.** In the case's own row, put the date, the host and jail platforms, the yolo and Claude Code
versions, the plugin id, the mount lines, the plugin's reported `path` and any error text, and change the label to
MEASURED. Then update the prose in this document and its plan that calls the check open. Never change the
[MOD-D2](#MOD-D2) Built cell, which records the automated build.

**Reading a failure.** It is a **confirmed loader failure** *(coined here)* only when everything listed for the seed
case held, the variable and mounts were right, and the plugin was still missing or loaded from another path. A
blocked marketplace, a plugin the host never cached or a platform mismatch is a failed setup: fix it and run again.
Record a confirmed loader failure in the seed row and file it as its own change. That change reverts only the four
seed declarations in [`packs/claude/pack.toml`](../../packs/claude/pack.toml), with the tests and guide text that
describe them. The generic `optional`, `same_platform` and `when_mount` gates stay unless a separate reviewed
decision removes them.
