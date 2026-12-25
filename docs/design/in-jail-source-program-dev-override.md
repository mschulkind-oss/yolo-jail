---
title: "Support live in-jail dev overrides for source-built pack programs without launch shim clobbering"
date: 2026-12-24
status: accepted
stage: DECIDED
next: "Build Tasks t1 through t5 in in-jail-source-program-dev-override-plan.md"
tags: [design, programs, fork-build, pack-build, launch-shims, dev-workflow]
summary: "Settled design for per-setup in-jail dev overrides of source-built pack programs (`via = \"source\"` and `via = \"pack\"`), letting a workspace rebuild and run a local binary across all tabs and sessions via `yolo programs override` without `~/.yolo/bin/launch/<prog>` reverting it to the cached fork build."
vantage:
  status-chip: true
---

# Support live in-jail dev overrides for source-built pack programs without launch shim clobbering

**Status:** 2026-12-24. Nothing built. Evidence verified at `e5c1999db061`.

> **In short.** A workspace developing a source-built pack program needs an explicit, per-setup dev-override record in `~/.local/state/yolo/dev-overrides/<bin>.json`, bound to the declaring owner pack, that `~/.yolo/bin/launch/<bin>` honors live across every tab and session instead of re-materializing the older cached fork build.

**Why it matters.** Today `~/.yolo/bin/launch/<prog>` sits ahead of every install prefix on `PATH` and verifies `$HOME/<produces>` against the host-admitted capture key on every invocation, silently deleting and overwriting any locally rebuilt binary.

**The shape.** Per-setup JSON override records written by `yolo programs override`, resolved on demand by `yolo internal dev-override-resolve` inside the generated source launcher, and reconciled by owner-pack identity on every jail boot.

**Cost.** Adds one per-setup state directory (`~/.local/state/yolo/dev-overrides/`), one hidden internal verb (`yolo internal dev-override-resolve`), and `yolo programs override` subcommands; adds zero subprocess overhead on the un-overridden fast path.

