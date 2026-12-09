---
title: "CLI visual polish — color to guide the eye"
status: accepted
stage: BUILT
next: "All items built (OQ-VP1 Option A landed in 669630fb3); ready to retire this plan once any remaining reference notes are folded into docs/reference/cli-color.md"
tags: [plan, cli, color, polish]
---

# Plan: CLI visual polish — color to guide the eye

**Status:** 2026-12-09 — **BUILT** (originally audited against `1a8f86dda`). Every item in this plan is now built: palette extension (`6be7884`), `--help` and `surface render --explain` (`59568e4`), `yolo ps` (`d71dba3`), `NO_COLOR` gate unification (2026-09-26), `loopholes status` and `loopholes list` (2026-10-01), config help and `init`/`init-user-config` status lines (2026-10-08), startup/launch banners (`eb9697b77`), Group C colors (2026-11-12), Group C glyphs and status column (2026-11-13), and the final Group B `yolo run` progress sub-steps item (`669630fb3`, `OQ-VP1` Option A, verified 2026-12-09 via `go test -exec true` and targeted `-short` tests across `internal/provision`, `internal/cli/run`, `internal/macosuser`, `internal/entrypoint`, `internal/tty`, and `integration`). `check` keeps its own richer private ANSI (background/inverse badges richtext lacks) — left as-is per the palette-gaps note. `yolo builder` and `internal/builder` were deleted on 2026-07-23 when the container builder became the sole builder, so builder polish is dropped. `broker status` is now `yolo host-daemon status` (with `broker` surviving as an alias for the Claude broker). The invariant's `NO_COLOR` clause is enforced by one gate — see [Implementation decisions](#implementation-decisions--no_color-2026-09-26), which also names the one terminal-half gap left. This is the *content* follow-on to the color-*rendering* mechanism in [cli-color.md](../reference/cli-color.md).

