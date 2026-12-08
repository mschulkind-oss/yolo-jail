---
title: "herdr per-agent integration — vendored extensions delivered by the herdr pack"
status: accepted
stage: CURRENT
verified: 2026-12-08
verified_commit: d4170e8d1
covers:
  - packs/herdr/pack.toml
  - packs/herdr/provenance.json
  - packs/herdr/LICENSE
  - packs/herdr/files/pi/herdr-agent-state.ts
  - packs/herdr/files/omp/herdr-omp-agent-state.ts
  - packs/herdr/files/claude/herdr-agent-state.sh
  - packs/herdr/files/codex/herdr-agent-state.sh
  - packs/herdr/files/copilot/herdr-agent-state.sh
  - packs/herdr/files/agy/herdr-agent-state.sh
  - packs/herdr/files/opencode/plugins/herdr-agent-state.js
  - packs/herdr/files/opencode/herdr-tui-session.js
  - packs/herdr/files/opencode/herdr-opencode/tui.js
  - packs/executables.txt
  - packs/codex/pack.toml
  - packs/agy/pack.toml
  - packs/opencode/pack.toml
  - packs/herdr_test.go
  - scripts/refresh-herdr-pack.sh
  - internal/packdecl/contributes.go
  - internal/packload/mergedest.go
  - internal/packload/provenance.go
  - internal/packoverlay/packoverlay.go
  - internal/agentcfg/builtin.go
  - internal/agentcfg/listcontrib.go
  - internal/render/surface.go
  - internal/entrypoint/hostfilesadopt.go
  - internal/entrypoint/hostfilestree.go
  - internal/entrypoint/prism.go
  - internal/cli/applyhostfiles.go
  - internal/cli/pack.go
  - internal/cli/run/herdragent.go
  - internal/cli/run/herdrresume.go
  - internal/cli/run/packfiles.go
  - internal/cli/check/packs.go
  - internal/cli/check/section_herdr.go
tags: [herdr, packs, extensions, hooks, host-management, notches, pi, evergreen]
summary: "How the shipped `herdr` pack delivers herdr's per-agent integrations for all seven covered agents byte-for-byte from a pinned herdr release, rendering them through `files`, `config-list`, and `config-overlay` on the host under `host_management = \"own\"` and in jails alike, with G1–G6 core primitives, an opt-in activation hint, C4 jail resume, and a `yolo check` install-over-ours probe."
---

# herdr per-agent integration — vendored extensions delivered by the herdr pack

