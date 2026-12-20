---
title: "GitHub broker read-only view for uncreated or public repositories: boundary and refusal guidance"
date: 2026-12-16
status: accepted
stage: DECIDED
next: "Document triage declares the specified gpr1 and gpr2 build tasks; this design item is complete"
tags: [design, github-broker, boundary-broker, security, ux]
summary: "Why github-broker refuses read-only gh repo view and gh api calls on an uncreated or out-of-scope public repository, why authenticated and anonymous host fallbacks are rejected, and the settled Option A behavior: clearer refusal guidance toward unauthenticated https://api.github.com/repos/OWNER/REPO, accurate legacy no-read-grant handling, and yolo-gh skill documentation."
vantage:
  status-chip: true
design-audit:
  open-oqs: []
---

# GitHub broker read-only view for uncreated or public repositories: boundary and refusal guidance

**Status:** 2026-12-16 (drafted 2026-12-11). Decided ([`OQ-GPR1`](#OQ-GPR1) settled under Option A on 2026-12-16 as a designer's decision, reversible by owner); nothing built. Evidence reverified at `ca106c6b9f38` against the live `Classify`, `Scope.widenAdvice`, and `Broker.ServeContext` paths.

> **In short.** `github-broker` continues to refuse `gh repo view` and `gh api repos/<owner>/<repo>` for any repository outside the workspace's approved scope because the host `gh` login can read private repositories and act as a private-repo existence oracle, and standing ruling [`OQ-SBP1`](../reference/scoped-broker-policy/README.md#why-its-this-way) keeps anonymous fallback limited to git HTTPS fetch and import. Instead of adding a host fallback, out-of-scope read-only refusals and the `yolo-gh` skill point agents to unauthenticated `https://api.github.com/repos/<owner>/<repo>` directly from the jail alongside `yolo request repos` for authenticated scope.

**Why it matters.** During pre-OSS work on a local repository with no GitHub remote yet, an agent running `gh repo view mschulkind-oss/hurld --json isPrivate,description` hits a refusal naming a missing read grant or repository scope, with no mention that unauthenticated public metadata checks can query `https://api.github.com/repos/<owner>/<repo>` directly from the jail.

**The shape.** Keep `github-broker` strictly authenticated and scope-fenced ([`GPR-D1`](#GPR-D1), [`OQ-GPR1`](#OQ-GPR1)), improve out-of-scope read-only refusal wording and legacy no-read-grant ordering so refusals carry complete next steps ([`OQ-GPR1`](#OQ-GPR1)), and document the boundary and public-API path in the `yolo-gh` skill ([`GPR-D2`](#GPR-D2)).

**Cost.** Zero new host network path, no shared host unauthenticated IP rate limit, and no GraphQL-to-REST translation layer; agents must use `curl` (or another in-jail HTTP client) for unauthenticated public lookups, or request repository scope for authenticated `gh` calls.

**Start at [§3](#3-settled-behavior-and-rejected-alternative)** for the settled Option A behavior. [§2](#2-what-happens-today) traces the two refusal paths an agent hits today.

**Needs your ruling:** None.

**Reads with:** [`github-broker-public-repo-view-plan.md`](github-broker-public-repo-view-plan.md) (the completed companion implementation plan for this settled Option A design), [`boundary-broker.md`](boundary-broker.md#56-the-repository-scope) (the hard repository-scope fence, [`BB-D32`](boundary-broker.md#BB-D32) and [`BB-D108`](boundary-broker.md#BB-D108)), [Scoped broker policy: native Git](../reference/scoped-broker-policy/sources-and-inspection.md#native-git-internalgitbroker) ([`OQ-SBP1`](../reference/scoped-broker-policy/README.md#why-its-this-way) git anonymous fetch precedent and explicit non-extension to `gh`), [`happy-path-principle.md`](../reference/happy-path-principle.md) (every refusal names the easiest next step), and [`item-idea-1effc1201c.txt`](../intake/item-idea-1effc1201c.txt) (original operator report).

---

## 1. Non-goals and settled constraints

A **repository scope** (defined in [`boundary-broker.md` §5.6](boundary-broker.md#56-the-repository-scope)) is the set of `OWNER/REPO` entries and approved whole-segment wildcards (`OWNER/*`, `*/*`) written to the launch's host-only scope file after the config-change gate approves them.

Three constraints bound this design:

- **Never send the host's GitHub credential to an out-of-scope repository ([`GPR-D1`](#GPR-D1)).** The host `gh` login can read private repositories inside organizations that also host public repositories. Allowing authenticated `gh repo view` or `gh api repos/<owner>/<repo>` for "public orgs" or purported public-visibility checks would let a jailed agent read private repository metadata or probe whether a private repository name exists (an existence oracle), breaking the hard repository-scope fence ([`BB-D32`](boundary-broker.md#BB-D32)).
- **Document the boundary and public-API workaround ([`GPR-D2`](#GPR-D2)).** [`packs/github/skills/yolo-gh/SKILL.md`](../../packs/github/skills/yolo-gh/SKILL.md) explains that `github-broker` only runs authenticated `gh` against approved workspace repositories and that unauthenticated public-visibility and metadata checks can query `https://api.github.com/repos/OWNER/REPO` directly from the jail when the jail has outbound HTTPS. An unauthenticated `404` does not prove that the name is available: that endpoint returns the same status for a nonexistent repository and for a private repository invisible to an unauthenticated caller. Authenticated access uses `yolo request repos <alias> github.com/OWNER/REPO` (or an explicit `OWNER/*` wildcard when the user wants org-wide authenticated scope).
- **Respect GitHub's GraphQL authentication constraint ([`GPR-D3`](#GPR-D3)).** `gh repo view` queries GitHub's GraphQL API, which GitHub rejects without authentication. No unauthenticated `gh repo view` invocation can succeed on its own; any future credential-free fallback (if the owner later overturns [`OQ-GPR1`](#OQ-GPR1)) could only run REST `GET`/`HEAD` (`gh api`) or translate a narrow subset of `repo view` fields onto REST, and must never attach `hosts.yml`, `GH_TOKEN`, or the host keyring.

## 2. What happens today

When a workspace has no GitHub remote yet and an agent runs `gh repo view mschulkind-oss/hurld --json isPrivate,description`, the call passes through two checks in order:

1. **Scope classification in `Classify` ([`internal/ghbroker/classify.go`](../../internal/ghbroker/classify.go)).** `repoScope` extracts `mschulkind-oss/hurld` from the positional repository argument. Because the workspace has no approved GitHub remote and no approved `[repos.<alias>]` table, `scope.Contains` returns `false`. `Classify` returns `OutcomeOutOfScope` with `d.Repos = ["mschulkind-oss/hurld"]` and a reason built by `Scope.widenAdvice` ([`internal/ghbroker/scope.go`](../../internal/ghbroker/scope.go)): request the repository with `yolo request repos <alias> github.com/mschulkind-oss/hurld`, then run `yolo check --no-build`, and ask the user to approve it. A live broker names host `yolo config apply`; a non-live broker names a restart and approval at the fresh launch.
2. **Legacy read-grant floor in `Broker.ServeContext` ([`internal/ghbroker/daemon.go`](../../internal/ghbroker/daemon.go)).** In legacy mode (when scoped broker policy is not active), `Broker.ServeContext` checks `!brokerscope.HoldsRead(scope.grants)` and `scope.unread(d.Repos)` before dispatching on `d.Outcome`. If the workspace holds no read grant at all, `config.BrokerNoReadRefusal` ([`internal/config/brokered.go`](../../internal/config/brokered.go)) fires first: `"Nothing ran, because this workspace holds no read grant on github.com/mschulkind-oss/hurld..."`, advising `yolo allow github read`. Even after the user grants `read *`, the next call still fails with `OutcomeOutOfScope` from `Scope.widenAdvice` because the repository is still not in scope.

Neither refusal explains why `github-broker` refuses a seemingly public lookup, nor does either mention that unauthenticated `https://api.github.com/repos/OWNER/REPO` is directly reachable from the jail without involving host credentials.

## 3. Settled behavior and rejected alternative

### 3.1 Normative behavior (Option A)

[`OQ-GPR1`](#OQ-GPR1) is settled under **Option A** on 2026-12-16 as a **designer's decision (reversible by owner)** applying the settled [`OQ-SBP1`](../reference/scoped-broker-policy/README.md#why-its-this-way) boundary ([Scoped broker policy: native Git](../reference/scoped-broker-policy/sources-and-inspection.md#native-git-internalgitbroker), 2026-11-17: owner ruled *"no, never block public fetch ... blocking not allowing for us just means let the request happen exactly as it would if it didn't have a valid credential ... sent without the credentials."*, scoped exclusively to git HTTPS fetch and import with no anonymous path for `gh`), the hard repository-scope fence [`BB-D32`](boundary-broker.md#BB-D32) (2026-09-29), and [`happy-path-principle.md`](../reference/happy-path-principle.md):

- **Keep strict out-of-scope refusal.** `github-broker` continues to refuse every out-of-scope `gh` call with exit `64` (`OutcomeOutOfScope`). No host credential is resolved or sent, and no unauthenticated host HTTP or `gh` request is executed for an out-of-scope repository.
- **Guide read-only out-of-scope repo lookups to the unauthenticated public REST endpoint.** When `Classify` ([`internal/ghbroker/classify.go`](../../internal/ghbroker/classify.go)) refuses a read-only out-of-scope call that names one or more repositories (such as `gh repo view OWNER/REPO` or a read-only `gh api repos/OWNER/REPO` call), the refusal reason from `Scope.widenAdvice` ([`internal/ghbroker/scope.go`](../../internal/ghbroker/scope.go)) states that `gh` carries the host's authenticated login (so out-of-scope repositories are refused even if public), points to unauthenticated `https://api.github.com/repos/OWNER/REPO` directly from the jail for public-visibility and public-only metadata checks, explicitly warns that an unauthenticated `404` cannot distinguish a nonexistent repository from a private one and therefore does not prove name availability, and keeps the authenticated-scope next step (`yolo request repos <alias> github.com/OWNER/REPO`, `yolo check --no-build`, then host `yolo config apply` for live scope or restart and approval at launch for non-live scope). Out-of-scope writes and account-wide calls keep their existing refusal guidance without suggesting unauthenticated REST.
- **Avoid misleading read-grant-only advice on out-of-scope repos in legacy mode.** In legacy mode (`!scoped`), when `d.Outcome == OutcomeOutOfScope`, the decision names one or more repositories (`len(d.Repos) > 0`), it is not account-wide (`!d.AccountWide`), and the workspace also lacks a read grant (`!brokerscope.HoldsRead(scope.grants)`), `Broker.ServeContext` ([`internal/ghbroker/daemon.go`](../../internal/ghbroker/daemon.go)) must not short-circuit with `config.BrokerNoReadRefusal` alone, because telling the user only to run `yolo allow github read` sends them through a host approval that still leaves the command refused on the next call. Instead, the repository-named out-of-scope refusal runs with complete next-step advice: the unauthenticated public-API hint (when the call is a read-only repository lookup), the `yolo request repos` scope step, and notice that authenticated access also requires a read grant. Account-wide calls retain their existing no-read-grant refusal guidance and are outside this exception.
- **Clarify `yolo-gh` guidance ([`GPR-D2`](#GPR-D2)).** Add a concise note to [`packs/github/skills/yolo-gh/SKILL.md`](../../packs/github/skills/yolo-gh/SKILL.md) stating that `gh` always carries the host's authenticated login (so out-of-scope repos are refused even if public), and that public-visibility or public-only metadata checks can use unauthenticated `https://api.github.com/repos/OWNER/REPO` directly from the jail when outbound HTTPS is available, with the warning that `404` does not prove name availability because a private repository returns the same result to an unauthenticated caller.

### 3.2 Rejected alternative: anonymous REST fallback in `github-broker`

**Option B (rejected under [`OQ-GPR1`](#OQ-GPR1), 2026-12-16, designer's decision reversible by owner)** would strip all host credentials (`hosts.yml`, `GH_TOKEN`, keyring) and execute out-of-scope read-only `gh api repos/<owner>/<repo>` (`GET`/`HEAD`) calls anonymously on the host. It is rejected for three reasons:

1. **Standing ruling boundary.** [Scoped broker policy: native Git](../reference/scoped-broker-policy/sources-and-inspection.md#native-git-internalgitbroker) and [`OQ-SBP1`](../reference/scoped-broker-policy/README.md#why-its-this-way) (2026-11-17, where the owner ruled *"no, never block public fetch ... blocking not allowing for us just means let the request happen exactly as it would if it didn't have a valid credential ... sent without the credentials."*) restrict anonymous fallback to git HTTPS fetch and import only: it does not create an anonymous path for any `gh` command, where a refused operation is not sent at all.
2. **Incomplete coverage of the reported command.** Because `gh repo view` queries GitHub's GraphQL API, which requires authentication ([`GPR-D3`](#GPR-D3)), an anonymous fallback still cannot execute `gh repo view --json ...` without reimplementing a GraphQL-to-REST translation layer.
3. **Unnecessary host network surface and shared rate limit.** Adding an anonymous host HTTP/CLI path widens the broker's execution surface and shares the host's 60 req/hr unauthenticated IP rate limit, whereas the jail can already query `https://api.github.com/repos/OWNER/REPO` directly over outbound HTTPS.

## 4. Decision Ledger

All rows below are **designer's decisions (reversible by owner)** grounded in standing broker security boundaries; none is a new owner ruling, and the owner may overturn any of them.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-GPR1"></a>[`OQ-GPR1`](#OQ-GPR1) | **Designer's decision (reversible by owner), Option A:** Keep `github-broker` strictly authenticated and scope-fenced with exit `64` on every out-of-scope call, and do not add an anonymous host REST fallback. Update out-of-scope read-only repository refusals (and legacy mode when both scope and read grant are missing) to point to unauthenticated `https://api.github.com/repos/OWNER/REPO` directly from the jail alongside `yolo request repos` for authenticated scope. Applies settled [`OQ-SBP1`](../reference/scoped-broker-policy/README.md#why-its-this-way) ([Scoped broker policy: native Git](../reference/scoped-broker-policy/sources-and-inspection.md#native-git-internalgitbroker), 2026-11-17, limiting anonymous fallback to git HTTPS fetch/import and excluding `gh`), [`BB-D32`](boundary-broker.md#BB-D32) (2026-09-29), and [`happy-path-principle.md`](../reference/happy-path-principle.md). | 2026-12-16, designer | [§3.1](#31-normative-behavior-option-a), [§3.2](#32-rejected-alternative-anonymous-rest-fallback-in-github-broker) | No |
| <a id="GPR-D1"></a>`GPR-D1` | **Designer's decision (reversible by owner):** Never send the host's GitHub credential for an out-of-scope repository, including for public organizations or purported public-visibility checks, to prevent private repository metadata disclosure and existence oracles ([`BB-D32`](boundary-broker.md#BB-D32)). | 2026-12-11, designer | [§1](#1-non-goals-and-settled-constraints) | No |
| <a id="GPR-D2"></a>`GPR-D2` | **Designer's decision (reversible by owner):** Document the authenticated repository-scope boundary and the unauthenticated `https://api.github.com/repos/OWNER/REPO` public-check workaround in [`packs/github/skills/yolo-gh/SKILL.md`](../../packs/github/skills/yolo-gh/SKILL.md). | 2026-12-11, designer | [§1](#1-non-goals-and-settled-constraints), [§3.1](#31-normative-behavior-option-a) | No |
| <a id="GPR-D3"></a>`GPR-D3` | **Designer's decision (reversible by owner):** Respect GitHub's GraphQL auth requirement: `gh repo view` cannot run anonymously against GraphQL, which informs rejecting Option B under [`OQ-GPR1`](#OQ-GPR1) and requires any future anonymous fallback (if the owner later overturns [`OQ-GPR1`](#OQ-GPR1)) to strip all host credentials (`hosts.yml`, `GH_TOKEN`, keyring) and limit execution to REST `GET`/`HEAD`. | 2026-12-11 (updated 2026-12-16), designer | [§1](#1-non-goals-and-settled-constraints), [§3.2](#32-rejected-alternative-anonymous-rest-fallback-in-github-broker) | No |

---

## 5. Queue hand-off

### Route github-broker public repo view design into build items

When an agent works on a new repository with no GitHub remote yet and checks whether a public repository already exists using the GitHub CLI, the GitHub broker refuses the call because the workspace has no approved repository scope or read grant. [`OQ-GPR1`](#OQ-GPR1) is settled under **Option A** (2026-12-16, designer's decision reversible by owner, applying settled [`OQ-SBP1`](../reference/scoped-broker-policy/README.md#why-its-this-way) from 2026-11-17 and [`BB-D32`](boundary-broker.md#BB-D32)): `github-broker` stays strictly authenticated and scope-fenced with no anonymous host fallback, out-of-scope read-only refusals (including when legacy mode also lacks a read grant) name unauthenticated `https://api.github.com/repos/OWNER/REPO` alongside `yolo request repos`, and `yolo-gh` documents the boundary. This design-seat item verified the settled design against the live tree, completed the companion Option A implementation plan, and specified bounded build Tasks `gpr1` and `gpr2`. It did not create runnable build-item declarations; document triage must declare those pending build tasks separately under the queue's directive rules.

- **Outcomes:**
  - Confirm [`docs/design/github-broker-public-repo-view.md`](github-broker-public-repo-view.md) matches current HEAD under settled Option A ([`OQ-GPR1`](#OQ-GPR1), 2026-12-16, designer's decision reversible by owner) with zero open questions and `status: accepted` / `stage: DECIDED`.
  - Expand [`docs/design/github-broker-public-repo-view-plan.md`](github-broker-public-repo-view-plan.md) against the live tree into a complete Option A implementation plan with exact touchpoints, reuse points, tests, verification gates, and bounded build tasks (no anonymous REST fallback).
  - Update [`docs/plans/roadmap.md`](../plans/roadmap.md) to reflect the settled Option A design and link the completed plan.
- **Agent Details:**
  - **Ref:** [`docs/design/github-broker-public-repo-view.md`](github-broker-public-repo-view.md), [`docs/design/github-broker-public-repo-view-plan.md`](github-broker-public-repo-view-plan.md), [`docs/intake/item-idea-1effc1201c.txt`](../intake/item-idea-1effc1201c.txt).
  - **Where:** `docs/design/github-broker-public-repo-view.md`, `docs/design/github-broker-public-repo-view-plan.md`, `docs/plans/roadmap.md`.
  - **Verify:** `uvx vantage-check check --strict docs/design/github-broker-public-repo-view.md docs/design/github-broker-public-repo-view-plan.md docs/plans/roadmap.md` and `uvx vantage-check index` report zero errors and zero open questions on `github-broker-public-repo-view.md`.

<!-- tillr: item id="item-design-github-broker-public-repo-view" seat="design" paths="docs/design/github-broker-public-repo-view.md,docs/design/github-broker-public-repo-view-plan.md,docs/plans/roadmap.md" from="item-idea-1effc1201c" prose="2" -->

- **c1:** Confirm [`docs/design/github-broker-public-repo-view.md`](github-broker-public-repo-view.md) reflects the settled Option A decision ([`OQ-GPR1`](#OQ-GPR1), 2026-12-16, designer's decision reversible by owner, applying [`OQ-SBP1`](../reference/scoped-broker-policy/README.md#why-its-this-way)), stays at `status: accepted` and `stage: DECIDED` with zero open questions, and cites current live-tree symbols and evidence commit.
- **c2:** Promote [`docs/design/github-broker-public-repo-view-plan.md`](github-broker-public-repo-view-plan.md) from a design seed to a complete Option A implementation plan (out-of-scope read-only refusal wording, legacy no-read-grant ordering for out-of-scope calls, and `yolo-gh` skill update; no anonymous REST fallback) with file map, reuse points, verification gates, and bounded build tasks.
- **c3:** Update [`docs/plans/roadmap.md`](../plans/roadmap.md) to reflect the settled Option A design and link the completed plan, with `uvx vantage-check check --strict` passing on all touched docs.
