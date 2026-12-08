---
title: "Plan: Agent Safehouse adoptions"
date: 2026-12-08
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Task t1 (add real-launch macOS integration test for §8.3 Seatbelt profile disclosure), then Task t2 (run the macOS witness and record it in agent-safehouse.md)"
depends-on:
  - agent-safehouse.md
tags: [plan, research, macos, seatbelt, macos-user]
summary: "Companion plan for docs/research/agent-safehouse.md checked against d4170e8d1. Every open question (OQ-AS1..OQ-AS3) is ruled and all code adoptions (§8.1, §8.2, §8.3, §8.4, OQ-AS3) are already built; only real-launch macOS integration verification of §8.3's Seatbelt profile disclosure remains."
---

# Plan: Agent Safehouse adoptions

**Status:** 2026-12-08, audited at `d4170e8d1` (`DECIDED`, code built; one macOS verification gap
remains). All three open questions in [`agent-safehouse.md`](agent-safehouse.md) were ruled on
2026-10-29 ([OQ-AS1](agent-safehouse.md#OQ-AS1), [OQ-AS2](agent-safehouse.md#OQ-AS2),
[OQ-AS3](agent-safehouse.md#OQ-AS3)), and every accepted code adoption has already landed on `main`.
The sole remaining item is the real-launch macOS proof for
[§8.3](agent-safehouse.md#83-disclose-the-profile-on-a-real-launch--small-cost-clear-ruling-behind-it)
(Seatbelt profile disclosure on a live `macos-user` launch, built in `29b5bba6f` and unit-tested
only with mocked `Deps` on Linux).

**Precedence:** [`agent-safehouse.md`](agent-safehouse.md) wins on behavior and rulings; the
current tree wins on facts; this plan is implementation advice.

---

## Built and settled — do not schedule again

| Item | Ruling / status | Present in this tree |
| :--- | :--- | :--- |
| [§8.1](agent-safehouse.md#81-a-policy-assertion-suite-for-macos-user--highest-value-moderate-cost) Policy-assertion suite | Built `7cb98e3f8`; ran green on `macos-user` CI (2026-09-24) | `integration/macosuserseatbelt_test.go`, `integration/macosusergate_test.go`, `.github/workflows/macos-user.yml` (bidirectional `#seatbelt-test-id:` registry enforced on Linux under `-short`) |
| [§8.2](agent-safehouse.md#82-tighten-the-profile-toward-deny-default--highest-ceiling-highest-cost) & [OQ-AS1](agent-safehouse.md#OQ-AS1) Profile tightening | Built `474f68a07` (3 denies + `#seatbelt-test-id:`), 2026-10-04 (`macos-log-deny`), `a84a18ca3` (deny-default self-mode); ruled 2026-10-29 (account mode keeps `(allow default)`) | `internal/macosuser/seatbelt.go`, `internal/macosuser/seatbeltdenies_test.go`, `internal/macosuser/seatbeltdeny.go`, `internal/macosuser/seatbeltdeny_test.go`, `integration/macosuserdenydefault_test.go` |
| [§8.3](agent-safehouse.md#83-disclose-the-profile-on-a-real-launch--small-cost-clear-ruling-behind-it) Profile disclosure (code + unit tests) | Built `29b5bba6f` (2026-11-12); unit-tested on Linux, not yet seen on a Mac | `seatbeltDisclosure` in `internal/macosuser/orchestrator.go`; mocked `RunMacosUser` tests in `internal/macosuser/seatbeltdisclosure_test.go` |
| [§8.4](agent-safehouse.md#84-pin-the-agent-launch-argv--tiny-cost-real-bug-class) Pin agent launch argv | Built `ba340c7f5`; mutation-verified on Linux | `PlanInvariants` in `internal/macosuser/runplan.go`, `internal/macosuser/launchconfinement_test.go` |
| [§9.1](agent-safehouse.md#91-the-scope-rule-applied-unevenly-mounts-and-env_sources) & [OQ-AS3](agent-safehouse.md#OQ-AS3) Workspace `env_sources` scope | Ruled 2026-10-29 (workspace `env_sources` / `[env] files` must resolve inside workspace; read-only `mounts` stay allowed); built `a244c9e90` | `internal/config/envsourcescope.go`, `internal/config/envsourcescope_test.go`, `internal/config/validate.go`, `docs/reference/agent-credentials.md`, `internal/cli/config_ref.txt` |

## Closed (not built) and already satisfied

- **[§8.5](agent-safehouse.md#85-a-per-agent-knowledge-document-with-their-provenance-header--medium-value-ongoing-cost) / [OQ-AS2](agent-safehouse.md#OQ-AS2):** Ruled 2026-10-29 (*"no agent investigations yet."*). Pack manifests remain the record of what each agent touches.
- **[§8.6](agent-safehouse.md#86-do-not-auto-widen-to-the-enclosing-repo--already-yolos-behaviour-nothing-to-adopt):** Already yolo's behavior (`internal/cli/run/runcmd.go`, `internal/cli/run/assemble_parts.go` bind cwd without walking up to `.git`).
- **[§9](agent-safehouse.md#9-negative-space--what-not-to-adopt) Negative space:** Do not adopt `.safehouse`-style consent prompts, host SCM credential grants, `--enable=wide-read`, `llm-instructions.txt`, single-file `dist/` distribution, or a Bash rewrite.

## Reuse and traps

- **Existing macOS integration harness:** Reuse `requireMacosUser(t)`, `macosUserWorkspace(t, ...)` (`integration/macosusergate_test.go`), `macosUserRunProbe(t, ...)` (`integration/macosuserparity_test.go`), and `withEnv("YOLO_VERBOSE=1")` (`integration/harness_test.go`). Do not invent a new runner or mock `orchestrator.go`.
- **Both output sinks:** Verify both `r.combined()` and `<workspace>/.yolo/logs/launch.log` (matching `integration/macosusercatrust_test.go`), since `report-tiers.md` requires disclosures to be teed to `launch.log`.
- **Exact disclosure contract (`internal/macosuser/orchestrator.go`):** `seatbeltDisclosure` prints `sandbox: Seatbelt profile <path> (<posture>, <n> lines) (--verbose prints it in full)` without verbose, and replaces the pointer with `follows:\n<profile>` when `paths.VerboseEnv` (`YOLO_VERBOSE`) is non-empty.
- **No `t.Parallel()` in `integration/`:** The `integration` package runs serially by design (`AGENTS.md`).
- **Linux vs. Mac proof boundary:** `go test -short ./integration` compiles and skips the runtime test on Linux; it does not prove macOS behavior. Only a real Mac or `.github/workflows/macos-user.yml` with `YOLO_TEST_MACOS_USER=1` proves [§8.3](agent-safehouse.md#83-disclose-the-profile-on-a-real-launch--small-cost-clear-ruling-behind-it) on hardware.

---

## Tasks

### Task t1: Add macOS integration test for Seatbelt profile disclosure

- **Seat:** test-write
- **After:** none
- **Waits on questions:** none
- **Creates:** `integration/macosuserseatbeltdisclosure_test.go`
- **Scope:** `integration/macosuserseatbeltdisclosure_test.go`
- **Verify:** `go test -short -timeout 120s ./integration`
- **Criteria:**
  - **c1:** `integration/macosuserseatbeltdisclosure_test.go` adds `TestMacosUserSeatbeltDisclosure` gated by `requireMacosUser(t)` (no `t.Parallel()`) that runs a real `macos-user` launch without `--verbose` / `YOLO_VERBOSE` and asserts that both `r.combined()` and `<workspace>/.yolo/logs/launch.log` contain `sandbox: Seatbelt profile `, a posture (`allow-default with targeted denies` or `deny-default`), a line count, and `--verbose prints it in full`, and do not contain the full SBPL profile body (`(version 1)`).
  - **c2:** The test also runs a verbose `macos-user` launch (`withEnv("YOLO_VERBOSE=1")`) and asserts that both `r.combined()` and `<workspace>/.yolo/logs/launch.log` contain the `sandbox: Seatbelt profile ` header line followed by the full SBPL profile body (`(version 1)`).
  - **c3:** `go test -short -timeout 120s ./integration` compiles and passes on Linux.
- **Settled, do not re-open:** [§8.3](agent-safehouse.md#83-disclose-the-profile-on-a-real-launch--small-cost-clear-ruling-behind-it) and [`report-tiers.md`](../reference/report-tiers.md) (no quiet mode; disclosure is never suppressible). Do not modify `internal/macosuser/orchestrator.go` unless a real macOS run exposes a defect.
- **Commit:** `test(macosuser): verify Seatbelt profile disclosure on a live launch`

### Task t2: Run macOS Seatbelt profile disclosure witness and record verification

- **Seat:** verify
- **After:** t1
- **Waits on questions:** none
- **Scope:** `docs/research/agent-safehouse.md`
- **Verify:** `YOLO_TEST_MACOS_USER=1 go test -count=1 -timeout 0 ./integration -run '^TestMacosUserSeatbeltDisclosure'`
- **Criteria:**
  - **c1:** `TestMacosUserSeatbeltDisclosure` executes and passes on a real Mac or the `.github/workflows/macos-user.yml` macOS runner with `YOLO_TEST_MACOS_USER=1` (non-vacuous).
  - **c2:** [`agent-safehouse.md`](agent-safehouse.md) records the Mac verification date and result in [§8.3](agent-safehouse.md#83-disclose-the-profile-on-a-real-launch--small-cost-clear-ruling-behind-it) and updates the frontmatter `next:` field to reflect that all decided adoptions are built and verified.
- **Fence:** Do not reopen [OQ-AS1](agent-safehouse.md#OQ-AS1)–[OQ-AS3](agent-safehouse.md#OQ-AS3) or rewrite unrelated sections of [`agent-safehouse.md`](agent-safehouse.md).
- **Commit:** `docs(research): record macOS verification of Seatbelt profile disclosure`
