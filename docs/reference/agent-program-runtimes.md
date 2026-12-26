---
status: current
stage: CURRENT
verified: 2026-10-01
verified_commit: d4e435a3
covers:
  - internal/packdecl/nodefloor.go
  - internal/entrypoint/nodefloor.go
  - internal/entrypoint/floorlaunchers.go
  - internal/entrypoint/forklauncher.go
  - internal/entrypoint/shims.go
  - internal/entrypoint/shell.go
  - internal/provision/provision.go
  - internal/cli/run/command.go
  - internal/cli/internal.go
  - internal/macosuser/orchestrator.go
  - internal/macosuser/provision.go
  - packs/pi/pack.json
  - integration/nodefloor_test.go
tags: [packs, programs, mise, node, path-resolution, agent-clis, launchers, provisioning]
summary: "Which Node runs an npm-delivered program. A `program` contribution may declare a Node floor; the launcher generator resolves one absolute interpreter that meets it (the image's node, then the newest satisfying one in the mise store) and execs the program under it, so a workspace's mise pin keeps governing everything except that one process. The provisioning stage installs an interpreter when none satisfies the floor, regenerates the launchers that were written before it, and refuses the launch when nothing satisfies the floor still."
---

# Agent program runtimes — which Node runs an npm-delivered program

