---
title: "Open-source hygiene: the four calls the 2026-09-26 audit left the maintainer"
date: 2026-11-12
status: accepted
stage: BUILT
next: "None — all four decisions are built or kept (revisit OS-D4 / internal/hostmigrate when preparing v1.0.0)"
tags: [plan, open-source, hygiene, release]
summary: "On 2026-09-26 an open-source hygiene audit of this repository, run with the open-source-project skill, left four decisions to the maintainer. All four (OQ-OS1 to OQ-OS4) are settled as designer decisions OS-D1 to OS-D4 (2026-12-02, reversible by the owner) and built: docs/research/ swept, personal scratch entries removed from .gitignore, Justfile's omission of last-release documented in docs/reference/release-process.md, and internal/hostmigrate kept until v1.0.0."
---

# Open-source hygiene: the four calls the 2026-09-26 audit left the maintainer

**Status:** 2026-12-02 — MEASURED: all 65 files under `docs/research/` swept (one personal repo reference anonymized in `docs/research/git-broker-url-coverage.md`, zero other private details), `.research/` and `/scratchpad/` removed from `.gitignore` (`TestEveryBuildableBinaryIsIgnoredAtTheRoot` and `TestRootIgnoreNamesNoRetiredBinary` green), `Justfile`'s omission of `last-release` recorded in `docs/reference/release-process.md`, and `scripts/vantage-check.sh` green on all three edited docs. All four leftovers from the 2026-09-26 `open-source-project` audit (originally recorded in row 67 of that day's roadmap, commit `5b6ff7f26`) are settled as **designer decisions** ([OS-D1](#OS-D1)–[OS-D4](#OS-D4), reversible by the owner) and complete; `OS-D4` keeps `internal/hostmigrate` until `v1.0.0`.

> **In short.** Because the 2026-09-26 audit report lives outside this repository, the four open
> calls were settled from what the tree shows and executed: `docs/research/` has been swept for
> private details, personal scratch-dir entries have been removed from the committed `.gitignore`,
> `docs/reference/release-process.md` records why `Justfile` omits `last-release`, and
> `internal/hostmigrate` stays until `v1.0.0`.

**Needs your ruling:** None. ([OS-D1](#OS-D1)–[OS-D4](#OS-D4) are settled as designer decisions
that the owner may overturn.)

**Reads with:** [`release-process.md`](../reference/release-process.md) (the exact-commit pre-tag
release gate referenced by [OS-D3](#OS-D3)).

---

## Settled decisions (OS-D1 to OS-D4)

All four decisions below are **designer decisions (2026-12-02, reversible by the owner)**, verified
against the tree at `755525af1`.

1. **Sweep every doc under `docs/research/` for private details ([OS-D1](#OS-D1), settling
   [OQ-OS1](#OQ-OS1) — Option B, built).**
   - **Context:** Of the 21 files under `docs/research/` at `5b6ff7f26` (2026-09-26), only 4 still
     exist (`agent-safehouse.md`, `extension-model-defaults.md`, `local-model-endpoints.md`,
     `macos-support-matrix.md`), and dozens of newer research docs have been added since. Waiting on
     an out-of-repo report to name one 2026-09-26 doc leaves the rest unchecked.
   - **Scope:** Walk every file under `docs/research/` (including subdirectories such as
     `message-rewrites/` and advisory directories).
   - **What counts as private (redact or remove):** employer domains or work emails, personal email
     addresses, private hostnames or internal IPs, private repository or internal issue/ticket URLs,
     real personal local paths (`/Users/<realname>`, `/home/<realname>`), tokens/secrets/account
     IDs, or non-public internal project names.
   - **What stays:** public GitHub organizations/handles (`mschulkind-oss`, upstream authors),
     generic placeholder paths (`/home/agent`, `/home/u`, `/Users/_yolojail`, `/Users/_yolo`,
     `/Users/x`, `/Users/<user>`), public upstream URLs, and public technical findings.
   - **Disposition:** Redact or anonymize any private detail in place while preserving the technical
     content; delete a file only if it is wholly private with no public technical value (updating
     any inbound doc links). If the sweep finds zero private details, record that measured result
     when marking `OS-D1` built.
   - **Done looks like:** `docs/research/` contains no private details under the rules above, and
     `scripts/vantage-check.sh docs/` passes after any edits or removals.

2. **Remove `.research/` and `/scratchpad/` from the committed `.gitignore` ([OS-D2](#OS-D2),
   settling [OQ-OS2](#OQ-OS2) — Option A, built).**
   - **Context:** `.gitignore` still ignores `.research/` and `/scratchpad/` (under the comment
     `# audit/test scratch artifacts (reviewer-created; never commit)`). No tool, script, or test in
     this repository writes to either directory.
   - **Change:** Delete the `.research/` line, the `/scratchpad/` line, and the two-line comment
     block immediately above `/scratchpad/` from `.gitignore`.
   - **Forbidden behavior:** Do not remove `.tillr/` or any repository-tooling ignore entry
     (including the root-binary list pinned by `internal/entrypoint/rootbinaryignore_test.go`), and
     never modify a user's global gitignore or `.git/info/exclude` — maintainers or contributors who
     use local scratch directories configure those outside the repository.
   - **Done looks like:** `.gitignore` no longer lists `.research/` or `/scratchpad/`, and
     `go test -run 'TestEveryBuildableBinaryIsIgnoredAtTheRoot|TestRootIgnoreNamesNoRetiredBinary' ./internal/entrypoint`
     stays green.

3. **Do without a `last-release` recipe and record why ([OS-D3](#OS-D3), settling
   [OQ-OS3](#OQ-OS3) — Option B, built).**
   - **Context:** `Justfile` has `release` (taking no version argument per `PTG-D3`, reading
     `CHANGELOG.md`'s newest dated section via `scripts/release-version.sh`, and dispatching
     `release-request.yml`) and no `last-release`. [`release-process.md`](../reference/release-process.md)
     already lists the read-only inspection commands (`git ls-remote origin refs/tags/vVERSION`,
     `gh run list`, `gh run view`, `gh release view`) under *Partial state and validation limits*.
   - **Change:** Keep `Justfile` without a `last-release` recipe, and add a short note to
     [`docs/reference/release-process.md`](../reference/release-process.md) stating why: yolo-jail's
     release flow is its own workflow-dispatched pre-tag gate driven by `CHANGELOG.md` and
     `just release`, and read-only inspection uses the explicit `git`/`gh` commands already
     documented there rather than a template wrapper recipe.
   - **Done looks like:** `docs/reference/release-process.md` records the omission, and
     `scripts/vantage-check.sh docs/reference/release-process.md` passes.

4. **Keep `internal/hostmigrate` and revisit retirement at `v1.0.0` ([OS-D4](#OS-D4), settling
   [OQ-OS4](#OQ-OS4) — Option B, no build change owed).**
   - **Context:** `CHANGELOG.md` is at `v0.20.1` (2026-11-25). `internal/hostmigrate` (`LegacyNames`:
     `yolo`, `yolo-ps`, `yolo-host-processes`, `yolo-claude-oauth-broker-host`) is invoked by
     `scripts/matched-bundle.py` via `yolo internal migrate-host` during `just install`, and
     `scripts/launcher-slot.py` mirrors `LegacyNames` (pinned by
     `scripts/test_launcher_slot.py:test_legacy_names_are_hostmigrates`). On a clean host it is
     idempotent and prints nothing.
   - **Decision:** Keep `internal/hostmigrate`, `yolo internal migrate-host`, and the legacy-slot
     classification in `scripts/launcher-slot.py` for now; revisit retirement when preparing
     `v1.0.0`. No code change is owed today.

---

## Open Questions

None. Every filed question is settled in the [Decision Ledger](#decision-ledger)
([OQ-OS1](#OQ-OS1) / [OS-D1](#OS-D1) through [OQ-OS4](#OQ-OS4) / [OS-D4](#OS-D4) are settled as
designer decisions that the owner may overturn).

---

## Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OS-D4"></a><a id="OQ-OS4"></a>OS-D4 ([OQ-OS4](#OQ-OS4)) | *Designer decision (2026-12-02, reversible by the owner; no build change owed).* **Option B — keep `internal/hostmigrate` (`yolo internal migrate-host` and `scripts/launcher-slot.py`'s `LegacyNames` mirror) for now, and revisit retirement at `v1.0.0`.** It is small, idempotent, and silent on a clean host while still protecting any straggler pre-0.7 Python install. Rejected alternative: **A** (retire at a named pre-1.0 release now — saves little code while dropping a silent safety net before 1.0) | 2026-12-02 | [Settled decisions](#settled-decisions-os-d1-to-os-d4) | ✅ (kept; revisit at v1.0.0) |
| <a id="OS-D3"></a><a id="OQ-OS3"></a>OS-D3 ([OQ-OS3](#OQ-OS3)) | *Designer decision (2026-12-02, reversible by the owner).* **Option B — omit a `last-release` recipe from `Justfile` and record why in `docs/reference/release-process.md`.** `Justfile`'s `release` is a `CHANGELOG.md`-driven pre-tag gate (`PTG-D3`), and `release-process.md` already documents the exact `git`/`gh` read-only inspection commands. Rejected alternative: **A** (add `last-release` from the out-of-repo template — the template body is not in the tree and a wrapper duplicates the documented `git`/`gh` commands) | 2026-12-02 | [Settled decisions](#settled-decisions-os-d1-to-os-d4) | ✅ (`docs/reference/release-process.md`) |
| <a id="OS-D2"></a><a id="OQ-OS2"></a>OS-D2 ([OQ-OS2](#OQ-OS2)) | *Designer decision (2026-12-02, reversible by the owner).* **Option A — remove `.research/`, `/scratchpad/`, and its two-line comment from the committed `.gitignore`.** No tool, script, or test in this repository writes to either path; personal scratch directories belong in a user's global gitignore or `.git/info/exclude`, leaving `.tillr/` and all repo-tooling ignores untouched. Rejected alternative: **B** (keep them in `.gitignore` — violates the `open-source-project` pre-release rule with no repo tool writing there) | 2026-12-02 | [Settled decisions](#settled-decisions-os-d1-to-os-d4) | ✅ (`.gitignore`) |
| <a id="OS-D1"></a><a id="OQ-OS1"></a>OS-D1 ([OQ-OS1](#OQ-OS1)) | *Designer decision (2026-12-02, reversible by the owner).* **Option B — sweep every file under `docs/research/` for private names, emails, hostnames, internal/private URLs, personal local paths, and credentials, redacting or removing any found.** Only 4 of the 21 research docs from 2026-09-26 still exist and dozens have been added since, so a full sweep is both self-contained and more thorough. Rejected alternative: **A** (wait for the maintainer to locate the out-of-repo 2026-09-26 audit report to name one doc) | 2026-12-02 | [Settled decisions](#settled-decisions-os-d1-to-os-d4) | ✅ (65 files swept; `docs/research/git-broker-url-coverage.md` anonymized) |
