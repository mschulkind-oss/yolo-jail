---
title: "Plan: Claude's Keychain item as an MCP sign-in source at a Mac's yolo host"
date: 2026-11-12
status: accepted
stage: DECIDED
planning-actions: none
next: "Wire darwin Claude Keychain sources into host status reporting, then run the remaining live macOS verification checks and close out the design"
depends-on:
  - claude-keychain-at-host.md
tags: [plan, macos, keychain, claude, mcp, oauth, credentials, yolo-host]
summary: "Tree-grounded implementation plan for claude-keychain-at-host.md after the owner's 2026-12-07 rulings on OQ-KH1 (Option A: edit one mcpOAuth entry in Claude Code-credentials via /usr/bin/security under Claude's .storage-write.lock) and OQ-KH2 (Option C: fall back to security add-generic-password on argv above security -i's 4,032-byte stdin cap). Splits the work into five slices: the source-store interface and Keychain adapter (landed), daemon/status wiring (landed), darwin HostOnceSession and disclosure wiring (landed), darwin HostHeaderShare host-status source wiring (remaining), and Mac verification plus doc close-out."
---

# Plan: Claude's Keychain item as an MCP sign-in source at a Mac's `yolo host`

**Status:** 2026-12-16 (audited against `3846258a0`). Tasks `kh1` (`1fbc1e48e`), `kh2`
(`cfe51e652`), and `kh3` (`af2fc933c`) are built on trunk. **Remaining build slice (`kh3b`):**
`run.HostHeaderShare` (`internal/cli/run/mcpauthheader.go`) still populates `share.Sources` only
on Linux (`if hostHeaderGOOS == "linux"`), so `yolo mcp-auth status` on macOS
(`internal/cli/mcpauthstatus.go` via `mcpauthdaemon.ReadHostStatus`) cannot yet name Claude's
Keychain item per [§3.7](claude-keychain-at-host.md#37-what-done-looks-like) item 1.
**Remaining Mac verification (`kh4`):** run [W-KH1](claude-keychain-at-host.md#w-kh1) with host
Claude signed in to Slack, [W-KH2](claude-keychain-at-host.md#w-kh2) step 2 against the darwin
Claude binary to confirm its `.storage-write` lock guard is `launchOptions.diskless()`
([§3.9](claude-keychain-at-host.md#39-risks)), and
[§3.7](claude-keychain-at-host.md#37-what-done-looks-like) end-to-end on macOS.

**Design:** [`claude-keychain-at-host.md`](claude-keychain-at-host.md) (ruled
[`OQ-KH1`](claude-keychain-at-host.md#decision-ledger) Option A,
[`OQ-KH2`](claude-keychain-at-host.md#decision-ledger) Option C, and designer decisions
[KH-D1](claude-keychain-at-host.md#KH-D1)–[KH-D4](claude-keychain-at-host.md#KH-D4)).

**Precedence.** The design wins on behavior. The tree wins on cosmetic facts. This file is advice
and is the first thing to be wrong. Do not reopen
[`OQ-KH1`](claude-keychain-at-host.md#decision-ledger) Option A or
[`OQ-KH2`](claude-keychain-at-host.md#decision-ledger) Option C. **Stop and report, do not
commit**, when: a red test does not fail as the task predicts; a named file is dirty with someone
else's work; a named symbol is gone; the fix needs a file outside the task's fence; or a gate
fails outside the task's scope.

## Existing foundations: reuse, do not rebuild

| Area | Verified tree paths | What it provides |
| :--- | :--- | :--- |
| Host one-sign-in CLI entry | `internal/cli/hostmcponce.go` (`hostOnceSignIn`, `hostOnceGOOS`, `hostOnceStart`, `hostEnvironValue`) | Checks `config.InJail()`, `pack.Decl.MCPAuth`, `run.OnceServerNames`, `claudeview.SecureStorageEnv`, starts `run.HostOnceSession`, and prints the disclosure line |
| Host one-sign-in session | `internal/cli/run/mcpauthboundary.go` (`HostOnceSession`, `OnceSession`, `OnceSession.Stores`, `OnceSession.Start`, `onceTierGOOS`, `HostOnceJail`, `claudeKeychainIdentity`) | Single session poll loop via `mcpauthdaemon.ServeOnce` + final `mcpauthdaemon.BoundaryPass`, never a second poll loop ([KH-D1](claude-keychain-at-host.md#KH-D1)); derives Claude's Keychain storage dir, service, and account from the launched environment |
| Host header and status share | `internal/cli/run/mcpauthheader.go` (`HostHeaderShare`, `hostHeaderGOOS`), `internal/cli/mcpauthstatus.go` (`readMCPStatusHost`) | Composes the host `mcpauth.Share` for `yolo mcp-auth header` and `yolo mcp-auth status`; currently populates `share.Sources` only on Linux (`if hostHeaderGOOS == "linux"`) |
| File and Keychain source stores | `internal/mcpauth/source.go` (`SourceAdapter`, `SourceStore`, `SourceState`, `SourceSnapshot`), `internal/mcpauth/keychainsource.go` (`KeychainSourceStore`) | `proper-lockfile` directory lock (`Stale`, `Wait`, stale-lock cleanup, non-dir refusal), `SourceParsed` / `SourceAbsent` / `SourceMalformed` / `SourceUnsafe` / `SourceUnavailable` state machine, and `/usr/bin/security` read/write adapter |
| Broker adoption & refresh | `internal/mcpauth/once.go` (`OnceSource`, `OnceBroker.Pass`, `OnceBroker.Maintain`), `internal/mcpauth/share.go` (`Source`, `KeychainSource`, `Source.Validate`, `Source.SourceStore`) | Matching, adoption, refresh-token removal, single refresher, write-back, sign-out, and `Record.SourceDir` scoping |
| Daemon source wiring & status | `internal/mcpauthdaemon/once.go` (`onceSources`), `internal/mcpauthdaemon/managedstatus.go` (`ReadHostStatus`, `readOnceStatus`) | Constructs `mcpauth.OnceSource` from `Share.Sources` and reports each source's `DisplayPath()` in `yolo mcp-auth status` (`source_stores[].path`) |
| `security` exit-code mapping & read timeout | `internal/cli/run/hostkeychainenv.go` (`securityExitError`, `ErrHostKeychainItemNotFound`, `ErrHostKeychainNoDialog`, `hostKeychainSecurity`, `hostKeychainReadTimeout` = 2 min) | Exit codes 44, 36, 51, 128 and the 2-minute unlock-dialog bound quoted in [§3.3](claude-keychain-at-host.md#33-failure-paths) |
| Service-name hashing & fake `security` test pattern | `internal/claudesecurity/claudesecurity.go` (`ViewService`, `SecurityPath`), `internal/claudesecurity/claudesecurity_test.go` | `"Claude Code-credentials-" + sha256(norm.NFC(dir))[:8 hex]` and injectable command-runner tests that run on Linux |

## Map and fences

| Task | Seat | Paths | Scope |
| :--- | :--- | :--- | :--- |
| `kh1` *(built `1fbc1e48e`)* | `build` | `internal/mcpauth/source.go`, `internal/mcpauth/keychainsource.go`, `internal/mcpauth/keychainsource_test.go`, `internal/mcpauth/once.go`, `internal/mcpauth/share.go` | Extract `SourceAdapter` interface (`Snapshot`, `Read`, `Update`, `SourceID`, `DisplayPath`) satisfied by `SourceStore` and `KeychainSourceStore`; add optional Keychain descriptor fields to `mcpauth.Source` and `Source.Validate()`; implement `/usr/bin/security` read/write, `proper-lockfile` lock reuse, 4,032-byte stdin cap + [`OQ-KH2`](claude-keychain-at-host.md#decision-ledger) Option C argv fallback, `KH-D2` exit-code classification, `KH-D3` re-read-under-lock, and session-sticky `SourceUnavailable` cutoff |
| `kh2` *(built `cfe51e652`)* | `build` | `internal/mcpauthdaemon/once.go`, `internal/mcpauthdaemon/managedstatus.go`, `internal/mcpauthdaemon/once_test.go` | Switch `onceSources()` and `managedstatus.go` from concrete `SourceStore.Dir`/`File` field reads to `SourceAdapter.SourceID()`/`DisplayPath()` so Keychain sources flow through `ServeOnce`, `BoundaryPass`, and `yolo mcp-auth status` without special cases |
| `kh3` *(built `af2fc933c`)* | `build` | `internal/cli/run/mcpauthboundary.go`, `internal/cli/hostmcponce.go`, `internal/cli/hostmcponce_test.go` | Derive Claude's Keychain service/account/storage dir from the launched Claude's environment; check `claudeview.SecureStorageEnv` before the darwin Keychain branch; probe once at session start (2-min bound) and disable for the session on `SourceUnavailable` with [§3.3](claude-keychain-at-host.md#33-failure-paths)'s line; format `OnceSession.Stores()` and emit [§3.5](claude-keychain-at-host.md#35-disclosure)'s start line for Claude on darwin while keeping non-Claude agents unsupported |
| `kh3b` *(remaining)* | `build` | `internal/mcpauth/keychainsource.go`, `internal/cli/run/mcpauthheader.go`, `internal/cli/run/mcpauthhost_test.go`, `internal/cli/mcpauth_test.go` | Expose a Keychain security-runner test seam in `internal/mcpauth/keychainsource.go` (for `KeychainSourceStore` instances constructed with `RunSecurity == nil`), and populate darwin Claude's Keychain `mcpauth.Source` in `HostHeaderShare` (when `hostHeaderGOOS == "darwin"`, the `claude` pack is selected, and `claudeview.SecureStorageEnv` is unset) reusing `claudeKeychainIdentity`, so `yolo mcp-auth status` (`readMCPStatusHost` -> `mcpauthdaemon.ReadHostStatus`) names `Claude Code in your login keychain (<service>)` in `source_stores[].path` per [§3.7](claude-keychain-at-host.md#37-what-done-looks-like) item 1 |
| `kh4` *(remaining)* | `verify` | `docs/design/claude-keychain-at-host.md`, `docs/design/claude-keychain-at-host-plan.md` | Run combined verification across `mcpauth`, `mcpauthdaemon`, `cli/run`, and `cli`; record Mac checks [W-KH1](claude-keychain-at-host.md#w-kh1) (with Slack signed in), [W-KH2](claude-keychain-at-host.md#w-kh2) step 2, and [§3.7](claude-keychain-at-host.md#37-what-done-looks-like); update Decision Ledger `Built` column and advance both docs to `stage: BUILT` |

## Traps

- **Credential view must be checked before the darwin Keychain branch.** Under the opt-in
  credential view (`CLAUDE_SECURESTORAGE_CONFIG_DIR` set by `hostclaudeview.go`, CL-D27), host
  Claude's store is a file, not the Keychain, and the one-sign-in tier stays off
  ([§1](claude-keychain-at-host.md#1-scope), [§3.4](claude-keychain-at-host.md#34-what-yolo-never-does)).
  Task `kh3` reordered `internal/cli/hostmcponce.go` so `claudeview.SecureStorageEnv` wins before
  the darwin branch; Task `kh3b` must enforce the same guard in `HostHeaderShare` so a darwin
  credential-view environment does not attach Claude's Keychain item as a source.
- **`HostHeaderShare` must stay strictly read-only.** `HostHeaderShare` is shared by
  `yolo mcp-auth header` (`internal/cli/mcpauth.go`), `yolo mcp-auth status`
  (`internal/cli/mcpauthstatus.go`), and `internal/cli/run/managedmcpsignin.go`. `HostHeader`
  never opens `share.Sources`, and `mcpauthdaemon.ReadHostStatus` calls only unlocked
  `source.Store.Snapshot()` (no lock, no adoption, no write-back). Task `kh3b` must never trigger
  writes or take `.storage-write.lock` from `HostHeaderShare`.
- **NFC normalization on `CLAUDE_CONFIG_DIR`.** `claudesecurity.ViewService` applies `norm.NFC` to
  the directory path before hashing. Verify against Claude's bundle (`GOe` vs `je()`) whether
  `CLAUDE_CONFIG_DIR` is NFC-normalized the same way as `CLAUDE_SECURESTORAGE_CONFIG_DIR` before
  reusing `ViewService` for both.
- **Measure the exact `security -i` line bytes, newline included.** `W-KH3` proved `security -i`
  cuts at 4,095 characters and **silently stores truncated bytes** while exiting 1. Check
  `len(cmdLine) <= 4032` (newline included) *before* spawning `security -i` ([KH-D4](claude-keychain-at-host.md#KH-D4)).
  Above 4,032 bytes, invoke `security add-generic-password -U -a <account> -s <service> -X <hex>`
  directly on argv ([`OQ-KH2`](claude-keychain-at-host.md#decision-ledger) Option C); never send an
  over-cap line to `security -i`.
- **Never pass `-U` without re-reading under the lock.** `add-generic-password -U` creates a new
  item if the item disappeared between the unlocked `Snapshot()` and `Update()`. Re-read inside
  `<storageDir>/.storage-write.lock` and abort without writing if exit 44 (`SourceAbsent`) is
  observed ([KH-D3](claude-keychain-at-host.md#KH-D3)).
- **Do not keep prompting on a locked or headless Keychain.** When the first read returns
  `SourceUnavailable` (exit 36, 51, 128, timeout, or other non-44 error), stop reading the
  Keychain for the rest of the session ([KH-D2](claude-keychain-at-host.md#KH-D2),
  [§3.3](claude-keychain-at-host.md#33-failure-paths)) so macOS does not raise an unlock dialog
  every 30 seconds.
- **`source_dir` must never collide with a directory path.** Encode the Keychain item's
  `SourceID()` with a non-path prefix (for example `keychain:<service>/<account>`) so a jail's
  bridge file or `~/.claude` directory never matches it (`Record.SourceDir`,
  [ID-18](mcp-auth-sharing-plan.md#id-18)).
- **Stderr of `/usr/bin/security` is always discarded.** Match `hostkeychainenv.go`: never log or
  forward `security`'s stderr or stdout in errors or audit lines.
- **Only Claude's pack on darwin.** Non-Claude packs (e.g. Copilot) declare no Keychain MCP store
  here and stay `unsupported` on macOS ([§1](claude-keychain-at-host.md#1-scope),
  [§3.4](claude-keychain-at-host.md#34-what-yolo-never-does)).

## Tasks

### Task kh1: Extract `SourceAdapter` and implement `KeychainSourceStore`

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Creates:** `internal/mcpauth/keychainsource.go`, `internal/mcpauth/keychainsource_test.go`
- **Verify:** `go test -short -timeout 60s ./internal/mcpauth`
- **Criteria:**
  - **c1:** `internal/mcpauth/source.go` defines `SourceAdapter` (`Snapshot() SourceSnapshot`, `Read() (map[string]json.RawMessage, bool, error)`, `Update(func(map[string]json.RawMessage) (bool, error)) error`, `SourceID() string`, `DisplayPath() string`); `SourceStore` implements `SourceID()` (`s.Dir`) and `DisplayPath()` (`filepath.Join(s.Dir, s.File)`); and `OnceSource.Store` in `internal/mcpauth/once.go` uses `SourceAdapter` (replacing `src.Store.Dir` with `src.Store.SourceID()`).
  - **c2:** `mcpauth.Source` and `Source.Validate()` in `internal/mcpauth/share.go` support an optional Keychain source descriptor (`Dir` absolute and clean for the lock directory, `LockDir` valid leaf, non-empty `Service` and `Account`, valid `Decl`), and `Source.SourceStore(wait)` returns `*KeychainSourceStore` when configured.
  - **c3:** `internal/mcpauth/keychainsource.go` implements `KeychainSourceStore`: reuses `SourceStore`'s `proper-lockfile` locking on `Dir`/`LockDir`; reads via `/usr/bin/security find-generic-password -a <account> -s <service> -w` with stdout only, stderr discarded, and a 2-minute timeout; classifies exit codes per [§3.2](claude-keychain-at-host.md#32-reads-outcomes-and-sign-out) (`0`+JSON -> `SourceParsed`, `0`+bad JSON/entries -> `SourceMalformed`, `44` -> `SourceAbsent`, `36`/`51`/`128`/timeout/other -> `SourceUnavailable`); latches `SourceUnavailable` for the store instance so polling stops re-invoking `security`; and in `Update` acquires `.storage-write.lock`, re-reads under the lock (aborting without writing on `SourceAbsent` / `SourceMalformed` / `SourceUnavailable`), preserves every non-`mcpOAuth` top-level key byte-for-byte, and writes via `security -i` stdin when `len(cmdLine) <= 4032` (newline included) or via `security add-generic-password -U -a <account> -s <service> -X <hex>` on argv when `len(cmdLine) > 4032` ([`OQ-KH2`](claude-keychain-at-host.md#decision-ledger) Option C).
  - **c4:** `internal/mcpauth/keychainsource_test.go` uses an injectable `security` runner (runs on Linux) covering exit-code classification, session-sticky `SourceUnavailable` cutoff, `Update` under lock preserving `claudeAiOauth`, absent-on-re-read refusal (never recreates deleted item), the exact 4,032-byte stdin vs 4,033-byte argv fallback boundary, and lock contention / stale-lock recovery.

### Task kh2: Wire `SourceAdapter` through `mcpauthdaemon` and status output

- **Seat:** build
- **After:** kh1
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 60s ./internal/mcpauthdaemon`
- **Criteria:**
  - **c1:** `internal/mcpauthdaemon/once.go` (`onceSources`) and `internal/mcpauthdaemon/managedstatus.go` use `SourceAdapter.SourceID()` and `SourceAdapter.DisplayPath()` rather than concrete `SourceStore.Dir` / `SourceStore.File` field reads.
  - **c2:** `internal/mcpauthdaemon/once_test.go` adds a test proving a `Share` with a Keychain-backed `Source` adopts a sign-in, strips `refreshToken`, records the non-path `SourceDir`, and surfaces the Keychain item label in status output.

### Task kh3: Wire darwin `yolo host` Keychain session, probe, and disclosure

- **Seat:** build
- **After:** kh1, kh2
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 60s ./internal/cli/run ./internal/cli`
- **Criteria:**
  - **c1:** `HostOnceSession` in `internal/cli/run/mcpauthboundary.go` accepts the launched program's `environ []string`; on darwin (`onceTierGOOS == "darwin"`) for Claude's pack, derives `storageDir` (`CLAUDE_SECURESTORAGE_CONFIG_DIR` -> `CLAUDE_CONFIG_DIR` -> the user's default `.claude` directory under `$HOME`), `service` (`Claude Code-credentials` when neither env var is set, else `Claude Code-credentials-<8 hex>`), and `account` (`$USER` if matching `^[a-zA-Z0-9._-]+$`, else `claude-code-user`), runs the initial read probe (2-min bound), returns a typed error on `SourceUnavailable` so no 30-second poll starts, and formats `OnceSession.Stores()` as `Claude Code in your login keychain (<service>)`.
  - **c2:** `internal/cli/hostmcponce.go` checks `claudeview.SecureStorageEnv` before the darwin Keychain branch, starts the darwin Keychain session for Claude, prints [§3.5](claude-keychain-at-host.md#35-disclosure)'s start line or [§3.3](claude-keychain-at-host.md#33-failure-paths)'s locked/unavailable session-off line, and keeps non-Claude packs on darwin on the existing unsupported line.
  - **c3:** `internal/cli/hostmcponce_test.go` adds caller-driven tests (with `hostOnceGOOS = "darwin"` and an injectable Keychain probe/runner) covering default env, custom `CLAUDE_CONFIG_DIR`, invalid `$USER` fallback, credential view precedence on darwin (never probes Keychain), initial `SourceUnavailable` (prints [§3.3](claude-keychain-at-host.md#33-failure-paths) line, returns `nil` session), and initial `SourceParsed`/`SourceAbsent` (starts session and prints [§3.5](claude-keychain-at-host.md#35-disclosure) line).

### Task kh3b: Wire darwin Claude Keychain source into `HostHeaderShare` and host status

- **Seat:** build
- **After:** kh1, kh2, kh3
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 60s ./internal/mcpauth ./internal/mcpauthdaemon ./internal/cli/run ./internal/cli`
- **Criteria:**
  - **c1:** `HostHeaderShare` in `internal/cli/run/mcpauthheader.go` populates Claude's darwin Keychain `mcpauth.Source` when `hostHeaderGOOS == "darwin"`, the `claude` pack is in `packs`, and `claudeview.SecureStorageEnv` is unset, reusing `claudeKeychainIdentity(os.Environ(), home)` from `internal/cli/run/mcpauthboundary.go`, keeping non-Claude packs without a darwin source, and keeping `HostHeader` strictly read-only.
  - **c2:** On darwin (`hostHeaderGOOS = "darwin"`), `readMCPStatusHost` (`internal/cli/mcpauthstatus.go`) -> `run.HostHeaderShare` -> `mcpauthdaemon.ReadHostStatus` surfaces `"Claude Code in your login keychain (<service>)"` in `source_stores[].path` for a `sign_in = "once"` server, and skips the Keychain source when `claudeview.SecureStorageEnv` is set.
  - **c3:** `internal/mcpauth/keychainsource.go` exposes a Keychain security-runner test seam used when `KeychainSourceStore.RunSecurity == nil` (defaulting to `defaultRunKeychainSecurity`), and caller-driven tests in `internal/cli/run/mcpauthhost_test.go` (and `internal/cli/mcpauth_test.go` if covering `readMCPStatusHost`) override that seam with `t.Cleanup` and `hostHeaderGOOS = "darwin"` to cover `HostHeaderShare` + `mcpauthdaemon.ReadHostStatus` naming the Keychain item, credential-view exclusion, and non-Claude pack exclusion without invoking real `/usr/bin/security`.

### Task kh4: Verify combined packages, record Mac checks, and advance to `stage: BUILT`

- **Seat:** verify
- **After:** kh1, kh2, kh3, kh3b
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 120s ./internal/mcpauth ./internal/mcpauthdaemon ./internal/cli/run ./internal/cli`
- **Criteria:**
  - **c1:** `go test -short -timeout 120s ./internal/mcpauth ./internal/mcpauthdaemon ./internal/cli/run ./internal/cli` passes cleanly with `kh1`, `kh2`, `kh3`, and `kh3b` combined.
  - **c2:** On a Mac, [W-KH1](claude-keychain-at-host.md#w-kh1) (with host Claude signed in to Slack), [W-KH2](claude-keychain-at-host.md#w-kh2) step 2 (darwin Claude binary), and [§3.7](claude-keychain-at-host.md#37-what-done-looks-like) are verified and recorded in [`claude-keychain-at-host.md`](claude-keychain-at-host.md).
  - **c3:** Both [`claude-keychain-at-host.md`](claude-keychain-at-host.md) and this plan are updated to `stage: BUILT` with commit and test evidence, and the Decision Ledger `Built` column is updated.
