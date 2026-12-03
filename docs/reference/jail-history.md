---
title: "Workspace event record, launch id, and yolo history"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: 22073904f
covers:
  - internal/jailhistory/
  - internal/cli/history.go
  - internal/cli/history_test.go
  - internal/approvalwait/record.go
  - internal/approvalwait/wait.go
  - internal/approvalwait/history.go
  - internal/brokerstore/record.go
  - internal/brokerstore/store.go
  - internal/brokerhook/brokerhook.go
  - internal/ghbroker/daemon.go
  - internal/gitbroker/broker.go
  - internal/config/brokeredskipped.go
  - internal/cli/run/launchrecord.go
  - internal/cli/run/packtree.go
  - internal/cli/run/preflight.go
  - internal/cli/run/liveapply.go
  - internal/cli/run/keeper.go
  - internal/entrypoint/bootlog.go
  - internal/entrypoint/reachability.go
  - internal/hostrun/host.go
  - internal/hostrun/wait.go
  - internal/jailcontent/builtinskills/explaining-what-happened/SKILL.md
  - internal/jailcontent/mechanicsrender.go
tags: [reference, diagnostics, observability, approvals, broker, config, launch, skills, agent-briefings, happy-path]
summary: "How yolo records per-workspace lifecycle decisions into <workspace>/.yolo/events.jsonl under a unified YOLO_LAUNCH_ID, how `yolo history` reads that record from inside a jail or on the host (checking request facts against the host store there), and how the built-in `explaining-what-happened` skill teaches agents to read it before guessing."
---

# Workspace event record, launch id, and `yolo history`

