---
title: "Claude Code's hooks modules: moving yolo's Claude footer from a status-line command into an extension"
date: 2026-12-21
status: in-review
stage: DESIGN
next: "Rule OQ-CM4 — take step 3's human live look in a fresh jail without the statusLine default so step 4 can drop statusLine with $.ui.status as built, switch to PromptHint.tail first, or keep statusLine."
tags: [research, claude, footer, statusline, extensions, hooks-modules, plugins, packs, wire-bridge]
summary: "Claude Code 2.1.287 added hooks modules, which its changelog calls Claude Mods: a plugin runs a TypeScript or JavaScript module inside Claude and can draw a status entry under the prompt, add text to the hint line, or draw a band above the prompt. Most of yolo's Claude footer can move into one. The plugin runs `yolo internal footer` once per session for the billing route and the setup (`{yolo.setup}`), which are fixed for the process, and redraws the model and effort level from Claude's own events. That ends the process Claude starts on every refresh, should bring back the keyboard hints Claude hides whenever any status line is set (inferred from Claude's docs, not seen live), puts yolo's segment beside a user's own status line instead of being replaced by it, and lets a fix reach the host, where today's command is frozen after its first fill. The costs: a version floor (2.1.287), an early-access API that Anthropic can switch off remotely, a model id where the status line had a display name, no effort level until the first request, and a status entry Claude draws in its warning style, a ⚠ in the warning color, read from the binary and not yet seen live. It ships through the plugin route yolo already has, a plugin in the claude pack's skills folder (`packs/claude/skills/yolo/`, with `skills_tier = \"namespaced\"` in `packs/claude/pack.toml`). Step 1 (the code-running disclosure fix) landed on 2026-10-03 (`465de3b48`, plus `043f8e08b`), and step 2 (the dormant plugin, adapter tests, and offline `claude plugin validate --strict` + `claude plugin test` per CM-D3) landed on 2026-12-02 (`e3d7dec18`). OQ-CM1..OQ-CM3 are settled as designer decisions CM-D1..CM-D3 (reversible by the owner); step 4 is parked on OQ-CM4 (step 3's human live look)."
---

# Claude Code's hooks modules: moving yolo's Claude footer from a status-line command into an extension

**Status:** 2026-12-21 (researched 2026-10-03; audited at `f1e7b6617`; step 2 landed in `e3d7dec18`). Build-order step 1 (plugin disclosure fix, `465de3b48`, hooks-module launch line, `043f8e08b`) and step 2 (dormant `packs/claude/skills/yolo/` plugin, `skills_tier = "namespaced"`, adapter tests, and offline `claude plugin validate --strict` + `claude plugin test`, `e3d7dec18`) are built; step 4 is parked on step 3's human live look ([OQ-CM4](#OQ-CM4)). [OQ-CM1](#OQ-CM1)–[OQ-CM3](#OQ-CM3) are settled as designer decisions [CM-D1](#CM-D1)–[CM-D3](#CM-D3) (reversible by the owner). The maintainer asked: *"Claude Code just added
JavaScript or TypeScript extensions. I want you to explore how much of what we did for the status bar can be moved
over to extensions and improved by doing that."*

