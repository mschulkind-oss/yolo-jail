---
title: "Every path by which someone else's content runs in your jail"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: e7a57b3d2
covers:
  - internal/packsrc/lock.go
  - internal/packsrc/addr.go
  - internal/packsrc/refresh.go
  - internal/config/packs.go
  - internal/config/snapshot.go
  - internal/packload/footprint.go
  - internal/packload/loopholesource.go
  - internal/packload/deriveenv.go
  - internal/packload/hostaccessgates_test.go
  - internal/pluginpack/pluginpack.go
  - internal/cli/pack.go
  - internal/cli/packupdate.go
  - internal/cli/run/packloopholes.go
  - internal/cli/run/packservices.go
  - internal/cli/run/jaildaemondisclosure_test.go
  - internal/cli/run/jailcodeitemization_test.go
  - internal/entrypoint/shims.go
  - internal/entrypoint/npmspec.go
  - internal/entrypoint/packsurfaces.go
  - internal/agentcfg/luahook/derive.go
  - internal/agentcfg/luahook/vm.go
tags: [trust, packs, security, inventory]
summary: "Twenty-seven inbound paths by which someone else's content enters or runs in a jail, when trust is extended, and whether the content can change silently. Pinning changes an outcome in three of them because every gate keys on a declaration and none on content; the fetched-pack approval prompt is deleted as theatre, leaving user-scope pack selection and non-suppressible launch disclosure (including wrapped plugins and loophole and pack-service jail daemons) as the boundary."
---

# Every path by which someone else's content runs in your jail

