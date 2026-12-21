---
title: "Anti-slop and test overhaul: build hand-off"
date: 2026-12-04
tags: [plan, ux, testing, quality, docs]
summary: "Tree-grounded hand-off for the three anti-slop releases: move the message style rules and sweep every message (v0.23), prune launch stderr under a strict budget with narrative capture tests, then prune TCB code and overhaul unit and integration tests (v0.25), and finish with the README, user guide and --help editorial pass (v0.26)."
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute the one remaining task: Task t20 (cold-reader pass and graduation under AS-D7)"
depends-on:
  - anti-slop-and-test-overhaul.md
---

# Anti-slop and test overhaul: build hand-off

**Design stamped at:** `0f838ce5f` (2026-12-16; originally `89231c0f24c664b7d8361cec39b65a1ce08469a5`, 2026-12-04)

**Status:** DECIDED, 2026-12-04 (refreshed 2026-12-21 against `86b4c5f65`): 19 of 20 tasks (`t1`–`t19`) are built on trunk (`AS-D1`–`AS-D6` landed; `AS-D7` settled 2026-12-21).
**Remaining:** Task `t20` (`verify`, cold-reader pass and graduation under `AS-D7`). Originally written against `89231c0f24c664b7d8361cec39b65a1ce08469a5`
(2026-12-04). Planning only; no runtime changed by this document. **Design:**
[anti-slop-and-test-overhaul.md](anti-slop-and-test-overhaul.md) (`AS-D1`–`AS-D7` settled; all seven
are designer decisions, reversible by the owner).
Precedence: the design wins on behavior; the tree wins on cosmetic facts; this plan is advice and is
first to be wrong. Never twist code to match an overtaken plan. Stop and report without committing if a
named seam disappears, a proposed red test is not red for the stated reason, someone else's file is
dirty, a fix crosses a task's fence, or an out-of-scope gate fails.

## Map

