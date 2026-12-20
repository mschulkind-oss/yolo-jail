---
title: "Implementation plan: macOS Seatbelt Podman Workloads (`yolo-workloads` machine)"
date: 2026-12-19
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Task pmw4 (pmw1–pmw3 landed on trunk); follow with design-seat ledger closeout"
depends-on:
  - seatbelt-podman-workloads.md
tags: [plan, macos, seatbelt, podman, loopholes, security]
summary: "Four-task tree-grounded build hand-off for the opt-in podman-workloads loophole pack, zero-host-mount yolo-workloads VM lifecycle and TCB verifier, Seatbelt exact-socket allowlist and launch disclosure, and yolo check / yolo stores visibility."
vantage:
  status-chip: true
---

# Implementation plan: macOS Seatbelt Podman Workloads (`yolo-workloads` machine)

**Written against:** `39b982782fa48846b89d5530063486e08f0438f7`, 2026-12-19. Planning only; no runtime code changed by this document. **Design:** [seatbelt-podman-workloads.md](seatbelt-podman-workloads.md) (`PMW-D1`–`PMW-D5`, all owner rulings settled; originated from `YOLO-JAIL-123-seatbelt-podman-machine-loophole`).

The design is authoritative for behavior. The tree is authoritative for current call sites, census tables, and test names; recheck both before landing. Do not reopen `PMW-D1` through `PMW-D5`, weaken the fail-closed zero-mount check, or loosen any closing Seatbelt deny rule. Engineering defaults in this plan (such as `--cpus 4 --memory 4096 --disk-size 60`, lock filename, positive absence check via `podman machine list --format json`, and internal file/helper layout) are designer choices reversible by the owner, not owner rulings.

## Preconditions: stop before committing

For every task below, stop and report rather than inventing a replacement if any of these holds:

1. A named production seam or call site is gone, or its owner no longer matches this plan.
2. A required red test is already green for a reason other than the planned change, or fails for an unrelated reason.
3. A named file is dirty with someone else's work, or the fix needs a path outside that task's fence.
4. The implementation would reopen `PMW-D1`–`PMW-D5` or weaken a TCB invariant (`TestDenyDefaultProfileClosingBlockFollowsEveryAllow`, `TestPostureLockSeatbeltDenies`, fail-closed zero-mount verification).
5. A gate fails outside scope on the unchanged base; preserve the failing command and base SHA as a trunk finding instead of fixing it here.

## Map

