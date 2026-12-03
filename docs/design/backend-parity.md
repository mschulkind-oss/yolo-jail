---
title: "Three backends, one pipeline, and no census — why a mechanism goes missing quietly"
date: 2026-08-24
status: accepted
tags: [backends, apple-container, macos-user, parity, silent-drop]
summary: "Issue #39 was not one bug. A 48-agent sweep found 42 candidates and confirmed 31, deduping to 17 distinct defects — 21 once a class test written for three of them found a fourth nobody had looked for. All one shape: a mechanism wired into the podman branch of the run pipeline with nothing checking the other two backends. Fourteen are fixed or warned; the rest need a census — a per-backend disposition table with FOUR states, because 'achieved another way' is the state that half the audit turned out to be."
stage: BUILT
next: "Graduate this doc to docs/reference/"
---

# Three backends, one pipeline, and no census — why a mechanism goes missing quietly

**Status:** 2026-12-02 — fourteen parity fixes are shipped and hardware-verified
([§5](#5-what-is-already-fixed-2026-08-24), [§5.4](#54-which-test-answers-which-row)), the briefing
fix is built ([§6](#6-the-second-shared-fix-compose-the-briefing-from-what-was-applied)), both the
annotation check ([§4.1](#41-what-shipped-instead-the-census-as-an-annotation)) and the setup
census ([§4.2](#42-what-was-built-2026-10-05-and-what-it-found)) are built, and the two remaining
silent drops ([BP-D38](#BP-D38), [BP-D39](#BP-D39)) are settled and built (2026-12-02, designer
decisions reversible by the owner). Ready to graduate to `docs/reference/`.

> **In short.** yolo has three backends (`podman`, Apple Container, and `macos-user`), and every
> difference between them used to be an unchecked `if rt == …` branch. A four-setup census over
> every config key and pack contribution kind — using a six-state vocabulary where *achieved by a
> different mechanism* (`HonoredBy`) is first-class — makes silent backend drops unrepresentable.

**Start at [§3](#3-the-dispositions--the-most-important-section)** — the dispositions. A boolean
"does this backend support X" cannot express *achieved, but by a different mechanism*, which is
what half this audit turned out to be.

**Needs your ruling:** None. ([BP-D38](#BP-D38) and [BP-D39](#BP-D39) are settled and built as
designer decisions that the owner may overturn.)

**Reads with:** [`macos-user-nix-and-features.md`](../reference/macos-user-nix-and-features.md)
(that backend's own inert-feature inventory, which this generalises),
[`host-render-target.md`](host-render-target.md) (`render.FieldSet` — the same idea one notch
over, and the template [§4](#4-the-proposal--a-backend-census-sibling-to-renderfieldset) copies),
[`macos.md`](../../userguide/guides/macos.md) (the user-facing consequence).

---

## 1. The verdict

**Build the census ([§4](#4-the-proposal--a-backend-census-sibling-to-renderfieldset)), and
compose the briefing from what was applied
([§6](#6-the-second-shared-fix-compose-the-briefing-from-what-was-applied)) first** — both are
built (`28ddea11` and [§4.2](#42-what-was-built-2026-10-05-and-what-it-found)), and the two
remaining silent drops are settled and built ([BP-D38](#BP-D38), [BP-D39](#BP-D39);
[§4.3](#43-settled-silent-drop-fixes-bp-d38-bp-d39)).

Three claims, argued below:

1. **This is one defect class, not twenty-one bugs.** Every instance has the same shape and
   the same cause: backend differences are expressed as scattered conditionals, and no
   artifact says what a backend owes. The count moved from seventeen to twenty-one *after*
   the sweep ended, when a class test written for three known instances failed on a fourth
   ([§5.2](#52-the-rule-that-had-no-home)) — which is the argument in miniature: the sweep found what it looked for, and the
   invariant found what nobody had.
2. **A census makes the SILENT half unrepresentable** — but only the silent half. It cannot
   catch a mechanism that emits an argv the backend then fails to execute, which is exactly
   what the two most serious findings were.
3. **The expensive part is already done.** The census's ~35 non-trivial cells are decided;
   the sweep's per-finding reasoning is the cell text.

---

## 2. What exists today, stated precisely

```mermaid
flowchart TD
    Run["Run() — config, runtime resolution, pack staging, launch flags"]
    Run -->|"rt == macos-user"| MU["MacosUserRun — internal/macosuser<br/>SBPL sandbox, dscl, sandbox-exec"]
    Run --> RC["runContainer"]
    RC --> AB{"rt == container?"}
    AB -->|yes| AC["appleContainerBaseMounts<br/>one wsState bind at /home/agent"]
    AB -->|no| PM["podmanBaseMounts<br/>:ro GlobalHome + per-workspace overlays"]
```

Two structural facts do all the damage:

**F1. `macos-user` returns before `runContainer`.** Anything living there is absent unless
`internal/macosuser` rebuilds it. That is not a bug in itself — it is how a non-container
backend must work — but nothing lists what was left behind. Pack staging (B-0), the
config-change approval gate, launch flags and the inert-loophole report have each been
hoisted above the dispatch *after* being found missing, one at a time, by a human noticing.

**F2. Apple Container shares the pipeline but not the mount model.** It binds all of
`wsState` at `/home/agent` in one mount (a device-count workaround) instead of podman's
`:ro` GlobalHome base plus per-workspace overlays. That single bind silently *satisfies*
some mechanisms and silently *defeats* others, and the difference is not obvious from the
call site — which is precisely why #39 shipped.

> [!IMPORTANT]
> **The tell that separates them, and the sentence I wish had been in the code:** ask which
> SIDE of the podman mount the argv reads from. `wsState` → the AC bind already covers it.
> `paths.GlobalHome()` → it does not, because that is a different directory and no bind on
> that backend reaches it. `appleContainerBaseMounts` had reasoned this out correctly for
> per-workspace dirs and never asked the question about the machine-wide ones.
>
> ⚠ **Ask the same of every `-e` that carries a path** — that is issue #44, and it is the
> harder half, because a `-v` puts both sides of the question on one line and an `-e` puts
> the container side on one line and the host side nowhere. `YOLO_PACK_ROOT` named a tree the
> podman path bind-mounts and the AC path never materialized, so the entrypoint resolved an
> absolute path into an empty directory and rendered zero pack surfaces, silently. An env var
> holding a container path is a mount the argv does not show you; the fix (`d6e7684f`) was to
> put the tree on the side the single AC bind already reaches. Every `-e` whose value starts
> with `/` is one of these until someone has asked.
---

## 3. The dispositions — the most important section

A mechanism on a backend is in exactly one of these states. **Three is not enough**, and the
last two were added by the thing that had to use the vocabulary rather than describe it — see
below.

| Disposition | Meaning | Example |
| :--- | :--- | :--- |
| **Honored** | works, by the same mechanism | `network.ports` on Apple Container |
| **HonoredBy** | works, by a *different* mechanism — which must be named | pack `state` scope:workspace on AC: the single wsState bind already puts it in the per-workspace tier |
| **Warned** | absent, and the launch says so | `cache_relocations` on Apple Container |
| **Dropped** | absent, silently, **and deliberately so** | [§5.1](#51-confirmed-drops-i-deliberately-did-not-warn-about)'s rows — `resources.pids_limit` and `ephemeral_storage` on AC |
| **Refused** | **the launch** refuses and names the key | a pack `mount` or `mounts` entry under a home on macos-user (`DP-D15`), `network.forward_host_ports` on AC ([BP-D20](#BP-D20)) |
| **NotApplicable** | the capability question does not arise on the other backends | `canNest(rt)` is a fact about podman-in-podman, not a gap in Apple Container |

> [!WARNING]
> **`Refused` is about the LAUNCH, and [§5.2](#52-the-rule-that-had-no-home) uses the word for something else.** There, *"refuse
> rather than downgrade"* refuses the **mount** and prints a skip line — which is a `Warned`
> cell, not a `Refused` one. `Refused` is reserved for setups that stop the launch rather than
> proceed without a key they never tolerated ([§4.2](#42-what-was-built-2026-10-05-and-what-it-found), [§7](#7-what-this-does-not-propose)).

**Why the last two exist.** `Dropped` and `NotApplicable` are not refinements of the original
four; they are what the first *executable* census
(`internal/cli/run/backendparity_test.go`, which requires every runtime-identity branch in the
run pipeline to carry a disposition) could not express without them. The four above classify a
mechanism **a user asked for**, and every one of those is in one of four states. A code SITE is
a smaller thing, and many sites answer no user-facing question at all. Without the two, both
would have to be spelled `Honored` — and `Honored` would then mean two different things, which
is the exact defect `HonoredBy` exists to prevent one level up.

**`HonoredBy` is the load-bearing one.** Of 42 candidate silent drops, **11 were refuted**
— every one because the backend reached the same outcome another way. A boolean census
would have flagged all eleven as gaps, and a census that cries wolf eleven times out of
forty-two gets switched off in a week.

> [!WARNING]
> **The `HonoredBy` reason is not documentation, it is the check.** "Apple Container mounts
> wsState whole, so declared writable dirs are already writable" is *true* and was *also*
> the reasoning that hid #39 — because the same sentence is false for the machine-wide
> tier and nobody re-asked it per tier. A `HonoredBy` cell must name the mechanism, so the
> next reader can ask whether that mechanism covers *their* case rather than inheriting a
> conclusion.

---

## 4. The proposal — a backend census, sibling to `render.FieldSet`

`render.FieldSet` already does this **per notch** (jail / guest / host): a kind absent from
the set produces a refusal that names it, *"rather than a silent skip — the silent skip is
the failure mode G3 shipped, a backend rendering zero surfaces every launch with nothing in
the output to say so"* (`internal/render/fieldset.go`). That is this bug, described a year
early, one axis over.

It must be a **sibling, not an extension**: `FieldSet` is deliberately platform-blind
(`internal/render/confinement.go` says so, and warns that adding a platform re-opens D2).

**Shape.** A new leaf package both `run` and `macosuser` can import, mapping
`(setup, vocab) → Cell{Disposition, Reason}`. A setup is one of the four the user guide's
[per-setup page](../../userguide/reference/settings-per-setup.md) already uses: podman on Linux,
podman on a Mac, Apple Container and macos-user (ruled 2026-10-05, [OQ-BP-1](#decision-ledger)). The
vocabulary is the union of two **already-closed** sets:

- `packdecl.KnownKinds()` — closed, and already exhaustiveness-tested by
  `TestDisclosureClassifiesEveryKnownKind`.
- `config.knownTopLevelConfigKeys` — the nearest precedent is `internal/config/inherit.go`,
  which already maintains a per-key classification table *with a drift test*. Extend that
  shape rather than inventing one.

**Two call sites, both of which already exist** and are already the "what will this launch
not do for you" surface: the macos-user notice block in `run.go`, and the
`cache_relocations` skip in `appleContainerBaseMounts`. The ~15 warn strings the sweep
produced become census data instead of fifteen scattered `if`s. **A third reader, by the
ruling:** the per-setup page is checked against the table, or generated from it, so a cell the
code and the guide disagree on fails a test instead of waiting to be read.

**Cost, honestly.** 4 setups × (15 kinds + ~30 keys) ≈ 180 cells, of which only ~35 are
non-`Honored` and need prose. The *deciding* is the expensive part and the sweep already did
it. Call it 2–3 days including the exhaustiveness test.

**What the census would NOT cover — four things, and they are why it is not a silver bullet:**

1. **Correctness of an honored mechanism.** `reads-host` on AC *did* emit an argv; the
   census would mark it Honored and be wrong, because the backend cannot execute that argv.
   A census prevents SILENT; it cannot prevent WRONG. **The two most serious findings in the
   whole sweep were this shape.**
2. **Sub-mechanism drops inside an honored parent** — `resources.pids_limit` on AC while
   memory and cpus are emitted; `network.ports` honored but its DNAT fixup podman-only. The
   vocabulary is per-key; these are per-sub-key.
3. **Anything needing a Mac.** Whether Apple Container *drops* or *errors* on a single-file
   bind is unknowable from here, and it decides whether [§5](#5-what-is-already-fixed-2026-08-24)'s two P0 fixes were preventing
   silent loss or a useless error message.
4. **The affirmative lies** — [§6](#6-the-second-shared-fix-compose-the-briefing-from-what-was-applied).

### 4.1 What shipped instead: the census as an annotation

**2026-09-14 (`180c7cf1`).** No `Cell`, no `Disposition` type, no leaf package — and the
enforcement this section asks for exists anyway. `internal/cli/run/backendparity_test.go` scans
`internal/cli/run` for every line that branches on the runtime's identity and requires each one
to carry a trailing `// parity: <Disposition> — <reason>` drawn from
[§3](#3-the-dispositions--the-most-important-section)'s six, or to be counted in a written-down
`parityBacklog` as NOT YET CLASSIFIED. A new undeclared branch fails the test, naming its file,
its line and what to write. It is the census
[§3](#3-the-dispositions--the-most-important-section) already credits with driving `Dropped` and
`NotApplicable` into that vocabulary; this sub-section is where its relationship to the proposal
above is stated.

**What it changes about [§4](#4-the-proposal--a-backend-census-sibling-to-renderfieldset)'s
proposal.** The keying is different in the way that decides the cost: the shipped census is per
CODE SITE, enumerated out of the tree, so only the CARVE-OUTS are maintained — where
[§4](#4-the-proposal--a-backend-census-sibling-to-renderfieldset) proposes a table per
`(backend, config key or pack kind)` that a human keeps in step with the code.

**What it does NOT deliver, which is why [OQ-BP-1](#decision-ledger) was ruled on 2026-10-05 to build the
table as well.** It cannot see a
divergence with **no branch** (issue #39 was an ABSENT mount, and an absent thing has no line to
mark), it marks a branch that is DECLARED AND WRONG as classified (#44's site is declared), it
ignores forks on `o.IsMacOS` / `runtime.GOOS` / a capability probe, and its scope is
`internal/cli/run` only — `internal/cli/check`, `internal/prune`, `internal/runtime` and
`internal/image` all branch on the runtime and are outside it. The test's own header says all
four; in one sentence, it makes an UNCLASSIFIED branch impossible, not a WRONG one — which is
residue 1 of this section, unmoved.

### 4.2 What was built (2026-10-05), and what it found

**Built.** [`internal/setupcensus`](../../internal/setupcensus/census.go) is the census: every live
top-level config key and every pack contribution kind has a [§3](#3-the-dispositions--the-most-important-section)
disposition and a reason for each of the four setups, the reason naming the code path that
produces the disposition ([BP-D16](#BP-D16)). A sub-mechanism that parts from its key on some
setup has cells of its own, an *aspect* ([BP-D17](#BP-D17)), which is how
`resources.pids_limit` on Apple Container gets the `Dropped` the key as a whole does not have.
What enforces it:

- **The gap gate** ([`census_test.go`](../../internal/setupcensus/census_test.go)): every key in
  `config.TopLevelConfigKeys()` and every kind in `packdecl.KnownKinds()` has a cell on every
  setup, the census classifies nothing the schema lacks, every cell has a reason, and a
  `HonoredBy` or `Warned` reason names code. Shown on 2026-10-05 by adding one key to
  `knownTopLevelConfigKeys`, and separately one kind to packdecl's `footprints`, with no other
  change: each failed the build, naming the key or kind and the four setups it lacked.
- **The guide check** ([`guide_test.go`](../../internal/setupcensus/guide_test.go),
  [BP-D18](#BP-D18)): the per-setup page is read table by table and each row the census names must
  give the census's answer; a silent or refusing answer on a setup other than podman on Linux
  must be a census cell of its own; and no page of the user guide may repeat a claim the census
  contradicts.
- **The notice block reads it** ([BP-D19](#BP-D19)): a `Warned` cell on macos-user holds the
  line its launch prints, and the printers read it at run time — the macos-user arm's in `run.go`,
  the orchestrator's, and the darwin boot's — as does Apple Container's `cache_relocations` skip
  in `appleContainerBaseMounts`, [§4](#4-the-proposal--a-backend-census-sibling-to-renderfieldset)'s
  second call site. Each printer's call site is driven by its package's tests.
- **The citations**: every `function (file.go)` a reason cites is checked against the tree
  ([`citations_test.go`](../../internal/setupcensus/citations_test.go)).
- **One vocabulary**: a `// parity:` marker accepts exactly the census's six words
  (`TestParityMarkersSpeakTheCensusVocabulary`).

**What it found**, building it against the code and the guide:

- **The guide was wrong in several places, all corrected.** `network.ports` on Apple Container
  was described as not working, which the 2026-10-03 run ([§5.4](#54-which-test-answers-which-row))
  contradicts: in its cell, three footnotes and the "dev server" row of the per-setup page, and on
  the getting-started, networking and macOS pages. `network.forward_host_ports` on macos-user
  warns for every entry, not only a remap. The pack `loophole` row gave none of the page's own
  answers on Apple Container and macos-user. Pack `files` on Apple Container is a read-only bind
  for a tree and a writable copy only for a single file. `mcp_servers.requires_env` on macos-user
  is not a silent drop: the darwin boot runs the same per-agent gate as the container boot,
  reading the per-agent env files the launch writes into the workspace sidecar, and names every
  server it leaves out. The page also gained an "Other keys" section for keys it had previously
  omitted (`setup`/`setups` now replace the retired `runtime` and `confinement` keys,
  [`named-setups.md`](named-setups.md)).
- **`Refused` has members** across the live schema: a pack `mount` and a `mounts` entry under a
  home folder on macos-user (`DP-D15`); an unbuildable `packages` entry on every setup;
  `network.forward_host_ports` on Apple Container ([BP-D20](#BP-D20)), where `container run` 1.1.0
  had previously failed naming a socket ([§4](#4-the-proposal--a-backend-census-sibling-to-renderfieldset)'s
  residue 1) and the launch now refuses before anything starts; a written `network.mode` the
  setup's technology cannot hold ([SU-R5](named-setups.md#SU-R5): `host` on Apple Container,
  `bridge` on macos-user); and `resource_groups` on non-Linux setups
  ([`OQ-RG1`](resource-groups.md#decision-ledger)).
- **Silent drops nobody ruled**: the initial census recorded five `Dropped` cells as "not a ruled
  decline". Four have since been resolved by builds: the `workspace_readonly` config lock is a
  Seatbelt write deny (`workspaceReadonlyRels`), `programs.autoprune` is relayed to the darwin
  bootstrap ([NC-D71](../plans/notch-convergence.md#NC-D71)), a written `network.mode: "bridge"`
  on macos-user is refused ([SU-R5](named-setups.md#SU-R5)), and a home-root `host_files` file
  (`~/.npmrc`) is linked per workspace by `WithHostFileRedirects`
  ([`macos-user-home-tiers.md` HT-D9](../reference/macos-user-home-tiers.md#ht-d9)). The two
  remaining silent drops — `network.mode: "host"` on podman on a Mac and a `host_files`
  destination in a new top-level folder (`~/.aws/config`) on the shared macOS sandbox account —
  are now built ([BP-D38](#BP-D38), [BP-D39](#BP-D39);
  [§4.3](#43-settled-silent-drop-fixes-bp-d38-bp-d39)), and `internal/setupcensus/configkeys.go`
  is updated for both.
- **Left as found**: a user provider at `localhost` adds an implicit forward, which on Apple
  Container takes the same `--publish-socket` path the key did and is not refused. This is read
  from the code (`mergeHostForwards`, `forwardHostPortsArgs`) and not measured.
- A cell the code could not settle says "unverified" in its reason and what would settle it.

### 4.3 Settled silent-drop fixes (`BP-D38`, `BP-D39`)

Both remaining silent drops from [§4.2](#42-what-was-built-2026-10-05-and-what-it-found) are
settled and **built (2026-12-02, designer decisions reversible by the owner)**:

1. **`network.mode: "host"` on podman on a Mac ([BP-D38](#BP-D38), settling [OQ-BP6](#OQ-BP6)) —
   warn, stop treating it as sharing the Mac's network namespace, and correct the briefing.**
   - **Trigger:** a non-sealed `podman` launch on macOS (`IsMacOS && rt == "podman"`) whose
     resolved network mode is `"host"` (from `network.mode = "host"` or `--network host`).
   - **Container argv:** `--net=host` stays emitted to Podman Machine's Linux VM (`appliedNetMode`
     still answers `"host"`, so `network.ports`, `network.forward_host_ports`, and the
     `route_localnet` sysctl stay withheld as podman requires under `--net=host`), keeping shared
     Linux/macOS configs launchable.
   - **Launch warning:** printed once at launch (not suppressible, per [OQ-BP-3](#decision-ledger)
     / [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)), read from `setupcensus` (`network.mode_host` moves from `Dropped` to `Warned`
     with a `Notice` on `PodmanMac`, per [BP-D19](#BP-D19)). The line states that `--net=host`
     applies to the Podman Machine Linux VM rather than the Mac, and names the next step
     (`--setup seatbelt-self` to share the Mac's network, or `yolo config unset network.mode` when
     bridge mode suffices).
   - **Shared-network boundary:** `sharesLauncherNetns` returns `false` for `podman` on macOS even
     when `netMode == "host"`, because the container joins the Linux VM's network namespace rather
     than the Mac launcher's. Consequently, loopback-TLS daemons advertise the host-gateway name
     (or OrbStack's host name) instead of `127.0.0.1`, `YOLO_HOST_LOOPBACK` stays `unknown`
     instead of `shared` (so the in-jail witness does not spuriously refuse the launch for a
     shared-network boundary it never crossed), and neither `noteSharedNetwork` nor
     `briefingProfile` emits `render.SharedNetworkFact`.
   - **Briefing:** when `v.netMode == "host"` on macOS podman, `networkTopic` states that host
     networking shares the Podman Machine VM's network stack rather than the Mac's (`localhost` /
     `127.0.0.1` is the VM's loopback; reach the Mac via the host gateway), and omits the
     Mac-loopback claim.
   - **Census and guide:** `network.mode_host` on `PodmanMac` in `internal/setupcensus` is
     `Warned` (read by `notePodmanMacHostNetwork` in `internal/cli/run/sharednetwork.go`),
     `userguide/reference/settings-per-setup.md` is updated to match, and
     `TestPodmanMacHostModeDoesNotShareMacNetns` pins the argv, launch warning, shared-network
     boundary, and briefing.

2. **New top-level `host_files` folders on `seatbelt-yolo-account` ([BP-D39](#BP-D39), settling
   [OQ-BP7](#OQ-BP7)) — link each top-level folder per workspace into the workspace sidecar.**
   - **Scope:** applies when `DarwinHomeLayout` has a workspace sidecar (`Sidecar != ""`, i.e.,
     `seatbelt-yolo-account`; install captures have no sidecar and are unchanged).
   - **Pure decision:** for every resolved `host_files` entry whose
     `entry.StagingFor(packs) == config.HostFileStagingWritableDir` (a file under a new top-level
     folder such as `~/.aws/config` or `~/a/b/c.conf`, or a directory entry such as `~/mydir`,
     outside `.config`, `.cache`, `.local`, `go`, `.npm-global`, and every selected pack's
     writable and shared dirs), take its first home-relative path segment `<top>`, deduplicate and
     sort, and add a workspace-tier link `/Users/_yolojail/<top>` →
     `<sidecar>/writable-home/<top>` (creating `<sidecar>/writable-home/<top>` in `Dirs` first,
     under the same `linkedSidecarPaths` check that guards `Links`). Keeping the backing under
     `<sidecar>/writable-home/` matches podman's backing layout and cannot collide with core or
     pack sidecar directories (`config`, `yolo-bin`, `claude`, …).
   - **Existing state and failure path:** no silent migration or deletion ([`OQ-HT2`](../reference/macos-user-home-tiers.md#oq-ht2)). If
     `/Users/_yolojail/<top>` already exists as a real directory (or non-matching file) from an
     earlier launch, refuse the launch naming the path and giving the narrow one-command remedy
     (`sudo rm -rf /Users/_yolojail/<top>`), matching how `HostFileRedirects` handles a real
     home-root file (`occupiedLayoutError`).
   - **Census and guide:** `internal/setupcensus/configkeys.go`'s `host_files` `MacosUser` cell
     cites `WithHostFileRedirects` (covering both `HT-D9` home-root file redirects and
     `HostFileDirLinks` top-level folder links; the redundant `home_root_destination` aspect is
     dropped per `TestAnAspectDiffersFromItsParent`), `userguide/reference/settings-per-setup.md`
     is aligned, and `TestWithHostFileDirLinksPerWorkspace` pins the links, sidecar symlink guard,
     and narrow `sudo rm` / `sudo rm -rf` refusal.

---

## 5. What is already fixed (2026-08-24)

| # | Defect | Backend | Fix | Commit |
| :--- | :--- | :--- | :--- | :--- |
| 1 | Pack machine-wide `state` dirs never mounted — cross-jail credential sharing degraded to per-workspace | AC | mount from GlobalHome | `3e2cde0c` |
| 2 | …and the fix shadows the stranded copy | AC | copy-if-missing rescue | `db2e096c` |
| 3 | `reads-host` grants never crossed, while the launch asserted they did | AC | materialize + `YOLO_CTX_ROOT` | `e3c995b6` |
| 4 | `host_files` file sources MASKED by an empty 0o444 file | AC | same seam | `c22e25b5` |
| 5 | Pack `launch` flags never applied | macos-user | hoist above the dispatch | `dc1349a6` |
| 6 | Inert loopholes never reported | macos-user | second call site | `35448719` |
| 7 | Config-declared loopholes never reported | AC + macos-user | report both sources | `6a53a2a3` |
| 8 | Briefing advertised loopholes that never started | AC + macos-user | backend gate | `a639394d` |
| 9 | `resources`, `cache_relocations`, machine-wide workspace state | macos-user | warn; `cache_relocations` delivered by link + Seatbelt rules since 2026-10-05 ([`cache-relocation.md`](../plans/cache-relocation.md#macos-user-a-link-plus-seatbelt-rules)) | `8ab03d2e` |
| 10 | Explicit `network.mode: host` silently worse than the default | AC | warn | `8ab03d2e` |
| 11 | Pack `mount` grants land WRITABLE — a `:ro` the backend ignored, on a grant a human approved as read-only | AC | refuse + reason | `0d7e8f58` ⚠ [§5.3](#53-the-premise-under-defects-11-and-13-was-measured-and-inverted) |
| 12 | …and a single-FILE pack `mount` cannot arrive at all, silently | AC | same seam | `0d7e8f58` |
| 13 | Host nvim config bound `:ro` into `/ctx` — same writable-grant defect, found by the class test rather than the sweep | AC | refuse + reason | `0d7e8f58` ⚠ [§5.3](#53-the-premise-under-defects-11-and-13-was-measured-and-inverted) |
| 14 | Pack `reads-host` renders from DEFAULTS and `host_files` sources are dropped from the wire — both silent | macos-user | warn | `4402e33a` |

### 5.2 The rule that had no home

Defects 11–13 are one defect told three times, and the cause is worth stating because it is
the smallest possible version of the whole argument for [§4](#4-the-proposal--a-backend-census-sibling-to-renderfieldset).

The rule they all needed already existed. It was `ctxMountsUnsafe := rt == "container"` — **a
local variable inside `assemble.go`'s config-`mounts` loop**. That is a perfectly good place
to put a rule you believe has one call site. It is a bad place to put one that turns out to
have four, and nothing about the arrival of the second emitter (the pack `mount` kind, whose
argv is character-for-character the same shape) made anyone look at the first.

So the rule is now `roBindsUnsupported` in `internal/cli/run/backendcaps.go`, with its
evidence and its verdict attached: **refuse rather than downgrade**, because there is no
read-only bind to fall back to, and handing over a writable one on the backend a user chose
*for* isolation is not a degradation anyone consented to.

`mount` is the one host grant with no relocation available, which is why it is refused where
`reads-host` and `host_files` were fixed. Those two materialize a copy into `.yolo-ctx`
because their reader is the ENTRYPOINT, which `YOLO_CTX_ROOT` can redirect. A `mount`'s
reader is the AGENT, following the `/ctx` path its own briefing names — there is nowhere else
to put it.

> [!WARNING]
> **A backend capability predicate is only worth extracting when at least two call sites must
> agree on it.** `backendcaps.go` is not an invitation to hoist every `rt ==` check; a
> single-site one is still fine at its site. The test for whether a rule belongs there is
> whether a second emitter of the same argv could plausibly appear — and for `:ro` binds
> sourced from the user's home, four already had.

**The parity test** (`e8ba7d16`) pins the narrow invariant the census would generalise:
every mount whose host side is under the machine-wide store and whose container side nests
below `/home/agent` must be emitted by both container backends. A **diff of the two
backends' own argvs**, not an expected list — the failure mode is an *absent* mount, and
absence is invisible to a list you also forgot to update.

**Its sibling** (`0d7e8f58`, `hosthometier_test.go`) pins the class behind defects 11–13 the
same way: on Apple Container, no bind may have its source under the user's real host home.
Two escapes are permitted — materialize a copy, or refuse with a reason — and the third
option, emitting the bind and trusting a suffix the backend ignored, is the one every
instance of the defect took. It earned its place on the first run: written for the two
`mount` defects, it immediately failed on a third I had not found.

### 5.3 The premise under defects 11 and 13 was measured, and inverted

**Measured 2026-09-14** — macOS 26.5 arm64, `container` 1.1.0, on the first self-hosted runner
this project has ever had: *"MEASURED: Apple Container HONORED a `:ro` bind."*

Defects 11 and 13 refused a mount because Apple Container was believed to accept `-v src:dest:ro`
and ignore the suffix ([apple/container#889](https://github.com/apple/container/issues/889), last
observed on 0.12.3). That belief was written into this document and into four Go files, and
`roBindsUnsupported` is now **version-gated** (`acROBindsFloor = "1.1.0"`): honored at or above the
floor, still refused below it, and **still refused when the version cannot be read at all**, because
the safe error costs a feature and the unsafe one hands an agent write access to a directory the
user granted read-only.

> [!WARNING]
> **The lesson is about this document's method, not about Apple.** [§4](#4-the-proposal--a-backend-census-sibling-to-renderfieldset)'s residue 1 says a census
> *"prevents SILENT; it cannot prevent WRONG"* — and this is residue 1 arriving in the one place
> nobody was watching for it. Every cell resting on #889 was **correctly classified and factually
> wrong**, for seven months, because the classification was inherited from an upstream issue number
> rather than measured. `TestAppleContainerIgnoresReadOnlyBinds` existed the whole time and had
> **never once executed** — its runtime probe could not speak that CLI, so it skipped every run, and
> a test that only ever skips is indistinguishable from a test that passes.
>
> ⚠ **The same shape was live a second time, and the same run measured it.** [apple/container#1089](https://github.com/apple/container/issues/1089) — *a single-file bind cannot arrive* —
> was cited the same way and drove the `acMaterialize` copies plus the `/dev/null` shadow skip.
> It is **refuted on `container` 1.1.0** (measured 2026-09-14, `TestAppleContainerBindsASingleFile`
> in [`applecontainer_test.go`](../../integration/applecontainer_test.go); `run.acMaterialize`'s
> comment in `helpers.go` records it): a regular-file bind arrives. The copies are **kept by
> choice**, because a copy needs no version floor
> ([`macos.md`](../../userguide/guides/macos.md)'s Apple Container table says the same to users). The
> `/dev/null` shadow skip is a different fault — the bind arrives but reads `ENXIO` — and stands.

---

### 5.1 Confirmed drops I deliberately did NOT warn about

Some of the twenty-one are real and left silent on purpose, because warning about a drop whose
absence is the correct outcome trains the reader to skip the ones that matter
([OQ-BP-3](#decision-ledger)).

| Mechanism | Backend | Why no warning |
| :--- | :--- | :--- |
| `resources.pids_limit` | AC | memory and cpus ARE emitted; a per-sub-key warning inside an honored parent is exactly the noise [§4](#4-the-proposal--a-backend-census-sibling-to-renderfieldset)'s residue 2 describes |
| `ephemeral_storage` | AC | Scratch is always `--tmpfs` there. Recorded as the repo's own position in `config_ref.txt` and unverified on hardware |

Four entries that once sat in this table are no longer silent drops: config `mounts` on Apple
Container uses the shared `roBindsUnsupported` gate ([§5.2](#52-the-rule-that-had-no-home));
pack `env` on macos-user is delivered and withholds loophole-bound variables by name
([`loophole-packaging.md` LP-D1](loophole-packaging.md#LP-D1)); `gpu` and `kvm` on macos-user
are `Warned` (`noteMacosUserPlatformGaps` in `internal/cli/run/loopholeinert.go`); and
`confinement` is retired ([`named-setups.md`](named-setups.md)).

Both remaining rows sit in the census as [§3](#3-the-dispositions--the-most-important-section)'s
`Dropped` with their reasons attached — a table can hold quiet rows where a launch cannot hold
quiet lines.

> [!NOTE]
> **When [§5](#5-what-is-already-fixed-2026-08-24) was written, none of these fixes had run on a
> Mac** — each was unit-tested and mutation-checked only. That changed in mid-September: the
> `macos-user` job ([`macos-user.yml`](../../.github/workflows/macos-user.yml), 2026-09-12) and
> the Apple Container parity job
> ([`apple-container.yml`](../../.github/workflows/apple-container.yml), 2026-09-14) run on
> hardware, and the second one's first run overturned two of this doc's premises
> ([§5.3](#53-the-premise-under-defects-11-and-13-was-measured-and-inverted)). Read a row here as
> verified on hardware only where a named integration test says so. AGENTS.md's nested-jail
> carve-out still applies with extra force — podman-in-podman cannot exercise either backend.
>
> ⚠ **"Four ran green on 2026-09-14" meant four Apple Container TESTS, not four of these
> fixes.** The job's first subset (`d9f76b40`) was `TestAppleContainerJailStarts`,
> `…PackTreeIsReadable`, `…MachineWideTierArrives` and `…IgnoresReadOnlyBinds` (now
> `…HonorsReadOnlyBinds`). Only one of them checks a row of this table, #1. A second checks the
> premise under #11 and #13 ([§5.3](#53-the-premise-under-defects-11-and-13-was-measured-and-inverted)),
> and `…BindsASingleFile`, added the same day, refuted #12's premise. None of the macos-user
> rows had a test.

### 5.4 Which test answers which row

As of 2026-09-25, every row now has a named hardware test or a
stated reason for having none. The tests landed together, all of them UNRUN.

| # | Hardware test | Shape | Workflow |
| :--- | :--- | :--- | :--- |
| 1 | `TestAppleContainerMachineWideTierArrives` | check, green since 2026-09-14 | `apple-container.yml` |
| 2 | `TestAppleContainerRescuesAStrandedSharedDir` | experiment | `apple-container.yml` |
| 3 | `TestAppleContainerReadsHostGrantArrives` | experiment | `apple-container.yml` |
| 4 | `TestAppleContainerHostFilesSourceArrivesUnmasked` | experiment | `apple-container.yml` |
| 5 | none: pinned at argv level on Linux, and an argv is the whole of the fix | — | — |
| 6 | `TestMacosUserReportsOnlyPlatformInertLoopholes` | check | `macos-user.yml` |
| 7 | `TestMacosUserStartsAConfigDeclaredLoophole` (macos-user half; the AC half is a launch line) | check | `macos-user.yml` |
| 8 | `TestAppleContainerBriefingAdvertisesNoLoopholes` | experiment | `apple-container.yml` |
| 9 | `TestMacosUserSaysResourcesAndRelocationsAreIgnored` | check | `macos-user.yml` |
| 10 | `TestAppleContainerExplicitHostModeKeepsPublishedPorts` | experiment | `apple-container.yml` |
| 11, 13 | `TestAppleContainerHonorsReadOnlyBinds`: the refusal became the `acROBindsFloor` version gate ([§5.3](#53-the-premise-under-defects-11-and-13-was-measured-and-inverted)) | check | `apple-container.yml` |
| 12 | `TestAppleContainerBindsASingleFile`: the premise was refuted | check | `apple-container.yml` |
| 14 | `TestMacosUserDeliversHostBytesByCopy` | check | `macos-user.yml` |

"Experiment" here uses `TestAppleContainerReachesHostLoopback`'s rule. Both answers pass, and
only a run that fails to conduct the experiment is red. Each test logs one
`AC-PARITY #<n> VERDICT: HOLDS` or `… DOES NOT HOLD` line with its evidence
([`applecontainerparity_test.go`](../../integration/applecontainerparity_test.go)). The Apple
Container rows are experiments because that file's header allows a new test there only after it
has passed on the Mac. The macos-user rows are REAL ASSERTIONS
([`macosuserparity_test.go`](../../integration/macosuserparity_test.go)), each one a claim a
comment or launch line already makes. Three of those four (#6, #7, #14) were REWRITTEN after
2026-08-24, so each asserts today's behavior, not the original fix. So a red there is a defect or
a stale claim, and the failure message names the comment to read.

**The macos-user rows have run (2026-09-30).** `macos-user.yml` run 36719581090, at `8f7468dd`,
passed all four: `TestMacosUserReportsOnlyPlatformInertLoopholes` (#6),
`TestMacosUserStartsAConfigDeclaredLoophole` (#7),
`TestMacosUserSaysResourcesAndRelocationsAreIgnored` (#9) and
`TestMacosUserDeliversHostBytesByCopy` (#14). The run itself failed on an unrelated test,
`TestMacosUserOpensTheAWSDoorwayOutsideTheSandbox`.

**First Mac run of the experiments, 2026-09-25** (`apple-container.yml` run 36170072271,
`container` 1.1.0): #2, #4 and #8 **HOLD**. #3's `DOES NOT HOLD` is **not a measurement of #3**.
The runner runs as the maintainer's account, and the test's isolated home re-links the machine's
`~/.local/share/yolo-jail`. So the Mac's real host-render mark (`host-provenance/`) labeled the
test's hand-written `settings.json` as yolo's own render, and the surface composed without it by
design. The cause is inferred from the log's shape: the copy was present under `YOLO_CTX_ROOT`.
The test now hides that mark, and fails as "NOTHING WOULD BE MEASURED" if the mark still shows, so
#3 waits on the next Mac run. #10's `DOES NOT HOLD` is **unresolved rather than a defect found**.
Every dial to the host port, in both modes, connected and then got EOF: the forwarder accepted,
and nothing answered behind it. yolo's `-p` argv is right. The probe could not tell Apple's
forwarder from a test fault, because its one `socat TCP-LISTEN` binds IPv4 only, while Apple's
`--publish` examples all bind `::`, and it never checked the server was alive. It now publishes an
IPv4-only and a dual-stack listener, with the jail's own view of both, so the next run names the
cause:
- only dual-stack answers: an in-jail server must bind `::` on this backend, which the user guide
  then says;
- neither answers but the jail reaches itself: Apple's forwarder is at fault;
- a listener is dead: the test is at fault.

**The second Mac run, 2026-09-25** (run 36186125172 at `bd240b73`), took the middle arm. Both
listeners were alive, held LISTEN sockets, and answered the jail on its own vmnet address
(`192.168.64.x`). Every Mac dial to `127.0.0.1:<host port>` was **refused** in both modes, where
the first run had seen "connected, then EOF". So the family is not the cause and nothing listens
on the Mac's loopback. The probe now also dials the container's vmnet address directly, the
published port on the vmnet gateway and on `[::1]`, and records `container inspect`. That
separates three causes: Apple never bound the port, Apple bound it on another address, or the
vmnet path itself is down. #3 **HOLDS** on the same run, which confirms its isolation fix.

**The third Mac run, 2026-09-25** (run 36190500657 at `5e462de4`), found faults on both sides.
- The published port is bound on the vmnet gateway (`192.168.64.1`), not on `127.0.0.1`: a
  connection there is accepted and then **reset**, while loopback and `[::1]` refuse.
- The Mac cannot reach the container's own address at all: dials to `192.168.64.x` fail with
  **"no route to host"**, although the jail reaches that address itself.

A forwarder that cannot reach its container resets exactly like that.

**The "no route to host" is macOS Local Network privacy, measured on the runner's Mac the same
day** (macOS 26.5, `container` 1.1.0 from Homebrew). Local Network privacy is Apple's per-process
gate on connections to hosts on the Mac's local networks
([TN3179](https://developer.apple.com/documentation/technotes/tn3179-understanding-local-network-privacy)):
a process it has not granted gets `EHOSTUNREACH` before any packet leaves the Mac. Apple's own
platform binaries and root processes are exempt. The measurement was hand dials, each target
tried from both kinds of binary:

| Target | Apple binaries (`/usr/bin/nc`, `/usr/bin/python3`) | Non-Apple binaries (an ad-hoc-signed Go dialer, Homebrew and pyenv `python3`) |
|---|---|---|
| a container, `192.168.64.3` | reached: port 22 connects, a closed port refuses | `no route to host` on every port |
| other hosts on the Mac's LAN, `192.168.1.12` and `.14` | reached: refused or timed out | `no route to host` |
| the Mac's own vmnet address `192.168.64.1`, and the LAN gateway | reached | reached |

`route -n get 192.168.64.3` names `bridge100` and `ping` answers throughout, so the route exists.
The block is per BINARY, not per session. An interactive tmux shell was denied exactly as a
launchd job shaped like the runner's service was, so the earlier guess that only a
non-interactive service is affected was wrong. It also covers the whole LAN, not only the vmnet
subnet. The runner's nix daemon reaches the builder because it runs as root.

Apple's forwarder is in the same class. Every Homebrew `container` helper
(`container-apiserver`, `container-runtime-linux`, `container-network-vmnet`) is ad-hoc signed,
meaning signed with no developer identity, and runs as a user LaunchAgent. So the forwarder can
accept on `192.168.64.1`, its own address, and is then denied the dial to the container. That
matches the accept-then-reset. This part is **inferred from the pattern**: the unified log holds
nothing from the helpers for the run's window, and no published-port container was dialed by
hand.

Two things remain open. First, the loopback refusal is not evidence that nothing listens there.
The fourth Mac run (run 36193230191 at `74d830f2`) shows `container inspect` publishing both
ports with `hostAddress 0.0.0.0`, and `lsof` showing the `container` process listening on
`*:<port>` (IPv4), which includes `127.0.0.1`. That run's probe kept only each listener's last
error, and its last loopback dials land after the jail has exited, so the recorded `refused` is
the probe's own artifact. Whether loopback also resets while the jail runs is unmeasured.
`[::1]` is genuinely refused, because the listener is IPv4 only. Second, it is **unverified**
that granting the permission makes #10 hold. A grant is keyed to a binary's code signature, so an
ad-hoc-signed helper's grant may not survive a `brew upgrade`, and a background helper may never
raise a prompt. Apple's Developer-ID-signed release package may behave differently. The next step
is a grant in System Settings → Privacy & Security → Local Network, or that package on the
runner, then a #10 rerun. Until then #10 measures the runner's Local Network permissions, not
yolo.

**Since 2026-09-26 the probe records what that rerun needs.** The change is unit-tested on Linux
and unrun on the Mac.
- **Every dial, not the last one.** Each dial keeps its time, the kind of answer, and the jail's
  phase when it started (`acListenerResult`). The kinds are refused, no route to host, accepted
  then reset, accepted then EOF, and a few rarer ones. The phases are before the jail reported
  listening, while it ran, and after its script ended. The jail marks each boundary by writing a
  file into the shared workspace: the first once both servers have had a second to bind, the
  second as its script's last act. Each target's record is run-length encoded, so a run prints
  lines such as "while the jail ran: 12× accepted, then reset" and "after the jail's script
  ended: 3× refused". That answers the loopback question above. One peer can show as two kinds:
  a peer that resets as soon as it accepts, as the gateway did, is recorded as "accepted, then
  reset" or as "reset during connect", depending only on whether its reset lands before the
  dialing process has read its connect's result. A run of such dials can therefore split between
  the two. That is measured on a Linux loopback and unmeasured on the Mac. No verdict keys on
  either kind (`acKindConnReset`).
- **Local Network privacy, named in the verdict.** When no dial to the container's own address
  reaches it, at least one fails `EHOSTUNREACH`, and `route -n get` shows a live route, the
  evidence opens with a diagnosis naming Local Network privacy and the fix: a Local Network grant
  for the runner and the container helpers, or Apple's signed package (`acLocalNetworkFinding`).
  A live route here is one that is flagged `UP` and not `GATEWAY`, meaning directly attached, as
  `bridge100` is for the vmnet subnet. A route through a gateway does not count, because a Mac
  with a default route has one for every address. The diagnosis speaks for the test process, the
  one binary whose dials are recorded; that the helpers are denied stays inferred. If neither mode
  reached the Mac, the verdict line points to the diagnosis instead of naming `-p` itself as the
  finding (`acPortVerdict`). If a published port did answer, the diagnosis says the denial is the
  test process's own and does not decide #10. That is the likely shape of a run where the helpers
  are granted and the `go test` binary is not. Both verdicts still pass.

**#10 holds (2026-10-03).** `apple-container.yml` run 37133569003, at `5ca9b7485` (`container`
1.1.0, macOS 26.5), logged `AC-PARITY #10 VERDICT: HOLDS — a published port answers the Mac under
an explicit network.mode: host exactly as under the default`. In both modes, both listeners
answered the Mac on `127.0.0.1:<host port>` about six seconds into the launch, after a run of
refusals while the jail started, so the IPv4-only listener is reached and the address family is
not what blocked a published port. The Mac also reached the container's own vmnet
address on its first dial, which failed `no route to host` on every run from 2026-09-25 to
2026-09-28. The published port on the vmnet gateway still accepted and then read EOF, and `[::1]`
still refused, since the forwarder listens on IPv4 only. What changed on the runner Mac in
between is not recorded; the [runner reference](../reference/mac-actions-runner.md) asks
the maintainer. On the same run every other Apple Container row held or passed as well: #2, #3,
#4 and #8 HOLD, and the checks for rows #1, #11, #12 and #13 pass.

### 5.5 The container-to-host probe, every run since 2026-09-15

`TestAppleContainerReachesHostLoopback`
([`applecontainer_test.go`](../../integration/applecontainer_test.go)) asks whether an Apple
Container container can reach a program listening on the Mac. It is the measurement
[OQ-BP-4](#decision-ledger) waited on, and every line it logs starts `AC-HOST-REACH`. The test
process binds three listeners: `127.0.0.1`, the address yolo's host services bind; `0.0.0.0`;
and the vmnet gateway `192.168.64.1`. A container then dials each at five candidate addresses.
A listener answers only after the container sends a request line, so a dial counts only if bytes
cross.

**Measured 2026-10-03** (`apple-container.yml` run 37133569003 at `5ca9b7485`, `container`
1.1.0, macOS 26.5):

| The container dials | `127.0.0.1` listener | `0.0.0.0` listener | `192.168.64.1` listener |
| :--- | :--- | :--- | :--- |
| `host.containers.internal`, `host.docker.internal`, `gateway.docker.internal` | name does not resolve | name does not resolve | name does not resolve |
| `127.0.0.1`, the container's own loopback | refused | refused | refused |
| `192.168.64.1` | refused | connects, then carries nothing; no accept reached the listener | connects, then carries nothing; the listener accepted `192.168.64.96`, then read `socket is not connected` |

**Every run since 2026-09-15 says the same.** The first ten runs to conduct the probe, earlier on
2026-09-15, logged other verdicts, and those were faults in the probe, fixed by `4b8f4bec9` and
`a1e5d08ff`. After that, all 126 runs that conducted it, through 2026-10-03, logged
`THE HOST IS NOT USABLE FROM A CONTAINER` on `container` 1.1.0. That count was read on 2026-10-03,
through the GitHub API, from the job log of every `apple-container.yml` run that still has one. The
one that does not, run 36751182007, stopped while loading the image, before its tests, by the
API's step list. The `192.168.64.1` listener accepted a peer and then read
`socket is not connected` in every run. The `0.0.0.0` listener did the same in 116 runs and saw no
accept in 10.

**The two shapes are probably one fault** (INFERRED). The test reads "no accept" as Apple's own
network answering the dial. A simpler reading also fits. Go's `Accept` silently retries a
connection that died while it waited to be accepted (`ECONNABORTED`, in Go's `internal/poll`), so
the same teardown, landing a moment earlier, leaves no trace at the listener.

**Local Network privacy is not the cause, on this evidence.** It is the obvious suspect, because it
most likely broke published ports (#10 in [§5.4](#54-which-test-answers-which-row), where that is
inferred from the dial pattern rather than measured on the forwarder): upstream,
[apple/container#1702](https://github.com/apple/container/issues/1702) and
[#2067](https://github.com/apple/container/issues/2067) were both closed once the reporter granted
Local Network access to Apple Container's port forwarder. Three things argue against it here:

- **Apple says accepting needs no permission.**
  [TN3179](https://developer.apple.com/documentation/technotes/tn3179-understanding-local-network-privacy),
  read 2026-10-03, lists *"Listening for and accepting incoming TCP connections"* as needing no
  local network access; outgoing traffic does. The Mac side of this probe only listens and accepts.
- **The container's traffic is not a Mac program's** (INFERRED from the peer address). The
  listener saw `192.168.64.96` as the peer: an address on the containers' subnet, one past the
  first container's `192.168.64.95`, so very likely the dialing container's own. The 2026-09-16
  hand pass saw a container's own address the same way. So the packets reached the Mac's network
  stack directly, not through a Mac helper program that the permission could block.
- **The test process's own dials changed and the result did not** (MEASURED). The same `go test`
  process also dials a container's own address, in #10's probe. Every run that made that dial,
  from the first on 2026-09-25 to 2026-09-28, failed with `no route to host` (`EHOSTUNREACH`),
  Local Network privacy's signature. On 2026-10-03 it connected on the first try. This probe's
  verdict was identical in both. The 2026-09-16 hand pass agrees
  ([setup-support-gaps.md §5.1](../plans/setup-support-gaps.md#51-what-is-now-measured), rows 6
  and 7): a dial from the Mac to a container's own address returned data, while a host listener
  accepted a container's connection and broke the pipe on its first write.

So the fix [§5.4](#54-which-test-answers-which-row) named for #10, a Local Network grant or Apple's
signed package, concerns published ports, not this probe. What tears the connection down is
unknown. One unmeasured candidate is the macOS application firewall, which screens incoming
connections per program and treats Apple's own programs differently from an ad-hoc-signed test
binary (INFERRED).
`/usr/libexec/ApplicationFirewall/socketfilterfw --getglobalstate` reads its state.

**An interactive user very likely sees the same** (INFERRED). TN3179 grants local network access
automatically, with no prompt, to command-line tools run from Terminal or over SSH, and to their
child processes. A detached process can fall outside that, which may be why the tmux shell was
denied on 2026-09-25; [§5.4](#54-which-test-answers-which-row) does not record why. Neither
matters here: the Mac side only accepts, which needs no access, and the verdict did not move when
the test process's access did. Nobody has run the probe from Terminal.

**The probe never tried Apple's documented route** (read from Apple's 1.1.0 docs and source).
`sudo container system dns create <domain> --localhost <IPv4>` makes containers resolve `<domain>`
to that address, and adds a packet-filter rule that redirects it to the Mac's `127.0.0.1`
(`rdr inet from any to <IPv4> -> 127.0.0.1`, in the `com.apple.container` anchor). That reaches a
listener on `127.0.0.1`, which is what yolo binds. Apple's own caveats: it needs `sudo`, the rule is
removed on a restart, and it disables Private Relay. Before 1.5.0, released 2026-09-29, creating or
deleting such a domain also reloads the whole packet-filter ruleset and cuts the containers'
internet access ([apple/container#2256](https://github.com/apple/container/pull/2256)). So the
verdict covers the five candidates above, not every route.

**What it means for loopholes on Apple Container today** (read from the code at `36cfa0e3c`):

- **One shipped service needs the Mac from an Apple Container jail: OpenAI authentication.**
  `loopholeAllow` starts only `openai-auth-broker` there. It also starts Claude's broker when the
  launch delivers Claude's credential view, which is a file that nothing in the jail dials. `codex`,
  `pi` and `opencode` dial the OpenAI service for a ChatGPT subscription login. So does Claude's
  `codex` profile, through the wire bridge's Codex route.
- **That service is unreachable twice over, before the teardown matters.** Its daemon binds
  `127.0.0.1`, so a container's dial to its port at `192.168.64.1` is refused. And it advertises
  `host.containers.internal`, because `advertiseHostFor` has no Apple Container arm, and that name
  does not resolve there.
- **No launch is refused for it.** Apple Container's host-loopback disposition is `unknown`, which
  the in-jail witness [never escalates](../reference/loopback-tls-reachability.md#what-may-escalate).
  The launch prints `backendInertReason`'s line for every pack loophole, and no shipped loophole
  besides the two above starts there.

So the skip stays. If Apple's route works, using it is design work, not a flag: an Apple Container
arm in `advertiseHostFor` that publishes a `--localhost` domain, plus a `sudo` step the user runs.

**The measurement that settles it.** Run it on the runner Mac, from Terminal, with no yolo
involved:

```console
$ /usr/bin/python3 -m http.server 8000 --bind 127.0.0.1 &
$ /usr/bin/python3 -m http.server 8001 --bind 192.168.64.1 &
$ sudo container system dns create host.container.internal --localhost 203.0.113.113
$ container run --rm alpine/curl curl http://host.container.internal:8000
$ container run --rm alpine/curl curl http://192.168.64.1:8001
$ sudo container system dns delete host.container.internal
```

The first dial is Apple's own documented example. Apple's `/usr/bin/python3` was not blocked by
Local Network privacy on this Mac on 2026-09-25 ([§5.4](#54-which-test-answers-which-row)), and the
application firewall allows Apple's built-in programs by default (INFERRED). Each outcome names its
next step:

- **Both dials print a directory listing:** the teardown belongs to the CI test process or its
  runner, not to Apple Container, and an interactive user can reach the Mac. Next, rerun the
  probe's listener as Apple's `python3` under the runner to find which gate the test binary hits.
- **Only the first does:** Apple's route works, and the `192.168.64.1` teardown is the runtime's.
  Next, design the `--localhost` arm for `advertiseHostFor`.
- **Only the second does:** the Mac is reachable over vmnet, so the CI teardown is the test
  process's as in the first case, and Apple's redirect is what fails. Next, check that the rule
  loaded with `sudo pfctl -a com.apple.container -s nat`, then take the first case's next step.
- **Neither does:** this release carries nothing from a container to the Mac, for anyone. Next,
  rerun on 1.5.0, then report it upstream with these commands.

On 1.1.0, the two `dns` steps can cut the containers' internet access
([apple/container#1241](https://github.com/apple/container/issues/1241)). Upgrading the runner to
1.5.0 first avoids that, and re-measures this probe on the newer release: no release note from
1.2.0 to 1.5.0 names a fix for it.

---

## 6. The second shared fix: compose the briefing from what was APPLIED

Smaller than the census, and it kills a sub-class the census cannot touch.

`refreshJailBriefings` took the runtime and **discarded it** — `_ = rt` — while every
`BriefingInput` field was read straight from the config map. So the briefing describes what
was *configured*, not what was *applied*, and on a non-podman backend it says things that
are false:

- `network.mode: host` → *"localhost resolves directly to the host"* where no `--net` was
  emitted;
- `resources` → *"kernel-enforced"* where the flag was never passed;
- loopholes → a section headed *"host capabilities wired into this jail"* listing daemons
  that never started.

All three are fixed (`a639394d` and `28ddea11`): `appliedNetMode` and `appliedResourceLimits`
live in `internal/cli/run/backendcaps.go`, wired through `assemble.go` and `prepare.go`, so the
briefing renders what the launch actually emits rather than the raw config. The context-mount list
is decided per entry by the same functions the argv uses (`internal/cli/run/ctxmounts.go`), and on
macos-user by that backend's own decider
([`context-mounts.md` CX-D20](../reference/context-mounts.md#CX-D20)).

**Why this outranked the census in sequencing:** an absent capability is a jail that is
missing something. A false briefing is a jail that **told the agent something untrue**, and
an agent plans around it.

---

## 7. What this does NOT propose

- **Not a refusal of tolerated keys.** No backend should start refusing a config key it has
  always tolerated. A shared config is legitimately used on a Linux box and a Mac — the reasoning
  `internal/config/inherit.go` applies to platform-varying keys. `Refused` holds only setups that
  never honored the key ([§4.2](#42-what-was-built-2026-10-05-and-what-it-found)).
- **Not per-workspace homes on macos-user.** `HOME` stays `/Users/_yolojail`; the
  per-workspace tier arrives as SYMLINKS out of it into `<workspace>/.yolo/home`
  ([`../reference/macos-user-home-tiers.md`](../reference/macos-user-home-tiers.md), [`OQ-HT4`](../reference/macos-user-home-tiers.md#oq-ht4)).
  ⚠ The reason stated here before — that the single home *is* that backend's
  shared-credentials mechanism — is **retracted**: the mechanism is the `shared_credentials`
  hook, identical on every backend, and the home supplied only the backing of the directory
  a pack declared at `scope: machine`. The refusal stands on parity instead, which is this
  document's own argument: no other backend puts a project's state under the account home.
- **Not enforcing `resources` on macos-user through rlimits.** `RLIMIT_AS` is not what
  `--memory` means and `RLIMIT_NPROC` is per-user, so it would collide across concurrent
  sessions on the shared account. A cap a user believes in but that does not hold is worse
  than a documented absence. Three keys ship by other mechanisms, each disclosed as what it is:
  `io` as the process disk policy ([`io-priority.md` IO-D13](io-priority.md#11-decision-ledger)),
  `cpus` cooperatively and `memory` by a sampled guard
  ([`declaration-parity.md` DP-I8, DP-I9](declaration-parity.md#decision-ledger));
  `pids_limit` is still warned ([OQ-DP10](declaration-parity.md#OQ-DP10)).
- **Not reimplementing volumes, cgroups, or mount namespaces** on backends that lack them.
  The goal is that a setting stops lying, not that every backend grows every feature.
- **Not a doc.** [`macos-user-nix-and-features.md`](../reference/macos-user-nix-and-features.md)'s matrix should eventually be *generated*
  from the census rather than maintained beside it — it has already drifted once.

---

## Open Questions

None. Every filed question is settled in the [Decision Ledger](#decision-ledger)
([OQ-BP6](#OQ-BP6) / [BP-D38](#BP-D38) and [OQ-BP7](#OQ-BP7) / [BP-D39](#BP-D39) are settled as
designer decisions that the owner may overturn).

---

## Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="BP-D39"></a><a id="OQ-BP7"></a>BP-D39 ([OQ-BP7](#OQ-BP7)) | *Designer decision (2026-12-02, reversible by the owner; **built 2026-12-02**).* **Option B — link each new top-level `host_files` folder per workspace on `seatbelt-yolo-account` (`/Users/_yolojail/<top>` → `<sidecar>/writable-home/<top>`).** For every resolved `host_files` entry with `StagingFor(packs) == HostFileStagingWritableDir`, `DarwinHomeLayout` links its first home-relative segment into `<sidecar>/writable-home/<top>` (creating the sidecar dir first under `linkedSidecarPaths`, deduplicated and sorted); an occupied real directory at `/Users/_yolojail/<top>` from an earlier launch refuses with the narrow `sudo rm -rf` remedy rather than migrating or overwriting ([`OQ-HT2`](../reference/macos-user-home-tiers.md#oq-ht2)). Also updates `setupcensus`'s stale `host_files` `MacosUser` cell (covering both `HT-D9` home-root files and top-level folders). Rejected alternatives: **A** (warn at launch while still overwriting across workspaces — acceptable only as a stopgap, leaves cross-workspace clobbering live) and **C** (keep silent — one workspace silently overwriting another's file is the defect this doc exists to eliminate). Numbered after `pack-binaries.md` (`BP-D21`–`BP-D32`) and [`scoped-broker-policy.md`](./scoped-broker-policy.md) (`BP-D1`–`BP-D37`) so `BP-D` IDs stay unique across `docs/` | 2026-12-02 | [§4.3](#43-settled-silent-drop-fixes-bp-d38-bp-d39) | ✅ |
| <a id="BP-D38"></a><a id="OQ-BP6"></a>BP-D38 ([OQ-BP6](#OQ-BP6)) | *Designer decision (2026-12-02, reversible by the owner; **built 2026-12-02**).* **Option A — warn at launch, stop treating `network.mode: "host"` on podman on a Mac as sharing the Mac's network namespace, and correct the briefing.** `--net=host` stays emitted to the Podman Machine Linux VM so shared Linux/macOS configs keep launching; a census-backed `Warned` notice names `network.mode`, states it applies to the VM rather than the Mac, and gives the next steps (`--setup seatbelt-self`, `yolo config unset network.mode`); `sharesLauncherNetns` returns `false` on macOS podman so daemons advertise the host gateway, `YOLO_HOST_LOOPBACK` stays `unknown` (preventing spurious reachability refusals), and `SharedNetworkFact` is not printed; `networkTopic` states that `localhost` is the VM's loopback rather than the Mac's. Rejected alternatives: **B** (refuse the launch — breaks Linux/macOS portability for shared project configs when podman on a Mac does hold host mode inside its VM) and **C** (keep silent — leaves the agent briefing false and the witness prone to spurious refusals) | 2026-12-02 | [§4.3](#43-settled-silent-drop-fixes-bp-d38-bp-d39) | ✅ |
| <a id="BP-D20"></a>BP-D20 | *Implementation decision.* **`network.forward_host_ports` on Apple Container refuses the launch, naming the key, before anything starts.** The census found the cell fitted none of [§3](#3-the-dispositions--the-most-important-section)'s six: the argv carried `--publish-socket`, the host-side socat had already made the socket it names, and `container run` 1.1.0 then failed the launch naming that socket (measured 2026-09-16), [§4](#4-the-proposal--a-backend-census-sibling-to-renderfieldset)'s residue 1. There is no forward to deliver there: the backend carries no container-to-Mac traffic ([§5.5](#55-the-container-to-host-probe-every-run-since-2026-09-15)) and the flag forwards the other way. So `appleContainerForwardRefusal` (`internal/cli/run/hostports.go`) refuses after argv assembly and before the keeper, which starts socat, naming the key, each entry and `--setup podman-self`, and the cell is `Refused` as [§3](#3-the-dispositions--the-most-important-section) defines it. A refusal rather than a warning and a launch without the forward: the user's outcome is unchanged (the launch never started), and [§7](#7-what-this-does-not-propose)'s objection is to refusing a key a backend has tolerated, which this backend never did. A localhost provider's implicit forward is not this key and is not refused ([§4.2](#42-what-was-built-2026-10-05-and-what-it-found)) | 2026-10-05 | [§4.2](#42-what-was-built-2026-10-05-and-what-it-found) | ✅ |
| <a id="BP-D19"></a>BP-D19 | *Implementation decision.* **The macos-user notice block reads the census at run time: a `Warned` cell holds the line its launch prints.** [OQ-BP-1](#decision-ledger)'s answer says the block reads the table. A cell's `Reason` is written for a maintainer, so the user's words are a second field, `Notice`: a headline, then the entries the printer names from the config, then the rest, and `By`, the printer that reads it. Each printer calls `setupcensus.Warning(setup, path)` for its line: on macos-user, `noteMacosUserPlatformGaps`, `noteMacosUserPortKeys` and `noteMacosUserHostByteGaps` in the arm, `buildPlan` in the orchestrator and the darwin boot's `mcp_presets_declined` step; on Apple Container, `appleContainerBaseMounts`' `cache_relocations` skip, [§4](#4-the-proposal--a-backend-census-sibling-to-renderfieldset)'s second call site. Every config key or aspect `Warned` on macos-user holds a notice, or leans on its parent's line where that line names it (`resources.pids_limit`); a pack kind's line names the pack's own item (a fork's program, an extension), which the table cannot hold, so `program.patches` and `files.patches` are routed to their printers by test instead. The census's test parses each printer and requires the read, so a printer keeping its own copy of the words fails, and each package's tests drive every notice it owns through the call site, `Run()` for the arm and `RunMacosUser`'s dry run for the orchestrator. Built the first time as a test-only pin, which overrode the ruled clause; rebuilt the same day as the ruling reads | 2026-10-05 | [§4.2](#42-what-was-built-2026-10-05-and-what-it-found) | ✅ |
| <a id="BP-D18"></a>BP-D18 | *Implementation decision.* **The user guide's per-setup page is checked against the census, not generated from it.** The page is written for a user, at a finer grain than the census (a row per version floor and per network mode), with footnotes and capability rows that no code table should own; generating it would move user prose into Go and make every guide edit a code change. [`guide_test.go`](../../internal/setupcensus/guide_test.go) reads every table with a column per setup and checks: each row label an entry names starts exactly one row; each named row's cells give the census's disposition among their own answers ("works", "absent, warns", "absent, silent", "refuses", "n/a"), where one cell may give several, as "works on 1.1.0+; older: absent, warns" does; every row starting with a live key or kind is named by some entry; every key's OWN entry claims a row that names it, so an aspect's row never vouches for its parent; and a kind whose own entry claims none works on all four setups, which is what the pack section's sentence claims. It is lenient about the qualifications a user needs and strict about a contradicting answer, and the leniency has a limit: a silent or refusing answer on a setup other than podman on Linux, the reference, must be a census cell on that row — the entry's own or an aspect's — unless the cell gives it below a version floor or for a value clipped to a VM's size. Prose cannot be read cell by cell, so a claim the census has contradicted is listed once (`contradictedClaims`) and may not reappear on any page of the guide | 2026-10-05 | [§4.2](#42-what-was-built-2026-10-05-and-what-it-found) | ✅ |
| <a id="BP-D17"></a>BP-D17 | *Implementation decision.* **Aspects: a sub-mechanism gets cells of its own only where it parts from its key.** [§4](#4-the-proposal--a-backend-census-sibling-to-renderfieldset)'s residue 2 is that a per-key vocabulary cannot say `resources.pids_limit` is dropped on Apple Container while the key is honored. An *aspect*, a term coined for this census, is a named sub-mechanism of one key or kind (`resources.pids_limit`, `network.ports`, `program.patches`) with four cells of its own. The parent's cell is the key as a whole; a test refuses an aspect that matches its parent on every setup, and one nested inside another | 2026-10-05 | [§4.2](#42-what-was-built-2026-10-05-and-what-it-found) | ✅ |
| <a id="BP-D16"></a>BP-D16 | *Implementation decision.* **The census is a leaf package in render's census shape.** [`internal/setupcensus`](../../internal/setupcensus/census.go) gives each live config key and pack kind four cells, one per setup, each a [§3](#3-the-dispositions--the-most-important-section) disposition and a reason naming the code path. It copies `render.hostConfigKeys`' shape, the host notch's census (one entry per key with a disposition and a reason, total over the schema by test, with phantom and reason tests), rather than extending `render.FieldSet`, which is platform-blind on purpose. The host notch keeps its census in render: this one covers a jail on each setup, render's covers `yolo host`. The vocabulary is [§3](#3-the-dispositions--the-most-important-section)'s six, and a `// parity:` marker accepts the same six by test. BP-D1 to BP-D15 are [pack-binaries.md](../reference/pack-binaries.md#why-its-this-way)'s (graduated from the broker-as-a-pack design), so this document's decisions start at 16, and that document's later ones start at 21 | 2026-10-05 | [§4.2](#42-what-was-built-2026-10-05-and-what-it-found) | ✅ |
| OQ-BP-1 | **Ruled in review, as leaned (A): build the census table in code** (the owner's answer: *"A"*). Every config key and pack contribution kind gets a [§3](#3-the-dispositions--the-most-important-section) disposition and a reason for each of podman on Linux, podman on a Mac, Apple Container and macos-user; a test fails on a missing entry; [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md) is checked against the table or generated from it, and the macos-user notice block reads it. The annotation check ([§4.1](#41-what-shipped-instead-the-census-as-an-annotation)) stays. Built 2026-10-05: [§4.2](#42-what-was-built-2026-10-05-and-what-it-found), [BP-D16](#BP-D16)–[BP-D20](#BP-D20) | 2026-10-05 | [§4](#4-the-proposal--a-backend-census-sibling-to-renderfieldset), [§4.2](#42-what-was-built-2026-10-05-and-what-it-found) | ✅ |
| OQ-BP-3 | **No: a `Warned` line is never suppressible.** Answered by a standing ruling this question predates, [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) (2026-09-11): *"No quiet flag for the launch, ever"*. The reference states the rule as *"A launch has no quiet mode, and no flag may be added that could acquire one. The compression above is the whole density control"*, and `TestTheLaunchHasNoQuietFlag` enforces it. A per-key switch is a quiet mode for the line it hides, so it is refused too. The leaning's *"add the suppression when someone asks"* goes. What remains when the lines grow is compression: one line, with the list in `launch.log`, as the boot catalog was compressed | 2026-09-11, recorded 2026-09-30 | [`report-tiers.md`](../reference/report-tiers.md#the-launch-stream) | ✅ |
| OQ-BP-5 | **An ACE — a fifth candidate, and the mode never widens.** ANSWERED BY CODE one day after being opened: `6d118252` starts the `openai-auth-broker` on the macos-user arm and `macosuser.BuildRunPlan` stages `macosuser.EndpointGrantCommands` for its endpoint file — two `chmod +a` entries, `user:` and not `group:`, granting `read,readattr,readextattr,readsecurity` on the file and `search` on its 0700 directory. The file stays **0600 and the publisher's**, so the two-readers-two-uids objection dissolves instead of being traded off: `yolo check`'s probe is unaffected and there is no second copy to leak or sweep. (b) — publish twice — was the leaning and is not what shipped; the ACE is the minimal form of (a) with (a)'s actual defect removed, since it names one uid rather than a group containing the host user. (c) survives as the shape to grow into, for the part an ACE cannot fix: the sandbox account can read that service's token, because dialling the service is the capability being granted. ⚠ **Never executed** — `chmod +a` is macOS-only, so this is argv verified by unit test and nothing more; a wrong right-set fails closed, as a jail that cannot reach its own broker | 2026-09-15 | `internal/macosuser/runplan.go`, `internal/macosuser/macosuser.go` | ✅ |
| OQ-BP-4 | **The reason is STALE; the goal is loopholes as fully as possible on EVERY backend** (maintainer's direction). The blanket skip is justified in `loopholeinert.go` by *"no socket bind-mount there"*, and that is true of almost nothing shipped: **four of six shipped loopholes declare `transport: loopback-tls`** — `claude-oauth-broker`, `host-processes`, `journal`, `serial` — which reach the host over the NETWORK and learn their endpoint from a 0600 file in a bind-mounted DIRECTORY, which Apple Container mounts fine. The other two (`audio`, `cgroup-delegate`) declare `transport: none`, so there is no socket to mount for them either. The socket-era reason survives for **zero** of the six. ⚠ **macos-user's reason is different and only half wrong:** *"a native process already reaches the host directly, so the whole mechanism is bypassed"* answers REACHABILITY and is silent on SERIALIZATION — the broker exists to serialise refreshes of a single-use OAuth token across concurrent jails, which reaching the host directly does not do, so that race is live on macos-user too. **The real limits are per-LOOPHOLE, not per-backend:** `--add-host` is unsupported on AC (apple/container#673), which blocks an *intercepting* loophole only; `cgroup-delegate` is Linux + cgroup-v2 and AF_UNIX + SO_PEERCRED, hence NotApplicable on both macOS backends; `audio`'s sockets do not exist on macOS. **Sequencing is part of the ruling:** whether an AC container reaches a host loopback listener is the one thing no Linux test can answer, and it must be MEASURED before the skip is lifted — the in-jail reachability witness is FATAL, so enabling an unreachable service converts a working AC launch into a refusing one. ⚠ **MEASURED 2026-09-15, AND THE ANSWER INVERTS THIS FOR APPLE CONTAINER: the skip is CONFIRMED, for a reason nobody had.** On `container` 1.1.0 a container→host connection completes its TCP handshake and then carries nothing — two mechanisms alternating on the same address: *TEARDOWN* (the host reads `ENOTCONN` on a socket `Accept()` had just returned) and *PHANTOM* (the container reports CONNECTED to a port the test holds bound while no accept ever happens, so the runtime's NAT answered it). **No bind address helps** — `bridge` and `wildcard` connect and die exactly like `127.0.0.1`, and `host.containers.internal` does not resolve there at all. Verified with **no yolo in the path** (a `python3` listener holding the connection open reads `Broken pipe`; a bare `container run … /dev/tcp` prints CONNECTED then instant EOF), and BOUNDED in the same session so it is not the larger claim: container→internet WORKS, Mac→container WORKS, container→Mac does not. `TestAppleContainerReachesHostLoopback` records it as a passing measurement. Every run through 2026-10-03 says the same; the run history, why Local Network privacy is not the cause, and Apple's documented `--localhost` route, which the probe never tried, are in [§5.5](#55-the-container-to-host-probe-every-run-since-2026-09-15). **So the ruling's direction stands and its consequence for THIS backend is: do not split.** The old reason (*"no socket bind-mount there"*) was still wrong, and the true one is narrower and testable — it will expire with an upstream release, which is why the test's positive branches are already written. **macos-user is untouched by this**: a native process is not a container, so none of it applies there, and [OQ-BP-5](#decision-ledger) remains the live path. Original sequencing, kept as the record: measure first, then split. ⚠ **The two backends have DIFFERENT blockers and only one is a measurement** (established 2026-09-14): **AC** waits on the reachability probe (`TestAppleContainerReachesHostLoopback`, unrun). **macos-user does NOT** — `sharesLauncherNetns` already returns true for it (`paths.NativeRuntimes`), the jail is a native process on the host so `127.0.0.1` IS the host loopback, and the Seatbelt profile is `(allow default)`, which permits network. Its blocker is a CREDENTIAL-BOUNDARY decision instead: `svcendpoint.Publish` writes the endpoint file **0600**, and `DialLocal` documents the property that mode buys — *"it reads the same 0600 file as the same uid that published it"*. On podman and AC the jail is root in a container with that file bind-mounted; on macos-user it runs as `_yolojail`, **a different uid from the human who published it**, so a 0600 file is unreadable and there is no mount to reshape. The token in that file is the whole reason for the mode, so widening it, adding a group, or copying it per jail is a decision about the credential boundary and not a hoist. **Whoever builds the macos-user half rules that first** — and they did, one day later: [OQ-BP-5](#decision-ledger) is answered by an ACE (the row above), and the macos-user half was started **one loophole deep** — `openai-auth-broker` alone, through a hardcoded allow-list. ⚠ **Superseded 2026-09-17:** that arm now goes through `startLoopholesDisclosed` like a container launch and starts **every** admitted host daemon, ACL-granting each endpoint; what is inert there is the JAIL half, declined by name ([reference](../reference/macos-user-nix-and-features.md#the-jail-daemons-run-in-the-sandbox)) | 2026-09-14 | [§5.5](#55-the-container-to-host-probe-every-run-since-2026-09-15), [§7](#7-what-this-does-not-propose) | ✅ |
| OQ-BP-2 | **Deliver them, and they are delivered** — ANSWERED BY CODE. The host composes skills + briefings by destination (`buildMacosHomeOverlay`, `internal/cli/run/macoshomeoverlay.go`), the launch stages the tree as `YOLO_DARWIN_HOME_OVERLAY` with a manifest of its destination roots (G36), and the boot copies it over the sandbox home (`InstallHomeOverlay`, `internal/entrypoint/darwin.go`). Disposition moves `Warned` → `HonoredBy`; [§5](#5-what-is-already-fixed-2026-08-24)'s fourteen is unchanged. The session's Seatbelt profile write-protects the copied paths in the workspace sidecar (G14, 2026-09-27, [`macos-user-home-tiers.md`](../reference/macos-user-home-tiers.md#the-staged-skills-and-briefings-are-write-protected-at-the-path-the-kernel-sees)), retiring the writable-copy warning; `InstallHomeOverlay` still warns rather than failing the boot if the staged tree is missing | shipped 2026-09-03 (`ef0282ab`), noticed here 2026-09-09 | `internal/cli/run/macoshomeoverlay.go`, `internal/entrypoint/darwin.go` | ✅ |
