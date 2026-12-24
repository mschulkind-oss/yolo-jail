---
title: "Do not silently spend 18 minutes building the Darwin floor while Cachix is still filling"
date: 2026-12-24
status: in-review
stage: DESIGN
next: "Rule OQ-FC1 and OQ-FC2 — launch behavior on a Cachix miss and whether just install also checks wait on the owner before build planning"
tags: [design, macos, darwin-floor, cachix, nix, launch-ux]
summary: "When a macOS user on main launches right after a flake.lock bump while darwin-floor-cache is still populating Cachix, Materialize misses its local floor record and silently compiles mise from source for 18–27 minutes. Proposes a two-phase pre-build probe (separately budgeted flake input fetch plus nix build --dry-run and derivation metadata filtering) that reuses nixdiag.ParseDryRunWillBuild, excludes local-only (allowSubstitutes=false) derivations, distinguishes mise from other real source builds, catches untrusted Nix users from real --accept-flake-config output, defines compatibility and GC-root rules for holding a previous floor without violating PD-NF1 or OQ-P1, and files two owner decisions (OQ-FC1, OQ-FC2)."
vantage:
  status-chip: true
---

# Do not silently spend 18 minutes building the Darwin floor while Cachix is still filling

**Status:** 2026-12-24 — initial design drafted from saved idea
[`item-idea-ecaf539546.txt`](../intake/item-idea-ecaf539546.txt). Nothing built; two rulings owed
([OQ-FC1](#OQ-FC1), [OQ-FC2](#OQ-FC2)). Tree verified at `9a2e0d057`.

> **In short.** On `main`, `darwin-floor-cache` populates Cachix asynchronously after a
> `flake.lock` bump, so a Mac user who updates and launches during that window silently compiles
> `mise` from source for 18–27 minutes. Asking Nix for its own build plan (`nix build --dry-run`)
> after a separately budgeted flake input fetch, then filtering out local-only derivations
> (`allowSubstitutes = false`), lets `yolo` warn loudly or offer the previous GC-rooted floor
> only when a real substitutable package will compile — without false alarms on trivial wrapper
> or `buildEnv` builds, without missing untrusted Nix users, and without ever falling back
> silently.

**Why it matters.** Tagged releases wait for Cachix before tagging ([PTG-D5](../reference/release-process.md#PTG-D5)),
but developers on `main` / `just install` have no guard and lose ~20 minutes to an unexpected
source build when a compatible previous floor is already sitting on disk.

**The shape.** A two-phase, read-only pre-build probe (visible flake-input prefetch/eval, then
bounded `nix build --dry-run` + `nix derivation show` metadata filtering reusing
`nixdiag.ParseDryRunWillBuild`) fed into a pure decision planner (`DecideFloorCacheMiss`), paired
with a `config_key`-tagged floor record so a held previous floor is never mistaken for the new
`flake.lock`.

**Cost.** One `nix eval` + `nix build --dry-run` (plus `nix derivation show` only when
`will be built:` is non-empty) on cold `cachedFloor` misses (never on warm hits), a
`floorRecordVersion` bump that invalidates existing v1 records once, and one new launch UX branch
when a real source build is planned.

**Start at [§2](#2-detecting-an-imminent-source-build-before-running-nix-build)** — the two-phase
`nix build --dry-run` probe, local-only derivation filtering, and pure/effectful split.

**Needs your ruling:** [OQ-FC1](#OQ-FC1) (launch behavior on a planned source build),
[OQ-FC2](#OQ-FC2) (whether `just install` on macOS also emits an advisory warning).

**Reads with:** [`macos-user-provisioning.md`](../reference/macos-user-provisioning.md) (how the
Darwin floor and `floorcache.go` work), [`release-process.md`](../reference/release-process.md)
(the release-time Cachix gate [`PTG-D5`](../reference/release-process.md#PTG-D5)), and
[`program-delivery/rulings.md`](../reference/program-delivery/rulings.md) (the no-silent-fallback
ruling [`PD-NF1`](../reference/program-delivery/rulings.md#PD-NF1)).

---

## 1. Why the race exists on `main` and not on releases

Every `macos-user` launch (`seatbelt-self` or `seatbelt-yolo-account`) realizes the **Darwin
floor** — `.#packages.<system>.yoloNoncontainerProfile`, which provides the core tools a
non-container sandbox has no baked image for ([`macos-user-provisioning.md`](../reference/macos-user-provisioning.md)).
In `flake.nix`, Darwin overrides `mise` via `noncontainerFloorSubstitutes` to build with `rustls`
instead of the default features, so `cache.nixos.org` never holds that `mise` derivation.

- **Tagged releases are already protected.** [`PTG-D5`](../reference/release-process.md#PTG-D5)
  refuses to tag a release until both `aarch64-darwin` and `x86_64-darwin` floor profiles and
  their direct references (including the rustls `mise`) are served by
  `https://yolo-jail.cachix.org`.
- **`main` / `just install` has an asynchronous race window.** Pushing a `flake.nix` or
  `flake.lock` change to `main` triggers `.github/workflows/darwin-floor-cache.yml` on GitHub's
  macOS runners, which takes ~18–27 minutes (90-minute ceiling) to compile and upload the floor.
  A Mac user who pulls `main`, runs `just install`, and launches during that window misses
  `cachedFloor` (`internal/darwinpkg/floorcache.go` hashes `flake.nix` and `flake.lock`), so
  `MaterializeWithObserver` runs `nix build` immediately and compiles `mise` from source while
  the progress line shows only transient status updates.
- **The previous floor is usually still on disk.** `MaterializeWithObserver` roots each profile
  at a content-keyed symlink (`~/.local/share/yolo-jail/build/package-roots/floor-<hash>`) kept
  alive for `ContentRootMaxAge` (7 days) by `ReapContentRoots` (`internal/darwinpkg/gcroot.go`),
  and keeps `ProfileRootLink` pointing at the most recent profile.

## 2. Detecting an imminent source build before running `nix build`

The design splits the pre-build check into a two-phase effectful probe shell, a pure `--dry-run`
plan + derivation-metadata classifier (`ParseDryRunPlan`), and a pure decision function
(`DecideFloorCacheMiss`) ([FC-D2](#FC-D2)).

### Effectful probe shell (runs only on a `cachedFloor` miss)

Warm launches that hit `cachedFloor` never run the probe, never invoke `nix`, and make zero
network requests. On a `cachedFloor` miss, before invoking `nix build`, the probe runs two
separately budgeted phases against the **floor-only** attribute
(`.#packages.<system>.yoloNoncontainerProfile` with `YOLO_EXTRA_PACKAGES` unset, `nixFlags()`
including `--accept-flake-config`, and `reporoot.FlakeArgv`), both tracked via
`nixchildren.Start` so Ctrl-C stops them cleanly:

1. **Phase 1 — Input fetch and floor evaluation (10-minute budget, visible progress).**
   A `flake.lock` bump that moves `nixpkgs` forces the first Nix command on that Mac to download
   and unpack the new GitHub tarball, which legitimately takes minutes on a cold machine
   (`DefaultSkipEvalTimeout = 10 * time.Minute` in `internal/darwinpkg/materialize.go:88-91`
   already budgets 10 minutes for this exact reason). Phase 1 runs
   `nix eval --impure --raw .#packages.<system>.yoloNoncontainerProfile.outPath` bounded by a
   **10-minute** timeout (matching `DefaultSkipEvalTimeout`, injectable for tests) while streaming
   live progress through `MaterializeObserver.OnStatus` via `nixstderr.Read` +
   `nixstderr.Summarize` (starting with `"fetching flake inputs and evaluating Darwin floor"`,
   falling back to `errStderr` when `obs == nil`).
   - If `floorOutPath` already exists in local `/nix/store` (`os.Stat`), the entire floor closure
     (including `mise`) is already realized on disk — return `NoSourceBuild` immediately and skip
     Phase 2.
   - Because Phase 1 populates Nix's local tarball and evaluation cache, Phase 2 and the
     subsequent `nix build` do not re-fetch flake inputs.
2. **Phase 2 — Substituter build plan via `nix build --dry-run` and local-only filtering (30-second budget).**
   With flake inputs already local, run
   `nix build --impure --dry-run --no-link .#packages.<system>.yoloNoncontainerProfile` (with
   `YOLO_EXTRA_PACKAGES` unset and the exact `nixFlags()` including `--accept-flake-config` that
   the real build uses) bounded by a **30-second** total Phase 2 timeout (injectable for tests),
   showing `"checking Darwin floor binary cache"` on `obs.OnStatus` and capturing stderr. Nix
   consults local `/nix/store` and the exact binary caches this user's Nix daemon will honor, and
   prints what would be built versus fetched without building or downloading anything.
   - Pass `(exitCode, stderr, ok)` to the existing `nixdiag.ParseDryRunWillBuild`
     (`internal/nixdiag/nixdiag.go:47`), which handles both singular (`this derivation will be
     built:`) and plural (`these N derivations will be built:`) headers and returns the planned
     `.drv` basenames.
   - When `ParseDryRunWillBuild` returns `WillBuildYes` with one or more `.drv` paths, inspect
     those instantiated `/nix/store/<drv>` files in a single local `nix derivation show <drv>...`
     call (within the same 30-second Phase 2 budget) so `ParseDryRunPlan` can exclude derivations
     that Nix itself marks as local-only (`allowSubstitutes = false`). On an `aarch64-darwin` dry
     run verified against this tree, four of the five planned derivations (`builder.pl.drv`,
     `procps-1003.1-2008.drv`, `nodejs-24.22.3.drv`, and `yolo-noncontainer-profile.drv`) are
     trivial text or symlink wrappers with `allowSubstitutes: false` and `preferLocalBuild: true`;
     only `mise-2026.11.6.drv` is a real substitutable build.

### Pure plan parser (`ParseDryRunPlan`)

`ParseDryRunPlan(exitCode, stderr, ok, drvShowJSON)` performs no I/O:

- Reuses `nixdiag.ParseDryRunWillBuild(exitCode, stderr, ok)`. `WillBuildUnknown` maps to
  `ProbeInconclusive`; `WillBuildNo` maps to `NoSourceBuild`.
- Parses `drvShowJSON` (handling both Nix 2.3x's `{"derivations": {...}, "version": 4}` envelope
  and older top-level maps, checking both `structuredAttrs.allowSubstitutes == false` and legacy
  `env.allowSubstitutes == ""`). Any planned derivation with `allowSubstitutes == false` is
  excluded because Nix builds it locally even when Cachix is 100% populated — waiting for Cachix
  can never remove it. If `drvShowJSON` is unavailable or unparseable, fall back to
  `ProbeInconclusive` unless `*-mise-*.drv` is already directly listed in `will be built:` (which
  is already known to be a real source build).
- **`NoSourceBuild`:** zero substitutable derivations remain after filtering local-only builds.
  Even after a `flake.lock` bump that moves `nodejs`, `procps`, `builder.pl`, or
  `yolo-noncontainer-profile`, having `mise` and all other substitutable packages already local
  or in `will be fetched:` means only trivial ~1-second local wrappers remain — proceed straight
  to `nix build` with **no warning and no prompt**.
- **`SourceBuildNeeded`:** one or more substitutable derivations remain in `will be built:`.
  Classified along two orthogonal axes so the disclosure never exaggerates or misleads:
  - **Build kind (`SourceBuildKind`):**
    - **`MiseSourceBuild`** when `*-mise-*.drv` is among the remaining substitutable derivations:
      discloses that `mise` will compile from source (~18–27 minutes) and lists any additional
      substitutable derivations if present.
    - **`OtherFloorSourceBuild`** when one or more non-local-only floor derivations must compile
      but `mise` is **not** among them: discloses the exact substitutable derivation name(s) that
      will be built from source **without** claiming an 18–27 minute `mise` build, while still
      applying [OQ-FC1](#OQ-FC1) so the user can hold the previous compatible floor or proceed.
  - **Cause (`SourceBuildCause`):**
    - **`UntrustedSubstituter`** when stderr contains `ignoring untrusted substituter` naming
      `yolo-jail.cachix.org` (the exact warning Nix prints with `--accept-flake-config`, e.g.
      `warning: ignoring untrusted substituter 'https://yolo-jail.cachix.org', you are not a
      trusted user.`, with `ignoring untrusted flake configuration setting` accepted as a
      secondary fallback): the local Nix daemon ignored Cachix because this user is not in
      `trusted-users` (even if Cachix already has `mise`). The notice names the exact fix (add
      the user to `trusted-users` in `/etc/nix/nix.conf` per the macOS Nix install guide) instead
      of blaming CI, while still applying [OQ-FC1](#OQ-FC1) so the user is not trapped in a
      source build right now.
    - **`CachixUnreachable`** when Nix reported `unable to download` against
      `yolo-jail.cachix.org`: the notice states that Cachix could not be reached so Nix would
      build from source, and applies [OQ-FC1](#OQ-FC1).
    - **`CachixMiss`** otherwise: `darwin-floor-cache` is likely still populating Cachix; the
      notice prints the workflow URL
      (`https://github.com/mschulkind-oss/yolo-jail/actions/workflows/darwin-floor-cache.yml`)
      and applies [OQ-FC1](#OQ-FC1).

### Pure decision function (`DecideFloorCacheMiss`)

`DecideFloorCacheMiss(probe, prevFloor, env, isTTY)` takes the probe outcome (`NoSourceBuild`,
`SourceBuildNeeded` + kind + cause + derivation names, `ProbeTimedOut` + phase, or
`ProbeInconclusive`), the best compatible previous floor candidate (if any), explicit environment
hatches (`YOLO_HOLD_DARWIN_FLOOR`, `YOLO_ALLOW_SOURCE_DARWIN_FLOOR`), and whether both stdin and
stderr are TTYs (matching `internal/cli/run/migrateoffer.go`). It performs no I/O and returns a
pure action (`BuildNormally`, `HoldPrevious`, `PromptUser`, `WarnAndBuild`, or `Refuse`) plus
structured disclosure text. The exact mapping on `SourceBuildNeeded` is settled by
[OQ-FC1](#OQ-FC1).

### Alternatives considered and rejected

- **Direct HTTP narinfo probing of `yoloNoncontainerProfile` (rejected).** Probing
  `https://yolo-jail.cachix.org/<hash>.narinfo` for the floor profile has two structural flaws:
  1. *False alarms:* `yoloNoncontainerProfile` is a `pkgs.buildEnv` over ~30 packages
     (`flake.nix:2482-2486`). Any change that leaves `mise` untouched still produces a new,
     uncached profile hash; on a 404 there is no `References:` header to inspect, so a profile
     probe would falsely warn of an 18–27 minute build (or refuse under Option C) when only a
     trivial `buildEnv` symlink farm needs assembly.
  2. *Missed builds for untrusted users:* a direct HTTP 200 ignores whether the local Nix daemon
     actually honors `extra-substituters`. An untrusted macOS user would get a green `CacheHit`
     and then silently compile `mise` from source anyway.
  Using `nix build --dry-run` plus `nix derivation show` eliminates both failure modes using
  Nix's own planner and derivation metadata, and requires no custom HTTP client or narinfo
  parser.
- **Name-only allowlist excluding only `*-yolo-noncontainer-profile.drv` (rejected).** Verified
  against this tree on `aarch64-darwin`: `builder.pl.drv`, `procps-1003.1-2008.drv`, and
  `nodejs-24.22.3.drv` are also trivial text/symlink derivations marked `allowSubstitutes: false`
  and `preferLocalBuild: true` that Nix always plans to build locally even when Cachix is full.
  Reading `allowSubstitutes` from `nix derivation show` filters all local-only derivations
  generically without maintaining a fragile package-name allowlist.
- **Querying the GitHub Actions API (rejected).** Unauthenticated GitHub API calls share a
  60 req/hr per-IP rate limit, add an external dependency, and do not apply to forks or mirrors.
  Printing the workflow URL on `CachixMiss` lets a human check CI progress on demand.

## 3. Holding a previous floor safely without silent fallback

Standing ruling [`PD-NF1`](../reference/program-delivery/rulings.md#PD-NF1) (owner ruling,
2026-10-16) forbids *silent* fallback to an older version for everything `yolo` installs from an
upstream. Holding a previous Darwin floor is therefore **never silent**: it happens only via an
explicit interactive choice or explicit opt-in hatch (ruled in [OQ-FC1](#OQ-FC1)), and every
launch running on a held floor prints a persistent disclosure line naming the held store path
and explaining why the current `flake.lock` floor was held back.

Four designer decisions (reversible by the owner) govern state ownership and safety:

- **Strict non-flake compatibility ([FC-D1](#FC-D1)).** A previous floor record is eligible to
  be held only when it matches the current launch's `system`, declared `packages:`, and
  `NIXPKGS_*` environment — differing *only* in `flake.nix`/`flake.lock` — and when its GC-root
  symlink still targets its existing `ProfilePath`. If `packages:` or `NIXPKGS_*` also changed,
  no compatible previous floor exists; `yolo` never silently drops a requested package
  ([`OQ-P1`](../reference/macos-user-provisioning.md#oq-p1)). Among multiple eligible records, pick
  the most recently used (highest record `mtime`).
- **Record schema and existing state ([FC-D3](#FC-D3)).** Add a `config_key` field (hashing
  `system`, `packages:`, and `NIXPKGS_*`, excluding `flake.nix`/`flake.lock`) to `floorRecord`
  and bump `floorRecordVersion` from `darwin-floor-record/1` to `darwin-floor-record/2`. Existing
  v1 records on disk are treated as ordinary misses on the first launch after upgrade and age out
  under `ReapContentRoots` with no migration step.
- **One writer and no cache poisoning ([FC-D4](#FC-D4)).** `MaterializeWithObserver` remains the
  sole writer of `floor-*.floor.json` records and `ProfileRootLink`. When holding `prevLink`, it
  **must not** write a record under the new `flake.lock`'s key (which would permanently pin the
  old floor even after Cachix fills). Instead, it runs `touchFloor(prevLink)`,
  `holdRoot(prevLink)` (shared flock so `ReapContentRoots` cannot collect it mid-session),
  `pointCurrent(home, prev.ProfilePath)`, and `ReapContentRoots(home, prevLink, ...)`. The next
  launch after Cachix finishes filling sees `NoSourceBuild` for the new key and upgrades cleanly.
- **Fork-build toolchain consistency ([FC-D5](#FC-D5)).** `MaterializeFloorAtWithObserver`
  (`internal/cli/capturehost.go`) also realizes `yoloNoncontainerProfile` for macOS fork builds.
  When a launch holds a previous floor (or `YOLO_HOLD_DARWIN_FLOOR=1` is set), fork-build
  toolchain materialization honors the same held floor when compatible, rather than triggering an
  18-minute `mise` build mid-launch.

## 4. Failure paths, degenerate inputs, concurrency, and forbidden behavior

| Case | Behavior |
| :--- | :--- |
| **Warm `cachedFloor` hit** | Skip both probe phases completely; zero `nix` invocations and zero network traffic. |
| **`flake.lock` or `flake.nix` changed, but only local-only (`allowSubstitutes=false`) derivations are planned** (e.g. `builder.pl`, `procps`, `nodejs` wrapper, `yolo-noncontainer-profile`) | Phase 2 filters out `allowSubstitutes=false` derivations via `nix derivation show`; zero substitutable derivations remain, so it returns `NoSourceBuild` and runs `nix build` with no warning or prompt. |
| **Another real substitutable floor package (not `mise`) must compile** | Phase 2 returns `SourceBuildNeeded` (`OtherFloorSourceBuild`) naming the exact planned derivation(s) without falsely claiming an 18–27 minute `mise` build, and applies [OQ-FC1](#OQ-FC1). |
| **Untrusted Nix user (`extra-substituters` ignored)** | Phase 2 detects `ignoring untrusted substituter` naming `yolo-jail.cachix.org` plus substitutable derivation(s) in `will be built:`; returns `SourceBuildNeeded` (`UntrustedSubstituter`), discloses the `trusted-users` fix, and applies [OQ-FC1](#OQ-FC1). |
| **Cachix unreachable during Phase 2 (`unable to download`)** | If substitutable derivation(s) appear in `will be built:`, returns `SourceBuildNeeded` (`CachixUnreachable`), discloses that Cachix was unreachable, and applies [OQ-FC1](#OQ-FC1) so a compatible held floor can still be chosen. |
| **Phase 1 timeout (10m) or Phase 2 timeout (30s)** | Return `ProbeTimedOut` and emit a **persistent disclosure notice** naming which phase timed out (never silent). When a compatible previous floor exists, **offer to hold it** on a TTY (`[H]old previous floor / [b]uild anyway / [a]bort`, stating that the cache check timed out rather than confirming a miss); non-interactively (or with no compatible floor), print the notice naming `YOLO_HOLD_DARWIN_FLOOR=1` (if eligible) and proceed to `nix build`. |
| **Phase 1 or Phase 2 non-zero exit (real flake eval error)** | Return `ProbeInconclusive`, emit a persistent one-line disclosure notice, and fall through to normal `nix build`, which surfaces the real flake error loudly. |
| **No compatible previous floor** (fresh Mac, GC'd roots, or changed `packages:`) | `prevFloor` is absent. Never offer "hold previous"; warn, prompt to build/abort, or refuse per [OQ-FC1](#OQ-FC1). |
| **Fork or checkout with no Cachix substituter in `flake.nix`** | Handled natively by `nix build --dry-run`; no custom `flake.nix` parsing needed. |
| **Concurrent launches during a Cachix miss** | Each launch runs the read-only probe independently; `holdRoot` takes shared `LOCK_SH` flocks on `prevLink.lock`, so concurrent holds are safe and idempotent. |

**Forbidden behavior:** never silently hold an older floor; never write a held floor under the
new `flake.lock` key; never fall through from a probe timeout to `nix build` without a persistent
disclosure notice; never raise a false 18-minute alarm when only local-only
(`allowSubstitutes = false`) derivations remain; never claim an 18–27 minute `mise` build when
only a different package is uncached; never drop a newly declared `packages:` entry to reuse an
older profile.

## 5. What done looks like

1. A warm `macos-user` launch whose `flake.lock` and `packages:` have not changed runs no
   `nix eval` and no `nix build --dry-run`.
2. When a `flake.lock` bump moves `nixpkgs` and `mise` while Cachix is still filling, Phase 1
   streams visible input-fetch progress within its 10-minute budget, Phase 2 sees `*-mise-*.drv`
   among the substitutable derivations in `will be built:`, and the launch follows the owner's
   [OQ-FC1](#OQ-FC1) ruling instead of silently compiling `mise` from source.
3. When a `flake.lock` or `flake.nix` change leaves `mise` (and all other substitutable packages)
   cached/local and only requires local-only (`allowSubstitutes = false`) derivations such as
   `builder.pl`, `procps`, `nodejs` wrapper, or `yolo-noncontainer-profile`, Phase 2 returns
   `NoSourceBuild` with no false alarm; when another real substitutable package (not `mise`) must
   compile, the notice names it accurately without claiming an 18–27 minute `mise` build.
4. When a macOS user is not in Nix's `trusted-users`, Phase 2 matches Nix's real
   `--accept-flake-config` `ignoring untrusted substituter` warning for `yolo-jail.cachix.org`
   (pinned by unit-test fixtures captured from the real flags) and discloses the `trusted-users`
   fix rather than blaming CI or reporting a false cache hit.
5. A launch running on a held floor prints a persistent disclosure naming the held store path,
   holds its GC-root lock for the session, writes no record under the new `flake.lock` key, and
   automatically upgrades to the new floor on the next launch once Cachix serves `mise`.
6. A Phase 1 or Phase 2 timeout emits a persistent disclosure notice, offers a compatible held
   floor on a TTY (or names `YOLO_HOLD_DARWIN_FLOOR=1` non-interactively), and never silently
   holds an old floor or silently starts an unannounced build.

## 6. Open questions

1. 💬 **OQ-FC1: When a macOS launch sees the new toolchain update isn't cached yet and would take ~18–27 minutes to compile, what should `yolo` do?**

   **Who hits this and what their day-to-day is:** This is **not** a Homebrew/release user — tagged releases wait for CI to finish uploading to Cachix before publishing, so release users always get prebuilt binaries. The people who hit this are **you (and any Mac contributor) running `yolo` directly from a git checkout of `yolo-jail` `main`** (`git pull && just install` on a Mac) right after a commit bumps `flake.lock`, during the ~20-minute window while GitHub Actions (`darwin-floor-cache`) is still compiling and pushing the new `mise` binary to `yolo-jail.cachix.org` (or if the user isn't in Nix `trusted-users`, or Cachix is temporarily down). Today, launching `yolo` in that window silently starts an 18–27 minute local Rust/mise compile even though yesterday's compatible toolchain is already on disk. Silent fallback is off the table ([`PD-NF1`](../reference/program-delivery/rulings.md#PD-NF1)), so the question is how `yolo` should handle it — or whether to keep it minimal since it only affects raw-`main` Mac installs and cache misses.

   - **A — Ask in plain English, including a "use the previous toolchain now and build the update in the background" choice (default: use previous for now).** When running interactively with a compatible previous toolchain on disk, show a plain-English prompt:
     - *1) Keep using the previous toolchain for now* (default — starts immediately; next launch picks up the prebuilt cache once CI finishes)
     - *2) Use the previous toolchain now and build the update in the background* (starts immediately while a detached background build prepares the new toolchain locally)
     - *3) Build the update now (~18–27 min)*
     - *4) Cancel*
     In scripts or when no previous toolchain exists, print a clear one-line warning naming `YOLO_HOLD_DARWIN_FLOOR=1` and build.
   - **B — Same plain-English interactive prompt, without the background build option.** Offer *Keep using the previous toolchain for now* (default), *Build the update now (~18–27 min)*, or *Cancel* — relying on Cachix to finish in CI rather than running a local background compile.
   - **C — Print a warning and start building anyway (minimal).** Never prompt; print a clear notice naming the ~18–27 min build (and `trusted-users` fix if misconfigured) plus `YOLO_HOLD_DARWIN_FLOOR=1` so a raw-`main` Mac developer can Ctrl-C and relaunch on the previous toolchain.
   - **D — Stop and refuse before building.** Refuse both interactively and in scripts, printing the two explicit override flags (`YOLO_HOLD_DARWIN_FLOOR=1` to keep the previous toolchain, or `YOLO_ALLOW_SOURCE_DARWIN_FLOOR=1` to compile it locally).
   - **E — Close / won't-fix (not worth the complexity for raw-`main` Mac checkouts).** Leave launch behavior unchanged and only diagnose `trusted-users` misconfiguration if needed.

   <!-- vantage: question id=OQ-FC1 leaning="A — ask in plain English with options to use the previous toolchain now (wait for CI), use it now while building in the background, build now, or cancel (or C/E if raw-main Mac checkouts don't warrant an interactive prompt)." -->

   _Leaning:_ A — ask in plain English with options to use the previous toolchain now (wait for CI), use it now while building in the background, build now, or cancel (or C/E if raw-`main` Mac checkouts don't warrant an interactive prompt).

   **Answer:**
   > _(empty — fill in when decided)_

## 7. Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-FC2"></a>[`OQ-FC2`](#OQ-FC2) | Option A — launch-time (and macOS fork-build toolchain) check only; keep `just install` fast, offline-capable, and free of Nix evaluation. | 2026-12-24 | [§2](#2-detecting-an-imminent-source-build-before-running-nix-build) | — (awaits [OQ-FC1](#OQ-FC1)) |
| <a id="FC-D1"></a>FC-D1 | *Designer's decision (reversible by the owner).* Only a previous floor record matching the exact `system`, declared `packages:`, and `NIXPKGS_*` (differing only in `flake.nix`/`flake.lock`) whose GC root still points at an existing store path is eligible to be held. | 2026-12-24 | [§3](#3-holding-a-previous-floor-safely-without-silent-fallback) | — (awaits [OQ-FC1](#OQ-FC1)) |
| <a id="FC-D2"></a>FC-D2 | *Designer's decision (reversible by the owner).* Separate the pre-build check into a two-phase effectful probe — Phase 1 floor `nix eval` input prefetch (10-minute budget matching `DefaultSkipEvalTimeout`, visible progress via `MaterializeObserver.OnStatus`, local `/nix/store` fast path) and Phase 2 `nix build --dry-run` + `nix derivation show` substituter plan (30-second budget, inputs already local) — paired with pure `ParseDryRunPlan` (reusing `nixdiag.ParseDryRunWillBuild`, excluding local-only `allowSubstitutes=false` derivations, distinguishing `MiseSourceBuild` vs `OtherFloorSourceBuild`, and detecting `UntrustedSubstituter` via `ignoring untrusted substituter` for `yolo-jail.cachix.org` / `CachixUnreachable` / `CachixMiss`) and pure `DecideFloorCacheMiss`; timeouts always emit a persistent disclosure and may offer a compatible held floor. | 2026-12-24 | [§2](#2-detecting-an-imminent-source-build-before-running-nix-build) | — (awaits [OQ-FC1](#OQ-FC1)) |
| <a id="FC-D3"></a>FC-D3 | *Designer's decision (reversible by the owner).* Extend `floorRecord` with `config_key` and bump `floorRecordVersion` to `darwin-floor-record/2`; treat existing v1 records as ordinary cache misses with no migration script. | 2026-12-24 | [§3](#3-holding-a-previous-floor-safely-without-silent-fallback) | — (awaits [OQ-FC1](#OQ-FC1)) |
| <a id="FC-D4"></a>FC-D4 | *Designer's decision (reversible by the owner).* `MaterializeWithObserver` remains the sole writer of floor records and `ProfileRootLink`; holding a previous floor touches, locks (`holdRoot`), and points at `prevLink` and never writes a record under the new `flake.lock` key. | 2026-12-24 | [§3](#3-holding-a-previous-floor-safely-without-silent-fallback) | — (awaits [OQ-FC1](#OQ-FC1)) |
| <a id="FC-D5"></a>FC-D5 | *Designer's decision (reversible by the owner).* macOS fork-build toolchain materialization (`MaterializeFloorAtWithObserver`) honors the same held-floor decision when a compatible previous floor exists. | 2026-12-24 | [§3](#3-holding-a-previous-floor-safely-without-silent-fallback) | — (awaits [OQ-FC1](#OQ-FC1)) |

## 8. Next work — settle this design and cut build items

### Route Darwin floor cache-miss rulings into build items

Mac users tracking the main branch currently hit an unexpected 18–27 minute source build of mise
when they launch right after a lockfile update while the continuous-integration workflow is still
uploading the new Darwin floor to Cachix. Because choosing between an interactive hold prompt, a
warning-only notice, or a hard refusal — and deciding whether host installation should also check
— are product experience calls only the owner can settle, this design cannot be split into
implementation tasks yet. Once the owner rules on both open questions above, a follow-up design
pass must fold those rulings into the normative design and write a companion implementation plan
with concrete build items.

<!-- tillr: item id="item-darwin-floor-cachix-race-design" paths="docs/design/darwin-floor-cachix-race.md,docs/design/darwin-floor-cachix-race-plan.md,docs/plans/roadmap.md" seat="design" from="item-idea-ecaf539546" prose="2" -->

- **c1:** Both open questions ([`OQ-FC1`](#OQ-FC1), [`OQ-FC2`](#OQ-FC2)) are compacted into the body and Decision Ledger of `docs/design/darwin-floor-cachix-race.md`, and the frontmatter is updated to `status: accepted` and `stage: DECIDED`.
- **c2:** A companion implementation plan (`docs/design/darwin-floor-cachix-race-plan.md`) is written against the live tree with ordered build items covering the `floorRecord` `config_key` bump, the two-phase `nix eval` + `nix build --dry-run` + `nix derivation show` probe, the pure `ParseDryRunPlan` (reusing `nixdiag.ParseDryRunWillBuild`, filtering `allowSubstitutes=false` local-only derivations, distinguishing `mise` from other substitutable builds, and matching `ignoring untrusted substituter` against captured `--accept-flake-config` fixtures) and `DecideFloorCacheMiss` planners, launch and fork-build wiring, and unit tests.
- **c3:** Every build item in the companion plan names exact file fences, production caller tests, and verification commands.
- **c4:** `uvx vantage-check` passes cleanly on the updated design document, companion plan, and `docs/plans/roadmap.md`.

**Outcomes:**
- Fold the owner's launch-behavior and install-scope rulings into the settled Darwin floor design.
- Produce a ready-to-build companion plan that keeps the two-phase dry-run probe accurate and never falls back silently.
- Route the resulting build items cleanly from the roadmap so implementers can execute without guessing.

**Agent Details:**
- **Ref:** `docs/design/darwin-floor-cachix-race.md` ([`OQ-FC1`](#OQ-FC1), [`OQ-FC2`](#OQ-FC2), [`FC-D1`](#FC-D1)–[`FC-D5`](#FC-D5))
- **Where:** `docs/design/darwin-floor-cachix-race.md`, `docs/design/darwin-floor-cachix-race-plan.md`, `docs/plans/roadmap.md`
- **Verify:** `uvx vantage-check docs/design/darwin-floor-cachix-race.md docs/design/darwin-floor-cachix-race-plan.md docs/plans/roadmap.md` exits 0 with zero unanswered questions remaining.
