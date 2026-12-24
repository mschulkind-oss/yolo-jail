---
title: "Live pack upgrade coherence: companion files, multi-jail fan-out, and fork-lock repair"
date: 2026-12-24
status: draft
stage: DESIGN
next: "Rule OQ-LPU1 and OQ-LPU2 — companion-files live swap and host --all fan-out wait on them"
depends-on:
  - live-pack-program-upgrade.md
tags: [design, packs, live-apply, files, programs, tcb]
summary: "Reconciles YOLO-JAIL-88 against the already-landed `yolo pack upgrade` binary-swap mechanism and designs the remaining gaps blocking live `mschulkind-oss/tillr` upgrades in running consumer jails: companion read-only `files` coherence, host multi-jail fan-out, the source-fork lockfile defect, and multi-file `produces` publication."
vantage:
  status-chip: true
design-audit:
  content-sha256: "93d8f0aeb50649968e5c3d57fe6fecebf32227277f638e4f0d2ac8f5acfa25df"
  open-oqs:
    - OQ-LPU1
    - OQ-LPU2
---

# Live pack upgrade coherence: companion files, multi-jail fan-out, and fork-lock repair

**Status:** 2026-12-24. Base binary live-upgrade path landed (`6400af3bf`–`73bd4988c`); residual coherence gaps unbuilt. Evidence verified at `5828f26f1`.

> **In short.** `yolo pack upgrade <pack>` already swaps `[[program]]` binaries live without mutating `pack-trees/.live`, so the base mechanism is not rebuilt here; what still strands packs like `mschulkind-oss/tillr` half-upgraded is companion read-only `files` skew, single-workspace host targeting, a source-fork lockfile bug, and single-file binary copying for multi-file `produces` captures.

**Why it matters.** Live-upgrading `tillr` today swaps its binaries into `~/.yolo/bin/live` while leaving `~/.local/share/tillr` bound to the launch-time pack tree, breaking `tillr-drain`'s `support-revision` check until a full `yolo stop && yolo`.

**The shape.** Keep `pack-trees/.live` strictly immutable; repair the `forks.lock.json` write path and multi-file `produces` materialization immediately as unblocked build items; and settle whether companion read-only `files` trees swap through a separate `:ro` live-files anchor or fail closed before touching binaries, plus whether host upgrades fan out via `--all`.

**Cost.** If companion `files` swap live, one additional per-launch `:ro` anchor (`live-files/<launchID>`) and per-pack generation-symlink indirection (`<pack>/current -> gen-<n>`) for boot-declared `kind = "files"` trees; if fail-closed refusal is chosen, `files`-changing upgrades still require relaunch.

