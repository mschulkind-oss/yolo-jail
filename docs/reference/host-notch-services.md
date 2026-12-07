---
title: "Host-notch services and credential doorways"
status: accepted
stage: CURRENT
verified: 2026-12-07
verified_commit: 559b41d6d
covers:
  - internal/launchservice/launchservice.go
  - internal/launchservice/agent.go
  - internal/launchservice/doorways.go
  - internal/launchservice/listener.go
  - internal/launchservice/reserve.go
  - internal/wirebridged/hosthalf.go
  - internal/cli/host.go
  - internal/cli/run/hostdoorways.go
  - internal/cli/run/hostdoorwaysets.go
  - internal/cli/run/doorwayplacement.go
  - internal/cli/run/macosuserservices.go
  - internal/cli/run/macosuserdoorways.go
  - internal/packload/packload.go
  - internal/packload/served.go
tags: [reference, services, wire-bridge, host, notches, profiles, credentials, macos-user]
summary: "As-built reference for launch-owned pack services and credential doorways at yolo host and macos-user: selection closure, adapter/via/pure-worker triggers, reserved loopback ports and per-launch caller tokens, 0600 input contracts, lifeline and restart supervision, placement refusals, shipped/local host-half admission (HS-D27, HS-D35), and the OQ-HS3..OQ-HS5 / HS-D1..HS-D35 decision ledger."
---

# Host-notch services and credential doorways

**Status:** Verified 2026-12-07 against `559b41d6d`. Graduated from `docs/design/host-notch-services.md`.
All settled items are built and pinned by unit and integration tests: launch-owned pack service
host halves (`HS-D1`–`HS-D14`, `HS-D24`), credential doorways on `macos-user` (`HS-D15`–`HS-D20`)
and `yolo host` (`HS-D21`–`HS-D23`, `HS-D25`), reserved-port handoff (`HS-D26`), local-pack host
code admission and disclosure (`HS-D27`), mid-session restart supervision (`HS-D28`), pure workers
(`HS-D29`), via/carrier routing (`HS-D30`–`HS-D33`), doorway placement refusal (`HS-D34`), and
fetched-pack refusal (`HS-D35`, designer decision settling `OQ-HS5`, reversible by the owner).

> **In short.** A service a selected pack needs is part of the environment description, not part
> of the jail. At `yolo host -- <agent>` and on `macos-user`, the launch starts each needed pack
> service's host half — and each admitted credential doorway — as a child of that one launch, on
> a loopback port the launch reserved, answering only callers that carry the launch's 256-bit
> caller token, and stops it when the agent exits.

## 1. Principles and terms

Three principles govern launch-owned services and doorways:

