---
status: current
stage: CURRENT
verified: 2026-12-03
verified_commit: d6e0b8df6
covers:
  - internal/entrypoint/mcp.go
  - internal/entrypoint/platformmcpnotice.go
  - internal/packload/mcpcompose.go
  - internal/agentcoremcp/proxy.go
  - packs/chrome-devtools/pack.toml
  - packs/bedrock/pack.toml
  - packs/pi/pack.toml
  - internal/entrypoint/packbootchecks.go
  - internal/packdecl/hookflags.go
  - internal/packdecl/advisoryminversion.go
  - packs/chrome-devtools/home/.local/share/yolo-chrome-devtools/chrome-devtools-mcp-wrapper
  - internal/jailcontent/lspplugin.go
  - internal/cli/applyhostlspplugin.go
  - internal/cli/check/agentcorewebsearch.go
  - internal/cli/check/section_hostfloor.go
  - internal/cli/check/section_hostretiredfiles.go
  - internal/cli/run/prepare.go
  - internal/agentcfg/luahook/derive.go
  - internal/entrypoint/mcp_wrappers.go
  - internal/entrypoint/packsurfaces.go
  - internal/packload/mcpscope.go
  - internal/config/validate.go
  - internal/agentcfg/manifest/
  - packs/claude/derive.lua
  - packs/codex/derive.lua
  - packs/copilot/derive.lua
  - packs/opencode/derive.lua
  - packs/agy/derive.lua
  - packs/pi/derive.lua
tags: [mcp, lsp, packs, prism, config, wrappers, bedrock, agentcore]
summary: "How MCP and LSP server config reaches an agent: one canonical server table built from config and each selected pack's `mcp` entries (composed on the host for the notch's home; \"off\" or legacy null removes, requires_env gates, env_vars forwards named variables for codex, no ${VAR} interpolation), filtered at the derive boundary by provider `platform`, active-source capabilities, and platform-preset `provides` precedence, and published as a source that each pack's derive.lua projects into its own tool's dialect — including the Bedrock pack's `agentcore-web-search` preset and its in-jail SigV4 signing proxy (`yolo internal mcp-agentcore-web-search`), and Claude's LSP, which core renders host-side as one generated yolo-lsp plugin in every skills destination, at every launch and by `yolo host apply`. Plus the node/npx wrappers, what is left of their job now that nix-ld covers the loader, and the gap where a custom server bypasses them."
---

# MCP and LSP configuration — one table, projected per tool

