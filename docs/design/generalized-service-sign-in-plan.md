---
title: "Implementation plan: generalized host-side service sign-in"
date: 2026-12-17
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Tasks t1 through t5 in dependency order"
depends-on:
  - generalized-service-sign-in.md
tags: [plan, auth, oauth, credentials, broker, mcp, http-proxy, grants]
summary: "Ordered five-task build hand-off completing generalized host-side service sign-in on top of the v0.22.1 Wave 1 foundation: yolo auth logout, yolo allow/request auth_services and approval-gate persistence, pack-brokers-http auth_service binding, OQ-GS2 default-off migration for existing sign_in = \"once\" MCP servers, and live grant revocation with non-header backend fallback."
vantage:
  status-chip: true
---

# Implementation plan: generalized host-side service sign-in

**Written against:** `8d767bc4fb26633846e9a16ed3d425322addd4b1`, 2026-12-17. Planning only; no runtime code changed by this document. **Design:** [`generalized-service-sign-in.md`](generalized-service-sign-in.md) ([`OQ-GS1`](generalized-service-sign-in.md#OQ-GS1), [`OQ-GS2`](generalized-service-sign-in.md#OQ-GS2), [`GS-D1`](generalized-service-sign-in.md#GS-D1)–[`GS-D5`](generalized-service-sign-in.md#GS-D5)).

Precedence: the design wins on behavior; the tree wins on cosmetic facts; this plan is advice and is the first thing to be wrong. Stop and report without committing if a test does not fail as predicted, a named file is dirty with someone else's work, a named symbol is gone, a fix needs a file outside the task fence, or a gate fails outside scope.

## Where the build stands

The four settled design areas already have foundational slices shipped on trunk (`v0.22.1` Wave 1); Tasks `t1`–`t5` close every remaining gap required by [`OQ-GS1`](generalized-service-sign-in.md#OQ-GS1), [`OQ-GS2`](generalized-service-sign-in.md#OQ-GS2), and [`GS-D1`](generalized-service-sign-in.md#GS-D1)–[`GS-D5`](generalized-service-sign-in.md#GS-D5).

| Design area | Shipped on trunk | Remaining gap (Tasks `t1`–`t5`) |
| :--- | :--- | :--- |
| **User-scope `[auth_services.*]` validation (`GS-D1`)** | `internal/config/authservices.go`, `schema.go`, `workspacescope.go`, `inherit.go`, `removals.go`, `validate.go`, `config_ref.txt`, `setupcensus`, `render`, `changetiming`, `settings-per-setup.md` (`138e758c0`, `4bf36bc66`, `b73a4c2ef`, `5508a65f0`, `dc4aebe58`, `e5263632e`). | Cross-validate `pack-brokers-http` `source = "auth_service"` references against `[auth_services.*]` (`t3`). |
| **Host-only secret/refresh custody & `yolo auth` (`GS-D2`, `GS-D3`, [`OQ-GS1`](generalized-service-sign-in.md#OQ-GS1))** | `internal/paths/paths.go` (`ServiceAuthDir`), `internal/mcpauth/servicecustody.go` (`ServiceCustodyStore`, `ServiceBroker`, fenced `client_secret_file`, host-only `client_secret_command`, single-refresher backoff & quarantine), `servicelogin.go` (PKCE + loopback), `internal/cli/auth.go` (`login`, `status`) (`138e758c0`, `0ec531dfc`, `84c81ce69`). | Add host-only `yolo auth logout <service>` to remove a custody record cleanly without touching user config or secret files (`t1`). |
| **Consumer bindings (`mcp-auth`, `[http_proxy]`, `pack-brokers-http`) (`GS-D4`)** | `mcp-auth` header-command route (`internal/packload/mcpcompose.go`, `internal/cli/run/mcpauthshare.go`, `internal/mcpauthdaemon/header.go`) and `[http_proxy]` (`internal/loopholedecl/httpproxy.go`, `internal/config/validate_httpproxy.go`, `internal/httpauthproxy/daemon.go`, `proxy.go`, `internal/internaldaemon/internaldaemon.go`) (`1ee13391d`). | Add `pack-brokers-http` `http.credential` (`source = "auth_service"`) (`t3`) and non-header MCP backend fallback/disclosure without secret leakage (`t5`). |
| **Default-off per-jail grant enforcement ([`OQ-GS2`](generalized-service-sign-in.md#OQ-GS2), `GS-D5`, [§6](generalized-service-sign-in.md#6-default-off-per-workspace-and-per-jail-grants))** | `internal/config/authservicegrants.go` (`ResolveAuthServiceGrants`, `ReadApprovedAuthServices`, `WriteApprovedAuthServices`, `CheckAuthServiceGrant`), launch freeze (`GrantedAuthServices`), and startup-frozen enforcement in `mcpauthshare.go` and `httpauthproxy/proxy.go` (`138e758c0`, `1ee13391d`). | Wire `yolo allow auth_services`, `yolo request auth_services`, and workspace approval-gate persistence (`WriteApprovedAuthServices`, currently zero production callers) (`t2`); migrate existing `mcp_servers.<name>.sign_in = "once"` servers to default-off per-workspace grants (`t4`); add live grant revocation across host daemons (`t5`). |

## Map

| Path | Change |
| :--- | :--- |
| `internal/mcpauth/servicecustody.go`, `internal/mcpauth/servicecustody_test.go` | Add `(s *ServiceCustodyStore) Delete(service string) (bool, error)` removing a service record atomically under `WithLock` and clearing any in-memory quarantine entry on `ServiceBroker`. |
| `internal/cli/auth.go`, `internal/cli/auth_test.go`, `internal/cli/help.go` | Add host-only `yolo auth logout <service>` subcommand (refuses inside a jail, deletes custody record without touching config or secret files, reports clear next step when not signed in); update `authUsage` and top-level help summary. |
| `internal/cli/allow.go`, `internal/cli/allow_test.go`, `internal/cli/request.go`, `internal/cli/request_test.go` | Add built-in `auth_services` (in `t2`) and `mcp_servers` (in `t4`) target dispatch before `findDeclaredBroker` so `yolo allow auth_services [always\|on_request\|never] <svc>`, `yolo request auth_services <svc>`, `yolo allow mcp_servers ...`, and `yolo request mcp_servers <srv>` work and chain into `allowApprovalGate`. |
| `internal/config/authservicegrants.go`, `internal/config/scopeapproval.go`, `internal/config/snapshot.go`, `internal/cli/run/preflight.go`, `internal/cli/run/liveapply.go` | Surface pending `[requests].auth_services` grants in the workspace config-change gate (`ApproveWorkspaceRead` / `ApproveConfigAndScope` / `RecordApproval`) and persist approved sets via `WriteApprovedAuthServices` atomically with the workspace snapshot. |
| `internal/loopholedecl/callbroker.go`, `internal/loopholedecl/callbroker_test.go` | Admit `http.credential.source = "auth_service"` with `key` validated against `mcpauth.ServiceNamePattern` (`[a-z0-9][a-z0-9_-]{0,63}`), requiring neither `env_from_host` nor `credential_paths`. |
| `internal/config/callbroker.go`, `internal/config/callbrokerscope_test.go`, `internal/config/validate.go` | Cross-validate `source = "auth_service"` against user-scope `[auth_services.<key>]` at `ValidateConfig`; disclose `credential_source=auth_service credential_key=<key>` in `CallBrokerDisclosure`. |
| `internal/callbrokerinput/launch.go`, `internal/cli/run/launchinput.go`, `internal/cli/run/callbrokerpolicy.go`, `internal/cli/run/callbrokerpolicy_test.go`, `internal/cli/run/privatehttpclients.go`, `internal/cli/run/runcmd.go`, `internal/cli/run/keeperplan.go` | Freeze `GrantedAuthServices` plus the workspace's host-only `auth_services` approval-record path into `callbrokerinput.Launch` and preserve HTTP binding revalidation on attach/keeper replay. |
| `internal/internaldaemon/internaldaemon.go`, `internal/callbroker/daemon.go`, `internal/callbroker/http_handler.go`, `internal/callbroker/http_native.go`, `internal/callbroker/http_write.go`, `internal/callbroker/http_executor.go`, `internal/callbroker/http_executor_test.go`, `internal/callbroker/http_host_test.go` | Wire shared host-only `resolveHostAuthServiceToken` into `callbroker.Main`; inside `loadHTTPCredential` (strictly *after* the live allow decision), enforce default-off `GrantedAuthServices` and inject the current unexpired access token without leaking it to classifier, pending records, or audit logs. |
| `internal/config/mcpservergrants.go` (new), `internal/config/schema.go`, `internal/config/removals.go`, `internal/cli/run/mcpauthshare.go`, `internal/cli/run/mcpauthnotice.go`, `internal/cli/run/mcpauthheader.go`, `internal/cli/run/mcpauthboundary.go`, `internal/cli/run/mcpauthshare_authservice_test.go`, `internal/cli/config_ref.txt` | Add default-off per-workspace grant resolution (`[allow.mcp_servers]` + `[requests].mcp_servers` + `<cname>.mcp-servers.json`) for existing `mcp_servers.<name>.sign_in = "once"` servers without `auth_service` ([`OQ-GS2`](generalized-service-sign-in.md#OQ-GS2), `GS-D5`), withholding ungranted servers in `onceServersAndWithheldOf` with non-suppressible launch notices naming the exact next-step commands. |
| `internal/config/authservicegrants.go`, `internal/mcpauth/share.go`, `internal/httpauthproxy/daemon.go`, `internal/httpauthproxy/proxy.go`, `internal/httpauthproxy/authservice_test.go`, `internal/internaldaemon/internaldaemon.go`, `internal/callbroker/daemon.go`, `internal/callbroker/http_executor.go`, `internal/mcpauthdaemon/main.go`, `internal/mcpauthdaemon/header.go`, `internal/mcpauthdaemon/authservice_header_test.go` | Re-resolve the host-only effective `auth_services` set from the current config plus `<cname>.auth-services.json` on each credential request (failing closed on unreadable/missing authority), so `yolo config apply` revokes immediately without confusing the service record with `loopholegrant`'s operational grant file; add non-header MCP backend access-token-only fallback or honest launch disclosure ([§5](generalized-service-sign-in.md#5-consumer-bindings), [§6](generalized-service-sign-in.md#6-default-off-per-workspace-and-per-jail-grants)). |

## Reuse and traps

- **Single token-provider seam:** `internal/internaldaemon/internaldaemon.go` already defines `resolveHostAuthServiceToken(ctx, service)` backed by `config.UserScopeConfig`, `config.ReadAuthService`, and `mcpauth.NewServiceCustodyStore(paths.ServiceAuthDir())` + `ServiceBroker.EnsureFresh`. Reuse it for `call-broker` (`t3`) instead of duplicating custody lookup logic.
- **Single approval-gate writer:** Both `internal/config/snapshot.go` (`recordAll`) and `internal/config/scopeapproval.go` (`recordApproval`) mirror `readLoopholeGrantsGate` + `grants.record`. Wire `auth_services` (and `mcp_servers` in `t4`) in both places so fresh launches, `--accept-config-changes`, `yolo config apply`, and `yolo check --accept-config-changes` never drift.
- **Post-decision credential loading only (`t3`):** `internal/callbroker/http_executor.go`'s `loadHTTPCredential` is called strictly *after* live authorization. Never move token fetching into launch input, classifier input, pending approval records, or audit events.
- **Trap — `config-ref` CLI-verb parity test:** Updating `yolo auth`, `yolo allow`, or `yolo request` syntax or `internal/cli/config_ref.txt` must keep `TestConfigRefTOMLSectionNamesTheVerbsTheCLIHas` green.
- **Trap — TCB CODEOWNERS:** Changes under `internal/config/`, `internal/httpauthproxy/`, `internal/callbroker/`, `internal/mcpauth/`, `internal/mcpauthdaemon/`, and `internal/cli/run/` touch `.github/CODEOWNERS`; every build commit touching those paths needs a `TCB-Audit:` trailer naming the invariant or breakout test run.
- **Trap — TMPDIR leak gate:** Run every `go test` under `umask 022 && python3 scripts/tmp-leak-gate.py`.

## Tasks

### Task t1: Add host-only `yolo auth logout`

- **After:** none
- **Seat:** build
- **blocked_by:** none
- **Waits on questions:** none
- **Scope:** `internal/mcpauth/servicecustody.go`, `internal/mcpauth/servicecustody_test.go`, `internal/cli/auth.go`, `internal/cli/auth_test.go`, `internal/cli/help.go`
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/mcpauth ./internal/cli -run 'TestServiceCustody|TestAuth|TestHelp'`
- **Criteria:**
  - **c1:** `ServiceCustodyStore.Delete(service)` removes the matching `ServiceRecord` atomically under `WithLock` (preserving `0600` mode and sibling records) and returns `(false, nil)` when no record exists (`GS-D3`).
  - **c2:** `yolo auth logout <service>` refuses inside a jail (`inJail == true`) naming the host command, validates `<service>` against `mcpauth.ServiceNamePattern`, and removes the stored credential record on the host without modifying `~/.config/yolo-jail/config.toml` or deleting any `client_secret_file` ([`OQ-GS1`](generalized-service-sign-in.md#OQ-GS1), `GS-D2`).
  - **c3:** Logging out an unsigned-in service exits cleanly with a plain token-free status message; `yolo auth status` immediately reports the service as not signed in afterwards ([`OQ-GS1`](generalized-service-sign-in.md#OQ-GS1)).
  - **c4:** `authUsage` and `internal/cli/help.go` document `logout` alongside `login` and `status`, and unit tests in `servicecustody_test.go` and `auth_test.go` pin in-jail refusal, atomic removal, sibling preservation, and idempotent logout.

### Task t2: Wire `yolo allow`/`yolo request auth_services` and workspace approval-gate persistence

- **After:** none
- **Seat:** build
- **blocked_by:** none
- **Waits on questions:** none
- **Scope:** `internal/cli/allow.go`, `internal/cli/allow_test.go`, `internal/cli/request.go`, `internal/cli/request_test.go`, `internal/config/authservicegrants.go`, `internal/config/scopeapproval.go`, `internal/config/snapshot.go`, `internal/config/authservices_test.go`, `internal/cli/run/preflight.go`, `internal/cli/run/liveapply.go`, `internal/cli/config_ref.txt`
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/config ./internal/cli ./internal/cli/run -run 'TestAuthService|TestAllow|TestRequest|TestConfigRef|TestApprove|TestRecordApproval'`
- **Criteria:**
  - **c1:** `yolo allow auth_services [always|on_request|never] <service> [--dry-run]` validates `<service>` against user-scope `[auth_services.*]` (refusing unknown service names with the `yolo config set auth_services.<svc>.type oauth2 --user` next step), updates `[allow.auth_services].<bucket>`, and chains into `allowApprovalGate` when invoked inside a workspace ([§6](generalized-service-sign-in.md#6-default-off-per-workspace-and-per-jail-grants)).
  - **c2:** `yolo request auth_services <service> [--local] [--dry-run]` writes `<service>` into `[requests].auth_services` (in the project or `.local.toml` file), works inside a jail as well as on the host, runs `yolo check`, and prints `yolo config apply` as the host approval step ([§6](generalized-service-sign-in.md#6-default-off-per-workspace-and-per-jail-grants)).
  - **c3:** Both `ApproveWorkspaceRead` (`internal/config/snapshot.go`) and `RecordApproval` (`internal/config/scopeapproval.go`) detect changes in effective `on_request` `[requests].auth_services` grants, display an explicit auth-services grant block at the config-change gate, and call `config.WriteApprovedAuthServices(workspace, ...)` upon approval — transitioning `CheckAuthServiceGrant` from `pending` to `granted` and pruning revoked services on re-approval ([`OQ-GS2`](generalized-service-sign-in.md#OQ-GS2), [§6](generalized-service-sign-in.md#6-default-off-per-workspace-and-per-jail-grants)).
  - **c4:** Call-site tests pin the full `yolo request auth_services` → `yolo allow auth_services on_request` → approval gate (`RecordApproval` / `runConfigGate`) → `resolvedAuthServiceGrants().Granted` path and confirm `WriteApprovedAuthServices` is called in production (deleting the call site breaks the test).

### Task t3: Wire `pack-brokers-http` `auth_service` consumer binding

- **After:** t2
- **Seat:** build
- **blocked_by:** t2
- **Waits on questions:** none
- **Scope:** `internal/loopholedecl/callbroker.go`, `internal/loopholedecl/callbroker_test.go`, `internal/config/callbroker.go`, `internal/config/callbrokerscope_test.go`, `internal/config/validate.go`, `internal/callbrokerinput/launch.go`, `internal/cli/run/launchinput.go`, `internal/cli/run/callbrokerpolicy.go`, `internal/cli/run/callbrokerpolicy_test.go`, `internal/cli/run/privatehttpclients.go`, `internal/cli/run/runcmd.go`, `internal/cli/run/keeperplan.go`, `internal/internaldaemon/internaldaemon.go`, `internal/callbroker/daemon.go`, `internal/callbroker/http_handler.go`, `internal/callbroker/http_native.go`, `internal/callbroker/http_write.go`, `internal/callbroker/http_executor.go`, `internal/callbroker/http_executor_test.go`, `internal/callbroker/http_host_test.go`
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/loopholedecl ./internal/config ./internal/callbrokerinput ./internal/callbroker ./internal/cli/run ./internal/internaldaemon -run 'TestCallBroker|TestHTTP|TestAuthService'`
- **Criteria:**
  - **c1:** `parseCallBrokerHTTP` (`internal/loopholedecl/callbroker.go`) accepts `source = "auth_service"` with `key` matching `mcpauth.ServiceNamePattern` (without requiring `env_from_host` or `credential_paths`), and refuses malformed service names (`GS-D4`).
  - **c2:** `ValidateConfig` refuses a selected `pack-brokers-http` pack whose `source = "auth_service"` names an undefined `[auth_services.<key>]`, naming `yolo config set auth_services.<key>.type oauth2 --user`; `CallBrokerDisclosure` prints `credential_source=auth_service credential_key=<key>` (`GS-D4`).
  - **c3:** `selectedCallBrokerLaunchInput` freezes the workspace's `GrantedAuthServices` and host-only auth-service approval-record path into `callbrokerinput.Launch` and preserves HTTP binding revalidation across attach and keeper replay (`GS-D4`, [§6](generalized-service-sign-in.md#6-default-off-per-workspace-and-per-jail-grants)).
  - **c4:** `callbroker.Main` receives the shared host-only `resolveHostAuthServiceToken` provider from `internal/internaldaemon/internaldaemon.go`; `loadHTTPCredential` (invoked strictly *after* the live allow decision in `http_handler.go`, `http_native.go`, and `http_write.go`) refuses ungranted services with the default-off next-step commands without fetching or injecting any token, and injects the fresh access token into the declared outbound header for granted workspaces with zero token bytes in classifier input, launch input, pending records, or audit logs (`GS-D2`, `GS-D4`, [`OQ-GS2`](generalized-service-sign-in.md#OQ-GS2)).

### Task t4: Migrate existing `sign_in = "once"` MCP servers to default-off per-workspace grants

- **After:** t2, t3
- **Seat:** build
- **blocked_by:** t2, t3
- **Waits on questions:** none
- **Scope:** `internal/config/mcpservergrants.go`, `internal/config/mcpservergrants_test.go`, `internal/config/schema.go`, `internal/config/removals.go`, `internal/config/validate.go`, `internal/config/scopeapproval.go`, `internal/config/snapshot.go`, `internal/cli/allow.go`, `internal/cli/request.go`, `internal/cli/run/launchinput.go`, `internal/cli/run/loopholegrants.go`, `internal/cli/run/mcpauthshare.go`, `internal/cli/run/mcpauthnotice.go`, `internal/cli/run/mcpauthheader.go`, `internal/cli/run/mcpauthboundary.go`, `internal/cli/run/mcpauthshare_authservice_test.go`, `internal/cli/config_ref.txt`
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/config ./internal/cli ./internal/cli/run ./internal/mcpauthdaemon -run 'TestMCPServerGrant|TestMCPAuth|TestOnceShare|TestAllow|TestRequest|TestConfigRef'`
- **Criteria:**
  - **c1:** User-scope `[allow.mcp_servers]` (`always`, `on_request`, `never`) and workspace-scope `[requests].mcp_servers` are declared in `ReadableSchemaKeys` and `removals.go`, validated in `ValidateConfig`, and resolved by `ResolveMCPServerGrants` against a host-only `<cname>.mcp-servers.json` approval record written by the config-change gate ([`OQ-GS2`](generalized-service-sign-in.md#OQ-GS2), `GS-D5`).
  - **c2:** `yolo allow mcp_servers [always|on_request|never] <server>` and `yolo request mcp_servers <server> [--local]` edit the respective tables and chain into the workspace approval gate (`GS-D5`).
  - **c3:** `onceServersAndWithheldOf` (`internal/cli/run/mcpauthshare.go`) withholds any user-scope `mcp_servers.<srv>.sign_in = "once"` server (without `auth_service`) unless `<srv>` is in the workspace's frozen granted `mcp_servers` set (superseding [`OQ-MA5` / `MA-D11`](mcp-auth-sharing.md#decision-ledger) machine-wide sharing), and `mcpauthnotice.go` emits a non-suppressible launch disclosure naming the server and exact `yolo request mcp_servers <srv>` / `yolo allow mcp_servers` next steps ([`OQ-GS2`](generalized-service-sign-in.md#OQ-GS2)).
  - **c4:** Servers bound via `auth_service = "<svc>"` continue to use `[allow.auth_services]` / `[requests].auth_services` without requiring a duplicate `mcp_servers` grant; unit tests cover default-off withholding, `always`, `on_request` + gate approval, `never` precedence, and two-workspace isolation.

### Task t5: Wire live grant revocation, non-header MCP fallback disclosure, and cross-workspace isolation tests

- **After:** t1, t2, t3, t4
- **Seat:** build
- **blocked_by:** t1, t2, t3, t4
- **Waits on questions:** none
- **Scope:** `internal/config/authservicegrants.go`, `internal/mcpauth/share.go`, `internal/httpauthproxy/daemon.go`, `internal/httpauthproxy/proxy.go`, `internal/httpauthproxy/authservice_test.go`, `internal/internaldaemon/internaldaemon.go`, `internal/callbroker/daemon.go`, `internal/callbroker/http_executor.go`, `internal/callbroker/http_host_test.go`, `internal/mcpauthdaemon/main.go`, `internal/mcpauthdaemon/header.go`, `internal/mcpauthdaemon/authservice_header_test.go`, `internal/cli/run/mcpauthboundary.go`, `internal/cli/run/mcpauthnotice.go`, `internal/cli/run/liveapply.go`
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/httpauthproxy ./internal/callbroker ./internal/mcpauthdaemon ./internal/cli/run -run 'TestAuthService|TestLiveRevocation|TestMCPAuth|TestHTTP'`
- **Criteria:**
  - **c1:** `http-auth-proxy`, `call-broker`, and `mcp-auth` host daemons re-resolve the workspace's effective `auth_services` grant from host config plus `<cname>.auth-services.json` on live credential requests (failing closed if the relevant config or record is missing, corrupt, or no longer grants the service), and `yolo config apply` updates that authority atomically so revoking an `auth_service` stops token issuance immediately without restarting the jail; this path does not reuse `loopholegrant.Read` or the operational broker grant file ([§6](generalized-service-sign-in.md#6-default-off-per-workspace-and-per-jail-grants)).
  - **c2:** When an `auth_service`-bound MCP server runs on a backend where the header-command route (`MCPHeaderRoute`) is unavailable, yolo either delivers an access-token-only store entry (strictly omitting `refresh_token` and `client_secret`) where the pack declares a writable store, or emits a non-suppressible launch disclosure naming the backend limitation ([§5](generalized-service-sign-in.md#5-consumer-bindings), `GS-D2`).
  - **c3:** Automated tests prove concurrent two-workspace isolation (granting a service to workspace A never serves a token to workspace B across `mcp-auth`, `http-auth-proxy`, and `call-broker`), immediate live revocation after approval-record update, and zero `client_secret` / `refresh_token` leakage in rendered agent configs, generated snapshots, `boot.log`, and `launch.log` (`GS-D2`, [`OQ-GS2`](generalized-service-sign-in.md#OQ-GS2)).