| Path | Task | Change |
| :--- | :--- | :--- |
| `packs/podman-workloads/pack.toml`, `packs/podman-workloads/loopholes/podman-workloads/loophole.toml` (**new**) | pmw1 | Ship the opt-in `podman-workloads` pack and `transport = "none"`, `lifecycle = "external"`, `platforms = ["darwin"]`, `[[grants]] kind = "use"` loophole manifest ([`OQ-A10`](../reference/loophole-system.md#oq-a10)). |
| `packs/embed.go`, `internal/loopholedecl/shipped_test.go`, `internal/loopholedecl/shippedtoml_test.go`, `internal/loopholedecl/loopholedecl_test.go`, `internal/loopholes/shipped_test.go`, `internal/loopholes/platforms_test.go`, `internal/config/workspacepacks_test.go`, `internal/cli/run/packloopholeexclusive_test.go` | pmw1 | Embed `all:podman-workloads` and register the new shipped loophole in every exact-set shipped-loophole, platform, and workspace-pack census test. |
| `internal/paths/paths.go`, `internal/paths/paths_test.go` | pmw2 | Add `paths.LocksDir()` (`filepath.Join(GlobalStorage(), "locks")`) so global host locks share one path helper. |
| `internal/macosuser/podmanworkloads.go`, `internal/macosuser/podmanworkloads_test.go` (**new**) | pmw2 | Implement the TCB zero-mount `podman machine inspect` + machine-config verifier, structured positive-absence check (`podman machine list --format json`), lock-serialized (`podman-workloads.lock`) auto-create/start lifecycle, symlink-resolved socket check, host `podman` lookup, and read-only status/disk-usage probe (`PMW-D1`, `PMW-D5`). |
| `internal/macosuser/seatbeltdeny.go`, `internal/macosuser/seatbeltdeny_test.go`, `internal/macosuser/runplan.go`, `internal/macosuser/orchestrator.go`, `internal/cli/macosuserprofile.go` | pmw3 | Emit the exact verified `(allow network-outbound (remote unix-socket (path-literal "<resolved-socket>")))` rule in `DenyDefaultProfile` and plumb verified socket + `CONTAINER_HOST` + resolved host `podman` `PATH` through `HostContext` / `PlanSession` / `BuildRunPlanWithStages` (`PMW-D2`). |
| `internal/cli/run/run.go`, `internal/cli/commands.go`, `internal/cli/run/loopholesruntime.go`, `internal/cli/run/loopholeinert.go`, `internal/cli/run/packloopholes.go`, `internal/cli/run/macosuserloopholes_test.go` | pmw3 | Wire `EnsurePodmanWorkloads` into the `seatbelt-self` launch path (refusing launch before `MacosUserRun` on verification failure and emitting non-suppressible `PMW-D3`/`PMW-D4` disclosures on success); refuse clearly naming `seatbelt-self` on `seatbelt-yolo-account`; disclose cleanly without invoking `podman machine` on Linux `podman-self`, `apple-container-self`, and `yolo host`. |
| `internal/cli/check/sections_macos_platform.go`, `internal/cli/check/sections_macos_platform_test.go`, `internal/cli/check/checkcmd.go`, `internal/cli/check/testmain_test.go`, `internal/cli/requestskipped_test.go` | pmw4 | Surface `yolo-workloads` status (`missing` / `stopped` / `running`, or inspect error), zero-mount proof status (failing loudly with `podman machine rm -f yolo-workloads` on any host mount), socket path, and memory/CPU/disk resources in `yolo check` (`PMW-D5`), keeping `Check()` wiring in `internal/cli/check/check.go` green, test probes hermetic, and `TestBrokerAdviceCheckOnForcedMacOSUsesOwnedMachineInfoQuery` passing. |
| `internal/cli/stores/inventory.go`, `internal/cli/stores/stores.go`, `internal/cli/stores/macosuserrows_test.go`, `userguide/reference/settings-per-setup.md` | pmw4 | Surface `yolo-workloads` VM disk usage in `yolo stores` as a non-yolo-auto-reclaimed external/human row (`podman machine rm yolo-workloads`) and add the `podman-workloads` row to `userguide/reference/settings-per-setup.md`. (Design-ledger closeout for `PMW-D5` belongs to the design seat after `pmw4` lands, not `pmw4`.) |

## Reuse

- **Opt-in unmediated loophole template:** Mirror `packs/audio/loopholes/audio/loophole.toml` (`transport = "none"`, `lifecycle = "external"`, `[[grants]] kind = "use"`, not `requestable_by_default`, `client_bin = ""`, no `binaries`, no `selected_by_default`). Reuse existing `yolo allow` (`internal/cli/allow.go`), `yolo request` (`internal/cli/request.go`), approval-gate persistence (`internal/config/loopholegrantgate.go`), and `loopholes.Set.WithGrants` — invent no second grant or config switch.
- **Podman Machine inspect & config-file plumbing:** Reuse `runtime.ParseMachineInspectConfigFile` (`internal/runtime/machineshares.go:172`) to locate the Podman 5/6 `<ConfigDir.Path>/<Name>.json` or Podman 4 `ConfigPath.Path` machine config file alongside `podman machine inspect yolo-workloads` JSON parsing. Do **not** call `runtime.ParseMachineConfigShares` directly for the zero-mount proof (see Trap 1) and do **not** call `runtime.ParseMachineList` for positive absence (it rejects empty `[]`).
- **Host file locking:** Reuse `internal/pidlock.Acquire` (`internal/pidlock/pidlock.go:61`) against `filepath.Join(paths.LocksDir(), "podman-workloads.lock")` instead of writing a new flock wrapper. Never unlink the lock file while waiters hold descriptors.
- **Socket & host-client resolution pattern:** Follow `internal/macosuser/hostnix.go` (`resolveHostNix` at `:68`, `isUnixSocket` at `:106`, with injected `lookPath`/`evalSymlinks`/`isSocket` seams so every branch runs unit tests on Linux as well as darwin).
- **Seatbelt rule pattern:** Follow `nixDaemonBlocks()` (`internal/macosuser/seatbeltdeny.go:951`) for emitting an exact `(allow network-outbound (remote unix-socket (path-literal ...)))` rule and minimal ancestor `file-read-metadata` literals after `(deny default)` and before `closingDenies`.
- **Non-suppressible disclosures:** Emit launch disclosures through the existing `Run` (`internal/cli/run/run.go`), `(*Options).startLoopholesDisclosed` (`internal/cli/run/packloopholes.go:1034`), and `RunMacosUser` (`internal/macosuser/orchestrator.go:1024-1053`) streams, never behind `YOLO_NO_BANNER` or a quiet flag ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)).
- **`yolo stores` external-row contract:** Use `VerdictNotOurs` / `VerdictHuman` with no yolo reclaimer (`internal/cli/stores/inventory.go:59-63,253`), matching the host-cache alias convention so `yolo prune` never offers to delete the VM.

## Traps

1. **Podman 4 vs. Podman 5/6 `Mounts` location (fail-closed TCB gate).** In real Podman 5/6 macOS machines (`internal/runtime/machineshares_test.go`), `podman machine inspect <name>` reports `ConfigDir.Path` pointing to `<ConfigDir.Path>/<Name>.json` where the `Mounts` array lives, and may omit `Mounts` from the top-level inspect stdout; meanwhile `runtime.ParseMachineConfigShares` (`internal/runtime/machineshares.go:197`) treats an empty `Mounts` slice as `ok = false` ("unknown") because it was written for default machines. The `podman-workloads` verifier must therefore inspect **both**:
   - parse `podman machine inspect yolo-workloads` JSON strictly (1-element array matching `Name == "yolo-workloads"`; fail closed on malformed JSON or wrong shape);
   - refuse immediately if top-level inspect JSON carries any non-empty `Mounts` entry;
   - whenever `ConfigDir.Path` or `ConfigPath.Path` is present, read that machine config JSON file and fail closed if unreadable/malformed or if its `Mounts` slice is non-empty;
   - fail closed if **neither** an explicit empty top-level `Mounts` array **nor** a readable machine config JSON file with empty `Mounts` proves zero host mounts.
   Always run this zero-mount proof **before** `podman machine start` (never pass `--now` to `podman machine init`) so a misconfigured VM is never even booted.
