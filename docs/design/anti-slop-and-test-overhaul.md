---
title: "Anti-slop and test overhaul — v0.23, v0.25, and v0.26"
date: 2026-12-03
status: draft
stage: DESIGN
next: "Rule OQ-AS1..OQ-AS4 (plus open OQ-VP1 and OQ-DW3), then start Layer 1 (v0.23)"
tags: [design, ux, testing, quality, docs, roadmap]
summary: "Three planned releases to remove vibe-coded prose, noisy startup logs, dead code, and slow/brittle tests before broader coworker and HN sharing: surface UX and onboarding (v0.23), critical-layer pruning and test overhaul (v0.25), and public docs/CLI editorial review (v0.26)."
vantage:
  status-chip: true
---

# Anti-slop and test overhaul — v0.23, v0.25, and v0.26

**Status:** DESIGN, 2026-12-03. Nothing built. Baseline: `v0.21.0` in [`CHANGELOG.md`](../../CHANGELOG.md).

> **In short.** Three sequential passes clean up what rapid AI-assisted iteration left behind:
> **v0.23** fixes user-facing wording, launch noise, and first-run onboarding; **v0.25** prunes
> dead/over-abstracted TCB code and replaces redundant, slow, prose-pinning tests with faster
> behavioral and boundary coverage; **v0.26** finishes with a cold-reader editorial pass over
> `README.md`, `userguide/`, `--help`, and first-run output.

