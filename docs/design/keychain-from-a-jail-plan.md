---
title: "Plan: Copilot's keychain, from a jail (build steps 1 to 5)"
date: 2026-12-04
status: accepted
stage: DECIDED
planning-actions: none
next: "Build task T1 (the protocol core, no host); T5 (the login copy) is independent and may run beside it"
depends-on: [keychain-from-a-jail.md]
tags: [plan, copilot, credentials, keychain, secret-service, d-bus, loopholes]
summary: "Maps build steps 1 to 5 of keychain-from-a-jail.md §6 onto the tree at 0550bb281: what is built, what to reuse, the seams to change, the traps, and five build tasks (T1, T2, T3a, T3b, T5). Both design and plan are DECIDED (no design-stage advance remains); only step 6 (macos-user's host_keychain_env) is built, and it is unmeasured."
---

# Plan: Copilot's keychain, from a jail

**Design:** [`keychain-from-a-jail.md`](keychain-from-a-jail.md). The design wins on behavior; the
tree wins on fact; this file is the first thing to be wrong. This plan was originally written at
`9cdbe03df` (2026-12-04) and re-verified against `0550bb281` on 2026-12-21. It carries no line
numbers, which rot; each seam is a symbol or a file to search.

## Where the build stands

- **Design and plan are settled (`stage: DECIDED`, `planning-actions: none`).** Zero open
  questions remain in [`keychain-from-a-jail.md`](keychain-from-a-jail.md) and no design-stage
  advance is owed. The remaining repository work is code implementation of Tasks `T1`, `T2`,
  `T3a`, `T3b`, and `T5` on the `build` seat (starting with `T1`, with `T3a` and `T5`
  independent).