**Status:** Verified 2026-12-03 against `22073904f`. Graduated from `docs/design/jail-history.md`
(Slices 1–6 built and unit-tested, `JH-D1`–`JH-D21`). **UNMEASURED:** end-to-end multi-launch
incident flow in a live jail and live agent transcript observation for `explaining-what-happened`
([Unmeasured](#unmeasured)).

Every lifecycle yolo runs across the host↔jail boundary — launches, boots, config gates and skips,
broker requests and calls, host-run commands, waiters, and daemons — appends one structured event
to a per-workspace JSONL file, `<workspace>/.yolo/events.jsonl`, at the moment it decides. A
unified **launch id** (`YOLO_LAUNCH_ID`) ties the host's and the jail's halves of one launch
together across events and free-text logs. The verb **`yolo history`** reads the record from either
side of the boundary and ends in a next-step line, and the built-in **`explaining-what-happened`**
skill tells agents to read it before guessing or saying they cannot tell.

**Terms:**

- **Lifecycle** — one sequence yolo takes from start to end across the host↔jail boundary with
  decisions along the way: a launch, boot, config gate/apply, broker request, brokered call,
  host-run command, waiter, or daemon.
- **Event** — one decision or outcome in a lifecycle as a single JSON line: when, which launch,
  which side (`host` or `jail`), which kind, which subject, what was decided, and (when actionable)
  the next step. Not a free-text log line and not a timing span.
- **Workspace event record** — `<workspace>/.yolo/events.jsonl` (with one archive,
  `<workspace>/.yolo/events.jsonl.1`), written by deciders on both sides under a confined
  trim-and-append lock ([JH-D18](#JH-D18), designer decision reversible by the owner).
- **Launch id** — `L-<UTC compact>-<jail short hash>`, minted once per launch before any guard can
  refuse, carried by every event, log header, broker scope file, and container/guest environment of
  that launch (`YOLO_LAUNCH_ID`). Distinct from the broker scope's per-source `LaunchID`
  (`internal/brokerscope`, drawn once per brokered pack), from `YOLO_SESSION_ID` (per attached
  session), and from the container name (per workspace).
- **Requested, allowed, applied, taken** — four states of one capability. *Requested*: the
  project's config asks for it (`yolo request`). *Allowed*: the user's config permits that kind,
  always or on request (`yolo allow`, the **ceiling**). *Applied*: a human approved the project's
  asks at a config gate (`yolo config apply` or the launch's y/N prompt). *Taken*: the running
  jail's services hold it now. A relaunch moves nothing from *requested* to *allowed*: only
  `yolo allow` on the host writes the ceiling.

**Reads with:** [`diagnostics-past-the-boundary.md`](diagnostics-past-the-boundary.md)
(the jail-side *failure* diagnostic tier this sits beside and does not replace),
[`boundary-broker.md`](../design/boundary-broker.md) (the host-only broker audit log and request
store), [`live-config-apply.md`](live-config-apply.md) (what `yolo config apply`
compares), [`report-tiers.md`](report-tiers.md) (why no launch terminal line is added or gated),
[`happy-path-principle.md`](happy-path-principle.md) (every stop names the next step),
[`misguided-agent-principle.md`](misguided-agent-principle.md) (the threat bar for a jail-writable
record).

| Part | Lives in |
| :--- | :--- |
| Event schema, closed catalogue, bounded marshal, confined append/read, launch-id format | `internal/jailhistory` (`jailhistory.go`) |
| `yolo history` verb, subjects, host-store contradiction check, log-range pointer | `internal/cli` (`history.go`, routed before front door in `cli.go`) |
| Approvals twin fields (`answer`, `via`, `jail`, `launch`, `hook`, `spent_at`, `reason`, `until`), `yolo wait` footer, `yolo history requests` / `r-<id>` | `internal/approvalwait` (`record.go`, `wait.go`, `history.go`) |
| Request/hook/spend/end event emission and twin publishing | `internal/brokerstore` (`store.go`, `record.go`), `internal/brokerhook` (`brokerhook.go`), `internal/cli` (`approve.go`) |
| Broker per-call log lines and `call.*` events (writes, refusals, approvals only) | `internal/ghbroker` (`daemon.go`), `internal/gitbroker` (`broker.go`) |
| Launch id minting, `launch.*` / `jail.ended` events, live launch-id record for attaches | `internal/cli/run` (`launchrecord.go`, `packtree.go`, `keeper.go`, `launchlog.go`, `assemble.go`), `internal/paths` (`packtree.go`), `internal/macosuser` |
| Config gate, skip, apply, request, and allow events | `internal/config` (`brokeredskipped.go`), `internal/cli/run` (`preflight.go`, `liveapply.go`), `internal/cli` (`request.go`, `allow.go`) |
| Boot and reachability events, `bootLogFacts` | `internal/entrypoint` (`bootlog.go`, `reachability.go`) |
| Host-run and daemon events | `internal/hostrun` (`host.go`, `wait.go`), `internal/cli/run` (`hostdaemonsupervise.go`, `loopholesruntime.go`) |
| `explaining-what-happened` built-in skill, briefing sentence, cross-links | `internal/jailcontent` (`builtinskills/explaining-what-happened/SKILL.md`, `mechanicsrender.go`, `briefing.go`, `builtinskills/diagnosing-the-jail/SKILL.md`) |

---

## Non-goals

- **Not a failure diagnostic.** "Why did the boot refuse" belongs to `boot.log`, the refusal boot
  snapshot, and `yolo-jaild.log` ([`diagnostics-past-the-boundary.md`](diagnostics-past-the-boundary.md)).
  The event record carries *decisions and outcomes*, not state dumps at failure.
- **Not a mount of any host-only store.** The brokers' audit log (`~/.local/share/yolo-jail/broker/audit.jsonl`),
  request store, and grants stay host-only ([BB-D15](../design/boundary-broker.md#BB-D15)). What
  the jail learns, it learns from redacted events the host writes toward the workspace.
- **Not a change to the launch terminal stream.** No launch line is added, removed, or gated
  ([`OQ-RO3`](report-tiers.md#why-its-this-way)).
- **Not a replacement for free-text logs.** `launch.log`, `boot.log`, and daemon logs remain the
  complete tee. The record is an index of decisions; `yolo history` points at a log line range for
  the rest.
- **Not a trust source.** Nothing in yolo reads the event record to make a decision ([JH-D2](#JH-D2)).

## The workspace event record

One append-only JSONL file per workspace, `<workspace>/.yolo/events.jsonl` (archive
`<workspace>/.yolo/events.jsonl.1`, [JH-D18](#JH-D18)). Every decider appends one event at the
moment it decides, beside what it already prints or logs ([JM-P2](jail-mechanics-skill.md#JM-P2)).
There is no collector daemon and no log parser.

### Event shape

| Field | Always | Meaning |
| :--- | :---: | :--- |
| `t` | yes | RFC 3339 UTC with milliseconds (`2006-01-02T15:04:05.000Z`), the writer's clock |
| `launch` | yes | the launch id; `-` (`jailhistory.NoLaunchID`) for events no launch owns (for example, `yolo approve` or `yolo allow` run on the host between launches) |
| `by` | yes | `host` or `jail`: which side's process wrote the event |
| `kind` | yes | `<lifecycle>.<decision>`, validated against `jailhistory.ValidKind` ([Event catalogue](#event-catalogue)) |
| `id` | when applicable | request id (`r-...`), host-run id, launch id |
| `source` | broker events | `github`, `git` |
| `command` | request/call events | the approvals twin's redacted display form (`brokerstore.SummaryArgv`), never full argv |
| `answer`, `via`, `authority`, `rc`, `exit`, `elapsed_ms`, `reason`, `capability`, `values`, `invocation`, `version`, `backend`, `joined`, `ended_by`, `service`, `changes`, `live`, `pending_restart`, `key`, `label`, `outcome`, `name`, `pid`, `provider` | per kind | the decision's own fields (`omitempty`) |
| `next` | when actionable | one sentence or command matching what the decider prints ([happy path](happy-path-principle.md)) |
| `truncated` | when set | `true` when the line exceeded 8 KiB and its string/slice fields were trimmed |

### Writer and reader rules

1. **Confined append-only lock.** Writes go through `paths.OpenWorkspaceStateFile` (no symlink
   following beneath `<workspace>/.yolo`) and `logcap.AppendBeneath`, sharing the same
   trim-and-append lock discipline as `receipts.jsonl` so concurrent host and jail writers
   interleave whole lines, never bytes ([JH-D3](#JH-D3)).
2. **Bounded in bytes, not events.** 4 MiB active plus one 4 MiB archive (`logcap.MaxBytes`),
   trimmed at append. A line over 8 KiB (`jailhistory.MaxLineBytes`) has its string and slice
   fields progressively trimmed (and, as a last resort, reduced to core identity fields) with
   `truncated: true` rather than being dropped.
3. **Never fatal, never waited on.** `jailhistory.AppendBestEffort` ignores append failures so an
   event write never aborts or delays the decider.
4. **Per workspace by construction.** The file lives under one workspace's `.yolo` directory; no
   other workspace's events can land in it.
5. **No secrets.** Commands use `brokerstore.SummaryArgv` (redacting `--body`, `-f`, `-H`, etc.);
   stdin, tokens, credential paths, and the user's `on_request` hook command line are never
   recorded ([JH-D4](#JH-D4)).
6. **Degenerate cases.**
   - Missing file (workspace never launched since event recording shipped): `yolo history` prints a
     clear message naming `.yolo/logs/launch.log`, `.yolo/logs/boot.log` (and `.yolo/launch.log` /
     `.yolo/boot.log` for older launches), and `yolo history requests`.
   - Empty since current launch: prints `no events since launch <id>` and `Next: nothing waits on you.`
   - Unreadable line: skipped and counted; reported at the end as `N line(s) unreadable`.
   - Ordering: `jailhistory.Read` reads `.1` then the active file and sorts stably by parsed `t`,
     then file order.

## The launch id

Minted once per launch at `armLaunchRecord` (`internal/cli/run/launchrecord.go`), before any guard
can refuse, in the form `L-<UTC compact>-<jail short hash>` (for example,
`L-20261103T033819Z-ae3a2fd4`, [JH-D5](#JH-D5)). An attach mints its own launch id and records
the running launch's id in `joined`, read from `paths.LiveLaunchIDRecord(cname)` (`.live-launch`
beside `pack-trees/.live`, `internal/paths/packtree.go`).

| Where | How |
| :--- | :--- |
| Every event | the `launch` field |
| `launch.log` | on the `=== yolo launch <time> ===` block header line |
| `launches.log` | `launch=<id>` key on the machine-wide launch line |
| `boot.log` | `YOLO_LAUNCH_ID` entry in `bootLogFacts` (`internal/entrypoint/bootlog.go`) |
| Container and guest environment | `YOLO_LAUNCH_ID` (`paths.LaunchIDEnv`), passed explicitly on container argv (`assemble.go`) and macos-user (`internal/macosuser`), unifying the access-snapshot launch id (`o.accessLaunchID`). It is a fact, not a dial ([JH-D6](#JH-D6)) |
| Broker scope file | launch-id field beside the per-source `LaunchID` (`internal/brokerscope`) |

## `yolo history`

Routed before the front door in `internal/cli/cli.go` (like `yolo wait`) so banners and update
notices never pollute agent-read output ([JH-D7](#JH-D7)). Runs in a jail and on the host.

```
yolo history [-C DIR] [--since DURATION|TIME] [--json] [SUBJECT]

  (none)     this launch's events, oldest first, then a next-step line
  requests   broker requests of this workspace: filed, answered how, spent, refused
  config     requested vs allowed vs applied vs skipped config events
  launches   launches and attaches of this workspace, with rc and end reason
  r-<id>     one request, end to end, with the call events that spent or refused it
  <label>    one host-run line, by label or run id
```

- **Default window:** this launch — events from the newest `launch.started` onward
  (`jailhistory.CurrentLaunchWindow`) for bare `yolo history` and `yolo history config`.
  `--since` (duration like `30m`, `2h`, `7d`, or RFC 3339 timestamp) overrides the window.
- **Output contract:** one line per event (local `HH:MM:SS`, `host`/`jail`, plain-language summary,
  id), ending in a `Next:` line ([JH-D8](#JH-D8)). Bare `yolo history` appends the matching
  `launch.log:<start>-<end>` line range on the header when found. `--json` emits one JSON object
  per line.
- **Host vs jail:** `requests` and `r-<id>` read the approvals twin via `approvalwait.History`
  (and `r-<id>` appends matching `call.*` events from `events.jsonl`). On the host
  (`!config.InJail()`), `yolo history` also loads the workspace's requests from the host broker
  store and marks any `jail`-written `request.*` event that contradicts the store ([JH-D9](#JH-D9)).
- **Coexistence with other verbs:** `yolo wait` keeps answering "what still waits on me";
  `yolo check` validates config and readiness; `yolo audit` stays the host-only, all-workspace
  audit reader; `per_jail_history` stays the pack hook for per-jail shell history ([JH-D17](#JH-D17)).

## Concrete gaps closed alongside the record

- **Bare `yolo wait` footer and `--for`/`--add` listing ([JH-D10](#JH-D10)):** `approvalwait.List`
  keeps omitting answered-and-acted-on (`Used || Lapsed`) requests, and ends with a one-line footer
  counting how many were omitted in the last day and pointing to `yolo history requests`. Requests
  answered `for` or `add` display their window or working-set status without telling the agent to
  retry.
- **Approvals twin fields ([JH-D11](#JH-D11)):** `approvalwait.Record` carries `answer`
  (`once|for|add|remember|deny`), `via` (`on_request|host`, detected in `yolo approve` from
  `YOLO_REQUEST_ID`), `jail`, `launch`, `hook` (`ran|failed|none`), `until`, `spent_at`, `reason`
  (`broker-stopped` on broker shutdown), and `denial_note`, written by `brokerstore.Store.publish`.
- **Broker per-call log lines ([JH-D12](#JH-D12)):** `ghbroker.ServeContext` writes one per-call
  line in `git-broker`'s shape with request id, authority, set, and rc; the transport's
  `jail=… keys=…` line is unchanged.
- **Decider event hooks ([JH-D13](#JH-D13)):** skipped-request warnings
  (`config/brokeredskipped.go` callers), `on_request` hook runs (`brokerhook.Runner`), and waiter
  start/wake/timeout (`approvalwait.Wait`, `hostrun.Wait`) emit events where they already decide.

## Event catalogue

The catalogue is closed: `jailhistory.Append` rejects any kind not in `jailhistory.ValidKind`
([JH-D14](#JH-D14)). Timing spans (`host-perf.log`), diagnostic tier lines (`boot.log`), and plain
brokered reads ([JH-D19](#JH-D19)) are not events.

| Lifecycle | Kinds | Emitted today by |
| :--- | :--- | :--- |
| launch | `launch.started`, `launch.attached`, `launch.refused`, `launch.done`, `jail.ended` | `internal/cli/run/launchrecord.go`, `internal/cli/run/keeper.go` |
| boot | `boot.started`, `boot.ready`, `boot.refused`, `service.unreachable` *(reserved: `service.ready`)* | `internal/entrypoint/bootlog.go`, `internal/entrypoint/reachability.go` |
| config | `config.gate`, `config.applied`, `config.nothing-to-apply`, `config.request-skipped`, `config.requested`, `config.allowed` | `internal/cli/run/preflight.go`, `internal/cli/run/liveapply.go`, `internal/cli/request.go`, `internal/cli/allow.go` |
| request | `request.filed`, `request.hook`, `request.answered`, `request.spent`, `request.lapsed`, `request.expired`, `request.refused` | `internal/brokerstore/store.go`, `internal/brokerstore/record.go` |
| call | `call.ran`, `call.refused` *(reserved: `call.covered`)* — writes, refusals, and approvals only; plain brokered reads stay in host `audit.jsonl` ([JH-D19](#JH-D19), designer decision reversible by the owner) | `internal/ghbroker/daemon.go`, `internal/gitbroker/broker.go` |
| host-run | `hostrun.started`, `hostrun.done`, `hostrun.refused` *(reserved: `hostrun.requested`)* | `internal/hostrun/host.go` |
| wait | `wait.started`, `wait.woke`, `wait.timeout` | `internal/approvalwait/wait.go`, `internal/hostrun/wait.go` |
| daemon | `daemon.started`, `daemon.stopped` *(reserved: `daemon.reused`, `daemon.failed`)* | `internal/cli/run/loopholesruntime.go`, `internal/cli/run/hostdaemonsupervise.go` |
| auth | *(reserved: `auth.refreshed`, `auth.refresh-failed`)* | reserved in `jailhistory.ValidKind` |

## The trust boundary

`<workspace>/.yolo/events.jsonl` is writable from inside the jail ([JH-D18](#JH-D18)), matching
the approvals twin and host-run mailbox under yolo's misguided-agent threat model
([`misguided-agent-principle.md`](misguided-agent-principle.md)):

- **A forged event changes nothing.** Nothing in yolo reads the record to decide anything
  ([JH-D2](#JH-D2)).
- **The host never treats a jail-written line as host authority.** On the host, `yolo history`
  checks `jail`-labeled `request.*` lines against the host broker store and marks contradictions
  with the store's state and answer ([JH-D9](#JH-D9)).
- **Confined host writes.** The host writes under `paths.OpenWorkspaceStateFile` (no symlink
  following at `.yolo` or the file) and never reads the file back to make a decision.
- **Boundary-crossing minimization.** `config.request-skipped` carries only the skip as printed
  (`source`, `capability`, `values`, and the `next` `yolo allow` command) — never the user's
  `allowed_always` or `allowed_on_request` ceiling lists ([JH-D20](#JH-D20), designer decision
  reversible by the owner). Broker `call.*` events are newly written from `SummaryArgv`, never
  copied from `audit.jsonl` (whose `Argv` is unredacted).

## The `explaining-what-happened` built-in skill

Shipped as a third built-in skill beside `configuring-the-jail` and `diagnosing-the-jail`
([JH-D21](#JH-D21), designer decision reversible by the owner), embedded via
`internal/jailcontent/builtinskills/embed.go` and rendered by `RenderBuiltinSkills`
(`internal/jailcontent/mechanicsrender.go`) for both jails and the host notch:

- Triggers on "what happened", "did that work", "how was a request answered", "why did a config
  change take or not", and before saying "I can't tell".
- Teaches the seven-point habit: run `yolo history` first; distinguish requested / allowed /
  applied / taken; remember a relaunch never widens the ceiling; treat spent / `--for` / `--add`
  requests as done; re-run commands refused with `broker-stopped`; re-start orphaned waiters only
  if still pending; and follow log-range pointers to `launch.log`, `boot.log`, and `host-run/`.
- Cross-linked from the briefing's *Running a command on the host* section
  (`internal/jailcontent/briefing.go`), `diagnosing-the-jail`
  ([stale-code section](../../internal/jailcontent/builtinskills/diagnosing-the-jail/SKILL.md#6-my-fix-isnt-taking-effect--youre-running-stale-code)
  and [orphans and logs](../../internal/jailcontent/builtinskills/diagnosing-the-jail/SKILL.md#7-orphans-and-logs)),
  and the `jail-mechanics` index.

## Unmeasured

All six slices are unit-tested (`internal/jailhistory`, `internal/cli/history_test.go`,
`internal/approvalwait`, `internal/brokerstore`, `internal/ghbroker`, `internal/gitbroker`,
`internal/hostrun`, `internal/jailcontent`). Two observations remain unmeasured and are tracked in
[the roadmap](../plans/roadmap.md#waiting-on-a-mac-ci-a-rootless-host-or-an-outside-account):

- **Live multi-launch incident flow:** a real jail launch with a skipped capability, a relaunch,
  an answered-and-spent broker request, and `yolo history` checked from both inside the jail and on
  the host.
- **Agent transcript check:** observing an agent match `explaining-what-happened` and run
  `yolo history` before answering "what happened" (read from a transcript; automated tests never
  start agent sessions).

## Current values

Verified at `22073904f`.

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Event record path | `<workspace>/.yolo/events.jsonl` (archive `.1`) | `internal/jailhistory` (`EventsFileName`, `EventsArchiveName`) |
| File byte cap | 4 MiB active + 4 MiB archive | `internal/logcap` (`MaxBytes`) |
| Per-line cap | 8 KiB (`truncated: true` above cap) | `internal/jailhistory` (`MaxLineBytes`) |
| Launch id env var | `YOLO_LAUNCH_ID` | `internal/paths` (`LaunchIDEnv`) |
| Launch id format | `L-<YYYYMMDDTHHMMSSZ>-<jail short hash>` | `internal/jailhistory` (`NewLaunchID`) |
| Live launch id file (for attaches) | `<pack-trees>/.live-launch` | `internal/paths` (`LiveLaunchIDRecord`) |
| Closed catalogue size | 39 event kinds across 9 lifecycles | `internal/jailhistory` (`validKinds`) |

## Why it's this way

Rulings and decisions kept from the graduated design (`docs/design/jail-history.md`). The ids are
cited from code comments and sibling designs.

| ID | Ruling / Decision |
| :--- | :--- |
| <a id="JH-D1"></a>JH-D1 | One append-only JSONL record per workspace; every decider appends one event at the decision, beside what it already prints; no collector, no daemon, no second pass over logs. |
| <a id="JH-D2"></a>JH-D2 | Nothing in yolo reads the record to make a decision; it is read only to report (`yolo history` and humans). |
| <a id="JH-D3"></a>JH-D3 | Writes share `receipts.jsonl`'s confined trim-and-append lock (`logcap.AppendBeneath`); 4 MiB active plus one archive; a line over 8 KiB is trimmed and marked `truncated`; a failed append costs the event and nothing else. |
| <a id="JH-D4"></a>JH-D4 | Commands in events use the approvals twin's redacted display form (`brokerstore.SummaryArgv`); never full argv, stdin, tokens, credential paths, or the user's hook command line. |
| <a id="JH-D5"></a>JH-D5 | Launch id `L-<UTC compact>-<jail short hash>`, minted once per launch at `armLaunchRecord` before any guard; an attach mints its own and records the launch it joined; unifies `o.accessLaunchID` (`YOLO_LAUNCH_ID`). |
| <a id="JH-D6"></a>JH-D6 | `YOLO_LAUNCH_ID` crosses as an explicit env fact (not a dial) and is stamped on `launch.log`, `launches.log`, `boot.log`, and the broker scope file. |
| <a id="JH-D7"></a>JH-D7 | Dedicated verb `yolo history` (subjects `requests`, `config`, `launches`, `r-<id>`, `<label>`, flags `-C`, `--since`, `--json`), routed before the front door on both host and jail; `yolo wait`, `yolo check`, and `yolo audit` keep their jobs. |
| <a id="JH-D8"></a>JH-D8 | Default window is the current launch (since newest `launch.started`); every output ends in a next-step line; log pointers name the file and line range. |
| <a id="JH-D9"></a>JH-D9 | On the host, `yolo history` checks request facts against the host store, labels jail-written lines `jail`, and marks contradictions with the store's state/answer. |
| <a id="JH-D10"></a>JH-D10 | Bare `yolo wait` keeps its filter and adds a one-line footer naming omitted answered-and-acted-on requests and `yolo history requests`; `--for` and `--add` answers list as not waiting on the agent. |
| <a id="JH-D11"></a>JH-D11 | Approvals twin carries `answer`, `via`, `jail`, `launch`, `hook`, `until`, `spent_at`, `reason`, and `denial_note` from `brokerstore.Store.publish`; `via: on_request` is detected from `YOLO_REQUEST_ID` in `yolo approve`. |
| <a id="JH-D12"></a>JH-D12 | `github-broker` writes a per-call log line in `git-broker`'s shape with request id, authority, set, and rc; the transport's `jail=… keys=…` line is unchanged. |
| <a id="JH-D13"></a>JH-D13 | Skipped-request warnings, `on_request` hook outcomes, and waiter start/wake/timeout emit events from the deciders that already handle them. |
| <a id="JH-D14"></a>JH-D14 | The event catalogue is closed (`jailhistory.ValidKind`); spans, progress, and diagnostic tier lines are not events. |
| <a id="JH-D15"></a>JH-D15 | No launch terminal line is added, removed, or gated; the record is file-only; `yolo wait`'s footer is a verb's output, not the launch stream. |
| <a id="JH-D16"></a>JH-D16 | Slice 1 shipped the approvals twin fields, `yolo wait` footer, and `yolo history requests`/`r-<id>` first; Slices 2–6 completed the launch id, event record, full `yolo history`, broker `call.*` events, and built-in skill. |
| <a id="JH-D17"></a>JH-D17 | The verb is named `history`; the `per_jail_history` pack hook (per-jail shell history files) is unrelated and neither is renamed. |
| <a id="JH-D18"></a><a id="OQ-JH1"></a>**JH-D18 ([OQ-JH1](#OQ-JH1))** | *Designer decision (2026-12-02, reversible by the owner).* Record lives at `<workspace>/.yolo/events.jsonl` (archive `.1`) under the misguided-agent bar, needing no new mount on any backend and letting both sides append through the confined lock. Rejected: host-state `:ro` bind mount + second file. |
| <a id="JH-D19"></a><a id="OQ-JH2"></a>**JH-D19 ([OQ-JH2](#OQ-JH2))** | *Designer decision (2026-12-02, reversible by the owner).* `call.*` events record writes, refusals, and approvals only; plain brokered reads stay in host `audit.jsonl` so the launch, not the 4 MiB byte cap, stays the horizon. Rejected: recording every read or aggregating read counts. |
| <a id="JH-D20"></a><a id="OQ-JH3"></a>**JH-D20 ([OQ-JH3](#OQ-JH3))** | *Designer decision (2026-12-02, reversible by the owner).* `config.request-skipped` carries only the skip as printed (`source`, `capability`, `values`, `next`), never the user's `allowed_always` / `allowed_on_request` ceiling lists. |
| <a id="JH-D21"></a><a id="OQ-JH4"></a>**JH-D21 ([OQ-JH4](#OQ-JH4))** | *Designer decision (2026-12-02, reversible by the owner).* Ship a third built-in skill, `explaining-what-happened`, rendered from `RenderBuiltinSkills`, plus one briefing sentence and cross-links from `diagnosing-the-jail` and `jail-mechanics`. Rejected: folding into `diagnosing-the-jail` or spending rationed briefing budget alone. |
