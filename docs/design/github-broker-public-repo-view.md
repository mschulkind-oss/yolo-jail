---
title: "GitHub broker read-only view for uncreated or public repositories: boundary and refusal guidance"
date: 2026-12-11
status: draft
stage: DESIGN
next: "Rule OQ-GPR1 on whether github-broker stays strictly scope-fenced with clearer refusal guidance or adds an unauthenticated REST fallback for out-of-scope public repos"
tags: [design, github-broker, boundary-broker, security, ux]
summary: "Why github-broker refuses read-only gh repo view on an uncreated or out-of-scope public repository, why authenticated fallback is rejected, and the owner ruling needed between clarifying the boundary/workaround versus adding an unauthenticated REST fallback."
vantage:
  status-chip: true
design-audit:
  content-sha256: "c5fef74c077679ca84c6b3f340c3161e7e70599f2290809a778c5188f4f38ae8"
  open-oqs:
    - OQ-GPR1
---

# GitHub broker read-only view for uncreated or public repositories: boundary and refusal guidance

**Status:** 2026-12-11. Nothing built. Evidence verified at `f89e176`.

> **In short.** `github-broker` refuses `gh repo view` and `gh api repos/<owner>/<repo>` for any repository outside the workspace's approved scope because the host `gh` login can read private repositories and act as a private-repo existence oracle. Sending the host credential out of scope is rejected; the remaining call is whether to keep the strict refusal with clearer guidance toward unauthenticated `https://api.github.com/repos/<owner>/<repo>`, or add a credential-free REST fallback in the broker.

**Why it matters.** During pre-OSS work on a local repository with no GitHub remote yet, an agent running `gh repo view mschulkind-oss/hurld --json isPrivate,description` hits a refusal naming a missing read grant or repository scope, with no mention that unauthenticated public metadata checks can query `https://api.github.com/repos/<owner>/<repo>` directly from the jail.

