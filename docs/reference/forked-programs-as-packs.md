---
title: "Forked programs as packs — distributing source-built programs through a pack"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: d6e0b8df6
covers:
  - internal/packdecl/contributes.go
  - internal/packdecl/fork.go
  - internal/packload/forks.go
  - internal/packload/forkpin.go
  - internal/packload/footprint.go
  - internal/packload/needs.go
  - internal/packsrc/forklock.go
  - internal/packsrc/forkpin.go
  - internal/packsrc/refresh.go
  - internal/capture/store.go
  - internal/capture/materialize.go
  - internal/capture/relocate.go
  - internal/capture/select.go
  - internal/capture/manifest.go
  - internal/cli/capturehost.go
  - internal/cli/capturematerialize.go
  - internal/cli/forkbuild.go
  - internal/cli/forkbuildchild.go
  - internal/cli/forkpin.go
  - internal/cli/hostfloor.go
  - internal/cli/run/captures.go
  - internal/cli/run/forkbuild.go
  - internal/cli/run/imageload.go
  - internal/cli/run/keeper.go
  - internal/cli/run/packrefresh.go
  - internal/cli/run/packs.go
  - internal/cli/run/preflight.go
  - internal/cli/run/seal.go
  - internal/config/validate.go
  - internal/entrypoint/buildreceipt.go
  - internal/entrypoint/forklauncher.go
  - internal/entrypoint/sealedbuild.go
  - internal/hostfloor/built.go
  - internal/hostfloor/ensure.go
  - internal/hostfloor/floor.go
  - internal/hostfloor/lock.go
  - internal/macosuser/capture.go
  - internal/macosuser/seatbeltcapture.go
  - internal/pidlock/pidlock.go
tags: [packs, programs, capture, notches, forks, build, evergreen]
summary: "How a pack delivers a source-built forked program via `via: \"source\"`: the base pack keeps the name, the fork supplies a pinned git source and build recipe, yolo pins the commit in forks.lock.json, builds once per platform in a sealed capture jail (or sealed macos-user sandbox on macOS), records a build receipt in the capture store, and materializes the artifact across notches."
---

# Forked programs as packs — distributing source-built programs through a pack

