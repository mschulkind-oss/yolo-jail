---
title: "Scoped broker policy: policy model and scope matching"
status: accepted
stage: CURRENT
verified: 2026-12-26
verified_commit: 19c8f5116
covers:
  - internal/brokerpolicy/
  - internal/loopholedecl/callbroker.go
  - internal/loopholedecl/brokered.go
  - internal/config/defaultcallroots.go
  - internal/config/scopedbrokerpolicy.go
  - internal/config/callbrokerpolicy.go
  - internal/config/readableallow.go
  - internal/config/readablenamed.go
  - internal/config/readablescope.go
tags: [brokers, policy, scopes, matching, config]
summary: "Rule layers, ceiling never precedence, declaration-owned exact and segment scope matching, read cells, classifier version negotiation, and TOML spelling."
---

# Scoped broker policy: policy model and scope matching

**Status:** Verified 2026-12-26 against `19c8f5116`.

The pure policy engine (`internal/brokerpolicy`) decides each classified operation from two independent layers — the host user's ceiling and the gate-approved workspace ask — using declaration-owned string matching and a total specificity order. It performs no I/O, admits no resources, and contains no source-specific branches.

## Rule layers and precedence

A rule is *(scope, cell or `read`, value)* in either the **ceiling** (user config only) or the **ask** (gate-approved workspace config). Write cells keep their tables (`working_set`, `review_requested` where declared, and `all`), shipped defaults, and the per-scope invariant `working_set ≥ all` (`never < absent < on_request < always` in the ceiling). Read cells have no tables and ship no defaults; literal `read` stands for every read cell of the source at that scope, and a cell-named line is more specific than `read` at the same scope.

Within each layer, the rule whose applying scope is **most specific** governs and is final for that layer. A scope without a line for the operation's cell does not stop lookup; search continues to the next broader scope up to the source scope. Thus a narrower `never` or `false` refuses under a broad allowance, and a narrower `always` runs under a broader `never` (bounded by the ceiling).

Within a single ceiling scope (`brokerpolicy.CeilingValue` and `config.ScopedBrokerCeilingValue`), a cell resolves in four steps:

1. `never` names the cell's own token (`all.<cell>`, `read.<cell>`): value is `never`.
2. No `never` token at this scope covers the cell: baseline resolution applies — `always` if any covering token (cell, table, or kind) is in `always`, else `on_request` if any is in `on_request`, else absent. A token in both `always` and `on_request`, or broad `always = ["all"]` beside `on_request = ["all.<cell>"]`, resolves to `always`.
3. `never` names a broader table or kind token (`all`, `read`) while `always` or `on_request` names the cell's own token: the higher of those two lists wins ("refuse everything here except this cell").
4. Otherwise: `never`.

A `never` token covers only what it names; unlike `always` and `on_request`, `never = ["all"]` does not automatically cover `working_set`. Placing the same token in `never` and in `always` or `on_request` at one scope is a load error. `never` is valid only under operation-broker tables (`[allow.<source>]`, `[scopes.<alias>.allow]`, `[repos.<alias>.allow…]`); on non-operation packs it remains an unknown key.

## Combining ceiling and ask

`brokerpolicy.Combine` combines the governing ask and governing ceiling for one operation:

| Governing ask ↓ / ceiling → | Absent at every scope | `never` | `on_request` | `always` |
| :--- | :--- | :--- | :--- | :--- |
| `false` | `refuse` | `refuse` | `refuse` | `refuse` |
| `"ask"` | `refuse` | `refuse` | `ask` | `ask` |
| `true` (after gate `y`) | `refuse` (reported at load) | `refuse` (reported at load) | `run` | `run` |
| Absent | `refuse` | `refuse` | `ask` | `run` |

Both absent ceiling and `never` refuse and file nothing; they differ only during scope search (`never` stops search). Shipped write defaults (such as GitHub working-set comments/edits) need no ceiling token unless a governing `never` refuses them.

