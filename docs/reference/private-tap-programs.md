---
title: "Tools from a private Homebrew tap: the host fetches, the jail receives bytes"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: d6e0b8df6
covers:
  - internal/packdecl/brew.go
  - internal/packdecl/workspaceverdict.go
  - internal/packload/footprint.go
  - internal/paths/paths.go
  - internal/tapprograms/
  - internal/entrypoint/brewlauncher.go
  - internal/macosuser/tapprograms.go
  - internal/macosuser/seatbeltdeny.go
  - internal/hostfloor/provisioners.go
  - internal/cli/hostreadiness.go
  - internal/cli/run/tapprograms.go
  - internal/cli/stores/inventory.go
  - userguide/guides/private-tap-programs.md
tags: [programs, homebrew, credentials, packs, provisioning, notches]
summary: "How user-scope packs deliver tools from a private GitHub Homebrew tap into jails without copying credentials, tap clones, or Homebrew into a jail: the host runs the user's brew to fetch the jail platform's build into a content-addressed tap store, each jail backend receives the verified binary read-only, and yolo host runs brew's own copy."
---

# Tools from a private Homebrew tap: the host fetches, the jail receives bytes

**Status:** Verified 2026-12-03 against `d6e0b8df6`. Unit and fixture tests pass across
`internal/packdecl`, `internal/packload`, `internal/tapprograms`, `internal/entrypoint`,
`internal/macosuser`, `internal/cli`, and `internal/cli/run`. Native Mac `brew fetch --os/--arch`
runs, native macOS backend delivery, Seatbelt kernel-deny runs, and real private-tap authentication
are **unverified**; see [Unverified on macOS](#unverified-on-macos). User-facing guide:
[`userguide/guides/private-tap-programs.md`](../../userguide/guides/private-tap-programs.md).

> **In short.** The credential for a private tap is needed only to *download*. The download runs on
> the host, which already holds that credential. yolo runs the user's own `brew` there for the
> jail's platform and gives the jail only the verified file. No credential, tap clone, or `brew`
> ever reaches a jail.

A pack's `[[program]]` supports a fifth route, `via = "brew"`, naming a fully qualified formula
(`owner/tap/name`). On a fresh jail launch, the host runs a **tap fetch** via the user's `brew`,
verifies the binary for the jail's platform, and admits it into a yolo-owned content-addressed
**tap store** (`~/.local/share/yolo-jail/tap-programs/`). Container jails receive a single
read-only file bind per binary; `macos-user` receives a read-only staged copy; `yolo host` runs
Homebrew's own copy.

**Reads with:** [`program-delivery/`](program-delivery/README.md) (the delivery classes this
adds to), [`host-agent-environment.md`](host-agent-environment.md#the-host-agent-floor) and
[`host-agent-environment.md`](host-agent-environment.md#the-host-readiness-act) (the host floor and
its readiness act), [`boundary-broker.md`](../design/boundary-broker.md) (the GitHub broker this
does not use), [`workspace-packs.md`](workspace-packs.md#WP-D1) (refuses `via = "brew"`
at workspace scope), [`loophole-system.md`](loophole-system.md#a-program-the-loophole-downloads)
(the digest-pinned download cache this resembles in shape), and
[`program-readiness.md`](program-readiness.md) (the readiness refusal contract).

### Terms

- **Private tap.** A Homebrew [tap](https://docs.brew.sh/Taps) whose GitHub repository is private,
  and whose formulae download release assets from private repositories.
- **Tap program.** A `program` a pack declares `via = "brew"`, naming a formula in a tap. Not a
  `requires` entry: yolo makes a tap program present, while `requires` only checks for a binary.
- **Jail platform.** The `<goos>/<goarch>` a jail runs: `linux/<arch of the VM or host>` on the
  container backends, and the host's own `darwin/<arch>` on `macos-user`. Not the host's platform,
  which differs on podman on macOS and on Apple Container.
- **Tap fetch.** The host-side act: run the user's `brew` to download one formula's build for one
  platform, without installing it.
- **Tap store.** A yolo-owned host directory of fetched builds, keyed by sha256. Not Homebrew's
  download cache (which `brew cleanup` prunes), and not `pack-binaries` (whose digests a manifest
  pins ahead of time; a tap store digest comes from the formula at fetch time).

### Where it lives

| Part | Lives in |
| :--- | :--- |
| `via = "brew"`, `formula`, `path` validation and derived `brew` install hint | `internal/packdecl/brew.go`, `contributes.go`, `packdecl.go`, `toml.go` |
| Workspace-scope refusal (`WP-D1` / `PT-D10`) | `internal/packdecl/workspaceverdict.go` |
| `yolo pack footprint` host-execution claim | `internal/packload/footprint.go` |
| Tap store, log dir, and container mount paths | `internal/paths/paths.go` (`TapProgramsDir`, `TapProgramsLogDir`, `TapProgramContainerDir`, `TapProgramDirEnv`) |
| Host `brew` runner, locks, archive extraction, ELF/Mach-O checks, store, retention | `internal/tapprograms/` (`fetch.go`, `archive.go`, `format.go`, `store.go`, `retention.go`) |
| Fresh-launch orchestration, platform check, disclosure lines, container binds | `internal/cli/run/tapprograms.go`, `run.go`, `assemble.go`, `hostloopback.go` |
| Generated in-jail launcher (`~/.yolo/bin/launch/<bin>`) | `internal/entrypoint/brewlauncher.go`, `shims.go` |
| `macos-user` read-only staging and static Seatbelt denies | `internal/macosuser/tapprograms.go`, `runplan.go`, `seatbeltdeny.go` |
| Host-notch hand-off (`hostfloor.Outranking`) and `brew install` readiness act | `internal/hostfloor/provisioners.go`, `internal/cli/hostreadiness.go` |
| Storage inventory (`yolo stores`) | `internal/cli/stores/inventory.go` |

---

## Principles

- <a id="PT-P1"></a>**PT-P1. The credential's only job is the download, so the download happens
  where the credential already is.** The jail needs bytes, not access.
- <a id="PT-P2"></a>**PT-P2. yolo does not source or inject the credential.** It runs the user's
  `brew` as the user, in yolo's own process environment, and brew's own rules find the token. yolo
  does not obtain a token value or add one to brew's environment, and it forwards none to a jail.
  Raw brew output may contain credentials; only the sensitive host log retains it. That environment
  is yolo's own process environment, never the one composed for the jail from `env_sources`.
- <a id="PT-P3"></a>**PT-P3. One store, every backend.** All four jail backends take their bytes
  from the tap store. Only the final delivery step differs: a read-only bind, or a read-only staged
  copy.
- <a id="PT-P4"></a>**PT-P4. A jail never fetches.** Not on boot, and not from a nested launch. It
  holds no route to the private repository.

## Non-goals

- **No cross-compilation, source builds, or bottles.** Each formula is expected to publish native
  builds for macOS and Linux (maintainer fact, 2026-10-08). A formula with no build for the jail's
  platform, or one that downloads only a source tarball, is refused.
- **No public formulae from `homebrew/core`.** Their Linux builds are bottles tied to the
  Linuxbrew prefix. `packages:` and `mise_tools` cover public tools.
- **No general GitHub release fetcher.** The route is defined by brew's own resolution of a
  formula, not by a URL.
- **No jail-side `brew`.** No jail gets Homebrew, a tap clone, or a writable Cellar.
- **No change to the GitHub broker** or to its repository scope.
- **No new credential source.** The token remains whatever the user set up for brew on the host.

---

## Architecture

```mermaid
flowchart LR
  P[pack: program via brew<br/>formula org/tap/tool] --> F
  P -->|yolo host: brew install<br/>PT-D14| HF[host notch<br/>user's Homebrew]
  subgraph host
    F[tap fetch<br/>brew fetch --os --arch] -->|user's token, user's brew| GH[(private GitHub<br/>release asset)]
    F --> S[tap store<br/>blobs/sha256/bin, 0555]
  end
  S -->|read-only bind| C[podman / Apple Container<br/>linux/arch]
  S -->|read-only staged copy| M[macos-user<br/>darwin/arch]
```

### Declaration

A user-scope pack declares a tap program ([PT-D13](#PT-D13)). In `pack.toml`:

```toml
[[program]]
bin = "tool"
via = "brew"
formula = "org/tap/tool"
```

Legacy `pack.json` accepts the equivalent spelling:

```jsonc
{ "kind": "program", "bin": "tool", "via": "brew", "formula": "org/tap/tool" }
```

- `formula` is required on `via = "brew"` and refused on every other route. It must be fully
  qualified as `owner/tap/name` so a bare name cannot resolve to `homebrew/core`.
- `path` is optional: the binary's relative path inside the downloaded archive. When set, it must
  be a clean relative path (non-empty, not absolute, no `..` segments); otherwise pack validation
  refuses it. By default yolo selects the one regular file named `bin`; zero or several matches
  is a fetch failure that names the candidates.
- `formula` is the one spelling: `install_hints` / `install` are refused on `via = "brew"`, and
  yolo derives the `brew` install hint from `formula` ([PT-D11](#PT-D11)).
- Duplicate `bin` names follow the existing pack-program duplicate validation. Two programs naming
  the same `formula` with different `bin` / `path` share one `(formula, platform)` fetch lock and
  Homebrew download while admitting distinct `blobs/<sha256>/<bin>` entries in the tap store.
- A private tap repository may ship this pack **only in a dedicated pack subdirectory** (for
  example `git+ssh://git@github.com/org/homebrew-tap//yolo-pack?ref=main`) holding only the
  declaration and intended jail content — never select the tap repository root as a pack, because
  pack staging copies every non-VCS file from an unfiltered pack
  ([`packstage.go`](../../internal/packstage/packstage.go)). The conventional local pack
  (`~/.config/yolo-jail/local/pack.toml`) is the zero-setup personal alternative.

### The tap fetch

**Trigger.** The fetch runs on the host, in a jail launch, **after the attach decision and only on
the branch that starts a fresh container or sandbox** ([PT-D1](#PT-D1)). An attach never fetches:
it joins a jail whose bytes are already delivered, and a running jail's bytes never change, so an
offline attach succeeds. Because the host notch uses brew's own copy ([PT-D14](#PT-D14)),
`yolo host` never runs a tap fetch or writes to the tap store. Each fresh jail launch fetches only
the jail platform it is starting.

**Per-notch platform table ([PT-D12](#PT-D12)).** Every notch gets one `<os>/<arch>` pair:

| Notch | Platform | Where yolo learns it |
| :--- | :--- | :--- |
| Mac host (`yolo host`) | `darwin/<host arch>` | Host brew's own native platform; no `--os`/`--arch` flags and no tap fetch ([PT-D14](#PT-D14)) |
| `macos-user` (`seatbelt-self` or `seatbelt-yolo-account`) | `darwin/<host arch>` | `macosUserJailPlatform`, shared with the capture store ([`autocapture.go`](../../internal/cli/run/autocapture.go)) |
| `podman` on a Mac (Podman Machine VM) | `linux/<VM arch>` (`arm64` on Apple silicon, `amd64` on Intel) | `containerJailPlatform`, shared with captures and the `bin/linux-<arch>` jail prefix ([`jailprefix.go`](../../internal/cli/run/jailprefix.go)), checked against `podman info`'s `host.arch` before any fetch |
| Apple Container | `linux/arm64` | `containerJailPlatform` |
| `podman` on a Linux host | `linux/<host arch>` | `containerJailPlatform`, checked against `podman info`'s `host.arch` |
| A nested jail | None | Never fetches and inherits nothing ([PT-P4](#PT-P4)) |

The OS is the backend's, never the launcher's `runtime.GOOS`. A launcher whose arch disagrees with
`podman info`'s `host.arch` refuses, naming both arches, before any `brew` runs. A macOS build
never stands in for a Linux one, and an amd64 build never stands in for an arm64 one.

**Steps, per tap program:**

1. **Check that the tap exists** (`brew tap` lists it). If missing, launch refuses and names
   `brew tap org/tap`. yolo never runs `brew tap` itself ([PT-D16](#PT-D16)).
2. **Refresh the tap and resolve the version** ([PT-D15](#PT-D15)): unless `agent_updates` holds
   the contributing pack and a last-good build already exists, refresh via `brew update` at most
   once per update interval (`tapprograms.DefaultUpdateInterval`, 1 hour) under a host-wide
   tap-update lock. If `brew update` fails, log to the sensitive host log and continue with the
   local tap (or the last-good build if fetch also fails). Compare the formula's current version
   and checksum for the jail platform against the recorded last-good entry; if unchanged and the
   store file is intact, skip steps 3–6.
3. **Fetch for the jail platform:** `brew fetch --formula --os=<goos> --arch=<goarch> org/tap/tool`,
   then `brew --cache --formula --os=<goos> --arch=<goarch> org/tap/tool` for the cache path. The
   flags are always passed for a jail notch even when the pair matches the host's own.
4. **Check the bytes ([PT-D4](#PT-D4)):** brew verifies the formula's sha256; yolo then hashes the
   file, extracts it if it is an archive, finds `bin` (or `path`), and verifies that the binary is
   an executable for the jail platform (ELF for linux with matching machine, Mach-O for darwin with
   matching CPU). On linux it also rejects any program interpreter under a Homebrew prefix (such as
   `/home/linuxbrew/.linuxbrew/lib/ld.so`); standard FHS interpreters are accepted because nix-ld
   provides them ([`mise-node-dynamic-linking.md`](mise-node-dynamic-linking.md)).
5. **Admit ([PT-D3](#PT-D3)):** atomic rename into the tap store as
   `blobs/<sha256 of extracted bin>/<bin>`, mode `0555`. Re-admitting an existing digest is
   idempotent.
6. **Record ([PT-D6](#PT-D6)):** record the admitted digest against `(formula, platform)` with its
   version, preserving the previous digest for retention.

**Environment ([PT-D2](#PT-D2), [PT-D17](#PT-D17)).** yolo invokes `brew` from the launch PATH as
the user, in yolo's own process environment plus `HOMEBREW_NO_INSTALL_CLEANUP=1` on every call and
`HOMEBREW_NO_AUTO_UPDATE=1` on every non-`update` call. It never adds a credential variable. By
[`HE-DIR1`](host-agent-environment.md#he-dir1), `host_path` is the fix when a desktop launcher's
PATH lacks `/opt/homebrew/bin`.

**Output boundary ([PT-D2](#PT-D2)).** Raw `brew` stdout and stderr go only to a sensitive
host-only log under `~/.local/share/yolo-jail/tap-programs/logs/` (directory `0700`, file `0600`),
never to the launch stream (`<workspace>/.yolo/logs/launch.log`, which the jail can read) or a
delivered pack tree. Refusals and last-good lines emit only yolo-generated failure categories, the
declared formula and platform, an exit status when available, and the host-log path (plus the
validated recorded version and yolo-recorded fetch timestamp on last-good lines). **No arbitrary
brew or strategy text is echoed, summarized, or interpolated into launch output.**

**Store location ([PT-D3](#PT-D3)).** `~/.local/share/yolo-jail/tap-programs/` lives in yolo's
state directory beside `pack-binaries`, **never under `cache/`** (which every jail mounts
read-write). It is never mounted whole into any jail.

**Concurrency ([PT-D6](#PT-D6)).** One host-wide lock covers the `brew update` interval check and
refresh; one host lock per `(formula, platform)` covers steps 2–6. When brew exits reporting
*"Another active Homebrew process"*, yolo retries three times, two seconds apart, before treating
it as a fetch failure.

### Delivery per backend

The jail reaches a tap program by its bare name. The agent's PATH is unchanged
([`AGENTS.md`](../../AGENTS.md#invariants--gotchas)): `~/.yolo/bin/launch/<bin>` is a generated
launcher ([`brewlauncher.go`](../../internal/entrypoint/brewlauncher.go)) that checks and execs
`${YOLO_TAP_PROGRAMS_DIR:-/run/yolo/tap-programs}/<bin>` and installs nothing. In install-only mode
(`YOLO_INSTALL_ONLY=1`, the bootstrap readiness check), it verifies the delivered binary exists and
is executable. The existing launcher collision rule and blocker precedence apply.

- **podman (Linux host or macOS Podman Machine) and Apple Container ([PT-D5](#PT-D5)):** one
  read-only single-file bind per program at `/run/yolo/tap-programs/<bin>`.
- **`macos-user` (`seatbelt-self` and `seatbelt-yolo-account`) ([PT-D5](#PT-D5)):** copied into a
  read-only staged directory under `StagingRoot` (mode `0555`), granted by exact path in
  `params.StagedReads` (same mechanism as [`install-capture.md`](install-capture.md) H4), and
  passed to the launcher via `YOLO_TAP_PROGRAMS_DIR`. Delivery does not go through `/opt/homebrew`
  because `SandboxPath` excludes `/opt/homebrew/bin` and `brew upgrade` mutates kegs live.
- **`macos-user` static Seatbelt denies ([PT-D9](#PT-D9)):** both `macos-user` setups run under
  `DenyDefaultProfile` ([`seatbeltdeny.go`](../../internal/macosuser/seatbeltdeny.go)), where
  `productionHostSoftware` re-allows `/opt/homebrew` and `/usr/local`. Every `macos-user` launch
  — including zero-program launches, without invoking `brew` — emits closing read-denies after all
  read re-allows for `/opt/homebrew/Library/Taps`, `/usr/local/Homebrew/Library/Taps`,
  `/opt/homebrew/etc/homebrew`, `/usr/local/etc/homebrew`, `/etc/homebrew`, and
  `/private/etc/homebrew`.
- **Static-deny limits:** static rules do not cover custom Homebrew prefixes, additional aliases,
  or symlinks pointing outside the denied trees; `macos-user` delivery involving those locations is
  unsupported pending opted-in host discovery and kernel proof.

A running jail keeps the bytes it was launched with; a newer fetch affects only the next launch.

### The host notch (`yolo host`)

At `yolo host`, a tap program runs **Homebrew's own copy** ([PT-D14](#PT-D14)):

- `hostfloor.Outranking` hands every `via = "brew"` program to brew (`internal/hostfloor/provisioners.go`):
  the host floor keeps no entry, `yolo host --` runs brew's copy on the launch PATH
  ([`HNR-D2`](host-agent-environment.md#HNR-D2)), and `brew upgrade` / `brew list` / `brew uninstall`
  keep owning it.
- When the binary is absent on the launch PATH, the host readiness act
  ([`HNR-D1`](host-agent-environment.md#HNR-D1), `internal/cli/hostreadiness.go`) runs
  `brew install <formula>` using the same launch-PATH `brew`, process environment, and sensitive
  host-only output boundary as the tap fetch.

### Updates, offline behavior, and retention

- **Evergreen updates ([PT-D15](#PT-D15)).** Fresh jail launches refresh via `brew update` at most
  once per hour (`tapprograms.DefaultUpdateInterval`, matching `hostfloor.DefaultUpdateInterval`;
  if [`host-floor-update-cadence.md`](../design/host-floor-update-cadence.md) replaces the hourly
  throttle with a shared cadence, tap refreshes follow it). `brew upgrade` is never run on the
  host's Cellar. When `agent_updates` holds the contributing pack and a last-good build exists,
  `brew update` is skipped.
- **Offline with a last-good build ([PT-D7](#PT-D7)).** If `brew update` or `brew fetch` fails
  while a last-good build exists for `(formula, platform)`, the launch uses that build and prints
  one line naming the formula, validated recorded version, and yolo-recorded fetch timestamp.
- **Offline with nothing fetched ([PT-D7](#PT-D7)).** Readiness refusal naming the formula,
  platform, yolo's failure category, the host-log path, and `YOLO_ALLOW_MISSING_PROGRAMS=1`.
- **Retention ([PT-D6](#PT-D6)).** The tap store retains the current and previous build for each
  `(formula, platform)` plus every digest recorded in `tap-programs.live` beside a pack tree's
  `.live` marker (or a `macos-user` session record) for any jail not known gone. Reaping obeys the
  tri-state liveness rule ([`AGENTS.md`](../../AGENTS.md#architecture)): a reaper that cannot ask
  the runtime declines rather than sweeping. `yolo stores` lists `~/.local/share/yolo-jail/tap-programs`
  as yolo's.

### Trust and disclosure

- **Host-execution crossing.** Selecting a pack with a tap program runs the user's `brew` (and
  thus the tap's formula Ruby) on the host. [PT-D16](#PT-D16) keeps that bounded to taps the user
  already tapped themselves.
- **User scope only ([PT-D10](#PT-D10)).** `via = "brew"` is refused on workspace-selected packs
  by [`workspace-packs.md`](workspace-packs.md#WP-D1) (`internal/packdecl/workspaceverdict.go`),
  so a workspace config cannot pull a formula from a tapped private tap into a jail.
- **Disclosure ([PT-D8](#PT-D8)).** Every launch prints one unsuppressible line per tap program.
  `yolo pack footprint` reports `brew` as a review-worthy host-execution crossing naming the tap.

### Failure paths

| Case | Behavior |
| :--- | :--- |
| No `brew` on launch PATH | Readiness refusal naming `brew`, the formula, and `host_path` as the fix |
| `brew update` fails | Logged to sensitive host log; launch continues against local tap (or last-good build if fetch also fails) |
| `brew` busy after 3 retries | Fetch failure: last-good build if present (with one-line notice), else readiness refusal |
| Tap not tapped | Refusal naming `brew tap org/tap` ([PT-D16](#PT-D16)) |
| `brew` download / auth failure | Refusal with yolo's fetch-failure category, sensitive host-log path, and `HOMEBREW_GITHUB_API_TOKEN` named as a host-side check (or last-good build if present); no brew text in launch output ([PT-D2](#PT-D2), [PT-D17](#PT-D17)) |
| Host-notch `brew install` fails | Host readiness refusal with install-failure category, formula, sensitive host-log path, and `YOLO_ALLOW_MISSING_PROGRAMS=1` ([PT-D14](#PT-D14)) |
| Formula has no build for jail platform | Refusal naming the formula and `<os>/<arch>` pair |
| Source tarball / no binary named `bin` | Refusal naming no executable (or listing candidates and naming `path`) |
| Wrong executable format or Homebrew-prefix Linux interpreter | Refusal naming what was found; nothing admitted ([PT-D4](#PT-D4)) |
| Checksum mismatch | Nothing admitted; launch gets fetch-failure category and host-log path |
| Nested jail launch | Never fetches and inherits nothing ([PT-P4](#PT-P4)); ordinary missing-program readiness refusal (`YOLO_ALLOW_MISSING_PROGRAMS=1` applies) |
| Launcher arch disagrees with `podman info` `host.arch` | Refusal naming both arches before any `brew` runs ([PT-D12](#PT-D12)) |
| `formula` on non-brew route, unqualified `formula`, invalid `path`, or `install_hints` on `via = "brew"` | Pack validation error ([PT-D11](#PT-D11), [PT-D13](#PT-D13)) |
| Zero tap programs | No `brew` invocation, tap readiness work, or tap-program line; `macos-user` still emits static denies ([PT-D9](#PT-D9)) |

---

## Current values

Verified at `d6e0b8df6`.

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Tap store directory | `~/.local/share/yolo-jail/tap-programs/` (`blobs/<sha256>/<bin>`, mode `0555`) | `paths.TapProgramsDir` |
| Sensitive host log directory | `~/.local/share/yolo-jail/tap-programs/logs/` (dir `0700`, files `0600`) | `paths.TapProgramsLogDir` |
| Container mount parent | `/run/yolo/tap-programs/<bin>` (`:ro` single-file bind) | `paths.TapProgramContainerDir` |
| `macos-user` launcher dir env | `YOLO_TAP_PROGRAMS_DIR` | `paths.TapProgramDirEnv` |
| Live digests marker | `tap-programs.live` (beside `.live` / session record) | `tapprograms.LiveDigestsFile` |
| Evergreen update interval | 1 hour | `tapprograms.DefaultUpdateInterval` |
| Busy-brew retries | 3 retries, 2 s apart on `"Another active Homebrew process"` | `internal/tapprograms/fetch.go` (`busyRetries`, `busyRetryWait`) |

---

## Unverified on macOS

Unit and fixture tests cover declaration validation, workspace-scope refusal, footprint reporting,
fake-`brew` fetch/retry/secret-boundary/offline-fallback/retention, ELF and Mach-O verification,
container bind assembly, `macos-user` run-plan staging and static deny emission, generated
launchers, and host-notch `brew install` readiness (`d6e0b8df6`).

The following have **not** been measured on a real Mac or against a real private tap, and are
tracked in [the roadmap's Mac group](../plans/roadmap.md#waiting-on-a-mac-ci-a-rootless-host-or-an-outside-account):

- **Native Mac `brew fetch --os/--arch` vocabulary and cache behavior** against public
  `mschulkind-oss/homebrew-tap` (`swarf` for cross-OS/arch fetch, `polyclav` for missing-pair
  refusal, `yolo-jail` for source-tarball refusal).
- **Native container delivery on macOS** (`podman` on Podman Machine and Apple Container): real
  executable launch, read-only delivery, frozen attach bytes, and offline last-good fallback.
- **Native `macos-user` delivery and Seatbelt kernel denies** (`seatbelt-self` and
  `seatbelt-yolo-account`), including `integration/macosuserdenydefault_test.go`'s Homebrew path
  deny cases under the real macOS kernel.
- **Real private-tap authentication** once the maintainer publishes a private tap: tap clone vs.
  release-asset token behavior, custom download strategy / `url_headers` behavior across platforms,
  and a launch missing `HOMEBREW_GITHUB_API_TOKEN`.

---

## Why it's this way

All seventeen decisions below are **designer decisions (reversible by the owner)** — none is an
owner ruling, and the owner may overturn any of them. The ids are cited from Go comments and
sibling docs.

| ID | Decision | Date | Settled in |
| :--- | :--- | :--- | :--- |
| <a id="PT-D1"></a>PT-D1 | *Designer decision (reversible by the owner).* The tap fetch runs host-side only, on a jail launch's fresh-container or fresh-sandbox branch after the attach decision. `yolo host`, an attach, and a nested launch never run a tap fetch. | 2026-10-08 (updated 2026-12-02) | [The tap fetch](#the-tap-fetch), [Failure paths](#failure-paths) |
| <a id="PT-D2"></a>PT-D2 | *Designer decision (reversible by the owner).* yolo runs the launch PATH's `brew` as the user, in yolo's own process environment plus `HOMEBREW_NO_INSTALL_CLEANUP=1` (and `HOMEBREW_NO_AUTO_UPDATE=1` on non-`update` invocations), and adds no credential. Raw brew output goes only to a sensitive host log (`0700` dir, `0600` file); the launch stream gets yolo-generated categories and that log's path, never arbitrary brew text. | 2026-10-08 (updated 2026-12-02) | [The tap fetch](#the-tap-fetch) |
| <a id="PT-D3"></a>PT-D3 | *Designer decision (reversible by the owner).* The tap store is content-addressed (`blobs/<sha256>/<bin>`, `0555`), lives in the state directory beside `pack-binaries` and never under `cache/`, admits by atomic rename, and is never mounted whole. | 2026-10-08 | [The tap fetch](#the-tap-fetch), [Delivery per backend](#delivery-per-backend) |
| <a id="PT-D4"></a>PT-D4 | *Designer decision (reversible by the owner).* yolo checks every admitted file: the executable format matches the jail platform, and a Linux interpreter is not under a Homebrew prefix. | 2026-10-08 | [The tap fetch](#the-tap-fetch) |
| <a id="PT-D5"></a>PT-D5 | *Designer decision (reversible by the owner).* Container jails get one read-only file bind per program, and `macos-user` (`seatbelt-self` and `seatbelt-yolo-account`) gets a read-only staged copy under `StagingRoot` granted via `params.StagedReads`. Each is reached through a generated launcher, and no PATH entry is added. | 2026-10-08 (updated 2026-12-02) | [Delivery per backend](#delivery-per-backend) |
| <a id="PT-D6"></a>PT-D6 | *Designer decision (reversible by the owner).* One host-wide lock covers `brew update`, one host lock per `(formula, platform)` covers fetch/admit/record, and three retries two seconds apart handle brew reporting another active process. A last-good record per pair. Retention keeps current, previous, and live digests, live meaning recorded beside a pack tree's `.live` by a container not known gone (or an active `macos-user` session). | 2026-10-08 (updated 2026-12-02) | [The tap fetch](#the-tap-fetch), [Updates, offline behavior, and retention](#updates-offline-behavior-and-retention) |
| <a id="PT-D7"></a>PT-D7 | *Designer decision (reversible by the owner).* Offline: use the last-good build and print a line. With nothing fetched, the readiness refusal with `YOLO_ALLOW_MISSING_PROGRAMS=1`. | 2026-10-08 | [Updates, offline behavior, and retention](#updates-offline-behavior-and-retention) |
| <a id="PT-D8"></a>PT-D8 | *Designer decision (reversible by the owner).* One disclosure line per tap program on every launch, and a `brew` host-execution row in `yolo pack footprint`. | 2026-10-08 | [Trust and disclosure](#trust-and-disclosure) |
| <a id="PT-D9"></a>PT-D9 | *Designer decision (reversible by the owner).* Every `macos-user` launch emits static closing read-denies in `DenyDefaultProfile` for `/opt/homebrew/Library/Taps`, `/usr/local/Homebrew/Library/Taps`, `/opt/homebrew/etc/homebrew`, `/usr/local/etc/homebrew`, and `/etc/homebrew` + `/private/etc/homebrew`, without probing brew. Custom prefixes, unlisted aliases, and outward symlink targets are not established by those rules; delivery using them remains unsupported pending opted-in discovery and kernel proof. | 2026-10-08 (updated 2026-12-02) | [Delivery per backend](#delivery-per-backend) |
| <a id="PT-D10"></a>PT-D10 | *Designer decision (reversible by the owner).* `via = "brew"` is honored only from user-scope packs; [`workspace-packs.md`](workspace-packs.md#WP-D1) ([`WP-D1`](workspace-packs.md#WP-D1)) refuses it on workspace-selected packs. | 2026-10-08 (updated 2026-12-02) | [Trust and disclosure](#trust-and-disclosure) |
| <a id="PT-D11"></a>PT-D11 | *Designer decision (reversible by the owner).* `formula` is the one spelling. The `brew` install hint is derived from it, never written beside it. | 2026-10-08 | [Declaration](#declaration), [The host notch (`yolo host`)](#the-host-notch-yolo-host) |
| <a id="PT-D12"></a>PT-D12 | *Designer decision (reversible by the owner).* Each notch's pair comes from the platform table: host brew's native platform at the host, `macosUserJailPlatform` on `macos-user`, `containerJailPlatform` on the container backends. On podman the arch is checked against `podman info`'s `host.arch` and a disagreement refuses. Nested jails get no pair. | 2026-10-08 | [The tap fetch](#the-tap-fetch) |
| <a id="PT-D13"></a><a id="OQ-PT1"></a>PT-D13 ([OQ-PT1](#OQ-PT1)) | *Designer decision (reversible by the owner).* Declare tap programs as pack `[[program]]` entries with `via = "brew"` and `formula = "org/tap/tool"` (legacy `pack.json` equivalent accepted). Rejected alternative: a user-scope `brew_programs` config key (duplicates per-notch plumbing and introduces a tool vocabulary into core). | 2026-12-02 | [Declaration](#declaration) |
| <a id="PT-D14"></a><a id="OQ-PT2"></a>PT-D14 ([OQ-PT2](#OQ-PT2)) | *Designer decision (reversible by the owner).* At `yolo host`, a tap program runs brew's own copy (`hostfloor.Outranking` / `HNR-D2`), and the host readiness act (`HNR-D1`) runs `brew install <formula>` when absent. Rejected alternative: a yolo floor copy from the tap store (creates a second copy beside the user's Homebrew on the host). | 2026-12-02 | [The host notch (`yolo host`)](#the-host-notch-yolo-host) |
| <a id="PT-D15"></a><a id="OQ-PT3"></a>PT-D15 ([OQ-PT3](#OQ-PT3)) | *Designer decision (reversible by the owner).* Evergreen delivery via `brew update` at most once per update interval (`DefaultUpdateInterval`, 1 hour; following any shared cadence change from [`host-floor-update-cadence.md`](../design/host-floor-update-cadence.md)), without `brew upgrade` on the host's Cellar, honoring `agent_updates` holds. Rejected alternatives: follow the tap as the user left it (jails drift); pinned in the pack (requires a pack edit on every release). | 2026-12-02 | [Updates, offline behavior, and retention](#updates-offline-behavior-and-retention) |
| <a id="PT-D16"></a><a id="OQ-PT4"></a>PT-D16 ([OQ-PT4](#OQ-PT4)) | *Designer decision (reversible by the owner).* yolo never runs `brew tap` itself; a missing tap refuses naming `brew tap org/tap`. Rejected alternative: tap on first use (lets selecting a pack execute an untapped repository's Ruby on the host). | 2026-12-02 | [The tap fetch](#the-tap-fetch), [Trust and disclosure](#trust-and-disclosure) |
| <a id="PT-D17"></a><a id="OQ-PT5"></a>PT-D17 ([OQ-PT5](#OQ-PT5)) | *Designer decision (reversible by the owner).* yolo never supplies or injects `HOMEBREW_GITHUB_API_TOKEN`. Rejected alternative: sourcing a token from `gh auth token` or the macOS Keychain (turns yolo into a host-side credential handler). | 2026-12-02 | [The tap fetch](#the-tap-fetch), [Failure paths](#failure-paths) |

### Rejected architecture options

- **Staging the host's installed binary** fails on Linux jails on macOS (two of the four jail
  backends) and couples `macos-user` jails to whatever the host happens to have installed
  ([PT-P3](#PT-P3)).
- **Running `brew` inside the jail behind a broker** requires a TLS-intercepting proxy injecting
  the token (because tap strategies read `ENV`), opens a live channel from the jail to the private
  repository, and puts Homebrew in every jail for the same resulting bytes.
- **Mirroring into the nix store** (`packages:` with `url`+`hash`) would require copying the token
  into the root nix daemon's netrc or `access-tokens` (forbidden) and rebuilding the image on every
  release.
