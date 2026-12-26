---
title: "Scoped broker policy"
status: accepted
stage: CURRENT
verified: 2026-12-20
verified_commit: 81367a706
covers:
  - internal/brokerpolicy/
  - internal/brokerscope/
  - internal/brokerstore/
  - internal/callbroker/
  - internal/callbrokerinput/
  - internal/gitbroker/fetchpolicy.go
  - internal/ghbroker/factpolicy.go
tags: [brokers, policy, approvals, scopes, aws, git, github, circleci, routing]
summary: "Shared allow / ask / deny policy, declaration-owned resource scopes, approval binding, lifecycle parity, and host execution routing across operation brokers."
---

# Scoped broker policy

**Status:** Verified 2026-12-20 against `81367a706`. MEASURED: Go unit suites across policy, config, store, call-broker, Git, and GitHub packages; four-source lifecycle conformance tests; and fake-executable Linux Podman integration (`integration/scoped_broker_policy_test.go`). UNMEASURED: native macOS execution, rootless-only container paths, and live provider accounts or credentials.

Every operation broker (`git`, `github`, `aws`, `circleci`, and any `[call_broker]` pack) classifies an agent call into typed read and write operations on resources and decides each operation as `run`, `ask`, or `refuse` from two independent layers: the host user's ceiling and the gate-approved workspace ask. The stricter layer governs, unconfigured access stays refused, and every broker shares one request store, digest model, notification hook, hold window, and timeout lifecycle. All core policy, declaration, store, runtime, native adapter, and inspection layers are implemented; the one unactivated seam is the production generic call-broker launch producer (`internal/cli/run`), which still emits `yolo.call-broker-launch/2` rather than `yolo.call-broker-launch/3` live snapshots ([Lifecycle, snapshots, and routing](lifecycle-and-routing.md#unactivated-production-producer)).

## Reading map

| Question | Owner |
| :--- | :--- |
| How are rules written, matched to resources, ordered with `never`, and combined across layers? | [Policy model and scope matching](policy-and-scopes.md) |
| How do calls resolve, how are provider facts and candidates bounded, and how are digests and timed caps computed? | [Approvals, facts, and timed caps](approvals-and-facts.md) |
| What are the shared lifecycle budgets, live policy snapshot mechanics, declaration gate rules, and host execution routes? | [Lifecycle, snapshots, and routing](lifecycle-and-routing.md) |
| How do `git`, `github`, `aws`, and `circleci` adapt the contract, and what do `yolo check`, `config why`, and `approve` report? | [Per-source adapters and inspection](sources-and-inspection.md) |

Related references: [pack brokers](../pack-brokers.md) (generic extension point), [the Git broker](../git-broker.md) (native Git transport and push policy), [GitHub write approval](../github-write-approval.md) (GitHub exact-approval foundation), [AWS operation broker](../aws-operation-broker/README.md) (AWS grammar and execution), [live config apply](../live-config-apply.md) (host apply pipeline), and [access introspection](../access-introspection.md) (`yolo access` predictions).

## Vocabulary