**Start at [§2](#2-the-three-residual-gaps-blocking-live-tillr-upgrades)** — the gaps that remain after the landed binary-swap path.

**Needs your ruling:** [OQ-LPU1](#OQ-LPU1), [OQ-LPU2](#OQ-LPU2).

**Reads with:** [`live-pack-program-upgrade.md`](live-pack-program-upgrade.md) (the landed binary-swap design, `LPU-D1`–`LPU-D6`), [`live-pack-program-upgrade-plan.md`](live-pack-program-upgrade-plan.md) (completed `t1`–`t4` plan awaiting stage reconciliation), [`BACKLOG.md`](../plans/BACKLOG.md#live-yolo-pack-upgrade-for-companion-files-surfaces) (the 2026-12-17 `tillr` `support-revision` incident), and [`item-idea-0680abb4b3.txt`](../intake/item-idea-0680abb4b3.txt) (the saved `YOLO-JAIL-88` intake words).

---

## 1. What is already landed — and deliberately not re-implemented

The core request in [`item-idea-0680abb4b3.txt`](../intake/item-idea-0680abb4b3.txt) (`YOLO-JAIL-88`) — making `yolo pack upgrade <pack>` apply source-built pack programs live in a running consumer jail without `yolo stop && yolo` while preserving pack-tree immutability, TCB invariants, and `pack-trees/.live` attach semantics — is **already designed and landed** under [`live-pack-program-upgrade.md`](live-pack-program-upgrade.md) (`LPU-D1`–`LPU-D6`, commits `6400af3bf`, `d13205b08`, `8bdabc178`, `42bca3a8c`, `73bd4988c`, `0ea3d6302`, `5281c48f5`):

- **Immutable pack trees and attach semantics (`pack-trees/.live`):** Each fresh launch writes a single immutable generation under `AGENTS_DIR/<cname>/pack-trees/<gen>` and records its basename in `pack-trees/.live` ([`packtree.go`](../../internal/cli/run/packtree.go#L168-L218)). `yolo pack upgrade` resolves requested packs in a disposable scratch directory and never edits `pack-trees/<gen>` or `.live`. Attach continues reading `.live` without re-staging.
- **Separate `:ro` live binary overlay:** Upgraded binaries land in `AGENTS_DIR/<cname>/live-programs/<launchID>` (mounted `:ro` at `/home/agent/.yolo/bin/live` on Podman, or exposed as a host-owned `0755` directory on `SandboxPath` for `macos-user` / Seatbelt), placed behind `BlockDir()` and ahead of `LaunchDir()` in `HomePathDirs` ([`boot.go`](../../internal/entrypoint/boot.go#L696)). Binaries swap atomically via same-filesystem `os.Rename` ([`packupgrade.go`](../../internal/cli/packupgrade.go#L691-L733)).
- **TCB invariants:** Every build runs sealed via `buildFork` / `runCaptureJail`; raw host paths and traversal references are refused before resolution by `validatePackUpgradeRef` ([`packupgrade.go`](../../internal/cli/packupgrade.go#L112-L148)); in-jail invocations dial the per-launch loopback-TLS doorway `yolo internal daemon pack-upgrade` (`--end-with-pid` bound to the keeper, [`loopholesruntime.go`](../../internal/cli/run/loopholesruntime.go#L2678-L2759)); and `apple-container-self` and `yolo host` refuse live swap honestly with the exact next CLI verb.
- **Source-built pack programs (`via: "pack"` and `via: "source"`):** `upgradeOnePack` ([`packupgrade.go`](../../internal/cli/packupgrade.go#L477-L638)) resolves both pack-tree programs and source forks, fetches remote pack refs with `Force: true` (including unambiguous short names like `tillr` for `mschulkind-oss/tillr`), reuses `capture.Store` hits across jails, and builds misses sealed.

**Deliberately not done:** This design does not replace, duplicate, or widen `live-programs/<launchID>`, the loopback-TLS doorway, or `pack-trees/.live` (matching [`milestone-reset-audit-2026-12-19.md`](../plans/milestone-reset-audit-2026-12-19.md#r030)). Both [`live-pack-program-upgrade.md`](live-pack-program-upgrade.md) and [`live-pack-program-upgrade-plan.md`](live-pack-program-upgrade-plan.md) still carry `stage: DECIDED` even though Tasks `t1`–`t4` have landed; reconciling their stage to `BUILT` (after confirming native acceptance) is folded into the closing design-seat item below.

---

## 2. The three residual gaps blocking live `tillr` upgrades

Even with `LPU-D1`–`LPU-D6` landed, live-upgrading source-built packs such as `mschulkind-oss/tillr` across running consumer jails still fails or misbehaves in three concrete ways:

1. **Companion read-only `files` surface skew (observed 2026-12-17, [`BACKLOG.md`](../plans/BACKLOG.md#live-yolo-pack-upgrade-for-companion-files-surfaces)):** `yolo pack upgrade` swaps only `[[program]]` binaries (`LPU-D2`). Companion `kind = "files"` trees (such as `tillr`'s `~/.local/share/tillr`) stay bound to the launch-time pack tree. When an upgraded binary validates a `support-revision` or schema file inside its companion `files` tree, the running jail is stranded half-upgraded until `yolo stop && yolo`.
2. **Single-workspace host targeting:** On the host, `upgradePacksOnHost` ([`packupgrade.go`](../../internal/cli/packupgrade.go#L870-L936)) upgrades only the running jail for `os.Getwd()`. Upgrading a shared pack like `tillr` across several running consumer jails requires repeating the command in each workspace.
3. **Two concrete implementation defects in [`packupgrade.go`](../../internal/cli/packupgrade.go):**
   - **Wrong lockfile for `via: "source"` forks ([`packupgrade.go`](../../internal/cli/packupgrade.go#L517-L518)):** `upgradeOnePack` passes `packsrc.LockPath(paths.UserConfigPath())` (`packs.lock.json`) to `packload.RepinForks` instead of `packsrc.ForkLockPath(paths.UserConfigPath())` (`forks.lock.json`). Every other caller (`forkbuild.go`, `forkpin.go`, `describe.go`) reads and writes `forks.lock.json`, so live upgrades of source forks write pins to the wrong file and leave the real fork lock stale.
   - **Single-file binary publication for multi-file `produces` ([`packupgrade.go`](../../internal/cli/packupgrade.go#L691-L733)):** `atomicSwapProgramBinary` copies only one regular file (`f.Bin`) into `liveDir/<bin>`. Unlike `entrypoint/forklauncher.go`, which materializes a full capture entry tree on fresh launch, a `via: "pack"` program (whose `PackTreeProduces` stores `.local/bin/<bin>` plus `.local/lib/yolo-programs/<bin>/`) or a `via: "source"` fork declaring multiple executables or sibling runtime assets silently loses those sibling files during live upgrade.

---

## 3. Architecture: pure planning, effectful shell, and one-writer boundaries

Every live-upgrade change preserves the pure-vs-effectful split and explicit single-writer ownership:

### 3.1 Pure planning (`internal/cli` upgrade planner)

All policy and coherence checks run as pure functions over immutable inputs before any file or lock mutation:

- **Host-path fence (`validatePackUpgradeRef`):** rejects raw host paths, `file://`/`git+file://`, null bytes, and `..` traversal before pack resolution.
- **Companion `files` diffing (pure):** given the booted pack manifest/tree (read from `pack-trees/.live`) and the newly resolved scratch pack tree, compute a deterministic content digest per `kind = "files"` contribution (`into` target + tree digest) and classify the upgrade as:
  - `unchanged`: all `files` digests match the booted tree (binary-only swap is coherent);
  - `existing-targets-changed`: only `files` targets already declared and mounted at boot changed content;
  - `topology-changed`: a `files` target was added, removed, or changed kind/mode, or a non-`files`/non-`program` surface (`loophole`, `mount`, `reads-host`, `hook`, `env`, `config`) changed.
- **Multi-file `produces` classification (pure, [`LPUC-D3`](#LPUC-D3)):** inspect `produces`, `entry.Tree`, and `capture.ReadManifest(entry.Root)` before touching `liveDir`:
  - `single-binary`: only one standalone regular executable is produced (no sibling assets in `PackTreeProgramDir` and no second output in `produces`) — swap directly into `liveDir/<bin>` as today.
  - `multi-file-tree`: every declared `produces` entry is either an executable under a standard bin directory (`.local/bin/*`, `.npm-global/bin/*`, `go/bin/*`, `bin/*`) or the program's `PackTreeProgramDir` (`.local/lib/yolo-programs/<bin>`). Because pack programs are built in place at `~/.local/lib/yolo-programs/<bin>` (`BG-D4`), a build can embed absolute self-references (interpreter lines, `RUNPATH`, generated configs) that break or silently mix old and new files once moved to another path inside the same `$HOME` — a move that `capture.Materialize`'s cross-home relocation contract does not catch. Therefore, before touching `liveDir`, read `capture.ReadManifest(entry.Root)` and refuse with `yolo stop && yolo` if `manifest.RefScan != capture.RefScanFull` (file-content references were not scanned). Next, use `manifest.AbsoluteRefs` strictly as the index of which entries inside the moved outputs to inspect — because for `capture.RefFileContent`, `AbsoluteRef.Value` records only the prefix `manifest.Home` (never the full referenced path), so harmless mentions of `/home/agent` in documentation or test files (as in source-built `tillr` captures) appear in `AbsoluteRefs`. Build the set of moved output absolute paths under `manifest.Home` (`<manifest.Home>/.local/lib/yolo-programs/<bin>` and `<manifest.Home>/<declared-bin-path>` for each declared bin output): for each `capture.RefSymlinkTarget` entry, compare its recorded full target (`ref.Value`) against those paths (exact match or `<absOut>/` prefix); for each `capture.RefFileContent` entry, read the file inside `entry.Tree` and refuse with `yolo stop && yolo` only if its bytes contain one of those moved output absolute paths. Files that mention `manifest.Home` without naming any moved output path pass the gate and upgrade live. Fail-closed refusal on real self-references is chosen over in-jail path rewriting (which would have to target the guest-visible path such as `/home/agent/.yolo/bin/live/.trees/...`, not the host path). When the gate passes, materialize the declared outputs into `liveDir/.trees/<bin>/<entry.Key>-<nonce>/` (verifying every symlink stays inside `entry.Tree`), then atomically `os.Rename` relative symlinks `liveDir/<name> -> .trees/<bin>/<entry.Key>-<nonce>/<rel-target>` for each declared bin executable, and prune older `.trees/<bin>/` generations beyond `keep = 2`.
  - `unsupported-home-asset`: a `via: "source"` fork declares a non-bin `produces` path outside `PackTreeProgramDir` (an arbitrary `$HOME/...` runtime data file that cannot be served from `liveDir`) — refuse before touching `liveDir` with a message naming `yolo stop && yolo` rather than silently dropping it.
- **Consumer-jail target selection (pure, for `--all` if [OQ-LPU2](#OQ-LPU2) chooses Option A):** given the enumerated live jail records (`cname`, `workspace`, `setup`, `backend`, `selectedPacks`, `launchID`), filter to jails whose booted pack set includes `<pack>`, sort deterministically by `cname`, and partition into `eligible` (`podman`, `macos-user`) vs `unsupported` (`apple-container-self`, legacy jails lacking a live anchor).

### 3.2 Effectful shell and one-writer rules

| State | Single writer | Locking and invariant |
| :--- | :--- | :--- |
| `AGENTS_DIR/<cname>/pack-trees/<gen>` and `.live` | Launch / teardown (`internal/cli/run/packtree.go`) | **Never written by `yolo pack upgrade`.** Read-only input for booted-tree comparison and attach. |
| `AGENTS_DIR/<cname>/live-programs/<launchID>` | Host `pack-upgrade` runner (`internal/cli/packupgrade.go`) | Serialized by per-jail `pack-upgrade.lock` (`20m` wait bound). Single binaries use same-FS temp file + `os.Rename`; multi-file captures materialize under `.trees/<bin>/<gen>/` and flip relative symlinks via `os.Rename` (`LPUC-D3`). |
| `AGENTS_DIR/<cname>/live-files/<launchID>/<pack>/` *(only if [OQ-LPU1](#OQ-LPU1) chooses Option A)* | Host `pack-upgrade` runner (`internal/cli/packupgrade.go`) | Serialized by the same per-jail `pack-upgrade.lock`. Per-pack immutable generation dir (`gen-<n>/<slot>`) populated first, then per-pack relative symlink (`<pack>/current -> gen-<n>`) flipped via `os.Symlink` + `os.Rename` inside the `:ro` anchor. |
| `forks.lock.json` | `packsrc.WithForkLock` via `packsrc.ForkLockPath` | Exclusively holds source-fork pins (`LPUC-D1`). Never written into `packs.lock.json`. |

### 3.3 How Option A for companion `files` preserves immutability and TCB invariants

If [OQ-LPU1](#OQ-LPU1) chooses live-swapping companion read-only `files` trees:

1. **Boot-time anchor (one `current` symlink per pack):** At fresh launch, Podman binds `AGENTS_DIR/<cname>/live-files/<launchID>` `:ro` at `/run/yolo/live-files` (outside guest-writable paths). For each pack that declares `kind = "files"` contributions, boot populates `live-files/<launchID>/<pack>/gen-0/<slot>` from the immutable staged pack tree and creates a single relative symlink `live-files/<launchID>/<pack>/current -> gen-0`. Each home-skeleton entry (such as `~/.local/share/tillr`) points to `/run/yolo/live-files/<pack>/current/<slot>` rather than directly into `/ctx/packs`. On `macos-user`, the same host-owned `0755` directory outside sandbox-writable paths holds `<pack>/gen-<n>/<slot>` and `<pack>/current`.
2. **Live upgrade order and mismatch window:** The runner stages `live-files/<launchID>/<pack>/gen-<n>/<slot>` for every `kind = "files"` slot of `<pack>` (leaving all other packs' directories untouched), prepares all upgraded binaries as hidden temp siblings in `live-programs/<launchID>`, flips `<pack>/current` atomically via `os.Symlink` + `os.Rename`, and then atomically renames each binary (or multi-file symlink) into place. Each individual flip is atomic, but there is a brief millisecond window between flipping `<pack>/current` and finishing the binary renames during which a concurrent invocation could observe the new `files` tree alongside an old binary; once the renames finish, both surfaces match with no relaunch. Because both live directories are `:ro` inside the jail, the agent cannot tamper with either; because `pack-trees/<gen>` and `pack-trees/.live` are never touched, attach skew detection and GC liveness proofs (`PruneStaleAgentSubdirsGuarded`) remain unchanged.
3. **Topology ceiling:** Adding a *new* `files` destination path that did not exist at boot, or changing `loophole`/`mount`/`reads-host`/`hook`/`env`/`config`, is never activated live — it is refused or reported as relaunch-only (`yolo stop && yolo`), preserving `LPU-D1`/`LPU-D2` trust equivalence.
4. **Old running jails (existing state):** A jail launched before the `live-files` anchor existed has no `live-files/<launchID>` directory. When companion `files` changed, `yolo pack upgrade` detects the missing anchor and refuses the half-upgrade with `yolo stop && yolo` instead of silently swapping only the binary.

---

## 4. Failure paths, concurrency, bounds, and forbidden behavior

- **Degenerate inputs:** Empty `<pack>` list exits `2` with usage; a pack declaring zero installable `[[program]]` entries reports `skipped`; `--all` with zero running jails selecting `<pack>` prints an honest zero-targets summary and exits `0` without building; `--all` passed from inside a jail is refused with exit `2` (a jail may never enumerate or mutate sibling jails).
- **No silent fallback (`PD-NF1`):** A failed remote ref fetch, failed sealed build, or failed `RepinForks` (including patched forks excluded by `RepinForks`) aborts that pack's swap without touching `live-programs/<launchID>` or `live-files/<launchID>`, and exits non-zero.
- **Concurrency and ordering:**
  - Single-jail upgrades acquire `AGENTS_DIR/<cname>/pack-upgrade.lock` (`20m` wait bound; doorway dial timeout `10s`).
  - Under `--all` (if [OQ-LPU2](#OQ-LPU2) chooses Option A), the host resolves and builds each requested pack **once** into `capture.Store`, then acquires each target jail's `pack-upgrade.lock` one at a time in sorted `cname` order (never holding two jail locks simultaneously, preventing deadlock).
  - Unreadable runtime state (`liveYoloContainers` failure) declines `--all` fan-out rather than guessing an empty or partial live set (reaper/runtime fail-closed rule).
  - Concurrent `yolo attach` reads immutable `pack-trees/.live` and is unaffected by an in-flight live swap.
- **Generation cleanup:** `discardPackTree` removes `live-files/<launchID>` alongside `live-programs/<launchID>` when the jail exits. During a long-lived jail, older generations beyond the previous + current (`keep = 2`) under `live-programs/<launchID>/.trees/<bin>/` and `live-files/<launchID>/<pack>/` are pruned under `pack-upgrade.lock` on the next upgrade.
- **Forbidden behavior:**
  - Never mutate `pack-trees/<gen>` or `pack-trees/.live`.
  - Never write source-fork pins to `packs.lock.json`.
  - Never allow an in-jail `yolo pack upgrade` doorway request to target, enumerate, or inspect any jail other than the calling jail.
  - Never silently drop non-binary sibling assets from a multi-file `produces` capture entry.
  - Never relocate a multi-file `produces` capture into `liveDir/.trees/` when its manifest was not fully scanned (`RefScan != capture.RefScanFull`) or when inspecting the entries indexed by `manifest.AbsoluteRefs` finds a symlink target or file content naming a moved output's absolute path (`<manifest.Home>/.local/lib/yolo-programs/<bin>` or a declared bin path).
  - Never silently strand a running jail with mismatched binary and companion `files` revisions once [OQ-LPU1](#OQ-LPU1) is settled.

---

## 5. What done looks like

1. **Fork-lock repair:** Running `yolo pack upgrade <source-fork-pack>` updates `forks.lock.json` (`packsrc.ForkLockPath`) and leaves `packs.lock.json` untouched; a production call-site test fails if `packupgrade.go` reverts to `packsrc.LockPath`.
2. **Multi-file `produces` fidelity:** Live-upgrading a `via: "pack"` program with sibling assets under `PackTreeProgramDir` or a `via: "source"` fork with multiple bin outputs materializes the tree under `liveDir/.trees/<bin>/<gen>/` and swaps relative symlinks cleanly when the capture manifest passes the full-scan and self-reference gate — including source-built trees whose docs or test files harmlessly mention `<manifest.Home>` without referencing a moved output path; any multi-file capture whose manifest has `RefScan != capture.RefScanFull` or whose `AbsoluteRefs`-indexed symlink targets or file contents contain a moved output's absolute path (`<manifest.Home>/.local/lib/yolo-programs/<bin>` or a declared bin path), or any fork declaring an unsupported `$HOME/...` asset, refuses before touching `liveDir` with `yolo stop && yolo`.
3. **Coherent `tillr` live upgrade:** Upgrading a pack whose `[[program]]` binary checks a revision marker in its companion `kind = "files"` tree either activates both surfaces without `yolo stop && yolo` (Option A) or refuses before swapping the binary and prints `yolo stop && yolo` (Option B), never leaving the running jail broken.
4. **Immutable `.live` and TCB intact:** Before and after `yolo pack upgrade`, `pack-trees/.live` and the booted `pack-trees/<gen>` tree are byte-for-byte unchanged, `yolo attach` uses the booted tree without re-staging, and raw host paths remain refused with exit `2`.
5. **Honest multi-jail / setup reporting:** If `--all` is adopted, `yolo pack upgrade --all <pack>` on the host builds once and swaps every eligible running consumer jail while reporting `apple-container-self` jails as relaunch-required; in-jail `--all` is refused with exit `2`.

---

## 6. Open questions

1. 💬 **OQ-LPU1: When a pack's companion read-only `files` change alongside its `[[program]]` binaries, should `yolo pack upgrade` live-swap them or fail closed?**

   An operator runs `yolo pack upgrade tillr` inside a running consumer jail after `mschulkind-oss/tillr` bumps both its binary and `~/.local/share/tillr/support-revision`. Today [`LPU-D2`](live-pack-program-upgrade.md#LPU-D2) swaps only the binary into `~/.yolo/bin/live`, leaving `~/.local/share/tillr` on the launch-time pack tree and breaking `tillr-drain` until `yolo stop && yolo`. This collides two accepted rulings in [`live-pack-program-upgrade.md`](live-pack-program-upgrade.md): [`LPU-D1`](live-pack-program-upgrade.md#LPU-D1) (unprompted-relaunch trust equivalence) favors live-swapping pre-existing read-only `files` mounts because an unprompted relaunch would pull them in without widening host trust, whereas [`LPU-D2`](live-pack-program-upgrade.md#LPU-D2) restricts live staging to `[[program]]` binaries only. Live-swapping `files` relaxes `LPU-D2` for pre-existing read-only `files` mounts (adding a `:ro` `/run/yolo/live-files` anchor and a brief millisecond mismatch window between the per-pack `files` symlink flip and the subsequent binary renames); refusing preserves `LPU-D2` but keeps relaunches for `files`-coupled packs.

   - **A — Live-swap existing companion read-only `files` trees via a `:ro` live-files anchor.** `yolo pack upgrade tillr` flips `<pack>/current` atomically and then renames each upgraded binary into `~/.yolo/bin/live`, updating both surfaces without relaunch (with a short millisecond mismatch window between the two steps) while `pack-trees/.live` stays immutable and new `files` mountpoints or other non-binary surfaces still require relaunch.
   - **B — Keep `LPU-D2` binary-only and fail closed on `files` drift.** `yolo pack upgrade` compares booted vs. upgraded `files` digests and refuses the binary swap with `yolo stop && yolo` (overridable with `--force`) whenever companion `files` changed.

   <!-- vantage: question id=OQ-LPU1 leaning="A (Live-swap existing companion read-only files trees via a :ro live-files anchor) — resolves the LPU-D1 vs. LPU-D2 tension for tillr while keeping pack-trees/.live immutable and refusing new mountpoints or trust widening." -->

   _Leaning:_ A (Live-swap existing companion read-only `files` trees via a `:ro` live-files anchor) — resolves the `LPU-D1` vs. `LPU-D2` tension for `tillr` while keeping `pack-trees/.live` immutable and refusing new mountpoints or trust widening.

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 **OQ-LPU2: Should host-side `yolo pack upgrade` add an explicit `--all` flag to fan out across all running consumer jails?**

   An operator has three workspaces with running jails that all selected `mschulkind-oss/tillr`, and runs `yolo pack upgrade` on the host after pushing a fix. Today host-side `yolo pack upgrade` updates only the single running jail for the current working directory, forcing the operator to `cd` into every consumer workspace and repeat the command. Fanning out by default would surprise single-workspace callers, whereas an explicit `--all` flag adds host-side jail enumeration, per-jail serialization, and per-setup reporting as a new CLI surface.

   - **A — Add explicit `--all` on the host (single-workspace default, refused in-jail).** `yolo pack upgrade --all <pack>` builds once into `capture.Store` and atomically swaps every eligible running consumer jail selecting `<pack>`, reporting unsupported setups like Apple Container honestly.
   - **B — Keep host-side `yolo pack upgrade` strictly single-workspace (`cwd` only).** Operators run the command per workspace or inside each jail; no cross-jail fan-out code is added.

   <!-- vantage: question id=OQ-LPU2 leaning="A (Add explicit --all on the host, single-workspace default, refused in-jail) — builds once into capture.Store and updates every eligible running consumer jail without changing bare-command blast radius or cross-jail isolation." -->

   _Leaning:_ A (Add explicit `--all` on the host, single-workspace default, refused in-jail) — builds once into `capture.Store` and updates every eligible running consumer jail without changing bare-command blast radius or cross-jail isolation.

   **Answer:**
   > _(empty — fill in when decided)_

---

## 7. Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="LPUC-D1"></a>`LPUC-D1` | *Designer decision (reversible by the owner).* Pass `packsrc.ForkLockPath(paths.UserConfigPath())` (`forks.lock.json`) rather than `packsrc.LockPath(...)` (`packs.lock.json`) to `packload.RepinForks` in `internal/cli/packupgrade.go`, matching every other fork-pin caller. | 2026-12-24 | [§2](#2-the-three-residual-gaps-blocking-live-tillr-upgrades), [§3.2](#32-effectful-shell-and-one-writer-rules) | No |
| <a id="LPUC-D2"></a>`LPUC-D2` | *Designer decision (reversible by the owner).* Do not re-implement the landed binary-swap architecture (`LPU-D1`–`LPU-D6`); keep `pack-trees/<gen>` and `pack-trees/.live` strictly immutable and never allow an in-jail doorway call to enumerate or mutate sibling jails. | 2026-12-24 | [§1](#1-what-is-already-landed--and-deliberately-not-re-implemented), [§4](#4-failure-paths-concurrency-bounds-and-forbidden-behavior) | Yes (base landed) |
| <a id="LPUC-D3"></a>`LPUC-D3` | *Designer decision (reversible by the owner).* For multi-file `produces` captures whose outputs are bin-dir executables and/or `PackTreeProgramDir`, first read `capture.ReadManifest(entry.Root)` and refuse before touching `liveDir` with `yolo stop && yolo` if `manifest.RefScan != capture.RefScanFull`. Otherwise use `manifest.AbsoluteRefs` only as the index of entries to inspect against the moved outputs' absolute paths (`<manifest.Home>/.local/lib/yolo-programs/<bin>` and each declared bin path): compare recorded full targets (`ref.Value`) for `RefSymlinkTarget`, and read each `RefFileContent` file in `entry.Tree` to refuse only if its bytes contain a moved output's absolute path (preventing stale build-path interpreter, `RUNPATH`, or config self-references while still upgrading trees whose docs or tests harmlessly mention `manifest.Home`). When the gate passes, materialize the declared subtree into `liveDir/.trees/<bin>/<entry.Key>-<nonce>/` and atomically `os.Rename` relative symlinks `liveDir/<name>` pointing into it (pruning older `.trees/<bin>/` generations beyond `keep = 2`); refuse any non-bin `produces` path outside `PackTreeProgramDir` before touching `liveDir` with `yolo stop && yolo`. | 2026-12-24 | [§2](#2-the-three-residual-gaps-blocking-live-tillr-upgrades), [§3.1](#31-pure-planning-internalcli-upgrade-planner) | No |

---

## 8. Next work

### Move source-fork upgrade pins to the fork lockfile

When an operator live-upgrades a pack that delivers a source-built fork, the upgrade runner repins the fork commit so the sealed build targets the newest revision. Right now the upgrade runner hands the pack lockfile path to the fork repinner instead of the fork lockfile path used by launches and status commands. As a result, live upgrades write fork pins into the wrong file and leave the real fork lockfile stale for the next launch. Switching the upgrade runner to the fork lockfile path and pinning a call-site test keeps live upgrades and fresh launches reading and writing the same lockfile.

**Outcomes:**
- Write source-fork repin results from live pack upgrades into the fork lockfile instead of the pack lockfile.
- Verify through a production call-site test that live-upgrading a source fork updates the fork lockfile and leaves the pack lockfile untouched.

**Agent Details:**
- **Ref:** [`live-pack-upgrade-coherence.md` §2](live-pack-upgrade-coherence.md#2-the-three-residual-gaps-blocking-live-tillr-upgrades) (`LPUC-D1`).
- **Where:** `internal/cli/packupgrade.go` (`upgradeOnePack` `RepinForks` call), `internal/cli/packupgrade_test.go`.
- **Verify:** `go run -mod=vendor ./tools/devgate packages run --leak-gate go test -mod=vendor -short -timeout 120s -run 'TestPackUpgrade' -- ./internal/cli`

<!-- tillr: item id="item-build-pack-upgrade-fork-lockfile" seat="build" paths="internal/cli/packupgrade.go,internal/cli/packupgrade_test.go" from="item-idea-0680abb4b3" prose="2" -->

- **c1:** `upgradeOnePack` in `internal/cli/packupgrade.go` passes `packsrc.ForkLockPath(paths.UserConfigPath())` to `packload.RepinForks` instead of `packsrc.LockPath(paths.UserConfigPath())`.
- **c2:** A regression test in `internal/cli/packupgrade_test.go` exercises `upgradeOnePack` on a `via: "source"` fork and asserts that `forks.lock.json` records the repinned commit while `packs.lock.json` is not written with fork entries.
- **c3:** `go run -mod=vendor ./tools/devgate packages run --leak-gate go test -mod=vendor -short -timeout 120s -run 'TestPackUpgrade' -- ./internal/cli` passes cleanly.

### Prevent live pack upgrades from dropping multi-file build outputs

When a pack program is built from its pack tree or from a source fork, the sealed build can produce multiple executables or a program directory containing sibling runtime assets next to the main executable. Right now the live upgrade runner copies only one regular file into the live binary directory, silently discarding extra binaries and sibling assets that the program expects beside itself. Materializing multi-file outputs into a hidden per-program generation directory inside the live binary overlay and swapping relative symlinks preserves every declared binary and sibling asset without requiring a new mount or relaunch. Because moving a multi-file build to a new location inside the same home would break embedded build-time self-references such as virtual-environment interpreter lines or generated configs, the runner must check the capture's full reference scan first, inspect the indexed symlinks and files for the moved outputs' absolute paths, and refuse before touching the live overlay when a real self-reference is present — while still upgrading trees whose documents or tests only mention the home directory harmlessly — alongside refusing unsupported home-relative data assets.

**Outcomes:**
- Materialize multi-file pack-tree and bin-directory build outputs into a hidden per-program generation directory, swap relative symlinks into the live binary overlay, and prune older generations under the per-jail upgrade lock.
- Refuse multi-file builds before mutating the live overlay when the capture lacks a full reference scan or an indexed symlink or file references a moved output's absolute path, while still upgrading trees that only mention the home directory in documents or tests.
- Refuse source-fork builds that declare arbitrary home-relative non-binary data assets outside the program directory before mutating the live overlay, naming a relaunch as the next step.

**Agent Details:**
- **Ref:** [`live-pack-upgrade-coherence.md` §3.1](live-pack-upgrade-coherence.md#31-pure-planning-internalcli-upgrade-planner) (`LPUC-D3`).
- **Where:** `internal/cli/packupgrade.go` (`atomicSwapProgramBinary`, multi-file planner/materializer, manifest self-reference gate), `internal/cli/packupgrade_test.go`.
- **Verify:** `go run -mod=vendor ./tools/devgate packages run --leak-gate go test -mod=vendor -short -timeout 120s -run 'TestPackUpgrade' -- ./internal/cli`

<!-- tillr: item id="item-build-pack-upgrade-multifile-produces" seat="build" paths="internal/cli/packupgrade.go,internal/cli/packupgrade_test.go" from="item-idea-0680abb4b3" prose="2" -->

- **c1:** Single-binary captures continue swapping directly into `liveDir/<bin>` via same-filesystem temp file + `os.Rename`.
- **c2:** Multi-file `produces` captures whose outputs are bin-dir executables and/or `PackTreeProgramDir` (`.local/lib/yolo-programs/<bin>`) materialize into `liveDir/.trees/<bin>/<entry.Key>-<nonce>/` (rejecting any symlink escaping `entry.Tree`), swap relative symlinks `liveDir/<name>` atomically via `os.Rename`, and prune older `.trees/<bin>/` generations beyond `keep = 2`.
- **c3:** A `via: "source"` capture declaring a non-bin `produces` path outside `PackTreeProgramDir` fails before mutating `liveDir` and reports `yolo stop && yolo` as the next step.
- **c4:** Before mutating `liveDir`, multi-file publication reads `capture.ReadManifest(entry.Root)` and refuses with `yolo stop && yolo` if `manifest.RefScan != capture.RefScanFull`, if any `capture.RefSymlinkTarget` in `manifest.AbsoluteRefs` has a recorded target (`Value`) pointing into a moved output (`<manifest.Home>/.local/lib/yolo-programs/<bin>` or a declared bin path), or if reading any `capture.RefFileContent` file listed in `manifest.AbsoluteRefs` finds bytes containing one of those moved output absolute paths.
- **c5:** A multi-file capture with `RefScan == capture.RefScanFull` whose `manifest.AbsoluteRefs` lists `capture.RefFileContent` entries for files that mention `<manifest.Home>` (such as `/home/agent` in a Markdown document or Go test file) without containing any moved output's absolute path still upgrades live without refusal.
- **c6:** Regression tests in `internal/cli/packupgrade_test.go` cover single-binary swap, multi-file pack-tree program with sibling assets + generation pruning, multi-bin fork outputs, unsupported non-bin asset refusal, refusal when `RefScan != capture.RefScanFull`, refusal when a `RefFileContent` file (e.g. an interpreter shebang line) or `RefSymlinkTarget` references a moved output's absolute path, and successful live upgrade when a document or test file mentions `/home/agent` without referencing a moved output; `go run -mod=vendor ./tools/devgate packages run --leak-gate go test -mod=vendor -short -timeout 120s -run 'TestPackUpgrade' -- ./internal/cli` passes cleanly.

### Route live pack upgrade rulings into build items

Live binary upgrades already work for standalone pack binaries, and the lockfile and multi-file output fixes above are unblocked. However, upgrading packs like `tillr` whose binaries check companion read-only files can still strand a running jail half-upgraded, and host-side upgrades currently reach only one workspace at a time. Because relaxing the binary-only live surface rule and adding cross-jail host fan-out are product and trust-boundary calls that only the owner can make, those slices wait on the two open questions above. Once the owner rules, a follow-up design pass must compact the rulings, reconcile the landed base design's stage, and cut the settled coherence and multi-jail work into concrete build items.

**Outcomes:**
- Compact the owner's rulings on companion read-only files and host multi-jail fan-out into the normative design and Decision Ledger.
- Reconcile the already-landed live pack program upgrade design and plan from decided to built so the planning index reflects the tree.
- Author a companion implementation plan with ordered build items covering companion-files coherence and any opted-in host fan-out.

**Agent Details:**
- **Ref:** [`live-pack-upgrade-coherence.md`](live-pack-upgrade-coherence.md) ([OQ-LPU1](#OQ-LPU1), [OQ-LPU2](#OQ-LPU2), [`LPUC-D1`](#LPUC-D1)–[`LPUC-D3`](#LPUC-D3)), [`live-pack-program-upgrade.md`](live-pack-program-upgrade.md), [`live-pack-program-upgrade-plan.md`](live-pack-program-upgrade-plan.md), and [`item-idea-0680abb4b3.txt`](../intake/item-idea-0680abb4b3.txt).
- **Where:** `docs/design/live-pack-upgrade-coherence.md`, `docs/design/live-pack-upgrade-coherence-plan.md`, `docs/design/live-pack-program-upgrade.md`, `docs/design/live-pack-program-upgrade-plan.md`, `docs/plans/roadmap.md`.
- **Verify:** `uvx vantage-check check --strict docs/design/live-pack-upgrade-coherence.md docs/design/live-pack-upgrade-coherence-plan.md docs/plans/roadmap.md && uvx vantage-check index`

<!-- tillr: item id="item-design-live-pack-upgrade-coherence" seat="design" paths="docs/design/live-pack-upgrade-coherence.md,docs/design/live-pack-upgrade-coherence-plan.md,docs/design/live-pack-program-upgrade.md,docs/design/live-pack-program-upgrade-plan.md,docs/plans/roadmap.md" from="item-idea-0680abb4b3" prose="2" -->

- **c1:** Both open questions ([OQ-LPU1](#OQ-LPU1) and [OQ-LPU2](#OQ-LPU2)) are compacted into the normative body and Decision Ledger of `docs/design/live-pack-upgrade-coherence.md`, and its frontmatter is updated to `status: accepted` and `stage: DECIDED`.
- **c2:** `docs/design/live-pack-program-upgrade.md` and `docs/design/live-pack-program-upgrade-plan.md` are reconciled against the landed `t1`–`t4` commits (`stage: BUILT` with measurement clause or graduated reference doc).
- **c3:** A companion implementation plan (`docs/design/live-pack-upgrade-coherence-plan.md`) is authored with ordered build items covering the settled companion-files coherence mechanism and host `--all` fan-out if ruled in.
- **c4:** `uvx vantage-check check --strict` passes on the design, companion plan, and `docs/plans/roadmap.md` with zero unanswered questions remaining.
