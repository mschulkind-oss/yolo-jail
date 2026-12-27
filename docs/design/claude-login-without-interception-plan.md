---
title: "Plan: Claude login without interception (step 5 deletion after measures)"
date: 2026-12-08
status: accepted
stage: DECIDED
planning-actions: none
next: "Rule OQ-CL3 in claude-login-without-interception.md; unless Option B waives the OQ-CL1 gate, also record passing remaining measures (Linux Parts A to C and M5, the unmeasured H4 host-session `/logout` half, and Part D's day on a real rootless host) in docs/plans/runbooks/claude-credential-view-measures.md (Option C flips Podman's default first without authorizing Step 5) before executing Tasks t1 to t4, including OQ-CI1's default `yolo host -- claude` cutover"
depends-on:
  - claude-login-without-interception.md#OQ-CL3
tags: [plan, credentials, oauth, claude, broker, interception, notches, network, macos-user]
summary: "Tree-grounded hand-off for the remaining unbuilt work of claude-login-without-interception.md: step 5 (CL-D7 deletion of interception, the temporary switch, and CL-D22's jail bridge, plus OQ-CI1's default `yolo host -- claude` cutover), gated on OQ-CL3 and on the owner completing step 1's Linux measures, the remaining H4 host-session /logout, and Part D's rootless-host day (unless OQ-CL3 Option B waives that gate). Steps 2 to 4, the bridge, the opt-in host-notch view, and the Mac lab follow-ups are already built at d4170e8d1."
---

# Plan: Claude login without interception ([CL-D7](claude-login-without-interception.md#CL-D7))