| Term | Meaning and exclusion |
| :--- | :--- |
| **Operation broker** | A host daemon that classifies agent calls into operations on resources and decides each one (`git`, `github`, `aws`, `circleci`). Not a credential-sharing or valued-grant bridge. |
| **Root** | A resource approved for the workspace at the config-change gate. Admits operations; grants no read or write authority. |
| **Default root** | A user `[scopes.<alias>]` read scope (`allow.always = ["read"]`) whose resource matches the pack's `root_patterns`. Admits reads only, never writes; a workspace root for the same resource suppresses it. Needs no gate approval; not a grant. Active declarations still need [SBP-D26](#SBP-D26) approval. |
| **Cell** | One named operation kind (`read` or `write`) declared by a source. A cell is never named literal `read`. |
| **Scope** | A resource string a rule or route targets, matched by the source's declaration; the **source scope** covers every admitted resource of that source. Never admits a resource. |
| **Scope nesting** | Declaration-owned matching mode (`exact` byte identity or `segment` separator-delimited prefix under declared anchors). Not URI normalization, globs, or admission. |
| **Anchor** | A declared literal prefix under which every `segment`-mode scope starts; the anchor alone is valid. Not an approved root. |
| **Implicit read** | The derived unnamed read for a generic declaration with zero read cells and a `read` grant kind; adds nothing to the declaration hash. |
| **Read word** | A native manifest's declared read capability (`fetch` for `git`), unified with literal `read` as one internal token. Not a write capability or new CLI verb. |
| **Ceiling** | Host user config (`always`, `on_request`, `never`) bounding what any workspace may hold. Workspace files cannot write it. |
| **Ask** | Gate-approved workspace request (`true`, `"ask"`, `false`, or absent). Raw workspace edits carry no live authority. |
| **On-switch** | Legacy behavior where a missing source-scope `read` grant refused every call, writes included; retired only after a marked gate approval. |
| **Candidate cells** | Finite set of write cells an operation may resolve to when a required provider fact is withheld. Never authorizes a refused candidate. |
| **Exact / timed answer** | One-use digest-bound approval (`Allow once`) vs. duration-bounded approval (`--for`) on a cell, full resource chain, and execution context. |
| **Timed limit** | Smallest cap across every entry a timed answer would write; answers above it are refused, never shortened. |
| **Execution context / route** | Host-only environment override declared by the pack (`[contexts.<name>]`) selected by a host-only scope mapping (`context = "<name>"`). Not permission or verified IAM identity. |

## Execution spine

```mermaid
flowchart LR
    J["Jail call"] --> F["Authenticated front"]
    F --> C["Pure classifier (/1 or /2)"]
    C --> A["Root admission check"]
    A --> P["Pure policy + route selection"]
    P -->|refuse| J
    P -->|run| X["Pinned host executor"]
    P -->|ask| S["brokerstore + hook + 30s hold"]
    S -->|answered| R["Revalidate + spend under lock"]
    R --> X
    S -->|timeout / deny| J
    X --> J
```

The classifier never receives rules, context field values, credentials, or host environment values. Admission always runs before policy, and every effect boundary re-reads fresh host user config and live scope state under the source lock.

## What this policy does not cover

- **Non-operation services:** `aws-auth` (SDK credential minting — stays an independent boundary), sign-in/OAuth brokers (`mcp-auth-broker`, `claude-oauth-broker`, `openai-auth-broker`), valued-grant bridges (`journal`, `macos-log`, `host-processes`, `serial`, `audio`), and protocol adapters (`cgroup-delegate`, `wire-bridge`).
- **Second approval machinery:** `internal/brokerstore`, `yolo approve`, `approvalwait.Wait`, desktop notifications, and the read-only browser queue remain the sole approval surface; `--add` and `--remember` stay refused.
- **Account or IAM verification:** Host profile names are trusted host-config selectors; no STS/IAM lookup or automatic IAM/credential mutation occurs.
- **Workspace-authored routing:** Contexts and routes are host-user-only and never writable from workspace config or selectable by the agent.

## Where the code lives