- **Built:** only build step 6, macos-user's route ([OQ-KC5](keychain-from-a-jail.md#OQ-KC5)):
  `host_keychain_env` in `packs/copilot/pack.toml`
  (`internal/packdecl/hostkeychainenv.go`), read by `internal/cli/run/hostkeychainenv.go`. Whether
  Copilot accepts the token is [W-KC5](keychain-from-a-jail.md#W-KC5)'s, waiting on account mode
  making HTTPS requests.
- **The service name.** W-KC5 step 1 found Copilot 1.0.105's login under `copilot-cli` on a Mac
  host (2026-11-04), the provisional machine list of [KC-D12](keychain-from-a-jail.md#KC-D12).
  Linux Copilot's name is owed by step 4's human login; a mismatch fails safe (the login stays per
  workspace).
- **Everything else** (steps 1 to 5, Tasks `T1`–`T5`) is unbuilt. Step 4 and `W-KC5` are manual
  owner measurements, not automated build tasks.

## Tree facts the design did not have

1. **`github.com/godbus/dbus/v5` (`v5.2.4`) is already vendored and used in-tree** (`go.mod`,
   `vendor/modules.txt`, imported by `internal/approvalnotify`). The Linux host adapter and the
   in-jail bus may use it with no `go mod vendor` change; `CGO_ENABLED=0` (`flake.nix`,
   `scripts/build-go.sh`) builds and passes
   (`TestGodbusAdapterAuthenticatesAndRegistersBeforeNotify` in `internal/approvalnotify/bus_test.go`;
   see updated [E21](keychain-from-a-jail.md#E21)).
2. **A host daemon's startup input is already built.** `host_daemon.launch_input` and its token
   `{launch_input}` (`internal/loopholedecl/tokens.go`, `internal/cli/run/launchinput.go`) carry a
   per-launch value from a closed registry, `launchInputProducers()` (currently registering
   `mcp-auth-share`, `providerallowlist.ProducerName` / `provider-model-allowlist`,
   `call-broker-scope`, and `telemetry-cgroup`), and `LaunchInputContext.Container` already carries
   the container name. The container name and the machine lists need one new producer,
   `keychain-launch`, not a new argv mechanism.
3. **The end-of-jail host hook exists:** `keeper.endJail` in `internal/cli/run/keeper.go`
   (beside `onceAtExit` in `mcpauthboundary.go`). The login copy's harvest rides it.
4. **`secret-tool` is not in `flake.nix` and not on PATH.** Step 1's tests use a Go replay client
   and run a `secret-tool` interop test only when the binary is found (skip, never fail).
5. **A failure-only reason channel and per-daemon timeout seam exist**
   (`internal/hostservice/startupreason.go` / `NewStartupReasonChannel`, `startupoutcome.go` /
   `StartupOutcome`, `keyStartupReason = "startup_reason"` in `internal/loopholedecl/keys.go`,
   and `serviceReadyTimeoutDefault = 30 * time.Second` / `serviceReadyTimeoutFor` /
   `waitServiceReadyUntilWithTimeout` in `internal/cli/run/loopholesruntime.go`; the
   [startup diagnostics](../reference/host-service-startup-diagnostics.md)). `waiting` and a
   manifest-declared longer budget ([KC-D13](keychain-from-a-jail.md#KC-D13)) extend that channel
   and timeout seam; add no second one.

## The map: change what, where

| Seam ([§3.14](keychain-from-a-jail.md#314-what-yolo-itself-must-change)) | Where to change it |
| :--- | :--- |
| Readiness budget and `waiting` line ([KC-D13](keychain-from-a-jail.md#KC-D13)) | `internal/hostservice` (`startupreason.go`, `startupoutcome.go`), the manifest key in `internal/loopholedecl/keys.go` and `loopholedecl.go`, and `serviceReadyTimeoutFor` / `waitServiceReadyUntilWithTimeout` in `internal/cli/run/loopholesruntime.go` |
| Machine-list field ([KC-D12](keychain-from-a-jail.md#KC-D12)) | `internal/packdecl/packdecl.go` (its doc comments are the reference), read through `internal/packload`; the validator in `internal/config` |
| Startup input | The `keychain-launch` producer in `launchInputProducers()` using `LaunchInputContext.Container` (`internal/cli/run/launchinput.go`) |
| Whole-jail bus address ([KC-D18](keychain-from-a-jail.md#KC-D18)) | Launcher-side, copying the vehicle split in `internal/cli/run/claudesecurestorage.go` (`claudeSecureStorageDir` / `claudeSecureStorageEnvArgs`); set only when the route is on |
| Written-out footprint claim | `moduleClaims` in `internal/packload/loopholesource.go`, which today derives every claim from declarations |
| Attach rule ([KC-D14](keychain-from-a-jail.md#KC-D14)) | `attachExisting` in `internal/cli/run/run.go`, which returns before loophole daemons start; the probe goes there |
| End-of-jail step | `keeper.endJail` (`internal/cli/run/keeper.go`) |
| Shipping the pack | `packs/embed.go` lists packs explicitly; add the `keychain` pack there |

## Reuse

- `github.com/godbus/dbus/v5` for the bus and the Linux adapter (fact 1).
- `launchInputProducers()` and the `{launch_input}` token (fact 2).
- `keeper.endJail` (fact 3).
- `internal/shquote` for anything reaching a container `bash -c`.
- Config verbs in advice strings (`yolo pack add`, `yolo config set`), never "edit this file".

## Traps

- The `dh` shared secret is left-padded to 128 bytes before HKDF; one test forces a leading zero
  byte ([§3.2](keychain-from-a-jail.md#32-the-jail-side-a-single-tenant-bus-that-is-also-the-secret-service)).
- Sealed files are never under `cache/`, which every jail mounts read-write
  ([§3.3](keychain-from-a-jail.md#33-the-host-side-the-doorway-into-the-real-keychain)).
- The workspace key is the container name, never the preamble's 32-bit jail identity
  ([KC-D7](keychain-from-a-jail.md#KC-D7)).
- A new `cmd/` binary needs `flake.nix` `shippedBinaries` and `scripts/stage-source-bundle.sh`
  (AGENTS.md); prefer a `yolo internal daemon` or `yolo-jaild` subcommand, and an official pack
  declares no `binaries`.
- A nested jail verifies none of the jail-to-host hop (step 4 is a real jail on a rootless host;
  [AGENTS.md, Testing & workflow](../../AGENTS.md#testing--workflow)). A test pinning only a helper is not a test: each
  wiring test must fail when its call site is deleted ([§6](keychain-from-a-jail.md#6-build-order) step 3).
- Tests are event-driven; no sleeps as a pass condition. No test starts Copilot.
- A disclosure is never suppressible; the keychain lines join the launch stream.
- A new `internal/` or `packs/` file must reach the Go source fileset in `flake.nix`.

## Tasks

Each lands as one commit with its tests, and each is a small shippable slice.

- **T1. Protocol core, no host** ([§6](keychain-from-a-jail.md#6-build-order) step 1). The single-tenant bus and Secret Service over an
  in-memory store. Tests: a Go replay client for Copilot's store sequence
  ([§2.1](keychain-from-a-jail.md#21-copilot-on-linux)) and go-keyring's
  ([§2.4](keychain-from-a-jail.md#24-the-other-programs-a-jail-runs)); the leading-zero `dh`
  test; `secret-tool` interop when present. Closes the bus method set.
- **T2. Host half** ([§6](keychain-from-a-jail.md#6-build-order) step 2, needs T1's service as the Linux adapter's test double).
  Namespaces, sealed files, the lock, key ids and the reset rule, the machine tier, read and
  write-through of the host Copilot's login item, and the Linux and macOS adapters. Tests plant a
  foreign item and assert it is never returned, keep a `copilot-cli` entry in the workspace when
  copilot is not selected, and delete a key under two running host halves
  ([§3.13](keychain-from-a-jail.md#313-what-done-looks-like) items 4, 8, 9).
- **T3a. Core seams** ([§6](keychain-from-a-jail.md#6-build-order) step 3, first half; may start beside T1). KC-D13 readiness, the
  machine-list field, the `keychain-launch` producer, the footprint claim, and the `embed.go`
  entry. One commit per seam is acceptable when the seams are independent.
- **T3b. Wiring** (needs T1, T2, T3a). The `keychain` pack with both halves, the copilot pack's
  `needs` and provisional machine list, the launch probe and readiness outcome, the jail-wide
  address, the attach rule, and the disclosure lines. The `-short` suite fails on deleting the
  probe, the readiness wait, the address write, the attach probe or the disclosure.
- **T5. Login copy** ([§6](keychain-from-a-jail.md#6-build-order) step 5; independent of T1 and T2, needs only the `endJail` seam). Unit
  tests on fixture `config.json` files: merge, harvest, a removal, two workspaces changing the
  same entry, the removal on a launch with the route on, and an attach that merges nothing.

Step 4 (the human login on a Linux desktop and a Mac, and the two measurements) follows T3b and
is the owner's; record its results in the design's ledger, not here.

## Verification

Per task: the targeted package tests, then `just test-fast` (and `just done` after committing).
Landing runs `just check-ci` and, for the launch-path tasks (T3a, T3b), the integration tests
that read what changed. Report `podman info --format '{{.Host.RootlessNetworkCmd}}'` with any
reachability claim.
