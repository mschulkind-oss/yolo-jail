---
title: "Approval request history and privacy — what a host view may show, keep, and claim"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: 6671f5379
covers:
  - internal/approvalqueue/supervisor/supervisor.go
  - internal/approvalqueue/model/mask.go
  - internal/approvalqueue/model/reduce.go
  - internal/approvalqueue/model/publish.go
  - internal/approvalqueue/web/app.js
  - internal/brokerstore/watch.go
  - internal/brokerstore/store.go
  - internal/brokerstore/record.go
  - internal/brokeraudit/brokeraudit.go
  - internal/cli/audit.go
  - internal/cli/approve.go
tags: [reference, approvals, history, privacy, audit, queue]
summary: "Past-request data lives in four partial records (host store, audit log, jail-readable approvals twin, and the queue's in-memory observed history). The read-only approval queue reads only the CLI JSON surface (default open-only or opt-in --ended for 7-day store history), masks secret-bearing flag values behind a per-value Show click while keeping digests visible, keeps at most 200 history entries in memory with last-seen detail under the same masking, and makes only bounded completeness claims."
---

# Approval request history and privacy — what a host view may show, keep, and claim

**Status:** Verified 2026-12-03 against `6671f5379`. Observed-only memory history, eviction
counting ([RH-D3](#RH-D3)), pending and last-seen history masking ([RH-D2](#RH-D2),
[RH-D6](#RH-D6)), and opt-in `--ended` history consumption ([BB-D113](../design/boundary-broker.md#BB-D113),
CLI `848810707` and queue `744f0845f`) are built in [`internal/approvalqueue`](../../internal/approvalqueue/).
MEASURED (fixtures only, 2026-11-27, `49f78cc78`): a headless Chromium witness exercised pending
and history Show/Hide, `visibilitychange` re-masking, reload/restart, and `--ended` records
against fake `yolo`. UNMEASURED: the real host store (T1, T2, L4 in
[the umbrella's evidence table](../design/approval-experience/README.md#54-the-read-only-queue-as-built-yolo-approve---web))
and a real headed-browser tab switch remain unverified ([Evidence and unverified checks](#evidence-and-unverified-checks)).
Audit events for grant end, revoke, expiry, and working-set changes remain a separate item in
[`boundary-broker.md`](../design/boundary-broker.md#BB-D113).

No surface yolo has can answer "what happened to every request" for a host user, so the approval
queue states exactly what it saw and since when. It shows a pending request in full because the
viewer is the host user, but a self-updating page is a *push* surface, so it masks secret-bearing
flag values by default behind a per-value click — matching every other push surface yolo owns.

**Reads with:** [`approval-experience/README.md`](../design/approval-experience/README.md) (the
umbrella and its five rules), [`web-request-queue.md`](../design/approval-experience/web-request-queue.md)
(the queue whose history and display this bounds),
[`browser-trust-boundary.md`](../design/approval-experience/browser-trust-boundary.md) (who may
connect; this doc governs what they see), [`boundary-broker.md`](../design/boundary-broker.md)
(the broker store, CLI `--json --ended`, and audit surface), and
[`jail-history.md`](jail-history.md) (the approvals twin and `yolo history`).

---

## Terms

- **Store record**: a request, grant, or working-set entry file under the host's private broker
  directory, one directory per source. The authority
  ([approval-experience rule 1](../design/approval-experience/README.md#31-five-rules-that-bind-every-sibling)).
- **Audit line**: one JSON line in the host's broker audit log, `audit.jsonl` under the same
  directory ([boundary-broker §8](../design/boundary-broker.md#8-audit)). Evidence, not authority.
- **Approvals twin**: the jail-readable copy of each request at
  `<workspace>/.yolo/approvals/<id>.json` ([`jail-history.md`](jail-history.md)'s term).
  A wake hint the jail can edit; never authority.
- **Observed history**: the queue's in-memory list of what its own snapshots and watch events
  showed ([`web-request-queue.md` §4](../design/approval-experience/web-request-queue.md#4-the-reconcile-rule)).
- **Push surface**: one that puts request text in front of a person without that person asking at
  that moment: a toast, the `on_request` hook's environment, the approvals twin an agent reads,
  and a self-updating page. **Pull surface**: one a person runs to read, then reads:
  `yolo approve`, `--json`, `yolo audit`. Not a statement about who may read; both kinds here are
  host-user only, except the twin.
- **Agent text**: any value the jail chose: argv values, titles, refs, ref names, push options,
  API paths. Not agent text: the action, target, and headline yolo builds from its own vocabulary
  ([`internal/brokerstore/about.go`](../../internal/brokerstore/about.go)).
- **Secret-bearing flag**: one of `--body`, `--body-file`, `--field`/`-F`, `--raw-field`/`-f`,
  `--header`/`-H`, `--input`, the exact list
  `summaryArgv` ([`internal/brokerstore/watch.go`](../../internal/brokerstore/watch.go)) redacts.
  Not a claim that other values are secret-free.

---

## Four partial records

Past-request data lives in four places, each partial in a different way:

| Record | Who can read it | Written by | Lasts | Holds | Missing |
| :--- | :--- | :--- | :--- | :--- | :--- |
| Store records | Host user; refused in a jail. `0600` files, `0700` dirs | the store, under its lock | Pruned silently 7 days after a request is decided or a grant or working entry ends ([`store.go`](../../internal/brokerstore/store.go)) | Everything, including answer kind, `via`, `until`, spend, and denial note | On the default CLI, every record not currently open; opt-in `--json --ended` includes records ended within the 7-day window ([The JSON surface](#the-json-surface)) |
| Audit lines | Host user; `yolo audit` refuses in a jail ([`audit.go`](../../internal/cli/audit.go)). `0600`, re-chmodded on each append | each broker and the store's audit hook | Rotated by size: 8 MiB, four archives, about 40 MiB; no age limit ([`brokeraudit.go`](../../internal/brokeraudit/brokeraudit.go)) | request, decision, grant-used, call, and evaluation events | grant end, revoke, expiry, working-set changes; how a request was answered ([The audit log](#the-audit-log)) |
| Approvals twin | The workspace's jails and the host user | the store on each request write ([`record.go`](../../internal/brokerstore/record.go)) | No reaper in `internal/approvalwait` or `internal/prune` | redacted command, state, answer, `via`, `until`, spend, denial note | other workspaces; full argv; grants; it can be edited from the jail |
| Observed history | The queue's authenticated tab | the queue's reducer | the queue process ([RH-D3](#RH-D3)) | what the queue saw since it started (plus 7-day ended records when started with `--ended`) | everything before it started (unless `--ended` is set, and then anything older than 7 days), and anything between two polls |

The store's `Snapshot` ([`internal/brokerstore/watch.go`](../../internal/brokerstore/watch.go))
holds decided requests, ended grants, and ended working entries for those 7 days. Default
`StateView` keeps only what is open; opt-in `StateViewWithEnded` (behind
`yolo approve --json --ended`) includes ended records within that 7-day window along with the
store's horizon note. `yolo history requests` reads the twin, per workspace, and is not a host
authority ([JH-D2](jail-history.md#JH-D2)).

The read-only queue reads only the CLI JSON surface (`yolo approve --json` or `--json --ended`
for snapshots, and `--watch --json` for events): never `yolo audit`, never store files, and never
the approvals twin ([RH-D1](#RH-D1)).

---

## Fields per adapter

### The JSON surface

Default `yolo approve --json` and the `"state"` line of `--watch --json` carry pending requests,
live grants, and live working entries; opt-in `yolo approve --json --ended` adds decided requests,
ended grants, and ended working entries within the store's 7-day retention window, together with
`includes_ended`, `horizon_days`, and `horizon_note`; watch events carry the request or grant
concerned.

| Field (`RequestView`) | git broker | GitHub broker | Pack call broker (CircleCI) | Agent text | Can carry secrets |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `argv` | `git-receive-pack`, then `<old> <new> <ref>` per ref and `push-option=<opt>` | canonical `gh` argv, `--flag=value` form, bodies in full | classifier argv (CLI front) or `["http"]` (HTTP front) | yes, raw: controls and bidi kept, JSON-escaped only ([`watch.go`](../../internal/brokerstore/watch.go)) | **yes** (`--body`, headers, `gh api` fields) |
| `command` | `argv` quoted for reading | same | same | yes; controls shown as escapes, HTML untouched, not redacted | **yes** |
| `title`, `refs` | refs needing approval | title from `--title`, `--subject`, workflow, or API path | absent: no `About` is set ([`decision.go`](../../internal/callbroker/decision.go)) | yes, terminal-safe ([`watch.go`](../../internal/brokerstore/watch.go)) | possible, uncommon |
| `description` | headline plus refs | headline plus title | `a circleci request` | yes, terminal-safe | as title |
| `action`, `target`, `headline` | yolo's words | yolo's words | headline only, generic | no | no |
| `needs_approval` | refs nothing covered | absent | absent | yes, raw | no |
| `repo`, `set` | repository identity, `push` | `owner/repo`, `read-write` | source name in both | no | no |
| `jail`, `workspace` | host-asserted | host-asserted | host-asserted | no | host paths |
| `hook_failure`, `hook_output` | user's hook, terminal-safe | same | same | no (the user's) | whatever the hook prints |
| `answer`, `via`, `until`, `spent_at`, `reason`, `denial_note` | set on decided requests (`--json --ended` and decision events) | same | same | `denial_note` is human-typed; raw in JSON, terminal-safe only when printed | human feedback |
| Grant: `id`, `request`, `coverage`, `uses_left`, `expires`, `ended`, `end_reason`, `state` | identifiers and times only | same | same | no | no |
| Working entry: `resource`, `ended`, `end_reason`, `state` | the full ref, raw; `ended`/`end_reason`/`state` set on `--ended` | `#N` | `call:<cell>` chain | git: yes, raw ([`watch.go`](../../internal/brokerstore/watch.go)) | no |
| Event `summary` | secret-bearing values `[redacted]`, long values elided, capped at 2048 bytes ([`watch.go`](../../internal/brokerstore/watch.go)) | same | same | yes, terminal-safe | redacted |

**Held in the store, on no JSON surface:** lapse, policy ceiling, original argv, resource chains,
HTTP digests, records already pruned after 7 days, and (without `--ended`) ended requests, grants,
and working entries after their event. A watch event's `time` is when the watcher saw the change;
a request's `decided` is the store's time, and for an expiry it is filing time plus one hour.

### The audit log

| Event | git broker | GitHub broker | Pack call broker |
| :--- | :--- | :--- | :--- |
| `request` | full argv, repo, digests, workspace ([`brokercore/audit.go`](../../internal/brokercore/audit.go)) | same | digest, request id, `set: write` only ([`callbroker/audit.go`](../../internal/callbroker/audit.go)) |
| `decision` | as `request`, `outcome` allowed or denied, `grant` (a `w-` id for a `--for` answer) | same | identifiers only, `argv: null` |
| `grant-used` | as `request`, jail = spender, `outcome: spent-before-dispatch` | same | identifiers only |
| `call` | `argv: [git-receive-pack]` only, remote, per-ref old/new/covered-by, exit, bytes, time ([`broker.go`](../../internal/gitbroker/broker.go)) | full argv, reported agent, stdin byte count and SHA-256, exit, `gh` version, redaction count ([`daemon.go`](../../internal/ghbroker/daemon.go)) | outcome, reason, digest |

Every argv in the audit is in full, every value, on every line that carries one. The file header
in [`internal/brokeraudit/brokeraudit.go`](../../internal/brokeraudit/brokeraudit.go) states this.

**The audit records no** grant end, revoke, request expiry, working-set addition or end, or hook
run: the store's only audit calls are request, decision, decision-withdrawn, and grant-used
([`internal/brokerstore/store.go`](../../internal/brokerstore/store.go)), and `Revoke` and `End`
write none. A decision line carries no answer kind, duration, `via`, or note.

### Safe text is terminal-safe, not browser-safe

- `termsafe` ([`internal/termsafe/termsafe.go`](../../internal/termsafe/termsafe.go)) makes
  controls, bidi, and zero-width characters visible for a **terminal**. It leaves `<`, `>`, `&`,
  and quotes alone.
- `argv`, `needs_approval`, and working `resource` are not made terminal-safe at all.
- **No field is length-capped** except the event summary.

The queue therefore renders every field with `textContent` only and visible markers for controls
([`browser-trust-boundary.md` §5](../design/approval-experience/browser-trust-boundary.md#5-browser-hardening-and-safe-rendering)),
covering every field rather than only those yolo labels agent text.

---

## Retention

| What | Where | How long | Trigger |
| :--- | :--- | :--- | :--- |
| Pending request | store | 1 hour, then `expired` ([`store.go`](../../internal/brokerstore/store.go)) | the next transaction, a watch poll included |
| Decided request, ended grant, ended working entry | store | 7 days after decision or end, longer while a live grant or working entry needs the request | any transaction on that source; no event |
| Audit line | host audit log | until 40 MiB of newer lines push it out; forever on an idle machine | each append checks size |
| Twin | workspace `.yolo/approvals` | no deletion found | n/a |
| Observed history | queue memory | the queue process; at most 200 entries | [RH-D3](#RH-D3) |

**The queue persists nothing ([RH-D3](#RH-D3)).** History lives in memory, capped at 200 entries
keyed by request or grant id (`HistoryCap` in
[`internal/approvalqueue/model/reduce.go`](../../internal/approvalqueue/model/reduce.go)); the
oldest entry is evicted first and counted (`Dropped`). The page labels the start, the 200-entry
cap, the watch gaps, and — once an entry is evicted — `"N older entries dropped"` (pinned by
`TestHistoryCountsEvictionsAndPublishesThem` in
[`reduce_test.go`](../../internal/approvalqueue/model/reduce_test.go)). The browser stores no
history either: `sessionStorage` holds the session token alone, and data routes carry `no-store`
([`browser-trust-boundary.md` §8](../design/approval-experience/browser-trust-boundary.md#8-the-read-only-slice-requirements)).

---

## What a read-only view may show

### Masking secret-bearing values

Every push surface yolo owns uses `summaryArgv` (the toast and hook summary, and the twin's
command); only pull surfaces carry full values. A self-updating browser page is a push surface — a
new request paints itself unasked, possibly during a screen share or on an unattended tab, and
secret-bearing writes like `gh secret set NAME --body VALUE` are real brokered asks
([`classify_test.go`](../../internal/ghbroker/classify_test.go)).

Under [RH-D2](#RH-D2) (implemented in
[`internal/approvalqueue/model/mask.go`](../../internal/approvalqueue/model/mask.go) and
[`internal/approvalqueue/web/app.js`](../../internal/approvalqueue/web/app.js)):

- Every field is shown in full **except the value following a secret-bearing flag**, which shows
  as `--body=[hidden: 47 characters, sha256 1a2b3c4d] Show`, modeled on yolo's own elision
  (`…[N chars, sha256 xxxxxxxx]` in [`watch.go`](../../internal/brokerstore/watch.go)) while hiding
  the whole value.
- **Show** reveals that one value in place. Reveal state lives in page memory per request and
  value, and every value re-masks when the page becomes hidden (`visibilitychange`) or reloads.
- **The command digest and stdin digest are always visible**, so the action's identity never
  depends on a click.
- The masked flag list matches `summaryArgv`'s exactly, including joined (`--body=x`) and glued
  (`-Fx`) spellings; [`mask_test.go`](../../internal/approvalqueue/model/mask_test.go) pins the
  two lists together.
- Nothing else is masked: titles, refs, and the rest of argv show in full. The data still reaches
  the page in full; masking defends against eyes, not against the tab's own script.

### Other display rules

| Rule | Why |
| :--- | :--- |
| Every field as text, markers for controls and bidi, agent text labeled under yolo's own fields | [Safe text is terminal-safe, not browser-safe](#safe-text-is-terminal-safe-not-browser-safe); [`browser-trust-boundary.md` §5](../design/approval-experience/browser-trust-boundary.md#5-browser-hardening-and-safe-rendering) |
| Long values wrap in a scrolling box; never truncated | an elided ref is a hidden ref |
| Every request and history entry shows its **workspace** and source | grants are held by workspace ([approval-experience §2.2](../design/approval-experience/README.md#22-authority-facts-every-surface-must-preserve)); one view spans every workspace on the machine |
| `deny-only` sources and `source_status` shown beside the request | the CLI can refuse to allow them (exit 6) |
| A request's history entry keeps the request as last seen and follows the same masking ([RH-D6](#RH-D6)) | a decided request's body is no less secret, and a history line without the command cannot say what was decided |
| No field becomes a link, including repositories and refs | [`browser-trust-boundary.md` §5](../design/approval-experience/browser-trust-boundary.md#5-browser-hardening-and-safe-rendering) |

**Cross-workspace.** `yolo approve --json` lists every workspace's requests, and the host user may
see all of them; workspaces are not a privacy boundary between the host user and themselves. They
are one toward jails: nothing the queue holds is written anywhere a jail can read, matching
[JH-D4](jail-history.md#JH-D4)'s rule for the twin.

---

## Honest completeness claims

Under [RH-D4](#RH-D4), the queue's published text is bounded to what its inputs actually prove:

| The queue may say | Because |
| :--- | :--- |
| "Pending as of HH:MM:SS" | the fetch start of the last good snapshot |
| "Observed since HH:MM:SS (queue start); N older entries dropped" | its own record, and its cap |
| "Past records come from yolo's store: Ended records are retained for 7 days, except that a record a live grant or working-set entry references can be kept longer." | `horizon_note` from an opt-in `--ended` snapshot |
| "Allowed / denied / refused / expired at T" (with the denial note when present) for a request it saw decided or received via `--ended` | the event or `--ended` snapshot, with `decided` from the store; T is the store's time, not the event's |
| "No longer pending; outcome not observed" | a snapshot dropped it with no event |
| "Grant used by jail X; the use was spent before the command ran" | `grant-used` |
| "Grant / working entry ended: used / expired / revoked" | the `end_reason` of a grant event or an `--ended` snapshot |

| The queue must never say | Because |
| :--- | :--- |
| "Complete history", "all requests", "nothing else happened" | four partial records; `--ended` stops at 7 days; watcher gaps are not replayed |
| "Denied" or "expired" from disappearance | pruning and watcher gaps also remove things |
| "Ran", "succeeded", "pushed" from allowed or grant-used | spend happens before dispatch |
| "Revoked by the user" from a working entry leaving without an `--ended` snapshot | working-set changes emit no watch event, and end, expiry, and revoke look alike when an entry vanishes from a default snapshot |
| A denial note, answer kind, or duration that the surface did not carry | default snapshots omit ended records, and the queue never invents answer kind or duration from disappearance |

**Spend before dispatch.** The store marks a use spent and writes the `grant-used` audit line
before the broker runs the command
([approval-experience §2.2](../design/approval-experience/README.md#22-authority-facts-every-surface-must-preserve)).
A command that then fails, or a broker that crashes, has still consumed the use; nothing refunds
it. So "used" means "authorization consumed". Whether the command ran is only in the audit's
`call` line, with its exit code, which the read-only slice does not read; the page says "outcome
of the command not shown here; `yolo audit` on the host has it".

---

## Host history interface and remaining gaps

| Fact a history needs | Store has it | JSON surface (default / `--ended`) | Audit |
| :--- | :--- | :--- | :--- |
| Decided requests after their event | 7 days | default: no; `--ended`: 7 days | `decision` line, no answer kind |
| Answer kind, `--for` duration, `via`, denial note | yes | default: no (events carry them on decision); `--ended`: yes | no |
| Grant ended, and why | 7 days | default: live event only; `--ended`: 7 days | no |
| Revoke, who and when | yes (end reason) | default: live event only; `--ended`: 7 days | no |
| Request expired | yes | default: live event only; `--ended`: 7 days | no |
| Working-set entry added, ended, revoked | 7 days | default: live entries only, no events; `--ended`: 7 days | no |
| Command outcome (exit) | no | no | git and GitHub `call` lines; pack lines have outcome and digest only |

[BB-D113](../design/boundary-broker.md#BB-D113) (ruling [OQ-BB24](../design/boundary-broker.md#OQ-BB24)
on 2026-11-13, delegated by the owner to Fable 5.2) settled the CLI extension in two steps:

1. **Built:** opt-in `yolo approve --json --ended` (`848810707`) and queue `yolo approve --web --ended`
   (`744f0845f`). Additive within schema 1, default output unchanged, carries each ended record's
   workspace, states its 7-day horizon (and that a record a live grant or working-set entry
   references can be kept longer), and relies on ended working-set entries sharing the same 7-day
   retention ([`store.go`](../../internal/brokerstore/store.go)).
2. **Separate pending item in [`boundary-broker.md`](../design/boundary-broker.md#BB-D113):**
   audit events for grant end, revoke, expiry, and working-set changes, plus answer fields on
   `decision`.

**Invariants that hold for the queue under `--ended` (and any future audit view):**

- The queue reads `--ended` through the CLI, never store or audit files ([RH-D1](#RH-D1)).
- Every ended request takes the same masking as pending detail ([RH-D2](#RH-D2), [RH-D6](#RH-D6)).
- Ended records join the observed history under the same 200-entry cap ([RH-D3](#RH-D3)); the
  queue still persists nothing.
- The may-say table widens only by what the surface carries: `"denied, with this note"` and the
  answer kind are sayable within the store's 7 days, and `"complete history"` still never is.
- **One audit log for every workspace:** `audit.jsonl` is one file for the machine, and
  `--workspace` filters by exact path only. Any future host view that reads it must filter to one
  workspace by default, label every line with its workspace, say the log is size-bounded ("the
  oldest line here is from T"), apply the same masking, and never copy lines toward a jail
  ([`jail-history.md`](jail-history.md#the-trust-boundary)).

---

## Privacy notes

- **The denial note reaches the agent, by ruling.** It is copied to the twin
  ([`record.go`](../../internal/brokerstore/record.go)) and printed by `yolo wait` and
  `yolo history` as "Human feedback" ([`wait.go`](../../internal/approvalwait/wait.go),
  [`history.go`](../../internal/approvalwait/history.go)), as
  [OQ-BX5](../design/pack-brokers.md#decision-ledger) rules (2026-11-04). It is stored as typed
  (at most 500 runes, `MaxDenialNoteRunes` in [`store.go`](../../internal/brokerstore/store.go),
  valid UTF-8) and made terminal-safe only when printed. `yolo approve --help` says it is shown as
  feedback but not that the agent reads it; a future queue Deny box must say "the agent will read
  this".
- **The audit is host-private by placement only.** `0600` under the broker directory, which the
  workspace-scope mount fence covers; a user-scope `mounts` entry can still expose it
  ([`browser-trust-boundary.md` §2](../design/approval-experience/browser-trust-boundary.md#2-threat-model)).
- **The twin is never pruned** as far as the code shows, and holds a redacted command, so it is
  low-risk but grows without bound.
- **Host paths** of every workspace appear in `workspace` fields and audit lines; the queue shows
  them to the host user only.

**Known code-vs-text discrepancies (verified at `6671f5379`):**

- `yolo audit --help` says `--json` prints each line "as stored"; [`internal/cli/audit.go`](../../internal/cli/audit.go)
  re-encodes the decoded event, so unknown fields are dropped.
- [`internal/brokeraudit/brokeraudit.go`](../../internal/brokeraudit/brokeraudit.go)'s comment
  says lifetime teardown records `grant-ended`; it does not.

---

## Evidence and unverified checks

**Built source and automated coverage:**

- Last-seen history detail and masking: [`history_detail_test.go`](../../internal/approvalqueue/model/history_detail_test.go)
  covers decided, vanished, late-event, and refreshed cases and that raw `command` is never
  published; [`web_test.go`](../../internal/approvalqueue/web/web_test.go) pins the shared card
  and separate `p:`/`h:` reveal keys.
- Masking list parity: [`mask_test.go`](../../internal/approvalqueue/model/mask_test.go) pins the
  secret-bearing flag list and spellings to `brokerstore.SummaryArgv`.
- In-memory cap, eviction counting, watch gaps, and honest wording:
  [`reduce_test.go`](../../internal/approvalqueue/model/reduce_test.go) and
  [`publish.go`](../../internal/approvalqueue/model/publish.go).
- Opt-in `--ended` snapshot routing, ended-record separation into history, masking, and horizon
  publication: [`ended_test.go`](../../internal/approvalqueue/model/ended_test.go),
  [`queue_ended_test.go`](../../internal/approvalqueue/queue_ended_test.go), and
  [`supervisor_test.go`](../../internal/approvalqueue/supervisor/supervisor_test.go).

**Headless-browser fixture witness (2026-11-27, `49f78cc78`, fixtures only):**

The queue web UI, started with `--ended` and fed by fake `yolo` (`approve-json-populated.json`,
`approve-json-ended.json`), was driven in headless Chromium via Chrome DevTools Protocol.
Reproduce: start
`YOLO_QUEUE_WITNESS_DIR=<dir> YOLO_QUEUE_WITNESS_PORT=8931 go test -count=1 -short=false -run TestServeForBrowserWitness ./internal/approvalqueue`
(writes the link to `<dir>/link` and runs until `<dir>/stop` exists), then open the link.
Observed:

- Pending Show/Hide: `--body` showed as `[hidden: 53 characters, sha256 a292bde4]` with Show;
  Show revealed the raw value and flipped to Hide.
- History Show/Hide: expanding the denied ended request's "as last seen" card showed its body
  masked; Show/Hide worked independently of pending reveal keys.
- Re-masking: dispatching synthetic `visibilitychange` with `document.hidden` true masked every
  revealed value, pending and history (headless Chromium never hides a tab on its own).
- Reload and restart: reload re-masked every value with no secret in `sessionStorage` or
  `localStorage`; queue restart invalidated the old session and masked all entries on the new link.
- Ended records: denied request (with denial note), ended grant, and revoked working entry
  appeared in history with the 7-day horizon sentence and never in pending.

**Unverified:**

- Real-host and desktop-opener checks (T1, T2, and L4 in
  [the umbrella's runtime evidence table](../design/approval-experience/README.md#54-the-read-only-queue-as-built-yolo-approve---web)),
  since the witness above read a fake `yolo`.
- A real tab switch in a headed browser (headless Chromium never hides a tab).

---

## Why it's this way

### Settled decisions

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="RH-D1"></a>RH-D1 | *Designer decision (owner may overturn):* the read-only queue reads only `yolo approve --json` (or `--json --ended`) and `--watch --json`; no audit, store, or twin | 2026-11-09 | [Four partial records](#four-partial-records) | Yes: [`supervisor.go`](../../internal/approvalqueue/supervisor/supervisor.go) |
| <a id="RH-D2"></a>RH-D2 | *Designer adjustment to the lead's ruling (owner may overturn):* pending and last-seen history requests in full, except values after `summaryArgv`'s flags, masked with length and hash and revealed per value by click; digests always visible; re-mask when hidden | 2026-11-09 | [Masking secret-bearing values](#masking-secret-bearing-values) | Yes: [`mask.go`](../../internal/approvalqueue/model/mask.go), [`app.js`](../../internal/approvalqueue/web/app.js); fixture witness `49f78cc78`; real host and headed tab-switch unverified |
| <a id="RH-D3"></a>RH-D3 | *Designer decision (owner may overturn):* observed history in queue memory only, 200 entries, oldest evicted and counted; nothing persisted by queue or browser | 2026-11-09 | [Retention](#retention) | Yes: [`reduce.go`](../../internal/approvalqueue/model/reduce.go), [`publish.go`](../../internal/approvalqueue/model/publish.go) |
| <a id="RH-D4"></a>RH-D4 | *Designer decision (owner may overturn):* the queue makes only the claims in the may-say table; never complete history, never inferred outcomes, never execution from use | 2026-11-09 | [Honest completeness claims](#honest-completeness-claims) | Yes: [`publish.go`](../../internal/approvalqueue/model/publish.go), [`app.js`](../../internal/approvalqueue/web/app.js) |
| <a id="RH-D5"></a>RH-D5 | Comprehensive host history needed a CLI extension, routed 2026-11-13 to [`boundary-broker.md`](../design/boundary-broker.md) as [OQ-BB24](../design/boundary-broker.md#OQ-BB24) and ruled there the same day, delegated by the owner to Fable 5.2: opt-in `yolo approve --json --ended` first, audit events second as a separate item ([BB-D113](../design/boundary-broker.md#BB-D113)) | 2026-11-09 | [Host history interface and remaining gaps](#host-history-interface-and-remaining-gaps) | Yes for A: CLI `--json --ended` (`848810707`) and queue `--web --ended` (`744f0845f`); B (audit events) is a separate [`boundary-broker.md`](../design/boundary-broker.md#BB-D113) item |
| <a id="RH-D6"></a>RH-D6 | *Implementation decision (owner may overturn)* for last-seen history detail: a request entry holds a copy of the newest request object the queue saw for its id (the filing or deciding event's, a newer snapshot's while pending, or the last snapshot's when it vanishes); an update the history ranking rejects keeps the entry's copy. Published through the same function as pending detail so masking cannot drift, and drawn by the same card under separate reveal keys. Grant entries carry none | 2026-11-13 | [Other display rules](#other-display-rules) | Yes: [`internal/approvalqueue/model`](../../internal/approvalqueue/model/), [`app.js`](../../internal/approvalqueue/web/app.js) |

### Rejected alternatives

- **Show pending requests with every value unmasked (the lead's ruling as stated):** rejected for
  secret-bearing flag values because a self-updating page is a push surface that paints new
  requests unasked (e.g., during screen sharing or on an unattended tab).
- **Show only the redacted summary:** rejected because the host user must be able to read the
  exact command being authorized.
- **Mask on the server, reveal through a separate HTTP route:** rejected because anything holding
  the session token could call the reveal route; it adds surface with no extra security.
- **Persist observed history to disk:** rejected because it would create a third on-disk copy of
  full argv outside the broker directory covered by [BB-D26](../design/boundary-broker.md#BB-D26)'s
  mount fence, with its own retention to manage.
- **Unbounded in-memory history:** rejected because a long-running queue would grow without limit;
  200 matches the queue model size.
- **Queue reads `audit.jsonl` directly or reads the approvals twin:** rejected because reading
  `audit.jsonl` adds a second reader of private host state, and the twin is jail-editable and
  never authority ([JH-D2](jail-history.md#JH-D2)).