Read and write lines never imply each other: a read rule neither grants nor refuses writes. On a marked launch (`NeverAware` / `scoped/1`), read authority is no longer a precondition for writes, while legacy records (`legacy/1`) retain the read on-switch until a gate approval marks them and discloses held-back writes as added lines.

> [!WARNING]
> **`/2` fallback:** A call-broker jail launched by an older yolo keeps `yolo.call-broker-launch/2`, whose input freezes its asks ([Live policy snapshots and `config apply`](lifecycle-and-routing.md#live-policy-snapshots-and-config-apply)). For those jails, `config.CallBrokerCurrentCeiling` and `config.CallBrokerReadNeverRefuses` apply any scoped `never` (or narrower `on_request` under broad `always`) across the whole source, so live calls may over-refuse but never silently widen past a scoped `never`. Fresh launches write `/3` and read their asks from the policy snapshot, so this fallback does not apply to them.

## Declaration-owned scope matching

A `[call_broker]` manifest declares its matching mode under `[call_broker.scope]` (`loopholedecl.CallBrokerScope`), included in the declaration hash. Legacy manifests cannot declare it and default to `exact`.

- **`exact`** (default): scope *S* contains chain ID *B* iff *B* is byte-identical to *S*. Ancestry comes solely from the classifier's reported chain.
- **`segment`**: requires a single printable ASCII non-alphanumeric `separator` and a non-empty `anchors` list where no anchor prefixes another. Every scope string must start with exactly one anchor (the anchor alone is valid). *S* contains *B* iff *B == S* or *B* starts with *S* and either *S* ends with `separator` or the next byte of *B* is `separator`.

Comparisons are strictly raw bytes: no case folding, percent-decoding, Unicode normalization, dot-segment resolution, or whitespace trimming. Thus `s3://b` and `s3://b/` are distinct scopes (`s3://b/` is narrower).

**Total specificity order (`ScopeMatcher.ApplyingScopes`):** among scopes containing at least one ID in the operation's chain, the lowest chain index (counting from the operation's own resource) is most specific; ties at the same chain position break by longer scope string; the source scope is least specific. Duplicate byte-identical *(source, resource)* aliases in one layer are rejected at load, so lookup never ties. Rules, routes, and `yolo check` share this one matcher.

Native `git` and `github` sources do not use `[call_broker.scope]`: `[repos.<alias>]` applies only after native admission proves the remote (exact URL / equivalent endpoint for `git`, approved repository for `github`), then matches by repository identity.

## Read cells and classifier protocol upgrade

A `[call_broker]` cell may declare `kind = "read"` (TOML-only, no `tables`, no `default`, optional `max_for`). Literal `read` is permanently rejected as a cell name. `callbroker.Classifier.normalizeOperations` and `brokerpolicy` handle three cardinalities:

- **Zero declared read cells:** derives one **implicit read** if the manifest has a `read` grant kind (unhashed, so unchanged manifests trigger no gate prompt; timed entries use `call:read`). With neither read cells nor a `read` grant kind, every read line is a load error and every read is refused.
- **One declared read cell:** uncelled reads map to that cell; named reads must match it.
- **Many declared read cells:** uncelled reads are refused as a pack bug; named reads must match a declared read cell.

Every generic classification starts on `yolo.call-broker-classifier/1`. A classifier may advertise `yolo.call-broker-classifier/2` on its `/1` shipped-shape reply; core never remembers advertisements across calls and never sends rules, routes, or credentials to the classifier:

- **Typed-read upgrade:** when the declaration has explicit read cells and the `/1` reply advertises `/2` with a read or lookup, core validates the provisional reply's shape, argv, stdin hash, chains, lookups, and write cells, discards it without executing any lookup or effect, and re-runs once on `/2` with empty facts.
- **Withheld-lookup continuation:** for an advertising classifier whose bound lookup is withheld by read policy, core continues on `/2` carrying the fact with `status: "withheld"` and no value. A non-advertising `/1` classifier with a withheld lookup fails closed (`WithheldFactError`).

## TOML spelling and validation

- **Call-broker scopes:** `[scopes.<alias>]` with `source` and `resource`, ceiling lists in `[scopes.<alias>.allow]`, workspace asks in `[scopes.<alias>.requests]` (and `read`, `all`, `working_set` tables). Naming `git` or `github` under `[scopes]` is a load error pointing to `[repos.<alias>]`.
- **Native scopes:** `[repos.<alias>.allow.github]` / `[repos.<alias>.requests.github]` accept `read` and `never`; `[repos.<alias>.allow]` / `[repos.<alias>.requests]` accept Git's read token.
- **Native read word:** a `[brokered]` manifest's `read_capability` (`fetch` for `git`) and literal `read` map to one internal token; writing both in one scope and layer is a load error, and `read.<cell>` on a single-read-cell native source is refused naming the shipped word.
- **Editing verbs:** `yolo allow` and `yolo request` support call-broker cells (`all.<cell>` requests auto-elevate `working_set` so `working_set ≥ all` holds); scoped tables and `never` lists use `yolo config set` / `yolo config add`.
- **Unselected sources:** scopes in shared user config for a pack not selected in the current workspace are not validated and stay inert (`yolo check` reports them without starting any classifier or host binary).

## User-derived default roots

For any selected `[call_broker]` pack in `scope.roots = "declared"` mode ([`AR-D1`](README.md#AR-D1)), host-user-authored `[scopes.<alias>]` standing-read scopes supply **read-only default admission roots** without requiring per-workspace `[call_roots]` entries ([`OQ-AR1`](README.md#OQ-AR1), [`OQ-AR2`](README.md#OQ-AR2)):

- **Offline manifest root grammar (`[call_broker.scope].root_patterns`, [`AR-D2`](README.md#AR-D2)):** A pack manifest may declare optional anchored RE2 patterns (`^...$`, `json:",omitempty"`, compiled at decode time in `loopholedecl`). `CallBrokerScope.AdmitsRootCandidate` accepts a candidate resource iff it passes `ValidCallBrokerRoot`, is not byte-equal to a bare anchor in `anchors`, and matches at least one compiled pattern when `root_patterns` is non-empty. Legacy JSON manifests reject `"root_patterns"`, manifests omitting it keep their exact `CallBrokerDeclarationHash`, and non-root resources stay valid policy-only scopes that are never widened or repaired.
- **Eligibility (`ProjectDefaultCallRoots` / `DefaultCallRoots`, [`AR-D3`](README.md#AR-D3)):** Multi-resource `resources = [...]` entries are evaluated individually in deterministic `(alias, resource)` order with user-config file/line provenance. A user-layer (`ceiling`) scope qualifies iff `allow.always` grants broad `"read"` or at least one explicit `"read.<cell>"` (including alongside write tokens in `always`) and `brokerpolicy.CeilingValue` across the pack's declared read cells leaves at least one read allowance active (not overridden by covering `never` at that same scope). `on_request`-only, `never`-only, and write-only user scopes never produce default roots; scopes for unselected packs stay inert.
- **Composition and workspace precedence (`ComposeCallRoots`, [`AR-D4`](README.md#AR-D4)):**
  - Exact duplicates between workspace-approved `[call_roots]` and user-derived defaults deduplicate to one **workspace-approved** root (upgrading admission from read-only default to full workspace-approved).
  - Any user default strictly covered by a workspace-approved prefix ancestor via `callRootCovers` (including segment-mode `s3://<bucket>` and `s3://<bucket>/` equivalence) is **suppressed** from the classifier's root list while its `[scopes.<alias>]` policy rules remain active, preserving workspace writes and timed approvals bound to the covering root.
  - When a user default is broader than a workspace-approved descendant, both remain active with disjoint origins so classifier longest-prefix selection preserves workspace authority on the descendant while sibling paths admit reads only.
- **Workspace narrowing:** Because user (`ceiling`) and workspace (`ask`) `[scopes.<alias>]` layers validate independently, a workspace refuses reads on a user-derived default root by writing a full workspace `[scopes.<alias>]` block repeating `source` and `resource` with `[scopes.<alias>.requests] read = false`. Writing `[call_roots] <source> = []` resets only project-layer `call_roots` and does not mutate user defaults.
- **Disjoint read-only admission ([`OQ-AR2`](README.md#OQ-AR2)):** `Roots` / `brokerscope.File.Repos` hold workspace-approved roots strictly, and `DefaultReadOnlyRoots` holds non-suppressed user-derived defaults strictly. `callbroker.Classifier.validateChain` admits reads against either list; `refuseDefaultOnlyWrite` refuses any write whose terminal root is absent from `Roots` with a typed `*ReadOnlyDefaultRootError` naming `yolo config add call_roots.<source> <root> --project` and `yolo config apply` across `act`, `evaluate`, `ask`, `revalidate`, and `resolveAndRun` (executing no host command and filing no pending request). Post-write creation extraction (`ExtractCLIJoined` / `joinCreated` in `internal/callbroker/joined.go`) intentionally passes and validates workspace-approved `c.Roots` only (`DefaultReadOnlyRoots: nil`), rejecting any joined chain rooted solely in a read-only default.

## What scope matching is not

Scope matching never admits an operation (only the approved-root chain proof admits, and a user-derived default root admits reads only, per the [root vocabulary](README.md)), never runs pack code or host binaries during config load/`yolo check`/`yolo config why`, never normalizes URLs, and never parses new TOML scope keys in legacy JSONC config files.

## Current values

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Scope/text length bound | Non-empty valid UTF-8, `<= 1024` bytes, no NUL/controls | `brokerpolicy.ValidateText` (`internal/brokerpolicy`) |
| Default nesting mode | `"exact"` when omitted | `brokerpolicy.NewScopeMatcher`, `loopholedecl` |
| Segment separator rule | Exactly 1 printable ASCII non-alphanumeric byte | `brokerpolicy.NewScopeMatcher` (`internal/brokerpolicy`) |
| Generic cell duration syntax | Positive integer + `s`, `m`, or `h` (non-zero) | `loopholedecl.validDuration` (`internal/loopholedecl`) |
| Policy model markers | `legacy/1`, `scoped/1` | `brokerscope.PolicySnapshot.Model` (`internal/brokerscope`) |
| Classifier wire versions | `yolo.call-broker-classifier/1`, `/2` | `callbroker.typedClassifierVersion` (`internal/callbroker`) |
| Read description cap | `<= 512` bytes, terminal-safe | `callbroker.Classifier.normalizeOperations` (`internal/callbroker`) |
| Manifest `root_patterns` | Anchored RE2 (`^...$`), `json:",omitempty"`, compiled at decode | `loopholedecl.CallBrokerScope.AdmitsRootCandidate` (`internal/loopholedecl`) |
| Default-root wire key | `default_read_only_roots,omitempty` (disjoint from `roots`/`repos`) | `callbrokerinput.Launch`, `brokerscope.PolicySnapshot`/`File`, `callbroker.CLIInput`/`httpClassifierInput`/`AccessStatus` |

## Where the code lives

| Component | Package and anchors |
| :--- | :--- |
| Pure matcher, precedence, combination, table selector | `internal/brokerpolicy` (`ScopeMatcher`, `Policy`, `CeilingValue`, `Combine`, `Decide`) |
| Declaration schema, hashing, read cells, scope/context/`root_patterns` blocks | `internal/loopholedecl` (`CallBroker`, `CallBrokerScope`, `AdmitsRootCandidate`, `CallBrokerCell`, `Brokered`) |
| TOML extraction, default-root projection/composition, validation, live fallback | `internal/config` (`ScopedBrokerScope`, `ProjectDefaultCallRoots`, `ComposeCallRoots`, `ScopedBrokerCeilingValue`, `CallBrokerCurrentCeiling`, `ResolveReadableAllowance`) |
| Typed `/1`→`/2` classifier decode, read-only default enforcement, and workspace-only extraction | `internal/callbroker` (`decodeReadDescriptors`, `normalizeOperations`, `refuseDefaultOnlyWrite`, `ReadOnlyDefaultRootError`, `ExtractCLIJoined`, `ClassifyCLI`) |
