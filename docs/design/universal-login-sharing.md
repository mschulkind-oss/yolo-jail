---
title: "One login per machine — sharing credentials between the host and every jail"
date: 2026-10-13
status: accepted
stage: BUILT
next: "Measure a live yolo host -- pi login/refresh cycle with host_shared_credentials = true on a real host; graduate into docs/reference/agent-credentials.md"
tags: [credentials, auth, host, jails, shared-credentials, pi, muse, oauth, subscription]
summary: "yolo already shares an agent's login across every jail on a machine through a pack-declared machine-scope state dir plus the shared_credentials hook. This design extends that sharing to yolo host -- <agent> via managed host views (never mutating real-home credential files), behind a user-scope opt-in switch (host_shared_credentials, default false) paired with pack-declared redirection, and leaves cross-agent model-login translation (pi/Muse) out of scope. OQ-ULS1 to OQ-ULS3 are settled 2026-12-02 as designer decisions ULS-D1 to ULS-D3 (reversible by the owner)."
vantage:
  status-chip: true
---

# One login per machine — sharing credentials between the host and every jail

**Status:** 2026-12-02. Built for [ULS-D1](#ULS-D1)–[ULS-D3](#ULS-D3) (designer decisions,
reversible by the owner): user-scope `host_shared_credentials` (`internal/config/hostsharedcredentials.go`,
`internal/config/validate.go`, `internal/cli/config_ref.txt`), pack `host_view` declaration on
`shared_credentials` hooks (`internal/packdecl/hostview.go`, declared `mode = "session_home"` on
`packs/pi/pack.toml`), `sessionhome.Spec.Overrides` (`internal/sessionhome/sessionhome.go`),
host-only `flock` + bounded seed/harvest + resident-parent wiring (`internal/cli/hostcredview.go`,
`internal/cli/host.go`, `internal/cli/hostsessionhome.go`, `internal/paths/paths.go`),
`hostClaudeView` config opt-in (`internal/cli/hostclaudeview.go`), and `yolo check` reporting
(`internal/cli/check/section_hostsharedcreds.go`). **MEASURED:** unit tests covering config scope
refusal, `packdecl` `host_view` validation, `sessionhome.Spec.Overrides`, launch-boundary seed and
exit-boundary harvest, concurrent mtime conflict resolution, symlink/oversize/lock-timeout
non-fatal degradation, skipped-pack disclosure, `hostClaudeView` config opt-in, `yolo prune`
preservation, and `yolo check` reporting. **UNMEASURED:** no live `yolo host -- pi` or
`yolo host -- claude` login/refresh turn against a real provider on a real host.

> **In short.** The machine store already makes one login serve every jail; `yolo host -- <agent>`
> reaches it through a yolo-managed host view — never by mutating real-home credential files —
> gated on both a pack-declared redirection target and a user-scope opt-in switch, while agents
> with incompatible model-login schemas keep separate stores.

**Why it matters.** A user with a host login and three jails authenticates a different copy in each,
and the copy the next launch reaches is whichever one is freshest — so "I already logged in" is
usually true of some other notch.

