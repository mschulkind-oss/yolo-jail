---
title: "Pack-declared file diagnostics: detecting bypassed dotfiles without core agent knowledge"
date: 2026-09-18
status: deprecated
tags: [packs, diagnostics, check, dotfiles, isolation]
summary: "SUPERSEDED 2026-12-02 by agent-directory-map.md (AM-D28 / OQ-AM8, designer decision reversible by the owner). A trap is a map entry with a note (and shadows where applicable) in the directory contribution kind, evaluated at yolo check, yolo host apply and the yolo host -- preflight in the home where the agent runs."
vantage:
  status-chip: true
stage: SUPERSEDED
next: "Nothing: absorbed into agent-directory-map.md by designer decision AM-D28 (OQ-AM8, reversible by the owner)"
depends-on:
  - ../reference/agent-directory-map.md#OQ-AM8
---

# Pack-declared file diagnostics: detecting bypassed dotfiles without core agent knowledge

**Status:** 2026-12-02. **Superseded** by [`agent-directory-map.md`](../reference/agent-directory-map.md) under
designer decision [`AM-D28`](../reference/agent-directory-map.md#AM-D28) (settling
[`OQ-AM8`](../reference/agent-directory-map.md#OQ-AM8), reversible by the owner). Nothing was built from this
doc (`internal/packdecl/kinds.go` has neither `traps` nor `self_check`). Its three open questions
([`OQ-1`](#oq-1)–[`OQ-3`](#oq-3)) are closed into [`agent-directory-map.md`](../reference/agent-directory-map.md).

> **In short.** Packs should declare known bypassed or inert host dotfiles as pure data so `yolo check` can warn on them without core ever knowing an agent's name or dotfile layout.

**Needs your ruling:** None. Superseded by [`agent-directory-map.md#AM-D28`](../reference/agent-directory-map.md#AM-D28).

**Reads with:** [`agent-directory-map.md`](../reference/agent-directory-map.md) (the live authority, whose [`AM-D28`](../reference/agent-directory-map.md#AM-D28) absorbs traps as map entries with a `note`),
[`pack-declared-file-diagnostics-plan.md`](pack-declared-file-diagnostics-plan.md) (the companion seed, superseded alongside this doc),
[`../reference/pack-system.md`](../reference/pack-system.md) (what a pack declares),
[`../reference/agent-briefings.md`](../reference/agent-briefings.md) (the supported paths for agent instructions),
[`../reference/what-yolo-is.md`](../reference/what-yolo-is.md) (the core separation of concerns).

---

## 1. Context and Diagnosis

A recurring failure mode among users and coding agents is assuming that host dotfiles automatically project into isolated jail environments.

In an incident in `mschulkind/dotfiles`, an agent attempted to customize Pi's conversational behavior by writing `pi/agent/APPEND_SYSTEM.md` and deploying it to host `~/.pi/agent/APPEND_SYSTEM.md` via `rcup`. The agent assumed that:

1. Deploying the file to host `~/.pi/agent/` would make it visible inside jails.
2. The jail mounts `/home/agent/.pi` directly from host storage.
3. `APPEND_SYSTEM.md` is the canonical way to deliver Pi instructions under YOLO.

In reality (verified in [`packs/pi/pack.toml`](../../packs/pi/pack.toml) at `a0a06bbeb`):

- `packs/pi` declares `[[state]]` with `at = ".pi"` (default `scope = "workspace"`), so a jail isolates `/home/agent/.pi` per workspace under `<workspace>/.yolo/home/pi`. Host `~/.pi` is unmapped in the jail.
- `packs/pi`'s briefing expose (`[[exposes]]`, `name = "briefing"`) prepends `after = "host:.pi/agent/AGENTS.md"` into `.pi/agent/AGENTS.md` and ignores `APPEND_SYSTEM.md`.
- Deploying `~/.pi/agent/APPEND_SYSTEM.md` on the host leaves those instructions invisible in every jail (even though unconfined `yolo host` runs against host `~/.pi/agent/`).

Documentation in `configuring-the-jail` and [`agent-briefings.md`](../reference/agent-briefings.md) states this, but static diagnostics in `yolo check` can intercept users and agents before they spend time editing inert files.

### The Architectural Trap

The naive implementation is to add a check in `internal/cli/check` that probes `~/.pi/agent/APPEND_SYSTEM.md`.

**This is prohibited by YOLO's core invariant:**
> **"AGENTS ARE PACKS. Core does not know what an agent is."**

Core has no agent registry and no knowledge of Pi, Claude, Codex, or their proprietary unmanaged dotfiles. Hardcoding a check for Pi's `APPEND_SYSTEM.md` in core breaks that separation and turns core into an unmaintainable lint registry of every agent's dotfiles. The diagnostic mechanism **must be generic and declared by the packs themselves**.

---

## 2. Architectural Principles

- **P1. Packs own tool semantics; core owns evaluation.** A pack knows which host paths its tool reads, which are deprecated, and which are bypassed by jail isolation. Core evaluates declared rules uniformly.
- **P2. Zero agent-specific code in core.** Core's diagnostic engine iterates contributions across selected packs with no branching on agent names or hardcoded dotfile paths.
- **P3. Actionable diagnosis at the point of failure.** Every warning names both the bypassed path and the canonical next step ([`happy-path-principle.md`](../reference/happy-path-principle.md)).
- **P4. Observe only, never guess symlinks.** Diagnostics inspect path names with `os.Lstat`, never follow symlinks, never read file contents, never modify user files, and never refuse a launch or fail `yolo check` ([`no-symlink-guessing-principle.md`](../reference/no-symlink-guessing-principle.md)).

### Non-Goals

- **No automatic remediation.** Diagnostics never delete, move, or migrate host dotfiles.
- **No launch gating.** A trap finding is always advisory (`warn` or `note`); it never blocks a jail launch, `yolo host apply`, or `yolo check` exit status.
- **No unselected-pack scanning.** Only selected packs contribute trap rules; an empty pack selection emits nothing.
- **No content inspection under Approach A.** Declarative traps check path presence only (`exists` / `not_exists`), never file contents or symlink targets.
- **No second parallel system if `agent-directory-map` absorbs traps.** If [`OQ-AM8`](../reference/agent-directory-map.md#OQ-AM8) rules to fold traps into [`agent-directory-map.md`](../reference/agent-directory-map.md)'s `directory` contribution, this design is superseded rather than built beside it.

---

## 3. Proposed Mechanism

Two approaches allow packs to declare bypassed-file diagnostics. Both require a new contribution kind in `packdecl` (`internal/packdecl/kinds.go`, verified at `a0a06bbeb`).

### Approach A: Declarative `[[traps]]` in `pack.toml` (Designer Recommendation)

Packs declare known bypassed or inert file patterns as pure data in `pack.toml` (with the legacy `pack.json` spelling mirroring it):

```toml
[[traps]]
path = "~/.pi/agent/APPEND_SYSTEM.md"
condition = "exists"
level = "warn"
summary = "Detected ~/.pi/agent/APPEND_SYSTEM.md — bypassed in YOLO jails"
remedy = "YOLO isolates /home/agent/.pi per workspace. Deliver Pi instructions to jails and host alike via a pack [[briefing]] with to = \"pi/briefing\" or host ~/.pi/agent/AGENTS.md."
```

When `yolo check` runs on the host, core collects `traps` contributions across selected packs, resolves `~/` against host `$HOME`, probes each path with `os.Lstat`, and emits check rows — following the same observe-only host-home pattern already implemented by `sectionHostRetiredFiles` in [`internal/cli/check/section_hostretiredfiles.go`](../../internal/cli/check/section_hostretiredfiles.go).

### Approach B: Executable `[[self_check]]` Scripts

A pack contributes an executable script that `yolo check` runs:

```toml
[[self_check]]
cmd = "scripts/check-traps.sh"
```

The script runs during `yolo check` and emits graded diagnostic lines (`WARN:`, `NOTE:`, `OK:`).

> [!WARNING]
> **`self_check` is a new contribution kind, just as `traps` is — Approach B does not reuse an existing pack facility.** `packdecl`'s contribution set is closed (`packdecl.KnownKinds()`, 25 kinds derived from `footprints` in [`internal/packdecl/kinds.go`](../../internal/packdecl/kinds.go), with two retired kinds: `requires` and `launch`) and carries neither `traps` nor `self_check`.

The executable self-check that *does* ship is a **loophole manifest's `doctor_cmd`** — invoked by `yolo check` through `loopholes.Set.RunDoctorChecksWithSettings` ([`internal/cli/check/sections_loopholes.go`](../../internal/cli/check/sections_loopholes.go), sharing the origin gate of `Set.RunDoctorChecks` in [`internal/loopholes/runtime.go`](../../internal/loopholes/runtime.go)) and graded line by line by `reportSelfCheckLines`. Two properties of that seam make it unsuitable for bypassed-dotfile traps:

- **Activation-gated.** `yolo check` runs a `doctor_cmd` only for a loophole that is enabled and whose `requires` are met; otherwise the row renders `disabled` or `inactive` and the command never runs. A bypassed dotfile is inert regardless of whether any loophole is enabled, so the diagnostic must fire on pack selection.
- **Loophole-bound.** A pack with no loophole has nowhere to attach a `doctor_cmd` — and `packs/pi` ([`packs/pi/pack.toml`](../../packs/pi/pack.toml)), the motivating case, ships no loophole.

So the comparison in [§4](#4-evaluation-of-alternatives) is new-kind versus new-kind. Approach B additionally requires an execution seam and an origin gate for fetched packs' scripts (`doctor_cmd` sets the precedent: an unapproved pack's command returns `RC == nil` with a refusal note, rendered as withheld rather than silently skipped, which Approach B would have to re-implement).

---

## 4. Evaluation of Alternatives

| Dimension | Approach A: Declarative `traps` | Approach B: Executable `self_check` |
| :--- | :--- | :--- |
| **Purity** | Pure TOML/JSON data; hermetic, inspectable, fast | Executable script/binary; requires interpreter |
| **Performance** | Instant (one `os.Lstat` per rule in Go) | Subprocess spawn per pack |
| **Extensibility** | Path-presence conditions (`exists`, `not_exists`) | Arbitrary logic (content inspection, external probes) |
| **Security** | Safe to evaluate without running pack code | Executes pack code; needs an origin gate |
| **New vocabulary** | One new contribution kind | One new contribution kind, plus execution seam and origin gate |
| **Verdict (designer proposal)** | **Recommended** (pending [`OQ-1`](#oq-1) and [`OQ-AM8`](../reference/agent-directory-map.md#OQ-AM8)) | Rejected as overkill for dotfile-existence checks |

---

## 5. Behavioral Specification

The contract below specifies Approach A (the designer's recommended mechanism; superseded by [`agent-directory-map.md#AM-D28`](../reference/agent-directory-map.md#AM-D28)).

### 5.1 Pure Planning vs. Effectful Evaluation

- **Pure planning (manifest validation + collection):**
  1. `packdecl.Validate` validates each `[[traps]]` entry at load time: `path` must be non-empty, must begin with `~/` (or a workspace-relative path with no leading `/` if [`OQ-3`](#oq-3) selects option B), and must contain no `..` traversal segment; `condition` must be `"exists"` or `"not_exists"` (default `"exists"`); `level` must be `"warn"` or `"note"` (default `"warn"`); `summary` and `remedy` must both be non-empty.
  2. In a jail, `DecodeTolerant` skips unknown kinds as usual so older builds still boot.
  3. Across selected packs, rules are collected in pack selection order, then declaration order within each pack.
- **Effectful evaluation (`yolo check`):**
  1. Skip host-`$HOME` rules silently when running inside a jail (`o.inJail()`) or when `paths.Home()` is empty, because host `$HOME` is not mounted in a jail.
  2. For each rule, resolve `~/` against `paths.Home()` and call `os.Lstat` (never `os.Stat`, never `os.Readlink`, never open the file).
  3. `exists` matches any directory entry present at that name (regular file, directory, or symlink, including a dangling symlink). `not_exists` matches only `os.ErrNotExist`.

### 5.2 Degenerate Inputs, Failure Paths, and Ordering

| Case | Behavior |
| :--- | :--- |
| **Zero selected packs or zero rules** | Silent — emit no section header and no rows (matching `sectionHostRetiredFiles`). |
| **Unresolved packs** (`!o.selectedPacksKnown`) | Silent — skip trap evaluation. |
| **No rules trigger** | Silent — emit no section header. |
| **Duplicate rules across packs** | Deduplicate by `(resolvedPath, condition, summary)` keeping first-selected pack; distinct remedies for the same path both emit in deterministic pack order. |
| **`os.Lstat` returns a non-`ENOENT` error** (e.g. `EACCES`) | Do not fire the trap or crash `yolo check`; emit a single `note` naming the path and error so an unreadable parent directory is visible. |
| **Pre-existing dotfiles or packs** | Existing packs without `[[traps]]` are unaffected; existing host dotfiles are observed only and never modified. |
| **Concurrency and state ownership** | Strictly read-only, single-pass, no persistent state written; concurrency hazards do not arise. |
| **Exit code** | Trap findings (`warn` / `note`) never cause `yolo check` to exit non-zero on their own. |

### 5.3 What Done Looks Like

If built as a standalone mechanism (i.e. if [`OQ-AM8`](../reference/agent-directory-map.md#OQ-AM8) does not absorb it):

1. On a host with `pi` selected and `~/.pi/agent/APPEND_SYSTEM.md` present, `yolo check` prints a warning naming `~/.pi/agent/APPEND_SYSTEM.md` and its canonical replacement (`[[briefing]]` with `to = "pi/briefing"` or `~/.pi/agent/AGENTS.md`), without modifying the file.
2. When `pi` is not selected, or `~/.pi/agent/APPEND_SYSTEM.md` is absent, `yolo check` prints no trap section.
3. Inside a jail, `yolo check` does not probe host `$HOME` traps.
4. Core packages (`internal/packdecl`, `internal/packload`, `internal/cli/check`) contain zero references to `pi` or `APPEND_SYSTEM.md`.

---

## 6. Open Questions

None. All three questions closed on 2026-12-02 into [`agent-directory-map.md`](../reference/agent-directory-map.md)
under designer decision [`AM-D28`](../reference/agent-directory-map.md#AM-D28) (settling
[`OQ-AM8`](../reference/agent-directory-map.md#OQ-AM8), reversible by the owner).

---

## 7. Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="decision-ledger"></a><a id="oq-1"></a>[`OQ-1`](#oq-1) | *Closed into [`agent-directory-map.md#AM-D28`](../reference/agent-directory-map.md#AM-D28) (designer decision, 2026-12-02, reversible by the owner).* Declarative data in `pack.toml`, as entries with a `note` under the `directory` kind (no separate `traps` or `self_check` kind) | 2026-12-02 | [`agent-directory-map.md#AM-D28`](../reference/agent-directory-map.md#AM-D28) | — |
| <a id="oq-2"></a>[`OQ-2`](#oq-2) | *Closed into [`agent-directory-map.md#AM-D28`](../reference/agent-directory-map.md#AM-D28) (designer decision, 2026-12-02, reversible by the owner).* Evaluated in `yolo check` (host and in-jail), `yolo host apply`, `yolo host --` preflight, and `yolo pack map` | 2026-12-02 | [`agent-directory-map.md#each-verb`](../reference/agent-directory-map.md#each-verb) | — |
| <a id="oq-3"></a>[`OQ-3`](#oq-3) | *Closed into [`agent-directory-map.md#AM-D28`](../reference/agent-directory-map.md#AM-D28) (designer decision, 2026-12-02, reversible by the owner).* Evaluated in the home where the agent runs (host `$HOME`, macos-user sandbox home, or in-jail `/home/agent`), never host-side over a container jail's sidecar | 2026-12-02 | [`agent-directory-map.md#where-the-map-is-evaluated`](../reference/agent-directory-map.md#where-the-map-is-evaluated) | — |