**Status:** verified 2026-10-01 against `d4e435a3`. The three gaps a design stub recorded after
the first graduation were closed on 2026-09-30: macos-user starts its stage for a floor the host
cannot show met, a failed `mise install` no longer skips the floor check, and the stage
regenerates the launchers of a floor it met
([Where the refusal did not reach](#where-the-refusal-did-not-reach)). Their decisions,
[`OQ-AR5`](#oq-ar5)–[`OQ-AR7`](#oq-ar7) and [`AR-L3`](#ar-l3)–[`AR-L7`](#ar-l7), moved into
[Why it's this way](#why-its-this-way) on 2026-10-01, when that stub graduated too. **UNMEASURED:** no run of
the shipped behavior on a real workload is recorded. The failure it prevents was measured in a jail
on 2026-09-21. The refusal's launch and the Node 20 pin's launch passed as integration tests on
2026-09-30 in a nested jail, the second with its `pi --version` cell skipped
([What is measured](#what-is-measured)). The macos-user half is [UNVERIFIED](#macos-user-unverified).

A **Node floor** is the minimum Node version a program's own entrypoint needs. A pack declares it
on the `program` contribution that installs the program. When a floor is declared, the
**launcher generator** resolves one absolute Node interpreter that meets it. The generator is the
boot step that writes `~/.yolo/bin/launch/<bin>`. The generated launcher then execs the program
under that interpreter instead of letting the program's `#!/usr/bin/env node` shebang pick one off
`PATH`. The provisioning stage installs an interpreter when nothing satisfies the floor. If one
still does not, the launch **refuses**: the jail does not start.

| Component | Lives in |
| :--- | :--- |
| The `node_floor` field, its validation, the version comparison | `internal/packdecl` (`Contribution.NodeFloor`, `Install.NodeFloor`, `ValidNodeFloor`, `SatisfiesNodeFloor`, `CompareVersions`) |
| Interpreter resolution and the availability report | `internal/entrypoint` (`ResolveNodeForFloor`, `AvailableNodes`, `DescribeAvailableNodes`) |
| The launcher splice | `internal/entrypoint` (`npmAgentLauncher`, `nodeExecPrefix`, `npmLauncherTemplate`; a fork's `sourceAgentLauncherSegments`, `sourceLauncherTemplate`) |
| The eager install and the refusal | `internal/entrypoint` (`GenerateBootstrapScript`, `declaredNodeFloors`, `nodeFloorChecks`) |
| The predicate the bootstrap calls | `yolo internal node-floor-satisfied` (`runNodeFloorSatisfied`, `internal/cli`) |
| The launchers finished once the stage meets a floor | `internal/entrypoint` (`floorlaunchers.go`: `writeFloorPending`, `RegenerateFloorLaunchers`; `npmAgentLauncherSegments`), called as `yolo internal node-floor-launchers` (`runNodeFloorLaunchers`, `internal/cli`) |
| The status that stops the launch | `internal/provision` (`RefusedStatus`, `Script`, and `Stage`, which runs the bootstrap whatever the steps before it did) |
| The two backends' handling of it | `internal/cli/run` (the stage's step order), `internal/macosuser` (`runProvisionStage`; `floorStageFor` and `ProvisionNeeded`, which start the stage for a floor the host cannot show met, over `entrypoint.PackageFloorMeets` and `entrypoint.DeclaredNodeFloorsAt`) |
| The one declaring pack today | `packs/pi/pack.json` |

**Reads with:** [`pack-system.md`](pack-system.md) (the `program` contribution kind),
[`macos-user-provisioning.md`](macos-user-provisioning.md) (the stage, its failure policy, and
the package floor), [`tool-provisioning.md`](tool-provisioning.md) (every
other Node-resolution layer, and why there are several),
[`program-delivery/README.md`](program-delivery/README.md) (the launcher and its evergreen
update), [`mise-node-dynamic-linking.md`](mise-node-dynamic-linking.md) (why the image has one node by
default).

---

## The principle — an agent's interpreter belongs to the pack

Which Node runs a program is the vendor's requirement, and the pack that installs the program is
where yolo learns it. The workspace's `mise.toml` pin is the project's requirement. It governs
bare `node`, `npx`, shebangs, the agent's own shell children and every piece of project tooling,
and nothing here changes that. It stops governing exactly **one process**: the declared program
itself.

Without a floor, the workspace pin decides both, by accident of `PATH` order. A generated npm
launcher ends by exec'ing the npm bin, which is a JavaScript file with a `#!/usr/bin/env node`
shebang. `node` then resolves through `PATH`, where the workspace's
[active mise tools](program-delivery/evergreen-and-updates.md#active-mise-tools) come before `/bin`, so the answer
is the workspace's pin.

**The failure this prevents.** Measured 2026-09-21 against pi 0.86.1: pi's package states
`engines.node: ">=22.19.0"`, and its bundle entry imports `enableCompileCache` from `node:module`
at load time. That export does not exist on the Node 20 line (absent on 20.20.2, present on
22.23.2 and 24.19.0). So a workspace pinning Node 20 made pi fail at `import` with
`SyntaxError: The requested module 'node:module' does not provide an export named
'enableCompileCache'`. That message names a module export. It names no version, no pack and no
pin.

> [!WARNING]
> **npm does not enforce `engines`.** It warns about a mismatch and installs anyway, and the
> launcher never reads the field. That is why an unsatisfiable floor refuses the launch
> ([The refusal](#the-refusal)) rather than falling back silently: a fallback reproduces the
> original silence one layer up, while looking handled.

## The declaration

`node_floor` is an optional field on a `program` contribution, and only there. The schema is
documented in [`pack-system.md`](pack-system.md) and in `packdecl`'s doc comments, which are the
manifest reference. The value is one to three dot-separated non-negative integers, optionally
`v`-prefixed. A prerelease or build suffix is refused, because a floor the comparison cannot
model would silently accept the wrong interpreter. The field is also refused on every other kind,
because only a `program` has an entrypoint to run under an interpreter.

**The value is a minimum** ([`OQ-AR1`](#oq-ar1)). A candidate satisfies it when its version is at
least the floor, compared numerically, part by part. A missing part counts as zero, so `22.19`
means "22.19.0 or newer" and `22` means "22.0.0 or newer". A newer interpreter always satisfies an
older floor, so the image moving to a newer Node needs no manifest edit.

> [!WARNING]
> **Never compare versions as strings.** Lexically `"20.20.2" > "22.19"`, because `'0' < '2'` at
> the second character. A string compare accepts Node 20 against a floor of 22.19, which is
> exactly the failure the floor exists to prevent. `packdecl.CompareVersions` is the one
> comparison, and the shell side reaches it only through `yolo internal node-floor-satisfied`
> rather than reimplementing it.

**The floor is declared, never derived** ([`OQ-AR4`](#oq-ar4)). Core does not read the vendor's
`engines` field, because the package is not installed when `yolo check` runs, so a derived floor
could never be validated.

**It is opt-in per program** ([`AR-L2`](#ar-l2)). A program that declares no floor gets a launcher
**byte-identical** to one generated before the field existed. That is load-bearing, not tidiness:
`opencode-ai` ships a native ELF through the same `via: npm` route, and exec'ing it under `node`
would break it.

The field is projected onto `packdecl.Install` for every `via`, because it describes the
program's entrypoint rather than how the program arrived. Two launchers consume it: the npm
launcher, and the **source launcher** of a fork's program (a `program` delivered `via: "source"`,
built from a pinned source address; [`forked-programs-as-packs.md`](forked-programs-as-packs.md)),
which execs the built program through the same prefix. A native installer's binary is not run
through an interpreter.

## Resolution

The resolver returns one absolute interpreter path for a floor, or nothing. It considers
candidates in this order and takes the first that satisfies:

| # | Candidate | Why it is here |
| :--- | :--- | :--- |
| 1 | **The image's node**, at `/bin/node`, whose version is read from the name of the nix store path it links into (`<hash>-nodejs-slim-24.20.0`), and by a bounded `--version` exec only when that name is not a nixpkgs node's. On macos-user, which has no image, the stand-in is the **package floor's node**: each `node` in an entry of the sandbox's real `PATH` that does not lie under `$HOME`, in `PATH` order (`packageFloorNodes`) | Self-contained, always present, no install, and the node the MCP wrappers already target. It is read at an absolute path, never through `PATH`, because `PATH` would reach the workspace's active mise node first. On macos-user, dropping every entry under the home drops the sandbox's own prefixes, and with them any mise tool directory there, whose node *is* the workspace pin. `imageProbePath` in `internal/entrypoint` applies the same rule when it asks what the launch provides on that backend |
| 2 | **The newest satisfying node in the mise store**, `$MISE_DATA_DIR/installs/node/*` | Already-installed toolchains, resolved offline by path. The store's directory names are versions, so nothing is executed and nothing is fetched |
| 3 | **An interpreter the provisioning stage installs** for this floor. It reaches the floor *check*, and the stage then regenerates the *launcher* to exec it, on the launch that installs it ([below](#a-stage-installed-interpreter-reaches-the-launcher-one-boot-late)) | An interpreter is environment, and the environment is provisioned before the agent runs, never on first use ([`OQ-AR2`](#oq-ar2)) |
| 4 | Nothing satisfies it | **The launch refuses** ([The refusal](#the-refusal)) |

The resolver sees candidates 1 and 2 only. Candidate 3 is not a separate lookup: the stage
installs into the mise store, and the stage's check asks the resolver again afterwards.

<a id="a-stage-installed-interpreter-reaches-the-launcher-one-boot-late"></a>

> [!NOTE]
> **A stage-installed interpreter reaches the launcher on the launch that installs it, because
> the stage finishes the launcher** ([AR-L5](#ar-l5),
> [AR-L6](#ar-l6)). The launcher's interpreter is resolved
> once, when the launcher is generated, and generation is a boot step (`generate_agent_launchers`
> in `internal/entrypoint`'s `boot.go`, and in `darwin.go` on macos-user) that runs *before* the
> provisioning stage. Until 2026-09-30 that left the launch that installed a satisfying node with
> a launcher written as a plain `exec "$REAL_BIN"`, running the program under whatever node `PATH`
> gave it, the failure the floor exists to prevent, until the next boot. Now a launcher whose
> declared floor resolved to nothing at generation leaves a **floor-pending record**, a term this
> doc and the code use for its render split at every place the interpreter goes, plus the floor,
> in `~/.yolo/bin/floor-pending/<bin>`. Once the bootstrap sees the floor met, whether by the
> floor's own install or by the workspace's `mise install` before it, it runs
> `yolo internal node-floor-launchers`, which resolves the floor again and joins the record with
> the interpreter: the next boot's launcher, byte for byte, which
> `TestAStageInstalledNodeReachesTheLauncherOnTheLaunchThatInstalledIt` (`internal/entrypoint`)
> pins. Only a record that exists costs a call, so a launch that installs nothing pays a file
> test per program, and a regeneration that fails is a warning, the one-boot lag being what is
> left. No shipped floor reaches this path today, because candidate 1 satisfies pi's floor on both
> backends (the image's `nodejs_24`, and the package floor's on macos-user); a floor above the
> image's node would.

**Reading the mise store.** mise keeps alias directories beside real version directories (`24`
pointing at `24.19.0`, measured), and a name that parses as a version is treated as that version.
So an alias compares as its own floor and its `bin/node` names the same binary. On a tie, the
more specific spelling wins, because the baked path is read by a human debugging a launcher and
`24.19.0` says more than `24`. A directory whose `bin/node` is missing or not executable is
skipped: mise leaves one behind after a failed or partial install, and baking a path to a binary
that is not there turns a resolution success into an exec failure at the worst moment.

The store is `$MISE_DATA_DIR/installs/node`, falling back to the container's fixed store when the
variable is unset. That matters on macos-user, whose store is under the sandbox home: with a fixed
path, a node the stage had just installed would be invisible to the check that runs right after
it, and every such launch would refuse however the install went.

### Why resolving and installing are split

The generator may resolve (read versions, compare, bake a path) and may **not** install. Two
constraints force that split:

- **Launcher generation also runs on the host, as a dry run, under `yolo check`** (the generator
  list in `internal/cli/check`). A generator that installed would install on an observe verb.
- **Launcher generation runs before the CA bundle is generated** (both are boot steps in
  `internal/entrypoint`, launchers first), so a generator that fetched could not verify TLS.

So the install belongs to the provisioning stage, which already runs `mise install` before the
target command and is the one place that already installs over the network.

> [!WARNING]
> **A mise selector is a prefix, not a floor.** Measured 2026-09-22: `mise install --dry-run
> node@22.19` reports that 22.19.0 would install while 22.20.0 and 22.23.2 are already present,
> and `node@24` would install 24.21.0 with 24.19.0 present. A selector fetches rather than
> accepts, so it must never be used to *accept* an installed interpreter. That is why yolo
> enumerates candidates and compares them itself. The same asymmetry makes a selector exactly
> right for *installing* one, because whatever it fetches satisfies the floor, and that is how
> the bootstrap uses it.

> [!WARNING]
> **Never change `node` for anyone but the declared program.** Prepending the resolved node to
> `PATH`, exporting `MISE_NODE_VERSION`, and wrapping the exec in `mise exec node@X --` all leak
> into every child the agent spawns, so the agent's own `npm test` would stop running under the
> project's node. The resolution result is consumed by one `exec` and nothing else. A global
> mise pin would not help either: yolo owns no default runtime in mise, node being baked into the
> image (the `loadInjectedTools` comment in `internal/entrypoint`), and a global pin loses to the
> workspace layer anyway.

> [!NOTE]
> **The image's node is read from its store path's name, not by running it.** The image identity
> file holds a content hash, and nothing bakes the node version into the image environment, but
> `/bin/node` links to `/nix/store/<hash>-nodejs-slim-<x.y.z>/bin/node`, and a nix store name is
> `<pname>-<version>`. The bounded (2 s) `--version` exec is only the fallback for a node whose
> path is not that shape. It used to be the only read, and on a loaded machine a probe that overran
> its bound read as "no node": the 2026-09-28 macOS nightly rendered a pi launcher with no
> interpreter that way, and the bootstrap's later floor check found the same node and did not
> refuse. The probe is a package-level variable (`imageNodeVersion`) that tests stub. The host-side dry run under `yolo check` does **not** stub it: there the probe reads the
> host's `/bin/node` if it has one, and the store falls back to the container's fixed path. So a
> dry-run launcher reflects the host, not the jail. That is harmless to content validation, and it
> is also why the dry run is not a report of what a floor would resolve to in the jail (that
> report is [not built](#not-built)).

## The launcher

For a program that declares a floor and resolves, the npm launcher's exec gains the resolved
interpreter as an **exec prefix**, a term used in this doc and the code for the shell-quoted
absolute path plus one space, spliced in front of `"$REAL_BIN"`. For a program that declares no
floor, the prefix is empty and the exec line is unchanged byte for byte. The trailing space is
part of the value rather than the template for exactly that reason. `TestNoFloorRendersAByteIdenticalLauncher`
in `internal/entrypoint` holds it.

> [!WARNING]
> **The npm launcher has two exec paths, and both take the prefix.** Besides the main exec there
> is the **re-entry guard**'s. The re-entry guard is the branch taken when `_YOLO_LAUNCHER_ACTIVE`
> already names this binary, meaning the launcher is being re-entered from inside its own
> program. A first build spliced only the main exec, and a re-entrant launch kept running under
> the workspace's node: the exact defect, surviving in the one path nobody looks at. Any test of
> the splice asserts over *every* exec line, never the first match.

The program's **pre-launch refresh** (a pack-declared step the launcher runs just before the
exec, [`pi-extensions.md` §17](pi-extensions.md#17-the-pre-launch-refresh)) also runs
under the same prefix, so a `#!/usr/bin/env node` program is refreshed under the interpreter it
is launched under. So does the program's **model menu** query, which runs the program once to
read its own model catalog before the exec
([`../design/model-lists-and-pickers.md`](../design/model-lists-and-pickers.md)). The native
launcher renders the prefix empty everywhere.

The resolved path is `shquote`'d into a bare position like every other spliced value
(`nodeExecPrefix`), so a path with a space stays one word.

**A declared floor that resolves to nothing renders a plain exec.** The generator does not
refuse, because it also runs under `yolo check`, which is an observe verb. The refusal belongs to
the launch. If the interpreter the generator baked is gone by exec time (the store was pruned
between boot and use), the launcher's existing `[ -x "$REAL_BIN" ]` test and the exec's own
failure are the last word.

## The refusal

**If a selected pack declares a program whose floor nothing satisfies, after the provisioning
stage has had its chance to install one, the launch refuses** ([`OQ-AR3`](#oq-ar3)). A jail that
cannot run what was selected is not a ready environment, and reporting success while leaving it
unready states a result that was not achieved. The host notch applies the same rule in
`internal/cli/applyhostdepgate.go`'s header.

**The predicate is keyed on a pack, not on an agent.** Core has no agent registry and cannot tell
`yolo -- claude` from `yolo -- bash`, so the test is "a selected pack declares a `program` whose
declared floor no available interpreter satisfies". Nothing here may ask whether the program is
an agent.

**The message names four things**, because the failure it replaces names none of them: the
**pack**, the **program**, the **floor**, and **what is available**.

How it works, on both backends:

1. **The generator bakes the checks.** The bootstrap script carries one check per *distinct*
   floor, sorted, with every declaring `program <bin> (pack <name>)` beside it. Duplicate floors
   merge into one install, but the declarers do not merge away: a refusal naming only the first
   of two programs would send the user to drop one pack and meet the same refusal again. The
   checks are baked, not read from the environment, because macos-user runs the stage under
   `env -i`, where an inherited variable is silently empty.
2. **The bootstrap installs, then asks again.** For each floor it asks
   `yolo internal node-floor-satisfied <floor>`. If the answer is no, it runs
   `mise install node@<floor>` and asks again. The predicate exits 0 when satisfied, and 1 when
   not, printing on stdout what *is* available (`DescribeAvailableNodes`, which lists the same
   candidates in the same order the resolver considers, one line per distinct binary). It exits 2
   on misuse, including a floor it cannot compare. Any status other than 0 or 1 is reported as
   "the predicate could not answer" rather than as "none available", because "none" would be a
   claim nobody measured. A floor that is met, on either ask, then has its launchers finished
   ([the note under Resolution](#a-stage-installed-interpreter-reaches-the-launcher-one-boot-late)).
3. **The refusal is an exit status.** A floor still unmet sets a flag, and the bootstrap's last
   act is to exit `provision.RefusedStatus`, which is rendered from the Go constant into the
   script so the producer and the consumer cannot disagree about the number. It is the one
   status `provision.Script` passes through **unconditionally**: non-interactively, and at a
   terminal without offering to continue. Every other stage failure still degrades as before.
   The `PROVISIONING FAILED` marker is still written first, since a refusal is a failed
   provision and both readers of the log should say so.
4. **The target is never reached.** On the container, the stage is spliced into the top-level
   `bash -c`, so the wrapper's `exit` ends the command before the Executing banner and the target,
   and the container's exit status is the refusal's. On macos-user, `runProvisionStage` reads the
   refusal status plus the marker in the log as a refusal, stops the launch, and says it was a
   refusal rather than reporting a veto nobody gave
   ([`macos-user-provisioning.md`](macos-user-provisioning.md#a-failing-stage-does-not-abort-the-launch)).

**The floor check is last, and so is the bootstrap.** The check sits at the end of the bootstrap
script, and the bootstrap is the last step of the stage on both backends. So a refusal costs no
unrelated work: the MCP preset installs above it still run, and the container's venv step runs
before the bootstrap rather than after it. **And the bootstrap runs whatever the steps before it
did** (`provision.Stage`, [AR-L4](#ar-l4)): those steps are
joined with `&&` among themselves, so a failed `mise install` still skips the venv step, but it
no longer skips the floor check. The stage's status is `RefusedStatus` when the bootstrap
refused, and otherwise the first failure, so a failed `mise install` with no refusal degrades
exactly as before.

> [!WARNING]
> **This is the one fatal in the provisioning class, and the cost is real.** Every neighbouring
> failure there degrades: a failed `mise install` prints `PROVISIONING FAILED` and continues
> unless a human at a terminal says no, an offline boot's bootstrap failure simply retries next
> launch, and the launcher's own install is best-effort. So an offline boot that cannot fetch a
> satisfying interpreter refuses where it used to continue. What makes that affordable is that
> the path is rare: the image bakes `nodejs_24` (`coreFloorNames` in `flake.nix`), which
> satisfies the only declared floor today at candidate 1, with no install and no refusal.

> [!WARNING]
> **The refusal can fire for a program this launch was never going to run.** It needs a declared
> floor that *nothing* satisfies, which is narrow, but it is keyed on selection, not on use. If it
> is seen firing in practice, report that. Do not widen the resolution to hide it.

**There is no escape hatch.** A hatch exists here for broken user configuration, never to paper
over a yolo defect, and a user facing this refusal can fix it where they are standing: drop the
pack, or make a satisfying interpreter available (which needs the network to install one). A
terminal prompt offering to continue anyway would be that hatch, which is why `provision.Script`
tests for the refusal before it would prompt.

### Where the refusal did not reach

Two cases started a jail the ruling says should not start, and a third started one whose launcher
did not yet honor the floor. All three were closed on 2026-09-30, by the decisions
[AR-L3](#ar-l3)–[AR-L7](#ar-l7) in [Why it's this way](#why-its-this-way):

- [`OQ-AR5`](#oq-ar5): **macos-user started no provisioning
  stage without `mise_tools`**, so a workspace selecting a floor-declaring pack with no
  `mise_tools` got neither the install nor the refusal. `ProvisionNeeded` now also starts the stage
  for a declared floor the host cannot show met: before the sandbox exists, the host reads the
  floors the staged packs declare and asks whether a `node` on the sandbox's `PATH` outside its
  home meets each (`floorStageFor`, `entrypoint.PackageFloorMeets`). Every doubt starts the stage,
  which asks the full resolution again
  ([`macos-user-provisioning.md`](macos-user-provisioning.md#what-the-stage-runs-and-what-it-does-not)).
- [`OQ-AR6`](#oq-ar6): **a failed `mise install` skipped the
  bootstrap**, through the `&&` join, so no floor was checked. The bootstrap now runs whatever the
  steps before it did ([above](#the-refusal)).
- [`OQ-AR7`](#oq-ar7): **the launch that installed a
  satisfying interpreter passed the check with a launcher that did not exec it.** The stage now
  finishes that launcher
  ([the note under Resolution](#a-stage-installed-interpreter-reaches-the-launcher-one-boot-late)).

## What this does not do

- **It does not change the workspace pin.** Bare `node`, `npx`, shebangs, the agent's shell
  children and project tooling resolve exactly as they did.
- **It does not discourage pinning an old Node.** Pinning Node 20 for a project is correct.
- **It does not refuse because a workspace pin is old.** That case is what the floor makes
  irrelevant, and a refusal there would turn a legitimate project into an unlaunchable jail. It
  refuses only when *no* interpreter anywhere satisfies a declared floor, which is a fact about
  the jail rather than about the project, and which no project file would fix.
- **It does not read the vendor's `engines` field**, at runtime or at generation
  ([`OQ-AR4`](#oq-ar4)).
- **It does not cover the native installer route** (`via: installer` programs), which installs a
  native binary with no interpreter to choose.
- **It does not change a program with no declared floor**, in any byte of its launcher.

## macos-user: UNVERIFIED

`flake.nix` puts `nodejs_24` in `coreFloorNames`, the image's core list that macos-user's native
package floor is derived from, so that backend should have a node that satisfies today's floor at
candidate 1, found through the sandbox's `PATH` (the `YOLO_DARWIN_LOGIN_PATH` variable). That is
inferred from `flake.nix` and the sandbox's `PATH` composition, **not measured on a Mac**. The
only hardware measurement on record for `via: npm` there, `npm: command not found`, is dated
2026-09-11, the day before the floor shipped, and
[`macos-user-provisioning.md`](macos-user-provisioning.md#what-each-imperative-config-key-delivers-here)
still marks the npm route there as not measured on hardware. No backend-specific carve-out was
added, and nothing has shown whether one is needed. Settle it on a Mac, with a floor-declaring
program, before building anything backend-shaped here. The one backend-shaped piece that exists,
the host's check of whether a declared floor starts the stage
([AR-L3](#ar-l3)), rests on the same inference and was
written for it: if the package floor's node is where `flake.nix` says, the host shows pi's floor
met and no stage starts, and if it is not, the stage starts and asks again.

A case exists for the node, with no green run recorded:
`TestMacosUserPinnedNpmProgramInstallsUnderItsNodeFloor` installs a pinned npm program declaring
`node_floor` 22 on macos-user, reads the interpreter off its launcher's exec line, and checks it
is an absolute node that meets the floor. It does not check whether the stage started.

## What is measured

No real workload has been watched running under the shipped behavior. The failure it prevents,
and each measured claim above, carry their own dates. These are the checks that measure it:

| Check | Instrument | State |
| :--- | :--- | :--- |
| A floor nothing satisfies refuses the launch in one message naming pack, program, floor and what is available, and the target never runs | `TestAnUnsatisfiableNodeFloorRefusesTheLaunch` (`integration/nodefloor_test.go`) | passed 2026-09-30, in a nested jail |
| In a workspace whose `mise.toml` pins Node 20, pi's launcher execs an interpreter meeting pi's floor on both exec paths, while the shell's `node` stays at 20 | `TestANode20WorkspacePinDoesNotChooseThePiInterpreter` (same file) | passed 2026-09-30, in a nested jail; its `pi --version` cell, which installs pi from its vendor, was skipped |
| `opencode` still starts in that same jail (its bin is never wrapped) | none; the unit tier pins the byte-identical launcher | not measured |
| A floor the image does not meet is satisfied by an interpreter installed during provisioning, so a program's first invocation downloads nothing, and the stage regenerates its launcher to exec it on that launch ([the note under Resolution](#a-stage-installed-interpreter-reaches-the-launcher-one-boot-late)) | the unit tier generates the launcher, installs a fake node and regenerates it, and runs the bootstrap's regeneration call against fakes (`internal/entrypoint`) | not measured in a launch |
| A failed `mise install` still runs the floor check | the unit tier runs both backends' stage bodies against a failing fake `mise` (`internal/cli/run`, `internal/macosuser`, `internal/provision`) | not measured in a launch |
| The macos-user node, and the host's check that starts the stage for a floor | a Mac; the node has a case, `TestMacosUserPinnedNpmProgramInstallsUnderItsNodeFloor` (`integration/macosusernpm_test.go`) | [UNVERIFIED](#macos-user-unverified): no green run recorded |

<a id="not-built"></a>

### Not built

- **A launch disclosure of the chosen Node.** The launch does not say which interpreter a floor
  resolved to, so the only record is the generated launcher itself.
- **A `yolo check` report of what a floor would resolve to**, without installing anything. The
  host-side dry run resolves against the host rather than the jail and reports nothing
  ([the note under Resolution](#why-resolving-and-installing-are-split)).

## Why it's this way

Each row is a ruling a maintainer could undo on purpose, kept under its original id because Go
comments and sibling docs cite it.

| Ruling | Why |
| :--- | :--- |
| <a id="ar-l2"></a>[`AR-L2`](#ar-l2): the interpreter pin is **opt-in per `program`**, never a blanket rule for `via: npm` | `opencode-ai` installs a native ELF through `via: npm`, measured. Wrapping every npm program in `node` would break it. |
| <a id="oq-ar1"></a>[`OQ-AR1`](#oq-ar1): the declared value is a **minimum**, compared against each candidate's version | The vendor's own constraint is a range floor, and a floor survives the image moving to a newer Node without a manifest edit. A mise selector cannot express it: selectors are prefixes that fetch rather than accept, measured. |
| <a id="oq-ar2"></a>[`OQ-AR2`](#oq-ar2): the install is **eager, in the provisioning stage; there is no lazy path**, and resolution is split from installation | An interpreter is environment, and the environment is provisioned before the agent runs. The generator cannot install because it also runs under `yolo check` and before the CA bundle exists. This governs *readiness* and does not reverse [`OQ-PD12a`](program-delivery/rulings.md#decision-ledger), which governs whether the program's own binary is current. |
| <a id="oq-ar3"></a>[`OQ-AR3`](#oq-ar3): an unsatisfiable floor **refuses the launch**, naming pack, program, floor and what is available, with **no escape hatch** | If a pack is selected, the jail must be able to run what it declares. It is the one fatal in a class whose neighbours all degrade, and both that cost and the residual objection ([The refusal](#the-refusal)) were accepted rather than engineered away. |
| <a id="oq-ar4"></a>[`OQ-AR4`](#oq-ar4): the floor is **declared** in the manifest, not read from the installed package | Core does not guess, and the package does not exist when `yolo check` runs, so a derived floor could never be validated. |
| <a id="oq-ar5"></a><a id="ar-l3"></a>[`OQ-AR5`](#oq-ar5), decided as [`AR-L3`](#ar-l3): on macos-user, **a declared floor starts the provisioning stage unless the host can show it met**, and every doubt starts it | [`OQ-AR3`](#oq-ar3)'s refusal has to reach this backend, and counting every floor would charge every launch a privileged stage for a node that is probably there. The host can answer before the sandbox exists because macos-user has no mount namespace: it reads the same package-floor nodes the sandbox's candidate 1 reads. A wrong host answer therefore costs one stage and never skips a refusal. Counting every floor instead is a one-line change to `ProvisionNeeded`. |
| <a id="oq-ar6"></a><a id="ar-l4"></a>[`OQ-AR6`](#oq-ar6), decided as [`AR-L4`](#ar-l4): **the bootstrap runs whether or not `mise install` succeeded**, on both backends, and the stage's status is the refusal when it refused and otherwise the first failure | A workspace's broken `mise.toml` silencing the refusal would be an escape hatch nobody chose. Only the bootstrap stops depending on the steps before it: they stay joined with `&&` among themselves, so a failed `mise install` still skips the venv step and still degrades as before. The accepted cost is AR3's own: an offline boot whose floor nothing meets refuses. |
| <a id="oq-ar7"></a><a id="ar-l5"></a>[`OQ-AR7`](#oq-ar7), decided as [`AR-L5`](#ar-l5): **after a floor is met in the stage, the bootstrap regenerates the launchers of the programs declaring it**, through `yolo internal node-floor-launchers`, run where the bootstrap already runs | Resolution stays at generation, where it is a baked, readable path, and a launch that installs nothing does no extra work. Resolving in the launcher instead costs a `--version` exec on every invocation, refusing turns a working install into a refusal, and leaving it runs the program under the wrong node on the one launch that knew better. Dropping the call brings back the one-boot lag. |
| <a id="ar-l6"></a>[`AR-L6`](#ar-l6): **the regeneration finishes the boot's own render** (the floor-pending record), and runs whenever the floor is met in the stage while a record waits | A floor is met in the stage by more than its own install: the workspace's `mise install`, which runs first, can install a satisfying node. Keeping the boot's render means the verb needs no copy of the generator's inputs, which macos-user's `env -i` stage would otherwise have to be handed one by one, and the result is the next boot's launcher byte for byte. A record's split point is a random token, so a pack value spelling the template's sentinel cannot become a place the interpreter lands. |
| <a id="ar-l7"></a>[`AR-L7`](#ar-l7): **the host reads the declared floors from the staged pack tree, strictly, and asks only the resolution's first candidate** | The binary that staged the tree reads it the way the staging did. The jail's tolerant manifest decoding is process-wide and must not switch on in the host process. The mise store, candidate 2, lives in the sandbox home and is left to the stage, so a candidate the host cannot see costs one stage, never a skipped refusal. |

## Current values

Verified at the commit in the header. The prose above explains what each of these is for; this
table is the only place the exact values are stated.

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| pi's declared floor | `22.19` | `packs/pi/pack.json` |
| The image's node | `/bin/node` | `imageNodePath`, `internal/entrypoint` |
| Image and package-floor node probe timeout | 2s | `nodeVersionAt`, `internal/entrypoint` |
| The mise node store | `$MISE_DATA_DIR/installs/node`, else `/mise/installs/node` | `miseNodeStoreDir`, `internal/entrypoint` |
| The container's `MISE_DATA_DIR` | `/mise` | the launch's `-e` list, `internal/cli/run` |
| macos-user's sandbox `PATH` variable | `YOLO_DARWIN_LOGIN_PATH` | `DarwinLoginPathEnv`, `internal/entrypoint` |
| The refusal's exit status | `78` (`sysexits.h`'s `EX_CONFIG`) | `provision.RefusedStatus` |
| `yolo internal node-floor-satisfied` exit statuses | `0` satisfied, `1` not (availability on stdout), `2` misuse | `runNodeFloorSatisfied`, `internal/cli` |
| The launcher's exec-prefix sentinel | `__YOLO_EXEC_PREFIX__` | `npmLauncherTemplate`, `internal/entrypoint` |
| Where a floor-pending record lives | `~/.yolo/bin/floor-pending/<bin>`, cleared with the launch dir each boot | `Env.FloorPendingDir`, `internal/entrypoint` |
| `yolo internal node-floor-launchers` exit statuses | `0` every record finished or nothing to finish, `1` a record or launcher it could not handle, `2` misuse | `runNodeFloorLaunchers`, `internal/cli` |
| The image's baked node package | `nodejs_24` | `coreFloorNames`, `flake.nix` |
