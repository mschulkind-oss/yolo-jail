---
title: "GitHub broker read-only view for uncreated or public repositories — implementation plan seed"
date: 2026-12-11
status: draft
stage: DESIGN
next: "Wait on OQ-GPR1 in github-broker-public-repo-view.md, then expand this seed against the live tree"
depends-on:
  - github-broker-public-repo-view.md#OQ-GPR1
tags: [plan-seed, github-broker, boundary-broker, security, ux]
summary: "Design-stage seed parking the codebase touchpoints surfaced while drafting github-broker-public-repo-view.md; not a build hand-off until OQ-GPR1 is ruled."
vantage:
  status-chip: true
---

# GitHub broker read-only view for uncreated or public repositories — implementation plan seed

**Status:** 2026-12-11 — seeded during design; not a hand-off, and incomplete until [`github-broker-public-repo-view.md`](github-broker-public-repo-view.md) is accepted.

> **Precedence rule.** [`github-broker-public-repo-view.md`](github-broker-public-repo-view.md) wins on all behavior decisions. No design decision is made in this seed.

## Surfaced touchpoints (verify against HEAD when expanding)

These locations surfaced during design and should be re-checked by the planner once [OQ-GPR1](github-broker-public-repo-view.md#OQ-GPR1) is ruled:

1. **Out-of-scope classification and refusal guidance:**
   - `internal/ghbroker/classify.go` (`Classify`, `repoScope`, `isStandingRead`) — detects out-of-scope repository calls and builds the refusal reason.
   - `internal/ghbroker/scope.go` (`Scope.widenAdvice`, `Scope.describe`, `Scope.unread`) — builds the out-of-scope advice and checks read-grant coverage.
   - `internal/ghbroker/daemon.go` (`Broker.ServeContext`) — legacy read-grant floor check before `OutcomeOutOfScope` dispatch; verify ordering and interaction with `config.BrokerNoReadRefusal`.
   - `internal/config/brokered.go` (`BrokerNoReadRefusal`, `brokerReadGrantAdvice`) — shared read-grant refusal wording across brokers.
   - Blocked on [OQ-GPR1](github-broker-public-repo-view.md#OQ-GPR1) — whether out-of-scope read-only `gh repo view` / `gh api repos/<owner>/<repo>` calls stay refused with public-API guidance (Option A) or route through a credential-free anonymous REST execution path in `internal/ghbroker/runner.go` and `internal/ghbroker/api.go` (Option B).
2. **In-jail skill and pack documentation ([`GPR-D2`](github-broker-public-repo-view.md#GPR-D2)):**
   - `packs/github/skills/yolo-gh/SKILL.md` — add guidance explaining that `gh` carries the host login (so out-of-scope repos are refused even if public) and that unauthenticated public metadata or name-availability checks can query `https://api.github.com/repos/OWNER/REPO` directly from the jail.
   - `packs/github/briefing/gh.md` — keep terse (check briefing-diet budget; likely unchanged).
3. **Existing test suites to verify and extend when expanding the plan:**
   - `internal/ghbroker/classify_test.go`, `internal/ghbroker/daemon_test.go`, `internal/ghbroker/readgrant_test.go`, `internal/ghbroker/api_test.go`, `internal/ghbroker/runner_test.go`.
