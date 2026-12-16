---
title: "Anti-slop and test overhaul: v0.23, v0.25, and v0.26"
date: 2026-12-03
status: accepted
stage: DECIDED
next: "Execute the two remaining tasks in docs/design/anti-slop-and-test-overhaul-plan.md: Task t11 (v0.23 onboarding audit under AS-D6) and Task t20 (cold-reader pass and graduation)"
tags: [design, ux, testing, quality, docs, roadmap]
summary: "Three planned releases to remove vibe-coded prose, noisy startup logs, dead code, and slow/brittle tests before broader coworker and HN sharing: surface UX and onboarding (v0.23), critical-layer pruning and test overhaul (v0.25), and public docs/CLI editorial review (v0.26). Designer decisions AS-D1–AS-D6 (reversible by the owner) settle OQ-AS1–OQ-AS4, the v0.25 speedup recording scope, and the v0.23 onboarding audit split."
vantage:
  status-chip: true
---

# Anti-slop and test overhaul: v0.23, v0.25, and v0.26

**Status:** DECIDED, 2026-12-04 (originally audited against `bdf365a3c`; amended 2026-12-05 for [AS-D5](#AS-D5) and 2026-12-16 for [AS-D6](#AS-D6); refreshed against `e4ed7645f` on 2026-12-16). **18 of 20 plan tasks built** (`t1`–`t10` and `t12`–`t19`; [AS-D1](#AS-D1)–[AS-D5](#AS-D5) landed on trunk). **Remaining:** Task `t11` (`v0.23` onboarding audit under [AS-D6](#AS-D6)) and Task `t20` (cold-reader pass and graduation). Baseline: `v0.22.0` in [`CHANGELOG.md`](../../CHANGELOG.md). [OQ-AS1](#OQ-AS1)–[OQ-AS4](#OQ-AS4) are settled 2026-12-04 as designer decisions [AS-D1](#AS-D1)–[AS-D4](#AS-D4), the `v0.25` speedup recording scope is settled 2026-12-05 as designer decision [AS-D5](#AS-D5), and the `v0.23` onboarding audit split is settled 2026-12-16 as designer decision [AS-D6](#AS-D6) (all reversible by the owner).

> **In short.** Three sequential passes clean up what rapid AI-assisted iteration left behind:
> **v0.23** fixes user-facing wording, launch noise, and first-run onboarding; **v0.25** prunes
> dead/over-abstracted TCB code and replaces redundant, slow, prose-pinning tests with faster
> behavioral and boundary coverage; **v0.26** finishes with a cold-reader editorial pass over
> `README.md`, `userguide/`, `--help`, and first-run output.

**Build hand-off:** [`anti-slop-and-test-overhaul-plan.md`](anti-slop-and-test-overhaul-plan.md) (Tasks `t1`–`t20`; `t1`–`t10` and `t12`–`t19` built, `t11` and `t20` remaining).

**Needs your ruling:** None for this document. [AS-D1](#AS-D1)–[AS-D6](#AS-D6) are designer
decisions (reversible by the owner) settling [OQ-AS1](#OQ-AS1)–[OQ-AS4](#OQ-AS4), the `v0.25`
speedup recording scope, and the `v0.23` onboarding audit split.
([`OQ-VP1`](../reference/cli-color.md#OQ-VP1) was ruled Option A and built in `669630fb3`, and
`cli-visual-polish.md` graduated into [`cli-color.md`](../reference/cli-color.md);
[`OQ-DW3`](../reference/docs-website.md#OQ-DW3) settled as [`DW-D3`](../reference/docs-website.md#DW-D3),
built in `4e4f1564e` and `7d099f859`, and graduated into
[`docs-website.md`](../reference/docs-website.md).)

**Reads with:** [`plain-language-principle.md`](../reference/plain-language-principle.md),
[`happy-path-principle.md`](../reference/happy-path-principle.md),
[`report-tiers.md`](../reference/report-tiers.md),
[`plain-language-principle.md`](../reference/plain-language-principle.md#message-shape),
[`startup-message-gallery.md`](startup-message-gallery.md),
[`cli-color.md`](../reference/cli-color.md),
[`test-suite-speed.md`](../reference/test-suite-speed.md), and
[`open-source-hygiene.md`](../reference/open-source-hygiene.md).

---

## 1. Existing work and why another pass is needed

Several cleanup efforts already existed at baseline (`bdf365a3c`), so these milestones built on
them rather than adding new style docs or lint frameworks. By `e4ed7645f`, 18 of 20 plan tasks
(`t1`–`t10` and `t12`–`t19`) have landed on trunk; only `t11` and `t20` remain.

| Area | What exists now (`e4ed7645f`) | Baseline gap (`bdf365a3c`) and current status |
| :--- | :--- | :--- |
| **CLI messages & style** | [the message-shape rules](../reference/plain-language-principle.md#message-shape) (`S1`–`S13`, `MSG-D1`–`MSG-D5`, moved in `7356f0e4a`), [`message-rewrites/`](../research/message-rewrites/README.md) (applied across `t3`–`t8`, graduated in `77ef378db`), [`cli-color.md`](../reference/cli-color.md) ([`OQ-VP1`](../reference/cli-color.md#OQ-VP1) built in `669630fb3`) | At baseline, the ~1,100 style rewrites had not landed and `--help`, usage text, briefings, and `README.md` were out of scope. All six sweep parts (`t3`–`t8`) and the AST jargon guard (`t10`, `310a716c8`) are built; only the `v0.23` onboarding audit (`t11`) remains. |
| **Startup output** | [`report-tiers.md`](../reference/report-tiers.md) ([`OQ-RO3`](../reference/report-tiers.md#why-its-this-way): no quiet mode), [`diagnostics-past-the-boundary.md`](../reference/diagnostics-past-the-boundary.md) (`e.note`, `boot.log`), [`startup-message-gallery.md`](startup-message-gallery.md) (`stage: DECIDED`; `internal/messagegallery/` landed across `66fc8ce7c`, `effd13510`, `94ee1b80d`, `9f890a142`), [AS-D1](#AS-D1) stderr budget (`5cad65aea`), [AS-D3](#AS-D3) narrative captures (`3023a34dc`) | At baseline, `startup-message-gallery` was unbuilt and nothing set a stderr budget separating terminal output from `launch.log`/`boot.log`. Both [AS-D1](#AS-D1) (`5cad65aea`) and [AS-D3](#AS-D3) (`3023a34dc`) are built; `t11` audits those narratives alongside the live clean-state CLI onboarding flow. |
| **Tests & speed** | [`test-suite-speed.md`](../reference/test-suite-speed.md) (graduated in `2f10e7111`), [`scripts/go_packages.py`](../../scripts/go_packages.py) (`SHORT_TEST_TIMEOUT = "3h"`), [`scripts/nightly-shard.py`](../../scripts/nightly-shard.py) (driving `.github/workflows/ci.yml` with `.github/linux-integration-durations.txt` since `fc1491bdc`), [`AGENTS.md`](../../AGENTS.md#testing) | At baseline, `internal/cli` (3,422 top-level `func Test` functions, >20k `git` spawns; 1,127–1,574 s on Mac) and `internal/cli/run` (3,206) dominated, `ci.yml` sharded round-robin, and many tests pinned prose or callees. Tasks `t12`–`t16` (`0fe98bb44`, `b95317dba`, `a940d7a49`, `fc1491bdc`, `9f9c9f1ea`) are built; idle-host whole-suite wall-time retakes and live CI shard spread remain operator-run checks per [AS-D5](#AS-D5). |
| **Public docs & hygiene** | [`open-source-hygiene.md`](../reference/open-source-hygiene.md) (`OS-D1`–`OS-D4` built), [`vantage-check.sh`](../../scripts/vantage-check.sh), [`check-userguide-closed-tree.py`](../../scripts/check-userguide-closed-tree.py), updated [`README.md`](../../README.md) (`b7bf65682`), [`userguide/`](../../userguide/README.md) (`beb4b14af`), and grouped [`help.go`](../../internal/cli/help.go) (`47276960d`, `fbeb465d0`) | At baseline, `README.md` still showed `config.jsonc`, JSON `packs`, and stale changelog rules, and `help.go` printed `"HOST notch"` and stale `pack` blurbs. Tasks `t17`–`t19` are built; only the final cold-reader pass and graduation (`t20`) remain. |

---

## 2. Layer 1 (`v0.23`): Surface UX, prose, and logging

**Goal.** Make every interactive command, refusal, and healthy jail launch read clearly in plain
English, with no internal project jargon and no wall of startup chatter.

### Scope

1. **Finish the message sweep (built in `t3`–`t8`; graduated in `77ef378db`).** Apply
   [`message-rewrites/`](../research/message-rewrites/README.md) across `internal/cli`, `run`,
   `check`, `entrypoint`, `config`, `packload`, and brokers, following the rules `S1`–`S13` now in
   [`plain-language-principle.md`](../reference/plain-language-principle.md#message-shape).
2. **Handle sibling polish calls without blocking Layer 1 (built).** Fix
   [`help.go`](../../internal/cli/help.go) jargon (`"HOST notch"`, fixed in `47276960d`).
   ([`OQ-VP1`](../reference/cli-color.md#OQ-VP1) for coloring `↳ mise install` / `↳ bootstrap` is
   ruled and built in `669630fb3`, and [`OQ-DW3`](../reference/docs-website.md#OQ-DW3) /
   [`DW-D3`](../reference/docs-website.md#DW-D3) for published hash-route guide URLs in runtime
   messages is built in `4e4f1564e` and `7d099f859`.)
3. **Prune launch and boot stderr noise (built in `3023a34dc` and `5cad65aea`).** Audit every
   emitter on a cold and warm `yolo -- <agent>` launch (including fork/patch lines, pack staging,
   and entrypoint boot steps) under [AS-D1](#AS-D1) (strict stderr budget) and [AS-D3](#AS-D3)
   (narrative-only Go capture tests for before/after diffs), moving routine diagnostics to
   `launch.log`/`boot.log` (`e.note`) while keeping required trust disclosures and stops intact.
4. **2-minute Mac + Linux onboarding audit ([AS-D6](#AS-D6)).** Split the audit between what an
   unattended Linux lane can verify honestly and what requires real operator hosts:
   - *Unattended lane (Task `t11`):* Run the clean-state CLI onboarding sequence
     (`yolo init-user-config` -> `yolo pack add claude` -> `yolo check`) from a fresh throwaway
     `HOME` and throwaway workspace via the checkout's matched launcher (`just build-dev-bundle`),
     record exact transcripts and per-step wall-clock timings, audit them alongside the checked-in
     [AS-D3](#AS-D3) cold/warm launch and check narrative captures
     (`internal/cli/run/testdata/launch_cold.stderr.txt`, `launch_cold.launch.log.txt`,
     `launch_warm.stderr.txt`, `launch_warm.launch.log.txt`,
     `internal/cli/check/testdata/check_one_pack.stdout.txt`, `check_one_pack.stderr.txt`), and
     list every confusing prompt, false or developer-only advice, jargon leak, or unexplained
     warning/wait with its concrete follow-up fix. Never start `claude` interactively in automation
     ([`AGENTS.md#testing`](../../AGENTS.md#testing)) and never present a nested-jail
     (`Rootless: false`) run as proof of rootless Linux or macOS behavior.
   - *Owed real-host operator witnesses (deferred from unattended lanes):* Record in the same lab
     report the copy-paste operator checklist for `brew install` -> `yolo init-user-config` ->
     `yolo pack add claude` -> `yolo check` -> `yolo -- claude` on real macOS hosts
     (`apple-container-self` and `seatbelt-self`) and a real rootless Linux host (`podman-self`),
     recording timings and `podman info --format '{{.Host.Security.Rootless}}'` /
     `'{{.Host.RootlessNetworkCmd}}'` on Linux.

### Acceptance rubric (`v0.23`)

- **Zero jargon or IDs in user output:** `rg` across non-test user messages finds no `OQ-*`, `*-D*`,
  `docs/design/`, or undefined internal nouns (`notch`, `keeper`, `doorway`, `floor`, `surface`,
  `contribution`, `working set`).
- **One refusal shape:** Every error/refusal states what `yolo` did not do, why, and one copy-paste
  command or concrete actor (`S1`–`S13`, [`happy-path-principle.md`](../reference/happy-path-principle.md)).
- **Readable healthy launch:** On a warm launch with one agent pack, stderr carries only the launch
  header, required trust disclosures, and any warning/actionable stop; routine per-step chatter sits
  in `launch.log`/`boot.log`.
- **Recorded onboarding audit ([AS-D6](#AS-D6)):** A dated lab report in `docs/lab-reports/`
  records live clean-state CLI transcripts and timings (`yolo init-user-config`,
  `yolo pack add claude`, `yolo check`) from a fresh throwaway `HOME` and workspace via the
  checkout's matched launcher (`just build-dev-bundle`), audits them alongside the checked-in
  [AS-D3](#AS-D3) cold/warm launch and check narrative captures, lists every confusing prompt,
  false advice, or unexplained warning/wait with its concrete follow-up fix, and records the
  deferred real-host operator witness checklist for macOS (`apple-container-self`, `seatbelt-self`,
  including `brew install` and interactive `yolo -- claude`) and rootless Linux (`podman-self`).

---

## 3. Layer 2 (`v0.25`): Critical-layer code and test suite overhaul

**Goal.** Shrink the trusted computing base (TCB) and launch hot paths so every line is reviewable,
and cut test drag while raising confidence in real boundaries.

### Scope

1. **Prune the TCB and hot paths (built in `0fe98bb44`).** Audit `cmd/*`, `internal/cli/run`,
   `internal/entrypoint`, `internal/config`, `internal/packload`, `internal/macosuser`, and the
   brokers (`gitbroker`, `ghbroker`, `brokerhook`, `svcendpoint`). Delete dead exports,
   single-caller pass-throughs, and over-abstracted option structs that obscure security boundaries,
   while keeping legacy JSONC readers and `internal/hostmigrate` until `v1.0.0` ([AS-D4](#AS-D4)).
2. **Overhaul unit tests (`internal/cli`, `internal/cli/run`, `internal/entrypoint`; built in `b95317dba` and `a940d7a49`).**
   - Delete or merge tests that pin exact message phrasing, test uncalled helpers, or repeat trivial
     config permutations already proven once, always citing the deleted production code or the
     surviving caller/boundary test ([AS-D2](#AS-D2)).
   - Replace literal prose goldens with behavioral assertions (exit status, security refusal, state
     preservation, required disclosure facts) and call-site reachability proofs.
   - Decouple shared `t.Setenv` / package-global hooks in the heaviest `internal/cli` patched-fork
     fixtures (`newPatchedFixture`) so expensive unit tests do not serialize behind one global lock.
3. **Speed up and rebalance integration tests (`./integration`; built in `fc1491bdc`).**
   - Keep serial package rules (`AGENTS.md`), and merge redundant container-boot tests that test
     independent read-only assertions (continuing commit `b477183cf`'s pattern).
   - Port [`nightly-shard.py`](../../scripts/nightly-shard.py)'s duration-balanced partitioning to
     [`.github/workflows/ci.yml`](../../.github/workflows/ci.yml)'s Linux integration shards
     (replacing the prior 2-runner round-robin split), keeping `integration-complete` exhaustive.
   - Add boundary tests where gaps exist: symlink/path containment, fail-closed broker scopes, attach
     skew, and container-to-host isolation.

### Acceptance rubric (`v0.25`)

- **No silent coverage drops:** Every deleted unit test cites either (a) the deleted production code,
  or (b) the surviving caller/boundary test that fails if the production behavior breaks.
- **Zero callee-only or timed tests added:** Every new/rewritten test fails when its production call
  site is removed and waits on events/deadlines rather than wall-clock sleeps.
- **Recorded speedup ([AS-D5](#AS-D5)):** Record in [`test-suite-speed.md`](../reference/test-suite-speed.md)
  the verifiable `v0.25` deltas without running whole-suite `go test` on a loaded shared lane host:
  updated `func Test` counts across `internal/cli`, `internal/cli/run`, `internal/entrypoint`, and
  `integration`; `t13`'s recorded `internal/cli` `git`-start and 570-fixture wall-time deltas (with
  their shared-host load caveat); and the offline predicted 2-shard Linux integration balance from
  `scripts/nightly-shard.py select` over `.github/linux-integration-durations.txt` versus
  round-robin. Defer idle-host whole-suite wall-time retakes (recipes 1 and 3) and post-push CI
  shard spread (recipe 4) to [`test-suite-speed.md`](../reference/test-suite-speed.md)'s standing
  idle-host retake workflow.
- **Gate green:** `just check-ci` (Linux + Darwin `vet`/`staticcheck`, `gofmt`, `tmp-leak-gate.py`,
  `vantage-check`) and full `./integration` pass on the combined tree.

---

## 4. Layer 3 (`v0.26`): Public face and HN readiness

**Goal.** Make the public entry points read like careful human technical writing for skeptical first-time
readers on Hacker News and coworkers.

### Scope

1. **[`README.md`](../../README.md) (built in `b7bf65682`):** Fix stale facts (`config.jsonc` ->
   `config.toml`, `"packs": ["claude"]` -> `yolo pack add claude`, `CHANGELOG.md` `[Unreleased]`
   note -> [`AGENTS.md`](../../AGENTS.md)'s release-time rule), cut architecture throat-clearing
   above the fold, and lead with a clear mental model, prerequisites, and copy-paste quick start.
2. **`userguide/` (built in `beb4b14af`):** Edit [`userguide/README.md`](../../userguide/README.md),
   [`getting-started.md`](../../userguide/getting-started.md), `guides/macos.md`, `guides/loopholes.md`,
   and `reference/cli-reference.md` for crisp openings, no duplicated prose across sibling pages, and
   exact parity with `v0.23` CLI output.
3. **CLI `--help` and first-run flow (built in `fbeb465d0`):** Group the flat command list in
   [`help.go`](../../internal/cli/help.go) into clear sections (Launch, Setup & Check, Config &
   Packs, Approvals & Brokers), fix the stale `pack` blurb/comment, tighten verbose subcommand usage
   blocks, and verify `yolo init-user-config`, `yolo init`, and `yolo check` read cleanly together.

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

None. Every question filed in this document is settled in the [Decision Ledger](#7-decision-ledger)
([OQ-AS1](#OQ-AS1) / [AS-D1](#AS-D1), [OQ-AS2](#OQ-AS2) / [AS-D2](#AS-D2),
[OQ-AS3](#OQ-AS3) / [AS-D3](#AS-D3), [OQ-AS4](#OQ-AS4) / [AS-D4](#AS-D4),
[AS-D5](#AS-D5), and [AS-D6](#AS-D6) are designer decisions that the owner may overturn). Both former external sibling
questions are now settled and built ([`OQ-VP1`](../reference/cli-color.md#OQ-VP1) in `669630fb3`;
[`OQ-DW3`](../reference/docs-website.md#OQ-DW3) in `4e4f1564e` and `7d099f859`).

---

## 7. Decision Ledger

*All `AS-D*` entries below are designer decisions (reversible by the owner); none is
an owner ruling.*

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="AS-D1"></a><a id="OQ-AS1"></a>**AS-D1 ([OQ-AS1](#OQ-AS1))** | *Designer decision (2026-12-04, reversible by the owner).* **Option A: Strict stderr budget for healthy launches.** Keep only the launch header, required trust disclosures (pack read/exec banners, host-cache aliases, broker/loophole access, attach skew), warnings, and actionable stops on stderr; demote routine per-step chatter (fork/patch statuses, staging details, routine boot steps) to `launch.log`/`boot.log` (`e.note`). Respects [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) (no quiet flag, no hidden trust disclosure) while making healthy startup scannable. Rejected alternative: **B** (keep all current stderr lines and only reword them; leaves warnings and trust disclosures buried in startup noise). | 2026-12-04 | [Layer 1 (`v0.23`)](#2-layer-1-v023-surface-ux-prose-and-logging) | yes (`5cad65aea`) |
| <a id="AS-D2"></a><a id="OQ-AS2"></a>**AS-D2 ([OQ-AS2](#OQ-AS2))** | *Designer decision (2026-12-04, reversible by the owner).* **Option A: Delete unit tests only with replacement proof.** Across `internal/cli` (3,422 top-level `func Test` functions at `bdf365a3c`) and `internal/cli/run` (3,206), remove redundant, callee-only, or prose-pinning unit tests only after citing either the deleted production code or the surviving behavioral/boundary caller test that fails when the call site breaks (matching [`AGENTS.md#testing`](../../AGENTS.md#testing)). Rejected alternative: **B** (speed-only, keeping all prose-pinning and callee-only tests; leaves brittle tests fighting `v0.23` and `v0.26` prose improvements without proving call-site behavior). | 2026-12-04 | [Layer 2 (`v0.25`)](#3-layer-2-v025-critical-layer-code-and-test-suite-overhaul) | yes (`b95317dba`, `a940d7a49`) |
| <a id="AS-D3"></a><a id="OQ-AS3"></a>**AS-D3 ([OQ-AS3](#OQ-AS3))** | *Designer decision (2026-12-04, reversible by the owner).* **Option A: Narrative-only capture slice for `v0.23`.** Capture full `Run` and `yolo check` stderr/`launch.log`/`boot.log` streams in focused Go tests for clean before/after review diffs, deferring the AST emit-site census and static HTML viewer in [`startup-message-gallery.md`](startup-message-gallery.md) (then `stage: DESIGN`, later advanced separately to `stage: DECIDED`). Avoids building new dev-tooling infrastructure right before `v0.25` code pruning. Rejected alternative: **B** (build Stages 1–3 of `startup-message-gallery` first; couples `v0.23` message cleanup to an unbuilt tooling design right before pruning). | 2026-12-04 | [Layer 1 (`v0.23`)](#2-layer-1-v023-surface-ux-prose-and-logging) | yes (`3023a34dc`) |
| <a id="AS-D4"></a><a id="OQ-AS4"></a>**AS-D4 ([OQ-AS4](#OQ-AS4))** | *Designer decision (2026-12-04, reversible by the owner).* **Option A: Internal pruning only in `v0.25`.** Delete dead exports, single-caller pass-throughs, and over-abstracted internal structs in the TCB and hot paths; keep legacy JSONC (`config.jsonc`/`pack.json`) readers and `internal/hostmigrate` until `v1.0.0`, consistent with [`OS-D4`](../reference/open-source-hygiene.md#OS-D4) and [`RC-D19`](../reference/config/rulings.md#RC-D19). Rejected alternative: **B** (drop legacy JSONC in `v0.25`; breaks early adopters' configs before `v1.0.0` and contradicts `RC-D19` and `OS-D4`). | 2026-12-04 | [Layer 2 (`v0.25`)](#3-layer-2-v025-critical-layer-code-and-test-suite-overhaul) | yes (`0fe98bb44`) |
| <a id="AS-D5"></a>**AS-D5** | *Designer decision (2026-12-05, reversible by the owner).* **Record non-whole-suite `v0.25` deltas in Task `t16` and defer idle-host whole-suite retakes and live CI spread.** Unattended lane workers are refused whole-suite `go test` runs (matching [`AGENTS.md#testing`](../../AGENTS.md#testing)'s once-per-landing rule), run on heavily loaded shared hosts where [`test-suite-speed.md`](../reference/test-suite-speed.md) explicitly rejects wall-time measurements as target-acceptance checks, and lack post-push GitHub Actions runs for recipe 4. Task `t16` therefore records the deterministically verifiable `v0.25` facts (`func Test` counts, `t13`'s recorded `internal/cli` `git`-start and 570-fixture deltas with their load caveat, and offline predicted 2-shard Linux integration balance from `scripts/nightly-shard.py select` over `.github/linux-integration-durations.txt` versus round-robin) and explicitly notes that recipes 1, 3, and 4 remain pending an idle host and post-push CI run. Rejected alternatives: (1) holding `t16` indefinitely for a manual idle-host operator run (blocks `t16` and `t20` even though `t13`–`t15` already landed); (2) granting whole-suite `go test` on a loaded shared lane host (adds host load and produces noisy upper bounds that cannot verify idle-host targets). | 2026-12-05 | [Layer 2 (`v0.25`)](#3-layer-2-v025-critical-layer-code-and-test-suite-overhaul) | yes (`9f9c9f1ea`, graduated in `2f10e7111`) |
| <a id="AS-D6"></a>**AS-D6** | *Designer decision (2026-12-16, reversible by the owner).* **Split the `v0.23` onboarding audit into an unattended-lane audit in Task `t11` plus an owed real-host operator witness checklist.** Unattended lane workers run inside a Linux nested jail (`podman info --format '{{.Host.Security.Rootless}}'` reports `false`, with no macOS, no Homebrew, no `apple-container-self` or `seatbelt-self`, and forced `--net=host`/`--userns=host` that cannot witness rootless Linux or reachability paths per [`AGENTS.md#testing`](../../AGENTS.md#testing)), and [`AGENTS.md#testing`](../../AGENTS.md#testing)'s "No agent tests" rule prohibits automated runs from starting `claude` interactively or making API calls. Task `t11` therefore runs the clean-state CLI onboarding flow (`yolo init-user-config` → `yolo pack add claude` → `yolo check`) from a fresh throwaway `HOME` and workspace via the checkout's matched launcher (`just build-dev-bundle`), records exact transcripts and per-step wall-clock timings, audits them together with the checked-in [AS-D3](#AS-D3) cold/warm launch and check narrative captures (`internal/cli/run/testdata/launch_cold.*`, `launch_warm.*`, `internal/cli/check/testdata/check_one_pack.*`), lists every confusing prompt, false or developer-only advice, jargon leak, or unexplained warning/wait with its concrete follow-up fix, and files the exact owed real-host operator checklist (`brew install` → `yolo init-user-config` → `yolo pack add claude` → `yolo check` → `yolo -- claude` on macOS `apple-container-self`/`seatbelt-self` and rootless Linux `podman-self`) in the lab report (matching [`docs/lab-reports/README.md`](../lab-reports/README.md) and [`2026-12-11-mac-witnesses.md`](../lab-reports/2026-12-11-mac-witnesses.md)). Rejected alternatives: (1) holding `t11` indefinitely for manual real-Mac and rootless-Linux operator runs (blocks `t11` and `t20` indefinitely even though in-lane clean-state CLI and narrative inspection already surfaces real onboarding defects); (2) presenting a nested-jail (`Rootless: false`) run as proof of rootless Linux or macOS onboarding (violates [`AGENTS.md#testing`](../../AGENTS.md#testing)'s nested-jail blindness and honest non-claims rules). | 2026-12-16 | [Layer 1 (`v0.23`)](#2-layer-1-v023-surface-ux-prose-and-logging) | no (Task `t11`) |