**Design:** [`claude-login-without-interception.md`](claude-login-without-interception.md)
([`OQ-CL1`](claude-login-without-interception.md#11-decision-ledger), [`OQ-CL2`](claude-login-without-interception.md#11-decision-ledger), and `CL-D1`–`CL-D29` settled; [`OQ-CL3`](claude-login-without-interception.md#OQ-CL3) open for the Step 5 runbook-measures gate). Precedence: the
design wins on behavior; the current tree wins on facts; this plan is implementation advice and is
the first thing to be wrong. Audited against `d4170e8d1` on 2026-12-08; the readers of the switch,
the terminator package and the interception keys were searched again at `40079e9e7` on 2026-12-26,
which added tree facts 9 to 12; every symbol, key and hook the tasks remove was searched for once
more at `110cd403c` on 2026-12-26, tests included, which added facts 13 to 15 and widened the Scope
lists. Those searches read references; no trial deletion was built.

---

## Where the build stands

- **Built — the bridge (`CL-D22`–`CL-D26`, `CL-D29`):** `CLAUDE_SECURESTORAGE_CONFIG_DIR`
  pointing at `.claude-shared-credentials` (`internal/cli/run/claudesecurestorage.go`), locked
  read-modify-write of the shared file under `.storage-write.lock` (`internal/oauthbroker/store.go`),
  five-key account sign-out (`internal/oauthbroker/views.go`, `store.go`), and broken shared-file
  launch disclosure / once-per-change broker logging (`internal/cli/run/sharedclaudelogin.go`,
  `internal/oauthbroker/selfcheck.go`).
- **Built — steps 2 to 4 (`CL-D1`–`CL-D6`, `CL-D8`–`CL-D21`):** canonical store migration and dual
  write (`internal/oauthbroker/store.go`), confined per-workspace view writer (`internal/claudeview/claudeview.go`,
  `internal/oauthbroker/views.go`), temporary switch `YOLO_CLAUDE_CREDENTIAL_VIEW` off by default
  (`internal/claudeview/claudeview.go`, `internal/cli/run/claudecredentialview.go`), view-off
  registration retirement (`internal/oauthbroker/viewretirement.go`), `/login` enrollment adoption
  and per-workspace `/logout` (`internal/oauthbroker/views.go`), `yolo claude-auth` host verbs
  (`internal/cli/claudeauth.go`, `internal/oauthbroker/hostverbs.go`), nested relay, 30-minute
  background refresh lead (`internal/oauthbroker/refresh.go`), and launch catch-up
  (`internal/cli/run/claudelogincatchup.go`).
- **Built — host-notch view (`CL-D27`, amended by `HD-D23`, plus `ULS-D2`):** `hostClaudeView`
  (`internal/cli/hostclaudeview.go`) starts a per-launch broker (`--end-with-pid`) and writes a
  managed view in `<state dir>/host-agents/<pack>` when `YOLO_CLAUDE_CREDENTIAL_VIEW=1` or
  `host_shared_credentials = true` (user-scope, default false). That opt-in is the measuring
  path; [`OQ-CI1`](claude-login-without-interception.md#11-decision-ledger) makes this view the
  default for `yolo host -- claude` in Step 5. `CL-D28`'s `ensureHostViewBroker` was already
  retired by `HD-D23`; the broker's tick still writes the mark (`markHostViewsKept`), but no launch
  reads it (`HostViewsKeptBy` has only test callers), both in `internal/oauthbroker/views.go`.
- **Built and natively confirmed on macOS (2026-10-29):** the Mac lab follow-ups
  ([`mac-claude-lab-followups-plan.md`](mac-claude-lab-followups-plan.md)): `CLAUDE_CODE_TMPDIR`
  alignment, scoped Darwin `security` adapter (`internal/claudesecurity/`,
  `internal/entrypoint/claudesecurity.go`, `internal/cli/hostclaudeview.go`), and Darwin
  removed-view `/logout` handling.
- **Blocking external prerequisite (Step 1 — owner-only, NOT an automated task):**
  [`claude-credential-view-measures.md`](../plans/runbooks/claude-credential-view-measures.md)
  Parts A to C (M1–M10 on Linux), M5 enrollment, the unmeasured host-session `/logout` half of
  H4, and Part D's day on a real rootless Linux host have not run yet (`Results` table is empty).
  Because automated tests may never start Claude
  interactively or make API calls ([`AGENTS.md`](../../AGENTS.md#testing--workflow)), Step 1 is an
  owner-executed gate under [`OQ-CL1`](claude-login-without-interception.md#11-decision-ledger).
  **Do not start Tasks `t1`–`t4` until the owner rules
  [`OQ-CL3`](claude-login-without-interception.md#OQ-CL3) and either records passing Linux
  measures (Parts A to C and M5), the remaining H4 host-session `/logout`, and Part D's
  rootless-host day (required under Option A and Option C) or explicitly waives that gate
  (Option B).**

---

## Tree facts the design did not have

1. **`state_files` must STAY in the loophole manifest schema.** Although
   [`CL-D7`](claude-login-without-interception.md#CL-D7) (2026-09-28) listed `state_files` among
   the keys to delete, three other shipped loopholes now rely on
   `state_files = [".mount-sentinel"]` via `internal/loopholes/mountsentinel.go` so their host
   credential state directories are never bind-mounted into jails:
   `packs/codex-auth/loopholes/openai-auth-broker/loophole.toml`,
   `packs/aws-auth/loopholes/aws-auth/loophole.toml`, and
   `packs/copilot-auth/loopholes/copilot-auth-broker/loophole.toml`. Remove `state_files` from
   `packs/claude-auth/loopholes/claude-oauth-broker/loophole.toml` (with `jail_daemon` gone,
   nothing mounts its state dir), and **keep** `state_files` and `mountsentinel.go` in
   `internal/loopholedecl/` and `internal/loopholes/`. Only `intercepts`, `broker_ip`, and
   `ca_cert` are interception-only schema keys to remove.
2. **The `shared_credentials` hook engine stays in `internal/entrypoint/`.** `packs/pi/pack.toml`,
   `packs/muse-code/pack.toml`, and `packs/agy/pack.toml` all use `hook = "shared_credentials"`.
   Remove only `packs/claude/pack.toml`'s `shared_credentials` hook and its machine-scope
   `.claude-shared-credentials` `[[state]]` entry ([`CL-D2`](claude-login-without-interception.md#CL-D2)).
3. **Pack `[[intercept]]` command-forwarding shims are unrelated.** `packdecl.KindIntercept`,
   `internal/packload/intercepts.go`, and `internal/entrypoint/interceptshims.go` implement
   boundary-broker command shims (`BB-D67`), not loophole TLS interception. Do not touch them.
4. **Four call sites currently recognize Claude's pack via its `shared_credentials` hook.**
   `internal/cli/hostclaudeview.go`, `internal/cli/hostcredview.go`,
   `internal/cli/check/section_hostsharedcreds.go` (all three through
   `run.ClaudeSharedCredentialDir`, `internal/cli/run/hostexports.go`), and
   `internal/entrypoint/claudesecurity.go` (`claudeCredentialViewAgent`) all check for a
   `shared_credentials` hook targeting `.claude/.credentials.json`. When `packs/claude/pack.toml`
   drops that hook in Task `t1`, those four call sites must switch to a pack-declared signal that
   does not hardcode an agent name in core (e.g., the pack's `claude-oauth-broker` capability /
   `mcp_auth` store or a generic brokered-view declaration, preserving `AGENTS.md`: *"Core does
   not know what an agent is"*).
5. **Step 5 completes `CL-D27`'s host cutover ([`OQ-CI1`](claude-login-without-interception.md#11-decision-ledger)).**
   `internal/cli/hostclaudeview.go` already supports
   `config.HostSharedCredentialsEnabled()` (user-scope, default false) alongside
   `YOLO_CLAUDE_CREDENTIAL_VIEW=1`. Removing `YOLO_CLAUDE_CREDENTIAL_VIEW` must not leave Claude
   behind an opt-in: [`OQ-CI1`](claude-login-without-interception.md#11-decision-ledger) rules
   that a `yolo host -- claude` started by yolo joins the machine login through the managed view by
   default, while a host Claude yolo did not start keeps its own `~/.claude`. Preserve
   `host_shared_credentials`'s opt-in behavior for other host credential views, and keep
   `claudeview.SecureStorageEnv` (`CLAUDE_SECURESTORAGE_CONFIG_DIR`) for `hostClaudeView` even
   after deleting the jail bridge.
6. **`EnsureCAAndLeaf` currently creates `BrokerDir()`.** Both `internal/oauthbroker/refresh.go`
   and `internal/cli/run/claudelogincatchup.go` rely on `EnsureCAAndLeaf` having created
   `BrokerDir()` before `refresh.lock` is opened. When `EnsureCAAndLeaf` is deleted in Task `t2`,
   `oauthbroker.Main` and `withRefreshLock` (or `ConfigureStore`) must `os.MkdirAll(BrokerDir(), 0o700)`
   directly.
7. **`internal/entrypoint/catrust.go` stays for host/user CA trust.** Only loophole `ca_cert`
   mounts and their feed into `NODE_EXTRA_CA_CERTS` / the jail trust bundle are removed; host CA
   trust (`hostcatrust.go`, `share_host_ca_trust`, user `NODE_EXTRA_CA_CERTS`) stays intact.
8. **`packs/claude/pack.toml`'s `[[mcp_auth]]` already targets `.claude/.credentials.json`** with
   `.claude/.storage-write.lock`, which matches the per-workspace credential view directly.
9. **The usage command and the broker import the terminator package.** `yolo internal claude-usage`
   (`internal/cli/claudeusage.go`) dials the broker with `oauthterminator.AskHostBroker` and
   `oauthterminator.BrokerEndpointEnv`, and `internal/oauthbroker/refresh.go` and `handler.go`
   import the package too. The usage command is not interception and must keep working, so Task `t2`
   moves that client, the endpoint name and `CallerUnauthenticated` to a package that survives
   before it deletes `internal/oauthterminator/`. The jail still gets
   `YOLO_SERVICE_CLAUDE_OAUTH_BROKER_ENDPOINT`, because `host_daemon` publishes it.
10. **Both deploy recipes run `--init-ca`.** The `Justfile`'s `_host-state` recipe primes the
    broker's state with `internal daemon claude-oauth-broker --init-ca`, and
    `internal/execx/launchername_test.go` runs the same command. Task `t2` must remove that call with the flag,
    or a deploy fails after the deletion.
11. **The switch has readers outside the launch path.** `yolo check`
    (`internal/cli/check/sections_loopholes.go`) and `HostServiceAdmittedOn`
    (`internal/cli/run/loopholesruntime.go`) decide admission from it, `WithCredentialView`
    (`internal/loopholes/discover.go`, called from `assemble_parts.go` and `packservices.go`)
    drops the terminator by it, and `internal/cli/run/claudesecurity.go`, `unknownlaunchenv.go` and
    `internal/cli/hostmcponce.go` name it. All of them stop reading the switch in Task `t1`.
    `WithCredentialView` itself stays until Task `t3`: fed by whether the broker loophole is active,
    it is what keeps the terminator out of the jail (`internal/loopholes/runtime.go`) while the
    manifest still declares it. Deleting it in `t1` would start the terminator again.
12. **The host cutover changes MCP sign-in capture.** `hostOnceSignIn` skips capturing host
    Claude's own MCP sign-ins when `CLAUDE_SECURESTORAGE_CONFIG_DIR` is set, and its message tells
    the user to launch without the switch. After Task `t1` every managed-view launch takes that
    branch ([the design's costs](claude-login-without-interception.md#6-costs-and-risks)), so the
    message must stop naming a switch that no longer exists.
13. **`cert.go` defines helpers that outlive it.** `BrokerDir` has callers in `internal/cli/` and
    `integration/`, and `isFile` and `writeFileAtomic` serve `selfcheck.go`, `views.go` and
    `usage.go`. Task `t2` moves all three to a surviving file in `internal/oauthbroker/` before
    it deletes `cert.go`.
14. **The shipped broker manifest is compared with a frozen fixture.**
    `internal/loopholedecl/shippedtoml_test.go` requires `loophole.toml` to equal
    `testdata/legacy-shipped/claude-auth__claude-oauth-broker.json`, and
    `internal/packmigrate/loophole_test.go` migrates the same fixture. Keep the fixture frozen:
    Task `t2` names the removed keys as the intended difference in the first test, as that test
    already does for the github broker. Task `t3` removes the three retired keys from the decoded
    fixture inside both tests, because the framework no longer knows them.
15. **Tasks `t1` and `t2` both change the launch narrative.** `internal/cli/run/testdata/launch_cold.*`
    and `launch_warm.*` print the broker's jail daemon, which leaves the jail in `t1` when the view
    is on for every launch, and its `ca:` and `intercept:` claims, which come from the shipped
    `loophole.toml` that `t2` edits. Each task updates only the lines it changes.

---

## Map of seams

| Seam | Paths |
| :--- | :--- |
| View switch & jail bridge removal (`t1`) | `internal/claudeview/claudeview.go`, `internal/cli/run/claudecredentialview.go`, `internal/cli/run/claudesecurestorage.go`, `internal/cli/run/sharedclaudelogin.go`, `internal/entrypoint/packhooks.go`, `internal/entrypoint/darwinhomelayout.go`, `internal/entrypoint/claudesecurity.go`, `internal/macosuser/runplan.go`, `internal/cli/hostclaudeview.go`, `internal/cli/hostcredview.go`, `internal/cli/hostmcponce.go`, `internal/cli/check/` (`sections_loopholes.go`, `section_hostsharedcreds.go`), `internal/cli/run/` (`loopholesruntime.go`, `packservices.go`, `claudesecurity.go`, `unknownlaunchenv.go`, `hostexports.go`), `internal/loopholes/discover.go`, `internal/oauthbroker/viewretirement.go`, `packs/claude/pack.toml` |
| Terminator, CA & broker cleanup (`t2`) | `internal/oauthterminator/`, `cmd/yolo-jaild/main.go`, `internal/cli/claudeusage.go`, `internal/storage/ensure.go`, `Justfile`, `internal/oauthbroker/cert.go`, `internal/oauthbroker/oauthbrokercmd.go`, `internal/oauthbroker/handler.go`, `internal/oauthbroker/store.go`, `internal/oauthbroker/views.go`, `internal/oauthbroker/selfcheck.go`, `internal/cli/run/brokercerts.go`, `internal/cli/run/testdata/launch_*.txt`, `packs/claude-auth/loopholes/claude-oauth-broker/loophole.toml` |
| Loophole interception schema removal (`t3`) | `internal/loopholedecl/` (`keys.go`, `loopholedecl.go`, `packshipped.go`, `enums.go`), `internal/loopholes/` (`loopholes.go`, `load.go`, `runtime.go`, `guestrun.go`, `loopholescmd.go`, `jsonreport.go`, `discover.go`, `schema.go`), `internal/packload/loopholesource.go`, `internal/launchservice/doorways.go`, `internal/cli/run/keeperlivespawn.go` |
| Documentation & graduation (`t4`) | `docs/design/claude-login-without-interception.md`, `docs/plans/notch-convergence.md`, `docs/reference/claude-oauth-interposition.md`, `docs/reference/agent-credentials.md`, `packs/claude-auth/loopholes/claude-oauth-broker/README.md`, `userguide/` |

---

## Traps and gates common to every task

- **Call-site rule:** every new or updated test must fail if the production call site is deleted
  ([`AGENTS.md`](../../AGENTS.md#testing--workflow)).
- **Tri-state liveness for retirement:** retiring the legacy `.claude-shared-credentials` dual
  write (`CL-D2`) must never treat "could not query the container runtime" as "no container runs"
  ([`AGENTS.md`](../../AGENTS.md#architecture--silent-failure-traps)).
- **Event-driven tests:** no sleeps or elapsed-time bounds as pass conditions; no test may invoke
  `claude` interactively or make network calls.
- **Scope includes the tests a deletion breaks:** each task's Scope names the affected files found by
  a reference search at `110cd403c`, and also covers any other `_test.go` file that stops compiling
  or fails only because it uses a symbol, manifest key or behavior that task's criteria remove.
  Rewrite such a test to the new behavior, or delete it if its whole subject is gone; never relax
  it. A failure for any other reason, or a further non-test file, is a stop condition. Run
  `go vet ./...`, which compiles every test package, straight after the deletions to list them.
- **Temp-dir hygiene:** use `t.TempDir()`, `testtmp.ChildEnv`, and `testtmp.ShortDir()` so
  `scripts/tmp-leak-gate.py` stays green.
- **Nested-jail blindness:** a nested jail forces `--net=host` and `--userns=host` and cannot
  verify rootless host behavior; report `podman info --format '{{.Host.RootlessNetworkCmd}}'` or
  `'{{.Host.Security.Rootless}}'` with any live host claim.
- **Completion census:** if any test changes which files outside its package it reads, rerun
  `python3 scripts/completion-census.py` and commit its output.
- **Landing gate:** per-task targeted `go test -short -timeout 600s <packages>`; full
  `just check-ci` and targeted `./integration` tests run once at landing.

---

## Tasks

> **Prerequisite gates (two distinct checks):** Tasks `t1`–`t4` implement Step 5 (`CL-D7`) and
> require **both** (1) an owner ruling on
> [`OQ-CL3`](claude-login-without-interception.md#OQ-CL3) and (2) the outside execution condition
> required by [`OQ-CL1`](claude-login-without-interception.md#11-decision-ledger) — passing
> Step 1's Linux measures (Parts A to C and M5), the remaining H4 host-session `/logout`, and
> Part D's day on a real rootless Linux host recorded in
> [`claude-credential-view-measures.md`](../plans/runbooks/claude-credential-view-measures.md) —
> unless [`OQ-CL3`](claude-login-without-interception.md#OQ-CL3) Option B explicitly waives that
> condition. Ruling Option A leaves the execution condition active; ruling Option C authorizes
> only an interim `claudeview.DefaultOn` flip for `"podman"` behind
> `YOLO_CLAUDE_CREDENTIAL_VIEW=0` and does **not** authorize running `t1`–`t4` before those
> remaining measures pass.
>
> **Atomicity is at Step 5's release boundary, not Task `t1`'s scope:** `t1` removes the temporary
> switch and jail bridge and makes the managed host view the default, but does not remove
> interception. Tasks `t2` and `t3` remove interception. Keep the three commits separate for
> buildability, but do not cut a release after `t1`: Step 5 ships only when the host-view cutover
> and interception removal land together.

### Task t1: Remove the temporary switch and the jail bridge, and make the managed host view the default ([CL-D2](claude-login-without-interception.md#CL-D2), [CL-D10](claude-login-without-interception.md#CL-D10), [CL-D22](claude-login-without-interception.md#CL-D22), [`OQ-CI1`](../reference/claude-oauth-interposition.md#OQ-CI1))

- **After:** none
- **Seat:** build
- **Waits on questions:**
  - [`docs/design/claude-login-without-interception.md#OQ-CL3`](claude-login-without-interception.md#OQ-CL3) — owner ruling on whether to keep the [`OQ-CL1`](claude-login-without-interception.md#11-decision-ledger) remaining-measures gate (Option A), waive it (Option B), or ship an interim `"podman"` default flip first (Option C, which does not authorize Step 5).
- **Conditions:**
  - `claude-credential-view-linux-measures` — passing remaining runbook measures (Linux Parts A to C + M5 + H4 host-session `/logout` + Part D's day on a real rootless Linux host) recorded in [`claude-credential-view-measures.md`](../plans/runbooks/claude-credential-view-measures.md) per [`OQ-CL1`](claude-login-without-interception.md#11-decision-ledger) (stays active under [`OQ-CL3`](claude-login-without-interception.md#OQ-CL3) Option A or Option C and is cleared only by passing results or Option B waiver).
- **Scope:** `internal/claudeview/`, `internal/cli/run/claudecredentialview.go`, `internal/cli/run/claudecredentialview_test.go`, `internal/cli/run/claudesecurestorage.go`, `internal/cli/run/claudesecurestorage_test.go`, `internal/cli/run/sharedclaudelogin.go`, `internal/cli/run/claudeviewretirement_test.go`, `internal/cli/run/assemble_parts.go`, `internal/cli/run/run.go`, `internal/cli/hostclaudeview.go`, `internal/cli/hostclaudeview_test.go`, `internal/cli/hostcredview.go`, `internal/cli/hostmcponce.go`, `internal/cli/hostmcponce_test.go`, `internal/cli/hostapplynotch.go`, `internal/cli/check/sections_loopholes.go`, `internal/cli/check/sections_loopholes_test.go`, `internal/cli/run/loopholesruntime.go`, `internal/cli/run/packservices.go`, `internal/cli/run/claudesecurity.go`, `internal/cli/run/unknownlaunchenv.go`, `internal/loopholes/discover.go`, `integration/claudecredentialstore_test.go`, `internal/entrypoint/packhooks.go`, `internal/entrypoint/darwinhomelayout.go`, `internal/entrypoint/claudesecurity.go`, `internal/entrypoint/credentialview_test.go`, `internal/macosuser/runplan.go`, `internal/macosuser/credentialview_test.go`, `internal/oauthbroker/viewretirement.go`, `internal/oauthbroker/viewretirement_test.go`, `packs/claude/pack.toml`, the other production files that read the switch, the bridge or the hook (`internal/cli/run/hostexports.go`, `internal/cli/run/launchinput.go`, `internal/cli/run/launchinputmcp.go`, `internal/cli/run/assemble.go`, `internal/cli/run/brokeredscope.go`, `internal/cli/run/packfreehttpproxynotice.go`, `internal/cli/access.go`, `internal/cli/check/section_hostsharedcreds.go`, `internal/setupcensus/configkeys.go`, `internal/paths/paths.go`), the tests that name a removed symbol or the switch (`internal/cli/hostcredview_test.go`, `internal/cli/claudesecuritylaunch_test.go`, `internal/cli/unknownlaunchenv_test.go`, `internal/entrypoint/claudesecurity_test.go`, `internal/entrypoint/hostfileredirect_test.go`, `internal/cli/run/sealkeeper_test.go`, `internal/cli/run/unknownlaunchenv_census_test.go`, `internal/cli/run/promisedendpoints_test.go`, `internal/cli/run/nativeclaudecoordination_test.go`, `internal/cli/run/homeskeleton_test.go`, `internal/cli/run/assemble_test.go`, `internal/claudeview/claudeview_test.go`), the tests that expect Claude's shared-credentials state or hook (`internal/entrypoint/hookdrift_test.go`, `internal/entrypoint/darwinhomelayout_test.go`, `internal/config/writablehome_test.go`, `internal/config/selectedpacks_test.go`, `internal/config/hostfiles_test.go`, `internal/basehome/decls_test.go`, `internal/packload/packproperties_test.go`, `internal/storage/machinestore_test.go`, `internal/cli/run/sharedtier_test.go`, `internal/cli/run/sharedtiermigrate_test.go`, `internal/cli/run/backendlimits_test.go`, `internal/cli/run/mcpauthboundary_test.go`, `internal/cli/run/mcpauthonce_test.go`, `internal/cli/run/capturejailcredentials_test.go`, `internal/cli/run/hostpathenv_test.go`, `internal/cli/run/hostfiles_test.go`, `internal/cli/run/retiredshareddirs_test.go`, `integration/homeskeleton_test.go`, `integration/macosuserhometier_test.go`, `integration/macosuserlayoutrefusal_test.go`, `integration/applecontainer_test.go`, `integration/applecontainerparity_test.go`), the tests and fixtures that expect the terminator in the jail (`internal/cli/run/brokersingleton_test.go`, `internal/cli/run/macosuserjaildaemon_test.go`, `internal/cli/run/testdata/`, `integration/macosuserparity_test.go`), and any other test that breaks only through this task's removals ([common rule](#traps-and-gates-common-to-every-task)); interception-owned files are reserved for Tasks `t2` and `t3`.
- **Verify:** `go vet ./...`, then `go test -short -timeout 600s ./internal/claudeview ./internal/oauthbroker ./internal/entrypoint ./internal/macosuser ./internal/loopholes ./internal/config ./internal/basehome ./internal/packload ./internal/storage ./internal/setupcensus ./internal/cli ./internal/cli/check ./internal/cli/run`, unfiltered, because the pack edit reaches tests no name filter would find; a test that expects the terminator in a jail changes here, and the removal of the interception code and its own tests belongs to Tasks `t2` and `t3`.
- **Criteria:**
  - **c1:** `YOLO_CLAUDE_CREDENTIAL_VIEW` (`claudeview.SwitchEnv`, `DefaultOn`, `Selected`, `ResolvedValue`, `claudeCredentialViewEnvArgs`, `entrypoint.skipsForCredentialView`) is removed; every jail launch with `claude-oauth-broker` active registers and delivers the per-workspace credential view unconditionally on podman, Apple Container, and `macos-user`.
  - **c2:** `internal/cli/run/claudesecurestorage.go`, `internal/cli/run/sharedclaudelogin.go`, and their `macos-user` bridge wiring are deleted; no jail launch sets `CLAUDE_SECURESTORAGE_CONFIG_DIR`.
  - **c3:** `packs/claude/pack.toml` no longer declares `.claude-shared-credentials` (`[[state]]`) or `hook = "shared_credentials"`; `shared_credentials` hook execution in `internal/entrypoint/packhooks.go` remains intact for `pi`, `muse-code`, and `agy`.
  - **c4:** `hostClaudeView` (`internal/cli/hostclaudeview.go`), `prepareHostCredViews` (`internal/cli/hostcredview.go`), `sectionHostSharedCredentials` (`internal/cli/check/section_hostsharedcreds.go`), and `claudeCredentialViewAgent` (`internal/entrypoint/claudesecurity.go`) recognize Claude's brokered view without relying on Claude's removed `shared_credentials` hook and without hardcoding an agent name in core; `hostClaudeView` keeps `claudeview.SecureStorageEnv` and becomes the default for `yolo host -- claude` as [`OQ-CI1`](claude-login-without-interception.md#11-decision-ledger) rules. `host_shared_credentials` keeps its existing opt-in behavior for other agents; a host Claude yolo did not start remains on its own login.
  - **c5:** Upgrading workspaces that still hold a legacy `.claude/.credentials.json -> ../.claude-shared-credentials/.credentials.json` symlink have that exact symlink replaced by a regular view file at registration, while any other symlink is still refused (`ErrViewIsLink`).
  - **c6:** Targeted unit tests pin the unconditional view registration across backends, the absence of `CLAUDE_SECURESTORAGE_CONFIG_DIR` on jail launches, the default `yolo host -- claude` view cutover, the retained opt-in behavior for other host views, and Darwin `claudesecurity` adapter generation.
  - **c7:** This task may land as its own buildable commit, but it is not released independently: the Step 5 release also contains Tasks `t2` and `t3`'s interception removal, and Task `t4` cannot mark [`CL-D7`](claude-login-without-interception.md#CL-D7) built until that combined change lands.
  - **c8:** `yolo check` and `HostServiceAdmittedOn` admit the `claude-oauth-broker` host service on every backend without reading the switch, and `hostOnceSignIn`'s capture message names the managed store without telling the user to unset the removed switch; a test pins each.
- **Change:** Collapse the view switch to unconditional whenever `brokerLoopholeActive(cfg)` is true, delete the jail bridge files and `packs/claude/pack.toml`'s shared-credentials hook/state, update the four hook-dependent readers (`hostClaudeView`, `prepareHostCredViews`, `sectionHostSharedCredentials`, `claudeCredentialViewAgent`), make the existing host Claude managed view the post-gate default without changing the opt-in gate for other agents, and remove `RetireViewRegistration` only if no non-switch caller needs it (keep it if superseding `claude-oauth-broker` retires an existing registration). Keep `WithCredentialView`, fed by the same predicate, so the terminator stays out of every jail until Task `t3` deletes the method. Do not touch the `oauth-terminator`, CA, or interception manifest/framework; leave all interception removal to Tasks `t2` and `t3`.
- **Fence:** Do not delete `internal/oauthterminator/`, `internal/oauthbroker/cert.go`, or loophole schema keys yet (Tasks `t2` and `t3`); do not touch `shared_credentials` in `packs/pi`, `packs/muse-code`, or `packs/agy`. Keep Task `t1`'s scope and commit text explicit: it removes the temporary credential-view switch and jail bridge and makes the managed host view the default; Task `t1` does not remove interception, which belongs only to `t2` and `t3`.
- **Commit:** `feat(claude): remove view switch and jail bridge, default host view` (commit body: Task `t1` removes neither `oauth-terminator` nor interception; Tasks `t2` and `t3` own that work, and this commit is not releasable alone)
- **Release boundary:** This commit is one piece of Step 5. It may land before Tasks `t2` and `t3` for buildability, but it is not releasable alone: the release must include all three tasks so the host-view cutover and interception removal ship together, never as a host-view-only cutover.

### Task t2: Delete `oauth-terminator`, CA minting, and interception-only broker code ([CL-D2](claude-login-without-interception.md#CL-D2), [CL-D7](claude-login-without-interception.md#CL-D7))

- **After:** t1
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/oauthterminator/`, `cmd/yolo-jaild/main.go`, `internal/oauthbroker/cert.go`, `internal/oauthbroker/cert_test.go`, `internal/oauthbroker/oauthbrokercmd.go`, `internal/oauthbroker/handler.go`, `internal/oauthbroker/store.go`, `internal/oauthbroker/views.go`, `internal/oauthbroker/selfcheck.go`, `internal/oauthbroker/refresh.go`, `internal/oauthbroker/http.go`, `internal/oauthbroker/oauthbroker.go`, the `internal/oauthbroker/` tests that import the terminator or use a removed symbol, flag or the proxy action (`internal/oauthbroker/callerauth_test.go`, `internal/oauthbroker/crossprocess_test.go`, `internal/oauthbroker/scopeslineage_test.go`, `internal/oauthbroker/usage_test.go`, `internal/oauthbroker/views_test.go`, `internal/oauthbroker/certlock_test.go`, `internal/oauthbroker/selfcheck_test.go`, `internal/oauthbroker/singletontransport_test.go`, `internal/oauthbroker/proxy_mirror_test.go`, `internal/oauthbroker/refreshtokenexpiry_test.go`, `internal/oauthbroker/access_test.go`, `internal/oauthbroker/log_test.go`), `internal/cli/claudeusage.go`, `internal/cli/claudeusage_test.go`, a surviving package for the broker client, `internal/storage/ensure.go`, `internal/storage/sharedcredlink_test.go`, `internal/cli/run/brokercerts.go`, `internal/cli/run/brokersingleton_test.go`, `internal/cli/run/brokercerts_test.go`, `internal/cli/run/run.go`, `internal/cli/run/claudelogincatchup.go`, `internal/cli/run/claudelogincatchup_test.go`, `internal/cli/run/acbrokerendpoint_test.go`, `internal/cli/run/hostdaemonperjail_test.go`, `internal/cli/run/macosuserjaildaemon_test.go`, `internal/cli/run/claudecredentialview_test.go`, `internal/cli/run/homeskeleton_test.go`, `internal/cli/run/assemble_parts.go`, `internal/cli/run/testdata/`, `internal/cli/check/testdata/`, `internal/loopholedecl/shipped_test.go`, `internal/loopholedecl/shippedtoml_test.go`, `internal/loopholes/shipped_test.go`, `internal/loopholes/guestrun_test.go`, `internal/execx/launchername_test.go`, `integration/macosuserparity_test.go`, `Justfile`, `packs/claude-auth/loopholes/claude-oauth-broker/loophole.toml`, and any other test that breaks only through this task's removals ([common rule](#traps-and-gates-common-to-every-task))
- **Verify:** `go vet ./...`, then `go test -short -timeout 600s ./cmd/yolo-jaild ./internal/oauthbroker ./internal/storage ./internal/execx ./internal/cli ./internal/cli/check ./internal/cli/run ./internal/loopholedecl ./internal/loopholes ./internal/packload`, unfiltered, and `go test -short -race -timeout 600s ./internal/oauthbroker`
- **Criteria:**
  - **c1:** `internal/oauthterminator/` is deleted and `cmd/yolo-jaild/main.go` no longer dispatches or lists `oauth-terminator`.
  - **c2:** `internal/oauthbroker/cert.go`, `internal/cli/run/brokercerts.go`, `--init-ca`/`--force-init-ca`, and all `EnsureCAAndLeaf` calls are deleted; `oauthbroker` creates `BrokerDir()` (`0700`) directly before opening `refresh.lock` so fresh machines and launch catch-up (`claudelogincatchup.go`) succeed without CA minting.
  - **c3:** `packs/claude-auth/loopholes/claude-oauth-broker/loophole.toml` removes `intercepts`, `broker_ip`, `ca_cert`, `state_files`, and `jail_daemon`, keeping `host_daemon` (`publishes = "socket"`, `detach = true`), `serves = ["claude-oauth-refresh"]`, and `doctor_cmd`. Launch narrative fixtures (`internal/cli/run/testdata/launch_cold.*`, `launch_warm.*`) no longer expect the broker's `ca:` or `intercept:` claims, and `shippedtoml_test.go` names the removed keys as the only difference from the frozen fixture.
  - **c4:** The retired `markHostViewsKept` and `HostViewsKeptBy` helpers (`CL-D28`, retired by `HD-D23`) are removed from `internal/oauthbroker/views.go`, and the interception-only proxy-mirror HTTP path is removed from `internal/oauthbroker/handler.go`.
  - **c5:** Legacy `.claude-shared-credentials/.credentials.json` dual-write retirement follows `CL-D2` and `AGENTS.md`'s tri-state liveness rule: the broker stops writing the legacy shared file only when no running container is known to bind it (never when the runtime cannot be queried), while still adopting an existing legacy shared file into the canonical store on first locked operation.
  - **c6:** `go build ./cmd/...` and targeted tests in `internal/oauthbroker`, `internal/cli/run`, and `cmd/yolo-jaild` pass with race detection on `internal/oauthbroker`.
  - **c7:** `yolo internal claude-usage` still answers from the broker through the moved client, with its tests passing, and `rg -n 'oauthterminator|init-ca' cmd internal integration Justfile` finds no import, call or flag.
  - **c8:** `ensureSharedCredentials` (`internal/storage/ensure.go`) no longer creates `.claude-shared-credentials` on a machine that has none, while a login found only in the legacy file is still adopted into the canonical store.
- **Change:** Move `BrokerDir`, `isFile` and `writeFileAtomic` out of `cert.go`, update the launch narrative fixtures and `shippedtoml_test.go`'s named difference with the manifest edit, move the broker client the usage command needs out of the terminator package, then remove that package and its subcommand, delete CA generation and pre-launch cert minting, strip interception declarations from `claude-oauth-broker/loophole.toml`, ensure `BrokerDir()` creation without `EnsureCAAndLeaf`, remove dead `CL-D28` mark code and proxy-mirror handlers, and gate legacy dual-write retirement on tri-state container liveness.
- **Fence:** Do not remove `intercepts`/`broker_ip`/`ca_cert` from `internal/loopholedecl/` or `internal/loopholes/` yet (Task `t3`), and do not touch `internal/loopholes/mountsentinel.go` or `state_files` on other loopholes.
- **Commit:** `refactor(oauthbroker): delete oauth-terminator, CA minting, and interception config`

### Task t3: Delete `intercepts`, `broker_ip`, and `ca_cert` from the loophole framework ([CL-D7](claude-login-without-interception.md#CL-D7))

- **After:** t2
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/loopholedecl/`, `internal/loopholes/`, `internal/packload/loopholesource.go`, `internal/packload/loopholesource_test.go`, `internal/launchservice/doorways.go`, `internal/entrypoint/catrust.go`, `internal/cli/run/assemble_parts.go`, `internal/cli/run/keeperlivespawn.go`, `internal/cli/run/packloopholes.go`, `internal/cli/run/packservices.go`, `internal/cli/run/claudecredentialview_test.go`, `internal/cli/pack.go`, `internal/packdecl/kinds.go`, the tests that read a removed field or declare a removed key (`internal/cli/run/openaiauthpack_test.go`, `internal/cli/run/brokersingleton_test.go`, `internal/cli/run/loopholenoorigingate_test.go`, `internal/cli/run/loopholedisclosure_test.go`, `internal/cli/run/packhostdisclosure_test.go`, `internal/cli/packloophole_test.go`, `internal/launchservice/listener_test.go`, `internal/packmigrate/loophole_test.go`), and any other test that breaks only through this task's removals ([common rule](#traps-and-gates-common-to-every-task))
- **Verify:** `go vet ./...`, then `go test -short -timeout 600s ./internal/loopholedecl ./internal/loopholes ./internal/packload ./internal/packdecl ./internal/packmigrate ./internal/launchservice ./internal/entrypoint ./internal/cli ./internal/cli/run`
- **Criteria:**
  - **c1:** `intercepts`, `broker_ip`, and `ca_cert` (along with `DefaultBrokerIP`, `parseIntercepts`, `WithCredentialView` and its callers, `packCACertProblems`, `--add-host` loophole emission, loophole CA mounts, and loophole `Intercepts` / `ca:` footprint claims) are removed from `internal/loopholedecl/`, `internal/loopholes/`, `internal/packload/loopholesource.go`, and `internal/launchservice/doorways.go`.
  - **c2:** `state_files` and `internal/loopholes/mountsentinel.go` remain intact and tested for `openai-auth-broker`, `aws-auth`, and `copilot-auth-broker`.
  - **c3:** Pack `[[intercept]]` command-forwarding shims (`packdecl.KindIntercept`, `internal/packload/intercepts.go`, `internal/entrypoint/interceptshims.go`) and host/user CA trust (`internal/entrypoint/catrust.go`, `internal/cli/run/hostcatrust.go`) remain intact; only loophole `ca_cert` inputs are removed.
  - **c4:** `rg -n 'platform\.claude\.com' internal/ cmd/ packs/` shows no interception wiring.
  - **c5:** If any test's cross-package file reads changed, `python3 scripts/completion-census.py` is rerun and committed; all targeted packages pass `go test -short`.
- **Change:** Remove the three interception-only loophole manifest keys and all framework code that reads them, update the tests and help text that describe them, and verify no non-interception feature (`state_files`, command `[[intercept]]`, host CA trust) regresses.
- **Fence:** No edits to `docs/` or `userguide/` (Task `t4`); do not touch `mountsentinel.go` or `interceptshims.go`.
- **Commit:** `refactor(loopholes): remove intercepts, broker_ip, and ca_cert from framework`

### Task t4: Graduate docs, close [`OQ-NC2`](../plans/notch-convergence.md#7-decision-ledger), and update user guide ([OQ-CL1](claude-login-without-interception.md#11-decision-ledger), [CL-D7](claude-login-without-interception.md#CL-D7))

- **After:** t3
- **Seat:** docs
- **Waits on questions:** none
- **Scope:** `docs/design/claude-login-without-interception.md`, `docs/design/claude-login-without-interception-plan.md`, `docs/plans/notch-convergence.md`, `docs/reference/claude-oauth-interposition.md`, `docs/reference/agent-credentials.md`, `packs/claude-auth/loopholes/claude-oauth-broker/README.md`, `userguide/`
- **Verify:** `scripts/vantage-check.sh docs/design/claude-login-without-interception.md docs/design/claude-login-without-interception-plan.md docs/plans/notch-convergence.md docs/reference/claude-oauth-interposition.md docs/reference/agent-credentials.md userguide/`
- **Criteria:**
  - **c1:** `docs/design/claude-login-without-interception.md` and this plan record [`OQ-CL1`](claude-login-without-interception.md#11-decision-ledger) and `CL-D7` as built (`stage: BUILT`), including [`OQ-CI1`](claude-login-without-interception.md#11-decision-ledger)'s default `yolo host -- claude` cutover, while noting the tree-grounded retention of `state_files` (for mount sentinels) and `host_shared_credentials` (for other agents).
  - **c2:** `docs/plans/notch-convergence.md` closes [`OQ-NC2`](../plans/notch-convergence.md#7-decision-ledger) and Tier 1 item 4, pointing to the credential view.
  - **c3:** `docs/reference/claude-oauth-interposition.md`, `docs/reference/agent-credentials.md`, `packs/claude-auth/loopholes/claude-oauth-broker/README.md`, and any `userguide/` references no longer describe `platform.claude.com` TLS interception, `oauth-terminator`, or `YOLO_CLAUDE_CREDENTIAL_VIEW` as active behavior.
  - **c4:** `scripts/vantage-check.sh` passes on every modified document with zero broken links or frontmatter errors.
  - **c5:** The design and companion plan consistently preserve the distinction between the opt-in host view built by `CL-D27` and [`OQ-CI1`](claude-login-without-interception.md#11-decision-ledger)'s pending default cutover in Step 5; neither claims the cutover shipped before `CL-D7`, and the ledger's `CL-D7` Built cell stays pending until the interception deletion and host cutover land atomically.
- **Change:** Prose, status metadata, and cross-links only.
- **Fence:** No Go or pack manifest edits; no design-ID or `docs/design/` paths in `userguide/` prose.
- **Commit:** `docs(claude): mark interception retired and credential view shipped`
