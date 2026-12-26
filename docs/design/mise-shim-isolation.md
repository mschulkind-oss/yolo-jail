---
title: "Only the tools a workspace activates reach its PATH, never the shared mise shims"
date: 2026-12-10
status: accepted
stage: BUILT
next: "Graduate into the PATH section of docs/reference/program-delivery/evergreen-and-updates.md, correcting the references named in §5"
tags: [mise, path, shims, containers, macos-user]
summary: "The shared mise shims directory is off PATH on every jail backend. Each workspace gets the bin directories of the mise tools it activates, so another workspace's install no longer shows up as a command that fails when run."
---

# Only the tools a workspace activates reach its `PATH`, never the shared `mise` shims

**Status:** 2026-12-26. Both questions ruled 2026-12-10; built in `5048bbc68` (2026-12-15) and checked against the tree at `8931a40e0`. MEASURED: in a Linux container jail, none of the shared store's 115 shims resolves through `PATH` ([§1](#1-the-problem)). UNMEASURED: the `macos-user` half on a Mac.

> **In short.** What a workspace can run should follow from what it activates, not from what another workspace on the machine once installed. So the shared shims directory is off `PATH`, and `mise` adds the active tools' own directories instead.

**Why it matters.** Scripts and agents ask `command -v <tool>` before using a tool. A shim another workspace left behind answered yes, and then the tool failed when run.

**The shape.** `entrypoint.HomePathDirs`, the one list both backends build `PATH` from, no longer names the shims directory. `mise env` or `mise activate` adds the active tools, and yolo then moves its own directories back to the front.

