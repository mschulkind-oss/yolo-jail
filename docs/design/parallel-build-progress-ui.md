---
title: "Parallel build progress UI — per-build sections, short names, and boot boilerplate filtering"
date: 2026-12-10
status: accepted
stage: DECIDED
tags: [cli, ux, progress, builds, forks, tty, color]
summary: "Replace the shared interleaved tail and giant wrapped status line during parallel fork/program/extension builds with a fixed-order per-build live panel (BUI-D2), short disambiguated names (BUI-D1), concise closed-vocabulary build reasons (BUI-D3), jailReady-gated inner-jail boot boilerplate filtering (BUI-D4), dynamic terminal-height tail budgeting that expands as completed builds collapse to single-line ✓/✗ summaries (BUI-D5), additive richtext color honoring tty.Color and NO_COLOR with clean non-TTY heartbeats (BUI-D6), and full preservation of trust/recipe disclosures and .yolo/logs/build-*.log files (BUI-D7). Designer decisions BUI-D1–BUI-D8 (2026-12-10, grounded in owner UX feedback) are reversible by the owner."
next: "Execute Tasks t1–t3 in docs/design/parallel-build-progress-ui-plan.md (tty.Height + ShortLabel + progress panel with height budgeting, buildPool/buildReport wiring with stage/reason/boilerplate filtering, and full TTY/non-TTY/collapse/disclosure verification)"
vantage:
  status-chip: true
---

# Parallel build progress UI — per-build sections, short names, and boot boilerplate filtering