2. **Distinguishing a genuinely absent VM from a failed inspect or malformed JSON (positive absence check).** A non-zero exit from `podman machine inspect yolo-workloads` can mean the VM does not exist, OR it can mean a corrupted machine state, permission error, broken Podman installation, or runtime failure. Never infer absence from an arbitrary inspect failure, never scrape human stderr text, and never conflate a failed inspect command with malformed inspect JSON:
   - **Exit 0 with malformed JSON or wrong shape** (invalid JSON, empty `[]`, >1 elements, `Name != "yolo-workloads"`): hard-refuse immediately (fail closed) and invoke **neither `list`, `init`, nor `start`**.
   - **Non-zero exit from `inspect`:** run the structured **positive absence check** `podman machine list --format json` (under the same `podman-workloads.lock`) and parse stdout strictly as a JSON array (`[]` or objects each with a non-empty `Name` string):
     - **Positively absent** only when `podman machine list --format json` exits 0 with a valid JSON array containing no entry whose `Name` (or `strings.TrimSuffix(Name, "*")`) equals `"yolo-workloads"`. Only then may `EnsurePodmanWorkloads` proceed to `podman machine init --volume "" ... yolo-workloads`, followed by `podman machine inspect yolo-workloads` (zero-mount proof) and `podman machine start yolo-workloads`.
     - **Unexpected inspect failure** when `podman machine list --format json` exits non-zero, returns malformed/unrecognized JSON, OR still lists `"yolo-workloads"` (meaning the VM exists yet `inspect` failed): hard-refuse fail-closed reporting the inspect error and invoking **neither `init` nor `start`**.
   - Apply the same positive absence check in the read-only `yolo check` status probe so an unexpected inspect failure is reported as an error rather than misclassified as `missing`.
3. **Seatbelt SBPL ordering (`TestDenyDefaultProfileClosingBlockFollowsEveryAllow`) and `container-socket-connect-deny`.** `DenyDefaultProfile` (`internal/macosuser/seatbeltdeny.go:262,400-402`) emits `networkBlocks(...)`, `nixDaemonBlocks()`, then `closingDenies(hostHome)`. `TestDenyDefaultProfileClosingBlockFollowsEveryAllow` (`internal/macosuser/seatbeltdeny_test.go:169`) asserts **zero `(allow` forms appear after `#seatbelt-test-id:host-secrets-deny#`**, `TestDenyDefaultProfileEndsWithTheAppleEventDeny` (`internal/macosuser/seatbeltdeny_test.go:129`) asserts `(deny appleevent-send)` is the final form, `TestEverySeatbeltDenyCarriesATestID` (`internal/macosuser/seatbeltdenies_test.go:36`) pins test IDs, and `TestPostureLockSeatbeltDenies` (`internal/cli/run/posturelock_test.go:330,723-726`) pins the exact set of deny IDs.
   - Emit `#seatbelt-test-id:podman-workloads-socket-allow#` immediately after `nixDaemonBlocks()` (after `(deny default)` and before `closingDenies`) — never after `host-secrets-deny` and never adding/removing deny IDs in `closingDenies`.
   - On Podman 5 (`applehv`), `ConnectionInfo.PodmanSocket.Path` lives under `/private/var/folders/.../T/podman/yolo-workloads-api.sock`, which `container-socket-connect-deny` (`internal/macosuser/seatbeltdeny.go:1062`) does not match. If a Podman installation places the socket under `<hostHome>/.local/share/containers/podman/machine/...`, SBPL's last-match-wins would let `container-socket-connect-deny`'s `^<hostHome>/\.local/share/containers/podman/machine/.*\.sock$` regex override an earlier allow unless that single regex clause excludes ONLY the exact verified socket via `(require-all (remote unix-socket (path-regex ...)) (require-not (remote unix-socket (path-literal "<resolved-socket>"))))` — still a pure `(deny ...)` inside `closingDenies`, keeping every other machine socket denied and keeping zero `(allow` forms in `closingDenies`.
   - Defensively reject non-absolute paths, `/var/run/docker.sock`, `/private/var/run/docker.sock`, `/var/run/podman/podman.sock`, `/private/var/run/podman/podman.sock`, and anything under `<hostHome>/.ssh` inside the renderer itself.
   - Host `~/.config/containers` and `~/.local/share/containers` are already denied by `(deny default)` (no allow covers `HostHome`); do not add any allow covering them.