**Cost.** A process that clears its environment without running `mise` sees no `mise` tools, and each `macos-user` launch makes one more `mise env` call. The rulings also reverse part of [`OQ-DM3`](../reference/macos-user-suite-on-a-developer-mac.md#OQ-DM3).

**Start at [§2](#2-how-active-tools-reach-path)**, which says who puts what on `PATH`, and when.

**Needs your ruling:** None.

**Reads with:** [`evergreen-and-updates.md`](../reference/program-delivery/evergreen-and-updates.md#path-order-and-the-b2-collision-check) (owns the `PATH` order), [`macos-user-suite-on-a-developer-mac.md`](../reference/macos-user-suite-on-a-developer-mac.md#nix-floor-and-mise-shim-precedence) (what the change means for the Mac tests), [`rulings.md`](../reference/program-delivery/rulings.md) (owns the `OQ-PD` rulings cited here).

---

## 1. The problem

Three terms used throughout:

- The **`mise` store** is the directory where [`mise`](https://mise.jdx.dev/), the tool-version manager, keeps installed tools. Every workspace on a machine shares one: `/mise` in a container jail, and `.yolo/mise` under the machine home on `macos-user`, the backend that confines the agent with macOS itself instead of a container.
- A [**shim**](https://mise.jdx.dev/dev-tools/shims.html) is a small stand-in that `mise` writes to the store's `shims/` directory for each installed binary. It picks the real version when run. It is not the tool.
- An **active tool** is one that the `mise` configuration in effect for this workspace selects: the project's `mise.toml` or the home's `mise/config.toml`. A tool that is only installed in the store is not active.

One shims directory serves every workspace, and `mise` has no setting to give each workspace its own (`mise settings ls --all` on `mise 2026.11.6` lists four settings that name shims, and none moves the directory, 2026-12-26). With that directory on `PATH`, a tool installed for workspace A looked installed in workspace B too:

| The tool in workspace B | `command -v <tool>` | Running it |
| :--- | :--- | :--- |
| Not active, not in the image (`ffmpeg`) | The shim | Fails: `mise ERROR No version is set for shim: ffmpeg` |
| Not active, but in the image (`rg`, `python3`) | The shim, which is the wrong path | Works, after a `mise` lookup on every call |

**Measured after the change,** 2026-12-26, in this repository's container jail (`yolo --version` prints `0.23.0+346.gc96ac97b213f`, `mise 2026.11.6`). `ls /mise/shims | wc -l` counts 115 shims. Running `bash -c "command -v <name>"` for each of them:

- no name resolves to `/mise/shims`;
- 84 names resolve to nothing, which is the honest answer;
- `rg` and `python3` resolve to `/bin`, and `node`, which this repository activates, resolves to `/mise/installs/node/24.19.0/bin/node`.

## 2. How active tools reach `PATH`

Each launch builds `PATH` in this order:

1. **Yolo sets the base `PATH`.** It starts with `entrypoint.HomePathDirs`: the three yolo directories below, then the npm, Go and `~/.local/bin` install directories. The platform's own directories follow.
2. **`mise` adds the active tools.** `mise env` prints an `export PATH=…` line that puts each active tool's `bin/` directory first.
3. **Yolo moves its own directories back to the front,** because step 2 went ahead of them.

Yolo's own directories, in the order that must hold:

| Directory | Holds |
| :--- | :--- |
| `~/.yolo/bin/block` | Stand-ins that refuse a blocked tool |
| `~/.yolo/bin/live` | Programs that `yolo pack upgrade` replaced while the session runs ([`LPU-D4`](live-pack-program-upgrade.md#LPU-D4)) |
| `~/.yolo/bin/launch` | Launchers that install or update a pack's program, then run it |

Every way into a jail does steps 2 and 3 for itself:

| Entry | Backend | Where it happens |
| :--- | :--- | :--- |
| First session | Container | `miseActivate` in `internal/cli/run/command.go` |
| Attach to a running jail | Container | `activationPrefix` in `internal/entrypoint/boot.go` |
| Interactive shell | Container | `Bashrc` in `internal/entrypoint/shell.go`, using `mise activate bash`; step 3 repeats at every prompt |
| Non-interactive shell that reads `.bashrc` | Container | `Bashrc` keeps the active tools already on `PATH` and does not run `mise` |
| Agent launch | `macos-user` | `LaunchArgvWithGuard` in `internal/macosuser/macosuser.go` |
| Provisioning | `macos-user` | The `miseActivate` line in `internal/macosuser/provision.go` |
| Login or interactive shell | `macos-user` | `WriteLoginRC` in `internal/entrypoint/darwin.go`, with the gap in [§5](#5-what-remains) |

**If `mise env` fails,** for example on a `mise.toml` it cannot parse, its error is discarded and the shell continues without the active tools. They are then missing, or the image's copy runs in their place.

**A tool activated mid-session** appears at the next prompt of an interactive container shell. Processes that are already running keep the `PATH` they started with.

**Three uses of the shims directory remain, and none puts it on `PATH`:**

- `wrapperFallback` names one shim by its full path, only for a tool this workspace's configuration declares.
- The boot cache lists the directory to notice that something was installed.
- The launch timing report runs the `node` shim by its full path, to compare its speed with `/bin/node` (`buildSessionCmd` in `internal/cli/run/command.go`).

## 3. Alternatives

| Approach | Verdict |
| :--- | :--- |
| **Take the shims directory off `PATH` and let `mise` add active tools** | **Chosen** ([OQ-MS1](#OQ-MS1)). Containers already ran `mise env`, and running a tool directly also saves the shim's lookup on each call. |
| Generate a filtered shims directory for each workspace | Rejected. It is one more directory to build and prune, it goes stale when someone runs `mise use` mid-session, and it keeps the lookup on every call. |
| Leave the shims directory on `PATH` | Rejected. `command -v` would keep naming tools that cannot run. |
| Change containers first, and `macos-user` after a Mac measurement | Rejected ([OQ-MS2](#OQ-MS2)). The two backends would build `PATH` from different lists, against [`OQ-PD27`](../reference/program-delivery/rulings.md#OQ-PD27). |
| Give an inactive tool a default version, as the operator's report suggested | Rejected by the designer under [`OQ-PD1`](../reference/program-delivery/rulings.md#OQ-PD1) and [`OQ-PD3`](../reference/program-delivery/rulings.md#OQ-PD3). A project's tools come from its own committed files, and this would let workspace A's installs decide what runs in workspace B. |

## 4. Invariants

- **The shims directory is on no yolo-built `PATH`,** on either backend.
- **Blockers, then live programs, then launchers, come before every `mise` tool** ([`OQ-PD12a`](../reference/program-delivery/rulings.md#OQ-PD12a), [`LPU-D4`](live-pack-program-upgrade.md#LPU-D4)).
- **An active tool comes before the image's copy,** and on `macos-user` before the packages yolo supplies from nix.
- **Both backends take the start of `PATH` from `HomePathDirs`** ([`OQ-PD27`](../reference/program-delivery/rulings.md#OQ-PD27)).
- **A non-interactive `bash` never runs `mise activate`.** `mise` holds a lock while it starts other tools, and activating again inside one of them can deadlock.
- **Installed tools stay shared.** Only what `PATH` shows is per workspace; no workspace gets its own copy of the store.

`TestInactiveMiseShimNotExposedOnJailPath` and `TestMiseActivationKeepsBlockersAndLaunchersAhead` pin the container side. `TestAnInactiveMiseShimIsNotExposedOnSandboxPath` and `TestTheSandboxPathHeadIsBootPathsHead` pin `macos-user`.

## 5. What remains

None of this needs a ruling.

- **The `macos-user` login files leave out the live directory.** `WriteLoginRC` moves only `launch` and `block` back to the front, so in a login or interactive shell a program replaced by `yolo pack upgrade` loses to its launcher. It is filed as [a backlog bug](../plans/BACKLOG.md#login-rc-live-dir).
- **A Mac check.** `rg -i 'mise shim|mise env|OQ-MS|YOLO-JAIL-34' docs/lab-reports` matches only a 2026-12-09 report, from before the change (searched 2026-12-26). What to check: in a workspace that does not activate `jq`, with a `jq` shim in the shared store, `command -v jq` should name the nix copy.
- **References that still put the shims directory on `PATH`.** Correct these when this doc graduates:
  - [`tool-provisioning.md`](../reference/tool-provisioning.md#3-path-resolution--precedence)
  - [`jail-home.md`](../reference/jail-home.md#path)
  - [`agent-program-runtimes.md`](../reference/agent-program-runtimes.md)
  - [`mise-node-dynamic-linking.md`](../reference/mise-node-dynamic-linking.md)
  - [`mcp-configuration.md`](../reference/mcp-configuration.md)
  - [`pack-system.md`](../reference/pack-system.md), in its `PATH order` table row

## 6. Decision Ledger

Both rows are owner rulings, recorded in `14cb17d12` on 2026-12-10 and quoted as written there.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-MS1"></a>[OQ-MS1](#OQ-MS1) | How should jails expose active tools without exposing other workspaces' shims? *"Option A — drop `$MISE_DATA_DIR/shims` from `HomePathDirs` (`BootPath`, `Bashrc`, `BootstrapScript`, `SandboxPath`) and rely on `mise env` / `mise activate` so only active tool `bin/` directories appear on `PATH` (revising [`OQ-DM3`](../reference/macos-user-suite-on-a-developer-mac.md#OQ-DM3))."* | 2026-12-10 | [§2](#2-how-active-tools-reach-path) | ✅ `5048bbc68` |
| <a id="OQ-MS2"></a>[OQ-MS2](#OQ-MS2) | Should `macos-user` change at the same time, or wait for a Mac measurement? *"Option A — move both containers and `macos-user` together (preserving [`OQ-PD27`](../reference/program-delivery/rulings.md#OQ-PD27) parity), adding `mise env` activation to `macos-user`'s launch, provisioning, and login-rc paths alongside dropping `MiseShims()` from `HomePathDirs`."* | 2026-12-10 | [§2](#2-how-active-tools-reach-path) | ✅ `5048bbc68`, unmeasured on a Mac |