**Status:** Verified 2026-12-03 against `d6e0b8df6`. Every decided step is in the tree, including
[FP-D26](#FP-D26) (Mac fork build `node_floor` parity, designer decision settling [OQ-FP11](#OQ-FP11),
reversible by the owner): the `source` vocabulary, selection rewrite, launch-time pinning
([FP-D18](#FP-D18), superseding [FP-D7](#FP-D7)), the sealed capture jail ([FP-D9](#FP-D9),
[FP-D11](#FP-D11), [FP-D13](#FP-D13), [FP-D15](#FP-D15), [FP-D19](#FP-D19)–[FP-D23](#FP-D23);
installer capture sealed too on 2026-11-27), jail delivery ([FP-D14](#FP-D14)), the Linux host
agent floor ([FP-D16](#FP-D16), [FP-D17](#FP-D17)), and macOS darwin builds for both plain and
patched forks ([FP-D24](#FP-D24), [FP-D25](#FP-D25), [FP-D26](#FP-D26)). MEASURED: Linux stand-in
(`pi` `v0.99.2`, 2026-10-01, `relocatable:true`, no `/nix/store` or `/home/agent` paths;
[the run](#host-notch-measurement)), developer Mac (`macOS 26.5`, arm64, 2026-10-17, for
[FP-D24](#FP-D24) and [FP-D25](#FP-D25) including a real `pi-fork` build and run), and
GitHub-hosted Mac (`macos-user.yml`, 2026-11-11, for [FP-D25](#FP-D25)'s hermetic patched-fork
cells). UNMEASURED: [FP-D26](#FP-D26)'s sealed-profile `mise` `node_floor` install on a Mac, and
rerunning the Linux [host-notch measurement](#host-notch-measurement) on the motivating fork and on
a fork compiling a native addon in the jail.

**Narrowed sealed-build preflight ([`SB-D1`](#SB-D1)–[`SB-D4`](#SB-D4)):** graduated here
2026-12-11 (verified against `ca27ad030`, landed in `00299611d`, `38eecafaf`, and `ca27ad030`,
with installer-capture narrowing and narrowed-seal briefing skip in `1f90b8810`;
`sealed-build-jail-preflight.md` and its companion plan deleted). Event-driven unit tests pin the
production call sites (`TestRefreshPacksSkipsNarrowedSealedBuildJails`,
`TestValidateConfigSealedBuildSkipsPackProbingAndWithheldValidators`,
`TestValidateConfigSealedBuildKeepsCoreConfigValidation`,
`TestSealedBuildSkipsSealWithheldConfigValidation`,
`TestNarrowedSealedBuildJailSkipsUnrelatedPackRefreshAndProbing`).

A **forked program** is a `program` contribution using `via: "source"` (`knownVias` in
[`contributes.go`](../../internal/packdecl/contributes.go)): a pack declares a pinned git source
address, a build recipe, and expected outputs, built once per platform in a sealed capture jail
(or sealed `macos-user` sandbox on macOS) and delivered from the capture store to every notch that
can run it. Selecting the fork pack is the whole installation act — no private registry and no
manual per-machine install.

`kind: "program"` knows nothing about agents. Core has no agent registry; a forked linter, a
patched language server, and a forked agent use the same pipeline, differing only in `bin`.
Agent-shaped contributions (launch flags, autonomy posture, profiles, briefing, skills) remain
separate contributions keyed on `bin` and attach to a forked program identically to an npm one.

**Reads with:** [`patched-forks.md`](patched-forks.md) (the second mode, for forks that declare
`patches` or `patch_branch` against an upstream), [`sealed-build-cache.md`](sealed-build-cache.md)
(the dedicated persistent Go/npm/pnpm/uv/Cargo tool cache mounted outside `$HOME` for sealed
builds), [`install-capture.md`](install-capture.md) (the
capture store, manifest, and relocating materialize), [`pack-system.md`](pack-system.md) (pack
selection, posture overlays, and footprints), [`host-agent-environment.md`](host-agent-environment.md)
(the host agent floor), and [`program-delivery.md`](program-delivery/README.md) (the `via`
routes and PATH ordering).

---

## Scope and non-goals

**Goal.** A pack declares a program built from source at a pinned revision. Selecting that pack in
a config installs and delivers the program on every machine and at every notch that can run it.

**Non-goals:**

- **No remote build cache.** Fork consumers pay the local build. There is no substitute server,
  binary cache, or artifact signing.
- **No reproducible builds.** A capture is trusted because this machine built it, not because two
  builds agree. Nothing verifies a build against an external reference.
- **No cross-compilation.** A notch runs an artifact built for its own platform, or it gets none.
  Container builds on a Mac produce Linux binaries; macOS host and `macos-user` launches build
  natively for darwin via the sealed `macos-user` act ([FP-D24](#FP-D24), [FP-D25](#FP-D25)).
- **No patch-set management for plain forks.** A plain fork delivers a pinned revision of a
  repository; rebases and patch queues stay in git. For forks that declare `patches` or
  `patch_branch` against an upstream, [`patched-forks.md`](patched-forks.md) adds the
  upstream-following mode and lists the exact rules it overrides ([`PF-D8`](patched-forks.md#PF-D8)).
- **No agent-specific path.** A forked agent uses the generic `program` pipeline with no special
  case in core.

---

## How the fork route works

```mermaid
flowchart LR
  A[pack declares<br/>source + build recipe] --> B[forks.lock.json pins<br/>the revision]
  B --> C[sealed build in<br/>throwaway capture jail]
  C --> D[capture delta + build<br/>receipt into store]
  D --> E[materialize per notch]
  E --> F[host]
  E --> G[jail]
  E --> H[guest]
```

The pipeline reuses `internal/packsrc` for source addressing and pinning, and `internal/capture`
for the store, manifest, completion marker (`.yolo-capture-complete`), reflink/hardlink/copy
materialize ladder, relocation scanner, and GC.

### Declaring a fork: the base keeps the name

A fork does **not** win a name collision and does **not** replicate its base pack. Two selected
packs claiming the same agent name refuse the launch (`packload.AgentNameCollisions`,
[`footprint.go`](../../internal/packload/footprint.go), called from
[`packs.go`](../../internal/cli/run/packs.go)). Instead, a fork declares itself a fork of a base
pack using the same owner/contributor model as `config-overlay` ([OQ-FP5](#OQ-FP5),
[FP-D2](#FP-D2), [FP-D5](#FP-D5)):

- The fork declares a `program` contribution with `via: "source"`, `fork_of` naming its base pack,
  `source` (a `packsrc.Addr`, git transports only; `file://` is refused because a directory has no
  immutable revision), `build` (one command line), and `produces` (home-relative paths the build
  must leave, including `bin/<bin>` under a capture surface on `PATH`). It claims no agent name.
- A fork targeting a shipped base pack brings that base into the selection automatically, like an
  unconditional `needs` entry (`packload.ResolveNeeds`, [`needs.go`](../../internal/packload/needs.go)).
  A base pack that yolo does not ship must be selected in `packs`, matched by its full handle or
  its own name (the last segment of `<source>/<pack>`; two selected packs sharing that own name
  are refused).
- The base pack stays in the launch and keeps every non-delivery contribution as its own: launch
  flags, autonomy posture, profiles, briefing, and skills. A fork that also wants to alter a
  base-owned config surface uses `config-overlay`, `config-list`, or a posture overlay
  ([`pack-system.md`](pack-system.md#posture-overlays)).
- Once the selected pack set is final, both `config.SelectPacks` and the in-jail pack loader
  rewrite a copy of the base pack's `program` with the fork's delivery fields
  (`packload.ApplyForks`, [`forks.go`](../../internal/packload/forks.go)). Every downstream reader
  sees one program per `bin`.
- **Replaced vs. kept program fields** ([FP-D6](#FP-D6), [FP-D10](#FP-D10)): the fork replaces
  delivery fields (`via`, `package`, `url`, `flags`, `update`, `versions_dir`, `install_hints`,
  `platforms`, `model_catalog`) so each is absent unless the fork sets it (a fork may declare
  `platforms` and `node_floor`; every other program field on a fork is refused). The base keeps
  behavioral fields (`refresh`, `protocols`, `provider_sets`, `platform_switches`, `capabilities`,
  `platform_regions`, `unlisted_background_models`), and keeps `node_floor` unless the fork
  declares its own, which replaces it.
- The launch refuses a fork whose base is absent, whose base declares no program by that `bin`, or
  that shares its base's program with a second fork.

### Pinning a revision

A fork's resolved commit is recorded in `forks.lock.json` beside `packs.lock.json`, keyed by
`<fork pack>/<bin>` ([`forklock.go`](../../internal/packsrc/forklock.go)).

- **First-use pinning at launch** ([FP-D18](#FP-D18), superseding [FP-D7](#FP-D7)): a host launch
  (container jail, `yolo host -- <bin>`, `yolo host apply --assert`, or `yolo capture <bin>`) pins
  any selected fork that `forks.lock.json` does not yet pin for its declared `source`. It resolves
  the ref once under `forks.lock.json`'s flock, writes the commit atomically, and prints:
  ``pinned fork <pack>/<bin> at <short commit> (<source>); `--update` or `yolo pack update` moves it``.
- **Standing pins do not drift.** Once pinned, an ordinary launch never re-resolves the ref and
  never puts a fork through the hourly pack refresh ([`refresh.go`](../../internal/packsrc/refresh.go)).
  Only `yolo pack update` or an explicit host `--update` fresh launch moves a standing pin.
- **In-jail and read-only paths:** `--dry-run`, status verbs, and in-jail launches read the lock
  without pinning. Inside a jail, `--update` refuses only when a selected mutable plain-source
  fork needs a host-only lock write (naming `yolo --update -- <command>` from the host workspace);
  fixed tag/commit inputs and unselected forks remain eligible.
- **Portable locks:** when a `forks.lock.json` arrives on a second machine whose pack store does
  not yet hold the pinned commit, `checkOutForkSource` fetches that commit directly
  (`FetchForkCommit`, [`forkpin.go`](../../internal/packsrc/forkpin.go)) — `yolo pack install`
  still works and is never required.
- **Disclosure** ([OQ-FP6](#OQ-FP6)): a source-built artifact gets its own footprint claim and
  launch disclosure naming the resolved **revision** rather than the ref.

### The sealed build

A fork build is arbitrary code from a pack-named repository, so it never runs on the host and
never receives host credentials ([FP-D9](#FP-D9), [FP-D11](#FP-D11), [FP-D13](#FP-D13),
[FP-D15](#FP-D15), [FP-D19](#FP-D19)–[FP-D23](#FP-D23); [`seal.go`](../../internal/cli/run/seal.go),
[`capturehost.go`](../../internal/cli/capturehost.go)):

- **Narrowed pack selection (`Options.OnlyPacks`):** only the fork pack and the packs it joins
  (its base and needs closure) are staged. Unrelated selected packs and their machine-scope
  directories or loopholes never enter the build jail.
- **No credentials or host state:** the seal withholds `env_sources`, provider credentials, `env`,
  `host_files`, `mounts`, pack `mount` / `reads-host` grants, loopholes, host services,
  published/forwarded ports, device/GPU/KVM passthrough, host nvim config, host global gitignore,
  inherited user config, host-prepended briefings, `mcp_servers` / `lsp_servers` / `mcp_presets`,
  and the in-jail store-prune grant. `<workspace>/.yolo/config-assembled.json` is written as `{}`
  ([FP-D20](#FP-D20)), and the build jail's briefing describes only what actually crosses
  ([FP-D23](#FP-D23)).
- **No writes outside the build workspace, home, and dedicated build cache:** `~/.cache` and `/mise`
  are private workspace directories deleted when the build ends, and neither pack machine-scope
  directories, host-cache aliases, nor the nix daemon socket are bound. The one persistent writable
  store a sealed build mounts (outside `$HOME` on containers, or via `CacheAliases` on
  `seatbelt-self`) is the credential-free sealed build cache
  ([`sealed-build-cache.md`](sealed-build-cache.md)). The host `/nix/store` stays read-only when
  store-delivered `packages` need it, and git identity (name/email) is kept ([FP-D11](#FP-D11)).
- **Isolated toolchain (`mise_tools` excluded):** user-config `mise_tools` reach no sealed build
  and no capture jail ([FP-D19](#FP-D19), [OQ-FP10](#OQ-FP10)). The image, `packages`, and the
  resolved program's `node_floor` (installed into the build's private `/mise`) remain available.
- **Bridge network only:** a sealed container build ignores `network.mode` and requests no host
  loopback forwarding (`YOLO_HOST_LOOPBACK=unknown`, [FP-D13](#FP-D13)). Outbound internet access
  stays available for dependency fetching and is disclosed.
- **Keeper integration:** the build spawns a normal keeper with the seal in its plan; the keeper
  plans and starts no host services and refuses any sealed plan that names one ([FP-D15](#FP-D15)).
- **Disclosures:** a sealed launch lists only claims about what the build fetches or runs, plus
  one summary line counting withheld claims (`Sealed build: <counts> declared by <packs> is/are withheld`,
  [FP-D21](#FP-D21)).
- **Per-process image-load memoization:** within one yolo process, a build jail and its outer
  launch share a verified image load under the housekeeping lock ([FP-D22](#FP-D22),
  [`imageload.go`](../../internal/cli/run/imageload.go)).
- **macOS sealed darwin builds** ([FP-D24](#FP-D24), [FP-D25](#FP-D25), [FP-D26](#FP-D26)): on
  macOS, darwin builds run as the `macos-user` sandbox account under `SeatbeltSealedCaptureProfile`
  ([`seatbeltcapture.go`](../../internal/macosuser/seatbeltcapture.go)), which denies outbound
  loopback connections and the nix daemon socket while keeping external network access. The build
  uses a dedicated `<capture root>/fork-<id>` staging tree, roots its darwin-floor toolchain at a
  per-build GC-root link, and (when `node_floor` exceeds the darwin floor's Node) installs that
  Node via `mise` into a sibling `<capture root>/fork-<id>/mise` directory outside `home/` before
  running the build command ([FP-D26](#FP-D26)).
- **Installer capture parity:** `yolo capture` of a vendor installer program is sealed the same way
  (`captureSeal{installer: true, only: []string{target.Pack}}` since `1f90b8810`, narrowed to the
  target pack and its transitive needs; originally sealed over the full pack selection on
  2026-11-27).
- **Narrowed sealed-build preflight fast path ([`SB-D1`](#SB-D1)–[`SB-D4`](#SB-D4)):** whenever a
  launch is both sealed and selection-narrowed (`Options.Sealed && Options.selectionNarrowed()`,
  where `selectionNarrowed()` is `Options.OnlyPacks != nil` in [`seal.go`](../../internal/cli/run/seal.go))
  — covering pack-tree program builds, plain and patched fork builds, patched extension builds,
  narrowed installer captures, and ordinary npm capture producers (`OnlyPacks: []string{}`) — the
  child launch skips host-wide work its parent act already performed while preserving strict core
  validation and every isolation invariant:
  - **No host-wide pack refresh (`internal/cli/run/packrefresh.go`):** `(o *Options) refreshPacks()`
    returns early without calling `refreshConfiguredPacks`, touching the pack store or lockfile,
    spawning `git`, or emitting `launch.refresh_configured_packs` (matching `o.DryRun`,
    [`SB-D3`](#SB-D3)). Unsealed launches, `yolo check`, `yolo config check`, and any un-narrowed
    sealed launch (`OnlyPacks == nil`) still refresh normally.
  - **Narrowed config validation (`internal/cli/run/preflight.go`, `internal/config/validate.go`):**
    `loadAndValidateConfig()` keeps strict TOML/JSONC loading (`LoadConfigWithSourcesAndTrial`) and
    keeps emitting `launch.probe.config` ([`SB-D3`](#SB-D3)), passes a `nil` `LoopholeResolver`,
    skips `config.AllowPackSwitchErrors()`, and calls `config.ValidateConfigWithOptions` with
    `ValidationOptions{LaunchMode: true, SealedBuild: true}` ([`SB-D2`](#SB-D2)). Pure in-memory
    core config checks (`reportUnknownKeys`, `validatePackages`, `validateSetups`,
    `validateResources`, `ValidateResourceGroups`, `validateSecurity`, `validateNetwork`,
    `validatePerfLogging`, etc.) stay active, while `newValidationMemo` and the pack-probing or
    seal-withheld validators (`validateMountsWithMemo`, loophole/broker/HTTP-proxy/allowance
    validators, `validatePackMCPServersWithMemo`, `validateProfileWithMemo`,
    `validateWritableHomeDirs*`, `validateHostFilesWithMemo`, `validateLocalClones`,
    `validateProvisionersWithMemo`, `validatePacks`) are skipped. `UnmetCapabilities` is already
    skipped under `o.selectionNarrowed()` ([`PPX-D39`](pi-extensions.md#PPX-D39)), and
    `runContainer` also skips briefing composition (`launch.refresh_jail_briefings`) when
    `o.Sealed && o.selectionNarrowed()` (`1f90b8810`).
  - **Fail-closed target staging and unchanged seal:** a missing, unresolvable, or broken pack named
    in `OnlyPacks` still fails closed in `o.stagePacks(cname)`, and no `seal.go` crossing guard is
    weakened. No quiet mode ([`OQ-RO3`](report-tiers.md#why-its-this-way)) and no new `YOLO_*`
    environment dial exist for this path ([`SB-D3`](#SB-D3)).

### Build receipt identity and selection

A fork build is stored in the capture store with a `record` receipt of kind `build` (distinct from
`capture`, so older yolo versions never select a fork entry for an installer query;
[`buildreceipt.go`](../../internal/entrypoint/buildreceipt.go), [FP-D8](#FP-D8)):

- `declared`: the fork's `source` address.
- `revision`: the full resolved git commit SHA (never a branch ref).
- `recipe`: sha256 of `build` and `produces` (`packdecl.ForkRecipe`, [`fork.go`](../../internal/packdecl/fork.go)).
- `toolchain`: the producing build environment (image identity on containers; yolo + darwin floor
  store path + macOS release on `macos-user`), excluded from the cache key and recorded on the
  `record` receipt — never on `capture-manifest.json`, which stays run-independent ([OQ-FP2](#OQ-FP2),
  [`manifest.go`](../../internal/capture/manifest.go)).

Selection (`capture.Select`, [`select.go`](../../internal/capture/select.go)) keys on
`(bin, platform, source)`, newest receipt wins. A fork is a cache hit only when that entry's
`revision` and `recipe` match what the lock and manifest ask for; GC stays the complement of
selection.

**Eager build slot and concurrency:**

- On a fresh container launch (below every attach decision, under the workspace launch lock), the
  host resolves or builds each pinned fork, then passes the entry keys (or failure reasons) to the
  jail in `YOLO_FORK_BUILDS` ([OQ-FP4](#OQ-FP4), [FP-D14](#FP-D14); [`forkbuild.go`](../../internal/cli/run/forkbuild.go)).
  An attach to a running jail builds nothing.
- On contention for the same build lock (`internal/pidlock`), the launch path waits up to
  `forkBuildWaitBound` and re-checks the store to adopt the winner's entry, while an explicit
  `yolo capture <bin>` keeps its immediate refusal ([FP-D1](#FP-D1)).
- Before admitting a build, `linksIntoTheBuild` ([`forkbuild.go`](../../internal/cli/forkbuild.go))
  rejects any build whose captured tree contains a symlink pointing into its own throwaway build
  workspace (such as `npm install -g .`), naming the copy-installing npm spelling ([FP-D12](#FP-D12)).

### Relocation and materialization

Yolo builds once per platform in the capture home (`/home/agent` in containers; a throwaway
staging home on `macos-user`) and relocates at materialize time ([FP-D4](#FP-D4)). The notch is
not part of the cache key:

- **Container jail:** build home and jail home are both `/home/agent`, so the source launcher
  ([`forklauncher.go`](../../internal/entrypoint/forklauncher.go)) materializes the store entry
  directly with no rewriting.
- **Host agent floor and `macos-user`:** the confined, relocating materialize
  ([`relocate.go`](../../internal/capture/relocate.go), [`install-capture.md`](install-capture.md))
  rewrites recorded text references to the capture home. If the capture manifest records a binary
  or unrewritable reference to the capture home (`relocatable: false`), relocation refuses honestly
  and names the home the artifact was built for rather than running a broken binary.

---

## Notch coverage

| Notch | Supported | How it delivers |
| :--- | :--- | :--- |
| **jail (container)** | yes | The capture store is bound `:ro` into every launch where `:ro` is enforced (not on Apple Container below its read-only-bind floor; `capturesArgs`, [`captures.go`](../../internal/cli/run/captures.go)). The fresh-launch build slot builds misses and hands keys to the jail in `YOLO_FORK_BUILDS`; the source launcher materializes them |
| **jail (`macos-user`)** | yes | A fresh launch runs the fork-build slot via the sealed darwin build act ([FP-D24](#FP-D24), [FP-D25](#FP-D25)) and stages the darwin build into the sandbox's capture store for both plain and patched forks; [FP-D26](#FP-D26) installs any unmet `node_floor` into a sibling `mise` dir |
| **host (`yolo host`)** | yes, if relocatable | The host agent floor materializes the store entry into its own prefix, relocated: on Linux from the sealed capture jail ([FP-D16](#FP-D16)), on macOS from the sealed `macos-user` darwin build ([FP-D24](#FP-D24), [FP-D25](#FP-D25)). Node scripts start on the floor's own Node. Unrelocatable entries get no floor entry and name the build home |
| **guest** | not yet | Every verb at the `guest` notch refuses today (`render.NotchUnbuilt`, [`fieldset.go`](../../internal/render/fieldset.go)). Nothing in the fork route assumes the notch set is two, so `guest` inherits it when Phase 7 lands |

---

## Failure modes and invariants

### Failure modes

| Failure | Behaviour |
| :--- | :--- |
| Source address unresolvable (offline, gone, auth) | An unpinned fork gets no pin: the launch says why and names the next step, and the next launch retries ([FP-D18](#FP-D18)). At the jail notch, [`program-readiness.md` `JR-D6`](program-readiness.md#JR-D6) stops the launch, naming the reason and `YOLO_ALLOW_MISSING_PROGRAMS=1`. A standing pin is not resolved; fetching an uncached pinned commit fails as a build failure |
| Build fails | The program is unavailable and the reason is printed; at the jail notch, [`JR-D6`](program-readiness.md#JR-D6) stops the launch unless `YOLO_ALLOW_MISSING_PROGRAMS=1` is set |
| Build succeeds, produces no expected output (or symlinks into the build workspace) | Treated as a failed build and not admitted ([FP-D12](#FP-D12)) |
| Entry is not relocatable into the asking notch | That notch gets no entry and names the home it was built for; not rebuilt ([FP-D16](#FP-D16)) |
| Two builds of the same key race | Launch path waits bounded (`forkBuildWaitBound`) and adopts the winner's entry; `yolo capture` refuses immediately ([FP-D1](#FP-D1)) |
| Store entry half-written (crash mid-build) | Missing `.yolo-capture-complete` marks it incomplete and triggers a rebuild |
| Toolchain absent in the capture jail | Fails at build time; the pack is responsible for declaring what it needs |
| Moved pin or edited recipe fails to rebuild at `yolo host` | The host floor removes the stale launcher and record rather than keeping an outdated commit on PATH ([FP-D17](#FP-D17)) |

### Invariants

- **Never fall back to the base's delivery** when a fork has no build.
- **Never rebuild on a timer or on every launch.** Only a lock change, a recipe edit, or an
  explicit `yolo capture` rebuilds (patched forks declaring `patches`/`patch_branch` have their
  own documented override in [`patched-forks.md` `PF-D8`](patched-forks.md#PF-D8)).
- **Never build on the host**, on any backend. A fork that cannot build in a sealed capture jail
  or sealed `macos-user` sandbox is not deliverable this way.
- **No credentials reach a build** — not via env vars, host files, mounts, config snapshots, or
  loopholes.
- **Never serve a near-miss.** An entry whose `revision` or `recipe` does not match the lock and
  manifest is rebuilt, never substituted ([FP-D8](#FP-D8), [FP-D17](#FP-D17)).
- **Never write outside the build's own workspace, home, and dedicated sealed build cache**
  ([`sealed-build-cache.md`](sealed-build-cache.md)).
- **Not a general install hook.** The build produces an artifact under a key; it does not
  configure the machine.

---

## Measurements and what remains unmeasured

<a id="host-notch-measurement"></a>

### The host-notch measurement

The host notch ([FP-D4](#FP-D4)) relocates any build whose capture manifest reports
`relocatable: true`. Because the reference scan checks only for the capture home (`/home/agent`)
and does not report paths inside the build image (`/nix/store`, `/lib`), a Linux fork build is
checked before trusting it on a host:

1. Select the fork pack and run `yolo capture <bin>` (which pins the fork first if unpinned). Its
   last line names the entry under `~/.local/share/yolo-jail/captures/entries/`.
2. Read the entry's `capture-manifest.json` for `relocatable` and any `notRelocatable` reasons.
3. Search `tree/` for `/nix/store`, `/lib`, and `/home/agent` with
   `rg -uuu -l -a -F <path> tree` (`-uuu` is required because program surfaces are dot-directories;
   native `*.node` addons are where image paths would appear).
4. If the tree names the image's own paths, the host notch cannot serve that build as-is.

**Measured:**

- **Linux stand-in (2026-10-01):** `pi` upstream at `v0.99.2`
  (`npm ci --ignore-scripts && npm run build && cd packages/coding-agent && npm install -g "$(npm pack --silent)"`):
  17 s, 137.6 MB, `relocatable: true`, and zero `/nix/store` or `/home/agent` hits across 15,424
  files. Because `--ignore-scripts` skipped the `canvas` native compile, a fork compiling a native
  addon in the jail remains unmeasured (a 2026-10-13 attempt with `node-gyp rebuild` stored JS
  only because npm 11.17 skips package `install` scripts by default under `allowScripts`).
- **Developer Mac (`macOS 26.5`, arm64, 2026-10-17):** `TestMacosUserSeatbeltSealedBuildProfileDeniesTheLoopbackAndTheNixDaemon`,
  `TestMacosUserHostFloorBuildsAForkFixtureForTheMac`, and a real `pi-fork` build and run
  (store key `943ddb47d55e9ab0`, 1m42s; [`macos-user-suite-on-a-developer-mac.md`](macos-user-suite-on-a-developer-mac.md#developer-mac-measurements)).
- **GitHub-hosted Mac CI (`macos-user.yml`, 2026-11-11):** all three hermetic cells of
  `integration/macosuserpatchedfork_test.go` passed (runs `42951350259` and `43120634525`).

**Unmeasured:**

- **[FP-D26](#FP-D26)'s sealed-profile `mise` `node_floor` install on a Mac** (when a fork
  declares a `node_floor` above the darwin floor's Node).
- **Rerunning the Linux host-notch measurement** on the motivating fork (once named) and on a fork
  that compiles a native addon in the capture jail.

---

## Why it's this way

### Rejected alternatives

- **Private npm registry:** moves the cost from a local build to operating a registry, and
  excludes non-npm programs.
- **A `mise` tool or nix derivation per fork:** neither reaches the host notch through yolo's
  delivery pipeline, and a nix derivation is a much steeper authoring cost than a build command.
- **Prebuilt artifacts inside the pack:** turns packs into binary distribution channels requiring
  per-platform artifacts; the maintainer accepted local builds instead.
- **`via: "installer"` with a build script:** lacks pinning, revision identity, and a way to
  distinguish a rebuild from a re-download.
- **Building from a bound checkout on every launch:** pays build cost per launch and makes every
  launch depend on a compiler.

### Decision ledger

[OQ-FP1](#OQ-FP1)–[OQ-FP6](#OQ-FP6) and [OQ-FP10](#OQ-FP10) are owner rulings. [OQ-FP7](#OQ-FP7)–[OQ-FP9](#OQ-FP9) and [FP-D1](#FP-D1)–[FP-D24](#FP-D24) are
implementation decisions (reversible), with [FP-D18](#FP-D18) applying the owner's [`OQ-PF1`](pack-system.md#oq-pf1)
ruling to forks (superseding [FP-D7](#FP-D7)), [FP-D19](#FP-D19) recording [OQ-FP10](#OQ-FP10) (superseding [FP-D9](#FP-D9)'s
keeping of `mise_tools`), [FP-D24](#FP-D24) amending [FP-D16](#FP-D16) for macOS, [FP-D25](#FP-D25) recording the owner's
2026-10-16 ruling for patched forks on `macos-user`, [FP-D26](#FP-D26) settling [OQ-FP11](#OQ-FP11) as a designer
decision (reversible by the owner), and [SB-D1](#SB-D1)–[SB-D4](#SB-D4) recording designer decisions
from an operator request (2026-12-08, reversible by the owner) for the narrowed sealed-build preflight
fast path.

| ID | Ruling / Decision | Date | Where |
| :--- | :--- | :--- | :--- |
| <a id="OQ-FP1"></a>[OQ-FP1](#OQ-FP1) | **Implementer's choice** on relocation strategy (build-per-notch, build-once-and-relocate, or fixed prefix). Settled as [FP-D4](#FP-D4) | 2026-09-22 | [Relocation and materialization](#relocation-and-materialization) |
| <a id="OQ-FP2"></a>[OQ-FP2](#OQ-FP2) | **Exclude the toolchain from the cache key, and record it on the `record` receipt anyway** (never on `capture-manifest.json`, which stays run-independent). A toolchain change does not trigger a rebuild storm; the user can force a rebuild explicitly and can inspect which compiler produced the binary | 2026-09-22 | [Build receipt identity and selection](#build-receipt-identity-and-selection) |
| <a id="OQ-FP3"></a>[OQ-FP3](#OQ-FP3) | **A new `via: "source"` route**, borrowing `packsrc` for pinning and `capture` for artifact storage and delivery | 2026-09-22 | [How the fork route works](#how-the-fork-route-works) |
| <a id="OQ-FP4"></a>[OQ-FP4](#OQ-FP4) | **Eager build at the notch's readiness act** (keyed on the selected pack set, not on first use and not an explicit verb). A store hit builds nothing, preserving "never rebuild on a timer or on every launch" | 2026-09-22 | [Build receipt identity and selection](#build-receipt-identity-and-selection) |
| <a id="OQ-FP5"></a>[OQ-FP5](#OQ-FP5) | **A fork declares `fork_of` a base pack; the base keeps the name claim.** Reuses `config-overlay`'s owner/contributor/provenance model so a fork never has to replicate its base. Shadowing by same `bin` is rejected and already refused by `AgentNameCollisions` | 2026-09-22 | [Declaring a fork: the base keeps the name](#declaring-a-fork-the-base-keeps-the-name) |
| <a id="OQ-FP6"></a>[OQ-FP6](#OQ-FP6) | **Source-built artifacts get their own disclosure naming the resolved revision** rather than the ref | 2026-09-22 | [Pinning a revision](#pinning-a-revision) |
| <a id="OQ-FP7"></a>[OQ-FP7](#OQ-FP7) | *Implementation decision ([FP-D1](#FP-D1)):* on the launch path, a build-race loser waits bounded for the winner and adopts the winner's entry; `yolo capture` keeps its immediate refusal | 2026-09-30 | [Failure modes](#failure-modes) |
| <a id="OQ-FP8"></a>[OQ-FP8](#OQ-FP8) | *Implementation decision ([FP-D2](#FP-D2)):* one rule, not a per-kind inheritance table — the base stays in the launch and owns all its contributions | 2026-09-30 | [Declaring a fork: the base keeps the name](#declaring-a-fork-the-base-keeps-the-name) |
| <a id="OQ-FP9"></a>[OQ-FP9](#OQ-FP9) | *Implementation decision ([FP-D3](#FP-D3)):* ship container backends first and warn on `macos-user` when no darwin build exists (later closed by [FP-D24](#FP-D24) and [FP-D25](#FP-D25)) | 2026-09-30 | [Notch coverage](#notch-coverage) |
| <a id="OQ-FP10"></a>[OQ-FP10](#OQ-FP10) | **Ruled in review (B, widened to every capture jail; [FP-D19](#FP-D19)):** user config `mise_tools` reach no sealed build and no capture jail; pack-declared `node_floor`, image, and `packages` stay. Owner: *"seems like our mise tools should [not] impact any pack capture: we should isolate better than that."* | 2026-10-05 | [The sealed build](#the-sealed-build) |
| <a id="FP-D1"></a>FP-D1 | *Implementation decision ([OQ-FP7](#OQ-FP7)).* **Launch-path build-race losers wait bounded (`forkBuildWaitBound`) and re-check the store; `yolo capture` refuses immediately.** Matches the host floor's lock behavior (`internal/pidlock`, `buildFork`, `buildForksForLaunch`) | 2026-09-30 | [Build receipt identity and selection](#build-receipt-identity-and-selection) |
| <a id="FP-D2"></a>FP-D2 | *Implementation decision ([OQ-FP8](#OQ-FP8)).* **The base pack stays in the launch and keeps every contribution as its own; the fork supplies the program's bytes plus any cross-pack overlays.** Bringing the base in via `packload.ResolveNeeds` avoids any per-kind inheritance table; posture overlays (`12032eb2`) handle cross-pack posture patches | 2026-09-30 | [Declaring a fork: the base keeps the name](#declaring-a-fork-the-base-keeps-the-name) |
| <a id="FP-D3"></a>FP-D3 | *Implementation decision ([OQ-FP9](#OQ-FP9)).* **Container backends first; `macos-user` warns when a fork has no build, naming `YOLO_RUNTIME=container yolo`, `YOLO_RUNTIME=podman yolo`, and `YOLO_ALLOW_MISSING_PROGRAMS=1 yolo`.** Amended by [FP-D25](#FP-D25) once darwin builds landed for both plain and patched forks | 2026-09-30 | [Notch coverage](#notch-coverage) |
| <a id="FP-D4"></a>FP-D4 | *Implementation decision ([OQ-FP1](#OQ-FP1)).* **Build once per platform in the capture jail and relocate at materialize; the notch is not part of the key.** Container jails share `/home/agent` with no rewrite; host floor and `macos-user` use the confined relocating materialize, refusing unmovable binaries honestly | 2026-09-30 | [Relocation and materialization](#relocation-and-materialization) |
| <a id="FP-D5"></a>FP-D5 | *Implementation decision ([OQ-FP3](#OQ-FP3), [OQ-FP5](#OQ-FP5)).* **Manifest shape (`via: "source"`, `fork_of`, git-only `source`, `build`, `produces`) and selection rewrite (`packload.ApplyForks`)** in both `config.SelectPacks` and the in-jail pack loader. `file://` sources are refused. Unshipped bases match by full handle or own name (last segment; ambiguous own names refused) | 2026-09-30 | [Declaring a fork: the base keeps the name](#declaring-a-fork-the-base-keeps-the-name) |
| <a id="FP-D6"></a>FP-D6 | *Implementation decision ([OQ-FP8](#OQ-FP8), [FP-D2](#FP-D2)).* **A fork replaces delivery fields (`via`, `package`, `url`, `flags`, `update`, `versions_dir`, `install_hints`, `platforms`) and keeps behavioral fields (`refresh`, `node_floor`, `protocols`, `provider_sets`, `platform_switches`).** A fork may set `platforms` and `node_floor`; other program fields on a fork are refused (`forkBaseFields`, `forkedProgram`) | 2026-09-30 | [Declaring a fork: the base keeps the name](#declaring-a-fork-the-base-keeps-the-name) |
| <a id="FP-D7"></a>FP-D7 | ⚠ **Superseded 2026-10-02 by [FP-D18](#FP-D18)** for launch-time pinning; the lock file (`forks.lock.json` beside `packs.lock.json`), its `<fork pack>/<bin>` key, and `yolo pack update`'s re-resolution stand. Originally kept launches read-only on `forks.lock.json` | 2026-09-30 | [Pinning a revision](#pinning-a-revision) |
| <a id="FP-D8"></a>FP-D8 | *Implementation decision ([OQ-FP2](#OQ-FP2)).* **Receipt kind `build` (not `capture`), with `declared` (source), `revision` (full commit), `recipe` (sha256 of `build` + `produces`), and `toolchain`.** Selection keys on `(bin, platform, source)` newest-wins, and hits only on matching `revision` and `recipe`; GC stays selection's complement. The host decides the entry and passes its key to the jail | 2026-09-30 | [Build receipt identity and selection](#build-receipt-identity-and-selection) |
| <a id="FP-D9"></a>FP-D9 | *Implementation decision.* **The sealed capture jail (`Options.Sealed`, `Options.OnlyPacks`):** narrows selection to the fork and its closure; withholds credentials, `env_sources`, `env`, `host_files`, `mounts`, pack host grants, loopholes, host services, machine-scope pack dirs, host-cache aliases, and nix daemon socket; isolates `~/.cache` and `/mise` in workspace-private dirs. ⚠ *Superseded for `mise_tools` by [FP-D19](#FP-D19) (2026-10-05).* ⚠ *Amended 2026-11-27:* `yolo capture` of an installer program is sealed the same way (`captureSeal.installer`, over the full selection) | 2026-09-30 | [The sealed build](#the-sealed-build) |
| <a id="FP-D10"></a>FP-D10 | *Implementation decision ([FP-D6](#FP-D6)).* **The rewrite drops the base's `model_catalog`, keeps `capabilities`, `platform_regions`, and `unlisted_background_models`, and lets a fork's own `node_floor` override the base's** (`packload.forkedProgram`) | 2026-09-30 | [Declaring a fork: the base keeps the name](#declaring-a-fork-the-base-keeps-the-name) |
| <a id="FP-D11"></a>FP-D11 | *Implementation decision ([FP-D9](#FP-D9)).* **The seal also withholds published/forwarded ports, device/GPU/KVM passthrough, host nvim config, host global gitignore, inherited user config copy, host-services mount, host-prepended pack briefings, and in-jail store-prune grants; keeps `/nix/store:ro` (for store-delivered `packages`) and git identity** (`cli/run/seal.go`) | 2026-09-30 | [The sealed build](#the-sealed-build) |
| <a id="FP-D12"></a>FP-D12 | *Implementation decision.* **A build whose captured output contains a symlink into its own throwaway build workspace stores nothing**, naming the copy-installing npm spelling (`linksIntoTheBuild`, `cli/forkbuild.go`) | 2026-09-30 | [Build receipt identity and selection](#build-receipt-identity-and-selection) |
| <a id="FP-D13"></a>FP-D13 | *Implementation decision ([FP-D9](#FP-D9), [FP-D11](#FP-D11)).* **A sealed container build runs on the runtime's own bridge, ignoring `network.mode` and requesting no host loopback forwarding (`YOLO_HOST_LOOPBACK=unknown`)** (`resolveNetMode`, `assembleRunCmd`) | 2026-09-30 | [The sealed build](#the-sealed-build) |
| <a id="FP-D14"></a>FP-D14 | *Implementation decision ([OQ-FP4](#OQ-FP4)).* **The fork build runs in the fresh-launch path below attach decisions, under the workspace launch lock; an attach builds nothing** (`runContainer`, `cli/run/run.go`). ⚠ Its note that auto-capture stayed above dispatch was superseded 2026-10-03 by [`OQ-PD25`](program-delivery/rulings.md#decision-ledger), which moved auto-capture beside fork builds | 2026-09-30 | [Build receipt identity and selection](#build-receipt-identity-and-selection) |
| <a id="FP-D15"></a>FP-D15 | *Implementation decision ([FP-D9](#FP-D9)).* **A sealed build spawns a normal keeper carrying `Sealed` in its plan** (`cli/run/keeper.go`): the keeper plans/starts no host services, registers no credential view, refuses any sealed plan naming a service or port forward, and owns container teardown | 2026-09-30 | [The sealed build](#the-sealed-build) |
| <a id="FP-D16"></a>FP-D16 | *Implementation decision ([FP-D4](#FP-D4), [OQ-FP4](#OQ-FP4)).* **Linux host agent floor delivers a fork's program from the capture store's build of its pinned commit**, running the sealed launch build act on a miss, relocating via confined materialize, starting Node scripts on the floor's Node, refusing unmovable entries without rebuilding, and never polling for updates (`internal/hostfloor/built.go`). ⚠ *Amended 2026-10-05 by [FP-D24](#FP-D24):* macOS hosts now build natively for darwin via `macos-user` | 2026-10-01 | [Notch coverage](#notch-coverage) |
| <a id="FP-D17"></a>FP-D17 | *Implementation decision.* **`yolo host` never serves a near-miss:** an unpinned fork has no floor entry; a moved pin or edited recipe is pending; a failed reinstall removes the stale launcher and record (keeping the install dir until `--revert --assert` so running processes survive). A build at the pin pending only for a raised `node_floor` is kept (`servesANearMiss`, `hostfloor.Ensure`) | 2026-10-01 | [Failure modes](#failure-modes) |
| <a id="FP-D18"></a>FP-D18 | *Implementation decision applying the owner's [`OQ-PF1`](pack-system.md#oq-pf1) to forks; supersedes [FP-D7](#FP-D7).* **Host launches pin unpinned or source-changed forks atomically under flock in `forks.lock.json`, and `checkOutForkSource` fetches missing pinned commits on demand.** Standing pins move only on `yolo pack update` or an explicit host `--update` fresh launch; in-jail `--update` refuses only for selected mutable plain-source forks (`packsrc.Store.PinForks`, `FetchForkCommit`, `run.PinLaunchForks`) | 2026-10-02 | [Pinning a revision](#pinning-a-revision) |
| <a id="FP-D19"></a>FP-D19 | **Owner ruling ([OQ-FP10](#OQ-FP10) B, widened); supersedes [FP-D9](#FP-D9) for `mise_tools`.** User config `mise_tools` reach no sealed build and no capture jail (`config.JailMiseTools`); pack-declared `node_floor`, image, and `packages` stay | 2026-10-05 | [The sealed build](#the-sealed-build) |
| <a id="FP-D20"></a>FP-D20 | *Implementation decision ([FP-D9](#FP-D9), [FP-D11](#FP-D11)).* **The seal writes `<workspace>/.yolo/config-assembled.json` as `{}` and hands the jail empty `mcp_servers`, `lsp_servers`, and `mcp_presets`** (`assembledConfigFor`, `agentServerTables`, `cli/run/seal.go`) | 2026-10-05 | [The sealed build](#the-sealed-build) |
| <a id="FP-D21"></a>FP-D21 | *Implementation decision ([OQ-FP6](#OQ-FP6)).* **A sealed launch's pack disclosure prints only build fetch/run claims and one summary line counting withheld claims** (`sealKeepsClaim`, `sealedWithheldLine`, `cli/run/seal.go`) | 2026-10-05 | [The sealed build](#the-sealed-build) |
| <a id="FP-D22"></a>FP-D22 | *Implementation decision ([FP-D9](#FP-D9)).* **Per-process image-load memoization (`memoizedImageLoad`, `image.ConfirmLoaded`)** reuses a build jail's verified image load under the housekeeping lock so one process does not re-evaluate and reload the same image twice | 2026-10-05 | [The sealed build](#the-sealed-build) |
| <a id="FP-D23"></a>FP-D23 | *Implementation decision ([FP-D9](#FP-D9), [FP-D13](#FP-D13), [FP-D20](#FP-D20)).* **A sealed build's briefing describes only what crosses:** omits loopholes, context mounts, ports, host nix daemon, and `agents_md_extra`; states the sealed bridge network and workspace-private `~/.cache` and `/mise` (`sealedBriefingInput`, `BriefingInput.Sealed`, `persistenceMapFor`) | 2026-10-05 | [The sealed build](#the-sealed-build) |
| <a id="FP-D24"></a>FP-D24 | *Implementation decision under the owner's 2026-10-04 delegation; reversible; amends [FP-D16](#FP-D16) for macOS.* **On macOS, plain fork builds run natively for darwin as the `macos-user` sandbox account under `SeatbeltSealedCaptureProfile`** (denying loopback and the nix daemon socket), in `<capture root>/fork-<id>`, with a per-build toolchain GC-root link (`darwinpkg.MaterializeFloorAt`, `macosuser.RunForkBuildAct`, `runSealedMacosUser`). Measured on developer Mac 2026-10-17 | 2026-10-05 | [The sealed build](#the-sealed-build), [Notch coverage](#notch-coverage) |
| <a id="FP-D25"></a>FP-D25 | **Owner ruling (2026-10-16); amends [FP-D24](#FP-D24) and [FP-D3](#FP-D3).** *"Patched forks definitely need to work on macOS user. Sure, we can refuse until then, but let's fix it now ASAP."* **A `macos-user` launch runs the fork-build slot and stages darwin builds for both plain and patched forks** ([`patched-forks.md` `PF-D97`](patched-forks.md#PF-D97)). Missing builds still refuse under [`JR-D6`](program-readiness.md#JR-D6). Measured on developer Mac 2026-10-17 and GitHub-hosted Mac CI 2026-11-11 | 2026-10-16 | [Notch coverage](#notch-coverage) |
| <a id="FP-D26"></a><a id="OQ-FP11"></a>FP-D26 ([OQ-FP11](#OQ-FP11)) | *Designer decision (reversible by the owner).* **On a Mac fork build, install the resolved program's `node_floor` before the build line whenever the darwin floor's Node does not already satisfy it, into a sibling `<capture root>/fork-<id>/mise` directory outside `home/`.** Mirrors container builds ([FP-D9](#FP-D9), [FP-D19](#FP-D19)): user `mise_tools` stay excluded, no `mise` run occurs when the darwin floor already satisfies `node_floor`, and a `mise` install failure fails the build before running the build line (`packload.Fork.NodeFloor`, `macosuser.ForkBuildOptions.NodeFloor`, `ForkBuildMiseDir`, `ForkBuildScriptWithNodeFloor`). Rejected: refusing before building, or running on the older Node. **UNMEASURED** on a Mac | 2026-12-02 | [The sealed build](#the-sealed-build), [Notch coverage](#notch-coverage) |
| <a id="SB-D1"></a>SB-D1 | *Designer decision from operator request (reversible by the owner).* **Gate both the pack-refresh skip and the sealed-build config-validation fast path on `Options.Sealed && Options.selectionNarrowed()` (`Options.OnlyPacks != nil`).** Covers pack-tree program builds, plain/patched fork builds, patched extension builds, narrowed installer captures, and ordinary npm capture producers (`OnlyPacks: []string{}`). Unsealed launches, `yolo check`, `yolo config check`, and un-narrowed sealed launches (`OnlyPacks == nil`) keep full refresh and full validation. Rejected: gating on bare `Options.Sealed` (would skip refresh on any un-narrowed sealed launch). Landed in `00299611d` and `ca27ad030` | 2026-12-08 | [The sealed build](#the-sealed-build) |
| <a id="SB-D2"></a>SB-D2 | *Designer decision from operator request (reversible by the owner).* **Under `ValidationOptions{LaunchMode: true, SealedBuild: true}`, keep strict config loading and pure in-memory core config validation (`packages`, unknown keys, `setup`/`setups`, `resources`, `security`, `perf_logging`, `network` shape, etc.), pass a `nil` `LoopholeResolver`, skip `AllowPackSwitchErrors()`, and skip `newValidationMemo` plus the pack-probing and seal-withheld validators.** Target pack(s) in `OnlyPacks` continue to be resolved and fail-closed validated by `stagePacks`. All `seal.go` isolation invariants stay untouched. Rejected: skipping `loadAndValidateConfig()` entirely (would drop strict syntax/schema checks on `packages` and core keys read by the build launch). Landed in `38eecafaf` and `ca27ad030` | 2026-12-08 | [The sealed build](#the-sealed-build) |
| <a id="SB-D3"></a>SB-D3 | *Designer decision from operator request (reversible by the owner).* **Omit `launch.refresh_configured_packs` when `refreshPacks()` skips (matching `DryRun`), and keep emitting `launch.probe.config` so perf logs honestly report the reduced pre-container overhead.** No quiet flag ([`OQ-RO3`](report-tiers.md#why-its-this-way)) and no new `YOLO_*` dial. Landed in `00299611d` and `ca27ad030` | 2026-12-08 | [The sealed build](#the-sealed-build) |
| <a id="SB-D4"></a>SB-D4 | *Designer decision from operator request (reversible by the owner).* **Pin production call sites with event-driven unit tests proving zero unrelated pack refreshes and zero unrelated pack probes under `Sealed && OnlyPacks != nil`, with no wall-clock timing pass conditions.** Pre-container overhead reduction (<2s vs. ~72s on a warm host with many configured git packs) is an observable operator outcome verified in perf logs rather than a fragile unit-test timeout. Landed in `00299611d`, `38eecafaf`, and `ca27ad030` | 2026-12-08 | [The sealed build](#the-sealed-build) |
