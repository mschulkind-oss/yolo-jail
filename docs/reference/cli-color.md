---
status: current
verified: 2026-12-09
verified_commit: 54fe3c743
covers:
  - internal/richtext/
  - internal/tty/
  - internal/provision/
tags: [cli, ux, color, ansi, no-color, tty, polish]
summary: "How every human-facing yolo command decides whether its output carries ANSI color and what that color is spent on: messages authored once in rich markup, one shared renderer (internal/richtext), one color gate (tty.Color) honoring NO_COLOR, one ioctl terminal probe, one semantic color convention across all commands, per-command styling and glyphs, frozen-byte surfaces, and the settled OQ-VP1 ruling."
---

# Terminal color — rich markup, one gate, one probe, one convention

**Status:** CURRENT as of 2026-12-09, verified against `54fe3c743`. Incorporates the graduated
`cli-visual-polish.md` semantic palette, per-command styling, `NO_COLOR` implementation
decisions, and [`OQ-VP1`](#OQ-VP1) (all built, including `669630fb3`).

Every human-facing yolo command writes its messages once, in **rich markup**, and hands them to
one shared renderer. The renderer turns the markup into ANSI escapes or deletes it, depending on a
single yes/no answer the caller already resolved. That answer comes from one **color gate**. The
gate says yes only when three things hold: the command asked for color, the stream it writes to is
a real terminal, and the [`NO_COLOR` convention](https://no-color.org) has not vetoed it. Whether a
stream is a terminal is answered by one **terminal probe**, an ioctl, and never by a file-mode
check. Across all commands, color follows one **semantic color convention** and is **additive**
over the plain-text bytes.

| Component | Lives in |
| :--- | :--- |
| Rich-markup renderer | `internal/richtext` (`ToANSI`, `Strip`, `Render`, `Printer`, `Escape`, `ansiForTag`) |
| Terminal probe | `internal/tty` (`IsTerminal`, `IsTerminalFile`; the syscall is platform-split in `isattyFD`) |
| Color gate and the one `NO_COLOR` reader | `internal/tty` (`Color`, `NoColor`, `NoColorVar`) |
| Package `cli`'s one color decision | `internal/cli` (`colorForWriter`, with `fileIsTerminal` as its probe seam) |
| Gate sites that take an injectable terminal seam | `internal/prune`, `internal/broker`, `internal/cli/stores`, `internal/cli/check`, `internal/cli/run` (`Options.pr`) |
| Text another process prints | `internal/cli/run` (`scriptColor`, `setupScript`), `internal/provision` (`Script`, `StepAnnounceMiseInstall`, `StepAnnounceBootstrap`), `internal/entrypoint` (`executingLine`, `reprovisionMise`), `internal/macosuser` (`ProvisionScript`, `ProvisionSetup`) |
| Enforcement | `internal/tty` (`TestEveryColorEmitterIsInventoried`, `TestNoPrivateTerminalProbe`), `internal/cli` (`TestEveryCommandHonorsNoColor`, `TestConfigAndSurfaceVerbTakesTheOneColorDecision`, `TestConfigApplyDispatchPassesUngatedColorIntent`), `internal/cli/check` (`TestColorGatedOnTTY`, `TestColorHonorsNoColor`, `TestColorStripsToPlain`), `internal/cli/run` (`TestTheContainerScriptHonorsNoColor`, `TestFinalInternalCmdIsTheGoldenWhenColorIsOn`), `internal/macosuser` (`TestTheProvisioningStageHonorsNoColor`, `TestAccountCrossingArgvsAreByteIdentical`) |

**Reads with:**
[`self-documenting-cli.md`](self-documenting-cli.md#7-state-reporting-surfaces-offer---format-json)
(the ANSI-free JSON output), [`report-tiers.md`](report-tiers.md) (which lines a report prints at
all).

---

## Terms

- **Rich markup** — bracketed style tags written into a message, such as `[bold red]ERR[/bold red]`
  or `[dim]…[/dim]`. The syntax is the console markup of the Python
  [Rich](https://rich.readthedocs.io/en/stable/markup.html) library, which yolo's Python
  implementation printed through; the Go renderer keeps the syntax for a closed set of style
  words (`ansiForTag`). A bracketed token that is not made only of those words (`[y/N]`, `[path]`,
  `[rR]`) is **not** markup and is printed verbatim in both modes. Untrusted or external text
  (paths, loophole names, doctor output) is wrapped in `richtext.Escape` so literal bracketed style
  words inside it print verbatim in both modes.
- **Terminal probe** — the question "is this file descriptor a real terminal?", asked by requesting
  the descriptor's terminal attributes from the kernel. The request succeeds only on a terminal. It
  is not a check that the file is a character device: `/dev/null` is one, and so is what a
  container's `-t` flag hands a process, and neither is a terminal.
- **Color gate** — the predicate that decides whether one stream receives ANSI escapes. It is not
  the decision to be interactive (to prompt, or to pass a container `-t`), which asks the terminal
  probe directly and ignores `NO_COLOR`.
- **The `NO_COLOR` convention** — the cross-tool rule at [no-color.org](https://no-color.org): when
  `NO_COLOR` is set to any non-empty value, a program that adds color by default must not. An empty
  value counts as unset. Any non-empty value counts, `0` and `false` included.

## Invariants

1. **Markup is authored once, and the renderer decides.** A message exists in one form, with its
   style tags. The renderer turns them into ANSI or strips them according to a color flag the
   caller resolved. No command keeps a plain copy and a colored copy of the same line. The two
   halves never mix: `internal/richtext` never probes a terminal, and `internal/tty` never renders
   markup. All tag-to-ANSI rendering lives in `internal/richtext.ansiForTag` (the older parallel
   tables in `configref.go` and `cli/markup.go` are retired).
2. **Color is additive — the stripped bytes are the contract.** Stripping the markup yields
   exactly the text a `Color=false` run prints, and the goldens pin that `Color=false` output.
   Glyphs (`✓`, `✗`, `!`) are plain Unicode characters colored via tags; they survive ANSI-strip
   as literal characters and belong to the plain-text baseline rather than to escape codes.
   `TestColorStripsToPlain` in `internal/cli/check` asserts that `yolo check`'s colored output,
   stripped, equals its `Color=false` output byte for byte, and `TestPsProblemsNameTheirNextStep`
   (`internal/cli/ps_test.go`) pins `yolo ps`'s additive-color byte parity.
3. **There is one gate: `tty.Color(getenv, requested, terminal)`.** It is on only when `requested`
   is true, `terminal` is true, and `tty.NoColor(getenv)` is false. `NoColor` is the only place
   yolo decides anything from `NO_COLOR` in its own environment, and it treats an empty value as
   unset. (The launcher also reads the value, but only to copy it into the jail once `NoColor` has
   said it is set; see [crossing into the jail](#no_color-crossing-into-the-jail).) `getenv` is the
   environment the command already reads its other inputs from: the injected `Options.Getenv` for
   the run pipeline and `check`, `Deps.Getenv` for `macos-user`, and the process environment (`nil`)
   everywhere else. So one invocation reads one environment, and a test's fake environment decides
   color the way it decides everything else.
4. **There is one probe: the `TCGETS`/`TIOCGETA` ioctl behind `tty.IsTerminal`.** No non-test Go
   file under `cmd/` or `internal/` outside `internal/tty` asks the kernel for terminal attributes
   only to test the error, and none tests `os.ModeCharDevice`, which reports true for `/dev/null`
   and for a container's `-t`. The one exception is the file listed in `charDeviceReaders` in
   `internal/tty`'s inventory test, with the reason it asks a different question and decides no
   color.
5. **No ANSI goes to a pipe or a redirect from a stream yolo decides for.** A stream a yolo process
   writes itself gets color only through the gate, so its terminal half is always asked. The
   exception is text that another process prints (below), which takes only the `NO_COLOR` half.
6. **`NO_COLOR` changes color and nothing else.** It never changes whether yolo is interactive: the
   run's `-t` flag and every prompt ask the terminal probe (`isTTYStdout` in `internal/cli`). It
   never touches JSON output, which is encoded data rather than rendered markup and so is colorless
   whatever the gate says. And it never suppresses the terminal reset `ttyproxy` writes after a child
   exits (`termReset`), because that reset clears attributes rather than adding any.

## Semantic color convention

Every human-facing CLI surface shares one semantic grammar over `internal/richtext`'s 8-tag
palette (`bold`, `dim`, `red`, `green`, `yellow`, `blue`, `magenta`, `cyan` — 6 foreground hues
plus 2 modifiers):

| Meaning | Tag | Used for |
| :--- | :--- | :--- |
| ok / success / healthy | `[green]` | PASS, ok, active, Up/running, `"yes"`, `✓`, reclaimed, `Default:`/`Values:` labels |
| failure / danger | `[red]` | FAIL, problem jails, dead, destructive-action warnings, `✗` |
| warning / attention | `[yellow]` | WARN, inactive, not-set-up, DRY-RUN, soft errors, `!` |
| secondary / detail | `[dim]` | paths-as-detail, annotations, tips, `"none"`, idle-is-normal notes, workspace tails |
| header / structure | `[bold]` | section headers, table header rows, summary rows, mode banners |
| identifier / path / action | `[cyan]` | command names to run, flags, config/socket/conf paths, tokens |

Compound tags sharpen primary targets: `[bold green]` for a strong "all good" verdict,
`[bold red]` for a destructive-action banner (`yolo prune (APPLY)`), and `[bold cyan]` for
primary scan targets (`--help` command names, `↳ mise install` / `↳ bootstrap` / `⚡ Executing`
run phase lines).

Resource paths on `label: /some/path` lines use `[cyan]` (or `[dim]` when secondary) so the
label/value boundary is visible across `yolo host-daemon status`, `yolo check`, and
`yolo config-ref`.

## Per-command styling

| Surface | Where | Styling & glyphs |
| :--- | :--- | :--- |
| `yolo --help` | `internal/cli/help.go` (`usageText`), rendered at `internal/cli/cli.go` | `[bold]` headers (`Usage:`, `Commands:`), `[cyan]` command names, subcommand usage tokens, and trailing `yolo <subcommand> --help` pointer |
| `yolo config --help` | `internal/cli/config.go` (`writeConfigUsage`) | `[bold]` headers, `[cyan]` command tokens and flags; byte-identical plain output |
| `yolo init` / `init-user-config` | `internal/cli/init.go` | `[green]` created lines, `[yellow]` `already exists`, `[bold red]` errors; paths and OS errors left literal |
| `yolo surface render --explain` | `internal/cli/config.go` (`renderSurface`, `colorLayer`), `internal/agentcfg/compose.go` (`ProvenanceLines`) | `[cyan]` keys; one hue per provenance layer: `defaults` → `[dim]`, `host` → `[blue]`, `workspace` → `[cyan]`, `overlay` → `[magenta]`, `managed` → `[green]`, pack contributions (`config-overlay`, `config-list`) → `[yellow]` |
| `yolo loopholes status` | `internal/loopholes/loopholescmd.go` (`Status`, `doctorStateStyle`) | `[ok]` → `[green]`, `[fail]` → `[red]`, `[inactive]` / `[unapproved]` → `[yellow]`, `[disabled]` / `[no-check]` / `[superseded]` → `[dim]`; bold loophole names; dim `rc=` and doctor output; cyan in-jail command hint; external text escaped via `richtext.Escape` |
| `yolo loopholes list` | `internal/loopholes/loopholescmd.go` (`List`, `listStateStyle`) | `active` → `[green]`, `inactive (<reason>)` → `[yellow]`, `disabled` / `inactive (superseded)` → `[dim]`; bold names and empty-state `pack:`/`config:` labels; dim metadata and descriptions; `%-36s` padding applied outside style tags so colored columns align |
| `yolo ps` | `internal/cli/ps.go`, `internal/runtime/display.go` (`RenderPsTable`) | `[bold]` header row; `[dim]` empty-state and unknown-setup/unanswered-runtime notes; `[yellow]` problem count; `[red]` problem rows and runtime-error lines |
| Startup & launch banners | `internal/banner` (`Startup`), `internal/cli/run/banner.go` (`LaunchBanner`) | Rendered through `richtext.Render` at each emit site (`emitStartupBanner`, `emitLaunchBanner`) so the returned banner strings stay plain for tests |
| `yolo run` / `macos-user` / session reprovisioning progress lines | `internal/provision/provision.go` (`StepAnnounceMiseInstall`, `StepAnnounceBootstrap`, `Script`), `internal/cli/run/command.go` (`setupScript`), `internal/macosuser/provision.go` (`ProvisionSetup`), `internal/entrypoint/misereprovision.go` (`reprovisionMise`) | `↳ mise install` and `↳ bootstrap` render bold cyan (`\033[1;36m…\033[0m`) via POSIX `printf` under `!tty.NoColor` (settled by [`OQ-VP1`](#OQ-VP1), built in `669630fb3`); `📦 Provisioning tools...` is dim, failure lines are bold red, and `⚡ Executing` is bold cyan |
| `yolo check` | `internal/cli/check/console.go`, `reporter.go`, `check.go` | Scannable glyph column before each badge (`✓ [PASS]` green, `✗ [FAIL]` red, `! [WARN]` yellow; `[SKIP]` carries no glyph); `okPath` colors config/storage/workspace/`flake.nix` paths cyan while recording plain messages for JSON; ` -> workspace` tail on running-jail rows is dim. Keeps its private ANSI constants for white-on-red `[FAIL]` and black-on-yellow `[WARN]` badges (backgrounds `richtext` does not express) |
| `yolo host-daemon status` | `internal/broker/brokercmd.go` (`statusIdentity`, `statusMark`, `socketValue`) | Cyan escaped socket paths and older-yolo stop commands; each copy's identity padded on plain width outside tags into one aligned glyph column: `✓ accepting` (green) or `✗ not accepting` (red) |
| `yolo prune` | `internal/prune/prunecmd.go` | `[bold yellow]yolo prune (DRY-RUN)` and `[bold red]yolo prune (APPLY)` mode banner |
| `yolo config-ref` | `internal/cli/config_ref.txt` | `[green]` `Default:` and `Values:` labels; `[cyan]` config and endpoint paths |

## How a command reaches the gate

There are three shapes, and each one ends at `tty.Color` or at its `NoColor` half.

- **Package `cli`** makes one decision, `colorForWriter`: color only when the writer is an
  `*os.File` that the probe calls a terminal, and `NO_COLOR` is unset or empty. A `bytes.Buffer`
  (every test) and a pipe both get plain text. Every entry point that writes to stdout asks
  `colorForWriter(os.Stdout)`. `yolo config` (`configColorVerbs`: `drift`, `apply`, with `apply`
  receiving ungated `true` so its stderr and stdout printers gate themselves independently) and
  `yolo surface` (`surfaceColorVerbs`: `render`, `ls`, `diff`, `reset`, `capture`, `promote`) each
  resolve color once in their dispatch. The macos-user commands receive the same answer through
  `macosuser.RealDeps`, and `yolo loopholes` through `loopholes.Deps.Color`, which its dispatch
  sets.
- **Command packages with their own terminal seam** (`prune`, the host daemons in
  `internal/broker`, `yolo stores`, `check`, and the run pipeline) call `tty.Color` themselves,
  passing their requested color and their seam's answer (`IsTTYStdout`, in most of them). The seam
  defaults to the real probe on `os.Stdout`; a test replaces it, so the tests can drive the
  terminal case and the pipe case without a real terminal. The run pipeline is the exception that
  asks about stderr: every line a launch prints goes there, because its stdout is the jailed
  command's, so its printer asks `IsTTYStderr` (`streamColor` in `internal/cli/run`), and only
  `yolo config apply`'s stdout report asks `IsTTYStdout`.
- **Text another process prints** takes the `NoColor` half alone, because the process deciding
  cannot probe the stream the text will reach. That covers the generated container script's
  provisioning header (`📦 Provisioning tools...`), progress sub-steps (`↳ mise install`,
  `↳ bootstrap`), provisioning failure lines, and `⚡ Executing` hand-over; the macos-user
  provisioning stage's announce and failure lines; `entrypoint.reprovisionMise`'s `↳ mise install`
  line; and the entrypoint's `⚡ Executing` line when it execs into an existing jail. The jail's
  `.bashrc` makes the same test in bash when the shell starts, for its prompt colors and its
  `ls --color=auto` alias.

Some color never passes through an ANSI literal in yolo's own source: the red kitty tab and tmux
pane border that `SetupJailIndicator` sets around a launch are drawn by kitty or tmux. They still
ask `tty.NoColor` over the process environment. Under `NO_COLOR`, the kitty tab keeps its
`🔒 JAIL <project>` title and skips its color reset (so it does not clear a user-chosen tab color),
while tmux keeps its border line and text and still captures and restores its style options (so an
earlier colored launch's red border still heals).

### `NO_COLOR` crossing into the jail

`NO_COLOR` crosses into the jail beside `TERM` and `COLORTERM`, and only when it is non-empty, so
the in-jail `yolo`, the entrypoint and the prompt read the same answer the host did. On a container
launch it is an `-e` pair (`noColorEnvArgs` in `internal/cli/run`). An attach carries it the same
way, and when the attaching `yolo` has none but the running container's environment shows a
non-empty one, the attach passes `-e NO_COLOR=` to clear it for that session (`attachNoColorEnvArgs`),
because `podman exec` cannot unset a variable and the convention counts empty as unset. A jail
launched without `NO_COLOR` never gets the empty pair, and neither does an attach whose inspect
returned nothing. On macos-user it goes into the session environment (`MacosSandboxEnv`).

## Enforcement

The gate is held by tests that walk the tree or drive the real call sites, not by review.

- **`TestEveryColorEmitterIsInventoried`** (in `internal/tty`) lists every non-test Go file under
  `cmd/` and `internal/` whose string literals hold an ANSI escape, each with the gate that governs
  it (`colorEmitters`). It fails on a file that starts emitting without being listed, and on a
  listed file that stopped. A new entry is a new place yolo can add color, and adding it is the
  moment to route it through `Color`, or through `NoColor` for text another process prints.
- **`TestNoPrivateTerminalProbe`** (in `internal/tty`) parses every non-test file outside
  `internal/tty` and fails on a termios request whose value is discarded (the probe shape) and on
  any `os.ModeCharDevice` test not listed in `charDeviceReaders`. Reading termios for its value, as
  `ttyproxy` does to set raw mode, is not a probe and passes.
- **`TestEveryCommandHonorsNoColor`** (in `internal/cli`) runs each entry point in
  `noColorEntryPoints` with a terminal stood in for stdout, once with `NO_COLOR` empty (unset, by
  the convention), where it must color, and once with `NO_COLOR=1`, where it must not. The unset
  run is the control: without it, a command that never colored would pass the veto.
  `TestConfigAndSurfaceVerbTakesTheOneColorDecision` and
  `TestConfigApplyDispatchPassesUngatedColorIntent` cover `configColorVerbs` and
  `surfaceColorVerbs`, and `TestPsRealDepsHonorsNoColor` covers `yolo ps`.
- **`TestColorGatedOnTTY`** and **`TestColorHonorsNoColor`** (in `internal/cli/check`) drive
  `yolo check` with color requested and a non-terminal stdout, and with a terminal and `NO_COLOR`
  set. Neither may emit an escape.
- **`TestTheContainerScriptHonorsNoColor`** and **`TestFinalInternalCmdIsTheGoldenWhenColorIsOn`**
  (in `internal/cli/run`) and **`TestTheProvisioningStageHonorsNoColor`** (in `internal/macosuser`)
  verify that the generated provisioning and `⚡ Executing` lines (including `↳ mise install` and
  `↳ bootstrap`) emit ANSI only when `NO_COLOR` is unset and strip to byte-identical plain output.
- The probe's own tests (in `internal/tty`) drive a nil file, both ends of a pipe and `/dev/null`,
  all of which must read as "not a terminal", and the gate's truth table.

> [!WARNING]
> **A printer that takes a color flag and strips the markup anyway is the original bug class.**
> Its `Color=false` goldens pass and its output is correct everywhere except on a terminal, where
> it is silently colorless. A test of a new printer has to assert that the colored path emits an
> escape, not only that the plain path is clean.

> [!WARNING]
> **Private copies of the probe survive unification.** The first time the probe was unified onto
> `internal/tty`, `prune` and `ttyproxy` each kept a private ioctl copy, and the record said the
> unification was complete. `TestNoPrivateTerminalProbe` exists because of that. Call
> `tty.IsTerminal` or `tty.IsTerminalFile`; do not reintroduce a termios request tested for its
> error, or a `os.ModeCharDevice` check.

> [!WARNING]
> **A call site that passes a literal `true` as its color defeats both halves of the gate.**
> `yolo capture` and the auto-capture trigger `yolo run` wires both did, so both wrote ANSI to a
> pipe and ignored `NO_COLOR`. `TestEveryCommandHonorsNoColor` catches that shape, but only for the
> entry points listed in `noColorEntryPoints`. A new entry point that colors has to be added there.
> The inventory does not catch it, because a literal `true` handed to `richtext.Printer` puts no
> escape in the calling file.

> [!WARNING]
> **Frozen-byte surfaces and the terminal-half gap.** The generated container script's provisioning
> header, `↳ mise install` / `↳ bootstrap` progress sub-steps, failure lines, and `⚡ Executing`
> line are pinned byte for byte by `internal/cli/run/testdata/final_cmd_bash.txt` (and the
> macos-user provisioning argv by `internal/macosuser/testdata/runas_account_argvs.golden.json`).
> They take only the `NO_COLOR` half of the gate, so a launch whose stderr is redirected still
> receives ANSI on those lines unless `NO_COLOR` is set: that terminal-half gap remains open. The
> macos-user dry-run plan renders with color forced off on every path (`PrintPlan`, and the dry-run
> branch of `RunMacosUser`, which clears `Deps.Color` for the plan build). CI and a Mac agent
> inspect a launch through that plan, and no golden pins its bytes, so the forced-off printer is
> the whole guard: do not route the plan through the gate as a side effect of adding color.

## What is measured

The tests drive the pipe, `/dev/null` and `NO_COLOR` cases through the probe, the gate and the real
entry points, with a terminal stood in where one is needed. One observation on a real terminal is
recorded: on 2026-07-22, in a nested jail, a pty run of `yolo check` emitted ANSI while a piped run
emitted none, recorded by the commit that gated `check` on the terminal (`c9ea5e85`). Nothing else
is recorded as observed on a terminal.

## What this does not cover

- **JSON output.** It is ANSI-free by
  [`self-documenting-cli.md`](self-documenting-cli.md#7-state-reporting-surfaces-offer---format-json),
  and the gate never has to reach it.
- **`check`'s private palette.** `internal/cli/check` writes its report styles, including its
  background-colored badges (`[FAIL]` white-on-red, `[WARN]` black-on-yellow), from its own SGR
  constants, because `internal/richtext` has no background/inverse tags. Its color flag still comes
  from the gate. If `check` is ever unified onto `richtext`, `ansiForTag` would need
  background/inverse tags first so the badges do not degrade to plain foreground colors.

## Current values

Verified at `54fe3c743`. The prose above explains what each of these is for; this table is the only
place the values themselves are stated.

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| `NO_COLOR` variable name | `NO_COLOR` | `tty.NoColorVar` |
| Terminal probe on Linux | `ioctl(TCGETS)` through `unix.IoctlGetTermios` | `internal/tty` (`tty_linux.go`) |
| Terminal probe elsewhere (darwin, BSD) | `ioctl(TIOCGETA)` through `unix.IoctlGetTermios` | `internal/tty` (`tty_other.go`) |
| Style words the renderer knows | the keys of `ansiForTag` (`bold`, `dim`, `red`, `green`, `yellow`, `blue`, `magenta`, `cyan`) | `internal/richtext` |
| Files allowed to test `os.ModeCharDevice` | the keys of `charDeviceReaders` | `internal/tty` (`inventory_test.go`) |
| Files allowed to hold an ANSI literal | the keys of `colorEmitters` | `internal/tty` (`inventory_test.go`) |

## Why it's this way

Rulings carried from `docs/plans/cli-visual-polish.md` (graduated 2026-12-09; `cli-visual-polish.md`
and `cli-visual-polish-plan.md` deleted).

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-VP1"></a>[`OQ-VP1`](#OQ-VP1) | **Owner ruling, Option A:** sign off on coloring the frozen `yolo run` progress lines (`↳ mise install`, `↳ bootstrap`) bold cyan under the `NO_COLOR` gate and updating both goldens in that commit; never let a golden block work | 2026-12-07 | [Per-command styling](#per-command-styling) | yes (`669630fb3`) |
