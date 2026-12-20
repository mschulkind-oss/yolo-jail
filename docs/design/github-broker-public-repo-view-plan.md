---
title: "GitHub broker read-only public repository view — implementation plan"
date: 2026-12-20
status: accepted
stage: DECIDED
planning-actions: none
next: "Document triage declares Tasks gpr1 and gpr2 as separate runnable build items in dependency order"
depends-on:
  - github-broker-public-repo-view.md
tags: [plan, github-broker, boundary-broker, security, ux]
summary: "Tree-grounded Option A hand-off for complete out-of-scope read-only refusal guidance, legacy read-grant ordering, and yolo-gh public-API documentation."
vantage:
  status-chip: true
---

# GitHub broker read-only public repository view — implementation plan

**Written against:** `ca106c6b9f38f6f4127f4e75e510760a6438c35f`, 2026-12-20. Planning only; no runtime behavior changed by this document. **Design:** [`github-broker-public-repo-view.md`](github-broker-public-repo-view.md) ([`OQ-GPR1`](github-broker-public-repo-view.md#OQ-GPR1), `GPR-D1`–`GPR-D3`).

The design is authoritative for behavior, and this tree is authoritative for the production call sites. Recheck both before landing. Do not reopen Option A, add a host anonymous REST fallback, resolve or send host credentials for an out-of-scope repository, or weaken account-wide/write refusals.

The tasks below specify the pending implementation. They are not runnable item declarations, and this design-seat plan must not create them. Document triage must declare Tasks `gpr1` and `gpr2` separately, with their production/test fences and criteria, before a build seat runs them.

## Preconditions: stop before committing

For every task, stop and report rather than inventing a substitute if:

1. `Classify`, `Scope.widenAdvice`, or the legacy read-grant branch in `Broker.ServeContext` has moved or no longer has the ownership described below.
2. A required red test is already green for a reason other than the planned change, or is red for a different reason on unchanged `ca106c6b9f38f6f4127f4e75e510760a6438c35f`.
3. A change needs to put an anonymous `gh` or REST path on the host, or to suggest the public REST endpoint for an out-of-scope write or account-wide call.
4. A required test or gate fails outside this plan's fence. Preserve the base SHA and exact check rather than fixing unrelated work.

## Map

| Path | Task | Change |
| :--- | :--- | :--- |
| `internal/ghbroker/classify.go`, `internal/ghbroker/scope.go` | gpr1 | On an out-of-scope, read-only call that names repository scope, add the authenticated-host-login boundary and the unauthenticated `https://api.github.com/repos/OWNER/REPO` path to the existing scope-widening advice. Preserve the current `yolo request repos`, `yolo check --no-build`, and live/non-live approval instructions. |
| `internal/ghbroker/daemon.go` | gpr1 | In legacy mode, do not let a missing read grant short-circuit an `OutcomeOutOfScope` decision that names a repository and is not `AccountWide`. Preserve that scope refusal, append that authenticated access also requires a read grant, and leave the existing read-grant floor unchanged for account-wide and in-scope calls. |
| `internal/ghbroker/classify_test.go`, `internal/ghbroker/api_test.go`, `internal/ghbroker/daemon_test.go`, `internal/ghbroker/livescope_test.go`, `internal/ghbroker/readgrant_test.go` | gpr1 | Pin the public hint for `gh repo view` and read-only `gh api repos/OWNER/REPO`, its absence from writes/account-wide calls, the `404` ambiguity warning, live and restart advice, complete legacy no-read-grant output, unchanged account-wide/no-grant refusal, evaluate/ask side-effect freedom, exit 64, and zero host `gh` execution. |
| `packs/github/skills/yolo-gh/SKILL.md`, `internal/cli/run/githubbriefing_test.go` | gpr2 | Document that `gh` carries the host login, out-of-scope public repositories remain refused, and public-visibility/public-only metadata checks can use unauthenticated REST directly from the jail. Require the warning that an unauthenticated `404` does not prove name availability. Pin the shipped text through the production pack staging path. |
| `docs/design/github-broker-public-repo-view.md`, `docs/plans/roadmap.md` | plan landing | Keep the accepted design's live-tree evidence and point the queue at this completed plan. No design decision is reopened here. |

## Reuse and non-goals

- Reuse `isStandingRead(p, sr)` during `Classify`'s scope pass so the public hint is tied to the broker's existing read-only classifier, not a second command allowlist. At that point a repository-specific decision has `sr.repos`, while account-wide calls return through the separate `sr.account` branch.
- Keep `Scope.widenAdvice` as the one repository-widening guidance path. Extend its inputs only enough to request read-only public guidance; do not duplicate the `live` branch that already names `yolo config apply` versus restart and launch approval.
- Reuse `config.BrokerNoReadRefusal` for the missing-grant wording and live/non-live grant instructions. Only for an `OutcomeOutOfScope` decision with `!d.AccountWide && len(d.Repos) > 0`, compose it with `d.Reason` and continue to the normal `OutcomeOutOfScope` branch; do not emit it as the sole refusal or create a second no-read-grant vocabulary. Account-wide decisions stay on the existing no-read-grant floor, even when `Classify` happened to retain repository-like inputs in `d.Repos`.
- Reuse the broker's existing canonical repository spelling and `d.Repos`; do not accept a free-form public URL, wildcard, or encoded repository name.
- No runner, API, credential-copy, or host-network change is allowed. `Runner` must remain untouched, and a refused call must execute no host `gh` process.
- The terse `packs/github/briefing/gh.md` stays unchanged: it already points at `yolo-gh`, and adding detail there would violate the briefing diet.

## Tasks

### Task gpr1: Complete the Option A refusal path and legacy ordering

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** `gh repo view OWNER/REPO` and read-only `gh api repos/OWNER/REPO` classified outside scope remain `OutcomeOutOfScope`, retain exit 64, and produce one complete reason that says `gh` uses the host's authenticated login, names unauthenticated `https://api.github.com/repos/OWNER/REPO` as a direct in-jail public-visibility and public-metadata path, warns that an unauthenticated `404` cannot distinguish a nonexistent repository from a private one and does not prove name availability, and retains the existing `yolo request repos <alias> github.com/OWNER/REPO` / `yolo check --no-build` / approval guidance. Live scope names `yolo config apply`; non-live scope names restart and launch approval.
  - **c2:** The public REST hint is emitted only for read-only out-of-scope calls that name one or more repositories. Out-of-scope writes, `gh api` mutations, raw GraphQL, and account-wide calls keep their existing refusal guidance without the hint. In particular, a URL suggestion never turns into permission to execute an out-of-scope `gh` call.
  - **c3:** In legacy mode with no read grant, an out-of-scope repository-named decision (`!d.AccountWide && len(d.Repos) > 0`) reaches the `OutcomeOutOfScope` response rather than the standalone `BrokerNoReadRefusal` short-circuit. Its audit outcome/reason remains an out-of-scope refusal, the reason includes the missing-grant next step, and no host `gh` runs. Account-wide out-of-scope calls and in-scope reads/writes with no read grant keep the existing no-read-grant floor, reason, and exit 64 behavior.
  - **c4:** `yolo access` evaluate and ask production paths each project the same repository-named out-of-scope/public-REST decision. Both return a refused evaluation carrying the complete reason; neither files a working/request record nor executes `gh`. Account-wide no-grant evaluate and ask retain their existing refusal.
- **Settled, do not re-open:** [`OQ-GPR1`](github-broker-public-repo-view.md#OQ-GPR1) selects strict authenticated, scope-fenced refusal; [`GPR-D1`](github-broker-public-repo-view.md#GPR-D1) forbids host credentials on an out-of-scope repository; [`GPR-D3`](github-broker-public-repo-view.md#GPR-D3) permits no anonymous GraphQL `gh repo view` fallback; [`BB-D108`](boundary-broker.md#BB-D108) still makes read the legacy floor for an in-scope call.
- **Tests first:** extend `classify_test.go`/`api_test.go` with read-only repo, write, GraphQL, `404` caveat, and account-wide reason assertions; extend `readgrant_test.go` with repository-named and account-wide empty-scope/no-grant cases; pin live/non-live advice in the existing daemon fixtures; and add a `ServeContext` table test in `daemon_test.go` that runs both evaluate and ask production requests, asserts the complete refused reason, and proves store/request and host execution remain empty. Confirm the new reason assertions fail before production edits with `go test -short -timeout 120s ./internal/ghbroker -run 'OutOfScope|NoReadGrant|LiveBroker.*Advice|EntrysRepository|Access.*Public'`.
- **Change:** let `Classify` decide whether the parsed repository call is a standing read before calling `Scope.widenAdvice`; add a boolean or narrowly named request value to that helper, and only use the public hint when the decision has repository names and is not account-wide. In `ServeContext`, exempt only `d.Outcome == OutcomeOutOfScope && !d.AccountWide && len(d.Repos) > 0` from the legacy missing-read short-circuit. Append `config.BrokerNoReadRefusal` to that classified reason before the evaluate/ask and ordinary outcome switches; leave the early no-read return unchanged for account-wide and in-scope decisions.
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/ghbroker`, then `go test -short -race -timeout 120s ./internal/ghbroker -run 'OutOfScope|NoReadGrant|LiveBroker.*Advice|EntrysRepository|Access.*Public'`.
- **Fence:** `internal/ghbroker/classify.go`, `scope.go`, `daemon.go`, and the five named ghbroker test files only. No runner, protocol, API execution, policy schema, or host-network edit.
- **Commit:** `fix(github-broker): complete public repo refusal guidance`.

### Task gpr2: Document the public-only in-jail path in `yolo-gh`

- **After:** gpr1
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** The `yolo-gh` skill says `gh` always carries the host's authenticated login, the broker refuses repositories outside approved scope even when the repository is public, and an agent checking public visibility or public-only metadata may call unauthenticated `https://api.github.com/repos/OWNER/REPO` directly from the jail when outbound HTTPS is available. The skill must say that an unauthenticated `404` does not prove the name is available because it cannot distinguish a nonexistent repository from a private one.
  - **c2:** The same skill keeps `yolo request repos <alias> github.com/OWNER/REPO` as the route for authenticated access and keeps the existing live/non-live approval explanation. It does not promise that the REST endpoint can reveal private metadata, that the broker strips credentials, or that `gh repo view` has an anonymous mode.
  - **c3:** `TestTheGitHubPackBriefsEveryAgentOnGHInTheJail` reads the shipped skill through `packs.FS`, requires the boundary and REST guidance, and continues to prove delivery through the production skill staging path. `packs/github/briefing/gh.md` remains a pointer-only briefing.
- **Settled, do not re-open:** [`GPR-D2`](github-broker-public-repo-view.md#GPR-D2) owns the skill note; [`OQ-GPR1`](github-broker-public-repo-view.md#OQ-GPR1) owns the no-host-fallback behavior. The pack is guidance, not an alternate broker implementation.
- **Tests first:** add the exact boundary, endpoint, and `404`-does-not-prove-availability substrings to `internal/cli/run/githubbriefing_test.go`; confirm that test fails with the current skill missing them.
- **Change:** add one concise paragraph near the existing refusal/repository-scope guidance in `packs/github/skills/yolo-gh/SKILL.md`. Do not enlarge the briefing or duplicate the long repository-request procedure.
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/cli/run -run TestTheGitHubPackBriefsEveryAgentOnGHInTheJail`.
- **Fence:** `packs/github/skills/yolo-gh/SKILL.md` and `internal/cli/run/githubbriefing_test.go` only.
- **Commit:** `docs(github): explain public repo REST checks`.

## Ships with

- Run both task-specific checks while iterating. At the combined landing, run `go test -short ./internal/ghbroker ./internal/cli/run`, then `uvx vantage-check check --strict docs/design/github-broker-public-repo-view.md docs/design/github-broker-public-repo-view-plan.md docs/plans/roadmap.md` and `uvx vantage-check index` with zero errors and zero open questions for the design.
- The acceptance witnesses are caller-visible: a public repository still exits 64 through the broker, the reason provides the direct unauthenticated REST alternative plus the authenticated scope route, a simultaneous missing legacy read grant does not hide the scope reason, account-wide/writes do not acquire the REST hint, and no host `gh` is run for any refusal.
- Follow the repository's target-harness norms for newly written tests: use `testtmp`/`filepath.EvalSymlinks` where applicable, event-driven assertions rather than sleeps, and the leak-gate wrapper for Go tests. No integration or real-host GitHub credential test is required; the change is classified and tested at the broker boundary with fakes.

## Don't

- **Don't** add anonymous host `gh`, REST, GraphQL translation, or credential stripping to `internal/ghbroker`.
- **Don't** advertise the GitHub REST endpoint for writes, account-wide commands, or private metadata.
- **Don't** replace the legacy read floor for in-scope commands or let `OutcomeOutOfScope` fall through to policy/runner handling.
- **Don't** remove the existing `yolo request repos`, `yolo check --no-build`, live `yolo config apply`, or non-live restart/launch approval steps.
- **Don't** add a `CHANGELOG.md` entry; release notes are written at release time.
