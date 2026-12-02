---
title: "How a yolo message reads: fifteen real messages, rewritten in one style"
date: 2026-11-09
status: accepted
stage: DECIDED
next: "Move the thirteen settled style rules (S1–S13, backed by designer decisions MSG-D1–MSG-D5) into docs/reference/plain-language-principle.md, delete this design doc, and apply the rules across the language sweep in docs/research/message-rewrites/README.md"
tags: [design, messages, cli, ux, writing, style]
summary: "The plain-language principle says what a message must not contain. It does not say how one is shaped: who the subject is, how a refusal is ordered, where a command goes, how a path is shown, how a line starts and ends. This doc picks fifteen real messages from the tree, one per style question, rewrites each in one settled style, and lists the thirteen rules (S1–S13) those rewrites imply. Designer decisions MSG-D1–MSG-D5 (2026-12-02, reversible by the owner) settle OQ-MS1–OQ-MS5."
---

# How a yolo message reads: fifteen real messages, rewritten in one style

**Status:** 2026-12-02 (audited against `57b2a0c76b97`). Nothing built. Every "Before" was re-verified
verbatim against `57b2a0c76b97`; line numbers in the table below match that commit.
[OQ-MS1](#OQ-MS1)–[OQ-MS5](#OQ-MS5) are settled 2026-12-02 as designer decisions
[MSG-D1](#MSG-D1)–[MSG-D5](#MSG-D5) (reversible by the owner).

> **In short.** The message audit already says what a message must not contain. This doc settles
> shape: one voice, one order for a refusal, one place for a command, one way to show a path.
> Fifteen real messages, each rewritten in one style, anchor thirteen concrete rules for the
> language sweep.

**Why it matters.** About 1,100 messages are waiting on the
[language sweep](../research/message-rewrites/README.md). An agent doing that sweep from the
[plain-language principle](../reference/plain-language-principle.md) alone makes these choices once per
message, and today's code shows the result: "yolo did not", "Not started:", "opened the", "pack %s",
`~/…` and absolute paths, all in one launch.

**The shape.** [Fifteen samples](#the-samples), each a style question; [the rules](#the-rules-the-samples-imply)
they imply; the [Decision Ledger](#decision-ledger) recording the five settled style choices.

**Start at [the rules](#the-rules-the-samples-imply)** — each rule links back to the sample that
demonstrates it, and the [Decision Ledger](#decision-ledger) records the five choices the owner may
still overturn.

**Needs your ruling:** None. Every question is settled ([Decision Ledger](#decision-ledger));
[MSG-D1](#MSG-D1)–[MSG-D5](#MSG-D5) are designer decisions (settling
[OQ-MS1](#OQ-MS1)–[OQ-MS5](#OQ-MS5) on 2026-12-02) that the owner may overturn.

**Reads with:** [`plain-language-principle.md`](../reference/plain-language-principle.md) (rules 1–8
on content, which this doc does not repeat), [`happy-path-principle.md`](../reference/happy-path-principle.md)
(every stop names the next step), [the message audit](../research/message-rewrites/README.md) (the
~1,100 messages this style will be applied to), and [`docs-website.md#OQ-DW3`](docs-website.md#OQ-DW3)
(still open on whether runtime messages print the published guide's URL instead of a `userguide/`
path; [S8](#s8) stays compatible with it).

---

## What this decides, and what it does not

This doc decides the **shape** of a message: its subject, its order, its punctuation, and how it shows
a command, a path, a value or a check finding. The plain-language principle already decides the
**content** — no internal words, no decision ids, one idea per sentence, say what to do. Where a
sample breaks a content rule, the After fixes that too, and the rule column names it.

It does not cover:

- rewriting the other ~1,085 messages — that is the language sweep, done after the rules are ruled;
- `--help` and usage-text layout, the briefing and skills, the changelog — same principle, different
  shapes, out of scope here;
- color: markup is stripped from every quote below, and no rule changes it.

## How to read a sample

- **Before** is the source string, verbatim, with its Go format verbs (`%s`, `%q`). A value the code
  concatenates in is written `<name>`.
- **After** follows the settled rules, including designer decisions [MSG-D1](#MSG-D1)–[MSG-D5](#MSG-D5). If the owner overturns a decision, the Afters that show it change with it.
- **Rule** names the style rule the sample was chosen to show, from [the rule list](#the-rules-the-samples-imply).

## The samples

| # | Kind | Source | Style question it settles |
| :--- | :--- | :--- | :--- |
| 1 | Refusal, yolo bug | `internal/cli/run/launchinput.go:323` | A stop only a yolo bug causes |
| 2 | Refusal, user's packs | `internal/cli/run/packfiles.go:405` | Whose next step it is |
| 3 | Refusal with a command | `internal/cli/packadd.go:35` | A command on its own line |
| 4 | Launch line | `internal/cli/run/keeperspawn.go:680` | Internal jargon ("keeper") |
| 5 | Disclosure | `internal/cli/run/macosuserdoorways.go:173` | A long multi-clause sentence |
| 6 | Launch line | `internal/cli/run/packservices.go:316` | A decision id in printed text |
| 7 | Warning | `internal/cli/run/hostloopback.go:442` | A repository path in printed text |
| 8 | Warning | `internal/cli/run/homeskeleton.go:298` | Voice: who acted |
| 9 | Progress line | `internal/hostfloor/ensure.go:146` | Capitalization; jargon ("floor") |
| 10 | `yolo check` skip | `internal/cli/check/sections_loopholes.go:31` | Headline as a sentence |
| 11 | `yolo check` failure | `internal/cli/check/check.go:405` (`nextsteps.go:58`) | Headline and fix line |
| 12 | `yolo check` fix line | `internal/cli/check/packs.go:156` | Path display; "then: yolo check" |
| 13 | Malformed user file | `internal/config/validate.go:576` | Echoing a bad value |
| 14 | Returned error | `internal/agentcfg/compose.go:406` | Go package prefix and `%T` |
| 15 | Verb refusal | `internal/cli/apply.go:148` | Command prefix; "notch" |

### 1. A refusal only a yolo bug can cause

Before:

```text
Host service '<name>' has no verified private launch-input destination and complete jail mount argv; it was not started. Wire the core producer and full assembled mount topology before retrying.
```

After:

```text
yolo did not start the host service '<name>', because it could not prepare that service's settings. This is a bug in yolo.
Launch again. If it happens again, report it, with the output of `yolo --version`, at:
    https://github.com/mschulkind-oss/yolo-jail/issues
```

**Rule:** [S11](#s11) — a bug-only stop says it is a bug and names who can act.

### 2. A refusal the user's own packs cause

Before:

```text
pack %s and pack %s both deliver different content for ~/%s — give them different file names, or drop one
```

After:

```text
yolo cannot start this jail, because packs %s and %s both put a different file at ~/%s. Remove one of them:
    yolo pack remove <name>
Or ask the pack's author to rename the file.
```

**Rule:** [S3](#s3) — what yolo did not do, why, then the next step for *this* reader (not the pack's author).

### 3. A refusal that hands over a command

Before:

```text
the pack list is the user config's, which only the host edits; run: yolo host-run -C %s --name pack-%s -- %s
```

After:

```text
yolo pack %s: only the host can change your pack list. Paste this line into a host terminal:
    yolo host-run -C %s --name pack-%s -- %s
```

**Rule:** [S4](#s4) — a command to run goes alone on its own indented line.

### 4. A launch line built on a project word

Before:

```text
The keeper of %s (pid %s) has not finished after %s. Its log: %s. Its last line: %q. `kill %s` ends it in order.
```

After:

```text
The yolo process shutting down %s (pid %s) is still running after %s. Its last log line was %q. Full log: %s
To let it finish shutting down, run:
    kill %s
```

**Rule:** [S7](#s7) — name a thing by what it does for the reader.

### 5. A disclosure written as one long sentence

Before:

```text
Opened the %q doorway (pack %q, pid %d) on %s for this launch, outside the sandbox: it answers only this launch's caller token, forwards to the host's %q service, and stops when the command exits. Its log: %s
```

After:

```text
yolo started a connection to the host's %q service on %s (pack %q, pid %d). It runs outside the sandbox and accepts only this launch's token. It stops when the command exits. Log: %s
```

**Rule:** [S10](#s10) and [S12](#s12) — one idea per sentence; a disclosure keeps every fact it discloses.

### 6. A launch line that prints a decision id

Before:

```text
Not started: the <daemon> jail daemon, because <why>, which it serves; select one (`-p <agent>=<profile>`) to start it (providers.md OQ-CN7).
```

After:

```text
yolo did not start the <daemon> service, because <why>. To start it, select a profile it serves:
    yolo -p <agent>=<profile>
```

**Rule:** [S8](#s8) — no decision id or design-doc name in printed text.

### 7. A warning that points at a repository file

Before:

```text
Warning: YOLO_NO_HOST_LOOPBACK is set — NOT requesting host-loopback forwarding (<args>).
  Jail-facing services (Claude OAuth broker, yolo-ps, yolo-journalctl) will be
  unreachable from inside this jail. Unset it to restore the fix.
  docs/reference/loopback-tls-reachability.md
```

After:

```text
Warning: YOLO_NO_HOST_LOOPBACK is set, so yolo did not connect this jail to services on the host. The Claude login broker, yolo-ps and yolo-journalctl will not answer from inside it. To fix this, unset YOLO_NO_HOST_LOOPBACK and launch again.
```

**Rule:** [S8](#s8) — no repository path; a user who installed a release has no checkout. Link the
published guide only when a page exists.

### 8. A warning with no subject

Before:

```text
Warning: home skeleton: cannot create the mountpoint %s: %w
```

After:

```text
Warning: yolo could not prepare %s inside the jail (%w). The jail starts, but anything your config puts at that path is missing.
```

**Rule:** [S1](#s1) — yolo is the subject when yolo acted or failed.

### 9. A progress line

Before:

```text
installing %s into yolo's floor (%s): %s
```

After:

```text
Installing %s for `yolo host` (%s): %s...
```

**Rule:** [S2](#s2) — sentence case; a progress line ends in `...`.

### 10. A `yolo check` headline written as a label

Before:

```text
[SKIP] Inside jail — loophole checks skipped
Loopholes are host daemons; run `yolo check` on the host to see whether they are healthy.
```

After:

```text
[SKIP] yolo check does not check host services from inside a jail.
  -> Run yolo check on the host to see whether they work.
```

**Rule:** [S13](#s13) — a check headline is a sentence that says what happened.

### 11. A `yolo check` failure and its fix line

Before:

```text
%s found but not working: exec failed
Run `<version command>` yourself to see why it does not answer, then: yolo check
```

After:

```text
[FAIL] podman is installed, but yolo could not run it.
  -> Run this to see why, then run yolo check again:
       podman --version
```

**Rule:** [S13](#s13) and [S4](#s4) — the headline says what is wrong; the `->` line says what to do.

### 12. A `yolo check` fix line that names a file

Before:

```text
Fix the `packs` list in <user config path> (`yolo pack --help` shows an entry's forms), then: yolo check
```

`<user config path>` prints absolute today (`paths.UserConfigDisplayPath`), while sample 2 prints `~/`.

After:

```text
Fix the packs list in ~/.config/yolo-jail/config.toml, then run yolo check again. To see the forms an entry can take, run yolo pack --help.
```

**Rule:** [S5](#s5) — a path under the reader's home is shown with `~`.

### 13. An error from a malformed user file

Before:

```text
config.kvm: expected a boolean (got <value>)
```

A user who wrote `kvm = "yes"` sees `(got 'yes')` — Python's spelling, from `pyReprValue`.

After:

```text
kvm must be true or false, but your config sets it to "yes".
```

**Rule:** [S9](#s9) — echo a value in the config file's own syntax, and say what is expected in the
file's own words.

### 14. A returned error with a Go package prefix

Before:

```text
agentcfg: surface %s/%s: host config is not %s (got %T)
```

`%T` prints Go types such as `[]interface {}`.

After:

```text
yolo cannot use <file> as %s's settings, because it holds a list where yolo expects a table. Fix the file, then run the command again.
```

**Rule:** [S6](#s6) — no Go package name, Go type or internal noun ("surface") in a message.

### 15. A verb's refusal that explains the design

Before:

```text
yolo apply: --format json is the HOST notch's dry run (`yolo apply --setup host-self`, or `yolo host apply`). No other notch has a document to emit: at jail this verb is a launch, at guest on macOS it points at launch, and guest has no backend on Linux.
```

After:

```text
yolo apply: --format json works only for the host. To see what yolo would change on the host, run:
    yolo host apply --format json
```

**Rule:** [S6](#s6) and [S10](#s10) — a verb's error starts with its command name; the reader gets the
fix, not the design.

## The rules the samples imply

Each rule is a short imperative. *(The S-numbers are coined here, as stable ids for markup; when the
rules move into the plain-language principle they are renumbered there.)*

1. <a id="s1"></a>**S1. Make yolo the subject** when yolo acted, failed or refused: "yolo did not start
   X", not "Not started: X" and not "I did not start X" ([MSG-D1](#MSG-D1)).
2. <a id="s2"></a>**S2. Write every line as a sentence:** a capital letter, a verb, and a closing
   period. A progress line ends in `...` instead. "yolo", a command or program name such as
   `podman`, and the clause immediately following a `yolo <verb>:` prefix keep their lowercase at
   the start of a line or clause ([MSG-D2](#MSG-D2)).
3. <a id="s3"></a>**S3. Order a refusal in three parts:** what yolo did not do, the reason in one
   clause, then the next step as its own sentence — a step for the person reading, not for a pack
   author or a yolo developer.
4. <a id="s4"></a>**S4. Put a command the reader should run alone on an indented line** (four spaces
   relative to the surrounding message), with no backticks and nothing after it. A command only
   mentioned in passing stays inline ([MSG-D3](#MSG-D3)).
5. <a id="s5"></a>**S5. Show a path under the reader's home with `~`;** show any other path in full
   — including a host path printed inside a jail, where `~` is the jail's home rather than the
   host's. Never print a path relative to yolo's repository ([MSG-D4](#MSG-D4)).
6. <a id="s6"></a>**S6. Start a verb's error with `yolo <verb>:`,** then a sentence; launch lines
   carry no prefix. Never start any message with a Go package name, and never print a Go type
   ([MSG-D5](#MSG-D5)).
7. <a id="s7"></a>**S7. Name a thing by what it does for the reader** — "the yolo process shutting
   down the jail", "a connection to the host's service" — never by a project word such as keeper,
   doorway, floor, notch, surface or contribution.
8. <a id="s8"></a>**S8. Print no decision id, design-doc name or repository path.** Link the published
   user guide when the reader needs more and a page exists (the URL form itself is tracked in
   [`docs-website.md#OQ-DW3`](docs-website.md#OQ-DW3)); otherwise say nothing more.
9. <a id="s9"></a>**S9. Echo a bad value as the reader wrote it,** in the config file's own syntax, and
   name what was expected in that file's words: "true or false", "a table".
10. <a id="s10"></a>**S10. End a sentence where its idea ends.** No em dash, semicolon or colon chains
    joining two ideas.
11. <a id="s11"></a>**S11. Say so when only a yolo bug can cause the stop,** then name who can act:
    launch again, and report it at the issues page with `yolo --version`.
12. <a id="s12"></a>**S12. Keep every fact a disclosure discloses** — pid, address, log path — and say
    in present tense what the thing does for the reader.
13. <a id="s13"></a>**S13. In `yolo check`, the headline is a sentence saying what is wrong, and the
    `->` line says what to do,** ending "then run yolo check again".

## What done looks like

1. The five open style questions are settled ([MSG-D1](#MSG-D1)–[MSG-D5](#MSG-D5), designer
   decisions from 2026-12-02, reversible by the owner) and reflected in the fifteen samples and
   thirteen rules above.
2. The rule list moves into [`plain-language-principle.md`](../reference/plain-language-principle.md)
   as its message-shape section, and this doc is deleted.
3. The language sweep applies those rules across the parts of
   [the message audit](../research/message-rewrites/README.md); each part's Afters are rewritten to the
   ruled style before they are applied.

## Open questions

None. Every filed question is settled in the [Decision Ledger](#decision-ledger)
([OQ-MS1](#OQ-MS1) / [MSG-D1](#MSG-D1), [OQ-MS2](#OQ-MS2) / [MSG-D2](#MSG-D2),
[OQ-MS3](#OQ-MS3) / [MSG-D3](#MSG-D3), [OQ-MS4](#OQ-MS4) / [MSG-D4](#MSG-D4), and
[OQ-MS5](#OQ-MS5) / [MSG-D5](#MSG-D5) are designer decisions from 2026-12-02 that the owner may
overturn).

## Decision Ledger

*All `MSG-D*` entries below are designer decisions from 2026-12-02 (reversible by the owner); none is
an owner ruling.*

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="MSG-D1"></a><a id="OQ-MS1"></a>**MSG-D1 ([OQ-MS1](#OQ-MS1))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — "yolo did not start X."** Make `yolo` the grammatical subject whenever yolo acted, failed or refused; already the commonest form in the codebase and stays unambiguous when an agent relays the line. Rejected alternatives: **B** ("I did not start X." — ambiguous once an agent repeats it) and **C** ("Not started: X." — drops the subject, contradicting rule 3 of `plain-language-principle.md`) | 2026-12-02 | [S1](#s1), Samples 1, 2, 5, 6, 8 | no |
| <a id="MSG-D2"></a><a id="OQ-MS2"></a>**MSG-D2 ([OQ-MS2](#OQ-MS2))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — Every line is a sentence.** `yolo check` headlines and other short lines take a verb and closing period, and progress lines end in `...`; `yolo`, program names such as `podman`, and the clause after a `yolo <verb>:` prefix keep their lowercase. One rule with no exceptions, matching `plain-language-principle.md` rule 3. Rejected alternative: **B** (capitalized fragments with no period — creates a second style for check headlines and forces capitalizing lowercase program names) | 2026-12-02 | [S2](#s2), [S13](#s13), Samples 9, 10, 11 | no |
| <a id="MSG-D3"></a><a id="OQ-MS3"></a>**MSG-D3 ([OQ-MS3](#OQ-MS3))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — A command the reader should run goes alone on its own indented line** (four spaces relative to the surrounding message), with no backticks and nothing after it; commands only mentioned in passing stay inline. Copies cleanly for both a person and an agent without trimming backticks or guessing a length threshold. Rejected alternative: **B** (inline in backticks, own line only when "long" — forces trimming backticks and leaves "long" undefined) | 2026-12-02 | [S4](#s4), Samples 2, 3, 4, 6, 11, 15 | no |
| <a id="MSG-D4"></a><a id="OQ-MS4"></a>**MSG-D4 ([OQ-MS4](#OQ-MS4))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — `~/…` for paths under the reader's home, in full otherwise** — with a host path printed inside a jail always shown in full, because `~` inside a jail resolves to the jail's home rather than the host's. Shorter and familiar on the host without misleading an in-jail agent. Rejected alternative: **B** (always in full — verbose and prints the host username into every log line) | 2026-12-02 | [S5](#s5), Samples 2, 12 | no |
| <a id="MSG-D5"></a><a id="OQ-MS5"></a>**MSG-D5 ([OQ-MS5](#OQ-MS5))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — A verb's errors start `yolo <verb>:`; launch lines carry no prefix.** In a script or agent transcript, the prefix names which subcommand spoke (matching `git` and `go`). Rejected alternative: **B** (no prefix anywhere — loses which subcommand printed an error in a multi-step transcript) | 2026-12-02 | [S6](#s6), Samples 3, 15 | no |