**Status:** Verified 2026-12-03 against `d6e0b8df6`.
[MC-D1](#MC-D1) is built (2026-12-02) and MEASURED by unit tests: `internal/packdecl/advisoryminversion_test.go`, `internal/cli/check/section_hostfloor_advisory_test.go`, `internal/cli/check/section_hostretiredfiles_test.go`, and `packs/releasedecode_test.go` (`TestShippedPacksDecodeUnderTheLastRelease`).
[AgentCore web search on Bedrock profiles](#agentcore-web-search-on-bedrock-profiles)
([DIR-BR4](#DIR-BR4), [OQ-BR21](#OQ-BR21), [OQ-BR22](#OQ-BR22), [BWS-D1](#BWS-D1)–[BWS-D3](#BWS-D3))
is built (2026-12-02, `87bca6aac`) and MEASURED by unit and boot-render tests:
`internal/agentcoremcp/proxy_test.go`, `internal/entrypoint/bedrockwebsearch_test.go`, and
`internal/cli/check/agentcorewebsearch_test.go`. UNMEASURED: no one has called a live AgentCore
gateway or started an agent against `agentcore-web-search` (manual runbook).
UNMEASURED: no `claude` session has been started against the generated LSP plugin — the facts
about Claude's plugin loader were read statically from its bundle, and by the no-agent-tests
rule a live check is a human's ([Claude's LSP route](#lsp-claudes-route-is-a-generated-plugin)).
`yolo host apply` writes the plugin into the real home since 2026-10-04
([at the host](#at-the-host-yolo-host-apply-writes-it)); that half is covered by unit tests
that drive the apply into a temporary home, and no `claude plugin validate` has been run
against a plugin it wrote.
MEASURED on 2026-10-01 in a nested jail at `d4e435a3`: claude's rendered `mcpServers` drops a
`provides: "web_search"` server under its own login and keeps it under `-p claude=kilo`
([the recording](#a-launch-with-a-provides-server-recorded-2026-10-01)). The same launches found
the boot's drop notice naming the wrong remedy for that drop, fixed the same day: a withheld
server now gets a line of its own (MEASURED in a nested jail at `1493ac51`, the same two launches).
[Pi's MCP files](#pis-mcp-files) were checked on 2026-10-01 against pi 0.99.2's installed
source, when the pi pack moved its render to pi's own `mcp.json`.
[A pack's servers](#a-packs-servers-the-mcp-kind) and [the chrome-devtools
pack](#the-chrome-devtools-pack) were added on 2026-10-05 with the kind and the pack, and
`mcp_presets` retired on 2026-10-23 ([below](#the-retired-mcp_presets-key)). MEASURED once, in this repository's development jail on 2026-10-05: the wrapper,
started under `env -i` with only `HOME`, `PATH=/usr/bin:/bin` and the npm prefix set, handed
`--executablePath /usr/bin/chromium` to chrome-devtools-mcp 1.10.1, passed the autonomous
posture's flags by hand (no launcher in that home), and the server answered `initialize` and a
`list_pages` call with `about:blank`. UNMEASURED: no agent has been started against an entry the
pack composed, at any notch, and nothing has run on a Mac; unit tests run the wrapper against
stand-ins and `yolo host apply --assert` against a fake Node distribution.
**Needs your ruling:** None. ([MC-D1](#MC-D1), [OQ-BR21](#OQ-BR21), and [BWS-D1](#BWS-D1)–[BWS-D3](#BWS-D3) are settled as designer decisions that the owner may overturn.)

MCP config is **pack-declarative**. Core builds **one** canonical server table from the
user's config and the selected packs' `mcp` entries — pack entries under the user's, custom
entries merged, `requires_env` gates applied — and publishes it as a named
source. Each pack's `derive.lua` then *projects* that one table
into its own tool's dialect. Core knows the domain (`mcp_servers`); it never knows the tool.

LSP config follows the same shape for every agent but one. Claude takes a language server only
from a **plugin**, so core renders one plugin of its own, `yolo-lsp`, from the user's
`lsp_servers` table and writes it into every skills destination, at every launch and at
`yolo host apply` — the one place in this pipeline where core writes a vendor's format rather
than a pack
([below](#lsp-claudes-route-is-a-generated-plugin)).

Alongside that, two tiny wrapper scripts sit in front of `node` and `npx`.

| Component | Lives in |
| :--- | :--- |
| Building the canonical table, and the LSP table beside it | `internal/entrypoint` (`Env.LoadMCPServers`, `LoadLSPServers`) |
| Publishing it as a composition source | `internal/entrypoint` (`packsurfaces.go`), `internal/agentcfg/manifest` (`SourceMCPServers`, `SourceLSPServers`) |
| Capability, platform, and precedence filtering at the derive boundary | `internal/agentcfg/luahook` (`eligibleMCPServers`, `eligibleRemoteMCPServers`, `eligiblePlatformMCPServers`, `precedenceMCPServers`, `withoutProvidesKey`, `sourceCapabilities`), `internal/entrypoint/platformmcpnotice.go` |
| AgentCore web search signing proxy and `yolo check` validation | `internal/agentcoremcp` (`yolo internal mcp-agentcore-web-search`), `internal/cli/check/agentcorewebsearch.go`, `packs/bedrock/pack.toml` |
| The per-tool projection | each pack's `derive.lua`, run in `internal/agentcfg/luahook` |
| Claude's generated LSP plugin | `internal/jailcontent` (`RenderLSPPlugin`, `writeLSPPlugin`, `IsLSPPlugin`, `SetLSPServers`, `LSPPluginDir`), called from `PrepareSkills`; the table is injected by `internal/cli/run` (`refreshJailBriefings`, `prepare.go`). At the host, `internal/cli` (`applyHostLSPPlugin`, called from `applyHostSkills`) |
| The wrapper scripts | `internal/entrypoint` (`GenerateMCPWrappers`, `nodeWrapper`, `npxWrapper`) |
| Host-side validation of the two config keys | `internal/config` (`validate.go`) |

**Reads with:** [`pack-system.md`](pack-system.md) (surfaces, layers, `derive.lua`, and the
principle that core knows the domain and never the tool),
[`mise-node-dynamic-linking.md`](mise-node-dynamic-linking.md) (the loader story the wrappers
used to carry), `yolo config-ref` (the authority for `mcp_servers` and `lsp_servers`, and
for the retired `mcp_presets` key's refusal), and
[`agent-credentials.md`](agent-credentials.md#sso-backed-bedrock-credentials-aws-auth) (where
the AWS credential for `agentcore-web-search` comes from).

---

## The pipeline

```
config.toml (or legacy yolo-jail.jsonc): mcp_servers, lsp_servers
  → validated host-side
  ├─ HOST, every launch: each selected pack's `mcp` entries, `~/` joined to the
  │     notch's home, with mcp_servers merged over them
  │     (packload.ComposeMCPServers) → YOLO_MCP_SERVERS
  ├─ HOST, every launch: lsp_servers → jailcontent.writeLSPPlugin
  │     → <every skills destination>/yolo-lsp/.claude-plugin/plugin.json
  │     (Claude's LSP route; mounted at ~/.claude/skills for the claude pack,
  │     copied into the account home by the overlay on macos-user)
  ├─ HOST, `yolo host apply`: lsp_servers → cli.applyHostLSPPlugin
  │     → the same bytes (jailcontent.RenderLSPPlugin) in every skills
  │     destination of the real home
  → shipped into the jail as JSON env vars
  → in-jail LoadMCPServers(): the composed table → apply the requires_env gate
      [NO ${VAR} interpolation, at any notch]
  → published once as the canonical source tables (SourceMCPServers, SourceLSPServers)
  → at the derive boundary: filter by provider `platform`, drop MCP servers whose
      `provides` the active source already performs, apply platform-preset `provides`
      precedence, then strip `provides`, `sign_in`, and `platform` from the survivors
  → each pack's derive.lua PROJECTS those tables into its tool's format
```

**There are no per-agent `configure_*` functions and no agent registry.** Every MCP
projection, and every LSP projection except Claude's, is the pack's, not core's. Claude's LSP
plugin is the exception, and it names no agent: core writes it into every skills
destination rather than asking which one is Claude's.

### Remote MCP forms and scope

A custom `mcp_servers` entry is either a local stdio server (`command`) or a remote server
(`url`), never both. Remote endpoints require HTTPS except for localhost or loopback HTTP;
`transport` defaults to streamable HTTP and may instead be SSE. `headers` are passed through as declared; yolo does not interpolate `${VAR}`. Optional `oauth` fields include a static `client_id`,
`scopes`, and `callback_port`; no client secret is rendered into an agent configuration. The
schema and complete validation behavior are in `yolo config-ref`.

Remote rendering is an agent-pack capability, not a core switch: the pack declares the remote
transports its derive can represent, and `eligibleRemoteMCPServers` withholds every other
remote entry before Lua sees the table. Codex and pi render streamable HTTP; Claude and opencode
render HTTP and SSE. Packs without a remote-form declaration receive no remote entry, while their
local stdio entries remain unchanged. The boot notice names the agents that could not render a
server and, when applicable, the agents that did. No agent is invoked and no endpoint is contacted
while the configuration is rendered.

pi's entry in `~/.pi/agent/mcp.json` is `url` with no `type`, since a `url` selects streamable
HTTP in pi 1.0.1. `headers` is copied verbatim, so pi resolves `${VAR}` itself. `oauth` is pi's
camelCase table: `clientId`, `callbackPort`, and the scopes joined into one space-separated
`scope`. pi rejects SSE, so an `sse` server is withheld from it
([ID-24](../design/mcp-auth-sharing-plan.md#id-24)).

**The header route.** A user-level server with `sign_in = "once"` has one sign-in, shared by
every agent ([§9.6](../design/mcp-auth-sharing.md#96-delivery-routes)). Where
`yolo mcp-auth header` can answer, the derive sees that server in `ctx.mcp_one_sign_in`, with
the command to run. That is a podman jail on Linux whose mcp-auth broker runs, or the host on
Linux. pi renders the server's Authorization header as `!yolo mcp-auth header <name>` and writes
no `oauth` table. So pi takes the token from the shared sign-in at each connection, and starts no
sign-in of its own ([ID-23](../design/mcp-auth-sharing-plan.md#id-23)). Elsewhere the server
renders in the plain form above.

The graduated [managed MCP sign-in reference](managed-mcp-sign-in.md) also derives Claude's
JSON `headersHelper` only with a capturable delivered sign-in point or a usable frozen record;
other headers survive, configured Authorization and own OAuth do not. The plugin's original MCP
content stays unchanged. Nonsource consumers such as pi need matching user-level eligibility in
valid frozen launch facts, not a bundle; a workspace identity override cannot borrow the helper.
Absent legacy facts preserve baseline behavior; supplied-invalid facts render plain.

Agent packs declare supported retained formats with TOML `[native_sign_in]` and `formats = ["claude-plugin"]`; this metadata alone neither loads a plugin nor grants a server. The measured v0.18.0 reader tolerates this table without losing the program.

Yolo ships no provider-specific MCP sign-in bundle. Select only an integration pack you
explicitly supply, run `yolo config check`, then relaunch; existing user-owned integrations
remain selectable and are not removed or rewritten.
`yolo mcp-auth status [SERVER] [--json]` is token-free/effect-free and names the resolved native
entry and recovery. Header supports `--format bare|json`; unexpired issuance never redeems,
expired jail requests wake the durable poll, and host issuance never refreshes. An own client
uses `yolo config set mcp_servers.<name>.oauth.client_id <id> --user`, then config check/relaunch.
Optional callback publication is per-port leased IPv4 loopback TCP on qualifying Linux bridge
podman only; paste the full callback URL otherwise. Synthetic placement/render tests do not
prove native plugin loading, OAuth suppression/reconnect or provider acceptance. Those and
rootless/Mac/writeback witnesses remain separately owed.

`MCPServerScopes` attributes a live server as user-level only when the user's configuration and
selected packs alone compose the same name with the same sign-in identity (`url`, transport,
headers, and OAuth client ID for remote entries; command and arguments for stdio). A workspace
change to identity makes the server workspace-level; a removal has no scope. `yolo config why
mcp_servers.<name>` reports this attribution and the layer that changed it. This is attribution
only: it does not share authentication state.

### At the host notch

`yolo host apply`, and the automatic apply a wrapped launch runs, run the same pipeline from the
derive boundary on, with the same derives
([OQ-HC1](host-agent-environment.md#oq-hc1)). The tables come from the USER config alone,
composed in `internal/cli`'s `composeHostInputs` and handed to the render as the same wire
variables a launch exports ([HC-D13](host-agent-environment.md#HC-D13)). These things
differ, each named in the report:

- **A retired `mcp_presets` key is named**, with the refusal's text: the host runs no full
  config validation, so the report is where it is said.
- **A pack's `mcp` entry composes, joined to your real home**, under your own `mcp_servers`,
  when the pack is one yolo ships or one at a path on this machine. A fetched pack's entry is
  left out and named: its command would run unconfined as you whenever the agent starts
  ([HC-D26](host-agent-environment.md#HC-D26)).
- **An entry whose command or arguments name a jail-only path** (`/workspace`, the jail home,
  `/ctx`, the install prefix, `/run/yolo`) is left out, and a surface whose derive output still
  names one is refused rather than written
  ([HC-D14](host-agent-environment.md#HC-D14)).
- **`requires_env` is asked of each agent's host composition**, the environment `yolo host env
  --agent <agent>` prints, over the invoking shell's.

`yolo host -- <agent>` also installs into yolo's floor the program each such server runs (its
`bin`), since the host has no lazy launcher to install it on first use; a failure costs that
server, never the agent, and its line names `yolo host apply --assert`
([HC-D28](host-agent-environment.md#HC-D28)).

Claude at the host gets its `yolo-lsp` plugin, rendered from the same composed table into every
skills destination of the real home ([below](#at-the-host-yolo-host-apply-writes-it)), beside
`ENABLE_LSP_TOOL` in its settings; Copilot gets its native LSP file. An entry left out above is
left out of both.

### A pack's servers: the `mcp` kind

A pack contributes a server the way it contributes a provider: one `[[mcp]]` entry per
server, composed into the table under the user's own (`packload.ComposeMCPServers`,
[OQ-MP3](#OQ-MP3)). Its shape is `name`, an optional `bin`, an optional `platform` gate
([OQ-BR22](#OQ-BR22)), and `config`, which is the entry
in exactly the shape a user writes one under `mcp_servers`, its keys pinned by test to the ones
config validation knows ([MP-D6](#MP-D6)):

```toml
[[mcp]]
name = "chrome-devtools"
bin = "chrome-devtools-mcp"
config.command = "/bin/sh"
config.args = ["~/.local/share/yolo-chrome-devtools/chrome-devtools-mcp-wrapper"]
```

- **A `command` or `args` word starting `~/` names a path under the home** of the notch the
  entry renders for, and the composer writes it absolute: `/home/agent` in a container jail, the
  sandbox account's home on macos-user, yours at the host. An MCP client starts its servers with
  a scrubbed environment, so the path has to be absolute, and the home is a fact the composing
  side already has ([OQ-MP4](#OQ-MP4)). `env` values are
  literal, as everywhere.
- **Composed once per launch, on the host, for that launch's home**: the container launch puts
  the result in `YOLO_MCP_SERVERS`, the macos-user plan composes it from the staged pack tree
  for the sandbox home and bakes it into the bootstrap, and `yolo host apply` composes it for
  your home. The jail reads it as it read your table before.
- **Your entry of the same name merges over the pack's per field**, `env` per variable, and
  `"off"` (or legacy `null` in JSONC) removes it — at every notch. Your entry is written as you wrote it: a `~/` in it is not joined, so
  an `args` of yours, which replaces the pack's whole, names the wrapper by its absolute path.
- **A server name is sole-owned.** Two selected packs shipping one are refused by config
  validation, which a jail launch and `yolo check` run, and reported by `yolo pack footprint`; the
  host runs no config validation, so there the later pack in `packs` holds the name. One pack
  declaring a name twice is refused when the pack is read.
- **`bin`**, optional, names the `program` the server runs. Only the host reads it
  ([above](#at-the-host-notch)).
- **`platform`**, optional, gates the entry per render target to providers declaring that exact
  `platform` (for example, `platform = "aws-bedrock"` on `packs/bedrock`'s
  `agentcore-web-search`, [OQ-BR22](#OQ-BR22)). Entries without `platform` are unconditional.
- **`env_vars`**, optional on any stdio `mcp_servers` or `[[mcp]]` entry, is a list of valid
  environment-variable names (`[A-Za-z_][A-Za-z0-9_]*`, [BWS-D1](#BWS-D1)). `packs/codex/derive.lua`
  projects it to codex's `env_vars` array so codex forwards those variables through its scrubbed
  MCP environment without using `${VAR}` in `env`; other derives omit it because their stdio
  servers already inherit the agent's process environment.

### The rules the one loader enforces

Because every projection reads the same table, these apply **identically** to every
MCP-enabled tool.

- **Core names no server of its own.** Every entry is the user's or a selected pack's; the
  `mcp_presets` list that was core's went on 2026-10-23, and a config carrying it is refused.
- **`"off"` (or legacy `null` in JSONC) removes** a server, your own from another scope or a pack's.
- **`requires_env` gates** a server: if any listed variable is unset or empty in the jail the
  server is dropped with a notice (and a copy an earlier launch wrote is named as gated, with the
  variable and where to set it, [below](#a-launch-with-a-provides-server-recorded-2026-10-01)), and otherwise the `requires_env` key itself is **stripped**
  before the entry reaches the tool. The gate is asked **per agent**: a variable a provider
  claims reaches only the agent that selected that provider, in that agent's own env file
  ([the credential gate](providers.md#the-credential-gate)), so the server is written into
  that agent's config and no other, and the notice names the agents it was configured for
  (`loadMCPTables` in `internal/entrypoint`). Each agent's answer applies its own file the way
  its launcher sources it, so a profile that sets a variable another profile or the shared
  environment also sets, or that removes one, is honored. On `macos-user` the jail's environment
  is the root-owned session env file the launch writes before its bootstrap runs. The bootstrap
  reads that file into the gate's view and leaves its own process environment unchanged (the
  `hydrate_session_env` boot step), so a server gated on a shared `env_sources` variable is kept
  there as it is in a container. The file is the launched agent's environment, so it also holds
  the values the gate scoped to that agent. When some agent's own env file also names a
  variable, the jail-wide view keeps it only where those files show the value the shared
  environment gives it, and takes that value; otherwise it leaves the variable out, so a scoped
  value reaches only the agents whose file sets it (`scopedMCPView`). The files cannot show the
  shared value when two or more profiles set the variable to that value itself, and the server
  is then configured only for the agents whose file sets it. No `YOLO_` name is taken from the
  file: those are the launcher's.
- **Key order is insertion order** — the composed entries, each pack's in pack order and then
  the user's own — so a projection's output
  is byte-stable across boots.

> [!WARNING]
> **`${VAR}` is not interpolated by yolo, at any notch. Do not add it back as a convenience.**
> yolo writes the reference **verbatim** into every field and whoever launches the server
> resolves it from their own environment. Two independent structural reasons:
>
> 1. **The value had no layer.** Every other value in a rendered surface has a provenance
>    answer, and the host-render story depends on being able to ask *who set this key*. An
>    interpolated secret entered the file without passing through any layer, so `config diff`
>    could not attribute it and the orphan-key prune could not tell yolo's output from the
>    user's. It was a value sneaking in the side door.
> 2. **It sourced config content from process env at render time.** `env_sources` is a jail
>    *provisioning* input — what the container's environment contains. Using it as a
>    *rendering* input made the bytes written to a config file depend on the ambient
>    environment of whoever ran the render, which is the one input the confinement model
>    deliberately does not treat as configuration.
>
> It was also unnecessary, which is what made the trade one-sided: the boot hydrates every
> `env_sources` variable into the process environment before any generator runs, so it is
> already in the environment of every process the entrypoint spawns — and the consuming agent
> can resolve `${VAR}` itself. yolo resolving first bought nothing and wrote a plaintext secret
> into a file it does not own.
>
> If a real need for declared secret references appears, the honest form is a **layer** with
> provenance, resolved at launch — not a string substitution during render.

Both notches now write the same literal and **nothing warns**. The old host-side `${VAR}`
warning went with the mechanism it papered over: its first remedy was *"put the value in the
file directly"* — advice to inline a live credential into a file a pack may carry — and it was
surface-wide, so it flagged the `env` case, where a literal `${VAR}` is exactly the desired
content, in the same words as the `url` case.

**Per-agent `${VAR}` caveat (measured 2026-10-01; [below](#bedrock-search-traps)).** Claude,
copilot, and pi resolve `${VAR}` in `env`, but **codex and opencode pass `${VAR}` through as
literal text** — codex starts stdio servers with a scrubbed environment and forwards named
variables via `env_vars`, while opencode inherits the process environment and overwrites any
variable named in `environment` with the literal `${VAR}` string. Stdio servers that only need
variables already present in the agent's environment (such as `agentcore-web-search`,
[BWS-D1](#BWS-D1)) therefore omit `env` and declare `env_vars` instead.

### What the derive boundary removes

One more cut happens after the loader and before any pack sees the table, where the derive
context is built. yolo coined two terms for it, and this section is where both are defined:

- <a id="authentication-source"></a>An **authentication source** is the credential-and-endpoint
  mode an agent runs under for one launch. It is either the provider a profile selects at that
  agent's CLI name, such as Kilo or Z.AI, or, when no profile selects one, the agent's own
  built-in login, such as Claude's subscription or agy's Google sign-in. It is not the agent:
  one agent runs under different sources in different profiles.
- <a id="capability-driven-mcp-delivery"></a>**Capability-driven MCP delivery** is the
  per-render rule that omits an MCP server when the active authentication source already
  performs the job that server declares with `provides`. A search MCP is not delivered to an
  agent whose login searches natively.

The rule compares the server's `provides` with the source's capabilities, and nothing else:

1. A server with no `provides` makes no claim, and always passes.
2. A server whose `provides` names a capability the source declares is dropped. One naming any
   other capability passes. Only the exact-name match is dropped, which keeps the resolver
   generic: a future named job needs no edit to it and none to a pack.
3. `requires_env` is a separate gate, and a server has to pass both. It runs upstream, in the
   loader, so a server whose variable is absent is gone whatever the source declares. Being
   eligible by capability never stands in for the credential.

A selected provider's capabilities are a field of its row in the composed providers table. A
built-in login has no row, which is why a pack declares its agent's native `capabilities` on its
`kind: "program"` contribution (`packdecl.Manifest.NativeCapabilities`). **A selected provider
that the composed table has no row for resolves to the EMPTY set, never to the built-in one.** An
absent row means the launcher composed nothing for that name, not that the agent fell back to its
own login, and borrowing the agent's capabilities there would suppress a server on a source that
never claimed to replace it.

The decision is made per rendered target and follows the selected source, never the agent's name
and never the jail-wide pack set, so changing one agent's profile changes only that target's
result. Because it sits at the context boundary, the one place both production callers pass
through (the surface render and the env composition), no pack can opt out of it and none has to
opt in. Which packs declare which capabilities is pack data: `rg -n web_search packs/*/pack.toml`
answers it, and no list here does.

**It is not `required_capabilities`**, though the two share one vocabulary: both read an
`mcp_servers.<name>.provides`, a `providers.<name>.capabilities` in the composed table, and the
`capabilities` a pack declares for its agent's built-in login, so a change to any of those
declarations moves both. `required_capabilities` refuses a launch whose declared requirement
nothing satisfies, judging each agent by the same authentication source this rule reads, any one
agent being enough. It counts every profile of an agent's active set rather than the first alone,
and a provider the user's own config declares capabilities for, whether or not a profile selects
it. This rule chooses among things that already work. Config validation refuses
two `mcp_servers` entries that declare the same `provides`, which keeps that choice unambiguous.

**Platform gating and `provides` precedence at the same boundary.** Two more per-render cuts run
beside the capability filter in `buildDeriveCtxTable`:

1. **`platform` gate ([OQ-BR22](#OQ-BR22)).** `eligiblePlatformMCPServers`
   (`internal/agentcfg/luahook/derive.go`) keeps a `[[mcp]]` entry carrying `platform` only when
   the render target's selected provider declares that exact `platform` (`selectedPlatform(ctx)`).
   It keys on the provider's declared `platform`, never on a profile or provider name, and runs per
   render target so one agent's selection never leaks to another ([OQ-BR4](providers.md#oq-br4)).
   Excluded entries are recorded (`PlatformWithheldMCPServers`) so boot drop notices do not ask
   the user to re-declare them.
2. **Platform-preset `provides` precedence ([BWS-D3](#BWS-D3)).** `precedenceMCPServers`
   (`internal/agentcfg/luahook/derive.go`) checks every surviving platform-gated entry that
   declares `provides = "<cap>"`. When one is delivered on a render target, any non-platform-gated
   MCP server declaring the same `provides` (for example, a user's Tavily entry with
   `provides = "web_search"`) is dropped for that render target, keeping one MCP server per
   capability. `supersededMCPNotices` (`internal/entrypoint/platformmcpnotice.go`) prints one
   deduplicated notice naming both servers, and removing the preset by name
   (`mcp_servers.<name> = "off"` in `config.toml`, or `null` in legacy JSONC) restores the user's
   server unchanged.

Then `provides`, `sign_in` (the sharing decision), and `platform` are stripped from every
surviving entry, unconditionally: all three are yolo's own vocabulary, and a pack that copies an
entry verbatim into its agent's file would otherwise leak them there. Verbatim-copying derives
also strip `env_vars`, which only `packs/codex/derive.lua` projects.

> [!WARNING]
> **Do not move the `provides` strip beside the `requires_env` strip in the loader.** The
> loader runs upstream of the derive boundary, so a `provides` removed there is gone before the
> filter can read it, and capability-driven delivery silently becomes a no-op with every test
> green. The two keys are stripped at two layers on purpose: `requires_env` gates delivery and
> must go first, `provides` feeds the filter and must go after it.

#### <a id="the-capability-gate"></a>The capability gate: `required_capabilities`

A config may declare the named jobs it needs, such as `"required_capabilities": ["web_search"]`,
and a launch refuses when nothing satisfies one: no installed agent's
[authentication source](#authentication-source) declares it, no `mcp_servers` entry `provides` it,
and it is not in the baseline every agent meets (`code_editing`, `command_execution`).
`web_search` is not required by default. Every profile of an agent's active set counts, and a
`providers.<name>.capabilities` the user writes counts whether or not a profile selects it. One
census, `config.UnmetCapabilities`, answers a jail launch (before the backend dispatch),
`yolo check`, and `yolo host -- <cmd>` (user scope only), and all three print one refusal.
`YOLO_ALLOW_UNMET_CAPABILITIES=1` launches anyway. Moved here on 2026-10-16 from the deleted
`agent-auth-modes.md`.

#### A launch with a `provides` server, recorded 2026-10-01

**MEASURED** in a nested podman jail, launched from a throwaway workspace with the binary
`just build-go` made at `d4e435a3`, `YOLO_REPO_ROOT` naming that tree, and an isolated `HOME`
whose user config was `{"packs": ["claude", "kilo"], "env_sources": [{"KILO_API_KEY":
"placeholder-not-a-key"}]}`. The workspace config declared two servers, one claiming the job:

```jsonc
{"mcp_servers": {
  "probe-search": {"command": "/bin/true", "args": ["search"], "provides": "web_search"},
  "probe-plain": {"command": "/bin/true", "args": ["plain"]}}}
```

Each launch ran `jq -c .mcpServers ~/.claude.json` in place of an agent:

```console
$ yolo run --accept-config-changes -- bash -lc 'jq -c .mcpServers ~/.claude.json'
{"probe-plain":{"args":["plain"],"command":"/bin/true"}}
$ yolo run --accept-config-changes -p claude=kilo -- bash -lc 'jq -c .mcpServers ~/.claude.json'
Profile kilo: declared by kilo; claude → provider "kilo", on its "anthropic" endpoint
{"probe-plain":{"args":["plain"],"command":"/bin/true"},"probe-search":{"args":["search"],"command":"/bin/true"}}
```

Under claude's own login, which `packs/claude` declares searches natively, the server claiming
`web_search` is gone. Under Kilo, whose provider row declares no capabilities, it is delivered,
and with `provides` stripped. Without a value for `KILO_API_KEY` the kilo launch refused before
the jail started, and a value in the launching shell alone was refused too, as relayed to no
agent; the placeholder reached no model.

The native launch that ran after the kilo launch, in the same workspace, printed the boot's drop
notice for that entry, and named the wrong remedy for it:

```text
claude/config: dropping from mcpServers (not in config): probe-search — add under `mcp_servers` to keep it, reaching every agent
```

`probe-search` is under `mcp_servers`. It was dropped by the derive boundary, and following the
notice changed nothing. The first native launch in the workspace printed no such line, so the
notice reads the entry the previous render left in `~/.claude.json`.

**Fixed 2026-10-01: a withheld server gets a line of its own.** The render step that runs a
surface's derive records what the boundary withheld from the ctx it handed that derive
(`luahook.WithheldMCPServers`, the filter's own rule, read by `Env.recordMCPWithheld`), and the
drop notice (`noteDroppedManagedEntries`, `internal/entrypoint/prism.go`) splits the entries
leaving the table into the ones withheld and the rest. Only the rest keep the declare-it remedy.
**MEASURED** with the same two launches and configs, in a nested podman jail with the binary
`just build-go` made at `1493ac51`, the native launch after the kilo one now prints, and its
`jq` output is `probe-plain` alone, as before:

```text
claude/config: dropping from mcpServers (in config, withheld by capability): probe-search (provides web_search) — claude's own login does that job itself, so yolo does not deliver it to this agent; it stays declared under `mcp_servers`, and to deliver it anyway, remove its `provides`
```

A selected provider is named as the source instead (`provider "zai" does that job itself`). The
match is by name, in whichever table lost the entry, because core cannot say which table a derive
builds from its MCP servers, so a derive that renamed its servers would leave a withheld one under
the declare-it remedy. No shipped derive renames them.

**Fixed 2026-10-06: a server the `requires_env` gate removed gets a line of its own too.** The
loader drops such a server before any derive's table is built, so the boundary records nothing for
it, and a copy a previous render left in the file used to be called "not in config", beside the
gate's own `skipped — required env not set` line. `loadMCPTables` now records what the gate
removed from each table it builds (`Env.recordMCPGated`): the jail-wide one, and each agent's own
when the credential gate wrote that agent an env file. The drop notice reads the record of the
table the surface's agent renders (`Env.mcpGatedFor`) and names each such server with the
variables it lacks, by name in whichever table lost the entry, as for a withheld server. With
`ACME_TOKEN` set on one launch and unset on the next, the second prints:

```text
claude/config: dropping from mcpServers (in config, required env not set): acme (needs ACME_TOKEN) — ACME_TOKEN is unset for claude, so the `requires_env` gate left it out; it stays declared under `mcp_servers`, and to deliver it, set ACME_TOKEN in a dotenv file and add that file with `yolo config add env.files <file> --user` on the host, then launch again
```

The remedy names `yolo config add env.files <file> --user`, where the
[providers guide](../../userguide/guides/providers-and-models.md) puts every key: a workspace
config may list env files too, but it sits in a repository, and a variable a `requires_env`
gate asks for is usually a credential.

That remedy changes nothing when the variable already reaches another agent through that
agent's own env file, which is where the credential gate puts an env-file value a provider
claims ([the credential gate](providers.md#the-credential-gate)): the value is already in an env file,
and only a provider selection delivers it. So when another agent's own table kept the
server, the case in which the boot also prints `notice: MCP server 'acme' configured only for
codex`, the line names that agent and `yolo active-provider` instead (`Env.mcpGatedReach`):

```text
claude/config: dropping from mcpServers (in config, required env not set): acme (needs ACME_TOKEN) — ACME_TOKEN reaches only codex, through the provider it selected, so the `requires_env` gate left it out for claude; it stays declared under `mcp_servers`, and to deliver it, choose for claude a provider that delivers ACME_TOKEN, as that one does, with `yolo active-provider claude <provider>` on the host, then launch again
```

`yolo host apply` had the same defect: its loss list read the derived layer, which never held
the gated server, so the copy in the user's file was listed `(dropped — not in your config)`
under the declare-it remedy. Since 2026-10-06 the line reads
`mcpServers.acme (dropped — in your config, required env not set: ACME_TOKEN)` (by name, as in
the jail), the server leaves the declare-it group for one keyed on `env_sources`, and a first
apply's confirmation gives it that remedy rather than the declare-it one
([the remedy contract](report-tiers.md#the-remedy-contract)).

Both boot lines are
pinned through the boot loop, by `capabilitydropnotice_test.go` and
`requiresenvdropnotice_test.go` (`internal/entrypoint`), the host's by
`hostapplygatedloss_test.go` (`internal/cli`), and the withheld rule's partition by
`TestWithheldMCPServersIsWhatTheDeriveWasNotHanded` (`internal/agentcfg/luahook`).

### The projection, and how tools differ

Each pack declares its own config surface and a `derive.lua` that reads the canonical table
and returns its tool's shape. **The per-tool table is pack data**: the file paths, the key
names and the schema live in each pack's `pack.toml` and `derive.lua`, which are the
authority. What is worth knowing is *how the shapes differ*, because that is what a new
projection has to get right:

- Most tools take a `{command, args, env}` object map for local stdio servers, under some
  spelling of `mcpServers`; remote servers use a URL and tool-specific transport fields.
- One takes TOML tables instead of JSON objects (`packs/codex/derive.lua`), and projects
  `env_vars` to codex's `env_vars` array so named environment variables cross codex's scrubbed
  MCP environment ([BWS-D1](#BWS-D1)). Other derives strip `env_vars`.
- One flattens `command` plus `args` into a single argv **array** and renames `env`.
- One tool's MCP goes in a *different file* from its permissions, so its projection writes two
  surfaces.
- Pi projects the canonical table into `~/.pi/agent/mcp.json` (`mcpServers`), the file pi's own
  MCP client reads. It is also a file pi writes itself, so the projection merges into it rather
  than replacing it. See [Pi's MCP files](#pis-mcp-files) for the second file it writes and the
  one it retires.

### Pi's MCP files

Pi has had its own MCP client since 0.99.0. It reads `~/.pi/agent/mcp.json` always, and a
project's `.pi/mcp.json` only while pi trusts the project (pi 0.99.2,
`dist/extensions/mcp/config.js`, `loadMcpConfig`). The pi pack writes the first file, writes a
second while pi-subagents is selected, and cleans up the file it wrote before pi had a client.
Each rule below is a surface field in [`packs/pi/pack.toml`](../../packs/pi/pack.toml),
documented on `manifest.Surface` in [`manifest.go`](../../internal/agentcfg/manifest/manifest.go);
the rulings are [AM-R1 and AM-R2](agent-directory-map.md#why-its-this-way).

| File | Read by | What yolo does |
| :--- | :--- | :--- |
| `~/.pi/agent/mcp.json` | pi's own MCP client, in every project; pi-subagents through 0.72, and 0.74.0 without pi-mcp-adapter, for an agent's `mcp:` tools | writes your servers at every boot, beside any server or setting already there (`stateful`, `pi/mcp`) |
| `~/.config/mcp/mcp.json` | pi-subagents; also pi-mcp-adapter, as its shared global file | writes the same servers while pi-subagents is in pi's `packages`, and nothing otherwise (`pi/subagents-mcp`) |
| `~/.pi/agent/mcp-adapter.json` | pi-mcp-adapter; pi-subagents 0.73.0 and later while the adapter runs its tools | never writes it; deletes it only while it holds exactly yolo's render, which is the copy yolo 0.11 wrote there |

**pi's own file.**

- **It is merged into, never replaced.** pi writes this file too: `pi mcp add` and
  `pi mcp remove`, and `/mcp`'s enable, disable and exposure changes. So the surface is
  `stateful` and its table is not declared in full
  ([CO13](config-ownership.md#co13)).
  The first boot adopts the servers and top-level settings it finds there as yours; a server or
  setting you change later is captured and survives the next boot; a server yolo stops
  configuring leaves. For a field yolo writes in one of its own servers, the config wins.
  ⚠ A server of yolo's that you disable with `/mcp` and then drop from the config leaves
  `{"enabled": false}` behind, which pi reports as a server with no `command` and skips
  (MEASURED 2026-10-01 with a scratch test through the boot loop, `ConfigurePackSurfaces`; the
  report is pi's `validateMcpServerConfig`, read in pi 0.99.2's `dist/core/mcp-servers.js`).
- **pi never gates this file on trust.** Only a project's `.pi/mcp.json` waits for trust, so the
  servers yolo writes start in every project. yolo never writes a project's `.pi/mcp.json`;
  whether pi loads a repository's own is the pi pack's project-trust posture:
  `defaultProjectTrust: "always"` in a jail, the container being the boundary
  ([`workspace-mcp-sources.md` §1](../design/workspace-mcp-sources.md)), and `"ask"` at the host,
  where a pi with no terminal to ask on treats the project as untrusted (pi 0.99.2,
  `dist/core/project-trust.js`).
- **Variables are pi's to expand, in fewer places than pi-mcp-adapter expands them.** yolo writes
  the table verbatim ([no `${VAR}` interpolation](#the-rules-the-one-loader-enforces)). pi
  expands `${VAR}` and `$VAR` in `env` and `headers` values only, and a variable that is not set
  stops that one server with a named error; in `command`, `args` and `cwd` it expands only a
  leading `~/` (`dist/extensions/mcp/runtime.js`). pi-mcp-adapter also expanded `${VAR}` in
  `args`, to an empty string when unset, so a server that relied on that behaves differently.
- **At the host**, `yolo host apply` writes your `mcp_servers` here per server, beside the
  servers you added with `pi mcp add`, which stay
  ([the host write is per key](host-agent-environment.md#the-host-write-is-per-key)). With
  `host_management: "assert"` retired ([OQ-CO14](config-ownership.md#oq-co14)), `pi/mcp` composes
  through `stateful` under `host_management = "own"` (a home `assert` previously wrote into may
  still hold an emptied `{}` entry from the old rmw arm, which pi reports and skips as above).
  `yolo host apply --revert` runs under `host_management = "none"` (refused under `own` and
  retired `assert`) and withdraws only the computed leaves yolo recorded writing (`CO-D12`,
  `internal/entrypoint/hostrevert.go`), keeping your own servers in place. Host apply deletes
  nothing, so a `mcp-adapter.json` at the host is left as it is. Under [MC-D1](#MC-D1) (designer
  decision, 2026-12-02, reversible by the owner; built), there is no hard version floor on `pi`
  and no host-side deletion; instead, `yolo check` at the host warns on any leftover
  `retireIfMatchesRender` file (`~/.pi/agent/mcp-adapter.json`, checked via `os.Lstat` without
  following symlinks in `sectionHostRetiredFiles`) with the exact `rm` command, and on a host
  `pi` older than `0.99.0` (declared via pack-wide `advisory_min_versions` on
  `packs/pi/pack.toml`, checked in `sectionHostFloor`) with the one command that updates it.

**pi-mcp-adapter duplicates pi's own client.** The two load side by side: pi leaves its own
client out only for an extension that registers `/mcp` while extensions load
(`omitReplacedExtensions`, pi 0.99.2 `dist/core/resource-loader.js`), and the adapter registers
`/mcp-adapter` then, taking `/mcp` only at session start and only when it does not find pi's
(pi-mcp-adapter 3.3.0 and 4.0.0, `index.ts`). Neither reads the other's file, so with the
adapter still in pi's `packages` a server yolo writes starts twice whenever the adapter finds it
too: in `~/.config/mcp/mcp.json` while pi-subagents is selected, or in an `mcp-adapter.json` the
boot kept. yolo does not install the adapter; take `npm:pi-mcp-adapter` out of whichever pack or
settings file lists it. Turning pi's own client off in `pi config` to keep the adapter instead
leaves pi with yolo's servers only while pi-subagents is selected: of the files yolo writes for
pi, the adapter reads only `~/.config/mcp/mcp.json` by default (INFERRED from the two readers
above, not run).

**pi-subagents' file.** Where pi-subagents finds the servers for an agent's `mcp:` tools
depends on its version (`getConfigPaths` in its `src/runs/shared/mcp-direct-tool-allowlist`):

- **Through 0.72** it reads `~/.config/mcp/mcp.json`, then `~/.pi/agent/mcp.json`, then the
  project's `.mcp.json` and `.pi/mcp.json`, merged by name, and runs the tools only through
  pi-mcp-adapter (read in 0.35.1 and in a 0.71.0 fork).
- **0.73.0** reads `mcp-adapter.json` where it read `mcp.json`, still through the adapter.
- **0.74.0**, with no adapter loaded, takes the tools from pi's own client, whose servers come
  from `mcp.json`; with the adapter loaded it behaves as 0.73.0 (its CHANGELOG).

So `~/.config/mcp/mcp.json` is the one file every version reads while the adapter runs the tools,
and it is still written. The rules for it:

- **Selected** means an entry of pi/settings' `packages` whose name is `pi-subagents`: `npm:`
  with or without a version, a git or URL source ending in `/pi-subagents` (a fork counts), or a
  package-filter object whose `source` is one of those. The list is read from the settings file
  as the same boot rendered it, so a pack's `config-list`, the host's settings and an in-jail
  `pi install` all count (`whenListed`).
- **A file already there is merged into.** The surface is `stateful`, so its first render adopts
  the servers and settings it finds as the user's, and a server added to it later, such as by
  pi-mcp-adapter's "Add globally", survives the next boot. A server yolo stops configuring still
  leaves, because the capture record knows it was yolo's.
- **Deselecting** writes nothing, and removes the file only while it is still exactly yolo's last
  render with no edit captured in it.
- **At the host**, `yolo host apply` skips it with a stated reason, under every
  `host_management` value (`notAtHost`). Host apply writes your `mcp_servers` into pi's own
  `mcp.json` there ([`host-agent-environment.md`'s computed layer at the host](host-agent-environment.md#what-each-surface-gets-at-the-host)),
  and this cross-tool file stays yours.

**The retired copies.** 0.11.0 moved the render from `mcp.json` to `mcp-adapter.json`, and it has
now moved back. A `mcp-adapter.json` holding exactly yolo's render is yolo's own leftover and is
deleted (`retireIfMatchesRender`). yolo's render is either what `mcp.json` holds after the boot's
write or the same servers without anything of yours in it, which is what 0.11 wrote there, so a
server you added to `mcp.json` or a server you turned off with `/mcp` does not keep the copy. The
comparison is on the decoded JSON, so key order and indentation do not decide it. A file with one
more key, one different value or a server yolo no longer configures is kept, and pi-mcp-adapter
keeps loading a kept copy until you remove it. The `mcp.json` yolo 0.10.0 wrote is the surface's own file again:
one that holds exactly yolo's render is adopted with nothing of yours in it, so its servers leave
when the config drops them, while one written from MCP settings that have changed since is
adopted as yours, and pi now starts its servers.

**Convergence — how a dropped server disappears** — is the composition engine's job, not a
per-tool one:

- For a composed surface, a fold renders the file from the layers it *has*, so a layer that
  stopped claiming a key simply does not contribute it and the key is not in the output. There
  is nothing to launder.
- For a read-modify-write surface — one holding live agent state, where "regenerate from
  layers" describes the wrong operation — the provenance record carries a `retired:<layer>`
  label for a key no live layer claims any more. Without it, a key yolo wrote would read back
  as the *user's* the moment its pack was dropped, and that is self-reinforcing: once a key
  reads as the user's, every mechanism asking "did yolo write this?" answers no, forever.

> [!WARNING]
> **The `yolo-managed-mcp-servers.json` sidecars are retired, not load-bearing.** They were how
> a pre-prism bespoke writer remembered which server names it owned. Two packs still name one —
> in `retireOnFirstRender`, so the first render through the composition engine **deletes** it.
> A missing file is not an error there; the common case is that there was nothing to clean. Do
> not write a new sidecar to solve a convergence problem: provenance and the fold already
> answer it.

## LSP: Claude's route is a generated plugin

`lsp_servers` is one table, and agents consume it through different mechanisms:

- **Copilot's** native config is the same shape as yolo's table, so its pack's derive projects
  every entry near-verbatim, the in-jail way every MCP projection works.
- **Claude** has no settings-level key for a language server. A server reaches it only through
  a **plugin** — a directory whose manifest declares `lspServers`, each entry a command plus an
  extension-to-language map. So yolo authors one: the **LSP plugin**, a directory named
  `yolo-lsp` whose manifest is rendered from the user's whole `lsp_servers` table. Any language
  the user configures reaches Claude; there is no per-language list and no marketplace.
- **opencode and Pi** can take a server (a native `lsp` key; the `pi-lens` extension's config)
  but no pack writes one yet — see [Unbuilt](#unbuilt). **Codex and agy** have no
  user-configurable LSP surface at all.

**No server is a default, and yolo installs none.** An absent `lsp_servers` renders no plugin
and projects nothing for Copilot; a present one renders config and still installs nothing
([below](#binaries-are-the-users)).

### How the plugin is rendered

The launcher renders it **on the host, on every launch**, while it stages each pack's skills
tree — `writeLSPPlugin`, called from `PrepareSkills`, on both the container backends and
macos-user. It is not a derive and does not run in the jail. The claude pack delivers its
skills staging at `~/.claude/skills`, which Claude reads plugins from, so delivery needs
nothing beyond the mount that already carries skills; on macos-user the home overlay copies
the same staging into the account's home. `yolo host apply` writes the same file into the real
home ([below](#at-the-host-yolo-host-apply-writes-it)): both notches take their bytes from
`RenderLSPPlugin`.

- **Translation.** Each server's `command` passes through and `args` passes through;
  `fileExtensions` is renamed `extensionToLanguage`. Either list is omitted when empty rather
  than written empty, so a hand-read manifest shows only what was declared. **An entry with no
  `command` is skipped**, never rendered: a server yolo cannot spawn would only make Claude
  report a failure yolo could have declined to cause. (Copilot's derive keeps such an entry,
  minus the command.) The manifest also carries a `name` and a `description`.
- **Ownership marker.** The manifest carries yolo's `x-yolo-managed-by` field, which is how the
  host-side adoption walk (`hostskills.IsYoloPluginDir`) knows the directory is yolo's output
  and never offers to migrate it into the user's local pack. The value is spelled in both
  `jailcontent` and `hostskills`, the second keeping its constant unexported, and a drift test
  pins the two together. The marker alone does not identify the plugin: a namespaced pack's
  skills subtree carries it too, under the pack's name. `IsLSPPlugin` also asks for the name
  `yolo-lsp` and an `lspServers` object, which only this renderer writes.
- **Written last.** It goes in after the built-in skills and every pack's skills, so a pack
  that ships a directory of the same name cannot replace it with something Claude would load
  as an LSP declaration.
- **Written into every skills destination**, not only Claude's. Core knows no agents, and
  teaching the staging loop which destination is Claude's would be the agent registry again; a
  destination whose tool does not read plugins simply holds a directory it ignores (INFERRED
  from the other agents' loaders, not measured for each).
- **Removed when empty.** With nothing configured, a stale `yolo-lsp` directory is deleted, so
  dropping the last server stops it reaching Claude. The staging is cleared per launch anyway;
  this covers a caller that stages without clearing.
- **Per-launch state, scoped.** The run pipeline injects the table (`SetLSPServers`) because
  `jailcontent` reads no config itself. That makes it process-wide state, and auto-capture
  runs the same pipeline in-process, so `packRecordScope` snapshots and restores it; its
  source-scan tripwire fails a new record that joins without a declared lifetime.

**Nothing enables the plugin, and nothing needs to.** A plugin auto-loaded from the skills
tree is enabled by default there — the vendor's settings test for that load path is opt-out
rather than opt-in — so the claude derive writes **no `enabledPlugins` at all**. Its one LSP
assertion is `env.ENABLE_LSP_TOOL`, set when any server is configured and absent otherwise.

> [!WARNING]
> **The `.claude-plugin/` segment is mandatory on this load path.** Claude resolves the
> manifest only at `<dir>/.claude-plugin/plugin.json` for a plugin loaded off the skills tree;
> the root-level `plugin.json` fallback that marketplace installs get does not apply. A
> manifest at the directory root is silently not found.

> [!WARNING]
> **Do not inline an `lspServers` table into Claude's `settings.json`.** No such key exists:
> Claude's only producer of LSP configuration takes a plugin, and the one settings-side
> mention of `lspServers` in its bundle is a hook-scanner exclusion list, not a schema entry.
> The plugin is the only route, which is why it exists.

> [!WARNING]
> **Do not bring back per-language `enabledPlugins` toggles, and never tombstone one.** A
> tombstone is a delete aimed at the lower layers, and the lowest layer under the derive is
> the user's own host `settings.json` — so "remove yolo's stale enable" removes the user's
> deliberate enable of the same plugin id. A marketplace id in a host layer is the user's,
> and composition must leave it alone.

**The injection call site is pinned.** The renderer's own tests call `SetLSPServers`
themselves, so they cannot see the run pipeline's one injection line. Two tests in
`internal/cli/run/lspplugininjection_test.go` run the launch's own content path instead —
`stagePacks`, then `refreshJailBriefings`, which calls `PrepareSkills` — and read the manifest
back off disk: `TestLaunchStagesTheLSPPluginFromTheConfig` (a configured server lands in the
staged skills tree) and `TestLaunchWithoutLSPServersStagesNoPlugin` (a second launch whose
config drops the table stages no plugin, the process-wide record deliberately not reset in
between). MEASURED 2026-09-25 in a scratch copy of the tree: deleting the injection line fails
both, and an injection that skips an empty table fails the second.

### At the host, `yolo host apply` writes it

`yolo host apply` (and `yolo apply --setup host-self`, the same verb) writes the plugin after it composes
the skills destinations, from the `lsp_servers` table it composed for the derives, so an entry
naming a jail-only path is left out of the plugin as it is of Copilot's file
([at the host notch](#at-the-host-notch)). It follows the launch's rules where a real home allows
them and says where it cannot:

- **Every skills destination the selected packs compose**, created if it does not exist yet,
  for the launch's reason: core knows no agents.
- **The same bytes.** An in-sync plugin is reported `unchanged` and not rewritten, so a dry run
  after an `--assert` finds nothing to do.
- **Nothing else at that name is overwritten.** A `yolo-lsp` the user made, or a skill of that
  name a pack composes there, is refused by name with the rename that lets the servers through,
  and an `--assert` that met one exits 1 (a dry run reports it and exits 0,
  [LSP-I1](#lsp-i1)). A launch stages into an empty directory and writes the plugin last, so it
  never meets either.
- **The dry run says what the `--assert` does.** Whether a pack composes a `yolo-lsp` is read
  from the packs this apply composes, not from the skills record, and what the skills render
  retires counts as gone ([LSP-I3](#lsp-i3)). A dry run records and archives nothing, so read
  from the record it would promise a plugin the `--assert` then refuses, or repeat a refusal the
  user has already acted on.
- **A reserved name is skipped.** A pack contributing to the destination may fence `yolo-lsp`
  as another tool's tree, and a fence is never composed over. The skip is a `--verbose` line
  ([LSP-I6](#lsp-i6)).
- **Archived, not deleted, and unconfirmed** when the table renders nothing, when no selected
  pack composes the destination any more, and when `packs` is empty: every byte moved is one
  yolo wrote. It goes under the skills archive, in a `lsp_servers` directory of the apply's
  generation ([LSP-I4](#lsp-i4)). A destination counts as no longer composed only when every
  configured pack resolved ([LSP-I5](#lsp-i5)), and only when it is not the same directory as
  one still composed: with `~/.codex/skills` a link to `~/.claude/skills`, a home selecting
  claude alone keeps the plugin, since an unselected pack's destination is judged by the
  directory it is rather than by its path.
- **A failure names its next step.** A plugin that cannot be inspected, created, written or
  archived is refused with the directory to check and the `yolo host apply --assert` to rerun.
- **Owned by its manifest, never a record.** The skills record maps a path to the pack that
  composed it, and the dropped-pack retire reads every owner there as a pack. So the plugin is
  recorded nowhere, and that retire's scan of marked directories skips it by its manifest
  (`IsLSPPlugin`, [LSP-I2](#lsp-i2)); a pack literally named `yolo-lsp` is still found there,
  its subtree having no `lspServers`.

Two host verbs do not touch it: `yolo host apply --revert` withdraws no skills of any kind, and
`yolo config render --setup host-self` renders config surfaces, which the plugin is not.

<a id="binaries-are-the-users"></a>**Binaries are the user's.** The plugin and Copilot's projection name a
`command`, and yolo installs nothing behind it, on any backend: the `command` must already
resolve on `PATH`, and the user brings the server through `mise_tools`, a pack `program`, or an
absolute path.
There used to be an exception — a three-entry recipe table in `internal/config` mapped
`python`, `typescript` and `go` to `pyright`, `typescript-language-server`/`typescript` and
`gopls`, which the bootstrap installed, the agent launchers kept current and a
`~/.yolo-installed-lsps` sentinel uninstalled when dropped. It picked a server for a language,
the opinion [`OQ-LSP1`](#oq-lsp1) removed from Claude's side, and it is deleted with all of that
plumbing, so the recipe names are no longer special: `lsp_servers.python` is a server like any
other.

What the recipe installed before the deletion is **left in place**, not uninstalled. Nothing
declares it any more, so on every jail backend the boot catalog names it as an orphan, and
`yolo programs remove --apply` (or `programs.autoprune`) collects it. That act reads the
disk rather than a record, which is why no one-shot uninstall was written: the sentinel was a
record, and `internal/entrypoint/orphanremove.go`'s header describes it losing exactly these
entries. A workspace whose `lsp_servers` names one of those servers keeps working on the
leftover until it is collected; after that, the server has to come from `PATH` like every
other.

> [!NOTE]
> **`macos-user` collects it too, since 2026-10-04.** The macos-user bootstrap runs the boot
> catalog and keeps the same `<workspace>/.yolo/logs/boot.log` the container boot keeps, so the
> catalog's names land there. The launch relays the user's `programs.autoprune`. The sandbox
> session names the staged pack tree and the workspace, so `yolo programs ls` and
> `yolo programs remove` run inside the sandbox
> ([notch-convergence.md](../plans/notch-convergence.md), the row amending NC-D26). A macos-user
> workspace that had `lsp_servers.python`, `typescript` or `go` set while the recipe existed (it
> installed there from 2026-09-13) still holds those packages until that act runs. The npm
> packages are under `<workspace>/.yolo/home/npm-global/lib/node_modules`, and `gopls` is at
> `<workspace>/.yolo/home/go/bin/gopls`. The sandbox's `~/.npm-global` and `~/go` are links to
> those directories. The bootstrap runs outside the sandbox, so the boot catalog reads, and
> autoprune removes, only beneath those directories themselves; a symbolic link below one is
> named on the terminal, and that boot removes nothing
> ([program-delivery.md OQ-PD28](program-delivery/rulings.md#decision-ledger)). Unmeasured on a
> Mac until `TestMacosUserProgramsLsSeesTheStagedPacks` and `TestMacosUserAutopruneRemovesAnOrphan`
> run.

## The chrome-devtools pack

`packs = ["chrome-devtools"]` gives every selected agent a Chrome DevTools MCP server, in a
container jail, on macos-user and at `yolo host`. The pack carries four contributions, each in
its footprint:

| Contribution | What it does |
| :--- | :--- |
| `program` `chrome-devtools-mcp` (npm, Node floor 22.12) | the server. In a jail and on macos-user every agent's launcher installs it before the agent starts and keeps it current on the agent's own trigger; the program's launcher, which the server runs through, installs it only if nothing has and never updates it by itself, since it runs while the client waits ([MP-D9](#MP-D9)). At the host every `yolo host -- <command>` installs it into yolo's floor if it is missing, and a failed install stops the launch unless `YOLO_ALLOW_MISSING_PROGRAMS=1` ([HNR-D6](host-agent-environment.md#HNR-D6)); `yolo host apply --assert` installs it too |
| `files` `.local/share/yolo-chrome-devtools/chrome-devtools-mcp-wrapper` (from the pack's `home/` tree) | the script the entry runs, off PATH ([MP-D1](#MP-D1)) |
| `mcp` `chrome-devtools` | `/bin/sh` and the wrapper's path under the notch's home. `/bin/sh`, which needs no exec bit (chosen when a pack selected by its bare name carried none) |
| `autonomy` | the jail-only chrome flags on the AUTONOMOUS posture's launch flags for the program: `--headless`, `--isolated` and three `--chrome-arg=` flags (`--no-sandbox`, `--disable-setuid-sandbox`, `--disable-gpu`). A jail's launcher adds them to every start; the GUARDED posture, the host's, adds none, so Chrome keeps its own sandbox and opens a window there ([MP-D2](#MP-D2)) |

**The wrapper looks for both halves at run time**, because the client hands it a scrubbed
environment and the notch is not something it may guess from one:

- **the server**: the PATH it was given, then `~/.yolo/bin/launch` (a jail's and macos-user's
  launcher), then the npm prefix, then yolo's host floor at
  `~/.local/share/yolo-jail/host-floor/bin`;
- **the browser** ([MP-D5](#MP-D5)): `chromium`,
  `chromium-browser`, `google-chrome` or `google-chrome-stable` on PATH, then the standard
  install paths — the image's `/usr/bin/chromium`, `/opt/google/chrome/chrome`, the
  store-delivered farm, `/Applications/Google Chrome.app` and `Chromium.app`, and the same two
  under `~/Applications`. The first found is passed as `--executablePath`; with none, nothing is
  passed and chrome-devtools-mcp looks for Chrome itself. A browser the caller's own arguments
  name (`--browserUrl`, `--wsEndpoint`, `--executablePath`, `--channel`, or `--autoConnect` to
  attach to the Chrome you already run) is never overridden.

It says which on stderr each time it starts the server, and **`sh
~/.local/share/yolo-chrome-devtools/chrome-devtools-mcp-wrapper --check`** prints both finds
and starts nothing — the browser-presence report, since a need (a `program` with no `via`) can name one
binary on PATH and not an app bundle or a set of alternatives. With no server it exits 127 and
names the step for each notch.

**At boot**, in a container jail, the pack's `boot_check` hook runs the same wrapper
with `--boot-check`: the browser search alone, silent when it finds one and one warning line,
naming what to install, when it does not
([`OQ-MP9`](#OQ-MP9)). It never stops a launch, since a browser
installed later is used at the server's next start. yolo runs the check because the pack
declares it, and knows nothing about browsers. On macos-user the boot runs no pack script, its
bootstrap being outside the agent's sandbox, so the report there is the server start's line.

**What each notch needs**: a container jail has the image's chromium, or the store-delivered one
on a `YOLO_STORE_PACKAGES=1` launch. macos-user and the host need a Chrome or Chromium the machine
already has; no pack channel can install a browser. To turn the server off without dropping the
pack, write `mcp_servers.chrome-devtools = "off"` (or `null` in legacy JSONC).

**Why the browser is image content, not the pack's.** A pack has no channel that installs a nix
package (a `program`'s `via` is `npm`, `installer`, `source` or `pack`, never a nix package), and none can put chromium, fontconfig
and a font tree where a container's read-only root needs them. The image's `/lib` farm is not part
of that need: the baked nix chromium is self-contained through its RPATH, and the farm serves a
non-nix chromium; one `withChromium` flag in `flake.nix` gates both, which is why they look
coupled.

**A missing piece costs the server, never the launch.** A server program whose install failed,
or a jail with no browser, leaves the agent running with that server absent; two selected packs
shipping a server of one name is the generic sole-owner refusal, with no pass of its own.

### The retired `mcp_presets` key

`mcp_presets` was core's own closed list of MCP servers, two names long. It is retired whole
([OQ-MP6](#OQ-MP6)):

- **`chrome-devtools`** is the pack above, selected with `yolo pack add chrome-devtools` in the
  user config ([OQ-MP2](#OQ-MP2)).
- **`sequential-thinking`** was deleted with no replacement ([OQ-MP1](#OQ-MP1)). A user who wants
  it writes their own `mcp_servers` entry; the refusal prints the `yolo config set` line.

**Any value is refused**, `[]` and `null` included: the key being present is the whole condition,
and a key the config still carries while it means nothing would silently deny a browser the user
asked for. On the host it is an error; inside a jail it is a warning saying the key is ignored
there, because the in-jail config is the host-written snapshot an older host may have written it
into (`config.validateMCPPresetsRetired`, the pattern of the other retired keys). `yolo host
apply`, which runs no full config validation, names the key in its report
(`composeHostInputs`). The message (`config.MCPPresetsRetiredMessage`) gives both next steps:
`yolo pack add chrome-devtools` on the host, which adds one `packs` entry beside the user's agents
rather than a whole list to paste over them ([MP-D10](#MP-D10)), and the
`yolo config set mcp_servers.sequential-thinking.command …` line. Removing the key from a workspace config is an ordinary
config change: one `config drift` entry and the launch's diff prompt.

## AgentCore web search on Bedrock profiles

`bedrock-runtime` — the one Bedrock endpoint family yolo ships — serves no built-in web search for
any agent or model. So `packs/bedrock/pack.toml` ships an MCP preset, `agentcore-web-search`, on
by default for every render target whose selected provider declares `platform = "aws-bedrock"`
(`bedrock`, `bedrock-bridge`, `bedrock-key`, `bedrock-key-bridge`, or any user provider with
`platform = "aws-bedrock"`), backed by an Amazon Bedrock AgentCore gateway the organization
creates once ([DIR-BR4](#DIR-BR4), [OQ-BR22](#OQ-BR22)).

```toml
[[mcp]]
name = "agentcore-web-search"
platform = "aws-bedrock"
config.command = "yolo"
config.args = ["internal", "mcp-agentcore-web-search"]
config.requires_env = ["AGENTCORE_WEB_SEARCH_GATEWAY"]
config.env_vars = [
  "AGENTCORE_WEB_SEARCH_GATEWAY",
  "AWS_ACCESS_KEY_ID",
  "AWS_SECRET_ACCESS_KEY",
  "AWS_SESSION_TOKEN",
  "AWS_CONTAINER_CREDENTIALS_FULL_URI",
  "AWS_CONTAINER_AUTHORIZATION_TOKEN",
]
config.provides = "web_search"
```

### How the preset and signing proxy work

- **Gateway URL (`AGENTCORE_WEB_SEARCH_GATEWAY`, [BWS-D1](#BWS-D1)).** Configured once via a
  company pack's `[[env]]`, `~/.config/yolo-jail/local/pack.toml`, or user `[env]` /
  `env_sources`, in the form
  `https://<gateway-id>.gateway.bedrock-agentcore.<region>.amazonaws.com/mcp`. When unset or
  empty, `requires_env` drops the preset with a notice. When delivered, the launch discloses the
  gateway host once (`internal/entrypoint/platformmcpnotice.go`).
- **Signing proxy (`yolo internal mcp-agentcore-web-search`, [OQ-BR21](#OQ-BR21)).** Agents' MCP
  clients cannot sign AWS SigV4, so the entry spawns a hidden `yolo` stdio subcommand
  (`internal/agentcoremcp/proxy.go`). Each agent spawns its own proxy process; the proxy speaks
  newline-delimited JSON-RPC 2.0 on stdin/stdout and forwards each message over MCP streamable
  HTTP to the gateway, signing with `internal/sigv4` (`sigv4.AgentCoreService` =
  `"bedrock-agentcore"`, Region extracted from the gateway host via
  `sigv4.AgentCoreGatewayRegion`). The Bedrock provider's `region` is not used because the
  gateway's Region (`us-east-1`, `eu-west-1`, or `ap-northeast-1`) may differ.
- **Credentials and failure paths.** Credentials resolve through `sigv4.Chain` (static
  `AWS_ACCESS_KEY_ID`/`AWS_SECRET_ACCESS_KEY` first, then `aws-auth`'s
  `AWS_CONTAINER_CREDENTIALS_FULL_URI` with optional `AWS_CONTAINER_AUTHORIZATION_TOKEN`, cached
  until 5 minutes before expiry and fetched lazily with one in-flight fetch per proxy). A Bedrock
  API key (`AWS_BEARER_TOKEN_BEDROCK`) cannot sign and is **never** sent; under a bearer-only
  launch (such as `bedrock-key` with only `AWS_BEARER_TOKEN_BEDROCK`), `tools/list` and
  `tools/call` return `agentcoremcp.ErrNoSigningCredential`. Each upstream call is bounded at
  `CallTimeout` (30 s); an expired signature refreshes and retries once; a `401` carrying
  `WWW-Authenticate` reports that the gateway is not IAM-authorized (JWT-authorized gateways are
  out of scope); `AccessDenied` passes through naming `bedrock-agentcore:InvokeGateway`.
- **`yolo check` validation (`internal/cli/check/agentcorewebsearch.go`).** Whenever a composed
  provider declares `platform = "aws-bedrock"` and `agentcore-web-search` is not disabled,
  `yolo check` notes when `AGENTCORE_WEB_SEARCH_GATEWAY` is unset, fails when it does not match
  the AgentCore gateway URL pattern, and reports `ok` with the host and extracted Region when
  valid.
- **Precedence and opt-out ([BWS-D3](#BWS-D3)).** `packs/bedrock`'s providers declare no
  `web_search` capability, so capability filtering keeps the preset on Bedrock renders while
  native-search sources (claude's subscription, `openai-codex`, `zai`) suppress it. When
  `agentcore-web-search` is delivered on a Bedrock render target, any non-platform-gated MCP
  server declaring `provides = "web_search"` (such as a user's Tavily entry) is dropped for that
  render target with a notice, keeping MCP searches inside AWS. Opting out with
  `yolo config set mcp_servers.agentcore-web-search off --user` (legacy JSONC: `null`) restores
  the user's search server on Bedrock.
- **No AWS provisioning ([BWS-D2](#BWS-D2)).** yolo creates no AgentCore gateway, target, or IAM
  role. `packs/bedrock/README.md` documents the three AWS calls that create the gateway, and
  `packs/aws-auth/README.md` documents `bedrock-agentcore:InvokeGateway` alongside
  `bedrock:InvokeModel` and `bedrock:InvokeModelWithResponseStream` for narrowed roles and
  `session_policy`.

<a id="bedrock-search-traps"></a>
### Known per-agent search and env traps (read 2026-10-01)

Two traps read from shipped agent packages on 2026-10-01 shape the preset's boundaries:

1. **Non-MCP search tools are outside this MCP-table rule.** On `-p bedrock-bridge`, claude
   (2.1.286, running as `firstParty` via `ANTHROPIC_BASE_URL` without `CLAUDE_CODE_USE_BEDROCK`)
   and codex (0.158.0, treating the via provider as a generic provider with `web_search: true`)
   each still offer their own search tool, which `bedrock-runtime` cannot serve. Copilot (1.0.48)
   connects GitHub's hosted `web_search` MCP server when it holds a GitHub login; oh-omp (0.15.3)
   uses third-party search keys; opencode (1.18.34) uses Exa/Parallel only when opted in; pi
   (0.99.2) ships no search tool. [BWS-D3](#BWS-D3) acts on yolo's MCP table alone and does not
   suppress those per-agent non-MCP paths.
2. **`${VAR}` in `env` is not portable across agents.** Claude (2.1.286), copilot (1.0.48), and
   pi (0.99.2) resolve `${VAR}` in `env`, but codex (0.158.0) scrubs the child environment and
   leaves `env` values literal (forwarding only names listed in `env_vars`), and opencode
   (1.18.34) uses `{env:VAR}` syntax so `${VAR}` in `environment` overwrites the inherited value
   with literal text. That is why `agentcore-web-search` omits `config.env` and uses `env_vars`
   ([BWS-D1](#BWS-D1)).

<a id="measured-live-2026-10-01-runtime-refuses-claudes-search-tool"></a>
**Measured live, 2026-10-01: runtime refuses Claude's search tool.** Two requests carrying
`{"type": "web_search_20250305", "name": "web_search", "max_uses": 1}` to
`global.anthropic.claude-opus-5-5` in `us-east-1` (signed with `aws-auth`'s SSO credential, no
agent started) — one sent directly to `bedrock-runtime.us-east-1.amazonaws.com/anthropic/v1/messages`
and one through the wire bridge's adapter route — both returned HTTP 400:
`tool type 'web_search_20250305' is not supported for this model` (the bridge relayed the 400
unchanged, and on its translating route refuses `web_search_20250305` with its own named 400,
[WB-D5](wire-bridge.md#wb-d5)).

**Unmeasured (manual runbook).** Unit and boot-render tests pin the proxy, `platform` gate,
`env_vars` projection, `BWS-D3` precedence/opt-out, gateway-host disclosure, and `yolo check`
validation (`internal/agentcoremcp/proxy_test.go`, `internal/entrypoint/bedrockwebsearch_test.go`,
`internal/cli/check/agentcorewebsearch_test.go`). End-to-end searches against a live AgentCore
gateway across agents under static IAM keys and SSO, and observing the bearer-only error live,
remain a manual runbook because automated tests never make API calls.

## The node/npx wrapper

`GenerateMCPWrappers` writes two scripts at a container boot: `node` and `npx`, into a
`mcp-wrappers` subdirectory of the local bin dir. The fatter `chrome-devtools-mcp-wrapper` it
also wrote, which nothing spawned, went with `mcp_presets`; the browser's wrapper is the
`chrome-devtools` pack's ([above](#the-chrome-devtools-pack)).

The `node` and `npx` wrappers now do exactly two things: export the fontconfig variables, and
`exec` the **nix** binary directly.

- **Fontconfig** is chromium's font configuration, unrelated to the loader.
- **`exec`ing `/bin/node` rather than whatever `node` is on PATH** keeps a workspace's mise pin from
  choosing the server's Node, and gets a binary whose `RPATH` makes it self-contained.

> [!WARNING]
> **The wrappers no longer set `LD_LIBRARY_PATH`, and re-adding it is the whack-a-mole this
> repo deliberately ended.** The loader problem they used to guard — an FHS node losing
> `libstdc++` when an agent scrubbed the child environment before spawning an MCP server — is
> covered *structurally* now, by nix-ld as the FHS ELF interpreter. See
> [`mise-node-dynamic-linking.md`](mise-node-dynamic-linking.md). The baked
> `LD_LIBRARY_PATH` in the image environment stays, for a different class entirely
> (`dlopen`-by-soname from nix-built processes); the **per-call-site re-assertions** were the
> problem, and they are gone.

A wrapper is **self-contained on purpose** — it sets its environment from `$HOME`-relative
constants and `exec`s. It must never call out to `npm config get` or shell out for a path:
that is what makes it robust to being handed a sanitized environment.

### The gap: a custom server bypasses the wrapper

Custom `mcp_servers` entries are stored **verbatim**. Whatever `command` the user wrote is what
the tool gets, and there is **no rewrite step** routing a bare `node` or `npx` through the
wrapper. So a config like

```toml
[mcp_servers.example]
command = "npx"
args = ["-y", "some-mcp@latest"]
env = { SOME_API_KEY = "${SOME_API_KEY}" }
```

resolves `npx` through PATH, not to the wrapper: to the workspace's
[active mise node](program-delivery/evergreen-and-updates.md#active-mise-tools) if it pins one, and otherwise to
the image's.

**What that costs is now small, and worth stating precisely** so nobody re-fixes the old
problem. The crash class is gone: nix-ld resolves the FHS node's libraries env-free, so a
scrubbed-environment spawn no longer dies. What a bypassing server misses is the fontconfig
export (which matters only if it drives chromium) and, where the workspace pins a Node, the image's
one. The mitigation, if it is ever wanted, is to rewrite a bare `node`/`npx` command to the
wrapper path inside the one shared loader — one change in one place rather than a call-site
hunt.

## What this does not license

- **Not** a filter on a workspace's own MCP config. yolo composes the canonical table as a
  *source*; a repo's `.vscode/mcp.json` or `.mcp.json` reaching the agent is intended, and the
  `/dev/null` shadow that used to blank one of them was removed on 2026-09-22 — see
  [`../design/workspace-mcp-sources.md`](../design/workspace-mcp-sources.md) for the position, the
  measured per-agent file sets, and the one open precedence question.
- **Not** a per-tool branch in core. Core publishes the domain table; the pack projects it.
  The one exception is Claude's LSP plugin, which core renders in a Claude format — and even
  that names no agent, going to every skills destination.
- **Not** a per-language LSP map, a marketplace plugin id, or an `lspServers` key in Claude's
  settings. The plugin is generated from the user's whole table ([`OQ-LSP1`](#oq-lsp1)).
- **Not** an LSP install path — no recipe table, no install list, no sentinel, on any backend.
  yolo renders the config; the binary is the user's ([above](#binaries-are-the-users)).
- **Not** an opinion about which server serves a language. The user's `command` is the choice;
  yolo's job is to deliver it.
- **Not** `${VAR}` interpolation, in either notch, in any field.
- **Not** a new sidecar file for convergence. The fold and the provenance record answer it.
- **Not** an `LD_LIBRARY_PATH` export in a wrapper, or anywhere else per call site.
- **Not** a wrapper that shells out to discover a path. Self-contained or it is not robust to
  the case it exists for.
- **Not** an absolute chromium path written into the `chrome-devtools` argv. Where chromium is
  depends on how the launch got its packages, so the entry resolves it.
- **Not** signing for any host outside `*.gateway.bedrock-agentcore.<region>.amazonaws.com`,
  sending a bearer token unsigned to an AgentCore gateway, logging AWS credentials, or creating
  or modifying AWS resources ([OQ-BR21](#OQ-BR21), [BWS-D2](#BWS-D2)).

## Unbuilt

**LSP producers for opencode and Pi.** opencode's config file is already a pack surface with no
`lsp` producer in its derive; Pi's `pi-lens` extension reads `lsp.servers` from
`~/.pi-lens/config.json`, which no pack writes.

**Two readers do not see a pack's entry yet.** `yolo check`'s dry-run render composes its
`YOLO_MCP_SERVERS` from your config alone (`internal/cli/check/entrypoint.go`), so its preview of
an agent's MCP file lacks a pack's server; and the capability census behind
`required_capabilities` (`config.CapabilitySatisfiers`) counts a `provides` in your
`mcp_servers` and not in a pack's `[[mcp]]` entry (including `packs/bedrock`'s
`agentcore-web-search`).

The companion call, [OQ-MC1](#OQ-MC1), dissolved once `host_management: "assert"` retired
([OQ-CO14](config-ownership.md#oq-co14)) and `--revert` moved to leaf-grain withdrawal (`CO-D12`).
[OQ-MC2](#OQ-MC2) is settled and built as [MC-D1](#MC-D1).
Not ruled: whether `~/.config/mcp/mcp.json` is still written now that pi-subagents 0.74.0
runs `mcp:` tools from pi's own client, and whether yolo does anything for a pi-mcp-adapter user
beyond saying the two clients duplicate each other.

## Current values

Verified 2026-12-03 against `d6e0b8df6`. The prose
above explains what each of these is for; this table is the only place the values themselves
are stated.

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Config keys | `mcp_servers`, `lsp_servers`; `mcp_presets` is refused | `yolo config-ref`, `config.MCPPresetsRetiredMessage` |
| Wire form into the jail | one JSON env var per key | `internal/cli/run/assemble.go` |
| Canonical source names | `mcp_servers`, `lsp_servers` | `manifest.SourceMCPServers`, `SourceLSPServers` |
| Pack-shipped servers | the `mcp` kind; `chrome-devtools` and `agentcore-web-search` (`packs/bedrock`) are shipped | `packload.ComposeMCPServers`, `packs/chrome-devtools/pack.toml`, `packs/bedrock/pack.toml` |
| The home word in an `mcp` entry | `~/` at the start of a `command` or `args` word | `packdecl.MCPHomePrefix` |
| Where the composition is delivered | `YOLO_MCP_SERVERS` on the container argv; the macos-user bootstrap env; the host's derive inputs | `run.jailMCPServers`, `macosuser.BuildRunPlanWithDaemons` (`entrypoint.MCPServersAt`), `cli.composeHostInputs` |
| Where the chrome-devtools wrapper lands | `~/.local/share/yolo-chrome-devtools/chrome-devtools-mcp-wrapper` | `packs/chrome-devtools/home/` (the pack's `home/` tree) |
| Wrapper locations | `~/.local/bin/mcp-wrappers/{node,npx}` | `Env.McpWrappersBin`, `GenerateMCPWrappers` |
| What a wrapper exports | `FONTCONFIG_FILE`, `FONTCONFIG_PATH` — and nothing else | `internal/entrypoint/mcp_wrappers.go` |
| What a wrapper execs | the nix `/bin/node` / `/bin/npx` | `internal/entrypoint/mcp_wrappers.go` |
| Retired sidecar name | `yolo-managed-mcp-servers.json`, deleted on first composed render | each pack's `retireOnFirstRender` |
| Bootstrap-installed MCP packages | none: a pack server's program is installed by the agents' launchers | `BootstrapScript` |
| MCP entry keys stripped at the derive boundary | `provides` (read by capability filter and precedence), `sign_in`, and `platform` (read by platform gate); `env_vars` is projected by codex and stripped by verbatim derives | `luahook.eligibleMCPServers`, `eligiblePlatformMCPServers`, `precedenceMCPServers`, `withoutProvidesKey`, `packs/codex/derive.lua` |
| Platform-preset precedence and gateway-host notices | one deduplicated notice per `(dropped, preset)` pair; gateway host named once when `agentcore-web-search` is delivered | `internal/entrypoint/platformmcpnotice.go` |
| AgentCore web search signing proxy | `yolo internal mcp-agentcore-web-search`, `AGENTCORE_WEB_SEARCH_GATEWAY`, `sigv4.AgentCoreService` (`"bedrock-agentcore"`), `CallTimeout = 30s` | `internal/agentcoremcp/proxy.go`, `internal/cli/internal.go`, `internal/sigv4/hosts.go` |
| AgentCore web search check | validates `AGENTCORE_WEB_SEARCH_GATEWAY` when a composed provider declares `platform = "aws-bedrock"` | `internal/cli/check/agentcorewebsearch.go` |
| Where AgentCore web search delivery is pinned | boot-render tests across all four Bedrock profiles, Kilo, native search, `env_vars`, and Tavily precedence/opt-out; proxy unit tests; `yolo check` tests | `internal/entrypoint/bedrockwebsearch_test.go`, `internal/agentcoremcp/proxy_test.go`, `internal/cli/check/agentcorewebsearch_test.go` |
| Where a source's capabilities are declared | `providers.<name>.capabilities` for a selected provider (a pack default under the user's override); `capabilities` on a `kind: "program"` contribution for an agent's built-in login | `packdecl.Contribution.Capabilities`, `packdecl.Manifest.NativeCapabilities`; resolved by `luahook.sourceCapabilities` |
| Where capability-driven delivery is pinned | the acceptance cells, each driving `ConfigurePackSurfaces` over the shipped packs and the launcher's composed wire tables | `internal/entrypoint/capabilitymcp_test.go` (re-checked at `ca86d945`) |
| LSP plugin directory name | `yolo-lsp` | `jailcontent.LSPPluginDir` |
| LSP plugin manifest path | `<skills destination>/yolo-lsp/.claude-plugin/plugin.json` | `jailcontent.LSPPluginManifestRel`; written by `jailcontent.writeLSPPlugin` and `cli.applyHostLSPPlugin` |
| Ownership marker | `x-yolo-managed-by: "yolo-jail"` | `jailcontent.yoloPluginManagedBy`, `hostskills.yoloManagedMarker` |
| Claude's LSP switch | `env.ENABLE_LSP_TOOL = "1"` in `settings.json`, only when a server is configured | `packs/claude/derive.lua` |
| Claude Code version the plugin-loader facts were read from | 2.1.278, statically from its bundle | [`OQ-LSP3`](#oq-lsp3) |
| Where the plugin's injection is pinned | `TestLaunchStagesTheLSPPluginFromTheConfig`, `TestLaunchWithoutLSPServersStagesNoPlugin` | `internal/cli/run/lspplugininjection_test.go` |
| Language servers yolo installs | none, on any backend | `internal/entrypoint` (`BootstrapScript` has no LSP arm) |
| Host advisory minimum program versions | pack-wide `advisory_min_versions` keyed by program bin (`pi`: `0.99.0`), warned on by `yolo check` at the host | `packdecl.Manifest.AdvisoryMinVersionByBin`, `packs/pi/pack.toml`, `internal/cli/check/section_hostfloor.go` (`warnAdvisoryMinVersion`) |
| Host leftover retired surface files | sibling files declared in `retireIfMatchesRender` (`~/.pi/agent/mcp-adapter.json`), warned on via `os.Lstat` with exact `rm` by `yolo check` at the host | `internal/cli/check/section_hostretiredfiles.go` (`sectionHostRetiredFiles`) |

## Why it's this way

Forward-facing rulings a maintainer would otherwise undo, with their original ids. An `LSP-I`
row is an implementation decision rather than a ruling, numbered in a series coined in this table
for the host half of Claude's plugin. The `OQ-MP` and `MP-D` rows came from the retired
`mcp_presets` design when it was built (2026-10-23).

| ID | Ruling | Why it stays |
| :--- | :--- | :--- |
| Capability-driven delivery ([above](#capability-driven-mcp-delivery)) | The filter sits at the derive **context boundary**, never in an agent's `derive.lua`, and keys on the selected **source**, never on the agent | The per-agent `provides == "web_search"` branches it replaced were opt-in, and one had drifted: claude's suppressed web search for every profile that was not bedrock or codex, so a Kilo launch, a source with no native search, lost its search MCP because of the agent it ran under. |
| Principle 2 of [`pack-system.md`](pack-system.md) | Core publishes the **domain** (`mcp_servers`); the pack owns the **tool's dialect** | A per-tool branch in core is the agent registry coming back through a different door. The projection changes when the tool changes, which is the pack's business. |
| <a id="oq-cap1"></a>[`OQ-CAP1`](#oq-cap1) | Two `mcp_servers` entries declaring the same `provides` refuse the launch | Which server does a job is never chosen silently. |
| <a id="oq-cap2"></a>[`OQ-CAP2`](#oq-cap2) | A `required_capabilities` entry nothing satisfies refuses the launch; `web_search` is opt-in | A requirement the launch cannot meet is a broken config, found before any backend starts, so no backend can miss the refusal. |
| <a id="oq-lsp1"></a>[`OQ-LSP1`](#oq-lsp1) | **Option D — generate.** yolo authors ONE plugin whose `lspServers` is rendered from the user's own `lsp_servers` table, and delivers it as content. Never a per-language map, never marketplace plugin ids — neither the three it replaced nor the full official set | A per-language map is yolo picking "the" server for a language, which is the user's choice; marketplace ids also need an install path, and a jail runs no vendor install verb. The ruling said "and enables it", but no enable step exists: the skills-tree load path is opt-out. The same rule deleted the install side: the three-entry recipe table that picked `pyright`, `typescript-language-server` and `gopls`, and its install lists, sentinel and refresh arm, went on 2026-09-25, so yolo installs no language server. |
| <a id="oq-lsp3"></a>[`OQ-LSP3`](#oq-lsp3) | Claude **auto-loads a plugin from `~/.claude/skills/*`** with no marketplace, no `enabledPlugins` entry and no flag; it is **enabled by default** there; ONE plugin may declare MANY servers, keyed by server name. Measured statically against Claude Code 2.1.278 | This is the precondition option D rests on, and it is version-pinned. **Falsifier:** a Claude release that removes the skills-tree or session load arm, or a managed policy that stops the skills-tree scan — a `strictKnownMarketplaces` allowlist without `{"source": "skills-dir"}`, a `blockedMarketplaces` entry naming it, or (2.1.288 strings) any `strictPluginOnlyCustomization` lock — shipped on by default, or set by a policy on the user's machine. `disableSideloadFlags` is not one: it gates `--plugin-dir`, `--plugin-url`, `CLAUDE_CODE_PLUGIN_DIRS`, `--agents`, `--mcp-config` and the mods folder, not the skills tree (corrected 2026-10-03, [claude-code-mods-management.md G6](../research/claude-code-mods-management.md#g6-an-organization-policy-silently-blocks-the-whole-route)). Anyone revisiting it re-reads the installed version's plugin assembler. Two servers claiming one extension is a warning, not a load failure. |
| <a id="lsp-i1"></a>[`LSP-I1`](#lsp-i1) | *Implementation decision, taken under the maintainer's 2026-10-04 delegation ("make them and build it … adjust later"); reversible.* At `yolo host apply`, a `yolo-lsp` the plugin cannot be written over makes an `--assert` **exit 1**, and a dry run **exit 0** | The `--assert` did not deliver what the config asks, so a script must see it fail. A dry run's output is the finding ([OQ-RO5](report-tiers.md#why-its-this-way)), and a non-zero observe pass would leave the launch gate unable to read the home at all. |
| <a id="lsp-i2"></a>[`LSP-I2`](#lsp-i2) | *Implementation decision, taken under the maintainer's 2026-10-04 delegation ("make them and build it … adjust later"); reversible.* The plugin is **identified by its manifest alone**: yolo's ownership marker, the name `yolo-lsp`, and an `lspServers` object (`IsLSPPlugin`) | The marker and the name are not enough: the namespaced subtree of a pack called `yolo-lsp` carries both. Recording the plugin in the skills record instead would have the dropped-pack retire read it as a pack's output and offer to retire it on every apply. |
| <a id="lsp-i3"></a>[`LSP-I3`](#lsp-i3) | *Implementation decision, taken under the maintainer's 2026-10-04 delegation ("make them and build it … adjust later"); reversible.* **A `yolo-lsp` is a pack's when the packs this apply composes claim that name** at the destination, read from their layers (`hostskills.Collisions`, the authority the skills refusal uses), and **what the skills render archives or clears there is free** | Built first as "any path either skills record attributes to a pack". A dry run records and archives nothing, so that rule had the dry run disagree with the `--assert` both ways: on a new home it promised a plugin the `--assert` refused, and after the user renamed the pack's skill it repeated the refusal while the `--assert` wrote the plugin. Revised the same day. |
| <a id="lsp-i4"></a>[`LSP-I4`](#lsp-i4) | *Implementation decision, taken under the maintainer's 2026-10-04 delegation ("make them and build it … adjust later"); reversible.* A retired plugin is **archived, unconfirmed, under `lsp_servers/`** in the skills archive of the apply's generation | No pack owns it, so it is filed under the config key whose output it was. Every byte moved is one yolo wrote, the asymmetry the skills retire already carries, and an archive costs one `mv` back. |
| <a id="lsp-i5"></a>[`LSP-I5`](#lsp-i5) | *Implementation decision, taken under the maintainer's 2026-10-04 delegation ("make them and build it … adjust later"); reversible.* A destination is retired as **dead only over a complete pack set** | A configured pack that did not resolve may be the one naming the destination, the reason the skills composition's own retire waits for a complete set. |
| <a id="lsp-i6"></a>[`LSP-I6`](#lsp-i6) | *Implementation decision, taken under the maintainer's 2026-10-04 delegation ("make them and build it … adjust later"); reversible.* The **reserved-name skip is a `--verbose` line**, not a warning | A fence is a pack's deliberate declaration, nothing is wrong, and the skills report already puts a skipped entry's line on demand. |
| Orphan-file cleanup ([`config-migration-to-prism.md`](config-migration-to-prism.md#the-two-sidecars-are-different-kinds-of-thing)) | A retired sidecar is deleted by the surface's owner on first composed render, as **data** rather than Go | It was the last thing left in the per-agent render functions besides the computed layer, and keeping it in Go would keep those functions alive for a one-shot cleanup. |
| <a id="OQ-MC1"></a>[**OQ-MC1**](#OQ-MC1) | *Dissolved by the designer (2026-12-02, not an owner ruling; the owner may reopen).* Host ownership of `pi/mcp`'s `mcpServers` table no longer holds either fault the question named | Both faults arose under the retired `host_management: "assert"` ([OQ-CO14](config-ownership.md#oq-co14)) and top-level-key `--revert`. Under `own`, `pi/mcp` composes through `stateful`, and `--revert` (under `none`) now withdraws only the computed leaves yolo recorded writing (`CO-D12`, `internal/entrypoint/hostrevert.go`). |
| <a id="MC-D1"></a><a id="OQ-MC2"></a>[**MC-D1**](#MC-D1) ([OQ-MC2](#OQ-MC2)) | *Designer decision (2026-12-02, reversible by the owner; built).* **Option (b): no hard version floor and no host-side deletion; `yolo check` at the host warns on each condition with the one command that fixes it**, driven generically from pack declarations (`retireIfMatchesRender` for leftover host surface files such as `~/.pi/agent/mcp-adapter.json` via `os.Lstat` → exact `rm <path>` in `sectionHostRetiredFiles`; pack-wide `advisory_min_versions` keyed by program bin such as `pi = { version = "0.99.0", ... }` so older readers ignore it without dropping the program → update command for the floor or PATH copy in `sectionHostFloor`) | Follows the [happy path principle](happy-path-principle.md) while keeping `yolo host apply` free of host-home deletions and core free of agent-name switches. Rejected alternatives: **(a)** a hard version floor and host-side deletion (deletes in a real home and refuses launches/applies over an advisory floor) and **(c)** doing nothing (leaves an older host `pi` or a leftover `mcp-adapter.json` failing silently or duplicating servers with no one-command remedy). Pinned by `internal/packdecl/advisoryminversion_test.go`, `internal/cli/check/section_hostfloor_advisory_test.go`, and `internal/cli/check/section_hostretiredfiles_test.go`. |
| <a id="OQ-MP1"></a>[**OQ-MP1**](#OQ-MP1) | `sequential-thinking` is **dropped with no replacement**: not migrated, not re-homed into a pack (ruled before the design was drafted, 2026-09-12) | A preset only it needed was core keeping its own list of servers. The cost is stated, not softened: the user's own entry has no install channel (`npx -y` covers it), bypasses [the wrapper](#the-gap-a-custom-server-bypasses-the-wrapper), and leaves the server refresh set, so nothing keeps it current. An unmanaged server is unmanaged. |
| <a id="OQ-MP2"></a>[**OQ-MP2**](#OQ-MP2) | `chrome-devtools` becomes a **builtin pack**, *"because that has hairy config to get right"* (2026-09-12) | The sandbox flags, the browser search and the posture split are the tool's dialect, which is a pack's business ([principle 2](pack-system.md)). |
| <a id="OQ-MP3"></a>[**OQ-MP3**](#OQ-MP3) | A new **`mcp` kind**, composed into `mcp_servers` the way `provider` composes into `providers`; exclusive by server name, never review-worthy (2026-09-20) | A server is data in an agent-neutral table, so the pack declares the entry and each agent pack projects it; a `files`-only or hook-only pack would put the dialect back in core. |
| <a id="OQ-MP4"></a>[**OQ-MP4**](#OQ-MP4) | **Dissolved**, its premise false: the entry composes **host-side**, through `paths.JailPathHomeDirs` (2026-09-20) | The composing side knows the notch's home, so a pack's `~/` path is joined there and never resolved in the jail. |
| <a id="OQ-MP5"></a>[**OQ-MP5**](#OQ-MP5) | `requires` plus run-time resolution in the pack's own wrapper (2026-09-20). **Superseded in part**: the build kept the run-time half only ([MP-D5](#MP-D5)), ruled at [OQ-MP9](#OQ-MP9) | Core resolving a candidate list would put browser-finding back in core, and a bare binary name loses to an MCP client's environment sanitization. |
| <a id="OQ-MP6"></a>[**OQ-MP6**](#OQ-MP6) | **Full retirement** of both preset names, with a targeted message naming the pack to add and an `mcp_servers` snippet; no warn-and-ignore release (2026-09-20) | A key that still parses but means nothing silently denies a browser the user asked for. |
| <a id="OQ-MP7"></a>[**OQ-MP7**](#OQ-MP7) | **No** to demoting the browser from a workspace-writable key to a user-only selection; define a safe subset of packs a workspace may declare instead (2026-09-20). **Superseded** by [OQ-PK1](pack-system.md#oq-pk1) (2026-10-23: *"no workspace packs for now, retire mcp_presets"*) | The demotion is real: a workspace file can no longer turn the browser on. It was accepted only once the workspace-pack question was ruled, which is why the retirement shipped last. |
| <a id="OQ-MP8"></a>[**OQ-MP8**](#OQ-MP8) | The wrapper is an **executable path**: one plain script, not a service or a daemon; never always-running, never orphaned (2026-09-20) | An MCP server is started by its client over stdio and lives as long as the session; a service would be a second lifetime to manage for nothing. |
| <a id="OQ-MP9"></a>[**OQ-MP9**](#OQ-MP9) | **The pack runs its own browser check at boot, a warning only** (2026-10-23, option D in the pack's own terms): *"I don't want Yolo to be doing anything here, but if the pack discovers at boot … that it's not there, then it should print it … it is just a warning."* Built as [MP-D11](#MP-D11) | A browser installed after boot just works, so its absence never stops a launch; core knows nothing browser-specific. |
| <a id="MP-D1"></a>[**MP-D1**](#MP-D1) | *Implementation decision under the maintainer's 2026-10-04 delegation; reversible.* The wrapper is a `files` tree **off PATH** under `~/.local/share/yolo-chrome-devtools/`, and the entry runs it as `/bin/sh <file>` | A `files` destination may not land on a PATH dir, and a pack selected by bare name carries no exec bit (`embed.FS` holds none); `.local/share` because `yolo host apply` writes the same tree into a real home. |
| <a id="MP-D2"></a>[**MP-D2**](#MP-D2) | *As MP-D1.* The jail-only Chrome flags are the **`autonomy` kind's autonomous launch flags** for `chrome-devtools-mcp`; the host's guarded posture declares none | A jail's launcher bakes them into every start however the client reached the program; the flags are never decided from the environment at run time, which an MCP client scrubs. |
| <a id="MP-D3"></a>[**MP-D3**](#MP-D3) | *As MP-D1.* `yolo host -- <agent>` also installs the program each composed entry's `bin` names, after the agent's own; a failure costs that server, never the agent ([HC-D28](host-agent-environment.md#HC-D28)) | The host has no lazy launcher to install it on first use; `bin` is a field so an entry names its program rather than core inferring it. |
| <a id="MP-D4"></a>[**MP-D4**](#MP-D4) | *As MP-D1.* At the host an entry composes only from a **shipped pack or one at a local path** (`Pack.MayRunHostHalf`); a fetched pack's entry is left out and named ([HC-D26](host-agent-environment.md#HC-D26)) | At the host the entry's command runs unconfined as you, which is host code, and a fetched pack's host code is refused until a trust ruling exists; in a jail every pack's entry composes. |
| <a id="MP-D5"></a>[**MP-D5**](#MP-D5) | *As MP-D1.* The **wrapper resolves the browser at run time** and reports it itself (a stderr line at every start, and `--check`); the pack declares no `requires` | A `requires` names one binary on PATH and cannot see an app bundle or a set of alternatives, so it would report a missing browser on every Mac with Chrome. |
| <a id="MP-D6"></a>[**MP-D6**](#MP-D6) | *As MP-D1.* The kind's shape is **`{name, bin, config: <entry>}`**, the entry in exactly `mcp_servers`' shape (keys pinned by `TestTheMCPKindCarriesEveryMCPServerKeyButTheUserOnlyOnes`), with one path prefix, `~/` | Top-level fields would have collided with the retired `env` tombstone, and one prefix joined by the composer keeps the home the composing side's decision ([OQ-MP4](#OQ-MP4)). |
| <a id="MP-D7"></a>[**MP-D7**](#MP-D7) | *As MP-D1.* Composition follows the **provider precedent**: pack order; a name two packs ship is refused by validation (`config.validatePackMCPServers`) and in `yolo pack footprint`; the user's entry merges over the pack's per field, `env` per variable; a user `null` removes it | One shape for every pack-composed table, and the user always has the last word on a server. |
| <a id="MP-D8"></a>[**MP-D8**](#MP-D8) | *As MP-D1.* The `mcp` kind and the pack **shipped before the key retired**, which waited on [OQ-PK1](pack-system.md#oq-pk1) | A key a workspace can write could not retire into a selection only user scope can make until the workspace-pack question was ruled; the cost, two mechanisms at once, was bounded by a pack entry replacing a same-named preset. Both halves have shipped. |
| <a id="MP-D9"></a>[**MP-D9**](#MP-D9) | *As MP-D1, fixing a review defect.* A jail's and macos-user's **agent launchers install and refresh a pack server's program before they exec the agent**, and every launcher's install writes to **stderr** | A server takes the trigger of the agent that connects to it, since nothing may move at connect time ([OQ-PD12a](program-delivery/rulings.md#decision-ledger)); install output on stdout went into the server's JSON-RPC channel ahead of its `initialize` response. |
| <a id="MP-D10"></a>[**MP-D10**](#MP-D10) | *Implementation decision building the retirement after [OQ-PK1](pack-system.md#oq-pk1).* `mcp_presets` is **refused at either scope with every value**: an error on the host, a warning in a jail; the message names `yolo pack add chrome-devtools` rather than a whole `packs` list; `yolo host apply` names it in its report | A pasted list would replace the user's agents, and the host notch runs no full config validation, so it needs its own line. |
| <a id="MP-D11"></a>[**MP-D11**](#MP-D11) | *Implementation decision building [OQ-MP9](#OQ-MP9).* A fifth hook, **`boot_check`** (`from`, plus `flags` as arguments), runs once per container boot (never on attach, in a sealed build jail or at `yolo host`) and prints each line as `⚠ <pack>: <line>`; stopped after 5 seconds; never stops a launch. **Not on macos-user** | A hook is already a named capability core runs at boot with a home-relative `from`. macos-user's bootstrap runs outside Seatbelt and may run only yolo's own code ([P4](macos-user-provisioning.md)), so the server start's line is the report there. |
| <a id="DIR-BR4"></a>[**DIR-BR4**](#DIR-BR4) | **Owner direction ruling (2026-09-25).** Every Bedrock profile, in every agent and for every model, gets web search as an MCP tool served by an AgentCore gateway the company creates once: *"we could also integrate search for agent core and get search for all models?"*, then *"let's skip mantle"*, refined: *"it'll probably just be a mcp preconfig like devtools, and easy to include with bedrock by default just like we can include tavily optionally by capability."* | `bedrock-runtime` serves no native web search for any model, and Bedrock's own Web Search is mantle-only for five GPT models; an AgentCore MCP preset shipped by `packs/bedrock` works for every model and every MCP-capable agent while keeping queries in AWS. |
| <a id="OQ-BR21"></a>[**OQ-BR21**](#OQ-BR21) | *Designer / implementation decision (2026-09-29, reversible by the owner; built 2026-12-02).* The signing proxy is a stdio MCP server shipped as a hidden `yolo` subcommand (`yolo internal mcp-agentcore-web-search`, `internal/agentcoremcp`), signing with `internal/sigv4` (`AgentCoreService`, `AgentCoreGatewayRegion`, `Chain`) and never sending a bearer token | Shares the wire bridge's SigV4 signer without changing config schemas or running third-party `mcp-proxy-for-aws` code holding the jail's AWS credentials; a wire-bridge loopback route remains a future upgrade path if needed. |
| <a id="OQ-BR22"></a>[**OQ-BR22**](#OQ-BR22) | **Answered by owner rulings** [DIR-BR4](#DIR-BR4), [OQ-MP3](#OQ-MP3), [OQ-MP6](#OQ-MP6), [OQ-BR2](providers.md#OQ-BR2), and [OQ-BR8](providers.md#OQ-BR8) (2026-09-29; built 2026-12-02): `packs/bedrock/pack.toml` ships `agentcore-web-search` as a `[[mcp]]` entry gated on `platform = "aws-bedrock"`, evaluated per render target | Keying on the provider's declared `platform` delivers the preset to every Bedrock profile (`bedrock`, `bedrock-bridge`, `bedrock-key`, `bedrock-key-bridge`, and user Bedrock providers under other names) without leaking it to non-Bedrock providers such as Kilo or to other agents in the same jail. |
| <a id="BWS-D1"></a><a id="OQ-BR19"></a>[**BWS-D1**](#BWS-D1) ([OQ-BR19](#OQ-BR19)) | *Designer decision (2026-12-02, reversible by the owner; built).* The gateway URL lives in `AGENTCORE_WEB_SEARCH_GATEWAY`, listed in `requires_env`, with no `config.env` `${VAR}` map and a new `env_vars` key projected by `packs/codex/derive.lua` | Reuses `requires_env`'s absent-with-notice gate without hitting provider sole-ownership or teaching core an AWS config key; omitting `config.env` avoids opencode's `${VAR}` literal-overwrite break while `env_vars` forwards the URL and AWS credential variables through codex's scrubbed MCP environment. |
| <a id="BWS-D2"></a><a id="OQ-BR20"></a>[**BWS-D2**](#BWS-D2) ([OQ-BR20](#OQ-BR20)) | *Designer decision (2026-12-02, reversible by the owner; built).* yolo never creates or modifies an AgentCore gateway, target, or IAM role; `packs/bedrock/README.md` documents the three AWS calls, `packs/aws-auth/README.md` documents `bedrock-agentcore:InvokeGateway`, and `yolo check` validates `AGENTCORE_WEB_SEARCH_GATEWAY` | The gateway is an organization's AWS resource created once per account; yolo consumes AWS rather than administering it and holds no `bedrock-agentcore-control` permission. |
| <a id="BWS-D3"></a><a id="OQ-BR23"></a>[**BWS-D3**](#BWS-D3) ([OQ-BR23](#OQ-BR23)) | *Designer decision (2026-12-02, reversible by the owner; built).* On any render target where a platform-gated `[[mcp]]` entry with `provides = "<cap>"` is delivered, non-platform-gated MCP servers declaring the same `provides` (such as a user's Tavily entry) are dropped for that render target with a notice; opt out via `mcp_servers.agentcore-web-search = "off"` (legacy JSONC: `null`) | Keeps one MCP search tool per render target (matching `validate.go`'s one-server-per-`provides` rule across user entries) and keeps MCP queries inside AWS on Bedrock profiles by default; acts on yolo's MCP table alone. |