| Responsibility | Package and anchors |
| :--- | :--- |
| Pure scope matching, specificity, `never`, layer combination, table selector | `internal/brokerpolicy` (`ScopeMatcher`, `Policy`, `Decide`, `SelectWriteTable`) |
| Manifest schema for read cells, scope nesting, context blocks, `read_max_for` | `internal/loopholedecl` (`CallBroker`, `CallBrokerScope`, `CallBrokerContext`, `Brokered`) |
| TOML parsing, validation, provenance, live ceilings, inspection views | `internal/config` (`ScopedBrokerScope`, `BrokerExecutionContext`, `CallBrokerCurrentCeiling`, `InspectScopedPolicy`) |
| Request records, operation digests, timed caps, context identity, source locks | `internal/brokerstore` (`Store`, `CallRead`, `CallWrite`, `ContextIdentity`, `OperationEntries`) |
| Scope files, immutable policy snapshots, daemon consumer proof | `internal/brokerscope` (`File`, `PolicySnapshot`, `SnapshotConsumer`, `ReplacePolicyContext`) |
| Launch inputs (`/2` active, `/3` validated) and atomic snapshot apply | `internal/callbrokerinput` (`Launch`, `SnapshotLaunchVersion`), `internal/cli/run` (`selectedCallBrokerLaunchInput`, `applySnapshotScope`) |
| Generic CLI/HTTP daemon, `/1`→`/2` negotiation, hold, contexts, placement | `internal/callbroker` (`Main`, `CLIHandler`, `decideBundle`, `routedContextFor`, `snapshotPolicy`) |
| Native Git fetch policy and skill-import access fence | `internal/gitbroker` (`fetchWait`, `FetchImport`), `internal/skillimports` |
| Native GitHub repository read mediation and bounded fact reads | `internal/ghbroker` (`factpolicy.go`, `cells.go`, `window.go`, `handover.go`) |
| Inspection, approval summaries, and change-timing classification | `internal/cli` (`ApprovalAuthority`, `configwhy.go`), `internal/cli/check` (`reportScopedPolicy`), `internal/changetiming` |

## Why it's this way

| ID | Constraint |
| :--- | :--- |
| OQ-SBP1 | **Owner ruling:** An explicit read refusal on a Git remote withholds host credentials only and never blocks anonymous public HTTPS fetch or import. Applies exclusively to Git HTTPS fetch/import — never writes, SSH, `gh`, `aws`, or any other source. |
| <a id="SBP-D1"></a>SBP-D1 | Selecting a pack or approving a root grants zero execution authority; unconfigured operations stay refused. |
| <a id="SBP-D3"></a>SBP-D3 | **Owner ruling:** Scoped reads apply universally across operation brokers, superseding write-only scope restrictions (`GW-D8`, `GW-D80` read bound). Existing broad grants keep their meaning; nothing becomes ask-by-default. |
| <a id="SBP-D8"></a>SBP-D8 | Read and write rules never imply each other; read-only under a broader write allowance requires an explicit ceiling `never` on the write tables. |
| <a id="SBP-D10"></a>SBP-D10 | Reads and context identities enter exact digests and timed keys only when present/non-default, keeping legacy write-only digests and stored answers valid. |
| <a id="SBP-D11"></a>SBP-D11 | Provider fact reads are policy-governed reads capped at four per call; no exact or timed approval may let an unresolved refused candidate run. |
| <a id="SBP-D12"></a>SBP-D12 | Context identity hashes declared nonsecret facts only (never reading host profile contents); a broken matched route fails closed and never falls back to the default environment. |
| <a id="SBP-D13"></a>SBP-D13 | Unspent exact answers belong to the workspace and survive broker relaunch via temporary holder rebinding; pending requests of ended launches close on shutdown and cannot be approved. |
| <a id="SBP-D22"></a>SBP-D22 | One working-set table selector (`SelectWriteTable`) serves prediction, filing, approval, late coverage, and spend on live non-`call:` entries under the source lock. |
| <a id="SBP-D26"></a>SBP-D26 | A declaration without approved or requested roots is inactive: it raises no scope prompt and starts no pack code. Active declaration changes get their own gate prompt and refuse until approved. |
| <a id="SBP-D31"></a>SBP-D31 | Within one ceiling scope without a covering `never` token, baseline list resolution stands (`always` beats `on_request`, including broad `always` beside cell `on_request`). `never` exists only on operation-broker tables. |
| <a id="SBP-D35"></a>SBP-D35 | Live apply requires daemon-authored proof (`SnapshotConsumer`) before applying changed asks; without it, changed asks modify nothing for that source and exit nonzero naming the jail. |
| <a id="SBP-D37"></a>SBP-D37 | Generic classification always starts on `/1` and upgrades once to `/2` only after an explicit advertisement for typed reads or withheld lookups, with no remembered capability across calls. |
