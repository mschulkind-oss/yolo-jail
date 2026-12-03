---
title: "Per-session profiles — each session reads its own agent config"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: bcd91512f
covers:
  - internal/packdecl/sessionhome.go
  - internal/sessionhome/
  - internal/cli/run/sessionsnapshot.go
  - internal/cli/run/agentenvfiles.go
  - internal/cli/run/contracttags.go
  - internal/entrypoint/sessionhome.go
  - internal/entrypoint/sessioncapture.go
  - internal/entrypoint/agentenv.go
  - internal/entrypoint/boot.go
  - internal/entrypoint/surfaceloop.go
  - internal/entrypoint/prelaunchrefresh.go
  - internal/entrypoint/shell.go
  - internal/render/session.go
  - internal/render/surface.go
  - internal/modelmenu/modelmenu.go
  - internal/cli/hostsessionhome.go
  - internal/cli/host.go
  - internal/cli/stores/inventory.go
  - packs/pi/pack.toml
  - packs/omp/pack.toml
  - packs/codex/pack.toml
  - packs/pi/home/.pi/agent/extensions/yolo-model-lists.js
  - packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js
tags: [profiles, attach, sessions, pi, omp, codex, pi-subagents, providers, concurrency]
summary: "As-built reference for per-session profile isolation across container jails, native macOS sandboxes, and `yolo host`: how entry snapshots and pack-declared session homes keep concurrent sessions on different profiles from colliding, how shared state stays one symlinked copy, how edits are captured into the shared overlay, how sibling and nested state-root layouts work, and which agents remain undeclared."
---

# Per-session profiles — each session reads its own agent config

**Status:** Verified 2026-12-03 against `bcd91512f` (graduated from
`docs/design/per-session-profiles.md` and `docs/design/per-session-profiles-plan.md`).
MEASURED: stock pi 1.0.1 reads `models.json` from `PI_CODING_AGENT_DIR` and creates `auth.json`
and `models-store.json` there when absent (`pi --list-models`, offline, 2026-10-18); nested-jail
session homes, links, and renders (2026-10-18); host CLI/prune unit fixtures (`host_management: own`
requirement, ended-session capture, first-session edits without a prior apply baseline, generated
profile precedence); on a Mac (2026-11-07, `4b26d1dfc`, under `seatbelt-self`), `YOLO_SESSION_HOMES`
bindings and separate `pi`/`oh-omp` homes under `~/.yolo-native-sessions/`; read-only source audit
of `openai/codex` `rust-v0.172.0` (`3d86e43b075adeba2193ec5c22ac92f55afd82e6`, 2026-12-02)
confirming unknown top-level entries in `CODEX_HOME` are ignored; unit tests across
`internal/packdecl`, `internal/sessionhome`, `internal/entrypoint`, `internal/render`,
`internal/modelmenu`, `internal/cli`, `internal/cli/run`, and `packs`, plus
`integration/sessionhome_test.go`. UNMEASURED: live multi-provider pi subagent sessions (no
automated test runs an agent), live-jail observation of `SP-D40` and codex's nested session home,
and the undeclared agents (`claude`, `copilot`, `opencode`).

A profile belongs to a session's process tree, not to the jail. Without per-session isolation,
attaching a second session on another profile — or a bare `yolo -- <cmd>` on the default profile —
rewrites the shared config files that an already-running session's children (such as pi-subagents)
re-read, deadlocking them against their inherited provider policy. Yolo isolates each session with
two artifacts keyed by `YOLO_SESSION_ID`: an immutable **entry snapshot** (the attach's environment,
host-written) and a **session home** (each declaring pack's profile-dependent surfaces rendered into
a per-session copy of the program's config directory, with every other entry linked back to the one
shared copy).

| Component | Lives in |
| :--- | :--- |
| `session_homes` manifest declaration and validation | `internal/packdecl/sessionhome.go`, `internal/packdecl/packdecl.go` |
| Session-home link builder, stray detection, repatriation, sibling/nested paths | `internal/sessionhome/sessionhome.go` |
| Host entry-snapshot writer and contract tag | `internal/cli/run/sessionsnapshot.go`, `internal/cli/run/agentenvfiles.go`, `internal/cli/run/contracttags.go` |
| In-jail snapshot hydration, shell & launcher sourcing | `internal/entrypoint/boot.go`, `internal/entrypoint/agentenv.go`, `internal/entrypoint/shell.go` |
| In-jail session-home preparation, `YOLO_SESSION_HOMES` bindings, refusal | `internal/entrypoint/sessionhome.go`, `internal/entrypoint/env.go`, `internal/entrypoint/surfaceloop.go` |
| Session-home capture, render lock, leftover reaping | `internal/entrypoint/sessioncapture.go`, `internal/render/session.go`, `internal/render/surface.go` |
| Prelaunch refresh and model-menu session-home resolution | `internal/entrypoint/prelaunchrefresh.go`, `internal/packdecl/modelmenu.go`, `internal/modelmenu/modelmenu.go` |
| `yolo host` per-launch throwaway homes, lease, capture, reaping | `internal/cli/hostsessionhome.go`, `internal/cli/host.go`, `internal/cli/stores/inventory.go` |
| Native macOS session homes and two-witness retirement | [`macos-user-session-profiles.md`](macos-user-session-profiles.md) |
| Shipped pack declarations and pi extension resolution | `packs/pi/pack.toml`, `packs/omp/pack.toml`, `packs/codex/pack.toml`, `packs/pi/home/.pi/agent/extensions/yolo-model-lists.js`, `packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js` |