**Status:** 2026-12-10 (evidence verified at `8cf41bb4a4`). Nothing built. Decisions [BUI-D1](#BUI-D1)–[BUI-D8](#BUI-D8) are designer decisions (2026-12-10, grounded in owner UX feedback from live multi-build launches), reversible by the owner.

> **In short.** When four or more sealed builds run in parallel (`fork`, `program`, `extension`), one shared wrapped status line and one interleaved rolling tail hide slower builds behind repeated inner-jail boot boilerplate. Giving each build a fixed-order, short-named section that shows its reason, stage, elapsed time, and height-budgeted rolling tail — and collapses to a compact `✓`/`✗` line on completion — makes parallel builds scannable without suppressing a single trust disclosure or log byte.

**Why it matters.** Live multi-build launches look half-broken even while progressing normally: `[program mschulkind-oss/goldfish/goldfish (built from its pack's tree)] ` eats ~72 columns per tail line, `Flake source:` / `Checking that podman is running...` / `Staging packs...` repeat across every concurrent build, and the wrapped `Waiting for this launch's builds…` summary buries `3 of 7 done (1m26s)`.

**The shape.** A multi-section live panel in `internal/progress` (with terminal height budgeting via `tty.Height`) driven by `buildPool` and `buildReport`, using `Fork.ShortLabel()`, closed-vocabulary short reasons, and `captureStreams.jailReady` (`b.booted`) to separate inner-jail boot boilerplate from real build output.

**Cost.** Replaces `buildPool`'s single-line `Waiting for this launch's builds…` live layout and interleaved `Line.Tail` rows with a structured multi-section panel; non-pool callers of `progress.Line` and `Line.Tail` remain untouched.

**Start at [§2 Design decisions](#2-design-decisions)** — short names, per-build sections, boilerplate filtering, and the height-budgeting algorithm.

**Needs your ruling:** None. Every decision is settled in [§4 Decision Ledger](#4-decision-ledger); [BUI-D1](#BUI-D1)–[BUI-D8](#BUI-D8) are designer decisions that the owner may overturn.

**Reads with:** [`parallel-build-progress-ui-plan.md`](parallel-build-progress-ui-plan.md) (the build hand-off), [`cli-color.md`](../reference/cli-color.md) (the one color gate, ANSI-emitter inventory, 8-tag semantic palette, and literal `✓`/`✗`/`!` glyphs), [`report-tiers.md`](../reference/report-tiers.md) (no quiet mode, non-suppressible disclosures, closed vocabulary P8).

---

## 1. Problem and current behavior

A jail launch's fork-build slot (`internal/cli/buildpool.go`, `internal/cli/buildreport.go`) runs checks and sealed builds concurrently across forks, pack-tree programs, and extensions. Today its terminal rendering has four UX defects observed on live 4+-build launches:

1. **Interleaved tail hides slower builds:** `buildPool.tailFor` attaches every build to one `progress.Line` whose `tailRows()` (`internal/progress/tail.go:190`) dumps up to `DefaultTailLines` (3) rows per speaking stream into one flat region, capped at `maxTailRows` (8) streams with no terminal-height awareness and no per-build header. Whichever 1–2 builds are printing lines dominate the visible rows while slower builds disappear.
2. **Inner-jail boot boilerplate floods the tail:** `buildRun.endLine` (`internal/cli/buildreport.go:344`) forwards every non-empty line from all four streams (`tailLaunchOut`, `tailLaunchErr`, `tailJailOut`, `tailJailErr`) into `b.liveTail`, including `Checking that podman is running…`, `Flake source: /home/...`, and `Staging packs…`, even though `buildRun` already tracks `b.booted` via `captureStreams.jailReady` (`forkbuildchild.go:564`).
3. **Verbose 70-column prefixes:** `Fork.Label()` (`internal/packload/patchedtrees.go:37`) returns strings such as `program mschulkind-oss/goldfish/goldfish (built from its pack's tree)`. Prefixing every tail line with `[` + `Label()` + `] ` leaves almost no columns for actual build output.
4. **Giant wrapped status line:** `buildPool.renderLocked` (`internal/cli/buildpool.go:200`) concatenates every active build's full `Label()` into one `Waiting for this launch's builds… building <label1>, <label2>, …; 3 of 7 done (1m26s)` sentence that wraps across multiple lines or truncates mid-name.

At the same time, standing rulings forbid suppressing any trust/recipe disclosure ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way), `P4`, [`OQ-RO9`](../reference/report-tiers.md#the-tiers)) or losing any byte of `.yolo/logs/build-*.log` or `launch.log` ([`PF-D79`](../reference/patched-forks.md)).

## 2. Design decisions

Every decision below is a **designer decision (2026-12-10, reversible by the owner)** grounded in the owner's live-launch UX feedback and constrained by [`cli-color.md`](../reference/cli-color.md) and [`report-tiers.md`](../reference/report-tiers.md).

### 2.1 Short, disambiguated build names (`BUI-D1`)

*Designer decision (2026-12-10, reversible by the owner).*

Add `func (f Fork) ShortLabel() string` in `internal/packload/patchedtrees.go` for scannable display in the live progress panel, heartbeats, and compact summaries, while keeping `Fork.Label()` unchanged for trust/recipe disclosures, log headers, and existing warning/refusal lines:

- **Pack-tree programs (`f.IsPackTree()`) and extensions (`f.IsTree()`):** return `f.Bin` (e.g. `goldfish`, `pi-session-search`, `pi-subagents`).
- **Forked programs (neither `IsPackTree` nor `IsTree`):** return `f.SeriesKey()` (`<pack>/<bin>`, e.g. `pi-fork/pi`), or `f.Bin` when `f.Pack == ""` or `f.Pack == f.Bin`.
- **Upstream builds (`f.Upstream`):** append ` (upstream)`.
- **Degenerate inputs:** if `f.Bin == ""`, fall back to `f.SeriesKey()`, then `f.Key()`, then `f.Label()`.
- **Pool collision disambiguation:** when `buildPool` resolves display names for its items, if two or more items share the same `ShortLabel()`, disambiguate *only* the colliding items by falling back to `f.SeriesKey()` (with ` (upstream)` if set), and if still equal, `f.Key()`. Non-colliding items keep their short name.

### 2.2 Fixed-order per-build live sections and collapse transitions (`BUI-D2`)

*Designer decision (2026-12-10, reversible by the owner).*

Add a multi-section live panel renderer in `internal/progress` (`Panel`) driven by `buildPool`. Every item in the pool owns one fixed slot in **declaration order** (forks first, then extensions, preserving `PF-D11` and `PPX-D13`). Output never interleaves across builds.

- **Panel header row (1 line):**
  - Running: `[bold]Builds[/bold]  <done>/<total> done  [dim](<elapsed>)[/dim]`
  - Cancelling (first Ctrl-C): `[yellow]Builds[/yellow]  Cancelling in-flight builds…  <done>/<total> done  [dim](<elapsed>)[/dim]`
- **Per-build section (in declaration order):**
  - **Queued (`waiting`):**
    `  [dim]○[/dim] [bold]<short-name>[/bold]  [dim]waiting[/dim]`
  - **Checking (`checking`):**
    `  [cyan]◐[/cyan] [bold]<short-name>[/bold]  [cyan]checking[/cyan][dim]  (<elapsed>)[/dim]` (appending ` (waiting for lock)` in `[dim]` when waiting on a mirror lock)
  - **Active (`booting build jail`, `building`, `capturing`):**
    - Header row:
      `  [cyan]●[/cyan] [bold]<short-name>[/bold]  [dim]<short-reason>[/dim]  [cyan]<stage>[/cyan]  [dim](<elapsed>)[/dim]`
    - Rolling tail rows directly under this build's header, indented 4 spaces (`    <line>`), with **no** repeated `[<name>]` prefix because the build's own header sits directly above them.
  - **Completed (collapsed immediately to 1 row, freeing its tail budget for remaining active builds):**
    - Built / admitted:
      `  [green]✓[/green] [bold]<short-name>[/bold]  [green]built[/green][dim] (<short-reason>)  (<elapsed>)[/dim]`
    - Reused (cache hit or already current):
      `  [green]✓[/green] [bold]<short-name>[/bold]  [dim]reused[/dim]` (with `[dim](<elapsed>)[/dim]` when checked for >= 1s)
    - Failed / did not start:
      `  [red]✗[/red] [bold]<short-name>[/bold]  [red]<short-result>[/red][dim]  (<elapsed>)[/dim]`
    - Cancelled / skipped:
      `  [yellow]![/yellow] [bold]<short-name>[/bold]  [yellow]<short-result>[/yellow][dim]  (<elapsed>)[/dim]`
- **Pool completion and reused-item accounting:**
  - Plain-fork / pack-tree cache hits in `addForkKeys` are recorded on `buildPool` as pre-resolved `reused` entries (no goroutine, no check/build slot).
  - **Zero-build warm launch (`BG-D10`):** if a pool has zero items that need checking or building (all entries are pre-resolved `reused`), `pool.run()` starts no panel and prints nothing. Likewise, if all pool work finishes within `Grace` with nothing built, the panel stays silent.
  - **When the panel was shown (TTY):** on completion, erase the transient live region, flush each item's persistent details (move/store line, tier-3 warnings, and failure tail/log pointers) in declaration order, and print the compact final summary block (one collapsed `✓`/`✗`/`!` line per item in declaration order when not already represented, ending with):
    `[bold]Builds:[/bold] <N> built, <M> reused[, <F> failed][, <C> cancelled]  [dim](<total-elapsed>)[/dim]`
    (omitting zero counts except when `built == 0 && reused > 0`, which prints `<M> reused`).

### 2.3 Concise closed-vocabulary build reasons (`BUI-D3`)

*Designer decision (2026-12-10, reversible by the owner).*

Carry a short reason (`buildStart.shortReason`) alongside the existing full `buildStart.why` (kept for build log headers and full disclosures), using a closed vocabulary (`report-tiers.md` P8):

| Underlying cause | `shortReason` |
| :--- | :--- |
| Plain fork / pack-tree: `forkBuildMissNoPrior` | `first build` |
| Plain fork: `forkBuildMissRevision` (`!IsPackTree`) | `commit changed` |
| Pack-tree: `forkBuildMissRevision` (`IsPackTree`) | `tree changed` |
| Plain fork / pack-tree: `forkBuildMissRecipe` | `recipe changed` |
| Patched fork/extension: patch series or patch branch changed | `patch changed` |
| Patched fork/extension: patch series and recipe both changed | `patch + recipe changed` |
| Patched fork/extension: recipe changed alone | `recipe changed` |
| Patched fork/extension: upstream moved past good build | `upstream updated` |
| Patched fork/extension: no prior good build on this machine | `first build` |
| Patched fork/extension: good build absent from capture store | `cache missing` |
| Patched fork/extension: base fallback build | `base build` |
| Reused (cache hit or already current) | `reused` |
| Any other reason | `rebuilding` |

### 2.4 Stage transitions and inner-jail boot boilerplate filtering (`BUI-D4`)

*Designer decision (2026-12-10, reversible by the owner).*

Use the existing `captureStreams.jailReady` boundary (`buildRun.booted`, `internal/cli/buildreport.go:229`) rather than fragile text-only heuristics to distinguish inner-jail boot from actual build output:

1. **Stage transitions:**
   - `waiting` → `checking` (in `it.check`) → `booting build jail` (in `report.begin`, while `!b.booted`) → `building` (the moment `b.ready()` fires from `jailReady`) → `capturing` (when `b.phase` reports capture/admission) → terminal (`built` / `reused` / `failed` / `cancelled`).
2. **Pre-boot filtering (`!b.booted`):**
   - Every byte on `tailLaunchOut` and `tailLaunchErr` still writes verbatim to `.yolo/logs/build-*.log` and `launch.log`.
   - Any line matching `tier3Line(text)` (warnings, `⚠`, refusals, errors) is **never** filtered: it is captured in `b.warn` and shown in the live tail in `[yellow]`.
   - All other pre-boot lines (`Checking that podman is running…`, `Flake source: …`, `Staging packs…`, image checks, mount setup) are **not** appended to the rolling build tail. Instead, the build displays at most **one** subdued `[dim]` status line reflecting the current pre-boot phase (e.g. `starting sealed build container…`, or `waiting for another build's lock…` when `b.phase` starts with `waiting`), so 4 parallel boots never flood the screen with repeated boilerplate.
3. **Post-boot output (`b.booted == true`):**
   - The moment `b.ready()` fires, the subdued pre-boot status line is cleared and real build lines from `tailJailOut` / `tailJailErr` populate the rolling tail.
   - Single-line entrypoint hand-over noise (`⚡ Executing …`) is skipped from the live tail (still written to `.yolo/logs/build-*.log`).

### 2.5 Dynamic terminal height budgeting (`BUI-D5`)

*Designer decision (2026-12-10, reversible by the owner).*

Size per-active-build tail lines dynamically from available terminal height so the live panel never scrolls past the top of the viewport (which would break ANSI cursor-up redraws):

1. **Terminal height probe:**
   - Add `tty.Height(fd uintptr) int` in `internal/tty/tty.go` using `unix.IoctlGetWinsize(int(fd), unix.TIOCGWINSZ)` (returning `int(ws.Row)`, or `0` when unavailable).
   - Add `Height func() int` to `progress.Config`, wired in `internal/cli/run/launchprogress.go` to `func() int { return tty.Height(os.Stderr.Fd()) }`. Default when `nil` or `<= 0`: **`24` rows**.
2. **Constants and defaults:**
   - `DefaultMaxTailPerBuild = 6` rows per active build (overridden when `Config.TailLines > 0`; `Config.TailLines < 0` disables tails).
   - `panelHeightMargin = 2` rows reserved from `termHeight` so `maxRows = max(1, termHeight - 2)`.
   - Each build's ring buffer retains the latest `maxTailPerBuild` lines even when the current height budget displays fewer rows, so when a sibling build completes and the budget expands, extra recent lines appear immediately.
3. **Pure budget calculation `budgetTailLines(termHeight, totalItems, activeCount, maxPerBuild int) (perActive int, spacer bool)`:**
   - Fixed rows: `fixed = 1 + totalItems` (1 panel header + 1 header line per item).
   - Available tail rows: `avail = maxRows - fixed`.
   - If `activeCount <= 0 || avail <= 0 || maxPerBuild <= 0`: return `perActive = 0, spacer = false`.
   - Otherwise: `perActive = min(maxPerBuild, avail / activeCount)`.
   - `rem = avail - perActive*activeCount`.
   - Section spacing: `spacer = activeCount > 1 && perActive > 0 && rem >= activeCount - 1` (inserts 1 blank line between adjacent active sections only when height allows without reducing `perActive`).
4. **Overflow guard on tiny terminals (`1 + totalItems > maxRows`):**
   - Never emit more than `maxRows` rows in a live frame. Always render the panel header, then prioritize active builds, then remaining items in declaration order up to `maxRows - 2`, followed by a final `[dim]  … and <K> more[/dim]` row. All items still print in full on completion.

### 2.6 Color, `NO_COLOR`, and non-TTY rendering (`BUI-D6`)

*Designer decision (2026-12-10, reversible by the owner).*

- **One color gate (`cli-color.md`):** All panel colors use `internal/richtext.Render(markup, !cfg.Plain)` with the existing 8-tag semantic palette from [`cli-color.md`](../reference/cli-color.md) (`[green]` ok/`✓`, `[red]` fail/`✗`, `[yellow]` warn/cancel/`!`, `[cyan]` active/stage, `[bold]` headers/names, `[dim]` reasons/elapsed/tails/reused). No new raw SGR color literals are introduced outside `internal/richtext`; cursor control escapes remain in `internal/progress` (already inventoried in `internal/tty/inventory_test.go`).
- **ANSI-aware width truncation:** Every live row is truncated to `width - 1` visible columns (counting runes outside ANSI CSI escapes, resetting SGR with `\x1b[0m` if cut inside a styled span) so no row wraps and breaks `moveUp` arithmetic.
- **Plain parity:** Stripping ANSI escapes from a colored frame produces the exact bytes of a `Plain: true` (`NO_COLOR=1`) frame.
- **Non-TTY / `TERM=dumb` (`Live: false`):**
  - Zero ANSI cursor-movement escapes and zero live tail rows.
  - Disclosures print at build start (unchanged).
  - Heartbeats print at `Heartbeat` (default `15s`) in a compact single line using short names and stages:
    `  Builds: <done>/<total> done — <name1> (<stage1>), <name2> (<stage2>) (<elapsed>)`
  - Completion lines (`✓`/`✗`/`!`), warnings, failure tails, and the final `Builds: …` summary line print persistently in declaration order.
- **`TransientWriter` isolation:** All live panel redraws and erasures go through `TransientWriter.WriteTransient`, keeping `launch.log` completely free of redraws and cursor escapes.

### 2.7 Trust disclosures, warnings, failure tails, and logs (`BUI-D7`)

*Designer decision (2026-12-10, reversible by the owner).*

- **Trust/recipe disclosures unchanged ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way), `P4`, [`OQ-RO9`](../reference/report-tiers.md#the-tiers)):** `buildReport.begin` continues to print the full build start disclosure (`build <label>: <what><why>; log: <relpath>` + `<sealDisclosure>; <buildRuns>`) immediately via `pool.say` (above the live panel, persistent in terminal and `launch.log`).
- **Full per-build logs unchanged (`PF-D79`):** Every raw line from all four build-jail streams continues to land in `<workspace>/.yolo/logs/build-<slug>.log` and `launch.log` (`[<key>] <line>`). Boot boilerplate filtering applies exclusively to the live terminal panel.
- **Tier-3 warnings and failure tails unchanged:** `printWarnings` and `failureLines` (last 20 non-warning lines + `its whole output: <log>`) remain intact on every failed or warning-emitting build.

### 2.8 Concurrency, locking, and cancellation (`BUI-D8`)

*Designer decision (2026-12-10, reversible by the owner).*

- **One writer:** `progress.Panel`'s mutex is the sole writer to `w` / `TransientWriter`.
- **Strict lock order:** `buildPool.mu` → `progress.Panel.mu` (never reverse; `Panel` never calls back into `buildPool` under its lock).
- **Redraw throttling:** Subprocess tail writes trigger a redraw at most every `tailRedrawEvery` (`100ms`); state/stage transitions and completions redraw immediately; the 1s tick updates elapsed times.
- **Ctrl-C (`PF-D57`, `PF-D80`):** `buildPool.onFirstInterrupt` switches the panel header to `Cancelling in-flight builds…` immediately; builds that do not start or are interrupted collapse to `! <short-name>  cancelled` (or `interrupted`).
- **Nil safety:** Every new method on `poolItem`, `buildRun`, and `progress.Panel` is a safe no-op on a nil receiver (preserving non-pool `yolo capture` callers).
- **Existing state:** Purely terminal presentation; no config keys, cache layouts, or log formats change.

## 3. Observable outcomes (what done looks like)

1. Launching with 4+ parallel builds on a TTY renders one fixed-order section per build with short names (`pi-fork/pi`, `goldfish`, `pi-subagents`), concise reasons (`patch changed`, `tree changed`, `recipe changed`, `reused`), current stage (`booting build jail` → `building`), elapsed time, and an unprefixed rolling tail directly under each active build.
2. Inner-jail boot boilerplate (`Checking that podman is running…`, `Flake source: …`, `Staging packs…`) does not flood the live tail, while still appearing verbatim in `.yolo/logs/build-*.log` and `launch.log`.
3. As each build completes, its section collapses immediately to a single `✓`/`✗`/`!` line and remaining active builds automatically receive more tail rows within the terminal height budget.
4. When all builds finish, the transient panel clears cleanly and leaves the disclosures, any warnings/failure tails, and a compact summary of what built and what was reused.
5. Under `NO_COLOR=1` or non-TTY pipes, zero ANSI escapes or cursor codes appear, heartbeats remain concise, and all disclosures and summaries stay intact.

## 4. Decision Ledger

All decisions below are **designer decisions (2026-12-10, grounded in owner UX feedback), reversible by the owner**.

| ID | Decision | Settled by |
| :--- | :--- | :--- |
| <a id="BUI-D1"></a>`BUI-D1` | Add `Fork.ShortLabel()` (`f.Bin` for pack-tree programs/extensions, `f.SeriesKey()` for forks, with pool-local collision disambiguation); keep `Fork.Label()` for disclosures and logs | Designer (2026-12-10, from owner UX feedback) |
| <a id="BUI-D2"></a>`BUI-D2` | Replace the single-line pool status + interleaved tail with a fixed-order per-build live `progress.Panel` that collapses completed builds to single-line `✓`/`✗`/`!` rows and ends in a compact `Builds: N built, M reused` summary (staying silent on zero-build warm launches per `BG-D10`) | Designer (2026-12-10, from owner UX feedback) |
| <a id="BUI-D3"></a>`BUI-D3` | Carry a closed-vocabulary `shortReason` (`first build`, `commit changed`, `tree changed`, `recipe changed`, `patch changed`, `patch + recipe changed`, `upstream updated`, `cache missing`, `base build`, `reused`) for build headers while keeping full `why` in logs | Designer (2026-12-10, from owner UX feedback) |
| <a id="BUI-D4"></a>`BUI-D4` | Gate inner-jail boot boilerplate filtering on `captureStreams.jailReady` (`b.booted`): show a single subdued pre-boot status line while `!b.booted` (always passing `tier3Line` warnings through) and real build output once `b.booted == true` | Designer (2026-12-10, from owner UX feedback) |
| <a id="BUI-D5"></a>`BUI-D5` | Add `tty.Height` and `progress.Config.Height` (default `24` rows) with pure `budgetTailLines` allocating `min(6, avail/activeCount)` tail lines per active build, optional section spacing, and overflow protection on tiny terminals | Designer (2026-12-10, from owner UX feedback) |
| <a id="BUI-D6"></a>`BUI-D6` | Style the panel through `internal/richtext` honoring `tty.Color`/`NO_COLOR` (`Plain`), with ANSI-aware visible-width truncation, `TransientWriter` redraw isolation, and concise non-TTY heartbeats | Designer (2026-12-10, applying `cli-color.md`) |
| <a id="BUI-D7"></a>`BUI-D7` | Preserve all trust/recipe disclosures ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way), `P4`, [`OQ-RO9`](../reference/report-tiers.md#the-tiers)), tier-3 warnings, failure tails, and verbatim `.yolo/logs/build-*.log` + `launch.log` output | Designer (2026-12-10, applying `report-tiers.md`) |
| <a id="BUI-D8"></a>`BUI-D8` | Enforce single-writer `Panel.mu`, strict `buildPool.mu` → `Panel.mu` lock order, 100ms tail redraw throttling, Ctrl-C cancelling header, and nil-safe non-pool methods | Designer (2026-12-10) |
