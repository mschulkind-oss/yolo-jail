---
title: "Plan: the remote mcp_servers form, then one MCP sign-in per user-level server for Codex (slice 1)"
date: 2026-11-04
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Tasks m1–m7; resolve the Codex native-origin proof gap and Mac witnesses as separate checks"
depends-on: [mcp-auth-sharing.md]
tags: [plan, mcp, oauth, credentials, broker, packs, loopholes, sharing]
summary: "Phase A (Tasks 1–6), Phase B foundations (Tasks 7–12, with the documented Codex native-origin proof boundary), and Phase D slice 1 (sign_in = once, Claude adoption, yolo mcp-auth header, yolo mcp-auth status for once rows, pi remote+header route, and graduated docs/reference/managed-mcp-sign-in.md withdrawing MA-D13/yolo mcp-auth login) are built on HEAD; Tasks m1–m7 remain."
---

# Plan: the remote `mcp_servers` form, then one MCP sign-in per user-level server for Codex (slice 1)

**Integrated source boundary (2026-11-05):** The selected `mcp-auth` pack and private launch-input producer feed the Codex store daemon; current-keeper identity, startup refusal/journaling, generation-reader leases, and guarded outcome retirement are integrated. Final-harvest success now requires the selected service's observed final stop, confirmed jail absence, and no observed harvest failure. A missing selected service, empty teardown, or unkept jail cannot publish `ok`; an observed harvest failure remains `failed` even when teardown follows a signal. Independent HIGH review accepted this targeted outcome closure, and the absence-guard regression exercises the actual final-harvest reader after a clean observed service stop. The broader composition review and matched-source combined gates remain. No real agent, credential, sign-in, provider, or MCP endpoint was used. This is not a claim of native sign-in adoption.

Codex's native key hashes empty headers, its native match returns only name and URL, and its stored entry has no sign-in header provenance. Therefore fresh native-origin proof is unavailable: unknown native entries are preserved but never promoted or shared, and fresh native sign-in harvest remains unsupported. The empty SAVE/LOAD headers and client-ID metadata do not prove native origin. Do not claim native B1/B2, rootless, macOS, or cross-backend behavior. Tasks 13–15 remain separate; native-origin support needs independently reviewed proof or an owner ruling.

**Earlier candidate notes (superseded):** The history below records design and implementation hand-off details; any statement that Task 12 is not integrated or that its producer/daemon are still to be built is historical. The boundaries above govern current status.

**Phase A boundary for the broker.** The effective merged MCP entry, not the raw project override,
is the identity input: `config.secureMCPServerMerge` and `packload.mergeMCPEntry` drop inherited
headers on URL/transport changes. `packload.ComposeMCPServers` composes pack entries and config;
`packload.MCPServerScopes(effective, userOnly)` returns `map[string]Scope` with `Level` and
`Reason`, after defaults for transport and headers. `configWhyMCPScope` emits `scope: unavailable` through `configWhyMCPJailUnavailable` in-jail when the immutable running pack selection cannot be proven; that is **not** evidence of user scope. A broker share producer must consume launch-time effective and user-only compositions
from a provable selection, and omit unproved entries instead of converting unavailable to user.
`luahook.WithheldRemoteMCPServers` and `entrypoint.remoteMCPNotices` report derives that cannot
render a transport; a withheld server is not an authenticated replica. The frozen generic
`launch_input` contract is connected to Task 12's selected MCP producer and daemon. The producer reads
the staged pack tree and approved effective/user-only MCP composition; unproved provenance yields no
shared entries. Tasks 13–15 remain separate.

