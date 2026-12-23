---
title: "Implementation plan: pack-free, workspace-scoped HTTP auth proxies"
date: 2026-12-17
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Tasks t1, t2, t3, and t4 to finish Apple Container parity, gate/CLI call-site tests, real-jail integration tests, and reference docs"
depends-on:
  - pack-free-http-proxy.md
tags: [plan, loopholes, http-proxy, config, workspace-scoping]
summary: "Build hand-off for pack-free [http_proxy.<name>] and [requests.http_proxy.<name>] proxies: maps the already-landed core slice (91b28deff) and defines four bounded tasks closing Apple Container parity, launch-gate/CLI call-site tests, real-jail integration tests, and evergreen reference docs."
vantage:
  status-chip: true
---

# Implementation plan: pack-free, workspace-scoped HTTP auth proxies

**Written against:** `8d767bc4fb26633846e9a16ed3d425322addd4b1`, 2026-12-17. Planning only; no runtime code changed by this document. **Design:** [`pack-free-http-proxy.md`](pack-free-http-proxy.md) ([`OQ-PFHP1`](pack-free-http-proxy.md#OQ-PFHP1), [`OQ-PFHP2`](pack-free-http-proxy.md#OQ-PFHP2), `PFHP-D1`–`PFHP-D8`).

Precedence: [`pack-free-http-proxy.md`](pack-free-http-proxy.md) wins on all behavior and trust-boundary decisions; the tree wins on cosmetic facts; this plan is advice and is the first thing to be wrong. Stop and report without committing if a test does not fail as predicted, a named file is dirty with someone else's work, a named symbol is gone, a fix needs a file outside the task fence, or a gate fails outside scope.

## Where the build stands

Commit `91b28deff` (`feat(http-proxy): implement pack-free workspace-scoped HTTP auth proxies (PFHP-D1..PFHP-D6)`) already landed the core config, validation, synthesis, launch, status, and unit-test slice across 34 files. Four concrete gaps remain before [`pack-free-http-proxy.md`](pack-free-http-proxy.md) can graduate to `BUILT`:

1. **Apple Container setup-census and runtime mismatch (`PFHP-D8`):** `HostServiceAdmittedOn` (`internal/cli/run/loopholesruntime.go:411`) admits only `openai-auth-broker` and (for credential views) `claude-oauth-broker` on `rt == "container"`, so `apple-container-self` starts no pack-free HTTP proxy daemon — yet `internal/setupcensus/configkeys.go:538` and `userguide/reference/settings-per-setup.md` claim `honored` and launch prints no honest decline notice.
2. **Missing call-site tests for launch-gate semantics, namespace isolation, combined modes, and CLI verbs ([`OQ-PFHP1`](pack-free-http-proxy.md#OQ-PFHP1), [`OQ-PFHP2`](pack-free-http-proxy.md#OQ-PFHP2), `PFHP-D7`):** No test pins `runConfigGate` / `ApproveWorkspaceRead` prompting on workspace `[requests.http_proxy.<name>]` vs. zero prompt on user-only `workspaces = [...]` / `["*"]`, `[allow.http_proxy]` pack-only refusal, combined `workspaces` + `on_request` OR semantics and monotonic narrowing, or `yolo config set` / `yolo config check` CLI round-trips.
3. **Real-jail integration tests landed but do not pass yet:** `integration/packfreehttpproxy_test.go` landed on `main` in `792592b29`, ahead of the product fix it needs. The first real launch exposed a product defect that the unit tests missed: every granted pack-free proxy on `podman-self` crashes `yolo` before the container starts. `CoreHTTPProxyLoopholes` (`internal/loopholes/corehttpproxy.go`) leaves `Loophole.JailEnv` nil, and `runtimeArgsWith` (`internal/loopholes/runtime.go`) calls `m.JailEnv.Keys()` on it. The existing unit tests call `ManifestHostDaemonSpecs` and `JailDaemons`, never the container-argument path. Until Task `t3` fixes the defect, `c1` and `c2` fail at launch, and the status part of `c3` fails when the suite runs inside a jail because it still calls `runYoloCLI`.
4. **Reference docs unupdated:** `docs/reference/loophole-system.md` (lines 969–1019) and `docs/reference/config/user-config.md` still describe only pack-declared `[http_proxy]` loopholes and omit `[http_proxy.<name>]` and `[requests.http_proxy.<name>]`.

## Map

### Already-landed core seams (`91b28deff` — reuse, do not rebuild)

| Path | Role |
| :--- | :--- |
| `internal/config/httpproxy.go`, `internal/config/httpproxy_test.go` | `PackFreeHTTPProxySpec`, `PackFreeHTTPProxyStanding`, `validatePackFreeHTTPProxies`, `parseAndValidatePackFreeHTTPProxy`, `ResolvePackFreeHTTPProxies`. |
| `internal/config/schema.go`, `internal/config/workspacescope.go`, `internal/config/inherit.go`, `internal/config/readableallow.go`, `internal/config/validate.go`, `internal/config/removals.go`, `internal/config/editvalidation_semantics.go` | User-only `http_proxy.*` and workspace `requests.http_proxy.*` schema entries, workspace-scope refusal, `preflight=false`/`nested=false` inheritance stripping, and pack-only `[allow.<pack>]` isolation. |
| `internal/loopholedecl/httpproxy.go`, `internal/loopholedecl/fuzz_test.go` | `HTTPProxy`, `HTTPProxyInjectHeader`, `ListenAddressProblem`, `ValidHTTPProxyHeaderName`, `ValidHTTPProxyEnvName`, fuzz seeds. |
| `internal/loopholes/corehttpproxy.go`, `internal/loopholes/corehttpproxy_test.go`, `internal/loopholes/loopholes.go`, `internal/loopholes/loopholescmd.go`, `internal/loopholes/jsonreport.go` | `SourceCoreHTTPProxy`, `CoreHTTPProxyLoopholes`, `Set.WithPackFreeHTTPProxies`, `yolo loopholes status` (human + JSON with redacted token bytes). |
| `internal/cli/run/loopholesettings.go`, `internal/cli/run/loopholesruntime.go`, `internal/cli/run/httpproxyclientenv.go`, `internal/cli/run/assemble_parts.go`, `internal/cli/run/keeper.go`, `internal/cli/run/keeperspawn.go`, `internal/cli/run/run.go`, `internal/cli/run/packfreehttpproxy_test.go` | Private `0600` settings snapshots (`publishLoopholeSettings`), non-suppressible launch disclosure (`discloseHTTPProxySettings`), duplicate-listen launch refusal, host daemon startup, and `composeHTTPProxyClientEnv` (`http://<listen>` export). |
| `internal/cli/check/served.go`, `internal/cli/config_ref.txt`, `internal/changetiming/changetiming.go`, `internal/render/configkeys.go` | `yolo check` predicted served set, `yolo config-ref` documentation, `AtNextRestart` timing, and `yolo host` (`KeyNotApplicable`) / `macos-user` (`KeyHonored`) render census. |

### Files to change in Tasks `t1`–`t4`

| Path | Task | Change |
| :--- | :--- | :--- |
| `internal/cli/run/loopholesruntime.go`, `internal/cli/run/loopholeinert.go` (or launch notice helper in `internal/cli/run/`), `internal/setupcensus/configkeys.go`, `userguide/reference/settings-per-setup.md`, `internal/cli/run/packfreehttpproxy_test.go`, `internal/cli/run/posturelock_test.go` | `t1` | Reconcile `apple-container-self` census and emit an honest launch notice naming `--setup podman-self` or `--setup seatbelt-self` when a granted pack-free `[http_proxy.<name>]` is declined by `HostServiceAdmittedOn` (`PFHP-D8`). |
| `internal/config/httpproxy_test.go`, `internal/cli/run/packfreehttpproxy_test.go`, `internal/cli/packfreehttpproxy_test.go` (**New**) | `t2` | Pin `runConfigGate` / `ApproveWorkspaceRead` for `[requests.http_proxy.<name>]` vs. user-only `workspaces = [...]` / `["*"]`; pin `[allow.http_proxy]` pack-only refusal; pin combined `workspaces` + `on_request` OR semantics and monotonic narrowing; pin `yolo config set` / jailed user-only refusal / `yolo config check`. |
| `internal/loopholes/corehttpproxy.go`, `internal/loopholes/corehttpproxy_test.go` | `t3` | Set `JailEnv: NewEnvMap()` on the synthesized `Loophole`, and pin it with a regression test through `Set.RuntimeArgsWithJailDaemons`. |
| `integration/packfreehttpproxy_test.go` (landed in `792592b29`; correct it) | `t3` | Real-jail end-to-end integration test for pack-free `[http_proxy.<name>]` and `[requests.http_proxy.<name>]` (direct targeting, env export, two-layer narrowing, zero-footprint non-granted workspace, fenced `token_file` refusal, and `yolo loopholes status` redaction). |
| `docs/reference/loophole-system.md`, `docs/reference/config/user-config.md` | `t4` | Document pack-free `[http_proxy.<name>]` and `[requests.http_proxy.<name>]` in the evergreen reference docs, aligned with `internal/cli/config_ref.txt` and [`pack-free-http-proxy.md`](pack-free-http-proxy.md). |

## Reuse and engineering choices

- **Proxy core (`internal/httpauthproxy/`):** Reuse `ValidateUpstreamURL`, `ValidateTokenFilePath`, `ValidateRoutePatterns`, `ValidateHTTPMethods`, `RoutesWithinCeiling`, `MethodsWithinCeiling`, `fencedfile.go`, `Main`, and `JailMain` verbatim — never add a second HTTP proxy or token reader (`PFHP-D2`).
- **Workspace path matching (`internal/config/`):** Reuse `brokeredWorkspaceKeyProblem`, `brokeredKeyNames`, `expandUser`, and `expandAndResolve` (already wired in `internal/config/httpproxy.go`, matching `workspacesets.go` and `resourcegroups.go`).
- **Config-change gate (`internal/config/gateread.go`, `internal/config/brokered.go`, `internal/cli/run/preflight.go`):** Reuse `ReadWorkspaceForGate`, `approvalConfigPartWith`, `ApproveWorkspaceRead`, and `runConfigGate` directly in tests — do not build a second approval mechanism for `[requests.http_proxy.<name>]`.
- **Integration fixture pattern (`integration/httpauthproxy_test.go`):** Reuse the local loopback upstream `httptest.Server`, fenced `0600` token-file fixture, SSE/header assertions, and `requireJail(t)` helper pattern; unlike `integration/httpauthproxy_test.go`, write **no** custom pack (`packs = []`), only `~/.config/yolo-jail/config.toml` `[http_proxy.<name>]` and (for the two-layer case) `<workspace>/yolo-jail.toml` `[requests.http_proxy.<name>]`.
- **Setup-census parity (`internal/setupcensus/`):** Follow the existing `warnedSaying` / `notApplicable` helper patterns in `internal/setupcensus/configkeys.go` and keep `userguide/reference/settings-per-setup.md` synchronized with `TestSetupCensus` / `internal/cli/run/posturelock_test.go`.

## Traps and verification gates

- **TMPDIR leak gate:** Run every `go test` under `umask 022 && python3 scripts/tmp-leak-gate.py`.
- **Darwin path resolution:** Mint every fixture temp directory with `filepath.EvalSymlinks(t.TempDir())` (`evalTempDirHTTPProxy` / `evalTempDirRun` pattern) so `HOME` and workspace canonicalization match on macOS (`/var` → `/private/var`).
- **TCB-Audit trailer:** `internal/cli/run/loopholesruntime.go`, `internal/config/httpproxy.go`, `internal/setupcensus/configkeys.go`, and everything under `internal/loopholes/` are TCB/CODEOWNERS paths — any commit touching them must include a `TCB-Audit:` trailer naming the invariant verified (`scripts/check-tcb-audit.py`).
- **Call-site pinning:** Every new test in `t1` and `t2` must fail if the production call site (`HostServiceAdmittedOn` notice, `runConfigGate` / `ApproveWorkspaceRead`, `ResolveReadableAllowance` pack-only check, or `validatePackFreeHTTPProxies`) is deleted.
- **No `t.Parallel()` in `integration/`:** The `integration` package runs serially by design and every test calls `requireJail(t)` (skipped under `-short`).
- **Host-side verbs in a nested run:** `yolo loopholes status` returns `{"host_side_only": true, "loopholes": []}` whenever `YOLO_VERSION` is set, which it is when the suite runs inside a jail. Run it as `runCommand(t, dir, []string{"loopholes", "status", "--format", "json"}, withHostSemantics())`; `runYoloCLI` takes no options, so it cannot do this. With `YOLO_VERSION` unset, the same binary inside a jail reports the `active` and `skipped` standings (probed 2026-12-23), so this check needs no separate host.
- **Home-skeleton mountpoint:** A fresh podman launch needs `LaunchInvocationFileName` in `HomeFileMountpoints()` (`internal/paths/homeskeleton.go`, landed on `main` in `b357d703a`). Without it `crun` aborts with `.yolo-launch-invocation: No such file or directory`. A tree without that entry does not block Task `t3`. Apply the fix to the working tree for the jail runs only, and take it out before committing:
  1. `git show b357d703a -- internal/paths/homeskeleton.go | git apply`
  2. Run the integration tests.
  3. `git show b357d703a -- internal/paths/homeskeleton.go | git apply -R`

  The commit does not need the line, because `main` already has it. Say in the report that the runs used it. No rebase or restage is needed first: `internal/loopholes/` is outside that fix, so the task's commit does not depend on it.
- **Nested-jail blindness:** Podman-in-podman forces `--net=host` and `--userns=host`, so a nested Linux jail cannot prove rootless `slirp4netns`/`pasta` reachability (`podman info --format '{{.Host.RootlessNetworkCmd}}'`) or macOS `seatbelt-self` / `seatbelt-yolo-account` behavior. Report that boundary honestly alongside integration results.
- **Landing gate:** `just check-ci` plus `go test -count=1 -timeout 0 -run 'TestPackFreeHTTPProxy|TestHTTPAuthProxy' ./integration` (and full `just test` at landing).

## Tasks

### Task t1: Reconcile Apple Container setup parity and honest launch notice (`PFHP-D8`)

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/cli/run/loopholesruntime.go`, `internal/cli/run/loopholeinert.go`, `internal/cli/run/run.go`, `internal/cli/run/packfreehttpproxy_test.go`, `internal/cli/run/posturelock_test.go`, `internal/setupcensus/configkeys.go`, `userguide/reference/settings-per-setup.md`
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/setupcensus ./internal/render ./internal/cli/run -run 'TestPackFreeHTTPProxy|TestPostureLock|TestSetupCensus|TestConfigKeys'`
- **Criteria:**
  - **c1:** On `rt == "container"` (`apple-container-self`), when one or more pack-free `[http_proxy.<name>]` entries are granted to the launching workspace and declined by `HostServiceAdmittedOn`, launch emits a non-suppressible warning naming the declined proxy name(s) and the next step (`--setup podman-self` or `--setup seatbelt-self`) (`PFHP-D8`).
  - **c2:** When no pack-free `[http_proxy.<name>]` entry is granted to the launching workspace on `apple-container-self`, zero warning and zero runtime footprint are emitted (`PFHP-D6`, `PFHP-D8`).
  - **c3:** `internal/setupcensus/configkeys.go` (`"http_proxy"`) and `userguide/reference/settings-per-setup.md` report `AppleContainer` honestly (matching the `warnedSaying` notice and `HostServiceAdmittedOn` rather than claiming `honored`), with all setup-census and posture-lock tests green.
  - **c4:** A unit test in `internal/cli/run/packfreehttpproxy_test.go` pins the `runtime: "container"` granted-proxy notice and non-granted silence, failing if the production call site is removed.

### Task t2: Pin launch-gate, namespace-isolation, combined-mode, and CLI tests (`PFHP-D7`)

- **Seat:** test-write
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/config/httpproxy_test.go`, `internal/cli/run/packfreehttpproxy_test.go`, `internal/cli/packfreehttpproxy_test.go`
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/config ./internal/cli ./internal/cli/run -run 'TestPackFreeHTTPProxy|TestResolvePackFreeHTTPProxies|TestConfigRefDocumentsCustomHostDaemonAndHTTPProxy'`
- **Criteria:**
  - **c1:** A call-site test pins that adding `[requests.http_proxy.<name>]` to `yolo-jail.toml` changes the workspace approval snapshot (`ReadWorkspaceForGate` + `ApproveWorkspaceRead` / `runConfigGate`) and requires workspace config-change approval ([`OQ-PFHP1`](pack-free-http-proxy.md#OQ-PFHP1)).
  - **c2:** A call-site test pins that adding user-scope `[http_proxy.<name>]` with `workspaces = ["~/code/explainers"]` or `workspaces = ["*"]` does **not** alter the workspace approval snapshot and triggers **no** workspace-level launch-gate prompt ([`OQ-PFHP1`](pack-free-http-proxy.md#OQ-PFHP1)).
  - **c3:** Unit tests in `internal/config/httpproxy_test.go` pin all four namespace and combined-mode invariants:
    - `[allow.http_proxy]` is refused by `ResolveReadableAllowance` / `ValidateConfig` when no pack or broker is named `http_proxy` ([`OQ-PFHP2`](pack-free-http-proxy.md#OQ-PFHP2)).
    - Combined `workspaces` + `on_request = true` uses OR admission semantics (`PFHP-D7`).
    - Monotonic route/method narrowing applies on a directly targeted workspace (`workspaces` match + `on_request = false` + `[requests.http_proxy.<name>]`, `PFHP-D7`).
    - A non-matching workspace with `on_request = false` + `[requests.http_proxy.<name>]` stays `skipped` and not granted (`PFHP-D7`).
  - **c4:** CLI tests in `internal/cli/packfreehttpproxy_test.go` pin `yolo config set http_proxy.<name>.url ... --user`, jailed user-only refusal for `yolo config set http_proxy...`, and `yolo config check` surfacing missing required keys and duplicate `listen` errors.

### Task t3: Add real-jail end-to-end integration test (`integration/packfreehttpproxy_test.go`)

- **Seat:** build
- **After:** t1, t2
- **Waits on questions:** none
- **Scope:** `integration/packfreehttpproxy_test.go`, `internal/loopholes/corehttpproxy.go`, `internal/loopholes/corehttpproxy_test.go`
- **Ownership:** One worker does all of this task, including the `internal/loopholes/corehttpproxy.go` fix. The fix is in Scope, so it needs no other seat and no owner routing.
- **Order:**
  1. Write the `c4` regression test and watch it panic.
  2. Set `JailEnv: NewEnvMap()` in `CoreHTTPProxyLoopholes`.
  3. In the existing integration test, replace the `runYoloCLI` status call with `runCommand` and `withHostSemantics()`.
  4. Run the integration tests, using the working-tree patch in the home-skeleton trap above if the tree lacks the entry.
  5. Commit the fix and the test changes together with a `TCB-Audit:` trailer.
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/loopholes ./integration` (regression test and compile gate), then `go test -count=1 -timeout 0 -run 'TestPackFreeHTTPProxy' ./integration`
- **Criteria:**
  - **c1:** `TestPackFreeHTTPProxyDirectTargetingAndZeroFootprint` launches a real jail with `packs = []` and user-scope `[http_proxy.litellm-tts]` (`workspaces = [<ws>]`, `env = "LITELLM_TTS_URL"`, `allowed_routes`, `allowed_methods`, `strip_headers`, `inject_headers`): verifies the granted workspace sees `LITELLM_TTS_URL=http://<listen>`, reaches the local upstream with the host-fenced bearer token injected and spoofed headers stripped, receives 403 on out-of-ceiling route/method, and a second non-granted workspace has zero env var, zero `.endpoint`, and refused connection on `<listen>` (`PFHP-D2`, `PFHP-D6`, [`OQ-PFHP1`](pack-free-http-proxy.md#OQ-PFHP1)).
  - **c2:** `TestPackFreeHTTPProxyTwoLayerOnRequestNarrowing` launches with `on_request = true` in user config and `[requests.http_proxy.<name>]` in `yolo-jail.toml` narrowing routes/methods within the user ceiling: verifies narrowed routes succeed and parent-ceiling-only routes return 403 ([`OQ-PFHP1`](pack-free-http-proxy.md#OQ-PFHP1), [`OQ-PFHP2`](pack-free-http-proxy.md#OQ-PFHP2), `PFHP-D7`).
  - **c3:** `TestPackFreeHTTPProxyFencedTokenRefusalAndStatus` verifies that a `0644` or symlinked `token_file` refuses launch before container startup without leaking token bytes, and `yolo loopholes status --format json`, run with `withHostSemantics()`, reports `active`/`skipped` standings without leaking token bytes (`PFHP-D2`).
  - **c4:** `CoreHTTPProxyLoopholes` sets `JailEnv` to an empty, non-nil `EnvMap`, the same invariant a decoded manifest has. A unit test in `internal/loopholes/corehttpproxy_test.go` passes a granted pack-free proxy through `Set.RuntimeArgsWithJailDaemons` for `podman` and checks that the returned arguments carry the proxy's `YOLO_JAIL_DAEMONS` entry; it panics if the constructor stops setting the field (`PFHP-D2`). Fix the constructor rather than making `EnvMap.Keys` accept nil, which would hide the next constructor that breaks the invariant.

### Task t4: Update evergreen reference docs (`loophole-system.md` and `user-config.md`)

- **Seat:** docs
- **After:** t1
- **Waits on questions:** none
- **Scope:** `docs/reference/loophole-system.md`, `docs/reference/config/user-config.md`
- **Verify:** `uvx vantage-check check --strict docs/reference/loophole-system.md docs/reference/config/user-config.md docs/design/pack-free-http-proxy.md docs/design/pack-free-http-proxy-plan.md`
- **Criteria:**
  - **c1:** `docs/reference/loophole-system.md` adds a concise subsection beside `Declarative HTTP/SSE auth proxies ([http_proxy] and [allow.<pack>])` documenting pack-free `[http_proxy.<name>]` in `~/.config/yolo-jail/config.toml`, `[requests.http_proxy.<name>]` workspace opt-ins/narrowing, direct `workspaces = [...]` / `["*"]` targeting without a workspace gate prompt, zero-footprint isolation, and per-setup support (`PFHP-D1`–`PFHP-D8`, [`OQ-PFHP1`](pack-free-http-proxy.md#OQ-PFHP1), [`OQ-PFHP2`](pack-free-http-proxy.md#OQ-PFHP2)).
  - **c2:** `docs/reference/config/user-config.md` documents top-level user-only `[http_proxy.<name>]` alongside `packs` and `[allow.<pack>]`, making explicit that `[allow.<pack>]` stays pack-only and naming `yolo config set` / `yolo loopholes status`.
  - **c3:** `uvx vantage-check check --strict` passes with zero errors and zero warnings on all touched docs.

## Ships with / boundaries

- **Ships with:** `just check-ci` green; targeted `./integration` tests green on a container-capable host (noting nested-jail blindness for rootless reachability and macOS native `seatbelt-self` / `seatbelt-yolo-account` witnesses).
- **Once `t1`–`t4` land:** re-stamp [`pack-free-http-proxy.md`](pack-free-http-proxy.md) to `stage: BUILT` with commit SHA and measurement clause so it becomes a graduation candidate.

## Don't

- **Don't** add arbitrary host shell `command` execution to `[http_proxy.<name>]` (`PFHP-D1`).
- **Don't** share `[allow.<name>]` between packs and pack-free proxies ([`OQ-PFHP2`](pack-free-http-proxy.md#OQ-PFHP2)).
- **Don't** add a workspace-level confirmation prompt for explicit user-config `workspaces = [...]` / `["*"]` targeting ([`OQ-PFHP1`](pack-free-http-proxy.md#OQ-PFHP1)).
- **Don't** allow `http_proxy` in inherited in-jail config snapshots or leave any daemon/snapshot/env footprint in non-granted workspaces (`PFHP-D1`, `PFHP-D6`).
- **Don't** duplicate `internal/httpauthproxy/` validation or runtime logic (`PFHP-D2`).