**Status:** Verified 2026-12-08 against `d4170e8d1`. **Slices 1–3 are built**: the shipped `herdr`
pack (`packs/herdr/`) vendors all 7 covered agents (`pi`, `omp`, `opencode`, `claude`, `codex`,
`copilot`, `agy`) / 9 `v0.9.5` assets byte-for-byte with `provenance.json` and Apache-2.0
`LICENSE`, supported by G1 `${home}`/`${home_sq}`, G2 `remove_matching`, G3 `when_pack`, G4
provenance-aware host adoption/upgrade/preservation, G5 agent-owned surfaces (`codex/hooks`,
`agy/hooks`, `opencode/cli`), G6 `host_only`/`jail_only` notch gates, the launcher's one-line
activation hint ([HAI-D10](#HAI-D10)), C4 jail-pane resume (`internal/cli/run/herdrresume.go`),
`scripts/refresh-herdr-pack.sh`, the offline digest tripwire (`packs/herdr_test.go`), and the
`yolo check` install-over-ours probe (`internal/cli/check/section_herdr.go`). MEASURED: `herdr
0.9.5` installer byte-equality, idempotence, and status checks (2026-11-26, headless in scratch
homes); `herdrProbeReport` passed 7/7 `current` with zero diff against the real `herdr 0.9.5`
binary (2026-12-03); offline unit and call-site tests for G1–G6, the activation hint, the digest
tripwire, and the `yolo check` probe. UNBUILT / UNMEASURED: real-herdr live-state pane
observation, Mac witnesses, optional scheduled CI drift job, render-time harvest fallback, and
gated Slice 4 (C2 file-tail channel) — see [Gated follow-ups and unmeasured items](#gated-follow-ups-and-unmeasured-items).

The shipped `herdr` pack delivers herdr's per-agent integrations directly from yolo without
importing host files that herdr's installer wrote and without depending on any upstream change in
herdr. Because the vendored bytes and config entries match what `herdr integration install` writes
byte-for-byte, yolo and herdr's installer agree on one copy under `host_management = "own"`, and
re-running herdr's installer is a no-op.

| Part | Lives in |
| :--- | :--- |
| Shipped `herdr` pack manifest, 9 vendored `v0.9.5` assets, provenance, license, exec bits | `packs/herdr/pack.toml`, `packs/herdr/files/`, `packs/herdr/provenance.json`, `packs/herdr/LICENSE`, `packs/executables.txt` |
| Refresh script and offline digest tripwire | `scripts/refresh-herdr-pack.sh`, `packs/herdr_test.go` |
| G1 `${home}` / `${home_sq}` per-notch home expansion | `internal/agentcfg/builtin.go`, `internal/render/surface.go`, `internal/entrypoint/prism.go` |
| G2 `remove_matching` pattern removal in `config-list` | `internal/packdecl/contributes.go`, `internal/agentcfg/listcontrib.go` |
| G3 `when_pack` owner-gating and G4 `provenance` loading | `internal/packdecl/contributes.go`, `internal/packload/mergedest.go`, `internal/packload/provenance.go`, `internal/cli/pack.go` |
| G5 agent-owned surfaces (`codex/hooks`, `agy/hooks`, `opencode/cli`) | `packs/codex/pack.toml`, `packs/agy/pack.toml`, `packs/opencode/pack.toml` |
| G6 `host_only` / `jail_only` notch gates | `internal/packdecl/contributes.go`, `internal/packoverlay/packoverlay.go`, `internal/cli/run/packfiles.go` |
| Pure host-file classification and effectful adopt/archive-replace/refuse | `internal/entrypoint/hostfilesadopt.go`, `internal/entrypoint/hostfilestree.go`, `internal/cli/applyhostfiles.go` |
| Launcher opt-in activation hint (`HAI-D10`) and C4 jail-pane resume | `internal/cli/run/herdragent.go`, `internal/cli/run/herdrresume.go` |
| `yolo check` install-over-ours probe (`HAI-D4`) | `internal/cli/check/section_herdr.go`, `internal/cli/check/packs.go` |

**Reads with:**

- [`herdr-integration.md`](herdr-integration.md#per-agent-herdr-extensions) (what each herdr
  integration reports, host pane registration, C4 resume, linked-worktree git mounts, two writers
  on one config file; this reference supersedes its option 3 and owns
  [OQ-HR5](#OQ-HR5)–[OQ-HR7](#OQ-HR7) and [OQ-HR9](#OQ-HR9)).
- [`pack-system.md`](pack-system.md) (`files`, `config-list`, the host copy).
- [`config-ownership.md`](config-ownership.md) (`host_management`, capture and adoption).
- [`host-import-exclusions.md`](host-import-exclusions.md) (why its filter cannot serve here).
- [`../design/agent-event-watchers.md`](../design/agent-event-watchers.md) (its Claude
  `SessionStart` hook shares the list `herdr` appends to).

**Defined terms.** A **notch** is a confinement setting: a container jail, `macos-user`, or none
(`yolo host`). A **pin** is the herdr release whose files the pack holds. **Vendored** means the
pack's repository holds the files. A **harvest** is running herdr's own installer into a throwaway
home and keeping what it wrote. **Adopt** means recording yolo ownership of an already-present
file without changing its bytes. A **channel** is the path by which an installed extension or hook
reaches herdr's socket. **Drift** is the pin falling behind the herdr binary the user runs.

---

## How the herdr pack works

Five principles govern the pack, derived from the owner's 2026-11-26 rulings
([Why it's this way](#why-its-this-way)):

- **P1. yolo renders; yolo never imports.** The bytes come from a source yolo controls, never from
  what herdr's installer left in a host directory.
- **P2. One declaration, every notch.** Each file is declared once. The host copy, the jail mount,
  and the `macos-user` overlay are produced by the existing renderers, so no notch carries
  herdr-specific rendering code.
- **P3. One copy.** What yolo writes equals what herdr's installer writes, byte-for-byte, so
  re-running the installer is a no-op.
- **P4. No upstream dependency.** Nothing depends on a herdr release, issue, or change.
- **P5. Every stop names its next step** ([`happy-path-principle.md`](happy-path-principle.md)).

### Opt-in activation and launcher hint

"Nothing is active by default" (`AGENTS.md`, [`PD-13`](loophole-grants.md#PD-13)). The `herdr`
pack is opt-in via `yolo pack add herdr` and is never auto-selected on `HERDR_ENV=1`
([HAI-D10](#HAI-D10)).

When the launcher's herdr arm (`maybeHintHerdrPack` in `internal/cli/run/herdragent.go`) sees
`HERDR_ENV=1`, `YOLO_NO_HERDR != 1`, `herdr` is not selected, and at least one selected pack is
covered by `herdr`, it prints one line on stderr (at most once per launch, writing no hidden state
file):

```text
herdr detected: add the integration with yolo pack add herdr
```

Adding the `herdr` pack or setting `YOLO_NO_HERDR=1` silences the line.

### Core pack primitives (G1–G6)

The pack uses six general pack-system primitives rather than any herdr-specific renderer branch:

- **G1 — Per-notch home tokens (`${home}`, `${home_sq}`):** `internal/agentcfg/builtin.go`
  expands `${home}` to the target's absolute home directory (`/home/agent` in a jail, the sandbox
  home under `macos-user`, the real `$HOME` on the host) and `${home_sq}` to the same path with
  single quotes escaped (`'` → `'"'"'`) for placement inside a single-quoted POSIX shell command,
  matching herdr's `bash '<abs>' session` quoting even for homes containing an apostrophe
  (`TestSubstituteHomeSingleQuoteMatchesHerdr`).
- **G2 — Pattern removal in `config-list` (`remove_matching`):** `internal/packdecl/contributes.go`
  and `internal/agentcfg/listcontrib.go` delete any array element containing a configured
  substring before applying `add` (keeping an element already equal to `add` in place so canonical
  entries do not reorder). This lets `herdr` replace differently-quoted host herdr entries under
  `own` and strip host-imported Claude herdr hooks from a jail's `readsHost` `settings.json`
  without touching other hooks ([HAI-D6](#HAI-D6)).
- **G3 — Owner-gating (`when_pack`):** a `[[files]]` contribution with `into` may declare
  `when_pack = "<pack-name>"` (`internal/packdecl/contributes.go`). `packload.ResolveDestinations`
  (`internal/packload/mergedest.go`) drops the contribution unless `<pack-name>` is selected, so
  selecting `herdr` without a given agent pack writes nothing and creates no agent directory.
  `when_pack` is allowed only on `files` with `into` and refused on destinations (`agent` set) and
  other kinds.
- **G4 — Upstream provenance (`provenance`):** a `[[files]]` contribution may name a
  pack-relative `provenance.json` driving host-side adoption, pristine-older archive-and-replace
  ([HAI-D12](#HAI-D12)), and newer-marker preservation ([HAI-D3](#HAI-D3)).
- **G5 — Agent-owned surfaces:** `packs/codex/pack.toml` declares `codex/hooks` (`hooks.json`),
  `packs/agy/pack.toml` declares `agy/hooks` (`.gemini/config/hooks.json`), and
  `packs/opencode/pack.toml` declares `opencode/cli` (`cli.json`).
- **G6 — Notch gates (`host_only`, `jail_only`):** `host_only = true` on `files`, `config-list`,
  and `config-overlay` withholds hook-only agents' files and entries from confined notches
  (container jails and `macos-user`, [HAI-D11](#HAI-D11)), while `jail_only = true` on
  `config-list` keeps G2's Claude hook cleanup active in jails without appending a replacement.

Each file lands at herdr's exact home path (for example `.pi/agent/extensions/herdr-agent-state.ts`,
not pi's package slot — [HAI-D8](#HAI-D8)). The pack carries a `description` explaining that it is
inert outside a herdr pane, and ships no briefing (no agent reads the extension, so a briefing
would spend context for nothing).

---

## Byte source, provenance, and drift detection

### Vendored pin and refresh script

`packs/herdr/` vendors herdr's integration files at a pinned release tag (`v0.9.5`, 9 files across
all 7 agents, with the 4 hook scripts registered in `packs/executables.txt`), alongside
`packs/herdr/provenance.json` (upstream name, tag, version, `marker_key`, per-file agent, `into`
path, SHA-256, marker version, and `pristine_older` digest map) and herdr's Apache-2.0
`packs/herdr/LICENSE` ([HAI-D1](#HAI-D1)).

`scripts/refresh-herdr-pack.sh` is the single writer of both the vendored files and
`provenance.json`: it runs `env -i HOME=<scratch> herdr integration install <agent>` into a
throwaway home, copies the output into `packs/herdr/files/`, records the new SHA-256 and marker
version, and rolls any superseded older SHA-256 into `pristine_older` so G4 can still recognize
and safely upgrade pristine older files.

`TestHerdrPackProvenanceDigestTripwire` (`packs/herdr_test.go`) gates every CI run offline: every
vendored file in `packs/herdr/` must hash to the SHA-256 recorded in `provenance.json`, carry its
recorded `HERDR_INTEGRATION_VERSION=` marker, and be declared in `packs/herdr/pack.toml` beside
`provenance.json` and `LICENSE`.

### `yolo check` install-over-ours probe

No launch runs `herdr` to check integration drift. Instead, when `herdr` is selected, `yolo check`
runs `herdrProbeReport` (`internal/cli/check/section_herdr.go`, invoked from
`internal/cli/check/packs.go`, [HAI-D4](#HAI-D4)):

1. Renders the pack's active `files` and config contributions (after G3 `when_pack` filtering) into
   a throwaway scratch `HOME` removed on every exit path (including timeout), setting
   `PI_CONFIG_DIR=$HOME/.oh-omp` so `herdr` probes `omp` at yolo's `.oh-omp/agent/extensions/`
   path.
2. Runs `herdr integration status` and `herdr integration install <agent>` against that scratch
   home, each subprocess bounded by a 10-second timeout (`herdrProbeTimeout`).
3. Compares the scratch tree before and after `install`: any difference means yolo's pin differs
   from what the user's `herdr` binary would write (bytes, marker, entry shape, or path).
4. Reports one of three actionable findings ([P5](#how-the-herdr-pack-works)), without touching
   any user file or failing `yolo check` on an inconclusive probe:
   - *behind:* `herdr <ver> expects the <agent> hook at v<want>; yolo's pin is v<have>. yolo left the files herdr wrote. The pin refreshes with yolo's next release: run yolo update.`
   - *different entry / drift:* `herdr's installer would add a second SessionStart entry for <agent>, so yolo's entry differs from herdr's. Nothing was changed. This is a yolo bug: the pin and herdr <ver> disagree on the entry's shape; run yolo update.` (or the corresponding file-diff wording for extension-only agents).
   - *inconclusive:* `could not run herdr's installer probe (<reason>); your files were not touched.`

Running `herdrProbeReport` against the real `herdr 0.9.5` binary with all 7 agent packs selected
passed 7/7 `current` with zero diffs (2026-12-03).

Inside a jail `herdr` is not on `PATH`, and the row says so, naming the host as the place to run
it. Under `host_management = "none"` (or unset), `yolo check` notes that yolo does not manage host
files and `herdr integration install` stays the user's path.

### What breaks on a new herdr release

| Event | Vendored pin (built) | Render-time harvest fallback (unbuilt) |
| :--- | :--- | :--- |
| herdr bumps an integration's version, bytes only | herdr marks yolo's files `outdated` and prints the notice after `herdr update`. If the user runs herdr's installer, the file becomes newer than the pin and yolo leaves it ([HAI-D3](#HAI-D3)). Until the pin refreshes, delivered bytes are older than herdr expects but still speak the protocol. | New bytes are rendered directly. |
| herdr changes an entry's shape (matcher, timeout, quoting, key) | The entry no longer equals herdr's, so the installer adds a second one; the `yolo check` probe reports the difference. | The entry is read from the installer's own output. |
| herdr moves or renames an asset or directory | The pin's destination is wrong and the probe's install writes elsewhere, so the probe reports a difference. | Destination is read from where the installer wrote. |
| herdr changes the installer's CLI or `HOME` handling | No effect on a launch; the probe reports inconclusive. | Harvest fails, falls back to the pin, and says so. |
| herdr changes the socket protocol (`protocol` is 22 in `v0.9.5`) | Old extensions may fail silently (every guard is `exit 0`). Only a real herdr pane detects this ([Gated follow-ups and unmeasured items](#gated-follow-ups-and-unmeasured-items)). | Same. |

---

## Host-notch ownership and existing files

The host invariant: **after `yolo host apply`, `herdr integration install <agent>` changes
nothing** ([HAI-D2](#HAI-D2)).

Under `host_management = "none"` (or unset), yolo writes nothing into the real home and
`yolo host apply` says so naming the key ([`config-ownership.md`](config-ownership.md#the-unset-state)).
Under `host_management = "own"`, a `[[files]]` contribution declaring `provenance = "provenance.json"`
(G4, `internal/packdecl/contributes.go`) classifies any existing regular file at the destination
before touching it:

| What is on disk | What yolo does | The line it prints |
| :--- | :--- | :--- |
| Nothing | Writes the pin's file and appends the config-list entry. | `herdr/files  wrote ~/.pi/agent/extensions/herdr-agent-state.ts` |
| A regular file with the pin's exact bytes, yolo has no record | **Adopts**: records ownership and digest, writes nothing. | `adopted ~/.pi/…  already herdr's v9 file; left as is` |
| A regular file herdr wrote at an **older** marker, provably pristine (SHA-256 in `provenance.json`'s `pristine_older` table) | Archives the old copy under the standard `files` archive, writes the pin's bytes, and records ownership and digest ([HAI-D12](#HAI-D12)). | `replaced … (archived to <path>)` |
| A regular file at a **newer** marker than the pin (even if yolo previously owned the path) | Leaves it untouched, never downgrades ([HAI-D3](#HAI-D3)), and does not record it as yolo's. | `left ~/.claude/hooks/…  herdr's v12 is newer than yolo's v11 pin; run yolo update` |
| A regular file whose bytes match neither the pin nor `pristine_older` (user edit, or unknown origin without a newer marker), or a symlink at the destination path | Refuses untouched (never follows a symlink — [`no-symlink-guessing-principle.md`](no-symlink-guessing-principle.md)), and names the next step. | `refused … differs from every herdr release; to let yolo manage it: mv it aside, then run yolo host apply` |
| A config-list entry equal to the pin's | The entry list already holds it ([config-list equality](pack-system.md#adding-entries-to-an-array-config-list), first occurrence wins); no second copy. | none |
| A herdr config-list entry that differs (older path, other quoting) | G2 (`remove_matching`) removes entries whose command names `herdr-agent-state` (leaving non-herdr entries untouched), then appends the pin's. | `replaced herdr's SessionStart entry` |
| The user ran `herdr integration uninstall` while `herdr` is selected | The next apply writes it back. Selecting the pack is the standing intent; the line says how to stop. | `restored … ; to stop managing herdr's files run yolo pack remove herdr` |

**Pure vs. effectful split.** `ClassifyExistingHostFile` (`internal/entrypoint/hostfilesadopt.go`)
is the pure decision function over source bytes, existing regular-file bytes, and provenance
metadata (`HostFileIdentical`, `HostFileNewerMarker`, `HostFilePristineOlder`,
`HostFileUnmatched`). `lstat` (refusing symlinks without following them), archive-first writes,
atomic replacement, and ownership record updates live in the effectful shell
(`internal/entrypoint/hostfilestree.go`, `internal/cli/applyhostfiles.go`).

**Concurrent writers.** If `herdr integration install` and `yolo host apply` run concurrently, both
write identical bytes for the extension files, so last-writer-wins produces no byte change. For
JSON config edits (`settings.json`), both edit the same file; concurrent read-modify-write
interleaving against herdr's `write_config` has not been measured
([`herdr-integration.md`](herdr-integration.md#two-writers-on-one-agent-config-file)).

---

## Behavior by notch and jail boundaries

Every herdr extension and hook exits immediately without `HERDR_ENV=1`, `HERDR_SOCKET_PATH`, and
`HERDR_PANE_ID`. State-authority extensions (`pi`, `omp`, `opencode`) therefore render identically
on every notch and **the environment decides what is live** ([HAI-D5](#HAI-D5)). Hook-only agents
(`claude`, `codex`, `copilot`, `agy`) are withheld from jails by G6 ([HAI-D11](#HAI-D11)), while
G2 strips any host-imported Claude herdr hook from a jail's `readsHost` `settings.json`
([HR-D9](herdr-integration.md#HR-D9), [HAI-D6](#HAI-D6)).

| Notch | What yolo renders | `HERDR_*` reaches the agent? | Extension state | Hook session ids |
| :--- | :--- | :--- | :--- | :--- |
| **Host, `host_management = own`** | Written into the real home by `yolo host apply`, with G4 record and archive | **Yes**, carried through `yolo host` ([`herdr-integration.md`](herdr-integration.md#behavior-by-notch)) | **Live.** Under `yolo host -- pi`, the per-launch session home links `extensions/` back to the real directory (`internal/cli/hostsessionhome.go`; UNMEASURED end-to-end) | **Live.** After a herdr restart, herdr types `claude --resume <id>`, which `host_wrappers` routes back through yolo ([`herdr-integration.md`](herdr-integration.md#behavior-by-notch)) |
| **Host, `none` or unset** | Nothing. `herdr integration install` stays the user's | Yes | Whatever herdr's installer wrote | Same |
| **Container jail** | State-authority extensions mounted `:ro` from the same declaration; hook-only agents withheld by G6 ([HAI-D11](#HAI-D11)); G2 strips any host-imported Claude herdr hook from `readsHost` `settings.json` | **No**: `TERM_PROGRAM` only ([HR-D2](herdr-integration.md#HR-D2)) | **Inert.** The guard returns at once; jails stay channel-less ([HAI-D9](#HAI-D9)) | **Withheld** ([HAI-D11](#HAI-D11)); jail pane resume is the launcher's C4 report (`internal/cli/run/herdrresume.go`) |
| **`macos-user`** | State-authority extensions overlaid into the sandbox home; hook-only agents withheld by G6 | **No**: `env -i` with a closed list ([`herdr-integration.md`](herdr-integration.md#behavior-by-notch)); the sandbox account could not open a `0600` host socket anyway | Inert | Withheld; launcher C4 report |
| **`seatbelt-self`** (run-as-you) | Host-like renderer (UNMEASURED) | UNMEASURED whether the closed list applies | Unknown until a Mac runs the witness | Unknown |

### Jail channel and resume options (C1–C5)

Jails stay channel-less ([HAI-D9](#HAI-D9)): no `HERDR_*` handle crosses into a jail
([HR-D2](herdr-integration.md#HR-D2)). Hook-only agents (`claude`, `codex`, `copilot`, `agy`) are
withheld from jails ([HAI-D11](#HAI-D11)) because herdr builds host-typed resume commands
(`claude --resume <id>`) from their session ids, which would launch host `claude` against a jail
conversation ([HR-D7](herdr-integration.md#HR-D7)); jail-pane resume uses **C4** instead
(`internal/cli/run/herdrresume.go`).

| ID | Mechanism | Crosses a handle? | Status |
| :--- | :--- | :--- | :--- |
| **C1** | Pack loophole relay over `loopback-tls` (`yolo internal daemon herdr-relay` + `yolo-jaild herdr-relay`) with a protocol filter | Jail-local socket + `HERDR_ENV=1` | Rejected ([HAI-D9](#HAI-D9)): widens jail surface and maintains a filter over a changing herdr API |
| **C2** | Launcher-side file tail under workspace `.yolo/` (yolo-written jail extension appends JSON lines; launcher validates closed state set and calls `herdr pane report-agent`) | **None** | **Gated future path** ([HAI-D9](#HAI-D9)): build only if a real-herdr measurement shows screen reading is insufficient |
| **C3** | In-band private escape sequence over the Linux-only TTY proxy (`internal/ttyproxy/ttyproxy.go`) | **None** | Not recommended: Linux-only and bypassed on non-TTY runs |
| **C4** | Host-built resume only (`yolo -- <agent> --continue` shaped, never an id from the jail, reported via `report-agent-session`) | **None** | **Built and chosen** ([HAI-D11](#HAI-D11), [HR-D11](herdr-integration.md#HR-D11)) in `internal/cli/run/herdrresume.go` |
| **C5** | Report-only Unix socket under `.yolo/` | None (but Unix sockets do not cross macOS VM boundaries, [`loophole-transport.md`](loophole-transport.md)) | Not recommended; strictly worse than C2 |

A nested jail cannot prove any of C1–C3 (reachability-shaped, `AGENTS.md`); only a real rootless
host with a herdr pane settles them.

---

## Measured herdr installer contract (v0.9.5)

Measured 2026-11-26 against nixpkgs' `herdr 0.9.5` binary under `env -i HOME=<scratch>` (no
server, no network, exit 0) and cross-checked against herdr's `v0.9.5` source:

- `herdr integration install <agent>` is a pure file edit requiring no running server or pane.
- It honors `HOME`, and for five agents a config-dir env var (`CLAUDE_CONFIG_DIR`, `CODEX_HOME`,
  `COPILOT_HOME`, `PI_CODING_AGENT_DIR`, `ANTIGRAVITY_CLI_CONFIG_DIR`); `opencode` honors `HOME`
  only.
- Every written file compares byte-identical (`cmp`) to herdr's `src/integration/assets/` at tag
  `v0.9.5` (`include_str!`ed into the binary).
- Each file carries `HERDR_INTEGRATION_ID=` and `HERDR_INTEGRATION_VERSION=` in its header.
  `herdr integration status` performs a `>=` comparison against the expected marker version, so a
  file newer than yolo's pin is reported current by herdr. `herdr update` runs
  `integration status --outdated-only` after replacing the binary.
- Hook-entry idempotence compares the **exact command string**, embedding the absolute hook path as
  `bash '<abs path>' session`. A `settings.json` holding the canonical Claude entry came back
  byte-identical; an entry using `~` came back with two `SessionStart` groups.
- Every extension and hook is inert without `HERDR_ENV=1`, `HERDR_SOCKET_PATH`, and `HERDR_PANE_ID`
  (Claude's hook also requires `python3` when live).

| yolo agent | herdr name | Files (relative to agent config dir) | Config edit | v0.9.5 marker | Reports | Notch |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `pi` | `pi` | `extensions/herdr-agent-state.ts` (6,694 B) | none | 9 | Live state, authority; session path | Host + jail |
| `omp` (`oh-omp`) | `omp` | `extensions/herdr-omp-agent-state.ts` (12,746 B) | none | 10 | Live state, authority | Host + jail |
| `opencode` | `opencode` | `plugins/herdr-agent-state.js` (6,520 B), `herdr-tui-session.js` (21,240 B), `herdr-opencode/tui.js` (219 B) | `tui.jsonc` `plugin: ["./herdr-tui-session.js"]`; `cli.json` `plugins: ["./herdr-opencode"]` | 13 | Live state, authority | Host + jail |
| `claude` | `claude` | `hooks/herdr-agent-state.sh` (3,070 B, exec) | `settings.json` `hooks.SessionStart`: `{"matcher":"^(startup|resume|clear|compact|fork)$","hooks":[{"type":"command","command":"bash '${home_sq}/.claude/hooks/herdr-agent-state.sh' session","timeout":10}]}` | 11 | Session id only | Host only (`jail_only` G2 cleanup in jails) |
| `codex` | `codex` | `herdr-agent-state.sh` (2,966 B, exec) | `hooks.json` `SessionStart` group; `[features] hooks = true` in `config.toml` | 10 | Session id only | Host only |
| `copilot` | `copilot` | `hooks/herdr-agent-state.sh` (2,697 B, exec) | `settings.json` `hooks.SessionStart`: `{"bash":"bash '${home_sq}/.copilot/hooks/herdr-agent-state.sh'","timeoutSec":10,"type":"command"}` | 4 | Session id only | Host only |
| `agy` | `agy` (`antigravity-cli`) | `hooks/herdr-agent-state.sh` (1,971 B, exec) | `hooks.json` key `herdr`: `PreInvocation` handler | 4 | Session id only | Host only |

Note on `codex`: starting in `v0.9.5`, herdr no longer installs Codex turn hooks and actively
strips older turn-hook entries during `install`. Note on `omp`: yolo's omp home is
`~/.oh-omp/agent` (`packs/omp/pack.toml`), whereas herdr's installer defaults to `~/.omp/agent`;
whether `oh-omp` loads `extensions/` from `~/.oh-omp/agent` is unmeasured.

---

## Gated follow-ups and unmeasured items

### Gated follow-ups (unbuilt)

1. **Slice 4 (gated) — C2 launcher-side file-tail channel**, built only if a real-herdr
   measurement shows screen reading is insufficient for jailed panes ([HAI-D9](#HAI-D9)).
2. **Optional scheduled informational CI drift job** comparing `packs/herdr/provenance.json`'s tag
   against `herdr.dev/latest.json` and running the probe where a herdr binary is available (never
   gating a landing or release).
3. **Render-time harvest fallback** ([HAI-D1](#HAI-D1)), built only if the `yolo check` probe
   fires for a real herdr release and a yolo release proves too slow to refresh the pin.

### Unmeasured

- Whether `yolo host -- pi` reaches `.pi/agent/extensions/herdr-agent-state.ts` through the
  per-launch session home (`internal/cli/hostsessionhome.go`) in a real run.
- Whether a real herdr pane shows live state from the yolo-delivered extension rather than screen
  reading.
- Whether `oh-omp` loads `extensions/` from `~/.oh-omp/agent/extensions/`.
- How herdr ranks a second reporting source on one pane, and whether a `yolo-jail` source's state
  is ignored.
- **Mac witnesses:** `env | rg HERDR` from inside an agent under both `seatbelt-self` and
  `seatbelt-yolo-account`, started from a herdr pane (`macos-user`'s inertness is inferred from the
  closed `env -i` list; `seatbelt-self` is unmeasured).
- Whether herdr's socket protocol (`22` at `v0.9.5`) remains stable across future herdr releases.

---

## Why it's this way

### Owner rulings (2026-11-26)

1. *"herdr wants to install extensions to each agent and seems like we could give some help here. I want as seamless as possible."*
2. *"this herdr stuff also needs to work with host management on, so can't just import from the host locations that herdr writes. we need to sidestep that somehow."* ([HR-D10](herdr-integration.md#HR-D10))
3. *"I want to explore everything we can do ourselves without involving upstream."*

Ruling 3 closed [OQ-HR8](herdr-integration.md#OQ-HR8): none of the upstream asks (a documented
report-only transport, an `omp` alias — already moot via `herdr_agent = "omp"` in
`packs/omp/pack.toml`, an `integration export` command, or a containers doc paragraph) are
pursued.

### Rejected alternatives

- **Own protocol-speaking equivalents on the host:** herdr grants state authority and builds resume
  plans only for the exact source strings `herdr:<agent>`. An imitation either impersonates herdr
  or loses state authority and resume, and creates duplicate hooks if the user also runs herdr's
  installer.
- **Cutting literals out of the `herdr` binary:** the `include_str!` assets sit adjacent with no
  delimiter, making binary layout scraping fragile where `herdr integration install` is a
  documented CLI command.
- **Git-sourced `files` tree (`source = git:...herdr@v0.9.5`):** that route builds pi extension
  packages in a capture jail ([`pi-extension-store-builds.md`](pi-extension-store-builds.md#the-declaration))
  and names no sub-path, so it would fetch an entire Rust repository at launch for ~58 KB of
  assets.
- **Release artifacts / crates.io:** herdr's release manifest ships only compiled binaries per
  OS/arch, and crates.io holds only an obsolete `0.1.0` crate from a different repository path.
- **Delivering pi's extension via pi's package slot (`.pi/agent/yolo-packs/herdr/`):** a user who
  already ran `herdr integration install pi` has the file in `extensions/`, which pi loads
  automatically, causing pi to load two copies ([HAI-D8](#HAI-D8)).

### Risks and mitigations

| Risk | Mitigation |
| :--- | :--- |
| The pin lags herdr and a codex-style change makes old entries wrong | The `yolo check` probe names it; refresh is one script and one commit; the harvest fallback is specified ([HAI-D1](#HAI-D1)). |
| A user's herdr installer and `yolo host apply` both run | Identical bytes make file writes a no-op ([HAI-D2](#HAI-D2)); all 7 agents verified zero-diff against `herdr 0.9.5`. |
| yolo replaces a user's file | Only a provably pristine older herdr file, archived first ([HAI-D12](#HAI-D12)); symlinks and user edits are refused untouched. |
| Vendored code runs in a user's agent | The extension is herdr's own, and `yolo pack footprint` discloses the pack's provenance and digests. |
| herdr's protocol changes and old extensions fail silently | Unmeasurable offline; the real-herdr human check detects it, and the extensions' own guards never break the agent. |
| A jail copy drifts from the host copy | One declaration, the same renderers (`filesslotparity_test.go`, `applyhostherdr_test.go`, `herdr_slices_test.go`). |

<a id="decision-ledger"></a>

### Decision ledger

`HAI-D1`–`HAI-D8` are designer decisions from 2026-11-26 inside the owner's 2026-11-26 rulings;
`HAI-D9`–`HAI-D12` are designer decisions from 2026-12-02 settling [OQ-HR5](#OQ-HR5),
[OQ-HR6](#OQ-HR6), [OQ-HR7](#OQ-HR7), and [OQ-HR9](#OQ-HR9). The owner may overturn any designer
decision.

| ID | Decision | Date |
| :--- | :--- | :--- |
| <a id="HAI-D1"></a>**HAI-D1** | **The byte source is a vendored pin of herdr's files at a tag, refreshed by a script that runs herdr's own installer into a scratch home. The fallback is a render-time harvest through that same installer, built only if the check row fires.** Own protocol-speaking equivalents are for what herdr ships nothing for. Cutting literals from the binary, a git-sourced tree, and release artifacts are rejected. | 2026-11-26 |
| <a id="HAI-D2"></a>**HAI-D2** | **yolo never edits, renames, or re-quotes herdr's bytes or entries.** The same filenames, paths, matcher, timeout, and `bash '<abs>' <action>` command, so herdr's installer is a no-op. | 2026-11-26 |
| <a id="HAI-D3"></a>**HAI-D3** | **yolo never downgrades.** A herdr-managed file at a marker newer than the pin is left alone and reported; yolo's pin fills only an absent file or, per [HAI-D12](#HAI-D12), a provably pristine older one. | 2026-11-26 |
| <a id="HAI-D4"></a>**HAI-D4** | **herdr judges the pin.** `yolo check` renders the pack into a scratch home and runs herdr's own `integration install` and `status` over it; no launch runs herdr for this. | 2026-11-26 |
| <a id="HAI-D5"></a>**HAI-D5** | **Rendering is identical on every notch for state-authority extensions; herdr's own environment guards decide what is live.** No per-notch rendering code; hook-only agents are withheld from jails by G6 ([HAI-D11](#HAI-D11)). | 2026-11-26 (amended 2026-12-02) |
| <a id="HAI-D6"></a>**HAI-D6** | **A jail's host-imported herdr entry is dropped by pattern removal in the pack (G2), not by `host_import_exclusions`**, which is refused under `own` and removes every host hook. | 2026-11-26 |
| <a id="HAI-D7"></a>**HAI-D7** | **The pack is named `herdr`, ships no default selection, and `pi` goes first.** | 2026-11-26 |
| <a id="HAI-D8"></a>**HAI-D8** | **The exact home path is used, not pi's package slot**, so a user with herdr's own copy does not load two. | 2026-11-26 |
| <a id="HAI-D9"></a><a id="OQ-HR5"></a>**HAI-D9 ([OQ-HR5](#OQ-HR5))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A for now, with Option D → C2 as the gated future path.** Jails stay channel-less: no `HERDR_*` crosses ([HR-D2](herdr-integration.md#HR-D2) holds), state-authority extensions are delivered inert, and jailed panes keep the launcher's `herdragent.go` hint/report/label and herdr's screen reading. If a real-herdr measurement later shows screen reading is insufficient, build **C2** (launcher-side file tail under `.yolo/`, no socket/handle crossing, fails closed). Rejected alternatives: **B** (C1 loopback-TLS loophole relay — widens jail surface and maintains a protocol filter over a changing herdr API) and building **C** before measuring screen reading. | 2026-12-02 |
| <a id="HAI-D10"></a><a id="OQ-HR6"></a>**HAI-D10 ([OQ-HR6](#OQ-HR6))** | *Designer decision (2026-12-02, reversible by the owner).* **Option C — opt-in via `yolo pack add herdr`, plus one stderr hint line from the launcher's existing herdr arm** (`herdr detected: add the integration with yolo pack add herdr`) whenever `HERDR_ENV=1`, `YOLO_NO_HERDR != 1`, `herdr` is unselected, and a covered agent pack is selected. Keeps "nothing is active by default" intact ([`PD-13`](loophole-grants.md#PD-13)) and avoids G7. Rejected alternatives: **A** (no hint — leaves users unaware the pack exists) and **B** (auto-selecting a pack on an ambient env signal — breaks the default-empty rule). | 2026-12-02 |
| <a id="HAI-D11"></a><a id="OQ-HR7"></a>**HAI-D11 ([OQ-HR7](#OQ-HR7))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — withhold hook-only agents' (`claude`, `codex`, `copilot`, `agy`) herdr files and config entries from jails via G6, and report jail-pane resume from the launcher (C4).** G2 still strips any host-imported Claude herdr hook from a jail's `readsHost` `settings.json`. Hook agents add no live state and their session id feeds a host-typed resume command ([HR-D7](herdr-integration.md#HR-D7) hazard). Rejected alternatives: **B** (deliver inert hooks in jails — dead files that only matter if a channel opens) and **C** (pass jail session ids through a channel — triggers the HR-D7 hazard directly). | 2026-12-02 |
| <a id="HAI-D12"></a><a id="OQ-HR9"></a>**HAI-D12 ([OQ-HR9](#OQ-HR9))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — archive and replace an existing file when its SHA-256 matches the pack's table of unmodified older herdr releases.** Symlinks and any file whose bytes do not match the pin or an older pristine digest (and whose marker is not newer than the pin) are refused untouched with a next step. Recoverable via the standard `files` archive and matches herdr's own header contract. Rejected alternatives: **B** (refuse every older herdr file — adds manual uninstall churn for unmodified herdr assets) and **C** (interactive prompt per file — breaks unattended `yolo host apply`). | 2026-12-02 |
