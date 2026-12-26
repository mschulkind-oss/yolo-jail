---
title: "The macos-user integration suite — host contract, privilege floor, and developer-Mac measurements"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: a364a8c74
covers:
  - integration/macosusergate_test.go
  - integration/macosusernorootsudo_test.go
  - integration/macosuserfloor_test.go
  - integration/macosuserdoorway_test.go
  - integration/doorwaysightings_test.go
  - integration/macosusercatrust_test.go
  - integration/macosuserhousekeeping_test.go
  - integration/housekeepingstamp_test.go
  - integration/reaperstore_test.go
  - internal/cli/run/housekeeping.go
  - internal/cli/run/housekeepingmacosuser_test.go
tags: [macos-user, testing, privilege, seatbelt, measurement]
summary: "What a macos-user integration test may assume about its host: only the single run-as sudo rule that yolo installs, countable skips for a closed unified log store, isolation from a developer Mac's live sessions and mise shims, and the provenance-tracked developer-Mac measurements."
---

# The macos-user integration suite — host contract, privilege floor, and developer-Mac measurements

**Status:** Verified 2026-12-03 against `a364a8c74` (portable static guard and `-short` unit checks
in `integration/` and `internal/cli/run` green). **MEASURED on native Mac hardware 2026-10-19 at
`c3a38e634`**, on the host of record (macOS 26.5, arm64, uid 501, `_yolojail` and
`/Users/Shared/yolo` present): `-run '^TestMacosUser'` exited 0 — 150 passed, 4 skipped, 0 failed
— and the narrow-sudo cell passed beside it ([Verification status](#verification-status)).
**UNMEASURED:** a `macos-user.yml` CI confirmation of the full developer-Mac run, and an
ownership-enabled APFS volume for the third cache-relocation case (which requires root for
`diskutil enableOwnership`).

The `macos-user` integration suite may assume only what the backend itself asks a host for. Every
crossing into the sandbox account goes through the one run-as sudo rule that `yolo yolo-account
create` (formerly `yolo macos-setup`) installs; a host policy fact such as a closed unified log
store is a countable skip in the suite's ledger; and tests isolate themselves from a developer
Mac's other live sessions, shared mise shims, and machine housekeeping stamps so a red run means a
regression rather than an unprivileged or in-use host.

**Reads with:** [`macos-user-privilege-lifecycle.md`](macos-user-privilege-lifecycle.md)
(what privilege the backend itself takes, and when),
[`macos-user-nix-and-features.md`](macos-user-nix-and-features.md#the-build-step-is-the-unconfined-step)
(Q3 / `TM-D3`, first answered on hardware in [Developer-Mac measurements](#developer-mac-measurements)),
[`install-capture.md`](install-capture.md) (sealed staged copy and auto-capture on `macos-user`).

---

## Principles

- <a id="P1"></a>**P1. A test may assume only what its gate probed.** The gate is the contract. A
  test that spends an unprobed privilege has no contract, and its failure carries no information.
- <a id="P2"></a>**P2. A skip is countable or it is a lie.** The suite ledger records both skips for
  an unreadable host log store; no privileged skip is added.
- <a id="P3"></a>**P3. The suite's privilege floor is the product's.** Every sandbox-account
  crossing uses the one run-as rule `yolo yolo-account create` installs; no test asks for root
  `sudo`.
- <a id="P4"></a>**P4. A developer Mac is a first-class instrument.** It is the only host that can
  answer questions a GitHub runner structurally cannot ([Why CI alone cannot replace a developer
  Mac](#why-ci-alone-cannot-replace-a-developer-mac)), so "it works in CI" is not a sufficient
  standard for this suite.

---

## The gate and the privilege floor

`requireMacosUser` ([`integration/macosusergate_test.go`](../../integration/macosusergate_test.go))
probes the host through `macosUserHost.gate()`: `goos == darwin`, `euid != 0`, `sandbox-exec` on
`PATH`, the `_yolojail` account, `/Users/Shared/yolo`, and `runAsQuiet` — the launch's own
readiness probe, `sudo -n --user=_yolojail /usr/bin/env /usr/bin/true`.

That list is deliberate: a launch needs *only* the run-as rule, and the narrow-sudo CI step takes
root `sudo` away on purpose, so probing root would skip the very tests that measure a launch
without it.

| Privilege | Probed by the gate | Spent by the suite | Installed by `yolo yolo-account create` |
| :--- | :--- | :--- | :--- |
| `sudo -n --user=_yolojail /usr/bin/env …` (the run-as rule) | yes | yes | yes |
| Passwordless **root** `sudo` | **no** | **no** | **no** |
| A readable unified log store (`log show`) | **no** (probed separately by `requireUnifiedLog`) | **yes, 2 tests** (skipped countably when closed) | n/a — the host's own policy |

The suite's privilege floor is the product's ([OQ-DM1](#OQ-DM1)). There is no root-`sudo` probe
and no `requireRootSudo`:

- **One way into the sandbox account.** A step that acts as `_yolojail` runs through
  `sandboxCommand` ([`integration/macosusergate_test.go`](../../integration/macosusergate_test.go)),
  which builds its argv with the launch's own `macosuser.RunAsSandboxArgv` (`/usr/bin/sudo -n
  --user=_yolojail /usr/bin/env <argv…>`) and starts it in `/`, matching the launch runner. A bare
  `sudo --user=_yolojail <cmd>` without `/usr/bin/env` does not match the sudoers rule and asks
  for a password. A test that runs a production argv, such as the service probe's, runs it as
  built.
- **Everything else is the invoking user's.** Fixture setup, the capture plan's prepare steps, the
  launch's ACL grants, and existence checks in the staging root run as the invoking user, just as
  launches and `yolo capture` do. Process listings for supervisor and doorway watches run `ps` as
  the sandbox account and as the invoking user, rather than root `ps`.
- **Cleanup never escalates to root.** `removeSandboxWritten` removes a sandbox-written fixture as
  the invoking user (unsealing directories first), then runs the guest pass a capture's cleanup
  runs (`macosuser.CaptureScratchGuestCommands`: `chmod -R u+w` and `rm -rf` as `_yolojail`
  through the run-as rule), then removes the remainder as the invoking user. If anything remains
  where the sandbox account cannot traverse (such as under the invoking user's `0700` home),
  `removeByHandHint` logs the one `sudo rm -rf` command an administrator can run; the suite never
  runs it itself.
- **Static guard.** `TestMacosUserSuiteSpendsNoRootSudo`
  ([`integration/macosusernorootsudo_test.go`](../../integration/macosusernorootsudo_test.go))
  parses every Go file in `integration/` and fails on any unapproved `"sudo"` or `"/usr/bin/sudo"`
  command literal (with exact per-function allowances for the narrow-sudo negative probe and the
  nightly script stub) or any root-`sudo` command at shell command position inside a literal passed
  to `sh`, `bash`, `zsh`, or `dash` with `-c`. Root operands include `root` and numeric UID zero
  (`#0`), separated, attached, or quoted; diagnostic prose is not treated as execution. This guard
  runs in the Linux `-short` suite, before any Mac is needed.
- **The System-keychain CA test reads, never writes.** `TestMacosUserTrustsSystemKeychainCA`
  ([`integration/macosusercatrust_test.go`](../../integration/macosusercatrust_test.go)) reads the
  host's keychains through the launch's own `macosuser.ComposeCATrust` and asserts on the CAs that
  composition keeps. Where the host holds no trusted TLS CA (including an unmanaged Mac or the
  GitHub runner), it skips countably naming why. Because it has no private key for a host CA, it
  checks the bundle variables, files, and launch disclosure rather than a live TLS handshake.

---

## Countable unified-log policy skips

On a managed Mac, the unified log store is closed to a non-admin user (`log show` exits with
`Could not open local log store: Operation not permitted`), and nothing yolo installs opens it.

Per [OQ-DM2](#OQ-DM2), `requireUnifiedLog`
([`integration/macosusergate_test.go`](../../integration/macosusergate_test.go)) probes the store
once per process as the invoking user (`unifiedLogProbe`, running the seatbelt control's `log show`
check from `/`). Where the store is closed:

- `TestMacosUserMacosLogBridgeScopesToTheSandbox` skips whole, naming the host policy.
- `TestMacosUserSeatbeltProfileEnforcesItsRules` skips only its `macos_log_store_read_refused`
  subtest; every other confinement rule in that test still asserts.

Each skip enters the suite's ledger via `macosUserSkipCountably` with its specific reason, which
the gate's own cleanup preserves rather than overwriting with a generic skip reason. An empty read
that `log` did not refuse also skips, naming the empty read rather than blaming the Mac's policy.

**The vacuity check is unchanged.** A declared `macos-user` run that executes zero tests, or a
gate nothing got through, still exits non-zero.

---

## Isolating tests from a developer Mac's live state

Running the suite on a Mac that also runs real yolo sessions exposes three shared-machine
interactions that a clean GitHub runner never encounters.

### Nix floor and mise shim precedence

A mise tool the workspace activates outranks the nix floor, as it outranks the image's copy in a
container. The shared shims directory is not on `macosuser.SandboxPath`
([OQ-MS1](program-delivery/rulings.md#OQ-MS1)), so a tool another workspace installed into the
shared mise store (`/Users/_yolojail/.yolo/mise` in separate-account mode) does not shadow the
floor's `node`, `npm`, or `jq`. An active tool, or a program in one of the home's install
directories, still can.

`macosUserFloorProbe`
([`integration/macosuserfloor_test.go`](../../integration/macosuserfloor_test.go)) therefore asks
two lookups per binary:

1. `name=`: what the agent resolves on the full sandbox `PATH`.
2. `name@floor=`: what resolves on that `PATH` with every directory under `$HOME` and
   `$MISE_DATA_DIR` removed.

Mise or another home/mise directory winning the first lookup is logged as by design; only the
second lookup (`@floor`) can fail the floor's reach, and `path_helper` or Homebrew is blamed only
when `@floor` loses.

### Doorway ownership

Every host-side doorway of a given kind shares the same command line short of its `--listen` port.
On a developer Mac, another active session (such as `yolo host -- claude` on Bedrock, or another
workspace's keeper) may hold a doorway with the same argv throughout the test run.

`doorwayProblems`
([`integration/macosuserdoorway_test.go`](../../integration/macosuserdoorway_test.go), unit-tested
in [`integration/doorwaysightings_test.go`](../../integration/doorwaysightings_test.go)) therefore
judges only the PIDs the launch itself printed on its `Opened the … doorway (pack …, pid N)`,
`Started the … service (pack …, pid N)`, or `… is back (pid N)` lines. A surviving PID from this
launch fails the test with its full `ps` line (including UID and `--listen` port); another
session's process with the same argv is noted as not this launch's and does not fail the test. The
AWS doorway, Codex doorway, and wire-bridge tests share this judgement.

### Housekeeping debounce stamps

Housekeeping classes debounce per machine using stamps under `build/` (`classDebounce` in
[`internal/cli/run/housekeeping.go`](../../internal/cli/run/housekeeping.go)). Because the
ordinary integration run store isolates `state/` while linking the machine's `build/`, a
developer's own `macos-user` launch earlier the same day leaves the loophole-state class debounced
so a test launch would reap nothing.

`TestMacosUserHousekeepingReapsRetiredLoopholeStateDuringTheSession`
([`integration/macosuserhousekeeping_test.go`](../../integration/macosuserhousekeeping_test.go))
therefore runs on a private reaper store created by `isolateReaperStore`
([`integration/reaperstore_test.go`](../../integration/reaperstore_test.go)): its `build/` holds
stamps no other launch reads or writes, every class except `LoopholeStateHousekeepingClass` is
stamped as just run (keeping the shared-cache walk from consuming the session), and the harness
refuses a reaper launch without an isolated store.

`ownHousekeepingStamp` (pinned by
[`integration/housekeepingstamp_test.go`](../../integration/housekeepingstamp_test.go)) and the
exported `run.HousekeepingStampPath` (pinned by
`TestMacosUserSlotReadsTheExportedLoopholeStateStamp` in
[`internal/cli/run/housekeepingmacosuser_test.go`](../../internal/cli/run/housekeepingmacosuser_test.go))
remain available for any test that must temporarily take over a machine stamp.

---

## Why CI alone cannot replace a developer Mac

| Fact about the GitHub runner | Consequence |
| :--- | :--- |
| Passwordless root `sudo` | Root-`sudo` leaks in tests never fail there |
| Admin user with an open unified log store | Managed-Mac log-policy skips never trigger there |
| Clean home: no mise tools, no user config, no concurrent sessions | Shared-machine interactions (mise shims, concurrent doorways, machine housekeeping stamps) cannot appear |
| Every nix path substituted from `cache.nixos.org` | Nix sandbox build question Q3 is VOID there on every run |

---

## Developer-Mac measurements

Per [OQ-DM4](#OQ-DM4), local measurements on a developer Mac clear `NOT MEASURED on a Mac` claims
with explicit provenance (host, date, and whether `macos-user.yml` has confirmed them).

**Host of record:** macOS 26.5, arm64, uid 501, `_yolojail` present, `/Users/Shared/yolo` present.
Recorded 2026-10-17 and 2026-10-18; `macos-user.yml` has not confirmed the full set (except where
individual rows note later CI confirmation).

### Cleared `NOT MEASURED on a Mac` claims

| Test | Claim cleared |
| :--- | :--- |
| `TestMacosUserSeatbeltSealedBuildProfileDeniesTheLoopbackAndTheNixDaemon` | [`FP-D24`](forked-programs-as-packs.md#FP-D24) |
| `TestMacosUserHostFloorBuildsAForkFixtureForTheMac` | [`FP-D24`](forked-programs-as-packs.md#FP-D24) |
| `TestMacosUserLaunchBuildsAndRunsAPatchedFork` | [`macosuserpatchedfork_test.go`](../../integration/macosuserpatchedfork_test.go), [`patched-forks.md`](patched-forks.md) (later confirmed on `macos-user.yml` 2026-11-11) |
| `TestMacosUserLaunchRefusesAConflictingSeriesAndNamesTheHatches` | as above |
| `TestMacosUserCachedGoodServesTheDarwinGoodBuild` | as above |

The same run also passed `TestMacosUserHostFloorMaterializesAFixtureInstallerCapture`
([`HP-D2`](host-agent-environment.md#HP-D2)) and all three cells of
`integration/macosuserpatchedext_test.go` ([`PPX-D45`](pi-extensions.md#PPX-D45)), and built and
ran a real fork (`pi-fork`, store key `943ddb47d55e9ab0`, 1m42s).

### Cache-relocation volumes

Measured with attached volumes — APFS with ownership *disabled*, and ExFAT (an ownership-*enabled*
APFS volume requires `diskutil enableOwnership`, which needs root, so that third case remains
unmeasured):

- **Both delivered.** The sandbox wrote through the link and the file landed at the target on both
  volumes ([`CX-D5`](context-mounts.md#CX-D5), [`OQ-CX8`](context-mounts.md#oq-cx8)).
- **The grant is per-target, not per-volume.** Reading a sibling directory on the same volume was
  refused under the Seatbelt profile on both — including on ExFAT, where the volume took no access
  entries and delivery still worked.

### Vendor-install matrix

All nine vendor-install cells of [`.github/workflows/macos-user.yml`](../../.github/workflows/macos-user.yml)
passed on darwin:

- `via: npm`: `opencode` (29.4 s), `pi` (29.1 s), `omp` (19.1 s), `chrome-devtools` (6.4 s).
- `via: installer`: `claude` (71.7 s), `copilot` (28.7 s), `codex` (30.3 s), `agy` (22.5 s),
  `muse-code` (56.6 s).

Each installed the vendor's darwin build through the generated launcher into the sandbox account's
home and probed `--version`. Three packs logged informational `project_dirs` rows not witnessed by
the installed bundle (`opencode`: `.claude/skills`, `.agents/skills`; `copilot` 1.0.88 and `codex`
0.157.0: `.agents/skills`).

### Nix sandbox build (Q3)

In [`macos-user-nix-and-features.md`](macos-user-nix-and-features.md#TM-D3),
rebuilding `nixpkgs#jq^*` with `--option sandbox true` built under the sandbox in 91 s with no
sandbox refusal; the output differed from the substituted path (a reproducibility difference, not a
sandbox refusal). The sandbox setting was honoured because the host's `trusted-users` included the
invoking user. The floor build itself substituted every path and remains VOID.

---

## Verification status

### Native-Mac run (2026-10-19 at `c3a38e634`, host of record)

- **Full suite (`-run '^TestMacosUser'`):** exited 0 — 150 passed, 4 skipped, 0 failed, 626.5 s,
  ledger `executed=100 skipped=14`. Both log-policy skips appeared in the ledger naming the policy
  and quoting `log exited 77`.
- **Zero root `sudo`:** every baseline root-`sudo` failure was eliminated rather than converted
  into a privileged skip ([OQ-DM1](#OQ-DM1)).
- **Partial Seatbelt skip:** `TestMacosUserSeatbeltProfileEnforcesItsRules` asserted every other
  rule and skipped only `macos_log_store_read_refused` ([OQ-DM2](#OQ-DM2)).
- **Live-state isolation:** the doorway, housekeeping, and floor tests all passed on the developer
  Mac.
- **Narrow-sudo cell:** `PasswordlessStartAndExit`, `TheGuestCannotWriteTheStagingRoot`, and
  `TerminateEndsTheSessionThroughItsTeardown` all passed (`executed=3 skipped=0`) with no
  `sudoers` edit, because root `sudo` on the developer Mac already requires a password.

### Portable static and `-short` checks (2026-12-03 at `a364a8c74`)

Verified on Linux under `go test -short`: `TestMacosUserSuiteSpendsNoRootSudo`,
`TestADoorwayOfAnotherSessionIsNotThisSessionsSurvivor`, `TestThisLaunchsSurvivingDoorwayIsNamed`,
`TestOwnHousekeepingStampHandsTheMachinesStampBack`,
`TestMacosUserFloorProbeAsksEveryQuestionItem6Claims`,
`TestMacosUserFloorProbeSeesTheFloorPastAMiseShim`, and
`TestMacosUserSlotReadsTheExportedLoopholeStateStamp`.

### Still owed

- A `macos-user.yml` CI run confirming the full suite and narrow-sudo cell in CI.
- An ownership-*enabled* APFS volume for the third cache-relocation case (requires root for
  `diskutil enableOwnership`).
- Independent of this suite: `internal/cli`'s test runtime on macOS (tracked in
  [`test-suite-speed.md`](test-suite-speed.md)), which previously hit the 20-minute
  timeout under `just check-ci` on the developer Mac.

---

## Why it's this way

### Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-DM1"></a>[OQ-DM1](#OQ-DM1) | **The suite never needs passwordless root `sudo`** (option B, remove the need). Rejects tests requesting root privileges not required by the product. Every privileged step goes through the one run-as rule (`macosuser.RunAsSandboxArgv`) or is the invoking user's own; capture prepare steps run as production runs them; the CA test reads CAs the host already trusts and never writes a keychain; a static guard test (`TestMacosUserSuiteSpendsNoRootSudo`) fails on any unapproved `sudo` spelled in `integration/` | 2026-10-18 | [The gate and the privilege floor](#the-gate-and-the-privilege-floor) | ✅ (verified on Mac hardware 2026-10-19) |
| <a id="OQ-DM2"></a>[OQ-DM2](#OQ-DM2) | **An honest countable skip for a closed unified log store** (option A). The host's unified log store being closed is the Mac's policy: probe it once (`log show` as the invoking user); the log-bridge test skips naming the policy; `SeatbeltProfileEnforcesItsRules` skips only its `macos_log_store_read_refused` case; both skips are recorded in the suite's ledger | 2026-10-18 | [Countable unified-log policy skips](#countable-unified-log-policy-skips) | ✅ (verified on Mac hardware 2026-10-19) |
| <a id="OQ-DM3"></a>[OQ-DM3](#OQ-DM3) | **Mise shims outrank the floor, for parity with the jail** (option B). Preserves `SandboxPath`'s order; the floor test checks the floor's reach past `$HOME` and `$MISE_DATA_DIR`, and blames `path_helper` or Homebrew only when that second lookup loses. **Superseded in part 2026-12-10 by [OQ-MS1](program-delivery/rulings.md#OQ-MS1):** the shims directory left the `PATH` yolo builds on both backends, so only the tools a workspace activates outrank the floor; the two-lookup floor test stands | 2026-10-18 · amended 2026-12-10 | [Nix floor and mise shim precedence](#nix-floor-and-mise-shim-precedence) | ✅ (verified on Mac hardware 2026-10-19) |
| <a id="OQ-DM4"></a>[OQ-DM4](#OQ-DM4) | **A developer Mac clears a `NOT MEASURED on a Mac` line, with provenance** (option A). Local developer-Mac measurements count when they record host, date, and whether `macos-user.yml` has confirmed them | 2026-10-18 | [Developer-Mac measurements](#developer-mac-measurements) | ✅ |

### Rejected alternatives

| Alternative | Verdict |
| :--- | :--- |
| Grant the developer Mac passwordless root `sudo` so the suite passes | **Rejected.** Makes the measuring instrument less confined than the product it measures, violating [P3](#P3). |
| Delete the six root-`sudo` tests | **Rejected.** They assert real confinement; the privilege was in their fixtures, not their claims. |
| One `requireMacosUserPrivileged(t)` covering both root `sudo` and unified log | **Rejected.** The run-as rule is the suite's only required privilege; the unified log is a countable host-policy skip, not an additional grant ([OQ-DM1](#OQ-DM1), [OQ-DM2](#OQ-DM2)). |
| A `paths:`-filtered PR trigger for `macos-user.yml` | **Out of scope.** The workflow explains why it is not wired while first-launch cost is unmeasured. |
