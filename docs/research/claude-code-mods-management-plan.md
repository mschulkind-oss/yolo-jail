---
title: "Installing and managing Claude Code mods: implementation plan"
date: 2026-12-21
status: accepted
stage: DECIDED
planning-actions: none
next: "Task m5, write the human live loader check into the design as an open, UNMEASURED check; Tasks m1–m4 are done and MOD-D2 is recorded as built"
depends-on:
  - claude-code-mods-management.md
tags: [plan, research, claude, mods, plugins, packs, mounts, seed-directory]
summary: "Tree-grounded hand-off for MOD-D2: add generic optional and same-platform pack mounts, mount-gated pack env, declare the read-only Claude plugin seed, record the automated build, and track the live loader check separately without making yolo install vendor cache content."
---

# Installing and managing Claude Code mods: implementation plan

**Design:** [claude-code-mods-management.md](claude-code-mods-management.md), especially
[MOD-D2](claude-code-mods-management.md#MOD-D2). The design owns behavior; this plan is the
first thing to be wrong about the tree. Do not reopen MOD-D2, and do not implement G6 here: the
organization-policy notice belongs to the `claude` directory-map rollout
([AM-D28](../reference/agent-directory-map.md#AM-D28),
[AM-D30](../reference/agent-directory-map.md#AM-D30)).

**Status:** 2026-12-26. Tasks m1–m4 are done and MOD-D2 is built (`488e93598`, `779b8cfc3`, `371707503`;
[build evidence](claude-code-mods-management.md#mod-d2-build-evidence)). Task m5 is open: it
writes the human live loader check into the design, with its steps and how to read the result. It does not run
the check or wait for it. The check has no result yet, and no rollback has been made.

G5/MOD-D2 was the last automatable build in the design; its other build steps came first.
It is a generic pack-manifest feature plus four declarations in the `claude` pack, not a Claude
specific installer or shared read-write cache.

## Map

| Area | Paths | Change |
| :--- | :--- | :--- |
| Manifest contract | `internal/packdecl/contributes.go`, `internal/packdecl/packdecl.go`, focused `internal/packdecl/*_test.go` | Add `optional` and `same_platform` to `mount`, add `when_mount` to `env`, retain all three through tolerant/current projections, and refuse placements or paths no consumer honors. |
| Pack runtime views | `internal/packload/packload.go`, `internal/packload/footprint.go`, `internal/packload/credentialscope.go`, focused tests | Carry mount modifiers into the honored-mount view and carry the `when_mount` fact into env folding and launch-local disclosure without changing the static footprint contract. |
| Conditional delivery | `internal/cli/run/ctxmounts.go`, `macosctxtree.go`, `packhostgrants.go`, `run.go`, `packloopholes.go`, `profilechannel.go`, existing call-site tests | Select delivered pack mounts once per launch, silently omit ineligible ones, withhold gated env unless its exact `into` was delivered, and disclose only crossings that happened. |
| Pack and guide | `packs/claude/pack.toml`, `userguide/guides/claude-plugins-and-mods.md`, `packs/releasedecode_test.go` | Mount the host Claude plugin cache, marketplaces and known-marketplaces record read-only as a seed; export the seed variable only with the known-marketplaces mount; update the user's route and fallback description. |
| Acceptance | focused Go packages, a development bundle from a throwaway workspace, this plan, and the design record | Verify schema/skew, backend parity, read-only mounts, env gating, and disclosure truth; record the build after those automated checks, then track the human live relocated-seed check separately. |

## Reuse and constraints

- **One mount decider.** `packCtxMounts` in `internal/cli/run/ctxmounts.go` is already the
  container argv/briefing decider and the input to `macosCtxLinks`. Keep the filesystem probe and
  diagnostics there, but factor the eligibility rule into a pure helper. Do not create a second
  Claude-specific mount planner.
- **Do not collapse the macOS siting owner.** A `same_platform` mount skipped by `packCtxMounts`
  must disappear before `macosCtxLinks` sends it to `macosuser.SiteContextLinks`. Keep siting and
  safety refusals owned by `macosCtxLinks`; `same_platform` only removes this grant from its input.
- **The runtime platform is a gate, not the host filesystem's spelling.** Compare
  `hostcas.HostPlatform()` with the relevant jail platform for container backends. `macos-user`
  is deliberately skipped by `same_platform` even though that sandbox is native; MOD-D2's seed
  behavior is unmeasured there and must not enter the `DP-D15` refusal path.
- **`when_mount` matches `into`, not a host path or absolute destination.** Validate the relative
  value with `appendPathProblems`, compare exact normalized declaration values, and require the
  actual delivered pack-mount set—not merely declared mounts or existing host files—to contain
  that `into`.
- **Static and launch-local views are different.** `yolo pack footprint` must continue to show
  every declared mount/env, including `optional`, `same_platform`, and `when_mount`. The launch
  banner must filter conditional claims through what crossed for that launch and never print a
  skipped crossing. Reuse `disclosedClaimsWhere`; do not replace the footprint with a runtime
  snapshot.
- **Env composition has two notch calls.** `packload.ScopeCredentials` is shared by jail and host
  composition. Add launch-local delivered-mount facts to its input/fold, but always withhold
  `when_mount` env at unconfined `yolo host` (`AtHost`), including when the same contribution also
  has `jail_only = true` or a profile/platform gate. Ordinary `EnvFold` callers with no delivery
  fact must withhold gated entries rather than guessing that they crossed.
- **Read-only means read-only.** Deliver directory mounts as `:ro`; retain the existing
  `ROFileMountArg` path for `known_marketplaces.json`. Never mount `data/` or `store/`, never copy
  the host seed, and never invoke `claude plugin install` or another vendor installer.
- **Caller-driven tests.** A test must fail if the production caller stops using the new gate.
  Favor table-driven tests of `packCtxMounts` and launch/channel/disclosure call sites over helper-only
  tests. Use `t.TempDir()`/`testtmp` and no sleeps. A nested container proves argv, binds and env, not
  the interactive Claude behavior.

## Tasks

### Task m1: Add skew-safe mount and env modifiers to the pack contract

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 120s ./internal/packdecl ./internal/packload ./packs -run 'Mount|Env|ReleaseDecode|Tolerant'`
- **Criteria:**
  - **c1:** `packdecl.Contribution` accepts `optional` and `same_platform` on `KindMount` and `when_mount` on `KindEnv`; `when_mount` is a clean optional relative path, `optional`/`same_platform` are refused on every kind except `mount`, and `when_mount` is refused on private `bin` env and every other kind with actionable field errors.
  - **c2:** The mount projection (`HostFile` or a purpose-built replacement) preserves `from`/`into` plus both modifiers through `HostMountContributions` and `Pack.HonoredMounts`; the env view preserves `when_mount` (and existing `jail_only`/gate facts) through every accessor used by folding or static disclosure.
  - **c3:** Static `FootprintOf` claims still include every declared conditional mount and env var and visibly annotate `optional`, `same_platform`, and/or `when_mount`; collision and `yolo pack footprint` behavior does not treat skipped-in-this-launch entries as undeclared.
  - **c4:** Strict decode rejects invalid combinations, while `DecodeTolerant`/the release reader treat unknown new fields as skew and keep the contribution itself readable where that is the release contract; `packs/releasedecode_test.go` is green without weakening old-reader coverage.
  - **c5:** Red-first table tests pin field placement, relative-path validation, projection retention, footprint annotations, and mixed old/new tolerant decode.
- **Fence:** Schema/accessor/footprint work only. Do not apply the modifiers in launch delivery or add `packs/claude` declarations yet.

### Task m2: Gate mount delivery, env export, and launch disclosure on the delivered set

- **After:** m1
- **Seat:** build
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 180s ./internal/packload ./internal/cli/run`
- **Criteria:**
  - **c1:** A pure eligibility helper decides `deliver` versus `skip-silent` versus `skip-warning` for pack mounts. Missing `optional` sources skip silently; required missing sources retain the warning; `same_platform` silently skips cross-platform container hosts, `macos-user`, and any backend that cannot provide the required read-only form; existing Apple Container and Podman behavior remains unchanged for declarations without the new modifiers.
  - **c2:** `packCtxMounts` invokes the helper after its filesystem probe, and every caller (`hostMountArgs`, `briefedCtxMounts`, and `macosCtxLinks`) consumes that one delivered list. A skipped `same_platform` grant never reaches `macosuser.SiteContextLinks`, never appears in briefing data, and never becomes container argv.
  - **c3:** `packload.ScopeCredentials`/the env fold receives the exact delivered `into` set. A `when_mount` contribution participates in shared and gated env folds only when its exact mount was delivered; it is withheld on `yolo host`, missing mounts, `macos-user`, sealed builds, and every other path lacking a delivery fact. Later-wins semantics remain intact when a gated assignment is withheld.
  - **c4:** `notePackHostAccess` discloses every delivered conditional mount/env claim unsuppressibly and omits every skipped one, while static footprint still retains all declarations. Plain (ungated) claims retain byte-for-byte disclosure behavior where no modifier changes delivery.
  - **c5:** Caller-driven tests cover absent optional directory and file, `same_platform` mismatch on each container backend, `macos-user` silent omission, Apple Container read-only refusal/skip, exact `when_mount` matching, host withholding, profile/platform-gated env, later-wins with the gate withheld, and launch output omitting a host read/env that did not cross. At least one end-to-end assembly test checks production argv/env/disclosure together.
- **Fence:** Generic core behavior only. Do not name Claude paths or `CLAUDE_CODE_PLUGIN_SEED_DIR` in core.

### Task m3: Declare the Claude seed and update the user guide

- **After:** m2
- **Seat:** build
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 180s ./internal/packdecl ./internal/packload ./internal/cli/run ./packs` followed by `scripts/vantage-check.sh check --strict docs/research/claude-code-mods-management.md docs/research/claude-code-mods-management-plan.md userguide/guides/claude-plugins-and-mods.md`
- **Criteria:**
  - **c1:** `packs/claude/pack.toml` declares exactly three `optional = true, same_platform = true` read-only mounts: `.claude/plugins/cache` → `claude-plugin-seed/cache`, `.claude/plugins/marketplaces` → `claude-plugin-seed/marketplaces`, and `.claude/plugins/known_marketplaces.json` → `claude-plugin-seed/known_marketplaces.json`. It declares no `data/` or `store/` mount.
  - **c2:** The same pack declares a `jail_only` env contribution with `when_mount = "claude-plugin-seed/known_marketplaces.json"` and only `CLAUDE_CODE_PLUGIN_SEED_DIR = "/ctx/claude-plugin-seed"` for the seed; a missing marker or unsupported/not-matching launch exports no variable.
  - **c3:** The guide changes “Use the plugins you enable on your machine” from “files do not come along” to the built behavior: matching Linux/arch jails receive the host seed read-only, Claude enables only plugins named by the composed settings, missing host seed paths fall back to the existing per-project fetch, cross-platform/macOS-user launches do not receive the seed, and saved state remains workspace-local because `data/`/`store/` never cross. The *Planned* list keeps only the policy notice.
  - **c4:** Pack-contract tests pin all four declarations, the absence of `data`/`store`, the exact env gate, the `:ro` directory/file argv, and silent no-op behavior with no host plugin directory. `packs/releasedecode_test.go` proves the shipped manifest remains readable under the release-skew contract.
  - **c5:** A development bundle built after staging the changed files is launched from a throwaway workspace. Its nested-jail witness records that available seed paths land under `/ctx/claude-plugin-seed` read-only, `CLAUDE_CODE_PLUGIN_SEED_DIR` is present only with the marker file, and no seed env/mount appears for the absent-host-path case. The witness starts no interactive Claude session and makes no model/API call.
- **Fence:** Pack declarations and user documentation only after the generic path is tested. If the nested witness needs a mechanism outside the stated mount/env contract, stop rather than inventing a Claude-specific bypass.

### Task m4: Verify MOD-D2 and record the build

- **After:** m3
- **Seat:** verify
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 180s ./internal/packdecl ./internal/packload ./internal/cli/run ./packs` and `scripts/vantage-check.sh check --strict docs/research/claude-code-mods-management.md docs/research/claude-code-mods-management-plan.md userguide/guides/claude-plugins-and-mods.md`.
- **Criteria:**
  - **c1:** The combined focused suite and strict documentation check pass; no unrelated whole-module suite is used to substitute for the named targeted checks.
  - **c2:** The m3 nested-jail witness passed for the available-path and absent-host-path cases, proving the production bind, read-only, and conditional-env behavior without starting an interactive Claude session.
  - **c3:** The combined evidence covers schema/skew, backend parity, exact `when_mount` gating, disclosure truth, the three read-only seed mounts, the no-`data/`/no-`store/` boundary, and the zero-effect fallback without relying on helper-only tests.
  - **c4:** Once c1–c3 pass, advance the MOD-D2 decision-ledger Built cell and `next:`/status prose to record the implementation and automated evidence. Do not wait for Task m5's human live result before recording MOD-D2 as built; keep Task m5 visibly named as post-build follow-up with its own evidence and rollback status.
- **Fence:** The human follow-up must never be expressed as a condition of the m4 Built update. Record the build from automated verification, not from `claude plugin list`, `details`, or `marketplace list`; those commands do not exercise the seed and are not substitutes for either the nested witness or the separate live check.

### Task m5: Record the post-build human live loader follow-up

- **After:** m4
- **Seat:** verify
- **Waits on questions:** none
- **Verify:** `scripts/vantage-check.sh check --strict docs/research/claude-code-mods-management.md docs/research/claude-code-mods-management-plan.md`
- **Scope (designer decision, 2026-12-26; the owner may overturn it):** this task records an open check. It does
  not run the check, wait for it, or need its result. Only a person may start a live Claude session
  ([AGENTS.md](../../AGENTS.md#testing--workflow), "No agent tests"), so an unattended worker can never produce
  the result, and its absence is not an obstacle to this task. This follows the footer's outstanding human check
  ([agent-footer.md](../reference/agent-footer.md#what-has-and-has-not-been-observed)).
- **Criteria:**
  - **c1:** The design has a new subsection, `### MOD-D2 live check`, directly after its "MOD-D2 build evidence".
    It says that only a person runs the check and gives the **seed case** below as steps: what must hold first,
    the command, and what passes. Its result row reads `UNMEASURED, no session reported`.
  - **c2:** The same subsection gives the **fallback case** below, with its own result row. That row cites the
    build evidence for what the nested jail already MEASURED on a host with no `~/.claude/plugins` at all (no seed
    mount, the variable unset) and marks only normal per-workspace fetching `UNMEASURED`. It does not cite that
    evidence for a host that lacks only the marker file, `known_marketplaces.json`.
  - **c3:** The subsection says how to record a reported result: date, host and jail platform, yolo and Claude
    Code versions, plugin id, mount lines, the plugin's reported `path`, and any error text. A result changes only
    its own row and the prose that calls the check open, never the MOD-D2 Built cell. If a person has already
    reported a result when this task runs, record it; otherwise leave both rows `UNMEASURED`.
  - **c4:** The subsection carries the **reading a failure** rules below and states that no rollback has been made.
    This task changes no file under `packs/`.
  - **c5:** The design's `next:`, status paragraph, G5 verdict and [§3](claude-code-mods-management.md#3-recommendation)
    step 5 link to the new subsection as the open human check, instead of to this task. This plan's status and
    `next:` say that Tasks m1–m5 are done and that the human check is open in the design.
- **Seed case.** What must hold first:
  - the installed yolo contains `371707503`, and the jail was started after that install;
  - the host is Linux and the jail has the same processor type;
  - the host has `~/.claude/plugins/known_marketplaces.json`, the plugin's marketplace under
    `~/.claude/plugins/marketplaces/`, and its files under `~/.claude/plugins/cache/<marketplace>/<plugin>/`;
  - the plugin is `true` under `enabledPlugins` in the jail's `~/.claude/settings.json`;
  - the workspace is new, so its own `~/.claude/plugins/` holds no copy;
  - no organization policy blocks the marketplace
    ([G6](claude-code-mods-management.md#g6-an-organization-policy-silently-blocks-the-whole-route)).

  In the jail, the person first records the platform, the variable and the mounts, then runs Claude Code's
  [documented seed check](https://code.claude.com/docs/en/plugins/org#seed-containers-and-ci), which makes one
  model call:

  ```bash
  uname -sm; echo "$CLAUDE_CODE_PLUGIN_SEED_DIR"; rg claude-plugin-seed /proc/self/mountinfo
  claude -p "Reply with ok" --output-format stream-json --verbose |
    jq -c 'select(.type == "system" and .subtype == "init") | .plugins'
  ```

  It passes when the variable is `/ctx/claude-plugin-seed`, every seed mount is `ro`, and the plugin's `path`
  starts with `/ctx/claude-plugin-seed/cache/`. A path under the workspace's own `~/.claude/plugins/` means that
  Claude fetched a copy, so the seed was not what loaded it.
- **Fallback case.** Use a host account that has no `~/.claude/plugins` directory; never move or delete that
  directory in an account that has one. In a new workspace's jail, the variable is unset and
  `/ctx/claude-plugin-seed` is absent, so no host `data/` or `store/` is visible there. It passes when
  `/plugin install <plugin>@<marketplace>` in an ordinary session installs the plugin into the workspace's own
  `~/.claude/plugins/` and the plugin loads.

  A host that lacks only `known_marketplaces.json` is a different case. `when_mount` gates the variable, not the
  mounts, so the variable is unset while `cache/` and `marketplaces/`, where the host has them, are still mounted
  read-only under `/ctx/claude-plugin-seed`. `TestClaudeSeedNamesItsDirectoryOnlyWithTheMarkerFile`
  ([claudepluginseed_test.go](../../internal/cli/run/claudepluginseed_test.go)) pins this for `cache/`, so the
  person does not need to repeat it.
- **Reading a failure.** It is a **confirmed loader failure** only when everything listed for the seed case held,
  the variable and mounts were right, and the plugin was still missing or loaded from another path. A blocked
  marketplace, a plugin the host never cached or a platform mismatch is a failed setup: fix it and run again. A
  confirmed loader failure is recorded in the result row and filed as its own change, which reverts only the four
  `packs/claude` seed declarations, with the tests and guide text that describe them. The generic `optional`,
  `same_platform` and `when_mount` gates stay unless a separate reviewed decision removes them.
- **Fence:** Documentation only, in the design and this plan. Start no Claude session and make no model call, and
  never write or imply a result nobody reported. The check is post-build evidence, not a condition for the MOD-D2
  build or for finishing this task. `claude plugin list`, `details` and `marketplace list` never replace it: the
  design measured them as not reading a seed.