**Needs your ruling:** None. [OQ-VP1](#OQ-VP1) was ruled 2026-12-07 and compacted into the
[Decision Ledger](#decision-ledger).

## Goal

Every human-facing `yolo` surface uses color to guide the eye — status
vocabulary (ok/fail/warn) is colored, headers are bold, identifiers and paths
are distinct from prose, and action hints stand out — following ONE consistent
semantic convention across all commands. Today four surfaces already hit this
bar (`check`, `host-daemon status`, `prune`, `macos-*`); several others emit
textbook color-mappable content as flat monochrome.

## The invariant — color is ADDITIVE

Color is layered on top of text that is otherwise unchanged. The load-bearing
rule for every edit below:

- **ANSI-stripped output stays byte-identical.** All coloring is done by wrapping
  *existing* literal text in `internal/richtext` tags (`[bold]…[/bold]`,
  `[green]…[/green]`, …). When color is off (`Strip`), the tags vanish and the
  bytes are exactly what they were before. Golden/parity tests that pin
  `Color=false` therefore do not break.
- **Color only on a TTY, and never under `NO_COLOR`.** Every color decision
  goes through one **color gate** — the predicate that decides whether one
  stream receives ANSI escapes — which is `tty.Color` in `internal/tty`. It
  renders ANSI only when the command requested color, the stream it writes is
  a real terminal, and `NO_COLOR` is unset or empty (the
  [NO_COLOR convention](https://no-color.org): any non-empty value disables
  color). Never emit escapes to a pipe/redirect. Captured/greppable output
  stays clean. Text that another process prints — the bash a launch generates
  for the jail, the entrypoint's hand-over line — takes the gate's `NO_COLOR`
  half alone, `tty.NoColor`, because the process that decides cannot probe the
  stream that text reaches. [Implementation decisions](#implementation-decisions--no_color-2026-09-26)
  records how, and the one gap left.
- **Glyphs are literal text.** Any `✓`/`✗`/`!` symbols added are plain Unicode
  colored via existing tags — they survive ANSI-strip as literal characters, so
  they are part of the (new but stable) plain-text baseline, not escape codes.
- **Frozen-byte surfaces are the exception.** A few surfaces are pinned
  byte-for-byte by goldens *including* their current bytes (run boot lines,
  banner strings, macos dry-run plan). Changing those is a deliberate golden
  update requiring human sign-off, not a silent additive change — flagged per
  item below.

## Implementation decisions — `NO_COLOR` (2026-09-26)

The invariant has said to honor `NO_COLOR` since 2026-07-20, and until 2026-09-26 nothing
read the variable: each engine composed `Color && IsTTYStdout()` itself, and most `yolo`
entry points passed a terminal probe as their color. These are the mechanism choices that
made the ruled behavior work. None is a product ruling.

| # | Decision | Why |
| :--- | :--- | :--- |
| 1 | **One gate.** `tty.Color(getenv, requested, terminal)` decides every stream yolo writes. `tty.NoColor(getenv)` is the only reader of the variable, and `Color` is built on it. In package `cli`, `colorForWriter` is the one color decision, and every entry point writing to stdout asks it. `yolo config` (`configColorVerbs`: `drift`, `apply`, with `apply` receiving ungated `true` so its stderr and stdout printers gate themselves independently) and `yolo surface` (`surfaceColorVerbs`: `render`, `ls`, `diff`, `reset`, `capture`, `promote`) each resolve color once in their dispatch. | "Honor `NO_COLOR`" is one rule. Written into each gate separately, one gets missed — and before this, every one was. |
| 2 | **An empty value counts as unset.** `NO_COLOR= yolo check` colors. | The convention's own definition of "set". |
| 3 | **The environment read is the one the command already reads.** The run pipeline and `check` read `NO_COLOR` through their injected `Options.Getenv`, and macos-user through `Deps.Getenv`; its provisioning stage's line reads the env the sandbox will run in. Everything else reads the process environment. | One invocation reads one environment, and a test's fake environment decides color the way it decides everything else. |
| 4 | **Text another process prints takes only the `NoColor` half.** That is the generated container script's three lines (`📦 Provisioning tools...`, the provisioning failure line, `⚡ Executing`), the macos-user provisioning stage's failure line, and the entrypoint's exec-into `⚡ Executing` line. With `NO_COLOR` unset their bytes are unchanged, so `internal/cli/run/testdata/final_cmd_bash.txt` did not move. | They print from a stream the deciding process cannot probe, and they were never terminal-gated. `provision.Script` therefore takes the decision as a parameter rather than making it. |
| 5 | **`NO_COLOR` crosses into the jail**, beside `TERM` and `COLORTERM`: as `-e NO_COLOR=<value>` on a container launch and on an attach's `exec`, and in the session env file on macos-user. It crosses only when non-empty. **An attach decides for its own session.** When the attaching `yolo` has no `NO_COLOR` but the running container's environment shows a non-empty one, the `exec` passes `-e NO_COLOR=`. | The in-jail `yolo`, the entrypoint and the prompt read it there. A running container keeps its launch environment, so the attach carries it too. Without the empty pair, a jail launched with `NO_COLOR` would stay colorless on every later attach while the host half of that attach colored, so one invocation would read two environments (decision 3). The value is empty because the convention counts empty as unset and `podman exec` cannot remove a variable. A jail launched without `NO_COLOR` never gets the empty pair, and neither does an attach whose inspect returned nothing, which proves nothing. The consequence is deliberate: an agent CLI that honors the convention also sees it, which is what setting it asks. |
| 6 | **The jail's shell honors it at start.** The generated `.bashrc` defines the prompt colors and the `ls --color=auto` alias only when `NO_COLOR` is unset or empty. | The prompt is color yolo adds. GNU `ls` does not read the variable, so the alias is what has to be withheld. |
| 7 | **`NO_COLOR` changes color and nothing else.** It never changes whether yolo is interactive (the run's `-t` flag, its prompts), never touches JSON output (already colorless), and never suppresses ttyproxy's terminal reset. | `isTTYStdout` stays the interaction probe. The reset *clears* attributes a child left set; the convention is about adding them. |
| 8 | **Enforced by an inventory and by driven tests**, not by review. `TestEveryColorEmitterIsInventoried` (in `internal/tty`) lists every file whose string literals hold an ANSI escape, together with the gate that governs it, and fails on an unlisted one. `TestNoPrivateTerminalProbe` fails on a terminal probe outside `internal/tty`. Each gate has a test that drives it with and without `NO_COLOR`, and so does each place a command decides color: `TestEveryCommandHonorsNoColor` runs package `cli`'s entry points, `TestConfigAndSurfaceVerbTakesTheOneColorDecision` covers `configColorVerbs` and `surfaceColorVerbs`, and `TestConfigApplyDispatchPassesUngatedColorIntent` pins `config apply`'s ungated intent. The unset run is the control, so the veto cannot pass on output that never colored. | Two private copies of the probe, `prune`'s and ttyproxy's, survived the color audit's record that the probe was unified (`cli-color-audit.md`, retired 2026-09-27; `git log -- docs/plans/cli-color-audit.md`). A gate's own test pins only the gate. A review on 2026-09-26 found six `yolo config` verbs and the set-wide `yolo host-daemon status` report each deciding color at a call site no test drove, so the verbs now share one decision and the report has its own test. The inventory reads string literals, so it cannot see color that another program draws (decision 9). |
| 9 | **The terminal jail indicator's red honors it.** The red kitty tab and the red tmux pane border that `SetupJailIndicator` sets around a launch take `tty.NoColor` over the process environment. Under `NO_COLOR` the tab keeps its `🔒 JAIL <project>` title and the pane its border line and text. Kitty's restore then skips its color reset. The tmux style options are still captured and restored. | kitty or tmux draws the indicator, so yolo writes no ANSI escape and the inventory cannot see it. The red is still color yolo adds, so it goes through the gate. The words carry the jail signal and the red only repeats it, so withholding the red loses nothing. A reset to `none` would clear a tab color the user chose. Restoring the tmux styles still heals a red border that an earlier colored launch left behind. |

Two defects surfaced on the way and are fixed by the same routing: `yolo capture` and the
auto-capture trigger `yolo run` wires both passed a literal `true` as their color, so both
wrote ANSI to a pipe as well as ignoring `NO_COLOR`.

> [!WARNING]
> **The terminal half is still missing for the text in decision 4.** A launch whose stderr
> is redirected still receives the colored provisioning and `⚡ Executing` lines unless
> `NO_COLOR` is set. Those lines are frozen bytes pinned by the golden above, so gating them
> on a terminal is a deliberate golden update needing sign-off, like the run sub-steps item
> in Group B.

## Semantic color convention (apply everywhere)

One grammar for the whole CLI, expressible entirely in the current 8-tag palette:

| Meaning | Tag | Used for |
|---|---|---|
| ok / success / healthy | `[green]` | PASS, ok, active, Up/running, "yes", ✓, reclaimed |
| failure / danger | `[red]` | FAIL, problem jails, dead, destructive-action warnings, ✗ |
| warning / attention | `[yellow]` | WARN, inactive, not-set-up, DRY-RUN, soft errors, `!` |
| secondary / detail | `[dim]` | paths-as-detail, annotations, tips, "none", idle-is-normal notes |
| header / structure | `[bold]` | section headers, table header rows, summary rows, mode banners |
| identifier / path / action | `[cyan]` | command names to run, flags, config/socket/conf paths, tokens |

Compound where it sharpens: `[bold green]` for a strong "all good" verdict,
`[bold red]` for a destructive-action banner, `[bold cyan]` for the primary
scan target (e.g. `--help` command names).

## Palette gaps (enabling dependency — do FIRST if needed)

`internal/richtext` offers 8 tags: `bold`, `dim`, `red`, `green`, `yellow`,
`blue`, `magenta`, `cyan` (`ansiForTag`, `internal/richtext/richtext.go`) — 6 true hues plus 2
modifiers, no background/inverse. One audited surface still wants more than that:

1. **`surface render --explain` (formerly `config render --explain`) — one hue per provenance layer. RESOLVED.**
   Option (a) shipped: richtext gained `magenta` (ANSI 35) + `blue` (ANSI 34) in
   `6be7884`, and `--explain` took the one-hue-per-layer route in `59568e4` —
   `colorLayer` (`internal/cli/config.go`) maps `defaults`→`[dim]`,
   `host`→`[blue]`, `workspace`→`[cyan]`, `overlay`→`[magenta]`,
   `managed`→`[green]`, and pack contributions (`config-overlay`, `config-list`)→`[yellow]`,
   so every provenance layer gets a distinct hue. (The earlier `transform`→`[yellow]`
   layer was removed with the Lua transform on 2026-09-11 — [`OQ-LT1`](../reference/pack-system.md#oq-lt1) —
   and pack contributions now use `[yellow]`.)
2. **`check` badges use background/inverse video. (still open.)**
   `internal/cli/check/reporter.go` renders `[FAIL]` white-on-red and `[WARN]` black-on-yellow
   via its own ANSI constants — backgrounds richtext cannot express. This is only
   relevant *if* `check` is ever unified onto richtext; today check keeps its
   private, strictly-richer ANSI set (recommended). If unification is ever
   desired, richtext must gain background/inverse tags first, else the badges
   degrade to plain fg red/yellow.

**Richtext-extension task (background/inverse only, still open):** the
`magenta`/`blue` hues already landed (6be7884). Only if check is ever unified
would `ansiForTag` need background/inverse tags. Everything else in this plan
fits the existing 8 tags.

## The one structural change — `yolo --help` (DONE)

Unlike the other items (which just wrap existing tags around existing text),
`yolo --help` needed a **mechanism** change, now landed in `59568e4`. `usageText()`
(`internal/cli/help.go`) emits rich tags (`[bold]` section headers, `[cyan]` command
names) and is rendered at the print site via
`richtext.Render(usageText(), colorForWriter(os.Stdout))` (`internal/cli/cli.go`, in the
`wantsTopLevelHelp` branch) — the plain path strips the tags so `help_test.go`'s
substring assertions keep passing.

- **DONE (2026-10-08): `config --help` / `configUsage`.** The usage remains
  plain data and `writeConfigUsage` renders its existing text through the color
  path; its terminal and `NO_COLOR` output retain byte parity.

## Per-command checklist

Impact = eye-friendliness gain; Effort accounts for plumbing + golden risk.
Palette is sufficient for every item unless noted.

### Group A — RED: flat monochrome, needs richtext plumbing + coloring

These emit color-mappable status vocabulary but have no color path at all.
Highest value, low risk (text stays byte-identical after strip).

- [x] **`yolo loopholes status`** (`Status` in `internal/loopholes/loopholescmd.go`) —
  **DONE 2026-10-01.** `Deps.Color` carries the decision, which `runLoopholes`
  (`internal/cli/commands.go`) takes from the one gate (`colorForWriter(os.Stdout)`), and
  `Status` prints through a `richtext.Printer`. The bracket prefixes take their color from
  `doctorStateStyle`: `[ok]`→green, `[fail]`→red, `[inactive]`→yellow,
  `[disabled]`/`[no-check]`→dim, and the two states this item did not name, `[unapproved]`→yellow
  (a self-check the origin gate withheld wants attention) and `[superseded]`→dim (a selected
  pack's choice). The loophole name is bold, `rc=%s` and the doctor output lines are dim, and the
  in-jail line's `yolo loopholes status` is cyan. The name, the doctor output and the
  supersession line are `richtext.Escape`d, as other commands do with text yolo did not write, so
  a style tag inside one prints as text in both forms, with a zero-width joiner after its `[`.
  `TestStatusColorsItsStateVocabulary` pins the colors and that the colored report without its
  escapes is the plain one byte for byte; `TestEveryCommandHonorsNoColor` drives the front door's
  decision with and without `NO_COLOR`.
- [x] **`yolo loopholes list`** (`List` in `internal/loopholes/loopholescmd.go`) —
  **DONE 2026-10-01**, through the `Deps.Color` that `runLoopholes` already set for `status`.
  The state label takes its color from `listStateStyle`: `active`→green, `inactive (reason)`→yellow,
  `disabled`→dim, and the one reason this item did not name, `inactive (superseded)`→dim, the
  color `status` gives the same fact as `[superseded]` (a selected pack's choice). The loophole
  name is bold, the `(source/transport/lifecycle)` tags and the `transport=`/`intercepts=` metadata
  are dim, and so is the description line. The empty state's bullets are `pack:` and `config:`
  now (the `bundled` source is gone), and those two labels are bold. The label column is padded
  outside the label's tags, from the plain label's own `%-36s` padding, so the colored column
  lines up as the plain one does, and a label longer than the column still gets no padding.
  The name, tags, metadata, label, description and the two paths are `richtext.Escape`d, as in
  `status`. The supersession and `settings.` lines are not colored, so they are written outside
  the renderer, as before, and need no escaping. `TestListColorsItsStateVocabulary` pins each
  state's color and that the colored report without its escapes is the plain one byte for byte;
  `TestListEmptyStateColorsItsSourceLabels` does the same for the empty state, and the
  `loopholes list` row in `TestEveryCommandHonorsNoColor` drives the front door's decision for
  this verb.
- [x] **`yolo ps`** (`internal/cli/ps.go` + `internal/runtime/display.go` `RenderPsTable`) — **DONE
  (`d71dba3`), listed in the Status header.** A color gate + `richtext.Printer`
  are wired into `psDeps` (`richtext.Printer{W: deps.Out, Color: deps.Color}`),
  resolved via `colorForWriter(os.Stdout)`. The framing lines are colored — bold
  header row, `[dim]` empty-state and unknown-setup/unanswered-runtime notes,
  `[yellow]%d problem(s):[/yellow]` with `[red]` problem rows, and `[red]`
  unconfirmed/unlisted runtime-error lines. `TestPsProblemsNameTheirNextStep`
  (`internal/cli/ps_test.go`) locks the additive-color/byte-parity contract, and
  `TestPsRealDepsHonorsNoColor` (`internal/cli/nocolor_test.go`) pins the `NO_COLOR` gate.

### Group B — YELLOW: partial or plain, mostly additive

- [x] **`surface render --explain` (formerly `config render --explain`) layer column** (`renderSurface` and
  `colorLayer` in `internal/cli/config.go`, plus `ProvenanceLines` in `internal/agentcfg/compose.go`) —
  **DONE (`59568e4`).** `renderSurface` builds a `richtext.Printer{W: out, Color:
  color}`, cyans each key, and runs the LAYER token through `colorLayer`, which
  gives one hue per layer (palette gap #1 resolved via the extended palette). The
  output now scans like syntax highlighting — which keys `managed` clobbered vs
  came from `host`/`workspace`/pack contributions.
- [x] **`yolo --help`** (`usageText` in `internal/cli/help.go`, rendered at `internal/cli/cli.go` via
  `richtext.Render(usageText(), colorForWriter(os.Stdout))`) — **DONE (`59568e4`).**
  `usageText` emits `[bold]` headers (`Usage:`/`Commands:`), `[cyan]` on each
  command NAME (the scan target), the literal `yolo --`/subcommand usage
  tokens, and the trailing `yolo <subcommand> --help` pointer. The
  print site is gated on `colorForWriter(os.Stdout)` so stripped output stays byte-identical.
- [x] **`config --help` / `configUsage`** (`config.go`) — **DONE
  (2026-10-08).** `writeConfigUsage` colors the existing headers, command tokens
  and flags on a terminal; `TestConfigHelpColorsWithoutChangingItsPlainBytes`
  and the verb-help tests pin byte parity and `NO_COLOR` at the caller.
- [x] **`yolo init` / `init-user-config`** (the status lines in `init.go`) —
  **DONE (2026-10-08).** Created lines are green, `already exists` is yellow and
  errors are bold red. The richtext tags are rendered around trusted style text,
  leaving paths and filesystem errors literal and preserving stripped bytes.
- [x] **`yolo run` progress sub-steps** (`StepAnnounceMiseInstall` and `StepAnnounceBootstrap`, wrapped by `provision.Script` in `internal/provision/provision.go`) —
  **DONE (`669630fb3`, verified 2026-12-09; [OQ-VP1](#OQ-VP1) Option A).** `StepAnnounceMiseInstall(color)`
  and `StepAnnounceBootstrap(color)` emit double-quoted `printf "\033[1;36m  ↳ …\033[0m\n" >&2` when
  color is enabled and `printf "  ↳ …\n" >&2` under `NO_COLOR`, threaded through `run.setupScript`,
  `macosuser.ProvisionSetup`, and `entrypoint.reprovisionMise`, with both pinned goldens
  (`internal/cli/run/testdata/final_cmd_bash.txt` and
  `internal/macosuser/testdata/runas_account_argvs.golden.json`) updated in the same commit.
  Pinned and verified by `TestStepAnnounceColorsAndDiffersOnlyByANSI`, `TestTheConsoleLineHonorsColor`,
  `TestFirstSessionBytesAreTheGolden`, `TestFinalInternalCmdIsTheGoldenWhenColorIsOn`,
  `TestTheContainerScriptHonorsNoColor`, `TestAccountCrossingArgvsAreByteIdentical`,
  `TestTheProvisioningStageHonorsNoColor`, `TestSessionMiseInstallAnnounceHonorsNoColor`,
  `TestEveryColorEmitterIsInventoried`, `TestMacosUserStageAnnounceTextIsWhatTheStageEchoes`, and
  `TestMacosUserStageSubsetIsWhatItemSevenReads`.
- [x] **DONE (`eb9697b77`): `yolo` startup banner** — **Impact: low-med · Effort: low.** Fully
  monochrome. It is now TWO lines from two renderers, so this item is two edits:
  `internal/banner`'s `Startup` (the `yolo-jail <version> | <platform> |
  host|in-jail` line every subcommand writes, emitted by
  `internal/cli.emitStartupBanner`) and `run/banner.go`'s `LaunchBanner` (the
  `Jail: <name> | <runtime>` line a launch adds, emitted by
  `run.emitLaunchBanner`). Render through `richtext.Render` **at each emit site**
  so both returned strings stay byte-identical for their tests: dim the whole
  thing (it's metadata), or cyan the runtime / bold the version so the
  pipe-delimited fields parse.

### Group C — GREEN: already good, optional polish

The color halves of the four items below are **DONE (2026-11-12)**, and the glyph and
status-column sub-items **(2026-11-13)**. Those two were not additive: each added or moved plain
bytes, so the goldens and the readers that parse the plain report moved with them in the same
commit.

- [x] **`yolo check` / doctor, color** — **DONE 2026-11-12.** The ` -> workspace` tail of a
  running-jail row (`sectionRunningJails` in `check.go`) is dim so the jail name pops, and the
  config, storage, per-workspace-file and `flake.nix` paths in pass lines are cyan through the
  reporter's `okPath`, which records the plain message so the JSON report carries no escape.
  Check keeps its private ANSI set (palette gap #2). `TestOkPathColorsThePathAndKeepsThePlainBytes`,
  `TestTheUserConfigFindingColorsItsPath` and `TestARunningJailsWorkspaceTailIsDim` pin the colors
  and the stripped bytes.
- [x] **`yolo check` glyphs** — **DONE 2026-11-13.** Each graded line now reads
  `  ✓ [PASS] …`, `  ✗ [FAIL] …` or `  ! [WARN] …`, the glyph green, red or yellow on a terminal
  (`reporter.badge`; the plain forms are `PassLine`, `FailLine`, `WarnLine` and `SkipLine` in
  `internal/cli/check/console.go`). Two choices this item left open were made here: `[SKIP]` gets
  no glyph, only the blank that keeps its badge in the column, because it reports an absence; and
  the note arrow moved two columns right with the badge, so it still sits under the badge's
  closing bracket. The recorded JSON messages carry no glyph. `TestTheReporterPrintsAGlyphBeforeEachBadge`
  and `TestBadgeLines` pin it, the no-runtime golden moved with it, and the integration suite's
  foreign-jail row matchers (`foreignJailFailRes`) read the new prefix.
- [x] **`yolo host-daemon status`, color** — **DONE 2026-11-12.** The `pid file:` line the item
  named is gone; each copy's line now reads `jail <id>: pid <n>, socket <path>` and its mark (the
  glyph-and-column sub-item below). The
  socket path and an older yolo's stop command are cyan and `richtext.Escape`d
  (`socketValue` in `internal/broker/brokercmd.go`); `TestStatusColorsItsSocketPathsAdditively`
  pins it.
- [x] **`yolo host-daemon status` glyphs and column** — **DONE 2026-11-13.** Each copy's line is
  its identity (`jail <id>: pid <n>, socket <path>`, or the older yolo's host-wide copy), padded to
  the widest identity in the report, then two spaces and `✓ accepting` (green) or
  `✗ not accepting` (red); the comma before the mark is gone. The padding is computed on the plain
  identity and written outside its tags (`statusIdentity`, `statusMark` in
  `internal/broker/brokercmd.go`), so the colored column lines up as the plain one does.
  `TestStatusAlignsItsMarksIntoOneGlyphColumn` pins the column across daemons and the host-wide
  line, the glyph colors, and byte parity.
- [x] **`yolo prune` mode banner** (`internal/prune/prunecmd.go`) — **DONE 2026-11-12.** The
  header is `[bold yellow]yolo prune (DRY-RUN)` and `[bold red]yolo prune (APPLY)`, red because
  APPLY deletes. `TestTheModeBannerColorsItsMode` pins both; the existing color-gate tests pin
  the plain bytes.
- [x] **`config-ref`** — **DONE 2026-11-12** for the value tier: each `Default:` and `Values:`
  label in `config_ref.txt` is `[green]`, and the reference's own tag table gained the tag
  (`TestConfigRefValueLabelsAreGreen`). The `[dim]` annotation tier has nothing to color: the
  reference holds no `Override:` or `Auto-detect:` line.

## Cross-cutting

- [x] **DONE: colorize resource PATHS consistently** across the state commands —
  dim or cyan the path portion of `label: /some/path` lines so the label/value
  boundary is visible (host-daemon pid-file/socket, check storage/config paths,
  config-ref file paths; the builder conf paths went with `yolo builder`).
  Host-daemon sockets, check's pass-line paths and config-ref's file paths are all done.
- [x] **DONE: consolidate tag→ANSI renderers.** Three-plus parallel tables exist:
  richtext's `ansiForTag`, configref.go's `tagReplacer`, cli/markup.go's
  `markupANSI`. `richtext.ansiForTag` already covers the full palette. Route the
  plain surfaces onto `internal/richtext` rather than growing a fourth table
  (also unblocks init's missing-red gap). Only `richtext.ansiForTag` remains. Natural intersection with
  `module-consolidation-and-cleanup.md` (retired; `git log -- docs/plans/module-consolidation-and-cleanup.md`).

## Enforcement / tests

The byte-parity contract is already the enforcement mechanism: golden and
substring tests assert on the **ANSI-stripped** text, so additive coloring can't
regress them. For each newly-colored command add (mirroring the existing
`internal/cli/run` console tests): markup → ANSI escapes when `color && TTY`, and
plain text (no escapes, no literal `[bold]`) when not. For the frozen-byte
surfaces (run boot lines, banner, macos dry-run plan) any change is a deliberate
golden update — call it out for human sign-off, don't fold it in silently.

## Suggested order

1. ~~Richtext palette extension (magenta/blue)~~ **SHIPPED (6be7884)** — and
   `--explain` took the one-hue-per-layer route (59568e4).
2. ~~Group A (loopholes status → loopholes list → ps)~~: highest value, self-
   contained plumbing, no goldens. **DONE** (`ps` — d71dba3; `loopholes status`
   and `loopholes list` — 2026-10-01.)
3. ~~`--help` + config surfaces (the structural renderer-routing change), then
   `--explain`~~ — all are colored with byte parity; config help completed
   2026-10-08.
4. ~~init status lines~~ — colored additively through richtext (2026-10-08).
5. ~~Group C polish~~: color done 2026-11-12, glyphs and the status column 2026-11-13; the
   cross-cutting passes are done too.
6. ~~Banner and run sub-steps~~ **DONE** (`eb9697b77` for banner; `669630fb3` for run sub-steps under [OQ-VP1](#OQ-VP1), bold cyan under `NO_COLOR`, updating both goldens).

## Open Questions

None. [OQ-VP1](#OQ-VP1) was ruled 2026-12-07 and compacted into the [Decision Ledger](#decision-ledger).

## Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-VP1"></a>[`OQ-VP1`](#OQ-VP1) | **Owner ruling, Option A:** sign off on coloring the frozen `yolo run` progress lines (`↳ mise install`, `↳ bootstrap`) bold cyan under the `NO_COLOR` gate and updating both goldens in that commit; never let a golden block work | 2026-12-07 | [Group B](#group-b--yellow-partial-or-plain-mostly-additive) | yes |