**The shape.** One managed host-view rule ([ULS-D1](#ULS-D1)) under `paths.HostAgentStoreDir`
(`~/.local/share/yolo-jail/host-agents/<pack>`, `0700`, never mounted by any jail), turned on only
when both the pack declares its redirection target and user config sets `host_shared_credentials =
true` ([ULS-D2](#ULS-D2)), with cross-agent model-login translation left out of scope
([ULS-D3](#ULS-D3)).

**Cost.** A host agent that opts into sharing reads a credential a confined jail could write
(mitigated by boundary validation, opt-in default, and host-only view isolation). Agents without a
narrow redirection knob keep their own real-home login at `yolo host`, and `pi` and `muse-code`
keep separate logins.

**Start at [§4](#4-how-the-host-reaches-the-store)** — the managed host-view contract. The
inventory in [§2](#2-what-exists-today) and the cross-agent boundary in
[§5](#5-the-pimuse-translation-layer) follow from it.

**Needs your ruling:** None.

**Reads with:** [`../reference/agent-credentials.md`](../reference/agent-credentials.md) (what is
built today; the credential boundary and the per-backend table),
[`provider-reachability-and-model-names.md`](provider-reachability-and-model-names.md#9-decision-ledger)
([OQ-PR2](provider-reachability-and-model-names.md#9-decision-ledger), the ruling this design
extends: pack-declared only, adopted incrementally),
[`claude-login-without-interception.md`](claude-login-without-interception.md) (the one host view
that exists, [CL-D27](claude-login-without-interception.md#CL-D27)),
[`mcp-auth-sharing.md`](mcp-auth-sharing.md#98-how-this-sits-with-one-model-login-for-several-agents)
(MCP sign-ins reconciled with model logins),
[`agent-credentials.md`'s OpenAI section](../reference/agent-credentials.md#the-openai-subscription-credential-service)
and [`keychain-from-a-jail.md`](keychain-from-a-jail.md) (the host-canonical and native-store
directions), and [`universal-login-sharing-plan.md`](universal-login-sharing-plan.md) (the
implementation plan seed — ready for a planner to complete against the tree).

---

## 1. The goal

**Every agent-native model credential yolo manages can be shared between the host and every jail
through a single opt-in host-view mechanism, without mutating the user's real home.**

Stated as properties of the system:

- **P1 — one login, opt-in at the host.** A credential is taken once per *machine* across jails.
  When the user opts into host sharing (`host_shared_credentials = true`), a login taken in a jail
  reaches `yolo host -- <agent>`, and a login taken during `yolo host -- <agent>` propagates back
  to the machine store for every later jail, without a copy step the user has to remember.
- **P2 — one canonical store, isolated host views.** Each credential has one canonical machine
  store, and `yolo host -- <agent>` reads and writes a yolo-managed **host view** *(coined here: a
  host-only directory under `paths.HostAgentStoreDir(<pack>)`, `0700`, never bind-mounted into any
  jail, standing in for the agent's credential store for the duration of a host launch)*. The user's
  real-home credential file is never read, symlinked, or overwritten.
- **P3 — pack-declared capability, user-scope trust switch.** Following
  [`OQ-PR2`](provider-reachability-and-model-names.md#9-decision-ledger), how an agent's credential
  store is redirected is a property its **pack declares**, never a switch on tool names in core.
  Whether the host consumes jail-writable credentials is a **user-scope** opt-in switch, refused in
  workspace/project config.
- **P4 — the boundary is a decision, not an accident.** Sharing with the host crosses the
  credential boundary on purpose. Every host-shared launch validates the file at the boundary,
  discloses the view path, and degrades safely to the user's own real-home login on any failure.

**Non-goals.** This design does not move a credential to the host's real home as the canonical copy
(the real home is what jails exist to keep out of reach); it does not add a static-key path for a
subscription-only provider ([§6](#6-what-this-does-not-license)); it does not fold a provider's
API-key names into the same mechanism — those already travel
[`env_sources`](../reference/providers.md#the-credential-gate); it does not cover remote MCP server
sign-ins (owned by [`mcp-auth-sharing.md`](mcp-auth-sharing.md)) or OS Keychain logins such as
Copilot's (owned by [`keychain-from-a-jail.md`](keychain-from-a-jail.md)); and it does not build a
cross-agent model-login translation layer ([ULS-D3](#ULS-D3)).

## 2. What exists today

Two mechanisms already share a model credential across jails, in opposite directions, and neither
generalizes the other.

| Mechanism | Canonical copy | Who reads it | Declared by | Built in |
| :--- | :--- | :--- | :--- | :--- |
| **Machine-shared agent file** | a pack's machine-scope `state` dir (`paths.GlobalHome()`, `<GlobalStorage>/home/<shared-dir>`) | every jail (a relative symlink from the agent's own path, `linkSharedCredential` → `linkIntoSharedDir` → `linkThroughShared`) | the `state` (`scope = "machine"`) contribution plus the `shared_credentials` hook | [`packhooks.go`](../../internal/entrypoint/packhooks.go), [`sharedlink.go`](../../internal/entrypoint/sharedlink.go), [`shareddirsources.go`](../../internal/cli/run/shareddirsources.go) |
| **Host-owned credential service** | the host daemon's own state (OpenAI subscription, AWS SSO) | Codex, Pi and opencode through yolo-managed views; an in-jail adapter | the pack's loophole and `env_sources`/`awsauth` pointer | [`agent-credentials.md`'s OpenAI section](../reference/agent-credentials.md#the-openai-subscription-credential-service), [`packs/aws-auth`](../../packs/aws-auth/pack.toml) |

Four shipped packs declare the `scope = "machine"` `state` + `shared_credentials` hook pair
(verified at `9895349f7`):

- [`packs/claude/pack.toml`](../../packs/claude/pack.toml): `.claude-shared-credentials` ← `.claude/.credentials.json`
- [`packs/agy/pack.toml`](../../packs/agy/pack.toml): `.gemini-shared-credentials` ← `.gemini/antigravity-cli/antigravity-oauth-token`
- [`packs/pi/pack.toml`](../../packs/pi/pack.toml): `.pi-shared-credentials` ← `.pi/agent/auth.json`
- [`packs/muse-code/pack.toml`](../../packs/muse-code/pack.toml): `.muse-shared-credentials` ← `.config/muse/auth.json`

Four facts about the current tree shape this design:

- **`yolo host apply` runs no pack hooks.** `hook` is the sole remaining entry in
  `render.hostUnimplemented` ([DP-I10](declaration-parity.md#DP-I10)), and `yolo host apply` starts
  no agent process. Host credential sharing therefore lives on `yolo host -- <program>`, never in
  `yolo host apply`.
- **One host view already exists for Claude.**
  [`hostClaudeView`](../../internal/cli/hostclaudeview.go) ([CL-D27](claude-login-without-interception.md#CL-D27))
  points `yolo host -- claude` at `paths.HostAgentStoreDir("claude")`
  (`~/.local/share/yolo-jail/host-agents/claude`, `0700`, never mounted by any jail) via
  `CLAUDE_SECURESTORAGE_CONFIG_DIR` (plus a scoped `security` PATH adapter on macOS), kept current
  by a launch-owned private `claude-oauth-broker` (`--end-with-pid`,
  [HD-D23](host-daemon-ownership.md#HD-D23)). It is off by default behind
  `YOLO_CLAUDE_CREDENTIAL_VIEW=1` (`claudeview.DefaultOn("host") == false`) and never mutates
  `~/.claude`.
- **`yolo host -- <program>` already builds per-launch session homes.**
  [`prepareHostSessionHomes`](../../internal/cli/hostsessionhome.go) redirects `PI_CODING_AGENT_DIR`
  for `pi` (`packs/pi/pack.toml`, `session_homes = [{ dir = ".pi/agent", env = "PI_CODING_AGENT_DIR",
  shared = ["auth.json", ...] }]`), `CODEX_HOME` for `codex`, and `PI_CODING_AGENT_DIR` for `omp`.
  Today `pi`'s session home symlinks `auth.json` directly to the user's real `~/.pi/agent/auth.json`.
- **`yolo prune` never sweeps machine-scope credential dirs.**
  [`PruneShadowedHome`](../../internal/prune/shadowed.go) sweeps only the frozen five-entry
  `ShadowedHomePaths` (`.cache`, `.npm`, `.npm-global`, `.local`, `go`), never
  `paths.GlobalHome()/.<agent>-shared-credentials`.

## 3. The host is the missing half

The asymmetry is deliberate history, not an accident of code:

- **Jails share with each other** for the four packs that declare the pair. Log in once in any
  jailed agent, and every later jail finds it.
- **The host shares with nothing** for `pi`, `agy`, and `muse-code`, and shares with Claude only
  when opted in with `YOLO_CLAUDE_CREDENTIAL_VIEW=1`.
- **The credential services are the mirror image**: canonical on the *host*, viewed in a jail.

The host home is what a jail must not mount, so the safe direction has been "the jail gets a copy
or a service, never the host's file." A machine-scope store was added for agent-native logins
because the agent obtains its own credential and no host service hands it out. Pointing the host's
agent at a yolo-managed view of that store crosses no confinement boundary the machine store does
not already cross — what changes is that an unconfined host agent now consumes a credential a
confined jail could write. That is why host sharing is **opt-in at user scope** ([ULS-D2](#ULS-D2))
and **isolated in a managed host view** rather than linked into `$HOME` ([ULS-D1](#ULS-D1)).

## 4. How the host reaches the store

Under designer decision [ULS-D1](#ULS-D1) (2026-12-02, reversible by the owner), **Option A (managed
host view)** is the one host-sharing shape for agent-native credentials, and under
[ULS-D2](#ULS-D2) (2026-12-02, reversible by the owner), it is **opt-in twice**: the pack declares
its host-view redirection target, and the user turns host sharing on with a user-scope config
switch.

### 4.1 The managed host-view contract ([ULS-D1](#ULS-D1))

A host agent reaches the machine store through a **host view** under
`paths.HostAgentStoreDir(<pack>)` (`~/.local/share/yolo-jail/host-agents/<pack>`, `0700`, never
mounted by any jail). Two sync modes cover all four packs, chosen by what the pack declares:

| Sync mode | Applies to | How the view stays current | One writer |
| :--- | :--- | :--- | :--- |
| **Brokered live view** | Packs with a credential broker (`claude` via `claude-oauth-broker`) | Launch-owned private broker writes the view live (`CLAUDE_SECURESTORAGE_CONFIG_DIR`, plus scoped `security` PATH adapter on macOS) and adopts `/login` into the canonical store ([CL-D27](claude-login-without-interception.md#CL-D27)) | `claude-oauth-broker` owns both the canonical store and the host view |
| **Launch-boundary seed & harvest** | Non-brokered `shared_credentials` packs that declare a host-view redirection (`pi` first) | Host launcher copies the machine store file into the host view before launching the agent, stays resident, and copies a changed view back into the machine store on child exit | Host launcher (under a host-only `flock`) at launch/exit boundaries; the agent process writes only the host view during its run; jails write the machine store via `linkThroughShared` |

**Redirection mechanisms (pack-declared, no agent names in core).** A pack declaring a
`shared_credentials` hook may declare an optional `host_view` table alongside it naming how
`yolo host -- <agent>` points the agent at the managed view:

- **`mode = "session_home"`** (for packs that already declare `session_homes`, starting with
  [`packs/pi/pack.toml`](../../packs/pi/pack.toml)): `prepareHostSessionHomes` links the declared
  credential entry (`auth.json`) inside the per-launch session home to
  `paths.HostAgentStoreDir(<pack>)/<basename>` instead of the user's real `~/.pi/agent/auth.json`.
  Every other entry in `session_homes.shared` still links to the user's real directory.
- **`mode = "env"`** with `env = "<VAR>"` (for standalone credential-dir env vars such as
  `CLAUDE_SECURESTORAGE_CONFIG_DIR`): the launcher exports `<VAR>=<paths.HostAgentStoreDir(pack)>`
  into the child environment.

A pack that declares `shared_credentials` **without** `host_view` (today `agy` and `muse-code`,
until a narrow redirection knob is verified that does not redirect unrelated `$XDG_CONFIG_HOME`
state) is not redirected at `yolo host`: `yolo host -- <agent>` starts the agent on its own
real-home login and, when `host_shared_credentials = true`, prints a one-line disclosure naming why
host sharing was skipped for that pack.

**Canonical store durability.** Because the machine store (`paths.GlobalHome()/<shared-dir>`) and
broker canonical stores (`<GlobalStorage>/state/`) hold logins that cannot be re-obtained offline,
they are classified as **durable user credential state**: `yolo prune` (already true —
[`PruneShadowedHome`](../../internal/prune/shadowed.go) sweeps only `ShadowedHomePaths`) and any
future state-reset verb **must never delete** a pack's machine-scope credential directory unless an
explicit credential-logout or `--include-credentials` flag is passed. Because Option A never
mutates `$HOME`, a state reset also cannot destroy the user's own real-home login.

### 4.2 Boundary validation, concurrency, and failure paths

Every non-brokered seed and harvest runs under a host-only lock file at
`paths.HostCredLockPath(<pack>)` (`<GlobalStorage>/host-cred-locks/<pack>.lock`, a dedicated leaf
outside the loophole `state/` namespace and never mounted into any jail, so a confined process
cannot hold or unlink the host lock), with a **`5s` lock timeout**:

- **Boundary checks (on both seed and harvest).** Open with `O_NOFOLLOW` (refusing symlinks on the
  source path), verify regular file, enforce a **`1 MiB` (`1048576` bytes) size cap**, and write
  atomically (`temp` + `fsync` + `rename`, mode `0600`) inside a `0700` directory.
- **Seed trigger (once at `yolo host -- <agent>` launch start).** Under lock:
  - If the machine store file is absent or 0-byte, leave the host view empty (removing any stale
    view file from a prior launch) and record an empty launch snapshot; the agent runs its normal
    login flow, and any login it writes is harvested on exit.
  - If the machine store file is valid, atomically copy it into `paths.HostAgentStoreDir(<pack>)/<basename>`
    and record its `(sha256, mtime)` snapshot.
  - If the lock times out, the file fails boundary validation (symlink, oversized, unreadable), or
    the copy fails: **never fatal** — degrade to the user's own real-home login, print a warning
    naming the cause and `yolo config set host_shared_credentials false --user`, and launch.
- **Resident parent requirement.** When a non-brokered host view is active for a launch,
  `yolo host -- <agent>` stays resident (rather than `exec`-replacing itself) so the exit-boundary
  harvest runs reliably when the child exits, matching the existing resident path used by host
  services and session-home capture.
- **Harvest trigger (once on child exit).** Under lock:
  - If the host view file is absent, 0-byte, or its `sha256` equals the launch snapshot: no-op.
  - If the host view file changed and passes boundary validation:
    - When the machine store file is unchanged since launch (same `sha256` as launch snapshot, or
      still absent/0-byte): atomically write the host view's bytes into the machine store (`0600`).
    - When the machine store file *also* changed while the host session ran (a concurrent jail
      refreshed or re-logged in): **last-writer-wins by mtime** (the newer mtime wins; on equal
      mtimes, keep the machine store to avoid overwriting a jail's fresh refresh and print a
      warning on stderr naming both paths).
  - If harvest fails (lock timeout, unwritable machine store): print a warning to stderr naming the
    retained host view path so the login is not lost, and exit with the child's exit code.
- **Pre-existing state.** Existing real-home logins (`~/.claude/.credentials.json`,
  `~/.pi/agent/auth.json`, `~/.config/muse/auth.json`,
  `~/.gemini/antigravity-cli/antigravity-oauth-token`) are never read, migrated, linked, or deleted.
  Existing machine-scope stores under `paths.GlobalHome()` are consumed as-is on the first opted-in
  host launch.

### 4.3 Activation and disclosure ([ULS-D2](#ULS-D2))

Host credential sharing requires **both** declarations:

1. The selected pack declares `host_view` alongside its `shared_credentials` hook (workspace packs
   are already refused `shared_credentials` by [`workspaceverdict.go`](../../internal/packdecl/workspaceverdict.go),
   and `host_view` inherits that refusal).
2. User config sets **`host_shared_credentials = true`** (boolean, **default `false`**, user-scope
   only — refused in workspace/project config with the fix `yolo config set host_shared_credentials
   true --user`).

**Interaction with `YOLO_CLAUDE_CREDENTIAL_VIEW`.** While Claude's interception-replacement
measures remain in progress ([CL-D10](claude-login-without-interception.md#CL-D10),
[CL-D27](claude-login-without-interception.md#CL-D27)), `YOLO_CLAUDE_CREDENTIAL_VIEW=1` continues
to opt `yolo host -- claude` into its host view; setting `host_shared_credentials = true` also
enables Claude's host view when the `claude-oauth-broker` loophole is active. Once
[CL-D7](claude-login-without-interception.md#CL-D7) deletes `YOLO_CLAUDE_CREDENTIAL_VIEW`, Claude
reads only `host_shared_credentials`.

**Disclosure.** Every `yolo host -- <agent>` launch that activates a host view prints one line on
stderr naming the managed view path and store (never any token or credential bytes). When
`host_shared_credentials` is `false` (the default), `yolo host -- <agent>` stays silent and uses
the user's real-home login; `yolo check` reports `host_shared_credentials`'s current value and
lists which selected packs declare a `host_view` (and which `shared_credentials` packs do not),
naming `yolo config set host_shared_credentials true --user`.

### 4.4 Alternatives considered

- **Option B — Make the machine store canonical for both notches (symlink `$HOME` into the store).**
  *Rejected ([ULS-D1](#ULS-D1)).* Mutating the user's real-home credential file violates
  [OQ-NC7](../plans/notch-convergence.md#7-decision-ledger) and the real-home boundary, and couples
  the user's only host copy directly to a jail-writable inode.
- **Option C — A host credential daemon for every provider.** *Rejected ([ULS-D1](#ULS-D1)).*
  Requires a provider-specific daemon and refresh client for every agent-native login (`pi`, `agy`,
  `muse-code`), when launch-boundary seed/harvest over a managed host view solves the common case
  with zero per-provider daemons.
- **Mount the host home.** *Rejected (standing boundary).*
  [`../reference/agent-credentials.md`](../reference/agent-credentials.md) is explicit that nothing
  is mounted from the real home for credentials, and a read-write `mounts` element cannot
  substitute (refused outside `/ctx/`).
- **On by default for every pack with the pair ([OQ-ULS2](#OQ-ULS2) Option B) or per-provider user
  config ([OQ-ULS2](#OQ-ULS2) Option C).** *Rejected for landing ([ULS-D2](#ULS-D2)).* Turning host sharing on by
  default overturns [`../reference/agent-credentials.md`](../reference/agent-credentials.md)'s
  standing warning without a measured real-machine rollout; the owner can flip the default after
  measurement. Per-provider config is premature complexity for four packs (two with host-view knobs
  today).

## 5. The pi/Muse translation layer

This section names a **cross-agent credential translation** *(coined here)*: a mechanism that lets
two agents which authenticate against the same provider read and write **one** credential file,
though each expects a different schema.

Under designer decision [ULS-D3](#ULS-D3) (2026-12-02, reversible by the owner), **cross-agent
model-login translation is out of scope (Option C)**: `pi` and `muse-code` keep their own
machine-scope stores (`.pi-shared-credentials/auth.json` and `.muse-shared-credentials/auth.json`),
each sharing across every jail and eligible for host sharing under [§4](#4-how-the-host-reaches-the-store).

**Why two stores remain.** Both clients authenticate against `auth.meta.com` through the same
device flow and mint from `https://api.meta.ai/muse-code/key`; both renew automatically. Muse
writes `~/.config/muse/auth.json` as
`{schema_version, providers:{meta:{mechanism, access_token, expires_at}}}`; pi writes
`~/.pi/agent/auth.json` as a flat `providerId → credential` map, and its reader is strict.

| Option | Shape | Cost | Verdict |
| :--- | :--- | :--- | :--- |
| **A — One file, dual-parse** | both packs declare the same `at`; each agent reads the same `auth.json`. | no core code; requires one file both readers accept | **Rejected (disproved 2026-10-13):** pi's reader rejects both candidate shapes ([measured below](#the-dual-parse-spike-measured)), and the packs declare different `at` dirs |
| **B — A derive/transform** | yolo renders each agent's file from one canonical store, the way `models.json` is derived. | new core code, a sixth hook kind beyond `packdecl.KnownHooks` (`shared_credentials`, `shared_directory`, `unshare_directory`, `per_jail_history`, `boot_check`), two-way refresh coordination between two independent auto-refreshers, and resolving `META_API_KEY` precedence asymmetry | **Rejected ([ULS-D3](#ULS-D3)):** disproportionate machinery for a single vendor-specific pair; unlike MCP OAuth 2.1 ([`mcp-auth-sharing.md` §9.8](mcp-auth-sharing.md#98-how-this-sits-with-one-model-login-for-several-agents)), model logins have no shared protocol schema and no single broker owning refresh |
| **C — Leave two stores** | accept [`OQ-PR2`](provider-reachability-and-model-names.md#9-decision-ledger)'s gap; each agent keeps its own machine-shared store. | the user logs in once per agent per machine | **Chosen ([ULS-D3](#ULS-D3)).** Reopen only if a second concrete agent pair needs model-login translation or upstream schemas/refresh ownership converge |

### The dual-parse spike, measured

A read-only spike (2026-10-13) ran pi's own reader against candidate files. Muse's reader was
**not** run: the jail holds no `~/.config/muse/auth.json`, and launching the Muse CLI was out of
scope. No network is involved — the reader parses a local file. pi's reader is
`ReadOnlyAuthStorage.load()` (`dist/core/auth-storage.js:164-215`): its top level **is** the
provider map, and every value must be a `type:"api_key"` or `type:"oauth"` credential.

```console
$ export PI=/home/agent/.local/share/pi-fork/node_modules/@earendil-works/pi-coding-agent
$ node --input-type=module -e '
  const { ReadOnlyAuthStorage } = await import(process.env.PI + "/dist/core/auth-storage.js");
  const { writeFileSync } = await import("node:fs");
  const load = (doc) => {
    writeFileSync("/tmp/pi-dualparse.json", JSON.stringify(doc));
    try { new ReadOnlyAuthStorage("/tmp/pi-dualparse.json").load(); return "PASS"; }
    catch (e) { return "FAIL: " + e.message; }
  };
  console.log(load({schema_version:1, providers:{meta:{mechanism:"oauth", access_token:"a", expires_at:1}}}));
  console.log(load({schema_version:1, providers:{meta:{type:"oauth", access:"a", refresh:"r", expires:1}}}));
  console.log(load({meta:{type:"oauth", access:"a", refresh:"r", expires:1}, providers:{meta:{}}}));
'
FAIL: Invalid auth.json credential for provider "schema_version"
FAIL: Invalid auth.json credential for provider "schema_version"
FAIL: Invalid auth.json credential for provider "providers"
```

- **The Muse shape is rejected before `providers` is ever reached.** The reader walks the top level,
  meets the `schema_version` number first, and rejects it as a credential for a provider of that name.
- **A Muse-shaped file whose provider *values* are valid pi credentials fails identically** — the
  `schema_version` key still comes first.
- **A flat pi map with an extra `providers` key fails too.** An unknown top-level key is never
  tolerated.

A's storage half is unmet as well: the two packs declare different machine-scope `at` dirs today —
pi at `.pi-shared-credentials` ([`packs/pi/pack.toml`](../../packs/pi/pack.toml)) and Muse Code at
`.muse-shared-credentials` ([`packs/muse-code/pack.toml`](../../packs/muse-code/pack.toml)) — while
[`sharedlink.go`](../../internal/entrypoint/sharedlink.go)'s base-name join works inside a single
`at` dir.

> [!NOTE]
> **Precedence asymmetry (retained warning if [ULS-D3](#ULS-D3) is ever reopened).** A stored pi
> credential wins over `META_API_KEY`, while Muse lets `META_API_KEY` override its login. Any
> future cross-agent translation must settle which source is authoritative before sharing one store.

## 6. What this does not license

- **No static key for a subscription-only provider.** Muse Code for this user mints from a
  subscription and cannot issue a Model API key, so a `META_API_KEY` plus `env_sources` is not a
  solution to Muse auth and must not be proposed as one.
- **Nothing is shared that the pack does not declare.** No config key expresses which file a pack
  shares, matching [`OQ-PR2`](provider-reachability-and-model-names.md#9-decision-ledger); a
  read-write `mounts` element cannot substitute.
- **The host real home is never a mount source and never mutated for sharing.** A managed host view
  under `paths.HostAgentStoreDir(<pack>)`, never `$HOME`.
- **Workspace config can never enable host sharing.** `host_shared_credentials` is user-scope only.
- **No `yolo prune` or state-reset path may delete machine-scope credential stores** without an
  explicit credential-logout / `--include-credentials` action.
- **Not a generalization of Claude's OAuth interception.** The broker serializes a refresh; it is
  not a credential store every agent reads.

## 7. Risks and observable done-conditions

| Risk | Mitigation |
| :--- | :--- |
| A jail writes a malformed or poisoned file into the machine store, which a host agent then reads | Opt-in user-scope default (`host_shared_credentials = false`, [ULS-D2](#ULS-D2)); `O_NOFOLLOW` + regular-file + `1 MiB` boundary validation before seeding; host view under `paths.HostAgentStoreDir` is never mounted by any jail ([ULS-D1](#ULS-D1)) |
| A `yolo prune` or state reset destroys a login that cannot be re-obtained offline | Machine-scope credential directories are durable user credential state and excluded from prune/reset; `$HOME` is never mutated ([ULS-D1](#ULS-D1)) |
| A host agent refuses or lacks a narrow credential-redirection knob | Packs without `host_view` (today `agy`, `muse-code`) decline host sharing cleanly, disclose why, and run on their own real-home login ([§4.1](#41-the-managed-host-view-contract-uls-d1)) |
| Concurrent jail refresh races with a non-brokered host session | Host-only `flock` (`5s` timeout) serializes seed/harvest; unchanged host views never overwrite the machine store; concurrent updates resolve last-writer-wins by mtime with a stderr warning on ties ([§4.2](#42-boundary-validation-concurrency-and-failure-paths)) |
| A broken share blocks a host launch | Never fatal: any seed failure degrades to the user's real-home login with a warning naming the cause and `yolo config set host_shared_credentials false --user` |

**What done looks like (observable outcomes):**

1. `yolo config set host_shared_credentials true --user` succeeds; setting `host_shared_credentials`
   in workspace config is refused naming `--user`.
2. With `host_shared_credentials = true`, `yolo host -- pi` seeds `paths.HostAgentStoreDir("pi")/auth.json`
   from `~/.local/share/yolo-jail/home/.pi-shared-credentials/auth.json`, links the session home's
   `auth.json` to that host view, prints a disclosure naming the view path, and leaves
   `~/.pi/agent/auth.json` untouched.
3. A credential change written inside `yolo host -- pi` (with `host_shared_credentials = true`) is
   harvested back to `~/.local/share/yolo-jail/home/.pi-shared-credentials/auth.json` on child exit
   and observed by the next jailed `pi` launch.
4. `yolo host -- agy` and `yolo host -- muse` (packs declaring `shared_credentials` without
   `host_view`) disclose why host sharing is skipped when `host_shared_credentials = true` and run
   on their own real-home logins.
5. `yolo prune --apply` leaves every pack's machine-scope credential directory intact.
6. `yolo check` reports `host_shared_credentials` and which selected packs declare `host_view`.

## 8. Open Questions

None. Every filed question is settled in the [Decision Ledger](#9-decision-ledger)
([OQ-ULS1](#OQ-ULS1) / [ULS-D1](#ULS-D1), [OQ-ULS2](#OQ-ULS2) / [ULS-D2](#ULS-D2), and
[OQ-ULS3](#OQ-ULS3) / [ULS-D3](#ULS-D3) are designer decisions from 2026-12-02 that the owner may
overturn).

## 9. Decision Ledger

Prior ruling extended here, plus designer decisions settling [OQ-ULS1](#OQ-ULS1) to
[OQ-ULS3](#OQ-ULS3) (marked below as reversible by the owner):

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| [OQ-PR2](provider-reachability-and-model-names.md#9-decision-ledger) | Sharing an agent-obtained credential across jails is pack-declared only, and providers are adopted incrementally. Extended here to the host notch. | 2026-10-12 | [§4](#4-how-the-host-reaches-the-store) | machine-share for four packs; host view for Claude only |
| <a id="ULS-D1"></a><a id="OQ-ULS1"></a>**ULS-D1 ([OQ-ULS1](#OQ-ULS1))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — Managed host view (`paths.HostAgentStoreDir(<pack>)`, `0700`, never mounted by any jail), never mutating `$HOME`.** Brokered packs (`claude`) keep their live broker view ([CL-D27](claude-login-without-interception.md#CL-D27)); non-brokered `shared_credentials` packs that declare `host_view` (`pi` first, via `session_home` binding) use launch-boundary seed and exit-boundary harvest under a host-only `flock` (`5s` timeout, `O_NOFOLLOW`, `1 MiB` cap, atomic `0600` writes, resident parent, non-fatal fallback to real-home login). Packs without a narrow redirection knob (`agy`, `muse-code`) decline host sharing with a disclosure and run on their own real-home login. Machine-scope credential directories (`paths.GlobalHome()/<shared-dir>`) and broker canonical stores are durable user credential state and excluded from `yolo prune` / state resets. Rejected alternatives: **B** (symlinking `$HOME` into the machine store — violates [OQ-NC7](../plans/notch-convergence.md#7-decision-ledger) and real-home isolation); **C** (a host credential daemon per provider — unnecessary machinery for non-brokered files) | 2026-12-02 | [§4.1](#41-the-managed-host-view-contract-uls-d1), [§4.2](#42-boundary-validation-concurrency-and-failure-paths), [§4.4](#44-alternatives-considered) | ✅ `hostClaudeView`, `internal/packdecl/hostview.go`, `packs/pi/pack.toml`, `internal/sessionhome/sessionhome.go`, `internal/cli/hostcredview.go` |
| <a id="ULS-D2"></a><a id="OQ-ULS2"></a>**ULS-D2 ([OQ-ULS2](#OQ-ULS2))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — Opt-in twice: pack declares `host_view` capability, and user config sets `host_shared_credentials = true` (boolean, default `false`, user-scope only).** Workspace/project config is refused naming `yolo config set host_shared_credentials true --user`, and workspace packs cannot declare `shared_credentials` or `host_view`. `YOLO_CLAUDE_CREDENTIAL_VIEW=1` stays honored until [CL-D7](claude-login-without-interception.md#CL-D7) retires it, after which Claude reads only `host_shared_credentials`. Rejected alternatives: **B** (on by default on landing — overturns [`agent-credentials.md`](../reference/agent-credentials.md)'s standing warning without a real-machine measurement; owner may flip the default later); **C** (per-provider user config — premature complexity for four packs) | 2026-12-02 | [§4.3](#43-activation-and-disclosure-uls-d2), [§4.4](#44-alternatives-considered) | ✅ `internal/config/hostsharedcredentials.go`, `internal/config/validate.go`, `internal/cli/hostclaudeview.go`, `internal/cli/check/section_hostsharedcreds.go` |
| <a id="ULS-D3"></a><a id="OQ-ULS3"></a>**ULS-D3 ([OQ-ULS3](#OQ-ULS3))** | *Designer decision (2026-12-02, reversible by the owner).* **Option C — Cross-agent model-login translation (`pi`/`muse-code`) is out of scope; leave two stores.** Each pack keeps its own machine-scope store (`.pi-shared-credentials/auth.json` and `.muse-shared-credentials/auth.json`). Reopen only if a second concrete agent pair needs model-login translation or upstream schemas/refresh ownership converge. Rejected alternatives: **A** (one file, dual-parse — disproved by the 2026-10-13 spike: pi's `ReadOnlyAuthStorage.load()` rejects both candidate shapes, and the packs declare different `at` dirs); **B** (general derive/transform framework — disproportionate core complexity and two-way refresh-race risk for one vendor-specific pair) | 2026-12-02 | [§5](#5-the-pimuse-translation-layer) | ✅ two stores already separate |