**Start at [§2](#2-design-decisions)** — the six settled decisions. Everything else follows from them.

**Needs your ruling:** None.

**Reads with:** [`in-jail-source-program-dev-override-plan.md`](in-jail-source-program-dev-override-plan.md) (the ready-to-build implementation plan, Tasks `t1`–`t5`), [`pack-buildable-programs.md`](pack-buildable-programs.md) (host-side `programs.overrides` checkout overrides ruled by [`OQ-BG3`](pack-buildable-programs.md#decision-ledger), which remain distinct and unchanged), [`live-pack-upgrade-coherence.md`](live-pack-upgrade-coherence.md) (host-side `yolo pack upgrade` and `~/.yolo/bin/live` precedence).

---

## 1. Problem, terms, and scope

### Why local rebuilds are clobbered today

In a running jail, `BootPath` (`internal/entrypoint/boot.go:685-696`) and `.bashrc` (`internal/entrypoint/shell.go:285-331`) keep generated directories at the front of `PATH` across every tab, subshell, and `execBash` attach session:

```text
~/.yolo/bin/block → ~/.yolo/bin/live → ~/.yolo/bin/launch → $NPM_CONFIG_PREFIX/bin → $GOPATH/bin → ~/.local/bin → /run/yolo/packages/bin → /bin → /usr/bin
```

Because `~/.yolo/bin/launch/<bin>` precedes every install prefix, invoking a source-built pack program (such as `pi-native-tui` declared by a configured fork pack like `matt-pi`) always runs the generated source launcher (`internal/entrypoint/forklauncher.go:245-437`). On every run, `_yolo_needs_materialize` (`forklauncher.go:319-330`) runs `_yolo_verify_fork_tree` (`yolo internal capture-materialize --verify-installed`) against the host-admitted capture key `$KEY`.

If a developer inside the jail rebuilds their local source tree:

1. **Installing into `~/.local/bin/<bin>` or `~/go/bin/<bin>`** causes `_yolo_verify_fork_tree` to detect that `$HOME/$PROGRAM` no longer matches `$KEY`; the launcher immediately runs `rm -rf` on `PRODUCES` and re-materializes the older cached fork build from `$CAPTURES_DIR`.
2. **Prepending `/workspace/target/release` to `PATH` in one shell** does not hold: `.bashrc`'s `_yolo_block_launch_first` reasserts `block → live → launch` ahead of user entries on prompt/directory hooks, and other tabs or attach sessions reset `PATH` from `BootPath`.
3. **Invoking an absolute path directly** bypasses `PATH` for tools, extensions, and subagents that call `<bin>` by name, and drops the launcher's pre-exec environment, server refreshes, and `LAUNCH_FLAGS`.

### Terms

- **Source-built pack program** *(ours, [`internal/packdecl/contributes.go`](../../internal/packdecl/contributes.go))*: a pack `[[program]]` whose normalized `Install.Kind` is `packdecl.InstallKindSource` — covering both `via = "source"` fork packs and `via = "pack"` pack-tree programs.
- **Owner pack** *(ours, `sourceOwner` in [`internal/entrypoint/forklauncher.go`](../../internal/entrypoint/forklauncher.go))*: the effective pack name that supplies a source-built program's bytes — `inst.ForkedBy` for a fork pack (`via = "source"`) or `d.Pack` (`p.Name`) for a pack-tree program (`via = "pack"`). Because `KindProgram` is `CombineExclusive` and `ApplyForks` rejects duplicate forks of the same base/bin, at most one owner pack wins per `bin` on any boot.
- **In-jail dev override** *(coined here)*: an explicit, opt-in per-setup binding inside a jail directing `~/.yolo/bin/launch/<bin>` to skip capture materialization and `exec` a local executable path already built in the jail instead of the host-admitted capture build. Distinct from a **host-side checkout override** (`programs.overrides.<bin>` in `~/.config/yolo-jail/config.jsonc`, [`pack-buildable-programs.md`](pack-buildable-programs.md#5-the-dev-override)), which builds a host checkout in a sealed build jail at launch.
- **Override record** *(coined here)*: the JSON file `~/.local/state/yolo/dev-overrides/<bin>.json` storing one in-jail dev override and its bound `owner_pack`.
- **Stale override** *(coined here)*: a structurally valid override record whose `owner_pack` matches the current boot, but whose `target` path is currently missing, a directory, or not executable (for example, after `cargo clean`).
- **Corrupt override** *(coined here)*: an override file that is a symlink, unreadable, oversized, invalid JSON, fails schema validation, or carries a `bin` or `owner_pack` mismatch.

### Relationship to host-side checkout overrides

[`pack-buildable-programs.md`](pack-buildable-programs.md#decision-ledger) settled [`OQ-BG3`](pack-buildable-programs.md#decision-ledger) (2026-10-23) for the host-side user-scope `programs.overrides.<bin>` checkout override: a checkout configured there is built at each fresh launch through the sealed pack-tree build act and its cache, with no live host-checkout mount and no build at run time. At that time, [`pack-buildable-programs.md` §12](pack-buildable-programs.md#12-alternatives-with-verdicts) noted that a developer who wanted a live checkout in one jail built it and pointed at it there, "with no help from yolo".

This design complements [`OQ-BG3`](pack-buildable-programs.md#decision-ledger) without overturning it:

1. **No host-checkout mount and no build at run time.** `yolo programs override` never mounts a host checkout into the jail, never reads or mutates `~/.config/yolo-jail/config.jsonc` (`programs.overrides`), never modifies the host capture store, and never compiles anything at invocation time. The developer builds inside the jail with their own toolchain and points `~/.yolo/bin/launch/<bin>` at the resulting local executable.
2. **Why launcher cooperation is needed.** Because `~/.yolo/bin/launch/<bin>` precedes every install prefix on `PATH` and verifies `$HOME/<produces>` against `$KEY` on every run, a developer cannot point at a local binary in-jail without the launch shim clobbering `PRODUCES` or `.bashrc` reasserting `LaunchDir()` ahead of user `PATH` entries.
3. **Composition when both are set for a `via = "pack"` program.** If a user configures a host-side `programs.overrides.<bin>` checkout override and also sets an in-jail override via `yolo programs override set <bin> <path>`, the host launch still builds and delivers the checkout's capture key `$KEY` as usual, while `~/.yolo/bin/launch/<bin>` runs `<path>` until `yolo programs override clear <bin>` is run (after which the next invocation runs or re-materializes the host-delivered checkout build).

### Scope and non-goals

- **In scope:** source-built pack programs (`packdecl.InstallKindSource`) on both container (Podman / Apple Container) and `macos-user` jails; multi-tab/session coherence; restart reconciliation; jail-side CLI UX; and interaction with `YOLO_INSTALL_ONLY=1`, `YOLO_PACK_UPDATE=1`, and `~/.yolo/bin/live`.
- **Out of scope:**
  - Overriding `npm`, `native`, or `brew` programs (those do not use `sourceLauncherTemplate` or capture-verified `PRODUCES` re-materialization).
  - Bypassing blocked tools (`~/.yolo/bin/block`) or bound private HTTP clients (`~/.yolo/bin/private`).
  - Mutating the host's read-only `capture.Store`, `forks.lock.json`, `~/.yolo/bin/live`, or user-scope `programs.overrides` ([`OQ-BG3`](pack-buildable-programs.md#decision-ledger) / [`BG-D19`](pack-buildable-programs.md#BG-D19) host-side checkout overrides remain unchanged, with no live host-checkout mounts or host build-at-run-time).
  - Host-side `yolo programs override` management (overrides live inside the jail's per-setup home and are managed from inside the jail, matching `yolo programs ls` and `yolo programs remove`).
  - Any quiet/silent fallback mode when an override is broken.

---

## 2. Design decisions

All decisions in this section are **designer decisions** (from operator request YOLO-JAIL-105), grounded in standing repository invariants, and reversible by the owner.

### 2.1 <a id="SDO-D1"></a>SDO-D1: Per-setup override state in `~/.local/state/yolo/dev-overrides/<bin>.json`, bound to the winning owner pack

Override records live in per-setup persistent home storage, immediately beside `ForkKeyDir` (`~/.local/state/yolo/fork-keys/`, `internal/entrypoint/forklauncher.go:179`):

```text
~/.local/state/yolo/dev-overrides/<bin>.json
```

**Why here:**

- Never under `~/.cache`: `~/.cache` is machine-shared across jails (`internal/paths/paths.go:1034`), so a dev override there would leak across workspaces.
- Never by editing `~/.yolo/bin/launch/<bin>`: `GenerateAgentLaunchers` owns and regenerates `LaunchDir()` on every boot.
- Per-setup `~/.local/state/yolo/` is writable in-jail, shared across every tab, subshell, and `execBash` attach session in that jail, and persists across normal restarts of the same workspace setup.

**Record schema (`version: 1`):**

```json
{
  "version": 1,
  "bin": "pi-native-tui",
  "owner_pack": "matt-pi",
  "target": "/workspace/target/release/pi-native-tui",
  "set_at": "2026-12-24T17:00:00Z"
}
```

- `version`: integer, must equal `1`.
- `bin`: must satisfy `packdecl.ValidBinName(bin)` and match the filename stem (`<bin>.json`).
- `owner_pack`: non-empty string equal to `sourceOwner(inst, d)` at the time `set` runs.
- `target`: clean absolute path (`filepath.IsAbs(t) && t == filepath.Clean(t)`). Must **not** reside inside `e.GeneratedBinDir()` (`~/.yolo/bin`, checked both lexically and after `filepath.EvalSymlinks` when the target exists), preventing self-recursion through `LaunchDir()` or circumvention of `BlockDir()`/`LiveDir()`.
- `target` **may** point either to a workspace build artifact (e.g. `/workspace/target/release/pi-native-tui`) or to a home install path inside `PRODUCES` (e.g. `~/.local/bin/<bin>` or `~/go/bin/<bin>` written by `cargo install --path .` or `go install`). Because the launcher skips materialization while the override is active, both workflows work without clobbering; once cleared, the next run's `_yolo_verify_fork_tree` automatically re-materializes the admitted capture if `PRODUCES` was modified.
- `set_at`: RFC 3339 UTC timestamp string (informational; must be non-empty).

**Storage hygiene:** directory mode `0700`, file mode `0600`, max record size `64 KiB`, atomic write (`O_CREATE|O_EXCL` temp file in `DevOverrideDir` + `os.Rename`), and `O_NOFOLLOW` regular-file reads (symlinks in `DevOverrideDir` are treated as corrupt records, never followed).

### 2.2 <a id="SDO-D2"></a>SDO-D2: Eligibility, `PATH` precedence, and interaction with `~/.yolo/bin/live`

- **Eligible set:** only programs for which `GenerateAgentLaunchers` (`internal/entrypoint/shims.go:499-743`) writes a source launcher — i.e., `inst.Kind == packdecl.InstallKindSource` after private-client, image/mise shadow (`launcherShadows`), and platform (`UnpublishedReason`) checks.
- **Unchanged `PATH` order:** `BootPath` remains `block → live → launch → ...`. Dev overrides never reorder `PATH` and never precede `BlockDir()` or `LiveDir()`.
- **Interaction with host `yolo pack upgrade` (`~/.yolo/bin/live/<bin>`):**
  - `LiveDir()` is mounted `:ro` in-jail and precedes `LaunchDir()` (`internal/entrypoint/env.go:507-512`). If the host has already published `<bin>` into `LiveDir()`, an override in `LaunchDir()` would be shadowed on `PATH`.
  - Therefore, `yolo programs override set <bin> <path>` checks `filepath.Join(e.LiveDir(), bin)` and **refuses (`exit 1`)** if present, telling the user that `~/.yolo/bin/live/<bin>` shadows `LaunchDir()` and naming the next step: run `yolo stop && yolo` on the host, then re-run `yolo programs override set`.
  - If the host runs `yolo pack upgrade` *after* an override was already set, `yolo programs override ls` and `yolo programs ls` report the override's health as **`shadowed-by-live`** (`~/.yolo/bin/live/<bin>`) and name both next steps (`yolo stop && yolo` on the host or `yolo programs override clear <bin>`).

### 2.3 <a id="SDO-D3"></a>SDO-D3: Source launcher fast path, Go resolver helper, and preserved pre-exec contract

Each generated source launcher (`internal/entrypoint/forklauncher.go`) bakes one additional quoted literal and derives its two home-relative paths from runtime `$HOME`:

- `OWNER_PACK=__YOLO_OWNER_PACK__` (the `shquote.Quote(sourceOwner(inst, d))` literal; `sourceAgentLauncherSegmentsWithTmpdir` keeps its existing signature with no extra `home` parameter).
- `OVERRIDE_FILE="$HOME/.local/state/yolo/dev-overrides/$BIN.json"` (runtime `$HOME`, matching `REAL_BIN="$HOME/"__YOLO_PROGRAM_PATH__`, `capture-materialize --home="$HOME"`, and `refresh-servers --home="$HOME"`).
- `GENERATED_BIN_DIR="$HOME/.yolo/bin"` (runtime `$HOME`, matching `e.GeneratedBinDir()`).

Deriving `OVERRIDE_FILE` and `GENERATED_BIN_DIR` from `$HOME` guarantees that the fast-path file check, `--home="$HOME"`, and `--generated-bin-dir="$GENERATED_BIN_DIR"` always agree on the same home directory.

**Zero-overhead fast path:** when neither `[ -e "$OVERRIDE_FILE" ]` nor `[ -L "$OVERRIDE_FILE" ]` holds, the launcher spawns no extra subprocess and executes its existing path verbatim.

**Go resolver (`yolo internal dev-override-resolve`):** when `$OVERRIDE_FILE` exists (including a dangling symlink, caught by `[ -L ]`), the launcher calls:

```bash
YOLO_BYPASS_SHIMS=1 yolo internal dev-override-resolve \
    --home="$HOME" --bin="$BIN" --owner="$OWNER_PACK" --generated-bin-dir="$GENERATED_BIN_DIR"
```

`dev-override-resolve` requires `--bin` and `--owner`, and accepts optional `--home` and `--generated-bin-dir` (defaulting to `entrypoint.JailEnvFromOS().Home` and `filepath.Join(home, ".yolo", "bin")` when omitted, and rejecting explicit empty values with exit `12`).

Using a single Go helper (sharing `internal/entrypoint/devoverride.go` with boot reconciliation and the CLI) avoids brittle shell JSON parsing, enforces `O_NOFOLLOW` regular-file reads and `GeneratedBinDir()` rejection, and makes the parser fuzz-testable (`FuzzParseDevOverrideRecord`).

Resolver exit codes (contract between `internal/cli` and `sourceLauncherTemplate`):

| Exit code | Meaning | Stdout | Stderr |
| :--- | :--- | :--- | :--- |
| `0` | Valid override; target exists and is executable | Clean absolute target path (single line) | Empty |
| `10` | No override file present (race with `clear`) | Empty | Empty |
| `11` | Valid record, but target is missing, a directory, or not executable (**stale**) | Empty | One-line diagnostic naming `<target>` |
| `12` | Unreadable, symlink, oversized, invalid JSON, schema error, target under `~/.yolo/bin`, or `owner_pack` mismatch (**corrupt**) | Empty | One-line diagnostic naming the failure |
| Any other status, or `0` with empty stdout | The resolver itself failed: `yolo` is not on `PATH` (`127`), or it is a build without this verb | Ignored | The launcher adds its own line: the override could not be read |

The launcher treats that last row exactly as corrupt (`12`) in every mode of [SDO-D4](#SDO-D4). It captures the status explicitly, because the script runs under `set -euo pipefail` and a bare failing command substitution would end it before the mode rules apply.

**Preserved pre-exec contract on normal execution (exit `0`):**

1. **Skipped:** the empty-`$KEY` refusal and `_yolo_needs_materialize` / `capture-materialize` (so local development works even when the host fork build failed or is behind, and `PRODUCES` is never clobbered).
2. **Preserved:** `treeGateShell` (patched-extension gate), `_refresh_servers` (skipped on `_YOLO_PROBE=1` as today), `prelaunchRefreshCallShell`, `agentEnvShellFn`, `agentAuthPrelaunchShellFn`, `compileCacheShellFn`, `sandboxTmpdirEnvShellFn`, `_yolo_launch_argv "$@"` (`LAUNCH_FLAGS`), and `__YOLO_EXEC_PREFIX__`.
3. **Re-entry guard (`_YOLO_LAUNCHER_ACTIVE`):** if an overridden binary spawns itself recursively via `PATH`, the re-entry branch (`forklauncher.go:279-287`) also checks `$OVERRIDE_FILE` via `dev-override-resolve` and execs `$OVERRIDE_TARGET` (or fails closed with exit `1` on stale/corrupt), so recursive invocation never silently drops back to `$REAL_BIN`. While an override file is present, the mode rules of [SDO-D4](#SDO-D4) apply in this branch too, so an update or install-only call made from inside the overridden program still exits `0` and runs nothing. With no override file the branch is unchanged. A target that is a wrapper script calling `<bin>` by name therefore reaches itself again: a wrapper must name the binary it wraps by absolute path.
4. **Clean stdio on successful exec:** normal `exec` prints no extra banner to stdout or stderr so TUIs (like `pi-native-tui`) and machine-parsed CLI output stay intact; loudness lives at `set`, boot reconciliation, `_yolo_ready`, `ls`, and every failure path.

### 2.4 <a id="SDO-D4"></a>SDO-D4: Invocation mode precedence (`YOLO_PACK_UPDATE=1` vs `YOLO_INSTALL_ONLY=1`) and fail-closed execution

`_yolo_ready` (`internal/entrypoint/shell.go:593,598`) invokes every launcher with **both** `YOLO_PACK_UPDATE="$_update"` and `YOLO_INSTALL_ONLY=1`. Although `readinessChecks` (`internal/entrypoint/readiness.go:240-245`) currently passes `_update=0` for `InstallKindSource`, a caller or future update-readiness path can pass both `YOLO_PACK_UPDATE=1` and `YOLO_INSTALL_ONLY=1` together. If that combination returned `1` on a corrupt or stale record, `_yolo_ready` would refuse jail startup and make the jail-side repair command (`yolo programs override clear <bin>`) unreachable.

**Precedence rule:**

1. **`YOLO_PACK_UPDATE=1` is evaluated first and takes precedence over `YOLO_INSTALL_ONLY=1`** (matching existing `sourceLauncherTemplate` at `forklauncher.go:297` and the npm/native launchers in `shims.go`).
2. **Neither `YOLO_PACK_UPDATE=1` (alone or combined with `YOLO_INSTALL_ONLY=1`) nor `YOLO_INSTALL_ONLY=1` (alone) ever exits non-zero because of a dev override (valid, stale, or corrupt), and neither ever materializes or executes a binary while an override file is present.** Both print a loud disclosure or warning naming `yolo programs override clear <bin>` to stderr and exit `0`, guaranteeing the jail always boots so the user can rebuild or repair inside it.
3. **Normal execution (`YOLO_PACK_UPDATE != 1` and `YOLO_INSTALL_ONLY != 1`) always fails closed (`exit 1`)** on a stale or corrupt override record, printing the reason and `yolo programs override clear <bin>` to stderr, and **never** silently falls back to `$REAL_BIN` or re-materializes `$KEY`.

Complete truth table:

| `YOLO_PACK_UPDATE` | `YOLO_INSTALL_ONLY` | No override (`rc=10` / absent) | Valid override (`rc=0`) | Stale override (`rc=11`) | Corrupt / owner-mismatch (`rc=12`) |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `1` | `0` | Existing fork update note; exit `0` | Fork update note + active-override disclosure + `clear` cmd; exit `0` | Fork update note + stale warning + `clear` cmd; exit `0` | Fork update note + corrupt warning + `clear` cmd; exit `0` |
| `1` | `1` | Existing fork update note; exit `0` (`YOLO_PACK_UPDATE=1` wins) | Fork update note + active-override disclosure + `clear` cmd; exit `0` (`YOLO_PACK_UPDATE=1` wins) | Fork update note + stale warning + `clear` cmd; exit `0` (`YOLO_PACK_UPDATE=1` wins) | Fork update note + corrupt warning + `clear` cmd; exit `0` (`YOLO_PACK_UPDATE=1` wins; boot never bricked) |
| `0` | `1` | Existing materialize `$KEY`; exit `0`/`1` | Skip materialize + disclosure + `clear` cmd to stderr; exit `0` | Skip materialize + stale warning + `clear` cmd; exit `0` (boot never bricked) | Skip materialize + corrupt warning + `clear` cmd; exit `0` (boot never bricked) |
| `0` | `0` | Existing materialize `$KEY` + exec `$REAL_BIN` | Skip materialize + pre-exec contract + exec `$OVERRIDE_TARGET` | Refuse (no fallback, no materialize) + rebuild/`clear` cmd; exit `1` | Refuse (no fallback, no materialize) + `clear` cmd; exit `1` |

### 2.5 <a id="SDO-D5"></a>SDO-D5: Boot reconciliation, owner-pack identity check, multi-tab coherence, and jail restarts

- **Multi-tab and attach coherence:** because `~/.local/state/yolo/dev-overrides/<bin>.json` is read at invocation time by `~/.yolo/bin/launch/<bin>`, running `yolo programs override set` or `clear` in one tab takes effect immediately on the next invocation of `<bin>` in every other tab, subshell, subagent, and `yolo` attach session — no restart or launcher regeneration required.
- **Jail restart reconciliation (`ReconcileDevOverrides(e)`):** `GenerateAgentLaunchers(e)` builds the exact map `eligible[bin] = sourceOwner(inst, d)` for every program that actually received a source launcher during this boot, then runs `ReconcileDevOverrides(e, eligible)` before returning:
  1. **Valid record, `bin` in `eligible`, and `record.OwnerPack == eligible[bin]`:** **keep** the record and print a boot notice (`Note: dev override active for <bin> (<owner_pack>) -> <target>; clear with: yolo programs override clear <bin>`).
  2. **Valid record, `bin` NOT in `eligible`** (declaring pack removed, delivery changed from `source`/`pack` to `npm`/`native`/`brew`, or launcher declined by shadow/platform/private-client): **prune** (`os.Remove`) the record and print a boot notice naming `<bin>` and its prior `owner_pack`.
  3. **Valid record, `bin` in `eligible`, and `record.OwnerPack != eligible[bin]`** (same-name pack replacement — e.g. fork pack `A` was removed and fork pack `B` now declares the same source-built binary name `<bin>`, or a fork was swapped from `matt-pi` to `other-pi`): **prune** (`os.Remove`) the record and print a boot notice (`Note: cleared dev override for <bin>: owner pack changed (<old> -> <new>)`). Pack `A`'s local binary never survives to run in place of pack `B`'s build.
  4. **Corrupt record (symlink, unreadable, invalid JSON, schema error):** **do not silently delete**; emit a loud boot warning naming the file and `yolo programs override clear <bin>`. Because [SDO-D4](#SDO-D4) exits `0` during `_yolo_ready`, the jail starts cleanly so the user can inspect or run `yolo programs override clear <bin>`, while any attempt to execute `<bin>` fails closed (`exit 1`).

### 2.6 <a id="SDO-D6"></a>SDO-D6: Jail-side CLI UX under `yolo programs override` and `yolo programs ls`

`yolo programs` (`internal/cli/programs.go`) is already the jail-side program management command (gated on `YOLO_PACK_ROOT` via `programsEnv`, working identically on container and `macos-user` jails). Dev overrides add one subcommand group:

```text
yolo programs override                       # print usage (interrogating a tool does no work)
yolo programs override ls                    # read-only table of active overrides & health (aliases: list, status)
yolo programs override set <bin> <path>      # bind source-built <bin> to local executable <path>
yolo programs override clear <bin>           # remove override for <bin> (guaranteed repair verb, even if corrupt)
yolo programs override clear --all           # remove all override files in this jail (including corrupt ones)
```

- **Host guard:** running `set`, `clear`, or `ls` outside a jail (`YOLO_PACK_ROOT == ""`) refuses cleanly (`exit 1` for mutating `set`/`clear`, informational `exit 0` for read-only `ls` matching `yolo programs ls`) and tells the user to run inside the jail.
- **`set <bin> <path>` validation:**
  1. Validates `packdecl.ValidBinName(bin)`.
  2. Resolves the jail's eligible source-built map (`eligible[bin] = owner_pack`); refuses (`exit 1`) if `<bin>` is undeclared or is not `InstallKindSource` (naming its actual kind when declared).
  3. Checks `filepath.Join(e.LiveDir(), bin)`; refuses (`exit 1`) if a host live-upgrade overlay shadows `LaunchDir()` ([SDO-D2](#SDO-D2)).
  4. Converts `<path>` with `filepath.Abs` + `filepath.Clean` (so relative paths like `./target/release/pi-native-tui` work naturally), refuses if the lexical path or `EvalSymlinks` realpath is inside `e.GeneratedBinDir()`, and verifies the target exists, is not a directory, and has at least one executable bit (`mode & 0111 != 0`).
  5. Writes `~/.local/state/yolo/dev-overrides/<bin>.json` atomically and prints `<bin>`, `<owner_pack>`, `<absPath>`, immediate multi-tab effect, and the `yolo programs override clear <bin>` command.
- **`clear <bin>` / `clear --all`:**
  - `clear <bin>` validates `ValidBinName(bin)` and unlinks `<bin>.json` unconditionally — even if the file is corrupt, a dangling symlink, or its pack was removed — so it is always a working repair verb. Idempotent (`exit 0`) when no override is set.
  - `clear --all` removes every entry in `DevOverrideDir(e.Home)` (ignoring `os.ErrNotExist`).
  - Does not run `capture-materialize` inline; tells the user that the next invocation of `<bin>` will verify and run (or re-materialize, if `PRODUCES` was modified) the pack build.
- **`yolo programs ls` integration:** appends a **Dev overrides** section whenever `DevOverrideDir(e.Home)` contains any entry, rendered from the same pure status planner as `yolo programs override ls`.

---

## 3. Architecture: pure planning, effectful shell, and one-writer boundaries

### Pure vs. effectful split

| Layer | Component | Responsibility |
| :--- | :--- | :--- |
| **Pure** | `ParseDevOverrideRecord(data []byte, expectedBin string)` | Parse JSON (bounded to `64 KiB`), validate `version == 1`, `ValidBinName(bin)`, `bin == expectedBin`, non-empty `owner_pack`, clean absolute `target`, non-empty `set_at`. Fuzz-tested by `FuzzParseDevOverrideRecord`. |
| **Pure** | `ValidateDevOverrideTarget(target, generatedBinDir, resolvedTarget string, info fs.FileInfo, statErr error)` | Reject targets inside `generatedBinDir` (lexical or resolved), missing paths, directories, and non-executable files. |
| **Pure** | `PlanDevOverrideReconcile(entries []DevOverrideDiskEntry, eligible map[string]string)` | Deterministically partition on-disk entries into `Keep`, `Prune` (with reason: pack removed / kind changed / owner pack changed `old -> new`), and `Corrupt` (sorted by filename). |
| **Pure** | `PlanDevOverrideStatus(entries []DevOverrideDiskEntry, eligible map[string]string, liveBins map[string]bool, targetChecks map[string]TargetCheck)` | Classify each entry's health (`ok`, `stale`, `shadowed-by-live`, `owner-mismatch`, `corrupt`) for both `yolo programs override ls` and `yolo programs ls`. |
| **Effectful** | `ReadDevOverrideFile`, `WriteDevOverrideAtomic`, `RemoveDevOverride`, `ReconcileDevOverrides` | Confined `O_NOFOLLOW` reads, `0700`/`0600` atomic temp+rename writes, `os.Remove` pruning, and boot warning emission. |
| **Effectful** | `yolo internal dev-override-resolve` (`internal/cli`) | Thin CLI wrapper called by `sourceLauncherTemplate`; maps resolver outcomes to exit codes `0` / `10` / `11` / `12`. |
| **Effectful** | `yolo programs override` (`internal/cli`) | Thin CLI wrapper over `LoadJailPacks`, `EligibleSourcePrograms`, `WriteDevOverrideAtomic`, `RemoveDevOverride`, and `PlanDevOverrideStatus`. |

### One-writer rules and concurrency

- **`~/.yolo/bin/launch/<bin>`:** single writer is `GenerateAgentLaunchers(e)` at boot. `yolo programs override` never mutates `LaunchDir()`.
- **`~/.local/state/yolo/fork-keys/<bin>` and `PRODUCES`:** single writer is `~/.yolo/bin/launch/<bin>` under `_MAT_LOCK`, only when no override file is present.
- **`~/.local/state/yolo/dev-overrides/<bin>.json`:** written atomically by `yolo programs override set` (temp file in the same directory + `os.Rename`), removed by `yolo programs override clear` and by `ReconcileDevOverrides(e)` at boot (valid records whose program is no longer eligible or whose owner pack changed; never a stale or corrupt one). In a container, boot completes before user tabs start. On `macos-user` it does not: every new session of a setup runs the boot generators while earlier sessions of that setup keep running ([`UHG-D11`](../reference/jail-home.md#UHG-D11)). Reconciliation therefore re-reads a record immediately before pruning it and leaves it alone if its bytes changed since planning. The remaining window, between that read and the unlink, is accepted: its worst result is a just-set override that is pruned with a printed notice and can be set again. Concurrent `set` and launcher invocation see either the previous complete file or the new complete file, never partial JSON. A `clear` racing with launcher invocation yields `ENOENT` in `dev-override-resolve` (exit `10`), and the launcher falls through cleanly to normal pack execution.

### Degenerate inputs, bounds, existing state, and forbidden behavior

- **Absent `DevOverrideDir`:** treated as zero overrides everywhere; directory is created lazily on `set` (`0700`). No migration of existing jails or workspaces is required.
- **Oversized record (`> 64 KiB`):** read with `io.LimitReader(f, 64*1024+1)`; anything exceeding `64 KiB` is classified as corrupt (`rc=12`).
- **Symlink record or symlink `DevOverrideDir`:** refused via `O_NOFOLLOW` / `Lstat` and classified as corrupt (`rc=12`).
- **Non-`.json` stray files in `DevOverrideDir`:** ignored by `dev-override-resolve` (which reads only `<bin>.json`), surfaced as corrupt in `yolo programs override ls` / boot warning, and removed by `yolo programs override clear --all`.
- **Interaction with `InstalledOrphans` and `ReconcileInstalled`:** `InstalledOrphans` never scans `~/.local/state/yolo/dev-overrides/` and never treats a declared source-built binary in `~/.local/bin/<bin>` as an orphan. `ReconcileInstalled` remains informational (`exit 0`).
- **Forbidden behavior:**
  - Never silently fall back to the cached fork build when an override record is stale or corrupt during normal execution.
  - Never silently delete a corrupt override record at boot.
  - Never return non-zero from `YOLO_INSTALL_ONLY=1` or `YOLO_PACK_UPDATE=1` due to a stale or corrupt override record.
  - Never write override state under machine-shared `~/.cache`.
  - Never allow an override target inside `~/.yolo/bin/`.
  - Never allow an override for a blocked tool, private HTTP client, or non-source (`npm`/`native`/`brew`) program.

---

## 4. What done looks like

An operator inside a running jail whose workspace selects a source-built pack program (e.g. `pi-native-tui` from `matt-pi`) can:

1. Build their local binary (e.g. `cargo build --release` → `/workspace/target/release/pi-native-tui`, or `go install` → `~/go/bin/<bin>`), run `yolo programs override set pi-native-tui ./target/release/pi-native-tui`, and immediately run `pi-native-tui` in the same tab, in another tab, in a subshell, and in a freshly attached session — running their local binary every time without `~/.yolo/bin/launch/pi-native-tui` re-materializing the cached fork build.
2. Rebuild the local binary repeatedly in place and immediately observe the new build on `PATH` across all tabs without re-running `override set`.
3. Inspect active overrides and their health via `yolo programs override ls` and `yolo programs ls` (including `shadowed-by-live` if the host ran `yolo pack upgrade`).
4. Restart the jail (`yolo stop && yolo` or `yolo --update`):
   - Same owner pack selected → override persists with a loud boot notice, and `_yolo_ready` skips materialization without clobbering.
   - Declaring pack removed, delivery kind changed, or replaced by a different pack declaring the same binary name → boot prunes the override with a clear notice and delivers the new pack's build.
   - Corrupt or stale override record → jail still boots cleanly (even under `YOLO_PACK_UPDATE=1 YOLO_INSTALL_ONLY=1`), normal execution of `<bin>` fails closed with `yolo programs override clear <bin>`, and running `clear` repairs it.
5. Run `yolo programs override clear pi-native-tui` and immediately have the next invocation of `pi-native-tui` run (and if needed re-materialize) the host-admitted pack build.

---

## 5. Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="SDO-D1"></a>`SDO-D1` | *(Designer decision, reversible by owner)* Store dev overrides in per-setup `~/.local/state/yolo/dev-overrides/<bin>.json` (`version: 1`), atomically written and `O_NOFOLLOW`-read, bound to `owner_pack` (`sourceOwner(inst, d)`), forbidding targets inside `~/.yolo/bin/` while allowing both workspace and `PRODUCES` targets. | 2026-12-24 | [§2.1](#21-sdo-d1-per-setup-override-state-in-localstateyolodev-overridesbinjson-bound-to-the-winning-owner-pack) | — |
| <a id="SDO-D2"></a>`SDO-D2` | *(Designer decision, reversible by owner)* Restrict dev overrides to eligible `InstallKindSource` programs; keep `BootPath` order (`block → live → launch`) unchanged; refuse `set` when `~/.yolo/bin/live/<bin>` shadows `LaunchDir()` and report `shadowed-by-live` in `ls`. | 2026-12-24 | [§2.2](#22-sdo-d2-eligibility-path-precedence-and-interaction-with-yolobinlive) | — |
| <a id="SDO-D3"></a>`SDO-D3` | *(Designer decision, reversible by owner)* Gate launcher override resolution behind a zero-overhead file/symlink existence check, delegate parsing/validation to `yolo internal dev-override-resolve`, preserve pre-exec launcher contract (tree gate, servers, env, auth, `LAUNCH_FLAGS`, `_YOLO_LAUNCHER_ACTIVE` re-entry), and keep normal exec stdio clean. | 2026-12-24 | [§2.3](#23-sdo-d3-source-launcher-fast-path-go-resolver-helper-and-preserved-pre-exec-contract) | — |
| <a id="SDO-D4"></a>`SDO-D4` | *(Designer decision, reversible by owner)* `YOLO_PACK_UPDATE=1` takes precedence over `YOLO_INSTALL_ONLY=1`; both modes exit `0` with loud warnings on valid/stale/corrupt overrides so `_yolo_ready` (including `yolo --update`) never bricks jail boot or locks out `clear`, while normal execution fails closed (`exit 1`) with no silent fallback. | 2026-12-24 | [§2.4](#24-sdo-d4-invocation-mode-precedence-yolo_pack_update1-vs-yolo_install_only1-and-fail-closed-execution) | — |
| <a id="SDO-D5"></a>`SDO-D5` | *(Designer decision, reversible by owner)* Reconcile dev overrides at boot in `GenerateAgentLaunchers` against `eligible[bin] = sourceOwner(inst, d)`: keep matching `(bin, owner_pack)` with boot disclosure, prune removed/changed-kind/changed-owner-pack overrides (preventing pack A's override from surviving replacement by pack B), and warn without deleting corrupt records. | 2026-12-24 | [§2.5](#25-sdo-d5-boot-reconciliation-owner-pack-identity-check-multi-tab-coherence-and-jail-restarts) | — |
| <a id="SDO-D6"></a>`SDO-D6` | *(Designer decision, reversible by owner)* Expose jail-side UX under `yolo programs override` (`ls`, `set <bin> <path>`, `clear <bin>`, `clear --all`) gated on `YOLO_PACK_ROOT`, and surface active overrides in `yolo programs ls`. | 2026-12-24 | [§2.6](#26-sdo-d6-jail-side-cli-ux-under-yolo-programs-override-and-yolo-programs-ls) | — |