- <a id="HS-P1"></a>**HS-P1. The notch changes how a declaration is delivered, never whether.**
  A selected pack's declarations are honored at every notch or refused there by name
  ([`declaration-parity.md` P1](../design/declaration-parity.md#1-the-principle-and-what-it-does-not-say)).
- <a id="HS-P2"></a>**HS-P2. A service lives as long as the launch that needed it.** No singleton,
  no reaper, no version skew between a service and its caller ([HD-R1](host-daemon-ownership.md#HD-R1)).
- <a id="HS-P3"></a>**HS-P3. A loopback listener answers only its own launch, at every notch.**
  Every loopback service authenticates its caller with a per-launch caller token
  ([NC-D2](../plans/notch-convergence.md#7-decision-ledger)).

### <a id="12-terms"></a>Terms

- **Notch**: one setting of the confinement dial (`jail`, `guest`, `host`), defined in
  [`what-yolo-is.md`](what-yolo-is.md#the-confinement-dial).
- **Service**, and its **host half**: a service is a daemon a pack contributes, *"a jail daemon,
  a host daemon, or both"*, with *"No grants, no boundary, no host state"*
  ([`wire-bridge.md`](wire-bridge.md#kind-service--the-vocabulary-it-landed-as)). The host half is
  the manifest's `host_daemon` slot on a `kind: "service"` contribution, read into
  `packdecl.ServiceHostDaemon`. It is not a loophole's `host_daemon`, which carries a scope and
  boundary grants ([WB-D16](wire-bridge.md#wb-d16)). By [OQ-HS4](#11-decision-ledger), the launch
  runs that slot generically: its argv names `yolo`, the launch hands it its address and caller
  secret off argv, and the launch-chosen address overrides [WB-D13](wire-bridge.md#wb-d13)'s ports.
  Only a shipped or local pack's host half runs (`packload.Pack.MayRunHostHalf`: `Official || Local`,
  [HS-D27](#HS-D27)); a fetched (`git+`) pack's is refused by name ([HS-D35](#HS-D35)).
- **Launch-owned service**: a service process that one launch starts as its own child, for the
  agent(s) that launch runs, on a reserved loopback port the launch chose, and stops when the
  command exits. Its own launch (`internal/launchservice`), not `yolo-jaild supervise`, starts it
  and restarts it on the same reserved socket when it dies mid-session ([HS-D28](#HS-D28)).
- **Doorway** ([HS-D15](#HS-D15)): the thin loopback adapter an agent's client talks to, which
  checks the launch's caller token and forwards to a credential loophole's host daemon. Declared
  on the loophole's `jail_daemon.host_cmd` ([HS-D16](#HS-D16)). On containers it runs inside the
  container's network namespace as a jail daemon; on `macos-user` and `yolo host` it runs outside
  as a launch-owned listener on the machine's loopback.
- **Pure worker**: a held service (`packload.HeldServices`) that no adaptation names
  (`packload.ServiceAdaptations`), so no agent's pairing starts it under [§2.2](#42-the-trigger).
  [HS-D29](#HS-D29) governs where its host half runs.
- **Bridged profile**: a profile whose resolved pairing for the launched agent is an adaptation
  served by a pack's own service (e.g. Claude on `openai-codex` through `wire-bridge`). Distinct
  from a via profile ([HS-D30](#HS-D30)) and from a remote gateway or user-run proxy
  ([`protocol-resolution.md`](protocol-resolution.md#the-three-declarations)).
- **Caller secret**: notch-convergence's per-launch caller secret
  ([NC-D3](../plans/notch-convergence.md#7-decision-ledger)), 256 random bits minted once per
  launch, required on every request to every loopback service.

## 2. Architecture and contracts

```mermaid
sequenceDiagram
    participant U as user
    participant L as yolo host (the launch)
    participant B as OpenAI broker (host socket)
    participant S as launch-owned service
    participant A as agent (claude)
    U->>L: yolo host -p codex -- claude
    L->>L: selection closure (needs), profile resolution
    L->>B: ensure the OpenAI login
    L->>L: mint the caller secret, reserve 127.0.0.1:0
    L->>S: start (reserved socket fd, 0600 input file)
    S-->>L: ready
    L->>A: start (base URL = reserved port, AUTH_TOKEN = secret)
    A->>S: POST /v1/messages, Bearer secret
    S->>B: access-token view (host socket)
    S->>S: translate, forward upstream
    A-->>L: exits
    L->>S: stop (SIGTERM, then SIGKILL after 2s)
    L-->>U: the agent's exit status
```

### <a id="41-selection-the-jails-closure-at-the-host"></a>2.1 Selection closure at the host

Every host verb selects packs through the one selection function `config.SelectPacks`
([NC-D31](../plans/notch-convergence.md#NC-D31), [HS-D1](#HS-D1)), closing `needs` over the
launched agent's selection table (`profile` with typed `-p` folded in) and printing cause lines
([WB-D12](wire-bridge.md#wb-d12)).

Every pointer at a jail daemon that nothing serves at this notch is dropped by the credential
gate and named on stderr ([NC-D16](../plans/notch-convergence.md#NC-D16)): for example
`AWS_CONTAINER_CREDENTIALS_FULL_URI` when the AWS doorway is not opened, or
`CODEX_REFRESH_TOKEN_URL_OVERRIDE` at `yolo host env --agent codex`. A pointer the host itself
serves (such as `openaiauthhost.Prepare` at `yolo host -- codex`, or an opened AWS doorway) is
kept with no notice.

### <a id="42-the-trigger"></a>2.2 Triggers: adapter pairings, vias/carriers, and pure workers

Three independent triggers decide which launch-owned services start:

1. **Adapter pairing ([HS-D6](#HS-D6)).** The launch composes with nothing served; a pairing
   resolved only by a pack service's adaptation refuses with `packload.UnservedAdapterError`. A
   launch that owns its command admits the service (`launchservice.Admit`), plans it, and
   composes again with it served (`packload.ServedByLaunch`). Direct pairings, unselected packs,
   and unprofiled launches start no adapter service.
2. **Via or carrier ([HS-D30](#HS-D30), [HS-D31](#HS-D31), [HS-D33](#HS-D33)).** Because a via
   refuses nothing while its service is unserved (`packload.ViaServedAt` clears it), the launch
   runs a what-if (`packload.ViaRoutedServices`): compose as if each admitted service with a
   `via_address` were served, and start the service when the agent's profile routes through it
   (`ResolvedProfile.ViaFor`) AND the via actually re-points the agent (`packload.ViaRePoints`:
   its derived config carries the via URL or its env derive's `Shape` names an address of the
   service). An agent whose config ignores the via starts nothing and is named `NoEffect`.
   At `yolo host --`, only environment-carried routes are served; a route carried in a config
   file (`packload.FileCarriedVia`: pi, opencode, oh-omp, codex) stays cleared and is named on
   the `Not set at this notch` line because `yolo host --` renders no per-launch config files
   ([HS-D31](#HS-D31)). `macos-user` serves every re-pointed agent.
3. **Pure workers ([HS-D29](#HS-D29)).** At `yolo host --`, every held pure worker declaring an
   admitted `host_daemon` that the selection's gate asks for (`packload.UnselectedProfileServedDaemons`)
   is planned *before* the credential gate (`hostPureWorkers`) with no reserved port and a caller
   token of its own, joining `servedSet` and `callerTokens` so `served_by` pointers reach the
   command. Workers not started (jail-only, refused host half, or ungated) are named on stderr.
   On `macos-user`, a pure worker declaring only a host half starts outside the sandbox the same
   way; one that also declares a jail daemon runs confined in the guest
   ([JD-9](macos-user-provisioning.md#JD-9)).

### <a id="43-the-address-and-the-caller-secret"></a>2.3 Address, reserved ports, input contract, and caller secret

- **Reserved loopback ports ([HS-D9](#HS-D9), [HS-D26](#HS-D26)).** Every moved adapter address,
  via address, and doorway address is picked on `127.0.0.1:0` as a **reserved port**
  (`internal/launchservice/reserve.go`): a socket bound to the port and never listened on until
  handed to the child from fd 5 (`YOLO_HOST_SERVICE_LISTEN_FDS`), so no concurrent listener (not
  even the launch's own host-service fronts) can steal the port between pick and bind. Both
  host-half bodies (`ServeListener` for doorways and `wirebridged.runHostHalf`) listen via
  `launchservice.Listen`. At the host, user `adapters` overrides of service-served conversions
  are dropped for that launch (`launchservice.WithoutOverrides`).
- **Per-launch caller secret ([NC-D3](../plans/notch-convergence.md#7-decision-ledger)).** 256
  random bits minted per launch, passed via a `0600` input file and the agent's environment,
  never on argv, never in `yolo host env`, never logged, never in briefings. Requests without the
  secret receive `401` in the protocol's error shape (constant-time compare, before reading the
  body). On the `anthropic` wire, the bridge accepts `Authorization: Bearer` and `x-api-key`.
- **Input contract ([HS-D7](#HS-D7), [HS-D32](#HS-D32)).** `launchservice.Input` is written as a
  `0600` JSON file in a `0700` temp dir named by `YOLO_HOST_SERVICE_INPUT`, read once and removed
  by the child. It carries the three wire tables for the agents served, the caller token, the
  host broker's private socket (`openaiauthdaemon.HostSocketPath`, access-token views only,
  [HS-D3](#HS-D3)), the agents' `env_sources`, and `packload.ServiceCredentialVars` (pointers at
  served daemons and platform region variables). `launchservice.HalfEnv` marks the host half so
  it reads no jail key file and publishes no endpoint file.
- **Disclosure ([HS-D24](#HS-D24), [HS-D30](#HS-D30)).** The start line names only the addresses
  the launched agents' provider environments or derived configs actually point at
  (`launchservice.Plan.PointedAt` / `RoutedAt`). Local pack host halves and doorways are
  disclosed with their argv before starting, never suppressible
  ([HS-D27](#HS-D27), [OQ-RO3](report-tiers.md#why-its-this-way)).

### <a id="44-lifetime"></a>2.4 Lifetime, lifeline, and restart supervision

By [OQ-HS3](#11-decision-ledger), a launch-owned service lives only for its launch (`launchservice.RunAgent`):

1. **Order.** Pre-flights → resolve agent on `PATH` (missing agent exits 127 without starting any
   service) → start service(s) → start agent.
2. **Readiness.** The launch waits up to **5 seconds** (`launchservice.ReadyTimeout`) for the
   child's readiness line on `paths.JailDaemonReadyFDEnv`, then refuses naming the service, argv,
   and log.
3. **Teardown.** The service runs in its own process group so terminal `SIGINT` reaches the agent
   alone (`RunAgent` absorbs `SIGINT`/`SIGQUIT` and forwards `SIGTERM`/`SIGHUP` to the agent).
   When the agent exits, the service receives `SIGTERM`, then `SIGKILL` after **2 seconds**
   (`StopGrace`). `yolo` exits with the agent's exit status (or `128 + signal`).
4. **Crash lifeline.** A pipe whose read end is fd 4 (`YOLO_HOST_SERVICE_LIFELINE_FD`) closes if
   the launch dies without cleanup (`SIGKILL`, OOM); the child exits immediately on EOF on both
   Linux and macOS ([HS-D11](#HS-D11)).
5. **Mid-session restart supervision ([HS-D28](#HS-D28)).** `Running` keeps its own copies of the
   reserved sockets open for the service's whole life. `(*Running).Supervise` logs a death on
   stderr and restarts the child on the *same* sockets under its declared `restart` policy
   (`on-failure` default, `always`, or `no`) with 1 s doubling to 30 s backoff (`RestartBackoff`,
   `RestartBackoffMax`), rewriting the `0600` input file and opening a fresh readiness pipe and
   lifeline. `no`, and `on-failure` after a clean exit, release the sockets so the port refuses
   connections. `Stop` is silent and cuts any backoff wait short.
6. **Concurrency and the keeper.** Concurrent host launches get distinct ports and secrets (the
   managed Codex refresh adapter is the one exception, sharing a machine-wide token and lock on
   its managed Codex home per [NC-D18](../plans/notch-convergence.md#NC-D18)). Under
   [OQ-JL9](jail-keeper.md#OQ-JL9), host-notch services and doorways stay per-launch; on
   `macos-user`, everything outside the sandbox belongs to the workspace's keeper
   ([JL-D38](jail-keeper.md#JL-D38), [JL-D43](jail-keeper.md#JL-D43)).

### <a id="45-failure-paths"></a>2.5 Failure paths and placement refusal

| Step | Failure | Outcome |
| :--- | :--- | :--- |
| Selection closure | Need names a non-embedded pack or a cycle | Refuse with the closure's error |
| Admission | No `host_daemon`, argv does not start with `yolo`, or fetched (`git+`) pack ([HS-D27](#HS-D27), [HS-D35](#HS-D35)) | Narrowed ES-D18 refusal ([HS-D5](#HS-D5)), naming a local `file://` checkout as the next step |
| Start | Spawn fails, or no readiness line within 5 s | Refuse before the agent starts; stop already-started doorways |
| Placement | Placement rule refuses the host service a doorway forwards to | Refuse before keeper spawn, join, or any service start on every backend (`refusePlacementOfDoorways`, [HS-D34](#HS-D34)) |
| Secret / input | Child cannot read its `0600` input file | Child exits before readiness; start failure applies |
| Upstream key | Provider key missing | Credential pre-flight refusal |
| OpenAI login | Never logged in | Log in on a terminal before starting the service, else warn and continue ([HS-D4](#HS-D4)) |
| Mid-session | Child exits | One stderr line, restart on the same reserved socket under declared policy, one line when back ([HS-D28](#HS-D28)) |

### <a id="46-every-front-door"></a>2.6 Every front door

| Front door | Behavior |
| :--- | :--- |
| `yolo host -- <agent>`, `yolo -p <p> host -- <agent>`, `yolo --at host …` | Starts needed services, pure workers, and admitted doorways for the launch |
| Host wrappers (`exec yolo host -- <bin>`, [`hostwrap.go`](../../internal/hostwrap/hostwrap.go)) | Same front door, same behavior |
| `yolo host env` | Refuses a bridged profile, opens no doorway, starts no pure worker, and names the `yolo host -p <p> -- <agent>` launch that serves them ([OQ-HS3](#11-decision-ledger), [HS-D21](#HS-D21), [HS-D29](#HS-D29), [HS-D33](#HS-D33)) |
| `yolo host apply` | Renders no per-launch bridge or via address; notes that bridged/env-carried via selections and pure workers take effect only via `yolo host --` or the wrappers ([OQ-HS3](#11-decision-ledger), [OQ-HC3](host-agent-environment.md#oq-hc3), [HS-D29](#HS-D29), [HS-D33](#HS-D33)) |
| Direct launch (IDE, cron, no wrappers) | Gets rendered files only, without launch-owned services ([OQ-HS3](#11-decision-ledger)); host footer behavior is in [`agent-footer.md`](agent-footer.md) ([HS-D10](#HS-D10)) |
| Container jail | Runs jail daemons inside the container with the per-launch caller token ([WB-D18](wire-bridge.md#wb-d18)) |
| `macos-user` jail | Runs admitted service host halves, host-only pure workers, and doorways outside Seatbelt ([§2.7](#47-macos-user)) |

### <a id="47-macos-user"></a>2.7 `macos-user`

Because `macos-user` shares the host network stack and runs no in-guest daemon supervisor for
services or doorways, the launch starts admitted service host halves, host-only pure workers, and
credential doorways outside Seatbelt via `internal/launchservice`
(`internal/cli/run/macosuserservices.go`, `macosuserdoorways.go`):

- **Every profiled agent's pairing and via counts** ([HS-D14](#HS-D14), [HS-D30](#HS-D30)), because
  `macos-user` renders env and config files for every profiled agent so a shell can launch any of
  them. Note: because all workspaces on `macos-user` share one account home, concurrent sessions
  of the same agent can overwrite file-carried via ports in that home ([HS-D31](#HS-D31)).
- **Credential doorways ([HS-D15](#HS-D15)–[HS-D19](#HS-D19)).** Any loophole jail daemon
  declaring `jail_daemon.host_cmd` (`openai-auth-adapter`, `aws-credential-adapter`) is admitted
  via `launchservice.AdmitDoorways`, declined inside the guest (`loopholes.JailDaemonsRunIn`),
  and opened outside Seatbelt at the port settled for the loophole's `listen` behind the minted
  caller token. `yolo check` predicts the same admission and served set.
- **Keeper ownership.** Under [JL-D38](jail-keeper.md#JL-D38) and [JL-D43](jail-keeper.md#JL-D43),
  the workspace's `macos-user` keeper owns the outside-sandbox services and doorways for the
  session key's lifetime.

### <a id="48-yolo-host"></a>2.8 `yolo host` and the AWS doorway

At `yolo host --`, `run.PlanHostDoorways` opens a doorway only for a **profile-served** daemon
whose gate the launched agent satisfies ([HS-D21](#HS-D21), [HS-D22](#HS-D22)), and only when the
agent has a client of that platform (`packload.AgentBindsPlatform`, [HS-D23](#HS-D23)) OR the
launch's wire bridge carries that agent (in which case the doorway's pointer and token go to the
bridge's input alone and are stripped from the agent's environment, [HS-D32](#HS-D32)).

- **AWS doorway (`aws-auth`).** When the agent's profile selects an `aws-bedrock` provider and
  `aws-auth` is enabled, `hostExec` reserves a port on `127.0.0.1:0`, composes
  `AWS_CONTAINER_CREDENTIALS_FULL_URI` and `AWS_CONTAINER_AUTHORIZATION_TOKEN` into the served
  set (so [OQ-SSO8](agent-credentials.md#sso-decision-ledger) refuses a Bedrock bearer beside it),
  ensures the host-wide `aws-auth` singleton and a per-launch front in a session dir, starts the
  doorway via `launchservice.Start`, and tears down doorway, front, and dir on agent exit.
- **Codex doorway (`openai-auth`).** Never opened by `PlanHostDoorways`: `yolo host -- codex`
  serves `CODEX_REFRESH_TOKEN_URL_OVERRIDE` via its own managed launch (`openaiauthhost.Prepare`,
  [HS-D20](#HS-D20), [HS-D22](#HS-D22)); when that managed launch does not start (no login and no
  terminal), `Launch.NotServed` explains why ([HS-D25](#HS-D25)).
- **SDK precedence and region.** Every Bedrock-capable agent's SDK (`pi`, `opencode`, `codex`,
  `claude`) places profile providers ahead of the ECS/container credential provider. An explicit
  `AWS_PROFILE` or a `[default]` profile in `~/.aws/config`/`~/.aws/credentials` holding
  credentials or an SSO session wins over the doorway (and an expired `[default]` SSO session
  fails rather than falling back). For the doorway to serve, the resolved AWS profile must hold
  no credentials. Region resolution follows the jail's rules ([BR-D2](providers.md#BR-D2),
  [BR-DIR1](providers.md#BR-DIR1)): when `aws-auth` serves, `~/.aws/config`'s region for the
  configured profile fills an otherwise missing region.

## 3. Threat model and origin admission

The host's loopback is shared with forwarded container jails, `macos-user` sandboxes, and other
local accounts. Same-account host processes are out of scope (they can already read saved logins
and the broker socket).

| Actor | Mitigated by |
| :--- | :--- |
| Container jail with loopback forwarding, `macos-user` sandbox, or another local account | 256-bit per-launch caller secret checked on every request (`401` without it) |
| Local process squatting on fixed ports `8214`/`8215`/`1460`/`1461` | Kernel-assigned reserved loopback ports (`127.0.0.1:0`, [HS-D26](#HS-D26)), plus caller secret replacing any client bearer |
| Fetched (`git+`) pack declaring `host_daemon` or `jail_daemon.host_cmd` | Refused by name by `packload.Pack.MayRunHostHalf` (`Official \|\| Local`, [HS-D27](#HS-D27), [HS-D35](#HS-D35)) |
| Local pack declaring `host_daemon` or `jail_daemon.host_cmd` | Must name `yolo` as argv[0], and full argv is disclosed before start (non-suppressible, [HS-D27](#HS-D27)) |

## <a id="11-decision-ledger"></a>4. Decision Ledger

The maintainer rulings are [OQ-HS3](#OQ-HS3), [HS-D15](#HS-D15), and notch-convergence's
([NC-D1, NC-D2, OQ-NC1](../plans/notch-convergence.md#7-decision-ledger)). HS-D6–HS-D34 are
implementation decisions (HS-D27–HS-D33 under the maintainer's 2026-10-04 delegation *"make them
and build it … adjust later"*, reversible). [HS-D35](#HS-D35) is a designer decision (2026-12-07,
reversible by the owner) settling [OQ-HS5](#OQ-HS5).

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-HS3"></a>[`OQ-HS3`](#OQ-HS3) | **Maintainer ruling, as leaned:** a host service lives for one launch (*"how or why would a host service be long lived? sounds like the answer has to be no?"*); an agent launched without yolo (an IDE running the binary by path, a cron job without the wrappers on `PATH`) lacking the bridged feature is accepted, not a defect (*"I'm totally fine with agents either being broken or not having features (same as broken) if not launched correctly once host management is on."*). `yolo host apply` renders no bridged address and says a bridged selection needs `yolo host --` or the wrappers; `yolo host env` refuses a bridged profile | 2026-09-28 | [§2.4](#44-lifetime), [§2.6](#46-every-front-door) | ✅ `TestHostCodexClaudeRunsThroughALaunchOwnedBridge`, `TestHostApplyWritesNoBridgedAddressAndSaysWhy` |
| <a id="OQ-HS4"></a>[`OQ-HS4`](#OQ-HS4) | *Implementation decision under HS3*, by the orchestrator, as leaned: the `host_daemon` slot run generically by the launch, argv naming `yolo`, address and caller secret handed off argv, the launch-chosen address overriding WB-D13's ports; embedded official packs only, a fetched pack's host half refused by name, failing closed until a trust ruling exists for third-party host code. `wire-bridge.md`'s decomposition-table "daemon on the host side" is read as a daemon holding host state for a jail, which a launch-owned bridge is not. Widened to a local pack by [HS-D27](#HS-D27) (2026-10-04); the fetched case is settled by [HS-D35](#HS-D35) ([OQ-HS5](#OQ-HS5)) | 2026-09-28 | [§1](#12-terms), [§2.3](#43-the-address-and-the-caller-secret) | ✅ `launchservice.Admit`, pinned by `TestAdmitRefusesAFetchedPacksHostHalfByName` |
| <a id="HS-D1"></a>[`HS-D1`](#HS-D1) | *Implementation decision, on [NC-D4](../plans/notch-convergence.md#7-decision-ledger).* The host runs the jail's selection closure through notch-convergence item 6's one selection function, after item 2. That revises ES-D24 and [WG-I8](../design/wire-bridge-gateway.md#WG-I8). Every pointer at any jail daemon is dropped at the host and named on stderr unless the host itself serves it; ES-D18's refusal words a pack joined via `needs` as joined, never as listed in `packs` | 2026-09-28 | [§2.1](#41-selection-the-jails-closure-at-the-host) | ✅ `config.SelectPacks`, `TestEveryHostVerbSelectsThroughTheOneFunction`, `TestNoHostLaunchOfClaudeExportsAnUnservedPointer` |
| <a id="HS-D2"></a>[`HS-D2`](#HS-D2) | *Implementation decision.* `yolo host` and `yolo host env` read `-p` in the run path's grammar (`parseProfileValue`, ES-D27): a pair naming the composed command means the bare name, a pair naming another CLI refuses by name | 2026-09-28 | [§2.1](#41-selection-the-jails-closure-at-the-host) | ✅ `parseProfileValue`, `TestHostProfileForReadsTheRunGrammar`, `TestHostPairNamingAnotherCLIRefuses` |
| <a id="HS-D3"></a>[`HS-D3`](#HS-D3) | *Implementation decision.* A host half's OpenAI credential comes from the host broker's private socket (`openauthclient.RequestUnix` on `openaiauthdaemon.HostSocketPath`), never through a jail endpoint file. Access-token views only, never a refresh token ([one-writer rule](agent-credentials.md#openai-one-writer)) | 2026-09-28 | [§2.3](#43-the-address-and-the-caller-secret) | ✅ `TestTheHostHalfCodexRouteTakesItsViewFromTheHostSocket` |
| <a id="HS-D4"></a>[`HS-D4`](#HS-D4) | *Implementation decision,* in two halves. Jail half (ES-D28): a claude jail on `codex` ensures the OpenAI login before claude starts. Host half: a bridged host launch ensures the login before starting the service via declarative prelaunch (`openaiauthhost.Prepare`), logging in only at a terminal and otherwise warning and continuing | 2026-09-28 | [§2.5](#45-failure-paths) | ✅ `TestClaudeCodexProfileOptsIntoTheOpenAILogin`, `TestPrepareLoginOnlyServesNoView`, `TestPrepareNeverLogsInWithoutATerminal` |
| <a id="HS-D5"></a>[`HS-D5`](#HS-D5) | *Implementation decision.* ES-D18's refusal narrows to four cases: an adaptation whose service declares no host half, one whose pack [OQ-HS4](#OQ-HS4)'s gate refuses, a host half that fails to start, and `yolo host env`, which owns no lifetime | 2026-09-28 | [§2.5](#45-failure-paths) | ✅ `TestHostRefusesWhenTheServiceCannotStart`, `TestHostEnvRefusesABridgedProfile`, `TestTheMacosUserArmRefusesWhenTheServiceCannotStart` |
| <a id="HS-D6"></a>[`HS-D6`](#HS-D6) | *Implementation decision.* **The trigger is the credential gate's own refusal** (`packload.UnservedAdapterError`), not a second predicate. A launch that owns its command admits the service (`launchservice.Admit`), plans it, and recomposes with it served (`packload.ServedByLaunch`), bounded by the selected packs | 2026-09-28 | [§2.2](#42-the-trigger) | ✅ `hostComposition.planHostService`, `TestHostCodexClaudeRunsThroughALaunchOwnedBridge`, `TestHostStartsNoServiceWhenNoProfileNeedsOne` |
| <a id="HS-D7"></a>[`HS-D7`](#HS-D7) | *Implementation decision.* **One input contract for every host half** (`launchservice.Input`): a `0600` JSON file in a `0700` temp dir named by `YOLO_HOST_SERVICE_INPUT`, read once and removed by the service. Carries the three wire tables, caller token, host broker private socket, and `AgentDelivery.EnvSources`; inherits launch env as fallback. `launchservice.HalfEnv` marks the host half | 2026-09-28 | [§2.3](#43-the-address-and-the-caller-secret) | ✅ `TestTheHostHalfServesFromItsInputAndPublishesNoFile`, `TestTheHostHalfReadsNoKeyFile` |
| <a id="HS-D8"></a>[`HS-D8`](#HS-D8) | *Implementation decision.* **Not the jail's supervisor.** One launch-side runner (`internal/launchservice`) serves both `yolo host` and `macos-user`, sharing the daemon readiness protocol (`paths.JailDaemonReadyFDEnv`) with `yolo-jaild supervise` while owning readiness pipes, logs, and crash lifelines. Revised 2026-10-04 by [HS-D28](#HS-D28) to add restart supervision on reserved sockets | 2026-09-28 | [§2.4](#44-lifetime) | ✅ `TestStartWaitsForReadinessAndStopEndsTheService`, `TestAServiceEndsWhenItsLaunchIsGone` |
| <a id="HS-D9"></a>[`HS-D9`](#HS-D9) | *Implementation decision.* **Ports are picked by the launch** (`launchservice.NewPlan`, `127.0.0.1:0`), dropping user `adapters` overrides for those conversions (`launchservice.WithoutOverrides`). Revised by [HS-D26](#HS-D26) to hold each picked port as a reserved socket | 2026-09-28 | [§2.3](#43-the-address-and-the-caller-secret) | ✅ `TestNewPlanMovesEveryDeclaredAddress` |
| <a id="HS-D10"></a>[`HS-D10`](#HS-D10) | *Implementation decision.* **The host footer names a bridged selection** a host launch serves (`hostFooterTables`), revising [FT-D1](agent-footer.md) for bridged selections | 2026-09-28 | [§2.6](#46-every-front-door) | ✅ `TestHostFooterNamesABridgedSelectionTheHostServes` |
| <a id="HS-D11"></a>[`HS-D11`](#HS-D11) | *Implementation decision,* [§2.4](#44-lifetime)'s steps: 5 s `ReadyTimeout`, own process group, `RunAgent` signal forwarding, 2 s `StopGrace`, fd 4 crash lifeline (`YOLO_HOST_SERVICE_LIFELINE_FD`). Revised 2026-10-04 by [HS-D28](#HS-D28) (`WatchDeath` replaced by `Running.Supervise`) | 2026-09-28 | [§2.4](#44-lifetime) | ✅ `TestRunAgentForwardsTermToTheAgent`, `TestStopKillsAServiceThatIgnoresTerm`, `TestAServiceEndsWhenItsLaunchIsGone` |
| <a id="HS-D12"></a>[`HS-D12`](#HS-D12) | *Implementation decision,* [OQ-HS4](#OQ-HS4)'s gate: origin checked on `packload.Pack.Official` (later-wins holder) and argv[0] must be `yolo` (`execx.SelfExecArgv`). Widened 2026-10-04 by [HS-D27](#HS-D27) to admit `packload.Pack.Local` | 2026-09-28 | [§3](#3-threat-model-and-origin-admission) | ✅ `TestResolvePackMarksOnlyAnEmbeddedEntryOfficial`, `TestAdmitRefusesAnArgvThatIsNotYoloAndAMissingHalf` |
| <a id="HS-D13"></a>[`HS-D13`](#HS-D13) | *Implementation decision.* A host half with nothing to serve answers `failed` on its readiness pipe and exits rather than idling. Its earlier "adapter route only" half was superseded 2026-10-05 by [HS-D30](#HS-D30) | 2026-09-28 | [§2.2](#42-the-trigger) | ✅ `TestAHostHalfWithNothingToServeFailsItsReadiness` |
| <a id="HS-D14"></a>[`HS-D14`](#HS-D14) | *Implementation decision,* [§2.7](#47-macos-user). On `macos-user`, every profiled agent's pairing counts; the service starts after host services and before the sandboxed command, and stops when the command returns; jail-daemon decline and dry run note the host half | 2026-09-28 | [§2.7](#47-macos-user) | ✅ `TestTheMacosUserArmStartsTheServiceAndStopsItAfterTheCommand`, `TestMacosUserComposesABridgedPairingAgainstALaunchOwnedService`, `TestTheMacosUserArmServesClaudeOnCerebrasThroughARealHostHalf` |
| <a id="HS-D15"></a>[`HS-D15`](#HS-D15) | **Maintainer ruling (2026-09-29), the doorway rule:** a credential service's host half is the same on every backend, and its **doorway** (the thin adapter an agent's client talks to, checking the launch's caller token and forwarding to the host half) opens on whichever loopback the agent sees — inside a container as a jail daemon, and outside as a launch-owned listener on `macos-user` and `yolo host` | 2026-09-29 | [§2.7](#47-macos-user), [§2.8](#48-yolo-host) | ✅ `macos-user` (`HS-D16`–`HS-D20`, verified on Mac for Codex and AWS doorways); `yolo host` (`HS-D21`–`HS-D22`) |
| <a id="HS-D16"></a>[`HS-D16`](#HS-D16) | *Implementation decision,* [HS-D15](#HS-D15). A doorway's host argv is declared as `jail_daemon.host_cmd` with `{listen}`, requiring `caller_token` and `listen` (`loopholedecl.parseJailDaemonHostCmd`). Footprint claims it for admitted origins (`Official \|\| Local`). Shipped two: `yolo internal daemon openai-auth-adapter` and `yolo internal daemon aws-credential-adapter` | 2026-09-29 | [§2.7](#47-macos-user) | ✅ `1b35ed10`, `d7e17341`, `fea3b6c7`, `f8529a43` |
| <a id="HS-D17"></a>[`HS-D17`](#HS-D17) | *Implementation decision.* Doorways run through `internal/launchservice` (`AdmitDoorway`, `AdmitDoorways`, `PlanAt`, `Start`, `Stop`, `ServeListener`). Both launch composition and `yolo check` call `AdmitDoorways`; a refused host argv is cleared and named on `Not opened outside the sandbox` | 2026-09-29 | [§2.7](#47-macos-user) | ✅ `1a276996`, `fea3b6c7`, `5b1059a1`, `6e8dce61` |
| <a id="HS-D18"></a>[`HS-D18`](#HS-D18) | *Implementation decision.* On `macos-user` the guest declines a doorway's jail daemon (`JailDaemonsRunIn`) while `ServedJailDaemons` still counts it, so the launch settles a picked port and caller token and hands both to `PlanAt` with no second composition | 2026-09-29 | [§2.7](#47-macos-user) | ✅ `1b35ed10`, `fea3b6c7` |
| <a id="HS-D19"></a>[`HS-D19`](#HS-D19) | *Implementation decision.* Codex doorway runs `openaiauthhost.serveAdapter` against the host broker socket; AWS doorway runs the jail adapter handler against the session's `aws-auth` front endpoint file (answering `ServiceUnreachable` if the host service failed at spawn; placement refusals instead refuse the launch per [HS-D34](#HS-D34)) | 2026-09-29 | [§2.7](#47-macos-user) | ✅ `d7e17341`, `fea3b6c7`, `77c9a6ef`, `4912461e`, `c7bcef10` |
| <a id="HS-D20"></a>[`HS-D20`](#HS-D20) | *Implementation decision, scope.* `yolo host`'s Codex doorway stays on its managed adapter (`openaiauthhost.Prepare`, sharing `serveAdapter`). Its AWS doorway half was revised 2026-09-29 by [HS-D21](#HS-D21) | 2026-09-29 | [§2.8](#48-yolo-host) | ✅ as scoped + [HS-D21](#HS-D21) |
| <a id="HS-D21"></a>[`HS-D21`](#HS-D21) | *Implementation decision,* [HS-D15](#HS-D15) at `yolo host`. `run.PlanHostDoorways` plans the AWS doorway through the `macos-user` mechanism (`ServedDaemons.AtHost`), feeding both the credential gate and [OQ-SSO8](agent-credentials.md#sso-decision-ledger), then `HostDoorways.Start` discloses the pack, ensures the host singleton and per-launch front, and opens the doorway via `launchservice.Start` | 2026-09-29 | [§2.8](#48-yolo-host) | ✅ `TestHostPiOnBedrockGetsCredentialsThroughALaunchOwnedDoorway`, `TestAWSAuthServesAYoloHostAgentThroughItsDoorway`, `TestHostOpensTheAWSDoorwayForEveryBedrockAgent`, `TestHostRefusesABearerBesideTheDoorwaysPointer`, `TestHostEnvNamesTheLaunchThatOpensTheDoorway`, `TestHostRefusesWhenTheDoorwayCannotStart` |
| <a id="HS-D22"></a>[`HS-D22`](#HS-D22) | *Implementation decision, scope.* At `yolo host`, a doorway opens only for a **profile-served** daemon whose gate the launched agent's selection satisfies, so Codex's ungated refresh doorway stays closed there | 2026-09-29 | [§2.8](#48-yolo-host) | ✅ `TestHostOpensTheAWSDoorwayForEveryBedrockAgent`, `TestHostOpensNoDoorwayForAnAgentOffBedrock`, `TestHostSaysNoSelectionOpensAnUngatedDoorway` |
| <a id="HS-D23"></a>[`HS-D23`](#HS-D23) | *Implementation decision.* At `yolo host`, a platform-gated doorway opens only for an agent with a client of that platform (`packload.AgentBindsPlatform`). Narrowed 2026-10-05 by [HS-D32](#HS-D32): an agent carried by the launch's wire bridge opens the doorway for the bridge alone | 2026-09-30 | [§2.8](#48-yolo-host) | ✅ `TestHostOpensNoDoorwayForAnAgentWithNoClientOfThePlatform` |
| <a id="HS-D24"></a>[`HS-D24`](#HS-D24) | *Implementation decision.* A launch-owned service's start line names only the addresses its agents' `AgentDelivery.Shape` points them at (`launchservice.Plan.PointedAt`, widened by [HS-D30](#HS-D30) to `RoutedAt`) | 2026-09-30 | [§2.3](#43-the-address-and-the-caller-secret) | ✅ `TestHostCodexClaudeRunsThroughALaunchOwnedBridge`, `TestPointedAtNamesOnlyTheAddressesTheAgentsShapeNames`, `TestTheMacosUserArmStartsTheServiceAndStopsItAfterTheCommand`, `TestTheMacosUserDryRunNamesOnlyTheRouteItsCommandIsPointedAt`, `TestAJailBridgeOnCodexPlansOnlyClaudesRoute` |
| <a id="HS-D25"></a>[`HS-D25`](#HS-D25) | *Implementation decision.* A managed launch (`openaiauthhost`) that did not start reports its own reason and login remedy (`Launch.NotServed`, `packload.LaunchServes`) instead of [HS-D22](#HS-D22)'s clause | 2026-10-01 | [§2.8](#48-yolo-host) | ✅ `TestAHostLaunchWhoseManagedLaunchDidNotStartSaysWhy`, `TestPrepareNeverLogsInWithoutATerminal`, `TestAPointerIsDeliveredOnlyWhereItsDaemonIsServed` |
| <a id="HS-D26"></a>[`HS-D26`](#HS-D26) | *Implementation decision,* revising [HS-D9](#HS-D9). Each picked port is held as a **reserved port** (`internal/launchservice/reserve.go`) and passed to the child from fd 5 (`YOLO_HOST_SERVICE_LISTEN_FDS`), listened on via `launchservice.Listen`. Jail counterpart: [NC-D69](../plans/notch-convergence.md#NC-D69) | 2026-10-01 | [§2.3](#43-the-address-and-the-caller-secret) | ✅ `TestAPlannedPortStaysTheServicesWhenAnotherListenerAsksFirst`, `TestHostBridgesPickedPortsAreStillItsOwnWhenAnotherListenerAsksFirst`, `TestHostAWSDoorwaysPickedPortIsStillItsOwnWhenAnotherListenerAsksFirst`, `TestAMacosUserDoorwaysPickedPortIsStillItsOwnWhenAnotherListenerAsksFirst`, `TestReservePortsHoldsDistinctPortsThatRefuseConnectionsUntilReleased`, `TestListenServesTheReservedSocketItWasHandedForTheAddress` |
| <a id="HS-D27"></a>[`HS-D27`](#HS-D27) | *Implementation decision (2026-10-04 delegation; reversible).* **A local pack's host code runs as a shipped pack's does; a fetched pack's is refused.** `packload.Pack.MayRunHostHalf` (`Official \|\| Local`) governs `launchservice.Admit`, `AdmitDoorway`, and `moduleClaims`. Argv must still start with `yolo` and is disclosed non-suppressibly before start (`noteHostHalfFromALocalPack`, `noteMacosUserLocalHostCode`). No placement check on local pack source paths (matches loophole host daemons and [OQ-TP9](trust-paths.md#OQ-TP9)). Revises [OQ-HS4](#OQ-HS4) and [HS-D12](#HS-D12); fetched packs settled by [HS-D35](#HS-D35) | 2026-10-04 | [§3](#3-threat-model-and-origin-admission) | ✅ `TestAdmitRefusesAFetchedPacksHostHalfByName`, `TestAdmitDoorwayAppliesTheHostHalfRule`, `TestResolvePackMarksAFileEntryLocalAndAFetchedOneNot`, `TestHostRunsALocalPacksBridgeHostHalfAndNamesItBeforeItStarts`, `TestHostRefusesAFetchedPacksHostHalfByName`, `TestMacosUserOpensALocalPacksDoorwayOutsideTheSandbox`, `TestPackFootprintOfAPathNamesALocalDoorwaysHostArgv` |
| <a id="HS-D28"></a>[`HS-D28`](#HS-D28) | *Implementation decision (2026-10-04 delegation; reversible).* **Mid-session restart supervision on reserved sockets.** `(*Running).Supervise` restarts a dead launch-owned service or doorway on its held sockets under `Declared.Restart` (`on-failure` default, 1 s–30 s backoff), rewriting the `0600` input file and logging death and recovery. Revises [HS-D8](#HS-D8) and [HS-D11](#HS-D11) | 2026-10-04 | [§2.4](#44-lifetime) | ✅ `TestASupervisedDoorwayKilledMidSessionComesBackOnTheSameAddress`, `TestARestartPolicyOfNoLeavesTheServiceDownAndFreesItsPort`, `TestACleanExitIsNotRestartedUnderOnFailure`, `TestAStopDuringTheRestartWaitIsSilent`, `TestRunAgentRestartsAServiceThatDiesWhileTheAgentRuns`, `TestTheMacosUserArmSupervisesEachServiceAndDoorwayItStarts`, `TestTheRealCodexDoorwayComesBackOnItsAddressWhenKilled` |
| <a id="HS-D29"></a>[`HS-D29`](#HS-D29) | *Implementation decision (2026-10-04 delegation; reversible).* **Pure workers run beside the command.** Planned before the credential gate (`hostPureWorkers`, `planMacosUserWorkers`) with no reserved port and a caller token so `served_by` pointers reach the agent; unstarted workers are named on stderr; `yolo host env` and `yolo host apply` start none and name them | 2026-10-04 | [§2.2](#42-the-trigger) | ✅ `TestHostStartsAPureWorkerBesideTheCommandAndStopsItAfter`, `TestHostPointsTheCommandAtAWorkerItStarts`, `TestHostEnvNamesAPureWorkerItDoesNotStart`, `TestHostApplyNamesAPureWorkerItDoesNotStart`, `TestMacosUserStartsAHostOnlyWorkerOutsideTheSandbox`, `TestMacosUserPointsTheCommandAtAHostOnlyWorkerItStarts` |
| <a id="HS-D30"></a>[`HS-D30`](#HS-D30) | *Implementation decision (2026-10-04 delegation; reversible).* **A via or carrier starts the service's host half at a port reserved for its `via_address`** (`launchservice.NewPlan`, `wirebridged.runHostHalf`, `packload.ViaRoutedServices`, `launchservice.Plan.RoutedAt`). Supersedes [HS-D13](#HS-D13)'s "adapter route only" | 2026-10-05 | [§2.2](#42-the-trigger) | ✅ `TestMacosUserPointsAViaAtThePortThePlannedBridgeServes`, `TestMacosUserPlansTheBridgeForAViaProfile`, `TestMacosUserPlansTheBridgeForACarriedAgent`, `TestNewPlanReservesTheServicesViaAddress`, `TestTheHostHalfServesAViaRouteFromItsInput`, `TestHostCopilotOnABedrockBridgeProfileRunsThroughALaunchOwnedBridge` |
| <a id="HS-D31"></a>[`HS-D31`](#HS-D31) | *Implementation decision (2026-10-04 delegation; reversible).* **At `yolo host --`, a via is served only when the agent's environment carries the route** (`packload.FileCarriedVia` over `DerivedViaPointers`); file-carried vias stay cleared and named on `Not set at this notch`. `macos-user` serves all re-pointed agents; `yolo host env`, `yolo host apply`, and footer stay inert ([WG-I46](../design/wire-bridge-gateway.md#WG-I46)) | 2026-10-05 | [§2.2](#42-the-trigger) | ✅ `TestHostPiOnABedrockBridgeProfileStartsNoBridgeAndSaysItIsFileCarried`, `TestFileCarriedViaNamesTheConfigFileThatCarriesIt`, `TestHostApplyWritesNoViaAddressForAViaProfile`, `TestHostEnvDeriveGetsNoViaURL`, `TestHostFooterTablesCarryNoViaAddress` |
| <a id="HS-D32"></a>[`HS-D32`](#HS-D32) | *Implementation decision (2026-10-04 delegation; reversible).* **The bridge receives the carried agent's served-daemon pointers and platform region variables** (`packload.ServiceCredentialVars`). Narrows [HS-D23](#HS-D23): at `yolo host --`, the AWS doorway opens for the bridge carrying a clientless agent (`run.PlanHostDoorwaysFor`), and its pointer/token are removed from the agent's environment | 2026-10-05 | [§2.8](#48-yolo-host) | ✅ `TestHostOpensTheAWSDoorwayForTheBridgeCarryingCopilot`, `TestTheMacosUserBridgeIsHandedTheAWSDoorwaysPointerForTheAgentItCarries` |
| <a id="HS-D33"></a>[`HS-D33`](#HS-D33) | *Implementation decision (2026-10-04 delegation; reversible).* A via starts its service only when it re-points the agent (`packload.ViaRePoints`; otherwise `NoEffect` / `packload.ViaNoEffect`), and `yolo host env` and `yolo host apply` name the launch that serves a via or carrier | 2026-10-05 | [§2.2](#42-the-trigger) | ✅ `TestViaRoutedServicesCountsOnlyAnAgentTheViaRePoints`, `TestHostAgyOnABedrockBridgeProfileStartsNoBridge`, `TestTheMacosUserArmStartsNoBridgeForAViaThatRePointsNothing`, `TestHostEnvNamesTheLaunchThatServesAViaOrCarrier`, `TestHostApplySaysWhereAViaOrCarrierTakesEffect` |
| <a id="HS-D34"></a>[`HS-D34`](#HS-D34) | *Implementation decision, under the parity principle (reversible).* **A doorway whose host service the placement rule refuses refuses the launch on every backend** (`refusePlacementOfDoorways`, before keeper spawn, join, or dry-run plan), rather than opening and answering `ServiceUnreachable` | 2026-11-06 | [§2.5](#45-failure-paths) | ✅ `TestMacosUserRefusesADoorwayWhoseServiceThePlacementRuleRefuses`, `TestMacosUserDryRunRefusesADoorwayWhoseServiceThePlacementRuleRefuses`, `TestContainerRefusesADoorwayWhoseServiceThePlacementRuleRefuses`, `TestHostDoorwaysStartRefusesWhenThePlacementRuleRefusesTheDoorwaysService` |
| <a id="HS-D35"></a><a id="OQ-HS5"></a>[`HS-D35`](#HS-D35) ([OQ-HS5](#OQ-HS5)) | *Designer decision (2026-12-07, reversible by the owner), settling [OQ-HS5](#OQ-HS5).* **Option (a) — Keep refusing a fetched pack's host half and doorway by name.** Only a shipped or local pack (`packload.Pack.MayRunHostHalf`: `Official \|\| Local`) may run a service's `host_daemon` or a doorway's `jail_daemon.host_cmd` at `yolo host` and on `macos-user`; a fetched (`git+`) pack is refused by name with the next step of selecting a local checkout by its `file://` path. **Why:** follows the standing owner ruling for host-side sidecars ([OQ-EW1](../design/agent-event-watchers.md#14-decision-ledger), 2026-09-29: *"Yes A."* — only the user's own word declares host-side code; fetched packs are refused by name) and keeps the already-built admission boundary ([HS-D27](#HS-D27)). **Rejected alternatives:** **(b)** a one-time approval at `yolo pack install` (pruned by [OQ-TP9](trust-paths.md#OQ-TP9), which deleted fetched-pack approval prompts as theatre); **(c)** admitting fetched packs like local packs with argv disclosure before start (runs third-party code on the host outside every sandbox at every launch that needs it). **Tension preserved for the owner:** a fetched pack's *loophole* `host_daemon` still runs unconfined at a container launch (`TestFetchedPackLoopholeSpawnsAndCrossesWithNoApproval`); if the owner wants fetched-pack host halves and host-side sidecars unified with loophole host daemons, they may overturn `HS-D35` to (c) alongside revisiting [OQ-EW1](../design/agent-event-watchers.md#14-decision-ledger) | 2026-12-07 | [§1](#12-terms), [§3](#3-threat-model-and-origin-admission) | ✅ already built by [HS-D27](#HS-D27) (`packload.Pack.MayRunHostHalf`, `launchservice.Admit`, `launchservice.AdmitDoorway`; pinned by `TestAdmitRefusesAFetchedPacksHostHalfByName`, `TestAdmitDoorwayAppliesTheHostHalfRule`, `TestHostRefusesAFetchedPacksHostHalfByName`) |

## 5. Related documents

| Doc | Relation |
| :--- | :--- |
| [`wire-bridge.md`](wire-bridge.md) | The wire-bridge service, [WB-D4](wire-bridge.md#wb-d4), [WB-D13](wire-bridge.md#wb-d13), [WB-D18](wire-bridge.md#wb-d18), [WB-D19](wire-bridge.md#wb-d19) |
| [`host-daemon-ownership.md`](host-daemon-ownership.md#HD-R1) | [HD-R1](host-daemon-ownership.md#HD-R1) (no-singleton ruling) and [HD-D1](host-daemon-ownership.md#HD-D1) (per-session dir on `macos-user`) |
| [`jail-keeper.md`](jail-keeper.md) | [OQ-JL9](jail-keeper.md#OQ-JL9) (host services stay per-launch), [JL-D38](jail-keeper.md#JL-D38) and [JL-D43](jail-keeper.md#JL-D43) (`macos-user` keeper ownership) |
| [`agent-credentials.md`](agent-credentials.md) | [OQ-OA6](agent-credentials.md#oq-oa6) (OpenAI refresh adapter) and [OQ-SSO8](agent-credentials.md#sso-decision-ledger) (AWS override check) |
| [`host-agent-environment.md`](host-agent-environment.md) | [OQ-HC3](host-agent-environment.md#oq-hc3) (`yolo host apply` computed layer) and [HC-D26](host-agent-environment.md#HC-D26) (`Pack.MayRunHostHalf` for host MCP) |
| [`loophole-system.md`](loophole-system.md) | [The placement rule](loophole-system.md#the-placement-rule) enforced by [HS-D34](#HS-D34) |
| [`trust-paths.md`](trust-paths.md) | [OQ-TP9](trust-paths.md#OQ-TP9) and [TP-D1](trust-paths.md#TP-D1) (origin admission and spawn-boundary disclosure) |
| [`notch-convergence.md`](../plans/notch-convergence.md) | [OQ-NC1](../plans/notch-convergence.md#7-decision-ledger), [NC-D2](../plans/notch-convergence.md#7-decision-ledger), [NC-D65](../plans/notch-convergence.md#NC-D65), [NC-D69](../plans/notch-convergence.md#NC-D69) |
| [`declaration-parity.md`](../design/declaration-parity.md) | P1, [OQ-DP8](../design/declaration-parity.md#decision-ledger), [OQ-DP9](../design/declaration-parity.md#decision-ledger), [DP-I10](../design/declaration-parity.md#DP-I10) |
| [`wire-bridge-gateway.md`](../design/wire-bridge-gateway.md) | [WG-I8](../design/wire-bridge-gateway.md#WG-I8), [WG-I12](../design/wire-bridge-gateway.md#WG-I12), [WG-I46](../design/wire-bridge-gateway.md#WG-I46) |
