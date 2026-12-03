---
title: "Native macOS per-session profile homes"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: d6e0b8df6
covers:
  - internal/nativehome/
  - internal/macosuser/sessionfiles.go
  - internal/macosuser/runplan.go
  - internal/entrypoint/darwin.go
  - internal/entrypoint/bootsteps.go
  - internal/entrypoint/sessionhome.go
  - internal/entrypoint/sessioncapture.go
  - internal/cli/internal.go
  - internal/macosuser/sessionfiles_test.go
  - internal/entrypoint/darwinsessionhome_test.go
  - internal/cli/nativesessionexec_test.go
tags: [macos-user, sessions, pi, profiles, seatbelt]
summary: "How native macOS launches isolate each session's pack-declared profile config under a workspace-qualified directory keyed by the existing 16-hex session ID, share login and history state by symlink, and capture/retire ended homes conservatively using both a lease and an account process census."
---

# Native macOS per-session profile homes

**Status:** Verified 2026-12-03 against `d6e0b8df6`. MEASURED in synthetic Linux fixtures
(`internal/nativehome`, `internal/macosuser/sessionfiles_test.go`,
`internal/entrypoint/darwinsessionhome_test.go`, `internal/cli/nativesessionexec_test.go`): native
plan identity, Darwin bootstrap private render/capture, shared-state compatibility, and shell/child
lease inheritance; Darwin cross-builds pass. MEASURED on a Mac (2026-11-07, `4b26d1dfc`, under
`seatbelt-self`): `YOLO_SESSION_HOMES` bindings and separate `pi`/`oh-omp` homes under
`~/.yolo-native-sessions/<workspace hash>/<id>/`
([`per-session-profiles.md` §13](../design/per-session-profiles.md#13-mac-checks)). UNMEASURED on
macOS: see [Unverified on macOS](#unverified-on-macos).

Each native macOS launch (`seatbelt-self` and `seatbelt-yolo-account`) renders every selected
pack's `session_homes` surfaces into a directory read only by that launch's process tree, while
linking login, history, installations, tools, caches, and agent definitions to the shared state. A
second launch in the same workspace — on another profile or on the default profile — never rewrites
the first session's rendered config.

**Reads with:** [`per-session-profiles.md`](../design/per-session-profiles.md) (the settled
cross-backend contract, decision ledger, and Mac binding checks),
[`pack-system.md`](pack-system.md#session-homes) (the `session_homes` manifest declaration),
[`macos-user-provisioning.md`](macos-user-provisioning.md) (host-side session keys and staging
records), [`macos-user-home-tiers.md`](macos-user-home-tiers.md) (sandbox home layout).

---

## How one native launch isolates profile config

The native launcher reuses the **existing** 16-hex `SessionID` minted for host staging and
liveness records (`internal/macosuser/sessionfiles.go`, `internal/macosuser/runplan.go`):

1. **Trusted identity handoff.** For an ordinary native launch whose `SessionID` passes
   `nativehome.ValidID`, the plan passes `--session <id>` in `BootstrapArgv` and exports
   `YOLO_SESSION_ID=<id>` in both the bootstrap env and the per-session sandbox env file (overriding
   any composed user value). Capture and sealed bootstraps (`DarwinBootstrapOptions.Sealed`) pass no
   session ID and reject one if supplied. A dry-run placeholder (`SessionPlaceholder`) is not a valid
   16-hex ID and creates no session home.
2. **Bootstrap preparation and private render.** `RunDarwinBootstrap` (`internal/entrypoint/darwin.go`)
   records `nativeSessionID` only from the trusted `opts.SessionID` field, never from the ambient
   environment. When any selected pack declares `session_homes` (such as `pi`, `omp`, or `codex`),
   the `prepare_session_homes` boot step (`internal/entrypoint/sessionhome.go`) calls
   `nativehome.Prepare`, builds each pack's session home with `internal/sessionhome`, points surface
   renders inside that directory at the session home, and redirects baseline sidecars to
   `<workspace>/.yolo/prism/sessions/<id>/`. Links carry shared auth, history, installations, tools,
   caches, and declared absent-file links; `*.lock` names are never linked. Surfaces outside a
   declared directory keep their normal behavior.
3. **Environment publication.** After all boot steps succeed with zero generator failures,
   `RunDarwinBootstrap` writes `environment.json` via `nativehome.Complete` inside the session
   directory (`0600`), recording only `YOLO_SESSION_ID`, each declared relocation variable (such as
   `PI_CODING_AGENT_DIR` or `CODEX_HOME`), and `YOLO_SESSION_HOMES` (per-program launcher bindings,
   [SP-D36](../design/per-session-profiles.md#SP-D36)). Credentials remain in the host-owned
   per-session env file, never in `environment.json`.
4. **Command and provisioning execution.** When the staged pack tree declares any `session_homes`
   (or cannot be read, failing closed), `BuildRunPlan` wraps both `LaunchArgv` and `ProvisionArgv`
   with `yolo internal native-session-exec <session-home-dir> <launch|provision> <cmd...>` after the
   env-file reader (`wrapNativeSession` in `internal/macosuser/runplan.go`, dispatched by
   `runNativeSessionExec` in `internal/cli/internal.go`). `nativehome.Enter` acquires a shared flock
   on the session lease file, verifies its inode and identity against `environment.json`, exports the
   published variables, clears `FD_CLOEXEC` so descendants inherit the lease, and `syscall.Exec`s the
   command. Shells, agents started later in that shell, foreground children, and detached children
   inherit the session's relocation variables. Provisioning runs with mode `provision` (`launch=false`),
   so declared programs installed during provisioning receive the same relocation without marking the
   session as launched.

A second launch in the same workspace repeats with a fresh 16-hex ID and a distinct session home.
Neither its render nor its cleanup replaces, deletes, or re-points the first session's files or
relocation.

## Workspace namespace and per-workspace homes

Session homes live under the sandbox account's `HOME` in a workspace-qualified namespace
(`nativehome.Root` in `internal/nativehome/nativehome.go`):

```text
<sandbox HOME>/.yolo-native-sessions/<sha256(clean(workspace))>/<16-hex id>/
```

- `nativehome.Prepare` creates each component with mode `0700` and verifies with `Lstat` that every
  component is a real directory, refusing symlink or non-directory occupants. It creates the lease
  file exclusively (`O_CREATE|O_EXCL`) so a colliding ID is refused rather than reused.
- Baseline sidecars live in the workspace's own sidecar store under `.yolo/prism/sessions/<id>/`.
- Under `MMP-D25` (`internal/macosuser/orchestrator.go`), each workspace already receives its own
  sandbox `HOME` in both `seatbelt-self` and `seatbelt-yolo-account`. Qualifying the session
  directory by `sha256(clean(workspace))` additionally guarantees that session enumeration and
  retirement never cross workspace boundaries even if a home is ever shared.

## Explicit override and failure policy

- **User-supplied relocation variable:** when the composed environment already sets a pack's
  declared relocation variable (for example `PI_CODING_AGENT_DIR`), yolo keeps the user's value,
  warns that this launch does not get profile isolation for that pack, and skips rendering into the
  shared declared directory on that session's behalf.
- **Refusal on failure:** if `nativehome.Prepare`, link construction, baseline creation, or
  `nativehome.Complete` fails, bootstrap marks the declared shared directories as skipped and
  refuses the launch with the failing path and a repair/retry instruction. Falling back to shared
  config would recreate the profile collision.
- **No declaring pack:** when no selected pack declares `session_homes`, `BuildRunPlan` leaves
  `SessionHomeDir` empty and omits the `native-session-exec` wrapper, and `prepare_session_homes`
  is a no-op.

## Capture, lifetime, and retirement

Native capture and render for a workspace are serialized under the workspace's `.session-render.lock`
(`beginSessionCapture` in `internal/entrypoint/sessioncapture.go`). Unlike container boots, a native
render-lock failure refuses the pass (`session_render_lock` generator failure) rather than warning
and continuing.

- **Two-witness retirement.** A host session-record flock protects host-owned staging files, but a
  detached child inside the sandbox can close inherited descriptors. Before capturing or retiring
  ended native homes, `beginSessionCapture` therefore requires **both**:
  1. **Account-idle census:** `nativehome.AccountIdle()` (`internal/nativehome/account_darwin.go`)
     reads `kern.proc.uid` for `os.Geteuid()` and confirms no other process under that UID is alive.
     If another process is alive or the census fails, capture and retirement are deferred for all
     homes.
  2. **Per-home gone claim:** `nativehome.ClaimGone(dir)` verifies that the `.launched` regular file
     exists (written only by `nativehome.Enter` in `launch` mode, never by bootstrap or `provision`)
     and takes an exclusive non-blocking lease (`packload.ProbeLease`). A home that never reached
     command launch, or whose lease is still held, is skipped and retained.
- **Capture order and legacy compatibility.** When both witnesses succeed, a capture-only pass reads
  existing shared stateful config first (`shared: true`) and then each eligible ended private home in
  ordinary capture order, so newer private-session edits win over unchanged legacy state and no prior
  apply baseline is required. Legacy shared files are never rewritten or retired by this pass, and no
  capture path writes the host user's native `~/.pi/agent/settings.json`.
- **Incomplete renders and strays.** Seeded baselines (`.seeded`) from a boot that failed before
  completing its render are skipped rather than treated as user edits. Unparsable/mid-write files and
  strays (undeclared regular files or replaced links that cannot be repatriated) keep their source
  home and sidecars intact and emit a warning naming the kept path.
- **Bookkeeping cleanup.** After `retireSessionHomes` removes a session's declared homes,
  `nativehome.Retire` removes only `environment.json`, `.launched`, the lease file, and the empty
  session directory, plus the session's sidecars under `.yolo/prism/sessions/<id>/`. Unknown siblings
  inside the session directory are never recursively deleted; they are retained with a warning.
- **Host staging stays separate.** Host-owned staging files and session liveness records remain
  host-owned and swept by `internal/macosuser/sessionfiles.go`; sandbox-owned session homes are
  retired only through the sandbox bootstrap inside the existing run-as boundary.

## Unverified on macOS

Synthetic Linux fixtures and the 2026-11-07 `seatbelt-self` binding check (`4b26d1dfc`) do not
cover native Seatbelt enforcement or real multi-provider agent descendants. The following checks
remain Mac-only manual measurement:

- **Seatbelt physical-path access:** verifying sandbox read/write to `~/.yolo-native-sessions/…` and
  shared symlink targets while host-owned staging remains read-only/denied.
- **Process census and detached children:** verifying `nativehome.AccountIdle` (`kern.proc.uid`)
  defers retirement while a detached child outlives its parent command, and retires the home on a
  subsequent launch once that child exits.
- **Crash and relaunch capture:** killing a session mid-flight and verifying that the next launch
  captures completed edits, retires the dead home, and leaves incomplete or stray homes intact.
- **Real multi-provider Pi sessions:** running two live Pi sessions on different providers in one
  workspace (plus a bare default-profile launch), confirming foreground and background/detached
  subagents inherit `PI_CODING_AGENT_DIR` and keep their own model scope/provider policy, `/login`
  and history stay shared, a user setting saved in session A reaches a later session through capture
  while session B's running config is unchanged, and an explicit `PI_CODING_AGENT_DIR` override
  warns without rewriting shared config.

## Why it's this way

- **Reuse the existing 16-hex session ID:** `internal/macosuser/sessionfiles.go` already mints a
  16-hex ID per native launch; reusing it avoids a second unrelated ID format or record migration.
- **Two retirement witnesses (lease + account census):** an inherited flock lease alone cannot prove
  detached descendants gone because a child can close extra file descriptors. Requiring both an
  idle-account `kern.proc.uid` census and a free lease with `.launched` guarantees conservative
  retention when any descendant may still be reading the home.
- **Separate `provision` and `launch` modes in `native-session-exec`:** provisioning runs declared
  programs before the main command starts; passing `launch=false` gives provisioning the same
  relocation without writing `.launched`, preventing a concurrent launch from retiring the home
  during the bootstrap-to-command interval.
- **Strict render-lock refusal on native boots:** failing to acquire `.session-render.lock` refuses
  capture and render instead of degrading to a warning, preventing concurrent native launches from
  interleaving capture and baseline writes.
- **No fallback to shared config:** if session-home construction, link safety, baseline creation, or
  `environment.json` publication fails, refusing the launch prevents silently reintroducing the
  cross-profile config collision.
- **Settled cross-backend contract:** per-session directories, shared symlinks, no `*.lock` links,
  later-session overlay capture, and unchanged profile selection come from
  [`per-session-profiles.md`'s decision ledger](../design/per-session-profiles.md#11-decision-ledger),
  authorized for native macOS adaptation on 2026-10-20.
