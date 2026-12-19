---
title: "Program delivery: evergreen agent updates, PATH order, and bounded update acts"
status: current
stage: CURRENT
verified: 2026-12-03
verified_commit: d6e0b8df6
covers:
  - internal/entrypoint/boot.go
  - internal/entrypoint/shell.go
  - internal/entrypoint/shims.go
  - internal/entrypoint/launchercollision.go
  - internal/entrypoint/agentupdates.go
  - internal/entrypoint/updatebound.go
  - internal/entrypoint/serverrefresh.go
  - internal/config/agentupdates.go
  - internal/config/config.go
  - internal/config/derived.go
  - internal/cli/packupdate.go
  - internal/notty/notty.go
  - internal/macosuser/macosuser.go
  - packs/omp/pack.toml
tags: [evergreen, launchers, path, agent-updates, refresh, pnpm, reference]
summary: "How agent dependencies stay current: invocation-triggered updates, the B2 PATH order and collision check (including pnpm mise delegation), the user-scope agent_updates policy, detached bounded update acts, MCP/LSP transitive refresh, install-prefix locking, yolo pack update, and per-agent delivery."
---

# Evergreen agent updates, PATH order, and bounded update acts

**Status:** Verified 2026-12-03 against `d6e0b8df6`.

Agent dependencies — agent CLIs and the yolo-installed MCP and LSP servers they drive — are
**evergreen** ([`OQ-PD11`](rulings.md#OQ-PD11), [`OQ-PD12`](rulings.md#OQ-PD12)). They update
lazily at the agent's own invocation rather than on boot, and they never block a jail that does not
invoke them. Cold readiness (installing absent programs before the command runs) is a separate act
owned by [`program-readiness.md`](../program-readiness.md); currency stays here.

---

## How evergreen updates work

- **Trigger:** the agent's own invocation through its generated launcher in `~/.yolo/bin/launch/`.
  Boot invokes no updater.
- **Throttle:** checked once per jail start at first invocation
  ([`LU-D1`](../launcher-update-per-jail-start.md#LU-D1), superseding
  [`OQ-PD12`](rulings.md#OQ-PD12)'s original hourly `UPDATE_INTERVAL` clause).
- **Update verb ([`OQ-PD14`](rulings.md#OQ-PD14)):** declared by the pack on its `program` contribution
  (`packdecl.Contribution.Update` → `Install.UpdateVerb`, projected for every `via`). Installer
  packs declare their vendor verb (`claude install`, `agy update`, `codex update`,
  `copilot update`); npm packs omit it and fall back to `npm install -g <pkg>` (and an installer
  pack without a verb re-runs its installer).
- **Failure scope:** scoped to the invoked command, never a jail-level boot fatal. A newer version
  that fails to install stops the command with the recovery refusal
  ([no-fallback.md](no-fallback.md)); an unreachable upstream runs the installed copy and says it
  could not check.
- **Version-axis prune (A7):** after an update writes a newer build into a vendor's version
  directory, the launcher prunes superseded builds on the spot
  ([`agent-cli-copies.md`](../agent-cli-copies.md#the-v-axis-prune)).

---

## PATH order and the B2 collision check

**B2 ([`OQ-PD12a`](rulings.md#OQ-PD12a)) + live-programs anchor ([`LPU-D4`](../../design/live-pack-program-upgrade.md#LPU-D4)):**
`~/.yolo/bin/block` (blockers) is **first** on PATH, `~/.yolo/bin/live` (the `:ro` live-programs
anchor for `yolo pack upgrade`, shipped in `6400af3bf`) is **second**, and `~/.yolo/bin/launch`
(lazy installers/updaters) is **third**, ahead of every install prefix (`$NPM_CONFIG_PREFIX/bin`,
`$GOPATH/bin`, `$HOME/.local/bin`). Putting `~/.yolo/bin/live` between `block` and `launch` lets a
live-upgraded `[[program]]` binary shadow its startup launcher while blockers still win over
everything; keeping `~/.yolo/bin/launch` ahead of every install prefix preserves
[`OQ-PD12a`](rulings.md#OQ-PD12a) (a launcher ordered after what it installs into becomes
unreachable after its first install). Only `~/.yolo/bin/block` and `~/.yolo/bin/live` may precede
`~/.yolo/bin/launch` on PATH.

Three PATH definitions stay aligned:

1. `entrypoint.BootPath` (`internal/entrypoint/boot.go`) — the authority, built from
   `entrypoint.HomePathDirs` (`BlockDir`, `LiveDir`, `LaunchDir`, `NpmBin`, `GoBin`, `LocalBin`).
2. The `.bashrc` export (`internal/entrypoint/shell.go`) — tested entry-by-entry against `BootPath`.
3. `macosuser.SandboxPath` (`internal/macosuser/macosuser.go`) — takes its head from
   `entrypoint.HomePathDirs` and keeps macOS's own tail ([`OQ-PD27`](rulings.md#OQ-PD27)).

Both `~/.yolo/bin/block` and `~/.yolo/bin/launch` live under the writable `~/.yolo/bin` bind-mount
anchor (cleared contents-only by `resetAnchorDir`), while `~/.yolo/bin/live` is a nested `:ro`
bind mount on Podman (and a host-owned `0755` directory on `macos-user`); the parent `~/.yolo/bin`
is never placed on PATH.

### Generation-time collision check (`launchercollision.go`)

Because `~/.yolo/bin/launch` precedes `/bin`, anti-shadowing is enforced at generation time by
`internal/entrypoint/launchercollision.go`:

- **In scope:** the image's own directories (`/bin`, `/usr/bin`) and the **declared** `mise_tools`
  set (read from config, never from the mise shim directory, which is empty on cold boot when
  `GenerateAgentLaunchers` runs before `ConfigureMisePrism`).
- **Never in scope:** the install prefixes (`$NPM_CONFIG_PREFIX/bin`, `$HOME/.local/bin`, `$GOBIN`).
  Checking install prefixes would prevent a launcher from being generated after the first install,
  silently ending evergreen updates.
- **Re-entry guard:** because the launch directory precedes the install prefixes, a vendor updater
  or npm postinstall that invokes the program by bare name resolves back to the launcher. Every
  generated launcher sets a per-bin re-entry guard in the environment so nested calls `exec` the
  real binary directly instead of recursing.

### `pnpm` and mise delegation

`pnpm` is a project dependency and must not shadow a project's mise pin
([`OQ-PD19`](rulings.md#oq-pd19)):

- `defaultMiseDisabledTools` (`internal/config/config.go`) is empty (no longer disabling `pnpm` by
  default; `MergeMiseDisabledTools` still forwards any user-explicit `MISE_DISABLE_TOOLS`).
- When `mise_tools` declares `pnpm`, `launcherShadows` withholds `~/.yolo/bin/launch/pnpm` at boot.
- When `mise_tools` does not declare `pnpm`, the generated `~/.yolo/bin/launch/pnpm` launcher checks
  at invocation whether `mise` configures `pnpm` for `$PWD` (repo root or subdirectory). If so, it
  delegates to `mise` (failing with mise's error rather than silently substituting `pnpm@latest`,
  honoring P6 and `PD-NF1`); otherwise it falls back to lazy npm `pnpm@latest`.

---

## The `agent_updates` policy knob

`agent_updates` is **user-scope only** (`internal/config/agentupdates.go` on the host,
`internal/entrypoint/agentupdates.go` in the jail) — a workspace config is agent-editable and may
not freeze or redirect updates. A pack cannot opt itself out.

Allowed values (global or per-pack map keyed by **pack name**, with `"*"` as the default key; a
specific pack key beats `"*"`, and absent defaults to `true` / `"launch"`):

| Value | Meaning |
| :--- | :--- |
| `true` or `"launch"` (default) | Program updates and pre-launch refreshes run at launch |
| `"next-launch"` | Program's own update still runs at launch; its hourly pre-launch refresh (`refresh` contribution, e.g. `pi update --extensions`) runs detached in the background for the next launch ([`OQ-PD30`](rulings.md#OQ-PD30), [`OQ-PD31`](rulings.md#OQ-PD31)). A `due_on_change` refresh still runs at launch. At `yolo host`, `"next-launch"` behaves as `true` |
| `false` | Updates and stale refreshes are held; cold installs of absent programs/servers still run |

---

## Detached bounded update acts

Every **update act** — a pack's update verb or its pre-launch refresh — runs through
`yolo internal no-terminal --timeout=60 --kill-after=5` ([`OQ-PD22`](rulings.md#OQ-PD22); `internal/notty/notty.go`, spliced by
`internal/entrypoint/updatebound.go` into all three launcher templates):

- **Detached from the terminal:** runs in its own session with no controlling terminal and
  `/dev/null` stdin, while progress output still reaches the terminal. This prevents `SIGTTOU` stops
  when a vendor updater switches stdin/stdout to raw mode.
- **Bounded:** `SIGTERM` + `SIGCONT` at `UPDATE_TIMEOUT` (60 s), then `SIGKILL` to the act's whole
  process group `UPDATE_GRACE` (5 s) later; timeout exits 124. Works identically on `macos-user`
  where stock macOS has no GNU `timeout(1)`. Where an older `yolo` lacks `no-terminal`, launchers
  fall back to `timeout --foreground -k`.
- **Interruptible:** `Ctrl-C` is forwarded to the act (escalated after `UPDATE_GRACE`) and ends the
  act, **not the launch** — the launcher reports the interruption and runs the installed binary
  ([`PD-NF4`](rulings.md#PD-NF4)), without counting the run as a successful update or writing a
  receipt. A `Ctrl-C` during a cold install still ends the launcher.
- **Lock cleanup:** `SIGTERM` or `SIGHUP` releases the install-prefix or refresh lock before ending
  the launcher with the signal. Lock release runs with `SIGINT` ignored so double `Ctrl-C` cannot
  strand a held lock.
- **Background refresh (`"next-launch"`):** the launcher re-enters itself via
  `yolo internal no-terminal --detach --log=FILE`, logging to
  `~/.local/state/yolo/refresh/<bin>.log` (rotated past 1 MiB). It prints one disclosure line before
  `exec`, records failures (and provisional "did not finish" notices for killed jobs) so the next
  launch prints them once, and respects the same lock, stamp, and bound
  ([`OQ-PD31`](rulings.md#OQ-PD31)).

An npm package without a verb updates via `npm install -g` (and an installer without a verb re-runs
its installer); neither has the 60 s `no-terminal` time bound, and `Ctrl-C` during either still runs
the installed version.

---

## MCP and LSP transitive refresh

Yolo-installed MCP and LSP servers inherit the trigger of the agent that connects to them
([`OQ-PD12a`](rulings.md#OQ-PD12a); `internal/entrypoint/serverrefresh.go`):

- Only servers **yolo installs** are in scope; an `npx -y <pkg>@latest` MCP argv resolves per spawn
  and stays in the unmanaged tier.
- The `npm`, `native`, and `source` (`packdecl.InstallKindSource`, `internal/entrypoint/forklauncher.go`)
  launcher templates invoke `yolo internal refresh-servers` before `exec`ing the agent so updates
  finish before the agent spawns its servers; `brewTapLauncher` (`packdecl.InstallKindBrew`,
  `internal/entrypoint/brewlauncher.go`) and bound private HTTP clients (`privateClientLauncher`,
  `internal/entrypoint/privateclients.go`) never invoke `refresh-servers`.
- The server set is **baked into each launcher** (required because `macos-user` runs launchers under
  `env -i`). Throttle stamps are **per package**, not per agent.
- **Absent vs. stale:** `agent_updates = false` gates stale refreshes only; an absent required
  server is installed synchronously and a failure is reported.
- **Trigger narrowing and explicit guest npm prefix ([`PD-D1`](rulings.md#PD-D1), designer decision,
  2026-12-17, reversible by the owner; designed, not yet built):** currently `GenerateAgentLaunchers`
  (`internal/entrypoint/shims.go`) hands `ServerRefreshSpecs` to every `npm`, `native`, and
  `source` (`packdecl.InstallKindSource`) launcher except `serverBins` (while `brewTapLauncher` in
  `internal/entrypoint/brewlauncher.go` accepts only `*packdecl.Install` and `[]string`, emits no
  `SERVERS_ENABLED`, and never invokes `refresh-servers`, and bound private HTTP clients return
  early via `privateClientLauncher` in `internal/entrypoint/privateclients.go`). On the subprocess
  path, `runServerInstall` and `runServerView` (`internal/entrypoint/serverrefresh.go`) run `npm`
  with `os.Environ()` plus `YOLO_BYPASS_SHIMS=1` without setting `NPM_CONFIG_PREFIX` from
  `Env.NpmPrefix` (so under `macos-user` / `seatbelt-self`'s `env -i`, where `native` and `source`
  launchers do not export `NPM_CONFIG_PREFIX`, `npm install -g` falls back to Node's read-only
  nix-store prefix). Under [`PD-D1`](rulings.md#PD-D1):
  - **MCP-consumer trigger narrowing (replaces warning-on-unrelated-failure):** only `npm`,
    `native`, and `source` launchers for packs that declare at least one config surface consuming
    `ctx.mcp_servers` (probed generically via `surfaceConsumesMCP` in
    `internal/entrypoint/hostrender.go`, with no agent registry or tool-name switch in core, and
    still excluding `serverBins`) receive `ServerRefreshSpecs` (`SERVERS_ENABLED=1`). Non-MCP
    `npm`, `native`, and `source` launchers (such as `muse-code`'s `muse`, `omp`'s `oh-omp`, or a
    user CLI pack such as `flapboard`) bake `SERVERS_ENABLED=0` and never invoke
    `yolo internal refresh-servers`. Launching an unrelated program is therefore isolated from any
    failing MCP server update: it neither blocks nor emits a server-update warning, because no
    server update is attempted. `brewTapLauncher` and `privateClientLauncher` remain unchanged,
    already omitting server refresh.
  - **MCP-consuming launchers retain [`PD-NF1`](rulings.md#PD-NF1) refusal (warning-only downgrade
    rejected):** when an MCP-consuming launcher refreshes a stale MCP server and installing a newer
    version fails, `RefreshServers` continues to return `*ServerUpdateRefusal` and the launcher
    continues to exit `UpdateRefusedStatus` (75) with `YOLO_USE_INSTALLED` recovery hatches,
    preserving standing owner ruling [`PD-NF1`](rulings.md#PD-NF1). Degrading failed newer-version
    server installs to a warning-only fallback is rejected because it collides with
    [`PD-NF1`](rulings.md#PD-NF1); the replacement requirement is trigger isolation
    (`SERVERS_ENABLED=0`, no refresh attempt) for non-MCP launchers paired with
    [`PD-NF1`](rulings.md#PD-NF1) refusal for MCP-consuming launchers.
  - **Explicit guest npm prefix on `refresh-servers` subprocesses:** `runRefreshServers`
    (`internal/cli/refreshservers.go`) treats an inherited `NPM_CONFIG_PREFIX` as the guest prefix
    only when it is non-empty and lies inside `--home`; any empty or out-of-home inherited value
    (such as a host or read-only nix-store prefix) resolves to `<home>/.npm-global` instead of
    propagating through `Env.NpmPrefix`. `runServerInstall` and `runServerView`
    (`internal/entrypoint/serverrefresh.go`) explicitly wire the subprocess environment from
    `os.Environ()` with `NPM_CONFIG_PREFIX` set from `Env.NpmPrefix` (defaulting to
    `filepath.Join(Env.Home, ".npm-global")` when empty, and stripping any inherited or conflicting
    `NPM_CONFIG_PREFIX` / `npm_config_prefix` entries), `HOME` set from `Env.Home` when non-empty,
    `NPM_CONFIG_CACHE` defaulting to `filepath.Join(Env.Home, ".cache", "npm")` when unset or empty
    (stripping conflicting `NPM_CONFIG_CACHE` / `npm_config_cache`), and `YOLO_BYPASS_SHIMS=1`
    preserved.
  - **Test fixtures and regression pins:** synthetic test fixtures expecting `SERVERS_ENABLED=1`
    (such as `writePackWithServerAgent` in `internal/entrypoint/serverrefresh_test.go`) declare an
    MCP-consuming config surface and `derive.lua`, paired with a non-MCP `[[program]]` fixture
    pinning `SERVERS_ENABLED=0`. Regression tests exercise the real production paths: driving
    `runRefreshServers`, `runServerInstall`, and `runServerView` with a fake `npm` on `PATH` under
    inherited empty and out-of-home/nix-store `NPM_CONFIG_PREFIX` values, and executing generated
    non-MCP and MCP-consuming launchers against a failing `refresh-servers` stub (exiting
    `UpdateRefusedStatus`) to pin launcher isolation end-to-end.

---

## Install-prefix locking and `yolo pack update`

- **One writer per install prefix:** on `podman` and `container` the prefixes (`~/.local`,
  `~/.npm-global`, `~/go`) are per-workspace binds; on `macos-user` the sandbox home is shared
  across workspaces. Updates serialize on a lock at the install prefix. An invocation that finds the
  lock held **skips the update without waiting** and runs the installed binary, saying so
  ([`PD-NF5`](rulings.md#PD-NF5)).
- **`yolo pack update`:** explicit immediate refresh without waiting for a new jail start, and the
  way to move a pack held by `agent_updates = false`. It dispatches from `HonoredInstalls` across
  every known `via` (skipping only unknown `via` values via `packdecl.unknownViaSkip`) and invokes
  launchers with `YOLO_PACK_UPDATE=1` (`internal/cli/packupdate.go`).

---

## Per-agent delivery and vendor-compatibility holds

Preferred delivery for agent CLIs is the vendor's native installer when it self-updates **and** its
default prefix under the jail's UID and read-only rootfs matches the launcher's `REAL_BIN`
([`OQ-PD13`](rulings.md#OQ-PD13)).

| Pack | Delivery (`via`) | Update verb / mechanism | Notes |
| :--- | :--- | :--- | :--- |
| `claude` | `installer` (`claude.ai/install.sh`) | `claude install` | Self-updates natively |
| `agy` | `installer` (`antigravity.google/cli/install.sh`) | `agy update` | Self-updates natively |
| `copilot` | `installer` (`gh.io/copilot-install`, `installer_env` sets `PREFIX=~/.local`) | `copilot update` | Flipped 2026-10-05 ([`OQ-NI1`](rulings.md#OQ-NI1)); native self-updater stays on, so `agent_updates: false` does not freeze copilot |
| `codex` | `installer` (`chatgpt.com/codex/install.sh`) | `codex update` | Flipped 2026-09-04 (`CODEX_NON_INTERACTIVE=1` via pack `env`) |
| `opencode` | `npm` | `npm install -g` | Native installer hardcodes `$HOME/.opencode/bin`; tracked in `BACKLOG.md` |
| `pi` | `npm` | `npm install -g` + pre-launch `pi update --extensions` | No built-in self-updater; `pi.dev/install.sh` is npm underneath |
| `omp` | `npm` (pinned `@oh-labs/oh-omp@0.15.3`) | Pinned | Vendor-compatibility hold ([`OQ-PD21`](rulings.md#oq-pd21)) |

### Vendor-compatibility hold exception

Evergreen is the default for every agent pack, and lockfile pinning for agent CLIs stays forbidden
by P6 ([`OQ-PD21`](rulings.md#oq-pd21)). A pack whose config derives, CLI flags, or session layout couple directly to a volatile
upstream release may declare a pinned `package` selector under one condition: it documents the exact
couplings in a comment beside `package` in `pack.toml` (as `packs/omp/pack.toml` does for 0.15.3).
Pinned npm selectors automatically bypass evergreen refresh, move existing workspaces when the pack
bumps the pin ([`PD-NF6`](no-fallback.md#exceptions-and-adjacent-rules-pd-nf4pd-nf8)), and return to evergreen if
the version pin is removed.
