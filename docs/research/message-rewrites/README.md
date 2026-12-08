---
title: User-facing message rewrites
status: accepted
stage: GRADUATED
planning-actions: none
date: 2026-11-07
tags: [research, messages, cli, ux, audit]
summary: "A six-part audit of every user- and agent-facing message in yolo (snapshot from 2026-11-07), measured against the plain-language and happy-path principles. Every wrong-today bug, missing config verb, and plain-language sweep across all six partitions has landed; the standing rules (1–8 and S1–S13, MSG-D1–MSG-D5) live in docs/reference/plain-language-principle.md."
---

# User-facing message rewrites

**Status:** GRADUATED, 2026-12-08. The standing rules (`1`–`8` and [`S1`–`S13`](../../reference/plain-language-principle.md#message-shape),
backed by designer decisions `MSG-D1`–`MSG-D5`, reversible by the owner) and the sweep record live
in [`plain-language-principle.md`](../../reference/plain-language-principle.md) (moved in
`7356f0e4a`, which removed `docs/design/message-style.md`). Every wrong-today bug and missing verb
this audit found has landed, and all six sweep parts (`t3`–`t8` of
[the overhaul plan](../../design/anti-slop-and-test-overhaul-plan.md)) have been applied
(`47276960d`, `023708f2d`, `4f2f8dd19`, `d833fa4a7`, `e2051d557`, `9100b43ac`). What stays under
`docs/research/message-rewrites/` is the historical six-part before/after audit archive from
2026-11-07.

This is an audit of every message yolo prints to a person or to an agent, measured against
[the plain-language principle](../../reference/plain-language-principle.md): write to the reader
in their own terms, name no internals, be short, and end every stop with an easy next step (the
[happy path principle](../../reference/happy-path-principle.md)). A "rule N" in the parts is that
principle's rule N.

**It found two kinds of problem, fixed as two separate pieces of work:**

1. **Messages that are wrong** — false advice, advice a TOML config cannot take, formatting bugs,
   text that can never print. These were bugs, fixed first and on their own, from
   [Messages that are wrong today](#messages-that-are-wrong-today) and each part's "Wrong today"
   section. All of them are now fixed.
2. **Messages that are badly written** — true, but not in the plain-language style. This was the
   language sweep, done afterwards, from [the patterns](#patterns-that-recur-across-the-parts)
   and the parts' before/after entries. The style those rewrites follow — voice, the order of a
   refusal, where a command goes, how a path is shown — lives in
   [the message-shape rules](../../reference/plain-language-principle.md#message-shape) (`S1`–`S13`,
   designer decisions `MSG-D1`–`MSG-D5`, reversible by the owner). All six parts have now been
   applied.

Each part below lists messages that broke a rule at the 2026-11-07 snapshot. Each entry gives the
original text ("Before"), the proposed rewrite ("After") and the rule it broke ("Why"). Where a
proposed After conflicted with `S1`–`S13`, the moved rules won.

The audit is a snapshot of the tree on 2026-11-07. Line numbers move as code changes, so treat
each `file:line` as a historical locator.

## The parts

The source was split by package. Each part was read once, then read again to settle what the first
pass left open.

| Part | Covers | Sweep commit |
|---|---|---|
| [CLI commands](cli.md) | `internal/cli` (top level), including `yolo --help`, every command's usage text and `config_ref.txt` | `47276960d` |
| [Launching and `yolo check`](launch-and-check.md) | `internal/cli/run`, `internal/cli/check` | `023708f2d` |
| [Inside the jail](jail-boot.md) | `internal/entrypoint`, `internal/jailcontent` (the briefing and the built-in skills an agent reads), every `cmd/` binary | `4f2f8dd19` |
| [Config](config.md) | `internal/config`, `internal/configedit`, `internal/configmigrate`, `internal/configdoc` | `d833fa4a7` |
| [Packs](packs.md) | `internal/packload`, `packdecl`, `packsrc`, `agentcfg`, `render`, `hostskills`, `loopholes`, `loopholedecl`, `hostfloor` | `e2051d557` |
| [Brokers, macOS and the rest](brokers-macos-rest.md) | every other `internal/` package: the git and GitHub brokers, approvals, `callbroker`, macos-user, images, self-update, auth daemons | `9100b43ac` |

Each part opens with its own patterns: one problem repeated across many messages, with a single
fix for all of them. After that come the individual entries. Each part ends with "Wrong today"
(messages that state something false) and "Not covered" (what its pass did not read).

## Patterns that recur across the parts

The same problems show up in every part. A fix for one is a sweep across the tree, not a rewrite
per file.

- **Old config spellings in advice.** Messages tell the user to edit `config.jsonc` or
  `yolo-jail.jsonc`, or give a JSON snippet, or name a legacy key such as `packages`,
  `env_sources`, `profile` or `loopholes.<name>`. A TOML user is sent to a file they do not have,
  in a syntax their file rejects. The fix is to name a `yolo config set|add|unset` command,
  `yolo active-provider` or `yolo pack add|remove`. Where a message must name a file, use
  `paths.UserConfigDisplayPath()`. Every part has this pattern.
- **Design IDs and repository paths in printed text.** Users see `OQ-…`, `…-D…` and
  `docs/reference/…`. They cannot act on an ID, and most of them have no checkout. Drop the ID,
  and link the published user guide when a link helps.
- **Project words used undefined.** Examples: "notch", "floor", "surface", "contribution",
  "keeper", "doorway", "front", "working set", "Allow once" used as a noun, and "X asks" meaning
  "X needs the human's approval". Say what the thing does instead.
- **Explaining the design instead of giving the fix.** Messages tell the threat model or the
  history of a key ("REMOVED — …", "user-scope only — <reason>") and end with no command.
- **A stop with no real next step.** Examples: "retry" after a failure that repeats every time,
  "relaunch the jail" for internal state the user cannot see, "then: yolo check" appended to about
  50 notes, and `just install` advice given to people who installed from Homebrew or a release
  archive.
- **Code leaking into text.** Go package prefixes, `%T` types, Python-style value echoes, boot
  step names such as `generate_bashrc`, and em-dash run-ons that join several thoughts.

## Messages that are wrong today

Each part's "Wrong today" section gives the details. Every item below has been fixed as a bug:

- **Unusable advice in a TOML config.** Messages gave JSON and `config.jsonc` advice, which a TOML
  config cannot take: `profiles.go` (providers), `prism.go` (the dropped-entry lines), the
  `host_management` advice, the macOS memory guard, the AWS profile refusal, the CA hint, and
  `config_ref.txt`'s examples. *All fixed: `de5c3a223`, `ad7b7161b`, `90b74519d`, `98feb08a3`
  (`internal/packload/profiles.go`, now naming `yolo config set providers.<name>.platform` and
  `active_provider.<agent>`), and `c0bcff2ff` (`internal/cli/config_ref.txt`, rewritten to TOML).*
- **Advice that is false.**
  - The macOS guest refusal named a `loopholes` key that no longer exists. *Fixed in `de5c3a223`.*
  - The jail-mechanics recipe described a host-side loophole "switch" that was retired. *Fixed in `ad7b7161b`.*
  - `yolo-ps` gave its two steps in the wrong order. *Fixed in `ad7b7161b`.*
  - `gitbroker/access.go` said "then relaunch" where the running broker picks up the grant itself. *Fixed in `de5c3a223`.*
  - The `--accept-config-changes` refusal said "THIS LAUNCH ONLY", but the approval is recorded
    for later launches. *Fixed in `90b74519d`.*
  - The briefing's "Limitations" section said authenticated git fails without jail credentials,
    which is false when the broker runs. *Fixed in `ad7b7161b`.*
- **Formatting bugs.**
  - `yolo run --help` listed `--update` twice. *Fixed in `90b74519d`.*
  - `backgroundadvance.go` printed a bare "in .json". *Fixed in `90b74519d`.*
  - `reachability.go:574` printed a sentence that did not parse. *Fixed in `ad7b7161b`.*
  - The tools recipe double-wrapped a sentence in backticks. *Fixed in `ad7b7161b`.*
  - The macOS certificate-trust disclosure got plurals and nouns wrong. *Fixed in `f610d55a1`.*
- **Text that can never print.** The `--add` branches in the brokers and `hostfloor`'s
  `EnsureFresh` were unreachable and deleted. *Fixed in `de5c3a223` and `c879f67ed`.*
- **A wrong cause.** `loopholes/discover.go` reported a missing loophole directory as "outside the
  pack". *Fixed in `c879f67ed`.*

Already fixed before the sweep: `yolo init-user-config` no longer writes `config.jsonc` beside an
existing `config.toml` (commit `2bbdd801f`).

## Calls the parts left open, and how they are settled

The parts left these open. Each followed from a standing rule, so none waited on the owner
(settled 2026-11-09; re-checked 2026-12-03):

1. **Unremovable keys.** `yolo config unset` refused `allow.<pack>.<key>` keys such as
   `allow.github.sets`, so a message about removing one could not name a verb. Advice names a verb
   (AGENTS.md, "Config is TOML"), so `yolo config unset` learned to remove them
   ([brokers-macos-rest.md, Wrong today](brokers-macos-rest.md#wrong-today)). *Fixed in
   `de5c3a223` and `e4a9a7a85` (`isAllowPackSetting` in `internal/cli/configeditverbs.go`).*
2. **No verb for `host_floor`.** The per-pack `host_floor` opt-out had no verb either, because
   the schema had only the top-level key. Same rule, same fix: the verb learned the per-pack key
   ([launch-and-check.md, Wrong today](launch-and-check.md#wrong-today)). *Fixed in `90b74519d`
   (`yolo config set host_floor.<pack> false --user`, `config.HostFloorLeaveOutCommand` in
   `internal/config/hostfloor.go`).*
3. **Skill-file cuts.** The two built-in skills and the skills briefing are agent-facing text, so
   rules 6 and 8 apply: cut history and internals an agent does not need to act
   ([jail-boot.md](jail-boot.md)). *Applied in `4f2f8dd19`.*
4. **Bug-only refusals.** A refusal only a yolo bug can cause ends by saying so and linking the
   issues page: the [happy path principle](../../reference/happy-path-principle.md) requires
   naming who can act ([jail-boot.md](jail-boot.md)), now also codified as rule
   [`S11`](../../reference/plain-language-principle.md#s11). *Applied in the six sweep commits
   above.*
5. **Two unconfirmed facts** behind rewrites, verified against the tree on 2026-12-03:
   - **Overlay file naming** (`internal/packoverlay/conventional.go`, `conventionalIdentity`):
     conventional overlay files are named `<agent>-<surface>[@<profile>].<ext>` with `.jsonc`,
     `.json`, `.toml`, `.yaml` or `.yml` matching the surface's owner codec, `<agent>-<surface>`
     from `overlaySlug` (`/` replaced by `-`), and an optional single non-empty `@<profile>`.
   - **CA disclosure** (`internal/macosuser/cabundle.go`, `applyCATrust`, called from
     `internal/macosuser/runplan.go`): yes, `env.set.SSL_CERT_FILE` feeds into `sandboxEnv`,
     which `applyCATrust` reads via `callerCABundle(env)` as `follows`, so the other four TLS
     variables follow it.

## Follow-ups outside the messages

- **A possible bug (fixed):** `legacyFromDeclaration` in `internal/entrypoint/hostbriefing.go`
  now reads `pack.toml` alongside `pack.json` via `legacyFromTOMLDeclaration` (*fixed in
  `ad7b7161b`*).
- **Rewrite texts left between parts:** each part's "Not covered" section lists texts whose
  owning package another part did not read in full. Examples are `internal/changetiming/changetiming.go`,
  `internal/render/modes.go`, `internal/cli/run/mechanicsfacts.go` and
  `internal/cli/run/workspaceskills.go` (all still present on 2026-12-03). Pick them up with the
  sweep for their pattern.
- **The config reference** (`internal/cli/config_ref.txt`) has been rewritten with TOML as the
  primary form and a legacy JSONC section at the end (*done in `c0bcff2ff`*), covering that
  file's entries in [cli.md](cli.md).

## How the audit was checked

- **Citations:** every `file:line` in the six parts was checked to name an existing file and a
  line inside it. Two wrong citations were found and fixed.
- **Quotes:** for each entry whose "Before" block holds a plain run of words, three consecutive
  words were looked up in the cited file. All but three matched. Those three are strings the code
  assembles at runtime, and each was confirmed by hand.
- **Not checked:** the rewrites themselves have not been reviewed against every caller of the code
  they reword.
