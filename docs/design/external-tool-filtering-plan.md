---
title: "Implementation plan: fine-grained per-workspace filtering for external MCP tools"
date: 2026-12-22
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Task 1 (the pure evaluator in internal/mcptoolfilter); Tasks 2-6 follow, Task 7 wires mandatory host proxy launch routing and retires direct upstream credential delivery, and Task 8 adds end-to-end integration verification"
depends-on:
  - external-tool-filtering.md
  - generic-mcp-elicitation.md
  - generalized-service-sign-in-plan.md
  - ../reference/scoped-broker-policy/README.md
tags: [plan, mcp, permissions, service-grants, brokerstore, config]
summary: "Eight ordered build tasks for external MCP tool filtering: pure rule evaluator with §4.4 layer resolution, strict mode, and list hiding; user and workspace config tables; pack default rules; yolo allow and yolo request verbs; host approval gate, config check, and launch disclosure; host MCP proxy enforcement with the broker ask lifecycle; mandatory launch proxy routing with direct upstream credential retirement; and an end-to-end integration test."
vantage:
  status-chip: true
---

# Implementation plan: fine-grained per-workspace filtering for external MCP tools

**Written against:** `3fdc37d567a4cc98bba20199046808fa82979c3d`, 2026-12-22. Planning only; no
runtime code is changed by this document. **Design:**
[`external-tool-filtering.md`](external-tool-filtering.md) (owner rulings
[OQ-EF1](external-tool-filtering.md#OQ-EF1) through [OQ-EF5](external-tool-filtering.md#OQ-EF5);
designer decisions [`EF-D1`](external-tool-filtering.md#EF-D1) through
[`EF-D7`](external-tool-filtering.md#EF-D7)).

**Precedence.** The design wins on behavior; the tree wins on cosmetic facts (a moved line, a
renamed helper with the same role: follow the tree and say so in the report); this plan is advice
and is the first thing to be wrong. Never twist code to match the plan. **Stop and report without
committing** when a test does not fail the way the task predicts, a named file is dirty with someone
else's work, a named symbol is gone, the fix needs a file outside the task's fence, or a gate fails
outside the task's scope.

**What the tree has, and lacks, at the stamped commit** (verified directly in the tree, not
assumed):

- **The [`OQ-GS2`](generalized-service-sign-in.md#OQ-GS2) grant layer and all five tasks of
  [`generalized-service-sign-in-plan.md`](generalized-service-sign-in-plan.md) (`t1`–`t5`) have
  landed:**
  - `ReadAuthServices`, `ReadAuthService`, `validateAuthServices`, `validateMCPAuthServiceScope`,
    `validateMCPServerAuthServiceBinding` (`internal/config/authservices.go` ~42, ~112, ~139, ~293,
    ~318).
  - `ApprovalAuthServicesPath`, `ResolveAuthServiceGrants`, `ReadApprovedAuthServices`,
    `WriteApprovedAuthServices`, `LiveAuthServiceGrant`, `CheckAuthServiceGrant`,
    `validateAuthServiceGrantsConfig` (`internal/config/authservicegrants.go` ~23, ~153, ~228,
    ~255, ~286, ~315, ~341).
  - `ResolveMCPServerGrants` and sibling `mcp_servers` grant persistence for legacy
    `sign_in = "once"` servers without `auth_service` (`internal/config/mcpservergrants.go`
    ~24–211).
  - `yolo allow` / `yolo request` dispatch for `auth_services` (`internal/cli/authservices_verbs.go`)
    and `mcp_servers` (`internal/cli/mcpservers_verbs.go`), wired in `internal/cli/allow.go`
    (~139–143) and `internal/cli/request.go` (~109–113).
  - Workspace approval-gate persistence already calls `compareAuthServiceGrants` /
    `compareMCPServerGrants` and `.persist(workspace)` in both `internal/config/snapshot.go`
    (~571–650) and `internal/config/scopeapproval.go` (~1006–1010).
- **`internal/mcpproxy` exists standalone, with zero production callers:**
  - `internal/mcpproxy/proxy.go` (`New`, `(*Proxy).ServeHTTP`, `Options`, `Identity`, `servePost`,
    `filterJSON`, `streamSSE`, `roundTrip`, `copyRequestHeaders`) and
    `internal/mcpproxy/proto/proto.go` (`Parse`, `Message`, `InjectElicitationCapability`,
    `ValidateElicit`, `ErrorResponse`, `ResultResponse`) are implemented and unit-tested.
  - `copyRequestHeaders` (`internal/mcpproxy/proxy.go` ~640–653) already strips hop-by-hop headers,
    `Host`, `Content-Length`, `Authorization`, and `Cookie` so host auth comes exclusively from
    `Options.InjectAuth`.
  - **Gap:** no host daemon (`yolo internal daemon mcp-proxy`), loophole synthesis, or launch-path
    caller in `internal/cli/run/` invokes `mcpproxy.New`. Remote `mcp_servers` entries are still
    rendered directly into jail/agent configs (`jailMCPServers` in `internal/cli/run/assemble.go`
    ~1585; `frozenMCPForLaunch` in `internal/cli/run/launchinputmcp.go` ~97; `packs/*/derive.lua`),
    and upstream tokens still reach jails via `yolo mcp-auth header <name>`
    (`internal/mcpauthdaemon/header.go` ~43–92) or static `headers`. Task 7 owns closing this gap
    and retiring direct credential delivery.
- **Reusable host-proxy loopback transport exists:**
  - `internal/loopholes/corehttpproxy.go` (`CoreHTTPProxyLoopholes`),
    `internal/cli/run/loopholesruntime.go` (`startLoopholes`, `startLoopholesMatching`,
    `stopLoopholes`), `internal/httpauthproxy/adapter.go` (`yolo-jaild http-auth-proxy` inside
    containers; `yolo internal daemon http-auth-proxy-adapter` doorway on macOS/shared-loopback),
    and `internal/internaldaemon/internaldaemon.go` (`resolveHostAuthServiceToken`) already carry
    HTTP/SSE traffic over `svcendpoint` cert-pinned loopback-TLS with 256-bit caller tokens and
    host-asserted connection identity.
- **The 30 s hold is private to the call broker:** `holdForAnswer`, `heldCall`, `holdOutcome`, and
  `holdTimers` live in `internal/callbroker/hold.go`.

## Settled behavior every task builds to (do not re-open)

Quoted from [`external-tool-filtering.md`](external-tool-filtering.md) so no task re-derives it.

- **Verdicts:** `allow`, `ask`, `deny`; strictness `deny > ask > allow`. They map onto broker
  decisions `run`, `ask`, `refuse` (`brokerpolicy.Run`, `brokerpolicy.Hold`, `brokerpolicy.Refuse`).
- **Match ([OQ-EF1](external-tool-filtering.md#OQ-EF1)):** exact tool names, globs, and write
  class (`read` vs. `write`), with exact names taking precedence over globs and globs over
  write-class fallbacks. Same-specificity glob ties: strictest verdict wins.
- **Write class:** `read` only when `annotations.readOnlyHint` is JSON boolean `true`; missing,
  null, string `"true"`, or any other value is `write`. A tool name the proxy never saw in
  `tools/list` has no annotations and fails closed as `write`.
- **Fallback ([`EF-D6`](external-tool-filtering.md#EF-D6)):** default mode `read -> allow`,
  `write -> ask`; strict mode every tool `deny`, with a refusal naming `yolo allow` and
  `yolo request`. Strict mode never produces `ask` from the fallback.
- **Resolution order ([`EF-D7`](external-tool-filtering.md#EF-D7),
  [§4.4](external-tool-filtering.md#44-layer-resolution-order-ef-d6-ef-d7)):** pick the winning rule
  inside each layer by specificity, giving `U` (user), `P` (stricter of all matching pack
  defaults), `W` (workspace). Then:
  1. `S = U` if `U` matches, else the fallback.
  2. `F = stricter(S, P)` if `P` matches, else `S`.
  3. `W` stricter than `F` applies at once; `W` looser than `F` applies only if admitted at the host
     gate (unadmitted: result stays `F`, and the request is reported pending); `W` equal or absent
     leaves `F`.
  4. If `U` matches, final `= stricter(step 3, U)`. No `U` adds nothing (absent ceiling is **not**
     `deny` here).
- **Switches:** strict mode and `tools/list` hiding are each on when **either** user or workspace
  scope turns them on; a workspace cannot turn off a user-scope strict mode. Packs set neither.
- **Hiding ([OQ-EF3](external-tool-filtering.md#OQ-EF3)):** default leaves `tools/list` byte-for-byte
  untouched; with hiding on, tools whose verdict is `deny` are removed. `ask` tools stay listed.
  v1 covers remote Streamable HTTP and SSE servers only; local `stdio` mediation is deferred.
- **Ask lifecycle ([OQ-EF4](external-tool-filtering.md#OQ-EF4)):** reuse the exact same established
  broker lifecycle ([Scoped broker policy: approvals](../reference/scoped-broker-policy/approvals-and-facts.md)
  and [lifecycle](../reference/scoped-broker-policy/lifecycle-and-routing.md#unified-broker-lifecycle-and-budgets):
  hold briefly and leave a pending request in `yolo approve`) with no separate unattended path.
  Per-jail cap of three pending requests applies.
- **Packs ([OQ-EF5](external-tool-filtering.md#OQ-EF5)):** packs may ship default rules; a pack
  default only tightens; a workspace may request loosening one at the host gate, never past a
  matching user rule.
- **Host trust boundary ([`EF-D5`](external-tool-filtering.md#EF-D5)):** every granted remote MCP
  server runs through the host MCP proxy; rendered jail configuration never points directly at the
  upstream URL and never carries host-managed upstream credentials.
- **Fail closed ([§4.3](external-tool-filtering.md#43-degenerate-inputs-failure-paths-concurrency-and-forbidden-behavior)):**
  store unwritable, proxy metadata missing, live grant revoked, or broker timeout returns a tool
  refusal naming the cause and the next-step verb, never `allow`. Core never names a vendor or
  service, never reads an in-jail copy of the policy, and never caches a pre-filter `allow` across
  a tool rename.

## Planner decisions at plan altitude

The design leaves key spellings and wire mechanics to the plan
([§4.4](external-tool-filtering.md#44-layer-resolution-order-ef-d6-ef-d7)). These are planner
decisions (reversible by the owner) and are cheap to change **until the first release ships the
keys**; after that a rename needs the `formerly`-style refusal path, so treat them as fixed once
Task 2 lands.

| Choice | Decision | Reason |
| :--- | :--- | :--- |
| User table | `[allow.mcp_tools.<server>]`, user scope only | `yolo allow` already writes under `allow.<source>`; mirrors `[allow.auth_services]` and `[allow.mcp_servers]`. |
| Workspace table | `[requests.mcp_tools.<server>]` | Mirrors `[requests.http_proxy.<name>]`, `[requests.auth_services]`, and `[requests.mcp_servers]`. |
| Keys in both tables | `tools` (inline table: exact name or glob -> verdict), `read` (verdict), `write` (verdict), `strict` (bool), `hide_denied` (bool) | Separate `read`/`write` keys keep a tool literally named `read` from colliding with a class rule. |
| Glob syntax | Go `path.Match`; a key with none of `*?[` is exact | Stdlib, so no new `vendor/` entry; `path.ErrBadPattern` gives load-time validation. |
| Admission unit | `(server, rule kind, rule key, verdict)`; any workspace rule whose verdict is not `deny` is admissible; changing a rule's verdict makes it pending again | `yolo config check` has no live `tools/list`, so whether a rule loosens a given tool is known only per call; admitting a rule that turns out to tighten is harmless because tightening applies regardless. |
| Gate record | `paths.ApprovalsDir()/<container>.mcp-tools.json`, mode `0600`, `{version, admitted: [...]}` | Mirrors `ApprovalAuthServicesPath` and `ApprovalMCPServersPath`. |
| Pack spelling | New contribution kind `mcp_tool_filter` with `server`, `tools`, `read`, `write` | A kind, not a field on `KindMCP`, because the rule targets remote servers a pack may not itself contribute. |
| Tool refusal shape | MCP tool-execution error: `result: {content: [{type: "text", text: <refusal>}], isError: true}` | The model reads `isError` results; a JSON-RPC protocol error (`-32xxx`) is often swallowed by the client before the model sees the next-step verb. |
| Ask digest | SHA-256 over canonical JSON of `{server, tool, arguments}` | One-use approvals bind to the exact call, matching [Scoped broker policy: request binding and digests](../reference/scoped-broker-policy/approvals-and-facts.md#request-binding-digests-and-revalidation). A `--for` timed approval covers `(server, tool)` for the jail. |
| Unroutable rule tables | A `mcp_tools` table naming a server the host proxy cannot carry (a `stdio` entry, or a name absent from `mcp_servers`) is a `yolo config check` **warning** naming the server and `"not enforced in this release"` | Standing no-silent-fallbacks rule: the operator learns the rule is inert. Not an error, because a user-scope table applies to every workspace and the server may be defined in only some of them. |
| Proxy host daemon & loopback front | Host subcommand `yolo internal daemon mcp-proxy` behind `svcendpoint`, paired with the existing `yolo-jaild http-auth-proxy` (containers) / `http-auth-proxy-adapter` (macOS/shared-loopback) loopback HTTP/SSE adapter via synthesized `CoreMCPProxyLoopholes` | Zero new `cmd/` binaries (preserving `flake.nix` and `stage-source-bundle.sh`), automatic `svcendpoint` cert-pinned TLS + host-asserted identity + `stopLoopholes` teardown, and existing `packs/*/derive.lua` templates work without per-agent rewrites. |
| Per-agent OAuth remote servers | Host-authenticated servers (`auth_service`, `sign_in = "once"`, static upstream `headers`) strip client `Authorization`/`Cookie` and inject credentials solely on the host; `sign_in = "per_agent"` servers (where the agent itself owns the OAuth flow inside the jail) still route through `mcp-proxy` for tool filtering with an explicit `PassThroughClientAuth` option | Guarantees zero unrouted remote MCP servers while ensuring zero host-managed credentials ever enter the jail. |

## Map

| Path | Change |
| :--- | :--- |
| `internal/mcptoolfilter/filter.go` | **New** (Task 1). `Verdict`, `Class`, `RuleRef`, `Layer`, `Proposal`, `Policy`, `Result`, `Evaluate`, `Hidden`, `ClassOf`. Pure: no I/O, no imports beyond `encoding/json`, `path`, `sort`. |
| `internal/mcptoolfilter/validate.go` | **New** (Task 1). `ValidateLayer(Layer) []error` (bad glob, unknown verdict). |
| `internal/mcptoolfilter/filter_test.go`, `validate_test.go`, `fuzz_test.go`, `testdata/fuzz/` | **New** (Task 1). |
| `internal/config/mcptools.go` | **New** (Task 2). Read and validate `allow.mcp_tools` / `requests.mcp_tools`; `ApprovalMCPToolsPath`, `ReadAdmittedMCPTools`, `WriteAdmittedMCPTools`, `compareMCPToolAdmissions`; `ResolveMCPToolPolicy(userCfg, wsCfg, packLayers, admitted, server) (mcptoolfilter.Policy, error)`. |
| `internal/config/mcptools_test.go` | **New** (Task 2). |
| `internal/config/validate.go`, `internal/config/schema.go` | Task 2: register `validateMCPToolsConfig` beside `validateAuthServiceGrantsConfig` so a workspace `allow.mcp_tools` is refused and schema checks recognize both tables. |
| `internal/cli/config_ref.txt` | Task 2: document both tables and their keys. |
| `internal/packdecl/kinds.go`, `internal/packdecl/packdecl.go` | Task 3: `KindMCPToolFilter = "mcp_tool_filter"`, footprint, doc-commented entry struct, and validation. |
| `internal/packload/mcptoolfilter.go` (beside `internal/packload/mcpcompose.go`) | **New** (Task 3). `ComposeMCPToolFilters(packs) map[string][]mcptoolfilter.Layer`. |
| `internal/cli/mcptools_verbs.go`, `internal/cli/allow.go`, `internal/cli/request.go`, their tests | Task 4: `mcp_tools` branch in `allowRunW` and `requestRunW` mirroring `authservices_verbs.go` and `mcpservers_verbs.go`. |
| `internal/config/snapshot.go`, `internal/config/scopeapproval.go` | Task 5: wire `compareMCPToolAdmissions` and `.persist(workspace)` right alongside `authGrants` and `mcpGrants`. |
| `internal/cli/config.go` (`runConfigCheckAt`), `internal/cli/run/` (`mcpauthnotice.go` / launch disclosure) | Task 5: report tool-filter posture, pending loosening requests, and unroutable tables in `yolo config check` and non-suppressible launch output. |
| `internal/mcpproxy/proto/tools.go`, `internal/mcpproxy/toolfilter.go`, tests, `testdata/fuzz/` | **New** (Task 6). Pure `tools/call` and `tools/list` protocol helpers, session annotation snapshot, opt-in `tools/list` hiding (JSON + SSE), `tools/call` gating, and broker `ask` lifecycle. |
| `internal/mcpproxy/daemon.go`, `internal/internaldaemon/internaldaemon.go`, `internal/loopholes/coremcpproxy.go`, `internal/cli/run/` (`assemble.go`, `launchinputmcp.go`, `loopholesruntime.go`, `mcpauthshare.go`), `internal/mcpauthdaemon/header.go` | Task 7: `yolo internal daemon mcp-proxy` host daemon, synthesized per-server loopholes, mandatory launch URL rewriting + credential stripping for every granted remote MCP server, retirement of jail-side `yolo mcp-auth header` for proxied servers, and call-site regression tests. |
| `integration/mcptoolfilter_test.go` | **New** (Task 8). |
| `docs/reference/mcp-configuration.md`, `docs/reference/config/editing.md`, `userguide/reference/settings-per-setup.md` | Tasks 2, 4, 5, 7: document keys, verbs, posture disclosure, and per-setup confinement honesty (`yolo host` advisory note). |
| `docs/design/external-tool-filtering.md` | Each task: update its ledger rows' `Built` column when the behavior lands. |

## Reuse before writing

- **Layered ceiling/request table:** `internal/config/httpproxy.go` (`validatePackFreeHTTPProxies`
  ~72, `ResolvePackFreeHTTPProxies` ~445) and `internal/config/validate_httpproxy.go`
  (`validateHTTPProxyWorkspaceCeilingRequest` ~76). Copy the scope-refusal shape for Task 2; keep
  the narrowing math inside `internal/mcptoolfilter`.
- **User-only field refusal:** `validateMCPAuthServiceScope` (`internal/config/authservices.go`
  ~293) and `validateMCPServerAuthServiceBinding` (~318).
- **Gate record I/O and approval-gate wiring:** `ApprovalAuthServicesPath`,
  `ReadApprovedAuthServices`, `WriteApprovedAuthServices`, `CheckAuthServiceGrant`
  (`internal/config/authservicegrants.go` ~23, ~228, ~255, ~315), plus the dual-writer gate hooks
  in `internal/config/snapshot.go` (~571–650) and `internal/config/scopeapproval.go` (~1006–1010).
- **Config writes from verbs:** `internal/cli/authservices_verbs.go` (~45–113) and
  `internal/cli/mcpservers_verbs.go` (~64–123), which already use `namedVerbEditSeeded`,
  `allowOfferApproval`, `hostApprovalStep`, `requestAppendValues`, and `requestApprovalLine`.
- **Store sequence for an ask:** `(*CLIHandler).boundWriteDecided`
  (`internal/callbroker/boundwrite.go` ~29–172): `InspectExactGrantContext` ->
  `FileIfStillAsksWithCoverageContext` / `SpendExactOrFileContext`. Fill `brokerstore.Request` the
  same way (ordinary `host_grant` request, never `FileElicitation`).
- **Hold:** `holdForAnswer`, `heldCall`, `holdOutcome`, `holdTimers`
  (`internal/callbroker/hold.go` ~108–174). Copy the shape into `internal/mcpproxy` (see Don't).
- **Pending-limit and cooldown errors:** `*PendingLimitError`, `*DenialCooldownError`
  (`internal/brokerstore/limits.go` ~11–27); hand-off text via `approvalwait.ApproveCommand`,
  `approvalwait.WaitCommand`, and `timedApprovalNext` (`internal/callbroker/timed.go` ~15).
- **Rendering jail-supplied text to a human:** `internal/termsafe` for tool arguments shown in
  `yolo approve` and notifications.
- **JSON-RPC parsing:** extend `internal/mcpproxy/proto/proto.go` directly. Do not copy
  `internal/agentcoremcp/proxy.go`'s unexported `rpcEnvelope`.
- **Host HTTP/SSE daemon & loopback adapter:** `internal/httpauthproxy/daemon.go`
  (`MainWithServiceTokenProvider`, `ServeUnix`), `internal/httpauthproxy/adapter.go`
  (`JailMain`, `DoorwayPrepare`), `internal/loopholes/corehttpproxy.go` (`CoreHTTPProxyLoopholes`),
  `internal/internaldaemon/internaldaemon.go` (`resolveHostAuthServiceToken` ~198–212), and
  `internal/cli/run/loopholesruntime.go` (`startLoopholes`, `startLoopholesMatching`,
  `stopLoopholes`).

## Traps

- **Ask requests are host grants, not elicitations.** `brokerstore.FileElicitation` records are
  skipped by `filingLimit` (`Request.IsElicitation` in `internal/brokerstore/elicit.go` ~79) and
  refused by `Store.Decide` (`internal/brokerstore/store.go` ~1084). Filing a tool-call ask through
  it silently drops the three-request cap and breaks `yolo approve`. Use `File*`/`Spend*`.
- **`readOnlyHint` from the wrong side.** The jail's `tools/call` may carry arbitrary fields;
  annotations come **only** from the upstream's `tools/list` responses held in the proxy's session
  snapshot. A fuzz seed carrying `"annotations":{"readOnlyHint":true}` inside `tools/call` params
  must still classify as `write`.
- **`tools/list` is paginated** (`nextCursor`). A snapshot built from the first page only makes
  every later tool unannotated (`write`). Merge pages; replace the snapshot on
  `notifications/tools/list_changed`.
- **`tools/list` can arrive as an SSE event**, not just `application/json`. Rewrite both
  `filterJSON` and `streamSSE` in `internal/mcpproxy/proxy.go`.
- **The hold must be injectable.** `holdTimers` exists so tests never wait 30 s. Repository rule:
  event-driven tests only; an elapsed-time pass condition is a defect.
- **`mcp_servers` has no Go struct**; config is `*jsonx.OrderedMap` everywhere. Read with the same
  accessors the `auth_service` and `mcp_servers` validators use.
- **Legacy JSONC still loads** ([RC-D19](../reference/config/rulings.md#RC-D19)). TOML refuses a
  duplicate key at parse; the JSONC reader may not. Task 2 must explicitly test a JSONC file with a
  repeated key in `tools`.
- **No new `cmd/` binary.** Host daemons are `yolo internal daemon <name>` and in-jail daemons are
  `yolo-jaild <name>` (dispatched on `args[0]`). Reusing `yolo-jaild http-auth-proxy` +
  `http-auth-proxy-adapter` avoids touching `flake.nix` `shippedBinaries` and
  `scripts/stage-source-bundle.sh`.
- **Auth header stripping vs. `per_agent` OAuth.** `mcpproxy.copyRequestHeaders` strips
  `Authorization` and `Cookie` unconditionally today (`internal/mcpproxy/proxy.go` ~640–653). Keep
  that strip active for every host-authenticated server (`auth_service`, `sign_in = "once"`, static
  `headers`), and gate pass-through strictly behind an explicit `Options.PassThroughClientAuth`
  flag set only for `sign_in = "per_agent"` servers.
- **Host-hiding env inside a jail:** run `internal/cli` tests with `YOLO_ALLOW_MISSING_PROGRAMS`
  unset, or unrelated tests fail.
- **Config-ref verb parity:** updating `yolo allow`, `yolo request`, or `internal/cli/config_ref.txt`
  must keep `TestConfigRefTOMLSectionNamesTheVerbsTheCLIHas` green.
- **TCB trailer:** every commit touching a [`.github/CODEOWNERS`](../../.github/CODEOWNERS) path
  (`internal/config/`, `internal/cli/run/`, `internal/loopholes/`, `internal/internaldaemon/`,
  `internal/mcpauthdaemon/`, `internal/mcpproxy/`) must carry a `TCB-Audit:` trailer naming the
  invariant or breakout check run (`scripts/check-tcb-audit.py`).
- **TMPDIR leak gate:** run `go test` with `testtmp.Isolate` / `testtmp.ShortDir()` (never literal
  `/tmp`) and verify under `just done`.

## Tasks

### Task 1: Pure allow/ask/deny evaluator for MCP tool calls

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Verify:** `go test -short ./internal/mcptoolfilter/ && go test -run '^$' -fuzz FuzzEvaluate -fuzztime 30s ./internal/mcptoolfilter/`
- **Criteria:**
  - **c1:** `internal/mcptoolfilter/filter.go` implements the pure `Evaluate`, `Hidden`, and `ClassOf` contract (`Verdict`, `RuleRef`, `Layer`, `Proposal`, `Policy`, `Result`) with zero I/O and imports limited to `encoding/json`, `path`, and `sort`.
  - **c2:** `TestEvaluateFollowsTheDesignsWorkedCases` in `internal/mcptoolfilter/filter_test.go` passes every row of [`external-tool-filtering.md` §4.4](external-tool-filtering.md#44-layer-resolution-order-ef-d6-ef-d7) plus fallback, specificity (`exact > glob > class`), deterministic glob-tie (`deny > ask > allow`), multi-pack tightening, workspace tightening without admission, and `Hidden` cases.
  - **c3:** `internal/mcptoolfilter/validate.go` and `validate_test.go` refuse malformed `path.Match` globs and unknown verdicts naming the offending key and valid set (`allow`, `ask`, `deny`), while accepting empty layers.
  - **c4:** `FuzzEvaluate` in `internal/mcptoolfilter/fuzz_test.go` with checked-in `testdata/fuzz/FuzzEvaluate/` seeds runs without panicking and never returns `allow` for non-boolean-`true` `readOnlyHint` annotations when no rule names the tool.
- **Settled:** everything under *Settled behavior* above except the ask lifecycle and launch
  routing. Do not re-open.
- **Preconditions:** `internal/mcptoolfilter` does not exist (`ls internal/mcptoolfilter` fails).
- **Contract** (later tasks call it; keep the shape):

  ```go
  type Verdict string // "allow" | "ask" | "deny"
  type RuleRef struct{ Kind, Key string } // Kind: "tool" (exact or glob) | "class" (Key "read"|"write")
  type Layer struct {
      Tools       map[string]Verdict
      Read, Write Verdict // "" = no class rule
  }
  type Proposal struct {
      Rule    RuleRef
      Verdict Verdict
  }
  type Policy struct {
      User, Workspace *Layer // nil = no table for this server
      Packs           []Layer
      Admitted        map[Proposal]bool
      Strict          bool
      HideDenied      bool
  }
  type Result struct {
      Verdict Verdict
      Source  string    // "fallback" | "user" | "pack" | "workspace"
      Rule    RuleRef   // zero for fallback
      Pending *Proposal // set when an unadmitted workspace loosening was ignored
  }
  func Evaluate(p Policy, tool string, annotations json.RawMessage) Result
  func Hidden(p Policy, tool string, annotations json.RawMessage) bool // HideDenied && verdict == deny
  ```

- **Tests first:** `internal/mcptoolfilter/filter_test.go`, encoding the design's
  [§4.4](external-tool-filtering.md#44-layer-resolution-order-ef-d6-ef-d7) worked-case table row for
  row:

  ```go
  package mcptoolfilter

  import (
      "encoding/json"
      "testing"
  )

  var (
      writeTool = json.RawMessage(`{"readOnlyHint": false}`)
      readTool  = json.RawMessage(`{"readOnlyHint": true}`)
  )

  // One row per worked case in external-tool-filtering.md §4.4.
  func TestEvaluateFollowsTheDesignsWorkedCases(t *testing.T) {
      const tool = "create_issue"
      v := func(x Verdict) map[string]Verdict { return map[string]Verdict{tool: x} }
      cases := []struct {
          name           string
          ann            json.RawMessage
          strict         bool
          pack, user, ws map[string]Verdict
          admitted       bool
          want           Verdict
          wantPending    bool
      }{
          {"unadmitted request has no effect", writeTool, false, v(Deny), nil, v(Ask), false, Deny, true},
          {"admitted request loosens a pack default", writeTool, false, v(Deny), nil, v(Ask), true, Ask, false},
          {"a user rule never loosens a pack default", writeTool, false, v(Deny), v(Allow), v(Ask), false, Deny, true},
          {"admitted request under a user allow", writeTool, false, v(Deny), v(Allow), v(Ask), true, Ask, false},
          {"a user rule replaces the baseline", writeTool, false, nil, v(Allow), nil, false, Allow, false},
          {"an admitted request is capped by the user rule", writeTool, false, nil, v(Ask), v(Allow), true, Ask, false},
          {"a user deny on a read tool", readTool, false, nil, v(Deny), nil, false, Deny, false},
          {"strict: unadmitted request", readTool, true, nil, nil, v(Allow), false, Deny, true},
          {"strict: admitted request", readTool, true, nil, nil, v(Allow), true, Allow, false},
          {"strict: a user rule is the explicit config", readTool, true, nil, v(Allow), nil, false, Allow, false},
      }
      for _, c := range cases {
          t.Run(c.name, func(t *testing.T) {
              p := Policy{Strict: c.strict, Admitted: map[Proposal]bool{}}
              if c.pack != nil {
                  p.Packs = []Layer{{Tools: c.pack}}
              }
              if c.user != nil {
                  p.User = &Layer{Tools: c.user}
              }
              if c.ws != nil {
                  p.Workspace = &Layer{Tools: c.ws}
                  if c.admitted {
                      for k, x := range c.ws {
                          p.Admitted[Proposal{Rule: RuleRef{Kind: "tool", Key: k}, Verdict: x}] = true
                      }
                  }
              }
              got := Evaluate(p, tool, c.ann)
              if got.Verdict != c.want {
                  t.Fatalf("verdict = %q, want %q", got.Verdict, c.want)
              }
              if (got.Pending != nil) != c.wantPending {
                  t.Fatalf("pending = %+v, want pending %v", got.Pending, c.wantPending)
              }
          })
      }
  }
  ```

  Red: `go test -short ./internal/mcptoolfilter/` -> build failure, `undefined: Evaluate`.

  Add cases in the same file:
  - fallback, no rules: `{"readOnlyHint":true}` -> `allow`; `{"readOnlyHint":false}`, `nil`, `{}`,
    `{"readOnlyHint":null}`, `{"readOnlyHint":"true"}`, `{"readOnlyHint":1}` -> `ask`; each of
    those with `Strict: true` -> `deny`, `Source == "fallback"`.
  - specificity in one layer: exact `allow` beats glob `deny`; glob beats class `write = "deny"`;
    two matching globs `ask` and `deny` -> `deny` regardless of map iteration order (run 50
    iterations or build maps in both orders).
  - two pack layers `ask` and `deny` on one tool -> `P = deny`.
  - workspace tightening with no admission: fallback `allow` (read), `W = ask` -> `ask`,
    `Pending == nil`.
  - `Hidden`: false when `HideDenied` is off even for `deny`; true for `deny` with it on; false for
    `ask` with it on.
  - `validate_test.go`: `"[unclosed"` -> error naming the key; verdict `"block"` -> error naming
    the valid set (`allow`, `ask`, `deny`); empty layer -> no error.
- **Fuzz:** `fuzz_test.go` with `FuzzEvaluate(tool string, annotations []byte, ...)` asserting
  `Evaluate` never panics, always returns one of the three verdicts, and never returns `allow` for
  annotations that do not decode to boolean `readOnlyHint: true` when no rule names the tool. Seed
  `testdata/fuzz/FuzzEvaluate/` with the annotation literals above (operating principle 3: fuzz
  untrusted parsers; annotations are upstream-controlled).
- **Change:** `internal/mcptoolfilter/filter.go` and `internal/mcptoolfilter/validate.go` (new).
- **Gates:** `go test -short ./internal/mcptoolfilter/`, manual
  `go test -run '^$' -fuzz FuzzEvaluate -fuzztime 30s ./internal/mcptoolfilter/`, `just done`.
- **Fences:** only `internal/mcptoolfilter/`.
- **Commit:** `feat(mcptoolfilter): pure allow/ask/deny evaluator for MCP tool calls`
- **Report:** the red build failure, the green run, and any worked-case row the implementation made
  you doubt (stop and report rather than editing the row).

### Task 2: Config tables, resolver, and host gate record

- **After:** 1
- **Seat:** build
- **Waits on questions:** none
- **Verify:** `go test -short ./internal/config/ ./internal/cli/`
- **Criteria:**
  - **c1:** `internal/config/mcptools.go` parses and validates `[allow.mcp_tools.<server>]` (user scope only) and `[requests.mcp_tools.<server>]` (workspace scope) with keys `tools`, `read`, `write`, `strict`, and `hide_denied`, refusing workspace `allow.mcp_tools`, malformed globs, unknown verdicts, and duplicate exact keys (including in legacy JSONC) with next-step verbs.
  - **c2:** `ResolveMCPToolPolicy` combines user, pack, workspace, and admitted layers into `mcptoolfilter.Policy` with `Strict` and `HideDenied` enabled when either scope enables them.
  - **c3:** `ApprovalMCPToolsPath`, `ReadAdmittedMCPTools`, `WriteAdmittedMCPTools`, and `compareMCPToolAdmissions` persist `{version, admitted}` under `paths.ApprovalsDir()/<container>.mcp-tools.json` at mode `0600` and treat verdict changes as pending again.
  - **c4:** `validateMCPToolsConfig` is wired in `internal/config/validate.go` and `internal/config/schema.go`, both tables are documented in `internal/cli/config_ref.txt`, `docs/reference/mcp-configuration.md`, and `userguide/reference/settings-per-setup.md`, and `TestConfigRefTOMLSectionNamesTheVerbsTheCLIHas` passes.
- **Settled:** user scope is the ceiling and host-only; a workspace `allow.mcp_tools` is refused;
  malformed globs, unknown verdicts, and duplicate exact keys are refused at load and by
  `yolo config check`, naming the key and the verb that fixes it; `strict` and `hide_denied` are on
  when either scope sets them. Do not re-open.
- **Preconditions:** Task 1 landed.
- **Tests first:** `internal/config/mcptools_test.go`, driving the public validation and resolution
  entry points that launch and `yolo config check` both call:
  - user `[allow.mcp_tools.tracker] tools = { "delete_*" = "deny" }, write = "ask"` ->
    `Policy.User` has both rules.
  - `[allow.mcp_tools.tracker]` in `yolo-jail.toml` -> validation error naming `allow.mcp_tools`
    and `yolo request`.
  - workspace `[requests.mcp_tools.tracker] tools = { "close_issue" = "allow" }` with an empty gate
    record -> `Policy.Workspace` set, `Admitted` empty.
  - workspace `strict = false` with user `strict = true` -> `Policy.Strict == true`; workspace
    `hide_denied = true` with user unset -> `Policy.HideDenied == true`.
  - `tools = { "[x" = "allow" }` -> error naming the key; `read = "block"` -> error naming
    `allow|ask|deny`.
  - legacy JSONC workspace file with `"tools": {"a": "allow", "a": "deny"}` -> duplicate-key error.
  - gate record round-trip through `WriteAdmittedMCPTools` / `ReadAdmittedMCPTools`; file mode
    `0600`; a record whose verdict differs from the current request does not admit it.

  Red: `go test -short -run MCPTool ./internal/config/` -> `undefined: ResolveMCPToolPolicy`.
- **Change:** `internal/config/mcptools.go` (new), register `validateMCPToolsConfig` in
  `internal/config/validate.go` and schema keys in `internal/config/schema.go`; document both
  tables in `internal/cli/config_ref.txt`, `docs/reference/mcp-configuration.md`, and
  `userguide/reference/settings-per-setup.md`.
- **Gates:** `go test -short ./internal/config/ ./internal/cli/` (including
  `TestConfigRefTOMLSectionNamesTheVerbsTheCLIHas`), `just done`. Include `TCB-Audit:` trailer if
  touching CODEOWNERS paths.
- **Fences:** `internal/config/`, `internal/cli/config_ref.txt`,
  `docs/reference/mcp-configuration.md`, `userguide/reference/settings-per-setup.md`. No
  `internal/cli/run/`.
- **Commit:** `feat(config): allow.mcp_tools ceiling and requests.mcp_tools workspace rules`
- **Report:** red, green, and how legacy JSONC duplicate keys behaved.

### Task 3: Pack default tool-filter rules

- **After:** 1
- **Seat:** build
- **Waits on questions:** none
- **Verify:** `go test -short ./internal/packdecl/ ./internal/packload/`
- **Criteria:**
  - **c1:** `internal/packdecl/kinds.go` and `internal/packdecl/packdecl.go` add `KindMCPToolFilter = "mcp_tool_filter"` with `server`, `tools`, `read`, and `write`, doc comments, and footprint entries.
  - **c2:** Manifest validation refuses missing `server`, `strict`, `hide_denied`, malformed globs, and unknown verdicts naming the offending key.
  - **c3:** `ComposeMCPToolFilters` in `internal/packload/mcptoolfilter.go` composes per-server `[]mcptoolfilter.Layer` across multiple selected packs so `Evaluate` takes the stricter verdict across packs.
- **Settled:** a pack default only tightens; packs cannot set `strict` or `hide_denied`; core names
  no service, so the pack names the server by its opaque `mcp_servers` key. Do not re-open.
- **Preconditions:** Task 1 landed.
- **Tests first:**
  - in `internal/packdecl`, a manifest with `[[contributes]] kind = "mcp_tool_filter"`,
    `server = "tracker"`, `write = "ask"`, `tools = { "delete_*" = "deny" }` parses; `strict = true`
    or `hide_denied = true` is refused naming the key; a bad glob or unknown verdict is refused;
    missing `server` is refused.
  - in `internal/packload`, two selected packs both declaring defaults for `tracker` compose to two
    `mcptoolfilter.Layer` values (whose stricter verdict wins in `Evaluate`).

  Red: `go test -short ./internal/packdecl/ ./internal/packload/` -> unknown kind.
- **Change:** `KindMCPToolFilter = "mcp_tool_filter"` in `internal/packdecl/kinds.go` (with doc
  comment and footprint entry), entry validation in `internal/packdecl/packdecl.go`, and
  `ComposeMCPToolFilters` in `internal/packload/mcptoolfilter.go` beside `ComposeMCPServers`.
- **Gates:** `go test -short ./internal/packdecl/ ./internal/packload/`, `just done`.
- **Fences:** `internal/packdecl/`, `internal/packload/`. No shipped `packs/*` gains a rule in this
  task.
- **Commit:** `feat(packdecl): mcp_tool_filter contribution for pack default tool rules`

### Task 4: `yolo allow` and `yolo request` `mcp_tools` verbs

- **After:** 2
- **Seat:** build
- **Waits on questions:** none
- **Verify:** `env -u YOLO_ALLOW_MISSING_PROGRAMS go test -short ./internal/cli/`
- **Criteria:**
  - **c1:** `internal/cli/mcptools_verbs.go` wires `mcp_tools` into `allowRunW` (`internal/cli/allow.go`) and `requestRunW` (`internal/cli/request.go`) for `tool <name-or-glob>`, `read|write`, and `strict|hide_denied`, supporting `--dry-run` (both) and `--local` (`request`).
  - **c2:** `yolo allow mcp_tools ...` writes `allow.mcp_tools.<server>.*` to user config and refuses inside a jail naming the host command via `hostApprovalStep`; `yolo request mcp_tools ...` writes `requests.mcp_tools.<server>.*` to workspace config.
  - **c3:** Invalid verdicts or malformed globs exit non-zero naming the valid set or pattern error, and CLI usage, `config_ref.txt`, and `docs/reference/config/editing.md` match.
- **Settled:** user-scope rules are written by host-only `yolo allow` (refused inside a jail,
  naming the host command via `hostApprovalStep`); workspace rules by `yolo request`. Do not
  re-open.
- **Preconditions:** Task 2 landed.
- **CLI surface** (contract; help text, `config_ref.txt`, and `docs/reference/config/editing.md`
  must match):

  ```text
  yolo allow   mcp_tools <server> tool <name-or-glob> allow|ask|deny [--dry-run]
  yolo allow   mcp_tools <server> read|write allow|ask|deny [--dry-run]
  yolo allow   mcp_tools <server> strict|hide_denied on|off [--dry-run]
  yolo request mcp_tools <server> tool <name-or-glob> allow|ask|deny [--local] [--dry-run]
  yolo request mcp_tools <server> read|write allow|ask|deny [--local] [--dry-run]
  yolo request mcp_tools <server> strict|hide_denied on|off [--local] [--dry-run]
  ```

  Removal uses the existing generic `yolo config unset`.
- **Tests first:** drive `runAllow` / `runRequest` with argv (mirroring
  `internal/cli/authservices_verbs_test.go` / `mcpservers_verbs_test.go`) and assert the written
  TOML:
  - `yolo allow mcp_tools tracker tool 'delete_*' deny` writes
    `allow.mcp_tools.tracker.tools."delete_*" = "deny"` to user config;
  - `yolo request mcp_tools tracker write allow` writes
    `requests.mcp_tools.tracker.write = "allow"` to workspace config (and `--local` writes
    `yolo-jail.local.toml`);
  - `yolo allow mcp_tools tracker strict on` / `hide_denied on` writes boolean `true`;
  - invalid verdict `block` or invalid glob `[x` exits non-zero naming the valid set or pattern
    error;
  - `yolo allow mcp_tools ...` inside a jail is refused with the host step.

  Red: `go test -short -run MCPTools ./internal/cli/`.
- **Change:** `internal/cli/mcptools_verbs.go` (new), `mcp_tools` dispatch in `allowRunW`
  (`internal/cli/allow.go` beside `auth_services` and `mcp_servers`) and `requestRunW`
  (`internal/cli/request.go`), usage strings, and `docs/reference/config/editing.md`.
- **Gates:** `go test -short ./internal/cli/` with `YOLO_ALLOW_MISSING_PROGRAMS` unset, `just done`.
- **Fences:** `internal/cli/mcptools_verbs.go`, `internal/cli/allow.go`, `internal/cli/request.go`,
  their tests, `docs/reference/config/editing.md`.
- **Commit:** `feat(cli): yolo allow and yolo request mcp_tools rules`

### Task 5: Host approval gate, `yolo config check`, and launch disclosure

- **After:** 2, 3
- **Seat:** build
- **Waits on questions:** none
- **Verify:** `env -u YOLO_ALLOW_MISSING_PROGRAMS go test -short ./internal/config/ ./internal/cli/...`
- **Criteria:**
  - **c1:** `compareMCPToolAdmissions` and `.persist(workspace)` are wired into both `internal/config/snapshot.go` and `internal/config/scopeapproval.go` beside `authGrants` and `mcpGrants`, persisting admitted workspace loosening rules atomically at approval.
  - **c2:** `yolo config check` (`internal/cli/config.go`) reports pending workspace loosening requests with the admitting step, admitted rules after persistence, and `"not enforced in this release"` warnings for `mcp_tools` tables targeting `stdio` or absent servers.
  - **c3:** Non-suppressible launch disclosure in `internal/cli/run/` prints the active tool-filter posture for each granted remote MCP server and `"not filtered (local stdio, a later release)"` for granted `stdio` servers.
  - **c4:** Call-site tests in `internal/cli/run/` fail if either the approval-gate persistence hook or the launch posture disclosure call is removed.
- **Settled:** an unadmitted workspace loosening has no effect; launch output and
  `yolo config check` name pending loosening requests and the step that admits them; launch output
  and `yolo config check` report the tool-filter posture of every granted MCP server
  ([§5](external-tool-filtering.md#5-what-done-looks-like) outcome 5). Launches have no quiet mode;
  this disclosure is never suppressible. Do not re-open.
- **Preconditions:** Tasks 2 and 3 landed. ([`generalized-service-sign-in-plan.md`](generalized-service-sign-in-plan.md)
  `t2` and `t4` are already on trunk; wire into the exact same gate path.)
- **Tests first:**
  - `yolo config check` (`internal/cli/config.go` `runConfigCheckAt`) on a workspace with
    `requests.mcp_tools.tracker.tools.close_issue = "allow"` and no gate record prints the pending
    request and the admitting command; after `WriteAdmittedMCPTools` it prints the rule as admitted.
  - a user `allow.mcp_tools.ghost` table where `ghost` is a `stdio` server or absent from
    `mcp_servers` -> emits the `"not enforced in this release"` warning naming `ghost`.
  - **call-site pin:** a launch-path test in `internal/cli/run/` proving (a) the workspace approval
    gate (`ApproveWorkspaceRead` / `ApproveConfigAndScope` / `RecordApproval` in
    `internal/config/snapshot.go` and `internal/config/scopeapproval.go`) persists admitted
    `mcp_tools` rules atomically beside `auth_services` and `mcp_servers` when approved, and (b)
    the launch disclosure prints the active posture line for a granted remote server and
    `"not filtered (local stdio, a later release)"` for a granted `stdio` server. Deleting either
    production call must turn the test red.
- **Change:** wire `compareMCPToolAdmissions` and `.persist(workspace)` into both
  `internal/config/snapshot.go` (~571–650) and `internal/config/scopeapproval.go` (~1006–1010)
  alongside `authGrants` and `mcpGrants`; add `yolo config check` reporting in
  `internal/cli/config.go`; add non-suppressible launch posture disclosure in `internal/cli/run/`
  beside `onceServersAndWithheldOf` / `mcpauthnotice.go`.
- **Gates:** `go test -short ./internal/config/ ./internal/cli/...`, plus any integration test
  matching the updated launch output (`rg -n '<new message text>' integration/`), `just done`.
  Include `TCB-Audit:` trailer for `internal/config/` and `internal/cli/run/`.
- **Fences:** `internal/config/mcptools.go`, `internal/config/snapshot.go`,
  `internal/config/scopeapproval.go`, `internal/cli/config.go`, `internal/cli/run/`,
  `docs/reference/mcp-configuration.md`.
- **Commit:** `feat(run): admit MCP tool-rule loosening at the host gate and disclose posture`

### Task 6: Host MCP proxy tool-filter enforcement and `ask` lifecycle

- **After:** 1, 2, 3
- **Seat:** build
- **Waits on questions:** none
- **Verify:** `go test -short ./internal/mcpproxy/... ./internal/brokerstore/`
- **Criteria:**
  - **c1:** `internal/mcpproxy/proto/tools.go` implements pure `tools/call` and `tools/list` parsers, list filtering, `notifications/tools/list_changed` handling, and `isError: true` MCP tool refusal responses, backed by a fuzz target and checked-in `testdata/fuzz/` seeds.
  - **c2:** `(*Proxy).ServeHTTP` in `internal/mcpproxy/` evaluates every `tools/call` on the host using only upstream `tools/list` session annotations (ignoring client-supplied annotations and merging paginated pages), refusing denied calls without contacting upstream and leaving `tools/list` byte-identical unless `HideDenied` is enabled on JSON and SSE responses.
  - **c3:** `ask` verdicts file standard host-grant requests in `internal/brokerstore` (never `FileElicitation`) with canonical `{server, tool, arguments}` digests, `termsafe`-escaped display arguments, an injectable 30 s hold, `--for` timed approval reuse, and enforcement of the three-pending-request cap and fail-closed store/policy errors.
  - **c4:** `Options.PassThroughClientAuth` defaults to `false` (stripping client `Authorization`/`Cookie`) and forwards client auth only when explicitly enabled, while strict mode refuses unmatched reads with `yolo allow` / `yolo request` and zero upstream calls or filed asks.
- **Settled:** enforcement is on the host only; `tools/call` is gated on every call; `tools/list`
  is untouched unless hiding is on; `ask` uses the established broker lifecycle (30 s injectable
  hold, pending request in `yolo approve`, cap of three); every failure fails closed with a
  next-step verb. Do not re-open.
- **Preconditions:** Tasks 1, 2, and 3 landed. (`internal/mcpproxy/` and
  `internal/mcpproxy/proto/` already exist on trunk.)
- **Tests first** (in `internal/mcpproxy/`, through the real `(*Proxy).ServeHTTP` handler and a
  synthetic Streamable HTTP/SSE upstream, with an injected hold clock):
  - **call-site pin:** a jail-side `tools/call` for `delete_record` (user rule `deny`) sent with
    **no** prior `tools/list` returns `result: {content: [{type: "text", text: ...}], isError: true}`
    naming the rule, `yolo allow`, and `yolo request`, and the synthetic upstream recorded **zero**
    calls to `delete_record`. Deleting the `Evaluate` call in `servePost` must turn this red.
  - a `read` tool (`annotations.readOnlyHint: true` from upstream `tools/list`) passes through with
    a response byte-identical to the upstream's; a jail-side `tools/call` carrying forged
    `"annotations":{"readOnlyHint":true}` in `params` still classifies as `write`.
  - `tools/list` default: byte-identical on both `application/json` and `text/event-stream` (SSE)
    responses. With `HideDenied: true`: denied tools are removed on both JSON and SSE responses,
    `ask` tools stay listed, and `nextCursor` pagination is preserved; multi-page `tools/list`
    merges annotations into the session snapshot and `notifications/tools/list_changed` replaces it.
  - an unannotated or `ask`-ruled tool files a standard host-grant `r-` request in
    `brokerstore.Store` (never `FileElicitation`) carrying server, tool, canonical
    `{server, tool, arguments}` digest, and `termsafe`-escaped arguments; calling
    `Store.Decide(..., once)` before the injected hold expires forwards the call upstream exactly
    once and returns the upstream result to the jail.
  - hold expires with no answer -> `isError: true` refusal naming `yolo approve r-<id>` and telling
    the agent to retry once approved; a retry after approval spends the one-use grant and runs.
  - a `--for` timed approval covering `(server, tool)` lets a second call with different arguments
    run without filing.
  - a fourth concurrent ask -> `isError: true` refusal naming the three pending IDs
    (`*PendingLimitError`).
  - unwritable store or policy-resolution error -> `isError: true` refusal naming the cause and
    next-step verb, upstream untouched; a call to a tool absent from the snapshot classifies as
    `write`.
  - strict mode: an unmatched `read` tool returns `isError: true` naming `yolo allow` and
    `yolo request`, with zero requests filed and zero upstream calls.
  - `PassThroughClientAuth`: default `false` strips client `Authorization`/`Cookie` as today;
    `true` (used only for `per_agent` OAuth servers in Task 7) forwards client `Authorization`
    while still enforcing `tools/call` and `tools/list` filtering.
  - zero vendor or service names in test fixtures or production code.

  Red: `go test -short -run ToolFilter ./internal/mcpproxy/...`.
- **Fuzz:** add a fuzz target in `internal/mcpproxy/proto/` for `tools/call` params and
  `tools/list` tool-descriptor parsing/filtering with checked-in `testdata/fuzz/` seeds.
- **Change:**
  - `internal/mcpproxy/proto/tools.go` (new): pure parsers for `tools/call` (`name`, `arguments`),
    `tools/list` results (`tools`, `nextCursor`), `notifications/tools/list_changed`, list
    filtering, and `isError: true` MCP tool refusal responses.
  - `internal/mcpproxy/toolfilter.go` (new) + hook in `internal/mcpproxy/proxy.go`: add
    `PolicyResolver func(Identity) (mcptoolfilter.Policy, error)`, `HoldTimers`, and
    `PassThroughClientAuth` to `Options`; maintain a session-keyed (`Mcp-Session-Id`) annotation
    snapshot; split pure verdict/response planning from effectful store/upstream I/O so decision
    paths are unit-testable without sockets.
- **Gates:** `go test -short ./internal/mcpproxy/... ./internal/brokerstore/`, manual fuzz run on
  the new `proto` fuzz target, `just done`. Include `TCB-Audit:` trailer if touching CODEOWNERS
  paths.
- **Fences:** `internal/mcpproxy/` (including `internal/mcpproxy/proto/`). Read-only use of
  `internal/mcptoolfilter`, `internal/brokerstore`, `internal/termsafe`, and
  `internal/approvalwait`.
- **Commit:** `feat(mcpproxy): enforce MCP tool-filter verdicts on tools/call with broker asks`
- **Report:** red, green, and any edge cases in SSE `tools/list` frame rewriting.

### Task 7: Mandatory host proxy routing at launch and direct credential retirement

This task assigns the launch-path routing and credential custody migration that makes
[`EF-D5`](external-tool-filtering.md#EF-D5) real for every granted remote MCP server.

- **After:** 5, 6
- **Seat:** build
- **Waits on questions:** none
- **Verify:** `go test -short ./internal/mcpproxy/... ./internal/internaldaemon/... ./internal/loopholes/... ./internal/cli/run/... ./internal/mcpauthdaemon/...`
- **Criteria:**
  - **c1:** `internal/mcpproxy/daemon.go` and `internal/internaldaemon/internaldaemon.go` add `yolo internal daemon mcp-proxy` (`--socket`, `--settings`, `--self-check`) over `svcendpoint` with host-asserted `Identity`, live `ResolveMCPToolPolicy`, fail-closed `LiveAuthServiceGrant` / `LiveMCPServerGrant` checks, host-side auth injection, and zero new `cmd/` binaries.
  - **c2:** `CoreMCPProxyLoopholes` (`internal/loopholes/coremcpproxy.go`) and `internal/cli/run/loopholesruntime.go` synthesize and manage one host-proxy loophole per admitted remote `mcp_servers.<name>` entry over `svcendpoint` and `yolo-jaild http-auth-proxy` / `http-auth-proxy-adapter`.
  - **c3:** Launch projection (`internal/cli/run/assemble.go`, `launchinputmcp.go`, `mcpauthshare.go`) rewrites every granted remote server (`auth_service`, `sign_in = "once"`, static `headers`, and unauthenticated) to the local loopback proxy URL and strips upstream URLs and host-managed credentials before pack `derive.lua`, while `internal/mcpauthdaemon/header.go` refuses `op == "header"` for proxied jail servers and `userguide/reference/settings-per-setup.md` notes unconfined `yolo host` advisory limits.
  - **c4:** Call-site regression tests fail if any generated jail `mcp_servers` entry or rendered agent config points directly upstream or exposes an upstream token or header helper, or if `mcp-auth-broker` issues a direct header for a proxied server.
- **Settled:** every granted remote Streamable HTTP or SSE `mcp_servers.<name>` entry in a confined
  jail runs through the host MCP proxy (`internal/mcpproxy`); the jail never receives an upstream
  URL or a host-managed upstream credential (`auth_service` token, `sign_in = "once"` token, or
  static upstream `headers`); live grant revocation fails closed; no new `cmd/` binary is added;
  under unconfined `yolo host`, docs state honestly that tool filtering is advisory because the
  agent runs on the host. Do not re-open.
- **Preconditions:** Tasks 5 and 6 landed.
- **Tests first** (pinning the production launch callers, not private helpers):
  - **mandatory routing & zero-credential-leak regression test (`internal/cli/run/`):** assemble a
    jail launch (`jailMCPServers` / `frozenMCPForLaunch` / launch-input assembly and rendered pack
    configs via `packs/*/derive.lua`) with four granted remote MCP servers:
    1. an `auth_service`-bound server,
    2. a `sign_in = "once"` server,
    3. a remote server with static `headers = { Authorization = "Bearer host-secret" }`, and
    4. an unauthenticated remote server (plus a `stdio` server to verify local subprocess entries
       are left intact).

    Assert that for **all four** remote servers:
    - the generated jail `mcp_servers.<name>.url` and every rendered agent config URL points to the
      jail-facing loopback proxy (`http://127.0.0.1:<port>...`) and **never** contains the upstream
      host/URL;
    - **zero** upstream tokens, static `Authorization` values, `auth_service` keys,
      `headersHelper`, or `!yolo mcp-auth header` directives appear in the generated jail
      `mcp_servers` table or in any rendered agent config file (Claude, Codex, Pi, OpenCode, AGY,
      Copilot);
    - only the jail-facing loopback adapter's caller-token header (if enabled) appears in the
      rendered entry.

    Deleting the launch rewrite step or restoring direct upstream URLs/tokens must turn this test
    red.
  - **direct credential route retirement test (`internal/mcpauthdaemon/`):** calling
    `mcp-auth-broker` `op == "header"` for a server marked proxied in the launch's `mcpauth.Share`
    refuses and returns zero bearer token, naming that the host MCP proxy injects upstream
    credentials.
  - **host daemon & live-grant test (`internal/mcpproxy/` and `internal/internaldaemon/`):**
    - `yolo internal daemon mcp-proxy` dispatches via `internaldaemon.Run` (including
      `--self-check`), serves `mcpproxy.Proxy` over a `svcendpoint` Unix socket, populates
      `mcpproxy.Identity` strictly from the `svcendpoint` connection preamble (ignoring spoofed
      headers), and injects upstream auth on the host via `InjectAuth`:
      - `auth_service`: checks `config.LiveAuthServiceGrant` and fetches via
        `resolveHostAuthServiceToken`; revoking the grant refuses the next call fail-closed.
      - `sign_in = "once"`: checks `config.LiveMCPServerGrant` and reads/refreshes from the host
        canonical store; revoking the grant refuses the next call fail-closed.
      - static `headers`: injects frozen host-only headers.
      - `per_agent`: enables `PassThroughClientAuth` while enforcing `mcptoolfilter.Policy`.

  Red: `go test -short -run MCPProxy ./internal/mcpproxy/ ./internal/internaldaemon/ ./internal/loopholes/ ./internal/cli/run/ ./internal/mcpauthdaemon/`.
- **Change:**
  - `internal/mcpproxy/daemon.go` (new): host daemon `MainWithTokenProviders` parsing `--socket`,
    `--settings`, `--self-check`, loading frozen host-side server settings + live
    `ResolveMCPToolPolicy` + `brokerstore.Store`, serving `mcpproxy.Proxy` over `svcendpoint`
    (mirroring `internal/httpauthproxy/daemon.go`).
  - `internal/internaldaemon/internaldaemon.go`: add `case "mcp-proxy":` (updating usage line),
    wiring `resolveHostAuthServiceToken` and the host `sign_in = "once"` token provider.
  - `internal/loopholes/coremcpproxy.go` (new) + `internal/loopholes/runtime.go`: synthesize one
    per-jail loophole per admitted remote `mcp_servers.<name>` entry (`CoreMCPProxyLoopholes`,
    mirroring `CoreHTTPProxyLoopholes`), reusing `svcendpoint` cert-pinned loopback-TLS,
    `yolo-jaild http-auth-proxy` (container jails), and `http-auth-proxy-adapter` (macOS /
    shared-loopback doorways) so teardown runs automatically through `stopLoopholes` / `keeper.go`.
  - `internal/cli/run/loopholesruntime.go`: launch `yolo internal daemon mcp-proxy --socket {socket} --settings {settings}`
    in `startLoopholesMatching` for synthesized MCP proxy records, passing workspace and host
    `brokerstore` paths.
  - `internal/cli/run/assemble.go`, `internal/cli/run/launchinputmcp.go`,
    `internal/cli/run/mcpauthshare.go`, `internal/mcpauthdaemon/header.go`:
    - rewrite every admitted remote `mcp_servers.<name>` entry in the jail-projected table to the
      reserved loopback proxy listener URL and strip upstream credentials (`headers` auth fields,
      `auth_service`, `sign_in = "once"`, `oauth` client secrets) before pack `derive.lua` runs;
    - mark proxied servers in `mcpauth.Share` and refuse `op == "header"` in
      `internal/mcpauthdaemon/header.go` for any proxied jail server (preserving `HostHeader` for
      unconfined `yolo host` with honest advisory disclosure in
      `userguide/reference/settings-per-setup.md`).
- **Gates:**
  `go test -short ./internal/mcpproxy/... ./internal/internaldaemon/... ./internal/loopholes/... ./internal/cli/run/... ./internal/mcpauthdaemon/...`,
  `just done`. Must include a `TCB-Audit:` trailer naming the routing and credential-non-exposure
  invariants tested (all touched packages are in `.github/CODEOWNERS`).
- **Fences:** `internal/mcpproxy/daemon.go`, `internal/mcpproxy/daemon_test.go`,
  `internal/internaldaemon/internaldaemon.go`, `internal/loopholes/`, `internal/cli/run/`,
  `internal/mcpauthdaemon/`, `internal/mcpauth/share.go`, `userguide/reference/settings-per-setup.md`.
- **Commit:** `feat(run): route granted remote MCP servers through host mcp-proxy and retire direct jail credentials`
- **Report:** red, green, the exact regression assertions proving upstream URL and upstream tokens
  never appear in generated jail config, and confirmation that no new `cmd/` binary was added.

### Task 8: End-to-end call-site integration test

- **After:** 7
- **Seat:** build
- **Waits on questions:** none
- **Verify:** `go test -count=1 -run MCPToolFilter ./integration`
- **Criteria:**
  - **c1:** Serial `integration/mcptoolfilter_test.go` (`requireJail(t)`, no `t.Parallel()`, no agent CLI) launches a real jail against a host-side synthetic Streamable HTTP MCP server requiring an upstream bearer token with a user `deny` rule on the write tool.
  - **c2:** From inside the jail, the test proves rendered MCP config points to the local proxy without the upstream URL or bearer token, a direct `tools/call` for the denied write tool returns `isError: true` naming `yolo allow` / `yolo request` with zero upstream write calls, an allowed read tool succeeds with host-injected bearer auth, and launch output discloses the tool-filter posture.
  - **c3:** Commit body reports `podman info --format '{{.Host.Security.Rootless}}'` and states the nested `--net=host` reachability caveat.
- **Tests:** `integration/mcptoolfilter_test.go`, `requireJail(t)`, serial (never `t.Parallel()`),
  mirroring `TestHTTPAuthProxyEndToEndLoopbackHTTP` (`integration/httpauthproxy_test.go`):
  - host-side synthetic Streamable HTTP MCP server with an invented `read` tool, an invented `write`
    tool, and a required upstream bearer token;
  - user `[allow.mcp_tools.<server>]` denies the write tool;
  - inside the real jail:
    1. inspect the rendered jail/agent MCP config and assert it points at the local proxy listener
       and contains neither the upstream URL nor the upstream bearer token;
    2. `curl` posts a raw `tools/call` for the denied write tool directly to the configured proxy
       endpoint (with no prior `tools/list`) -> receives `isError: true` naming the rule and
       `yolo allow` / `yolo request`, and the synthetic upstream recorded zero calls for the write
       tool;
    3. `curl` posts a `tools/call` for the allowed read tool -> succeeds and the synthetic upstream
       observed the host-injected bearer token;
    4. launch output carries the tool-filter posture line.
  - No agent CLI is started (repository rule: no agent tests).
- **Gates:** `go test -count=1 -run MCPToolFilter ./integration` (serial), and because Task 7
  touches the launch path, run the full integration suite at landing.
- **Limit to state in the commit body:** a nested jail runs `--net=host`, so it cannot prove the
  jail cannot reach the upstream directly; report `podman info --format '{{.Host.Security.Rootless}}'`
  and note that reachability isolation requires a real rootless host or CI.
- **Commit:** `test(integration): MCP tool filter enforces direct write refusal and host auth end to end`

## Ships with

- **Unit tests:** as listed per task; the
  [§4.4](external-tool-filtering.md#44-layer-resolution-order-ef-d6-ef-d7) worked-case table is the
  evaluator's acceptance test and stays in sync with the design (a row changed in the design
  changes the test in the same commit).
- **Fuzz:** `FuzzEvaluate` (Task 1) and the `internal/mcpproxy/proto` `tools/call` + `tools/list`
  parser fuzz target (Task 6), with checked-in seeds under `testdata/fuzz/` replayed by
  `just check-ci`.
- **Call-site regression pins:** Task 5 (launch posture disclosure + gate persistence), Task 6
  (direct `tools/call` refusal without `tools/list`), Task 7 (generated jail config never points
  directly upstream or exposes upstream tokens; `mcp-auth-broker` refuses direct header issuance
  for proxied jails), and Task 8 (real-jail end-to-end proof).
- **Docs:** `docs/reference/mcp-configuration.md` (tables, proxy routing, posture line);
  `docs/reference/config/editing.md` (`mcp_tools` verb forms);
  `userguide/reference/settings-per-setup.md` (one row per key, plus honest disclosure that under
  unconfined `yolo host` the agent can reach upstreams directly so filtering is advisory there).
- **Config reference:** `internal/cli/config_ref.txt` (Task 2).
- **Design ledger:** set `Built` in [`external-tool-filtering.md`](external-tool-filtering.md#6-decision-ledger)
  for [OQ-EF1](external-tool-filtering.md#OQ-EF1), [OQ-EF2](external-tool-filtering.md#OQ-EF2),
  [`EF-D3`](external-tool-filtering.md#EF-D3), [`EF-D6`](external-tool-filtering.md#EF-D6), and
  [`EF-D7`](external-tool-filtering.md#EF-D7) after Tasks 1–2;
  [OQ-EF5](external-tool-filtering.md#OQ-EF5) after Tasks 3 and 5;
  [OQ-EF3](external-tool-filtering.md#OQ-EF3), [OQ-EF4](external-tool-filtering.md#OQ-EF4),
  [`EF-D1`](external-tool-filtering.md#EF-D1), [`EF-D4`](external-tool-filtering.md#EF-D4), and
  [`EF-D5`](external-tool-filtering.md#EF-D5) after Tasks 6–8.
- **Roadmap:** update [the roadmap](../plans/roadmap.md#v0260--later-ranked-backlog-and-external-witnesses)
  as tasks complete; no per-commit changelog entry (written at release time).

## Don't

- **Don't export the hold out of `internal/callbroker`.** Copy its shape into `internal/mcpproxy`
  to avoid colliding with active call-broker work for a few dozen lines of code.
- **Don't enforce in rendered agent config** (a `disabledTools` list or similar). It is bypassable
  from inside the jail ([`EF-D5`](external-tool-filtering.md#EF-D5)); it may at most mirror hiding
  as a convenience in a later item.
- **Don't add an `mcp_tools` key under `mcp_servers.<name>`.** Rules live in `allow.mcp_tools` and
  `requests.mcp_tools` so the user/workspace split is structural, mirroring `http_proxy`.
- **Don't treat an absent user table as `deny`.** That is the operation-broker reading, and the
  design rejects it here because unmatched reads are allowed by default
  ([OQ-EF2](external-tool-filtering.md#OQ-EF2), [`EF-D7`](external-tool-filtering.md#EF-D7)).
- **Don't use `FileElicitation`** for a tool-call `ask` (see Traps).
- **Don't leave `internal/mcpproxy` opt-in per server.** Every granted remote MCP server in a
  confined jail must route through the host proxy in Task 7 so the default posture holds without
  silent bypass.
- **Don't add a new `cmd/` binary** for the proxy host or jail adapter; register
  `yolo internal daemon mcp-proxy` and reuse `yolo-jaild http-auth-proxy` /
  `http-auth-proxy-adapter`.

## Blockers

- **No external blockers remain.** All five tasks of
  [`generalized-service-sign-in-plan.md`](generalized-service-sign-in-plan.md) (`t1`–`t5`) and the
  standalone `internal/mcpproxy` package (`item-gme-mcp-proxy`) are already on trunk at
  `3fdc37d567a4`.
- **No design question is open:** the design's
  [Decision Ledger](external-tool-filtering.md#6-decision-ledger) holds every owner ruling and
  designer decision this plan builds on. Execution follows the internal task dependency order
  (1 -> 2, 3 -> 4, 5, 6 -> 7 -> 8).
