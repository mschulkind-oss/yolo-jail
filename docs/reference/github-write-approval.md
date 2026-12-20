---
title: "GitHub write approval — exact Allow once through the host broker and request store"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: 2dafa5009
covers:
  - internal/ghbroker/daemon.go
  - internal/ghbroker/window.go
  - internal/ghbroker/authority.go
  - internal/ghbroker/forward.go
  - internal/brokerstore/store.go
  - internal/brokercore/audit.go
  - internal/cli/approve.go
  - internal/cli/approvegithub.go
  - internal/cli/ghbrokerapproval_test.go
tags: [broker, github, security, approvals, audit]
summary: "As-built reference for the production GitHub write approval path: host-bound request filing, exact command-digest Allow once through yolo approve, launch-holder gating, standing-write refusal, per-resource timed working-set entries, and fail-closed audit."
---

# GitHub write approval — exact Allow once through the host broker and request store

**Status:** Verified 2026-12-03 against `2dafa5009`. MEASURED: production-path tests in
`internal/cli/ghbrokerapproval_test.go`, `internal/ghbroker`, and `internal/brokerstore` route
`ghbroker.Forward` through `svcendpoint.ServeFront` into a real `ghbroker.Main` subprocess and
approve through host `cli.Main` (`yolo approve`) against a fake host `gh` and fake `on_request`
hook (covering Allow once for PR comment and issue close, stdin/argv digest binding, standing
`read-write` refusal with reads preserved, body/target mismatch without spend, expiry/revocation,
broker restart and scope fences, concurrent one-use contention, spend-audit failure, and live
`--watch` summaries). UNMEASURED: rootless podman delivery/reachability, native macOS, and live
GitHub API calls against real host credentials.

A GitHub write from a jail runs only after host authorization covers it: either an exact,
one-use, 15-minute **Allow once** command grant from `yolo approve <id>`, or a matching
per-resource timed working-set entry (`yolo approve <id> --for <duration>`) or configured write
scope. The jail never holds a GitHub credential, never touches the host request store, and cannot
widen its own grant.

| Component | Lives in |
| :--- | :--- |
| Jail caller forwarding canonicalizable argv, origin repo, and base64 stdin through the service front | `internal/ghbroker/forward.go` (`Forward`) |
| Production host daemon, launch-holder mapping, cancellation audit, and request-delivery wiring | `internal/ghbroker/daemon.go` (`Main`, `newBroker`, `launchHolder`, `ServeContext`) |
| Windowed approval path, `RequiredDelivery`, exact-grant gate, and post-answer spend | `internal/ghbroker/window.go` (`RequiredDelivery`, `logRequestDelivery`, `windowWithScope`, `exactGrantGate`) |
| Host launch authority, live scope checks, and standing `read-write` refusal | `internal/ghbroker/authority.go` (`Authority`, `Classify`, `Revalidate`, `ApprovalAuthority`) |
| Opt-in exact-grant selector and atomic spend-or-file transactions | `internal/brokerstore/store.go` (`SpendExactOrFileContext`, `ConsumeExactDispatchContext`, `CommandDigest`) |
| Required request, decision, and `grant-used` audit hook | `internal/brokercore/audit.go` (`StoreAudit`) |
| Host approval CLI, per-resource GitHub `--for`, and removed `--add`/`--remember` refusals | `internal/cli/approve.go`, `internal/cli/approvegithub.go` |
| End-to-end production-path tests (real front, daemon subprocess, host CLI, fake `gh`) | `internal/cli/ghbrokerapproval_test.go` |