**Design:** [`mcp-auth-sharing.md`](mcp-auth-sharing.md), every question ruled
([decision ledger](mcp-auth-sharing.md#decision-ledger)). The broker sits on the accepted host-broker
framework of [`../reference/pack-brokers.md` §5.1](../reference/pack-brokers.md#51-the-host-broker-framework). Its readout
feeds the accepted [`access-introspection.md` §6](../reference/access-introspection.md#6-the-access-readout).
[Coherence with the pack-broker design](#coherence-with-the-pack-broker-design) lists what each side
owes the other.

**Precedence.** The design wins on behavior. The tree wins on fact, for cosmetic drift only (a
moved line, a renamed helper with the same role): follow the tree and say so in the report. This
plan is advice and the first thing to be wrong; never twist the code to match it. **Stop and
report, do not commit,** when:

- a test does not fail the way its task predicts;
- a file the task names is dirty with someone else's work;
- a symbol the task names is gone;
- the fix needs a file outside the task's fence;
- a gate fails outside the task's scope.

**Terms used here.** Every term below is the design's
([§2](mcp-auth-sharing.md#2-vocabulary)) unless marked:

- *Sign-in*, *agent store*, *entry*, *canonical store*, *replica*, *user-level server*,
  *workspace server*, *unknown server*, *sign-in identity*: as defined there.
- *Host-broker framework*: as [`../reference/pack-brokers.md` §2](../reference/pack-brokers.md#2-terms) defines it.
- **Remote form** *(coined here)*: an `mcp_servers` entry with `url` instead of `command`.
- **Share file** *(coined here)*: the per-launch file the launch writes for the broker, naming
  each replica of this jail and the shared servers in it ([ID-4](#id-4)).
- **Identity digest** *(coined here)*: the hex SHA-256 of a server's sign-in identity in
  canonical JSON ([ID-3](#id-3)).
- **Liveness lock** *(coined here)*: the `flock` a running broker holds on its own share file's
  lock, which tells the other brokers its replicas are live ([ID-5](#id-5)).
- **Canonical JSON** *(coined here)*: object keys sorted, no whitespace, `<`, `>` and `&`
  unescaped, non-ASCII written as UTF-8. This is what `serde_json` writes for a `BTreeMap`, and
  so what Codex hashes into its store key ([ID-2](#id-2)).

**Gates every task uses.**

- `just format`, then the task's targeted `go test` lines.
- Before landing a commit that touches `cmd/` or `internal/`: `just check-ci`, plus the
  integration tests the task names. For a launch-path change, also run the nested-jail check
  from [AGENTS.md workflow step 2](../../AGENTS.md#testing--workflow): `just build-dev-bundle`, then run
  the emitted launcher by absolute path from a throwaway workspace.
- In this jail, run each integration test with `YOLO_NO_AUTO_IMAGE_REAP=1` set and
  `YOLO_ALLOW_MISSING_PROGRAMS` unset.
- `git add` every new file before an image build: nix sees tracked files only.
- End of task: `just done`, green.

## Map

| Path | Change |
| :--- | :--- |
| `internal/agentcfg/luahook/derive.go` | `DeriveCtx.RemoteMCPTransports`; the remote filter at the ctx boundary; `WithheldRemoteMCPServers`; `DeriveCtx.MCPSignInStore` (Task m3) |
| `internal/agentcfg/luahook/mcpauth.go` | new: `yolo.sha256`, `yolo.canonical_json`, `yolo.mcp_auth`; `MCPAuthKeys`, `MCPAuthMatch` |
| `internal/agentcfg/luahook/shippedpacks_test.go` | runs every shipped `mcp_auth` key function too |
| `internal/packdecl/packdecl.go`, `toml.go`, `kinds.go`, `mcpauth.go` (new) | the `mcp_remote_transports` pack key; the `mcp-auth` kind; `mcpEntryKeys` grows the remote keys |
| `internal/packdecl/parity_test.go`, `toml_test.go` | root-key list; grouped-kind coverage |
| `internal/setupcensus/`, `userguide/reference/settings-per-setup.md` | the `mcp-auth` kind's cells |
| `packs/releasedecode_test.go` | a `knownReleaseBreaks` row only if the release test asks for one |
| `internal/config/config.go`, `validate.go`, `schema.go` | the remote form's keys and checks |
| `internal/cli/config_ref.txt` | the `mcp_servers` section rewritten |
| `internal/config/brokerfence.go`, `mountsrequestbind.go` | the fence covers every selected host-daemon loophole's state directory |
| `internal/packload/mcpcompose.go`, `mcpscope.go` (new) | `MCPServerSources` treats `off` as removal; `MCPServerScopes` |
| `internal/cli/configwhy.go` | names a server's scope |
| `internal/entrypoint/prism.go`, `surfaceloop.go`, `mcp.go` | collect and print the remote-form notice once per server |
| `internal/entrypoint/packsurfaces.go`, `hostrender.go`, `packload` env composition | Phase A's `RemoteMCPTransports` wiring is built; Task m3 later adds `MCPSignInStore` |
| `packs/codex/derive.lua`, `packs/codex/pack.toml` | the remote form; `[[mcp_auth]]`; `needs` the `mcp-auth` pack; the file-store pin |
| `packs/claude/derive.lua`, `packs/claude/pack.toml` | the remote form |
| `packs/opencode/derive.lua`, `packs/opencode/pack.toml` | the remote form |
| `packs/mcp-auth/` | new pack: `pack.toml`, `loopholes/mcp-auth-broker/loophole.toml`, `README.md` |
| `packs/embed.go` | embed `mcp-auth/` if the embed list is explicit |
| `internal/mcpauth/` | new: records, canonical store, lock protocols, the seed and adopt planners, store adapters |
| `internal/mcpauthdaemon/` | new: the daemon (`Main`, self-check, watch, propagate, refresh, the status handler) |
| `internal/internaldaemon/internaldaemon.go` | `case "mcp-auth-broker"`; the usage line |
| `internal/loopholedecl/` | Integrated source implements the generic `launch_input` host-daemon key and `{launch_input}` token |
| `internal/cli/run/brokeredscope.go`, `loopholesruntime.go`, `mcpauthshare.go` (new) | Integrated generic keeper delivery, selected MCP share producer and daemon; existing `{repository_scope}` remains brokered-specific |
| `internal/cli/run/unknownlaunchenv.go` | `YOLO_SERVICE_MCP_AUTH_BROKER_ENDPOINT` |
| `internal/brokeraudit/brokeraudit.go`, `internal/cli/audit.go` | `Event.Server`, `Event.Generation`; how `yolo audit` renders an event with no argv |
| `internal/cli/mcpauth.go` (new), `dispatch.go`, `cli.go`, `help.go`, `subhelp.go` | `yolo mcp-auth status` |
| `integration/mcp_test.go` | the remote form reaches Codex; copilot is told |
| `integration/mcpauth_test.go` | new: seed and harvest through a real Codex jail |
| `docs/reference/mcp-configuration.md`, `userguide/` MCP pages, `docs/reference/loophole-system.md` | the new form, scope, the broker |

## Reuse before you write

- **The ctx boundary filter.** `eligibleMCPServers`, `withheldMCPServers` and
  `WithheldMCPServers` in
  [`internal/agentcfg/luahook/derive.go`](../../internal/agentcfg/luahook/derive.go) are the
  exact shape the remote filter takes: a pure rule over the table and one `DeriveCtx` fact,
  applied in `buildDeriveCtxTable`, with an exported reporter that the boot's drop notice reads.
  Put the remote rule beside them and run it in the same place, before `withoutProvidesKey`.
  Read that function's comment before moving anything: `requires_env` and `provides` are
  stripped at different layers on purpose.
- **The pack-wide key precedent.** `needs` ([`internal/packdecl/needs.go`](../../internal/packdecl/needs.go))
  and `session_homes` (`sessionhome.go`) are pack-wide keys with their own decode, their own
  validation and an entry in `isGroupedKind`'s exclusion list. `mcp_remote_transports` copies that shape.
- **The one-named-entry kind.** `KindMCP` in
  [`internal/packdecl/kinds.go`](../../internal/packdecl/kinds.go) is the closest sibling to
  `mcp-auth`: copy its `footprints` row, its `[[mcp]]` decode and its tests.
- **Beneath-root file access into jail-writable state.** `paths.OpenWorkspaceStateSubdir`,
  `paths.OpenStateSubdirRoot`, `paths.ReadRegularFileBeneath` and
  `paths.WriteRegularFileBeneath` in
  [`internal/paths/statefile.go`](../../internal/paths/statefile.go). The write truncates in
  place and keeps the inode, which is also how Codex writes its store. Use these for every
  replica read and write; never `os.WriteFile`.
- **The read-modify-write over a shared agent file.** `claudeview.UpdateSharedFile` in
  [`internal/claudeview/claudeview.go`](../../internal/claudeview/claudeview.go) is the shape
  (open the root, lock, read, mutate, write beneath). Do not reuse its lock: see
  [Traps](#traps).
- **The daemon's shape.** Mirror
  [`internal/openaiauthdaemon/main.go`](../../internal/openaiauthdaemon/main.go):
  - flags parsed in `Main`, with `--self-check` the only mode that needs no `--socket`;
  - `hostservice.ServeFrontedUnix` for the jail-facing socket;
  - `hostservice.ExitStateDirRetired` when the state directory is retired;
  - the graded `OK:`/`NOTE:`/`FAIL:` self-check lines that `yolo check` reads.

  `Session.JailID` from the preamble is the host-asserted jail; `Session.JSON` and
  `Session.Exit` answer.
- **The loophole manifest.** Copy
  [`packs/claude-auth/loopholes/claude-oauth-broker/loophole.toml`](../../packs/claude-auth/loopholes/claude-oauth-broker/loophole.toml):
  `lifecycle = "spawned"`, `transport = "loopback-tls"`, a `doctor_cmd`, and a `[host_daemon]`
  with `publishes = "socket"` and `detach = true`. The `{state}` token
  (`loopholedecl.TokenState`) already expands to `loopholes.StateDirFor(name)`, which is
  `~/.local/share/yolo-jail/state/<name>`: the design's canonical-store directory.
- **The per-launch file a daemon is handed.** `writeScopeFiles`, `scopeTokenArg` and
  `removeScopeFile` in
  [`internal/cli/run/brokeredscope.go`](../../internal/cli/run/brokeredscope.go), and the spawn
  loop in `startLoopholesMatching` that removes the file when the daemon stops. The share file
  takes the same lifecycle through the same map ([ID-4](#id-4)).
- **Workspace-home path mapping per backend.** `wsStateHomeRel` in
  [`internal/cli/run/prepare.go`](../../internal/cli/run/prepare.go) maps a home-relative path
  to its place under `<ws>/.yolo/home`: the dot is stripped on podman, kept on Apple Container.
- **The integration fixture for a host broker.** `TestOpenAIAuthBrokerRoundTripsAnImportedToken`
  in [`integration/openaiauth_test.go`](../../integration/openaiauth_test.go):
  - `packHome` writes the user config;
  - `macArchivePrivateState` gives the test a private state directory;
  - `loopholes.StateDirFor` names the state path;
  - the in-jail probe compares tokens by hash, so the log never holds one;
  - `kvLine` reads the probe's output.

  The new broker test is that test's twin.
- **Audit.** `brokeraudit.Open(path, warn)` and the `Event` struct in
  [`internal/brokeraudit/brokeraudit.go`](../../internal/brokeraudit/brokeraudit.go); the log
  path is the one `yolo audit` reads (`paths.BrokerDir()` plus `audit.jsonl`).

## House style that isn't obvious

- **Every stop names its next step**
  ([happy path](../reference/happy-path-principle.md)): every launch line, refusal and
  self-check `NOTE:`/`FAIL:` in this plan ends with the command or the person that fixes it.
  `internal/cli/hintcommands_test.go` fails any message string naming a `yolo …` command that
  does not exist; `yolo mcp-auth status` and `yolo mcp-auth header` are already registered on HEAD.
- **Config errors are prefixed `config.mcp_servers.<name>`**, as `validateMCPServers` already
  writes them.
- **A derive cannot load another file** (the Lua sandbox has no `require` and no `io`), so a
  helper two derives need is a core `yolo.*` function, never a shared Lua file.
- **Comments in this repository state the why**, with the design id. Match the surrounding
  density; do not add a header block to a file that has none.

## Traps

- **An array-valued top-level manifest key is read as a contribution kind** unless
  `isGroupedKind` in [`internal/packdecl/toml.go`](../../internal/packdecl/toml.go) lists it.
  `mcp_remote_transports = ["http"]` would silently become an unknown kind
  `mcp-remote-transports`. Add it to the exclusion list in the same commit.
- **`[[mcp_auth]]` becomes kind `mcp-auth`** through `groupKind`'s underscore-to-hyphen rewrite,
  but only once `footprints` knows `mcp-auth`. Until then it decodes as an unknown kind and is
  skipped with a warning, not refused.
- **`TestEveryPackKindHasACellOnEverySetup`** (`internal/setupcensus`) and the user-guide table
  in [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md) fail on a new
  kind until it has a cell for every backend and notch. That is intended: write the cells, do
  not exempt the kind.
- **`TestTheMCPKindCarriesEveryMCPServerKey`** fails when `knownMCPServerKeys` gains a key that
  `packdecl.mcpEntryKeys` lacks. The pack `[[mcp]]` kind must take the remote keys too: design
  [§5](mcp-auth-sharing.md#5-which-servers-are-user-level) makes a selected pack's server user-level.
- **Go's JSON encoder escapes `<`, `>` and `&`, and `json.Encoder` appends a newline.**
  `serde_json` does neither. A canonical-JSON helper built on `json.Marshal` produces a
  different Codex key for any URL containing `&`. Use an `Encoder` with `SetEscapeHTML(false)`
  and trim the newline. Task 7's second test vector catches this.
- **Codex hashes `headers: {}` always**, whatever headers the server has. Its key is
  `<name>|<first 16 hex of sha256(canonical JSON of {"type":"http","url":U,"headers":{}})>`, and a
  `local:` prefix is stripped from the name first. Headers are part of yolo's sign-in identity
  ([design §2](mcp-auth-sharing.md#2-vocabulary)) but not part of Codex's key. The share file
  carries both.
- **Codex removes `.credentials.json` when its last entry goes, and an empty file fails its
  parse.** A missing store reads as empty. The broker creates the file only when it has an entry
  to write, and deletes it when its write would leave `{}` (`empty_store = "delete"`).
- **Codex's `expires_at` is milliseconds since the epoch**, `Option<u64>`, and its
  `refresh_token` is `#[serde(default)]`: an entry with no `refresh_token` key parses. The entry
  calls its URL `server_url`, not `url`. All of this is from `codex-rs/rmcp-client/src/oauth.rs`
  at tag `rust-v0.166.0`.
- **Do not reuse `claudeview.acquireStorageLock`.** When its wait runs out, it writes without
  the lock. Design [§12](mcp-auth-sharing.md#12-forbidden-behavior) forbids that: a replica
  whose lock cannot be taken is retried and never written.
- **The jail can plant a symlink anywhere under `<ws>/.yolo/home`**, including at the store, at
  the lock file, or at `mcp-oauth-locks/` itself. Open the lock file beneath the root too, with
  no-follow semantics. `os.Root.MkdirAll` (Go 1.25+) creates `mcp-oauth-locks/` beneath the root.
- **No fsnotify is vendored.** A Linux watch uses `unix.InotifyInit1` directly, as
  [`internal/nixroots/watch_linux.go`](../../internal/nixroots/watch_linux.go) does. Watch the
  store's **directory**: Codex deletes and recreates the file. Every platform keeps the 30 s
  poll as the floor. A new dependency needs `go mod vendor` committed, or the hermetic image
  build breaks while `go test` passes.
- **A new `YOLO_SERVICE_<SLUG>_ENDPOINT` must join the hand-kept list** in
  [`internal/cli/run/unknownlaunchenv.go`](../../internal/cli/run/unknownlaunchenv.go), or a
  nested launch warns about an unknown variable its user cannot unset.
- **Apple Container admits host daemons by name.** `HostServiceAdmittedOn` in
  [`loopholesruntime.go`](../../internal/cli/run/loopholesruntime.go) admits only
  `openai-auth-broker` (and the Claude broker under the credential view). Phase B does not admit
  `mcp-auth-broker`: the inert line from `backendInertReason` (`loopholeinert.go`) is what that
  backend shows, beside the launch block's own line.
- **The spawn loop names one loophole already** (`openaiauth.LoopholeName`, for a migration). Do
  not add a second name switch for this broker. The share file's producer is chosen by the
  manifest's `launch_input` key ([ID-4](#id-4)).
- **Integration tests in this jail run the image reaper through the host's nix daemon** unless
  `YOLO_NO_AUTO_IMAGE_REAP=1` is set. The jail also exports `YOLO_ALLOW_MISSING_PROGRAMS=1`,
  which fails three `internal/cli` tests and leaks into launches: unset it for the gate.
- **An official pack declares no `binaries`**
  ([OQ-BP8](../reference/pack-binaries.md#OQ-BP8)). The daemon is `yolo internal daemon
  mcp-auth-broker`, and the in-jail client is the `yolo mcp-auth` verb.

## Implementation decisions

Each decision is one-answer within the design's rulings. Each says why it holds and how to
reverse it.

- <a id="id-1"></a>**ID-1. A pack declares its remote form with the pack-wide key `mcp_remote_transports`.**
  Its value is the list of `transport` values its derive renders: `["http"]` for Codex (Codex has
  no SSE transport), `["http", "sse"]` for Claude and opencode. Core withholds, at the ctx
  boundary, every remote server whose transport is not in the list, so a derive never sees a
  server it would render wrong.
  - *Why:* the drop notice must know what was withheld without running the script
    (`WithheldMCPServers` takes only the ctx), and four shipped derives copy entries verbatim, so
    a server handed to them would land in the wrong dialect.
  - *Reverse by:* deleting the key; every derive then sees every server.
- <a id="id-2"></a>**ID-2. Lua gets three core functions.** `yolo.sha256(s)` returns lowercase
  hex. `yolo.canonical_json(v)` returns canonical JSON (see *Terms*). `yolo.mcp_auth(agent,
  { key = fn, match = fn })` registers the design's `mcp_auth_key` and `mcp_auth_match`.
  `canonical_json` writes a Lua table whose keys are exactly 1..n (n ≥ 1) as an array, and every
  other table, the empty one included, as an object: an empty JSON object is what Codex's key
  hashes, and no shipped key function needs an empty array.
  - *Why:* the functions are registered, not bare globals, because every other derive entry
    point is a `yolo.*` registration and `guardUnknownAPI` already stubs unknown members.
  - *Reverse by:* none needed; they are additive.
- <a id="id-3"></a>**ID-3. The identity digest** is `yolo.sha256` over
  `canonical_json({url, transport, headers, client_id})`, after defaults: `transport` is `"http"`,
  `headers` is `{}`, and `client_id` is `""` when there is no `oauth.client_id`. It is the second
  half of the canonical record's key
  ([design §7](mcp-auth-sharing.md#7-the-canonical-store)).
  - *Reverse by:* a store `version` bump that rekeys records.
- <a id="id-4"></a>**ID-4. The launch writes one share file per jail**, at
  `<state>/replicas/<container name>.json`, and hands it to the daemon through
  `launch_input = "mcp-auth-share"` in `[host_daemon]` and the `{launch_input}` token in its
  `cmd`. The set of producers is closed and core-owned; `mcp-auth-share` is its only member. The
  share files in `replicas/` are the design's registry
  ([§8](mcp-auth-sharing.md#8-the-broker)). The share file is written before the spawn and
  removed after the daemon exits, through the map `writeScopeFiles` fills.
  - *Why:* the launch, not the daemon, holds the composition, the backend's path mapping, and
    the Lua state that computes agent keys.
  - *Reverse by:* folding the producer into the framework's generic scope token once
    [`../reference/pack-brokers.md`](../reference/pack-brokers.md) has one (see
    [coherence](#coherence-with-the-pack-broker-design)).
- <a id="id-5"></a>**ID-5. A replica is live while its daemon holds the liveness lock.** Each
  daemon takes a `flock` on `replicas/<container name>.lock` before it seeds and holds it for life.
  - A propagating daemon writes only the replicas whose lock it cannot take, and that test is a
    positive proof: the lock is held, so the daemon is running.
  - A share file whose lock is free and whose `written_at` is more than 10 minutes old is stale,
    and the daemon that finds it removes it.
  - No daemon asks the container runtime anything.
- <a id="id-6"></a>**ID-6. Each per-jail daemon refreshes the records its own share file lists**,
  under the record's refresh lock, re-reading the record after taking it. N jails sharing one
  record therefore make one refresh per expiry window: the first daemon refreshes it, and the
  others see the new expiry and skip. This is [HD-R1](../reference/host-daemon-ownership.md#HD-R1)'s argument
  (a lock, not a singleton).
- <a id="id-7"></a>**ID-7. The daemon seeds before it binds its socket.** The spawn's readiness
  wait is the endpoint becoming connectable, so the agent cannot start before its seed is
  written. The seed is bounded by the 10 s lock wait per replica. A replica it cannot lock gets no
  seed, and the launch block says so.
- <a id="id-8"></a>**ID-8. `yolo mcp-auth status` has two readers.** On the host it reads the
  canonical store and `replicas/` directly, under the canonical lock taken shared, with no daemon.
  In a jail it asks this jail's daemon with the request `{"op":"status"}` over
  `YOLO_SERVICE_MCP_AUTH_BROKER_ENDPOINT`. Both render one object, `yolo.mcp-auth.status/1`
  (Task m2 populates `"agents"`; `once` rows are already populated on HEAD). That object is also the readout line
  [`access-introspection.md`](../reference/access-introspection.md#61-what-it-holds) asks for.
- <a id="id-9"></a>**ID-9. The mount fence covers every selected host-daemon loophole's state
  directory**, not only `brokered` ones. A `mounts` source that is, contains or lies inside
  `loopholes.StateDirFor(name)` is refused from workspace config and disclosed from user config,
  through `brokerMountFences`.
  - *Why:* before this fence, a read-only `mounts` of `~/.local/share/yolo-jail/state` was refused
    by nothing (the refusal set covers read-write sources only). That left the Claude and OpenAI
    brokers' canonical logins exposed and would also have left this design's canonical store exposed.
  - *Not reversed by `credential_paths`:* the pack-broker framework adopts this rule as its fence
    and adds declared `credential_paths` on top ([BX-D11](../reference/pack-brokers.md#decision-ledger)), so the
    state-directory fence stays whole.
  - *Built:* the resolver carries each selected host daemon's state directory to
    `brokerMountFences`, which checks read-only and writable mounts. Target config and mount
    integration tests pass; the root's combined `check-ci`, full integration suite and census
    remain outstanding.
- <a id="id-10"></a>**ID-10. Audit events** carry `service = "mcp-auth"`, `event` set to one of
  `adopt`, `refresh`, `sign-out`, `dead`, `seed`, `harvest` (and `header`, in phase D), plus the
  new `server` and `generation` fields, the host-asserted jail and the workspace. They never
  carry a token, a fingerprint of a refresh token, or an entry body. `seed` and `harvest` are
  logged only when they write.
- <a id="id-11"></a>**ID-11. `transport` defaults to `"http"`; `url` must be `https://`, or
  `http://` with a loopback host** (`localhost`, `127.0.0.1`, `[::1]`). The MCP authorization
  specification requires this.
- <a id="id-12"></a>**ID-12. A write into an adoption source takes the agent's own lock or does
  not happen.** Claude's `proper-lockfile` directory (`.storage-write.lock`, stale after 15 s) is
  taken by `mkdir` with a bounded wait; a stale empty directory is broken, anything else at the
  name is refused. The write is an exclusive temp file, `fsync`, then `rename`, opened beneath
  the store's directory so a link at the name is refused. A store that does not parse is never
  written and never read as a sign-out ([OQ-MA4](mcp-auth-sharing.md#decision-ledger)).
  (`internal/mcpauth/source.go`.)
- <a id="id-13"></a>**ID-13. Adoption is a successful first refresh.** The broker redeems the
  source entry's refresh token once; only then does it commit the canonical record, and only
  after that does it strip the refresh token from the source entry
  ([MA-D17](mcp-auth-sharing.md#decision-ledger)). A definitive refusal leaves the source
  untouched and the token is remembered in memory by its SHA-256 only, so no pass redeems it
  again; a transient failure backs off 30 s, 1, 2, 5 min
  ([§8.4](mcp-auth-sharing.md#84-refresh-the-broker-is-the-single-refresher)). The record keeps the SHA-256 of
  the token it adopted, so a source entry still holding a spent token is written over, never
  redeemed.
- <a id="id-14"></a>**ID-14. Matching is by URL and issuer through the pack's `match`, and the
  latest expiry wins.** The Claude match returns `serverName` (or the name in the key),
  `serverUrl` and `issuer`, so `plugin:slack:slack` matches `[mcp_servers.slack]`. The issuer is
  taken from discovery of the CONFIGURED URL (RFC 9728, then RFC 8414 and OpenID discovery),
  never the entry's `discoveryState`; discovery and refresh follow no redirect and use `http://`
  only to loopback ([ID-11](#id-11)). Write-back goes to the adopted entry's key only.
- <a id="id-15"></a>**ID-15. The one-sign-in records live in `<state>/once/records.json`**, a
  canonical store of their own beside the replica store, with the same lock, generations and
  per-record refresh lock ([ID-6](#id-6)); the refresh-lock name derives from the store's
  filename. A response with no `expires_in` is taken as one hour. A dead record clears its
  tokens and removes the source entry only when that entry still holds the record's own access
  token.
- <a id="id-16"></a>**ID-16. The one-sign-in tier is on only where Claude's store is the
  machine-wide bridge file** (CL-D22): the launch hands the broker the source when the shared
  credential directory the launch resolved equals the pack's `shared_credentials` store. In
  credential-view mode it is off, and the launch line says so; on Apple Container, podman on
  macOS and macos-user the launcher runs it instead ([ID-19](#id-19), [ID-20](#id-20)). The broker polls every 30 s after readiness, so an unreachable authorization server never
  delays a launch. `packs/claude` now `needs` `mcp-auth`, as `packs/codex` does, so every Claude
  launch selects the broker; with no `sign_in = "once"` server its share names nothing and it
  does no work.
- <a id="id-17"></a>**ID-17. The [OQ-MA3](mcp-auth-sharing.md#decision-ledger) disclosure is
  printed with the one-sign-in line**, the one launch where Claude's machine-wide MCP store is
  being acted on; a launch with no `sign_in = "once"` server prints nothing new.
- <a id="id-18"></a>**ID-18. A one-sign-in record names the store it was adopted from**
  (`source_dir`), and only that store losing the entry is a sign-out
  ([OQ-MA4](mcp-auth-sharing.md#decision-ledger)). One machine can hold several Claude stores (the
  jails' bridge file, a macos-user account's), and a store that never signed in to a server does
  not hold its entry. A record from before this field carries none, and any source's loss still
  counts for it. `TestOnceASecondStoreWithoutTheEntryIsNotASignOut`.
- <a id="id-19"></a>**ID-19. On Apple Container and podman on macOS, the launcher runs the tier at
  the launch boundary**, not an admitted daemon: one pass before a fresh jail's container starts
  (`runContainer`), and one in the keeper's `endJail` once the container is confirmed gone. A lock
  across the VM share is unmeasured ([§8.5](mcp-auth-sharing.md#85-launch-boundary-only)), and the
  jail could not reach a daemon anyway. Each pass is the daemon's own code
  (`mcpauthdaemon.BoundaryPass`), with its canonical store, record lock and audit log, bounded by a
  30 s failure guard. A sign-in made while a jail runs is taken over at the next start or end, and
  the start line says so. `snapshotLaunchMCPSelection` freezes the proven composition on these
  backends whenever the config has a `sign_in = "once"` server, as it does for an admitted broker.
  `TestAppleContainerLaunchRunsTheOneSignInPassAtStart`,
  `TestKeeperRunsTheOneSignInPassOnceTheJailIsGone`.
- <a id="id-20"></a>**ID-20. On macos-user the launcher runs the daemon's poll for the session's
  length**, then one last pass (`startOnceSession` around `MacosUserRun`). One kernel, so Claude's
  lock directory holds between the host and the sandbox ([§10](mcp-auth-sharing.md#10-parity-every-backend-and-notch),
  *Live sync*), and the launcher lives exactly as long as the session. The poll's lines go to the
  launch log while the agent holds the terminal. The source is the session's bridge file under
  its shared home (`macosuser.LaunchHomes(...).Shared`): the yolo account's home in the account
  mode, carried as `SharedCredentialHome`. Whether that Claude uses the file and not the Keychain,
  and whether the host can write the account home, are [Mac witnesses](mcp-auth-sharing.md#mac-checks).
  `TestMacosUserSessionKeepsTheOneSignInForItsLength`.
- <a id="id-21"></a>**ID-21. At `yolo host` on Linux the launcher runs the tier for the
  session's length, on the real home's Claude store** ([OQ-MA10](mcp-auth-sharing.md#OQ-MA10)),
  as [ID-20](#id-20) does for macos-user: the daemon's poll while the host program runs, then one
  last pass. The source store is `~/.claude` (the file `~/.claude/.credentials.json`), and the
  record's `source_dir` names it ([ID-18](#id-18)), so a jail's bridge file that never held the
  entry is not a sign-out. Writes follow [ID-12](#id-12): Claude's own `.storage-write.lock`, a
  read-modify-write of the one `mcpOAuth` entry, never through a symlink. It is on by default, with
  no opt-in key. On darwin the launch keeps the not-kept line, naming the Keychain as the reason.
  **Built (2026-11-12)**, with these implementation decisions:
  - *One poll.* The macos-user session's poll is now `run.OnceSession` (`Start` returns the stop
    that runs the last pass), and `startOnceSession` and the host launch both use it.
    `run.HostOnceSession` builds the host's share: the user-scope config and selection the host
    launch composed from, every server user-level
    ([§5](mcp-auth-sharing.md#5-which-servers-are-user-level)), and one source, the
    launched program's own pack's store under the real home. Another program's launch
    (`yolo host -- pi`) writes nothing into `~/.claude`.
  - *Resident, not exec.* A host launch that keeps the tier runs the program as its child
    (`launchservice.RunAgent`, as the launch-owned services path does) instead of exec'ing it,
    because the poll needs a process that lives as long as the program; the launch line says so.
  - *Not under the credential view.* When the program's environment sets
    `CLAUDE_SECURESTORAGE_CONFIG_DIR` (the host credential view, CL-D27, or the user's own
    shell), Claude's store is not `~/.claude`, so the tier is not kept for that launch and the
    line names the variable, as [ID-16](#id-16) turns it off in a jail's credential-view mode.
  - *Lines.* The poll's lines go to the host launch log (`host-launch.log`) while the program
    holds the terminal; the audit's jail field reads `host`.
  - *Canonical-only tier, per [HMA-D2](host-mcp-auth-delivery.md#HMA-D2).* Two launches now keep a
    `Sources: []` `OnceSession` that never opens an agent's native store: a non-source header
    consumer such as `yolo host -- pi` (`run.HostOnceHeaderSession`, no native store to adopt from),
    and a source launch whose native store is uncapturable (the credential view, or a locked macOS
    Keychain). The session refreshes the user's existing canonical records for the header command
    and says on stderr that native-store capture is off for that launch. The same `Sources: []`
    rule covers the early pre-launch pass before the apply gate ([HMA-D3](host-mcp-auth-delivery.md#HMA-D3)).

  `TestHostLaunchOnLinuxKeepsTheOneSignInForTheSession`,
  `TestHostOnceSessionAdoptsFromTheRealHomesClaudeStore`,
  `TestHostLaunchOnAMacSaysTheOneSignInIsNotKeptHere`,
  `TestHostOnceSignInIsNotKeptUnderTheCredentialView`. The owner ran the end-to-end check on a
  Linux host on 2026-11-13: one `/mcp` Slack sign-in in `yolo host -- claude`, `yolo audit --service
  mcp-auth` showing `adopt slack (generation 1)`, and `~/.claude/.credentials.json`'s Slack entry
  with no `refreshToken`.
- <a id="id-22"></a>**ID-22. `yolo mcp-auth header <server>` is the header route's one verb**
  ([§9.6](mcp-auth-sharing.md#96-delivery-routes)). Its stdout is the whole
  Authorization value, `Bearer <token>`, which is what pi's `!command` header expects. **Built
  (2026-11-12)**, with these implementation decisions:
  - *In a jail* it sends `{"op":"header","server":<name>}` to this launch's broker over
    `YOLO_SERVICE_MCP_AUTH_BROKER_ENDPOINT`. With that variable unset, it exits 1 and names the
    `mcp-auth` pack. *On the host*, where no broker runs for the caller, it answers itself. It
    reads the broker's own canonical store (`mcpauthdaemon.HostHeader`), over the user-scope
    composition `yolo host` launches with (`run.HostHeaderShare`). Main routes the verb before
    the banner, as it does `yolo gh`.
  - *What it serves.* It serves only a name in the share's `once` list. That list is
    `run.onceServersOf`: the user's own `sign_in = "once"` servers, with their identity. Any other
    name exits 2 and names `yolo config set mcp_servers.<name>.sign_in once --user`. A workspace
    that redefines such a server takes it out of the list, as [§5](mcp-auth-sharing.md#5-which-servers-are-user-level)
    rules. pi's header command then fails, and pi reports the server as failed.
  - *Refresh.* `OnceBroker.Header` refreshes first when under five minutes
    (`mcpauth.HeaderMargin`) remain. It uses the poll's own refresh, under the record's lock,
    with the record re-read inside it. The fresh token is written back to the record's origin
    store when this broker has that store as a source. A transient refresh failure still hands
    over a token that has not expired. An expired one is refused. Each token handed over writes
    the `header` audit event, which never carries the token.
  - *A share with no source still serves.* The share's `once` list is filled even when there is
    no store to adopt from: Claude under the credential view, say, or pi beside the `mcp-auth`
    pack with no Claude.
    Nothing adopts or writes back without a source, so adoption still needs both a server and a
    store (`run.onceShare`). The header route reads a sign-in that another jail's broker, or
    `yolo host`, adopted.
  - *Each request gets its own `OnceBroker`.* Its backoff and refusal maps are not shared between
    concurrent requests; the record's lock orders the refreshes.

  `TestOnceHeaderHandsOverTheCurrentToken`, `TestOnceHeaderRefreshesATokenAboutToExpire`,
  `TestOnceHeaderRefreshesWithNoSource`, `TestOnceHeaderRefusesAServerNotSignedIn`,
  `TestOnceHeaderTransientFailureKeepsAValidTokenAndRefusesAnExpiredOne`,
  `TestTheBrokerAnswersTheHeaderOp`, `TestTheHeaderOpAuditsEachTokenItHandsOver`,
  `TestHostHeaderServesTheCanonicalSignIn`,
  `TestMCPAuthShareNamesTheOneSignInServersForTheHeaderRouteWithNoSource`,
  `TestMCPAuthHeaderExchangePassesTheBrokersAnswerThrough`,
  `TestMCPAuthHeaderInAJailWithNoBrokerSaysSo`, `TestMCPAuthHostHeaderComposesTheUsersOwnConfig`,
  `TestMCPAuthHeaderThroughMainPrintsOnlyTheHeaderValue`.
- <a id="id-23"></a>**ID-23. A derive learns where the header route can answer from
  `ctx.mcp_one_sign_in`.** **Built (2026-11-12)** for pi:
  - *Where.* `luahook.DeriveCtx.MCPHeaderRoute` is set by entrypoint's `mcpHeaderRoute`. It is
    true in a jail when the broker's endpoint variable is set, which means a podman jail on Linux
    that selects the `mcp-auth` pack (the `claude` pack needs it). It is true at the host on
    Linux. It is false on Apple Container and macos-user. In those places nothing would answer the
    command, or nothing takes a sign-in over, so the agent keeps its own sign-in. The host on a Mac
    was excluded here too; [`HMA-D1`](host-mcp-auth-delivery.md#HMA-D1) supersedes that exclusion,
    and the header route is true at the Mac host.
  - *What a derive sees.* `ctx.mcp_one_sign_in` maps each delivered remote server with
    `sign_in = "once"` to `{ header_command = "yolo mcp-auth header <name>" }`. It is read before
    `sign_in` is stripped from `ctx.mcp_servers`.
  - *pi's render.* pi writes the server as `url`, the user's other headers, and
    `Authorization = "!yolo mcp-auth header <name>"`. It drops any other-cased `authorization`
    header and writes no `oauth` table. pi starts no sign-in for a server with an Authorization
    header (its `usesOAuth` is false). So pi keeps nothing in `~/.pi/agent/mcp-auth.json` for that
    server. The pi lock fix in phase C (`session_homes` link to `mcp-auth.json`) is therefore not
    a precondition of this route. It is still needed for pi's own sign-ins.
  - *Codex is not built.* The installed Codex 0.145.0 has no `http_headers_helper`, so there is
    no command-backed header to render (blocker B2's class).

  `TestPiMcpTakesTheHeaderRouteForAOneSignInServerWhereTheBrokerRuns`,
  `TestMCPHeaderRouteAtEachNotch`.
- <a id="id-24"></a>**ID-24. pi's remote form is streamable HTTP only.** `packs/pi/pack.toml`
  declares `mcp_remote_transports = ["http"]`. Stock pi 1.0.1 rejects SSE, so an `sse` server is
  withheld from pi, with the boot notice naming it. `derive.lua`'s `pi_mcp_servers` maps yolo's
  form to pi's:
  - `url` is written, and no `type` (a `url` selects streamable HTTP);
  - `headers` is copied verbatim, so `${VAR}` stays for pi;
  - `oauth.client_id` becomes `clientId`, and `callback_port` becomes `callbackPort`;
  - the `scopes` list is joined into pi's one space-separated `scope`;
  - no client secret is ever written.

  **Built (2026-11-12).** `TestPiMcpRendersARemoteServerInPisOwnForm`.

## Completed (integrated on HEAD)

- **Phase A (Tasks 1–6):** remote `mcp_servers` form (`url`, `transport`, `headers`, `oauth`), Codex/Claude/opencode/pi remote renders, scope attribution (`packload.MCPServerScopes`), and `yolo config why`.
- **Phase B foundations (Tasks 7–12):** Lua helpers (`yolo.sha256`, `yolo.canonical_json`, `yolo.mcp_auth`), `[[mcp_auth]]`, broker mount fence (`ID-9`), audit events without argv (`ID-10`), canonical store & Codex adapter & pure planners, `packs/mcp-auth/`, `mcp-auth-broker` daemon with launch-input share producer, seed at start and harvest at stop (preserving the documented Codex native-origin proof boundary).
- **Phase D slice 1 & graduated `docs/reference/managed-mcp-sign-in.md`:** `sign_in = "once"`, Claude adoption/refresh/write-back/sign-out (`ID-12`–`ID-18`), `yolo mcp-auth header` (`ID-22`), `yolo mcp-auth status` (`once` rows only; `"agents"` is still `[]`), pi remote+header route (`ID-23`–`ID-24`), and Apple Container / podman-on-macOS / macos-user / Linux `yolo host` modes for `once` (`ID-19`–`ID-21`).
- **Withdrawn / out-of-scope / separate owner checks:** `yolo mcp-auth login` (`MA-D13`) is withdrawn by `MS-R2` in [`managed-mcp-sign-in.md`](../reference/managed-mcp-sign-in.md#MS-R2); `yolo mcp-auth logout` is not part of [§9.7](mcp-auth-sharing.md#97-refresh-sign-out-and-where-it-cannot-work); Mac witnesses (`ID-19`, `ID-20`) and native Codex runtime witnesses remain separate owner checks.

## Tasks

### Task m1: Live sync between running Codex jails — watch, adopt, propagate

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/mcpauthdaemon/`, `internal/mcpauth/lock.go`, `integration/mcpauth_test.go`, `internal/entrypoint/brewlauncher_test.go`, `internal/entrypoint/programcompatibility_test.go`, `internal/cli/run/` (test files only)
- **Creates:** `internal/mcpauthdaemon/sync_test.go`
- **Gate repair (design seat, 2026-12-26; the owner may overturn it):** earlier attempts built the sync and then stopped, because the `go-affected` gate check (short tests for the packages a change can affect) failed on four tests outside the MCP code. Start from the preserved attempt your brief names, keep its sync work, and repair these tests in this task:
  - `TestBrewTapLauncherExecsDeliveredBinaryAndChecksReadiness` and `TestShippedCopilotVersionCompatibilityTriesProbeAlternatives` (`internal/entrypoint`) fail because they inherit `YOLO_NO_LAUNCH_FLAGS=1` from the worker's environment. The variable makes a launcher omit its default flags ([`brewTapLauncher`](../../internal/entrypoint/brewlauncher.go)), and both tests expect those flags. Without the sync change, both pass with the variable set to `0` and fail with it set to `1`. Have each test set `YOLO_NO_LAUNCH_FLAGS` to `0` for the launcher it starts.
  - `TestAnAttachNeedingAnUnstartedAdapterTakesTheSkewDisposition` and `TestTheBriefingStatesASharedNetwork` (`internal/cli/run`) pass alone, but fail with `pack demo/corpus skills[0]: not fetched — no shared record` when `TestProvenanceHoldsForFetchedGitPacks` ([`launchinputmcp_provenance_test.go`](../../internal/cli/run/launchinputmcp_provenance_test.go)) runs before them in the same process. That test stages a `demo/corpus` pack and leaves the process-wide pack-skill sources set. The third **Verify** command reproduces this without the sync change. Call the existing helper `skillGlobalsRestored(t)` ([`attachreceipt_test.go`](../../internal/cli/run/attachreceipt_test.go)) at the start of `TestProvenanceHoldsForFetchedGitPacks`. Not every test in the package was checked for the same leak; if the gate still reports `demo/corpus`, find the other test that stages it and add the same call there.
  - Do not report these as a `trunk` obstacle. With no arguments, `devgate affected` compares `HEAD` with its merge-base with `origin/main`, then `main`; when both are `HEAD` itself, it compares with `HEAD~1` ([`defaultAffectedBase`](../../tools/devgate/affected.go)). A replay on the base commit therefore selects packages from changes that landed before this task's, so a green replay does not by itself show that these four tests ran or pass there.
  - Do not skip or weaken a test, and do not change production code in `internal/entrypoint` or `internal/cli/run`. If a repair needs that, report a `definition` obstacle with the reproduction.
  - A worker lane refuses `go test` on a whole package with more than 25 tests, which includes `internal/mcpauthdaemon` and `internal/cli/run`. That refusal is lane policy, not a test failure or an obstacle. Reproduce with the narrowed `-run` commands under **Verify**, and prove the whole packages through the `go-affected` check, which `land` or `offer-check` runs. Do not edit `.tillr.toml` to lift the limit.
- **Criteria:**
  - **c1:** Directory watch using Linux `unix.InotifyInit1` (plus 30 s poll floor on every platform) detects store writes in running replica directories.
  - **c2:** Canonical lock adoption (`PlanAdopt`) and live sibling propagation check each target's liveness lock (`ID-5`), clean up stale share files (`lock` free and `written_at` > 10 minutes), retry locked replicas at 1..60 s backoff logged once, and never write without the replica lock.
  - **c3:** The Codex native-origin boundary is preserved (unknown native entries are never promoted or shared); `internal/mcpauthdaemon/sync_test.go` and `TestMcpAuthBrokerPropagatesBetweenRunningJails` in `integration/mcpauth_test.go` pass.
  - **c4:** The four tests named under **Gate repair** pass with the second and third **Verify** commands, and the `go-affected` check passes on the committed change when run through `land` or `offer-check`.
- **Tests first:** add `internal/mcpauthdaemon/sync_test.go` (two daemons on two share files over one temporary state directory with an injected clock for poll and 1, 2, 4, 8, 16, 32, 60, 60 s backoff logged once, stale >10 m share cleanup, fresh free-lock share skip, sign-out propagation, `adopt` then `propagate` event order) and `TestMcpAuthBrokerPropagatesBetweenRunningJails` in `integration/mcpauth_test.go`.
- **Change:** watch each replica root directory (`unix.InotifyInit1` on Linux, 30 s poll floor everywhere) and propagate adopted updates across live replica share files in the broker's state directory under the canonical lock and per-replica liveness lock (`ID-5`, [§8.2](mcp-auth-sharing.md#82-adopt), [§8.3](mcp-auth-sharing.md#83-propagate)).
- **Verify:**
  1. `go test -race -timeout 60s -run '^(TestSync|TestAcquireLiveOwnerLock|TestRemoveStaleShare)' ./internal/mcpauthdaemon && go test -count=1 -timeout 300s -run '^TestMcpAuthBroker' ./integration`. The first pattern must match every test in `sync_test.go`; add any name it misses, and use exact names if the lane refuses a prefix.
  2. `YOLO_NO_LAUNCH_FLAGS=1 go test -count=1 -timeout 100s -run '^(TestBrewTapLauncherExecsDeliveredBinaryAndChecksReadiness|TestShippedCopilotVersionCompatibilityTriesProbeAlternatives)$' ./internal/entrypoint`
  3. `go test -short -count=1 -timeout 120s -run '^(TestProvenanceHoldsForFetchedGitPacks|TestAnAttachNeedingAnUnstartedAdapterTakesTheSkewDisposition|TestTheBriefingStatesASharedNetwork)$' ./internal/cli/run`
  4. The `go-affected` check through `land` or `offer-check`, after committing: it reads committed changes only. Do not run `devgate affected` directly in the lane.

### Task m2: Per-agent refresh scheduler, dead record handling, and agents readout in yolo mcp-auth status

- **Seat:** build
- **After:** m1
- **Waits on questions:** none
- **Scope:** `internal/mcpauthdaemon/`, `internal/cli/mcpauthstatus.go`, `internal/cli/mcpauth_test.go`
- **Creates:** `internal/mcpauthdaemon/refresh_test.go`
- **Criteria:**
  - **c1:** Per-agent refresh scheduler uses `CanonicalStore.LockRefresh` (`ID-6`) and `mcpauth.TokenClient` to refresh at a quarter of lifetime or 10 minutes remaining (whichever is later), with 30 s, 1, 2, 5 min transient retry and rotation keeping the new refresh token canonical-only.
  - **c2:** `invalid_grant` transitions the record to `dead`, removes its replica entries, writes the `dead` audit event, and emits the `login_hint` line.
  - **c3:** Both daemon `handleStatus` and host `readMCPStatusHost` populate `"agents"` in `yolo.mcp-auth.status/1` with token-free plain and `--json` output, and daemon `--self-check` `FAIL:` lines name `yolo mcp-auth status`.
- **Tests first:** add `internal/mcpauthdaemon/refresh_test.go` (using `httptest.NewTLSServer` for RFC 9728/8414 discovery and token endpoint: 1 h vs 20 m schedule, two daemons/one refresh, rotation, `invalid_grant` -> `dead` + replica removal + audit `dead` + `login_hint`, 503 retry schedule, discovery failure) and extend `internal/cli/mcpauth_test.go` for `"agents"` plain/`--json` output and zero token leakage.
- **Change:** implement the per-agent refresh scheduler under `<state>/<pack>.<identity>.refresh.lock` (`ID-6`, [§8.4](mcp-auth-sharing.md#84-refresh-the-broker-is-the-single-refresher)), populate `"agents"` in `yolo.mcp-auth.status/1` in both `handleStatus` and `readMCPStatusHost` (`ID-8`), and update `--self-check` `FAIL:` lines to name `yolo mcp-auth status`.
- **Verify:** `go test -race -timeout 60s ./internal/mcpauthdaemon && go test -short -timeout 60s ./internal/cli`

### Task m3: Linux yolo host Codex sharing and mcp_sign_in_store config key

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/config/`, `internal/agentcfg/luahook/`, `internal/entrypoint/`, `internal/cli/host.go`, `internal/cli/hostrun.go`, `internal/cli/hostmcponce.go`, `internal/cli/config_ref.txt`, `packs/codex/derive.lua`, `internal/cli/run/`. For the gate repair below, test files only.
- **Gate repair (design seat, 2026-12-26; the owner may overturn it):** this task also changes `internal/entrypoint` and `internal/cli/run`, so the `go-affected` gate check fails on the same four tests that [Task m1](#task-m1-live-sync-between-running-codex-jails--watch-adopt-propagate) names under **Gate repair**. This task's change does not cause those failures: all four fail without it, under the second and third **Verify** commands. Start from the preserved attempt your brief names, keep its work, and do the following:
  - If the trunk does not yet carry the repairs, make them in this task, exactly as Task m1 describes: set `YOLO_NO_LAUNCH_FLAGS` to `0` for the launcher each of the two `internal/entrypoint` tests starts, and call `skillGlobalsRestored(t)` at the start of `TestProvenanceHoldsForFetchedGitPacks`. If the trunk carries them, change nothing. Whichever task lands first makes the repair; do not wait for Task m1.
  - Task m1's limits apply here too: do not report these tests as a `trunk` obstacle, do not skip or weaken a test, and do not change production code for the repair. A green replay on the base commit does not by itself show that the four tests pass there, because the replay can select other packages.
  - A worker lane refuses `go test` on a whole package with more than 25 tests. That refusal is lane policy, not an obstacle. Use the narrowed commands under **Verify**, commit, and let `land` or `offer-check` prove the whole packages.
- **Criteria:**
  - **c1:** User-only `mcp_sign_in_store` (`"agent"` default or `"file"`) is added to `config.go`, `schema.go`, and `config_ref.txt`, and refused in workspace config naming `yolo config set mcp_sign_in_store file --user` (`MA-D19`).
  - **c2:** `DeriveCtx.MCPSignInStore` is set to `"file"` in container jails and to the config value on host/macos-user callers; `packs/codex/derive.lua` renders `mcp_oauth_credentials_store = "file"` only when `"file"`.
  - **c3:** Linux `yolo host` writes a `{ "root": { "dir": <home> } }` replica share and spawns `mcp-auth-broker` when `mcp_sign_in_store = "file"`, and otherwise emits the `MA-D20` not-shared notice naming `yolo config set mcp_sign_in_store file --user`.
- **Tests first:** add red-first tests in `internal/config/`, `internal/entrypoint/`, and `internal/cli/` covering workspace refusal of `mcp_sign_in_store`, `DeriveCtx.MCPSignInStore` `"file"` vs `"agent"` Codex rendering, and Linux `yolo host` replica share vs `MA-D20` notice.
- **Change:** wire `mcp_sign_in_store` (`MA-D19`, `MA-D20`, [§10](mcp-auth-sharing.md#10-parity-every-backend-and-notch)) through config, `DeriveCtx`, `packs/codex/derive.lua`, and the Linux `yolo host` launch path.
- **Verify:**
  1. `go test -short -count=1 -timeout 120s -run '<this task's new tests>' ./internal/config ./internal/agentcfg/luahook ./internal/entrypoint ./internal/cli ./internal/cli/run`. Replace the placeholder with a pattern that matches every test this task adds; use exact names if the lane refuses a pattern.
  2. `YOLO_NO_LAUNCH_FLAGS=1 go test -count=1 -timeout 100s -run '^(TestBrewTapLauncherExecsDeliveredBinaryAndChecksReadiness|TestShippedCopilotVersionCompatibilityTriesProbeAlternatives)$' ./internal/entrypoint`
  3. `go test -short -count=1 -timeout 120s -run '^(TestProvenanceHoldsForFetchedGitPacks|TestAnAttachNeedingAnUnstartedAdapterTakesTheSkewDisposition|TestTheBriefingStatesASharedNetwork)$' ./internal/cli/run`
  4. The `go-affected` check through `land` or `offer-check`, after committing: it reads committed changes only. Do not run `devgate affected` directly in the lane.

### Task m4: User-wide mcp_sign_in = "once" opt-in and oauth.client_secret_command

- **Seat:** build
- **After:** m3
- **Waits on questions:** none
- **Scope:** `internal/config/`, `internal/cli/config_ref.txt`, `internal/cli/run/mcpauthshare.go`, `internal/mcpauth/`, `internal/mcpauthdaemon/`
- **Criteria:**
  - **c1:** User-only `mcp_sign_in` (`"per_agent"` default or `"once"`) per [OQ-MA5](mcp-auth-sharing.md#decision-ledger) opts in all user-level servers while honoring per-server `sign_in = "per_agent"` opt-out and emitting a fallback notice when a server has no sign-in point.
  - **c2:** User-only `oauth.client_secret_command` per [MA-D26](mcp-auth-sharing.md#decision-ledger) is refused in workspace config, never rendered into any agent config, and executed on the host during broker refresh.
- **Tests first:** add red-first tests in `internal/config/`, `internal/cli/run/`, `internal/mcpauth/`, and `internal/mcpauthdaemon/` covering user-only `mcp_sign_in` + per-server opt-out + fallback notice, workspace refusal of `oauth.client_secret_command`, non-rendering into agent configs, and host-side command execution during refresh.
- **Change:** implement user-only `mcp_sign_in` ([OQ-MA5](mcp-auth-sharing.md#decision-ledger)) and user-only `oauth.client_secret_command` (`MA-D26`) across config validation, `config_ref.txt`, share composition, and broker refresh.
- **Verify:** `go test -short -timeout 60s ./internal/config ./internal/cli/run ./internal/mcpauth ./internal/mcpauthdaemon`

### Task m5: Additional lock protocols (proper-lockfile, mkdir-heartbeat) and opencode + pi store adapters

- **Seat:** build
- **After:** m2
- **Waits on questions:** none
- **Scope:** `internal/mcpauth/`, `internal/packdecl/`, `packs/opencode/`, `packs/pi/`
- **Criteria:**
  - **c1:** `internal/mcpauth/` implements beneath-root, no-follow `proper-lockfile` and `mkdir-heartbeat` lock protocols (replacing the slice-1 load refusal).
  - **c2:** `packs/opencode/` and `packs/pi/` declare `[[mcp_auth]]` and `yolo.mcp_auth` key/match adapters (including any remaining pi `mcp-auth.json` lock/session-home fix), while Claude remains whole-store per [OQ-MA3](mcp-auth-sharing.md#decision-ledger).
- **Tests first:** add red-first tests in `internal/mcpauth/` for beneath-root no-follow `proper-lockfile` and `mkdir-heartbeat` lock acquisition/staleness/symlink-refusal, and in `internal/agentcfg/luahook/` / `internal/packdecl/` for `opencode` and `pi` `[[mcp_auth]]` + `yolo.mcp_auth` round-trips.
- **Change:** implement `proper-lockfile` and `mkdir-heartbeat` in `internal/mcpauth/`, and add `[[mcp_auth]]` + `yolo.mcp_auth` declarations to `packs/opencode/` and `packs/pi/` ([§6](mcp-auth-sharing.md#6-what-an-agent-pack-declares), [§11](mcp-auth-sharing.md#11-existing-state-on-the-day-it-ships)).
- **Verify:** `go test -race -timeout 60s ./internal/mcpauth && go test -short -timeout 60s ./internal/packdecl ./internal/agentcfg/luahook ./packs`

### Task m6: Pack-delivered bundle scope composition ([OQ-MA2](mcp-auth-sharing.md#decision-ledger))

- **Seat:** build
- **After:** m4
- **Waits on questions:** none
- **Scope:** `internal/packload/`, `internal/cli/configwhy.go`, `internal/cli/run/mcpauthshare.go`
- **Criteria:**
  - **c1:** Remote MCP servers inside pack-delivered bundles inherit the selecting pack's scope in `MCPServerScopes`, `yolo config why`, and the broker share producer per [OQ-MA2](mcp-auth-sharing.md#decision-ledger).
  - **c2:** Externally installed bundles remain unknown servers and are never promoted or shared.
- **Tests first:** add red-first tests in `internal/packload/`, `internal/cli/`, and `internal/cli/run/` verifying pack-delivered bundle scope inheritance (user-selected pack -> user scope; `-p` pack -> workspace scope) and non-sharing of externally installed bundles.
- **Change:** extend `MCPServerScopes`, `configwhy.go`, and `mcpauthshare.go` to attribute pack-delivered bundle servers to the selecting pack's scope ([OQ-MA2](mcp-auth-sharing.md#decision-ledger)).
- **Verify:** `go test -short -timeout 60s ./internal/packload ./internal/cli ./internal/cli/run`

### Task m7: Update reference and user docs for MCP auth sharing

- **Seat:** docs
- **After:** m5, m6
- **Waits on questions:** none
- **Scope:** `docs/reference/mcp-configuration.md`, `docs/reference/loophole-system.md`, `docs/reference/context-mounts.md`, `docs/reference/pack-system.md`, `userguide/reference/settings-per-setup.md`
- **Criteria:**
  - **c1:** Reference and user docs reflect the shipped remote `mcp_servers` form, scope attribution, `mcp-auth-broker` loophole and mount fence, `yolo mcp-auth status|header`, `[[mcp_auth]]`, `mcp_remote_transports`, `mcp_sign_in_store`, `mcp_sign_in`, and `oauth.client_secret_command`.
  - **c2:** No doc claims `yolo mcp-auth login` (`MA-D13`, withdrawn by `MS-R2`) or `yolo mcp-auth logout`.
- **Tests first:** `go test -short -timeout 60s ./internal/setupcensus ./internal/cli` (verify census/doc parity tests stay green).
- **Change:** update the five documentation files in scope to match the implemented MCP auth sharing surface.
- **Verify:** `go test -short -timeout 60s ./internal/setupcensus ./internal/cli`

## Ships with

- **Tests by level.**
  - Unit:
    - the ctx-boundary filter (task 1);
    - config validation (task 2);
    - the dialects (tasks 3 to 5);
    - the scope table (task 6);
    - the key vectors (task 7);
    - the declaration (task 8);
    - the fence (task 9);
    - audit (task 10);
    - the planners and store (task 11);
    - the producer and daemon (task 12);
    - sync (Task m1);
    - refresh and status (Task m2);
    - the host key (Task m3).
  - Integration, in `integration/mcp_test.go`: `TestRemoteMcpServerIsWithheldFromAnAgentWithNoRemoteForm`
    and `TestRemoteMcpServerReachesCodex`.
  - Integration, in `integration/mcpauth_test.go`: `TestMcpAuthBrokerSeedsAndHarvestsCodex` and
    `TestMcpAuthBrokerPropagatesBetweenRunningJails`. These two catch a broken end-to-end
    share, which no unit test does.
- **Tests that will break, and should.** Any test asserting that a read-only `mounts` of a
  host-daemon state directory is allowed (task 9). Any golden render of Codex's `config.toml` in
  a jail, which gains `mcp_oauth_credentials_store = "file"` (task 12). Rewrite them to the new
  behavior.
- **Docs that now describe the old thing:**
  - [`mcp-configuration.md`](../reference/mcp-configuration.md): the composition, the remote form,
    scope, and the broker.
  - The user guide's MCP pages and [`settings-per-setup.md`](../../userguide/reference/settings-per-setup.md).
  - [`loophole-system.md`](../reference/loophole-system.md): a new pack-shipped loophole and its
    Apple Container standing.
  - [`context-mounts.md`](../reference/context-mounts.md): the broker mount fence now covers host
    daemons' state.
  - [`pack-system.md`](../reference/pack-system.md): the kinds table and the pack-wide keys.
  - `config_ref.txt` (task 2).
- **Surfaces:**
  - the launch block (task 12);
  - `yolo mcp-auth status` (`once` rows built; `"agents"` readout in Task m2) and `yolo mcp-auth header` (`ID-22`);
  - the self-check lines;
  - the audit events (`yolo audit --service mcp-auth`);
  - `YOLO_SERVICE_MCP_AUTH_BROKER_ENDPOINT`.
- **Cheap, and the implementer's:** the Go types inside `internal/mcpauth`; how the poll and the
  watch share a loop; the error wording of internal failures that no user line quotes.
- **Stop and ask:**
  - a measured Codex that rewrites a seeded entry it did not sign in to (the planners would then
    adopt their own copy);
  - a Codex release that changes its key function (task 7's vectors go red);
  - any need to write a replica without its lock.

## Don't

- **Don't build the broker on `brokercore.Daemon`.** It requires a repository scope file and
  starts the request store and `on_request` hook, none of which this broker has: it decides no
  call and files no request ([`../reference/pack-brokers.md` §13](../reference/pack-brokers.md#13-coherence-with-the-mcp-sign-in-broker)).
- **Don't add a `[brokered]` block** to the loophole. That block means "decides calls under
  grants", and `yolo approve` would start listing it.
- **Don't write a generic OAuth refresh client and reuse it for the Claude or OpenAI brokers.**
  Theirs are provider-specific on purpose.
- **Don't put a cache of agent keys in the canonical store.** Records are keyed by name and
  identity digest so that a change to a key function does not orphan them
  ([§7](mcp-auth-sharing.md#7-the-canonical-store)). The key lives in the share file, recomputed
  every launch.
- **Don't add a `YOLO_*` switch to turn sharing off** ([§12](mcp-auth-sharing.md#12-forbidden-behavior)).
- **Don't admit the daemon on Apple Container** in phase B. The one-sign-in tier runs there in the
  launcher at the launch boundary instead ([ID-19](#id-19)); a live daemon needs the lock witness.

## Blockers

- **B1, separate live-use gate before Task m1's running-client claim:** does **Codex 0.166.0** (the local `codex --version` result at `c62ca3ce0`) re-read `.credentials.json` when a broker writes it while that same Codex process is running, including at reconnect or after an expired access token? No such behavior has been measured. Synthetic store and static render tests do not answer it. A real sign-in witness is not authorized in this planning pass. If it reads only at start, the propagated file reaches the next process; restate the running-process promise before Task m1 claims it. This gate does not block synthetic seed/harvest or unit/integration sync tests.
- **B2, independent dialect gate before Copilot or agy render a remote form:** this hand-off has no recorded version-matched remote-dialect witness for those agents (pi's HTTP remote form is built in `ID-24`). Capture matching source/public documentation and a synthetic render/parse witness before adding each declaration. A `--version` result alone is insufficient; no interactive CLI, login, endpoint request, or real credential read is authorized here. Unsupported agents remain withheld with the existing boot notice.
- **No design question is open.** B1 and B2 are evidence gates, not owner approvals for the independent foundation tasks.

## Coherence with the pack-broker design

This section was checked against [`../reference/pack-brokers.md`](../reference/pack-brokers.md) and
[`access-introspection.md`](../reference/access-introspection.md) at `10a0f990013cd5ee03d1f1d875b0e3e5640392aa`;
both designs are accepted. The four points
[`../reference/pack-brokers.md` §13](../reference/pack-brokers.md#13-coherence-with-the-mcp-sign-in-broker) asks for, and
where they land:

| Its ask | Answer | Lands in |
| :--- | :--- | :--- |
| **Audit:** adopt, refresh, sign-out, dead, each header, `service = "mcp-auth"`, never a token | Adopted, plus `seed` and `harvest` when they write ([ID-10](#id-10), [MA-D22](mcp-auth-sharing.md#decision-ledger)) | Task 10 (the fields), Task 12 and Tasks m1–m2 (the events), `ID-22` (`header`) |
| **Readout:** the same answer as `yolo mcp-auth status`, over the broker's endpoint | Adopted: one object, `yolo.mcp-auth.status/1`, served for `{"op":"status"}` ([ID-8](#id-8), [MA-D23](mcp-auth-sharing.md#decision-ledger)) | Task 12 (the op), `once` rows built, Task m2 (`"agents"` readout) |
| **Fence:** the canonical store fenced from `mounts` | **Built:** selected host-daemon loophole state directories are fenced, read-only mounts included; see `internal/config/brokerfence_test.go` | Task 9 (already built) |
| **Shared code:** the framework's lifecycle, supervision and declarations | Adopted for what exists: the spawned-loophole lifecycle (`startExternalService`, `daemonSupervisor`, `stopService`/`detachService`), the loopback-TLS front, `needs`, and the manifest. Not `brokercore`, which is the call layer ([Don't](#dont)) | Task 12 |

What [`../reference/pack-brokers.md`](../reference/pack-brokers.md) and its plan must adopt in turn, so there is one
framework and not two:

1. **The framework fence is ID-9's rule.** Every selected host-daemon loophole's state directory
   is fenced; a `credential_paths` key is the addition for credentials held elsewhere. If the
   framework names that key outside `[brokered]`, the MCP pack adopts it at the migration step.
2. **A per-launch input.** This plan and the pack-broker design share one generic `launch_input`/`{launch_input}` mechanism. Its declaration, token and keeper delivery are used by the integrated selected Task 12 `mcp-auth-share` producer. The call broker's scope is another potential producer. The existing `{repository_scope}` token stays specific to `brokered` and is not folded into or renamed as the generic token. Do not add a third mechanism.
3. **The readout request.** The framework's readout request should be, or alias, `{"op":"status"}`
   returning a schema-tagged object. Then `yolo access` renders this broker's object as its
   readout line without a second protocol.
4. **Audit's shape.** Task 10 adds `server` and `generation` to `brokeraudit.Event` and teaches
   `yolo audit` to render an event with no argv. The framework's audit section should take these
   as framework fields, not MCP-only ones.
5. **Apple Container reach.** The framework's "unreachable on this backend" readout line is what
   this broker shows there until phase C admits it.
6. **Naming.**
   - The pack is `mcp-auth`, the loophole `mcp-auth-broker`, the audit service `mcp-auth`, and
     the verb `yolo mcp-auth`.
   - `yolo access` ([OQ-AX2](../reference/access-introspection.md#decision-ledger)) shows this broker
     under its loophole name.
   - `yolo approve`, `yolo wait` and `yolo history` never list it.
