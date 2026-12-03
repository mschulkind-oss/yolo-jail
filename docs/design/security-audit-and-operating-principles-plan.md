---
title: "Pre-HN security audit, named TCB, and operating principles: implementation plan"
date: 2026-12-03
status: accepted
stage: DECIDED
planning-actions: none
next: "Task tcb-governance: add .github/CODEOWNERS, the TCB-Audit trailer check and the operating principles (Slice S1)"
depends-on: [security-audit-and-operating-principles.md]
tags: [plan, security, tcb, audit, fuzzing, supply-chain, v0.25]
summary: "Tree-grounded build handoff for security-audit-and-operating-principles.md: six tasks build Slices S1–S6 (TCB governance, supply-chain pinning and govulncheck, cross-platform TCB fuzzers, live-jail breakout suites, the published threat model, and the closing ten-boundary audit ledger)."
---

# Pre-HN security audit, named TCB, and operating principles: implementation plan

**Design stamped at:** `4014b96033313f6633c12a8a8af2219d20e64033`

**Status:** 2026-12-03. Grounded against `45fd1e409`. Nothing of Slices S1–S6 is built; they
remain unbuilt as the six tasks below.
**Design:** [`security-audit-and-operating-principles.md`](security-audit-and-operating-principles.md)
(every question settled as designer decisions
[`SA-D1`](security-audit-and-operating-principles.md#SA-D1)–[`SA-D4`](security-audit-and-operating-principles.md#SA-D4),
reversible by the owner).

Precedence: the design wins on behavior, the tree wins on fact (cosmetic drift only: follow the
tree and say so in the report), and this file is advice and the first thing to be wrong. **Stop
and report** if a named seam does not exist, a settled decision contradicts the tree, a change must
cross a task's paths, or a gate fails outside the task's scope.

## Tree facts this plan rests on

Checked at `45fd1e409`:

- `.github/` holds `dependabot.yml`, `pull_request_template.md`, `scripts/` and 14 workflows; there
  is no `CODEOWNERS`. The workflows carry 111 `uses:` lines over the 10 actions the design names.
- `staticcheck` floats in two places: `go install honnef.co/go/tools/cmd/staticcheck@latest` in
  `.github/workflows/ci.yml` and `version = "latest"` in `mise.toml` (with
  `install_env = { CGO_ENABLED = "0" }`, which must stay).
- `just lint-ci` (in `Justfile`) already runs `python3` script self-tests and
  `scripts/check-userguide-closed-tree.py`; it is the place each new check script's test goes.
- No `SECURITY.md`, `userguide/guides/security-and-threat-model.md` or
  `docs/reference/security-audit-v025.md` exists. `README.md` links the organization's
  `SECURITY.md`.
- **[`tcb-fuzzing.md`](tcb-fuzzing.md) is DECIDED but unbuilt:** there is no `scripts/run-fuzz.py`,
  no `fuzz` recipe and no `fuzz-nightly.yml`. The four existing fuzz targets are in
  `internal/ghbroker`, `internal/gitproto`, `internal/callbroker` and `internal/json5`. This does
  not block Task `fuzzers`: plain `go test` already replays `testdata/fuzz/` seeds, and the
  nightly discovery arrives when tcb-fuzzing's Phase 1 lands (see that task).
- `DenyDefaultProfile`, `regexPathStr` and `closingDenies` (`internal/macosuser/seatbeltdeny.go`),
  `sbplStr` (`internal/macosuser/macosuser.go`), and `ParseRequest`, `ValidateCgroupName` and
  `ParseMemoryValue` (`internal/cgd/cgd.go`) exist and carry no build tag.
- `integration/macosuserdenydefault_test.go` keeps its cases in the `denyDefaultCases` registry
  (`{id: "deny-default"}`, …); `.github/workflows/macos-user.yml` selects
  `-run '^TestMacosUser'`. `requireJail` is in `integration/harness_test.go`.
- Linux integration runs in `ci.yml`'s sharded `integration` job, whose shards are computed from
  `go test -list`, so a new `TestAdversarialBreakout*` function is picked up without a workflow edit.

## Map

| Path | Change | Task |
| :--- | :--- | :--- |
| `.github/CODEOWNERS` (new) | the ten TCB boundaries' paths, the single source of truth (`SA-D1`) | tcb-governance |
| `.github/pull_request_template.md` | a TCB checklist: posture impact, invariant or breakout check run, `TCB-Audit:` trailer | tcb-governance |
| `scripts/check-tcb-audit.py`, `scripts/test-check-tcb-audit.py` (new) | read `CODEOWNERS`, list commits in a range touching a TCB path, require a `TCB-Audit:` trailer (or, on a PR, the PR body) | tcb-governance |
| `Justfile` | `lint-ci` runs the TCB-audit, action-pin and govulncheck self-tests and `check-action-pins.py`; new `vulncheck` recipe | tcb-governance, supply-chain |
| `.github/workflows/ci.yml` | TCB-Audit step; SHA pins; pinned `staticcheck`; new blocking `vulncheck` job | tcb-governance, supply-chain |
| `AGENTS.md` | the five operating principles, each as one rule plus its enforcer | tcb-governance |
| `.github/workflows/*.yml` (all 14) | every `uses:` pinned to a 40-character SHA plus a `# vX.Y.Z` comment | supply-chain |
| `scripts/check-action-pins.py`, `scripts/test-check-action-pins.py`, `scripts/check-govulncheck.py`, `scripts/test-check-govulncheck.py`, `.govulncheck-waivers.toml` (new) | pin lint and the govulncheck JSON judge with expiring waivers (`SA-D4`) | supply-chain |
| `mise.toml` | `staticcheck` pinned to a release, `CGO_ENABLED = "0"` kept | supply-chain |
| `internal/macosuser/seatbelt_fuzz_test.go`, `internal/cgd/fuzz_test.go`, their `testdata/fuzz/` (new) | `FuzzSeatbeltProfileRender`, `FuzzCGDParseRequest` (`SA-D2`) | fuzzers |
| `integration/adversarial_breakout_test.go` (new), `integration/macosuserdenydefault_test.go` | Linux breakout probes; macOS `~/.aws`, `pbpaste`, symlink and Python `open` probes (`SA-D3`) | breakout |
| `userguide/guides/security-and-threat-model.md`, `SECURITY.md` (new); `userguide/README.md`, `userguide/guides/confinement.md`, `README.md` | the plain-English threat model and the root policy | threat-model |
| `docs/reference/security-audit-v025.md` (new), `docs/reference/security-shim.md`, TCB package fixes | the ten-boundary audit ledger, the ten-part TCB reference, any fixes with call-site tests | audit |

## Reuse and traps

- **One TCB path list.** `scripts/check-tcb-audit.py` parses `.github/CODEOWNERS`; it carries no
  second list. Task `audit` edits `CODEOWNERS` if it finds a TCB path the design's table misses.
- **No pre-commit hook, by ruling.** The TCB-Audit check runs only in `ci.yml` (on
  `pull_request`, base..head plus the PR body; on `push`, before..head). `just lint-ci` runs only
  its offline self-test. Once Task `tcb-governance` lands, **every later commit touching a
  `CODEOWNERS` path needs a `TCB-Audit:` trailer**, including Tasks `fuzzers`, `breakout` and
  `audit`.
- **The trailer check reads commits, not the tree.** A push of a range where the first commit's
  parent is unknown (a new branch, `before` all zeros) must check the pushed commits against
  `main`, not pass silently and not fail on missing history; the self-test covers both.
- **Pinning and Dependabot.** `.github/dependabot.yml` already updates `github-actions` weekly, and
  it understands `@<sha> # vX.Y.Z`. Resolve each SHA with `gh api repos/<owner>/<repo>/git/ref/tags/<tag>`
  (dereference annotated tags); never invent one.
- **govulncheck stays out of `just check-ci`.** It needs the network to fetch the vulnerability
  database; `check-ci` stays offline. The JSON judge is tested offline against fixture streams.
- **Fuzz targets must not leak to TMPDIR** (`scripts/tmp-leak-gate.py`) and must keep their seeds
  under the package's `testdata/fuzz/<FuzzName>/`. A test reading files outside its package
  changes `scripts/completion-readers.json`: rerun `python3 scripts/completion-census.py` and
  commit its output (AGENTS.md, Workflow step 5).
- **Breakout probes never start an agent** and make no API call; a fake host `gh`/`git` records
  invocations. Reachability and rootless probes are proven only on a rootless host or CI, never
  from a nested jail; report `podman info --format '{{.Host.Security.Rootless}}'` with the claim.
- **The userguide is a closed tree.** `scripts/check-userguide-closed-tree.py` refuses a relative
  link out of `userguide/`; link `SECURITY.md` and `docs/reference/*` by their GitHub URL.

## Tasks

### Task tcb-governance: CODEOWNERS, the TCB-Audit trailer check, and the operating principles (S1)

- **After:** none
- **Waits on questions:** none
- **Creates:** `.github/CODEOWNERS`, `scripts/check-tcb-audit.py`, `scripts/test-check-tcb-audit.py`
- **Paths:** `.github/pull_request_template.md`, `Justfile`, `.github/workflows/ci.yml`, `AGENTS.md`
- **Criteria:**
  - **c1:** `.github/CODEOWNERS` names the maintainer as owner of every path in the design's ten-row TCB table ([design §1](security-audit-and-operating-principles.md#1-named-trusted-computing-base-tcb)), including `internal/config/gateread.go` and `internal/cli/run/cgddaemon_linux.go`, and holds no other path list.
  - **c2:** `scripts/check-tcb-audit.py` reads its TCB paths only from `.github/CODEOWNERS`, fails naming each commit in the given range that touches a TCB path without a `TCB-Audit:` trailer (a pull request body carrying the trailer satisfies the whole range), and passes a range touching no TCB path; a run whose failure names a commit also names the trailer to add.
  - **c3:** `python3 scripts/test-check-tcb-audit.py` passes and covers: a TCB path with and without the trailer, a non-TCB change, a PR-body trailer, and a push range with an all-zero `before`; `just lint-ci` runs it.
  - **c4:** `.github/workflows/ci.yml` runs `scripts/check-tcb-audit.py` on `pull_request` and `push`, and no local hook runs it.
  - **c5:** `.github/pull_request_template.md` carries a TCB checklist asking for the posture impact, the invariant or breakout check run, and the `TCB-Audit:` trailer.
  - **c6:** `AGENTS.md` states the five operating principles of the [design's §3](security-audit-and-operating-principles.md#3-concrete-development-operating-principles), each as one rule plus the file or check that enforces it, within AGENTS.md's own terse-entry rule.

### Task supply-chain: SHA-pinned actions, pinned staticcheck, and the govulncheck gate (S2)

- **After:** tcb-governance
- **Waits on questions:** none
- **Creates:** `scripts/check-action-pins.py`, `scripts/test-check-action-pins.py`, `scripts/check-govulncheck.py`, `scripts/test-check-govulncheck.py`, `.govulncheck-waivers.toml`
- **Paths:** `.github/workflows/`, `Justfile`, `mise.toml`
- **Criteria:**
  - **c1:** Every `uses:` in `.github/workflows/*.yml` names a 40-character commit SHA followed by a `# vX.Y.Z` (or `# <branch>` for an action with no release) comment, and each SHA is the one that tag resolves to.
  - **c2:** `scripts/check-action-pins.py` fails naming the file and line of any `uses:` not pinned to a SHA (local `./` actions excepted); `python3 scripts/test-check-action-pins.py` passes; `just lint-ci` runs both.
  - **c3:** `staticcheck` is pinned to one explicit release in both `.github/workflows/ci.yml` and `mise.toml`, and `mise.toml` keeps `install_env = { CGO_ENABLED = "0" }`.
  - **c4:** `.github/workflows/ci.yml` has a blocking `vulncheck` job running a pinned `golang.org/x/vuln/cmd/govulncheck@vX.Y.Z -mode=source -format=json ./...` judged by `scripts/check-govulncheck.py` against `.govulncheck-waivers.toml`; `just vulncheck` runs the same locally, and neither `just check-ci` nor `just test-fast` runs govulncheck.
  - **c5:** `python3 scripts/test-check-govulncheck.py` passes and covers: a reachable finding fails, an active waiver passes it, an expired waiver fails, a malformed waiver (missing `id`, `reason` or `expires`) fails; `just lint-ci` runs it, and a failure names the finding and how to waive it.
  - **c6:** `just check-ci` passes.

### Task fuzzers: cross-platform Seatbelt-profile and cgd-request fuzz targets (S4)

- **After:** tcb-governance
- **Waits on questions:** none
- **Creates:** `internal/macosuser/seatbelt_fuzz_test.go`, `internal/cgd/fuzz_test.go`, `internal/macosuser/testdata/fuzz/FuzzSeatbeltProfileRender/`, `internal/cgd/testdata/fuzz/FuzzCGDParseRequest/`
- **Criteria:**
  - **c1:** `FuzzSeatbeltProfileRender` feeds fuzzed home, workspace and path strings to `DenyDefaultProfile` and asserts balanced parentheses, no unescaped quote or newline breaking out of an SBPL string, the presence of `(deny default)`, and no `(allow ...)` rule after the `closingDenies` block.
  - **c2:** `FuzzCGDParseRequest` feeds fuzzed lines to `ParseRequest` and asserts it never panics and that every accepted request's cgroup name passes `ValidateCgroupName` and every memory value passes `ParseMemoryValue`'s bounds.
  - **c3:** Neither file carries an OS build tag, and each target has checked-in seeds under its package's `testdata/fuzz/`.
  - **c4:** `python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/macosuser ./internal/cgd` passes, and a `-fuzztime=10s` smoke run of each target under `scripts/tmp-leak-gate.py` finds nothing.
  - **c5:** Any crasher found while writing the targets is fixed with its input kept as a seed, and the commit carries a `TCB-Audit:` trailer.

When [`tcb-fuzzing.md`](tcb-fuzzing.md)'s Phase 1 lands its shared runner and nightly workflow,
these targets are discovered by its `go test -list '^Fuzz'` scan with no edit here; until then
`go test` replays their seeds on every `just check-ci`.

### Task breakout: live-jail adversarial breakout suites on Linux and macOS (S5)

- **After:** tcb-governance
- **Waits on questions:** none
- **Creates:** `integration/adversarial_breakout_test.go`
- **Paths:** `integration/macosuserdenydefault_test.go`
- **Criteria:**
  - **c1:** `integration/adversarial_breakout_test.go` holds `TestAdversarialBreakout*` functions, gated by `requireJail(t)`, with no `t.Parallel()`, probing the [design's §2.2](security-audit-and-operating-principles.md#22-automated-adversarial-breakout-suite-integration) Linux vectors: `gh`/`git` flag smuggling, `workspaceskills` symlink and FIFO traps, `workspace_packs` escalation, and the transport and host-cache probes.
  - **c2:** Each Linux probe asserts the defense the [design's §2.2](security-audit-and-operating-principles.md#22-automated-adversarial-breakout-suite-integration) table names: a refused broker call reaches the fake host `gh`/`git` zero times, a FIFO trap does not hang the launch, an unauthenticated loopback-TLS dial is dropped before the preamble, and the host's npm and Cargo credential files are absent in the jail.
  - **c3:** `integration/macosuserdenydefault_test.go` adds `~/.aws/credentials`, `pbpaste`, a workspace symlink to a host secret, and a Python `open(...)` probe, each failing with `EPERM`/`EACCES` under real `sandbox-exec`, as well-formed registry cases or a `TestMacosUserAdversarialBreakout` function, with `TestMacosUserDenyDefaultRegistryMatchesTheProfile` and `TestMacosUserDenyDefaultCasesAreWellFormed` still passing.
  - **c4:** `go test -short -timeout 120s ./integration` compiles and passes, and `go test -count=1 -timeout 0 -run 'TestAdversarialBreakout' ./integration` passes on a rootless `podman-self` host or CI, reported with `podman info --format '{{.Host.Security.Rootless}}'`.
  - **c5:** `.github/workflows/macos-user.yml` runs the new macOS probes green on its macOS runner, or the commit body names the run a human must read.
  - **c6:** A probe that breaks out is not weakened: the defect is fixed with a call-site test, or recorded for Task `audit` as `blocked`.

### Task threat-model: the plain-English threat model and root SECURITY.md (S6)

- **After:** tcb-governance
- **Waits on questions:** none
- **Creates:** `userguide/guides/security-and-threat-model.md`, `SECURITY.md`
- **Paths:** `userguide/README.md`, `userguide/guides/confinement.md`, `README.md`
- **Criteria:**
  - **c1:** `userguide/guides/security-and-threat-model.md` covers, in plain English for a skeptical engineer, the four parts of the [design's §4](security-audit-and-operating-principles.md#4-plain-english-security-policy--threat-model-userguide): how isolation works, what yolo-jail protects against, what it explicitly does not protect against (each non-claim stated plainly), and development transparency with how to report a vulnerability.
  - **c2:** It links outside `userguide/` only by `https://github.com/mschulkind-oss/yolo-jail/blob/main/...` URLs, and `python3 scripts/check-userguide-closed-tree.py userguide` passes.
  - **c3:** `SECURITY.md` at the repository root gives the private-reporting route, links the threat-model page, and is consistent with the [organization's security policy](https://github.com/mschulkind-oss/.github/blob/main/SECURITY.md); `README.md` links both.
  - **c4:** `userguide/README.md` and `userguide/guides/confinement.md` link the new page.
  - **c5:** `scripts/vantage-check.sh userguide/ SECURITY.md README.md` reports nothing, and `just lint-ci` passes.

### Task audit: the ten-boundary audit ledger, fixes, and the ten-part TCB reference (S3)

- **After:** supply-chain, fuzzers, breakout, threat-model
- **Waits on questions:** none
- **Creates:** `docs/reference/security-audit-v025.md`
- **Paths:** `docs/reference/security-shim.md`, `userguide/guides/security-and-threat-model.md`, `.github/CODEOWNERS`, `docs/design/security-audit-and-operating-principles.md` (and this plan's frontmatter)
- **Criteria:**
  - **c1:** `docs/reference/security-audit-v025.md` has a section per TCB boundary 1–10 recording what was audited (the [design's §2.1](security-audit-and-operating-principles.md#21-systematic-tcb-boundary-audit) checklist for that boundary) and every finding, each with a verdict of `fixed` (commit SHA and regression test name), `accepted-risk` (linked to a non-claim in `userguide/guides/security-and-threat-model.md`), or `blocked`; findings from Tasks `fuzzers` and `breakout` are included.
  - **c2:** Each `fixed` finding lands with a test that fails if its production call site is removed, in a commit carrying a `TCB-Audit:` trailer.
  - **c3:** `docs/reference/security-shim.md` names the ten-part TCB, links [the design's §1](security-audit-and-operating-principles.md#1-named-trusted-computing-base-tcb) and the audit ledger, and its `covers:` frontmatter and `verified_commit:` are current.
  - **c4:** Any TCB path the audit finds missing from `.github/CODEOWNERS` is added there.
  - **c5:** `scripts/vantage-check.sh docs/reference/security-shim.md docs/reference/security-audit-v025.md docs/design/security-audit-and-operating-principles.md` reports nothing, and `just check-ci` passes.
  - **c6:** With no `blocked` verdict left, the design's ledger `Built` column is filled for `SA-D1`–`SA-D4` and both the design and this plan carry `stage: BUILT`; with one left, the stage stays and its `next:` names the blocking finding.