**The shape.** Keep host credentials strictly inside the approved repository scope ([`GPR-D1`](#GPR-D1)), document the boundary and unauthenticated public-API path in the `yolo-gh` skill ([`GPR-D2`](#GPR-D2)), and rule on whether `github-broker` stays strictly refusal-plus-guidance or adds a credential-free REST fallback ([OQ-GPR1](#OQ-GPR1)).

**Cost.** Option A adds no new host network path and touches only refusal wording and skill guidance. Option B adds an unauthenticated host HTTP/CLI path that reverses [`scoped-broker-policy.md` §9.1](scoped-broker-policy.md#91-git-fetch-paths) for `gh` and still cannot run `gh repo view` anonymously because GitHub's GraphQL endpoint requires authentication.

**Start at [§2](#2-what-happens-today)** for the two refusal paths an agent hits today. The owner decision is in [§4](#4-open-questions).

**Needs your ruling:** [OQ-GPR1](#OQ-GPR1).

**Reads with:** [`github-broker-public-repo-view-plan.md`](github-broker-public-repo-view-plan.md) (the implementation plan's seed, incomplete while [OQ-GPR1](#OQ-GPR1) is open), [`boundary-broker.md`](boundary-broker.md#56-the-repository-scope) (the hard repository-scope fence, [`BB-D32`](boundary-broker.md#BB-D32) and [`BB-D108`](boundary-broker.md#BB-D108)), [`scoped-broker-policy.md`](scoped-broker-policy.md#91-git-fetch-paths) ([`OQ-SBP1`](scoped-broker-policy.md#OQ-SBP1) git anonymous fetch precedent and explicit non-extension to `gh`), [`happy-path-principle.md`](../reference/happy-path-principle.md) (every refusal names the easiest next step), and [`item-idea-1effc1201c.txt`](../intake/item-idea-1effc1201c.txt) (original Flapboard report `YOLO-JAIL-7`).

---

## 1. Non-goals and settled constraints

A **repository scope** (defined in [`boundary-broker.md` §5.6](boundary-broker.md#56-the-repository-scope)) is the set of `OWNER/REPO` entries and approved whole-segment wildcards (`OWNER/*`, `*/*`) written to the launch's host-only scope file after the config-change gate approves them.

Three constraints bound this design before any product choice:

- **Never send the host's GitHub credential to an out-of-scope repository ([`GPR-D1`](#GPR-D1)).** The host `gh` login can read private repositories inside organizations that also host public repositories. Allowing authenticated `gh repo view` or `gh api repos/<owner>/<repo>` for "public orgs" or "name availability" would let a jailed agent read private repository metadata or probe whether a private repository name exists (an existence oracle), breaking the hard repository-scope fence ([`BB-D32`](boundary-broker.md#BB-D32)).
- **Document the boundary and public-API workaround regardless of option ([`GPR-D2`](#GPR-D2)).** [`packs/github/skills/yolo-gh/SKILL.md`](../../packs/github/skills/yolo-gh/SKILL.md) should explain that `github-broker` only runs authenticated `gh` against approved workspace repositories and that unauthenticated public metadata or name-availability checks can query `https://api.github.com/repos/OWNER/REPO` directly from the jail when the jail has outbound HTTPS, while authenticated access uses `yolo request repos <alias> github.com/OWNER/REPO` (or an explicit `OWNER/*` wildcard when the user wants org-wide authenticated scope).
- **Respect GitHub's GraphQL authentication constraint ([`GPR-D3`](#GPR-D3)).** `gh repo view` queries GitHub's GraphQL API, which GitHub rejects without authentication. No unauthenticated `gh repo view` invocation can succeed on its own; any credential-free fallback in [OQ-GPR1](#OQ-GPR1) can only run REST `GET /repos/OWNER/REPO` (`gh api`) or translate a narrow subset of `repo view` fields onto REST, and must never attach `hosts.yml`, `GH_TOKEN`, or the host keyring.

## 2. What happens today

When a workspace has no GitHub remote yet and an agent runs `gh repo view mschulkind-oss/hurld --json isPrivate,description`, the call passes through two checks in order:

1. **Scope classification in `Classify` ([`internal/ghbroker/classify.go`](../../internal/ghbroker/classify.go)).** `repoScope` extracts `mschulkind-oss/hurld` from the positional repository argument. Because the workspace has no approved GitHub remote and no approved `[repos.<alias>]` table, `scope.Contains` returns `false`. `Classify` returns `OutcomeOutOfScope` with `d.Repos = ["mschulkind-oss/hurld"]` and a reason built by `Scope.widenAdvice` ([`internal/ghbroker/scope.go`](../../internal/ghbroker/scope.go)), advising `yolo request repos <alias> github.com/mschulkind-oss/hurld` followed by `yolo config apply`.
2. **Legacy read-grant floor in `Broker.ServeContext` ([`internal/ghbroker/daemon.go`](../../internal/ghbroker/daemon.go)).** In legacy mode (when scoped broker policy is not active), `Broker.ServeContext` checks `!brokerscope.HoldsRead(scope.grants)` before dispatching on `d.Outcome`. If the workspace holds no read grant at all, `config.BrokerNoReadRefusal` ([`internal/config/brokered.go`](../../internal/config/brokered.go)) fires first: `"Nothing ran, because this workspace holds no read grant on github.com/mschulkind-oss/hurld..."`, advising `yolo allow github read`. Even after the user grants `read *`, the next call still fails with `OutcomeOutOfScope` from `Scope.widenAdvice` because the repository is still not in scope.

Neither refusal explains why `github-broker` refuses a seemingly public lookup, nor does either mention that unauthenticated `https://api.github.com/repos/OWNER/REPO` is directly reachable from the jail without involving host credentials.

## 3. Baseline behavior and options

### 3.1 Baseline independent of the open ruling

- **Clarify `yolo-gh` guidance ([`GPR-D2`](#GPR-D2)).** Add a concise note to [`packs/github/skills/yolo-gh/SKILL.md`](../../packs/github/skills/yolo-gh/SKILL.md) stating that `gh` always carries the host's authenticated login (so out-of-scope repos are refused even if public), and that public-only existence or metadata checks can use unauthenticated `https://api.github.com/repos/OWNER/REPO` directly from the jail.
- **Avoid misleading read-grant-only advice on out-of-scope repos.** When a call is `OutcomeOutOfScope` and the workspace also lacks a read grant in legacy mode, telling the user only to run `yolo allow github read` sends them through a host approval that still leaves the command refused on the next call. The refusal should remain accurate about both missing scope and missing read grant (or let the out-of-scope refusal carry the complete next step).

### 3.2 Options for out-of-scope read-only repository checks

| Option | Behavior on out-of-scope read-only repo check | Alignment with existing rulings | Trade-off / risk |
| :--- | :--- | :--- | :--- |
| **A. Keep strict refusal; clarify boundary and workaround** | `github-broker` continues to refuse every out-of-scope `gh` call with exit 64. For read-only out-of-scope repo lookups (`gh repo view`, `gh api repos/<owner>/<repo>`), the refusal notes that `gh` is authenticated and points to unauthenticated `https://api.github.com/repos/<owner>/<repo>` for public-only checks alongside `yolo request repos` for authenticated access. | Preserves [`scoped-broker-policy.md` §9.1](scoped-broker-policy.md#91-git-fetch-paths) verbatim ("does not create an anonymous path for any ... `gh` ... command") and [`happy-path-principle.md`](../reference/happy-path-principle.md). | Zero new host network surface, no host IP rate-limit sharing, and no GraphQL-to-REST translation mismatch. Agents still must switch to `curl` (or request repo scope) instead of using `gh` syntax. |
| **B. Credential-free anonymous REST fallback in `github-broker`** | When an out-of-scope read-only `gh api repos/<owner>/<repo>` (GET/HEAD) runs, the broker strips all host credentials (`hosts.yml`, `GH_TOKEN`, keyring) and executes it unauthenticated so public repos return metadata and private/missing repos both return 404. `gh repo view` either stays refused with the REST/curl hint (since GitHub GraphQL requires auth) or is restricted/translated to REST. | Extends the [`OQ-SBP1`](scoped-broker-policy.md#OQ-SBP1) git anonymous HTTPS fetch precedent ([`scoped-broker-policy.md` §9.1](scoped-broker-policy.md#91-git-fetch-paths)) to `gh` read-only REST, reversing its explicit exclusion of `gh`. | Lets `gh api repos/<owner>/<repo>` work seamlessly without `curl`, but expands the host broker's execution path, shares the host's 60 req/hr unauthenticated IP rate limit, and still leaves `gh repo view --json ...` (the exact command in `YOLO-JAIL-7`) broken unless reimplemented over REST. |

## 4. Open Questions

1. 💬 **OQ-GPR1: Should `gh` keep refusing out-of-scope public repository checks, or run read-only REST calls anonymously?**

   Suppose you are starting a new local repository with no GitHub remote yet, and want to check whether a public repo name is already taken on GitHub. You run `gh repo view mschulkind-oss/hurld --json isPrivate,description`. Because the jail's `gh` wrapper goes through the host's authenticated login and no repository is in scope, `github-broker` refuses with exit 64 (`github-broker: out of scope`), even though `https://api.github.com/repos/mschulkind-oss/hurld` is reachable directly over the network without credentials. This affects any pre-OSS or cross-repo public lookup where an agent reaches for `gh` first instead of `curl`.

   - **Option A: Keep `github-broker` strictly scope-fenced and improve refusal guidance.** Every out-of-scope `gh` call continues to exit 64, but the refusal message and `yolo-gh` skill explicitly point to unauthenticated `https://api.github.com/repos/<owner>/<repo>` for public-only checks alongside `yolo request repos` for authenticated access. Adds zero new host network surface and avoids sharing the host's unauthenticated rate limit, though agents must switch to `curl` for public lookups.
   - **Option B: Run out-of-scope read-only `gh api repos/<owner>/<repo>` without host credentials.** The broker strips all host credentials and executes `GET`/`HEAD` REST calls unauthenticated (note that `gh repo view` uses GitHub GraphQL, which requires auth, so `gh repo view` still stays refused or requires translation to REST). Lets `gh api` work seamlessly, at the cost of a wider host broker path and shared unauthenticated IP rate limits.

   <!-- vantage: question id=OQ-GPR1 leaning="Option A: keep github-broker strictly authenticated and scope-fenced, update out-of-scope read-only refusals to point to unauthenticated https://api.github.com/repos/<owner>/<repo> alongside yolo request repos, and document the boundary in yolo-gh." -->

   _Leaning:_ Option A: keep `github-broker` strictly authenticated and scope-fenced, update out-of-scope read-only refusals to point to unauthenticated `https://api.github.com/repos/<owner>/<repo>` alongside `yolo request repos`, and document the boundary in `yolo-gh`.

   **Answer:**
   > _(empty: fill in when decided)_

---

## 5. Decision Ledger

All `GPR-D*` rows below are **designer's decisions** grounded in standing broker security boundaries; none is an owner ruling, and the owner may overturn any of them.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="GPR-D1"></a>`GPR-D1` | **Designer's decision (reversible by owner):** Never send the host's GitHub credential for an out-of-scope repository, including for public organizations or name-availability checks, to prevent private repository metadata disclosure and existence oracles ([`BB-D32`](boundary-broker.md#BB-D32)). | 2026-12-11 | [§1](#1-non-goals-and-settled-constraints) | No |
| <a id="GPR-D2"></a>`GPR-D2` | **Designer's decision (reversible by owner):** Document the authenticated repository-scope boundary and the unauthenticated `https://api.github.com/repos/OWNER/REPO` public-check workaround in [`packs/github/skills/yolo-gh/SKILL.md`](../../packs/github/skills/yolo-gh/SKILL.md) regardless of the ruling on [OQ-GPR1](#OQ-GPR1). | 2026-12-11 | [§1](#1-non-goals-and-settled-constraints), [§3.1](#31-baseline-independent-of-the-open-ruling) | No |
| <a id="GPR-D3"></a>`GPR-D3` | **Designer's decision (reversible by owner):** Any anonymous fallback (if selected by [OQ-GPR1](#OQ-GPR1)) must strip all host credentials (`hosts.yml`, `GH_TOKEN`, keyring) and respect GitHub's GraphQL auth requirement by limiting anonymous execution to REST `GET`/`HEAD` (never an authenticated host fallback). | 2026-12-11 | [§1](#1-non-goals-and-settled-constraints), [§3.2](#32-options-for-out-of-scope-read-only-repository-checks) | No |

---

## 6. Queue hand-off

### Route github-broker public repo view design into build items

When an agent works on a new repository with no GitHub remote yet and checks whether a public repository already exists using the GitHub CLI, the GitHub broker refuses the call because the workspace has no approved repository scope or read grant. Because deciding whether the broker should stay strictly scope-fenced with clearer refusal guidance or add a credential-free anonymous REST fallback is a security and product trade-off owned by the maintainer ([OQ-GPR1](#OQ-GPR1)), this design-seat item waits on that ruling, then folds the answer into this document, expands the companion implementation plan, and cuts the settled build items.

- **Outcomes:**
  - Fold the owner's ruling on out-of-scope public repository checks into the normative design and Decision Ledger and mark the design accepted.
  - Expand the companion implementation plan seed against the live tree with exact touchpoints, tests, and verification gates.
  - Declare the bounded build items for the `yolo-gh` skill update, refusal message improvements, and any anonymous REST fallback the ruling selects.
- **Agent Details:**
  - **Ref:** [`docs/design/github-broker-public-repo-view.md`](github-broker-public-repo-view.md), [`docs/design/github-broker-public-repo-view-plan.md`](github-broker-public-repo-view-plan.md), [`docs/intake/item-idea-1effc1201c.txt`](../intake/item-idea-1effc1201c.txt).
  - **Where:** `docs/design/github-broker-public-repo-view.md`, `docs/design/github-broker-public-repo-view-plan.md`, `docs/plans/roadmap.md`.
  - **Verify:** `uvx vantage-check check --strict docs/design/github-broker-public-repo-view.md docs/design/github-broker-public-repo-view-plan.md docs/plans/roadmap.md` and `uvx vantage-check index` report zero errors and zero open questions on `github-broker-public-repo-view.md`.

<!-- tillr: item id="item-design-github-broker-public-repo-view" seat="design" paths="docs/design/github-broker-public-repo-view.md,docs/design/github-broker-public-repo-view-plan.md,docs/plans/roadmap.md" from="item-idea-1effc1201c" prose="2" -->

- **c1:** Fold the owner's ruling on [OQ-GPR1](#OQ-GPR1) into the normative body and Decision Ledger of [`docs/design/github-broker-public-repo-view.md`](github-broker-public-repo-view.md), updating frontmatter to `status: accepted` and `stage: DECIDED`.
- **c2:** Promote [`docs/design/github-broker-public-repo-view-plan.md`](github-broker-public-repo-view-plan.md) from a design seed to a complete implementation plan with file map, reuse points, verification gates, and bounded build tasks.
- **c3:** Update [`docs/plans/roadmap.md`](../plans/roadmap.md) to reflect the settled design and link the completed plan, with `uvx vantage-check check --strict` passing on all touched docs.
