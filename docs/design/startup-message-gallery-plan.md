---
title: "Implementation plan: startup-message gallery (A storybook for startup messages)"
date: 2026-12-08
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Task smg1 (internal/messagegallery core schema, sync recorder, emit-site AST identity, sanitization, and import/orphan gates)"
depends-on:
  - startup-message-gallery.md
tags: [design, startup, messages, terminal, gallery, storybook, dev-tooling, plan]
summary: "Tree-grounded implementation plan for startup-message-gallery.md across its four stages: Stage 1 core recorder/schema/generator/dev-messages and scope-prompt trio, Stage 2 witnessed driven/async progress + Options.StderrWidth seam + contrast set, Stage 3 AST emit-site census/coverage + computed findings + Run-level narrative, and Stage 4 domain-ratchet coverage gate (OQ-SMG1 Option B) + boot-log widening."
---

# Implementation plan: startup-message gallery

**Status:** 2026-12-08. Written against `ee2575b89b25c119c422ccbbd513050f7db2f82d` (with the owner's
[`OQ-SMG1`](startup-message-gallery.md#OQ-SMG1) Option B ruling recorded in `355a81b9b`). Nothing is
built yet. **Design:** [`startup-message-gallery.md`](startup-message-gallery.md) (decisions
[D-SMG1](startup-message-gallery.md#d-smg1-scenarios-live-with-the-code-they-drive-captures-live-in-one-place)–[D-SMG9](startup-message-gallery.md#d-smg9-a-narrative-shows-a-whole-startup-with-every-line-owned-and-counted),
owner ruling [`OQ-SMG1`](startup-message-gallery.md#OQ-SMG1) Option B, withdrawn scope
[`OQ-SMG2`](startup-message-gallery.md#decision-ledger)).

**Precedence.** The design wins on behavior, the tree wins on cosmetic facts, and this plan is
advice and the first thing to be wrong. Do not reopen [`OQ-SMG1`](startup-message-gallery.md#OQ-SMG1)
Option B, the standing no-quiet-launch contract ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way)),
or the design's scope boundary (the gallery records what the code emits and does not rewrite
messages or broker permission policy). **Stop and report, do not commit**, when a named seam is
gone, a proposed red test does not fail for the stated reason, a sibling file is dirty, a fix
crosses a task fence, or an out-of-scope gate fails.

## Existing foundations — reuse, do not rebuild

| Area | Verified tree paths | What it provides |
| :--- | :--- | :--- |
| Approval gallery & fixture idioms | `internal/approvalfixtures/` (`fixture.go`, `gallery.go`, `manifest.go`, `gallery_test.go`), `internal/cli/approvalcapture_test.go` | `html/template` static gallery pattern, `supported`/`synthetic` and evidence labels, sanitized-name validation, canonical JSON encoding, compare-by-default with explicit update env var |
| Loopback gallery recipe | `Justfile` (`dev-storybook`, lines 75–82) | Focused `go test` generation followed by `python3 -m http.server --bind 127.0.0.1` |
| Launch console & markup renderer | `internal/cli/run/console.go` (`printer.print`, `printer.printf`, `printer.verbatim`), `internal/richtext/richtext.go` (`Printer.Print`, `Printer.Printf`, `Render`), `internal/termsafe` | Production markup-to-ANSI/plain rendering and untrusted control-byte visualization |
| Scope-prompt & config-approval callers | `internal/cli/run/preflight.go` (`changePrompter.PromptReport`, `printScopeBlock`, `printChangeRefusal`), `internal/cli/run/approvalpresentation.go` (`wrapApprovalLine`, `approvalPresentationWidth`), `internal/config/scopeapproval.go` (`compareScope`, `scopeBlock`), `internal/config/callbroker.go` | Stage 1 scope-prompt trio entries and wording producers; existing caller fakes in `internal/cli/run/brokeredscope_test.go` and `internal/cli/run/configapproval_test.go` |
| Launch options & stream seams | `internal/cli/run/runcmd.go` (`Options.Stdout`, `Options.Stderr`, `Options.IsTTYStderr`, `Options.Exec`), `internal/cli/run/launchlog.go` | Injected writer, TTY, and subprocess seams plus persistent-log tee preserving `progress.TransientWriter` |
| Stage 2 contrast callers | `internal/cli/run/launchflagdisclosure.go` (`injectLaunchFlagsDisclosed`), `internal/cli/run/launchflagdisclosure_test.go`, `internal/cli/run/patchedforkline.go`, `internal/cli/run/patchedtrees.go`, `internal/cli/run/patchedtreescallsite_test.go`, `internal/entrypoint/requiredservice.go` | Argv disclosure, fork/extension fresh-vs-attach inventory, and required-service refusal/override entries |
| Progress, live tails & guard | `internal/progress/progress.go` (`Config`, `Line`, `TransientWriter`), `internal/progress/tail.go` (`Tail`), `internal/progress/guard.go` (`Guard`, `Around`), `internal/cli/run/launchprogress.go` | Injected `Now`/`Tick`/`Width` clock seams, multi-line live tails (`\x1b[2K`, `\x1b[<N>A`), and guarded interleaved writes |
| `Run`-level launch fakes | `internal/cli/run/forkdelivery_test.go` (`fakePodmanLaunch`, `fakePodmanLaunchIn`), `internal/cli/run/patchedtreescallsite_test.go` | Precedent for driving `Run` end-to-end with fakes for Stage 3's first narrative |
| Entrypoint & boot-log streams | `internal/entrypoint/env.go`, `internal/entrypoint/bootlog.go`, `internal/entrypoint/bootsteps.go` | Separation of terminal stderr and log-only boot lines for Stage 4 widening |
| AST inventory precedent | `internal/tty/inventory_test.go` | `go/parser` AST walk idiom for the emit-site census |
| Local ignored output & suppression envs | `.gitignore:4` (`.yolo/`), `internal/cli/autocapture.go` (`YOLO_NO_AUTO_CAPTURE`), `internal/paths/paths.go` (`YOLO_NO_PROGRAM_READINESS`), `internal/selfupdate/channel.go` (`YOLO_NO_UPDATE_CHECK`) | Git-ignored local gallery output `.yolo/durable/message-gallery/` and effect-suppression flags |

## Planner-settled choices

Two implementation details were explicitly delegated to the planner by
[`startup-message-gallery.md`](startup-message-gallery.md):

1. **Fixed emit-call census list ([D-SMG3](startup-message-gallery.md#d-smg3-source-mappings-come-from-the-call-stack-and-the-syntax-tree-never-from-hand-written-line-numbers)).**
   An emit call is a Go call expression whose selector/callee matches one of these forms:
   - `richtext.Printer`: `.Print`, `.Printf`
   - `run.printer`: `.print`, `.printf`, `.verbatim`
   - `fmt`: `fmt.Fprint`, `fmt.Fprintf`, `fmt.Fprintln`
   - `io`: `io.WriteString`
   - direct writer write: `.Write` on a receiver typed or named as a writer/buffer/stream
   - `progress`: `(*progress.Line).Println`, `(*progress.Line).Write`, `(*progress.Tail).Write`
   - `entrypoint`: `(*entrypoint.Env)` output helpers (added when Stage 4 widens into `internal/entrypoint`)

   Any observed emitter frame whose line does not select one of these forms fails the capture test
   as a **census miss** (A13), forcing the list and the census to stay synchronized with what
   actually runs.

2. **Environment variable and recipe spellings ([D-SMG2](startup-message-gallery.md#d-smg2-evidence-is-captured-from-production-callers-in-three-labelled-classes), [D-SMG5](startup-message-gallery.md#d-smg5-the-page-is-static-html-generated-locally-and-not-committed)).**
   - Capture rewrite gate: `YOLO_UPDATE_MESSAGE_CAPTURES=1`
   - Operator-only gallery output directory (read only by `TestWriteGallery`): `YOLO_MESSAGE_GALLERY_OUT`
   - Baseline Git ref (optional; defaults to `HEAD` in `just dev-messages`, empty or `none` disables baseline comparison): `YOLO_MESSAGE_GALLERY_BASELINE`
   - Editor link URL template override: `YOLO_MESSAGE_GALLERY_EDITOR_URL` (default `vscode://file/{path}:{line}`)
   - Justfile recipe: `just dev-messages port="8766" baseline="HEAD"`

## Map and fences

| Task | Seat | Primary paths | Fence |
| :--- | :--- | :--- | :--- |
| `smg1` | `build` | `internal/messagegallery/` (`schema.go`, `recorder.go`, `emitsite.go`, `sanitize.go`, `harness.go`, `gates_test.go`, `*_test.go`) | Build the core library: v1 schema, canonical JSON, compare/update, Stage 1 sync-only recorder, AST emit-site identity (`pkg.Decl#N`), refuse-first sanitization, test-local env scrubbing & post-run effect checks, and bidirectional orphan + production-import/`cmd/yolo`-dep gates; do not modify production emitters or `Justfile` |
| `smg2` | `build` | `internal/messagegallery/` (`ansi.go`, `sourceindex.go`, `baseline.go`, `generate.go`, `template.html`, `gallery_test.go`, `*_test.go`), `Justfile` | Build the byte-faithful ANSI preview converter, working-tree wording/source index, bounded read-only Git baseline reader, static `html/template` + embedded no-build JS page with CSP, operator-only `TestWriteGallery`, and `just dev-messages`; do not add a `main` package or touch production emitters |
| `smg3` | `build` | `internal/cli/run/messagegallery_scope_test.go`, `internal/messagegallery/captures/config-scope-approval/*.json` | Capture the Stage 1 scope-prompt trio ((a) inactive/empty call broker, (b) active metadata change with unchanged admitted roots, (c) true root addition) with already-approved controls and no/EOF/refusal variants (`width: not probed`); do not alter `compareScope`, `changePrompter`, or broker policy |
| `smg4` | `build` | `internal/messagegallery/` (`witness.go`, `witness_test.go`, `recorder.go`), `internal/cli/run/runcmd.go`, `internal/cli/run/approvalpresentation.go`, `internal/cli/run/approvalpresentation_test.go` | Add Stage 2 witnessed `driven`/`async` attribution and harness clock-driver support to the recorder, and add optional `Options.StderrWidth func() int` seam wired into `approvalPresentationWidth`; do not alter approval wording or wrapping rules |
| `smg5` | `build` | `internal/cli/run/messagegallery_contrast_test.go`, `internal/cli/run/messagegallery_scope_test.go`, `internal/entrypoint/messagegallery_services_test.go`, `internal/progress/messagegallery_progress_test.go`, `internal/messagegallery/captures/<domain>/*.json` | Capture the Stage 2 contrast set (probed-width config approval, launch-flag argv disclosure, fork/extension fresh-vs-attach inventory, required-service failure, warm/cold progress with multi-line live tails and `progress.Guard`, plus first `helper` scenarios for pathological widths, non-ASCII tables, and `hostile-input` OSC); do not rewrite messages |
| `smg6` | `build` | `internal/messagegallery/` (`census.go`, `findings.go`, `generate.go`, `template.html`, `*_test.go`), `internal/cli/run/messagegallery_narrative_test.go`, `internal/messagegallery/captures/narrative/*.json` | Implement the AST emit-site census (5 statuses), coverage page, computed findings, and the first `Run`-level narrative with domain gutter, tally, domain dimming, and required-fact badges linking `report-tiers.md`; do not add any launch-output hiding control |
| `smg7` | `build` | `internal/messagegallery/` (`ratchet.go`, `ratchet_test.go`, `schema.go`, `generate.go`, `template.html`), `internal/entrypoint/messagegallery_boot_test.go`, `internal/messagegallery/captures/<domain>/*.json` | Implement Stage 4's domain-ratchet coverage gate ([`OQ-SMG1`](startup-message-gallery.md#OQ-SMG1) Option B), add initial entrypoint/boot-log (`log-only` + `stdout` lane) captures and explicit `uncovered` registrations for direct-`os.Stderr` domains, add optional `native` capture schema support, and emit a local shared index linking the message and approval galleries |
| `smg8` | `verify` | `docs/design/startup-message-gallery.md`, `docs/design/startup-message-gallery-plan.md` | Run combined verification across `internal/messagegallery`, `internal/cli/run`, `internal/entrypoint`, `internal/progress`, and `internal/config`, verify `cmd/yolo` dependency exclusion and `TestWriteGallery`, run `scripts/vantage-check.sh`, and advance both docs to `stage: BUILT` |

## Reuse and traps

- **Zero production imports of `internal/messagegallery` (D-SMG8, D6).** Only `_test.go` files in
  other packages may import `internal/messagegallery`, and `go list -deps ./cmd/yolo` must never
  contain `internal/messagegallery`. Never add a `cmd/` binary or generator `main` package;
  `TestWriteGallery` (no-op unless `YOLO_MESSAGE_GALLERY_OUT` is set) is the sole generator entry
  point.
- **`internal/progress` is one flat package.** `tail.go` (`(*Line).Tail`) and `guard.go` (`Guard`,
  `Around`) live directly in `internal/progress/`, not a `progress/tail` subpackage.
- **Unverified assumptions to pin early in `smg1`, `smg4`, `smg6`:**
  - **U8 (multiline call spans):** Write a dedicated unit test in `smg1` with a multi-line
    `fmt.Fprintf(...)` call to verify whether `runtime.Callers`'s reported line falls inside the
    innermost `ast.CallExpr` span (handle both first-line and closing-paren-line cases cleanly).
  - **U9 (`-trimpath` frame paths):** Resolve `runtime.Frame.File` relative to the Go module root
    (`go.mod` ancestor) by stripping either the absolute repo root or the module path prefix
    (`github.com/mschulkind-oss/yolo-jail/`), and test both forms in `smg1`.
  - **U4 (`Run`-level narrative without real `PATH` binaries):** `fakePodmanLaunchIn` in
    `internal/cli/run/forkdelivery_test.go` currently places a `#!/bin/sh` fake `podman` on
    `PATH=/bin:/usr/bin`. In `smg6`, drive `Run` with D-SMG8's scrubbed empty `PATH` + injected
    `o.Exec` / `o.LookPath` (or a declared fake-exec seam that records the spawn mark) so no
    undeclared shell command runs and the spawn mark anchors pack host-access disclosures (B3).
  - **U7 (wording-site matching):** Split non-test string literals at format verbs and match static
    fragments against plain captured text; verify in `smg2`/`smg3` that `scopeBlock` and
    `compareScope` resolve cleanly and add pins only where genuinely ambiguous.
  - **U10 (witness marks for Stage 2 progress/subprocess):** Confirm in `smg4`/`smg5` that the
    faked step body or subprocess opener runs under the production entry so its recorded mark has
    the entry on its stack; if any candidate cannot, register it as `helper` ("pump only") rather
    than relaxing the witness rule.
- **TMPDIR leak gate and deterministic captures.** Every test runs under `scripts/tmp-leak-gate.py`
  in `just test-fast`. Use `t.TempDir()` for fixture trees and `TestWriteGallery` tests, never write
  to literal `/tmp`, and scrub real home/user/host/temp paths from captures (refusing by default per
  D-SMG8, B10, D3, D8).
- **Stage 1 does not prescribe broker prompt policy.** Scenarios (a) and (b) in `smg3` record
  whatever `compareScope` / `changePrompter` does on the day `smg3` lands (`does not ask` vs
  `asks`), with required facts restricted to existing caller assertions (e.g., record unchanged on
  no/EOF, next step on unattended refusal; B17–B19).
- **Truthful width claims.** In `smg3` (before `smg4` lands `Options.StderrWidth`), approval
  variants must carry `width: not probed` (C4). Once `smg4` wires `Options.StderrWidth` into
  `approvalPresentationWidth`, `smg5` captures true 40/60/80/120-column approval variants (C5).
- **Per-file capture ownership.** Each scenario writes only `internal/messagegallery/captures/<domain>/<id>.json`
  when `YOLO_UPDATE_MESSAGE_CAPTURES=1` is set, so concurrent `go test ./...` runs never contend on
  a shared file (D-SMG1).

## Tasks

### Task smg1: Build `internal/messagegallery` core schema, sync recorder, emit-site AST identity, sanitization, and gates

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Creates:** `internal/messagegallery`, `internal/messagegallery/schema.go`, `internal/messagegallery/recorder.go`, `internal/messagegallery/harness.go`, `internal/messagegallery/emitsite.go`, `internal/messagegallery/sanitize.go`, `internal/messagegallery/gates_test.go`
- **Verify:** `go test -short -timeout 60s ./internal/messagegallery`
- **Criteria:**
  - **c1:** `internal/messagegallery/schema.go` defines schema version `1` (`Capture`, `Scenario`, `Variant`, `Segment`, `Mark`, `RequiredFact`, `EffectExpectation`, `Uncovered`, evidence classes `caller`/`helper`/`native`, attributions `sync`/`driven`/`async`, streams `stderr`/`stdout`/`log-only`/`boot-log`, `supported`/`synthetic`, outcome `proceeds`/`asks`/`does-not-ask`/`refuses`) with deterministic canonical JSON encoding (`Encode`) that omits line numbers and produces byte-identical output across repeated runs (B10).
  - **c2:** `internal/messagegallery/recorder.go` and `harness.go` implement `io.Writer` stream wrappers (including `progress.TransientWriter` support), automatic emitter and caller-chain extraction via `runtime.Callers` skipping rendering plumbing (`internal/richtext`, `internal/progress`, console wrappers, recorder/tee) and stdlib, Stage 1 `sync`-only attribution enforcement (rejecting `driven`/`async` segments in Stage 1 and rejecting direct-helper calls claiming `caller`; B2, B16), required-fact assertions including `"before mark X"` ordering (B3, B4), test-local env scrubbing (`HOME`, config dirs, empty `PATH`, credential vars cleared, `YOLO_NO_AUTO_CAPTURE`/`YOLO_NO_PROGRAM_READINESS`/`YOLO_NO_UPDATE_CHECK` set without mutating the developer's shell env; D8), post-run fixture-tree diff and fake-exec log checks (D1, D2), and per-file compare/update controlled by `YOLO_UPDATE_MESSAGE_CAPTURES=1` (D-SMG1, D-SMG2).
  - **c3:** `internal/messagegallery/emitsite.go` maps an observed emitter frame's file and line via `go/parser` to `<pkg>.<TopLevelDecl>#<N>` (folding closures into their enclosing top-level declaration, A14) against the fixed emit-call census list: marks two listed calls on one line as `ambiguous` with both ordinals (A12), fails red on an unlisted call form as a census miss (A13), handles multiline call expressions (U8) and module-root/`-trimpath` frame paths (U9), and ignores line-number shifts from comments/blank lines (A10).
  - **c4:** `internal/messagegallery/sanitize.go` enforces refuse-first sanitization before capture write and generation: rejects captures containing real home dir, user name, host name, or temp root unless `path-substituted` is declared (D3), rejects token-shaped strings, non-example e-mails, and opaque blobs (D4), and rejects unknown ANSI/OSC sequences unless `hostile-input` is declared (C8).
  - **c5:** `internal/messagegallery/gates_test.go` implements (1) the bidirectional `go/parser` orphan gate checking every registered scenario has a capture and every capture has a registration (B9), and (2) the production-import gate verifying no non-test file outside `internal/messagegallery` imports it and `go list -deps ./cmd/yolo` excludes it (D6). Unit tests cover all c1–c5 behaviors.

### Task smg2: Build static HTML generator, source/wording index, baseline Git reader, and `just dev-messages`

- **Seat:** build
- **After:** smg1
- **Waits on questions:** none
- **Creates:** `internal/messagegallery/ansi.go`, `internal/messagegallery/sourceindex.go`, `internal/messagegallery/baseline.go`, `internal/messagegallery/generate.go`, `internal/messagegallery/template.html`, `internal/messagegallery/gallery_test.go`
- **Verify:** `go test -short -timeout 60s ./internal/messagegallery`
- **Criteria:**
  - **c1:** `internal/messagegallery/ansi.go` converts captured bytes for the five views (Styled, Escapes visible, Plain, Final frame, Persistent log): interprets only the SGR subset emitted by `richtext`/`progress`, `\r`, `\x1b[K`, `\x1b[2K`, and `\x1b[<N>A` for multi-line live tails; renders any unknown escape or OSC as a visible token without interpreting it or creating links (C7); draws each variant in a fixed N-column box with no browser rewrap and a marked overflow zone (C3); computes byte length and rune count and flags non-ASCII lines `"column count approximate"` (C6); separates `stderr`, `stdout`, `log-only` (marked `"not on screen"`), and `boot-log` lanes with a merged-order toggle (C11, C12).
  - **c2:** `internal/messagegallery/sourceindex.go` parses non-test Go files under `internal/` at generation time to resolve emit-site ordinals to exact call-expression `path:line` (A15) and match wording sites by splitting string literals at format verbs (longest match wins, all ties shown, A5); validates working-tree scenario pins (failing red on a broken working-tree pin, E10) and renders editor links via `YOLO_MESSAGE_GALLERY_EDITOR_URL` (default `vscode://file/{path}:{line}`) with copyable `path:line` text.
  - **c3:** `internal/messagegallery/baseline.go` implements the bounded read-only Git reader restricted to ref resolution, listing the capture dir at commit, reading a capture file at commit, reading named source files at commit, and one log read per capture file for `"capture last changed at <commit>"` (E16). Baseline panes resolve emit sites, wording sites, and pins strictly against baseline source (never current source), emit plain copyable `path:line at <commit>` + `git show` (never editor links), compute site fate (`same site in working tree`, `declaration present, site renumbered`, `declaration gone`; E8), and never fail working-tree generation on missing baseline dir/capture/file, removed scenarios, unreadable baseline schema, or broken baseline pins (E9, E12–E14, E17).
  - **c4:** `internal/messagegallery/generate.go` and `template.html` emit a self-contained static HTML page via `html/template` with a CSP forbidding network loads, HTML escaping for hostile text (D7), full visibility with JS disabled (E7), a small embedded no-build script for search/filter/pane-selection, side-by-side comparison (two variants, two scenarios, working vs baseline; E1, E2), and valid `"0 scenarios"` output on an empty capture directory. `TestWriteGallery` in `gallery_test.go` is a no-op unless `YOLO_MESSAGE_GALLERY_OUT` is set.
  - **c5:** `Justfile` adds `dev-messages port="8766" baseline="HEAD"`: validates the baseline ref before generating (stopping with instructions to run without a baseline if unresolved, E11), runs capture tests in compare mode (stopping and printing the failing package's update command if stale, E15), generates into `.yolo/durable/message-gallery/`, and serves on `127.0.0.1:{{port}}` with no publish/deploy step (D5, E18).

### Task smg3: Capture the Stage 1 scope-prompt trio in `internal/cli/run`

- **Seat:** build
- **After:** smg1, smg2
- **Waits on questions:** none
- **Creates:** `internal/cli/run/messagegallery_scope_test.go`, `internal/messagegallery/captures/config-scope-approval/`
- **Verify:** `go test -short -timeout 90s ./internal/cli/run ./internal/messagegallery`
- **Criteria:**
  - **c1:** `internal/cli/run/messagegallery_scope_test.go` registers and runs the three Stage 1 `caller` scenarios through `changePrompter.PromptReport` / `printChangeRefusal` (reusing fakes from `brokeredscope_test.go` and `configapproval_test.go`):
    - a selected call broker whose capability is inactive/empty;
    - an active broker with changed declaration metadata and unchanged admitted roots (workspace config unchanged);
    - a true root addition.
  - **c2:** Each scenario includes an already-approved control variant that records `"does not ask"` as a first-class tile (B7), plus interactive no, EOF, and unattended refusal variants wherever the gate asks (B5, B6), across color, `NO_COLOR`, and no-TTY plain variants (C1, C2), with approval width variants honestly labelled `width: not probed` (C4).
  - **c3:** Scenarios (a) and (b) record whatever outcome the gate produces without asserting prompt policy (B17, B18); scenario (c) asserts only what existing caller tests already assert (record unchanged on no/EOF, next step on unattended refusal; B19). No production emitter, `compareScope`, or broker logic is modified (F1).
  - **c4:** Captures are committed under `internal/messagegallery/captures/config-scope-approval/*.json`; `go test -short ./internal/cli/run ./internal/messagegallery` passes (including orphan gate, sanitization, and source-index resolution verifying A1, A2, A3, B5–B7).

### Task smg4: Add witnessed `driven`/`async` attribution, clock-driver harness, and `Options.StderrWidth` seam

- **Seat:** build
- **After:** smg1
- **Waits on questions:** none
- **Creates:** `internal/messagegallery/witness.go`, `internal/messagegallery/witness_test.go`
- **Verify:** `go test -short -timeout 60s ./internal/messagegallery ./internal/cli/run`
- **Criteria:**
  - **c1:** `internal/messagegallery/witness.go` extends the `smg1` recorder to support `driven` (harness clock-driver frame directly above production frames) and `async` (production goroutine with zero test frames) attributions for Stage 2+ scenarios, accepting them in `caller` evidence only when a named witness mark was recorded earlier in the same variant with an entry-backed production stack and the segment arrived on a writer handed exclusively to the entry (A6, B14).
  - **c2:** Unit tests in `internal/messagegallery/witness_test.go` pin all rejection cases: unwitnessed pump-only scenario cannot claim `caller` (must be `helper` labelled `"pump only"`, B11); test-started pump goroutine claiming `caller` fails red (B12); witness mark recorded without entry on stack or after segment fails red (B13); test code other than the harness clock driver calling production redraw directly fails red (B15).
  - **c3:** `internal/cli/run/runcmd.go` adds optional `StderrWidth func() int` on `Options`, and `approvalPresentationWidth` in `internal/cli/run/approvalpresentation.go` calls `o.StderrWidth()` when non-nil (falling back to `tty.Width(os.Stderr.Fd())` when nil, preserving the 40-column terminal floor and 0 for non-TTY). `internal/cli/run/approvalpresentation_test.go` pins both injected widths (e.g., 40, 60, 80, 120) and the non-TTY 0 behavior (C5).

### Task smg5: Capture the Stage 2 contrast set across `cli/run`, `entrypoint`, and `progress`

- **Seat:** build
- **After:** smg2, smg3, smg4
- **Waits on questions:** none
- **Creates:** `internal/cli/run/messagegallery_contrast_test.go`, `internal/entrypoint/messagegallery_services_test.go`, `internal/progress/messagegallery_progress_test.go`, `internal/messagegallery/captures/`
- **Verify:** `go test -short -timeout 120s ./internal/cli/run ./internal/entrypoint ./internal/progress ./internal/messagegallery`
- **Criteria:**
  - **c1:** `internal/cli/run/messagegallery_contrast_test.go` adds `caller` scenarios for:
    - config change (no/EOF/refusal) at probed widths 40, 60, 80, and 120 using `Options.StderrWidth` (C5);
    - before/after argv launch-flag disclosure via `injectLaunchFlagsDisclosed` (failing red if the disclosure call is deleted, B1);
    - fork and extension inventory with fresh-launch vs attach contrast (`patchedforkline` / `patchedtrees`).
    `messagegallery_scope_test.go` is updated to use `Options.StderrWidth` where probed-width variants apply.
  - **c2:** `internal/entrypoint/messagegallery_services_test.go` adds a `caller` scenario for required-service failure (`internal/entrypoint/requiredservice.go`: refusal vs `YOLO_ALLOW_UNREACHABLE_SERVICES=1` override).
  - **c3:** `internal/progress/messagegallery_progress_test.go` adds `caller` (with witnessed `driven`/`async` segments and fake-clock offsets) or honestly labelled `helper` scenarios for warm silence (`"silent by design"`, C9) and cold progress with multi-line live tails (`progress.Line`, `progress.Tail`, `progress.Guard`), verifying grace/heartbeat/redraw/result ticks and that the persistent-log view omits transient redraws (C10).
  - **c4:** First `helper` scenarios cover pathological widths (e.g., 40-column `wrapApprovalLine`), a non-ASCII scope table showing byte-alignment misalignment with `"column count approximate"` (C6), and a `hostile-input`-declared OSC sequence rendered as a visible token without links (C7), each naming its supplemented `caller` scenario or `caller: uncovered` (B8). All captures are committed under `internal/messagegallery/captures/<domain>/` and pass all gates.

### Task smg6: Implement AST emit-site census, coverage page, computed findings, and first `Run`-level narrative

- **Seat:** build
- **After:** smg2, smg5
- **Waits on questions:** none
- **Creates:** `internal/messagegallery/census.go`, `internal/messagegallery/findings.go`, `internal/cli/run/messagegallery_narrative_test.go`, `internal/messagegallery/captures/narrative/`
- **Verify:** `go test -short -timeout 120s ./internal/messagegallery ./internal/cli/run`
- **Criteria:**
  - **c1:** `internal/messagegallery/census.go` walks non-test Go files in the startup packages (`internal/cli/run`, `internal/entrypoint`, and message-producing `internal/config`) using the exact same emit-call forms and `<pkg>.<Decl>#<N>` identity as `emitsite.go`, classifies every site into one of the five statuses (`covered`, `witnessed`, `helper-only`, `ambiguous`, `uncovered`; A7–A9, A12), and renders the coverage page grouped by domain with explicit reasons for `uncovered` tiles (E6, F3).
  - **c2:** `internal/messagegallery/findings.go` computes and displays the four automated findings in the generated page: lines past variant width (C3), repeated near-identical lines, a refusal whose last screen line is not the next step (B6), and a required fact present only on a log-only stream.
  - **c3:** `internal/cli/run/messagegallery_narrative_test.go` captures the first `Run`-level narrative using scrubbed-env/injected-exec fakes (no real `PATH` binaries, D-SMG8) with a spawn mark that anchors pack host-access disclosures as required facts before spawn (B3). Where the faked launch stops short of a container boot, the scenario story states where it stops (D-SMG9).
  - **c4:** `generate.go` and `template.html` render narratives as one terminal column with a domain-colored gutter, a header tally (total screen lines, lines per domain, required-fact lines; E3), domain filtering that dims other lines in place (E4), and `"required"` badges linking `report-tiers.md` without adding any control that hides launch output (E5).

### Task smg7: Implement Stage 4 domain-ratchet coverage gate ([`OQ-SMG1`](./startup-message-gallery.md#OQ-SMG1) Option B), boot-log widening, and gallery index

- **Seat:** build
- **After:** smg6
- **Waits on questions:** none
- **Creates:** `internal/messagegallery/ratchet.go`, `internal/messagegallery/ratchet_test.go`, `internal/entrypoint/messagegallery_boot_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/messagegallery ./internal/entrypoint ./internal/cli/run`
- **Criteria:**
  - **c1:** `internal/messagegallery/ratchet.go` and `ratchet_test.go` implement [`OQ-SMG1`](startup-message-gallery.md#OQ-SMG1) Option B: a committed list of ratcheted domains where `go test ./internal/messagegallery` fails if any emit site in a ratcheted domain has status other than `covered` or `witnessed` (`helper-only`, `ambiguous`, and `uncovered` all fail), while non-ratcheted domains report only. Unit tests pin both a ratcheted-domain regression failure and an unratcheted-domain pass.
  - **c2:** `internal/entrypoint/messagegallery_boot_test.go` adds initial entrypoint/boot-log scenarios exercising the `log-only` lane (`"not on screen"`, excluded from screen tally; C11) and `stdout` payload lane with merged-order view (C12); any remaining direct-`os.Stderr` domains are explicitly registered as `uncovered` with their reason (F3).
  - **c3:** The `messagegallery` schema and generator (from `smg1` and `smg2`) support optional `native` captures (labelled clearly as one terminal's human-captured output) and emit a local shared index page in `.yolo/durable/message-gallery/` linking the message gallery and the approval gallery without modifying the public site build.

### Task smg8: Verify combined suite, acceptance scenarios, and advance design docs to `stage: BUILT`

- **Seat:** verify
- **After:** smg1, smg2, smg3, smg4, smg5, smg6, smg7
- **Waits on questions:** none
- **Verify:** `go test -short -timeout 180s ./internal/messagegallery ./internal/cli/run ./internal/entrypoint ./internal/progress ./internal/config`
- **Criteria:**
  - **c1:** `go test -short -timeout 180s ./internal/messagegallery ./internal/cli/run ./internal/entrypoint ./internal/progress ./internal/config` passes cleanly with all tasks combined, `go list -deps ./cmd/yolo | grep -F internal/messagegallery` exits non-zero (absent), and running `TestWriteGallery` into a temp directory produces valid HTML with zero TMPDIR leaks.
  - **c2:** `scripts/vantage-check.sh docs/design/startup-message-gallery.md docs/design/startup-message-gallery-plan.md` passes.
  - **c3:** `docs/design/startup-message-gallery.md` and `docs/design/startup-message-gallery-plan.md` are updated to `stage: BUILT` with commit SHAs, date, and test evidence, and the Decision Ledger `Built` column in [`startup-message-gallery.md`](./startup-message-gallery.md) reflects the landed implementation.