**Status:** CURRENT as of 2026-12-03, verified against `e7a57b3d2`. Graduated from
`docs/design/trust-paths.md` (first written 2026-08-17, compacted 2026-09-06 and 2026-09-14). All
eleven questions are settled and built ([Why it's this way](#why-its-this-way)). [`TP-D1`](#TP-D1)
(pack service `jail_daemon` disclosure) is a designer decision that the owner may overturn.

**Reads with:** [`host-execution-from-the-workspace.md`](host-execution-from-the-workspace.md) —
the **outbound** mirror of this document (files a jail writes that a host program later executes).
[`pack-system.md`](pack-system.md), [`loophole-system.md`](loophole-system.md),
[`gate-placement-principle.md`](gate-placement-principle.md), and
[`report-tiers.md`](report-tiers.md) own the mechanisms and principles this inventory sits on.

**The short version.** Twenty-seven paths deliver someone else's content into a jail — twenty-six
live since row 13 was removed with the Lua config transform on 2026-09-11; the row is kept, struck
through, because a census that silently loses an entry cannot be re-checked against its own history.
**Pinning changes an outcome in three of them** ([The verdict](#the-verdict)); everywhere else it is
theatre, because **every gate in this system keys on a DECLARATION and none on CONTENT.** Two
rulings made elsewhere shaped this model without touching that verdict: agent CLIs are
**evergreen** ([`program-delivery.md`](../design/program-delivery.md)
[§3.5](../design/program-delivery.md#35-the-second-axis-who-the-dependency-serves-amendment-2026-09-03),
2026-09-03), which removed the npm-pinning questions rather than answering them; and the
fetched-pack approval prompt is **theatre** ([`OQ-TP9`](#OQ-TP9), 2026-09-04), which deleted the
one gate this system had and left user-scope pack selection and non-suppressible launch disclosure
in its place.

**What pinning actually buys, stated honestly:** it bounds trust in **time**, never in scope. It
cannot make code safe; a pinned malicious binary is malicious. Its only claim is *"the thing you
approved is the thing that runs, and you will be asked again when it changes"* — which defends
against exactly one threat, the silent update.

---

## The verdict

**Pinning changes an outcome in three of twenty-seven paths.** Everywhere else it is theatre, and the
reason is structural: **every gate in this system keys on a DECLARATION** — a URL, a path, a
component name, a config value — **and none on CONTENT.** That is a coherent design. It answers *"did
the footprint grow?"* well. It cannot answer *"is this the same code I looked at?"* at all.

`pack install` syncs the mirror and writes the lockfile **in the same loop iteration**
(`packInstall` in [`pack.go`](../../internal/cli/pack.go) — `store.Sync`, then the `lock.Set`
write a few lines later). The act that moves the content *is* the act that moves the
pin. A pin advanced by the same command that changes the bytes is a receipt. It becomes a gate only
if three things hold together:

- (i) enforced at use;
- (ii) advanced by a *different* act than the one that changes content;
- (iii) that act shows you what changed.

Today **none** hold. Since 2026-09-25 a host launch is a second such act: its fetch and its
lockfile write are one step too ([`OQ-PF1`](pack-system.md#oq-pf1)), and what it
adds toward (iii) is a disclosure line naming the old and new commit whenever a pack moved.

### The lockfile is a receipt, not a gate

`LockEntry` ([`lock.go`](../../internal/packsrc/lock.go)) records `Name`, `Source`, `Commit`
and `Ref` — and, since 2026-09-04, deliberately nothing else:

| Field | Read at launch? | Evidence |
| :--- | :--- | :--- |
| `ApprovedHostAccess` | ⛔ **DELETED 2026-09-04** by [`OQ-TP9`](#OQ-TP9), with the gate that read it. It was the lockfile's only launch-time reader, so **the lockfile was write-only at launch** — `run/packs.go` says so where it used to be read, and `LockEntry`'s doc comment records the deletion and refuses reintroduction without a design ruling. *(Since 2026-09-25 the launch reads it again, for one thing only: the refresh step compares a pack's locked commit with the one it resolved, to print the `Updated pack` disclosure ([`OQ-PF1`](pack-system.md#oq-pf1)). Nothing gates on it.)* | was the one real gate; ruled theatre |
| `Commit` · `Ref` | **Not for resolution.** Every reader is **display-only**: the moved-pin message and the `pack status` listing, both in [`internal/cli/pack.go`](../../internal/cli/pack.go), and since 2026-09-25 the launch's own `Updated pack <name>: <ref> <old> → <new>` line, which compares the lock's commit with the one the launch resolved. The launch re-resolves the **config's ref** against the local mirror | verified against [`pack.go`](../../internal/cli/pack.go) and [`refresh.go`](../../internal/packsrc/refresh.go); the launch reader is [`OQ-PF1`](pack-system.md#oq-pf1)'s |

**What bounds this, and why it is a meaning defect rather than a security one** (the correction
[`OQ-TP9`](#OQ-TP9) made to its own ruling, the same day): a launch resolves a fetched pack
from the **local mirror** at the config's ref (`packsrc.Store.resolveFromStore`). Until
2026-09-25 the mirror moved only when `yolo pack install`/`update` ran. Now a host launch fetches
too, by the ref rule of [`OQ-PF1`](pack-system.md#oq-pf1): a pack missing from the
store is fetched, a branch is re-fetched at fresh launch, and a tag or commit pin is never
re-fetched. So a pinned pack's content is still frozen until an explicit `yolo pack install` or `update`, a branch's moves
on launch and says so on the launch that moved it, and the lock's commit and the mirror's
ref agree right after any of those steps writes both. Within one launch, resolution stages
the commit that launch's refresh decided rather than re-reading the shared mirror's ref, so a
concurrent fetch cannot slip in content the launch did not disclose. Making resolution read the
lock's commit instead of the mirror's ref is what a lockfile means everywhere else, and worth
doing — but it is correctness-of-meaning, not a gate.
[`OQ-LP8`](loophole-system.md#oq-lp8)
ruled the substance — *"choosing to follow a branch IS the trust decision"* — and its two
documentation requirements (say that in one plain sentence; document **tag pins** as the shape for
a pack carrying code) were **delivered 2026-09-04**. G2b, the pin-anchoring follow-on, is moot: it
would have anchored an approval that no longer exists.

**Two structural facts about the file itself** (the origin of the retired [`OQ-TP4`](#OQ-TP4),
kept because they remain true of the lockfile and constrain anything built on it):

- **There is nowhere to put an npm version.** `LockEntry`'s fields are everything about a *git* pin
  and nothing about a package one. It needs a new field, and `LockSchema` is versioned precisely so
  this kind of change is a bump rather than a silent misread.
- **The file exists per FETCHED pack.** `Commit` is *"empty for a local pack — a directory has no
  commit, and pretending otherwise would invent a pin"*
  (`LockEntry.Commit`'s doc comment, [`lock.go`](../../internal/packsrc/lock.go)), and an embedded pack has no row at all. The
  three packs that declare npm programs — **pi, copilot, opencode** (codex moved to its vendor's
  installer on 2026-09-04, pinned by `TestShippedAgentLaunchersUseTheDeclaredMechanism`) — are all embedded.

### Where a pin would change the outcome

1. **`program via npm`** — because nothing *is* pinned, and **since 2026-09-04 that is the ruling.**
   Every shipped npm pack declares a bare package name.
   [`program-delivery.md`](../design/program-delivery.md)
   [§3.5](../design/program-delivery.md#35-the-second-axis-who-the-dependency-serves-amendment-2026-09-03)
   classifies an agent CLI as an **agent dependency** and rules that class **evergreen**: the
   launcher updates an unpinned package at the user's own invocation of the agent, throttled by a
   stamp (`UPDATE_INTERVAL=3600` seconds) and gated by the `agent_updates` policy (`_update_due`,
   `_locked_update` in [`shims.go`](../../internal/entrypoint/shims.go)); `YOLO_PACK_UPDATE=1` —
   set only by `yolo pack update` ([`packupdate.go`](../../internal/cli/packupdate.go)) — refreshes
   NOW, ignoring both. There is no boot step anywhere in the shipped design. **A PINNED package is
   untouched:** the launcher honours a version, dist-tag or range
   ([`npmspec.go`](../../internal/entrypoint/npmspec.go)) and resolves nothing for it.

   > [!NOTE]
   > **History of the evergreen reversal.** [`OQ-TP5`](#OQ-TP5) ruled *no evergreen npm* on 2026-08-18
   > and built it (`b3a29ad8`: the hourly poll reported, `yolo pack update` alone resolved). Two
   > measurements on 2026-09-03 retired it. The mechanism had never fired in steady state — its
   > launcher sat last on `PATH` and was shadowed by the real binary the moment the first install
   > landed ([`OQ-PD8`](../design/program-delivery.md#decision-ledger); B2 moved the launch dir to
   > second on 2026-09-04, which is what makes any launcher reachable at all). And the agents it
   > governed were **six weeks stale**: copilot 1.0.48 against 1.0.82, codex 0.145.0 against
   > 0.153.1, pi 0.82.1 against 0.84.4. The silent update the ruling defended against never
   > happened; the freeze it caused did.

   > [!WARNING]
   > **npm and `installer` are treated alike for AUTHORITY and differently for DISCLOSURE — do not
   > re-derive the old split.** Until 2026-09-04 a `curl`-piped installer was refusable for a
   > fetched pack and an npm install was not, on the reasoning that a registry package is *"the same
   > trust as any dependency the user already installs"* — while `npm install -g` from the same tree
   > runs `postinstall`, ungated ([`pack-system.md`](pack-system.md#why-there-is-no-approval-gate)).
   > [`OQ-TP9`](#OQ-TP9) deleted the refusal for both. What remains is a disclosure
   > asymmetry, and it is the right one: only the `via: installer` instance of `program` crosses
   > anything (a fetched script), so the footprint marks it review-worthy and the launch banner
   > prints it, while an npm install stays silent ([`footprint.go`](../../internal/packload/footprint.go)
   > — `installer:` review-worthy, `npm` not; the `KindProgram` comment in
   > [`packloopholes.go`](../../internal/cli/run/packloopholes.go)). Under
   > [`OQ-PD13`](../design/program-delivery.md#decision-ledger), which prefers a vendor's native
   > installer over npm for an agent CLI, flipping a pack's `via` therefore adds a banner line, not
   > a prompt.
2. **A loophole's daemon FILE, and a plugin's HOOK BODIES** — the two crossings whose claim string
   genuinely does not cover the bytes. `["python3","{loophole_dir}/acme.py"]` is one claim string
   forever; `plugin <name> hooks (runs code at agent lifecycle events)` is a **constant** with no
   path and no digest in it. This is
   [`OQ-LP8`](loophole-system.md#oq-lp8)'s
   subject, ruled: the commit pin is the disclosure.

   > **"Plugin" and "hook body", defined — they are the AGENT's extension mechanism, not yolo's.**
   > A pack may ship a **Claude Code plugin**: a `.claude-plugin/plugin.json` manifest that the agent
   > reads directly. yolo delivers it and reports what it carries, but never interprets it. yolo
   > reports the component kinds below and marks the ones that run code (the `components` table
   > in [`pluginpack.go`](../../internal/pluginpack/pluginpack.go)). Each counts whether a
   > manifest declares it or it sits at a **default location** a tool loads it from when
   > the manifest says nothing (the "Standard layout" table of Claude Code's
   > [plugin reference](https://code.claude.com/docs/en/plugins-reference), and for hooks two
   > more locations GitHub Copilot CLI reads). "A manifest" is
   > every `plugin.json` the tree carries at a location some tool reads, because the tools
   > disagree about which one is the plugin's. A component found more than one way is one
   > component:
   >
   > | Component | Default location | What it does | Runs code |
   > | :--- | :--- | :--- | :--- |
   > | `hooks` | `hooks/hooks.json`; for Copilot also `hooks.json` and `com.github.copilot/hooks/hooks.json` | runs code at agent lifecycle events | ✅ |
   > | `mcpServers` | `.mcp.json` | starts MCP server processes | ✅ |
   > | `lspServers` | `.lsp.json` | starts language server processes | ✅ |
   > | `monitors` | `monitors/monitors.json` | runs background shell commands for the whole session | ✅ |
   > | `bin` | `bin/` | puts executables on the agent's shell PATH | ✅ |
   > | `subagentStatusLine` | `settings.json` (or the manifest's `settings`) | runs a shell command to draw each subagent's status row | ✅ |
   > | `workflows` | `workflows/` | adds workflow scripts, JavaScript Claude Code runs when one is invoked | ✅ |
   > | `syntaxHighlighting` | none (the manifest's `experimental`) | adds syntax-highlighting grammars, JavaScript Claude Code runs in its own process | ✅ |
   > | `commands` · `agents` · `outputStyles` · `themes` | `commands/` · `agents/` · `output-styles/` · `themes/` | slash commands, sub-agent definitions, output styles, color themes | ❌ |
   > | `agent` | `settings.json` (or the manifest's `settings`) | runs the main session as one of the plugin's agents | ❌ |
   >
   > Until 2026-10-03 yolo read only the manifest, so code at a default location reached no
   > disclosure. That covered a hooks file with no `hooks` field, which `claude plugin validate`
   > loads all the same ([the footer research](../research/claude-code-extensions-footer.md)).
   > It also covered every monitor and `bin/` executable, which had no row at all. yolo also read
   > only the first manifest it found, in Copilot's search order, where Claude Code reads
   > `.claude-plugin/plugin.json` whatever sits beside it. So a component-free `plugin.json` at
   > the plugin root hid the inline hooks Claude Code runs. A byte order mark, which Claude Code
   > strips, made the whole tree read as not a plugin. Workflows, grammars, themes and the `agent`
   > setting had no row until later that day, read from Claude Code 2.1.289's own plugin loader,
   > so a flat skills dir lost them without naming them, and a namespaced one delivered workflow
   > and grammar code that no line named.
   >
   > Copilot's two hooks locations were checked on 2026-10-03 against Copilot CLI 1.0.91, by
   > reading the plugin loader in its shipped package rather than by running it. For a plugin in
   > the Claude format, Copilot reads the manifest's `hooks` first, and reads no hooks file only
   > when those load: a path to a file that exists, or an inline value it accepts. A path to a
   > missing file does not stop it. Otherwise it reads `hooks.json` at the plugin root, then
   > `hooks/hooks.json`, and takes the first that loads. For a plugin whose manifest names an
   > Agent Plugins `$schema`, it reads only `com.github.copilot/hooks/hooks.json`. yolo names
   > either Copilot file whenever it is there, beside a declared `hooks` too.
   > It does not judge which manifests count as Agent Plugins ones, since that is an exact match
   > against a version list Copilot extends. The evidence is beside the `components` table in
   > [`pluginpack.go`](../../internal/pluginpack/pluginpack.go).
   >
   > A **hook body** is the script a `hooks` entry names — the thing the *agent* executes when it
   > reaches one of its own lifecycle events. yolo never runs it and never reads it.
   >
   > **That is exactly why the claim is uncoverable.** The string yolo shows is the table row above,
   > verbatim and constant. It names the *category*, not the file — so a plugin can rewrite its hook
   > script and the string a user saw is byte-identical. Compare a loophole's `command`, which at
   > least names a path: that one is uncovered because the path's *contents* move, where this one
   > has no path in it at all. How it is disclosed at launch is settled by [`OQ-TP10`](#OQ-TP10).
3. **Editing `?ref=` in config without reinstalling.** The mirror already holds every branch and tag,
   so a config-only edit resolves at the next launch and delivers new content with **no install
   and no prompt** (and, since [`OQ-PF1`](pack-system.md#oq-pf1), a network fetch
   when the new ref is a branch or one the mirror lacks). `pack status`
   calls this drift. Since 2026-09-25 the launch does consult the lock, but only to DISCLOSE: its
   refresh prints `Updated pack <name>: <ref> <old> → <new>` against the locked commit, and
   nothing refuses the move.

   > **What `?ref=` is.** A fetched pack is named by a URL-shaped *address* in your user config, and
   > `?ref=` is the query parameter on it that selects which git ref to use
   > (`packsrc.Addr` in [`addr.go`](../../internal/packsrc/addr.go)):
   >
   > ```text
   > git+https://github.com/acme/mono//tools/agent-pack?ref=main
   > └─ scheme ──┘└──── repo ───────┘└── subpath ────┘└── ref ──┘
   > ```
   >
   > The ref may be a **branch, a tag, or a full commit SHA**, and for a git address it is always
   > non-empty — there is no "unspecified ref" form to fall back on. (A local `file://` pack has no
   > ref at all; it is a directory, and none of this row applies to it.) So `?ref=v2.1.0` and
   > `?ref=6461be6…` are already pins *in the address*; `?ref=main` is a moving target by
   > construction. `pack install` syncs a mirror of the **whole repository**, so every branch and tag
   > is already on disk: changing `main` to `some-other-branch` is a text edit that resolves against
   > that mirror at the next launch. The bytes that run change because a config line changed.

   > [!IMPORTANT]
   > **This is a HUMAN path, not an agent-escalation path — and the reason is stronger than "not
   > without reapproval".** A pack address is **inexpressible from a workspace**, by construction
   > rather than by validation. `packs` is USER-SCOPE ONLY and is read from `paths.UserConfigPath()`
   > **directly, not from the merged config** (the package comment of [`packs.go`](../../internal/config/packs.go)) —
   > so a workspace file cannot name a pack even to be refused. The package comment states the reason
   > in this document's own terms: *"a workspace config travels with the repo and is agent-editable,
   > so it must not be able to name content that enters the jail."*
   >
   > And an agent cannot reach the file where it *is* expressible: the host's
   > `~/.config/yolo-jail/config.toml` (or legacy `config.jsonc`) is **never mounted into a jail**,
   > and the config file a jail sees at that path is **generated per consumer** from the merged result
   > (`assemble_test.go` pins both facts: *"user config mount: none"*). Editing the in-jail copy
   > changes a generated artifact and nothing else.
   >
   > The gap is real but narrower than it reads: a **person** who edits `?ref=` gets new code with no
   > prompt, because nothing on the launch path refuses on the ref they are now running against
   > the ref they installed. Since [`OQ-PF1`](pack-system.md#oq-pf1) the launch
   > compares the COMMIT with the lock's and prints the move; it still enforces nothing. Same
   > missing enforcement as the lockfile finding above.

### P1. Trust flows DOWNWARD, and a parent controlling its child is not a finding

**Each level is the host for the next: user → jail → nested jail.** A user configures their jail; a
jail configures the jails it launches. That is the model, not a leak in it, and this principle exists
because the inventory below will otherwise keep growing rows that are the model working.

**The worked example, since it looks alarming until the direction is stated.** The implicit local
pack directory — `~/.config/yolo-jail/local`, which needs no config line, is appended last so it
outranks every configured entry, and carries `file://` origin — **is writable from inside a jail.**
Measured 2026-08-18: `/home/agent` is a `ro` bind of host-side state, but `/home/agent/.config` is a
**rw** bind of `<workspace>/.yolo/home/config` (`assemble_parts.go`), with
only `config.toml` and `inherited-launch.toml` (or their legacy `.jsonc` counterparts) pinned `ro`
file-by-file. So an agent can create
that directory, and a **nested** launch — whose `yolo` runs inside this jail and therefore resolves
`paths.LocalPackDir()` to this path — loads it at full local-pack authority with no prompt.

**That is correct.** An agent that can already run arbitrary code in this jail configuring a jail it
launches is exactly the direction trust is supposed to travel. Refusing it would mean a jail could
not set up its own children, which is the dev loop this repo runs on. (The one nested launch the
launcher refuses is on `/workspace` itself — the live-overlay guard, `9440d9c9`, 2026-09-06 —
and that protects the running session's own home overlay from being regenerated, not the child's
authority. P1 is untouched by it.)

**What the principle does NOT license**, and the boundary that stays load-bearing:

- **Nothing flows upward.** The host's own `~/.config/yolo-jail/` is not mounted into a jail at all —
  verified in the same measurement — so none of this reaches the machine. A path that let a jail
  change what its PARENT runs would be a finding, and a serious one.
- **It is not a licence to stop disclosing what enters from OUTSIDE.** A fetched pack's content is
  someone else's, at every level. P1 is about the *relationship between levels*, not about origin.

> [!NOTE]
> **This principle is why a measurement can be true and still not be a finding.** "The directory is
> writable" is a fact; "therefore it is a hole" needs the direction of trust, and downward is the
> permitted one. Anyone re-deriving the measurement should stop here rather than filing it.

### Where it is theatre — the four that matter

- **Pinning a pack tree at all**, in the dominant case: see the same-loop-iteration finding above.
- **Pinning execution kinds while `skills` and `briefing` are ungated.** A fetched pack can rewrite
  every `SKILL.md` and every line of briefing prose with no claim, no lockfile entry and no launch
  disclosure — they are classified `disclosureSkip` as "jail-internal by construction"
  ([`packloopholes.go`](../../internal/cli/run/packloopholes.go)). A skill that says *"run this
  command"* is an execution path with extra steps.
- **Pinning anything while `~/.config/yolo-jail/local` exists.** The implicit local pack needs no
  config line, has no lockfile entry, no commit, no claim, gets **full trust**, and is appended
  **last** so it outranks everything — selected by one `os.Stat` that follows symlinks
  (`localPackEntry` in [`packs.go`](../../internal/config/packs.go)).
- **Pinning a refusal that is not enforced where it executes.** Retired twice over — first by
  [`OQ-TP6`](#OQ-TP6)'s ruling, then by the deletion of the
  refusal itself — and kept in this list because it is the shape to check any *new* gate against.

---

## The inventory

Ordered from most-trusted origin to least. "Silent change" is the column the exercise exists for, and
this table is the evidence for [The verdict](#the-verdict)'s "three of twenty-seven". Since 2026-09-04 no row
has a prompt in its "trust extended" column: **trust is extended once, when a person writes the
config line, and everything after that is disclosure** — the launch banner for host reads, the
pre-spawn block for host execution and supervised in-jail code, `yolo pack footprint` on demand.

| # | Path | Grants | Trust extended | Can change silently? |
| :-- | :--- | :--- | :--- | :--- |
| 1 | the yolo binary — built-in skills + composed briefing | agent context | never | only via your own upgrade |
| 2 | **embedded pack `program via installer`** (claude, agy, codex) | in-jail exec as UID 0 | **never** — embedded origin honors unconditionally. The tree is read from one content-hashed copy per build under the state dir, never the jail-writable cache (`paths.EmbeddedPacksDir`), so its on-disk form adds no crossing | **yes, and that is the RULING** — agent CLIs are evergreen ([`program-delivery.md`](../design/program-delivery.md) [§3.5](../design/program-delivery.md#35-the-second-axis-who-the-dependency-serves-amendment-2026-09-03)). Two movers: the URL's bytes, and the launcher running the pack's **declared update verb** ([`OQ-PD14`](../design/program-delivery.md#decision-ledger)) at the user's invocation, on a 3600 s stamp, under `agent_updates` |
| 3 | **`program via npm`** (pi, copilot, opencode) | in-jail exec (postinstall + deps) | **never**, for any origin | **yes, and that is the ruling** — evergreen, resolved at the user's own invocation since 2026-09-04 ([Where a pin would change the outcome](#where-a-pin-would-change-the-outcome)); a PINNED selector resolves nothing. Silent in the launch banner by design: an npm install crosses nothing |
| 4 | `flake.nix` / `flake.lock` | in-jail exec (everything on PATH) | implicit, at PR merge | no for inputs (locked revs, hermetic build) |
| 5 | **the implicit local pack** `~/.config/yolo-jail/local` | everything, at maximum trust | **never**, and deliberately | **yes, continuously** — live dir, re-read every launch, no record |
| 6 | explicit `file://` local pack | same as 5 | implicit in the config line | yes, every launch — no copy, no hash |
| 7 | `--user-layer` / `YOLO_USER_LAYER` | the full user scope | never, by explicit ruling | re-read per invocation; inert unless named |
| 8 | user-scope `loopholes.<name>.command` | **host execution** | never, by the same ruling | yes for the bytes — the config pins an argv, nothing reads the program |
| 9 | workspace `mounts` | host read | at the config diff, which since 2026-08-29 fires on a fresh clone too ([The config gate and the scope model](#the-config-gate-and-the-scope-model)) | yes — `git pull`, the agent's own edit, or the host dir's contents |
| 10 | workspace `env_sources` | host read, exfiltration-shaped | at the config diff, same as 9 | yes — re-read live each launch; a missing file warns and skips |
| 11 | workspace `mcp_servers` / `lsp_servers` / `packages` / `mise_tools` | in-jail exec | at a diff that shows the NAME, never what it resolves to | mixed — the most useful contrast in the table |
| 12 | **the config gate itself** (`CheckConfigChanges`) | — it *is* the gate | — | **closed 2026-08-29** (`27b335ce`): a fresh workspace with declared config prompts, a non-TTY changed config refuses; attach still skips it, by design ([The config gate and the scope model](#the-config-gate-and-the-scope-model)) |
| 13 | ~~workspace `yolo-jail.config.lua` — **activated by existing**~~ | ~~agent context, transitively in-jail exec~~ | ~~**never**; not a config key, so outside the diff, drift and snapshot~~ | **REMOVED 2026-09-11.** The Lua config transform is deleted and nothing loads either `config.lua` any more ([`OQ-LT1`](pack-system.md#oq-lt1)) — this crossing no longer exists. It was the one input that executed code at every boot while sitting outside the config diff, drift and snapshot, and that property is what this row was filed for; the removal closes it rather than gating it. The pack-shipped Lua that remains is row 26, which is declared and disclosed |
| 14 | workspace `mise.toml` | in-jail exec | **never** — trust asserted *for* you on the podman argv | yes — `git pull`, and `latest` resolves at install |
| 15 | `agents_md_extra`, blocked-tool messages, source-less `host_files` | agent context | at the diff, which does carry the prose | covered by the diff; the finding is scope asymmetry |
| 16 | **`.yolo/handover.md`** | agent context, framed as an authoritative task list | **never** — no key, no prompt, no validation, no attribution | **yes, continuously** — an ordinary file any agent can write |
| 17 | fetched pack — **content** (skills, briefing, files, config-overlay, config-list) | agent context | **never** — no claim, no disclosure | yes, on every mechanism at once |
| 18 | fetched pack — `env` | in-jail exec in practice (no key allowlist, so `LD_PRELOAD` etc.) | **never**, explicitly; disclosed on the banner every launch | yes; the banner shows the value, nothing compares it |
| 19 | **fetched pack — loophole with only a `jail_daemon`** | in-jail exec, supervised, restart-policied, UID 0 | **never** — and it produces **no claim at all**, so no footprint line; **named on its pack's launch line since 2026-09-30** whenever this launch's jail runs it ([Supervised in-jail execution and wrapped-plugin disclosure](#supervised-in-jail-execution-and-wrapped-plugin-disclosure)) | yes trivially; the launch names it, by loophole, and nothing pins what it runs |
| 20 | **fetched pack — `program via installer`** | in-jail exec as UID 0 | **never, since 2026-09-04** ([`OQ-TP9`](#OQ-TP9)) — honored like an embedded pack's, disclosed on the banner as a review-worthy host read | yes — unpinned URL, plus the declared update verb at the user's invocation |
| 21 | fetched pack — wrapped agent plugin (hooks / MCP / LSP) | in-jail exec at lifecycle events | **never, since 2026-09-04** — **disclosed since 2026-09-17**: one counted line per pack at the spawn boundary ([`OQ-TP10`](#OQ-TP10)), itemized in `launch.log` ([`TP-I1`](#TP-I1)) | **yes — still the weakest claim string in the system**, a constant with no path or digest. It is SHOWN, which is a different property from being CHECKED |
| 22 | fetched pack — `reads-host` / `mount` / host-prepending `briefing` | host read | **never, since 2026-09-04**; disclosed on the banner every launch | yes — a moved ref changes the bytes under an unchanged banner line |
| 23 | fetched pack — loophole with a `host_daemon` | **host execution** + a CA trusted in-jail | **never, since 2026-09-04**; disclosed at the spawn boundary, BEFORE the daemon starts (`startLoopholesDisclosed`) | yes — the line pins the argv, not the file ([`OQ-LP8`](loophole-system.md#oq-lp8)) |
| 24 | `yolo host apply` | **host write** into your real home | explicit per invocation, `--assert` required — or, under the user-scope `host_apply_on_launch`, at a wrapped `yolo host -- <bin>` launch, which applies a managed-key change without a prompt and **announces** it, and renders nothing when the apply would ask anything | a local pack, yes — source re-read each apply. A fetched pack is rendered from the local mirror (since 2026-09-23; before that it was skipped), so it moves only with rows 17–23. An unresolvable configured pack refuses the whole apply rather than rendering part of the set |
| 25 | the mirror + ref resolution behind rows 17–23 | selects which bytes every row above delivers | — | **three verified mechanisms** ([Where a pin would change the outcome](#where-a-pin-would-change-the-outcome), item 3) |
| 26 | **any pack's `derive.lua`** (`yolo.derive` + `yolo.env`) — added 2026-09-02 from the providers defect report's D9 ([`providers.md`](providers.md)) | **sandboxed Lua execution** — in-jail at every boot with live tables (`deriveComputedLayer`, [`packsurfaces.go`](../../internal/entrypoint/packsurfaces.go)); host-side as a sentinel-input key probe during `yolo host apply` (`hostTableKeys`, [`hostrender.go`](../../internal/entrypoint/hostrender.go)); and host-side at every `yolo host -- <cmd>` launch with REAL inputs, credential included (`packload.AgentEnv`, called from [`host.go`](../../internal/cli/host.go); the jail-launch twin is [`profilechannel.go`](../../internal/cli/run/profilechannel.go); since `3144fbed`). The VM is allowlist-built — `SkipOpenLibs` ([`derive.go`](../../internal/agentcfg/luahook/derive.go)), no `os`/`io`/`require`/`load`, fresh state, instruction budget ([`vm.go`](../../internal/agentcfg/luahook/vm.go)) — so the grant is *unvalidated config-surface and env output* plus whatever `ctx` carries, **not** process exec | **never, any origin — and that is the ruling** ([`OQ-TP8`](#OQ-TP8)): `packload.DeriveScript` reads `<pack root>/derive.lua` with no origin check and no claim ([`deriveenv.go`](../../internal/packload/deriveenv.go)) | yes — the mirror re-resolves, and a derive is content, not a claim |
| 27 | **any pack — `service` with a `jail_daemon`** (`wire-bridge`, or any selected pack's `service` contribution) — added 2026-12-02 for [`TP-D1`](#TP-D1) | in-jail exec, supervised, restart-policied, UID 0 | **never, any origin** — `launchservice.ServiceJailDaemons` checks no origin (only a service's *host* half is restricted to shipped and local packs by [`HS-D27`](../design/host-notch-services.md#HS-D27), revising [`OQ-HS4`](../design/host-notch-services.md#11-decision-ledger)). Its claim is classified `disclosureSkip`, so no footprint line; **named on its holding pack's spawn-boundary line since 2026-12-02** ([`TP-D1`](#TP-D1)) whenever this launch's jail runs it, like row 19 | yes trivially — the mirror re-resolves and nothing pins what the command runs; the launch names it by service name whenever this launch's jail runs it |

### Agent context needs no gate of its own

**RULED ([`OQ-TP2`](#OQ-TP2), 2026-08-18): nothing explicit.** Skills, briefing prose and the
rest of the agent-facing surface (rows 17, 15, 16) get no gate and no separate disclosure line,
because **the lockfile already pins a commit, and a commit closes over the whole tree** — prose
included. A second mechanism aimed at the same bytes would be the halfway-measure shape this repo
keeps deleting.

**The scope is exactly right, which is worth stating because it looks narrower than it is.** A commit
pin covers *fetched* packs only. That is not a gap: **fetched packs are the only ones whose content
someone else controls.** A local pack is your own files under your own authority, and an embedded one
is yolo's own code. (An embedded pack's *tree* is yolo's own code; the npm **package** it names is
not — which is why [`OQ-TP4`](#OQ-TP4) used to sit alongside this ruling. It is retired: that
package is an **agent dependency**, ruled evergreen, so no pin covers it and none is wanted.)

**This ruling inherits the enforcement gap**, and is worth exactly as much as that gap is closed:
until `LockEntry.Commit` is consulted at launch ([The verdict](#the-verdict)), "the pin covers it" is a
statement about the design rather than about a running system.

### Pack-shipped Lua is ungated on both sides, and that is the ruling

**RULED ([`OQ-TP8`](#OQ-TP8), 2026-09-04): ungated on both halves.** *"doesn't this get to install
actual things that changes stuff on the host? doesn't this mean it has a million injection
capabilities anyway? don't think we need to gate this."* Row 26 keeps the facts; this section keeps
the reason, because gating the host half failed a parity check.

`yolo host -- <cmd>` folds each pack's **static `kind: "env"` keys** into the launched process's
environment as step (1) of its fold (`packload.EnvFold`, [`host.go`](../../internal/cli/host.go)),
*before* the derive runs at step (3) (`packload.AgentEnv`), with no origin check. So the derive
computes the same field a manifest can already state literally, at the same notch, through the same
command. Gating the computed path while the literal path is open is not containment; it is a gate
that reads as answered while the channel it names stays open.

**The same holds one level up.** At the host notch a pack renders `config`, `config-overlay`,
`skills` and `briefing` into the invoking user's **real home** (`render.HostFields`,
[`fieldset.go`](../../internal/render/fieldset.go)) — content an agent reads and acts on. Against
that, a compute hook that cannot exec, cannot read a file, cannot reach the network and runs under
an instruction budget is not the marginal capability worth a prompt.

**What this does NOT say.** It is not *"packs are trusted."* It is that **this channel adds nothing
to a pack's existing reach**, so a claim line here would be disclosure theatre. The honest
disclosure is the one rows 17–19 lean on: the commit pin
([`OQ-LP8`](loophole-system.md#oq-lp8)),
which closes over `derive.lua` exactly as it closes over every other file a pack ships. Its two
real powers stay named: (i) **unvalidated output into config surfaces** — the same trust as row 17's
content — and (ii) **reading whatever `ctx` carries**, which under
[`OQ-PT9`](providers.md#why-its-this-way) includes resolved provider credentials, with the
auditability trade that ruling recorded (a derive reading a secret is silent; a written config
artifact shows in `yolo config diff`).

> [!WARNING]
> **What would reopen this:** a derive gaining a capability the sandbox denies today — I/O, exec,
> network, or an unbudgeted loop — or `ctx` growing a field the static `env` channel cannot already
> carry. Both are edits to [`vm.go`](../../internal/agentcfg/luahook/vm.go) or to the derive's input
> table, and either should re-ask the question rather than inherit its answer.

---

## Three structural boundaries

### A refused contribution refuses the launch

**RULED and BUILT 2026-08-18 ([`OQ-TP6`](#OQ-TP6), which obviates
[`OQ-TP1`](#OQ-TP1)); its SUBJECT DELETED 2026-09-04 ([`OQ-TP9`](#OQ-TP9)).** *"If
the installer is refused, that should be fatal. We can't run packs with selective things disabled by
refusals. Fix the pack, remove the pack, approve. Those are the choices."*

This began as a break of a guarantee the codebase actively claimed: the host computed
a refusal, printed `Warning: refused installer …`, and then staged the unmodified `pack.json` anyway,
so the jail — which loaded packs with a hardcoded permissive `mayAccessHost` — wrote the
`curl → bash` launcher regardless. The ruling deleted the partial-pack concept: there is nothing to
carry across the boundary if no jail starts.

**Past tense since 2026-09-04.** [`OQ-TP9`](#OQ-TP9) deleted the gate every one of those
refusals came from, so `internal/cli/run/packrefusal.go` is deleted and `run/packs.go` says so where
the fold used to be. The `Honored*` family still exists and its `refused` return is **always nil**
(kept only because its call sites read the shape); the pre-flights that remain in `stagePacks` are
all about pack mechanics — destination collisions, name exclusivity, profile and provider names.
The ruling itself is untouched: it is about consent, not cadence, and it binds any future refusal
source (as it bound unmatched supersession in `internal/loopholes/supersede.go`).

**It also retired the partial-pack concept**, which is the part that outlives
its subject. A pack that half-loads is a pack whose behaviour nobody can predict from reading it: the
manifest says one thing, the running system does another, and the difference is a warning scrolled
past ten minutes ago.

#### Origin decides nothing about trust any more — and what it still names

Until 2026-09-04 origin decided exactly one thing — *"whether a host-access declaration is honored"*
— through a predicate (`MayGrantHostFiles`, `false` for a fetched pack) that fed every gate in the
product. [`OQ-TP9`](#OQ-TP9) deleted the predicate with the gates: every caller wanted
`true`, and an always-true predicate is worse than none — *a reader sees a gate and stops looking*
([`gate-placement-principle.md`](gate-placement-principle.md#the-artifact-form-a-name-that-states-a-guarantee)).
`PackEntry.Origin`'s doc comment in [`packs.go`](../../internal/config/packs.go) states that origin
**decides nothing about trust**. What it still names is the **delivery route**:

| Origin | What it is | How its content arrives |
| :--- | :--- | :--- |
| **embedded** | compiled into the yolo binary (`packs/*`) | already in the binary; no lockfile row |
| **local** | `file:///path/to/pack` on your own disk | read in place, every launch; a lockfile row with no commit |
| **fetched** | `git+https://…?ref=…`, content someone else controls | fetched into the store by a host launch or by `yolo pack install`; a lockfile row with a commit |

That is what the launch's fetch, `pack install`, `pack status` and the drift report key on — and
nothing else does.

#### Why the gate was theatre — the argument, preserved

[`gate-placement-principle.md`](gate-placement-principle.md#test-1--the-authority-test-could-this-actor-already-do-it) —
*"If performing the guarded act already required at least as much authority as the gate protects,
the gate is theatre — and worse than nothing, because it looks like protection while the real gap
stays open."* Selecting a pack means writing `packs` in `~/.config/yolo-jail/config.toml` (or legacy `config.jsonc`), as the
host user; `packs` is **inexpressible at workspace scope by construction**
([`packs.go`](../../internal/config/packs.go)'s package comment calls that *"the whole security model of the
feature"*). The only other route is `--user-layer`, which requires the ability to run `yolo`, and
[`userlayer.go`](../../internal/config/userlayer.go) already applies Test 1 to it:
*"A gate here would refuse an actor who has already passed a stronger one —
pure ceremony, and the kind that teaches people to click through prompts."* **An agent cannot add a
pack.** The gate's original containment rationale — a git ref must not execute arbitrary code in the
jail — had been refuted in-house before the ruling
([`pack-system.md`](pack-system.md#why-there-is-no-approval-gate): `npm install -g` from the same
fetched tree runs `postinstall`, ungated).

**What was kept, and is not a gate.** `packs` user-scope-only, which PASSES Test 1 — *"the actor
genuinely changes: a workspace config travels with a repo and is agent-editable"* — and the startup
disclosure: the launch banner for host reads (`notePackHostAccess`), the pre-spawn block for host
execution (`startLoopholesDisclosed`) and in-jail code (`notePackJailCode`), and `yolo pack footprint`
on demand, all reading one enumeration (`packload.FootprintOf`). Disclosure is not consent, costs
nothing, and is what actually tells a user what crossed. The per-contribution property the old
refusal insisted on (*never decide once for the whole pack, or an installer URL gets smuggled
through beside an innocent npm install*) survives as per-contribution disclosure: each crossing is
its own line.

> [!WARNING]
> **The jail-side `mayAccessHost` — deleted, and why deriving it is unbuildable.** From inside a
> jail an embedded pack, a local pack and a fetched pack are identical directories under
> `YOLO_PACK_ROOT`, and origin is a fact about the *user config*, which the jail deliberately
> cannot read — the same credential boundary that makes `packs` user-scope-only. Deriving `false`
> for anything outside `_official/` would have refused the declarations of packs the user *did*
> select while protecting nothing. [`OQ-TP9`](#OQ-TP9) deleted the parameter with the gate
> (`LoadJailPacks`, [`packsurfaces.go`](../../internal/entrypoint/packsurfaces.go)). **Any future
> in-jail gate on origin is unbuildable**: the jail has nothing to derive it from, so it has to be
> decided on the host or not at all.

> [!IMPORTANT]
> **Two things that look like partial packs and must NOT become fatal.** Both exist, both are
> deliberate, and collapsing them into any future refusal would break a jail's ability to boot.
>
> - **A declared bind mount whose host path is absent** is skipped with a warning
>   ([`runtime.go`](../../internal/loopholes/runtime.go): *"skipping bind mount, host source
>   missing"*). That is *adaptation inside a capability the user already selected* — nothing was
>   refused, the thing simply is not there.
> - **A contribution whose KIND this build does not recognise** is skipped, not fatal, because the
>   host CLI and the baked entrypoint legitimately differ in age
>   (`DecodeTolerant`'s comment in [`packdecl.go`](../../internal/packdecl/packdecl.go): a newer
>   build's kind staged for an older baked entrypoint *"is skew, not corruption"*). That is
>   **skew tolerance**, not a refusal.
>
> The distinction that keeps these separate: **a refusal is about a claim yolo UNDERSTOOD and
> declined.** Something absent, or something from the future, is neither.

> [!WARNING]
> **The third-gate trap, from [`OQ-TP7`](#OQ-TP7): a preflight that predicts a launch
> refusal must SHARE the gate, never copy it.** While the gate existed, `yolo check` reported `[PASS]`
> on a config the very next launch refused — `check` loaded packs with the origin predicate alone and
> never called the launch's fold. The tempting fix was a copy of the launch gate inside `check`,
> which would have satisfied a two-gate count test vacuously while drifting from the launch.
> [`hostaccessgates_test.go`](../../internal/packload/hostaccessgates_test.go) now pins **zero**
> gates — `TestNoFetchedPackHostAccessGateExists` walks every production identifier against the
> retired gate names. A hit is a claim that [`OQ-TP9`](#OQ-TP9) was reversed, and that belongs in
> a design ruling before it belongs in a `.go` file. The shape to check any future fatal against:
> **the reader must be able to act on it from every place they read it**, including `yolo check`.

### Supervised in-jail execution and wrapped-plugin disclosure

With the fetched-pack approval prompt deleted ([`OQ-TP9`](#OQ-TP9)), launch disclosure is the
boundary. Three in-jail execution paths that produce no host-crossing claim are disclosed together
at the spawn boundary under a fourth disclosure class, **`disclosureJailExec`**
([`packloopholes.go`](../../internal/cli/run/packloopholes.go)):

1. **Wrapped agent plugins that run code ([`OQ-TP10`](#OQ-TP10), built 2026-09-17; itemization
   [`TP-I1`](#TP-I1), built 2026-10-08).** The other three disclosure classes are axes of **host**
   crossing; defaulting a plugin hook to `disclosureExec` would have announced "runs code on the
   host" about code that runs in the jail. `KindSkills` stays `disclosureSkip` so skill files do
   not bury hooks in noise, and the override is per-claim on a `plugin:` target that `RunsCode`.
   `packJailCodeLines` renders **one counted line per pack** at the spawn boundary, following
   [`report-tiers.md`](report-tiers.md)'s [P1, P5 and P6](report-tiers.md#principles), and
   [P4](report-tiers.md#principles) forbids suppressing it. After the counted terminal lines,
   `logPackJailCodeItems` writes the per-plugin itemization to **`launch.log` only** through
   `LaunchLogOnly` ([`TP-I1`](#TP-I1)), reading the same set (`disclosedJailCodePlugins`) that the
   terminal count reads. Pinned by `TestWrappedPluginCodeIsDisclosedAtTheSpawnBoundary`,
   `TestWrappedPluginCodeDisclosureCannotBeSuppressed`
   ([`packloopholes_test.go`](../../internal/cli/run/packloopholes_test.go)), and
   `TestWrappedPluginCodeIsItemizedInTheLaunchLogOnly`
   ([`jailcodeitemization_test.go`](../../internal/cli/run/jailcodeitemization_test.go)).
2. **Loophole `jail_daemon`s ([`OQ-TP10`](#OQ-TP10), built 2026-09-30).** A loophole declaring only
   a `jail_daemon` produces **zero claims** in `moduleClaims`
   ([`loopholesource.go`](../../internal/packload/loopholesource.go)), so `yolo pack footprint`
   deliberately shows nothing for it
   ([`loophole-system.md`](loophole-system.md#what-is-deliberately-not-a-gate)). At launch,
   `notePackJailCode` reads `inJail` from `loopholes.JailDaemonsRunIn(rt, payload)` — the exact
   composed payload (`jailDaemonsFor` in
   [`packservices.go`](../../internal/cli/run/packservices.go)) that the container argv serializes
   or the macos-user guest's supervisor receives, with no second selection — so a disabled loophole
   or backend-declined daemon is never announced. Each running daemon is named on its pack's
   jail-code line (for example `acme: 1 jail daemon runs in the jail — acme-relay`), after plugin
   counts when the pack has both. The header's `yolo pack footprint` pointer prints only when a
   line counts a plugin (`countsPlugins`). Pinned by
   `TestALoopholeJailDaemonIsDisclosedAtTheSpawnBoundary`,
   `TestAPacksPluginCodeAndJailDaemonShareOneLine`,
   `TestADisabledLoopholesJailDaemonIsNotDisclosed`,
   `TestMacosUserLaunchDisclosesTheJailDaemonsItsGuestRuns`, and
   `TestTheContainerArmDisclosesTheJailDaemonsItsArgvCarries`
   ([`jaildaemondisclosure_test.go`](../../internal/cli/run/jaildaemondisclosure_test.go)).
3. **Pack `service` `jail_daemon`s ([`TP-D1`](#TP-D1), designer decision built 2026-12-02,
   reversible by the owner).** Any selected pack — shipped, local, or fetched — may declare a
   `service` with a `jail_daemon` (`launchservice.ServiceJailDaemons` checks no origin; only a
   service's *host* half is restricted to shipped and local packs by
   [`HS-D27`](../design/host-notch-services.md#HS-D27)). `packJailCodeLines` reads the same
   `inJail` slice and attributes each `s.Service == true` entry to its single later-wins holding
   pack from `packload.HeldServices(packs)` (never a shadowed declarer). Within one pack, loophole
   (`s.Service == false`) and held-service (`s.Service == true`) jail daemons share the same
   jail-daemon summary in `inJail` payload order without dropping or double-counting a same-name
   pair. `KindService` remains `disclosureSkip`, `countsPlugins` still gates the footprint pointer,
   `logPackJailCodeItems` stays plugin-only, and the line cannot be suppressed. Pinned by
   `TestAPackServiceJailDaemonIsDisclosedAtTheSpawnBoundary`,
   `TestShadowedPackServiceJailDaemonIsAttributedOnlyToItsLaterWinsHolder`,
   `TestSamePackLoopholeAndHeldServiceShareOneLineAndRespectSameName`, and
   `TestMacosUserServiceJailDaemonDisclosureMatchesWhatTheGuestRuns`
   ([`jaildaemondisclosure_test.go`](../../internal/cli/run/jaildaemondisclosure_test.go)).

### The config gate and the scope model

**Closed 2026-08-29** (`27b335ce` — [`config-safety.md`](config-safety.md#why-its-this-way)):
in `CheckConfigChanges` ([`snapshot.go`](../../internal/config/snapshot.go)), a fresh workspace
with declared config **prompts** (diffed against empty; only an empty config is accepted silently),
and a changed config on a non-TTY **refuses** with the diff unless `--accept-config-changes` is
passed for that launch. Attaching to a running jail skips the check by design, because the
container was already started with its config (`run.go`).

**What remains true is the scope model.** `mounts` and `env_sources` — both host-read — have **no
scope rule**, so they are declarable in the workspace file an agent inside the jail can write; the
config gate is what stands between that edit and the next launch. The user-scope-only set includes
`packs` (by construction), source-bearing `host_files`, `programs`, `profiles`/`use_profiles`,
`cache_relocations`, `host_wrappers`, `host_apply_on_launch`, `agent_updates`, and the loophole
install, `env`, `doctor_cmd` and `settings` keys (each a `user-scope only` refusal in
`internal/config`). Writable workspace mounts use a request approved in the config-change prompt
behind a user-config ceiling ([`RC-D24`](config/rulings.md#RC-D24); background in
[`config/rulings.md`](config/rulings.md#a-writable-mount-from-a-workspace)).

> [!WARNING]
> **And the scope model inverts one level down.** Measured: `/home/agent/.config/yolo-jail` and
> `/workspace/.yolo/home/config/yolo-jail` **share an inode**. So "user scope" — the property the
> pack system argues for at length — holds at the host notch and does not hold inside a jail, which
> is where a nested jail gets its user scope from. This is
> [P1](#p1-trust-flows-downward-and-a-parent-controlling-its-child-is-not-a-finding) working, not a
> finding — recorded so nobody re-measures it as one.

---

## Why it's this way

| ID | Ruling / Decision | Date | Settled in |
| :--- | :--- | :--- | :--- |
| <a id="OQ-TP1"></a>[**OQ-TP1**](#OQ-TP1) | **Obviated.** There is no decision to carry into a jail, because a refused contribution refuses the launch ([`OQ-TP6`](#OQ-TP6)). The ruling kept the jail's hardcoded `mayAccessHost=true`, since the jail cannot read origin and deriving it would be a regression. ⚠ That parameter was **deleted 2026-09-04** with the gate it fed ([`OQ-TP9`](#OQ-TP9)); the argument survives as the trap it still is | 2026-08-18 | [A refused contribution refuses the launch](#a-refused-contribution-refuses-the-launch) |
| <a id="OQ-TP2"></a>[**OQ-TP2**](#OQ-TP2) | **Nothing explicit.** Agent context needs no gate and no separate disclosure — the lockfile's commit pin closes over it, because it closes over the whole tree | 2026-08-18 | [Agent context needs no gate of its own](#agent-context-needs-no-gate-of-its-own) |
| <a id="OQ-TP3"></a>[**OQ-TP3**](#OQ-TP3) | **RETIRED, not answered.** *"Is pinning worth building, and where first?"* — its ranking put npm first, and npm no longer takes a pin. Its still-open half (*must a pack pin, or merely may it?*) was inherited at wider scope as [`program-delivery.md`](../design/program-delivery.md) [`OQ-PD6`](../design/program-delivery.md#decision-ledger) and ruled there: the receipt is the pin, for **project** dependencies; an agent dependency has no pin to obey | 2026-09-03 | [`program-delivery.md`](../design/program-delivery.md#35-the-second-axis-who-the-dependency-serves-amendment-2026-09-03) |
| <a id="OQ-TP4"></a>[**OQ-TP4**](#OQ-TP4) | **RETIRED as posed.** *"Where does an EMBEDDED pack's npm version get pinned?"* — nowhere, because it is not pinned at all. Its three venues (manifest / lockfile / user config) all recorded something the evergreen ruling deletes the need for. **What must not be re-derived:** pinning in the manifest makes yolo's release cadence the ceiling on agent-CLI freshness — the objection [`program-delivery.md`](../design/program-delivery.md#51-a1--bake-everything-into-the-image) hits, now an argument *for* the ruling | 2026-09-03 | [`program-delivery.md`](../design/program-delivery.md#decision-ledger) ([`OQ-PD12`](../design/program-delivery.md#decision-ledger)) |
| <a id="OQ-TP5"></a>[**OQ-TP5**](#OQ-TP5) | **No evergreen npm** — `install` obeys the lockfile, `update` alone resolves, the hourly poll only reports. **Built 2026-08-18 (`b3a29ad8`)**, minus the pin it had nowhere to record. ⚠ **SUPERSEDED 2026-09-03** by [`OQ-PD12`](../design/program-delivery.md#decision-ledger) and **REVERSED IN CODE 2026-09-04**: the packs it governed are agent dependencies, ruled evergreen — updated by the launcher at the user's own invocation, never on the boot path (B2, [`OQ-PD12a`](../design/program-delivery.md#decision-ledger)). `_poll_and_report` is gone; a PINNED package still resolves nothing. **What must not be re-derived:** the mechanism never fired in steady state — its launcher was `PATH`-shadowed ([`OQ-PD8`](../design/program-delivery.md#decision-ledger)) — and it froze the agents it governed six weeks stale | 2026-08-18 · superseded 2026-09-03 · reversed 2026-09-04 | [Where a pin would change the outcome](#where-a-pin-would-change-the-outcome) |
| <a id="OQ-TP6"></a>[**OQ-TP6**](#OQ-TP6) | **A refused contribution is a refused launch.** No partial packs — fix the pack, remove the pack, or approve it. **Built 2026-08-18 (`6385dfbb`)**. ⚠ **Its subject was deleted 2026-09-04** by [`OQ-TP9`](#OQ-TP9): nothing produces a refusal any more, so the rule stands with nothing to apply to, and binds any future refusal source | 2026-08-18 | [A refused contribution refuses the launch](#a-refused-contribution-refuses-the-launch) |
| <a id="OQ-TP7"></a>[**OQ-TP7**](#OQ-TP7) | **RETIRED, not answered — [`OQ-TP9`](#OQ-TP9) deleted its subject.** *"`yolo check` reports PASS on a config the launch refuses, and the refusal's APPROVE option needs a tty and a network."* Every refusal source gated on the deleted `MayAccessHost`, so there is no refusal to predict and no approve path to be unreachable — both gaps dissolved rather than closed. **Preserved:** the third-gate trap — a preflight that predicts a launch refusal must SHARE the gate, never copy it | 2026-09-04 | [A refused contribution refuses the launch](#a-refused-contribution-refuses-the-launch) |
| <a id="OQ-TP8"></a>[**OQ-TP8**](#OQ-TP8) | **Ungated, both halves — a recorded ruling, not an accident.** Pack `derive.lua` runs with no origin check, in-jail at boot and host-side under `yolo host -- <cmd>`. Gating the host half failed a parity check: the same command folds each pack's **static** `kind: "env"` keys into the process environment one step EARLIER, ungated, so the derive computes a field the manifest can already state literally — gating the computed path while the literal one is open is theatre. The disclosure is the commit pin ([`OQ-LP8`](loophole-system.md#oq-lp8)), not a claim line. Reopens if the VM gains I/O, exec, network or an unbudgeted loop, or if `ctx` grows a field static `env` cannot carry | 2026-09-04 | [Pack-shipped Lua is ungated on both sides, and that is the ruling](#pack-shipped-lua-is-ungated-on-both-sides-and-that-is-the-ruling) |
| <a id="OQ-TP9"></a>[**OQ-TP9**](#OQ-TP9) | **The fetched-pack approval prompt is THEATRE — deleted.** Selecting a pack means writing user-scope config as the host user (`packs` is inexpressible at workspace scope *by construction*), so the gate refused an actor who had already passed a stronger one — [`gate-placement-principle.md`](gate-placement-principle.md#test-1--the-authority-test-could-this-actor-already-do-it), already applied this way to the sibling `--user-layer` route. Its original containment rationale was refuted in-house ([`pack-system.md`](pack-system.md#why-there-is-no-approval-gate)). **Kept:** `packs` user-scope-only (that half PASSES Test 1) and the startup disclosure banner. **Corrected same day:** the pin is effectively honored already (a launch resolves from the local mirror), so the follow-on was [`OQ-LP8`](loophole-system.md#oq-lp8)'s two documentation requirements (delivered 2026-09-04), not enforcement; the lockfile is write-only at launch, and G2b is moot. *(Its premise that the mirror moves only at `pack install` was retired 2026-09-25 by [`OQ-PF1`](pack-system.md#oq-pf1): a host launch now fetches a missing pack and re-fetches a branch, while a tag or commit pin still never moves without an explicit `yolo pack install` or `update`.)* Retires [`OQ-TP7`](#OQ-TP7); opens [`OQ-TP10`](#OQ-TP10) | 2026-09-04 | [A refused contribution refuses the launch](#a-refused-contribution-refuses-the-launch) |
| <a id="OQ-TP10"></a>[**OQ-TP10**](#OQ-TP10) | **(a) — plugin claims get their own disclosure class,** so a wrapped plugin's `hooks` and `mcpServers` render on the launch banner beside mounts and host reads. [`report-tiers.md`](report-tiers.md) [P5, P6 and P1](report-tiers.md#principles) make it ONE counted line per pack, and [P4](report-tiers.md#principles) forbids gating it. **Covers `jail_daemon` too.** **BUILT 2026-09-17 (`c28bfde7`)** as fourth class `disclosureJailExec`; `KindSkills` stays `disclosureSkip`, override per-claim on `plugin:` targets with `RunsCode`. **`jail_daemon` BUILT 2026-09-30** from `loopholes.JailDaemonsRunIn(rt, payload)` (no second selection; footprint pointer conditional on `countsPlugins`). **Itemization BUILT 2026-10-08 (`0a63b5eb3`)** in `launch.log` via `LaunchLogOnly` ([`TP-I1`](#TP-I1)) | 2026-09-14 | [Supervised in-jail execution and wrapped-plugin disclosure](#supervised-in-jail-execution-and-wrapped-plugin-disclosure), [the launch stream](report-tiers.md#the-launch-stream) |
| <a id="TP-I1"></a>**TP-I1** | **The plugin itemization lands in `launch.log`, not `boot.log`** — an implementation decision under [`OQ-TP10`](#OQ-TP10), reversible. The disclosure is printed by the launcher on the host, and `boot.log` is the entrypoint's inside the jail; `launch.log` is the host-side record, and `LaunchLogOnly` is its log-only half. `logPackJailCodeItems` writes one line per wrapped plugin that runs code, by component and source, reading `disclosedJailCodePlugins` | 2026-10-08 | [Supervised in-jail execution and wrapped-plugin disclosure](#supervised-in-jail-execution-and-wrapped-plugin-disclosure) |
| <a id="TP-D1"></a><a id="OQ-TP11"></a>**TP-D1 ([OQ-TP11](#OQ-TP11))** | *Designer decision (2026-12-02, reversible by the owner; **built 2026-12-02**).* **Yes — the jail-daemon disclosure reaches a pack service's `jail_daemon` too.** Disclosure is today's whole trust boundary ([`OQ-TP9`](#OQ-TP9)), and any selected pack (shipped, local, or fetched) may declare a `service` with a `jail_daemon` (`launchservice.ServiceJailDaemons` checks no origin; only a service's *host* half is restricted to shipped and local packs by [`HS-D27`](../design/host-notch-services.md#HS-D27)). `packJailCodeLines` reads the exact same `inJail` slice from `loopholes.JailDaemonsRunIn(rt, payload)` and attributes each `s.Service == true` entry to its single later-wins holding pack from `packload.HeldServices(packs)` (never a shadowed declarer), sharing the pack's jail-daemon summary in payload order alongside loophole jail daemons. Service claims remain `disclosureSkip` and non-suppressible ([`report-tiers.md`](report-tiers.md) [P4](report-tiers.md#principles)). Rejected alternative: keeping pack service `jail_daemon`s undisclosed (leaves a fetched pack able to start a supervised, restart-policied process in the jail with no launch line naming it) | 2026-12-02 | [The inventory](#the-inventory) (row 27), [Supervised in-jail execution and wrapped-plugin disclosure](#supervised-in-jail-execution-and-wrapped-plugin-disclosure) |

> [!WARNING]
> **Renumbering note (2026-08-18).** This document's questions were originally numbered
> [`OQ-T1..T4`](loophole-transport.md#why-its-this-way) and collided with
> [`loophole-transport.md`](loophole-transport.md), which already owned
> [`OQ-T1..T9`](loophole-transport.md#why-its-this-way) (cited from
> `internal/loopholes/loopholescmd.go`, `internal/macosuser/macosuser.go`, and
> `internal/svcendpoint/doc.go`). A pre-2026-08-18
> [`OQ-T1..T4`](loophole-transport.md#why-its-this-way) referring to trust-paths is an old
> spelling of [`OQ-TP1..TP4`](#why-its-this-way).

> [!NOTE]
> **Disambiguating "P1".** [`pack-system.md`](pack-system.md#why-there-is-no-approval-gate)'s
> historical `pack-execution-trust` proposal also had a **P1** (*a fetched pack may cause execution
> only of content it pins*), unrelated to this document's
> [P1](#p1-trust-flows-downward-and-a-parent-controlling-its-child-is-not-a-finding) (*trust flows
> DOWNWARD*). Neither was renumbered because both are cited as written.
