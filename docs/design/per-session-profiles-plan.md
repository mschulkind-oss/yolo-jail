---
title: "Per-session profiles: implementation plan"
date: 2026-10-18
status: accepted
stage: DECIDED
planning-actions: none
next: "Task 8: allow state-root session_homes with nested .yolo-sessions layout (SP-D40); then Task 9: audit codex's CODEX_HOME handling (without running it) and declare codex's session_homes"
depends-on: [per-session-profiles.md]
tags: [plan, profiles, attach, sessions, pi, codex]
summary: "Tree-grounded implementation handoff for per-session-profiles.md: Tasks 1-7 and step 4 (macos-user id, omp bindings, model-menu session homes) are built on main; Tasks 8-9 build SP-D40 (nested container session homes for state-root declarations) and codex's session_homes declaration."
---

# Per-session profiles: implementation plan

**Design stamped at:** dac9785176148444ca082814f34d80926277faa6

**Status:** 2026-12-02. Grounded against `20d110fbe`. Tasks 1–7 (`6bbb48f15`, `83f3be77e`,
`d40f68ced`, `dd60df26d`, `bc70acb54`, `0f930c32c`, `a81e048f2`) and step 4's macos-user id
(`29e298ca5`), omp declaration and session-home bindings (`839c23f6f`,
[SP-D36](per-session-profiles.md#SP-D36), [SP-D37](per-session-profiles.md#SP-D37)), and
model-menu session-home resolution (`5c6248461`, [SP-D39](per-session-profiles.md#SP-D39)) are
built on `main`. Tasks 8–9 remain unbuilt: [SP-D40](per-session-profiles.md#SP-D40) (nested
container session homes for state-root declarations) and codex's `session_homes` unlock.
**Design:** [`per-session-profiles.md`](per-session-profiles.md) (all filed rulings settled;
[OQ-SP6](per-session-profiles.md#OQ-SP6) settled as designer decision
[SP-D40](per-session-profiles.md#SP-D40)).

Precedence: the design wins on behavior, the tree wins on fact (cosmetic drift only: follow the
tree and say so in the report), this file is advice and the first thing to be wrong. **Stop and
report, do not commit** when: a test does not fail the way the task predicts; a file the task names
is dirty with someone else's work; a symbol named here is gone; the fix needs a file outside the
task's fence; a gate fails outside the task's scope.

## Terms (from the design, do not re-open)

- **Session id**: `YOLO_SESSION_ID` (`entrypoint.SessionIDEnv`), minted per exec by the host, 32
  lowercase hex characters, inherited by every descendant.
- **Entry snapshot**: one immutable directory per session id holding that entry's env files: the
  shared `yolo-user-env.sh`, `<agent>.sh`, `<agent>.<file>` and `provider-keys/<agent>.sh`.
- **Session home**: a per-session copy of the one directory a pack's program reads its config from:
  that session's render of the pack's surfaces in the directory, plus symbolic links to everything
  else in the shared directory.
- **Session-home declaration**: the pack's statement of the directory, the relocation variable and
  the shared names. Core reads it generically; core never names an agent.
- **Stray** (coined in the design): an entry in a session home that is neither a link yolo made nor
  a file yolo rendered.

## Measurements behind the shared list (2026-10-18, offline, no model calls)

Read from stock pi 1.0.1 (`@earendil-works/pi-coding-agent/dist`) and pi-subagents' source:

| Name | Writer | By rename? | Consequence |
| :--- | :--- | :--- | :--- |
| `auth.json` | `core/auth-storage.js` `withLock`: `writeFileSync` in place under `proper-lockfile` | no | link works; `ensureFileExists` uses `existsSync`, so a dangling link is written through and creates the shared file |
| `models-store.json` | `core/models-store.js`, the same `FileAuthStorageBackend` | no | link works |
| `mcp-auth.json` | `extensions/mcp/oauth.js`, the same backend | no | link works |
| `settings.json` | `core/settings-manager.js` in place under a lock | no | rendered per session |
| `mcp.json` | `extensions/mcp/config.js` `editMcpServers`, in place | no | rendered per session |
| `trust.json` | `core/trust-manager.js`, in place | no | link (shared name) |
| `sessions/` | `core/session-manager.js` appends inside | inside only | link the directory |
| `bin/`, `tools/` | `utils/tools-manager.js` renames inside `bin/` | inside only | link the directory |
| `npm/`, `git/` | package manager, inside | inside only | link the directory |
| `run-history.jsonl` | pi-subagents `run-history.ts`, `writeFileSync` in place | no | link (shared name) |
| `agents/` | pi-subagents reads `<agentDir>/agents` and **no longer** `~/.agents` once `PI_CODING_AGENT_DIR` is set (`agents.ts`, `userDir = process.env.PI_CODING_AGENT_DIR ? userDirOld : …`) | — | link `agents` to `~/.agents` when it exists, else to the shared `agents/` |
| legacy migrations | `migrations.js` renames `oauth.json`, `commands/`, top-level `*.jsonl`, `tools/{fd,rg}` | yes, legacy names only | each acts on a link that points into the shared dir; harmless |

**Lock files are per path.** `proper-lockfile` with `realpath: false` locks `<path>.lock` by
`mkdir`, so a session home's `auth.json.lock` is its own; a linked lock would read as held forever
(`mkdir` on a dangling link is `EEXIST`, `stat` is `ENOENT`, and it retries as locked). So two
sessions in one jail no longer serialize `auth.json` writes through pi's lock, exactly as two jails
on one machine do not today. Ledgered as SP-D10; never link a `*.lock` name.

## Map (remaining unbuilt tasks)

| Path | Change | Task |
| :--- | :--- | :--- |
| `internal/packdecl/sessionhome.go`, `internal/packdecl/sessionhome_test.go` | allow `dir` equal to a `state` dir (`atOrUnderAny`), add nested-layout helper (true iff `dir` equals a `state` dir and is not strictly under another), refuse `.yolo-sessions` in `SessionHomeNameProblem` | 8 |
| `internal/sessionhome/sessionhome.go`, `internal/sessionhome/sessionhome_test.go` | add nested root/home helpers (`<dir>/.yolo-sessions/<id>/<base(dir)>`), ensure `.yolo-sessions` is skipped in `targets`/`Build`/`Strays` and never moved by `Fate`/`Repatriate` | 8 |
| `internal/entrypoint/sessionhome.go`, `internal/entrypoint/sessioncapture.go`, `internal/entrypoint/sessionhome_test.go`, `internal/entrypoint/sessioncapture_test.go` | wire `sessionDecl.nested` in `declaredSessionHomes`, `d.root()`, `d.home(id)`, and fix `sessionHomeRefusal` to use `pl.root()` instead of `sessionhome.SessionsRoot(pl.spec.Shared)`; pin nested multi-session isolation, capture, and pid1 leftover reaping | 8 |
| `docs/reference/pack-system.md`, `docs/design/per-session-profiles.md` | document state-root nested layout and `.yolo-sessions` exclusion in `pack-system.md`; mark SP-D40 built in `per-session-profiles.md` | 8 |
| `packs/codex/pack.toml`, `internal/packdecl/sessionhome_test.go`, `docs/design/per-session-profiles.md` | declare `session_homes` for codex after source audit (unknown top-level entry + shared names list without running codex), pin in `sessionhome_test.go`, update design §7/§9/ledger | 9 |

## Reuse before you write

- `packdecl.SessionHomeNameProblem` (`internal/packdecl/sessionhome.go:97`) is already called by
  `validateSessionHomes`, `sessionhome.Spec.targets`, `sessionhome.Build` (merged dirs), and
  `sessionhome.Strays` (top-level and merged dirs). Refusing `bare == ".yolo-sessions"` there
  closes declaration validation, link building, and stray detection in one chokepoint; also guard
  `Fate`/`Repatriate` in `internal/sessionhome/sessionhome.go` directly so a caller passing
  `.yolo-sessions` cannot move it.
- `sessionDecl.root()` and `sessionDecl.home(id)` (`internal/entrypoint/sessionhome.go:157-171`)
  are already the single dispatch points used by `prepareSessionHomes`, `findSessionHomes`, and
  leftover reaping in `sessioncapture.go`. Only `sessionHomeRefusal` (`sessionhome.go:404`)
  bypasses them by calling `sessionhome.SessionsRoot(pl.spec.Shared)` directly — switch it to
  `pl.root()`.
- `macos-user` (`nativehome.Root`) and `yolo host` (`host-session-homes`) already store session
  homes outside the declared directory and need no layout change; keep `d.nativeRoot != ""`
  winning in `d.root()` and `d.home(id)`.
- `packs/omp/pack.toml` and `TestTheShippedOmpPackDeclaresOneSessionHome`
  (`internal/packdecl/sessionhome_test.go:97`) are the exact pattern for codex's declaration and
  provenance test.
- `packs/releasedecode_test.go` pins tolerant decoding of every shipped pack under the last
  release; `session_homes` is top-level (SP-D13), so adding it to `packs/codex/pack.toml` must keep
  that test green.

## House style that is not obvious

- Messages: headline, blank line, facts, then the commands to copy. Every stop names the next step
  (`docs/reference/happy-path-principle.md`).
- Comments in this repo explain *why* at length; a new function gets a doc comment saying what it
  is for and which ruling it serves (cite `SP-D40`).
- Tests must fail if the production call site is deleted (AGENTS.md). Drive `Decode`,
  `sessionhome.Build`/`Strays`/`Repatriate`, `runBootSteps`/`prepareSessionHomes`, and
  `beginSessionCapture`/`ConfigurePackSurfaces`, not only new helpers.
- `just format` before each commit; stage by path (`git add -- <paths>`); never `--no-verify`.

## Traps

- **Prism sidecars are keyed by agent and surface name only** (`render/target.go`), not by home.
  Baseline sidecars (last render, selection record, provenance, insert record) live in
  `.yolo/prism/sessions/<id>/`; the overlay and list capture stay shared (SP-D14).
- **Rmw surfaces read the existing file as their base.** If a declared directory holds an rmw
  surface, it is seeded from the shared file's bytes before the render (SP-D11).
- **`DecodeTolerant` ignores an unknown top-level key** but skips a whole contribution for an
  unknown field inside it: `session_homes` stays top-level with no new manifest field (SP-D13,
  SP-D40).
- **Symlink loop in nested layout (SP-D40).** When `s.Home` is `<shared>/.yolo-sessions/<id>/<base>`,
  `os.ReadDir(s.Shared)` sees `.yolo-sessions` inside `s.Shared`. If `.yolo-sessions` is not
  excluded before linking, `Build` creates `<home>/.yolo-sessions -> <shared>/.yolo-sessions`,
  creating a recursive symlink loop. Pin this explicitly in `internal/sessionhome/sessionhome_test.go`
  and `internal/entrypoint/sessionhome_test.go`.
- **`sessionHomeRefusal` hardcoded sibling root.** `internal/entrypoint/sessionhome.go:404` calls
  `sessionhome.SessionsRoot(pl.spec.Shared)` instead of `pl.root()`. On a nested declaration, the
  error would point the user at `~/.yolo-sessions` instead of `~/.codex/.yolo-sessions`. Fix it to
  use `pl.root()`.
- **Existing test asserts state-root refusal.** `internal/packdecl/sessionhome_test.go:46` currently
  contains `{"dir equal to the state dir", ..., "session_homes[0].dir: \".tool\" is not under"}`.
  SP-D40 intentionally reverses that case: rewrite it to assert acceptance and nested classification.
- **Never run codex during Task 9.** Automated tests and design audits must never start `codex`
  interactively or make API calls. Verify `CODEX_HOME` behavior and shared names by reading codex's
  source or binary strings only, as SP-D37 did for `oh-omp`.
- **Host `CODEX_HOME` caveat (§7).** At `yolo host`, if the user's environment already sets
  `CODEX_HOME`, SP-D5 gives it no home; `packs/codex/pack.toml` also marks `model-list` with
  `notAtHost` and uses `launch_selection` flags for `yolo host -p`. Keep host tests green.

## Completed (built on HEAD)

- <a id="task-1--entry-snapshots-environment-half-independent"></a>**Task 1 — entry snapshots, environment half (`6bbb48f15`):** `deliverChannel` writes `~/.config/yolo-agent-env/sessions/<id>/` atomically by rename alongside H1–H3 (SP-D12); `session-homes` contract tag and SP-D8 older-jail warning; entrypoint hydration, agent launchers, and `.bashrc` source the session snapshot first.
- <a id="task-2--session-home-declaration-render-and-link-pass-pis-declaration-independent"></a>**Task 2 — session-home declaration, render-and-link pass, pi's declaration (`83f3be77e`, `30ff8484e`):** top-level `session_homes` in `internal/packdecl/sessionhome.go` (SP-D13); generic link builder in `internal/sessionhome` with merged directories for nested rendered files (SP-D31); `prepare_session_homes` boot step, `render.Session` redirects and per-session baseline sidecars (SP-D14, SP-D16), prelaunch refresh resolution, and `packs/pi`'s declaration.
- **Task 3 — pi extensions under `PI_CODING_AGENT_DIR` (`d40f68ced`):** `yolo-model-lists.js` and `yolo-openai-auth.js` resolve list files under `PI_CODING_AGENT_DIR` (SP-D9).
- **Task 4 — capture from session homes (`dd60df26d`, `54b97baed`):** container render passes capture edits from other session homes into the shared overlay under the render lock (OQ-SP2, SP-D32..D35); pid1 fresh boot captures and deletes leftover homes while preserving homes with uncapturable files or strays (SP-D15, SP-D17).
- **Task 5 — `yolo host` per-launch session home (`bc70acb54`, `1964fad2b`):** throwaway per-launch homes under `<state>/host-session-homes/` with cross-exec leases and reaping in `yolo host` and `yolo prune` (OQ-SP4, SP-D21..D30).
- **Task 6 — integration and docs (`dd60df26d`..`a81e048f2`):** `integration/sessionhome_test.go` and reference updates in `pack-system.md` and `composed-file-permissions.md`.
- **Task 7 — host ownership boundary and owned session-home capture (`0f930c32c`, `a81e048f2`):** `host_management: own` gate for all host command-launch spellings (SP-R1), and normal host managed-config capture for resident and reaped owned session homes (OQ-SP5).
- **Step 4 partial (`29e298ca5`, `839c23f6f`, `5c6248461`):** macos-user per-launch session id (`macos-user-session-profiles.md`), `YOLO_SESSION_HOMES` bindings (SP-D36), `packs/omp` declaration (SP-D37), and model-menu session-home resolution (`--session-home=<dir>=<variable>`, SP-D39).

## Tasks

Tasks 1–7 and step 4's pi/omp/macos-user/model-menu slices are already built on `main` (summarized
above). Only the remaining unbuilt tasks (`8`–`9`) follow.

### Task 8: Support state-root session_homes with nested .yolo-sessions layout (SP-D40)

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 60s ./internal/packdecl ./internal/sessionhome ./internal/entrypoint`
- **Criteria:**
  - **c1:** `internal/packdecl/sessionhome.go` accepts `session_homes[i].dir` equal to one of the pack's `state` dirs (in addition to strictly under one), provides a helper reporting whether a declaration uses the nested layout (true iff `dir` equals a `state` dir of the pack and is not strictly under any other `state` dir of that pack, per [SP-D40](per-session-profiles.md#SP-D40)), and `SessionHomeNameProblem` refuses `.yolo-sessions` (with or without trailing `/`) in `shared` and `prefer`.
  - **c2:** `internal/sessionhome/sessionhome.go` supports nested container roots (`<dir>/.yolo-sessions/<id>/<base(dir)>`) alongside the sibling layout (`<parent(dir)>/.yolo-sessions/<id>/<base(dir)>`), never links `.yolo-sessions` into a session home (no symlink loop), never reports `.yolo-sessions` in `Strays`, and never moves `.yolo-sessions` in `Fate`/`Repatriate`.
  - **c3:** `internal/entrypoint/sessionhome.go` and `internal/entrypoint/sessioncapture.go` resolve container homes, capture discovery, leftover reaping, and `sessionHomeRefusal` (`pl.root()`, not hardcoded `sessionhome.SessionsRoot`) using the nested root when `d.nested` is true, leaving sibling, macos-user native, and `yolo host` layouts unchanged.
  - **c4:** Caller-driven unit tests in `internal/packdecl/sessionhome_test.go`, `internal/sessionhome/sessionhome_test.go`, `internal/entrypoint/sessionhome_test.go`, and `internal/entrypoint/sessioncapture_test.go` pin nested validation, `.yolo-sessions` exclusion/loop-freedom, multi-session isolation, capture, pid1 leftover cleanup, and refusal path accuracy; `docs/reference/pack-system.md` documents the state-root nested layout and `.yolo-sessions` exclusion, and `docs/design/per-session-profiles.md` updates SP-D40's Built column.

- **Settled (do not re-open):** [SP-D40](per-session-profiles.md#SP-D40): when a declared directory
  is strictly under any of the pack's `state` dirs, it keeps the sibling layout
  (`<parent(dir)>/.yolo-sessions/<id>/<base(dir)>`, SP-D7); when it equals a `state` dir and is not
  strictly under another, it uses the nested layout (`<dir>/.yolo-sessions/<id>/<base(dir)>`) with
  no new manifest field (SP-D13). `.yolo-sessions` is excluded from link building, stray detection,
  and repatriation, and refused as a declared `shared`/`prefer` name. macos-user and `yolo host`
  keep their existing layouts.
- **Tests first:**
  - `internal/packdecl/sessionhome_test.go`: rewrite `dir equal to the state dir` to expect zero
    problems and nested layout; add a case with both an outer state dir (`.tool`) and inner state
    dir (`.tool/sub`) where `dir = ".tool/sub"` stays sibling; add refusal cases for
    `shared: [".yolo-sessions"]`, `shared: [".yolo-sessions/"]`, and `prefer: {".yolo-sessions": "~/.x"}`.
  - `internal/sessionhome/sessionhome_test.go`: nested `SessionsRoot`/`Home` layout
    (`<dir>/.yolo-sessions/<id>/<base>`); `Build` into a nested home inside `s.Shared` creates no
    `.yolo-sessions` link in `s.Home` (no symlink loop) while linking sibling files; `Strays`
    ignores `.yolo-sessions`; `Fate`/`Repatriate` refuses to move `.yolo-sessions`.
  - `internal/entrypoint/sessionhome_test.go` and `sessioncapture_test.go`: a fixture pack with
    `state: .tool` and `session_homes: [{dir: ".tool", env: "TOOL_HOME"}]`:
    1. Session A and Session B get `<home>/.tool/.yolo-sessions/<id>/.tool`, isolated renders, no
       `.yolo-sessions` symlink inside either home, and no stray warning for `.yolo-sessions`.
    2. Session B captures user edits from Session A's nested home into the shared overlay.
    3. Pid1 fresh boot captures leftover nested homes under `<home>/.tool/.yolo-sessions/` and
       removes them (and the empty `.yolo-sessions` directory), leaving `<home>/.tool` intact.
    4. Making `<home>/.tool/.yolo-sessions` unwritable refuses the session with the nested root
       path in the error (`sessionHomeRefusal`).
  - Red: `go test -short -timeout 60s ./internal/packdecl ./internal/sessionhome ./internal/entrypoint -run 'SessionHome|Nested|Stray|Repatriate|Capture'`.
- **Gates:** `go test -short -timeout 60s ./internal/packdecl ./internal/sessionhome ./internal/entrypoint ./internal/cli ./internal/macosuser`.
- **Fences:** `internal/packdecl/sessionhome.go`, `internal/packdecl/sessionhome_test.go`,
  `internal/sessionhome/sessionhome.go`, `internal/sessionhome/sessionhome_test.go`,
  `internal/entrypoint/sessionhome.go`, `internal/entrypoint/sessioncapture.go`,
  `internal/entrypoint/sessionhome_test.go`, `internal/entrypoint/sessioncapture_test.go`,
  `docs/reference/pack-system.md`, `docs/design/per-session-profiles.md`. Do not modify
  `packs/codex/pack.toml` in this task.
- **Commit:** `feat(sessionhome): support state-root declarations with nested .yolo-sessions layout`

### Task 9: Audit codex's CODEX_HOME handling and declare codex session_homes

- **Seat:** build
- **After:** 8
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 60s ./internal/packdecl ./packs/... ./internal/entrypoint ./internal/cli`
- **Criteria:**
  - **c1:** Verify in codex's source (without running codex) that an unknown top-level directory (`.yolo-sessions`) inside `CODEX_HOME` is ignored, and inspect codex's source or binary strings (without running it, matching [SP-D37](per-session-profiles.md#SP-D37)'s method for `oh-omp`) to list every top-level file and directory codex writes under `CODEX_HOME`, excluding rendered surfaces (`config.toml`, `yolo-model-list.json`, `yolo-model-menu.json`, `AGENTS.md`, `skills/`), `*.lock` names (SP-D10), and `.yolo-sessions` (SP-D40).
  - **c2:** Add `session_homes = [{ dir = ".codex", env = "CODEX_HOME", shared = [...] }]` to `packs/codex/pack.toml` with provenance comments naming the exact codex version/tag/source inspected, including `auth.json`, `.credentials.json`, `mcp-oauth-locks/`, `packages/`, and the verified shared names from c1.
  - **c3:** Add `TestTheShippedCodexPackDeclaresOneSessionHome` in `internal/packdecl/sessionhome_test.go` pinning dir `.codex`, env `CODEX_HOME`, required shared names, no `*.lock`, and no `.yolo-sessions`; verify `packs/releasedecode_test.go`, entrypoint session-home tests, and host codex tests pass; update `docs/design/per-session-profiles.md` (§7, §9, ledger) to record codex's declaration and provenance.

- **Settled (do not re-open):** [SP-D39](per-session-profiles.md#SP-D39) (model menu already
  follows `CODEX_HOME`), [SP-D40](per-session-profiles.md#SP-D40) (nested container layout at
  `~/.codex/.yolo-sessions/<id>/.codex`), [SP-D10](per-session-profiles.md#SP-D10) (no `*.lock`
  name; link directory `mcp-oauth-locks/` so `mcp-oauth-locks/file-store.lock` guards the shared
  login), and [SP-D5](per-session-profiles.md#SP-D5) (a preset `CODEX_HOME` wins). Never run codex
  interactively or make API calls.
- **Tests first:** add `TestTheShippedCodexPackDeclaresOneSessionHome` in
  `internal/packdecl/sessionhome_test.go` (modeled on `TestTheShippedOmpPackDeclaresOneSessionHome`).
  Red: `go test -short -timeout 60s ./internal/packdecl -run TestTheShippedCodexPackDeclaresOneSessionHome`.
- **Gates:** `go test -short -timeout 60s ./internal/packdecl ./packs/... ./internal/entrypoint ./internal/cli`.
- **Fences:** `packs/codex/pack.toml`, `internal/packdecl/sessionhome_test.go`,
  `docs/design/per-session-profiles.md` (and `internal/entrypoint/` or `internal/cli/` tests only
  if an existing codex fixture needs an updated expectation for `CODEX_HOME`).
- **Commit:** `feat(codex): declare session_homes for CODEX_HOME`

## Don't

- Don't add an agent-name branch anywhere in Go; relocation variables (`PI_CODING_AGENT_DIR`,
  `CODEX_HOME`) appear only in the declaring packs, never in Go outside tests (P4).
- Don't copy a shared entry into a session home (SP-D3); don't link a `*.lock` (SP-D10) or
  `.yolo-sessions` (SP-D40).
- Don't detect the attach's command (P5): every session gets every declared home.
- Don't reap a session home or snapshot while the jail runs (SP-D7).
- Don't run codex interactively or make API calls in tests or source audits.
- Don't touch `docs/plans/roadmap.md` beyond this effort's own line.
