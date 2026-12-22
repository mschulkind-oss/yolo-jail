---
title: "Flapboard auth proxy and setup-scoped env — implementation plan"
date: 2026-12-11
status: accepted
stage: DECIDED
next: "Run fetched-pack acceptance (Task 5), real rootless Linux and macOS witnesses (Task 6), and external Flapboard pack / upstream receiver adoption (Task 7 external handoff)"
tags: [plan, env, setups, config, loopholes]
summary: "Accepted implementation plan (past seed stage) for setup-scoped env and generic token-injecting proxy adoption: file map, reuse points, verification gates, landed slices, and remaining bounded tasks."
---

# Flapboard auth proxy and setup-scoped env — implementation plan

**Status:** 2026-12-22. Accepted implementation plan (no longer a design seed). Setup-scoped `[env]` (`config.ResolveEnvForSetup`, `mergeEnvironmentLayers`, `validateReadableEnvironment`, `FilterInherit`, `RedactPrivateEnvValues`; graduated to [`setup-scoped-env.md#implementation-anchors-and-limits`](../reference/setup-scoped-env.md#implementation-anchors-and-limits)), generic ordinary-shell capability projection (`composeHTTPProxyClientEnv`, exercised by `TestHTTPProxyClientEnvReachesOrdinaryShellAndAttach`), and core `value_format = "pair"` valued-grant validation (`fbp1`–`fbp3`: `48e4de7fd`, `e032b3122`, `8be5d8f08`; `Grant.ValueFormat`, `ValidateGrantValues`, `loopholeRequestsOf`, `userSourcedRequestError`, `requestLoopholeKind`, `internal/httpauthproxy/proxy_pair_test.go`) are landed on `main`. Ordinary authenticated Flapboard CLI compatibility is verified offline (`TestFlapboardOrdinaryBearerThroughAuthenticatedAdapter`). The upstream project/role design ([`OQ-FBP1`](flapboard-transparent-proxy-handoff.md#OQ-FBP1)–[`OQ-FBP3`](flapboard-transparent-proxy-handoff.md#OQ-FBP3)) is settled (`559487d01`) with core validation landed in the [transparent proxy companion plan](flapboard-transparent-proxy-handoff-plan.md). External Flapboard pack adoption, upstream Flapboard receiver support, fetched-pack acceptance ([`BACKLOG.md#fetched-pack-acceptance`](../plans/BACKLOG.md#fetched-pack-acceptance)), and real rootless Linux and macOS witnesses remain open.

The [design](flapboard-auth-loophole-and-setup-scoped-env.md) owns behavior (`SSE-D1`–`SSE-D5` are designer's decisions; [`OQ-SSE1`](flapboard-auth-loophole-and-setup-scoped-env.md#OQ-SSE1), [`OQ-SSE2`](flapboard-auth-loophole-and-setup-scoped-env.md#OQ-SSE2), and canonical ordered `env.layers` are delegated implementation decisions selected by the repair supervisor under the owner's direct implementation request, reversible by the owner and not historical explicit owner rulings). The implemented env contract is graduated into the [shipped setup-scoped env reference](../reference/setup-scoped-env.md#implementation-anchors-and-limits); this plan remains active for the remaining adoption, acceptance, and witness tasks.

## Map

| Area | Files | Key verified symbols |
| :--- | :--- | :--- |
| Setup model | [`internal/setup/setup.go`](../../internal/setup/setup.go), [`internal/config/setups.go`](../../internal/config/setups.go) | `Setup`, `Confinement`, `Kind`, `KindJail`, `KindGuest`, `KindHost`, `UserSetups` |
| Ordered env layers & hydration | [`internal/config/envlayers.go`](../../internal/config/envlayers.go), [`internal/config/envsets.go`](../../internal/config/envsets.go), [`internal/config/envsources.go`](../../internal/config/envsources.go), [`internal/config/envsourcescope.go`](../../internal/config/envsourcescope.go), [`internal/config/envlowering.go`](../../internal/config/envlowering.go), [`internal/config/load.go`](../../internal/config/load.go), [`internal/config/readablemerge.go`](../../internal/config/readablemerge.go) | `mergeEnvironmentLayers`, `ResolveEnvForSetup`, `ResolveEnv`, `HydratedEnv`, `EnvPlace`, `MergeConfig`, `mergeReadableConfigModeWithScope` |
| Validation, projection & redaction | [`internal/config/schema.go`](../../internal/config/schema.go), [`internal/config/readablevalidate.go`](../../internal/config/readablevalidate.go), [`internal/config/validationprojection.go`](../../internal/config/validationprojection.go), [`internal/config/inherit.go`](../../internal/config/inherit.go), [`internal/config/envprivateredact.go`](../../internal/config/envprivateredact.go), [`internal/config/envlocate.go`](../../internal/config/envlocate.go), [`internal/config/envdiagnostic.go`](../../internal/config/envdiagnostic.go) | `validateReadableEnvironment`, `InheritPreflight`, `InheritNested`, `readableInheritCensus`, `FilterInherit`, `filterReadableInheritRoot`, `RedactPrivateEnvValues` |
| Production CLI consumers & remedies | [`internal/cli/host.go`](../../internal/cli/host.go), [`internal/cli/run/runcmd.go`](../../internal/cli/run/runcmd.go), [`internal/cli/run/profilechannel.go`](../../internal/cli/run/profilechannel.go), [`internal/cli/check/packs.go`](../../internal/cli/check/packs.go), [`internal/cli/check/entrypoint.go`](../../internal/cli/check/entrypoint.go), [`internal/cli/check/envoverrides.go`](../../internal/cli/check/envoverrides.go), [`internal/cli/check/configcheck.go`](../../internal/cli/check/configcheck.go), [`internal/cli/configwhy.go`](../../internal/cli/configwhy.go), [`internal/cli/configsecret.go`](../../internal/cli/configsecret.go) | `composeHostVarsWith`, `hostScopedEnvSources`, `Options.Setup`, `composePackChannel`, `configWhy`, `runConfigSecret` |
| Pack gating (unchanged per [`OQ-SSE2`](flapboard-auth-loophole-and-setup-scoped-env.md#OQ-SSE2)) | [`internal/packload/packload.go`](../../internal/packload/packload.go) | `envFold` (`atHost && c.JailOnly`) |
| Generic HTTP auth proxy & shell delivery | [`internal/httpauthproxy/proxy.go`](../../internal/httpauthproxy/proxy.go), [`internal/httpauthproxy/fencedfile.go`](../../internal/httpauthproxy/fencedfile.go), [`internal/loopholedecl/httpproxy.go`](../../internal/loopholedecl/httpproxy.go), [`internal/cli/run/httpproxyclientenv.go`](../../internal/cli/run/httpproxyclientenv.go), [`internal/cli/run/userenv.go`](../../internal/cli/run/userenv.go) | `Proxy`, `ServeHTTP`, `ConnectionIdentity`, `ReadFencedTokenFile`, `HTTPProxy`, `HTTPProxyClientEnv`, `composeHTTPProxyClientEnv`, `userEnvFileBody`, `launchEnv` |

## Reuse points

- **One setup model:** reuse `internal/setup` (`setup.Setup`, `setup.Confinement`, `setup.Kind`) and `config.UserSetups` for every selector validation and match check rather than spelling confinement strings in callers.
- **One setup-aware resolver:** reuse `config.ResolveEnvForSetup` in host, launch, and check callers so `yolo`, `yolo host`, `yolo host env`, and `yolo check` share identical layer order and both-sets collision checks.
- **Existing inheritance and redaction chokepoints:** reuse `FilterInherit` / `filterReadableInheritRoot` (`internal/config/inherit.go`) and `RedactPrivateEnvValues` (`internal/config/envprivateredact.go`) rather than adding a second secret filter.
- **Existing generic HTTP auth proxy:** reuse `internal/httpauthproxy`, `internal/loopholedecl/httpproxy.go`, and `composeHTTPProxyClientEnv` (`internal/cli/run/httpproxyclientenv.go`). Keep core service-agnostic: no Flapboard name, credential path, or `packs/flapboard` belongs in core (`SSE-D1`).

## Verification gates and traps

### Targeted verification gates

- **Layer order, validation, nested isolation, and redaction (`internal/config`):**
  ```sh
  go test -race -timeout 120s ./internal/config -run 'TestEnvLayers|TestNestedEnv|TestTheNestedInherit|TestAssembledConfigRedacts'
  ```
  Covers `TestEnvLayersMergeSerializationCounterexample` (permanent A/B merge counterexample), `TestEnvLayersPreserveABAAndMatchOrder`, `TestEnvLayersRawGrammarRoundTripAndCustomTarget`, `TestEnvLayersAnchorAndFenceEveryInactiveScope`, `TestEnvLayersNestedAndPreflightContainNoPrivateData`, `TestNestedEnvProjectionReloadValidatesWithoutCustomSetups`, `TestTheNestedInheritCarriesNoPrivateEnvSet`, and `TestAssembledConfigRedactsEveryScopedPrivateEnvValue`.
- **Production call sites and CLI diagnostics (`internal/cli`, `internal/cli/run`, `internal/cli/check`):**
  ```sh
  go test -race -timeout 120s ./internal/cli ./internal/cli/run ./internal/cli/check \
    -run 'TestHostLaunchResolvesSelectedSetupEnv|TestHostEnvUsesHostSetupSelection|TestHostEnvRefusesUnanchoredRelative|TestConfigWhyNativeScopedEnv|TestConfigSecretScopedInline|TestHostEnvScopedUnsecretAdvice|TestRunProfileChannelResolvesSelectedSetupEnv|TestHTTPProxyClientEnvReachesOrdinaryShellAndAttach|TestPacksSectionResolvesSelectedSetupEnv|TestEntrypointPreflightResolvesSelectedSetupEnv'
  ```
- **Offline Flapboard ordinary-bearer proxy chain (`internal/httpauthproxy`):**
  ```sh
  go test -race -timeout 120s ./internal/httpauthproxy -run TestFlapboardOrdinaryBearerThroughAuthenticatedAdapter
  ```
  (Pass `YOLO_TEST_FLAPBOARD_BINARY=/absolute/path/to/flapboard` on a host with an installed Flapboard binary to run the external CLI subtest; see [`flapboard-transparent-proxy-handoff.md#what-already-works`](flapboard-transparent-proxy-handoff.md#what-already-works).)
- **Documentation & landing gates:**
  ```sh
  ./scripts/vantage-check.sh check --strict \
    docs/design/flapboard-auth-loophole-and-setup-scoped-env.md \
    docs/design/flapboard-auth-loophole-and-setup-scoped-env-plan.md \
    docs/reference/setup-scoped-env.md \
    docs/plans/roadmap.md
  ```
  Full landing gate (`just check-ci` plus targeted integration tests) is owned by the landing step.

### Traps

- **Nested-jail blindness:** Podman-in-podman runs rootful with `--net=host` and `--userns=host`; the 2026-12-14 rootful nested Podman observation recorded in [`setup-scoped-env.md#setup-scoped-environment-variables`](../reference/setup-scoped-env.md#setup-scoped-environment-variables) proves neither real rootless Linux loopback-TLS reachability nor macOS `seatbelt-self` execution.
- **No flattening before scope evaluation:** applying scopes after generic map merge erases user-vs-workspace layer ownership (`TestEnvLayersMergeSerializationCounterexample`); keep canonical `env.layers` concatenation without list-union deduplication.
- **Nested custom-setup omission (`SE-D16` / `SSE-D4`):** `[setups.*]` is not inherited across the nested boundary, so `filterReadableInheritRoot` must drop `env.for.<custom-name>` along with every `.secrets` subtable, and tests must serialize, reload, and validate the projected config (`TestNestedEnvProjectionReloadValidatesWithoutCustomSetups`).
- **Keep `caller_token = true`:** `FLAPBOARD_AUTH=proxy` intentionally omits `Authorization` and fails the adapter's gate; ordinary `FLAPBOARD_TOKEN` bearer mode already authenticates against the local adapter (`TestFlapboardOrdinaryBearerThroughAuthenticatedAdapter`). Never disable `caller_token = true`.

## Bounded build tasks

### Landed tasks (verified on `main`)

1. **Task 1 (Landed) — Canonical ordered `env.layers`, nested projection, and scoped redaction.**
   Implemented `mergeEnvironmentLayers` (`internal/config/envlayers.go`), `FilterInherit` / `filterReadableInheritRoot` (`internal/config/inherit.go`), and `RedactPrivateEnvValues` (`internal/config/envprivateredact.go`). Preserves A/B/A layer order without opening dotenv files during merge or serialization, excludes all `env` from `InheritPreflight`, strips every scoped `.secrets` table and non-inherited custom setup selector in `InheritNested`, and pins the permanent A/B counterexample in `TestEnvLayersMergeSerializationCounterexample`.
2. **Task 2 (Landed) — Scoped `[env]` schema validation and single setup-aware resolver.**
   Implemented `validateReadableEnvironment` (`internal/config/validationprojection.go`, `schema.go`, `readablevalidate.go`) and `ResolveEnvForSetup` (`internal/config/envsets.go`, `envsources.go`, `envsourcescope.go`). Validates all inactive blocks and workspace file fences (`TestEnvLayersAnchorAndFenceEveryInactiveScope`), refuses unknown targets with a `yolo config unset` remedy, applies per-layer order (unscoped → class → confinement → exact setup, deduplicated), and leaves pack `[[env]]` (`envFold`, `jail_only`) unchanged per [`OQ-SSE2`](flapboard-auth-loophole-and-setup-scoped-env.md#OQ-SSE2).
3. **Task 3 (Landed) — Production host, launch, check, and diagnostic wiring.**
   Wired `config.ResolveEnvForSetup` into `composeHostVarsWith` (`internal/cli/host.go`, keeping `hostScopedEnvSources`'s unanchored-relative backstop and `--setup` / `YOLO_SETUP` selector parity), `composePackChannel` (`internal/cli/run/profilechannel.go`), and `internal/cli/check/` (`packs.go`, `entrypoint.go`, `envoverrides.go`, `configcheck.go`). Updated `configWhy` (`internal/cli/configwhy.go`) and `runConfigSecret` (`internal/cli/configsecret.go`) so scoped/indexed origins stay accurate and redacted without reading inactive dotenv files.
4. **Task 4 (Landed) — Generic `[http_proxy.client_env]` shell projection and offline Flapboard proxy-chain test.**
   Implemented `HTTPProxyClientEnv` (`internal/loopholedecl/httpproxy.go`), `composeHTTPProxyClientEnv` (`internal/cli/run/httpproxyclientenv.go`), private channel delivery in `userEnvFileBody` (`internal/cli/run/userenv.go`), and native session delivery in `launchEnv` (`internal/cli/run/profilechannel.go`), pinned by `TestHTTPProxyClientEnvReachesOrdinaryShellAndAttach`. Pinned ordinary bearer auth, header stripping, and 401 failure controls through the real adapter and `svcendpoint` front in `TestFlapboardOrdinaryBearerThroughAuthenticatedAdapter`.

### Remaining bounded tasks

5. **Task 5 (Open, independent of identity rulings) — Fetched-pack delivery and host-isolation acceptance.**
   Execute the acceptance flow in [`BACKLOG.md#fetched-pack-acceptance`](../plans/BACKLOG.md#fetched-pack-acceptance): verify that an external fetched Flapboard pack using `[http_proxy]` (`caller_token = true`) and `[http_proxy.client_env]` exposes client URL/capability settings inside confined launches, keeps the upstream `token_file` strictly on the host, and does not leak container-only settings into `yolo host` (`host-self`). No operator config migration is performed automatically.
6. **Task 6 (Open, real-host witness) — Rootless Linux Podman and macOS `seatbelt-self` witness runs.**
   Verify setup-scoped `[env]` selection (`[env.container]`, `[env.guest]`, `[env.host]`, `[env.for.<target>]`) and `[http_proxy.client_env]` loopback-TLS reachability on a real rootless Linux Podman host (reporting `podman info --format '{{.Host.Security.Rootless}}'` and `'{{.Host.RootlessNetworkCmd}}'`) and on macOS under `seatbelt-self`, closing the nested-jail blindness gap documented in [`setup-scoped-env.md#setup-scoped-environment-variables`](../reference/setup-scoped-env.md#setup-scoped-environment-variables).
7. **Task 7 (Core landed; external handoff open — owned by the companion handoff plan) — Service-neutral approved `(project, role)` bindings.**
   [`OQ-FBP1`](flapboard-transparent-proxy-handoff.md#OQ-FBP1)–[`OQ-FBP3`](flapboard-transparent-proxy-handoff.md#OQ-FBP3) are settled in [`flapboard-transparent-proxy-handoff.md`](flapboard-transparent-proxy-handoff.md) (`559487d01`) and require no further owner decision or design gate. In [`flapboard-transparent-proxy-handoff-plan.md`](flapboard-transparent-proxy-handoff-plan.md), the post-settlement sequence starts directly at `fbp1` (landed in `48e4de7fd`: `Grant.ValueFormat` and `ValidateGrantValues`), then sequences `fbp2` (landed in `e032b3122`: config resolution, launch gate, and `yolo request` validation), `fbp3` (landed in `8be5d8f08`: offline concurrent multi-project `{grant.<kind>}` header-isolation tests), and post-landing `fbp4` (recording landed status across the handoff documents) before the external handoff while preserving the independent Git/Flapboard grant boundary. External Flapboard pack adoption and upstream Flapboard receiver support remain open external handoffs.
