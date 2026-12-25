---
title: "One trace per launch: where startup time goes, and how to see it"
status: accepted
stage: DECIDED
next: "U1–U12 are landed on main (including u6c–u12 at 48008e86a, a6c3bc329, bc0287b0c, 82a5803a1, a7455effa, 5857bc490, fe5a2f690; fixes ad3873cbd, 158f75fa6); six completion follow-ups remain before stamping stage: BUILT (see §13)"
tags: [observability, timing, tracing, startup, perf]
summary: "Turns the existing timing spans into one trace per launch that follows the launch across every process it starts, fills the stretches no span covers today, and reads it back as a text summary and an exported timeline for an off-the-shelf viewer."
---

# One trace per launch: where startup time goes, and how to see it

**Status:** 2026-12-07. [OQ-TR1–4](#decision-ledger) remain settled; **Needs your ruling: None**.
All originally planned source slices have landed on main: U1–U5, U6a, U6b1, U6b2, U6b3 A/B/C
(launcher ownership `449c16ab6`, keeper join `1c6d0dfc9`, `eae9da26e`, final argv propagation
`b71d0cb31`, symlinked-home fix `00a884893`), U7a, U11, and U6c–U12 (build/capture joins
`48008e86a`, jail-source ingestion `a6c3bc329`, remaining host spans `bc0287b0c`, host-service
spans `82a5803a1`, macos-user joining `a7455effa`, preparation traces `5857bc490`, CLI/perf docs
`fe5a2f690`, plus fixes `ad3873cbd` and `158f75fa6`).

The engineering contracts below remain accepted, and the design is **not yet `BUILT`**: six
completion gaps remain before `stage: BUILT` can be stamped — the quiet recording line, the
admitted-sink benchmark, no-agent podman integration tests, `docs/reference/perf-logging.md`
reconciliation, the owner-host on/off comparison and baseline, and native Mac / Apple Container
trace witnesses (enumerated in
[Remaining work to reach BUILT](#remaining-work-to-reach-built)).
The two measured launches in [Appendix A](#appendix-a-two-measured-launches) remain historical.
The 10 ms host and 5 ms boot budgets are measurement budgets, not launch pass/fail guards, and
remain unmeasured for this integration under [§8](#8-gates-and-the-overhead-budget).

> **In short.** yolo already times most of a launch, but as flat lines in six files with no way to
> say which process, which launch or which parent a line belongs to. Giving every line a trace
> identity, and carrying that identity into each process a launch starts, is the whole design: the
> summary, the timeline and the list of dark stretches all fall out of it.

**Why it matters.** A warm launch with nothing to build took about 12 s to reach the agent on
2026-11-19, and one that rebuilt a single fork took about 69 s. The existing record names where
roughly half of the warm launch went and cannot say why for any of it.

**The shape.** The existing collector in `internal/perf` gains identity and a second sink, a
per-launch trace directory with one file per writing process. A reader merges the files, and a
`yolo trace` verb prints a summary or exports a timeline.

**Cost.** One new host directory, one variable in the jail's environment, a second small write per
event, and a jail half that writes each step as it happens. No new dependency and no change to the
two existing log formats.

**Start at [§5](#5-the-trace-model)**, the trace model. Why there is no viewer of yolo's own is
[§7](#7-the-viewer-decision).

**Needs your ruling:** None.

**Reads with:** [`startup-tracing-plan.md`](startup-tracing-plan.md) (the companion implementation
plan tracking the landed units and remaining completion work),
[`perf-logging.md`](../reference/perf-logging.md) (the reference for the timing system this
extends; its principles P1 to P5 hold unchanged).

---

## 1. Verdict

- **Keep the recorder, add identity.** `internal/perf` stays the one recorder. It is a leaf package
  that cannot fail a launch and writes each event the moment it happens, and both properties are
  ones the OpenTelemetry SDK does not give ([§7](#7-the-viewer-decision)).
- **Make the record OpenTelemetry-shaped, without the SDK.** Trace ids, span ids and parents use
  the W3C formats, so an export to OTLP is a re-spelling and never a remodel.
- **Read with a text summary first, a timeline second.** The first question, "which five things
  took the time, and how much is in no span at all", is answered in the terminal. The timeline is
  an exported file for a viewer that already exists; yolo ships no viewer.
- **Off unless the user turns it on, and local.** Recording is switched on in the user's own
  config, never by a project's. Traces live in yolo's machine-wide log directory under a hard size
  cap, and one leaves the machine only when a command naming an endpoint is typed.
- **Measure before fixing.** This design names no fix. It builds the instrument, takes a baseline,
  and lets the summary rank what to attack ([§9](#9-finding-where-the-time-goes)).

## 2. What exists today

The timing system in [`perf-logging.md`](../reference/perf-logging.md) is the starting point, and
it is further along than "add performance logging" suggests:

- **A host collector** records named spans and marks and writes each to
  `<workspace>/.yolo/logs/host-perf.log` as it happens. More than a hundred call sites across the
  launch, the keeper and the teardown use it.
- **Two gates.** A persistent opt-in (`perf_logging = true`, `YOLO_TIMING`) records silently; a
  typed `--timing` or `--verbose` also prints the table.
- **A jail half.** The container's entrypoint marks every boot step and appends a block to
  `~/.yolo-perf.log`; the host reads that block back and records each step as
  `container.boot.<step>`.
- **Sub-records.** Fork and extension checks and builds are spanned as `preparation.*`; a
  macos-user launch's backend steps as `macos_user.*`; the host notch into its own machine-wide
  file.

What it lacks is stated in its own reference: spans have "no children, no attributes, and no
propagation". Every gap in [§3](#3-what-is-dark-today) is one of two kinds: a stretch with no span,
or a span whose lines cannot be joined to the launch they belong to.

## 3. What is dark today

Each row was checked in the tree at `f6f13e87d`. "Measured" figures are from
[Appendix A](#appendix-a-two-measured-launches).

### Host, before and inside the launcher

| Stretch | State | Evidence |
| :--- | :--- | :--- |
| A development launcher's wrapper: the Python helper that validates or rebuilds the bundle, then execs `yolo` | **Dark.** No yolo code is running | `scripts/dev-wrapper.sh` hands off to `scripts/matched-bundle.py`, whose `command` execs through `os.execvpe` (`matched-bundle.py:586`) |
| Process start to the collector's construction: defaults, the user-config read, the launch record, three guards, the launch log | **Dark.** The run header has one-second resolution | `Run` opens at `internal/cli/run/run.go:54`; the collector is built at `run.go:156` |
| Phase 1: repo root, storage, pack refresh, config load and validation, setup and runtime resolution | **One mark**, `probes.done` (`run.go:260`), with two spans inside it. Config load (`run.go:211`) has none | Measured: 0.18 s and 0.35 s between the pack refresh ending and the runtime check starting |
| `probes.done` to the workspace lock: pack staging (`run.go:426`), the launch channel (`run.go:512`), the grant, the jail daemons' plan | **Dark.** The next span is the lock at `run.go:1845` | Measured: 0.36 s and 1.27 s |
| Fork and extension checks and builds | **Spanned, but unjoinable.** Seven concurrent `preparation.check` spans share one name; the key is a separate note line | `internal/cli/run/buildslot.go:114`; measured 4.05 s on a launch that built nothing |
| A build jail's own launch (its image, its boot, its build) | **Recorded elsewhere.** Its lines go to `build-jail-<id>.log` with no reference to the launch that waited 46.8 s on it | `internal/cli/buildjaillogs.go` |
| Host services start | **One span for all of them**, `launch.start_loopholes` (`internal/cli/run/keeper.go:497`); the stop has one span per service (`loopholesruntime.go:809`) | Measured: 1.28 s and 3.31 s across eleven services |

### The container

| Stretch | State | Evidence |
| :--- | :--- | :--- |
| The runtime creating the container, before pid 1 runs | **Derivable only**, by subtracting the boot's total from the host's wait | No span between `jail_main.spawned` (`keeper.go:567`) and the first boot step |
| Pid 1's boot steps | **Marked per step, but buffered.** The marks are held in memory and written once at the end, so a boot that hangs leaves no line | `internal/entrypoint/boot.go:43` (mark), `boot.go:809` (the single dump) |
| The first session's own boot pass | **Not on the host timeline.** It is in the jail's file only | [`perf-logging.md`, the jail half](../reference/perf-logging.md#the-jail-half) |
| The provisioning stage: `mise install`, then the bootstrap that installs each program | **One number**, recorded on the host only when the session ends, so a running session's record has no provisioning at all | Measured: 2.3 s and 8.0 s |
| Each program's readiness check and install | **Whole seconds**, from bash's `SECONDS`, and never read back by the host | `internal/entrypoint/programphaseperf.go:13`; `internal/cli/run/jailperf.go:173` skips these rows |
| In-jail daemons | **Dark.** The boot step marks the supervisor's start; no daemon's start or readiness is timed | `internal/supervisor` has no reference to `internal/perf` |
| The agent's exec | **No mark.** Nothing records the moment startup ends | The session command's timers are print-only ([`perf-logging.md`](../reference/perf-logging.md#the-jail-half)) |

### Detached work

| Stretch | State | Evidence |
| :--- | :--- | :--- |
| Host service daemons' own startup, inside each process | **Dark.** Only `internal/cli`, `internal/cli/run`, `internal/image`, `internal/macosuser`, `internal/darwinpkg` and `internal/entrypoint` import `internal/perf` | Import census, 2026-11-19 |
| The preparation scheduler and its background advance | **Dark.** Outcomes are recorded; durations and overlap with a launch are not | `internal/cli/preparationscheduler.go` and `internal/cli/backgroundadvance.go` hold no span |

### The record itself

- **Lines carry no process.** The launcher and the keeper each write a run header into one file,
  and every later line lands under whichever header came last. In the measured launch
  `child.spawned`, a launcher mark (`internal/cli/run/proxy_linux.go:43`), sits in the keeper's
  block, and `jail_main.spawned` appears twice, once from each process (`run.go:2776`,
  `keeper.go:567`).
- **Six files, four formats.** `host-perf.log`, the jail's `yolo-perf.log`, macos-user's
  `boot-perf.log`, `host-notch-perf.log`, `build-jail-<id>.log` and the tree build logs.
- **Nothing reads them back.** The only rendering is the `--timing` table, printed by the launch
  that asked for it, at its exit.

## 4. Vocabulary

- **Trace**: every span one launch caused, in whichever process it ran. The field's usual meaning,
  as in [OpenTelemetry](https://opentelemetry.io/docs/concepts/signals/traces/). One launch here
  means one `yolo` invocation that runs the launch pipeline, attaches a session, or runs a host
  notch command. Not a jail's lifetime: a second session attaching later is its own trace.
- **Span**, **mark**, **note**, **record**: as defined in
  [`perf-logging.md`, Vocabulary](../reference/perf-logging.md#vocabulary). A span gains an id, a
  parent and optional attributes here; the other three are unchanged.
- **Lane** *(coined here)*: one writing process within a trace, such as the launcher, the keeper,
  one host service, or the container's pid 1. Not a thread: goroutines of one process share a lane.
- **Jail half**: what processes on the jail side of the boundary record. The term is
  `perf-logging.md`'s. The host treats it as untrusted input.
- **Startup window** *(coined here)*: from the earliest instant the launch is known to have begun
  (a development wrapper's start if there is one, otherwise the launcher process's start) to the
  moment the first session's shell execs the agent. Not the launch's whole life, which includes a
  session of hours.
- **Unattributed time** *(coined here)*: the part of a span's duration that none of its children
  cover. Not idle time: it is work that happened in a stretch nobody named.

## 5. The trace model

### 5.1 Identity

Every trace has a 16-byte id and every span an 8-byte id, both random, written as lowercase hex.
The pair that names "the span I am a child of" is carried in the
[W3C `traceparent`](https://www.w3.org/TR/trace-context/#traceparent-header) form,
`00-<trace id>-<span id>-01`. These are the formats OpenTelemetry uses, so exporting needs no id
translation.

The launcher mints one trace identity when it constructs the invocation's collector. Recording
begins with one immutable, trace-only root named `invocation`; actual `launch` or `attach` truth
is committed later without restarting that root. Other acts retain their settled kind semantics
(`host`, `host_apply`, `stop`). The scheduler mints one trace per act it runs
([§5.5](#55-work-that-is-not-a-child-of-a-launch)).

### Early recording and late launch truth

**Existing mechanism and insufficiency.** `perf.New`, `InstallIndependentTrace`,
`IndependentRoot`, and `AdmittedTraceSink` provide reusable collector, identity, root, and
checked-write foundations. The pending-admission and designated-root APIs now exist in source,
but production callers do not use them. `IndependentProcessSpan(name)` is also source-built for
a joined process's trace-only lifetime; it does not install a sink, acquire a store claim, publish
metadata, or wire a caller. Installation must precede `probes.done`, the first ordinary production
event; the same collector retains its legacy sinks. An installation refusal disables only new
tracing. The legacy `TraceSink` is not an admitted substitute.

**Chosen representation.** A *pending admission* is a privately registered trace with its
original start and live claims, but no public `meta.json`. A *branch commit* is the existing
decision after which this invocation actually proceeds as fresh launch or attached execution,
not an attempted attach. A *launcher-root designation* is optional top-level
`launcher_root: true` on the launcher's root-start event, identifying the existing span eligible
for canonical display naming. These are accepted engineering protocols; their library APIs are
source-built, but production callers remain unbuilt.

A header descriptor would require a predetermined root ID or delayed header, neither supported
by the current ordering. Instead, root creation emits the designation in the same checked append
as its immutable `invocation` start. It cannot be added retrospectively after `IndependentRoot`
returns. The header keeps its existing fields; metadata keeps exactly its seven keys. The
designation is not an attribute, a second start, or a new span.

| State | Allowed transition and single authority | Public evidence and selection |
|---|---|---|
| OFF | Frozen existing recording gate is false | No trace-root lookup/creation, admission, carrier adoption, installation, or lifecycle |
| Pending | Invocation owner admits once, installs once, and starts one root before ordinary events | `list` identifies a recognized pending entry; explicit-ID `show` renders available events neutrally |
| Branch committed | Invocation owner records actual kind and already-resolved provenance once | Pending remains until checked publication; kind does not imply success or readiness |
| Published | Sole publisher exposes complete seven-key metadata once | Ordinary metadata-start selection includes the trace; valid designated root receives its canonical display name |
| Uncommitted finalization | Owner publishes kind `incomplete` if no branch committed | Selectable incomplete invocation; available root remains named `invocation` |
| Publication unavailable | Owner freezes publication after a checked failure or conflicting existing record | Pending/unavailable diagnostic, no invented public kind; explicit-ID inspection remains possible |
| Closed or interrupted | Claims are released by their owners, or process termination releases protection | Retained evidence only; no promise of completed root or survival after kill |

**Actual branch truth.** Container attach attempts, including the post-lock race and stale-removal
wait, remain pending when the attacher can return “restarted.” Fresh launch commits only after
all attach alternatives are exhausted, before fresh payload preparation. Attach commits at the
existing attached-outcome boundary after teardown capture and before execution; refresh start
and session acquisition are not commits. Every actual native sandbox invocation is fresh launch;
native keeper sharing does not make it attach or retroactively join an older trace.

Storage/configuration/setup refusal, refresh failure, dry run, sealed sublaunch, or interruption
before either commit is `incomplete`, meaning only “no launch/attach branch committed.” Failure
after commit preserves its actual kind. Earlier timestamps, IDs, names, and parents never change;
there is no remint, second root, or end-name renaming.

**Metadata provenance.** The publisher uses the original collector start, workspace short code
and non-executing baked version/commit stamps. It captures actual setup-qualified jail identity
from the existing resolution when available, without an extra early config lookup or runtime
Git invocation. `runtime.FromWorkspace(workspace)` alone is not that identity. An uncommitted
invocation may publish `jail: "unknown"` when identity was never resolved; it never publishes a
path. A committed invocation lacking the required actual jail identity stays publication-unavailable
with a warning rather than substituting a guessed identity. Joined processes cannot publish.

**Pure decisions and effects.** Classification, legal metadata construction, descriptor validation,
and capacity calculation are pure decisions over captured facts. Admission, checked append,
publication, propagation, and close are effects owned separately. Missing or conflicting facts
produce the defined unavailable state, not an implementer's classification guess.

### Pending admission and once-only publication

The existing store is extended, not bypassed. Its private registration recognizes matching
`.identity` plus a versioned `.pending` control record without public metadata. That immutable
control records the trace ID, original positive Unix-nanosecond start, reserved launcher-lane
authority, and bounded metadata-slot size. Existing valid ID/identity/public-metadata records
remain admitted without this control. An empty public kind or `Replace(meta.json, ...)` is not
pending admission.

Admission charges a trace-count slot and all peak bytes before creating content. The compact
seven-key metadata has a fixed maximum encoded length of 452 bytes: a nonzero 32-character
lowercase-hex trace ID; five other strings, each at most 64 bytes in the existing unescaped
`[a-zA-Z0-9._+-]` alphabet; a positive signed-int64 Unix-nanosecond start of at most 19 digits;
and the seven existing keys. A private `.meta-slot` is physically filled to those 452 bytes;
lane writes cannot consume it. Admission also reserves a fixed 33-byte publication-seal slot.
Before publication effects, matching `.identity`, private modes/ownership, immutable `.pending`
registration, metadata-slot identity and seal-slot identity must validate. The seal's one state
byte distinguishes unsealed from sealed; its other 32 bytes hold a SHA-256 digest, a fixed-length
fingerprint of the exact padded metadata. The owner validates every metadata field and pads
shorter encodings with JSON whitespace.

At publication, the sole invocation owner writes the complete JSON plus padding in place through
its validated slot descriptor, covering all 452 bytes without truncating, extending, recreating,
or adding an unaccounted temporary file. It then writes the sealed-state byte and digest into the
fixed seal slot. It checks every write and both closes before exposure. It exposes only that
registered metadata inode as `meta.json` by atomic no-overwrite rename, changing neither its
charged size nor its content. If atomic no-overwrite support is unavailable, or any checked step
fails, publication becomes trace-only unavailable with the shared warning: no overwriting
fallback, check-then-overwrite, retry, or deletion to manufacture credit.

Retained `.pending`, the seal, identity, locks, diagnostics, padding, and any partial/crash-left
content remain charged. If both `meta.json` and `.meta-slot` are found, both entries' content is
charged conservatively without an assumed alias/copy discount. Any different effect
representation must admit all simultaneous copies before using them; deletion plans earn no
credit.

A publisher performs at most one publication attempt after choosing its final snapshot. At actual
branch commit, the sole original invocation owner immediately makes its once-only publication
attempt from the captured final snapshot when all required metadata provenance is resolved;
publication does not wait for keeper return, invocation return, the last title event, or
`root.End`. A committed branch missing required actual jail identity remains charged and
publication-unavailable, with no later guess, finalizer reclassification, or publication retry.
Only a valid live original owner's uncommitted finalizer selects and publishes `incomplete`;
dead/crashed pending entries are not automatically finalized, and a joined keeper's root or
scope never classifies or publishes the original owner's metadata.

Repeated requests with identical facts before that attempt coalesce; conflicting
branch/provenance facts freeze publication and warn. After publication, identical requests are
no-ops and conflicting requests are rejected without changing metadata. A joined claim has no
publication authority. A pre-rename write/close failure retains the private slot and disables
publication; a rename failure retains whichever objects actually exist. If publication may have
occurred, checked identity/content reconciliation may recognize the exact snapshot, never rewrite
or retry it. Malformed or conflicting public content is retained, diagnosed, and excluded from
selection.

Pending traces count toward retention and use their immutable original start, then trace ID,
for prune ordering. A known valid pending entry becomes prune-eligible only when an exclusive
claim proves no participating live claim remains. An interrupted entry is not automatically
converted to `incomplete`; missing or malformed identity/control, or a mismatched inode on an
unrelocated store root, is unknown state and is retained with admission declined. Entries whose
persisted `.identity` records a prior store root after filesystem migration follow
[Store relocation and filesystem migration (`TR-D24`)](#store-relocation-and-filesystem-migration-tr-d24):
intact migrated entries are re-verified as read-only and prune-eligible without fabricating
publication or dropping history, while failed re-verification remains declined. Crash recovery
does not infer process death from PID, age, or absent metadata, and cannot recreate a pruned
directory.

### Root resolution and compatibility

Only the original publisher may create the reserved `launcher` lane; its header identifies that
lane, actual process PID, and the trace. Joined keepers and jail writers cannot create it or emit
a launcher designation. Exactly one root start may carry the designation, with a nonzero span ID,
zero parent, matching trace/header, and an actually observed start. No header root ID is inferred.

Before Chrome or OTLP encoding, the reader resolves that existing span's display name from valid
public metadata: committed kinds use their kind name; `incomplete` retains `invocation`. The
stored start/end names, IDs, timestamps, and parents remain unchanged. No synthetic root or
metadata-based renaming of an undesignated span is allowed.

No designation means established name rendering, including old traces and old headers. Old
readers ignore the new event field and honestly show `invocation`; they do not show a guessed
canonical kind. An absent `launcher_root` supplies no designation; only the exact JSON boolean
`true` is a candidate, while a present `false`, `null`, string, number, array, or object is
invalid designation. Invalid designation or non-launcher authority produces a bounded diagnostic
and removes only canonical-root authority from an otherwise valid observed event/span; malformed
base events still follow normal rejection and diagnosis without inventing a span.

Canonical naming of a designated launcher requires matching trace identity between valid public
seven-key metadata and the launcher-lane header, plus the actually observed designated root start
with its valid nonzero span ID and zero parent; metadata kind must be exactly `launch`, `attach`,
or `incomplete`. Public metadata start is validated as positive Unix nanoseconds, never used to
retime the span. Private registration, slot identity and publication seal are not decoder or
export inputs: a valid copy of public metadata and lanes remains canonically readable without
them. This validates recorded format and relationships, not publisher authenticity or store
admission.

A syntactically valid unknown kind or another act's kind such as `host`, `host_apply`, or `stop`
is conflicting authority for that designated launcher and leaves its observed name neutral;
undesignated old traces retain established rendering and metadata-kind behavior. Cross-lane ID
ambiguity, duplicate designation/start IDs, or a missing matching observed root start likewise
denies authority; designation on an end record or orphan end never supplies it. Joined lanes have
no launcher authority, and readers never infer designation from a parentless or longest span or
create a synthetic span.

For entries created by pending admission, store recognition/admission of publication requires the
registered slot identity, a valid sealed digest matching the exact public snapshot, matching
trace and immutable original start, and the declared slot bound; `.pending` remains private.
Plausible external metadata without that evidence is preserved but never adopted by the store as
its publisher's snapshot; private inconsistency declines admission and diagnoses source state.
These predicates govern inventory, claims, writes, crash recovery and prune, not offline metadata
selection, span resolution or export; store diagnosis never rewrites an independently valid
public metadata record or graph, and private controls never enter exported data or attributes.

Zero events or missing metadata yields no inferred kind/root. One valid designated start and
metadata yields one resolved root. Many ordinary zero-parent events remain enclosure-resolved,
not extra roots. Oversize, malformed, duplicate, and conflicting records follow bounded parsing
and partial-evidence diagnostics rather than allocation growth or encoder-specific guesswork.

Default offline metadata-start selection uses valid public metadata start only, excluding missing
or invalid metadata; public traces need no private controls to be selected, read or exported.
Explicit-ID `show` preserves available neutral evidence and diagnoses metadata unavailability
when metadata is absent; absence alone does not establish registered pending state or claim
safety. Host `list`/`show` may additionally report bounded, read-only pending/unavailable
admission status when private evidence is available, separately from observed public trace
evidence. That optional status never determines canonical naming, export identity or graph
construction; generic offline reads without private controls require no admission inspection,
locks, file creation, adoption or recording effects, and do not dump private registry/control
contents.

### Caller ownership, propagation, and finalization

An *invocation scope* is a once-owned lifetime handle separate from copied options and `Log`. The
frontend owns it when it must cover normal `process.title_restore` after `Run`. `Run` borrows an
explicitly supplied scope; a direct or nested call without one owns and defers its own scope. A
nested operation in the same invocation explicitly borrows that scope and collector; a distinct
invocation owns a distinct scope. Ownership is never inferred from copied options or transferred
implicitly. The current `PerfRef` contains only `Log`; its lifetime extension is accepted design,
not an implemented API.

Normal finalization records the final ordinary/title-restoration event, publishes `incomplete`
if still uncommitted, then performs `root.End`, writer close, original claim close, and store close,
in that order. Every constructed resource is registered immediately with this one owner; partial
construction closes only acquired resources. Each non-idempotent writer close executes once.
Other teardown paths request the same once-finalization, not independent copies of its closers.
Keeper outer invocation ownership covers container/native exits and hold/finish/unwind early
returns, rather than only one finish path.

Before existing explicit-exit paths, outer termination hooks perform their existing once-only
terminal restoration and real outcome events, then request this finalization before `os.Exit`.
They do not fabricate normal `process.title_restore` when that path did not run. Uncatchable
termination can bypass all cleanup; no fsync, kill-flush, complete-end, or survival guarantee is
made. Close failure never changes launch status: record bounded partial-accounting diagnostics
when possible, continue the remaining release order, and issue the shared safe warning once.

The launcher freezes its existing recording decision with its collector and carries that boolean
in the private keeper plan. The keeper uses that one decision for both legacy recording and trace
acquisition; ambient timing opt-ins at keeper startup cannot turn either on independently.
Keeper plans also carry a private context captured from the actual waiting span after it starts
and before plan serialization; constructing the plan earlier does not fix its context early. A
keeper joins with its own independently acquired claim, never by descriptor duplication/inheritance.
An intentional join that is absent, malformed, conflicting, or unavailable disables tracing,
never mints a fallback root. The launcher retains its original claim for its whole invocation;
existing S/C/V/R frames are not claim acknowledgements. If it releases earlier in a future path,
that path needs an explicit acquired-claim acknowledgement first, without an intentional wait.

A joined keeper's process lifetime is represented by an actual trace-only child span, not another
zero-parent or designated launcher root. Its immutable parent is the deliberate actual
waiting-span context; start and end use real collector clock evidence. Ordinary existing phases
and legacy recording/report output are unchanged. The source-built `IndependentProcessSpan(name)`
adapter accepts an installed joined trace and nonzero parent, then permits one trace-only lifetime
acquisition; production keeper integration remains unbuilt. Callers must not erase the parent,
fabricate wire events, or substitute an ordinary legacy-visible lifetime span. The keeper owner
ends an acquired lifetime before closing its writer, claim and store; a declined acquisition never
justifies omitting End from a successful one. `Span.Context()` returns `(Context, bool)`: callers
serialize its context only when both an acquired span and a valid context are available.

Context insertion targets the final executed fresh runtime argv and actual image reference after
service-environment insertion, not a stale plan copy. Missing insertion position disables only
propagation with the safe warning. First-session and attach argv receive the authoritative context
before their container argument; OFF or unavailable tracing supplies an explicit empty carrier
to clear stale container context. Ambient launcher `YOLO_TRACEPARENT` and user/manifest overrides
are never parent authority. `YOLO_JAIL_TIMING` remains report-only. No carrier enters public
metadata, attributes, or general jail configuration.

### 5.2 Propagation

A process joins a trace only when its parent hands it the context deliberately:

| Boundary | Carrier |
| :--- | :--- |
| Launcher to keeper | a field in the keeper's plan, beside the recording gate it already carries |
| Launcher or keeper to a host service it starts | an explicitly populated child environment, not ambient launcher context |
| Launcher to an in-process capture or other in-process sub-launch | a field on the launch options carrying the explicit waiting-span context; the sub-launch reuses the collector and sink |
| Launcher to the separate fork-build child | the hidden self-exec argument `--trace-context <context>`, passed deliberately with the existing build arguments and parsed only by that child entrypoint |
| Keeper to the container: pid 1, and each session's exec | `YOLO_TRACEPARENT` on the runtime's command line |
| macos-user launcher to the bootstrap and the guest's daemons | the same variable, in the session's environment file |
| Development wrapper to launcher | the wrapper's start time, in the environment; the launcher enters it as a completed interval |

The fork-build path is a separate writing process, not an in-process capture. The hidden
argument is an engineering addition to its existing argument contract, not a symbol already
built. It carries the waiting span's `perf.Context`; validation uses `perf.ParseContext`, and
joining uses the resulting `Context.Join()`. Deliberate producers emit the canonical
`00-<32 lowercase hex trace>-<16 lowercase hex span>-01` form. The existing parser also accepts
other valid lowercase two-hex flags bytes; that accepted input is not evidence that producers
emit a different canonical form. Trace and span IDs must be nonzero.

Each separate writing process owns one collector and one exclusive lane. An in-process
sub-launch starts its root as an explicit child of the waiting span and never opens another sink
for that lane. A valid child context joins only an admitted live trace under
[§5.7](#57-limits-and-failure); it cannot recreate a missing trace directory. An absent or invalid
hidden context falls back to ordinary recording gates, never fails the build, and never echoes
the invalid value. Failure to join a valid context degrades tracing rather than silently
creating a replacement trace with that ID.

> [!WARNING]
> **An ordinary or nested launcher never adopts a trace context from its own environment.**
> The launch-to-launch handovers are explicit launch options for an in-process sub-launch and
> the validated hidden argument for the fork-build child. Neither entrypoint reads ambient
> `YOLO_TRACEPARENT` to choose its trace. The entrypoint, in-jail daemons, and generated shell
> consume the deliberately supplied jail variable. A host service's explicit child environment
> is a separate service-entrypoint carrier, not permission for a launcher to adopt ambient context.

Scheduler acts remain independent traces, not children selected through inherited context.
A joined build's staging workspace is a source location, not a replacement for the originating
trace's metadata workspace.

`YOLO_TRACEPARENT` shares no prefix with `YOLO_TIMING`, which
[P5](../reference/perf-logging.md#principles) requires of anything that crosses into the jail. It
is an identifier and no secret, so it is left in the session's environment. This amendment adds
no recording gate or configuration key.

### 5.3 Writers, files and trust

A trace is a directory, `<trace root>/<trace id>/`. The trace root remains machine-wide,
`~/.local/share/yolo-jail/logs/traces/`, beside `launches.log`. No jail can write there.
`meta.json` retains exactly seven keys: `trace`, `kind`, `start`, `jail`, `workspace`, `version`,
`commit`. `workspace` is the originating workspace's short code, never its path. A deliberately
joined capture/build source can have another workspace, including a build staging workspace;
registering it never changes that metadata. `host-perf.log` stays in its existing workspace.

> [!WARNING]
> Workspace `.yolo/logs/` is guest-writable. Neither its location nor a valid trace ID makes
> its bytes trusted host trace data. Private locators and bookkeeping must not become metadata,
> exported attributes, or absolute-path diagnostics.

| File or state | Writer / owner | Contents |
| :--- | :--- | :--- |
| `meta.json` | the original invocation owner, once at publication; never a joined writer | exactly the seven keys above; `start` is the immutable original Unix-nanosecond start; recognized pending admission has no public metadata |
| `<lane>-<pid>.jsonl` | exactly one host writing process | a lane header and admitted events, appended synchronously |
| `jail.jsonl` | serialized host refresh | sanitized host-format observations from registered sources |
| Ingestion bookkeeping | serialized host refresh | occurrence-to-span associations, continuity and calibration state, committed transactionally with the sanitized snapshot |
| Private source registry | host registration under store admission | confined host locators and host-minted source-instance keys; never an export input |
| `lock` | every participating host writer or refresh | no content; its live claims prevent pruning |

**Existing foundations and their limits.** U2 reads host-format lines and resolves their graph;
it is not an id-less jail-source converter. The legacy jail reader and current jail writer's
leaf-only no-follow open do not provide the all-component confinement specified below.
The built `AdmittedTraceSink` supplies claim-backed checked append, trace identity checking,
bounded event truncation, and contention refusal. The built bounded store supplies admission
and independent live claims, but currently requires immediate public metadata. Neither supplies
pending admission, late publication, launcher designation, or production lifetime integration.
The legacy `TraceSink` creates directories and ignores write counts/errors and must not be wired
as their fallback. These foundations are reused, not treated as a complete lifecycle.

**Host-private multisource registration.** A source instance is one host-registered lifetime of
one append-only jail source. Its opaque key is minted by the host, never read from jail content.
A trace may register at most 16 source instances, with at most 4,096 content bytes of registry
state per trace, including replacement copies at peak. Registration declines when either limit
or the aggregate store admission limit would be exceeded.

The registry belongs in a dedicated host-private `trace-sources` leaf beneath global storage,
outside the log root and outside service-retirement state. This names a new storage leaf, not an
existing source API. Each entry identifies the trace, its opaque source instance, its own
validated host workspace/setup and backend, and its confined source-relative name. Original,
capture, and staging workspaces therefore coexist rather than overwrite a single locator.
Jail records supply none of those fields.

Registration requires evidence that generated mounts and context links expose neither this
private leaf nor an ancestor. If that cannot be established, decline registration; do not widen
mounts. Registry and ingestion-control content is charged to its trace and the retained-store
budget even when physically outside the trace directory. Orphan or unattributed private content
must be accounted for conservatively before admitting more recording. Registry paths never enter
the seven-key metadata or exports. Missing, stale, unavailable, or full registration produces a
bounded diagnostic and preserves the last good snapshot.

**Fresh and attach exposure.** Jail processes append to the trace-named source at
`~/.local/state/yolo-jail-traces/.yolo-trace-<traceid>.jsonl`, using the existing writable
workspace-backed `.local` surface, not a new mount. A workspace-backed surface means storage
already mapped from that source's host workspace into the guest home; it is terminology, not a
new `workspaceLocal` API. This changes the current Go and generated-shell home-root filename
contract and must be applied consistently to both producers.

A later attach creates its per-trace source through that existing writable anchor, without
changing a running jail's mounts or home skeleton. An individual file bind at initial container
creation cannot satisfy this contract. Do not use `~/.yolo/bin`, which is reset on boot.
The supplied Podman mapping makes `.local` a narrow candidate; exact host mappings and safe
opening on Apple Container, macos-user, and sealed capture/build variants remain proof obligations.
Unavailable exposure, pre-creation, or seal compatibility means a missing source, never a launch
or mount failure. No common-backend success is claimed here.

**Producer grammar and lexical reading.** Jail producers mint no span or parent IDs. They emit
`{t,k,name,pid}` with optional `res:"s"`; `k` is `start`, `end`, or `mark`. Existing Go/shell
producer spellings allow ASCII uppercase letters and hyphens. The reader accepts those spellings,
then lowercases ASCII, replaces each byte outside `[a-z0-9_.]` with `_`, and limits the result to
64 output bytes. Unknown fields, including injected IDs, parents, paths, and credentials, do not
become sanitized attributes. Times and pids must be integral and representable. Coarse `res:"s"`
is preserved as a resolution observation, not fabricated subsecond precision.

Every admitted source read examines at most its last 1,048,576 bytes and latest 2,000 complete
physical rows. Malformed complete rows consume that row budget. A partial first row and an
incomplete final row are not complete occurrences. Across all source instances, a trace admits
at most 2,000 source occurrences over its lifetime; rereading an occurrence consumes no additional
slot. This is separate from U2's host-format parser bounds. Limits on reading and normal producers
do not bound arbitrary bytes a hostile guest can write.

A producer's short append is not proof that multiple processes or failed writes can never leave
torn lines. Readers tolerate incomplete/malformed rows. Go/shell writing and source cleanup must
honor the same confined source contract; an existence test followed by pathname redirection is
not a race-free no-follow guarantee. If a producer cannot use a safely established append target,
it omits tracing and leaves the legacy timing output unchanged.

**Confined opening and cleanup.** Starting from the validated host workspace anchor, open each
untrusted directory component descriptor-relative, without following links, and verify directory
type. Open the final source non-blocking and without following links; check it is regular before
reading bytes. Retain that descriptor for reading: validation never authorizes a path-based
reopen. Reject links, nonregular files, moved or substituted anchors, and unverifiable continuity.

Cleanup uses only the registered source name beneath that same confined anchor, with validated
ownership and continuity. It never recursively removes workspace content, follows a substituted
link, resolves a moved workspace to another location, or deletes a replacement user file.
Uncertain ownership means skip source cleanup and report retained auxiliary content. Pruning a
host trace does not independently authorize workspace deletion.

**Occurrences are not spans.** An occurrence is a complete physical source row. Its ingestion
key is `(host source instance, absolute byte offset)`, not its time, name, pid, normalized bytes,
or content digest. Two byte-identical rows at different offsets remain distinct, including
whole-second shell rows. Rereading the same verified occurrence reuses its persisted association.
Host-minted random span IDs remain nonzero and stable. A start and its unambiguously matched end
share one span ID; marks and diagnostics do not become invented observed spans.

**Display names are not matching names.** A matching name is the exact original decoded
producer spelling in the source row, before ASCII case folding, replacement, or output truncation.
Matching evidence is eligible only when that spelling is at most 64 bytes and every byte belongs
to `[A-Za-z0-9_.-]`, the existing producer alphabet. Equality is exact byte equality of those
bounded spellings; no normalized name, shortened prefix, digest, or probabilistic comparison
establishes it. An empty spelling, if accepted by the lexical reader, compares only with another
empty spelling. This identifies the emitted spelling, not an unknowable name before a producer
itself shortened it.

The existing transactional ingestion bookkeeping retains only the bounded exact spelling needed
for admitted pairing state, alongside the existing source-instance, pid, and occurrence
associations. It is host-private matching evidence, never a display name, exported attribute,
metadata field, or diagnostic value. Do not retain the rest of a raw source row or an unrestricted
payload for this purpose. At most one at-most-64-byte matching spelling is stored per admitted
source occurrence; the existing 2,000-occurrence trace ceiling therefore also bounds this state.
All actual serialized spelling, association, and control bytes, including old/temporary copies
at peak, remain charged under the 1,048,576-byte (1 MiB) trace and 10,000,000-byte machine limits.
This is part of the existing committed ingestion state, not an unaccounted private cache.

A spelling outside that alphabet or longer than 64 bytes is ineligible for pairing; truncating,
normalizing, or hashing it cannot repair eligibility. If exact matching evidence cannot be
retained, validated, or admitted within the budget, do not fall back to display-name equality.
Preserve earlier evidence and decline the new pairing-dependent ingestion, or retain an admitted
start as unfinished and report an end as orphan/unmatched. Diagnostics expose only bounded
categories and counts, never the original spelling, rejected payload, or credential-like content.
Raw matching evidence is excluded from exports even when the sanitized display name differs.

Pairing follows byte-offset source order within `(source instance, pid, exact matching name)`.
An end completes a start only when exactly one matching open start is supported by continuous,
unambiguous source evidence. Overlapping starts with the same exact matching name are retained
as unfinished starts and diagnosed; no FIFO/LIFO rule guesses their completions. Different exact
names remain different pairing streams even when their display names collide. Orphan ends and
missing-window evidence are diagnostics, not completed spans. After ambiguity or a continuity
gap, an affected pairing stream cannot assert completion without unambiguous history. Timestamp
or display-name equality alone neither pairs nor deduplicates rows. An end before its start
cannot produce a negative interval.

**Monotonic refresh and recorded parents.** The host refresh owner serializes ingestion and
commits sanitized observations together with their occurrence associations, continuity,
calibration, and parent decisions. Recovery exposes either the prior complete state or the new
complete state, never a snapshot paired with different identity bookkeeping. A missing or failed
refresh leaves the prior snapshot readable.

Refresh preserves every previously admitted occurrence, its span association, and every completed
interval. It may add new occurrences or complete an unfinished span with an unambiguous newly
observed end; it cannot replace a completed interval, renumber spans, or discard prior evidence
to make room. Only additional evidence that fits [§5.7](#57-limits-and-failure) is admitted.

A jail span's recorded explicit parent is selected once from host waiting-span evidence belonging
to that source and covering the observed start. Ambiguous or absent waiting evidence does not
authorize an invented parent: omit it and diagnose the missing relationship. Recorded explicit
parents are frozen, including after an end arrives. U2 continues resolving known explicit parents
before its derived enclosure rule. Derived enclosure means the reader's display relationship
inferred from interval containment; it and unfinished display extents may change with new
evidence. Those changes are not rewritten recorded causality.

The refresh owner persists continuity evidence for captured source ranges and the established
source identity. Replacement, shortening, or conflicting previously captured content makes the
source stale; earlier offsets are not reinterpreted. Resume a replaced source only through a new
host registration. No jail-chosen identity or content deduplication bypasses this rule.
Continuity/bookkeeping byte costs must fit admission; inability to retain or validate them means
decline new ingestion, not weaken identity.

**Clock calibration.** Persist each source's calibration before admitting its timed observations.
For a source sharing the host clock, establish zero offset only with supported backend evidence.
Otherwise compare that source's jail "boot done" observation with its corresponding host ready
event. Apply a measured difference over 50 ms and retain a sanitized alignment note; smaller
differences use zero offset. Apply calibration before trace-window filtering. If calibration
cannot be established unambiguously, report the unavailable source and preserve any prior
snapshot rather than admit observations whose timestamps must later be rewritten. Established
calibration is not recomputed merely because refresh runs again.

Refresh is attempted at the keeper's ready frame, session end, and explicit trace reads when
registered sources remain available. It requires the live-claim and admission protocol below.
An offline readable store remains usable without a source registry or refresh access.
`host-perf.log` and `yolo-perf.log` keep their formats and readers; tracing is an additional sink,
not their replacement.

### 5.4 Parents

Across processes the parent is explicit, from [§5.2](#52-propagation). Inside one process the
existing call sites are flat, and they stay flat: a span that was given no parent is placed, when
the trace is read, under the shortest span of the same lane that was open for its whole duration,
or under the lane's root. A caller that runs work concurrently, where enclosure in time would
mislead, starts the span as an explicit child. Same-named concurrent spans (the seven
`preparation.check`) are told apart by their ids, and carry their key as an attribute.

### 5.5 Work that is not a child of a launch

The preparation scheduler runs on a timer and serves every launch, so its acts are not children of
any one. Each act is its own trace of kind `preparation`. A launch's summary lists the other
traces whose spans overlap its startup window, by time, which answers "what else was running when
I started" without inventing a parent.

A host service that was already running when the launch asked for it joins no trace; the launcher's
own span for that service carries a `reused` attribute.

### 5.6 What is added to the record

These are span families, not a file list. Each closes a row of [§3](#3-what-is-dark-today):

- `process.wrapper` and `process.pre_collector`: the two stretches before the first span, entered
  as completed intervals from the wrapper's start time and the operating system's record of the
  process's start.
- Named spans for each phase 1 step, for pack staging, and for the steps between `probes.done` and
  the workspace lock.
- One span per host service inside `launch.start_loopholes`, and inside each service's own lane a
  `service.startup` span ending when it is ready.
- `container.create`: from the runtime's start to pid 1's first line.
- In the jail half: each boot step as a start and an end written as it happens, for pid 1 and for
  each session's pass; `provision.mise_install` and `provision.bootstrap`; one span per program's
  readiness check or install, in microseconds where the shell has them; one span per in-jail daemon
  from its start to its readiness; and the `session.exec` mark that ends the startup window.

Beyond this list, a stretch gets a span when the summary shows it as unattributed time on a real
launch. That is the standing lesson of the existing reference: a span table's holes are only
visible on a real launch.

#### Host-daemon readiness contract (`TR-D25`)

*Designer's decision (from filed request; owner may overturn).* Because
`internal/internaldaemon/internaldaemon.go` (`Run`) starts `hostservice.StartStartupTrace(args[0])`
centrally for every non-`jail-keeper` host daemon (excluding `--self-check` and
`--settings-check`), every dispatched host daemon's serving path must call
`hostservice.MarkStartupTraceReady()` at listener bind / readiness so its `service.startup` span
closes when the daemon begins accepting connections rather than remaining open until process exit.
Early startup failure before listener bind still closes the span through the deferred cleanup.

In the current tree, 11 of the 19 non-`jail-keeper` host daemons already satisfy this contract:
10 through `hostservice.serveListenerWithRequestLimit` (`internal/hostservice/hostservice.go`:
`aws-auth`, `claude-oauth-broker`, `call-broker`, `github-broker`, `git-broker`,
`host-processes`, `mcp-auth-broker`, `openai-auth-broker`, `serial`, `telemetry`) and 1 via a
direct call (`copilot-auth-broker` in `internal/copilotauth/main.go`). The remaining 8 host daemons
currently omit `hostservice.MarkStartupTraceReady()` across 5 listener readiness sites (unbuilt):

1. `internal/journald/journaldcmd.go` (`serveUnixConns`, after `net.ListenUnix` and `os.Chmod`,
   before `ln.AcceptUnix()`) — covers `journal` (`journald.Main` → `ServeFrontedUnix`) and
   `macos-log` (`journald.MacosLogMain` → `ServeMacosLogFrontedUnix`).
2. `internal/httpauthproxy/daemon.go` (`ServeListener`, before `srv.Serve`, called after
   `bindUnixSocket` in `ServeUnix`) — covers `http-auth-proxy`.
3. `internal/cli/packupgradedaemon.go` (`runPackUpgradeDaemon`, after `net.Listen("unix", ...)` and
   `os.Chmod`, before `ln.Accept()`) — covers `pack-upgrade`.
4. `internal/launchservice/listener.go` (`serveListener`, after `Listen`, alongside
   `reportReadiness`) — covers `aws-credential-adapter`, `openai-auth-adapter`, and
   `http-auth-proxy-adapter`.
5. `internal/wirebridged/boot.go` (`servePlan`, after all `listenAt` binds succeed, alongside
   `signalReady(ServiceName)`; safe as a no-op when no startup trace is active, or gated on
   `hostHalf(e)`) — covers `wire-bridge` (`wirebridged.HostMain` → `runHostHalf`).

Each of the 5 fixed listener sites must be pinned by an event-driven regression test (no sleeps or
elapsed-time pass bounds) verifying that `service.startup` closes at readiness while the daemon is
still serving, before shutdown.

**Per-site delivery boundary.** `internaldaemon.Run` is the sole production caller of
`hostservice.StartStartupTrace` across the repository (20 dispatched members: 1 excluded
`jail-keeper`, 11 already marked, 8 unmarked across the 5 sites above), and `internal/hostservice`
imports only leaf packages (`frameproto`, `jsonx`, `logstamp`, `pytext`, `svcendpoint`,
`jailtrace`, `paths`, `perf`), so none of the 5 packages has an import cycle when importing
`internal/hostservice`. Because the 5 listener sites sit in 5 disjoint packages, each site lands as
its own independent single-package change and event-driven regression test rather than widening one
daemon's fix across all 5 packages: site 1 (`internal/journald/journaldcmd.go` `serveUnixConns`,
covering `journal` and `macos-log`) lands alone on its own fence, and sites 2–5 (`http-auth-proxy`,
`pack-upgrade`, `launchservice` adapters, and `wire-bridge`) land as separate follow-up changes.

### 5.7 Limits and failure

**Store admission, not parser limits.** The retained store admits at most 50 traces, at most
1,048,576 content bytes (1 MiB) attributable to any trace, and at most 10,000,000 retained content
bytes machine-wide. Content bytes mean actual file lengths, not allocated filesystem blocks.
The host admission owner serializes admission and accounting; pure admission decisions determine
whether an effect may occur before any writer creates or extends content. Every host writer and
refresh participates. Reader bounds alone cannot enforce these ceilings.

Count metadata, lane headers/events, sanitized observations, ingestion bookkeeping, private
registry state, diagnostic/control content, and temporary or crash-left files. Empty lock files
add zero content bytes. Private content outside the trace directory is still charged.
Unattributed control content must be included in machine accounting; if safe attribution or
accounting is unavailable, decline new recording.

Admission reserves **peak physical occupancy before writing**. During replacement, both the
old file and the temporary new file count until the old content is safely removed. The same
rule applies to registry, bookkeeping, and truncation-diagnostic replacements, and to any files
needed for transactional publication. There is no transient excess allowance and no discount
for a file that is merely scheduled for deletion. If a non-destructive replacement cannot fit,
preserve the old snapshot. Previously admitted observations are not an expendable fallback.

A bounded diagnostic reserve is included in admission, with enough peak credit for every
simultaneously present copy. Public/private/control content, metadata slots, diagnostic reserves,
temporary or old copies, and crash-left content all count at physical peak, together with
outstanding credit that could become content. The fixed caps remain 50 traces, 1,048,576 content bytes (1 MiB)
per trace, 10000000 machine-wide, 10000 events per process, eight attributes per
span, 240 bytes per attribute value, and 2000 admitted jail occurrences. They are not knobs.
The attribute allowance belongs to the span, not separately to each start/end or other record
for that span. The top-level boolean `launcher_root` designation is not an attribute and grants
no additional attribute allowance. Existing wire-line bounds and partial-record handling remain
unchanged.

A truncation mark uses admitted credit only; no room preserves prior evidence and warns outside
the store. Short/torn tails remain charged. Metadata-slot credit is unavailable to event writers;
scheduled deletion, pending publication, or failed cleanup never discounts present bytes.

Admission, publication, and append serialize ownership without intentional lock or queue waits;
contention disables the affected tracing effect. Append remains synchronous and checked, with
no fsync, batching, retries, or delayed replay. A process admits at most one truncation mark when
its event cap is reached, then stops that lane; a missing root end remains visibly incomplete.
Effect failures preserve checked partial accounting and continue launch and legacy logging.
The invocation shares one warning latch, using only:
`trace lane unavailable; continue with host-perf.log and inspect trace-store admission`.
No raw path/cause is printed and no success-looking completion is fabricated.

`TracesDir` and `TraceSourcesDir` remain pure path calculations. Admission may create only their
permitted private leaf roots beneath already-existing validated ancestry. If an early fresh-host
parent is missing, tracing declines and emits the same actionable warning; provision existing
storage through the normal initialization path before a later recording attempt. Do not move
`ensureStorage` earlier, add a root-mkdir shortcut, adopt/chmod existing roots, widen mounts, or
perform extra early configuration lookup to rescue tracing. OFF performs none of these effects.

**Mint, join, handover, and prune.** A live claim is independently acquired host protection on
the exact admitted directory and lock object, preventing prune while its owner uses them.
Immediate public mint remains compatible for acts with already-final metadata; launcher pending
admission adds the recognized private registration described above. Both serialize count/byte
admission, identity registration, and initial protection without a protection gap.

A writer or refresh independently joins only while validating and claiming that same registered
identity, whether public or recognized pending. Join never creates a directory, adopts unknown
state, follows substitution, or joins an old removed lock inode. Each child/writer owns its own
claim and release; duplication, inheritance, or a parent's unlock is not independent protection.

Prune uses original start, public or pending, then trace ID as its deterministic tie-break.
It holds an exclusive claim continuously through removal and releases accounting only for
verified removal. A failed/partial removal retains the remaining charge and diagnostic state;
unknown or possibly live state is not pruned. No writer recreates an entry after pruning.
All participating launcher, keeper, build, service, preparation, and refresh owners are covered.

The launcher retains its claim throughout its invocation, including child acquisition. A child's
acquired-claim acknowledgement is required before any earlier parent release; ordinary keeper
liveness/status frames prove no such acquisition. No handover requires intentional waiting.
Store close follows every claim and writer owned by that store.

Unknown liveness, identity, locking support, or accounting means keep the trace and decline unsafe
recording. No writer, including a late child, recreates a pruned trace. These rules require changing
the current `TraceSink` missing-directory creation path; it is not already a safe join primitive.

At capacity, mint may remove safely claimable inactive traces before admitting a new one.
If live or uncertain traces prevent room, do not mint. Unsupported, incompatible, or already
over-budget stores are not automatically shrunk or deleted by this protocol. Decline new recording
and report the condition until safe accounting and room exist; refusal does not retroactively
bring legacy excess within the cap.

#### Store relocation and filesystem migration (`TR-D24`)

*Designer's decision (from the filed request; the owner may overturn this).*

Two distinct events change persisted `[dev, ino]` pairs in `.identity` and `.pending`:

1. **Same-filesystem device renumbering (reboot / APFS / volume renumbering; built in
   `4d788abc2`).** The volume's `st_dev` changes while every inode number stays identical. Matching
   persisted pairs by inode on the store root's current device (`matchesInodeOnDev`) keeps these
   entries ordinary active entries for inventory, join, publication, and prune.
2. **Cross-filesystem migration or store-root relocation (for example `cp -a`, `rsync`, `tar`, LVM,
   or btrfs migration to a new filesystem; built).** Copying the trace store assigns new inode
   numbers to the store roots and every file beneath them. Treating every pre-migration entry as
   corrupt would permanently disable trace recording machine-wide until manual deletion.

**Pure classification vs. effects.** Inventory classifies each 32-hex trace directory purely from
already-validated stat and file bytes (zero filesystem mutation during `inventory` or `Usage`):

- **Relocation predicate.** When ordinary `matchesIdentity` fails, an entry is a *migration
  candidate* only if `<id>/` is an owned `0700` directory on the public root's device, `<id>/lock`
  is an owned `0600` empty single-link regular file on the public root's device, and `<id>/.identity`
  is an owned `0600` regular file decoding strictly (`exactStoreJSON`, five keys, all five inode
  numbers nonzero) whose persisted store root or private root differs from the live store's
  (`id.Root != currentRoot` or `id.Private != currentPrivate`, covering both changed root inodes
  and changed root device IDs such as btrfs subvolume migrations whose root inode numbers coincide).
  When both `id.Root` and `id.Private` still match the live store, any mismatch in `Admission`,
  `Directory`, `Lock`, `MetaSlot`, or `SealSlot` is same-store tampering or corruption and remains
  unrecognized with admission declined.
- **Structural and seal re-verification.** A migration candidate is recognized as a *verified
  migrated-inactive* entry only when every non-inode invariant holds:
  - **Non-pending entry (no `.pending`):** `meta.json` is an owned `0600` regular file on the
    root's device (`<= MaxTraceContentBytes`) decoding valid `TraceMetadata` with `meta.Trace == id`,
    and neither `.meta-slot` nor `.publication-seal` exists.
  - **Pending or published-via-pending entry (`.pending` exists):** `.pending` passes strict 7-key
    validation (`Version == 1`, `Trace == id`, `Start > 0`, `LauncherLane == true`,
    `MetaSlotBytes == 452`, nonzero `MetaSlot` and `SealSlot` inodes); `.publication-seal` is an
    owned 33-byte regular file on the root's device; and either:
    - *published:* `meta.json` is an owned 452-byte regular file on the root's device, `.meta-slot`
      is absent, `seal[0] == 1`, `sha256(meta.json) == seal[1:]`, and `meta.json` passes
      `validPendingMetadata(id, control.Start)`; or
    - *interrupted pending:* `.meta-slot` is an owned 452-byte file of ASCII spaces on the root's
      device, `meta.json` is absent, and `.publication-seal` is 33 zero bytes.
  - All files under `<id>/` (and `private/<id>/` when present) still pass normal ownership,
    permission, same-device, and per-trace/global byte-cap checks.

**Behavior of verified migrated-inactive entries.**

- **Read-only, never joinable or publishable.** `Join`, `TraceClaim.validate`, and `PublishPending`
  keep strict `matchesIdentity` and refuse migrated entries. Pre-migration traces remain readable
  offline by `yolo trace list|show|export` (which read public metadata and lanes only) and remain
  counted toward the 50-trace and 10,000,000-byte caps.
- **Zero-write inventory and zero-overhead prune at full capacity.** Inventory never rewrites
  `.identity`/`.pending` and never deletes entries during `Usage`. When `Mint` or `MintPending`
  needs room, verified migrated-inactive entries participate in deterministic `(start, id)` prune
  ordering alongside ordinary entries; `prune` still acquires a non-blocking exclusive `flock` on
  `<id>/lock` (skipping any locked entry as live), re-verifies the entry's `.identity` bytes and
  migrated invariants before removing `private/<id>` and `root/<id>`, and invalidates `.ledger`.
  A full 50-trace / 10 MB migrated store therefore recovers on the first new `Mint`/`MintPending`
  without needing extra temporary peak bytes.
- **Fail-closed with a Happy Path message on genuine corruption.** Any entry that fails both
  ordinary recognition and migrated re-verification (missing/malformed `.identity`, same-root inode
  mismatch, broken SHA-256 seal, wrong permissions, symlink) is left untouched and declines new
  recording with `accounting unavailable`, naming the offending public entry path `<root>/<id>`
  (never the private store path), the failed condition, and a concrete manual cleanup command
  (for example `rm -rf <path>`) alongside the existing `remove unrecognized or corrupt entries`
  guidance.

**Rejected alternatives.** Silently deleting stale entries during `inventory` was rejected because
it destroys retained trace history and mutates state during read-only `Usage`. Moving migrated
entries to a quarantine directory outside the store root was rejected because it hides migrated
traces from `yolo trace` and moves bytes outside the 10 MB cap. Rewriting `.identity`/`.pending`
via temporary copies before pruning was rejected because a full 10 MB migrated store could not fit
peak temporary copies and would still decline.

**Immediate admitted writes.** An admitted host event is appended synchronously as it happens,
without `fsync`, a delayed batch, or an intentional contention wait. A failed non-blocking claim
or admission degrades tracing with one actionable warning; it does not add a 50 ms append wait
or 250 ms mint wait. The launch and legacy sink proceed independently. Append visibility is the
guarantee, not durable-storage survival.

A short or failed append is not reported as stored. Disable that lane after the first failure,
do not retry into its torn tail, and keep all physically written bytes charged. Another process
never appends to that process's lane. Failed snapshot/control publication preserves the prior
complete state. Partial temporary content remains charged until safely removed; unknown cleanup
means retain and account for it, not reuse its credit.

| When | What happens |
| :--- | :--- |
| Creation, safe join, admission, or locking fails | one bounded actionable warning; tracing degrades, the launch proceeds, and `host-perf.log` remains independent |
| A process exits through `os.Exit` or is killed | successfully appended lines required no exit flush; an unfinished start remains unfinished, and an interrupted/failed append may leave a rejected torn tail; no SIGKILL or durable-storage guarantee |
| A process reaches 10,000 trace events | stop trace-event emission and use admitted diagnostic credit for at most one `truncated` mark |
| A span carries more than 8 attributes, or a value over 240 bytes | drop the excess |
| A source is absent, stale, unsafe, malformed, or outside the read window | retain earlier sanitized evidence, admit only safely supported new evidence, and report missing, stale, or incomplete collection |
| A trace reaches 2,000 admitted jail occurrences, or source/registry limits | retain previous evidence and decline additional occurrences or registrations |
| Two independent launches use one workspace | distinct trace IDs and host directories; deliberately joined children register separate source instances within their parent's trace |
| The retained store lacks count or byte room | prune only safely claimed inactive traces; otherwise decline recording |
| A trace has unknown fields or an unreadable first line | ignore unknown fields; skip an unreadable file and identify it by basename |

The 10,000-event trace-sink limit is not a collector-memory ceiling. At the inspected pin,
`perf.Log.emit` appends to its in-memory event slice without such a ceiling. No bounded-memory
claim follows from this design's file limits, and no buffering remedy depends on that false
premise.

Attribute values remain names, counts, exit statuses, and keys yolo already prints, never
environment values, tokens, home paths, or command output. A readable mounted log root may expose
every workspace's traces, which is why exported data contains only approved names and timings.

The retained-store cap does not bound arbitrary guest-writable workspace content. Normal source
producers keep their 10,000-event limit; each source scan, source count, admitted occurrence count,
and private registry has the separate bounds in [§5.3](#53-writers-files-and-trust).
A hostile guest can exceed producer limits. Cleanup remains confined and ownership-checked;
uncertain auxiliary source content is reported and left in place, never recursively deleted.

The 10 ms host and 5 ms boot budgets remain unchanged. A non-blocking protocol is not a measured
overhead pass: benchmark and recorded on/off evidence are still required by
[§8](#8-gates-and-the-overhead-budget).

## 6. Reading a trace

A new verb, `yolo trace`, with three acts:

- `yolo trace` lists the retained traces: when, which kind, which workspace code, the startup
  window's length.
- `yolo trace show [<id>]`, defaulting to this workspace's latest launch, prints the **summary**:
  the startup window's length; each lane's share; the fifteen spans with the most time of their
  own (duration less children); every stretch of unattributed time over 100 ms, named by the
  spans on either side; spans that did not end; and the other traces that overlapped.
- `yolo trace export [<id>]` writes the timeline ([§7](#7-the-viewer-decision)).

The verb reads the trace root. Where it cannot (inside a jail with no view of the host's logs), it
says so and prints the command to run on the host.

The printed `--timing` table and its gates are unchanged. A launch that records silently names the
verb in the one line it already prints.

## 7. The viewer decision

The export writes a file for a viewer that already exists, and yolo ships no viewer of its own.
Three ways to draw a timeline were weighed:

| | Dependencies | Shows a hang | Works offline | yolo maintains |
| :--- | :--- | :--- | :--- | :--- |
| **Export a file for an existing viewer** | none | in the summary; the viewer draws the open span to the trace's end | the export yes; Perfetto's page loads from the web | two encoders |
| **Also a single-file HTML report** | none | yes, drawn as yolo chooses | yes | the encoders and a viewer |
| **OpenTelemetry Go SDK, exporting live** | 20 new modules | no | no; needs a running collector | the wiring |

**Exporting a file.** The existing plain-`encoding/json` encoders write
[Chrome trace-event JSON](https://docs.google.com/document/d/1CvAClvFfyA5R-PhYUmn5OOQtYMH4h6I0nSsKchNAySU)
for [Perfetto's UI](https://ui.perfetto.dev), and
[OTLP JSON](https://opentelemetry.io/docs/specs/otlp/#json-protobuf-encoding)
for compatible HTTP collectors. No SDK or custom viewer is added. The CLI source at EEDB
implements offline export and explicit OTLP POST; production trace collection and live refresh
remain unbuilt. This is source evidence only, not a native-runtime, real-endpoint, or overhead
pass. The command reuses those encoders without redesigning their representations.

**Command contract.**

`yolo trace export [id] [--format chrome|otlp] [-o <file>] [--otlp-endpoint <url>]`

| Argument or condition | Behavior |
| :--- | :--- |
| Explicit `id` | select that retained trace; reject an invalid or unknown ID |
| No `id` | use show's existing selection: kind `launch` in the current workspace, greatest metadata `start`, then lexicographically greatest trace ID |
| No workspace identity or matching launch | actionable failure; do not select another workspace or a preparation trace |
| No endpoint and no explicit format | Chrome JSON |
| `--format chrome` or `--format otlp` | choose that existing encoder; reject other values |
| `-o <file>` | a literal file path, not a directory, suffix rule, or stdout alias |
| No `-o` and no endpoint | JSON on stdout; diagnostics on stderr |
| `--otlp-endpoint <url>` without an explicit format | OTLP JSON, sent only to that explicit URL |
| Endpoint with explicit `chrome`, or endpoint with `-o` | argument error before sending or replacing output |
| Repeated value flags, missing values, or extra positional arguments | argument error; no output replacement or request |

Selection is based on metadata start, not latest observation or refresh time.
A readable read-only host-store view inside a jail can support offline export. When the view is
missing or unreadable, guidance is conditional on being in a jail, as for existing list/show.
Unavailable refresh preserves the last snapshot with a diagnostic; it is not an unconditional
in-jail refusal. When refresh is possible, it obeys [§5.3](#53-writers-files-and-trust) and
[§5.7](#57-limits-and-failure) before export reads a consistent committed snapshot.

For file output, require an existing parent directory and refuse symlink or nonregular targets.
Publish through an exclusive temporary file in the destination directory, with race-safe
validation and replacement. Encoding/write/close/publication failure leaves a previous regular
output intact and returns failure; no partial output is called successful. Do not create parent
directories or follow a substituted target. Explicit user-selected export files are outside the
retained-store budget. Stdout cannot be rolled back: propagate a write failure and return failure.
Success leaves stdout containing only the selected JSON representation.

**Explicit collector POST.** Validate the endpoint before any request: it must be an absolute
`http` or `https` URL with a host, no userinfo, and no fragment. Reject invalid ports, malformed
escapes, and unsupported schemes. Preserve its validated path and query exactly; do not insert
`/v1/traces`, add a suffix, or derive a different endpoint. Never echo userinfo, rejected input,
query values, response bodies, or `url.Error` verbatim.

Encode and validate the selected trace before sending. Make one HTTP POST with
`Content-Type: application/json`, using the OTLP encoder's JSON body. Use a proxy-free transport:
no environment proxy, ambient authorization, cookies, client credentials, or new credential
configuration. HTTPS uses normal server-certificate verification. No redirects, application
retries, authentication negotiation, or follow-up requests. The total request, including response
reading, has a 10-second deadline. A failed or uncertain send is not retried.

Read at most 65,536 response bytes, using one extra byte only to detect excess. An oversized,
truncated, unreadable, non-2xx, or malformed response is an export error, not unchecked success.
A success response must decode as an OTLP JSON `ExportTraceServiceResponse` object.
Decode `partialSuccess.rejectedSpans` as a nonnegative 64-bit count according to protobuf JSON:
decimal strings and valid integral numeric representations are accepted; negative,
fractional, or overflowing values are errors. Absent partial success or a zero rejected count
means no reported rejection. A nonzero count returns failure and reports only the bounded count,
never the collector's free-form error text. Unknown response fields do not become diagnostics.

On successful POST, stderr reports the accepted destination as its scheme and host only, and the
number of submitted spans; stdout contains no payload or response. Failures use bounded,
redacted categories such as validation, connection, timeout, HTTP status, response decoding, or
rejected spans. Do not print transport errors containing the URL. The file-export fallback is
`yolo trace export [id] --format otlp -o <file>` for users whose collector access needs a proxy or
credentials outside this command's authority.

Command failure returns nonzero; successful file/stdout export or a fully accepted POST returns
zero. None of these command failures affect launch success. No launch opens a tracing network
connection, and no recording or endpoint configuration key is added. These command defaults are
engineering decisions under the settled explicit-export owner ruling.

**Export representation, clarified 2026-11-19.** Encoders consume the reader's resolved graph,
without changing its span identities or parents. A nil trace or writer, an invalid required id,
a nil span/lane entry, or a negative span interval returns an error; a valid empty trace exports
empty collections. An OTLP export with duplicate span ids returns an error instead of emitting
ambiguous identities. Chrome export may retain those observations, with the reader's anomalies
in diagnostic metadata. Neither encoder invents an observed span to repair the input.

Chrome marks and notes are instant events in their process lane. OTLP marks and notes become
span events on the shortest span in that same lane whose interval contains the event; equal
intervals use the reader's stable span order. This association is an export convention, not a
new recorded parent. An event outside every span is preserved in its lane's resource attribute
`yolo.unparented_events`: a JSON string containing an array of objects with `timeUnixNano`
(decimal string), `kind`, `name`, and `attrs`. It is not drawn as a span or silently dropped.
The event's kind is retained as `yolo.event_kind` when represented as an OTLP span event.

An unfinished interval ends at the reader's trace end for display and carries
`yolo.unfinished=true`; that flag never asserts the operation finished. Export diagnostics
retain skipped-file reasons and graph anomalies without adding absolute source paths: skipped
files are named by their basename only. Encoder write failures are returned to the explicit
command, not retried or hidden. These are engineering decisions about the two representations,
not amendments to the owner's recording or export opt-ins.

**The SDK.** Measured 2026-11-19 in a scratch module importing the SDK and its OTLP HTTP exporter
at v1.47.0: `go mod vendor` produced 22 modules, 942 Go files and 19 MB, against this repository's
7 modules, 400 files and 9.5 MB; 20 of the 22 are new, gRPC and protobuf among them, and every one
would be committed under `vendor/` and compiled into `yolo`, the entrypoint and the in-jail daemon.
Weight is the smaller objection. The SDK hands a span to its exporter when the span **ends**, so a
launch that hangs exports nothing for the step it hung in, and the dangling `start` line is the
one diagnostic the existing system was built around. Its batching exporter loses what it holds on
`os.Exit`, the path the tty proxy's signal arm takes, and its unbatched one does network I/O inside
the launch. The shell on the jail side cannot use it at all.

> [!WARNING]
> "Use OpenTelemetry" reads as "import the SDK". The interoperable part is the data model and the
> wire format, and both are available without it. Importing the SDK later would replace the
> recorder that cannot fail a launch with one that can block one.

**A report page of yolo's own** could draw unattributed time as bars of its own, mark a span that
never ended, and work with no network. It is not built: it is a viewer to maintain, in JavaScript
no test here drives, and the summary already reports those things as text.

## 8. Gates and the overhead budget

**Recording is off by default.** The trace follows the existing recording gate unchanged and is
written exactly when `host-perf.log` is. The persistent switch is `perf_logging = true` in the
**user's** config. A workspace's or project's config cannot turn recording on: the validator
already refuses the key there, and the workspace is editable from inside the jail. A typed
`--timing` or `--verbose`, and the host-process variables `YOLO_TIMING` and `YOLO_VERBOSE`, record
the invocation they are given to, as they do today. An absent or unreadable user config records
nothing.

The launch prints nothing new: the table still needs a typed flag, and a silently recording launch
keeps its one line, which now names `yolo trace show`.

The jail half's lines are written whenever the launch handed the jail a trace context, and not
otherwise. `yolo-perf.log` is written on every boot, as today.

**Budget.** A recorded launch today writes about 200 host lines, measured as two header blocks of
78 to 81 and 121 or 122 lines. With the additions in [§5.6](#56-what-is-added-to-the-record)
the ceiling is 600 host events and 400 jail lines, each one short append with no sync.

| Budget | Ceiling |
| :--- | :--- |
| Wall time added to a launch's startup window, host side | 10 ms |
| Wall time added to the container's boot | 5 ms |
| Content bytes attributable to one trace, including temporary/control copies at peak | 1,048,576 bytes (1 MiB) |
| Retained content bytes machine-wide, including private/control content at peak | 10,000,000 bytes |
| Admitted retained traces | 50 |

The time ceilings are checked by a benchmark of the sink (cost per event times the event ceiling)
and by one recorded comparison of the same launch with recording on and off, entered in the
reference at landing. Neither is a test's pass condition.

## 9. Finding where the time goes

**Capturing a slow launch.** With recording on, there is nothing to do in advance. After the launch
that felt slow, on the host:

```console
$ yolo trace show
$ yolo trace export -o launch.json     # then open launch.json in the viewer
```

**Reading it.** The summary is ordered for one question each: the startup window (how slow was
it), the lanes (host, keeper or jail), the top spans by own time (what to open in the timeline),
unattributed time (what to instrument next), overlapping traces (was something else competing).

**Chipping away**, as a loop with one rule: no fix without a span that prices it.

1. **Baseline.** Record three launches of each class on the owner's host: the first launch after a
   reboot, a warm launch with nothing changed, and a launch after a fork's upstream moved. Enter
   the summaries in the reference.
2. **Close the unattributed time** until it is under 5% of the startup window. This is
   instrumentation only.
3. **Rank** spans by own time across the warm class, which is the launch paid most often.
4. **For each of the top three, state the hypothesis and the span that would confirm it,** then fix
   it as its own change, with the before and after summaries in its commit.
5. **Re-baseline** and repeat while the top span is worth a change.

[Appendix A](#appendix-a-two-measured-launches) lists what the existing record already shows.
Those are observations to confirm in step 2, and none is a diagnosis.

**What done looks like.** `yolo trace show` on a warm launch prints a startup window whose
unattributed time is under 5%; the exported file opens in the viewer with a lane for the launcher,
the keeper, each started host service and the jail; a launch killed during boot shows the step it
was in as "did not end"; a build jail's spans sit under the launch span that waited for it.

## 10. What this does not do

- It does not instrument the agent. The startup window ends at the agent's exec; what the agent
  does before its first prompt is its own.
- It does not make anything faster. Each fix is a separate change, chosen from a recorded baseline.
- It is not a profiler. It answers which step, never which function.
- It adds no metrics, no log shipping and no ambient network connection.
- It does not change the `--timing` table, the two existing files or their retention.

## 11. Alternatives considered

- **Add ids to `host-perf.log`'s lines and keep one file.** Rejected: the file is shared by every
  launch of a workspace and by two processes per launch, its retention splits on headers, and a
  build jail and a host command have no workspace to find it in.
- **Let the jail side mint ids and write the host's file format.** Rejected: it would give
  untrusted input a say in the trace's structure, and the shell writers cannot mint ids cheaply.
- **Make the scheduler a child of the launch that registered demand.** Rejected: its acts serve
  several launches and outlive all of them; overlap by time says what the user needs.
- **Convert every existing call site to explicit parents.** Rejected for now: more than a hundred sites,
  for a nesting that enclosure in time recovers in all but the concurrent cases.

## 12. Risks

| Risk | Mitigation |
| :--- | :--- |
| Enclosure in time puts a concurrent span under the wrong parent (the housekeeping slot under the child window) | the summary ranks by own time, which a wrong parent shifts but does not lose; such spans become explicit children as they are noticed |
| The jail writes misleading timings | bounded, sanitized, clamped to the trace's window, and drawn as its own lane; the host's lanes never depend on it |
| A new variable in the jail's environment is taken for a contract | it is named in the launcher's list of known launch variables, and the warning in [§5.2](#52-propagation) is pinned by a test |
| A slow launch on a machine that was not recording leaves no trace | `yolo trace show` with nothing recorded names the one user-config line that turns recording on; the next launch is traced |
| Traces fill the disk of a user who turned recording on and forgot | 50 traces and 10 MB for the machine, pruned whenever a trace is minted |
| Perfetto's page is a web page | the export is a local file, the summary needs no viewer, and the OTLP form goes to any collector the user runs locally |

## 13. What I would build, in order

1. **Identity, the trace directory and the summary.** Ids on the collector, the second sink under
   the machine-wide root with its retention, launcher-to-keeper propagation, the reader with its
   parent rule, and `yolo trace show`. This
   alone turns today's spans into a ranked list with the unattributed time named, on the next
   launch.
2. **The jail half.** Steps written as they happen, the split provisioning stage, per-program and
   per-daemon spans, the session's pass, `session.exec`, and the widened reader.
3. **The dark host stretches** from [§5.6](#56-what-is-added-to-the-record), and the build jail's
   join to its parent.
4. **The export**: the two file formats, then the endpoint flag.
5. **The baseline**, entered in the reference, and the first ranked list.

macos-user and Apple Container take every step in the same change as podman. Each step lands with
its part of the reference rewritten.

### Remaining work to reach BUILT

Every originally planned implementation slice (`u6c`–`u12`) has landed on main, but six gaps remain
between HEAD and `stage: BUILT`. Each item below is a concrete follow-up to complete (and mirror in
[`startup-tracing-plan.md`](startup-tracing-plan.md) when the plan is next refreshed); `stage: BUILT`
is stamped only after all six close:

1. **Quiet recording line names `yolo trace show` (build).** Update `noteTimingLogLocation` in
   `internal/cli/run/run.go` so that when a silently recording launch recorded a trace, the dim
   stderr line names `yolo trace show` (including the trace ID when one was published), satisfying
   [§6](#6-reading-a-trace) and [§8](#8-gates-and-the-overhead-budget). When trace admission
   declined or no trace was recorded, keep the line unchanged (naming only `host-perf.log` and
   `--timing`). Pin with a call-site test in `internal/cli/run` that exercises the production caller
   of `noteTimingLogLocation` and fails if the `yolo trace show` hint is dropped.
2. **Sink overhead benchmark — EV-TR6 first half (build).** Add a `Benchmark...` in `internal/perf`
   exercising the admitted trace sink's per-event append (complementing `BenchmarkWriterEvent` in
   `internal/jailtrace/jailtrace_test.go`). Neither benchmark is a test pass condition
   ([TR-D13](#decision-ledger)). Record the measured ns/event times 600 host events and times 400
   jail lines in `docs/reference/perf-logging.md` against the 10 ms host and 5 ms boot budgets
   ([§8](#8-gates-and-the-overhead-budget)).
3. **No-agent podman runtime integration (build).** Add serial `requireJail` tests (no `t.Parallel()`)
   under `integration/` verifying: recording off creates no trace directory; a recorded fresh launch
   yields one trace with launcher, keeper, and jail lanes that `yolo trace show` summarizes and
   `yolo trace export` writes; an attach records its intended trace/source; a fork-build child joins
   only through the hidden `--trace-context` handoff; and a boot killed mid-step shows that step as
   did-not-end. Note in the commit message that a nested jail cannot verify reachability or
   rootless-only paths.
4. **Reconcile `docs/reference/perf-logging.md` (docs).** Replace the stale `"not a tracer"` bullet
   under `## What this does not do` so it distinguishes the flat legacy `host-perf.log` from
   collected traces; re-verify its frontmatter (`verified`, `verified_commit`, and `covers` adding
   `internal/tracefile/`, `internal/jailtrace/`, `internal/cli/trace.go`,
   `internal/cli/run/invocationtrace.go`, `internal/cli/run/jailsource_ingest.go`,
   `internal/cli/preparationtrace.go`, and `internal/hostservice/trace.go`); describe the quiet line
   and sink benchmark figures; pass `scripts/vantage-check.sh`.
5. **Owner-host on/off comparison and launch baseline — EV-TR6 second half (build).** On the owner's
   host (never starting an interactive agent; no timing assertion becomes a test), record one
   comparison of the same launch with recording on and off ([§8](#8-gates-and-the-overhead-budget))
   and the baseline of three launches each of first-after-reboot, warm-unchanged, and
   fork-upstream-moved ([§9](#9-finding-where-the-time-goes) step 1,
   [§13](#13-what-i-would-build-in-order) step 5). Enter the on/off delta and nine `yolo trace show`
   summaries in `docs/reference/perf-logging.md` with date, commit, and unattributed time per class
   stated against the 5% target.
6. **Native Mac and Apple Container trace witnesses — U9 native proof (docs).** Write the witness
   list (fresh/attach source mapping, `session.exec`, private-leaf non-exposure, sandbox-account
   source location) for the owner's Mac and record executed results as a lab report under
   `docs/lab-reports/`; until run, keep native Mac and Apple Container proof explicitly owed.
7. **Completion audit (verify).** Once items 1–6 have landed, audit HEAD against this design and
   stamp `stage: BUILT` on both `docs/design/startup-tracing.md` and
   `docs/design/startup-tracing-plan.md`.

## Decision Ledger

The `OQ-TR` rows are the owner's settled rulings; the `TR-D` rows are engineering/designer
decisions (which the owner may overturn). TR-D15–25 clarify contracts without reopening
[OQ-TR1–4](#decision-ledger). All originally planned source slices (U1–U12) have landed on main;
remaining runtime-integration, benchmark, reference, owner-host baseline, and native-Mac proof items
are tracked under [Remaining work to reach BUILT](#remaining-work-to-reach-built).

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| OQ-TR1 | The timeline is an exported file for an existing viewer: Chrome trace JSON for Perfetto, and OTLP JSON. yolo ships no viewer and links no SDK | 2026-11-19 | [§7](#7-the-viewer-decision) | Built (source): Chrome/OTLP export CLI landed; no shipped viewer or SDK |
| OQ-TR2 | Recording is off by default and turned on by user-scope config (`perf_logging = true`); a workspace or project config cannot turn it on. Traces stay small by TR-D11's caps | 2026-11-19 | [§8](#8-gates-and-the-overhead-budget) | Built (source): launcher/keeper admission follows existing recording gate; quiet-line hint and integration test remain |
| OQ-TR3 | Traces are kept machine-wide, under `~/.local/share/yolo-jail/logs/traces/`, naming the workspace by short code | 2026-11-19 | [§5.3](#53-writers-files-and-trust) | Built (source): store lifecycle wired in `invocationtrace.go`; integration test remains |
| OQ-TR4 | A trace is sent to a collector only on demand, by `yolo trace export --otlp-endpoint` | 2026-11-19 | [§7](#7-the-viewer-decision) | Built (source): explicit POST export in `internal/cli/trace.go` |
| TR-D1 | `internal/perf` stays the recorder; no tracing SDK is linked | 2026-11-19 | [§7](#7-the-viewer-decision) | Built |
| TR-D2 | Ids and the parent reference use the W3C trace-context formats | 2026-11-19 | [§5.1](#51-identity) | Built |
| TR-D3 | The jail receives the context as `YOLO_TRACEPARENT`; a launcher never adopts one from its environment | 2026-11-19 | [§5.2](#52-propagation) | Built (source): `traceenv.go`, `b71d0cb31`, `a7455effa`; integration and native-Mac proof remain |
| TR-D4 | A trace is a directory with one file per writing process, each admitted line appended synchronously as it happens | 2026-11-20 | [§5.3](#53-writers-files-and-trust) | Built (source): `admittedtrace.go`, `invocationtrace.go`, `82a5803a1` |
| TR-D5 | Jail writers mint no IDs; host conversion persists random span IDs and publishes a non-destructive sanitized snapshot with matching bookkeeping | 2026-11-20 | [§5.3](#53-writers-files-and-trust) | Built (source): `jailsource_ingest.go` (`a6c3bc329`) |
| TR-D6 | Establish and persist per-source clock calibration before admission; apply ready-event differences over 50 ms before trace-window filtering | 2026-11-20 | [§5.3](#53-writers-files-and-trust) | Built (source): `jailsource_ingest.go` (`a6c3bc329`) |
| TR-D7 | A span given no parent is placed by enclosure in time within its lane; existing call sites stay flat | 2026-11-19 | [§5.4](#54-parents) | Built |
| TR-D8 | `host-perf.log` and `yolo-perf.log` keep their formats; the trace is a second sink | 2026-11-19 | [§5.3](#53-writers-files-and-trust) | Built (source): `invocationtrace.go` (`449c16ab6`) |
| TR-D9 | Scheduler acts are traces of their own, shown to a launch as overlap by time | 2026-11-19 | [§5.5](#55-work-that-is-not-a-child-of-a-launch) | Built (source): `preparationtrace.go` (`5857bc490`) |
| TR-D10 | The startup window ends at the `session.exec` mark | 2026-11-19 | [§4](#4-vocabulary) | Built (source); integration and native-Mac proof remain |
| TR-D11 | Limits: 10,000 trace events per process, 8 attributes per span, 240 bytes per value, 2,000 admitted jail occurrences per trace, 1,048,576 content bytes (1 MiB) per trace, 50 traces and 10,000,000 retained content bytes at physical peak; never prune a live trace | 2026-11-20 | [§5.7](#57-limits-and-failure) | Built (source): `tracestore.go`, `invocationtrace.go`, `jailsource_ingest.go` |
| TR-D12 | The reading verb is `yolo trace`, with list/show and explicit export | 2026-11-20 | [§6](#6-reading-a-trace) | Built (source): `internal/cli/trace.go`; quiet-line hint in `noteTimingLogLocation` remains |
| TR-D13 | The time budgets are checked by a benchmark and one recorded comparison, never by a test's pass condition | 2026-11-19 | [§8](#8-gates-and-the-overhead-budget) | Partial: `BenchmarkWriterEvent` in `internal/jailtrace`; `internal/perf` sink benchmark and owner-host on/off comparison remain |
| TR-D14 | Export preserves recorded identities and diagnostics; unparented OTLP events remain resource metadata, malformed graphs error, and no observed span is invented | 2026-11-19 | [§7](#7-the-viewer-decision) | Built (source): `chrome.go`, `otlp.go` |
| TR-D15 | Join deliberately through launch options or the validated fork-build hidden argument; each separate process owns one lane, while in-process children reuse collector/sink and an explicit parent | 2026-11-20 | [§5.2](#52-propagation) | Built (source): `48008e86a`, `1c6d0dfc9`; integration test remains |
| TR-D16 | Host-private multisource registration retains each source's workspace/setup; at most 16 instances and 4,096 registry content bytes per trace at peak. Dynamic exposure uses the existing writable `.local` anchor, without mount widening; unsafe or unavailable exposure degrades collection | 2026-11-20 | [§5.3](#53-writers-files-and-trust) | Built (source): `jailsource_ingest.go` (`a6c3bc329`); native Mac and Apple Container proof remain |
| TR-D17 | Occurrence identity is source instance plus absolute byte offset, never content equality. Pair only continuous, unambiguous source-order evidence using bounded exact original producer spelling; normalization is display-only. Matching evidence stays private, transactionally persisted, and charged at physical peak; unavailable equality means unfinished/orphan evidence, never guessed completion. Preserve random span associations, calibration, frozen explicit parents, admitted observations, and completed intervals | 2026-11-20 | [§5.3](#53-writers-files-and-trust) | Built (source): `jailsource.go` and `jailsource_ingest.go` (`a6c3bc329`) |
| TR-D18 | *Designer's decision:* Reserve all physical peak content before effects, including private/control and old/temp copies. Mint/join/prune validate one admitted directory/lock with continuous live claims; no join mkdir, delayed batching, intentional contention waits, or destructive fallback. Failed lanes stop and partial bytes remain charged (amended for relocated stores by `TR-D24`) | 2026-11-20 | [§5.7](#57-limits-and-failure) | Built (source): `tracestore.go`, `invocationtrace.go`, `ad3873cbd` |
| TR-D19 | Export uses metadata-start selection, Chrome default, literal `-o` or stdout, and explicit exact-URL OTLP POST with no proxy, ambient credentials, redirects, or retries; enforce bounded/redacted responses and typed rejection counts | 2026-11-20 | [§7](#7-the-viewer-decision) | Built (source): `internal/cli/trace.go` |
| TR-D20 | One early neutral root; actual branch commits late; designated start permits canonical reader naming without changing recorded identity, names, time, or parent | 2026-11-21 | [Early recording and late launch truth](#early-recording-and-late-launch-truth) | Built (source): `invocationtrace.go` (`449c16ab6`) |
| TR-D21 | *Designer's decision:* Recognized private pending admission protects physical metadata capacity; original owner publishes exactly seven public keys once; pending/incomplete/unavailable selection and crash retention are explicit (amended for relocated-store seal re-verification by `TR-D24`) | 2026-11-21 | [Pending admission and once-only publication](#pending-admission-and-once-only-publication) | Built (source): `tracestore.go`, `invocationtrace.go` (`449c16ab6`) |
| TR-D22 | Explicit invocation lifetime ownership covers frontend/keeper final events and once-release; actual waiting-span carrier and independent child claims; no status-frame acknowledgement or kill-flush promise | 2026-11-21 | [Caller ownership, propagation, and finalization](#caller-ownership-propagation-and-finalization) | Built (source): `449c16ab6`, `1c6d0dfc9`, `eae9da26e`, `b71d0cb31` |
| TR-D23 | Symlinked ancestors above the trace store's own root are followed, because they are the user's layout (macOS `/var`, Silverblue `/home`); a link at the store root, or at a component yolo creates beneath it, is still refused by name (no-follow). The path is never resolved in production, and the decline names the path it judged and why | 2026-11-27 | [§5.3](#53-writers-files-and-trust) | Built: `openStoreRoot`, pinned by `TestOpenTraceStoreAcceptsSymlinkedAncestorsButNotARootLink` |
| TR-D24 | *Designer's decision (from filed request; owner may overturn):* Same-FS device renumbering keeps entries active via inode-on-current-dev matching (`4d788abc2`). Across filesystem migration or store-root relocation (`id.Root != currentRoot` or `id.Private != currentPrivate`), structurally and SHA-256-seal verified entries are recognized as read-only, non-joinable, and lock-checked prune-eligible without mutating on `inventory`/`Usage`; same-root inode mismatches and corrupt entries remain fail-closed with a Happy Path message naming the offending public path and removal command | 2026-12-16 | [Store relocation and filesystem migration (`TR-D24`)](#store-relocation-and-filesystem-migration-tr-d24) | Partial: `4d788abc2` (dev renumbering) built; cross-FS migration recognition and Happy Path cleanup command unbuilt |
| TR-D25 | *Designer's decision (from filed request; owner may overturn):* Every non-`jail-keeper` host daemon dispatched by `internaldaemon.Run` (which calls `hostservice.StartStartupTrace(args[0])` centrally) must call `hostservice.MarkStartupTraceReady()` at listener bind/readiness rather than closing `service.startup` on exit; the 5 custom/launchservice listener sites covering the 8 currently unmarked daemons (`journal`, `macos-log`, `http-auth-proxy`, `pack-upgrade`, `aws-credential-adapter`, `openai-auth-adapter`, `http-auth-proxy-adapter`, `wire-bridge`) each call `MarkStartupTraceReady()` at readiness and are pinned by event-driven regression tests | 2026-12-16 | [Host-daemon readiness contract (`TR-D25`)](#host-daemon-readiness-contract-tr-d25) | Partial: 11 of 19 daemons built (`hostservice.serveListenerWithRequestLimit` and `copilotauth`); 5 listener sites covering 8 daemons unbuilt |

Note (`TR-D23`): `00a884893` was confirmed natively on macOS at `e40bb4c10` (2026-12-02: `/var`-prefixed `HOME` records a launcher lane and all three trace tests pass).

## Appendix A: two measured launches

Read on 2026-11-19 from `<workspace>/.yolo/logs/host-perf.log` and the jail's `yolo-perf.log` for
the yolo-jail workspace on the maintainer's host (podman, rootless, recording on by a persistent
opt-in). Times are seconds. "Unnamed" is time between two adjacent spans with no span over it.

| Stretch | Warm launch, 12:58 | Launch that rebuilt one fork, 01:43 |
| :--- | ---: | ---: |
| First span to `probes.done` | 0.38 | 1.48 |
| of which `runtime.ready` | 0.20 | 0.91 |
| Unnamed, `probes.done` to the workspace lock | 0.36 | 1.27 |
| `launch.fork_builds` | 4.05 | 49.54 |
| of which `preparation.build` (one build jail) | none | 46.84 |
| `launch.auto_load_image` | 0.22 | 0.31 |
| `launch.start_loopholes` (keeper) | 1.28 | 3.31 |
| Container start to the first session's spawn | 2.57 | 3.77 |
| of which pid 1's boot | 2.42 | not read |
| of which the boot step `report_durable_dir` | 2.00 | not read |
| The session's own boot pass | 0.41 | not read |
| Provisioning stage | 2.28 | 7.95 |
| **First span to the first session's spawn** | **9.26** | **60.69** |
| **Adding the session's pass and provisioning** | **about 11.9** | **about 69** |

Things the record shows and does not explain:

- **The seven fork and extension checks end one after another**, 0.55 to 0.60 s apart (0.57, 1.13,
  1.73, 2.27, 2.79, 3.35, 3.90 s after a common start), on a launch where none had anything to
  build.
- **One boot step is 2.00 s of a 2.42 s boot.**
- **Host services take 1.3 to 3.3 s to start**, as one span over eleven services.
- **Provisioning is 2.3 to 8.0 s**, as one number, with each program's row at whole-second
  resolution (one program shows 2 s, the rest 0).
- **Time before the first span is unknown**: the header is stamped to the second.

Record size: the file held 3,775 lines and 267,767 bytes across its retained runs.