**Reads with:** [`boundary-broker.md`](../design/boundary-broker.md) (broker policy authority,
especially [BB-D77](../design/boundary-broker.md#BB-D77),
[BB-D98](../design/boundary-broker.md#BB-D98), and
[BB-D99](../design/boundary-broker.md#BB-D99)),
[`github-write-scopes.md`](../design/github-write-scopes.md) (per-resource write cells and
working-set rules), [`git-broker.md`](git-broker.md) (sibling broker on the same `brokercore` and
`brokerstore`), [`host-run-mailbox.md`](host-run-mailbox.md#HX-D48) (why writes no longer offer a
pasted `yolo host-run` line), and the user guides
[GitHub Without a Token in the Jail](../../userguide/guides/github.md) and
[Approving What the Agent Asks For](../../userguide/guides/approvals.md).

**Graduation record.** This page is the graduated reference. Commit `26f03353d` moved it here,
removed the superseded `docs/design/github-write-approval.md`,
`docs/design/github-write-approval-plan.md`, `docs/research/github-write-approval.md`, and
`docs/research/github-write-approval-qa.md`, and pointed every inbound link and the repository
roadmap ([`docs/plans/roadmap.md`](../plans/roadmap.md); this repository has no
`docs/tillr/roadmap.md`) at this page. No graduation step remains. Later commits changed files in
`covers:` after `2dafa5009`. On 2026-12-20 the design seat confirmed that every symbol in the
component table and every test named in [GWA-D1](#GWA-D1) still exists at `d4170e8d1`. It did not
re-check the behavior described here, so the `verified` stamp stays at `2dafa5009`. The owed work
is a system-doc re-verification against those later commits, not another graduation.

---

## Actors and trust boundary

- **Jail caller:** `ghbroker.Forward` sends the invocation's argv, origin repository, and stdin
  bytes through the published, authenticated host-service front. Its transport token reaches only
  the broker; the jail sends no GitHub credential, store path, or approval decision.
- **Host broker:** `ghbroker.Main` binds the launch's scope file (`BindAuthority`), parses and
  canonicalizes the command, resolves target repositories, and applies repository-scope and
  command-specific credential, header, and host-file refusals before any grant lookup or request
  filing.
- **Request store:** `brokerstore.Store` persists requests, exact grants, and working-set entries
  under a host-only source lock. `brokerstore.CommandDigest` hashes canonical argv, resolved
  repository, and the SHA-256 of the exact stdin bytes (including empty stdin).
- **Host approver:** `yolo approve` on the host is the only decision surface. A configured
  `on_request` hook (`brokercore.StartOnRequest`) is an optional trusted host command that may
  notify or invoke host `yolo approve`; its stdout, stderr, or exit status alone is never consent.
  Without a hook, the broker background log and manual `yolo approve` / `--watch --json` remain
  available.
- **Host executor:** the isolated host `gh` runner (`internal/ghbroker/runner.go`) runs only
  broker-canonical argv and captured stdin bytes from an empty broker-owned directory, outside
  agent-writable workspace/home trees, with a reduced environment and placement guard.

---

## Launch-holder identity

Every connection arriving through the host service front carries a host-asserted **crossing
identity**: the base name of the directory in which the launch published its endpoint
(`yolo-host-services-<hash>` for a container backend, or `yolo-host-services-<hash>-<suffix>` for
a macos-user or `yolo host` session). The request store, `Authority.Revalidate`, standing checks,
status/wait lookups, and end-of-lifetime cleanup all compare against the launch's short hash
(`paths.JailShortHash` of the container named in the bound scope file).

`Broker.holder` (`ghbroker.launchHolder`) maps a crossing identity to the launch's short hash only
when it names one of this launch's own endpoint directories; any other crossing identity is
returned unchanged so a connection through another launch's endpoint can neither file, read, nor
spend requests for this launch ([GWA-D1](#GWA-D1)). The audit log keeps the crossing identity for
attribution.

---

## Request lifecycle and exact-grant binding

1. **Classification and standing-write refusal.** `Authority.Classify` re-reads the live launch
   scope and host permission sets on every call. Under legacy sets, `read-only` is standing and
   `read-write` is windowed. If user config marks `read-write` as `standing` under
   `allow.github.sets`, `Authority.Classify` refuses the write before request filing or dispatch
   and names `allow.github.sets` / `yolo config unset allow.github.sets --user` as the repair step.
   Ordinary standing reads keep their normal path.
2. **Pre-filing evaluation and covered writes.** `windowWithScope` evaluates whether an existing
   working-set entry or write scope already covers the write. If not, it builds a
   `brokerstore.Request` carrying the launch holder, workspace, canonical argv, resolved
   repository, stdin SHA-256, and `CommandDigest`.
3. **Atomic spend-or-file.** `Broker.windowWithScope` calls `Store.SpendExactOrFileContext` under
   the shared store lock. If a live exact Allow-once grant already covers the command digest and
   passes `exactGrantGate` (same workspace, live parent revalidation under the current launch
   holder, and live invocation revalidation), the store durably spends the one use, writes the
   required `grant-used` audit record, and dispatches the host `gh` before releasing the lock.
   Otherwise the same transaction joins an identical pending request or files a new one with its
   required `request` audit record.
4. **Host delivery.** `newBroker` installs `&logRequestDelivery{log: log}` as `Broker.delivery`.
   Its `Ready()` check requires the real host broker log; when a request is filed, it writes the
   request ID and the `yolo approve <id>` next step without logging workspace paths, repository
   names, stdin bytes, or credentials. `brokercore.StartOnRequest` runs any configured `on_request`
   host command independently.
5. **Host decision.** On the host:
   - `yolo approve <id>` records an exact **Allow once** grant: workspace-held, digest-bound, one
     use, 15-minute expiry, surviving broker and jail restarts ([BB-D77](../design/boundary-broker.md#BB-D77),
     [BB-D99](../design/boundary-broker.md#BB-D99)).
   - `yolo approve <id> --for <duration>` records a per-resource timed working-set entry (`w-<id>`)
     through `approveGitHubPerResource` (`internal/cli/approvegithub.go`); `--for session` is
     refused because no GitHub grant is session-scoped.
   - `yolo approve <id> --deny` refuses the request; denial never dispatches.
   - `yolo approve <id> --add` and `--remember` are refused by `refuseRemovedApproveFlag`
     ([`github-write-scopes.md` OQ-GW2](../design/github-write-scopes.md#OQ-GW2)).
6. **Post-answer spend and dispatch.** Within the bounded wait window, an allowed request gets a
   fresh 30-second execution budget and calls `Store.ConsumeExactDispatchContext` (or
   `coveredWrite` when answered with `--for <duration>`). If the wait window expires while still
   pending, the broker returns pending status and never wakes the agent or retries automatically;
   the agent may reissue the exact command later and spend an approved grant on that retry.

### Exact-grant selector and legacy set-wide rows

`Store.ConsumeExactDispatchContext` and `Store.SpendExactOrFileContext` are opt-in exact-grant
selectors on `brokerstore.Store`:

- A grant matches only when its `CommandDigest` is non-empty, equals the invocation's digest, and
  matches its approved parent request's digest, set, and workspace.
- Legacy persisted set-wide GitHub grants (identifiable by an empty `CommandDigest`) remain
  listable and revocable in `yolo approve`, but never authorize a GitHub write.
- Other broker sources retain the shared store's default selector semantics where intended.
- Existing exact-grant rows are not rewritten or clamped across restarts; a live unspent exact
  grant authorizes one exact retry after a broker or jail restart as long as current authority and
  repository scope still admit both parent and invocation.

---

## Refusals, outcomes, and audit

| Situation | Broker behavior |
| :--- | :--- |
| Request filed, no answer yet | Nothing executes. Bounded wait returns pending status naming `yolo approve <id>` (and `--watch --json` / `yolo wait`); no automatic retry. |
| Denied, expired, revoked, or out of scope | Nothing executes. Reports the state and the host action needed for fresh consent. |
| Missing delivery, filing failure, or required audit failure | Fails closed; no dispatch occurs. A spent grant use is never refunded, even if post-spend execution or caller delivery fails. |
| Concurrent callers for the same exact action | The shared store transaction lets at most one contender spend the single use; losing contenders cannot execute without fresh approval. |
| Caller cancels after a spent dispatch starts | The spent use is not refunded and the command is never retried. `ServeContext` writes the terminal `call` audit event under a separate 250 ms cancellation-detached context with `outcome: "canceled"`, exit/request/grant/command/stdin digests, and a warning to inspect the effect before any retry. |
| `allow.github.sets` marks `read-write` standing | Refused before filing or dispatch, naming `allow.github.sets` and `yolo config unset allow.github.sets --user`; standing reads stay available. |
| Legacy empty-digest GitHub grant on disk | Never matches an exact write; stays inspectable and revocable. |

`brokercore.StoreAudit` records `request`, `decision`, and `grant-used` events under the shared
store transaction before commit, carrying canonical argv, resolved repository, `CommandDigest`,
`StdinDigest` (SHA-256 only, never raw stdin bytes), request ID, grant ID, and outcome. Live
`yolo approve --watch` and hook `YOLO_REQUEST_SUMMARY` carry full command and stdin digests in a
bounded suffix while redacting body and header values.

---

## Security invariants retained

- No GitHub credential or approval interface crosses into a jail; all authority-bearing store
  operations stay host-side.
- Classifier refusals for credential-printing calls, unsafe headers, host-file positionals, and
  out-of-scope targets run before grant lookup and cannot be answered around.
- Mutating argv, target repository, or stdin bytes changes `CommandDigest` and cannot spend
  another action's Allow-once grant.
- The host `gh` runner stays outside agent-writable workspace/home trees and uses no jail-selected
  executable or environment.

---

## Unverified outside local tests

Automated tests use a fake host `gh` and run in local unit/subprocess harnesses (plus historical
nested rootful Podman runs). The following remain unverified:

- **Rootless Podman** host-loopback reachability and ID-mapped launch paths.
- **Native macOS** (`seatbelt-self`, `seatbelt-yolo-account`, Apple Container, Podman Machine).
- **Live GitHub API** calls using real host `gh` credentials.

---

## Why it's this way

| ID | Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="GWA-D1"></a>GWA-D1 | **Implementation decision: a request's holder is the broker's own launch, never the connection's crossing identity.** The holder that a request is filed under, and that `Authority.Revalidate`, the standing check, status, wait, and end-of-lifetime refusal compare, is `paths.JailShortHash` of the container named in the scope file the broker bound. The crossing identity is the jail name the host front writes into each connection's preamble: the base name of the directory the launch published its endpoint in (`yolo-host-services-<hash>` for a container backend, `yolo-host-services-<hash>-<suffix>` for a macos-user or `yolo host` session), never the bare hash. It only gates the mapping: a crossing identity naming one of this launch's endpoint directories maps to the launch's holder, and any other value is kept unchanged, so a connection through another launch's endpoint files, reads, and spends nothing for this one. The audit line keeps the crossing identity. **The bug this fixed:** before it, the broker filed requests under the crossing identity, so in production every windowed write failed with "request holder is not this live host launch" and the standing branch failed with "standing holder mismatch". | 2026-10-29 | [Launch-holder identity](#launch-holder-identity) | built: `ghbroker.launchHolder`, pinned by `TestWindowThroughRealForwarderHandlerAndStatus` and `TestAnotherLaunchsEndpointFilesAndSpendsNothing` |