**Needs your ruling:** [OQ-CM4](#OQ-CM4) (step 3's human live look gating step 4). [CM-D1](#CM-D1)–[CM-D3](#CM-D3) remain designer decisions (2026-12-02, reversible by the owner).

How this round was done:

- **The API** was read from what Claude Code 2.1.288 ships for plugin authors: its type declarations, its reference
  note and its examples ([sources](#sources)).
- **Claude's behavior** was read from strings in the 2.1.288 binary.
- **yolo** was read at `026fca67` and re-audited at `f1e7b6617` (2026-12-02: `{yolo.notch}` → `{yolo.setup}`, `packs/claude/pack.toml` no longer setting `skills_tier = "namespaced"`, `packs/claude/skills/yolo-claude/` now present, and current file:line citations).
- **No agent session was started**, so nothing about what Claude draws on screen is measured.
- **Run here:** `claude plugin validate` and `claude plugin test` on a prototype outside the repository, `tsc`, and
  `yolo internal footer`. The renderer makes no agent or API call. The plugin test opened no network connection at
  all ([Appendix A](#appendix-a-evidence)).
- **A review round** re-ran `claude plugin validate` (plain and `--strict`, and on a copy carrying yolo's delivery
  marker), `tsc` and the renderer, and read the binary for how a status entry is drawn and which headers Claude
  sends. It did not re-run `claude plugin test`.

**Labels.** **READ**: a file in the tree. **SOURCED**: Claude Code's shipped reference, types or changelog.
**MEASURED**: I ran it here, or read the string from the binary. **INFERRED**: reasoned, not checked.
**UNMEASURED**: needs a live Claude session, which no test or agent here may start.

> **In short.** Keep the logic in Go and move the drawing into Claude. A small plugin calls the existing renderer
> once per session and draws its line as a status entry. Claude redraws the model and effort from its own events
> with no process at all. That should fix three limits of the status-line route, the hidden keyboard hints
> (INFERRED), the replace-or-be-replaced rule, and the frozen host command. It costs a version floor, some
> early-access risk, and a line Claude draws as a warning (`⚠ yolo: …` in the warning color, read from the binary).

## Terms used here

- **Footer**, **yolo segment**, **billing route**, **notch**, **wire bridge**, **adapter**: as defined in
  [agent-footer.md, *Terms used throughout*](../reference/agent-footer.md#terms-used-throughout).
- **Status-line command**: Claude's `statusLine` setting of type `command`, a shell command Claude runs and whose
  output it draws as a row of the footer ([agent-footer.md](../reference/agent-footer.md#one-renderer-one-adapter-per-agent)).
- **Hooks module**: Claude Code's own term for *"a TypeScript or JavaScript file that `hooks/hooks.json` names under
  `modules`"* in a plugin, exporting `register(on, options)` (SOURCED, reference:11-16). Claude's changelog
  announces the feature as *"Claude Mods: plugins may now modify deeper behavior"* (SOURCED, changelog:97,
  2.1.287). It is not a **command hook**, the older kind configured in `settings.json` (the API calls those
  *classic* hooks, reference:27).
- **`$`**: the engine interface every hook receives, through which a module reaches everything outside it
  (SOURCED, reference:16-24).
- **Status entry** *(coined here)*: the line a plugin pins with `$.ui.status(text)`. The API calls it *"this
  plugin's status line"* (types:2263). This doc uses another word so it is never confused with Claude's
  `statusLine` setting.
- **Skills-dir plugin**: a plugin Claude auto-loads from `~/.claude/skills/<name>/`, named `<name>@skills-dir`
  (SOURCED, reference:68; MEASURED, `claude plugin --help`). It is the route yolo's generated LSP plugin already
  takes ([lspplugin.go:17-35](../../internal/jailcontent/lspplugin.go#L17-L35)).

## 1. The Claude footer today

**What it is.** The claude pack's settings defaults set `statusLine` to `yolo internal footer` with Claude's six
provider switches, seven plain-words labels, three bridged routes and the template
`{stdin.model.display_name}{ · |stdin.effort.level} · yolo: {yolo.billing} · {yolo.setup}`
([pack.toml:153](../../packs/claude/pack.toml#L153), READ). The renderer:

- reads the setup (`YOLO_SETUP` in a launched session, `host-self` outside one) from `config.InJail()` ([footer.go:81-88](../../internal/footer/footer.go#L81-L88), [footer.go:168-169](../../internal/footer/footer.go#L168-L169));
- reads the billing route from the agent's env by three rules in order
  ([footer.go:184-224](../../internal/footer/footer.go#L184-L224));
- always exits 0 and prints nothing on failure ([footer.go:470-481](../../internal/footer/footer.go#L470-L481)).

At the host, with no tables in the env, it also reads your user config on every run
([hostfooter.go:54-115](../../internal/cli/hostfooter.go#L54-L115), READ).

**How often it runs.** Claude 2.1.288 re-runs the command when any of `tokenUsage`, `permissionMode`, `vimMode`,
`mainLoopModel`, `fastMode`, `effortValue`, `thinkingEnabled` or `prStatus` changes (MEASURED, binary strings).
The design doc read a 300 ms debounce in 2.1.282
([agent-footer.md, appendix](../reference/agent-footer.md#evidence)). So while a reply streams, a token count that keeps
changing can start the renderer up to about three times a second (INFERRED). Each run is a shell plus the
29 MB `yolo` binary, about 2.2 ms for the renderer alone in a jail and 4.8 ms at the host with a profile
selected (MEASURED there, [agent-footer.md](../reference/agent-footer.md#the-renderer)). Only the model and
effort ever change. The billing route, the switches and the notch are fixed per process
([agent-footer.md](../reference/agent-footer.md#where-the-facts-come-from-and-how-fresh-they-are)).

**Its limits:**

| Limit | Why | Where |
|---|---|---|
| Claude hides most keyboard hints (`esc to interrupt`, `? for shortcuts`) | Any `statusLine` setting does that, and no key brings them back. The one loss [DIR-FT2](../reference/agent-footer.md#DIR-FT2) could not avoid | [agent-footer.md](../reference/agent-footer.md#each-agents-adapter), [its appendix](../reference/agent-footer.md#evidence) (SOURCED there) |
| Your own `statusLine` replaces yolo's whole | The setting holds one command. To keep both, you call the renderer from your script ([OQ-FT5](../reference/agent-footer.md#OQ-FT5)) | [agent-footer.md](../reference/agent-footer.md#how-a-users-own-footer-survives) |
| The host value is frozen | `yolo host apply` fills a missing key once, then counts it as yours, so a later template or flag never arrives. A host filled before the effort level was added still shows the model alone | [prism.go:1224-1235](../../internal/entrypoint/prism.go#L1224-L1235), [prism.go:1291-1317](../../internal/entrypoint/prism.go#L1291-L1317), [agent-footer.md](../reference/agent-footer.md#the-thinking-level-next-to-the-model) |
| A process per refresh | Above | — |
| Bridged upstream and failover cannot be shown cheaply | A per-refresh read of bridge state would cost a connection on every refresh, 3–4 ms, and the bridge publishes no state yet | [agent-footer.md](../reference/agent-footer.md#where-the-facts-come-from-and-how-fresh-they-are) |

## 2. What the extension API offers

Everything here is SOURCED from the 2.1.288 types unless marked. The types file opens with *"EARLY ACCESS: this
surface may change between releases without notice"* (types:4).

### 2.1 Where a plugin can draw

| Site | What it is | Surfaces | Fit for the footer |
|---|---|---|---|
| `$.ui.status(text)` | *"Pins `text` as this plugin's status line under the prompt, beside the engine's own pinned notices"*, one per plugin (types:2263-2273). In the terminal it is a pinned, low-priority notification with the text `<plugin name>: <text>` (MEASURED, binary strings `plugin-status-${E}` and `` `${lre(e)}: ${IFe(n)}` ``). The pinned-notice block draws each entry as `⚠ <text>` in the theme's `warning` color unless the notice names a color, which `$.ui.status`'s does not, cut at the row's end (MEASURED, binary strings: `cre` draws `[qb," ",E.text]` with `color:E.color??"warning"` and `wrap:E.wrap?"wrap":"truncate"`; `qb="⚠"`). So yolo's segment would read `⚠ yolo: claude-opus-5-5 · high · Bedrock · podman-self` in the color of a warning. The same block carries the engine's own pinned warnings, such as failed transcript writes. Desktop and SDK hosts are sent a `ui_status` message, *"One status line per plugin"* (MEASURED, binary strings) | terminal; a push to the others, whose drawing is UNMEASURED | **Adopt first**, with the warning style as a known cost for the live look. It is the prototype's site |
| `PromptHint`, its `tail` prop | The hint line itself. A hook's `tail` is drawn dim at the end of Claude's own line, and *"the terminal keeps the engine's line (its pills stay live)"*. *"No other surface draws it yet"* (types:9531-9566). That line is the one a configured `statusLine` thins ([agent-footer.md, appendix](../reference/agent-footer.md#evidence)), so under a user's own `statusLine` this site may show little or nothing (INFERRED; UNMEASURED) | terminal draws; desktop raises but does not draw `tail` | **Fallback** if the live look puts the status entry somewhere poor or its warning style reads badly. It is dim, not a warning |
| `SessionMode`, its `modes` prop | The dim mode labels at the right of the prompt footer. A hook adds one label (types:9516-9529) | terminal, desktop | Rejected for the footer: one word, and `jail` is already in the segment |
| `AbovePrompt` | A band above the input *"where the engine draws nothing of its own"*, collapsible (types:9569-9620) | terminal, desktop | Not for the default footer, which would cost rows on every screen. Kept for a richer view a user opens |
| `Pane` | A framed region; the one site drawn on every surface (types:9630-9632) | all | Too heavy for a footer |

No `StatusLine` render component exists (types:8712, the full list), so a plugin cannot draw into the
`statusLine` row or remove it.

### 2.2 Events and nouns a footer needs

| Need | API | Notes |
|---|---|---|
| Run once per session | `session.start`: *"once per process for each loaded plugin, before the first prompt, then once per fresh load"*, and awaited (types:4053-4063). Its input is `cwd`, `surface`, `isInteractive` (types:10982-10997) | It carries no model |
| The model | `$.session.model()`, *"as `/model` shows it"* (types:2581-2583); `turn.step`'s `e.model`, *"as the engine resolved it for this step (the session's, a fallback's)"* (types:12639-12641); `classic.PostModelSwitch`'s `to_model`, a resolved id (types:7337-7356) | Ids, or for `$.session.model()` whatever `/model` shows, whose exact spelling is UNMEASURED. Nothing in the types carries a display name like the status line's `Opus` (MEASURED, a search of the types file) |
| The effort level | `turn.step`'s `e.effort`, *"the session's setting or the model's default, absent for a model without effort"* (types:12643-12647). Classic hooks fired inside a tool call also carry `effort.level` (types:693-701) | No event in the types names an effort change, and no getter exists (MEASURED, a search of the types file). So it is unknown before the first request. Whether `/effort` raises `config.set` is UNMEASURED. The settings schema has an `effortLevel` key, *"Persisted effort level for supported models"* (MEASURED, binary strings), which `$.settings.read()` would return. But it is the saved choice, not this session's level, so drawing it would be a guess |
| Cost, context, rate limits | `session.measure`, pushed *"after each main-thread turn, and when a rate-limit window moves a whole point"* (types:4133-4143); `$.session.usage()`, the same figures *"as the status line has them"*, free to call (types:2622-2642) | Claude's own estimate at list price, as today |
| Run yolo | `$.process.run(argv, { cwd, env, stdin, timeoutMs })`: *"Commands on the host, run as the user the session runs as. CLI only."* No shell; 30 s default timeout (types:3285-3307). `env` is *"Variables set over the host process's own environment"* (types:7545-7547) | The child inherits Claude's env, as the status-line command does |
| Read a file | `$.fs.read(path)`, text or bytes, at most 4 MiB (types:3017-3034) | — |
| Read the env | `$.env.get(name)`, the name a string literal (types:3373-3390) | — |
| Read settings | `$.settings.read()`, merged settings with `statusLine` and `env` included, read-only (types:3355-3370) | Lets the plugin see a `statusLine` and yield to it |
| Reach a local service | `$.http.fetch(url, init)` (types:3261-3282) | The bridge's loopback address, once it publishes state |
| Keep work alive | `$.clock.every` and `$.clock.after` timers, dropped on reload (reference:124-131) | — |

The module runs *"in an environment of its own, with no DOM and no Node"* (reference:23). A hook has 10 s of its own
time per dispatch, and waiting on a `$` call does not count (`HookBudget.ms: 10_000`, types:4803-4812;
reference:124).

### 2.3 How the module reads yolo's facts, with no Node

| Option | Verdict |
|---|---|
| **`$.process.run(["yolo", "internal", "footer", …])` once per session load** | **Adopt.** One renderer stays the one reader of the profile tables ([agent-footer.md](../reference/agent-footer.md#one-renderer-one-adapter-per-agent)), and nothing is ported to TypeScript. The child inherits Claude's own env, so it sees exactly what today's command sees, at both notches. One run measured a median 6.2 ms here, and the cost is paid once, not per refresh ([Appendix A](#appendix-a-evidence)). This is the pi adapter's shape ([yolo-footer.js:20-51](../../packs/pi/home/.pi/agent/extensions/yolo-footer.js#L20-L51)) |
| `$.fs.read` of a facts file yolo writes at launch | Rejected. The facts belong to one process's env, and one jail can hold several Claude processes started from attaches with different selections ([agent-footer.md](../reference/agent-footer.md#where-the-facts-come-from-and-how-fresh-they-are)). At the host a bare `claude` has no launch to write the file. It would also be a second channel for a fact the env already carries |
| `$.env.get` of the three tables, resolved in TypeScript | Rejected: a second renderer and a port of `packload.ProviderFor` |

## 3. Each footer fact, today and as an extension

| Fact | Today (status-line command) | As an extension | Better, same or worse, and why |
|---|---|---|---|
| **Billing route** | The renderer, on every refresh, from the env ([footer.go:184-224](../../internal/footer/footer.go#L184-L224)) | The same renderer, once per session load, from the same env | **Same value, much cheaper.** It is fixed per process ([agent-footer.md](../reference/agent-footer.md#where-the-facts-come-from-and-how-fresh-they-are)). At the host with no tables in the env, a mid-session edit to your user config no longer shows until the next session. The process's real route did not change either (INFERRED) |
| **Setup (notch)** | `config.InJail()` + `YOLO_SETUP` (or `host-self`) on every refresh ([footer.go:81-88](../../internal/footer/footer.go#L81-L88)) | The same, once | **Same value, cheaper.** Detection stays in Go, so setup naming lands in one place ([agent-footer.md](../reference/agent-footer.md#the-notch)) |
| **Model** | `stdin.model.display_name`, for example `Opus` | `$.session.model()`, then each main-loop request's `e.model` and each model switch | **Worse in wording**: an id such as `claude-opus-5-5`, since the API carries no display name. **Better in truth**: `turn.step` names the model a request actually went to, a fallback included (types:12639-12641) |
| **Thinking level** | `stdin.effort.level`, live, re-run on an `effortValue` change | Each main-loop request's `e.effort` | **Worse**: unknown before the first request, and a `/effort` change shows only at the next request. Never guessed, per [agent-footer.md](../reference/agent-footer.md#the-thinking-level-next-to-the-model) |
| **Claude's cost estimate** (later design) | In the stdin JSON, not shown | `session.measure` pushes `cost.usd` (types:10410-10433) | **Same data, better delivery**: pushed after each turn, no process. Still Anthropic list price, not what Bedrock bills ([agent-footer.md](../reference/agent-footer.md#later-cost-and-failover-a-separate-design)) |
| **Billed Bedrock cost** (later design) | Not available | Not available | **Same**: no agent reports it |
| **Bridge upstream and failover** (later design) | A read per refresh, kept off the footer for its cost; and no bridge state exists | One read per turn (`turn.complete`) or per `session.measure`, through `$.http.fetch` or `$.fs.read` | **Better, once the bridge publishes per-model state** ([agent-footer.md, Later](../reference/agent-footer.md#later-cost-and-failover-a-separate-design)). A failover could also raise one `$.ui.toast` |
| **A per-session meter** (later design) | No session key in the footer. But Claude already stamps its session id on its API requests: `X-Claude-Code-Session-Id` is among the headers of its main request path and of its Bedrock and Vertex clients (MEASURED, binary strings `var pbt="X-Claude-Code-Session-Id"`, `function xw(){return{"x-app":…,"User-Agent":…,[pbt]:q()}}` and the per-request `xe={...xw(),…}`) | `$.session.id()` (types:2588-2592) gives the plugin one | **Better on the display side only.** The plugin knows its session. `turn.step` can rewrite only the model and effort (types:12626), so the plugin adds nothing on the wire. Whether the header Claude already sends reaches the bridge at a custom `ANTHROPIC_BASE_URL`, and so whether the bridge can already tell sessions apart without any plugin, is UNMEASURED |

## 4. What an extension makes newly possible

- **yolo's segment sits beside your own `statusLine`.** The status entry and the `statusLine` row are different
  sites, so neither replaces the other. The pinned-notice block is a child of the prompt's footer column with no
  `statusLine` condition on it (MEASURED, binary strings: `e(D1,{})` among that column's children); the on-screen
  layout is UNMEASURED. The plugin reads your `statusLine` through `$.settings.read()` and yields only to yolo's
  own `yolo internal footer` command, staying visible beside a user's own `statusLine` ([CM-D2](#CM-D2)).
- **Claude's keyboard hints come back,** because yolo drops its `statusLine` default once step 3's live look passes
  ([CM-D1](#CM-D1)). Claude hides most hints *"with a custom status line configured"*
  ([agent-footer.md, appendix](../reference/agent-footer.md#evidence), SOURCED there). With none configured they show
  (INFERRED from that wording).
- **Fresh by events, with no process per refresh.** One renderer run per session load. The model and effort
  redraw in-process on each request and model switch. A `-p` run starts no process at all.
- **Fixes reach the host.** On every `yolo host apply` a changed plugin tree is replaced whole
  ([plugin.go:223-239](../../internal/hostskills/plugin.go#L223-L239); [agent-footer.md](../reference/agent-footer.md#how-a-users-own-footer-survives)
  has the frozen alternative). So the never-change rule for frozen commands no longer binds Claude.
- **The template becomes a setting.** A `userConfig` field is a `/config` row, and a change reloads the module
  (reference:70). That would answer [agent-footer.md](../reference/agent-footer.md#what-this-does-not-do)'s *"no setting
  picks the fields"* without your own `statusLine`. Not built in the prototype.
- **A band above the prompt** for a richer view: service health, bridge upstream per model, Claude's cost
  estimate. Better opened on demand than drawn by default ([§2.1](#21-where-a-plugin-can-draw)).
- **Live bridge failover and cost,** read once per turn rather than once per refresh, once the bridge publishes
  them ([§3](#3-each-footer-fact-today-and-as-an-extension)).

## 5. What it cannot do, and what it costs

- **Version floor: 2.1.287** (SOURCED, changelog:95-97). Claude 2.1.274 fixed an "unknown key" notice for a
  top-level `$schema` in `hooks/hooks.json` (SOURCED, changelog:1261), so older loaders complained about unknown
  keys there. What a pre-2.1.287 loader does with `modules` is UNMEASURED. No older binary is on disk.
  - **In a jail** the claude pack installs the latest Claude, unpinned ([pack.toml](../../packs/claude/pack.toml)), so the floor holds.
  - **At the host** your Claude may be older.
- **A remote switch and local policy can turn it off.** Installed plugins' modules wait on a rollout flag,
  `tengu_plugin_hooks_modules`, default on (MEASURED, binary strings: `var pIe=!0`). Where GrowthBook (Anthropic's
  remote feature-flag service) is off, the default applies: *"a third-party provider, or telemetry opted out"*
  (MEASURED). So a Bedrock session is on, while a subscription session gets what the server says. Also off:
  safe mode, `disableAllHooks`, managed-only hooks, and `--bare` (MEASURED, binary strings). A managed
  `disableSideloadFlags` does NOT stop skills-dir loading; corrected 2026-10-03 in
  [claude-code-mods-management.md G6](claude-code-mods-management.md#g6-an-organization-policy-silently-blocks-the-whole-route),
  against Claude's control matrix and the 2.1.288 strings. What stops it is any managed
  `strictKnownMarketplaces` allowlist unless it names the skills-dir sentinel: *"Policy-list sentinel for the
  ~/.claude/skills/ auto-load (@skills-dir plugins). In strictKnownMarketplaces: opt the scan back IN (by default
  any allowlist blocks it)"* (MEASURED, binary strings).
- **It fails quietly.** The transcript names a module that did not load only for the folders a session hot-reloads
  in that sense: the mods folder, a `--plugin-dir` or a `CLAUDE_CODE_PLUGIN_DIRS` folder. Everywhere else the line
  goes to the debug log alone (reference:72-75). A skills-dir plugin is not in that list, so in every session the
  footer would vanish with nothing on screen, against [the happy-path principle](../reference/happy-path-principle.md).
- **It looks like a warning.** The status entry is drawn as `⚠ yolo: …` in the theme's warning color, in the block
  that holds Claude's own pinned warnings ([§2.1](#21-where-a-plugin-can-draw); MEASURED from minified strings, so
  confirm it in the live look). A permanent footer drawn as a warning is a cost the status-line row does not have.
- **Surfaces.** The status entry is drawn in the terminal. Desktop and the SDK are sent a `ui_status` message whose
  drawing is UNMEASURED. But the prototype sends them nothing: it returns at `session.start` when `isInteractive`
  is false, which the types define as *"false for a `-p` run or the SDK"* (types:10993-10996), and the reference
  counts desktop among *"a long-lived headless session (SDK, desktop)"* (reference:69). So a desktop or SDK session
  gets no yolo segment and runs no renderer. `PromptHint.tail` is terminal-only.
- **Workspace trust.** *"hooks modules not loaded until workspace trust is accepted"* (MEASURED, binary strings).
  That is the gate the status-line command already has, which the claude pack pre-accepts in a jail
  ([pack.toml](../../packs/claude/pack.toml)). **Same.**
- **Consent prompts.** The only consent prompt found is the dev-mods one: *"A mod is code Claude wrote; it runs
  with your permissions"*, with *"Enable for this session"* (MEASURED, binary strings). That prompt covers mods
  Claude writes into `~/.claude/dev-mods`, not installed or skills-dir plugins. No prompt was found for an
  installed or skills-dir module (INFERRED from absence).
- **The module has no Node.** It reaches yolo only through `$`, which suits a one-process design ([§2.3](#23-how-the-module-reads-yolos-facts-with-no-node)). The
  static scanner is strict:
  - env names must be literals (types:3373-3390);
  - `$` may be passed only to a function declared at the top of the file. A probe passing it to a closure failed
    `claude plugin validate` with *"$ is passed to "refresh", which is not a function declared at the top of this
    file"* (MEASURED).
- **macos-user.** Skills reach the sandbox home through the home overlay, and `yolo` is on the sandbox PATH, as
  [agent-footer.md](../reference/agent-footer.md#what-has-and-has-not-been-observed) measured in CI. The child would inherit the sandbox
  env, `YOLO_SETUP` included, so it names the setup (e.g. `seatbelt-yolo-account` or `seatbelt-self`) (INFERRED; unchecked on a Mac).
- **Host notch.** `$.process.run` resolves `yolo` on Claude's own `PATH`, as `sh -c` does for today's command
  (INFERRED). The plugin is delivered by `yolo host apply`, as yolo's LSP plugin is
  ([at the host](../reference/mcp-configuration.md#at-the-host-yolo-host-apply-writes-it)).
- **Another agent reading the same folder.** Copilot also reads `~/.claude/skills` for skills
  ([where each agent reads skills](../reference/agent-briefings.md#where-each-agent-reads-skills)). Whether it would load a hooks module there, or
  stumble on `modules`, is UNMEASURED.
- **Early-access churn.** Shapes may move between releases (types:4). The pack installs Claude unpinned, so a
  break would reach every jail at once (INFERRED).

## 6. Delivery through yolo's existing plugin mechanism

**The route exists, and it needs no new contribution kind.** A plugin can sit in a pack's skills folder,
`<pack>/skills/<plugin>/.claude-plugin/plugin.json` ([pluginpack.go:762-771](../../internal/pluginpack/pluginpack.go#L762-L771)),
and a skills contribution carries it ([plugins.go:27-34](../../internal/packload/plugins.go#L27-L34)). The claude
pack's `[[skills]]` contribution has no `from`, so the conventional `skills/` folder applies
([pack.toml:139-140](../../packs/claude/pack.toml#L139-L140)). `packs/claude/skills/yolo/` sits beside
`packs/claude/skills/yolo-claude/`, and `packs/claude/pack.toml` sets `skills_tier = "namespaced"`
([pack.toml:57](../../packs/claude/pack.toml#L57)) so `DeliverPlugin` delivers the wrapped plugin tree whole
at `~/.claude/skills/yolo/` ([plugin.go:134-136](../../internal/hostskills/plugin.go#L134-L136)) instead of
taking `deliverPluginFlat`, which refuses hooks modules
([plugin.go:118-123](../../internal/hostskills/plugin.go#L118-L123),
[plugin.go:259-290](../../internal/hostskills/plugin.go#L259-L290)). Per `PN-D9`
([compose.go:1254-1280](../../internal/hostskills/compose.go#L1254-L1280)), regular pack skills (`yolo-claude/`)
are always delivered flat regardless of `skills_tier`, so `skills_tier = "namespaced"` affects only wrapped plugins. The embed takes
dot-folders (`all:claude`, [embed.go:96](../../packs/embed.go#L96)). One writer serves both notches. In a jail
`~/.claude/skills` is a read-only bind of yolo's staging copy
([assemble.go:936-944](../../internal/cli/run/assemble.go#L936-L944), and `ro` in this jail's `/proc/self/mountinfo`,
MEASURED).

That Claude loads a hooks module from a skills-dir plugin is SOURCED: such a plugin *"is watched … saving a file
reloads the hooks module"* (reference:68). Seeing it load in a live session is UNMEASURED.

> [!WARNING]
> **Historical finding (fixed 2026-10-03 in `465de3b48` and `043f8e08b`, build-order step 1): yolo's disclosure
> could not see a hooks module, or any plugin hook at its default location.**
> Before `465de3b48`, `pluginpack.Components` reported only the manifest's own fields, on the stated belief that
> *"a `hooks/` directory with no manifest entry is inert to the tools"*.
> For Claude Code 2.1.288 that was false. `claude plugin validate` read the prototype's `hooks/hooks.json` and
> listed its hooks and calls, though its `plugin.json` has no `hooks` field (MEASURED,
> [Appendix A](#appendix-a-evidence)).
> So such a plugin got none of yolo's code-running disclosures: not the footprint's
> ([footprint.go:1044-1045](../../internal/packload/footprint.go#L1044-L1045)), not the launch line
> ([packloopholes.go:585-680](../../internal/cli/run/packloopholes.go#L585-L680)), and not the host-apply warning
> ([plugin.go:180-207](../../internal/hostskills/plugin.go#L180-L207)).
>
> The hooks file was not the only default location the manifest walk missed. Claude's changelog SOURCED three more:
> a root `.mcp.json` declares MCP servers (changelog:4489), a plugin may carry *"a default monitors file"*
> (changelog:1640) and a top-level `monitors` key (changelog:5204), and *"Plugins can now ship executables under
> `bin/` and invoke them as bare commands from the Bash tool"* (changelog:5459). `465de3b48` added all of them
> (plus `.lsp.json`) to `pluginpack.Components` (`internal/pluginpack/pluginpack.go`), and `043f8e08b` added the
> explicit hooks-module clause on the launch line (`packloopholes.go:650-725`).

**The fix makes yolo's own plugin a standing disclosure.** With step 1 in, the claude pack's `yolo` plugin counts
as code-running (and triggers the hooks-module clause in `packloopholes.go:650-725`). The jail-code line covers
every selected pack, shipped ones included, and cannot be gated
([packloopholes.go:585-680](../../internal/cli/run/packloopholes.go#L585-L680)), so every claude launch prints
it. The host-apply warning is always-warn by design, so every `yolo host apply` prints it too
([plugin.go:180-207](../../internal/hostskills/plugin.go#L180-L207)). That is correct, since the plugin does run
code, and it is an accepted cost of shipping it.

**The delivered tree is not the prototype.** A namespaced delivery adds yolo's ownership marker,
`"x-yolo-managed-by": "yolo-jail"`, to `plugin.json` ([plugin.go:361-405](../../internal/hostskills/plugin.go#L361-L405),
[tier.go:154](../../internal/hostskills/tier.go#L154)). On a copy of the prototype with that key added,
`claude plugin validate --strict` fails with *"Unknown field 'x-yolo-managed-by'. Claude Code ignores it at load
time."* (MEASURED). Loading is unaffected, but a strict validation in CI must run on the source tree, not on a
delivered one.

**The statusLine on an older Claude, or where modules are off.** The plugin cannot create, draw into or remove a
`statusLine` ([§2.1](#21-where-a-plugin-can-draw)). And yolo cannot tell at compose time whether Claude will load the module, since the rollout
flag is decided remotely. So there is no seamless fallback. What remains:

- **The plugin yields to yolo's own command, and stays beside a user's own `statusLine` ([CM-D2](#CM-D2)).** Where
  the merged settings still carry a `statusLine` naming `yolo internal footer`, the plugin draws nothing, so the
  facts never show twice. Where the user has their own `statusLine` command, both show. The prototype does this
  ([Appendix B](#appendix-b-the-prototype)). Such a frozen yolo value survives in two places:
  - a host file `yolo host apply` filled before;
  - a jail, because the claude settings surface folds your host file in (`readsHost`,
    [pack.toml:153](../../packs/claude/pack.toml#L153)).
- **yolo does not remove that frozen value.** A dropped default *"is not yolo's output to retire"*, and that rule is
  a standing ruling ([compose.go:282-303](../../internal/agentcfg/compose.go#L282-L303)). The narrow exception, a
  value the target cannot load, does not apply, because the old command still runs
  ([rejectedvalues.go:1-20](../../internal/agentcfg/rejectedvalues.go#L1-L20)). So `yolo host apply` names
  the next step instead: one line saying the `statusLine` is yolo's old footer command, and that deleting it brings
  Claude's hints back while the plugin draws the segment.
- **Plugin-only default once the live look passes ([CM-D1](#CM-D1), parked on [OQ-CM4](#OQ-CM4)).** Step 2 ships the
  plugin dormant beside the `statusLine` default; step 4 is parked until [OQ-CM4](#OQ-CM4) records step 3's human
  live look and rules whether to drop `statusLine` with `$.ui.status` as built, switch to `PromptHint.tail` first,
  or keep `statusLine`.

**Tests.** Keep `FOOTER_ARGS` a JSON array in the module, so `internal/footer`'s adapter tests can read and run it
as they do pi's (`TestExtensionAdaptersSetOneYoloStatus`, `TestBridgedRoutesAreMarked`,
[agent-footer.md](../reference/agent-footer.md#each-agents-adapter)). `claude plugin test` runs the engine's own dispatch
under a kit whose bottom hook *"throws, naming its event"* for anything a test does not answer (types:14917). So no
model request can be made. This round's run also opened no network connection. Under [CM-D3](#CM-D3), CI runs
`claude plugin validate --strict` (on the source tree) and `claude plugin test` against the real binary with
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` and `DISABLE_TELEMETRY=1`, amending the `AGENTS.md` `--version`-only
rule with this explicit offline carve-out. One trap: the jail's lazy `claude` launcher puts
`--dangerously-skip-permissions` ahead of the arguments, and `claude plugin test` refuses that spelling (MEASURED).
A test must call the real binary, or the launcher with `YOLO_NO_LAUNCH_FLAGS=1`, which makes it add no flags
([launchflags.go:54](../../internal/entrypoint/launchflags.go#L54); the generated launcher's `_yolo_launch_argv`
returns early on it, READ). CI runs no jail launcher, so there it is the real binary either way. A second trap:
`plugin test` consults the remote rollout flag. 2.1.288 fixed it *"reporting mods as turned off remotely when it
had only read an out-of-date saved setting"* (changelog:93). So a CI run keeps Claude's feature-flag service
off, the traffic-off environment this round used, which makes the default (on) apply.

## 7. Other Claude-specific shims that could follow

### 7.1 The doorbell deliverer

The doorbell is unbuilt ([agent-event-watchers.md](../design/agent-event-watchers.md)). Its Claude deliverer is
designed as a command hook with `asyncRewake`, a 86400 s timeout, re-armed on `Stop`, which finds Claude's pid
through `$PPID` (INFERRED there,
[agent-event-watchers.md §3.4](../design/agent-event-watchers.md#34-deliverers-per-agent)).

As a hooks module it becomes pi's shape:

- one `$.process.spawn` of `yolo notify --follow` for the session's life, killed when the module unloads
  (types:3326-3345);
- each ping queued with `$.prompt.submit`, which starts a turn once the session is idle (reference:132);
- the session id from `$.session.id()`.

One gap: the API has no getter for Claude's own pid, which the reader registration wants (INFERRED from the
nouns, types:2136-3410). A `$.process.run` of `sh -c 'echo $PPID'` might answer it, if Claude spawns the child
itself rather than through a worker (INFERRED). **Verdict: shortlisted.** Name it as Claude's deliverer from 2.1.287 when the doorbell's
build starts, with the `asyncRewake` hook as the fallback.

### 7.2 The jail indicator

`SetupJailIndicator` retitles the kitty tab or tmux pane from the launcher, for any agent
([terminal.go:49-57](../../internal/cli/terminal.go#L49-L57)). It runs outside Claude, so nothing about it can move
into a plugin. A `SessionMode` label `jail` would repeat the footer's setup segment. **Verdict: rejected, not a move.**

### 7.3 The briefing through `prompt.compose`

A plugin can add a `session`-scoped section to the system prompt (types:3925-3932, 7788-7860). Today the claude
pack composes `~/.claude/CLAUDE.md` ([pack.toml](../../packs/claude/pack.toml)). That file works on
every Claude version and shows in `/memory`. A section in the system prompt would be invisible there, would depend
on an early-access API, and buys only dynamic content, which the briefing does not need. **Verdict: rejected.**

## 8. Recommendation

**Move the drawing, keep the logic.** Ship one plugin, named `yolo` so Claude's own prefix reads `yolo:`. It runs
the renderer once per session load and draws one status entry: the model, the effort level and yolo's facts. Keep
it separate from yolo's LSP plugin, so a loader that rejects one cannot take the other down.

Build order:

1. **Fix the plugin disclosure.** `pluginpack.Components` should also report a hooks file at Claude's default
   location, `hooks/hooks.json`, as code-running, whatever the manifest says. Add a test that fails on today's
   code. This is worth doing whatever is ruled below, since it is live for every wrapped plugin today. Cover the
   other default locations in the same change: a root `.mcp.json`, a default monitors file and the `monitors` key,
   and `bin/` executables, each SOURCED in the changelog ([§6](#6-delivery-through-yolos-existing-plugin-mechanism)).
   **Done 2026-10-03** (`465de3b48`, plus the hooks-module launch clause in `043f8e08b`), with `.lsp.json` too. What each report now says is in
   [pack-system.md](../reference/pack-system.md#transparency-at-every-launch).
2. **Ship the plugin dormant beside the `statusLine` default**, in a new `packs/claude/skills/yolo/` beside
   `packs/claude/skills/yolo-claude/`, and add `skills_tier = "namespaced"` to `packs/claude/pack.toml` so
   `DeliverPlugin` delivers the tree whole (regular skills stay flat per `PN-D9`). Use `{yolo.billing} · {yolo.setup}`
   in `FOOTER_ARGS`. It yields to yolo's own `yolo internal footer` `statusLine` command (never to a user's own
   `statusLine`, [CM-D2](#CM-D2)), so nothing changes on screen yet. With step 1 in, every claude launch then
   discloses it ([§6](#6-delivery-through-yolos-existing-plugin-mechanism)). Extend `internal/footer/adapters_test.go`
   to read its `FOOTER_ARGS`, and wire `claude plugin validate --strict` (on the source tree) and offline
   `claude plugin test` per [CM-D3](#CM-D3).
   **Done 2026-12-02** (`e3d7dec18`: `packs/claude/skills/yolo/`, `skills_tier = "namespaced"` in `packs/claude/pack.toml`,
   `internal/hostskills/compose.go` slot-layer plugin dedup, `internal/footer/adapters_test.go`, and the
   `AGENTS.md` offline carve-out; validated with `claude plugin validate --strict` and 6/6 `claude plugin test`
   cases against Claude Code 2.1.334).
3. **One live look ([OQ-CM4](#OQ-CM4)),** a human check, since automated runs and tests may not start an
   interactive Claude session ([AGENTS.md](../../AGENTS.md)). In a fresh nested jail with the `statusLine` default
   removed, check:
   - where the status entry sits;
   - whether it reads as a warning, the `⚠` and the warning color the binary suggests;
   - that the hints are back;
   - how long a model id reads;
   - that the effort level appears after the first request.

   If the status entry sits badly or reads as a warning, try `PromptHint.tail` instead, and check it beside a
   user's own `statusLine` too, since that line thins the hint row.
4. **Drop the `statusLine` default (parked on [OQ-CM4](#OQ-CM4))** once step 3's live look is ruled: remove the
   `statusLine` default in [pack.toml:153](../../packs/claude/pack.toml#L153) and add the `yolo host apply`
   deletion hint for frozen host commands per [CM-D1](#CM-D1) (switching
   [register.ts](../../packs/claude/skills/yolo/hooks/register.ts) to `PromptHint.tail` first if [OQ-CM4](#OQ-CM4)
   picks option B, or keeping `statusLine` if it overturns [CM-D1](#CM-D1)).
5. **Later, with the cost and failover design:** the bridge publishes per-model state, and the plugin reads it once
   per turn.
6. **When the doorbell is built:** its Claude deliverer as a hooks module ([§7.1](#71-the-doorbell-deliverer)).

## 9. Open Questions

Earlier questions ([OQ-CM1](#OQ-CM1)–[OQ-CM3](#OQ-CM3)) are settled as designer decisions in the
[Decision Ledger](#decision-ledger) ([CM-D1](#CM-D1)–[CM-D3](#CM-D3)). Step 4 is parked on one owner-only ruling:

1. 💬 **OQ-CM4: After step 3's live look, how should step 4 handle Claude's footer?**

   The footer plugin ships dormant beside the `statusLine` default, and automated runs cannot start an interactive Claude session. In a fresh jail with `statusLine` removed, check status-entry placement, its `⚠` warning style, returning keyboard hints, model-ID readability, and effort after the first request:

   - **A — Drop `statusLine` as built.** Remove the default, add a host-apply deletion hint, and keep `$.ui.status`.
   - **B — Switch to `PromptHint.tail` first.** Draw dim hint-line text (checked beside a custom `statusLine`), then drop the default.
   - **C — Keep `statusLine`.** Retain the status-line default if the live plugin footer is worse than hidden hints.

   <!-- vantage: question id=OQ-CM4 leaning="A (Drop statusLine as built) — contingent on step 3's live look confirming $.ui.status placement, warning-style readability, returning keyboard hints, model-ID readability, and first-request effort; pick B if the warning style jars." -->

   _Leaning:_ A (Drop `statusLine` as built) — contingent on step 3's live look confirming `$.ui.status` placement, warning-style readability, returning keyboard hints, model-ID readability, and first-request effort; pick B if the warning style jars.

   **Answer:**
   > _(empty — fill in when decided)_

## Decision Ledger

| ID | Decision | Date | Section | Built? |
|---|---|---|---|---|
| <a id="CM-D1"></a><a id="OQ-CM1"></a>**CM-D1 ([OQ-CM1](#OQ-CM1))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — Plugin only: drop the `statusLine` default once step 3's human live look passes; the plugin yields to any `yolo internal footer` `statusLine` it finds.** In a jail, `packs/claude` installs Claude unpinned so the 2.1.287 floor holds; dropping the default recovers Claude's keyboard hints (the one loss [DIR-FT2](../reference/agent-footer.md#DIR-FT2) could not avoid) and ends the per-refresh process. Step 3's human live look remains the explicit gate before step 4 drops the default (switching to `PromptHint.tail` first if the status entry's warning style reads badly). On the host, a previously frozen `yolo internal footer` `statusLine` is left untouched per `LayerAsserted`, the plugin yields to it, and `yolo host apply` prints a one-line next step naming its deletion. **Rejected:** **B** (ship both) — plugin yields everywhere, so nothing improves; **C** (status line only) — keeps the hint loss, per-refresh subprocess, and frozen host command | 2026-12-02 | [§4](#4-what-an-extension-makes-newly-possible), [§6](#6-delivery-through-yolos-existing-plugin-mechanism), [§8](#8-recommendation) | partial (step 1 disclosure built in `465de3b48`; step 2 dormant plugin built in `e3d7dec18`; step 3 live look and step 4 default drop parked on [OQ-CM4](#OQ-CM4)) |
| <a id="CM-D2"></a><a id="OQ-CM2"></a>**CM-D2 ([OQ-CM2](#OQ-CM2))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — Show both: yolo's status entry stays beside a user's own `statusLine`; the plugin yields only to yolo's own `yolo internal footer` command.** Because the status entry and `statusLine` row are separate sites, [DIR-FT2](../reference/agent-footer.md#DIR-FT2)'s "add, never remove" reaches a user's own `statusLine` too. Users who want to hide yolo's segment disable `yolo@skills-dir`; users who previously invoked `yolo internal footer` from their own `statusLine` script can drop that call. **Rejected:** **B** (yield to any `statusLine`) — hides yolo's billing and setup segment whenever a user has any custom status line | 2026-12-02 | [§4](#4-what-an-extension-makes-newly-possible), [§6](#6-delivery-through-yolos-existing-plugin-mechanism), [§8](#8-recommendation) | yes (`packs/claude/skills/yolo/hooks/register.ts`, `tests/footer.test.ts`) |
| <a id="CM-D3"></a><a id="OQ-CM3"></a>**CM-D3 ([OQ-CM3](#OQ-CM3))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — Allow offline `claude plugin validate --strict` (on the source tree) and `claude plugin test` in CI, calling the real binary with `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, `DISABLE_TELEMETRY=1`, and `YOLO_NO_LAUNCH_FLAGS=1`.** `claude plugin test` runs Claude's real engine dispatch over an early-access API under a kit that throws on unanswered events and opens zero network connections (measured via `strace`). Adopting this adds an explicit offline carve-out to `AGENTS.md`'s `--version`-only rule for `claude plugin validate`/`test`, while `internal/footer/adapters_test.go` continues to test `FOOTER_ARGS` in Go without requiring `claude`. **Rejected:** **B** (Node stand-in `$` only) — leaves early-access API drift invisible until a live session breaks | 2026-12-02 | [§6](#6-delivery-through-yolos-existing-plugin-mechanism), [§8](#8-recommendation) | yes (`AGENTS.md`, `internal/footer/adapters_test.go`) |

## Fast-moving — verify before building

- **Every line number in the types file** is 2.1.288's. The file is regenerated per build, and the API is early
  access (types:4).
- **The version floor, 2.1.287**, and the rollout flag `tengu_plugin_hooks_modules` with its default on.
- **The status entry's terminal form,** `⚠ <plugin name>: <text>` in the warning color, as a pinned low-priority
  notification. It was read from minified code, so the names `lre`, `aYe`, `IFe`, `cre`, `D1` and `qb` will not
  survive a release.
- **The session header,** `X-Claude-Code-Session-Id` among Claude's default request headers (`pbt`, `xw`).
- **The `statusLine` refresh triggers** and the 300 ms debounce.
- **That a skills-dir plugin is enabled by default,** measured against 2.1.278
  ([OQ-LSP3](../reference/mcp-configuration.md#oq-lsp3)).

## Appendix A: evidence

| Claim | Evidence | Label |
|---|---|---|
| The API's shapes | Types file lines as cited; reference lines as cited | SOURCED |
| Introduced in 2.1.287 | Changelog lines 95-97: *"Added Claude Mods: plugins may now modify deeper behavior"*; 2.1.288 added `$.ui.selection()` (line 5) | SOURCED |
| Status entry's terminal form | Binary strings: `` status:(E,N)=>{…X=`plugin-status-${E}`…H.addNotification({key:X,kind:"event",text:aYe(E,N),priority:"low",pinned:!0})} `` and `` function aYe(e,n){return`${lre(e)}: ${IFe(n)}`} ``; a pinned notice goes to `notifications.pinned`, which `D1` maps through `cre`, whose text arm is `r(n,{color:H,wrap:N,children:[qb," ",E.text]})` with `H=E.color??"warning"`, `N=E.wrap?"wrap":"truncate"`, and `qb="⚠"` | MEASURED |
| The pinned-notice block ignores `statusLine` | Binary strings: `Wat=e(D1,{})` is placed among the prompt footer column's children (`children:[fw,gw,GO,Wat,H6,…]`) with no `statusLine` condition | MEASURED |
| Claude stamps its session id on requests | Binary strings: `var pbt="X-Claude-Code-Session-Id"`, `function xw(){return{"x-app":…,"User-Agent":JO(),[pbt]:q()}}`, the per-request header set `xe={...xw(),...fe,...u0(),…}` beside `x-claude-code-agent-id`, and `F7()`, built from `xw()`, spread into the Bedrock and Vertex clients' `defaultHeaders` | MEASURED |
| The delivered manifest fails `--strict` | A copy of the prototype with `"x-yolo-managed-by": "yolo-jail"` added: `claude plugin validate --strict` printed *"Unknown field 'x-yolo-managed-by'. Claude Code ignores it at load time."* and *"Validation failed (--strict treats warnings as errors)"*, exit 1 | MEASURED |
| `strictKnownMarketplaces` blocks the skills-dir scan | Binary strings: *"Policy-list sentinel for the ~/.claude/skills/ auto-load (@skills-dir plugins). In strictKnownMarketplaces: opt the scan back IN (by default any allowlist blocks it)"* | MEASURED |
| `ui_status` to SDK hosts | Binary strings: `subtype:R("ui_status")`, *"One status line per plugin"* | MEASURED |
| Rollout flag and its default | Binary strings: `var JQ="tengu_plugin_hooks_modules";var pIe=!0`; *"installed plugins' hooks modules not loaded: rollout flag (…) is off"*; the source map naming *"from the default (GrowthBook is off for this session: a third-party provider, or telemetry opted out)"* | MEASURED |
| Workspace-trust gate | Binary strings: *"hooks modules not loaded until workspace trust is accepted: "* | MEASURED |
| Dev-mods consent | Binary strings: *"A mod is code Claude wrote; it runs with your permissions."*, *"Enable for this session"* | MEASURED |
| `statusLine` triggers | Binary strings: `["tokenUsage","permissionMode","vimMode","mainLoopModel","fastMode","effortValue","thinkingEnabled","prStatus"]`; *"Skipping StatusLine command execution - workspace trust not accepted"* | MEASURED |
| Validate reads `hooks/hooks.json` with no manifest field | `claude plugin validate` on the prototype, whose `plugin.json` has no `hooks` field, printed `./register.ts hooks: session.start, turn.step, classic.PostModelSwitch` | MEASURED |
| Prototype validates | `claude plugin validate <dir>`: passed, one warning (no `author`). After adding `author`, `claude plugin validate --strict <dir>`: *"✔ Validation passed"*, exit 0, listing calls `$.process.run (via renderFacts), $.session.model, $.settings.read (via yoloStatusLineIsSet), $.ui.status (via show)` | MEASURED |
| Prototype type-checks | `tsc -p <prototype>/tsconfig.json` (TypeScript 6.0.3; the types file's own suggested options; `include` the types file, `yolo-footer/hooks`, `yolo-footer/tests`): exit 0. Negative control: `$.ui.statuz` in a copy fails with TS2551, exit 2 | MEASURED |
| Prototype tests, no network | `strace -f -e trace=connect` over `/home/agent/.local/bin/claude plugin test <dir>`, with `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, `DISABLE_TELEMETRY=1`, a dead `HTTPS_PROXY`, and `CLAUDE_CODE_USE_BEDROCK` unset: 6 pass, 0 fail, exit 0, and **no `connect()` call** in the trace. Negative control: removing the `show($)` call at `session.start` fails 2 of the tests then present | MEASURED |
| The PATH launcher breaks `plugin test` | `claude plugin test …` through `~/.yolo/bin/launch/claude` printed *"not run from this spelling. Use `claude plugin test [dir]`, with no options before `plugin`"*. The launcher's `LAUNCH_FLAGS=(--dangerously-skip-permissions)` precede the arguments | MEASURED |
| One renderer run's cost | `yolo internal footer` with the prototype's `FOOTER_ARGS`, from node's `execFileSync` with no shell, 20 runs: printed `Bedrock · jail`; median 6.2 ms, min 4.2, max 11.8 | MEASURED |
| No engine-written types in the folder | After validate and test, the prototype folder holds only the files written for it (`fd -H -u`) | MEASURED |
| Skills staging is read-only in a jail | `/proc/self/mountinfo`: `/home/agent/.claude/skills ro` | MEASURED |

## Appendix B: the prototype

**Where it is:** `$YOLO_DURABLE_DIR/claude-ext-prototype/yolo-footer/`, outside the repository, with its
`tsconfig.json` one level up. It is not wired into `packs/` or `internal/`.

**Files:**

- `.claude-plugin/plugin.json`: name `yolo`, version, description, author.
- `hooks/hooks.json`: `{"modules": ["./register.ts"]}`.
- `hooks/register.ts`, which:
  - holds `FOOTER_ARGS` as JSON: the claude pack's command with the template `{yolo.billing} · {yolo.notch}` in the
    2026-10-03 prototype (step 2 updates this to `{yolo.billing} · {yolo.setup}` to match `packs/claude/pack.toml:153`);
  - on `session.start` in an interactive session (never a `-p` run or the SDK, desktop included), yields to a yolo
    `statusLine` found through `$.settings.read()`,
    else runs the renderer once through `$.process.run` (2 s timeout, stdin closed), reads `$.session.model()`
    and pins `<model> · <facts>`;
  - on each main-loop `turn.step`, redraws when the model or effort changed;
  - on `classic.PostModelSwitch`, redraws with the new model and no effort;
  - draws nothing, and clears any entry, when the renderer fails or yields.
- `tests/footer.test.ts`: six cases under `claude-code/testing`. Every noun is answered by the test's own hooks
  beneath the plugin. The cases:
  - one renderer run at start;
  - a failed renderer;
  - a `-p` run;
  - a model switch;
  - the yield, and no yield to a user's own command;
  - a main-loop request against a subagent's.

**Not in it:** `PromptHint.tail`, a `userConfig` template, a display-name mapping, and anything bridge-related.

## Sources

- **The types**: `/tmp/claude-0/bundled-skills/2.1.288/824b122c92bcb425567d4d6446f64c98/plugin-authoring/types/claude-code.d.ts`,
  20014 lines, written by Claude Code 2.1.288 when its plugin-authoring skill loads. Its header calls it the
  authority. Cited as *types:N*. A per-launch path: regenerate it on a later build rather than trusting these
  lines.
- **The reference**: `reference.md` beside it, 176 lines, the map of the API. Cited as *reference:N*.
- **The examples**: `examples/tool-call.ts`, which the prototype follows for `$.ui.status`, plus `band.tsx` and
  `pane.tsx`.
- **The changelog**: `/home/agent/.claude/cache/changelog.md`, Claude Code's own. Cited as *changelog:N*. Used for
  the version floor.
- **The binary**: `/home/agent/.local/share/claude/versions/2.1.288`, minified, read by quoted string. Used where
  the types are silent: the drawing, the rollout flag and the trust gate.
- [agent-footer.md](../reference/agent-footer.md): the built footer design this doc would revise. Every footer
  ruling cited here is there.
- [agent-event-watchers.md](../design/agent-event-watchers.md): the doorbell and its per-agent deliverers ([§7.1](#71-the-doorbell-deliverer)).
- [mcp-configuration.md, OQ-LSP3](../reference/mcp-configuration.md#oq-lsp3): the measured skills-dir plugin
  route this delivery reuses.
