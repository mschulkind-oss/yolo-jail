---
title: "Roadmap"
status: accepted
stage: CURRENT
tags: [roadmap, priorities]
summary: "The order in which yolo-jail's open work should be taken up, with the reason for each place; each linked document owns its own state and next step."
vantage:
  status-chip: true
---

# Roadmap

**Reconciled:** 2026-12-03.

This page owns the order in which open work is taken up, and why. Each linked document owns its state, next step and
gates; read it before starting, because a place on this list is not permission to build.

## Ordering basis

Open work falls into three groups, in this order, by what it waits on:

- **[Buildable now](#buildable-now-by-an-agent):** an agent can do it without an owner ruling, a Mac, a rootless
  host or an outside account.
- **[Waiting on an owner ruling](#waiting-on-an-owner-ruling):** a filed 💬 question holds it.
- **[Waiting on a Mac, CI, a rootless host or an outside account](#waiting-on-a-mac-ci-a-rootless-host-or-an-outside-account).**

Within each group: **verified live defects first**; **then work that unblocks other work**; **then smaller
independent steps** (builds, graduations, records, measurements). **A ruling that only closes a document ranks
last.** Many documents appear in more than one group: an agent half sits in the first group, and the half that
needs a ruling or a Mac sits in the others.

## Buildable now by an agent

1. [One home per workspace](../design/unified-workspace-home.md) — the owner's request (2026-11-23): switching setups keeps
   your sessions, through one unified home beside a small slice per setup. All five rulings are made
   ([OQ-UH1](../design/unified-workspace-home.md#OQ-UH1) to [OQ-UH5](../design/unified-workspace-home.md#OQ-UH5),
   2026-11-24). Slice 1, the container setups, is built ([its plan](../design/unified-workspace-home-plan.md), U1 to U8):
   Podman and Apple Container share the unified home, stranded homes merge at a launch, and two container setups are
   refused. Slice 2, the guest joins, is built and graduated ([`jail-home.md`](../reference/jail-home.md#the-guest-joins-the-unified-workspace-home), UG1 to UG6): `seatbelt-self` shares the home
   by relative links, one container plus one guest may run together and a second guest is refused; `seatbelt-yolo-account` stays
   private until the Mac witness W-UH4 passes. Unbuilt backlog: a `host_files` destination beneath a shared state child is
   refused on macos-user with a remedy the next launch undoes. The later slices and the Mac witnesses W-UH1, W-UH4 to W-UH10 follow the
   [design's slices](../design/unified-workspace-home.md#14-slices).

2. [Direct user-level scoped TOML pack imports](../design/toml-scoped-pack-imports-plan.md) —
   next by the owner's explicit priority: selected upstream skills must reach every project
   without wrapper packs or workspace-only installation. The [behavioral design](../design/toml-scoped-pack-imports.md)
   owns the contract. The three presentation defects are fixed (`81a938908`); complete safe
   full-suite fixture isolation and primary integration before retiring it; the
   [implemented reference](../reference/toml-scoped-pack-imports/README.md) describes the core
   mechanisms without claiming complete acceptance.

3. Shorten [the `internal/cli/run` package's serial run](BACKLOG.md#landing-gate-flakes-2026-11-12) — the 15 s
   container-gone poll is now 1 ms (`69c3de9b4`) and the stop-HOME deadline uses a fake clock (`b211a60ff`), while
   the classifier-deadline tests in the same entry still race a 1–2 s budget; newer backlog items track the
   worktree `just check-ci` hang (`284ed8843`) and the unkept-jail-after-stop flake (`488a96bf8`).

4. [The approval and broker foundation](../design/boundary-broker.md#11-the-build-in-the-maintainers-five-steps) —
   the maintainer set its order on 2026-10-23: brokered sources with read and write sets, actionable toasts, a host
   CLI to view and approve, a web UI out of tree on that CLI, then a talk about merging it. The agent steps now:
   - [The approval queue's history](../design/approval-experience/request-history-and-privacy.md): the opt-in
     `yolo approve --json --ended` (`848810707`) and queue `--web --ended` (`744f0845f`) that
     [BB-D113](../design/boundary-broker.md#BB-D113) ruled are built, and the fixture real-browser masking witness
     (`49f78cc78`) ran; real-host checks (T1, T2, L4) and a headed-browser tab switch remain before graduation.
   - [Pack brokers](../design/pack-brokers.md): [the HTTP plan](../design/pack-brokers-http-plan.md)'s Task 4
     publication path is built with no client listed, so publication stays off; audit a real HTTP client, then run
     its nested two-jail replay test.
   - [Access introspection](../design/access-introspection.md)'s Task 4 waits on the authorization its plan names.
   - [Scoped broker policy](../design/scoped-broker-policy.md) — use the [complete build hand-off](../design/scoped-broker-policy-plan.md).
     Candidate admission is done and units U1–U9 are built (generic CLI/HTTP fronts plus declaration-owned contexts
     and AWS routes in `c8a1f4d0c`); the plan's own `next:` is U10 (Git broker fetch policy), followed by U11
     (GitHub-dependent rows) and U12 (remaining declaration-owned scope rows, scoped-ask producer, and integration). The [source-owned matching](../design/scoped-broker-policy.md#38-scope-matching),
     [timed caps](../design/scoped-broker-policy.md#51-timed-caps), [baseline list resolution](../design/scoped-broker-policy.md#32-which-rule-governs),
     [legacy reads](../design/scoped-broker-policy.md#39-read-cells-zero-one-or-many) and [live apply](../design/scoped-broker-policy.md#8-authority-state-concurrency-withdrawal-failure)
     remain the design's authority. The hand-off preserves [V1–V7](../design/scoped-broker-policy.md#13-unverified-claims-this-design-relies-on)
     and their fixed fallbacks. Publication is not implementation or graduation; candidate code still needs
     fresh independent review and applicable final-tree gates.
   - [Managed MCP sign-in build hand-off](../design/managed-mcp-sign-in-plan.md) — ordinary managed-agent
     sign-in, capture and delivery need one coherent implementation, separate from operation-broker policy.
     The [behavioral design](../design/managed-mcp-sign-in.md) owns the contract. The serial candidate has
     landed, with [A1–A32 synthetic coverage](../design/managed-mcp-sign-in-coverage.md). Owed: an independent
     review of the landed code, and the native/rootless/Mac/provider witnesses. Scoped-pack integration is serial at its effective-declaration seam, including custom
     handle/source identity compatibility, never evidence that skill directories load as native bundles.

5. Smaller builds no ruling holds:
   - [One trace per launch](../design/startup-tracing.md), asked for on 2026-11-19 because launches with many
     patched forks have become slow, and ruled the same day: foundations U6a–U6b2, offline CLI U11, and caller
     slices U6b3 A/B/C (`449c16ab6`, `1c6d0dfc9`, `b71d0cb31`, plus symlinked-home fix `00a884893`) are built;
     next in [the plan](../design/startup-tracing-plan.md) are U6c (deliberate child carriers), U7b (confined
     jail-source registration/refresh), U8 (remaining host spans), U9 (macos-user), U10 (preparation acts) and
     U12 (references).
   - [Git sourced skills and AWS verification](git-skills-aws-verification.md#separate-measurements-and-nonblocking-review-notes):
     N7 sourced-skill payload-read measurement ran on Linux (`1e5b07c83`); Mac witnesses W-GSS1–3 remain.
   - [The color pass](cli-visual-polish.md): only the frozen run progress lines remain, waiting on
     [OQ-VP1](cli-visual-polish.md#OQ-VP1).
   - [Host `yolo check` warnings for old `pi` and leftover `mcp-adapter.json` (MC-D1)](../reference/mcp-configuration.md#MC-D1):
     [OQ-MC2](../reference/mcp-configuration.md#OQ-MC2) is settled as designer decision
     [MC-D1](../reference/mcp-configuration.md#MC-D1) (reversible by the owner): no hard version floor
     and no host-side deletion; `yolo check` at the host warns on leftover `retireIfMatchesRender`
     files (`~/.pi/agent/mcp-adapter.json`) with exact `rm`, and on installed programs below a
     pack-declared advisory minimum version (`pi < 0.99.0`) with the one update command.
   - [Open-source hygiene (`OS-D1`–`OS-D4`)](open-source-hygiene.md#settled-decisions-os-d1-to-os-d4):
     [OQ-OS1](open-source-hygiene.md#OQ-OS1)–[OQ-OS4](open-source-hygiene.md#OQ-OS4) are settled as
     designer decisions [OS-D1](open-source-hygiene.md#OS-D1)–[OS-D4](open-source-hygiene.md#OS-D4)
     (reversible by the owner): sweep `docs/research/` for private names/paths (`OS-D1`), remove
     `.research/` and `/scratchpad/` from `.gitignore` (`OS-D2`), record in `release-process.md` why
     `Justfile` omits `last-release` (`OS-D3`), and keep `internal/hostmigrate` until `v1.0.0` (`OS-D4`).
   - [Enable profile-served daemons on attach without ending sibling sessions (`AD-D7`)](../design/attach-daemon-activation.md#decision-ledger):
     [OQ-AD1](../design/attach-daemon-activation.md#OQ-AD1) is settled as designer decision
     [AD-D7](../design/attach-daemon-activation.md#AD-D7) (reversible by the owner) to refuse
     conflicting late wire-bridge plans in this first slice rather than adding independent listeners,
     unblocking the companion implementation plan and additive container daemon activation over the
     existing entry snapshots.
   - [Mac fork build `node_floor` parity (`FP-D26`)](../design/forked-programs-as-packs.md#FP-D26):
     built 2026-12-02 ([`forked-programs-as-packs.md`](../design/forked-programs-as-packs.md) is
     now `BUILT`; [FP-D26](../design/forked-programs-as-packs.md#FP-D26) remains reversible by the
     owner): when a fork's resolved `node_floor` exceeds the darwin floor's Node, the build script
     installs it via `mise` into a sibling `<capture root>/fork-<id>/mise` directory outside the
     capture before running the build line (no `mise` run when the darwin floor already satisfies
     `node_floor`; user `mise_tools` remain excluded under
     [FP-D19](../design/forked-programs-as-packs.md#FP-D19)). Still owed: Mac measurement of
     [FP-D26](../design/forked-programs-as-packs.md#FP-D26)'s sealed-profile `mise` install, and
     rerunning the Linux [host-notch measurement](../design/forked-programs-as-packs.md#host-notch-measurement)
     once the maintainer names the motivating fork (and a native-addon build).
   - [Slots and contributions (`SC-D4`–`SC-D7`)](../design/slots-and-contributions.md#decision-ledger):
     [OQ-D6](../design/slots-and-contributions.md#OQ-D6),
     [OQ-D9](../design/slots-and-contributions.md#OQ-D9),
     [OQ-D10](../design/slots-and-contributions.md#OQ-D10) and
     [OQ-D12](../design/slots-and-contributions.md#OQ-D12) are settled as designer decisions
     [SC-D4](../design/slots-and-contributions.md#SC-D4)–[SC-D7](../design/slots-and-contributions.md#SC-D7)
     (reversible by the owner; `SC-D6`'s unknown-agent skip arm follows the owner's 2026-10-31
     [FS-D6](../design/pack-files-for-agent-state.md#FS-D6) ruling): shipped packs migrate cleanly
     in Slice 4 under [`OQ-PK2`](../reference/pack-system.md#oq-pk2)'s `guardNoRestageOnAttach` while user packs keep a compatibility
     window with `yolo pack migrate` and no-double-delivery checks; `to` accepts a scalar or list
     with omission as broadcast; `to` resolution splits malformed/incompatible (fatal), unknown
     agent (skipped and disclosed), and missing slot on a known agent (reported); and an agent may
     expose many uniquely named slots while keeping the one-`files`-tree-per-pack-per-slot rule.
     Unblocks the companion implementation plan, slices 1–4, and
     [the pi extension-tree rework](../design/pi-pack-extensions.md).
   - [Workspace-selected shipped packs (`WP-D1`–`WP-D5`)](../design/workspace-packs.md#decision-ledger):
     **built** (unit-verified; nested-jail end-to-end integration verification pending) per
     designer decisions [WP-D1](../design/workspace-packs.md#WP-D1)–[WP-D5](../design/workspace-packs.md#WP-D5)
     (reversible by the owner): admit shipped packs by bare name whose contributions (and `needs`
     closure) stay inside the jail (default-refused verdicts on `packdecl.footprints` and
     `KnownHooks`, plus `host_keychain_env` and `host_daemon` refusals; admits `guardrails`,
     `muse-planner`, `chrome-devtools`, `omp`, and `opencode` today); show a labeled Workspace
     packs footprint block in the approval presentation; add a user-scope `workspace_packs`
     boolean/map veto in `host_floor`'s shape; skip unadmittable bare names loudly at launch while
     erroring in `yolo config check` / `yolo check`; and leave workspace packs out of
     `yolo host --` with a one-line notice naming `yolo pack add <name>`. [Workspace Git skill
     imports](../reference/workspace-git-skills/README.md) remain separate.
   - [VM-local side disks for per-side paths (`VL-D1`–`VL-D12`)](../design/vm-local-volumes.md#decision-ledger):
     [OQ-VL1](../design/vm-local-volumes.md#OQ-VL1)–[OQ-VL4](../design/vm-local-volumes.md#OQ-VL4)
     are settled as designer decisions [VL-D9](../design/vm-local-volumes.md#VL-D9)–[VL-D12](../design/vm-local-volumes.md#VL-D12)
     (reversible by the owner): labelled named volumes per workspace+setup (`<cname>.side.<hash>`)
     are the default on both Apple Container and Podman Machine on macOS with no new opt-in key;
     `~/.cache` stays host-managed rather than moving to a VM-local disk; database data folders opt
     in via `per_side_paths`; and each new side disk starts empty while naming any non-empty old
     `venv-shadows/<rel>` folder once for removal. Pre-build gate: run
     `.github/workflows/ac-volume-probe.yml` on `container` 1.5.0 to verify P3 (volume nested
     inside virtiofs `/workspace`), `lost+found`, and the per-VM volume ceiling, then complete
     [vm-local-volumes-plan.md](../design/vm-local-volumes-plan.md).
   - [Private-tap programs (`PT-D1`–`PT-D17`)](../design/private-tap-programs.md#decision-ledger):
     [OQ-PT1](../design/private-tap-programs.md#OQ-PT1)–[OQ-PT5](../design/private-tap-programs.md#OQ-PT5)
     are settled as designer decisions [PT-D13](../design/private-tap-programs.md#PT-D13)–[PT-D17](../design/private-tap-programs.md#PT-D17)
     (reversible by the owner): declare tap programs as pack `[[program]]` entries with
     `via = "brew"` and `formula = "org/tap/tool"` (user-scope only, refused by `WP-D1` at
     workspace scope); run brew's own copy at `yolo host` (with `brew install` in the host
     readiness act when absent); refresh evergreen via `brew update` at most once per update
     interval (honoring `agent_updates` holds, without `brew upgrade`); never run `brew tap`;
     and never supply or inject `HOMEBREW_GITHUB_API_TOKEN`. First build step is the Mac
     `brew fetch --os/--arch` measurement against public `mschulkind-oss/homebrew-tap` `swarf`
     and `polyclav`.
   - [Web search on every Bedrock profile (`BWS-D1`–`BWS-D3`)](../design/bedrock-web-search.md#decision-ledger):
     [DIR-BR4](../design/bedrock-web-search.md#DIR-BR4) (owner ruling) and
     [OQ-BR22](../design/bedrock-web-search.md#decision-ledger) (answered by rulings) stand beside
     designer decisions [OQ-BR21](../design/bedrock-web-search.md#decision-ledger) and
     [BWS-D1](../design/bedrock-web-search.md#BWS-D1)–[BWS-D3](../design/bedrock-web-search.md#BWS-D3)
     (settling [OQ-BR19](../design/bedrock-web-search.md#OQ-BR19),
     [OQ-BR20](../design/bedrock-web-search.md#OQ-BR20) and
     [OQ-BR23](../design/bedrock-web-search.md#OQ-BR23), reversible by the owner):
     `packs/bedrock/pack.toml` ships `agentcore-web-search` as a `[[mcp]]` entry gated on
     `platform = "aws-bedrock"`, running hidden stdio proxy `yolo internal
     mcp-agentcore-web-search` on `internal/sigv4`, keyed on `AGENTCORE_WEB_SEARCH_GATEWAY` via
     `requires_env` with no `config.env` `${VAR}` map and a new `env_vars` forwarding list for
     codex; yolo never creates AWS resources; and when delivered on a Bedrock render target, the
     preset supersedes other `provides = "web_search"` MCP servers with a notice (opt out via
     `mcp_servers.agentcore-web-search = "off"`). Ready for its companion implementation plan and
     build.
   - [Bedrock credential model allowlist (`MA-D1`–`MA-D15`)](../design/model-allowlist.md#14-decision-ledger):
     **BUILT** (`MA-D1`–`MA-D15`, including designer decisions
     [MA-D13](../design/model-allowlist.md#MA-D13)–[MA-D15](../design/model-allowlist.md#MA-D15)):
     STS session-policy composer, digest-keyed shared cache, user-scope
     `providers.<name>.models_only`, core `provider-model-allowlist` launch-input producer,
     `aws-auth` daemon `--launch-input` wiring, launch/briefing/`yolo check` reporting, and
     unit tests. Remaining: run the live Bedrock measurements
     ([§9](../design/model-allowlist.md#9-how-it-is-tested-and-what-done-looks-like)) against a
     real AWS account.
   - [Provider reachability and model display names (`OQ-PR1`–`OQ-PR5`, `OQ-MN1`–`OQ-MN4`, `PR-D1`–`PR-D2`)](../design/provider-reachability-and-model-names.md#9-decision-ledger):
     **BUILT 2026-12-02** — `refuseUnspeakableProvider` admits any built-in name in
     `built_in_providers.names` or `plans` without a composed `providers` entry (`PR-D1`),
     `profileReach` checks `BuiltInProviderFor` before returning on a table-absent provider and
     emits the endpoint-less credential notice (`OQ-PR4`), `built_in_providers.plans` refuses
     `null` / `"off"` (`OQ-PR3`) in favor of `built_in_providers.unserved` startup refusal
     (`PR-D2`), display `name` rides built-in providers' list/override channels on pi
     (`keep_catalog`) and opencode without `models_only` or routing (`OQ-MN2`), and
     `docs/reference/providers.md` states the normative rule once (`OQ-PR5`). Live picker
     verification remains unmeasured.
   - [Diagnostics past the boundary (`DB-D1`–`DB-D6`)](../design/diagnostics-past-the-boundary.md#decision-ledger):
     [OQ-DB1](../design/diagnostics-past-the-boundary.md#oq-db1)–[OQ-DB6](../design/diagnostics-past-the-boundary.md#oq-db6)
     are settled as designer decisions [DB-D1](../design/diagnostics-past-the-boundary.md#DB-D1)–[DB-D6](../design/diagnostics-past-the-boundary.md#DB-D6)
     (reversible by the owner): boolean `YOLO_JAIL_DIAG=1` dial translated from typed `--verbose`
     (removing `runtime.go`'s dead `VerboseEnv` conjunct and moving its two supervisor notices to
     always-on `e.note`), always-on 64 KiB boot snapshot on refusal/readiness failure, supervisor-owned
     `yolo-jaild.log` (8 MiB capped via `logcap`) for `waitTimeout` and per-daemon `openLog`
     failures, enumerated call-site give-up gate, and moving step 1's healthy-re-entry `"already
     established"` line to `e.note`. Steps 1–2 and byte retention are built; steps 3–5 are ready
     for a companion implementation plan and build.
   - [What just happened in this jail (`JH-D1`–`JH-D21`)](../design/jail-history.md#decision-ledger):
     **BUILT** (2026-12-02; Slices 1–6 implemented and unit-tested; live-jail multi-launch
     observation pending): unified `YOLO_LAUNCH_ID` (`L-<UTC>-<hash>`),
     `<workspace>/.yolo/events.jsonl` (archive `.1`) and its decider writers (`internal/jailhistory`),
     full `yolo history` (default launch window, `requests`, `config`, `launches`, `r-<id>`,
     host-run labels, host-store contradiction marking), `github-broker`/`git-broker` per-call
     log lines and `call.*` events (writes/refusals/approvals only), and the
     `explaining-what-happened` built-in skill plus briefing sentence and cross-links.
   - [Agent directory map (`AM-D1`–`AM-D30`)](../design/agent-directory-map.md#13-decision-ledger):
     [OQ-AM1](../design/agent-directory-map.md#OQ-AM1)–[OQ-AM10](../design/agent-directory-map.md#OQ-AM10)
     are settled as designer decisions [AM-D21](../design/agent-directory-map.md#AM-D21)–[AM-D30](../design/agent-directory-map.md#AM-D30)
     (reversible by the owner): three declared classes (`state`, `cache`, `yours`), marks
     (`credential`, `transient`, `executes`), derived statuses (`composed`, `laid`, `retired`),
     strict walk at every walked level with print-when-new, warnings only (never refusals), report-only
     wipe answer (no deleting verb), in-jail `yolo check` (never host-side over sidecars),
     `yolo prune` unchanged in the pi slice, traps absorbed from
     [pack-declared-file-diagnostics.md](../design/pack-declared-file-diagnostics.md) (now
     `SUPERSEDED`), pi rooted at `~/.pi` plus `~/.pi-shared-credentials`, and rollout order
     `opencode`, `claude`, `codex`, `copilot`, `agy`, `omp`. Next step: complete
     [agent-directory-map-plan.md](../design/agent-directory-map-plan.md) against the tree, then
     build the pi slice ([§6.4](../design/agent-directory-map.md#64-exactly-what-ships-in-the-pi-slice) items 1–4 and 6; item 5 is built as `AM-D19`).
   - [Claude Code's hooks modules: moving yolo's Claude footer into an extension (`CM-D1`–`CM-D3`)](../research/claude-code-extensions-footer.md#decision-ledger):
     Step 1 (default-location plugin disclosure `465de3b48`, hooks-module launch clause `043f8e08b`)
     and step 2 (dormant `packs/claude/skills/yolo/` plugin with `skills_tier = "namespaced"` in
     `packs/claude/pack.toml`, `{yolo.setup}` in `FOOTER_ARGS`, adapter tests, and offline `claude
     plugin validate --strict` + `claude plugin test` per `CM-D3`) are built;
     [OQ-CM1](../research/claude-code-extensions-footer.md#OQ-CM1)–[OQ-CM3](../research/claude-code-extensions-footer.md#OQ-CM3)
     are settled as designer decisions
     [CM-D1](../research/claude-code-extensions-footer.md#CM-D1)–[CM-D3](../research/claude-code-extensions-footer.md#CM-D3)
     (reversible by the owner). Next step: take step 3's human live look (checking status-entry
     placement, warning style, keyboard hints, model-id readability, and effort level after the
     first request) before step 4 drops the `statusLine` default and adds the `yolo host apply`
     deletion hint.
   - [Installing and managing Claude Code mods (`MOD-D1`–`MOD-D3`)](../research/claude-code-mods-management.md#5-decision-ledger):
     Steps 1–3 (G1 hooks-module disclosure `043f8e08b`, G2 user-guide page `976dfff32`, G10 jail
     root-plugin delivery `8d0e86bf5`) are built;
     [OQ-MOD1](../research/claude-code-mods-management.md#OQ-MOD1)–[OQ-MOD3](../research/claude-code-mods-management.md#OQ-MOD3)
     are settled as designer decisions
     [MOD-D1](../research/claude-code-mods-management.md#MOD-D1)–[MOD-D3](../research/claude-code-mods-management.md#MOD-D3)
     (reversible by the owner): a manifest-less pack whose root carries `.claude-plugin/plugin.json`
     delivers whole under pack-naming rules (manifested wrappers still follow `PN-D14`, and
     `yolo pack init --from-plugin` skips `.claude-plugin/types/` and its generated `tsconfig.json`);
     every matching-OS/arch claude jail mounts the host's `~/.claude/plugins/{cache,marketplaces,known_marketplaces.json}`
     read-only as `CLAUDE_CODE_PLUGIN_SEED_DIR` (never `data/` or `store/`); and any pack may enable
     a marketplace plugin via `config-overlay` on `claude/settings` with an unsuppressible launch
     disclosure line. Next step: build `MOD-D1` (G3 + G4), verify a relocated read-only seed in one
     live Claude session then build `MOD-D2` (G5), and build `MOD-D3` (overlay disclosure + guide
     update). G6 waits on building [agent-directory-map.md](../design/agent-directory-map.md#AM-D28).
   - [One login per machine — sharing credentials between the host and every jail (`ULS-D1`–`ULS-D3`)](../reference/agent-credentials.md#managed-host-credential-views-host_shared_credentials):
     [OQ-ULS1](../reference/agent-credentials.md#OQ-ULS1)–[OQ-ULS3](../reference/agent-credentials.md#OQ-ULS3)
     are settled as designer decisions
     [ULS-D1](../reference/agent-credentials.md#ULS-D1)–[ULS-D3](../reference/agent-credentials.md#ULS-D3)
     (reversible by the owner): `yolo host -- <agent>` reaches machine-shared agent-native logins
     through a managed host view under `paths.HostAgentStoreDir(<pack>)` (`0700`, never mounted by
     any jail, never mutating `$HOME`) with launch-boundary seed/harvest under a host-only `flock`
     for non-brokered packs (`pi` first via `session_home` binding) and live broker views for
     Claude, keeping machine-scope credential stores excluded from `yolo prune` / state resets;
     opt-in twice via pack-declared `host_view` plus user-scope boolean `host_shared_credentials`
     (default `false`, refused in workspace config); and cross-agent model-login translation
     (`pi`/`muse-code`) left out of scope. **Built 2026-12-02 and graduated 2026-12-03 into
     [`agent-credentials.md`](../reference/agent-credentials.md#managed-host-credential-views-host_shared_credentials)**
     (`host_shared_credentials`, `packdecl` `host_view`, `packs/pi/pack.toml`, `hostcredview.go`,
     `hostclaudeview.go`, `section_hostsharedcreds.go`, unit-tested; live `yolo host -- pi` and
     `yolo host -- claude` login/refresh turns remain unmeasured).
   - [Automatic store maintenance (`GC-D1`–`GC-D4`)](../design/automatic-store-gc.md#decision-ledger):
     Nothing built yet; the owner requires automatic store maintenance with no routine manual
     pruning ([GC-D1](../design/automatic-store-gc.md#GC-D1)), and
     [OQ-GC1](../design/automatic-store-gc.md#OQ-GC1)–[OQ-GC3](../design/automatic-store-gc.md#OQ-GC3)
     are settled as designer decisions
     [GC-D2](../design/automatic-store-gc.md#GC-D2)–[GC-D4](../design/automatic-store-gc.md#GC-D4)
     (reversible by the owner): hourly user-level host scheduling enabled by yolo with opt-out
     (`launchd` / `systemd` user timer, no privilege widening), initial 8 GiB / 6 GiB capture
     bounds with global 1,000 / 750 key limits and pressure-overridable age windows, and explicit
     durable pins for lasting historical exact-key availability after live obligations release.
     Next step: a planner completes [the companion seed](../design/automatic-store-gc-plan.md)
     against the current tree and resolves the reader/publication/retirement safety contracts
     before any build. [The independent advice](../research/automatic-store-gc-advisory-20261028.md)
     keeps the frozen evidence.
   - [Image paste in a jail (`PA-D1`–`PA-D16`)](../design/image-paste.md#11-decision-ledger):
     Steps 1 and 2 (`internal/clipimage` and host `yolo paste`) shipped 2026-11-06;
     [OQ-PA1](../design/image-paste.md#OQ-PA1)–[OQ-PA3](../design/image-paste.md#OQ-PA3) are
     settled 2026-12-02 as designer decisions
     [PA-D14](../design/image-paste.md#PA-D14)–[PA-D16](../design/image-paste.md#PA-D16)
     (reversible by the owner): close `seatbelt-yolo-account`'s pasteboard at once if M1 finds it
     open (`seatbelt-self` already denies `com.apple.pasteboard.1`), consume Ctrl+V in bash/vim
     when bracketed paste is on and an image is on the clipboard, and enable the paste arm by
     default with a user-scope-only `image_paste = false` toggle. Next step: build §10 steps 3
     and 4 (Linux paste arm in `internal/ttyproxy`, run-pipeline wiring, `image_paste` toggle,
     and housekeeping/prune sweep), then run M1–M4 before step 5 (darwin proxy port and
     `seatbelt-yolo-account` pasteboard deny per `PA-D14`).
   - [Environment-manager user stories (`US-D1`–`US-D10`, `Q9`)](../design/environment-manager-user-stories.md#decision-ledger):
     Most verbs (`apply`, `yolo host apply`, `apply --sealed`, `describe`, `check-deps`,
     `config promote`, named setups) and G1–G3 are built; `Q9` was settled by named setups
     (`SU-R1`/`MT-R3`), and [OQ-US1](../design/environment-manager-user-stories.md#OQ-US1),
     [OQ-US10](../design/environment-manager-user-stories.md#OQ-US10),
     [OQ-US11](../design/environment-manager-user-stories.md#OQ-US11), and
     [OQ-US2](../design/environment-manager-user-stories.md#OQ-US2)–[OQ-US8](../design/environment-manager-user-stories.md#OQ-US8)
     are settled 2026-12-02 as designer decisions
     [US-D1](../design/environment-manager-user-stories.md#US-D1)–[US-D10](../design/environment-manager-user-stories.md#US-D10)
     (reversible by the owner): keep capture's compose slot and `--sealed` as an explicit opt-in
     flag with an unsealed open-closure summary and `readsHost` disclosure; add
     `yolo check --setup <name>`, declared-vs-rendered surface reconciliation, briefing
     stamp/verification in yolo's launch/apply path, user-scope `forbid_host` + host-run audit
     log, `describe --exposure` + default `network` row, and setup-parameterized `yolo init`
     banner; keep `landlock-self`/`landlock-yolo-account` reserved and marked unbuilt (`MT-R2`);
     and ratify no top-level `diff` verb. **Built 2026-12-02** (`applySealed` `yolo-jail.local.toml`
     fix, unsealed `apply` open-closure summary, `readsHost` disclosure, `yolo check --setup`,
     `surfacereconcile.go`, `briefingstamp.go`, `forbid_host` + `host-runs.log`,
     `describe --exposure` + `network` row, setup-parameterized `yolo init` banner; unit-tested,
     live host/jail launches unmeasured).
   - [herdr image paste in a jail (`HIP-D1`)](../research/herdr-image-paste.md#4-decision-ledger):
     [OQ-HIP1](../research/herdr-image-paste.md#OQ-HIP1) is settled 2026-12-02 as designer
     decision [HIP-D1](../research/herdr-image-paste.md#HIP-D1) (reversible by the owner):
     Option B — the user adds the read-only `/tmp/herdr-clipboard-images-<uid>` mount via
     `yolo config add mounts … --user` (no yolo or herdr code change), keeping 24-hour
     cross-project paste visibility an explicit opt-in. Next step: run M1–M3 in a real herdr
     pane; once confirmed, add the mount recipe to
     [`userguide/guides/image-paste.md`](../../userguide/guides/image-paste.md).
   - [herdr integration (`OQ-HR1`, `HR-D1`–`HR-D13`)](../research/herdr-integration.md#7-decision-ledger):
     `BUILT`. Option 2 (`internal/cli/run/herdragent.go`, ruled in core by [OQ-HR1](../research/herdr-integration.md#7-decision-ledger)),
     `herdr_agent = "omp"` (`packs/omp/pack.toml`), the keeper (`jail-lifetime-last-session-wins.md`,
     `--sig-proxy=false`), Option 3 (host-built per-pane resume in `internal/cli/run/herdrresume.go`
     and `resume_args` on `claude`/`codex`/`pi` packs, [HR-D11](../research/herdr-integration.md#HR-D11)),
     and Option 4 (linked-worktree outside common `.git` read-write mount + checkout host-path bind
     guard in `internal/paths/worktreegit.go`, `internal/cli/run/worktreegit.go`, and Seatbelt
     `worktree-git-allow`, refusing credential-boundary paths with Option B's warning,
     [HR-D12](../research/herdr-integration.md#HR-D12)) are built; no herdr handle or orchestration
     door crosses into a jail ([HR-D13](../research/herdr-integration.md#HR-D13), `HR-D2` stands).
     Next step: run the remaining [§6](../research/herdr-integration.md#6-what-is-unmeasured)
     real-host, rootless podman, and Mac measurements.
   - [herdr per-agent integration (`HAI-D1`–`HAI-D12`)](../design/herdr-agent-integration.md#13-decision-ledger):
     **Slice 1 built 2026-12-02** (`packs/herdr/` with pi's vendored v0.9.5 extension, G3
     `when_pack` owner-gating, G4 adoption + pristine-older archive/replace + newer-marker
     preservation, HAI-D10 activation hint, `scripts/refresh-herdr-pack.sh` + digest tripwire,
     and `yolo check` install-over-ours probe; C4 jail resume also landed in `herdrresume.go`).
     [OQ-HR5](../design/herdr-agent-integration.md#OQ-HR5),
     [OQ-HR6](../design/herdr-agent-integration.md#OQ-HR6),
     [OQ-HR7](../design/herdr-agent-integration.md#OQ-HR7) and
     [OQ-HR9](../design/herdr-agent-integration.md#OQ-HR9) are settled 2026-12-02 as designer
     decisions [HAI-D9](../design/herdr-agent-integration.md#HAI-D9)–[HAI-D12](../design/herdr-agent-integration.md#HAI-D12)
     (reversible by the owner). Next step: build slice 2 (hook agents on the host + G1/G2/G5/G6)
     and slice 3 (omp and opencode).
   - [Approvals in herdr for a remote owner (`HA-D1`–`HA-D20`)](../design/herdr-approvals.md#decision-ledger):
     **BUILT** (2026-12-02) — slices 1, 2, and 3 are built alongside the hook-environment
     pane-identity strip (`brokerhook.paneIdentity`, `HA-D4`): `yolo herdr on-request` (with
     exit-3 fallback contract, control-byte safety, and TTL-bounded `yolo_req` pane markers),
     `yolo herdr check --ring`, launcher `yolo_jail`/`yolo_project` pane tokens
     (`internal/cli/run/herdragent.go`), `answers` in `yolo approve --json`, and
     `yolo approve --pick [--jail|--pane]` (`internal/cli/approvepick.go`). Only the human
     remote-herdr check in [§9](../design/herdr-approvals.md#9-testing-without-a-real-herdr)
     remains outside CI.
   - [Coming from SandVault or Agent Safehouse (`NB-D1`–`NB-D23`)](../design/sandvault-safehouse-compat.md#11-decision-ledger):
     Nothing built yet; [OQ-NB1](../design/sandvault-safehouse-compat.md#OQ-NB1),
     [OQ-NB2](../design/sandvault-safehouse-compat.md#OQ-NB2),
     [OQ-NB3](../design/sandvault-safehouse-compat.md#OQ-NB3) and
     [OQ-NB5](../design/sandvault-safehouse-compat.md#OQ-NB5) are settled 2026-12-02 as designer
     decisions [NB-D20](../design/sandvault-safehouse-compat.md#NB-D20)–[NB-D23](../design/sandvault-safehouse-compat.md#NB-D23)
     (reversible by the owner): `yolo try <tool>` plus a host-only packless-launch pointer,
     container setups for both SandVault trial and import (Seatbelt compatibility deferred), no
     host logins with trial-only `--env-pass` and imported `--env=FILE`, and `<workspace>/.yolo/`
     with a disclosed `rm -rf .yolo` undo. Next step: complete
     [`sandvault-safehouse-compat-plan.md`](../design/sandvault-safehouse-compat-plan.md) against
     the tree with the implementation-plan skill, then build the translator, `yolo import`, and
     `yolo try`.
   - [One configured home for jail tools — without moving the host's mise (`STR-D1`–`STR-D6`)](../design/shared-tool-store-relocation.md#7-decision-ledger):
     Nothing built yet;
     [OQ-STR1](../design/shared-tool-store-relocation.md#OQ-STR1)–[OQ-STR6](../design/shared-tool-store-relocation.md#OQ-STR6)
     are settled 2026-12-02 as designer decisions
     [STR-D1](../design/shared-tool-store-relocation.md#STR-D1)–[STR-D6](../design/shared-tool-store-relocation.md#STR-D6)
     (reversible by the owner): dedicated user-scope TOML scalar `mise_store` (refusing explicit
     `GlobalMise()` and resolved `HostMiseDir()` overlap), pre-existing target directory pinned on
     first host launch by `/proc/self/mountinfo` `(mount_point, fs_type)` plus `.yolo-mise-store`,
     single canonical symlink resolution via `filepath.EvalSymlinks`, initial support limited to
     ordinary Linux rootless Podman (`podman-self`) with nested `/mise` and sealed builds
     preserved, fail-closed live-container `/mise` cutover refusal on fresh launch (disclosure
     warning on attach), and external-store / inactive-default exclusion from
     `yolo prune --dedup-global`. Next step: implement `STR-D1`–`STR-D6` following
     [the completed implementation plan](shared-tool-store-relocation.md).
   - [One workspace across several disks, seen as one tree (`BS-D1`–`BS-D18`)](../design/storage-tiers.md#decision-ledger):
     Nothing built yet;
     [OQ-BS2](../design/storage-tiers.md#OQ-BS2)–[OQ-BS5](../design/storage-tiers.md#OQ-BS5)
     are settled 2026-12-02 as designer decisions
     [BS-D15](../design/storage-tiers.md#BS-D15)–[BS-D18](../design/storage-tiers.md#BS-D18)
     (reversible by the owner): user-scope default rules (`storage_tier_defaults` in
     `~/.config/yolo-jail/config.toml`) with per-workspace overrides (including `workspace`),
     disk-presence verification via `/proc/self/mountinfo` (`statx` mount ID →
     `(mount_point, fs_type)`) recorded at `yolo tiers init` in
     `~/.local/share/yolo-jail/tiers-state.json` plus `<root>/yolo-tiers/.yolo-tier` (aligning with
     `STR-D2`), first delivery on Linux `podman-self` (both rootless and rootful) plus `yolo host`
     (`seatbelt-self` and `seatbelt-yolo-account` second delivery; VM setups refused while any tier
     rule applies), and jail-only parts moving only the jail's per-side bind source with no host
     link. Next step: a planner completes
     [the companion plan sketch](../design/storage-tiers-plan.md) against the current tree and
     implements `BS-D1`–`BS-D18`.
   - [Ordinary jail caches must not be a writable free-for-all (`CI-D1`–`CI-D10`)](../design/cache-isolation.md#9-decision-ledger):
     Partially built (`CI-D7`'s bounded 256-entry walk, cursor resume, unit removal,
     credential/lock holds, and no-stamp-on-partial shipped for the legacy global cache);
     [OQ-CI1](../design/cache-isolation.md#OQ-CI1) and
     [OQ-CI2](../design/cache-isolation.md#OQ-CI2) are settled 2026-12-02 as designer decisions
     [CI-D9](../design/cache-isolation.md#CI-D9) (workspace-private persistent ordinary cache,
     scope id `w`) and [CI-D10](../design/cache-isolation.md#CI-D10) (keep the ruled offered
     30-day age-cleanup policy with no budget key, extended to all admitted private scopes),
     reversible by the owner. Next step: a planner completes
     [`cache-isolation-plan.md`](../design/cache-isolation-plan.md) against the current tree and
     implements slices S1–S5 (then S6 after Mac checks N1–N4 and A1–A5).
   - [Composed-file postures — the three questions left open (`CFP-D1`–`CFP-D3`)](../design/composed-file-permissions.md#decision-ledger):
     [CFP-1](../design/composed-file-permissions.md#CFP-1)–[CFP-3](../design/composed-file-permissions.md#CFP-3)
     are settled 2026-12-02 as designer decisions
     [CFP-D1](../design/composed-file-permissions.md#CFP-D1)–[CFP-D3](../design/composed-file-permissions.md#CFP-D3)
     (reversible by the owner): per-surface host-side composition for any Derived surface adopting
     `:ro` (never blanket; conditional on `E2`), the audited per-Derived-surface `:ro` degradation
     table documented in [`composed-file-permissions.md`](../reference/composed-file-permissions.md)
     (no second code registry), and jail capture overlay sidecars kept per-workspace under
     `<workspace>/.yolo/prism/`. Next step: fold the audited degradation table and settled
     consequences into [`../reference/composed-file-permissions.md`](../reference/composed-file-permissions.md)
     and retire the stub once the owner confirms `CFP-D1`–`CFP-D3`.
   - [How a yolo message reads (`MSG-D1`–`MSG-D5`)](../design/message-style.md#decision-ledger):
     Nothing built yet;
     [OQ-MS1](../design/message-style.md#OQ-MS1)–[OQ-MS5](../design/message-style.md#OQ-MS5)
     are settled 2026-12-02 as designer decisions
     [MSG-D1](../design/message-style.md#MSG-D1)–[MSG-D5](../design/message-style.md#MSG-D5)
     (reversible by the owner): `yolo` is the subject when yolo acts, fails or refuses (`S1`),
     every line is a sentence (`...` for progress lines, keeping `yolo`, program names and
     post-`yolo <verb>:` clauses lowercase, `S2`), commands to run go alone on an indented line
     with no backticks (`S4`), home paths use `~/…` except host paths printed inside a jail which
     stay in full (`S5`), and verb errors start `yolo <verb>:` while launch lines carry no prefix
     (`S6`). Next step: move rules `S1`–`S13` into
     [`plain-language-principle.md`](../reference/plain-language-principle.md), delete
     `message-style.md`, and apply the rules across
     [the message audit](../research/message-rewrites/README.md).
   - [Threat model: the macos-user host-side nix build step (`TM-D1`–`TM-D3`)](../design/macos-user-build-step-threat-model.md#7-decision-ledger):
     Runtime posture is in the tree; [Q1](../design/macos-user-build-step-threat-model.md#Q1) is
     closed by matched-bundle resolution ([TM-D1](../design/macos-user-build-step-threat-model.md#TM-D1)),
     and [Q2](../design/macos-user-build-step-threat-model.md#Q2) and
     [Q3](../design/macos-user-build-step-threat-model.md#Q3) are settled 2026-12-03 as designer
     decisions [TM-D2](../design/macos-user-build-step-threat-model.md#TM-D2) (keep
     `--accept-flake-config` on yolo's own verified flake) and
     [TM-D3](../design/macos-user-build-step-threat-model.md#TM-D3) (leave macOS nix build
     sandboxing to host `/etc/nix/nix.conf` rather than forcing `--option sandbox true` in yolo's
     argv, reversible by the owner). Next step: retire the Q3 measurement steps in
     [`.github/workflows/macos-user.yml`](../../.github/workflows/macos-user.yml) and
     [`integration/macosusersandboxstep_test.go`](../../integration/macosusersandboxstep_test.go),
     and fold the settled nix trust boundary into
     [`macos-user-nix-and-features.md`](../reference/macos-user-nix-and-features.md) on graduation.

## Independent design review

[A local startup-message gallery](../design/startup-message-gallery.md) — after the broker/MCP
foundation in priority, because making output reviewable must not delay the access contracts.
Review the capture/source-mapping design without queuing implementation; its eventual maintenance
rule is separate from the initial useful slice. Publication remains design-only.

## Waiting on an owner ruling

Each entry names the 💬 questions that hold it. Defects whose repair waits on a ruling come first.

0. Live host defect (2026-11-26): [resource groups' binding `io.max` cap on the agent child](../design/resource-groups.md#OQ-RG5)
   stalled Btrfs commits across the owner's host; the owner turned `resource_groups.default` off pending a ruling on
   what replaces the hard cap. Also new (2026-11-27): [host floor update cadence](../design/host-floor-update-cadence.md)
   ([OQ-HF1](../design/host-floor-update-cadence.md#OQ-HF1) and [OQ-HF2](../design/host-floor-update-cadence.md#OQ-HF2))
   carries the owner's "once per start, no hourly throttle" rule to `yolo host`.

1. Launch defects measured 2026-10-19: a `Ctrl-C` during provisioning is reported as an
   unwritable log ([OQ-PLW1](../design/provisioning-interrupt.md#OQ-PLW1)); a podman launch on a Mac cannot use a
   workspace reached through a symlink ([OQ-SWB1](../design/symlinked-workspace-binds.md#OQ-SWB1)), and its
   verification needs podman on a Mac.

2. Rulings that hold a defect's fix: [`--no-daemon` for in-jail `codex`](../research/codex-background-service.md#OQ-CDX3), since `codex agents` starts
   the daemon yolo turns off; and [whose OpenAI login host pi uses](../design/pi-host-openai-auth.md), since its first
   refresh replaces yours.

4. Calls filed 2026-11-12, each holding a build: [OQ-GW16](../design/github-write-scopes.md#OQ-GW16), on REST deletes,
   holds [the GitHub work-kinds plan](../design/github-write-scopes-plan.md)'s Task 2 (Task 1 is built);
   and [OQ-KH1](../design/claude-keychain-at-host.md#OQ-KH1)
   with [OQ-KH2](../design/claude-keychain-at-host.md#OQ-KH2) hold [Claude's sign-ins in the macOS Keychain at
   `yolo host`](../design/claude-keychain-at-host.md), so a Mac's `yolo host` has no one MCP sign-in until they are
   ruled; its Mac checks size the second.

5. Calls that had no filed home until 2026-11-12: [the color pass's frozen `yolo run`
   progress golden](cli-visual-polish.md#OQ-VP1); [the drafted rewordings of the macOS direction](../research/macos-backend-performance.md#OQ-MB2); and
   [whether a successful `yolo host apply --assert` names a next command](../reference/report-tiers.md#OQ-RO10).

7. [Computed briefings](../design/computed-briefings-plan.md), [OQ-CBP1](../design/computed-briefings-plan.md#OQ-CBP1)
   and [OQ-CBP2](../design/computed-briefings-plan.md#OQ-CBP2) — the maintainer, 2026-10-24: a pack's briefing should
   tell each workspace's agent exactly how to finish a change according to the grants that workspace was approved.

8. Rulings holding other builds:
   [live config apply's next-session moves](../design/live-config-apply.md#OQ-LA7-question); and [the boundary broker's write kinds for every
   workspace](../design/boundary-broker.md#OQ-BB23).

13. [Notch convergence](notch-convergence.md)'s `rmw` rule on [a table not declared in full](../reference/config-ownership.md#OQ-CO15),
    with [OQ-CO16](../reference/config-ownership.md#OQ-CO16).

20. Ask-driven designs: [whether yolo may hold an editor preference](../design/baked-editor-preference.md),
    asked for by the maintainer, whose first ruling decides an image change every jail pays.
    [Coming from SandVault or Agent Safehouse](../design/sandvault-safehouse-compat.md),
    [image paste](../design/image-paste.md), and
    [herdr's image paste in a jail](../research/herdr-image-paste.md) are all now `DECIDED`.

23. Calls left at one decision each, each with its facts and a leaning:
    [whether messages name the guide's URL](../design/docs-website.md#OQ-DW3),
    [array-append pinning](BACKLOG.md#E5),
    [the pack system's other calls](../reference/pack-system.md), [relocating `.yolo` by a link](../reference/jail-home.md#OQ-JH1), [where the workspace layer's links are
    ignored](../reference/agent-briefings.md),
    [the suite's remaining lever](test-suite-speed.md#OQ-TS4), [whether integration sharding gets a local recipe](test-suite-speed.md#OQ-TS5),
    [the AWS doorway's fetched host half](../design/host-notch-services.md#OQ-HS5),
    [the dry run's exit](../reference/report-tiers.md), which the code sets to 1 where the ruling says 0, and
    [the declaration-parity call](../design/declaration-parity.md#OQ-DP10).

24. [The macos-user workspace root](../design/configurable-workspace-root.md), [its whitelist](../design/configurable-workspace-root.md#OQ-CW2)
    first — on hold in its own doc until the
    second-account mode's plan reaches it, since the default mode allows a workspace anywhere.

25. Rulings nothing shipped waits on. Gating one later step: [the host-file permission asymmetry](BACKLOG.md#E2) with
    [its host-side twin](pack-host-management-plan.md), [the skills fan-out](BACKLOG.md#OQ-S4),
    [sharing a claimed generic name](../design/credential-sources-separation.md#OQ-ES6),
    [the pack-file conventions](../design/pack-conventions.md), [loophole env and guest fields](../design/loophole-packaging.md),
    [workspace MCP files](../design/workspace-mcp-sources.md#OQ-WM1), [host apply's posture](../design/host-render-target.md),
    [warning on a folder another pack keeps state in](../design/pack-files-for-agent-state.md#OQ-FS2),
    [whether a Mac bootstrap stops at a failed home layout](../design/pack-files-for-agent-state.md#OQ-FS4),
    [replacing a pack-files directory yolo made](../design/pack-files-for-agent-state.md#OQ-FS3) with
    [macos-user's stale home-root file](../reference/macos-user-home-tiers.md), and [removing a layout link whose workspace is
    gone](../design/pack-files-for-agent-state.md#OQ-FS5). Only closing a document:
    [an unmatched-reference hatch](../design/reference-mismatch-diagnostics.md#OQ-RM4),
    [pack telemetry](../reference/pack-system.md#oq-acp4), [AWS's key pair](../design/credential-sources-separation.md#OQ-ES8),
    [stateful-surface comments](BACKLOG.md#OQ-E4), and [the upstream mise issue](../design/jail-state-separation-design.md).

## Waiting on a Mac, CI, a rootless host or an outside account

Native Git payload/registration delivery and separate AWS compatibility limits remain
[follow-up verification](git-skills-aws-verification.md), ahead of optional ergonomics
because backend path/copy behavior cannot be inferred from nested Podman. The Mac
agent runs its witnesses on main; no branch or real account probe is implied.

1. One session at a Mac, with `sudo`'s password and the runner stopped, completes [the benchmark](../research/macos-backend-performance.md#8-results)
   — [auto-capture](../design/program-delivery.md#decision-ledger), Podman Machine on applehv and
   [NFS from macOS's `nfsd`](../research/macos-vm-runtime-comparison.md#6-is-there-an-open-stack-with-faster-shared-folders)
   — first, as [the comparison's refresh](../reference/macos-no-vm-direction.md#when-to-refresh-this) waits on it. It
   also runs `yolo host -- claude` and `yolo host -- agy` for [the host floor's installer agents](../reference/host-agent-environment.md#HP-D2),
   and a macos-user launch with a dotted `packages` entry, the
   [unmeasured half of the attribute-path resolver](../reference/image-staging-vs-baking.md#what-a-packages-entry-names).

2. The owner's Mac and the Mac runner, for work whose code is in: [named setups](../design/named-setups-plan.md)' W-SU4
   step and the Mac witnesses of slices 11d to 11f, after which the Mac default moves to `seatbelt-self` when the owner calls the Seatbelt path ready;
   [the account mode](../design/macos-user-model.md)'s remaining slices and witnesses (its shared `/tmp`, [W-TMP1](../design/macos-user-model-plan.md#W-TMP1), passed 2026-11-24); [the Seatbelt profile's disclosure on a
   real launch](../research/agent-safehouse.md); [the keychain witness
   W-KC5](../design/keychain-from-a-jail.md); [the native TLS witnesses](../design/macos-native-tls.md);
   [the provisioner's Mac confirmations](../design/provisioner-sets.md), before its nix closure is built;
   [a pack's own tool built from its tree](../design/pack-buildable-programs.md), which fails under run-as-you mode;
   [JD-10's guest pack-tree cases](../reference/macos-user-provisioning.md#JD-10) a native run has not yet shown;
   [MCP sign-in sharing](../design/mcp-auth-sharing-plan.md)'s Mac witnesses (the owner checked Linux `yolo host`
   on 2026-11-13);
   [secret env scoping](../reference/providers.md#the-two-env-sets-public-and-private)'s macos-user rows;
   [the Bedrock key provider](../design/bedrock-key-provider.md)'s W-BK2 rerun with a static pair;
   [every launch checks the latest / local pack clones](../reference/local-pack-clones.md#unverified-on-macos)'s Mac witnesses
   (all code slices 1–7 and Nov 27–Dec 1 follow-ups are built);
   [launcher updates once per jail start](../design/launcher-update-per-jail-start.md)'s Slice 7 Mac witnesses
   (all code slices 0–6 are built); and
   [the patched fork's remaining verification](../reference/patched-forks.md#14-unbuilt-and-unmeasured), with the
   maintainer's test of the migration kit.

3. [Image build reuse](../reference/image-staging-vs-baking.md)'s native Apple Container warm-launch validation (its
   dispatch passed on 2026-11-13); then [Podman Machines pinned to applehv](../research/macos-vm-runtime-comparison.md#32-on-a-shared-mac-folder),
   as Podman's installer gives libkrun, the slowest shared folder measured; then
   [OrbStack as a Podman host](../research/orbstack-as-a-podman-host-plan.md)'s native proof, when the maintainer
   dispatches `orbstack.yml`; and the maintainer pushes and dispatches [the Apple Container volume
   probe](../research/apple-container-file-cost.md#5-a-planned-probe-on-the-mac-runner).
   [The two-jail check](../research/macos-backend-performance.md#7-found-on-the-way-two-apple-container-jails-may-mount-one-ext4-disk)
   holds; the next `apple-container.yml` dispatch re-asks [the keeper's remaining Apple Container
   runs](../design/jail-lifetime-last-session-wins.md#7-what-i-would-build-in-order), someone at the runner Mac
   upgrades `container` to 1.5.0 (its kernel prompt is interactive) before the VM-local probe, and a native
   post-prune launch clears [Apple Container image pruning](../reference/image-retention.md#apple-container-image-pruning)'s
   owed reload witness (dropping a stale `image-delivery/<id>.delivered.json` record).

4. The next `macos-user.yml` run confirms in CI what [a developer Mac ran](../design/macos-user-suite-on-a-developer-mac.md):
   the macos-user suite, [the bounded privilege lifecycle](../design/macos-user-privilege-lifecycle.md)'s narrow-sudo
   step, the macos-user keeper and [the capture fixtures](../reference/install-capture.md); it reads [the manual checks' item 4
   twin](runbooks/macos-user-manual-checks.md) for the first time; and it runs
   [I/O priority](../design/io-priority.md)'s hardware check for the first time. The ownership-enabled volume still
   needs a Mac with root.

5. A human with a subscription login finishes [the credential-view runbook](runbooks/claude-credential-view-measures.md)
   for [Claude's login without interception](../design/claude-login-without-interception.md): its Mac half ran on
   2026-10-24 and 2026-10-25, and the Linux parts and the rootless day remain. That releases
   [`yolo host -- claude` joining the shared login](../reference/claude-oauth-interposition.md), notch convergence's
   last held item, and records one browser login and one shared expiry for
   [the OpenAI service](../reference/agent-credentials.md#openai-measured).

6. A real rootless Linux host, which a nested jail is not, clears [a real reboot](../reference/podman-readiness.md),
   [a low-space collection with a jail up](../reference/image-retention.md#owed-host-steps),
   [the keeper's scope move and logout](../design/jail-lifetime-last-session-wins.md#8-what-done-looks-like),
   [per-jail host daemons'](../design/host-daemon-ownership.md) first launch, [live config apply's](../design/live-config-apply.md)
   rootless evidence, with [M6](../design/live-config-apply.md#LA-M6) and a live forward's traffic, [resource
   groups](../design/resource-groups-plan.md)' native delegation, child creation, placement and lifetime (the writer and the launcher placement are built under RG-R5 and unverified; the witness list is in the plan; the prototype's
   review is done; its creation step needs the owner's authorization), [launch preparation](../design/launch-update-preparation-plan.md#runtime-2026-11-13)'s
   rootless acceptance (Darwin's is the Mac's), [pack brokers](../design/pack-brokers-http-plan.md)' rootless per-cell
   proof once a client is listed, the patched fork's rootless check, [the in-jail nix root watcher](../reference/in-jail-nix-roots.md)'s
   host-side observation and [the approval queue's real-host checks](../design/approval-experience/browser-trust-boundary.md).
   A real Linux GPU host verifies [the graphics-driver tree](../reference/gpu-graphics.md#unverified-on-a-real-gpu-host) and tests Mesa 26.2.5 with it present.

7. One live agent session per check, which no test may start: [the footer](../reference/agent-footer.md#what-has-and-has-not-been-observed),
   [Claude's LSP plugin](../reference/mcp-configuration.md#lsp-claudes-route-is-a-generated-plugin),
   [the via route](../design/wire-bridge-gateway.md#41-how-it-is-built),
   [menus under a model list](../design/model-lists-and-pickers.md#13-build-order-and-what-done-looks-like),
   [a switch in a provider set](../design/active-provider-sets.md#9-what-done-looks-like),
   [Copilot's config migration](../design/agent-directory-map.md#74-copilot), [a Kilo session](../design/gateway-provider-packs.md),
   [the restart prompt](../reference/attach-skew.md), [whether the plain agy slot delivers the agent](../design/pack-files-for-agent-state.md#OQ-FS1),
   [pi loading a pack's folder](../reference/pack-system.md#pi-packages), [host Chrome from `yolo host -- claude` and under
   macos-user](../reference/mcp-configuration.md#the-chrome-devtools-pack), [codex, opencode and pi on
   Bedrock](../design/bedrock-plumbing.md#8-behaviour-this-design-fixes) under SSO, the Claude and Copilot unlocks of
   per-session profiles, [Pi launch selection](../design/model-lists-and-pickers.md#1411-pis-provider-flag-travels-only-with-an-explicit-model-built-2026-10-07)
   and [simultaneous native authentication](../reference/simultaneous-auth-and-pack-isolation.md); launch arguments and
   source inspection do not establish authentication isolation.

8. A human with the cloud account clears [an SSO lapse mid-turn](../reference/agent-credentials.md#sso-chain-order),
   [settings-only Bedrock mode](../reference/providers.md#two-channels-split-by-payload-type),
   [an AgentCore gateway](../design/bedrock-web-search.md) and
   [a Claude usage-limit response](../design/wire-bridge-gateway.md#5-part-4--the-subscription-arm-and-opt-in-failover-ruled),
   which the failover build waits on.

9. The maintainer's own commits and launches clear [the `matt` pack's `briefing/`](../reference/pack-system.md#briefing),
   [its posture list at the host](../reference/pack-system.md#posture-lists-owed),
   [a dropped pack's host output](../reference/pack-system.md#retiring-a-dropped-packs-host-output),
   [the fzf pack](../examples/claude-fzf-pack/README.md#adopting-it), his pack's move to pi's package folder,
   [the listen-port fix where reported](../reference/wire-bridge.md#what-can-hold-the-listen-port-before-the-bridge-does)
   and [the runner Mac's published-ports change](runbooks/mac-actions-runner.md).

10. A live `llama-server` and one manual turn per agent clear [the `llamacpp` provider](../../packs/llamacpp/README.md),
    whose spellings have never met a server; copilot is the one to try first.

11. The mise use record's first 30-day window gives [the disk footprint's re-measure](../reference/disk-footprint.md#owed-measurements)
    its first offer to check, on the host.

12. Nix dropping Intel Macs, when nixpkgs 26.05's security fixes stop on 2026-12-31, brings back [what replaces the
    Intel macOS runner](../research/macos-support-matrix.md#OQ-MX1), deferred until then.

13. The maintainer files [VZ's memory request](../research/macos-vm-runtime-comparison.md#43-draft-feedback-assistant-request),
    the upstream reports drafted with the VM-local design on [VZ's virtio-fs cache policy](../research/apple-container-file-cost.md#21-per-file-cost-not-bandwidth)
    and [VZ keeping freed guest memory](../research/macos-vm-runtime-comparison.md#42-adding-a-balloon-to-apple-container-ourselves),
    and the upstream `pi-subagents` issue for a multi-owner required-child-extension registry
    ([PAS-D9](../reference/simultaneous-auth-and-pack-isolation.md#PAS-D9)).

15. The owner's Mac clears [repository instruction files' macOS cells](../reference/workspace-instruction-files.md#unverified-on-macos):
    the `repo_instructions` mode rendering at macos-user and Apple Container, `yolo host -- claude` reading `--settings` on a Mac,
    and a real agent session honoring a setting inside a jail.

14. The owner's Mac clears [tool skills' macOS witnesses](../reference/mise-tool-skills.md#unverified-on-macos): macos-user's
    confined provisioning stage writing the snapshot in both modes, and Apple Container delivering it on the next launch.

## Boundaries

- **Not committed to:** the unverified candidate ideas filed in [`BACKLOG.md`](BACKLOG.md#ideas-from-deleted-docs).
  **Iced**, with what would thaw each: [`yolo cache relocate`](cache-relocation.md) (someone wanting it),
  [in-jail nix on the container Macs](setup-support-gaps.md#2-ranked-gap-backlog) (a user for whom `packages:`, mise
  and macos-user all fall short), [an in-jail agent's request for a live config apply](../design/live-config-apply.md#LA-S5)
  (the boundary broker's request store and doorbell being ready) and
  [a central host watcher](../research/central-yolo-watcher.md#7-what-would-have-to-be-true-before-building-one) (a
  duty that must hold a listener across launches).
- **Ids Vantage cannot index**, reached here by name:
  [9.2 and 9.6](../design/host-render-target.md#9.2),
  [SS-6](../design/jail-state-separation-design.md#ss-6),
  [E1, E2, E5 and CO](BACKLOG.md#E1), [the host-files mode](pack-host-management-plan.md#open-questions), and two
  outside this queue: [OQ-SH1](../research/macos-support-matrix.md#OQ-SH1), which blocks nothing, and
  [JD-4](../reference/macos-user-provisioning.md#JD-4), a maintainer follow-up.
- **With no id at all:** [Go comments citing sections by number](README.md#the-dangling-n-citations-in-go-comments),
  [check 2's two marker conventions](README.md#check-2-has-two-known-errors-and-a-convention-question-under-each),
  [the storage lifecycle's `min-free` values](../reference/image-retention.md#owed-host-steps), the unruled half of
  [OQ-ST2](../reference/pack-system.md#oq-st2) on user-reserved skill children, and whether a bare `-p` whose packs
  install no CLI should say it selects nothing.
