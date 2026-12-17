---
title: "Plan: Agent Safehouse adoptions"
date: 2026-12-16
status: accepted
stage: DECIDED
planning-actions: none
next: "Run Task t2 (execute TestMacosUserSeatbeltDisclosure under YOLO_TEST_MACOS_USER=1 on a real Mac or macOS CI runner and record the automated run). Task t1 landed in 44158028b, and manual Mac hardware verification of the live-launch disclosure passed on 2026-12-11 (38c45034d)."
depends-on:
  - agent-safehouse.md
tags: [plan, research, macos, seatbelt, macos-user]
summary: "Companion plan for the Agent Safehouse research document, audited at c75d05520. All three open questions are ruled by the owner, all accepted code adoptions are built on main, the live-launch disclosure integration test landed in 44158028b, and manual Mac verification passed on 2026-12-11 (38c45034d); only running the automated Mac integration test remains."
---

# Plan: Agent Safehouse adoptions

**Status:** 2026-12-16 — audited against `c75d05520` by the designer; all code adoptions and
integration tests are built, with one automated macOS test run remaining. All three open questions in
[`agent-safehouse.md`](agent-safehouse.md) were ruled by the owner on 2026-10-29
([OQ-AS1](agent-safehouse.md#OQ-AS1), whose allow-default account-mode ruling was superseded by
the owner on 2026-11-03 in [SU-R4](../reference/named-setups.md#SU-R4);
[OQ-AS2](agent-safehouse.md#OQ-AS2); [OQ-AS3](agent-safehouse.md#OQ-AS3)), and every accepted
code adoption has landed on `main`. Task `t1` (`TestMacosUserSeatbeltDisclosure`) landed in
`44158028b`, and manual Mac hardware verification of
[§8.3](agent-safehouse.md#83-disclose-the-profile-on-a-real-launch--small-cost-clear-ruling-behind-it)
passed on 2026-12-11 (`38c45034d`,
[`2026-12-11-mac-witnesses.md`](../lab-reports/2026-12-11-mac-witnesses.md)) and was observed
again under `seatbelt-yolo-account` on 2026-12-16
([`w-uh10-c.txt`](../lab-reports/2026-12-16-mac-v023-witnesses/w-uh10-c.txt)). The sole
remaining item is executing `TestMacosUserSeatbeltDisclosure` on a real Mac or macOS runner
under `YOLO_TEST_MACOS_USER=1` (Task `t2`).

**Precedence:** [`agent-safehouse.md`](agent-safehouse.md) wins on behavior and rulings; the
current tree wins on facts; this plan is implementation advice.

---

## Built and settled: do not schedule again

| Item | Ruling / status | Present in this tree |
| :--- | :--- | :--- |
| [§8.1](agent-safehouse.md#81-a-policy-assertion-suite-for-macos-user--highest-value-moderate-cost) Policy-assertion suite | Built `1a325a020`; ran green on `macos-user` CI (2026-09-24) | `integration/macosuserseatbelt_test.go`, `integration/macosusergate_test.go`, `.github/workflows/macos-user.yml` (bidirectional `#seatbelt-test-id:` registry enforced on Linux under `-short`) |
| [§8.2](agent-safehouse.md#82-tighten-the-profile-toward-deny-default--highest-ceiling-highest-cost) & [OQ-AS1](agent-safehouse.md#OQ-AS1) Profile tightening | Built `da0179586` (3 denies + `#seatbelt-test-id:`), 2026-10-04 (`macos-log-deny`), `a84a18ca3` (deny-default self-mode); ruled by the owner 2026-10-29, superseded by the owner 2026-11-03 ([SU-R4](../reference/named-setups.md#SU-R4): both `seatbelt-self` and `seatbelt-yolo-account` run `(deny default)`) | `internal/macosuser/seatbelt.go`, `internal/macosuser/seatbeltdenies_test.go`, `internal/macosuser/seatbeltdeny.go`, `internal/macosuser/seatbeltdeny_test.go`, `integration/macosuserdenydefault_test.go` |
| [§8.3](agent-safehouse.md#83-disclose-the-profile-on-a-real-launch--small-cost-clear-ruling-behind-it) Profile disclosure (code, unit tests, integration test, manual Mac witness) | Built `29b5bba6f` (2026-11-12); integration test (former Task `t1`) landed `44158028b`; witnessed manually on macOS 26.5 on 2026-12-11 (`38c45034d`) and 2026-12-16 (`w-uh10-c.txt`) | `seatbeltDisclosure` in `internal/macosuser/orchestrator.go`; `internal/macosuser/seatbeltdisclosure_test.go`; `integration/macosuserseatbeltdisclosure_test.go`; [`2026-12-11-mac-witnesses.md`](../lab-reports/2026-12-11-mac-witnesses.md) |
| [§8.4](agent-safehouse.md#84-pin-the-agent-launch-argv--tiny-cost-real-bug-class) Pin agent launch argv | Built `33a6a2aff`; mutation-verified on Linux | `PlanInvariants` in `internal/macosuser/runplan.go`, `internal/macosuser/launchconfinement_test.go` |
| [§9.1](agent-safehouse.md#91-the-scope-rule-applied-unevenly-mounts-and-env_sources) & [OQ-AS3](agent-safehouse.md#OQ-AS3) Workspace `env_sources` scope | Ruled by the owner 2026-10-29 (workspace `env_sources` / `[env] files` must resolve inside workspace; read-only `mounts` stay allowed); built `a244c9e90` | `internal/config/envsourcescope.go`, `internal/config/envsourcescope_test.go`, `internal/config/validate.go`, `docs/reference/agent-credentials.md`, `internal/cli/config_ref.txt` |

## Closed (not built) and already satisfied

- **[§8.5](agent-safehouse.md#85-a-per-agent-knowledge-document-with-their-provenance-header--medium-value-ongoing-cost) / [OQ-AS2](agent-safehouse.md#OQ-AS2):** Ruled by the owner on 2026-10-29 (*"no agent investigations yet."*). Pack manifests remain the record of what each agent touches.
- **[§8.6](agent-safehouse.md#86-do-not-auto-widen-to-the-enclosing-repo--already-yolos-behaviour-nothing-to-adopt):** Already yolo's behavior (`internal/cli/run/runcmd.go`, `internal/cli/run/assemble_parts.go` bind cwd without walking up to `.git`).
- **[§9](agent-safehouse.md#9-negative-space--what-not-to-adopt) Negative space:** Do not adopt `.safehouse`-style consent prompts, host SCM credential grants, `--enable=wide-read`, `llm-instructions.txt`, single-file `dist/` distribution, or a Bash rewrite.

## Reuse and traps

- **Run on the required host:** Only a real Mac or `.github/workflows/macos-user.yml` with
  `YOLO_TEST_MACOS_USER=1` proves `TestMacosUserSeatbeltDisclosure` on hardware; a short Linux
  compile remains a non-runtime check.
- **Record the non-vacuous result:** Keep the command, date, host, and pass result beside [§8.3](agent-safehouse.md#83-disclose-the-profile-on-a-real-launch--small-cost-clear-ruling-behind-it),
  and distinguish that automated witness from the manual 2026-12-11 and 2026-12-16 observations.
- **Advance only after observation:** Once the automated run passes, remove the open `t2` wording
  from the research doc's `next:` field and advance this plan to `BUILT` with a measured-status
  clause. Do not reopen the settled disclosure contract or its implementation.

---

## Tasks

### Task t2: Run macOS Seatbelt profile disclosure witness and record verification

- **Seat:** verify
- **After:** none
- **Waits on questions:** none
- **Scope:** `docs/research/agent-safehouse.md`, `docs/research/agent-safehouse-plan.md`
- **Verify:** `YOLO_TEST_MACOS_USER=1 go test -count=1 -timeout 0 ./integration -run '^TestMacosUserSeatbeltDisclosure'`
- **Criteria:**
  - **c1:** `TestMacosUserSeatbeltDisclosure` executes and passes on a real Mac or the `.github/workflows/macos-user.yml` macOS runner with `YOLO_TEST_MACOS_USER=1` (non-vacuous).
  - **c2:** [`agent-safehouse.md`](agent-safehouse.md) records the automated test run date and result in [§8.3](agent-safehouse.md#83-disclose-the-profile-on-a-real-launch--small-cost-clear-ruling-behind-it) and updates its frontmatter `next:` field, and [`agent-safehouse-plan.md`](agent-safehouse-plan.md) advances to `stage: BUILT`.
- **Fence:** Do not reopen [OQ-AS1](agent-safehouse.md#OQ-AS1) through [OQ-AS3](agent-safehouse.md#OQ-AS3) or rewrite unrelated sections of [`agent-safehouse.md`](agent-safehouse.md).
- **Commit:** `docs(research): record automated macOS TestMacosUserSeatbeltDisclosure pass`
