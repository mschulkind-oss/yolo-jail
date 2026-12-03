---
title: "Open-source hygiene"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: e7a57b3d2
covers:
  - .gitignore
  - docs/research/
  - docs/reference/release-process.md
  - internal/hostmigrate/
  - internal/entrypoint/rootbinaryignore_test.go
  - scripts/launcher-slot.py
  - scripts/matched-bundle.py
  - scripts/test_launcher_slot.py
tags: [open-source, hygiene, release]
summary: "Repository hygiene rules from the 2026-09-26 open-source audit: privacy boundaries for docs/research/, what belongs in the committed .gitignore, why Justfile omits last-release, and keeping internal/hostmigrate until v1.0.0."
---

# Open-source hygiene

**Status:** Verified 2026-12-03 against `e7a57b3d2`. Graduated from `docs/plans/open-source-hygiene.md`.
MEASURED: all 65 files under `docs/research/` were swept on 2026-12-02 (one personal repo reference
anonymized in [`docs/research/git-broker-url-coverage.md`](../research/git-broker-url-coverage.md),
zero other private details); `.research/` and `/scratchpad/` are absent from `.gitignore`
(`TestEveryBuildableBinaryIsIgnoredAtTheRoot` and `TestRootIgnoreNamesNoRetiredBinary` green);
`Justfile`'s omission of `last-release` is recorded in
[`docs/reference/release-process.md`](release-process.md#partial-state-and-validation-limits); and
`internal/hostmigrate` stays in place (`scripts/test_launcher_slot.py` green) until `v1.0.0`. All
four rules ([OS-D1](#OS-D1)–[OS-D4](#OS-D4)) are **designer decisions (2026-12-02, reversible by
the owner)**.

**Reads with:** [`release-process.md`](release-process.md) (the exact-commit pre-tag release gate
referenced by [OS-D3](#OS-D3)).

---

## Public research documents (`docs/research/`)

Every document under `docs/research/` (including subdirectories such as `message-rewrites/` and
advisory directories) is public repository content ([OS-D1](#OS-D1)).

- **What counts as private (redact or remove):** employer domains or work emails, personal email
  addresses, private hostnames or internal IPs, private repository or internal issue/ticket URLs,
  real personal local paths (`/Users/<realname>`, `/home/<realname>`), tokens/secrets/account IDs,
  or non-public internal project names.
- **What stays:** public GitHub organizations and handles (`mschulkind-oss`, upstream authors),
  generic placeholder paths (`/home/agent`, `/home/u`, `/Users/_yolojail`, `/Users/_yolo`,
  `/Users/x`, `/Users/<user>`), public upstream URLs, and public technical findings.
- **Disposition:** Redact or anonymize any private detail in place while preserving the technical
  content; delete a file only if it is wholly private with no public technical value (updating any
  inbound links).

On 2026-12-02 all 65 files under `docs/research/` were swept under these rules; one personal
repository reference in `docs/research/git-broker-url-coverage.md` was anonymized and no other
private details were found.

## Committed `.gitignore` scope

The committed `.gitignore` holds repository-tooling ignores only — never personal scratch
directories that no tool, script, or test in this repository writes ([OS-D2](#OS-D2)).

- `.research/` and `/scratchpad/` are removed from `.gitignore`. Contributors who keep local
  scratch directories configure them outside the repository (in their global gitignore or
  `.git/info/exclude`).
- Repository-tooling entries — including `.tillr/` and the root-binary list pinned by
  [`internal/entrypoint/rootbinaryignore_test.go`](../../internal/entrypoint/rootbinaryignore_test.go)
  (`TestEveryBuildableBinaryIsIgnoredAtTheRoot`, `TestRootIgnoreNamesNoRetiredBinary`) — remain in
  `.gitignore`.

## Release inspection without a `last-release` recipe

`Justfile` omits a `last-release` wrapper recipe ([OS-D3](#OS-D3)). `just release` is a
`CHANGELOG.md`-driven pre-tag gate taking no version argument
([PTG-D3](release-process.md#PTG-D3)), and read-only release inspection uses the explicit
`git`/`gh` commands recorded in
[`release-process.md`](release-process.md#partial-state-and-validation-limits).

## Legacy Python-install migration (`internal/hostmigrate`)

[`internal/hostmigrate`](../../internal/hostmigrate/hostmigrate.go) (`LegacyNames`: `yolo`,
`yolo-ps`, `yolo-host-processes`, `yolo-claude-oauth-broker-host`) is invoked via
`yolo internal migrate-host` from [`scripts/matched-bundle.py`](../../scripts/matched-bundle.py)
during `just install`, and [`scripts/launcher-slot.py`](../../scripts/launcher-slot.py) mirrors
`LegacyNames` (pinned by
[`scripts/test_launcher_slot.py`](../../scripts/test_launcher_slot.py)`::test_legacy_names_are_hostmigrates`).
On a clean host it is idempotent and prints nothing.

It remains in place for pre-1.0 releases; revisit retirement when preparing `v1.0.0`
([OS-D4](#OS-D4)).

---

## Why it's this way

These four entries record the settlement of the four calls left to the maintainer by the
2026-09-26 `open-source-project` hygiene audit (originally tracked in row 67 of that day's
roadmap, commit `5b6ff7f26`). Because the audit report lives outside this repository, each
question ([OQ-OS1](#OQ-OS1)–[OQ-OS4](#OQ-OS4)) was settled from what the tree shows.

| ID | Ruling / Decision | Date | Status |
| :--- | :--- | :--- | :--- |
| <a id="OS-D4"></a><a id="OQ-OS4"></a>OS-D4 ([OQ-OS4](#OQ-OS4)) | *Designer decision (2026-12-02, reversible by the owner; no build change owed).* **Option B — keep `internal/hostmigrate` (`yolo internal migrate-host` and `scripts/launcher-slot.py`'s `LegacyNames` mirror) for now, and revisit retirement at `v1.0.0`.** It is small, idempotent, and silent on a clean host while still protecting any straggler pre-0.7 Python install. Rejected alternative: **A** (retire at a named pre-1.0 release now — saves little code while dropping a silent safety net before 1.0). | 2026-12-02 | Kept; revisit at `v1.0.0` |
| <a id="OS-D3"></a><a id="OQ-OS3"></a>OS-D3 ([OQ-OS3](#OQ-OS3)) | *Designer decision (2026-12-02, reversible by the owner).* **Option B — omit a `last-release` recipe from `Justfile` and record why in `docs/reference/release-process.md`.** `Justfile`'s `release` is a `CHANGELOG.md`-driven pre-tag gate ([PTG-D3](release-process.md#PTG-D3)), and [`release-process.md`](release-process.md) already documents the exact `git`/`gh` read-only inspection commands. Rejected alternative: **A** (add `last-release` from the out-of-repo template — the template body is not in the tree and a wrapper duplicates the documented `git`/`gh` commands). | 2026-12-02 | Built (`docs/reference/release-process.md`) |
| <a id="OS-D2"></a><a id="OQ-OS2"></a>OS-D2 ([OQ-OS2](#OQ-OS2)) | *Designer decision (2026-12-02, reversible by the owner).* **Option A — remove `.research/`, `/scratchpad/`, and its two-line comment from the committed `.gitignore`.** No tool, script, or test in this repository writes to either path; personal scratch directories belong in a user's global gitignore or `.git/info/exclude`, leaving `.tillr/` and all repo-tooling ignores untouched. Rejected alternative: **B** (keep them in `.gitignore` — violates the `open-source-project` pre-release rule with no repo tool writing there). | 2026-12-02 | Built (`.gitignore`) |
| <a id="OS-D1"></a><a id="OQ-OS1"></a>OS-D1 ([OQ-OS1](#OQ-OS1)) | *Designer decision (2026-12-02, reversible by the owner).* **Option B — sweep every file under `docs/research/` for private names, emails, hostnames, internal/private URLs, personal local paths, and credentials, redacting or removing any found.** Only 4 of the 21 research docs from 2026-09-26 still exist and dozens have been added since, so a full sweep is both self-contained and more thorough. Rejected alternative: **A** (wait for the maintainer to locate the out-of-repo 2026-09-26 audit report to name one doc). | 2026-12-02 | Built (65 files swept; `docs/research/git-broker-url-coverage.md` anonymized) |