| Path | Change |
| :--- | :--- |
| `docs/reference/plain-language-principle.md` | Gains a message-shape section holding `S1`–`S13` (renumbered there, as `message-style.md` specified before t1 removed it). |
| `docs/design/message-style.md` | Deleted after its rules move; inbound links repointed. |
| `docs/research/message-rewrites/*.md` | The six parts' Afters are reworded to the moved rules as each part is applied, then the audit is marked applied. |
| `internal/cli`, `internal/cli/run`, `internal/cli/check`, `internal/entrypoint`, `internal/jailcontent`, `cmd/*`, `internal/config*`, `internal/pack*`, brokers and the remaining `internal/` packages | Message text rewritten per part ([Layer 1 scope 1](anti-slop-and-test-overhaul.md#2-layer-1-v023-surface-ux-prose-and-logging)). |
| `internal/cli/run`, `internal/entrypoint` emitters | Routine per-step chatter demoted from stderr to `launch.log` / `boot.log` (`e.note`) under `AS-D1`. |
| `internal/cli/run/*_test.go`, `internal/cli/check/*_test.go` (new narrative tests) | Whole-stream capture of `Run` and `yolo check` output for before/after review (`AS-D3`). |
| `internal/cli/help.go` | `"HOST notch"` blurb fixed in v0.23; commands grouped into sections and the `pack` blurb fixed in v0.26. |
| `internal/cli/patchedfork_test.go` (`newPatchedFixture`) | Shared `t.Setenv` / package-global hooks decoupled. |
| `.github/workflows/ci.yml`, `scripts/nightly-shard.py`, a Linux durations table | Linux integration shards balanced by measured duration instead of round-robin. |
| `README.md`, `userguide/` | Stale facts fixed and an editorial pass (v0.26; built in `t17`, `t18`). |
| `docs/lab-reports/2026-12-21-v023-onboarding-audit.md` | **Built (`t11`, `86b4c5f65`):** dated lab report recording clean-state CLI onboarding transcripts/timings, audit of the `AS-D3` narrative captures (`L1`–`L9`, `C1`–`C13`), concrete follow-up fixes, and the owed real-host operator witness checklist (`AS-D6`). |
| `docs/design/anti-slop-and-test-overhaul.md`, `docs/design/anti-slop-and-test-overhaul-plan.md`, `docs/plans/README.md`, `docs/plans/roadmap.md`, `docs/plans/milestone-reset-audit-2026-12-19.md`, `docs/reference/test-suite-speed.md`, `docs/research/message-rewrites/README.md` | **Remaining (`t20`):** check all three layer rubrics under `AS-D7`, record durable retirement row (including built status and explicit residual jargon/follow-up findings/deferred checks), preserve `#AS-D5` in `test-suite-speed.md`, `git rm` the design and plan, and repoint or delink every inbound link. |

## Reuse and engineering choices

- **Constraint (rules have one home):** After t1 the style rules live only in
  [`plain-language-principle.md`](../reference/plain-language-principle.md). Do not copy them into a
  part, a test, or a new doc ([design §5 rule 2](anti-slop-and-test-overhaul.md#5-anti-slop-guardrails-for-agents)).
- **Constraint (no new lint framework):** A permanent jargon guard reuses the Go AST pattern of
  [`internal/tty/inventory_test.go`](../../internal/tty/inventory_test.go); no new DSL, no new script
  family.
- **Constraint (disclosures stay loud):** [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) holds: no quiet flag (`TestTheLaunchHasNoQuietFlag`),
  and the pack read/exec banners, host-cache alias lines, broker and loophole access lines and attach
  skew stay on stderr. `AS-D1` moves only routine progress.
- **Constraint (legacy readers stay):** `AS-D4` keeps the JSONC readers and `internal/hostmigrate`
  until `v1.0.0`; Layer 2 pruning never deletes them.
- **Constraint (deleted tests cite their replacement):** `AS-D2`. Each test deletion names, in the
  commit body, either the deleted production code or the surviving test that fails when the call site
  goes.
- **Advice (sibling questions):** Both former sibling questions are settled and built:
  [`OQ-VP1`](../reference/cli-color.md#OQ-VP1) (`669630fb3`) and
  [`OQ-DW3`](../reference/docs-website.md#OQ-DW3) / [`DW-D3`](../reference/docs-website.md#DW-D3)
  (`4e4f1564e`, `7d099f859`; use `paths.DocsPageURL` / `paths.DocsBaseURL`, never bare `userguide/`
  paths in runtime strings).
- **Advice (durations source):** The macOS nightly already reads
  `.github/nightly-macos-durations.txt` through `scripts/nightly-shard.py select`; the Linux table is
  generated the same way (`nightly-shard.py durations`) from downloaded Linux shard logs.

## Traps and gates common to every implementation task

- **Prose-pinning tests:** When a sweep changes a string and a test fails, first ask whether the test
  should assert a required fact (exit status, the command offered, the path named) instead of the
  sentence ([design §5 rule 4](anti-slop-and-test-overhaul.md#5-anti-slop-guardrails-for-agents)).
  Rewrite it that way rather than copying the new sentence in.
- **Call-site rule:** Every new or rewritten test fails when its production call site is deleted, and
  waits on events or injected clocks, never on sleeps (AGENTS.md, Testing).
- **Temp-dir hygiene:** `just test-fast` runs under `scripts/tmp-leak-gate.py`; use `t.TempDir()`,
  `testtmp.ChildEnv` and `testtmp.ShortDir()`.
- **Small slices:** One part, one package group or one doc set per task; read every changed string
  aloud as a first-time user.
- **Gates per task:** targeted `go test -short -timeout 600s <packages>` (or `scripts/vantage-check.sh` for
  docs); `just format`; `just build-dev-bundle` and a nested launch from a throwaway workspace for
  launch-path changes. Full `just check-ci` and the full integration suite run once at landing.
- **Nested-jail blindness:** Rootless-only and reachability lines cannot be verified in a nested jail;
  under `AS-D6`, `t11` audits the clean-state CLI onboarding flow and checked-in `AS-D3` narratives
  in-lane and records the real-host macOS and rootless-Linux transcripts as owed operator witnesses
  rather than claiming nested-jail coverage for them.

## Tasks

### Task t1: Move S1–S13 into the plain-language principle and delete the message-style doc

- **Seat:** docs
- **After:** none
- **Waits on questions:** none
- **Status:** built (`7356f0e4a`)
- **Scope:** `docs/reference/plain-language-principle.md`, `docs/design/message-style.md`, `docs/research/message-rewrites/README.md`, `docs/design/startup-message-gallery.md`, `docs/research/startup-message-gallery-grounding.md`, `docs/plans/roadmap.md`, `docs/design/anti-slop-and-test-overhaul.md`
- **Verify:** `scripts/vantage-check.sh docs/reference/plain-language-principle.md docs/research/message-rewrites/README.md docs/design/anti-slop-and-test-overhaul.md` and `rg -n 'message-style\.md' docs userguide AGENTS.md README.md internal` returns nothing
- **Criteria:**
  - **c1:** `plain-language-principle.md` has a message-shape section stating the thirteen rules with stable anchors, keeping each rule's substance and its `MSG-D1`–`MSG-D5` provenance in one sentence.
  - **c2:** `docs/design/message-style.md` is removed with `git rm`, and every inbound link points at the new anchors.
  - **c3:** `message-rewrites/README.md`'s `next:` and status name the sweep tasks rather than the move.
- **Change:** Move the rules; delete the doc; repoint links.
- **Fence:** No code change.
- **Commit:** `docs: move the message shape rules into the plain-language principle`

### Task t2: Narrative capture tests for launch and yolo check (AS-D3)

- **Seat:** test-write
- **After:** none
- **Waits on questions:** none
- **Status:** built (`3023a34dc`; refreshed in `3f21b417f`, `b99ef119f`)
- **Scope:** `internal/cli/run/`, `internal/cli/check/`
- **Creates:** `internal/cli/run/launchnarrative_test.go`, `internal/cli/check/checknarrative_test.go`, `internal/cli/check/testdata/`
- **Verify:** `go test -short -timeout 600s ./internal/cli/run ./internal/cli/check -run 'Narrative'`
- **Criteria:**
  - **c1:** A focused test drives the production `Run` path through the existing fake-runtime harness (the one `launchlogtransient_test.go` uses) for a cold and a warm launch with one agent pack, and records stderr and `launch.log` as separate captures.
  - **c2:** A focused test drives `yolo check` the same way and records its output.
  - **c3:** Captures are written under `testdata/` and compared with an update flag, so a later message change shows as a reviewable diff; host-specific paths and times are normalized.
  - **c4:** Each test fails if the production emitter call is removed (it reads the real stream, not a helper's return).
- **Change:** Tests and fixtures only.
- **Fence:** Do not build the AST emit-site census or HTML viewer from [`startup-message-gallery.md`](startup-message-gallery.md).
- **Commit:** `test(run): capture the launch and check narratives for review diffs`

### Task t3: Message sweep: CLI commands part

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Status:** built (`47276960d`)
- **Scope:** `internal/cli/`, `internal/cli/help.go`, `internal/cli/config_ref.txt`, `docs/research/message-rewrites/cli.md`
- **Verify:** `go test -short -timeout 600s ./internal/cli`
- **Criteria:**
  - **c1:** Every entry in `cli.md` is applied in the moved style or marked with why it no longer applies.
  - **c2:** `help.go`'s `host` blurb no longer says "notch" and names what the verb does for the reader.
  - **c3:** No user-facing string in the scope prints an `OQ-*` or `*-D<n>` id, a `docs/design/` path, or an undefined internal noun from the design's list.
  - **c4:** Tests that pinned the old sentences assert required facts instead, per the trap above.
- **Change:** Apply the part.
- **Fence:** No help grouping yet (t19); no launch output changes.
- **Commit:** `fix(cli): rewrite command messages in the plain-language style`

### Task t4: Message sweep: launching and yolo check part

- **Seat:** build
- **After:** t1, t2
- **Waits on questions:** none
- **Status:** built (`023708f2d`)
- **Scope:** `internal/cli/run/`, `internal/cli/check/`, `docs/research/message-rewrites/launch-and-check.md`
- **Verify:** `go test -short -timeout 600s ./internal/cli/run ./internal/cli/check`
- **Criteria:**
  - **c1:** Every entry in `launch-and-check.md` is applied or marked inapplicable.
  - **c2:** The t2 capture diff shows only the rewrites; no disclosure fact (pid, address, log path, pack name) is lost (`S12`).
  - **c3:** The jargon check of t3 c3 holds for this scope.
- **Change:** Apply the part.
- **Fence:** Do not move lines between stderr and the logs (t9).
- **Commit:** `fix(run): rewrite launch and check messages in the plain-language style`

### Task t5: Message sweep: inside the jail part

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Status:** built (`4f2f8dd19`)
- **Scope:** `internal/entrypoint/`, `internal/jailcontent/`, `cmd/*`, `docs/research/message-rewrites/jail-boot.md`
- **Verify:** `go test -short -timeout 600s ./internal/entrypoint ./internal/jailcontent ./cmd/...`
- **Criteria:**
  - **c1:** Every entry in `jail-boot.md` is applied or marked inapplicable.
  - **c2:** The jargon check of t3 c3 holds for this scope, including briefing and built-in skill text an agent reads.
- **Change:** Apply the part.
- **Fence:** Do not move lines between stderr and `boot.log` (t9).
- **Commit:** `fix(entrypoint): rewrite jail boot messages in the plain-language style`

### Task t6: Message sweep: config part

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Status:** built (`d833fa4a7`)
- **Scope:** `internal/config/`, `internal/configedit/`, `internal/configmigrate/`, `internal/configdoc/`, `docs/research/message-rewrites/config.md`
- **Verify:** `go test -short -timeout 600s ./internal/config/... ./internal/configedit/... ./internal/configmigrate/... ./internal/configdoc/...`
- **Criteria:**
  - **c1:** Every entry in `config.md` is applied or marked inapplicable; bad values are echoed in TOML syntax (`S9`).
  - **c2:** Every advice string names a verb (AGENTS.md, Config is TOML).
  - **c3:** The jargon check of t3 c3 holds for this scope.
- **Change:** Apply the part.
- **Fence:** No schema or validation behavior change.
- **Commit:** `fix(config): rewrite config messages in the plain-language style`

### Task t7: Message sweep: packs part

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Status:** built (`e2051d557`)
- **Scope:** `internal/packload/`, `internal/packdecl/`, `internal/packsrc/`, `internal/agentcfg/`, `internal/render/`, `internal/hostskills/`, `internal/loopholes/`, `internal/loopholedecl/`, `internal/hostfloor/`, `docs/research/message-rewrites/packs.md`
- **Verify:** `go test -short -timeout 600s ./internal/packload/... ./internal/packdecl/... ./internal/packsrc/... ./internal/agentcfg/... ./internal/render/... ./internal/hostskills/... ./internal/loopholes/... ./internal/loopholedecl/... ./internal/hostfloor/...`
- **Criteria:**
  - **c1:** Every entry in `packs.md` is applied or marked inapplicable.
  - **c2:** The jargon check of t3 c3 holds; "surface" and "contribution" no longer reach a user.
  - **c3:** Pack read/exec banners keep every fact they disclose.
- **Change:** Apply the part.
- **Fence:** No manifest schema change.
- **Commit:** `fix(packs): rewrite pack messages in the plain-language style`

### Task t8: Message sweep: brokers, macOS and the rest

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Status:** built (`9100b43ac`; audit graduated in `77ef378db`)
- **Scope:** `internal/`, `docs/research/message-rewrites/brokers-macos-rest.md`
- **Verify:** `go test -short -timeout 600s ./internal/...` limited to the packages the commit touches
- **Criteria:**
  - **c1:** Every entry in `brokers-macos-rest.md` is applied or marked inapplicable.
  - **c2:** Broker refusals keep their fail-closed behavior; only text changes.
  - **c3:** The jargon check of t3 c3 holds for this scope.
- **Change:** Apply the part.
- **Fence:** No broker scope or approval logic change.
- **Commit:** `fix: rewrite broker and macOS messages in the plain-language style`

### Task t9: Strict stderr budget for a healthy launch (AS-D1)

- **Seat:** build
- **After:** t2, t4, t5
- **Waits on questions:** none
- **Status:** built (`5cad65aea`)
- **Scope:** `internal/cli/run/`, `internal/entrypoint/`
- **Verify:** `go test -short -timeout 600s ./internal/cli/run ./internal/entrypoint`, then `just build-dev-bundle` and a cold and warm nested launch from a throwaway workspace
- **Criteria:**
  - **c1:** On a warm launch with one agent pack, stderr carries only the launch header, the trust disclosures named in `AS-D1`, warnings and actionable stops; the t2 stderr capture shows it.
  - **c2:** Every demoted line still appears in `launch.log` or `boot.log` (`e.note`); the capture shows it there.
  - **c3:** `TestTheLaunchHasNoQuietFlag` stays green and no disclosure moved off stderr.
  - **c4:** A test fails if a demoted routine line returns to stderr.
- **Change:** Re-tier the routine emitters.
- **Fence:** No new flag, env var or config key.
- **Commit:** `feat(run): keep a healthy launch's terminal to its header, disclosures and warnings`

### Task t10: Permanent guard against jargon and decision ids in user output

- **Seat:** build
- **After:** t3, t4, t5, t6, t7, t8
- **Waits on questions:** none
- **Status:** built (`310a716c8`)
- **Scope:** `internal/tty/`, `internal/cli/`
- **Verify:** `go test -short -timeout 600s ./internal/tty ./internal/cli -run 'Jargon'`
- **Criteria:**
  - **c1:** An AST test walks the non-test Go files of the swept packages and fails on a string literal reaching a print or error call that holds an `OQ-` id, a `<PREFIX>-D<n>` id, or `docs/design/`.
  - **c2:** The test is red on a planted fixture and green on the swept tree; any allowed exception is listed by file and literal with a reason.
- **Change:** Add the guard.
- **Fence:** No new lint framework or script.
- **Commit:** `test: refuse decision ids and design paths in user-facing strings`

### Task t11: Two-minute onboarding audit on Mac and Linux

- **Seat:** docs
- **After:** t9, t10
- **Waits on questions:** none
- **Status:** built (`86b4c5f65`, `docs/lab-reports/2026-12-21-v023-onboarding-audit.md`)
- **Scope:** `docs/lab-reports/`
- **Verify:** `scripts/vantage-check.sh docs/lab-reports/<new report>.md`
- **Criteria:**
  - **c1:** A dated lab report (`docs/lab-reports/YYYY-MM-DD-v023-onboarding-audit.md`, following `docs/lab-reports/README.md`) records the measured HEAD SHA, host environment (`uname -a`, `podman info --format '{{.Host.Security.Rootless}}'`, nested-jail status), and live clean-state transcripts with per-step wall-clock timings for `yolo init-user-config`, `yolo pack add claude`, and `yolo check` run from a fresh throwaway `HOME` and throwaway workspace via the checkout's matched launcher (`just build-dev-bundle` using the lane's real `$HOME`, then invoking the emitted launcher by absolute path, never bare `yolo` from `/bin/yolo`, without triggering an image build or starting `claude` interactively, and cleaning up the throwaway dirs afterward).
  - **c2:** The report audits those live clean-state transcripts together with the checked-in `AS-D3` cold/warm launch and check narrative captures (`internal/cli/run/testdata/launch_cold.stderr.txt`, `launch_cold.launch.log.txt`, `launch_warm.stderr.txt`, `launch_warm.launch.log.txt`, `internal/cli/check/testdata/check_one_pack.stdout.txt`, `check_one_pack.stderr.txt`), listing every confusing prompt, false or developer-only advice, jargon leak, or unexplained warning/wait with its command/file evidence and a concrete follow-up fix description.
  - **c3:** The report includes an explicit **Owed real-host witnesses** section (`AS-D6`) giving the copy-paste operator checklist for `brew install` → `yolo init-user-config` → `yolo pack add claude` → `yolo check` → `yolo -- claude` on real macOS hosts (`apple-container-self`, `seatbelt-self`) and a real rootless Linux host (`podman-self`, reporting `podman info --format '{{.Host.Security.Rootless}}'` and `'{{.Host.RootlessNetworkCmd}}'`), stating plainly that a nested Linux jail cannot witness those setups.
- **Change:** Record and file (`AS-D6`).
- **Fence:** Does not itself change code; runs no interactive agent (`claude`) and no nix image build.
- **Commit:** `docs(lab): record the v0.23 onboarding audit`

### Task t12: Prune dead and pass-through code in the TCB and hot paths (AS-D4)

- **Seat:** build
- **After:** t9, t10
- **Waits on questions:** none
- **Status:** built (`0fe98bb44`)
- **Scope:** `cmd/*`, `internal/cli/run/`, `internal/entrypoint/`, `internal/config/`, `internal/packload/`, `internal/macosuser/`, `internal/gitbroker/`, `internal/ghbroker/`, `internal/brokerhook/`, `internal/svcendpoint/`
- **Verify:** `go test -short -timeout 600s ./internal/...` limited to the touched packages, and `just lint-ci`
- **Criteria:**
  - **c1:** Dead exports, single-caller pass-throughs and option structs that hide a security boundary are removed, each listed in the commit body.
  - **c2:** JSONC readers and `internal/hostmigrate` are untouched.
  - **c3:** Commits touching a CODEOWNERS path carry a `TCB-Audit:` trailer.
- **Change:** Delete and inline, one commit per package group.
- **Fence:** No behavior change; no test deletion except tests of deleted code.
- **Commit:** `refactor(<pkg>): remove dead and pass-through code`

### Task t13: Overhaul unit tests in internal/cli (AS-D2)

- **Seat:** tricky
- **After:** t12
- **Waits on questions:** none
- **Status:** built (`b95317dba`)
- **Scope:** `internal/cli/`, `internal/cli/patchedfork_test.go`
- **Verify:** `go test -short -timeout 1800s ./internal/cli`, with wall time and `git` spawn count recorded before and after
- **Criteria:**
  - **c1:** Prose-pinning, callee-only and repeated-permutation tests are deleted or merged, each deletion citing its replacement in the commit body.
  - **c2:** `newPatchedFixture` no longer serializes tests behind shared `t.Setenv` or package-global hooks, and its tests run in parallel where they did not.
  - **c3:** Package wall time and `git` starts drop measurably; the numbers go in the commit body.
- **Change:** Test code only, plus the injection seams `newPatchedFixture` needs.
- **Fence:** No production behavior change.
- **Commit:** `test(cli): replace prose-pinning tests and unshare the patched-fork fixture`

### Task t14: Overhaul unit tests in internal/cli/run and internal/entrypoint (AS-D2)

- **Seat:** build
- **After:** t12
- **Waits on questions:** none
- **Status:** built (`a940d7a49`)
- **Scope:** `internal/cli/run/`, `internal/entrypoint/`
- **Verify:** `go test -short -timeout 1800s ./internal/cli/run ./internal/entrypoint`
- **Criteria:**
  - **c1:** Same as t13 c1 for these packages.
  - **c2:** Literal prose goldens become assertions of exit status, refusal, preserved state or required disclosure facts.
- **Change:** Test code only.
- **Fence:** No production behavior change.
- **Commit:** `test(run): replace prose-pinning tests with behavioral assertions`

### Task t15: Balance Linux integration shards and add boundary tests

- **Seat:** build
- **After:** t12
- **Waits on questions:** none
- **Status:** built (`fc1491bdc`)
- **Scope:** `.github/workflows/ci.yml`, `scripts/nightly-shard.py`, `integration/`
- **Creates:** `.github/linux-integration-durations.txt`
- **Verify:** `python3 scripts/nightly-shard.py select` over a listing for each shard index (union equals the listing, no duplicates), and `go test -count=1 -timeout 0 -run '<changed tests>' ./integration`
- **Criteria:**
  - **c1:** `ci.yml`'s Linux integration step selects its bucket through `nightly-shard.py select` with the Linux table; `integration-complete` stays exhaustive.
  - **c2:** Redundant container-boot tests making independent read-only assertions are merged (the `b477183cf` pattern), each merge citing what it replaced.
  - **c3:** Boundary tests are added where the design names gaps: symlink containment, fail-closed broker scopes, attach skew, container-to-host isolation.
- **Change:** CI partition, merged and new integration tests.
- **Fence:** No `t.Parallel()` in `integration/`.
- **Commit:** `ci: balance Linux integration shards by measured duration`

### Task t16: Record the v0.25 speedup

- **Seat:** verify
- **After:** t13, t14, t15
- **Waits on questions:** none
- **Status:** built (`9f9c9f1ea`; graduated into `docs/reference/test-suite-speed.md` in `2f10e7111`)
- **Scope:** `docs/reference/test-suite-speed.md`
- **Verify:** `scripts/vantage-check.sh docs/reference/test-suite-speed.md`
- **Criteria:**
  - **c1:** A dated `v0.25` overhaul entry in `docs/reference/test-suite-speed.md` (naming the measured HEAD SHA, which must include `t13`, `t14`, and `t15`) records the updated top-level `func Test` counts across `internal/cli`, `internal/cli/run`, `internal/entrypoint`, and `integration` (counted from `*_test.go`, e.g. via `rg -c '^func Test'`), beside the `bdf365a3c` baselines (`internal/cli`: 3,422; `internal/cli/run`: 3,206).
  - **c2:** The entry records the `internal/cli` before/after `git`-start counts and 570-fixture wall-time delta from `t13`'s commit (`b95317dba`), keeping its shared-host load caveat explicit rather than presenting it as an idle-host target check.
  - **c3:** The entry records the offline predicted 2-shard Linux integration balance computed by `python3 scripts/nightly-shard.py select --durations .github/linux-integration-durations.txt --total 2 --index 1|2` over the sorted top-level `Test*` names in `integration/*_test.go`, compared against the prior 2-shard round-robin split over the same listing (noting that `.github/linux-integration-durations.txt` is seeded from `.github/nightly-macos-durations.txt` until refreshed from Linux shard logs).
  - **c4:** The entry explicitly states that idle-host whole-suite wall-time retakes (recipes 1 and 3) and post-push CI shard spread (recipe 4) are deferred to `docs/reference/test-suite-speed.md`'s standing idle-host retake workflow (`AS-D5`), and the task runs no whole-suite `go test` or `gh` API commands.
- **Change:** Measurement record (`AS-D5`).
- **Fence:** Docs only.
- **Commit:** `docs(plans): record the test overhaul's measured speedup`

### Task t17: README editorial pass and stale facts

- **Seat:** docs
- **After:** t9
- **Waits on questions:** none
- **Status:** built (`b7bf65682`)
- **Scope:** `README.md`
- **Verify:** `scripts/vantage-check.sh README.md` and `rg -n 'config\.jsonc|"packs"|Unreleased' README.md` returns nothing
- **Criteria:**
  - **c1:** The quick start uses `config.toml` and `yolo pack add claude`; the changelog note follows AGENTS.md's release-time rule.
  - **c2:** The opening leads with what yolo is (environment first, confinement second), prerequisites and a copy-paste quick start; every claim maps to a shipped command.
  - **c3:** No "seamless", "comprehensive", "robust" or "empower".
- **Change:** Edit.
- **Fence:** README only.
- **Commit:** `docs(readme): fix stale setup facts and lead with the quick start`

### Task t18: User guide editorial pass

- **Seat:** docs
- **After:** t17
- **Waits on questions:** none
- **Status:** built (`beb4b14af`)
- **Scope:** `userguide/README.md`, `userguide/getting-started.md`, `userguide/guides/macos.md`, `userguide/guides/loopholes.md`, `userguide/reference/cli-reference.md`
- **Verify:** `scripts/vantage-check.sh userguide/` and `python3 scripts/check-userguide-closed-tree.py`
- **Criteria:**
  - **c1:** Each page opens with what the reader can do; duplicated prose between sibling pages is cut to one home plus links.
  - **c2:** Quoted CLI output matches the post-t9 output.
- **Change:** Edit.
- **Fence:** These five pages only.
- **Commit:** `docs(userguide): tighten the entry pages and match current output`

### Task t19: Group yolo --help into sections

- **Seat:** build
- **After:** t3
- **Waits on questions:** none
- **Status:** built (`fbeb465d0`)
- **Scope:** `internal/cli/help.go`, `internal/cli/help_test.go`, `internal/cli/subhelp_test.go`
- **Verify:** `go test -short -timeout 600s ./internal/cli -run 'Help'`
- **Criteria:**
  - **c1:** Top-level help lists commands under Launch, Setup & Check, Config & Packs, and Approvals & Brokers (plus a catch-all only if a command fits none).
  - **c2:** The `pack` blurb leads with the verbs a new user needs (`add`, `remove`, `ls`) and matches what `internal/cli/pack.go`'s dispatch accepts, including that `pack add` is how a pack is selected.
  - **c3:** `TestEveryRegisteredCommandIsListedInHelp` and `TestEveryRegisteredCommandAnswersHelp` stay green, and a test fails if a registered command has no section.
- **Change:** Help structure.
- **Fence:** No command renamed.
- **Commit:** `feat(cli): group yolo --help into sections`

### Task t20: Cold-reader pass and graduation

- **Seat:** verify
- **After:** t11, t16, t18, t19
- **Waits on questions:** none
- **Status:** remaining
- **Scope:** `docs/design/anti-slop-and-test-overhaul.md`, `docs/design/anti-slop-and-test-overhaul-plan.md`, `docs/reference/test-suite-speed.md`, `docs/plans/roadmap.md`, `docs/plans/README.md`, `docs/plans/milestone-reset-audit-2026-12-19.md`, `docs/research/message-rewrites/README.md`
- **Verify:** `scripts/vantage-check.sh docs/design/ docs/reference/test-suite-speed.md docs/plans/roadmap.md docs/plans/README.md docs/plans/milestone-reset-audit-2026-12-19.md docs/research/message-rewrites/README.md` and `rg -n '\]\([^)]*anti-slop-and-test-overhaul' docs userguide README.md AGENTS.md` returns nothing (any remaining mention of `anti-slop-and-test-overhaul` in `docs/plans/README.md` or the historical census `docs/plans/milestone-reset-audit-2026-12-19.md` is plain text with no link to deleted files)
- **Criteria:**
  - **c1:** Each layer's acceptance rubric (`v0.23`, `v0.25`, `v0.26`) is checked against the tree under `AS-D7` and its actual result — both what passed and is guarded (`t1`–`t19`, `AS-D1`–`AS-D7`, including `t10`'s zero-ID/design-path AST guard in `internal/cli/jargon_test.go` and `internal/tty/jargon_test.go`, and `t11`'s lab report `docs/lab-reports/2026-12-21-v023-onboarding-audit.md` for `AS-D6`) and what remains open or deferred (residual internal-noun literals outside `t10`'s guard: shipped `working set` in `internal/cli/approve.go`, `yolo surface`, `notch=` in `internal/cli/run/launchcontext.go` `launch.log`, `doorway` in `internal/cli/packupgrade.go`, and `keeper` in `internal/cli/run/keeperframe.go`; `t11`'s follow-up findings `L1`–`L9` and `C1`–`C13` including open owner calls `L1`, `C2`, `C4`; `AS-D6` owed real-host macOS and rootless-Linux witnesses; `AS-D5` deferred idle-host whole-suite and CI shard retakes; and `v0.26` fresh-host quick-start execution and human read-through) — is recorded honestly in a durable retirement row in `docs/plans/README.md`, and `AS-D5`'s summary and `#AS-D5` anchor are preserved in `docs/reference/test-suite-speed.md` so inbound `#AS-D5` links stay live.
  - **c2:** With `t1`–`t19` verified on trunk and the `AS-D7` rubric results, explicit residue, and follow-up pointers recorded in `docs/plans/README.md`, `docs/design/anti-slop-and-test-overhaul.md` and `docs/design/anti-slop-and-test-overhaul-plan.md` are retired with `git rm` (the lasting rules already live in `docs/reference/plain-language-principle.md`, `docs/reference/test-suite-speed.md`, and `AGENTS.md`, and the onboarding findings and witness checklist live in `docs/lab-reports/2026-12-21-v023-onboarding-audit.md`), and every inbound link (`docs/reference/test-suite-speed.md`, `docs/plans/roadmap.md`, `docs/plans/README.md`, `docs/plans/milestone-reset-audit-2026-12-19.md`, `docs/research/message-rewrites/README.md`) is repointed or delinked so `vantage-check` passes cleanly with zero links to deleted files.
- **Change:** Status and retirement of the design and this plan under `AS-D7`.
- **Fence:** Docs only; does not modify Go code or claim the `t11` follow-ups or residual internal nouns are resolved.
- **Commit:** `docs(design): close the anti-slop overhaul`
