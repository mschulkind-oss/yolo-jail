---
status: current
verified: 2026-12-08
summary: "Everything yolo writes for a reader who is not reading its code — printed messages, usage text, the agent briefing and skills, the user guide, the changelog — is written to that reader, in their terms, in plain sentences, and names what to do next."
tags: [principle, cli, ux, errors, docs, writing]
---

# The plain-language principle

**Status:** PRINCIPLE, adopted 2026-11-09. The rules are the owner's: written first for the
changelog in the [`cutting-releases`](../../.pi/skills/cutting-releases/SKILL.md) skill
(2026-10-01 and 2026-11-06), and moved here so every kind of reader-facing text uses one set.

## What it covers

Any text a person or an agent reads without opening yolo's source:

- what yolo prints: refusals, errors, hints, `yolo check` findings, prompts, progress and
  launch lines, `--help` and usage text;
- what an agent reads: the briefing and the built-in skills;
- the [user guide](../../userguide/README.md) and the [changelog](../../CHANGELOG.md).

It does not cover design docs, reference docs, code comments or test names. Their reader has the
repository open, and those docs have their own rules (the `design-doc` and `vantage-docs`
skills).

## The rules

The numbers are stable: the graduated [message audit](../research/message-rewrites/README.md) cites them.

1. **Write to the reader, in their terms.** Say what they can now do, see or must do. Name no
   package, Go symbol, commit hash, or file the reader never touches. A file they do touch
   (`config.toml`, `yolo-jail.toml`) and an exact command are fine.
2. **Be short by cutting ideas, not grammar.** Drop a clause or an explanation the reader does not
   need right now. Never squeeze a sentence into shorthand. Write for a smart reader with no
   context.
3. **Every sentence has a subject and a verb**, headings and bold leads included: "**Agents can
   open pull requests without asking.**", not "**GitHub writes that need no answer.**"
4. **No verb used as a noun.** Say who does what: "an agent writes to GitHub", not "GitHub
   writes"; "when yolo refuses, it lists every command you can run", not "a refusal lists every
   answer".
5. **No noun stacks or headline shorthand.** Unpack "the run-as-you refusal" or "the host-run
   message fixes" into a clause.
6. **No project-internal words.** No decision ids (`OQ-…`, `…-D…`), no design-doc paths, and none
   of the project's own words (notch, doorway, ceiling, floor, surface, contribution, working set,
   keeper, prism) or a setup or loophole name the reader has not met. Use the everyday word, or
   define the term in the same sentence where it first appears.
7. **One idea per sentence.** Split a run-on list chained with commas, semicolons or dashes.
8. **Say what to do, not how it works.** Never explain the internals, why it was designed so, or
   how a bug was found, unless the reader needs it to act.

## Message shape

The rules above say what a message must not contain. These thirteen say how one is shaped. They
are named `S1`–`S13` (the ids are coined here as stable anchors, and the graduated
[message audit](../research/message-rewrites/README.md) cites them). Five designer decisions from
2026-12-02, `MSG-D1`–`MSG-D5`, settled the open questions behind them; the owner may reverse
them.

1. <a id="s1"></a>**S1. Make yolo the subject** when yolo acted, failed or refused: "yolo did not
   start X", not "Not started: X" and not "I did not start X" (`MSG-D1`, because an agent relaying
   "I" is ambiguous).
2. <a id="s2"></a>**S2. Write every line as a sentence:** a capital letter, a verb, and a closing
   period, with `...` ending a progress line instead. "yolo", a command or program name such as
   `podman`, and the clause after a `yolo <verb>:` prefix keep their lowercase (`MSG-D2`, which
   keeps one style with no exceptions).
3. <a id="s3"></a>**S3. Order a refusal in three parts:** what yolo did not do, the reason in one
   clause, then the next step as its own sentence. The step is for the person reading, not for a
   pack author or a yolo developer.
4. <a id="s4"></a>**S4. Put a command the reader should run alone on an indented line** (four spaces
   relative to the message), with no backticks and nothing after it, and leave a command only
   mentioned in passing inline (`MSG-D3`, so it copies cleanly for a person and an agent).
5. <a id="s5"></a>**S5. Show a path under the reader's home with `~`,** show any other path in
   full, including a host path printed inside a jail (where `~` is the jail's home), and never
   print a path relative to yolo's repository (`MSG-D4`).
6. <a id="s6"></a>**S6. Start a verb's error with `yolo <verb>:`,** then a sentence. Launch lines
   carry no prefix, and no message starts with a Go package name or prints a Go type (`MSG-D5`,
   so a transcript shows which subcommand spoke).
7. <a id="s7"></a>**S7. Name a thing by what it does for the reader,** such as "the yolo process
   shutting down the jail" or "a connection to the host's service", never by a project word such as
   keeper, doorway, floor, notch, surface or contribution.
8. <a id="s8"></a>**S8. Print no decision id, design-doc name or repository path.** Link the
   published user guide when the reader needs more and a page exists, and otherwise say nothing
   more.
9. <a id="s9"></a>**S9. Echo a bad value as the reader wrote it,** in the config file's own syntax,
   and name what was expected in that file's words, such as "true or false" or "a table".
10. <a id="s10"></a>**S10. End a sentence where its idea ends.** Do not chain two ideas with an em
    dash, semicolon or colon.
11. <a id="s11"></a>**S11. Say so when only a yolo bug can cause the stop,** then name who can act:
    launch again, and report it at the issues page with `yolo --version`.
12. <a id="s12"></a>**S12. Keep every fact a disclosure discloses,** such as a pid, address or log
    path, and say in the present tense what the thing does for the reader.
13. <a id="s13"></a>**S13. In `yolo check`, make the headline a sentence saying what is wrong,** and
    make the `->` line say what to do, ending "then run yolo check again".

## What overrides shortness

- **Every stop names the next step**
  ([the happy path principle](happy-path-principle.md)). A rewrite may shorten a refusal but
  never drop its command, question, or the person who can act.
- **Keep it true.** The text says exactly what the code does. A short sentence that is false is
  worse than a long one that is true.
- **Advice names a `yolo` verb, not a file to hand-edit** (AGENTS.md, "Config is TOML"). Keep the
  verb's exact spelling, its flags, and any `%s`-style placeholder and what fills it.
- American English.

## Sweep record

The 2026-11-07 six-part message audit ([`docs/research/message-rewrites/README.md`](../research/message-rewrites/README.md),
now `GRADUATED`) drove two completed passes over the codebase:

- **Wrong-today fixes** (false advice, JSON snippets in TOML advice, missing config verbs,
  unreachable branches, formatting bugs): `de5c3a223`, `ad7b7161b`, `90b74519d`, `f610d55a1`,
  `c879f67ed`, `2bbdd801f`, `98feb08a3`, `c0bcff2ff`, and `e4a9a7a85`.
- **Plain-language sweep (`S1`–`S13`):** `47276960d` (`internal/cli`), `023708f2d`
  (`internal/cli/run` and `internal/cli/check`), `4f2f8dd19` (`internal/entrypoint`,
  `internal/jailcontent`, `cmd/*`), `d833fa4a7` (`internal/config*`), `e2051d557` (packs,
  rendering, loopholes, host floor), and `9100b43ac` (brokers, macOS, storage, and remaining
  packages).

## Read it back

Read each line as a reader who has never seen the design docs. If a phrase only makes sense after
reading them, rewrite it.