**Needs your ruling:** [OQ-AS1](#OQ-AS1), [OQ-AS2](#OQ-AS2), [OQ-AS3](#OQ-AS3), [OQ-AS4](#OQ-AS4)
(plus two already filed questions this work touches:
[OQ-VP1](../plans/cli-visual-polish.md#OQ-VP1) and [OQ-DW3](docs-website.md#OQ-DW3)).

**Reads with:** [`plain-language-principle.md`](../reference/plain-language-principle.md),
[`happy-path-principle.md`](../reference/happy-path-principle.md),
[`report-tiers.md`](../reference/report-tiers.md),
[`message-style.md`](message-style.md),
[`startup-message-gallery.md`](startup-message-gallery.md),
[`cli-visual-polish.md`](../plans/cli-visual-polish.md),
[`test-suite-speed.md`](../plans/test-suite-speed.md), and
[`open-source-hygiene.md`](../reference/open-source-hygiene.md).

---

## 1. Existing work and why another pass is needed

Several cleanup efforts already exist, so these milestones build on them rather than adding new
style docs or lint frameworks.

| Area | What exists now | Why it is not enough |
| :--- | :--- | :--- |
| **CLI messages & style** | [`message-style.md`](message-style.md) (`S1`–`S13`, `MSG-D1`–`MSG-D5`), [`message-rewrites/`](../research/message-rewrites/README.md) (~1,100 messages), [`cli-visual-polish.md`](../plans/cli-visual-polish.md) | Wrong-today bugs landed, but the ~1,100 style rewrites did not. `--help`, usage text, briefings, and `README.md` were out of scope. Frozen `yolo run` lines still wait on [`OQ-VP1`](../plans/cli-visual-polish.md#OQ-VP1). |
| **Startup output** | [`report-tiers.md`](../reference/report-tiers.md) ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way): no quiet mode), [`diagnostics-past-the-boundary.md`](../reference/diagnostics-past-the-boundary.md) (`e.note`, `boot.log`), [`startup-message-gallery.md`](startup-message-gallery.md) | `startup-message-gallery` is unbuilt (`stage: DESIGN`), and nothing sets a line budget separating what belongs on stderr from what belongs in `launch.log`/`boot.log`. |
| **Tests & speed** | [`test-suite-speed.md`](../plans/test-suite-speed.md), [`scripts/go_packages.py`](../../scripts/go_packages.py) (`SHORT_TEST_TIMEOUT = "3h"`), [`scripts/nightly-shard.py`](../../scripts/nightly-shard.py), [`AGENTS.md`](../../AGENTS.md#testing) | Clock sleeps were shortened, yet `internal/cli` (~2,347 tests, >20k `git` spawns; 1,127–1,574 s on Mac) and `internal/cli/run` (~1,471 tests) still dominate, `ci.yml` shards round-robin, and many tests pin prose or callees. |
| **Public docs & hygiene** | [`open-source-hygiene.md`](../reference/open-source-hygiene.md) (`OS-D1`–`OS-D4` built), [`vantage-check.sh`](../../scripts/vantage-check.sh), [`check-userguide-closed-tree.py`](../../scripts/check-userguide-closed-tree.py) | Link checks pass while content rots: [`README.md`](../../README.md) still shows `config.jsonc`, JSON `packs`, and stale changelog rules; [`help.go`](../../internal/cli/help.go) still prints `"HOST notch"` and stale `pack` blurbs. |

---

## 2. Layer 1 (`v0.23`) — Surface UX, prose, and logging

**Goal.** Make every interactive command, refusal, and healthy jail launch read clearly in plain
English, with no internal project jargon and no wall of startup chatter.

### Scope

1. **Finish the message sweep.** Move `S1`–`S13` from [`message-style.md`](message-style.md) into
   [`plain-language-principle.md`](../reference/plain-language-principle.md), delete
   [`message-style.md`](message-style.md), and apply [`message-rewrites/`](../research/message-rewrites/README.md)
   across `internal/cli`, `run`, `check`, `entrypoint`, `config`, `packload`, and brokers.
2. **Close open surface polish calls.** Resolve [`OQ-VP1`](../plans/cli-visual-polish.md#OQ-VP1)
   (coloring `↳ mise install` / `↳ bootstrap`) and [`OQ-DW3`](docs-website.md#OQ-DW3) (guide URLs
   vs repo paths in printed errors), plus [`help.go`](../../internal/cli/help.go) jargon (`"HOST notch"`).
3. **Prune launch and boot stderr noise.** Audit every emitter on a cold and warm `yolo -- <agent>`
   launch (including fork/patch lines, pack staging, and entrypoint boot steps) under
   [OQ-AS1](#OQ-AS1) and [OQ-AS3](#OQ-AS3), moving routine diagnostics to `launch.log`/`boot.log`
   (`e.note`) while keeping required trust disclosures and stops intact.
4. **2-minute Mac + Linux onboarding audit.** Time a clean-state user flow on macOS (`apple-container-self`
   and `seatbelt-self`) and Linux (rootless `podman-self`): `brew install` -> `yolo init-user-config`
   -> `yolo pack add claude` -> `yolo check` -> `yolo -- claude`. Fix every confusing prompt, dead-end
   warning, or awkward pause observed in the terminal output.

### Acceptance rubric (`v0.23`)

- **Zero jargon or IDs in user output:** `rg` across non-test user messages finds no `OQ-*`, `*-D*`,
  `docs/design/`, or undefined internal nouns (`notch`, `keeper`, `doorway`, `floor`, `surface`,
  `contribution`, `working set`).
- **One refusal shape:** Every error/refusal states what `yolo` did not do, why, and one copy-paste
  command or concrete actor (`S1`–`S13`, [`happy-path-principle.md`](../reference/happy-path-principle.md)).
- **Readable healthy launch:** On a warm launch with one agent pack, stderr carries only the launch
  header, required trust disclosures, and any warning/actionable stop; routine per-step chatter sits
  in `launch.log`/`boot.log`.
- **Verified onboarding transcripts:** Fresh Mac and Linux session logs confirm a user reaches an
  agent prompt without hitting false config advice or unexplained waits.

---

## 3. Layer 2 (`v0.25`) — Critical-layer code and test suite overhaul

**Goal.** Shrink the trusted computing base (TCB) and launch hot paths so every line is reviewable,
and cut test drag while raising confidence in real boundaries.

### Scope

1. **Prune the TCB and hot paths.** Audit `cmd/*`, `internal/cli/run`, `internal/entrypoint`,
   `internal/config`, `internal/packload`, `internal/macosuser`, and the brokers (`gitbroker`,
   `githubbroker`, `brokerhook`, `svcendpoint`). Delete dead exports, single-caller pass-throughs,
   and over-abstracted option structs that obscure security boundaries ([OQ-AS4](#OQ-AS4)).
2. **Overhaul unit tests (`internal/cli`, `internal/cli/run`, `internal/entrypoint`).**
   - Delete or merge tests that pin exact message phrasing, test uncalled helpers, or repeat trivial
     config permutations already proven once ([OQ-AS2](#OQ-AS2)).
   - Replace literal prose goldens with behavioral assertions (exit status, security refusal, state
     preservation, required disclosure facts) and call-site reachability proofs.
   - Decouple shared `t.Setenv` / package-global hooks in the heaviest `internal/cli` patched-fork
     fixtures (`newPatchedFixture`) so expensive unit tests do not serialize behind one global lock.
3. **Speed up and rebalance integration tests (`./integration`).**
   - Keep serial package rules (`AGENTS.md`), and merge redundant container-boot tests that test
     independent read-only assertions (continuing commit `c4ae68a`'s pattern).
   - Port [`nightly-shard.py`](../../scripts/nightly-shard.py)'s duration-balanced partitioning to
     [`.github/workflows/ci.yml`](../../.github/workflows/ci.yml)'s Linux integration shards (currently
     round-robin across 2 runners), keeping `integration-complete` exhaustive.
   - Add boundary tests where gaps exist: symlink/path containment, fail-closed broker scopes, attach
     skew, and container-to-host isolation.

### Acceptance rubric (`v0.25`)

- **No silent coverage drops:** Every deleted unit test cites either (a) the deleted production code,
  or (b) the surviving caller/boundary test that fails if the production behavior breaks.
- **Zero callee-only or timed tests added:** Every new/rewritten test fails when its production call
  site is removed and waits on events/deadlines rather than wall-clock sleeps.
- **Measured speedup:** Re-run [`test-suite-speed.md`](../plans/test-suite-speed.md)'s unit and
  integration recipes cleanly; record reduced `go test -short ./...` wall time, fewer `git` starts
  in `internal/cli`, and tighter integration shard spread in CI.
- **Gate green:** `just check-ci` (Linux + Darwin `vet`/`staticcheck`, `gofmt`, `tmp-leak-gate.py`,
  `vantage-check`) and full `./integration` pass on the combined tree.

---

## 4. Layer 3 (`v0.26`) — Public face and HN readiness

**Goal.** Make the public entry points read like careful human technical writing for skeptical first-time
readers on Hacker News and coworkers.

### Scope

1. **[`README.md`](../../README.md):** Fix stale facts immediately (`config.jsonc` -> `config.toml`,
   `"packs": ["claude"]` -> `yolo pack add claude`, `CHANGELOG.md` `[Unreleased]` note ->
   [`AGENTS.md`](../../AGENTS.md)'s release-time rule), cut architecture throat-clearing above the
   fold, and lead with a clear mental model, prerequisites, and copy-paste quick start.
2. **`userguide/` (32 pages):** Edit [`userguide/README.md`](../../userguide/README.md),
   [`getting-started.md`](../../userguide/getting-started.md), `guides/macos.md`, `guides/loopholes.md`,
   and `reference/cli-reference.md` for crisp openings, no duplicated prose across sibling pages, and
   exact parity with `v0.23` CLI output.
3. **CLI `--help` and first-run flow:** Group the 44 flat commands in [`help.go`](../../internal/cli/help.go)
   into clear sections (Launch, Setup & Check, Config & Packs, Approvals & Brokers), fix the stale
   `pack` blurb/comment, tighten verbose subcommand usage blocks, and verify `yolo init-user-config`,
   `yolo init`, and `yolo check` read cleanly together.

### Acceptance rubric (`v0.26`)

- **Cold-reader edit pass:** Zero unprompted AI clichés ("seamless", "comprehensive", "robust",
  "empower"), zero unexplained internal nouns, and every front-page claim backed by a shipped command.
- **Executable quick start:** Every command in `README.md` and `getting-started.md` runs verbatim on
  a fresh Linux and macOS host without undocumented flags or stale filenames.
- **Automated checks + human read-through:** `just check-ci` (`vantage-check.sh userguide/`,
  `check-userguide-closed-tree.py`, `TestEveryRegisteredCommandIsListedInHelp`,
  `TestEveryRegisteredCommandAnswersHelp`) passes, followed by a human read-through of rendered pages.

---

## 5. Anti-slop guardrails for agents

Agents executing Layers 1–3 follow four rules so the cleanup does not create a second cleanup:

1. **Work in small, domain-scoped slices.** Never rewrite dozens of files in one blind batch; inspect
   callers and read every emitted string aloud as a first-time user.
2. **Do not invent new lint DSLs or abstraction layers.** Reuse `just lint-ci`, Go AST tests
   (like `tty/inventory_test.go`), and `scripts/vantage-check.sh`.
3. **Never weaken trust disclosures or fail-closed gates** ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way), `workspacescopeguard`, broker
   scope checks) while shortening output or simplifying code.
4. **Update tests only for what the slice owns.** If a test fails because its prose changed, check
   whether that test should become a behavioral/required-fact assertion instead of updating a brittle string.

---

## 6. Open questions

1. 💬 <a id="OQ-AS1"></a>**OQ-AS1: In `v0.23`, how much healthy-launch stderr output should move to `launch.log`/`boot.log`?**

   Healthy launches currently print many informational lines (fork/patch statuses, staging details,
   boot steps), burying warnings and trust disclosures while [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) forbids a quiet flag.

   - **A — Strict stderr budget:** Keep only the launch header, required trust disclosures, warnings,
     and stops on stderr; demote routine status chatter to `launch.log`/`boot.log` (`e.note`).
   - **B — Keep current stderr lines:** Improve wording and grouping (`cli-visual-polish`), moving
     nothing to log-only.

   <!-- vantage: question id=OQ-AS1 leaning="A — respects OQ-RO3 (zero quiet flags, zero hidden trust disclosures) while making healthy startup scannable." -->

   _Leaning:_ A — respects [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) (zero quiet flags, zero hidden trust disclosures) while making
   healthy startup scannable.

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 <a id="OQ-AS2"></a>**OQ-AS2: How should Layer 2 (`v0.25`) govern deleting unit tests in `internal/cli` and `internal/cli/run`?**

   Those two packages contain ~3,800 unit tests; many pin exact wording or uncalled helpers, slowing
   every change and breaking whenever messages improve.

   - **A — Delete with replacement proof:** Remove redundant or prose-pinning tests only after
     confirming a behavioral/boundary test covers the underlying invariant and call site.
   - **B — Speed-only:** Keep all unit assertions and speed up fixtures/parallelism only.

   <!-- vantage: question id=OQ-AS2 leaning="A — avoids silent blind spots while clearing the brittle tests that fight v0.23 and v0.26 edits." -->

   _Leaning:_ A — avoids silent blind spots while clearing the brittle tests that fight `v0.23` and
   `v0.26` edits.

   **Answer:**
   > _(empty — fill in when decided)_

3. 💬 <a id="OQ-AS3"></a>**OQ-AS3: Should `v0.23` build `startup-message-gallery` in full or take a minimal capture diff?**

   [`startup-message-gallery.md`](startup-message-gallery.md) (`stage: DESIGN`) specifies an AST
   emit-site census, JSON captures, and a static HTML viewer. Building all of it adds new dev code
   right before `v0.25` prunes code.

   - **A — Narrative-only capture slice:** Capture full `Run` and `yolo check` stderr/log streams
     in Go tests for clean before/after diffs, deferring the HTML viewer and AST census.
   - **B — Build Stages 1–3 of `startup-message-gallery` first** (excluding [`OQ-SMG1`](startup-message-gallery.md#OQ-SMG1) CI gating) as
     the review tool for the `v0.23` sweep.

   <!-- vantage: question id=OQ-AS3 leaning="A — captures real caller streams for v0.23 diffs without adding gallery infrastructure right before v0.25 pruning." -->

   _Leaning:_ A — captures real caller streams for `v0.23` diffs without adding gallery infrastructure
   right before `v0.25` pruning.

   **Answer:**
   > _(empty — fill in when decided)_

4. 💬 <a id="OQ-AS4"></a>**OQ-AS4: Should `v0.25` TCB pruning touch pre-1.0 user compatibility shims (legacy JSONC, `internal/hostmigrate`)?**

   Removing dual TOML/JSONC config and `pack.json` paths simplifies `internal/config` and
   `internal/packload`, but `OS-D4` kept `internal/hostmigrate` until `v1.0.0` and `RC-D19` keeps JSONC
   for a few releases.

   - **A — Internal pruning only:** Delete dead/over-abstracted internal code; keep legacy JSONC
     readers and `internal/hostmigrate` until `v1.0.0`.
   - **B — Drop legacy JSONC in `v0.25`:** Remove `.jsonc` / `pack.json` support in `v0.25` after
     `v0.23` migration nudges.

   <!-- vantage: question id=OQ-AS4 leaning="A — simplifies hot paths safely before HN without breaking early adopters' configs before v1.0.0." -->

   _Leaning:_ A — simplifies hot paths safely before HN without breaking early adopters' configs
   before `v1.0.0`.

   **Answer:**
   > _(empty — fill in when decided)_