4. **`paths.LocksDir()` does not exist yet.** `internal/cli/run/flock.go:380,397` currently joins `paths.GlobalStorage(), "locks"` directly. Add `paths.LocksDir()` in `internal/paths/` (returning `filepath.Join(GlobalStorage(), "locks")`) in `pmw2` so `podman-workloads.lock` uses it cleanly without breaking existing launch locks.
5. **Shipped pack & loophole censuses.** Adding `packs/podman-workloads/` touches multiple exact-set tests:
   - `packs/embed.go` (`internal/packload/embeddrift_test.go`, `TestEmbedMatchesTree`),
   - `internal/loopholedecl/shipped_test.go` (`shippedManifestHome`, strict/tolerant list, plus a dedicated field-pin test for `podman-workloads`),
   - `internal/loopholedecl/shippedtoml_test.go` (`postConversion` list),
   - `internal/loopholedecl/loopholedecl_test.go` (`TestShippedLoopholesDeclareExpectedClientBin`, `client_bin = ""`),
   - `internal/loopholedecl/officialbinaries_test.go` (`TestNoOfficialPackDeclaresABinary`),
   - `internal/loopholes/shipped_test.go` (`shippedLoopholes`),
   - `internal/loopholes/platforms_test.go` (`TestShippedLoopholePlatformDeclarations`, adding `"podman-workloads": {"darwin"}`),
   - `internal/config/workspacepacks_test.go` (`TestWorkspacePacksShippedPartitionMatchesDesign`, adding `"podman-workloads"` to `unadmittableExpected` since packs declaring `[[loophole]]` are workspace-unadmittable),
   - `internal/cli/run/packloopholeexclusive_test.go` (`TestEveryShippedLoopholePackSurvivesThePreflight`),
   - `packs/releasedecode_test.go`.
   Do **not** add `podman-workloads` to `selected_by_default`, `ungatedShippedLoopholes`, `offswitch`, or `packs/lane3_bundledtoml_equivalence_test.go`, and declare no `binaries`.