**Reads with:** [`pack-system.md`](pack-system.md#session-homes) (the `session_homes` manifest
schema), [`macos-user-session-profiles.md`](macos-user-session-profiles.md) (native macOS layout
and two-witness retirement),
[`simultaneous-auth-and-pack-isolation.md`](simultaneous-auth-and-pack-isolation.md) (the
process-local provider policy), [`providers.md`](providers.md) (active profile sets),
[`model-lists-and-pickers.md`](../design/model-lists-and-pickers.md) (host `-p` and fork-free
constraint), [`attach-daemon-activation.md`](../design/attach-daemon-activation.md) (entry
snapshots), [`jail-lifetime-last-session-wins.md`](../design/jail-lifetime-last-session-wins.md)
(session identity and keeper lifetime).

---

## Terms

- **Session**: one yolo invocation and the command tree it runs
  ([jail lifetime](../design/jail-lifetime-last-session-wins.md#11-terms)), identified by its
  `YOLO_SESSION_ID` (`entrypoint.SessionIDEnv`), minted per exec by the host and inherited by every
  descendant.
- **Entry snapshot**: one immutable set of an entry's channel and per-agent env files under
  `~/.config/yolo-agent-env/sessions/<id>/` (`yolo-user-env.sh`, `<agent>.sh`, `<agent>.<file>`,
  and `provider-keys/<agent>.sh`).
- **Session home**: a per-session copy of the one directory a pack's program reads its config from,
  holding that session's render of the pack's surfaces in that directory and symlinks to everything
  else in the shared directory. It is **not** a private agent home: logins, history, and packages
  stay one shared copy.
- **Session-home declaration**: a pack's top-level `session_homes` entry stating the home-relative
  directory, the relocation environment variable, any `shared` names to link even when absent, and
  any `prefer` links. Core reads it generically and knows no agent or fork.
- **Session-home bindings**: the `YOLO_SESSION_HOMES` environment variable exported by a session
  pass — one `<program>\t<variable>\t<home>` line per program of each pack with a session home — so
  launchers bind each program's relocation variable to its own pack's home when two selected packs
  share one variable ([SP-D36](#SP-D36)).
- **Stray**: an entry in a session home that is neither a link yolo made nor a file yolo rendered
  (for example, a file the program created that the declaration did not list, or a link replaced
  with a regular file by rename).

## Principles

1. <a id="SP-P1"></a>**P1. A profile belongs to a session's process tree.** The key is
   `YOLO_SESSION_ID`, inherited by every child; nothing else chooses it.
2. <a id="SP-P2"></a>**P2. No entry writes anything another session reads after it started.** An
   attach writes its own session's files and the shared compatibility files; nothing a running
   session reads is among the latter.
3. <a id="SP-P3"></a>**P3. Shared state stays one copy.** Logins, session history, installed
   packages, caches, and run records are linked, never copied, so a login in one session serves
   every other.
4. <a id="SP-P4"></a>**P4. Core stays agent-blind and fork-free.** A pack declares which directory
   its program reads its config from and the variable that relocates it; core knows no agent and
   no fork. For pi the variable is stock pi's own `PI_CODING_AGENT_DIR`.
5. <a id="SP-P5"></a>**P5. Independence, not detection.** Core never guesses which command an attach
   runs. A session whose command never starts pi still gets a pi session home rendered for its own
   profile, and no other session reads it.

## Entry snapshots and session homes

### Who writes what

| State | Sole writer | Readers |
| :--- | :--- | :--- |
| Entry snapshot of session S | the host launcher of S, before S's exec, under the launch lock | S's session pass; launchers and new shells in S |
| Session home of S | S's session pass (render and links); then the program in S | every process of S, children included |
| Shared env files (`yolo-user-env.sh`, `yolo-agent-env/<agent>.sh`, `provider-keys/<agent>.sh`) | each entry (compatibility for older jails and processes without a session id) | older-jail sessions only |
| Shared surfaces inside a session home's directory | the jail's own boot (pid 1) only | nothing in a snapshot-aware jail; kept as the capture target and default |
| Shared overlay (captured edits) | the render pass that captures, under the render lock | every later render |

### An entry, in order

1. **Compose and write the snapshot.** The host launcher composes the profile channel and writes it
   atomically (by rename) to `~/.config/yolo-agent-env/sessions/<id>/` before the exec
   ([SP-D12](#SP-D12)). An entry whose snapshot cannot be written is refused. It also writes the
   shared env files for compatibility.
2. **Exec with the id.** `YOLO_SESSION_ID` rides the exec and is inherited by every descendant
   ([SP-D1](#SP-D1)).
3. **Hydrate from the snapshot.** The session pass reads `yolo-user-env.sh` from its own snapshot
   instead of `~/.config/yolo-user-env.sh` (`internal/entrypoint/boot.go`,
   `internal/entrypoint/agentenv.go`). If no snapshot exists for the id (an older launcher), it
   falls back to the shared file.
4. **Render session homes.** For every selected pack with a `session_homes` declaration,
   `prepare_session_homes` (`internal/entrypoint/sessionhome.go`) creates the session home, renders
   the pack's surfaces whose paths lie inside the declared directory into that home only
   ([SP-D2](#SP-D2)), keeps baseline sidecars under `.yolo/prism/sessions/<id>/`
   ([SP-D14](#SP-D14)), and links the rest. Surfaces outside every declared directory keep their
   normal every-pass render. A read-modify-write surface in a declared directory is seeded from the
   shared file's bytes before its session render ([SP-D11](#SP-D11)).
5. **Export the relocation and bindings.** The pass exports each declared relocation variable
   pointing at the session home ([SP-D4](#SP-D4)) and exports `YOLO_SESSION_HOMES`
   ([SP-D36](#SP-D36)) into the session's environment before execing the shell. Every descendant —
   the agent, a program typed later in the shell, foreground children, and detached runners —
   inherits them.
6. **Launchers and new shells read the snapshot.** Every agent launcher sources its env and
   provider-keys files from `$YOLO_SESSION_ID`'s snapshot when present (shared files otherwise),
   and binds any variable listed for its program in `YOLO_SESSION_HOMES` before sourcing the agent
   env file (so an agent-scoped value still wins). `.bashrc` sources the snapshot's
   `yolo-user-env.sh` when present (`internal/entrypoint/shell.go`).

A fresh launch's first session is an entry like any other. The jail's own boot (pid 1) renders the
shared copies and reaps leftover homes from any previous container.

### What a session home holds

- **Rendered:** every surface the pack declares inside the directory (for pi: `settings.json`,
  `models.json`, `yolo-model-lists.json`, `yolo-openai-codex-models.json`, `mcp.json`). The render
  includes the shared overlay's captured edits. When a rendered surface sits in a subdirectory of
  the declared directory, only the directories along its path are made real directories; every
  other entry inside those subdirectories is still linked ([SP-D31](#SP-D31)).
- **Linked:** every other entry present in the shared directory when the home is created, each as a
  symlink to the shared path, so pack hooks (such as shared-credentials links) stay the one
  authority ([SP-D3](#SP-D3)).
- **Linked though absent:** each name the declaration's `shared` list names. A trailing `/` marks a
  directory, created in the shared directory first; a file is linked dangling, so its first write
  creates the shared file.
- **`prefer` links:** maps a name to a home path to link instead whenever that path exists. For pi,
  with `PI_CODING_AGENT_DIR` set, pi-subagents reads user agents from `<dir>/agents` instead of
  `~/.agents`; `packs/pi/pack.toml` declares `prefer = { "agents/" = "~/.agents" }`, linking
  `~/.agents` when it exists and the shared `agents/` otherwise.
- **Never linked:**
  - `*.lock` names are refused in declarations and never linked ([SP-D10](#SP-D10)): tools such as
    pi's `proper-lockfile` lock `<path>.lock` by `mkdir`, and a linked lock reads as held forever
    (`mkdir` on a dangling link returns `EEXIST` while `stat` returns `ENOENT`). A `*.lock` created
    inside a session home is the program's own lock, never a stray ([SP-D34](#SP-D34)).
  - `.yolo-sessions` is refused in `shared` and `prefer`, skipped when linking entries from the
    shared directory, and never classified as a stray or repatriated — preventing symlink loops in
    nested state-root layouts ([SP-D40](#SP-D40)).
- **Strays:** strays are never deleted. They stay where they are so nothing is lost, and the next
  render pass names each one in a warning line saying the pack's declaration should list it
  ([SP-D3](#SP-D3)).

## Capture from session homes

Edits a program saves in its session home (such as pi's `/settings` toggles, "set default" model
action, `pi install`, or pi-subagents overrides) reach later sessions through capture into the
shared overlay ([OQ-SP2](#OQ-SP2)):

- **Serialized capture and render.** On every container pass where any selected pack declares a
  session home, capture and render run under an in-jail render lock (`internal/entrypoint/sessioncapture.go`,
  [SP-D20](#SP-D20)).
- **Diff against each home's own baseline.** Capture reads each session home's rendered files
  against that session's own baseline sidecars under `.yolo/prism/sessions/<id>/`, taking only
  that file's edits and never the capturing pass's selection ([SP-D32](#SP-D32)).
- **Seeded and missing baselines skipped.** Before a session's first render, its baseline is seeded
  from the shared copy's last render ([SP-D16](#SP-D16)) and marked until the session's own render
  replaces it ([SP-D33](#SP-D33)). Capture skips any home that lacks a baseline for a surface
  ([SP-D18](#SP-D18)) or is still marked seeded ([SP-D33](#SP-D33)), preventing profile values from
  being misread as user edits.
- **Mid-write and conflict rules.** An unparseable file (program mid-write) is skipped on that
  pass, never treated as a deletion. When two sessions changed the same key, the one captured last
  wins. Running sessions keep their own copy; captured edits reach sessions entered afterwards.
- **Leftover cleanup by pid 1 only.** Only the jail's own boot (pid 1) captures and removes
  leftover session homes from a previous container — never a session pass ([SP-D17](#SP-D17)). A
  leftover home holding a stray ([SP-D15](#SP-D15)) or a file that could not be captured
  ([SP-D35](#SP-D35)) is kept along with its sidecars so nothing is lost.

## Layouts, lifetime, overrides, and failure

- **Container layouts (sibling vs. nested).** Session homes and snapshots live until the jail is
  known gone, never reaped while it runs because a background runner can outlive its session:
  - **Sibling layout ([SP-D7](#SP-D7)):** when `session_homes[i].dir` sits strictly under one of
    the pack's `state` directories (e.g. `.pi/agent` under `.pi`, `.oh-omp/agent` under `.oh-omp`),
    container homes sit beside it at `<parent(dir)>/.yolo-sessions/<id>/<base(dir)>` (e.g.
    `~/.pi/.yolo-sessions/<id>/agent`).
  - **Nested layout ([SP-D40](#SP-D40)):** when `session_homes[i].dir` equals one of the pack's
    `state` directories and is not strictly under any other `state` directory of that pack (e.g.
    `.codex`), container homes sit inside it at `<dir>/.yolo-sessions/<id>/<base(dir)>` (e.g.
    `~/.codex/.yolo-sessions/<id>/.codex`), with no new manifest field ([SP-D13](#SP-D13)).
    Capture and pid-1 leftover reaping read that nested root.
  - Both layouts live inside the pack's writable state so a container restart retains them for the
    next boot's capture.
- **Native macOS and host layouts.** `macos-user`
  (`~/.yolo-native-sessions/<workspace hash>/<id>/<dir>`) and `yolo host`
  (`<state>/host-session-homes/<pack>-<random>/home/<dir>`) already place session homes outside
  the declared directory and use one layout regardless of whether `dir` is a state root. See
  [`macos-user-session-profiles.md`](macos-user-session-profiles.md) for the native macOS
  two-witness retirement contract.
- **User override wins ([SP-D5](#SP-D5), [SP-D19](#SP-D19)).** If the session's composed
  environment already sets the declared relocation variable (for example via `env_sources` or a
  shell export), the session gets no session home for that pack, the pass prints one line saying
  so, and the pass renders nothing into the shared declared directory on that session's behalf.
- **Refusal on failure ([SP-D6](#SP-D6)).** If a session home cannot be created or linked (disk
  full, refused link, failed surface render), the pass refuses the session naming the path and
  error. It never falls back to the shared directory.
- **Older jails ([SP-D8](#SP-D8)).** A running jail without the snapshot contract tag keeps
  last-writer behavior; attaching to it prints one line warning that a running session may read
  this entry's profile and naming `yolo stop` followed by a fresh launch.
- **Two packs sharing one variable ([SP-D36](#SP-D36)).** When two selected packs declare the same
  relocation variable (such as `pi` and `omp`, both on `PI_CODING_AGENT_DIR`), each pack still gets
  its own session home. The session pass exports `YOLO_SESSION_HOMES`
  (`<program>\t<variable>\t<home>` per program), `macos-user` forwards it into the native command
  environment, and each program's launcher binds its own lines before sourcing its agent env file
  (which still wins). At `yolo host`, only one program launches, so the host keeps one home per
  variable (the launched program's pack's, else the first in pack order) and names each dropped
  declaration in one line.

## Host launches (`yolo host`)

- **`host_management: own` prerequisite ([SP-R1](#SP-R1)).** When `host_management` is `none` or
  unset, `yolo host -- <command>` (including host wrappers and `--at host`) refuses regardless of
  command or launch flags: it does not start the command or provide composed env, credential
  grants, profile selection, host services, launch-time apply, program readiness, or a session
  home. Separate config and inspection verbs (`yolo host apply`, `yolo host env`,
  `yolo host wrappers`) keep their own modes and gates.
- **Throwaway per-launch home ([OQ-SP4](#OQ-SP4), [SP-D21](#SP-D21)–[SP-D29](#SP-D29)).** Under
  `host_management: own`, every host launch of a declaring pack (with or without `-p`;
  [SP-D27](#SP-D27)) gets a throwaway directory at
  `<state dir>/host-session-homes/<pack>-<random>/` holding a `.lease` and a scratch home whose
  declared directory is the session home (`internal/cli/hostsessionhome.go`). The shared directory
  is the user's real one (`~/.pi/agent`, `~/.codex`, etc.); no file in it is overwritten, and any
  missing declared shared subdirectory is created empty so writes through links land there. The
  relocation variable is exported to that launch's environment only, one disclosure line is printed
  ([SP-D28](#SP-D28)), a preset variable in the child's composed environment wins
  ([SP-D5](#SP-D5), [SP-D29](#SP-D29)), and a surface refusal refuses the launch
  ([SP-D26](#SP-D26)). Inside a jail, `yolo host` makes no session home ([SP-D25](#SP-D25)).
- **Owned-session capture and reaping ([OQ-SP5](#OQ-SP5), [SP-D24](#SP-D24)).** When an owned host
  session ends, its user edits to stateful surfaces are captured through the normal host
  managed-config capture machinery into the standard host overlay before the throwaway home is
  removed. An `exec`'d session is captured when its ended home is later reaped by a subsequent host
  launch or `yolo prune --apply`; an active home is protected by its `.lease` (also inventoried by
  `yolo stores` in `internal/cli/stores/inventory.go`). Computed and profile values keep their
  normal precedence and are regenerated on later renders. No capture path writes back into the
  user's native host settings file.

## Shipped pack declarations and undeclared agents

### Declared packs

- **`packs/pi/pack.toml`** (`dir = ".pi/agent"`, `env = "PI_CODING_AGENT_DIR"`, sibling layout):
  - `shared`: `auth.json`, `models-store.json`, `mcp-auth.json`, `trust.json`, `run-history.jsonl`,
    `sessions/`, `bin/`, `tools/`, `npm/`, `git/`. Measured in stock pi 1.0.1 and pi-subagents
    (2026-10-18, offline): each file is written in place or appended inside; no `*.lock` is linked
    ([SP-D10](#SP-D10)).
  - `prefer`: `"agents/" = "~/.agents"` (stock pi-subagents behavior when `PI_CODING_AGENT_DIR` is
    set).
  - Extensions: `yolo-model-lists.js` and `yolo-openai-auth.js` resolve their list files under
    `PI_CODING_AGENT_DIR` ([SP-D9](#SP-D9)), matching `yolo-provider-policy.js` and
    `yolo-durable-worktrees.js`.
  - Prelaunch refresh: `due_on_change` and `only_if` files resolve in the session home
    (`internal/entrypoint/prelaunchrefresh.go`).
- **`packs/omp/pack.toml`** (`dir = ".oh-omp/agent"`, `env = "PI_CODING_AGENT_DIR"`, sibling
  layout, [SP-D37](#SP-D37)):
  - `shared`: every top-level agent-dir entry named in the `oh-omp` 0.15.3 linux-x64 binary's text
    (read 2026-11-06, never run), including its SQLite stores (`agent.db`, `history.db`,
    `models.db`, `tool-results.db`, `concept-graph.db` — `bun:sqlite` 3.53.0 creates target files
    through dangling links and places `-wal`/`-shm` beside the target) and no `*.lock`.
  - Shares `PI_CODING_AGENT_DIR` with `pi`, disambiguated per launcher via `YOLO_SESSION_HOMES`
    ([SP-D36](#SP-D36)).
- **`packs/codex/pack.toml`** (`dir = ".codex"`, `env = "CODEX_HOME"`, nested layout,
  [SP-D40](#SP-D40), [SP-D41](#SP-D41)):
  - Audited against `openai/codex` tag `rust-v0.172.0`
    (`3d86e43b075adeba2193ec5c22ac92f55afd82e6`, read 2026-12-02, never run): codex never
    enumerates top-level entries of `CODEX_HOME`, so `.yolo-sessions` is ignored.
  - `shared`: codex's top-level auth, MCP credentials, lock directories (`mcp-oauth-locks/`,
    `thread-writer-locks/`), packages, SQLite stores, and state directories — excluding rendered
    surfaces (`config.toml`, `yolo-model-list.json`, `yolo-model-menu.json`, `AGENTS.md`,
    `skills/`), top-level `*.lock` files (`session_index.jsonl.lock`, `.sqlite-maintenance.lock`,
    [SP-D10](#SP-D10)), and `.yolo-sessions` ([SP-D40](#SP-D40)).
  - Model menu: `yolo internal model-menu` receives `--session-home=<dir>=<variable>` from the
    launcher so list and menu paths under `.codex` resolve under `CODEX_HOME` ([SP-D39](#SP-D39)).
  - At the host, if the user's environment already sets `CODEX_HOME`, [SP-D5](#SP-D5) gives codex
    no session home.

<a id="undeclared-agents-and-limits"></a>

### What this does not cover

- **Undeclared agent packs ([SP-D38](#SP-D38)).** Their profile-dependent files remain last-writer
  until each pack's named unlock is measured:
  - **Claude** (`CLAUDE_CONFIG_DIR`): the variable also moves `~/.claude.json` (login and project
    state at the home root) into the directory, and `~/.claude` is the state root. Unlock: measure
    how Claude Code writes `.claude.json` under `CLAUDE_CONFIG_DIR`, then decide state layout and
    shared names.
  - **Copilot**: its relocation variable and writers are unmeasured, and `~/.copilot` is the state
    root. Unlock: measure both offline, as done for `pi`, `omp`, and `codex`.
  - **opencode**: the pack declares no state dir, and `OPENCODE_CONFIG_DIR` adds a config directory
    rather than relocating `~/.config/opencode`. Unlock: a true relocation variable in opencode.
- **`~/.config/mcp/mcp.json`**: the cross-tool MCP file lies outside `~/.pi/agent` and stays
  last-writer (it varies by profile only through an MCP server's `requires_env`).
- **Already-serving wire-bridge routes**: stay owned by their first entry
  ([`wire-bridge.md`](wire-bridge.md)); session homes isolate config, not traffic.
- **Credential confidentiality between sessions**: a snapshot is readable by the jail's uid, like
  the shared agent env files
  ([OQ-ES5](../design/credential-sources-separation.md#10-decision-ledger)).

## Mac verification checks

Manual verification procedure for `seatbelt-self` / `macos-user` on a real Mac, run in a throwaway
workspace whose config selects both `pi` and `omp` (no agent session started, no model calls):

1. **Bindings reach the native command environment:**
   ```sh
   yolo -- bash -lc 'printf "%s\n" "$YOLO_SESSION_HOMES"'
   ```
   Expected: two tab-separated lines (`oh-omp` and `pi`, in pack declaration order), with third
   fields under `~/.yolo-native-sessions/<workspace hash>/<16-hex id>/` (`…/.oh-omp/agent` and
   `…/.pi/agent`), and a fresh 16-hex id on a second launch.
2. **Each launcher binds `PI_CODING_AGENT_DIR` to its own pack's home:**
   ```sh
   yolo -- bash -lc 'bash -x "$HOME/.yolo/bin/launch/oh-omp" --version 2>&1 | grep PI_CODING_AGENT_DIR='
   ```
   Expected: `export PI_CODING_AGENT_DIR=…/.oh-omp/agent` matching check 1's `oh-omp` line (and
   `…/.pi/agent` for `launch/pi`).
3. **`omp`'s home renders its own files and links its login store:**
   ```sh
   yolo -- bash -lc 'ls -l "$(printf "%s\n" "$YOLO_SESSION_HOMES" | awk -F "\t" "\$1==\"oh-omp\"{print \$3}")"'
   ```
   Expected: `models.yml` and `config.yml` are regular files, `agent.db` links to
   `~/.oh-omp/agent/agent.db`, and `pi`'s home has neither `models.yml` nor `config.yml`.

*Measured 2026-11-07 at `4b26d1dfc` under `seatbelt-self` on the owner's Mac:* all three passed
(check 1 listed `pi` before `oh-omp`, matching pack declaration order in `sessionHomeBindings`).

## Why it's this way

### Alternatives rejected

| Alternative | Why rejected |
| :--- | :--- |
| Hand selection per process (`launch_selection` argv, list files by env var) in the jail launcher | Insufficient: moves the parent's model, not the `subagents` block that stock pi-subagents re-reads from `settings.json`. |
| `launch_computed` per session in the jail | Requires a flag stock pi-subagents does not register; [MM-D42](../design/model-lists-and-pickers.md#MM-D42) forbids depending on a custom pi fork. |
| Strip `subagents` and selection from the shared file in jails | Breaks profile `subagents` declarations in every jail ([OQ-SP1](#OQ-SP1)). |
| A settings overlay file read by env var | Stock pi has no `--settings` flag or settings variable; `PI_CODING_AGENT_DIR` is the only lever. |
| Per-session mount namespaces binding over `~/.pi/agent` | `podman exec` cannot give an exec its own mount namespace, and nested `unshare` requires privileges a jail does not have. |
| Refuse an attach whose profile differs from a running session's | Forbids concurrent multi-profile work, and core cannot tell which command an attach runs ([SP-P5](#SP-P5)). |
| Detect the attach's command and skip unrelated agents | Defeated by `yolo -- bash` followed by `pi` ([SP-P5](#SP-P5)). |

<a id="decision-ledger"></a>

### Decision ledger

Owner rulings (with quoted words) and implementation decisions preserved from
`docs/design/per-session-profiles.md`. `Built` names the commit that landed each decision.

| ID | Decision | Date | Section | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-SP1"></a>[`OQ-SP1`](#OQ-SP1) | **Owner ruling:** Each pi session gets its own config dir (`PI_CODING_AGENT_DIR`), its profile-dependent files rendered there and everything else linked to the shared copy. *"Yes, this sounds like the right solution."* Moves the dir stock pi already reads and rewrites no shared settings | 2026-10-18 | [Entry snapshots and session homes](#entry-snapshots-and-session-homes) | `83f3be77e` |
| <a id="OQ-SP2"></a>[`OQ-SP2`](#OQ-SP2) | **Owner ruling:** A pi setting saved in one session (a `pi install`, a theme, a default model) is captured into the shared layer and reaches sessions entered later; running sessions keep their own copy. *"Yes, it would be nice if this is possible."* | 2026-10-18 | [Capture from session homes](#capture-from-session-homes) | `dd60df26d` |
| <a id="OQ-SP3"></a>[`OQ-SP3`](#OQ-SP3) | **Owner ruling:** An attach with no `-p` uses the configured `profile`, unchanged. *"We're not changing anything about how profiles are selected."* | 2026-10-18 | [An entry, in order](#an-entry-in-order) | yes (unchanged) |
| <a id="OQ-SP4"></a>[`OQ-SP4`](#OQ-SP4) | **Owner ruling:** Under `host_management: own`, `yolo host -p` gives pi a per-launch session home: links to the user's real `~/.pi/agent` shared state, profile-dependent files rendered in a throwaway dir, `PI_CODING_AGENT_DIR` exported to that launch only, user's own files untouched; removed when the launch ends, reaped later if it dies. *"If we can use these throwaway things on the host to make the host also act similarly, that would be great ... So then, yes."* *"The principle should always be parity. It doesn't matter if I do or do not use it. Somebody else may or may not use it, and we need parity here."* | 2026-10-18 | [Host launches](#host-launches-yolo-host) | `bc70acb54` |
| <a id="OQ-SP5"></a>[`OQ-SP5`](#OQ-SP5) | **Owner ruling:** A pi setting saved in an owned host session is captured by the normal host managed-config capture machinery into the standard capture overlay, so later managed renders receive user edits. Existing capture and surface/layer precedence distinguish user edits from computed or managed values; those values are regenerated. No wholesale generated-file copy or native host settings-file writeback | 2026-10-19 | [Host launches](#host-launches-yolo-host) | `a81e048f2` |
| <a id="SP-R1"></a>SP-R1 | **Owner ruling:** A host command launch requires `host_management: own`; under `none` or unset, yolo gives no host launch assistance. *"Let's just get rid of it. If you are on none, then you just get none of this."* Separate config and inspection verbs remain outside this host-command-launch ruling | 2026-10-19 | [Host launches](#host-launches-yolo-host) | `0f930c32c` |
| <a id="SP-D1"></a>SP-D1 | The key is `YOLO_SESSION_ID`, inherited by every descendant; no new id | 2026-10-18 | [An entry, in order](#an-entry-in-order) | `6bbb48f15` |
| <a id="SP-D2"></a>SP-D2 | A session pass renders surfaces inside a declared directory only into its session home; the shared copies are the jail boot's alone | 2026-10-18 | [Who writes what](#who-writes-what) | `83f3be77e` |
| <a id="SP-D3"></a>SP-D3 | Link every entry present plus every declared shared name; never copy; strays are kept and named | 2026-10-18 | [What a session home holds](#what-a-session-home-holds) | `83f3be77e` |
| <a id="SP-D4"></a>SP-D4 | The relocation variable is exported into the session's environment by the pass, not by a launcher, so children and typed commands inherit it | 2026-10-18 | [An entry, in order](#an-entry-in-order) | `83f3be77e` |
| <a id="SP-D5"></a>SP-D5 | A user's own value of the variable wins; one line says the session has no session home | 2026-10-18 | [Layouts, lifetime, overrides, and failure](#layouts-lifetime-overrides-and-failure) | `83f3be77e` |
| <a id="SP-D6"></a>SP-D6 | A session home that cannot be made refuses the session; no fallback to the shared dir | 2026-10-18 | [Layouts, lifetime, overrides, and failure](#layouts-lifetime-overrides-and-failure) | `83f3be77e` |
| <a id="SP-D7"></a>SP-D7 | Retained until the jail is known gone, in the pack's own state beside the declared dir (sibling layout); captured and deleted by the next fresh boot | 2026-10-18 | [Layouts, lifetime, overrides, and failure](#layouts-lifetime-overrides-and-failure) | `6bbb48f15` |
| <a id="SP-D8"></a>SP-D8 | An older jail keeps last-writer behavior; the attach prints one line naming `yolo stop` and a fresh launch | 2026-10-18 | [Layouts, lifetime, overrides, and failure](#layouts-lifetime-overrides-and-failure) | `6bbb48f15` |
| <a id="SP-D9"></a>SP-D9 | yolo's pi extensions resolve their files under `PI_CODING_AGENT_DIR` | 2026-10-18 | [Shipped pack declarations](#declared-packs) | `d40f68ced` |
| <a id="SP-D10"></a>SP-D10 | No `*.lock` name is linked: pi's `proper-lockfile` locks `<path>.lock` by `mkdir`, and a linked lock reads as held forever. Two sessions in one jail then no longer serialize `auth.json` writes through pi's lock, as two jails on one machine do not (measured in stock pi 1.0.1, 2026-10-18) | 2026-10-18 | [What a session home holds](#what-a-session-home-holds) | `83f3be77e` |
| <a id="SP-D11"></a>SP-D11 | A read-modify-write surface in a declared directory is seeded from the shared file's bytes before its session render; pi declares none | 2026-10-18 | [An entry, in order](#an-entry-in-order) | `83f3be77e` |
| <a id="SP-D12"></a>SP-D12 | The snapshot lives at `~/.config/yolo-agent-env/sessions/<id>/` (the already-bound agent-env directory, no new mount), is published by rename, and an entry whose snapshot cannot be written is refused | 2026-10-18 | [An entry, in order](#an-entry-in-order) | `6bbb48f15` |
| <a id="SP-D13"></a>SP-D13 | The declaration is a top-level `session_homes` list (directory, variable, shared names, `prefer` links), so an older yolo reading a newer pack ignores it instead of skipping the pack's program | 2026-10-18 | [`pack-system.md`](pack-system.md#session-homes) | `83f3be77e` |
| <a id="SP-D14"></a>SP-D14 | A session render keeps its own baseline sidecars (last render, selection, provenance, insert record) under `.yolo/prism/sessions/<id>/`; the overlay and list capture stay shared, which is what capture writes | 2026-10-18 | [An entry, in order](#an-entry-in-order) | `83f3be77e` |
| <a id="SP-D15"></a>SP-D15 | The jail's boot keeps a leftover session home that holds a stray, with its sidecars, instead of deleting it, so nothing is lost | 2026-10-18 | [Capture from session homes](#capture-from-session-homes) | `dd60df26d` |
| <a id="SP-D16"></a>SP-D16 | Before a session's first render its baseline is seeded from the shared copy's last render, so the shared overlay folds in whole | 2026-10-18 | [Capture from session homes](#capture-from-session-homes) | `83f3be77e` |
| <a id="SP-D17"></a>SP-D17 | Leftover homes are removed only by the hold jail's own boot (pid 1), never by a session pass | 2026-10-18 | [Capture from session homes](#capture-from-session-homes) | `dd60df26d` |
| <a id="SP-D18"></a>SP-D18 | Capture skips a home with no baseline for a surface, which would otherwise read that session's profile values as edits | 2026-10-18 | [Capture from session homes](#capture-from-session-homes) | `dd60df26d` |
| <a id="SP-D19"></a>SP-D19 | SP-D2 holds when a session gets no home too (SP-D5, SP-D6): the pass renders nothing into the declared directory | 2026-10-18 | [Layouts, lifetime, overrides, and failure](#layouts-lifetime-overrides-and-failure) | `83f3be77e` |
| <a id="SP-D20"></a>SP-D20 | Capture and the render lock run on every container pass whenever a selected pack declares a session home | 2026-10-18 | [Capture from session homes](#capture-from-session-homes) | `dd60df26d` |
| <a id="SP-D21"></a>SP-D21 | At the host each launch's home is `<state dir>/host-session-homes/<pack>-<random>/`, with a `.lease` and a scratch home whose declared directory is the session home, so every render bookkeeping byte lands in the throwaway directory | 2026-10-18 | [Host launches](#host-launches-yolo-host) | `bc70acb54` |
| <a id="SP-D22"></a>SP-D22 | Superseded by [SP-R1](#SP-R1): under `host_management: own`, the host session render runs as `own` into the scratch home, seeded with the real files and its capture sidecars; under `none` or unset there is no host command launch or session home | 2026-10-18 | [Host launches](#host-launches-yolo-host) | `bc70acb54` |
| <a id="SP-D23"></a>SP-D23 | Under `host_management: own`, the host's inputs are `yolo host apply`'s, with the launch's own selection for its agent when a `-p` was typed | 2026-10-18 | [Host launches](#host-launches-yolo-host) | `bc70acb54` |
| <a id="SP-D24"></a>SP-D24 | Under `host_management: own`, every host launch reaps homes whose lease nobody holds; `yolo prune` runs the same sweep. [OQ-SP5](#OQ-SP5) captures through the host managed-config path before removal | 2026-10-18 | [Host launches](#host-launches-yolo-host) | `bc70acb54` |
| <a id="SP-D25"></a>SP-D25 | Inside a jail, `yolo host` makes no session home | 2026-10-18 | [Host launches](#host-launches-yolo-host) | `bc70acb54` |
| <a id="SP-D26"></a>SP-D26 | A host render that refuses a surface refuses the launch (SP-D6), never a silent fallback to the seeded copy | 2026-10-18 | [Host launches](#host-launches-yolo-host) | `bc70acb54` |
| <a id="SP-D27"></a>SP-D27 | Under `host_management: own` every host launch of a declaring pack gets a home, `-p` or not; the existing `-p` argv selection is still handed | 2026-10-18 | [Host launches](#host-launches-yolo-host) | `bc70acb54` |
| <a id="SP-D28"></a>SP-D28 | Each host home gets one disclosure line, since a launch has no quiet mode | 2026-10-18 | [Host launches](#host-launches-yolo-host) | `bc70acb54` |
| <a id="SP-D29"></a>SP-D29 | The host's SP-D5 check reads the child's composed environment (the shell plus `env_sources`) | 2026-10-18 | [Host launches](#host-launches-yolo-host) | `bc70acb54` |
| <a id="SP-D30"></a>SP-D30 | Superseded by [SP-R1](#SP-R1): originally allowed `-p` host session homes under `host_management: none` | 2026-10-18 | [Host launches](#host-launches-yolo-host) | `1964fad2b` |
| <a id="SP-D31"></a>SP-D31 | A rendered file in a subdirectory of the declared directory makes only the directories on its path real; every other entry of each is still linked (measured in a nested jail: a pack's `extensions/subagent/config.json` had hidden every extension) | 2026-10-18 | [What a session home holds](#what-a-session-home-holds) | `30ff8484e` |
| <a id="SP-D32"></a>SP-D32 | A capture of another session's home takes only that file's edits against its baseline, never the capturing pass's selection, whose clears had deleted a model the user saved | 2026-10-18 | [Capture from session homes](#capture-from-session-homes) | `54b97baed` |
| <a id="SP-D33"></a>SP-D33 | A seeded session baseline is marked until the session's own render replaces it, and capture skips a marked home | 2026-10-18 | [Capture from session homes](#capture-from-session-homes) | `54b97baed` |
| <a id="SP-D34"></a>SP-D34 | A `*.lock` in a session home is the program's own lock, never a stray | 2026-10-18 | [What a session home holds](#what-a-session-home-holds) | `54b97baed` |
| <a id="SP-D35"></a>SP-D35 | The jail's own boot keeps a leftover home whose file it could not capture | 2026-10-18 | [Capture from session homes](#capture-from-session-homes) | `54b97baed` |
| <a id="SP-D36"></a>SP-D36 | **Session-home bindings.** When two selected packs declare one variable, each still gets its own home. The pass exports `YOLO_SESSION_HOMES` (`<program>\t<variable>\t<home>` per program), `macos-user` forwards it, and every agent launcher binds its own program's lines before sourcing its agent env file (which still wins). The host keeps one home per variable (the launched program's pack's, else the first in pack order) and names each dropped declaration in one line | 2026-11-06 | [Layouts, lifetime, overrides, and failure](#layouts-lifetime-overrides-and-failure) | `839c23f6f` |
| <a id="SP-D37"></a>SP-D37 | `omp` declares `.oh-omp/agent` on `PI_CODING_AGENT_DIR`. Shared names are every agent-dir entry named in the `oh-omp` 0.15.3 linux-x64 binary's text (read 2026-11-06, never run), with no lock; SQLite stores are linked (measured with `bun:sqlite` 3.53.0) | 2026-11-06 | [Declared packs](#declared-packs) | `839c23f6f` |
| <a id="SP-D38"></a>SP-D38 | Claude, Copilot, and opencode remain undeclared until their measured unlocks (`codex` moved to [SP-D41](#SP-D41)) | 2026-11-06 | [What this does not cover](#what-this-does-not-cover) | yes (no declaration) |
| <a id="SP-D39"></a>SP-D39 | **Model menu follows session homes.** `ModelMenu.SessionHomes` carries the pack's declarations; the launcher passes `--session-home=<dir>=<variable>` to `yolo internal model-menu`, resolving list and menu paths under the variable when set | 2026-11-12 | [Declared packs](#declared-packs) | `5c6248461` |
| <a id="SP-D40"></a><a id="OQ-SP6"></a>SP-D40 ([OQ-SP6](#OQ-SP6)) | *Designer decision (reversible by the owner).* **Allow a declared directory equal to a pack's `state` dir, nesting container session homes at `<dir>/.yolo-sessions/<id>/<base(dir)>` (e.g. `~/.codex/.yolo-sessions/<id>/.codex`).** Strictly-under declarations keep sibling layout ([SP-D7](#SP-D7)); no new manifest field ([SP-D13](#SP-D13)). `.yolo-sessions` is excluded from linking, stray detection, and repatriation, and refused in `shared`/`prefer`. `macos-user` and `yolo host` already store homes outside the declared dir | 2026-12-02 | [Layouts, lifetime, overrides, and failure](#layouts-lifetime-overrides-and-failure) | `8dd3c2133` |
| <a id="SP-D41"></a>SP-D41 | **`codex` declares `.codex` on `CODEX_HOME` (nested layout, [SP-D40](#SP-D40)).** Audited against `openai/codex` `rust-v0.172.0` (`3d86e43b075adeba2193ec5c22ac92f55afd82e6`, read 2026-12-02, never run): unknown top-level entries are ignored; shared names exclude rendered surfaces, top-level `*.lock` files ([SP-D10](#SP-D10)), and `.yolo-sessions` ([SP-D40](#SP-D40)) | 2026-12-02 | [Declared packs](#declared-packs), [`packs/codex/pack.toml`](../../packs/codex/pack.toml) | `8dd3c2133` |