6. **Host `podman` client PATH without widening `$HOME`.** Resolve `podman` via `exec.LookPath("podman")` + `filepath.EvalSymlinks`. On stock Homebrew macOS (`/opt/homebrew/bin/podman`, `/usr/local/bin/podman`), `WithProductionRulings()` (`internal/macosuser/seatbeltdeny.go:186-190`) already grants read/exec access; on Nix (`/nix/store/...`), the system Nix store read root already grants read/exec access. Expose only the resolved `podman` binary's directory (or a staged read-only symlink/copy in the session staging dir if the host binary lies in a directory containing unrelated host tools or outside readable roots) on `SandboxPath` — never open `HostHome` or `~/.config/containers`.
7. **TCB `CODEOWNERS` and `TCB-Audit:` trailers.** `.github/CODEOWNERS` owns `/internal/loopholes/`, `/internal/macosuser/`, and `/internal/cli/run/loopholesruntime.go`. Every commit touching any of them (`pmw1`, `pmw2`, and `pmw3`) must carry a `TCB-Audit:` trailer naming the invariant and the tests run (`scripts/check-tcb-audit.py`).
8. **Section wiring AST guard.** `internal/cli/check/sectionwiring_test.go:25` (`TestEverySectionIsWired`) fails any `section*` helper in `internal/cli/check` that is not wired into `Check()`.
9. **Testing discipline.** Wrap every `go test` with `umask 022 && python3 scripts/tmp-leak-gate.py`; mint temp directories with `filepath.EvalSymlinks(t.TempDir())` for darwin symlink parity; inject command runners/probes so every unit test runs deterministically on Linux CI with zero sleeps and zero real `podman machine` invocations.
10. **Forced-macOS broker-advice query adapter (`internal/cli/requestskipped_test.go`).** `TestBrokerAdviceCheckOnForcedMacOSUsesOwnedMachineInfoQuery` drives `checkcmd.Check(checkcmd.NewDefaultOptions())` with `IsMacOS = true` (outside `internal/cli/check`'s `TestMain`) against a fake `podman` on `PATH` that strictly asserts `"version\ninfo\nmachine-info\n"` and exits 97 on any unowned `podman` subcommand. Account for the new `yolo-workloads` probe in `internal/cli/requestskipped_test.go` (either injecting `options.PodmanWorkloads` or owning the `machine inspect` / `machine list` queries in its fixture adapter) and include `./internal/cli` in `pmw4` verification.

## Tasks

### Task pmw1: Ship the opt-in `packs/podman-workloads` pack and loophole manifest

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `packs/podman-workloads/pack.toml`, `packs/podman-workloads/loopholes/podman-workloads/loophole.toml`, `packs/embed.go`, `internal/loopholedecl/shipped_test.go`, `internal/loopholedecl/shippedtoml_test.go`, `internal/loopholedecl/loopholedecl_test.go`, `internal/loopholes/shipped_test.go`, `internal/loopholes/platforms_test.go`, `internal/config/workspacepacks_test.go`, `internal/cli/run/packloopholeexclusive_test.go`
- **Criteria:**
  - **c1:** `packs/podman-workloads/pack.toml` declares `name = "podman-workloads"` (opt-in; `selected_by_default` omitted/false) with `[[loophole]] from = "loopholes/podman-workloads"`, and `packs/embed.go` embeds `all:podman-workloads`.
  - **c2:** `packs/podman-workloads/loopholes/podman-workloads/loophole.toml` declares `name = "podman-workloads"`, `version = 1`, `platforms = ["darwin"]`, `transport = "none"`, `lifecycle = "external"`, `access`, no `binaries`, no `client_bin`, and `[[grants]]` with `kind = "use"` (not `requestable_by_default`) so access is strictly gated behind `yolo allow` / `yolo request` ([`OQ-A10`](../reference/loophole-system.md#oq-a10)).
  - **c3:** All shipped pack/loophole census tests (`TestEmbedMatchesTree`, `TestShippedManifestHomeIsTotal`, `TestShippedLoopholesDeclareExpectedClientBin`, `TestEveryShippedLoopholeIsTOMLAndDecodesToWhatItAlwaysDid`, `TestNoOfficialPackDeclaresABinary`, `TestShippedLoopholePlatformDeclarations`, `TestWorkspacePacksShippedPartitionMatchesDesign`, `TestEveryShippedLoopholePackSurvivesThePreflight`, and `packs/releasedecode_test.go`) pass without weakening any census, and `internal/loopholedecl/shipped_test.go` pins `podman-workloads`'s ruling-bearing fields.
- **Settled, do not re-open:** [`OQ-A10`](../reference/loophole-system.md#oq-a10) (every shipped loophole belongs to a pack; nothing active by default), [`OQ-BP8`](../reference/pack-binaries.md#OQ-BP8) (no official pack `binaries`).
- **Tests first:** add the `podman-workloads` census rows and run `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./packs ./internal/packload ./internal/loopholedecl ./internal/loopholes ./internal/config ./internal/cli/run -run 'Shipped|Embed|Preflight|WorkspacePacks|OfficialPack|ReleaseDecode'` to confirm red before adding the pack files.
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./packs ./internal/packload ./internal/loopholedecl ./internal/loopholes ./internal/config ./internal/cli/run -run 'Shipped|Embed|Preflight|WorkspacePacks|OfficialPack|ReleaseDecode'`.
- **Fence:** no Seatbelt profile edits, no VM lifecycle code, no `yolo check` / `yolo stores` edits.
- **Commit:** `feat(packs): add opt-in podman-workloads loophole pack`, with a `TCB-Audit:` trailer naming the opt-in darwin-only `use`-grant loophole manifest and `TestShippedLoopholePlatformDeclarations` / `TestShippedManifestHomeIsTotal` (`/internal/loopholes/` is in `.github/CODEOWNERS`).

### Task pmw2: Implement `paths.LocksDir()` and the zero-mount `yolo-workloads` VM lifecycle & TCB gate

- **After:** pmw1
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/paths/paths.go`, `internal/paths/paths_test.go`, `internal/macosuser/podmanworkloads.go`, `internal/macosuser/podmanworkloads_test.go`
- **Criteria:**
  - **c1:** `paths.LocksDir()` returns `filepath.Join(GlobalStorage(), "locks")`, covered by `internal/paths/paths_test.go`.
  - **c2:** `internal/macosuser/podmanworkloads.go` implements the fail-closed zero-mount verifier over `podman machine inspect yolo-workloads` JSON and any referenced machine config file (`ConfigDir.Path`/`ConfigPath.Path`): zero host mounts admitted with resolved socket path; any host/virtiofs mount (e.g. `/Users/...`) hard-refused naming the offending mount and exact recovery command `podman machine rm -f yolo-workloads`; exit-0 malformed/wrong-shape inspect JSON, unreadable/malformed machine config JSON, or missing positive zero-mount proof hard-refused fail-closed without invoking `list`, `init`, or `start` (`PMW-D1`).
  - **c3:** First-launch lifecycle (`EnsurePodmanWorkloads`) serializes under `internal/pidlock.Acquire` on `filepath.Join(paths.LocksDir(), "podman-workloads.lock")`: locates host `podman` (refusing with `brew install podman` if absent), runs `podman machine inspect yolo-workloads`, and distinguishes a missing VM from an unexpected inspect failure using a structured **positive absence check** (Trap 2):
    - On exit-0 valid inspect JSON: verifies zero host mounts BEFORE starting, skips `init` (and skips `start` when already running), auto-starts via `podman machine start yolo-workloads` when stopped, resolves `ConnectionInfo.PodmanSocket.Path` via `filepath.EvalSymlinks`, and verifies the socket exists as a unix socket.
    - On exit-0 malformed JSON or wrong shape: hard-refuses immediately (distinct from a failed inspect command) and invokes neither `list`, `init`, nor `start`.
    - On non-zero inspect exit: runs `podman machine list --format json` and parses stdout strictly as a JSON array; **only** when `list` exits 0 with a valid JSON array containing no `"yolo-workloads"` entry (positively absent) does it auto-create via `podman machine init --volume "" --cpus 4 --memory 4096 --disk-size 60` (designer defaults meeting the `>= 4096` MiB floor, plus `--rosetta` on `darwin/arm64` when supported by the host `podman` binary, never `--now`), then runs `inspect` + zero-mount verification BEFORE `podman machine start yolo-workloads`. If `list` fails, returns malformed/unrecognized JSON, or still lists `"yolo-workloads"`, hard-refuses fail-closed and invokes **neither `init` nor `start`** (`PMW-D5`).
  - **c4:** Exposes read-only status/inspect/disk-usage helpers for `yolo check` and `yolo stores` (using the same positive absence check so `missing` is reported only when confirmed absent in `podman machine list --format json`, while unexpected `inspect` failures surface as errors; plus `stopped` / `running`, mount-proof verdict, socket path, CPU/memory/disk, and VM image disk size when readable on disk).
  - **c5:** Unit and lifecycle tests in `internal/macosuser/podmanworkloads_test.go` (`TestPodmanWorkloadsRefusesAnyHostMount` and `TestPodmanWorkloadsAutoCreatesAndStartsOnFirstLaunch`) cover:
    - zero mounts admitted (inline empty `Mounts` and `ConfigDir` empty `Mounts`), `/Users/...` host mount refused naming the mount and `podman machine rm -f yolo-workloads`, exit-0 malformed/wrong-shape inspect JSON refused without calling `list`/`init`/`start`, and unreadable/malformed config file refused;
    - positively absent VM (`inspect` non-zero + `list --format json` valid without `yolo-workloads`) → `init --volume "" ...` + `inspect` (zero-mount proof) + `start`;
    - already running clean VM → `inspect` only (skips `list`, `init`, `start`); stopped clean VM → `inspect` + `start` (skips `list`, `init`);
    - unexpected inspect failure (both when `list --format json` still includes `yolo-workloads` and when `list --format json` fails or returns malformed JSON) → hard-refuses and invokes **neither `init` nor `start`**;
    - missing `podman` binary refusal (`brew install podman`) and concurrent lock serialization under `podman-workloads.lock`.
    (Production launch-path call-site regressions belong to `pmw3`, which adds the launch call site.)
- **Settled, do not re-open:** `PMW-D1` (dedicated `yolo-workloads` machine with `--volume ""`, fail-closed zero-mount verify on every launch), `PMW-D5` (happy-path auto-create/auto-start under lock, memory floor `>= 4096` MiB, Rosetta when supported).
- **Tests first:** write `TestPodmanWorkloadsRefusesAnyHostMount`, `TestPodmanWorkloadsAutoCreatesAndStartsOnFirstLaunch` (including the distinct malformed-JSON and unexpected-inspect-failure cases), and `TestLocksDir` first; confirm red with `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/paths ./internal/macosuser -run 'PodmanWorkloads|LocksDir'`.
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -race -timeout 120s ./internal/paths ./internal/macosuser`.
- **Fence:** no Seatbelt profile changes, no `internal/cli/run` launch wiring, no `yolo check` / `yolo stores` UI wiring.
- **Commit:** `feat(macosuser): add zero-mount yolo-workloads VM lifecycle and verifier`, with a `TCB-Audit:` trailer naming the fail-closed zero-mount verification and positive-absence invariants plus `TestPodmanWorkloadsRefusesAnyHostMount` / `TestPodmanWorkloadsAutoCreatesAndStartsOnFirstLaunch` (`/internal/macosuser/` is in `.github/CODEOWNERS`).

### Task pmw3: Wire Seatbelt exact-socket allowlist, `seatbelt-self` launch call site, setup refusals, and disclosures

- **After:** pmw1, pmw2
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/macosuser/seatbeltdeny.go`, `internal/macosuser/seatbeltdeny_test.go`, `internal/macosuser/runplan.go`, `internal/macosuser/orchestrator.go`, `internal/cli/macosuserprofile.go`, `internal/cli/commands.go`, `internal/cli/run/run.go`, `internal/cli/run/loopholesruntime.go`, `internal/cli/run/loopholeinert.go`, `internal/cli/run/packloopholes.go`, `internal/cli/run/macosuserloopholes_test.go`
- **Criteria:**
  - **c1:** `ProfileParams` accepts the verified symlink-resolved `PodmanWorkloadsSocket` (and optional verified host `podman` bin read path if outside `HostSoftware` / `/nix/store`). `DenyDefaultProfile` emits `#seatbelt-test-id:podman-workloads-socket-allow#` with `(allow network-outbound (remote unix-socket (path-literal "<resolved-socket>")))` (plus minimal ancestor `file-read-metadata`) after `(deny default)` and `nixDaemonBlocks()` and BEFORE `closingDenies` ONLY when granted and verified; `/var/run/docker.sock`, `/var/run/podman/podman.sock`, other host podman machine sockets, and host `~/.config/containers` remain denied, and `TestDenyDefaultProfileClosingBlockFollowsEveryAllow`, `TestDenyDefaultProfileEndsWithTheAppleEventDeny`, `TestEverySeatbeltDenyCarriesATestID`, and `TestPostureLockSeatbeltDenies` all remain green (`PMW-D2`).
  - **c2:** When `podman-workloads` is selected and granted on macOS `seatbelt-self`, `Run()` (`internal/cli/run/run.go`) invokes the production verifier seam (defaulting to `macosuser.EnsurePodmanWorkloads`) BEFORE calling `MacosUserRun`:
    - If verification fails, `Run()` prints the refusal and returns non-zero (`1`) without calling `MacosUserRun`.
    - If verification succeeds, `Run()` prints a non-suppressible launch trust disclosure explicitly naming the shared `yolo-workloads` VM across granted jails (`PMW-D3`) and standard `host.containers.internal` loopback reachability (`PMW-D4`), sets `CONTAINER_HOST=unix://<resolved-socket>` in `launchEnv` (without altering user `CONTAINER_HOST` when inactive), and passes the verified socket + resolved host `podman` client through `HostContext` → `MacosUserRun` → `RunMacosUser` → `PlanSession` → `BuildRunPlanWithStages` → `ProfileParams` + `SandboxPath`.
  - **c3:** On `seatbelt-yolo-account`, selecting and granting `podman-workloads` refuses clearly naming `seatbelt-self` as the next step (without invoking `EnsurePodmanWorkloads` or `MacosUserRun`). On Linux `podman-self`, `apple-container-self`, and `yolo host`, `podman-workloads` discloses cleanly without attempting `podman machine`.
  - **c4:** Production call-site tests pin both the Seatbelt renderer and the `Run()` launch wiring:
    - `TestSeatbeltProfileAllowsOnlyVerifiedPodmanWorkloadsSocket` in `internal/macosuser/seatbeltdeny_test.go` pins both `DenyDefaultProfile` and `BuildRunPlanWithStages` (off vs. granted, exact socket allowed after `(deny default)` and before closing denies, default Docker/Podman sockets, other machine sockets, and `~/.config/containers` denied).
    - Launch-path regressions in `internal/cli/run/macosuserloopholes_test.go` drive `Run()` directly (never only calling `EnsurePodmanWorkloads` directly):
      1. a granted `seatbelt-self` launch test that **fails if `Run()` stops calling the verifier** (asserts the verifier seam ran, the verified socket / `CONTAINER_HOST` / host `podman` client reached `MacosUserRun`, and the non-suppressible `PMW-D3`/`PMW-D4` disclosure was printed), plus a default-wiring pin confirming production `run.Options` dispatches to `macosuser.EnsurePodmanWorkloads`;
      2. a fail-closed launch test that **fails if `Run()` continues after verification fails** (injects a verifier refusal and asserts `Run()` returns non-zero, prints the refusal, and never calls `MacosUserRun`);
      3. setup boundary `Run()` tests covering `seatbelt-yolo-account` refusal naming `seatbelt-self` and Linux `podman-self` / `apple-container-self` / `yolo host` clean disclosure without invoking `podman machine`.
- **Settled, do not re-open:** `PMW-D2` (exact-socket allowlist only), `PMW-D3` (shared VM with explicit trust disclosure), `PMW-D4` (loopback reachability disclosed, no egress proxy), [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) (non-suppressible disclosure).
- **Tests first:** write `TestSeatbeltProfileAllowsOnlyVerifiedPodmanWorkloadsSocket` (covering both `DenyDefaultProfile` and `BuildRunPlanWithStages`) and the `Run()` call-site regressions in `internal/cli/run/macosuserloopholes_test.go` (verifier invoked on granted `seatbelt-self`, launch aborted without `MacosUserRun` when verifier fails, default-wiring pin, `seatbelt-yolo-account` refusal, and Linux/`yolo host` clean disclosure). Confirm red with `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/macosuser ./internal/cli/run -run 'PodmanWorkloads|SeatbeltProfileAllowsOnlyVerified|ClosingBlock|PostureLockSeatbelt'`.
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -race -timeout 120s ./internal/macosuser ./internal/cli/run ./internal/cli`.
- **Fence:** no `yolo check` or `yolo stores` UI changes, no changes to `closingDenies` deny IDs, no changes to container image (`flake.nix`).
- **Commit:** `feat(seatbelt): allow verified podman-workloads socket and disclose shared VM`, with a `TCB-Audit:` trailer naming the exact-socket Seatbelt allowlist, preserved closing denies, fail-closed `Run()` verifier gate, and `TestSeatbeltProfileAllowsOnlyVerifiedPodmanWorkloadsSocket` + `Run()` podman-workloads call-site regressions + `TestDenyDefaultProfileClosingBlockFollowsEveryAllow` (`/internal/macosuser/` and `/internal/cli/run/loopholesruntime.go` are in `.github/CODEOWNERS`).

### Task pmw4: Surface `yolo-workloads` in `yolo check`, `yolo stores`, and setup reference docs

- **After:** pmw2, pmw3
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/cli/check/sections_macos_platform.go`, `internal/cli/check/sections_macos_platform_test.go`, `internal/cli/check/checkcmd.go`, `internal/cli/check/testmain_test.go`, `internal/cli/requestskipped_test.go`, `internal/cli/stores/inventory.go`, `internal/cli/stores/stores.go`, `internal/cli/stores/macosuserrows_test.go`, `userguide/reference/settings-per-setup.md`
- **Criteria:**
  - **c1:** `yolo check` (wired cleanly through `Check()` so `TestEverySectionIsWired` stays green) reports `yolo-workloads` status (`missing` when positively absent, `stopped`, `running`, or inspect error), zero-mount verification status (failing loudly with offending mount and `podman machine rm -f yolo-workloads` if any host mount exists), resolved socket path, and memory/CPU/disk resources (`PMW-D5`).
  - **c2:** `yolo stores` lists `yolo-workloads` VM disk usage when present on darwin, clearly labeled as non-yolo-auto-reclaimed (`VerdictNotOurs` / `VerdictHuman`) with the exact manual removal command (`podman machine rm yolo-workloads`) and zero destructive yolo-side reclaim offer (`PMW-D5`).
  - **c3:** `userguide/reference/settings-per-setup.md` (`The loopholes: host services a jail can use`) gains the `podman-workloads` row matching `internal/cli/run/podmanworkloadslaunch.go` across all four setups — `podman` / Linux (No: macOS only; inert), `podman` / macOS (No: inert — `yolo-workloads` is active only on `seatbelt-self`), `container` / macOS (No: inert), and Seatbelt / macOS (Yes on `seatbelt-self`, reaching only the verified `yolo-workloads` socket; refused on `seatbelt-yolo-account` naming `seatbelt-self`) — keeping `internal/setupcensus/` tests green and passing `uvx vantage-check userguide/reference/settings-per-setup.md`. Do **not** edit `docs/design/seatbelt-podman-workloads.md` in this build task: `docs/design/` is outside the `build` seat's write fence (`PMW-D1`–`PMW-D4` are already marked built on trunk, and flipping `PMW-D5` from `Partial` to `Yes` plus advancing `stage` to `BUILT` is a separate design-seat closeout after `pmw4` lands).
- **Settled, do not re-open:** `PMW-D5` (`yolo check` and `yolo stores` observability with actionable refusals and safe non-destructive store reporting).
- **Tests first:** add unit tests in `internal/cli/check/sections_macos_platform_test.go` (covering positively missing, unexpected inspect failure, stopped, running-clean, and host-mount-refusal cases) and `internal/cli/stores/macosuserrows_test.go` (covering present vs. absent `yolo-workloads` VM disk row and non-reclaimable verdict). Confirm red with `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/cli/check ./internal/cli/stores -run 'PodmanWorkloads|SectionWiring|MacosUser'`.
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -race -timeout 120s ./internal/cli/check ./internal/cli/stores ./internal/cli ./internal/setupcensus` and `uvx vantage-check userguide/reference/settings-per-setup.md`.
- **Fence:** no new loophole manifest or Seatbelt rule edits; no `docs/design/` edits (design-ledger closeout belongs to the design seat after `pmw4` lands); no `CHANGELOG.md` entry.
- **Commit:** `feat(cli): surface yolo-workloads in yolo check and yolo stores`.

## Ships with

- **Design-doc closeout (design seat, after `pmw4` lands):** `PMW-D1`–`PMW-D4` are marked built in [seatbelt-podman-workloads.md](seatbelt-podman-workloads.md) (`6fdb9f9de`, `cfbdd0534`, `da0f5a747`); once `pmw4` lands on trunk, mark `PMW-D5` built (`Partial` → `Yes`) and advance `stage` to `BUILT` on the design seat.

- **Whole landing gate:** run `just check-ci` once on the combined final tree, plus targeted `internal/macosuser`, `internal/cli/run`, `internal/cli/check`, `internal/cli/stores`, `internal/loopholedecl`, `internal/loopholes`, `internal/setupcensus`, and `packs` tests. If any new test reads files outside its own package, rerun `python3 scripts/completion-census.py` and commit its output.
- **TCB audit compliance:** commits in `pmw1`, `pmw2`, and `pmw3` touch `.github/CODEOWNERS` paths (`/internal/loopholes/`, `/internal/macosuser/`, `/internal/cli/run/loopholesruntime.go`) and must each carry a `TCB-Audit:` trailer checked by `scripts/check-tcb-audit.py`.
- **Nested-jail verification:** run `just build-dev-bundle` and invoke the emitted launcher by absolute path from a throwaway workspace to verify pack discovery (`yolo loopholes list`, `yolo config check` with `packs = ["podman-workloads"]`) cleanly discloses Linux inertness without running `podman machine`. Remember that a nested Linux container cannot exercise macOS Seatbelt or `applehv` Podman Machine — do not claim macOS runtime verification from Linux.
- **Live Mac witness (post-merge, `mac-handoff`):** per [seatbelt-podman-workloads.md §3](seatbelt-podman-workloads.md#3-verification--call-site-tests), on a real macOS `seatbelt-self` host with `podman-workloads` allowed/requested and `wharf`:
  1. First launch auto-creates and starts `yolo-workloads` (`--volume ""`, Rosetta on Apple Silicon, `>= 4096` MiB), prints the shared-VM and loopback disclosure, and `podman info` succeeds inside the jail.
  2. `podman run --rm -v /Users:/host alpine ls /host` inside the jail cannot see host home files.
  3. Default `/var/run/podman/podman.sock` and host `~/.config/containers` remain denied by Seatbelt inside the jail.
  4. A `wharf` MSSQL/Oracle container starts and serves on localhost.
  5. `yolo check` and `yolo stores` accurately report `yolo-workloads` status, zero-mount proof, and VM disk usage.

## Don't

- **Don't** forward `podman-machine-default` or any Podman machine with any host/virtiofs mount, never treat unreadable/malformed inspect or config JSON as "zero mounts", and never infer VM absence from a failed `inspect` command without a passing structured `podman machine list --format json` positive absence check.
- **Don't** pass `--now` to `podman machine init` (always verify zero host mounts before starting the VM).
- **Don't** place an `(allow ...)` rule after `#seatbelt-test-id:host-secrets-deny#` in `closingDenies`, add/remove deny IDs without updating posture locks, or open host `~/.config/containers` or `~/.local/share/containers`.
- **Don't** add `podman-workloads` to `selected_by_default`, `ungatedShippedLoopholes`, `offswitch`, or `binaries`, or suppress launch trust disclosures under `YOLO_NO_BANNER`.
- **Don't** offer destructive auto-prune of `yolo-workloads` in `yolo stores` / `yolo prune`.
- **Don't** add a `CHANGELOG.md` entry; release notes are written at release time.
